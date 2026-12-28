package httpapi

import (
	"context"
	"errors"
	"net/http"
	"pvmss/server/internal/logctx"
	"time"
)

const (
	codeMaintenance = "maintenance"
	msgMaintenance  = "PVMSS is under maintenance"
)

// errMaintenance marks a request refused by the maintenance mode. The access
// log keeps these at Debug: they are expected, and every open page sends some.
var errMaintenance = errors.New("maintenance mode is active")

// DisableMaintenanceBlock makes maintenance mode stop blocking people
// (PVMSS_MAINTENANCE_DISABLED), whatever the stored announcements say.
func (h *Auth) DisableMaintenanceBlock(disabled bool) {
	h.maintenanceDisabled = disabled
}

// maintenanceBlock returns errMaintenance while people without an
// administrator role are blocked. The state is read from the database on every
// call, so a change or a scheduled date applies to the next request.
func (h *Auth) maintenanceBlock(ctx context.Context) error {
	if h.maintenanceDisabled || h.clusterStore == nil {
		return nil
	}

	current, err := h.clusterStore.MaintenanceAt(ctx, time.Now())
	if err != nil {
		return err
	}

	if current.Active {
		return errMaintenance
	}

	return nil
}

// refuseMaintenance answers a request from someone without an administrator
// role during a maintenance. An unreadable state refuses too (fail closed).
func (h *Auth) refuseMaintenance(w http.ResponseWriter, r *http.Request) bool {
	err := h.maintenanceBlock(r.Context())
	if err == nil {
		return false
	}

	if !errors.Is(err, errMaintenance) {
		writeInternalError(w, "read maintenance state failed", err)
		return true
	}

	SetError(w, err)
	writeAPIError(w, http.StatusServiceUnavailable, codeMaintenance, msgMaintenance)

	return true
}

// refuseMaintenanceLogin stops a valid sign-in that carries no administrator
// role, before any session exists.
func (h *Auth) refuseMaintenanceLogin(w http.ResponseWriter, r *http.Request, username string, isAdmin bool) bool {
	if isAdmin || !h.refuseMaintenance(w, r) {
		return false
	}

	h.logMaintenanceLogin(r, username)

	return true
}

func (h *Auth) logMaintenanceLogin(r *http.Request, username string) {
	logctx.FromOr(r.Context(), h.log).InfoContext(r.Context(), "login refused", "component", "httpapi", "event", "auth", "result", codeMaintenance, "user", username)
}

// openDuringMaintenance lists the API routes people without an administrator
// role still reach: what the sign-in and maintenance screens need. Sign-in
// stays open because a Proxmox administrator is only known once authenticated;
// each sign-in path refuses everyone else itself. Any other route is blocked.
func openDuringMaintenance(pattern string, signedIn bool) bool {
	switch pattern {
	case "GET /api/v1/announcements", "GET /api/v1/public/version",
		"GET /api/v1/auth/clusters", "GET /api/v1/auth/realms",
		"POST /api/v1/auth/login", "POST /api/v1/auth/admin-login", "POST /api/v1/auth/totp/enroll",
		"GET /api/v1/auth/oidc/start", "GET /api/v1/auth/oidc/callback",
		"POST /api/v1/auth/logout",
		"GET /api/v1/setup", "POST /api/v1/setup/admin",
		"POST /api/v1/client-errors", "POST /api/v1/traces":
		return true
	case "GET /api/v1/auth/me":
		// Anonymous visitors keep the ordinary 401 the sign-in page expects.
		return !signedIn
	default:
		return false
	}
}
