package store_test

import (
	"context"
	"database/sql"
	"pvmss/server/internal/store"
	"testing"
)

// TestCatalogTemplateDescription_RoundTrip covers the nullable description
// column added by schema v4: a stored pin reads back, and an empty pin is
// stored as NULL and reads back as "".
func TestCatalogTemplateDescription_RoundTrip(t *testing.T) {
	t.Parallel()

	st := openClusterStore(t)
	ctx := context.Background()

	const vmid = 9100

	base := store.TemplateValues{Node: catalogTestNode, Name: "tmpl", DiskStorage: "local-lvm", DiskSizeGB: 8, DiskBus: "scsi"}
	if err := st.InsertTemplate(ctx, catalogTestCluster, vmid, base, true); err != nil {
		t.Fatalf("InsertTemplate: %v", err)
	}

	pinned := base
	pinned.Description = "pinned by admin"

	if err := st.UpdateTemplate(ctx, catalogTestCluster, vmid, pinned); err != nil {
		t.Fatalf("UpdateTemplate pinned: %v", err)
	}

	rows, err := st.CatalogTemplatesEnabled(ctx, catalogTestCluster)
	if err != nil {
		t.Fatalf("CatalogTemplatesEnabled: %v", err)
	}

	if len(rows) != 1 || rows[0].Description != "pinned by admin" {
		t.Fatalf("after pin rows = %+v, want description %q", rows, "pinned by admin")
	}

	cleared := base
	cleared.Description = ""

	if err := st.UpdateTemplate(ctx, catalogTestCluster, vmid, cleared); err != nil {
		t.Fatalf("UpdateTemplate cleared: %v", err)
	}

	rows, err = st.CatalogTemplatesEnabled(ctx, catalogTestCluster)
	if err != nil {
		t.Fatalf("CatalogTemplatesEnabled: %v", err)
	}

	if len(rows) != 1 || rows[0].Description != "" {
		t.Fatalf("after clear rows = %+v, want empty description", rows)
	}
}

// TestMigrationV4_UpgradesV3Database - an existing v3 database keeps its
// approved template rows through the v4 migration, which adds the nullable
// description column (NULL on every pre-existing row), and a re-run is a no-op.
//
//nolint:paralleltest // serial: shared database fixture
func TestMigrationV4_UpgradesV3Database(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	if err := store.RunMigrations(ctx, db, store.Migrations[:3]); err != nil {
		t.Fatalf("RunMigrations v1-v3: %v", err)
	}

	if _, err := db.ExecContext(ctx,
		`INSERT INTO catalog_templates (cluster, node, vmid, name) VALUES ('default', 'pve-node-01', 9000, 'legacy')`); err != nil {
		t.Fatalf("insert v3 row: %v", err)
	}

	for range 2 {
		if err := store.RunMigrations(ctx, db, store.Migrations); err != nil {
			t.Fatalf("RunMigrations to v4: %v", err)
		}
	}

	var (
		name string
		desc sql.NullString
	)

	if err := db.QueryRowContext(ctx,
		`SELECT name, description FROM catalog_templates WHERE vmid = 9000`).Scan(&name, &desc); err != nil {
		t.Fatalf("select upgraded row: %v", err)
	}

	if name != "legacy" || desc.Valid {
		t.Fatalf("upgraded row = name %q description %+v, want legacy with NULL description", name, desc)
	}
}

// TestMigrationV6_UpgradesV5Database - existing template approvals gain a
// one-disk fallback count through schema v6. One is the safe fallback because
// an approvable template always has at least its primary disk.
//
//nolint:paralleltest // serial: shared database fixture
func TestMigrationV6_UpgradesV5Database(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	if err := store.RunMigrations(ctx, db, store.Migrations[:5]); err != nil {
		t.Fatalf("RunMigrations v1-v5: %v", err)
	}

	if _, err := db.ExecContext(ctx,
		`INSERT INTO catalog_templates (cluster, node, vmid, name) VALUES ('default', 'pve-node-01', 9000, 'legacy')`); err != nil {
		t.Fatalf("insert v5 row: %v", err)
	}

	for range 2 {
		if err := store.RunMigrations(ctx, db, store.Migrations); err != nil {
			t.Fatalf("RunMigrations to v6: %v", err)
		}
	}

	var diskCount int
	if err := db.QueryRowContext(ctx,
		`SELECT disk_count FROM catalog_templates WHERE vmid = 9000`).Scan(&diskCount); err != nil {
		t.Fatalf("select upgraded row: %v", err)
	}

	if diskCount != 1 {
		t.Fatalf("disk_count = %d, want the one-disk fallback", diskCount)
	}
}
