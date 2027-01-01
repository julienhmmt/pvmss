# Changelog

## 1.3.0 (2027-01-01)

### Upgrading from 1.2

- Back up SQLite before upgrading. PVMSS migrates the database to schema
  version 16 at startup, and 1.2 refuses to open it afterwards: the backup is
  the only way back. Read the [upgrade guide](docs/upgrade.md#from-12-to-13).
- A database opened by a development image after 1.2 is refused.
- Leases now stop an expired machine and delete it after a grace period, 7 days
  by default, also for existing leases. Set it to 0 under **Policy** before a
  lease expires to keep the old behaviour.
- Email, webhooks, private networks and pool vCPU and memory limits are off or
  unlimited until an administrator sets them.
- API: `POST /api/v1/vms` with a template, and `POST .../clone`, now answer once
  Proxmox accepts the clone. Follow it with `GET /api/v1/vm-creations`; the
  `warnings` moved there.

### Proxmox permissions

- The Proxmox service account no longer needs `Permissions.Modify`. Existing
  installations can [remove it](docs/upgrade.md#any-version-remove-permissionsmodify-from-the-service-account).
- A script, `tools/pve/permissions.py`, limits the service account to some storages,
  networks and VMs. `/docs/proxmox-permissions` explains it, and the same steps by hand.

### Installation

- Only `SESSION_SECRET` is required with the Docker image. `PVMSS_PORT`,
  `LOG_LEVEL`, `LOG_FORMAT` and `LOG_OUTPUT` now default to `50000`, `info`, `json`
  and `stdout`. Existing settings keep working; set these variables again before
  going back to 1.2.
- The Compose, Kubernetes, Helm and systemd examples contain only what you need to
  set. The setup page creates the administrator and connects Proxmox.
- The setup page asks for a one-time code that PVMSS prints at startup (`docker
  logs pvmss`). Before, the first visitor could create the administrator.
- The examples ship an empty `SESSION_SECRET`, so PVMSS refuses to start until you
  generate one.
- The Helm chart no longer sets `TZ`: logs use UTC unless you set
  `deployment.env.TZ`.

### Creating and using machines

- A machine made from a template, or duplicated, is finished even if you close the
  page: settings, disks, address, sign-in, start, expiry date and audit entry.
  When you come back, the bell shows the result and any warning. A restart of
  PVMSS no longer leaves it half done: the next start runs the missing steps. Only
  a sign-in with a password cannot be set after a restart, because PVMSS never
  stores it: the machine then stays stopped with a warning.
- Leases no longer end by surprise. Owners are warned in the notifications, on
  the dashboard, in the machine list and on the machine's page, and can extend
  from there. The creation and Duplicate forms say when the machine expires. The
  first warning and the grace period are set per cluster under **Policy**, and
  administrators can filter the machines about to expire (#342).
- A running machine that has used little CPU or memory for two weeks gets a
  suggestion for a smaller size under its graphs. Nothing changes on its own
  (#344).

### Quotas and networks

- Pool limits for vCPUs and memory: defaults per cluster and overrides per pool,
  checked when a machine is created, cloned, duplicated, edited or rolled back
  (#341).
- The bridge catalog also lists Open vSwitch bridges and SDN VNets. VNets need
  `SDN.Use` and `SDN.Audit`: see
  [bridge access](docs/configuration.md#bridge-access) (#357).
- Private networks: on a single-node cluster, each pool can reserve one isolated
  network with fixed IPv4 addresses. Administrators can use VNets prepared in
  advance, or let PVMSS create them on demand, which needs `SDN.Allocate`. See
  [prepared private networks](docs/configuration.md#prepared-private-networks)
  (#346).

### Notifications

- Send notifications by email through a TLS SMTP relay. Users set their address
  and can mute quota decisions and snapshot failures in their profile. See
  [outgoing email](docs/configuration.md#outgoing-email) (#345).
- Send quota requests and decisions, failed automatic snapshots, cluster outages,
  and leases about to expire or expired to webhooks, as signed JSON or as a
  Slack, Teams or Discord message. Up to 10 webhooks, each with its own name and
  events, under **Admin > Settings > Notifications**. See
  [outgoing webhook](docs/configuration.md#outgoing-webhook) (#345).
- New metric `pvmss_notifications_total`.

### Interface

- On wide screens, a button in the header hides the sidebar so pages use the full
  width. The choice is remembered per browser (#369).
- Choose Braise, Ardoise, Encre, Boréal or Obsidienne from Appearance in the
  sidebar or profile. Each palette adapts to light, dark and system modes.
  Controls and text have stronger contrast (#266, #374).

### Administration

- Announcements: administrators publish a banner with a severity and optional
  dates, on public pages too if they choose.
- Maintenance mode: an announcement can block PVMSS for users, by hand or on its
  dates. Administrators, operators and auditors keep access. Lease deletions and
  automatic snapshots pause. `PVMSS_MAINTENANCE_DISABLED=true` is the way out
  when no administrator can sign in.

## 1.2.1 (2026-12-28)

### Upgrading from 1.2.0

- Nothing to do. The database does not change, so going back to 1.2.0 needs no
  backup. Read the [upgrade guide](docs/upgrade.md#from-120-to-121).
- New disks on directory, NFS and CIFS storages are now qcow2. Proxmox created
  them raw. Existing disks do not change.

### Snapshots

- Snapshots work on LVM storages with `snapshot-as-volume-chain` (Proxmox VE 9,
  qcow2 disks) and on ZFS over iSCSI, where PVMSS refused them. It now asks
  Proxmox whether a machine can be snapshotted, so third-party storages work too.
- New machines, added disks, templates built from an image and full copies use
  qcow2 on directory, NFS and CIFS storages, so they can be snapshotted. On these
  storages, a machine with a TPM can be snapshotted from Proxmox VE 9.1 on.
- Full copies to LVM use qcow2 when the storage accepts it, even if the source
  is raw.
- When a snapshot is not possible, the Snapshots tab and the dialog name the disk
  and the storage at fault, EFI and TPM disks included, in the user's language.
- RAM state is offered whenever Proxmox can store it, not only when every disk
  sits on a storage that accepts it.
- The storage picker says whether snapshots are possible.

### Interface

- When the machine list cannot be loaded, the sidebar says so and offers a retry
  instead of "No VMs yet", the dashboard shows a translated message, and a
  machine's page has a retry button.
- Deleting a machine that runs warns about the forced stop before the first click.
- Sizes use one unit family everywhere: GB, or Go in French. They were a mix of
  GiB, Gio, GB and Go. The values do not change.
- Simple mode no longer asks about UEFI and always uses it. SeaBIOS stays
  available in Detailed mode.
- The admin dashboard shows one unadopted-machines alert per cluster instead of
  one per node, and no longer cuts the quick action titles.
- Stopped machines are readable on the dashboard, and the home page, the machine
  list and the machine pages fit narrow phones.
- French uses one word per thing: instantané, étiquette, pont, en marche.

### Project

- Try PVMSS without Proxmox: `docker compose -f docker-compose.demo.yml up --build`
  starts it on two simulated clusters. A security policy is in `SECURITY.md`.

## 1.2.0 (2026-12-26)

### Upgrading from 1.1

- Back up SQLite before upgrading. PVMSS migrates the database to schema
  version 3 at startup, and 1.1.0 refuses to open it afterwards: the backup is
  the only way back. Read the [upgrade guide](docs/upgrade.md#from-11-to-12).
- The built-in demo cluster is gone. PVMSS refuses to start with
  `PVMSS_CLUSTER_SOURCE=fake`. Deployments that use `proxmox` need no change.
  To try PVMSS without Proxmox, run `make demo` from a clone of the repository.
- Building a template by downloading a cloud image needs two more privileges on
  the service account. Everything else works with the existing role.
- VMs whose lease started before the upgrade are no longer deleted at expiry
  until someone extends the lease once (#321).

### Cloud images and templates

- Build a template from a cloud image under **Cloud images**, from an image on a
  Proxmox storage or an address the node downloads. Search images by name, filter
  them by storage or node, then choose the vCPU, memory, disk size and node. The
  template uses UEFI and q35 by default and is approved at once (#275, #310).
- Edit a template's name, CPU, memory and description under **VM templates**. The
  change is now made in Proxmox and applies to new VMs only. In 1.1 it stayed in
  PVMSS and did not change the template. Operators can edit templates too (#323).
- Administrators can delete a template and its disks from Proxmox. Auditors no
  longer see template details (#323).
- Bridge choices show the bridge's Proxmox comment (#310).

### Creating and using machines

- Cloud images are listed apart from the other templates when creating a VM
  (#310).
- Choose a user name, a password and SSH public keys when creating a VM from a
  Linux template that has a cloud-init drive. Change that login later from the
  VM's **Overview** tab: it applies the next time the VM is started or restarted
  from PVMSS (#275).
- Give new VMs a fixed IP address. Administrators set one address range per
  bridge and VLAN under **Bridges**; clones of Linux cloud-init templates get a
  free address from it. Networks without a range keep DHCP. A duplicated VM no
  longer starts with the fixed address of its source (#275).
- Type on your own keyboard in the graphical console of machines created from a
  cloud image, which start with a US layout. Accented letters do not go through
  (#311).
- Convert capital letters in a VM name to lowercase instead of refusing them, when
  creating, renaming or duplicating a VM (#313).
- Show a warning when a clone succeeds but its tag, CPU, memory, disk resize or
  start fails. Before, the failure was only in the server log (#271).
- Detect a template's cloud-init drive on any slot, not only `ide3`. Clones of
  templates that keep it on another slot, such as `ide2`, are now full copies,
  as `ide3` ones already were.

### Security

- Cards that a user swaps or adds keep the VLAN and rate limit of the VM's first
  card. Before, a user could lose the limits set by an administrator through
  the API (#269).
- Five failed sign-ins block a Proxmox account whatever the spelling of its
  name. Sign-in limits count an IPv6 client by its /64 (#273).
- After a failed clone, PVMSS deletes the VM only if it still has the requested
  name, so a VM that took the same number is kept (#271).
- An expired lease can no longer delete another VM. When a leased VM was deleted
  in Proxmox and another clone of the same source took its number in the same
  pool, PVMSS deleted the new one. It now compares the machine UUID and deletes
  nothing in case of doubt (#321).
- A VM that reuses the number of a deleted VM no longer shows that VM's metrics.
  Proxmox keeps them by number, so another user's CPU, memory, disk and network
  history could appear. The **Activity** tab of a duplicated VM starts at the
  duplication as well. VMs cloned or restored directly in Proxmox are covered
  from `pve-manager` 9.2.33 on (#319).

### Fixes

- The history charts of a VM keep their proportions and line up at every width.
  They start at zero, follow the real time of each sample and show the value
  under the pointer. Rates below 1 MiB/s are shown in KiB/s (#317).
- Text consoles work with a real Proxmox server. They closed on the first
  output (#268).
- Several graphical consoles of one VM can open at the same instant (#305).
- A VM starts again when a CPU or memory change fails (#270).
- A deleted VM leaves the list at once, and a deletion that fails in Proxmox is
  reported as an error. Its pool can be deleted right after its last VM (#307).
- One offline node no longer makes the whole cluster unreachable. Its VMs stay
  listed with their last known settings (#290).
- Back, Forward and signing in again return to the tab named in the URL (#291).
- The admin node page shows shared directory storage as shared (#283).
- `GET /api/v1/vms/{cluster}/{vmid}/audit` answers 400 to an invalid `page`
  instead of an empty list (#283).
- The **Console** button no longer covers the status in the machine list (#315).

### Deployment

- The Helm chart is published as a package:
  `oci://ghcr.io/julienhmmt/charts/pvmss`. The `.tgz` is attached to each
  release for installs without internet access (#267).
- `PVMSS_CLUSTER_SOURCE` is no longer required (#298).
- Upgrades refresh the built-in documentation pages. Pages an administrator
  edited keep their text (#309).

## 1.1.0 (2026-12-21)

### Upgrading from 1.0

- Back up SQLite before upgrading. PVMSS migrates the database to schema
  version 2 at startup. Read the [upgrade and rollback guide](docs/upgrade.md)
  before reverting to an older binary, which gives restricted accounts full
  administrator access.
- Users need a pool assigned in PVMSS for password sign-in. OIDC sign-in
  no longer creates a pool. Use **Admin > Users > Grant access** to assign
  a personal pool to an existing Proxmox account.
- Each cluster now controls its sign-in realms. Until the first successful
  discovery, only `pve` accounts and local administrators can sign in.
  Discovery preserves previously usable realms. New realms start disabled.

### Access and administration

- Owners can assign Administrator, Operator and Auditor roles under **Settings >
  Accounts** or through the API. Operators support existing VMs and decide
  quota requests. Auditors can inspect the portal and export audit logs.
  Existing accounts keep admin access. A role change revokes local sessions.
- Users can enroll in Proxmox TOTP and generate recovery keys. Administrators
  can require TOTP per cluster and review realm grants.
- Quota decisions show the granted amount and accept an optional comment.
  PVMSS rejects approvals that would leave the allowance unchanged or lower it.

### Dashboard and machines

- The header shows cluster status. The admin dashboard links directly to
  clusters, machines and audit logs.
- Filter machines by OS family or delete a machine from the list with confirmation.
- Live VM graphs show disk and network rates instead of running totals.
  History refreshes every minute.

### Deployment

- Linux amd64 and arm64 tarballs include the binary, web build, environment
  template, systemd unit, installation guide and licence. Verify downloads
  with `SHA256SUMS` or build locally with `make dist`.
- The [Proxmox VE installer](docs/lxc.md) creates an unprivileged Debian 13
  LXC, verifies the release tarball and starts PVMSS. Choose a local `admin`
  password at the prompt or supply `--admin-password-file` for unattended installs.

## 1.0.0 (2026-12-13)

PVMSS now runs a Go REST API and a SvelteKit portal. The rewrite developed
under the v0.4 name goes directly from 0.3.0 to 1.0.0.

- Pool users can create multi-disk VMs from approved ISOs or templates,
  open a console, manage snapshots and request more capacity.
- Administrators can manage multiple clusters, inspect connection test
  history, set quotas and review activity.
- The 1.x compatibility commitment covers `/api/v1/*` and the documented
  environment variables. Breaking changes require a new major version.

- Once a cluster is registered, creating the first local administrator
  requires a signed-in Proxmox administrator. Without one, set
  `ADMIN_PASSWORD_HASH` and restart.
- Sign-in and first-administrator requests must send
  `Content-Type: application/json`; anything else gets `415`.
- The CSRF token is read from the `X-CSRF-Token` header only.
- Changing or clearing `ADMIN_PASSWORD_HASH` ends bootstrap admin sessions,
  including those from development builds. `setup` is a reserved account name.
- Without `ADMIN_PASSWORD_HASH`, the setup owner no longer counts toward
  `PVMSS_MAX_LOCAL_ADMINS`.
- The browser trace proxy uses the OTLP collector CA and client certificate.
  Inbound traces are joined only when telemetry is configured.

### Moving from 0.3.0 or a development build

Install one replica with a fresh SQLite file. There is no database migration
or legacy settings importer. Keep the old database and configuration for
rollback. Existing VMs remain in Proxmox. See [installation and recovery](docs/upgrade.md).

Recreate the environment using [the configuration reference](docs/configuration.md).
Personal API tokens, cloud-init authoring and SSH publishing are gone.
Proxmox service tokens still connect the portal to each cluster. VM details
can still display the SSH user from a guest's cloud-init configuration.

### Portal and VM management

- Switching clusters discards late results from the previous selection.
  Template lists hide disabled nodes, and tag counts use the selected cluster.
- Template clones apply the selected profile's CPU and memory. Disk growth
  checks node limits and available storage. Additional disks use a bus with
  free slots.
- A failed session check offers a retry on protected pages. Rejected form
  submissions no longer trigger a full-page reload or an automatic retry.
- Live VM status clears completed locks. Profile refreshes keep notifications,
  and keyboard navigation follows the visible command palette order.

### Administration

- Deleting a managed SSO pool ends its owner's portal sessions and keeps
  the external account. Pool activity uses the registered owner's identity.
- Profile imports preserve IDs after a rename. Documentation edits retain
  drafts on failure, and the audit log records successful page changes.
- A staged database import can be confirmed only once successfully.
  Shutdown gives background tasks up to five seconds to finish.
- Removed the development-only `pvmss-checklist` command. The dashboard
  onboarding checklist and the recovery assistant remain available.
