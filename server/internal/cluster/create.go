package cluster

import "context"

// Creator allocates VMs and tracks the asynchronous tasks that materialize them.
type Creator interface {
	SelfServiceChecker
	// NextVMID delegates allocation to GET /cluster/nextid.
	// Proxmox does not reserve the id, so concurrent creations can collide and callers must retry ErrVMIDTaken.
	NextVMID(ctx context.Context) (int, error)
	// CreateVM dispatches creation and returns its task UPID; success means accepted, not finished.
	CreateVM(ctx context.Context, spec VMSpec) (upid string, err error)
	// HostCPUFlags returns one cpuinfo flag list per online node; an error means the flags are unknown.
	HostCPUFlags(ctx context.Context) ([][]string, error)
	// CloneVM dispatches an asynchronous template clone; callers poll TaskStatus before post-clone config.
	CloneVM(ctx context.Context, spec CloneSpec) (upid string, err error)
	// TaskStatus reads a task live and returns ErrNotFound for an unknown or expired UPID.
	TaskStatus(ctx context.Context, upid string) (TaskStatus, error)
}

// CloneSpec is the validated specification of a clone operation.
// Pool is always the actor's own tenancy anchor, never client-supplied.
// TargetNode is reserved for future cross-node support.
type CloneSpec struct {
	SourceVMID int
	SourceNode string
	NewVMID    int
	Name       string
	Full       bool
	// Storage is the target of a full clone, empty to stay on the source storage.
	Storage string
	// DiskStorages are the storages that receive the disks, for their format.
	DiskStorages []string
	Pool         string
	DiskBus      string
	TargetNode   string
}

// biosOVMF is the Proxmox bios value selecting UEFI firmware.
const biosOVMF = "ovmf"

// VMSpec is the validated specification of a VM to create; Pool is always actor-owned.
// OVMF forces q35 and emits efidisk0 plus tpmstate0 when TPM is set.
// Secure Boot is deliberately not a field: see setUEFIFormKeys for why the EFI key store stays empty.
type VMSpec struct {
	VMID     int
	Node     string
	Name     string
	Pool     string
	Tags     []string
	Sockets  int
	CPUCores int
	MemoryMB int
	// Disks is the boot-first disk layout; an empty list creates a diskless VM or clone.
	Disks   []DiskSpec
	Network NetworkSpec
	ISO     *ISOSpec
	// OSType is the Proxmox kernel family; empty means l26.
	OSType string
	// CPUType is the Proxmox cpu model. Empty means CPUTypeV2AES at the form layer.
	CPUType          string
	BIOS             string
	Machine          string
	TPM              bool
	StartAfterCreate bool
}

// DiskSpec is one virtual disk to provision at creation.
type DiskSpec struct {
	Storage string
	SizeGB  int
	Bus     string

	format string // resolved by CreateVM
}

// NICSpec is one network interface at creation.
// VLAN is admin-imposed isolation, and Firewall is always armed rather than user-exposed.
type NICSpec struct {
	Bridge   string
	Model    string
	VLAN     *int
	Firewall bool
	MAC      string
	RateMbps *int
}

// NetworkSpec is the VM's initial NIC set; empty produces no netN keys.
type NetworkSpec []NICSpec

// ISOSpec is an optional installation ISO attached at creation.
type ISOSpec struct {
	Storage string
	File    string
}

// TaskState is the lifecycle state of an asynchronous cluster task.
type TaskState string

// Task states reported by the cluster client during async operations.
const (
	TaskRunning TaskState = "running"
	TaskOK      TaskState = "ok"
	TaskError   TaskState = "error"
)

// TaskStatus is a live snapshot of an asynchronous task.
type TaskStatus struct {
	UPID  string
	State TaskState
	// Log is human-readable progress, newest line last.
	Log []string
	// ExitMessage is present only when State == TaskError.
	ExitMessage string
	// Warnings carries Proxmox's non-fatal "WARNINGS: N" exit status for a successful task.
	Warnings string
}
