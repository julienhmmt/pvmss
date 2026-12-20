package httpapi_test

import (
	"context"
	"net/http"
	"pvmss/server/internal/cluster"
	"strings"
	"testing"
)

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ResetTOTP(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-r"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}

	reset := func(body string, status int, code string) {
		t.Helper()

		rec := adminPoolsRequest(t, handler.ServeResetTOTP, http.MethodPost, "/api/v1/admin/pools/pvmss-team-r/reset-totp?cluster=default", cookie, body)
		if rec.Code != status || !strings.Contains(rec.Body.String(), code) {
			t.Fatalf("reset = %d %s, want %d %s", rec.Code, rec.Body.String(), status, code)
		}
	}

	const admin = `{"adminUsername":"admin@pve","adminPassword":"pvmss-admin"}`

	reset(`{"adminUsername":"admin","adminPassword":"pvmss-admin"}`, http.StatusBadRequest, "realm_required")
	reset(admin, http.StatusConflict, "totp_not_enabled")

	rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-r/password?cluster=default", cookie, `{"password":"supplied-secret-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("password status = %d: %s", rec.Code, rec.Body.String())
	}

	if _, err := (cluster.Fake{}).EnrollTOTP(context.Background(), "pvmss-team-r@pve", "supplied-secret-1", "", "123456"); err != nil {
		t.Fatal(err)
	}

	reset(`{"adminUsername":"admin@pve","adminPassword":"wrong-password"}`, http.StatusUnauthorized, "invalid_credentials")
	reset(admin, http.StatusNoContent, "")

	if _, err := (cluster.Fake{}).Authenticate(context.Background(), "pvmss-team-r@pve", "supplied-secret-1"); err != nil {
		t.Fatalf("second factor still asked: %v", err)
	}
}
