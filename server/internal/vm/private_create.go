package vm

import (
	"context"
	"errors"
	"net/netip"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"slices"
)

func privateCreationTarget(ctx context.Context, deps CreateDeps, name, node, pool string) (privateTarget, error) {
	client, ok := deps.Writer.(privateClient)
	if !ok {
		return privateTarget{}, store.ErrNetworkUnavailable
	}

	limits, err := deps.Policy.Gabarit(ctx, name)
	if err != nil {
		return privateTarget{}, err
	}

	return privateTarget{client: client, st: deps.Store, clusterName: name, node: node, pool: pool, limit: limits.MaxNetworkCards}, nil
}

func (t privateTarget) plan(ctx context.Context, nics []cluster.NetworkInterface) (*store.PrivateNetwork, error) {
	if len(nics) == 0 || len(nics) >= cluster.NetworkSlots || (t.limit > 0 && len(nics) >= t.limit) {
		return nil, ErrNetworkCardsExceedLimit
	}

	claim, err := t.claim(ctx, true)
	if err != nil {
		return nil, errors.Join(store.ErrNetworkUnavailable, err)
	}

	resources, err := catalog.ApprovedResources(ctx, t.st, t.clusterName)
	if err != nil {
		return nil, err
	}

	for _, nic := range nics {
		if !resources.HasBridge(nic.Bridge, t.node) {
			return nil, ErrBridgeNotApproved
		}
	}

	if err := t.checkNetworks(ctx, claim, nics); err != nil {
		return nil, err
	}

	addresses, err := t.st.PrivateAddresses(ctx, t.clusterName, claim)
	if err != nil {
		return nil, err
	}

	if len(addresses) >= 254 {
		return nil, ErrNoFreeAddress
	}

	return &claim, nil
}

func checkPrivateRange(row store.IPRange, claim store.PrivateNetwork) error {
	first, _, err := rangeBounds(row)
	if err != nil {
		return err
	}

	return checkPrivateOverlap(claim.Subnet, []cluster.NetworkInterface{{StaticIP: netip.PrefixFrom(first, row.Prefix).String()}})
}

func templatePrivateNetwork(ctx context.Context, deps CreateDeps, name, pool string, requested bool, live cluster.TemplateVM) (*store.PrivateNetwork, error) {
	cfg, err := deps.Store.PreparedNetworks(ctx, name)
	if err != nil {
		return nil, err
	}

	if len(cfg.VNets) > 0 && !templateLiveKnown(live) {
		return nil, ErrNotApproved
	}

	for _, nic := range live.NetworkInterfaces {
		if cfg.Reserved(nic.Bridge) {
			return nil, ErrNotApproved
		}
	}

	if !requested {
		return nil, nil
	} //nolint:nilnil // optional extra NIC

	target, err := privateCreationTarget(ctx, deps, name, live.Node, pool)
	if err != nil {
		return nil, err
	}

	return target.plan(ctx, live.NetworkInterfaces)
}

// Copy validation applies the shared VLAN and address policy only to shared
// NICs. The private NIC is inherited by Proxmox and receives a fresh address.
func copyPrivateNetwork(ctx context.Context, deps CreateDeps, name string, source *Entity) (*store.PrivateNetwork, error) {
	cfg, err := deps.Store.PreparedNetworks(ctx, name)
	if err != nil {
		return nil, err
	}

	if len(cfg.VNets) > 0 {
		if err := checkLivePrivateNICs(ctx, deps.Writer, *source, cfg, "current"); err != nil {
			return nil, err
		}
	}

	index := slices.IndexFunc(source.NetworkInterfaces, func(n cluster.NetworkInterface) bool { return cfg.Reserved(n.Bridge) })
	if index < 0 {
		return nil, nil
	} //nolint:nilnil // no private NIC on source

	nic := source.NetworkInterfaces[index]
	if nic.Bridge != cfg.ForPool(source.Pool).VNet || nic.VLAN != nil {
		return nil, ErrNotApproved
	}

	source.NetworkInterfaces = slices.Delete(slices.Clone(source.NetworkInterfaces), index, index+1)

	target, err := privateCreationTarget(ctx, deps, name, source.Node, source.Pool)
	if err != nil {
		return nil, err
	}

	target.vmid = source.VMID

	return target.plan(ctx, source.NetworkInterfaces)
}

func applyPrivateNetwork(ctx context.Context, job cloneJob, _ CloneProgress) []string {
	if job.plan.Private == nil {
		return nil
	}

	if err := job.provisionPrivate(ctx); err != nil {
		return job.failed(ctx, stepPrivate, warnAddressFailed, err)
	}

	return nil
}

func (job cloneJob) provisionPrivate(ctx context.Context) error {
	defer job.deps.Store.LockPrivateNetworks()()

	t, err := privateCreationTarget(ctx, job.deps, job.result.Cluster, job.result.Node, job.plan.Pool)
	if err != nil {
		return err
	}

	t.vmid = job.result.VMID

	claim, err := t.claim(ctx, true)
	if err != nil {
		return err
	}

	if claim != *job.plan.Private {
		return store.ErrNetworkUnavailable
	}

	resources, err := catalog.ApprovedResources(ctx, t.st, t.clusterName)
	if err != nil {
		return err
	}

	_, err = t.attach(ctx, claim, cluster.PrivateNICChange{Bridge: claim.VNet, Approved: approvedNames(resources, t.node), Limit: t.limit, Provision: true})

	return err
}

func dispatchISO(ctx context.Context, deps CreateDeps, name string, spec cluster.VMSpec, private bool) (int, string, error) {
	if !private {
		return dispatchCreateWithRetry(ctx, deps, spec)
	}

	defer deps.Store.LockPrivateNetworks()()

	target, err := privateCreationTarget(ctx, deps, name, spec.Node, spec.Pool)
	if err != nil {
		return 0, "", err
	}

	nics := make([]cluster.NetworkInterface, len(spec.Network))
	for i, nic := range spec.Network {
		nics[i] = cluster.NetworkInterface{Index: i, Bridge: nic.Bridge, VLAN: nic.VLAN}
	}

	claim, err := target.plan(ctx, nics)
	if err != nil {
		return 0, "", err
	}

	reserved, err := deps.Store.PrivateAddresses(ctx, name, *claim)
	if err != nil {
		return 0, "", err
	}

	spec.Network = append(spec.Network, cluster.NICSpec{Bridge: claim.VNet, Model: defaultNetworkModel, Firewall: true})

	return retryWithFreshVMID(ctx, deps, spec.VMID, "create", func(id int) (string, error) {
		if reserved[id] != "" {
			return "", cluster.ErrVMIDTaken
		}

		spec.VMID = id
		if _, err := deps.Store.PrivateAddress(ctx, name, *claim, id); err != nil {
			return "", err
		}

		upid, err := deps.Creator.CreateVM(ctx, spec)
		if err != nil {
			err = errors.Join(err, deps.Store.DropPrivateAddress(context.WithoutCancel(ctx), name, *claim, id))
		}

		return upid, err
	})
}

func (t privateTarget) checkNetworks(ctx context.Context, claim store.PrivateNetwork, nics []cluster.NetworkInterface) error {
	if err := checkPrivateOverlap(claim.Subnet, nics); err != nil {
		return err
	}

	ranges, err := t.st.ListIPRanges(ctx, t.clusterName)
	if err != nil {
		return err
	}

	for _, nic := range nics {
		if row, _, ok := RangeForNICs(ranges, t.clusterName, []cluster.NetworkInterface{nic}); ok {
			if err := checkPrivateRange(row, claim); err != nil {
				return err
			}
		}
	}

	return nil
}
