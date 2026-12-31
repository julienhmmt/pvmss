# Proxmox permissions for PVMSS

The exact `pveum` commands are kept in sync with
the project README. These are the recommended roles; always validate the
privilege list against the Proxmox documentation for your PVE version.

## Roles overview

PVMSS relies on dedicated Proxmox roles and ACLs for three actors:

- **PVMSS_Service** - the backend service account, used through an API token
  (`PROXMOX_API_TOKEN_NAME` / `PROXMOX_API_TOKEN_VALUE`). It performs cluster,
  node, VM, storage, network, and user/pool operations on behalf of the
  application.
- **PVMSS_Admin** - human administrators of PVMSS. They manage the VMs, users,
  and pools PVMSS created, and view cluster and node resources.
- **PVMSSUser** - the per-pool role automatically assigned to every
  self-service user. PVMSS provisions this role, the user, the pool, and the
  ACL when you create a pool from `/admin/pools`. You do not create it manually.

The `PVEVMUser` default role is not used by PVMSS; self-service users get the
scoped `PVMSSUser` role on their own pool instead.

## Service account (PVMSS_Service)

Run as `root` on the Proxmox node. Create the role, then the user and its API
token. The token secret must be stored in `PROXMOX_API_TOKEN_VALUE`.

```bash
pveum roleadd PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Realm.AllocateUser SDN.Audit SDN.Use"

pveum useradd pvmss-svc@pve \
  -comment "PVMSS service account" \
  -enable 1

pveum aclmod / -user pvmss-svc@pve -role PVMSS_Service -propagate 1

# PVMSSUser: role PVMSS grants each self-service user on their pool
pveum roleadd PVMSSUser -privs "VM.Allocate VM.Audit VM.Console VM.Config.Disk VM.Config.Network VM.Config.CPU VM.Config.Memory VM.Config.Options VM.Config.Cloudinit VM.Config.CDROM VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback Datastore.AllocateSpace Datastore.Audit SDN.Use"

pveum user token add pvmss-svc@pve pvmss-service-token --privsep 0
```

`VM.GuestAgent.Audit` covers the guest agent reads PVMSS performs
(`agent/ping`, `agent/network-get-interfaces`) so the VM page can show the
guest's addresses; PVMSS issues no guest-agent writes, so
`VM.GuestAgent.Unrestricted` is not needed. `VM.Clone` is required to create
a VM from a template and to duplicate a VM. Create the `PVMSSUser` role
yourself as above: PVMSS only creates it when it is missing, which would
need the broad `Sys.Modify` privilege. Without `Audit` the address reads fail with `cluster_permission_denied`.

To let PVMSS have a node download cloud images, add two privileges. They allow
writing ISO images, container templates and disk images to the storages, and
make the nodes fetch any address. Images already on a storage do not need them.

```bash
pveum role modify PVMSS_Service --append 1 -privs "Datastore.AllocateTemplate Sys.AccessNetwork"
```

### Remove Permissions.Modify from an existing service account

Earlier versions of this page gave `Permissions.Modify` to the service account.
PVMSS does not need it: `Pool.Allocate` lets it grant `PVMSSUser` on a pool, as
long as `PVMSS_Service` holds every privilege of `PVMSSUser`. Without
`Permissions.Modify`, a leaked token cannot give itself or others more rights.

This command replaces the whole privilege list. If you added privileges, such as
the two for cloud images, add them again afterwards.

```bash
pveum role modify PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Realm.AllocateUser SDN.Audit SDN.Use"
```

Human administrators still need `Permissions.Modify` on `/`: it is how PVMSS
recognizes them.

### Limit the service account to some resources (optional)

`PVMSS_Service` on `/` can change every VM of the cluster. If the cluster also
runs VMs that PVMSS must not touch, use these roles instead. PVMSS then reads the
whole cluster and writes only where you allow it.

A script does it for you. Run it as `root` on a Proxmox node. It prints its plan and
changes nothing until you add `--apply`:

```bash
curl -fsSLO https://raw.githubusercontent.com/julienhmmt/pvmss/main/tools/pve/permissions.py
python3 permissions.py --storage local-lvm --protect-existing
python3 permissions.py --storage local-lvm --protect-existing --apply
```

- Repeat `--storage` for each storage approved in PVMSS, including those with ISO images.
- `--protect-existing` protects every current VM and container without the `pvmss`
  tag, except templates. Use `--protect-pool` or `--protect-vm` to choose them instead.
- `--image-storage` also allows cloud image downloads to that storage.
- `--network` allows an SDN zone or VNet. It replaces the default, so add
  `--network localnetwork` to keep the local bridges.

It creates the account and token if they are missing. Otherwise it keeps the token
and removes `PVMSS_Service` from the account. Run it again with the same options after
adding a guest: earlier protections stay, but a storage or network you leave out loses
its access. `python3 permissions.py --help` lists every option.

The rest of this section gives the same steps by hand.

In Proxmox, a role set on a path **replaces** the one inherited from above. This
is why the roles below repeat some read privileges.

```bash
# Roles
pveum roleadd PVMSS_Audit -privs "Sys.Audit VM.Audit VM.GuestAgent.Audit Datastore.Audit Pool.Audit SDN.Audit"
pveum roleadd PVMSS_VM -privs "VM.Allocate VM.Audit VM.Clone VM.Config.CDROM VM.Config.CPU VM.Config.Cloudinit VM.Config.Disk VM.Config.HWType VM.Config.Memory VM.Config.Network VM.Config.Options VM.Console VM.GuestAgent.Audit VM.Migrate VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback"
pveum roleadd PVMSS_Pool -privs "VM.Allocate VM.Audit VM.Clone VM.Config.CDROM VM.Config.CPU VM.Config.Cloudinit VM.Config.Disk VM.Config.HWType VM.Config.Memory VM.Config.Network VM.Config.Options VM.Console VM.GuestAgent.Audit VM.Migrate VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback Pool.Allocate Pool.Audit Datastore.Audit Datastore.AllocateSpace SDN.Audit SDN.Use"
pveum roleadd PVMSS_Storage -privs "Datastore.Audit Datastore.AllocateSpace"
pveum roleadd PVMSS_Network -privs "SDN.Audit SDN.Use"
pveum roleadd PVMSS_Identity -privs "Sys.Audit User.Modify Realm.AllocateUser"

# Write access, only where PVMSS acts
pveum aclmod /vms -user pvmss-svc@pve -role PVMSS_VM -propagate 1
pveum aclmod /pool -user pvmss-svc@pve -role PVMSS_Pool -propagate 1
pveum aclmod /access/groups -user pvmss-svc@pve -role PVMSS_Identity -propagate 1
pveum aclmod /access/realm/pve -user pvmss-svc@pve -role PVMSS_Identity -propagate 1
pveum aclmod /sdn/zones/localnetwork -user pvmss-svc@pve -role PVMSS_Network -propagate 1
pveum aclmod /storage/<storage> -user pvmss-svc@pve -role PVMSS_Storage -propagate 1

# Read access everywhere else, then remove the broad role
pveum aclmod / -user pvmss-svc@pve -role PVMSS_Audit -propagate 1
pveum acldel / -user pvmss-svc@pve -role PVMSS_Service
```

- Repeat the `/storage/<storage>` line for each storage approved in PVMSS.
- Repeat the `/access/realm/pve` line for each other realm where PVMSS creates
  accounts.
- For an SDN network, grant `PVMSS_Network` on `/sdn/zones/<zone>/<vnet>`. For
  on-demand private networks, the account also needs `SDN.Allocate` on `/sdn` and
  on the dedicated zone.
- With a token created with `--privsep 1`, add the same ACLs for the token
  (`-token 'pvmss-svc@pve!<token>'`): its rights are those held by both the
  account and the token.

Then protect the VMs and containers that do not belong to PVMSS:

```bash
pveum aclmod /vms/<vmid> -user pvmss-svc@pve -role PVMSS_Audit -propagate 1
pveum aclmod /pool/<pool> -user pvmss-svc@pve -role PVMSS_Audit -propagate 1
```

If a guest is in a pool, protect both paths: Proxmox adds the rights of the pool to
those of the guest. A new guest created outside PVMSS is not protected until you
add its line.

For cloud image downloads, use these roles on the target storage and nodes
instead of extending `PVMSS_Service`:

```bash
pveum roleadd PVMSS_Image -privs "Datastore.Audit Datastore.AllocateSpace Datastore.AllocateTemplate"
pveum roleadd PVMSS_Node -privs "Sys.Audit Sys.AccessNetwork"
pveum acldel /storage/<storage> -user pvmss-svc@pve -role PVMSS_Storage
pveum aclmod /storage/<storage> -user pvmss-svc@pve -role PVMSS_Image -propagate 1
pveum aclmod /nodes/<node> -user pvmss-svc@pve -role PVMSS_Node -propagate 1
```

Check the result with `pveum user permissions pvmss-svc@pve`, then create, start,
open the console of and delete a test VM. If a privilege is missing, PVMSS names
it with its path.

`User.Modify` remains broad: the token can still disable or delete any Proxmox
account except `root@pam`.

## Administrators (PVMSS_Admin)

```bash
pveum roleadd PVMSS_Admin -privs "Sys.Audit VM.Audit VM.PowerMgmt VM.Console VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.HWType VM.GuestAgent.Audit VM.Migrate VM.Config.CDROM VM.Config.Options VM.Config.Cloudinit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Permissions.Modify Realm.AllocateUser SDN.Audit Group.Allocate"

pveum useradd pvmss-admin1@pve \
  -comment "PVMSS administrator" -password "strong_password" \
  -enable 1

pveum aclmod / -user pvmss-admin1@pve -role PVMSS_Admin -propagate 1
```

`VM.Migrate` is part of this role, and also of `PVMSS_Service`: PVMSS starts a
migration with the service token, so that token needs `VM.Migrate`. It is not
part of the per-user `PVMSSUser` role.

### Signing in to PVMSS

The role name does not matter: at login PVMSS asks Proxmox whether the account
holds `Permissions.Modify` on `/`. Use the dedicated `PVMSS_Admin` role above;
the built-in `PVEAdmin` role does not carry that privilege, so it does not make
a PVMSS administrator. Keep `-propagate 1` so the grant covers the
whole tree. The check runs once per session, so an ACL added after a user
signed in requires a new sign-in.

The sign-in picker lists the cluster's password realms. A password account gets in only if PVMSS gave it a pool (**Admin > Users**); Proxmox administrators are excepted. Accounts from a Proxmox
OpenID Connect realm sign in with **Continue with SSO** once an administrator
has set the cluster's SSO realm; on a first SSO sign-in PVMSS creates the
user's pool and grants `PVMSSUser` on it. PVMSS local
administrators (managed in **Admin > Settings > Accounts**) need no Proxmox
account and no Proxmox permission at all.

## Per-user pools (PVMSSUser)

With the `PVMSSUser` role in place, PVMSS creates the user, the dedicated pool, and the ACL
automatically when an administrator provisions a pool from `/admin/pools`. No
manual `pveum` steps are required for end users. Each user only sees the VMs
inside their own pool.

## Security recommendations

- Use dedicated Proxmox accounts for PVMSS; never share the built-in
  administrator password.
- Keep the service token secret; it carries high privileges across the cluster.
  Limit it to some resources if the cluster also runs other VMs (see above).
- Restrict service and admin accounts to automated and human operations
  respectively; do not reuse them for unrelated tasks.
- Prefer a dedicated service token over `root@pam` tokens in production.

## Functional scope

PVMSS does not manage the following Proxmox features through its own UI: backups
and restore, LXC containers, SDN orchestration beyond what is read for bridges,
Proxmox firewall, high availability, storage replication, and Ceph/RBD-specific
management. These remain administered directly in Proxmox.

## API families used by PVMSS

PVMSS calls the standard Proxmox API families:

- **Authentication & users**: `/access/ticket`, `/access/users`, `/access/password`, `/access/roles`, `/access/acl`, `/pools`.
- **Cluster & nodes**: `/cluster/status`, `/nodes`, `/nodes/{node}/status`.
- **VM management (QEMU)**: `/nodes/{node}/qemu`, its `config` and `status` subpaths, and VM deletion.
- **Storage**: `/storage`, `/nodes/{node}/storage`, `/nodes/{node}/storage/{storage}/content`.
- **Network**: `/nodes/{node}/network`.
- **Console / VNC**: `/nodes/{node}/qemu/{vmid}/vncproxy` and `vncwebsocket`.

The roles above cover these calls.

**Reset TOTP** in PVMSS acts with the Proxmox account you type, not the service token: that account needs `User.Modify` on `/access/groups` (or on a group containing the target user). `root@pam` works.

## Bridge access

Infrastructure > Bridges lists Linux bridges, Open vSwitch bridges and SDN VNets visible to the service on each node. Approve each network separately per node. A VNet alias appears as its comment.

Grant `SDN.Use` on `/sdn/zones/<zone>/<vnet>` for each permitted VNet, or on `/sdn` for all networks. Keep local bridge access on `/sdn/zones/localnetwork`. Reading SDN metadata also requires `SDN.Audit`. Discovery and approval do not create networks or grant Proxmox privileges.

Only approve a VNet for an imposed isolation VLAN if it is VLAN-aware. Otherwise leave the NIC untagged and use VLAN 0 for IP ranges. Proxmox rejects tags on such VNets. Clones retain the source NICs and their tags.
