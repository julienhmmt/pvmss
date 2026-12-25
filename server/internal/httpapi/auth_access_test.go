//nolint:paralleltest // tests share the fake cluster state
package httpapi_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"slices"
	"strings"
	"testing"
)

// A Proxmox account is not a PVMSS account: only an assigned pool opens a session.
func TestAuth_Login_NeedsAnAssignedPool(t *testing.T) {
	clustertest.New(t)

	_, st := newAuthHandlerWithStore(t)
	client := clustertest.For(t)

	sessions, err := auth.NewSessionManager(st, testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	handler := httpapi.NewAuthWithRegistry(singleClientProvider(client), st, sessions, "", slog.New(slog.DiscardHandler))

	// "juju" was made in Proxmox, with a pool and ACL PVMSS knows nothing about.
	if _, err := client.EnsurePoolUser(t.Context(), "juju", "juju-secret"); err != nil {
		t.Fatal(err)
	}

	if err := client.CreatePool(t.Context(), "pvmss-juju", ""); err != nil {
		t.Fatal(err)
	}

	if err := client.SetPoolACL(t.Context(), "juju@pve", "pvmss-juju", "PVMSSUser"); err != nil {
		t.Fatal(err)
	}

	login := func() (int, string, int) {
		res := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"juju","password":"juju-secret"}`)
		return res.Code, res.Body.String(), len(res.Result().Cookies())
	}

	if code, body, cookies := login(); code != http.StatusForbidden || !strings.Contains(body, "no_pool_access") || cookies != 0 {
		t.Fatalf("unassigned: %d %s cookies=%d", code, body, cookies)
	}

	// The record names someone else: still no access.
	if err := st.RegisterSSOPool(t.Context(), "default", "pvmss-juju", "other@pve"); err != nil {
		t.Fatal(err)
	}

	if code, body, _ := login(); code != http.StatusForbidden {
		t.Fatalf("someone else's pool: %d %s", code, body)
	}

	if err := st.RegisterSSOPool(t.Context(), "default", "pvmss-juju", "juju@pve"); err != nil {
		t.Fatal(err)
	}

	if code, body, _ := login(); code != http.StatusOK {
		t.Fatalf("assigned: %d %s", code, body)
	}
}

func TestAuth_Realms_PasswordRealmsOnly(t *testing.T) {
	res := httptest.NewRecorder()
	newAuthHandler(t).ServeRealms(res, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/auth/realms", nil))

	if got := strings.TrimSpace(res.Body.String()); res.Code != http.StatusOK || got != `[{"name":"corp","type":"ad"},{"name":"pam","type":"pam"},{"name":"pve","type":"pve"},{"name":"staff","type":"ldap"}]` {
		t.Fatalf("realms = %d %s", res.Code, got)
	}
}

type realmAttempts struct {
	*clustertest.Cluster
	attempts []string
}

func (c *realmAttempts) Authenticate(_ context.Context, username, _ string) (cluster.Identity, error) {
	c.attempts = append(c.attempts, username)
	return cluster.Identity{}, cluster.ErrNotFound
}

func TestAuth_ExternalRealmUsesExactIdentity(t *testing.T) {
	_, st := newAuthHandlerWithStore(t)
	openRealms(t, st, auditTestCluster, "corp", "staff", "pam")

	sessions, err := auth.NewSessionManager(st, testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"sam@corp", "sam@staff", "sam@pam"} {
		client := &realmAttempts{Cluster: clustertest.For(t)}
		handler := httpapi.NewAuthWithRegistry(singleClientProvider(client), st, sessions, "", slog.New(slog.DiscardHandler))

		res := serveJSON(handler.Login, "/api/v1/auth/login", `{"username":"`+id+`","password":"wrong"}`)
		if res.Code != http.StatusUnauthorized || len(res.Result().Cookies()) != 0 || !slices.Equal(client.attempts, []string{id}) {
			t.Errorf("%s: status=%d attempts=%v", id, res.Code, client.attempts)
		}
	}
}
