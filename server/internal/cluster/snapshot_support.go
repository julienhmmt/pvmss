package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// SnapshotSupport is what a storage plugin allows for a disk of a given format.
type SnapshotSupport int

// Snapshot support levels of a (plugin, format) pair.
const (
	// SnapshotUnknown is a plugin PVMSS does not know, such as a third-party
	// one: only Proxmox can tell.
	SnapshotUnknown SnapshotSupport = iota
	SnapshotSupported
	// SnapshotNeedsQCOW2 is a storage that snapshots qcow2 disks only.
	SnapshotNeedsQCOW2
	// SnapshotUnsupported is a storage that never snapshots.
	SnapshotUnsupported
)

const (
	// DiskFormatQCOW2 is the image format that snapshots on any image storage.
	DiskFormatQCOW2 = "qcow2"
	// DiskFormatRaw is what a volume without a format suffix holds.
	DiskFormatRaw = "raw"
)

// StorageSnapshotSupport mirrors volume_has_feature('snapshot') of the Proxmox
// storage plugins. Plain LVM snapshots qcow2 volumes since Proxmox VE 9: such
// a volume only exists on a storage with snapshot-as-volume-chain, so the
// format alone decides. An empty format means raw.
func StorageSnapshotSupport(pluginType, format string) SnapshotSupport {
	switch pluginType {
	case "zfspool", "zfs", storagePluginLVMThin, "rbd":
		return SnapshotSupported
	case "btrfs":
		if format == "vmdk" {
			return SnapshotNeedsQCOW2
		}

		return SnapshotSupported
	case storagePluginDir, pluginNFS, "cifs", storagePluginCephFS, "glusterfs", storagePluginLVM:
		if format == DiskFormatQCOW2 {
			return SnapshotSupported
		}

		return SnapshotNeedsQCOW2
	case "iscsi", "iscsidirect", "esxi", storagePluginPBS:
		return SnapshotUnsupported
	default:
		return SnapshotUnknown
	}
}

// StorageAllowsVMState reports whether Proxmox writes RAM state to a storage
// with this content list. Like qemu-server, it refuses only a storage that
// lists VM disks without RAM state: the legacy images type covers both, and a
// storage without any VM content is accepted.
func StorageAllowsVMState(content string) bool {
	allowed := true

	for capability := range strings.SplitSeq(content, ",") {
		switch strings.TrimSpace(capability) {
		case storageContentImages, storageContentVMState:
			return true
		case storageContentVMVol:
			allowed = false
		}
	}

	return allowed
}

// parseSnapshotVolumes lists every volume Proxmox snapshots with the VM: the
// data disks on any slot plus the EFI and TPM volumes, never a CD-ROM or
// cloud-init drive.
func parseSnapshotVolumes(cfg proxmoxVMConfig) []Disk {
	var volumes []Disk

	add := func(key string, bus DiskBus, index int) {
		value := cfg.str(key)
		if value == "" || value == proxmoxEmptyVolume || isCDROMValue(value) || isCloudInitVolume(value) {
			return
		}

		if storage, sizeGB, format := parseDiskValue(value); storage != "" {
			volumes = append(volumes, Disk{Key: key, Bus: bus, BusIndex: index, Storage: storage, SizeGB: sizeGB, Format: format})
		}
	}

	for _, bus := range []DiskBus{DiskBusVirtio, DiskBusSCSI, DiskBusSATA, DiskBusIDE} {
		for index := range proxmoxBusRange[bus] + 1 {
			add(fmt.Sprintf("%s%d", bus, index), bus, index)
		}
	}

	add("efidisk0", "", 0)
	add(tpmStateKey, "", 0)

	return volumes
}

func isCDROMValue(value string) bool {
	for option := range strings.SplitSeq(value, ",") {
		if option == "media=cdrom" {
			return true
		}
	}

	return false
}

// SnapshotAvailable implements SnapshotFeatureReader with the check Proxmox
// itself runs before a snapshot, whatever the storage plugin.
func (p Proxmox) SnapshotAvailable(ctx context.Context, node string, vmid int) (bool, error) {
	var feature struct {
		HasFeature proxmoxBool `json:"hasFeature"`
	}

	path := fmt.Sprintf("/nodes/%s/qemu/%d/feature?feature=snapshot", url.PathEscape(node), vmid)
	if err := p.rest().read(ctx, http.MethodGet, path, nil, "snapshot feature", &feature); err != nil {
		return false, err
	}

	return bool(feature.HasFeature), nil
}
