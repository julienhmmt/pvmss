package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"pvmss/server/internal/logctx"
)

// diskOrigin says how a volume is filled, which decides its default format.
type diskOrigin int

const (
	diskNew    diskOrigin = iota // an empty volume
	diskCopied                   // a full clone or an imported image
)

// isFileStorage reports whether a storage plugin keeps disks as image files.
// Proxmox creates them raw by default, which cannot be snapshotted.
func isFileStorage(pluginType string) bool {
	switch pluginType {
	case storagePluginDir, pluginNFS, "cifs", storagePluginCephFS, "glusterfs":
		return true
	default:
		return false
	}
}

// diskFormat returns the format to request for a disk, or "" to leave it to
// Proxmox. File storages get qcow2, the only format they can snapshot. LVM gets
// it for copies only: a new disk already defaults to qcow2 when the storage can
// snapshot, while a copy keeps the source format, and Proxmox falls back to raw
// where qcow2 is not supported.
//
// A failed lookup must not block the disk: Proxmox then picks the format.
func (p Proxmox) diskFormat(ctx context.Context, node, storage string, origin diskOrigin) string {
	if storage == "" {
		return ""
	}

	var status struct {
		Type string `json:"type"`
	}

	path := fmt.Sprintf("/nodes/%s/storage/%s/status", url.PathEscape(node), url.PathEscape(storage))
	if err := p.rest().read(ctx, http.MethodGet, path, nil, "storage type", &status); err != nil {
		logctx.From(ctx).WarnContext(ctx, "storage type unknown, proxmox picks the disk format",
			"component", "cluster", "node", node, "storage", storage, "error", err)

		return ""
	}

	if isFileStorage(status.Type) || (origin == diskCopied && status.Type == storagePluginLVM) {
		return DiskFormatQCOW2
	}

	return ""
}

// tpmFormat returns the format of a TPM volume beside a disk of the given
// format. Proxmox VE stores the TPM state in qcow2 since 9.1 and rejects the
// option before.
func (p Proxmox) tpmFormat(ctx context.Context, format string) string {
	if format == "" {
		return ""
	}

	version, err := proxmoxVersion(ctx, p.rest())
	if err != nil {
		logctx.From(ctx).WarnContext(ctx, "proxmox version unknown, the tpm volume stays raw", "component", "cluster", "error", err)

		return ""
	}

	var major, minor int
	if _, err := fmt.Sscanf(version, "%d.%d", &major, &minor); err != nil || major < 9 || (major == 9 && minor < 1) {
		return ""
	}

	return format
}

func formatOption(format string) string {
	if format == "" {
		return ""
	}

	return ",format=" + format
}
