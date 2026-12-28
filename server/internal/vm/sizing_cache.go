package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/cluster"
	"sync"
	"time"
)

type sizingReader interface {
	SizingHistory(context.Context, string, int) ([]cluster.SizingPoint, error)
}

type sizingKey struct {
	cluster   string
	id, cores int
	memory    int64
	since     time.Time
	os        string
	balloon   bool
}

type sizingEntry struct {
	hint    Sizing
	expires time.Time
}

// SizingCache holds only summaries. Ownership and current configuration
// are checked on every request, including hits.
type SizingCache struct {
	mu      sync.Mutex
	entries map[sizingKey]sizingEntry
}

// Get returns a suggestion for an accessible, running VM.
func (c *SizingCache) Get(ctx context.Context, deps MetricsDependencies) (Sizing, error) {
	entity, err := deps.resolve()
	if err != nil || entity.Status != cluster.VMRunning {
		return Sizing{}, err
	}

	since, err := deps.Audit.VMIncarnationStart(ctx, deps.ClusterName, entity.VMID)
	if err != nil {
		return Sizing{}, err
	}

	cfg, err := deps.Config.SnapshotConfig(ctx, entity.Node, entity.VMID, "current")
	if err != nil {
		return Sizing{}, fmt.Errorf("read sizing config: %w", err)
	}

	since, err = configCreatedAt(ctx, deps, entity, cfg, since)
	if err != nil {
		return Sizing{}, err
	}

	_, balloon := cfg["balloon"]
	if cfg["ostype"] != "" {
		entity.OSType = cfg["ostype"]
	}

	key := sizingKey{deps.ClusterName, entity.VMID, entity.CPUCores, entity.MemoryTotal, since.UTC(), entity.OSType, balloon}

	c.mu.Lock()
	entry, ok := c.entries[key]
	c.mu.Unlock()

	if ok && time.Now().Before(entry.expires) {
		return entry.hint, nil
	}

	reader, ok := deps.Reader.(sizingReader)
	if !ok {
		return Sizing{}, errors.New("sizing history unsupported")
	}

	rows, err := reader.SizingHistory(ctx, entity.Node, entity.VMID)
	if err != nil {
		return Sizing{}, fmt.Errorf("read sizing history: %w", err)
	}

	hint := RecommendSize(entity, rows, since, balloon)

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.entries == nil || len(c.entries) >= 4096 {
		c.entries = make(map[sizingKey]sizingEntry)
	}

	c.entries[key] = sizingEntry{hint, time.Now().Add(12 * time.Hour)}

	return hint, nil
}
