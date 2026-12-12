package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"pvmss/server/internal/config"
	"pvmss/server/internal/store"
	"pvmss/server/internal/testfixture"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func newExportStore(t *testing.T) *store.Store {
	t.Helper()
	cfg := config.Configuration{
		Port:      50001,
		DBPath:    filepath.Join(t.TempDir(), "export.db"),
		LogLevel:  testStoreLogLevel,
		LogFormat: testStoreLogFormat,
		LogOutput: testStoreLogOutput,
	}

	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	testfixture.SeedDemoFixtures(t, st)

	ctx := context.Background()
	if err := st.RecordAction(ctx, "alice@pve", "default", 101, "start"); err != nil {
		t.Fatalf("RecordAction: %v", err)
	}

	if err := st.RecordAction(ctx, "bob@pve", "default", 102, "stop"); err != nil {
		t.Fatalf("RecordAction: %v", err)
	}

	return st
}

// TestExportDatabase_ProducesValidSnapshotWithSameRowCount verifies the snapshot reopens with live row counts.
//
//nolint:paralleltest // serial: shared database fixture
func TestExportDatabase_ProducesValidSnapshotWithSameRowCount(t *testing.T) {
	st := newExportStore(t)
	ctx := context.Background()

	var buf bytes.Buffer
	if err := st.ExportDatabase(ctx, &buf); err != nil {
		t.Fatalf("ExportDatabase: %v", err)
	}

	if buf.Len() == 0 {
		t.Fatal("export produced an empty file")
	}

	exportedPath := filepath.Join(t.TempDir(), "exported.db")
	if err := writeFile(exportedPath, buf.Bytes()); err != nil {
		t.Fatalf("write exported file: %v", err)
	}

	exportedDB, err := sql.Open("sqlite", "file:"+exportedPath+"?mode=ro")
	if err != nil {
		t.Fatalf("open exported: %v", err)
	}
	defer func() { _ = exportedDB.Close() }()

	var exportedAuditCount int
	if err := exportedDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&exportedAuditCount); err != nil {
		t.Fatalf("count exported audit_log: %v", err)
	}

	if exportedAuditCount != 2 {
		t.Errorf("exported audit_log rows = %d, want 2", exportedAuditCount)
	}

	var nodeCount int
	if err := exportedDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM catalog_nodes`).Scan(&nodeCount); err != nil {
		t.Errorf("count exported catalog_nodes: %v", err)
	} else if nodeCount == 0 {
		t.Error("exported catalog_nodes is empty - seed data missing from snapshot")
	}
}

// TestExportDatabase_DoesNotBlockConcurrentWrite verifies VACUUM INTO leaves the live database writable.
//
//nolint:paralleltest // serial: shared database fixture
func TestExportDatabase_DoesNotBlockConcurrentWrite(t *testing.T) {
	st := newExportStore(t)
	ctx := context.Background()

	var buf bytes.Buffer
	if err := st.ExportDatabase(ctx, &buf); err != nil {
		t.Fatalf("ExportDatabase: %v", err)
	}

	if err := st.RecordAction(ctx, "carol@pve", "default", 103, "reboot"); err != nil {
		t.Fatalf("post-export write failed: %v", err)
	}

	rows, err := st.QueryAudit(ctx)
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}

	if len(rows) != 3 {
		t.Errorf("live audit rows after export = %d, want 3", len(rows))
	}
}

// TestExportDatabase_SnapshotIsConsistent verifies later writes do not leak into the snapshot.
//
//nolint:paralleltest // serial: shared database fixture
func TestExportDatabase_SnapshotIsConsistent(t *testing.T) {
	st := newExportStore(t)
	ctx := context.Background()

	var buf bytes.Buffer
	if err := st.ExportDatabase(ctx, &buf); err != nil {
		t.Fatalf("ExportDatabase: %v", err)
	}

	if err := st.RecordAction(ctx, "dave@pve", "default", 104, "delete"); err != nil {
		t.Fatalf("post-export write: %v", err)
	}

	exportedPath := filepath.Join(t.TempDir(), "consistent.db")
	if err := writeFile(exportedPath, buf.Bytes()); err != nil {
		t.Fatalf("write exported file: %v", err)
	}

	exportedDB, err := sql.Open("sqlite", "file:"+exportedPath+"?mode=ro")
	if err != nil {
		t.Fatalf("open exported: %v", err)
	}

	defer func() { _ = exportedDB.Close() }()

	var count int
	if err := exportedDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}

	if count != 2 {
		t.Errorf("exported snapshot has %d rows, want 2 (post-export write leaked in)", count)
	}
}

func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}

// TestExportPreview_ReportsImportableTables verifies one preview row per importable table.
//
//nolint:paralleltest // serial: shared database fixture
func TestExportPreview_ReportsImportableTables(t *testing.T) {
	st, err := store.Open(config.Configuration{
		DBPath:        filepath.Join(t.TempDir(), "preview.db"),
		SessionSecret: clusterTestSecret,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	if err := st.SetNodeEnabled(ctx, testStoreCluster, "node-1", true); err != nil {
		t.Fatalf("SetNodeEnabled: %v", err)
	}

	preview, err := st.ExportPreview(ctx)
	if err != nil {
		t.Fatalf("ExportPreview: %v", err)
	}

	want := store.ImportableTables()
	if len(preview) != len(want) {
		t.Fatalf("tables = %d, want %d (the whole importable set)", len(preview), len(want))
	}

	byName := make(map[string]int, len(preview))
	for _, entry := range preview {
		byName[entry.Name] = entry.RowCount
	}

	for _, name := range want {
		if _, ok := byName[name]; !ok {
			t.Errorf("preview missing importable table %q", name)
		}
	}

	if byName["catalog_nodes"] != 1 {
		t.Errorf("catalog_nodes count = %d, want 1", byName["catalog_nodes"])
	}
}

// TestExportTables_ListsEveryUserTable verifies user tables are listed and SQLite internals excluded.
//
//nolint:paralleltest // serial: shared database fixture
func TestExportTables_ListsEveryUserTable(t *testing.T) {
	st := newExportStore(t)

	tables, err := st.ExportTables(context.Background())
	if err != nil {
		t.Fatalf("ExportTables: %v", err)
	}

	byName := make(map[string]bool, len(tables))
	for _, entry := range tables {
		if strings.HasPrefix(entry.Name, "sqlite_") {
			t.Errorf("internal table %q must not be listed", entry.Name)
		}

		byName[entry.Name] = true
	}

	for _, want := range []string{"local_accounts", "clusters", "sessions", tblCatalogNodes} {
		if !byName[want] {
			t.Errorf("ExportTables missing %q", want)
		}
	}
}
