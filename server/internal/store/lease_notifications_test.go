package store_test

import (
	"pvmss/server/internal/store"
	"testing"
	"time"
)

func leaseNotificationCase(t *testing.T) (*store.Store, store.VMLease, time.Time) {
	t.Helper()

	st := notificationStore(t)
	enableWebhook(t, st)

	now := time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC)
	lease := store.VMLease{Cluster: "c1", VMID: 101, Pool: "p1", ExpiresAt: now.Add(48 * time.Hour)}

	if err := st.SetVMLease(t.Context(), lease); err != nil {
		t.Fatal(err)
	}

	return st, lease, now
}

func TestNotifyLease_OncePerKindAndDate(t *testing.T) {
	t.Parallel()

	st, lease, now := leaseNotificationCase(t)

	for range 2 {
		st.NotifyLease(t.Context(), store.EventLeaseExpiring, lease, store.NotificationData{VMName: "web"}, now)
	}

	rows := recent(t, st)
	if len(rows) != 1 {
		t.Fatalf("queued %d, want 1", len(rows))
	}

	want := store.NotificationData{Cluster: "c1", Pool: "p1", VMID: 101, VMName: "web", ExpiresAt: "2030-01-12T12:00:00Z"}
	if rows[0].Event != store.EventLeaseExpiring || rows[0].Data != want {
		t.Fatalf("notification = %+v", rows[0])
	}

	for range 2 {
		st.NotifyLease(t.Context(), store.EventLeaseExpired, lease, store.NotificationData{}, now.Add(72*time.Hour))
	}

	if got := len(recent(t, st)); got != 2 {
		t.Fatalf("queued %d, want one of each kind", got)
	}
}

// The mark is on the lease: neither the purge of the queue nor a new cluster
// name sends the event again.
func TestNotifyLease_SurvivesPruneAndRename(t *testing.T) {
	t.Parallel()

	st, lease, now := leaseNotificationCase(t)
	createTestCluster(t, st, lease.Cluster)
	st.NotifyLease(t.Context(), store.EventLeaseExpiring, lease, store.NotificationData{}, now)

	if err := st.PruneDeliveries(t.Context(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	if err := st.RenameCluster(t.Context(), lease.Cluster, "c2"); err != nil {
		t.Fatal(err)
	}

	renamed, err := st.GetVMLease(t.Context(), "c2", lease.VMID)
	if err != nil {
		t.Fatal(err)
	}

	st.NotifyLease(t.Context(), store.EventLeaseExpiring, renamed, store.NotificationData{}, now)

	if rows := recent(t, st); len(rows) != 0 {
		t.Fatalf("sent again: %+v", rows)
	}
}

// The caller's copy of the lease is outdated once the owner extends it.
func TestNotifyLease_ExtensionWins(t *testing.T) {
	t.Parallel()

	st, lease, now := leaseNotificationCase(t)

	next := lease.ExpiresAt.Add(24 * time.Hour)
	if err := st.ExtendVMLease(t.Context(), lease.Cluster, lease.VMID, next); err != nil {
		t.Fatal(err)
	}

	st.NotifyLease(t.Context(), store.EventLeaseExpiring, lease, store.NotificationData{}, now)

	if rows := recent(t, st); len(rows) != 0 {
		t.Fatalf("outdated date sent: %+v", rows)
	}

	lease.ExpiresAt = next
	st.NotifyLease(t.Context(), store.EventLeaseExpiring, lease, store.NotificationData{}, now)

	if rows := recent(t, st); len(rows) != 1 {
		t.Fatalf("queued %d for the new date, want 1", len(rows))
	}
}

// A lease that could not be queued is not marked, so the next sweep retries.
func TestNotifyLease_FailureLeavesNoMark(t *testing.T) {
	t.Parallel()

	st, lease, now := leaseNotificationCase(t)

	if _, err := st.DB().ExecContext(t.Context(), `ALTER TABLE notification_outbox RENAME TO hidden`); err != nil {
		t.Fatal(err)
	}

	st.NotifyLease(t.Context(), store.EventLeaseExpiring, lease, store.NotificationData{}, now)

	if _, err := st.DB().ExecContext(t.Context(), `ALTER TABLE hidden RENAME TO notification_outbox`); err != nil {
		t.Fatal(err)
	}

	st.NotifyLease(t.Context(), store.EventLeaseExpiring, lease, store.NotificationData{}, now)

	if got := len(recent(t, st)); got != 1 {
		t.Fatalf("queued %d after the retry, want 1", got)
	}
}
