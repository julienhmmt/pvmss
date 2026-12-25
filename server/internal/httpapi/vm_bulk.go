//nolint:wsl_v5 // bulk handler keeps validation and dispatch adjacent
package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strings"
	"time"
)

// bulkActionBudget bounds the whole BulkAction loop: up to MaxBulkTargets
// sequential actions, each of which may wait on a VM lock for up to
// vm.MaxLockRetryWait, must stay under the response write deadline or the
// client loses the per-target results while the actions keep running.
const bulkActionBudget = 4 * time.Minute

// bulkWriteDeadlineMargin covers JSON encoding and the response write after
// the action budget is spent.
const bulkWriteDeadlineMargin = 15 * time.Second

// VMBulk serves POST /api/v1/vms/bulk-action. It authenticates the
// actor through the same Auth.Principal path every other VM endpoint uses,
// validates the whole request (action enum, target count 1..100) before
// touching any target, then delegates to vm.BulkAction - a pure loop over
// the existing Action(). No ownership logic, no Resolve() call, no
// cluster.Client call lives here; all of that stays inside Action(), called
// once per target.
type VMBulk struct {
	resolver          vm.ClusterIndexResolver
	writerResolver    vm.ClusterWriterResolver
	refresherResolver vm.ClusterRefresherResolver
	auth              *Auth
	store             *store.Store
	log               *slog.Logger
	clients           cluster.ClientProvider
}

// registryResolver adapts the inventory Registry to ClusterIndexResolver -
// each target's cluster name resolves to that cluster's own projection.
// depsSourceRegistry extracts the concrete inventory registry the deps
// structs carry; nil when Source is absent so registryResolver answers
// cluster_not_found instead of panicking.
func depsSourceRegistry(source inventory.LookupSource) *inventory.Registry {
	registry, _ := source.(*inventory.Registry)
	return registry
}

type registryResolver struct {
	registry *inventory.Registry
}

func (r registryResolver) IndexFor(clusterName string) (*inventory.Index, error) {
	if r.registry == nil {
		return nil, inventory.ErrClusterNotFound
	}

	return r.registry.Index(clusterName)
}

// clientWriterResolver adapts a cluster.ClientProvider to
// vm.ClusterWriterResolver - each bulk target's cluster name resolves to
// that cluster's own cluster.Writer, closing the gap where BulkDeps.Writer
// alone could not vary per target.
type clientWriterResolver struct {
	clients cluster.ClientProvider
}

func (r clientWriterResolver) WriterFor(clusterName string) (cluster.Writer, error) {
	return resolveCapability[cluster.Writer](r.clients, clusterName, "Writer")
}

// VMBulkRegistryDeps groups the collaborators NewVMBulkWithRegistry needs for
// multi-cluster wiring. Bundling them keeps the parameter count under go:S107.
type VMBulkRegistryDeps struct {
	Registry   *inventory.Registry
	Auth       *Auth
	Store      *store.Store
	Log        *slog.Logger
	Clients    cluster.ClientProvider
	Refreshers ClusterRefresherResolver
}

// NewVMBulkWithRegistry creates the handler wired to a multi-cluster
// inventory Registry. Each target's cluster name resolves to that cluster's
// own projection via Registry.Index.
func NewVMBulkWithRegistry(deps VMBulkRegistryDeps) *VMBulk {
	return &VMBulk{
		resolver:          registryResolver{registry: deps.Registry},
		writerResolver:    clientWriterResolver{clients: deps.Clients},
		clients:           deps.Clients,
		refresherResolver: deps.Refreshers,
		auth:              deps.Auth,
		store:             deps.Store,
		log:               deps.Log,
	}
}

type bulkActionRequestDTO struct {
	Action  string          `json:"action"`
	Targets []vm.BulkTarget `json:"targets"`
}

type bulkActionResponseDTO struct {
	Results []vm.BulkTargetResult `json:"results"`
}

// ServeHTTP handles POST /api/v1/vms/bulk-action.
func (h *VMBulk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}

	var req bulkActionRequestDTO
	if err := decodeJSONLimit(w, r, &req, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}

	req.Action = strings.TrimSpace(req.Action)
	if !vm.IsValidAction(req.Action) {
		writeAPIError(w, http.StatusBadRequest, "invalid_action", fmt.Sprintf("unknown action %q", req.Action))
		return
	}

	targetCount := len(req.Targets)
	if targetCount == 0 {
		writeAPIError(w, http.StatusBadRequest, "empty_targets", "targets must contain at least one VM")
		return
	}
	if targetCount > vm.MaxBulkTargets {
		writeAPIError(w, http.StatusBadRequest, "too_many_targets", fmt.Sprintf("targets exceeds the maximum of %d", vm.MaxBulkTargets))
		return
	}

	// Extend the write deadline just past the shared action budget, then
	// bound the loop itself - targets the budget never reaches report
	// ctx.DeadlineExceeded as their per-target error.
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(bulkActionBudget + bulkWriteDeadlineMargin))
	}
	actionCtx, cancel := context.WithTimeout(r.Context(), bulkActionBudget)
	defer cancel()

	results := vm.BulkAction(actionCtx, vm.BulkDeps{
		Resolver:          h.resolver,
		WriterResolver:    h.writerResolver,
		RefresherResolver: h.refresherResolver,
		Actor:             identity,
		Audit:             h.store,
		TaskWait:          ActionTaskWait,
		ISOGuardFor: func(ctx context.Context, clusterName string) (*vm.ISOGuard, error) {
			return isoGuardFor(ctx, h.store, h.clients, clusterName)
		},
	}, req.Targets, req.Action)
	writeJSON(w, http.StatusOK, bulkActionResponseDTO{Results: results})
}

// Keep registryResolver compatible with bulk VM lookup.
var (
	_ vm.ClusterIndexResolver = registryResolver{}
)
