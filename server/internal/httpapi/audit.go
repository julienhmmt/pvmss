package httpapi

import (
	"net/http"
	"pvmss/server/internal/store"
)

// clientIP returns the caller's address, trusting the configured number of
// X-Forwarded-For hops.
func (h *Auth) clientIP(r *http.Request) string {
	return clientIP(r, h.trustedProxyHops)
}

// recordAdminAction audits a change under the signed-in account and its client
// IP. Without a store there is no audit log to write to. The store logs a
// failed write itself, so the change is never undone for it.
func (h *Auth) recordAdminAction(r *http.Request, st *store.Store, action, targetType, targetID, summary string, changes []any) {
	if st == nil {
		return
	}

	actor, _ := h.Principal(r)
	st.RecordAdminAction(r.Context(), actor.Username, action, targetType, targetID, store.AuditDetail(summary, changes...), h.clientIP(r))
}
