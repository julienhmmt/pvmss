package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"slices"
)

// ErrCreationPaused means that PVMSS stopped before the creation ended. The
// creation stays recorded as running, and the next start resumes it.
var ErrCreationPaused = errors.New("vm creation paused by the server shutdown")

// cloneOrder is a validated clone, ready for Proxmox.
type cloneOrder struct {
	cluster string
	actor   auth.Identity
	// action is the audit action of the creation.
	action   string
	spec     cluster.CloneSpec
	plan     ClonePlan
	password string
}

// cloneJob follows one clone that Proxmox has accepted, until the VM is ready.
type cloneJob struct {
	deps   CreateDeps
	actor  string
	action string
	result CreateResult
	plan   ClonePlan
	// password is the requested cloud-init password, lost by a restart.
	password string
	// recorded means that the creation is saved and can be resumed.
	recorded bool
	// resumed means that an earlier process may have run any step already.
	resumed bool
}

// runClone spends a VMID on the order, waits for the clone, because the
// configuration requires a completed one, then runs the remaining steps. A
// failed clone is purged to release its quota. A clone still running when the
// wait ends is kept and reported as ErrCloneUnsettled.
func runClone(ctx context.Context, deps CreateDeps, order cloneOrder) (CreateResult, error) {
	vmid, upid, err := acceptClone(ctx, deps, order.spec)
	if err != nil {
		order.plan.Address.lease(order.cluster).release(ctx, deps, 0)

		return CreateResult{}, err
	}

	job := cloneJob{
		deps: deps, actor: order.actor.Username, action: order.action, plan: order.plan, password: order.password,
		result: CreateResult{Cluster: order.cluster, VMID: vmid, Name: order.spec.Name, Node: order.spec.SourceNode, UPID: upid},
	}
	job.recorded = deps.Accepted != nil && deps.Accepted(job.result, job.plan)

	if err := job.awaitClone(ctx); err != nil {
		return CreateResult{}, err
	}

	progress := job.settled(ctx)
	if job.paused(ctx) {
		// The shutdown may have cut the read: the next start does it again.
		return CreateResult{}, ErrCreationPaused
	}

	job.save(progress)

	return job.finish(ctx, progress)
}

// acceptClone returns the VMID and the task of a clone that Proxmox accepted.
func acceptClone(ctx context.Context, deps CreateDeps, spec cluster.CloneSpec) (int, string, error) {
	vmid, err := allocateVMID(ctx, deps)
	if err != nil {
		return 0, "", allocateVMIDError(err)
	}

	spec.NewVMID = vmid

	return dispatchCloneWithRetry(ctx, deps, spec)
}

// paused reports whether the server is stopping and the next start can take over.
func (job cloneJob) paused(ctx context.Context) bool {
	return job.recorded && errors.Is(context.Cause(ctx), ErrShuttingDown)
}

func (job cloneJob) save(progress CloneProgress) {
	if job.recorded && job.deps.Checkpoint != nil {
		job.deps.Checkpoint(progress)
	}
}

// awaitClone waits for the Proxmox task, and cleans up after a failed clone.
func (job cloneJob) awaitClone(ctx context.Context) error {
	waitErr := job.awaitTask(ctx)
	if waitErr == nil {
		return nil
	}

	if job.paused(ctx) {
		return ErrCreationPaused
	}

	result := job.result
	cleanupFailedClone(ctx, job.deps, auth.Identity{Username: job.actor}, result.Cluster, result.VMID, result.Node, result.Name, waitErr)
	job.releaseAddress(ctx)

	running := cloneStillRunning(waitErr)
	if running || job.action == auditVMCreate {
		job.audit(ctx)
	}

	if running {
		waitErr = fmt.Errorf("%w: %w", ErrCloneUnsettled, waitErr)
	}

	return fmt.Errorf("%w: clone task: %w", ErrClusterCreate, waitErr)
}

func (job cloneJob) awaitTask(ctx context.Context) error {
	if job.resumed {
		// Proxmox forgets old tasks. The VM itself then tells whether the clone
		// has ended (cloneJob.awaitConfig).
		if _, err := job.deps.Creator.TaskStatus(ctx, job.result.UPID); errors.Is(err, cluster.ErrNotFound) {
			return nil
		}
	}

	return awaitCloneTask(ctx, job.deps.Creator, job.result.UPID)
}

// releaseAddress frees the address of a clone that is gone. HoldClone ties it to
// the VMID before a resume; a new clone only does so in its address step.
func (job cloneJob) releaseAddress(ctx context.Context) {
	holder := 0
	if job.resumed {
		holder = job.result.VMID
	}

	job.plan.Address.lease(job.result.Cluster).release(ctx, job.deps, holder)
}

func (job cloneJob) audit(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)

	if job.plan.SourceVMID == 0 {
		job.deps.Audit.RecordAction(ctx, job.actor, job.result.Cluster, job.result.VMID, job.action)
		return
	}

	detail := fmt.Sprintf("cloned from vmid %d", job.plan.SourceVMID)
	job.deps.Store.RecordVMActionDetail(ctx, job.actor, job.result.Cluster, job.result.VMID, job.action, detail)
}

// errNoConfigReader reports a cluster client that cannot read VM configs, as in
// some unit tests.
var errNoConfigReader = errors.New("vm config reader unavailable")

func (job cloneJob) config(ctx context.Context) (map[string]string, error) {
	reader, ok := job.deps.Writer.(cluster.SnapshotConfigReader)
	if !ok {
		return nil, errNoConfigReader
	}

	return reader.SnapshotConfig(ctx, job.result.Node, job.result.VMID, "current")
}

// settled is the progress of a clone whose Proxmox task has ended. A config that
// could not be read leaves the identity and the disks unknown: a restart
// reads them again if no step has run since, and otherwise relies on the name and
// adds no disk.
func (job cloneJob) settled(ctx context.Context) CloneProgress {
	cfg, err := job.config(ctx)
	if err != nil {
		if !errors.Is(err, errNoConfigReader) {
			job.deps.Log.WarnContext(ctx, "vm config unreadable after clone", "component", "vm", "cluster", job.result.Cluster, "vmid", job.result.VMID, "error", err)
		}

		return CloneProgress{Step: stepClone}
	}

	return settledOn(cfg)
}

// settledOn is the progress of a clone that has just ended with cfg.
func settledOn(cfg map[string]string) CloneProgress {
	return CloneProgress{Step: stepClone, Identity: MachineIdentity(cfg), DiskKeys: diskSlots(cfg)}
}

// finish runs the steps that progress does not have yet, and saves each one. A
// step cut short by the shutdown is not saved, so the next start repeats it.
func (job cloneJob) finish(ctx context.Context, progress CloneProgress) (CreateResult, error) {
	next := slices.IndexFunc(cloneSteps, func(step cloneStep) bool { return step.name == progress.Step }) + 1

	for _, step := range cloneSteps[next:] {
		if job.paused(ctx) {
			return CreateResult{}, ErrCreationPaused
		}

		warnings := step.run(ctx, job, progress)
		if len(warnings) > 0 && job.paused(ctx) {
			return CreateResult{}, ErrCreationPaused
		}

		progress = progress.after(step.name, warnings)
		job.save(progress)
	}

	result := job.result
	result.Warnings = progress.Warnings

	return result, nil
}
