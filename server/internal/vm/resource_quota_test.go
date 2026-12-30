package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/vm"
	"testing"
)

type largerSnapshot struct{ cluster.SnapshotReader }

func (largerSnapshot) SnapshotConfig(context.Context, string, int, string) (map[string]string, error) {
	return map[string]string{"cores": "16", "memory": "8192"}, nil
}

func TestResourceQuotaWritePaths(t *testing.T) {
	t.Parallel()
	f := newCloneFixture(t)
	ctx := t.Context()

	_, err := f.service.UpdatePolicy(ctx, testClusterName, func(v policy.Settings) policy.Settings {
		v.MaxPoolVCPUs = 1
		v.MaxPoolMemoryMB = 1

		return v
	})
	if err != nil {
		t.Fatal(err)
	}

	actor := aliceIdentity()
	deps := f.deps()
	deps.Templates = f.fake

	_, err = vm.Create(ctx, actor, testClusterName, simpleTemplateRequest(9000), deps)
	if !errors.Is(err, policy.ErrResourceQuota) {
		t.Fatalf("template: %v", err)
	}

	_, err = vm.CloneOwn(ctx, actor, f.index, testClusterName, f.aliceSource(t).VMID, "over-budget", deps)
	if !errors.Is(err, policy.ErrResourceQuota) {
		t.Fatalf("duplicate: %v", err)
	}

	hardware := hardwareDependencies(t, f.index, actor, 101)
	hardware.Policy = f.service

	err = vm.UpdateHardware(ctx, hardware, vm.HardwarePatch{MemoryMB: new(8192)})
	if !errors.Is(err, policy.ErrResourceQuota) {
		t.Fatalf("hardware: %v", err)
	}

	seedSnapshot(t, "larger")
	snapshots := snapshotDependencies(t, f.index, 101, policy.DefaultGabarit())
	snapshots.Policy = f.service
	snapshots.Reader = largerSnapshot{snapshots.Reader}

	_, err = vm.RollbackSnapshot(ctx, snapshots, "larger")
	if !errors.Is(err, policy.ErrResourceQuota) {
		t.Fatalf("rollback: %v", err)
	}

	snapshots.Actor.IsAdmin = true
	if _, err = vm.RollbackSnapshot(ctx, snapshots, "larger"); err != nil {
		t.Fatalf("admin rollback: %v", err)
	}
}
