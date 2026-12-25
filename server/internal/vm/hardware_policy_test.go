package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"testing"
)

//nolint:paralleltest // serial: mutates global fake cluster state
func TestUpdateHardware_NodeCapacityExcludesResizedVM(t *testing.T) {
	clustertest.New(t)

	index := diskTestIndex(t, 105, cluster.VMStopped)
	st := bulkTestStore(t)
	service := policyWithStaticProjection(st, inventory.NewProjectionFromIndex(index), clustertest.For(t))

	capacity, err := service.NodeCapacity(context.Background(), testClusterName, pvemock.Node02)
	if err != nil {
		t.Fatalf("NodeCapacity: %v", err)
	}

	capacity.MaxVCPUs = capacity.UsedVCPUs
	if err := service.SetNodeCapacity(context.Background(), testClusterName, pvemock.Node02, capacity); err != nil {
		t.Fatalf("SetNodeCapacity: %v", err)
	}

	deps := hardwareDependencies(t, index, bobIdentity(), 105)
	deps.Policy = service
	machine := index.ByVMID[105]

	cores := machine.Cores
	if cores < 1 {
		cores = machine.CPUCores
	}

	if err := vm.UpdateHardware(context.Background(), deps, vm.HardwarePatch{Cores: &cores}); err != nil {
		t.Fatalf("same VM growth should be evaluated after self exclusion: %v", err)
	}

	clustertest.New(t)

	index = diskTestIndex(t, 105, cluster.VMStopped)
	deps.Index = index

	deps.Policy = service
	if err := vm.UpdateHardware(context.Background(), deps, vm.HardwarePatch{Cores: new(4)}); !errors.Is(err, policy.ErrNodeCapacityExceeded) {
		t.Fatalf("capacity error = %v, want ErrNodeCapacityExceeded", err)
	}

	if calls := clustertest.For(t).WritesTo(105); len(calls) != 0 {
		t.Fatalf("capacity rejection reached cluster: %+v", calls)
	}
}
