package vm_test

import (
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

func TestMetricsRates_DifferentiatesCounters(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	previous := vm.MetricsSample{Timestamp: start, DiskReadBps: 1000, DiskWriteBps: 500, NetInBps: 200, NetOutBps: 900}
	current := vm.MetricsSample{Timestamp: start.Add(2 * time.Second), CPUPercent: 7, MemoryUsed: 42, DiskReadBps: 3000, DiskWriteBps: 500, NetInBps: 600, NetOutBps: 100}

	got := vm.MetricsRates(previous, current)

	// NetOut went backwards (the VM restarted): no negative rate.
	want := vm.MetricsSample{Timestamp: current.Timestamp, CPUPercent: 7, MemoryUsed: 42, DiskReadBps: 1000, NetInBps: 200}
	if got != want {
		t.Fatalf("MetricsRates = %+v, want %+v", got, want)
	}

	if same := vm.MetricsRates(current, current); same.DiskReadBps != 0 {
		t.Fatalf("no elapsed time: DiskReadBps = %v, want 0", same.DiskReadBps)
	}
}
