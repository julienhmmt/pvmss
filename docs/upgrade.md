# Upgrading PVMSS

## Binary and LXC installs

For a systemd install from the release tarball, follow the upgrade steps in
[INSTALL.md](../tools/dist/INSTALL.md#6-upgrade). It stops the service, backs
up `/var/lib/pvmss`, replaces the binary and web build, then starts the service.
For an LXC container, see [upgrade inside the container](lxc.md#upgrade-inside-the-container).
The database migration and the rollback warning below apply to both.

## Between 1.x releases

**The built-in demo cluster is gone.** The server refuses to start with
`PVMSS_CLUSTER_SOURCE=fake`. Installs that use `proxmox` need no change, and the
variable can be removed once rolling back to 1.1.0 is ruled out. To try PVMSS
without Proxmox, run `make demo` from a clone of the repository.

**Sign-in now needs an assigned pool.** A Proxmox account that PVMSS never gave
a pool can no longer sign in with its password, even if it has its own pool and
ACL in Proxmox. Proxmox administrators and users created from PVMSS are not
affected as long as PVMSS still records their pool: after a database reset,
adopt the orphan pools first. Give the others access with **Grant access** under Admin > Users.
Open sessions last until they expire. An OIDC sign-in no longer creates a pool: grant access first.

**Sign-in realms become per cluster.** The first successful realm discovery
after the upgrade keeps the previously usable realms enabled. Until then only
`pve` accounts and local administrators can sign in on that cluster. Realms
added later are off. See [realm policy](oidc.md#realm-policy-and-grant-review).

Between 1.x releases PVMSS upgrades its own database in place at startup. Back
up the SQLite file before updating the image.

The schema is at version 3. Older databases upgrade in one start. Version 2 adds
`local_accounts.role`, `clusters.require_totp`, `clusters.realm_policy` and
`managed_pools.approved_generation`; version 3 adds the `ip_ranges` and
`ip_allocations` tables. An older PVMSS refuses a version 3 database, so restore
your backup to roll back. Existing clusters start with realm
migration pending until their first successful realm discovery.
A database stamped with a higher version comes from a later release or a
development build. PVMSS refuses to open it; `PVMSS_DB_RESET_ON_INCOMPATIBLE` can move it aside.

Accounts retain full admin access until the owner assigns a restricted role.
No Proxmox ACL changes are needed. See [local roles](configuration.md#local-administrator-roles).

**Rollback warning.** Older binaries ignore restricted roles and treat local
administrators as full admins. Before rolling back, disable restricted accounts
and revoke their sessions, or restore a backup from before their creation.

## From 0.3.0 or a pre-1.0 development build

Install 1.x alongside the old installation with a fresh database. Existing
VMs stay in Proxmox. PVMSS cannot import the old database.

1. Stop the old instance. Back up the SQLite file, including any
   remaining WAL and SHM files. Save the previous image reference, settings
   and secrets separately for rollback.
2. Choose a new volume or an unused `PVMSS_DB_PATH`. Leave
   `PVMSS_DB_RESET_ON_INCOMPATIBLE=false`. PVMSS creates the full schema
   in one transaction. It refuses incompatible databases. Development Compose
   enables automatic quarantine and can move an incompatible file aside.
3. Configure [the environment](configuration.md) and start one replica.
   Seed the first cluster with the three Proxmox variables or complete `/setup`.
4. Recreate policies, catalog approvals and accounts. Review existing pools
   and tags in `/admin/recovery` before adopting them. This reads Proxmox.
   It cannot restore local settings, documentation edits or audit history.
5. Check cluster connectivity and VM visibility as an administrator and a
   pool user. Restart with the same volume and verify the settings persist.

To roll back, stop 1.x and start the previous image with its own database
and settings. Restoring SQLite does not undo changes made in Proxmox.

## Cloud-init and VM access

PVMSS removed cloud-init authoring, cloud-image imports and console password
resets in 2026. Users can set a user name, a password and SSH keys when they
clone a Linux template that has a cloud-init drive. PVMSS uses the native
Proxmox options for this, never snippets or SSH access to the nodes. Other
clones inherit template credentials. For ISO installs, create an account during
installation.

The Overview tab displays the SSH username from the VM's live configuration
(`GET /api/v1/vms/{cluster}/{vmid}/cloudinit`) and can change the login (`PUT`
on the same path). Proxmox applies the change the next time it starts the VM,
and cloud-init then runs again as on a new machine: the SSH host keys usually
change. It never removes an old account or a key already installed in the guest.

Where an administrator defined an [IP address range](FEATURES.md#ip-address-ranges),
a clone also gets a fixed address through `ipconfigN`. Every other card uses DHCP.

Check each node for legacy `pvmss-*.yml` snippets. PVMSS no longer tracks
these files or warns about them when deleting a VM. **Before removing a file
manually, verify that no VM or template still references it.**
