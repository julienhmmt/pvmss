//nolint:noctx,paralleltest,wsl_v5 // HTTP tests use shared fake and session fixtures
package httpapi_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pools"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"slices"
	"strings"
	"testing"
	"time"
)

type adminPoolSummary struct {
	Name    string `json:"name"`
	Comment string `json:"comment"`
	Total   int    `json:"total"`
	Running int    `json:"running"`
	Stopped int    `json:"stopped"`
	Managed bool   `json:"managed"`
}

type adminCreatePoolResponse struct {
	Name     string `json:"name"`
	Username string `json:"username"`
	Password string `json:"password"`
	Comment  string `json:"comment"`
	Managed  bool   `json:"managed"`
}

func TestAdminPools_CreateAndListAsAdmin(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	create := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"newteam","comment":""}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", create.Code, create.Body.String())
	}

	var created adminCreatePoolResponse
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.Name != "pvmss-newteam" || created.Username != "pvmss-newteam" || created.Password == "" || len(created.Password) < 8 || !created.Managed {
		t.Fatalf("created = %+v", created)
	}

	list := adminPoolsRequest(t, handler.ServeList, http.MethodGet, "/api/v1/admin/pools?cluster=default&search=pvmss-new", cookie, "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", list.Code, list.Body.String())
	}
	var rows []adminPoolSummary
	if err := json.Unmarshal(list.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(rows) != 1 || rows[0].Name != "pvmss-newteam" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestAdminPools_ListCountsForEveryPool(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	recorder := adminPoolsRequest(t, handler.ServeList, http.MethodGet, "/api/v1/admin/pools?cluster=default", adminCookie(t, authHandler), "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var rows []adminPoolSummary
	if err := json.Unmarshal(recorder.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	for _, row := range rows {
		if row.Name == pvemock.PoolAlice {
			if row.Total != 7 || row.Running != 3 || row.Stopped != 4 {
				t.Fatalf("alice summary = %+v", row)
			}
			return
		}
	}
	t.Fatalf("%q was not listed: %+v", pvemock.PoolAlice, rows)
}

func TestAdminPools_DeleteZeroVmPool(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)
	create := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"newteam"}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", create.Code, create.Body.String())
	}
	deleted := adminPoolsRequest(t, handler.ServeDelete, http.MethodDelete, "/api/v1/admin/pools/pvmss-newteam", cookie, "")
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", deleted.Code, deleted.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(deleted.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode delete: %v", err)
	}
	status, hasStatus := result["status"].(string)
	userDeleted, hasUserDeleted := result["userDeleted"].(bool)
	if !hasStatus || !hasUserDeleted || status != testStatusDeleted || !userDeleted {
		t.Fatalf("result = %+v (want exact lowercase keys status/userDeleted)", result)
	}
	if _, wrongCase := result["UserDeleted"]; wrongCase {
		t.Fatalf("result carries uppercase UserDeleted key: %+v", result)
	}
	unknown := adminPoolsRequest(t, handler.ServeDelete, http.MethodDelete, "/api/v1/admin/pools/pvmss-newteam", cookie, "")
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown status = %d, want 404", unknown.Code)
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_DeleteSSOPoolPreservesAccountsAndEndsOwnerSessions(t *testing.T) {
	handler, authHandler, st := newAdminPoolsHandlerWithStore(t)
	const owner = "newteam@oidc"
	clustertest.For(t).AddUsers(owner)
	name, err := pools.EnsureForSSO(t.Context(), clustertest.For(t), st, auditTestCluster, owner)
	if err != nil {
		t.Fatal(err)
	}
	openRealms(t, st, auditTestCluster)

	if _, err := st.ReconcileRealms(t.Context(), auditTestCluster, map[string]string{fakeRealmPVE: fakeRealmPVE, "oidc": "openid"}); err != nil {
		t.Fatal(err)
	}

	if _, err := st.SetRealmEnabled(t.Context(), auditTestCluster, "oidc", true); err != nil {
		t.Fatal(err)
	}

	session := auth.SessionRecord{
		Hash:      []byte("sso-pool-session"),
		Identity:  auth.Identity{Username: owner, Cluster: auditTestCluster, Provider: auth.ProviderOIDC},
		CSRFToken: "csrf-token",
		ExpiresAt: time.Now().Add(time.Hour),
		CreatedAt: time.Now(),
	}
	if err := st.CreateSession(t.Context(), session); err != nil {
		t.Fatal(err)
	}

	deleted := adminPoolsRequest(t, handler.ServeDelete, http.MethodDelete, "/api/v1/admin/pools/"+name, adminCookie(t, authHandler), "")
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", deleted.Code, deleted.Body.String())
	}
	var result struct {
		UserRetained bool `json:"userRetained"`
		UserDeleted  bool `json:"userDeleted"`
	}
	if err := json.Unmarshal(deleted.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.UserRetained || result.UserDeleted {
		t.Errorf("unexpected SSO deletion result: %+v", result)
	}
	for _, call := range clustertest.For(t).Writes() {
		if call.Method == http.MethodDelete && strings.HasPrefix(call.Path, "/access/users/") {
			t.Errorf("unexpected account deletion for %s", call.Path)
		}
	}
	if _, err := st.FindSession(t.Context(), session.Hash); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("expected owner session removal, got %v", err)
	}
}

func TestAdminPools_DeleteRevokesPoolUserSessions(t *testing.T) {
	handler, authHandler, st := newAdminPoolsHandlerWithStore(t)
	cookie := adminCookie(t, authHandler)
	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"newteam"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	hash := []byte("pool-user-session-hash")
	session := auth.SessionRecord{
		Hash:      hash,
		Identity:  auth.Identity{Username: "pvmss-newteam@pve", Cluster: auditTestCluster, Provider: auth.ProviderPVE},
		CSRFToken: "csrf-token",
		ExpiresAt: time.Now().Add(time.Hour),
		CreatedAt: time.Now(),
	}
	if err := st.CreateSession(context.Background(), session); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	deleted := adminPoolsRequest(t, handler.ServeDelete, http.MethodDelete, "/api/v1/admin/pools/pvmss-newteam", cookie, "")
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", deleted.Code, deleted.Body.String())
	}
	if _, err := st.FindSession(context.Background(), hash); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("pool user session survived the pool delete: err = %v", err)
	}
}

func TestAdminPools_RejectsNonAdminAndInvalidRequests(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	alice := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{name: testOpList, method: http.MethodGet, path: adminPoolsPath, want: http.StatusForbidden},
		{name: testOpCreate, method: http.MethodPost, path: adminPoolsPath, body: `{"name":"carol"}`, want: http.StatusForbidden},
		{name: testActionDelete, method: http.MethodDelete, path: adminPoolsPath + "/carol", want: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := adminPoolsRequest(t, handlerForMethod(handler, tc.method), tc.method, tc.path, alice, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}

	admin := adminCookie(t, authHandler)
	invalid := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", admin, `{"name":"BAD_NAME"}`)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, want 400", invalid.Code)
	}
	first := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", admin, `{"name":"dup-pool"}`)
	if first.Code != http.StatusCreated {
		t.Fatalf("first create status = %d: %s", first.Code, first.Body.String())
	}
	duplicate := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", admin, `{"name":"dup-pool"}`)
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409: %s", duplicate.Code, duplicate.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_DeleteUnmanagedProxmoxPoolIsRejected(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPoolsRequest(t, handler.ServeDelete, http.MethodDelete, "/api/v1/admin/pools/"+pvemock.PoolAlice, cookie, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if code, _ := body["code"].(string); code != "not_managed" {
		t.Fatalf("code = %q, want not_managed", code)
	}
	remaining, err := clustertest.For(t).ListPools(context.Background())
	if err != nil {
		t.Fatalf("ListPools: %v", err)
	}
	for _, pool := range remaining {
		if pool.Name == pvemock.PoolAlice {
			return
		}
	}
	t.Fatalf("unmanaged pool was deleted: %+v", remaining)
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ListExposesManagedFlag(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-z"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}

	rows := listAdminPools(t, handler, cookie, "/api/v1/admin/pools?cluster=default&search=pvmss-team")
	if len(rows) != 1 || rows[0].Name != "pvmss-team-z" || !rows[0].Managed {
		t.Fatalf("rows = %+v, want one managed pvmss-team-z", rows)
	}

	allRows := listAdminPools(t, handler, cookie, "/api/v1/admin/pools?cluster=default")
	for _, row := range allRows {
		if row.Name == pvemock.PoolAlice && row.Managed {
			t.Fatalf("alice should not be managed: %+v", row)
		}
		if row.Name == "pvmss-team-z" && !row.Managed {
			t.Fatalf("pvmss-team-z should be managed: %+v", row)
		}
	}
}

type adminPoolDetail struct {
	Name      string `json:"name"`
	Username  string `json:"username"`
	Comment   string `json:"comment"`
	Cluster   string `json:"cluster"`
	Managed   bool   `json:"managed"`
	CreatedAt string `json:"createdAt"`
	Quota     struct {
		Used    int `json:"used"`
		Allowed int `json:"allowed"`
	} `json:"quota"`
	VMs []struct {
		VMID   int    `json:"vmid"`
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"vms"`
	Activity []adminPoolActivityEntry `json:"activity"`
}

type adminPoolActivityEntry struct {
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_DetailManagedPool(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	create := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-d","comment":"detail test"}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", create.Code, create.Body.String())
	}

	rec := adminPoolsRequest(t, handler.ServeDetail, http.MethodGet, "/api/v1/admin/pools/pvmss-team-d?cluster=default", cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", rec.Code, rec.Body.String())
	}
	var detail adminPoolDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Name != "pvmss-team-d" || detail.Username != "pvmss-team-d@pve" || detail.Comment != "detail test" {
		t.Fatalf("identity = %+v", detail)
	}
	if !detail.Managed || detail.CreatedAt == "" {
		t.Fatalf("managed marker = %+v", detail)
	}
	if detail.Cluster != auditTestCluster {
		t.Fatalf("cluster = %q", detail.Cluster)
	}
	if len(detail.VMs) != 0 || detail.Quota.Used != 0 {
		t.Fatalf("new pool should be empty: %+v", detail)
	}
	created := slices.ContainsFunc(detail.Activity, func(entry adminPoolActivityEntry) bool {
		return entry.Action == "admin.pools.create"
	})
	if !created {
		t.Fatalf("activity should include the pool creation: %+v", detail.Activity)
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_DetailUnmanagedPool(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPoolsRequest(t, handler.ServeDetail, http.MethodGet, "/api/v1/admin/pools/"+pvemock.PoolAlice+"?cluster=default", cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", rec.Code, rec.Body.String())
	}
	var detail adminPoolDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Managed {
		t.Fatalf("alice pool should be unmanaged: %+v", detail)
	}
	if len(detail.VMs) != 7 {
		t.Fatalf("members = %d, want 7", len(detail.VMs))
	}
	if detail.Quota.Used != 7 {
		t.Fatalf("quota used = %d, want 7", detail.Quota.Used)
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_DetailNotFound(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPoolsRequest(t, handler.ServeDetail, http.MethodGet, "/api/v1/admin/pools/pool-nope?cluster=default", cookie, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ResetPasswordRotatesPoolUser(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-r"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}

	rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-r/password?cluster=default", cookie, `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d: %s", rec.Code, rec.Body.String())
	}
	var rotated struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rotated); err != nil {
		t.Fatalf("decode reset: %v", err)
	}
	if rotated.Username != "pvmss-team-r@pve" || len(rotated.Password) < 8 {
		t.Fatalf("rotated = %+v, want pvmss-team-r@pve with a generated password", rotated)
	}
	if _, err := clustertest.For(t).Authenticate(context.Background(), rotated.Username, rotated.Password); err != nil {
		t.Fatalf("generated password does not authenticate: %v", err)
	}

	rec = adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-r/password?cluster=default", cookie, `{"password":"supplied-secret-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual reset status = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := clustertest.For(t).Authenticate(context.Background(), rotated.Username, "supplied-secret-1"); err != nil {
		t.Fatalf("supplied password does not authenticate: %v", err)
	}
	if _, err := clustertest.For(t).Authenticate(context.Background(), rotated.Username, rotated.Password); err == nil {
		t.Fatal("previous password still authenticates after rotation")
	}
}

// An absent password requests a generated secret.
//
//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ResetPasswordEmptyBody(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-b"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}

	rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-b/password?cluster=default", cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d: %s", rec.Code, rec.Body.String())
	}
	var rotated struct {
		Password string `json:"password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rotated); err != nil {
		t.Fatalf("decode reset: %v", err)
	}
	if len(rotated.Password) < 8 {
		t.Fatalf("empty body should generate a password, got %q", rotated.Password)
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ResetPasswordInternalError(t *testing.T) {
	handler, authHandler, st := newAdminPoolsHandlerWithStore(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-e"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-e/password?cluster=default", cookie, `{}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got, _ := body["code"].(string); got != "internal_error" {
		t.Fatalf("code = %q, want internal_error", got)
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ResetPasswordGuards(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	admin := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", admin, `{"name":"team-g"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}

	alice := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)
	if rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-g/password?cluster=default", alice, `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d, want 403", rec.Code)
	}

	for _, tc := range []struct {
		name string
		path string
		body string
		want int
		code string
	}{
		{name: "unmanaged pool", path: "/api/v1/admin/pools/" + pvemock.PoolAlice + "/password?cluster=default", body: `{}`, want: http.StatusConflict, code: "not_managed"},
		{name: "unknown pool", path: "/api/v1/admin/pools/pool-nope/password?cluster=default", body: `{}`, want: http.StatusNotFound, code: "not_found"},
		{name: "weak supplied password", path: "/api/v1/admin/pools/pvmss-team-g/password?cluster=default", body: `{"password":"short"}`, want: http.StatusBadRequest, code: "weak_password"},
		{name: "broken JSON body", path: "/api/v1/admin/pools/pvmss-team-g/password?cluster=default", body: `{"password":`, want: http.StatusBadRequest, code: "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, tc.path, admin, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got, _ := body["code"].(string); got != tc.code {
				t.Fatalf("code = %q, want %q", got, tc.code)
			}
		})
	}
}

// The pool user may have been deleted directly in Proxmox.
//
//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ResetPasswordRecreatesMissingUser(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-m"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := clustertest.For(t).DeleteUser(context.Background(), "pvmss-team-m@pve"); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	aclCalls := func() int {
		count := 0
		for _, call := range clustertest.For(t).Writes() {
			if call.Path == "/access/acl" && call.Form.Get("users") == "pvmss-team-m@pve" {
				count++
			}
		}
		return count
	}
	before := aclCalls()

	rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-m/password?cluster=default", cookie, `{"password":"repaired-secret-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := clustertest.For(t).Authenticate(context.Background(), "pvmss-team-m@pve", "repaired-secret-1"); err != nil {
		t.Fatalf("recreated user does not authenticate: %v", err)
	}
	if got := aclCalls(); got != before+1 {
		t.Fatalf("set_acl calls = %d, want %d - reset must re-grant the pool ACL", got, before+1)
	}
}

// The audit row must record the rotation without exposing the new password.
//
//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_ResetPasswordAuditOmitsPassword(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-a"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	rec := adminPoolsRequest(t, handler.ServeResetPassword, http.MethodPut, "/api/v1/admin/pools/pvmss-team-a/password?cluster=default", cookie, `{"password":"audit-secret-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d: %s", rec.Code, rec.Body.String())
	}

	detail := adminPoolsRequest(t, handler.ServeDetail, http.MethodGet, "/api/v1/admin/pools/pvmss-team-a?cluster=default", cookie, "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", detail.Code, detail.Body.String())
	}
	var payload adminPoolDetail
	if err := json.Unmarshal(detail.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	for _, entry := range payload.Activity {
		if entry.Action != "admin.pools.password_reset" {
			continue
		}
		if strings.Contains(entry.Detail, "audit-secret-1") {
			t.Fatalf("audit detail leaks the password: %s", entry.Detail)
		}
		return
	}
	t.Fatalf("activity lacks a password_reset entry: %+v", payload.Activity)
}

// listAdminPools issues a GET to the admin pools list endpoint and decodes the
// response. Extracted from TestAdminPools_ListExposesManagedFlag to keep its
// cyclomatic complexity under the gocyclo threshold.
func listAdminPools(t *testing.T, handler *httpapi.AdminPools, cookie *http.Cookie, path string) []adminPoolSummary {
	t.Helper()

	rec := adminPoolsRequest(t, handler.ServeList, http.MethodGet, path, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", rec.Code, rec.Body.String())
	}

	var rows []adminPoolSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode list: %v", err)
	}

	return rows
}

func newAdminPoolsHandler(t *testing.T) (*httpapi.AdminPools, *httpapi.Auth) {
	t.Helper()
	handler, authHandler, _ := newAdminPoolsHandlerWithStore(t)
	return handler, authHandler
}

// newAdminPoolsHandlerWithStore additionally returns the handler's store so a
// test can break it (close) and exercise the internal_error mapping.
func newAdminPoolsHandlerWithStore(t *testing.T) (*httpapi.AdminPools, *httpapi.Auth, *store.Store) {
	t.Helper()
	authHandler := newAuthHandler(t)
	client := clustertest.For(t)
	st := newAdminStore(t)
	provider := vmCreateClientProvider{clients: map[string]cluster.Client{auditTestCluster: client}}
	registry := inventory.NewRegistry(provider, time.Hour, slog.Default())
	if _, err := registry.Refresh(t.Context(), auditTestCluster); err != nil {
		t.Fatal(err)
	}
	projection, err := registry.Projection(auditTestCluster)
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewAdminPoolsWithRegistry(httpapi.AdminPoolsRegistryDeps{Auth: authHandler, Clients: provider, Source: registry, Audit: st, Store: st, Policy: testPolicyService(st, projection), Log: slog.Default()})
	return handler, authHandler, st
}

func adminPoolsRequest(t *testing.T, handler http.HandlerFunc, method, path string, cookie *http.Cookie, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for index, part := range parts {
		if part != "pools" || index+1 >= len(parts) {
			continue
		}
		name := parts[index+1]
		if idx := strings.IndexByte(name, '?'); idx >= 0 {
			name = name[:idx]
		}
		request.SetPathValue("name", name)
		break
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}

func handlerForMethod(handler *httpapi.AdminPools, method string) http.HandlerFunc {
	switch method {
	case http.MethodGet:
		return handler.ServeList
	case http.MethodPost:
		return handler.ServeCreate
	default:
		return handler.ServeDelete
	}
}

func TestAdminPools_UpdateComment(t *testing.T) {
	handler, authHandler := newAdminPoolsHandler(t)
	cookie := adminCookie(t, authHandler)

	if rec := adminPoolsRequest(t, handler.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"name":"team-c"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}
	update := adminPoolsRequest(t, handler.ServeUpdate, http.MethodPatch, "/api/v1/admin/pools/pvmss-team-c?cluster=default", cookie, `{"comment":"  equipe C  "}`)
	if update.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", update.Code, update.Body.String())
	}
	rows := listAdminPools(t, handler, cookie, "/api/v1/admin/pools?cluster=default&search=pvmss-team-c")
	if len(rows) != 1 || rows[0].Comment != "equipe C" {
		t.Fatalf("rows = %+v", rows)
	}

	invalid := adminPoolsRequest(t, handler.ServeUpdate, http.MethodPatch, "/api/v1/admin/pools/pvmss-team-c?cluster=default", cookie, `{"comment":"a\nb"}`)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d", invalid.Code)
	}
	missing := adminPoolsRequest(t, handler.ServeUpdate, http.MethodPatch, "/api/v1/admin/pools/pool-nope?cluster=default", cookie, `{"comment":"x"}`)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d", missing.Code)
	}
}

func TestAdminPools_DeleteRefreshesOnlySelectedCluster(t *testing.T) {
	authHandler := newAuthHandler(t)
	st := newAdminStore(t)
	provider := vmCreateClientProvider{clients: map[string]cluster.Client{
		auditTestCluster: clustertest.New(t),
		"secondary":      clustertest.New(t),
	}}
	registry := inventory.NewRegistry(provider, time.Hour, slog.Default())
	for _, name := range provider.List() {
		if _, err := registry.Refresh(t.Context(), name); err != nil {
			t.Fatalf("refresh %s: %v", name, err)
		}
	}
	before := registry.All()
	for name, idx := range before {
		if len(idx.ByPool[pvemock.PoolAlice]) == 0 {
			t.Fatalf("empty fixture pool on %s", name)
		}
	}
	if err := st.RegisterManagedPool(t.Context(), "secondary", pvemock.PoolAlice); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewAdminPoolsWithRegistry(httpapi.AdminPoolsRegistryDeps{
		Auth:    authHandler,
		Clients: provider,
		Source:  registry,
		Audit:   st,
		Store:   st,
		Log:     slog.Default(),
	})
	rec := adminPoolsRequest(t, handler.ServeDelete, http.MethodDelete,
		"/api/v1/admin/pools/"+pvemock.PoolAlice+"?cluster=secondary", adminCookie(t, authHandler), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", rec.Code, rec.Body.String())
	}
	after := registry.All()
	if after[auditTestCluster] != before[auditTestCluster] {
		t.Error("default cluster projection changed")
	}
	if members := after["secondary"].ByPool[pvemock.PoolAlice]; len(members) != 0 {
		t.Errorf("secondary projection still has %d pool members", len(members))
	}
}

//nolint:paralleltest // serial: shared fake fixtures
func TestAdminPools_DetailSSOActivity(t *testing.T) {
	handler, authHandler, st := newAdminPoolsHandlerWithStore(t)
	const owner = "activity@oidc"
	clustertest.For(t).AddUsers(owner)
	name, err := pools.EnsureForSSO(t.Context(), clustertest.For(t), st, auditTestCluster, owner)
	if err != nil {
		t.Fatal(err)
	}
	st.RecordAction(t.Context(), owner, auditTestCluster, 101, "vm.start")

	rec := adminPoolsRequest(t, handler.ServeDetail, http.MethodGet, "/api/v1/admin/pools/"+name+"?cluster=default", adminCookie(t, authHandler), "")
	var detail adminPoolDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(detail.Activity, func(entry adminPoolActivityEntry) bool {
		return entry.Actor == owner && entry.Action == "vm.start"
	}) {
		t.Fatalf("missing SSO activity: %s", rec.Body.String())
	}
}

func TestGrantExistingPool(t *testing.T) {
	h, login, st := newAdminPoolsHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp", "staff", "pam", "zitadel")
	cookie := adminCookie(t, login)
	client := clustertest.For(t)
	user, err := client.EnsurePoolUser(t.Context(), "linked", "original")
	if err != nil {
		t.Fatal(err)
	}
	grant := func() *httptest.ResponseRecorder {
		return adminPoolsRequest(t, h.ServeCreate, http.MethodPost, "/api/v1/admin/pools", cookie, `{"username":"linked@pve"}`)
	}
	res := grant()
	if res.Code != 201 || strings.Contains(res.Body.String(), "password") {
		t.Fatalf("grant: %d %s", res.Code, res.Body)
	}
	if res = grant(); res.Code != 409 {
		t.Fatalf("duplicate: %d", res.Code)
	}
	const path = "/api/v1/admin/pools/pvmss-linked-pve"
	detail := adminPoolsRequest(t, h.ServeDetail, http.MethodGet, path, cookie, "")
	if detail.Code != 200 || !strings.Contains(detail.Body.String(), user) {
		t.Fatal(detail.Body)
	}
	reset := adminPoolsRequest(t, h.ServeResetPassword, http.MethodPut, path+"/password", cookie, "{}")
	if reset.Code < 400 {
		t.Fatal("linked reset allowed")
	}
	deleted := adminPoolsRequest(t, h.ServeDelete, http.MethodDelete, path, cookie, "")
	if deleted.Code != 200 {
		t.Fatal(deleted.Body)
	}
	if _, err := client.Authenticate(t.Context(), user, "original"); err != nil {
		t.Fatal(err)
	}
}

func TestGrantDirectory(t *testing.T) {
	h, login, st := newAdminPoolsHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp", "staff", "pam", "zitadel")
	clustertest.For(t).AddUsers("free@pve")
	cookie := adminCookie(t, login)
	const path = "/api/v1/admin/pools"
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"username":"admin@pve"}`, 403},
		{`{"username":"missing@pve","register":true}`, 400},
		{`{"username":"nobody@corp"}`, 400},
		{`{"username":"alice@unknown","register":true}`, 400},
		{`{"username":"one,two@corp","register":true}`, 400},
		{`{"username":"sam@corp","register":true}`, 201},
		{`{"username":"sam@staff","register":true}`, 201},
		{`{"username":"sam@corp"}`, 409},
	} {
		res := adminPoolsRequest(t, h.ServeCreate, http.MethodPost, path, cookie, tc.body)
		if res.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.body, res.Code, res.Body)
		}
	}
	res := adminPoolsRequest(t, h.ServeCandidates, http.MethodGet, path+"/candidates?cluster=default&realm=pve", cookie, "")
	if res.Code != 200 || strings.Contains(res.Body.String(), "admin@pve") || strings.Contains(res.Body.String(), "alice@pve") || !strings.Contains(res.Body.String(), "free@pve") {
		t.Fatal(res.Body)
	}
}
