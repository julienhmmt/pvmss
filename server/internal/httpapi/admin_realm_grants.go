package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
)

const (
	grantApproved     = "approved"
	grantPending      = "pending"
	grantOrphaned     = "orphaned"
	grantDisabled     = "account_disabled"
	grantUnverifiable = "unverifiable"
)

type realmGrantDTO struct {
	Pool     string `json:"pool"`
	Username string `json:"username"`
	// VMs is -1 when the cluster could not be read.
	VMs       int    `json:"vms"`
	GrantedAt string `json:"grantedAt"`
	Status    string `json:"status"`
}

// ServeRealmReview suspends every grant of one realm until each is approved.
func (handler *AdminClusters) ServeRealmReview(w http.ResponseWriter, r *http.Request) {
	name, policy, ok := handler.realmScope(w, r)
	if !ok {
		return
	}

	realm := r.PathValue("realm")
	if _, known := policy.Realms[realm]; !known || realm == realmPVE {
		writeAPIError(w, http.StatusConflict, "realm_locked", "this realm cannot be reviewed")
		return
	}

	ended, err := handler.store.RequireRealmReview(r.Context(), name, realm)
	if err != nil {
		writeRealmError(w, "require realm review", err)
		return
	}

	handler.auth.recordAdminAction(r, handler.store, "admin.clusters.realm_review", "cluster", name,
		fmt.Sprintf("required revalidation of realm %s on cluster %s", realm, name),
		[]any{map[string]any{auditKeyCluster: name, keyRealm: realm, keySessionsEnded: ended[realm]}})
	writeJSON(w, http.StatusOK, map[string]int{keySessionsEnded: ended[realm]})
}

// accounts reads the Proxmox accounts of one cluster.
func (handler *AdminClusters) accounts(ctx context.Context, name string) (cluster.Client, map[string]bool, error) {
	client, err := handler.clients.Client(name)
	if err != nil {
		return nil, nil, err
	}

	directory, ok := client.(cluster.Directory)
	if !ok {
		return client, nil, cluster.ErrNotImplemented
	}

	accounts, err := directory.Accounts(ctx)

	return client, accounts, err
}

// grantStatus puts the account state first: an orphan stays visible even when
// its grant needs no review. A failed lookup is not evidence of deletion.
func grantStatus(row store.ManagedPool, generation int, accounts map[string]bool, lookup error) string {
	enabled, found := accounts[row.SSOUser]

	switch {
	case lookup != nil:
		return grantUnverifiable
	case !found:
		return grantOrphaned
	case !enabled:
		return grantDisabled
	case row.ApprovedGeneration < generation:
		return grantPending
	default:
		return grantApproved
	}
}

// realmGrants returns the grants held by accounts of one realm.
func (handler *AdminClusters) realmGrants(ctx context.Context, name, realm string) ([]store.ManagedPool, error) {
	rows, err := handler.store.ManagedPools(ctx, name)
	if err != nil {
		return nil, err
	}

	grants := []store.ManagedPool{}

	for _, row := range rows {
		if row.SSOUser != "" && store.RealmOf(row.SSOUser) == realm {
			grants = append(grants, row)
		}
	}

	return grants, nil
}

// ServeRealmGrants lists one realm's grants with their validation status.
func (handler *AdminClusters) ServeRealmGrants(w http.ResponseWriter, r *http.Request) {
	name, policy, ok := handler.realmScope(w, r)
	if !ok {
		return
	}

	realm := r.PathValue("realm")

	grants, err := handler.realmGrants(r.Context(), name, realm)
	if err != nil {
		writeRealmError(w, "read realm grants", err)
		return
	}

	client, accounts, lookup := handler.accounts(r.Context(), name)
	counts := poolVMCounts(r.Context(), client)
	result := make([]realmGrantDTO, 0, len(grants))

	for _, row := range grants {
		vms := -1
		if counts != nil {
			vms = counts[row.Name]
		}

		result = append(result, realmGrantDTO{
			Pool: row.Name, Username: row.SSOUser, VMs: vms, GrantedAt: row.CreatedAt,
			Status: grantStatus(row, policy.Realms[realm].ReviewGeneration, accounts, lookup),
		})
	}

	writeJSON(w, http.StatusOK, result)
}

type grantApprovalRequest struct {
	ConfirmOwnership bool `json:"confirmOwnership"`
}

// ServeRealmApprove restores one grant after its owner was confirmed. There is
// deliberately no bulk form.
func (handler *AdminClusters) ServeRealmApprove(w http.ResponseWriter, r *http.Request) {
	name, policy, ok := handler.realmScope(w, r)
	if !ok {
		return
	}

	var request grantApprovalRequest
	if err := decodeJSON(w, r, &request); err != nil || !request.ConfirmOwnership {
		writeAPIError(w, http.StatusBadRequest, "ownership_unconfirmed", "confirm that the account owns this pool")
		return
	}

	realm, pool := r.PathValue("realm"), r.PathValue("pool")
	if !policy.Allows(realm) {
		writeAPIError(w, http.StatusConflict, "realm_disabled", "enable the realm first")
		return
	}

	grants, err := handler.realmGrants(r.Context(), name, realm)
	if err != nil {
		writeRealmError(w, "read realm grants", err)
		return
	}

	var grant *store.ManagedPool

	for i := range grants {
		if grants[i].Name == pool {
			grant = &grants[i]
		}
	}

	if grant == nil {
		writeAPIError(w, http.StatusNotFound, "grant_not_found", "no such grant in this realm")
		return
	}

	handler.approveGrant(w, r, name, realm, *grant, policy.Realms[realm].ReviewGeneration)
}

func (handler *AdminClusters) approveGrant(w http.ResponseWriter, r *http.Request, name, realm string, grant store.ManagedPool, generation int) {
	_, accounts, lookup := handler.accounts(r.Context(), name)

	switch status := grantStatus(grant, generation, accounts, lookup); status {
	case grantUnverifiable:
		SetErrorMsg(w, "verify grant account failed", lookup)
		writeAPIError(w, http.StatusServiceUnavailable, "verification_unavailable", "the account cannot be verified right now")
	case grantOrphaned, grantDisabled:
		writeAPIError(w, http.StatusConflict, status, "the Proxmox account is missing or disabled")
	default:
		if err := handler.store.ApproveGrant(r.Context(), name, grant.Name, generation); err != nil {
			writeRealmError(w, "approve grant", err)
			return
		}

		handler.auth.recordAdminAction(r, handler.store, "admin.clusters.grant_approve", "pool", grant.Name,
			fmt.Sprintf("approved grant of pool %s to %s on cluster %s", grant.Name, grant.SSOUser, name),
			[]any{map[string]any{auditKeyCluster: name, keyRealm: realm, "user": grant.SSOUser}})
		w.WriteHeader(http.StatusNoContent)
	}
}

// poolVMCounts is nil when the cluster cannot be read.
func poolVMCounts(ctx context.Context, client cluster.Client) map[string]int {
	if client == nil {
		return nil
	}

	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return nil
	}

	counts := map[string]int{}
	for _, vm := range snapshot.VMs {
		counts[vm.Pool]++
	}

	return counts
}
