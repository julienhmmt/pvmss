package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"runtime/debug"
)

// errCreationPanic stands for a creation that panicked before Proxmox accepted it.
var errCreationPanic = errors.New("vm creation panicked")

// creationAnswer is what the request that started a creation reports.
type creationAnswer struct {
	result createResultDTO
	err    error
}

// creationRun is one creation working in the background. Its fields are only
// used by the goroutine that runs it.
type creationRun struct {
	handler *VMCreate
	actor   string
	kind    string
	target  createTarget
	answer  chan creationAnswer // holds the single answer
	started bool                // Proxmox accepted the clone, the request is answered
	id      int64               // 0 when the store could not record it
}

// launch runs create in the background and returns as soon as Proxmox has
// accepted the clone. Every refusal before that point is returned as is. The
// outcome of the later steps goes to the store, where the user finds it even
// after leaving the page.
func (h *VMCreate) launch(ctx context.Context, identity auth.Identity, target createTarget, kind string, create func(context.Context, vm.CreateDeps) (vm.CreateResult, error)) (createResultDTO, error) {
	shutdown, release, ok := h.holdShutdown()
	if !ok {
		return createResultDTO{}, vm.ErrShuttingDown
	}

	// The cluster client also serves the clone-time template reads (the
	// freshness backstop and the isolation VLAN gate); nil if it cannot.
	templates, _ := target.creator.(vm.TemplateReader)
	run := &creationRun{handler: h, actor: identity.Username, kind: kind, target: target, answer: make(chan creationAnswer, 1)}
	kept := context.WithoutCancel(ctx)

	deps := run.deps(kept, shutdown)
	deps.FreeSpace, deps.Templates = target.freeSpace, templates
	deps.Accepted = func(result vm.CreateResult, plan vm.ClonePlan) bool { return run.accept(kept, result, plan) }

	go func() {
		defer release()
		defer run.recoverPanic(kept)

		result, err := create(ctx, deps)
		run.finish(kept, result, err)
	}()

	answer := <-run.answer

	return answer.result, answer.err
}

// deps are the dependencies that a new creation and a resumed one share.
func (run *creationRun) deps(ctx, shutdown context.Context) vm.CreateDeps {
	h := run.handler

	return vm.CreateDeps{
		Store:   h.store,
		Creator: run.target.creator,
		Writer:  run.target.writer,
		Audit:   h.store,
		Log:     h.log,
		Policy:  h.policy,
		// The run's goroutine keeps the hold until the outcome is recorded.
		Hold:       func() (context.Context, func(), bool) { return shutdown, func() {}, true },
		Checkpoint: func(progress vm.CloneProgress) { run.checkpoint(ctx, progress) },
	}
}

// holdShutdown is the configured shutdown hold, or a free one in unit tests.
func (h *VMCreate) holdShutdown() (shutdown context.Context, release func(), ok bool) {
	if h.hold == nil {
		return context.Background(), func() {}, true
	}

	return h.hold()
}

func acceptedDTO(result vm.CreateResult, id int64) createResultDTO {
	return createResultDTO{Cluster: result.Cluster, VMID: result.VMID, Name: result.Name, Node: result.Node, UPID: result.UPID, CreationID: id}
}

// accept records the clone with its plan and answers the request. If the record
// fails the clone goes on, a restart cannot resume it, and the client follows the
// Proxmox task instead.
func (run *creationRun) accept(ctx context.Context, result vm.CreateResult, plan vm.ClonePlan) (saved bool) {
	var id int64

	encoded, err := json.Marshal(plan)
	if err == nil {
		id, err = run.handler.store.StartVMCreation(ctx, store.VMCreation{
			Actor: run.actor, Cluster: result.Cluster, VMID: result.VMID, Name: result.Name, UPID: result.UPID, Kind: run.kind, Plan: string(encoded),
		})
	}

	if err != nil {
		run.handler.log.ErrorContext(ctx, "vm creation not recorded", "component", "httpapi", "cluster", result.Cluster, "vmid", result.VMID, "error", err)
	}

	run.started, run.id = true, id
	run.answer <- creationAnswer{result: acceptedDTO(result, id)}

	return err == nil
}

// checkpoint saves how far the clone went. If that fails, a restart repeats the
// last step, which is safe.
func (run *creationRun) checkpoint(ctx context.Context, progress vm.CloneProgress) {
	encoded, err := json.Marshal(progress)
	if err == nil {
		err = run.handler.store.SaveVMCreationProgress(ctx, run.id, string(encoded))
	}

	if err != nil {
		run.handler.log.ErrorContext(ctx, "vm creation progress not saved", "component", "httpapi", "creationId", run.id, "step", progress.Step, "error", err)
	}
}

// finish records the outcome of a clone, or answers the request with the result
// of a creation that ended without one: a refusal, or an ISO creation.
func (run *creationRun) finish(ctx context.Context, result vm.CreateResult, err error) {
	if err == nil {
		settled := result
		if run.started {
			settled.UPID = "" // the clone task has already ended
		}

		defer run.handler.settleCreate(ctx, run.target, settled)
	}

	if !run.started {
		run.answer <- creationAnswer{result: acceptedDTO(result, 0), err: err}
		return
	}

	switch {
	case err == nil:
		run.record(ctx, store.CreationDone, result.Warnings, "")
	case errors.Is(err, vm.ErrCreationPaused):
		run.handler.log.InfoContext(ctx, "vm creation paused, the next start resumes it", "component", "httpapi", "creationId", run.id)
	case errors.Is(err, vm.ErrCloneUnsettled), errors.Is(err, vm.ErrCloneLost):
		run.record(ctx, store.CreationInterrupted, nil, "")
	default:
		run.record(ctx, store.CreationFailed, nil, err.Error())
	}
}

func (run *creationRun) record(ctx context.Context, status string, warnings []string, message string) {
	if run.id == 0 {
		return
	}

	if err := run.handler.store.FinishVMCreation(ctx, run.id, status, warnings, message); err != nil {
		run.handler.log.ErrorContext(ctx, "vm creation outcome not recorded", "component", "httpapi", "creationId", run.id, "status", status, "error", err)
	}
}

// recoverPanic keeps a panic in one creation from stopping the server, as
// net/http does for a request.
func (run *creationRun) recoverPanic(ctx context.Context) {
	cause := recover()
	if cause == nil {
		return
	}

	run.handler.log.ErrorContext(ctx, "vm creation panicked", "component", "httpapi", "panic", fmt.Sprint(cause), "stack", string(debug.Stack()))

	if run.started {
		run.record(ctx, store.CreationInterrupted, nil, "")
		return
	}

	select {
	case run.answer <- creationAnswer{err: errCreationPanic}:
	default:
	}
}

type vmCreationDTO struct {
	ID         int64    `json:"id"`
	Cluster    string   `json:"cluster"`
	VMID       int      `json:"vmid"`
	Name       string   `json:"name"`
	UPID       string   `json:"upid"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Warnings   []string `json:"warnings"`
	Error      string   `json:"error,omitempty"`
	CreatedAt  string   `json:"createdAt"`
	FinishedAt string   `json:"finishedAt,omitempty"`
}

// ServeCreations handles GET /api/v1/vm-creations: the caller's own clones on
// their sign-in cluster, running or finished in the last days.
func (h *VMCreate) ServeCreations(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	rows, err := h.store.ListVMCreations(r.Context(), identity.Username, identity.Cluster)
	if err != nil {
		writeInternalError(w, "list vm creations failed", err)
		return
	}

	items := make([]vmCreationDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, vmCreationDTO{
			ID: row.ID, Cluster: row.Cluster, VMID: row.VMID, Name: row.Name, UPID: row.UPID, Kind: row.Kind,
			Status: row.Status, Warnings: row.Warnings, Error: row.Error, CreatedAt: row.CreatedAt, FinishedAt: row.FinishedAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
