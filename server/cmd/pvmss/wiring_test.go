package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/config"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/store"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func bodyHandler(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	})
}

func serveBody(h http.Handler) string {
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/ping", nil)

	h.ServeHTTP(rec, req)

	return rec.Body.String()
}

func newSwapFixture(t *testing.T, calls *atomic.Int32) *setupRouterSwap {
	t.Helper()

	registry, err := cluster.NewRegistry("fake", []store.ClusterRow{{Name: "c1"}})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return newSetupRouterSwap(bodyHandler("setup"), registry, func() http.Handler {
		calls.Add(1)

		return bodyHandler("full")
	})
}

func TestSetupRouterSwap_ConcurrentRequestsBuildOnce(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	swap := newSwapFixture(t, &calls)

	const workers = 32

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			if got := serveBody(swap); got != "full" {
				t.Errorf("request with a cluster = %q, want full router", got)
			}
		})
	}

	wg.Wait()

	if n := calls.Load(); n != 1 {
		t.Fatalf("build calls = %d, want 1", n)
	}
}

func TestSetupRouterSwap_StaysFullAfterLastClusterRemoved(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	swap := newSwapFixture(t, &calls)
	_ = serveBody(swap)
	swap.registry.Remove("c1")

	if got := serveBody(swap); got != "full" {
		t.Fatalf("after removing the last cluster = %q, want full router", got)
	}
}

func TestSetupRouterSwap_NoClusterAlwaysSetup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	swap := newSwapFixture(t, &calls)
	swap.registry.Remove("c1")

	if got := serveBody(swap); got != "setup" {
		t.Fatalf("no cluster = %q, want setup", got)
	}

	if n := calls.Load(); n != 0 {
		t.Fatalf("build calls = %d, want 0 without a cluster", n)
	}
}

// A cluster removed while the swap builds must not leave the setup router in
// place: buildRouter never falls back to it.
func TestBuildRouter_WithoutClusterStillServesTheFullAPI(t *testing.T) {
	t.Parallel()

	cfg := config.Configuration{DBPath: filepath.Join(t.TempDir(), "router.db"), ClusterSource: cluster.SourceFake, SessionSecret: strings.Repeat("s", 40)}

	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	registry, err := cluster.NewRegistry(cfg.ClusterSource, nil)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	sessions, err := auth.NewSessionManager(st, cfg.SessionSecret, false)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}

	router := buildRouter(routerDeps{
		cfg: cfg, clusterRegistry: registry, inventoryRegistry: inventory.NewRegistry(registry, time.Minute, nil),
		sessions: sessions, st: st, policy: policy.New(st, nil), webDir: t.TempDir(),
		logger: slog.New(slog.DiscardHandler), logLevel: new(slog.LevelVar),
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/vms", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/vms = %d, want 401 from the full router", rec.Code)
	}
}
