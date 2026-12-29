package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// waitUntil polls check for a few seconds, and fails the test if it never holds.
func waitUntil(t *testing.T, what string, check func() bool) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}

		time.Sleep(5 * time.Millisecond)
	}
}

// The browser drops the connection once the clone is accepted. The copy still
// gets its lease, bound to the new machine, and its audit entry.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMClone_FinishesAfterClientDisconnects(t *testing.T) {
	open := make(chan struct{})
	handler, authHandler, st := newVMCreateHandlerWithClient(t, gatedClone{Cluster: clustertest.For(t), open: open})
	attachCloneInventory(t, handler)
	seedLeasePolicy(t, st, 30)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/vms/{cluster}/{vmid}/clone", handler.ServeClone)

	server := httptest.NewServer(mux)
	cookie := loginCookie(t, authHandler, aliceLogin)
	path := "/api/v1/vms/default/" + strconv.Itoa(cloneSourceVMID(t)) + "/clone"

	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+path, strings.NewReader(`{"name":"left-copy"}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}

	_ = response.Body.Close()

	// Every connection and request context is gone before the clone goes on.
	server.CloseClientConnections()
	server.Close()
	close(open)

	row := waitCreation(t, handler, cookie)
	if row.Status != store.CreationDone || len(row.Warnings) != 0 {
		t.Fatalf("creation = %+v, want done without warnings", row)
	}

	entries, err := st.QueryAudit(context.Background())
	if err != nil || !slices.ContainsFunc(entries, func(entry store.AuditEntry) bool { return entry.Action == "vm_clone" && *entry.VMID == row.VMID }) {
		t.Errorf("audit entries = %+v, %v, want a vm_clone for %d", entries, err, row.VMID)
	}

	waitUntil(t, "the lease identity", func() bool {
		lease, err := st.GetVMLease(context.Background(), "default", row.VMID)

		return err == nil && lease.Identity != ""
	})
}
