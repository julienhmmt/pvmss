package vm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"slices"
	"strings"
	"time"
)

var (
	// ErrInvalidIPRange reports a range an administrator cannot save.
	ErrInvalidIPRange = errors.New("invalid IP range")
	// ErrNoFreeAddress reports a network whose range is used up.
	ErrNoFreeAddress = errors.New("no free IP address on this network")
)

const (
	minIPRangePrefix = 16
	maxIPRangePrefix = 30
	maxIPRangeDNS    = 3
	maxVLANTag       = 4094
	// staleAllocationAge is how long an allocation is kept for a VM the
	// inventory does not list. It outlives the slowest create.
	staleAllocationAge = time.Hour
	// freshInventoryAge bounds the inventory that may prove a VM is gone.
	freshInventoryAge = 5 * time.Minute
)

// CheckIPRange validates a range and returns it in canonical form.
func CheckIPRange(row store.IPRange) (store.IPRange, error) {
	if row.Bridge == "" || row.VLAN < 0 || row.VLAN > maxVLANTag {
		return store.IPRange{}, fmt.Errorf("%w: bridge or VLAN", ErrInvalidIPRange)
	}

	if row.Prefix < minIPRangePrefix || row.Prefix > maxIPRangePrefix {
		return store.IPRange{}, fmt.Errorf("%w: the prefix must be between %d and %d", ErrInvalidIPRange, minIPRangePrefix, maxIPRangePrefix)
	}

	first, last, err := rangeBounds(row)
	if err != nil {
		return store.IPRange{}, err
	}

	subnet := netip.PrefixFrom(first, row.Prefix).Masked()
	if !usableHost(subnet, first) || !usableHost(subnet, last) || last.Less(first) {
		return store.IPRange{}, fmt.Errorf("%w: the first and last addresses must be in order, in the same network", ErrInvalidIPRange)
	}

	row.FirstIP, row.LastIP = first.String(), last.String()

	if row.Gateway, err = checkGateway(row.Gateway, subnet, first, last); err != nil {
		return store.IPRange{}, err
	}

	row.DNS, err = checkDNSServers(row.DNS)

	return row, err
}

func checkGateway(raw string, subnet netip.Prefix, first, last netip.Addr) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}

	gateway, err := parseIPv4(raw)
	if err != nil || !usableHost(subnet, gateway) || (!gateway.Less(first) && !last.Less(gateway)) {
		return "", fmt.Errorf("%w: the gateway must be in the network, outside the range", ErrInvalidIPRange)
	}

	return gateway.String(), nil
}

func checkDNSServers(raw string) (string, error) {
	servers := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' })
	if len(servers) > maxIPRangeDNS {
		return "", fmt.Errorf("%w: at most %d DNS servers", ErrInvalidIPRange, maxIPRangeDNS)
	}

	for _, server := range servers {
		if _, err := parseIPv4(server); err != nil {
			return "", fmt.Errorf("%w: DNS server %q", ErrInvalidIPRange, server)
		}
	}

	return strings.Join(servers, " "), nil
}

func parseIPv4(raw string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || !addr.Is4() {
		return netip.Addr{}, fmt.Errorf("%w: not an IPv4 address", ErrInvalidIPRange)
	}

	return addr, nil
}

func rangeBounds(row store.IPRange) (first, last netip.Addr, err error) {
	if first, err = parseIPv4(row.FirstIP); err != nil {
		return first, last, err
	}

	last, err = parseIPv4(row.LastIP)

	return first, last, err
}

// usableHost reports whether addr is in subnet and is neither its network nor
// its broadcast address.
func usableHost(subnet netip.Prefix, addr netip.Addr) bool {
	return subnet.Contains(addr) && addr != subnet.Addr() && subnet.Contains(addr.Next())
}

// IPRangeUsage counts a range's addresses, and those already taken.
func IPRangeUsage(ctx context.Context, st *store.Store, index *inventory.Index, row store.IPRange) (total, used int, err error) {
	first, last, err := rangeBounds(row)
	if err != nil {
		return 0, 0, err
	}

	allocations, err := st.ListIPAllocations(ctx, row.IPNetwork)
	if err != nil {
		return 0, 0, err
	}

	taken := takenAddresses(index, row.IPNetwork)

	for _, allocation := range allocations {
		if addr, err := netip.ParseAddr(allocation.Address); err == nil {
			taken[addr] = true
		}
	}

	for addr := first; !last.Less(addr); addr = addr.Next() {
		total++

		if taken[addr] {
			used++
		}
	}

	return total, used, nil
}

// takenAddresses lists the addresses VMs already use on a network, managed by
// PVMSS or not: those in their Proxmox config and those the guest reports.
func takenAddresses(index *inventory.Index, network store.IPNetwork) map[netip.Addr]bool {
	taken := make(map[netip.Addr]bool)
	if index == nil {
		return taken
	}

	for _, machine := range index.ByVMID {
		for _, nic := range machine.NetworkInterfaces {
			if nicNetwork(network.Cluster, nic) != network {
				continue
			}

			for _, raw := range append([]string{nic.StaticIP}, nic.IPAddresses...) {
				host, _, _ := strings.Cut(raw, "/")
				if addr, err := netip.ParseAddr(host); err == nil {
					taken[addr] = true
				}
			}
		}
	}

	return taken
}

func nicNetwork(clusterName string, nic cluster.NetworkInterface) store.IPNetwork {
	network := store.IPNetwork{Cluster: clusterName, Bridge: nic.Bridge}
	if nic.VLAN != nil {
		network.VLAN = *nic.VLAN
	}

	return network
}

// addressLease is an address reserved for a VM being created. An empty address
// puts the VM on DHCP.
type addressLease struct {
	network store.IPNetwork
	address string
	config  cluster.CloudInitAddress
}

// RangeForNICs returns the range that serves a VM's first network card. Other
// cards stay on DHCP: one address and one gateway are enough to reach the VM.
func RangeForNICs(ranges []store.IPRange, clusterName string, nics []cluster.NetworkInterface) (store.IPRange, int, bool) {
	if len(nics) == 0 {
		return store.IPRange{}, 0, false
	}

	nic := slices.MinFunc(nics, func(a, b cluster.NetworkInterface) int { return cmp.Compare(a.Index, b.Index) })
	network := nicNetwork(clusterName, nic)

	for _, row := range ranges {
		if row.IPNetwork == network {
			return row, nic.Index, true
		}
	}

	return store.IPRange{}, 0, false
}

// leaseAddress reserves the first free address of the range that serves nics.
// It returns nil when no range does: the VM then uses DHCP.
func leaseAddress(ctx context.Context, deps CreateDeps, clusterName string, nics []cluster.NetworkInterface) (*addressLease, error) {
	ranges, err := deps.Store.ListIPRanges(ctx, clusterName)
	if err != nil {
		return nil, err
	}

	row, nicIndex, ok := RangeForNICs(ranges, clusterName, nics)
	if !ok {
		return nil, nil //nolint:nilnil // no range on this network is a valid outcome
	}

	first, last, err := rangeBounds(row)
	if err != nil {
		return nil, err
	}

	index, err := deps.Policy.Inventory(clusterName)
	if err != nil {
		return nil, err
	}

	if err := releaseStaleAddresses(ctx, deps.Store, index, row.IPNetwork, time.Now()); err != nil {
		return nil, err
	}

	taken := takenAddresses(index, row.IPNetwork)

	for addr := first; !last.Less(addr); addr = addr.Next() {
		if taken[addr] {
			continue
		}

		reserved, err := deps.Store.ReserveIPAddress(ctx, row.IPNetwork, addr.String())
		if err != nil {
			return nil, err
		}

		if reserved {
			return &addressLease{network: row.IPNetwork, address: addr.String(), config: cluster.CloudInitAddress{
				NIC: nicIndex, CIDR: netip.PrefixFrom(addr, row.Prefix).String(), Gateway: row.Gateway, DNS: row.DNS,
			}}, nil
		}
	}

	return nil, ErrNoFreeAddress
}

// leaseTemplateAddress reserves an address for a clone of tmpl. It returns nil
// when the guest could not use one.
func leaseTemplateAddress(ctx context.Context, deps CreateDeps, clusterName string, tmpl cluster.TemplateVM) (*addressLease, error) {
	if !templateLiveKnown(tmpl) || !SupportsCloudInitAddress(tmpl) {
		return nil, nil //nolint:nilnil // no address is a valid outcome
	}

	return leaseAddress(ctx, deps, clusterName, tmpl.NetworkInterfaces)
}

// SupportsCloudInitAddress reports whether a clone of tmpl can receive a fixed
// address. Its own user-data does not matter: the network part is separate.
func SupportsCloudInitAddress(tmpl cluster.TemplateVM) bool {
	return tmpl.CloudInitCapable && !tmpl.CustomNetwork && !strings.HasPrefix(tmpl.OSType, "w")
}

// leaseCopyAddress reserves an address for a copy of a VM. A source with a
// fixed address needs one: the copy would otherwise start with the same address.
// Without a range the copy uses DHCP. It returns nil when the source has none.
func leaseCopyAddress(ctx context.Context, deps CreateDeps, clusterName string, nics []cluster.NetworkInterface) (*addressLease, error) {
	fixed := slices.IndexFunc(nics, func(nic cluster.NetworkInterface) bool { return nic.StaticIP != "" })
	if fixed < 0 {
		return nil, nil //nolint:nilnil // the source uses DHCP, and so will its copy
	}

	lease, err := leaseAddress(ctx, deps, clusterName, nics)
	if lease == nil && err == nil {
		lease = &addressLease{config: cluster.CloudInitAddress{NIC: nics[fixed].Index}}
	}

	return lease, err
}

// releaseStaleAddresses frees the addresses of VMs deleted outside PVMSS. It
// acts only on a fresh inventory with every node online, so a VM that is merely
// unreachable keeps its address.
func releaseStaleAddresses(ctx context.Context, st *store.Store, index *inventory.Index, network store.IPNetwork, now time.Time) error {
	if index == nil || now.Sub(index.RefreshedAt) > freshInventoryAge ||
		slices.ContainsFunc(index.Nodes, func(node cluster.Node) bool { return node.Status != cluster.NodeOnline }) {
		return nil
	}

	allocations, err := st.ListIPAllocations(ctx, network)
	if err != nil {
		return err
	}

	for _, allocation := range allocations {
		if _, exists := index.ByVMID[allocation.VMID]; exists || now.Sub(allocation.AllocatedAt) < staleAllocationAge {
			continue
		}

		if err := st.ReleaseIPAddress(ctx, network, allocation.Address, allocation.VMID); err != nil {
			return err
		}
	}

	return nil
}

// release frees a lease whose VM was not created. A failure is logged: the
// address is recovered later as a stale allocation. vmid is the VM the address
// is held for, 0 before it is bound.
func (lease *addressLease) release(ctx context.Context, deps CreateDeps, vmid int) {
	if lease == nil || lease.address == "" {
		return
	}

	if err := deps.Store.ReleaseIPAddress(context.WithoutCancel(ctx), lease.network, lease.address, vmid); err != nil {
		deps.Log.ErrorContext(ctx, "ip address not released", "component", "vm", "cluster", lease.network.Cluster, "error", err)
	}
}

// apply binds the lease to its VM and writes the address to the VM's
// cloud-init options.
func (lease *addressLease) apply(ctx context.Context, deps CreateDeps, node string, vmid int) error {
	if lease.address != "" {
		if err := deps.Store.BindIPAddress(ctx, lease.network, lease.address, vmid); err != nil {
			return err
		}
	}

	return deps.Writer.SetCloudInitAddress(ctx, node, vmid, lease.config)
}

// dropAddressRows frees a deleted VM's addresses. A failure is logged, never
// returned: the VM is already gone.
func dropAddressRows(ctx context.Context, deps WriteDeps) {
	if deps.Store == nil {
		return
	}

	if err := deps.Store.ReleaseVMIPAddresses(ctx, deps.ClusterName, deps.VMID); err != nil && deps.Log != nil {
		deps.Log.ErrorContext(ctx, "vm ip addresses not released after delete", "component", "vm", "cluster", deps.ClusterName, "vmid", deps.VMID, "error", err)
	}
}
