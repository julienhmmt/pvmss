package cluster

import (
	"context"
	"net/http"
	"pvmss/server/internal/store"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOnDemandProxmox(t *testing.T) {
	t.Parallel()

	const resumeCheck = "resume interrupted apply"

	for _, tc := range []struct {
		name string
		want string
	}{
		{"pending host", ""}, {"pending SDN", "L"}, {"changed during staging", "LCRU"}, {"apply rejected", "LCARU"}, {"node failed", "LCAU"}, {"success", "LCAU"}, {resumeCheck, "ULU"}, {"foreign", "LU"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			events := make(chan string, 16)
			fixture := demandFixture{t: t, name: tc.name, events: events}
			srv := newProxmoxTestServer(t, func(mux *http.ServeMux) { mux.HandleFunc("/", fixture.serve) })
			p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}
			op := store.SDNOperation{Node: "pve1", Zone: "private", Marker: "owned", VNet: "lab123"}

			switch tc.name {
			case resumeCheck:
				fixture.applied.Store(true)

				op.Phase, op.Lock, op.Task = checkpointVerify, "testlock", demandTask
			case "foreign":
				fixture.applied.Store(true)

				op.Removing, op.Marker = true, "other"
			}

			err := p.ChangeSDN(t.Context(), &op, func(context.Context, store.SDNOperation) error { return nil })

			close(events)

			var trace strings.Builder
			for event := range events {
				trace.WriteString(event)
			}

			got := trace.String()

			if (err == nil) != (tc.name == "success" || tc.name == resumeCheck) || got != tc.want {
				t.Fatalf("events %s want %s, error %v", got, tc.want, err)
			}
		})
	}
}

const demandTask = "UPID:pve1:00000001:00000000:65700000:reloadnetworkall::root@pam:"

type demandFixture struct {
	t               *testing.T
	name            string
	events          chan string
	applied, staged atomic.Bool
}

func (f *demandFixture) serve(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path[len("/api2/json"):]
	reply := func(v string) { writeJSONFixture(f.t, w, `{"data":`+v+`}`) }

	if r.Method != http.MethodGet && path != "/cluster/sdn/lock" && r.FormValue("lock-token") != "testlock" {
		f.t.Error("missing lock token")
	}

	f.route(w, r, path, reply)
}

func (f *demandFixture) route(w http.ResponseWriter, r *http.Request, path string, reply func(string)) {
	switch path {
	case "/cluster/sdn/lock":
		f.lock(w, r, reply)
	case "/nodes/pve1/network":
		if f.name == "pending host" || f.name == "changed during staging" && f.staged.Load() {
			writeJSONFixture(f.t, w, `{"data":[{"iface":"vmbr0"}],"changes":"pending"}`)
			return
		}

		if f.applied.Load() {
			reply(`[{"iface":"lab123","type":"vnet","active":"1"}]`)
		} else {
			reply(`[{"iface":"vmbr0","type":"bridge","active":1}]`)
		}
	case "/cluster/sdn/vnets":
		if r.Method == http.MethodPost {
			f.events <- "C"

			f.staged.Store(true)
			reply("null")

			return
		}

		if f.applied.Load() {
			reply(`[{"vnet":"lab123","zone":"private","alias":"owned"}]`)
		} else {
			reply("[]")
		}
	default:
		f.handleTask(w, path, reply)
	}
}

func (f *demandFixture) handleTask(w http.ResponseWriter, path string, reply func(string)) {
	switch path {
	case "/cluster/sdn":
		f.events <- "A"

		if f.name == "apply rejected" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		f.applied.Store(true)
		reply(`"` + demandTask + `"`)
	case "/cluster/sdn/rollback":
		f.events <- "R"

		reply("null")
	case "/nodes/pve1/tasks/" + demandTask + "/status":
		reply(`{"status":"stopped","exitstatus":"OK"}`)
	case "/nodes/pve1/tasks":
		if f.name == "node failed" {
			reply(`[{"id":"networking","type":"srvreload","status":"OK","starttime":1701838848},{"id":"networking","type":"srvreload","status":"ERROR","starttime":1701838849}]`)
		} else {
			reply(`[{"id":"networking","type":"srvreload","status":"OK","starttime":1701838849}]`)
		}
	default:
		f.readZone(w, path, reply)
	}
}

func (f *demandFixture) readZone(w http.ResponseWriter, path string, reply func(string)) {
	const nodes = "/nodes"
	switch path {
	case nodes:
		reply(`[{"node":"pve1","status":"online"}]`)
	case "/cluster/firewall/options":
		reply(`{"enable":1,"policy_in":"DROP"}`)
	case "/nodes/pve1/firewall/options":
		reply("{}")
	case "/cluster/sdn/zones":
		reply(`[{"zone":"private","type":"simple"}]`)
	case "/cluster/sdn/vnets/lab123/subnets", "/nodes/pve1/lxc", "/nodes/pve1/qemu":
		reply("[]")
	default:
		f.t.Errorf("unexpected path %s", path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *demandFixture) lock(w http.ResponseWriter, r *http.Request, reply func(string)) {
	if r.Method == http.MethodDelete {
		if r.FormValue("lock-token") != "testlock" || r.FormValue("force") != "" {
			f.t.Error("unsafe unlock")
		}

		f.events <- "U"

		reply("null")

		return
	}

	f.events <- "L"

	if r.FormValue("allow-pending") != "0" || f.name == "pending SDN" {
		w.WriteHeader(http.StatusConflict)
		return
	}

	reply(`"testlock"`)
}
