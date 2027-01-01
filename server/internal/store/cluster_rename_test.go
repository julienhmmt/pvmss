//nolint:wsl_v5 // SQLite fixtures keep seeds and assertions adjacent
package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"pvmss/server/internal/store"
	"slices"
	"testing"
)

// Table names that already appear as literals in other store tests must come
// from constants here or goconst counts the package over its limit.
const (
	tableManagedPools = "managed_pools"
	tableVMLimits     = "vm_limits"
	renameSrcCluster  = "rename-src"
)

// clusterScopedSeeds omits vm_limits because CreateCluster seeds it.
var clusterScopedSeeds = map[string]string{
	"disabled_users":        `INSERT INTO disabled_users (cluster, username, disabled_by, disabled_at) VALUES (?, 'alice@pve', 'admin', '2026-01-01T00:00:00Z')`,
	"recovery_dismissals":   `INSERT INTO recovery_dismissals (cluster, kind, item, dismissed_by, dismissed_at) VALUES (?, 'pool', 'team-a', 'admin', '2026-01-01T00:00:00Z')`,
	"sessions":              `INSERT INTO sessions (token_hash, username, is_admin, expires_at, created_at, cluster) VALUES (x'01', 'alice@pve', 0, '2030-01-01T00:00:00Z', '2026-01-01T00:00:00Z', ?)`,
	"audit_log":             `INSERT INTO audit_log (actor, cluster, action, timestamp) VALUES ('alice@pve', ?, 'vm.start', '2026-01-01T00:00:00Z')`,
	"catalog_nodes":         `INSERT INTO catalog_nodes (cluster, name) VALUES (?, 'node-a')`,
	"catalog_storages":      `INSERT INTO catalog_storages (cluster, name, node) VALUES (?, 'local-lvm', 'node-a')`,
	"catalog_bridges":       `INSERT INTO catalog_bridges (cluster, node, name) VALUES (?, 'node-a', 'vmbr0')`,
	"catalog_isos":          `INSERT INTO catalog_isos (cluster, node, storage, file) VALUES (?, 'node-a', 'local', 'debian.iso')`,
	"catalog_templates":     `INSERT INTO catalog_templates (cluster, node, vmid) VALUES (?, 'node-a', 9000)`,
	"catalog_profiles":      `INSERT INTO catalog_profiles (cluster, id, label, cpu_cores, memory_mb, disk_gb, bus) VALUES (?, 'small', 'Small', 1, 512, 8, 'scsi')`,
	"catalog_tags":          `INSERT INTO catalog_tags (cluster, name, color, created_at) VALUES (?, 'env', '#aabbcc', '2026-01-01T00:00:00Z')`,
	"email_preferences":     `INSERT INTO email_preferences (cluster,pool,username,address,quota,snapshot) VALUES (?, 'team-a', 'alice@pve', '', 1, 0)`,
	tableManagedPools:       `INSERT INTO managed_pools (cluster, name, created_at) VALUES (?, 'team-a', '2026-01-01T00:00:00Z')`,
	"node_limits":           `INSERT INTO node_limits (cluster, node, max_vms, max_vcpus, max_ram_gb, max_disk_gb) VALUES (?, 'node-a', 10, 8, 64, 500)`,
	"quota_requests":        `INSERT INTO quota_requests (requester, cluster, pool, current_quota, requested_quota, reason, status, created_at) VALUES ('alice@pve', ?, 'team-a', 1, 3, 'need more', 'pending', '2026-01-01T00:00:00Z')`,
	"vm_leases":             `INSERT INTO vm_leases (cluster, vmid, expires_at) VALUES (?, 100, '2030-01-01T00:00:00Z')`,
	"vm_snapshot_schedules": `INSERT INTO vm_snapshot_schedules (cluster, vmid, frequency, retain) VALUES (?, 100, 'daily', 2)`,
	"cluster_test_results":  `INSERT INTO cluster_test_results (cluster, tested_at, status) VALUES (?, '2026-01-01T00:00:00Z', 'ok')`,
	"cluster_incidents":     `INSERT INTO cluster_incidents (cluster, since) VALUES (?, '2026-01-01T00:00:00Z')`,
	"pool_quota_overrides":  `INSERT INTO pool_quota_overrides (cluster, pool, max_vms, updated_by, updated_at) VALUES (?, 'team-a', 5, 'admin', '2026-01-01T00:00:00Z')`,
	"private_addresses":     `INSERT INTO private_addresses(cluster,vnet,vmid,host) VALUES (?,'priv0001',100,1)`,
	"private_networks":      `INSERT INTO private_networks(cluster,vnet) VALUES (?,'priv0001')`,
	"sdn_ids":               `INSERT INTO sdn_ids(cluster,vnet,marker) VALUES (?,'testnet','marker')`,
	"sdn_pending":           `INSERT INTO sdn_pending(cluster,vnet,pool,name,subnet,removing) VALUES (?,'testnet','pool','lab','10.77.0.0/24',0)`,
	"private_zones":         `INSERT INTO private_zones(cluster,zone,node,enabled) VALUES (?,'private','node1',1)`,
	"ip_ranges":             `INSERT INTO ip_ranges (cluster, bridge, first_ip, last_ip, prefix) VALUES (?, 'vmbr0', '10.0.0.10', '10.0.0.20', 24)`,
	"vm_creations":          `INSERT INTO vm_creations (actor, cluster, vmid, name, upid, kind, status, created_at) VALUES ('alice@pve', ?, 100, 'web', 'UPID', 'vm_create', 'done', '2026-01-01T00:00:00Z')`,
	"ip_allocations":        `INSERT INTO ip_allocations (cluster, bridge, vlan, address, vmid, allocated_at) VALUES (?, 'vmbr0', 0, '10.0.0.10', 100, '2026-01-01T00:00:00Z')`,
}

func createTestCluster(t *testing.T, st *store.Store, name string) {
	t.Helper()
	row := store.ClusterRow{Name: name, URL: "https://" + name + ".invalid/api2/json", TokenID: testClusterTokenID, TokenSecret: testClusterTokenSecret}
	if err := st.CreateCluster(context.Background(), row); err != nil {
		t.Fatalf("CreateCluster(%q): %v", name, err)
	}
}

func countClusterRows(t *testing.T, st *store.Store, table, clusterName string) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRowContext(context.Background(), fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE cluster = ?`, table), clusterName).Scan(&count); err != nil {
		t.Fatalf("count %s rows for %q: %v", table, clusterName, err)
	}
	return count
}

func seedClusterScopedRows(t *testing.T, st *store.Store, clusterName string) {
	t.Helper()
	for _, table := range store.ClusterScopedTables() {
		if table == tableVMLimits {
			// CreateCluster seeds the policy row; assert it is really there.
			if got := countClusterRows(t, st, table, clusterName); got != 1 {
				t.Fatalf("%s: seeded rows under %q = %d, want 1", table, clusterName, got)
			}
			continue
		}
		statement, ok := clusterScopedSeeds[table]
		if !ok {
			t.Fatalf("no seed statement for cluster-keyed table %s", table)
		}
		if _, err := st.DB().ExecContext(context.Background(), statement, clusterName); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}
}

func assertClusterRowsMoved(t *testing.T, st *store.Store, oldName, newName string) {
	t.Helper()
	for _, table := range store.ClusterScopedTables() {
		t.Run(table, func(t *testing.T) {
			if got := countClusterRows(t, st, table, oldName); got != 0 {
				t.Errorf("%s: rows under %q = %d, want 0", table, oldName, got)
			}
			if got := countClusterRows(t, st, table, newName); got != 1 {
				t.Errorf("%s: rows under %q = %d, want 1", table, newName, got)
			}
		})
	}
}

//nolint:paralleltest // serial: shared database fixture
func TestRenameCluster_CoversClusterColumns(t *testing.T) {
	st := openClusterStore(t)
	rows, err := st.DB().QueryContext(t.Context(), `
		SELECT m.name FROM sqlite_master AS m
		JOIN pragma_table_info(m.name) AS c
		WHERE m.type = 'table' AND c.name = 'cluster'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	tables := store.ClusterScopedTables()
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(tables, table) {
			t.Errorf("RenameCluster omits table %s", table)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// TestRenameCluster_MovesEveryClusterKeyedRow verifies every cluster-keyed table moves in one rename transaction.
//
//nolint:paralleltest // serial: shared database fixture
func TestRenameCluster_MovesEveryClusterKeyedRow(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()
	const oldName, newName = "rename-old", "rename-new"
	createTestCluster(t, st, oldName)
	seedClusterScopedRows(t, st, oldName)

	if err := st.RenameCluster(ctx, oldName, newName); err != nil {
		t.Fatalf("RenameCluster: %v", err)
	}

	if _, err := st.GetCluster(ctx, oldName); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetCluster(%q) = %v, want sql.ErrNoRows", oldName, err)
	}
	renamed, err := st.GetCluster(ctx, newName)
	if err != nil {
		t.Fatalf("GetCluster(%q): %v", newName, err)
	}
	if renamed.TokenSecret != testClusterTokenSecret {
		t.Fatalf("renamed TokenSecret = %q, want %q", renamed.TokenSecret, testClusterTokenSecret)
	}

	assertClusterRowsMoved(t, st, oldName, newName)
}

// TestRenameCluster_AuditHistoryFollowsNewID verifies audit history moves to the renamed cluster.
//
//nolint:paralleltest // serial: shared database fixture
func TestRenameCluster_AuditHistoryFollowsNewID(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()
	const oldName, newName = "audit-old", "audit-new"
	createTestCluster(t, st, oldName)

	st.RecordAction(ctx, "alice@pve", oldName, 100, "vm.start")
	if err := st.RenameCluster(ctx, oldName, newName); err != nil {
		t.Fatalf("RenameCluster: %v", err)
	}

	page, err := st.ListAuditLog(ctx, store.AuditFilter{Cluster: newName, Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("ListAuditLog(%q): %v", newName, err)
	}
	if page.Total != 1 {
		t.Fatalf("audit rows under %q = %d, want 1", newName, page.Total)
	}
	if page.Items[0].Cluster != newName {
		t.Fatalf("audit row cluster = %q, want %q", page.Items[0].Cluster, newName)
	}
	page, err = st.ListAuditLog(ctx, store.AuditFilter{Cluster: oldName, Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("ListAuditLog(%q): %v", oldName, err)
	}
	if page.Total != 0 {
		t.Fatalf("audit rows under %q = %d, want 0", oldName, page.Total)
	}
}

// TestRenameCluster_Errors verifies validation, not-found, and collision branches.
//
//nolint:paralleltest // serial: shared database fixture
func TestRenameCluster_Errors(t *testing.T) {
	st := openClusterStore(t)
	ctx := context.Background()
	createTestCluster(t, st, renameSrcCluster)
	createTestCluster(t, st, "rename-taken")
	createTestCluster(t, st, "rename-ghost")
	if err := st.SoftDeleteCluster(ctx, "rename-ghost"); err != nil {
		t.Fatalf("SoftDeleteCluster: %v", err)
	}
	createTestCluster(t, st, "rename-orphan-src")
	// Same-keyed rows under source and a target that is not a clusters row:
	// renaming must trip the (cluster, name) uniqueness constraint.
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO catalog_nodes (cluster, name) VALUES ('rename-orphan-src', 'node-a'), ('rename-orphan-dst', 'node-a')`); err != nil {
		t.Fatalf("seed orphan collision: %v", err)
	}

	tests := []struct {
		name    string
		oldName string
		newName string
		wantErr error
	}{
		{"same name", renameSrcCluster, renameSrcCluster, store.ErrInvalidClusterName},
		{"invalid name", renameSrcCluster, "Not_Valid", store.ErrInvalidClusterName},
		{"empty name", renameSrcCluster, "", store.ErrInvalidClusterName},
		{"missing source", "no-such-cluster", "rename-x", sql.ErrNoRows},
		{"soft-deleted source", "rename-ghost", "rename-y", sql.ErrNoRows},
		{"active target", renameSrcCluster, "rename-taken", store.ErrDuplicateCluster},
		{"soft-deleted target", renameSrcCluster, "rename-ghost", store.ErrDuplicateCluster},
		{"orphan rows under target", "rename-orphan-src", "rename-orphan-dst", store.ErrDuplicateCluster},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			if err := st.RenameCluster(ctx, testCase.oldName, testCase.newName); !errors.Is(err, testCase.wantErr) {
				t.Fatalf("RenameCluster(%q, %q) = %v, want %v", testCase.oldName, testCase.newName, err, testCase.wantErr)
			}
		})
	}

	if _, err := st.GetCluster(ctx, renameSrcCluster); err != nil {
		t.Fatalf("source cluster after failed renames: %v", err)
	}
	if got := countClusterRows(t, st, "catalog_nodes", "rename-orphan-src"); got != 1 {
		t.Fatalf("catalog_nodes under rename-orphan-src = %d, want 1 (rollback)", got)
	}
}
