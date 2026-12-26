# Changelog

## Unreleased

- Choose a user name, a password and SSH public keys when creating a VM from a
  Linux template that has a cloud-init drive (#275).
- Change that login later from the VM's **Overview** tab. It applies the next
  time the VM is started or restarted from PVMSS (#275).
- Give new VMs a fixed IP address. Administrators set one address range per
  bridge and VLAN under **Bridges**; clones of Linux cloud-init templates get a
  free address from it. Networks without a range keep DHCP. A duplicated VM no
  longer starts with the fixed address of its source (#275).
- Build a template from a cloud image under **VM templates**, from an image on a
  Proxmox storage or an address the node downloads. The new template is approved
  at once. Downloads need two more privileges on the service account:
  `Datastore.AllocateTemplate` and `Sys.AccessNetwork` (#275).
- Detect a template's cloud-init drive on any slot, not only `ide3`. Clones of
  templates that keep it on another slot, such as `ide2`, are now full copies,
  as `ide3` ones already were.
- Upgrades now refresh the built-in documentation pages. Pages an administrator
  edited keep their text.
- Deleting a VM waits for Proxmox to finish. The VM no longer stays in the list
  for up to 30 seconds, and a deletion that fails in Proxmox is reported instead
  of being shown as done.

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
