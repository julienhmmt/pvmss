package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/vm"
	"sync"
	"time"
)

// taskRefreshWriteDeadline extends the response write deadline past the
// inventory refresh timeout so a slow-but-successful refresh still lets the
// ok response reach the client. This is the defense-in-depth layer; the
// primary fix is the async refresh below, which writes the response before
// the refresh even starts. Covers the worker's defaultRefreshTimeout (25s)
// plus a margin.
const taskRefreshWriteDeadline = 30 * time.Second

// Tasks serves GET /api/v1/tasks/{upid} - a live read of an asynchronous
// cluster task. No PVMSS-side task table exists; the state is asked
// of the cluster client on every poll.
//
// UPIDs (Proxmox task IDs) do not embed cluster identity, so a multi-cluster
// deployment cannot tell from a UPID alone which cluster ran it. The caller
// therefore carries the cluster via the ?cluster= query param (the same param
// the rest of the cross-cluster-aware routes use); when clients is non-nil the
// handler resolves that cluster's own Creator per request. Without this, a VM
// created on a non-default cluster would return a UPID that the handler then
// polled against the default cluster's client - silently reporting "not found"
// or foreign state for any non-default-cluster creation.
type Tasks struct {
	auth       *Auth
	clients    cluster.ClientProvider
	refreshers ClusterRefresherResolver
	log        *slog.Logger

	mu        sync.Mutex
	refreshed map[string]struct{} // UPIDs whose ok already triggered a refresh
}

// maxRefreshedUPIDs bounds the refreshed set; past it the set restarts empty.
const maxRefreshedUPIDs = 4096

// firstOk reports whether this is the first ok observation of upid, so only
// that poll pays for an inventory refresh.
func (h *Tasks) firstOk(upid string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, seen := h.refreshed[upid]; seen {
		return false
	}

	if h.refreshed == nil || len(h.refreshed) >= maxRefreshedUPIDs {
		h.refreshed = make(map[string]struct{})
	}

	h.refreshed[upid] = struct{}{}

	return true
}

// NewTasksWithRegistry creates the handler. The task reader and the index to
// refresh both come from the request's ?cluster= query param.
func NewTasksWithRegistry(authHandler *Auth, clients cluster.ClientProvider, refreshers ClusterRefresherResolver, log *slog.Logger) *Tasks {
	return &Tasks{auth: authHandler, clients: clients, refreshers: refreshers, log: log}
}

type taskStatusDTO struct {
	UPID        string   `json:"upid"`
	State       string   `json:"state"`
	Log         []string `json:"log"`
	ExitMessage string   `json:"exitMessage,omitempty"`
	Warnings    string   `json:"warnings,omitempty"`
}

// ServeHTTP polls one task. When the task is observed in its ok state, the
// inventory index is invalidated so the next VM-list load shows the created
// VM without a manual refresh - not at POST /vms time, when the VM
// does not exist yet.
//
// The endpoint authenticates the caller but does not verify task ownership:
// any authenticated user can poll any UPID. This is accepted because
// UPIDs are opaque, reveal only creation progress (not VM data), and the
// tray is tab-local. Later work may tie UPIDs to the actor's pool if needed.
func (h *Tasks) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Defense in depth: extend this response's write deadline past the
	// inventory refresh timeout. The primary fix (async refresh below)
	// means the response is written before the refresh starts, but if the
	// async path is ever reverted to synchronous, this deadline extension
	// prevents the server's global WriteTimeout (10s) from killing a
	// refresh that takes up to the worker's refresh timeout (25s default).
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(taskRefreshWriteDeadline))
	}

	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}

	upid := r.PathValue("upid")
	if upid == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "missing task upid")
		return
	}

	clusterName, ok := requireCluster(w, queryCluster(r), h.clients)
	if !ok {
		return
	}

	// A non-admin is confined to its sign-in cluster. Answer like an unknown
	// cluster so the response does not reveal that the other one exists.
	clusterName, allowed := vm.TargetCluster(identity, clusterName)
	if !allowed {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}

	creator, err := resolveCapability[cluster.Creator](h.clients, clusterName, "Creator")
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)

		return
	}

	status, err := creator.TaskStatus(r.Context(), upid)
	if errors.Is(err, cluster.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "unknown task")
		return
	}

	if err != nil {
		SetErrorMsg(w, "task status read failed", err)
		// Surface Proxmox's own rejection message when there is one (ADR
		// 0002); transport errors stay generic.
		if !writeClusterRejection(w, err) {
			writeAPIError(w, http.StatusBadGateway, "cluster_error", "cluster rejected the request")
		}

		return
	}

	if status.State == cluster.TaskOK && h.firstOk(upid) {
		// Invalidate the projection synchronously so the projection is
		// fresh when the ok response reaches the client - the frontend's
		// onTaskOk listener reloads the VM list immediately on receiving
		// this response, so an async refresh here would leave the list
		// reading a stale projection (the VM appears in the sidebar, which
		// loads lazily, but not in the list, which reloads eagerly). The
		// write deadline extension above ensures the response still reaches
		// the client even when the refresh takes up to the worker's timeout
		// (25s default). The worker's singleflight deduplicates concurrent
		// refreshes, and the frontend stops polling after ok (the task is
		// removed from the tray), so only this one poll blocks for the refresh.
		if _, err := refresherOrMissing(h.refreshers, clusterName).Refresh(r.Context()); err != nil {
			// The task genuinely succeeded; a failed invalidation only
			// delays list visibility until the next automatic cycle - do
			// not fail the poll for it.
			logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "post-task inventory invalidation failed", "component", "httpapi", "error", err)
		}
	}

	writeJSON(w, http.StatusOK, taskStatusDTO{
		UPID:        status.UPID,
		State:       string(status.State),
		Log:         status.Log,
		ExitMessage: status.ExitMessage,
		Warnings:    status.Warnings,
	})
}
