//nolint:wsl_v5 // startup persistence setup keeps key and seed handling adjacent
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"pvmss/server/internal/config"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"
)

// Open opens the SQLite database, enables WAL mode, and initializes a fresh database.
func Open(cfg config.Configuration) (*Store, error) {
	if cfg.DBPath == "" {
		return nil, errors.New("DBPath is required")
	}

	dir := filepath.Dir(cfg.DBPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create database directory %q: %w", dir, err)
	}

	removeStaleImports(dir)

	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)", cfg.DBPath)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %q: %w", cfg.DBPath, err)
	}

	// SQLite is a single-file database. A single connection serializes writers
	// while WAL mode allows concurrent readers, which is sufficient for this
	// application and avoids "database is locked" errors under load.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	ctx := context.Background()

	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode=WAL`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("set wal mode: %w", err)
	}

	if err := InitializeSchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize schema: %w", err)
	}

	st := &Store{db: db, staging: NewImportStaging()}
	if cfg.SessionSecret == "" {
		return st, nil
	}

	key, err := deriveEncryptionKey(cfg.SessionSecret)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	st.encryptionKey = key

	// The registry builds clients from cluster rows only, so the optional
	// PROXMOX_* variables seed the first one.
	if err := st.ensureEnvCluster(ctx, cfg.ProxmoxURL, cfg.ProxmoxAPITokenName, cfg.ProxmoxAPITokenValue); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("seed cluster from environment: %w", err)
	}

	return st, nil
}
