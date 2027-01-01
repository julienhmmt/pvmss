//nolint:wsl_v5 // list parsing and response mapping stay in one handler flow
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strconv"
	"time"
)

// VMs serves GET /api/v1/vms - the ONLY VM-listing endpoint in the system.
// It reads the inventory projection, never the cluster
// client, and enforces scope server-side via vm.List.
type VMs struct {
	source       inventory.Source
	auth         *Auth
	maxPageSize  int
	quota        int
	policy       *policy.Policy
	clusterStore *store.Store
	log          *slog.Logger
}

// NewVMsWithRegistry creates the cross-cluster VM list handler. clusterStore
// resolves each cluster's real Proxmox display name (discovered via the admin
// "test connection" flow) for the response; nil skips display-name lookup.
func NewVMsWithRegistry(registry inventory.Source, authHandler *Auth, maxPageSize, quota int, log *slog.Logger, clusterStore *store.Store, service *policy.Policy) *VMs {
	return &VMs{source: registry, auth: authHandler, maxPageSize: maxPageSize, quota: quota, policy: service, clusterStore: clusterStore, log: log}
}

type vmDTO struct {
	Cluster            string   `json:"cluster"`
	ClusterDisplayName string   `json:"clusterDisplayName"`
	VMID               int      `json:"vmid"`
	Name               string   `json:"name"`
	Node               string   `json:"node"`
	Status             string   `json:"status"`
	Pool               string   `json:"pool"`
	Tags               []string `json:"tags"`
	// OSType is Proxmox's kernel family ("l26", "win11"), not a distribution.
	// Empty when the guest's config did not report one.
	OSType      string `json:"ostype"`
	CPUCores    int    `json:"cpuCores"`
	MemoryTotal int64  `json:"memoryTotal"`
	// Lease is absent when the VM does not expire.
	Lease *leaseDTO `json:"lease,omitempty"`
}

type quotaDTO struct {
	policy.ResourceUsage

	Used    int `json:"used"`
	Allowed int `json:"allowed"`
}

type vmListResponse struct {
	Items          []vmDTO   `json:"items"`
	Total          int       `json:"total"`
	Page           int       `json:"page"`
	PageSize       int       `json:"pageSize"`
	AvailableNodes []string  `json:"availableNodes"`
	AvailablePools []string  `json:"availablePools"`
	EmptyReason    string    `json:"emptyReason,omitempty"`
	Quota          *quotaDTO `json:"quota,omitempty"`
}

func (h *VMs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")

		return
	}

	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}

	query, queryErr := h.parseQuery(r)
	if queryErr != nil {
		writeAPIError(w, http.StatusBadRequest, queryErr.code, queryErr.message)
		return
	}

	if !sourceHasReadyIndex(h.source, query.Cluster) {
		writeAPIError(w, http.StatusServiceUnavailable, "inventory_not_ready", "inventory has not been populated yet")
		return
	}

	query.Leases, err = h.loadLeases(r.Context(), query, identity)
	if err != nil {
		writeInternalError(w, "vm leases read failed", err)
		return
	}

	result, err := vm.ListWithContext(r.Context(), h.source, query, identity, h.quota, h.policy)
	if err != nil {
		if errors.Is(err, vm.ErrInvalidSortBy) {
			writeAPIError(w, http.StatusBadRequest, "invalid_sort_column", fmt.Sprintf("cannot sort by %q", query.SortBy))
			return
		}

		writeInternalError(w, "vm list failed", err)

		return
	}

	h.writeList(r.Context(), w, result, query.Leases)
}

type queryError struct {
	code    string
	message string
}

// parseQuery reads the request's list parameters. Unknown or malformed values
// are rejected explicitly - never silently defaulted,
// except scope, which vm.List re-derives from the identity regardless.
func (h *VMs) parseQuery(r *http.Request) (vm.ListQuery, *queryError) {
	params := r.URL.Query()
	clusterName := params.Get("cluster")
	if clusterName == "" && h.source != nil {
		if names := clusterNamesFromSource(h.source); len(names) == 1 {
			clusterName = names[0]
		}
	}
	query := vm.ListQuery{
		Cluster: clusterName,
		Search:  params.Get("search"),
		Status:  cluster.VMStatus(params.Get("status")),
		Node:    params.Get("node"),
		OS:      vm.OSFamily(params.Get("os")),
		Pool:    params.Get("pool"),
		SortBy:  vm.SortBy(params.Get("sortBy")),
		SortDir: vm.SortDir(params.Get("sortDir")),
		Scope:   vm.Scope(params.Get("scope")),
	}

	if query.OS != "" && !vm.ValidOSFamily(query.OS) {
		return query, &queryError{code: codeInvalidRequest, message: "os must be linux, windows or other"}
	}

	switch params.Get("lease") {
	case "":
	case "expiring":
		query.ExpiringOnly = true
	default:
		return query, &queryError{code: codeInvalidRequest, message: "lease must be expiring"}
	}

	page, err := parseOptionalInt(params.Get("page"))
	if err != nil {
		return query, &queryError{code: codeInvalidRequest, message: "page must be an integer"}
	}

	query.Page = page

	pageSize, err := parseOptionalInt(params.Get("pageSize"))
	if err != nil {
		return query, &queryError{code: codeInvalidRequest, message: "pageSize must be an integer"}
	}

	if pageSize > h.maxPageSize {
		return query, &queryError{code: "page_size_too_large", message: fmt.Sprintf("pageSize exceeds the maximum of %d", h.maxPageSize)}
	}

	query.PageSize = pageSize

	return query, nil
}

func parseOptionalInt(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", raw, err)
	}

	return value, nil
}

func sourceHasReadyIndex(source inventory.Source, clusterName string) bool {
	if source == nil {
		return false
	}
	indexes := source.All()
	if clusterName != "" {
		index, ok := indexes[clusterName]
		if ok {
			return index != nil
		}
		if len(indexes) == 1 {
			for _, index := range indexes {
				return index != nil
			}
		}
		return false
	}
	for _, index := range indexes {
		if index != nil {
			return true
		}
	}
	return false
}

// clusterNamesFromSource returns the cluster names registered in the inventory
// source, ignoring the empty compatibility key used by single-index projections.
func clusterNamesFromSource(source inventory.Source) []string {
	if source == nil {
		return nil
	}
	names := make([]string, 0, len(source.All()))
	for name := range source.All() {
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func (h *VMs) writeList(ctx context.Context, w http.ResponseWriter, result vm.ListResult, leases map[string]vm.Leases) {
	displayNames := h.clusterDisplayNames(ctx)
	response := vmListResponse{
		Items:          make([]vmDTO, len(result.Items)),
		Total:          result.Total,
		Page:           result.Page,
		PageSize:       result.PageSize,
		AvailableNodes: result.AvailableNodes,
		AvailablePools: result.AvailablePools,
		EmptyReason:    string(result.EmptyReason),
	}
	for i, machine := range result.Items {
		displayName := displayNames[machine.Cluster]
		if displayName == "" {
			displayName = machine.Cluster
		}
		response.Items[i] = vmDTO{
			Cluster:            machine.Cluster,
			ClusterDisplayName: displayName,
			VMID:               machine.VMID,
			Name:               machine.Name,
			Node:               machine.Node,
			Status:             string(machine.Status),
			Pool:               machine.Pool,
			Tags:               machine.Tags,
			OSType:             machine.OSType,
			CPUCores:           machine.CPUCores,
			MemoryTotal:        machine.MemoryTotal,
		}
		if status, leased := leases[machine.Cluster].Status(machine.VMID, machine.Pool); leased {
			response.Items[i].Lease = toLeaseDTO(status)
		}
	}

	if result.Quota != nil {
		response.Quota = &quotaDTO{ResourceUsage: result.Quota.ResourceUsage, Used: result.Quota.Used, Allowed: result.Quota.Allowed}
	}

	writeJSON(w, http.StatusOK, response)
}

// loadLeases reads the leases of every cluster the listing covers.
func (h *VMs) loadLeases(ctx context.Context, query vm.ListQuery, identity auth.Identity) (map[string]vm.Leases, error) {
	if h.clusterStore == nil {
		return nil, nil //nolint:nilnil // no store, no leases
	}

	target, allowed := vm.TargetCluster(identity, query.Cluster)
	if !allowed {
		return nil, nil //nolint:nilnil // the listing is empty
	}

	names := []string{target}
	if target == "" {
		names = clusterNamesFromSource(h.source)
	}

	now := time.Now()
	leases := make(map[string]vm.Leases, len(names))

	for _, name := range names {
		loaded, err := vm.LoadLeases(ctx, h.clusterStore, name, now)
		if err != nil {
			return nil, fmt.Errorf("cluster %q: %w", name, err)
		}

		leases[name] = loaded
	}

	return leases, nil
}

// clusterDisplayNames maps each configured cluster's internal name to its
// real Proxmox cluster name, discovered via the admin "test connection" flow
// (store.SetClusterDisplayName). Empty when clusterStore is nil or a row has
// no display name yet - callers fall back to the internal name.
func (h *VMs) clusterDisplayNames(ctx context.Context) map[string]string {
	if h.clusterStore == nil {
		return nil
	}
	rows, err := h.clusterStore.ListClusterSummaries(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "list clusters for display names failed", "component", "httpapi", "error", err)
		return nil
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.Name] = row.DisplayName
	}
	return names
}
