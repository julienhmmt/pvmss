package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/clustertest"
	"strings"
	"testing"
)

//nolint:paralleltest // serial: shared fake identities
func TestEnrollOwnTOTP(t *testing.T) {
	clustertest.New(t)

	h, st := newAuthHandlerWithStore(t)

	const secret = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

	body := `{"password":"pvmss-alice","secret":"` + secret + `","code":"` + clustertest.TOTPCode(t, secret) + `"}`
	alice := serveJSON(h.Login, "/api/v1/auth/login", `{"username":"alice","password":"pvmss-alice"}`).Result().Cookies()[0]

	expect := func(cookie *http.Cookie, body string, status int, code string) {
		t.Helper()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/totp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")

		if cookie != nil {
			request.AddCookie(cookie)
		}

		response := httptest.NewRecorder()
		h.EnrollOwnTOTP(response, request)

		if response.Code != status || !strings.Contains(response.Body.String(), code) {
			t.Fatalf("got %d %s, want %d %s", response.Code, response.Body.String(), status, code)
		}
	}

	expect(nil, body, http.StatusUnauthorized, "unauthenticated")
	expect(alice, `{}`, http.StatusBadRequest, "invalid_request")
	expect(adminCookie(t, h), body, http.StatusBadRequest, "provider_unsupported")
	expect(alice, strings.Replace(body, "pvmss-alice", "wrong-password", 1), http.StatusUnauthorized, "invalid_credentials")
	expect(alice, body, http.StatusOK, "recoveryKeys")
	expect(alice, body, http.StatusConflict, "totp_already_enabled")

	var audited int

	err := st.DB().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM audit_log WHERE action = 'auth.totp_enrolled'").Scan(&audited)
	if err != nil || audited != 1 {
		t.Fatalf("audit rows = %d, %v", audited, err)
	}

	// Failed attempts count against the account, so guessing is cut off.
	for range 50 {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/totp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(alice)

		response := httptest.NewRecorder()
		h.EnrollOwnTOTP(response, request)

		if response.Code == http.StatusTooManyRequests {
			return
		}
	}

	t.Fatal("repeated failures were never rate limited")
}
