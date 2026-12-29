// Package vm queries the inventory projection without contacting Proxmox.
//
//nolint:wsl_v5 // query stages remain adjacent to make scope enforcement visible
package vm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"slices"
	"strconv"
	"strings"
)

// ErrInvalidSortBy rejects a sort column the list does not support
// never silently defaulted.
var ErrInvalidSortBy = errors.New("invalid sort column")

// Scope requests visibility. Non-admin callers silently fall back to Mine.
type Scope string

// List scopes: "mine" limits to the caller's pool, "all" spans every pool (admin only).
const (
	ScopeMine Scope = "mine"
	ScopeAll  Scope = "all"
)

// OSFamily is the guest OS family derived from Proxmox's ostype. Proxmox does
// not report a distribution, so nothing finer than this can be filtered on.
type OSFamily string

// OS families accepted by the list endpoint.
const (
	OSLinux   OSFamily = "linux"
	OSWindows OSFamily = "windows"
	OSOther   OSFamily = "other"
)

// ValidOSFamily reports whether family is a filterable value (empty is not).
func ValidOSFamily(family OSFamily) bool {
	return family == OSLinux || family == OSWindows || family == OSOther
}

// osFamilyOf mirrors the web app's osFamily(): l24/l26 are Linux, the w*/win*
// ostypes are Windows, anything else (solaris, other, empty) is other.
func osFamilyOf(ostype string) OSFamily {
	value := strings.ToLower(strings.TrimSpace(ostype))
	switch value {
	case "l24", "l26":
		return OSLinux
	case "wxp", "w2k", "w2k3", "w2k8", "wvista", "win7", "win8", "win10", osTypeWin11:
		return OSWindows
	}

	return OSOther
}

// SortBy is a column the list can be ordered by.
type SortBy string

// Sort columns accepted by the list endpoint.
const (
	SortByVMID   SortBy = "vmid"
	SortByName   SortBy = "name"
	SortByNode   SortBy = "node"
	SortByStatus SortBy = "status"
	SortByCPU    SortBy = "cpu"
	SortByMemory SortBy = "memory"
	// SortByExpiry orders by lease expiry; VMs without a lease come last.
	SortByExpiry SortBy = "expiry"
)

// SortDir is the ordering direction.
type SortDir string

// Sort directions for the list endpoint.
const (
	SortAsc  SortDir = "asc"
	SortDesc SortDir = "desc"
)

// EmptyReason distinguishes why a result page is empty: the caller
// owns no VMs at all, or the current search/filters match none of them.
type EmptyReason string

// Empty reasons surfaced to the UI when a result page is empty.
const (
	EmptyNoVMsOwned EmptyReason = "no_vms_owned"
	EmptyNoMatch    EmptyReason = "no_match"
)

const (
	defaultPage     = 1
	defaultPageSize = 10
)

// ListQuery carries requested filters and pagination. List enforces the caller's scope.
type ListQuery struct {
	Cluster string
	Search  string
	Status  cluster.VMStatus
	Node    string
	// OS narrows to one guest OS family; empty means any.
	OS OSFamily
	// Pool narrows an admin's all-cluster listing to one personal pool.
	Pool     string
	SortBy   SortBy
	SortDir  SortDir
	Page     int
	PageSize int
	Scope    Scope
	// ExpiringOnly keeps the VMs whose lease needs attention.
	ExpiringOnly bool
	// Leases are the leases per cluster, for ExpiringOnly and SortByExpiry.
	Leases map[string]Leases
}

// lease returns the lease status of a listed VM, or false when it has none.
func (query ListQuery) lease(machine cluster.VM) (LeaseStatus, bool) {
	return query.Leases[machine.Cluster].Status(machine.VMID, machine.Pool)
}

// Quota is the caller's VM count against their allowance. Allowed == -1 means
// unlimited.
type Quota struct {
	policy.ResourceUsage

	Used    int
	Allowed int
}

// ListResult is one page of VMs plus everything the frontend needs to render
// the list's chrome: total before pagination, the page actually served after
// clamping, the node facet, and the empty-state distinction.
type ListResult struct {
	Items          []cluster.VM
	Total          int
	Page           int
	PageSize       int
	AvailableNodes []string
	// AvailablePools is the pool facet, built before the pool filter is
	// applied so the admin filter never shrinks to hide its selection.
	AvailablePools []string
	EmptyReason    EmptyReason
	Quota          *Quota
}

// List resolves query against the index snapshot for identity. It is pure -
// no I/O, no mutation of the index - and is the only branch point for scope
// in the whole request path. allowedQuota is the configured per-user
// VM allowance reported in Quota (-1 = unlimited); the quota is attached
// whenever the caller is not an admin, or an admin listing their own pool.
func List(source inventory.Source, query ListQuery, identity auth.Identity, allowedQuota int, service *policy.Policy) (ListResult, error) {
	return list(context.Background(), source, query, identity, allowedQuota, service)
}

// ListWithContext resolves a VM list while allowing policy reads to honor request cancellation.
func ListWithContext(ctx context.Context, source inventory.Source, query ListQuery, identity auth.Identity, allowedQuota int, service *policy.Policy) (ListResult, error) {
	return list(ctx, source, query, identity, allowedQuota, service)
}

func list(ctx context.Context, source inventory.Source, query ListQuery, identity auth.Identity, allowedQuota int, service *policy.Policy) (ListResult, error) {
	query = withDefaults(query)
	if !validSortBy(query.SortBy) {
		return ListResult{}, fmt.Errorf("%w: %q", ErrInvalidSortBy, query.SortBy)
	}

	scoped := scopedVMs(source, query, identity)
	searched := searchVMs(scoped, query.Search)
	facetedNodes := nodeFacet(searched)
	facetedPools := poolFacet(searched)
	filtered := filterVMs(searched, query)
	sortVMs(filtered, query)

	result := ListResult{
		Total:          len(filtered),
		Page:           query.Page,
		PageSize:       query.PageSize,
		AvailableNodes: facetedNodes,
		AvailablePools: facetedPools,
	}
	var usage policy.ResourceUsage
	if service != nil {
		quotaCluster, _ := TargetCluster(identity, query.Cluster)

		quota, err := service.Quota(ctx, quotaCluster, identity)
		if err != nil {
			return ListResult{}, fmt.Errorf("read quota: %w", err)
		}

		usage = quota.ResourceUsage
		allowedQuota = quota.Allowed
	}

	if query.Scope != ScopeAll || !identity.IsAdmin {
		result.Quota = &Quota{ResourceUsage: usage, Used: len(scoped), Allowed: allowedQuota}
	}

	if len(filtered) == 0 {
		result.EmptyReason = EmptyNoMatch
		if len(scoped) == 0 {
			result.EmptyReason = EmptyNoVMsOwned
		}

		result.Items = []cluster.VM{}

		return result, nil
	}

	maxPage := (len(filtered) + query.PageSize - 1) / query.PageSize
	if result.Page > maxPage {
		result.Page = maxPage
	}

	start := (result.Page - 1) * query.PageSize
	end := min(start+query.PageSize, len(filtered))
	result.Items = slices.Clone(filtered[start:end])

	return result, nil
}

func withDefaults(query ListQuery) ListQuery {
	if query.Page < 1 {
		query.Page = defaultPage
	}

	if query.PageSize < 1 {
		query.PageSize = defaultPageSize
	}

	if query.SortBy == "" {
		query.SortBy = SortByName
	}

	if query.SortDir == "" {
		query.SortDir = SortAsc
	}

	return query
}

func validSortBy(sortBy SortBy) bool {
	switch sortBy {
	case SortByVMID, SortByName, SortByNode, SortByStatus, SortByCPU, SortByMemory, SortByExpiry:
		return true
	}

	return false
}

// Only admins can widen their scope beyond their own pool.
func scopedVMs(source inventory.Source, query ListQuery, identity auth.Identity) []cluster.VM {
	clusterFilter, ok := TargetCluster(identity, query.Cluster)
	if !ok {
		return []cluster.VM{}
	}

	indexes := source.All()
	clusterNames := sortedClusterNames(indexes)
	selected := selectedIndexes(clusterNames, indexes, clusterFilter)
	pool := identity.Pool
	adminAll := query.Scope == ScopeAll && identity.IsAdmin
	// ByPool indexes orphan VMs under the empty string. A pool-less user owns none of them.
	if pool == "" && !adminAll {
		return []cluster.VM{}
	}
	capacity := 0
	for _, index := range selected {
		capacity += scopedVMCount(index, pool, adminAll)
	}
	result := make([]cluster.VM, 0, capacity)
	for _, index := range selected {
		result = appendScopedVMs(result, index, pool, adminAll)
	}
	return result
}

func sortedClusterNames(indexes map[string]*inventory.Index) []string {
	names := make([]string, 0, len(indexes))
	for name := range indexes {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func selectedIndexes(names []string, indexes map[string]*inventory.Index, filter string) []*inventory.Index {
	selected := make([]*inventory.Index, 0, len(names))
	for _, name := range names {
		if filter != "" && filter != name {
			continue
		}
		if index := indexes[name]; index != nil {
			selected = append(selected, index)
		}
	}
	return selected
}

func scopedVMCount(index *inventory.Index, pool string, adminAll bool) int {
	if adminAll {
		return len(index.ByVMID)
	}
	return len(index.ByPool[pool])
}

func appendScopedVMs(result []cluster.VM, index *inventory.Index, pool string, adminAll bool) []cluster.VM {
	if adminAll {
		for _, machine := range index.ByVMID {
			if machine.IsManaged() {
				result = append(result, machine)
			}
		}
		return result
	}
	for _, machine := range index.ByPool[pool] {
		if machine.IsManaged() {
			result = append(result, machine)
		}
	}
	return result
}

// searchVMs classifies the raw text server-side: numeric-only
// also tries an exact VMID match; name substring and tag match always run.
// The union is deduplicated because the source set already is.
func searchVMs(vms []cluster.VM, search string) []cluster.VM {
	search = strings.TrimSpace(search)
	if search == "" {
		return vms
	}

	lowered := strings.ToLower(search)
	id, numeric := parseNumericID(search)

	matched := make([]cluster.VM, 0, len(vms))
	for _, machine := range vms {
		if strings.Contains(strings.ToLower(machine.Name), lowered) || hasMatchingTag(machine.Tags, lowered) || numeric && machine.VMID == id {
			matched = append(matched, machine)
		}
	}

	return matched
}

func parseNumericID(search string) (int, bool) {
	id, err := strconv.Atoi(search)
	return id, err == nil
}

func hasMatchingTag(tags []string, loweredSearch string) bool {
	return slices.ContainsFunc(tags, func(tag string) bool {
		return strings.Contains(strings.ToLower(tag), loweredSearch)
	})
}

// nodeFacet lists the nodes present before the node filter is applied, so
// the filter's own dropdown never shrinks to hide its selection.
func nodeFacet(vms []cluster.VM) []string {
	nodes := make([]string, 0, len(vms))
	for _, machine := range vms {
		nodes = append(nodes, machine.Node)
	}

	return sortedUnique(nodes)
}

// poolFacet lists the PVMSS-managed pools ("pvmss-" prefix) present before the
// pool filter is applied, so the admin filter's own dropdown never shrinks to
// hide its selection. Unmanaged Proxmox pools and unpooled VMs are left out.
func poolFacet(vms []cluster.VM) []string {
	poolList := make([]string, 0, len(vms))
	for _, machine := range vms {
		if strings.HasPrefix(machine.Pool, cluster.ManagedPoolPrefix) {
			poolList = append(poolList, machine.Pool)
		}
	}

	return sortedUnique(poolList)
}

func sortedUnique(names []string) []string {
	slices.Sort(names)

	return slices.Compact(names)
}

func filterVMs(vms []cluster.VM, query ListQuery) []cluster.VM {
	if query.Status == "" && query.Node == "" && query.Pool == "" && query.OS == "" && !query.ExpiringOnly {
		return vms
	}

	filtered := make([]cluster.VM, 0, len(vms))
	for _, machine := range vms {
		if matchesQuery(machine, query) {
			filtered = append(filtered, machine)
		}
	}

	return filtered
}

// matchesQuery reports whether a VM passes every non-empty filter.
func matchesQuery(machine cluster.VM, query ListQuery) bool {
	return (query.Status == "" || machine.Status == query.Status) &&
		(query.Node == "" || machine.Node == query.Node) &&
		(query.Pool == "" || machine.Pool == query.Pool) &&
		(query.OS == "" || osFamilyOf(machine.OSType) == query.OS) &&
		(!query.ExpiringOnly || expiring(machine, query))
}

func expiring(machine cluster.VM, query ListQuery) bool {
	status, leased := query.lease(machine)

	return leased && status.NeedsAttention()
}

// sortVMs orders in place by the requested column, with VMID as the
// tiebreaker so pagination is stable.
func sortVMs(vms []cluster.VM, query ListQuery) {
	slices.SortStableFunc(vms, func(a, b cluster.VM) int {
		if query.SortBy == SortByExpiry {
			if order := compareLeased(a, b, query); order != 0 {
				return order
			}
		}

		order := compareVMs(a, b, query)
		if order == 0 {
			order = cmp.Compare(a.VMID, b.VMID)
		}

		if query.SortDir == SortDesc {
			return -order
		}

		return order
	})
}

// compareLeased puts the VMs without a lease last, whatever the direction.
func compareLeased(a, b cluster.VM, query ListQuery) int {
	_, leasedA := query.lease(a)
	_, leasedB := query.lease(b)

	switch {
	case leasedA && !leasedB:
		return -1
	case leasedB && !leasedA:
		return 1
	}

	return 0
}

func compareVMs(a, b cluster.VM, query ListQuery) int {
	switch query.SortBy {
	case SortByVMID:
		return cmp.Compare(a.VMID, b.VMID)
	case SortByName:
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	case SortByNode:
		return strings.Compare(a.Node, b.Node)
	case SortByStatus:
		return strings.Compare(string(a.Status), string(b.Status))
	case SortByCPU:
		return cmp.Compare(a.CPUCores, b.CPUCores)
	case SortByMemory:
		return cmp.Compare(a.MemoryTotal, b.MemoryTotal)
	case SortByExpiry:
		leaseA, _ := query.lease(a)
		leaseB, _ := query.lease(b)

		return leaseA.ExpiresAt.Compare(leaseB.ExpiresAt)
	}

	return 0
}
