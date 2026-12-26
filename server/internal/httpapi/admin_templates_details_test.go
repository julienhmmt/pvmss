package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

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
