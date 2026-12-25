package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminIPRanges(t *testing.T) {
	const path = "/api/v1/admin/ip-ranges"

	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	list := func() []map[string]any {
		t.Helper()

		rec := adminGet(t, handler, authHandler, cookie, path+"?cluster=default")

		var rows []map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
		}

		return rows
	}

	body := `{"firstIp":"10.0.0.10","lastIp":"10.0.0.19","prefix":24,"gateway":"10.0.0.1","dns":"10.0.0.2"}`

	if rec := adminPut(t, handler, authHandler, cookie, path+"/default/vmbr0/20", body); rec.Code != http.StatusOK {
		t.Fatalf("put = %d %s", rec.Code, rec.Body.String())
	}

	rows := list()
	if len(rows) != 1 || rows[0]["vlan"] != 20.0 || rows[0]["total"] != 10.0 || rows[0]["used"] != 0.0 {
		t.Errorf("ranges = %v", rows)
	}

	for target, want := range map[string]int{
		"/default/vmbr0/abc":  http.StatusBadRequest,
		"/default/vmbr0/5000": http.StatusBadRequest,
		"/elsewhere/vmbr0/20": http.StatusNotFound,
	} {
		if rec := adminPut(t, handler, authHandler, cookie, path+target, body); rec.Code != want {
			t.Errorf("put %s = %d, want %d", target, rec.Code, want)
		}
	}

	for _, want := range []int{http.StatusNoContent, http.StatusNotFound} {
		if rec := adminDelete(t, handler, authHandler, cookie, path+"/default/vmbr0/20"); rec.Code != want {
			t.Errorf("delete = %d, want %d", rec.Code, want)
		}
	}

	if rows := list(); len(rows) != 0 {
		t.Errorf("ranges after delete = %v", rows)
	}
}
