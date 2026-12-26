package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"strings"
	"testing"
)

const (
	templatePath9000 = "/api/v1/admin/templates/default/9000"
	templatePath9001 = "/api/v1/admin/templates/default/9001"
	templateListPath = "/api/v1/admin/templates?cluster=default"
	templateUpdate   = `{"name":"debian-12","description":"  Pour les stages\n","sockets":1,"cores":4,"memoryMB":4096}`
	// alpineTemplate is on a storage whose linked clones need the template.
	alpineTemplate = "alpine-appliance"
)

func listTemplates(t *testing.T, handler *httpapi.AdminCatalog, authHandler *httpapi.Auth, cookie *http.Cookie) []adminTemplateDTO {
	t.Helper()

	list := adminGet(t, handler, authHandler, cookie, templateListPath)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", list.Code, list.Body.String())
	}

	var templates []adminTemplateDTO
	if err := json.Unmarshal(list.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode: %v", err)
	}

	return templates
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()

	if rec.Code != status || !strings.Contains(rec.Body.String(), code) {
		t.Fatalf("got %d %s, want %d %q", rec.Code, rec.Body.String(), status, code)
	}
}

// An edit reaches Proxmox and lifts the values an earlier version pinned.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_UpdateWritesToProxmox(t *testing.T) {
	handler, authHandler, st := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	values := store.TemplateValues{Node: pvemock.Node02, Name: "Pinned name", DiskStorage: "local", DiskSizeGB: 4, DiskBus: "virtio", Description: "pinned", OverrideDiscovery: true}
	if err := st.InsertTemplate(t.Context(), auditTestCluster, 9000, values, true); err != nil {
		t.Fatal(err)
	}

	if err := st.UpdateTemplate(t.Context(), auditTestCluster, 9000, values); err != nil {
		t.Fatal(err)
	}

	requireStatus(t, adminPut(t, handler, authHandler, cookie, templatePath9000, templateUpdate), http.StatusNoContent, "")

	got := findTemplateDTO(t, listTemplates(t, handler, authHandler, cookie), 9000)
	if got.Name != "debian-12" || got.Description != "Pour les stages" || got.Cores != 4 || got.MemoryMB != 4096 {
		t.Errorf("template = %+v, want the edited values", got)
	}

	if got.DiskSizeGB != 8 || !got.Enabled {
		t.Errorf("template = %+v, want Proxmox's disk and the approval kept", got)
	}

	empty := `{"name":"debian-12","description":"","sockets":1,"cores":4,"memoryMB":4096}`
	requireStatus(t, adminPut(t, handler, authHandler, cookie, templatePath9000, empty), http.StatusNoContent, "")

	if got := findTemplateDTO(t, listTemplates(t, handler, authHandler, cookie), 9000); got.Description != "" {
		t.Errorf("description = %q, want it cleared", got.Description)
	}
}

// A template that was never approved can be edited, and stays unapproved. A
// name PVMSS would refuse is fine as long as the edit does not touch it.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_UpdateUnapproved(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	clustertest.For(t).Mock.Change(func(data *pvemock.Dataset) { data.Guests[9001].Config["name"] = "Alpine.Lab" })

	body := `{"name":"Alpine.Lab","description":"` + strings.Repeat("é", 8192) + `","sockets":1,"cores":2,"memoryMB":1024}`
	requireStatus(t, adminPut(t, handler, authHandler, cookie, templatePath9001, body), http.StatusNoContent, "")

	got := findTemplateDTO(t, listTemplates(t, handler, authHandler, cookie), 9001)
	if got.Enabled || got.Cores != 2 {
		t.Errorf("template = %+v, want it edited and not approved", got)
	}
}

//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_UpdateRefused(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	for _, test := range []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"unknown template", "/api/v1/admin/templates/default/99999", templateUpdate, http.StatusNotFound, wantNotFound},
		{"ordinary VM", "/api/v1/admin/templates/default/100", templateUpdate, http.StatusNotFound, wantNotFound},
		{"no CPU", templatePath9000, `{"name":"debian-12","sockets":1,"cores":0,"memoryMB":1024}`, http.StatusBadRequest, "invalid_hardware"},
		{"too much memory", templatePath9000, `{"name":"debian-12","sockets":1,"cores":1,"memoryMB":99999999}`, http.StatusBadRequest, "invalid_hardware"},
		{"bad name", templatePath9000, `{"name":"Debian 12","sockets":1,"cores":1,"memoryMB":1024}`, http.StatusBadRequest, "invalid_name"},
		{"long description", templatePath9000, `{"name":"debian-12","description":"` + strings.Repeat("a", 8193) + `","sockets":1,"cores":1,"memoryMB":1024}`, http.StatusBadRequest, "invalid_request"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requireStatus(t, adminPut(t, handler, authHandler, cookie, test.path, test.body), test.status, test.code)
		})
	}

	if writes := clustertest.For(t).Writes(); len(writes) != 0 {
		t.Errorf("Proxmox got %v, want no write", clustertest.Lines(writes))
	}
}

//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_Destroy(t *testing.T) {
	handler, authHandler, st := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	if err := st.InsertTemplate(t.Context(), auditTestCluster, 9001, store.TemplateValues{Node: pvemock.Node02, Name: alpineTemplate}, true); err != nil {
		t.Fatal(err)
	}

	destroy := func(path, name string) *httptest.ResponseRecorder {
		return adminPost(t, handler, authHandler, cookie, path+"/destroy", `{"name":"`+name+`"}`)
	}

	requireStatus(t, destroy("/api/v1/admin/templates/default/100", "web-01"), http.StatusNotFound, wantNotFound)
	requireStatus(t, destroy(templatePath9001, "another-template"), http.StatusConflict, "template_changed")

	if writes := clustertest.For(t).Writes(); len(writes) != 0 {
		t.Fatalf("Proxmox got %v, want no write", clustertest.Lines(writes))
	}

	clustertest.For(t).Mock.FailNextTask("unable to remove volume")
	requireStatus(t, destroy(templatePath9001, alpineTemplate), http.StatusBadGateway, "template_task_failed")

	if got := findTemplateDTO(t, listTemplates(t, handler, authHandler, cookie), 9001); got.Missing || !got.Enabled {
		t.Errorf("template after a failed delete = %+v, want it kept and approved", got)
	}

	requireStatus(t, destroy(templatePath9001, alpineTemplate), http.StatusNoContent, "")

	for _, tmpl := range listTemplates(t, handler, authHandler, cookie) {
		if tmpl.VMID == 9001 {
			t.Errorf("template still listed: %+v", tmpl)
		}
	}
}

//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_DestroyRefusedForLinkedClones(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)
	fake := clustertest.For(t)

	upid, err := fake.CloneVM(t.Context(), cluster.CloneSpec{SourceVMID: 9001, SourceNode: pvemock.Node02, NewVMID: 300, Name: "linked"})
	if err != nil {
		t.Fatal(err)
	}

	if status, err := fake.TaskStatus(t.Context(), upid); err != nil || status.ExitMessage != "" {
		t.Fatalf("clone = %+v, %v", status, err)
	}

	rec := adminPost(t, handler, authHandler, cookie, templatePath9001+"/destroy", `{"name":"`+alpineTemplate+`"}`)
	requireStatus(t, rec, http.StatusConflict, "template_in_use")
	findTemplateDTO(t, listTemplates(t, handler, authHandler, cookie), 9001)
}

// Auditors keep the list, without the details of each template.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_DetailsHiddenFromAuditors(t *testing.T) {
	sessions, err := auth.NewSessionManager(newSessionRepository(), testSessionSecret, false)
	if err != nil {
		t.Fatal(err)
	}

	staff := httpapi.NewAuthWithRegistry(nil, nil, sessions, "", slog.Default())
	registry := fakeClusterListerProvider{names: []string{auditTestCluster}, client: clustertest.For(t)}
	handler := httpapi.NewAdminCatalogWithRegistry(staff, newAdminStore(t), registry, nil, slog.Default())

	for _, role := range []auth.AdminRole{auth.RoleOperator, auth.RoleAuditor} {
		login := httptest.NewRecorder()
		if err := sessions.SetCookie(t.Context(), login, auth.Identity{Username: "staff", Provider: auth.ProviderLocal, IsAdmin: true, Role: role}); err != nil {
			t.Fatal(err)
		}

		got := findTemplateDTO(t, listTemplates(t, handler, staff, login.Result().Cookies()[0]), 9000)
		hidden := got.OSType == "" && len(got.Tags) == 0 && len(got.NetworkInterfaces) == 0 && got.DiskCount == 0

		if hidden != (role == auth.RoleAuditor) || got.Cores != 2 {
			t.Errorf("%s sees %+v", role, got)
		}
	}
}
