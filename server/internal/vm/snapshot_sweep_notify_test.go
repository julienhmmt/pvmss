package vm_test

import (
	"context"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

func sweepNotifications(t *testing.T, c sweepCase, passes int) []store.Notification {
	t.Helper()

	client := c.client
	if client == nil {
		client = &sweepClient{}
	}

	var sent []store.Notification

	deps := sweepDeps(&sweepStore{schedules: []store.SnapshotSchedule{c.schedule}}, sweepClients{client: client}, c)
	deps.Notify = func(_ context.Context, n store.Notification) { sent = append(sent, n) }

	for range passes {
		vm.SweepSnapshots(t.Context(), deps)
	}

	return sent
}

func TestSweepNotifiesMissedSnapshot(t *testing.T) {
	t.Parallel()

	sent := sweepNotifications(t, sweepCase{schedule: dueDaily(100), fresh: true, client: &sweepClient{statusErr: errBoom}}, 2)
	if len(sent) != 2 || sent[0].Key != sent[1].Key {
		t.Fatalf("retries of one missed snapshot must share a key: %+v", sent)
	}

	if sent[0].Event != store.EventSnapshotFailed || sent[0].Data.VMID != 100 || sent[0].Data.Failure != vm.ScheduleFailureUnavailable {
		t.Fatalf("notification = %+v", sent[0])
	}
}

// The cluster outage has its own notification.
func TestSweepStaysQuietWhenClusterIsDown(t *testing.T) {
	t.Parallel()

	if sent := sweepNotifications(t, sweepCase{schedule: dueDaily(100)}, 1); len(sent) != 0 {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestSweepSuccessNotifiesNothing(t *testing.T) {
	t.Parallel()

	if sent := sweepNotifications(t, sweepCase{schedule: dueDaily(100), fresh: true}, 1); len(sent) != 0 {
		t.Fatalf("sent = %+v", sent)
	}
}

// Each missed snapshot is reported, whether or not the schedule ever ran.
func TestSweepNotifiesEachMissedInterval(t *testing.T) {
	t.Parallel()

	ran := dueDaily(100)
	ran.LastRunAt = sweepNow.Add(-25 * time.Hour)

	for name, schedule := range map[string]store.SnapshotSchedule{"never ran": dueDaily(100), "ran before": ran} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c := sweepCase{schedule: schedule, fresh: true}
			now := sweepNow
			keys := map[string]bool{}

			deps := sweepDeps(&sweepStore{schedules: []store.SnapshotSchedule{schedule}}, sweepClients{client: &sweepClient{statusErr: errBoom}}, c)
			deps.Now = func() time.Time { return now }
			deps.Notify = func(_ context.Context, n store.Notification) { keys[n.Key] = true }

			for day := 1; day <= 3; day++ {
				vm.SweepSnapshots(t.Context(), deps)
				vm.SweepSnapshots(t.Context(), deps)

				if len(keys) != day {
					t.Fatalf("day %d: %d keys, want one per missed snapshot", day, len(keys))
				}

				now = now.Add(24 * time.Hour)
			}
		})
	}
}
