package httpapi

import (
	"context"
	"net/http"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/vm"
	"strings"
	"time"
)

type cloneRequest struct {
	Name string `json:"name"`
}

// SetInventorySource wires the index the clone route resolves its source VM
// through. Without it the route cannot find any VM.
func (h *VMCreate) SetInventorySource(source inventory.LookupSource) {
	h.resolver = registryResolver{registry: depsSourceRegistry(source)}
}

// ServeClone handles POST /api/v1/vms/{cluster}/{vmid}/clone: a full copy of
// an owned VM under a new name. 202 means Proxmox accepted the clone; its
// outcome is in GET /api/v1/vm-creations.
func (h *VMCreate) ServeClone(w http.ResponseWriter, r *http.Request) {
	// Same write deadline as ServeHTTP.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(longWriteDeadline))

	identity, clusterName, vmid, ok := parseVMRequestTarget(w, h.auth, r)
	if !ok {
		return
	}

	var req cloneRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequestBody)
		return
	}

	target, ok := h.resolveCreateTarget(r.Context(), w, clusterName)
	if !ok {
		return
	}

	// An unwired route (no SetInventorySource) cannot resolve any source.
	if h.resolver == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "inventory_not_ready", msgInventoryNotReady)
		return
	}

	index, ok := loadClusterIndex(w, h.resolver, target.clusterName)
	if !ok {
		return
	}

	ctx := policy.ContextWithAuditIP(r.Context(), h.auth.clientIP(r))

	name := strings.TrimSpace(req.Name)

	result, err := h.launch(ctx, identity, target, "vm_clone", func(ctx context.Context, deps vm.CreateDeps) (vm.CreateResult, error) {
		return vm.CloneOwn(ctx, identity, index, target.clusterName, vmid, name, deps)
	})
	if err != nil {
		h.writeCloneFailure(w, err)
		return
	}

	writeJSON(w, http.StatusAccepted, result)
}

// writeCloneFailure maps the source-resolution errors (which create never
// meets) and defers everything else to the create error table.
func (h *VMCreate) writeCloneFailure(w http.ResponseWriter, err error) {
	if !vmAccessErrors.write(w, err) {
		h.writeCreateFailure(w, err)
	}
}
