package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Snapshot is a live snapshot entry owned by the cluster, not PVMSS.
type Snapshot = cluster.VMSnapshot

var (
	// ErrInvalidSnapshotName reports an invalid or reserved snapshot name.
	ErrInvalidSnapshotName = errors.New("invalid snapshot name")
	// ErrDuplicateSnapshotName reports a name already used by the VM.
	ErrDuplicateSnapshotName = errors.New("duplicate snapshot name")
	// ErrMaxSnapshotsReached reports a VM at its configured snapshot gabarit.
	ErrMaxSnapshotsReached = errors.New("maximum snapshots reached")
	// ErrVMStateRequiresRunning reports RAM-state capture on a stopped VM.
	ErrVMStateRequiresRunning = errors.New("vmstate requires a running vm")
	// ErrVMStateUnsupportedStorage reports a disk on incompatible storage.
	ErrVMStateUnsupportedStorage = errors.New("vmstate storage is unsupported")
	// ErrSnapshotUnsupportedStorage reports a disk on storage that cannot
	// hold snapshots (iscsi, raw on lvm or file storage). Proxmox rejects such
	// a create outright, so PVMSS refuses before dispatching.
	ErrSnapshotUnsupportedStorage = errors.New("snapshot storage is unsupported")
	// ErrSnapshotNotFound reports a missing snapshot on an otherwise resolved VM.
	ErrSnapshotNotFound = errors.New("snapshot not found")
	// ErrVMLocked reports a Proxmox lock that did not clear within the retry
	// budget. The error message names the lock; a
	// lock=snapshot-delete left behind by a failed delete carries the
	// operator command `qm unlock <vmid>`.
	ErrVMLocked = errors.New("vm is locked")
)

const maxSnapshotNameLength = 40

// currentSnapshotName is Proxmox's pseudo-entry for the live state - filtered
// from lists, never a real snapshot, but resolvable for config reads.
const currentSnapshotName = "current"

// reservedSnapshotNames collide with sibling snapshot routes (rollback, config,
// snapshot-schedule) so operators never create a snapshot that looks like one.
var reservedSnapshotNames = map[string]bool{
	currentSnapshotName: true,
	"rollback":          true,
	"config":            true,
	"snapshot-schedule": true,
}

// snapshotNamePattern mirrors Proxmox's own pve-configid format
// (^[a-z][a-z0-9_-]+$ case-insensitive): a leading letter, at least two
// characters, no dots. Anything looser is accepted here and then rejected by
// Proxmox, which the user only sees as a failed request.
var snapshotNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]+$`)

// SnapshotDependencies contains the resolved read, write, policy, and audit dependencies.
type SnapshotDependencies struct {
	Store *store.Store
	Target

	Reader  cluster.SnapshotReader
	Writer  cluster.SnapshotWriter
	Policy  *policy.Policy
	Gabarit policy.Gabarit
	Audit   AuditRecorder
}

// ValidateSnapshotName validates the single accepted snapshot-name policy.
func ValidateSnapshotName(name string) error {
	if reservedSnapshotNames[name] || len(name) > maxSnapshotNameLength || !snapshotNamePattern.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrInvalidSnapshotName, name)
	}

	return nil
}

// ListSnapshots returns live snapshots, the configured per-VM snapshot
// gabarit, and the VM's current snapshot capability.
func ListSnapshots(ctx context.Context, deps SnapshotDependencies) ([]Snapshot, int, SnapshotCapability, error) {
	entity, err := deps.resolve()
	if err != nil {
		return nil, 0, SnapshotCapability{}, err
	}

	snapshots, err := deps.Reader.ListSnapshots(ctx, entity.Node, entity.VMID)
	if err != nil {
		return nil, 0, SnapshotCapability{}, fmt.Errorf("list snapshots: %w", err)
	}

	gabarit, err := deps.readGabarit(ctx)
	if err != nil {
		return nil, 0, SnapshotCapability{}, err
	}

	return visibleSnapshots(snapshots), gabarit.MaxSnapshots, deps.capability(ctx, entity), nil
}

// CreateSnapshot validates and dispatches an asynchronous snapshot creation.
//
//nolint:wsl_v5 // snapshot guards remain ordered within each domain operation
func CreateSnapshot(ctx context.Context, deps SnapshotDependencies, name, description string, vmstate bool) (string, error) {
	entity, err := deps.resolve()
	if err != nil {
		return "", err
	}
	if err := ValidateSnapshotName(name); err != nil {
		return "", err
	}

	snapshots, err := deps.Reader.ListSnapshots(ctx, entity.Node, entity.VMID)
	if err != nil {
		return "", fmt.Errorf("list snapshots before create: %w", err)
	}
	snapshots = visibleSnapshots(snapshots)
	if snapshotNameExists(snapshots, name) {
		return "", fmt.Errorf("%w: a snapshot named %q already exists", ErrDuplicateSnapshotName, name)
	}
	gabarit, err := deps.readGabarit(ctx)
	if err != nil {
		return "", err
	}
	maxSnapshots := gabarit.MaxSnapshots
	// A zero gabarit field means no cap.
	if maxSnapshots != 0 && len(snapshots) >= maxSnapshots {
		return "", fmt.Errorf("%w: this VM already holds the maximum of %d snapshots", ErrMaxSnapshotsReached, maxSnapshots)
	}
	if err := deps.capability(ctx, entity).refusal(vmstate); err != nil {
		return "", err
	}

	upid, err := snapshotWithLockRetry(ctx, deps, func() (string, error) {
		return deps.Writer.CreateSnapshot(ctx, entity.Node, entity.VMID, name, description, vmstate)
	})
	if err != nil {
		return "", err
	}
	recordSnapshotAction(ctx, deps, "vm_snapshot_create")

	return upid, nil
}

// RollbackSnapshot validates existence and dispatches an asynchronous rollback.
func RollbackSnapshot(ctx context.Context, deps SnapshotDependencies, name string) (string, error) {
	return changeSnapshot(ctx, deps, name, "vm_snapshot_rollback", deps.Writer.RollbackSnapshot)
}

// DeleteSnapshot validates existence and dispatches an asynchronous deletion.
func DeleteSnapshot(ctx context.Context, deps SnapshotDependencies, name string) (string, error) {
	return changeSnapshot(ctx, deps, name, "vm_snapshot_delete", deps.Writer.DeleteSnapshot)
}

func changeSnapshot(ctx context.Context, deps SnapshotDependencies, name, action string, change func(ctx context.Context, node string, vmid int, name string) (string, error)) (string, error) {
	entity, err := findSnapshotTarget(ctx, deps, name)
	if err != nil {
		return "", err
	}

	if action == "vm_snapshot_rollback" && deps.Store != nil {
		defer deps.Store.LockPrivateNetworks()()

		if err := deps.authorizeRollback(ctx, entity, name); err != nil {
			return "", err
		}
	}

	var free func()
	if action == "vm_snapshot_rollback" && deps.Policy != nil {
		free, err = reserveRollback(ctx, deps, entity, name)
		if err != nil {
			return "", err
		}
	}

	upid, err := snapshotWithLockRetry(ctx, deps, func() (string, error) {
		return change(ctx, entity.Node, entity.VMID, name)
	})
	if free != nil {
		if err != nil {
			free()
		} else if reader, ok := deps.Reader.(TaskReader); ok {
			go func() {
				bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), MaxCreateTaskWait+time.Second)
				defer cancel()

				if errors.Is(WaitCreateTask(bounded, reader, upid), ErrCreateTaskFailed) {
					free()
				}
			}()
		}
	}

	if err != nil {
		return "", err
	}

	recordSnapshotAction(ctx, deps, action)

	return upid, nil
}

// snapshotWithLockRetry dispatches a snapshot write, retrying when Proxmox
// rejects it with "VM is locked (lockname)" - the same bounded retry-on-lock
// as the power actions, reusing extractLockName and the
// LockRetryPollInterval / MaxLockRetryWait budgets. A VM stuck at
// lock=snapshot-delete (NFS ESTALE, pegaprox incident #422) cannot clear
// itself by waiting: the expiry error then tells the operator to run
// `qm unlock <vmid>` on the node.
func snapshotWithLockRetry(ctx context.Context, deps SnapshotDependencies, dispatch func() (string, error)) (string, error) {
	upid, lockName, err := retryWhileLocked(ctx, dispatch)

	switch lockName {
	case "":
		return upid, err
	case "snapshot-delete":
		return "", fmt.Errorf("%w: VM %d is locked by a %s left behind by a failed snapshot delete - run `qm unlock %d` on the node", ErrVMLocked, deps.VMID, lockName, deps.VMID)
	default:
		return "", fmt.Errorf("%w: VM %d is locked by a %s; retry once it completes", ErrVMLocked, deps.VMID, lockName)
	}
}

// SnapshotConfig returns one snapshot's stored config as a flat key→value
// map - the pre-rollback diff. "current" (the pseudo-entry,
// filtered from lists) maps to the live config. A named snapshot must exist
// (404 snapshot_not_found); "current" always resolves.
func SnapshotConfig(ctx context.Context, deps SnapshotDependencies, name string) (map[string]string, error) {
	var (
		entity Entity
		err    error
	)
	if name == currentSnapshotName {
		entity, err = deps.resolve()
	} else {
		entity, err = findSnapshotTarget(ctx, deps, name)
	}

	if err != nil {
		return nil, err
	}

	reader, ok := deps.Reader.(cluster.SnapshotConfigReader)
	if !ok {
		return nil, cluster.ErrNotImplemented
	}

	config, err := reader.SnapshotConfig(ctx, entity.Node, entity.VMID, name)
	if err != nil {
		return nil, fmt.Errorf("read snapshot config: %w", err)
	}

	return config, nil
}

//nolint:wsl_v5 // snapshot guards remain ordered within each domain operation
func findSnapshotTarget(ctx context.Context, deps SnapshotDependencies, name string) (Entity, error) {
	entity, err := deps.resolve()
	if err != nil {
		return Entity{}, err
	}

	snapshots, err := deps.Reader.ListSnapshots(ctx, entity.Node, entity.VMID)
	if err != nil {
		return Entity{}, fmt.Errorf("list snapshots before action: %w", err)
	}
	if !snapshotNameExists(visibleSnapshots(snapshots), name) {
		return Entity{}, fmt.Errorf("%w: %q", ErrSnapshotNotFound, name)
	}

	return entity, nil
}

func (deps SnapshotDependencies) readGabarit(ctx context.Context) (policy.Gabarit, error) {
	if deps.Policy != nil {
		return deps.Policy.Gabarit(ctx, deps.ClusterName)
	}

	if deps.Gabarit.MaxSnapshots == 0 {
		return policy.Gabarit{}, policy.ErrUnavailable
	}

	return deps.Gabarit, nil
}

func visibleSnapshots(snapshots []Snapshot) []Snapshot {
	visible := make([]Snapshot, 0, len(snapshots))
	for _, snapshot := range snapshots {
		if snapshot.Name != currentSnapshotName {
			visible = append(visible, snapshot)
		}
	}

	return visible
}

func snapshotNameExists(snapshots []Snapshot, name string) bool {
	return slices.ContainsFunc(snapshots, func(snapshot Snapshot) bool { return snapshot.Name == name })
}

func recordSnapshotAction(ctx context.Context, deps SnapshotDependencies, action string) {
	deps.Audit.RecordAction(ctx, deps.Actor.Username, deps.ClusterName, deps.VMID, action)
}

func (deps SnapshotDependencies) authorizeRollback(ctx context.Context, entity Entity, name string) error {
	cfg, err := deps.Store.PreparedNetworks(ctx, deps.ClusterName)
	if err != nil || len(cfg.VNets) == 0 {
		return err
	}

	if err := checkLivePrivateNICs(ctx, deps.Reader, entity, cfg, "current"); err != nil {
		return err
	}

	return checkLivePrivateNICs(ctx, deps.Reader, entity, cfg, name)
}

func reserveRollback(ctx context.Context, deps SnapshotDependencies, e Entity, name string) (func(), error) {
	q, err := deps.Policy.Quota(ctx, deps.ClusterName, auth.Identity{Pool: e.Pool})
	if err != nil || q.Unlimited() {
		return nil, err
	}

	reader, ok := deps.Reader.(cluster.SnapshotConfigReader)
	if !ok {
		if deps.Actor.IsAdmin {
			return nil, nil
		}

		return nil, cluster.ErrNotImplemented
	}

	cfg, err := reader.SnapshotConfig(ctx, e.Node, e.VMID, name)
	if err != nil && deps.Actor.IsAdmin {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	value := func(key string, fallback int) int {
		raw, exists := cfg[key]
		if !exists {
			return fallback
		}

		n, _ := strconv.Atoi(raw)

		return n
	}

	return deps.Policy.ReserveResources(ctx, deps.ClusterName, e.Pool, e.Name, e.VMID, value("sockets", 1)*value("cores", 1), value("memory", 512), deps.Actor.IsAdmin)
}
