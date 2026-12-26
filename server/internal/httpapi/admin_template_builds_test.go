package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminTemplateBuilds(t *testing.T) {
	const path = "/api/v1/admin/template-builds"

	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	body := `{"node":"pve-node-01","name":"debian-13","imageStorage":"local","file":"debian-13-genericcloud-amd64.qcow2","diskStorage":"local-lvm","bridge":"vmbr0"}`

	if rec := adminPost(t, handler, authHandler, cookie, path, body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "image_target_not_approved") {
		t.Errorf("before approval = %d %s", rec.Code, rec.Body.String())
	}

	for target, approval := range map[string]string{
		"/api/v1/admin/storages/toggle": `{"name":"local-lvm","node":"pve-node-01","enabled":true}`,
		"/api/v1/admin/bridges/toggle":  `{"name":"vmbr0","node":"pve-node-01","enabled":true}`,
	} {
		if rec := adminPost(t, handler, authHandler, cookie, target, approval); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, rec.Code, rec.Body.String())
		}
	}

	var options struct {
		Images, ImportStorages, DiskStorages, Bridges []map[string]any
	}

	rec := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/cloud-images?cluster=default")
	if err := json.Unmarshal(rec.Body.Bytes(), &options); err != nil || len(options.Images) != 1 || len(options.ImportStorages) != 2 || len(options.DiskStorages) == 0 || len(options.Bridges) == 0 {
		t.Errorf("options = %d %s", rec.Code, rec.Body.String())
	}

	if rec := adminPost(t, handler, authHandler, cookie, path, body); rec.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}

	awaitTemplateBuild(t, func() string {
		return adminGet(t, handler, authHandler, cookie, path+"?cluster=default").Body.String()
	})
}

func awaitTemplateBuild(t *testing.T, builds func() string) {
	t.Helper()

	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		body := builds()
		if strings.Contains(body, `"step":"done"`) {
			return
		}

		if time.Now().After(deadline) || strings.Contains(body, `"step":"failed"`) {
			t.Fatalf("builds = %s", body)
		}
	}
}
