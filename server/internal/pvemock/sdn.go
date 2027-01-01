package pvemock

import (
	"maps"
	"slices"
)

// sdnRoutes serves what PVMSS reads before it gives a pool a private network:
// one Simple zone with prepared VNets, and an enabled firewall.
func (s *Server) sdnRoutes() {
	s.handle("GET /cluster/firewall/options", func(call) (any, error) {
		return map[string]any{"enable": 1, "policy_in": "DROP"}, nil
	})
	s.handle("GET /nodes/{node}/firewall/options", func(call) (any, error) {
		return map[string]any{}, nil
	})
	s.handle("GET /cluster/sdn/zones", func(call) (any, error) {
		rows := []map[string]any{}
		if s.data.Zone != "" {
			rows = append(rows, map[string]any{"zone": s.data.Zone, "type": "simple"})
		}

		return rows, nil
	}, "running")
	s.handle("GET /cluster/sdn/vnets", func(call) (any, error) {
		rows := []map[string]any{}

		for _, node := range s.data.Nodes {
			for _, bridge := range node.Bridges {
				if bridge.Type == "vnet" && s.data.Zone != "" {
					rows = append(rows, map[string]any{"zone": s.data.Zone, "vnet": bridge.Name})
				}
			}
		}

		return rows, nil
	}, "running")
	s.handle("GET /cluster/sdn/vnets/{vnet}/subnets", func(call) (any, error) {
		return []any{}, nil
	}, "running")
	s.handle("GET /nodes/{node}/qemu", func(c call) (any, error) {
		node, err := s.onlineNode(c)
		if err != nil {
			return nil, err
		}

		rows := []map[string]any{}

		for _, vmid := range slices.Sorted(maps.Keys(s.data.Guests)) {
			if s.data.Guests[vmid].Node == node.Name {
				rows = append(rows, map[string]any{"vmid": vmid})
			}
		}

		return rows, nil
	})
	s.handle("GET /nodes/{node}/lxc", func(call) (any, error) {
		return []any{}, nil
	})
}
