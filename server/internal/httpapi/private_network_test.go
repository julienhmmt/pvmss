package httpapi_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"strings"
	"testing"
)

type preparedClient struct {
	*clustertest.Cluster
	zone       cluster.PreparedZone
	referenced bool
}

func (c *preparedClient) PrivateNICReferenced(context.Context, string, int, string) (bool, error) {
	return c.referenced, nil
}

func (c preparedClient) PreparedZone(context.Context, string) (cluster.PreparedZone, error) {
	return c.zone, nil
}

//nolint:paralleltest // shared demo login
func TestPreparedNetworkLifecycle(t *testing.T) {
	auth := newAuthHandler(t)
	st := newAdminStore(t)
	client := &preparedClient{Cluster: clustertest.For(t), zone: cluster.PreparedZone{Node: testNodePVE01, VNets: []string{"labnet"}, Used: map[string]bool{}}}
	registry := fakeClusterListerProvider{names: []string{auditTestCluster}, client: client}
	h := httpapi.NewAdminCatalogWithRegistry(auth, st, registry, nil, slog.Default())
	admin := adminCookie(t, auth)
	alice := aliceCookie(t, auth)

	const path = "/api/v1/admin/private-networks?cluster=default"
	if rec := adminPut(t, h, auth, admin, path, `{"enabled":true,"zone":"private"}`); rec.Code != http.StatusBadRequest {
		t.Fatal(rec.Code)
	}

	if rec := adminPut(t, h, auth, admin, path, `{"enabled":true,"zone":"private","confirmed":true}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}

	if rec := adminGet(t, h, auth, admin, "/api/v1/admin/bridges?cluster=default"); strings.Contains(rec.Body.String(), "labnet") || rec.Code != http.StatusOK {
		t.Fatal("private VNet in shared catalog")
	}

	user := func(method string, want int) {
		req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/private-networks", strings.NewReader(`{"name":"lab"}`))
		req.AddCookie(alice)

		rec := httptest.NewRecorder()
		h.ServePrivateNetworks(rec, req)

		if rec.Code != want {
			t.Fatalf("%s = %d, want %d", method, rec.Code, want)
		}
	}
	user(http.MethodPost, http.StatusOK)
	user(http.MethodPost, http.StatusConflict)

	client.zone.Used["labnet"] = true

	user(http.MethodDelete, http.StatusConflict)

	client.zone.Used["labnet"] = false

	cfg, err := st.PreparedNetworks(t.Context(), auditTestCluster)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.PrivateAddress(t.Context(), auditTestCluster, cfg.ForPool(pvemock.PoolAlice), 101); err != nil {
		t.Fatal(err)
	}

	client.referenced = true

	user(http.MethodDelete, http.StatusConflict)

	client.referenced = false

	user(http.MethodDelete, http.StatusOK)
}

func seedPrivateClaim(t *testing.T, st *store.Store) {
	t.Helper()

	cfg := store.PreparedNetworks{Zone: "private", Enabled: true, Node: testNodePVE01, VNets: []string{"hidden01"}}
	if err := st.SavePreparedNetworks(t.Context(), auditTestCluster, cfg); err != nil {
		t.Fatal(err)
	}

	claim := store.PrivateNetwork{Pool: pvemock.PoolAlice, Name: "Alice backend", VNet: "hidden01", Subnet: "10.88.0.0/24"}
	if err := st.ClaimNetwork(t.Context(), auditTestCluster, claim); err != nil {
		t.Fatal(err)
	}
}

//nolint:paralleltest // shared demo login
func TestPrivateNetworkView(t *testing.T) {
	handler, auth, st := newVMCreateHandlerWithStore(t)
	seedPrivateClaim(t, st)

	for _, identity := range []struct {
		cookie  *http.Cookie
		visible bool
	}{{aliceCookie(t, auth), true}, {bobCookie(t, auth), false}} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/vm-create/catalog", nil)
		req.AddCookie(identity.cookie)

		rec := httptest.NewRecorder()
		handler.ServeCatalog(rec, req)

		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Alice backend") != identity.visible || strings.Contains(rec.Body.String(), "hidden01") {
			t.Fatal("incorrect pool-specific catalog")
		}
	}

	detail, user, _, db := newVMDetailHandler(t)
	seedPrivateClaim(t, db)

	rec, _ := serveDetail(detail, detailRequest(http.MethodGet, "/api/v1/vms/default/100", "", aliceCookie(t, user)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Alice backend") {
		t.Fatal("missing private network option")
	}
}
