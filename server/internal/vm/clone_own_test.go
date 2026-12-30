package vm_test

import (
	"context"
	"errors"
	"log/slog"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
	"strings"
	"testing"
	"time"
)

// cloneFixture builds the create fixture plus an index of the demo VMs and a
// policy service, which is everything CloneOwn reads.
type cloneFixture struct {
	createFixture

	index   *inventory.Index
	service *policy.Policy
}

func newCloneFixture(t *testing.T) cloneFixture {
	t.Helper()

	fixture := newCreateFixture(t)

	snapshot, err := fixture.fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	index := inventory.BuildIndex(snapshot)
	service := policyWithStaticProjection(fixture.store, inventory.NewProjectionFromIndex(&index), fixture.fake)

	return cloneFixture{createFixture: fixture, index: &index, service: service}
}

func (f cloneFixture) deps() vm.CreateDeps {
	return vm.CreateDeps{
		Store:     f.store,
		Creator:   f.fake,
		Writer:    f.fake,
		FreeSpace: f.fake,
		Audit:     f.store,
		Log:       slog.New(slog.DiscardHandler),
		Policy:    f.service,
	}
}

// aliceSource returns one of alice's VMs with a disk and a NIC, the clone source.
// The demo seed gives disks and NICs to only a few VMs.
func (f cloneFixture) aliceSource(t *testing.T) cluster.VM {
	t.Helper()

	for _, candidate := range f.index.ByPool[pvemock.PoolAlice] {
		if len(candidate.Disks) > 0 && len(candidate.NetworkInterfaces) > 0 {
			return candidate
		}
	}

	t.Fatal("demo fixtures have no alice VM with a disk and a NIC")

	return cluster.VM{}
}

// cloneMutatedSource replaces the indexed source with a copy changed by mutate,
// then clones it. Refusals are checked before dispatch, so the cluster receives no write.
func (f cloneFixture) cloneMutatedSource(t *testing.T, mutate func(*cluster.VM), deps vm.CreateDeps) error {
	t.Helper()

	source := f.aliceSource(t)
	mutate(&source)
	f.index.ByVMID[source.VMID] = source

	clustertest.For(t).Mock.ForgetRequests()

	_, err := vm.CloneOwn(context.Background(), aliceIdentity(), f.index, testClusterName, source.VMID, "gate-copy", deps)

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Errorf("refused clone still dispatched: %v", calls)
	}

	return err
}

// zeroFreeSpace reports every storage as empty.
type zeroFreeSpace struct{}

func (zeroFreeSpace) StorageFreeSpace(context.Context, string, string) (int64, error) {
	return 0, nil
}

// failingTaskCreator reports every clone task as failed, the definite-failure path.
type failingTaskCreator struct {
	*clustertest.Cluster
}

func (failingTaskCreator) TaskStatus(_ context.Context, upid string) (cluster.TaskStatus, error) {
	return cluster.TaskStatus{UPID: upid, State: cluster.TaskError, ExitMessage: "clone exploded"}, nil
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_FullCloneOnSourceNode(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	result, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "copy-of-source", fixture.deps())
	if err != nil {
		t.Fatalf("CloneOwn: %v", err)
	}

	if result.VMID == 0 || result.UPID == "" || result.Name != "copy-of-source" || result.Node != source.Node {
		t.Errorf("result = %+v, source node %s", result, source.Node)
	}

	entries, err := fixture.store.QueryAudit(context.Background())
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}

	if len(entries) != 1 || entries[0].Action != "vm_clone" || *entries[0].VMID != result.VMID {
		t.Errorf("audit entries = %+v, want one vm_clone for vmid %d", entries, result.VMID)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_AdminRefused(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)
	admin := auth.Identity{Username: testAdminUser, IsAdmin: true}

	_, err := vm.CloneOwn(context.Background(), admin, fixture.index, testClusterName, source.VMID, "copy", fixture.deps())
	if !errors.Is(err, vm.ErrAdminCannotCreate) {
		t.Fatalf("admin clone: err = %v, want ErrAdminCannotCreate", err)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_ForeignVMForbidden(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	_, err := vm.CloneOwn(context.Background(), bobIdentity(), fixture.index, testClusterName, source.VMID, "copy", fixture.deps())
	if !errors.Is(err, vm.ErrForbidden) {
		t.Fatalf("cross-pool clone: err = %v, want ErrForbidden", err)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_UnknownVMNotFound(t *testing.T) {
	fixture := newCloneFixture(t)

	_, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, 999999, "copy", fixture.deps())
	if !errors.Is(err, vm.ErrNotFound) {
		t.Fatalf("unknown vmid: err = %v, want ErrNotFound", err)
	}
}

// A NIC on a bridge that is no longer approved refuses the clone before any
// VMID is spent, and the error names the bridge.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_UnapprovedBridgeRefused(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	if len(source.NetworkInterfaces) == 0 {
		t.Fatal("demo source VM has no NIC to check")
	}

	bridge := source.NetworkInterfaces[0].Bridge
	if err := fixture.store.SetBridgeEnabled(context.Background(), testClusterName, source.Node, bridge, false); err != nil {
		t.Fatalf("disable bridge approval: %v", err)
	}

	_, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "copy", fixture.deps())
	if !errors.Is(err, vm.ErrNotApproved) || !strings.Contains(err.Error(), bridge) {
		t.Fatalf("unapproved bridge: err = %v, want ErrNotApproved naming %q", err, bridge)
	}

	if calls := clustertest.For(t).Writes(); len(calls) != 0 {
		t.Errorf("refused clone still dispatched: %v", calls)
	}
}

// Gate: the source node must be approved on the target cluster.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GateUnapprovedNode(t *testing.T) {
	fixture := newCloneFixture(t)

	err := fixture.cloneMutatedSource(t, func(v *cluster.VM) { v.Node = "ghost-node" }, fixture.deps())
	if !errors.Is(err, vm.ErrNotApproved) {
		t.Fatalf("unapproved node: err = %v, want ErrNotApproved", err)
	}
}

// Gate: every disk's storage must be approved on the source node.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GateUnapprovedStorage(t *testing.T) {
	fixture := newCloneFixture(t)

	err := fixture.cloneMutatedSource(t, func(v *cluster.VM) {
		disks := append([]cluster.Disk(nil), v.Disks...)
		disks[0].Storage = "ghost-storage"
		v.Disks = disks
	}, fixture.deps())
	if !errors.Is(err, vm.ErrNotApproved) || !strings.Contains(err.Error(), "ghost-storage") {
		t.Fatalf("unapproved storage: err = %v, want ErrNotApproved naming storage", err)
	}
}

// Gate: a NIC model outside the server's whitelist is refused.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GateNetworkModel(t *testing.T) {
	fixture := newCloneFixture(t)

	err := fixture.cloneMutatedSource(t, func(v *cluster.VM) {
		nics := append([]cluster.NetworkInterface(nil), v.NetworkInterfaces...)
		nics[0].Model = "bogus-nic"
		v.NetworkInterfaces = nics
	}, fixture.deps())
	if !errors.Is(err, vm.ErrNotApproved) || !strings.Contains(err.Error(), "bogus-nic") {
		t.Fatalf("unknown NIC model: err = %v, want ErrNotApproved naming the model", err)
	}
}

// Gate: a NIC VLAN that differs from the cluster's isolation tag is refused.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GateIsolationVLAN(t *testing.T) {
	fixture := newCloneFixture(t)

	gabarit := policy.DefaultGabarit()
	gabarit.IsolationVLANTag = 100

	if err := fixture.service.SetPolicy(context.Background(), testClusterName, gabarit, 100); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}

	err := fixture.cloneMutatedSource(t, func(v *cluster.VM) {
		nics := append([]cluster.NetworkInterface(nil), v.NetworkInterfaces...)
		tag := 999
		nics[0].VLAN = &tag
		v.NetworkInterfaces = nics
	}, fixture.deps())
	if !errors.Is(err, vm.ErrNotApproved) || !strings.Contains(err.Error(), "999") {
		t.Fatalf("foreign VLAN tag: err = %v, want ErrNotApproved naming the tag", err)
	}
}

// With no isolation tag (0), a tagged source clones and keeps its own VLAN.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_NoIsolationTagKeepsSourceVLAN(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	nics := append([]cluster.NetworkInterface(nil), source.NetworkInterfaces...)
	tag := 952
	nics[0].VLAN = &tag
	source.NetworkInterfaces = nics
	fixture.index.ByVMID[source.VMID] = source

	if _, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "vlan-copy", fixture.deps()); err != nil {
		t.Fatalf("tagged source with isolation 0: err = %v, want clone to succeed", err)
	}
}

// Gate: the gabarit ceiling applies to the source's current hardware.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GateGabarit(t *testing.T) {
	fixture := newCloneFixture(t)

	gabarit := policy.DefaultGabarit()

	gabarit.MaxDiskPerVMGB = 1
	if err := fixture.service.SetPolicy(context.Background(), testClusterName, gabarit, 100); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}

	err := fixture.cloneMutatedSource(t, func(*cluster.VM) {}, fixture.deps())
	if !errors.Is(err, policy.ErrGabaritExceeded) {
		t.Fatalf("gabarit disk ceiling: err = %v, want ErrGabaritExceeded", err)
	}
}

// Gate: the VM's total disk count (boot + data disks) is checked against the
// gabarit's MaxDisksPerVM, so a multi-disk source cannot slip past the cap.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GateDiskCount(t *testing.T) {
	fixture := newCloneFixture(t)

	gabarit := policy.DefaultGabarit()
	gabarit.MaxDisksPerVM = 1

	if err := fixture.service.SetPolicy(context.Background(), testClusterName, gabarit, 100); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}

	err := fixture.cloneMutatedSource(t, func(source *cluster.VM) {
		source.Disks = append(source.Disks, cluster.Disk{Key: "virtio0", Bus: cluster.DiskBusVirtio, Storage: source.Disks[0].Storage, SizeGB: 5})
	}, fixture.deps())
	if !errors.Is(err, policy.ErrGabaritExceeded) {
		t.Fatalf("disk count ceiling: err = %v, want ErrGabaritExceeded", err)
	}
}

// Gate: a target storage without room for the full copy is refused.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GateDiskSpace(t *testing.T) {
	fixture := newCloneFixture(t)

	deps := fixture.deps()
	deps.FreeSpace = zeroFreeSpace{}

	err := fixture.cloneMutatedSource(t, func(*cluster.VM) {}, deps)
	if !errors.Is(err, vm.ErrInsufficientDiskSpace) {
		t.Fatalf("no free space: err = %v, want ErrInsufficientDiskSpace", err)
	}
}

// A failed clone task releases the name reservation, so the same name can be
// tried again. Matches create: any wait error releases the reservation.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_FailedTaskReleasesReservation(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	deps := fixture.deps()
	deps.Creator = failingTaskCreator{Cluster: clustertest.For(t)}

	_, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "retry-me", deps)
	if !errors.Is(err, vm.ErrClusterCreate) {
		t.Fatalf("failed task: err = %v, want ErrClusterCreate", err)
	}

	_, err = vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "retry-me", deps)
	if errors.Is(err, vm.ErrNameTaken) {
		t.Fatalf("name still reserved after failed task: %v", err)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_NameTakenInPool(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	_, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, strings.ToUpper(source.Name), fixture.deps())
	if !errors.Is(err, vm.ErrNameTaken) {
		t.Fatalf("clone onto own name: err = %v, want ErrNameTaken", err)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_InvalidNameRejected(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)

	_, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "Not A Hostname", fixture.deps())
	if !errors.Is(err, vm.ErrInvalidName) {
		t.Fatalf("invalid name: err = %v, want ErrInvalidName", err)
	}
}

// A clone with leases on gets its own lease row under the actor's pool.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_GetsOwnLeaseWhenPolicyOn(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)
	enableLeases(t, fixture.store, 30)

	result, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "lease-copy", fixture.deps())
	if err != nil {
		t.Fatalf("CloneOwn: %v", err)
	}

	lease, err := fixture.store.GetVMLease(context.Background(), testClusterName, result.VMID)
	if err != nil {
		t.Fatalf("clone has no lease: %v", err)
	}

	if lease.Pool != aliceIdentity().Pool {
		t.Errorf("lease pool = %q, want %q", lease.Pool, aliceIdentity().Pool)
	}

	if d := time.Until(lease.ExpiresAt); d < 29*leaseDayDuration || d > 30*leaseDayDuration+time.Minute {
		t.Errorf("clone lease expires in %v, want about 30 days", d)
	}
}

// A clone with leases off gets no lease row.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCloneOwn_NoLeaseWhenPolicyOff(t *testing.T) {
	fixture := newCloneFixture(t)
	source := fixture.aliceSource(t)
	enableLeases(t, fixture.store, 0)

	result, err := vm.CloneOwn(context.Background(), aliceIdentity(), fixture.index, testClusterName, source.VMID, "plain-copy", fixture.deps())
	if err != nil {
		t.Fatalf("CloneOwn: %v", err)
	}

	if _, err := fixture.store.GetVMLease(context.Background(), testClusterName, result.VMID); !errors.Is(err, store.ErrLeaseNotFound) {
		t.Errorf("GetVMLease err = %v, want ErrLeaseNotFound", err)
	}
}

type liveCreator struct {
	*clustertest.Cluster
	blocked bool
	err     error
}

func (c *liveCreator) SelfServiceBlocked(context.Context, string) (bool, error) {
	return c.blocked, c.err
}

//nolint:paralleltest // shared fake cluster
func TestPromotionBlocksCreateAndClone(t *testing.T) {
	f := newCloneFixture(t)
	actor := aliceIdentity()
	source := f.aliceSource(t)
	deps := f.deps()
	live := &liveCreator{Cluster: f.fake}
	deps.Creator = live
	live.blocked = true

	_, err := vm.Create(t.Context(), actor, testClusterName, detailedRequest(), deps)
	if !errors.Is(err, vm.ErrAdminCannotCreate) {
		t.Fatalf("create after promotion: %v", err)
	}

	_, err = vm.CloneOwn(t.Context(), actor, f.index, testClusterName, source.VMID, "copy", deps)
	if !errors.Is(err, vm.ErrAdminCannotCreate) {
		t.Fatalf("clone after promotion: %v", err)
	}

	if len(clustertest.For(t).Writes()) != 0 {
		t.Fatal("unexpected mutation")
	}
}

//nolint:paralleltest // shared fake cluster
func TestLocalAccountsCannotUsePool(t *testing.T) {
	f := newCloneFixture(t)
	source := f.aliceSource(t)
	deps := f.deps()

	for _, actor := range []auth.Identity{
		{Provider: auth.ProviderBootstrap, IsOwner: true},
		{Provider: auth.ProviderLocal, Role: auth.RoleAdmin},
		{Provider: auth.ProviderLocal, Role: auth.RoleOperator},
		{Provider: auth.ProviderLocal, Role: auth.RoleAuditor},
	} {
		// Even a stale pool assignment without the admin flag cannot enable self-service.
		actor.Pool = pvemock.PoolAlice

		_, err := vm.Create(t.Context(), actor, testClusterName, detailedRequest(), deps)
		if !errors.Is(err, vm.ErrAdminCannotCreate) {
			t.Fatalf("create for %s/%s: %v", actor.Provider, actor.Role, err)
		}

		_, err = vm.CloneOwn(t.Context(), actor, f.index, testClusterName, source.VMID, "copy", deps)
		if !errors.Is(err, vm.ErrAdminCannotCreate) {
			t.Fatalf("clone for %s/%s: %v", actor.Provider, actor.Role, err)
		}
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreateAndCloneMixedBridges(t *testing.T) {
	f := newCloneFixture(t)
	ctx := t.Context()
	req := detailedRequest()
	req.Network = nil

	for _, name := range []string{testOVS, testVNet} {
		if err := f.store.SetBridgeEnabled(ctx, testClusterName, discoveryNode01, name, true); err != nil {
			t.Fatal(err)
		}

		req.Network = append(req.Network, vm.NICRequest{Bridge: name, Model: testModelVirtio})
	}

	created, err := f.create(t, aliceIdentity(), req)
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := f.fake.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}

	index := inventory.BuildIndex(snapshot)

	clone, err := vm.CloneOwn(ctx, aliceIdentity(), &index, testClusterName, created.VMID, "mixed-copy", f.deps())
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err = f.fake.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}

	index = inventory.BuildIndex(snapshot)
	for _, id := range []int{created.VMID, clone.VMID} {
		nics := index.ByVMID[id].NetworkInterfaces
		if len(nics) != 2 || nics[0].Bridge != testOVS || nics[1].Bridge != testVNet {
			t.Fatalf("VM %d NICs = %+v", id, nics)
		}
	}
}
