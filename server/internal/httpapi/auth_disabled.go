package httpapi

import (
	"context"
	"errors"
	"net/http"
)

var errUserDisabled = errors.New("user disabled by an administrator")

// userDisabled reports whether an administrator blocked the cluster user in
// PVMSS. Callers treat a store error as a refusal (fail closed).
func (h *Auth) userDisabled(ctx context.Context, clusterName, username string) (bool, error) {
	if h.clusterStore == nil {
		return false, nil
	}

	return h.clusterStore.IsUserDisabled(ctx, clusterName, username)
}

// rejectDisabledUser answers a login by a blocked user and returns true. It runs
// after the credentials checked out, so the 403 reveals nothing to a guesser.
func (h *Auth) rejectDisabledUser(w http.ResponseWriter, r *http.Request, clusterName, username string) bool {
	disabled, err := h.userDisabled(r.Context(), clusterName, username)
	if err != nil {
		SetErrorMsg(w, "check disabled user failed", err)
		writeAuthError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return true
	}

	if !disabled {
		return false
	}

	SetErrorMsg(w, "login refused", errUserDisabled)
	writeAuthError(w, http.StatusForbidden, "account_disabled", "this account is disabled")

	return true
}
