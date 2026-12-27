package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"strconv"
	"strings"
	"sync"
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

// waitingClone is a cluster whose clone task ends only once the user has left.
type waitingClone struct {
	*clustertest.Cluster
	started func() // called at the first read of the task
	left    <-chan struct{}
}

func (c waitingClone) TaskStatus(ctx context.Context, upid string) (cluster.TaskStatus, error) {
	c.started()
	<-c.left

	return c.Cluster.TaskStatus(ctx, upid)
}

// The browser drops the connection while the clone runs. The copy still gets its
// lease, bound to the new machine, and its audit entry.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMClone_FinishesAfterClientDisconnects(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	defer leave()

	left, finished := make(chan struct{}), make(chan struct{})

	handler, authHandler, st := newVMCreateHandlerWithClient(t, waitingClone{Cluster: clustertest.For(t), started: sync.OnceFunc(leave), left: left})
	attachCloneInventory(t, handler)
	seedLeasePolicy(t, st, 30)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/vms/{cluster}/{vmid}/clone", func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)

		stop := context.AfterFunc(r.Context(), func() { close(left) })
		defer stop()

		handler.ServeClone(w, r)
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	path := "/api/v1/vms/default/" + strconv.Itoa(cloneSourceVMID(t)) + "/clone"

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, strings.NewReader(`{"name":"left-copy"}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`))

	response, err := http.DefaultClient.Do(request)
	if err == nil {
		_ = response.Body.Close()

		t.Fatal("the client got an answer, want a dropped connection")
	}

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler did not finish on a dropped connection")
	}

	entries, err := st.QueryAudit(context.Background())
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}

	vmid := 0

	for _, entry := range entries {
		if entry.Action == "vm_clone" {
			vmid = *entry.VMID
		}
	}

	waitUntil(t, "the lease identity", func() bool {
		lease, err := st.GetVMLease(context.Background(), "default", vmid)

		return err == nil && lease.Identity != ""
	})
}
