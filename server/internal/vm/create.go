package vm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
)

// Sentinel errors for the creation validation pipeline.
// The handler maps them to 400/403; everything else from the cluster client
// is a 502.
var (
	// ErrNoPool - a non-admin actor has no personal pool, so nothing can own
	// the VM.
	ErrNoPool = errors.New("no personal pool")
	// ErrAdminCannotCreate - an administrator (local or cluster) cannot create
	// VMs through the self-service portal. VM ownership requires a personal
	// pool, which admins do not have. Admins manage VMs through the admin
	// pages or directly in Proxmox.
	ErrAdminCannotCreate = errors.New("administrators cannot create VMs")
	// ErrOutOfRange - CPU/memory/disk violate the fixed technical safety
	// ceiling. Deliberately never called a "gabarit" (that word is reserved for the policy).
	ErrOutOfRange = errors.New("out of technical range")
	// ErrNotApproved - a referenced node, storage, bridge, ISO, or profile is
	// absent from the cluster's catalog.
	ErrNotApproved = errors.New("not approved for this cluster")
	// ErrClusterCreate - the cluster client rejected or failed the dispatch
	// (mapped to 502 by the handler).
	ErrClusterCreate = errors.New("cluster create failed")
	// ErrInvalidSource - the request carries more than one VM source (ISO,
	// template) or none. Mapped to 400 by
	// the handler.
	ErrInvalidSource = errors.New("invalid vm source")
	// ErrInvalidRequest - the request carries an impossible combination of
	// options (TPM without UEFI). Mapped to 400 by the handler.
	ErrInvalidRequest = errors.New("invalid request")
	// ErrDiskReduction - the requested disk size is smaller than the
	// template's disk (Proxmox does not reduce disks).
	ErrDiskReduction = errors.New("disk size below template")
	// ErrInsufficientDiskSpace - the target storage does not have enough
	// free space for the requested disk (hard refusal before VMID consumption).
	ErrInsufficientDiskSpace = errors.New("insufficient disk space")
	// ErrNameTaken - the actor already has a VM with the requested name in
	// their personal pool (per-pool uniqueness so two VMs in a user's list are never
	// indistinguishable). Mapped to 400 by the
	// handler with the code "name_taken".
	ErrNameTaken = errors.New("name already taken")
)

// Fixed technical safety ceilings - hardcoded anti-abuse bounds,
// not admin-configurable.
const (
	MinCPUCores = 1
	MaxCPUCores = 32
	MinMemoryMB = 128
	MaxMemoryMB = 65536
	MinDiskGB   = 1
	MaxDiskGB   = 2048
)

// defaultNetworkModel is applied when a request omits the NIC model (simple
// mode never asks for it).
const defaultNetworkModel = "virtio"

// windowsNetworkModel replaces it for a Windows install from ISO.
const windowsNetworkModel = "e1000"

// allocateVMIDError wraps a NextVMID failure in ErrClusterCreate.
func allocateVMIDError(err error) error {
	if errors.Is(err, ErrVMIDRangeExhausted) {
		return err
	}

	return fmt.Errorf("%w: allocate vmid: %w", ErrClusterCreate, err)
}

// notApprovedError wraps a catalog lookup failure in ErrNotApproved.
func notApprovedError(err error) error {
	return fmt.Errorf("%w: %s", ErrNotApproved, err.Error())
}

// defaultDiskBus is applied when no profile is used (detailed mode). Profiles
// override this with their own bus value.
const defaultDiskBus = "scsi"

// Proxmox nextid does not reserve the ID. A collision requires a fresh VMID.
const maxVMIDRetries = 2

// The catalog restricts bridges, so NIC models need a separate allowlist.
var allowedNetworkModels = map[string]bool{
	"virtio":  true,
	"e1000":   true,
	"rtl8139": true,
	"vmxnet3": true,
}

// osTypeWin11 is the Proxmox ostype for Windows 11.
const osTypeWin11 = "win11"

// allowedOSTypes is the Proxmox ostype allowlist for ISO creates. Empty means
// l26 (applied downstream in the Proxmox form). Clones inherit their template's.
var allowedOSTypes = map[string]bool{
	"l26":       true,
	"win10":     true,
	osTypeWin11: true,
}

// CreateRequest cannot combine an ISO with a template. Both wizard modes use
// the actor's pool so the client cannot choose a different owner.
type CreateRequest struct {
	PrivateNetwork bool   `json:"privateNetwork,omitempty"`
	Cluster        string `json:"cluster"`
	Name           string `json:"name"`
	ProfileID      string `json:"profileId,omitempty"`

	Node     string      `json:"node,omitempty"`
	Tags     []string    `json:"tags,omitempty"`
	Sockets  int         `json:"sockets,omitempty"`
	CPUCores int         `json:"cpuCores,omitempty"`
	MemoryMB int         `json:"memoryMB,omitempty"`
	Disk     DiskRequest `json:"disk"`
	// Disks are the extra disks after the boot disk (detailed creates);
	// rejected beside a profile. Template clones write them after the clone
	// because Proxmox's clone call cannot carry a disk layout.
	Disks      []DiskRequest  `json:"disks,omitempty"`
	Network    NetworkRequest `json:"network"`
	ISO        *ISORequest    `json:"iso,omitempty"`
	OSType     string         `json:"ostype,omitempty"`
	TemplateID int            `json:"templateId,omitempty"`
	// UEFI defaults to true. Explicit false requests SeaBIOS, which cannot use TPM 2.0.
	// Leave Secure Boot keys empty because approved ISOs may be unsigned.
	UEFI             *bool `json:"uefi,omitempty"`
	TPM              bool  `json:"tpm,omitempty"`
	StartAfterCreate bool  `json:"startAfterCreate,omitempty"`
	// CloudInit sets the clone's first account. Template source only.
	CloudInit *CloudInitRequest `json:"cloudInit,omitempty"`
}

// DiskRequest is one initial disk. Bus empty keeps the default (scsi) on the
// boot disk; an extra disk must name its bus.
type DiskRequest struct {
	Bus     string `json:"bus,omitempty"`
	Storage string `json:"storage,omitempty"`
	SizeGB  int    `json:"sizeGB,omitempty"`
}

// NICRequest is one network interface card the request asks to attach.
type NICRequest struct {
	Bridge string `json:"bridge,omitempty"`
	Model  string `json:"model,omitempty"`
}

// NetworkRequest is the request's list of initial NICs (multi-NIC).
// Simple mode sends one entry; detailed mode may send several. A nil or empty
// list is treated as a single auto-selected NIC by resolveResources.
type NetworkRequest []NICRequest

// ISORequest is an optional installation ISO.
type ISORequest struct {
	Storage string `json:"storage"`
	File    string `json:"file"`
}

// HardwareUpdater applies post-clone changes and purges failed creations during rollback.
type HardwareUpdater interface {
	UpdateHardware(ctx context.Context, node string, vmid, sockets, cores, memoryMB int, tags []string) error
	SetTags(ctx context.Context, node string, vmid int, tags []string) error
	ResizeDisk(ctx context.Context, node string, vmid int, diskKey string, sizeGB int) error
	AddDisk(ctx context.Context, node string, vmid int, bus, storage string, sizeGB int) (string, error)
	SetCloudInitLogin(ctx context.Context, node string, vmid int, login cluster.CloudInitLogin) error
	SetCloudInitAddress(ctx context.Context, node string, vmid int, address cluster.CloudInitAddress) error
	Action(ctx context.Context, node string, vmid int, action string) error
	Delete(ctx context.Context, node string, vmid int) error
}

// FreeSpaceChecker reads live free space from a storage backend. Used by the create path's hard
// disk-space check before VMID
// allocation. Defined as a narrow interface so vm.Create depends only
// on the method it calls.
type FreeSpaceChecker interface {
	StorageFreeSpace(ctx context.Context, node, storage string) (int64, error)
}

// CreateResult is what a successful creation returns - the task is accepted,
// the VM does not necessarily exist yet.
type CreateResult struct {
	ReleaseOnFailure func()
	Cluster          string
	VMID             int
	Name             string
	Node             string
	UPID             string
	// Warnings reports partial post-clone configuration failures that did
	// not roll the VM back (for example, a failed extra disk add).
	Warnings []string
}

// CreateDeps supplies the catalog, policy and cluster services used during creation.
type CreateDeps struct {
	Store     *store.Store
	Creator   cluster.Creator
	Writer    HardwareUpdater
	FreeSpace FreeSpaceChecker
	Audit     AuditRecorder
	Log       *slog.Logger
	Policy    *policy.Policy
	// VMIDMin and VMIDMax bound the ids given to new VMs (both 0 = Proxmox's
	// next free id). Create fills them from the cluster policy.
	VMIDMin, VMIDMax int
	// Templates is the clone-time freshness backstop's reader: one TemplateByVMID call before a
	// VMID is spent. Nil skips the
	// backstop (unit tests without the live path).
	Templates TemplateReader
	// Hold ties the creation to the server shutdown. Nil runs it untied.
	Hold ShutdownHold
	// Accepted is called once Proxmox has accepted a clone, before the wait: the
	// VMID is known, the steps of the plan are still to come. It reports whether
	// the creation was saved, so that a restart can resume it. Nil skips it.
	Accepted func(CreateResult, ClonePlan) (saved bool)
	// Checkpoint saves the progress of a saved clone after each step.
	Checkpoint func(CloneProgress)
}

// TemplateReader is the clone path's single-template discovery capability
// (TemplateByVMID). Kept narrow so tests can stub discovery.
type TemplateReader interface {
	TemplateByVMID(ctx context.Context, vmid int) (cluster.TemplateVM, error)
}

// Create validates and dispatches a VM creation in the actor's pool.
// The task handler invalidates the index on success. An audit failure after
// dispatch must not tell the client that creation failed.
func Create(ctx context.Context, actor auth.Identity, clusterName string, req CreateRequest, deps CreateDeps) (CreateResult, error) {
	policyService := deps.Policy

	gabarit, err := policyService.Gabarit(ctx, clusterName)
	if err != nil {
		return CreateResult{}, fmt.Errorf("read vmid range: %w", err)
	}

	deps.VMIDMin, deps.VMIDMax = gabarit.VMIDMin, gabarit.VMIDMax

	if err := checkCreationAccess(ctx, actor, deps.Creator); err != nil {
		return CreateResult{}, err
	}

	sources := 0
	if req.ISO != nil {
		sources++
	}

	if req.TemplateID != 0 {
		sources++
	}

	if sources > 1 {
		return CreateResult{}, fmt.Errorf("%w: request carries more than one of iso, templateId", ErrInvalidSource)
	}

	if req.CloudInit != nil && req.TemplateID == 0 {
		return CreateResult{}, fmt.Errorf("%w: it needs a template source", ErrInvalidCloudInit)
	}

	req.Name = NormalizeName(req.Name)

	release, err := reserveCreate(ctx, policyService, clusterName, actor, req.Name)
	if err != nil {
		return CreateResult{}, err
	}

	ctx, done, err := detachCreate(ctx, deps.Hold)
	if err != nil {
		release()

		return CreateResult{}, err
	}
	defer done()

	if req.TemplateID != 0 {
		result, err := createFromTemplate(ctx, policyService, deps, clusterName, actor, req, gabarit.LeaseDays)
		if err != nil {
			releaseSettled(release, err)
		}

		return result, err
	}

	result, err := createFromISO(ctx, policyService, deps, clusterName, actor, req)
	if err != nil {
		release()

		return result, err
	}

	free := result.ReleaseOnFailure
	result.ReleaseOnFailure = func() { release(); free() }
	// The VM is already dispatched, so a lease write failure must not fail
	// the create. It is logged so the VM is visibly unleased.
	policyService.BindResources(clusterName, actor.Pool, result.Name, result.VMID)
	LeaseAfterDispatch(context.WithoutCancel(ctx), deps.Store, deps.Log, clusterName, result.VMID, gabarit.LeaseDays, actor.Pool)

	return result, nil
}

// settleResources ends the size reservation of a clone: a failed one is freed
// unless it is still running, a finished one is followed by VMID.
func settleResources(policyService *policy.Policy, pool string, free func(), result CreateResult, err error) (CreateResult, error) {
	if err != nil {
		releaseSettled(free, err)

		return result, err
	}

	policyService.BindResources(result.Cluster, pool, result.Name, result.VMID)

	return result, nil
}

// reserveCreate validates the name, then checks quota and per-pool name
// uniqueness against the projection plus creates still in flight, so two
// quick requests cannot both pass. A malformed name reports ErrInvalidName
// before the duplicate check runs.
func reserveCreate(ctx context.Context, policyService *policy.Policy, clusterName string, actor auth.Identity, name string) (func(), error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}

	release, err := policyService.ReserveCreate(ctx, clusterName, actor, name)
	if errors.Is(err, policy.ErrNameReserved) {
		return nil, fmt.Errorf("%w: %q is already used by a VM in your pool", ErrNameTaken, name)
	}

	return release, err
}

// ErrPrivilegeLookup prevents dispatch when current privileges cannot be verified.
var ErrPrivilegeLookup = errors.New("cannot verify VM creation privileges")

func checkCreationAccess(ctx context.Context, actor auth.Identity, creator cluster.Creator) error {
	if actor.IsAdmin || actor.Provider == auth.ProviderLocal || actor.Provider == auth.ProviderBootstrap {
		return ErrAdminCannotCreate
	}

	if actor.Pool == "" {
		return ErrNoPool
	}

	blocked, err := creator.SelfServiceBlocked(ctx, actor.Username)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPrivilegeLookup, err)
	}

	if blocked {
		return ErrAdminCannotCreate
	}

	return nil
}
