package httpapi_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"strings"
	"testing"
)

// openRealms discovers the mock realms and switches the named ones on.
func openRealms(t *testing.T, st *store.Store, key string, names ...string) {
	t.Helper()

	if _, err := st.RealmPolicy(t.Context(), key); err != nil {
		row := store.ClusterRow{Name: key, URL: "https://pve.invalid:8006", TokenID: "pvmss@pve!test", TokenSecret: "secret"} //nolint:gosec // G101: test fixture
		if err := st.CreateCluster(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}

	found, err := clustertest.For(t).Realms(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.ReconcileRealms(t.Context(), key, found); err != nil {
		t.Fatal(err)
	}

	for _, name := range names {
		if _, err := st.SetRealmEnabled(t.Context(), key, name, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRealmPolicyRejectsStaleSSOHandshake(t *testing.T) {
	t.Parallel()

	handler, st := newAuthHandlerWithStore(t)
	if err := st.SetClusterOIDCRealm(t.Context(), auditTestCluster, "zitadel"); err != nil {
		t.Fatal(err)
	}

	openRealms(t, st, auditTestCluster, "zitadel")

	start := oidcStart(handler, "cluster="+auditTestCluster)

	if _, err := st.SetRealmEnabled(t.Context(), auditTestCluster, "zitadel", false); err != nil {
		t.Fatal(err)
	}

	if _, err := st.SetRealmEnabled(t.Context(), auditTestCluster, "zitadel", true); err != nil {
		t.Fatal(err)
	}

	response := oidcCallback(handler, start.Header().Get("Location"), start.Result().Cookies())
	if findCookie(response, "pvmss_session") != nil {
		t.Fatalf("stale handshake opened a session: %s", response.Header().Get("Location"))
	}
}

func TestRealmPolicyHidesAndRefusesDisabledRealm(t *testing.T) {
	t.Parallel()

	handler, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp")

	list := httptest.NewRecorder()
	handler.ServeRealms(list, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/auth/realms?cluster="+auditTestCluster, nil))

	if got := list.Body.String(); got != `[{"name":"corp","type":"ad"},{"name":"pve","type":"pve"}]` {
		t.Fatalf("realms = %s", got)
	}

	response := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"admin@pam","password":"pvmss-admin"}`)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("disabled realm login = %d: %s", response.Code, response.Body.String())
	}
}

func TestRealmEndpointsRequireLocalAdmin(t *testing.T) {
	t.Parallel()

	handler, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster)
	admin := httpapi.NewAdminClusters(handler, st, nil, nil, slog.Default())
	login := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"admin","password":"pvmss-admin"}`)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/admin/clusters/"+auditTestCluster+"/realms", nil)
	for _, c := range login.Result().Cookies() {
		request.AddCookie(c)
	}

	response := httptest.NewRecorder()
	admin.ServeRealmList(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("Proxmox admin = %d: %s", response.Code, response.Body.String())
	}
}

func TestRealmPolicyHidesClosedSSOButton(t *testing.T) {
	t.Parallel()

	handler, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster)

	if err := st.SetClusterOIDCRealm(t.Context(), auditTestCluster, "zitadel"); err != nil {
		t.Fatal(err)
	}

	list := httptest.NewRecorder()
	handler.ServeClusters(list, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/auth/clusters", nil))

	if strings.Contains(list.Body.String(), "zitadel") {
		t.Fatalf("disabled SSO realm offered: %s", list.Body.String())
	}
}
