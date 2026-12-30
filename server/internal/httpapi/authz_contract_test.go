//nolint:noctx,goconst // test scaffolding does not need real context; snapshot body literal reused across contract tests
package httpapi_test

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/vm"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

//go:embed router.go
var routerGo string

//go:embed router_admin.go
var routerAdminGo string

//go:embed vm_detail.go
var vmDetailGo string

//go:embed vm_cloudinit.go
var vmCloudInitGo string

//go:embed vm_snapshots.go
var vmSnapshotsGo string

//go:embed vm_console.go
var vmConsoleGo string

//go:embed vm_metrics.go
var vmMetricsGo string

type extractedRoute struct {
	Pattern    string
	Method     string
	Path       string
	HandlerArg string
	Line       string
}

// routePatternRe matches the literal mux.Handle("METHOD /path", ...) and
// mux.HandleFunc("METHOD /path", ...) registrations found in router*.go.
// It captures the pattern string and the argument that follows it (the
// handler or wrapped handler) up to the first closing parenthesis on the line.
var routePatternRe = regexp.MustCompile(`(?m)^\s*mux\.Handle(?:Func)?\s*\(\s*"([^"]+)"\s*,\s*([^)\n]+)`)

func extractRoutePatterns(t *testing.T) []extractedRoute {
	t.Helper()

	var routes []extractedRoute

	for _, src := range []string{routerGo, routerAdminGo} {
		matches := routePatternRe.FindAllStringSubmatch(src, -1)
		for _, m := range matches {
			pattern := m[1]

			parts := strings.SplitN(pattern, " ", 2)
			if len(parts) != 2 {
				t.Fatalf("route pattern %q did not contain a method", pattern)
			}

			method := parts[0]
			path := parts[1]

			routes = append(routes, extractedRoute{
				Pattern:    pattern,
				Method:     method,
				Path:       path,
				HandlerArg: strings.TrimSpace(m[2]),
				Line:       m[0],
			})
		}
	}

	sort.Slice(routes, func(i, j int) bool { return routes[i].Pattern < routes[j].Pattern })

	return routes
}

// filledPath replaces path parameter placeholders with deterministic test
// values so black-box requests reach the route table and the real handler.
func fillPath(path string) string {
	replacements := map[string]string{
		"{cluster}": "default",
		"{vmid}":    "100",
		"{diskKey}": "scsi0",
		"{name}":    "x",
		"{pool}":    "x",
		"{id}":      "1",
		"{node}":    "pve-node-01",
		"{lang}":    "en",
	}

	result := path
	for param, value := range replacements {
		result = strings.ReplaceAll(result, param, value)
	}

	return result
}

//nolint:paralleltest // serial: shared router and database fixtures
func TestAdminAuthorization_BlackBox(t *testing.T) {
	routes := extractRoutePatterns(t)
	adminRoutes := filterAdminRoutes(routes)

	if len(adminRoutes) < 40 {
		t.Fatalf("admin route canary failed: found %d routes, want at least 40", len(adminRoutes))
	}

	mux, authHandler := newAuthzContractRouter(t)
	cookie := bobCookie(t, authHandler)

	for _, r := range adminRoutes {
		t.Run(r.Pattern, func(t *testing.T) {
			path := fillPath(r.Path)
			req := httptest.NewRequest(r.Method, path, nil)
			req.AddCookie(cookie)

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s: status = %d, want 403 for non-admin", r.Method, path, rec.Code)
			}
		})
	}
}

func filterAdminRoutes(routes []extractedRoute) []extractedRoute {
	var out []extractedRoute

	for _, r := range routes {
		if strings.HasPrefix(r.Path, "/api/v1/admin/") {
			out = append(out, r)
		}
	}

	return out
}

//nolint:paralleltest // serial: shared auth and session fixtures
func TestAdminProtect_FailClosed(t *testing.T) {
	_, authHandler := newAuthzContractRouter(t)
	adminCookie := adminCookie(t, authHandler)
	bobCookie := bobCookie(t, authHandler)

	cases := []struct {
		name      string
		cookie    *http.Cookie
		wantPass  bool
		wantCodes []int // expected response codes; empty means the wrapped handler should be called
	}{
		{
			name:      "nil/unauthenticated identity",
			cookie:    nil,
			wantPass:  false,
			wantCodes: []int{http.StatusUnauthorized, http.StatusForbidden},
		},
		{
			name:      "non-admin identity",
			cookie:    bobCookie,
			wantPass:  false,
			wantCodes: []int{http.StatusForbidden},
		},
		{
			name:      "admin identity",
			cookie:    adminCookie,
			wantPass:  true,
			wantCodes: []int{http.StatusOK},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runAdminProtectCase(t, authHandler, c.cookie, c.wantPass, c.wantCodes)
		})
	}
}

// runAdminProtectCase exercises one adminProtect scenario. Extracted from
// TestAdminProtect_FailClosed to keep cognitive complexity below go:S3776.
func runAdminProtectCase(t *testing.T, authHandler *httpapi.Auth, cookie *http.Cookie, wantPass bool, wantCodes []int) {
	t.Helper()

	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true

		w.WriteHeader(http.StatusOK)
	})

	guarded := authHandler.RequireAdmin(next)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/nodes", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	guarded.ServeHTTP(rec, req)

	if wantPass {
		if !called {
			t.Fatalf("wrapped handler should have been called")
		}

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}

		return
	}

	if called {
		t.Fatalf("wrapped handler should not be called")
	}

	if !slices.Contains(wantCodes, rec.Code) {
		t.Fatalf("status = %d, want one of %v", rec.Code, wantCodes)
	}
}

// csrfExemptRoutes lists non-GET routes that are deliberately not wrapped in
// the browser-session CSRF middleware because they are public, unauthenticated
// endpoints (login, admin-login). Exemption justifications are
// embedded in the test logic.
func csrfExemptRoutes() map[string]string {
	return map[string]string{
		"POST /api/v1/auth/login":       "public unauthenticated login endpoint",
		"POST /api/v1/auth/totp/enroll": "public password check before a session, JSON only",
		"POST /api/v1/auth/admin-login": "public unauthenticated admin-login endpoint",
		"POST /api/v1/setup/admin":      "anonymous only with the setup code and while no cluster exists; once one does, the handler itself requires an admin session and CSRF token",
	}
}

//nolint:paralleltest // serial: shared router and session fixtures
func TestCSRFContract_NonGETRoutesRejected(t *testing.T) {
	routes := extractRoutePatterns(t)
	mux, authHandler := newAuthzContractRouter(t)
	bob := bobCookie(t, authHandler)
	admin := adminCookie(t, authHandler)

	exempt := csrfExemptRoutes()

	for _, r := range routes {
		if r.Method == http.MethodGet {
			continue
		}

		if reason, ok := exempt[r.Pattern]; ok {
			t.Run("exempt "+r.Pattern, func(_ *testing.T) {
				_ = reason
			})

			continue
		}

		t.Run(r.Pattern, func(t *testing.T) {
			cookie := bob
			if strings.HasPrefix(r.Path, "/api/v1/admin/") {
				// admin routes are wrapped with adminProtect; use an admin
				// session so the request reaches the inner CSRF guard.
				cookie = admin
			}

			path := fillPath(r.Path)
			req := httptest.NewRequest(r.Method, path, nil)
			req.AddCookie(cookie)

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s: status = %d, want 403 (missing CSRF token)", r.Method, path, rec.Code)
			}
		})
	}
}

var handlerSourceMap = map[string]string{
	"cfg.VMDetail":        vmDetailGo,
	"cfg.VMCloudInit":     vmCloudInitGo,
	"cfg.VMSnapshots":     vmSnapshotsGo,
	"snapshots":           vmSnapshotsGo,
	"cfg.VMConsole":       vmConsoleGo,
	"cfg.VMSerialConsole": vmConsoleGo,
	"cfg.VMMetrics":       vmMetricsGo,
}

// resolveExemptRoutes lists per-VM routes whose handler source does not itself
// contain a call to vm.Resolve() because ownership is enforced inside the vm
// package helper they call. Each entry carries its written justification.
var resolveExemptRoutes = map[string]string{
	// cloud-init: handler delegates to vm.GetCloudInitConfig, which resolves
	// the VM and enforces ownership.
	"GET /api/v1/vms/{cluster}/{vmid}/cloudinit": "delegates to vm.GetCloudInitConfig which resolves",
	"PUT /api/v1/vms/{cluster}/{vmid}/cloudinit": "delegates to vm.UpdateCloudInitLogin which resolves",
	// clone: handler delegates to vm.CloneOwn, which resolves the source via vm.Resolve before any write.
	"POST /api/v1/vms/{cluster}/{vmid}/clone": "delegates to vm.CloneOwn which resolves the source",
	// console: ticket endpoints call vm.GetConsoleTicket (Resolve -> GetVNCTicket -> Issue -> audit).
	"POST /api/v1/vms/{cluster}/{vmid}/vnc-ticket":    "delegates to vm.GetConsoleTicket which resolves",
	"POST /api/v1/vms/{cluster}/{vmid}/serial-ticket": "delegates to vm.GetConsoleTicket which resolves",
	// websocket: the per-VM ownership gate is the single-use ticket consumed at the websocket.
	"GET /api/v1/vms/{cluster}/{vmid}/console/websocket": "ownership is enforced by the pre-issued, VM-bound ticket",
	"GET /api/v1/vms/{cluster}/{vmid}/serial/websocket":  "ownership is enforced by the pre-issued, VM-bound ticket",
	// snapshots: vm.List/Create/Rollback/DeleteSnapshot resolve and enforce ownership.
	"GET /api/v1/vms/{cluster}/{vmid}/snapshots":                  "delegates to vm.ListSnapshots which resolves",
	"POST /api/v1/vms/{cluster}/{vmid}/snapshots":                 "delegates to vm.CreateSnapshot which resolves",
	"POST /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/rollback": "delegates to vm.RollbackSnapshot which resolves",
	"DELETE /api/v1/vms/{cluster}/{vmid}/snapshots/{name}":        "delegates to vm.DeleteSnapshot which resolves",
	"GET /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/config":    "delegates to vm.SnapshotConfig which resolves",
	// snapshot schedule: handler delegates to vm.SetSnapshotSchedule / vm.ClearSnapshotSchedule, which resolve the VM.
	"PUT /api/v1/vms/{cluster}/{vmid}/snapshot-schedule":    "delegates to vm.SetSnapshotSchedule which resolves",
	"DELETE /api/v1/vms/{cluster}/{vmid}/snapshot-schedule": "delegates to vm.ClearSnapshotSchedule which resolves",
}

func handlerArgToSource(arg string) (string, bool) {
	// Strip the outer protect(...) / adminProtect(...) wrapper to find the
	// handler variable (e.g. cfg.VMDetail, snapshots, handler).
	arg = strings.TrimSpace(arg)
	for _, prefix := range []string{"protect(", "adminProtect("} {
		if rest, ok := strings.CutPrefix(arg, prefix); ok {
			arg = rest
			if i := strings.Index(arg, ","); i >= 0 {
				arg = strings.TrimSpace(arg[:i])
			}
		}
	}

	src, ok := handlerSourceMap[arg]

	return src, ok
}

//nolint:paralleltest // serial: test data is shared
func TestResolveContract_PerVMRoutes(t *testing.T) {
	routes := extractRoutePatterns(t)

	for _, r := range routes {
		if !strings.HasPrefix(r.Path, "/api/v1/vms/{cluster}/{vmid}") {
			continue
		}

		t.Run(r.Pattern, func(t *testing.T) {
			runResolveContractCase(t, r)
		})
	}
}

// runResolveContractCase checks one per-VM route's handler references
// vm.Resolve() (or carries a written exemption). Extracted from
// TestResolveContract_PerVMRoutes to keep cognitive complexity below go:S3776.
func runResolveContractCase(t *testing.T, r extractedRoute) {
	t.Helper()

	if reason, ok := resolveExemptRoutes[r.Pattern]; ok {
		// Exemptions are intentional and must be justified in writing.
		// Removing this check forces the next reader to re-justify it.
		if !strings.Contains(reason, "resolves") && !strings.Contains(reason, "ticket") {
			t.Fatalf("exemption %q has no written justification", r.Pattern)
		}

		return
	}

	src, ok := handlerArgToSource(r.HandlerArg)
	if !ok {
		t.Fatalf("no handler source mapped for %s using arg %q", r.Pattern, r.HandlerArg)
	}

	if !strings.Contains(src, "vm.Resolve(") {
		t.Fatalf("handler for %s does not reference vm.Resolve()", r.Pattern)
	}
}

var vmRequestBodies = map[string]string{
	"POST /api/v1/vms/{cluster}/{vmid}/actions":               `{"action":"stop"}`,
	"POST /api/v1/vms/{cluster}/{vmid}/clone":                 `{"name":"copy"}`,
	"PATCH /api/v1/vms/{cluster}/{vmid}":                      `{"name":"web-01","description":"x"}`,
	"POST /api/v1/vms/{cluster}/{vmid}/disks":                 `{"bus":"scsi","storage":"local-lvm","sizeGb":10}`,
	"PUT /api/v1/vms/{cluster}/{vmid}/disks/{diskKey}/resize": `{"sizeGb":20}`,
	"PATCH /api/v1/vms/{cluster}/{vmid}/cdrom":                `{"action":"eject"}`,
	"PUT /api/v1/vms/{cluster}/{vmid}/private-network":        `{"attached":true}`,
	"PUT /api/v1/vms/{cluster}/{vmid}/network":                `{"interfaces":[]}`,
	"PUT /api/v1/vms/{cluster}/{vmid}/cloudinit":              `{"user":"demo","sshKeys":[]}`,
	"PUT /api/v1/vms/{cluster}/{vmid}/hardware":               `{"sockets":2}`,
	"POST /api/v1/vms/{cluster}/{vmid}/serial":                `{"enabled":true}`,
	"POST /api/v1/vms/{cluster}/{vmid}/snapshots":             `{"name":"x"}`,
	"PUT /api/v1/vms/{cluster}/{vmid}/snapshot-schedule":      `{"frequency":"daily","retain":2}`,
}

// idorNonForbiddenRoutes are per-VM routes where a request without the
// required pre-conditions (WebSocket ticket, etc.) does not return 403 from
// Resolve(). They are still rejected with a non-2xx status, so the test keeps
// the contract that Bob cannot access Alice's VM.
var idorNonForbiddenRoutes = map[string]string{
	"GET /api/v1/vms/{cluster}/{vmid}/console/websocket": "websocket requires a pre-issued ticket",
	"GET /api/v1/vms/{cluster}/{vmid}/serial/websocket":  "websocket requires a pre-issued ticket",
}

//nolint:paralleltest // serial: shared fake cluster and router fixtures
func TestIDORContract_PerVMRoutes(t *testing.T) {
	routes := extractRoutePatterns(t)
	mux, authHandler := newAuthzContractRouter(t)
	bobSession, bobCSRF := loginCSRF(t, authHandler, `{"username":"bob","password":"pvmss-bob"}`)

	for _, r := range routes {
		if !strings.HasPrefix(r.Path, "/api/v1/vms/{cluster}/{vmid}") {
			continue
		}

		t.Run(r.Pattern, func(t *testing.T) {
			runIDORContractCase(t, mux, r, bobSession, bobCSRF)
		})
	}
}

// runIDORContractCase verifies one per-VM route rejects a non-owner session.
// Extracted from TestIDORContract_PerVMRoutes to keep cognitive complexity
// below go:S3776.
func runIDORContractCase(t *testing.T, mux http.Handler, r extractedRoute, bobSession, bobCSRF *http.Cookie) {
	t.Helper()

	path := fillPath(r.Path)
	body := vmRequestBodies[r.Pattern]

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}

	req := httptest.NewRequest(r.Method, path, bodyReader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	if r.Pattern == "GET /api/v1/vms/{cluster}/{vmid}/metrics/history" {
		req.URL.RawQuery = "range=hour"
	}

	req.AddCookie(bobSession)

	if r.Method != http.MethodGet {
		req.AddCookie(bobCSRF)
		req.Header.Set("X-CSRF-Token", bobCSRF.Value)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if reason, ok := idorNonForbiddenRoutes[r.Pattern]; ok {
		if rec.Code == http.StatusOK || rec.Code >= http.StatusInternalServerError {
			t.Fatalf("%s %s: status = %d, want any non-2xx, non-5xx (exemption: %s)", r.Method, path, rec.Code, reason)
		}

		return
	}

	if rec.Code != http.StatusForbidden {
		t.Fatalf("%s %s: status = %d, want 403 (IDOR)", r.Method, path, rec.Code)
	}
}

type consoleRelayStub struct{ *clustertest.Cluster }

func (consoleRelayStub) GetVNCTicket(_ context.Context, _ string, _ int, _ string) (cluster.ConsoleProxyTicket, error) {
	return cluster.ConsoleProxyTicket{}, errors.New("stub")
}

func (consoleRelayStub) RelayConsole(_ context.Context, _ string, _ int, _ cluster.ConsoleProxyTicket, _ io.ReadWriteCloser) error {
	return errors.New("stub")
}

type terminalRelayStub struct{ *clustertest.Cluster }

func (terminalRelayStub) GetTermProxy(_ context.Context, _ string, _ int, _ string) (cluster.ConsoleProxyTicket, error) {
	return cluster.ConsoleProxyTicket{}, errors.New("stub")
}

func (terminalRelayStub) RelaySerial(_ context.Context, _ string, _ int, _ cluster.ConsoleProxyTicket, _ io.ReadWriteCloser) error {
	return errors.New("stub")
}

func newAuthzContractRouter(t *testing.T) (http.Handler, *httpapi.Auth) {
	t.Helper()

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	projection := buildProjectionWithIndex(t, snap, time.Now())
	authHandler := newAuthHandler(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	st := newAdminStore(t)

	worker := inventory.NewWorker(clustertest.For(t), projection, time.Hour, logger)
	refresher := inventory.NewRefresher(worker, 5*time.Second)

	policyService := policyWithStaticProjection(st, projection, nil)

	health := httpapi.NewHealth(authzFakePinger{}, logger, nil, 60*time.Second)
	clusterNodes := httpapi.NewClusterNodesWithRegistry(projectionRegistry(projection), newAuthHandler(t), logger)
	clusterRefresh := httpapi.NewClusterRefreshWithRegistry(refreshRegistryFor(projection, refresher), nil, newAuthHandler(t), logger)
	vms := httpapi.NewVMsWithRegistry(projectionRegistry(projection), authHandler, 100, -1, logger, nil, nil)
	vmDetail := httpapi.NewVMDetailWithRegistry(httpapi.VMDetailDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Store: st, Refreshers: fixedRefresher{worker}, Log: logger}, policyService)
	vmCloudInit := httpapi.NewVMCloudInit(httpapi.VMCloudInitDeps{
		Source:  projectionRegistry(projection),
		Auth:    authHandler,
		Clients: singleClientProvider(clustertest.For(t)),
		Audit:   st,
		Log:     logger,
	})
	vmBulk := httpapi.NewVMBulkWithRegistry(httpapi.VMBulkRegistryDeps{Registry: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Store: st, Refreshers: fixedRefresher{worker}, Log: logger})
	vmStatusBatch := httpapi.NewVMStatusBatch(httpapi.VMStatusBatchDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Log: logger})
	vmCreate := httpapi.NewVMCreateWithRegistry(authHandler, st, singleClientProvider(clustertest.For(t)), logger, policyService)
	vmCreate.SetInventorySource(projectionRegistry(projection))
	vmConsole := httpapi.NewVMConsole(httpapi.VMConsoleDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(consoleRelayStub{clustertest.For(t)}), Tickets: vm.NewConsoleTicketStore(), Store: st, Log: logger})
	vmSerial := httpapi.NewVMSerialConsole(httpapi.VMConsoleDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(terminalRelayStub{clustertest.For(t)}), Tickets: vm.NewConsoleTicketStore(), Store: st, Log: logger})
	vmSnapshots := httpapi.NewVMSnapshotsWithRegistry(httpapi.VMSnapshotsRegistryDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Store: st, Policy: policyService, Log: logger})
	vmMetrics := httpapi.NewVMMetricsWithRegistry(projectionRegistry(projection), authHandler, singleClientProvider(clustertest.For(t)), st, logger)

	adminCatalog := httpapi.NewAdminCatalogWithRegistry(authHandler, st, singleClientProvider(clustertest.For(t)), projectionRegistry(projection), logger)
	adminPolicy := httpapi.NewAdminPolicyWithRegistry(authHandler, policyService, singleClientProvider(clustertest.For(t)), logger)
	adminPools := httpapi.NewAdminPoolsWithRegistry(httpapi.AdminPoolsRegistryDeps{
		Auth:    authHandler,
		Clients: singleClientProvider(clustertest.For(t)),
		Source:  projectionRegistry(projection),
		Audit:   st,
		Store:   st,
		Policy:  policyService,
		Log:     logger,
	})
	adminOps := httpapi.NewAdminOps(authHandler, st, projection, "0.4.0-test", logger)
	adminOps.SetLogLevel(new(slog.LevelVar), slog.LevelInfo)

	adminClusters := httpapi.NewAdminClusters(authHandler, st, nil, nil, logger)
	docs := httpapi.NewDocsAPIHandler(authHandler, st, logger)
	adminDocs := httpapi.NewAdminDocs(authHandler, st, docs, logger)
	adminMigration := httpapi.NewAdminMigrationWithRegistry(httpapi.AdminMigrationRegistryDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Store: st, Log: logger})
	adminAccounts := httpapi.NewAdminAccounts(authHandler, st, 5, logger)
	adminRecovery := httpapi.NewAdminRecovery(httpapi.AdminRecoveryDeps{Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Source: projectionRegistry(projection), Store: st, Log: logger})
	quotaRequests := httpapi.NewQuotaRequests(authHandler, policyService, st, logger)

	mux := httpapi.NewRouter(httpapi.RouterConfig{
		RateLimitMax:     1000, // one session calls every admin route
		Health:           health,
		ClusterNodes:     clusterNodes,
		ClusterRefresh:   clusterRefresh,
		VMs:              vms,
		VMDetail:         vmDetail,
		VMBulk:           vmBulk,
		VMStatusBatch:    vmStatusBatch,
		VMCloudInit:      vmCloudInit,
		VMCreate:         vmCreate,
		VMConsole:        vmConsole,
		VMSerialConsole:  vmSerial,
		VMSnapshots:      vmSnapshots,
		VMMetrics:        vmMetrics,
		Auth:             authHandler,
		AdminCatalog:     adminCatalog,
		AdminPolicy:      adminPolicy,
		AdminPools:       adminPools,
		AdminOps:         adminOps,
		AdminClusters:    adminClusters,
		AdminDocs:        adminDocs,
		Announcements:    httpapi.NewAnnouncements(authHandler, st, logger),
		AdminMigration:   adminMigration,
		AdminAccounts:    adminAccounts,
		AdminRecovery:    adminRecovery,
		QuotaRequests:    quotaRequests,
		Notifications:    httpapi.NewAdminNotifications(authHandler, st, nil, logger),
		Log:              logger,
		Store:            st,
		TrustedProxyHops: 0,
	})

	return mux, authHandler
}

// authzFakePinger satisfies httpapi.Pinger for the health check.
type authzFakePinger struct{}

func (authzFakePinger) Ping(_ context.Context) error { return nil }
