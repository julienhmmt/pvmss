package vm

import (
	"context"
	"errors"
	"pvmss/server/internal/store"
	"time"
)

// What the sweep did to an expired VM, part of the webhook contract.
const (
	LeaseActionStopped = "stopped"
	LeaseActionDeleted = "deleted"
)

// notifyLeases reports the leases about to expire and those whose VM the sweep
// stopped. It looks at the state rather than at what this sweep changed, so a
// lease missed earlier is still reported; the store sends each one once.
func notifyLeases(ctx context.Context, sweep leaseSweep, clusterName string, policy store.Gabarit) {
	deps := sweep.deps

	leases, err := deps.Store.ListVMLeases(ctx, clusterName)
	if err != nil {
		deps.Log.ErrorContext(ctx, "lease notifications skipped: list leases failed", "component", "vm", "event", "lease_notify_failed", "cluster", clusterName, "error", err)

		return
	}

	for _, lease := range leases {
		event, data := leaseEvent(LeaseStatusOf(lease, policy, sweep.now), sweep.now)
		if event == "" {
			continue
		}

		if deps.paused(ctx) {
			return
		}

		entity, err := Resolve(sweep.index, systemActor, lease.Cluster, lease.VMID, deps.Store)
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				deps.Log.WarnContext(ctx, "lease notification deferred: VM not resolvable", "component", "vm", "event", "lease_notify_deferred", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)
			}

			continue
		}

		// A lease written for another pool belongs to an earlier VM.
		if entity.Pool != lease.Pool {
			continue
		}

		data.VMName = entity.Name
		deps.Store.NotifyLease(ctx, event, lease, data, sweep.now)
	}
}

// leaseEvent is the event a lease stage calls for, or "". An expired lease
// waits until the sweep stopped or deleted its VM.
func leaseEvent(status LeaseStatus, now time.Time) (string, store.NotificationData) {
	switch status.Stage {
	case LeaseExpiringSoon, LeaseLastDay:
		if now.Before(status.ExpiresAt) {
			return store.EventLeaseExpiring, store.NotificationData{}
		}
	case LeaseGrace:
		return store.EventLeaseExpired, store.NotificationData{Action: LeaseActionStopped, DeletesAt: status.DeletesAt.UTC().Format(time.RFC3339)}
	case LeaseActive, LeaseExpired:
	}

	return "", store.NotificationData{}
}
