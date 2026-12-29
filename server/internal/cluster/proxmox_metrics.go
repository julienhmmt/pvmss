package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// proxmoxRRDRow mirrors one entry of Proxmox's
// /nodes/{node}/qemu/{vmid}/rrddata response. All numeric fields decode as
// float64 - Proxmox's RRD averaging (cf=AVERAGE) always emits floats, even
// for integer-valued metrics like mem/maxmem. Fields are pointers because
// Proxmox emits JSON null for samples predating the metric's collection
// (e.g. right after a VM starts) - nilFloat below defaults those to zero
// rather than letting them silently decode as Go's zero value in a way that
// would be indistinguishable from a real zero reading.
type proxmoxRRDRow struct {
	Time      int64    `json:"time"`
	CPU       *float64 `json:"cpu"`
	Mem       *float64 `json:"mem"`
	MaxMem    *float64 `json:"maxmem"`
	NetIn     *float64 `json:"netin"`
	NetOut    *float64 `json:"netout"`
	DiskRead  *float64 `json:"diskread"`
	DiskWrite *float64 `json:"diskwrite"`
}

// GetMetricsHistory implements MetricsHistoryReader against Proxmox's RRD
// data endpoint. Proxmox already reports netin/netout/diskread/diskwrite as
// bytes-per-second averages (not cumulative counters) and cpu as a 0..1
// fraction - this only converts cpu to a percentage.
func (p Proxmox) GetMetricsHistory(ctx context.Context, node string, vmid int, timeframe MetricsTimeframe) ([]MetricsSample, error) {
	form := url.Values{"timeframe": {string(timeframe)}, "cf": {"AVERAGE"}}

	var rows []proxmoxRRDRow
	if err := p.rest().read(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/qemu/%d/rrddata", url.PathEscape(node), vmid), form, "metrics history", &rows); err != nil {
		return nil, err
	}

	samples := make([]MetricsSample, 0, len(rows))
	for _, row := range rows {
		samples = append(samples, MetricsSample{
			Timestamp:    time.Unix(row.Time, 0).UTC(),
			CPUPercent:   nilFloat(row.CPU) * 100,
			MemoryUsed:   int64(nilFloat(row.Mem)),
			MemoryMax:    int64(nilFloat(row.MaxMem)),
			DiskReadBps:  nilFloat(row.DiskRead),
			DiskWriteBps: nilFloat(row.DiskWrite),
			NetInBps:     nilFloat(row.NetIn),
			NetOutBps:    nilFloat(row.NetOut),
		})
	}

	return samples, nil
}

// proxmoxCurrentStatusRow mirrors one Proxmox /nodes/{node}/qemu/{vmid}/status/current
// response. Pointers are used for the same null-handling reason as proxmoxRRDRow.
type proxmoxCurrentStatusRow struct {
	CPU       *float64 `json:"cpu"`
	Mem       *float64 `json:"mem"`
	MaxMem    *float64 `json:"maxmem"`
	NetIn     *float64 `json:"netin"`
	NetOut    *float64 `json:"netout"`
	DiskRead  *float64 `json:"diskread"`
	DiskWrite *float64 `json:"diskwrite"`
}

// GetMetricsCurrent implements MetricsCurrentReader against Proxmox's live
// status/current endpoint. Unlike rrddata, its netin/netout/diskread/diskwrite
// are cumulative byte counters since the VM started (see MetricsCurrentReader);
// cpu is a 0..1 fraction, converted to a percentage.
func (p Proxmox) GetMetricsCurrent(ctx context.Context, node string, vmid int) (MetricsSample, error) {
	var row proxmoxCurrentStatusRow
	if err := p.rest().read(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/qemu/%d/status/current", url.PathEscape(node), vmid), nil, "current status", &row); err != nil {
		return MetricsSample{}, err
	}

	return MetricsSample{
		Timestamp:    time.Now().UTC(),
		CPUPercent:   nilFloat(row.CPU) * 100,
		MemoryUsed:   int64(nilFloat(row.Mem)),
		MemoryMax:    int64(nilFloat(row.MaxMem)),
		DiskReadBps:  nilFloat(row.DiskRead),
		DiskWriteBps: nilFloat(row.DiskWrite),
		NetInBps:     nilFloat(row.NetIn),
		NetOutBps:    nilFloat(row.NetOut),
	}, nil
}

func nilFloat(v *float64) float64 {
	if v == nil {
		return 0
	}

	return *v
}

// SizingPoint preserves unknown readings and the allocation at sample time.
type SizingPoint struct {
	Time    int64    `json:"time"`
	CPU     *float64 `json:"cpu"`
	MaxCPU  *float64 `json:"maxcpu"`
	Mem     *float64 `json:"mem"`
	MaxMem  *float64 `json:"maxmem"`
	MemHost *float64 `json:"memhost"`
}

// SizingHistory reads half-hour maxima separately from chart averages.
func (p Proxmox) SizingHistory(ctx context.Context, node string, vmid int) ([]SizingPoint, error) {
	var rows []SizingPoint

	form := url.Values{"timeframe": {"month"}, "cf": {"MAX"}}

	path := fmt.Sprintf("/nodes/%s/qemu/%d/rrddata", url.PathEscape(node), vmid)
	if err := p.rest().read(ctx, http.MethodGet, path, form, "sizing history", &rows); err != nil {
		return nil, err
	}

	return rows, nil
}
