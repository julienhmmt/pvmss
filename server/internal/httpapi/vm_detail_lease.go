package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"time"
)

type leaseExtendRequest struct {
	Days int `json:"days"`
}

// leaseResponse carries the VM's new expiry after an extension.
type leaseResponse struct {
	ExpiresAt string `json:"expiresAt"`
	// Lease is the whole lease, so the page can drop its warning.
	Lease *leaseDTO `json:"lease"`
}

// handleLease routes the /lease sub-resource by method: PUT extends the
// lease (owner), DELETE removes it (administrator).
func (h *VMDetail) handleLease(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPut:
		h.handleLeaseExtend(w, r)
	case http.MethodDelete:
		h.handleLeaseRemove(w, r)
	default:
		w.Header().Set("Allow", "PUT, DELETE")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", msgMethodNotAllowed)
	}
}

// handleLeaseExtend serves PUT /vms/:cluster/:vmid/lease. The owner asks for
// days more; the server clamps to the cluster's lease_days.
func (h *VMDetail) handleLeaseExtend(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	clusterName, vmid, ok := h.parsePath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidVMPath)
		return
	}

	index, ok := h.index(w, clusterName)
	if !ok {
		return
	}

	// The ownership gate runs before the body is read, so a foreign VM is
	// refused with 403 whatever the body holds.
	entity, err := vm.Resolve(index, identity, clusterName, vmid, h.store)
	if err != nil {
		writeResolveError(w, err)
		return
	}

	var req leaseExtendRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	gabarit, err := h.policy.Gabarit(r.Context(), clusterName)
	if err != nil {
		writeVMError(w, err, actionErrors, "vm action failed")
		return
	}

	lease, err := vm.ExtendLease(r.Context(), index, h.store, vm.LeaseExtension{
		Actor: identity, ClusterName: clusterName, VMID: vmid, Days: req.Days, MaxDays: gabarit.LeaseDays,
		IP: h.auth.clientIP(r),
	}, time.Now())
	if err != nil {
		writeLeaseError(w, err)
		return
	}

	h.bindExtendedLease(r.Context(), entity)

	writeJSON(w, http.StatusOK, leaseResponse{
		ExpiresAt: lease.ExpiresAt.UTC().Format(time.RFC3339),
		Lease:     toLeaseDTO(vm.LeaseStatusOf(lease, gabarit, time.Now())),
	})
}

// bindExtendedLease ties the lease to the VM whose owner just extended it. It
// repairs a lease left unbound, or bound by PVMSS 1.1 to a creation time. A
// failure is logged: the extension stands, and the sweeper never deletes on doubt.
func (h *VMDetail) bindExtendedLease(ctx context.Context, entity vm.Entity) {
	reader, err := resolveCapability[cluster.SnapshotConfigReader](h.clients, entity.Cluster, "SnapshotConfigReader")
	if err == nil {
		err = vm.BindLeaseIdentity(ctx, h.store, reader, entity.Cluster, entity.Node, entity.VMID)
	}

	if err != nil {
		logctx.FromOr(ctx, h.log).WarnContext(ctx, "vm lease identity not bound", "component", "httpapi", "cluster", entity.Cluster, "vmid", entity.VMID, "error", err)
	}
}

// handleLeaseRemove serves DELETE /vms/:cluster/:vmid/lease. Administrators
// only: removing the lease exempts the VM from expiry.
func (h *VMDetail) handleLeaseRemove(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	if !identity.IsAdmin {
		writeAPIError(w, http.StatusForbidden, "forbidden", "administrator role required")
		return
	}

	clusterName, vmid, ok := h.parsePath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidVMPath)
		return
	}

	if err := vm.RemoveLease(r.Context(), h.store, identity, clusterName, vmid, h.auth.clientIP(r)); err != nil {
		writeLeaseError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, deleteResponse{Status: "removed"})
}

// leaseErrors are the refusals of a lease change.
var leaseErrors = errorTable{
	{err: store.ErrLeaseNotFound, status: http.StatusNotFound, code: "lease_not_found", message: "this vm has no lease"},
	{err: vm.ErrLeaseDisabled, status: http.StatusConflict, code: "lease_disabled", message: "leases are disabled for this cluster"},
	{err: vm.ErrLeaseDays, status: http.StatusBadRequest, code: codeInvalidRequest, message: "days must be at least 1"},
}

func writeLeaseError(w http.ResponseWriter, err error) {
	if !leaseErrors.write(w, err) && !vmAccessErrors.write(w, err) {
		writeInternalError(w, "vm lease failed", err)
	}
}

// fillLease adds the VM's lease and the cluster's lease policy to the detail. A
// read failure is logged and reported as no lease, so the page still renders.
func (h *VMDetail) fillLease(ctx context.Context, entity vm.Entity, dto *vmDetailDTO) {
	if h.store == nil {
		return
	}

	policy, err := h.leasePolicy(ctx, entity.Cluster)
	if err != nil {
		h.warnLeaseRead(ctx, entity, err)
		return
	}

	if policy.LeaseDays > 0 {
		dto.LeaseDays, dto.LeaseGraceDays = policy.LeaseDays, policy.LeaseGraceDays
	}

	lease, err := h.store.GetVMLease(ctx, entity.Cluster, entity.VMID)
	if errors.Is(err, store.ErrLeaseNotFound) {
		return
	}

	if err != nil {
		h.warnLeaseRead(ctx, entity, err)
		return
	}

	dto.ExpiresAt = lease.ExpiresAt.UTC().Format(time.RFC3339)

	if policy.LeaseDays > 0 && lease.Pool == entity.Pool {
		dto.Lease = toLeaseDTO(vm.LeaseStatusOf(lease, policy, time.Now()))
	}
}

// leasePolicy is the cluster's stored policy; leases are off without one.
func (h *VMDetail) leasePolicy(ctx context.Context, clusterName string) (store.Gabarit, error) {
	row, err := h.store.PolicyRow(ctx, clusterName)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Gabarit{}, nil
	}

	return row.Gabarit, err
}

func (h *VMDetail) warnLeaseRead(ctx context.Context, entity vm.Entity, err error) {
	h.log.WarnContext(ctx, "vm lease read failed", "component", "httpapi", "cluster", entity.Cluster, "vmid", entity.VMID, "error", err)
}
