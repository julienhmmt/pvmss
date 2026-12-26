package vm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"regexp"
	"strings"
	"time"
)

// Tests can shorten maxForceStopWait to bound polling after a forced stop.
const forceStopPoll = 100 * time.Millisecond

var maxForceStopWait = 15 * time.Second

// AuditRecorder records VM writes in the action trail.
type AuditRecorder interface {
	RecordAction(ctx context.Context, actor, clusterName string, vmid int, action string)
}

// IndexRefresher rebuilds the Index after a write so the next read reflects it.
// *inventory.Worker satisfies this.
type IndexRefresher interface {
	Refresh(ctx context.Context) (time.Time, error)
}

// actionStart is the power action the pre-start ISO check hooks into.
const actionStart = "start"

// validActions is the exhaustive set of accepted power actions.
var validActions = map[string]bool{
	actionStart: true,
	"stop":      true,
	"shutdown":  true,
	"reboot":    true,
	"reset":     true,
	"pause":     true,
	"resume":    true,
}

// Cloud-init uses the VM name as a DNS label, so require a lowercase hostname.
var hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

const maxDescriptionLength = 512

// MaxDescriptionLength is exported so the handler can reference it in error
// messages without duplicating the constant.
const MaxDescriptionLength = maxDescriptionLength

// IsValidAction reports whether action is one of the accepted power transitions.
func IsValidAction(action string) bool {
	return validActions[action]
}

// ErrInvalidName is returned when a PATCH name fails the hostname validation.
var ErrInvalidName = errors.New("invalid name")

// ErrActionRejected protects domain callers that bypass HTTP action validation.
var ErrActionRejected = errors.New("action rejected")

// ErrEmptyPatch is returned when a PATCH body has neither name nor description.
var ErrEmptyPatch = errors.New("empty patch")

// ErrDescriptionTooLong is returned when a description exceeds the max length.
var ErrDescriptionTooLong = errors.New("description too long")

// NormalizeName lowercases a VM name a user typed, so capital letters are
// converted rather than refused. Call it before ValidateName.
func NormalizeName(name string) string {
	return strings.ToLower(name)
}

// ValidateName checks a VM name against the hostname rule.
func ValidateName(name string) error {
	if !hostnameRe.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}

	return nil
}

// WriteDeps groups the shared dependencies and resolution context for a
// single-VM write (Delete/Patch) (SonarQube go:S107).
type WriteDeps struct {
	WriteTarget

	// Store is optional; when present, Delete cleans up the VM's snapshot
	// schedule and lease rows. Nil-safe: tests that don't care about cleanup
	// can leave it unset.
	Store *store.Store
	// Log is optional; when present, cleanup failures are warned here.
	// Nil-safe: cleanup failures are silently ignored when unset.
	Log *slog.Logger
	// Force authorizes Delete to stop a running VM before destroying it. When
	// false (the default), Delete returns cluster.ErrVMRunning if the VM is
	// running, matching what real Proxmox rejects natively. The HTTP handler
	// only sets this after the user has confirmed the force-stop in the UI.
	Force bool
	// Policy is optional; when present, Delete frees the name's create
	// reservation. Nil-safe for tests that do not exercise creates.
	Policy *policy.Policy
}

// Action applies a power transition to the node selected by Resolve.
// Callers refresh the index so bulk requests can refresh each cluster once.
func Action(ctx context.Context, deps BulkDeps, index *inventory.Index, clusterName string, vmid int, action string) error {
	_, err := ActionTask(ctx, deps, index, clusterName, vmid, action)

	return err
}

// ActionTask also returns the UPID, empty for a no-op or a writer without ActionTasker.
func ActionTask(ctx context.Context, deps BulkDeps, index *inventory.Index, clusterName string, vmid int, action string) (string, error) {
	result, err := ActionOutcome(ctx, deps, index, clusterName, vmid, action)

	return result.UPID, err
}

// ActionOutcome is ActionTask that also reports an ISO ejected before a start
// (deps.ISOGuard set and the mounted ISO disabled or missing).
func ActionOutcome(ctx context.Context, deps BulkDeps, index *inventory.Index, clusterName string, vmid int, action string) (ActionResult, error) {
	if !validActions[action] {
		return ActionResult{}, fmt.Errorf("%w: %q", ErrActionRejected, action)
	}

	entity, err := Resolve(index, deps.Actor, clusterName, vmid)
	if err != nil {
		return ActionResult{}, err
	}

	// Shutdown with Force skips the ACPI request and stops the VM directly.
	// Without Force, shutdown falls through to the normal path below: a pure
	// guest-agent/ACPI shutdown - the guest OS decides; if it ignores the
	// request the VM keeps running and the user must use stop explicitly.
	if action == "shutdown" && deps.Force {
		upid, err := forceShutdown(ctx, deps, entity, clusterName, vmid)

		return ActionResult{UPID: upid}, err
	}

	// Only start and stop express target states, so only those can succeed as no-ops.
	if deps.StatusReader != nil && isIdempotentNoop(action) {
		live, readErr := deps.StatusReader.VMStatus(ctx, entity.Node, entity.VMID)
		if readErr == nil && isAlreadyInTargetState(action, live.Status) {
			// Record the audit entry - the intention is real even though
			// no Proxmox call was made.
			deps.Audit.RecordAction(ctx, deps.Actor.Username, clusterName, vmid, action)

			return ActionResult{}, nil
		}
	}

	// Proxmox locks during backup or migration can clear within the retry budget.
	ejected, err := ejectUnavailableISO(ctx, deps, entity, clusterName, action)
	if err != nil {
		return ActionResult{}, err
	}

	upid, err := actionWithLockRetry(ctx, deps, entity, action)
	if err != nil {
		return ActionResult{}, fmt.Errorf("cluster action: %w", err)
	}

	deps.Audit.RecordAction(ctx, deps.Actor.Username, clusterName, vmid, action)

	return ActionResult{UPID: upid, EjectedISO: ejected}, nil
}

// isIdempotentNoop reports whether action is a target-state transition
// (start/stop) that can be a no-op when the target state already holds.
// reboot/reset/shutdown/pause/resume are transitions, not target states -
// they must always be sent.
func isIdempotentNoop(action string) bool {
	return action == actionStart || action == "stop"
}

// isAlreadyInTargetState reports whether the live status already matches the
// target state of action. Only called for start/stop (isIdempotentNoop).
func isAlreadyInTargetState(action string, live cluster.VMStatus) bool {
	if action == actionStart {
		return live == cluster.VMRunning
	}

	if action == "stop" {
		return live == cluster.VMStopped
	}

	return false
}

// forceShutdown implements shutdown with Force: skip the ACPI request and stop
// the VM directly, recording the stop as its own audit entry (same pattern as
// Delete's force-stop).
func forceShutdown(ctx context.Context, deps BulkDeps, entity Entity, clusterName string, vmid int) (string, error) {
	upid, err := invokeAction(ctx, deps.Writer, entity.Node, entity.VMID, "stop")
	if err != nil {
		return "", fmt.Errorf("cluster stop: %w", err)
	}

	deps.Audit.RecordAction(ctx, deps.Actor.Username, clusterName, vmid, "stop")

	return upid, nil
}

// invokeAction issues a power action through the writer's ActionTasker
// capability when present, so the UPID is returned; otherwise it falls back to
// the plain Writer.Action and reports no task.
func invokeAction(ctx context.Context, writer cluster.Writer, node string, vmid int, action string) (string, error) {
	if tasker, ok := writer.(cluster.ActionTasker); ok {
		return tasker.ActionTask(ctx, node, vmid, action)
	}

	return "", writer.Action(ctx, node, vmid, action)
}

const lockRetryBudget = 30 * time.Second

var (
	// LockRetryPollInterval is the interval between retries when a VM is
	// locked. A var so tests can shorten it.
	LockRetryPollInterval = 2 * time.Second
	// MaxLockRetryWait bounds the total retry-on-lock wait. A var so tests
	// can shorten it.
	MaxLockRetryWait = lockRetryBudget
)

// actionWithLockRetry reports the lock name if the retry budget expires.
func actionWithLockRetry(ctx context.Context, deps BulkDeps, entity Entity, action string) (string, error) {
	upid, lockName, err := retryWhileLocked(ctx, func() (string, error) {
		return invokeAction(ctx, deps.Writer, entity.Node, entity.VMID, action)
	})
	if lockName != "" {
		return "", fmt.Errorf("VM %d is locked by a %s; retry once it completes", entity.VMID, lockName)
	}

	return upid, err
}

// retryWhileLocked dispatches a write again while Proxmox answers "VM is
// locked (name)". When MaxLockRetryWait runs out it returns the lock's name
// and no error: each caller words its own.
func retryWhileLocked(ctx context.Context, dispatch func() (string, error)) (upid, lockName string, err error) {
	upid, err = dispatch()

	lockName, locked := extractLockName(err)
	if !locked {
		return upid, "", err
	}

	deadline := time.NewTimer(MaxLockRetryWait)
	defer deadline.Stop()

	ticker := time.NewTicker(LockRetryPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			upid, err = dispatch()
			if _, stillLocked := extractLockName(err); !stillLocked {
				return upid, "", err
			}
		case <-deadline.C:
			return "", lockName, nil
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
}

// extractLockName checks whether err is a Proxmox "VM is locked" error and
// returns the lock name. Proxmox's message format is:
//
// "VM is locked (backup)"
// "VM is locked (snapshot-delete)"
//
// The lock name is returned without parentheses.
func extractLockName(err error) (string, bool) {
	if err == nil {
		return "", false
	}

	msg := err.Error()

	idx := strings.Index(msg, "VM is locked (")
	if idx < 0 {
		return "", false
	}

	start := idx + len("VM is locked (")

	end := strings.IndexByte(msg[start:], ')')
	if end < 0 {
		return "", false
	}

	return msg[start : start+end], true
}

// Delete permanently destroys a VM and its disks. A running VM requires Force,
// which separately audits the stop and bounds the wait for it to take effect.
func Delete(ctx context.Context, deps WriteDeps) error {
	entity, err := deps.resolve(deps.Store)
	if err != nil {
		return err
	}

	if err := deps.Writer.Delete(ctx, entity.Node, entity.VMID); err != nil {
		// Any non-"running" error, or a "running" error without Force, propagates.
		if !errors.Is(err, cluster.ErrVMRunning) || !deps.Force {
			return fmt.Errorf("cluster delete: %w", err)
		}

		if err := forceStop(ctx, deps, entity); err != nil {
			return err
		}

		if err := deleteWithRetry(ctx, deps, entity); err != nil {
			return fmt.Errorf("cluster delete: %w", err)
		}
	}

	// The VM is gone: a dropped request must not skip the cleanup.
	ctx = context.WithoutCancel(ctx)

	cleanupSnapshotSchedule(ctx, deps)

	// The VMID is free now: a lease left behind would bind to whatever VM
	// reuses it.
	dropLeaseRow(ctx, deps.Store, deps.Log, deps.ClusterName, deps.VMID)
	dropAddressRows(ctx, deps)

	if deps.Policy != nil {
		deps.Policy.ForgetCreate(deps.ClusterName, entity.Pool, entity.Name)
	}

	deps.record(ctx, "delete")

	_, _ = deps.Refresher.Refresh(ctx)

	return nil
}

// forceStop stops a running VM so Delete can proceed, and records the stop as a
// separate audit entry. The node/vmid come from the already-resolved entity -
// the caller cannot supply them (root cause, structurally closed).
func forceStop(ctx context.Context, deps WriteDeps, entity Entity) error {
	if err := deps.Writer.Action(ctx, entity.Node, entity.VMID, "stop"); err != nil {
		return fmt.Errorf("cluster stop: %w", err)
	}

	deps.record(ctx, "stop")

	return nil
}

// deleteWithRetry retries the destroy while the cluster still reports the VM as
// running, polling until the force-stop takes effect or maxForceStopWait
// elapses. A non-"running" error is returned immediately; only ErrVMRunning is
// retried. The Refresher is ticked between attempts so the projection catches
// up for subsequent reads.
func deleteWithRetry(ctx context.Context, deps WriteDeps, entity Entity) error {
	err := deps.Writer.Delete(ctx, entity.Node, entity.VMID)
	if err == nil || !errors.Is(err, cluster.ErrVMRunning) {
		return err
	}

	deadline := time.NewTimer(maxForceStopWait)
	defer deadline.Stop()

	ticker := time.NewTicker(forceStopPoll)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			_, _ = deps.Refresher.Refresh(ctx)

			err = deps.Writer.Delete(ctx, entity.Node, entity.VMID)
			if err == nil || !errors.Is(err, cluster.ErrVMRunning) {
				return err
			}
		case <-deadline.C:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// ClearDescription removes a VM's description after the same ownership
// check as Patch (which treats "" as "leave unchanged").
func ClearDescription(ctx context.Context, deps WriteDeps) error {
	entity, err := deps.resolve(deps.Store)
	if err != nil {
		return err
	}

	if err := deps.Writer.ClearDescription(ctx, entity.Node, entity.VMID); err != nil {
		return fmt.Errorf("cluster clear description: %w", err)
	}

	deps.record(ctx, "edit_description")

	_, _ = deps.Refresher.Refresh(ctx)

	return nil
}

// Patch updates the name or description. A rename takes precedence in the audit trail.
func Patch(ctx context.Context, deps WriteDeps, name, description string) error {
	if name == "" && strings.TrimSpace(description) == "" {
		return ErrEmptyPatch
	}

	name = NormalizeName(name)

	if name != "" {
		if err := ValidateName(name); err != nil {
			return err
		}
	}

	if len(description) > maxDescriptionLength {
		return ErrDescriptionTooLong
	}

	entity, err := deps.resolve(deps.Store)
	if err != nil {
		return err
	}

	if name != "" && name != entity.Name {
		if err := ensureNameFree(deps, entity.Pool, name); err != nil {
			return err
		}
	}

	if err := deps.Writer.Patch(ctx, entity.Node, entity.VMID, name, description); err != nil {
		return fmt.Errorf("cluster patch: %w", err)
	}

	auditAction := "edit_description"
	if name != "" {
		auditAction = "rename"
	}

	deps.record(ctx, auditAction)

	_, _ = deps.Refresher.Refresh(ctx)

	return nil
}

// ensureNameFree refuses a rename onto a name another VM in the pool already
// carries, with the same error create returns. Nil-safe: without a Policy the
// check is skipped (production always wires one).
func ensureNameFree(deps WriteDeps, pool, name string) error {
	if deps.Policy == nil {
		return nil
	}

	taken, err := deps.Policy.PoolHasName(deps.ClusterName, pool, name)
	if err != nil {
		return fmt.Errorf("pool name check: %w", err)
	}

	if taken {
		return fmt.Errorf("%w: %q is already used by a VM in your pool", ErrNameTaken, name)
	}

	return nil
}

// cleanupSnapshotSchedule removes the VM's automatic snapshot schedule so a
// recycled VMID cannot inherit it. Nil-safe; a failure is only logged, since
// the sweeper's pool check still refuses a reused VMID.
func cleanupSnapshotSchedule(ctx context.Context, deps WriteDeps) {
	if deps.Store == nil {
		return
	}

	if err := deps.Store.DeleteSnapshotSchedule(ctx, deps.ClusterName, deps.VMID); err != nil && deps.Log != nil {
		deps.Log.WarnContext(ctx, "snapshot schedule not removed", "component", "vm", "cluster", deps.ClusterName, "vmid", deps.VMID, "error", err)
	}
}
