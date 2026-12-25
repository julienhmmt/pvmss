package httpapi

import (
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/vm"
	"time"
)

func (h *VMDetail) handleDisk(w http.ResponseWriter, r *http.Request) {
	wctx, ok := h.resolveWriteContext(w, r)
	if !ok {
		return
	}

	resources, err := catalog.ApprovedResources(r.Context(), h.store, wctx.clusterName)
	if err != nil {
		writeInternalError(w, msgHardwareCatalogFailed, err)

		return
	}

	freeSpace, _ := wctx.writer.(vm.FreeSpaceChecker)
	deps := vm.DiskDependencies{
		Index:       wctx.index,
		Actor:       wctx.identity,
		ClusterName: wctx.clusterName,
		VMID:        wctx.vmid,
		Writer:      wctx.writer,
		FreeSpace:   freeSpace,
		Resources:   resources,
		Policy:      h.policy,
		Audit:       h.store,
		Refresher:   refresherOrMissing(h.refreshers, wctx.clusterName),
	}

	switch r.Method {
	case http.MethodPost:
		h.handleDiskCreate(w, r, deps, wctx.vmid)
	case http.MethodPut:
		h.handleDiskResize(w, r, deps, wctx.identity, wctx.clusterName, wctx.vmid)
	case http.MethodDelete:
		h.handleDiskDelete(w, r, deps, r.PathValue("diskKey"))
	default:
		w.Header().Set("Allow", "POST, PUT, DELETE")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", msgMethodNotAllowed)
	}
}

func (h *VMDetail) handleDiskCreate(w http.ResponseWriter, r *http.Request, deps vm.DiskDependencies, _ int) {
	var request diskRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	disk, err := vm.AddDisk(r.Context(), deps, cluster.DiskBus(request.Bus), request.Storage, request.SizeGB)
	if err != nil {
		writeVMError(w, err, diskErrors, "vm disk operation failed")
		return
	}

	writeJSON(w, http.StatusOK, disk)
}

// handleDiskResize grows an existing disk from a PUT body, then re-resolves the
// VM to return the updated disk.
func (h *VMDetail) handleDiskResize(w http.ResponseWriter, r *http.Request, deps vm.DiskDependencies, identity auth.Identity, clusterName string, vmid int) {
	// The resize waits for its Proxmox task (up to 60 s), past the 10 s
	// server WriteTimeout.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(hardwareWriteDeadline))

	var request resizeDiskRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	if err := vm.ResizeDisk(r.Context(), deps, r.PathValue("diskKey"), request.SizeGB); err != nil {
		writeVMError(w, err, diskErrors, "vm disk operation failed")
		return
	}

	refreshed, ok := h.index(w, clusterName)
	if !ok {
		return
	}

	entity, err := vm.Resolve(refreshed, identity, clusterName, vmid, h.store)
	if err != nil {
		writeResolveError(w, err)
		return
	}

	for _, disk := range entity.Disks {
		if disk.Key == r.PathValue("diskKey") {
			writeJSON(w, http.StatusOK, disk)
			return
		}
	}

	writeVMError(w, vm.ErrDiskNotFound, diskErrors, "vm disk operation failed")
}

func (h *VMDetail) handleDiskDelete(w http.ResponseWriter, r *http.Request, deps vm.DiskDependencies, diskKey string) {
	if err := vm.DeleteDisk(r.Context(), deps, diskKey); err != nil {
		writeVMError(w, err, diskErrors, "vm disk operation failed")
		return
	}

	writeJSON(w, http.StatusOK, deleteResponse{Status: "deleted"})
}

// handleBootCDROM serves POST /vms/:cluster/:vmid/boot-cdrom: a one-time boot
// from the mounted CD-ROM. The VM must be stopped - the UI shuts a running VM
// down first (confirm dialog) and calls this once it is stopped. The server
// sets the CD-first boot order, starts the VM, and restores the original boot
// order once the guest is up (one-time semantics).
func (h *VMDetail) handleBootCDROM(w http.ResponseWriter, r *http.Request) {
	wctx, ok := h.resolveWriteContext(w, r)
	if !ok {
		return
	}

	if err := vm.BootFromCDROM(r.Context(), vm.BootDependencies{
		Index:        wctx.index,
		Actor:        wctx.identity,
		ClusterName:  wctx.clusterName,
		VMID:         wctx.vmid,
		Writer:       wctx.writer,
		Audit:        h.store,
		Refresher:    refresherOrMissing(h.refreshers, wctx.clusterName),
		StatusReader: h.statusReaderFor(wctx.clusterName),
	}); err != nil {
		writeVMError(w, err, bootCDROMErrors, "vm boot-cdrom failed")
		return
	}

	writeJSON(w, http.StatusOK, actionResponse{Status: "accepted"})
}

func (h *VMDetail) handleCDROM(w http.ResponseWriter, r *http.Request) {
	wctx, ok := h.resolveWriteContext(w, r)
	if !ok {
		return
	}

	resources, err := catalog.ApprovedResources(r.Context(), h.store, wctx.clusterName)
	if err != nil {
		writeInternalError(w, msgHardwareCatalogFailed, err)

		return
	}

	var request cdromRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	state, err := vm.SetCDROM(r.Context(), vm.CDROMDependencies{
		Index:       wctx.index,
		Actor:       wctx.identity,
		ClusterName: wctx.clusterName,
		VMID:        wctx.vmid,
		Writer:      wctx.writer,
		Resources:   resources,
		Audit:       h.store,
		Refresher:   refresherOrMissing(h.refreshers, wctx.clusterName),
	}, request.Action, request.ISOVolID)
	if err != nil {
		writeVMError(w, err, cdromErrors, "vm cdrom operation failed")
		return
	}

	writeJSON(w, http.StatusOK, state)
}
