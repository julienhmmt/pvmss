# Admin guide

Only administrators can see this page. The full walkthrough is in the
[Administrator guide](/docs/admin-guide).

Local administrators and users with Administrator, PVEAdmin or Permissions.Modify at the cluster root cannot create or clone VMs. Group assignments count. If verification fails, check that the service token has Sys.Audit on /access and its children.

## Infrastructure

**Clusters** connects one or more Proxmox environments (URL, API token,
connection test). Each cluster has an id (chosen at creation; `default` for the first one) and an editable label; the edit form also renames the id - it is rewritten everywhere PVMSS stores it and old links stop working. **Nodes**
approves the hosts users may create VMs on. **PVMSS users** creates self-service
users (Proxmox user + pool + ACL in one step).
**Grant access** gives an existing Proxmox account (`pve`, `pam`, LDAP, AD or
OpenID) its own pool: pick the realm, then the account, or register an external
name. Its password is untouched, deleting the pool keeps the account, and the
user signs in as `name@realm`. On the sign-in pages, people choose **Proxmox
account** (`@pve`, or `@pam` when open) or **Company directory**; the admin
page offers **Company directory** next to the local account.

**Realms** (inside a cluster, local administrators only) chooses which sign-in
realms PVMSS accepts. Only `pve` is on by default. Disabling a realm ends its
sessions; VMs stay. A realm that disappeared, changed type, or that you flagged
with **Require revalidation** needs each grant approved again in **Review
grants**, once you have confirmed who owns the account. A directory replaced
under the same name cannot be detected automatically. SSO users need **Grant
access** before their first sign-in.

Before enabling **Require TOTP** on a cluster, verify local access at [/admin/login](/admin/login). Users without TOTP, Proxmox administrators included, set it up in PVMSS at their next sign-in. The option needs a verified Proxmox certificate. Details and lost phones: [Administrator guide](/docs/admin-guide).

### VM templates and sign-in

Give each Linux template a **Cloud-Init** drive in Proxmox, with `cloud-init`
installed in the image. Users then choose their own user name, password and SSH
keys when they create a VM. Setup steps: [Administrator guide](/docs/admin-guide).

The quickest way to get one is **Cloud images > Create a template**, from a
cloud image published by Debian, Ubuntu and others. In Proxmox, first add
**Import** to the content of a storage such as `local`.

To give these VMs a fixed IP address, add one range per network under
**Bridges**, section **IP address ranges**. PVMSS takes a free address from it at
each creation and releases it when the VM is deleted. It cannot see devices
outside Proxmox: reserve a range for it, outside DHCP. Without a range, VMs use
DHCP.

Without that drive, on Windows, or when the user leaves the fields empty, a
clone keeps exactly what its template carries:

- set a user and either an SSH public key or a password in the template's
  **Cloud-Init** tab, or bake an account into the image itself;
- install and enable `qemu-guest-agent`, so the VM reports its address and
  the **Overview** tab can show the SSH command.

Every VM that keeps the template's sign-in shares it. Hand it to your users,
or keep one template per team. ISO installs are unaffected: users create
their own account during the installation, from the browser console.

You can delete a cloud image template without affecting the VMs made from it:
each one has its own full copy of the disk. A VM made from another template, on
the same storage, shares the template's disk: Proxmox refuses to delete that
template while the VM exists. Details:
[VM creation guidelines](/docs/vm-creation-guidelines).

## Resources and provisioning

The **Infrastructure** and **Catalog** groups let you approve or hide the
storages, bridges, ISOs, and VM templates that VM creation may reference.
The **Catalog** group also manages VM profiles and tags. Discovered resources appear
automatically; toggle the enabled switch to control what users see. When a
resource disappears from Proxmox, its stale approval is flagged so you can
remove it.

In the profile create/edit dialog, **Expert mode** swaps the form for a JSON
editor holding one profile. Field names match the export file (`label`,
`sockets`, `cpuCores`, `memoryMB`, `diskGB`, `bus`, `description`); the editor
checks the PVMSS rules before saving. Enable/disable stays in the profile list.

## Migrating a VM

On **Infrastructure > Nodes**, open a node: every PVMSS-managed VM has a
**Migrate...** button. Operators use **Migrate** in the VM's action menu. The dialog checks where the VM can go, you pick a
target node, review the summary and confirm. The migration runs as a Proxmox
task, followed in the task tray (you can close the dialog meanwhile), and the
VM leaves the source node's list when it completes. A running VM migrates
live, a stopped one offline.

Limits:

- Administrators and operators only, one VM at a time, within one cluster.
- Only PVMSS-managed VMs (tagged `pvmss`).
- Targets are approved, online nodes that Proxmox accepts for that VM.
- There is no target-storage picker: local disks are carried by Proxmox
  (`with-local-disks`) when the VM has any.
- The per-node capacity caps are warnings, not blocks: a target above its cap
  shows a badge and stays selectable.
- A locked VM, or a running VM with local resources (PCI or USB passthrough),
  is refused; stop the VM or wait for the lock to clear.
- HA-managed VMs and cross-cluster migration are left to Proxmox.

The migration is recorded in the audit log (`vm.migrate`, with the source and
target node). The Proxmox service token needs `VM.Migrate` (see the
[Proxmox permissions](/docs/proxmox-permissions)).

## Policy

Each pool shares a vCPU and RAM budget within one cluster. Set the defaults
under **Limits**. In the pool details, leave a resource blank to inherit its
default or enter 0 for unlimited. The form shows RAM in GiB.

All managed VMs count, including stopped VMs and pending configuration changes.
Lowering a limit leaves existing VMs intact. PVMSS rejects only growth beyond
the affected limit, including snapshot rollback. Administrator changes count
even when they exceed a limit. Direct Proxmox changes bypass these checks and
appear after inventory refresh. Quota requests change only the VM count.

**Limits** sets the per-cluster gabarit (max sockets, cores, memory, disk size,
disks per VM, network cards, snapshots, isolation VLAN) and the
per-pool quota (max VMs). A pool can get its own allowance: set or remove an
override on the pool's details page, review them all on the limits page.
Users at their quota can file an increase request from the create page;
pending requests lead the dashboard alerts and the sidebar count. Approving
one writes an override for the requester's pool (optionally a different
number), denying leaves the allowance unchanged. **Node capacity** caps how
much of each node PVMSS may allocate. Both pages export their settings to a
JSON file and import one back: limits to one, several or all clusters, node
capacity to the cluster on screen or every cluster as one bundle (nodes the
cluster does not report are listed as not found). All of this is enforced server-side before any Proxmox
call.

## Documentation

This page itself is managed under **Documentation** in the admin nav. Admins
can author, edit, toggle, and delete Markdown pages in English and French.
Built-in pages (like this one) are marked **system** and cannot be deleted,
but their content may be edited. Each page has an audience of `user` (public)
or `admin` (admin-only).

The original title determines the page ID. Editing the title keeps the same
URL. **Save & View** opens the language you edited. If saving fails, your
draft stays in the editor. The audit log records successful changes.

## Announcements and maintenance

Under **Announcements**, publish a banner for users: a message, a severity and
optional start and end dates. It can also show on public pages, and users can
dismiss it if you allow it.

Tick **Maintenance** to block PVMSS while you work. Without dates it starts when
you save and stops when you turn it off. With dates it runs by itself. Users are
signed out, see your message and the expected end, and their consoles close
within 30 seconds. Their VMs keep running. Administrators, operators and
auditors keep access and see a banner while the mode is on.

The message only shows once the maintenance starts. To warn users in advance,
publish a separate announcement that names the date.

Automatic snapshots pause during the maintenance. So do the stop and the deletion
of expired VMs, which wait 24 more hours after the end, so users have time to
renew.

If no administrator can sign in, set `PVMSS_MAINTENANCE_DISABLED=true` and
restart PVMSS. Remove it once the maintenance is turned off.

## System

The **App info** page shows the running version, environment, and cluster
status. **Settings** holds the audit log (with retention and prune preview),
the owner-only **Accounts** tab for local administrators, and the database
export / two-phase import. Resetting, disabling or deleting an account
revokes its sessions; if the only owner loses access, set
`ADMIN_PASSWORD_HASH` and restart to regain ownership - details in the
[Administrator guide](/docs/admin-guide).

**Settings > Notifications > Email (SMTP)** is off by default. Enter the relay,
sender and administrator mailbox or list. Use port 465 for implicit TLS or
STARTTLS on other ports. Enter both credentials if required. Save, send a test,
then enable delivery. Administrators receive quota requests and outages.
Set the email address in Proxmox for each requester or managed pool account
to receive quota decisions, lease alerts and snapshot failures. Users can choose another address in their profile. Disabling email
drops waiting emails and leaves the webhook running.

**Settings > Notifications** sends events to a webhook: new quota requests,
quota decisions, failed automatic snapshots, unreachable clusters, and leases
about to expire or expired. It is off by default. Lease events come from a daily
check, once per lease date.

The **Saved configuration** block shows what is stored: sending state, format,
destination host, secret, private addresses and events. The URL itself is never
shown again.

1. Choose the format: JSON for your own service, or Slack, Teams or Discord.
2. Paste the URL. For JSON, also set a signing secret and copy it to your service.
3. Select the events, save, then choose **Send a test**.
4. Turn on **Send notifications** and save.

Messages contain user names and the reasons people typed, so choose a channel
only administrators can read. If the receiver is on your own network, turn on
**Allow private network addresses**. The page lists the latest notifications and
says why one failed. The URL and the secret are never shown again.

On LXC installations made with the password prompt, sign in at `/admin/login` as `admin` with the password chosen during installation.

## Prepared private networks

Under **Infrastructure > Bridges**, use a dedicated simple zone on a single-node cluster. The feature starts disabled. The preparation command creates four empty VNets. Review all pending changes before running it. Applying SDN reloads the node network, publishes every pending SDN and host network change and duplicates NAT rules in existing zones. Enabling reservations in PVMSS only reads Proxmox.

Use a service account with visibility into every guest and snapshot, including containers and templates, and audit access to the whole zone and both firewall configurations. Enable the datacenter firewall with input policy DROP or REJECT and keep the host firewall enabled. Do not approve the VNets as shared bridges. Each must be active, untagged, without a subnet and unused when first reserved. Do not grant users direct VNet access.

One network per pool can be reserved. There is no DHCP or internet access. Disabling new claims preserves ownership and keeps the VNets out of the shared catalog. A reference in a guest or snapshot prevents release.

Choose a private IPv4 /24 that does not overlap your other networks (default `10.77.0.0/24`). Select the network during creation or attach it later from the VM's **Network** tab. The extra card counts toward the VM limit. Each VM receives a separate address reservation.

For supported Linux cloud-init clones, PVMSS sets the private address before first boot. For ISO installations, other guests and later attachments, copy the address from **Network** and configure it in the guest without a gateway. Keep the default route on the main card. Detach the private card from **Network** before releasing the network. A pending configuration or snapshot can keep an address reserved.

### On-demand provisioning

Prepared mode is the default and uses existing VNets. On tested single-node clusters, administrators can enable on-demand provisioning for a dedicated Simple zone, even when empty. Release all claims and disable reservations before changing modes. Each new claim creates a separate VNet. Release deletes only the matching PVMSS-managed VNet after checking guest references.

Allow the service account SDN allocation and node audit access only after verifying that repeated applies preserve SNAT and conntrack rules and guest connectivity. PVMSS cannot verify this host protection. Avoid concurrent network maintenance. If a change is interrupted, inspect the VNet, pending changes and reload tasks in Proxmox before using the admin recovery control. Recovery never repeats the apply.
