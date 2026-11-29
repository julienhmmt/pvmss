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
