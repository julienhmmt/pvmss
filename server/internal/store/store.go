package store

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
)

// Store is a SQLite-backed persistence handle.
type Store struct {
	privateWrites sync.Mutex
	db            *sql.DB
	staging       *ImportStaging
	encryptionKey []byte
	logger        *slog.Logger
}

// SetLogger injects the logger used for store-level diagnostics. Call it once
// during wiring, before the store is shared; unset, the slog default is used.
func (s *Store) SetLogger(l *slog.Logger) { s.logger = l }

func (s *Store) log() *slog.Logger {
	if s.logger == nil {
		return slog.Default()
	}

	return s.logger
}

// NewFromDB wraps an already-open database for tests that initialize the schema themselves; production code uses Open.
func NewFromDB(db *sql.DB) *Store {
	return &Store{db: db, staging: NewImportStaging()}
}

// NewFromDBWithSecret wraps an open database and derives the cluster-token
// encryption key from the supplied session secret.
func NewFromDBWithSecret(db *sql.DB, sessionSecret string) (*Store, error) {
	key, err := deriveEncryptionKey(sessionSecret)
	if err != nil {
		return nil, err
	}

	return &Store{db: db, staging: NewImportStaging(), encryptionKey: key}, nil
}

// Ping verifies the database connection is alive.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Close releases the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// Staging returns the import-preview staging map, exposed for import tests.
func (s *Store) Staging() *ImportStaging {
	if s.staging == nil {
		s.staging = NewImportStaging()
	}

	return s.staging
}

// DB returns the underlying database handle for tests only; production callers must use dedicated Store methods.
func (s *Store) DB() *sql.DB {
	return s.db
}
