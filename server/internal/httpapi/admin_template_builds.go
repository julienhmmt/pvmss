package httpapi

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/vm"
	"slices"
	"time"
)

// cloudImageDTO is one image. On a shared storage every node sees the same file.
type cloudImageDTO struct {
	Storage   string   `json:"storage"`
	Shared    bool     `json:"shared"`
	Nodes     []string `json:"nodes"`
	File      string   `json:"file"`
	SizeBytes int64    `json:"sizeBytes"`
}

type importStorageDTO struct {
	Name   string   `json:"name"`
	Shared bool     `json:"shared"`
	Nodes  []string `json:"nodes"`
}

type imageBridgeDTO struct {
	Name    string `json:"name"`
	Comment string `json:"comment"`
}

// imageNodeDTO is what a template can use on a node: its approved resources.
type imageNodeDTO struct {
	Name         string           `json:"name"`
	Online       bool             `json:"online"`
	Approved     bool             `json:"approved"`
	DiskStorages []string         `json:"diskStorages"`
	Bridges      []imageBridgeDTO `json:"bridges"`
}

// cloudImageOptionsDTO is what a template can be built from and on.
type cloudImageOptionsDTO struct {
	Images []cloudImageDTO `json:"images"`
	// ImportStorages accept downloaded images.
	ImportStorages []importStorageDTO `json:"importStorages"`
	Nodes          []imageNodeDTO     `json:"nodes"`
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

	bridges, err := client.ListBridges(r.Context())
	if err != nil {
		writeAdminFailure(w, "admin list bridges failed", err)
		return
	}

	approved, err := catalog.ApprovedResources(r.Context(), h.store, clusterName)
	if err != nil {
		writeAdminFailure(w, "admin list approved resources failed", err)
		return
	}

	importStorages := newImportStorages(topology)
	writeJSON(w, http.StatusOK, cloudImageOptionsDTO{
		Images:         newCloudImages(images, importStorages),
		ImportStorages: importStorages,
		Nodes:          newImageNodes(topology, bridges, approved),
	})
}

// newImportStorages lists the storages of online nodes that accept images. A
// shared storage gives one row, a local one gives a row per node.
func newImportStorages(topology cluster.Snapshot) []importStorageDTO {
	online := make(map[string]bool, len(topology.Nodes))
	for _, node := range topology.Nodes {
		online[node.Name] = node.Status == cluster.NodeOnline
	}

	rows := []importStorageDTO{}

	for _, storage := range topology.Storages {
		if !online[storage.Node] || !cluster.IsImportStorage(storage) {
			continue
		}

		shared := cluster.IsSharedStorage(storage)
		if i := slices.IndexFunc(rows, func(row importStorageDTO) bool { return shared && row.Shared && row.Name == storage.Name }); i >= 0 {
			rows[i].Nodes = append(rows[i].Nodes, storage.Node)
			continue
		}

		rows = append(rows, importStorageDTO{Name: storage.Name, Shared: shared, Nodes: []string{storage.Node}})
	}

	for _, row := range rows {
		slices.Sort(row.Nodes)
	}

	slices.SortFunc(rows, func(a, b importStorageDTO) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), slices.Compare(a.Nodes, b.Nodes))
	})

	return rows
}

// newCloudImages lists each file once per storage, with the nodes that see it.
func newCloudImages(images []cluster.ISOImage, storages []importStorageDTO) []cloudImageDTO {
	rows := []cloudImageDTO{}

	for _, image := range images {
		shared := slices.ContainsFunc(storages, func(storage importStorageDTO) bool {
			return storage.Shared && storage.Name == image.Storage && slices.Contains(storage.Nodes, image.Node)
		})
		i := slices.IndexFunc(rows, func(row cloudImageDTO) bool {
			return shared && row.Shared && row.Storage == image.Storage && row.File == image.File
		})

		if i >= 0 {
			rows[i].Nodes = append(rows[i].Nodes, image.Node)
			continue
		}

		rows = append(rows, cloudImageDTO{Storage: image.Storage, Shared: shared, Nodes: []string{image.Node}, File: image.File, SizeBytes: image.SizeBytes})
	}

	for _, row := range rows {
		slices.Sort(row.Nodes)
	}

	slices.SortFunc(rows, func(a, b cloudImageDTO) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Storage, b.Storage), slices.Compare(a.Nodes, b.Nodes))
	})

	return rows
}

// newImageNodes lists the approved resources of each node that Proxmox still reports.
func newImageNodes(topology cluster.Snapshot, bridges []cluster.Bridge, approved catalog.Resources) []imageNodeDTO {
	storages := catalogStorageDTOs(approved.Storages, topology.Storages)
	approvedBridges := catalogBridgeDTOs(approved.Bridges, bridges)
	nodes := make([]imageNodeDTO, 0, len(topology.Nodes))

	for _, node := range topology.Nodes {
		row := imageNodeDTO{
			Name: node.Name, Online: node.Status == cluster.NodeOnline, Approved: approved.HasNode(node.Name),
			DiskStorages: []string{}, Bridges: []imageBridgeDTO{},
		}

		for _, storage := range storages {
			if storage.Node == node.Name {
				row.DiskStorages = append(row.DiskStorages, storage.Name)
			}
		}

		for _, bridge := range approvedBridges {
			if bridge.Node == node.Name {
				row.Bridges = append(row.Bridges, imageBridgeDTO{Name: bridge.Name, Comment: bridge.Comment})
			}
		}

		slices.Sort(row.DiskStorages)
		slices.SortFunc(row.Bridges, func(a, b imageBridgeDTO) int { return cmp.Compare(a.Name, b.Name) })

		nodes = append(nodes, row)
	}

	slices.SortFunc(nodes, func(a, b imageNodeDTO) int { return cmp.Compare(a.Name, b.Name) })

	return nodes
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
