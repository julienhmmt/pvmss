package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/clustertest"
	"testing"
)

//nolint:paralleltest,dupl // serial: shared fake cluster dataset; standard POST-403 pattern
func TestVMDetail_RetrofitSeaBIOS_NonAdminForbidden(t *testing.T) {
	clustertest.New(t)

	handler, authHandler, _, _ := newVMDetailHandler(t)
	request := detailRequest(http.MethodPost, "/api/v1/vms/default/100/retrofit-seabios", "{}", aliceCookie(t, authHandler))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusForbidden, recorder.Body.String())
	}

	assertAPIError(t, recorder.Body.Bytes(), apiCodeForbidden)

	if calls := clustertest.For(t).WritesTo(100); len(calls) != 0 {
		t.Fatalf("expected no fake calls for non-admin, got %+v", calls)
	}
}

//nolint:paralleltest // serial: shared fake cluster dataset
func TestVMDetail_RetrofitSeaBIOS_Unauthenticated(t *testing.T) {
	clustertest.New(t)

	handler, _, _, _ := newVMDetailHandler(t)
	request := detailRequest(http.MethodPost, "/api/v1/vms/default/100/retrofit-seabios", "{}", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusUnauthorized, recorder.Body.String())
	}
}
