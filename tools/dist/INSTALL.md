# Installing PVMSS from the release tarball

This kit runs the PVMSS binary under systemd, without Docker. It needs Linux
on amd64 or arm64 with systemd and a Proxmox VE 9.x cluster with an API token.
The full setup is in the project README (Proxmox setup) and in
`docs/configuration.md`.

Replace `1.3.0` with your version and `amd64` with your architecture below.

## 1. Check the download (optional, recommended)

```bash
sha256sum -c SHA256SUMS
```

## 2. Install the files

```bash
sudo mkdir -p /opt/pvmss
sudo tar --no-same-owner -xzf pvmss-1.3.0-linux-amd64.tar.gz -C /opt/pvmss
sudo useradd --system --home-dir /var/lib/pvmss --no-create-home --shell /usr/sbin/nologin pvmss
sudo install -d -m 0750 -o root -g pvmss /etc/pvmss
sudo install -m 0640 -o root -g pvmss /opt/pvmss/pvmss.env.example /etc/pvmss/pvmss.env
sudo install -m 0644 /opt/pvmss/pvmss.service /etc/systemd/system/pvmss.service
```

## 3. Edit the configuration

```bash
sudoedit /etc/pvmss/pvmss.env
```

- Set `SESSION_SECRET` to the output of `openssl rand -base64 48`. It is the only
  required setting. Keep a copy: it also encrypts the Proxmox tokens.
- Optional: `ADMIN_PASSWORD_HASH` and the three `PROXMOX_*` variables replace the
  setup page. Keep the bcrypt hash in single quotes. systemd does not expand `$`,
  so do not double it.

Keep the file mode at 0640. It holds the session secret.

## 4. Start the service

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now pvmss
sudo systemctl status pvmss
sudo journalctl -u pvmss -f
```

The unit listens on `127.0.0.1:50000` by default. To reach it from another
host, put a TLS reverse proxy in front (see `docs/tls.md`) or set
`PVMSS_HOST` in `pvmss.env`.

## 5. First sign-in

Sessions use Secure cookies, so sign-in needs HTTPS. Terminate TLS in a
reverse proxy, or enable the native listener with `PVMSS_TLS_*` (see
`docs/tls.md`). For a local plain-HTTP test only, set
`PVMSS_COOKIE_SECURE=false` and restart. Then open PVMSS and
follow the setup page: enter the setup code, create the administrator and
connect Proxmox. The code is in the service output:

```bash
sudo journalctl -u pvmss | grep "setup code" | tail -1
```

## 6. Upgrade

The database migrates itself at startup. Back it up first.

```bash
sudo systemctl stop pvmss
sudo cp -a /var/lib/pvmss /root/pvmss-backup-$(date +%F)
sudo rm -rf /opt/pvmss/web/build
sudo tar --no-same-owner -xzf pvmss-NEW-linux-amd64.tar.gz -C /opt/pvmss
sudo diff /opt/pvmss/pvmss.env.example /etc/pvmss/pvmss.env
sudo install -m 0644 /opt/pvmss/pvmss.service /etc/systemd/system/pvmss.service
sudo systemctl daemon-reload
sudo systemctl start pvmss
```

Read the `diff` output for new variables, and add them to `pvmss.env`. Before
rolling back to an older release, read the rollback warning in
`docs/upgrade.md`.

## More

- Every variable: `docs/configuration.md`
- TLS and reverse proxies: `docs/tls.md`
- Upgrades and recovery: `docs/upgrade.md`
- LXC container install on Proxmox VE: `docs/lxc.md`
