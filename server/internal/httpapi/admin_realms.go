package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"slices"
)

const (
	keySessionsEnded = "sessionsEnded"
	keyRealm         = "realm"
)

type realmDTO struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Enabled     bool   `json:"enabled"`
	Unavailable bool   `json:"unavailable"`
	Locked      bool   `json:"locked"`
	Users       int    `json:"users"`
	Sessions    int    `json:"sessions"`
	// VMs is -1 when the cluster could not be read.
	VMs int `json:"vms"`
}

type realmListDTO struct {
	MigrationPending bool       `json:"migrationPending"`
	DiscoveryFailed  bool       `json:"discoveryFailed"`
	Realms           []realmDTO `json:"realms"`
}

// localAdmin admits PVMSS's own administrators only: a Proxmox administrator
// must not be able to widen or narrow who signs in to PVMSS.
func (handler *AdminClusters) localAdmin(w http.ResponseWriter, r *http.Request) bool {
	actor, err := handler.auth.Principal(r)
	if err != nil {
		writeAdminError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return false
	}

	if !actor.IsAdmin || (actor.Provider != auth.ProviderLocal && actor.Provider != auth.ProviderBootstrap) {
		writeAdminError(w, http.StatusForbidden, "forbidden", "only local PVMSS administrators manage realms")
		return false
	}

	return true
}

// realmScope resolves the {name} cluster after the privilege check.
func (handler *AdminClusters) realmScope(w http.ResponseWriter, r *http.Request) (string, store.RealmPolicy, bool) {
	if !handler.localAdmin(w, r) {
		return "", store.RealmPolicy{}, false
	}

	name := r.PathValue(auditKeyName)

	policy, err := handler.store.RealmPolicy(r.Context(), name)
	if err != nil {
		writeRealmError(w, "read realm policy", err)
		return "", store.RealmPolicy{}, false
	}

	return name, policy, true
}

func writeRealmError(w http.ResponseWriter, action string, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}

	SetErrorMsg(w, action+" failed", err)
	writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
}

// ServeRealmList refreshes the realms from Proxmox and returns the policy. A
// failed discovery leaves the saved policy in place and says so.
func (handler *AdminClusters) ServeRealmList(w http.ResponseWriter, r *http.Request) {
	name, _, ok := handler.realmScope(w, r)
	if !ok {
		return
	}

	client, err := handler.clients.Client(name)
	if err == nil {
		var ended map[string]int

		ended, err = discoverRealms(r.Context(), handler.store, client, name)

		actor, _ := handler.auth.Principal(r)
		auditDiscovery(r.Context(), handler.store, handler.log, actor.Username, clientIP(r, handler.trustedProxyHops), name, ended)
	}

	failed := err != nil
	if failed {
		logctx.FromOr(r.Context(), handler.log).WarnContext(r.Context(), "realm discovery failed", "component", "httpapi", "cluster", name, "error", err)
	}

	handler.writeRealmList(w, r, name, client, failed)
}

func (handler *AdminClusters) writeRealmList(w http.ResponseWriter, r *http.Request, name string, client cluster.Client, failed bool) {
	policy, err := handler.store.RealmPolicy(r.Context(), name)
	if err != nil {
		writeRealmError(w, "read realm policy", err)
		return
	}

	users, vms := handler.realmImpact(r.Context(), name, client)
	result := realmListDTO{MigrationPending: policy.MigrationPending, DiscoveryFailed: failed, Realms: []realmDTO{}}

	for _, realm := range slices.Sorted(maps.Keys(policy.Realms)) {
		state := policy.Realms[realm]

		sessions, err := handler.store.RealmSessions(r.Context(), name, realm)
		if err != nil {
			writeRealmError(w, "count realm sessions", err)
			return
		}

		count := 0
		if vms != nil {
			count = vms[realm]
		} else {
			count = -1
		}

		result.Realms = append(result.Realms, realmDTO{
			Name: realm, Type: state.Type, Enabled: state.Enabled, Unavailable: state.Unavailable,
			Locked: realm == realmPVE, Users: users[realm], Sessions: sessions, VMs: count,
		})
	}

	writeAdminJSON(w, http.StatusOK, result)
}

// realmImpact counts granted users and their VMs per realm. The VM map is nil
// when the cluster cannot be read.
func (handler *AdminClusters) realmImpact(ctx context.Context, name string, client cluster.Client) (map[string]int, map[string]int) {
	users := map[string]int{}
	pools := map[string]string{}

	rows, err := handler.store.ManagedPools(ctx, name)
	if err != nil {
		logctx.FromOr(ctx, handler.log).WarnContext(ctx, "read managed pools failed", "component", "httpapi", "cluster", name, "error", err)
		return users, nil
	}

	for _, row := range rows {
		realm := realmPVE
		if row.SSOUser != "" {
			realm = store.RealmOf(row.SSOUser)
		}

		users[realm]++
		pools[row.Name] = realm
	}

	counts := poolVMCounts(ctx, client)
	if counts == nil {
		return users, nil
	}

	vms := map[string]int{}
	for pool, realm := range pools {
		vms[realm] += counts[pool]
	}

	return users, vms
}

type realmSwitchRequest struct {
	Enabled bool `json:"enabled"`
}

// ServeRealmSwitch turns one realm on or off. Turning it off ends its sessions.
func (handler *AdminClusters) ServeRealmSwitch(w http.ResponseWriter, r *http.Request) {
	name, policy, ok := handler.realmScope(w, r)
	if !ok {
		return
	}

	var request realmSwitchRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "invalid realm request")
		return
	}

	realm := r.PathValue("realm")

	state, known := policy.Realms[realm]
	if !known || state.Unavailable || realm == realmPVE {
		writeAdminError(w, http.StatusConflict, "realm_locked", "this realm cannot be switched")
		return
	}

	ended, err := handler.store.SetRealmEnabled(r.Context(), name, realm, request.Enabled)
	if err != nil {
		writeRealmError(w, "switch realm", err)
		return
	}

	handler.recordAdminAction(r, "admin.clusters.realm_switch", "cluster", name,
		fmt.Sprintf("set realm %s on cluster %s to enabled=%t", realm, name, request.Enabled),
		[]any{map[string]any{auditKeyCluster: name, keyRealm: realm, "from": state.Enabled, "to": request.Enabled, keySessionsEnded: ended[realm]}})
	writeAdminJSON(w, http.StatusOK, map[string]int{keySessionsEnded: ended[realm]})
}
