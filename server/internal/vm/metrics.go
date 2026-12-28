package vm

import (
	"context"
	"fmt"
	"pvmss/server/internal/cluster"
	"strconv"
	"strings"
	"time"
)

// MetricsSample exposes a cluster history point to VM API callers.
type MetricsSample = cluster.MetricsSample

// MetricsDependencies supplies read-only access to VM metrics history.
type MetricsDependencies struct {
	Target

	Reader cluster.MetricsHistoryReader
	Config cluster.SnapshotConfigReader
	Status cluster.VMStatusReader
	Audit  IncarnationReader
}

// IncarnationReader tells when PVMSS last gave out or freed a VMID.
type IncarnationReader interface {
	VMIncarnationStart(ctx context.Context, clusterName string, vmid int) (time.Time, error)
}

// GetMetricsHistory resolves ownership then reads the VM's metrics history
// for the given timeframe. Proxmox keeps metrics by VMID and never purges them,
// so the points left by a previous VM with the same VMID are dropped.
func GetMetricsHistory(ctx context.Context, deps MetricsDependencies, timeframe cluster.MetricsTimeframe) ([]MetricsSample, error) {
	entity, err := deps.resolve()
	if err != nil {
		return nil, err
	}

	since, err := createdAt(ctx, deps, entity)
	if err != nil {
		return nil, err
	}

	samples, err := deps.Reader.GetMetricsHistory(ctx, entity.Node, entity.VMID, timeframe)
	if err != nil {
		return nil, fmt.Errorf("get metrics history: %w", err)
	}

	return samplesSince(samples, since), nil
}

// identityMargin absorbs the clock difference between PVMSS and the node.
const identityMargin = 5 * time.Minute

// createdAt is the latest known start of the VM. Proxmox records a creation
// time in the config, but a clone keeps the one of its source, hence the audit
// log and rtime. Zero when no source knows.
func createdAt(ctx context.Context, deps MetricsDependencies, entity Entity) (time.Time, error) {
	since, err := deps.Audit.VMIncarnationStart(ctx, deps.ClusterName, entity.VMID)
	if err != nil {
		return time.Time{}, err
	}

	cfg, err := deps.Config.SnapshotConfig(ctx, entity.Node, entity.VMID, "current")
	if err != nil {
		return time.Time{}, fmt.Errorf("read vm config: %w", err)
	}

	return configCreatedAt(ctx, deps, entity, cfg, since)
}

func configCreatedAt(ctx context.Context, deps MetricsDependencies, entity Entity, cfg map[string]string, since time.Time) (time.Time, error) {
	if seconds, err := strconv.ParseInt(metaField(cfg, "ctime"), 10, 64); err == nil && seconds > since.Unix() {
		since = time.Unix(seconds, 0)
	}

	return registeredAt(ctx, deps, entity, metaField(cfg, "rtime"), since)
}

// registeredAt moves since to rtime, the time in milliseconds at which Proxmox
// (pve-manager 9.2.33 and later) registered the VM: new for a clone or a restore
// to a free VMID, kept by a migration inside the cluster. A VM older than that
// feature gets its rtime with its first config write, so rtime does not count
// when the VM was already running before it.
func registeredAt(ctx context.Context, deps MetricsDependencies, entity Entity, rtime string, since time.Time) (time.Time, error) {
	millis, err := strconv.ParseInt(rtime, 10, 64)
	if err != nil {
		return since, nil //nolint:nilerr // no usable rtime: older Proxmox
	}

	registered := time.UnixMilli(millis)
	if !registered.After(since) {
		return since, nil
	}

	live, err := deps.Status.VMStatus(ctx, entity.Node, entity.VMID)
	if err != nil {
		return time.Time{}, fmt.Errorf("read vm status: %w", err)
	}

	if live.Uptime > 0 && time.Now().Add(identityMargin-live.Uptime).Before(registered) {
		return since, nil
	}

	return registered, nil
}

// metaField reads one field of the meta property, empty when it is absent.
func metaField(cfg map[string]string, name string) string {
	for part := range strings.SplitSeq(cfg["meta"], ",") {
		if key, value, ok := strings.Cut(part, "="); ok && strings.TrimSpace(key) == name {
			return strings.TrimSpace(value)
		}
	}

	return ""
}

// samplesSince keeps the points that cover only time after since. A point is
// an average over one step, up to 3 hours, so the one that spans since still
// mixes in the previous VM.
func samplesSince(samples []MetricsSample, since time.Time) []MetricsSample {
	var step time.Duration
	for i := 1; i < len(samples); i++ {
		step = max(step, samples[i].Timestamp.Sub(samples[i-1].Timestamp))
	}

	kept := make([]MetricsSample, 0, len(samples))

	for _, sample := range samples {
		if !sample.Timestamp.Add(-step).Before(since) {
			kept = append(kept, sample)
		}
	}

	return kept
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
