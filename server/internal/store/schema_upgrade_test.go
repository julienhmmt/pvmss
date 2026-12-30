package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"pvmss/server/internal/store"
	"strconv"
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

// downgradeToV1 turns a current database into a PVMSS 1.0 (schema v1) one:
// it drops everything added since and stamps user_version 1.
func downgradeToV1(ctx context.Context, t *testing.T, db *sql.DB) {
	t.Helper()

	for _, statement := range []string{
		"ALTER TABLE pool_quota_overrides DROP COLUMN inherit_vms",
		"ALTER TABLE vm_limits DROP COLUMN max_pool_vcpus",
		"ALTER TABLE vm_limits DROP COLUMN max_pool_memory_mb",
		"ALTER TABLE pool_quota_overrides DROP COLUMN max_pool_vcpus",
		"ALTER TABLE pool_quota_overrides DROP COLUMN max_pool_memory_mb",
		"DROP TABLE cluster_incidents",
		"DROP TABLE notification_outbox",
		"DROP TABLE notification_webhook",
		"DROP TABLE email_preferences",
		"DROP TABLE notification_smtp",
		"ALTER TABLE vm_leases DROP COLUMN grace_started_at",
		"ALTER TABLE vm_limits DROP COLUMN lease_warning_days",
		"ALTER TABLE vm_limits DROP COLUMN lease_grace_days",
		"DROP TABLE vm_creations",
		"DROP TABLE announcements",
		"DROP TABLE maintenance_state",
		"DROP TABLE ip_allocations",
		"DROP TRIGGER reserve_private_bridge", "DROP TRIGGER protect_private_bridge", "DROP TABLE sdn_pending", "DROP TABLE sdn_ids", "DROP TABLE private_addresses", "DROP TABLE private_networks", "DROP TABLE private_zones", "DROP TABLE ip_ranges",
		"ALTER TABLE clusters DROP COLUMN realm_policy",
		"ALTER TABLE managed_pools DROP COLUMN approved_generation",
		"ALTER TABLE clusters DROP COLUMN require_totp",
		"ALTER TABLE local_accounts DROP COLUMN role",
		"PRAGMA user_version = 1",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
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

// A 1.0 (schema v1) database upgrades to the latest version and keeps its data.
func TestInitializeSchema_UpgradesV1(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openTestDB(t)

	if err := store.InitializeSchema(ctx, db); err != nil {
		t.Fatalf("create: %v", err)
	}

	for _, statement := range []string{
		"INSERT INTO clusters (name, url, token_id, created_at) VALUES ('legacy', 'https://pve.example', 'tok', '')",
		"INSERT INTO clusters (name, url, token_id, created_at, removed_at) VALUES ('gone', 'https://old.example', 'tok', '', '2026-01-01T00:00:00Z')",
		"INSERT INTO local_accounts (username, password_hash, created_at, updated_at) VALUES ('staff', 'hash', '', '')",
		"INSERT INTO vm_limits (cluster, max_sockets, max_cores, max_memory_mb, max_disk_per_vm_gb, max_network_cards, max_snapshots, max_vm_per_user, lease_days, lease_grace_days) VALUES ('legacy', 1, 1, 1, 1, 1, 1, 1, 30, 0)",
		"INSERT INTO vm_leases (cluster, vmid, expires_at) VALUES ('legacy', 101, '2026-01-01T00:00:00Z')",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	downgradeToV1(ctx, t, db)

	// Twice: the upgrade must be a no-op the second time.
	for range 2 {
		if err := store.InitializeSchema(ctx, db); err != nil {
			t.Fatalf("upgrade: %v", err)
		}
	}

	if got := schemaVersion(ctx, t, db); got != 14 {
		t.Fatalf("user_version = %d, want 14", got)
	}

	assertRealmPending(ctx, t, db)

	assertLeaseGracePending(ctx, t, db)

	var role string
	if err := db.QueryRowContext(ctx, "SELECT role FROM local_accounts WHERE username = 'staff'").Scan(&role); err != nil || role != roleAdmin {
		t.Fatalf("role = %q, err = %v", role, err)
	}

	for _, statement := range []string{
		"SELECT require_totp FROM clusters",
		"SELECT approved_generation FROM managed_pools",
		"SELECT gateway FROM ip_ranges",
		"SELECT blocks_access FROM announcements",
		"UPDATE maintenance_state SET last_blocked_at = '' WHERE id = 1",
		"SELECT vmid FROM ip_allocations",
		"SELECT warnings, plan, progress FROM vm_creations",
		"SELECT enabled FROM notification_webhook",
		"SELECT granted_quota, admin_comment FROM quota_requests",
		"SELECT grace_started_at FROM vm_leases",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// A database stamped by a newer build (a later release) is refused
// untouched instead of being run against an older schema.
func TestInitializeSchema_RejectsNewerDatabase(t *testing.T) {
	t.Parallel()

	for _, version := range []int{15, 16} {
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
