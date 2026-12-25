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
	Cluster string           `json:"cluster"`
	Gabarit policyGabaritDTO `json:"gabarit"`
	Quota   policyQuotaDTO   `json:"quota"`
}

type policyGabaritDTO struct {
	MaxSockets       int `json:"maxSockets"`
	MaxCores         int `json:"maxCores"`
	MaxMemoryMB      int `json:"maxMemoryMB"`
	MaxDiskPerVMGB   int `json:"maxDiskPerVmGb"`
	MaxDisksPerVM    int `json:"maxDisksPerVm"`
	MaxNetworkCards  int `json:"maxNetworkCards"`
	MaxSnapshots     int `json:"maxSnapshots"`
	IsolationVLANTag int `json:"isolationVlanTag"`
	VMIDMin          int `json:"vmidMin"`
	VMIDMax          int `json:"vmidMax"`
	LeaseDays        int `json:"leaseDays"`
}

type policyQuotaDTO struct {
	MaxVMPerUser int `json:"maxVmPerUser"`
}

type policyUpdateRequest struct {
	Cluster string              `json:"cluster"`
	Gabarit *policyGabaritPatch `json:"gabarit"`
	Quota   *policyQuotaPatch   `json:"quota"`
}

type policyGabaritPatch struct {
	MaxSockets       *int `json:"maxSockets"`
	MaxCores         *int `json:"maxCores"`
	MaxMemoryMB      *int `json:"maxMemoryMB"`
	MaxDiskPerVMGB   *int `json:"maxDiskPerVmGb"`
	MaxDisksPerVM    *int `json:"maxDisksPerVm"`
	MaxNetworkCards  *int `json:"maxNetworkCards"`
	MaxSnapshots     *int `json:"maxSnapshots"`
	IsolationVLANTag *int `json:"isolationVlanTag"`
	VMIDMin          *int `json:"vmidMin"`
	VMIDMax          *int `json:"vmidMax"`
	LeaseDays        *int `json:"leaseDays"`
}

type policyQuotaPatch struct {
	MaxVMPerUser *int `json:"maxVmPerUser"`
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
		applyQuotaPatch(&next.Allowed, request.Quota)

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
		Gabarit: policyGabaritDTOFromModel(update.After.Gabarit),
		Quota:   policyQuotaDTO{MaxVMPerUser: update.After.Allowed},
	})
}

// policyChangeDiff compares the before/after policy settings and returns a
// list of change entries for the audit detail payload.
func policyChangeDiff(before, after policy.Settings) []any {
	changes := []any{}
	if before.Allowed != after.Allowed {
		changes = append(changes, store.AuditChange("quota.maxVmPerUser", before.Allowed, after.Allowed))
	}
	if before.Gabarit.MaxSockets != after.Gabarit.MaxSockets {
		changes = append(changes, store.AuditChange("gabarit.maxSockets", before.Gabarit.MaxSockets, after.Gabarit.MaxSockets))
	}
	if before.Gabarit.MaxCores != after.Gabarit.MaxCores {
		changes = append(changes, store.AuditChange("gabarit.maxCores", before.Gabarit.MaxCores, after.Gabarit.MaxCores))
	}
	if before.Gabarit.MaxMemoryMB != after.Gabarit.MaxMemoryMB {
		changes = append(changes, store.AuditChange("gabarit.maxMemoryMB", before.Gabarit.MaxMemoryMB, after.Gabarit.MaxMemoryMB))
	}
	if before.Gabarit.MaxDiskPerVMGB != after.Gabarit.MaxDiskPerVMGB {
		changes = append(changes, store.AuditChange("gabarit.maxDiskPerVmGb", before.Gabarit.MaxDiskPerVMGB, after.Gabarit.MaxDiskPerVMGB))
	}
	if before.Gabarit.MaxDisksPerVM != after.Gabarit.MaxDisksPerVM {
		changes = append(changes, store.AuditChange("gabarit.maxDisksPerVm", before.Gabarit.MaxDisksPerVM, after.Gabarit.MaxDisksPerVM))
	}
	if before.Gabarit.MaxNetworkCards != after.Gabarit.MaxNetworkCards {
		changes = append(changes, store.AuditChange("gabarit.maxNetworkCards", before.Gabarit.MaxNetworkCards, after.Gabarit.MaxNetworkCards))
	}
	if before.Gabarit.MaxSnapshots != after.Gabarit.MaxSnapshots {
		changes = append(changes, store.AuditChange("gabarit.maxSnapshots", before.Gabarit.MaxSnapshots, after.Gabarit.MaxSnapshots))
	}
	if before.Gabarit.IsolationVLANTag != after.Gabarit.IsolationVLANTag {
		changes = append(changes, store.AuditChange("gabarit.isolationVlanTag", before.Gabarit.IsolationVLANTag, after.Gabarit.IsolationVLANTag))
	}
	if before.Gabarit.VMIDMin != after.Gabarit.VMIDMin {
		changes = append(changes, store.AuditChange("gabarit.vmidMin", before.Gabarit.VMIDMin, after.Gabarit.VMIDMin))
	}
	if before.Gabarit.LeaseDays != after.Gabarit.LeaseDays {
		changes = append(changes, store.AuditChange("gabarit.leaseDays", before.Gabarit.LeaseDays, after.Gabarit.LeaseDays))
	}
	if before.Gabarit.VMIDMax != after.Gabarit.VMIDMax {
		changes = append(changes, store.AuditChange("gabarit.vmidMax", before.Gabarit.VMIDMax, after.Gabarit.VMIDMax))
	}
	return changes
}

func (handler *AdminPolicy) readPolicy(ctx context.Context, clusterName string) (policyResponse, error) {
	settings, err := handler.service.Settings(ctx, clusterName)
	if err != nil {
		return policyResponse{}, err
	}

	return policyResponse{Cluster: clusterName, Gabarit: policyGabaritDTOFromModel(settings.Gabarit), Quota: policyQuotaDTO{MaxVMPerUser: settings.Allowed}}, nil
}

func policyGabaritDTOFromModel(gabarit policy.Gabarit) policyGabaritDTO {
	return policyGabaritDTO{MaxSockets: gabarit.MaxSockets, MaxCores: gabarit.MaxCores, MaxMemoryMB: gabarit.MaxMemoryMB, MaxDiskPerVMGB: gabarit.MaxDiskPerVMGB, MaxDisksPerVM: gabarit.MaxDisksPerVM, MaxNetworkCards: gabarit.MaxNetworkCards, MaxSnapshots: gabarit.MaxSnapshots, IsolationVLANTag: gabarit.IsolationVLANTag, VMIDMin: gabarit.VMIDMin, VMIDMax: gabarit.VMIDMax, LeaseDays: gabarit.LeaseDays}
}

func applyGabaritPatch(gabarit *policy.Gabarit, patch *policyGabaritPatch) {
	if patch == nil {
		return
	}

	if patch.LeaseDays != nil {
		gabarit.LeaseDays = *patch.LeaseDays
	}

	if patch.MaxSockets != nil {
		gabarit.MaxSockets = *patch.MaxSockets
	}

	if patch.MaxCores != nil {
		gabarit.MaxCores = *patch.MaxCores
	}

	if patch.MaxMemoryMB != nil {
		gabarit.MaxMemoryMB = *patch.MaxMemoryMB
	}

	if patch.MaxDiskPerVMGB != nil {
		gabarit.MaxDiskPerVMGB = *patch.MaxDiskPerVMGB
	}

	if patch.MaxDisksPerVM != nil {
		gabarit.MaxDisksPerVM = *patch.MaxDisksPerVM
	}

	if patch.MaxNetworkCards != nil {
		gabarit.MaxNetworkCards = *patch.MaxNetworkCards
	}

	if patch.MaxSnapshots != nil {
		gabarit.MaxSnapshots = *patch.MaxSnapshots
	}

	if patch.IsolationVLANTag != nil {
		gabarit.IsolationVLANTag = *patch.IsolationVLANTag
	}

	if patch.VMIDMin != nil {
		gabarit.VMIDMin = *patch.VMIDMin
	}

	if patch.VMIDMax != nil {
		gabarit.VMIDMax = *patch.VMIDMax
	}
}

func applyQuotaPatch(quota *int, patch *policyQuotaPatch) {
	if patch != nil && patch.MaxVMPerUser != nil {
		*quota = *patch.MaxVMPerUser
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
