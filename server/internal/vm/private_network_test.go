package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strings"
	"testing"
)

const privateBridge = "isol01"

type privateClient struct {
	*clustertest.Cluster
	node        string
	blocked     bool
	rejectWrite bool
	attempted   bool
}

func (p *privateClient) ChangePrivateNIC(ctx context.Context, node string, id int, change cluster.PrivateNICChange) error {
	p.attempted = true
	if p.rejectWrite {
		return cluster.ErrUnsafeZone
	}

	return p.Cluster.ChangePrivateNIC(ctx, node, id, change)
}

func (p *privateClient) PreparedZone(context.Context, string) (cluster.PreparedZone, error) {
	if p.blocked {
		return cluster.PreparedZone{}, cluster.ErrUnsafeZone
	}

	return cluster.PreparedZone{Node: p.node, VNets: []string{privateBridge}}, nil
}

func prepareNetwork(t *testing.T, f createFixture, node string) *privateClient {
	t.Helper()

	cfg := store.PreparedNetworks{Enabled: true, Node: node, Zone: "private", VNets: []string{privateBridge}}
	if err := f.store.SavePreparedNetworks(t.Context(), testClusterName, cfg); err != nil {
		t.Fatal(err)
	}

	claim := store.PrivateNetwork{Pool: pvemock.PoolAlice, VNet: privateBridge, Name: "internal"}
	if err := f.store.ClaimNetwork(t.Context(), testClusterName, claim); err != nil {
		t.Fatal(err)
	}

	return &privateClient{Cluster: f.fake, node: node}
}

//nolint:paralleltest // shared demo VMs
func TestExistingPrivateNIC(t *testing.T) {
	f := newCloneFixture(t)
	client := prepareNetwork(t, f.createFixture, pvemock.Node01)
	deps := networkDependencies(t, f.index, aliceIdentity(), 101)
	deps.Writer = client
	deps.Store = f.store
	before := f.fake.Mock.Config(101)
	client.blocked = true

	if _, err := vm.ChangePrivateNIC(t.Context(), deps, true); err == nil {
		t.Fatal("unsafe attach")
	}

	client.blocked = false

	cidr, err := vm.ChangePrivateNIC(t.Context(), deps, true)
	if err != nil || cidr != "10.77.0.1/24" {
		t.Fatalf("attach: %q, %v", cidr, err)
	}

	after := f.fake.Mock.Config(101)
	if after["net0"] != before["net0"] || after["ipconfig0"] != before["ipconfig0"] || after["ipconfig1"] != "" || !strings.Contains(after["net1"], "bridge="+privateBridge) || strings.Contains(after["net1"], "tag=") {
		t.Fatal("unexpected NIC or cloud-init changes")
	}

	deps.Actor = bobIdentity()
	if _, err := vm.ChangePrivateNIC(t.Context(), deps, false); !errors.Is(err, vm.ErrForbidden) {
		t.Fatalf("foreign VM: %v", err)
	}

	deps.Actor = aliceIdentity()
	client.blocked = true

	if _, err := vm.ChangePrivateNIC(t.Context(), deps, false); err != nil {
		t.Fatal(err)
	}

	if f.fake.Mock.Config(101)["net1"] != "" {
		t.Fatal("private NIC remains")
	}
}

//nolint:paralleltest // shared demo VMs
func TestPrivateCloudInitClone(t *testing.T) {
	f := newCloneFixture(t)
	client := prepareNetwork(t, f.createFixture, pvemock.Node02)
	deps := f.deps()
	deps.Creator = client
	deps.Writer = client
	deps.Templates = client
	req := templateLoginRequest(9000)
	req.PrivateNetwork = true
	public := f.setRange(t, "10.0.0.10", "10.0.0.12")

	result, err := vm.Create(t.Context(), aliceIdentity(), testClusterName, req, deps)
	if err != nil || len(result.Warnings) > 0 {
		t.Fatalf("create: %v %v", err, result.Warnings)
	}

	checkPrivateConfig(t, f.fake, result.VMID, "10.77.0.1", "10.0.0.10")

	if f.allocations(t, public)["10.0.0.10"] != result.VMID {
		t.Fatal("primary address lost")
	}

	snapshot, err := client.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	idx := inventory.BuildIndex(snapshot)

	clone, err := vm.CloneOwn(t.Context(), aliceIdentity(), &idx, testClusterName, result.VMID, "private-copy", deps)
	if err != nil || len(clone.Warnings) > 0 {
		t.Fatalf("duplicate: %v %v", err, clone.Warnings)
	}

	checkPrivateConfig(t, f.fake, clone.VMID, "10.77.0.2", "10.0.0.11")
}

func checkPrivateConfig(t *testing.T, client *clustertest.Cluster, id int, privateIP, publicIP string) {
	t.Helper()

	cfg := client.Mock.Config(id)
	if cfg["ipconfig1"] != "ip="+privateIP+"/24" || !strings.HasPrefix(cfg["ipconfig0"], "ip="+publicIP+"/24,gw=") {
		t.Fatalf("unexpected addresses %q %q", cfg["ipconfig0"], cfg["ipconfig1"])
	}

	if !strings.Contains(cfg["net1"], "bridge="+privateBridge) || strings.Contains(cfg["net1"], "tag=") {
		t.Fatal("unexpected private NIC")
	}
}

//nolint:paralleltest // shared demo VMs
func TestPrivateISO(t *testing.T) {
	f := newCloneFixture(t)
	client := prepareNetwork(t, f.createFixture, pvemock.Node01)
	deps := f.deps()
	deps.Creator = client
	deps.Writer = client
	req := detailedRequest()
	req.Name = "private-iso"
	req.PrivateNetwork = true
	client.blocked = true

	if _, err := vm.Create(t.Context(), aliceIdentity(), testClusterName, req, deps); err == nil {
		t.Fatal("firewall check bypassed")
	}

	client.blocked = false

	result, err := vm.Create(t.Context(), aliceIdentity(), testClusterName, req, deps)
	if err != nil {
		t.Fatal(err)
	}

	cfg := client.Mock.Config(result.VMID)
	if !strings.Contains(cfg["net1"], "bridge="+privateBridge) || cfg["ipconfig1"] != "" {
		t.Fatal("ISO must get a bare private card")
	}

	settings, err := f.store.PreparedNetworks(t.Context(), testClusterName)
	if err != nil {
		t.Fatal(err)
	}

	addresses, err := f.store.PrivateAddresses(t.Context(), testClusterName, settings.ForPool(pvemock.PoolAlice))
	if err != nil || addresses[result.VMID] != "10.77.0.1/24" {
		t.Fatal("missing manual address")
	}
}

//nolint:paralleltest // shared demo VMs
func TestPrivateNetworkOverlapAndSharedEdits(t *testing.T) {
	f := newCloneFixture(t)
	client := prepareNetwork(t, f.createFixture, pvemock.Node01)
	deps := networkDependencies(t, f.index, aliceIdentity(), 101)
	deps.Writer = client
	deps.Store = f.store
	f.setRange(t, "10.77.0.10", "10.77.0.12")

	if _, err := vm.ChangePrivateNIC(t.Context(), deps, true); err == nil {
		t.Fatal("overlapping subnet accepted")
	}

	f.setRange(t, "10.0.0.10", "10.0.0.12")

	if _, err := vm.ChangePrivateNIC(t.Context(), deps, true); err != nil {
		t.Fatal(err)
	}
	// The index predates the attachment. The writer must preserve the live private slot.
	if _, err := vm.UpdateNetwork(t.Context(), deps, []cluster.NetworkInterface{{Index: 0, Bridge: testBridgeVMbr1, Model: testModelVirtio}}); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(client.Mock.Config(101)["net1"], privateBridge) {
		t.Fatal("shared edit removed private NIC")
	}

	if _, err := vm.UpdateNetwork(t.Context(), deps, []cluster.NetworkInterface{{Index: 1, Bridge: testBridgeVMbr1, Model: testModelVirtio}}); err == nil {
		t.Fatal("converted private card to shared")
	}
}

//nolint:paralleltest // shared demo VMs
func TestPrivateProvisionFailurePreventsBoot(t *testing.T) {
	f := newCloneFixture(t)
	client := prepareNetwork(t, f.createFixture, pvemock.Node02)
	client.rejectWrite = true
	deps := f.deps()
	deps.Creator, deps.Writer, deps.Templates = client, client, client
	req := templateLoginRequest(9000)
	req.PrivateNetwork, req.StartAfterCreate = true, true

	result, err := vm.Create(t.Context(), aliceIdentity(), testClusterName, req, deps)
	if err != nil || !client.attempted || len(result.Warnings) == 0 {
		t.Fatalf("expected a private NIC warning, got %v, %v", result.Warnings, err)
	}

	if count(clustertest.Steps(f.fake.WritesTo(result.VMID)), actionStart) != 0 {
		t.Fatal("started clone without private network configuration")
	}
}
