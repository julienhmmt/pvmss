package vm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"pvmss/server/internal/store"
	"time"
)

// LeaseStage is where a VM stands between its creation and its deletion.
type LeaseStage string

// Lease stages, in order. Every stage but LeaseActive needs the owner's attention.
const (
	LeaseActive LeaseStage = "active"
	// LeaseExpiringSoon starts LeaseWarningDays before the expiry.
	LeaseExpiringSoon LeaseStage = "soon"
	// LeaseLastDay starts one day before the expiry, whatever the policy.
	LeaseLastDay LeaseStage = "last_day"
	// LeaseExpired is past the expiry, until the daily sweep acts on the VM.
	LeaseExpired LeaseStage = "expired"
	// LeaseGrace is stopped by the sweep, deleted at DeletesAt.
	LeaseGrace LeaseStage = "grace"
)

// LeaseStatus is a lease read against the cluster policy at one moment.
type LeaseStatus struct {
	Stage     LeaseStage
	ExpiresAt time.Time
	// Since is when the stage began; zero for LeaseActive. A stage of the same
	// lease always has the same Since, so it identifies one warning.
	Since time.Time
	// DeletesAt is the end of the grace period; zero outside LeaseGrace.
	DeletesAt time.Time
}

// NeedsAttention reports whether the owner should be warned.
func (s LeaseStatus) NeedsAttention() bool { return s.Stage != LeaseActive }

// LeaseStatusOf derives the stage of a lease from the cluster policy.
func LeaseStatusOf(lease store.VMLease, policy store.Gabarit, now time.Time) LeaseStatus {
	status := LeaseStatus{Stage: LeaseActive, ExpiresAt: lease.ExpiresAt}
	lastDay := lease.ExpiresAt.Add(-leaseDay)
	soon := lease.ExpiresAt.Add(-time.Duration(policy.LeaseWarningDays) * leaseDay)

	switch {
	case !lease.GraceStartedAt.IsZero():
		status.Stage, status.Since = LeaseGrace, lease.GraceStartedAt
		status.DeletesAt = graceEnd(lease, policy.LeaseGraceDays)
	case lease.ExpiresAt.Before(now):
		status.Stage, status.Since = LeaseExpired, lease.ExpiresAt
	case !now.Before(lastDay):
		status.Stage, status.Since = LeaseLastDay, lastDay
	case policy.LeaseWarningDays < policy.LeaseDays && !now.Before(soon):
		// A warning as long as the lease would never clear, so it is skipped.
		status.Stage, status.Since = LeaseExpiringSoon, soon
	}

	return status
}

// graceEnd is when the VM of a lease in its grace period is deleted.
func graceEnd(lease store.VMLease, graceDays int) time.Time {
	return lease.GraceStartedAt.Add(time.Duration(graceDays) * leaseDay)
}

// Leases holds one cluster's leases and policy, read once for many VMs.
type Leases struct {
	byVMID map[int]store.VMLease
	policy store.Gabarit
	now    time.Time
}

// LoadLeases reads the leases of a cluster. It is empty when leases are off:
// the sweeper then expires nothing, whatever rows remain.
func LoadLeases(ctx context.Context, st *store.Store, clusterName string, now time.Time) (Leases, error) {
	row, err := st.PolicyRow(ctx, clusterName)
	if errors.Is(err, sql.ErrNoRows) || err == nil && row.LeaseDays <= 0 {
		return Leases{}, nil
	}

	if err != nil {
		return Leases{}, fmt.Errorf("read lease policy: %w", err)
	}

	rows, err := st.ListVMLeases(ctx, clusterName)
	if err != nil {
		return Leases{}, fmt.Errorf("list leases: %w", err)
	}

	byVMID := make(map[int]store.VMLease, len(rows))
	for _, lease := range rows {
		byVMID[lease.VMID] = lease
	}

	return Leases{byVMID: byVMID, policy: row.Gabarit, now: now}, nil
}

// Status returns the lease of a VM, or false when it has none. A lease written
// for another pool belongs to an earlier VM: the sweeper ignores it too.
func (l Leases) Status(vmid int, pool string) (LeaseStatus, bool) {
	lease, ok := l.byVMID[vmid]
	if !ok || lease.Pool != pool {
		return LeaseStatus{}, false
	}

	return LeaseStatusOf(lease, l.policy, l.now), true
}
