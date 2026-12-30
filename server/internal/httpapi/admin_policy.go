//nolint:wsl_v5 // policy handlers keep cluster selection and response mapping adjacent
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
)

// AdminPolicy serves the single global gabarit/quota surface and the dedicated
// node-capacité surface. Router registration supplies the admin role guard.
type AdminPolicy struct {
	auth     *Auth
	service  *policy.Policy
	clusters ClusterLister
	store    *store.Store
	log      *slog.Logger
}

// NewAdminPolicyWithRegistry creates policy handlers with explicit cluster selection.
func NewAdminPolicyWithRegistry(auth *Auth, service *policy.Policy, registry ClusterLister, log *slog.Logger) *AdminPolicy {
	return &AdminPolicy{auth: auth, service: service, clusters: registry, log: log}
}

// SetStore wires the store used for admin action audit records.
func (handler *AdminPolicy) SetStore(st *store.Store) {
	handler.store = st
}

type policyResponse struct {
	Cluster string             `json:"cluster"`
	Gabarit gabaritFields[int] `json:"gabarit"`
	Quota   policyQuotaDTO     `json:"quota"`
}

type policyQuotaDTO struct {
	MaxPoolVCPUs    int `json:"maxPoolVcpus"`
	MaxPoolMemoryMB int `json:"maxPoolMemoryMB"`
	MaxVMPerUser    int `json:"maxVmPerUser"`
}

type policyUpdateRequest struct {
	Cluster string               `json:"cluster"`
	Gabarit *gabaritFields[*int] `json:"gabarit"`
	Quota   *policyQuotaPatch    `json:"quota"`
}

type policyQuotaPatch struct {
	MaxPoolVCPUs    *int `json:"maxPoolVcpus"`
	MaxPoolMemoryMB *int `json:"maxPoolMemoryMB"`
	MaxVMPerUser    *int `json:"maxVmPerUser"`
}

// ServePolicy handles GET /api/v1/admin/policy.
func (handler *AdminPolicy) ServePolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}

	clusterName, ok := requireCluster(w, queryCluster(r), handler.clusters)
	if !ok {
		return
	}

	response, err := handler.readPolicy(r.Context(), clusterName)
	if err != nil {
		handler.writeFailure(w, "read policy", err)
		return
	}

	writeJSON(w, http.StatusOK, response)
}

// ServePolicyUpdate handles PUT /api/v1/admin/policy.
func (handler *AdminPolicy) ServePolicyUpdate(w http.ResponseWriter, r *http.Request) {
	var request policyUpdateRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}

	clusterName, ok := requireCluster(w, request.Cluster, handler.clusters)
	if !ok {
		return
	}

	update, err := handler.service.UpdatePolicy(r.Context(), clusterName, func(current policy.Settings) policy.Settings {
		next := current
		applyGabaritPatch(&next.Gabarit, request.Gabarit)
		applyQuotaPatch(&next, request.Quota)

		return next
	})
	if err != nil {
		handler.writePolicyValidation(w, err)
		return
	}

	if update.Changed {
		changes := policyChangeDiff(update.Before, update.After)
		handler.auth.recordAdminAction(r, handler.store, "admin.policy.update", "policy", clusterName,
			"updated policy for cluster "+clusterName, changes)
	}

	writeJSON(w, http.StatusOK, policyResponse{
		Cluster: clusterName,
		Gabarit: gabaritFields[int](update.After.Gabarit),
		Quota:   policyQuotaDTO{MaxPoolVCPUs: update.After.MaxPoolVCPUs, MaxPoolMemoryMB: update.After.MaxPoolMemoryMB, MaxVMPerUser: update.After.Allowed},
	})
}

// policyChangeDiff compares the before/after policy settings and returns a
// list of change entries for the audit detail payload.
func policyChangeDiff(before, after policy.Settings) []any {
	changes := []any{}
	if before.MaxPoolVCPUs != after.MaxPoolVCPUs {
		changes = append(changes, store.AuditChange("quota.maxPoolVcpus", before.MaxPoolVCPUs, after.MaxPoolVCPUs))
	}
	if before.MaxPoolMemoryMB != after.MaxPoolMemoryMB {
		changes = append(changes, store.AuditChange("quota.maxPoolMemoryMB", before.MaxPoolMemoryMB, after.MaxPoolMemoryMB))
	}
	if before.Allowed != after.Allowed {
		changes = append(changes, store.AuditChange("quota.maxVmPerUser", before.Allowed, after.Allowed))
	}
	old, updated := gabaritFields[int](before.Gabarit), gabaritFields[int](after.Gabarit)
	oldValues, newValues := old.values(), updated.values()
	for i, name := range gabaritFieldNames {
		if *oldValues[i] != *newValues[i] {
			changes = append(changes, store.AuditChange("gabarit."+name, *oldValues[i], *newValues[i]))
		}
	}
	return changes
}

func (handler *AdminPolicy) readPolicy(ctx context.Context, clusterName string) (policyResponse, error) {
	settings, err := handler.service.Settings(ctx, clusterName)
	if err != nil {
		return policyResponse{}, err
	}

	return policyResponse{Cluster: clusterName, Gabarit: gabaritFields[int](settings.Gabarit), Quota: policyQuotaDTO{MaxPoolVCPUs: settings.MaxPoolVCPUs, MaxPoolMemoryMB: settings.MaxPoolMemoryMB, MaxVMPerUser: settings.Allowed}}, nil
}

func applyQuotaPatch(next *policy.Settings, patch *policyQuotaPatch) {
	if patch == nil {
		return
	}
	if patch.MaxVMPerUser != nil {
		next.Allowed = *patch.MaxVMPerUser
	}
	if patch.MaxPoolVCPUs != nil {
		next.MaxPoolVCPUs = *patch.MaxPoolVCPUs
	}
	if patch.MaxPoolMemoryMB != nil {
		next.MaxPoolMemoryMB = *patch.MaxPoolMemoryMB
	}
}

func (handler *AdminPolicy) writePolicyValidation(w http.ResponseWriter, err error) {
	if errors.Is(err, policy.ErrInvalidPolicy) {
		writeAPIError(w, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}

	if errors.Is(err, policy.ErrConcurrentUpdate) {
		writeAPIError(w, http.StatusConflict, "policy_conflict", "the policy was modified concurrently; reload and retry")
		return
	}

	handler.writeFailure(w, "write policy", err)
}

func (handler *AdminPolicy) writeFailure(w http.ResponseWriter, operation string, err error) {
	writeInternalError(w, operation+" failed", err)
}
