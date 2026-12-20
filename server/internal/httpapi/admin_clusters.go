//nolint:wsl_v5 // admin endpoint handlers keep validation and response mapping adjacent
package httpapi

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"regexp"
	"slices"
	"time"
)

// AdminClusters serves runtime cluster administration and connection tests.
type runtimeClusterRegistry interface {
	cluster.ClientProvider
	Add(context.Context, store.ClusterRow) error
	Update(context.Context, store.ClusterRow) error
	Remove(string)
	NewClient(context.Context, store.ClusterRow) (cluster.Client, error)
}

// AdminClusters exposes runtime cluster administration endpoints.
type AdminClusters struct {
	auth             *Auth
	store            *store.Store
	clients          runtimeClusterRegistry
	inventories      *inventory.Registry
	log              *slog.Logger
	trustedProxyHops int
}

// NewAdminClusters creates the admin cluster handler.
func NewAdminClusters(authHandler *Auth, st *store.Store, clients runtimeClusterRegistry, inventories *inventory.Registry, log *slog.Logger) *AdminClusters {
	return &AdminClusters{auth: authHandler, store: st, clients: clients, inventories: inventories, log: log}
}

type adminClusterDTO struct {
	Name                  string  `json:"name"`
	DisplayName           string  `json:"displayName"`
	RequireTOTP           bool    `json:"requireTotp"`
	OIDCRealm             string  `json:"oidcRealm"`
	URL                   string  `json:"url"`
	TLSInsecureSkipVerify bool    `json:"tlsInsecureSkipVerify"`
	TokenID               string  `json:"tokenId"`
	TokenSet              bool    `json:"tokenSet"`
	RemovedAt             *string `json:"removedAt"`
	LastTestStatus        *string `json:"lastTestStatus"`
	LastTestAt            *string `json:"lastTestAt"`
	LastTestMessage       *string `json:"lastTestMessage"`
	ProxmoxVersion        *string `json:"proxmoxVersion"`
	NodeCount             int     `json:"nodeCount"`
	VMCount               int     `json:"vmCount"`
	TLS                   tlsDTO  `json:"tls"`
	VMCreationEnabled     bool    `json:"vmCreationEnabled"`
}

// Allow three 64 KiB PEM fields plus JSON escaping and connection settings.
const maxClusterRequestBytes = 256 << 10

type createClusterRequest struct {
	Name                  string      `json:"name"`
	DisplayName           string      `json:"displayName"`
	RequireTOTP           bool        `json:"requireTotp"`
	OIDCRealm             string      `json:"oidcRealm"`
	URL                   string      `json:"url"`
	TLSInsecureSkipVerify bool        `json:"tlsInsecureSkipVerify"`
	TokenID               string      `json:"tokenId"`
	TokenSecret           string      `json:"tokenSecret"`
	TLS                   *tlsRequest `json:"tls"`
}

type updateClusterRequest struct {
	DisplayName           string      `json:"displayName"`
	RequireTOTP           *bool       `json:"requireTotp"`
	OIDCRealm             string      `json:"oidcRealm"`
	URL                   string      `json:"url"`
	TLSInsecureSkipVerify bool        `json:"tlsInsecureSkipVerify"`
	TokenID               string      `json:"tokenId"`
	TokenSecret           string      `json:"tokenSecret"`
	TLS                   *tlsRequest `json:"tls"`
}

// renameClusterRequest carries the new cluster id; the old id is the route
// parameter, mirroring how updates take the name from the path.
type renameClusterRequest struct {
	NewName string `json:"newName"`
}

// probeClusterResponse mirrors testClusterResponse for a not-yet-saved
// connection, plus the discovered name the wizard suggests back to the admin.
type probeClusterResponse struct {
	Status         string `json:"status"`
	ClusterName    string `json:"clusterName,omitempty"`
	Message        string `json:"message,omitempty"`
	TLSStatus      string `json:"tlsStatus"`
	ProxmoxVersion string `json:"proxmoxVersion,omitempty"`
	NodeCount      int    `json:"nodeCount,omitempty"`
	VMCount        int    `json:"vmCount,omitempty"`
	TestedAt       string `json:"testedAt"`
}

type testClusterResponse struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	// TLSStatus is "verified", "skipped" (verification disabled), "failed"
	// (certificate rejected) or "unknown" (no TLS handshake completed).
	TLSStatus      string `json:"tlsStatus"`
	ProxmoxVersion string `json:"proxmoxVersion,omitempty"`
	NodeCount      int    `json:"nodeCount,omitempty"`
	VMCount        int    `json:"vmCount,omitempty"`
	TestedAt       string `json:"testedAt"`
	// Entry is the history row this test appended.
	Entry *clusterTestEntry `json:"entry,omitempty"`
}

// ServeList handles GET /api/v1/admin/clusters.
func (handler *AdminClusters) ServeList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAdminError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	rows, err := handler.store.ListClusters(r.Context())
	if err != nil {
		handler.writeFailure(w, err)
		return
	}
	result := make([]adminClusterDTO, 0, len(rows))
	for _, row := range rows {
		result = append(result, handler.clusterDTO(row))
	}
	writeAdminJSON(w, http.StatusOK, result)
}

// clusterInventoryDTO is the per-cluster slice of the dashboard: the nodes,
// datastores and alerts of one cluster's index, so the detail page needs no
// fleet-wide request. Nodes lists every indexed node, including those hosting
// no VM - unlike the dashboard, which only lists VM-hosting nodes.
type clusterInventoryDTO struct {
	Stale          bool                  `json:"stale"`
	RefreshedAt    string                `json:"refreshedAt,omitempty"`
	Nodes          []nodeSummaryDTO      `json:"nodes"`
	Storages       []dashboardStorageDTO `json:"storages"`
	Alerts         []dashboardAlertDTO   `json:"alerts"`
	VMCount        int                   `json:"vmCount"`
	VMStatusCounts vmStatusCountsDTO     `json:"vmStatusCounts"`
}

// adminClusterDetailDTO is adminClusterDTO plus the cluster's inventory
// section, so the detail page needs a single request.
type adminClusterDetailDTO struct {
	adminClusterDTO
	Inventory clusterInventoryDTO `json:"inventory"`
}

// ServeClusterDetail handles GET /api/v1/admin/clusters/{name}. The store row
// and the in-memory index answer everything - no Proxmox call is made, the
// same read/write separation the dashboard documents.
func (handler *AdminClusters) ServeClusterDetail(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	row, err := handler.store.GetCluster(r.Context(), name)
	if err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	writeAdminJSON(w, http.StatusOK, adminClusterDetailDTO{
		adminClusterDTO: handler.clusterDTO(row),
		Inventory:       handler.clusterInventory(r.Context(), row),
	})
}

// clusterInventory folds the cluster's index into the detail payload. A
// missing or stale index reports stale plus the same cluster_unreachable
// alert the dashboard synthesizes; the store-backed alerts (pending quota
// requests, failed snapshot schedules) still apply, so they are included
// either way.
func (handler *AdminClusters) clusterInventory(ctx context.Context, row store.ClusterRow) clusterInventoryDTO {
	name := row.Name
	label := cmp.Or(row.DisplayName, name)

	inv := clusterInventoryDTO{
		Nodes:    []nodeSummaryDTO{},
		Storages: []dashboardStorageDTO{},
		Alerts:   []dashboardAlertDTO{},
	}

	var idx *inventory.Index
	fresh := false
	if handler.inventories != nil {
		idx, _ = handler.inventories.Index(name)
		fresh = handler.inventories.IsIndexFresh(name)
	}

	inv.Stale = !fresh

	if idx == nil || !fresh {
		inv.Alerts = append(inv.Alerts, dashboardAlertDTO{Kind: "cluster_unreachable", Severity: alertCritical, Cluster: label, ClusterKey: name})
	}

	if idx != nil {
		if !idx.RefreshedAt.IsZero() {
			inv.RefreshedAt = idx.RefreshedAt.UTC().Format(time.RFC3339)
		}

		scratch := dashboardDTO{Alerts: []dashboardAlertDTO{}, Storages: []dashboardStorageDTO{}}
		foldClusterIntoDashboard(ctx, handler.store, handler.log, &scratch, name, label, idx)
		inv.Alerts = append(inv.Alerts, scratch.Alerts...)
		inv.Storages = scratch.Storages
		inv.VMCount = scratch.VMCount
		inv.VMStatusCounts = scratch.VMStatusCounts
		inv.Nodes = clusterInventoryNodes(name, label, idx)
	}

	labels := map[string]string{name: label}
	inv.Alerts = append(inv.Alerts, filterClusterAlerts(quotaRequestAlerts(ctx, handler.store, handler.log, labels), name)...)
	inv.Alerts = append(inv.Alerts, filterClusterAlerts(snapshotScheduleAlerts(ctx, handler.store, handler.log, labels), name)...)
	slices.SortStableFunc(inv.Alerts, compareAlerts)

	return inv
}

// clusterInventoryNodes lists every indexed node with its VM counts, so an
// empty or sick node stays visible on the cluster detail page.
func clusterInventoryNodes(clusterKey, label string, idx *inventory.Index) []nodeSummaryDTO {
	nodes := make([]nodeSummaryDTO, 0, len(idx.Nodes))
	for _, node := range idx.Nodes {
		vms := idx.ByNode[node.Name]
		nodes = append(nodes, nodeSummaryDTO{
			ClusterKey:       clusterKey,
			Cluster:          label,
			Name:             node.Name,
			Status:           string(node.Status),
			VMCount:          len(vms),
			VMRunningCount:   countRunning(vms),
			CPUCores:         node.CPUCores,
			CPUUsage:         node.CPUUsage,
			MemoryTotalBytes: node.MemoryTotal,
			MemoryUsedBytes:  node.MemoryUsed,
		})
	}
	return nodes
}

func filterClusterAlerts(alerts []dashboardAlertDTO, clusterKey string) []dashboardAlertDTO {
	out := make([]dashboardAlertDTO, 0, len(alerts))
	for _, alert := range alerts {
		if alert.ClusterKey == clusterKey {
			out = append(out, alert)
		}
	}
	return out
}

// ServeCreate handles POST /api/v1/admin/clusters.
func (handler *AdminClusters) ServeCreate(w http.ResponseWriter, r *http.Request) {
	var request createClusterRequest
	if err := decodeJSONLimit(w, r, &request, maxClusterRequestBytes); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidClusterRequest)
		return
	}
	if !validOIDCRealm(request.OIDCRealm) {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidOIDCRealm)
		return
	}
	tlsMaterial, err := resolveTLS(store.ClusterTLS{}, request.TLS)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_tls", err.Error())
		return
	}
	if request.RequireTOTP && request.TLSInsecureSkipVerify {
		writeAdminError(w, http.StatusBadRequest, "totp_requires_tls", msgTOTPNeedsTLS)
		return
	}
	row := store.ClusterRow{Name: request.Name, RequireTOTP: request.RequireTOTP, DisplayName: request.DisplayName, URL: request.URL, TLSInsecureSkipVerify: request.TLSInsecureSkipVerify, TokenID: request.TokenID, TokenSecret: request.TokenSecret}
	if err := handler.store.CreateCluster(r.Context(), row); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	if err := handler.store.SetClusterTLS(r.Context(), row.Name, tlsMaterial); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	if err := handler.store.SetClusterOIDCRealm(r.Context(), row.Name, request.OIDCRealm); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	row.TLS = tlsMaterial
	if err := handler.register(r.Context(), row); err != nil {
		handler.writeFailure(w, err)
		return
	}
	handler.awaitFirstRefresh(r.Context(), row.Name)
	created, err := handler.store.GetCluster(r.Context(), row.Name)
	if err != nil {
		handler.writeFailure(w, err)
		return
	}
	handler.recordAdminAction(r, "admin.clusters.create", "cluster", created.Name,
		"created cluster "+created.Name,
		[]any{map[string]any{auditKeyName: created.Name, "url": created.URL, "tlsInsecureSkipVerify": created.TLSInsecureSkipVerify, "tokenId": created.TokenID, "oidcRealm": created.OIDCRealm, "requireTotp": created.RequireTOTP}})
	writeAdminJSON(w, http.StatusCreated, handler.clusterDTO(created))
}

// ServeUpdate handles PUT /api/v1/admin/clusters/:name without accepting a name field.
func (handler *AdminClusters) ServeUpdate(w http.ResponseWriter, r *http.Request) {
	var request updateClusterRequest
	if err := decodeJSONLimit(w, r, &request, maxClusterRequestBytes); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidClusterRequest)
		return
	}
	if !validOIDCRealm(request.OIDCRealm) {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidOIDCRealm)
		return
	}
	name := r.PathValue("name")
	current, err := handler.store.GetCluster(r.Context(), name)
	if err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	tlsMaterial, err := resolveTLS(current.TLS, request.TLS)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_tls", err.Error())
		return
	}
	if !handler.updateIsSafe(w, current, request, tlsMaterial) {
		return
	}
	row := store.ClusterRow{Name: name, URL: request.URL, TLSInsecureSkipVerify: request.TLSInsecureSkipVerify, TokenID: request.TokenID, TokenSecret: request.TokenSecret}
	if err := handler.store.UpdateCluster(r.Context(), row); err != nil {
		if errors.Is(err, store.ErrInvalidClusterName) {
			writeAdminError(w, http.StatusNotFound, "not_found", "cluster not found")
			return
		}
		handler.writeStoreFailure(w, err)
		return
	}
	if err := handler.store.SetClusterTLS(r.Context(), name, tlsMaterial); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	if err := handler.setClusterLabels(r.Context(), name, request.DisplayName, request.OIDCRealm); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	// Re-fetch the stored row so the registry factory receives the decrypted
	// token secret. The HTTP request omits TokenSecret on edit (the field is
	// only required on create), so the in-memory row above has it empty -
	// passing that to replace() would fail with "cluster credentials are
	// required" on the Proxmox factory.
	stored, err := handler.store.GetCluster(r.Context(), name)
	if err != nil {
		handler.writeFailure(w, err)
		return
	}
	if err := handler.replace(r.Context(), stored); err != nil {
		handler.writeFailure(w, err)
		return
	}
	handler.awaitFirstRefresh(r.Context(), name)
	updated, err := handler.applyTOTPPolicy(r.Context(), name, request.RequireTOTP)
	if err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	handler.recordAdminAction(r, "admin.clusters.update", "cluster", name,
		"updated cluster "+name,
		[]any{map[string]any{auditKeyName: name, "url": updated.URL, "tlsInsecureSkipVerify": updated.TLSInsecureSkipVerify, "tokenId": updated.TokenID, "oidcRealm": updated.OIDCRealm, "requireTotp": updated.RequireTOTP}})
	writeAdminJSON(w, http.StatusOK, handler.clusterDTO(updated))
}

// ServeRename handles PUT /api/v1/admin/clusters/:name/rename. The store
// transaction rewrites every cluster-keyed table (sessions and audit_log
// included); the client and inventory registries are then re-keyed so the new
// id resolves immediately.
// Requests that already resolved the old client finish. After the re-key,
// the old id answers
// cluster-not-found; rows written under the old id in the commit-to-rekey
// window stay orphaned; open VNC websockets live until closed; task-tracker
// entries under the old id are lost though the Proxmox task continues.
func (handler *AdminClusters) ServeRename(w http.ResponseWriter, r *http.Request) {
	var request renameClusterRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidClusterRequest)
		return
	}
	name := r.PathValue("name")
	if err := handler.store.RenameCluster(r.Context(), name, request.NewName); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	handler.clients.Remove(name)
	stored, err := handler.store.GetCluster(r.Context(), request.NewName)
	if err != nil {
		handler.writeFailure(w, err)
		return
	}
	if err := handler.register(r.Context(), stored); err != nil {
		handler.writeFailure(w, err)
		return
	}
	if handler.inventories != nil {
		handler.inventories.Remove(name)
	}
	handler.awaitFirstRefresh(r.Context(), request.NewName)
	handler.recordAdminAction(r, "admin.clusters.rename", "cluster", request.NewName,
		"renamed cluster "+name+" to "+request.NewName,
		[]any{map[string]any{"from": name, "to": request.NewName}})
	writeAdminJSON(w, http.StatusOK, handler.clusterDTO(stored))
}

// ServeVMCreation handles PUT /api/v1/admin/clusters/{name}/vm-creation:
// opens or closes VM creation and clone on a cluster for users.
func (handler *AdminClusters) ServeVMCreation(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &request); err != nil || request.Enabled == nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidClusterRequest)
		return
	}
	name := r.PathValue("name")
	if err := handler.store.SetClusterVMCreation(r.Context(), name, *request.Enabled); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	stored, err := handler.store.GetCluster(r.Context(), name)
	if err != nil {
		handler.writeFailure(w, err)
		return
	}
	state := "disabled"
	if *request.Enabled {
		state = "enabled"
	}
	handler.recordAdminAction(r, "admin.clusters.vm_creation", "cluster", name,
		"vm creation "+state+" on cluster "+name,
		[]any{map[string]any{"enabled": *request.Enabled}})
	writeAdminJSON(w, http.StatusOK, handler.clusterDTO(stored))
}

// updateIsSafe applies the guards on a connection change.
func (handler *AdminClusters) updateIsSafe(w http.ResponseWriter, current store.ClusterRow, request updateClusterRequest, newTLS store.ClusterTLS) bool {
	return totpKeepsTLS(w, current, request) && handler.secretKeptSafely(w, current, request, newTLS)
}

// totpKeepsTLS refuses Require TOTP on a link that skips certificate checks.
func totpKeepsTLS(w http.ResponseWriter, current store.ClusterRow, request updateClusterRequest) bool {
	required := current.RequireTOTP
	if request.RequireTOTP != nil {
		required = *request.RequireTOTP
	}
	if required && request.TLSInsecureSkipVerify {
		writeAdminError(w, http.StatusBadRequest, "totp_requires_tls", msgTOTPNeedsTLS)
		return false
	}
	return true
}

// secretKeptSafely refuses an update that keeps the stored token secret while
// changing the endpoint it is sent to: pointing a cluster elsewhere, or
// dropping TLS verification, must re-enter the secret. It writes the error
// response and returns false when the update must stop.
func (handler *AdminClusters) secretKeptSafely(w http.ResponseWriter, current store.ClusterRow, request updateClusterRequest, newTLS store.ClusterTLS) bool {
	if request.TokenSecret != "" {
		return true
	}
	if current.URL != request.URL || current.TLSInsecureSkipVerify != request.TLSInsecureSkipVerify || trustChanged(current.TLS, newTLS) {
		writeAdminError(w, http.StatusBadRequest, "token_secret_required", "re-enter the token secret to change the url or tls verification")
		return false
	}
	return true
}

// ServeProbe handles POST /api/v1/admin/clusters/probe: validates connection
// settings against a throwaway client and reports what the target cluster
// calls itself, so the setup wizard can suggest a name. Nothing is persisted;
// the probe result is the payload, so it answers 200 on a failed probe.
func (handler *AdminClusters) ServeProbe(w http.ResponseWriter, r *http.Request) {
	var request createClusterRequest
	if err := decodeJSONLimit(w, r, &request, maxClusterRequestBytes); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", msgInvalidClusterRequest)
		return
	}
	tlsMaterial, err := resolveTLS(store.ClusterTLS{}, request.TLS)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_tls", err.Error())
		return
	}
	row := store.ClusterRow{Name: "probe", URL: request.URL, TLSInsecureSkipVerify: request.TLSInsecureSkipVerify, TokenID: request.TokenID, TokenSecret: request.TokenSecret, TLS: tlsMaterial}
	if err := validateProbeRow(row); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	testedAt := time.Now().UTC()
	client, err := handler.clients.NewClient(r.Context(), row)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", shortClusterError(err))
		return
	}
	snapshot, err := client.Snapshot(r.Context())
	if err != nil {
		status := outcomeUnreachable
		if !errors.Is(err, cluster.ErrUnreachable) {
			status = errorLabel
		}
		tlsStatus := unknownValue
		if errors.Is(err, cluster.ErrTLSVerify) {
			tlsStatus = "failed"
		}
		writeAdminJSON(w, http.StatusOK, probeClusterResponse{Status: status, Message: shortClusterError(err), TLSStatus: tlsStatus, TestedAt: testedAt.Format(time.RFC3339Nano)})
		return
	}
	displayName, err := client.DisplayName(r.Context())
	if err != nil {
		logctx.FromOr(r.Context(), handler.log).WarnContext(r.Context(), "probe display name discovery failed", "component", "httpapi", "error", err)
	}
	tlsStatus := "verified"
	if row.TLSInsecureSkipVerify {
		tlsStatus = "skipped"
	}
	writeAdminJSON(w, http.StatusOK, probeClusterResponse{Status: "ok", ClusterName: displayName, TLSStatus: tlsStatus, ProxmoxVersion: snapshot.ProxmoxVersion, NodeCount: len(snapshot.Nodes), VMCount: len(snapshot.VMs), TestedAt: testedAt.Format(time.RFC3339Nano)})
}

// validateProbeRow applies the checks a persisted cluster gets, minus the name
// pattern: the probe row's name is a throwaway placeholder.
func validateProbeRow(row store.ClusterRow) error {
	if err := store.ValidateClusterURL(row.URL); err != nil {
		return err
	}
	if row.TokenID == "" || row.TokenSecret == "" {
		return errors.New("cluster credentials are required")
	}
	return nil
}

// ServeTest handles POST /api/v1/admin/clusters/:name/test.
func (handler *AdminClusters) ServeTest(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	stored, err := handler.store.GetCluster(r.Context(), name)
	if err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	client, err := handler.clients.Client(name)
	if err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	testedAt := time.Now().UTC()
	snapshot, err := client.Snapshot(r.Context())
	if err != nil {
		handler.writeTestFailure(w, r, name, err, testedAt)
		return
	}
	if handler.inventories != nil {
		if err := handler.inventories.StoreSnapshot(name, snapshot); err != nil {
			logctx.FromOr(r.Context(), handler.log).WarnContext(r.Context(), "publish cluster test snapshot failed", "component", "httpapi", "cluster", name, "error", err)
		}
	}
	entry, err := handler.recordTest(r, store.ClusterTest{Cluster: name, Status: "ok", Version: snapshot.ProxmoxVersion, TestedAt: testedAt})
	if err != nil {
		handler.writeFailure(w, err)
		return
	}
	handler.syncDisplayName(r.Context(), client, name)
	tlsStatus := "verified"
	if stored.TLSInsecureSkipVerify {
		tlsStatus = "skipped"
	}
	writeAdminJSON(w, http.StatusOK, testClusterResponse{Status: "ok", TLSStatus: tlsStatus, ProxmoxVersion: snapshot.ProxmoxVersion, NodeCount: len(snapshot.Nodes), VMCount: len(snapshot.VMs), TestedAt: testedAt.Format(time.RFC3339Nano), Entry: &entry})
}

// writeTestFailure records a failed probe outcome and writes its response;
// the test endpoint answers 200 either way since the probe result is the
// payload.
func (handler *AdminClusters) writeTestFailure(w http.ResponseWriter, r *http.Request, name string, err error, testedAt time.Time) {
	status := outcomeUnreachable
	if !errors.Is(err, cluster.ErrUnreachable) {
		status = errorLabel
	}
	message := shortClusterError(err)
	tlsStatus := unknownValue
	if errors.Is(err, cluster.ErrTLSVerify) {
		tlsStatus = "failed"
	}
	entry, saveErr := handler.recordTest(r, store.ClusterTest{Cluster: name, Status: status, Message: message, TestedAt: testedAt})
	if saveErr != nil {
		handler.writeFailure(w, saveErr)
		return
	}
	writeAdminJSON(w, http.StatusOK, testClusterResponse{Status: status, Message: message, TLSStatus: tlsStatus, TestedAt: testedAt.Format(time.RFC3339Nano), Entry: &entry})
}

// syncDisplayName best-effort persists the cluster's discovered display name;
// failures are only logged since the probe itself succeeded.
func (handler *AdminClusters) syncDisplayName(ctx context.Context, client cluster.Client, name string) {
	displayName, err := client.DisplayName(ctx)
	if err != nil {
		logctx.FromOr(ctx, handler.log).WarnContext(ctx, "cluster display name discovery failed", "component", "httpapi", "cluster", name, "error", err)
		return
	}
	if displayName == "" {
		return
	}
	if err := handler.store.SetDiscoveredClusterDisplayName(ctx, name, displayName); err != nil {
		logctx.FromOr(ctx, handler.log).WarnContext(ctx, "cluster display name persist failed", "component", "httpapi", "cluster", name, "error", err)
	}
}

// ServeDelete handles DELETE /api/v1/admin/clusters/:name as a soft delete.
func (handler *AdminClusters) ServeDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := handler.store.SoftDeleteCluster(r.Context(), name); err != nil {
		handler.writeStoreFailure(w, err)
		return
	}
	handler.clients.Remove(name)
	if handler.inventories != nil {
		handler.inventories.Remove(name)
	}
	handler.recordAdminAction(r, "admin.clusters.delete", "cluster", name,
		"removed cluster "+name,
		[]any{map[string]any{auditKeyName: name, "status": "removed"}})
	writeAdminJSON(w, http.StatusOK, struct {
		Status string `json:"status"`
	}{Status: "removed"})
}

func (handler *AdminClusters) register(ctx context.Context, row store.ClusterRow) error {
	if err := handler.clients.Add(ctx, row); err != nil {
		return err
	}
	if handler.inventories != nil {
		if err := handler.inventories.Add(row.Name); err != nil {
			// Compensate: the store row is persisted and the client is active,
			// but inventory setup failed. Roll back the client registration so
			// the cluster is not half-wired (no projection/worker). The store
			// row remains - the operator can retry or remove it via the API.
			handler.clients.Remove(row.Name)
			return fmt.Errorf("register inventory for %q: %w", row.Name, err)
		}
	}
	return nil
}

func (handler *AdminClusters) replace(ctx context.Context, row store.ClusterRow) error {
	if err := handler.clients.Update(ctx, row); err != nil {
		return err
	}
	if handler.inventories != nil {
		handler.inventories.Remove(row.Name)
		if err := handler.inventories.Add(row.Name); err != nil {
			// Compensate: the client was already updated in place, so there is
			// no client to roll back. The inventory entry is simply absent -
			// the next manual refresh or worker restart will not repopulate it
			// automatically. Surface the error so the operator knows to retry.
			return fmt.Errorf("rebuild inventory for %q: %w", row.Name, err)
		}
	}
	return nil
}

// awaitFirstRefresh waits for the freshly (re)built inventory entry's first
// refresh so the create/update response carries the cluster's real
// reachability, version, and node/VM counts instead of a transient
// "unreachable" derived from the just-wiped index. The call joins the
// worker's already-running initial refresh via singleflight - it does not
// issue a second Proxmox call. Errors are intentionally ignored: a failed
// refresh leaves the index empty and clusterDTO reports that accurately.
func (handler *AdminClusters) awaitFirstRefresh(ctx context.Context, name string) {
	if handler.inventories == nil {
		return
	}
	_, _ = handler.inventories.Refresh(ctx, name)
}

func (handler *AdminClusters) clusterDTO(row store.ClusterRow) adminClusterDTO {
	index := (*inventory.Index)(nil)
	fresh := false
	if handler.inventories != nil {
		index, _ = handler.inventories.Index(row.Name)
		fresh = handler.inventories.IsIndexFresh(row.Name)
	}

	version := row.ProxmoxVersion
	nodeCount, vmCount := 0, 0
	if index != nil {
		nodeCount, vmCount = len(index.Nodes), len(index.ByVMID)
		// Prefer the live inventory version - the background worker refreshes
		// it every interval, so it tracks cluster upgrades without a manual
		// Test. Fall back to the persisted DB value only when the index is
		// cold or has no version (cluster unreachable at last refresh).
		if index.ProxmoxVersion != "" {
			version = index.ProxmoxVersion
		}
	}

	lastTestStatus := row.LastTestStatus
	lastTestAt := formatTime(row.LastTestAt)
	lastTestMessage := row.LastTestMessage

	// Surface the current reachability in real time. If the last manual test
	// reported "ok" but the inventory index is now stale or missing, the
	// cluster is no longer reachable. Override the stale "ok" status so the
	// admin page does not claim the cluster is healthy (issue: cluster down
	// but admin page still shows "ok"). The message is left empty - the
	// frontend localizes a hint based on the "unreachable" status.
	if !fresh && lastTestStatus != nil && *lastTestStatus == "ok" {
		status := outcomeUnreachable
		lastTestStatus = &status
		lastTestAt = nil
		lastTestMessage = nil
		version = ""
		nodeCount, vmCount = 0, 0
	}

	return adminClusterDTO{
		Name: row.Name, DisplayName: row.DisplayName, OIDCRealm: row.OIDCRealm, RequireTOTP: row.RequireTOTP, URL: row.URL, TLSInsecureSkipVerify: row.TLSInsecureSkipVerify, TokenID: row.TokenID,
		TokenSet: row.TokenSecret != "", RemovedAt: formatTime(row.RemovedAt),
		LastTestStatus: lastTestStatus, LastTestAt: lastTestAt, LastTestMessage: lastTestMessage,
		ProxmoxVersion: optionalValue(version), NodeCount: nodeCount, VMCount: vmCount,
		TLS: toTLSDTO(row.TLS), VMCreationEnabled: row.VMCreationEnabled,
	}
}

func (handler *AdminClusters) writeStoreFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidClusterName):
		writeAdminError(w, http.StatusBadRequest, "invalid_cluster_name", "name must match [a-z0-9-]+")
	case errors.Is(err, store.ErrInvalidClusterURL):
		writeAdminError(w, http.StatusBadRequest, "invalid_cluster_url", err.Error())
	case errors.Is(err, store.ErrDuplicateCluster), errors.Is(err, inventory.ErrDuplicateCluster):
		writeAdminError(w, http.StatusConflict, "duplicate_cluster", err.Error())
	case errors.Is(err, store.ErrLastActiveCluster):
		writeAdminError(w, http.StatusConflict, "last_cluster", "cannot remove the only active cluster")
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, cluster.ErrClusterNotFound), errors.Is(err, inventory.ErrClusterNotFound):
		writeAdminError(w, http.StatusNotFound, "not_found", "cluster not found")
	default:
		handler.writeFailure(w, err)
	}
}

func (handler *AdminClusters) writeFailure(w http.ResponseWriter, err error) {
	SetErrorMsg(w, "admin cluster operation failed", err)
	writeAdminError(w, http.StatusInternalServerError, "internal_error", "internal server error")
}

func shortClusterError(err error) string {
	switch {
	case errors.Is(err, cluster.ErrTLSVerify):
		return "TLS certificate verification failed: " + cluster.TLSFailureReason(err) + " (or enable \"Skip TLS certificate verification\")"
	case errors.Is(err, cluster.ErrUnreachable):
		return "connection refused"
	default:
		return "cluster unreachable"
	}
}

// SetTrustedProxyHops configures how many X-Forwarded-For hops to trust for
// client IP extraction used in audit log entries.
func (handler *AdminClusters) SetTrustedProxyHops(n int) {
	handler.trustedProxyHops = n
}

func (handler *AdminClusters) recordAdminAction(r *http.Request, action, targetType, targetID, summary string, changes []any) {
	actor, _ := handler.auth.Principal(r)
	if err := handler.store.RecordAdminAction(r.Context(), actor.Username, action, targetType, targetID, detailJSON(summary, changes), clientIP(r, handler.trustedProxyHops)); err != nil {
		logctx.FromOr(r.Context(), handler.log).WarnContext(r.Context(), "failed to record admin action", "component", "httpapi", "action", action, "error", err)
	}
}

func formatTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	result := value.UTC().Format(time.RFC3339Nano)
	return &result
}

func optionalValue(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (handler *AdminClusters) setClusterLabels(ctx context.Context, name, displayName, realm string) error {
	if err := handler.store.SetClusterDisplayName(ctx, name, displayName); err != nil {
		return err
	}

	return handler.store.SetClusterOIDCRealm(ctx, name, realm)
}

// msgInvalidOIDCRealm explains the Proxmox realm-id grammar enforced below.
const msgInvalidOIDCRealm = "oidc realm must be a Proxmox realm id (lowercase letters, digits, - or _, max 32) or empty"

// oidcRealmPattern is the Proxmox realm-id grammar (pve-realm format),
// narrowed to lowercase. Empty is allowed and disables SSO.
var oidcRealmPattern = regexp.MustCompile(`^(?:[a-z][a-z0-9_-]{0,31})?$`)

func validOIDCRealm(realm string) bool { return oidcRealmPattern.MatchString(realm) }

// Apply policy only after the new connection settings have been accepted.
func (handler *AdminClusters) applyTOTPPolicy(ctx context.Context, name string, required *bool) (store.ClusterRow, error) {
	row, err := handler.store.GetCluster(ctx, name)
	if err != nil || required == nil || *required == row.RequireTOTP {
		return row, err
	}
	row.RequireTOTP = *required
	return row, handler.store.SetClusterTOTP(ctx, name, *required)
}
