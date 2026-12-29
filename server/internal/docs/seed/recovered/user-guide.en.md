# User guide

PVMSS (Proxmox Virtual Machine Self-Service) is a self-service portal that lets
you create, manage, and access the consoles of virtual machines hosted on
Proxmox VE, without using the Proxmox interface directly.

## Quick start

1. **Log in** on the [login page](/login): pick your cluster, then enter the credentials your administrator gave you - or click "Continue with SSO" when the cluster offers single sign-on.
2. **Find your VMs** on the **My machines** page; search by name, VMID, or tag.
3. **Create a VM** with the "Create a VM" button, then fill in the required parameters.
4. **Open the console** once the VM is created and started, through the integrated noVNC or serial client.

## Home

After you sign in you land on the **Dashboard**. **My machines** lists your VMs and shows your quota usage under the list; the sidebar counts your machines and running tasks. Every long operation (create, delete,
snapshot…) appears in the task tray at the top so you can navigate away while
it runs.

## Creating a virtual machine

Open the wizard via "Create a VM" after signing in. **Simple** mode asks only
what is needed; **Detailed** mode exposes every option. Configure:

- **Source**: an **ISO** image or a Proxmox **template** to clone - both from the administrator-approved lists. A template clone stays on the template's node and keeps the sign-in built into the template unless you set your own (see **Signing in to your VM** below).
- **Name and description**: a lowercase, hyphenated, unique name within your pool. A clear name (like `web-prod-01`) makes the list searchable and the activity log readable.
- **Cluster and node**: the node is chosen automatically (least loaded approved node with enough storage) unless you pick one in Detailed mode.
- **Profile (optional)**: if your administrator published hardware profiles, pick one to fill CPU, memory, and disk automatically.
- **Resources**: sockets, cores, memory, and disk size. Values are clamped by the cluster policy and your per-user quota.
- **Storage**: a storage approved by your administrator; the wizard checks free space live.
- **Network**: one or more network cards, each with a bridge and a card model (VirtIO, E1000, RTL8139). The Proxmox firewall is always enabled; your administrator may impose an isolation VLAN.
- **Firmware**: UEFI (default on) with an empty EFI key store - Secure Boot is never enabled, because most Linux ISOs are unsigned and would not boot with it. TPM 2.0 for guests that require it.
- **Startup**: choose whether the VM starts automatically after creation.
- **Tags**: pick from the administrator-curated list.

The **Review** step summarizes everything before you submit. When you
reach your quota (max VMs) or a gabarit limit, the request is rejected before
any Proxmox call is made.

## Signing in to your VM

- **Template clone with cloud-init** - the wizard shows **Sign-in** fields:
  user name, password and SSH public keys. PVMSS sets this account up on the
  first start. The password works on the console; SSH usually needs a key.
  PVMSS does not keep the password, so note it down.
- **Other template clone**, or fields left empty - sign in with the access
  your administrator built into the template. Every VM cloned from the same
  template shares it; ask your administrator if you do not have it.
- **ISO install** - install the system from the browser console and create
  your own account during the installation.

Once the VM runs and its guest agent reports an address, the **Overview**
tab shows the SSH command. The browser console works in every
case.

## Finding a virtual machine

**My machines** lists your VMs with VMID, name, cluster, node, tags, status,
and quick actions (console, details). Search, filters, and sort order are
kept in the URL so a view can be bookmarked or shared. Select several rows to
run a **bulk power action**; each VM reports its own success or error.

When PVMSS is connected to more than one Proxmox environment, the list
covers the cluster you signed in to; sign in to another cluster to see its
VMs. A VM is always identified by its `cluster` and its `VMID`, so the same VMID can
exist on different clusters without conflict.

## Managing a virtual machine

The VM details page has six tabs: **Overview** (how to connect, metrics,
allocated resources, description), **Disks** (with the CD-ROM drive),
**Network**, **Hardware**, **Snapshots** and **Activity**. The header carries
the status pill, the console button, one power button and a menu with the other
actions.

### Overview and actions

- **Start**, **Shutdown** (graceful, guest agent / ACPI), **Reboot**, **Force stop** (hard power off), **Reset**, **Pause**, **Resume**.
- **Console** - open the graphical console.
- **Boot from CD-ROM** once (**Disks** tab) - restart on the mounted ISO for a single boot.
- **Rename** and edit the **description** (Markdown is rendered).
- **Duplicate** - clone the VM under a new name, on the same node.
- **Delete** - permanently delete the VM (confirmation dialog).
- **Lease** - when your cluster uses leases, your VM expires on the date shown under **Details**. PVMSS warns you some days before, then on the last day: in the notifications, on the dashboard, in the machine list and on the VM's page. Click **Extend lease** on any of them to push the date out (up to the cluster's lease length). An expired VM is stopped, then deleted with its disks after a grace period. Until then you can still extend the lease and start the VM again. Starting it without extending does not prevent the deletion.
- **Metrics** - CPU, memory, disk, and network history over the last hour, day, or week, from the creation of the VM.

Prefer **Shutdown** over **Force stop**. If shutdown does nothing, the QEMU guest
agent is probably missing inside the VM: install it, or use **Force stop**.

### Disks

Add a disk on an approved storage, grow an existing disk, or detach one. Bus
slots are limited per VM. You can also load or eject an ISO in the CD-ROM drive.

### Network

Edit each network card: bridge, model, VLAN tag, and rate limit (Mbps).

### Hardware

Change sockets, cores, and memory within policy limits, and set tags from
the curated picker.

### Snapshots

- **Create**: enter a name (starts with a letter, then letters, digits, hyphens or underscores - 2 to 40 characters), an optional description, and choose whether to include RAM state.
- **Schedule**: optionally take a snapshot automatically every day or every week and keep the newest N; automatic snapshots are badged `auto` and only they are pruned - manual snapshots are never deleted by the schedule.
- **View**: name, description, creation date, and whether RAM was included; the current state is marked.
- **Restore**: restores the VM to the snapshot state (the VM is stopped, then restarted). This is destructive - changes made after the snapshot are lost.
- **Delete**: permanently removes a snapshot and frees its storage.

**When snapshots are unavailable**: the tab names the disk and the storage at
fault. PVMSS follows the answer of Proxmox.

| Storage | Snapshots |
|---|---|
| ZFS, ZFS over iSCSI, LVM-thin, Ceph RBD | Yes |
| BTRFS | Yes, with raw or qcow2 disks |
| Directory, NFS, CIFS | With qcow2 disks |
| LVM | With qcow2 disks, on Proxmox VE 9 with `snapshot-as-volume-chain` enabled on the storage |
| iSCSI used directly | No |

Every disk counts, EFI and TPM included. On LVM, enabling
`snapshot-as-volume-chain` only affects disks created afterwards: ask your
administrator to convert older disks to qcow2.

**Restoring**: ZFS, and storages with `snapshot-as-volume-chain`, only restore the
most recent snapshot. To go further back, delete the newer ones first.

Your administrator may set a maximum number of snapshots per VM. Snapshots
consume storage, so delete old ones when no longer needed.

### Activity

Every action performed on the VM through PVMSS - who, what, when. Tick rows
(or the page's select-all box) and **Export CSV** downloads just the checked
entries; with nothing checked it downloads every entry inside the chosen
range (last 24 hours, 7 days, 30 days, or all).

## Consoles

The console page offers two clients:

- **Graphical** (noVNC) - the graphical display, with the same power actions as the details page.
- **Text** (serial terminal, xterm.js) for guests with a serial port; you can enable a serial port on a VM that has none.

Both are relayed by PVMSS with a single-use ticket; no direct access to
Proxmox is needed.

## Limits

Your administrator controls most limits per cluster; PVMSS enforces them
server-side before any Proxmox call is made.

- **Quota** - maximum number of VMs for your pool (a cluster default, possibly overridden for your pool by the administrator).
- **Gabarit** - per-VM ceilings on sockets, cores, memory, disk size, network cards, and snapshots.
- **VM name** - a lowercase hostname, at most 63 characters, unique in your pool.
- **Description** - at most 512 characters.
- **Bulk power actions** - up to 100 VMs per request.
- **Snapshot name** - a leading letter, then letters, digits, hyphens or underscores, 2 to 40 characters; `current` is reserved.

## Best practices

- Use descriptive, hyphenated VM names.
- Start from a profile when one fits your workload.
- Keep snapshots for meaningful checkpoints only.

## Known limitations

- Only KVM/QEMU VMs are supported; LXC containers are not.
- Backups are handled in Proxmox, not in PVMSS. Only administrators can migrate a VM.
- Advanced networking (firewall rules, SDN) is configured in Proxmox.

## Security and privacy

- Console sessions are authenticated and session-based.
- Each user can view and manage only the VMs in their own pool; this is enforced server-side on every request.
- Administrator access is separate and requires additional authentication.

## Tips and tricks

- Change your password from the **Profile** page (SSO accounts have no PVMSS password - it is managed by the identity provider).
- Use the search page to find a machine fast, across filters, without scrolling the list.
- Bookmark filtered VM lists and specific VM detail pages.
- The application follows your browser language preference, and you can pick another language on your **Profile** page - English, French, German and Italian are available.
