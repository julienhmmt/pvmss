//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"testing"
	"time"
)

const (
	wantAccepted = "accepted"
	wantNotFound = "not_found"
)

func multiRefreshRegistry(t *testing.T, names ...string) *inventory.Registry {
	t.Helper()

	projections := map[string]*inventory.Projection{}
	for _, name := range names {
		projections[name] = inventory.NewProjection()
	}

	registry := inventory.NewRegistryFromProjections(projections)

	for _, name := range names {
		client := &stubClusterClient{snapshot: cluster.Snapshot{Nodes: []cluster.Node{{Name: pvemock.Node01, Status: cluster.NodeOnline}}}}
		worker := inventory.NewWorker(client, projections[name], time.Hour, slog.New(slog.DiscardHandler))
		registry.SetRefresherForTest(name, inventory.NewRefresher(worker, 5*time.Second))
	}

	return registry
}

//nolint:paralleltest // serial: shared inventory fixture
func TestClusterRefresh_AdminRefreshAll(t *testing.T) {
	registry := multiRefreshRegistry(t, dashCluster, dashWestCluster)
	provider := vmCreateClientProvider{clients: map[string]cluster.Client{
		dashCluster:     &stubClusterClient{},
		dashWestCluster: &stubClusterClient{},
	}}
	auth := nodesTestAuth(t)
	h := httpapi.NewClusterRefreshWithRegistry(registry, provider, auth, slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/cluster/refresh", nil)
	r.AddCookie(adminCookie(t, auth))
	h.ServeHTTP(w, r)

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", w.Code)
	}

	var got struct {
		Clusters map[string]string `json:"clusters"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if got.Clusters[dashCluster] != wantAccepted || got.Clusters[dashWestCluster] != wantAccepted {
		t.Fatalf("clusters = %v, want both accepted", got.Clusters)
	}
}

//nolint:paralleltest // serial: shared inventory fixture
func TestClusterRefresh_AdminRefreshAllMissingRefresher(t *testing.T) {
	registry := inventory.NewRegistryFromProjections(map[string]*inventory.Projection{dashCluster: inventory.NewProjection()})
	provider := vmCreateClientProvider{clients: map[string]cluster.Client{
		dashCluster:     &stubClusterClient{},
		dashWestCluster: &stubClusterClient{},
	}}
	auth := nodesTestAuth(t)
	h := httpapi.NewClusterRefreshWithRegistry(registry, provider, auth, slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/cluster/refresh", nil)
	r.AddCookie(adminCookie(t, auth))
	h.ServeHTTP(w, r)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 when every refresh lookup fails", w.Code)
	}
}

//nolint:paralleltest // serial: shared inventory fixture
func TestClusterRefresh_AdminRefreshAllMixedOutcomes(t *testing.T) {
	registry := multiRefreshRegistry(t, dashCluster)
	provider := vmCreateClientProvider{clients: map[string]cluster.Client{
		dashCluster:     &stubClusterClient{},
		dashWestCluster: &stubClusterClient{},
	}}
	auth := nodesTestAuth(t)
	h := httpapi.NewClusterRefreshWithRegistry(registry, provider, auth, slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/cluster/refresh", nil)
	r.AddCookie(adminCookie(t, auth))
	h.ServeHTTP(w, r)

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", w.Code)
	}

	var got struct {
		Clusters map[string]string `json:"clusters"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if got.Clusters[dashCluster] != wantAccepted || got.Clusters[dashWestCluster] != wantNotFound {
		t.Fatalf("clusters = %v, want east accepted, west not_found", got.Clusters)
	}
}

//nolint:paralleltest // serial: shared inventory fixture
func TestClusterRefresh_AdminRefreshAllUnreachable(t *testing.T) {
	projection := inventory.NewProjection()
	client := &stubClusterClient{err: cluster.ErrUnreachable}
	worker := inventory.NewWorker(client, projection, time.Hour, slog.New(slog.DiscardHandler))
	refresher := inventory.NewRefresher(worker, 1*time.Millisecond)
	time.Sleep(3 * time.Millisecond)

	registry := inventory.NewRegistryFromProjections(map[string]*inventory.Projection{dashCluster: projection})
	registry.SetRefresherForTest(dashCluster, refresher)

	provider := vmCreateClientProvider{clients: map[string]cluster.Client{dashCluster: &stubClusterClient{}}}
	auth := nodesTestAuth(t)
	h := httpapi.NewClusterRefreshWithRegistry(registry, provider, auth, slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/cluster/refresh", nil)
	r.AddCookie(adminCookie(t, auth))
	h.ServeHTTP(w, r)

	if w.Code != http.StatusAccepted && w.Code != http.StatusBadGateway && w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 202, 502 or 429", w.Code)
	}
}

func TestClusterRefresh_Unauthenticated(t *testing.T) {
	t.Parallel()

	auth := nodesTestAuth(t)
	h := httpapi.NewClusterRefreshWithRegistry(inventory.NewRegistryFromProjections(nil), nil, auth, slog.New(slog.DiscardHandler))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/cluster/refresh", nil)
	h.ServeHTTP(w, r)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

//nolint:paralleltest // serial: shared inventory fixture
func TestClusterRefresh_AdminUnknownCluster(t *testing.T) {
	registry := multiRefreshRegistry(t, dashCluster)
	auth := nodesTestAuth(t)
	h := httpapi.NewClusterRefreshWithRegistry(registry, nil, auth, slog.New(slog.DiscardHandler))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/cluster/refresh?cluster=ghost", nil)
	r.AddCookie(adminCookie(t, auth))
	h.ServeHTTP(w, r)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}
