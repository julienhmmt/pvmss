package vm

import (
	"cmp"
	"fmt"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ClonePlan is what PVMSS still has to do once Proxmox has accepted a clone. It
// is saved with the creation, so that a restart can finish it. It must never
// hold a password.
type ClonePlan struct {
	Private *store.PrivateNetwork `json:"private,omitempty"`
	Node    string                `json:"node"`
	Pool    string                `json:"pool"`
	// SourceVMID is the duplicated VM, 0 for a template clone.
	SourceVMID int `json:"sourceVmid,omitempty"`
	// VCPUs and MemoryMB are the final size, held against the pool quota.
	VCPUs     int `json:"vcpus,omitempty"`
	MemoryMB  int `json:"memoryMb,omitempty"`
	LeaseDays int `json:"leaseDays,omitempty"`
	// Hardware is nil when the clone keeps the hardware of its source.
	Hardware *HardwarePlan `json:"hardware,omitempty"`
	// Tags is empty when the clone keeps the tags of its source.
	Tags    []string     `json:"tags,omitempty"`
	Address *AddressPlan `json:"address,omitempty"`
	Login   *LoginPlan   `json:"login,omitempty"`
	// ResizeDisk is the disk to enlarge to ResizeGB, empty for none.
	ResizeDisk string `json:"resizeDisk,omitempty"`
	ResizeGB   int    `json:"resizeGb,omitempty"`
	// InheritedDisks counts the disks of the template, so that a warning names
	// an extra disk as the wizard does.
	InheritedDisks int         `json:"inheritedDisks,omitempty"`
	ExtraDisks     []ExtraDisk `json:"extraDisks,omitempty"`
	Start          bool        `json:"start,omitempty"`
}

// HardwarePlan is the processor and memory requested for a clone.
type HardwarePlan struct {
	Sockets  int `json:"sockets"`
	Cores    int `json:"cores"`
	MemoryMB int `json:"memoryMb"`
}

// AddressPlan is the address reserved for a clone. An empty Address means DHCP.
// The cluster is left out, because renaming it only updates the row.
type AddressPlan struct {
	Bridge  string `json:"bridge,omitempty"`
	VLAN    int    `json:"vlan,omitempty"`
	Address string `json:"address,omitempty"`
	NIC     int    `json:"nic"`
	CIDR    string `json:"cidr,omitempty"`
	Gateway string `json:"gateway,omitempty"`
	DNS     string `json:"dns,omitempty"`
}

// LoginPlan is the account requested for a clone. Its password only exists in
// memory: after a restart, a login that needs one cannot be applied.
type LoginPlan struct {
	User          string   `json:"user"`
	SSHKeys       []string `json:"sshKeys,omitempty"`
	NeedsPassword bool     `json:"needsPassword,omitempty"`
}

// ExtraDisk is one disk to add to a clone.
type ExtraDisk struct {
	Bus     string `json:"bus"`
	Storage string `json:"storage"`
	SizeGB  int    `json:"sizeGb"`
}

// CloneProgress is how far a clone went. The zero value means that the Proxmox
// task may still be running.
type CloneProgress struct {
	// Step is the last finished step. A step that failed is finished too: its
	// warning is kept and it is not tried again.
	Step string `json:"step,omitempty"`
	// Identity is the machine UUID of the clone, empty when it was not read.
	Identity string `json:"identity,omitempty"`
	// DiskKeys are the disk slots used before any extra disk was added, nil when
	// they were not read.
	DiskKeys []string `json:"diskKeys"`
	Warnings []string `json:"warnings,omitempty"`
}

// after returns the progress once step has ended with warnings.
func (progress CloneProgress) after(step string, warnings []string) CloneProgress {
	progress.Step = step
	progress.Warnings = slices.Concat(progress.Warnings, warnings)

	return progress
}

// staysStopped reports whether a failed step forbids the start.
func (progress CloneProgress) staysStopped() bool {
	return slices.ContainsFunc(progress.Warnings, func(warning string) bool { return strings.HasSuffix(warning, leftStopped) })
}

// loginPlan strips the password from login.
func loginPlan(login *cluster.CloudInitLogin) (plan *LoginPlan, password string) {
	if login == nil {
		return nil, ""
	}

	return &LoginPlan{User: login.User, SSHKeys: login.SSHKeys, NeedsPassword: login.Password != ""}, login.Password
}

// plan returns the lease in its saved form.
func (lease *addressLease) plan() *AddressPlan {
	if lease == nil {
		return nil
	}

	return &AddressPlan{
		Bridge: lease.network.Bridge, VLAN: lease.network.VLAN, Address: lease.address,
		NIC: lease.config.NIC, CIDR: lease.config.CIDR, Gateway: lease.config.Gateway, DNS: lease.config.DNS,
	}
}

// lease is the reverse of addressLease.plan.
func (plan *AddressPlan) lease(clusterName string) *addressLease {
	if plan == nil {
		return nil
	}

	return &addressLease{
		network: store.IPNetwork{Cluster: clusterName, Bridge: plan.Bridge, VLAN: plan.VLAN}, address: plan.Address,
		config: cluster.CloudInitAddress{NIC: plan.NIC, CIDR: plan.CIDR, Gateway: plan.Gateway, DNS: plan.DNS},
	}
}

var diskSlotRe = regexp.MustCompile(`^(scsi|virtio|sata|ide)(\d+)$`)

// diskSlots returns the used disk slots of a flat VM config, by bus and number.
// It is never nil.
func diskSlots(cfg map[string]string) []string {
	slots := make([]string, 0, len(cfg))

	for key := range cfg {
		if diskSlotRe.MatchString(key) {
			slots = append(slots, key)
		}
	}

	slices.SortFunc(slots, func(a, b string) int {
		first, second := diskSlotRe.FindStringSubmatch(a), diskSlotRe.FindStringSubmatch(b)
		firstIndex, _ := strconv.Atoi(first[2])
		secondIndex, _ := strconv.Atoi(second[2])

		return cmp.Or(cmp.Compare(first[1], second[1]), cmp.Compare(firstIndex, secondIndex))
	})

	return slots
}

// missingDisks returns the positions of the extra disks that cfg does not have
// yet. Disks are added in order, each in the first free slot of its bus, so the
// new slots of a bus follow the order of extras.
func missingDisks(cfg map[string]string, before []string, extras []ExtraDisk) []int {
	added := slices.DeleteFunc(diskSlots(cfg), func(slot string) bool { return slices.Contains(before, slot) })
	missing := make([]int, 0, len(extras))

	for position, extra := range extras {
		found := slices.IndexFunc(added, func(slot string) bool {
			return diskSlotRe.FindStringSubmatch(slot)[1] == extra.Bus && strings.HasPrefix(cfg[slot], extra.Storage+":")
		})
		if found < 0 {
			missing = append(missing, position)
			continue
		}

		added = slices.Delete(added, found, found+1)
	}

	return missing
}

func (plan ClonePlan) extraDiskWarning(position int) string {
	return fmt.Sprintf(warnExtraDiskFailed, max(plan.InheritedDisks, 1)+position+1)
}
