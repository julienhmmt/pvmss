// Package cluster defines the cluster contract and its Proxmox implementation.
package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

const (
	storagePluginCephFS  = "cephfs"
	storagePluginDir     = "dir"
	storagePluginLVM     = "lvm"
	storagePluginLVMThin = "lvmthin"
	storagePluginPBS     = "pbs"
	storageContentImages = "images"
	// storageContentVMVol is the VM-disk content type newer Proxmox reports (#210).
	storageContentVMVol = "vm-vol"
	// storageContentVMState is the RAM-state content type; legacy images covers it too.
	storageContentVMState = "vm-state"
)

// Sentinel errors so callers can distinguish failure modes without string matching.
var (
	ErrUnreachable = errors.New("cluster unreachable")
	// ErrTLSVerify reports certificate verification failure on a reachable host,
	// distinguishing a configuration problem from connectivity failure.
	ErrTLSVerify      = errors.New("cluster tls certificate verification failed")
	ErrNotFound       = errors.New("not found")
	ErrNotImplemented = errors.New("not implemented")
	ErrInvalidAction  = errors.New("invalid action")
	// ErrClusterRejected wraps any non-404 4xx/5xx Proxmox response with Proxmox's own message.
	ErrClusterRejected = errors.New("cluster rejected the request")
	// ErrVMRunning reports Proxmox's refusal to destroy a running VM; callers must stop it first.
	ErrVMRunning = errors.New("vm is running")
	// ErrVMIDTaken reports a VMID collision; nextid is not reserved, so callers retry with a fresh id.
	ErrVMIDTaken = errors.New("vmid already taken")
	// ErrTemplateInUse means linked clones still need the template's disks.
	ErrTemplateInUse = errors.New("template is still in use by linked clones")
)

// Client is the contract for reading cluster data, with identical behavior across implementations.
type Client interface {
	Snapshot(ctx context.Context) (Snapshot, error)
	DisplayName(ctx context.Context) (string, error)
	Authenticate(ctx context.Context, username, password string) (Identity, error)
	ChangePassword(ctx context.Context, username, oldPassword, newPassword string) error
	ListBridges(ctx context.Context) ([]Bridge, error)
	ListISOs(ctx context.Context) ([]ISOImage, error)
	ListTemplates(ctx context.Context) ([]TemplateVM, error)
	// TemplateByVMID looks up one template without re-hydrating the whole list.
	// Unknown VMIDs return ErrNotFound; unreadable configs degrade to DiskUnreadable rows.
	TemplateByVMID(ctx context.Context, vmid int) (TemplateVM, error)
	ListPools(ctx context.Context) ([]Pool, error)
	EnsurePoolRole(ctx context.Context) error
	EnsurePoolUser(ctx context.Context, pool, password string) (string, error)
	CreatePool(ctx context.Context, poolID, comment string) error
	SetPoolACL(ctx context.Context, username, poolID, role string) error
	DeletePool(ctx context.Context, poolID string) error
	// UpdatePoolComment replaces a pool's comment. ErrNotFound on an unknown pool.
	UpdatePoolComment(ctx context.Context, poolID, comment string) error
	// SetUserPassword rotates a password with the service credential.
	// On Proxmox it recreates the user and drops ACLs, so callers must re-grant them.
	SetUserPassword(ctx context.Context, username, password string) error
	DeleteUser(ctx context.Context, username string) error
	// StorageFreeSpace returns available bytes for the create path's pre-allocation disk-space check.
	StorageFreeSpace(ctx context.Context, node, storage string) (int64, error)
}

// TemplateSettings are the values of a template that clones start from.
type TemplateSettings struct {
	Name        string
	Description string
	Sockets     int
	Cores       int
	MemoryMB    int
}

// TemplateWriter changes and destroys templates. Callers check first that the VMID is a template.
type TemplateWriter interface {
	UpdateTemplate(ctx context.Context, node string, vmid int, settings TemplateSettings) error
	// Delete returns ErrTemplateInUse when linked clones depend on the template.
	Delete(ctx context.Context, node string, vmid int) error
}

// CloudInitReader reads per-VM cloud-init state.
type CloudInitReader interface {
	GetCloudInitConfig(ctx context.Context, node string, vmid int) (CloudInitConfig, error)
}

// CloudInitWriter changes the cloud-init account of an existing VM.
type CloudInitWriter interface {
	// UpdateCloudInitLogin replaces the user and the SSH keys. An empty password keeps the current one.
	UpdateCloudInitLogin(ctx context.Context, node string, vmid int, login CloudInitLogin) error
}

// CloudInitIPMode identifies the network mode used by cloud-init.
type CloudInitIPMode string

const (
	// CloudInitIPModeDHCP requests automatic network configuration.
	CloudInitIPModeDHCP CloudInitIPMode = "dhcp"
	// CloudInitIPModeStatic requests explicit address and gateway values.
	CloudInitIPModeStatic CloudInitIPMode = "static"
)

// CloudInitConfig is the live structured cloud-init configuration of a VM.
type CloudInitConfig struct {
	User         string
	Password     string
	SSHKeys      []string
	IPMode       CloudInitIPMode
	IPAddress    string
	Gateway      string
	DNSServer    string
	SearchDomain string
	// Agent mirrors the VM config's agent flag for the password pre-flight; it is not exposed in the API DTO.
	Agent bool
	// PasswordSet reports a stored password, whose value Proxmox never returns.
	PasswordSet bool
	// LoginEditable reports a Linux VM whose cloud-init drive carries the native login options.
	LoginEditable bool
}

// CloudInitLogin is the account cloud-init creates on the next boot. Callers
// validate every field: Proxmox copies User and SSHKeys into YAML unescaped.
type CloudInitLogin struct {
	User     string
	Password string
	SSHKeys  []string
}

// CloudInitAddress is the network configuration of one card. An empty CIDR
// means DHCP. Gateway and DNS are optional; DNS is a space-separated list.
type CloudInitAddress struct {
	NIC     int
	CIDR    string
	Gateway string
	DNS     string
}

// ActionTasker returns the power-action task UPID so callers can observe success beyond queueing.
type ActionTasker interface {
	ActionTask(ctx context.Context, node string, vmid int, action string) (string, error)
}

// Writer mutates one VM identified by a server-resolved node.
// It is separate from Client so write paths use the inventory projection for reads.
type Writer interface {
	Action(ctx context.Context, node string, vmid int, action string) error
	Delete(ctx context.Context, node string, vmid int) error
	Patch(ctx context.Context, node string, vmid int, name, description string) error
	// ClearDescription removes the VM's description (Patch ignores "").
	ClearDescription(ctx context.Context, node string, vmid int) error
	AddDisk(ctx context.Context, node string, vmid int, bus, storage string, sizeGB int) (string, error)
	ResizeDisk(ctx context.Context, node string, vmid int, diskKey string, sizeGB int) error
	DeleteDisk(ctx context.Context, node string, vmid int, diskKey string) error
	SetCDROM(ctx context.Context, node string, vmid int, state CDROMState) error
	// SetBootOrder writes the persistent boot order; empty restores Proxmox's default behavior.
	SetBootOrder(ctx context.Context, node string, vmid int, order []string) error
	UpdateNetwork(ctx context.Context, node string, vmid int, interfaces []NetworkInterface) error
	UpdateHardware(ctx context.Context, node string, vmid, sockets, cores, memoryMB int, tags []string) error
	// SetTags writes only tags, for clone paths that must stamp the mandatory pvmss tag.
	SetTags(ctx context.Context, node string, vmid int, tags []string) error
	// EnableSerial provisions socket-backed serial0 for VMs created before serial was standard.
	EnableSerial(ctx context.Context, node string, vmid int) error
	// ReadFirmwareConfig reads live firmware state for the SeaBIOS retrofit.
	// The projection does not hydrate these fields, so the retrofit must read them before changing anything.
	ReadFirmwareConfig(ctx context.Context, node string, vmid int) (FirmwareConfig, error)
	// RetrofitToSeaBIOS deletes UEFI firmware keys after the caller refuses TPM or Secure Boot and stops the VM.
	RetrofitToSeaBIOS(ctx context.Context, node string, vmid int) error
}

// Snapshot is one cluster-wide read of nodes, VMs, storages, and version.
type Snapshot struct {
	Nodes          []Node
	VMs            []VM
	Storages       []Storage
	ProxmoxVersion string
}

// Identity is the principal verified by the configured cluster identity provider.
type Identity struct {
	Username string
	// Pool is the user's tenancy anchor, empty for an administrator without a personal pool.
	Pool    string
	IsAdmin bool
}

// NodeStatus is the operational state of a cluster node.
type NodeStatus string

// Node operational states reported by the cluster client.
const (
	NodeOnline  NodeStatus = "online"
	NodeOffline NodeStatus = "offline"
	NodeUnknown NodeStatus = "unknown"
)

// Node is a machine in the cluster.
type Node struct {
	Name         string
	Status       NodeStatus
	CPUCores     int
	CPUUsage     float64
	MemoryTotal  int64
	MemoryUsed   int64
	StorageTotal int64
	StorageUsed  int64
}

// VMStatus is the run state of a virtual machine.
type VMStatus string

// VM run states reported by the cluster client.
const (
	VMRunning VMStatus = "running"
	VMStopped VMStatus = "stopped"
	VMPaused  VMStatus = "paused"
)

// DiskBus identifies the Proxmox bus family used by a virtual disk.
type DiskBus string

// Disk bus constants identify the supported Proxmox bus families.
const (
	DiskBusVirtio DiskBus = "virtio" // DiskBusVirtio is the virtio bus.
	DiskBusSCSI   DiskBus = "scsi"   // DiskBusSCSI is the SCSI bus.
	DiskBusSATA   DiskBus = "sata"   // DiskBusSATA is the SATA bus.
	DiskBusIDE    DiskBus = "ide"    // DiskBusIDE is the IDE bus.
)

// Disk describes one virtual disk attached to a VM.
type Disk struct {
	Key      string  `json:"key"`
	Bus      DiskBus `json:"bus"`
	BusIndex int     `json:"busIndex"`
	Storage  string  `json:"storage"`
	SizeGB   int     `json:"sizeGB"`
	IsBoot   bool    `json:"isBoot"`
	// Format is the image format when one is explicit or inferable; empty means the storage plugin decides snapshot support.
	Format string `json:"format,omitempty"`
}

// CDROMState describes the fixed ide2 CD-ROM drive.
type CDROMState struct {
	State    string `json:"state"`
	ISOVolID string `json:"isoVolId,omitempty"`
}

// CD-ROM state constants describe the fixed drive lifecycle.
const (
	CDROMAbsent  = "absent"  // CDROMAbsent means no CD-ROM drive exists.
	CDROMEmpty   = "empty"   // CDROMEmpty means the drive has no media.
	CDROMMounted = "mounted" // CDROMMounted means approved media is attached.
	// CDROMOccupied means ide2 holds a non-ISO volume (a template clone's
	// cloud-init drive); PVMSS must not touch it.
	CDROMOccupied = "occupied"
)

// NetworkSlots is the number of Proxmox network interfaces (net0 through net31).
const NetworkSlots = 32

// NetworkInterface describes one VM network interface and guest-agent data.
type NetworkInterface struct {
	Index       int      `json:"index"`
	Bridge      string   `json:"bridge"`
	Model       string   `json:"model"`
	MAC         string   `json:"mac"`
	VLAN        *int     `json:"vlan"`
	RateMbps    *int     `json:"rateMbps"`
	Firewall    bool     `json:"firewall"`
	MTU         int      `json:"mtu"`
	IPAddresses []string `json:"ipAddresses"`
	// StaticIP is the fixed IPv4 address cloud-init gives this card, as
	// address/prefix. Empty means DHCP or no cloud-init.
	StaticIP string `json:"-"`
}

// MarshalJSON encodes unset IPAddresses as [] to match the frontend contract.
func (n NetworkInterface) MarshalJSON() ([]byte, error) {
	type alias NetworkInterface

	dto := alias(n)

	if dto.IPAddresses == nil {
		dto.IPAddresses = []string{}
	}

	return json.Marshal(dto)
}

// VM is a guest belonging to a node.
type VM struct {
	Cluster string
	VMID    int
	Name    string
	Node    string
	Status  VMStatus
	Pool    string
	Tags    []string
	// OSType is Proxmox's kernel family, not a distribution; empty means the config omitted it.
	OSType            string
	CPUCores          int
	Sockets           int
	Cores             int
	MemoryTotal       int64
	BootOrder         []string
	Disks             []Disk
	CDROM             CDROMState
	NetworkInterfaces []NetworkInterface
	// DiskTotal is the guest's total disk size in bytes, shown on the detail stat card.
	DiskTotal int64
	// Uptime is zero unless the guest is running.
	Uptime time.Duration
	// CPUUsage and MemoryUsed are live load values omitted from ResourceDigest so load changes do not force rehydration.
	CPUUsage   float64
	MemoryUsed int64
	// ResourceDigest fingerprints the resources row so SnapshotFrom can reuse unchanged hydration.
	ResourceDigest string `json:"-"`
	// Description is the free-text note editable via PATCH.
	Description string
	// HasSerial reports whether the VM carries serial0.
	HasSerial bool
	// Keyboard is the VNC layout set on the VM, empty for the datacenter default.
	Keyboard string
	// Agent reports whether the QEMU guest agent channel is enabled.
	Agent bool
}

// FirmwareConfig is live firmware state read by the SeaBIOS retrofit before switching a VM.
type FirmwareConfig struct {
	BIOS       string // "ovmf" for UEFI, "" or "seabios" for SeaBIOS
	Machine    string // "q35" under UEFI, "" or "i440fx" otherwise
	HasEFIDisk bool
	HasTPM     bool
	SecureBoot bool // true when efidisk0 carries pre-enrolled-keys=1
}

// Storage is a storage backend attached to a node.
type Storage struct {
	Name            string
	Node            string
	Type            string
	PluginType      string
	Content         string
	Total           int64
	Used            int64
	SupportsVMState bool
	// Shared is Proxmox's storage.cfg shared flag; sources that cannot read it leave it false.
	Shared bool
}

// IsVMCapableStorage reports whether a storage can hold VM disk images.
// Proxmox content capabilities are exact comma-separated tokens; PBS remains
// ineligible even if a malformed or future response advertises images.
func IsVMCapableStorage(storage Storage) bool {
	if storage.PluginType == storagePluginPBS || storage.Type == storagePluginPBS {
		return false
	}

	for capability := range strings.SplitSeq(storage.Content, ",") {
		if capability == storageContentImages || capability == storageContentVMVol {
			return true
		}
	}

	return false
}

// StorageAllowsVMState reports whether a storage's content list lets Proxmox
// write RAM state there: the legacy images token covers vm-state, vm-vol does not.
func StorageAllowsVMState(content string) bool {
	for capability := range strings.SplitSeq(content, ",") {
		if capability == storageContentImages || capability == storageContentVMState {
			return true
		}
	}

	return false
}

// Bridge is a network bridge reported by a node. Approval (catalog_bridges) is
// keyed by (cluster, node, name).
type Bridge struct {
	Name    string
	Node    string
	Active  bool
	Comment string
}

// ISOImage is one discovered ISO; approval is keyed by node, storage, and file.
type ISOImage struct {
	Storage   string
	Node      string
	File      string
	SizeBytes int64
}

// TemplateVM is one template discovered through Proxmox's template=1 resource rows.
// Disk fields describe the primary disk for clone planning; DiskUnreadable means the config read failed.
type TemplateVM struct {
	VMID             int
	Node             string
	Name             string
	CloudInitCapable bool
	// CustomNetwork marks a template whose own network snippet replaces the
	// native address options.
	CustomNetwork bool
	// CustomUserData marks a template whose own user-data snippet replaces the
	// native login options.
	CustomUserData bool
	DiskStorage    string
	DiskSizeGB     int
	DiskBus        string
	DiskUnreadable bool
	// Hardware and NICs come from the template config so clone validation can enforce capacity and isolation.
	Sockets     int
	Cores       int
	MemoryTotal int64
	DiskTotal   int64
	// DiskCount counts every inherited disk for clone disk-cap validation.
	DiskCount int
	// Disks is the parsed data-disk layout, excluding CD-ROM and cloud-init drives.
	Disks             []Disk
	NetworkInterfaces []NetworkInterface
	// Description, OSType, Tags, and Agent come from the same config read.
	Description string
	OSType      string
	Tags        []string
	Agent       bool
}

// VMSnapshot is a live snapshot entry returned by a cluster for one VM.
type VMSnapshot struct {
	Name        string
	Description string
	CreatedAt   time.Time
	VMState     bool
}

// VMStatusReader reads current power state live because lifecycle transitions cannot use the stale projection. See ADR 0001.
type VMStatusReader interface {
	VMStatus(ctx context.Context, node string, vmid int) (VMLiveStatus, error)
}

// VMLiveStatus is a live status read; Lock carries Proxmox's lock name or is empty.
type VMLiveStatus struct {
	Status VMStatus
	Lock   string
	Uptime time.Duration
}

// GuestNetworkReader reads live guest-agent NIC addresses on demand.
// Any error means no live addresses, because stopped or agentless guests cannot answer.
type GuestNetworkReader interface {
	GuestNetworkInterfaces(ctx context.Context, node string, vmid int) ([]GuestInterface, error)
}

// GuestInterface is one agent-reported interface, correlated to netN by case-insensitive MAC.
type GuestInterface struct {
	MAC         string
	IPAddresses []string
}

// SnapshotReader reads live snapshots for a resolved VM.
type SnapshotReader interface {
	ListSnapshots(ctx context.Context, node string, vmid int) ([]VMSnapshot, error)
}

// SnapshotWriter dispatches asynchronous snapshot operations for a resolved VM.
type SnapshotWriter interface {
	CreateSnapshot(ctx context.Context, node string, vmid int, name, description string, vmstate bool) (string, error)
	RollbackSnapshot(ctx context.Context, node string, vmid int, name string) (string, error)
	DeleteSnapshot(ctx context.Context, node string, vmid int, name string) (string, error)
}

// Migrator moves a VM between nodes of the same cluster.
type Migrator interface {
	MigrationPrecheck(ctx context.Context, node string, vmid int) (MigrationPrecheck, error)
	Migrate(ctx context.Context, node string, vmid int, spec MigrateSpec) (upid string, err error)
}

// MigrationPrecheck is Proxmox's answer to "where can this VM go".
type MigrationPrecheck struct {
	AllowedNodes []string
	// NotAllowed maps a node to Proxmox's reason, e.g. "unavailable storages: local-lvm".
	NotAllowed map[string]string
	// LocalDisks lists the volids that live on node-local storage.
	LocalDisks []string
	// LocalResources lists node-bound devices such as "hostpci0".
	LocalResources []string
}

// MigrateSpec is the dispatch form of one migration.
type MigrateSpec struct {
	Target         string
	Online         bool
	WithLocalDisks bool
}

// SnapshotConfigReader reads a snapshot config; "current" maps to the live config.
type SnapshotConfigReader interface {
	SnapshotConfig(ctx context.Context, node string, vmid int, name string) (map[string]string, error)
}

// ConsoleProxyTicket carries the Proxmox-side connection material of a graphical or text console.
// It never reaches the browser; only the opaque ConsoleTicketStore token does.
type ConsoleProxyTicket struct {
	Ticket string
	Port   int
	Node   string
}

// ConsoleRelay relays an upgraded browser WebSocket to a VM VNC server until either side closes.
// It is separate from Client because a console session is a long-lived byte stream, not a cluster read or write.
type ConsoleRelay interface {
	GetVNCTicket(ctx context.Context, clusterName string, vmid int, node string) (ConsoleProxyTicket, error)
	RelayConsole(ctx context.Context, clusterName string, vmid int, proxy ConsoleProxyTicket, peer io.ReadWriteCloser) error
}

// TerminalRelay relays an upgraded browser WebSocket to a VM serial terminal.
// Proxmox frames the serial tunnel itself; PVMSS copies bytes without inspecting the xterm.js framing.
type TerminalRelay interface {
	GetTermProxy(ctx context.Context, clusterName string, vmid int, node string) (ConsoleProxyTicket, error)
	RelaySerial(ctx context.Context, clusterName string, vmid int, proxy ConsoleProxyTicket, peer io.ReadWriteCloser) error
}

// Pool is a tenancy anchor - one pool maps to one user.
type Pool struct {
	Name    string
	Comment string
}

// CloneNetworkInterfaces deep-copies interfaces, including each address list.
func CloneNetworkInterfaces(interfaces []NetworkInterface) []NetworkInterface {
	cloned := make([]NetworkInterface, len(interfaces))
	for i, iface := range interfaces {
		cloned[i] = iface
		cloned[i].IPAddresses = append([]string(nil), iface.IPAddresses...)
	}

	return cloned
}

// sharedPluginTypes are storage plugins every node sees as one datastore; the
// fallback for sources that do not report the storage.cfg `shared` flag.
// pluginNFS is the Proxmox storage plugin type for NFS.
const pluginNFS = "nfs"

var sharedPluginTypes = map[string]struct{}{
	"rbd": {}, "cephfs": {}, pluginNFS: {}, "cifs": {}, "glusterfs": {},
	"iscsi": {}, "iscsidirect": {}, "pbs": {},
}

// IsSharedStorage reports whether storage is visible as one datastore on every node.
func IsSharedStorage(s Storage) bool {
	if s.Shared {
		return true
	}

	kind := s.PluginType
	if kind == "" {
		kind = s.Type
	}

	_, ok := sharedPluginTypes[kind]

	return ok
}
