package httpapi

import (
	"net/http"
	"pvmss/server/internal/notify"
	"pvmss/server/internal/store"
	"strings"
)

func (h *AdminNotifications) emailPreferences(w http.ResponseWriter, r *http.Request) {
	id, err := h.auth.Principal(r)
	if err != nil || id.Cluster == "" || id.Pool == "" || id.Username == "" {
		writeAPIError(w, http.StatusForbidden, "forbidden", "pool account required")
		return
	}

	who := store.NotificationData{Cluster: id.Cluster, Pool: id.Pool, User: id.Username}

	if r.Method == http.MethodPut {
		var p store.EmailPreferences
		if err := decodeJSON(w, r, &p); err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid email preferences")
			return
		}

		p.Address = strings.TrimSpace(p.Address)
		if p.Address != "" && !notify.ValidMailbox(p.Address) {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid email address")
			return
		}

		if err := h.store.SaveEmailPreferences(r.Context(), who, p); err != nil {
			writeInternalError(w, "save email preferences failed", err)
			return
		}
	}

	prefs, err := h.store.EmailPreferences(r.Context(), who)
	if err != nil {
		writeInternalError(w, "read email preferences failed", err)
		return
	}

	writeJSON(w, http.StatusOK, prefs)
}
