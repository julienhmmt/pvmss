package httpapi

import (
	"log/slog"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strings"
)

// VMDetail serves the four VM-detail endpoints, all gated by the same
// vm.Resolve(): GET /vms/:cluster/:vmid (detail),
// POST /vms/:cluster/:vmid/actions (power), DELETE /vms/:cluster/:vmid (delete),
// PATCH /vms/:cluster/:vmid (rename/description). 403/404 semantics are
// byte-identical across all four (contracts behavioural rule).
type VMDetail struct {
	resolver   vm.ClusterIndexResolver
	auth       *Auth
	clients    cluster.ClientProvider
	store      *store.Store
	refreshers ClusterRefresherResolver
	policy     *policy.Policy
	log        *slog.Logger
}

// ServeHTTP dispatches to the sub-handlers.
func (h *VMDetail) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.dispatchBySuffix(w, r) {
		return
	}

	h.dispatchByMethod(w, r)
}

// dispatchBySuffix routes sub-resource paths identified by their URL suffix
// (e.g. /hardware-options, /disks, /status). Returns true when the request
// was handled, false when it should fall through to the method-based switch.
func (h *VMDetail) dispatchBySuffix(w http.ResponseWriter, r *http.Request) bool {
	cases := []struct {
		suffix  string
		handler func(http.ResponseWriter, *http.Request)
	}{
		{"/hardware-options", h.handleHardwareOptions},
		{"/boot-cdrom", h.handleBootCDROM},
		{"/cdrom", h.handleCDROM},
		{"/network", h.handleNetwork},
		{"/private-network", h.handleNetwork},
		{"/hardware", h.handleHardware},
		{"/serial", h.handleEnableSerial},
		{"/retrofit-seabios", h.handleRetrofitSeaBIOS},
		{"/audit", h.handleAudit},
		{"/status", h.handleStatus},
		{"/lease", h.handleLease},
	}

	for _, c := range cases {
		if strings.HasSuffix(r.URL.Path, c.suffix) {
			c.handler(w, r)
			return true
		}
	}

	// /disks and the per-disk routes (which carry a diskKey path value) share
	// the disk handler.
	if strings.HasSuffix(r.URL.Path, "/disks") || r.PathValue("diskKey") != "" {
		h.handleDisk(w, r)
		return true
	}

	return false
}

func (h *VMDetail) dispatchByMethod(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleGet(w, r)
	case http.MethodPost:
		h.handleAction(w, r)
	case http.MethodDelete:
		h.handleDelete(w, r)
	case http.MethodPatch:
		h.handlePatch(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE, PATCH")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", msgMethodNotAllowed)
	}
}

// VMDetailDeps groups the shared dependencies for constructing a VMDetail
// handler.
type VMDetailDeps struct {
	Source     inventory.LookupSource
	Auth       *Auth
	Clients    cluster.ClientProvider
	Store      *store.Store
	Refreshers ClusterRefresherResolver
	Log        *slog.Logger
}

// NewVMDetailWithRegistry creates the handler. Every index, client and
// refresher is resolved per request from the :cluster path value, never bound
// once at startup.
func NewVMDetailWithRegistry(deps VMDetailDeps, service *policy.Policy) *VMDetail {
	return &VMDetail{
		resolver: registryResolver{registry: depsSourceRegistry(deps.Source)}, refreshers: deps.Refreshers,
		auth: deps.Auth, store: deps.Store, policy: service, clients: deps.Clients, log: deps.Log,
	}
}

// index resolves the current Index for clusterName, writing the appropriate
// error response on failure.
func (h *VMDetail) index(w http.ResponseWriter, clusterName string) (*inventory.Index, bool) {
	return loadClusterIndex(w, h.resolver, clusterName)
}

// writerFor resolves the cluster.Writer for clusterName, writing a 404 on an
// unknown cluster name.
func (h *VMDetail) writerFor(w http.ResponseWriter, clusterName string) (cluster.Writer, bool) {
	writer, err := resolveCapability[cluster.Writer](h.clients, clusterName, "Writer")
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return nil, false
	}

	return writer, true
}

type vmWriteContext struct {
	identity    auth.Identity
	clusterName string
	vmid        int
	index       *inventory.Index
	writer      cluster.Writer
}

func (h *VMDetail) resolveWriteContext(w http.ResponseWriter, r *http.Request) (vmWriteContext, bool) {
	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return vmWriteContext{}, false
	}

	clusterName, vmid, ok := h.parsePath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidVMPath)
		return vmWriteContext{}, false
	}

	index, ok := h.index(w, clusterName)
	if !ok {
		return vmWriteContext{}, false
	}

	writer, ok := h.writerFor(w, clusterName)
	if !ok {
		return vmWriteContext{}, false
	}

	return vmWriteContext{identity: identity, clusterName: clusterName, vmid: vmid, index: index, writer: writer}, true
}

func (h *VMDetail) writeRefreshedEntity(w http.ResponseWriter, r *http.Request, identity auth.Identity, clusterName string, vmid int) {
	refreshed, ok := h.index(w, clusterName)
	if !ok {
		return
	}

	entity, err := vm.Resolve(refreshed, identity, clusterName, vmid, h.store)
	if err != nil {
		writeResolveError(w, err)
		return
	}

	h.writeEntity(w, r, entity)
}

// statusReaderFor resolves the cluster.VMStatusReader for clusterName. Returns
// nil when no reader is available (single-cluster mode without one, or the
// cluster client doesn't implement VMStatusReader) - callers that need
// escalation fall back to the immediate-shutdown path.
func (h *VMDetail) statusReaderFor(clusterName string) cluster.VMStatusReader {
	reader, err := resolveCapability[cluster.VMStatusReader](h.clients, clusterName, "VMStatusReader")
	if err != nil {
		return nil
	}

	return reader
}

// guestNetReaderFor resolves the cluster.GuestNetworkReader for clusterName.
// Returns nil when unavailable - the IP column is best-effort, an absent
// reader means "no live addresses", never an error.
func (h *VMDetail) guestNetReaderFor(clusterName string) cluster.GuestNetworkReader {
	reader, err := resolveCapability[cluster.GuestNetworkReader](h.clients, clusterName, "GuestNetworkReader")
	if err != nil {
		return nil
	}

	return reader
}

type vmDetailDTO struct {
	PrivateNetwork *privateNetworkView   `json:"privateNetwork,omitempty"`
	Cluster        string                `json:"cluster"`
	VMID           int                   `json:"vmid"`
	Name           string                `json:"name"`
	Node           string                `json:"node"`
	Pool           string                `json:"pool"`
	Status         string                `json:"status"`
	Tags           []string              `json:"tags"`
	Resources      *policy.ResourceUsage `json:"resources,omitempty"`
	// OSType is Proxmox's kernel family ("l26", "win11"), not a distribution.
	OSType      string             `json:"ostype"`
	CPUCores    int                `json:"cpuCores"`
	MemoryTotal int64              `json:"memoryTotal"`
	DiskTotal   int64              `json:"diskTotal"`
	Sockets     int                `json:"sockets"`
	Cores       int                `json:"cores"`
	Disks       []cluster.Disk     `json:"disks"`
	CDROM       cluster.CDROMState `json:"cdrom"`
	// BootOrder mirrors the VM's persistent boot=order=... key ("ide2",
	// "scsi0", ...). The Connect tab reads it to tell an ISO-first boot
	// (installation still in progress) from a disk-first boot even while an
	// ISO remains attached.
	BootOrder         []string                   `json:"bootOrder,omitempty"`
	NetworkInterfaces []cluster.NetworkInterface `json:"networkInterfaces"`
	HasSerial         bool                       `json:"hasSerial"`
	Keyboard          string                     `json:"keyboard,omitempty"`
	UptimeSeconds     int64                      `json:"uptimeSeconds,omitempty"`
	Description       string                     `json:"description,omitempty"`
	DescriptionHTML   string                     `json:"descriptionHtml,omitempty"`
	// Lock carries the live Proxmox lock name ("snapshot-delete", "backup",
	// ...) from a best-effort /status/current read - the page
	// shows a badge and the operator command to clear it. Empty when the VM
	// is unlocked or the live read failed.
	Lock string `json:"lock,omitempty"`
	// ExpiresAt is the lease expiry (RFC3339 UTC). Empty when the VM has no
	// lease: cluster leases off, or an administrator exempted it.
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Lease is the same lease read against the cluster policy. Absent when the
	// VM does not expire, including while the cluster has leases off.
	Lease *leaseDTO `json:"lease,omitempty"`
	// LeaseDays and LeaseGraceDays are what a copy of this VM would get;
	// absent when the cluster has leases off.
	LeaseDays      int `json:"leaseDays,omitempty"`
	LeaseGraceDays int `json:"leaseGraceDays,omitempty"`
	// GuestAgent explains why networkInterfaces[].ipAddresses is populated or
	// not, for a running VM: "disabled" (agent=0 in the VM config - known
	// without probing), "unreachable" (enabled but the agent did not answer
	// - not installed in the guest or still starting), "ok" (answered; IPs
	// may still be empty while DHCP is pending). Empty when the VM is not
	// running - the status field already explains it.
	GuestAgent string `json:"guestAgent,omitempty"`
}

type diskRequest struct {
	Bus     string `json:"bus"`
	Storage string `json:"storage"`
	SizeGB  int    `json:"sizeGB"`
}

type resizeDiskRequest struct {
	SizeGB int `json:"sizeGB"`
}

type cdromRequest struct {
	Action   string `json:"action"`
	ISOVolID string `json:"isoVolId,omitempty"`
}

type networkRequest struct {
	Interfaces []networkInterfaceRequest `json:"interfaces"`
}

type networkInterfaceRequest struct {
	Index    int    `json:"index"`
	Bridge   string `json:"bridge"`
	Model    string `json:"model"`
	VLAN     *int   `json:"vlan"`
	RateMbps *int   `json:"rateMbps"`
}

type hardwareRequest struct {
	Sockets  *int      `json:"sockets"`
	Cores    *int      `json:"cores"`
	MemoryMB *int      `json:"memoryMB"`
	Tags     *[]string `json:"tags"`
}

type hardwareOptionsDTO struct {
	Storages []hardwareStorageDTO `json:"storages"`
	Bridges  []hardwareBridgeDTO  `json:"bridges"`
	ISOs     []hardwareISODTO     `json:"isos"`
	Tags     []hardwareTagDTO     `json:"tags"`
	Limits   vmLimitsDTO          `json:"limits"`
}

// hardwareTagDTO is one admin-curated tag offered to the VM tag picker.
// The protected pvmss tag is excluded - users cannot toggle it.
type hardwareTagDTO struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type hardwareStorageDTO struct {
	Node    string `json:"node"`
	Storage string `json:"storage"`
	Type    string `json:"type"`
	// Snapshots is absent when only Proxmox can tell.
	Snapshots *bool `json:"snapshots,omitempty"`
}

type hardwareBridgeDTO struct {
	Node   string `json:"node"`
	Bridge string `json:"bridge"`
	// Comment is the description set in Proxmox.
	Comment string `json:"comment,omitempty"`
}

type hardwareISODTO struct {
	VolID     string `json:"volId"`
	Node      string `json:"node"`
	Storage   string `json:"storage"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
}

type vmLimitsDTO struct {
	MaxSockets        int            `json:"maxSockets"`
	MaxCores          int            `json:"maxCores"`
	MaxMemoryMB       int            `json:"maxMemoryMB"`
	MaxDiskPerVMGB    int            `json:"maxDiskPerVMGB"`
	MaxDisksPerVM     int            `json:"maxDisksPerVM"`
	MaxNetworkCards   int            `json:"maxNetworkCards"`
	RemainingBusSlots map[string]int `json:"remainingBusSlots"`
}

type actionRequest struct {
	Action string `json:"action"`
	// Force authorizes shutdown to skip the ACPI request and stop directly.
	// Only meaningful for shutdown; ignored for other actions.
	Force bool `json:"force"`
}

type actionResponse struct {
	Status string `json:"status"`
	Upid   string `json:"upid,omitempty"`
	// EjectedISO is set when start ejected a disabled or missing ISO first.
	EjectedISO *vm.EjectedISO `json:"ejectedIso,omitempty"`
}

type deleteResponse struct {
	Status string `json:"status"`
}

type patchRequest struct {
	Name string `json:"name"`
	// Description is a pointer so "" (clear it) differs from absent.
	Description *string `json:"description"`
}
