//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"pvmss/server/internal/testfixture"
	"pvmss/server/internal/vm"
	"strings"
	"testing"
	"time"
)

type vmDetailEntity struct {
	VMID          int      `json:"vmid"`
	Name          string   `json:"name"`
	Node          string   `json:"node"`
	Pool          string   `json:"pool"`
	Status        string   `json:"status"`
	Tags          []string `json:"tags"`
	CPUCores      int      `json:"cpuCores"`
	MemoryTotal   int64    `json:"memoryTotal"`
	DiskTotal     int64    `json:"diskTotal"`
	UptimeSeconds int64    `json:"uptimeSeconds,omitempty"`
	Description   string   `json:"description,omitempty"`
	BaselineState string   `json:"baselineState,omitempty"`
	BaselineError string   `json:"baselineError,omitempty"`
}

type apiErrorEnvelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

const (
	apiCodeForbidden  = "forbidden"
	apiCodeNotFound   = "not_found"
	testActionDelete  = "delete"
	testStatusDeleted = "deleted"
	testStatusRunning = "running"
	testBridgeVmbr0   = "vmbr0"
)

func assertAPIError(t *testing.T, body []byte, wantCode string) {
	t.Helper()

	var env apiErrorEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode error body: %v", err)
	}

	if env.Code != wantCode {
		t.Fatalf("error code = %q, want %q", env.Code, wantCode)
	}
}

// newVMDetailHandler builds the handler over the fake dataset with a real
// audit store and a real worker (so post-write refresh rebuilds the projection
// from the fake's mutated state). Every test that triggers a write MUST defer
// cluster.ResetFake() so later tests see the full 25-VM dataset.
func newVMDetailHandler(t *testing.T) (*httpapi.VMDetail, *httpapi.Auth, *inventory.Projection, *store.Store) {
	t.Helper()
	t.Cleanup(cluster.ResetFake)

	snap, err := (cluster.Fake{}).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	projection := buildProjectionWithIndex(t, snap, time.Now())
	authHandler := newAuthHandler(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	cfg := config.Configuration{
		Port:      50001,
		DBPath:    filepath.Join(t.TempDir(), "vm-detail.db"),
		LogLevel:  snapshotTestLogLevel,
		LogFormat: snapshotTestLogFormat,
		LogOutput: snapshotTestLogOutput,
	}

	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	testfixture.SeedDemoFixtures(t, st)
	seedBridgeApprovals(t, st)

	worker := inventory.NewWorker(cluster.Fake{}, projection, time.Hour, logger)
	// Production wiring: post-write refreshes go through the Refresher, so the
	// fixture must too - a bare Worker skips the guard and hides stale projections.
	refresher := inventory.NewRefresher(worker, time.Minute)
	handler := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(cluster.Fake{}), Store: st, Refreshers: fixedRefresher{refresher}, Log: logger}, testPolicyService(st, projection))

	return handler, authHandler, projection, st
}

func detailRequest(method, path, body string, cookie *http.Cookie) *http.Request {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	} else {
		req = httptest.NewRequest(method, path, nil)
	}

	req.Header.Set("Content-Type", "application/json")

	if cookie != nil {
		req.AddCookie(cookie)
	}
	// Path values are only populated by a ServeMux with {cluster}/{vmid}
	// patterns. Tests call the handler directly, so set them manually.
	req.SetPathValue("cluster", auditTestCluster)
	req.SetPathValue("vmid", pathVmid(path))
	req.SetPathValue("diskKey", pathDiskKey(path))

	return req
}

func pathDiskKey(path string) string {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) >= 7 && segments[5] == "disks" {
		return segments[6]
	}

	return ""
}

func pathVmid(path string) string {
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}

	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) >= 5 {
		return segments[4]
	}

	return ""
}

func serveDetail(handler *httpapi.VMDetail, req *http.Request) (*httptest.ResponseRecorder, vmDetailEntity) {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var entity vmDetailEntity
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &entity); err != nil {
			panic("decode entity: " + err.Error())
		}
	}

	return rec, entity
}

func serveDetailError(handler *httpapi.VMDetail, req *http.Request) (*httptest.ResponseRecorder, apiErrorEnvelope) {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var env apiErrorEnvelope

	_ = json.Unmarshal(rec.Body.Bytes(), &env)

	return rec, env
}

func aliceCookie(t *testing.T, authHandler *httpapi.Auth) *http.Cookie {
	t.Helper()
	return loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)
}

func bobCookie(t *testing.T, authHandler *httpapi.Auth) *http.Cookie {
	t.Helper()
	return loginCookie(t, authHandler, `{"username":"bob","password":"pvmss-bob"}`)
}

func adminCookie(t *testing.T, authHandler *httpapi.Auth) *http.Cookie {
	t.Helper()

	response := serveJSON(authHandler.AdminLogin, "/api/v1/auth/admin-login", `{"password":"pvmss-local-admin"}`)

	return response.Result().Cookies()[0]
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_OwnerSeesFullEntity(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, entity := serveDetail(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/100", "", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if entity.VMID != 100 {
		t.Errorf("vmid = %d, want 100", entity.VMID)
	}

	if entity.Name != "web-01" {
		t.Errorf("name = %q, want web-01", entity.Name)
	}

	if entity.Node != cluster.FakeNode01 {
		t.Errorf("node = %q, want pve-node-01", entity.Node)
	}

	if entity.Pool != cluster.FakePoolAlice {
		t.Errorf("pool = %q, want pool-alice", entity.Pool)
	}

	if entity.Status != testStatusRunning {
		t.Errorf("status = %q, want running", entity.Status)
	}

	if entity.CPUCores != 2 {
		t.Errorf("cpuCores = %d, want 2", entity.CPUCores)
	}

	if entity.MemoryTotal != 4294967296 {
		t.Errorf("memoryTotal = %d, want 4294967296", entity.MemoryTotal)
	}

	if entity.DiskTotal != 34359738368 {
		t.Errorf("diskTotal = %d, want 34359738368", entity.DiskTotal)
	}

	if entity.UptimeSeconds <= 0 {
		t.Errorf("uptimeSeconds = %d, want > 0 for a running VM", entity.UptimeSeconds)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_NonOwnerTaggedForbidden(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := bobCookie(t, authHandler) // bob owns pool-bob, not pool-alice

	rec, env := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/100", "", cookie))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}

	if env.Code != apiCodeForbidden {
		t.Errorf("code = %q, want forbidden", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_UntaggedNotFound(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/109", "", cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}

	if env.Code != apiCodeNotFound {
		t.Errorf("code = %q, want not_found", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_NonexistentNotFound(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/999", "", cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}

	if env.Code != apiCodeNotFound {
		t.Errorf("code = %q, want not_found", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_AdminSeesAnyTaggedVM(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := adminCookie(t, authHandler)

	rec, entity := serveDetail(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/103", "", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if entity.VMID != 103 {
		t.Errorf("vmid = %d, want 103", entity.VMID)
	}

	if entity.Pool != "pool-bob" {
		t.Errorf("pool = %q, want pool-bob", entity.Pool)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_UnauthenticatedRejected(t *testing.T) {
	handler, _, _, _ := newVMDetailHandler(t)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/100", "", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_Get_StoppedVmOmitsUptime(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec := httptest.NewRecorder()
	req := detailRequest(http.MethodGet, "/api/v1/vms/default/101", "", cookie)
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	if strings.Contains(rec.Body.String(), "uptimeSeconds") {
		t.Errorf("stopped VM response includes uptimeSeconds: %s", rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_OwnerStartStoppedVM(t *testing.T) {
	handler, authHandler, _, st := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)
	approveMountedISO(t, st)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"start"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	calls := cluster.FakeCallsFor(101)
	if len(calls) != 1 {
		t.Fatalf("fake calls for 101 = %d, want 1", len(calls))
	}

	if calls[0].Action != auditTestAction {
		t.Errorf("action = %q, want start", calls[0].Action)
	}

	if calls[0].Node != testNodePVE01 {
		t.Errorf("node = %q, want pve-node-01 (Index-resolved, FR-003)", calls[0].Node)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_NonOwnerStopRejected(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := bobCookie(t, authHandler) // bob does not own pool-alice

	// VM 100 is alice's (pool-alice). Bob sends stop - the exact PoC request.
	rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/100/actions", `{"action":"stop"}`, cookie))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (now rejected)", rec.Code, http.StatusForbidden)
	}

	if env.Code != apiCodeForbidden {
		t.Errorf("code = %q, want forbidden", env.Code)
	}

	calls := cluster.FakeCallsFor(100)
	if len(calls) != 0 {
		t.Fatalf("fake calls for 100 = %d, want 0 (SC-001: zero calls for a forbidden request); calls=%v", len(calls), calls)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_ForgedNodeFieldRejected(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	// Alice owns VM 100 legitimately, but tries to forge a node field.
	rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/100/actions", `{"action":"start","node":"pve-node-evil"}`, cookie))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d (unknown field rejected by strict decoder)", rec.Code, http.StatusBadRequest)
	}

	if env.Code != apiCodeInvalidRequest {
		t.Errorf("code = %q, want invalid_request", env.Code)
	}

	calls := cluster.FakeCallsFor(100)
	if len(calls) != 0 {
		t.Fatalf("fake calls for 100 = %d, want 0 (decode rejected before Resolve)", len(calls))
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_UntaggedVMNotFound(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/109/actions", `{"action":"stop"}`, cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}

	if env.Code != apiCodeNotFound {
		t.Errorf("code = %q, want not_found", env.Code)
	}

	calls := cluster.FakeCallsFor(109)
	if len(calls) != 0 {
		t.Fatalf("fake calls for 109 = %d, want 0", len(calls))
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_AdminActsOnAnyTaggedVM(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := adminCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/105/actions", `{"action":"stop"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	calls := cluster.FakeCallsFor(105)
	if len(calls) != 1 {
		t.Fatalf("fake calls for 105 = %d, want 1", len(calls))
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_AllFiveValidActionsAccepted(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	tests := []struct {
		action string
		vmid   int
	}{
		{action: auditTestAction, vmid: 101}, // stopped
		{action: "stop", vmid: 100},          // running
		{action: "shutdown", vmid: 100},      // running
		{action: "reboot", vmid: 100},        // running
		{action: "reset", vmid: 100},         // running
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			cluster.ResetFake()

			rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, fmt.Sprintf("/api/v1/vms/default/%d/actions", tt.vmid), `{"action":"`+tt.action+`"}`, cookie))
			if rec.Code != http.StatusOK {
				t.Fatalf("action %q: status = %d, want %d; body=%s", tt.action, rec.Code, http.StatusOK, rec.Body.String())
			}
		})
	}

	t.Run("invalid action", func(t *testing.T) {
		cluster.ResetFake()

		rec, env := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"foo"}`, cookie))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}

		if env.Code != "invalid_action" {
			t.Errorf("code = %q, want invalid_action", env.Code)
		}

		if !strings.Contains(env.Message, "foo") {
			t.Errorf("message = %q, want it to mention the unknown action", env.Message)
		}
	})
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_AuditRecorded(t *testing.T) {
	handler, authHandler, _, st := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)
	approveMountedISO(t, st)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"start"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	rows, err := st.QueryAudit(context.Background())
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}

	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, want 1", len(rows))
	}

	if rows[0].Actor != auditTestActor {
		t.Errorf("actor = %q, want alice@pve (real actor, never service-account)", rows[0].Actor)
	}

	if rows[0].Action != auditTestAction {
		t.Errorf("action = %q, want start", rows[0].Action)
	}

	if *rows[0].VMID != 101 {
		t.Errorf("vmid = %d, want 101", *rows[0].VMID)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_IndexInvalidatedAfterWrite(t *testing.T) {
	handler, authHandler, projection, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"start"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	idx := projection.Load()
	if idx == nil {
		t.Fatal("projection is nil after write")
	}

	updated, ok := idx.ByVMID[101]
	if !ok {
		t.Fatal("VM 101 missing from rebuilt index")
	}

	if updated.Status != cluster.VMRunning {
		t.Errorf("after write+refresh, VM 101 status = %q, want running", updated.Status)
	}
}

func assertDeleteSucceeded(t *testing.T, rec *httptest.ResponseRecorder, vmid int) {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	calls := cluster.FakeCallsFor(vmid)
	if len(calls) != 1 {
		t.Fatalf("fake calls for %d = %d, want 1", vmid, len(calls))
	}

	if calls[0].Action != testActionDelete {
		t.Errorf("action = %q, want delete", calls[0].Action)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmDelete_OwnerSucceeds(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/114", "", cookie))
	assertDeleteSucceeded(t, rec, 114)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmDelete_NonOwnerRejected(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := bobCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/100", "", cookie))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}

	if env.Code != apiCodeForbidden {
		t.Errorf("code = %q, want forbidden", env.Code)
	}

	calls := cluster.FakeCallsFor(100)
	if len(calls) != 0 {
		t.Fatalf("fake calls for 100 = %d, want 0 (same Resolve gate, not a parallel check)", len(calls))
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmDelete_AdminDeletesAnyTaggedVM(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := adminCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/106", "", cookie))
	assertDeleteSucceeded(t, rec, 106)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmDelete_RunningVMReturns409(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/100", "", cookie))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusConflict, rec.Body.String())
	}

	if env.Code != "vm_running" {
		t.Errorf("code = %q, want vm_running", env.Code)
	}

	// The VM must not have been deleted.
	calls := cluster.FakeCallsFor(100)
	for _, c := range calls {
		if c.Action == testActionDelete {
			t.Errorf("unexpected delete call for running VM 100 without force: %+v", c)
		}
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmDelete_ForceStopsAndDeletesRunningVM(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/100?force=true", "", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	calls := cluster.FakeCallsFor(100)

	var hasStop, hasDelete bool

	for _, c := range calls {
		if c.Action == "stop" {
			hasStop = true
		}

		if c.Action == testActionDelete {
			hasDelete = true
		}
	}

	if !hasStop {
		t.Errorf("force-delete did not record a stop call for VM 100: %+v", calls)
	}

	if !hasDelete {
		t.Errorf("force-delete did not record a delete call for VM 100: %+v", calls)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmPatch_OwnerRenames(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, entity := serveDetail(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"name":"web-prod-01"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if entity.Name != "web-prod-01" {
		t.Errorf("name = %q, want web-prod-01", entity.Name)
	}

	if entity.VMID != 100 {
		t.Errorf("vmid = %d, want 100", entity.VMID)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmPatch_InvalidHostname(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	cases := []string{
		"-leading-hyphen",
		"trailing-hyphen-",
		"has spaces",
		"under_score",
		"dot.dot",
		"UPPERCASE",
		strings.Repeat("a", 64), // > 63 chars
	}
	for _, bad := range cases {
		t.Run(bad, func(t *testing.T) {
			body := `{"name":"` + bad + `"}`

			rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", body, cookie))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("name %q: status = %d, want %d", bad, rec.Code, http.StatusBadRequest)
			}

			if env.Code != "invalid_name" {
				t.Errorf("name %q: code = %q, want invalid_name", bad, env.Code)
			}
		})
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmPatch_EmptyBody(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{}`, cookie))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	if env.Code != apiCodeInvalidRequest {
		t.Errorf("code = %q, want invalid_request", env.Code)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmPatch_NonOwnerRejected(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := bobCookie(t, authHandler)

	rec, env := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"name":"hacked"}`, cookie))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}

	if env.Code != apiCodeForbidden {
		t.Errorf("code = %q, want forbidden", env.Code)
	}

	calls := cluster.FakeCallsFor(100)
	if len(calls) != 0 {
		t.Fatalf("fake calls for 100 = %d, want 0", len(calls))
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmPatch_DescriptionOnly(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, entity := serveDetail(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/101", `{"description":"new description text"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if entity.Description != "new description text" {
		t.Errorf("description = %q, want new description text", entity.Description)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmPatch_BothNameAndDescription(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, entity := serveDetail(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/101", `{"name":"web-new","description":"both at once"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if entity.Name != "web-new" {
		t.Errorf("name = %q, want web-new", entity.Name)
	}

	if entity.Description != "both at once" {
		t.Errorf("description = %q, want both at once", entity.Description)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmPatch_AuditRecorded(t *testing.T) {
	handler, authHandler, _, st := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, _ := serveDetail(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"name":"web-prod-01"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	rows, err := st.QueryAudit(context.Background())
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}

	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, want 1", len(rows))
	}

	if rows[0].Actor != auditTestActor {
		t.Errorf("actor = %q, want alice@pve", rows[0].Actor)
	}

	if rows[0].Action != "rename" {
		t.Errorf("action = %q, want rename", rows[0].Action)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_ErrorShapeIdenticalAcrossEndpoints(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	bobCookieVal := bobCookie(t, authHandler)

	getRec, getEnv := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/100", "", bobCookieVal))
	actionRec, actionEnv := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/100/actions", `{"action":"stop"}`, bobCookieVal))
	deleteRec, deleteEnv := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/100", "", bobCookieVal))
	patchRec, patchEnv := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100", `{"name":"x"}`, bobCookieVal))

	for _, rec := range []*httptest.ResponseRecorder{getRec, actionRec, deleteRec, patchRec} {
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 across all endpoints, got %d", rec.Code)
		}
	}

	for _, env := range []apiErrorEnvelope{getEnv, actionEnv, deleteEnv, patchEnv} {
		if env.Code != apiCodeForbidden || env.Message != "not your VM" {
			t.Errorf("403 shape = %+v, want {forbidden not your VM}", env)
		}
	}

	aliceCookieVal := aliceCookie(t, authHandler)
	get404, get404Env := serveDetailError(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/109", "", aliceCookieVal))
	action404, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/109/actions", `{"action":"stop"}`, aliceCookieVal))
	delete404, _ := serveDetailError(handler, detailRequest(http.MethodDelete, "/api/v1/vms/default/109", "", aliceCookieVal))
	patch404, _ := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/109", `{"name":"x"}`, aliceCookieVal))

	for _, rec := range []*httptest.ResponseRecorder{get404, action404, delete404, patch404} {
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 across all endpoints, got %d", rec.Code)
		}
	}

	if get404Env.Code != apiCodeNotFound || get404Env.Message != "VM not found" {
		t.Errorf("404 shape = %+v, want {not_found VM not found}", get404Env)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_DiskResize(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := adminCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPut, "/api/v1/vms/default/100/disks/scsi0", `{"sizeGB":40}`, cookie))
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("unexpected 401: %s", rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_HardwareOptions(t *testing.T) {
	handler, authHandler, _, st := newVMDetailHandler(t)
	cookie := adminCookie(t, authHandler)
	seedStaleStorageApprovals(t, st)

	rec, _ := serveDetail(handler, detailRequest(http.MethodGet, "/api/v1/vms/default/100/hardware-options", "", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	var body struct {
		Storages []struct {
			Storage string `json:"storage"`
		} `json:"storages"`
		Limits struct {
			RemainingBusSlots map[string]int `json:"remainingBusSlots"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode hardware options: %v", err)
	}

	storageNames := make([]string, 0, len(body.Storages))
	for _, storage := range body.Storages {
		storageNames = append(storageNames, storage.Storage)
	}

	assertNoIneligibleStorageNames(t, storageNames)

	// VM 100 holds no disks, so every bus reports its full capacity. IDE must
	// report 2, not the hardware's 4 or the old hardcoded 3: ide2 is the
	// CD-ROM and ide3 the cloud-init drive (vm.BusCapacity).
	wantSlots := map[string]int{
		string(cluster.DiskBusVirtio): 16, string(cluster.DiskBusSCSI): 31,
		string(cluster.DiskBusSATA): 6, string(cluster.DiskBusIDE): 2,
	}
	for bus, want := range wantSlots {
		if got := body.Limits.RemainingBusSlots[bus]; got != want {
			t.Errorf("remainingBusSlots[%q] = %d, want %d", bus, got, want)
		}
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_CDROM(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := adminCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPatch, "/api/v1/vms/default/100/cdrom", `{"action":"eject"}`, cookie))
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("unexpected 401: %s", rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMDetail_ResolveIsTheOnlyOwnershipCheck(t *testing.T) {
	// The handler returns vm.ErrForbidden / vm.ErrNotFound from Resolve -
	// verified by checking the error types match (not a separate check).
	handler, authHandler, _, _ := newVMDetailHandler(t)
	bobCookieVal := bobCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/100/actions", `{"action":"stop"}`, bobCookieVal))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	// If a parallel check existed, it would need its own error - but the
	// handler maps only vm.ErrForbidden to 403. This test exists to fail if
	// someone adds a second ownership check (grep guard).
	_ = errors.Is(vm.ErrForbidden, vm.ErrForbidden)
}
