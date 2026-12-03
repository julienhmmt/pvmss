package httpapi_test

import (
	"context"
	"net/http"
	"pvmss/server/internal/cluster"
	"strings"
	"testing"
)

const disableBody = `{"disabled":true}`

//nolint:paralleltest // serial: shared fake and session fixtures
func TestAdminPools_SetDisabled_BlocksAndRestoresUser(t *testing.T) {
	handler, authHandler, st := newAdminPoolsHandlerWithStore(t)
	admin := adminCookie(t, authHandler)
	path := "/api/v1/admin/pools/" + cluster.FakePoolAlice + "/disabled?cluster=default"
	ctx := context.Background()

	rec := adminPoolsRequest(t, handler.ServeSetDisabled, http.MethodPut, path, admin, disableBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d: %s", rec.Code, rec.Body.String())
	}

	if disabled, err := st.IsUserDisabled(ctx, auditTestCluster, cluster.FakePoolAlice+"@pve"); err != nil || !disabled {
		t.Fatalf("IsUserDisabled = %v, %v; want true", disabled, err)
	}

	detail := adminPoolsRequest(t, handler.ServeDetail, http.MethodGet, "/api/v1/admin/pools/"+cluster.FakePoolAlice+"?cluster=default", admin, "")
	if !strings.Contains(detail.Body.String(), `"disabled":true`) {
		t.Fatalf("detail = %s, want disabled:true", detail.Body.String())
	}

	rec = adminPoolsRequest(t, handler.ServeSetDisabled, http.MethodPut, path, admin, `{"disabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d: %s", rec.Code, rec.Body.String())
	}

	if disabled, _ := st.IsUserDisabled(ctx, auditTestCluster, cluster.FakePoolAlice+"@pve"); disabled {
		t.Fatal("user still disabled after enable")
	}
}

//nolint:paralleltest // serial: shared fake and session fixtures
func TestAdminPools_SetDisabled_Guards(t *testing.T) {
	handler, authHandler, _ := newAdminPoolsHandlerWithStore(t)
	path := "/api/v1/admin/pools/" + cluster.FakePoolAlice + "/disabled?cluster=default"

	cases := []struct {
		name   string
		path   string
		body   string
		cookie *http.Cookie
		want   int
	}{
		{"anonymous", path, disableBody, nil, http.StatusUnauthorized},
		{"tenant", path, disableBody, aliceCookie(t, authHandler), http.StatusForbidden},
		{"malformed", path, badJSONBody, adminCookie(t, authHandler), http.StatusBadRequest},
		{"unknown pool", "/api/v1/admin/pools/ghost-pool/disabled?cluster=default", disableBody, adminCookie(t, authHandler), http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := adminPoolsRequest(t, handler.ServeSetDisabled, http.MethodPut, tc.path, tc.cookie, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

//nolint:paralleltest // serial: shared fake and session fixtures
func TestAdminPools_SetDisabled_SessionRevocationFailureIsReported(t *testing.T) {
	handler, authHandler, st := newAdminPoolsHandlerWithStore(t)
	admin := adminCookie(t, authHandler)

	if _, err := st.DB().ExecContext(context.Background(), `DROP TABLE sessions`); err != nil {
		t.Fatalf("drop sessions: %v", err)
	}

	path := "/api/v1/admin/pools/" + cluster.FakePoolAlice + "/disabled?cluster=default"

	rec := adminPoolsRequest(t, handler.ServeSetDisabled, http.MethodPut, path, admin, disableBody)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
}
