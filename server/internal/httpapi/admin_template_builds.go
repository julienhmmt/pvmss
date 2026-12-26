package httpapi

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"slices"
	"time"
)

type nodeResourceDTO struct {
	Node string `json:"node"`
	Name string `json:"name"`
}

type cloudImageDTO struct {
	Node      string `json:"node"`
	Storage   string `json:"storage"`
	File      string `json:"file"`
	SizeBytes int64  `json:"sizeBytes"`
}

// cloudImageOptionsDTO is what a template can be built from and on.
type cloudImageOptionsDTO struct {
	Images []cloudImageDTO `json:"images"`
	// ImportStorages accept downloaded images.
	ImportStorages []nodeResourceDTO `json:"importStorages"`
	// DiskStorages and Bridges are the approved ones.
	DiskStorages []nodeResourceDTO `json:"diskStorages"`
	Bridges      []nodeResourceDTO `json:"bridges"`
}

type templateBuildDTO struct {
	ID        int       `json:"id"`
	Node      string    `json:"node"`
	Name      string    `json:"name"`
	Image     string    `json:"image"`
	VMID      int       `json:"vmid"`
	Step      string    `json:"step"`
	Error     string    `json:"error"`
	StartedAt time.Time `json:"startedAt"`
}

type templateBuildRequest struct {
	Cluster      string `json:"cluster"`
	Node         string `json:"node"`
	Name         string `json:"name"`
	ImageStorage string `json:"imageStorage"`
	File         string `json:"file"`
	URL          string `json:"url"`
	Checksum     string `json:"checksum"`
	DiskStorage  string `json:"diskStorage"`
	Bridge       string `json:"bridge"`
	CPUCores     int    `json:"cpuCores"`
	MemoryMB     int    `json:"memoryMB"`
	DiskGB       int    `json:"diskGB"`
	// UEFI defaults to true, as for other machines.
	UEFI *bool `json:"uefi"`
}

func newTemplateBuildDTO(build vm.TemplateBuild) templateBuildDTO {
	return templateBuildDTO{
		ID: build.ID, Node: build.Node, Name: build.Name, Image: build.Image, VMID: build.VMID,
		Step: string(build.Step), Error: build.Error, StartedAt: build.StartedAt,
	}
}

// ServeCloudImages handles GET /api/v1/admin/cloud-images?cluster=<name>.
func (h *AdminCatalog) ServeCloudImages(w http.ResponseWriter, r *http.Request) {
	clusterName, ok := requireCluster(w, queryCluster(r), h.clusters)
	if !ok {
		return
	}

	client, err := resolveCapability[vm.ImageTemplateClient](h.clients, clusterName, "ImageTemplater")
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)
		return
	}

	images, err := client.ListCloudImages(r.Context())
	if err != nil {
		writeAdminFailure(w, "admin list cloud images failed", err)
		return
	}

	topology, err := cluster.ReadTopology(r.Context(), client)
	if err != nil {
		writeAdminFailure(w, "admin list import storages failed", err)
		return
	}

	storages, err := h.store.CatalogStoragesEnabled(r.Context(), clusterName)
	if err != nil {
		writeAdminFailure(w, "admin list approved storages failed", err)
		return
	}

	bridges, err := h.store.CatalogBridgesEnabled(r.Context(), clusterName)
	if err != nil {
		writeAdminFailure(w, "admin list approved bridges failed", err)
		return
	}

	writeJSON(w, http.StatusOK, newCloudImageOptions(images, topology.Storages, storages, bridges))
}

func newCloudImageOptions(images []cluster.ISOImage, discovered []cluster.Storage, storages []store.CatalogStorageEnabled, bridges []store.CatalogBridgeEnabled) cloudImageOptionsDTO {
	options := cloudImageOptionsDTO{
		Images: make([]cloudImageDTO, 0, len(images)), ImportStorages: []nodeResourceDTO{}, DiskStorages: []nodeResourceDTO{}, Bridges: []nodeResourceDTO{},
	}

	for _, image := range images {
		options.Images = append(options.Images, cloudImageDTO{Node: image.Node, Storage: image.Storage, File: image.File, SizeBytes: image.SizeBytes})
	}

	for _, storage := range discovered {
		if cluster.IsImportStorage(storage) {
			options.ImportStorages = append(options.ImportStorages, nodeResourceDTO{Node: storage.Node, Name: storage.Name})
		}
	}

	for _, storage := range storages {
		if storage.Enabled {
			options.DiskStorages = append(options.DiskStorages, nodeResourceDTO{Node: storage.Node, Name: storage.Name})
		}
	}

	for _, bridge := range bridges {
		if bridge.Enabled {
			options.Bridges = append(options.Bridges, nodeResourceDTO{Node: bridge.Node, Name: bridge.Name})
		}
	}

	byNode := func(a, b nodeResourceDTO) int {
		return cmp.Or(cmp.Compare(a.Node, b.Node), cmp.Compare(a.Name, b.Name))
	}
	for _, list := range [][]nodeResourceDTO{options.ImportStorages, options.DiskStorages, options.Bridges} {
		slices.SortFunc(list, byNode)
	}

	slices.SortFunc(options.Images, func(a, b cloudImageDTO) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Node, b.Node), cmp.Compare(a.Storage, b.Storage))
	})

	return options
}

// ServeTemplateBuilds handles GET /api/v1/admin/template-builds?cluster=<name>.
func (h *AdminCatalog) ServeTemplateBuilds(w http.ResponseWriter, r *http.Request) {
	clusterName, ok := requireCluster(w, queryCluster(r), h.clusters)
	if !ok {
		return
	}

	builds := h.builds.List(clusterName)
	items := make([]templateBuildDTO, len(builds))

	for i, build := range builds {
		items[i] = newTemplateBuildDTO(build)
	}

	writeJSON(w, http.StatusOK, items)
}

// ServeTemplateBuildCreate handles POST /api/v1/admin/template-builds. It
// answers 202 at once: the build goes on in the background.
func (h *AdminCatalog) ServeTemplateBuildCreate(w http.ResponseWriter, r *http.Request) {
	var body templateBuildRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", msgInvalidRequestBody)
		return
	}

	clusterName, ok := requireCluster(w, body.Cluster, h.clusters)
	if !ok {
		return
	}

	client, err := resolveCapability[vm.ImageTemplateClient](h.clients, clusterName, "ImageTemplater")
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", msgClusterNotFound)
		return
	}

	build, err := h.builds.Start(r.Context(), client, vm.ImageTemplateRequest{
		Cluster: clusterName, Node: body.Node, Name: body.Name, ImageStorage: body.ImageStorage, File: body.File,
		URL: body.URL, Checksum: body.Checksum, DiskStorage: body.DiskStorage, Bridge: body.Bridge,
		CPUCores: body.CPUCores, MemoryMB: body.MemoryMB, DiskGB: body.DiskGB, UEFI: body.UEFI == nil || *body.UEFI,
	})
	if err != nil {
		writeTemplateBuildError(w, err)
		return
	}

	h.auth.recordAdminAction(r, h.store, "admin.templates.build", "template", build.Name,
		fmt.Sprintf("started building template %s from cloud image %s on node %s of cluster %s", build.Name, build.Image, build.Node, clusterName),
		[]any{map[string]any{auditKeyCluster: clusterName, auditKeyName: build.Name, auditKeyNode: build.Node, auditKeyFile: build.Image, auditKeyStorage: body.DiskStorage}})
	writeJSON(w, http.StatusAccepted, newTemplateBuildDTO(build))
}

func writeTemplateBuildError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, vm.ErrInvalidName):
		writeAPIError(w, http.StatusBadRequest, "invalid_name", msgInvalidVMName)
	case errors.Is(err, vm.ErrOutOfRange):
		writeAPIError(w, http.StatusBadRequest, "invalid_hardware", err.Error())
	case errors.Is(err, vm.ErrInvalidImage):
		writeAPIError(w, http.StatusBadRequest, "invalid_image", err.Error())
	case errors.Is(err, vm.ErrImageTarget):
		writeAPIError(w, http.StatusBadRequest, "image_target_not_approved", err.Error())
	case errors.Is(err, vm.ErrImageExists):
		writeAPIError(w, http.StatusConflict, "image_exists", err.Error())
	case errors.Is(err, vm.ErrBuildRunning):
		writeAPIError(w, http.StatusConflict, "build_running", err.Error())
	default:
		writeAdminFailure(w, "admin build template failed", err)
	}
}
