package vm

import (
	"context"
	"fmt"
	"pvmss/server/internal/cluster"
)

// MetricsSample exposes a cluster history point to VM API callers.
type MetricsSample = cluster.MetricsSample

// MetricsDependencies supplies read-only access to VM metrics history.
type MetricsDependencies struct {
	Target

	Reader cluster.MetricsHistoryReader
}

// GetMetricsHistory resolves ownership then reads the VM's metrics history
// for the given timeframe.
func GetMetricsHistory(ctx context.Context, deps MetricsDependencies, timeframe cluster.MetricsTimeframe) ([]MetricsSample, error) {
	entity, err := deps.resolve()
	if err != nil {
		return nil, err
	}

	samples, err := deps.Reader.GetMetricsHistory(ctx, entity.Node, entity.VMID, timeframe)
	if err != nil {
		return nil, fmt.Errorf("get metrics history: %w", err)
	}

	return samples, nil
}

// MetricsCurrentDependencies contains the resolved read dependency for a
// current metrics request. Like MetricsDependencies, no Writer or Audit.
type MetricsCurrentDependencies struct {
	Target

	Reader cluster.MetricsCurrentReader
}

// MetricsRates turns two current readings, whose disk and network fields are
// cumulative byte counters, into current with those fields as bytes per second.
// A counter that went backwards (VM restart) reads as 0.
func MetricsRates(previous, current MetricsSample) MetricsSample {
	elapsed := current.Timestamp.Sub(previous.Timestamp).Seconds()
	rate := func(before, after float64) float64 {
		if elapsed <= 0 || after < before {
			return 0
		}

		return (after - before) / elapsed
	}

	sample := current
	sample.DiskReadBps = rate(previous.DiskReadBps, current.DiskReadBps)
	sample.DiskWriteBps = rate(previous.DiskWriteBps, current.DiskWriteBps)
	sample.NetInBps = rate(previous.NetInBps, current.NetInBps)
	sample.NetOutBps = rate(previous.NetOutBps, current.NetOutBps)

	return sample
}

// GetMetricsCurrent resolves ownership then reads one current metrics sample
// for the resolved VM.
func GetMetricsCurrent(ctx context.Context, deps MetricsCurrentDependencies) (MetricsSample, error) {
	entity, err := deps.resolve()
	if err != nil {
		return MetricsSample{}, err
	}

	sample, err := deps.Reader.GetMetricsCurrent(ctx, entity.Node, entity.VMID)
	if err != nil {
		return MetricsSample{}, fmt.Errorf("get metrics current: %w", err)
	}

	return sample, nil
}
