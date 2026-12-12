//nolint:wsl_v5 // refresh isolation scenarios keep setup and assertions together
package inventory_test

import (
	"context"
	"errors"
	"log/slog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"testing"
	"time"
)

const (
	registryTestSecret        = "secret"
	inventoryTestCluster      = "default"
	inventorySecondaryCluster = "secondary"
	inventoryOfflineCluster   = "offline-demo"
	inventoryDefaultURL       = "https://default.invalid"
	inventorySecondaryURL     = "https://secondary.invalid"
	inventoryOfflineURL       = "https://offline.invalid"
)

//nolint:paralleltest // registry tests share fake client fixture state
func TestRegistry_RefreshKeepsClustersIndependent(t *testing.T) {
	clusters, err := cluster.NewRegistry("fake", []store.ClusterRow{
		{Name: inventoryTestCluster, URL: "https://default.invalid", TokenID: "id", TokenSecret: registryTestSecret},
		{Name: "secondary", URL: "https://secondary.invalid", TokenID: "id", TokenSecret: registryTestSecret},
		{Name: "offline-demo", URL: "https://offline.invalid", TokenID: "id", TokenSecret: registryTestSecret},
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	registry := inventory.NewRegistry(clusters, time.Hour, slog.Default())

	if _, err := registry.Refresh(context.Background(), inventoryTestCluster); err != nil {
		t.Fatalf("Refresh(default): %v", err)
	}
	defaultIndex, err := registry.Index(inventoryTestCluster)
	if err != nil || defaultIndex == nil {
		t.Fatalf("Index(default) = %v, %v", defaultIndex, err)
	}
	if _, err := registry.Refresh(context.Background(), "offline-demo"); !errors.Is(err, cluster.ErrUnreachable) {
		t.Fatalf("Refresh(offline-demo) error = %v, want ErrUnreachable", err)
	}
	stillDefault, err := registry.Index(inventoryTestCluster)
	if err != nil || stillDefault != defaultIndex {
		t.Fatalf("default index changed after offline refresh: %p -> %p", defaultIndex, stillDefault)
	}

	all := registry.All()
	if len(all) != 3 {
		t.Fatalf("All() length = %d, want 3 active clusters", len(all))
	}
	if all[inventoryTestCluster] != defaultIndex {
		t.Fatal("All() returned a different default index")
	}
}

//nolint:paralleltest // registry tests share fake client fixture state
func TestRegistry_UnknownCluster(t *testing.T) {
	registry := inventory.NewRegistryFromIndexes(map[string]*inventory.Index{})
	if _, err := registry.Index("missing"); !errors.Is(err, inventory.ErrClusterNotFound) {
		t.Fatalf("Index(missing) error = %v, want ErrClusterNotFound", err)
	}
}

// TestRegistry_StartRefreshMutateRefreshCycle is an integration test that
// exercises the full lifecycle main.go wires: Registry.Start → Worker.Run
// (initial refresh + ticker) → projection swap → mutation on the fake cluster
// → manual refresh via Registry.Refresher → projection reflects the mutation.
// It proves the wiring path end-to-end, not just each component in isolation.
//
//nolint:paralleltest // registry tests share fake client fixture state
func TestRegistry_StartRefreshMutateRefreshCycle(t *testing.T) {
	registry, writer := newRegistryWithWriter(t)

	projection, err := registry.Projection(inventoryTestCluster)
	if err != nil {
		t.Fatalf("Projection: %v", err)
	}
	if projection.Load() != nil {
		t.Fatal("projection should be nil before Start")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry.Start(ctx)

	// Initial refresh populates the projection.
	waitForProjection(t, projection, 2*time.Second)
	initial := projection.Load()
	if len(initial.ByVMID) != 25 {
		t.Fatalf("expected 25 VMs after initial refresh, got %d", len(initial.ByVMID))
	}

	waitForAutoRefresh(t, projection, initial.RefreshedAt)

	firstVM := firstVMFromIndex(t, initial)
	mutateAndManualRefresh(t, registry, writer, firstVM)

	afterMutation := projection.Load()
	if len(afterMutation.ByVMID) != 24 {
		t.Fatalf("expected 24 VMs after delete + refresh, got %d", len(afterMutation.ByVMID))
	}
	if _, exists := afterMutation.ByVMID[firstVM.VMID]; exists {
		t.Fatalf("deleted VM %d still in projection", firstVM.VMID)
	}

	// Cancel context - workers must stop without hanging. There is no stop
	// hook to observe; the package's goleak guard is what fails if a worker
	// keeps running after cancel.
	cancel()
}

func newRegistryWithWriter(t *testing.T) (*inventory.Registry, cluster.Writer) {
	t.Helper()
	clusterRegistry := newTestClusterRegistry(t, inventoryTestCluster)
	fakeClient, err := clusterRegistry.Client(inventoryTestCluster)
	if err != nil {
		t.Fatalf("Client(default): %v", err)
	}
	writer, ok := fakeClient.(cluster.Writer)
	if !ok {
		t.Fatal("fake client does not implement Writer")
	}
	registry := inventory.NewRegistry(clusterRegistry, 50*time.Millisecond, slog.Default())
	registry.SetManualRefreshMinInterval(1 * time.Millisecond)
	return registry, writer
}

func waitForAutoRefresh(t *testing.T, projection *inventory.Projection, since time.Time) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		index := projection.Load()
		if index != nil && index.RefreshedAt.After(since) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no ticker-driven refresh within 2s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func mutateAndManualRefresh(t *testing.T, registry *inventory.Registry, writer cluster.Writer, vm cluster.VM) {
	t.Helper()
	if err := writer.Delete(context.Background(), vm.Node, vm.VMID); err != nil {
		t.Fatalf("delete VM: %v", err)
	}
	refresher, err := registry.Refresher(inventoryTestCluster)
	if err != nil {
		t.Fatalf("Refresher: %v", err)
	}
	if _, err := refresher.Refresh(context.Background()); err != nil {
		t.Fatalf("manual refresh after mutation: %v", err)
	}
}

func waitForProjection(t *testing.T, projection *inventory.Projection, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for projection.Load() == nil {
		select {
		case <-deadline:
			t.Fatal("projection did not populate within timeout")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// firstVMFromIndex returns a stopped VM from the index for mutation tests.
// A stopped VM is required because the fake's Delete rejects a running VM with
// cluster.ErrVMRunning (mirroring real Proxmox); these registry tests exercise
// the refresh/projection wiring, not the force-stop path.
func firstVMFromIndex(t *testing.T, index *inventory.Index) cluster.VM {
	t.Helper()
	for _, vm := range index.ByVMID {
		if vm.Status == cluster.VMStopped {
			return vm
		}
	}
	t.Fatal("no stopped VM found in index")
	return cluster.VM{}
}

// TestRegistry_ReAddKeepsConsumerHandles - an admin cluster edit is Remove
// then Add. Consumers wired at boot hold the *Projection and *Refresher; both
// must stay the live ones afterwards, not orphans of the removed entry.
//
//nolint:paralleltest // registry tests share fake client fixture state
func TestRegistry_ReAddKeepsConsumerHandles(t *testing.T) {
	clusters, err := cluster.NewRegistry("fake", []store.ClusterRow{
		{Name: inventoryTestCluster, URL: inventoryDefaultURL, TokenID: "id", TokenSecret: registryTestSecret},
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	registry := inventory.NewRegistry(clusters, time.Hour, slog.Default())

	projection, _ := registry.Projection(inventoryTestCluster)
	refresher, _ := registry.Refresher(inventoryTestCluster)
	if _, err := registry.Refresh(context.Background(), inventoryTestCluster); err != nil || projection.Load() == nil {
		t.Fatalf("initial refresh: %v", err)
	}

	registry.Remove(inventoryTestCluster)
	if projection.Load() != nil {
		t.Fatal("removed cluster still serves its last index")
	}
	if err := registry.Add(inventoryTestCluster); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if p, _ := registry.Projection(inventoryTestCluster); p != projection {
		t.Fatal("re-added cluster got a new projection; boot-time consumers are orphaned")
	}
	if r, _ := registry.Refresher(inventoryTestCluster); r != refresher {
		t.Fatal("re-added cluster got a new refresher; boot-time consumers are orphaned")
	}
	if _, err := refresher.Refresh(context.Background()); err != nil {
		t.Fatalf("boot-time refresher after re-add: %v", err)
	}
	if projection.Load() == nil {
		t.Fatal("boot-time projection not refreshed after re-add")
	}
}

//nolint:paralleltest // registry tests share fake client fixture state
func TestRegistry_RuntimeClusterUsesManualInterval(t *testing.T) {
	clusters, err := cluster.NewRegistry("fake", nil)
	if err != nil {
		t.Fatal(err)
	}
	registry := inventory.NewRegistry(clusters, time.Minute, slog.Default())
	if err := clusters.Add(t.Context(), store.ClusterRow{Name: inventoryTestCluster}); err != nil {
		t.Fatal(err)
	}

	for _, interval := range []time.Duration{5 * time.Second, 0} {
		registry.SetManualRefreshMinInterval(interval)
		if err := registry.Add(inventoryTestCluster); err != nil {
			t.Fatal(err)
		}
		refresher, err := registry.Refresher(inventoryTestCluster)
		if err != nil {
			t.Fatal(err)
		}
		if got := refresher.MinInterval(); got != interval {
			t.Errorf("manual refresh interval = %s, want %s", got, interval)
		}
		registry.Remove(inventoryTestCluster)
	}
}
