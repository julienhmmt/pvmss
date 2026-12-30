package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrLeaseNotFound reports that a VM has no lease row (never leased, or
// exempted by an administrator).
var ErrLeaseNotFound = errors.New("vm lease not found")

// leaseTimeFormat is RFC3339 in UTC at second precision. A fixed width and
// zone make the stored string sort chronologically, which the sweeper's
// expires_at < now query relies on.
const leaseTimeFormat = time.RFC3339

// VMLease is one VM's expiry. A row exists only while the VM is leased.
// Pool is the owner pool the lease was written for: a recycled VMID must not
// expire a VM that belongs to another pool.
type VMLease struct {
	Cluster   string
	VMID      int
	ExpiresAt time.Time
	Pool      string
	// Identity is the VM's SMBIOS UUID, bound after the create task finishes. Empty until bound; the sweeper never deletes an unbound lease.
	Identity string
	// GraceStartedAt is when PVMSS stopped the VM for its expired lease. Zero
	// until then; the grace period before the deletion counts from it.
	GraceStartedAt time.Time
	// NotifiedAt is when the last lease event was queued for the webhook, zero
	// if none was since the lease got this expiry.
	NotifiedAt time.Time
}

const leaseSelect = `SELECT cluster, vmid, expires_at, pool, identity, grace_started_at, notified_at FROM vm_leases WHERE cluster = ?`

// scanLease reads one leaseSelect row.
func scanLease(scan func(dest ...any) error) (VMLease, error) {
	var (
		lease    VMLease
		expires  string
		grace    sql.NullString
		notified sql.NullString
	)

	if err := scan(&lease.Cluster, &lease.VMID, &expires, &lease.Pool, &lease.Identity, &grace, &notified); err != nil {
		return VMLease{}, err
	}

	var err error
	if lease.ExpiresAt, err = time.Parse(leaseTimeFormat, expires); err != nil {
		return VMLease{}, fmt.Errorf("parse vm lease expiry: %w", err)
	}

	if grace.Valid {
		if lease.GraceStartedAt, err = time.Parse(leaseTimeFormat, grace.String); err != nil {
			return VMLease{}, fmt.Errorf("parse vm lease grace start: %w", err)
		}
	}

	if notified.Valid {
		if lease.NotifiedAt, err = time.Parse(leaseTimeFormat, notified.String); err != nil {
			return VMLease{}, fmt.Errorf("parse vm lease notification time: %w", err)
		}
	}

	return lease, nil
}

// GetVMLease returns the lease of one VM, or ErrLeaseNotFound.
func (s *Store) GetVMLease(ctx context.Context, cluster string, vmid int) (VMLease, error) {
	lease, err := scanLease(s.db.QueryRowContext(ctx, leaseSelect+` AND vmid = ?`, cluster, vmid).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return VMLease{}, ErrLeaseNotFound
	}

	if err != nil {
		return VMLease{}, fmt.Errorf("query vm lease: %w", err)
	}

	return lease, nil
}

// SetVMLease writes a VM's expiry, inserting the lease or replacing its expiry.
// It starts a new lease: no warning sent, no grace period running.
func (s *Store) SetVMLease(ctx context.Context, lease VMLease) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO vm_leases (cluster, vmid, expires_at, pool, identity) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(cluster, vmid) DO UPDATE SET expires_at = excluded.expires_at, pool = excluded.pool, identity = excluded.identity,
			notified_at = NULL, grace_started_at = NULL`,
		lease.Cluster, lease.VMID, lease.ExpiresAt.UTC().Format(leaseTimeFormat), lease.Pool, lease.Identity)
	if err != nil {
		return fmt.Errorf("upsert vm lease: %w", err)
	}

	return nil
}

// DeleteVMLease removes a VM's lease. Deleting an absent lease is not an error.
func (s *Store) DeleteVMLease(ctx context.Context, cluster string, vmid int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM vm_leases WHERE cluster = ? AND vmid = ?`, cluster, vmid)
	if err != nil {
		return fmt.Errorf("delete vm lease: %w", err)
	}

	return nil
}

// ExtendVMLease moves an existing lease's expiry and re-arms its warning.
// It ends a running grace period, so the VM is no longer due for deletion, and
// never touches the identity or pool. A missing row is ErrLeaseNotFound.
func (s *Store) ExtendVMLease(ctx context.Context, cluster string, vmid int, expires time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vm_leases SET expires_at = ?, notified_at = NULL, grace_started_at = NULL WHERE cluster = ? AND vmid = ?`,
		expires.UTC().Format(leaseTimeFormat), cluster, vmid)
	if err != nil {
		return fmt.Errorf("extend vm lease: %w", err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLeaseNotFound
	}

	return nil
}

// SetLeaseIdentity binds a lease to the VM identity read from the live config.
// A missing row is ErrLeaseNotFound.
func (s *Store) SetLeaseIdentity(ctx context.Context, cluster string, vmid int, identity string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vm_leases SET identity = ? WHERE cluster = ? AND vmid = ?`, identity, cluster, vmid)
	if err != nil {
		return fmt.Errorf("bind vm lease identity: %w", err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLeaseNotFound
	}

	return nil
}

// StartLeaseGrace records that the VM of an expired lease was stopped at the
// given time. It writes only while the lease still has the expiry and identity
// the caller read and no grace period runs, and reports whether it did: an
// owner extension made meanwhile wins.
func (s *Store) StartLeaseGrace(ctx context.Context, lease VMLease, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE vm_leases SET grace_started_at = ?
		WHERE cluster = ? AND vmid = ? AND expires_at = ? AND identity = ? AND grace_started_at IS NULL`,
		at.UTC().Format(leaseTimeFormat), lease.Cluster, lease.VMID, lease.ExpiresAt.UTC().Format(leaseTimeFormat), lease.Identity)
	if err != nil {
		return false, fmt.Errorf("start vm lease grace period: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("start vm lease grace period: %w", err)
	}

	return n > 0, nil
}

// CancelLeaseGrace ends every running grace period of the cluster, for when its
// leases are turned off.
func (s *Store) CancelLeaseGrace(ctx context.Context, cluster string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vm_leases SET grace_started_at = NULL WHERE cluster = ? AND grace_started_at IS NOT NULL`, cluster)
	if err != nil {
		return fmt.Errorf("cancel vm lease grace periods: %w", err)
	}

	return nil
}

// ListVMLeases returns every lease of the cluster.
func (s *Store) ListVMLeases(ctx context.Context, cluster string) ([]VMLease, error) {
	return s.queryLeases(ctx, leaseSelect+` ORDER BY vmid`, cluster)
}

// ListExpiredVMLeases returns the cluster's leases whose expiry is strictly
// before now.
func (s *Store) ListExpiredVMLeases(ctx context.Context, cluster string, now time.Time) ([]VMLease, error) {
	return s.queryLeases(ctx, leaseSelect+` AND expires_at < ? ORDER BY vmid`, cluster, now.UTC().Format(leaseTimeFormat))
}

func (s *Store) queryLeases(ctx context.Context, query string, args ...any) ([]VMLease, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query vm leases: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var leases []VMLease

	for rows.Next() {
		lease, err := scanLease(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan vm lease: %w", err)
		}

		leases = append(leases, lease)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate vm leases: %w", err)
	}

	return leases, nil
}
