//nolint:noctx // test scaffolding does not need real context
package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"strings"
	"testing"
)

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_WithPolicyReturnsLimits(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// The catalog's busSlots mirror vm.BusCapacity, IDE included (ide2 and ide3
// are reserved), so the create wizard enforces the same slots as AddDisk.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_ExposesBusSlots(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		BusSlots map[string]int `json:"busSlots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	want := map[string]int{
		string(cluster.DiskBusVirtio): 16, string(cluster.DiskBusSCSI): 31,
		string(cluster.DiskBusSATA): 6, string(cluster.DiskBusIDE): 2,
	}
	if len(body.BusSlots) != len(want) {
		t.Fatalf("busSlots = %v, want %v", body.BusSlots, want)
	}

	for bus, expected := range want {
		if got := body.BusSlots[bus]; got != expected {
			t.Errorf("busSlots[%q] = %d, want %d", bus, got, expected)
		}
	}
}

// The create catalog tells the wizard the template boot disk bus and how
// many disks the clone inherits, so extras can be capped before submit.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreateCatalog_ExposesTemplateDiskLayout(t *testing.T) {
	handler, authHandler, st := newVMCreateHandler(t)
	seedApprovedTemplate(t, st)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/vm-create/catalog", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeCatalog(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Templates []struct {
			VMID      int    `json:"vmid"`
			DiskBus   string `json:"diskBus"`
			DiskCount int    `json:"diskCount"`
		} `json:"templates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	for _, tmpl := range body.Templates {
		if tmpl.VMID != 9000 {
			continue
		}

		if tmpl.DiskBus != string(cluster.DiskBusSCSI) || tmpl.DiskCount != 1 {
			t.Fatalf("template 9000 layout = bus %q count %d, want scsi/1", tmpl.DiskBus, tmpl.DiskCount)
		}

		return
	}

	t.Fatal("template 9000 missing from create catalog")
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_InvalidJSON(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/vms", strings.NewReader(`{invalid`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_EmptyBody(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/vms", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}
