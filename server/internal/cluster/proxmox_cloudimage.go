package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// storageContentImport is the content type of disk images a VM can be built from.
const storageContentImport = "import"

// ImageTemplater turns cloud images into VM templates.
type ImageTemplater interface {
	NextVMID(ctx context.Context) (int, error)
	TaskStatus(ctx context.Context, upid string) (TaskStatus, error)
	// ListCloudImages returns the disk images on every storage with the import content type.
	ListCloudImages(ctx context.Context) ([]ISOImage, error)
	// DownloadCloudImage makes the node fetch an image. It returns the task UPID.
	DownloadCloudImage(ctx context.Context, download CloudImageDownload) (string, error)
	// CreateImageVM creates a stopped VM whose disk is a copy of an image. It returns the task UPID.
	CreateImageVM(ctx context.Context, spec ImageVMSpec) (string, error)
	// GrowDisk enlarges a disk to sizeGB. A larger disk is left as it is.
	GrowDisk(ctx context.Context, node string, vmid int, diskKey string, sizeGB int) error
	// HostCPUFlags returns one cpuinfo flag list per online node.
	HostCPUFlags(ctx context.Context) ([][]string, error)
	// ConvertToTemplate returns the task UPID, empty when Proxmox converted the VM at once.
	ConvertToTemplate(ctx context.Context, node string, vmid int) (string, error)
}

// CloudImageDownload is an image to fetch. Checksum is a SHA-256 or SHA-512 digest, or empty.
type CloudImageDownload struct {
	Node     string
	Storage  string
	File     string
	URL      string
	Checksum string
}

// ImageVMSpec is the VM built from a cloud image before its conversion to a template.
type ImageVMSpec struct {
	VMID         int
	Node         string
	Name         string
	ImageStorage string
	ImageFile    string
	DiskStorage  string
	Bridge       string
	CPUType      string
	CPUCores     int
	MemoryMB     int
	UEFI         bool
}

// ImageDiskKey is the disk copied from the cloud image.
const ImageDiskKey = "scsi0"

// KeyboardUS is the layout cloud images start with. Setting it on the VM makes
// QEMU read typed characters as US keys, whatever layout the datacenter
// defaults to: the console relies on it to translate the user's keyboard.
const KeyboardUS = "en-us"

// IsImportStorage reports whether a storage can hold cloud images.
func IsImportStorage(storage Storage) bool {
	return slices.Contains(strings.Split(storage.Content, ","), storageContentImport)
}

// ListCloudImages implements ImageTemplater. OVA and OVF appliances are left out.
func (p Proxmox) ListCloudImages(ctx context.Context) ([]ISOImage, error) {
	rest := p.rest()

	var rows []proxmoxResourceRow
	if err := rest.read(ctx, http.MethodGet, proxmoxClusterResourcesPath, url.Values{proxmoxResourceTypeParam: {proxmoxStorageType}}, "storages", &rows); err != nil {
		return nil, err
	}

	available := slices.DeleteFunc(rows, func(row proxmoxResourceRow) bool {
		return !proxmoxStorageAvailable(row.Status) || !slices.Contains(strings.Split(row.Content, ","), storageContentImport)
	})

	perStorage, err := fanOut(ctx, available, func(ctx context.Context, row proxmoxResourceRow) ([]ISOImage, error) {
		found, err := proxmoxListContent(ctx, rest, row.Node, row.Storage, storageContentImport)
		if err != nil && !isNodeUnavailable(err) {
			return nil, fmt.Errorf("list cloud images on %q/%q: %w", row.Node, row.Storage, err)
		}

		return found, nil
	})
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(slices.Concat(perStorage...), func(image ISOImage) bool { return !IsCloudImageFile(image.File) }), nil
}

// IsCloudImageFile reports whether Proxmox can use a file as a VM disk.
func IsCloudImageFile(file string) bool {
	return strings.HasSuffix(file, ".qcow2") || strings.HasSuffix(file, ".raw") || strings.HasSuffix(file, ".vmdk")
}

// DownloadCloudImage implements ImageTemplater. It needs Datastore.AllocateTemplate
// on the storage and Sys.AccessNetwork on the node.
func (p Proxmox) DownloadCloudImage(ctx context.Context, download CloudImageDownload) (string, error) {
	form := url.Values{"content": {storageContentImport}, "filename": {download.File}, "url": {download.URL}}

	switch len(download.Checksum) {
	case 0:
	case 64:
		form.Set("checksum-algorithm", "sha256")
	case 128:
		form.Set("checksum-algorithm", "sha512")
	default:
		return "", errors.New("checksum is neither SHA-256 nor SHA-512")
	}

	if download.Checksum != "" {
		form.Set("checksum", download.Checksum)
	}

	var upid string

	err := p.rest().read(ctx, http.MethodPost,
		fmt.Sprintf("/nodes/%s/storage/%s/download-url", url.PathEscape(download.Node), url.PathEscape(download.Storage)), form, "download cloud image", &upid)

	return upid, err
}

// CreateImageVM implements ImageTemplater.
func (p Proxmox) CreateImageVM(ctx context.Context, spec ImageVMSpec) (string, error) {
	form := url.Values{
		"vmid":    {strconv.Itoa(spec.VMID)},
		"name":    {spec.Name},
		"memory":  {strconv.Itoa(spec.MemoryMB)},
		"cores":   {strconv.Itoa(spec.CPUCores)},
		"cpu":     {spec.CPUType},
		"ostype":  {"l26"},
		"agent":   {"1"},
		"serial0": {"socket"}, // many cloud images need a serial port to boot
		"scsihw":  {scsiController},
		ImageDiskKey: {fmt.Sprintf("%s:0,import-from=%s:%s/%s,discard=on,iothread=1",
			spec.DiskStorage, spec.ImageStorage, storageContentImport, spec.ImageFile) +
			formatOption(p.diskFormat(ctx, spec.Node, spec.DiskStorage, diskCopied))},
		cloudInitDiskKey: {spec.DiskStorage + ":cloudinit"},
		"boot":           {"order=" + ImageDiskKey},
		"net0":           {encodeNetValue(NetworkInterface{Model: "virtio", Bridge: spec.Bridge, Firewall: true})},
		"ipconfig0":      {"ip=dhcp"},
		"keyboard":       {KeyboardUS},
	}

	if spec.UEFI {
		setUEFIFormKeys(form, VMSpec{BIOS: biosOVMF, Disks: p.withDiskFormats(ctx, spec.Node, []DiskSpec{{Storage: spec.DiskStorage}})})
		// Debian's cloud kernel has no display driver and keeps the firmware's
		// resolution. GRUB changes it on the default display, whose console then
		// stays black.
		form.Set("vga", "virtio")
	}

	var upid string
	if err := p.rest().read(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu", url.PathEscape(spec.Node)), form, "create image vm", &upid); err != nil {
		return "", wrapVMIDCollision(err)
	}

	return upid, nil
}

// GrowDisk implements ImageTemplater.
func (p Proxmox) GrowDisk(ctx context.Context, node string, vmid int, diskKey string, sizeGB int) error {
	cfg, err := fetchVMConfig(ctx, p.rest(), node, vmid)
	if err != nil {
		return err
	}

	if _, current, _ := parseDiskValue(cfg.str(diskKey)); current >= sizeGB {
		return nil
	}

	return p.ResizeDisk(ctx, node, vmid, diskKey, sizeGB)
}

// ConvertToTemplate implements ImageTemplater.
func (p Proxmox) ConvertToTemplate(ctx context.Context, node string, vmid int) (string, error) {
	raw, err := p.rest().do(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/template", url.PathEscape(node), vmid), nil)
	if err != nil {
		return "", fmt.Errorf("convert to template: %w", err)
	}

	var upid *string
	if err := decodeData(raw, &upid); err != nil || upid == nil {
		return "", err
	}

	return *upid, nil
}
