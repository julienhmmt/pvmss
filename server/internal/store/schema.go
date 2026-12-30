// Package store provides SQLite-backed persistence.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrIncompatibleSchema identifies a file that cannot be opened as a PVMSS 1.0 database.
var ErrIncompatibleSchema = errors.New("incompatible database schema")

// InitializeSchema creates the complete schema atomically on an empty database.
// Earlier development builds used overlapping migration numbers, so only a
// database stamped by this initializer can be reopened; it is upgraded in place.
func InitializeSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema initialization: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var id int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return fmt.Errorf("read application ID: %w", err)
	}

	if id == applicationID {
		if err := upgradeSchema(ctx, tx); err != nil {
			return err
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit schema upgrade: %w", err)
		}

		return nil
	}

	var populated bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&populated); err != nil {
		return fmt.Errorf("inspect schema: %w", err)
	}

	if id != 0 || populated {
		return fmt.Errorf("%w: use a fresh database for PVMSS 1.0", ErrIncompatibleSchema)
	}

	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema: %w", err)
	}

	return nil
}

const applicationID = 0x50564D31 // PVM1

// schemaVersion is the user_version of a new database. Versions 4 to 15 were
// only stamped by unreleased builds; never reuse them.
const schemaVersion = 16

// upgrades take a released database to the next release, in order. Versions
// are 0 (PVMSS 1.0), 2 (1.1), 3 (1.2) and 16 (1.3). Append only, make the same
// change in schema and raise schemaVersion. A release adds at most one entry.
var upgrades = []struct {
	from, to int
	sql      string
}{
	{0, 2, upgrade11},
	{2, 3, ipTables},
	{3, schemaVersion, upgrade13},
}

const upgrade11 = `
ALTER TABLE quota_requests ADD COLUMN granted_quota INTEGER;
ALTER TABLE quota_requests ADD COLUMN admin_comment TEXT NOT NULL DEFAULT '';
ALTER TABLE local_accounts ADD COLUMN role TEXT NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'operator', 'auditor'));
ALTER TABLE clusters ADD COLUMN require_totp INTEGER NOT NULL DEFAULT 0;
ALTER TABLE clusters ADD COLUMN realm_policy TEXT DEFAULT '{}';
UPDATE clusters SET realm_policy = NULL WHERE removed_at IS NULL;
ALTER TABLE managed_pools ADD COLUMN approved_generation INTEGER NOT NULL DEFAULT 0;
`

// upgrade13 changes the 1.2 tables, then creates the new ones.
const upgrade13 = `
ALTER TABLE vm_limits ADD COLUMN lease_warning_days INTEGER NOT NULL DEFAULT 7;
ALTER TABLE vm_limits ADD COLUMN lease_grace_days INTEGER NOT NULL DEFAULT 7;
ALTER TABLE vm_limits ADD COLUMN max_pool_vcpus INTEGER NOT NULL DEFAULT 0;
ALTER TABLE vm_limits ADD COLUMN max_pool_memory_mb INTEGER NOT NULL DEFAULT 0;
ALTER TABLE vm_leases ADD COLUMN grace_started_at TEXT;
ALTER TABLE pool_quota_overrides ADD COLUMN inherit_vms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pool_quota_overrides ADD COLUMN max_pool_vcpus INTEGER;
ALTER TABLE pool_quota_overrides ADD COLUMN max_pool_memory_mb INTEGER;
` + tables13

// tables13 are the tables added in 1.3.
const tables13 = announcementTables + creationsTable + notificationTables + smtpTables +
	emailPreferencesTable + preparedTables + privateAddresses + demandTables

// announcementTables hold the admin banners and when one last blocked access.
// Times are RFC 3339 UTC; an empty start or end leaves that side open.
const announcementTables = `
CREATE TABLE announcements (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	message       TEXT NOT NULL,
	severity      TEXT NOT NULL CHECK (severity IN ('info', 'warning', 'critical')),
	starts_at     TEXT NOT NULL DEFAULT '',
	ends_at       TEXT NOT NULL DEFAULT '',
	enabled       INTEGER NOT NULL DEFAULT 1,
	show_on_login INTEGER NOT NULL DEFAULT 0,
	dismissible   INTEGER NOT NULL DEFAULT 0,
	blocks_access INTEGER NOT NULL DEFAULT 0,
	updated_by    TEXT NOT NULL,
	updated_at    TEXT NOT NULL
);
CREATE TABLE maintenance_state (
	id              INTEGER PRIMARY KEY CHECK (id = 1),
	last_blocked_at TEXT NOT NULL DEFAULT ''
);
INSERT INTO maintenance_state (id) VALUES (1);
`

// ipTables hold the address ranges given to new VMs (vlan 0 = untagged) and the
// addresses in use (vmid 0 = the VM is being created).
const ipTables = `
CREATE TABLE ip_ranges (
	cluster  TEXT NOT NULL,
	bridge   TEXT NOT NULL,
	vlan     INTEGER NOT NULL DEFAULT 0,
	first_ip TEXT NOT NULL,
	last_ip  TEXT NOT NULL,
	prefix   INTEGER NOT NULL,
	gateway  TEXT NOT NULL DEFAULT '',
	dns      TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (cluster, bridge, vlan)
);
CREATE TABLE ip_allocations (
	cluster      TEXT NOT NULL,
	bridge       TEXT NOT NULL,
	vlan         INTEGER NOT NULL,
	address      TEXT NOT NULL,
	vmid         INTEGER NOT NULL,
	allocated_at TEXT NOT NULL,
	PRIMARY KEY (cluster, bridge, vlan, address)
);
`

func upgradeSchema(ctx context.Context, tx *sql.Tx) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	for _, u := range upgrades {
		if version != u.from {
			continue
		}

		if _, err := tx.ExecContext(ctx, u.sql); err != nil {
			return fmt.Errorf("upgrade schema from version %d: %w", u.from, err)
		}

		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", u.to)); err != nil {
			return fmt.Errorf("stamp schema version %d: %w", u.to, err)
		}

		version = u.to
	}

	// A newer release or an unreleased build: refused, not run against a
	// schema this build does not know.
	if version != schemaVersion {
		return fmt.Errorf("%w: unsupported schema version %d (this build uses %d)", ErrIncompatibleSchema, version, schemaVersion)
	}

	return nil
}

const schema = `
PRAGMA application_id = 0x50564D31;
PRAGMA user_version = 16;

CREATE TABLE sessions (
	token_hash BLOB PRIMARY KEY,
	username   TEXT NOT NULL,
	is_admin   INTEGER NOT NULL,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL,
	pool       TEXT NOT NULL DEFAULT '',
	cluster    TEXT NOT NULL DEFAULT '',
	csrf_token TEXT NOT NULL DEFAULT '',
	-- Credential source ("pve", "pam", "local", "bootstrap"); lets account
	-- administration revoke only the sessions one provider owns.
	provider   TEXT NOT NULL DEFAULT ''
);

-- vmid is nullable: admin actions (cluster credentials, policy, catalog
-- toggles, db import/export) have no VM scope but are still recorded.
CREATE TABLE audit_log (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	actor       TEXT NOT NULL,
	cluster     TEXT NOT NULL,
	vmid        INTEGER,
	action      TEXT NOT NULL,
	timestamp   TEXT NOT NULL,
	target_type TEXT,
	target_id   TEXT,
	detail      TEXT,
	ip_address  TEXT,
	severity    TEXT NOT NULL DEFAULT 'info'
);

-- tls_* columns carry the per-cluster TLS material for validating (and
-- optionally authenticating to) the Proxmox API. The client private key is
-- stored encrypted, like the token secret.
CREATE TABLE clusters (
	name                     TEXT PRIMARY KEY,
	url                      TEXT NOT NULL,
	tls_insecure_skip_verify INTEGER NOT NULL DEFAULT 0,
	token_id                 TEXT NOT NULL,
	token_secret_ciphertext  BLOB,
	created_at               TEXT NOT NULL,
	removed_at               TEXT,
	last_test_status         TEXT,
	last_test_at             TEXT,
	last_test_message        TEXT,
	proxmox_version          TEXT,
	display_name             TEXT,
	tls_ca_pem               TEXT NOT NULL DEFAULT '',
	tls_node_fingerprints    TEXT NOT NULL DEFAULT '',
	tls_client_cert_pem      TEXT NOT NULL DEFAULT '',
	tls_client_key_ciphertext BLOB,
	require_totp             INTEGER NOT NULL DEFAULT 0,
	-- NULL marks legacy clusters awaiting their first successful discovery.
	realm_policy             TEXT DEFAULT '{}',
	-- Proxmox OpenID realm PVMSS drives for SSO sign-in; empty disables SSO.
	oidc_realm               TEXT NOT NULL DEFAULT '',
	-- 0 stops users creating or cloning VMs on this cluster.
	vm_creation_enabled      INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE catalog_nodes (
	cluster TEXT NOT NULL,
	name    TEXT NOT NULL,
	enabled BOOLEAN NOT NULL DEFAULT 1,
	PRIMARY KEY (cluster, name)
);

CREATE TABLE catalog_storages (
	cluster TEXT NOT NULL,
	name    TEXT NOT NULL,
	node    TEXT NOT NULL,
	enabled BOOLEAN NOT NULL DEFAULT 1,
	PRIMARY KEY (cluster, name, node)
);

CREATE TABLE catalog_bridges (
	cluster TEXT NOT NULL,
	node    TEXT NOT NULL,
	name    TEXT NOT NULL,
	enabled BOOLEAN NOT NULL DEFAULT 1,
	PRIMARY KEY (cluster, node, name)
);

CREATE TABLE catalog_isos (
	cluster TEXT NOT NULL,
	node    TEXT NOT NULL,
	storage TEXT NOT NULL,
	file    TEXT NOT NULL,
	enabled BOOLEAN NOT NULL DEFAULT 1,
	PRIMARY KEY (cluster, node, storage, file)
);

-- Approved Proxmox templates, keyed by (cluster, vmid) since VMIDs are
-- cluster-unique. override_discovery pins the stored fields against
-- discovery write-back.
CREATE TABLE catalog_templates (
	cluster            TEXT NOT NULL,
	node               TEXT NOT NULL,
	vmid               INTEGER NOT NULL,
	name               TEXT NOT NULL DEFAULT '',
	disk_storage       TEXT NOT NULL DEFAULT '',
	disk_size_gb       INTEGER NOT NULL DEFAULT 0,
	disk_bus           TEXT NOT NULL DEFAULT 'scsi',
	enabled            BOOLEAN NOT NULL DEFAULT 1,
	override_discovery BOOLEAN NOT NULL DEFAULT 0,
	description        TEXT,
	disk_count         INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (cluster, vmid)
);

CREATE TABLE catalog_profiles (
	cluster   TEXT NOT NULL,
	id        TEXT NOT NULL,
	label     TEXT NOT NULL,
	cpu_cores INTEGER NOT NULL,
	memory_mb INTEGER NOT NULL,
	disk_gb   INTEGER NOT NULL,
	bus       TEXT NOT NULL,
	enabled   BOOLEAN NOT NULL DEFAULT 1,
	sockets   INTEGER NOT NULL DEFAULT 1,
	-- Admin-authored description shown on the create-VM size step.
	description TEXT NOT NULL DEFAULT '',
	-- Admin-chosen display order; ties fall back to id order.
	position  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (cluster, id)
);

CREATE TABLE catalog_tags (
	cluster    TEXT NOT NULL,
	name       TEXT NOT NULL,
	color      TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (cluster, name)
);

CREATE TABLE documentation_pages (
	id         TEXT NOT NULL,
	lang       TEXT NOT NULL DEFAULT 'en',
	title      TEXT NOT NULL,
	category   TEXT,
	body_md    TEXT NOT NULL,
	audience   TEXT NOT NULL DEFAULT 'user',
	enabled    BOOLEAN NOT NULL DEFAULT 1,
	is_system  BOOLEAN NOT NULL DEFAULT 0,
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (id, lang),
	CHECK (audience IN ('user','admin'))
);

-- Pools PVMSS provisioned, so deletion can be scoped to managed pools only.
-- A row is written only after pools.Create succeeds end-to-end; pre-existing
-- Proxmox pools are intentionally not adopted.
CREATE TABLE managed_pools (
	cluster    TEXT NOT NULL,
	name       TEXT NOT NULL,
	created_at TEXT NOT NULL,
	-- Realm user the pool was granted to at a first SSO login; empty for
	-- pools with a local @pve user.
	sso_user   TEXT NOT NULL DEFAULT '',
	-- The realm review generation this grant was last approved under.
	approved_generation INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (cluster, name)
);

-- vmid_min/vmid_max bound the optional per-cluster VMID range for new VMs
-- (0/0 = off). lease_days is the per-cluster lease length (0 = leases off),
-- lease_warning_days how long before the expiry its owner is warned, and
-- lease_grace_days how long an expired VM stays stopped before it is deleted.
CREATE TABLE vm_limits (
	cluster            TEXT PRIMARY KEY,
	max_sockets        INTEGER NOT NULL,
	max_cores          INTEGER NOT NULL,
	max_memory_mb      INTEGER NOT NULL,
	max_disk_per_vm_gb INTEGER NOT NULL,
	max_network_cards  INTEGER NOT NULL,
	max_snapshots      INTEGER NOT NULL,
	max_pool_vcpus INTEGER NOT NULL DEFAULT 0,
	max_pool_memory_mb INTEGER NOT NULL DEFAULT 0,
	max_vm_per_user    INTEGER NOT NULL,
	isolation_vlan_tag INTEGER NOT NULL DEFAULT 0,
	vmid_min           INTEGER NOT NULL DEFAULT 0,
	vmid_max           INTEGER NOT NULL DEFAULT 0,
	lease_days         INTEGER NOT NULL DEFAULT 0,
	lease_warning_days INTEGER NOT NULL DEFAULT 7,
	lease_grace_days   INTEGER NOT NULL DEFAULT 7,
	max_disks_per_vm   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE node_limits (
	cluster     TEXT NOT NULL,
	node        TEXT NOT NULL,
	max_vms     INTEGER NOT NULL,
	max_vcpus   INTEGER NOT NULL,
	max_ram_gb  INTEGER NOT NULL,
	max_disk_gb INTEGER NOT NULL,
	PRIMARY KEY (cluster, node)
);

CREATE TABLE audit_config (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	retention_days INTEGER NOT NULL
);
INSERT INTO audit_config (id, retention_days) VALUES (1, 365);

-- DB-backed PVMSS local administrator accounts. The bootstrap administrator
-- (env ADMIN_PASSWORD_HASH) stays outside the table: it is the immutable
-- owner.
CREATE TABLE local_accounts (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	username        TEXT NOT NULL COLLATE NOCASE UNIQUE,
	password_hash   TEXT NOT NULL,
	disabled        INTEGER NOT NULL DEFAULT 0,
	failed_attempts INTEGER NOT NULL DEFAULT 0,
	locked_until    TEXT NOT NULL DEFAULT '',
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL,
	created_by      TEXT NOT NULL DEFAULT '',
	last_login_at   TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'operator', 'auditor'))
);

-- In-app quota increase requests. One pending request per
-- (requester, cluster, pool) is enforced by a partial unique index, so a
-- second request while one is open is refused by the database itself.
CREATE TABLE quota_requests (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	requester       TEXT NOT NULL,
	cluster         TEXT NOT NULL,
	pool            TEXT NOT NULL,
	current_quota   INTEGER NOT NULL,
	requested_quota INTEGER NOT NULL,
	reason          TEXT NOT NULL,
	status          TEXT NOT NULL,
	decided_by      TEXT,
	decided_at      TEXT,
	created_at      TEXT NOT NULL,
	granted_quota   INTEGER,
	admin_comment   TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX quota_requests_one_pending
	ON quota_requests (requester, cluster, pool) WHERE status = 'pending';

-- VM leases: an expiry per managed VM (absent row = no lease, the
-- admin-exempt state). Expiry is RFC3339 UTC so string comparison orders
-- rows. grace_started_at is when PVMSS stopped the VM for its expired lease;
-- NULL until then and again after an extension.
CREATE TABLE vm_leases (
	cluster     TEXT NOT NULL,
	vmid        INTEGER NOT NULL,
	expires_at  TEXT NOT NULL,
	notified_at TEXT,
	grace_started_at TEXT,
	pool        TEXT NOT NULL DEFAULT '',
	identity    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (cluster, vmid)
);

-- Per-VM scheduled snapshot policy. pool pins the schedule to the VM it was
-- set on; last_run_at is empty until the first automatic snapshot.
CREATE TABLE vm_snapshot_schedules (
	cluster     TEXT NOT NULL,
	vmid        INTEGER NOT NULL,
	frequency   TEXT NOT NULL,
	retain      INTEGER NOT NULL,
	pool        TEXT NOT NULL DEFAULT '',
	last_run_at TEXT NOT NULL DEFAULT '',
	-- Why the latest automatic attempt failed; empty after a success.
	last_failure    TEXT NOT NULL DEFAULT '',
	last_failure_at TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (cluster, vmid)
);

-- Per-pool VM allowance replacing vm_limits.max_vm_per_user for its pool;
-- absent row = the cluster default.
CREATE TABLE pool_quota_overrides (
	cluster    TEXT NOT NULL,
	pool       TEXT NOT NULL,
	inherit_vms INTEGER NOT NULL DEFAULT 0,
	max_pool_vcpus INTEGER,
	max_pool_memory_mb INTEGER,
	max_vms    INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (cluster, pool)
);

-- Dashboard onboarding steps an admin marked done by hand, overriding the
-- derived state.
CREATE TABLE onboarding_done (
	step      TEXT PRIMARY KEY,
	marked_by TEXT NOT NULL DEFAULT '',
	marked_at TEXT NOT NULL
);

-- Recovery leftovers an administrator dismissed: hidden from the adoption
-- report so rescans do not resurface them, but kept on record so the page
-- can list and restore them. item is the pool/tag name, or the vmid as
-- text when kind = 'vm'.
CREATE TABLE recovery_dismissals (
	cluster      TEXT NOT NULL,
	kind         TEXT NOT NULL,
	item         TEXT NOT NULL,
	dismissed_by TEXT NOT NULL,
	dismissed_at TEXT NOT NULL,
	PRIMARY KEY (cluster, kind, item),
	CHECK (kind IN ('pool','tag','vm'))
);

CREATE INDEX audit_log_time ON audit_log (timestamp DESC, id DESC);
CREATE INDEX audit_log_vm ON audit_log (cluster, vmid, action, id);
CREATE INDEX audit_log_target ON audit_log (target_type, target_id);

CREATE TABLE disabled_users (
	cluster     TEXT NOT NULL,
	username    TEXT NOT NULL,
	disabled_by TEXT NOT NULL,
	disabled_at TEXT NOT NULL,
	PRIMARY KEY (cluster, username)
);

CREATE TABLE cluster_test_results (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	cluster     TEXT NOT NULL,
	tested_at   TEXT NOT NULL,
	status      TEXT NOT NULL,
	message     TEXT,
	version     TEXT,
	actor       TEXT,
	duration_ms INTEGER
);
CREATE INDEX cluster_test_results_cluster ON cluster_test_results (cluster, tested_at DESC, id DESC);
` + ipTables + tables13
