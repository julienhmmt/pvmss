package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"slices"
	"testing"
	"time"
)

// leavingCreator cancels the request at one moment of the clone, as a browser
// that closes the page does, then lets the mock cluster carry on.
type leavingCreator struct {
	*clustertest.Cluster
	leave context.CancelFunc
	// onDispatch leaves while Proxmox accepts the clone, otherwise at the first
	// read of the clone task.
	onDispatch bool
}

func (c leavingCreator) CloneVM(ctx context.Context, spec cluster.CloneSpec) (string, error) {
	if c.onDispatch {
		c.leave()
	}

	return c.Cluster.CloneVM(ctx, spec)
}

func (c leavingCreator) TaskStatus(ctx context.Context, upid string) (cluster.TaskStatus, error) {
	c.leave()

	return c.Cluster.TaskStatus(ctx, upid)
}

// leavingMoments names the two moments a user can leave during a clone.
var leavingMoments = map[string]bool{"while the clone is accepted": true, "while the clone runs": false}

// assertCloneRecorded checks the lease and the single audit entry of a clone.
func assertCloneRecorded(t *testing.T, st *store.Store, vmid int, action string) {
	t.Helper()

	if !leaseExists(t, st, vmid) {
		t.Error("the VM has no lease")
	}

	entries, err := st.QueryAudit(context.Background())
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}

	if len(entries) != 1 || entries[0].Action != action || *entries[0].VMID != vmid {
		t.Errorf("audit entries = %+v, want one %s for vmid %d", entries, action, vmid)
	}
}

//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestCreate_TemplateClone_FinishesAfterUserLeaves(t *testing.T) {
	for name, onDispatch := range leavingMoments {
		t.Run(name, func(t *testing.T) {
			shortenTaskPolls(t)

			fixture := newCloneFixture(t)
			fixture.setRange(t, "10.0.0.10", "10.0.0.12")
			enableLeases(t, fixture.store, 30)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			deps := fixture.deps()
			deps.Creator = leavingCreator{Cluster: fixture.fake, leave: cancel, onDispatch: onDispatch}
			deps.Templates = fixture.fake

			req := templateExtraDisksRequest()
			req.CloudInit = &vm.CloudInitRequest{User: loginUser, Password: loginPassword}

			result, err := vm.Create(ctx, aliceIdentity(), testClusterName, req, deps)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}

			if ctx.Err() == nil {
				t.Fatal("the request was never cancelled")
			}

			if len(result.Warnings) != 0 {
				t.Errorf("warnings = %q, want none", result.Warnings)
			}

			writes := clustertest.For(t).WritesTo(result.VMID)
			steps := clustertest.Steps(writes)

			for _, want := range []string{"clone", "config cores,memory,sockets,tags", "resize scsi0", "config scsi1", "config sata0", actionStart} {
				if !slices.Contains(steps, want) {
					t.Errorf("step %q is missing from %q", want, steps)
				}
			}

			if !slices.ContainsFunc(writes, setsLogin) {
				t.Error("the login was not applied")
			}

			if _, ok := setAddressCall(t, result.VMID); !ok {
				t.Error("the address was not applied")
			}

			assertCloneRecorded(t, fixture.store, result.VMID, "vm_create")
		})
	}
}

//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestCloneOwn_FinishesAfterUserLeaves(t *testing.T) {
	for name, onDispatch := range leavingMoments {
		t.Run(name, func(t *testing.T) {
			shortenTaskPolls(t)

			fixture := newCloneFixture(t)
			enableLeases(t, fixture.store, 30)

			source := fixture.aliceSource(t)
			source.NetworkInterfaces[0].StaticIP = "10.0.0.10/24"
			fixture.index.ByVMID[source.VMID] = source

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			deps := fixture.deps()
			deps.Creator = leavingCreator{Cluster: fixture.fake, leave: cancel, onDispatch: onDispatch}

			result, err := vm.CloneOwn(ctx, aliceIdentity(), fixture.index, testClusterName, source.VMID, "left-copy", deps)
			if err != nil {
				t.Fatalf("CloneOwn: %v", err)
			}

			if ctx.Err() == nil {
				t.Fatal("the request was never cancelled")
			}

			if _, ok := setAddressCall(t, result.VMID); !ok || len(result.Warnings) != 0 {
				t.Errorf("address applied = %v, warnings = %q", ok, result.Warnings)
			}

			assertCloneRecorded(t, fixture.store, result.VMID, "vm_clone")
		})
	}
}

// stoppingCreator begins the server shutdown at the first read of the clone
// task, which never finishes.
type stoppingCreator struct {
	*clustertest.Cluster
	stop context.CancelFunc
}

func (c stoppingCreator) TaskStatus(_ context.Context, upid string) (cluster.TaskStatus, error) {
	c.stop()

	return cluster.TaskStatus{UPID: upid, State: cluster.TaskRunning}, nil
}

// stoppingWriter begins the server shutdown at the first step after the clone.
type stoppingWriter struct {
	*clustertest.Cluster
	stop context.CancelFunc
}

func (w stoppingWriter) UpdateHardware(ctx context.Context, node string, vmid, sockets, cores, memoryMB int, tags []string) error {
	w.stop()

	return w.Cluster.UpdateHardware(ctx, node, vmid, sockets, cores, memoryMB, tags)
}

// holdOn is a ShutdownHold on shutdown that counts its releases.
func holdOn(shutdown context.Context, releases *int) vm.ShutdownHold {
	return func() (context.Context, func(), bool) {
		return shutdown, func() { *releases++ }, true
	}
}

// A clone still running at shutdown is kept, never purged, and stays traceable.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestClone_ShutdownDuringCloneKeepsVM(t *testing.T) {
	run := map[string]func(*testing.T, cloneFixture, vm.CreateDeps) error{
		"vm_create": func(_ *testing.T, _ cloneFixture, deps vm.CreateDeps) error {
			_, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, templateRequest(9000), deps)

			return err
		},
		"vm_clone": func(t *testing.T, fixture cloneFixture, deps vm.CreateDeps) error {
			t.Helper()

			_, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, fixture.aliceSource(t).VMID, "clone-01", deps)

			return err
		},
	}

	for action, clone := range run {
		t.Run(action, func(t *testing.T) {
			shortenTaskPolls(t)

			fixture := newCloneFixture(t)

			shutdown, stop := context.WithCancel(context.Background())
			defer stop()

			releases := 0
			writer := &deleteRecorder{Cluster: fixture.fake, vmName: "clone-01"}

			deps := fixture.deps()
			deps.Creator = stoppingCreator{Cluster: fixture.fake, stop: stop}
			deps.Writer = writer
			deps.Hold = holdOn(shutdown, &releases)

			if err := clone(t, fixture, deps); !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}

			if writer.deletes != 0 {
				t.Errorf("Delete calls = %d, want 0", writer.deletes)
			}

			if releases != 1 {
				t.Errorf("hold releases = %d, want 1", releases)
			}

			entries, err := fixture.store.QueryAudit(context.Background())
			if err != nil || len(entries) != 1 || entries[0].Action != action {
				t.Errorf("audit entries = %+v, %v, want one %s", entries, err, action)
			}
		})
	}
}

//nolint:paralleltest // mutates shared vm.CreateTaskPoll
func TestCreate_TemplateClone_ShutdownDuringConfigKeepsVM(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCloneFixture(t)
	enableLeases(t, fixture.store, 30)

	shutdown, stop := context.WithCancel(context.Background())
	defer stop()

	releases := 0

	deps := fixture.deps()
	deps.Writer = stoppingWriter{Cluster: fixture.fake, stop: stop}
	deps.Hold = holdOn(shutdown, &releases)

	req := templateRequest(9000)
	req.StartAfterCreate = true

	result, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, deps)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	steps := clustertest.Steps(clustertest.For(t).WritesTo(result.VMID))
	if len(result.Warnings) == 0 || slices.Contains(steps, actionStart) || releases != 1 {
		t.Errorf("warnings = %q, steps = %q, releases = %d, want a warning, no start and one release", result.Warnings, steps, releases)
	}

	assertCloneRecorded(t, fixture.store, result.VMID, "vm_create")
}

// A creation refused by the shutdown writes nothing and frees its name.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestClone_RefusedOnceShuttingDown(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	refusing := fixture.deps()
	refusing.Hold = func() (context.Context, func(), bool) { return nil, nil, false }

	req := templateRequest(9000)

	_, createErr := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, refusing)

	_, cloneErr := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, req.Name, refusing)
	if !errors.Is(createErr, vm.ErrShuttingDown) || !errors.Is(cloneErr, vm.ErrShuttingDown) {
		t.Fatalf("errors = %v and %v, want ErrShuttingDown", createErr, cloneErr)
	}

	if writes := clustertest.For(t).Writes(); len(writes) != 0 {
		t.Errorf("writes = %q, want none", clustertest.Lines(writes))
	}

	if _, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, fixture.deps()); err != nil {
		t.Errorf("the name stayed reserved: %v", err)
	}
}

// A clone that outlives the wait still uses its name; a failed one frees it.
//
//nolint:paralleltest // mutates shared vm.CreateTaskPoll and vm.MaxCreateTaskWait
func TestClone_UnsettledCloneKeepsItsName(t *testing.T) {
	shortenTaskPolls(t)
	shortenTaskWait(t, 20*time.Millisecond)

	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	for name, creator := range map[string]cluster.Creator{
		"running": runningTaskCreator{Cluster: fixture.fake},
		"failed":  failingTaskCreator{Cluster: fixture.fake},
	} {
		deps := fixture.deps()
		deps.Creator = creator

		if _, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, name, deps); !errors.Is(err, vm.ErrClusterCreate) {
			t.Fatalf("%s: err = %v, want ErrClusterCreate", name, err)
		}

		req := named(templateRequest(9000), name)

		_, err := vm.Create(context.Background(), aliceIdentity(), testClusterName, req, fixture.deps())
		if taken := errors.Is(err, vm.ErrNameTaken); taken != (name == "running") {
			t.Errorf("%s: reusing the name = %v", name, err)
		}
	}
}
