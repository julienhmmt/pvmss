package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
)

// quotaOverrideDTO is one per-pool VM allowance that replaces the cluster quota.
type quotaOverrideDTO struct {
	Cluster         string `json:"cluster"`
	Pool            string `json:"pool"`
	MaxPoolVCPUs    *int   `json:"maxPoolVcpus"`
	MaxPoolMemoryMB *int   `json:"maxPoolMemoryMB"`
	MaxVMs          *int   `json:"maxVms"`
	UpdatedBy       string `json:"updatedBy"`
	UpdatedAt       string `json:"updatedAt"`
}

type quotaOverrideUpdate struct {
	MaxPoolVCPUs    *int `json:"maxPoolVcpus"`
	MaxPoolMemoryMB *int `json:"maxPoolMemoryMB"`
	MaxVMs          *int `json:"maxVms"`
}

func quotaOverrideDTOFrom(row store.PoolQuotaOverride) quotaOverrideDTO {
	var count *int
	if !row.InheritVMs {
		count = &row.MaxVMs
	}

	return quotaOverrideDTO{
		Cluster: row.Cluster, Pool: row.Pool, MaxPoolVCPUs: row.MaxPoolVCPUs, MaxPoolMemoryMB: row.MaxPoolMemoryMB, MaxVMs: count,
		UpdatedBy: row.UpdatedBy, UpdatedAt: row.UpdatedAt,
	}
}

// ServeOverrideList handles GET /api/v1/admin/quota-overrides?cluster=<name>.
// The cluster filter is optional; without it every cluster's overrides return.
func (handler *QuotaRequests) ServeOverrideList(w http.ResponseWriter, r *http.Request) {
	rows, err := handler.store.ListPoolQuotaOverrides(r.Context(), r.URL.Query().Get("cluster"))
	if err != nil {
		handler.writeFailure(w, "list quota overrides", err)
		return
	}

	items := make([]quotaOverrideDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, quotaOverrideDTOFrom(row))
	}

	writeJSON(w, http.StatusOK, map[string]any{"overrides": items})
}

// ServeOverrideUpsert handles PUT /api/v1/admin/quota-overrides/{cluster}/{pool}.
// The pool must be a managed pool on the cluster; maxVms is absolute (-1 = unlimited).
func (handler *QuotaRequests) ServeOverrideUpsert(w http.ResponseWriter, r *http.Request) {
	cluster, pool := r.PathValue("cluster"), r.PathValue("pool")

	var body quotaOverrideUpdate
	if err := decodeJSON(w, r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}

	if body.MaxVMs == nil && body.MaxPoolVCPUs == nil && body.MaxPoolMemoryMB == nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "at least one quota is required")
		return
	}

	managed, err := handler.store.IsPoolManaged(r.Context(), cluster, pool)
	if err != nil {
		handler.writeFailure(w, "read managed pool", err)
		return
	}

	if !managed {
		writeAPIError(w, http.StatusNotFound, "not_found", "managed pool not found on this cluster")
		return
	}

	before, err := handler.service.PoolAllowance(r.Context(), cluster, pool)
	if err != nil {
		handler.writeFailure(w, "read pool quota", err)
		return
	}

	actor := handler.actorName(r)

	next := store.PoolQuotaOverride{Cluster: cluster, Pool: pool, UpdatedBy: actor, InheritVMs: body.MaxVMs == nil, MaxPoolVCPUs: body.MaxPoolVCPUs, MaxPoolMemoryMB: body.MaxPoolMemoryMB}
	if body.MaxVMs != nil {
		next.MaxVMs = *body.MaxVMs
	}

	if err := handler.service.SetPoolLimits(r.Context(), next); err != nil {
		if errors.Is(err, policy.ErrInvalidPolicy) {
			writeAPIError(w, http.StatusBadRequest, "invalid_policy", err.Error())
			return
		}

		handler.writeFailure(w, "set quota override", err)

		return
	}

	row, err := handler.store.PoolQuotaOverride(r.Context(), cluster, pool)
	if err != nil {
		handler.writeFailure(w, "read quota override", err)
		return
	}

	summary := "set quota override for pool " + pool + " (" + cluster + ")"
	handler.auth.recordAdminAction(r, handler.store, "quota.override_updated", "pool_quota_override", cluster+"/"+pool, summary, []any{
		store.AuditChange("quota.poolMaxVmPerUser", before, body.MaxVMs),
	})

	writeJSON(w, http.StatusOK, quotaOverrideDTOFrom(row))
}

// ServeOverrideDelete handles DELETE /api/v1/admin/quota-overrides/{cluster}/{pool}.
// The pool falls back to the cluster-wide quota. 404 when it has no override.
func (handler *QuotaRequests) ServeOverrideDelete(w http.ResponseWriter, r *http.Request) {
	cluster, pool := r.PathValue("cluster"), r.PathValue("pool")

	err := handler.service.DeletePoolQuotaOverride(r.Context(), cluster, pool)
	if errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no quota override for this pool")
		return
	}

	if err != nil {
		handler.writeFailure(w, "delete quota override", err)
		return
	}

	summary := "removed quota override for pool " + pool + " (" + cluster + ")"
	handler.auth.recordAdminAction(r, handler.store, "quota.override_deleted", "pool_quota_override", cluster+"/"+pool, summary, []any{})

	w.WriteHeader(http.StatusNoContent)
}
