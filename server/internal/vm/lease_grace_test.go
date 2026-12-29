package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

const testGraceDays = 7

// enableGrace gives the test cluster 30-day leases with a grace period.
func enableGrace(t *testing.T, st *store.Store) {
	t.Helper()
	enableLeases(t, st, 30)

	row, err := st.PolicyRow(context.Background(), testClusterName)
	if err != nil {
		t.Fatalf("PolicyRow: %v", err)
	}

	row.LeaseWarningDays, row.LeaseGraceDays = 7, testGraceDays
	if err := st.UpsertPolicyRow(context.Background(), row); err != nil {
		t.Fatalf("UpsertPolicyRow: %v", err)
	}
}

func vmStatus(t *testing.T, fake *clustertest.Cluster, vmid int) cluster.VMStatus {
	t.Helper()

	entity, ok := buildResolveIndex(t).Lookup(testClusterName, vmid)
	if !ok {
		t.Fatalf("VM %d missing from the fixture", vmid)
	}

	live, err := fake.VMStatus(context.Background(), entity.Node, vmid)
	if err != nil {
		t.Fatalf("VMStatus(%d): %v", vmid, err)
	}

	return live.Status
}

// startedCluster is the mock cluster with VM 101 running: it is stopped in the
// fixture, which would hide a stop.
func startedCluster(t *testing.T) *clustertest.Cluster {
	t.Helper()

	fake := actionsIndex(t)
	startVM(t, fake, 101)

	return fake
}

func startVM(t *testing.T, fake *clustertest.Cluster, vmid int) {
	t.Helper()

	machine, ok := buildResolveIndex(t).Lookup(testClusterName, vmid)
	if !ok {
		t.Fatalf("VM %d missing from the fixture", vmid)
	}

	if err := fake.Action(context.Background(), machine.Node, vmid, "start"); err != nil {
		t.Fatalf("start VM %d: %v", vmid, err)
	}
}

func graceStart(t *testing.T, st *store.Store, vmid int) time.Time {
	t.Helper()

	lease, err := st.GetVMLease(context.Background(), testClusterName, vmid)
	if err != nil {
		t.Fatalf("GetVMLease(%d): %v", vmid, err)
	}

	return lease.GraceStartedAt
}

func auditCount(t *testing.T, st *store.Store, action string) int {
	t.Helper()

	rows, err := st.QueryAudit(context.Background())
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}

	count := 0

	for _, row := range rows {
		if row.Action == action {
			count++
		}
	}

	return count
}

// The lease expired long before the first sweep, as after an upgrade or a long
// outage: the VM still gets the whole grace period, counted from its stop.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_GraceStopsThenDeletes(t *testing.T) {
	ctx := context.Background()
	fake := startedCluster(t)
	idx := buildResolveIndex(t)
	st := bulkTestStore(t)
	enableGrace(t, st)

	now := time.Now().UTC().Truncate(time.Second)
	setLease(t, st, 101, now.Add(-300*leaseDayDuration))

	deps := leaseSweepDeps(st, idx, fake, nil)

	if got := vm.SweepExpiredLeases(ctx, deps, now); got != 0 {
		t.Fatalf("first sweep deleted %d VMs, want 0", got)
	}

	if got := vmStatus(t, fake, 101); got != cluster.VMStopped {
		t.Errorf("status = %q, want stopped", got)
	}

	if got := graceStart(t, st, 101); !got.Equal(now) {
		t.Errorf("grace start = %v, want %v", got, now)
	}

	if got := auditCount(t, st, "vm.lease_grace_started"); got != 1 {
		t.Errorf("vm.lease_grace_started audit rows = %d, want 1", got)
	}

	// The owner starts the VM again: allowed, and the deletion date stands.
	startVM(t, fake, 101)

	if got := vm.SweepExpiredLeases(ctx, deps, now.Add(testGraceDays*leaseDayDuration-time.Second)); got != 0 {
		t.Fatalf("deleted %d VMs before the end of the grace period, want 0", got)
	}

	if got := vmStatus(t, fake, 101); got != cluster.VMRunning {
		t.Errorf("status = %q, want the restarted VM left running", got)
	}

	if got := graceStart(t, st, 101); !got.Equal(now) {
		t.Errorf("grace start moved to %v", got)
	}

	if got := vm.SweepExpiredLeases(ctx, deps, now.Add(testGraceDays*leaseDayDuration)); got != 1 {
		t.Fatalf("deleted = %d at the end of the grace period, want 1", got)
	}

	if vmPresent(t, fake, 101) || leaseExists(t, st, 101) {
		t.Error("the VM and its lease must be gone after the grace period")
	}
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_ExtensionDuringGraceKeepsVM(t *testing.T) {
	ctx := context.Background()
	fake := startedCluster(t)
	idx := buildResolveIndex(t)
	st := bulkTestStore(t)
	enableGrace(t, st)

	now := time.Now().UTC().Truncate(time.Second)
	setLease(t, st, 101, now.Add(-leaseDayDuration))

	deps := leaseSweepDeps(st, idx, fake, nil)
	vm.SweepExpiredLeases(ctx, deps, now)

	if _, err := vm.ExtendLease(ctx, idx, st, vm.LeaseExtension{
		Actor: aliceIdentity(), ClusterName: testClusterName, VMID: 101, Days: 10, MaxDays: 30,
	}, now); err != nil {
		t.Fatalf("ExtendLease: %v", err)
	}

	if got := graceStart(t, st, 101); !got.IsZero() {
		t.Errorf("grace start = %v after an extension, want none", got)
	}

	if got := vm.SweepExpiredLeases(ctx, deps, now.Add(8*leaseDayDuration)); got != 0 || !vmPresent(t, fake, 101) {
		t.Errorf("deleted = %d, want the extended VM kept", got)
	}
}

// extendingWriter extends the lease while the sweep reads the VM identity.
type extendingWriter struct {
	*clustertest.Cluster
	extend func()
}

func (w extendingWriter) SnapshotConfig(ctx context.Context, node string, vmid int, name string) (map[string]string, error) {
	w.extend()

	return w.Cluster.SnapshotConfig(ctx, node, vmid, name)
}

// An extension that lands during the sweep wins, before the stop and before
// the deletion.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_ConcurrentExtensionWins(t *testing.T) {
	for name, inGrace := range map[string]bool{"before the stop": false, "before the deletion": true} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			fake := startedCluster(t)
			st := bulkTestStore(t)
			enableGrace(t, st)

			now := time.Now().UTC().Truncate(time.Second)
			setLease(t, st, 101, now.Add(-30*leaseDayDuration))

			if inGrace {
				lease, err := st.GetVMLease(ctx, testClusterName, 101)
				if err != nil {
					t.Fatalf("GetVMLease: %v", err)
				}

				if ok, err := st.StartLeaseGrace(ctx, lease, now.Add(-20*leaseDayDuration)); err != nil || !ok {
					t.Fatalf("StartLeaseGrace = %v, %v", ok, err)
				}
			}

			writer := extendingWriter{Cluster: fake, extend: func() {
				if err := st.ExtendVMLease(ctx, testClusterName, 101, now.Add(leaseDayDuration)); err != nil {
					t.Errorf("ExtendVMLease: %v", err)
				}
			}}

			if got := vm.SweepExpiredLeases(ctx, leaseSweepDeps(st, buildResolveIndex(t), writer, nil), now); got != 0 {
				t.Errorf("deleted = %d, want 0", got)
			}

			if !vmPresent(t, fake, 101) || vmStatus(t, fake, 101) != cluster.VMRunning {
				t.Error("the extended VM must keep running")
			}

			if got := graceStart(t, st, 101); !got.IsZero() {
				t.Errorf("grace start = %v, want none", got)
			}
		})
	}
}

// failedStopTask accepts the stop, whose task then fails.
type failedStopTask struct{ *clustertest.Cluster }

func (failedStopTask) TaskStatus(context.Context, string) (cluster.TaskStatus, error) {
	return cluster.TaskStatus{State: cluster.TaskError, ExitMessage: "timeout"}, nil
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_FailedStopStartsNoGrace(t *testing.T) {
	for name, wrap := range map[string]func(*clustertest.Cluster) cluster.Writer{
		"refused": func(fake *clustertest.Cluster) cluster.Writer {
			return failingWriter{Cluster: fake, actionErr: errors.New("stop refused")}
		},
		"task failed": func(fake *clustertest.Cluster) cluster.Writer { return failedStopTask{fake} },
	} {
		t.Run(name, func(t *testing.T) {
			writer := wrap(startedCluster(t))
			st := bulkTestStore(t)
			enableGrace(t, st)

			now := time.Now().UTC()
			setLease(t, st, 101, now.Add(-leaseDayDuration))
			vm.SweepExpiredLeases(context.Background(), leaseSweepDeps(st, buildResolveIndex(t), writer, nil), now)

			if got := graceStart(t, st, 101); !got.IsZero() {
				t.Errorf("grace start = %v, want none so the next sweep stops again", got)
			}
		})
	}
}

// The checks that protect a VM from deletion protect it from the stop too.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_UnmatchedVMNotStopped(t *testing.T) {
	for name, change := range map[string]func(*store.VMLease){
		"other pool":    func(lease *store.VMLease) { lease.Pool = "pool-previous" },
		"other machine": func(lease *store.VMLease) { lease.Identity = "uuid:other" },
		"unbound":       func(lease *store.VMLease) { lease.Identity = "" },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			fake := startedCluster(t)
			st := bulkTestStore(t)
			enableGrace(t, st)

			now := time.Now().UTC()
			setLease(t, st, 101, now.Add(-leaseDayDuration))

			lease, err := st.GetVMLease(ctx, testClusterName, 101)
			if err != nil {
				t.Fatalf("GetVMLease: %v", err)
			}

			change(&lease)

			if err := st.SetVMLease(ctx, lease); err != nil {
				t.Fatalf("SetVMLease: %v", err)
			}

			vm.SweepExpiredLeases(ctx, leaseSweepDeps(st, buildResolveIndex(t), fake, nil), now)

			if got := vmStatus(t, fake, 101); got != cluster.VMRunning {
				t.Errorf("status = %q, want running", got)
			}
		})
	}
}

// Turning leases off cancels a running grace period. Turned on again long
// after, the owner gets a new one instead of losing a VM that is in use.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_LeasesOffCancelGrace(t *testing.T) {
	ctx := context.Background()
	fake := startedCluster(t)
	st := bulkTestStore(t)
	enableGrace(t, st)

	now := time.Now().UTC().Truncate(time.Second)
	setLease(t, st, 101, now.Add(-leaseDayDuration))

	deps := leaseSweepDeps(st, buildResolveIndex(t), fake, nil)
	vm.SweepExpiredLeases(ctx, deps, now)

	enableLeases(t, st, 0)
	vm.SweepExpiredLeases(ctx, deps, now.Add(leaseDayDuration))
	startVM(t, fake, 101)

	enableGrace(t, st)

	later := now.Add(60 * leaseDayDuration)
	if got := vm.SweepExpiredLeases(ctx, deps, later); got != 0 {
		t.Fatalf("deleted = %d, want a new grace period", got)
	}

	if got := vmStatus(t, fake, 101); got != cluster.VMStopped {
		t.Errorf("status = %q, want stopped", got)
	}

	if got := graceStart(t, st, 101); !got.Equal(later) {
		t.Errorf("grace start = %v, want %v", got, later)
	}
}
