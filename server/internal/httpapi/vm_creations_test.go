package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	aliceLogin = `{"username":"alice","password":"pvmss-alice"}`
	loginClone = `{"cluster":"default","name":"followed","templateId":9000,"disk":{"sizeGB":20},"network":[{"bridge":"vmbr0","model":"virtio"}],` +
		`"cloudInit":{"user":"alice","password":"correct horse"},"startAfterCreate":true}`
)

type creationRow struct {
	ID       int64    `json:"id"`
	VMID     int      `json:"vmid"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Status   string   `json:"status"`
	Warnings []string `json:"warnings"`
	Error    string   `json:"error"`
}

func getCreations(t *testing.T, handler *httpapi.VMCreate, cookie *http.Cookie) (rows []creationRow, body string) {
	t.Helper()

	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/vm-creations", nil)
	if cookie != nil {
		request.AddCookie(cookie)
	}

	recorder := httptest.NewRecorder()
	handler.ServeCreations(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}

	var list struct {
		Items []creationRow `json:"items"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode creations: %v", err)
	}

	return list.Items, recorder.Body.String()
}

// waitCreation returns the user's only creation once it is no longer running.
func waitCreation(t *testing.T, handler *httpapi.VMCreate, cookie *http.Cookie) creationRow {
	t.Helper()

	var row creationRow

	waitUntil(t, "the creation to end", func() bool {
		rows, _ := getCreations(t, handler, cookie)
		if len(rows) != 1 {
			t.Fatalf("creations = %+v, want one", rows)
		}

		row = rows[0]

		return row.Status != store.CreationRunning
	})

	return row
}

// gatedClone is a cluster whose clone task gives no answer until open is closed,
// then status if it is set.
type gatedClone struct {
	*clustertest.Cluster
	open   <-chan struct{}
	status *cluster.TaskStatus
}

func (c gatedClone) TaskStatus(ctx context.Context, upid string) (cluster.TaskStatus, error) {
	select {
	case <-c.open:
	case <-ctx.Done():
		return cluster.TaskStatus{}, ctx.Err()
	}

	if c.status != nil {
		return *c.status, nil
	}

	return c.Cluster.TaskStatus(ctx, upid)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreations_AnswersBeforeTheCloneEnds(t *testing.T) {
	open := make(chan struct{})
	handler, authHandler, st := newVMCreateHandlerWithClient(t, gatedClone{Cluster: clustertest.For(t), open: open})
	seedApprovedTemplate(t, st)

	cookie := loginCookie(t, authHandler, aliceLogin)

	response := postVMCreate(t, handler, loginClone, cookie)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}

	var accepted struct {
		CreationID int64 `json:"creationId"`
		VMID       int   `json:"vmid"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}

	rows, _ := getCreations(t, handler, cookie)
	if len(rows) != 1 || rows[0].Status != store.CreationRunning || rows[0].ID != accepted.CreationID || rows[0].VMID != accepted.VMID || rows[0].Kind != "vm_create" {
		t.Fatalf("creations = %+v, want one running for %+v", rows, accepted)
	}

	close(open)

	if row := waitCreation(t, handler, cookie); row.Status != store.CreationDone || len(row.Warnings) != 0 {
		t.Errorf("creation = %+v, want done without warnings", row)
	}

	if steps := clustertest.Steps(clustertest.For(t).WritesTo(accepted.VMID)); !slices.Contains(steps, "start") {
		t.Errorf("steps = %q, want a start", steps)
	}
}

// Refusals stay immediate and leave no trace. A creation is private to its
// owner and never repeats the password.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreations_ExposesOnlyWhatItMust(t *testing.T) {
	handler, authHandler, st := newVMCreateHandler(t)
	seedApprovedTemplate(t, st)

	cookie := loginCookie(t, authHandler, aliceLogin)

	if refused := postVMCreate(t, handler, strings.Replace(loginClone, "9000", "9999", 1), cookie); refused.Code != http.StatusBadRequest {
		t.Fatalf("unknown template: status = %d, want 400", refused.Code)
	}

	if rows, _ := getCreations(t, handler, cookie); len(rows) != 0 {
		t.Errorf("a refusal left %+v", rows)
	}

	if response := postVMCreate(t, handler, loginClone, cookie); response.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}

	waitCreation(t, handler, cookie)

	if others, _ := getCreations(t, handler, loginCookie(t, authHandler, `{"username":"bob","password":"pvmss-bob"}`)); len(others) != 0 {
		t.Errorf("another user reads %+v", others)
	}

	if _, body := getCreations(t, handler, cookie); strings.Contains(body, "correct horse") {
		t.Error("the creation exposes the password")
	}

	var stored string
	if err := st.DB().QueryRowContext(context.Background(), `SELECT group_concat(name || upid || warnings || error || plan || progress) FROM vm_creations`).Scan(&stored); err != nil || strings.Contains(stored, "correct horse") {
		t.Errorf("stored = %q, %v, want no password", stored, err)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreations_ReportsAFailedClone(t *testing.T) {
	open := make(chan struct{})
	close(open)

	client := gatedClone{Cluster: clustertest.For(t), open: open, status: &cluster.TaskStatus{State: cluster.TaskError, ExitMessage: "storage full"}}
	handler, authHandler, _ := newVMCreateHandlerWithClient(t, client)
	attachCloneInventory(t, handler)

	cookie := loginCookie(t, authHandler, aliceLogin)
	if response := postVMClone(t, handler, strconv.Itoa(cloneSourceVMID(t)), `{"name":"doomed"}`, cookie); response.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}

	if row := waitCreation(t, handler, cookie); row.Status != store.CreationFailed || row.Kind != "vm_clone" || !strings.Contains(row.Error, "storage full") {
		t.Errorf("creation = %+v, want failed with the Proxmox reason", row)
	}
}

// startUntilStopped duplicates a VM and stops the server while Proxmox clones it.
func startUntilStopped(t *testing.T, handler *httpapi.VMCreate, cookie *http.Cookie) creationRow {
	t.Helper()

	shutdown, stop := context.WithCancel(context.Background())
	defer stop()

	released := make(chan struct{})

	handler.SetShutdownHold(func() (context.Context, func(), bool) { return shutdown, func() { close(released) }, true })

	if response := postVMClone(t, handler, strconv.Itoa(cloneSourceVMID(t)), `{"name":"cut-short"}`, cookie); response.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}

	stop()

	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("the creation kept the server from stopping")
	}

	rows, _ := getCreations(t, handler, cookie)
	if len(rows) != 1 || rows[0].Status != store.CreationRunning {
		t.Fatalf("creations = %+v, want one still running", rows)
	}

	return rows[0]
}

// A clone cut short by a stop is finished by the next start.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreations_ResumedAfterRestart(t *testing.T) {
	open := make(chan struct{})
	handler, authHandler, st := newVMCreateHandlerWithClient(t, gatedClone{Cluster: clustertest.For(t), open: open})
	attachCloneInventory(t, handler)
	seedLeasePolicy(t, st, 30)

	cookie := loginCookie(t, authHandler, aliceLogin)
	row := startUntilStopped(t, handler, cookie)

	handler.SetShutdownHold(func() (context.Context, func(), bool) { return nil, nil, false })

	if response := postVMClone(t, handler, strconv.Itoa(cloneSourceVMID(t)), `{"name":"too-late"}`, cookie); response.Code != http.StatusServiceUnavailable {
		t.Errorf("status while stopping = %d, want 503", response.Code)
	}

	// A start that stops at once leaves the clone to the next one.
	handler.ResumeCreations(context.Background())

	if rows, _ := getCreations(t, handler, cookie); rows[0].Status != store.CreationRunning {
		t.Fatalf("creations = %+v, want one still running", rows)
	}

	released := make(chan struct{})

	handler.SetShutdownHold(func() (context.Context, func(), bool) {
		return context.Background(), func() { close(released) }, true
	})
	close(open)
	handler.ResumeCreations(context.Background())

	if done := waitCreation(t, handler, cookie); done.Status != store.CreationDone || len(done.Warnings) != 0 {
		t.Errorf("creation = %+v, want done without warnings", done)
	}

	<-released

	if lease, err := st.GetVMLease(context.Background(), "default", row.VMID); err != nil || lease.Identity == "" {
		t.Errorf("lease = %+v, %v, want one bound to the machine", lease, err)
	}
}

// What cannot be resumed is closed, and its VM is left alone.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreations_InterruptedWhenNotResumable(t *testing.T) {
	for name, change := range map[string]string{
		"no plan":         `UPDATE vm_creations SET plan = ''`,
		"broken progress": `UPDATE vm_creations SET progress = '{'`,
		"too old":         `UPDATE vm_creations SET created_at = '2020-01-01T00:00:00Z'`,
		"unreadable date": `UPDATE vm_creations SET created_at = 'yesterday'`,
		"cluster is gone": `UPDATE vm_creations SET cluster = 'gone'`,
	} {
		t.Run(name, func(t *testing.T) {
			handler, authHandler, st := newVMCreateHandlerWithClient(t, gatedClone{Cluster: clustertest.For(t)})
			attachCloneInventory(t, handler)
			startUntilStopped(t, handler, loginCookie(t, authHandler, aliceLogin))

			if _, err := st.DB().ExecContext(context.Background(), change); err != nil {
				t.Fatal(err)
			}

			writes := len(clustertest.For(t).Writes())

			handler.ResumeCreations(context.Background())

			var status string
			if err := st.DB().QueryRowContext(context.Background(), `SELECT status FROM vm_creations`).Scan(&status); err != nil || status != store.CreationInterrupted {
				t.Errorf("status = %q, %v, want interrupted", status, err)
			}

			if entries, err := st.QueryAudit(context.Background()); err != nil || len(entries) != 1 || entries[0].Action != "vm_clone" {
				t.Errorf("audit entries = %+v, %v, want one vm_clone", entries, err)
			}

			if got := len(clustertest.For(t).Writes()); got != writes {
				t.Errorf("%d writes reached the VM", got-writes)
			}
		})
	}
}

// panickingClient panics before Proxmox accepts the clone.
type panickingClient struct{ *clustertest.Cluster }

func (panickingClient) CloneVM(context.Context, cluster.CloneSpec) (string, error) {
	panic("injected")
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreations_PanicIsAnError(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandlerWithClient(t, panickingClient{clustertest.For(t)})
	attachCloneInventory(t, handler)

	response := postVMClone(t, handler, strconv.Itoa(cloneSourceVMID(t)), `{"name":"boom"}`, loginCookie(t, authHandler, aliceLogin))
	if response.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", response.Code)
	}
}
