# Getting started

Welcome to PVMSS, the self-service portal for your Proxmox virtual machines.
This guide covers logging in, finding your VMs and creating a new one.

## Appearance

Open **Appearance** at the bottom of the sidebar or in [your profile](/profile).
Choose light, dark or system mode. Your browser remembers the palette when
the mode changes.

- **Braise** (default) pairs orange with warm neutrals.
- **Ardoise** keeps orange on blue-gray surfaces.
- **Encre** shifts from violet to lavender.
- **Boréal** pairs deep green with mint.
- **Obsidienne** keeps orange on white or black.

## Logging in

Pick your cluster and use your Proxmox credentials on the [login page](/login),
or click "Continue with SSO" when the cluster offers single sign-on.
If the selected cluster is unreachable, the form says so - try again later or
pick another cluster. If your administrator opened more than one way to sign in, choose yours
above the form: **Proxmox account** (the default) or **Company directory**,
then enter only your username. The page shows who you will sign in as. Your
choice is remembered. Only the realms your
administrator enabled are offered, and SSO needs access granted first. Local
administrators use **Administrator sign in** to open the dedicated
[admin login page](/admin/login).

For LDAP, Active Directory and PAM, enter your exact username. If your account
starts with `pvmss-`, include that prefix. The short-name fallback applies
only in the `pve` realm.

If Proxmox asks for TOTP, enter the current code from your authenticator app. You have two minutes. Retry with a fresh code or cancel to restart. If your administrator requires TOTP, PVMSS shows a QR code to scan with your app. You can also turn it on from your **Profile**. Setting it up gives you recovery keys, shown once: keep them safe. Lost phone: type one of them instead of the code, or contact your administrator.

If PVMSS shows a maintenance page, your administrator has blocked access for a while. Your VMs keep running. The page shows the expected end when there is one and updates when access is back.

## Finding your VMs

Once signed in, you land on the **My machines** page. It lists every virtual machine
your pool owns on the cluster you signed in to. The sidebar shows the machine
and activity counts, and the allowance meter sits under the list. Use the search box to filter by name,
VMID, or tag. To see another cluster, sign in to it.
Filters are kept in the URL, so a filtered view can be bookmarked.

## Creating a VM

1. Open **Create a VM** from the **My machines** page.
2. Pick a source: an ISO or a Proxmox template.
3. Pick a hardware profile or enter custom values; the node is chosen for
   you unless you switch to Detailed mode.
4. Give it a name and submit - the portal provisions the VM and shows
   progress in the task tray.

## Signing in to your VM

How you sign in depends on the source:

- **Template** - when the wizard shows the **Sign-in** fields, use the account
  you entered there. The password works on the console; SSH usually needs a
  key. Without these fields, or if you left them empty, the system comes with
  the sign-in your team built into the template: ask your administrator if you
  do not have it. The VM's **Overview** tab shows the SSH command once
  the machine reports its address. To change this account later, choose
  **Change login** in that tab, then restart the VM from PVMSS.
- **ISO** - you install the system yourself from the browser console and
  choose your own account during the installation.

## Moving a VM

To move a VM to another node, ask your PVMSS administrator.

For more, see the [VM creation guidelines](/docs/vm-creation-guidelines) and
the [user guide](/docs/user-guide).

## Reviewing VM size

Under the charts on the Overview tab, a running VM may show a smaller CPU or
RAM allocation to consider. The suggestion needs at least 14 days of readings
at the current size in the last 30 days. Brief CPU peaks can still occur.
Check scheduled jobs and workloads outside this period before deciding.
Opening Hardware changes nothing. Applying a new size restarts the VM.

## Email notifications

Open [your profile](/profile) and go to **Email notifications**. Enter an address
you control or leave it blank to use your Proxmox address. Choose whether to
receive quota decisions and automatic snapshot failures, then save. Settings
apply to your account on this cluster. When administrators enable email, lease
warnings and expiration notices always go to your selected address.

## Private networks

If enabled, reserve one named network for your pool under **My VMs**. There is no DHCP or internet access on it. Release it here when no VM, container or snapshot uses it.

Choose a private IPv4 /24 that does not overlap your other networks (default `10.77.0.0/24`). Select the network during creation or attach it later from the VM's **Network** tab. The extra card counts toward the VM limit. Each VM receives a separate address reservation.

For supported Linux cloud-init clones, PVMSS sets the private address before first boot. For ISO installations, other guests and later attachments, copy the address from **Network** and configure it in the guest without a gateway. Keep the default route on the main card. Detach the private card from **Network** before releasing the network. A pending configuration or snapshot can keep an address reserved.

In on-demand mode, reserving or releasing a network reloads cluster networking. Wait for confirmation. If the operation remains pending, contact an administrator before trying again.
