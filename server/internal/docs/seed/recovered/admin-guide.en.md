# Administrator guide

PVMSS (Proxmox Virtual Machine
Self-Service) is a self-service portal that lets your users create, operate,
and troubleshoot Proxmox VE virtual machines without exposing the Proxmox UI.

Local roles apply across all clusters. Under **Settings > Accounts**, the
owner chooses a role when creating an account. To change it, select the role
in the account row and save. This signs the account out on all devices.
Existing accounts keep the `admin` role by default.

- `admin` manages the portal. Only the owner manages local accounts.
- `operator` provides VM support, including power actions, consoles, hardware, snapshots and migration, edits templates and decides quota requests. Operators cannot create, clone or delete VMs, nor approve or delete templates.
- `auditor` reads VM and administration data and exports the audit log. Consoles, template details, database exports and secret reveal are blocked.

## First steps

1. Open the administration panel on `/admin` (an administrator account is required).
2. Check **Application Info** (`/admin/appinfo`) to confirm the instance is connected to the right Proxmox environment.
3. Add or verify your **Clusters** (`/admin/clusters`) and run the connection **Test**.
4. Approve the resources users may use: **Nodes**, **Storages**, **ISOs**, **VM templates** and **Bridges**. Prepare every template for sign-in (see **VM templates and sign-in** below).
5. Optional but recommended: create **VM profiles** so users can pick pre-approved hardware shapes, and define **Tags**.
6. Set the **Policy** (per-cluster gabarit and quota) and **Node capacity** caps.
7. Create as many **PVMSS users** as you need from `/admin/pools`.
8. Tell your users the portal is available so they can start creating VMs.
9. Watch the **Audit log** (`/admin/settings`) to trace every VM write back to the acting user.

## Dashboard

`/admin` summarizes the cluster: a needs-attention block (unreachable
cluster, offline node, hot CPU/RAM, nearly full storage, pools at quota,
pending quota requests), node status and load, VM counts by state,
the running version, and the time of the last inventory refresh.

## Application information (App info)

`/admin/appinfo` is a read-only overview of the running instance:

- **Build information**: application version, Go version, operating system, and architecture.
- **Proxmox cluster status**: cluster name and node count when connected to a cluster, or standalone mode for a single node.
- **Environment variables (safe subset)**: non-sensitive configuration such as `PROXMOX_URL`, `PVMSS_PORT`, `PVMSS_DB_PATH`.

Use this page to confirm connectivity after a deployment or a configuration change. If the instance cannot reach Proxmox, review the server logs and the environment variables below.

## Configuration (environment variables)

PVMSS is configured entirely through environment variables, validated at startup. The server refuses to boot if a required value is missing or malformed.

Required:

- `SESSION_SECRET` - 32+ bytes used for user sessions and to encrypt the stored Proxmox tokens. Keep a copy.
- `PVMSS_DB_PATH` - path to the SQLite database file. The official image already sets it to `/data/pvmss.db`.

Optional (all-or-nothing):

- `PROXMOX_URL` - for example `https://host:8006/api2/json`.
- `PROXMOX_API_TOKEN_NAME` - the Proxmox API token id (`user@pve!token`).
- `PROXMOX_API_TOKEN_VALUE` - the matching token secret.

All three set: they seed the `default` cluster on first boot only. All three
empty: the server boots with no cluster and serves the first-run setup at
`/setup` until an administrator registers one. To create the first
administrator, it asks for the setup code printed in the server output at startup. A partial set refuses to boot.
Additional clusters are added from `/admin/clusters`.

Optional:

- `PVMSS_PORT` - TCP port the server listens on (default `50000`).
- `LOG_LEVEL` - `debug`, `info`, `warn`, or `error`, lowercase only (default `info`).
- `LOG_FORMAT` - `json` or `console` (default `json`).
- `LOG_OUTPUT` - `stdout`, `stderr`, or a file path (default `stdout`).
- `PVMSS_HOST` - bind address (the image sets `0.0.0.0`).
- `PVMSS_WEB_DIR` - location of the built SPA (defaults to a path relative to the executable).
- `ADMIN_PASSWORD_HASH` - if set, must be a bcrypt hash (`$2…`); seeds the bootstrap PVMSS administrator, the only account allowed to manage other local administrators. Its password is rotated by changing this value and restarting.
- `PVMSS_COOKIE_SECURE` - defaults to `true`; set `false` only behind plain HTTP for local trials.
- `PVMSS_TRUSTED_PROXY_HOPS` - number of reverse proxies in front of PVMSS, used to derive the client IP for rate limits and the audit log (default `0`; the Helm chart sets `1`).
- `PVMSS_INVENTORY_REFRESH_INTERVAL` - background inventory refresh interval (default `30s`).
- `PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL` - minimum spacing between manual refreshes (default `5s`).
- `PVMSS_INVENTORY_REFRESH_TIMEOUT` - per-refresh timeout (default `25s`).
- `PVMSS_MAX_LIST_PAGE_SIZE` - maximum list page size (default `100`).
- `PVMSS_MAX_LOCAL_ADMINS` - maximum number of DB local administrator accounts, 1 to 50 (default `5`). The bootstrap administrator is not counted.
- `PVMSS_MAINTENANCE_DISABLED` - `true` lets users in during a maintenance (default `false`). Use it when no administrator can sign in to turn the maintenance off.

For full deployment instructions (Docker, Kubernetes, Helm), see the project README.

## Administrators and local accounts

There are three administrator sign-in methods.

- **Proxmox administrator** - sign in with a Proxmox account whose ACL grants `Permissions.Modify` on `/` (use the dedicated `PVMSS_Admin` role; the built-in `PVEAdmin` role does not grant it). Pick the `pve` or `pam` realm, or type `user@realm` for any other password realm - the password form refuses OIDC realms (`realm_unsupported`), but a privileged account can also sign in through SSO when the cluster has an SSO realm. The privilege is read once at login, so grant it before the user signs in.
- **Bootstrap local administrator** - the `admin` account seeded by `ADMIN_PASSWORD_HASH`. It is immutable, never locked, and not counted against `PVMSS_MAX_LOCAL_ADMINS`.
- **DB local administrators** - accounts stored in PVMSS and created by the owner under **Settings > Accounts**. They work without any Proxmox connection.

Only the owner may manage local accounts. Use `PUT /api/v1/admin/accounts/{id}/role` with `{"role":"auditor"}` to change a role. A change ends the account’s sessions. From the Accounts tab you can create an account (3-32 lowercase characters, digits, dot, underscore or hyphen), reset its password, disable or enable it, and delete it. Resetting a password, disabling or deleting an account revokes its sessions. Passwords need at least 8 characters and at most 72 bytes (the bcrypt limit). Five consecutive failed sign-ins lock an account for 15 minutes; a successful sign-in, a password reset or a disable clears the lock. Every mutation is written to the audit log.

DB local administrators change their own password on `/profile`, like Proxmox users. The bootstrap account cannot: rotate `ADMIN_PASSWORD_HASH` and restart.

### Lost administrator password

There is no self-service "forgot password" flow: recovery always goes
through an existing owner or through the deployment itself.

- **A DB local administrator** asks the owner, who resets the password from
  **Settings > Accounts**. The reset also lifts a lock and revokes the
  account's sessions, so the user signs in again everywhere.
- **The bootstrap `admin`** has no in-app reset: generate a fresh bcrypt
  hash (`htpasswd -bnBC 10 "" "NewPassword" | tr -d ':\n'`), set it as
  `ADMIN_PASSWORD_HASH` and restart.
- **The account created by first-run setup**, while no `ADMIN_PASSWORD_HASH`
  exists, is the only owner and cannot be disabled or deleted in that role
  (`protected_owner`). To regain access, set `ADMIN_PASSWORD_HASH` and
  restart: `admin` becomes the owner and the setup account loses the role -
  then reset its password or recreate it from **Settings > Accounts**.

As a last resort, an operator with access to the SQLite file can replace
`password_hash` in `local_accounts` with a fresh bcrypt hash and clear
`failed_attempts` and `locked_until`. A Proxmox administrator's password is
recovered in Proxmox, not in PVMSS.

## Clusters (multi-cluster)

PVMSS supports connecting to more than one Proxmox environment at the same time. Each connection is a **cluster** with its own URL, API token, and options.

- Open **Infrastructure > Clusters** (`/admin/clusters`) to add, edit, test, and remove cluster connections.
- A cluster is identified by a name; VMs are always addressed by their `cluster` and `VMID`, so two clusters may reuse the same VMIDs without conflict.
- The edit form can **rename the cluster id**: one transaction rewrites every cluster-keyed row, audit history included, and links under the old id stop working. The display label is freely editable.
- Use the **Test** action to verify connectivity and credentials before exposing the cluster to users; it reports the Proxmox version and the node and VM counts.
- **TLS verification** is set per cluster. Keep it on in production: add the cluster CA certificate (`/etc/pve/pve-root-ca.pem`) or pin the node SHA-256 fingerprints in the cluster's TLS certificates section, then run **Test** to see the TLS status. Skip it only for self-signed labs. A client certificate and key (mTLS) can also be stored; the key is encrypted and never shown again.
- Approved nodes, storages, ISOs, templates, bridges, and the policy are all managed per cluster.

## Nodes

`/admin/nodes` lists every Proxmox VE host per cluster with live CPU and memory consumption, VM count, and online/offline status. Search, filter by status or enabled state, and sort the table. Toggle a node to approve or hide it for VM creation; disabling a node that runs VMs asks for confirmation and never touches those VMs. A background worker refreshes node metrics on `PVMSS_INVENTORY_REFRESH_INTERVAL`; the admin pages read this cache, so they do not wait on Proxmox.

## Resources and provisioning: what users can pick

The **Resources** and **Provisioning** groups of the admin nav control what VM creation may reference. Discovered resources appear automatically; toggle the enabled switch to control what users see. Every catalog page has a cluster selector, search, filters, and sortable columns.

- **Storages** (`/admin/storages`) - approve the storage backends that may host VM disks, grouped by node, with usage bars. A shared storage (Ceph, NFS, CephFS) is approved once per cluster.
- **ISOs** (`/admin/isos`) - approve the ISO images users may boot from.
- **VM templates** (`/admin/templates`) - approve the Proxmox templates users may clone, and edit their name, CPU, memory and description. Edits are made in Proxmox and apply to new VMs only. Administrators can also delete a template from Proxmox, which cannot be undone; VMs made from a cloud image, or from any template with a cloud-init drive, have their own full copy of the disk and do not depend on it. VMs made from another template on the same storage share its disk (linked clones), and Proxmox refuses the deletion while they exist. On another storage, the VM is a full copy and the wizard says so. A clone stays on the template's node. Users set their own sign-in when the template has a cloud-init drive.
- **Bridges** (`/admin/bridges`) - approve the network bridges (VMBR) available for VM network cards. Open vSwitch bridges are not listed.
- **Profiles** (`/admin/profiles`) - define pre-approved hardware profiles (sockets, cores, memory, disk, bus), so users can pick a known-good shape instead of free-typing values. The create/edit dialog has an **Expert mode** button that swaps the form for a validated JSON editor holding one profile; field names match the export file and enable/disable stays in the list.
- **Tags** (`/admin/tags`) - manage the labels users can attach to VMs, with a color each. A tag is immutable once created (only its color changes); the `pvmss` tag is reserved and cannot be deleted.

### Stale approvals

Approvals are reconciled with live discovery. When a resource (node, storage, ISO, image, template, bridge) disappears from Proxmox, its row is flagged as missing and offers a **Remove** action so the catalog never references something that no longer exists.

### Storages and snapshots

Users can snapshot a machine only when every one of its disks allows it, EFI and
TPM included. The user guide lists what each storage type supports.

- **LVM** needs Proxmox VE 9, `snapshot-as-volume-chain` enabled on the storage, and
  qcow2 disks. The option only affects disks created afterwards.
- **Directory, NFS and CIFS** need qcow2 disks. PVMSS creates them in qcow2: new
  machines, added disks, templates built from an image and full copies. Disks made
  before PVMSS 1.2.1 may be raw. A TPM disk needs Proxmox VE 9.1 to be in qcow2.
- To convert a disk, use **Disk Action > Move Storage** in Proxmox with the qcow2
  format, or `qm disk move <vmid> <disk> <storage> --format qcow2`. Shut the
  machine down first when the disk is the TPM.

## Network considerations

At creation, users pick a bridge and a card model per NIC; the Proxmox per-VM firewall is always enabled. After creation, they can edit each NIC on the VM's Network tab:

- **Network speed** (Proxmox `rate`, in Mbps): leaving it empty grants unlimited speed.
- **VLAN tag** (1-4094): appended to the interface as `,tag=X`. Ensure your physical switches and Proxmox bridges are configured for the VLAN IDs you allow.

The policy's **Isolation VLAN tag** applies one VLAN to every NIC created through PVMSS on that cluster; leave it at 0 to disable.

## PVMSS users

`/admin/pools` (**PVMSS users**) is where you create self-service users. Each pool provisions:

- a dedicated Proxmox user,
- a dedicated Proxmox pool for that user, and
- an ACL binding the user to the shared `PVMSSUser` role on that pool.

You enter a short name (1-32 lowercase alphanumeric characters with internal hyphens); PVMSS prefixes it with `pvmss-`, so the Proxmox pool is `pvmss-<name>` and the user `pvmss-<name>@pve`. The login password is generated for you, shown once in the create response, and never stored - communicate it to the user securely. A lost or compromised password is rotated from the user's detail page (`/admin/pools/<name>`): generated for you by default or typed by hand, shown once; it signs the user out of every open session and recreates the Proxmox user and its ACL if they were deleted outside PVMSS. Users only ever see the VMs inside their own pool.

**Deleting a managed pool also deletes its member VMs.** Check the selected
cluster and member list before confirming. PVMSS stops and deletes the VMs
before removing the pool. It ends the owner’s portal sessions and keeps an
external SSO account. For a pool with a PVMSS-created Proxmox user, it also
attempts to delete that user. PVMSS refuses to delete unmanaged pools.

**Grant access** (same page) gives an existing Proxmox account (`pve`, `pam`, LDAP, AD or OpenID) its own pool: pick the realm, then the account, or register an external name. PVMSS never touches its password, deleting the pool keeps the account, and the user signs in as `name@realm`.

## Two-factor authentication (TOTP)

### What and why

TOTP adds a one-time code from an authenticator app to password sign-in. Proxmox stores the second factor and verifies the codes. PVMSS relays the requests and stores neither secret nor code.

### Require TOTP

The option is in **Clusters**, when editing a cluster. It is off by default.

- Account with TOTP: the code is asked for, whether the option is on or off.
- Account without TOTP, option off: password only.
- Account without TOTP, option on: PVMSS has them set up TOTP before the first session.

The option covers the whole cluster, Proxmox administrators included, and cannot target one user. Before enabling it, check local access at [/admin/login](/admin/login). It applies at the next sign-in. Existing sessions, SSO and local administrators are unaffected.

### The Proxmox certificate must be verified

PVMSS refuses **Require TOTP**, enrollment and reset when the cluster skips TLS certificate verification: the secret and passwords could be intercepted. Provide the certificate authority or fingerprint in the cluster settings.

### Enrol a user

The user needs no access to Proxmox. With **Require TOTP**, PVMSS shows a QR code after the password. Without it, the user can turn it on from their **Profile**. After enrolling, they sign in with the next code from their app.

Whoever knows the password of an account without TOTP can enrol their own phone: hand out passwords over a safe channel.

### Lost phone

In **PVMSS users**, open the pool and choose **Reset TOTP**. Enter the credentials of a Proxmox administrator (`root@pam`, or an account with `User.Modify` on `/access/groups`). PVMSS removes every second factor of the account and keeps none of these credentials. The user's password does not change.

Other ways:

- **Reset password** on the pool recreates the Proxmox user, which also removes its TOTP.
- For an account PVMSS does not manage, delete the entry in Proxmox under **Datacenter > Permissions > Two Factor**.

### Limits

- TOTP codes and recovery keys are supported. An account with only WebAuthn is refused.
- Enrolling in PVMSS gives ten recovery keys, shown once. Each replaces the code a single time. Users generate new ones from their **Profile**, which cancels the old ones.
- The user has two minutes to type the sign-in code. The pending request is held in memory: after a restart, they start again.
- An account with a second factor cannot change its own password in PVMSS. The administrator uses **Reset password** on the pool, which also removes TOTP.

### Troubleshooting

- Correct code refused: check the time on the node and the phone.
- Lost phone or locked TOTP: a recovery key still signs in, and clears the Proxmox lock.
- Second factor locked after too many failures: **Reset TOTP** unlocks it. To keep the current TOTP, run `pveum user tfa unlock <user>@pve` on a node.
- The audit log records enrollments, verified and refused codes, and resets.

## Policy (limits)

`/admin/policy` is per cluster and has two parts:

- **Gabarit** - the ceiling for a single VM: max sockets, max cores, max memory, max disk size per disk, max disks per VM, max network cards, max snapshots, and the isolation VLAN tag. A new cluster starts with 1 socket, 4 cores, 16 GB of memory, 256 GB per disk, 2 disks and 2 network cards per VM; existing clusters keep their values.
- **Quota** - the default max VMs per pool. A **pool override** gives one pool its own allowance without touching the cluster cap: set or remove it on the pool's details page (`/admin/pools/<name>`), and review every override listed on this page.
- **Leases** - how long new VMs live unless their owner extends them (0 = off), how many days before the expiry owners get the first warning, and the grace period. PVMSS checks once a day: it stops an expired VM, then deletes it with its disks after the grace period (0 = deleted at expiry). **All machines** has a **Lease expiring** filter, and the dashboard counts these VMs.
- **VMID range** - optional first and last VM id for new VMs on this cluster (both 0 = Proxmox's next free id). The lowest free id in the range is used, skipping ids in use on the cluster.

Users who reach their quota can file an **increase request** from the create page. Pending requests lead the dashboard alerts and the sidebar count, and are decided on `/admin/quota-requests`: approving one writes an override for the requester's pool (optionally with a different number than asked, always above the current one), denying leaves the allowance unchanged. You can add a comment to either decision; the user sees it. Removing a managed pool removes its override.

`/admin/policy/nodes` caps how much of a single node PVMSS may allocate in total (VMs, vCPUs, RAM, disk) and shows the current usage against the physical capacity. Everything is enforced server-side before any Proxmox call, so requests above a limit are rejected early with a clear message.

## Platform limits

Beyond the policy knobs, the application itself enforces:

- **Rate limits** - 10 requests/minute per IP on authentication endpoints; 30 writes/minute per user on VM routes; 120 status polls/minute per user; 300 task polls/minute per user; 60 writes/minute per user on admin routes; 10 cluster tests/minute. `PVMSS_RATE_LIMIT_MAX` raises every built-in ceiling.
- **Bulk power actions** - at most 100 VMs per request.
- **VM name** - a lowercase hostname, at most 63 characters, unique in the owner's pool; **description** - at most 512 characters.
- **Snapshot name** - a leading letter, then letters, digits, hyphens or underscores, 2 to 40 characters; `current` is reserved.
- **Pool name** - 1-32 lowercase alphanumeric characters with internal hyphens (stored as `pvmss-<name>`).
- **List pages** - capped at `PVMSS_MAX_LIST_PAGE_SIZE` entries per page (default 100).

## VM templates and sign-in

When a Linux template has a cloud-init drive, users choose their own user name,
password and SSH public keys when they create a VM. PVMSS writes them through
the Proxmox API before the first start. Nothing is installed on the nodes.

PVMSS can build the template from a cloud image: **Cloud images >
Create a template**. It approves the result. In Proxmox, first add **Import** to the
content of a file-based storage such as `local`. Choose an image on that storage,
or type its address so that the node downloads it, which needs two more
privileges: see [Proxmox permissions](/docs/proxmox-permissions). The template
gets the same hardware as other machines (UEFI, q35). Choose its vCPU, memory and
disk size; users can pick others. Most cloud
images lack `qemu-guest-agent`, so users install it in their VM.

These images start with a US keyboard. In the graphical console, PVMSS
translates what users type on theirs, accented letters excepted. A user who
changes the layout inside the VM opens **Wrong characters when you type?** above the
console and stops this. Templates built with an earlier version must be built again.

To prepare a template yourself:

1. Build it in Proxmox. `cloud-init` must be installed in the image. Add a **Cloud-Init**
   drive, on any slot.
2. Optionally set a user and an SSH public key or a password in the
   **Cloud-Init** tab: they apply when the user leaves the fields empty. Keys
   typed by the user replace the template's keys.
3. Install and enable `qemu-guest-agent`, so VMs report their address and the
   **Overview** tab can show the SSH command.
4. Convert it (`qm template <vmid>`) and approve it in **VM templates**.

When a user sets a sign-in, PVMSS also requests DHCP on every network card
without an address, and turns off the package upgrade that Proxmox runs on the
first start. An address or an upgrade setting already on the template is kept.

The service account needs `VM.Config.Cloudinit`, which the documented
`PVMSS_Service` role includes. Proxmox hashes the password and PVMSS does not
store it. Most images refuse SSH passwords, so users need a key for SSH.

Without a cloud-init drive, on Windows, or when the fields stay empty, the
clone keeps the sign-in of its template, shared by every such VM: hand it to
the users who may use the template, or keep one template per team. ISO installs are
unaffected - users create their own account during the installation, from
the browser console.

## Documentation (this CMS)

This page is one of several managed under **Documentation** (`/admin/docs`). Administrators can author, edit, toggle, and delete Markdown pages in English and French. Built-in pages are marked **system** and cannot be deleted, but their content may be edited. Drag a page's handle to reorder the list; reordering needs search, filters and sorting cleared. Each page has an audience of `user` (public) or `admin` (admin-only); admin-only pages are hidden from non-administrators in the public docs list and refused on direct access.

An upgrade brings built-in pages up to date, except those you edited: your text is never overwritten. To pick up the newer text of an edited page, paste the content from the release into it.

## Recovery (adopting a previous install)

`/admin/recovery` helps when a fresh PVMSS install (new database) points at a
cluster an older PVMSS instance already managed: the cluster still carries the
evidence (`pvmss-*` pools, `pvmss`-tagged VMs, other VM tags) but the local
records are gone. The report lists orphan pools, stray `pvmss`-tagged VMs
outside managed pools (informational), and catalog tags lost with the old
database, each tag with a suggested color. Check what to adopt and confirm:
pools are re-marked managed and tags recreated - adoption writes local rows
only and never rewrites VM tags on the cluster. The report is cached for
5 minutes per cluster; **Rescan** forces a fresh read.

Items you decide to leave alone can be **hidden** instead: use the eye icon on
a row, or check rows and use **Hide selected**. Hidden pools, tags and VMs
move to a collapsed section at the bottom of the report where they can be
unhidden or adopted later - hiding never changes anything cluster-side and is
shared with the other administrators. A filter box narrows all three lists at
once (pools also match on member VM names), and each list's select-all
checkbox covers the filtered rows, so a large leftover set can be triaged in
bulk.

## Settings, audit, and maintenance

`/admin/settings` exposes operational controls:

- **Audit log** - every write (VM create, power action, edit, delete, catalog and policy changes, sign-ins) is recorded with the acting user, IP, severity, and target. Filter and page through it, or export the filtered view as CSV; each VM also shows its own entries on its Activity tab.
- **Log level** - switch the running log level (debug/info/warn/error) without a restart; a restart returns to the `LOG_LEVEL` value.
- **Accounts** - owner-only management of local administrators: cap usage, status and lock, last sign-in, create, reset password, disable/enable, delete.
- **Retention** - set the number of days to keep audit rows and preview how many rows a prune would delete before applying.
- **Database export / import** - back up the SQLite database or restore one. Import is two-phase: upload returns a table-by-table preview, and nothing is written until you confirm.

## Security recommendations

- Serve PVMSS only over HTTPS (typically behind a reverse proxy) and restrict access to trusted networks. Set `PVMSS_TRUSTED_PROXY_HOPS` to the number of proxies so rate limits and the audit log see the real client IP.
- Use dedicated Proxmox accounts for PVMSS; avoid sharing the built-in administrator password.
- Keep Proxmox permissions simple: a service API token with the `PVMSS_Service` role for the backend, the `PVMSSUser` role created beforehand, human administrators with the `PVMSS_Admin` role, and end users confined to their `PVMSSUser`-scoped pool. See `/docs/proxmox-permissions` for the exact `pveum` commands.
- Do not grant broad Proxmox privileges to regular self-service users.
- Periodically review user pools and disable or delete unused accounts.
- A template's sign-in is shared by every VM cloned from it; prefer SSH keys over passwords and rotate them when a user leaves.

## Known limitations

- PVMSS targets Proxmox VE 9.x and newer (and standalone nodes); PVE 8 and earlier are not supported due to the role and permission changes in PVE 9.
- Proxmox accounts sign in with a password (pick the realm or type `user@realm`; only accounts with a pool assigned by PVMSS, and Proxmox administrators, get in), or through SSO when the cluster has an SSO realm (**Admin > Clusters**, edit the cluster). An SSO user must be granted access (**Grant access**) before the first sign-in; otherwise it is refused. To revoke an SSO user, disable it in Proxmox or at the identity provider.
- User accounts are provisioned through `/admin/pools` on the Proxmox side.
- Operators and administrators can migrate one VM at a time from the VM action menu. Administrators can also use **Infrastructure > Nodes**. HA, cross-cluster migration and backup orchestration are performed directly in Proxmox.
- Administrators cannot create VMs through the portal (they own no pool); they create them directly in Proxmox.
- Backups and LXC containers are managed in Proxmox, not in PVMSS.
