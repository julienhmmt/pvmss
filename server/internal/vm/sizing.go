package vm

import (
	"math"
	"pvmss/server/internal/cluster"
	"slices"
	"strings"
	"time"
)

const (
	sizingMinimum   = 14 * 48
	cpuThreshold    = 0.25
	memoryThreshold = 0.40
	gibibyte        = 1 << 30
)

// Sizing contains only resources for which a smaller allocation looks viable.
type Sizing struct {
	Cores        int     `json:"cores,omitempty"`
	CurrentCores int     `json:"currentCores,omitempty"`
	CPU99        float64 `json:"cpu99,omitempty"`
	PeakCPU      float64 `json:"peakCpu,omitempty"`
	MemoryGB     int     `json:"memoryGB,omitempty"`
	CurrentGB    float64 `json:"currentGB,omitempty"`
	PeakGB       float64 `json:"peakGB,omitempty"`
}

// RecommendSize evaluates each resource independently, using only observations
// from this incarnation at its current allocation.
func RecommendSize(entity Entity, rows []cluster.SizingPoint, since time.Time, balloon bool) Sizing {
	var hint Sizing
	if entity.Status != cluster.VMRunning {
		return hint
	}

	cores, total := float64(entity.CPUCores), float64(entity.MemoryTotal)
	cpu := make([]float64, 0, len(rows))

	var (
		count int
		peak  float64
	)

	for _, row := range rows {
		if time.Unix(row.Time, 0).Add(-30 * time.Minute).Before(since) {
			continue
		}

		if validCPU(row, cores) {
			cpu = append(cpu, *row.CPU)
		}
		// Reject host fallback and missing provenance. RRD stores fractional bytes.
		if validMemory(row, total) {
			count++
			peak = max(peak, *row.Mem)
		}
	}

	hint.recommendCPU(cpu, entity.CPUCores)

	if !balloon && count >= sizingMinimum && peak < total*memoryThreshold {
		hint.recommendMemory(entity.OSType, total, peak)
	}

	return hint
}

func validCPU(row cluster.SizingPoint, cores float64) bool {
	return row.CPU != nil && *row.CPU >= 0 && row.MaxCPU != nil && math.Abs(*row.MaxCPU-cores) < 0.001
}

func validMemory(row cluster.SizingPoint, total float64) bool {
	return row.Mem != nil && *row.Mem >= 0 && row.MaxMem != nil && math.Abs(*row.MaxMem-total) < 1 && row.MemHost != nil && math.Abs(*row.Mem-*row.MemHost) >= 1
}

func (hint *Sizing) recommendCPU(cpu []float64, allocation int) {
	if allocation < 2 || len(cpu) < sizingMinimum {
		return
	}

	slices.Sort(cpu)

	p99 := cpu[len(cpu)-1-len(cpu)/100]
	if p99 >= cpuThreshold {
		return
	}

	hint.Cores = (allocation + 1) / 2
	hint.CurrentCores = allocation
	hint.CPU99 = p99 * float64(allocation)

	if top := cpu[len(cpu)-1]; top >= cpuThreshold {
		hint.PeakCPU = top * float64(allocation)
	}
}

func (hint *Sizing) recommendMemory(os string, total, peak float64) {
	floor := 2
	if strings.HasPrefix(os, "win") || os == "wxp" || os == "w2k" {
		floor = 4
	}

	gb := total / gibibyte

	target := max(floor, int(math.Ceil(gb/2)))
	if float64(target) < gb {
		hint.MemoryGB = target
		hint.CurrentGB = gb
		hint.PeakGB = peak / gibibyte
	}
}
