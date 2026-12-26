package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/httpapi"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"slices"
	"testing"
	"time"
)

const cloudInitConfigPath = "/api/v1/vms/default/101/cloudinit"

func newVMCloudInitHandler(t *testing.T) (*httpapi.VMCloudInit, *httpapi.Auth, *store.Store) {
	t.Helper()
	clustertest.New(t)

	snapshot, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)
	index.RefreshedAt = time.Now()
	projection := inventory.NewProjectionFromIndex(&index)
	authHandler := newAuthHandler(t)

	st, err := store.Open(config.Configuration{DBPath: filepath.Join(t.TempDir(), "cloudinit.db"), LogLevel: snapshotTestLogLevel, LogFormat: snapshotTestLogFormat, LogOutput: snapshotTestLogOutput})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	handler := httpapi.NewVMCloudInit(httpapi.VMCloudInitDeps{Source: projectionRegistry(projection), Auth: authHandler, Clients: singleClientProvider(clustertest.For(t)), Audit: st, Log: logger})

	return handler, authHandler, st
}

func cloudInitRequest(method, path, body string, cookie *http.Cookie) *http.Request {
	req := detailRequest(method, path, body, cookie)
	req.SetPathValue("cluster", "default")
	req.SetPathValue("vmid", pathVmid(path))

	return req
}

//nolint:paralleltest // serial: shared fake VM and SQLite fixtures
func TestVMCloudInit_GetConfig_OmitsPassword(t *testing.T) {
	handler, authHandler, _ := newVMCloudInitHandler(t)
	request := cloudInitRequest(http.MethodGet, cloudInitConfigPath, "", aliceCookie(t, authHandler))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}

	if _, ok := body["password"]; ok {
		t.Fatalf("password leaked in response: %s", recorder.Body.String())
	}

	if body["ipMode"] != string(cluster.CloudInitIPModeStatic) {
		t.Fatalf("ipMode = %v, want static", body["ipMode"])
	}
}

//nolint:paralleltest // serial: shared fake VM and SQLite fixtures
func TestVMCloudInit_ConfigAuthorizationAndValidation(t *testing.T) {
	handler, authHandler, _ := newVMCloudInitHandler(t)

	cases := []struct {
		name   string
		cookie *http.Cookie
		path   string
		status int
		code   string
	}{
		{name: "non owner", cookie: bobCookie(t, authHandler), path: cloudInitConfigPath, status: http.StatusForbidden, code: apiCodeForbidden},
		{name: "untagged", cookie: aliceCookie(t, authHandler), path: "/api/v1/vms/default/109/cloudinit", status: http.StatusNotFound, code: apiCodeNotFound},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, cloudInitRequest(http.MethodGet, tt.path, ``, tt.cookie))

			if recorder.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tt.status, recorder.Body.String())
			}

			assertAPIError(t, recorder.Body.Bytes(), tt.code)
		})
	}
}

//nolint:paralleltest // serial: shared fake VM and SQLite fixtures
func TestVMCloudInit_PutLogin(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g"

	handler, authHandler, _ := newVMCloudInitHandler(t)

	for _, tt := range []struct {
		name   string
		cookie *http.Cookie
		path   string
		body   string
		status int
		code   string
	}{
		{"non owner", bobCookie(t, authHandler), cloudInitConfigPath, `{"user":"bob","password":"longenough"}`, http.StatusForbidden, apiCodeForbidden},
		{"reserved user", aliceCookie(t, authHandler), cloudInitConfigPath, `{"user":"root","password":"longenough"}`, http.StatusBadRequest, "invalid_cloudinit"},
		{"no secret left", aliceCookie(t, authHandler), cloudInitConfigPath, `{"user":"alice","sshKeys":[]}`, http.StatusBadRequest, "invalid_cloudinit"},
		{"no cloud-init drive", adminCookie(t, authHandler), "/api/v1/vms/default/103/cloudinit", `{"user":"alice","password":"longenough"}`, http.StatusConflict, "cloudinit_unsupported"},
		{"saved", aliceCookie(t, authHandler), cloudInitConfigPath, `{"user":"alice","password":"longenough","sshKeys":["` + key + `"]}`, http.StatusNoContent, ""},
		{"stored password kept", aliceCookie(t, authHandler), cloudInitConfigPath, `{"user":"alice","sshKeys":[]}`, http.StatusNoContent, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, cloudInitRequest(http.MethodPut, tt.path, tt.body, tt.cookie))

			if recorder.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tt.status, recorder.Body.String())
			}

			if tt.code != "" {
				assertAPIError(t, recorder.Body.Bytes(), tt.code)
			}
		})
	}

	config, err := clustertest.For(t).GetCloudInitConfig(context.Background(), pvemock.Node01, 101)
	if err != nil || config.User != "alice" || len(config.SSHKeys) != 0 || !config.PasswordSet {
		t.Errorf("config = %+v, err = %v, want user alice, no key, password kept", config, err)
	}
}

// tenRSA4096Keys is the JSON list of the most keys a login may carry, about 7 KiB.
func tenRSA4096Keys(t *testing.T) string {
	t.Helper()

	blob := append([]byte("\x00\x00\x00\x07ssh-rsa\x00\x00\x00\x03\x01\x00\x01\x00\x00\x02\x01\x00"), slices.Repeat([]byte{0xAB}, 512)...)
	key := "ssh-rsa " + base64.StdEncoding.EncodeToString(blob) + " alice@workstation"

	keys, err := json.Marshal(slices.Repeat([]string{key}, 10))
	if err != nil {
		t.Fatal(err)
	}

	return string(keys)
}

//nolint:paralleltest // serial: shared fake VM and SQLite fixtures
func TestCloudInitLogin_AcceptsTenRSAKeys(t *testing.T) {
	login := `{"user":"alice","sshKeys":` + tenRSA4096Keys(t) + `}`

	t.Run("change", func(t *testing.T) {
		handler, authHandler, _ := newVMCloudInitHandler(t)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, cloudInitRequest(http.MethodPut, cloudInitConfigPath, login, aliceCookie(t, authHandler)))

		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204: %s", recorder.Code, recorder.Body.String())
		}
	})

	// A login needs a template: this refusal comes after decoding, so it proves
	// the body was read.
	t.Run("create", func(t *testing.T) {
		handler, authHandler, _ := newVMCreateHandler(t)
		recorder := postVMCreate(t, handler, `{"cluster":"default","name":"web-05","profileId":"medium","cloudInit":`+login+`}`, aliceCookie(t, authHandler))
		assertAPIError(t, recorder.Body.Bytes(), "invalid_cloudinit")
	})
}
