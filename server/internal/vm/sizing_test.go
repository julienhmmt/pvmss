package vm_test

import (
	"context"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

func TestSizing(t *testing.T) {
	t.Parallel()

	cpu, cores, mem, total, host := 0.1, 3.0, float64(1<<30), float64(8<<30), float64(2<<30)
	entity := vm.Entity{Status: "running", CPUCores: 3, MemoryTotal: 8 << 30}

	rows := make([]cluster.SizingPoint, 672)
	for i := range rows {
		rows[i] = cluster.SizingPoint{Time: int64(i+1) * 1800, CPU: &cpu, MaxCPU: &cores, Mem: &mem, MaxMem: &total, MemHost: &host}
	}

	check := func(c, m int) {
		t.Helper()

		got := vm.RecommendSize(entity, rows, time.Time{}, false)
		if got.Cores != c || got.MemoryGB != m {
			t.Fatalf("want %d/%d, got %+v", c, m, got)
		}
	}
	check(2, 4)

	if got := vm.RecommendSize(entity, rows, time.Unix(900, 0), false); got != (vm.Sizing{}) {
		t.Fatal("included a half-hour spanning two VMs")
	}

	if got := vm.RecommendSize(entity, rows, time.Time{}, true); got.MemoryGB != 0 || got.Cores != 2 {
		t.Fatal("balloon must suppress only RAM")
	}

	spike := 0.9
	for i := range 6 {
		rows[i].CPU = &spike
	}

	if got := vm.RecommendSize(entity, rows, time.Time{}, false); got.Cores != 2 || got.PeakCPU != 2.7 {
		t.Fatalf("rare peak: %+v", got)
	}

	rows[6].CPU = &spike

	check(0, 4)

	for i := range 7 {
		rows[i].CPU = &cpu
	}

	cpu, mem = 0.25, total*0.4

	check(0, 0)

	cpu, mem = 0.1, 1<<30
	entity.Status = cluster.VMStopped

	check(0, 0)

	entity.Status = cluster.VMRunning
	entity.CPUCores, cores, entity.MemoryTotal, total = 1, 1, 4<<30, 4<<30
	entity.OSType = "win11"

	check(0, 0)

	entity.OSType = "l26"

	check(0, 2)

	entity.CPUCores, cores, entity.MemoryTotal, total = 3, 3, 8<<30, 8<<30
	rows[0].CPU = nil

	check(0, 4)

	rows[0].MemHost = &mem

	check(0, 0)
}

type sizingConfig map[string]string

func (cfg sizingConfig) SnapshotConfig(context.Context, string, int, string) (map[string]string, error) {
	return cfg, nil
}

type sizingHistory struct {
	fakeMetricsHistoryReader
	calls int
}

func (r *sizingHistory) SizingHistory(context.Context, string, int) ([]cluster.SizingPoint, error) {
	r.calls++
	cpu, cores := 0.1, 4.0
	mem, total, host := float64(1<<30), float64(8<<30), float64(2<<30)

	rows := make([]cluster.SizingPoint, 672)
	for i := range rows {
		rows[i] = cluster.SizingPoint{Time: int64(i+1) * 1800, CPU: &cpu, MaxCPU: &cores, Mem: &mem, MaxMem: &total, MemHost: &host}
	}

	return rows, nil
}

func TestSizingCache(t *testing.T) {
	t.Parallel()
	idx := buildResolveIndex(t)
	machine := idx.ByVMID[100]
	machine.CPUCores = 4
	machine.MemoryTotal = 8 << 30
	idx.ByVMID[100] = machine
	reader := new(sizingHistory)
	deps := vm.MetricsDependencies{Index: idx, Actor: auth.Identity{Username: pvemock.UserAlice, Pool: pvemock.PoolAlice}, ClusterName: testClusterName, VMID: 100, Reader: reader, Config: fakeConfigReader{}, Status: fakeStatus{}, Audit: fakeIncarnation{}}

	var cache vm.SizingCache

	check := func(want, ram, calls int) {
		t.Helper()

		got, err := cache.Get(t.Context(), deps)
		if err != nil || got.Cores != want || got.MemoryGB != ram || reader.calls != calls {
			t.Fatalf("got %+v, calls %d, err %v", got, reader.calls, err)
		}
	}
	check(2, 4, 1)
	check(2, 4, 1)

	machine.CPUCores = 2
	idx.ByVMID[100] = machine

	check(0, 4, 2)

	machine.CPUCores = 4
	idx.ByVMID[100] = machine
	deps.Audit = fakeIncarnation{start: time.Unix(1801, 0)}

	check(0, 0, 3)

	deps.Audit = fakeIncarnation{}
	deps.Config = sizingConfig{"balloon": "0"}

	check(2, 0, 4)

	deps.Config = sizingConfig{"balloon": "4096"}

	check(2, 0, 4)
}
