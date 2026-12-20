//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_LoginPVE_StoresSession(t *testing.T) {
	handler := newAuthHandler(t)

	response := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	if len(response.Result().Cookies()) != 2 {
		t.Fatal("expected session and csrf cookies")
	}

	var got auth.Identity
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if got != (auth.Identity{Username: cluster.FakeUserAlice, DisplayName: "alice", Pool: cluster.FakePoolAlice, Provider: auth.ProviderPVE, Cluster: auditTestCluster, ClusterDisplayName: auditTestCluster}) {
		t.Fatalf("identity = %+v", got)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_AdminLogin_StoresAdminSession(t *testing.T) {
	handler := newAuthHandler(t)

	response := serveJSON(handler.AdminLogin, "/api/v1/auth/admin-login", `{"password":"pvmss-local-admin"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	var got auth.Identity
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if got != (auth.Identity{Username: testBootstrapUsername, DisplayName: testBootstrapUsername, IsAdmin: true, Provider: auth.ProviderBootstrap, IsOwner: true}) {
		t.Fatalf("identity = %+v", got)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_AdminLogin_MixedCaseBootstrapName(t *testing.T) {
	handler := newAuthHandler(t)

	response := serveJSON(handler.AdminLogin, "/api/v1/auth/admin-login", `{"username":" Admin ","password":"pvmss-local-admin"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	var got auth.Identity
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}

	if got.Username != testBootstrapUsername || got.Provider != auth.ProviderBootstrap {
		t.Errorf("unexpected administrator identity: %q, %q", got.Username, got.Provider)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_Me_RefreshesClusterDisplayName(t *testing.T) {
	handler, st := newAuthHandlerWithStore(t)

	login := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d: %s", login.Code, http.StatusOK, login.Body.String())
	}

	// The fake seed should already have set a display name, but simulate an
	// old session by clearing it and then updating the row after login.
	ctx := context.Background()
	if err := st.SetClusterDisplayName(ctx, auditTestCluster, ""); err != nil {
		t.Fatalf("clear DisplayName: %v", err)
	}

	cookie := login.Result().Cookies()[0]
	meRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	meRequest.AddCookie(cookie)

	me := httptest.NewRecorder()
	handler.Me(me, meRequest)

	if me.Code != http.StatusOK {
		t.Fatalf("me status = %d, want %d: %s", me.Code, http.StatusOK, me.Body.String())
	}

	var identity auth.Identity
	if err := json.Unmarshal(me.Body.Bytes(), &identity); err != nil {
		t.Fatalf("decode me: %v", err)
	}

	if identity.ClusterDisplayName == auditTestCluster {
		t.Fatalf("ClusterDisplayName still %q, should be refreshed from empty row fallback", identity.ClusterDisplayName)
	}

	// Now update the row with a custom display name and verify the same
	// session sees it on the next /me call, without re-login.
	if err := st.SetClusterDisplayName(ctx, auditTestCluster, "Prod PVE"); err != nil {
		t.Fatalf("SetClusterDisplayName: %v", err)
	}

	meAgainRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	meAgainRequest.AddCookie(cookie)

	meAgain := httptest.NewRecorder()
	handler.Me(meAgain, meAgainRequest)

	var refreshed auth.Identity
	if err := json.Unmarshal(meAgain.Body.Bytes(), &refreshed); err != nil {
		t.Fatalf("decode me again: %v", err)
	}

	if refreshed.ClusterDisplayName != "Prod PVE" {
		t.Fatalf("ClusterDisplayName = %q, want %q", refreshed.ClusterDisplayName, "Prod PVE")
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_MeAndLogout_RequireAndClearSession(t *testing.T) {
	handler := newAuthHandler(t)
	login := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	cookie := login.Result().Cookies()[0]
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.AddCookie(cookie)

	me := httptest.NewRecorder()
	handler.Me(me, request)

	if me.Code != http.StatusOK {
		t.Fatalf("me status = %d, want %d", me.Code, http.StatusOK)
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	logoutRequest.AddCookie(cookie)

	logout := httptest.NewRecorder()
	handler.Logout(logout, logoutRequest)

	if logout.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want %d", logout.Code, http.StatusNoContent)
	}

	if got := logout.Result().Cookies()[0].MaxAge; got != -1 {
		t.Fatalf("logout cookie MaxAge = %d, want -1", got)
	}
}

// Regresses the original stateless signed-cookie session, which stayed
// valid after logout until its embedded expiry. The session must now be
// revoked server-side, so replaying the exact same cookie after logout fails.
//
//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_Logout_RevokesSessionServerSide(t *testing.T) {
	handler := newAuthHandler(t)
	login := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	cookie := login.Result().Cookies()[0]

	logoutRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	logoutRequest.AddCookie(cookie)
	handler.Logout(httptest.NewRecorder(), logoutRequest)

	replay := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	replay.AddCookie(cookie)

	if _, err := handler.Principal(replay); err == nil {
		t.Fatal("expected revoked session cookie to be rejected on replay")
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_ChangePassword_AllowsLoginWithNewPasswordOnly(t *testing.T) {
	handler := newAuthHandler(t)
	login := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	cookie := login.Result().Cookies()[0]

	change := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password", strings.NewReader(`{"oldPassword":"pvmss-alice","newPassword":"new-alice-password"}`))
	change.AddCookie(cookie)

	changeResponse := httptest.NewRecorder()
	handler.ChangePassword(changeResponse, change)

	if changeResponse.Code != http.StatusNoContent {
		t.Fatalf("change status = %d, want %d", changeResponse.Code, http.StatusNoContent)
	}

	t.Cleanup(func() {
		restore := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password", strings.NewReader(`{"oldPassword":"new-alice-password","newPassword":"pvmss-alice"}`))
		restore.AddCookie(cookie)
		handler.ChangePassword(httptest.NewRecorder(), restore)
	})

	oldPassword := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	if oldPassword.Code != http.StatusUnauthorized {
		t.Fatalf("old password status = %d, want %d", oldPassword.Code, http.StatusUnauthorized)
	}

	newPassword := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"new-alice-password"}`)
	if newPassword.Code != http.StatusOK {
		t.Fatalf("new password status = %d, want %d", newPassword.Code, http.StatusOK)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_ChangePassword_RejectsShortPassword(t *testing.T) {
	handler := newAuthHandler(t)
	login := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	cookie := login.Result().Cookies()[0]

	change := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password", strings.NewReader(`{"oldPassword":"pvmss-alice","newPassword":"short"}`))
	change.AddCookie(cookie)

	changeResponse := httptest.NewRecorder()
	handler.ChangePassword(changeResponse, change)

	if changeResponse.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", changeResponse.Code, http.StatusBadRequest)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_LoginRejectsInvalidCredentials(t *testing.T) {
	handler := newAuthHandler(t)

	response := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"wrong"}`)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}

	if strings.Contains(response.Body.String(), "wrong") {
		t.Fatalf("response leaks credential detail: %s", response.Body.String())
	}
}

func newAuthHandler(t *testing.T) *httpapi.Auth {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte("pvmss-local-admin"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	sessions, err := auth.NewSessionManager(newSessionRepository(), "a-session-secret-with-at-least-thirty-two-bytes", false)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	return httpapi.NewAuthWithRegistry(singleClientProvider(cluster.Fake{}), nil, sessions, string(hash), logger)
}

func newAuthHandlerWithStore(t *testing.T) (*httpapi.Auth, *store.Store) {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "auth.db")
	cfg := config.Configuration{DBPath: dbPath, SessionSecret: "a-session-secret-with-at-least-thirty-two-bytes", ClusterSource: cluster.SourceFake}

	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	if err := st.SeedDemoAssignments(t.Context()); err != nil {
		t.Fatalf("seed demo assignments: %v", err)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte("pvmss-local-admin"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	sessions, err := auth.NewSessionManager(st, "a-session-secret-with-at-least-thirty-two-bytes", false)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))

	registry, err := cluster.NewRegistry("fake", []store.ClusterRow{{Name: auditTestCluster}})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return httpapi.NewAuthWithRegistry(registry, st, sessions, string(hash), logger), st
}

func serveJSON(handler http.HandlerFunc, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	handler(response, request)

	return response
}

type testWriter struct {
	t *testing.T
}

func (w testWriter) Write(bytes []byte) (int, error) {
	w.t.Log(string(bytes))
	return len(bytes), nil
}

type authTestFreshness struct {
	clusters []httpapi.ClusterFreshness
}

func (f authTestFreshness) Clusters() []httpapi.ClusterFreshness { return f.clusters }
func (authTestFreshness) DemoMode() bool                         { return false }

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_Login_RejectedWhenClusterUnavailable(t *testing.T) {
	handler, _ := newAuthHandlerWithStore(t)
	handler.SetClusterFreshnessChecker(authTestFreshness{
		clusters: []httpapi.ClusterFreshness{{Name: auditTestCluster, RefreshedAt: time.Now().Add(-2 * time.Hour)}},
	}, time.Minute)

	rec := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice","cluster":"default"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}

	code, _ := authErrorResponse(t, rec)
	if code != "cluster_unavailable" {
		t.Errorf("code = %q, want cluster_unavailable", code)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_Login_AllowedWhenClusterFresh(t *testing.T) {
	handler, _ := newAuthHandlerWithStore(t)
	handler.SetClusterFreshnessChecker(authTestFreshness{
		clusters: []httpapi.ClusterFreshness{{Name: auditTestCluster, RefreshedAt: time.Now()}},
	}, time.Minute)

	rec := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice","cluster":"default"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_AdminLogin_AllowedWhenClusterUnavailable(t *testing.T) {
	handler, _ := newAuthHandlerWithStore(t)
	handler.SetClusterFreshnessChecker(authTestFreshness{
		clusters: []httpapi.ClusterFreshness{{Name: auditTestCluster, RefreshedAt: time.Time{}}},
	}, time.Minute)

	rec := serveJSON(handler.AdminLogin, "/api/v1/auth/admin-login", `{"password":"pvmss-local-admin"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_LoginPVE_PerAccountThrottle(t *testing.T) {
	handler := newAuthHandler(t)
	bad := `{"username":"alice","password":"wrong"}`

	// maxPVELoginFailures wrong-password attempts answer plain 401s; the
	// account itself is throttled from the next attempt, independently of
	// the client IP doing the guessing.
	for i := range 5 {
		response := serveJSON(handler.Login, "/api/v1/auth/login", bad)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d status = %d, want 401", i+1, response.Code)
		}
	}

	response := serveJSON(handler.Login, "/api/v1/auth/login", bad)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("throttled status = %d, want 429", response.Code)
	}

	response = serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"bob","password":"wrong"}`)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("bob status = %d, want 401", response.Code)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_LoginPVE_SuccessClearsFailureWindow(t *testing.T) {
	handler := newAuthHandler(t)
	bad := `{"username":"alice","password":"wrong"}`

	for i := range 4 {
		response := serveJSON(handler.Login, "/api/v1/auth/login", bad)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d status = %d, want 401", i+1, response.Code)
		}
	}

	response := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200", response.Code)
	}

	// Without the success reset the window would hold 4 + 5 failures and
	// throttle before the last attempts; each must stay a plain 401.
	for i := range 5 {
		response := serveJSON(handler.Login, "/api/v1/auth/login", bad)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("post-reset failure %d status = %d, want 401", i+1, response.Code)
		}
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_LoginPVE_DisabledUserGetsNoSession(t *testing.T) {
	handler, st := newAuthHandlerWithStore(t)

	if err := st.SetUserDisabled(context.Background(), auditTestCluster, cluster.FakeUserAlice, true, "admin"); err != nil {
		t.Fatalf("SetUserDisabled: %v", err)
	}

	response := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusForbidden, response.Body.String())
	}

	if !strings.Contains(response.Body.String(), `"account_disabled"`) {
		t.Fatalf("body = %s, want code account_disabled", response.Body.String())
	}

	if len(response.Result().Cookies()) != 0 {
		t.Fatal("a disabled user must not receive a session cookie")
	}

	// A wrong password must not reveal the disabled state.
	wrong := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"alice","password":"nope"}`)
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want %d", wrong.Code, http.StatusUnauthorized)
	}
}

//nolint:paralleltest // serial: shared fake auth and session fixtures
func TestAuth_AdminLoginSuccessClearsPriorFailures(t *testing.T) {
	handler := newAuthHandler(t)

	const path = "/api/v1/auth/admin-login"

	for range 2 {
		for range 3 {
			if got := serveJSON(handler.AdminLogin, path, `{"password":"typo"}`).Code; got != http.StatusUnauthorized {
				t.Fatalf("typo status = %d, want 401", got)
			}
		}

		if got := serveJSON(handler.AdminLogin, path, `{"password":"pvmss-local-admin"}`).Code; got != http.StatusOK {
			t.Fatalf("successful login status = %d, want 200", got)
		}
	}
}

func TestTOTPLogin(t *testing.T) {
	t.Parallel()

	sessions, err := auth.NewSessionManager(newSessionRepository(), "a-session-secret-with-at-least-thirty-two-bytes", false)
	if err != nil {
		t.Fatal(err)
	}

	_, st := newAuthHandlerWithStore(t)
	if err := st.SetClusterTOTP(t.Context(), auditTestCluster, true); err != nil {
		t.Fatal(err)
	}

	h := httpapi.NewAuthWithRegistry(singleClientProvider(cluster.Fake{TOTPCode: "123456"}), st, sessions, "", slog.Default())
	login := func(body string, status int) string {
		t.Helper()

		res := serveJSON(h.Login, "/api/v1/auth/login", body)
		if res.Code != status || (status != 200 && len(res.Result().Cookies()) != 0) {
			t.Fatalf("login: %d %s", res.Code, res.Body.String())
		}

		if status != 202 {
			return ""
		}

		var result struct {
			ChallengeID string `json:"challengeId"`
		}
		if json.Unmarshal(res.Body.Bytes(), &result) != nil || result.ChallengeID == "" {
			t.Fatal("missing challenge")
		}

		return result.ChallengeID
	}

	const start = `{"username":"alice","password":"pvmss-alice"}`

	id := login(start, 202)
	next := login(`{"challengeId":"`+id+`","code":"000000"}`, 202)
	login(`{"challengeId":"`+id+`","code":"123456"}`, 401)
	login(`{"challengeId":"`+next+`","code":"123456"}`, 200)
	login(`{"challengeId":"`+next+`","code":"123456"}`, 401)
	id = login(start, 202)
	login(`{"challengeId":"`+id+`","cancel":true}`, 204)
	login(`{"challengeId":"`+id+`","code":"123456"}`, 401)

	entries, err := st.QueryAudit(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	var events []string

	for _, entry := range entries {
		if strings.HasPrefix(entry.Action, "auth.totp_") {
			events = append(events, entry.Action)
		}
	}

	if strings.Join(events, ",") != "auth.totp_failed,auth.totp_verified" {
		t.Fatalf("unexpected TOTP audit events %v", events)
	}

	assertTOTPPasswordChange(t, h, login(start, 202))
}

func assertTOTPPasswordChange(t *testing.T, h *httpapi.Auth, id string) {
	t.Helper()

	signedIn := serveJSON(h.Login, "/api/v1/auth/login", `{"challengeId":"`+id+`","code":"123456"}`)
	change := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password", strings.NewReader(`{"oldPassword":"pvmss-alice","newPassword":"new-alice-password"}`))
	change.AddCookie(signedIn.Result().Cookies()[0])

	changed := httptest.NewRecorder()
	h.ChangePassword(changed, change)

	if changed.Code != http.StatusBadRequest || !strings.Contains(changed.Body.String(), "password_change_blocked") {
		t.Fatalf("password change: %d %s", changed.Code, changed.Body.String())
	}
}

func TestRequireTOTP(t *testing.T) {
	t.Parallel()

	handler, st := newAuthHandlerWithStore(t)
	if err := st.SetClusterTOTP(t.Context(), auditTestCluster, true); err != nil {
		t.Fatal(err)
	}

	const body = `{"username":"alice","password":"pvmss-alice"}`

	res := serveJSON(handler.Login, "/api/v1/auth/login", body)
	if res.Code != 401 || !strings.Contains(res.Body.String(), "totp_required") || len(res.Result().Cookies()) != 0 {
		t.Fatal(res.Body.String())
	}

	if err := st.SetClusterTOTP(t.Context(), auditTestCluster, false); err != nil {
		t.Fatal(err)
	}

	if res = serveJSON(handler.Login, "/api/v1/auth/login", body); res.Code != 200 {
		t.Fatal(res.Body.String())
	}
}
