package store_test

import (
	"context"
	"database/sql"
	"errors"
	"pvmss/server/internal/store"
	"testing"
	"time"
)

//nolint:paralleltest // serial: shared database fixture
func TestVMLease_SetGetDeleteRoundTrip(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()
	expires := time.Date(2030, 5, 1, 12, 0, 0, 0, time.UTC)

	if _, err := st.GetVMLease(ctx, testStoreCluster, 101); !errors.Is(err, store.ErrLeaseNotFound) {
		t.Fatalf("GetVMLease before set err = %v, want ErrLeaseNotFound", err)
	}

	if err := st.SetVMLease(ctx, store.VMLease{Cluster: testStoreCluster, VMID: 101, ExpiresAt: expires}); err != nil {
		t.Fatalf("SetVMLease: %v", err)
	}

	got, err := st.GetVMLease(ctx, testStoreCluster, 101)
	if err != nil {
		t.Fatalf("GetVMLease: %v", err)
	}

	if !got.ExpiresAt.Equal(expires) {
		t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, expires)
	}

	next := expires.AddDate(0, 1, 0)
	if err := st.SetVMLease(ctx, store.VMLease{Cluster: testStoreCluster, VMID: 101, ExpiresAt: next}); err != nil {
		t.Fatalf("SetVMLease replace: %v", err)
	}

	if got, _ := st.GetVMLease(ctx, testStoreCluster, 101); !got.ExpiresAt.Equal(next) {
		t.Errorf("replaced ExpiresAt = %v, want %v", got.ExpiresAt, next)
	}

	if err := st.DeleteVMLease(ctx, testStoreCluster, 101); err != nil {
		t.Fatalf("DeleteVMLease: %v", err)
	}

	if err := st.DeleteVMLease(ctx, testStoreCluster, 101); err != nil {
		t.Fatalf("DeleteVMLease absent row: %v", err)
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestVMLease_ListExpiredIsStrictlyBeforeNow(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()
	now := time.Date(2030, 1, 10, 0, 0, 0, 0, time.UTC)

	for vmid, expires := range map[int]time.Time{
		1: now.Add(-time.Hour),
		2: now,
		3: now.Add(time.Hour),
	} {
		if err := st.SetVMLease(ctx, store.VMLease{Cluster: testStoreCluster, VMID: vmid, ExpiresAt: expires}); err != nil {
			t.Fatalf("SetVMLease(%d): %v", vmid, err)
		}
	}

	expired, err := st.ListExpiredVMLeases(ctx, testStoreCluster, now)
	if err != nil {
		t.Fatalf("ListExpiredVMLeases: %v", err)
	}

	if len(expired) != 1 || expired[0].VMID != 1 {
		t.Errorf("expired = %+v, want only VM 1 (expiry == now is not expired)", expired)
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestPolicyRow_LeaseDaysRoundTrip(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()

	row := samplePolicyRow(testStoreCluster)
	row.LeaseDays = 30

	if err := st.UpsertPolicyRow(ctx, row); err != nil {
		t.Fatalf("UpsertPolicyRow: %v", err)
	}

	got, err := st.PolicyRow(ctx, testStoreCluster)
	if err != nil {
		t.Fatalf("PolicyRow: %v", err)
	}

	if got.LeaseDays != 30 {
		t.Errorf("LeaseDays = %d, want 30", got.LeaseDays)
	}
}

// graceLease stores one expired lease and returns it with a function that tries
// to start its grace period from a given earlier read.
func graceLease(t *testing.T, st *store.Store, stopped time.Time) (store.VMLease, func(store.VMLease) bool) {
	t.Helper()

	lease := store.VMLease{Cluster: testStoreCluster, VMID: 101, ExpiresAt: stopped.Add(-5 * time.Hour), Identity: "uuid:a"}
	if err := st.SetVMLease(context.Background(), lease); err != nil {
		t.Fatalf("SetVMLease: %v", err)
	}

	return lease, func(from store.VMLease) bool {
		t.Helper()

		started, err := st.StartLeaseGrace(context.Background(), from, stopped)
		if err != nil {
			t.Fatalf("StartLeaseGrace: %v", err)
		}

		return started
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestVMLease_StartGrace(t *testing.T) {
	st := openClusterStore(t)
	stopped := time.Date(2030, 1, 1, 5, 0, 0, 0, time.UTC)
	lease, start := graceLease(t, st, stopped)

	extended, replaced := lease, lease
	extended.ExpiresAt = lease.ExpiresAt.Add(time.Hour)
	replaced.Identity = "uuid:b"

	if start(extended) || start(replaced) {
		t.Fatal("a lease that changed since it was read must not enter its grace period")
	}

	if !start(lease) {
		t.Fatal("grace period not started")
	}

	if start(lease) {
		t.Error("a running grace period must not restart")
	}

	all, err := st.ListVMLeases(context.Background(), testStoreCluster)
	if err != nil || len(all) != 1 || !all[0].GraceStartedAt.Equal(stopped) {
		t.Fatalf("leases = %+v, err = %v, want the grace start", all, err)
	}
}

// An extension and a new lease on the same VMID both end the grace period.
//
//nolint:paralleltest // serial: shared database fixture
func TestVMLease_GraceEnds(t *testing.T) {
	ctx := context.Background()
	st := openClusterStore(t)
	lease, start := graceLease(t, st, time.Date(2030, 1, 1, 5, 0, 0, 0, time.UTC))

	for name, end := range map[string]func() error{
		"extension": func() error { return st.ExtendVMLease(ctx, lease.Cluster, lease.VMID, lease.ExpiresAt) },
		"new lease": func() error { return st.SetVMLease(ctx, lease) },
	} {
		if !start(lease) {
			t.Fatalf("%s: grace period not started", name)
		}

		if err := end(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if got, err := st.GetVMLease(ctx, lease.Cluster, lease.VMID); err != nil || !got.GraceStartedAt.IsZero() {
			t.Errorf("%s: lease = %+v, err = %v, want no grace period", name, got, err)
		}
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestVMLease_ExtendAndIdentity(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()

	if err := st.ExtendVMLease(ctx, testStoreCluster, 777, time.Now()); !errors.Is(err, store.ErrLeaseNotFound) {
		t.Fatalf("ExtendVMLease on missing row = %v, want ErrLeaseNotFound", err)
	}

	if err := st.SetLeaseIdentity(ctx, testStoreCluster, 777, "x"); !errors.Is(err, store.ErrLeaseNotFound) {
		t.Fatalf("SetLeaseIdentity on missing row = %v, want ErrLeaseNotFound", err)
	}

	if err := st.SetVMLease(ctx, store.VMLease{Cluster: testStoreCluster, VMID: 777, ExpiresAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("SetVMLease: %v", err)
	}

	// An extension must reset the notified flag so the new expiry warns fresh.
	if _, err := st.DB().ExecContext(ctx, `UPDATE vm_leases SET notified_at = '2030-01-01T00:00:00Z' WHERE cluster = ? AND vmid = ?`, testStoreCluster, 777); err != nil {
		t.Fatalf("set notified_at: %v", err)
	}

	extended := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := st.ExtendVMLease(ctx, testStoreCluster, 777, extended); err != nil {
		t.Fatalf("ExtendVMLease: %v", err)
	}

	got, err := st.GetVMLease(ctx, testStoreCluster, 777)
	if err != nil {
		t.Fatalf("GetVMLease: %v", err)
	}

	if !got.ExpiresAt.Equal(extended) {
		t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, extended)
	}

	var notified sql.NullString
	if err := st.DB().QueryRowContext(ctx, `SELECT notified_at FROM vm_leases WHERE cluster = ? AND vmid = ?`, testStoreCluster, 777).Scan(&notified); err != nil {
		t.Fatalf("read notified_at: %v", err)
	}

	if notified.Valid {
		t.Errorf("notified_at = %v, want NULL after extension", notified.String)
	}

	if err := st.SetLeaseIdentity(ctx, testStoreCluster, 777, "qemu:777:abc"); err != nil {
		t.Fatalf("SetLeaseIdentity: %v", err)
	}

	got, err = st.GetVMLease(ctx, testStoreCluster, 777)
	if err != nil {
		t.Fatalf("GetVMLease after bind: %v", err)
	}

	if got.Identity != "qemu:777:abc" {
		t.Errorf("Identity = %q, want bound value", got.Identity)
	}
}
