package vm_test

import (
	"context"
	"errors"
	"log/slog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"slices"
	"strings"
	"testing"
)

var errInjectedAddDisk = errors.New("injected add disk failure")

// fixedFreeSpaceChecker reports one caller-controlled free-space figure for
// every storage, so a clone test can hit the exact boundary it needs.
type fixedFreeSpaceChecker struct {
	free int64
}

func (checker *fixedFreeSpaceChecker) StorageFreeSpace(context.Context, string, string) (int64, error) {
	return checker.free, nil
}

// failFirstAddDiskWriter delegates every write to the fake except the first
// AddDisk, which fails before touching the fake dataset.
type failFirstAddDiskWriter struct {
	*clustertest.Cluster
	failed bool
}

func (writer *failFirstAddDiskWriter) AddDisk(ctx context.Context, node string, vmid int, bus, storage string, sizeGB int) (string, error) {
	if !writer.failed {
		writer.failed = true
		return "", errInjectedAddDisk
	}

	return writer.Cluster.AddDisk(ctx, node, vmid, bus, storage, sizeGB)
}

// createTemplateWithWriter runs a template clone with a writer test double
// while keeping the fake as creator, free-space reader and template reader.
func createTemplateWithWriter(t *testing.T, fixture createFixture, writer vm.HardwareUpdater, req vm.CreateRequest) (vm.CreateResult, error) {
	t.Helper()

	return createTemplateWithWriterAndReader(t, fixture, writer, fixture.fake, req)
}

func createTemplateWithWriterAndReader(t *testing.T, fixture createFixture, writer vm.HardwareUpdater, templates vm.TemplateReader, req vm.CreateRequest) (vm.CreateResult, error) {
	t.Helper()

	return createTemplateWithFreeSpace(t, fixture, writer, templates, fixture.fake, req)
}

func createTemplateWithFreeSpace(t *testing.T, fixture createFixture, writer vm.HardwareUpdater, templates vm.TemplateReader, freeSpace vm.FreeSpaceChecker, req vm.CreateRequest) (vm.CreateResult, error) {
	t.Helper()

	return vm.Create(context.Background(), aliceIdentity(), req.Cluster, req, vm.CreateDeps{
		Store:     fixture.store,
		Creator:   fixture.fake,
		Writer:    writer,
		FreeSpace: freeSpace,
		Audit:     fixture.store,
		Log:       slog.New(slog.DiscardHandler),
		Policy:    policy.New(fixture.store, nil),
		Templates: templates,
	})
}

func templateExtraDisksRequest() vm.CreateRequest {
	req := templateRequest(9000)
	req.Disk.Bus = string(cluster.DiskBusSCSI)
	req.Disk.SizeGB = 20
	req.StartAfterCreate = true
	req.Disks = []vm.DiskRequest{
		{Bus: string(cluster.DiskBusSCSI), Storage: testStorageLocal, SizeGB: 5},
		{Bus: string(cluster.DiskBusSATA), Storage: testStorageLocal, SizeGB: 7},
	}

	return req
}

// TestCreate_TemplateClone_ExtraDisksWriteOrder - the clone boot disk keeps
// its template bus, matching the read-only UI value, and extras are written
// after hardware/resize but before the requested start.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_ExtraDisksWriteOrder(t *testing.T) {
	fixture := newCreateFixture(t)

	result, err := fixture.create(t, aliceIdentity(), templateExtraDisksRequest())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", result.Warnings)
	}

	steps := clustertest.Steps(clustertest.For(t).WritesTo(result.VMID))

	want := []string{"clone", "config cores,memory,sockets,tags", "resize scsi0", "config scsi1", "config sata0", actionStart}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps = %q, want clone/hardware/resize/disk adds/start %q", steps, want)
	}
}

// TestCreate_TemplateClone_ExtraDiskFailureKeepsStopped - the first failed
// extra disk is a partial success: the clone stays, later disks and the start
// are skipped, and the accepted result explains why the VM is stopped.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_ExtraDiskFailureKeepsStopped(t *testing.T) {
	fixture := newCreateFixture(t)
	writer := &failFirstAddDiskWriter{Cluster: fixture.fake}

	result, err := createTemplateWithWriter(t, fixture, writer, templateExtraDisksRequest())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "extra disk 2") {
		t.Fatalf("warnings = %v, want one warning naming extra disk 2", result.Warnings)
	}

	steps := clustertest.Steps(clustertest.For(t).WritesTo(result.VMID))
	for _, step := range steps {
		if step == "config sata0" || step == actionStart {
			t.Fatalf("step %q reached the cluster after the first add failed: %q", step, steps)
		}
	}

	snap, err := fixture.fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, machine := range snap.VMs {
		if machine.VMID == result.VMID {
			if machine.Status != cluster.VMStopped {
				t.Fatalf("clone status = %q, want stopped", machine.Status)
			}

			return
		}
	}

	t.Fatalf("clone %d missing after partial disk failure", result.VMID)
}

// TestCreate_TemplateClone_ExtraDiskWarningCountsInheritedDisks - the warning
// ordinal matches the wizard label: with three inherited disks, the first
// extra is disk four, not disk two.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_ExtraDiskWarningCountsInheritedDisks(t *testing.T) {
	fixture := newCreateFixture(t)
	writer := &failFirstAddDiskWriter{Cluster: fixture.fake}
	req := templateRequest(9000)
	req.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusSATA), Storage: testStorageLocal, SizeGB: 5}}

	result, err := createTemplateWithWriterAndReader(t, fixture, writer, multiDiskTemplateClient{Cluster: clustertest.For(t)}, req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "extra disk 4") {
		t.Fatalf("warnings = %v, want one warning naming extra disk 4", result.Warnings)
	}
}

// TestCreate_TemplateClone_ExtraDisksCountTowardDiskCap - a template at the
// disk-count cap may still be cloned, but even one requested extra crosses it.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_ExtraDisksCountTowardDiskCap(t *testing.T) {
	tests := []struct {
		name    string
		extras  int
		wantErr error
	}{
		{name: "template exactly at cap allowed", extras: 0},
		{name: "one extra over cap refused", extras: 1, wantErr: policy.ErrGabaritExceeded},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCreateFixture(t)

			gabarit := policy.DefaultGabarit()
			gabarit.MaxDisksPerVM = 3

			if err := policy.New(fixture.store, nil).SetPolicy(context.Background(), testClusterName, gabarit, -1); err != nil {
				t.Fatalf("SetPolicy: %v", err)
			}

			req := templateRequest(9000)
			for range tt.extras {
				req.Disks = append(req.Disks, vm.DiskRequest{Bus: string(cluster.DiskBusSATA), Storage: testStorageLocal, SizeGB: 5})
			}

			_, err := createWithTemplates(t, fixture, multiDiskTemplateClient{Cluster: clustertest.For(t)}, req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// TestCreate_TemplateClone_TotalDiskGBIncludesInheritedDisks - the total-size
// cap counts the template's secondary disks as well as the requested boot
// enlargement and extras.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_TotalDiskGBIncludesInheritedDisks(t *testing.T) {
	fixture := newCreateFixture(t)

	gabarit := policy.DefaultGabarit()
	gabarit.MaxDiskPerVMGB = 30

	if err := policy.New(fixture.store, nil).SetPolicy(context.Background(), testClusterName, gabarit, -1); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}

	req := templateRequest(9000)
	req.Disk.SizeGB = 20
	req.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusSATA), Storage: testStorageLocal, SizeGB: 5}}

	_, err := createWithTemplates(t, fixture, multiDiskTemplateClient{Cluster: clustertest.For(t)}, req)
	if !errors.Is(err, policy.ErrGabaritExceeded) {
		t.Fatalf("err = %v, want ErrGabaritExceeded", err)
	}
}

// TestCreate_TemplateClone_ExtraDisksUseInheritedBusDistribution - live
// discovery knows which buses the template's secondary disks occupy. Four
// SATA extras fit beside the two inherited SATA disks; the fifth crosses the
// six-slot SATA cap before the clone is dispatched.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_ExtraDisksUseInheritedBusDistribution(t *testing.T) {
	tests := []struct {
		name    string
		extras  int
		wantErr error
	}{
		{name: "four sata extras fit beside two inherited", extras: 4},
		{name: "fifth sata extra overflows inherited slots", extras: 5, wantErr: vm.ErrBusFull},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCreateFixture(t)

			req := templateRequest(9000)
			for range tt.extras {
				req.Disks = append(req.Disks, vm.DiskRequest{Bus: string(cluster.DiskBusSATA), Storage: testStorageLocal, SizeGB: 1})
			}

			fixture.fake.Mock.Change(func(data *pvemock.Dataset) {
				data.Guests[9000].Config["sata0"] = testDiskStorage + ":base-9000-disk-1,size=5G"
				data.Guests[9000].Config["sata1"] = testDiskStorage + ":base-9000-disk-2,size=7G"
			})

			result, err := createWithTemplates(t, fixture, multiDiskTemplateClient{Cluster: clustertest.For(t)}, req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}

			if tt.wantErr != nil {
				if calls := clustertest.For(t).Writes(); len(calls) != 0 {
					t.Fatalf("refused clone reached the cluster: %+v", calls)
				}

				return
			}

			var diskKeys []string

			for _, step := range clustertest.Steps(clustertest.For(t).WritesTo(result.VMID)) {
				if key, isAdd := strings.CutPrefix(step, "config sata"); isAdd {
					diskKeys = append(diskKeys, "sata"+key)
				}
			}

			if want := []string{"sata2", "sata3", "sata4", "sata5"}; !slices.Equal(diskKeys, want) {
				t.Fatalf("added disk keys = %v, want %v", diskKeys, want)
			}
		})
	}
}

// TestCreate_TemplateClone_FullCloneFreeSpaceIncludesInheritedDisks - a target
// storage different from the template's forces a full copy. The live free-space
// gate therefore checks the boot resize plus the secondary disks copied by the
// clone, not only the boot disk and requested extras.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_FullCloneFreeSpaceIncludesInheritedDisks(t *testing.T) {
	fixture := newCreateFixture(t)
	req := templateRequest(9000)
	req.Disk.Storage = testStorageLocal

	// The request resizes the 8 GB boot disk to 20 GB and the template carries
	// 12 GB of secondary disks, so the full clone needs 32 GB on local. 31 GB
	// passes only if the secondary disks are omitted.
	freeSpace := &fixedFreeSpaceChecker{free: 31 << 30}

	_, err := createTemplateWithFreeSpace(t, fixture, fixture.fake, multiDiskTemplateClient{Cluster: clustertest.For(t)}, freeSpace, req)
	if !errors.Is(err, vm.ErrInsufficientDiskSpace) {
		t.Fatalf("err = %v, want ErrInsufficientDiskSpace", err)
	}

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Fatalf("refused clone reached the cluster: %+v", calls)
	}
}

// unavailableTemplateReader simulates discovery being down while the stored
// approval remains usable.
type unavailableTemplateReader struct {
	*clustertest.Cluster
}

func (unavailableTemplateReader) TemplateByVMID(context.Context, int) (cluster.TemplateVM, error) {
	return cluster.TemplateVM{}, cluster.ErrUnreachable
}

// TestCreate_TemplateClone_DiscoveryDownBusFallbackIsSafe - with only the
// stored aggregate count available, the validator cannot know which bus the
// secondary disks occupy. It charges that count to every bus, so a dense
// template cannot slip an overflowing IDE layout through to the post-clone
// warning path. This is deliberately over-strict until the catalog stores a
// per-bus distribution.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_DiscoveryDownBusFallbackIsSafe(t *testing.T) {
	fixture := newCreateFixture(t)

	if err := fixture.store.UpdateTemplateDiskCount(context.Background(), testClusterName, 9000, 2); err != nil {
		t.Fatalf("UpdateTemplateDiskCount: %v", err)
	}

	req := templateRequest(9000)
	req.Disks = []vm.DiskRequest{{Bus: string(cluster.DiskBusIDE), Storage: testStorageLocal, SizeGB: 1}}

	_, err := createWithTemplates(t, fixture, unavailableTemplateReader{Cluster: clustertest.For(t)}, req)
	if !errors.Is(err, vm.ErrBusFull) {
		t.Fatalf("err = %v, want ErrBusFull", err)
	}

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Fatalf("refused clone reached the cluster: %+v", calls)
	}
}

// TestCreate_TemplateClone_DiskCountStoredFallback - when live discovery is
// unavailable, the approval row's disk_count still enforces maxDisksPerVM.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_DiskCountStoredFallback(t *testing.T) {
	fixture := newCreateFixture(t)

	if err := fixture.store.UpdateTemplateDiskCount(context.Background(), testClusterName, 9000, 3); err != nil {
		t.Fatalf("UpdateTemplateDiskCount: %v", err)
	}

	gabarit := policy.DefaultGabarit()
	gabarit.MaxDisksPerVM = 2

	if err := policy.New(fixture.store, nil).SetPolicy(context.Background(), testClusterName, gabarit, -1); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}

	_, err := createWithTemplates(t, fixture, unavailableTemplateReader{Cluster: clustertest.For(t)}, templateRequest(9000))
	if !errors.Is(err, policy.ErrGabaritExceeded) {
		t.Fatalf("err = %v, want ErrGabaritExceeded", err)
	}

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Fatalf("refused clone reached the cluster: %+v", calls)
	}
}
