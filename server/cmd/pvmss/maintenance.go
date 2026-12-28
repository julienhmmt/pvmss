package main

import (
	"context"
	"log/slog"
	"pvmss/server/internal/store"
	"time"
)

// maintenanceSignOutInterval bounds how long a session outlives the start of a
// scheduled maintenance. Its requests are refused from the first second.
const maintenanceSignOutInterval = 30 * time.Second

// startMaintenanceSignOut signs blocked users out in the background, unless
// PVMSS_MAINTENANCE_DISABLED turns the blocking off.
func startMaintenanceSignOut(ctx context.Context, jobs *backgroundJobs, disabled bool, st *store.Store, log *slog.Logger) {
	if disabled {
		log.WarnContext(ctx, "maintenance mode does not block users", "component", "main", "hint", "remove PVMSS_MAINTENANCE_DISABLED once the maintenance is turned off")
		return
	}

	jobs.start(func() { runMaintenanceSignOut(ctx, st, maintenanceSignOutInterval, log) })
}

// runMaintenanceSignOut signs out everyone a maintenance blocks, at startup and
// on every tick: a scheduled start has no request to act on.
func runMaintenanceSignOut(ctx context.Context, st *store.Store, every time.Duration, log *slog.Logger) {
	signOut := func() {
		n, err := st.EndBlockedSessions(ctx, time.Now())
		if err != nil {
			log.ErrorContext(ctx, "maintenance sign-out failed", "component", "main", "error", err)
			return
		}

		if n > 0 {
			log.InfoContext(ctx, "maintenance signed users out", "component", "main", "event", "maintenance_sign_out", "sessions", n)
		}
	}

	signOut()

	ticker := time.NewTicker(every)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			signOut()
		}
	}
}

// leaseSweepPaused holds lease deletions during a maintenance and its grace
// period. PVMSS_MAINTENANCE_DISABLED does not resume them: a deletion cannot be
// undone, so an administrator must turn the maintenance off first.
func leaseSweepPaused(st *store.Store, log *slog.Logger) func(context.Context) bool {
	return func(ctx context.Context) bool {
		paused, err := st.LeaseDeletionsPausedAt(ctx, time.Now())

		return sweepPaused(ctx, log, "lease", paused, err)
	}
}

// snapshotSweepPaused holds automatic snapshots during a maintenance.
func snapshotSweepPaused(st *store.Store, log *slog.Logger) func(context.Context) bool {
	return func(ctx context.Context) bool {
		current, err := st.MaintenanceAt(ctx, time.Now())

		return sweepPaused(ctx, log, "snapshot", current.Active, err)
	}
}

// sweepPaused also pauses when the maintenance state cannot be read.
func sweepPaused(ctx context.Context, log *slog.Logger, sweep string, paused bool, err error) bool {
	if err != nil {
		log.ErrorContext(ctx, "sweep paused: maintenance state unreadable", "component", "main", "sweep", sweep, "error", err)
		return true
	}

	if paused {
		log.DebugContext(ctx, "sweep paused by maintenance", "component", "main", "sweep", sweep)
	}

	return paused
}
