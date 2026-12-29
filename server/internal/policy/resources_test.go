package policy_test

import (
	"errors"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/pvemock"
	"sync"
	"testing"
)

func TestConcurrentResourceReservations(t *testing.T) {
	t.Parallel()
	s, _ := newPolicyService(t)
	ctx := t.Context()

	_, err := s.UpdatePolicy(ctx, "default", func(v policy.Settings) policy.Settings { v.MaxPoolVCPUs = 3; return v })
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup

	results := make(chan error, 2)

	for _, name := range []string{"one", "two"} {
		wg.Go(func() { _, err := s.ReserveResources(ctx, "default", "empty", name, 0, 2, 512, false); results <- err })
	}

	wg.Wait()

	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}

	if b != nil || !errors.Is(a, policy.ErrResourceQuota) {
		t.Fatalf("expected one rejection, got %v %v", a, b)
	}
}

func TestPoolGrowthAndLegacyImport(t *testing.T) {
	t.Parallel()
	s, p := newPolicyService(t)
	ctx := t.Context()
	actor := auth.Identity{Pool: pvemock.PoolAlice}

	_, err := s.UpdatePolicy(ctx, "default", func(v policy.Settings) policy.Settings {
		v.MaxPoolVCPUs = 1
		v.MaxPoolMemoryMB = 1

		return v
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.ImportPolicy(ctx, []string{"default"}, policy.Settings{Allowed: 9, KeepCPU: true, KeepMemory: true})
	if err != nil {
		t.Fatal(err)
	}

	q, err := s.Quota(ctx, "default", actor)
	if err != nil || q.MaxPoolMemoryMB != 1 || q.MaxPoolVCPUs != 1 || q.UsedMemoryMB <= 1 || q.Allowed != 9 {
		t.Fatalf("unexpected pool quota %+v: %v", q, err)
	}

	for _, m := range p.Load().ByPool[actor.Pool] {
		if !m.IsManaged() {
			continue
		}

		cpu, ram := max(1, m.Sockets)*max(1, m.Cores), int(m.MemoryTotal/cluster.MiB)

		_, err = s.ReserveResources(ctx, "default", actor.Pool, m.Name, m.VMID, cpu, ram-1, false)
		if err != nil {
			t.Fatal(err)
		}

		_, err = s.ReserveResources(ctx, "default", actor.Pool, m.Name, m.VMID, cpu, ram+1, false)
		if !errors.Is(err, policy.ErrResourceQuota) {
			t.Fatalf("memory growth returned %v", err)
		}

		free, err := s.ReserveResources(ctx, "default", actor.Pool, m.Name, m.VMID, cpu, ram+1, true)
		if err != nil {
			t.Fatal(err)
		}

		free()

		return
	}

	t.Fatal("no managed VM")
}

func TestReservedSizeAndPoolOverrides(t *testing.T) {
	t.Parallel()
	s, _ := newPolicyService(t)
	ctx := t.Context()
	actor := auth.Identity{Pool: "empty"}

	_, err := s.UpdatePolicy(ctx, "default", func(v policy.Settings) policy.Settings {
		v.MaxPoolVCPUs = 2
		v.MaxPoolMemoryMB = 1024

		return v
	})
	if err != nil {
		t.Fatal(err)
	}

	if err = s.SetPoolQuotaOverride(ctx, "default", actor.Pool, 3, "admin"); err != nil {
		t.Fatal(err)
	}

	free, err := s.ReserveResources(ctx, "default", actor.Pool, "pending", 0, 2, 512, false)
	if err != nil {
		t.Fatal(err)
	}

	q, err := s.Quota(ctx, "default", actor)
	if err != nil || q.UsedVCPUs != 2 || q.UsedMemoryMB != 512 || q.MaxPoolMemoryMB != 1024 || q.MaxPoolVCPUs != 2 {
		t.Fatalf("reserved usage: %+v %v", q, err)
	}

	free()

	q, err = s.Quota(ctx, "default", actor)
	if err != nil || q.UsedVCPUs != 0 || q.UsedMemoryMB != 0 {
		t.Fatalf("released usage: %+v %v", q, err)
	}
}

func TestHoldResourcesCountsUntilReleased(t *testing.T) {
	t.Parallel()
	s, _ := newPolicyService(t)
	ctx := t.Context()

	_, err := s.UpdatePolicy(ctx, "default", func(v policy.Settings) policy.Settings { v.MaxPoolVCPUs = 2; return v })
	if err != nil {
		t.Fatal(err)
	}

	free := s.HoldResources("default", "empty", "resumed", 900, 2, 512)

	_, err = s.ReserveResources(ctx, "default", "empty", "other", 0, 1, 512, false)
	if !errors.Is(err, policy.ErrResourceQuota) {
		t.Fatalf("held size not counted: %v", err)
	}

	free()

	if _, err = s.ReserveResources(ctx, "default", "empty", "other", 0, 1, 512, false); err != nil {
		t.Fatal(err)
	}
}
