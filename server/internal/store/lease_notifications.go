package store

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// NotifyLease queues one lease event, once per kind and lease date. The mark is
// on the lease row, so it outlives the purge of the queue and a cluster rename,
// and an extension clears it. Nothing is queued or marked when the event is not
// selected, or when the lease no longer has the expiry the caller read. A
// failure is logged, never returned, and the next sweep tries again.
func (s *Store) NotifyLease(ctx context.Context, event string, lease VMLease, data NotificationData, now time.Time) {
	if err := s.notifyLease(ctx, leaseNotification(event, lease, data), lease, now); err != nil {
		s.log().ErrorContext(ctx, "notification not queued", "component", "notify", "event", "notification_queue_failed",
			"notification", event, "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)
	}
}

// NotifyDeletedLease queues EventLeaseExpired for a deleted VM, whose lease row
// is gone with it, unless the stop before the deletion was already reported.
// lease is the row as read before the deletion.
func (s *Store) NotifyDeletedLease(ctx context.Context, lease VMLease, data NotificationData) {
	if !lease.NotifiedAt.IsZero() && !lease.NotifiedAt.Before(lease.ExpiresAt) {
		return
	}

	s.EnqueueNotification(ctx, leaseNotification(EventLeaseExpired, lease, data))
}

func (s *Store) notifyLease(ctx context.Context, n Notification, lease VMLease, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin lease notification: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	wanted, err := subscribed(ctx, tx, n.Event)
	if err != nil || !wanted {
		return err
	}

	// A mark older than the expiry is the one of EventLeaseExpiring.
	result, err := tx.ExecContext(ctx, `UPDATE vm_leases SET notified_at = ? WHERE cluster = ? AND vmid = ? AND expires_at = ?
		AND (notified_at IS NULL OR (? AND notified_at < expires_at))`,
		now.UTC().Format(leaseTimeFormat), lease.Cluster, lease.VMID, n.Data.ExpiresAt, n.Event == EventLeaseExpired)
	if err != nil {
		return fmt.Errorf("mark lease notified: %w", err)
	}

	if marked, err := result.RowsAffected(); err != nil || marked == 0 {
		return err
	}

	if err := insertNotification(ctx, tx, n); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit lease notification: %w", err)
	}

	return nil
}

func leaseNotification(event string, lease VMLease, data NotificationData) Notification {
	data.Cluster, data.Pool, data.VMID = lease.Cluster, lease.Pool, lease.VMID
	data.ExpiresAt = lease.ExpiresAt.UTC().Format(leaseTimeFormat)

	return Notification{Key: event + ":" + lease.Cluster + ":" + strconv.Itoa(lease.VMID) + ":" + data.ExpiresAt, Event: event, Data: data}
}
