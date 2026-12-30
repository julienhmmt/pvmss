package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

const roleAdmin = "admin"

// schemaVersion reads PRAGMA user_version.
func schemaVersion(ctx context.Context, t *testing.T, db *sql.DB) int {
	t.Helper()

	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}

	return version
}

// openRelease returns a database as the given release created it, from the
// schema dumped at its git tag (testdata).
func openRelease(ctx context.Context, t *testing.T, release string) *sql.DB {
	t.Helper()

	script, err := os.ReadFile(filepath.Join("testdata", "schema_v"+release+".sql")) //nolint:gosec // fixed test fixtures
	if err != nil {
		t.Fatal(err)
	}

	db := openTestDB(t)
	if _, err := db.ExecContext(ctx, string(script)); err != nil {
		t.Fatalf("load %s: %v", release, err)
	}

	return db
}

// describeSchema lists every column, index and trigger. Column order is left
// out: an upgraded table gets its new columns at the end.
func describeSchema(ctx context.Context, t *testing.T, db *sql.DB) []string {
	t.Helper()

	rows, err := db.QueryContext(ctx, `
		SELECT m.name || '.' || c.name || ' ' || c.type || ' notnull=' || c."notnull" || ' default=' || COALESCE(c.dflt_value, '') || ' pk=' || c.pk
		FROM sqlite_schema m, pragma_table_info(m.name) c WHERE m.type = 'table'
		UNION ALL
		SELECT type || ' ' || name || ' on ' || tbl_name FROM sqlite_schema WHERE type IN ('index', 'trigger')
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}

		out = append(out, line)
	}

	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	return out
}

// Every released database upgrades to the schema of a new one.
func TestInitializeSchema_UpgradedMatchesNew(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	fresh := openTestDB(t)
	if err := store.InitializeSchema(ctx, fresh); err != nil {
		t.Fatal(err)
	}

	want := describeSchema(ctx, t, fresh)

	for _, release := range []string{"1.0.0", "1.1.0", "1.2.1"} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()

			db := openRelease(ctx, t, release)
			if err := store.InitializeSchema(ctx, db); err != nil {
				t.Fatalf("upgrade: %v", err)
			}

			if got := describeSchema(ctx, t, db); !slices.Equal(got, want) {
				t.Errorf("schema differs from a new database\ngot:  %s\nwant: %s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}

			if got := schemaVersion(ctx, t, db); got != 16 {
				t.Errorf("user_version = %d, want 16", got)
			}
		})
	}
}

// assertRealmPending checks that a live cluster starts with realm migration
// pending (NULL realm_policy) and that a removed one keeps the column default.
func assertRealmPending(ctx context.Context, t *testing.T, db *sql.DB) {
	t.Helper()

	for name, wantPending := range map[string]bool{"legacy": true, "gone": false} {
		var policy sql.NullString
		if err := db.QueryRowContext(ctx, "SELECT realm_policy FROM clusters WHERE name = ?", name).Scan(&policy); err != nil {
			t.Fatalf("realm_policy %s: %v", name, err)
		}

		if pending := !policy.Valid; pending != wantPending {
			t.Errorf("%s realm migration pending = %v, want %v", name, pending, wantPending)
		}
	}
}

// assertLeaseGracePending checks that a lease that expired before the upgrade
// is not in its grace period yet: the first sweep starts it, so nothing is
// deleted at the first startup.
func assertLeaseGracePending(ctx context.Context, t *testing.T, db *sql.DB) {
	t.Helper()

	var graceDays, pending int
	if err := db.QueryRowContext(ctx, `SELECT lease_grace_days, (SELECT COUNT(*) FROM vm_leases WHERE grace_started_at IS NULL)
		FROM vm_limits WHERE cluster = 'legacy'`).Scan(&graceDays, &pending); err != nil || graceDays != 7 || pending != 1 {
		t.Errorf("grace days = %d, leases without a grace period = %d, err = %v, want 7 and 1", graceDays, pending, err)
	}
}

// A 1.0 database upgrades to the latest version and keeps its data.
func TestInitializeSchema_UpgradesV1(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openRelease(ctx, t, "1.0.0")

	for _, statement := range []string{
		"INSERT INTO clusters (name, url, token_id, created_at) VALUES ('legacy', 'https://pve.example', 'tok', '')",
		"INSERT INTO clusters (name, url, token_id, created_at, removed_at) VALUES ('gone', 'https://old.example', 'tok', '', '2026-01-01T00:00:00Z')",
		"INSERT INTO local_accounts (username, password_hash, created_at, updated_at) VALUES ('staff', 'hash', '', '')",
		"INSERT INTO vm_limits (cluster, max_sockets, max_cores, max_memory_mb, max_disk_per_vm_gb, max_network_cards, max_snapshots, max_vm_per_user, lease_days) VALUES ('legacy', 1, 1, 1, 1, 1, 1, 1, 30)",
		"INSERT INTO vm_leases (cluster, vmid, expires_at) VALUES ('legacy', 101, '2026-01-01T00:00:00Z')",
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

	if got := schemaVersion(ctx, t, db); got != 16 {
		t.Fatalf("user_version = %d, want 16", got)
	}

	assertRealmPending(ctx, t, db)

	assertLeaseGracePending(ctx, t, db)

	var role string
	if err := db.QueryRowContext(ctx, "SELECT role FROM local_accounts WHERE username = 'staff'").Scan(&role); err != nil || role != roleAdmin {
		t.Fatalf("role = %q, err = %v", role, err)
	}

	if _, err := db.ExecContext(ctx, "UPDATE local_accounts SET role = 'owner'"); err == nil {
		t.Error("invalid role accepted")
	}

	// Rows that the new tables start with.
	var rows int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM maintenance_state) +
		(SELECT COUNT(*) FROM notification_webhook) + (SELECT COUNT(*) FROM notification_smtp)`).Scan(&rows); err != nil || rows != 2 {
		t.Errorf("seeded rows = %d, err = %v, want 2", rows, err)
	}
}

// A database stamped by a newer release, or by an unreleased build, is refused
// untouched instead of being run against a schema this build does not know.
func TestInitializeSchema_RejectsUnsupportedVersion(t *testing.T) {
	t.Parallel()

	for _, version := range []int{-1, 1, 4, 15, 17} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()

			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "newer.db"))
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() { _ = db.Close() })

			if err := store.InitializeSchema(ctx, db); err != nil {
				t.Fatalf("create: %v", err)
			}

			if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
				t.Fatal(err)
			}

			err = store.InitializeSchema(ctx, db)
			if !errors.Is(err, store.ErrIncompatibleSchema) {
				t.Fatalf("want ErrIncompatibleSchema, got %v", err)
			}

			if got := schemaVersion(ctx, t, db); got != version {
				t.Fatalf("user_version changed to %d, want %d", got, version)
			}
		})
	}
}
