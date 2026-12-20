//nolint:wsl_v5 // endpoint handlers keep validation and contract mapping adjacent
package httpapi

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pools"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"slices"
	"strings"
)

// AdminPools serves the admin pool list, provisioning, and cascade endpoints.
type AdminPools struct {
	auth             *Auth
	client           cluster.Client
	clients          cluster.ClientProvider
	source           inventory.LookupSource
	projection       *inventory.Projection
	writer           cluster.Writer
	audit            vm.AuditRecorder
	refresher        vm.IndexRefresher
	store            *store.Store
	policy           *policy.Policy
	log              *slog.Logger
	trustedProxyHops int
}

// AdminPoolsRegistryDeps groups the collaborators NewAdminPoolsWithRegistry
// needs for multi-cluster wiring. Bundling them keeps the parameter count
// under go:S107's ceiling and makes mis-ordering at call sites impossible.
type AdminPoolsRegistryDeps struct {
	Auth       *Auth
	Clients    cluster.ClientProvider
	Source     inventory.LookupSource
	Projection *inventory.Projection
	Writer     cluster.Writer
	Audit      vm.AuditRecorder
	Refresher  vm.IndexRefresher
	Store      *store.Store
	Policy     *policy.Policy
	Log        *slog.Logger
}

// NewAdminPoolsWithRegistry creates the handler with per-request client and
// projection resolution, keyed on the ?cluster= query parameter every
// endpoint here already reads - without this, an admin managing pools on a
// non-default cluster would silently operate against the default cluster's
// Proxmox API instead.
func NewAdminPoolsWithRegistry(deps AdminPoolsRegistryDeps) *AdminPools {
	return &AdminPools{auth: deps.Auth, clients: deps.Clients, source: deps.Source, projection: deps.Projection, writer: deps.Writer, audit: deps.Audit, refresher: deps.Refresher, store: deps.Store, policy: deps.Policy, log: deps.Log}
}

// clientFor resolves the cluster.Client for clusterName, falling back to the
// single bound client when clients is nil (legacy single-cluster ctor). When
// clusterName is empty and a multi-cluster registry is bound, the first
// available cluster is used (preserves the omitted-?cluster= behavior the
// admin pools tests rely on).
func (h *AdminPools) clientFor(clusterName string) (cluster.Client, error) {
	if h.clients == nil {
		if h.client == nil {
			return nil, cluster.ErrClusterNotFound
		}

		return h.client, nil
	}

	if clusterName == "" {
		names := h.clients.List()
		if len(names) == 0 {
			return nil, cluster.ErrClusterNotFound
		}
		clusterName = names[0]
	}

	return h.clients.Client(clusterName)
}

func (h *AdminPools) refresherFor(clusterName string) (vm.IndexRefresher, error) {
	if registry, ok := h.source.(*inventory.Registry); ok {
		return registry.Worker(clusterName)
	}
	return h.refresher, nil
}

// projectionFor resolves the inventory.Projection for clusterName, falling
// back to the single bound projection when source is nil. When clusterName
// is empty and a multi-cluster registry is bound, the first available
// cluster's projection is used.
func (h *AdminPools) projectionFor(clusterName string) (*inventory.Projection, error) {
	registry, ok := h.source.(*inventory.Registry)
	if !ok {
		return h.projection, nil
	}

	if clusterName == "" {
		names := h.clients.List()
		if len(names) == 0 {
			return nil, cluster.ErrClusterNotFound
		}
		clusterName = names[0]
	}

	return registry.Projection(clusterName)
}

// resolveClusterName resolves the effective cluster name from the request's
// ?cluster= query parameter, falling back to the first available cluster
// when it is empty. Returns the resolved name (never empty on success).
func (h *AdminPools) resolveClusterName(r *http.Request) (string, error) {
	clusterName := queryCluster(r)
	if clusterName != "" {
		return clusterName, nil
	}
	if h.clients == nil {
		return "", nil
	}
	names := h.clients.List()
	if len(names) == 0 {
		return "", cluster.ErrClusterNotFound
	}
	return names[0], nil
}

// ServeList handles GET /api/v1/admin/pools.
func (h *AdminPools) ServeList(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminActor(w, r); !ok {
		return
	}
	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	projection, err := h.projectionFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	rows, err := pools.ListWithManaged(r.Context(), client, projection, h.store, clusterName, r.URL.Query().Get("search"))
	if err != nil {
		SetErrorMsg(w, "admin pool list failed", err)
		writeAdminError(w, http.StatusBadGateway, "cluster_unreachable", "failed to list pools")
		return
	}
	writeAdminJSON(w, http.StatusOK, poolSummaries(rows))
}

// ServeDetail handles GET /api/v1/admin/pools/{name}.
func (h *AdminPools) ServeDetail(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminActor(w, r); !ok {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_pool_name", msgInvalidPoolName)
		return
	}
	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	projection, err := h.projectionFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	detail, err := pools.Detail(r.Context(), client, projection, h.store, clusterName, name)
	if errors.Is(err, pools.ErrNotFound) {
		writeAdminError(w, http.StatusNotFound, "not_found", fmt.Sprintf(msgPoolNotFound, name))
		return
	}
	if err != nil {
		SetErrorMsg(w, "admin pool detail failed for "+name, err)
		writeAdminError(w, http.StatusBadGateway, "cluster_unreachable", "failed to load pool")
		return
	}
	quota, err := h.policy.Quota(r.Context(), clusterName, auth.Identity{Pool: name})
	if err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "admin pool quota failed", "component", "httpapi", "pool", name, "error", err)
		quota = policy.Quota{Used: len(detail.Members)}
	}
	disabled := false
	if detail.Username != "" {
		if disabled, err = h.store.IsUserDisabled(r.Context(), clusterName, detail.Username); err != nil {
			logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "admin pool disabled lookup failed", "component", "httpapi", "pool", name, "error", err)
		}
	}
	writeAdminJSON(w, http.StatusOK, poolDetailDTO{
		Disabled:  disabled,
		Name:      detail.Name,
		Username:  detail.Username,
		Comment:   detail.Comment,
		Cluster:   clusterName,
		Managed:   detail.Managed,
		SSO:       detail.SSO,
		CreatedAt: detail.CreatedAt,
		Quota:     poolQuotaDTO{Used: quota.Used, Allowed: quota.Allowed},
		VMs:       poolMembers(detail.Members),
		Activity:  h.poolActivity(r, clusterName, name, detail.Username),
	})
}

// poolActivityLimit caps the merged recent-activity feed on the pool detail
// page; the full audit view lives on /admin/settings.
const poolActivityLimit = 10

// poolActivity merges the pool user's own actions (including SSO) with
// admin actions targeting the pool into one most-recent-first feed. Query
// failures degrade to whatever the other query returned - activity is
// informational and must not fail the detail page.
func (h *AdminPools) poolActivity(r *http.Request, clusterName, name, username string) []auditEntryDTO {
	entries := map[int64]store.AuditEntry{}
	if h.store == nil {
		return []auditEntryDTO{}
	}
	for _, filter := range []store.AuditFilter{
		{Cluster: clusterName, Actor: username, Page: 1, PageSize: poolActivityLimit},
		{TargetType: "pool", TargetID: name, Page: 1, PageSize: poolActivityLimit},
	} {
		page, err := h.store.ListAuditLog(r.Context(), filter)
		if err != nil {
			logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "pool activity query failed", "component", "httpapi", "pool", name, "error", err)
			continue
		}
		for _, entry := range page.Items {
			entries[entry.ID] = entry
		}
	}
	sorted := slices.SortedFunc(maps.Values(entries), func(a, b store.AuditEntry) int {
		if order := b.Timestamp.Compare(a.Timestamp); order != 0 {
			return order
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if len(sorted) > poolActivityLimit {
		sorted = sorted[:poolActivityLimit]
	}
	out := make([]auditEntryDTO, len(sorted))
	for i, entry := range sorted {
		out[i] = toAuditEntryDTO(entry)
	}
	return out
}

// ServeCreate handles POST /api/v1/admin/pools.
func (h *AdminPools) ServeCreate(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.adminActor(w, r)
	if !ok {
		return
	}
	var request createPoolRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}
	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	var creds pools.GeneratedCredentials
	if request.Username != "" || request.Register {
		if request.Name != "" || request.Comment != "" {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
			return
		}
		creds, err = pools.Link(r.Context(), client, h.store, clusterName, request.Username, request.Register)
		if err != nil {
			h.recordAdminAction(r, "admin.pools.link_failed", "pool", clusterName, "failed to grant pool access", []any{map[string]any{auditKeyCluster: clusterName, auditKeyUsername: request.Username}})
		}
	} else {
		creds, err = pools.CreateManaged(r.Context(), actor, client, h.store, clusterName, request.Name, request.Comment)
	}
	if err != nil {
		h.writeCreateError(w, err)
		return
	}

	h.recordAdminAction(r, "admin.pools.create", "pool", creds.PoolName,
		fmt.Sprintf("created managed pool %s on cluster %s", creds.PoolName, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: creds.PoolName, auditKeyUsername: creds.Username, "comment": creds.Comment, "managed": true}})
	writeAdminJSON(w, http.StatusCreated, createPoolResponse{
		Name:     creds.PoolName,
		Username: creds.Username,
		Password: creds.Password,
		Comment:  creds.Comment,
		Managed:  true,
	})
}

// ServeUpdate handles PATCH /api/v1/admin/pools/{name}: edits the pool comment.
func (h *AdminPools) ServeUpdate(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminActor(w, r); !ok {
		return
	}
	name := r.PathValue("name")
	var request updatePoolRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}
	comment := strings.TrimSpace(request.Comment)
	if len(comment) > maxPoolCommentLength || strings.ContainsAny(comment, "\r\n") {
		writeAdminError(w, http.StatusBadRequest, "invalid_comment", "comment must be a single line of at most 255 characters")
		return
	}
	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	err = client.UpdatePoolComment(r.Context(), name, comment)
	if errors.Is(err, cluster.ErrNotFound) {
		writeAdminError(w, http.StatusNotFound, "not_found", fmt.Sprintf(msgPoolNotFound, name))
		return
	}
	if err != nil {
		SetErrorMsg(w, "admin pool update failed for "+name, err)
		writeAdminError(w, http.StatusBadGateway, "update_failed", "pool update failed")
		return
	}
	h.recordAdminAction(r, "admin.pools.update", "pool", name,
		fmt.Sprintf("updated comment of pool %s on cluster %s", name, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: name, "comment": comment}})
	writeAdminJSON(w, http.StatusOK, updatePoolRequest{Comment: comment})
}

// ServeResetPassword handles PUT /api/v1/admin/pools/{name}/password: rotates
// the managed pool user's sign-in credential. An empty request password means
// the server generates one; either way the new secret is returned once and
// never stored. The call also repairs drift - a pool user deleted directly in
// Proxmox is recreated with its ACL re-granted.
func (h *AdminPools) ServeResetPassword(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.adminActor(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_pool_name", msgInvalidPoolName)
		return
	}
	var request resetPoolPasswordRequest
	if err := decodeJSON(w, r, &request); err != nil && !errors.Is(err, io.EOF) {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}
	if request.Password != "" {
		if err := validatePassword(request.Password); err != nil {
			writeAdminError(w, http.StatusBadRequest, "weak_password", err.Error())
			return
		}
	}
	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	creds, err := pools.ResetManagedPassword(r.Context(), actor, client, h.store, clusterName, name, request.Password)
	if err != nil {
		h.writeResetPasswordError(w, name, err)
		return
	}
	// A reset often answers a leaked secret: open sessions must not outlive it.
	if err := h.store.DeleteAccountSessions(r.Context(), clusterName, creds.Username); err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "pool user session revocation failed", "component", "httpapi", "cluster", clusterName, "user", creds.Username, "error", err)
	}
	h.recordAdminAction(r, "admin.pools.password_reset", "pool", name,
		fmt.Sprintf("reset sign-in password of pool %s on cluster %s", name, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: name, auditKeyUsername: creds.Username}})
	writeAdminJSON(w, http.StatusOK, resetPoolPasswordResponse{Username: creds.Username, Password: creds.Password})
}

// writeResetPasswordError maps the reset domain errors onto the shared admin
// error vocabulary.
func (h *AdminPools) writeResetPasswordError(w http.ResponseWriter, name string, err error) {
	switch {
	case errors.Is(err, pools.ErrForbidden):
		writeAdminError(w, http.StatusForbidden, "forbidden", msgAdminOnly)
	case errors.Is(err, pools.ErrNotFound):
		writeAdminError(w, http.StatusNotFound, "not_found", fmt.Sprintf(msgPoolNotFound, name))
	case errors.Is(err, pools.ErrNotManaged):
		writeAdminError(w, http.StatusConflict, "not_managed", fmt.Sprintf("pool %q is not managed by PVMSS", name))
	case errors.Is(err, pools.ErrSSOPool):
		writeAdminError(w, http.StatusConflict, "sso_pool", fmt.Sprintf("pool %q belongs to a linked user whose password is managed outside PVMSS", name))
	default:
		// Cluster-side failures arrive wrapped as ProvisionError and map to a
		// bad gateway; anything else (store read, password generation) is a
		// local fault and stays an internal error.
		if provisioningErr, ok := errors.AsType[*pools.ProvisionError](err); ok {
			SetErrorMsg(w, "admin pool password reset step "+provisioningErr.Step+" failed", provisioningErr.Err)
			writeAdminError(w, http.StatusBadGateway, "reset_failed", "pool password reset failed")
			return
		}
		SetErrorMsg(w, "admin pool password reset failed for "+name, err)
		writeAdminError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
	}
}

// ServeDelete handles DELETE /api/v1/admin/pools/{name}.
func (h *AdminPools) ServeDelete(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.adminActor(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeAdminError(w, http.StatusBadRequest, "invalid_pool_name", msgInvalidPoolName)
		return
	}
	clusterName, err := h.resolveClusterName(r)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	projection, err := h.projectionFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	writer, err := resolveCapability(h.clients, h.writer, clusterName, "Writer")
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	refresher, err := h.refresherFor(clusterName)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	result, err := pools.Delete(r.Context(), pools.CascadeDeps{Actor: actor, Client: client, Projection: projection, ClusterName: clusterName, Writer: writer, Audit: h.audit, Refresher: refresher, Managed: h.store}, name)
	if errors.Is(err, pools.ErrNotFound) {
		writeAdminError(w, http.StatusNotFound, "not_found", fmt.Sprintf(msgPoolNotFound, name))
		return
	}
	if errors.Is(err, pools.ErrForbidden) {
		writeAdminError(w, http.StatusForbidden, "forbidden", msgAdminOnly)
		return
	}
	if errors.Is(err, pools.ErrMembersRemain) {
		writeAdminError(w, http.StatusConflict, "members_remain", err.Error())
		return
	}
	if errors.Is(err, pools.ErrNotManaged) {
		writeAdminError(w, http.StatusConflict, "not_managed", fmt.Sprintf("pool %q is not managed by PVMSS", name))
		return
	}
	if err != nil {
		SetErrorMsg(w, "admin pool deletion failed for "+name, err)
		writeAdminError(w, http.StatusBadGateway, "deletion_failed", "pool deletion failed")
		return
	}
	h.revokePoolUserSessions(r, clusterName, result)
	h.recordAdminAction(r, "admin.pools.delete", "pool", name,
		fmt.Sprintf("deleted managed pool %s on cluster %s", name, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: name, "status": result.Status, "userDeleted": result.UserDeleted}})
	writeAdminJSON(w, http.StatusOK, deletePoolResponse{Status: result.Status, UserDeleted: result.UserDeleted, UserRetained: result.UserRetained})
}

// Pool ownership ends even when the external account is retained.
func (h *AdminPools) revokePoolUserSessions(r *http.Request, clusterName string, result pools.DeleteResult) {
	if err := h.store.DeleteAccountSessions(r.Context(), clusterName, result.Username); err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "pool user session revocation failed", "component", "httpapi", "cluster", clusterName, "user", result.Username, "error", err)
	}
}

// deletePoolResponse is the stable JSON contract for DELETE /api/v1/admin/pools/{name}.
type deletePoolResponse struct {
	Status       string `json:"status"`
	UserDeleted  bool   `json:"userDeleted"`
	UserRetained bool   `json:"userRetained,omitempty"`
}

type createPoolRequest struct {
	Username string `json:"username"`
	Register bool   `json:"register"`
	Name     string `json:"name"`
	Comment  string `json:"comment"`
}

// maxPoolCommentLength bounds the single-line pool comment sent to Proxmox.
const maxPoolCommentLength = 255

type updatePoolRequest struct {
	Comment string `json:"comment"`
}

// resetPoolPasswordRequest carries the optional admin-supplied password; an
// empty value asks the server to generate one.
type resetPoolPasswordRequest struct {
	Password string `json:"password"`
}

// resetPoolPasswordResponse is the one-time credential payload: the rotated
// password is returned in the response body only, never persisted.
type resetPoolPasswordResponse struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type createPoolResponse struct {
	Name     string `json:"name"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	Comment  string `json:"comment"`
	Managed  bool   `json:"managed"`
}

// poolDetailDTO is the stable JSON contract for GET /api/v1/admin/pools/{name}.
type poolDetailDTO struct {
	Name      string          `json:"name"`
	Username  string          `json:"username"`
	Comment   string          `json:"comment"`
	Cluster   string          `json:"cluster"`
	Managed   bool            `json:"managed"`
	SSO       bool            `json:"sso"`
	Disabled  bool            `json:"disabled"`
	CreatedAt string          `json:"createdAt,omitempty"`
	Quota     poolQuotaDTO    `json:"quota"`
	VMs       []poolMemberDTO `json:"vms"`
	Activity  []auditEntryDTO `json:"activity"`
}

type poolQuotaDTO struct {
	Used    int `json:"used"`
	Allowed int `json:"allowed"`
}

// poolMemberDTO is one member VM of the pool, with the fields the detail
// page's table shows.
type poolMemberDTO struct {
	VMID          int      `json:"vmid"`
	Name          string   `json:"name"`
	Node          string   `json:"node"`
	Status        string   `json:"status"`
	UptimeSeconds int64    `json:"uptimeSeconds"`
	CPUCores      int      `json:"cpuCores"`
	MemoryBytes   int64    `json:"memoryBytes"`
	DiskBytes     int64    `json:"diskBytes"`
	IPAddresses   []string `json:"ipAddresses"`
}

func poolMembers(members []cluster.VM) []poolMemberDTO {
	out := make([]poolMemberDTO, len(members))
	for i, machine := range members {
		ips := []string{}
		for _, iface := range machine.NetworkInterfaces {
			ips = append(ips, iface.IPAddresses...)
		}
		out[i] = poolMemberDTO{
			VMID:          machine.VMID,
			Name:          machine.Name,
			Node:          machine.Node,
			Status:        string(machine.Status),
			UptimeSeconds: int64(machine.Uptime.Seconds()),
			CPUCores:      machine.CPUCores,
			MemoryBytes:   machine.MemoryTotal,
			DiskBytes:     machine.DiskTotal,
			IPAddresses:   ips,
		}
	}
	return out
}

type poolSummary struct {
	LinkedUser string `json:"linkedUser,omitempty"`
	Name       string `json:"name"`
	Comment    string `json:"comment"`
	Total      int    `json:"total"`
	Running    int    `json:"running"`
	Stopped    int    `json:"stopped"`
	Managed    bool   `json:"managed"`
}

type poolSummaryList []poolSummary

func poolSummaries(rows []pools.PoolSummary) poolSummaryList {
	result := make(poolSummaryList, len(rows))
	for index, row := range rows {
		result[index] = poolSummary{LinkedUser: row.LinkedUser, Name: row.Name, Comment: row.Comment, Total: row.Total, Running: row.Running, Stopped: row.Stopped, Managed: row.Managed}
	}
	return result
}

func (h *AdminPools) adminActor(w http.ResponseWriter, r *http.Request) (auth.Identity, bool) {
	actor, err := h.auth.Principal(r)
	if err != nil {
		writeAdminError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return auth.Identity{}, false
	}
	if !actor.IsAdmin {
		writeAdminError(w, http.StatusForbidden, "forbidden", msgAdminOnly)
		return auth.Identity{}, false
	}
	return actor, true
}

// SetTrustedProxyHops configures how many X-Forwarded-For hops to trust for
// client IP extraction used in audit log entries.
func (h *AdminPools) SetTrustedProxyHops(n int) {
	h.trustedProxyHops = n
}

func (h *AdminPools) recordAdminAction(r *http.Request, action, targetType, targetID, summary string, changes []any) {
	actor, _ := h.auth.Principal(r)
	if err := h.store.RecordAdminAction(r.Context(), actor.Username, action, targetType, targetID, detailJSON(summary, changes), clientIP(r, h.trustedProxyHops)); err != nil {
		logctx.FromOr(r.Context(), h.log).WarnContext(r.Context(), "failed to record admin action", "component", "httpapi", "action", action, "error", err)
	}
}

func (h *AdminPools) writeCreateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pools.ErrAccount):
		writeAdminError(w, http.StatusBadRequest, "invalid_account", "invalid or unavailable realm account")
	case errors.Is(err, pools.ErrInvalidName):
		writeAdminError(w, http.StatusBadRequest, "invalid_pool_name", msgInvalidPoolName)
	case errors.Is(err, pools.ErrAlreadyExists):
		writeAdminError(w, http.StatusConflict, "duplicate_pool", err.Error())
	case errors.Is(err, pools.ErrForbidden):
		writeAdminError(w, http.StatusForbidden, "forbidden", msgAdminOnly)
	default:
		if provisioningErr, ok := errors.AsType[*pools.ProvisionError](err); ok {
			SetErrorMsg(w, "admin pool provisioning step "+provisioningErr.Step+" failed", provisioningErr.Err)
		} else {
			SetErrorMsg(w, "admin pool provisioning failed", err)
		}
		writeAdminError(w, http.StatusBadGateway, "provisioning_failed", "pool provisioning failed")
	}
}

// ServeCandidates returns realm choices or eligible users for one cluster.
func (h *AdminPools) ServeCandidates(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminActor(w, r); !ok {
		return
	}
	key := queryCluster(r)
	client, err := h.clientFor(key)
	if err != nil || key == "" {
		writeAdminError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return
	}
	d, ok := client.(cluster.Directory)
	if !ok {
		writeAdminError(w, http.StatusServiceUnavailable, "directory_unavailable", "account directory unavailable")
		return
	}
	realms, err := d.Realms(r.Context())
	if err != nil {
		h.writeCreateError(w, err)
		return
	}
	policy, err := h.store.RealmPolicy(r.Context(), key)
	if err != nil {
		h.writeCreateError(w, err)
		return
	}
	maps.DeleteFunc(realms, func(name, _ string) bool { return !policy.Allows(name) })
	realm := r.URL.Query().Get("realm")
	if realm == "" {
		writeAdminJSON(w, http.StatusOK, realms)
		return
	}
	if _, ok := realms[realm]; !ok {
		h.writeCreateError(w, pools.ErrAccount)
		return
	}
	ids, err := pools.Candidates(r.Context(), client, d, h.store, key, realm)
	if err != nil {
		h.writeCreateError(w, err)
		return
	}
	writeAdminJSON(w, http.StatusOK, ids)
}
