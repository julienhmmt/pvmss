package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/pools"
	"strconv"
)

type poolDisabledRequest struct {
	Disabled bool `json:"disabled"`
}

// ServeSetDisabled handles PUT /api/v1/admin/pools/{name}/disabled: blocks or
// unblocks the pool's user in PVMSS (the Proxmox account is untouched). Blocking
// ends the user's open sessions; the next sign-in lands on /account-disabled.
func (h *AdminPools) ServeSetDisabled(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.adminActor(w, r)
	if !ok {
		return
	}

	name := r.PathValue("name")

	var request poolDisabledRequest
	if err := decodeJSON(w, r, &request); err != nil || name == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	clusterName, username, ok := h.poolUsername(w, r, name)
	if !ok {
		return
	}

	if request.Disabled && username == actor.Username {
		writeAdminError(w, http.StatusConflict, "self_disable", "you cannot disable your own account")
		return
	}

	if err := h.store.SetUserDisabled(r.Context(), clusterName, username, request.Disabled, actor.Username); err != nil {
		SetErrorMsg(w, "admin pool user disable failed for "+name, err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return
	}

	if request.Disabled {
		// Fail loudly: the block is stored but the user may still hold a session,
		// so the admin must see the failure and retry (the call is idempotent).
		if err := h.store.DeleteAccountSessions(r.Context(), clusterName, username); err != nil {
			SetErrorMsg(w, "disabled user session revocation failed", err)
			writeAdminError(w, http.StatusInternalServerError, "session_revocation_failed", "user disabled but open sessions could not be ended, retry")

			return
		}
	}

	action, summary := "admin.pools.enable_user", fmt.Sprintf("enabled user %s of pool %s on cluster %s", username, name, clusterName)
	if request.Disabled {
		action, summary = "admin.pools.disable_user", fmt.Sprintf("disabled user %s of pool %s on cluster %s", username, name, clusterName)
	}

	h.recordAdminAction(r, action, "pool", name, summary,
		[]any{auditChange("disabled", strconv.FormatBool(!request.Disabled), strconv.FormatBool(request.Disabled))})

	writeAdminJSON(w, http.StatusOK, poolDisabledRequest{Disabled: request.Disabled})
}

// poolUsername resolves the cluster and the sign-in user of the named pool,
// writing the error response when either cannot be found.
func (h *AdminPools) poolUsername(w http.ResponseWriter, r *http.Request, name string) (clusterName, username string, ok bool) {
	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return "", "", false
	}

	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return "", "", false
	}

	projection, err := h.projectionFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return "", "", false
	}

	detail, err := pools.Detail(r.Context(), client, projection, h.store, clusterName, name)
	if errors.Is(err, pools.ErrNotFound) || (err == nil && detail.Username == "") {
		writeAdminError(w, http.StatusNotFound, "not_found", fmt.Sprintf(msgPoolNotFound, name))
		return "", "", false
	}

	if err != nil {
		SetErrorMsg(w, "admin pool detail failed for "+name, err)
		writeAdminError(w, http.StatusBadGateway, "cluster_unreachable", "failed to load pool")

		return "", "", false
	}

	return clusterName, detail.Username, true
}
