package cluster

import (
	"net/http"
	"testing"
)

func TestSelfServiceBlocked(t *testing.T) {
	t.Parallel()

	const emptyRoot = `{"/":{}}`
	for _, tc := range []struct {
		name, perms, acl string
		blocked, failed  bool
	}{
		{"ordinary", emptyRoot, "[]", false, false},
		{"custom nonpropagating", `{"/":{"Permissions.Modify":0}}`, "[]", true, false},
		{"administrator", emptyRoot, `[{"path":"/","type":"user","ugid":"alice@corp","roleid":"Administrator"}]`, true, false},
		{"group", emptyRoot, `[{"path":"/","type":"group","ugid":"ops","roleid":"PVEAdmin"}]`, true, false},
		{"other realm", emptyRoot, `[{"path":"/","type":"user","ugid":"alice@pam","roleid":"PVEAdmin"}]`, false, false},
		{"missing root", "{}", "[]", false, true},
		{"missing ACL", emptyRoot, "null", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newProxmoxTestServer(t, func(m *http.ServeMux) {
				m.HandleFunc("GET /api2/json/access/permissions", func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Query().Get("userid") != "alice@corp" || r.URL.Query().Get("path") != "/" {
						t.Error("wrong permission target")
					}

					writeJSONFixture(t, w, `{"data":`+tc.perms+"}")
				})
				m.HandleFunc("GET /api2/json/access/acl", func(w http.ResponseWriter, _ *http.Request) { writeJSONFixture(t, w, `{"data":`+tc.acl+"}") })
				m.HandleFunc("GET /api2/json/access/users/alice@corp", func(w http.ResponseWriter, _ *http.Request) { writeJSONFixture(t, w, `{"data":{"groups":["ops"]}}`) })
			})
			p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

			blocked, err := p.SelfServiceBlocked(t.Context(), "alice@corp")
			if blocked != tc.blocked || (err != nil) != tc.failed {
				t.Fatalf("blocked=%v err=%v", blocked, err)
			}
		})
	}
}
