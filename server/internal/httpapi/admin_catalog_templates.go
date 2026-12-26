//nolint:wsl_v5 // parallel catalog handlers keep validation and contract mapping adjacent
package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/vm"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxTemplateDescriptionRunes is Proxmox's own limit on a description.
const maxTemplateDescriptionRunes = 8192

// maxTemplateUpdateBytes leaves room for the longest description, JSON escapes included.
const maxTemplateUpdateBytes = 64 << 10

// errTemplateDescriptionTooLong is returned for a description over the limit.
var errTemplateDescriptionTooLong = errors.New("description must be at most 8192 characters")

// normalizeTemplateDescription trims the admin's description and enforces the
// rune-count limit (runes, not bytes, so accented text is not penalised).
func normalizeTemplateDescription(raw string) (string, error) {
	desc := strings.TrimSpace(raw)
	if utf8.RuneCountInString(desc) > maxTemplateDescriptionRunes {
		return "", errTemplateDescriptionTooLong
	}

	return desc, nil
}

// adminTemplateDTO is the admin response shape for one discovered template.
// missing is true for a stored approval whose template Proxmox no longer
// reports - the UI offers Remove on those rows only.
type adminTemplateDTO struct {
	VMID              int    `json:"vmid"`
	Node              string `json:"node"`
	Name              string `json:"name"`
	DiskStorage       string `json:"diskStorage"`
	DiskSizeGB        int    `json:"diskSizeGB"`
	DiskBus           string `json:"diskBus"`
	Enabled           bool   `json:"enabled"`
	Missing           bool   `json:"missing"`
	DiskUnreadable    bool   `json:"diskUnreadable"`
	OverrideDiscovery bool   `json:"overrideDiscovery"`
	// DiskStorageApproved is true when the disk's storage is an enabled
	// catalog storage on the template's node.
	DiskStorageApproved bool                       `json:"diskStorageApproved"`
	Description         string                     `json:"description"`
	OSType              string                     `json:"osType"`
	Tags                []string                   `json:"tags"`
	Agent               bool                       `json:"agent"`
	CloudInitCapable    bool                       `json:"cloudInitCapable"`
	Sockets             int                        `json:"sockets"`
	Cores               int                        `json:"cores"`
	MemoryMB            int64                      `json:"memoryMB"`
	DiskCount           int                        `json:"diskCount"`
	DiskTotalGB         int64                      `json:"diskTotalGB"`
	NetworkInterfaces   []cluster.NetworkInterface `json:"networkInterfaces"`
}

// templateDTOFromApproval maps one admin approval view to its response shape.
// Nil slices are normalised to empty ones so the JSON carries [] never null.
func templateDTOFromApproval(tmpl catalog.TemplateApproval) adminTemplateDTO {
	tags := tmpl.Tags
	if tags == nil {
		tags = []string{}
	}

	nics := tmpl.NetworkInterfaces
	if nics == nil {
		nics = []cluster.NetworkInterface{}
	}

	return adminTemplateDTO{
		VMID: tmpl.VMID, Node: tmpl.Node, Name: tmpl.Name,
		DiskStorage: tmpl.DiskStorage,
		DiskSizeGB:  tmpl.DiskSizeGB, DiskBus: tmpl.DiskBus, Enabled: tmpl.Enabled,
		Missing: tmpl.Missing, DiskUnreadable: tmpl.DiskUnreadable,
		OverrideDiscovery:   tmpl.OverrideDiscovery,
		DiskStorageApproved: tmpl.DiskStorageApproved,
		Description:         tmpl.Description, OSType: tmpl.OSType, Tags: tags,
		Agent: tmpl.Agent, CloudInitCapable: tmpl.CloudInitCapable,
		Sockets: tmpl.Sockets, Cores: tmpl.Cores, MemoryMB: tmpl.MemoryTotal >> 20,
		DiskCount: tmpl.DiskCount, DiskTotalGB: tmpl.DiskTotal >> 30,
		NetworkInterfaces: nics,
	}
}

// hideDetails keeps what the list shows and drops the rest: auditors do not
// see the details of a template.
func (d *adminTemplateDTO) hideDetails() {
	d.OSType, d.Tags, d.CloudInitCapable = "", []string{}, false
	d.DiskCount, d.DiskTotalGB, d.NetworkInterfaces = 0, 0, []cluster.NetworkInterface{}
}

// ServeTemplates handles GET /api/v1/admin/templates.
func (h *AdminCatalog) ServeTemplates(w http.ResponseWriter, r *http.Request) {
	clusterName, ok := requireCluster(w, queryCluster(r), h.clusters)
	if !ok {
		return
	}

	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)
		return
	}

	templates, err := catalog.AdminListTemplates(r.Context(), h.store, client, clusterName)
	if err != nil {
		writeAdminFailure(w, "admin list templates failed", err)

		return
	}

	identity, err := h.auth.Principal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	dto := make([]adminTemplateDTO, len(templates))
	for i, tmpl := range templates {
		dto[i] = templateDTOFromApproval(tmpl)
		if identity.Role == auth.RoleAuditor {
			dto[i].hideDetails()
		}
	}

	writeJSON(w, http.StatusOK, dto)
}

type templateToggleRequest struct {
	Cluster string `json:"cluster"`
	VMID    int    `json:"vmid"`
	Enabled bool   `json:"enabled"`
}

type templateToggleResponse struct {
	VMID    int  `json:"vmid"`
	Enabled bool `json:"enabled"`
}

// ServeTemplateToggle handles POST /api/v1/admin/templates/toggle.
func (h *AdminCatalog) ServeTemplateToggle(w http.ResponseWriter, r *http.Request) {
	var req templateToggleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}
	if req.VMID == 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	clusterName, ok := requireCluster(w, req.Cluster, h.clusters)
	if !ok {
		return
	}

	client, err := h.clientFor(clusterName)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)
		return
	}

	// catalog.SetTemplateEnabled fetches the discovery set once, finds the
	// template, extracts its values for the first-approval insert, and
	// upserts the enabled state. No pre-fetch here - that would duplicate
	// the cluster round-trip.
	err = catalog.SetTemplateEnabled(r.Context(), h.store, client, clusterName, catalog.TemplateRef{VMID: req.VMID}, req.Enabled)
	if errors.Is(err, cluster.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("template vmid %d not found in cluster", req.VMID))
		return
	}

	if errors.Is(err, catalog.ErrTemplateUnreadable) {
		writeAPIError(w, http.StatusBadRequest, "template_unreadable", fmt.Sprintf("template vmid %d disk could not be read; it cannot be approved", req.VMID))
		return
	}

	if err != nil {
		writeAdminFailure(w, "admin toggle template failed", err)

		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.templates.toggle", "template", strconv.Itoa(req.VMID),
		fmt.Sprintf("template vmid %d cluster %s set enabled=%v", req.VMID, clusterName, req.Enabled),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyVMID: req.VMID, auditKeyEnabled: req.Enabled}})
	writeJSON(w, http.StatusOK, templateToggleResponse{VMID: req.VMID, Enabled: req.Enabled})
}

// ServeTemplateDelete handles DELETE /api/v1/admin/templates/{cluster}/{vmid}
// removes an approval row - the UI offers Remove only on missing
// (orphaned) rows, but the API deletes any approval.
func (h *AdminCatalog) ServeTemplateDelete(w http.ResponseWriter, r *http.Request) {
	clusterName := r.PathValue("cluster")

	vmid, err := strconv.Atoi(r.PathValue("vmid"))
	if err != nil || vmid <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "template vmid is required")

		return
	}

	err = catalog.DeleteTemplate(r.Context(), h.store, clusterName, vmid)
	if errors.Is(err, catalog.ErrTemplateNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("template vmid %d not found on cluster %q", vmid, clusterName))

		return
	}

	if err != nil {
		writeAdminFailure(w, "admin delete template failed", err)

		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.templates.delete", "template", strconv.Itoa(vmid),
		fmt.Sprintf("deleted template approval vmid %d on cluster %s", vmid, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyVMID: vmid}})
	w.WriteHeader(http.StatusNoContent)
}

// templateUpdateRequest is the body of PUT /api/v1/admin/templates/{cluster}/{vmid}.
type templateUpdateRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Sockets     int    `json:"sockets"`
	Cores       int    `json:"cores"`
	MemoryMB    int    `json:"memoryMB"`
}

// templateTarget reads the {cluster} and {vmid} of a template route.
func (h *AdminCatalog) templateTarget(w http.ResponseWriter, r *http.Request) (string, int, vm.TemplateClient, bool) {
	vmid, err := strconv.Atoi(r.PathValue("vmid"))
	if err != nil || vmid <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "template vmid is required")

		return "", 0, nil, false
	}

	clusterName := r.PathValue("cluster")

	client, err := resolveCapability[vm.TemplateClient](h.clients, clusterName, "TemplateWriter")
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)

		return "", 0, nil, false
	}

	return clusterName, vmid, client, true
}

// templateErrors answers a refused change of a template.
var templateErrors = errorTable{
	invalidVMName,
	{err: vm.ErrOutOfRange, status: http.StatusBadRequest, code: "invalid_hardware"},
	{err: cluster.ErrNotFound, status: http.StatusNotFound, code: "not_found", message: "template not found in cluster"},
	{err: catalog.ErrTemplateUnreadable, status: http.StatusConflict, code: "template_unreadable", message: "the template's configuration could not be read"},
	{err: vm.ErrTemplateChanged, status: http.StatusConflict, code: "template_changed"},
	{err: cluster.ErrTemplateInUse, status: http.StatusConflict, code: "template_in_use", message: cluster.ErrTemplateInUse.Error(), log: "template delete refused"},
	{err: cluster.ErrTaskFailed, status: http.StatusBadGateway, code: "template_task_failed", message: "the Proxmox task failed, see its log in Proxmox", log: "template task failed"},
}

func writeTemplateError(w http.ResponseWriter, err error, failure string) {
	if templateErrors.write(w, err) || writeClusterRejection(w, err) {
		return
	}

	writeAdminFailure(w, failure, err)
}

// ServeTemplateUpdate handles PUT /api/v1/admin/templates/{cluster}/{vmid}. It
// changes the template in Proxmox: new clones start from the new values and
// existing VMs keep theirs. Like Proxmox, it accepts more than the policy
// allows users: creating a VM from such a template is then refused.
func (h *AdminCatalog) ServeTemplateUpdate(w http.ResponseWriter, r *http.Request) {
	clusterName, vmid, client, ok := h.templateTarget(w, r)
	if !ok {
		return
	}

	var req templateUpdateRequest
	if err := decodeJSONLimit(w, r, &req, maxTemplateUpdateBytes); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)

		return
	}

	description, err := normalizeTemplateDescription(req.Description)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", errTemplateDescriptionTooLong.Error())

		return
	}

	settings := cluster.TemplateSettings{Name: req.Name, Description: description, Sockets: req.Sockets, Cores: req.Cores, MemoryMB: req.MemoryMB}
	if err := vm.UpdateTemplate(r.Context(), h.store, client, clusterName, vmid, settings); err != nil {
		writeTemplateError(w, err, "admin update template failed")

		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.templates.update", "template", strconv.Itoa(vmid),
		fmt.Sprintf("updated template vmid %d on cluster %s: name=%q sockets=%d cores=%d memory=%dMB", vmid, clusterName, req.Name, req.Sockets, req.Cores, req.MemoryMB),
		[]any{map[string]any{
			auditKeyCluster: clusterName, auditKeyVMID: vmid, auditKeyName: req.Name,
			"sockets": req.Sockets, "cores": req.Cores, "memoryMB": req.MemoryMB, "description": description,
		}})
	w.WriteHeader(http.StatusNoContent)
}

// templateDestroyRequest carries the name the administrator confirmed.
type templateDestroyRequest struct {
	Name string `json:"name"`
}

// ServeTemplateDestroy handles POST /api/v1/admin/templates/{cluster}/{vmid}/destroy.
// Unlike DELETE, which only forgets an approval, it deletes the template and
// its disks from Proxmox.
func (h *AdminCatalog) ServeTemplateDestroy(w http.ResponseWriter, r *http.Request) {
	clusterName, vmid, client, ok := h.templateTarget(w, r)
	if !ok {
		return
	}

	var req templateDestroyRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)

		return
	}

	if err := vm.DestroyTemplate(r.Context(), h.store, client, clusterName, vmid, req.Name); err != nil {
		writeTemplateError(w, err, "admin destroy template failed")

		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.templates.destroy", "template", strconv.Itoa(vmid),
		fmt.Sprintf("deleted template %q vmid %d from cluster %s", req.Name, vmid, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyVMID: vmid, auditKeyName: req.Name}})
	w.WriteHeader(http.StatusNoContent)
}
