package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"testing"
)

type adminTemplateDTO struct {
	VMID        int    `json:"vmid"`
	Node        string `json:"node"`
	Name        string `json:"name"`
	DiskStorage string `json:"diskStorage"`
	DiskSizeGB  int    `json:"diskSizeGB"`
	DiskBus     string `json:"diskBus"`
	Enabled     bool   `json:"enabled"`
	// Detail fields decoded from the list and update responses.
	Missing             bool                       `json:"missing"`
	DiskStorageApproved bool                       `json:"diskStorageApproved"`
	Description         string                     `json:"description"`
	OSType              string                     `json:"osType"`
	Tags                []string                   `json:"tags"`
	Agent               bool                       `json:"agent"`
	CloudInitCapable    bool                       `json:"cloudInitCapable"`
	Sockets             int                        `json:"sockets"`
	Cores               int                        `json:"cores"`
	MemoryMB            int64                      `json:"memoryMB"`
	DiskCount           int                        `json:"diskCount"`
	DiskTotalGB         int64                      `json:"diskTotalGB"`
	NetworkInterfaces   []cluster.NetworkInterface `json:"networkInterfaces"`
}

// TestAdminTemplates_ListShowsDiscovered - GET /admin/templates returns the
// fake template discovery set, all disabled (the schema ships no approval
// rows; the admin list is the union of discovery + stored state).
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_ListShowsDiscovered(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var templates []adminTemplateDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode templates: %v", err)
	}

	if len(templates) != 2 {
		t.Fatalf("expected 2 templates, got %d", len(templates))
	}

	for _, tmpl := range templates {
		if tmpl.VMID == 0 || tmpl.Node == "" {
			t.Errorf("template %+v has empty vmid or node", tmpl)
		}
	}
}

// TestAdminTemplates_Toggle - toggle a discovered template on, confirm it
// sticks in the list.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_Toggle(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9000,"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status = %d: %s", rec.Code, rec.Body.String())
	}

	var resp adminTemplateDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode toggle response: %v", err)
	}

	if resp.VMID != 9000 || !resp.Enabled {
		t.Fatalf("toggle response = %+v, want vmid=9000 enabled=true", resp)
	}

	list := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d", list.Code)
	}

	var templates []adminTemplateDTO
	if err := json.Unmarshal(list.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode: %v", err)
	}

	for _, tmpl := range templates {
		if tmpl.VMID == 9000 && !tmpl.Enabled {
			t.Error("template 9000 should be enabled after toggle")
		}
	}
}

// TestAdminTemplates_ToggleOffOnFirstApproval - toggling a discovered template
// to disabled when it has no stored row must insert the row with enabled=false,
// not the hardcoded enabled=1 the original InsertTemplate used.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_ToggleOffOnFirstApproval(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	// Template 9001 has no stored row yet. Toggle it to disabled - the row
	// must be inserted with enabled=false.
	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9001,"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status = %d: %s", rec.Code, rec.Body.String())
	}

	var resp adminTemplateDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode toggle response: %v", err)
	}

	if resp.VMID != 9001 || resp.Enabled {
		t.Fatalf("toggle response = %+v, want vmid=9001 enabled=false", resp)
	}

	// The list must reflect the stored disabled state, not a hardcoded
	// enabled=true from a broken insert.
	list := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d", list.Code)
	}

	var templates []adminTemplateDTO
	if err := json.Unmarshal(list.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode: %v", err)
	}

	for _, tmpl := range templates {
		if tmpl.VMID == 9001 && tmpl.Enabled {
			t.Error("template 9001 should be disabled after toggle-off (InsertTemplate must honor enabled=false)")
		}
	}
}

// TestAdminTemplates_ListDiscoveryWinsOnValues - when a stored row's values
// drift from discovery (template resized/migrated/renamed in Proxmox after
// approval), the list shows the discovered values and the stored row is
// reconciled. The stored enabled flag stays authoritative.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_ListDiscoveryWinsOnValues(t *testing.T) {
	handler, authHandler, st := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	// Toggle 9000 on to create a stored row with discovered values, then
	// update the stored row directly to diverge from discovery.
	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9000,"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status = %d: %s", rec.Code, rec.Body.String())
	}

	// Override the stored row's values so they drift from discovery (fake
	// reports local-lvm / 8 GB / scsi for 9000).
	if err := st.UpdateTemplate(context.Background(), "default", 9000, store.TemplateValues{
		Node: cluster.FakeNode02, Name: "debian-12-cloud",
		DiskStorage: "overridden-storage", DiskSizeGB: 99, DiskBus: string(cluster.DiskBusVirtio),
	}); err != nil {
		t.Fatalf("UpdateTemplate: %v", err)
	}

	list := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d", list.Code)
	}

	var templates []adminTemplateDTO
	if err := json.Unmarshal(list.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode: %v", err)
	}

	for _, tmpl := range templates {
		if tmpl.VMID == 9000 {
			assertDiscoveredTemplateValues(t, tmpl)
			return
		}
	}

	t.Fatal("template 9000 not in list")
}

// assertDiscoveredTemplateValues verifies that template 9000's list entry
// carries the fake's discovered values, not the drifted stored ones.
func assertDiscoveredTemplateValues(t *testing.T, tmpl adminTemplateDTO) {
	t.Helper()

	if tmpl.DiskStorage != "local-lvm" {
		t.Errorf("template 9000 diskStorage = %q, want %q (discovery must win on values)", tmpl.DiskStorage, "local-lvm")
	}

	if tmpl.DiskSizeGB != 8 {
		t.Errorf("template 9000 diskSizeGB = %d, want 8 (discovered value)", tmpl.DiskSizeGB)
	}

	if tmpl.DiskBus != string(cluster.DiskBusSCSI) {
		t.Errorf("template 9000 diskBus = %q, want %s (discovered value)", tmpl.DiskBus, cluster.DiskBusSCSI)
	}

	if tmpl.DiskCount != 1 {
		t.Errorf("template 9000 diskCount = %d, want 1 (discovered value)", tmpl.DiskCount)
	}

	if !tmpl.Enabled {
		t.Error("template 9000 enabled must come from the stored row (true)")
	}
}

// TestAdminTemplates_UpdateOverridesDiscovery - PUT /admin/templates/{cluster}/{vmid}
// pins the stored field values against discovery-wins write-back.
// After the PUT, the list shows the overridden values, not the discovered ones.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_UpdateOverridesDiscovery(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	// Approve template 9000 first so a stored row exists.
	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9000,"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status = %d: %s", rec.Code, rec.Body.String())
	}

	// Override the values via the new PUT endpoint. The fake reports
	// local-lvm / 8 GB / scsi for 9000; we pin overriddenStorage / 4 GB / virtio.
	const (
		overriddenStorage = "local"
		overriddenBus     = "virtio"
		overriddenDiskGB  = 4
	)

	update := adminPut(t, handler, authHandler, cookie, "/api/v1/admin/templates/default/9000",
		`{"node":"pve-node-02","name":"debian-12-cloud","diskStorage":"local","diskSizeGB":4,"diskBus":"virtio"}`)
	if update.Code != http.StatusOK {
		t.Fatalf("update status = %d: %s", update.Code, update.Body.String())
	}

	var resp adminTemplateDTO
	if err := json.Unmarshal(update.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode update response: %v", err)
	}

	if resp.DiskStorage != overriddenStorage || resp.DiskSizeGB != overriddenDiskGB || resp.DiskBus != overriddenBus {
		t.Fatalf("update response = %+v, want overridden values", resp)
	}

	// The list must now show the overridden values, not the discovered ones.
	list := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d", list.Code)
	}

	var templates []adminTemplateDTO
	if err := json.Unmarshal(list.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode: %v", err)
	}

	assertTemplateOverriddenValues(t, templates, 9000, overriddenStorage, overriddenDiskGB, overriddenBus)
}

// assertTemplateOverriddenValues finds the template by vmid and checks its
// disk fields match the overridden values (override must win over discovery).
func assertTemplateOverriddenValues(t *testing.T, templates []adminTemplateDTO, vmid int, wantStorage string, wantDiskGB int, wantBus string) {
	t.Helper()

	for _, tmpl := range templates {
		if tmpl.VMID != vmid {
			continue
		}

		if tmpl.DiskStorage != wantStorage {
			t.Errorf("template %d diskStorage = %q, want %q (override must win over discovery)", vmid, tmpl.DiskStorage, wantStorage)
		}

		if tmpl.DiskSizeGB != wantDiskGB {
			t.Errorf("template %d diskSizeGB = %d, want %d (override must win over discovery)", vmid, tmpl.DiskSizeGB, wantDiskGB)
		}

		if tmpl.DiskBus != wantBus {
			t.Errorf("template %d diskBus = %q, want %q (override must win over discovery)", vmid, tmpl.DiskBus, wantBus)
		}

		return
	}

	t.Fatalf("template %d not in list after override", vmid)
}

// TestAdminTemplates_UpdateUnknownReturns404 - PUT to a vmid with no stored
// approval row returns 404.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_UpdateUnknownReturns404(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPut(t, handler, authHandler, cookie, "/api/v1/admin/templates/default/99999",
		`{"node":"pve-node-02","name":"x","diskStorage":"local","diskSizeGB":4,"diskBus":"scsi"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

// TestAdminTemplates_UpdateInvalidBodyReturns400 - missing required fields
// are a 400.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_UpdateInvalidBodyReturns400(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	// Approve so the row exists; the validation runs before the lookup.
	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9000,"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status = %d: %s", rec.Code, rec.Body.String())
	}

	bad := adminPut(t, handler, authHandler, cookie, "/api/v1/admin/templates/default/9000",
		`{"node":"","name":"x","diskStorage":"","diskSizeGB":4,"diskBus":""}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d: %s", bad.Code, http.StatusBadRequest, bad.Body.String())
	}
}

// TestAdminTemplates_NonAdminReturns403 - non-admin gets 403.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_NonAdminReturns403(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	aliceCookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	rec := adminGet(t, handler, authHandler, aliceCookie, "/api/v1/admin/templates?cluster=default")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// TestAdminTemplates_ToggleUnknownReturns404 - toggling a VMID not in the
// discovery set returns 404.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_ToggleUnknownReturns404(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":99999,"enabled":true}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestAdminTemplates_ToggleMissingVMIDReturns400 - a zero VMID is a 400.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_ToggleMissingVMIDReturns400(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":0,"enabled":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

// unreachableTemplateClient wraps Fake but makes ListTemplates return
// ErrUnreachable, simulating a cluster that cannot be reached.
type unreachableTemplateClient struct {
	cluster.Fake
}

func (unreachableTemplateClient) ListTemplates(_ context.Context) ([]cluster.TemplateVM, error) {
	return nil, cluster.ErrUnreachable
}

// TestAdminTemplates_ListClusterUnreachableReturns503 - when the cluster
// client fails discovery, the list endpoint returns 503 cluster_unavailable.
//
//nolint:paralleltest // serial: database-backed handler fixture
func TestAdminTemplates_ListClusterUnreachableReturns503(t *testing.T) {
	authHandler := newAuthHandler(t)
	st := newAdminStore(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	handler := httpapi.NewAdminCatalogWithRegistry(authHandler, st, singleClientProvider(unreachableTemplateClient{}), nil, logger)
	cookie := adminCookie(t, authHandler)

	rec := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// TestAdminTemplates_DeleteRemovesOrphanApproval - DELETE
// /admin/templates/{cluster}/{vmid} removes the approval row (204); the row
// disappears from catalog.Templates; an unknown vmid or cluster is a 404;
// non-admins get 403.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_DeleteRemovesOrphanApproval(t *testing.T) {
	handler, authHandler, st := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)
	ctx := context.Background()

	// Ship an approval for 9000, then delete it.
	if err := st.InsertTemplate(ctx, "default", 9000, store.TemplateValues{
		Node: cluster.FakeNode02, Name: "debian-12-cloud",
		DiskStorage: "local-lvm", DiskSizeGB: 8, DiskBus: string(cluster.DiskBusSCSI),
	}, true); err != nil {
		t.Fatalf("InsertTemplate: %v", err)
	}

	rec := adminDelete(t, handler, authHandler, cookie, "/api/v1/admin/templates/default/9000")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d: %s", rec.Code, rec.Body.String())
	}

	templates, err := catalog.Templates(ctx, st, "default")
	if err != nil {
		t.Fatalf("catalog.Templates: %v", err)
	}

	for _, tmpl := range templates {
		if tmpl.VMID == 9000 {
			t.Error("template 9000 should be gone from the catalog after delete")
		}
	}

	// Unknown vmid → 404.
	rec = adminDelete(t, handler, authHandler, cookie, "/api/v1/admin/templates/default/99999")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown vmid status = %d, want %d", rec.Code, http.StatusNotFound)
	}

	// Unknown cluster → 404 (no rows to delete there).
	rec = adminDelete(t, handler, authHandler, cookie, "/api/v1/admin/templates/no-such-cluster/9001")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown cluster status = %d, want %d", rec.Code, http.StatusNotFound)
	}

	// Non-admin → 403.
	aliceCookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	rec = adminDelete(t, handler, authHandler, aliceCookie, "/api/v1/admin/templates/default/9001")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// unreadableTemplateHTTPClient serves one unreadable template.
type unreadableTemplateHTTPClient struct {
	cluster.Fake
}

func (unreadableTemplateHTTPClient) TemplateByVMID(_ context.Context, vmid int) (cluster.TemplateVM, error) {
	return cluster.TemplateVM{VMID: vmid, Node: cluster.FakeNode02, Name: "unreadable", DiskUnreadable: true}, nil
}

// TestAdminTemplates_ToggleUnreadable - approving an unreadable template is a 400 (the row
// would carry empty disk fields); disabling stays possible.
//
//nolint:paralleltest // serial: database-backed handler fixture
func TestAdminTemplates_ToggleUnreadable(t *testing.T) {
	authHandler := newAuthHandler(t)
	st := newAdminStore(t)
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	handler := httpapi.NewAdminCatalogWithRegistry(authHandler, st, singleClientProvider(unreadableTemplateHTTPClient{}), nil, logger)
	cookie := adminCookie(t, authHandler)

	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9000,"enabled":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("approve status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	rec = adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9000,"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d, want %d", rec.Code, http.StatusOK)
	}
}
