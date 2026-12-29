package vm

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"strings"
	"time"
)

// LeaseSweepDeps are the per-cluster capabilities the sweeper needs. They are
// closures so the caller decides how a cluster name maps to its index, writer
// and refresh; a missing or failing lookup skips that cluster for the cycle.
type LeaseSweepDeps struct {
	Store    *store.Store
	Log      *slog.Logger
	Clusters func() []string
	Index    func(name string) (*inventory.Index, error)
	Writer   func(name string) (cluster.Writer, error)
	// Refresh rebuilds one cluster's inventory. An error means the cluster is
	// unreachable or stale, so the sweeper must not act on it this cycle.
	Refresh func(ctx context.Context, name string) (time.Time, error)
	// Paused holds stops and deletions while it returns true (maintenance and
	// the 24 hours after it). It is asked before every VM. nil never pauses.
	Paused func(ctx context.Context) bool
}

func (deps LeaseSweepDeps) paused(ctx context.Context) bool {
	return deps.Paused != nil && deps.Paused(ctx)
}

// refresherFunc adapts a closure to IndexRefresher for WriteDeps.
type refresherFunc func(context.Context) (time.Time, error)

func (f refresherFunc) Refresh(ctx context.Context) (time.Time, error) { return f(ctx) }

// leaseSweep is one cluster's sweep: what every expired lease of it shares.
type leaseSweep struct {
	deps    LeaseSweepDeps
	index   *inventory.Index
	writer  cluster.Writer
	refresh refresherFunc
	// graceDays is the cluster's grace period; 0 deletes at expiry.
	graceDays int
	now       time.Time
}

// SweepExpiredLeases stops every VM whose lease expired before now, deletes
// those whose grace period is over, and returns how many were deleted. The
// grace period counts from the stop, not from the expiry: a lease that expired
// while PVMSS was down or before an upgrade still gets all of it. Per cluster it refreshes the inventory first
// and skips the whole cluster on failure (never expire blind). Each VM goes
// through Delete with the system actor and Force, so a running VM is stopped
// first. A lock or any other failure keeps the lease row and is retried by
// the next sweep. A lease whose VM is gone from PVMSS scope is dropped. Each
// cluster ends with the webhook events of its leases (notifyLeases).
func SweepExpiredLeases(ctx context.Context, deps LeaseSweepDeps, now time.Time) int {
	deleted := 0

	for _, name := range deps.Clusters() {
		if deps.paused(ctx) {
			break
		}

		deleted += sweepCluster(ctx, deps, name, now)
	}

	return deleted
}

func sweepCluster(ctx context.Context, deps LeaseSweepDeps, name string, now time.Time) int {
	refresh := refresherFunc(func(c context.Context) (time.Time, error) { return deps.Refresh(c, name) })

	if _, err := refresh(ctx); err != nil {
		deps.Log.WarnContext(ctx, "lease sweep skipped: cluster not refreshed", "component", "vm", "event", "lease_sweep_skipped", "cluster", name, "error", err)

		return 0
	}

	index, err := deps.Index(name)
	if err != nil {
		deps.Log.WarnContext(ctx, "lease sweep skipped: no index", "component", "vm", "event", "lease_sweep_skipped", "cluster", name, "error", err)

		return 0
	}

	writer, err := deps.Writer(name)
	if err != nil {
		deps.Log.WarnContext(ctx, "lease sweep skipped: no writer", "component", "vm", "event", "lease_sweep_skipped", "cluster", name, "error", err)

		return 0
	}

	// A cluster with leases off expires nothing, whatever stale rows remain.
	policy, err := deps.Store.PolicyRow(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return 0
	}

	if err != nil {
		deps.Log.ErrorContext(ctx, "lease sweep skipped: policy read failed", "component", "vm", "event", "lease_sweep_failed", "cluster", name, "error", err)

		return 0
	}

	if policy.LeaseDays <= 0 {
		// Nor does it leave a deletion pending for the day leases come back.
		if err := deps.Store.CancelLeaseGrace(ctx, name); err != nil {
			deps.Log.ErrorContext(ctx, "lease sweep: cancel grace periods failed", "component", "vm", "event", "lease_sweep_failed", "cluster", name, "error", err)
		}

		return 0
	}

	expired, err := deps.Store.ListExpiredVMLeases(ctx, name, now)
	if err != nil {
		deps.Log.ErrorContext(ctx, "lease sweep: list expired leases failed", "component", "vm", "event", "lease_sweep_failed", "cluster", name, "error", err)

		return 0
	}

	sweep := leaseSweep{deps: deps, index: index, writer: writer, refresh: refresh, graceDays: policy.LeaseGraceDays, now: now}
	deleted := 0

	for _, lease := range expired {
		// A maintenance can start while the sweep runs.
		if deps.paused(ctx) {
			break
		}

		if expireLease(ctx, sweep, lease) {
			deleted++
		}
	}

	notifyLeases(ctx, sweep, name, policy.Gabarit)

	return deleted
}

// readExpired reads a lease again right before acting on it, and reports whether
// it is still expired: a concurrent owner extension must win over an expiry
// listed a moment ago.
func (sweep leaseSweep) readExpired(ctx context.Context, lease store.VMLease) (store.VMLease, bool) {
	current, err := sweep.deps.Store.GetVMLease(ctx, lease.Cluster, lease.VMID)
	if errors.Is(err, store.ErrLeaseNotFound) {
		return store.VMLease{}, false
	}

	if err != nil {
		sweep.deps.Log.WarnContext(ctx, "lease expiry deferred: lease not readable", "component", "vm", "event", "lease_expiry_deferred", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)

		return store.VMLease{}, false
	}

	return current, current.ExpiresAt.Before(sweep.now)
}

// expireLease acts on one expired VM: it stops the VM, or deletes it once its
// grace period is over. It reports whether the VM was deleted.
func expireLease(ctx context.Context, sweep leaseSweep, listed store.VMLease) bool {
	deps := sweep.deps

	lease, ok := sweep.readExpired(ctx, listed)
	if !ok {
		return false
	}

	if !lease.GraceStartedAt.IsZero() && sweep.now.Before(graceEnd(lease, sweep.graceDays)) {
		return false
	}

	entity, err := Resolve(sweep.index, systemActor, lease.Cluster, lease.VMID, deps.Store)
	if errors.Is(err, ErrNotFound) {
		// The VM is gone or out of PVMSS scope: nothing left to expire.
		dropLease(ctx, deps, lease)

		return false
	}

	if err != nil {
		deps.Log.WarnContext(ctx, "lease expiry deferred: VM not resolvable", "component", "vm", "event", "lease_expiry_deferred", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)

		return false
	}

	// Fail closed: a pool mismatch means the VMID now belongs to another
	// owner. Keep the row and touch nothing; the row is cleared by the next
	// create or delete on this VMID.
	if entity.Pool != lease.Pool {
		deps.Log.WarnContext(ctx, "lease pool mismatch: not deleted", "component", "vm", "event", "lease_pool_mismatch", "cluster", lease.Cluster, "vmid", lease.VMID)

		return false
	}

	if !matchesIdentity(ctx, deps, lease, sweep.writer, entity.Node) {
		return false
	}

	// The checks above took network calls: read the lease once more.
	lease, ok = sweep.readExpired(ctx, lease)
	if !ok {
		return false
	}

	if lease.GraceStartedAt.IsZero() && sweep.graceDays > 0 {
		startGrace(ctx, sweep, lease, entity)

		return false
	}

	return deleteExpired(ctx, sweep, lease, entity.Name)
}

// deleteExpired deletes the VM of a lease that passed every check.
func deleteExpired(ctx context.Context, sweep leaseSweep, lease store.VMLease, name string) bool {
	deps := sweep.deps

	err := Delete(ctx, WriteDeps{
		Index: sweep.index, Actor: systemActor, ClusterName: lease.Cluster, VMID: lease.VMID,
		Writer: sweep.writer, Audit: deps.Store, Refresher: sweep.refresh, Store: deps.Store, Log: deps.Log, Force: true,
	})
	if errors.Is(err, ErrNotFound) {
		// The VM is gone or out of PVMSS scope: nothing left to expire.
		dropLease(ctx, deps, lease)

		return false
	}

	if err != nil {
		deps.Log.WarnContext(ctx, "lease expiry deferred: will retry next sweep", "component", "vm", "event", "lease_expiry_deferred", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)

		return false
	}

	dropLease(ctx, deps, lease)

	deps.Store.RecordAdminAction(ctx, systemActor.Username, "vm.lease_expired", "vm", FormatVMRef(lease.Cluster, lease.VMID), store.AuditDetail("lease expired, vm deleted", store.AuditChange("expiresAt", lease.ExpiresAt.Format(time.RFC3339), "deleted")), "")

	deps.Log.InfoContext(ctx, "vm lease expired and deleted", "component", "vm", "event", "lease_expired", "cluster", lease.Cluster, "vmid", lease.VMID)

	// After a grace period the expiry was reported at the stop.
	if lease.GraceStartedAt.IsZero() {
		deps.Store.NotifyDeletedLease(ctx, lease, store.NotificationData{VMName: name, Action: LeaseActionDeleted})
	}

	return true
}

func dropLease(ctx context.Context, deps LeaseSweepDeps, lease store.VMLease) {
	if err := deps.Store.DeleteVMLease(ctx, lease.Cluster, lease.VMID); err != nil {
		deps.Log.ErrorContext(ctx, "drop vm lease failed", "component", "vm", "event", "lease_drop_failed", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)
	}
}

// matchesIdentity reports whether the live VM is certainly the one the lease was
// bound to. A different machine UUID drops the row without deleting. Any doubt
// keeps both the row and the VM: a failed config read, a missing UUID, or a
// lease bound by PVMSS 1.1 to a creation time, which clones share. Extending
// such a lease binds it to the machine UUID.
func matchesIdentity(ctx context.Context, deps LeaseSweepDeps, lease store.VMLease, writer cluster.Writer, node string) bool {
	reader, ok := writer.(cluster.SnapshotConfigReader)
	if !ok {
		deps.Log.WarnContext(ctx, "lease identity unreadable: not deleted", "component", "vm", "event", "lease_identity_unreadable", "cluster", lease.Cluster, "vmid", lease.VMID)

		return false
	}

	cfg, err := reader.SnapshotConfig(ctx, node, lease.VMID, "current")
	if err != nil {
		deps.Log.WarnContext(ctx, "lease identity read failed: retried next sweep", "component", "vm", "event", "lease_identity_read_failed", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)

		return false
	}

	live := MachineIdentity(cfg)

	// Unknown on either side: keep the row and delete nothing. Binding the
	// live identity here would attach the lease to whatever VM holds the VMID.
	if live == "" || !strings.HasPrefix(lease.Identity, machineIdentityPrefix) {
		deps.Log.WarnContext(ctx, "lease identity unknown: kept, not deleted", "component", "vm", "event", "lease_identity_unknown", "cluster", lease.Cluster, "vmid", lease.VMID)

		return false
	}

	// A positive mismatch: the VMID now belongs to another VM. Drop the row
	// and delete nothing.
	if live != lease.Identity {
		deps.Log.WarnContext(ctx, "lease identity mismatch: not deleted, lease dropped", "component", "vm", "event", "lease_identity_mismatch", "cluster", lease.Cluster, "vmid", lease.VMID)
		dropLease(ctx, deps, lease)

		return false
	}

	return true
}
