package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/vm"
	"strings"
	"testing"
	"time"
)

// A synchronous clone can outlast the server write timeout. The handler must
// extend its deadline or the client sees a failure despite a successful clone.
//
//nolint:paralleltest,noctx // serial: shared fake dataset
func TestVMCreate_SlowClone_StillReachesClientDespiteShortServerWriteTimeout(t *testing.T) {
	handler, authHandler, _ := newVMCreateHandler(t)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	// The fake needs two polls, keeping the wait longer than WriteTimeout.
	originalPoll := vm.CreateTaskPoll
	vm.CreateTaskPoll = 100 * time.Millisecond

	t.Cleanup(func() { vm.CreateTaskPoll = originalPoll })

	ts := httptest.NewUnstartedServer(handler)
	ts.Config.WriteTimeout = 1 * time.Millisecond

	ts.Start()
	defer ts.Close()

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/",
		strings.NewReader(`{"cluster":"default","name":"slow-clone-repro","profileId":"medium","startAfterCreate":true}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)

	client := &http.Client{Timeout: 5 * time.Second}

	resp, doErr := client.Do(req)
	if doErr != nil {
		t.Fatalf("client.Do: %v", doErr)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusAccepted)
	}

	var result struct {
		VMID int    `json:"vmid"`
		UPID string `json:"upid"`
		Name string `json:"name"`
	}
	if decodeErr := json.NewDecoder(resp.Body).Decode(&result); decodeErr != nil {
		t.Fatalf("decode 202 body: %v", decodeErr)
	}

	if result.VMID < 1 || result.UPID == "" || result.Name != "slow-clone-repro" {
		t.Fatalf("unexpected result: %+v", result)
	}
}
