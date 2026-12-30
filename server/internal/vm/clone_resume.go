package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/cluster"
	"strings"
	"time"
)

// ErrCloneLost means that the VMID no longer holds the clone.
var ErrCloneLost = errors.New("the vm is not the clone any more")

// UnfinishedClone is a clone that the last stop of PVMSS cut short.
type UnfinishedClone struct {
	Actor string
	// Action is the audit action of the creation.
	Action   string
	Cluster  string
	VMID     int
	Name     string
	UPID     string
	Plan     ClonePlan
	Progress CloneProgress
}

// HoldClone keeps the name, quota slot and address of an unfinished clone, so
// that no new VM takes them. Call it before the server accepts requests. The
// returned release frees the name and the slot.
func HoldClone(ctx context.Context, deps CreateDeps, clone UnfinishedClone) (release func()) {
	if address := clone.Plan.Address.lease(clone.Cluster); address != nil && address.address != "" {
		if err := deps.Store.HoldIPAddress(ctx, address.network, address.address, clone.VMID); err != nil {
			deps.Log.ErrorContext(ctx, "ip address of an unfinished clone not held", "component", "vm", "cluster", clone.Cluster, "vmid", clone.VMID, "error", err)
		}
	}

	slot := deps.Policy.HoldCreate(clone.Cluster, clone.Plan.Pool, clone.Name)
	size := deps.Policy.HoldResources(clone.Cluster, clone.Plan.Pool, clone.Name, clone.VMID, clone.Plan.VCPUs, clone.Plan.MemoryMB)

	return func() { slot(); size() }
}

// ResumeClone finishes a clone after a restart: it waits for the Proxmox task,
// checks that the VMID still holds the clone, then runs the missing steps.
// release comes from HoldClone.
func ResumeClone(ctx context.Context, deps CreateDeps, clone UnfinishedClone, release func()) (CreateResult, error) {
	ctx, done, err := detachCreate(ctx, deps.Hold)
	if err != nil {
		return CreateResult{}, ErrCreationPaused
	}
	defer done()

	job := cloneJob{
		deps: deps, actor: clone.Actor, action: clone.Action, plan: clone.Plan, recorded: true, resumed: true,
		result: CreateResult{Cluster: clone.Cluster, VMID: clone.VMID, Name: clone.Name, Node: clone.Plan.Node, UPID: clone.UPID},
	}

	result, err := job.resume(ctx, clone.Progress)
	if err != nil {
		releaseSettled(release, err)
	}

	return result, err
}

func (job cloneJob) resume(ctx context.Context, progress CloneProgress) (CreateResult, error) {
	cloned := progress.Step != ""
	if !cloned {
		if err := job.awaitClone(ctx); err != nil {
			return CreateResult{}, err
		}
	}

	cfg, err := job.awaitConfig(ctx)
	if err == nil && !job.sameMachine(cfg, progress) {
		// The clone is gone for good, and its address with it.
		job.releaseAddress(ctx)

		err = ErrCloneLost
	}

	if err != nil {
		return CreateResult{}, job.giveUp(ctx, progress, err)
	}

	// No step has changed the VM since the clone, so its disks are still those of
	// its source.
	if !cloned || (progress.Step == stepClone && progress.DiskKeys == nil) {
		progress = settledOn(cfg)
		job.save(progress)
	}

	return job.finish(ctx, progress)
}

// awaitConfig reads the config of the VM once Proxmox has unlocked it. A cluster
// that restarts together with PVMSS may need a while to answer.
func (job cloneJob) awaitConfig(ctx context.Context) (map[string]string, error) {
	deadline := time.Now().Add(MaxCreateTaskWait)

	for {
		cfg, err := job.config(ctx)

		switch {
		case err == nil && cfg["lock"] == "":
			return cfg, nil
		case err == nil:
			err = fmt.Errorf("vm locked (%s)", cfg["lock"])
		case errors.Is(err, errNoConfigReader):
			return nil, err
		case errors.Is(err, cluster.ErrNotFound) || strings.Contains(err.Error(), "does not exist"):
			return nil, fmt.Errorf("%w: %w", ErrCloneLost, err)
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: %w", ErrCloneUnsettled, err)
		}

		if pollErr := sleepPoll(ctx); pollErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrCloneUnsettled, pollErr)
		}
	}
}

// sameMachine reports whether cfg is the config of the clone. Its UUID is only
// known once the clone has ended; before that, its name has to do, as in
// ownsFailedClone.
func (job cloneJob) sameMachine(cfg map[string]string, progress CloneProgress) bool {
	if progress.Identity != "" {
		return MachineIdentity(cfg) == progress.Identity
	}

	return cfg["name"] == job.result.Name
}

// giveUp ends a clone whose VM cannot be checked. Nothing is written to the VM.
func (job cloneJob) giveUp(ctx context.Context, progress CloneProgress, cause error) error {
	if job.paused(ctx) {
		return ErrCreationPaused
	}

	job.deps.Log.ErrorContext(ctx, "unfinished clone not resumed, check the vm", "component", "vm", "cluster", job.result.Cluster, "vmid", job.result.VMID, "name", job.result.Name, "node", job.result.Node, "error", cause)

	if progress.Step != stepAudit && progress.Step != stepLeaseDate {
		job.audit(ctx)
	}

	return cause
}
