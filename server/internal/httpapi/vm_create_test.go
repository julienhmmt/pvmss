//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"pvmss/server/internal/testfixture"
	"strings"
	"sync"
	"testing"
	"time"
)

type vmCreateSnapshotClient struct {
	*clustertest.Cluster
	snapshot cluster.Snapshot
}

func (client vmCreateSnapshotClient) Snapshot(context.Context) (cluster.Snapshot, error) {
	return client.snapshot, nil
}

// Topology is what the handler reads when the client offers it.
func (client vmCreateSnapshotClient) Topology(context.Context) (cluster.Snapshot, error) {
	return client.snapshot, nil
}

type vmCreateClientProvider struct {
	clients map[string]cluster.Client
}

func (provider vmCreateClientProvider) Client(name string) (cluster.Client, error) {
	client, ok := provider.clients[name]
	if !ok {
		return nil, cluster.ErrClusterNotFound
	}

	return client, nil
}

func (provider vmCreateClientProvider) List() []string {
	names := make([]string, 0, len(provider.clients))
	for name := range provider.clients {
		names = append(names, name)
	}

	return names
}

// newVMCreateHandler builds the creation handler over the mock cluster with a
// real seeded store (the catalog fixture comes from migration version 7).
// Every test that creates a VM mutates the mock dataset, so cleanup resets it.
func newVMCreateHandler(t *testing.T) (*httpapi.VMCreate, *httpapi.Auth, *store.Store) {
	t.Helper()

	return newVMCreateHandlerWithClient(t, clustertest.For(t))
}

// newVMCreateHandlerWithClient is newVMCreateHandler with a caller-chosen
// cluster client - tests that need a client without the snippet write
// capability (or with a failing one) pass their own.
func newVMCreateHandlerWithClient(t *testing.T, client cluster.Client) (*httpapi.VMCreate, *httpapi.Auth, *store.Store) {
	t.Helper()
	authHandler := newAuthHandler(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	st, err := store.Open(config.Configuration{
		DBPath:    filepath.Join(t.TempDir(), "vm-create.db"),
		LogLevel:  snapshotTestLogLevel,
		LogFormat: snapshotTestLogFormat,
		LogOutput: snapshotTestLogOutput,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	testfixture.SeedDemoFixtures(t, st)
	seedBridgeApprovals(t, st)
	seedISOApprovals(t, st)
	seedTagApprovals(t, st)

	provider := vmCreateClientProvider{clients: map[string]cluster.Client{auditTestCluster: client}}

	handler := httpapi.NewVMCreateWithRegistry(
		authHandler,
		st,
		provider,
		logger,
		testPolicyService(st, nil),
	)
	joinBackgroundWork(t, handler)

	return handler, authHandler, st
}

// joinBackgroundWork ends the handler's background work with the test, before
// the store closes.
func joinBackgroundWork(t *testing.T, handler *httpapi.VMCreate) {
	t.Helper()

	var work sync.WaitGroup

	shutdown, stop := context.WithCancel(context.Background())

	handler.SetShutdownHold(func() (context.Context, func(), bool) {
		work.Add(1)

		return shutdown, work.Done, true
	})
	handler.SetPostCreateRunner(func(job func(context.Context)) { work.Go(func() { job(shutdown) }) })

	t.Cleanup(func() {
		stop()
		work.Wait()
	})
}

func seedBridgeApprovals(t *testing.T, st *store.Store) {
	t.Helper()

	for _, node := range []string{pvemock.Node01, pvemock.Node02} {
		for _, name := range []string{testBridgeVmbr0, "vmbr1"} {
			if err := st.SetBridgeEnabled(context.Background(), "default", node, name, true); err != nil {
				t.Fatalf("seed bridge approval: %v", err)
			}
		}
	}
}

func seedISOApprovals(t *testing.T, st *store.Store) {
	t.Helper()

	isos := []struct {
		node, storage, file string
	}{
		{pvemock.Node01, pvemock.StorageLocal, "debian-12-generic-amd64.iso"},
		{pvemock.Node01, pvemock.StorageLocal, "ubuntu-24.04-server-amd64.iso"},
		{pvemock.Node02, pvemock.StorageLocal, "rocky-9-generic-x86_64.iso"},
	}
	for _, iso := range isos {
		if err := st.SetISOEnabled(context.Background(), "default", iso.node, iso.storage, iso.file, true); err != nil {
			t.Fatalf("seed iso approval: %v", err)
		}
	}
}

func seedStaleStorageApprovals(t *testing.T, st *store.Store) {
	t.Helper()

	for _, name := range []string{"backup-nfs", "pbs-backup"} {
		if err := st.SetStorageEnabled(context.Background(), "default", name, pvemock.Node03, true); err != nil {
			t.Fatalf("seed stale storage approval %q: %v", name, err)
		}
	}
}

// seedTagApprovals seeds the admin-curated tags the create tests reference
// (tags outside the catalog are rejected).
func seedTagApprovals(t *testing.T, st *store.Store) {
	t.Helper()

	if err := st.InsertTag(context.Background(), "default", "team-web", "#3b82f6", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("seed tag approval: %v", err)
	}
}

func assertNoIneligibleStorageNames(t *testing.T, names []string) {
	t.Helper()

	for _, name := range names {
		if name == "backup-nfs" || name == "pbs-backup" {
			t.Errorf("ineligible storage %q returned in options", name)
		}
	}
}

func postVMCreate(t *testing.T, handler *httpapi.VMCreate, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/vms", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	if cookie != nil {
		req.AddCookie(cookie)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	return recorder
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_SimpleModeSuccess(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	response := postVMCreate(t, handler,
		`{"cluster":"default","name":"web-04","profileId":"medium","startAfterCreate":true}`, cookie)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusAccepted, response.Body.String())
	}

	var result struct {
		Cluster string `json:"cluster"`
		VMID    int    `json:"vmid"`
		Name    string `json:"name"`
		Node    string `json:"node"`
		UPID    string `json:"upid"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode 202 body: %v", err)
	}

	if result.VMID < 1 || result.UPID == "" || result.Name != "web-04" || result.Cluster != auditTestCluster {
		t.Fatalf("unexpected result: %+v", result)
	}

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, vm := range snap.VMs {
		if vm.VMID == result.VMID {
			if vm.Pool != pvemock.PoolAlice {
				t.Fatalf("created VM pool = %q, want pvmss-alice", vm.Pool)
			}

			return
		}
	}

	t.Fatalf("created VM %d not in snapshot", result.VMID)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_PoolFieldHasNoEffect(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	response := postVMCreate(t, handler,
		`{"cluster":"default","name":"web-05","profileId":"small","pool":"pvmss-bob"}`, cookie)
	if response.Code == http.StatusBadRequest {
		return // strict decoder rejected the unknown field - equally valid (quickstart)
	}

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 or 400: %s", response.Code, response.Body.String())
	}

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, vm := range snap.VMs {
		if vm.Name == "web-05" && vm.Pool != "pvmss-alice" {
			t.Fatalf("forged pool took effect: pool = %q", vm.Pool)
		}
	}
}

// TestVMCreate_AdminCannotCreate - an admin (local or cluster) cannot create
// VMs through the self-service portal; the response is 403 Forbidden with the
// admin_cannot_create error code.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_AdminCannotCreate(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)

	response := serveJSON(authHandler.AdminLogin, "/api/v1/auth/admin-login", `{"password":"pvmss-local-admin"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("admin login status = %d", response.Code)
	}

	cookie := response.Result().Cookies()[0]

	res := postVMCreate(t, handler,
		`{"cluster":"default","name":"web-06","profileId":"small"}`, cookie)
	if res.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d: %s", res.Code, http.StatusForbidden, res.Body.String())
	}

	if !strings.Contains(res.Body.String(), "admin_cannot_create") {
		t.Fatalf("response body = %s, want admin_cannot_create error code", res.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_CatalogViolation(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	response := postVMCreate(t, handler,
		`{"cluster":"default","name":"web-07","node":"pve-node-01","disk":{"storage":"not-a-real-storage","sizeGB":20},"network":[{"bridge":"vmbr0","model":"virtio"}],"cpuCores":1,"memoryMB":1024}`,
		cookie)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
	}

	var body apiErrorEnvelope
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}

	if body.Code != "not_approved" {
		t.Fatalf("error code = %q, want not_approved", body.Code)
	}

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Fatalf("rejected request reached the cluster: %+v", calls)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_SeededShape(t *testing.T) {
	handler, authHandler, st := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)
	seedStaleStorageApprovals(t, st)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	recorder := httptest.NewRecorder()
	handler.ServeCatalog(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	var body struct {
		Cluster  string   `json:"cluster"`
		Nodes    []string `json:"nodes"`
		Storages []struct {
			Name string `json:"name"`
			Node string `json:"node"`
		} `json:"storages"`
		Bridges []struct {
			Name string `json:"name"`
			Node string `json:"node"`
		} `json:"bridges"`
		ISOs []struct {
			Storage string `json:"storage"`
			File    string `json:"file"`
		} `json:"isos"`
		Profiles []struct {
			ID       string `json:"id"`
			Label    string `json:"label"`
			CPUCores int    `json:"cpuCores"`
			MemoryMB int    `json:"memoryMB"`
			DiskGB   int    `json:"diskGB"`
			Bus      string `json:"bus"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	if body.Cluster != auditTestCluster {
		t.Errorf("cluster = %q, want default", body.Cluster)
	}

	if len(body.Nodes) != 2 || len(body.Storages) != 3 || len(body.Bridges) != 3 || len(body.ISOs) != 3 || len(body.Profiles) != 3 {
		t.Errorf("catalog size mismatch: %+v", body)
	}

	storageNames := make([]string, 0, len(body.Storages))
	for _, storage := range body.Storages {
		storageNames = append(storageNames, storage.Name)
	}

	assertNoIneligibleStorageNames(t, storageNames)

	if body.Profiles[0].ID == "" || body.Profiles[0].CPUCores < 1 {
		t.Errorf("profile row malformed: %+v", body.Profiles[0])
	}
}

//nolint:paralleltest // serial: shared fake identity fixture
func TestVMCreateCatalog_ExposesProfileDescription(t *testing.T) {
	handler, authHandler, st := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)
	seedStaleStorageApprovals(t, st)

	values := store.ProfileValues{Label: "Small", Sockets: 1, CPUCores: 1, MemoryMB: 2048, DiskGB: 20, Bus: testBusSCSI, Description: "Light web workloads"}
	if err := st.UpdateProfile(context.Background(), auditTestCluster, "small", "small", values); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	recorder := httptest.NewRecorder()
	handler.ServeCatalog(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	var body struct {
		Profiles []struct {
			ID          string `json:"id"`
			Description string `json:"description"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	descriptions := make(map[string]string, len(body.Profiles))
	for _, profile := range body.Profiles {
		descriptions[profile.ID] = profile.Description
	}

	if descriptions["small"] != "Light web workloads" {
		t.Errorf("small description = %q, want %q", descriptions["small"], "Light web workloads")
	}

	if !strings.Contains(recorder.Body.String(), `"description":""`) {
		t.Errorf("profiles without a description must serialize an empty string: %s", recorder.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake identity fixture
func TestVMCreateCatalog_SelectsStorageClientByCluster(t *testing.T) {
	const secondaryStorage = "secondary-images"

	_, authHandler, st := newVMCreateHandler(t)

	cookie := adminCookie(t, authHandler)

	if err := st.SetStorageEnabled(
		context.Background(),
		crossSecondaryCluster,
		secondaryStorage,
		pvemock.Node02,
		true,
	); err != nil {
		t.Fatalf("approve secondary storage: %v", err)
	}

	provider := vmCreateClientProvider{clients: map[string]cluster.Client{
		auditTestCluster: vmCreateSnapshotClient{Cluster: clustertest.For(t), snapshot: cluster.Snapshot{Storages: []cluster.Storage{{
			Name: secondaryStorage, Node: pvemock.Node02, Type: "nfs", PluginType: "nfs", Content: "backup",
		}}}},
		crossSecondaryCluster: vmCreateSnapshotClient{Cluster: clustertest.For(t), snapshot: cluster.Snapshot{Storages: []cluster.Storage{{
			Name: secondaryStorage, Node: pvemock.Node02, Type: storageTypeDir, PluginType: storageTypeDir, Content: "images",
		}}}},
	}}

	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	handler := httpapi.NewVMCreateWithRegistry(
		authHandler,
		st,
		provider,
		logger,
		testPolicyService(st, nil),
	)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog?cluster="+crossSecondaryCluster, nil)
	req.AddCookie(cookie)

	recorder := httptest.NewRecorder()
	handler.ServeCatalog(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	var body struct {
		Cluster  string `json:"cluster"`
		Storages []struct {
			Name string `json:"name"`
		} `json:"storages"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	if body.Cluster != crossSecondaryCluster {
		t.Errorf("cluster = %q, want secondary", body.Cluster)
	}

	if len(body.Storages) != 1 || body.Storages[0].Name != secondaryStorage {
		t.Errorf("storages = %+v, want selected cluster storage", body.Storages)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_DetailedModeExactSpec(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	response := postVMCreate(t, handler, `{
		"cluster":"default","name":"web-03","node":"pve-node-02","tags":["team-web"],
		"cpuCores":3,"memoryMB":3072,
		"disk":{"storage":"ceph-data","sizeGB":64},
		"network":[{"bridge":"vmbr1","model":"e1000"}],
		"iso":{"storage":"local","file":"rocky-9-generic-x86_64.iso"},
		"startAfterCreate":true
	}`, cookie)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusAccepted, response.Body.String())
	}

	var result struct {
		VMID int `json:"vmid"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode 202 body: %v", err)
	}

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, created := range snap.VMs {
		if created.VMID != result.VMID {
			continue
		}

		if created.Node != "pve-node-02" || created.CPUCores != 3 ||
			created.MemoryTotal != 3072*1024*1024 || created.DiskTotal != 64*1024*1024*1024 {
			t.Fatalf("created spec mismatch: %+v", created)
		}

		return
	}

	t.Fatalf("created VM %d not in snapshot", result.VMID)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_DetailedCatalogViolations(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"node", `{"cluster":"default","name":"web-10","node":"pve-node-03","cpuCores":1,"memoryMB":1024,"disk":{"storage":"local-lvm","sizeGB":20},"network":[{"bridge":"vmbr0"}]}`},
		{"storage", `{"cluster":"default","name":"web-10","node":"pve-node-01","cpuCores":1,"memoryMB":1024,"disk":{"storage":"nas-scratch","sizeGB":20},"network":[{"bridge":"vmbr0"}]}`},
		{"bridge", `{"cluster":"default","name":"web-10","node":"pve-node-01","cpuCores":1,"memoryMB":1024,"disk":{"storage":"local-lvm","sizeGB":20},"network":[{"bridge":"vmbr9"}]}`},
		{"iso", `{"cluster":"default","name":"web-10","node":"pve-node-01","cpuCores":1,"memoryMB":1024,"disk":{"storage":"local-lvm","sizeGB":20},"network":[{"bridge":"vmbr0"}],"iso":{"storage":"local","file":"not-approved.iso"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, authHandler, _ := newVMCreateHandler(t)
			cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

			response := postVMCreate(t, handler, tc.body, cookie)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
			}

			var body apiErrorEnvelope
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode error body: %v", err)
			}

			if body.Code != "not_approved" {
				t.Fatalf("error code = %q, want not_approved", body.Code)
			}

			if calls := clustertest.For(t).Writes(); len(calls) != 0 {
				t.Fatalf("rejected request reached the cluster: %+v", calls)
			}
		})
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_DetailedInvalidHostname(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	response := postVMCreate(t, handler,
		`{"cluster":"default","name":"-bad-","node":"pve-node-01","cpuCores":1,"memoryMB":1024,"disk":{"storage":"local-lvm","sizeGB":20},"network":[{"bridge":"vmbr0"}]}`,
		cookie)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
	}

	assertAPIError(t, response.Body.Bytes(), "invalid_name")
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_DetailedOutOfRange(t *testing.T) {
	cases := []struct {
		name   string
		cpu    int
		memory int
		diskGB int
	}{
		{"cpu over ceiling", 33, 4096, 40},
		{"memory over ceiling", 2, 65537, 40},
		{"disk over ceiling", 2, 4096, 2049},
		{"cpu zero", 0, 4096, 40},
		{"memory zero", 2, 0, 40},
		{"disk zero", 2, 4096, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, authHandler, _ := newVMCreateHandler(t)
			cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

			body := fmt.Sprintf(
				`{"cluster":"default","name":"web-11","node":"pve-node-01","cpuCores":%d,"memoryMB":%d,"disk":{"storage":"local-lvm","sizeGB":%d},"network":[{"bridge":"vmbr0"}]}`,
				tc.cpu, tc.memory, tc.diskGB,
			)

			response := postVMCreate(t, handler, body, cookie)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
			}

			var envelope apiErrorEnvelope
			if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode error body: %v", err)
			}

			if envelope.Code != "out_of_range" {
				t.Fatalf("error code = %q, want out_of_range", envelope.Code)
			}

			if calls := clustertest.For(t).Writes(); len(calls) != 0 {
				t.Fatalf("rejected request reached the cluster: %+v", calls)
			}
		})
	}
}

// newTasksHandler builds the task-status handler with a real worker so the
// ok-transition genuinely rebuilds the projection.
func newTasksHandler(t *testing.T) (*httpapi.Tasks, *httpapi.Auth, *inventory.Projection) {
	t.Helper()
	authHandler := newAuthHandler(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	projection := buildProjectionWithIndex(t, snap, time.Now())
	worker := inventory.NewWorker(clustertest.For(t), projection, time.Hour, logger)

	provider := vmCreateClientProvider{clients: map[string]cluster.Client{auditTestCluster: clustertest.For(t)}}

	return httpapi.NewTasksWithRegistry(authHandler, provider, fixedRefresher{worker}, logger), authHandler, projection
}

// TestVMCreateCatalog_ProfileDescriptionHTML - the catalog renders the admin's
// Markdown description server-side and never passes raw HTML or script through.
//
//nolint:paralleltest // serial: shared fake identity fixture
func TestVMCreateCatalog_ProfileDescriptionHTML(t *testing.T) {
	handler, authHandler, st := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)
	seedStaleStorageApprovals(t, st)

	hostile := "**bold** <script>alert(1)</script> [x](javascript:alert(1))"
	values := store.ProfileValues{Label: "Small", Sockets: 1, CPUCores: 1, MemoryMB: 2048, DiskGB: 20, Bus: testBusSCSI, Description: hostile}

	if err := st.UpdateProfile(context.Background(), auditTestCluster, "small", "small", values); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	recorder := httptest.NewRecorder()
	handler.ServeCatalog(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	var body struct {
		Profiles []struct {
			ID              string `json:"id"`
			Description     string `json:"description"`
			DescriptionHTML string `json:"descriptionHtml"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	var html string

	for _, profile := range body.Profiles {
		if profile.ID == "small" {
			html = profile.DescriptionHTML
		}
	}

	if !strings.Contains(html, "<strong>bold</strong>") {
		t.Errorf("descriptionHtml = %q, want Markdown bold rendered", html)
	}

	if !strings.Contains(html, "&lt;script&gt;") {
		t.Errorf("descriptionHtml = %q, want raw script escaped", html)
	}

	lower := strings.ToLower(html)
	if strings.Contains(lower, "<script") || strings.Contains(lower, "javascript:") {
		t.Errorf("descriptionHtml = %q, must not contain executable markup", html)
	}
}

// seedApprovedTemplate approves template 9000 (the mock's debian-12 cloud
// image) so a clone request can name it.
func seedApprovedTemplate(t *testing.T, st *store.Store) {
	t.Helper()

	values := store.TemplateValues{
		Node: pvemock.Node02, Name: "debian-12-cloud",
		DiskStorage: pvemock.StorageLocalLVM, DiskSizeGB: 8, DiskBus: string(cluster.DiskBusSCSI),
	}
	if err := st.InsertTemplate(context.Background(), auditTestCluster, 9000, values, true); err != nil {
		t.Fatalf("seed template approval: %v", err)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_TemplateCloneIsolationVLAN(t *testing.T) {
	const body = `{"cluster":"default","name":"clone-01","templateId":9000,"network":[{"bridge":"vmbr0","model":"virtio"}]}`

	tests := []struct {
		name       string
		isolation  int
		wantStatus int
	}{
		{name: "isolation tag differs from template NIC", isolation: 100, wantStatus: http.StatusBadRequest},
		{name: "isolation tag unset", isolation: 0, wantStatus: http.StatusAccepted},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, authHandler, st := newVMCreateHandler(t)
			seedApprovedTemplate(t, st)

			gabarit := policy.DefaultGabarit()
			gabarit.IsolationVLANTag = tt.isolation

			if err := testPolicyService(st, nil).SetPolicy(context.Background(), auditTestCluster, gabarit, -1); err != nil {
				t.Fatalf("SetPolicy: %v", err)
			}

			cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

			response := postVMCreate(t, handler, body, cookie)
			if response.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", response.Code, tt.wantStatus, response.Body.String())
			}
		})
	}
}
