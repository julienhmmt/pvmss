package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/httpapi"
	"strings"
	"testing"
	"time"
)

const credentialBody = `{"username":"alice","password":"pvmss-alice"}`

// credentialRouter wires the full router with the setup endpoint so both
// credential POST families are exercised through NewRouter.
func credentialRouter(t *testing.T) http.Handler {
	t.Helper()

	return httpapi.NewRouter(httpapi.RouterConfig{
		Health: httpapi.NewHealth(fakeHealthPinger{}, slog.Default(), nil, time.Minute),
		Auth:   newAuthHandler(t),
		Setup:  httpapi.NewSetup(newSetupStore(t), false, io.Discard, slog.Default()),
		Log:    slog.Default(),
	})
}

// postCredentials POSTs credentialBody with the given Content-Type header
// (omitted when empty) and extra headers.
func postCredentials(t *testing.T, handler http.Handler, path, contentType string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(credentialBody))
	request.Host = "pvmss.example.test"

	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	for name, value := range headers {
		request.Header.Set(name, value)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	return recorder
}

func TestJSONContentTypeGuard_CredentialPosts(t *testing.T) {
	t.Parallel()

	paths := []string{"/api/v1/auth/login", "/api/v1/auth/admin-login", "/api/v1/setup/admin"}

	cases := []struct {
		name        string
		contentType string
		headers     map[string]string
		wantRefused bool
	}{
		{name: "text/plain refused", contentType: "text/plain", wantRefused: true},
		{name: "form urlencoded refused", contentType: "application/x-www-form-urlencoded", wantRefused: true},
		{name: "missing header refused", contentType: "", wantRefused: true},
		{name: "malformed header refused", contentType: "application/json;;;=", wantRefused: true},
		{name: "application/json passes", contentType: "application/json"},
		{name: "application/json with charset passes", contentType: "application/json; charset=utf-8"},
		{name: "uppercase media type passes", contentType: "Application/JSON"},
		{
			name:        "reverse proxy host rewrite passes",
			contentType: "application/json",
			headers:     map[string]string{"Origin": "https://public.example.test", "Sec-Fetch-Site": "cross-site"},
		},
	}

	for _, path := range paths {
		for _, tc := range cases {
			// Fresh router per case: a passing setup POST creates the admin and
			// later setup POSTs would fail on the handler's own 403.
			recorder := postCredentials(t, credentialRouter(t), path, tc.contentType, tc.headers)

			if !tc.wantRefused {
				if recorder.Code == http.StatusUnsupportedMediaType {
					t.Fatalf("%s %s: status = 415, want the request to reach the handler", path, tc.name)
				}

				continue
			}

			if recorder.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("%s %s: status = %d, want 415", path, tc.name, recorder.Code)
			}

			var envelope map[string]string
			if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("%s %s: body %q is not the JSON error envelope: %v", path, tc.name, recorder.Body.String(), err)
			}

			if want := "content type must be application/json"; envelope["detail"] != want {
				t.Fatalf("%s %s: detail = %q, want %q", path, tc.name, envelope["detail"], want)
			}
		}
	}
}
