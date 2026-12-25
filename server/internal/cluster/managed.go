package cluster

import "slices"

const (
	// ManagedTag marks a VM as managed by PVMSS. Proxmox VMs without it are
	// invisible to PVMSS.
	ManagedTag = "pvmss"
	// ManagedPoolPrefix starts the name of every pool and user PVMSS creates.
	ManagedPoolPrefix = "pvmss-"
)

// Binary units: Proxmox reports sizes in bytes and takes memory in MiB and
// disks in GiB.
const (
	MiB int64 = 1 << 20
	GiB int64 = 1 << 30
)

// IsManaged reports whether the VM carries the PVMSS tag.
func (vm VM) IsManaged() bool {
	return slices.Contains(vm.Tags, ManagedTag)
}
