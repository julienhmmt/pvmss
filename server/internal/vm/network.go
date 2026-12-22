package vm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"slices"
)

var (
	// ErrBridgeNotApproved reports a bridge absent from the catalog.
	ErrBridgeNotApproved = errors.New("bridge is not approved")
	// ErrNetworkCardsExceedLimit reports a network-card bound violation.
	ErrNetworkCardsExceedLimit = errors.New("network cards exceed limit")
	// ErrInvalidNetworkModel reports an unsupported NIC model.
	ErrInvalidNetworkModel = errors.New("invalid network model")
	// ErrInvalidNetworkIndex reports a NIC slot outside the supported range.
	ErrInvalidNetworkIndex = errors.New("invalid network interface index")
	// ErrDuplicateNetworkIndex reports repeated interface indexes.
	ErrDuplicateNetworkIndex = errors.New("duplicate network interface index")
	// ErrLastNetworkCard reports a non-admin removing every NIC.
	ErrLastNetworkCard = errors.New("at least one network card must remain")
)

// NetworkDependencies contains the resolved VM write dependencies for network updates.
type NetworkDependencies struct {
	Index       *inventory.Index
	Actor       auth.Identity
	ClusterName string
	VMID        int
	Writer      cluster.Writer
	Resources   catalog.Resources
	Policy      *policy.Policy
	Gabarit     policy.Gabarit
	Audit       AuditRecorder
	Refresher   IndexRefresher
}

// UpdateNetwork replaces a VM's desired network interface list while preserving
// server-derived MAC and guest-agent IP fields.
func UpdateNetwork(ctx context.Context, deps NetworkDependencies, requested []cluster.NetworkInterface) ([]cluster.NetworkInterface, error) {
	entity, err := resolveNetworkTarget(deps)
	if err != nil {
		return nil, err
	}

	gabarit, err := resolveGabarit(ctx, deps.Policy, deps.Gabarit, deps.ClusterName, func(g policy.Gabarit) bool { return g.MaxNetworkCards > 0 })
	if err != nil {
		return nil, err
	}

	// A zero gabarit field means no cap.
	if gabarit.MaxNetworkCards != 0 && len(requested) > gabarit.MaxNetworkCards {
		return nil, ErrNetworkCardsExceedLimit
	}

	updated, err := mergeNetworkRequest(deps, requested, entity, gabarit)
	if err != nil {
		return nil, err
	}

	if err := deps.Writer.UpdateNetwork(ctx, entity.Node, entity.VMID, updated); err != nil {
		return nil, fmt.Errorf("update network: %w", err)
	}

	if err := deps.Audit.RecordAction(ctx, deps.Actor.Username, deps.ClusterName, deps.VMID, "network_update"); err != nil {
		return nil, fmt.Errorf("record network audit: %w", err)
	}

	if _, err := deps.Refresher.Refresh(ctx); err != nil {
		return nil, fmt.Errorf("refresh inventory after network write: %w", err)
	}

	return updated, nil
}

// mergeNetworkRequest validates the requested NIC list and merges each entry
// with the server-owned state of the live NIC at the same index: MAC and
// guest-agent IPs, options the request cannot set (firewall, mtu), and tenant
// isolation for non-admins.
func mergeNetworkRequest(deps NetworkDependencies, requested []cluster.NetworkInterface, entity Entity, gabarit policy.Gabarit) ([]cluster.NetworkInterface, error) {
	existing := networkByIndex(entity.NetworkInterfaces)
	updated := make([]cluster.NetworkInterface, 0, len(requested))

	// The VM's NICs hold its VLAN and rate limit: removing them all, then adding
	// one back, would shed both.
	if !deps.Actor.IsAdmin && len(requested) == 0 && len(existing) > 0 {
		return nil, ErrLastNetworkCard
	}

	seen := make(map[int]bool, len(requested))
	for _, iface := range requested {
		if iface.Index < 0 || iface.Index >= cluster.NetworkSlots {
			return nil, ErrInvalidNetworkIndex
		}

		if seen[iface.Index] {
			return nil, ErrDuplicateNetworkIndex
		}

		seen[iface.Index] = true
		if !deps.Resources.HasBridge(iface.Bridge, entity.Node) {
			return nil, fmt.Errorf("%w: %s", ErrBridgeNotApproved, iface.Bridge)
		}

		if !allowedNetworkModels[iface.Model] {
			return nil, fmt.Errorf("%w: %s", ErrInvalidNetworkModel, iface.Model)
		}

		current := existing[iface.Index]
		iface.MAC = current.MAC
		iface.IPAddresses = append([]string(nil), current.IPAddresses...)
		iface.Firewall = current.Firewall
		iface.MTU = current.MTU

		if !deps.Actor.IsAdmin {
			// A NIC in a new slot has no limits of its own: it takes those of the VM's first NIC.
			limits, known := existing[iface.Index]
			if !known && len(entity.NetworkInterfaces) > 0 {
				limits = existing[slices.Min(slices.Collect(maps.Keys(existing)))]
			}

			iface = keepTenantIsolation(iface, limits, gabarit.IsolationVLANTag)
		}

		updated = append(updated, iface)
	}

	return updated, nil
}

// keepTenantIsolation pins the VLAN and rate limit of a non-admin's NIC: they
// isolate tenants, so the NIC stays on the imposed isolation VLAN (or the one
// in limits) at the rate in limits, whatever the request asked.
func keepTenantIsolation(iface, limits cluster.NetworkInterface, isolationVLANTag int) cluster.NetworkInterface {
	iface.VLAN = limits.VLAN
	if isolationVLANTag > 0 {
		iface.VLAN = &isolationVLANTag
	}

	iface.RateMbps = limits.RateMbps

	return iface
}

func resolveNetworkTarget(deps NetworkDependencies) (Entity, error) {
	if deps.Index == nil {
		return Entity{}, ErrNotFound
	}

	return Resolve(deps.Index, deps.Actor, deps.ClusterName, deps.VMID)
}

func networkByIndex(interfaces []cluster.NetworkInterface) map[int]cluster.NetworkInterface {
	result := make(map[int]cluster.NetworkInterface, len(interfaces))
	for _, iface := range interfaces {
		result[iface.Index] = iface
	}

	return result
}
