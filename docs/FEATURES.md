# PVMSS features and workflows

| Task | Start here |
| --- | --- |
| Access | [First setup](#first-run-setup) · [Sign in](#sign-in) · [SSO](#sign-in-with-sso) · [Local administrators](#manage-local-administrators) |
| Machines | [Dashboard](#dashboard) · [Browse](#browse-my-vms) · [Create](#create-a-vm) · [Operate](#operate-a-single-vm) · [Console](#open-the-console) |
| Maintenance | [Snapshots](#schedule-automatic-snapshots) · [Leases](#extend-a-vm-lease) · [Activity](#follow-activity) · [Quota](#request-a-quota-increase) |
| Infrastructure | [Administration](#administration) · [Clusters](#cluster-management) · [Catalog](#approve-a-catalog-item) · [Migration](#migrate-a-vm-to-another-node) |
| Support | [Documentation](#documentation) · [Users](#manage-pvmss-users) · [Announcements](#announcements-and-maintenance-mode) · [Settings](#audit-and-settings) · [Recovery](#adopt-leftovers-from-a-previous-install) |

## Authentication

The home link follows the signed-in role. Pool users land on `/dashboard`,
operators on `/admin/vms`, administrators and auditors on `/admin`.
Sign out from the account menu (`POST /api/v1/auth/logout`).

### First-run setup

- **Audience** admin
- **Entry** any page while `GET /api/v1/setup` reports `required` - the layout guard redirects to `/setup`
- **Route** `/setup`
- **API** `GET /api/v1/setup` → `POST /api/v1/setup/admin` (when `needsAdmin`) → `POST /api/v1/auth/admin-login` → `POST /api/v1/admin/clusters/probe` → `POST /api/v1/admin/clusters`
- **Steps** 1. Read the setup status: `needsAdmin` (no bootstrap hash and no local account) and `needsCluster` (no active cluster). 2. Create the first local administrator with the setup code printed at startup, or sign in instead when only a cluster is missing (empty username means the bootstrap `admin`). 3. Enter the Proxmox API URL, token id and secret, and test the connection - the probe reports the discovered cluster name, version, node and VM counts. 4. Pick the cluster id (pre-filled from the discovered name, `[a-z0-9-]` only; it can be renamed later from the cluster edit form) and the display label. 5. Register the cluster; the status flips to configured, the guard sends the admin to `/admin`, where the onboarding checklist lists the remaining steps, and the full router replaces the setup one.
- **States** Loading while the status is undecided (a failed fetch never strands the app); inline translated errors per step (`invalid_username`, `weak_password`, `username_taken`, `setup_complete`, `invalid_setup_code`, `invalid_credentials`, `invalid_cluster_name`, `duplicate_cluster`); a failed probe shows the connection message while still allowing the cluster to be saved.
- **Safety nets** `setup/admin` is open only while `needsAdmin` holds and answers `setup_complete` afterwards; while no cluster exists it requires the one-time setup code printed on stderr (`invalid_setup_code`; 60 random bits, new at each restart), then requires a Proxmox administrator session and CSRF token (`admin_required`); it shares the per-IP sign-in rate limit (10/min); it requires `Content-Type: application/json` (415 otherwise), which blocks cross-site form posts without a preflight; the status endpoint is bounded separately (120/min); the probe is session-admin only; the cluster id is validated on both ends (`^[a-z0-9-]+$`); the setup-created account is owner only when no `ADMIN_PASSWORD_HASH` exists (`created_by = 'setup'`); every mutation is audited (`setup.admin.create`, `admin.clusters.create`).

### Sign in

- **Audience** end user
- **Entry** `/login`, or any guarded page via `AuthRequired`
- **Route** `/login`
- **API** `GET /api/v1/auth/clusters` → `POST /api/v1/auth/login` → `GET /api/v1/auth/me`
- **Steps** 1. When several clusters exist, pick one from the compact context row. 2. Choose how to sign in, only when the cluster offers more than one way: **Proxmox account** (default, realm `pve`; with `pam` open too, a second choice picks `pve` or Linux PAM) or **Company directory** (AD or LDAP realms; a list appears when there are several). The last choice is remembered per cluster. Then type the bare username: the page shows who you will sign in as (`alice@pve`). A typed `user@realm` wins over the choice. LDAP, AD and PAM use the exact account name. Only `pve` supports the generated `pvmss-` prefix shortcut. 3. Submit Proxmox credentials. If prompted, enter your authenticator code. 4. Session cookie is set; redirect to the requested page (`/login?next=`, set by `AuthRequired` and the admin guard; only an in-app path is honoured, otherwise the role home). A signed-in user opening `/login` is sent on the same way. A session that expires mid-use (any API 401 while signed in) shows one toast and sends the user to `/login?next=<current page>`.
- **States** Empty cluster list when no cluster is configured; inline credential error (focus moves to the first empty field, or to the error, which the fields reference with `aria-describedby`); a rejected realm answers `realm_unsupported`; Proxmox sign-in is disabled when every configured cluster is unreachable, while local admin sign-in remains available at `/admin/login`
- **Safety nets** Requires `Content-Type: application/json` (415 otherwise), so cross-site form posts are refused without a preflight. Per-IP rate limits (an IPv6 client counts as its /64): 10 requests / minute shared by login, admin-login and first-run setup (`authRateLimitMaxRequests`, `router.go:20`); the cluster list has its own bucket of 120 requests / minute (`clusterListRateLimitMaxRequests`, `router.go:24`), so page loads cannot lock sign-in out, yet it is bounded because it is unauthenticated and discloses cluster names; five failed sign-ins block a Proxmox account for 15 minutes, whatever the spelling (case, `pvmss-` prefix); the backend rejects `POST /api/v1/auth/login` with `cluster_unavailable` when the selected cluster is down, so the restriction cannot be bypassed by calling the API directly; the picker lists the cluster's password realms from `GET /api/v1/auth/realms` (public, realm names and types only, `pve` alone if unavailable); a disabled realm answers `invalid_credentials`, with the reason in the audit log, OIDC goes through "Sign in with SSO", and a password account without an assigned pool is refused (403 `no_pool_access`), Proxmox administrators excepted

### Require TOTP for password sign-in

- **Audience** Cluster administrators
- **Entry** Edit a cluster under **Admin > Clusters**.
- **Route** `/admin/clusters`
- **API** Cluster create and update accept `requireTotp`. A login challenge returns HTTP 202. Post the returned `challengeId` and `code` to the same login endpoint, or send `cancel: true` with that ID.
- **Steps** Check emergency access at `/admin/login`, enable **Require TOTP** and confirm the warning.
- **States** Off by default. PVMSS always honors a Proxmox challenge. When enabled, an account without TOTP, Proxmox administrators included, must enroll before its first session. Refused when the cluster skips TLS verification. Existing sessions, local administrators and SSO are unaffected.
- **Safety nets** TOTP codes and recovery keys are supported, WebAuthn is not. Proxmox stores the factor and handles verification and lockouts. Each attempt consumes its ID. A rejected code may return a new ID within the original two minutes. Challenges live in one server process, so a restart or change of instance requires a fresh login. The audit log records verification outcomes, policy rejections and cluster settings.

### Set up or reset TOTP

- **Audience** Proxmox account holders; administrators for resets
- **Entry** The login screen on a cluster that requires TOTP, or `/profile`. Reset: a pool page under **Admin**.
- **Route** `/login`, `/profile`, `/admin/pools/{name}`
- **API** `POST /api/v1/auth/totp/enroll` (no session, only with Require TOTP), `GET /api/v1/auth/totp` (session, service token, returns `enabled` so the profile hides the setup), `POST /api/v1/auth/totp` (session) with `password`, `secret`, `code`; both enrollment calls return `recoveryKeys`; `POST /api/v1/auth/totp/recovery` (session) with `password`, `code` replaces them; `POST /api/v1/admin/pools/{name}/reset-totp` with `adminUsername`, `adminPassword`, `adminCode`.
- **Steps** 1. Scan the QR code. 2. Enter the code and password. 3. Save the recovery keys, shown once. 4. Sign in with the next code. A recovery key replaces the code once; `/profile` generates new ones.
- **Safety nets** The browser draws the secret and PVMSS stores neither it nor any password. Proxmox refuses API tokens for second factors, so every change uses a person's credentials. All three need TLS certificate verification.

### Sign in with SSO

- **Audience** end user or Proxmox administrator whose cluster has an OIDC realm
- **Entry** "Continue with SSO" on `/login` (shown only when the selected cluster has an enabled SSO realm and is reachable)
- **Route** `/login` → IdP → `/api/v1/auth/oidc/callback` → `next` or `/`
- **API** `GET /api/v1/auth/clusters` (`oidcRealm`) → `GET /api/v1/auth/oidc/start?cluster=&next=` → `GET /api/v1/auth/oidc/callback?code=&state=`
- **Steps** 1. Pick the cluster. 2. Click "Continue with SSO". 3. Sign in at the IdP. 4. Proxmox exchanges the code; PVMSS opens a session (`provider=oidc`) for a user who was granted access, and sends the user to `next`. See [SSO configuration](oidc.md).
- **States** Failures return to `/login?oidc=error&reason=<code>` with a translated, focused error; `/profile` shows "Single sign-on" and no password form
- **Safety nets** Same per-IP login budget; signed, one-shot, 10-minute Lax handshake cookie checked against the echoed `state`; `next` limited to in-app paths; failed callbacks hit the login failure limiter, IdP cancels do not; no pool is created at sign-in; a failed pool lookup refuses the login; logout is local

### Sign in as admin

The [LXC installer](lxc.md) prompts for the bootstrap `admin` password or reads it from `--admin-password-file`.

- **Audience** admin
- **Entry** `/admin/login`, or the **Administrator sign in** link at the bottom of `/login`
- **Route** `/admin/login`
- **API** `POST /api/v1/auth/admin-login`
- **Steps** 1. When a cluster has a directory realm open, choose **PVMSS administrator account** (default) or **Company directory**; the directory path signs in through the normal Proxmox login and is admitted as administrator only with Proxmox administrator rights. 2. For a local account, optionally type its name (empty means the bootstrap `admin`). 3. Submit the password. 4. Session cookie is set with an admin identity.
- **States** Bootstrap form works whenever `ADMIN_PASSWORD_HASH` is set; DB accounts work while enabled and unlocked. Wrong password, unknown, disabled and locked accounts all answer the same generic `invalid_credentials`.
- **Safety nets** bcrypt hashes only (the env hash is validated at startup, `config/load.go`); five consecutive failures lock a DB account for 15 minutes, cleared by a success, a password reset or a disable; unknown usernames still pay a dummy bcrypt comparison, so timing does not reveal which accounts exist; same per-IP rate limit as sign-in; five failed bootstrap `admin` sign-ins from one IP (IPv6: one /64) block that IP for 15 minutes

### Manage local administrators

- **Audience** owner (bootstrap or active setup owner)
- **Entry** Admin > Settings > Accounts (tab hidden for every other identity)
- **Route** `/admin/settings?tab=accounts`
- **API** `GET /api/v1/admin/accounts` → `POST /api/v1/admin/accounts`, `PUT /api/v1/admin/accounts/{id}/role`, `PUT /api/v1/admin/accounts/{id}/password`, `POST /api/v1/admin/accounts/{id}/toggle`, `DELETE /api/v1/admin/accounts/{id}`
- **Steps** 1. Read the table: username, status (active / disabled / locked until), last sign-in, created date, and the cap usage. 2. Choose a username, password and role. Select the role in the row to change it later. 3. Reset a password, disable or enable, or delete an account from its row; each action asks for confirmation where it has an effect beyond the form.
- **States** Skeleton on first load; empty state when no account exists yet; lock state shown with its expiry; translated inline errors per mutation (`account_limit_reached`, `username_taken`, `invalid_username`, `weak_password`, `not_found`, `owner_only`); success toast.
- **Safety nets** Owner-only server guard; `PVMSS_MAX_LOCAL_ADMINS` caps creation; `admin` is reserved for the bootstrap account; passwords are 8+ characters and at most 72 bytes; reset, disable and delete revoke that account's sessions immediately; every mutation is audited (`admin.accounts.*`).

Choose [Operator or Auditor](configuration.md#local-administrator-roles)
at creation for restricted access. To change a role, select the current role
in the Accounts table, choose the new role and save. The server rejects unknown
roles with `invalid_role` and protects the active setup owner with
`protected_owner`. After a role change the account must sign in again.
Operators land on `/admin/vms` and use the VM action menu for support and
migration. They can decide requests at `/admin/quota-requests`. Auditors
land on `/admin`, can inspect VM details and export audit logs from
`/admin/settings`. Direct links to unavailable pages return to the VM list.

Password change on `/profile` (`ProfilePasswordSection`) goes through `POST /api/v1/auth/password`: Proxmox accounts rotate the cluster password, DB local accounts rotate the hash stored in PVMSS, and the bootstrap account is told to use `ADMIN_PASSWORD_HASH` and a restart. A Proxmox account with a second factor answers `password_change_blocked`: an administrator resets that password, which also removes TOTP. The setup-created account is protected from delete and disable while it is the only owner (`protected_owner`); if it loses access, setting `ADMIN_PASSWORD_HASH` and restarting transfers ownership to `admin`, which can then reset or recreate the account.

## VM lifecycle

### Dashboard

- **Audience** end user
- **Entry** The signed-in landing page (a pool user opening `/` or completing sign-in is sent here), the top bar brand
- **Route** `/dashboard`
- **API** `GET /api/v1/vms` (the quota rides in the response; pinned machines come from the per-browser pins - no aggregate endpoint)
- **Steps** 1. Read the quick actions: Create a machine, and the allowance card (used/allowed with the segmented meter, "Unlimited machines" when the pool is unlimited). 2. Scan the fleet card: the count strip (running / paused / stopped) links to the machine list pre-filtered by that status, and below it the powered-on machines lead while the stopped ones trail greyed - when every machine is off the list says so. 3. Open a machine row or a pinned machine straight to its detail page. When a lease needs attention, a first card lists those machines with [Extend lease](#extend-a-vm-lease).
- **States** Skeletons on first load; an error alert when the list cannot be read; zero machines hands the page to the first-run card shared with the machine list (Create your first machine, the guide, the quota request when the allowance is 0); a full allowance embeds the quota-request panel in place.
- **Safety nets** Full admins opening `/dashboard` go to `/admin`. Restricted roles go to `/admin/vms`. Counts are exact up to 100 machines per user (pool allowances keep real fleets far below). The only write here is a lease extension - otherwise the worst case of stale data is a refresh away.

### Browse my VMs

- **Audience** end user
- **Entry** Sidebar → My machines, or a fleet-status row on the dashboard (pre-filtered by status)
- **Route** `/vms`
- **API** `GET /api/v1/vms` (scope `mine`) → `POST /api/v1/vms/{cluster}/{vmid}/actions` (Start) → `POST /api/v1/vms/status` (convergence)
- **Steps** 1. The list covers the cluster the user signed in to (pool names are per cluster). 2. Search, or filter All / Running / Stopped / Needs attention (and Lease expiring, once a listed machine has a lease) - state is mirrored into the URL query, so a filtered list is linkable. 3. Read each card row (`MachineList.svelte`): OS mark, name, resources, the 7-state status pill and a hint line when the state needs one. 4. Start a stopped machine from its row, or open a machine with View details.
- **States** Three skeleton rows on first load; teaching first-visit empty state (`FirstRunCard.svelte`: "Your first machine starts here", the allowance with the sign-in cluster named when several exist, Create your first machine, Read the getting-started guide; "Your workspace is ready" with Request machines when the allowance is 0; the wizard's "catalog isn't ready" copy and no create button when no size or template is approved), replaced by "`<name>` is being prepared" while a first create is still running; "No matching machines" with Clear filters; error-toned "We can't reach your workspace" with Try again on `inventory_not_ready`; a warning notice when the allowance is full, with Request an increase; the allowance meter footer. Display states come from `displayStatus()`: running, stopped, paused, provisioning (vm_create in the task tray), starting / stopping (power action in `PowerActionRegistry`), failed (session outcome ledger).
- **Safety nets** Ownership (pool and sign-in cluster) is enforced by `vm.Resolve()`, not the list filter. The list DTO carries no address, so a row never offers Connect (no readiness claim without connection data).

Search and status filters persist in the URL on `/vms` and `/search`.
On wide screens the header button hides the sidebar so pages use the full width;
the choice is remembered per browser.
The sidebar puts pinned machines first on this browser. Deleted machines
stay hidden while inventory catches up.

### Bulk power actions

- **Audience** end user
- **Entry** The Select toggle in the `/vms` toolbar (rows show checkboxes only in select mode)
- **Route** `/vms`
- **API** `POST /api/v1/vms/bulk-action`
- **Steps** 1. Turn on Select, then pick machines across one or more clusters (or select the whole page). 2. Pick an action in the bar that appears. 3. Read the per-VM result - each entry is `ok` or `error` with its own message. Done leaves select mode and clears the selection.
- **States** Per-row result, not a single global success/failure
- **Safety nets** Only the valid power actions are accepted (`validActions`, `server/internal/vm/actions.go`): `start`, `stop`, `shutdown`, `reboot`, `reset`, `pause`, `resume`. A partial failure never rolls back the successes - it reports them.

### Create a VM

PVMSS checks current permissions before creating or cloning a VM, including
template creation. Local administrative accounts and users with root
`Administrator`, `PVEAdmin` or `Permissions.Modify` cannot perform these actions
(403). Group assignments count. Promotion leaves existing VMs and pools intact.
If privileges cannot be verified, retry after service recovery (503).
See [service token permissions](configuration.md).

- **Audience** Pool users
- **Entry** Dashboard, machine list or a failed machine's review action
- **Route** `/vms/create`
- **API** `GET /api/v1/vm-create/catalog` and `GET /api/v1/vms?pageSize=100` → `POST /api/v1/vms` → `GET /api/v1/vm-creations` for a template clone, `GET /api/v1/tasks/{upid}` for an ISO
- **Steps** Choose an approved ISO or template. In Simple mode select a size, name, tags and startup options beside the live summary. Detailed mode walks through Base, Disk, Hardware, Network and Review. Submit and follow the task tray.
- **States** A loading skeleton gives way to the form, a catalog retry, an empty catalog notice or a [quota request](#request-a-quota-increase). Incomplete steps block submission. Inputs survive mode changes and recoverable errors until reload.
- **Safety nets** The server checks catalog approvals, hostname uniqueness within the pool (`name_taken`), quota, size limits and live free space per storage. It retries VMID collisions and always adds the `pvmss` tag.

#### Installation choices

| Choice | Behavior |
| --- | --- |
| Sign-in | Clones of a Linux template with a cloud-init drive accept a user name, a password and SSH public keys (`cloudInit` on `POST /api/v1/vms`), written through native Proxmox options before the first start. If that fails, the clone stays stopped with a warning. `PUT /api/v1/vms/{cluster}/{vmid}/cloudinit` changes the login of an existing VM, from its Overview tab, for the next start by Proxmox. Without them, clones inherit template credentials. ISO users create an account during installation. See [cloud-init](upgrade.md#cloud-init-and-vm-access). |
| Placement | Ready nodes need approved storage, a bridge and a source. Offline nodes are disabled. Automatic placement scores total disk demand. Clones stay on the template node. |
| Template | The list separates templates with a cloud-init drive (cloud images), where users choose their own account, from the others. A template prepared by hand with that drive is listed with the cloud images. PVMSS picks the copy type, not the user: a full copy when the template has a cloud-init drive or when the target storage differs from the template's, a linked clone otherwise. The wizard says when the storage causes a full copy. Inherit CPU and memory unless a profile overrides them. The boot disk can grow. If adding a disk fails, the clone stays stopped with a warning and remaining steps are skipped. A failed hardware, disk resize or start step keeps the clone and shows a warning. If the `pvmss` tag cannot be set, the clone stays stopped and the warning says to contact the administrator, because PVMSS cannot list it. See [leaving the page](#leaving-the-page-during-a-clone). |
| Disks | Simple mode uses one boot disk. Detailed mode adds disks with individual bus, storage and size. Count inherited disks toward `maxDisksPerVM` (0 means unlimited) and all sizes toward `maxDiskPerVMGB`. Bus limits are VirtIO 16, SCSI 31, SATA 6 and IDE 2. |
| ISO | Boot disk first, installer second. Linux is the default. Windows uses SATA and defaults to E1000. Windows 11 enables UEFI and TPM 2.0. UEFI starts with an empty key store. Simple mode always uses UEFI; only Detailed mode offers SeaBIOS. |
| CPU | ISO installs prefer the highest common model across online nodes, in order `x86-64-v3`, `x86-64-v2-AES`, `host`. Unreadable flags default to `x86-64-v2-AES`. Clones retain the source model. |
| Network | Choose approved Linux bridges, Open vSwitch bridges or SDN VNets and VirtIO, E1000 or RTL8139 per NIC. VMXNet3 is also available when editing. Infrastructure > Bridges warns when a VNet cannot accept an isolation VLAN or NIC tag. The Proxmox firewall stays enabled and policy may impose an isolation VLAN. A clone keeps its template's cards; if an [address range](#ip-address-ranges) covers the first one, a Linux cloud-init clone gets a free fixed address there. A full range refuses the creation (`no_free_address`). |

### Operate a single VM

- **Audience** end user
- **Entry** View details / the name link on a `/vms` row, an Activity row, the sidebar machines drawer
- **Route** `/vms/[cluster]/[vmid]`
- **API** `GET /api/v1/vms/{cluster}/{vmid}` → `GET /api/v1/vms/{cluster}/{vmid}/cloudinit` (SSH user, when connectable) → `POST .../actions` + `GET .../status` (header power action) plus the per-tab endpoints below
- **Steps** 1. The header shows the OS mark, name (click to rename), identity line (size, VM id, cluster), status pill, "Open the console" (disabled with a hint unless running), the state-appropriate power action (Start machine, or Shut down with an inline confirmation) and one overflow menu with the other applicable power actions, Duplicate, Delete and, for admins, the SeaBIOS retrofit. 2. Overview (default tab): the SSH command built from the address the guest agent reports, with Copy; a stopped machine gets a compact card with Start; a Details rail (size, disk, VM id, cluster, node/pool for admins, lease + extend) and the editable description; usage charts. 3. Disks, Network, Hardware, Snapshots: one flat tab per panel. 4. Activity: the per-machine audit trail, paged newest first; rows carry checkboxes with a per-page select-all, and Export CSV downloads either the checked rows or, when nothing is checked, every entry inside the chosen range (24h / 7d / 30d / All - fetched page by page client-side, stopping once an entry is older than the range).
- **States** Detail skeleton on first load. Banners above the tabs, in priority order: shutdown confirmation; provisioning (4-step panel, "Back to my workspace"); failed ("Review the request"); starting / stopping. Overview tab (`connectState()` in `connection.ts`): "SSH isn't available right now" with an inline Start button when not running; "Installation in progress" while an ISO is mounted and the machine boots from it or reports no address yet; new machines boot disk-first, so a reboot after the install lands on the disk even with the ISO still mounted (console as primary action, "Eject the ISO" calls `PATCH .../cdrom` with `disconnect`); otherwise "Connect with SSH" only with a reported address, else "The address isn't available yet" with a hint per guest-agent state (disabled, unreachable: install `qemu-guest-agent`, answering without an address: network not configured yet). PVMSS never probes port 22 (the address is guest-reported, so a probe would be an SSRF vector). The console opens in a new tab and is offered only while running. The History charts collapse to a single muted note while the machine is not running. The Snapshots and Activity panels mount lazily. When Proxmox reports that the machine cannot be snapshotted, the Snapshots tab names each disk and storage at fault and disables creation and scheduling. Existing snapshots can still be restored or deleted. PVMSS creates qcow2 disks on directory, NFS and CIFS storages, and the storage pickers say whether snapshots are possible (nothing on LVM, where only Proxmox can tell). On ZFS and on storages with `snapshot-as-volume-chain`, Proxmox only restores the most recent snapshot; the task tray shows its refusal for an older one.
- **Safety nets** Starting a VM automatically ejects an ISO deleted from storage or disabled in the catalog and records the ejection in the audit log. Every write is gated by `vm.Resolve()` inside the handler; destructive actions each get their own dialog. The address is never guessed and the user is a visible `USER` placeholder when PVMSS does not know it. Shut down is a graceful shutdown (named as such in the confirmation), never a forced power-off.

| Tab | Actions | API |
| --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------- |
| Overview | copy the SSH command or read the Windows RDP address and port 3389, open the console in a new tab, start a stopped machine, edit the description, extend the lease | `GET .../cloudinit`, `PATCH .../{vmid}`, `PUT .../lease` |
| Header | power actions (shutdown = guest-agent/ACPI only, no auto force-stop; stop/reset confirm first), rename, Duplicate, Delete (dialog), SeaBIOS retrofit (admin) | `POST .../actions`, `POST .../clone`, `PATCH .../{vmid}`, `DELETE .../{vmid}`, `POST .../retrofit-seabios` |
| Disks | add, grow, detach or boot once from CD-ROM | `POST .../disks`, `PUT .../disks/{diskKey}/resize`, `DELETE .../disks/{diskKey}`, `POST .../boot-cdrom` |
| Network | edit bridge, model, VLAN and rate limit | `PUT .../network` |
| Hardware | CPU/RAM, tags (admin-curated picker), CDROM | `GET .../hardware-options`, `PUT .../hardware`, `PATCH .../cdrom` |
| Snapshots | create with or without RAM, inspect configuration, rollback, delete, automatic schedule (daily or weekly, keep N) | `GET`/`POST .../snapshots`, `POST .../snapshots/{name}/rollback`, `DELETE .../snapshots/{name}`, `GET .../snapshots/{name}/config`, `PUT`/`DELETE .../snapshot-schedule` |

Dialogs: `DeleteVmDialog`, `CreateSnapshotDialog`, `RollbackSnapshotDialog`,
`DeleteSnapshotDialog`, `CloneVmDialog`. A destructive action without a
dialog is a bug.

Rename validates as a hostname (lowercase, ≤63 chars, `hostnameRe` in
`vm/actions.go`) because the name becomes a DNS label on the guest. Create,
rename and duplicate convert capital letters to lowercase first, and the form says so.

### Duplicate a VM

- **Audience** end user
- **Entry** "Duplicate" item in the VM detail header overflow menu (`VmActionBar.svelte`)
- **Route** `/vms/[cluster]/[vmid]` (dialog on the same page), then `/vms` once the task finishes
- **API** `POST /api/v1/vms/{cluster}/{vmid}/clone` `{name}` (202 once Proxmox accepts the clone), then `GET /api/v1/vm-creations` polled by the task tray
- **Steps** 1. Click Duplicate. 2. The dialog suggests `<name>-copy` (editable, DNS-label rules). 3. Confirm. 4. The task tray tracks the clone like a creation; the copy appears in the list once the task is done. The copy keeps the source's hardware, disks, NICs, tags and pool.
- **States** Button disabled while another action is in flight. Dialog shows the server message for a taken name (`name_taken`) or an unapproved bridge (names it). A failed clone surfaces as a task error toast. Cloning a running VM is allowed and is documented as crash-consistent.
- **Safety nets** `vm.Resolve()` gates the source (pool scoping); quota and name uniqueness reuse the create reservation; node capacity is checked on the source node; full clone only (a linked clone would share the source disks); the clone stays on the source node; administrators cannot clone (no personal pool). See [leaving the page](#leaving-the-page-during-a-clone).

### Leaving the page during a clone

- **Audience** Pool users
- **Entry** Any page, after a template creation or a duplication
- **API** `GET /api/v1/vm-creations`: the caller's own clones on their cluster, running or finished in the last 7 days (`running`, `done`, `failed`, `interrupted`), with the `warnings` of failed steps
- **Steps** 1. Start the clone. Refusals (quota, name, catalog) come back at once. 2. Leave, reload or close the page. 3. Come back: a clone still running is in the task tray and on the Activity page; a finished one is in the header bell with its warnings.
- **States** The machine shows as being prepared while its clone is followed. A failed clone gives the Proxmox reason. After a restart of PVMSS, a clone goes on as running. An interrupted one asks the user to check the machine.
- **Safety nets** The server finishes every step without the page. If PVMSS stops, the next start resumes the clone: it holds the name, quota slot and address again, waits for the Proxmox task, checks that the VMID still holds the same machine, then runs only the missing steps. A clone that failed meanwhile is removed. The remaining steps are saved with the creation until it ends, including the user name and the public SSH keys of the sign-in, but never its password: a machine whose password was not set before the stop stays stopped with the usual sign-in warning. A creation becomes `interrupted`, and its VM is kept as it is, when the clone or the cluster does not answer within 10 minutes, when the VMID holds another machine, or when PVMSS starts more than 24 hours after the creation. The server log names the VM.

### Extend a VM lease

- **Audience** end user (owner), admin
- **Entry** "Extend lease" on every lease warning: the machine list row, the dashboard card "Leases that need your attention", the notice at the top of the machine page, and the row in the admin machine list. Before the first warning, the "Lease" row in the Details rail of the Overview tab. The notification bell links to the machine page
- **Route** `/vms`, `/dashboard`, `/vms/[cluster]/[vmid]`, `/admin/vms`
- **API** `GET /api/v1/vms?lease=expiring&sortBy=expiry` and `GET /api/v1/vms/{cluster}/{vmid}` (`lease`: `expiresAt`, `stage`, `since`, `deletesAt`) → `PUT /api/v1/vms/{cluster}/{vmid}/lease` with `{"days": 30}`
- **Steps** 1. The owner is warned some days before the expiry (7 by default, set per cluster), then again on the last day. 2. Click "Extend lease": 30 days are added, up to the cluster's lease length counted from today. 3. The warning goes away. 4. Without an extension, PVMSS stops the VM at expiry, then deletes it with its disks after the grace period (7 days by default). The owner can extend during the grace period too, then start the VM.
- **States** The `stage` is `active`, `soon`, `last_day`, `expired` (past the expiry, not stopped yet) or `grace` (stopped, deleted after `deletesAt`). Each stage is one notice in the bell, unread until the bell is opened, also after a reload or a new sign-in. A refused extension shows a toast and keeps the warning. A VM without a lease, or on a cluster with leases off, shows nothing.
- **Safety nets** `vm.Resolve()` gates the extension (owner or admin only). Refused with 409 `lease_disabled` when the cluster's lease length is 0, 404 `lease_not_found` when the VM has no lease. Each extension writes a `vm.lease_extended` audit row. Extensions are unbounded in count; the audit trail is the control. Starting a VM during its grace period is allowed and does not change the deletion date.

The creation wizard and the Duplicate dialog say when the new machine expires.

Admins can exempt a VM from expiry through the API with
`DELETE /api/v1/vms/{cluster}/{vmid}/lease`.

### Schedule automatic snapshots

- **Audience** end user
- **Entry** Snapshots tab of a machine (schedule form above the list)
- **Route** `/vms/[cluster]/[vmid]?tab=snapshots`
- **API** `GET .../snapshots` (returns the schedule), `PUT .../snapshot-schedule`, `DELETE .../snapshot-schedule`
- **Steps** 1. Choose Daily or Weekly (Off removes the schedule). 2. Set how many snapshots to keep. 3. Save. Every 15 minutes the sweeper takes a snapshot once the interval has passed since the last one, even when the machine is stopped. Automatic snapshots are named `pvmss-auto-YYYYMMDD-HHMM` and show an `auto` badge; beyond the number kept, the oldest automatic snapshots are deleted.
- **States** The form mirrors the stored policy. Below it: "No automatic snapshot taken yet" or "Last run `<date>`". A save, or turning the schedule off, shows a toast. A save error is shown under the form. A failed automatic snapshot (limit reached, task failed, cluster unreachable when due) or a failed cleanup of old ones shows an alert under the form until a later pass succeeds. While the page is open it refreshes every minute and toasts a new run or a new failure. A machine locked by another task is skipped and retried on the next pass; an unreachable cluster is skipped with a warning.
- **Safety nets** Keep must stay below the machine's snapshot limit (rejected on save, and the sweeper refuses to create when manual snapshots fill the cap). Manual snapshots are never pruned. Off keeps the snapshots already taken. A machine deleted outside PVMSS has its schedule removed by the sweeper.

### Open the console

- **Audience** end user
- **Entry** "Open the console" in the detail Overview tab (offered only while running)
- **Route** `/vms/[cluster]/[vmid]/console`
- **API** `POST /api/v1/vms/{cluster}/{vmid}/vnc-ticket` → `GET /api/v1/vms/{cluster}/{vmid}/console/websocket`
- **Steps** 1. Request a short-lived VNC ticket. 2. Upgrade to a WebSocket proxied to Proxmox. 3. The same `VmActionBar` power actions are available on the console page (delete stays details-only). A **serial** client (xterm.js) runs the parallel path `POST …/serial-ticket` → `GET …/serial/websocket`; `POST …/serial` adds a serial port to a VM that has none.
- **Keyboard** Templates built from a cloud image carry `keyboard: en-us`, because their guest starts with a US layout. For their VMs the graphical console sends the US keys that produce each typed character. This needs no choice. **Wrong characters when you type?** above the console explains it and stops it, for a guest whose layout the user changed; the browser remembers it per VM. Accented letters cannot be typed on a US layout. Other VMs keep noVNC's behavior.
- **States** Connection failure surfaces as a console error, not a blank frame
- **Safety nets** Tickets are per-VM, single-use, and issued only after the ownership check; CSWSH origin check on the upgrade; dev note - the Vite dev server must run under Node, not bun, or the WebSocket breaks with a 1006

Console and metrics streams recheck the session every 30 seconds and close
when it ends. Admins can switch UEFI to SeaBIOS (`POST …/retrofit-seabios`)
after confirmation for running VMs. TPM or Secure Boot blocks the switch.

### Review a smaller VM size

Below the Overview charts, a running VM can show an optional suggestion from
`GET /api/v1/vms/{cluster}/{vmid}/sizing`. Hardware opens without changing
anything. Applying a resize restarts the VM. Auditors see only the text.

Each resource needs 672 known half-hour maxima at its current size over 30 days.
CPU must stay below 25% at the 99th percentile. Rare peaks are shown separately.
RAM must peak below 40%, with guest readings distinct from host usage and no
explicit balloon setting. Suggested sizes halve the allocation, rounded up,
with floors of one vCPU and 2 GB (4 GB on Windows). The summary is cached for
12 hours. Short bursts and seasonal workloads may be missed, and Linux file
cache can hide opportunities. Missing data or a failed request leaves no hint.

### View VM metrics history

- **Audience** end user
- **Entry** `VmMetricsRow` in the detail page's Overview tab
- **Route** `/vms/[cluster]/[vmid]`
- **API** `GET /api/v1/vms/{cluster}/{vmid}/metrics/history?range=hour\|day\|week`
- **Steps** 1. Row loads history for the default "hour" range on mount. 2. User toggles hour/day/week; each toggle re-fetches and re-renders only the four charts. 3. Pointing at a chart shows the value and time of that moment on all four.
- **States** Skeleton cards while loading; an inline error banner on fetch failure; a single muted note ("History is recorded while the machine runs.") while the machine is not running; charts render via hand-rolled SVG (`LineChart.svelte`), no charting library. Two charts per row when the card is wide enough, else one
- **Safety nets** Resolved and ownership-checked the same way as every other VM read (`vm.Resolve()`); a stale in-flight response from a prior range switch is discarded, never overwrites the current one
- **Reused VMIDs** Proxmox keeps metrics by VMID, so points older than the VM (the latest of its config creation time, its registration time (`rtime`, Proxmox VE 9.2.33 and later) and its last create, clone or delete in the audit log) are dropped on the server. A VM older than `rtime` gets one with its first config change after the Proxmox upgrade: its history is kept if it was already running then, otherwise it restarts from that change, once

### Follow activity

- **Audience** end user
- **Entry** Sidebar → Activity (its count chip shows operations in flight)
- **Route** `/activity`
- **API** `GET /api/v1/vms?pageSize=20` → `GET /api/v1/vms/{cluster}/{vmid}/audit` per machine (merged client-side, newest first, 25 rows); in-progress rows come from the task tray and the power-action registry, no extra call
- **Steps** 1. In progress: creations, snapshot work and power actions running now, each linking to its machine. 2. Recent updates: the merged audit trail of the user's machines (plain-language action, actor, time), each row linking to the machine. 3. The timeline reloads when a tracked task finishes.
- **States** "In progress" only renders while something runs; skeleton lines while the timeline loads; "All quiet for now" with Go to my machines when there is no history; an error state with Try again. One machine whose audit read fails is skipped, the rest still render.
- **Safety nets** Read-only. Every row is a recorded audit entry or a tracked operation, nothing is inferred; audit reads go through the per-VM endpoint, so ownership is checked by `vm.Resolve()` for each machine.

### Account and preferences

- **Audience** end user
- **Entry** The Appearance button (paintbrush) at the bottom of the sidebar for appearance and palette, or the account menu in the top bar, then the name entry
- **Route** `/profile`
- **API** none - identity comes from the session (`GET /api/v1/auth/me`, already loaded by the shell); preferences persist in `localStorage` (`pvmss-theme-v1`, `pvmss-dark-palette-v1`, `pvmss-locale`)
- **Steps** 1. See who is signed in and on which cluster. 2. Choose light, dark or system and select a palette shared by both modes (Braise, Ardoise, Encre, Boréal or Obsidienne). 3. Pick the interface language.
- **States** None beyond the shell's own loading; preferences apply immediately and survive a reload
- **Safety nets** Nothing destructive. Sign-in is the user's Proxmox account; the page says so and there is no API-token screen: PVMSS has no personal API tokens.

### Set pool CPU and memory limits

Each pool shares a vCPU and RAM budget within one cluster. Set the defaults
under **Limits**. In the pool details, leave a resource blank to inherit its
default or enter 0 for unlimited. The form shows RAM in GiB.

All managed VMs count, including stopped VMs and pending configuration changes.
Lowering a limit leaves existing VMs intact. PVMSS rejects only growth beyond
the affected limit, including snapshot rollback. Administrator changes count
even when they exceed a limit. Direct Proxmox changes bypass these checks and
appear after inventory refresh. Quota requests change only the VM count.

The policy and override APIs use `maxPoolVcpus` and `maxPoolMemoryMB`.
An older policy import preserves omitted limits on each target cluster.
The list and creation catalog expose `usedVcpus` and `usedMemoryMB` in
`quota`. VM details expose the same fields in `resources`. ISO creation,
template clones, duplicates, hardware edits and rollbacks return
`resource_quota_exceeded` when growth exceeds either budget.

### Request a quota increase

- **Audience** end user
- **Entry** "Request an increase" in the quota-reached block of `/vms/create` or the allowance-full notice on `/vms`; "Request machines" on the `/vms` first-visit card when the allowance is 0
- **Route** `/vms/create`
- **API** `GET /api/v1/quota-requests/mine` (on page load) → `POST /api/v1/quota-requests` (409 `quota_request_pending` with the open request's id when one is already open)
- **Steps** 1. Open the create page while the pool allowance is used up. 2. Choose "Request an increase". 3. Enter the number of machines needed (above the current allowance) and a one-line reason. 4. Send. The button becomes a "Request pending" chip. 5. After an admin decides, the next visit shows "Approved" or "Declined"; a declined request can be filed again.
- **States** Loading: nothing until the latest request is read. Pending: chip with the requested number. Approved or declined: one line with the outcome. Error: the dialog shows the server message and Send stays disabled until the form is valid.
- **Safety nets** Cluster and pool come from the session, never from the request body. One open request per user and pool (database index). Reason required, 500 characters maximum. Requested number above the current allowance and at most 100000. Rate limited with the VM write limiter and CSRF protected.

## Documentation

- **Audience** end user and admin - same pages, different visibility
- **Entry** Sidebar → Help & guides (pool users), Documentation (admins), the list's "Open the guide", the home page (signed out)
- **Route** `/docs` ("Help & guides"), `/docs/[id]`
- **API** `GET /api/v1/docs` → `GET /api/v1/docs/{id}?lang=` (per article, on first open)
- **Steps** 1. The index lists pages filtered by audience and language as numbered accordions ("01 - …"), the first one open. 2. Opening an article fetches its server-rendered markdown into the accordion. 3. "Open as a page" deep-links to `/docs/[id]?lang=`. An aside explains the few concepts a beginner needs (size, SSH, console, allowance).
- **States** Loading line; "No documentation pages yet"; per-article loading and error lines; bilingual (EN + FR) per page with a language selector
- **Safety nets** Admin-audience pages are hidden from the list _and_ return 401/403 on direct access - the handler resolves the caller itself rather than relying on the list filter

The system seeds articles once and preserves admin edits.

## Administration

The server checks admin access and applies local role permissions to both
admin and shared VM routes. Requests without a valid session receive 401.
A signed-in user without the required permission receives 403. Navigation comes from
`web/src/lib/features/chrome/admin-nav-items.svelte.ts`.

| Group | Routes | What it does |
| -------------- | ---------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Dashboard | `/admin` | Overview (`GET /api/v1/admin/dashboard`), with an onboarding checklist until the catalog, a profile and a user (or SSO) exist - steps can also be marked done by hand, individually or all at once (`PUT /api/v1/admin/onboarding`) |
| Infrastructure | `/admin/nodes`, `/admin/clusters`, `/admin/vms` | Approve nodes; cluster CRUD with connection tests and the latest 100 results per cluster; every PVMSS machine of every user and pool with power actions |
| Resources | `/admin/storages`, `/admin/isos`, `/admin/templates`, `/admin/bridges` | Toggle what users may pick; remove orphaned approvals for every discovered kind. Templates also show CPU, memory, disk and NIC details and a health badge per warning, and can be edited or deleted (see [below](#edit-or-delete-a-template)) |
| Provisioning | `/admin/profiles`, `/admin/tags` | CRUD for hardware profiles (label, sizing, bus, optional description) and curated tags |
| Policy | `/admin/pools`, `/admin/policy`, `/admin/policy/nodes`, `/admin/quota-requests` | PVMSS sign-in users with dedicated VM pools and cascade delete; quotas, gabarit limits (a new cluster starts at 1 socket, 4 cores, 16 GB memory, 256 GB per disk, 2 disks and 2 network cards per VM) and per-pool overrides; per-node capacity; pending quota increase requests |
| System | `/admin/appinfo`, `/admin/docs`, `/admin/recovery`, `/admin/settings` | App info; documentation CMS; recovery assistant; audit log with retention (`GET/PUT /api/v1/admin/audit/config`, `GET …/audit/prune-preview`); DB export/import |

### Admin dashboard

On `/admin`, complete onboarding or mark steps done (`PUT /api/v1/admin/onboarding`).
Alerts link to offline or incomplete nodes, unreachable clusters, unmanaged
VMs, quota pressure, pending requests, expiring leases and failed snapshots. Check CPU or RAM
at 90% and storage at 85% or 95%. The dashboard groups nodes by cluster,
counts shared storage once and shows the busiest VMs and eight latest audit entries.

### Cluster management

Add, test, edit or remove connections at `/admin/clusters`.
Open `/admin/clusters/[name]` for Status, Infrastructure and Connection.
The detail API is `GET /api/v1/admin/clusters/{name}`.
`GET /api/v1/admin/clusters/{name}/tests?limit=N` returns the latest 100 connection tests per cluster.

- Change the display label without affecting URLs. Confirming an ID rename
  (`PUT /api/v1/admin/clusters/{name}/rename`) moves settings and audit history to the new ID.
  Old links stop working.
- Disable creation with `PUT /api/v1/admin/clusters/{name}/vm-creation`. Create and clone return
  403 `vm_creation_disabled`. Existing machines remain operable.

### Announcements and maintenance mode

- **Audience** admin (auditors read the list)
- **Entry** Sidebar → Administration → System → Announcements
- **Route** `/admin/announcements`
- **API** `GET /api/v1/admin/announcements` → `POST /api/v1/admin/announcements`, `PUT /api/v1/admin/announcements/{id}`, `DELETE /api/v1/admin/announcements/{id}`. Every page reads `GET /api/v1/announcements`.
- **Steps** 1. Create an announcement: a plain-text message, a severity, and optional start and end dates in your local time, typed or picked on a calendar with a time grid. 2. Choose whether public pages show it and whether users can dismiss it. 3. To block PVMSS, tick **Maintenance**. Without dates it starts when you save and ends when you turn it off. With dates it starts and ends by itself.
- **States** Active, scheduled, ended or off. Open pages follow within 30 seconds. An edited announcement shows again to users who dismissed it.
- **Safety nets** A confirmation precedes a change that blocks users now. Turning a maintenance off needs none. Every change is audited (`announcement.*`).

A maintenance shows its message only while it blocks. To warn users in
advance, publish a separate announcement that names the date.

While a maintenance runs:

| Who or what | Effect |
| --- | --- |
| Users | Signed out. They see the message and the expected end, and every API route answers 503 `maintenance`. Password, TOTP and SSO sign-in are refused. |
| Open consoles and live metrics | Closed within 30 seconds. |
| Administrators, operators and auditors | Keep working and can sign in. A banner reminds them that the mode is on. This includes Proxmox administrators. |
| VMs, and Proxmox tasks already accepted | Continue. |
| Automatic snapshots | Paused. Due ones run after the end. |
| Expired leases (stop and deletion) | Paused, then held for 24 hours after the end, so users can renew a lease that expired meanwhile. Their webhook events wait too. |
| `/health` | Unchanged. |

The mode is stored in the database, so it survives a restart. A database
import leaves announcements out. If no administrator can sign in, use
[`PVMSS_MAINTENANCE_DISABLED`](configuration.md#leave-maintenance-mode-without-an-administrator).

### Audit and settings

Filter the audit log at `/admin/settings` by action, severity and dates.
`GET /api/v1/admin/audit/export` exports up to 50,000 matching rows as CSV.
`X-PVMSS-Truncated: 1` means the range needs narrowing. Preview pruning
before changing retention. [Log level changes](observability.md#changing-the-level-without-a-restart)
last until restart. Only the owner can reveal masked configuration on
`/admin/appinfo`, and the reveal is audited.

### Send notifications by email

Under **Settings > Notifications**, save the [SMTP configuration](configuration.md#outgoing-email),
send a test to the administrator mailbox and enable email. Administrators receive
quota requests and outage reports. Users receive decisions, lease alerts and failed
snapshot notices. In **Profile > Email notifications**, users can override the
Proxmox address and turn off decisions or snapshot failures. Clearing the address
restores the Proxmox default. A webhook can run independently.

### Send events to webhooks

- **Audience** full administrator
- **Entry** Admin > Settings > Notifications
- **Route** `/admin/settings?tab=notifications`
- **API** `GET` and `POST /api/v1/admin/notifications/webhooks` → `PUT` and `DELETE .../webhooks/{id}` → `POST .../webhooks/{id}/test`
- **Steps** 1. **Add a webhook** and name it. 2. Choose the format (JSON, Slack, Teams or Discord), enter the URL and, for JSON, a signing secret. 3. Select the events and save. 4. Send a test from the list.
- **States** Up to 10 webhooks, each with its own events. The list shows for each one its stored sending state, format, destination host, secret presence, private address rule and events. A test uses the saved settings and works while sending is off. Deleting a webhook drops its waiting notifications and history. The page lists the latest 10 notifications with their webhook, status and reason of a failure. Lease events follow the daily lease check, once per lease date, and wait during a maintenance and its 24-hour hold.
- **Safety nets** The URL and the secret are encrypted and never returned. Internal addresses are refused. Delivery runs in the background with limited retries. Changes and tests are audited (`admin.webhook.create`, `admin.webhook.update`, `admin.webhook.delete`, `admin.webhook.test`).

See the [event list, message format and signature](configuration.md#outgoing-webhook).

### Create or edit a VM profile (expert mode)

- **Audience** admin
- **Entry** Sidebar → Administration → Catalog → VM profiles → New profile / Edit, then **Expert mode** in the dialog
- **Route** `/admin/profiles`
- **API** `GET /api/v1/admin/profiles` → `POST /api/v1/admin/profiles` (create) or `PUT /api/v1/admin/profiles/{id}` (edit)
- **Steps** 1. Open the create or edit dialog. 2. Click **Expert mode**: the editor is seeded with the current values as one JSON object (`label`, `sockets`, `cpuCores`, `memoryMB`, `diskGB`, `bus`, optional `description`). 3. Edit the JSON. 4. Submit: the browser validates field names, types and ranges against the PVMSS rules, then sends the same payload as the form. 5. Click **Form mode** at any time to return to the fields: the editor draft is discarded and the form values kept while it was open are restored, even when the JSON is invalid.
- **States** Invalid JSON or a rule violation shows an `Alert` inside the dialog and leaves the draft intact; a failed API save keeps the dialog open with the store's `saveError`; a successful save closes it and refreshes the table.
- **Safety nets** Unknown and missing fields are rejected before any request; sizing ranges, bus choices and the 500-rune description cap mirror the server checks; the server still validates on save. The profile id is derived from the label and enable/disable remains a separate list action, so expert mode cannot silently change those.

Profile ordering controls the size picker. JSON export and import preserve
IDs across renames. Choose target clusters and whether to overwrite existing
profiles. Descriptions support up to 500 characters of sanitized Markdown.

### Manage PVMSS users

- **Audience** admin
- **Entry** Sidebar → Administration → Users and limits → Users
- **Route** `/admin/pools`
- **API** `GET /api/v1/auth/clusters` → `GET /api/v1/admin/pools?cluster=` → `POST /api/v1/admin/pools?cluster=` → `DELETE /api/v1/admin/pools/{name}?cluster=`
- **Steps** 1. Choose a cluster. 2. Create a user with a short name and optional VM-pool comment. PVMSS provisions a Proxmox account (`pvmss-{name}@pve`) and matching VM pool (`pvmss-{name}`). 3. Copy and securely share the generated sign-in credentials with the user. 4. Search existing users and review each account's VM count, or click an account to inspect it. 5. Delete a user only after reviewing the confirmation that its VM pool and VMs are permanently removed.
- **Grant access** Instead of creating a user, pick a `pve`, `pam`, LDAP, AD or OpenID realm and an existing account. PVMSS creates a pool named after the full identity (`alice@corp` -> `pvmss-alice-corp`) and grants it. An external identity unknown to Proxmox can be registered by name; PVMSS creates no directory account and handles no password. Administrators and already assigned accounts are excluded. They sign in as `alice@corp`.
- **States** `TableSkeleton` while loading; `EmptyState` before the first account; inline validation and API errors in the create dialog; a credentials banner after creation; an error if a cluster cannot be reached; a deletion warning if PVMSS cannot remove the Proxmox account.
- **Safety nets** Admin-only API authorization; names are validated and duplicate pools rejected server-side; passwords are randomly generated, shown only once, and never stored; deletion confirms the destructive VM cascade and reports if account cleanup fails.

### Manage sign-in realms

- **Audience** local PVMSS administrator
- **Entry** Admin > Clusters > a cluster > **Realms**
- **Route** `/admin/clusters/{name}?tab=realms`
- **API** `GET /api/v1/admin/clusters/{name}/realms` → `PUT .../realms/{realm}` → `POST .../realms/{realm}/review` → `GET .../realms/{realm}/grants` → `POST .../realms/{realm}/grants/{pool}/approve`
- **Steps** 1. Open the tab, which reads the realms from Proxmox. 2. Enable the realms users may sign in with. 3. After a replacement, enable the realm, open **Review grants** and approve each access.
- **States** Upgrade migration pending; discovery failed; realm unavailable; grant approved, waiting, orphaned, account disabled or verification unavailable.
- **Safety nets** `pve` is locked. Disable and Require revalidation show affected users, sessions and VMs before acting. Proxmox administrators are refused (403). VMs and pools are never changed. Every change is audited.

Disabling access (`PUT /api/v1/admin/pools/{name}/disabled`) revokes sessions
and sends password and SSO users to `/account-disabled`. The Proxmox account
is unchanged. Admins cannot disable themselves. Export includes these blocks.
Deleting a managed pool ends sessions and removes member VMs but retains
linked and SSO accounts.

### Inspect a PVMSS user

- **Audience** admin
- **Entry** `/admin/pools` -> account name link
- **Route** `/admin/pools/[name]?cluster=`
- **API** `GET /api/v1/admin/pools/{name}?cluster=`
- **Steps** 1. Open a user from the pools list. 2. Overview tab (default): the usage stats, the account card (sign-in username, pool, cluster, provisioning date, comment), the VM allowance meter and the quota override. 3. Members tab: member VMs (status, uptime, vCPU/RAM/disk, IPs), each linked to its VM page. 4. Activity tab: recent activity - the user's own actions plus admin actions on the pool - and the danger zone for managed pools. `?tab=` deep-links each view.
- **States** Skeleton cards on first load; `EmptyState` when the pool has no VMs; "no recorded activity" when the audit log is empty; 404 alert for an unknown pool; unmanaged pools render read-only (no danger zone) with a "Proxmox" badge.
- **Safety nets** Both route and API require admin. VM rows are read-only links - power actions stay on the VM page. Delete is gated on the `managed` flag and reuses the cascade confirmation; audit failures degrade to an empty feed rather than failing the page.

### Reset a PVMSS user's password

- **Audience** admin
- **Entry** `/admin/pools/[name]?cluster=` → "Reset password" under the sign-in username on the Overview tab's account card
- **Route** `/admin/pools/[name]?cluster=`
- **API** `PUT /api/v1/admin/pools/{name}/password?cluster=`
- **Steps** 1. Open a managed user's detail page. 2. Click "Reset password". 3. Read the warning: the current password stops working and signed-in sessions end. 4. Leave generation to the server (default), or tick "choose the new password myself" and type it twice. 5. Confirm: the dialog swaps to the new sign-in username and password, shown once with copy buttons. 6. Share the credentials and dismiss.
- **States** The button is absent on unmanaged pools; weak or mismatched custom passwords are blocked in the dialog before any request; an API failure keeps the dialog open with the translated error; on success the form is replaced by the one-time credentials view, which cannot be reopened.
- **Safety nets** Admin-only API plus the `managed` marker enforced server-side (`not_managed`, 409); the old secret stops working immediately and the user's PVMSS sessions on that cluster are revoked - the dialog warns before confirming; the new password is never stored, crosses the wire once in the response and stays out of the audit detail; a pool user deleted directly in Proxmox is recreated with its ACL instead of failing.

### Browse every machine

- **Audience** Administrator and Operator, Auditor for viewing only
- **Entry** Sidebar -> Administration -> Operations -> Machines
- **Route** `/admin/vms`, `/admin/vms/[cluster]/[vmid]`
- **API** `GET /api/v1/auth/clusters` -> `GET /api/v1/vms?scope=all&pool=&status=&lease=&search=&cluster=` -> `POST /api/v1/vms/{cluster}/{vmid}/actions` -> `POST /api/v1/vms/status` (convergence) -> `GET /api/v1/vms/{cluster}/{vmid}` on the detail route
- **Steps** 1. Pick one cluster or All clusters. 2. Search by name, tag, or ID, filter by pool and status (or Lease expiring), sort, and page through the list. 3. Start, force stop, or reset a machine from its row, or open its console in a new tab. 4. Click the row or its name to open the same detail view the owner sees (summary, disks, network, hardware, snapshots, activity); Back returns to All machines.
- **States** `TableSkeleton` while loading; `EmptyState` for "no PVMSS machine yet" (distinct from a filtered no-match); inline `Alert` on a load failure; `MachineStatusPill` with the in-flight power state; `ConfirmDialog` before force stop and reset; success/failure toast per action.
- **Safety nets** Admin-only API authorization; `scope=all` is re-derived from the identity server-side, so a non-admin gets their own pool; every row action and the detail page go through `vm.Resolve()` (unchanged 403/404 semantics); the pool filter narrows a list that is already admin-scoped; forced power cuts confirm first.

### Approve or disable a node

- **Audience** admin
- **Entry** Sidebar → Administration → Infrastructure → Nodes
- **Route** `/admin/nodes`
- **API** `GET /api/v1/admin/nodes` → `POST /api/v1/admin/nodes/toggle`
- **Steps** 1. Pick a cluster from the selector. 2. Search, filter by status or enabled state, and sort by name, status, usage, or VM count. 3. Toggle a node on or off. 4. If disabling a node that has running VMs, confirm the action. 5. A toast confirms the change.
- **States** `TableSkeleton` while loading; `EmptyState` with a link to `/admin/clusters` when no nodes are discovered; a second `EmptyState` with a reset-filters action when filters exclude every row; `ConfirmDialog` when disabling a node with running VMs; usage bars and sortable columns in the table.
- **Safety nets** Disabling a node with running VMs requires confirmation and explains that existing VMs are unaffected; success and error toasts give feedback after the API call; toggling a node off only removes it from the create-VM catalog, never from existing VMs. Enabling a node does not make it usable on its own: the admin dashboard marks it incomplete, with a warning, until an approved storage, bridge and ISO or template exist on it, and the create form hides it meanwhile.

### Inspect a Proxmox node

- **Audience** admin
- **Entry** Admin dashboard node card, or Administration -> Infrastructure -> Nodes -> node name
- **Route** `/admin/nodes/[cluster]/[node]` (`?tab=` health / workloads / hardware, deep-linkable)
- **API** `GET /api/v1/admin/nodes/{cluster}/{name}` (cached inventory only), `GET .../health` (live, plus the ~20 s poll), `GET .../network` (on Hardware tab open), `GET .../pci` (on demand)
- **Steps** 1. Open a node from the dashboard - it lands on the Health tab. 2. Review live meters, uptime/load/kernel/version strip, workload summary and datastore pressure; the tab re-fetches every ~20 s while visible. 3. Open Workloads to review the node's cached QEMU inventory and migrate managed VMs. 4. Open Hardware for CPU spec and network interfaces; expand PCI hardware to fetch the device list on demand.
- **States** Skeleton on first load and per live section (health, network); stale-health warning when live status fails; independent unavailable states for health, network and PCI; empty states when no devices, workloads or datastores are reported; API error alert on load failure.
- **Safety nets** Both route and API require admin. The page offers no VM creation, node changes, PCI scan, or power actions; its only write action is Migrate... (see "Migrate a VM to another node"). Failed live sections do not hide cached inventory or other successful sections; health polling pauses on hidden browser tabs and on the other tab panels.

### Migrate a VM to another node

- **Audience** Administrator and Operator
- **Entry** Open a managed VM and choose **Migrate** from the action menu. Full administrators can also start from a managed VM row on a node detail page.
- **Route** `/admin/vms/[cluster]/[vmid]` or `/admin/nodes/[cluster]/[node]`
- **API** `GET /api/v1/admin/nodes/{cluster}/{name}` (row list, `managed` flag) → `GET /api/v1/admin/vms/{cluster}/{vmid}/migrate` (preflight) → `POST /api/v1/admin/vms/{cluster}/{vmid}/migrate` (`{"target"}`, 202 with `upid`) → `GET /api/v1/tasks/{upid}?cluster={cluster}` (poll)
- **Steps** 1. Click **Migrate...** on a VM. 2. The dialog runs the preflight and shows the current node, the mode (live if the VM runs, offline if stopped), any lock or blocker, local disks, and the candidate nodes. 3. Pick a target (candidates above a node cap carry a warning badge but stay selectable). 4. Click **Migrate...**, review the summary (VM, source, target, live or offline) and click **Confirm migration**. 5. The dialog shows progress and then the result, with Proxmox's reason on failure; the dialog can be closed and the task tray keeps following the task. 6. On success the node list reloads and the VM leaves this node.
- **States** Skeleton while the preflight loads; inline alert with Retry when it fails; alerts for a lock or a live-migration blocker (target choice disabled); "no node can receive this VM" message when there is no candidate; approved nodes that are offline or refused by Proxmox listed as not available with the reason; inline alert when the start request is refused; `role="status"` progress text while the task runs; final success or error message from the task tray toast.
- **Safety nets** Only administrators and operators can migrate. The POST is CSRF-protected and rate limited with the other admin writes. Only approved, online nodes accepted by Proxmox's own precheck are valid targets, and the server re-checks the target at start (same cluster, never the current node). A locked VM, or a running VM with local resources (PCI/USB passthrough), is refused with 409. Explicit confirmation step. One audit row (`vm.migrate`, source and target in the detail) is written only after Proxmox accepts the dispatch; a refused request writes a Warn log line, not an audit row. A failed task leaves the VM on its source node.

### IP address ranges

- **Audience** admin (read-only for auditors)
- **Entry** Sidebar -> Administration -> Infrastructure -> Bridges, section **IP address ranges**
- **Route** `/admin/bridges`
- **API** `GET /api/v1/admin/ip-ranges?cluster=` → `PUT` or `DELETE /api/v1/admin/ip-ranges/{cluster}/{bridge}/{vlan}` (VLAN 0 = untagged)
- **Steps** 1. Add a range: bridge, VLAN, first and last IPv4 address, prefix (16 to 30), and optionally the gateway and up to 3 DNS servers. 2. New clones of Linux cloud-init templates whose first card is on that network get the first free address. 3. The table shows addresses in use out of the total.
- **States** Without a range the network uses DHCP. An inline alert reports a refused range or a failed load.
- **Safety nets** One range per network. An address is reserved atomically before the clone starts and released when the creation fails or PVMSS deletes the VM. PVMSS skips addresses found in the cluster: fixed addresses in cloud-init options and those reported by guest agents. Addresses of VMs deleted directly in Proxmox come back after an hour, only while every node is online. If the address cannot be written, the VM stays stopped with a warning. Duplicating a VM that has a fixed address gives the copy another one, or DHCP without a range. Deleting a range leaves existing VMs alone. Every change is audited.
- **Limits** PVMSS cannot see devices outside Proxmox, nor stopped VMs configured by hand. Changing a VM's bridge or VLAN does not change its address.

### Build a template from a cloud image

- **Audience** admin (auditors see the progress)
- **Entry** Sidebar -> Administration -> Catalog -> Cloud images
- **Route** `/admin/cloud-images`, form at `/admin/cloud-images/new`
- **API** `GET /api/v1/admin/cloud-images?cluster=` (images, import storages, and each node's approved disk storages and bridges) → `POST /api/v1/admin/template-builds` (202) → `GET /api/v1/admin/template-builds?cluster=` (poll)
- **Steps** 1. Search images by file name, filter them by storage or node, and choose one, or type an address and optionally its SHA-256 or SHA-512 checksum. 2. Choose the name, the template's node when the cluster has several, the disk storage and the bridge (shown with its Proxmox comment), then the hardware: vCPU (2), memory (2048 MB), disk (10 GB), UEFI with q35 and a virtio display (on). 3. PVMSS has the node download the image if needed, creates a VM from it with a cloud-init drive, enlarges the disk, converts it to a template and approves it.
- **States** **Recent templates** follows the builds: downloading, copying, converting, then created, or failed with Proxmox's message. The page can be closed meanwhile. An image on a shared storage appears once, with its nodes. Offline nodes are named, because images only they hold are missing.
- **Safety nets** One build at a time per cluster. Only online nodes that reach the image are offered, with their approved storages and bridges; the node must be approved too, because clones stay on it. An image already on the storage is never overwritten. Every start is audited.
- **Limits** The storage needs the **Import** content type. Downloads need `Datastore.AllocateTemplate` and `Sys.AccessNetwork` on the service account. An image larger than the disk asked for keeps its size. Accepted files: `.qcow2`, `.img` (saved as `.qcow2`), `.raw` and `.vmdk`. Progress is kept in memory: if PVMSS restarts, check the Proxmox task log, and delete a VM left unconverted. Most cloud images lack `qemu-guest-agent`.

### Approve a catalog item

- **Audience** admin
- **Entry** Any catalog page under `/admin`
- **Route** `/admin/nodes`, `/admin/storages`, `/admin/isos`, `/admin/templates`, `/admin/bridges`
- **API** `GET /api/v1/admin/{kind}` → `POST /api/v1/admin/{kind}/toggle`
- **Steps** 1. Pick a cluster from the selector. 2. Search, filter by node/state/type, and sort by the available columns. 3. Toggle an item on or off (a shared storage, or an ISO on one, is approved once per cluster and enabled for every node that lists it). 4. A toast confirms the change. 5. It appears in, or disappears from, the create-VM catalog.
- **States** `TableSkeleton` while loading; `EmptyState` with a link to `/admin/clusters` when no items are discovered; a second `EmptyState` with a reset-filters action when filters exclude every row; sortable columns, usage bars for storages, and active-state dots for bridges.
- **Safety nets** Toggling off does not touch existing VMs - it only removes the item from future choices; success and error toasts give feedback after the API call.

Clean up stale approvals after discovery. Templates flag unapproved storage,
missing descriptions and absent guest agents. Bridges exclude OVS.
At `/admin/tags`, the system tag is reserved. Confirm a custom tag's name to
remove it from the catalog. Existing Proxmox VMs keep the tag.

### Edit or delete a template

- **Audience** Administrator; Operator for details and edits only. An auditor sees the list without the details
- **Entry** Administration -> Catalog -> VM templates
- **Route** `/admin/templates`
- **API** `PUT /api/v1/admin/templates/{cluster}/{vmid}` · `POST /api/v1/admin/templates/{cluster}/{vmid}/destroy`. `DELETE /api/v1/admin/templates/{cluster}/{vmid}` only forgets an approval
- **Steps** 1. **Edit** changes the name, sockets, cores, memory and description in Proxmox, for templates made by hand or from a cloud image. 2. **Delete** asks for the template's name, then deletes it and its disks from Proxmox.
- **Safety nets** New VMs start from the new values; existing VMs keep theirs. Proxmox refuses to delete a template whose linked clones still use its disks, and PVMSS says so. Only VMs made from a template without a cloud-init drive, on the template's own storage, are linked clones; VMs made from a cloud image are full copies and outlive it. Before 1.2, a template whose cloud-init drive was not on `ide3` also gave linked clones. The server only touches templates, never ordinary VMs, and refuses a deletion when the VMID now holds a template with another name. Both actions are in the audit log. Values above the limits in `/admin/policy` are accepted, but users then cannot create a VM with the template's own hardware.
- **Upgrading** Values that 1.1 saved in PVMSS only are still shown in the list, and the edit form says they are not in Proxmox yet. Saving writes the form to Proxmox and removes them from PVMSS.

### Configure cluster TLS

- **Audience** admin
- **Entry** Administration -> Infrastructure -> Clusters -> Add or Edit a cluster -> "TLS certificates" section
- **Route** `/admin/clusters` (dialog, no page of its own)
- **API** `GET /api/v1/admin/clusters` (summaries: CA subject and expiry, pinned fingerprints, client certificate subject, `clientKeySet`) → `POST /api/v1/admin/clusters` or `PUT /api/v1/admin/clusters/{name}` (`tls`: `caPem`, `nodeFingerprints`, `clientCertPem`, `clientKeyPem`; an omitted field keeps the stored value) → `POST /api/v1/admin/clusters/{name}/test` (returns `tlsStatus`)
- **Steps** 1. Paste the cluster CA certificate (Proxmox: `/etc/pve/pve-root-ca.pem`) into the CA field, or pin the node SHA-256 fingerprints (one per line or comma-separated, colons allowed). 2. Optionally add a client certificate and its key for mTLS. 3. Save; the dialog shows the subject and expiry of each stored certificate. 4. Run **Test**: `verified`, `skipped` (verification disabled) or `failed` with a reason (unknown CA, host name mismatch, expired, fingerprint mismatch).
- **States** Stored certificates shown as summaries (no PEM echoed back); the Test result says "TLS certificate verified", "verification is disabled" or "verification failed" with the reason; the cluster detail page (`/admin/clusters/{name}?tab=connection`) shows the verification state plus the CA subject and expiry, pinned fingerprints and client certificate state.
- **Safety nets** Each PEM field is capped at 64 KiB; a CA field holding anything but CERTIFICATE blocks (a private key, for example) is refused; the client certificate and key must be sent together and must match (400 `invalid_tls`, messages never echo key material). The client key is encrypted at rest and never returned (only `clientKeySet`). Changing the URL, skip-verify or any trust anchor without re-entering the token secret is refused (400 `token_secret_required`), so the stored token never reaches a different peer. Pinned fingerprints replace the chain and host name checks by design.

### Decide a quota request

- **Audience** Administrator and Operator, Auditor for viewing only
- **Entry** "Quota requests waiting" row in the dashboard needs-attention block, or the "Quota requests" entry of the Operations group in the admin sidebar (`/admin/quota-requests`)
- **Route** `/admin/quota-requests`
- **API** `GET /api/v1/admin/quota-requests?status=pending` → `POST /api/v1/admin/quota-requests/{id}/approve` (optional `quota`, `comment`) or `POST /api/v1/admin/quota-requests/{id}/deny` (optional `comment`)
- **Steps** 1. Open the pending list: one row per request with requester, pool, current and requested allowance, and reason. 2. Optionally type a different allowance to grant and a comment for the user. 3. Approve: the allowance must be above the current one (400 `quota_not_increased`); a quota override for the requester's pool is written and the request is marked approved. Or deny: the allowance is left unchanged.
- **States** Empty: "No pending requests". A load error line. A decision another admin already made returns 409 and the list reloads.
- **Safety nets** Administrators and operators can decide requests. Auditors can only view them. Decisions require CSRF validation. Approval writes a per-pool override through the same validation as `/admin/policy` (400 `invalid_policy`), committed atomically with the decision - the cluster-wide cap is never touched, so other pools are unaffected. Each decision writes an audit row: `quota.request_approved` (pool allowance old and new, requested number) or `quota.request_denied`. A pending request for a pool that is no longer managed is denied.

### Set a per-pool quota override

- **Audience** admin
- **Entry** Administration -> Users and limits -> Users -> user row (`/admin/pools/[name]?cluster=`), allowance section; overrides listed on `/admin/policy`
- **Route** `/admin/pools/[name]?cluster=`
- **API** `GET /api/v1/admin/quota-overrides` (list) → `PUT /api/v1/admin/quota-overrides/{cluster}/{pool}` (set) or `DELETE /api/v1/admin/quota-overrides/{cluster}/{pool}` (remove)
- **Steps** 1. Open the pool's details page: the allowance meter shows the effective allowance and whether it comes from the cluster policy or an override. 2. Set a different allowance: the pool gets its own cap, independent of the cluster policy. 3. Remove the override: the pool falls back to the cluster quota.
- **States** "Cluster default" when no override exists; the override value and who set it otherwise; the policy page lists every override on the cluster.
- **Safety nets** Admin-only routes behind the admin guard and CSRF; the value is validated like the policy allowance (400 `invalid_policy`). An override never changes the cluster policy - it scopes to one pool. Deleting a managed pool removes its override; the write is compare-and-swapped so a concurrent override update is retried rather than lost. Changes are audited.

### Set the VMID range

- **Audience** admin
- **Entry** Administration -> Policy (`/admin/policy`), "VM ID range" fields in the gabarit section
- **Route** `/admin/policy`
- **API** `GET /api/v1/admin/policy` → `PUT /api/v1/admin/policy` (gabarit `vmidMin`, `vmidMax`) → `POST /api/v1/vms` (409 `vmid_range_exhausted` when the range is full)
- **Steps** 1. Pick the cluster on the Policy page. 2. Enter the first and last ID. Both 0 means Proxmox's next free ID; otherwise use 100 <= first <= last <= 999999999 (for example 9000 and 9999). 3. Save. 4. New VMs take the lowest ID in the range that no VM or container on the cluster uses, whoever created it.
- **States** Inline range error under the first ID field when the range is invalid (same rule as the server); a hint explains the 0/0 default; a server error is shown on the field it names.
- **Safety nets** The range is validated on both sides (400 `invalid_policy` from the server). Existing VMs are never renumbered; the range only chooses ids for new VMs. Each changed bound writes an audit row (`gabarit.vmidMin`, `gabarit.vmidMax`). A full range refuses the create with 409 before the Proxmox create call.

### Set the lease length

- **Audience** admin
- **Entry** Administration -> Policy (`/admin/policy`), "Leases" section
- **Route** `/admin/policy`
- **API** `GET /api/v1/admin/policy` → `PUT /api/v1/admin/policy` (gabarit `leaseDays`, `leaseWarningDays`, `leaseGraceDays`)
- **Steps** 1. Pick the cluster. 2. Enter the lease length in days (0 turns leases off, max 3650). 3. Save. 4. VMs created from now on get an expiry of that many days. Owners can extend up to that length at a time. 5. Set how many days before the expiry owners get the first warning, and the grace period between the stop and the deletion (both 7 by default, max 3650).
- **States** A server error is shown on the field it names. Changing a value marks the form dirty. A first warning of 0, or not below the lease length, leaves only the reminder on the last day. A grace period of 0 deletes the VM at expiry. Changing the grace period also moves the deletion date of VMs already stopped.
- **Safety nets** Validated on the server (400 `invalid_policy`). Each change writes an audit row (`gabarit.leaseDays`, `gabarit.leaseWarningDays`, `gabarit.leaseGraceDays`). Only VMs created while the length is above 0 get a lease: VMs created earlier have no lease and never expire. A lease is never added to an existing VM (no endpoint does it). The sweeper runs once at startup and then daily. It stops an expired VM and confirms the stop (`vm.lease_grace_started` audit row), then deletes it at the first run after the grace period (`vm.lease_expired`). The grace period counts from the stop, not from the expiry, so a lease that expired while PVMSS was down still gets all of it. The daily run cancels the grace periods of a cluster whose leases were turned off: turned on again, its expired VMs get a new one. It reads the lease again right before each action, so an extension wins. It stops or deletes a VM only if its machine UUID (SMBIOS) is the one bound to the lease, so a VM that reuses the number is kept. Leases created before PVMSS 1.2 hold no UUID: their VMs are kept, with a warning in the server log, until the lease is extended once.

### Export / import policy and node capacity

- **Audience** admin
- **Entry** Administration -> Policy (`/admin/policy`), Export / Import in the page header; Administration -> Policy -> Node capacity (`/admin/policy/nodes`), same two buttons
- **Route** `/admin/policy`, `/admin/policy/nodes`
- **API** `GET /api/v1/admin/policy?cluster=` (export source) → `POST /api/v1/admin/policy/import` (`{clusters, gabarit, quota}`, one outcome per cluster); `GET /api/v1/admin/policy/nodes?cluster=` (export source) → `POST /api/v1/admin/policy/nodes/import` (`{cluster, overwrite, nodes}`)
- **Steps** 1. Export writes a JSON file: `pvmss-policy` (gabarit + quota) or `pvmss-node-capacity` (the nodes carrying at least one cap; the page exports the cluster on screen or every cluster as one bundle, a row exports only its node). 2. Import: choose a file or paste the JSON, then pick the target clusters (limits, one/several/all) or the nodes to write (node capacity writes each bundle section to its own cluster, optional overwrite of nodes that already have caps). 3. Submit; the dialog replaces the form with a per-row report.
- **States** A file that is not the expected kind/version, or that misses a field, is refused in the browser before any request ("not a PVMSS policy export"). Import disables submit until a file and a target are chosen. After a successful import the page reloads the values it just wrote; a failed request shows the server message in the dialog.
- **Safety nets** Admin-only routes behind the admin guard and CSRF. Every field is required, so a hand-edited file cannot silently uncap a dimension (400 `invalid_request`); the server re-validates ranges, the VMID rule and the node rules (cap >= current usage, cap <= physical) and reports refusals per row instead of stopping. Node caps are never created, only matched: an unknown node is reported `not_found`, and a node that already has caps is skipped unless overwrite is ticked. Each import writes one audit row (`admin.policy.import`, `admin.policy.nodes.import`) with the per-result counts.

### Edit and preview documentation

Open **Documentation** under Administration and select the article and language.
The server derives the page ID from the original title. Renaming a page keeps
its URL. **Save & View** opens the saved language. If saving fails, the
editor keeps the draft and shows the error beside the save controls. Retry
after correcting the problem.

An upgrade refreshes the built-in pages at startup, except those an
administrator saved from the editor. Turning a page off or moving it does not
count as an edit, and both survive the refresh.

### Reorder documentation pages

- **Audience** admin
- **Entry** Administration -> System -> Documentation (`/admin/docs`), drag handle at the start of a row
- **Route** `/admin/docs`
- **API** `GET /api/v1/admin/docs` → `PUT /api/v1/admin/docs/order` (`{"ids": [...]}`, first = top)
- **Steps** 1. Clear search, filters and sorting (the handles are disabled otherwise, with a hint). 2. Drag a page's handle onto another row. 3. The new order is saved as one full list; the public docs index follows the same order.
- **States** The table shows the new order after a successful save; a failed save shows "failed to save the page order".
- **Safety nets** The list must name every page exactly once, else 400 `invalid_order` and nothing changes. The save is audited (`docs.reorder`) and the docs cache is invalidated. Admin-only route and API.

### Export / import the database

- **Audience** admin
- **Entry** `/admin/settings`
- **Route** `/admin/settings`
- **API** `GET /api/v1/admin/db/export`; `POST /api/v1/admin/db/import` → `POST /api/v1/admin/db/import/confirm`
- **Steps** 1. Export downloads the current SQLite state. 2. Import uploads a candidate and returns a preview. 3. A second, explicit confirm call applies it.
- **States** Preview between upload and apply
- **Safety nets** Review the preview before confirming. Only one confirmation can apply a staged upload. After a rollback, retry before the original expiry or upload again.

### Adopt leftovers from a previous install

- **Audience** admin
- **Entry** sidebar Administration > System > Recovery - used after a fresh PVMSS install (new database) points at a cluster an older instance already managed
- **Route** `/admin/recovery`
- **API** `GET /api/v1/admin/recovery?cluster=` → `POST /api/v1/admin/recovery` (adopt) → `POST /api/v1/admin/recovery/hide` + `POST /api/v1/admin/recovery/unhide` (dismiss/restore, same body shape) → `POST /api/v1/admin/recovery/scan` (forced rescan)
- **Steps** 1. Pick the cluster. 2. Read the report: orphan `pvmss-*` pools with their member VMs (collapsed per pool), stray `pvmss`-tagged VMs outside managed pools, and catalog tags lost with the old database (each with a suggested color and its VM count). 3. Optionally filter all three lists at once (pools also match on member VM names). 4. Uncheck the pools and tags to leave as-is - everything is pre-selected; loose VMs are hide-only and start unchecked. 5. "Adopt" re-marks pools managed and recreates the checked tags with the suggested color; "Hide selected" or a row's eye icon moves items to a collapsed Hidden section where they can be unhidden or adopted later. 6. "Rescan" forces a fresh Proxmox read when the admin knows leftovers changed.
- **States** Table skeleton while scanning; `cluster_not_found`, `cluster_unreachable`, `inventory_not_ready` and generic errors in an Alert; `nothingSelected` when adopt is clicked with an empty selection; `nothingToHide` when hide is clicked with an empty selection; "no match" when the filter empties every visible list; hidden items listed in a collapsed section; empty state once nothing remains; success announced in an aria-live region (`{pools} pools, {tags} tags`)
- **Safety nets** Read endpoints are cached per cluster (5-minute cooldown) and pinned forever once nothing adoptable and nothing hidden remains - hidden entries keep tracking cluster-side presence within the cooldown so a deleted leftover drops out of the list; the forced rescan is a POST so it gets CSRF and the mutation rate limit; adoption writes PVMSS-local rows only (`managed_pools`, `catalog_tags`) and never touches VM tags on the cluster, so declined tags stay exactly as they are; hide/unhide write `recovery_dismissals` rows only and change nothing cluster-side either; unknown names are ignored on adopt and stored anyway on hide, so a stale report cannot corrupt another cluster; hidden items stay adoptable and adoption clears their dismissal; adopt, hide and unhide are audited (`admin.recovery.adopt`, `admin.recovery.hide`, `admin.recovery.unhide`)

### Jump to a page or a machine (command palette)

- **Audience** end user and admin (signed in)
- **Entry** Cmd/Ctrl+K anywhere, even in a text field; the "Search or jump to" button in the header (search icon on phones)
- **Route** any; selecting navigates to the page or to `/vms/[cluster]/[vmid]`
- **API** `GET /api/v1/vms?search=&scope=all&pageSize=8` (debounced, latest query wins); `GET /api/v1/docs` (once per session, on first open); pages need no call
- **Steps** 1. Open. 2. Type: pages filter as you type, matching documentation articles and machines appear below. 3. Arrows/Home/End to pick, Enter to go.
- **States** Empty query shows the last five destinations (per browser) and every page; "Nothing matches."; "Machines could not be searched."
- **Safety nets** Navigation only, no actions; pages are the sidebar's own destinations, so admin pages never reach a pool user; Escape returns focus

## Cross-cutting

These apply to every workflow above; a new workflow inherits them.

| Concern | Where |
| ----------------- | -------------------------------------------------------------------------------------------------------------- |
| i18n | Paraglide, EN + FR + DE + IT, `m['...']()` message keys - no bare user-facing strings |
| Background work | Task tray polls `GET /api/v1/tasks/{upid}` and refreshes the affected list on completion |
| Loading | `TableSkeleton` and per-feature skeletons, never a blank page |
| Quotas | `Meter` / `quota-meter` components fed by `policy/` |
| Accessibility | `role="tabpanel"` panels, focus trap in dialogs, skip-to-content link, visible focus rings |
| Security headers | `withSecurityHeaders` wraps the whole mux - CSP, HSTS, frame and content-type options, cache-control on `/api` |
| Unknown API paths | Return a JSON `{"detail": "unknown API path"}` 404, never the SPA shell |

## Platform and scope

See [configuration](configuration.md), [TLS](tls.md), [observability](observability.md)
and [installation](upgrade.md). Use `GET /health` for liveness.
The SPA reports uncaught errors to `POST /api/v1/client-errors`.

Manage LXC, backups, HA, cross-cluster migration, SDN, firewall rules and
accounts outside managed pools directly in Proxmox.

## Prepared private networks

Under **Infrastructure > Bridges**, use a dedicated simple zone on a single-node cluster. The feature starts disabled. The preparation command creates four empty VNets. Review all pending changes before running it. Applying SDN reloads the node network, publishes every pending SDN and host network change and duplicates NAT rules in existing zones. Enabling reservations in PVMSS only reads Proxmox.

Use a service account with visibility into every guest and snapshot, including containers and templates, and audit access to the whole zone and both firewall configurations. Enable the datacenter firewall with input policy DROP or REJECT and keep the host firewall enabled. Do not approve the VNets as shared bridges. Each must be active, untagged, without a subnet and unused when first reserved. Do not grant users direct VNet access.

One network per pool can be reserved. There is no DHCP or internet access. Disabling new claims preserves ownership and keeps the VNets out of the shared catalog. A reference in a guest or snapshot prevents release.

Choose a private IPv4 /24 that does not overlap your other networks (default `10.77.0.0/24`). Select the network during creation or attach it later from the VM's **Network** tab. The extra card counts toward the VM limit. Each VM receives a separate address reservation.

For supported Linux cloud-init clones, PVMSS sets the private address before first boot. For ISO installations, other guests and later attachments, copy the address from **Network** and configure it in the guest without a gateway. Keep the default route on the main card. Detach the private card from **Network** before releasing the network. A pending configuration or snapshot can keep an address reserved.

### On-demand provisioning

Prepared mode is the default and uses existing VNets. On tested single-node clusters, administrators can enable on-demand provisioning for a dedicated Simple zone, even when empty. Release all claims and disable reservations before changing modes. Each new claim creates a separate VNet. Release deletes only the matching PVMSS-managed VNet after checking guest references.

Allow the service account SDN allocation and node audit access only after verifying that repeated applies preserve SNAT and conntrack rules and guest connectivity. PVMSS cannot verify this host protection. Avoid concurrent network maintenance. If a change is interrupted, inspect the VNet, pending changes and reload tasks in Proxmox before using the admin recovery control. Recovery never repeats the apply. See [configuration and recovery](configuration.md#on-demand-private-networks).
