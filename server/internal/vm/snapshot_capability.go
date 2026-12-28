package vm

import (
	"cmp"
	"context"
	"fmt"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/logctx"
)

// Reason codes of a snapshot refusal; the web UI translates them.
const (
	// SnapshotReasonNeedsQCOW2: the storage snapshots qcow2 disks only.
	SnapshotReasonNeedsQCOW2 = "disk_needs_qcow2"
	// SnapshotReasonStorage: the storage never snapshots.
	SnapshotReasonStorage = "storage_unsupported"
	// SnapshotReasonCluster: Proxmox refuses and PVMSS cannot tell which disk is at fault.
	SnapshotReasonCluster = "cluster_refused"
	// SnapshotReasonNotRunning: RAM state needs a running VM.
	SnapshotReasonNotRunning = "vm_not_running"
	// SnapshotReasonVMStateStorage: no storage accepts the RAM state.
	SnapshotReasonVMStateStorage = "vmstate_storage_unsupported"
)

// defaultVMStateStorage is where Proxmox writes RAM state when no storage of the VM accepts it.
const defaultVMStateStorage = "local"

// SnapshotReason says why a snapshot is refused, and for which disk if one is at fault.
type SnapshotReason struct {
	Code    string `json:"code"`
	Disk    string `json:"disk,omitempty"`
	Storage string `json:"storage,omitempty"`
	Format  string `json:"format,omitempty"`
}

// SnapshotCapability describes whether this VM can take snapshots and
// RAM-state snapshots right now. Reasons explain CanSnapshot, VMStateReasons
// explain CanVMState when the VM can otherwise be snapshotted.
type SnapshotCapability struct {
	CanSnapshot    bool
	CanVMState     bool
	Reasons        []SnapshotReason
	VMStateReasons []SnapshotReason
}

// capability asks Proxmox whether the VM can be snapshotted: its answer covers
// every storage plugin and config edits the projection has not seen yet. The
// local rules explain a refusal, and decide alone when Proxmox does not answer.
func (deps SnapshotDependencies) capability(ctx context.Context, entity Entity) SnapshotCapability {
	reasons := snapshotReasons(entity, deps.Index)

	if reader, ok := deps.Reader.(cluster.SnapshotFeatureReader); ok {
		available, err := reader.SnapshotAvailable(ctx, entity.Node, entity.VMID)

		switch {
		case err != nil:
			logctx.From(ctx).WarnContext(ctx, "snapshot feature check failed, using local storage rules",
				"component", "snapshots", "cluster", deps.ClusterName, "vmid", entity.VMID, "node", entity.Node, "error", err)
		case available:
			reasons = []SnapshotReason{}
		case len(reasons) == 0:
			reasons = []SnapshotReason{{Code: SnapshotReasonCluster}}
		}
	}

	vmStateReasons := vmStateReasons(entity, deps.Index)

	return SnapshotCapability{
		CanSnapshot:    len(reasons) == 0,
		CanVMState:     len(reasons) == 0 && len(vmStateReasons) == 0,
		Reasons:        reasons,
		VMStateReasons: vmStateReasons,
	}
}

// refusal is the error a create must return before it reaches the cluster, or nil.
func (c SnapshotCapability) refusal(vmstate bool) error {
	if !c.CanSnapshot {
		return fmt.Errorf("%w: %s", ErrSnapshotUnsupportedStorage, c.Reasons[0])
	}

	if !vmstate || c.CanVMState {
		return nil
	}

	if c.VMStateReasons[0].Code == SnapshotReasonNotRunning {
		return ErrVMStateRequiresRunning
	}

	return fmt.Errorf("%w: %s", ErrVMStateUnsupportedStorage, c.VMStateReasons[0])
}

// String is the reason for logs and API messages, not for the web UI.
func (r SnapshotReason) String() string {
	switch r.Code {
	case SnapshotReasonNeedsQCOW2:
		return fmt.Sprintf("disk %s is %s on storage %s, which only snapshots qcow2 disks", r.Disk, r.Format, r.Storage)
	case SnapshotReasonStorage:
		return fmt.Sprintf("disk %s is on storage %s, which does not support snapshots", r.Disk, r.Storage)
	case SnapshotReasonVMStateStorage:
		return fmt.Sprintf("storage %s does not accept RAM state", r.Storage)
	case SnapshotReasonNotRunning:
		return "the VM must be running to capture RAM state"
	default:
		return "Proxmox reports that this VM cannot be snapshotted"
	}
}

// snapshotReasons lists the volumes known to block a snapshot. A storage or
// plugin PVMSS does not know blocks nothing: Proxmox has the last word.
func snapshotReasons(entity Entity, index *inventory.Index) []SnapshotReason {
	reasons := []SnapshotReason{}

	for _, volume := range entity.SnapshotVolumes {
		storage, ok := nodeStorage(index, entity.Node, volume.Storage)
		if !ok {
			continue
		}

		reason := SnapshotReason{Disk: volume.Key, Storage: volume.Storage, Format: cmp.Or(volume.Format, cluster.DiskFormatRaw)}

		switch cluster.StorageSnapshotSupport(storage.PluginType, volume.Format) {
		case cluster.SnapshotNeedsQCOW2:
			reason.Code = SnapshotReasonNeedsQCOW2
		case cluster.SnapshotUnsupported:
			reason.Code = SnapshotReasonStorage
		case cluster.SnapshotSupported, cluster.SnapshotUnknown:
			continue
		}

		reasons = append(reasons, reason)
	}

	return reasons
}

// vmStateReasons follows qemu-server's find_vmstate_storage: the storage named
// in the config, else any storage of the VM that accepts RAM state, else local.
func vmStateReasons(entity Entity, index *inventory.Index) []SnapshotReason {
	if entity.Status != cluster.VMRunning {
		return []SnapshotReason{{Code: SnapshotReasonNotRunning}}
	}

	target := entity.VMStateStorage
	if target == "" {
		for _, volume := range entity.SnapshotVolumes {
			if storage, ok := nodeStorage(index, entity.Node, volume.Storage); !ok || cluster.StorageAllowsVMState(storage.Content) {
				return []SnapshotReason{}
			}
		}

		target = defaultVMStateStorage
	}

	if storage, ok := nodeStorage(index, entity.Node, target); ok && !cluster.StorageAllowsVMState(storage.Content) {
		return []SnapshotReason{{Code: SnapshotReasonVMStateStorage, Storage: target}}
	}

	return []SnapshotReason{}
}

func nodeStorage(index *inventory.Index, node, name string) (cluster.Storage, bool) {
	if index == nil {
		return cluster.Storage{}, false
	}

	for _, storage := range index.StoragesByNode[node] {
		if storage.Name == name {
			return storage, true
		}
	}

	return cluster.Storage{}, false
}
