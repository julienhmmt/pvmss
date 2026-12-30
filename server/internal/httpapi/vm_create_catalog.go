package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/vm"
	"slices"
	"time"
)

// catalogData is the raw catalog payload loaded from the store and the live
// cluster before it is shaped into the response DTO.
type catalogData struct {
	resources        catalog.Resources
	snap             cluster.Snapshot
	bridges          []cluster.Bridge
	isos             []cluster.ISOImage
	profiles         []catalog.Profile
	proxmoxTemplates []catalog.Template
	tags             []catalog.TagWithCount
	// cloudInitTemplates holds what cloud-init can set on a clone, by VMID.
	cloudInitTemplates map[int]templateCloudInit
}

// loadCatalogData fetches every catalog slice from the store and the live
// cluster. Errors are wrapped with the operation that failed so the handler
// can log a single, actionable message.
func (h *VMCreate) loadCatalogData(ctx context.Context, client cluster.Client, clusterName string) (catalogData, error) {
	var data catalogData

	resources, err := catalog.ApprovedResources(ctx, h.store, clusterName)
	if err != nil {
		return catalogData{}, fmt.Errorf("approved resources: %w", err)
	}

	data.resources = resources

	if err := loadClusterDiscovery(ctx, client, &data); err != nil {
		return catalogData{}, err
	}

	profiles, err := catalog.Profiles(ctx, h.store, clusterName)
	if err != nil {
		return catalogData{}, fmt.Errorf("profiles: %w", err)
	}

	data.profiles = profiles

	// Approved Proxmox templates (clone source).
	proxmoxTemplates, err := catalog.Templates(ctx, h.store, clusterName)
	if err != nil {
		return catalogData{}, fmt.Errorf("proxmox templates: %w", err)
	}

	data.proxmoxTemplates = proxmoxTemplates
	if data.cloudInitTemplates, err = h.discoverCloudInitTemplates(ctx, client, clusterName, len(proxmoxTemplates)); err != nil {
		return catalogData{}, fmt.Errorf("ip ranges: %w", err)
	}

	// Admin-created tags only - the mandatory pvmss
	// tag is added server-side and never offered as a user choice here.
	tags, err := catalog.ListTags(ctx, h.store, nil, clusterName)
	if err != nil {
		return catalogData{}, fmt.Errorf("tags: %w", err)
	}

	data.tags = tags

	return data, nil
}

// templateDiscoveryTimeout bounds the live template read, one config request
// per template, so a slow cluster cannot hold the create form.
const templateDiscoveryTimeout = 5 * time.Second

// templateCloudInit is what cloud-init sets on a clone of one template.
type templateCloudInit struct {
	login        bool
	fixedAddress bool
}

// discoverCloudInitTemplates reads which templates accept a cloud-init login
// and which get an address from an administrator's range. A failed discovery
// only hides both: the template stays usable without them.
func (h *VMCreate) discoverCloudInitTemplates(ctx context.Context, client cluster.Client, clusterName string, approved int) (map[int]templateCloudInit, error) {
	if approved == 0 {
		return nil, nil
	}

	ranges, err := h.store.ListIPRanges(ctx, clusterName)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, templateDiscoveryTimeout)
	defer cancel()

	templates, err := client.ListTemplates(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "template discovery failed, cloud-init login not offered", "component", "httpapi", "cluster", clusterName, "error", err)

		return nil, nil
	}

	capable := make(map[int]templateCloudInit, len(templates))
	for _, tmpl := range templates {
		_, _, ranged := vm.RangeForNICs(ranges, clusterName, tmpl.NetworkInterfaces)
		capable[tmpl.VMID] = templateCloudInit{
			login:        vm.SupportsCloudInitLogin(tmpl),
			fixedAddress: ranged && vm.SupportsCloudInitAddress(tmpl),
		}
	}

	return capable, nil
}

// loadClusterDiscovery fills the live-discovery half of the catalog: the
// storage snapshot, bridges and ISOs the cluster reports.
func loadClusterDiscovery(ctx context.Context, client cluster.Client, data *catalogData) error {
	snap, err := cluster.ReadTopology(ctx, client)
	if err != nil {
		return fmt.Errorf("storage discovery: %w", err)
	}

	data.snap = snap

	bridges, err := client.ListBridges(ctx)
	if err != nil {
		return fmt.Errorf("bridge discovery: %w", err)
	}

	data.bridges = bridges

	isos, err := client.ListISOs(ctx)
	if err != nil {
		return fmt.Errorf("iso discovery: %w", err)
	}

	data.isos = isos

	return nil
}

// buildCatalogDTO maps the raw catalog data into the response contract.
// Approved resources are filtered against live discovery: a node, storage,
// bridge, or ISO that Proxmox no longer reports is dropped from the user-facing
// catalog even if its approval row still exists in the store (the admin list
// surfaces those orphans for manual cleanup, and enabled orphans are
// auto-removed there).
func buildCatalogDTO(clusterName string, data catalogData) catalogDTO {
	// Readiness must see the same ISOs the form offers: approved and still live.
	live := liveISOKeys(data.isos)
	ready := data.resources
	ready.ISOs = slices.DeleteFunc(slices.Clone(ready.ISOs), func(iso catalog.ISO) bool { return !live[catalogISOKey(iso)] })
	nodes, unavailable := catalogNodeNames(ready, data.proxmoxTemplates, data.snap)

	return catalogDTO{
		Cluster:          clusterName,
		Nodes:            nodes,
		UnavailableNodes: unavailable,
		Storages:         catalogStorageDTOs(data.resources.Storages, data.snap.Storages),
		Bridges:          catalogBridgeDTOs(data.resources.Bridges, data.bridges),
		ISOs:             catalogFileDTOs(data.resources.ISOs, catalogISOKey, liveISOKeys(data.isos), catalogISOView),
		Profiles:         mapCatalogSlice(data.profiles, catalogProfileView),
		Templates: mapCatalogSlice(data.proxmoxTemplates, func(tmpl catalog.Template) catalogTemplateDTO {
			return catalogTemplateView(tmpl, data.cloudInitTemplates[tmpl.VMID])
		}),
		Tags:     catalogTagDTOs(data.tags),
		BusSlots: busSlotCounts(),
	}
}

// busSlotCounts exposes the per-bus disk capacity for the create wizard as
// string keys, mirroring vm.BusCapacity so the UI and the server check the
// same slots.
func busSlotCounts() map[string]int {
	slots := make(map[string]int, len(vm.BusCapacity()))
	for bus, capacity := range vm.BusCapacity() {
		slots[string(bus)] = capacity
	}

	return slots
}

// mapCatalogSlice converts each item with viewOf - the catalog DTO mappers
// below are all this same loop.
func mapCatalogSlice[In, Out any](items []In, viewOf func(In) Out) []Out {
	out := make([]Out, 0, len(items))
	for _, item := range items {
		out = append(out, viewOf(item))
	}

	return out
}

// catalogNodeNames splits approved nodes for the create picker. Nodes that
// fail catalog.NodeReadiness are dropped. Ready nodes the cluster reports
// online are offered; ready nodes it reports offline or not at all come back
// as unavailable so the form can show them greyed out. Create validates again
// server-side; this only spares the user a dead end.
func catalogNodeNames(resources catalog.Resources, templates []catalog.Template, snap cluster.Snapshot) (nodes, unavailable []string) {
	online := make(map[string]bool, len(snap.Nodes))
	for _, n := range snap.Nodes {
		online[n.Name] = n.Status == cluster.NodeOnline
	}

	nodes, unavailable = []string{}, []string{}

	for _, node := range resources.Nodes {
		switch {
		case len(catalog.NodeReadiness(resources, templates, node.Name)) > 0:
		case online[node.Name]:
			nodes = append(nodes, node.Name)
		default:
			unavailable = append(unavailable, node.Name)
		}
	}

	return nodes, unavailable
}

// catalogTagDTOs maps tags, dropping admin-protected ones.
func catalogTagDTOs(tags []catalog.TagWithCount) []catalogTagDTO {
	out := make([]catalogTagDTO, 0, len(tags))
	for _, tag := range tags {
		if tag.Protected {
			continue
		}

		out = append(out, catalogTagDTO{Name: tag.Name, Color: tag.Color})
	}

	return out
}

// catalogStorageDTOs keeps only approved storages that are still VM-capable
// on the live cluster.
func catalogStorageDTOs(storages []catalog.Storage, available []cluster.Storage) []catalogStorageDTO {
	out := make([]catalogStorageDTO, 0, len(storages))
	for _, storage := range storages {
		live, ok := vmCapableStorage(storage, available)
		if !ok {
			continue
		}

		out = append(out, catalogStorageDTO{Name: storage.Name, Node: storage.Node, Snapshots: storageSnapshots(live)})
	}

	return out
}

// catalogFileDTOs maps approved ISOs to DTOs,
// dropping any the cluster no longer reports (the live discovery key set).
func catalogFileDTOs[R, DTO any](resources []R, keyOf func(R) isoDiscoveryKey, live map[isoDiscoveryKey]bool, viewOf func(R) DTO) []DTO {
	out := make([]DTO, 0, len(resources))
	for _, resource := range resources {
		if !live[keyOf(resource)] {
			continue
		}

		out = append(out, viewOf(resource))
	}

	return out
}

func catalogISOKey(iso catalog.ISO) isoDiscoveryKey {
	return isoDiscoveryKey{Node: iso.Node, Storage: iso.Storage, File: iso.File}
}

func liveISOKeys(isos []cluster.ISOImage) map[isoDiscoveryKey]bool {
	live := make(map[isoDiscoveryKey]bool, len(isos))
	for _, iso := range isos {
		live[isoDiscoveryKey{Node: iso.Node, Storage: iso.Storage, File: iso.File}] = true
	}

	return live
}

func catalogISOView(iso catalog.ISO) catalogISODTO {
	return catalogISODTO{Storage: iso.Storage, Node: iso.Node, File: iso.File}
}

func catalogProfileView(profile catalog.Profile) catalogProfileDTO {
	return catalogProfileDTO{
		ID:              profile.ID,
		Label:           profile.Label,
		Sockets:         profile.Sockets,
		CPUCores:        profile.CPUCores,
		MemoryMB:        profile.MemoryMB,
		DiskGB:          profile.DiskGB,
		Bus:             profile.Bus,
		Description:     profile.Description,
		DescriptionHTML: renderMarkdownToHTML(profile.Description),
	}
}

func catalogTemplateView(tmpl catalog.Template, support templateCloudInit) catalogTemplateDTO {
	return catalogTemplateDTO{
		CloudInitCapable: support.login,
		FixedAddress:     support.fixedAddress,
		VMID:             tmpl.VMID,
		Node:             tmpl.Node,
		Name:             tmpl.Name,
		DiskSizeGB:       tmpl.DiskSizeGB,
		DiskStorage:      tmpl.DiskStorage,
		DiskBus:          tmpl.DiskBus,
		DiskCount:        tmpl.DiskCount,
	}
}

// ServeCatalog returns shared approvals and separate pool-scoped options.
func (h *VMCreate) ServeCatalog(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	clusterName, client, ok := h.resolveCatalogClient(w, r, identity)
	if !ok {
		return
	}

	data, err := h.loadCatalogData(r.Context(), client, clusterName)
	if err != nil {
		writeInternalError(w, "catalog data load failed", err)

		return
	}

	dto := buildCatalogDTO(clusterName, data)
	if !identity.IsAdmin && identity.Pool != "" && !identity.CreationBlocked {
		cfg, err := h.store.PreparedNetworks(r.Context(), clusterName)
		if err != nil {
			writeInternalError(w, "private network lookup failed", err)
			return
		}

		if claim := cfg.ForPool(identity.Pool); cfg.Enabled && !cfg.Pending && claim.VNet != "" {
			dto.PrivateNetwork = &privateNetworkView{Name: claim.Name, Subnet: claim.Subnet}
		}
	}

	if err := h.attachLimits(r.Context(), &dto, clusterName, identity); err != nil {
		writeInternalError(w, "policy read failed", err)

		return
	}

	writeJSON(w, http.StatusOK, dto)
}

// attachLimits fills the catalog's gabarit/quota/nodeCapacities so the
// detailed-mode wizard can show what the user is allowed and validate
// hardware/disk fields client-side before the server re-checks them
// (client bounds are a convenience only).
func (h *VMCreate) attachLimits(ctx context.Context, dto *catalogDTO, clusterName string, identity auth.Identity) error {
	if h.policy == nil {
		return nil
	}

	gabarit, err := h.policy.Gabarit(ctx, clusterName)
	if err != nil {
		return fmt.Errorf("read gabarit: %w", err)
	}

	dto.Gabarit = &catalogGabaritDTO{
		MaxSockets: gabarit.MaxSockets, MaxCores: gabarit.MaxCores, MaxMemoryMB: gabarit.MaxMemoryMB,
		MaxDiskPerVMGB: gabarit.MaxDiskPerVMGB, MaxDisksPerVM: gabarit.MaxDisksPerVM, MaxNetworkCards: gabarit.MaxNetworkCards,
		MaxSnapshots: gabarit.MaxSnapshots, IsolationVLANTag: gabarit.IsolationVLANTag,
		LeaseDays: gabarit.LeaseDays, LeaseGraceDays: gabarit.LeaseGraceDays,
	}

	quota, err := h.policy.Quota(ctx, clusterName, identity)
	if err != nil {
		return fmt.Errorf("read quota: %w", err)
	}

	dto.Quota = &catalogQuotaDTO{ResourceUsage: quota.ResourceUsage, Used: quota.Used, Allowed: quota.Allowed}

	dto.NodeCapacities = make([]catalogNodeCapacityDTO, 0, len(dto.Nodes))

	for _, node := range dto.Nodes {
		capacity, err := h.policy.NodeCapacity(ctx, clusterName, node)
		if err != nil {
			return fmt.Errorf("read node capacity for %q: %w", node, err)
		}

		if capacity.MaxVMs == 0 && capacity.MaxVCPUs == 0 && capacity.MaxRAMGB == 0 {
			continue // no capacité configured for this node - nothing to show
		}

		dto.NodeCapacities = append(dto.NodeCapacities, catalogNodeCapacityDTO{
			Node: node, MaxVMs: capacity.MaxVMs, MaxVCPUs: capacity.MaxVCPUs, MaxRAMGB: capacity.MaxRAMGB,
			MaxDiskGB: capacity.MaxDiskGB, UsedVMs: capacity.UsedVMs, UsedVCPUs: capacity.UsedVCPUs,
			UsedRAMGB: capacity.UsedRAMGB, UsedDiskGB: capacity.UsedDiskGB,
			PhysicalVCPUs: capacity.PhysicalVCPUs, PhysicalRAMGB: capacity.PhysicalRAMGB,
		})
	}

	return nil
}

func (h *VMCreate) resolveCatalogClient(w http.ResponseWriter, r *http.Request, identity auth.Identity) (string, cluster.Client, bool) {
	requested, allowed := vm.TargetCluster(identity, r.URL.Query().Get("cluster"))
	if !allowed {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)

		return "", nil, false
	}

	clusterName, ok := requireCluster(w, requested, h.clients)
	if !ok {
		return "", nil, false
	}

	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)

		return "", nil, false
	}

	return clusterName, client, true
}

// storageSnapshots tells whether new disks on a storage can be snapshotted, or
// nil when PVMSS cannot know: LVM depends on an option of the storage.
func storageSnapshots(storage cluster.Storage) *bool {
	if storage.PluginType == "lvm" {
		return nil
	}

	// PVMSS creates qcow2 disks wherever the storage needs them.
	support := cluster.StorageSnapshotSupport(storage.PluginType, cluster.DiskFormatQCOW2)
	if support == cluster.SnapshotUnknown {
		return nil
	}

	available := support == cluster.SnapshotSupported

	return &available
}
