package store_test

import (
	"pvmss/server/internal/store"
	"testing"
)

func TestInitializeSchema_UpgradesLocalRoles(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"0", "1"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			db := openTestDB(t)
			if err := store.InitializeSchema(ctx, db); err != nil {
				t.Fatal(err)
			}

			exec := func(query string) {
				t.Helper()

				if _, err := db.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			exec("ALTER TABLE pool_quota_overrides DROP COLUMN inherit_vms")
			exec("ALTER TABLE vm_limits DROP COLUMN max_pool_vcpus")
			exec("ALTER TABLE vm_limits DROP COLUMN max_pool_memory_mb")
			exec("ALTER TABLE pool_quota_overrides DROP COLUMN max_pool_vcpus")
			exec("ALTER TABLE pool_quota_overrides DROP COLUMN max_pool_memory_mb")
			exec("ALTER TABLE vm_leases DROP COLUMN grace_started_at")
			exec("ALTER TABLE vm_limits DROP COLUMN lease_warning_days")
			exec("ALTER TABLE vm_limits DROP COLUMN lease_grace_days")
			exec("DROP TABLE vm_creations")
			exec("DROP TABLE announcements")
			exec("DROP TABLE maintenance_state")
			exec("DROP TABLE ip_allocations")
			exec("DROP TRIGGER reserve_private_bridge")
			exec("DROP TRIGGER protect_private_bridge")
			exec("DROP TABLE sdn_pending")
			exec("DROP TABLE sdn_ids")
			exec("DROP TABLE private_addresses")
			exec("DROP TABLE private_networks")
			exec("DROP TABLE private_zones")
			exec("DROP TABLE ip_ranges")
			exec("DROP TABLE cluster_incidents")
			exec("DROP TABLE notification_outbox")
			exec("DROP TABLE notification_webhook")
			exec("DROP TABLE email_preferences")
			exec("DROP TABLE notification_smtp")
			exec("ALTER TABLE clusters DROP COLUMN realm_policy")
			exec("ALTER TABLE managed_pools DROP COLUMN approved_generation")
			exec("ALTER TABLE clusters DROP COLUMN require_totp")
			exec("ALTER TABLE local_accounts DROP COLUMN role")
			exec("INSERT INTO local_accounts(username,password_hash,created_at,updated_at) VALUES ('staff','hash','','')")

			if version == "0" {
				exec("ALTER TABLE quota_requests DROP COLUMN granted_quota")
				exec("ALTER TABLE quota_requests DROP COLUMN admin_comment")
				exec("PRAGMA user_version = 0")
			} else {
				exec("PRAGMA user_version = 1")
			}

			for range 2 {
				if err := store.InitializeSchema(ctx, db); err != nil {
					t.Fatal(err)
				}
			}

			exec("SELECT granted_quota, admin_comment FROM quota_requests")

			var role string
			if err := db.QueryRowContext(ctx, "SELECT role FROM local_accounts WHERE username='staff'").Scan(&role); err != nil || role != roleAdmin {
				t.Fatalf("role = %q, err = %v", role, err)
			}

			if _, err := db.ExecContext(ctx, "UPDATE local_accounts SET role='owner'"); err == nil {
				t.Fatal("invalid role accepted")
			}
		})
	}
}
