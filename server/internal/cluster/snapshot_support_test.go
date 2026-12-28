package cluster

import (
	"context"
	"net/http"
	"slices"
	"testing"
)

const testPluginBTRFS = "btrfs"

// The table is volume_has_feature('snapshot') of each Proxmox storage plugin.
func TestStorageSnapshotSupport(t *testing.T) {
	t.Parallel()

	cases := []struct {
		plugin, format string
		want           SnapshotSupport
	}{
		{"zfspool", "", SnapshotSupported},
		{"zfs", "", SnapshotSupported},
		{storagePluginLVMThin, testDiskFormatRaw, SnapshotSupported},
		{"rbd", "", SnapshotSupported},
		{testPluginBTRFS, testDiskFormatRaw, SnapshotSupported},
		{testPluginBTRFS, testDiskFormatQCow2, SnapshotSupported},
		{testPluginBTRFS, "vmdk", SnapshotNeedsQCOW2},
		{storagePluginDir, testDiskFormatQCow2, SnapshotSupported},
		{pluginNFS, testDiskFormatQCow2, SnapshotSupported},
		{"cifs", testDiskFormatQCow2, SnapshotSupported},
		{"cephfs", testDiskFormatQCow2, SnapshotSupported},
		{"glusterfs", testDiskFormatQCow2, SnapshotSupported},
		{storagePluginDir, testDiskFormatRaw, SnapshotNeedsQCOW2},
		{pluginNFS, "vmdk", SnapshotNeedsQCOW2},
		{storagePluginDir, "", SnapshotNeedsQCOW2},
		{storagePluginLVM, testDiskFormatQCow2, SnapshotSupported},
		{storagePluginLVM, testDiskFormatRaw, SnapshotNeedsQCOW2},
		{storagePluginLVM, "", SnapshotNeedsQCOW2},
		{"iscsi", "", SnapshotUnsupported},
		{"iscsidirect", "", SnapshotUnsupported},
		{"esxi", "vmdk", SnapshotUnsupported},
		{"pbs", "", SnapshotUnsupported},
		{"third-party", "", SnapshotUnknown},
	}

	for _, tc := range cases {
		t.Run(tc.plugin+"/"+tc.format, func(t *testing.T) {
			t.Parallel()

			if got := StorageSnapshotSupport(tc.plugin, tc.format); got != tc.want {
				t.Errorf("StorageSnapshotSupport(%q, %q) = %d, want %d", tc.plugin, tc.format, got, tc.want)
			}
		})
	}
}

func TestParseSnapshotVolumes(t *testing.T) {
	t.Parallel()

	volumes := parseSnapshotVolumes(proxmoxVMConfig{
		"scsi0":     "san:vm-101-disk-0.qcow2,size=32G",
		"ide2":      "nas:101/vm-101-disk-3.raw,size=1G", // a data disk in the CD-ROM slot
		"ide3":      "san:vm-101-cloudinit,media=cdrom",
		"sata0":     "local:iso/debian-12.iso,media=cdrom,size=600M",
		"sata1":     "none",
		"efidisk0":  "san:vm-101-disk-1.qcow2,efitype=4m,size=4M",
		"tpmstate0": "san:vm-101-disk-2,size=4M,version=v2.0",
	})

	got := make([]string, 0, len(volumes))
	for _, volume := range volumes {
		got = append(got, volume.Key+" "+volume.Storage+" "+volume.Format)
	}

	want := []string{"scsi0 san qcow2", "ide2 nas raw", "efidisk0 san qcow2", "tpmstate0 san "}
	if !slices.Equal(got, want) {
		t.Errorf("volumes = %q, want %q", got, want)
	}
}

func TestProxmox_SnapshotAvailable(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]bool{
		`{"data":{"hasFeature":1,"nodes":["node01"]}}`: true,
		`{"data":{"hasFeature":0,"nodes":[]}}`:         false,
	} {
		srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
			mux.HandleFunc("GET /api2/json/nodes/node01/qemu/101/feature", func(w http.ResponseWriter, r *http.Request) {
				if feature := r.URL.Query().Get("feature"); feature != "snapshot" {
					t.Errorf("feature = %q, want snapshot", feature)
				}

				writeJSONFixture(t, w, body)
			})
		})

		p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

		got, err := p.SnapshotAvailable(context.Background(), testNodeName, testVMID)
		if err != nil || got != want {
			t.Errorf("SnapshotAvailable(%s) = %t, %v, want %t", body, got, err, want)
		}
	}
}

func TestProxmox_SnapshotAvailable_ReportsFailure(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes/node01/qemu/101/feature", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}
	if _, err := p.SnapshotAvailable(context.Background(), testNodeName, testVMID); err == nil {
		t.Error("SnapshotAvailable error = nil, want the rejection")
	}
}
