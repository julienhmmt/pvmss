package cluster

import (
	"context"
	"net/http"
	"testing"
)

func TestProxmox_SetBootOrder(t *testing.T) {
	t.Parallel()

	var gotBoot string

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("PUT /api2/json/nodes/node01/qemu/101/config", func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}

			gotBoot = r.FormValue("boot")

			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	if err := p.SetBootOrder(context.Background(), testNodeName, testVMID, []string{cdromDiskKey, diskKeySCSI0}); err != nil {
		t.Fatalf("SetBootOrder: %v", err)
	}

	if gotBoot != "order="+cdromDiskKey+";"+diskKeySCSI0 {
		t.Errorf("boot = %q, want order=%s;%s", gotBoot, cdromDiskKey, diskKeySCSI0)
	}
}

func TestProxmox_SetBootOrder_EmptyDeletes(t *testing.T) {
	t.Parallel()

	var gotDelete string

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("PUT /api2/json/nodes/node01/qemu/101/config", func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}

			gotDelete = r.FormValue("delete")

			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	if err := p.SetBootOrder(context.Background(), testNodeName, testVMID, nil); err != nil {
		t.Fatalf("SetBootOrder: %v", err)
	}

	if gotDelete != "boot" {
		t.Errorf("delete = %q, want boot", gotDelete)
	}
}
