package main

import (
	"context"
	"log/slog"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/store"
	"testing"
	"time"
)

//nolint:paralleltest // serial: shared database state
func TestSweepsPauseDuringMaintenance(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	lease, snapshot := leaseSweepPaused(st, log), snapshotSweepPaused(st, log)

	if lease(ctx) || snapshot(ctx) {
		t.Fatal("sweeps paused without a maintenance")
	}

	row, err := st.CreateAnnouncement(ctx, store.Announcement{Message: "now", Severity: "warning", Enabled: true, BlocksAccess: true})
	if err != nil {
		t.Fatal(err)
	}

	if !lease(ctx) || !snapshot(ctx) {
		t.Fatal("sweeps still run during a maintenance")
	}

	if _, err := st.DeleteAnnouncement(ctx, row.ID); err != nil {
		t.Fatal(err)
	}

	if !lease(ctx) || snapshot(ctx) {
		t.Fatal("after a maintenance snapshots must resume and leases must wait")
	}

	_ = st.Close()

	if !lease(ctx) || !snapshot(ctx) {
		t.Fatal("an unreadable state must pause the sweeps")
	}
}

//nolint:paralleltest // serial: shared database state
func TestMaintenanceSignOut_ActsOnAScheduledStart(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()

	session := auth.SessionRecord{Hash: []byte("user"), Identity: auth.Identity{Username: "alice@pve", Provider: auth.ProviderPVE}, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}
	if err := st.CreateSession(ctx, session); err != nil {
		t.Fatal(err)
	}

	start := time.Now().Add(time.Second)
	if _, err := st.CreateAnnouncement(ctx, store.Announcement{Message: "soon", Severity: "warning", Enabled: true, BlocksAccess: true, StartsAt: start}); err != nil {
		t.Fatal(err)
	}

	go runMaintenanceSignOut(ctx, st, 20*time.Millisecond, slog.New(slog.DiscardHandler))

	waitFor(t, "the session to end", func() bool {
		_, err := st.FindSession(ctx, session.Hash)

		return err != nil
	})
}
