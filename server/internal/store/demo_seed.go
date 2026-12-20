package store

import (
	"context"
	"fmt"
	"time"
)

// demoCatalogSQL seeds demo-only approvals for cluster "default"; seeding them on a real
// Proxmox cluster would approve nonexistent resources. Bridges and ISOs stay absent so
// the demo keeps visible rejection paths, and OR IGNORE preserves admin toggles on reboot.
const demoCatalogSQL = `
INSERT OR IGNORE INTO catalog_nodes (cluster, name) VALUES
	('default', 'pve-node-01'),
	('default', 'pve-node-02');

INSERT OR IGNORE INTO catalog_storages (cluster, name, node) VALUES
	('default', 'local-lvm', 'pve-node-01'),
	('default', 'local', 'pve-node-02'),
	('default', 'ceph-data', 'pve-node-02');

INSERT OR IGNORE INTO catalog_profiles (cluster, id, label, cpu_cores, memory_mb, disk_gb, bus) VALUES
	('default', 'small', 'Small (1 vCPU, 2 GB, 20 GB)', 1, 2048, 20, 'scsi'),
	('default', 'medium', 'Medium (2 vCPU, 4 GB, 40 GB)', 2, 4096, 40, 'scsi'),
	('default', 'large', 'Large (4 vCPU, 8 GB, 80 GB)', 4, 8192, 80, 'scsi');

INSERT OR IGNORE INTO catalog_tags (cluster, name, color, created_at)
	VALUES ('default', 'pvmss', '#4f46e5', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));

INSERT OR IGNORE INTO vm_limits (
	cluster, max_sockets, max_cores, max_memory_mb, max_disk_per_vm_gb,
	max_network_cards, max_snapshots, max_vm_per_user, isolation_vlan_tag
) VALUES ('default', 4, 8, 16384, 500, 4, 5, -1, 0);
`

// SeedDemoCatalog writes the demo catalog fixture rows for the fake cluster source.
func (s *Store) SeedDemoCatalog(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, demoCatalogSQL); err != nil {
		return fmt.Errorf("seed demo catalog: %w", err)
	}

	return nil
}

const defaultClusterName = "default"

// SeedDemoAssignments lets the fake cluster's users sign in: their pools are theirs.
func (s *Store) SeedDemoAssignments(ctx context.Context) error {
	for _, cluster := range []string{defaultClusterName, "secondary"} {
		for pool, user := range map[string]string{"pool-alice": "alice@pve", "pool-bob": "bob@pve"} {
			if err := s.RegisterSSOPool(ctx, cluster, pool, user); err != nil {
				return fmt.Errorf("seed demo assignment: %w", err)
			}
		}
	}

	return nil
}

// demoClusterTestPattern is the seeded test history per demo cluster, oldest
// first; offline-demo always fails.
var demoClusterTestPattern = []string{"ok", "ok", "unreachable", "ok", "ok", "ok"}

// seedDemoClusterTests seeds a short history once for each fake cluster.
func (s *Store) seedDemoClusterTests(ctx context.Context) error {
	now := time.Now().UTC()

	for _, name := range []string{"default", "secondary", "offline-demo"} {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cluster_test_results WHERE cluster = ?`, name).Scan(&count); err != nil {
			return fmt.Errorf("count demo cluster tests: %w", err)
		}

		if count > 0 {
			continue
		}

		for i, status := range demoClusterTestPattern {
			test := ClusterTest{Cluster: name, Status: status, Version: "8.2.4", Actor: "admin", TestedAt: now.Add(time.Duration(i-len(demoClusterTestPattern)+1) * 6 * time.Hour)}
			if name == "offline-demo" || status != "ok" {
				test.Status, test.Version, test.Message = "unreachable", "", "connection refused"
			}

			duration := int64(120 + 37*i)

			test.DurationMs = &duration
			if err := s.RecordClusterTest(ctx, test); err != nil {
				return err
			}
		}
	}

	return nil
}
