//nolint:paralleltest,noctx // serial: shared session repository fixture; test scaffolding needs no real context
package auth_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"testing"
)

const bootstrapSecret = "a-session-secret-with-at-least-thirty-two-bytes"

func bootstrapManager(t *testing.T, repository auth.SessionRepository, adminHash string) *auth.SessionManager {
	t.Helper()

	manager, err := auth.NewSessionManager(repository, bootstrapSecret, false)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}

	manager.BindBootstrapHash(adminHash)

	return manager
}

// issueBootstrap logs the bootstrap administrator in under manager and returns the session cookie.
func issueBootstrap(t *testing.T, manager *auth.SessionManager) *http.Cookie {
	t.Helper()

	recorder := httptest.NewRecorder()
	if err := manager.SetCookie(context.Background(), recorder, auth.Identity{Username: "admin", IsAdmin: true, Provider: auth.ProviderBootstrap, IsOwner: true}); err != nil {
		t.Fatalf("SetCookie: %v", err)
	}

	return recorder.Result().Cookies()[0]
}

// plainKey mirrors the plain (non-bootstrap) row key: HMAC-SHA256 over the raw token.
func plainKey(raw string) []byte {
	mac := hmac.New(sha256.New, []byte(bootstrapSecret))
	_, _ = mac.Write([]byte(raw))

	return mac.Sum(nil)
}

func requestWith(cookie *http.Cookie) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(cookie)

	return request
}

func TestBootstrapSession_UnchangedHashAccepted(t *testing.T) {
	repository := newSessionRepository()
	cookie := issueBootstrap(t, bootstrapManager(t, repository, "$2y$10$hashA"))

	restarted := bootstrapManager(t, repository, "$2y$10$hashA")

	got, err := restarted.Resolve(context.Background(), requestWith(cookie))
	if err != nil {
		t.Fatalf("Resolve after restart with unchanged hash: %v", err)
	}

	if !got.Owner() {
		t.Fatalf("identity = %+v, want bootstrap owner", got)
	}
}

func TestBootstrapSession_RotatedHashRejected(t *testing.T) {
	repository := newSessionRepository()
	cookie := issueBootstrap(t, bootstrapManager(t, repository, "$2y$10$hashA"))

	rotated := bootstrapManager(t, repository, "$2y$10$hashB")

	if _, err := rotated.Resolve(context.Background(), requestWith(cookie)); err == nil {
		t.Fatal("Resolve with rotated hash = nil error, want rejection")
	}

	if err := rotated.CheckSession(context.Background(), cookie.Value); err == nil {
		t.Fatal("CheckSession with rotated hash = nil error, want rejection")
	}
}

func TestBootstrapSession_RemovedHashRejected(t *testing.T) {
	repository := newSessionRepository()
	cookie := issueBootstrap(t, bootstrapManager(t, repository, "$2y$10$hashA"))

	removed := bootstrapManager(t, repository, "")

	if _, err := removed.Resolve(context.Background(), requestWith(cookie)); err == nil {
		t.Fatal("Resolve with removed hash = nil error, want rejection")
	}
}

func TestBootstrapSession_PlainKeyedBootstrapRowRejected(t *testing.T) {
	repository := newSessionRepository()
	manager := bootstrapManager(t, repository, "$2y$10$hashA")

	// A row written under the plain key by an older build must not authenticate.
	raw := "legacy-bootstrap-token"

	legacy := auth.SessionRecord{
		Hash:      plainKey(raw),
		Identity:  auth.Identity{Username: "admin", IsAdmin: true, Provider: auth.ProviderBootstrap, IsOwner: true},
		CSRFToken: "csrf",
	}
	if err := repository.CreateSession(context.Background(), legacy); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	cookie := &http.Cookie{Name: auth.SessionCookieName, Value: raw, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
	if _, err := manager.Resolve(context.Background(), requestWith(cookie)); err == nil {
		t.Fatal("Resolve(plain-keyed bootstrap row) = nil error, want rejection")
	}
}

func TestBootstrapSession_LogoutRevokesRow(t *testing.T) {
	repository := newSessionRepository()
	manager := bootstrapManager(t, repository, "$2y$10$hashA")
	cookie := issueBootstrap(t, manager)

	request := requestWith(cookie)
	if err := manager.Logout(context.Background(), httptest.NewRecorder(), request); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	if _, err := manager.Resolve(context.Background(), requestWith(cookie)); err == nil {
		t.Fatal("Resolve after logout = nil error, want rejection")
	}
}
