// Package testfixture provides hermetic test fixtures shared across packages.
package testfixture

import (
	"context"
	"pvmss/server/internal/store"
	"testing"
)

// demoCatalogSQL leaves bridges and ISO images unapproved: tests need rejection paths.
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

// SeedDemoClusters registers the clusters the multi-cluster tests expect:
// "default", "secondary" and "offline-demo".
func SeedDemoClusters(tb testing.TB, st *store.Store) {
	tb.Helper()

	for _, row := range []store.ClusterRow{
		{Name: "default", DisplayName: "Demo Cluster Alpha", URL: "https://pve-a.example.com:8006/api2/json"},
		{Name: "secondary", DisplayName: "Demo Cluster Beta", URL: "https://pve-b.example.com:8006/api2/json"},
		{Name: "offline-demo", DisplayName: "Offline Demo", URL: "https://pve-c.invalid:8006/api2/json"},
	} {
		row.TokenID, row.TokenSecret = "pvmss@pve!service", "demo-service-secret"

		if err := st.CreateCluster(context.Background(), row); err != nil {
			tb.Fatalf("seed demo cluster: %v", err)
		}

		if err := st.SetClusterDisplayName(context.Background(), row.Name, row.DisplayName); err != nil {
			tb.Fatalf("seed demo cluster: %v", err)
		}
	}
}

// SeedDemoAssignments gives alice and bob the pool that carries their name, so
// that they can sign in.
func SeedDemoAssignments(tb testing.TB, st *store.Store) {
	tb.Helper()

	for _, cluster := range []string{"default", "secondary"} {
		for pool, user := range map[string]string{"pvmss-alice": "alice@pve", "pvmss-bob": "bob@pve"} {
			if err := st.RegisterSSOPool(context.Background(), cluster, pool, user); err != nil {
				tb.Fatalf("seed demo assignments: %v", err)
			}
		}
	}
}

// SeedDemoFixtures writes the demo catalog fixture rows (approved
// nodes/storages/profiles, vm_limits gabarit, pvmss tag)
// for cluster "default". A new database holds no such data; tests that
// exercise the admin catalog or create paths call this explicitly.
func SeedDemoFixtures(tb testing.TB, st *store.Store) {
	tb.Helper()

	if _, err := st.DB().ExecContext(context.Background(), demoCatalogSQL); err != nil {
		tb.Fatalf("seed demo fixtures: %v", err)
	}
}
