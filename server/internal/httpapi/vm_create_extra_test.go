//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"pvmss/server/internal/testfixture"
	"strings"
	"testing"
)

// failingCreator embeds *clustertest.Cluster (which already satisfies cluster.Creator)
// and overrides NextVMID so the ErrClusterCreate branch of writeCreateFailure
// is reachable: VMID allocation fails after validation passes, which is the
// path that maps to 502 cluster_error.
type failingCreator struct {
	*clustertest.Cluster
	nextVMIDErr error
}

func (f failingCreator) NextVMID(ctx context.Context) (int, error) {
	if f.nextVMIDErr != nil {
		return 0, f.nextVMIDErr
	}

	return f.Cluster.NextVMID(ctx)
}

// newVMCreateHandlerWithCreator builds the creation handler over the seeded
// store with a custom cluster.Creator, so the cluster-dispatch failure path
// can be exercised.
func newVMCreateHandlerWithCreator(t *testing.T, creator cluster.Creator) (*httpapi.VMCreate, *httpapi.Auth) {
	t.Helper()

	authHandler := newAuthHandler(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	st, err := store.Open(config.Configuration{
		DBPath:    filepath.Join(t.TempDir(), "vm-create-extra.db"),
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

	client, ok := creator.(cluster.Client)
	if !ok {
		client = clustertest.For(t)
	}

	provider := vmCreateClientProvider{clients: map[string]cluster.Client{auditTestCluster: client}}

	return httpapi.NewVMCreateWithRegistry(
		authHandler,
		st,
		provider,
		logger,
		testPolicyService(st, nil),
	), authHandler
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_Unauthenticated(t *testing.T) {
	handler, _ := newVMCreateHandlerWithCreator(t, clustertest.For(t))

	rec := postVMCreate(t, handler,
		`{"cluster":"default","name":"web-04","profileId":"medium"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeUnauthenticated)

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Errorf("fake calls = %d, want 0 (unauthenticated never reaches the cluster)", len(calls))
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_InvalidBody(t *testing.T) {
	handler, authHandler := newVMCreateHandlerWithCreator(t, clustertest.For(t))
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	rec := postVMCreate(t, handler, `{not json`, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeInvalidRequest)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_ClusterCreateErrorMapped(t *testing.T) {
	handler, authHandler := newVMCreateHandlerWithCreator(t, failingCreator{
		Cluster:     clustertest.For(t),
		nextVMIDErr: errors.New("proxmox VMID endpoint down"),
	})
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	rec := postVMCreate(t, handler,
		`{"cluster":"default","name":"web-04","profileId":"medium"}`, cookie)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeClusterError)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_Unauthenticated(t *testing.T) {
	handler, _ := newVMCreateHandlerWithCreator(t, clustertest.For(t))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}

	assertAPIError(t, rec.Body.Bytes(), apiCodeUnauthenticated)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_DefaultClusterWhenOmitted(t *testing.T) {
	handler, authHandler := newVMCreateHandlerWithCreator(t, clustertest.For(t))
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if !strings.Contains(rec.Body.String(), `"cluster":"default"`) {
		t.Errorf("body = %s, want cluster=default (the fallback)", rec.Body.String())
	}
}

type privilegeCreator struct {
	*clustertest.Cluster
	blocked bool
	err     error
}

func (c *privilegeCreator) SelfServiceBlocked(context.Context, string) (bool, error) {
	return c.blocked, c.err
}

//nolint:paralleltest // shared fake cluster
func TestVMCreate_LivePrivileges(t *testing.T) {
	client := &privilegeCreator{Cluster: clustertest.For(t)}
	handler, login := newVMCreateHandlerWithCreator(t, client)
	cookie := loginCookie(t, login, `{"username":"alice","password":"pvmss-alice"}`)
	client.blocked = true

	for _, body := range []string{
		`{"cluster":"default","name":"web-04","profileId":"medium"}`,
		`{"cluster":"default","name":"web-04","profileId":"medium","templateId":9000}`,
		`{"cluster":"default","name":"web-04","profileId":"medium","iso":{}}`,
	} {
		res := postVMCreate(t, handler, body, cookie)
		if res.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", body, res.Code, res.Body.String())
		}
	}

	client.blocked = false
	client.err = cluster.ErrUnreachable

	res := postVMCreate(t, handler, `{"cluster":"default","name":"web-04","profileId":"medium"}`, cookie)
	if res.Code != http.StatusServiceUnavailable {
		t.Errorf("lookup failure: %d %s", res.Code, res.Body.String())
	}
}
