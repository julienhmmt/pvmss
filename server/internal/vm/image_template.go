package vm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxImageDownloadWait bounds the download of a cloud image by a node.
const maxImageDownloadWait = 2 * time.Hour

// maxTemplateVisibleWait bounds the wait for Proxmox to list a new template.
const maxTemplateVisibleWait = time.Minute

// maxTemplateBuilds is how many finished builds are remembered.
const maxTemplateBuilds = 10

// Errors of a template build request.
var (
	// ErrInvalidImage means the image, its address or its checksum cannot be used.
	ErrInvalidImage = errors.New("invalid cloud image")
	// ErrImageExists means a file with this name is already on the storage.
	ErrImageExists = errors.New("this image is already on the storage")
	// ErrImageTarget means the disk storage or the bridge is not approved on the node.
	ErrImageTarget = errors.New("the disk storage and the bridge must be approved on the node of the image")
	// ErrBuildRunning means the cluster is already building a template.
	ErrBuildRunning = errors.New("a template is already being created on this cluster")
)

// BuildStep is the progress of a template build.
type BuildStep string

// Steps of a template build, in order.
const (
	BuildDownloading BuildStep = "download"
	BuildImporting   BuildStep = "import"
	BuildConverting  BuildStep = "convert"
	BuildDone        BuildStep = "done"
	BuildFailed      BuildStep = "failed"
)

// TemplateBuild is one template being made from a cloud image.
type TemplateBuild struct {
	ID        int
	Cluster   string
	Node      string
	Name      string
	Image     string
	VMID      int // 0 until the VM is created
	Step      BuildStep
	Error     string
	StartedAt time.Time
}

// ImageTemplateRequest asks for a template built from an image already on
// ImageStorage, or downloaded there from URL when File is empty.
type ImageTemplateRequest struct {
	Cluster      string
	Node         string
	Name         string
	ImageStorage string
	File         string
	URL          string
	Checksum     string
	DiskStorage  string
	Bridge       string
	// Zero sizes take the defaults below. An image larger than DiskGB keeps its size.
	CPUCores int
	MemoryMB int
	DiskGB   int
	UEFI     bool
}

// Default hardware of a template built from a cloud image.
const (
	DefaultImageCPUCores = 2
	DefaultImageMemoryMB = 2048
	DefaultImageDiskGB   = 10
)

// ImageTemplateClient is what a build needs from a cluster.
type ImageTemplateClient interface {
	cluster.Client
	cluster.ImageTemplater
}

// TemplateBuilds runs template builds and remembers the last ones. They live in
// memory: after a restart, Proxmox's own task log is the only trace of a build.
type TemplateBuilds struct {
	store *store.Store
	log   *slog.Logger

	mu   sync.Mutex
	last int
	rows []*TemplateBuild // newest first
}

// NewTemplateBuilds returns an empty registry.
func NewTemplateBuilds(st *store.Store, log *slog.Logger) *TemplateBuilds {
	return &TemplateBuilds{store: st, log: log}
}

// List returns the builds of a cluster, newest first.
func (b *TemplateBuilds) List(clusterName string) []TemplateBuild {
	b.mu.Lock()
	defer b.mu.Unlock()

	rows := make([]TemplateBuild, 0, len(b.rows))

	for _, row := range b.rows {
		if row.Cluster == clusterName {
			rows = append(rows, *row)
		}
	}

	return rows
}

// Start checks the request and builds the template in the background. The new
// template is approved for users at the end.
func (b *TemplateBuilds) Start(ctx context.Context, client ImageTemplateClient, req ImageTemplateRequest) (TemplateBuild, error) {
	if err := b.checkRequest(ctx, client, &req); err != nil {
		return TemplateBuild{}, err
	}

	build, err := b.register(req)
	if err != nil {
		return TemplateBuild{}, err
	}

	started := *build

	go b.run(context.WithoutCancel(ctx), client, req, build)

	return started, nil
}

func (b *TemplateBuilds) register(req ImageTemplateRequest) (*TemplateBuild, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if slices.ContainsFunc(b.rows, func(row *TemplateBuild) bool { return row.Cluster == req.Cluster && !row.finished() }) {
		return nil, ErrBuildRunning
	}

	b.last++

	build := &TemplateBuild{
		ID: b.last, Cluster: req.Cluster, Node: req.Node, Name: req.Name, Image: req.File, Step: BuildImporting, StartedAt: time.Now(),
	}
	if req.URL != "" {
		build.Step = BuildDownloading
	}

	b.rows = slices.Insert(b.rows, 0, build)
	if len(b.rows) > maxTemplateBuilds {
		if oldest := len(b.rows) - 1; b.rows[oldest].finished() {
			b.rows = b.rows[:oldest]
		}
	}

	return build, nil
}

func (t *TemplateBuild) finished() bool { return t.Step == BuildDone || t.Step == BuildFailed }

func (b *TemplateBuilds) update(build *TemplateBuild, change func(*TemplateBuild)) {
	b.mu.Lock()
	defer b.mu.Unlock()

	change(build)
}

func (b *TemplateBuilds) checkRequest(ctx context.Context, client ImageTemplateClient, req *ImageTemplateRequest) error {
	if err := ValidateName(req.Name); err != nil {
		return err
	}

	req.CPUCores = cmp.Or(req.CPUCores, DefaultImageCPUCores)
	req.MemoryMB = cmp.Or(req.MemoryMB, DefaultImageMemoryMB)
	req.DiskGB = cmp.Or(req.DiskGB, DefaultImageDiskGB)

	if err := checkTechnicalRange(1, req.CPUCores, req.MemoryMB, req.DiskGB); err != nil {
		return err
	}

	if err := b.checkImageTarget(ctx, *req); err != nil {
		return err
	}

	if err := normalizeImage(req); err != nil {
		return err
	}

	images, err := client.ListCloudImages(ctx)
	if err != nil {
		return err
	}

	present := slices.ContainsFunc(images, func(image cluster.ISOImage) bool {
		return image.Node == req.Node && image.Storage == req.ImageStorage && image.File == req.File
	})

	switch {
	case req.URL != "" && present:
		return ErrImageExists
	case req.URL == "" && !present:
		return fmt.Errorf("%w: it is not on storage %q of node %q", ErrInvalidImage, req.ImageStorage, req.Node)
	}

	return nil
}

// normalizeImage names the file of a downloaded image and checks its checksum.
func normalizeImage(req *ImageTemplateRequest) error {
	if req.URL == "" {
		return nil
	}

	file, err := cloudImageFile(req.URL)
	if err != nil {
		return err
	}

	req.File = file
	req.Checksum = strings.ToLower(strings.TrimSpace(req.Checksum))

	if req.Checksum != "" && !checksumRe.MatchString(req.Checksum) {
		return fmt.Errorf("%w: the checksum must be a SHA-256 or SHA-512 digest", ErrInvalidImage)
	}

	return nil
}

func (b *TemplateBuilds) checkImageTarget(ctx context.Context, req ImageTemplateRequest) error {
	storages, err := b.store.CatalogStoragesEnabled(ctx, req.Cluster)
	if err != nil {
		return err
	}

	bridges, err := b.store.CatalogBridgesEnabled(ctx, req.Cluster)
	if err != nil {
		return err
	}

	if !slices.Contains(storages, store.CatalogStorageEnabled{Name: req.DiskStorage, Node: req.Node, Enabled: true}) ||
		!slices.Contains(bridges, store.CatalogBridgeEnabled{Name: req.Bridge, Node: req.Node, Enabled: true}) {
		return ErrImageTarget
	}

	return nil
}

var (
	checksumRe        = regexp.MustCompile(`^([0-9a-f]{64}|[0-9a-f]{128})$`)
	unsafeImageCharRe = regexp.MustCompile(`[^a-zA-Z0-9_.-]`)
)

// cloudImageFile checks an image address and names the file it is saved to.
// Ubuntu publishes qcow2 images as .img, an extension Proxmox refuses.
func cloudImageFile(raw string) (string, error) {
	address, err := url.Parse(raw)
	if err != nil || address.Host == "" || (address.Scheme != "https" && address.Scheme != "http") {
		return "", fmt.Errorf("%w: the address must start with https:// or http://", ErrInvalidImage)
	}

	if address.User != nil {
		return "", fmt.Errorf("%w: the address must not contain a password", ErrInvalidImage)
	}

	file := unsafeImageCharRe.ReplaceAllString(path.Base(address.Path), "_")
	if stem, ok := strings.CutSuffix(file, ".img"); ok {
		file = stem + ".qcow2"
	}

	if !cluster.IsCloudImageFile(file) || len(file) > 200 {
		return "", fmt.Errorf("%w: the address must lead to a .qcow2, .img, .raw or .vmdk file", ErrInvalidImage)
	}

	return file, nil
}

func (b *TemplateBuilds) run(ctx context.Context, client ImageTemplateClient, req ImageTemplateRequest, build *TemplateBuild) {
	vmid, err := b.build(ctx, client, req, build)
	if err != nil {
		b.log.ErrorContext(ctx, "template build failed", "component", "vm", "cluster", req.Cluster, "node", req.Node, "image", req.File, "vmid", vmid, "error", err)
		b.update(build, func(row *TemplateBuild) { row.Step, row.Error = BuildFailed, err.Error() })

		return
	}

	b.log.InfoContext(ctx, "template built from cloud image", "component", "vm", "cluster", req.Cluster, "node", req.Node, "image", req.File, "vmid", vmid)
	b.update(build, func(row *TemplateBuild) { row.Step = BuildDone })
}

func (b *TemplateBuilds) build(ctx context.Context, client ImageTemplateClient, req ImageTemplateRequest, build *TemplateBuild) (int, error) {
	if req.URL != "" {
		upid, err := client.DownloadCloudImage(ctx, cluster.CloudImageDownload{
			Node: req.Node, Storage: req.ImageStorage, File: req.File, URL: req.URL, Checksum: req.Checksum,
		})
		if err != nil {
			return 0, err
		}

		if err := waitTask(ctx, client, upid, maxImageDownloadWait); err != nil {
			return 0, err
		}

		b.update(build, func(row *TemplateBuild) { row.Step = BuildImporting })
	}

	vmid, err := importImage(ctx, client, req)
	if err != nil {
		return vmid, err
	}

	b.update(build, func(row *TemplateBuild) { row.VMID, row.Step = vmid, BuildConverting })

	if err := finishTemplate(ctx, client, req, vmid); err != nil {
		return vmid, fmt.Errorf("VM %d was created but is not a template yet: %w", vmid, err)
	}

	if err := b.approve(ctx, client, req.Cluster, vmid); err != nil {
		return vmid, fmt.Errorf("template %d was created but not approved: %w", vmid, err)
	}

	return vmid, nil
}

// finishTemplate enlarges the disk, which a template no longer allows, then converts the VM.
func finishTemplate(ctx context.Context, client ImageTemplateClient, req ImageTemplateRequest, vmid int) error {
	if err := client.GrowDisk(ctx, req.Node, vmid, cluster.ImageDiskKey, req.DiskGB); err != nil {
		return err
	}

	upid, err := client.ConvertToTemplate(ctx, req.Node, vmid)
	if err != nil || upid == "" {
		return err
	}

	return WaitCreateTask(ctx, client, upid)
}

// importImage creates the VM. Proxmox does not reserve VMIDs, so a taken one is
// replaced; it removes the VM itself when the import fails.
func importImage(ctx context.Context, client ImageTemplateClient, req ImageTemplateRequest) (int, error) {
	cpuType := resolveCPUType(ctx, client, req.Cluster)

	for attempt := 1; ; attempt++ {
		vmid, err := client.NextVMID(ctx)
		if err != nil {
			return 0, err
		}

		upid, err := client.CreateImageVM(ctx, cluster.ImageVMSpec{
			VMID: vmid, Node: req.Node, Name: req.Name,
			ImageStorage: req.ImageStorage, ImageFile: req.File, DiskStorage: req.DiskStorage, Bridge: req.Bridge,
			CPUType: cpuType, CPUCores: req.CPUCores, MemoryMB: req.MemoryMB, UEFI: req.UEFI,
		})
		if errors.Is(err, cluster.ErrVMIDTaken) && attempt < 3 {
			continue
		}

		if err != nil {
			return vmid, err
		}

		return vmid, waitTask(ctx, client, upid, maxImageDownloadWait)
	}
}

// approve offers the template to users. Proxmox lists a new template with a short delay.
func (b *TemplateBuilds) approve(ctx context.Context, client cluster.Client, clusterName string, vmid int) error {
	deadline := time.Now().Add(maxTemplateVisibleWait)

	for {
		err := catalog.SetTemplateEnabled(ctx, b.store, client, clusterName, catalog.TemplateRef{VMID: vmid}, true)
		if !errors.Is(err, cluster.ErrNotFound) || time.Now().After(deadline) {
			return err
		}

		if err := sleepPoll(ctx); err != nil {
			return err
		}
	}
}
