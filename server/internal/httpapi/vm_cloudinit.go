package httpapi

import (
	"log/slog"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/vm"
	"strconv"
)

// VMCloudInit serves the per-VM cloud-init read (SSH user for the Connect
// tab) and the login change.
type VMCloudInit struct {
	resolver vm.ClusterIndexResolver
	auth     *Auth
	clients  cluster.ClientProvider
	audit    vm.AuditRecorder
	log      *slog.Logger
}

// VMCloudInitDeps groups the dependencies for constructing a VMCloudInit
// handler. Index and client resolve per request from the :cluster path value.
type VMCloudInitDeps struct {
	Source  inventory.LookupSource
	Auth    *Auth
	Clients cluster.ClientProvider
	Audit   vm.AuditRecorder
	Log     *slog.Logger
}

// NewVMCloudInit creates the dedicated cloud-init handler.
func NewVMCloudInit(deps VMCloudInitDeps) *VMCloudInit {
	resolver := vm.ClusterIndexResolver(registryResolver{registry: depsSourceRegistry(deps.Source)})

	return &VMCloudInit{resolver: resolver, auth: deps.Auth, clients: deps.Clients, audit: deps.Audit, log: deps.Log}
}

// index resolves the current Index for clusterName, writing the appropriate
// error response on failure.
func (h *VMCloudInit) index(w http.ResponseWriter, clusterName string) (*inventory.Index, bool) {
	return loadClusterIndex(w, h.resolver, clusterName)
}

func (h *VMCloudInit) clientFor(w http.ResponseWriter, clusterName string) (vm.CloudInitReadWriter, bool) {
	client, err := resolveCapability[vm.CloudInitReadWriter](h.clients, clusterName, "CloudInitReadWriter")
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "cluster_not_found", msgClusterNotFound)
		return nil, false
	}

	return client, true
}

type cloudInitConfigDTO struct {
	User         string                  `json:"user"`
	SSHKeys      []string                `json:"sshKeys"`
	IPMode       cluster.CloudInitIPMode `json:"ipMode"`
	IPAddress    string                  `json:"ipAddress,omitempty"`
	Gateway      string                  `json:"gateway,omitempty"`
	DNSServer    string                  `json:"dnsServer,omitempty"`
	SearchDomain string                  `json:"searchDomain,omitempty"`
	// PasswordSet and LoginEditable drive the login form.
	PasswordSet   bool `json:"passwordSet"`
	LoginEditable bool `json:"loginEditable"`
}

// ServeHTTP serves the cloud-init routes.
func (h *VMCloudInit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.handleConfig(w, r)
}

func (h *VMCloudInit) handleConfig(w http.ResponseWriter, r *http.Request) {
	clusterName, vmid, ok := parseCloudInitPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidVMPath)
		return
	}

	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	switch r.Method {
	case http.MethodGet:
		h.getConfig(w, r, identity, clusterName, vmid)
	case http.MethodPut:
		h.putLogin(w, r, identity, clusterName, vmid)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", msgMethodNotAllowed)
	}
}

func (h *VMCloudInit) putLogin(w http.ResponseWriter, r *http.Request, actor auth.Identity, clusterName string, vmid int) {
	index, ok := h.index(w, clusterName)
	if !ok {
		return
	}

	client, ok := h.clientFor(w, clusterName)
	if !ok {
		return
	}

	var request vm.CloudInitRequest
	if err := decodeJSONLimit(w, r, &request, maxLoginRequestBytes); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	err := vm.UpdateCloudInitLogin(r.Context(), vm.CloudInitDependencies{
		Index: index, Actor: actor, ClusterName: clusterName, VMID: vmid, Client: client, Audit: h.audit,
	}, request)
	if err != nil {
		writeVMError(w, err, cloudInitErrors, "cloud-init login change failed")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *VMCloudInit) getConfig(w http.ResponseWriter, r *http.Request, actor auth.Identity, clusterName string, vmid int) {
	index, ok := h.index(w, clusterName)
	if !ok {
		return
	}

	client, ok := h.clientFor(w, clusterName)
	if !ok {
		return
	}

	config, err := vm.GetCloudInitConfig(r.Context(), index, actor, clusterName, vmid, client)
	if err != nil {
		writeVMError(w, err, cloudInitErrors, "cloud-init read failed")
		return
	}

	sshKeys := append([]string{}, config.SSHKeys...)
	writeJSON(w, http.StatusOK, cloudInitConfigDTO{
		User: config.User, SSHKeys: sshKeys, IPMode: config.IPMode,
		IPAddress: config.IPAddress, Gateway: config.Gateway, DNSServer: config.DNSServer, SearchDomain: config.SearchDomain,
		PasswordSet: config.PasswordSet, LoginEditable: config.LoginEditable,
	})
}

// cloudInitErrors are the refusals of a cloud-init read or login change.
var cloudInitErrors = errorTable{
	{err: vm.ErrInvalidCloudInit, status: http.StatusBadRequest, code: "invalid_cloudinit"},
	{err: vm.ErrCloudInitUnsupported, status: http.StatusConflict, code: "cloudinit_unsupported", message: vm.ErrCloudInitUnsupported.Error()},
	{err: cluster.ErrNoCloudInitDrive, status: http.StatusConflict, code: "cloudinit_unsupported", message: vm.ErrCloudInitUnsupported.Error()},
	{err: vm.ErrNotApproved, status: http.StatusBadRequest, code: "not_approved"},
	policyUnavailable,
	clusterVMMissing,
	{err: cluster.ErrNotImplemented, status: http.StatusBadGateway, code: codeClusterError, message: msgClusterRejected},
	{err: cluster.ErrUnreachable, status: http.StatusBadGateway, code: codeClusterError, message: msgClusterRejected},
}

func parseCloudInitPath(r *http.Request) (string, int, bool) {
	clusterName := r.PathValue("cluster")
	vmid, err := strconv.Atoi(r.PathValue("vmid"))

	return clusterName, vmid, clusterName != "" && err == nil && vmid > 0
}
