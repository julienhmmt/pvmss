package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"strings"
	"testing"
)

type realmRegistry struct{ vmCreateClientProvider }

func (realmRegistry) Add(context.Context, store.ClusterRow) error    { return nil }
func (realmRegistry) Update(context.Context, store.ClusterRow) error { return nil }
func (realmRegistry) Remove(string)                                  {}
func (r realmRegistry) NewClient(context.Context, store.ClusterRow) (cluster.Client, error) {
	return r.Client(auditTestCluster)
}

type accountsClient struct {
	*clustertest.Cluster
	accounts map[string]bool
	err      error
}

func (c accountsClient) Accounts(context.Context) (map[string]bool, error) { return c.accounts, c.err }

type grantReview struct {
	t      *testing.T
	st     *store.Store
	admin  *httpapi.AdminClusters
	cookie *http.Cookie
	client *accountsClient
}

func newGrantReview(t *testing.T) grantReview {
	t.Helper()

	handler, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp")

	for pool, user := range map[string]string{poolOK: "ok@corp", "pool-off": "off@corp", "pool-gone": "gone@corp", "pool-other": "other@corp"} {
		if err := st.RegisterSSOPool(t.Context(), auditTestCluster, pool, user); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := st.RequireRealmReview(t.Context(), auditTestCluster, "corp"); err != nil {
		t.Fatal(err)
	}

	client := &accountsClient{Cluster: clustertest.For(t), accounts: map[string]bool{"ok@corp": true, "off@corp": false, "other@corp": true}}
	admin := httpapi.NewAdminClusters(handler, st, realmRegistry{vmCreateClientProvider{clients: map[string]cluster.Client{auditTestCluster: client}}}, nil, slog.Default())

	return grantReview{t: t, st: st, admin: admin, cookie: adminCookie(t, handler), client: client}
}

func (g grantReview) call(serve http.HandlerFunc, pool, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequestWithContext(g.t.Context(), http.MethodPost, "/", strings.NewReader(body))
	request.SetPathValue("name", auditTestCluster)
	request.SetPathValue("realm", "corp")
	request.SetPathValue("pool", pool)
	request.AddCookie(g.cookie)

	response := httptest.NewRecorder()
	serve(response, request)

	return response
}

func (g grantReview) statuses() map[string]string {
	g.t.Helper()

	var rows []struct{ Pool, Status string }
	if err := json.Unmarshal(g.call(g.admin.ServeRealmGrants, "", "").Body.Bytes(), &rows); err != nil {
		g.t.Fatal(err)
	}

	result := map[string]string{}
	for _, row := range rows {
		result[row.Pool] = row.Status
	}

	return result
}

func (g grantReview) grants() []store.ManagedPool {
	g.t.Helper()

	rows, err := g.st.ManagedPools(g.t.Context(), auditTestCluster)
	if err != nil {
		g.t.Fatal(err)
	}

	return rows
}

//nolint:paralleltest // shared fake cluster
func TestRealmGrantReviewBlocksUnverifiedOwners(t *testing.T) {
	g := newGrantReview(t)

	got := g.statuses()
	for pool, status := range map[string]string{poolOK: statusPending, "pool-off": "account_disabled", "pool-gone": "orphaned"} {
		if got[pool] != status {
			t.Errorf("%s status = %q, want %q", pool, got[pool], status)
		}
	}

	for pool, body := range map[string]string{"pool-off": confirmed, "pool-gone": confirmed, poolOK: `{}`} {
		if code := g.call(g.admin.ServeRealmApprove, pool, body).Code; code < http.StatusBadRequest {
			t.Errorf("approved %s with %s: %d", pool, body, code)
		}
	}

	g.client.err = errors.New("outage")

	if code := g.call(g.admin.ServeRealmApprove, poolOK, confirmed).Code; code != http.StatusServiceUnavailable {
		t.Errorf("approval during outage = %d", code)
	}

	if status := g.statuses()["pool-gone"]; status != "unverifiable" {
		t.Errorf("outage status = %q", status)
	}
}

//nolint:paralleltest // shared fake cluster
func TestRealmGrantApprovalIsIndividual(t *testing.T) {
	g := newGrantReview(t)
	before := g.grants()

	if code := g.call(g.admin.ServeRealmApprove, poolOK, confirmed).Code; code != http.StatusNoContent {
		t.Fatalf("approval = %d", code)
	}

	if got := g.statuses(); got[poolOK] != "approved" || got["pool-other"] != statusPending {
		t.Errorf("after approval: %v", got)
	}

	for i, after := range g.grants() {
		if after.CreatedAt != before[i].CreatedAt || after.SSOUser != before[i].SSOUser {
			t.Errorf("approval rewrote grant %v", after)
		}
	}
}

const (
	fakeRealmPVE  = "pve"
	poolOK        = "pool-ok"
	statusPending = "pending"
	confirmed     = `{"confirmOwnership":true}`
)

type survivingACL struct{ *clustertest.Cluster }

func (survivingACL) Authenticate(_ context.Context, username, _ string) (cluster.Identity, error) {
	return cluster.Identity{Username: username, Pool: poolOK}, nil
}

func TestRecreatedRealmKeepsGrantSuspendedUntilApproved(t *testing.T) {
	t.Parallel()

	_, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp")

	if err := st.RegisterSSOPool(t.Context(), auditTestCluster, poolOK, "sam@corp"); err != nil {
		t.Fatal(err)
	}

	sessions, err := auth.NewSessionManager(st, testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	handler := httpapi.NewAuthWithRegistry(singleClientProvider(survivingACL{clustertest.For(t)}), st, sessions, "", slog.Default())
	login := func() int {
		return serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"sam@corp","password":"secret"}`).Code
	}

	if code := login(); code != http.StatusOK {
		t.Fatalf("granted login = %d", code)
	}

	// The realm disappears, comes back, and is switched on again.
	if _, err := st.ReconcileRealms(t.Context(), auditTestCluster, map[string]string{fakeRealmPVE: fakeRealmPVE}); err != nil {
		t.Fatal(err)
	}

	openRealms(t, st, auditTestCluster, "corp")

	if code := login(); code != http.StatusForbidden {
		t.Fatalf("login before review = %d", code)
	}

	if err := st.ApproveGrant(t.Context(), auditTestCluster, poolOK, 1); err != nil {
		t.Fatal(err)
	}

	if code := login(); code != http.StatusOK {
		t.Fatalf("login after review = %d", code)
	}
}

type shrunkDirectory struct{ *clustertest.Cluster }

func (shrunkDirectory) Realms(context.Context) (map[string]string, error) {
	return map[string]string{fakeRealmPVE: fakeRealmPVE}, nil
}

func TestRealmClosedByDiscoveryIsAudited(t *testing.T) {
	t.Parallel()

	handler, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp")

	registry := realmRegistry{vmCreateClientProvider{clients: map[string]cluster.Client{auditTestCluster: shrunkDirectory{clustertest.For(t)}}}}
	admin := httpapi.NewAdminClusters(handler, st, registry, nil, slog.Default())
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.SetPathValue("name", auditTestCluster)
	request.AddCookie(adminCookie(t, handler))
	admin.ServeRealmList(httptest.NewRecorder(), request)

	var rows int

	err := st.DB().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM audit_log WHERE action = 'admin.clusters.realm_closed' AND detail LIKE '%corp%'").Scan(&rows)
	if err != nil || rows != 1 {
		t.Fatalf("audit rows = %d, %v", rows, err)
	}
}

//nolint:paralleltest // shared fake cluster
func TestRealmReviewSuspendsApprovedGrantsAgain(t *testing.T) {
	g := newGrantReview(t)

	if code := g.call(g.admin.ServeRealmApprove, poolOK, confirmed).Code; code != http.StatusNoContent {
		t.Fatalf("approval = %d", code)
	}

	sessions, err := auth.NewSessionManager(g.st, testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	login := httpapi.NewAuthWithRegistry(singleClientProvider(survivingACL{clustertest.For(t)}), g.st, sessions, "", slog.Default())
	if res := serveJSON(login.Login, "/api/v1/auth/login", `{"username":"ok@corp","password":"secret"}`); res.Code != http.StatusOK {
		t.Fatalf("login before review = %d %s", res.Code, res.Body.String())
	}

	res := g.call(g.admin.ServeRealmReview, "", "")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"sessionsEnded":1`) {
		t.Fatalf("review = %d %s", res.Code, res.Body.String())
	}

	if code := serveJSON(login.Login, "/api/v1/auth/login", `{"username":"ok@corp","password":"secret"}`).Code; code != http.StatusForbidden {
		t.Errorf("login after review = %d", code)
	}

	if got := g.statuses()[poolOK]; got != statusPending {
		t.Errorf("status after review = %q, want %q", got, statusPending)
	}

	var audited int

	err = g.st.DB().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM audit_log WHERE action = 'admin.clusters.realm_review'").Scan(&audited)
	if err != nil || audited != 1 {
		t.Errorf("audit rows = %d, %v", audited, err)
	}

	for _, realm := range []string{fakeRealmPVE, "unknown"} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		request.SetPathValue("name", auditTestCluster)
		request.SetPathValue("realm", realm)
		request.AddCookie(g.cookie)

		response := httptest.NewRecorder()
		g.admin.ServeRealmReview(response, request)

		if response.Code != http.StatusConflict {
			t.Errorf("review of %s = %d %s", realm, response.Code, response.Body.String())
		}
	}
}
