package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestAdminTemplates_ListCarriesDetails - the list exposes the hardware,
// metadata and approved-storage fields the admin view renders.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_ListCarriesDetails(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	list := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", list.Code, list.Body.String())
	}

	var templates []adminTemplateDTO
	if err := json.Unmarshal(list.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode: %v", err)
	}

	tmpl := findTemplateDTO(t, templates, 9000)
	if tmpl.Cores != 2 || tmpl.Sockets != 1 || tmpl.MemoryMB != 2048 {
		t.Errorf("hardware = sockets %d cores %d memoryMB %d", tmpl.Sockets, tmpl.Cores, tmpl.MemoryMB)
	}

	if tmpl.Description == "" || tmpl.OSType != "l26" || !tmpl.Agent || len(tmpl.Tags) != 2 {
		t.Errorf("details = %+v", tmpl)
	}

	if tmpl.DiskCount != 1 || tmpl.DiskTotalGB != 8 || len(tmpl.NetworkInterfaces) != 1 {
		t.Errorf("disks/nics = %d/%d/%d", tmpl.DiskCount, tmpl.DiskTotalGB, len(tmpl.NetworkInterfaces))
	}
}

// TestAdminTemplates_ListEmptySlicesNotNull - an absent tag or NIC list is
// encoded as [] so the frontend never has to null-check it.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_ListEmptySlicesNotNull(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	list := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")

	if strings.Contains(list.Body.String(), `"tags":null`) || strings.Contains(list.Body.String(), `"networkInterfaces":null`) {
		t.Fatalf("list encodes a null slice: %s", list.Body.String())
	}
}

// TestAdminTemplates_UpdateDescription - the PUT stores a trimmed pin, the
// list shows it, and a description over 1000 runes is refused with 400.
//
//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplates_UpdateDescription(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/templates/toggle",
		`{"cluster":"default","vmid":9000,"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status = %d: %s", rec.Code, rec.Body.String())
	}

	tooLong := `{"node":"pve-node-02","name":"debian-12-cloud","diskStorage":"local-lvm","diskSizeGB":8,"diskBus":"scsi","description":"` +
		strings.Repeat("a", 1001) + `"}`

	if bad := adminPut(t, handler, authHandler, cookie, "/api/v1/admin/templates/default/9000", tooLong); bad.Code != http.StatusBadRequest {
		t.Fatalf("too-long status = %d, want 400: %s", bad.Code, bad.Body.String())
	}

	ok := adminPut(t, handler, authHandler, cookie, "/api/v1/admin/templates/default/9000",
		`{"node":"pve-node-02","name":"debian-12-cloud","diskStorage":"local-lvm","diskSizeGB":8,"diskBus":"scsi","description":"  admin note  "}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("update status = %d: %s", ok.Code, ok.Body.String())
	}

	list := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/templates?cluster=default")

	var templates []adminTemplateDTO
	if err := json.Unmarshal(list.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if got := findTemplateDTO(t, templates, 9000).Description; got != "admin note" {
		t.Errorf("pinned description = %q, want %q", got, "admin note")
	}
}

func findTemplateDTO(t *testing.T, templates []adminTemplateDTO, vmid int) adminTemplateDTO {
	t.Helper()

	for _, tmpl := range templates {
		if tmpl.VMID == vmid {
			return tmpl
		}
	}

	t.Fatalf("vmid %d not in list %+v", vmid, templates)

	return adminTemplateDTO{}
}
