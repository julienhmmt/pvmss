//nolint:noctx,paralleltest,goconst // HTTP coverage tests use shared fake and session fixtures; pool body literal reused across coverage rows
package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestAdminOpsCoverage_Audit_Unauthenticated_Returns401(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)

	rec := opsGet(t, ops, auth, nil, "/api/v1/admin/audit")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestAdminOpsCoverage_Audit_InvalidVMID_Returns400(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/audit?vmid=abc")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

func TestAdminOpsCoverage_Audit_InvalidFrom_Returns400(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/audit?from=not-a-timestamp")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestAdminOpsCoverage_Audit_InvalidTo_Returns400(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/audit?to=not-a-timestamp")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestAdminOpsCoverage_Audit_ValidTimeFilters_ReturnsEntries(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie,
		"/api/v1/admin/audit?vmid=101&from=2000-01-01T00:00:00Z&to=2100-01-01T00:00:00Z&cluster=default&actor=alice@pve&page=1&pageSize=10")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var page auditPageDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if page.PageSize != 10 || page.Page != 1 {
		t.Errorf("pagination = page=%d pageSize=%d, want 1/10", page.Page, page.PageSize)
	}
}

func TestAdminOpsCoverage_Dashboard_Unauthenticated_Returns401(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)

	rec := opsGet(t, ops, auth, nil, "/api/v1/admin/dashboard")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestAdminOpsCoverage_Dashboard_InventoryNotReady_Returns503(t *testing.T) {
	authHandler := newAuthHandler(t)
	st := auditAdminStore(t)
	emptyProjection := inventory.NewProjection()
	logger := slog.New(slog.DiscardHandler)
	ops := httpapi.NewAdminOps(authHandler, st, emptyProjection, "0.4.0-test", logger)

	cookie := adminCookie(t, authHandler)

	rec := opsGet(t, ops, authHandler, cookie, "/api/v1/admin/dashboard")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInventoryNotReady)
}

func TestAdminOpsCoverage_DBExport_Unauthenticated_Returns401(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)

	rec := opsGet(t, ops, auth, nil, "/api/v1/admin/db/export")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestAdminOpsCoverage_DBImport_Unauthenticated_Returns401(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)

	rec := opsPost(t, ops, auth, nil, "/api/v1/admin/db/import", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestAdminOpsCoverage_DBImport_NonMultipartBody_Returns400(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/db/import", strings.NewReader("not multipart"))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	opsMux(ops, auth).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidUpload)
}

func TestAdminOpsCoverage_DBImport_MissingFileField_Returns400(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("notfile", "value")
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/db/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	opsMux(ops, auth).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidUpload)
}

func TestAdminOpsCoverage_DBImportConfirm_Unauthenticated_Returns401(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)

	rec := opsPost(t, ops, auth, nil, "/api/v1/admin/db/import/confirm", `{"stagingToken":"x"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestAdminOpsCoverage_DBImportConfirm_InvalidJSON_Returns400(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsPost(t, ops, auth, cookie, "/api/v1/admin/db/import/confirm", "{bad json")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

func TestAdminOpsCoverage_DBImportConfirm_EmptyToken_Returns400(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsPost(t, ops, auth, cookie, "/api/v1/admin/db/import/confirm", `{"stagingToken":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

func TestAdminOpsCoverage_AppInfo_Unauthenticated_Returns401(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)

	rec := opsGet(t, ops, auth, nil, "/api/v1/admin/appinfo")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestAdminOpsCoverage_AppInfo_NoProjection_ReturnsEmptyClusters(t *testing.T) {
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))

	authHandler := newAuthHandler(t)
	st := auditAdminStore(t)
	emptyProjection := inventory.NewProjection()
	logger := slog.New(slog.DiscardHandler)
	ops := httpapi.NewAdminOps(authHandler, st, emptyProjection, "0.4.0-test", logger)

	cookie := adminCookie(t, authHandler)

	rec := opsGet(t, ops, authHandler, cookie, "/api/v1/admin/appinfo")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var info appInfoDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if len(info.Clusters) != 0 {
		t.Errorf("clusters = %d, want 0 (no projection loaded)", len(info.Clusters))
	}

	if info.Version != "0.4.0-test" {
		t.Errorf("version = %q, want 0.4.0-test", info.Version)
	}
}

func TestAdminClustersCoverage_Unauthenticated_Returns401(t *testing.T) {
	fixture := newAdminClusterFixture(t)

	cases := []struct {
		name       string
		method     http.HandlerFunc
		httpMethod string
		path       string
		pathName   string
		body       string
	}{
		{testOpList, fixture.handler.ServeList, http.MethodGet, adminClustersPath, "", ""},
		{testOpCreate, fixture.handler.ServeCreate, http.MethodPost, adminClustersPath, "", `{"name":"x","url":"u","tokenId":"t","tokenSecret":"s"}`},
		{testOpUpdate, fixture.handler.ServeUpdate, http.MethodPut, adminClustersSecondaryPath, crossSecondaryCluster, `{"url":"u","tokenId":"t"}`},
		{testOpTest, fixture.handler.ServeTest, http.MethodPost, adminClustersSecondaryPath + "/test", crossSecondaryCluster, ""},
		{testActionDelete, fixture.handler.ServeDelete, http.MethodDelete, adminClustersSecondaryPath, crossSecondaryCluster, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := adminClusterRequest(t, fixture, nil, clusterRequestSpec{
				Method: tc.method, HTTPMethod: tc.httpMethod, Path: tc.path, Name: tc.pathName, Body: tc.body,
			})
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
			}
		})
	}
}

func TestAdminClustersCoverage_ListMethodNotAllowed_Returns405(t *testing.T) {
	fixture := newAdminClusterFixture(t)
	cookie := adminClusterCookie(t, fixture.auth)

	rec := adminClusterRequest(t, fixture, cookie, clusterRequestSpec{
		Method: fixture.handler.ServeList, HTTPMethod: http.MethodPost, Path: adminClustersPath, Name: "", Body: "",
	})
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusMethodNotAllowed, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeMethodNotAllowed)
}

func TestAdminClustersCoverage_CreateInvalidJSON_Returns400(t *testing.T) {
	fixture := newAdminClusterFixture(t)
	cookie := adminClusterCookie(t, fixture.auth)

	rec := adminClusterRequest(t, fixture, cookie, clusterRequestSpec{
		Method: fixture.handler.ServeCreate, HTTPMethod: http.MethodPost, Path: adminClustersPath, Name: "", Body: "{bad json",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

func TestAdminClustersCoverage_UpdateInvalidJSON_Returns400(t *testing.T) {
	fixture := newAdminClusterFixture(t)
	cookie := adminClusterCookie(t, fixture.auth)

	rec := adminClusterRequest(t, fixture, cookie, clusterRequestSpec{
		Method: fixture.handler.ServeUpdate, HTTPMethod: http.MethodPut,
		Path: adminClustersSecondaryPath, Name: crossSecondaryCluster, Body: "{bad json",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

func TestAdminClustersCoverage_TestUnknownCluster_Returns404(t *testing.T) {
	fixture := newAdminClusterFixture(t)
	cookie := adminClusterCookie(t, fixture.auth)

	rec := adminClusterRequest(t, fixture, cookie, clusterRequestSpec{
		Method: fixture.handler.ServeTest, HTTPMethod: http.MethodPost,
		Path: "/api/v1/admin/clusters/nonexistent/test", Name: "nonexistent", Body: "",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestAdminClustersCoverage_DeleteUnknownCluster_Returns404(t *testing.T) {
	fixture := newAdminClusterFixture(t)
	cookie := adminClusterCookie(t, fixture.auth)

	rec := adminClusterRequest(t, fixture, cookie, clusterRequestSpec{
		Method: fixture.handler.ServeDelete, HTTPMethod: http.MethodDelete,
		Path: "/api/v1/admin/clusters/nonexistent", Name: "nonexistent", Body: "",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestAdminPoolsCoverage_Unauthenticated_Returns401(t *testing.T) {
	handler, _ := newAdminPoolsHandler(t)

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{testOpList, http.MethodGet, adminPoolsPath, ""},
		{testOpCreate, http.MethodPost, adminPoolsPath, `{"name":"x"}`},
		{testActionDelete, http.MethodDelete, adminPoolsPath + "/x", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := adminPoolsRequest(t, handlerForMethod(handler, tc.method), tc.method, tc.path, nil, tc.body)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
			}

			assertAPIError(t, rec.Body.Bytes(), apiCodeUnauthenticated)
		})
	}
}

func TestAdminPoolsCoverage_CreateInvalidJSON_Returns400(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, adminPoolsPath, cookie, "{bad json")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

func TestAdminPoolsCoverage_DeleteEmptyName_Returns400(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	req := httptest.NewRequest(http.MethodDelete, adminPoolsPath+"/", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeDelete(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidPoolName)
}

func TestAdminPoolsCoverage_CreateUnknownCluster_Returns404(t *testing.T) {
	handler, authHandler := newAdminPoolsRegistryHandler(t)
	cookie := adminClusterCookie(t, authHandler)

	rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost,
		adminPoolsPath+"?cluster=nonexistent", cookie, `{"name":"newteam"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeClusterNotFound)
}

func TestAdminPoolsCoverage_ListUnknownCluster_Returns404(t *testing.T) {
	handler, authHandler := newAdminPoolsRegistryHandler(t)
	cookie := adminClusterCookie(t, authHandler)

	rec := adminPoolsRequest(t, handler.ServeList, http.MethodGet,
		adminPoolsPath+"?cluster=nonexistent", cookie, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

func TestAdminPoolsCoverage_DeleteUnknownCluster_Returns404(t *testing.T) {
	handler, authHandler := newAdminPoolsRegistryHandler(t)
	cookie := adminClusterCookie(t, authHandler)

	rec := adminPoolsRequest(t, handler.ServeDelete, http.MethodDelete,
		adminPoolsPath+"/pvmss-x?cluster=nonexistent", cookie, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

// newAdminPoolsRegistryHandler builds a registry-backed AdminPools handler
// whose ClientProvider only knows the "default" cluster, so requests for any
// other cluster name hit the cluster_not_found path.
func newAdminPoolsRegistryHandler(t *testing.T) (*httpapi.AdminPools, *httpapi.Auth) {
	t.Helper()
	t.Cleanup(cluster.ResetFake)

	const secret = "pools-registry-test-secret-32-bytes!!"

	st, err := store.Open(config.Configuration{
		DBPath:        filepath.Join(t.TempDir(), "pools-registry.db"),
		ClusterSource: cluster.SourceFake,
		SessionSecret: secret,
		LogLevel:      snapshotTestLogLevel,
		LogFormat:     snapshotTestLogFormat,
		LogOutput:     snapshotTestLogOutput,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	rows, err := st.ListClusters(context.Background())
	if err != nil {
		t.Fatalf("ListClusters: %v", err)
	}

	registry, err := cluster.NewRegistry("fake", rows)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	sessions, err := auth.NewSessionManager(st, secret, false)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte("admin-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("GenerateFromPassword: %v", err)
	}

	logger := slog.New(slog.DiscardHandler)
	authHandler := httpapi.NewAuthWithRegistry(registry, st, sessions, string(hash), logger)

	fake := cluster.Fake{}

	snapshot, err := fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)
	projection := inventory.NewProjectionFromIndex(&index)
	worker := inventory.NewWorker(fake, projection, 0, logger)

	handler := httpapi.NewAdminPoolsWithRegistry(httpapi.AdminPoolsRegistryDeps{
		Auth:       authHandler,
		Clients:    registry,
		Source:     inventory.NewRegistry(registry, 0, logger),
		Projection: projection,
		Writer:     fake,
		Audit:      st,
		Refresher:  worker,
		Store:      st,
		Policy:     testPolicyService(st, projection),
		Log:        logger,
	})

	return handler, authHandler
}

func TestAdminPolicyCoverage_Unauthenticated_Returns401(t *testing.T) {
	policyHandler, authHandler := newPolicyHandler(t)
	mux := policyMux(policyHandler, authHandler)

	for _, tc := range []struct {
		name   string
		method string
		path   string
	}{
		{"get", http.MethodGet, "/api/v1/admin/policy?cluster=default"},
		{"put", http.MethodPut, "/api/v1/admin/policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
			}
		})
	}
}

func assertAdminPolicyMethodNotAllowed(t *testing.T, method, path string, serve func(*httpapi.AdminPolicy, http.ResponseWriter, *http.Request)) {
	t.Helper()

	policyHandler, authHandler := newPolicyHandler(t)
	cookie := adminCookie(t, authHandler)

	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	authHandler.RequireAdmin(http.HandlerFunc(func(rec http.ResponseWriter, req *http.Request) {
		serve(policyHandler, rec, req)
	})).ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusMethodNotAllowed, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeMethodNotAllowed)
}

func TestAdminPolicyCoverage_GetMethodNotAllowed_Returns405(t *testing.T) {
	assertAdminPolicyMethodNotAllowed(t, http.MethodPost, "/api/v1/admin/policy?cluster=default", func(h *httpapi.AdminPolicy, rec http.ResponseWriter, req *http.Request) {
		h.ServePolicy(rec, req)
	})
}

func TestAdminPolicyCoverage_PutMethodNotAllowed_Returns405(t *testing.T) {
	assertAdminPolicyMethodNotAllowed(t, http.MethodGet, "/api/v1/admin/policy", func(h *httpapi.AdminPolicy, rec http.ResponseWriter, req *http.Request) {
		h.ServePolicyUpdate(rec, req)
	})
}

func TestAdminPolicyCoverage_PutInvalidJSON_Returns400(t *testing.T) {
	policyHandler, authHandler := newPolicyHandler(t)
	mux := policyMux(policyHandler, authHandler)
	cookie := adminCookie(t, authHandler)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/policy", strings.NewReader("{bad json"))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

func TestAdminPolicyCoverage_PutClusterRequired_Returns400(t *testing.T) {
	st := newAdminStore(t)
	authHandler := newAuthHandler(t)
	fake := cluster.Fake{}

	snapshot, err := fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)
	service := policyWithStaticProjection(st, inventory.NewProjectionFromIndex(&index), fake)
	lister := fakeClusterListerProvider{names: []string{auditTestCluster, crossSecondaryCluster}}
	policyHandler := httpapi.NewAdminPolicyWithRegistry(authHandler, service, lister, slog.New(slog.DiscardHandler))

	mux := http.NewServeMux()
	mux.Handle("PUT /api/v1/admin/policy", authHandler.RequireAdmin(http.HandlerFunc(policyHandler.ServePolicyUpdate)))

	cookie := adminCookie(t, authHandler)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/policy", strings.NewReader(`{"gabarit":{"maxCores":4}}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeClusterRequired)
}

func TestAdminPolicyCoverage_GetClusterRequired_Returns400(t *testing.T) {
	st := newAdminStore(t)
	authHandler := newAuthHandler(t)
	fake := cluster.Fake{}

	snapshot, err := fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)
	service := policyWithStaticProjection(st, inventory.NewProjectionFromIndex(&index), fake)
	lister := fakeClusterListerProvider{names: []string{auditTestCluster, crossSecondaryCluster}}
	policyHandler := httpapi.NewAdminPolicyWithRegistry(authHandler, service, lister, slog.New(slog.DiscardHandler))

	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/admin/policy", authHandler.RequireAdmin(http.HandlerFunc(policyHandler.ServePolicy)))

	cookie := adminCookie(t, authHandler)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/policy", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeClusterRequired)
}
