-- Database created by PVMSS 1.2.1 (git tag v1.2.1).
PRAGMA application_id = 1347833137;
PRAGMA user_version = 3;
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
	lease_days         INTEGER NOT NULL DEFAULT 0,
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
CREATE TABLE vm_leases (
	cluster     TEXT NOT NULL,
	vmid        INTEGER NOT NULL,
	expires_at  TEXT NOT NULL,
	notified_at TEXT,
	pool        TEXT NOT NULL DEFAULT '',
	identity    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (cluster, vmid)
);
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
CREATE TABLE pool_quota_overrides (
	cluster    TEXT NOT NULL,
	pool       TEXT NOT NULL,
	max_vms    INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (cluster, pool)
);
CREATE TABLE onboarding_done (
	step      TEXT PRIMARY KEY,
	marked_by TEXT NOT NULL DEFAULT '',
	marked_at TEXT NOT NULL
);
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
INSERT INTO audit_config (id, retention_days) VALUES (1, 365);
