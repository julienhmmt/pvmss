package httpapi

import (
	"context"
	"net/http"
	"pvmss/server/internal/auth"
	"strings"
)

type (
	principalKey    struct{}
	principalResult struct {
		identity auth.Identity
		err      error
	}
)

// Resolve once so the route guard and handler see the same session.
func (h *Auth) guardRoles(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h == nil || !strings.HasPrefix(r.URL.Path, "/api/") {
			mux.ServeHTTP(w, r)
			return
		}

		id, err := h.Principal(r)
		if err == nil && id.Provider == auth.ProviderLocal && !id.IsOwner && id.Role != auth.RoleAdmin {
			_, pattern := mux.Handler(r)
			r.Pattern = pattern

			if !allowsRole(id.Role, pattern) {
				writeAPIError(w, http.StatusForbidden, "forbidden", "role does not permit this action")
				return
			}
		}

		// Checked before any 401, so a signed-out user sees the maintenance.
		if err != nil || !id.IsAdmin {
			_, pattern := mux.Handler(r)
			if !openDuringMaintenance(pattern, err == nil) && h.refuseMaintenance(w, r) {
				r.Pattern = pattern
				return
			}
		}

		ctx := context.WithValue(r.Context(), principalKey{}, principalResult{id, err})
		guarded := r.WithContext(ctx)

		mux.ServeHTTP(w, guarded)
		r.Pattern = guarded.Pattern
	})
}

// Match registered patterns, including the method. Console and database
// export are GETs, while batch status is a read performed via POST.
func allowsRole(role auth.AdminRole, pattern string) bool {
	switch pattern {
	case "GET /api/v1/setup", "GET /api/v1/auth/me", "POST /api/v1/auth/logout", "POST /api/v1/auth/password",
		"GET /api/v1/auth/clusters", "GET /api/v1/announcements", "GET /api/v1/public/version", "POST /api/v1/client-errors", "POST /api/v1/traces", "GET /api/v1/docs", "GET /api/v1/docs/{id}",
		"GET /api/v1/cluster/nodes", "GET /api/v1/vms", "POST /api/v1/vms/status",
		"GET /api/v1/vms/{cluster}/{vmid}", "GET /api/v1/vms/{cluster}/{vmid}/status",
		"GET /api/v1/vms/{cluster}/{vmid}/hardware-options", "GET /api/v1/vms/{cluster}/{vmid}/audit",
		"GET /api/v1/vms/{cluster}/{vmid}/snapshots", "GET /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/config",
		"GET /api/v1/vms/{cluster}/{vmid}/sizing",
		"GET /api/v1/vms/{cluster}/{vmid}/metrics/history", "GET /api/v1/vms/{cluster}/{vmid}/metrics/stream",
		"GET /api/v1/admin/quota-requests", "GET /api/v1/admin/templates":
		return role == auth.RoleAuditor || role == auth.RoleOperator
	case "GET /api/v1/admin/appinfo", "GET /api/v1/admin/audit", "GET /api/v1/admin/audit/export", "GET /api/v1/admin/audit/config",
		"GET /api/v1/admin/audit/prune-preview", "GET /api/v1/admin/dashboard", "GET /api/v1/admin/docs",
		"GET /api/v1/admin/nodes", "GET /api/v1/admin/nodes/{cluster}/{name}", "GET /api/v1/admin/nodes/{cluster}/{name}/health",
		"GET /api/v1/admin/nodes/{cluster}/{name}/network", "GET /api/v1/admin/nodes/{cluster}/{name}/pci",
		"GET /api/v1/admin/storages", "GET /api/v1/admin/bridges", "GET /api/v1/admin/private-networks", "GET /api/v1/admin/ip-ranges", "GET /api/v1/admin/isos",
		"GET /api/v1/admin/template-builds", "GET /api/v1/admin/cloud-images", "GET /api/v1/admin/profiles", "GET /api/v1/admin/tags",
		"GET /api/v1/admin/policy", "GET /api/v1/admin/policy/nodes", "GET /api/v1/admin/quota-overrides",
		"GET /api/v1/admin/pools", "GET /api/v1/admin/pools/{name}", "GET /api/v1/admin/recovery",
		"GET /api/v1/admin/clusters", "GET /api/v1/admin/clusters/{name}", "GET /api/v1/admin/clusters/{name}/tests",
		"GET /api/v1/admin/ops/log-level", "GET /api/v1/admin/announcements":
		return role == auth.RoleAuditor
	case "POST /api/v1/admin/quota-requests/{id}/approve", "POST /api/v1/admin/quota-requests/{id}/deny",
		"PUT /api/v1/admin/templates/{cluster}/{vmid}",
		"GET /api/v1/admin/vms/{cluster}/{vmid}/migrate", "POST /api/v1/admin/vms/{cluster}/{vmid}/migrate",
		"POST /api/v1/vms/bulk-action", "POST /api/v1/vms/{cluster}/{vmid}/actions",
		"PATCH /api/v1/vms/{cluster}/{vmid}", "POST /api/v1/vms/{cluster}/{vmid}/disks",
		"PUT /api/v1/vms/{cluster}/{vmid}/disks/{diskKey}/resize", "DELETE /api/v1/vms/{cluster}/{vmid}/disks/{diskKey}",
		"PATCH /api/v1/vms/{cluster}/{vmid}/cdrom", "POST /api/v1/vms/{cluster}/{vmid}/boot-cdrom",
		"PUT /api/v1/vms/{cluster}/{vmid}/network", "PUT /api/v1/vms/{cluster}/{vmid}/hardware",
		"POST /api/v1/vms/{cluster}/{vmid}/serial", "POST /api/v1/vms/{cluster}/{vmid}/retrofit-seabios",
		"POST /api/v1/vms/{cluster}/{vmid}/snapshots", "POST /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/rollback",
		"DELETE /api/v1/vms/{cluster}/{vmid}/snapshots/{name}", "PUT /api/v1/vms/{cluster}/{vmid}/snapshot-schedule",
		"DELETE /api/v1/vms/{cluster}/{vmid}/snapshot-schedule", "POST /api/v1/vms/{cluster}/{vmid}/vnc-ticket",
		"GET /api/v1/vms/{cluster}/{vmid}/console/websocket", "POST /api/v1/vms/{cluster}/{vmid}/serial-ticket",
		"GET /api/v1/vms/{cluster}/{vmid}/serial/websocket", "GET /api/v1/tasks/{upid}":
		return role == auth.RoleOperator
	default:
		return false
	}
}
