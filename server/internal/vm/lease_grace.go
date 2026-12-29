package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"time"
)

// leaseStopWait bounds the wait for the stop task of one expired VM.
const leaseStopWait = time.Minute

// errStopNotConfirmed reports a stop task still running after leaseStopWait.
var errStopNotConfirmed = errors.New("stop task not finished in time")

// startGrace stops the VM of an expired lease and starts its grace period. A
// stop that fails or is not confirmed starts nothing: the next sweep retries,
// and the owner never loses part of the grace period.
func startGrace(ctx context.Context, sweep leaseSweep, lease store.VMLease, entity Entity) {
	deps := sweep.deps

	if err := stopExpired(ctx, sweep, entity); err != nil {
		deps.Log.WarnContext(ctx, "lease expiry deferred: vm not stopped", "component", "vm", "event", "lease_expiry_deferred", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)

		return
	}

	started, err := deps.Store.StartLeaseGrace(ctx, lease, sweep.now)
	if err != nil {
		deps.Log.ErrorContext(ctx, "lease grace period not recorded", "component", "vm", "event", "lease_grace_failed", "cluster", lease.Cluster, "vmid", lease.VMID, "error", err)

		return
	}

	if !started {
		deps.Log.InfoContext(ctx, "lease changed while its vm was stopped", "component", "vm", "event", "lease_grace_skipped", "cluster", lease.Cluster, "vmid", lease.VMID)

		return
	}

	lease.GraceStartedAt = sweep.now
	deletesAt := graceEnd(lease, sweep.graceDays).UTC().Format(time.RFC3339)

	deps.Store.RecordAdminAction(ctx, systemActor.Username, "vm.lease_grace_started", "vm", FormatVMRef(lease.Cluster, lease.VMID),
		store.AuditDetail("lease expired, vm stopped", store.AuditChange("deletesAt", "none", deletesAt)), "")
	deps.Log.InfoContext(ctx, "vm lease expired and vm stopped", "component", "vm", "event", "lease_grace_started", "cluster", lease.Cluster, "vmid", lease.VMID, "deletesAt", deletesAt)
}

// stopExpired stops a VM and waits until the cluster confirms it. A VM that
// is already stopped is left alone.
func stopExpired(ctx context.Context, sweep leaseSweep, entity Entity) error {
	if reader, ok := sweep.writer.(cluster.VMStatusReader); ok {
		if live, err := reader.VMStatus(ctx, entity.Node, entity.VMID); err == nil && live.Status == cluster.VMStopped {
			return nil
		}
	}

	upid, err := actionWithLockRetry(ctx, BulkDeps{Writer: sweep.writer}, entity, "stop")
	if err != nil {
		return fmt.Errorf("cluster stop: %w", err)
	}

	sweep.deps.Store.RecordAction(ctx, systemActor.Username, entity.Cluster, entity.VMID, "stop")

	if reader, ok := sweep.writer.(TaskReader); ok && upid != "" {
		if err := confirmStop(ctx, reader, upid); err != nil {
			return err
		}
	}

	_, _ = sweep.refresh.Refresh(ctx)

	return nil
}

// confirmStop waits for a stop task to end well, at most leaseStopWait.
func confirmStop(ctx context.Context, reader TaskReader, upid string) error {
	ctx, cancel := context.WithTimeout(ctx, leaseStopWait)
	defer cancel()

	status, settled, err := AwaitTask(ctx, reader, upid)

	switch {
	case err != nil:
		return fmt.Errorf("read stop task: %w", err)
	case !settled:
		return fmt.Errorf("%w (upid %s)", errStopNotConfirmed, upid)
	case status.State == cluster.TaskError:
		return fmt.Errorf("stop task failed: %s", status.ExitMessage)
	}

	return nil
}
