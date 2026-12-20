// Package pools owns pool provisioning and cascade deletion orchestration.
//
//nolint:wsl_v5 // domain steps are kept adjacent for readable orchestration
package pools

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"pvmss/server/internal/store"
	"strings"
)

// ErrProjectionNotReady means the inventory has not completed its first refresh.
var ErrProjectionNotReady = errors.New("inventory projection not ready")

// PoolSummary is the API-independent pool list row.
type PoolSummary struct {
	LinkedUser string
	Name       string
	Comment    string
	Total      int
	Running    int
	Stopped    int
	Managed    bool
}

// ListWithManaged returns discovered pools joined with the current inventory
// breakdown. When checker is non-nil and a cluster name is provided, each row's
// Managed flag reflects the managed_pools store; otherwise every row reports
// Managed=false.
func ListWithManaged(ctx context.Context, client cluster.Client, projection *inventory.Projection, checker *store.Store, clusterName, search string) ([]PoolSummary, error) {
	pools, err := client.ListPools(ctx)
	if err != nil {
		return nil, err
	}
	index := projection.Load()
	if index == nil {
		return nil, ErrProjectionNotReady
	}
	managed := map[string]string{}
	if checker != nil && clusterName != "" {
		records, err := checker.ManagedPools(ctx, clusterName)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			managed[record.Name] = record.SSOUser
		}
	}
	needle := strings.ToLower(strings.TrimSpace(search))
	rows := make([]PoolSummary, 0, len(pools))
	for _, pool := range pools {
		owner, isManaged := managed[pool.Name]
		if needle != "" && !strings.Contains(strings.ToLower(owner), needle) && !strings.Contains(strings.ToLower(pool.Name), needle) {
			continue
		}
		row := summarize(pool, index.ByPool[pool.Name], isManaged)
		row.LinkedUser = owner
		rows = append(rows, row)
	}
	return rows, nil
}

func summarize(pool cluster.Pool, members []cluster.VM, managed bool) PoolSummary {
	row := PoolSummary{Name: pool.Name, Comment: pool.Comment, Total: len(members), Managed: managed}
	for _, member := range members {
		if member.Status == cluster.VMRunning {
			row.Running++
		}
	}
	row.Stopped = row.Total - row.Running
	return row
}
