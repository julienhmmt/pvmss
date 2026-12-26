package httpapi_test

import (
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
		"/api/v1/admin/nodes/toggle":    `{"name":"pve-node-01","enabled":true}`,
	} {
		if rec := adminPost(t, handler, authHandler, cookie, target, approval); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, rec.Code, rec.Body.String())
		}
	}

	if rec := adminPost(t, handler, authHandler, cookie, path, body); rec.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}

	awaitTemplateBuild(t, func() string {
		return adminGet(t, handler, authHandler, cookie, path+"?cluster=default").Body.String()
	})
}

//nolint:paralleltest // serial: shared fake dataset and database fixture
func TestAdminCloudImages_SeveralNodes(t *testing.T) {
	handler, authHandler, _ := newAdminHandler(t)
	cookie := adminCookie(t, authHandler)

	for _, body := range []string{
		`{"name":"vmbr0","node":"pve-node-02","enabled":true}`,
		`{"name":"vmbr2","node":"pve-node-02","enabled":true}`,
	} {
		if rec := adminPost(t, handler, authHandler, cookie, "/api/v1/admin/bridges/toggle", body); rec.Code != http.StatusOK {
			t.Fatalf("approve bridge = %d %s", rec.Code, rec.Body.String())
		}
	}

	body := adminGet(t, handler, authHandler, cookie, "/api/v1/admin/cloud-images?cluster=default").Body.String()

	// The third node is offline: its storages are left out.
	for name, want := range map[string]string{
		"local image":    `{"storage":"local","shared":false,"nodes":["pve-node-01"],"file":"debian-13-genericcloud-amd64.qcow2"`,
		"shared image":   `{"storage":"nfs-images","shared":true,"nodes":["pve-node-01","pve-node-02"],"file":"ubuntu-24.04-server-cloudimg-amd64.qcow2"`,
		"shared storage": `{"name":"nfs-images","shared":true,"nodes":["pve-node-01","pve-node-02"]}`,
		"bridge comment": `"bridges":[{"name":"vmbr0","comment":""},{"name":"vmbr2","comment":"guest VLAN"}]`,
		"offline node":   `{"name":"pve-node-03","online":false,`,
	} {
		if strings.Count(body, want) != 1 {
			t.Errorf("%s: want one %s in %s", name, want, body)
		}
	}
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
