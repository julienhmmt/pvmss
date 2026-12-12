package store

import (
	"context"
	"database/sql"
	"fmt"
)

// CatalogNode is one approved cluster node (catalog_nodes row).
type CatalogNode struct {
	Cluster string
	Name    string
}

// CatalogStorage is one approved storage on a node (catalog_storages row).
type CatalogStorage struct {
	Cluster string
	Name    string
	Node    string
}

// CatalogBridge is one approved network bridge (catalog_bridges row).
type CatalogBridge struct {
	Cluster string
	Node    string
	Name    string
}

// CatalogISO is one approved ISO image (catalog_isos row).
type CatalogISO struct {
	Cluster string
	Node    string
	Storage string
	File    string
}

// CatalogProfile is one VM hardware profile (catalog_profiles row).
type CatalogProfile struct {
	Cluster     string
	ID          string
	Label       string
	Sockets     int
	CPUCores    int
	MemoryMB    int
	DiskGB      int
	Bus         string
	Description string
}

// CatalogTemplate is one approved Proxmox template; Node determines where its clone lands because cross-node clones are forbidden.
type CatalogTemplate struct {
	Cluster     string
	Node        string
	VMID        int
	Name        string
	DiskStorage string
	DiskSizeGB  int
	DiskBus     string
	DiskCount   int
}

func queryCatalog[T any](ctx context.Context, db *sql.DB, label, query string, args []any, scan func(*sql.Rows) (T, error)) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", label, err)
	}

	defer func() { _ = rows.Close() }()

	var out []T

	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", label, err)
		}

		out = append(out, item)
	}

	return out, rows.Err()
}

// CatalogNodes returns approved nodes ordered by name for deterministic auto-selection.
func (s *Store) CatalogNodes(ctx context.Context, cluster string) ([]CatalogNode, error) {
	return queryCatalog(ctx, s.db, "catalog nodes",
		`SELECT cluster, name FROM catalog_nodes WHERE cluster = ? AND enabled = 1 ORDER BY name`,
		[]any{cluster},
		func(rows *sql.Rows) (CatalogNode, error) {
			var n CatalogNode
			return n, rows.Scan(&n.Cluster, &n.Name)
		},
	)
}

// CatalogStorages returns approved storages ordered by node then name for deterministic auto-selection.
func (s *Store) CatalogStorages(ctx context.Context, cluster string) ([]CatalogStorage, error) {
	return queryCatalog(ctx, s.db, "catalog storages",
		`SELECT cluster, name, node FROM catalog_storages WHERE cluster = ? AND enabled = 1 ORDER BY node, name`,
		[]any{cluster},
		func(rows *sql.Rows) (CatalogStorage, error) {
			var st CatalogStorage
			return st, rows.Scan(&st.Cluster, &st.Name, &st.Node)
		},
	)
}

// CatalogBridges returns the approved bridges for a cluster, ordered by node then name.
func (s *Store) CatalogBridges(ctx context.Context, cluster string) ([]CatalogBridge, error) {
	return queryCatalog(ctx, s.db, "catalog bridges",
		`SELECT cluster, node, name FROM catalog_bridges WHERE cluster = ? AND enabled = 1 ORDER BY node, name`,
		[]any{cluster},
		func(rows *sql.Rows) (CatalogBridge, error) {
			var b CatalogBridge
			return b, rows.Scan(&b.Cluster, &b.Node, &b.Name)
		},
	)
}

// CatalogISOs returns approved ISO rows ordered by node then file, with one row per node so shared-storage locality stays explicit.
func (s *Store) CatalogISOs(ctx context.Context, cluster string) ([]CatalogISO, error) {
	return queryCatalog(ctx, s.db, "catalog isos",
		`SELECT cluster, node, storage, file FROM catalog_isos WHERE cluster = ? AND enabled = 1 ORDER BY node, file`,
		[]any{cluster},
		func(rows *sql.Rows) (CatalogISO, error) {
			var iso CatalogISO
			return iso, rows.Scan(&iso.Cluster, &iso.Node, &iso.Storage, &iso.File)
		},
	)
}

// CatalogProfiles returns the VM profiles for a cluster, ordered by admin position, then id.
func (s *Store) CatalogProfiles(ctx context.Context, cluster string) ([]CatalogProfile, error) {
	return queryCatalog(ctx, s.db, "catalog profiles",
		`SELECT cluster, id, label, sockets, cpu_cores, memory_mb, disk_gb, bus, description FROM catalog_profiles WHERE cluster = ? AND enabled = 1 ORDER BY position, id`,
		[]any{cluster},
		func(rows *sql.Rows) (CatalogProfile, error) {
			var p CatalogProfile
			return p, rows.Scan(&p.Cluster, &p.ID, &p.Label, &p.Sockets, &p.CPUCores, &p.MemoryMB, &p.DiskGB, &p.Bus, &p.Description)
		},
	)
}

// CatalogTemplates returns the approved Proxmox templates for a cluster, ordered by VMID.
func (s *Store) CatalogTemplates(ctx context.Context, cluster string) ([]CatalogTemplate, error) {
	return queryCatalog(ctx, s.db, "catalog templates",
		`SELECT cluster, node, vmid, name, disk_storage, disk_size_gb, disk_bus, disk_count
		 FROM catalog_templates WHERE cluster = ? AND enabled = 1 ORDER BY vmid`,
		[]any{cluster},
		func(rows *sql.Rows) (CatalogTemplate, error) {
			var t CatalogTemplate

			if err := rows.Scan(&t.Cluster, &t.Node, &t.VMID, &t.Name, &t.DiskStorage, &t.DiskSizeGB, &t.DiskBus, &t.DiskCount); err != nil {
				return t, err
			}

			t.DiskCount = templateDiskCountOrFallback(t.DiskCount)

			return t, nil
		},
	)
}
