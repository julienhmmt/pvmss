package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"pvmss/server/internal/store"
	"testing"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	return db
}

var baselineTables = []string{
	"sessions",
	"disabled_users",
	"local_accounts",
	"audit_log",
	"clusters",
	"sdn_ids", "sdn_pending", "private_zones", "private_networks", "private_addresses", "ip_ranges",
	"ip_allocations",
	"vm_creations",
	"catalog_nodes",
	"catalog_storages",
	"catalog_bridges",
	"catalog_isos",
	"catalog_templates",
	"catalog_profiles",
	"catalog_tags",
	"documentation_pages",
	"managed_pools",
	"vm_limits",
	"node_limits",
	"audit_config",
	"quota_requests",
	"vm_leases",
	"vm_snapshot_schedules",
	"pool_quota_overrides",
	"onboarding_done",
	"recovery_dismissals",
	"cluster_test_results",
	"notification_webhook",
	"notification_smtp",
	"email_preferences",
	"notification_outbox",
	"cluster_incidents",
}

//nolint:paralleltest // serial: shared database fixture
func TestInitializeSchema_CreatesFinalSchema(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	if err := store.InitializeSchema(ctx, db); err != nil {
		t.Fatalf("InitializeSchema: %v", err)
	}

	var ledger bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name = 'schema_migrations')`).Scan(&ledger); err != nil {
		t.Fatal(err)
	}

	if ledger {
		t.Fatal("fresh database contains a migration ledger")
	}

	if got := schemaVersion(ctx, t, db); got != 15 {
		t.Fatalf("fresh user_version = %d, want 15", got)
	}

	for _, table := range baselineTables {
		var name string

		err := db.QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("table %q missing from baseline schema: %v", table, err)
		}
	}

	// The baseline carries no demo data: only the structural audit_config
	// singleton is seeded. vm_limits and catalog_tags rows arrive at runtime
	// (CreateCluster, catalog.ListTags).
	for table, want := range map[string]int{
		"catalog_nodes": 0,
		"vm_limits":     0,
		"catalog_tags":  0,
		"audit_config":  1,
	} {
		var got int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}

		if got != want {
			t.Errorf("%s rows = %d, want %d", table, got, want)
		}
	}
}

func TestInitializeSchema_ReopenPreservesTemplateDefaults(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	ctx := t.Context()

	if err := store.InitializeSchema(ctx, db); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO catalog_templates (cluster, node, vmid) VALUES ('default', 'node', 9000)`); err != nil {
		t.Fatal(err)
	}

	if err := store.InitializeSchema(ctx, db); err != nil {
		t.Fatal(err)
	}

	var (
		count       int
		description sql.NullString
	)

	if err := db.QueryRowContext(ctx, `SELECT disk_count, description FROM catalog_templates WHERE vmid = 9000`).Scan(&count, &description); err != nil {
		t.Fatal(err)
	}

	if count != 1 || description.Valid {
		t.Fatalf("want one disk and NULL description, got %d and %+v", count, description)
	}
}
