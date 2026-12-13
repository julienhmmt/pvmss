package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/httpapi"
	"strings"
	"testing"
	"time"
)

const crossOriginBody = `{"username":"alice","password":"pvmss-alice"}`

// crossOriginRouter wires the full router with the setup endpoint so both
// credential POST families are exercised through NewRouter.
func crossOriginRouter(t *testing.T) http.Handler {
	t.Helper()

	logger := slog.Default()

	return httpapi.NewRouter(httpapi.RouterConfig{
		Health: httpapi.NewHealth(fakeHealthPinger{}, logger, nil, time.Minute),
		Auth:   newAuthHandler(t),
		Setup:  httpapi.NewSetup(newSetupStore(t), false, slog.Default()),
		Log:    slog.Default(),
	})
}

func postWithHeaders(t *testing.T, handler http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(crossOriginBody))
	request.Host = "pvmss.example.test"
	request.Header.Set("Content-Type", "text/plain")

	for name, value := range headers {
		request.Header.Set(name, value)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	return recorder
}

func TestCrossOriginGuard_CredentialPosts(t *testing.T) {
	t.Parallel()

	paths := []string{"/api/v1/auth/login", "/api/v1/auth/admin-login", "/api/v1/setup/admin"}

	cases := []struct {
		name       string
		headers    map[string]string
		wantRefuse bool
	}{
		{name: "cross-site refused", headers: map[string]string{"Sec-Fetch-Site": "cross-site"}, wantRefuse: true},
		{name: "same-site refused", headers: map[string]string{"Sec-Fetch-Site": "same-site"}, wantRefuse: true},
		{name: "foreign origin without fetch metadata refused", headers: map[string]string{"Origin": "https://evil.example"}, wantRefuse: true},
		{name: "same-origin fetch metadata passes", headers: map[string]string{"Sec-Fetch-Site": "same-origin"}},
		{name: "matching origin without fetch metadata passes", headers: map[string]string{"Origin": "https://pvmss.example.test"}},
		{name: "no headers passes", headers: map[string]string{}},
	}

	for _, path := range paths {
		for _, tc := range cases {
			// Fresh router per case: a passing setup POST creates the admin and
			// later setup POSTs would fail on the handler's own 403.
			recorder := postWithHeaders(t, crossOriginRouter(t), path, tc.headers)

			if tc.wantRefuse {
				if recorder.Code != http.StatusForbidden {
					t.Fatalf("%s %s: status = %d, want 403", path, tc.name, recorder.Code)
				}

				var envelope map[string]string
				if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil || envelope["detail"] == "" {
					t.Fatalf("%s %s: body %q is not the JSON error envelope", path, tc.name, recorder.Body.String())
				}

				continue
			}

			if recorder.Code == http.StatusForbidden {
				t.Fatalf("%s %s: status = 403, want the request to reach the handler", path, tc.name)
			}
		}
	}
}
