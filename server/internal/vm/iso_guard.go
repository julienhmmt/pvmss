package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"strings"
)

// ISO ejection reasons, returned to the client and suffixed to the audit action.
const (
	ISOReasonMissing  = "missing"
	ISOReasonDisabled = "disabled"
)

// ErrISOEjectFailed reports that an unavailable ISO could not be ejected, so
// the start was aborted instead of hitting Proxmox's raw "does not exist".
var ErrISOEjectFailed = errors.New("unavailable iso could not be disconnected")

// ISOLister lists the ISO files present on the cluster's storages.
type ISOLister interface {
	ListISOs(ctx context.Context) ([]cluster.ISOImage, error)
}

// ISOGuard checks a VM's mounted ISO before start. Approved is the cluster's
// catalog ISO list; Lister may be nil (the presence check is then skipped).
type ISOGuard struct {
	Approved []catalog.ISO
	Lister   ISOLister
}

// EjectedISO describes an ISO ejected before a start.
type EjectedISO struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// ActionResult is the outcome of a power action.
type ActionResult struct {
	UPID       string
	EjectedISO *EjectedISO
}

// ejectUnavailableISO ejects the mounted ISO when it is disabled in the
// catalog or gone from storage, on start only. Returns nil when nothing was ejected.
func ejectUnavailableISO(ctx context.Context, deps BulkDeps, entity Entity, clusterName, action string) (*EjectedISO, error) {
	if action != actionStart || deps.ISOGuard == nil || entity.CDROM.State != cluster.CDROMMounted {
		return nil, nil
	}

	volID := entity.CDROM.ISOVolID

	reason := deps.ISOGuard.unavailableReason(ctx, volID)
	if reason == "" {
		return nil, nil
	}

	_, file, _ := strings.Cut(volID, ":iso/")

	if err := deps.Writer.SetCDROM(ctx, entity.Node, entity.VMID, cluster.CDROMState{State: cluster.CDROMEmpty}); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrISOEjectFailed, file, err)
	}

	if err := deps.Audit.RecordAction(ctx, deps.Actor.Username, clusterName, entity.VMID, "cdrom_eject_iso_"+reason); err != nil {
		return nil, fmt.Errorf(auditWrapFmt, err)
	}

	return &EjectedISO{File: file, Reason: reason}, nil
}

func (g *ISOGuard) unavailableReason(ctx context.Context, volID string) string {
	if !approvedISOVolume(g.Approved, volID) {
		return ISOReasonDisabled
	}

	if g.Lister == nil {
		return ""
	}

	images, err := g.Lister.ListISOs(ctx)
	if err != nil {
		// Unknown presence: let the start proceed; Proxmox reports the real error.
		return ""
	}

	// Node is ignored: a shared storage is listed under one node only, and a
	// false "missing" would eject a valid ISO.
	for _, image := range images {
		if image.Storage+":iso/"+image.File == volID {
			return ""
		}
	}

	return ISOReasonMissing
}
