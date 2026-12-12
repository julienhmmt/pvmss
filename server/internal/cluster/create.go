package cluster

import "context"

// Creator is the contract for allocating and tracking a new VM. It is
// deliberately separate from Client (reads) and Writer (mutations of existing
// VMs) - creation is the only operation that produces an asynchronous task a
// caller must then poll.
type Creator interface {
	// NextVMID allocates the next free VMID. It is the single allocation
	// point, delegated to Proxmox's GET /cluster/nextid. That
	// endpoint returns the smallest free ID at call time without reserving
	// it, so two concurrent creations can receive the same integer - the
	// caller must handle ErrVMIDTaken by retrying with a fresh VMID
	// (max 3 attempts).
	NextVMID(ctx context.Context) (int, error)
	// CreateVM dispatches creation of spec and returns the task's UPID.
	// The VM materializes as the task progresses; a successful return means
	// accepted, not finished.
	CreateVM(ctx context.Context, spec VMSpec) (upid string, err error)
	// HostCPUFlags returns the cpuinfo flags of each online node, one list per
	// node. An error means the flags are unknown, not that the cluster is down.
	HostCPUFlags(ctx context.Context) ([][]string, error)
	// CloneVM dispatches a clone of an existing template VM and returns the
	// task's UPID. The clone is asynchronous like CreateVM;
	// the caller polls TaskStatus until completion before post-clone config.
	CloneVM(ctx context.Context, spec CloneSpec) (upid string, err error)
	// TaskStatus reads a task's current state live. Returns
	// ErrNotFound for an unknown or expired UPID.
	TaskStatus(ctx context.Context, upid string) (TaskStatus, error)
}

// CloneSpec is the fully-resolved specification of a clone operation.
// SourceVMID is the Proxmox VMID of the template; SourceNode
// is the node the template lives on. NewVMID is the allocated VMID for the
// clone. Full selects full vs linked clone. Storage is the target storage for
// a full clone (empty = same as source). Pool is the tenancy anchor that owns
// the cloned VM (always the actor's own, never client-supplied).
// SourceDisks is the source VM or template's data-disk layout. Proxmox reads
// that layout itself, but the fake cluster uses it to materialize faithful
// clones in tests and demo mode. TargetNode is reserved for future cross-node
// clone support (currently always empty, clone stays on SourceNode).
type CloneSpec struct {
	SourceVMID  int
	SourceNode  string
	NewVMID     int
	Name        string
	Full        bool
	Storage     string
	Pool        string
	DiskBus     string
	SourceDisks []Disk
	TargetNode  string
}

// biosOVMF is the Proxmox bios value selecting UEFI firmware. Shared between the real create
// path and the fake dataset so both
// recognize the same trigger value.
const biosOVMF = "ovmf"

// VMSpec is the fully-resolved specification of a VM to create. Every field is already
// validated and resolved server-side
// the pool is the actor's own, never client-supplied.
//
// BIOS, Machine, and TPM carry the UEFI/TPM 2.0 options.
// BIOS defaults to "seabios"; Machine defaults to "i440fx". When BIOS is
// "ovmf", the create path forces Machine to "q35" (pegaprox rule: UEFI
// requires q35) and emits efidisk0 (+ tpmstate0 when TPM is set).
// Secure Boot is deliberately not a field: see setUEFIFormKeys for why the
// EFI disk is always provisioned with an empty key store.
type VMSpec struct {
	VMID     int
	Node     string
	Name     string
	Pool     string
	Tags     []string
	Sockets  int
	CPUCores int
	MemoryMB int
	// Disks is the VM's disk layout, boot disk first. The vm layer assigns
	// each disk its bus and per-bus index; a spec with an empty list creates
	// a diskless VM (a template clone's spec carries no disks at all - the
	// clone copies the template's).
	Disks   []DiskSpec
	Network NetworkSpec
	ISO     *ISOSpec
	// OSType is the Proxmox kernel family ("l26", "win10", "win11"). Empty
	// means l26 at the form layer.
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
}

// NICSpec is one network interface card to attach at creation. VLAN is the
// imposed isolation tag (per-cluster, admin-configured - never client-chosen). Firewall is
// always true on PVMSS-created VMs (the Proxmox per-VM firewall is armed by default, not
// user-exposed). MAC and
// RateMbps pass through to the encoder when set.
type NICSpec struct {
	Bridge   string
	Model    string
	VLAN     *int
	Firewall bool
	MAC      string
	RateMbps *int
}

// NetworkSpec is the VM's initial set of NICs (multi-NIC). A
// NetworkSpec with zero entries produces no netN keys - the caller ensures at
// least one NIC before dispatch.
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
	// Warnings carries the task's exitstatus when it succeeded with non-fatal
	// warnings (Proxmox "WARNINGS: N" - a success, not a failure). Present
	// only when State == TaskOK; empty otherwise. The tray surfaces it so a
	// success-with-warnings is distinguishable from a plain success.
	Warnings string
}
