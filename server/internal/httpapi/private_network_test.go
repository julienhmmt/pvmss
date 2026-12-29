package httpapi_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"strings"
	"testing"
)

type preparedClient struct {
	*clustertest.Cluster
	zone cluster.PreparedZone
}

func (c preparedClient) PreparedZone(context.Context, string) (cluster.PreparedZone, error) {
	return c.zone, nil
}

//nolint:paralleltest // shared demo login
func TestPreparedNetworkLifecycle(t *testing.T) {
	auth := newAuthHandler(t)
	st := newAdminStore(t)
	client := preparedClient{clustertest.For(t), cluster.PreparedZone{Node: testNodePVE01, VNets: []string{"labnet"}, Used: map[string]bool{}}}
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

	user(http.MethodDelete, http.StatusOK)
}
