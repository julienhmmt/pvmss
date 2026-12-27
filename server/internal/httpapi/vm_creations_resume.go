package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"time"
)

// maxResumeAge bounds the clones a start may resume. An older one comes from a
// long outage or a restored backup, and its VM may have changed since.
const maxResumeAge = 24 * time.Hour

// ResumeCreations finishes, in the background, the clones that the last stop cut
// short. Their names, quota slots and addresses are held when it returns: call it
// once, before the server accepts requests.
func (h *VMCreate) ResumeCreations(ctx context.Context) {
	rows, err := h.store.RunningVMCreations(ctx)
	if err != nil {
		h.log.ErrorContext(ctx, "unfinished vm creations not read", "component", "httpapi", "error", err)
		return
	}

	for _, row := range rows {
		run := &creationRun{handler: h, actor: row.Actor, kind: row.Kind, started: true, id: row.ID}

		clone, err := h.unfinishedClone(row, time.Now())
		if err == nil {
			run.target, err = h.resumeTarget(row.Cluster)
		}

		if err != nil {
			h.log.WarnContext(ctx, "vm creation interrupted by the last stop, check its settings", "component", "httpapi", "cluster", row.Cluster, "vmid", row.VMID, "name", row.Name, "actor", row.Actor, "error", err)
			run.record(ctx, store.CreationInterrupted, nil, "")
			h.store.RecordAction(ctx, row.Actor, row.Cluster, row.VMID, row.Kind)

			continue
		}

		run.resume(ctx, clone)
	}
}

// unfinishedClone reads back what a restart needs to finish row.
func (h *VMCreate) unfinishedClone(row store.VMCreation, now time.Time) (vm.UnfinishedClone, error) {
	clone := vm.UnfinishedClone{Actor: row.Actor, Action: row.Kind, Cluster: row.Cluster, VMID: row.VMID, Name: row.Name, UPID: row.UPID}

	created, err := time.Parse(time.RFC3339, row.CreatedAt)
	if err != nil {
		return clone, fmt.Errorf("read creation date: %w", err)
	}

	if now.Sub(created) > maxResumeAge {
		return clone, errors.New("the creation is too old")
	}

	if err := json.Unmarshal([]byte(row.Plan), &clone.Plan); err != nil {
		return clone, fmt.Errorf("read plan: %w", err)
	}

	if row.Progress == "" {
		return clone, nil
	}

	if err := json.Unmarshal([]byte(row.Progress), &clone.Progress); err != nil {
		return clone, fmt.Errorf("read progress: %w", err)
	}

	return clone, nil
}

func (h *VMCreate) resumeTarget(clusterName string) (createTarget, error) {
	client, err := h.clientFor(clusterName)
	if err != nil {
		return createTarget{}, err
	}

	return newCreateTarget(clusterName, client)
}

func (run *creationRun) resume(ctx context.Context, clone vm.UnfinishedClone) {
	shutdown, release, ok := run.handler.holdShutdown()
	if !ok {
		return // stopping again: the next start takes over
	}

	deps := run.deps(ctx, shutdown)
	free := vm.HoldClone(ctx, deps, clone)

	run.handler.log.InfoContext(ctx, "vm creation resumed", "component", "httpapi", "creationId", run.id, "cluster", clone.Cluster, "vmid", clone.VMID, "step", clone.Progress.Step)

	go func() {
		defer release()
		defer run.recoverPanic(ctx)

		result, err := vm.ResumeClone(ctx, deps, clone, free)
		run.finish(ctx, result, err)
	}()
}
