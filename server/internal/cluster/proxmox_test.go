package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// newProxmoxTestServer builds an httptest.Server driven by a ServeMux (Go
// 1.22+ method+path patterns), the same shape a real Proxmox VE API exposes
// under /api2/json.
func newProxmoxTestServer(t *testing.T, routes func(mux *http.ServeMux)) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func writeJSONFixture(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")

	var escaped bytes.Buffer
	json.HTMLEscape(&escaped, []byte(body))

	if _, err := w.Write(escaped.Bytes()); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
}

//nolint:wsl_v5 // one fake server covers the live node API response shapes
func TestProxmox_NodeDetailReads(t *testing.T) {
	t.Parallel()
	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes/pve1/status", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":{"cpu":0.18,"cpuinfo":{"cores":8,"cpus":16,"model":"Xeon Gold","sockets":2},"loadavg":["1.00","0.50","0.25"],"memory":{"total":8589934592,"used":4294967296,"free":4294967296},"swap":{"total":1073741824,"used":268435456,"free":805306368},"rootfs":{"total":20000000000,"used":10000000000,"free":10000000000,"avail":9000000000},"uptime":86400,"pveversion":"8.4.0","kversion":"Linux 6.8.12"}}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/network", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"iface":"vmbr0","type":"bridge","active":1,"address":"10.1.0.2","cidr":"10.1.0.2/24","gateway":"10.1.0.1","bridge_ports":"eno1","bridge_vlan_aware":true,"mtu":1500}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/hardware/pci", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"id":"0000:03:00.0","class":"0x020000","vendor":"0x8086","vendor_name":"Intel Corporation","device":"0x1572","device_name":"X550","iommugroup":14,"mdev":false}]}`)
		})
	})
	client := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	health, err := client.ReadNodeHealth(context.Background(), "pve1")
	if err != nil || health.CPUModel != "Xeon Gold" || health.UptimeSeconds != 86400 || health.ProxmoxVersion != "8.4.0" {
		t.Fatalf("ReadNodeHealth = %+v, %v", health, err)
	}
	network, err := client.ReadNodeNetwork(context.Background(), "pve1")
	if err != nil || len(network) != 1 || network[0].BridgePorts != "eno1" || network[0].CIDR != "10.1.0.2/24" {
		t.Fatalf("ReadNodeNetwork = %+v, %v", network, err)
	}
	devices, err := client.ReadNodePCI(context.Background(), "pve1")
	if err != nil || len(devices) != 1 || devices[0].DeviceName != "X550" || devices[0].IOMMUGroup != 14 {
		t.Fatalf("ReadNodePCI = %+v, %v", devices, err)
	}
}

func TestProxmox_Snapshot(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[
				{"type":"node","node":"pve1","status":"online","maxcpu":32,"cpu":0.1,"maxmem":1000,"mem":500,"maxdisk":2000,"disk":1000},
				{"type":"qemu","node":"pve1","vmid":101,"name":"web-1","status":"running","uptime":3600,"pool":"alice","tags":"pvmss;prod","maxcpu":2,"maxmem":2147483648},
				{"type":"storage","node":"pve1","storage":"local-lvm","plugintype":"lvmthin","content":"images,rootdir","maxdisk":500,"disk":100}
			]}`)
		})
		mux.HandleFunc("GET /api2/json/version", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":{"version":"8.2.4"}}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/qemu/101/config", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":{
				"sockets":1,"cores":2,"scsi0":"local-lvm:vm-101-disk-0,size=32G",
				"net0":"virtio=AA:BB:CC:DD:EE:01,bridge=vmbr0","description":"demo box","tags":"pvmss;prod"
			}}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	assertProxmoxSnapshot(t, snap)
}

// proxmoxManyVMsServer serves vmCount running VMs (VMIDs 100..). Each config
// read sleeps delay. The VM whose VMID equals gone answers 404 on
// its config read, as a VM deleted mid-refresh does (0 means none).
func proxmoxManyVMsServer(t *testing.T, vmCount int, delay time.Duration, gone int) *httptest.Server {
	t.Helper()

	rows := make([]string, 0, vmCount)
	for id := 100; id < 100+vmCount; id++ {
		rows = append(rows, fmt.Sprintf(`{"type":"qemu","node":"pve1","vmid":%d,"name":"vm-%d","status":"running","uptime":60,"maxcpu":1,"maxmem":1073741824}`, id, id))
	}

	resources := `{"data":[` + strings.Join(rows, ",") + `]}`

	return newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, resources)
		})
		mux.HandleFunc("GET /api2/json/version", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":{"version":"8.2.4"}}`)
		})

		for id := 100; id < 100+vmCount; id++ {
			mux.HandleFunc(fmt.Sprintf("GET /api2/json/nodes/pve1/qemu/%d/config", id), func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(delay)

				if id == gone {
					http.NotFound(w, r)

					return
				}

				writeJSONFixture(t, w, `{"data":{"sockets":1,"cores":1}}`)
			})
		}
	})
}

// Sequential hydration of 50 VMs at 20 ms per config read takes about 1 s;
// bounded concurrency (8 in flight) takes about 130 ms.
func TestProxmox_Snapshot_HydratesVMsConcurrently(t *testing.T) {
	t.Parallel()

	const vmCount = 50

	srv := proxmoxManyVMsServer(t, vmCount, 20*time.Millisecond, 0)
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	start := time.Now()

	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Snapshot took %v for %d VMs; hydration looks sequential", elapsed, vmCount)
	}

	if len(snap.VMs) != vmCount {
		t.Fatalf("len(VMs) = %d, want %d", len(snap.VMs), vmCount)
	}

	for _, vm := range snap.VMs {
		if vm.Cores != 1 || vm.Uptime == 0 {
			t.Fatalf("VM %d not hydrated: cores=%d uptime=%v", vm.VMID, vm.Cores, vm.Uptime)
		}
	}
}

// A VM deleted between the cluster listing and its config read is dropped
// from the snapshot instead of failing the whole refresh; order is kept.
func TestProxmox_Snapshot_SkipsVMDeletedMidRefresh(t *testing.T) {
	t.Parallel()

	srv := proxmoxManyVMsServer(t, 5, 0, 102)
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	ids := make([]int, 0, len(snap.VMs))
	for _, vm := range snap.VMs {
		ids = append(ids, vm.VMID)
	}

	if want := []int{100, 101, 103, 104}; !slices.Equal(ids, want) {
		t.Fatalf("VMIDs = %v, want %v", ids, want)
	}
}

func assertProxmoxSnapshot(t *testing.T, snap Snapshot) {
	t.Helper()

	if snap.ProxmoxVersion != "8.2.4" {
		t.Errorf("version = %q, want 8.2.4", snap.ProxmoxVersion)
	}

	if len(snap.VMs) != 1 {
		t.Fatalf("vms = %+v", snap.VMs)
	}

	assertSnapshotNodesStorages(t, snap)
	assertSnapshotVM(t, snap.VMs[0])
}

func assertSnapshotNodesStorages(t *testing.T, snap Snapshot) {
	t.Helper()

	if len(snap.Nodes) != 1 || snap.Nodes[0].Name != "pve1" || snap.Nodes[0].Status != NodeOnline {
		t.Fatalf("nodes = %+v", snap.Nodes)
	}

	if len(snap.Storages) != 1 || snap.Storages[0].PluginType != storagePluginLVMThin {
		t.Fatalf("storages = %+v, want one lvmthin storage", snap.Storages)
	}

	storage := snap.Storages[0]
	if storage.PluginType != storagePluginLVMThin || storage.Content != "images,rootdir" {
		t.Errorf("storage capabilities = %+v, want lvmthin with images,rootdir", storage)
	}
}

func assertSnapshotVM(t *testing.T, vm VM) {
	t.Helper()

	assertSnapshotVMIdentity(t, vm)
	assertSnapshotVMHardware(t, vm)
}

func assertSnapshotVMIdentity(t *testing.T, vm VM) {
	t.Helper()

	if vm.VMID != 101 || vm.Status != VMRunning || vm.Pool != fixturePoolAliceShort {
		t.Fatalf("vm = %+v", vm)
	}

	if len(vm.Tags) != 2 || vm.Tags[0] != fixtureTagPvmss {
		t.Fatalf("vm.Tags = %v", vm.Tags)
	}

	if vm.Sockets != 1 || vm.Cores != 2 {
		t.Fatalf("vm sockets/cores = %d/%d", vm.Sockets, vm.Cores)
	}
}

func assertSnapshotVMHardware(t *testing.T, vm VM) {
	t.Helper()

	if len(vm.Disks) != 1 || vm.Disks[0].Storage != fixtureStorageLocalLVM || vm.Disks[0].SizeGB != 32 {
		t.Fatalf("vm.Disks = %+v", vm.Disks)
	}

	if len(vm.NetworkInterfaces) != 1 || vm.NetworkInterfaces[0].Bridge != fixtureBridgeVMbr0 {
		t.Fatalf("vm.NetworkInterfaces = %+v", vm.NetworkInterfaces)
	}

	if vm.Description != "demo box" {
		t.Errorf("vm.Description = %q", vm.Description)
	}

	if vm.Uptime.Seconds() != 3600 {
		t.Errorf("vm.Uptime = %v, want 1h", vm.Uptime)
	}
}

//nolint:paralleltest // serial: httptest server fixture
func TestProxmox_DisplayName_Cluster(t *testing.T) {
	runDisplayNameCase(t, displayNameCase{
		fixture: `{"data":[
			{"type":"cluster","name":"prod-pve"},
			{"type":"node","name":"pve1"}
		]}`,
		want: "prod-pve",
	})
}

//nolint:paralleltest // serial: httptest server fixture
func TestProxmox_DisplayName_StandaloneNode(t *testing.T) {
	runDisplayNameCase(t, displayNameCase{
		fixture: `{"data":[
			{"type":"node","name":"standalone-pve"}
		]}`,
		want: "standalone-pve",
	})
}

type displayNameCase struct {
	fixture string
	want    string
}

// runDisplayNameCase exercises Proxmox.DisplayName against a single-shot
// cluster/status fixture. Extracted from the two DisplayName tests to satisfy dupl.
//
//nolint:dupl // structural similarity to TestProxmox_NextVMID is incidental (shared test-server pattern)
func runDisplayNameCase(t *testing.T, tc displayNameCase) {
	t.Helper()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/cluster/status", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, tc.fixture)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	name, err := p.DisplayName(context.Background())
	if err != nil {
		t.Fatalf("DisplayName: %v", err)
	}

	if name != tc.want {
		t.Fatalf("DisplayName = %q, want %q", name, tc.want)
	}
}

// proxmoxAuthFixture wires the three calls a login exercises: the ticket
// exchange, the caller's own permission check at "/", and (for non-admins)
// the pool listing used to derive their personal pool.
func proxmoxAuthFixture(t *testing.T, isAdmin bool, username, password string) *httptest.Server {
	t.Helper()

	return newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}

			if r.FormValue("username") != username || r.FormValue("password") != password {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			writeJSONFixture(t, w, `{"data":{"ticket":"tix-123","CSRFPreventionToken":"csrf-123"}}`)
		})
		mux.HandleFunc("GET /api2/json/access/permissions", func(w http.ResponseWriter, r *http.Request) {
			if cookie, err := r.Cookie("PVEAuthCookie"); err != nil || cookie.Value != "tix-123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			if isAdmin {
				writeJSONFixture(t, w, `{"data":{"/":{"Permissions.Modify":1,"Sys.Audit":1}}}`)
			} else {
				writeJSONFixture(t, w, `{"data":{"/":{"Sys.Audit":1}}}`)
			}
		})
		mux.HandleFunc("GET /api2/json/access/acl", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"path":"/pool/pvmss-alice","ugid":"`+username+`","type":"user","roleid":"PVMSSUser"}]}`)
		})
		mux.HandleFunc("GET /api2/json/pools", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"poolid":"alice","comment":"Alice's pool"}]}`)
		})
	})
}

func TestProxmox_Authenticate_Admin(t *testing.T) {
	t.Parallel()

	srv := proxmoxAuthFixture(t, true, "admin1@pve", "s3cret")
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	identity, err := p.Authenticate(context.Background(), "admin1@pve", "s3cret")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}

	if !identity.IsAdmin || identity.Pool != "" {
		t.Fatalf("identity = %+v, want admin with no pool", identity)
	}
}

func TestProxmox_Authenticate_NonAdminOwnsPool(t *testing.T) {
	t.Parallel()

	srv := proxmoxAuthFixture(t, false, fixtureUserAlice, "pvmss-alice")
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	identity, err := p.Authenticate(context.Background(), fixtureUserAlice, "pvmss-alice")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}

	if identity.IsAdmin || identity.Pool != "pvmss-alice" {
		t.Fatalf("identity = %+v, want non-admin pool=pvmss-alice", identity)
	}
}

func TestProxmox_Authenticate_WrongPassword(t *testing.T) {
	t.Parallel()

	srv := proxmoxAuthFixture(t, false, fixtureUserAlice, "pvmss-alice")
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	_, err := p.Authenticate(context.Background(), fixtureUserAlice, "wrong-password")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestProxmox_ChangePassword(t *testing.T) {
	t.Parallel()

	var gotNewPassword string

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}

			if r.FormValue("username") != fixtureUserAlice || r.FormValue("password") != "old-pass" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			writeJSONFixture(t, w, `{"data":{"ticket":"tix-123","CSRFPreventionToken":"csrf-123"}}`)
		})
		mux.HandleFunc("PUT /api2/json/access/password", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("CSRFPreventionToken") != "csrf-123" {
				w.WriteHeader(http.StatusForbidden)
				return
			}

			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}

			gotNewPassword = r.FormValue("password")

			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	if err := p.ChangePassword(context.Background(), fixtureUserAlice, "old-pass", "new-pass"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}

	if gotNewPassword != "new-pass" {
		t.Errorf("new password sent = %q, want %q", gotNewPassword, "new-pass")
	}
}

func TestProxmox_ChangePassword_WrongOldPassword(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	err := p.ChangePassword(context.Background(), fixtureUserAlice, "wrong-old", "new-pass")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestProxmox_ListBridges(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"node":"pve1"}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/network", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("type") != "any_bridge" {
				t.Error("missing any_bridge filter")
			}

			writeJSONFixture(t, w, `{"data":[
				{"iface":"vmbr0","type":"bridge","active":1,"comments":""},
				{"iface":"eth0","type":"eth","active":1},
				{"iface":"vmbr1","type":"bridge","active":0,"comments":"guest VLAN"},
				{"iface":"sdnlab","type":"vnet","alias":" Lab ","vlanaware":1,"active":"1"},
				{"iface":"ovs0","type":"OVSBridge"}
			]}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	bridges, err := p.ListBridges(context.Background())
	if err != nil {
		t.Fatalf("ListBridges: %v", err)
	}

	if len(bridges) != 4 {
		t.Fatalf("bridges = %+v, want 4 (eth0 excluded)", bridges)
	}

	if bridges[2] != (Bridge{Name: "sdnlab", Node: testProxmoxNodeName, Active: true, VLANAware: true, Type: "vnet", Comment: "Lab"}) || bridges[3].Type != "OVSBridge" {
		t.Errorf("unexpected network metadata: %+v", bridges)
	}

	if bridges[0].Name != fixtureBridgeVMbr0 || !bridges[0].Active {
		t.Errorf("bridges[0] = %+v", bridges[0])
	}

	if bridges[1].Name != fixtureBridgeVMbr1 || bridges[1].Active || bridges[1].Comment != "guest VLAN" {
		t.Errorf("bridges[1] = %+v", bridges[1])
	}
}

func TestProxmox_ListISOs(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"type":"storage","node":"pve1","storage":"local"}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/storage/local/content", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("content") != "iso" {
				t.Errorf("content query = %q, want iso", r.URL.Query().Get("content"))
			}

			writeJSONFixture(t, w, `{"data":[{"volid":"local:iso/debian-12.iso","size":691945472}]}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	isos, err := p.ListISOs(context.Background())
	if err != nil {
		t.Fatalf("ListISOs: %v", err)
	}

	if len(isos) != 1 || isos[0].File != "debian-12.iso" || isos[0].Storage != fixtureStorageLocal || isos[0].SizeBytes != 691945472 {
		t.Fatalf("isos = %+v", isos)
	}
}

// Proxmox answers HTTP 595 when the API node cannot reach a target node's
// pveproxy - in practice, the node is offline. One offline node must not
// poison the whole listing: resources on the healthy nodes are still
// returned (regression: admin ISO/bridge pages 500'd when any node was down).
const (
	testProxmoxNodeName = "pve1"
	testISOFile         = "debian-12.iso"
)

//nolint:dupl // intentionally parallel to TestProxmox_ListISOs_OfflineNodeSkipped (same 595 fixture shape, different resource)
func TestProxmox_ListBridges_OfflineNodeSkipped(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"node":"pve1"},{"node":"pve2"}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/network", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"iface":"vmbr0","type":"bridge","active":1,"comments":""}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve2/network", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(595) // pveproxy: cannot connect to the remote node
			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	bridges, err := p.ListBridges(context.Background())
	if err != nil {
		t.Fatalf("ListBridges: %v", err)
	}

	if len(bridges) != 1 || bridges[0].Name != fixtureBridgeVMbr0 || bridges[0].Node != testProxmoxNodeName {
		t.Fatalf("bridges = %+v, want vmbr0 on pve1 only", bridges)
	}
}

//nolint:dupl // intentionally parallel to TestProxmox_ListBridges_OfflineNodeSkipped (same 595 fixture shape, different resource)
func TestProxmox_ListISOs_OfflineNodeSkipped(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[
				{"type":"storage","node":"pve1","storage":"local"},
				{"type":"storage","node":"pve2","storage":"durango_temp"}
			]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/storage/local/content", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"volid":"local:iso/debian-12.iso","size":691945472}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve2/storage/durango_temp/content", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(595) // pveproxy: cannot connect to the remote node
			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	isos, err := p.ListISOs(context.Background())
	if err != nil {
		t.Fatalf("ListISOs: %v", err)
	}

	if len(isos) != 1 || isos[0].File != testISOFile || isos[0].Node != testProxmoxNodeName {
		t.Fatalf("isos = %+v, want debian-12.iso on pve1 only", isos)
	}
}

// A storage whose /cluster/resources status is not "available" ("unknown" =
// node offline, "inactive" = Proxmox cannot read it) must not be asked for
// content at all: each wasted call costs seconds against a dead node and was
// timing the admin ISO page out (regression: 4 unavailable storages × 3
// retries × ~4s per attempt).
func TestProxmox_ListISOs_SkipsUnavailableStorages(t *testing.T) {
	t.Parallel()

	var unavailableCalls int

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[
				{"type":"storage","node":"pve1","storage":"local","status":"available"},
				{"type":"storage","node":"pve2","storage":"durango_temp","status":"unknown"},
				{"type":"storage","node":"pve3","storage":"dead_nfs","status":"inactive"}
			]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/storage/local/content", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"volid":"local:iso/debian-12.iso","size":691945472}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve2/storage/durango_temp/content", func(w http.ResponseWriter, _ *http.Request) {
			unavailableCalls++

			w.WriteHeader(595)
			writeJSONFixture(t, w, `{"data":null}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve3/storage/dead_nfs/content", func(w http.ResponseWriter, _ *http.Request) {
			unavailableCalls++

			w.WriteHeader(http.StatusInternalServerError)
			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	isos, err := p.ListISOs(context.Background())
	if err != nil {
		t.Fatalf("ListISOs: %v", err)
	}

	if unavailableCalls != 0 {
		t.Errorf("unavailable storages were asked for content %d times, want 0", unavailableCalls)
	}

	if len(isos) != 1 || isos[0].File != testISOFile || isos[0].Node != testProxmoxNodeName {
		t.Fatalf("isos = %+v, want debian-12.iso on pve1 only", isos)
	}
}

// A node whose /nodes status is not "online" must not be asked for its
// network interfaces at all - same wasted-call regression as the ISO listing.
func TestProxmox_ListBridges_SkipsOfflineNodes(t *testing.T) {
	t.Parallel()

	var offlineCalls int

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[
				{"node":"pve1","status":"online"},
				{"node":"pve2","status":"offline"}
			]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/network", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"iface":"vmbr0","type":"bridge","active":1,"comments":""}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve2/network", func(w http.ResponseWriter, _ *http.Request) {
			offlineCalls++

			w.WriteHeader(595)
			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	bridges, err := p.ListBridges(context.Background())
	if err != nil {
		t.Fatalf("ListBridges: %v", err)
	}

	if offlineCalls != 0 {
		t.Errorf("offline node was asked for network interfaces %d times, want 0", offlineCalls)
	}

	if len(bridges) != 1 || bridges[0].Name != fixtureBridgeVMbr0 || bridges[0].Node != testProxmoxNodeName {
		t.Fatalf("bridges = %+v, want vmbr0 on pve1 only", bridges)
	}
}

func TestProxmoxTOTP(t *testing.T) {
	t.Parallel()

	const ticket = "PVE:!tfa!%7B%22totp%22%3Atrue%7D:12345678::signature"

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, r *http.Request) {
			if r.FormValue("username") != "admin@pve" || r.FormValue("new-format") != "1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			if r.FormValue("password") == "first" {
				writeJSONFixture(t, w, `{"data":{"NeedTFA":1,"ticket":"`+ticket+`"}}`)
				return
			}

			if r.FormValue("tfa-challenge") != ticket || r.FormValue("password") != "totp:012345" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			writeJSONFixture(t, w, `{"data":{"ticket":"PVE:admin@pve:12345678::final","CSRFPreventionToken":"csrf"}}`)
		})
		mux.HandleFunc("GET /api2/json/access/permissions", func(w http.ResponseWriter, r *http.Request) {
			if c, err := r.Cookie("PVEAuthCookie"); err != nil || c.Value != "PVE:admin@pve:12345678::final" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			writeJSONFixture(t, w, `{"data":{"/":{"Permissions.Modify":1}}}`)
		})
	})
	p := Proxmox{BaseURL: srv.URL, httpClient: srv.Client()}
	_, err := p.Authenticate(t.Context(), "admin@pve", "first")

	challenge, ok := errors.AsType[*TOTPChallengeError](err)
	if !ok || strings.Contains(err.Error(), ticket) {
		t.Fatal("expected redacted TOTP challenge")
	}

	changed := Proxmox{BaseURL: srv.URL, httpClient: &http.Client{}}
	if _, err := changed.VerifyTOTP(t.Context(), challenge, "012345"); !errors.Is(err, ErrUnsupportedTFA) {
		t.Fatal("accepted changed issuer")
	}

	result, err := p.VerifyTOTP(t.Context(), challenge, "012345")
	if err != nil || !result.IsAdmin {
		t.Fatalf("verification: %v, %v", result, err)
	}
}

func TestUnsupportedTOTP(t *testing.T) {
	t.Parallel()

	for _, ticket := range []string{"", "PVE:!tfa!%zz:bad", "PVE:!tfa!%7B%22yubico%22%3Atrue%7D:stamp::signature"} {
		data := ticketResponse{Ticket: ticket, NeedTFA: []byte("1")}
		if _, _, err := data.validate("alice@pve", ""); !errors.Is(err, ErrUnsupportedTFA) {
			t.Fatal("accepted unsupported challenge")
		}
	}
}

func TestListBridgesWithoutSDNAccess(t *testing.T) {
	t.Parallel()
	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"node":"pve1"}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve1/network", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("type") == "any_bridge" {
				w.WriteHeader(http.StatusForbidden)
				return
			}

			writeJSONFixture(t, w, `{"data":[{"iface":"vmbr0","type":"bridge"},{"iface":"ovs0","type":"OVSBridge"},{"iface":"eth0","type":"eth"}]}`)
		})
	})
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	bridges, err := p.ListBridges(t.Context())
	if err != nil || len(bridges) != 2 || bridges[0].Type != "bridge" || bridges[1].Type != "OVSBridge" {
		t.Fatalf("ListBridges = %+v, %v", bridges, err)
	}
}
