package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"pvmss/server/internal/testfixture"
	"testing"
)

func newVMCreateHandlerWithPolicy(t *testing.T) (*httpapi.VMCreate, *httpapi.Auth) {
	t.Helper()

	handler, authHandler, _ := newVMCreateHandlerWithStore(t)

	return handler, authHandler
}

func newVMCreateHandlerWithStore(t *testing.T) (*httpapi.VMCreate, *httpapi.Auth, *store.Store) {
	t.Helper()

	authHandler := newAuthHandler(t)

	st, err := store.Open(config.Configuration{
		DBPath:    filepath.Join(t.TempDir(), "vm-create-policy.db"),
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

	snapshot, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)
	service := policyWithStaticProjection(st, inventory.NewProjectionFromIndex(&index), clustertest.For(t))
	provider := vmCreateClientProvider{clients: map[string]cluster.Client{auditTestCluster: clustertest.For(t)}}

	return httpapi.NewVMCreateWithRegistry(authHandler, st, provider, slog.New(slog.DiscardHandler), service), authHandler, st
}

// With a policy service wired in, the catalog carries the gabarit and the
// caller's quota so the wizard can validate hardware fields client-side.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_CarriesGabaritAndQuota(t *testing.T) {
	handler, authHandler := newVMCreateHandlerWithPolicy(t)
	cookie := aliceCookie(t, authHandler)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Gabarit *struct {
			MaxCores int `json:"maxCores"`
		} `json:"gabarit"`
		Quota *struct {
			Allowed int `json:"allowed"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	if body.Gabarit == nil || body.Quota == nil {
		t.Fatalf("catalog = %s, want gabarit and quota present", rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_RejectsAnonymousAndUnknownCluster(t *testing.T) {
	handler, authHandler := newVMCreateHandlerWithPolicy(t)

	anonymous := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/vm-create/catalog", nil)
	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, anonymous)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d, want 401", rec.Code)
	}

	unknown := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/vm-create/catalog?cluster=nonexistent", nil)
	unknown.AddCookie(aliceCookie(t, authHandler))

	rec = httptest.NewRecorder()
	handler.ServeCatalog(rec, unknown)

	if rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown cluster status = %d, want 404 or 400: %s", rec.Code, rec.Body.String())
	}
}

// Only templates whose clones accept a login are flagged, so the wizard never
// shows login fields the server would refuse.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_FlagsCloudInitTemplates(t *testing.T) {
	handler, authHandler, st := newVMCreateHandlerWithStore(t)

	for _, vmid := range []int{9000, 9001} {
		if err := catalog.SetTemplateEnabled(context.Background(), st, clustertest.For(t), auditTestCluster, catalog.TemplateRef{VMID: vmid}, true); err != nil {
			t.Fatalf("SetTemplateEnabled(%d): %v", vmid, err)
		}
	}

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(aliceCookie(t, authHandler))

	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, req)

	var body struct {
		Templates []struct {
			VMID             int  `json:"vmid"`
			CloudInitCapable bool `json:"cloudInitCapable"`
		} `json:"templates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	got := make(map[int]bool, len(body.Templates))
	for _, tmpl := range body.Templates {
		got[tmpl.VMID] = tmpl.CloudInitCapable
	}

	if want := map[int]bool{9000: true, 9001: false}; !maps.Equal(got, want) {
		t.Errorf("cloudInitCapable by vmid = %v, want %v", got, want)
	}
}
