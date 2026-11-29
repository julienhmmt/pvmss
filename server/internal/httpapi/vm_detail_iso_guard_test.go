package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"testing"
)

// approveMountedISO approves the ISO the fake mounts on VM 101, so a start
// is not preceded by an ISO ejection.
func approveMountedISO(t *testing.T, st *store.Store) {
	t.Helper()

	if err := st.SetISOEnabled(context.Background(), "default", cluster.FakeNode01, cluster.FakeStorageLocal, "debian-12-generic-amd64.iso", true); err != nil {
		t.Fatalf("SetISOEnabled: %v", err)
	}
}

// TestVmAction_StartEjectsDisabledISO - a start on a VM whose ISO is not
// approved ejects it first and reports it in the response.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVmAction_StartEjectsDisabledISO(t *testing.T) {
	handler, authHandler, _, _ := newVMDetailHandler(t)
	cookie := aliceCookie(t, authHandler)

	rec, _ := serveDetailError(handler, detailRequest(http.MethodPost, "/api/v1/vms/default/101/actions", `{"action":"start"}`, cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}

	var body struct {
		EjectedISO *struct{ File, Reason string } `json:"ejectedIso"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body.EjectedISO == nil || body.EjectedISO.Reason != "disabled" || body.EjectedISO.File != "debian-12-generic-amd64.iso" {
		t.Fatalf("ejectedIso = %+v, want debian-12 disabled", body.EjectedISO)
	}
}
