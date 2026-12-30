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
pveum roleadd PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Permissions.Modify Realm.AllocateUser SDN.Audit SDN.Use"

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

The privileges listed per role above are the minimum needed for these calls.

**Reset TOTP** in PVMSS acts with the Proxmox account you type, not the service token: that account needs `User.Modify` on `/access/groups` (or on a group containing the target user). `root@pam` works.

## Bridge access

Infrastructure > Bridges lists Linux bridges, Open vSwitch bridges and SDN VNets visible to the service on each node. Approve each network separately per node. A VNet alias appears as its comment.

Grant `SDN.Use` on `/sdn/zones/<zone>/<vnet>` for each permitted VNet, or on `/sdn` for all networks. Keep local bridge access on `/sdn/zones/localnetwork`. Reading SDN metadata also requires `SDN.Audit`. Discovery and approval do not create networks or grant Proxmox privileges.

Only approve a VNet for an imposed isolation VLAN if it is VLAN-aware. Otherwise leave the NIC untagged and use VLAN 0 for IP ranges. Proxmox rejects tags on such VNets. Clones retain the source NICs and their tags.
