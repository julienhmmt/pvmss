package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExportDatabase streams a compacted VACUUM INTO snapshot of the live SQLite database to w.
// The temp snapshot lives beside the database so VACUUM INTO stays on one filesystem, and it is removed on every path.
func (s *Store) ExportDatabase(ctx context.Context, w io.Writer) error {
	livePath := s.dbPath()
	if livePath == "" {
		return errors.New("export: database path is unknown")
	}

	dir := filepath.Dir(livePath)

	tmpFile, err := os.CreateTemp(dir, "pvmss-export-*.db")
	if err != nil {
		return fmt.Errorf("create export temp file: %w", err)
	}

	tmpPath := tmpFile.Name()
	// VACUUM INTO needs the path, not an open handle.
	_ = tmpFile.Close()

	defer func() { _ = os.Remove(tmpPath) }()

	// Pass the path as a parameter so the driver handles quoting/escaping.
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, tmpPath); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}

	//nolint:gosec // tmpPath is a CreateTemp result, not user input
	file, err := os.Open(tmpPath)
	if err != nil {
		return fmt.Errorf("open exported snapshot: %w", err)
	}
	defer func() { _ = file.Close() }()

	if _, err := io.Copy(w, file); err != nil {
		return fmt.Errorf("stream exported snapshot: %w", err)
	}

	return nil
}

// ExportPreview returns row counts for the import-allowlisted tables.
func (s *Store) ExportPreview(ctx context.Context) ([]TablePreview, error) {
	tables := ImportableTables()
	out := make([]TablePreview, 0, len(tables))

	for _, name := range tables {
		var rowCount int

		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+name).Scan(&rowCount); err != nil {
			return nil, fmt.Errorf("count %s: %w", name, err)
		}

		out = append(out, TablePreview{Name: name, RowCount: rowCount})
	}

	return out, nil
}

// ExportTables returns every user table and row count in the full snapshot, including credential tables.
func (s *Store) ExportTables(ctx context.Context) ([]TablePreview, error) {
	names, err := s.userTableNames(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]TablePreview, 0, len(names))

	for _, name := range names {
		var rowCount int

		query := "SELECT COUNT(*) FROM \"" + strings.ReplaceAll(name, `"`, `""`) + "\""
		if err := s.db.QueryRowContext(ctx, query).Scan(&rowCount); err != nil {
			return nil, fmt.Errorf("count %s: %w", name, err)
		}

		out = append(out, TablePreview{Name: name, RowCount: rowCount})
	}

	return out, nil
}

// userTableNames lists the non-internal tables of the live database, sorted.
func (s *Store) userTableNames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var names []string

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan table name: %w", err)
		}

		names = append(names, name)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tables: %w", err)
	}

	return names, nil
}

// dbPath returns the on-disk path of the live database, or empty if it cannot
// be determined. Resolved via PRAGMA database_list - SQLite knows its own
// file path. For an in-memory or non-file DSN, "main" carries an empty file
// and export returns an error before reaching the VACUUM INTO call.
func (s *Store) dbPath() string {
	rows, err := s.db.QueryContext(context.Background(), `PRAGMA database_list`)
	if err != nil {
		return ""
	}
	defer func() { _ = rows.Close() }()

	var path string

	for rows.Next() {
		var (
			seq  int
			name string
			file string
		)
		if err := rows.Scan(&seq, &name, &file); err != nil {
			return ""
		}

		if name == "main" && file != "" {
			path = file
		}
	}

	if err := rows.Err(); err != nil {
		return ""
	}

	return path
}
