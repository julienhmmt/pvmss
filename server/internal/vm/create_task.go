package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"strings"
	"time"
)

// createRollbackTimeout bounds the purge of a half-made VM after a failed clone.
const createRollbackTimeout = 30 * time.Second

// ErrCreateTaskFailed identifies a terminal task failure.
var ErrCreateTaskFailed = errors.New("create task failed")

// ErrCreateTaskTimeout means a create or clone task was still running at
// MaxCreateTaskWait. The VM may still be mid-clone, so it must not be deleted.
var ErrCreateTaskTimeout = errors.New("create task timed out")

// CreateTaskPoll is the interval between task-status reads while waiting for a
// create or clone task; MaxCreateTaskWait bounds the total wait. Exported as
// vars so tests can shorten them, mirroring maxForceStopWait in actions.go.
var CreateTaskPoll = 2 * time.Second

// MaxCreateTaskWait bounds the total wait for a create or clone task.
var MaxCreateTaskWait = 10 * time.Minute

// WaitCreateTask polls upid until the cluster reports it finished. It mirrors
// the poll-then-timeout shape of deleteWithRetry in actions.go.
//
// Semantics:
// - TaskOK → nil
// - TaskError → error carrying ExitMessage and the last log lines (a bare
// "create task failed" without the log is inexplicable in support)
// - TaskRunning → retry at the next tick
// - a transient read error → do not abort, retry (fail-soft, matching
// proxmoxTaskLog's best-effort log fetch)
// - MaxCreateTaskWait exceeded → explicit "create task timed out" error
// - ctx.Done() → ctx.Err().
func WaitCreateTask(ctx context.Context, creator TaskReader, upid string) error {
	return waitTask(ctx, creator, upid, MaxCreateTaskWait)
}

// waitTask is WaitCreateTask with its own time limit.
func waitTask(ctx context.Context, reader TaskReader, upid string, limit time.Duration) error {
	deadline := time.Now().Add(limit)

	for {
		status, err := reader.TaskStatus(ctx, upid)
		// A read error (network blip, 5xx) falls through to the deadline check
		// and the poll: the task is still running on the cluster.
		if err == nil {
			switch status.State {
			case cluster.TaskOK:
				return nil
			case cluster.TaskError:
				return fmt.Errorf("%w: %s%s", ErrCreateTaskFailed, status.ExitMessage, tailLog(status.Log))
			case cluster.TaskRunning:
			}
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("%w after %s (upid %s)", ErrCreateTaskTimeout, limit, upid)
		}

		if pollErr := sleepPoll(ctx); pollErr != nil {
			return pollErr
		}
	}
}

// sleepPoll waits one CreateTaskPoll interval, or returns early when ctx ends.
func sleepPoll(ctx context.Context) error {
	timer := time.NewTimer(CreateTaskPoll)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// awaitCloneTask waits for a clone task. ctx is the detached one (detachCreate):
// once the VM exists in Proxmox, abandoning the wait orphans it.
func awaitCloneTask(ctx context.Context, creator cluster.Creator, upid string) error {
	bounded, cancel := context.WithTimeout(ctx, MaxCreateTaskWait)
	defer cancel()

	return WaitCreateTask(bounded, creator, upid)
}

// cloneStillRunning reports whether the wait ended before the clone did: it ran
// out of time, or the server is shutting down. Proxmox carries on with the clone.
func cloneStillRunning(waitErr error) bool {
	return errors.Is(waitErr, ErrCreateTaskTimeout) || errors.Is(waitErr, context.DeadlineExceeded) || errors.Is(waitErr, context.Canceled)
}

// ErrCloneUnsettled marks a clone that was still running when the wait ended.
var ErrCloneUnsettled = errors.New("clone still running")

// releaseSettled frees the name and quota of a failed creation. A clone still
// running, or paused, keeps them until the inventory shows its VM or the
// reservation expires.
func releaseSettled(release func(), err error) {
	if !errors.Is(err, ErrCloneUnsettled) && !errors.Is(err, ErrCreationPaused) {
		release()
	}
}

// cleanupFailedClone handles a clone whose task wait failed. A clone still
// running is only logged for manual cleanup: Proxmox refuses to delete a locked
// VM. Any other failure purges the half-made VM on a context the server
// shutdown cannot reach.
func cleanupFailedClone(ctx context.Context, deps CreateDeps, actor auth.Identity, clusterName string, vmid int, node, name string, waitErr error) {
	if cloneStillRunning(waitErr) {
		deps.Log.ErrorContext(ctx, "clone task still running, vm needs manual cleanup", "component", "vm", "cluster", clusterName, "vmid", vmid, "name", name, "node", node, "error", waitErr)

		return
	}

	deps.Log.ErrorContext(ctx, "clone task wait failed", "component", "vm", "cluster", clusterName, "vmid", vmid, "error", waitErr)

	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), createRollbackTimeout)
	defer cancel()

	if !ownsFailedClone(bounded, deps, vmid, node, name) {
		deps.Log.WarnContext(ctx, "rollback skipped, vmid does not hold the failed clone", "component", "vm", "cluster", clusterName, "vmid", vmid, "node", node)

		return
	}

	rollbackFailedCreate(bounded, deps, actor, clusterName, vmid, node, "clone task failed")
}

// ownsFailedClone reports whether vmid still holds the clone that failed.
// Proxmox frees the VMID of a failed clone itself, and another create may have
// taken it since: only a VM carrying the requested name is purged. An
// unreadable config proves nothing, so the VM is kept.
func ownsFailedClone(ctx context.Context, deps CreateDeps, vmid int, node, name string) bool {
	reader, ok := deps.Writer.(cluster.SnapshotConfigReader)
	if !ok {
		return false
	}

	cfg, err := reader.SnapshotConfig(ctx, node, vmid, "current")

	return err == nil && cfg["name"] == name
}

// tailLog appends up to 3 trailing log lines to an error message so support
// can see the actual Proxmox failure (e.g. "storage X does not support Y")
// without a separate task-log lookup. Mirrors pegaprox's 3-line tail.
func tailLog(log []string) string {
	if len(log) == 0 {
		return ""
	}

	tail := log
	if len(tail) > 3 {
		tail = tail[len(tail)-3:]
	}

	return "\n" + strings.Join(tail, "\n")
}
