package httpapi_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"strings"
	"testing"
)

type demandClient struct {
	*preparedClient
	calls int
	fail  bool
}

func (c *demandClient) OnDemandZone(context.Context, string) (cluster.PreparedZone, error) {
	return c.zone, nil
}

func (c *demandClient) ChangeSDN(ctx context.Context, op *store.SDNOperation, save func(context.Context, store.SDNOperation) error) error {
	c.calls++
	if c.fail {
		op.Phase = "verify"
		if err := save(ctx, *op); err != nil {
			return err
		}

		return cluster.ErrUnsafeZone
	}

	if op.Removing {
		c.zone.VNets = nil
	} else {
		c.zone.VNets = []string{op.VNet}
	}

	return nil
}

//nolint:paralleltest // shared demo login
func TestOnDemandNetworkLifecycle(t *testing.T) {
	auth := newAuthHandler(t)
	st := newAdminStore(t)
	client := &demandClient{preparedClient: &preparedClient{Cluster: clustertest.For(t), zone: cluster.PreparedZone{Node: testNodePVE01, Used: map[string]bool{}}}}
	registry := fakeClusterListerProvider{names: []string{auditTestCluster}, client: client}
	h := httpapi.NewAdminCatalogWithRegistry(auth, st, registry, nil, slog.Default())
	admin := adminCookie(t, auth)
	alice := aliceCookie(t, auth)

	const path = "/api/v1/admin/private-networks?cluster=default"

	put := func(body string, want int) {
		t.Helper()

		if rec := adminPut(t, h, auth, admin, path, body); rec.Code != want {
			t.Fatalf("admin: %d want %d", rec.Code, want)
		}
	}
	put(`{"enabled":true,"zone":"private","confirmed":true,"onDemand":true}`, 400)
	put(`{"enabled":true,"zone":"private","confirmed":true,"onDemand":true,"guardConfirmed":true}`, 200)

	user := func(method string, want int) string {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/private-networks", strings.NewReader(`{"name":"lab"}`))
		req.AddCookie(alice)

		rec := httptest.NewRecorder()
		h.ServePrivateNetworks(rec, req)

		if rec.Code != want {
			t.Fatalf("%s = %d, want %d", method, rec.Code, want)
		}

		return rec.Body.String()
	}
	client.fail = true

	user(http.MethodPost, 409)
	user(http.MethodPost, 409)

	if client.calls != 1 || strings.Contains(user(http.MethodGet, 200), "lab") {
		t.Fatal("unverified claim retried or published")
	}

	client.fail = false

	put(`{"recover":true,"confirmed":true}`, 200)

	if !strings.Contains(user(http.MethodGet, 200), "lab") {
		t.Fatal("failed to publish recovered claim")
	}

	vnet := client.zone.VNets[0]
	client.zone.Used[vnet] = true

	user(http.MethodDelete, 409)

	client.zone.Used[vnet] = false

	user(http.MethodDelete, 200)

	if len(client.zone.VNets) > 0 || client.calls != 3 {
		t.Fatal("unexpected SDN operations")
	}
}
