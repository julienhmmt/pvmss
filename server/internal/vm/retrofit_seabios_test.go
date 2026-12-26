package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"slices"
	"testing"
)

// retrofitStep is the single config write that turns a UEFI VM into a SeaBIOS one.
const retrofitStep = "config delete"

// TestRetrofitToSeaBIOS_HappyPath - a stopped UEFI VM with no TPM state and no
// Secure Boot is switched to SeaBIOS: bios/machine/efidisk are cleared, an
// audit row is recorded, and the inventory refreshes.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestRetrofitToSeaBIOS_HappyPath(t *testing.T) {
	fixture := newCreateFixture(t)

	uefi := true
	req := detailedRequest()
	req.UEFI = &uefi
	req.StartAfterCreate = false

	result, err := fixture.create(t, aliceIdentity(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	fw, err := fixture.fake.ReadFirmwareConfig(context.Background(), pvemock.Node01, result.VMID)
	if err != nil {
		t.Fatalf("ReadFirmwareConfig before: %v", err)
	}

	if fw.BIOS != testBIOSOVMF || !fw.HasEFIDisk {
		t.Fatalf("precondition: VM is not UEFI: %+v", fw)
	}

	// Build a fresh index from the mock snapshot (the retrofit resolves
	// against the index, not the live cluster).
	snap, err := fixture.fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndexForCluster(testClusterName, snap)

	err = vm.RetrofitToSeaBIOS(context.Background(), vm.RetrofitDependencies{
		Index:       &index,
		Actor:       aliceIdentity(),
		ClusterName: testClusterName,
		VMID:        result.VMID,
		Writer:      fixture.fake,
		Audit:       fixture.store,
		Refresher:   noopRefresher{},
	})
	if err != nil {
		t.Fatalf("RetrofitToSeaBIOS: %v", err)
	}

	fw, err = fixture.fake.ReadFirmwareConfig(context.Background(), pvemock.Node01, result.VMID)
	if err != nil {
		t.Fatalf("ReadFirmwareConfig after: %v", err)
	}

	if fw.BIOS == testBIOSOVMF || fw.HasEFIDisk {
		t.Errorf("after retrofit: %+v, want SeaBIOS", fw)
	}

	calls := clustertest.For(t).WritesTo(result.VMID)
	if !slices.Contains(clustertest.Steps(calls), retrofitStep) {
		t.Errorf("retrofit_seabios audit/call not recorded: %+v", calls)
	}
}

// TestRetrofitToSeaBIOS_RefusesTPM - a VM with TPM state is refused before
// any configuration change. The writer is not touched.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestRetrofitToSeaBIOS_RefusesTPM(t *testing.T) {
	fixture := newCreateFixture(t)

	// Create a UEFI VM with TPM.
	uefi := true
	req := detailedRequest()
	req.UEFI = &uefi
	req.TPM = true
	req.StartAfterCreate = false

	result, err := fixture.create(t, aliceIdentity(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	snap, _ := fixture.fake.Snapshot(context.Background())
	index := inventory.BuildIndexForCluster(testClusterName, snap)

	err = vm.RetrofitToSeaBIOS(context.Background(), vm.RetrofitDependencies{
		Index:       &index,
		Actor:       aliceIdentity(),
		ClusterName: testClusterName,
		VMID:        result.VMID,
		Writer:      fixture.fake,
		Audit:       fixture.store,
		Refresher:   noopRefresher{},
	})
	if !errors.Is(err, vm.ErrRetrofitRefused) {
		t.Fatalf("error = %v, want ErrRetrofitRefused", err)
	}

	for _, step := range clustertest.Steps(clustertest.For(t).WritesTo(result.VMID)) {
		if step == retrofitStep {
			t.Errorf("retrofit_seabios was called despite refusal: %q", step)
		}
	}
}

// TestRetrofitToSeaBIOS_RefusesSecureBoot - a VM with Secure Boot is refused
// before any configuration change. PVMSS no longer creates such a VM (the
// EFI disk always gets an empty key store), but one made before that change
// or by hand in Proxmox still exists, so the guard keeps its coverage.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestRetrofitToSeaBIOS_RefusesSecureBoot(t *testing.T) {
	fixture := newCreateFixture(t)

	uefi := true
	req := detailedRequest()
	req.UEFI = &uefi
	req.StartAfterCreate = false

	result, err := fixture.create(t, aliceIdentity(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	fixture.fake.Mock.Change(func(data *pvemock.Dataset) {
		data.Guests[result.VMID].Config["efidisk0"] += ",pre-enrolled-keys=1"
	})

	snap, _ := fixture.fake.Snapshot(context.Background())
	index := inventory.BuildIndexForCluster(testClusterName, snap)

	err = vm.RetrofitToSeaBIOS(context.Background(), vm.RetrofitDependencies{
		Index:       &index,
		Actor:       aliceIdentity(),
		ClusterName: testClusterName,
		VMID:        result.VMID,
		Writer:      fixture.fake,
		Audit:       fixture.store,
		Refresher:   noopRefresher{},
	})
	if !errors.Is(err, vm.ErrRetrofitRefused) {
		t.Fatalf("error = %v, want ErrRetrofitRefused", err)
	}
}

// TestRetrofitToSeaBIOS_RunningRequiresConfirmation - a running UEFI VM
// without confirm=true returns ErrRetrofitRequiresConfirmation and changes
// nothing.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestRetrofitToSeaBIOS_RunningRequiresConfirmation(t *testing.T) {
	fixture := newCreateFixture(t)

	uefi := true
	req := detailedRequest()
	req.UEFI = &uefi
	req.StartAfterCreate = true // running

	result, err := fixture.create(t, aliceIdentity(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	snap, _ := fixture.fake.Snapshot(context.Background())
	index := inventory.BuildIndexForCluster(testClusterName, snap)

	err = vm.RetrofitToSeaBIOS(context.Background(), vm.RetrofitDependencies{
		Index:       &index,
		Actor:       aliceIdentity(),
		ClusterName: testClusterName,
		VMID:        result.VMID,
		Writer:      fixture.fake,
		Audit:       fixture.store,
		Refresher:   noopRefresher{},
		Confirm:     false,
	})
	if !errors.Is(err, vm.ErrRetrofitRequiresConfirmation) {
		t.Fatalf("error = %v, want ErrRetrofitRequiresConfirmation", err)
	}

	for _, step := range clustertest.Steps(clustertest.For(t).WritesTo(result.VMID)) {
		if step == actionStop || step == retrofitStep {
			t.Errorf("writer was touched despite no confirmation: %q", step)
		}
	}
}

// TestRetrofitToSeaBIOS_RunningWithConfirmStopsAndStarts - a running UEFI VM
// with confirm=true is stopped, retrofitted, and started again.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestRetrofitToSeaBIOS_RunningWithConfirmStopsAndStarts(t *testing.T) {
	fixture := newCreateFixture(t)

	uefi := true
	req := detailedRequest()
	req.UEFI = &uefi
	req.StartAfterCreate = true // running

	result, err := fixture.create(t, aliceIdentity(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	snap, _ := fixture.fake.Snapshot(context.Background())
	index := inventory.BuildIndexForCluster(testClusterName, snap)

	err = vm.RetrofitToSeaBIOS(context.Background(), vm.RetrofitDependencies{
		Index:       &index,
		Actor:       aliceIdentity(),
		ClusterName: testClusterName,
		VMID:        result.VMID,
		Writer:      fixture.fake,
		Audit:       fixture.store,
		Refresher:   noopRefresher{},
		Confirm:     true,
	})
	if err != nil {
		t.Fatalf("RetrofitToSeaBIOS: %v", err)
	}

	actions := clustertest.Steps(clustertest.For(t).WritesTo(result.VMID))

	// stop before retrofit_seabios, and a start after retrofit_seabios.
	// (The create path also recorded a start at index ~4 - we want the one
	// the retrofit issued, which must come after the retrofit call.)
	stopIdx := slices.Index(actions, actionStop)

	retrofitIdx := slices.Index(actions, retrofitStep)

	if stopIdx < 0 || retrofitIdx < 0 {
		t.Fatalf("missing stop or retrofit in %v", actions)
	}

	if stopIdx > retrofitIdx {
		t.Errorf("stop=%d should come before retrofit=%d: %v", stopIdx, retrofitIdx, actions)
	}

	// Find the first start after the retrofit.
	startIdx := -1

	for i := range actions[retrofitIdx+1:] {
		if actions[retrofitIdx+1+i] == "start" {
			startIdx = retrofitIdx + 1 + i

			break
		}
	}

	if startIdx < 0 {
		t.Fatalf("no start recorded after the retrofit: %v", actions)
	}
}
