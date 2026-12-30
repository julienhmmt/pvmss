package cluster

import (
	"net/http"
	"testing"
)

func TestCheckPrivateNetworkFirewall(t *testing.T) {
	t.Parallel()

	const (
		drop    = `{"enable":1,"policy_in":"DROP"}`
		enabled = `{"enable":1}`
	)

	for _, tc := range []struct {
		name, dc, host string
		allowed        bool
	}{
		{"drop", drop, enabled, true},
		{"reject", `{"enable":1,"policy_in":"REJECT"}`, enabled, true},
		{"accept", `{"enable":1,"policy_in":"ACCEPT"}`, enabled, false},
		{"disabled", `{"enable":0,"policy_in":"DROP"}`, enabled, false},
		{"unknown policy", enabled, enabled, false},
		{"host disabled", drop, `{"enable":0}`, false},
		{"host default", drop, `{}`, true},
		{"missing response", drop, `null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
				mux.HandleFunc("GET /api2/json/cluster/firewall/options", func(w http.ResponseWriter, _ *http.Request) {
					writeJSONFixture(t, w, `{"data":`+tc.dc+`}`)
				})
				mux.HandleFunc("GET /api2/json/nodes/pve1/firewall/options", func(w http.ResponseWriter, _ *http.Request) {
					writeJSONFixture(t, w, `{"data":`+tc.host+`}`)
				})
			})

			p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}
			if err := p.CheckPrivateNetworkFirewall(t.Context(), testProxmoxNodeName); (err == nil) != tc.allowed {
				t.Fatalf("allowed = %v, want %v (err %v)", err == nil, tc.allowed, err)
			}
		})
	}
}

func TestPreparedZone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, nodes, subnets string
		allowed              bool
	}{
		{"single", testProxmoxNodeName, "[]", true},
		{"multiple", "pve1,pve2", "[]", false},
		{"routed", testProxmoxNodeName, "[{}]", false},
		{"unknown", testProxmoxNodeName, "null", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
				mux.HandleFunc("GET /api2/json/cluster/sdn/zones", func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Query().Get("running") != "1" {
						t.Error("expected running SDN configuration")
					}

					writeJSONFixture(t, w, `{"data":[{"zone":"other","type":"simple"},{"zone":"private","type":"simple","nodes":"`+tc.nodes+`"}]}`)
				})

				for path, data := range map[string]string{
					"/nodes":                                   `[{"node":"pve1","status":"online"}]`,
					"/cluster/firewall/options":                `{"enable":1,"policy_in":"REJECT"}`,
					"/nodes/pve1/firewall/options":             "{}",
					"/cluster/sdn/vnets":                       `[{"zone":"private","vnet":"pv0001"},{"zone":"other","vnet":"public"}]`,
					"/nodes/pve1/network":                      `[{"iface":"pv0001","type":"vnet","active":"1"}]`,
					"/cluster/sdn/vnets/pv0001/subnets":        tc.subnets,
					"/nodes/pve1/qemu":                         `[{"vmid":100}]`,
					"/nodes/pve1/lxc":                          "[]",
					"/nodes/pve1/qemu/100/config":              `{"net0":"virtio,bridge=vmbr0"}`,
					"/nodes/pve1/qemu/100/snapshot":            `[{"name":"current"},{"name":"old"}]`,
					"/nodes/pve1/qemu/100/snapshot/old/config": `{"net1":"virtio,bridge=pv0001"}`,
				} {
					mux.HandleFunc("GET /api2/json"+path, func(w http.ResponseWriter, _ *http.Request) { writeJSONFixture(t, w, `{"data":`+data+`}`) })
				}
			})
			p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

			zone, err := p.PreparedZone(t.Context(), "private")
			if (err == nil) != tc.allowed {
				t.Fatalf("zone = %+v, error %v", zone, err)
			}

			if tc.allowed && (len(zone.VNets) != 1 || !zone.Used["pv0001"]) {
				t.Fatalf("snapshot reference lost: %+v", zone)
			}
		})
	}
}
