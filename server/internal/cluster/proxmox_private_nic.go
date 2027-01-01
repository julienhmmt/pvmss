package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// PrivateNICChange only targets a server-selected VNet. Initial provisioning
// may write cloud-init. An existing guest gets a bare card.
type PrivateNICChange struct {
	Bridge    string
	CIDR      string
	Approved  []string
	Limit     int
	Provision bool
	Detach    bool
}

// ChangePrivateNIC patches a single slot with a config digest. It never
// rewrites the primary NIC, its VLAN, DNS, gateway or other guest settings.
func (p Proxmox) ChangePrivateNIC(ctx context.Context, node string, id int, change PrivateNICChange) error {
	rest := p.rest()

	cfg, err := fetchVMConfig(ctx, rest, node, id)
	if err != nil {
		return err
	}

	if cfg.str("digest") == "" || cfg.int("template") != 0 || !sdnID.MatchString(change.Bridge) {
		return ErrUnsafeZone
	}

	form := url.Values{"digest": {cfg.str("digest")}}
	nics := parseNetworkInterfaces(cfg)

	slot := slices.IndexFunc(nics, func(n NetworkInterface) bool { return n.Bridge == change.Bridge })
	if change.Detach {
		if slot < 0 {
			return ErrUnsafeZone
		}

		n := nics[slot].Index
		keys := fmt.Sprintf("net%d", n)

		ipKey := fmt.Sprintf("ipconfig%d", n)
		if cfg.str(ipKey) == "ip="+change.CIDR {
			keys += "," + ipKey
		}

		form.Set(actionDelete, keys)
	} else if err := change.addTo(cfg, nics, slot, form); err != nil {
		return err
	}

	if len(form) == 1 {
		return nil
	}

	_, err = rest.do(ctx, http.MethodPut, vmConfigPath(node, id), form)

	return err
}

func (c PrivateNICChange) addTo(cfg proxmoxVMConfig, nics []NetworkInterface, slot int, form url.Values) error {
	addr, err := netip.ParsePrefix(c.CIDR)
	if err != nil || !addr.Addr().Is4() || !addr.Addr().IsPrivate() {
		return ErrUnsafeZone
	}

	if !slices.ContainsFunc(nics, func(n NetworkInterface) bool { return slices.Contains(c.Approved, n.Bridge) }) {
		return ErrUnsafeZone
	}

	count := len(nics)
	if slot < 0 {
		count++
	}

	if c.Limit > 0 && count > c.Limit {
		return ErrUnsafeZone
	}

	index, err := c.privateSlot(cfg, nics, slot, addr)
	if err != nil {
		return err
	}

	if slot < 0 {
		form.Set(fmt.Sprintf("net%d", index), encodeNetValue(NetworkInterface{Bridge: c.Bridge, Firewall: true}))
	}

	if c.Provision && addressEditable(cfg) && !strings.HasPrefix(cfg.str("ostype"), "w") {
		form.Set(fmt.Sprintf("ipconfig%d", index), "ip="+c.CIDR)
	}

	return nil
}

func (c PrivateNICChange) privateSlot(cfg proxmoxVMConfig, nics []NetworkInterface, slot int, addr netip.Prefix) (int, error) {
	for i, nic := range nics {
		if i == slot {
			continue
		}

		if !slices.Contains(c.Approved, nic.Bridge) {
			return 0, ErrUnsafeZone
		}

		other, err := netip.ParsePrefix(staticIPv4(cfg.str(fmt.Sprintf("ipconfig%d", nic.Index))))
		if err == nil && addr.Overlaps(other) {
			return 0, ErrUnsafeZone
		}
	}

	if slot >= 0 {
		if nics[slot].VLAN != nil {
			return 0, ErrUnsafeZone
		}

		return nics[slot].Index, nil
	}

	for i := 1; i < NetworkSlots; i++ {
		if cfg.str(fmt.Sprintf("net%d", i)) == "" && cfg.str(fmt.Sprintf("ipconfig%d", i)) == "" {
			return i, nil
		}
	}

	return 0, ErrUnsafeZone
}

// PrivateNICReferenced includes pending, current and snapshot configurations.
func (p Proxmox) PrivateNICReferenced(ctx context.Context, node string, id int, bridge string) (bool, error) {
	used := map[string]bool{}
	err := scanGuestConfigs(ctx, p.rest(), fmt.Sprintf("/nodes/%s/qemu/%d", url.PathEscape(node), id), used)

	return used[bridge], err
}

// ConfigNetworks reads netN entries from a flattened VM or snapshot config.
func ConfigNetworks(raw map[string]string) []NetworkInterface {
	cfg := make(proxmoxVMConfig, len(raw))
	for k, v := range raw {
		cfg[k] = v
	}

	return parseNetworkInterfaces(cfg)
}
