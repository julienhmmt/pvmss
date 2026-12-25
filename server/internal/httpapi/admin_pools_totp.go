package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/pools"
	"strings"
	"time"
)

type resetPoolTOTPRequest struct {
	AdminUsername string `json:"adminUsername"`
	AdminPassword string `json:"adminPassword"`
	AdminCode     string `json:"adminCode"`
}

// ServeResetTOTP handles POST /api/v1/admin/pools/{name}/reset-totp. Proxmox
// refuses API tokens for second factors, so a Proxmox administrator signs in.
func (h *AdminPools) ServeResetTOTP(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.adminActor(w, r)
	if !ok {
		return
	}

	name := r.PathValue("name")

	request, admin, ok := parseResetTOTP(w, r)
	if !ok {
		return
	}

	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}

	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}

	manager, _, ok := h.auth.totpManager(w, r, client, clusterName)
	if !ok {
		return
	}

	target, err := pools.ManagedUsername(r.Context(), actor, client, h.store, clusterName, name)
	if err != nil {
		h.writeResetPasswordError(w, name, err)
		return
	}

	key := clusterName + "|" + admin
	if h.auth.pveFailures.exhausted(key, time.Now()) {
		writeAPIError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}

	if err := manager.ResetTOTP(r.Context(), admin, request.AdminPassword, request.AdminCode, target); err != nil {
		if errors.Is(err, cluster.ErrNotFound) {
			h.auth.pveFailures.allow(key, time.Now())
		}

		writeTOTPError(w, err)

		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.pools.totp_reset", "pool", name,
		fmt.Sprintf("removed the second factors of pool %s on cluster %s", name, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: name, auditKeyUsername: target, "proxmoxAdmin": admin}})
	w.WriteHeader(http.StatusNoContent)
}

// parseResetTOTP validates the reset form and returns the administrator's full login.
func parseResetTOTP(w http.ResponseWriter, r *http.Request) (resetPoolTOTPRequest, string, bool) {
	var request resetPoolTOTPRequest

	err := decodeJSON(w, r, &request)
	typed := strings.TrimSpace(request.AdminUsername)
	codeOK := request.AdminCode == "" || loginCode.MatchString(request.AdminCode)

	if err != nil || r.PathValue("name") == "" || typed == "" || !validPVEPassword(request.AdminPassword) || !codeOK {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return request, "", false
	}

	// No default realm: "root" would silently become root@pve.
	if !strings.Contains(typed, "@") {
		SetError(w, errors.New("proxmox administrator name has no realm"))
		writeAPIError(w, http.StatusBadRequest, "realm_required", "add @pam or @pve to the administrator name")

		return request, "", false
	}

	admin, err := normalizePVEUsername(typed, "")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid proxmox administrator name")
		return request, "", false
	}

	return request, admin, true
}
