// Package store provides SQLite-backed persistence and schema migrations.
package store

// schemaV1 is the v0.4 baseline: the full schema in its final form. The
// incremental chain accumulated during development (37 versions before the
// first tag, 16 more after) was collapsed because no v0.4 database exists in
// the field to upgrade. Databases created by development builds carry
// schema_migrations versions that are absent from this list; RunMigrations
// rejects them with a clear error instead of silently skipping the baseline.
//
// Only the structural audit_config singleton is seeded here. Everything else
// is runtime-seeded: vm_limits by CreateCluster, the pvmss tag lazily by
// catalog.ListTags, documentation_pages by docs/seed at startup, and the demo
// catalog by SeedDemoCatalog when the cluster source is "fake".
const schemaV1 = `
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
	PRIMARY KEY (cluster, name)
);

-- vmid_min/vmid_max bound the optional per-cluster VMID range for new VMs
-- (0/0 = off). lease_days is the per-cluster lease length (0 = leases off).
CREATE TABLE vm_limits (
	cluster            TEXT PRIMARY KEY,
	max_sockets        INTEGER NOT NULL,
	max_cores          INTEGER NOT NULL,
	max_memory_mb      INTEGER NOT NULL,
	max_disk_per_vm_gb INTEGER NOT NULL,
	max_network_cards  INTEGER NOT NULL,
	max_snapshots      INTEGER NOT NULL,
	max_vm_per_user    INTEGER NOT NULL,
	isolation_vlan_tag INTEGER NOT NULL DEFAULT 0,
	vmid_min           INTEGER NOT NULL DEFAULT 0,
	vmid_max           INTEGER NOT NULL DEFAULT 0,
	lease_days         INTEGER NOT NULL DEFAULT 0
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
	last_login_at   TEXT NOT NULL DEFAULT ''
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
	created_at      TEXT NOT NULL
);

CREATE UNIQUE INDEX quota_requests_one_pending
	ON quota_requests (requester, cluster, pool) WHERE status = 'pending';

-- VM leases: an expiry per managed VM (absent row = no lease, the
-- admin-exempt state). Expiry is RFC3339 UTC so string comparison orders
-- rows.
CREATE TABLE vm_leases (
	cluster     TEXT NOT NULL,
	vmid        INTEGER NOT NULL,
	expires_at  TEXT NOT NULL,
	notified_at TEXT,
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
`

// Migration is a single schema version and its forward-only DDL.
type Migration struct {
	Version int
	DDL     string
}

// Migrations is the ordered list of schema migrations.
// Versions must be consecutive integers starting at 1.
var Migrations = []Migration{
	{Version: 1, DDL: schemaV1},
	{Version: 2, DDL: schemaV2ClusterTestResults},
	{Version: 3, DDL: schemaV3MaxDisksPerVM},
	{Version: 4, DDL: schemaV4TemplateDescription},
	{Version: 5, DDL: schemaV5DisabledUsers},
	{Version: 6, DDL: schemaV6TemplateDiskCount},
}

// schemaV5DisabledUsers is the PVMSS-side block list: a row means the cluster
// user may not open a session, whatever Proxmox says about the account.
const schemaV5DisabledUsers = `
CREATE TABLE disabled_users (
	cluster     TEXT NOT NULL,
	username    TEXT NOT NULL,
	disabled_by TEXT NOT NULL,
	disabled_at TEXT NOT NULL,
	PRIMARY KEY (cluster, username)
);
`

// schemaV2ClusterTestResults keeps the history of explicit connection tests
// (newest 100 per cluster, pruned by RecordClusterTest) and backfills one row
// per cluster from the last_test_* columns.
const schemaV2ClusterTestResults = `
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
INSERT INTO cluster_test_results (cluster, tested_at, status, message, version)
	SELECT name, last_test_at, last_test_status, last_test_message, proxmox_version
	FROM clusters WHERE last_test_at IS NOT NULL AND last_test_status IS NOT NULL;
`

// schemaV3MaxDisksPerVM adds the per-VM disk count cap (0 = no cap, the
// shipped default) alongside the existing size cap.
const schemaV3MaxDisksPerVM = `
ALTER TABLE vm_limits ADD COLUMN max_disks_per_vm INTEGER NOT NULL DEFAULT 0;
`

// schemaV4TemplateDescription adds the admin-pinned template description.
// NULL means no pin: the list shows the Proxmox description, and a pinned
// row (override_discovery) shows this column.
const schemaV4TemplateDescription = `
ALTER TABLE catalog_templates ADD COLUMN description TEXT;
`

// schemaV6TemplateDiskCount stores how many disks a clone inherits. Existing
// rows fall back to one: an approvable template always has its primary disk,
// and one is safer than pretending the count is unknown.
const schemaV6TemplateDiskCount = `
ALTER TABLE catalog_templates ADD COLUMN disk_count INTEGER NOT NULL DEFAULT 1;
`
