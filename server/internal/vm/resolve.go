package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"slices"
	"time"
)

// ErrNotFound hides untagged VMs by treating them as absent.
var ErrNotFound = errors.New("vm not found")

// ErrForbidden denies a non-admin access to a tagged VM outside their pool.
var ErrForbidden = errors.New("forbidden")

// FormatVMRef formats a VM reference for human-readable audit and UI output.
// The result is presentation-only and must never be parsed back into route parts.
func FormatVMRef(clusterName string, vmid int) string {
	return fmt.Sprintf("%s:%d", clusterName, vmid)
}

type adminActionRecorder interface {
	RecordAdminAction(ctx context.Context, actor, action, targetType, targetID, detail, ip string)
}

func recordResolveFailed(auditor adminActionRecorder, actor auth.Identity, clusterName string, vmid int, reason string) {
	if auditor == nil {
		return
	}

	targetID := FormatVMRef(clusterName, vmid)
	auditor.RecordAdminAction(context.Background(), actor.Username, "vm.resolve_failed", "vm", targetID, store.AuditDetail(reason), "")
}

// Entity identifies an authorized VM. Its node always comes from inventory.
type Entity struct {
	Cluster string
	VMID    int
	Name    string
	Node    string
	Pool    string
	Status  cluster.VMStatus
	Tags    []string
	// OSType mirrors cluster.VM.OSType - Proxmox's kernel family, not a distro.
	OSType      string
	CPUCores    int
	Sockets     int
	Cores       int
	MemoryTotal int64
	DiskTotal   int64
	Uptime      time.Duration
	Description string
	BootOrder   []string
	Disks       []cluster.Disk
	// SnapshotVolumes and VMStateStorage mirror cluster.VM.
	SnapshotVolumes   []cluster.Disk
	VMStateStorage    string
	CDROM             cluster.CDROMState
	NetworkInterfaces []cluster.NetworkInterface
	// HasSerial is true when the VM carries a serial port (serial0), so the
	// PVMSS Text/serial console is reachable. Mirrors cluster.VM.HasSerial.
	HasSerial bool
	// Keyboard mirrors cluster.VM.Keyboard.
	Keyboard string
	// Agent mirrors cluster.VM.Agent - the config's guest-agent flag - so
	// the detail endpoint can explain absent live IPs without probing a
	// channel that is configured off.
	Agent bool
}

// Resolve checks the pvmss tag and pool ownership on every write using the current projection.
// Admins bypass only the pool check. Callers must use the returned node for cluster writes.
func Resolve(source inventory.LookupSource, actor auth.Identity, clusterName string, vmid int, auditors ...adminActionRecorder) (Entity, error) {
	// Resolve failures are audited when the caller passes a recorder - the
	// same opt-in variadic List uses for its policy read.
	var auditor adminActionRecorder
	if len(auditors) > 0 {
		auditor = auditors[0]
	}

	// A typed-nil store sails past the interface nil check and panics on use.
	if st, ok := auditor.(*store.Store); ok && st == nil {
		auditor = nil
	}

	// The caller already picked the index for clusterName, so a pinned actor
	// must name its own cluster exactly: an empty name would resolve to its
	// cluster here but may have selected another cluster's index upstream.
	if resolved, ok := TargetCluster(actor, clusterName); !ok || resolved != clusterName {
		recordResolveFailed(auditor, actor, clusterName, vmid, "cross-cluster access denied")
		return Entity{}, ErrNotFound
	}

	machine, ok := source.Lookup(clusterName, vmid)
	if !ok {
		recordResolveFailed(auditor, actor, clusterName, vmid, "vm not found or not in PVMSS scope")
		return Entity{}, ErrNotFound
	}

	if !machine.IsManaged() {
		recordResolveFailed(auditor, actor, clusterName, vmid, "vm not in PVMSS scope")
		return Entity{}, ErrNotFound
	}

	if !actor.IsAdmin && (actor.Pool == "" || machine.Pool != actor.Pool) {
		recordResolveFailed(auditor, actor, clusterName, vmid, "cross-pool access denied")
		return Entity{}, ErrForbidden
	}

	disks := cloneDisks(machine.Disks, machine.BootOrder)

	return Entity{
		Cluster:           clusterName,
		VMID:              machine.VMID,
		Name:              machine.Name,
		Node:              machine.Node,
		Pool:              machine.Pool,
		Status:            machine.Status,
		Tags:              append([]string(nil), machine.Tags...),
		OSType:            machine.OSType,
		CPUCores:          machine.CPUCores,
		Sockets:           machine.Sockets,
		Cores:             machine.Cores,
		MemoryTotal:       machine.MemoryTotal,
		DiskTotal:         machine.DiskTotal,
		Uptime:            machine.Uptime,
		Description:       machine.Description,
		BootOrder:         append([]string(nil), machine.BootOrder...),
		Disks:             disks,
		SnapshotVolumes:   slices.Clone(machine.SnapshotVolumes),
		VMStateStorage:    machine.VMStateStorage,
		CDROM:             machine.CDROM,
		NetworkInterfaces: cluster.CloneNetworkInterfaces(machine.NetworkInterfaces),
		HasSerial:         machine.HasSerial,
		Keyboard:          machine.Keyboard,
		Agent:             machine.Agent,
	}, nil
}

// TargetCluster resolves the cluster actor may act on for a request naming
// requested. A non-admin is confined to the cluster it signed in to: pool
// names are per cluster, so the same pool name on another cluster may belong
// to someone else. An empty requested resolves to that cluster. Admins and
// sessions without a cluster (legacy single-cluster) are not confined.
func TargetCluster(actor auth.Identity, requested string) (string, bool) {
	if actor.IsAdmin || actor.Cluster == "" {
		return requested, true
	}

	if requested == "" {
		return actor.Cluster, true
	}

	return requested, requested == actor.Cluster
}

func cloneDisks(disks []cluster.Disk, bootOrder []string) []cluster.Disk {
	cloned := make([]cluster.Disk, len(disks))
	for i, disk := range disks {
		cloned[i] = disk
		cloned[i].IsBoot = isBootDisk(disk, bootOrder)
	}

	return cloned
}

func isBootDisk(disk cluster.Disk, bootOrder []string) bool {
	if len(bootOrder) == 0 {
		return disk.BusIndex == 0
	}

	return slices.Contains(bootOrder, disk.Key)
}
