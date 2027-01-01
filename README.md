# Proxmox VM Self-Service (PVMSS)

[![Lint](https://github.com/julienhmmt/pvmss/actions/workflows/lint.yml/badge.svg?branch=main&event=push)](https://github.com/julienhmmt/pvmss/actions/workflows/lint.yml) [![CI](https://github.com/julienhmmt/pvmss/actions/workflows/ci.yml/badge.svg?branch=main&event=push)](https://github.com/julienhmmt/pvmss/actions/workflows/ci.yml)

> A lightweight, self-service portal for Proxmox VE that lets users create, operate, and troubleshoot virtual machines without exposing the Proxmox UI.

French version: [README.fr.md](README.fr.md)

<!-- markdownlint-disable MD033 -->
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-index-en-dark.webp">
  <img src="img/pvmss-v1.3.0-index-en-light.webp" alt="PVMSS landing page showing the VM overview and main features" width="900">
</picture>
<!-- markdownlint-enable MD033 -->

<!-- markdownlint-disable MD033 -->
![Quick tour of the app](img/pvmss-v1.3.0-app-tour-en.gif)

_Captured on the local demo with fictional machines and accounts._

<details>
<summary>The administrator side</summary>

![The administrator side](img/pvmss-v1.3.0-admin-tour-en.gif)

</details>

<details>
<summary>Create a VM in simple mode</summary>

![Create a VM in simple mode](img/pvmss-v1.3.0-simple-vm-en.gif)

</details>

<details>
<summary>Choose a node, storage and network in detailed mode</summary>

![Choose a node, storage and network in detailed mode](img/pvmss-v1.3.0-detailed-vm-en.gif)

</details>
<!-- markdownlint-enable MD033 -->

## Try it without Proxmox

With Git and Docker, on two simulated clusters:

```bash
git clone https://github.com/julienhmmt/pvmss && cd pvmss
docker compose -f docker-compose.demo.yml up --build
```

The first build takes a few minutes. Open <http://localhost:50101> and sign in as `alice` / `pvmss-alice`. For the administrator side, follow **Administrator sign in** and use the password `pvmss-e2e-admin`. These passwords are public: keep the demo on your own machine.

## Table of contents

1. [What it does](#what-it-does)
2. [Quick start](#quick-start)
3. [Proxmox setup](#proxmox-setup)
4. [First sign-in](#first-sign-in)
5. [VM templates and sign-in](#vm-templates-and-sign-in)
6. [Going further](#going-further)
7. [Limitations](#limitations)
8. [License](#license)

## What it does

PVMSS is a web application (Go REST API + SvelteKit SPA) that drives every VM action through the Proxmox API and keeps its own configuration in SQLite. The interface is available in English, French, German, and Italian.

**For users**

- Sign in with Proxmox credentials or SSO (the cluster's Proxmox OpenID realm, see [docs/oidc.md](docs/oidc.md)). A **dashboard** shows your allowance, fleet status and pinned machines; **My machines** lists every VM with live status, linkable filters, bulk power actions and a console in every row.
- **Create a VM** from an approved ISO or a Proxmox template, in a simple one-page mode or a detailed five-step one: hardware profiles, auto-placement, multi-NIC, UEFI/TPM, Windows-ready defaults, curated tags. On Linux templates with a cloud-init drive, choose your user name, password and SSH keys. Out of quota? Send a quota request from the same page.
- **Operate a VM**: power actions, disks, NICs, CPU/RAM, snapshots (manual and scheduled), duplication, leases, metrics, and an activity log you can export to CSV.
- **Consoles**: noVNC and serial in the browser, proxied through PVMSS.
- **Everywhere**: a command palette (Cmd/Ctrl+K), an activity page, five [color palettes](#appearance), and a keyboard-first, WCAG 2.1 AA-targeted interface.

**For administrators**

- Several Proxmox clusters, with connection tests and history, mutual TLS, and VM creation switchable on or off per cluster; an approved catalog (nodes, storages, ISOs, templates, bridges), tags, and hardware profiles that can be reordered and exported/imported as JSON across clusters.
- Cloud images: turn an image published by Debian, Ubuntu and others into an approved template, then edit or delete templates from PVMSS. One fixed-address range per bridge and VLAN.
- Self-service users (Proxmox user + pool + ACL in one step), password reset, account disabling, quotas with per-pool overrides, per-node capacity caps, and a quota request inbox.
- A dashboard with a first-run checklist and needs-attention alerts, node detail pages, an all-machines view, node-to-node migration, and a recovery assistant that adopts pools and tags left by an earlier install.
- Audit log with CSV export, database export/import, local administrator accounts, and an in-app documentation editor.
- Operations: Prometheus metrics, OpenTelemetry tracing, SIEM syslog output, and a Helm chart.

The complete, route-by-route inventory lives in [docs/FEATURES.md](docs/FEATURES.md).

<!-- markdownlint-disable MD033 -->
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-my-vms-en-dark.webp">
  <img src="img/pvmss-v1.3.0-my-vms-en-light.webp" alt="My machines with filters, allocated resources, status and power controls" width="900">
</picture>

<details>
<summary>VM creation, VM details and administration (demo data)</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-vm-create-en-dark.webp">
  <img src="img/pvmss-v1.3.0-vm-create-en-light.webp" alt="Simple mode with the Medium hardware profile selected and a summary of the new machine" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-vm-details-en-dark.webp">
  <img src="img/pvmss-v1.3.0-vm-details-en-light.webp" alt="SSH connection details, login account and performance graphs for web-01" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-admin-en-dark.webp">
  <img src="img/pvmss-v1.3.0-admin-en-light.webp" alt="Admin dashboard showing the busiest VMs and node capacity" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-cloud-images-en-dark.webp">
  <img src="img/pvmss-v1.3.0-cloud-images-en-light.webp" alt="Cloud images page with the images found on the storages and the templates built from them" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-templates-en-dark.webp">
  <img src="img/pvmss-v1.3.0-templates-en-light.webp" alt="VM templates with their size, node, catalog switch and edit action" width="900">
</picture>

</details>
<!-- markdownlint-enable MD033 -->

### Appearance

Open **Appearance** at the bottom of the sidebar or in your profile. Choose light, dark or system mode. Your browser keeps the same palette when the mode changes.

| Palette | Light mode | Dark mode |
| --- | --- | --- |
| **Braise** (default) | Warm paper and orange | Charcoal and orange |
| **Ardoise** | Blue-gray and orange | Midnight blue and orange |
| **Encre** | Lilac and violet | Graphite and lavender |
| **Boréal** | Mint and deep green | Pine and mint |
| **Obsidienne** | White and orange | Black and orange |

<!-- markdownlint-disable MD033 -->
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-palettes-en-dark.webp">
  <img src="img/pvmss-v1.3.0-palettes-en-light.webp" alt="My machines cut into five strips, one per palette: Braise, Ardoise, Encre, Boréal and Obsidienne" width="900">
</picture>

Each picture shows light mode on the left and dark mode on the right.

<table>
  <tr>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-braise-en.webp" alt="A machine page with the Braise palette"><br><b>Braise</b></td>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-ardoise-en.webp" alt="The machine list with the Ardoise palette"><br><b>Ardoise</b></td>
  </tr>
  <tr>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-encre-en.webp" alt="Creating a machine with the Encre palette"><br><b>Encre</b></td>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-boreal-en.webp" alt="The dashboard with the Boréal palette"><br><b>Boréal</b></td>
  </tr>
  <tr>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-obsidienne-en.webp" alt="Snapshots with the Obsidienne palette"><br><b>Obsidienne</b></td>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-menu-en.webp" alt="The Appearance menu and the palette choice in the profile"><br><b>Where to choose</b></td>
  </tr>
</table>
<!-- markdownlint-enable MD033 -->

## Quick start

Requirements: Docker, a Proxmox VE 9.x cluster and an API token (see [Proxmox setup](#proxmox-setup)).

1. Generate a secret, and keep a copy of it: PVMSS encrypts the Proxmox tokens with it.

   ```bash
   openssl rand -hex 32
   ```

2. Create `docker-compose.yml` and paste the secret:

   ```yaml
   services:
     pvmss:
       image: jhmmt/pvmss:1.3.0
       container_name: pvmss
       restart: unless-stopped
       ports:
         - "50000:50000"
       environment:
         SESSION_SECRET: "" # paste the generated secret
         PVMSS_COOKIE_SECURE: "false" # plain HTTP only: remove this line behind HTTPS
       volumes:
         - pvmss_data:/data

   volumes:
     pvmss_data: {}
   ```

3. Start it and browse to <http://localhost:50000>:

   ```bash
   docker compose up -d
   ```

4. Follow the setup page: enter the setup code printed by `docker logs pvmss`, create the administrator, then connect Proxmox with the API token.

To skip the setup page, set `ADMIN_PASSWORD_HASH` and the `PROXMOX_*` variables: see [docs/configuration.md](docs/configuration.md#skip-the-setup-page).

Prefer `docker run`? Pass the same variables with `-e` and mount `-v pvmss_data:/data`. On Kubernetes, use the Helm chart in [`helm/`](helm/) (`helm install pvmss oci://ghcr.io/julienhmmt/charts/pvmss -n pvmss --create-namespace -f my-values.yaml`); [`helm/values.yaml`](helm/values.yaml) documents every value.

No Docker? Each [release](https://github.com/julienhmmt/pvmss/releases) ships a static binary with a systemd unit: see [INSTALL.md](tools/dist/INSTALL.md) and [running the binary](docs/configuration.md#running-the-binary-without-docker). On Proxmox VE, [docs/lxc.md](docs/lxc.md) creates an LXC container and installs PVMSS in it with one script.

Persist the whole `/data` directory, not only `pvmss.db`: SQLite runs in WAL mode and keeps `-wal`/`-shm` files next to it. Every variable is described in [docs/configuration.md](docs/configuration.md).

## Proxmox setup

Only Proxmox VE 9.x and newer are supported. PVMSS needs a service account with an API token, and optionally a human administrator. As _root_ on a Proxmox node:

```bash
# PVMSS_Service: role, user and API token used by PVMSS itself
pveum roleadd PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Realm.AllocateUser SDN.Audit SDN.Use"

pveum useradd pvmss-svc@pve -comment "PVMSS service account" -enable 1

pveum user token add pvmss-svc@pve pvmss-service-token --privsep 0

pveum aclmod / -user pvmss-svc@pve -role PVMSS_Service -propagate 1

# PVMSSUser: role PVMSS grants each self-service user on their pool
pveum roleadd PVMSSUser -privs "VM.Allocate VM.Audit VM.Console VM.Config.Disk VM.Config.Network VM.Config.CPU VM.Config.Memory VM.Config.Options VM.Config.Cloudinit VM.Config.CDROM VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback Datastore.AllocateSpace Datastore.Audit SDN.Use"

# PVMSS_Admin: optional human administrator signing in with Proxmox credentials
pveum roleadd PVMSS_Admin -privs "Sys.Audit VM.Audit VM.PowerMgmt VM.Console VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.HWType VM.GuestAgent.Audit VM.Migrate VM.Config.CDROM VM.Config.Options VM.Config.Cloudinit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Permissions.Modify Realm.AllocateUser SDN.Audit Group.Allocate"

pveum useradd pvmss-admin1@pve -comment "PVMSS administrator <name>" -password "strong_password" -enable 1

pveum aclmod / -user pvmss-admin1@pve -role PVMSS_Admin -propagate 1
```

Enter the token name (`pvmss-svc@pve!pvmss-service-token`) and its secret in the setup page. The same commands, with explanations, are in the in-app page `/docs/proxmox-permissions`. If the cluster runs other workloads, use [tools/pve/permissions.py](tools/pve/permissions.py) to limit the service account to some storages, networks and VMs.

## First sign-in

On `/login`, either:

- turn on the **Local administrator** toggle and sign in with the administrator created during setup (or as `admin` if you set `ADMIN_PASSWORD_HASH`). This account works even when no cluster is reachable, and can delegate [local roles](docs/configuration.md#local-administrator-roles);
- or sign in with a Proxmox account holding `Permissions.Modify` on `/` (the `Administrator` or `PVMSS_Admin` role; the built-in `PVEAdmin` role lacks it), realm `pve` or `pam`.

Then, from the Admin area: approve nodes, storages, ISOs, templates and bridges, create hardware profiles, and create your first self-service user. Password recovery and account rules: [docs/configuration.md](docs/configuration.md).

## VM templates and sign-in

When a Linux template has a cloud-init drive, users choose their own user name, password and SSH keys at creation. PVMSS writes them through the Proxmox API: nothing to install on the nodes. Otherwise a clone keeps exactly what its template carries (see [cloud-init](docs/upgrade.md#cloud-init-and-vm-access)). The quickest way to get such a template is **Admin > Cloud images > Create a template**, from a cloud image published by Debian, Ubuntu and others (see [cloud images](#cloud-images)). To prepare one yourself:

1. Install `cloud-init` in the image and add a **Cloud-Init** drive in Proxmox. For Windows, or as a fallback, set the account in the **Cloud-Init** tab or bake it into the image.
2. Install and enable `qemu-guest-agent`, so VMs report their address.
3. Convert it (`qm template <vmid>`) and approve it in **Admin > VM templates**.

ISO installs are unaffected: users create their own account during installation, from the browser console.

### Cloud images

In Proxmox, add **Import** to the content of a file-based storage such as `local` (Datacenter > Storage). An image already on that storage needs no other right. To let PVMSS have a node download one, give the service account two more privileges, which allow writing ISO images, container templates and disk images to the storages, and make the nodes fetch any address:

```bash
pveum role modify PVMSS_Service --append 1 -privs "Datastore.AllocateTemplate Sys.AccessNetwork"
```

## Going further

| Topic                                                        | Where                                          |
| ------------------------------------------------------------ | ---------------------------------------------- |
| All environment variables, admin accounts, password recovery | [docs/configuration.md](docs/configuration.md) |
| Logs, JSON and SIEM syslog, Prometheus metrics, tracing      | [docs/observability.md](docs/observability.md) |
| HTTPS, mutual TLS, reverse proxies, VM console WebSockets    | [docs/tls.md](docs/tls.md)                     |
| Every feature, route by route                                | [docs/FEATURES.md](docs/FEATURES.md)           |
| SSO through a Proxmox OpenID realm                           | [docs/oidc.md](docs/oidc.md)                   |
| Development stack, tests, contributing                       | [CONTRIBUTING.md](CONTRIBUTING.md)             |

**PVMSS 1.3.0** supports one replica. Breaking changes to
`/api/v1/*` or the [documented environment variables](docs/configuration.md)
require a new major version. Before an upgrade, back up the SQLite database.
See the [upgrade guide](docs/upgrade.md) and the [changelog](CHANGELOG.md).

**Behind a reverse proxy**: the VM consoles are WebSockets. Each hop must forward the WebSocket upgrade and keep idle connections open for a whole console session. A black console or a `1006` error means the WebSocket never reached PVMSS; recipes for HAProxy, nginx, Caddy, Traefik and Kubernetes are in [docs/tls.md](docs/tls.md).

## Limitations

- Only Proxmox VE 9.x and newer are supported.
- No HA-managed VMs, no cross-cluster migration; SDN and firewall rules stay in Proxmox.
- SSO goes through a Proxmox OpenID realm set per cluster (see [docs/oidc.md](docs/oidc.md)); logout is local only.

Feedback and contributions are welcome through issues or pull requests. Next versions: <https://github.com/julienhmmt/pvmss/projects?query=is%3Aopen>.

## License

PVMSS by Julien HOMMET is licensed under **GNU AGPL v3**. See <https://www.gnu.org/licenses/agpl-3.0.en.html>.
