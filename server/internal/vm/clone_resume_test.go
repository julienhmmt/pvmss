package vm_test

import (
	"context"
	"encoding/json"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	loginWarning = "the login could not be applied; the VM was left stopped"
	extraWarning = "extra disk 2 could not be added; the VM was left stopped"
	addsSATADisk = "config sata0"

	savedClone    = "clone"
	savedHardware = "hardware"
	savedLogin    = "login"
	savedResize   = "resize"

	testSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl alice"
)

// cloneSteps are the saved steps, in order.
var cloneSteps = []string{savedClone, savedHardware, "address", savedLogin, savedResize, "disks", actionStart, "audit", "lease"}

// cloneRecord stands for the vm_creations row. It kills the process around one
// step, and keeps only what a database would.
type cloneRecord struct {
	t *testing.T
	// killAt is the step after which the process dies. unsaved drops its
	// checkpoint: the step was applied, but nothing tells so.
	killAt  string
	unsaved bool

	result   vm.CreateResult
	plan     string
	progress string
}

func newCloneRecord(t *testing.T, killAt string, unsaved bool) *cloneRecord {
	t.Helper()

	return &cloneRecord{t: t, killAt: killAt, unsaved: unsaved, progress: "{}"}
}

func (record *cloneRecord) encode(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		record.t.Fatal(err)
	}

	if strings.Contains(string(encoded), loginPassword) {
		record.t.Error("the password is saved")
	}

	return string(encoded)
}

// wire saves the clone made with deps in the record.
func (record *cloneRecord) wire(deps vm.CreateDeps) vm.CreateDeps {
	deps.Accepted = func(result vm.CreateResult, plan vm.ClonePlan) bool {
		record.result, record.plan = result, record.encode(plan)

		return true
	}
	deps.Checkpoint = func(progress vm.CloneProgress) {
		if progress.Step != record.killAt || !record.unsaved {
			record.progress = record.encode(progress)
		}

		if progress.Step == record.killAt {
			runtime.Goexit()
		}
	}

	return deps
}

// unfinished reads the record back, as the next start does.
func (record *cloneRecord) unfinished(action string) vm.UnfinishedClone {
	record.t.Helper()

	clone := vm.UnfinishedClone{
		Actor: aliceIdentity().Username, Action: action, Cluster: testClusterName,
		VMID: record.result.VMID, Name: record.result.Name, UPID: record.result.UPID,
	}
	if err := errors.Join(json.Unmarshal([]byte(record.plan), &clone.Plan), json.Unmarshal([]byte(record.progress), &clone.Progress)); err != nil {
		record.t.Fatal(err)
	}

	return clone
}

// restarted returns the dependencies of a new process: no reservation is left.
func (f cloneFixture) restarted() vm.CreateDeps {
	deps := f.deps()
	deps.Policy = policyWithStaticProjection(f.store, inventory.NewProjectionFromIndex(f.index), f.fake)
	deps.Hold = func() (context.Context, func(), bool) { return context.Background(), func() {}, true }

	return deps
}

func resumeClone(deps vm.CreateDeps, clone vm.UnfinishedClone) (vm.CreateResult, error) {
	ctx := context.Background()

	return vm.ResumeClone(ctx, deps, clone, vm.HoldClone(ctx, deps, clone))
}

func fullTemplateRequest() vm.CreateRequest {
	req := templateExtraDisksRequest()
	req.CloudInit = &vm.CloudInitRequest{User: loginUser, Password: loginPassword}

	return req
}

// untilKilled runs create until the record kills it.
func untilKilled(t *testing.T, create func() error) {
	t.Helper()

	ended := make(chan error, 1)

	go func() {
		defer close(ended)

		ended <- create()
	}()

	if err, returned := <-ended; returned {
		t.Fatalf("the creation ended before the kill: %v", err)
	}
}

func createUntilKilled(t *testing.T, fixture cloneFixture, record *cloneRecord, writer vm.HardwareUpdater, req vm.CreateRequest) {
	t.Helper()

	deps := record.wire(fixture.deps())
	deps.Templates, deps.Writer = fixture.fake, writer

	untilKilled(t, func() error {
		_, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, deps)

		return err
	})
}

func count(values []string, want string) int {
	total := 0

	for _, value := range values {
		if value == want {
			total++
		}
	}

	return total
}

// assertFinished checks what every finished clone needs: one audit entry, its
// own lease, and its address.
func assertFinished(t *testing.T, fixture cloneFixture, network store.IPNetwork, record *cloneRecord, action string) {
	t.Helper()

	vmid := record.result.VMID

	lease, err := fixture.store.GetVMLease(context.Background(), testClusterName, vmid)
	if err != nil || lease.Identity == "" || lease.Pool != pvemock.PoolAlice {
		t.Errorf("lease = %+v, %v, want one bound to the machine", lease, err)
	}

	if got := fixture.allocations(t, network); len(got) != 1 || got["10.0.0.10"] != vmid {
		t.Errorf("addresses = %v, want 10.0.0.10 for vmid %d", got, vmid)
	}

	entries, err := fixture.store.QueryAudit(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// An entry written right before a crash is written again.
	want := 1
	if record.killAt == "audit" && record.unsaved {
		want = 2
	}

	if len(entries) != want || entries[0].Action != action || *entries[0].VMID != vmid {
		t.Errorf("audit entries = %+v, want %d %s for vmid %d", entries, want, action, vmid)
	}
}

// restartPoints calls check for a kill after each step, saved or not.
func restartPoints(t *testing.T, check func(t *testing.T, record *cloneRecord)) {
	t.Helper()

	for _, step := range cloneSteps {
		for name, unsaved := range map[string]bool{" saved": false, " applied but not saved": true} {
			t.Run(step+name, func(t *testing.T) {
				shortenTaskPolls(t)
				check(t, newCloneRecord(t, step, unsaved))
			})
		}
	}
}

//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_TemplateAtEveryStep(t *testing.T) {
	restartPoints(t, func(t *testing.T, record *cloneRecord) {
		t.Helper()

		fixture := newCloneFixture(t)
		network := fixture.setRange(t, "10.0.0.10", "10.0.0.12")
		enableLeases(t, fixture.store, 30)

		createUntilKilled(t, fixture, record, fixture.fake, fullTemplateRequest())

		result, err := resumeClone(fixture.restarted(), record.unfinished("vm_create"))
		if err != nil {
			t.Fatalf("ResumeClone: %v", err)
		}

		// The password is lost unless the login was known to be set.
		done := slices.Index(cloneSteps, record.killAt)
		if record.unsaved {
			done--
		}

		var warnings []string

		starts := 1
		if done < slices.Index(cloneSteps, savedLogin) {
			warnings, starts = []string{loginWarning}, 0
		}

		steps := clustertest.Steps(clustertest.For(t).WritesTo(record.result.VMID))
		if !slices.Equal(result.Warnings, warnings) || count(steps, actionStart) != starts {
			t.Errorf("warnings = %q, steps = %q, want %q and %d start", result.Warnings, steps, warnings, starts)
		}

		disks := slices.DeleteFunc(slices.Clone(steps), func(step string) bool { return !strings.HasPrefix(step, "config s") })
		if want := []string{"config scsi1", addsSATADisk}; !slices.Equal(disks, want) {
			t.Errorf("disk writes = %q, want each extra disk once", disks)
		}

		config := clustertest.For(t).Mock.Config(record.result.VMID)
		if !strings.Contains(config["tags"], cluster.ManagedTag) || config["memory"] == "" || !strings.Contains(config["scsi0"], "size=20G") || !strings.Contains(config["ipconfig0"], "10.0.0.10/24") {
			t.Errorf("config = %v, want every setting", config)
		}

		assertFinished(t, fixture, network, record, "vm_create")
	})
}

// fixedSource gives alice's VM a fixed address, which a copy must not keep.
func fixedSource(t *testing.T, fixture cloneFixture) (int, store.IPNetwork) {
	t.Helper()

	source := fixture.aliceSource(t)
	source.NetworkInterfaces = slices.Clone(source.NetworkInterfaces)
	source.NetworkInterfaces[0].StaticIP = "10.0.0.50/24"
	fixture.index.ByVMID[source.VMID] = source

	network := store.IPNetwork{Cluster: testClusterName, Bridge: source.NetworkInterfaces[0].Bridge}
	if vlan := source.NetworkInterfaces[0].VLAN; vlan != nil {
		network.VLAN = *vlan
	}

	row := store.IPRange{IPNetwork: network, FirstIP: "10.0.0.10", LastIP: "10.0.0.12", Prefix: 24}
	if err := fixture.store.UpsertIPRange(context.Background(), row); err != nil {
		t.Fatal(err)
	}

	return source.VMID, network
}

//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_CopyAtEveryStep(t *testing.T) {
	restartPoints(t, func(t *testing.T, record *cloneRecord) {
		t.Helper()

		fixture := newCloneFixture(t)
		enableLeases(t, fixture.store, 30)
		source, network := fixedSource(t, fixture)

		untilKilled(t, func() error {
			_, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source, "resumed-copy", record.wire(fixture.deps()))

			return err
		})

		result, err := resumeClone(fixture.restarted(), record.unfinished("vm_clone"))
		if err != nil || len(result.Warnings) != 0 {
			t.Fatalf("ResumeClone = %+v, %v", result, err)
		}

		config := clustertest.For(t).Mock.Config(record.result.VMID)
		if !strings.Contains(config["ipconfig0"], "10.0.0.10/24") || config["tags"] != clustertest.For(t).Mock.Config(source)["tags"] {
			t.Errorf("config = %v, want its own address and the tags of its source", config)
		}

		assertFinished(t, fixture, network, record, "vm_clone")
	})
}

// pausedDuringClone starts a template clone and stops while its task runs.
func pausedDuringClone(t *testing.T, fixture cloneFixture, req vm.CreateRequest) vm.UnfinishedClone {
	t.Helper()

	shutdown, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)

	releases := 0
	record := newCloneRecord(t, "", false)
	deps := record.wire(fixture.deps())
	deps.Templates = fixture.fake
	deps.Hold = holdOn(shutdown, &releases)
	deps.Creator = stoppingCreator{Cluster: fixture.fake, stop: stop}

	if _, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, deps); !errors.Is(err, vm.ErrCreationPaused) {
		t.Fatalf("Create = %v, want ErrCreationPaused", err)
	}

	if entries, err := fixture.store.QueryAudit(context.Background()); err != nil || len(entries) != 0 {
		t.Fatalf("audit entries = %+v, %v, want none before the end", entries, err)
	}

	return record.unfinished("vm_create")
}

// A login with SSH keys only holds no secret, so it survives a restart.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_DuringCloneWithKeys(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)
	req := templateRequest(9000)
	req.StartAfterCreate = true
	req.CloudInit = &vm.CloudInitRequest{User: loginUser, SSHKeys: []string{testSSHKey}}

	clone := pausedDuringClone(t, fixture, req)
	deps := fixture.restarted()

	// The name is held again before the resume begins.
	release := vm.HoldClone(context.Background(), deps, clone)
	if _, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, deps); !errors.Is(err, vm.ErrNameTaken) {
		t.Errorf("reusing the name = %v, want ErrNameTaken", err)
	}

	result, err := vm.ResumeClone(context.Background(), deps, clone, release)
	if err != nil || len(result.Warnings) != 0 {
		t.Fatalf("ResumeClone = %+v, %v", result, err)
	}

	writes := clustertest.For(t).WritesTo(clone.VMID)
	if !slices.ContainsFunc(writes, setsLogin) || count(clustertest.Steps(writes), actionStart) != 1 {
		t.Errorf("steps = %q, want the login and one start", clustertest.Steps(writes))
	}
}

// A second stop during the resume leaves the clone to the next start.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_StoppedAgain(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)
	clone := pausedDuringClone(t, fixture, templateRequest(9000))

	shutdown, stop := context.WithCancel(context.Background())
	defer stop()

	releases := 0
	deps := fixture.restarted()
	deps.Hold = holdOn(shutdown, &releases)
	deps.Creator = stoppingCreator{Cluster: fixture.fake, stop: stop}

	if _, err := resumeClone(deps, clone); !errors.Is(err, vm.ErrCreationPaused) || releases != 1 {
		t.Fatalf("ResumeClone = %v with %d releases, want ErrCreationPaused and one", err, releases)
	}

	if _, err := resumeClone(fixture.restarted(), clone); err != nil {
		t.Errorf("third start: %v", err)
	}
}

// A clone that failed while PVMSS was stopped is removed, with its address.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_FailedMeanwhile(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)
	network := fixture.setRange(t, "10.0.0.10", "10.0.0.12")
	clone := pausedDuringClone(t, fixture, templateRequest(9000))

	writer := &deleteRecorder{Cluster: fixture.fake, vmName: clone.Name}
	deps := fixture.restarted()
	deps.Creator = failingTaskCreator{Cluster: fixture.fake}
	deps.Writer = writer

	_, err := resumeClone(deps, clone)
	if !errors.Is(err, vm.ErrClusterCreate) || errors.Is(err, vm.ErrCloneUnsettled) || writer.deletes != 1 {
		t.Fatalf("ResumeClone = %v with %d deletes, want a failure and one delete", err, writer.deletes)
	}

	if got := fixture.allocations(t, network); len(got) != 0 {
		t.Errorf("addresses = %v, want none", got)
	}
}

// forgetfulCreator is a cluster that purged its old tasks.
type forgetfulCreator struct{ *clustertest.Cluster }

func (forgetfulCreator) TaskStatus(context.Context, string) (cluster.TaskStatus, error) {
	return cluster.TaskStatus{}, cluster.ErrNotFound
}

//nolint:paralleltest // mutates shared vm.CreateTaskPoll and vm.MaxCreateTaskWait
func TestResumeClone_ForgottenTask(t *testing.T) {
	shortenTaskPolls(t)
	shortenTaskWait(t, 50*time.Millisecond)

	for name, lock := range map[string]string{"clone ended": "", "vm still locked": "clone"} {
		t.Run(name, func(t *testing.T) {
			fixture := newCloneFixture(t)
			clone := pausedDuringClone(t, fixture, templateRequest(9000))
			writes := len(fixture.fake.Writes())

			// Any read lets the mock end the clone task.
			if _, err := fixture.fake.Snapshot(context.Background()); err != nil {
				t.Fatal(err)
			}

			fixture.fake.Mock.SetLock(clone.VMID, lock)

			deps := fixture.restarted()
			deps.Creator = forgetfulCreator{Cluster: fixture.fake}

			_, err := resumeClone(deps, clone)
			if lock == "" && err != nil {
				t.Fatalf("ResumeClone: %v", err)
			}

			if lock != "" && (!errors.Is(err, vm.ErrCloneUnsettled) || len(fixture.fake.Writes()) != writes) {
				t.Fatalf("ResumeClone = %v, want ErrCloneUnsettled and no write", err)
			}
		})
	}
}

// Another machine under the same VMID is never touched.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_ReusedVMID(t *testing.T) {
	changes := map[string]struct {
		killAt string
		change func(*pvemock.Dataset, int)
	}{
		"other name before the clone was checked": {savedClone, func(data *pvemock.Dataset, vmid int) { data.Guests[vmid].Config["name"] = "someone-else" }},
		"same name, other machine": {savedHardware, func(data *pvemock.Dataset, vmid int) {
			data.Guests[vmid].Config["smbios1"] = "uuid=11111111-2222-4333-8444-555555555555"
		}},
		"deleted": {savedHardware, func(data *pvemock.Dataset, vmid int) { delete(data.Guests, vmid) }},
	}

	for name, tt := range changes {
		t.Run(name, func(t *testing.T) {
			shortenTaskPolls(t)

			fixture := newCloneFixture(t)
			record := newCloneRecord(t, tt.killAt, tt.killAt == savedClone)
			createUntilKilled(t, fixture, record, fixture.fake, fullTemplateRequest())

			fixture.fake.Mock.Change(func(data *pvemock.Dataset) { tt.change(data, record.result.VMID) })

			writes := len(fixture.fake.Writes())

			if _, err := resumeClone(fixture.restarted(), record.unfinished("vm_create")); !errors.Is(err, vm.ErrCloneLost) {
				t.Fatalf("ResumeClone = %v, want ErrCloneLost", err)
			}

			if got := len(fixture.fake.Writes()); got != writes {
				t.Errorf("%d writes reached another machine", got-writes)
			}
		})
	}
}

// Without the disks seen after the clone, a repeated step could add one twice.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_UnknownDisks(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)
	record := newCloneRecord(t, savedResize, false)
	createUntilKilled(t, fixture, record, fixture.fake, templateExtraDisksRequest())

	clone := record.unfinished("vm_create")
	clone.Progress.DiskKeys = nil

	result, err := resumeClone(fixture.restarted(), clone)
	if err != nil || !slices.Equal(result.Warnings, []string{extraWarning}) {
		t.Fatalf("ResumeClone = %+v, %v, want the extra disk warning", result, err)
	}

	if steps := clustertest.Steps(clustertest.For(t).WritesTo(clone.VMID)); slices.Contains(steps, "config scsi1") || slices.Contains(steps, actionStart) {
		t.Errorf("steps = %q, want no disk and no start", steps)
	}
}

// A stop in the middle of the disks step adds only the missing disk.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_OneDiskAlreadyAdded(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)
	record := newCloneRecord(t, savedResize, false)
	createUntilKilled(t, fixture, record, fixture.fake, templateExtraDisksRequest())

	clone := record.unfinished("vm_create")
	if _, err := fixture.fake.AddDisk(context.Background(), clone.Plan.Node, clone.VMID, "scsi", testStorageLocal, 5); err != nil {
		t.Fatal(err)
	}

	result, err := resumeClone(fixture.restarted(), clone)
	if err != nil || len(result.Warnings) != 0 {
		t.Fatalf("ResumeClone = %+v, %v", result, err)
	}

	steps := clustertest.Steps(clustertest.For(t).WritesTo(clone.VMID))
	if count(steps, "config scsi1") != 1 || count(steps, addsSATADisk) != 1 || slices.Contains(steps, "config scsi2") {
		t.Errorf("steps = %q, want each extra disk once", steps)
	}
}

// A step that failed before the restart keeps its warning and is not retried.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_KeepsEarlierWarnings(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)
	fixture.setRange(t, "10.0.0.10", "10.0.0.12")

	record := newCloneRecord(t, savedResize, false)
	createUntilKilled(t, fixture, record, failAddressWriter{fixture.fake}, templateExtraDisksRequest())

	result, err := resumeClone(fixture.restarted(), record.unfinished("vm_create"))
	if err != nil || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "network address") {
		t.Fatalf("ResumeClone = %+v, %v, want the address warning", result, err)
	}

	if steps := clustertest.Steps(clustertest.For(t).WritesTo(record.result.VMID)); slices.Contains(steps, actionStart) {
		t.Errorf("steps = %q, want no start", steps)
	}
}

// A step that the shutdown cuts short gives no warning: the next start runs it.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_StopDuringStep(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)

	shutdown, stop := context.WithCancel(context.Background())
	defer stop()

	releases := 0
	record := newCloneRecord(t, "", false)
	deps := record.wire(fixture.deps())
	deps.Hold = holdOn(shutdown, &releases)
	deps.Writer = haltedWriter{Cluster: fixture.fake, stop: stop}

	req := templateRequest(9000)
	req.StartAfterCreate = true

	if _, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, deps); !errors.Is(err, vm.ErrCreationPaused) {
		t.Fatalf("Create = %v, want ErrCreationPaused", err)
	}

	clone := record.unfinished("vm_create")
	if clone.Progress.Step != savedClone || len(clone.Progress.Warnings) != 0 {
		t.Errorf("progress = %+v, want the hardware step still to do", clone.Progress)
	}

	result, err := resumeClone(fixture.restarted(), clone)
	if err != nil || len(result.Warnings) != 0 {
		t.Fatalf("ResumeClone = %+v, %v", result, err)
	}

	if steps := clustertest.Steps(clustertest.For(t).WritesTo(clone.VMID)); count(steps, actionStart) != 1 {
		t.Errorf("steps = %q, want one start", steps)
	}
}

// haltedWriter begins the shutdown at the hardware step, whose request is lost.
type haltedWriter struct {
	*clustertest.Cluster
	stop context.CancelFunc
}

func (w haltedWriter) UpdateHardware(ctx context.Context, _ string, _, _, _, _ int, _ []string) error {
	w.stop()
	<-ctx.Done()

	return ctx.Err()
}

// blindWriter cannot read the VM config, as when the cluster stops answering or
// the shutdown cancels the read.
type blindWriter struct {
	*clustertest.Cluster
	stop context.CancelFunc
}

func (w blindWriter) SnapshotConfig(ctx context.Context, _ string, _ int, _ string) (map[string]string, error) {
	if w.stop == nil {
		return nil, errors.New("injected read failure")
	}

	w.stop()
	<-ctx.Done()

	return nil, ctx.Err()
}

// A clone whose disks could not be read before the stop still gets its extra
// disks, because no step had added one.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_ConfigUnreadBeforeRestart(t *testing.T) {
	for _, stopped := range []bool{true, false} {
		t.Run(map[bool]string{true: "read cut by the shutdown", false: "read failed"}[stopped], func(t *testing.T) {
			shortenTaskPolls(t)

			fixture := newCloneFixture(t)
			record := newCloneRecord(t, savedClone, false)

			if stopped {
				shutdown, stop := context.WithCancel(context.Background())
				defer stop()

				releases := 0
				deps := record.wire(fixture.deps())
				deps.Hold = holdOn(shutdown, &releases)
				deps.Writer = blindWriter{Cluster: fixture.fake, stop: stop}

				if _, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, templateExtraDisksRequest(), deps); !errors.Is(err, vm.ErrCreationPaused) {
					t.Fatalf("Create = %v, want ErrCreationPaused", err)
				}
			} else {
				createUntilKilled(t, fixture, record, blindWriter{Cluster: fixture.fake}, templateExtraDisksRequest())
			}

			result, err := resumeClone(fixture.restarted(), record.unfinished("vm_create"))
			if err != nil || len(result.Warnings) != 0 {
				t.Fatalf("ResumeClone = %+v, %v", result, err)
			}

			steps := clustertest.Steps(clustertest.For(t).WritesTo(record.result.VMID))
			if count(steps, "config scsi1") != 1 || count(steps, addsSATADisk) != 1 || count(steps, actionStart) != 1 {
				t.Errorf("steps = %q, want both disks and one start", steps)
			}
		})
	}
}

// An address that went to another VM is never taken back from it.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestResumeClone_AddressOfAnotherVM(t *testing.T) {
	shortenTaskPolls(t)

	const otherVMID = 777

	ctx := context.Background()
	fixture := newCloneFixture(t)
	network := fixture.setRange(t, "10.0.0.10", "10.0.0.12")
	clone := pausedDuringClone(t, fixture, templateRequest(9000))

	if err := fixture.store.BindIPAddress(ctx, network, "10.0.0.10", otherVMID); err != nil {
		t.Fatal(err)
	}

	failing := fixture.restarted()
	failing.Creator = failingTaskCreator{Cluster: fixture.fake}
	failing.Writer = &deleteRecorder{Cluster: fixture.fake, vmName: "kept"}

	if _, err := resumeClone(failing, clone); !errors.Is(err, vm.ErrClusterCreate) {
		t.Fatalf("ResumeClone = %v, want ErrClusterCreate", err)
	}

	result, err := resumeClone(fixture.restarted(), clone)
	if err != nil || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "network address") {
		t.Errorf("ResumeClone = %+v, %v, want the address warning", result, err)
	}

	if got := fixture.allocations(t, network); len(got) != 1 || got["10.0.0.10"] != otherVMID {
		t.Errorf("addresses = %v, want 10.0.0.10 still for vmid %d", got, otherVMID)
	}
}
