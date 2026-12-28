package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"strings"
	"testing"
	"time"
)

const maintenanceCode = `"code":"maintenance"`

func startMaintenance(t *testing.T, st *store.Store) store.Announcement {
	t.Helper()

	row, err := st.CreateAnnouncement(t.Context(), store.Announcement{Message: "Upgrading Proxmox", Severity: "warning", Enabled: true, BlocksAccess: true})
	if err != nil {
		t.Fatal(err)
	}

	return row
}

// openRoutes are the only API routes a blocked person may reach. A route added
// later is blocked until it is listed here and in openDuringMaintenance.
func openRoutes() map[string]bool {
	open := map[string]bool{"GET /health": true}

	for route := range strings.SplitSeq(`GET /api/v1/announcements
GET /api/v1/public/version
GET /api/v1/auth/clusters
GET /api/v1/auth/realms
POST /api/v1/auth/login
POST /api/v1/auth/admin-login
POST /api/v1/auth/totp/enroll
GET /api/v1/auth/oidc/start
GET /api/v1/auth/oidc/callback
POST /api/v1/auth/logout
GET /api/v1/setup
POST /api/v1/setup/admin
POST /api/v1/client-errors
POST /api/v1/traces`, "\n") {
		open[route] = true
	}

	return open
}

// TestMaintenance_RouteMatrix drives every registered route as every kind of
// caller while a maintenance runs.
func TestMaintenance_RouteMatrix(t *testing.T) {
	t.Parallel()

	_, st := newAuthHandlerWithStore(t)

	// In-memory sessions: this checks the guard, not the sign-out.
	sessions, err := auth.NewSessionManager(newSessionRepository(), testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	router, patterns := httpapi.RoleProbe(httpapi.NewAuthWithRegistry(nil, st, sessions, "", slog.Default()))
	open := openRoutes()

	startMaintenance(t, st)

	for _, caller := range []struct {
		name     string
		identity *auth.Identity
		blocked  bool
	}{
		{caseAnonymous, nil, true},
		{"pool user", &auth.Identity{Username: "alice@pve", Provider: auth.ProviderPVE}, true},
		{"sso user", &auth.Identity{Username: "carol@idp", Provider: auth.ProviderOIDC}, true},
		{"proxmox admin", &auth.Identity{Username: "root@pam", Provider: auth.ProviderPVE, IsAdmin: true}, false},
		{"bootstrap", &auth.Identity{Username: testBootstrapUsername, Provider: auth.ProviderBootstrap, IsAdmin: true}, false},
		{"local admin", &auth.Identity{Username: testBootstrapUsername, Provider: auth.ProviderLocal, IsAdmin: true, Role: auth.RoleAdmin}, false},
		{"operator", &auth.Identity{Username: "op", Provider: auth.ProviderLocal, IsAdmin: true, Role: auth.RoleOperator}, false},
		{"auditor", &auth.Identity{Username: "audit", Provider: auth.ProviderLocal, IsAdmin: true, Role: auth.RoleAuditor}, false},
	} {
		login := httptest.NewRecorder()
		if caller.identity != nil {
			if err := sessions.SetCookie(t.Context(), login, *caller.identity); err != nil {
				t.Fatal(err)
			}
		}

		for _, pattern := range patterns {
			anonymousMe := caller.identity == nil && pattern == "GET /api/v1/auth/me"
			assertRouteBlocked(t, router, caller.name, pattern, login.Result().Cookies(), caller.blocked && !open[pattern] && !anonymousMe)
		}
	}
}

// assertRouteBlocked also checks the logged route, which the refusal must keep.
func assertRouteBlocked(t *testing.T, router http.Handler, caller, pattern string, cookies []*http.Cookie, want bool) {
	t.Helper()

	method, path, _ := strings.Cut(pattern, " ")

	req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if got := rec.Code == http.StatusServiceUnavailable; got != want || (want && !strings.Contains(rec.Body.String(), maintenanceCode)) {
		t.Errorf("%s %s: got %d %s, want blocked %v", caller, pattern, rec.Code, rec.Body.String(), want)
	}

	if req.Pattern != pattern {
		t.Errorf("%s %s: logged route %q", caller, pattern, req.Pattern)
	}
}

func maintenanceRouter(t *testing.T, handler *httpapi.Auth, st *store.Store) http.Handler {
	t.Helper()

	log := slog.New(slog.DiscardHandler)

	return httpapi.NewRouter(httpapi.RouterConfig{
		Health: httpapi.NewHealth(st, log, nil, time.Minute), Auth: handler, Log: log, Store: st,
		Announcements: httpapi.NewAnnouncements(handler, st, log),
	})
}

func call(t *testing.T, router http.Handler, method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	for _, cookie := range cookies {
		req.AddCookie(cookie)

		if cookie.Name == auth.CSRFCookieName {
			req.Header.Set("X-CSRF-Token", cookie.Value)
		}
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

//nolint:paralleltest // serial: shared fake identities
func TestMaintenance_SignIn(t *testing.T) {
	const (
		login = "/api/v1/auth/login"
		admin = "/api/v1/auth/admin-login"
	)

	handler, st := newAuthHandlerWithStore(t)
	router := maintenanceRouter(t, handler, st)

	startMaintenance(t, st)

	for _, tc := range []struct {
		name, path, body, want string
		status                 int
	}{
		{"pool user", login, `{"username":"alice","password":"pvmss-alice"}`, maintenanceCode, http.StatusServiceUnavailable},
		{"wrong password", login, `{"username":"alice","password":"nope"}`, "invalid_credentials", http.StatusUnauthorized},
		{"proxmox admin", login, `{"username":"admin","password":"` + pvemock.PasswordAdmin + `"}`, `"isAdmin":true`, http.StatusOK},
		{"bootstrap admin", admin, `{"password":"pvmss-local-admin"}`, `"isAdmin":true`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := call(t, router, http.MethodPost, tc.path, tc.body, nil)
			if res.Code != tc.status || !strings.Contains(res.Body.String(), tc.want) {
				t.Fatalf("got %d %s, want %d %s", res.Code, res.Body.String(), tc.status, tc.want)
			}

			if signedIn := findCookie(res, auth.SessionCookieName) != nil; signedIn != (tc.status == http.StatusOK) {
				t.Fatalf("session cookie set = %v", signedIn)
			}
		})
	}

	if res := call(t, router, http.MethodGet, "/health", "", nil); res.Code != http.StatusOK {
		t.Fatalf("health = %d %s", res.Code, res.Body.String())
	}
}

// Enrollment writes to Proxmox without a session, so it needs its own check.
//
//nolint:paralleltest // serial: shared fake identities
func TestMaintenance_BlocksTOTPEnrollment(t *testing.T) {
	handler, st := newAuthHandlerWithStore(t)
	if err := st.SetClusterTOTP(t.Context(), auditTestCluster, true); err != nil {
		t.Fatal(err)
	}

	startMaintenance(t, st)

	const secret = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

	enroll := func(user, password string) *httptest.ResponseRecorder {
		return serveJSON(handler.EnrollTOTP, "/api/v1/auth/totp/enroll", `{"username":"`+user+`","password":"`+password+`","secret":"`+secret+`","code":"`+clustertest.TOTPCode(t, secret)+`"}`)
	}

	if res := enroll("alice", "pvmss-alice"); res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), maintenanceCode) {
		t.Fatalf("user enrollment = %d %s", res.Code, res.Body.String())
	}

	if res := enroll("admin", pvemock.PasswordAdmin); strings.Contains(res.Body.String(), maintenanceCode) {
		t.Fatalf("administrator enrollment blocked: %d %s", res.Code, res.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake identities
func TestMaintenance_SSO(t *testing.T) {
	for user, blocked := range map[string]bool{pvemock.UserAlice: true, pvemock.UserAdmin: false} {
		t.Run(user, func(t *testing.T) {
			data := pvemock.Demo()
			data.OpenIDUser = user
			clustertest.NewWith(t, data)

			handler, st := newAuthHandlerWithStore(t)
			if err := st.SetClusterOIDCRealm(t.Context(), auditTestCluster, "zitadel"); err != nil {
				t.Fatal(err)
			}

			openRealms(t, st, auditTestCluster, "zitadel")
			startMaintenance(t, st)

			start := oidcStart(handler, "cluster="+auditTestCluster+"&next=%2Fvms%2F42")
			callback := oidcCallback(handler, start.Header().Get("Location"), start.Result().Cookies())

			want := "/vms/42"
			if blocked {
				want = "/"
			}

			signedIn := findCookie(callback, auth.SessionCookieName) != nil
			if callback.Code != http.StatusFound || callback.Header().Get("Location") != want || signedIn == blocked {
				t.Fatalf("callback = %d -> %q, signed in %v", callback.Code, callback.Header().Get("Location"), signedIn)
			}
		})
	}
}

// The session outlives the start here, so only the maintenance check can end
// the stream. Consoles share the same watcher.
//
//nolint:paralleltest // serial: shared fake fixtures
func TestMaintenance_ClosesOpenStreams(t *testing.T) {
	clustertest.New(t)

	snapshot, err := clustertest.For(t).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	index := inventory.BuildIndex(snapshot)
	index.RefreshedAt = time.Now()

	handler, st := newAuthHandlerWithStore(t)
	cookie := aliceCookie(t, handler)
	metrics := httpapi.NewVMMetricsWithRegistry(projectionRegistry(inventory.NewProjectionFromIndex(&index)), handler, singleClientProvider(clustertest.For(t)), st, slog.New(slog.DiscardHandler)).WithSessionCheckInterval(sessionWatchTestInterval)

	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/vms/{cluster}/{vmid}/metrics/stream", metrics)

	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/vms/default/100/metrics/stream", nil)
	if err != nil {
		t.Fatal(err)
	}

	req.AddCookie(cookie)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream = %d", resp.StatusCode)
	}

	startMaintenance(t, st)

	_, _ = io.Copy(io.Discard, resp.Body)

	if ctx.Err() != nil {
		t.Fatal("stream still open 10s after the maintenance started")
	}
}

//nolint:paralleltest // serial: shared fake identities
func TestMaintenance_DisabledByEnvironment(t *testing.T) {
	handler, st := newAuthHandlerWithStore(t)
	handler.DisableMaintenanceBlock(true)

	router := maintenanceRouter(t, handler, st)

	startMaintenance(t, st)

	user := call(t, router, http.MethodPost, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`, nil)
	if user.Code != http.StatusOK {
		t.Fatalf("login = %d %s", user.Code, user.Body.String())
	}

	if res := call(t, router, http.MethodGet, "/api/v1/announcements", "", user.Result().Cookies()); !strings.Contains(res.Body.String(), `"maintenance":null`) {
		t.Fatalf("user sees %s", res.Body.String())
	}

	admin := call(t, router, http.MethodPost, "/api/v1/auth/admin-login", `{"password":"pvmss-local-admin"}`, nil)
	if res := call(t, router, http.MethodGet, "/api/v1/announcements", "", admin.Result().Cookies()); !strings.Contains(res.Body.String(), `"overridden":true`) {
		t.Fatalf("administrator sees %s", res.Body.String())
	}
}

// An unreadable state must not open PVMSS to users, nor lock administrators out.
//
//nolint:paralleltest // serial: closes the store
func TestMaintenance_UnreadableStateFailsClosed(t *testing.T) {
	_, st := newAuthHandlerWithStore(t)

	sessions, err := auth.NewSessionManager(newSessionRepository(), testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	router, _ := httpapi.RoleProbe(httpapi.NewAuthWithRegistry(nil, st, sessions, "", slog.Default()))
	_ = st.Close()

	for isAdmin, want := range map[bool]int{false: http.StatusInternalServerError, true: http.StatusNoContent} {
		login := httptest.NewRecorder()
		if err := sessions.SetCookie(t.Context(), login, auth.Identity{Username: "x@pve", Provider: auth.ProviderPVE, IsAdmin: isAdmin}); err != nil {
			t.Fatal(err)
		}

		if res := call(t, router, http.MethodGet, "/api/v1/vms", "", login.Result().Cookies()); res.Code != want {
			t.Errorf("admin %v = %d, want %d", isAdmin, res.Code, want)
		}
	}
}
