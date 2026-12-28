package cluster

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// formatServer answers the storage type and version lookups and records the
// form of the last write. An empty plugin makes the storage lookup fail.
func formatServer(t *testing.T, plugin, version string) (Proxmox, *url.Values) {
	t.Helper()

	var form url.Values

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes/node01/storage/{storage}/status", func(w http.ResponseWriter, _ *http.Request) {
			if plugin == "" {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}

			writeJSONFixture(t, w, `{"data":{"type":"`+plugin+`"}}`)
		})
		mux.HandleFunc("GET /api2/json/version", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":{"version":"`+version+`"}}`)
		})
		mux.HandleFunc("GET /api2/json/nodes/node01/qemu/101/config", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":{}}`)
		})

		write := func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}

			form = r.Form

			writeJSONFixture(t, w, `{"data":"UPID:test"}`)
		}
		mux.HandleFunc("POST /api2/json/nodes/node01/qemu", write)
		mux.HandleFunc("POST /api2/json/nodes/node01/qemu/101/clone", write)
		mux.HandleFunc("PUT /api2/json/nodes/node01/qemu/101/config", write)
	})

	return Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}, &form
}

const (
	qcow2Option       = "format=qcow2"
	testFormatStorage = "san"
)

// New disks are qcow2 on file storages only; copies also on LVM, where Proxmox
// would otherwise keep a raw source raw.
func TestDiskFormat_PerStorage(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		plugin              string
		wantNew, wantCopied bool
	}{
		{storagePluginDir, true, true},
		{pluginNFS, true, true},
		{"cifs", true, true},
		{storagePluginLVM, false, true},
		{storagePluginLVMThin, false, false},
		{"zfspool", false, false},
		{"rbd", false, false},
		{testPluginBTRFS, false, false},
		{"third-party", false, false},
		{"", false, false},
	} {
		t.Run(tc.plugin, func(t *testing.T) {
			t.Parallel()

			p, form := formatServer(t, tc.plugin, "9.1.2")
			ctx := t.Context()

			check := func(what, value string, want bool) {
				t.Helper()

				if got := strings.Contains(value, "qcow2"); got != want {
					t.Errorf("%s = %q, want qcow2 %t", what, value, want)
				}
			}

			if _, err := p.CreateVM(ctx, VMSpec{
				VMID: 101, Node: testNodeName, BIOS: biosOVMF, TPM: true,
				Disks: []DiskSpec{{Storage: testFormatStorage, SizeGB: 8, Bus: "scsi"}, {Storage: testFormatStorage, SizeGB: 4, Bus: "scsi"}},
			}); err != nil {
				t.Fatalf("CreateVM: %v", err)
			}

			for _, key := range []string{"scsi0", "scsi1", "efidisk0", tpmStateKey} {
				check(key, form.Get(key), tc.wantNew)
			}

			if _, err := p.AddDisk(ctx, testNodeName, testVMID, "scsi", testFormatStorage, 8); err != nil {
				t.Fatalf("AddDisk: %v", err)
			}

			check("added disk", form.Get("scsi0"), tc.wantNew)

			if _, err := p.CreateImageVM(ctx, ImageVMSpec{VMID: 101, Node: testNodeName, DiskStorage: testFormatStorage, ImageStorage: "local", ImageFile: "a.raw", UEFI: true}); err != nil {
				t.Fatalf("CreateImageVM: %v", err)
			}

			check("imported disk", form.Get(ImageDiskKey), tc.wantCopied)
			check("template efi disk", form.Get("efidisk0"), tc.wantNew)

			if _, err := p.CloneVM(ctx, CloneSpec{SourceVMID: testVMID, SourceNode: testNodeName, NewVMID: 102, Full: true, DiskStorages: []string{testFormatStorage}}); err != nil {
				t.Fatalf("CloneVM: %v", err)
			}

			check("full clone", form.Get("format"), tc.wantCopied)
		})
	}
}

// Proxmox refuses a format on a linked clone.
func TestCloneVM_LinkedSendsNoFormat(t *testing.T) {
	t.Parallel()

	p, form := formatServer(t, pluginNFS, "9.1.2")
	if _, err := p.CloneVM(t.Context(), CloneSpec{SourceVMID: testVMID, SourceNode: testNodeName, NewVMID: 102, DiskStorages: []string{testFormatStorage}}); err != nil {
		t.Fatalf("CloneVM: %v", err)
	}

	if form.Has("format") {
		t.Errorf("format = %q, want none", form.Get("format"))
	}
}

func TestTPMFormat_NeedsProxmox91(t *testing.T) {
	t.Parallel()

	for version, want := range map[string]bool{"8.4.1": false, "9.0.11": false, "9.1": true, "9.1.2": true, "10.0.1": true, "unreadable": false} {
		p, form := formatServer(t, pluginNFS, version)

		if _, err := p.CreateVM(t.Context(), VMSpec{VMID: 101, Node: testNodeName, BIOS: biosOVMF, TPM: true, Disks: []DiskSpec{{Storage: "nas", SizeGB: 8, Bus: "scsi"}}}); err != nil {
			t.Fatalf("CreateVM: %v", err)
		}

		if got := strings.Contains(form.Get(tpmStateKey), qcow2Option); got != want {
			t.Errorf("version %s: tpmstate0 = %q, want qcow2 %t", version, form.Get(tpmStateKey), want)
		}
	}
}

// Proxmox applies one format to the whole copy and falls back to the default
// where a storage does not support it, so one storage that needs qcow2 is enough.
func TestCloneVM_AnyStorageCanNeedQCOW2(t *testing.T) {
	t.Parallel()

	var form url.Values

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes/node01/storage/{storage}/status", func(w http.ResponseWriter, r *http.Request) {
			writeJSONFixture(t, w, `{"data":{"type":"`+r.PathValue("storage")+`"}}`)
		})
		mux.HandleFunc("POST /api2/json/nodes/node01/qemu/101/clone", func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}

			form = r.Form

			writeJSONFixture(t, w, `{"data":"UPID:test"}`)
		})
	})
	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	if _, err := p.CloneVM(t.Context(), CloneSpec{SourceVMID: testVMID, SourceNode: testNodeName, NewVMID: 102, Full: true, DiskStorages: []string{"zfspool", pluginNFS}}); err != nil {
		t.Fatalf("CloneVM: %v", err)
	}

	if got := form.Get("format"); got != DiskFormatQCOW2 {
		t.Errorf("format = %q, want qcow2 for the disk on NFS", got)
	}
}
