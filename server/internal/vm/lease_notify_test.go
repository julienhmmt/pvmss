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

// leaseWebhook turns the webhook on for the given events, all by default.
func leaseWebhook(t *testing.T, st *store.Store, events ...string) {
	t.Helper()

	if len(events) == 0 {
		events = store.NotificationEvents()
	}

	// The first call creates webhook 1, later ones replace it.
	var id int64
	if _, err := st.Webhook(t.Context(), 1); err == nil {
		id = 1
	}

	if _, err := st.SaveWebhook(t.Context(), store.WebhookUpdate{ID: id, Enabled: true, Format: "json", Events: events}); err != nil {
		t.Fatalf("SaveWebhook: %v", err)
	}
}

func queued(t *testing.T, st *store.Store) []store.Delivery {
	t.Helper()

	rows, err := st.RecentDeliveries(t.Context(), 100)
	if err != nil {
		t.Fatalf("RecentDeliveries: %v", err)
	}

	return rows
}

func wantEvents(t *testing.T, st *store.Store, want ...string) []store.Delivery {
	t.Helper()

	rows := queued(t, st)
	if len(rows) != len(want) {
		t.Fatalf("queued %d notifications, want %d: %+v", len(rows), len(want), rows)
	}

	// The newest row comes first.
	for i, event := range want {
		if got := rows[len(rows)-1-i].Event; got != event {
			t.Fatalf("notification %d = %q, want %q", i, got, event)
		}
	}

	return rows
}

type leaseCase struct {
	st   *store.Store
	fake *clustertest.Cluster
	deps vm.LeaseSweepDeps
	now  time.Time
}

// newLeaseCase is a cluster with 30-day leases, a first warning after 23 days
// and a grace period, where VM 101 expires in the given time.
func newLeaseCase(t *testing.T, expiresIn time.Duration) leaseCase {
	t.Helper()

	fake := startedCluster(t)
	st := bulkTestStore(t)
	enableGrace(t, st)

	now := time.Now().UTC().Truncate(time.Second)
	setLease(t, st, 101, now.Add(expiresIn))

	return leaseCase{st: st, fake: fake, deps: leaseSweepDeps(st, buildResolveIndex(t), fake, nil), now: now}
}

func (c leaseCase) sweep(t *testing.T, after time.Duration) int {
	t.Helper()

	return vm.SweepExpiredLeases(t.Context(), c.deps, c.now.Add(after))
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_ExpiringOncePerLeaseDate(t *testing.T) {
	c := newLeaseCase(t, 5*leaseDayDuration)
	leaseWebhook(t, c.st)

	c.sweep(t, 0)

	data := wantEvents(t, c.st, store.EventLeaseExpiring)[0].Data
	machine, _ := buildResolveIndex(t).Lookup(testClusterName, 101)

	want := store.NotificationData{
		Cluster: testClusterName, Pool: machine.Pool, VMID: 101, VMName: machine.Name,
		ExpiresAt: c.now.Add(5 * leaseDayDuration).Format(time.RFC3339),
	}
	if data != want {
		t.Errorf("data = %+v, want %+v", data, want)
	}

	// The last day is the same lease date: no second event, even once the
	// queue has forgotten the first one.
	if err := c.st.PruneDeliveries(t.Context(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	c.sweep(t, leaseDayDuration)
	c.sweep(t, 4*leaseDayDuration+leaseDayDuration/2)
	wantEvents(t, c.st)

	// An extension is a new date.
	if err := c.st.ExtendVMLease(t.Context(), testClusterName, 101, c.now.Add(10*leaseDayDuration)); err != nil {
		t.Fatal(err)
	}

	c.sweep(t, 2*leaseDayDuration)
	wantEvents(t, c.st)
	c.sweep(t, 4*leaseDayDuration)
	wantEvents(t, c.st, store.EventLeaseExpiring)
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_NothingBeforeTheWarning(t *testing.T) {
	c := newLeaseCase(t, 20*leaseDayDuration)
	leaseWebhook(t, c.st)
	c.sweep(t, 0)
	wantEvents(t, c.st)
}

// The stop is reported with the deletion date; the deletion itself is not a
// second expiry.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_ExpiredOnceWithGrace(t *testing.T) {
	c := newLeaseCase(t, leaseDayDuration/2)
	leaseWebhook(t, c.st)

	c.sweep(t, 0)
	c.sweep(t, leaseDayDuration)

	data := wantEvents(t, c.st, store.EventLeaseExpiring, store.EventLeaseExpired)[0].Data
	if data.Action != vm.LeaseActionStopped || data.DeletesAt != c.now.Add((1+testGraceDays)*leaseDayDuration).Format(time.RFC3339) {
		t.Errorf("data = %+v", data)
	}

	c.sweep(t, 2*leaseDayDuration)

	if got := c.sweep(t, (1+testGraceDays)*leaseDayDuration); got != 1 {
		t.Fatalf("deleted = %d, want 1", got)
	}

	wantEvents(t, c.st, store.EventLeaseExpiring, store.EventLeaseExpired)
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_ExpiredWithoutGraceSaysDeleted(t *testing.T) {
	c := newLeaseCase(t, -leaseDayDuration)
	enableLeases(t, c.st, 30)
	leaseWebhook(t, c.st)

	if got := c.sweep(t, 0); got != 1 {
		t.Fatalf("deleted = %d, want 1", got)
	}

	data := wantEvents(t, c.st, store.EventLeaseExpired)[0].Data
	if data.Action != vm.LeaseActionDeleted || data.DeletesAt != "" || data.VMName == "" || data.VMID != 101 {
		t.Errorf("data = %+v", data)
	}
}

// Leases turned off and on again restart the grace period of the same date.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_RestartedGraceStaysQuiet(t *testing.T) {
	for name, grace := range map[string]bool{"grace again": true, "deleted at once": false} {
		t.Run(name, func(t *testing.T) {
			c := newLeaseCase(t, -leaseDayDuration)
			leaseWebhook(t, c.st)
			c.sweep(t, 0)
			wantEvents(t, c.st, store.EventLeaseExpired)

			enableLeases(t, c.st, 0)
			c.sweep(t, leaseDayDuration)

			if err := c.st.PruneDeliveries(t.Context(), time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}

			if enableLeases(t, c.st, 30); grace {
				enableGrace(t, c.st)
			}

			c.sweep(t, 40*leaseDayDuration)
			wantEvents(t, c.st)
		})
	}
}

// Off or not selected: nothing is queued, and nothing is marked as sent, so
// the lease is reported once the event is selected.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_OnlyWhenSelected(t *testing.T) {
	c := newLeaseCase(t, 2*leaseDayDuration)
	c.sweep(t, 0)
	leaseWebhook(t, c.st, store.EventLeaseExpired)
	c.sweep(t, 0)
	wantEvents(t, c.st)

	leaseWebhook(t, c.st, store.EventLeaseExpiring)
	c.sweep(t, 0)
	wantEvents(t, c.st, store.EventLeaseExpiring)

	c.sweep(t, 3*leaseDayDuration)
	wantEvents(t, c.st, store.EventLeaseExpiring)

	leaseWebhook(t, c.st)
	c.sweep(t, 4*leaseDayDuration)
	wantEvents(t, c.st, store.EventLeaseExpiring, store.EventLeaseExpired)
}

// A sweep that must not act on a lease reports nothing about it either.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_QuietWhenSweepDoesNotAct(t *testing.T) {
	const soon, over = 2 * leaseDayDuration, -leaseDayDuration

	cases := map[string]struct {
		expiresIn time.Duration
		change    func(t *testing.T, c *leaseCase)
	}{
		"paused, expiring": {soon, func(_ *testing.T, c *leaseCase) { c.deps.Paused = func(context.Context) bool { return true } }},
		"paused, expired":  {over, func(_ *testing.T, c *leaseCase) { c.deps.Paused = func(context.Context) bool { return true } }},
		"paused during the sweep": {soon, func(_ *testing.T, c *leaseCase) {
			asked := 0
			c.deps.Paused = func(context.Context) bool {
				asked++

				return asked > 1
			}
		}},
		"leases off": {soon, func(t *testing.T, c *leaseCase) {
			t.Helper()
			enableLeases(t, c.st, 0)
		}},
		"cluster unreachable": {soon, func(_ *testing.T, c *leaseCase) {
			c.deps.Refresh = func(context.Context, string) (time.Time, error) { return time.Time{}, errors.New("unreachable") }
		}},
		"other pool": {soon, func(t *testing.T, c *leaseCase) {
			t.Helper()

			lease, err := c.st.GetVMLease(t.Context(), testClusterName, 101)
			if err != nil {
				t.Fatal(err)
			}

			lease.Pool = previousPool
			if err := c.st.SetVMLease(t.Context(), lease); err != nil {
				t.Fatal(err)
			}
		}},
		"vm gone": {soon, func(t *testing.T, c *leaseCase) {
			t.Helper()

			if err := c.st.DeleteVMLease(t.Context(), testClusterName, 101); err != nil {
				t.Fatal(err)
			}

			setLease(t, c.st, 999999, c.now.Add(soon))
		}},
		"stop refused": {over, func(_ *testing.T, c *leaseCase) {
			writer := failingWriter{Cluster: c.fake, actionErr: errors.New("stop refused")}
			c.deps.Writer = func(string) (cluster.Writer, error) { return writer, nil }
		}},
		"extended meanwhile": {over, func(t *testing.T, c *leaseCase) {
			t.Helper()

			writer := extendingWriter{Cluster: c.fake, extend: func() {
				if err := c.st.ExtendVMLease(t.Context(), testClusterName, 101, c.now.Add(20*leaseDayDuration)); err != nil {
					t.Error(err)
				}
			}}
			c.deps.Writer = func(string) (cluster.Writer, error) { return writer, nil }
		}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := newLeaseCase(t, tc.expiresIn)
			leaseWebhook(t, c.st)
			tc.change(t, &c)
			c.sweep(t, 0)
			wantEvents(t, c.st)
		})
	}
}

// A maintenance only delays the events.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_SentAfterPause(t *testing.T) {
	c := newLeaseCase(t, leaseDayDuration)
	leaseWebhook(t, c.st)

	paused := true
	c.deps.Paused = func(context.Context) bool { return paused }
	c.sweep(t, 0)

	paused = false

	c.sweep(t, 2*leaseDayDuration)
	wantEvents(t, c.st, store.EventLeaseExpired)
}

//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_QueueFailureDoesNotBlock(t *testing.T) {
	for name, grace := range map[string]bool{"stop": true, "deletion": false} {
		t.Run(name, func(t *testing.T) {
			c := newLeaseCase(t, -leaseDayDuration)
			leaseWebhook(t, c.st)

			if !grace {
				enableLeases(t, c.st, 30)
			}

			if _, err := c.st.DB().ExecContext(t.Context(), `DROP TABLE notification_outbox`); err != nil {
				t.Fatal(err)
			}

			c.sweep(t, 0)

			if grace && vmStatus(t, c.fake, 101) != cluster.VMStopped {
				t.Error("the VM must be stopped")
			}

			if !grace && vmPresent(t, c.fake, 101) {
				t.Error("the VM must be deleted")
			}
		})
	}
}

// The stop was never reported, so the deletion is.
//
//nolint:paralleltest // serial: shared fake VM fixture
func TestLeaseNotify_UnreportedStopReportsDeletion(t *testing.T) {
	c := newLeaseCase(t, -leaseDayDuration)
	c.sweep(t, 0)
	leaseWebhook(t, c.st)

	if got := c.sweep(t, testGraceDays*leaseDayDuration); got != 1 {
		t.Fatalf("deleted = %d, want 1", got)
	}

	if data := wantEvents(t, c.st, store.EventLeaseExpired)[0].Data; data.Action != vm.LeaseActionDeleted {
		t.Errorf("data = %+v", data)
	}
}
