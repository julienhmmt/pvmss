# Running PVMSS in an LXC container on Proxmox VE

[tools/lxc/pvmss-lxc.sh](../tools/lxc/pvmss-lxc.sh) creates an unprivileged
Debian 13 container on a Proxmox VE node, installs the PVMSS release tarball in
it and starts the `pvmss` service. Run it on the node as root. It does not need
Docker inside the container.

## Before you run it

- A Proxmox VE node with root shell access, `pct`, `pveam` and `pvesh`.
- Python 3 with `python3-bcrypt` on the node. If missing, run `apt install python3-bcrypt`.
- Outbound HTTPS from the node to `github.com` (release files) and to the
  Debian template mirror (`pveam`).
- A storage for container disks (`pvesm status`, often `local-lvm` or `local-zfs`)
  and a storage that accepts container templates (often `local`).
- A Proxmox API token for PVMSS. Create it as in the
  [Proxmox setup](../README.md#proxmox-setup) section of the README.
- A bridge with DHCP, usually `vmbr0`.

The container gets 512 MB of RAM and a 4 GB root disk by default. Nesting is
off, and the container runs unprivileged.

## Run it

Read the script before you run it as root. Then, on the node:

```bash
# 1. Print the plan without changing anything (no token needed)
bash pvmss-lxc.sh --dry-run --token-name 'pvmss@pve!pvmss' --pve-url https://192.0.2.10:8006/api2/json

# 2. Create the container. Enter the token secret and choose a unique PVMSS admin password when prompted.
bash pvmss-lxc.sh --storage local-zfs --bridge vmbr0
```

Get the script from the release you want, for example
`https://raw.githubusercontent.com/julienhmmt/pvmss/v1.2.0/tools/lxc/pvmss-lxc.sh`.
Until that tag exists, use the `main` branch copy:
`https://raw.githubusercontent.com/julienhmmt/pvmss/main/tools/lxc/pvmss-lxc.sh`.

The script stops at the first error. It refuses to run if the container id
already exists, so a second run never touches the first container.

### Options

| Option | Default | Meaning |
| --- | --- | --- |
| `--ctid ID` | next free id (`pvesh get /cluster/nextid`) | Container id, 100 or more |
| `--hostname NAME` | `pvmss` | Letters, digits and dashes |
| `--storage NAME` | `local-lvm` | Storage for the root disk |
| `--template-storage NAME` | `local` | Storage for the Debian template |
| `--bridge NAME` | `vmbr0` | Bridge for `eth0` (DHCP) |
| `--memory MB` | `512` | RAM |
| `--disk GB` | `4` | Root disk size |
| `--version TAG` | latest release | For example `v1.2.0` |
| `--pve-url URL` | asked | Proxmox API URL that PVMSS uses |
| `--token-name NAME` | asked | API token id, `user@realm!name` |
| `--token-file FILE` | silent prompt | First line of FILE is the token secret |
| `--admin-password-file FILE` | silent prompt with confirmation | First line of FILE is the local `admin` password |
| `--port PORT` | `50000` | Port PVMSS listens on inside the container |
| `--dry-run` | off | Print the commands, change nothing |

For unattended installs, supply both `--token-file` and `--admin-password-file`.
Use separate root-only files (mode 0600). Choose a unique password of at
least 8 characters and at most 72 UTF-8 bytes. There is no default password. Command-line
arguments are visible to other users in `ps`, so the script never takes the
secret as an argument.

## What the script does

1. Checks the arguments and the node tools, then picks the container id.
2. Finds the newest Debian 13 standard template for the node's architecture
   and downloads it if the template storage does not have it.
3. Downloads the release tarball and `SHA256SUMS` for that architecture from
   GitHub and checks the checksum. A mismatch stops the run before anything is
   created.
4. Creates the container (unprivileged, nesting off, start on boot) and starts it.
5. Pushes the tarball into the container and extracts it to `/opt/pvmss`.
   Creates the `pvmss` system user, installs `pvmss.service`.
6. Writes `/etc/pvmss/pvmss.env` with mode 0640, owner `root:pvmss`. The file
   holds the API token, the bcrypt `ADMIN_PASSWORD_HASH` and a new `SESSION_SECRET` from `openssl rand -base64 48`.
   The host copy is created with mode 0600 and deleted when the script exits.
7. Enables and starts `pvmss.service`, then prints the URL.

## After the install

The URL is `http://<container-ip>:50000`. PVMSS serves plain HTTP, and its
session cookies are Secure by default, so a browser will not sign in over
plain HTTP. Choose one:

- Put a TLS reverse proxy in front of PVMSS (see [TLS](tls.md)). This is the
  recommended setup.
- For a local test on a trusted network only, set `PVMSS_COOKIE_SECURE=false`
  in the container's `/etc/pvmss/pvmss.env`, then restart the service.

Once HTTPS is ready, open `/admin/login`, select **PVMSS administrator account**
and sign in as `admin` with the password you chose. This works even if the
cluster is unreachable. The installer registers a cluster, so anonymous
`/setup` cannot create the owner.

For older containers or a forgotten password, set or replace
`ADMIN_PASSWORD_HASH` in `/etc/pvmss/pvmss.env` with a fresh bcrypt hash
and restart `pvmss`. See [configuration](configuration.md) for rotation.

Useful commands, run on the node:

```bash
pct exec 150 -- systemctl status pvmss
pct exec 150 -- journalctl -u pvmss -f
pct enter 150        # root shell inside the container
```

Replace `150` with your container id. The container has no root password by
default. Use `pct enter` from the node, or set one with `pct exec 150 -- passwd`.

Edit the configuration with `pct enter 150`, change `/etc/pvmss/pvmss.env`, then
run `systemctl restart pvmss`. The full variable list is in
[configuration](configuration.md).

## Upgrade inside the container

The database is upgraded at startup, so back it up first. Run these on the
node, and replace `150` and the tarball name:

```bash
pct exec 150 -- systemctl stop pvmss
pct exec 150 -- sh -c 'cp -a /var/lib/pvmss /root/pvmss-backup-$(date +%F)'
pct push 150 pvmss-1.2.0-linux-amd64.tar.gz /root/pvmss-1.2.0-linux-amd64.tar.gz
pct exec 150 -- rm -rf /opt/pvmss/web/build
pct exec 150 -- tar --no-same-owner -xzf /root/pvmss-1.2.0-linux-amd64.tar.gz -C /opt/pvmss
pct exec 150 -- install -m 0644 /opt/pvmss/pvmss.service /etc/systemd/system/pvmss.service
pct exec 150 -- systemctl daemon-reload
pct exec 150 -- systemctl start pvmss
pct exec 150 -- rm -f /root/pvmss-1.2.0-linux-amd64.tar.gz
```

Compare `/opt/pvmss/pvmss.env.example` with `/etc/pvmss/pvmss.env` for new
variables, and read the upgrade notes in [upgrade](upgrade.md) first.

Replace `amd64` with `arm64` on an ARM node. Keep the backup until the new
version has run cleanly.

## Installing by hand

If you do not want the script, do the same steps yourself:

1. `pct create` an unprivileged Debian 13 container with nesting off, 512 MB
   RAM and a 4 GB root disk, on a bridge with DHCP.
2. `pct start` it, then `pct push` the release tarball into it.
3. Follow [INSTALL.md](../tools/dist/INSTALL.md), which ships in the tarball.
   It covers the user, `/etc/pvmss/pvmss.env` (mode 0640) and the systemd unit.

## Other options

Proxmox VE 9.1 and later may be able to create a container directly from an
OCI image. The PVMSS image is `jhmmt/pvmss`. Check your PVE version and its
documentation before you use this route. This project has not tested it, and the
LXC script above is the tested path.

A ready-made rootfs template with PVMSS preinstalled is not available yet.
