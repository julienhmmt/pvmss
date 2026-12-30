package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
)

// createTarget bundles the per-cluster capabilities the create path needs,
// resolved from the request's own cluster (never the default client).
type createTarget struct {
	clusterName string
	creator     cluster.Creator
	writer      vm.HardwareUpdater
	freeSpace   vm.FreeSpaceChecker
}

// resolveCreateTarget resolves the effective cluster name from req.Cluster
// (defaulting the same way requireCluster does for the catalog route)
// plus that cluster's own Creator and HardwareUpdater - without this, VM
// creation ran through the default cluster's client regardless of which
// cluster the request named. The HardwareUpdater is needed for post-clone
// configuration.
func (h *VMCreate) resolveCreateTarget(ctx context.Context, w http.ResponseWriter, requestedCluster string) (createTarget, bool) {
	clusterName, ok := requireCluster(w, requestedCluster, h.clients)
	if !ok {
		return createTarget{}, false
	}

	if !h.creationOpen(ctx, w, clusterName) {
		return createTarget{}, false
	}

	client, err := h.clients.Client(clusterName)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)
		return createTarget{}, false
	}

	target, err := newCreateTarget(clusterName, client)
	if err != nil {
		SetError(w, err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return createTarget{}, false
	}

	return target, true
}

func newCreateTarget(clusterName string, client cluster.Client) (createTarget, error) {
	creator, ok := client.(cluster.Creator)
	if !ok {
		return createTarget{}, errors.New("cluster client does not implement Creator")
	}

	writer, ok := client.(vm.HardwareUpdater)
	if !ok {
		return createTarget{}, errors.New("cluster client does not implement HardwareUpdater")
	}

	// cluster.Client always carries StorageFreeSpace.
	return createTarget{clusterName: clusterName, creator: creator, writer: writer, freeSpace: client}, nil
}

// creationOpen refuses create and clone on a cluster the admin closed.
func (h *VMCreate) creationOpen(ctx context.Context, w http.ResponseWriter, clusterName string) bool {
	if h.store == nil {
		return true
	}

	row, err := h.store.GetCluster(ctx, clusterName)
	if errors.Is(err, sql.ErrNoRows) {
		return true // a cluster with no row stays open
	}

	if err != nil {
		SetError(w, err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return false
	}

	if !row.VMCreationEnabled {
		writeAPIError(w, http.StatusForbidden, "vm_creation_disabled", "vm creation is disabled on this cluster")
		return false
	}

	return true
}

func (h *VMCreate) clientFor(clusterName string) (cluster.Client, error) {
	if h.clients != nil {
		return h.clients.Client(clusterName)
	}

	return nil, cluster.ErrClusterNotFound
}

func vmCapableStorage(storage catalog.Storage, available []cluster.Storage) (cluster.Storage, bool) {
	for _, candidate := range available {
		if candidate.Name == storage.Name && candidate.Node == storage.Node && cluster.IsVMCapableStorage(candidate) {
			return candidate, true
		}
	}

	return cluster.Storage{}, false
}

// isoDiscoveryKey is a composite map key for ISOs, avoiding string-concat
// collisions when a storage or file contains ":".
type isoDiscoveryKey struct {
	Node    string
	Storage string
	File    string
}

// catalogBridgeDTOs dedupes by (name, node) - the same bridge name can be
// approved on more than one node, and each is a distinct, independently
// selectable option (bridge approval is per-node, like storage). live carries
// the cluster's current network config, which is where the description
// (Proxmox "comments" field) actually lives - catalog_bridges only stores
// the approval, not the comment. Bridges absent from live (orphan approvals
// whose bridge Proxmox no longer reports) are dropped so users never see a
// bridge they cannot actually use.
func catalogBridgeDTOs(bridges []catalog.Bridge, live []cluster.Bridge) []catalogBridgeDTO {
	type key struct{ name, node string }

	commentByKey := make(map[key]string, len(live))

	liveByKey := make(map[key]bool, len(live))
	for _, bridge := range live {
		commentByKey[key{bridge.Name, bridge.Node}] = bridge.Comment
		liveByKey[key{bridge.Name, bridge.Node}] = true
	}

	out := make([]catalogBridgeDTO, 0, len(bridges))
	seen := make(map[key]struct{}, len(bridges))

	for _, bridge := range bridges {
		k := key{bridge.Name, bridge.Node}
		if _, exists := seen[k]; exists {
			continue
		}

		if !liveByKey[k] {
			continue
		}

		seen[k] = struct{}{}
		out = append(out, catalogBridgeDTO{Name: bridge.Name, Node: bridge.Node, Comment: commentByKey[k]})
	}

	return out
}

// writeCreateFailure maps vm.Create's sentinel errors to the contract's
// status codes and error codes.
func (h *VMCreate) writeCreateFailure(w http.ResponseWriter, err error) {
	if !createErrors.write(w, err) {
		writeInternalError(w, "vm create failed", err)
	}
}

// createErrors are the refusals of a VM creation or clone.
var createErrors = errorTable{
	{err: vm.ErrBridgeNotApproved, status: http.StatusBadRequest, code: "bridge_not_approved"},
	{err: store.ErrNetworkUnavailable, status: http.StatusConflict, code: "private_network_unavailable"},
	{err: cluster.ErrUnsafeZone, status: http.StatusConflict, code: "private_network_unavailable"},
	{err: vm.ErrNetworkCardsExceedLimit, status: http.StatusBadRequest, code: "network_cards_exceed_limit"},
	{err: vm.ErrPrivilegeLookup, status: http.StatusServiceUnavailable, code: "privileges_unavailable", message: "cannot verify VM creation privileges", log: "cluster create failed"},
	{err: vm.ErrAdminCannotCreate, status: http.StatusForbidden, code: "admin_cannot_create", message: "administrators cannot create VMs"},
	{err: vm.ErrNoPool, status: http.StatusForbidden, code: "no_pool", message: "this account cannot own VMs"},
	{err: vm.ErrShuttingDown, status: http.StatusServiceUnavailable, code: "shutting_down", message: "PVMSS is restarting, retry in a minute"},
	{err: policy.ErrInventoryNotReady, status: http.StatusServiceUnavailable, code: "inventory_not_ready", message: "inventory is still loading, retry in a few seconds"},
	{err: policy.ErrResourceQuota, status: http.StatusBadRequest, code: "resource_quota_exceeded"},
	{err: policy.ErrQuotaExceeded, status: http.StatusBadRequest, code: "quota_exceeded"},
	{err: policy.ErrGabaritExceeded, status: http.StatusBadRequest, code: "gabarit_exceeded"},
	{err: policy.ErrNodeCapacityExceeded, status: http.StatusBadRequest, code: "capacity_exceeded"},
	invalidVMName,
	{err: vm.ErrNameTaken, status: http.StatusBadRequest, code: "name_taken"},
	{err: vm.ErrOutOfRange, status: http.StatusBadRequest, code: "out_of_range"},
	{err: vm.ErrNotApproved, status: http.StatusBadRequest, code: "not_approved"},
	{err: vm.ErrInvalidSource, status: http.StatusBadRequest, code: "invalid_source"},
	{err: vm.ErrInvalidRequest, status: http.StatusBadRequest, code: codeInvalidRequest},
	{err: vm.ErrInvalidCloudInit, status: http.StatusBadRequest, code: "invalid_cloudinit"},
	{err: vm.ErrDiskReduction, status: http.StatusBadRequest, code: "disk_reduction"},
	{err: vm.ErrBusFull, status: http.StatusBadRequest, code: "bus_full"},
	{err: vm.ErrInsufficientDiskSpace, status: http.StatusBadRequest, code: "insufficient_disk_space"},
	{err: vm.ErrVMIDRangeExhausted, status: http.StatusConflict, code: "vmid_range_exhausted", message: "every VMID of the configured range is in use on this cluster"},
	{err: vm.ErrNoFreeAddress, status: http.StatusConflict, code: "no_free_address", message: "every address of this network's range is in use"},
	// cluster_error passes the full error chain (no message):
	// the Proxmox rejection text ("'import-from' requires special syntax", "has wrong type 'iso'",
	// ...) is the only way to diagnose a 502 from the
	// browser, and the frontend surfaces it after the localized prefix.
	{err: vm.ErrClusterCreate, status: http.StatusBadGateway, code: codeClusterError, log: "cluster create failed"},
}
