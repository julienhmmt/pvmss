package store_test

import (
	"context"
	"database/sql"
	"errors"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/store"
	"testing"
	"time"
)

func addAnnouncement(t *testing.T, st *store.Store, row store.Announcement) store.Announcement {
	t.Helper()

	if row.Severity == "" {
		row.Severity = "warning"
	}

	created, err := st.CreateAnnouncement(context.Background(), row)
	if err != nil {
		t.Fatalf("CreateAnnouncement: %v", err)
	}

	return created
}

func assertMaintenance(t *testing.T, st *store.Store, now time.Time, want store.Maintenance) {
	t.Helper()

	got, err := st.MaintenanceAt(context.Background(), now)
	if err != nil || got.Active != want.Active || got.Message != want.Message || !got.EndsAt.Equal(want.EndsAt) {
		t.Fatalf("MaintenanceAt = %+v, %v; want %+v", got, err, want)
	}
}

func assertLeasesPaused(t *testing.T, st *store.Store, now time.Time, want bool) {
	t.Helper()

	got, err := st.LeaseDeletionsPausedAt(context.Background(), now)
	if err != nil || got != want {
		t.Fatalf("LeaseDeletionsPausedAt(%s) = %v, %v; want %v", now, got, err, want)
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestAnnouncement_CRUD(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()
	start := time.Date(2027, 1, 2, 20, 0, 0, 0, time.UTC)

	row := addAnnouncement(t, st, store.Announcement{Message: "hello", StartsAt: start, EndsAt: start.Add(time.Hour), Enabled: true, ShowOnLogin: true, Dismissible: true, UpdatedBy: "admin"})

	read, err := st.Announcement(ctx, row.ID)
	if err != nil || read != row {
		t.Fatalf("Announcement = %+v, %v; want %+v", read, err, row)
	}

	changed := row
	changed.Message = "changed"
	changed.EndsAt = time.Time{}

	before, after, err := st.UpdateAnnouncement(ctx, changed)
	if err != nil || before != row || after.Message != "changed" {
		t.Fatalf("UpdateAnnouncement = %+v, %+v, %v", before, after, err)
	}

	rows, err := st.ListAnnouncements(ctx)
	if err != nil || len(rows) != 1 || rows[0] != after {
		t.Fatalf("ListAnnouncements = %+v, %v", rows, err)
	}

	if _, err := st.DeleteAnnouncement(ctx, row.ID); err != nil {
		t.Fatalf("DeleteAnnouncement: %v", err)
	}

	if _, err := st.DeleteAnnouncement(ctx, row.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second delete err = %v, want sql.ErrNoRows", err)
	}

	if _, _, err := st.UpdateAnnouncement(ctx, changed); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("update of a deleted row err = %v, want sql.ErrNoRows", err)
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestMaintenance_FollowsDates(t *testing.T) {
	st := openClusterStore(t)
	start := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	end := start.Add(2 * time.Hour)

	addAnnouncement(t, st, store.Announcement{Message: "banner", Enabled: true})
	addAnnouncement(t, st, store.Announcement{Message: "off", BlocksAccess: true})
	addAnnouncement(t, st, store.Announcement{Message: "planned", BlocksAccess: true, Enabled: true, StartsAt: start, EndsAt: end})

	on := store.Maintenance{Active: true, Message: "planned", EndsAt: end}

	assertMaintenance(t, st, start.Add(-time.Second), store.Maintenance{})
	assertMaintenance(t, st, start, on)
	assertMaintenance(t, st, end.Add(-time.Second), on)
	assertMaintenance(t, st, end, store.Maintenance{})

	// An overlapping one without an end wins: the expected end is unknown.
	addAnnouncement(t, st, store.Announcement{Message: "open", BlocksAccess: true, Enabled: true, StartsAt: start})
	assertMaintenance(t, st, start, store.Maintenance{Active: true, Message: "open"})
}

//nolint:paralleltest // serial: shared database fixture
func TestMaintenance_LeaseGraceAfterScheduledEnd(t *testing.T) {
	st := openClusterStore(t)
	start := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	end := start.Add(time.Hour)

	assertLeasesPaused(t, st, start, false)

	addAnnouncement(t, st, store.Announcement{Message: "planned", BlocksAccess: true, Enabled: true, StartsAt: start, EndsAt: end})

	assertLeasesPaused(t, st, start.Add(-time.Second), false)
	assertLeasesPaused(t, st, start, true)
	assertLeasesPaused(t, st, end.Add(23*time.Hour), true)
	assertLeasesPaused(t, st, end.Add(store.LeaseGraceAfterMaintenance), false)
}

// The grace period survives every way to end a maintenance by hand.
//
//nolint:paralleltest // serial: database fixtures
func TestMaintenance_LeaseGraceAfterManualEnd(t *testing.T) {
	ctx := context.Background()

	for name, end := range map[string]func(*store.Store, store.Announcement) error{
		"switched off": func(st *store.Store, row store.Announcement) error {
			row.Enabled = false
			_, _, err := st.UpdateAnnouncement(ctx, row)

			return err
		},
		"no longer blocking": func(st *store.Store, row store.Announcement) error {
			row.BlocksAccess = false
			_, _, err := st.UpdateAnnouncement(ctx, row)

			return err
		},
		"deleted": func(st *store.Store, row store.Announcement) error {
			_, err := st.DeleteAnnouncement(ctx, row.ID)

			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := openClusterStore(t)

			row := addAnnouncement(t, st, store.Announcement{Message: "now", BlocksAccess: true, Enabled: true})
			if err := end(st, row); err != nil {
				t.Fatal(err)
			}

			now := time.Now()
			assertMaintenance(t, st, now, store.Maintenance{})
			assertLeasesPaused(t, st, now.Add(23*time.Hour), true)
			assertLeasesPaused(t, st, now.Add(25*time.Hour), false)
		})
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestMaintenance_FutureOneDeletedLeavesNoGrace(t *testing.T) {
	st := openClusterStore(t)
	row := addAnnouncement(t, st, store.Announcement{Message: "later", BlocksAccess: true, Enabled: true, StartsAt: time.Now().Add(time.Hour)})

	if _, err := st.DeleteAnnouncement(context.Background(), row.ID); err != nil {
		t.Fatal(err)
	}

	assertLeasesPaused(t, st, time.Now(), false)
}

//nolint:paralleltest // serial: shared database fixture
func TestEndBlockedSessions(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()

	for name, isAdmin := range map[string]bool{testAuditActor: false, "root": true} {
		record := auth.SessionRecord{Hash: []byte(name), Identity: auth.Identity{Username: name, IsAdmin: isAdmin, Provider: auth.ProviderBootstrap}, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}
		if err := st.CreateSession(ctx, record); err != nil {
			t.Fatal(err)
		}
	}

	if n, err := st.EndBlockedSessions(ctx, time.Now()); err != nil || n != 0 {
		t.Fatalf("without maintenance = %d, %v; want 0", n, err)
	}

	addAnnouncement(t, st, store.Announcement{Message: "now", BlocksAccess: true, Enabled: true})

	if n, err := st.EndBlockedSessions(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("in maintenance = %d, %v; want 1", n, err)
	}

	if _, err := st.FindSession(ctx, []byte("root")); err != nil {
		t.Fatalf("administrator session lost: %v", err)
	}

	if _, err := st.FindSession(ctx, []byte(testAuditActor)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("user session err = %v, want sql.ErrNoRows", err)
	}
}
