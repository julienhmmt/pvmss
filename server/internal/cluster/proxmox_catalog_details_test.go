package cluster

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
)

// templateDetailsConfig is a template config carrying every field the admin
// template details read: hardware, NIC, description, OS, tags and guest agent.
const templateDetailsConfig = `{"data":{
	"scsi0":"local-lvm:vm-9000-disk-0,size=8G",
	"sockets":2,"cores":2,"memory":4096,
	"net0":"virtio=AA:BB:CC:DD:EE:FF,bridge=vmbr0,tag=20",
	"description":"Debian 12 cloud image",
	"ostype":"l26",
	"tags":"golden;linux",
	"agent":"enabled=1,fstrim_cloned_disks=1",
	"ide3":"local-lvm:cloudinit"
}}`

func registerTemplateDetailsRoutes(t *testing.T, mux *http.ServeMux) {
	t.Helper()

	mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONFixture(t, w, `{"data":[{"type":"qemu","node":"pve-node-02","vmid":9000,"name":"debian-12-cloud","template":1}]}`)
	})
	mux.HandleFunc("GET /api2/json/nodes/pve-node-02/qemu/9000/config", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONFixture(t, w, templateDetailsConfig)
	})
}

func assertTemplateDetails(t *testing.T, tmpl TemplateVM) {
	t.Helper()

	if tmpl.Sockets != 2 || tmpl.Cores != 2 {
		t.Errorf("sockets/cores = %d/%d, want 2/2", tmpl.Sockets, tmpl.Cores)
	}

	if tmpl.MemoryTotal != 4096*bytesPerMiBConfig {
		t.Errorf("MemoryTotal = %d, want 4096 MiB", tmpl.MemoryTotal)
	}

	if tmpl.Description != "Debian 12 cloud image" {
		t.Errorf("Description = %q", tmpl.Description)
	}

	if tmpl.OSType != "l26" {
		t.Errorf("OSType = %q, want l26", tmpl.OSType)
	}

	if !slices.Equal(tmpl.Tags, []string{"golden", "linux"}) {
		t.Errorf("Tags = %v, want [golden linux]", tmpl.Tags)
	}

	if !tmpl.Agent {
		t.Errorf("Agent = false, want true")
	}

	if !tmpl.CloudInitCapable {
		t.Errorf("CloudInitCapable = false, want true (ide3 holds a cloud-init drive)")
	}

	if tmpl.DiskCount != 1 || tmpl.DiskTotal != 8<<30 {
		t.Errorf("disk count/total = %d/%d, want 1/8GiB", tmpl.DiskCount, tmpl.DiskTotal)
	}

	if len(tmpl.NetworkInterfaces) != 1 || tmpl.NetworkInterfaces[0].Bridge != "vmbr0" {
		t.Fatalf("NetworkInterfaces = %+v, want one vmbr0 NIC", tmpl.NetworkInterfaces)
	}
}

func TestProxmox_ListTemplates_HydratesDetails(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) { registerTemplateDetailsRoutes(t, mux) })
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	templates, err := p.ListTemplates(context.Background())
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}

	if len(templates) != 1 {
		t.Fatalf("expected 1 template, got %d", len(templates))
	}

	assertTemplateDetails(t, templates[0])
}

func TestProxmox_TemplateByVMID_HydratesDetails(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) { registerTemplateDetailsRoutes(t, mux) })
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	tmpl, err := p.TemplateByVMID(context.Background(), 9000)
	if err != nil {
		t.Fatalf("TemplateByVMID: %v", err)
	}

	assertTemplateDetails(t, tmpl)
}

func TestProxmox_ListTemplates_UnreadableConfigKeepsNoDetails(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":[{"type":"qemu","node":"pve-node-02","vmid":9000,"name":"x","template":1}]}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/pve-node-02/qemu/9000/config", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
	})
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	templates, err := p.ListTemplates(context.Background())
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}

	if len(templates) != 1 || !templates[0].DiskUnreadable || templates[0].Description != "" || templates[0].Agent {
		t.Fatalf("unreadable row = %+v, want DiskUnreadable with no details", templates)
	}

	if _, err := p.TemplateByVMID(context.Background(), 404); !errors.Is(err, ErrNotFound) {
		t.Fatalf("TemplateByVMID unknown = %v, want ErrNotFound", err)
	}
}
