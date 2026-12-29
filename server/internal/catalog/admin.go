package catalog

import (
	"context"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"slices"
)

// NodeApproval is one discovered node with its admin approval state.
// Missing is true for a stored approval whose node Proxmox no longer reports
// - the row stays listed (greyed out) so the admin can remove it. Only
// disabled orphans are surfaced; enabled orphans are auto-removed since they
// would otherwise be offered to users on a node that no longer exists.
type NodeApproval struct {
	Name         string
	Status       string
	CPUCores     int
	CPUUsage     float64
	MemoryTotal  int64
	MemoryUsed   int64
	StorageTotal int64
	StorageUsed  int64
	VMCount      int
	Enabled      bool
	Missing      bool
}

// StorageApproval is one discovered storage with its admin approval state.
// Missing is true for a stored approval whose storage Proxmox no longer
// reports (see NodeApproval for the enabled-orphan auto-remove rule).
type StorageApproval struct {
	Name    string
	Node    string
	Type    string
	Total   int64
	Used    int64
	Enabled bool
	Missing bool
	// Shared marks a datastore every node sees: one row per cluster with Node
	// empty and NodeCount nodes. Approval fans out to all those nodes.
	Shared    bool
	NodeCount int
}

// BridgeApproval is one discovered bridge with its admin approval state.
// Missing is true for a stored approval whose bridge Proxmox no longer
// reports (see NodeApproval for the enabled-orphan auto-remove rule).
type BridgeApproval struct {
	VLANAware bool
	Type      string
	Name      string
	Node      string
	Active    bool
	Comment   string
	Enabled   bool
	Missing   bool
}

// ISOApproval is one discovered ISO with its admin approval state.
// Missing is true for a stored approval whose ISO file Proxmox no longer
// reports (see NodeApproval for the enabled-orphan auto-remove rule).
type ISOApproval struct {
	Storage   string
	Node      string
	File      string
	SizeBytes int64
	Enabled   bool
	Missing   bool
	// Shared marks one cluster-wide row for an ISO on shared storage: Node is
	// one node that sees it (an address for toggle/delete), NodeCount all of them.
	Shared    bool
	NodeCount int
}

// TemplateApproval is one discovered Proxmox template with its admin approval
// state. The admin sees all templates the cluster reports and
// toggles which are offered in the create wizard. Missing is true for a
// stored approval whose template Proxmox no longer reports - the
// row stays visible so the admin can remove it.
type TemplateApproval struct {
	VMID        int
	Node        string
	Name        string
	DiskStorage string
	DiskSizeGB  int
	DiskBus     string
	Enabled     bool
	Missing     bool
	// DiskUnreadable is true when the template's config read failed: the row is shown greyed out
	// and enabling is refused.
	DiskUnreadable bool
	// OverrideDiscovery is true when an admin pinned the editable fields.
	// The list then shows the stored (overridden) values
	// instead of the discovered ones and skips the drift write-back.
	OverrideDiscovery bool
	// DiskStorageApproved is true when the disk's (storage, node) pair is an
	// enabled catalog storage - the same check the clone path applies.
	DiskStorageApproved bool
	// Hardware and details mirror the discovered template. Description is the
	// pinned value when OverrideDiscovery is set, else the Proxmox description.
	Description       string
	OSType            string
	Tags              []string
	Agent             bool
	CloudInitCapable  bool
	Sockets           int
	Cores             int
	MemoryTotal       int64
	DiskCount         int
	DiskTotal         int64
	NetworkInterfaces []cluster.NetworkInterface
}

// AdminListNodes returns every node the cluster reports, unioned with its
// stored approval state. A node with no catalog row reports enabled=false
// (every resource, not only approved ones).
//
// Stored approvals whose node Proxmox no longer reports are orphans: an
// enabled orphan is auto-removed (it would otherwise be offered to users on a
// node that no longer exists), a disabled orphan is surfaced with Missing=true
// so the admin can remove it.
func AdminListNodes(ctx context.Context, st *store.Store, client cluster.Client, clusterName string) ([]NodeApproval, error) {
	snap, err := cluster.ReadTopology(ctx, client)
	if err != nil {
		return nil, err
	}

	enabledRows, err := st.CatalogNodesEnabled(ctx, clusterName)
	if err != nil {
		return nil, err
	}

	enabledByName := make(map[string]bool, len(enabledRows))
	discoveredByName := make(map[string]bool, len(snap.Nodes))

	for _, n := range enabledRows {
		enabledByName[n.Name] = n.Enabled
	}

	for _, node := range snap.Nodes {
		discoveredByName[node.Name] = true
	}

	vmCountByNode := make(map[string]int)
	for _, vm := range snap.VMs {
		vmCountByNode[vm.Node]++
	}

	out := make([]NodeApproval, 0, len(snap.Nodes)+len(enabledRows))
	for _, node := range snap.Nodes {
		out = append(out, NodeApproval{
			Name:         node.Name,
			Status:       string(node.Status),
			CPUCores:     node.CPUCores,
			CPUUsage:     node.CPUUsage,
			MemoryTotal:  node.MemoryTotal,
			MemoryUsed:   node.MemoryUsed,
			StorageTotal: node.StorageTotal,
			StorageUsed:  node.StorageUsed,
			VMCount:      vmCountByNode[node.Name],
			Enabled:      enabledByName[node.Name],
		})
	}

	if err := sweepOrphans(ctx, st, clusterName, orphanSweep[string, NodeApproval]{
		rows:       toOrphanRows(enabledRows, nodeOrphanRow),
		discovered: discoveredByName,
		remove:     removeNodeOrphan,
		missing:    missingNodeApproval,
		out:        &out,
	}); err != nil {
		return nil, err
	}

	return out, nil
}

// AdminListStorages returns every VM-capable storage the cluster reports,
// unioned with its stored approval state. Local storages get one row per
// (name, node); a shared storage gets ONE row (Node empty, Shared true) that
// is enabled when any of its per-node rows is. A shared storage approved on
// some nodes is extended to the nodes that have no approval row yet (nodes
// added later). Orphan approvals are handled as in AdminListNodes.
func AdminListStorages(ctx context.Context, st *store.Store, client cluster.Client, clusterName string) ([]StorageApproval, error) {
	snap, err := cluster.ReadTopology(ctx, client)
	if err != nil {
		return nil, err
	}

	enabledRows, err := st.CatalogStoragesEnabled(ctx, clusterName)
	if err != nil {
		return nil, err
	}

	enabledByKey, sharedEnabled := storageEnabledIndexes(enabledRows)

	discoveredByKey := make(map[nameNodeKey]bool, len(snap.Storages))
	sharedRows := make(map[string]*StorageApproval)
	sharedNodes := make(map[string][]string)
	out := make([]StorageApproval, 0, len(snap.Storages)+len(enabledRows))

	for _, storage := range snap.Storages {
		if !cluster.IsVMCapableStorage(storage) {
			continue
		}

		if cluster.IsSharedStorage(storage) {
			out = recordSharedStorage(out, sharedRows, sharedNodes, storage, sharedEnabled)
			continue
		}

		discoveredByKey[nameNodeKey{Name: storage.Name, Node: storage.Node}] = true
		out = append(out, StorageApproval{
			Name:    storage.Name,
			Node:    storage.Node,
			Type:    storage.Type,
			Total:   storage.Total,
			Used:    storage.Used,
			Enabled: enabledByKey[nameNodeKey{Name: storage.Name, Node: storage.Node}],
		})
	}

	sweepRows := nonSharedEnabledRows(enabledRows, sharedRows)

	if err := extendSharedApprovals(ctx, st, clusterName, sharedNodes, sharedEnabled, enabledByKey); err != nil {
		return nil, err
	}

	if err := sweepOrphans(ctx, st, clusterName, orphanSweep[nameNodeKey, StorageApproval]{
		rows:       toOrphanRows(sweepRows, storageOrphanRow),
		discovered: discoveredByKey,
		remove:     removeStorageOrphan,
		missing:    missingStorageApproval,
		out:        &out,
	}); err != nil {
		return nil, err
	}

	return out, nil
}

// storageEnabledIndexes builds the lookup maps for stored storage approvals:
// per (name, node) enabled flags plus a per-name OR used by shared rows.
func storageEnabledIndexes(rows []store.CatalogStorageEnabled) (map[nameNodeKey]bool, map[string]bool) {
	enabledByKey := make(map[nameNodeKey]bool, len(rows))
	sharedEnabled := make(map[string]bool)

	for _, s := range rows {
		enabledByKey[nameNodeKey{Name: s.Name, Node: s.Node}] = s.Enabled
		sharedEnabled[s.Name] = sharedEnabled[s.Name] || s.Enabled
	}

	return enabledByKey, sharedEnabled
}

// recordSharedStorage registers one shared-storage sighting: the first node
// reporting it appends the single Shared row, later nodes only bump NodeCount.
// Returns the (possibly grown) output slice.
func recordSharedStorage(out []StorageApproval, sharedRows map[string]*StorageApproval, sharedNodes map[string][]string, storage cluster.Storage, sharedEnabled map[string]bool) []StorageApproval {
	sharedNodes[storage.Name] = append(sharedNodes[storage.Name], storage.Node)
	if sharedRows[storage.Name] == nil {
		out = append(out, StorageApproval{
			Name: storage.Name, Type: storage.Type, Total: storage.Total, Used: storage.Used,
			Enabled: sharedEnabled[storage.Name], Shared: true,
		})
		sharedRows[storage.Name] = &out[len(out)-1]
	}

	sharedRows[storage.Name].NodeCount++

	return out
}

// nonSharedEnabledRows keeps the stored rows for the orphan sweep: shared
// rows stay out because a stale row for a removed node is harmless (the node
// is gone), and the storage itself is one row.
func nonSharedEnabledRows(rows []store.CatalogStorageEnabled, sharedRows map[string]*StorageApproval) []store.CatalogStorageEnabled {
	var sweepRows []store.CatalogStorageEnabled

	for _, row := range rows {
		if _, shared := sharedRows[row.Name]; !shared {
			sweepRows = append(sweepRows, row)
		}
	}

	return sweepRows
}

// extendSharedApprovals enables each approved shared storage on the nodes
// that report it but have no approval row yet (nodes added later).
func extendSharedApprovals(ctx context.Context, st *store.Store, clusterName string, sharedNodes map[string][]string, sharedEnabled map[string]bool, enabledByKey map[nameNodeKey]bool) error {
	for name, nodes := range sharedNodes {
		if !sharedEnabled[name] {
			continue
		}

		for _, node := range nodes {
			if _, exists := enabledByKey[nameNodeKey{Name: name, Node: node}]; exists {
				continue
			}

			if err := st.SetStorageEnabled(ctx, clusterName, name, node, true); err != nil {
				return err
			}
		}
	}

	return nil
}

// AdminListBridges returns every bridge the cluster reports, unioned with its
// stored approval state per (node, name) pair. Orphan approvals (bridge gone
// from Proxmox) are handled as in AdminListNodes.
func AdminListBridges(ctx context.Context, st *store.Store, client cluster.Client, clusterName string) ([]BridgeApproval, error) {
	discovered, err := client.ListBridges(ctx)
	if err != nil {
		return nil, err
	}

	private, err := st.PreparedNetworks(ctx, clusterName)
	if err != nil {
		return nil, err
	}

	if len(private.VNets) > 0 {
		discovered = slices.DeleteFunc(slices.Clone(discovered), func(b cluster.Bridge) bool { return private.Reserved(b.Name) })
	}

	enabledRows, err := st.CatalogBridgesEnabled(ctx, clusterName)
	if err != nil {
		return nil, err
	}

	enabledByKey := make(map[nameNodeKey]bool, len(enabledRows))
	discoveredByKey := make(map[nameNodeKey]bool, len(discovered))

	for _, b := range enabledRows {
		enabledByKey[nameNodeKey{Name: b.Name, Node: b.Node}] = b.Enabled
	}

	for _, bridge := range discovered {
		discoveredByKey[nameNodeKey{Name: bridge.Name, Node: bridge.Node}] = true
	}

	out := make([]BridgeApproval, 0, len(discovered)+len(enabledRows))
	for _, bridge := range discovered {
		out = append(out, BridgeApproval{
			Name:      bridge.Name,
			Node:      bridge.Node,
			Active:    bridge.Active,
			VLANAware: bridge.VLANAware,
			Type:      bridge.Type,
			Comment:   bridge.Comment,
			Enabled:   enabledByKey[nameNodeKey{Name: bridge.Name, Node: bridge.Node}],
		})
	}

	if err := sweepOrphans(ctx, st, clusterName, orphanSweep[nameNodeKey, BridgeApproval]{
		rows:       toOrphanRows(enabledRows, bridgeOrphanRow),
		discovered: discoveredByKey,
		remove:     removeBridgeOrphan,
		missing:    missingBridgeApproval,
		out:        &out,
	}); err != nil {
		return nil, err
	}

	return out, nil
}

// AdminListTemplates returns every Proxmox template the cluster reports,
// unioned with its stored approval state keyed by VMID.
// Discovery is the truth about a template's field values; the stored row is
// the truth about approval only. When they disagree, the list
// shows the discovered values and the stored row is reconciled with
// UpdateTemplate - a drift write, not a human mutation, so it is not audited.
// Stored rows with no discovered match are appended with Missing=true so the
// admin can see and remove an approval whose template was deleted in
// Proxmox.
func AdminListTemplates(ctx context.Context, st *store.Store, client cluster.Client, clusterName string) ([]TemplateApproval, error) {
	discovered, err := client.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}

	storedRows, err := st.CatalogTemplatesEnabled(ctx, clusterName)
	if err != nil {
		return nil, err
	}

	storedByVMID := make(map[int]store.CatalogTemplateEnabled, len(storedRows))
	for _, row := range storedRows {
		storedByVMID[row.VMID] = row
	}

	approvedStorage, err := approvedStorageKeys(ctx, st, clusterName)
	if err != nil {
		return nil, err
	}

	discoveredByVMID := make(map[int]bool, len(discovered))
	for _, tmpl := range discovered {
		discoveredByVMID[tmpl.VMID] = true
	}

	out := make([]TemplateApproval, 0, len(discovered)+len(storedRows))
	for _, tmpl := range discovered {
		approval, err := reconcileTemplateApproval(ctx, st, clusterName, tmpl, storedByVMID)
		if err != nil {
			return nil, err
		}

		approval.DiskStorageApproved = approvedStorage[nameNodeKey{Name: approval.DiskStorage, Node: approval.Node}]

		out = append(out, approval)
	}

	// Orphan approvals: the template is gone from Proxmox but the row (and
	// its enabled flag) lives on. Surface it so the admin can remove it -
	// otherwise it would be invisible yet still offered to users.
	for _, row := range storedRows {
		if discoveredByVMID[row.VMID] {
			continue
		}

		approval := newTemplateApproval(cluster.TemplateVM{
			VMID: row.VMID, Node: row.Node, Name: row.Name, DiskStorage: row.DiskStorage, DiskSizeGB: row.DiskSizeGB, DiskBus: row.DiskBus, DiskCount: row.DiskCount,
		})
		approval.Enabled = row.Enabled
		approval.Missing = true
		approval.OverrideDiscovery = row.OverrideDiscovery
		approval.Description = row.Description

		out = append(out, approval)
	}

	return out, nil
}
