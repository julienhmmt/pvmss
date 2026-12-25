package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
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
// (defaulting the same way ResolveClusterParam does for the catalog route)
// plus that cluster's own Creator and HardwareUpdater - without this, VM
// creation ran through the default cluster's client regardless of which
// cluster the request named. The HardwareUpdater is needed for post-clone
// configuration.
func (h *VMCreate) resolveCreateTarget(ctx context.Context, w http.ResponseWriter, requestedCluster string) (createTarget, bool) {
	clusterName, err := ResolveClusterValue(requestedCluster, h.clients)
	if err != nil {
		status, code, message := clusterParamError(err)
		h.writeCreateError(w, status, code, message)

		return createTarget{}, false
	}

	if !h.creationOpen(ctx, w, clusterName) {
		return createTarget{}, false
	}

	if h.clients == nil {
		writer, _ := h.creator.(vm.HardwareUpdater)
		freeSpace, _ := h.creator.(vm.FreeSpaceChecker)

		return createTarget{clusterName: clusterName, creator: h.creator, writer: writer, freeSpace: freeSpace}, true
	}

	client, err := h.clients.Client(clusterName)
	if err != nil {
		h.writeCreateError(w, http.StatusNotFound, "not_found", msgClusterNotFound)
		return createTarget{}, false
	}

	creator, ok := client.(cluster.Creator)
	if !ok {
		SetError(w, errors.New("cluster client does not implement Creator"))
		h.writeCreateError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return createTarget{}, false
	}

	writer, ok := client.(vm.HardwareUpdater)
	if !ok {
		SetError(w, errors.New("cluster client does not implement HardwareUpdater"))
		h.writeCreateError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return createTarget{}, false
	}

	// cluster.Client always carries StorageFreeSpace.
	freeSpace := vm.FreeSpaceChecker(client)

	return createTarget{clusterName: clusterName, creator: creator, writer: writer, freeSpace: freeSpace}, true
}

// creationOpen refuses create and clone on a cluster the admin closed.
func (h *VMCreate) creationOpen(ctx context.Context, w http.ResponseWriter, clusterName string) bool {
	if h.store == nil {
		return true
	}

	row, err := h.store.GetCluster(ctx, clusterName)
	if errors.Is(err, sql.ErrNoRows) {
		return true // env-seeded or fake clusters with no row stay open
	}

	if err != nil {
		SetError(w, err)
		h.writeCreateError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return false
	}

	if !row.VMCreationEnabled {
		h.writeCreateError(w, http.StatusForbidden, "vm_creation_disabled", "vm creation is disabled on this cluster")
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
	if status, code, message, ok := mapCreateError(err); ok {
		if code == "cluster_error" || errors.Is(err, vm.ErrPrivilegeLookup) {
			SetErrorMsg(w, "cluster create failed", err)
		}

		h.writeCreateError(w, status, code, message)

		return
	}

	SetErrorMsg(w, "vm create failed", err)
	h.writeCreateError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
}

// createErrorMapping pairs a sentinel error with its HTTP status, error code,
// and message. An empty message means safeClientMessage(err): the error's own
// text, except that transport failures never reach the client.
type createErrorMapping struct {
	err     error
	status  int
	code    string
	message string // empty → err.Error()
}

// createErrorMappings is the table writeCreateFailure consults. Order matters
// only for errors.Is precedence, which is identity-based here.
var createErrorMappings = []createErrorMapping{
	{vm.ErrPrivilegeLookup, http.StatusServiceUnavailable, "privileges_unavailable", "cannot verify VM creation privileges"},
	{vm.ErrAdminCannotCreate, http.StatusForbidden, "admin_cannot_create", "administrators cannot create VMs"},
	{vm.ErrNoPool, http.StatusForbidden, "no_pool", "this account cannot own VMs"},
	{policy.ErrInventoryNotReady, http.StatusServiceUnavailable, "inventory_not_ready", "inventory is still loading, retry in a few seconds"},
	{policy.ErrQuotaExceeded, http.StatusBadRequest, "quota_exceeded", ""},
	{policy.ErrGabaritExceeded, http.StatusBadRequest, "gabarit_exceeded", ""},
	{policy.ErrNodeCapacityExceeded, http.StatusBadRequest, "capacity_exceeded", ""},
	{vm.ErrInvalidName, http.StatusBadRequest, "invalid_name", "name must be a valid hostname (lowercase alphanumeric and hyphen, no leading/trailing hyphen, max 63 chars)"},
	{vm.ErrNameTaken, http.StatusBadRequest, "name_taken", ""},
	{vm.ErrOutOfRange, http.StatusBadRequest, "out_of_range", ""},
	{vm.ErrNotApproved, http.StatusBadRequest, "not_approved", ""},
	{vm.ErrInvalidSource, http.StatusBadRequest, "invalid_source", ""},
	{vm.ErrInvalidRequest, http.StatusBadRequest, codeInvalidRequest, ""},
	{vm.ErrInvalidCloudInit, http.StatusBadRequest, "invalid_cloudinit", ""},
	{vm.ErrDiskReduction, http.StatusBadRequest, "disk_reduction", ""},
	{vm.ErrBusFull, http.StatusBadRequest, "bus_full", ""},
	{vm.ErrInsufficientDiskSpace, http.StatusBadRequest, "insufficient_disk_space", ""},
	{vm.ErrVMIDRangeExhausted, http.StatusConflict, "vmid_range_exhausted", "every VMID of the configured range is in use on this cluster"},
	{vm.ErrNoFreeAddress, http.StatusConflict, "no_free_address", "every address of this network's range is in use"},
	// cluster_error passes the full error chain (empty message → err.Error()):
	// the Proxmox rejection text ("'import-from' requires special syntax", "has wrong type 'iso'",
	// ...) is the only way to diagnose a 502 from the
	// browser, and the frontend surfaces it after the localized prefix.
	{vm.ErrClusterCreate, http.StatusBadGateway, "cluster_error", ""},
}

// mapCreateError returns the HTTP status, code, and message for a known
// sentinel error, or (0, "", "", false) for an unrecognized error.
func mapCreateError(err error) (int, string, string, bool) {
	for _, m := range createErrorMappings {
		if errors.Is(err, m.err) {
			msg := m.message
			if msg == "" {
				msg = safeClientMessage(err, msgClusterUnavailable)
			}

			return m.status, m.code, msg, true
		}
	}

	return 0, "", "", false
}

func (h *VMCreate) writeCreateJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		SetErrorMsg(w, "failed to marshal response", err)
		h.writeCreateError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return
	}

	if err := writeJSON(w, status, body); err != nil {
		h.log.Warn("failed to write response", "component", "httpapi", "error", err)
	}
}

func (h *VMCreate) writeCreateError(w http.ResponseWriter, status int, code, message string) {
	if err := writeClusterError(w, status, code, message); err != nil {
		h.log.Warn("failed to write error response", "component", "httpapi", "code", code, "error", err)
	}
}
