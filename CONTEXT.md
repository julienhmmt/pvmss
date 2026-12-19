# PVMSS

A lightweight web portal that lets users manage Proxmox VMs without direct
Proxmox UI access. Go REST API over the Proxmox API + SQLite, SvelteKit SPA
served by the Go binary.

## Language

**Proxmox administrator**:
A Proxmox VE user whose ACL grants `Permissions.Modify` on `/` - any role
carrying it (the dedicated `PVMSS_Admin` role, `Administrator`, or a custom
one; the built-in `PVEAdmin` role lacks it). PVMSS reads that
privilege once, at login, with the user's own ticket and stores it as
`Identity.IsAdmin` for the session. Password sign-in takes the `pve` and `pam`
realms; an OIDC realm signs in through SSO (see **OIDC realm**).
_Avoid_: superuser, root admin, PVE admin (ambiguous with the PVEAdmin role)

**OIDC realm**:
A Proxmox OpenID Connect realm, recorded per cluster as `oidc_realm`. PVMSS
drives it for SSO; Proxmox verifies the IdP and issues the ticket. Empty means
no SSO for that cluster. A non-admin SSO user with no pool gets a managed pool
at first login (`pvmss-<username slug>`, `PVMSSUser` granted to that user).
_Avoid_: IdP (the realm points at an IdP, it is not one)

**Handshake state**:
The signed, one-shot `pvmss_oidc` cookie that ties an SSO start to its
callback: cluster, Proxmox's `state`, the `next` path, expiry.

**Local administrator**:
A PVMSS administrator whose credentials live in `/data/pvmss.db`
(`local_accounts`), independent of Proxmox. The local role determines access.
An `admin` has full administrative access except owner-only operations. An
`operator` manages existing VMs and decides quota requests. An `auditor`
reads inventory and administrative records and can export the audit log.
Ownership is derived separately. The setup account owns the instance while
no bootstrap administrator exists. Created, reset,
disabled and deleted by the owner under Admin > Settings > Accounts.
_Avoid_: local user, DB user, fallback admin

**Bootstrap administrator (owner)**:
The env-seeded administrator (`ADMIN_PASSWORD_HASH`, username `admin`,
`provider = bootstrap`). Its password is rotated by changing the variable and
restarting, never from the UI, and it is the only identity allowed to manage
local administrators (`owner_only`). It is not counted against
`PVMSS_MAX_LOCAL_ADMINS` and cannot be locked. When no `ADMIN_PASSWORD_HASH`
exists, the first-run setup account (`created_by = 'setup'`, provider
`local`) carries the owner role instead.
_Avoid_: root, super admin, emergency admin

**Setup mode**:
The zero-cluster boot state a `proxmox` source instance enters when the
`PROXMOX_*` credentials are all empty: the server runs a reduced router (SPA,
health, auth, `GET /api/v1/setup`, `POST /api/v1/setup/admin`, cluster
administration) and `/setup` walks the admin through the first account and
cluster. The first registered cluster swaps the full router in atomically;
there is no restart.
_Avoid_: first boot wizard, install mode

**Adoption**:
The recovery flow behind `/admin/recovery` for a fresh install (new database)
pointing at a cluster an older PVMSS instance already managed. Proxmox still
carries the evidence - `pvmss-*` pools, `pvmss`-tagged VMs, other VM tags -
while the local `managed_pools` and `catalog_tags` rows are gone. The report
lists _orphan pools_ (`pvmss-*`, absent from `managed_pools`), _loose VMs_
(`pvmss`-tagged, outside any managed pool - informational only) and _orphan
tags_ (on those VMs, absent from `catalog_tags`, with a suggested palette
color since old colors died with the old DB). Adopting only writes local
rows; VM tags on the cluster are never rewritten. The report is cached per
cluster (5 min, pinned once nothing is adoptable) so the page does not scan
Proxmox on every visit; `POST /api/v1/admin/recovery/scan` forces a rescan.
_Avoid_: database migration, re-import. Adoption reads the live cluster.

**Realm**:
The Proxmox authentication backend after the `@` in a username (`user@pve`,
`root@pam`). PVMSS accepts an explicit picker value or a typed suffix for
`pve` and `pam` only; any other realm answers `realm_unsupported` so an
unsupported backend fails loudly instead of silently falling back.
_Avoid_: domain, auth type

**Provider**:
Where a session's credentials came from: `pve` (a Proxmox cluster account),
`local` (a DB local administrator) or `bootstrap` (the env-seeded owner).
Stored on the session row and exposed to the SPA as `Principal.provider`;
`IsOwner` is derived at resolution time, never persisted - bootstrap wins, or
the `created_by = 'setup'` account while no `ADMIN_PASSWORD_HASH` exists.
_Avoid_: login type, source

**Projection**:
The cached inventory snapshot stored in SQLite, refreshed by the background
inventory worker every 30s and by the per-cluster refresher after write
actions. The 30s cycle is incremental: it re-reads a VM's config only when its
`/cluster/resources` row changed, with a full re-read every 5 minutes (so a
NIC, CD-ROM or description edit made in the Proxmox UI can take that long to
show). Refreshes after a write are always full. Source for list views and bulk
reads - never the source of truth for an in-flight lifecycle transition.
_Avoid_: cache, inventory state, DB state

**Live status**:
An on-demand read of a single VM's current power state (`VMLiveStatus{Status,
Lock, Uptime}`), fetched from Proxmox `/nodes/{n}/qemu/{id}/status/current`.
The source of truth for lifecycle transitions: the front converge loop,
shutdown escalation, idempotence pre-checks, and lock-retry all consume it.
_Avoid_: real status, current status, fresh status

**Convergence**:
The process by which an optimistic status (posed by the front immediately on
click) reaches the live status via polling, bounded by a timeout. The
optimistic value survives until the live read confirms or contradicts it.
_Avoid_: sync, refresh, reconciliation

**UPID**:
The Proxmox task identifier returned by async POST endpoints (create, clone,
delete). PVMSS discards it on interactive power actions (start/stop/shutdown/
reboot/reset) - matching both reference implementations - and waits on it only
where post-task configuration is required (create → post-clone hardware setup, delete).
_Avoid_: task id, job id

**Cluster id**:
The logical name of a Proxmox connection (`clusters.name`), chosen at creation and matching `^[a-z0-9-]+$`; `default` for the env-seeded cluster. In first-run setup the probe suggests an id derived from the discovered display name. It is the key in URLs, the API, audit history and per-cluster settings. The cluster edit form can rename it (`PUT /api/v1/admin/clusters/{name}/rename`): one transaction rewrites every cluster-keyed table, `audit_log` included, so history follows the new id and links under the old one stop working.
_Avoid_: cluster name, slug

**Cluster display label**:
The editable name shown in the interface (`clusters.display_name`). Empty means the id is shown. A connection test fills it from Proxmox only while it is empty, so an admin label is never overwritten.
_Avoid_: display name, alias

**Cluster TLS trust**:
How PVMSS validates the certificate of a cluster's Proxmox API: a CA
certificate chain (PEM), or pinned SHA-256 node fingerprints that replace the
chain and host name checks, or skip-verify. An optional client certificate and
key (mTLS) is stored with it; the key is encrypted and never returned.
_Avoid_: TLS settings (too vague), SSL

**VMID range**:
The per-cluster window (`vmidMin` / `vmidMax` in the policy gabarit) that new VM
ids are taken from: the lowest id not in use on the cluster. Both 0 means
Proxmox's next free id. A full range answers 409 `vmid_range_exhausted`.
_Avoid_: VMID prefix, id pool

**Shared storage**:
A datastore every node of a cluster sees (Proxmox `shared` flag, such as Ceph,
NFS or CephFS). Approved once per cluster rather than per node; enabled when any
of its node rows is.
_Avoid_: global storage, cluster storage

**Node readiness**:
Whether an approved node can receive a new VM: an approved storage, an approved
bridge and an install source (an approved ISO or a template) on that node. One
rule (`catalog.NodeReadiness`) drives the create form's node picker and the
admin dashboard's node states (ready, incomplete).
_Avoid_: usable node, valid node

**Disk bus**:
The Proxmox controller family a disk attaches to: `virtio`, `scsi`, `sata`
or `ide`. The bus decides which guest driver the disk needs and how many slots
it offers. Detailed ISO creation lets the user choose it; a Windows ISO pins
every disk to SATA because Windows Setup has no SCSI or virtio driver.
_Avoid_: disk type, controller (the SCSI controller model is a separate
setting)

**Disk slot**:
One numbered attachment point on a disk bus, forming the Proxmox disk key
`<bus><index>` (`scsi0`, `sata1`). Capacities are `virtio` 16, `scsi` 31,
`sata` 6 and `ide` 2; `ide2` stays the CD-ROM and `ide3` the cloud-init
drive. The boot disk takes index 0 on its bus and each extra disk takes the
next free index on the bus chosen for it.
_Avoid_: disk key (the key names an occupied slot; the slot is the capacity
concept)

**Boot disk**:
The first row of a creation disk layout and the disk the boot order uses
first. On an ISO create it is attached at slot 0 of its bus; on a template
clone it is the template's primary disk, and Proxmox clone cannot move it to
another bus. Extra disks never become the boot disk.
_Avoid_: system disk (the guest may install or keep its OS elsewhere), primary
disk (storage jargon)

**Task (tâche)**:
An asynchronous Proxmox operation tracked by UPID and polled by the task tray
(create, snapshot, rollback, snapshot delete). Terminal states are
running / ok / error. A task that ends in `WARNINGS: N` is a **success** - the
warning is an attribute (`Warnings`), never a state: `Warnings` non-empty
implies state `ok`. When the tray stops following a task (deadline, repeated
errors) it says "we stopped following", never "it failed".
_Avoid_: job, workflow, "task with warnings" as a state

**Proxmox lock (verrou)**:
A per-VM mutex PVE holds while an operation runs (snapshot, rollback, backup,
migrate, clone, create…). While set, PVE refuses other operations on the VM.
Snapshot operations retry on it (bounded, then fail naming the lock);
`lock = snapshot-delete` left behind by a failed delete is the NFS/ESTALE
signature. PVMSS reads it (`LiveStatus.Lock`, error parsing via
`extractLockName`) but cannot clear it under an API token - the operator runs
`qm unlock <vmid>` on the node.
_Avoid_: treating the lock as a VM power state

**Migration**:
Moving a PVMSS-managed VM to another node of the same cluster, started by an
administrator (`POST /api/v1/admin/vms/{cluster}/{vmid}/migrate`) and run as a
Proxmox task tracked by its UPID. A running VM migrates live, a stopped one
offline; local disks travel with Proxmox's `with-local-disks`. Cross-cluster
migration and HA-managed VMs are out of scope. Recorded as the `vm.migrate`
audit event once Proxmox accepts the dispatch.
_Avoid_: move, relocate, vMotion

**Migration preflight**:
The read-only check behind the Migrate dialog
(`GET /api/v1/admin/vms/{cluster}/{vmid}/migrate`): live status and lock,
Proxmox's migration precheck, and the approved nodes, split into candidates
(online and allowed, each with non-blocking capacity warnings) and excluded
nodes (offline, or refused by Proxmox with its reason). It also reports
blockers (local resources on a running VM). Start-migration runs the same
check again, so the UI holds no rules of its own.
_Avoid_: dry run, validation

**Rollback**:
Restoring a VM to a snapshot. Proxmox stops the VM, reverts the disks, and
starts it again - with RAM state the VM resumes live at the snapshot point,
without it the VM boots fresh from the restored disks. The confirmation UI
must state that the VM is stopped, then restarted.
_Avoid_: silent restore, "revert" (no PVMSS usage)

**Snapshot with RAM state (vmstate)**:
A snapshot that also captures the VM's RAM, enabling resume-at-point
rollback. Requires the VM to be running and every disk on storage able to hold
the RAM state. The UI offers it as a checkbox and greys it out with a reason,
never silently.
_Avoid_: RAM snapshot (ambiguous with a memory dump)

**Request ID (requestId)**:
The identifier of one HTTP request, generated by the outermost middleware (or
taken from a valid inbound `X-Request-Id`), echoed in the `X-Request-Id`
response header and carried on every log line written through the request
logger (`logctx.From(ctx)`). It is how a support ticket ("it failed at 14:03,
here is the id") maps to the server's logs.
_Avoid_: correlation id, trace id (the `traceId` is the OpenTelemetry trace, a
separate identifier that is only present when tracing is on)

**Audit mirror**:
The log line `insertAuditRow` emits for every `audit_log` row (`event=audit`).
The table stays the business source of truth for `/activity` and retention; the
mirror puts the same actions in the log stream for operators. There is one
emission point and no per-handler log call.
_Avoid_: audit log (that is the SQLite table)

**Profile description**:
Optional limited Markdown note an admin attaches to a VM hardware profile
(`catalog_profiles.description`, raw source, at most 500 runes). It says which
workload a profile suits and is shown only on the create-VM size step, rendered
through the server's escaping Markdown renderer. It never affects
sizing, the profile id or the Proxmox request.
_Avoid_: profile label (the short name shown on the card)
