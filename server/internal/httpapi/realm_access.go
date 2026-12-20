package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"slices"
)

const (
	openIDKind = "openid"
	// realmPVE is always open: it cannot be switched off.
	realmPVE = "pve"
)

var errRealmClosed = errors.New("realm is disabled")

// realmPolicy reads the cluster's policy. An upgraded cluster has none until
// its first successful discovery, so that one is tried here.
func (h *Auth) realmPolicy(ctx context.Context, client cluster.Client, clusterName string) (store.RealmPolicy, error) {
	policy, err := h.clusterStore.RealmPolicy(ctx, clusterName)
	if err != nil || !policy.MigrationPending {
		return policy, err
	}

	ended, err := discoverRealms(ctx, h.clusterStore, client, clusterName)
	if err != nil {
		logctx.FromOr(ctx, h.log).WarnContext(ctx, "realm discovery failed", "component", "httpapi", "cluster", clusterName, "error", err)

		return policy, nil
	}

	auditDiscovery(ctx, h.clusterStore, h.log, "system", "", clusterName, ended)

	return h.clusterStore.RealmPolicy(ctx, clusterName)
}

func discoverRealms(ctx context.Context, st *store.Store, client cluster.Client, clusterName string) (map[string]int, error) {
	directory, ok := client.(cluster.Directory)
	if !ok {
		return nil, errors.New("account directory unavailable")
	}

	found, err := directory.Realms(ctx)
	if err != nil {
		return nil, err
	}

	return st.ReconcileRealms(ctx, clusterName, found)
}

// auditDiscovery records the realms a discovery closed. ReconcileRealms
// reports one entry per closed realm.
func auditDiscovery(ctx context.Context, st *store.Store, log *slog.Logger, actor, ip, clusterName string, ended map[string]int) {
	for realm, sessions := range ended {
		summary := fmt.Sprintf("closed realm %s on cluster %s after discovery", realm, clusterName)
		detail := detailJSON(summary, []any{map[string]any{auditKeyCluster: clusterName, keyRealm: realm, keySessionsEnded: sessions}})

		if err := st.RecordAdminAction(ctx, actor, "admin.clusters.realm_closed", "cluster", clusterName, detail, ip); err != nil {
			logctx.FromOr(ctx, log).WarnContext(ctx, "realm audit failed", "component", "httpapi", "error", err)
		}
	}
}

// realmAccess reports whether username's realm is open, and its current epoch.
func (h *Auth) realmAccess(ctx context.Context, client cluster.Client, clusterName, username string) (int, bool, error) {
	realm := store.RealmOf(username)
	if h.clusterStore == nil || realm == realmPVE {
		return 0, true, nil
	}

	policy, err := h.realmPolicy(ctx, client, clusterName)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}

	if err != nil {
		return 0, false, err
	}

	return policy.Realms[realm].Epoch, policy.Allows(realm), nil
}

// admitRealm answers a password login from a closed realm with the generic
// failure. The precise reason goes to the audit log only.
func (h *Auth) admitRealm(w http.ResponseWriter, r *http.Request, username string, allowed bool, err error) bool {
	if err != nil {
		SetErrorMsg(w, "read realm policy", err)
		writeAuthError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return false
	}

	if !allowed {
		SetError(w, errRealmClosed)
		h.recordRealmRefused(r, username)
		writeAuthError(w, http.StatusUnauthorized, "invalid_credentials", msgInvalidCredentials)
	}

	return allowed
}

func (h *Auth) recordRealmRefused(r *http.Request, username string) {
	if h.clusterStore == nil {
		return
	}

	detail, _ := json.Marshal(map[string]any{auditKeySummary: fmt.Sprintf("login refused for user %q: realm %q is disabled", username, store.RealmOf(username)), auditKeyChanges: []any{}})
	_ = h.clusterStore.RecordAdminAction(r.Context(), username, "auth.login_failed", "auth", username, string(detail), clientIP(r, h.trustedProxyHops))
}

// loginRealm is one choice of the sign-in picker.
type loginRealm struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// offeredRealms maps the realms accounts may sign in with to their type.
func (h *Auth) offeredRealms(ctx context.Context, client cluster.Client, clusterName string) (map[string]string, error) {
	if h.clusterStore == nil {
		directory, ok := client.(cluster.Directory)
		if !ok {
			return nil, errors.New("account directory unavailable")
		}

		return directory.Realms(ctx)
	}

	policy, err := h.realmPolicy(ctx, client, clusterName)
	if err != nil {
		return nil, err
	}

	kinds := map[string]string{}

	for name, state := range policy.Realms {
		if policy.Allows(name) {
			kinds[name] = state.Type
		}
	}

	return kinds, nil
}

// loginRealms lists the password realms offered by the sign-in picker.
func (h *Auth) loginRealms(ctx context.Context, client cluster.Client, clusterName string) ([]loginRealm, error) {
	kinds, err := h.offeredRealms(ctx, client, clusterName)
	if err != nil {
		return nil, err
	}

	realms := []loginRealm{}

	for _, name := range slices.Sorted(maps.Keys(kinds)) {
		if kinds[name] != openIDKind {
			realms = append(realms, loginRealm{Name: name, Type: kinds[name]})
		}
	}

	return realms, nil
}

// grantSuspended reports a grant still waiting for review after its realm was
// replaced or revalidated.
func (h *Auth) grantSuspended(ctx context.Context, clusterName string, id cluster.Identity) (bool, error) {
	realm := store.RealmOf(id.Username)
	if realm == realmPVE {
		return false, nil
	}

	policy, err := h.clusterStore.RealmPolicy(ctx, clusterName)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	rows, err := h.clusterStore.ManagedPools(ctx, clusterName)
	if err != nil {
		return false, err
	}

	for _, row := range rows {
		if row.Name == id.Pool {
			return row.ApprovedGeneration < policy.Realms[realm].ReviewGeneration, nil
		}
	}

	return false, nil
}

// openSSORealm hides the SSO realm the policy would refuse, so the sign-in
// page offers no button that cannot work.
func (h *Auth) openSSORealm(ctx context.Context, clusterName, realm string) string {
	if realm == "" {
		return ""
	}

	policy, err := h.clusterStore.RealmPolicy(ctx, clusterName)
	if err != nil || !policy.Allows(realm) {
		return ""
	}

	return realm
}

// refuseEnrollment answers for an account that may not sign in: disabled,
// ungranted, or in a closed realm.
func (h *Auth) refuseEnrollment(w http.ResponseWriter, r *http.Request, client cluster.Client, clusterName string, id cluster.Identity) bool {
	if h.rejectAccount(w, r, clusterName, id) {
		return true
	}

	_, allowed, err := h.realmAccess(r.Context(), client, clusterName, id.Username)

	return !h.admitRealm(w, r, id.Username, allowed, err)
}
