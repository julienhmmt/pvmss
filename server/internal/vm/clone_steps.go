package vm

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"slices"
)

// Names of the steps, saved in CloneProgress.Step. stepClone is the Proxmox task.
const (
	stepClone     = "clone"
	stepHardware  = "hardware"
	stepAddress   = "address"
	stepPrivate   = "private-network"
	stepLogin     = "login"
	stepResize    = "resize"
	stepDisks     = "disks"
	stepStart     = "start"
	stepAudit     = "audit"
	stepLeaseDate = "lease"
)

// cloneStep is one step after the clone. Its run returns the warnings of what
// failed. A restart can repeat a step that was applied but not saved, so running
// it twice must do no harm.
type cloneStep struct {
	name string
	run  func(ctx context.Context, job cloneJob, progress CloneProgress) []string
}

// cloneSteps run in this order after stepClone. Every failure is a partial
// success: the clone is kept and the user gets a warning. A failed tag, address,
// login or extra disk also skips the start, so an unmanageable, locked or
// incomplete VM never runs.
var cloneSteps = []cloneStep{
	{stepClone, func(context.Context, cloneJob, CloneProgress) []string { return nil }},
	{stepHardware, configStep(applyCloneHardware)},
	{stepAddress, configStep(applyCloneAddress)},
	{stepPrivate, configStep(applyPrivateNetwork)},
	{stepLogin, configStep(applyCloneLogin)},
	{stepResize, configStep(applyCloneDiskResize)},
	{stepDisks, configStep(applyCloneExtraDisks)},
	{stepStart, configStep(startClone)},
	{stepAudit, auditClone},
	{stepLeaseDate, leaseClone},
}

// configStep skips run when the VM cannot be written to, or when its pvmss tag
// failed: nobody can manage it, so the other settings are left alone.
func configStep(run func(context.Context, cloneJob, CloneProgress) []string) func(context.Context, cloneJob, CloneProgress) []string {
	return func(ctx context.Context, job cloneJob, progress CloneProgress) []string {
		if job.deps.Writer == nil || slices.Contains(progress.Warnings, warnTagFailed) {
			return nil
		}

		return run(ctx, job, progress)
	}
}

// failed logs the cause of a warning.
func (job cloneJob) failed(ctx context.Context, step, warning string, err error) []string {
	job.deps.Log.ErrorContext(ctx, "post-clone step failed", "component", "vm", "step", step, "cluster", job.result.Cluster, "vmid", job.result.VMID, "error", err)

	return []string{warning}
}

// applyCloneHardware applies the requested hardware, and always stamps the
// mandatory pvmss tag on a template clone. Without that tag, Resolve() answers
// ErrNotFound and nobody can manage the VM.
func applyCloneHardware(ctx context.Context, job cloneJob, _ CloneProgress) []string {
	if len(job.plan.Tags) == 0 {
		return nil
	}

	var warnings []string

	node, vmid := job.result.Node, job.result.VMID

	if hardware := job.plan.Hardware; hardware != nil {
		err := job.deps.Writer.UpdateHardware(ctx, node, vmid, hardware.Sockets, hardware.Cores, hardware.MemoryMB, job.plan.Tags)
		if err == nil {
			return nil
		}

		warnings = job.failed(ctx, stepHardware, warnHardwareFailed, err)
	}

	if err := job.deps.Writer.SetTags(ctx, node, vmid, job.plan.Tags); err != nil {
		return append(warnings, job.failed(ctx, "tags", warnTagFailed, err)...)
	}

	return warnings
}

// applyCloneAddress gives the VM its reserved address before the first start.
// With the address of its source, it could disturb another machine.
func applyCloneAddress(ctx context.Context, job cloneJob, _ CloneProgress) []string {
	lease := job.plan.Address.lease(job.result.Cluster)
	if lease == nil {
		return nil
	}

	if err := lease.apply(ctx, job.deps, job.result.Node, job.result.VMID); err != nil {
		return job.failed(ctx, stepAddress, warnAddressFailed, err)
	}

	return nil
}

// errPasswordLost reports a login whose password a restart erased.
var errPasswordLost = errors.New("the password was not kept across the restart")

// applyCloneLogin sets the requested account before the first start: nobody
// could sign in to the VM without it.
func applyCloneLogin(ctx context.Context, job cloneJob, _ CloneProgress) []string {
	login := job.plan.Login
	if login == nil {
		return nil
	}

	err := errPasswordLost
	if !login.NeedsPassword || job.password != "" {
		err = job.deps.Writer.SetCloudInitLogin(ctx, job.result.Node, job.result.VMID,
			cluster.CloudInitLogin{User: login.User, Password: job.password, SSHKeys: login.SSHKeys})
	}

	if err != nil {
		return job.failed(ctx, stepLogin, warnLoginFailed, err)
	}

	return nil
}

// applyCloneDiskResize enlarges the boot disk. The size is absolute, and Proxmox
// accepts the size a disk already has.
func applyCloneDiskResize(ctx context.Context, job cloneJob, _ CloneProgress) []string {
	if job.plan.ResizeDisk == "" {
		return nil
	}

	if err := job.deps.Writer.ResizeDisk(ctx, job.result.Node, job.result.VMID, job.plan.ResizeDisk, job.plan.ResizeGB); err != nil {
		return job.failed(ctx, stepResize, warnResizeFailed, err)
	}

	return nil
}

// applyCloneExtraDisks adds the extra disks in order, and stops at the first
// failure.
func applyCloneExtraDisks(ctx context.Context, job cloneJob, progress CloneProgress) []string {
	extras := job.plan.ExtraDisks
	if len(extras) == 0 {
		return nil
	}

	positions, err := job.disksToAdd(ctx, progress)
	if err != nil {
		return job.failed(ctx, stepDisks, job.plan.extraDiskWarning(0), err)
	}

	for _, position := range positions {
		extra := extras[position]
		if _, err := job.deps.Writer.AddDisk(ctx, job.result.Node, job.result.VMID, extra.Bus, extra.Storage, extra.SizeGB); err != nil {
			return job.failed(ctx, stepDisks, job.plan.extraDiskWarning(position), err)
		}
	}

	return nil
}

// errDisksUnknown means that a repeated step could add the same disk twice.
var errDisksUnknown = errors.New("the disks present before the restart are unknown")

// disksToAdd returns the positions of the extra disks to add. After a restart,
// some may be there already.
func (job cloneJob) disksToAdd(ctx context.Context, progress CloneProgress) ([]int, error) {
	before := progress.DiskKeys
	if !job.resumed {
		return missingDisks(nil, before, job.plan.ExtraDisks), nil
	}

	if before == nil {
		return nil, errDisksUnknown
	}

	cfg, err := job.config(ctx)
	if err != nil {
		return nil, err
	}

	return missingDisks(cfg, before, job.plan.ExtraDisks), nil
}

func startClone(ctx context.Context, job cloneJob, progress CloneProgress) []string {
	if !job.plan.Start || progress.staysStopped() {
		return nil
	}

	if job.resumed && job.running(ctx) {
		return nil
	}

	if err := job.deps.Writer.Action(ctx, job.result.Node, job.result.VMID, "start"); err != nil {
		return job.failed(ctx, stepStart, warnStartFailed, err)
	}

	return nil
}

// running reports whether the VM is known to run. When in doubt, a second start
// does no harm: Proxmox refuses it.
func (job cloneJob) running(ctx context.Context) bool {
	reader, ok := job.deps.Writer.(cluster.VMStatusReader)
	if !ok {
		return false
	}

	live, err := reader.VMStatus(ctx, job.result.Node, job.result.VMID)

	return err == nil && live.Status == cluster.VMRunning
}

// auditClone records the creation. A crash right after it gives a second entry,
// which is better than none.
func auditClone(ctx context.Context, job cloneJob, _ CloneProgress) []string {
	job.audit(ctx)

	return nil
}

// leaseClone gives the VM its own lease, tied to its machine UUID so that the
// expiry sweep recognizes it.
func leaseClone(ctx context.Context, job cloneJob, progress CloneProgress) []string {
	ctx = context.WithoutCancel(ctx)
	deps, clusterName, vmid := job.deps, job.result.Cluster, job.result.VMID

	LeaseAfterDispatch(ctx, deps.Store, deps.Log, clusterName, vmid, job.plan.LeaseDays, job.plan.Pool)

	if progress.Identity == "" || job.plan.LeaseDays <= 0 {
		return nil
	}

	if err := deps.Store.SetLeaseIdentity(ctx, clusterName, vmid, progress.Identity); err != nil {
		deps.Log.ErrorContext(ctx, "vm lease identity not bound", "component", "vm", "cluster", clusterName, "vmid", vmid, "error", err)
	}

	return nil
}
