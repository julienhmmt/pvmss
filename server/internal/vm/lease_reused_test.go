package vm_test

import (
	"context"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"strconv"
	"testing"
	"time"
)

// cloneAs clones VM 101 to vmid in alice's pool and waits for the task.
func cloneAs(t *testing.T, fake *clustertest.Cluster, vmid int, name string) {
	t.Helper()

	upid, err := fake.CloneVM(context.Background(), cluster.CloneSpec{
		SourceNode: pvemock.Node01, SourceVMID: 101, NewVMID: vmid, Name: name, Pool: pvemock.PoolAlice, Full: true,
	})
	if err != nil {
		t.Fatalf("CloneVM: %v", err)
	}

	if err := vm.WaitCreateTask(context.Background(), fake, upid); err != nil {
		t.Fatalf("clone task: %v", err)
	}
}

// A leased VM is deleted in Proxmox, then another clone of the same source
// takes its VMID. Both carry the creation time of the source, so only their
// machine UUID tells them apart. The new VM has no lease and must survive.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_VMIDReusedByCloneOfSameSourceNotDeleted(t *testing.T) {
	const vmid = 300

	ctx := context.Background()
	fake := actionsIndex(t)
	st := bulkTestStore(t)
	enableLeases(t, st, 30)

	now := time.Now().UTC()

	cloneAs(t, fake, vmid, "leased")

	if err := vm.StartLease(ctx, st, testClusterName, vmid, 1, pvemock.PoolAlice, now.Add(-2*leaseDayDuration)); err != nil {
		t.Fatalf("StartLease: %v", err)
	}

	if err := vm.BindLeaseIdentity(ctx, st, fake, testClusterName, pvemock.Node01, vmid); err != nil {
		t.Fatalf("BindLeaseIdentity: %v", err)
	}

	if err := fake.Delete(ctx, pvemock.Node01, vmid); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	cloneAs(t, fake, vmid, "someone-elses")

	snapshot, err := fake.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)

	if got := vm.SweepExpiredLeases(ctx, leaseSweepDeps(st, &index, fake, nil), now); got != 0 {
		t.Errorf("deleted = %d, want 0", got)
	}

	if !vmPresent(t, fake, vmid) {
		t.Error("the sweep deleted the VM that reused the number")
	}

	if leaseExists(t, st, vmid) {
		t.Error("the lease of the deleted VM must be dropped")
	}
}

// PVMSS 1.1 bound leases to a creation time, which a clone shares with its
// source: such a lease proves nothing, even when the times match.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_LeaseBoundToCreationTimeKept(t *testing.T) {
	fake := actionsIndex(t)
	idx := buildResolveIndex(t)
	st := bulkTestStore(t)
	enableLeases(t, st, 30)

	now := time.Now().UTC()

	setLease(t, st, 101, now.Add(-leaseDayDuration))

	if err := st.SetLeaseIdentity(context.Background(), testClusterName, 101, strconv.Itoa(pvemock.CreationTime)); err != nil {
		t.Fatalf("SetLeaseIdentity: %v", err)
	}

	if got := vm.SweepExpiredLeases(context.Background(), leaseSweepDeps(st, idx, fake, nil), now); got != 0 {
		t.Errorf("deleted = %d, want 0", got)
	}

	if !vmPresent(t, fake, 101) || !leaseExists(t, st, 101) {
		t.Error("both the VM and its lease must be kept")
	}
}
