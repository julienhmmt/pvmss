package httpapi

import (
	"context"
	"net/http"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/vm"
	"slices"
	"strings"
)

// retrofitErrors are the refusals of the SeaBIOS retrofit.
var retrofitErrors = errorTable{
	{err: vm.ErrRetrofitRefused, status: http.StatusConflict, code: "retrofit_refused"},
	{err: vm.ErrRetrofitRequiresConfirmation, status: http.StatusConflict, code: "retrofit_confirm_required"},
	{err: vm.ErrRetrofitRestartFailed, status: http.StatusInternalServerError, code: "retrofit_restart_failed"},
}

// writeRetrofitError maps a RetrofitToSeaBIOS failure to its HTTP response:
// refusals and the confirmation gate are 409s, a restart failure is a 500,
// anything unmapped is logged and reported as internal_error.
func writeRetrofitError(w http.ResponseWriter, err error) {
	if !vmAccessErrors.write(w, err) && !retrofitErrors.write(w, err) {
		writeInternalError(w, "retrofit seabios failed", err)
	}
}

// hardwareErrors are the refusals of a hardware change.
var hardwareErrors = errorTable{
	{err: vm.ErrEmptyHardwarePatch, status: http.StatusBadRequest, code: "empty_patch"},
	{err: vm.ErrNotApproved, status: http.StatusBadRequest, code: "not_approved"},
	{err: policy.ErrNodeCapacityExceeded, status: http.StatusBadRequest, code: "capacity_exceeded"},
	policyUnavailable,
	{err: policy.ErrResourceQuota, status: http.StatusBadRequest, code: "resource_quota_exceeded"},
	{err: vm.ErrHardwareExceedsLimit, status: http.StatusBadRequest, code: "hardware_exceeds_limit"},
	{err: vm.ErrShutdownTimeout, status: http.StatusConflict, code: "shutdown_timeout", message: "the VM did not shut down in time; nothing was changed"},
}

func (h *VMDetail) handleNetwork(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	clusterName, vmid, ok := h.parsePath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidVMPath)
		return
	}

	index, ok := h.index(w, clusterName)
	if !ok {
		return
	}

	writer, ok := h.writerFor(w, clusterName)
	if !ok {
		return
	}

	resources, err := catalog.ApprovedResources(r.Context(), h.store, clusterName)
	if err != nil {
		writeInternalError(w, msgHardwareCatalogFailed, err)

		return
	}

	deps := vm.NetworkDependencies{
		Index: index, Actor: identity, ClusterName: clusterName, VMID: vmid, Writer: writer,
		Store: h.store, Resources: resources, Policy: h.policy, Audit: h.store, Refresher: refresherOrMissing(h.refreshers, clusterName),
	}
	if strings.HasSuffix(r.URL.Path, "/private-network") {
		changePrivateNIC(w, r, deps)
		return
	}

	var request networkRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	interfaces := make([]cluster.NetworkInterface, 0, len(request.Interfaces))
	for _, iface := range request.Interfaces {
		interfaces = append(interfaces, cluster.NetworkInterface{
			Index: iface.Index, Bridge: iface.Bridge, Model: iface.Model, VLAN: iface.VLAN, RateMbps: iface.RateMbps,
		})
	}

	updated, err := vm.UpdateNetwork(r.Context(), deps, interfaces)
	if err != nil {
		writeVMError(w, err, networkErrors, "vm network operation failed")
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

// networkErrors are the refusals of a network change.
var networkErrors = errorTable{
	{err: vm.ErrBridgeNotApproved, status: http.StatusBadRequest, code: "bridge_not_approved"},
	{err: vm.ErrNetworkCardsExceedLimit, status: http.StatusBadRequest, code: "network_cards_exceed_limit"},
	policyUnavailable,
	{err: vm.ErrInvalidNetworkModel, status: http.StatusBadRequest, code: codeInvalidRequest},
	{err: vm.ErrInvalidNetworkIndex, status: http.StatusBadRequest, code: codeInvalidRequest},
	{err: vm.ErrDuplicateNetworkIndex, status: http.StatusBadRequest, code: codeInvalidRequest},
	{err: vm.ErrLastNetworkCard, status: http.StatusBadRequest, code: codeInvalidRequest},
}

// cdromErrors are the refusals of a CD-ROM change.
var cdromErrors = errorTable{
	{err: vm.ErrInvalidCDROMAction, status: http.StatusBadRequest, code: "invalid_action"},
	{err: vm.ErrISOVolumeNotApproved, status: http.StatusBadRequest, code: "iso_not_approved"},
}

// bootCDROMErrors are the refusals of a one-time CD-ROM boot.
var bootCDROMErrors = errorTable{
	{err: vm.ErrCDROMNotMounted, status: http.StatusConflict, code: "no_cdrom"},
	vmRunning,
}

// allowedTagNames loads the admin-curated tag allowlist for a cluster.
// ListTags lazily seeds the mandatory pvmss tag, so the allowlist
// is never empty on a healthy store.
func (h *VMDetail) allowedTagNames(ctx context.Context, clusterName string) ([]string, error) {
	tags, err := catalog.ListTags(ctx, h.store, nil, clusterName)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(tags))
	for _, tag := range tags {
		names = append(names, tag.Name)
	}

	return names, nil
}

func (h *VMDetail) handleHardwareOptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", msgMethodNotAllowed)

		return
	}

	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	clusterName, vmid, ok := h.parsePath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidVMPath)
		return
	}

	index, ok := h.index(w, clusterName)
	if !ok {
		return
	}

	entity, err := vm.Resolve(index, identity, clusterName, vmid, h.store)
	if err != nil {
		writeResolveError(w, err)
		return
	}

	resources, err := catalog.ApprovedResources(r.Context(), h.store, clusterName)
	if err != nil {
		writeInternalError(w, msgHardwareCatalogFailed, err)

		return
	}

	if h.policy == nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)
		return
	}

	gabarit, err := h.policy.Gabarit(r.Context(), clusterName)
	if err != nil {
		writeInternalError(w, "read gabarit failed", err)

		return
	}

	remaining := map[string]int{}

	for bus, capacity := range vm.BusCapacity() {
		used := 0

		for _, disk := range entity.Disks {
			if disk.Bus == bus {
				used++
			}
		}

		remaining[string(bus)] = capacity - used
	}

	tagDTOs, err := hardwareTagDTOs(r.Context(), h, clusterName)
	if err != nil {
		writeInternalError(w, msgHardwareCatalogFailed, err)

		return
	}

	writeJSON(w, http.StatusOK, hardwareOptionsDTO{
		Storages: hardwareStorages(resources.Storages, index),
		Bridges:  hardwareBridges(resources.Bridges, entity.Node, h.liveBridges(r.Context(), clusterName)),
		ISOs:     hardwareISOs(resources.ISOs),
		Tags:     tagDTOs,
		Limits: vmLimitsDTO{
			MaxSockets:        gabarit.MaxSockets,
			MaxCores:          gabarit.MaxCores,
			MaxMemoryMB:       gabarit.MaxMemoryMB,
			MaxDiskPerVMGB:    gabarit.MaxDiskPerVMGB,
			MaxDisksPerVM:     gabarit.MaxDisksPerVM,
			MaxNetworkCards:   gabarit.MaxNetworkCards,
			RemainingBusSlots: remaining,
		},
	})
}

// hardwareTagDTOs loads the cluster's admin-curated tags for the VM tag
// picker. The protected pvmss tag is excluded - users cannot toggle it.
func hardwareTagDTOs(ctx context.Context, h *VMDetail, clusterName string) ([]hardwareTagDTO, error) {
	tags, err := catalog.ListTags(ctx, h.store, nil, clusterName)
	if err != nil {
		return nil, err
	}

	dtOs := make([]hardwareTagDTO, 0, len(tags))
	for _, tag := range tags {
		if tag.Protected {
			continue
		}

		dtOs = append(dtOs, hardwareTagDTO{Name: tag.Name, Color: tag.Color})
	}

	return dtOs, nil
}

func hardwareStorages(storages []catalog.Storage, index *inventory.Index) []hardwareStorageDTO {
	result := make([]hardwareStorageDTO, 0, len(storages))
	for _, storage := range storages {
		available, ok := vmCapableStorage(storage, index.StoragesByNode[storage.Node])
		if !ok {
			continue
		}

		result = append(result, hardwareStorageDTO{Node: storage.Node, Storage: storage.Name, Type: available.Type, Snapshots: storageSnapshots(available)})
	}

	return result
}

// liveBridges reads the bridges from Proxmox. A failure only hides their comments.
func (h *VMDetail) liveBridges(ctx context.Context, clusterName string) []cluster.Bridge {
	client, err := resolveCapability[cluster.Client](h.clients, clusterName, "Client")
	if err != nil {
		return nil
	}

	bridges, err := client.ListBridges(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "bridge comments unavailable", "component", "httpapi", "cluster", clusterName, "error", err)
	}

	return bridges
}

func hardwareBridges(bridges []catalog.Bridge, node string, live []cluster.Bridge) []hardwareBridgeDTO {
	result := make([]hardwareBridgeDTO, 0, len(bridges))
	for _, bridge := range bridges {
		if bridge.Node == node {
			row := hardwareBridgeDTO{Node: bridge.Node, Bridge: bridge.Name}
			if i := slices.IndexFunc(live, func(b cluster.Bridge) bool { return b.Name == bridge.Name && b.Node == node }); i >= 0 {
				row.Comment = live[i].Comment
			}

			result = append(result, row)
		}
	}

	return result
}

func hardwareISOs(isos []catalog.ISO) []hardwareISODTO {
	result := make([]hardwareISODTO, 0, len(isos))
	seen := make(map[string]bool, len(isos))

	for _, iso := range isos {
		volID := iso.Storage + ":iso/" + iso.File
		// A shared-storage ISO has one approval row per node: offer it once.
		if seen[volID] {
			continue
		}

		seen[volID] = true
		result = append(result, hardwareISODTO{
			VolID: volID,
			Node:  iso.Node, Storage: iso.Storage, Name: iso.File,
		})
	}

	return result
}

// diskErrors are the refusals of a disk change.
var diskErrors = errorTable{
	{err: vm.ErrDiskNotFound, status: http.StatusNotFound, code: "disk_not_found"},
	policyUnavailable,
	clusterVMMissing,
	{err: vm.ErrClusterCreate, status: http.StatusBadGateway, code: codeClusterError, message: msgClusterRejected},
	{err: vm.ErrBootDiskProtected, status: http.StatusBadRequest, code: "boot_disk_protected", message: "the boot disk cannot be deleted"},
	{err: vm.ErrVMNotStopped, status: http.StatusBadRequest, code: "vm_not_stopped"},
	{err: vm.ErrDiskStorageNotApproved, status: http.StatusBadRequest, code: "storage_not_approved"},
	{err: policy.ErrNodeCapacityExceeded, status: http.StatusBadRequest, code: "capacity_exceeded"},
	{err: vm.ErrInsufficientDiskSpace, status: http.StatusBadRequest, code: "insufficient_disk_space"},
	{err: vm.ErrDiskSizeExceedsLimit, status: http.StatusBadRequest, code: "disk_size_exceeds_limit"},
	{err: policy.ErrGabaritExceeded, status: http.StatusBadRequest, code: "gabarit_exceeded"},
	{err: vm.ErrDiskSizeNotGreater, status: http.StatusBadRequest, code: "disk_size_not_greater"},
	{err: vm.ErrBusFull, status: http.StatusBadRequest, code: "bus_full"},
}

func changePrivateNIC(w http.ResponseWriter, r *http.Request, deps vm.NetworkDependencies) {
	var input struct {
		Attached *bool `json:"attached"`
	}
	if decodeJSON(w, r, &input) != nil || input.Attached == nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequestBody)
		return
	}

	cidr, err := vm.ChangePrivateNIC(r.Context(), deps, *input.Attached)
	if err != nil {
		if !vmAccessErrors.write(w, err) && !networkErrors.write(w, err) {
			privateFailure(w, err)
		}

		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"address": cidr})
}

type privateNetworkView struct {
	Name     string `json:"name"`
	Subnet   string `json:"subnet"`
	Bridge   string `json:"bridge,omitempty"`
	Address  string `json:"address,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

func (h *VMDetail) fillPrivateNetwork(r *http.Request, entity vm.Entity, dto *vmDetailDTO) error {
	if entity.Pool == "" || h.store == nil {
		return nil
	}

	cfg, err := h.store.PreparedNetworks(r.Context(), entity.Cluster)
	if err != nil {
		return err
	}

	claim := cfg.ForPool(entity.Pool)
	if claim.VNet == "" || cfg.Node != entity.Node {
		return nil
	}

	actor, err := h.auth.Principal(r)
	if err != nil {
		return err
	}

	view := &privateNetworkView{Name: claim.Name, Subnet: claim.Subnet, ReadOnly: actor.IsAdmin}

	attached := slices.ContainsFunc(entity.NetworkInterfaces, func(n cluster.NetworkInterface) bool { return n.Bridge == claim.VNet })
	if !attached {
		if cfg.Enabled && !cfg.Pending && !actor.IsAdmin && !actor.CreationBlocked {
			dto.PrivateNetwork = view
		}

		return nil
	}

	addresses, err := h.store.PrivateAddresses(r.Context(), entity.Cluster, claim)
	if err != nil {
		return err
	}

	view.Bridge = claim.VNet
	view.Address = addresses[entity.VMID]
	dto.PrivateNetwork = view

	return nil
}
