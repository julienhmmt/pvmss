package cluster

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// TestProxmoxOwnedPool_ACLFallback: a non-@pve identity (OIDC, LDAP) is bound
// to the PVMSS pool its user ACL points at, never to an inherited or
// unrelated grant.
func TestProxmoxOwnedPool_ACLFallback(t *testing.T) {
	t.Parallel()

	const user = "alice@zitadel"

	cases := []struct {
		name   string
		acl    string
		status int
		want   string
	}{
		{name: "match", acl: `[{"path":"/pool/pvmss-alice","ugid":"alice@zitadel","type":"user","roleid":"PVMSSUser"}]`, want: "pvmss-alice"},
		{name: "no acl", acl: `[]`, want: ""},
		{name: "two pools first by name", acl: `[{"path":"/pool/pvmss-zed","ugid":"alice@zitadel","type":"user","roleid":"PVMSSUser"},{"path":"/pool/pvmss-bob","ugid":"alice@zitadel","type":"user","roleid":"PVMSSUser"}]`, want: "pvmss-bob"},
		{name: "non pvmss pool ignored", acl: `[{"path":"/pool/lab","ugid":"alice@zitadel","type":"user","roleid":"PVMSSUser"}]`, want: ""},
		{name: "other role ignored", acl: `[{"path":"/pool/pvmss-alice","ugid":"alice@zitadel","type":"user","roleid":"PVEAuditor"}]`, want: ""},
		{name: "group grant ignored", acl: `[{"path":"/pool/pvmss-alice","ugid":"alice@zitadel","type":"group","roleid":"PVMSSUser"}]`, want: ""},
		{name: "other user ignored", acl: `[{"path":"/pool/pvmss-bob","ugid":"bob@zitadel","type":"user","roleid":"PVMSSUser"}]`, want: ""},
		{name: "proxmox error", status: http.StatusInternalServerError, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
				mux.HandleFunc("GET /api2/json/access/acl", func(w http.ResponseWriter, _ *http.Request) {
					if tc.status != 0 {
						w.WriteHeader(tc.status)
						return
					}

					writeJSONFixture(t, w, `{"data":`+tc.acl+`}`)
				})
			})
			p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

			got, err := proxmoxOwnedPool(context.Background(), p.rest(), user)
			if errors.Is(err, ErrPoolLookup) != (tc.status != 0) {
				t.Fatalf("proxmoxOwnedPool: %v", err)
			}

			if got != tc.want {
				t.Fatalf("pool = %q, want %q", got, tc.want)
			}
		})
	}
}

// An @pve account only gets a pool its own ACL grants, never one that merely shares its name.
func TestProxmoxOwnedPool_PVEBoundByACL(t *testing.T) {
	t.Parallel()

	grant := func(user, pool string) string {
		return `{"path":"/pool/` + pool + `","ugid":"` + user + `","type":"user","roleid":"PVMSSUser"}`
	}
	cases := []struct{ name, user, acl, want string }{
		{"linked", "bob@pve", grant("bob@pve", "pvmss-bob-pve"), "pvmss-bob-pve"},
		{"name of someone else's pool", "pvmss-x-pve@pve", grant("x@pve", "pvmss-x-pve"), ""},
		{"own name preferred", "pvmss-zed@pve", grant("pvmss-zed@pve", "pvmss-abc") + "," + grant("pvmss-zed@pve", "pvmss-zed"), "pvmss-zed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
				mux.HandleFunc("GET /api2/json/access/acl", func(w http.ResponseWriter, _ *http.Request) {
					writeJSONFixture(t, w, `{"data":[`+tc.acl+`]}`)
				})
			})
			p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

			got, err := proxmoxOwnedPool(context.Background(), p.rest(), tc.user)
			if err != nil || got != tc.want {
				t.Fatalf("pool = %q, err = %v, want %q", got, err, tc.want)
			}
		})
	}
}
