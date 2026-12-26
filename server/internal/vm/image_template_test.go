package vm_test

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/config"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strings"
	"testing"
	"time"
)

const demoCloudImage = "debian-13-genericcloud-amd64.qcow2"

func imageRequest() vm.ImageTemplateRequest {
	return vm.ImageTemplateRequest{
		Cluster: clustertest.Name, Node: pvemock.Node01, Name: "debian-13", ImageStorage: pvemock.StorageLocal,
		File: demoCloudImage, DiskStorage: pvemock.StorageLocalLVM, Bridge: "vmbr0", UEFI: true,
	}
}

func newTemplateBuilds(t *testing.T) (*vm.TemplateBuilds, *store.Store, *clustertest.Cluster) {
	t.Helper()

	ctx := context.Background()

	st, err := store.Open(config.Configuration{DBPath: t.TempDir() + "/builds.db", LogLevel: "error", LogFormat: "json", LogOutput: "stdout"})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = st.Close() })

	if err := st.SetStorageEnabled(ctx, clustertest.Name, pvemock.StorageLocalLVM, pvemock.Node01, true); err != nil {
		t.Fatal(err)
	}

	if err := st.SetBridgeEnabled(ctx, clustertest.Name, pvemock.Node01, "vmbr0", true); err != nil {
		t.Fatal(err)
	}

	if err := st.SetNodeEnabled(ctx, clustertest.Name, pvemock.Node01, true); err != nil {
		t.Fatal(err)
	}

	return vm.NewTemplateBuilds(st, slog.New(slog.DiscardHandler)), st, clustertest.New(t)
}

func awaitBuild(t *testing.T, builds *vm.TemplateBuilds) vm.TemplateBuild {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if rows := builds.List(clustertest.Name); len(rows) > 0 && (rows[0].Step == vm.BuildDone || rows[0].Step == vm.BuildFailed) {
			return rows[0]
		}
	}

	t.Fatal("the build did not end")

	return vm.TemplateBuild{}
}

func TestTemplateBuilds_FromStoredImage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	builds, st, pve := newTemplateBuilds(t)

	if _, err := builds.Start(ctx, pve, imageRequest()); err != nil {
		t.Fatal(err)
	}

	build := awaitBuild(t, builds)
	if build.Step != vm.BuildDone || build.VMID == 0 {
		t.Fatalf("build = %+v", build)
	}

	template, err := pve.TemplateByVMID(ctx, build.VMID)
	if err != nil || !vm.SupportsCloudInitLogin(template) || template.DiskStorage != pvemock.StorageLocalLVM || template.DiskSizeGB != vm.DefaultImageDiskGB {
		t.Errorf("template = %+v, %v", template, err)
	}

	approved, err := st.CatalogTemplatesEnabled(ctx, clustertest.Name)
	if err != nil || len(approved) != 1 || approved[0].VMID != build.VMID || !approved[0].Enabled {
		t.Errorf("approved = %+v, %v", approved, err)
	}

	checkImageForm(t, pve.WritesTo(build.VMID)[0].Form)
}

// checkImageForm checks the hardware of a template built with the defaults.
func checkImageForm(t *testing.T, form url.Values) {
	t.Helper()

	for key, want := range map[string]string{
		"scsi0": "local-lvm:0,import-from=local:import/" + demoCloudImage + ",discard=on,iothread=1",
		"bios":  "ovmf", "machine": "q35", "efidisk0": "local-lvm:1,efitype=4m,pre-enrolled-keys=0",
		"cores": "2", "memory": "2048", "keyboard": "en-us", "vga": "virtio",
	} {
		if got := form.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestTemplateBuilds_Hardware(t *testing.T) {
	t.Parallel()

	builds, _, pve := newTemplateBuilds(t)

	req := imageRequest()
	req.CPUCores = vm.MaxCPUCores + 1

	if _, err := builds.Start(context.Background(), pve, req); !errors.Is(err, vm.ErrOutOfRange) {
		t.Errorf("too many cores = %v, want ErrOutOfRange", err)
	}

	// The image is larger than the disk asked for: it keeps its size.
	req.CPUCores, req.MemoryMB, req.DiskGB, req.UEFI = 4, 4096, 1, false

	if _, err := builds.Start(context.Background(), pve, req); err != nil {
		t.Fatal(err)
	}

	build := awaitBuild(t, builds)

	template, err := pve.TemplateByVMID(context.Background(), build.VMID)
	if err != nil || template.DiskSizeGB != 3 {
		t.Errorf("template = %+v, %v", template, err)
	}

	form := pve.WritesTo(build.VMID)[0].Form
	if form.Get("cores") != "4" || form.Get("memory") != "4096" || form.Has("bios") || form.Has("efidisk0") || form.Has("vga") {
		t.Errorf("form = %v", form)
	}
}

func TestTemplateBuilds_Download(t *testing.T) {
	t.Parallel()

	builds, _, pve := newTemplateBuilds(t)

	req := imageRequest()
	req.File, req.URL, req.Checksum = "", "https://cloud.example/noble/noble-server-cloudimg-amd64.img?x=1", strings.Repeat("AB", 32)

	if _, err := builds.Start(context.Background(), pve, req); err != nil {
		t.Fatal(err)
	}

	if build := awaitBuild(t, builds); build.Step != vm.BuildDone || build.Image != "noble-server-cloudimg-amd64.qcow2" {
		t.Fatalf("build = %+v", build)
	}

	form := pve.Writes()[0].Form
	if form.Get("filename") != "noble-server-cloudimg-amd64.qcow2" || form.Get("checksum-algorithm") != "sha256" || form.Get("checksum") != strings.Repeat("ab", 32) {
		t.Errorf("download = %v", form)
	}

	if _, err := builds.Start(context.Background(), pve, req); !errors.Is(err, vm.ErrImageExists) {
		t.Errorf("second download = %v, want ErrImageExists", err)
	}
}

func TestTemplateBuilds_Failure(t *testing.T) {
	t.Parallel()

	builds, st, pve := newTemplateBuilds(t)
	pve.Mock.FailNextTask("no space left on device")

	if _, err := builds.Start(context.Background(), pve, imageRequest()); err != nil {
		t.Fatal(err)
	}

	if build := awaitBuild(t, builds); build.Step != vm.BuildFailed || !strings.Contains(build.Error, "no space left on device") {
		t.Errorf("build = %+v", build)
	}

	if approved, err := st.CatalogTemplatesEnabled(context.Background(), clustertest.Name); err != nil || len(approved) != 0 {
		t.Errorf("approved = %+v, %v, want none", approved, err)
	}
}

func TestTemplateBuilds_Refusals(t *testing.T) {
	t.Parallel()

	builds, _, pve := newTemplateBuilds(t)

	for name, testCase := range map[string]struct {
		change func(*vm.ImageTemplateRequest)
		want   error
	}{
		"bad name":           {func(r *vm.ImageTemplateRequest) { r.Name = "two words" }, vm.ErrInvalidName},
		"unknown image":      {func(r *vm.ImageTemplateRequest) { r.File = "other.qcow2" }, vm.ErrInvalidImage},
		"unapproved storage": {func(r *vm.ImageTemplateRequest) { r.DiskStorage = pvemock.StorageCeph }, vm.ErrImageTarget},
		"unapproved bridge":  {func(r *vm.ImageTemplateRequest) { r.Bridge = "vmbr1" }, vm.ErrImageTarget},
		"other scheme":       {func(r *vm.ImageTemplateRequest) { r.URL = "file:///etc/passwd.raw" }, vm.ErrInvalidImage},
		"credentials":        {func(r *vm.ImageTemplateRequest) { r.URL = "https://a:b@cloud.example/a.qcow2" }, vm.ErrInvalidImage},
		"not an image":       {func(r *vm.ImageTemplateRequest) { r.URL = "https://cloud.example/a.tar.gz" }, vm.ErrInvalidImage},
		"bad checksum":       {func(r *vm.ImageTemplateRequest) { r.URL, r.Checksum = "https://cloud.example/a.qcow2", "abc" }, vm.ErrInvalidImage},
	} {
		req := imageRequest()
		testCase.change(&req)

		if _, err := builds.Start(context.Background(), pve, req); !errors.Is(err, testCase.want) {
			t.Errorf("%s: err = %v, want %v", name, err, testCase.want)
		}
	}

	if writes := pve.Writes(); len(writes) != 0 {
		t.Errorf("writes = %v, want none", clustertest.Lines(writes))
	}
}

func TestTemplateBuilds_OneAtATime(t *testing.T) {
	t.Parallel()

	builds, _, pve := newTemplateBuilds(t)
	pve.Mock.TaskDuration = 100 * time.Millisecond

	if _, err := builds.Start(context.Background(), pve, imageRequest()); err != nil {
		t.Fatal(err)
	}

	if _, err := builds.Start(context.Background(), pve, imageRequest()); !errors.Is(err, vm.ErrBuildRunning) {
		t.Errorf("second build = %v, want ErrBuildRunning", err)
	}

	awaitBuild(t, builds)
}

var _ vm.ImageTemplateClient = cluster.Proxmox{}
