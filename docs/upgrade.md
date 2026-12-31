# Upgrading PVMSS

## Binary and LXC installs

For a systemd install from the release tarball, follow the upgrade steps in
[INSTALL.md](../tools/dist/INSTALL.md#6-upgrade). It stops the service, backs
up `/var/lib/pvmss`, replaces the binary and web build, then starts the service.
For an LXC container, see [upgrade inside the container](lxc.md#upgrade-inside-the-container).
The database migration and the rollback warning below apply to both.

## Before any 1.x upgrade

PVMSS upgrades its own database at startup, in one step from any 1.x release.
Stop PVMSS, then copy the SQLite file with its `-wal` and `-shm` files if they
exist. Keep the copy until the new version has run cleanly.

| Release | Schema version |
| ------- | -------------- |
| 1.0     | 0              |
| 1.1     | 2              |
| 1.2     | 3              |
| 1.3     | 16             |

Coming from 1.0, read every section below.

## Any version: remove Permissions.Modify from the service account

Optional but recommended. The documented `PVMSS_Service` role no longer includes
`Permissions.Modify`, which PVMSS never needed on its service account. The upgrade
does not change your Proxmox roles: run the command given in the in-app page
`/docs/proxmox-permissions`. Leave the `PVMSS_Admin` role as it is.

## From 1.2 to 1.3

PVMSS 1.2 refuses to open the database afterwards: the backup is the only way back.

**Development images.** A database already opened by an image built from `main`
after 1.2 (schema 4 to 15) is refused. Restore a 1.0 to 1.2 backup, or start with
an empty database.

**Fewer variables.** Only `SESSION_SECRET` is still required (and `PVMSS_DB_PATH`
outside the Docker image). `PVMSS_PORT`, `LOG_LEVEL`, `LOG_FORMAT` and
`LOG_OUTPUT` now default to `50000`, `info`, `json` and `stdout`. Your current
settings keep working: nothing to change. Do not change `SESSION_SECRET`, which
encrypts the Proxmox tokens. If you remove these variables:

- set them again before going back to 1.2, which refuses to start without them;
- in your own Kubernetes manifest, add `enableServiceLinks: false`
  ([why](configuration.md#kubernetes-without-the-helm-chart)).

The Helm chart no longer sets `TZ`: the container uses UTC unless you add
`deployment.env.TZ`. With the new chart and an older image tag, set the four
variables above in `deployment.env`.

**Setup code.** Only for an instance with no administrator and no cluster: the
setup page now asks for the code printed at startup. Scripts that call
`POST /api/v1/setup/admin` must send it as `code`, or set `ADMIN_PASSWORD_HASH`
instead.

**Notifications.** Email and webhooks start disabled.

**Prepared networks.** The upgrade adds zone reservations, pool ownership and per-VM IPv4 reservations, disabled by default. Configuration import leaves these live records alone. After restoring a database, check each assignment against the actual guest and snapshot configurations before allowing new claims.

**Private networks.** The upgrade applies no SDN change and requires no new
privilege. Before a later downgrade or restore, reconcile pending operations,
back up the database and encryption key together, and check live VNet ownership
before enabling reservations again. See
[on-demand configuration](configuration.md#on-demand-private-networks).

**Leases.** An expired VM is no longer deleted at once: PVMSS stops it, then
deletes it after a grace period of 7 days. This also applies to clusters that
already use leases, and to leases that expired before the upgrade: the first
check stops these VMs and starts their grace period. Nothing is deleted at the
first startup. To keep the old behaviour, set the grace period to 0 under
**Policy** before a lease expires. Owners are now warned 7 days before the expiry.

## From 1.2.0 to 1.2.1

The database does not change, so you can go back to 1.2.0 without restoring a
backup. New disks on directory, NFS and CIFS storages are now qcow2 instead of
raw, which makes snapshots possible. Existing disks keep their format.

## From 1.1 to 1.2

1. Look for `PVMSS_CLUSTER_SOURCE` in your settings. **PVMSS refuses to start
   with `fake`**: the built-in demo cluster is gone. `proxmox` still works, and
   the variable can be removed once you no longer plan to go back to 1.1. To
   try PVMSS without Proxmox, run `make demo` from a clone of the repository.
2. Stop PVMSS and back up the database.
3. Start 1.2. The new tables, `ip_ranges` and `ip_allocations`, are created at
   startup. Existing settings, accounts and VMs do not change.
4. Sign in, check that each cluster is reachable, and open a VM console.
5. Go through the four points below.

### Check after the upgrade

**Leases.** VMs whose lease started before the upgrade are **no longer deleted at
expiry** until someone extends the lease once. Earlier versions did not record
which machine the lease was for, so PVMSS keeps the VM. The daily check names
each expired one in the server log with the event `lease_identity_unknown`.

**Edited templates.** In 1.1, editing a template under **VM templates** changed
only what PVMSS displayed. These values are still shown but are not in Proxmox:
new VMs use the template's own settings. Open **Edit**, check the form, then
**Save** to write them to Proxmox. The form says when this is needed.

**Existing templates.** PVMSS does not convert them. A SeaBIOS template keeps
SeaBIOS, and the graphical console does not adapt the keyboard for its VMs. For
UEFI, q35 and the keyboard, build a new template under **Cloud images**, approve
only that one, and delete the old one once no linked clone uses it. This also
applies to templates built from a cloud image with a development version of 1.2.

**VM charts.** Proxmox keeps metrics by VM number, and PVMSS now hides those older
than the VM. From `pve-manager` 9.2.33 on, Proxmox writes a registration date in
the VM's configuration the first time it changes. For a VM created before that
Proxmox version, the earlier history disappears from PVMSS, once, if the VM is
stopped at that moment or is later stopped, restarted or migrated. Proxmox still
has it.

### New features

Existing features need no new Proxmox privilege. To build templates from cloud
images, enable the **Import** content type on a storage. To let nodes download
these images, also run:

```bash
pveum role modify PVMSS_Service --append 1 -privs "Datastore.AllocateTemplate Sys.AccessNetwork"
```

New clones keep using DHCP until an administrator adds an
[IP address range](FEATURES.md#ip-address-ranges).

The built-in documentation pages take the 1.2 text, except those you edited.
Pages that were hidden or reordered in 1.0 or 1.1 count as edited and keep their
old text. Reordering marks every page.

### Going back to 1.1

1.1 refuses a database opened by 1.2. Stop PVMSS, restore the backup, set
`PVMSS_CLUSTER_SOURCE=proxmox` if you removed it, then start 1.1. Everything
recorded in PVMSS since the backup is lost, but VMs created since then stay in
Proxmox. Keep `PVMSS_DB_RESET_ON_INCOMPATIBLE=false`: with `true`, 1.1 moves the
database aside and starts with an empty one.

**Do not start 1.0 on a newer database.** It does not check the version: it
opens the file and gives restricted accounts full administrator access.

## From 1.0 to 1.1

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

Accounts retain full admin access until the owner assigns a restricted role.
No Proxmox ACL changes are needed. See [local roles](configuration.md#local-administrator-roles).

**Going back to 1.0.** Restore the backup made before the upgrade. 1.0 ignores
restricted roles and treats every local administrator as a full admin.

## Cloud-init and VM access

Users can set a user name, a password and SSH keys when they clone a Linux
template that has a cloud-init drive. PVMSS uses the native Proxmox options for
this, never snippets or SSH access to the nodes. Other clones inherit template
credentials. For ISO installs, create an account during installation.

The Overview tab displays the SSH username from the VM's live configuration
(`GET /api/v1/vms/{cluster}/{vmid}/cloudinit`) and can change the login (`PUT`
on the same path). Proxmox applies the change the next time it starts the VM,
and cloud-init then runs again as on a new machine: the SSH host keys usually
change. It never removes an old account or a key already installed in the guest.

Where an administrator defined an [IP address range](FEATURES.md#ip-address-ranges),
a clone also gets a fixed address through `ipconfigN`. Every other card uses DHCP.
