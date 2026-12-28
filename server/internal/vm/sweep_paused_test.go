package vm_test

import (
	"context"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

// A maintenance that starts mid-sweep stops the deletions left.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_PausedKeepsVMAndLease(t *testing.T) {
	for name, allowed := range map[string]int{"before the sweep": 0, "during the sweep": 1} {
		t.Run(name, func(t *testing.T) {
			fake := actionsIndex(t)
			st := bulkTestStore(t)
			enableLeases(t, st, 30)

			now := time.Now().UTC()
			setLease(t, st, 101, now.Add(-leaseDayDuration))

			deps := leaseSweepDeps(st, buildResolveIndex(t), fake, nil)
			asked := 0
			deps.Paused = func(context.Context) bool {
				asked++

				return asked > allowed
			}

			if got := vm.SweepExpiredLeases(context.Background(), deps, now); got != 0 {
				t.Fatalf("deleted = %d, want 0 while paused", got)
			}

			if !leaseExists(t, st, 101) || !vmPresent(t, fake, 101) {
				t.Fatal("a paused sweep removed the VM or its lease")
			}
		})
	}
}

func TestSweepSnapshots_PausedRecordsNothing(t *testing.T) {
	t.Parallel()

	st := &sweepStore{schedules: []store.SnapshotSchedule{dueDaily(100)}}
	client := &sweepClient{}
	deps := sweepDeps(st, sweepClients{client: client}, sweepCase{schedule: dueDaily(100)})
	deps.Paused = func(context.Context) bool { return true }

	vm.SweepSnapshots(context.Background(), deps)

	if len(client.created) != 0 || len(st.failures) != 0 || len(st.marked) != 0 {
		t.Fatalf("paused sweep acted: created %v, failures %v, marked %v", client.created, st.failures, st.marked)
	}
}

// A maintenance holds the stop that starts a grace period too.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestSweep_PausedStopsNoVM(t *testing.T) {
	fake := startedCluster(t)
	st := bulkTestStore(t)
	enableGrace(t, st)

	now := time.Now().UTC()
	setLease(t, st, 101, now.Add(-leaseDayDuration))

	paused := true
	deps := leaseSweepDeps(st, buildResolveIndex(t), fake, nil)
	deps.Paused = func(context.Context) bool { return paused }

	vm.SweepExpiredLeases(context.Background(), deps, now)

	if status := vmStatus(t, fake, 101); status != cluster.VMRunning || !graceStart(t, st, 101).IsZero() {
		t.Fatalf("paused sweep acted: status %q, grace %v", status, graceStart(t, st, 101))
	}

	paused = false

	vm.SweepExpiredLeases(context.Background(), deps, now)

	if status := vmStatus(t, fake, 101); status != cluster.VMStopped || graceStart(t, st, 101).IsZero() {
		t.Fatalf("resumed sweep did not start the grace period: status %q", status)
	}
}
