package cluster

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
)

// One node down must not fail the refresh: its VMs keep their last known
// config, and are read again when the node answers.
func TestProxmox_SnapshotFrom_OfflineNode(t *testing.T) {
	t.Parallel()

	for name, seenAs := range map[string]string{"cluster reports it offline": "offline", "cluster has not noticed yet": "online"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var (
				down  atomic.Bool
				reads atomic.Int32
			)

			srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
				mux.HandleFunc("GET /api2/json/version", func(w http.ResponseWriter, _ *http.Request) {
					writeJSONFixture(t, w, `{"data":{"version":"9.1.4"}}`)
				})
				mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
					status := "online"
					if down.Load() {
						status = seenAs
					}

					writeJSONFixture(t, w, fmt.Sprintf(`{"data":[
						{"type":"node","node":"pve1","status":"online"},
						{"type":"node","node":"pve2","status":%q},
						{"type":"qemu","node":"pve1","vmid":100,"name":"here","status":"running"},
						{"type":"qemu","node":"pve2","vmid":200,"name":"there","status":"running"}
					]}`, status))
				})
				mux.HandleFunc("GET /api2/json/nodes/pve1/qemu/100/config", func(w http.ResponseWriter, _ *http.Request) {
					writeJSONFixture(t, w, `{"data":{"cores":1}}`)
				})
				mux.HandleFunc("GET /api2/json/nodes/pve2/qemu/200/config", func(w http.ResponseWriter, _ *http.Request) {
					if down.Load() {
						w.WriteHeader(595)
						writeJSONFixture(t, w, `{"data":null}`)

						return
					}

					reads.Add(1)
					writeJSONFixture(t, w, `{"data":{"cores":4}}`)
				})
			})

			p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

			first, err := p.Snapshot(t.Context())
			if err != nil {
				t.Fatalf("Snapshot: %v", err)
			}

			down.Store(true)

			// Without a previous snapshot, only the resources row is known.
			cold, err := p.Snapshot(t.Context())
			if err != nil || len(cold.VMs) != 2 || cold.VMs[1].Name != "there" {
				t.Fatalf("cold snapshot = %+v, %v, want both VMs", cold.VMs, err)
			}

			// Drop the digest so the refresh cannot simply reuse the unchanged VM.
			first.VMs[1].ResourceDigest = "changed"

			second, err := p.SnapshotFrom(t.Context(), first)
			if err != nil || len(second.VMs) != 2 || second.VMs[1].Cores != 4 {
				t.Fatalf("snapshot with a node down = %+v, %v, want the last known config", second.VMs, err)
			}

			down.Store(false)

			before := reads.Load()

			if _, err := p.SnapshotFrom(t.Context(), second); err != nil || reads.Load() != before+1 {
				t.Errorf("config reads after recovery = %d, %v, want 1", reads.Load()-before, err)
			}
		})
	}
}
