package vm_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"slices"
	"sync"
	"testing"
)

const actionSetAddress = "set_cloudinit_address"

type failAddressWriter struct{ cluster.Fake }

func (failAddressWriter) SetCloudInitAddress(context.Context, string, int, cluster.CloudInitAddress) error {
	return errors.New("injected address failure")
}

func (f createFixture) setRange(t *testing.T, first, last string) store.IPNetwork {
	t.Helper()

	network := store.IPNetwork{Cluster: testClusterName, Bridge: testBridgeVMbr0}
	row := store.IPRange{IPNetwork: network, FirstIP: first, LastIP: last, Prefix: 24, Gateway: "10.0.0.1", DNS: "10.0.0.2"}

	if err := f.store.UpsertIPRange(context.Background(), row); err != nil {
		t.Fatal(err)
	}

	return network
}

func (f createFixture) allocations(t *testing.T, network store.IPNetwork) map[string]int {
	t.Helper()

	rows, err := f.store.ListIPAllocations(context.Background(), network)
	if err != nil {
		t.Fatal(err)
	}

	byAddress := make(map[string]int, len(rows))
	for _, row := range rows {
		byAddress[row.Address] = row.VMID
	}

	return byAddress
}

func setAddressCall(vmid int) (cluster.CloudInitConfig, bool) {
	for _, call := range cluster.FakeCallsFor(vmid) {
		if call.Action == actionSetAddress {
			return call.CloudInitData, true
		}
	}

	return cluster.CloudInitConfig{}, false
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_FixedAddress(t *testing.T) {
	fixture := newCreateFixture(t)
	network := fixture.setRange(t, "10.0.0.10", "10.0.0.11")

	result, err := createTemplateWithWriter(t, fixture, fixture.fake, templateLoginRequest(9000))
	if err != nil || len(result.Warnings) != 0 {
		t.Fatalf("Create = %+v, %v", result, err)
	}

	config, _ := setAddressCall(result.VMID)
	if config.IPAddress != "10.0.0.10/24" || config.Gateway != "10.0.0.1" || config.DNSServer != "10.0.0.2" {
		t.Errorf("address = %+v, want the first of the range", config)
	}

	actions := fakeActions(result.VMID)
	if slices.Index(actions, actionStart) < slices.Index(actions, actionSetAddress) {
		t.Errorf("actions = %v, want the address before the start", actions)
	}

	if got := fixture.allocations(t, network); got["10.0.0.10"] != result.VMID {
		t.Errorf("allocations = %v, want 10.0.0.10 bound to %d", got, result.VMID)
	}

	// The appliance has no cloud-init drive: it takes no address.
	appliance, err := createTemplateWithWriter(t, fixture, fixture.fake, named(templateRequest(9001), "appliance"))
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := setAddressCall(appliance.VMID); ok || len(fixture.allocations(t, network)) != 1 {
		t.Error("a template without cloud-init took an address")
	}
}

func named(req vm.CreateRequest, name string) vm.CreateRequest {
	req.Name = name

	return req
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_ConcurrentAddresses(t *testing.T) {
	fixture := newCreateFixture(t)
	network := fixture.setRange(t, "10.0.0.10", "10.0.0.12")

	const creates = 4

	errs := make([]error, creates)

	var group sync.WaitGroup
	for i := range creates {
		group.Go(func() {
			_, errs[i] = createTemplateWithWriter(t, fixture, fixture.fake, named(templateRequest(9000), fmt.Sprintf("web-%d", i)))
		})
	}

	group.Wait()

	refused := 0

	for _, err := range errs {
		switch {
		case errors.Is(err, vm.ErrNoFreeAddress):
			refused++
		case err != nil:
			t.Errorf("Create: %v", err)
		}
	}

	if got := fixture.allocations(t, network); len(got) != 3 || refused != 1 {
		t.Errorf("allocations = %v, refused = %d, want three VMs and one refusal", got, refused)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_AddressFailureKeepsStopped(t *testing.T) {
	fixture := newCreateFixture(t)
	fixture.setRange(t, "10.0.0.10", "10.0.0.12")

	result, err := createTemplateWithWriter(t, fixture, failAddressWriter{fixture.fake}, templateLoginRequest(9000))
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"the network address could not be applied; the VM was left stopped"}
	if !slices.Equal(result.Warnings, want) || slices.Contains(fakeActions(result.VMID), actionStart) {
		t.Errorf("warnings = %v, actions = %v", result.Warnings, fakeActions(result.VMID))
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_FailureReleasesAddress(t *testing.T) {
	fixture := newCreateFixture(t)
	network := fixture.setRange(t, "10.0.0.10", "10.0.0.12")

	clone := newCloneFixture(t)
	deps := clone.deps()
	deps.Store, deps.Creator, deps.Templates = fixture.store, failingTaskCreator{fixture.fake}, fixture.fake

	if _, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, templateRequest(9000), deps); err == nil {
		t.Fatal("Create succeeded, want a clone failure")
	}

	if got := fixture.allocations(t, network); len(got) != 0 {
		t.Errorf("allocations = %v, want none", got)
	}
}

// A copy must never start with its source's address.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_FixedAddressSource(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)
	source.NetworkInterfaces[0].StaticIP = "10.0.0.10/24"
	fixture.index.ByVMID[source.VMID] = source

	clone := func(name string) cluster.CloudInitConfig {
		t.Helper()

		result, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, name, fixture.deps())
		if err != nil || len(result.Warnings) != 0 {
			t.Fatalf("CloneOwn = %+v, %v", result, err)
		}

		config, ok := setAddressCall(result.VMID)
		if !ok {
			t.Fatal("the copy kept its source's address")
		}

		return config
	}

	if got := clone("copy-dhcp"); got.IPMode != cluster.CloudInitIPModeDHCP || got.IPAddress != "" {
		t.Errorf("copy without a range = %+v, want DHCP", got)
	}

	// The source's address is in the range, but in use.
	network := fixture.setRange(t, "10.0.0.10", "10.0.0.12")

	if got := clone("copy-fixed"); got.IPAddress != "10.0.0.11/24" {
		t.Errorf("copy = %q, want the next free address", got.IPAddress)
	}

	row := store.IPRange{IPNetwork: network, FirstIP: "10.0.0.10", LastIP: "10.0.0.12", Prefix: 24}
	if total, used, err := vm.IPRangeUsage(context.Background(), fixture.store, fixture.index, row); err != nil || total != 3 || used != 2 {
		t.Errorf("usage = %d of %d, %v, want 2 of 3", used, total, err)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestDelete_ReleasesAddress(t *testing.T) {
	fixture := newCreateFixture(t)
	network := fixture.setRange(t, "10.0.0.10", "10.0.0.12")

	result, err := createTemplateWithWriter(t, fixture, fixture.fake, templateRequest(9000))
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := fixture.fake.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	index := inventory.BuildIndex(snapshot)

	if err := vm.Delete(context.Background(), vm.WriteDeps{
		Index: &index, Actor: aliceIdentity(), ClusterName: testClusterName, VMID: result.VMID, Writer: fixture.fake,
		Audit: fixture.store, Store: fixture.store, Log: slog.New(slog.DiscardHandler), Refresher: noopRefresher{}, Force: true,
	}); err != nil {
		t.Fatal(err)
	}

	if got := fixture.allocations(t, network); len(got) != 0 {
		t.Errorf("allocations = %v, want none after the delete", got)
	}
}
