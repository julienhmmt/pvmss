package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"pvmss/server/internal/store"
	"testing"

	_ "modernc.org/sqlite"
)

// A 1.0.0 database has the application ID, user_version 0 and no grant columns.
func TestInitializeSchema_UpgradesA100Database(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if err := store.InitializeSchema(ctx, db); err != nil {
		t.Fatalf("create: %v", err)
	}

	for _, statement := range []string{
		"ALTER TABLE clusters DROP COLUMN realm_policy",
		"ALTER TABLE managed_pools DROP COLUMN approved_generation",
		"ALTER TABLE clusters DROP COLUMN require_totp",
		"ALTER TABLE local_accounts DROP COLUMN role",
		"ALTER TABLE quota_requests DROP COLUMN granted_quota",
		"ALTER TABLE quota_requests DROP COLUMN admin_comment",
		"PRAGMA user_version = 0",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	// Twice: the upgrade must be a no-op the second time.
	for range 2 {
		if err := store.InitializeSchema(ctx, db); err != nil {
			t.Fatalf("upgrade: %v", err)
		}
	}

	if _, err := db.ExecContext(ctx, "SELECT granted_quota, admin_comment FROM quota_requests"); err != nil {
		t.Fatalf("columns after upgrade: %v", err)
	}
}
