package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// importableTables is the allowlist of instance-configuration tables an import may replace.
// Every live table must appear here or in excludedImportTables so a restore cannot silently drop it.
var importableTables = []string{
	"catalog_nodes",
	"catalog_storages",
	"catalog_bridges",
	"catalog_isos",
	"catalog_profiles",
	"catalog_tags",
	"vm_limits",
	"node_limits",
	"catalog_templates",
	"documentation_pages",
	"managed_pools",
	"pool_quota_overrides",
	"ip_ranges",
	"disabled_users",
	"audit_config",
	"recovery_dismissals",
}

// excludedImportTables records why each excluded table stays local.
var excludedImportTables = map[string]string{
	"schema_migrations":     "schema bookkeeping",
	"sessions":              "login sessions",
	"local_accounts":        "local administrator credentials; re-create them in the UI",
	"audit_log":             "history, not configuration",
	"quota_requests":        "per-user request history, not configuration",
	"clusters":              "holds Proxmox API token secrets; re-enter clusters by hand",
	"vm_leases":             "per-VM expiry runtime state; restored VMs come back without a lease",
	"vm_creations":          "progress of recent VM creations, not configuration",
	"sdn_ids":               "retired SDN identifiers are local to the cluster",
	"sdn_pending":           "in-flight operations and encrypted locks must remain local",
	"private_zones":         "live SDN configuration must be verified before enabling",
	"private_addresses":     "live addresses belong to local VMs",
	"private_networks":      "runtime pool ownership must not be overwritten on import",
	"ip_allocations":        "per-VM runtime state; addresses in use are read back from the cluster",
	"vm_snapshot_schedules": "per-VM runtime state keyed by cluster VMID; last_run_at is sweeper state",
	"onboarding_done":       "UI checklist bookkeeping; re-mark steps after a restore",
	"announcements":         "live notices; restoring an old one could block users",
	"maintenance_state":     "runtime state of the maintenance mode",
	"cluster_test_results":  "connection test history, not configuration",
	"notification_webhook":  "holds the webhook URL and signing secret; re-enter them in the UI",
	"email_preferences":     "personal addresses are specific to local accounts",
	"notification_smtp":     "holds SMTP credentials; re-enter them in the UI",
	"notification_outbox":   "delivery queue; importing it would send old notifications again",
	"cluster_incidents":     "runtime state of the cluster outage notifications",
}

// importTempPattern names staged upload copies next to the live database.
const importTempPattern = "pvmss-import-*.db"

// ImportableTables returns a copy of the import allowlist.
func ImportableTables() []string {
	out := make([]string, len(importableTables))
	copy(out, importableTables)

	return out
}

// TablePreview is one allowlisted table and its uploaded row count.
type TablePreview struct {
	Name     string `json:"name"`
	RowCount int    `json:"rowCount"`
}

// ImportPreview is the staged preview shown before confirmation, including ignored tables for transparency.
type ImportPreview struct {
	StagingToken  string
	ExpiresAt     time.Time
	Tables        []TablePreview
	IgnoredTables []string
}

// ImportResult lists the replaced tables and their row counts.
type ImportResult struct {
	Tables []TablePreview
}

var importableSet = func() map[string]bool {
	m := make(map[string]bool, len(importableTables))
	for _, t := range importableTables {
		m[t] = true
	}

	return m
}()

// ValidateImport stages a read-only SQLite upload preview without touching the live database; malformed uploads return ErrInvalidDatabase.
func (s *Store) ValidateImport(ctx context.Context, upload io.Reader) (ImportPreview, error) {
	// Write the upload to a temp file in the live DB's directory so the
	// staging entry's temp path shares a filesystem with the live database.
	livePath := s.dbPath()
	if livePath == "" {
		return ImportPreview{}, errors.New("import: database path is unknown")
	}

	dir := filepath.Dir(livePath)

	tmpFile, err := os.CreateTemp(dir, importTempPattern)
	if err != nil {
		return ImportPreview{}, fmt.Errorf("create import temp file: %w", err)
	}

	tmpPath := tmpFile.Name()
	// Staging takes ownership on success until confirmation or expiry.
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, upload); err != nil {
		return ImportPreview{}, fmt.Errorf("write upload: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		return ImportPreview{}, fmt.Errorf("close upload temp file: %w", err)
	}

	// Open the uploaded file read-only as a second, independent SQLite
	// connection - never merged into the live connection pool.
	uploadDB, err := sql.Open("sqlite", "file:"+tmpPath+"?mode=ro")
	if err != nil {
		return ImportPreview{}, fmt.Errorf("open upload: %w", err)
	}
	defer func() { _ = uploadDB.Close() }()

	// Probe: a non-SQLite file fails this lightweight integrity check.
	// integrity_check returns "ok" for a valid database; any error or
	// non-"ok" result means the upload is not a usable SQLite file.
	var integrityResult string
	if err := uploadDB.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrityResult); err != nil {
		return ImportPreview{}, ErrInvalidDatabase
	}

	if integrityResult != "ok" {
		return ImportPreview{}, ErrInvalidDatabase
	}

	tables, ignoredTables, err := classifyUploadTables(ctx, uploadDB)
	if err != nil {
		return ImportPreview{}, err
	}

	token := s.staging.Stage(tmpPath, ImportPreview{
		Tables:        tables,
		IgnoredTables: ignoredTables,
	})
	cleanup = false

	entry, err := s.staging.Lookup(token)
	if err != nil {
		return ImportPreview{}, err
	}

	return ImportPreview{
		StagingToken:  token,
		ExpiresAt:     entry.expiresAt,
		Tables:        tables,
		IgnoredTables: ignoredTables,
	}, nil
}

// classifyUploadTables splits sqlite_master tables into allowlisted row counts and ignored tables.
func classifyUploadTables(ctx context.Context, uploadDB *sql.DB) ([]TablePreview, []string, error) {
	rows, err := uploadDB.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return nil, nil, fmt.Errorf("list upload tables: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var presentTables []string

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, nil, fmt.Errorf("scan upload table: %w", err)
		}

		presentTables = append(presentTables, name)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate upload tables: %w", err)
	}

	if err := rows.Close(); err != nil {
		return nil, nil, fmt.Errorf("close upload tables: %w", err)
	}

	var (
		tables        []TablePreview
		ignoredTables []string
	)

	for _, name := range presentTables {
		if !importableSet[name] {
			ignoredTables = append(ignoredTables, name)
			continue
		}

		var rowCount int
		if err := uploadDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+name).Scan(&rowCount); err != nil {
			return nil, nil, fmt.Errorf("count %s: %w", name, err)
		}

		tables = append(tables, TablePreview{Name: name, RowCount: rowCount})
	}

	sort.Slice(tables, func(i, j int) bool { return tables[i].Name < tables[j].Name })
	sort.Strings(ignoredTables)

	return tables, ignoredTables, nil
}

// ConfirmImport atomically replaces previewed tables from a valid staging token, keeping the staged upload after failure for retry.
func (s *Store) ConfirmImport(ctx context.Context, token string) (ImportResult, error) {
	entry, err := s.staging.claim(token)
	if err != nil {
		return ImportResult{}, err
	}

	committed := false
	defer func() {
		if committed {
			_ = os.Remove(entry.TempPath)
		} else {
			s.staging.retry(token, entry)
		}
	}()

	// Open the staged file read-only for row copies.
	uploadDB, err := sql.Open("sqlite", "file:"+entry.TempPath+"?mode=ro")
	if err != nil {
		return ImportResult{}, fmt.Errorf("open staged file: %w", err)
	}
	defer func() { _ = uploadDB.Close() }()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ImportResult{}, fmt.Errorf("begin import transaction: %w", err)
	}

	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var applied []TablePreview

	for _, tp := range entry.Preview.Tables {
		if err := replaceTable(ctx, tx, uploadDB, tp.Name); err != nil {
			return ImportResult{}, fmt.Errorf("replace %s: %w", tp.Name, err)
		}

		applied = append(applied, tp)
	}

	if err := tx.Commit(); err != nil {
		return ImportResult{}, fmt.Errorf("commit import: %w", err)
	}

	committed = true

	return ImportResult{Tables: applied}, nil
}

// replaceTable deletes every row of `table` from the live DB (within tx) and
// re-inserts every row copied from the staged upload DB. Table and column
// names come from sqlite_master introspection, never user input.
//
// The insert column list is the intersection of the upload's columns with the
// live table's: a backup exported before a column was dropped still imports
// (the dropped column is ignored), and a live column absent from an older
// upload falls back to its schema default.
func replaceTable(ctx context.Context, tx *sql.Tx, uploadDB *sql.DB, table string) error {
	cols, err := tableColumns(ctx, uploadDB, table)
	if err != nil {
		return fmt.Errorf("introspect %s: %w", table, err)
	}

	liveCols, err := tableColumns(ctx, tx, table)
	if err != nil {
		return fmt.Errorf("introspect live %s: %w", table, err)
	}

	cols = intersectCols(cols, liveCols)

	if len(cols) == 0 {
		return fmt.Errorf("table %s has no columns", table)
	}

	//nolint:gosec // table name comes from sqlite_master, validated against importableTables
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
		return fmt.Errorf("delete from %s: %w", table, err)
	}

	return streamRowsIntoLive(ctx, tx, uploadDB, table, cols)
}

// streamRowsIntoLive expects an allowlisted table and columns shared by both schemas.
func streamRowsIntoLive(ctx context.Context, tx *sql.Tx, uploadDB *sql.DB, table string, cols []string) error {
	selectSQL, insertSQL := tableSelectInsertSQL(table, cols)

	rows, err := uploadDB.QueryContext(ctx, selectSQL)
	if err != nil {
		return fmt.Errorf("select %s from upload: %w", table, err)
	}

	defer func() { _ = rows.Close() }()

	// Allocate one scan destination per column. Using *any lets the driver
	// choose the right Go type per column (string, int64, []byte, etc.) and
	// pass it through to the insert unchanged.
	scanArgs := make([]any, len(cols))
	for i := range scanArgs {
		scanArgs[i] = new(any)
	}

	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return fmt.Errorf("scan %s: %w", table, err)
		}

		insertArgs, err := dereferenceScanArgs(table, scanArgs)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, insertSQL, insertArgs...); err != nil {
			return fmt.Errorf("insert into %s: %w", table, err)
		}
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate %s: %w", table, err)
	}

	return nil
}

func tableSelectInsertSQL(table string, cols []string) (selectSQL, insertSQL string) {
	placeholders := make([]string, len(cols))
	for i := range cols {
		placeholders[i] = "?"
	}

	selectSQL = fmt.Sprintf(`SELECT %s FROM %s`, strings.Join(quoteCols(cols), ", "), table)
	insertSQL = fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`,
		table,
		strings.Join(quoteCols(cols), ", "),
		strings.Join(placeholders, ", "),
	)

	return selectSQL, insertSQL
}

// dereferenceScanArgs converts scan destinations back into concrete values for the INSERT.
func dereferenceScanArgs(table string, scanArgs []any) ([]any, error) {
	insertArgs := make([]any, len(scanArgs))
	for i, v := range scanArgs {
		ptr, ok := v.(*any)
		if !ok {
			return nil, fmt.Errorf("scan %s: unexpected scan destination type %T", table, v)
		}

		insertArgs[i] = *ptr
	}

	return insertArgs, nil
}

func intersectCols(upload, live []string) []string {
	inLive := make(map[string]bool, len(live))
	for _, c := range live {
		inLive[c] = true
	}

	out := make([]string, 0, len(upload))

	for _, c := range upload {
		if inLive[c] {
			out = append(out, c)
		}
	}

	return out
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// tableColumns returns a validated table's column names in definition order.
func tableColumns(ctx context.Context, db queryer, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var cols []string

	for rows.Next() {
		var (
			cid       int
			name      string
			declType  string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &declType, &notNull, &dfltValue, &pk); err != nil {
			return nil, err
		}

		cols = append(cols, name)
	}

	return cols, rows.Err()
}

// quoteCols wraps each column name in double quotes for safe SQL emission.
// Column names come from PRAGMA table_info, never user input.
func quoteCols(cols []string) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
	}

	return out
}

// ErrInvalidDatabase reports an upload that is not a well-formed SQLite database.
var ErrInvalidDatabase = errors.New("uploaded file is not a valid SQLite database")
