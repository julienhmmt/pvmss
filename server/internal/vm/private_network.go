package vm

import (
	"context"
	"errors"
	"net/netip"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"slices"
)

type privateClient interface {
	PrivateNICReferenced(context.Context, string, int, string) (bool, error)
	PreparedZone(context.Context, string) (cluster.PreparedZone, error)
	Topology(context.Context) (cluster.Snapshot, error)
	ChangePrivateNIC(context.Context, string, int, cluster.PrivateNICChange) error
}

type privateTarget struct {
	st                      *store.Store
	client                  privateClient
	clusterName, node, pool string
	vmid                    int
	limit                   int
}

func (t privateTarget) claim(ctx context.Context, attach bool) (store.PrivateNetwork, error) {
	cfg, err := t.st.PreparedNetworks(ctx, t.clusterName)
	if err != nil {
		return store.PrivateNetwork{}, err
	}

	claim := cfg.ForPool(t.pool)
	if cfg.Pending || t.pool == "" || claim.VNet == "" || t.node != cfg.Node || (attach && !cfg.Enabled) {
		return claim, store.ErrNetworkUnavailable
	}

	if !attach {
		return claim, nil
	}

	live, err := t.client.PreparedZone(ctx, cfg.Zone)
	if err != nil {
		return claim, err
	}

	if live.Node != t.node || !matchesPrivateVNet(cfg, live, claim.VNet) {
		return claim, cluster.ErrUnsafeZone
	}

	return claim, t.checkOwners(ctx, live.References[claim.VNet])
}

func matchesPrivateVNet(cfg store.PreparedNetworks, live cluster.PreparedZone, vnet string) bool {
	if !slices.Contains(live.VNets, vnet) {
		return false
	}

	return !cfg.OnDemand || (cfg.Markers[vnet] != "" && cfg.Markers[vnet] == live.Markers[vnet])
}

// Fail closed if a restored database disagrees with live guest ownership.
func (t privateTarget) checkOwners(ctx context.Context, ids []int) error {
	snap, err := t.client.Topology(ctx)
	if err != nil {
		return err
	}

	owned := make(map[int]bool)

	for _, guest := range snap.VMs {
		if guest.Pool == t.pool && guest.Node == t.node {
			owned[guest.VMID] = true
		}
	}

	if t.vmid != 0 && !owned[t.vmid] {
		return ErrForbidden
	}

	for _, id := range ids {
		if !owned[id] {
			return cluster.ErrUnsafeZone
		}
	}

	return nil
}

func approvedNames(resources catalog.Resources, node string) []string {
	var names []string

	for _, b := range resources.Bridges {
		if b.Node == node {
			names = append(names, b.Name)
		}
	}

	return names
}

func checkPrivateOverlap(subnet string, nics []cluster.NetworkInterface) error {
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil {
		return store.ErrNetworkUnavailable
	}

	for _, nic := range nics {
		for _, raw := range append([]string{nic.StaticIP}, nic.IPAddresses...) {
			if ip, err := netip.ParseAddr(raw); err == nil && prefix.Contains(ip) {
				return store.ErrNetworkUnavailable
			}

			if other, err := netip.ParsePrefix(raw); err == nil && prefix.Overlaps(other) {
				return store.ErrNetworkUnavailable
			}
		}
	}

	return nil
}

// ChangePrivateNIC adds or removes only the calling pool's private interface.
func ChangePrivateNIC(ctx context.Context, deps NetworkDependencies, attach bool) (string, error) {
	entity, err := deps.resolve()
	if err != nil {
		return "", err
	}

	if deps.Actor.IsAdmin || deps.Actor.Pool != entity.Pool || (attach && deps.Actor.CreationBlocked) {
		return "", ErrForbidden
	}

	client, ok := deps.Writer.(privateClient)
	if !ok || deps.Store == nil {
		return "", store.ErrNetworkUnavailable
	}

	limits, err := resolveGabarit(ctx, deps.Policy, deps.Gabarit, deps.ClusterName, func(g policy.Gabarit) bool { return g.MaxNetworkCards > 0 })
	if err != nil {
		return "", err
	}

	target := privateTarget{st: deps.Store, client: client, clusterName: deps.ClusterName, node: entity.Node, pool: entity.Pool, vmid: entity.VMID, limit: limits.MaxNetworkCards}

	cidr, err := target.change(ctx, deps.Resources, entity.NetworkInterfaces, attach)
	if err != nil {
		return "", err
	}

	action := "private_network.detach"
	if attach {
		action = "private_network.attach"
	}

	deps.record(ctx, action)

	return cidr, deps.refresh(ctx, "private network")
}

func (t privateTarget) change(ctx context.Context, resources catalog.Resources, nics []cluster.NetworkInterface, attach bool) (string, error) {
	defer t.st.LockPrivateNetworks()()

	claim, err := t.claim(ctx, attach)
	if err != nil {
		return "", err
	}

	change := cluster.PrivateNICChange{Bridge: claim.VNet, Approved: approvedNames(resources, t.node), Limit: t.limit}
	if !attach {
		if err := t.checkOwners(ctx, nil); err != nil {
			return "", err
		}

		return "", t.detach(ctx, claim, change)
	}

	if t.limit > 0 && len(nics) >= t.limit {
		return "", ErrNetworkCardsExceedLimit
	}

	if err := t.checkNetworks(ctx, claim, nics); err != nil {
		return "", err
	}

	return t.attach(ctx, claim, change)
}

func (t privateTarget) attach(ctx context.Context, claim store.PrivateNetwork, change cluster.PrivateNICChange) (string, error) {
	addresses, err := t.st.PrivateAddresses(ctx, t.clusterName, claim)
	if err != nil {
		return "", err
	}

	cidr, err := t.st.PrivateAddress(ctx, t.clusterName, claim, t.vmid)
	if err != nil {
		return "", err
	}

	change.CIDR = cidr

	err = t.client.ChangePrivateNIC(ctx, t.node, t.vmid, change)
	if err != nil && addresses[t.vmid] == "" && errors.Is(err, cluster.ErrUnsafeZone) {
		return "", errors.Join(err, t.st.DropPrivateAddress(ctx, t.clusterName, claim, t.vmid))
	}

	return cidr, err
}

func (t privateTarget) detach(ctx context.Context, claim store.PrivateNetwork, change cluster.PrivateNICChange) error {
	addresses, err := t.st.PrivateAddresses(ctx, t.clusterName, claim)
	if err != nil {
		return err
	}

	change.Detach = true

	change.CIDR = addresses[t.vmid]
	if err := t.client.ChangePrivateNIC(ctx, t.node, t.vmid, change); err != nil {
		return err
	}

	used, err := t.client.PrivateNICReferenced(ctx, t.node, t.vmid, claim.VNet)
	if err != nil || used {
		return err
	}

	return t.st.DropPrivateAddress(ctx, t.clusterName, claim, t.vmid)
}

// checkLivePrivateNICs refuses a stale source or a rollback that would
// reconnect a detached VM. Reattach through the normal guarded path first.
func checkLivePrivateNICs(ctx context.Context, reader any, entity Entity, cfg store.PreparedNetworks, name string) error {
	source, ok := reader.(cluster.SnapshotConfigReader)
	if !ok {
		return ErrNotApproved
	}

	raw, err := source.SnapshotConfig(ctx, entity.Node, entity.VMID, name)
	if err != nil {
		return err
	}

	if len(raw) == 0 {
		return ErrNotApproved
	}

	own := cfg.ForPool(entity.Pool)
	expected := make(map[int]string)

	for _, nic := range entity.NetworkInterfaces {
		if cfg.Reserved(nic.Bridge) {
			expected[nic.Index] = nic.Bridge
		}
	}

	for _, nic := range cluster.ConfigNetworks(raw) {
		if !cfg.Reserved(nic.Bridge) {
			continue
		}

		if nic.Bridge != own.VNet || nic.Bridge != expected[nic.Index] || nic.VLAN != nil {
			return ErrNotApproved
		}

		delete(expected, nic.Index)
	}

	if len(expected) != 0 {
		return ErrNotApproved
	}

	return nil
}
