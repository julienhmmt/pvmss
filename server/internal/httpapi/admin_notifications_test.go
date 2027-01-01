//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/notify"
	"pvmss/server/internal/store"
	"strings"
	"testing"
)

const (
	webhooksPath    = "/api/v1/admin/notifications/webhooks"
	webhookPath     = webhooksPath + "/1"
	webhookTestPath = webhookPath + "/test"
	validWebhook    = `{"name":"ops","enabled":true,"format":"json","url":"https://hooks.example.test/T0KEN","secret":"0123456789abcdef-signing","events":["quota_request.created"]}`
)

type fakeWebhookSender struct {
	err     error
	targets []store.WebhookTarget
}

func (f *fakeWebhookSender) Send(_ context.Context, target store.WebhookTarget, _ store.Delivery) error {
	f.targets = append(f.targets, target)

	return f.err
}

type webhookFixture struct {
	mux    *http.ServeMux
	auth   *httpapi.Auth
	st     *store.Store
	sender *fakeWebhookSender
}

func newWebhookFixture(t *testing.T) webhookFixture {
	t.Helper()

	st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "n.db"), SessionSecret: strings.Repeat("k", 32)})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = st.Close() })

	f := webhookFixture{mux: http.NewServeMux(), auth: newAuthHandler(t), st: st, sender: &fakeWebhookSender{}}
	h := httpapi.NewAdminNotifications(f.auth, st, f.sender, slog.New(slog.DiscardHandler))
	f.mux.Handle("PUT /api/v1/admin/notifications/smtp", f.auth.RequireAdmin(http.HandlerFunc(h.ServeSMTPUpdate)))
	f.mux.Handle("GET /api/v1/admin/notifications/smtp", f.auth.RequireAdmin(http.HandlerFunc(h.ServeSMTP)))

	admin := func(handler http.HandlerFunc) http.Handler { return f.auth.RequireAdmin(handler) }
	f.mux.Handle("GET "+webhooksPath, admin(h.ServeWebhooks))
	f.mux.Handle("POST "+webhooksPath, admin(h.ServeWebhookCreate))
	f.mux.Handle("PUT "+webhooksPath+"/{id}", admin(h.ServeWebhookUpdate))
	f.mux.Handle("DELETE "+webhooksPath+"/{id}", admin(h.ServeWebhookDelete))
	f.mux.Handle("POST "+webhooksPath+"/{id}/test", admin(h.ServeWebhookTest))

	return f
}

func (f webhookFixture) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(adminCookie(t, f.auth))

	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)

	return rec
}

//nolint:paralleltest // serial: shared database fixture
func TestWebhookSettings_OffByDefaultAndSecretsNeverReturned(t *testing.T) {
	f := newWebhookFixture(t)

	rec := f.do(t, http.MethodGet, webhooksPath, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"webhooks":[]`) || !strings.Contains(rec.Body.String(), `"max":10`) {
		t.Fatalf("default: %d %s", rec.Code, rec.Body)
	}

	if post := f.do(t, http.MethodPost, webhooksPath, validWebhook); post.Code != http.StatusCreated {
		t.Fatalf("post: %d %s", post.Code, post.Body)
	}

	put := f.do(t, http.MethodPut, webhookPath, validWebhook)
	if put.Code != http.StatusOK {
		t.Fatalf("put: %d %s", put.Code, put.Body)
	}

	entries, err := f.st.QueryAudit(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	audit, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(audit), "admin.webhook.update") {
		t.Error("update not audited")
	}

	for name, text := range map[string]string{"put": put.Body.String(), "get": f.do(t, http.MethodGet, webhooksPath, "").Body.String(), "audit": string(audit)} {
		if strings.Contains(text, "T0KEN") || strings.Contains(text, "signing\"") || strings.Contains(text, "0123456789abcdef") {
			t.Errorf("%s leaks a secret: %s", name, text)
		}
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestWebhookSettings_Validation(t *testing.T) {
	f := newWebhookFixture(t)

	for body, code := range map[string]string{
		`{bad`:                          apiCodeInvalidRequest,
		`{"format":"json"}`:             "webhook_name_required",
		`{"name":"ops","format":"fax"}`: apiCodeInvalidRequest,
		`{"name":"ops","format":"json","events":["vm.exploded"]}`:                                                   apiCodeInvalidRequest,
		`{"name":"ops","format":"json","events":["snapshot.failed","snapshot.failed"]}`:                             apiCodeInvalidRequest,
		`{"name":"ops","format":"json","secret":"short"}`:                                                           "webhook_secret_length",
		`{"name":"ops","format":"json","url":"http://example.test/x"}`:                                              "invalid_webhook_url",
		`{"name":"ops","format":"json","url":"https://example.test/` + strings.Repeat("x", 2048) + `"}`:             "invalid_webhook_url",
		`{"name":"ops","format":"json","url":"https://169.254.169.254/x","allowPrivate":true}`:                      "webhook_address_blocked",
		`{"name":"ops","format":"json","url":"https://10.0.0.8/x"}`:                                                 "webhook_address_blocked",
		`{"name":"ops","enabled":true,"format":"slack","events":["snapshot.failed"]}`:                               "webhook_url_required",
		`{"name":"ops","enabled":true,"format":"slack","url":"https://example.test/x"}`:                             "webhook_events_required",
		`{"name":"ops","enabled":true,"format":"json","url":"https://example.test/x","events":["snapshot.failed"]}`: "webhook_secret_required",
	} {
		rec := f.do(t, http.MethodPost, webhooksPath, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"`+code+`"`) {
			t.Errorf("%.80s -> %d %s, want %s", body, rec.Code, rec.Body, code)
		}
	}
}

// Turning the private network option off must not leave a private URL behind.
//
//nolint:paralleltest // serial: shared database fixture
func TestWebhookSettings_PrivateOptionGuardsStoredURL(t *testing.T) {
	f := newWebhookFixture(t)

	if rec := f.do(t, http.MethodPost, webhooksPath, `{"name":"lan","format":"slack","url":"http://10.0.0.8/x","allowPrivate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("lan url refused: %d %s", rec.Code, rec.Body)
	}

	if rec := f.do(t, http.MethodPut, webhookPath, `{"name":"lan","format":"slack"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("stored private url kept: %d", rec.Code)
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestWebhookTest_ReportsOnlyACode(t *testing.T) {
	f := newWebhookFixture(t)

	if rec := f.do(t, http.MethodPost, webhookTestPath, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("test of a missing webhook: %d", rec.Code)
	}

	// The test works before the webhook is turned on.
	if rec := f.do(t, http.MethodPost, webhooksPath, strings.Replace(validWebhook, "true", "false", 1)); rec.Code != http.StatusCreated {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}

	if rec := f.do(t, http.MethodPost, webhookTestPath, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivered":true`) {
		t.Fatalf("test: %d %s", rec.Code, rec.Body)
	}

	if len(f.sender.targets) != 1 || !strings.HasSuffix(f.sender.targets[0].URL, "T0KEN") {
		t.Fatal("test did not use the stored url")
	}

	f.sender.err = &notify.SendError{Code: "http_404"}

	if rec := f.do(t, http.MethodPost, webhookTestPath, ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"delivered":false,"error":"http_404"}` {
		t.Fatalf("failed test: %d %s", rec.Code, rec.Body)
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestWebhookSettings_LimitAndDeletion(t *testing.T) {
	f := newWebhookFixture(t)

	for i := range store.MaxWebhooks {
		if rec := f.do(t, http.MethodPost, webhooksPath, validWebhook); rec.Code != http.StatusCreated {
			t.Fatalf("create %d: %d %s", i, rec.Code, rec.Body)
		}
	}

	if rec := f.do(t, http.MethodPost, webhooksPath, validWebhook); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "webhook_limit") {
		t.Fatalf("eleventh: %d %s", rec.Code, rec.Body)
	}

	if rec := f.do(t, http.MethodDelete, webhookPath, ""); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}

	for _, method := range []string{http.MethodDelete, http.MethodPut} {
		if rec := f.do(t, method, webhookPath, validWebhook); rec.Code != http.StatusNotFound {
			t.Fatalf("%s deleted webhook: %d", method, rec.Code)
		}
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestWebhookSettings_AdminOnly(t *testing.T) {
	f := newWebhookFixture(t)

	req := httptest.NewRequest(http.MethodGet, webhooksPath, http.NoBody)
	req.AddCookie(aliceCookie(t, f.auth))

	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("user = %d, want 403", rec.Code)
	}
}

func TestSMTPSettings(t *testing.T) {
	t.Parallel()
	f := newWebhookFixture(t)

	const (
		path = "/api/v1/admin/notifications/smtp"
		body = `{"host":"smtp.example.org","port":587,"from":"sender@example.org","admin":"ops@example.org","username":"mailer","password":"fixture-password","enabled":true}`
	)
	for _, bad := range []string{strings.Replace(body, "smtp.example.org", "127.0.0.1", 1), strings.Replace(body, "ops@", `ops\r\nBcc: other@`, 1)} {
		if f.do(t, http.MethodPut, path, bad).Code != http.StatusBadRequest {
			t.Fatal("accepted unsafe SMTP settings")
		}
	}

	for _, r := range []*httptest.ResponseRecorder{f.do(t, http.MethodPut, path, body), f.do(t, http.MethodGet, path, "")} {
		if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "fixture-password") || !strings.Contains(r.Body.String(), `"hasPassword":true`) {
			t.Fatal("unexpected SMTP response", r.Code)
		}
	}

	var encrypted []byte
	if err := f.st.DB().QueryRowContext(t.Context(), "SELECT password_ciphertext FROM notification_smtp").Scan(&encrypted); err != nil || len(encrypted) == 0 || strings.Contains(string(encrypted), "fixture-password") {
		t.Fatal("missing encrypted password", err)
	}

	keep := strings.Replace(body, "fixture-password", "", 1)
	if f.do(t, http.MethodPut, path, keep).Code != http.StatusOK {
		t.Fatal("password was not retained")
	}

	if f.do(t, http.MethodPut, path, strings.Replace(keep, "smtp.example.org", "other.example.org", 1)).Code != http.StatusBadRequest {
		t.Fatal("credential reused for different host")
	}

	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	req.AddCookie(aliceCookie(t, f.auth))

	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatal("user could read smtp settings")
	}
}
