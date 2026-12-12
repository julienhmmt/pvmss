package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"strings"
	"testing"
	"time"
)

type configFieldDTO struct {
	Name     string  `json:"name"`
	Value    *string `json:"value"`
	Redacted bool    `json:"redacted"`
}

type clusterHealthDTO struct {
	Name                 string `json:"name"`
	RefreshedAt          string `json:"refreshedAt"`
	LastRefreshSucceeded bool   `json:"lastRefreshSucceeded"`
}

type appInfoDTO struct {
	Version  string             `json:"version"`
	Config   []configFieldDTO   `json:"config"`
	Clusters []clusterHealthDTO `json:"clusters"`
}

type publicVersionDTO struct {
	Version string `json:"version"`
}

// findConfigField returns the appinfo config field named name, failing the
// test when it is absent.
func findConfigField(t *testing.T, info appInfoDTO, name string) configFieldDTO {
	t.Helper()

	for _, f := range info.Config {
		if f.Name == name {
			return f
		}
	}

	t.Fatalf("config field %s missing from response", name)

	return configFieldDTO{}
}

func TestAdminAppInfo_AsAdmin_ReturnsVersionAndConfig(t *testing.T) {
	// Set a known admin password hash in the env so config.Load succeeds and
	// the redaction test is meaningful. t.Setenv handles cleanup automatically.
	t.Setenv("ADMIN_PASSWORD_HASH", "$2a$10$knownhashvaluefor test only")
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))

	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/appinfo")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var info appInfoDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if info.Version == "" {
		t.Error("version is empty")
	}

	// Find the ADMIN_PASSWORD_HASH field - must be redacted with null value.
	for _, f := range info.Config {
		if f.Name == "ADMIN_PASSWORD_HASH" {
			if !f.Redacted {
				t.Error("ADMIN_PASSWORD_HASH redacted = false, want true")
			}

			if f.Value != nil {
				t.Errorf("ADMIN_PASSWORD_HASH value = %v, want nil (JSON null)", *f.Value)
			}
		}
	}

	if len(info.Clusters) == 0 {
		t.Error("clusters is empty - projection health not read")
	}
}

// TestAdminAppInfo_Sc006_HashNotInResponseBody - the full
// response body of GET /admin/appinfo does not contain the configured admin
// password hash as a substring.
//

func TestAdminAppInfo_Sc006_HashNotInResponseBody(t *testing.T) {
	hash := "$2a$10$N9qo8uLOickgx2ZMRZoMy.MrqK0aVzJqDOKU3FqZwM9FqZwM9FqZwM9"
	t.Setenv("ADMIN_PASSWORD_HASH", hash)
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))

	ops, auth, _ := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/appinfo")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	if strings.Contains(rec.Body.String(), hash) {
		t.Fatal("admin password hash appears in the appinfo response body - SC-006 violation")
	}

	// Also verify the JSON structure: ADMIN_PASSWORD_HASH reports
	// {"redacted": true, "value": null}.
	var info appInfoDTO

	_ = json.Unmarshal(rec.Body.Bytes(), &info)

	for _, f := range info.Config {
		if f.Name == "ADMIN_PASSWORD_HASH" {
			if !f.Redacted || f.Value != nil {
				t.Errorf("ADMIN_PASSWORD_HASH = %+v, want redacted=true value=nil", f)
			}
		}
	}
}

// TestAdminAppInfo_Reveal_ReturnsSecretValues - GET /admin/appinfo?reveal=1
// returns the real secret values while keeping redacted=true so the UI
// still masks them by default.
func TestAdminAppInfo_Reveal_ReturnsSecretValues(t *testing.T) {
	hash := "$2a$10$N9qo8uLOickgx2ZMRZoMy.MrqK0aVzJqDOKU3FqZwM9FqZwM9FqZwM9"
	// config.Load must succeed for the handler to see real values, so the
	// full required env is set here (unlike the redaction tests, which only
	// need the fallback zero config).
	t.Setenv("PVMSS_PORT", "50001")
	t.Setenv("PVMSS_DB_PATH", filepath.Join(t.TempDir(), "pvmss.db"))
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("LOG_FORMAT", "json")
	t.Setenv("LOG_OUTPUT", "stdout")
	t.Setenv("PVMSS_CLUSTER_SOURCE", "fake")
	t.Setenv("ADMIN_PASSWORD_HASH", hash)
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))

	ops, auth, st := newAdminOpsHandler(t)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/appinfo?reveal=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var info appInfoDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode: %v", err)
	}

	page, err := st.ListAuditLog(t.Context(), store.AuditFilter{Action: "admin.appinfo.reveal", Page: 1, PageSize: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].Actor != testBootstrapUsername {
		t.Fatalf("expected one owner reveal audit entry, got %d entries, err=%v", len(page.Items), err)
	}

	hashField := findConfigField(t, info, "ADMIN_PASSWORD_HASH")

	if !hashField.Redacted {
		t.Error("ADMIN_PASSWORD_HASH redacted = false, want true")
	}

	if hashField.Value == nil || *hashField.Value != hash {
		t.Errorf("ADMIN_PASSWORD_HASH value = %v, want the configured hash", hashField.Value)
	}

	// An unset secret (no PROXMOX_API_TOKEN_VALUE in this env) still
	// serializes its value as "" under reveal so the UI can show "unset"
	// rather than a dead mask.
	tokenField := findConfigField(t, info, "PROXMOX_API_TOKEN_VALUE")
	if tokenField.Value == nil || *tokenField.Value != "" {
		t.Errorf("PROXMOX_API_TOKEN_VALUE value = %v, want empty string (unset secret)", tokenField.Value)
	}
}

//nolint:paralleltest // serial: shared env
func TestAdminAppInfo_AsNonAdmin_Returns403(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)
	aliceCookie := loginCookie(t, auth, `{"username":"alice","password":"pvmss-alice"}`)

	rec := opsGet(t, ops, auth, aliceCookie, "/api/v1/admin/appinfo")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("appinfo as non-admin = %d, want 403", rec.Code)
	}

	pubRec := opsGet(t, ops, auth, aliceCookie, "/api/v1/public/version")
	if pubRec.Code != http.StatusOK {
		t.Errorf("public version as non-admin = %d, want 200", pubRec.Code)
	}

	noAuthRec := opsGet(t, ops, auth, nil, "/api/v1/public/version")
	if noAuthRec.Code != http.StatusOK {
		t.Errorf("public version as no identity = %d, want 200", noAuthRec.Code)
	}
}

//nolint:paralleltest // serial: shared env
func TestPublicVersion_ReturnsOnlyVersion(t *testing.T) {
	ops, auth, _ := newAdminOpsHandler(t)

	rec := opsGet(t, ops, auth, nil, "/api/v1/public/version")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var v publicVersionDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if v.Version == "" {
		t.Error("version is empty")
	}

	// The response must not contain config or clusters fields.
	body := rec.Body.String()
	if strings.Contains(body, "\"config\"") {
		t.Error("public version response contains 'config' - should not")
	}

	if strings.Contains(body, "\"clusters\"") {
		t.Error("public version response contains 'clusters' - should not")
	}
}

// TestAdminAppInfo_PerClusterHealthFollowsFreshness - each cluster reports its
// own refresh state from the same freshness source as /health, so a cluster
// the banner calls unreachable is never listed as refreshed.
func TestAdminAppInfo_PerClusterHealthFollowsFreshness(t *testing.T) {
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))

	ops, auth, _ := newAdminOpsHandler(t)
	auth.SetClusterFreshnessChecker(authTestFreshness{clusters: []httpapi.ClusterFreshness{
		{Name: auditTestCluster, RefreshedAt: time.Now()},
		{Name: "offline-demo"},
	}}, time.Minute)
	cookie := adminCookie(t, auth)

	rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/appinfo")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var info appInfoDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode: %v", err)
	}

	got := map[string]clusterHealthDTO{}
	for _, c := range info.Clusters {
		got[c.Name] = c
	}

	if len(got) != 2 {
		t.Fatalf("clusters = %+v, want default and offline-demo", info.Clusters)
	}

	if !got[auditTestCluster].LastRefreshSucceeded || got[auditTestCluster].RefreshedAt == "" {
		t.Errorf("default = %+v, want refreshed", got[auditTestCluster])
	}

	if got["offline-demo"].LastRefreshSucceeded || got["offline-demo"].RefreshedAt != "" {
		t.Errorf("offline-demo = %+v, want not refreshed and no timestamp", got["offline-demo"])
	}
}

func TestAdminAppInfo_DelegatedAdminGetsRedactedViewOnly(t *testing.T) {
	t.Parallel()

	auth, accounts, st := newAccountsFixture(t, 5)
	ops := httpapi.NewAdminOps(auth, st, inventory.NewProjection(), "test", slog.New(slog.DiscardHandler))

	const fixture = `{"username":"albert","password":"s3cret-passphrase"}`

	created := createLocalAccount(t, accounts, ownerCookie(t, auth), fixture)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d", created.Code)
	}

	login := loginLocal(t, auth, fixture)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d", login.Code)
	}

	cookie := login.Result().Cookies()[0]
	if rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/appinfo"); rec.Code != http.StatusOK {
		t.Errorf("redacted status = %d", rec.Code)
	}

	if rec := opsGet(t, ops, auth, cookie, "/api/v1/admin/appinfo?reveal=1"); rec.Code != http.StatusForbidden {
		t.Errorf("reveal status = %d", rec.Code)
	}
}
