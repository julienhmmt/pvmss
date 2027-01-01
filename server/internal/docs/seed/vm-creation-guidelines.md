# VM creation guidelines

The values on this page are the portal defaults. Your administrator may set
stricter limits.

## Naming

VM names are hostnames: lowercase, hyphenated, at most 63 characters, and
unique within your pool. A descriptive name like `web-prod-01` is easier to find in the VM list and the
activity log than `vm1`. PVMSS converts capital letters to lowercase.

## Sources

- **ISO** - installs from an administrator-approved image; the installer
  starts from the empty disk's fallback to the CD-ROM, and the VM boots from its
  disk once installed, even with the ISO still mounted.
- **Template** - clones an approved Proxmox template. The VM stays on the
  template's node, and the disk cannot be smaller than the template's. If the
  template supports cloud-init, choose your user name, a
  password and SSH public keys in the wizard. Otherwise, or if you leave these
  fields empty, the clone keeps the sign-in built into the template: ask your
  administrator for it.

### Does my VM depend on its template?

PVMSS decides this for you when the VM is created:

- **Cloud image**, or any template with a cloud-init drive: your VM gets its own
  full copy of the disk. It keeps working if the template is deleted.
- **Other template, same storage**: your VM shares the template's disk (a
  *linked clone*). It is created faster, and the template cannot be deleted
  while your VM exists.
- **Other template, another storage**: your VM gets its own full copy. The
  wizard tells you so.

### Can I close the page?

Yes. Once PVMSS says that your VM is on its way, it finishes the work without
the page: resources, disks, network address, sign-in and start. When you come
back, the bell at the top of the page shows the result, and any step that
failed. This also applies when you duplicate a VM.

If PVMSS restarts in the meantime, it picks up where it stopped. One exception:
PVMSS never stores your password. If it could not set it before the restart, your
VM stays stopped and a warning tells you to delete it and try again.

## Resources

- A template clone inherits CPU and memory unless you select a profile or
  specify those resources. You can grow the boot disk but cannot shrink it.
- Start from a **profile** when one fits your workload; profiles encode the
  approved CPU, memory, and disk combinations and keep the catalog consistent.
- Custom values are clamped by the cluster policy: requests above the per-user
  quota, the gabarit limits, or the node capacity are rejected before any
  Proxmox call is made.
- Leave the node unset and PVMSS picks the least loaded approved node with
  enough free storage.
- Disks use the storage you select; pick a storage that matches the disk's
  expected I/O profile.

## Firmware

New VMs boot in **UEFI** by default, with an EFI disk holding an **empty key
store**. That means UEFI itself (GPT, EFI variables, the q35 machine type) but
no **Secure Boot** - PVMSS deliberately never enables it. Secure Boot only
runs bootloaders signed by the keys enrolled in the EFI variables, and PVMSS
creates VMs from whatever ISO an administrator approved: most Linux install
media is unsigned (Arch's official image states outright that it does not
support Secure Boot), so with Secure Boot on the installer never starts and
the VM stops at the UEFI shell with no way back. If you need Secure Boot - for
a Windows 11 guest, say - enable it in Proxmox itself, where you can verify
that the specific ISO is signed.

Simple mode always uses UEFI. To start with SeaBIOS instead, for an old system,
use Detailed mode.

Enable **TPM 2.0** for guests that require it (Windows 11).

The **OS** field (ISO installs only) sets the guest family. Choosing **Windows 11**
turns UEFI and TPM 2.0 on, since Windows 11 Setup requires both. A Windows
install gets a SATA disk and, unless you choose another model, an e1000 network
card, because Windows Setup has no VirtIO drivers.

## After creation

New VMs appear in **My machines** as soon as the create task finishes. The first
boot may take a minute; the console shows live boot output.
