package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// CloneVM implements Creator via POST /nodes/{sourceNode}/qemu/{sourceVMID}/clone.
// The form fields mirror ProxMate's minimal clone: newid, name,
// full, pool, and optional storage (only sent for a full clone to a different
// storage). A linked clone omits storage so Proxmox keeps the disk on the
// source's storage. TargetNode is intentionally not sent (cross-node clone is forbidden; the
// clone stays on SourceNode). Pool is always sent so the
// cloned VM lands in the actor's personal pool.
func (p Proxmox) CloneVM(ctx context.Context, spec CloneSpec) (string, error) {
	form := url.Values{
		"newid": {strconv.Itoa(spec.NewVMID)},
		"name":  {spec.Name},
		"full":  {boolToStr(spec.Full)},
		"pool":  {spec.Pool},
	}

	if spec.Full && spec.Storage != "" {
		form.Set("storage", spec.Storage)
	}

	if spec.Full {
		// One format covers the whole copy: Proxmox keeps the default of the
		// storages that do not support it.
		for _, storage := range spec.DiskStorages {
			if format := p.diskFormat(ctx, spec.SourceNode, storage, diskCopied); format != "" {
				form.Set("format", format)
				break
			}
		}
	}

	var upid string
	if err := p.rest().read(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/clone", url.PathEscape(spec.SourceNode), spec.SourceVMID), form, "clone task", &upid); err != nil {
		return "", wrapVMIDCollision(err)
	}

	return upid, nil
}

// boolToStr returns "1" for true and "0" for false - the Proxmox API's boolean
//
//	encoding (matches ProxMate's `opts.full? '1': '0'`).
func boolToStr(b bool) string {
	if b {
		return "1"
	}

	return "0"
}
