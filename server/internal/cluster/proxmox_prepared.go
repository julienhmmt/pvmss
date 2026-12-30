package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// PreparedZone is a live view. A reference in a snapshot also pins the VNet.
type PreparedZone struct {
	Markers    map[string]string
	Node       string
	VNets      []string
	Used       map[string]bool
	References map[string][]int
}

var sdnID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,7}$`)

// ErrUnsafeZone marks missing or unsafe network settings.
var ErrUnsafeZone = errors.New("private zone is unavailable or unsafe")

// PreparedZone deliberately bypasses discovery caches for ownership changes.
func (p Proxmox) PreparedZone(ctx context.Context, name string) (PreparedZone, error) {
	result, err := p.privateZone(ctx, name)
	if err == nil && len(result.VNets) == 0 {
		return result, ErrUnsafeZone
	}

	return result, err
}

func (p Proxmox) privateZone(ctx context.Context, name string) (PreparedZone, error) {
	var result PreparedZone

	result.Markers = make(map[string]string)

	rest := p.rest()

	nodes, err := proxmoxNodes(ctx, rest)
	if err != nil {
		return result, err
	}

	if !sdnID.MatchString(name) || len(nodes) != 1 || nodes[0].Status != "online" || nodes[0].Name == "" {
		return result, ErrUnsafeZone
	}

	result.Node = nodes[0].Name
	if err := p.CheckPrivateNetworkFirewall(ctx, result.Node); err != nil {
		return result, err
	}

	result.VNets, err = preparedVNets(ctx, rest, name, result.Node, result.Markers)
	if err != nil {
		return result, err
	}

	result.Used = make(map[string]bool)

	result.References = make(map[string][]int)
	for _, kind := range []string{"qemu", "lxc"} {
		base := "/nodes/" + url.PathEscape(result.Node) + "/" + kind
		if err := scanGuestNetworks(ctx, rest, base, &result); err != nil {
			return result, err
		}
	}

	return result, nil
}

func checkSimpleZone(ctx context.Context, rest proxmoxRESTClient, name, node string, running url.Values) error {
	// Reading an individual zone requires SDN.Allocate even for GET on PVE 9.
	var zones []struct{ Zone, Type, Nodes string }
	if err := rest.read(ctx, http.MethodGet, "/cluster/sdn/zones", running, "SDN zones", &zones); err != nil {
		return err
	}

	for _, zone := range zones {
		if zone.Zone == name && zone.Type == "simple" && (zone.Nodes == "" || zone.Nodes == node) {
			return nil
		}
	}

	return ErrUnsafeZone
}

func preparedVNets(ctx context.Context, rest proxmoxRESTClient, name, node string, markers map[string]string) ([]string, error) {
	running := url.Values{"running": {"1"}}

	if err := checkSimpleZone(ctx, rest, name, node, running); err != nil {
		return nil, err
	}

	var rows []struct {
		Zone, VNet, Alias string
		VLANAware         proxmoxBool
	}
	if err := rest.read(ctx, http.MethodGet, "/cluster/sdn/vnets", running, "SDN VNets", &rows); err != nil {
		return nil, err
	}

	bridges, err := proxmoxListNodeBridges(ctx, rest, node)
	if err != nil {
		return nil, err
	}

	var names []string

	for _, row := range rows {
		if row.Zone != name {
			continue
		}

		local := activeVNet(bridges, row.VNet)
		if !local || bool(row.VLANAware) || !sdnID.MatchString(row.VNet) {
			return nil, ErrUnsafeZone
		}

		var subnets []any
		if err := rest.read(ctx, http.MethodGet, "/cluster/sdn/vnets/"+row.VNet+"/subnets", running, "SDN subnets", &subnets); err != nil {
			return nil, err
		}

		if subnets == nil || len(subnets) > 0 {
			return nil, ErrUnsafeZone
		}

		markers[row.VNet] = row.Alias
		names = append(names, row.VNet)
	}

	if rows == nil {
		return nil, ErrUnsafeZone
	}

	slices.Sort(names)

	return names, nil
}

func scanGuestNetworks(ctx context.Context, rest proxmoxRESTClient, base string, zone *PreparedZone) error {
	var guests []struct{ VMID int }
	if err := rest.read(ctx, http.MethodGet, base, nil, "guest list", &guests); err != nil {
		return err
	}

	if guests == nil {
		return ErrUnsafeZone
	}

	for _, guest := range guests {
		if guest.VMID <= 0 {
			return ErrUnsafeZone
		}

		used := make(map[string]bool)

		path := fmt.Sprintf("%s/%d", base, guest.VMID)
		if err := scanGuestConfigs(ctx, rest, path, used); err != nil {
			return err
		}

		for vnet := range used {
			zone.Used[vnet] = true
			zone.References[vnet] = append(zone.References[vnet], guest.VMID)
		}
	}

	return nil
}

func scanGuestConfigs(ctx context.Context, rest proxmoxRESTClient, path string, used map[string]bool) error {
	var snapshots []struct{ Name string }
	if err := rest.read(ctx, http.MethodGet, path+"/snapshot", nil, "guest snapshots", &snapshots); err != nil {
		return err
	}

	if snapshots == nil {
		return ErrUnsafeZone
	}
	// The ordinary config includes pending edits. Also inspect the running NICs.
	const current = "current"
	for _, params := range []url.Values{nil, {current: {"1"}}} {
		if err := scanNetworkConfig(ctx, rest, path+"/config", params, used); err != nil {
			return err
		}
	}

	for _, snap := range snapshots {
		if snap.Name == current {
			continue
		}

		if snap.Name == "" {
			return ErrUnsafeZone
		}

		if err := scanNetworkConfig(ctx, rest, path+"/snapshot/"+url.PathEscape(snap.Name)+"/config", nil, used); err != nil {
			return err
		}
	}

	return nil
}

func scanNetworkConfig(ctx context.Context, rest proxmoxRESTClient, path string, params url.Values, used map[string]bool) error {
	var cfg proxmoxVMConfig
	if err := rest.read(ctx, http.MethodGet, path, params, "guest network config", &cfg); err != nil {
		return err
	}

	if len(cfg) == 0 {
		return ErrUnsafeZone
	}

	for key, value := range cfg {
		if !strings.HasPrefix(key, "net") {
			continue
		}

		text, ok := value.(string)
		if !ok {
			return ErrUnsafeZone
		}

		if bridge := parseNetValue(0, text).Bridge; bridge != "" {
			used[bridge] = true
		}
	}

	return nil
}

func activeVNet(bridges []Bridge, name string) bool {
	return slices.ContainsFunc(bridges, func(b Bridge) bool { return b.Name == name && b.Type == "vnet" && b.Active && !b.VLANAware })
}
