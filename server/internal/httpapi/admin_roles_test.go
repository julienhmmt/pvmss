package httpapi_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"strings"
	"testing"
	"time"
)

func TestLocalAdminRoutes(t *testing.T) {
	t.Parallel()

	const auditExportPath = "/admin/audit/export"

	_, st := newAuthHandlerWithStore(t)

	sessions, err := auth.NewSessionManager(newSessionRepository(), testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	log := slog.Default()
	h := httpapi.NewAuthWithRegistry(nil, nil, sessions, "", log)
	projection := inventory.NewProjection()
	index := inventory.BuildIndex(cluster.Snapshot{})
	router := httpapi.NewRouter(httpapi.RouterConfig{
		Health:          httpapi.NewHealth(fakeHealthPinger{}, log, nil, time.Minute),
		Auth:            h,
		Log:             log,
		AdminAccounts:   httpapi.NewAdminAccounts(h, st, 5, log),
		AdminOps:        httpapi.NewAdminOps(h, st, projection, "test", log),
		QuotaRequests:   httpapi.NewQuotaRequests(h, nil, st, log),
		VMs:             httpapi.NewVMsWithRegistry(singleIndexRegistry(&index), h, 100, -1, log, nil, nil),
		VMDetail:        http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		VMCreate:        &httpapi.VMCreate{},
		VMConsole:       &httpapi.VMConsole{},
		VMSerialConsole: &httpapi.VMConsole{},
	})

	for _, tc := range []struct {
		role         auth.AdminRole
		method, path string
		want         int
	}{
		{auth.RoleAuditor, http.MethodGet, "/vms", 200},
		{auth.RoleAuditor, http.MethodGet, auditExportPath, 200},
		{auth.RoleAuditor, http.MethodGet, "/admin/db/export", 403},
		{auth.RoleAuditor, http.MethodGet, "/vms/c/101/console/websocket", 403},
		{auth.RoleAuditor, http.MethodGet, "/vms/c/101/serial/websocket", 403},
		{auth.RoleAuditor, http.MethodPost, "/vms/c/101/actions", 403},
		{auth.RoleAuditor, http.MethodPost, "/admin/quota-requests/bad/approve", 403},
		{auth.RoleAuditor, http.MethodGet, "/admin/appinfo?reveal=true", 403},
		{auth.RoleAuditor, http.MethodGet, "/admin/appinfo", 200},
		{auth.RoleOperator, http.MethodPost, "/vms/c/101/actions", 204},
		{auth.RoleOperator, http.MethodPost, "/vms", 403},
		{auth.RoleOperator, http.MethodPost, "/vms/c/101/clone", 403},
		{auth.RoleOperator, http.MethodDelete, "/vms/c/101", 403},
		{auth.RoleOperator, http.MethodGet, auditExportPath, 403},
		// Invalid IDs reach the quota handler only after authorization.
		{auth.RoleOperator, http.MethodPost, "/admin/quota-requests/bad/approve", 400},
		{auth.RoleOperator, http.MethodPost, "/admin/quota-requests/bad/deny", 400},
		{auth.RoleAdmin, http.MethodGet, auditExportPath, 200},
		{auth.RoleAdmin, http.MethodGet, "/admin/accounts", 403},
		{auth.RoleAdmin, http.MethodPut, "/admin/accounts/1/role", 403},
		{auth.RoleAdmin, http.MethodGet, "/admin/appinfo?reveal=true", 403},
		{auth.RoleOperator, http.MethodGet, "/admin/accounts", 403},
		{auth.RoleAuditor, http.MethodGet, "/admin/accounts", 403},
		{"unknown", http.MethodGet, auditExportPath, 403},
		{"", http.MethodGet, auditExportPath, 403},
	} {
		login := httptest.NewRecorder()
		if err := sessions.SetCookie(t.Context(), login, auth.Identity{Username: "staff", Provider: auth.ProviderLocal, IsAdmin: true, Role: tc.role}); err != nil {
			t.Fatal(err)
		}

		req := httptest.NewRequestWithContext(t.Context(), tc.method, "/api/v1"+tc.path, nil)
		for _, cookie := range login.Result().Cookies() {
			req.AddCookie(cookie)

			if cookie.Name == auth.CSRFCookieName {
				req.Header.Set("X-CSRF-Token", cookie.Value)
			}
		}

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != tc.want {
			t.Errorf("%s %s %s got %d, want %d", tc.role, tc.method, tc.path, rec.Code, tc.want)
		}
	}
}

// TestAdminRoleMatrix checks the route gate. Owner and resource checks still
// run in the actual handlers (see TestAdminAccounts_RoleChange and TestLocalAdminRoutes).
func TestAdminRoleMatrix(t *testing.T) {
	t.Parallel()

	sessions, err := auth.NewSessionManager(newSessionRepository(), testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	router, patterns := httpapi.RoleProbe(httpapi.NewAuthWithRegistry(nil, nil, sessions, "", slog.Default()))
	expected := routeExpectations()

	for _, role := range []auth.AdminRole{auth.RoleAdmin, auth.RoleOperator, auth.RoleAuditor} {
		login := httptest.NewRecorder()
		if err := sessions.SetCookie(t.Context(), login, auth.Identity{Username: "staff", Provider: auth.ProviderLocal, IsAdmin: true, Role: role}); err != nil {
			t.Fatal(err)
		}

		cookies := login.Result().Cookies()

		for _, pattern := range patterns {
			method, path, _ := strings.Cut(pattern, " ")

			req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
			for _, cookie := range cookies {
				req.AddCookie(cookie)
			}

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			want := http.StatusForbidden
			if role == auth.RoleAdmin || expected[pattern] == "both" || expected[pattern] == string(role) {
				want = http.StatusNoContent
			}

			if rec.Code != want || req.Pattern != pattern {
				t.Errorf("%s %s: got %d (%s), want %d", role, pattern, rec.Code, req.Pattern, want)
			}
		}
	}

	for _, pattern := range patterns {
		delete(expected, pattern)
	}

	if len(expected) != 0 {
		t.Errorf("missing route registrations: %v", expected)
	}

	t.Logf("checked %d routes for each role", len(patterns))
}

func routeExpectations() map[string]string {
	expected := map[string]string{}

	for roles, table := range map[string]string{
		"both": `GET /health
GET /api/v1/setup
GET /api/v1/auth/me
GET /api/v1/auth/clusters
GET /api/v1/announcements
POST /api/v1/auth/logout
POST /api/v1/auth/password
GET /api/v1/public/version
GET /api/v1/docs
GET /api/v1/docs/{id}
POST /api/v1/client-errors
POST /api/v1/traces
GET /api/v1/cluster/nodes
GET /api/v1/admin/quota-requests
GET /api/v1/admin/templates
GET /api/v1/vms
POST /api/v1/vms/status
GET /api/v1/vms/{cluster}/{vmid}
GET /api/v1/vms/{cluster}/{vmid}/status
GET /api/v1/vms/{cluster}/{vmid}/audit
GET /api/v1/vms/{cluster}/{vmid}/hardware-options
GET /api/v1/vms/{cluster}/{vmid}/snapshots
GET /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/config
GET /api/v1/vms/{cluster}/{vmid}/sizing
GET /api/v1/vms/{cluster}/{vmid}/metrics/history
GET /api/v1/vms/{cluster}/{vmid}/metrics/stream`,
		"operator": `POST /api/v1/admin/quota-requests/{id}/approve
POST /api/v1/admin/quota-requests/{id}/deny
PUT /api/v1/admin/templates/{cluster}/{vmid}
GET /api/v1/admin/vms/{cluster}/{vmid}/migrate
POST /api/v1/admin/vms/{cluster}/{vmid}/migrate
GET /api/v1/tasks/{upid}
POST /api/v1/vms/bulk-action
POST /api/v1/vms/{cluster}/{vmid}/actions
PATCH /api/v1/vms/{cluster}/{vmid}
POST /api/v1/vms/{cluster}/{vmid}/vnc-ticket
GET /api/v1/vms/{cluster}/{vmid}/console/websocket
POST /api/v1/vms/{cluster}/{vmid}/serial-ticket
GET /api/v1/vms/{cluster}/{vmid}/serial/websocket
POST /api/v1/vms/{cluster}/{vmid}/disks
DELETE /api/v1/vms/{cluster}/{vmid}/disks/{diskKey}
PUT /api/v1/vms/{cluster}/{vmid}/disks/{diskKey}/resize
PATCH /api/v1/vms/{cluster}/{vmid}/cdrom
POST /api/v1/vms/{cluster}/{vmid}/boot-cdrom
PUT /api/v1/vms/{cluster}/{vmid}/network
PUT /api/v1/vms/{cluster}/{vmid}/hardware
POST /api/v1/vms/{cluster}/{vmid}/serial
POST /api/v1/vms/{cluster}/{vmid}/retrofit-seabios
POST /api/v1/vms/{cluster}/{vmid}/snapshots
POST /api/v1/vms/{cluster}/{vmid}/snapshots/{name}/rollback
DELETE /api/v1/vms/{cluster}/{vmid}/snapshots/{name}
PUT /api/v1/vms/{cluster}/{vmid}/snapshot-schedule
DELETE /api/v1/vms/{cluster}/{vmid}/snapshot-schedule`,
		"auditor": `GET /api/v1/admin/dashboard
GET /api/v1/admin/audit
GET /api/v1/admin/audit/config
GET /api/v1/admin/audit/prune-preview
GET /api/v1/admin/audit/export
GET /api/v1/admin/appinfo
GET /api/v1/admin/ops/log-level
GET /api/v1/admin/recovery
GET /api/v1/admin/docs
GET /api/v1/admin/quota-overrides
GET /api/v1/admin/policy
GET /api/v1/admin/policy/nodes
GET /api/v1/admin/pools
GET /api/v1/admin/pools/{name}
GET /api/v1/admin/clusters
GET /api/v1/admin/clusters/{name}
GET /api/v1/admin/clusters/{name}/tests
GET /api/v1/admin/nodes
GET /api/v1/admin/nodes/{cluster}/{name}
GET /api/v1/admin/nodes/{cluster}/{name}/health
GET /api/v1/admin/nodes/{cluster}/{name}/network
GET /api/v1/admin/nodes/{cluster}/{name}/pci
GET /api/v1/admin/storages
GET /api/v1/admin/bridges
GET /api/v1/admin/private-networks
GET /api/v1/admin/ip-ranges
GET /api/v1/admin/isos
GET /api/v1/admin/template-builds
GET /api/v1/admin/cloud-images
GET /api/v1/admin/profiles
GET /api/v1/admin/tags
GET /api/v1/admin/announcements`,
	} {
		for pattern := range strings.SplitSeq(table, "\n") {
			expected[pattern] = roles
		}
	}

	return expected
}
