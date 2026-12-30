# Configuration

Environment variables only, validated at startup by
`server/internal/config/load.go` (fails fast).

For 1.3.0, use one replica. The server creates the SQLite database on first
start and upgrades that of an earlier 1.x release. Before an upgrade, back it up
and read the [upgrade guide](upgrade.md).

**Required:** `SESSION_SECRET`, 32+ bytes, for example from
`openssl rand -hex 32`. Keep a copy: it also encrypts the Proxmox tokens in the
database. Outside the Docker image, `PVMSS_DB_PATH` is required too.

Everything else has a default. The first visit opens the setup page (`/setup`),
which creates the administrator and connects the first cluster. It asks for the
setup code that PVMSS prints at startup, so that only someone who can read the
server output can create the administrator:

```bash
docker logs pvmss
```

The code changes at each restart. PVMSS prints it to stderr whatever `LOG_LEVEL`
and `LOG_OUTPUT` are, and never sends it to the syslog sink. There is no code once
an administrator or a cluster exists.

### Skip the setup page

- `ADMIN_PASSWORD_HASH` creates the local `admin` account.
- `PROXMOX_URL`, `PROXMOX_API_TOKEN_NAME` and `PROXMOX_API_TOKEN_VALUE` create the
  `default` cluster, on first boot only. Set all three or none: a partial set
  stops startup. Afterwards, manage clusters in the admin pages. Renaming a cluster
  id rewrites every row keyed by it, audit history included, and old `?cluster=`
  links stop working.

`PVMSS_CLUSTER_SOURCE` is required by 1.1.0 and older only. Later versions
accept `proxmox` and refuse any other value: the built-in demo cluster is gone.
To try PVMSS without Proxmox, run `make demo` from a clone of the repository.

### Optional variables

| Variable                                      | Default                                                                                          |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| `PVMSS_PORT`                                  | `50000`                                                                                          |
| `PVMSS_DB_PATH`                               | none (image sets `/data/pvmss.db`); SQLite file path                                             |
| `LOG_LEVEL`                                   | `info`; or `debug`, `warn`, `error` - **lowercase only**                                         |
| `LOG_FORMAT`                                  | `json`; or `console`, easier to read in a terminal                                               |
| `LOG_OUTPUT`                                  | `stdout`; or `stderr`, or a file path                                                            |
| `PVMSS_HOST`                                  | `127.0.0.1` (image sets `0.0.0.0`)                                                               |
| `PVMSS_WEB_DIR`                               | relative to the executable                                                                       |
| `ADMIN_PASSWORD_HASH`                         | empty; if set, must be `$2...`; the example hash from the shipped examples is refused at startup |
| `PVMSS_COOKIE_SECURE`                         | `true`                                                                                           |
| `PVMSS_INVENTORY_REFRESH_INTERVAL`            | `30s`                                                                                            |
| `PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL` | `5s`                                                                                             |
| `PVMSS_INVENTORY_REFRESH_TIMEOUT`             | `25s`                                                                                            |
| `PVMSS_MAX_LIST_PAGE_SIZE`                    | `100`                                                                                            |
| `PVMSS_MAX_LOCAL_ADMINS`                      | `5` (range 1-50; excludes the owner)                                                   |
| `PVMSS_DB_RESET_ON_INCOMPATIBLE`              | `false` (dev compose: `true`; old DB is renamed, never deleted)                                  |
| `PVMSS_TRUSTED_PROXY_HOPS`                    | `0`                                                                                              |
| `PVMSS_RATE_LIMIT_MAX`                        | `0` (built-in ceilings; positive raises them, used by local e2e)                                 |
| `PVMSS_MAINTENANCE_DISABLED`                  | `false`; `true` lets users in during a maintenance ([way out](#leave-maintenance-mode-without-an-administrator)) |
| `PVMSS_METRICS_PORT`                          | empty (off); a port != `PVMSS_PORT` enables `GET /metrics`                                       |
| `PVMSS_PPROF`                                 | `false`; `true` adds `/debug/pprof/*` to the metrics listener (needs `PVMSS_METRICS_PORT`)       |
| `PVMSS_TLS_CERT_FILE` / `PVMSS_TLS_KEY_FILE`  | empty (plain HTTP); both set = HTTPS listener                                                    |
| `PVMSS_TLS_CLIENT_CA_FILE`                    | empty; set = mutual TLS (advised, `docs/tls.md`)                                                 |
| `PVMSS_TLS_CLIENT_AUTH`                       | `require` (or `optional`); needs the client CA                                                   |
| `PVMSS_SYSLOG_ADDR`                           | `host:port` of the SIEM receiver (RFC 5425 TLS). Empty: off.                                     |
| `PVMSS_SYSLOG_TLS_CA_FILE`                    | PEM CA for the receiver certificate; empty uses system roots.                                    |
| `PVMSS_SYSLOG_TLS_CERT_FILE`                  | Client cert for mutual TLS; needs `PVMSS_SYSLOG_TLS_KEY_FILE`.                                   |
| `PVMSS_SYSLOG_TLS_KEY_FILE`                   | Client key for mutual TLS; needs `PVMSS_SYSLOG_TLS_CERT_FILE`.                                   |

Tracing/OTLP use the standard `OTEL_*` variables read by the SDK (see
`docs/observability.md`). Setting a trace endpoint also turns on browser
telemetry: `POST /api/v1/traces` proxies the SPA's page-view spans to the
collector and `GET /api/v1/public/version` advertises it to the client, so an
unset endpoint means the browser sends nothing. `LOG_LEVEL` is only the
startup level; admins can change it at runtime (Admin > Settings).

**VM creation permissions.** Give the cluster service token effective
`Sys.Audit` on `/access`, propagated to `/access/groups`. PVMSS reads
[effective permissions](https://github.com/proxmox/pve-access-control/blob/master/src/PVE/API2/AccessControl.pm)
for the signed-in user at the root, checks [role assignments](https://github.com/proxmox/pve-access-control/blob/master/src/PVE/API2/ACL.pm)
and reads [group membership](https://github.com/proxmox/pve-access-control/blob/master/src/PVE/API2/User.pm)
when a group holds an administrative role. Verify these reads before rollout.
If verification fails, creation and cloning return HTTP 503. First-time SSO
pool provisioning also requires a successful check.

The [LXC installer](lxc.md) sets `ADMIN_PASSWORD_HASH` from the password chosen during installation.

**Administrator sign-in.** There are two paths. A Proxmox user is an
administrator when their ACL grants `Permissions.Modify` on `/` (the
`Administrator` or `PVMSS_Admin` role; the built-in `PVEAdmin` role lacks
it); the admin page offers **Company directory** next to the local account once a directory realm is open, and a Proxmox OpenID realm signs in through SSO (`docs/oidc.md`). PVMSS local administrators are independent of any
cluster. `ADMIN_PASSWORD_HASH` seeds the immutable bootstrap owner (`admin`,
provider `bootstrap`); DB-backed accounts (`local_accounts`, capped by
`PVMSS_MAX_LOCAL_ADMINS`) are created and managed by that owner under Admin >
Settings > Accounts. When no `ADMIN_PASSWORD_HASH` exists, the account created
through `/setup` (`created_by = 'setup'`) is the owner instead. `/setup` creates
it with the setup code, and only while no cluster is registered. With a cluster (including
one seeded from `PROXMOX_*`), sign in as a Proxmox administrator first, or set
`ADMIN_PASSWORD_HASH` and restart. Only the owner can manage local accounts.
See [local roles](#local-administrator-roles) for delegated access. Local passwords are 8+ characters and at most 72
bytes (bcrypt); five consecutive failures lock an account for 15 minutes.
The bootstrap admin is never locked: five failures from one client IP refuse
that IP (429) for 15 minutes. Resetting, disabling or deleting an account revokes its sessions.

### Local administrator roles

Roles apply to PVMSS local accounts across all clusters. Proxmox and SSO
administrators keep their existing permissions. Only the owner can manage
accounts or reveal configuration secrets.

| Role | Access | Limits |
| --- | --- | --- |
| `admin` | Full administration, including VM deletion | Account management requires ownership. Self-service VM creation requires a pool user |
| `operator` | Existing VMs, power, consoles, hardware, snapshots, migration, template details and edits, and quota decisions | No VM creation, cloning, deletion, template approval or deletion, direct policy edits or platform settings |
| `auditor` | VM inventory, administrative records and audit CSV export | No resource changes, template details, console, configuration reveal or database export |

An operator can remove disks and roll back snapshots. Quota approvals can
override a pending request, including granting unlimited capacity (`-1`).
Treat audit CSV files as sensitive because they identify users and actions.

Under **Admin > Settings > Accounts**, choose a role when creating a local
account. Administrator is the default. To change it later, select the role
in the account row, review the permissions and choose **Save**. The account
must sign in again on every device. The owner cannot delegate ownership.

Operators land on **All machines**. They can search across clusters, use
the console for support, migrate an existing VM from its action menu and
handle quota requests. Auditors land on the dashboard and see read-only
administration pages. Settings opens the audit log and its CSV export.
The sidebar, command palette and direct links follow the same permissions.

The owner can include `"role":"auditor"` or `"role":"operator"` in
`POST /api/v1/admin/accounts`. Omitting the role creates a full `admin`.
Specify a restricted role at creation to avoid granting temporary full access.

To change an existing account, send `PUT /api/v1/admin/accounts/{id}/role`
with `{"role":"auditor"}`, the owner session and its CSRF token. A change
returns 204, records `admin.accounts.role` and revokes the target's local
sessions. Sending the current role again leaves sessions intact. The login
response and `GET /api/v1/auth/me` include the local role.

**Lost local administrator password.** The owner resets DB accounts from
Admin > Settings > Accounts (this also lifts a lock and revokes that
account's sessions). The bootstrap `admin` is rotated by replacing
`ADMIN_PASSWORD_HASH` with a fresh bcrypt hash and restarting. If the
setup-created owner (the only owner while `ADMIN_PASSWORD_HASH` is unset)
loses access, set `ADMIN_PASSWORD_HASH` and restart: `admin` takes ownership
back and can reset or recreate the locked-out account. Generate a hash with
`htpasswd -bnBC 10 "" "StrongPassword" | tr -d ':\n'` (escape every `$` as
`$$` in Compose).

### Leave maintenance mode without an administrator

Administrators are never blocked by
[maintenance mode](FEATURES.md#announcements-and-maintenance-mode). If none can
sign in, for example after a lost password:

1. Set `PVMSS_MAINTENANCE_DISABLED=true` and restart. Users can sign in again
   and startup logs a warning.
2. Restore an administrator, for example with `ADMIN_PASSWORD_HASH` (above).
3. Turn the maintenance off in **Admin > Announcements**.
4. Remove the variable and restart. Until then no maintenance blocks users.

Lease deletions and automatic snapshots stay paused until step 3: the variable
does not resume actions that cannot be undone.

**Inventory refresh.** `PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL` sets
the cooldown between manual refreshes for each cluster, including clusters
added through setup or the admin portal while the server is running.
The default is five seconds. Background refreshes run on their own schedule.

**Cluster changes.** Renaming a cluster preserves disabled users and dismissed
recovery items. When you reuse a removed cluster ID, review the connection
settings, OpenID realm and VM creation switch before granting access. The old
TLS settings and realm are cleared, and VM creation defaults to enabled.

**Container timezone.** `TZ` (default `UTC`) sets the timezone of log and
audit timestamps.

No longer read (startup warns for the SSH ones): `PVMSS_OFFLINE`, `PVMSS_ENV`,
`JWT_SECRET`, `PROXMOX_VERIFY_SSL`, `LOG_FILE_PATH`, `PVMSS_SSH_KEY_FILE`,
`PVMSS_SSH_USER`, `PVMSS_SSH_PORT`.

## Outgoing email

In **Admin > Settings > Notifications**, enter the SMTP host, port, sender and
an administrator mailbox or distribution list. Save and send a test before
enabling delivery. The test only goes to the saved administrator address.

- Port 465 uses implicit TLS. Other ports require STARTTLS. Use a certificate
  trusted by the server and valid for the configured host. TLS 1.2 or newer is required.
- Leave both credentials blank for a trusted relay or use SMTP AUTH PLAIN over TLS.
  PVMSS encrypts the password. Re-enter it when changing the host, port or login.
  Clear the username and password to remove authentication.
- Allow private addresses only for an internal relay. The same address restrictions
  as for webhooks apply when connecting.
- Administrators receive new quota requests and cluster outages. Decisions go to
  the requester. Lease warnings, expirations and automatic snapshot failures go
  to the managed pool account (SSO owner or `<pool>@pve`). At delivery time PVMSS uses
  the address saved in **Profile > Email notifications** or reads the Proxmox
  address if the field is empty. Missing addresses fail without forwarding to anyone else.
- Users can disable quota decisions and snapshot failure emails independently.
  Lease warnings and expirations remain enabled. Preferences apply on every
  attempt, including retries, and never affect webhooks or the administrator mailbox.
- Messages are in English. Use a restricted mailbox because quota messages can
  include user comments. Email is off by default. Each channel has its own queue
  entries and up to five attempts. Turning off email drops pending emails only.

## Outgoing webhook

PVMSS can send events to up to **10 webhooks**, each with its own name, format,
URL, secret and events. None is set up by default, and an upgrade sends nothing. Set it up under **Admin > Settings > Notifications**; there is
no environment variable. Only full administrators can see or change it.

| Event | Sent when |
| --- | --- |
| `quota_request.created` | A user asks for a higher quota |
| `quota_request.decided` | An administrator approves or denies the request |
| `snapshot.failed` | A due automatic snapshot could not be taken. Sent once per missed snapshot, not on each retry. A cluster outage sends `cluster.unreachable` instead |
| `cluster.unreachable` | A cluster has not answered for about two minutes. Sent once per outage |
| `lease.expiring` | A VM lease has reached the cluster's first warning, or its last day. Sent once per lease date |
| `lease.expired` | PVMSS stopped or deleted a VM because its lease expired. Sent once per lease date, not again when the grace period ends |

**Lease events** come from the lease check, which runs at startup and then once
a day, so they can arrive up to a day late. `lease.expiring` can be missed when
the first warning is off and the check cannot run on the last day. A cluster
that does not answer is skipped until the next check. Like the check itself, they
wait during a maintenance and for 24 hours after it. Extending a lease sets a new
date, which is reported again. Selecting an event also reports, at the next check,
the leases already in that state.

Each webhook receives the events selected for it, with its own queue and retries. Email is configured separately.
Messages contain user names, pool and VM names, and the reasons and comments
people typed. Choose a channel only administrators can read.

**Formats.** `JSON` is for your own service. `Slack`, `Microsoft Teams` and
`Discord` post a readable message in English. For Teams, create the URL with the
Workflows template that posts to a channel when a webhook request is received.

**JSON body.** Fields that do not apply are left out. `-1` means unlimited.

```json
{
  "id": "5f0c6a0e8d5b4c7f9a1e2d3c4b5a6978",
  "event": "quota_request.decided",
  "createdAt": "2027-01-04T09:30:00Z",
  "data": {
    "cluster": "default",
    "pool": "pvmss-alice",
    "user": "pvmss-alice@pve",
    "requestId": 12,
    "currentQuota": 3,
    "requestedQuota": 5,
    "grantedQuota": 5,
    "status": "approved",
    "reason": "Two more lab machines",
    "decidedBy": "admin"
  }
}
```

`snapshot.failed` adds `vmid`, `vmName` and `failure` (`cap_reached`,
`create_failed` or `cluster_unavailable`). `cluster.unreachable` adds `since`.
`lease.expiring` adds `vmid`, `vmName` and `expiresAt`. `lease.expired` adds the
same fields and `action`: `stopped`, with `deletesAt` for the end of the grace
period, or `deleted` when there is no grace period or the stop was not reported.
Dates are in UTC.

**Signature.** The JSON format needs a signing secret of 16 to 256 characters.
It is optional for chat tools, which do not check it. Each signed request has:

| Header | Value |
| --- | --- |
| `X-PVMSS-Signature` | `t=<unix seconds>,v1=<hex>`, the HMAC-SHA256 of `<t>.<raw body>` with the secret |
| `X-PVMSS-Event` | The event name, or `test` for the test button |
| `X-PVMSS-Delivery` | The notification id, the same on every retry |

To verify a request, compute the HMAC over the raw body, compare it in constant
time, and refuse a `t` older than a few minutes.

**Delivery.** Notifications are stored in SQLite and sent in the background, so a
slow receiver never delays a user. An attempt lasts at most 8 seconds. After a
network error, a 408, a 429 or a 5xx answer, PVMSS tries again after 1 minute,
5 minutes, 30 minutes and 2 hours, then gives up. Any other answer, redirects
included, is final. The settings page lists the latest 10 notifications, and
PVMSS deletes them after 30 days.

A notification being sent when PVMSS crashes is marked failed and not sent
again, because it may have arrived. A receiver can still see the same
notification twice if it handled a request but answered too late: ignore a
`X-PVMSS-Delivery` you already processed.

**Allowed destinations.** The URL must use `https`. PVMSS checks the address it
connects to after DNS resolution, follows no redirect and ignores proxy
variables. Loopback, link-local and cloud metadata addresses are always refused.
Private networks (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`,
`100.64.0.0/10`, `fc00::/7`) and `http` need the **Allow private network
addresses** option. With `http`, the URL and the message travel unencrypted.

**Secrets.** The URL often contains a token, so it is encrypted at rest like the
signing secret and the cluster tokens, with a key derived from `SESSION_SECRET`.
The API returns only the host. After changing `SESSION_SECRET`, enter both again.
A database import does not restore them.

## Running the binary without Docker

Each release publishes `pvmss-<version>-linux-<arch>.tar.gz` (amd64 and arm64)
with `SHA256SUMS`. The tarball holds the static binary, the SPA build in
`web/build/`, an env template, a systemd unit and [INSTALL.md](../tools/dist/INSTALL.md).
Follow INSTALL.md for the steps. On Proxmox VE, [docs/lxc.md](lxc.md) builds an
LXC container with one script.

Points that differ from the Docker image:

- **Config is environment variables only.** The binary reads no config file and
  no `.env` file. With systemd, put the variables in `/etc/pvmss/pvmss.env` and
  point `EnvironmentFile=` at it.
- **systemd does not expand `$`.** An `EnvironmentFile` takes values literally,
  so write `ADMIN_PASSWORD_HASH='$2y$12$...'` with single quotes and no `$$`.
  Docker Compose and `docker run --env-file` need `$$` for a literal `$`.
- **The SPA is not embedded.** Set `PVMSS_WEB_DIR` to the `web/build` directory.
  The unit sets `PVMSS_WEB_DIR=/opt/pvmss/web/build`. Without it, startup fails
  with "web build directory not found".
- **Default bind address is `127.0.0.1`.** Set `PVMSS_HOST=0.0.0.0` only behind
  a TLS reverse proxy or with `PVMSS_TLS_*` set (see [TLS](tls.md)).
- **Persistence.** Keep `PVMSS_DB_PATH` on a directory the service user owns.
  The unit uses `/var/lib/pvmss/pvmss.db`. Back up the whole directory, including
  the `-wal` and `-shm` files, and stop the service first.

To build the tarball from a checkout, run `make dist` (or
`make dist ARCH=arm64`). Output goes to `dist/`.

## Kubernetes without the Helm chart

Set `enableServiceLinks: false` in the pod, as
[`deployment-pvmss.yaml`](../deployment-pvmss.yaml) does, or set `PVMSS_PORT`.
Otherwise, with a Service named `pvmss`, Kubernetes sets `PVMSS_PORT` to
`tcp://<address>:50000` and PVMSS refuses to start.

## Bridge access

Infrastructure > Bridges lists Linux bridges, Open vSwitch bridges and SDN VNets visible to the service on each node. Approve each network separately per node. A VNet alias appears as its comment.

Grant `SDN.Use` on `/sdn/zones/<zone>/<vnet>` for each permitted VNet, or on `/sdn` for all networks. Keep local bridge access on `/sdn/zones/localnetwork`. Reading SDN metadata also requires `SDN.Audit`. Discovery and approval do not create networks or grant Proxmox privileges.

Only approve a VNet for an imposed isolation VLAN if it is VLAN-aware. Otherwise leave the NIC untagged and use VLAN 0 for IP ranges. Proxmox rejects tags on such VNets. Clones retain the source NICs and their tags.

## Prepared private networks

Enable a dedicated single-node Simple zone in **Infrastructure > Bridges** after checking the [preparation requirements](FEATURES.md#prepared-private-networks). PVMSS stores the zone, pool claims and VM addresses in SQLite. The pool's RFC 1918 /24 is used for guest addressing only. Leave the Proxmox VNet without a subnet, DHCP or a gateway.

Grant the service account `SDN.Audit` for the whole dedicated zone and `SDN.Use` for its VNets. PVMSS reads the running zone list and matches the exact name. On PVE 9.3.1 the individual zone endpoint requires `SDN.Allocate` even for GET. Prepared mode does not need this privilege.

### Check repeated SDN NAT rules

On PVE 9.3.1 with libpve-network-perl 1.6.16, the Simple zone plugin writes a pair of IPv4 hooks per SNAT subnet in `/etc/network/interfaces.d/sdn`. Each post-up appends a SNAT rule and inserts a conntrack zone rule. The corresponding post-down removes one copy. An SDN reload can run post-up again without the matching removal, including for unrelated zones. Reserving or attaching an already prepared VNet does not reload SDN.

Run the read-only check from a checkout against the node. It needs Python 3 and permission to read the generated file and both iptables tables.

```sh
ssh root@NODE 'python3 -B -' < tools/sdn/audit_snat.py
```

The check compares exact argument sequences for the generated IPv4 SNAT and conntrack hooks with `iptables-save`. It reports counts only. Exit 0 means matching counts, 1 means a difference or execution failure, and 2 means no supported hooks. Inspect errors and rule ordering before drawing conclusions. IPv6, MASQUERADE, native nftables rules and alternate command formats are outside its scope.

In a test with three subnets, one reload raised each of three distinct SNAT rules from one to two copies. The identical conntrack rule went from three copies to six. **Keep the three expected copies** while each subnet still has an independent post-down. Collapsing them to one could break other subnets when one goes down.

- Prefer preparing the whole batch in one maintenance window. Check pending changes, take a protected backup of the rules and compare counts before and after the reload.
- If there is a surplus, review exact matches, counters, ownership and ordering. During a maintenance window, remove only confirmed surplus entries by position from the end of each chain, checking positions again after every change. Preserve the first effective SNAT rule and the expected conntrack count. Check outbound connectivity and rerun the audit. Do not flush tables or edit the generated file.
- A durable fix belongs in the SDN generator or reload lifecycle. An existence check (`iptables -C`) before appending can prevent repeated per-subnet SNAT rules. Shared conntrack rules need coordinated creation and removal across subnets. Test repeated reloads and removal of one subnet while the others remain active before enabling on-demand provisioning.

## On-demand private networks

Prepared mode is the default. Keep it on production clusters until a supported fix has been validated for every affected node, including upgrades, IPv6, reboot and partial failures. On demand is an opt-in for tested single-node installations. Each reservation and release applies SDN across the cluster. An apply can interrupt running guests.

1. Meet the prepared mode requirements above. The dedicated Simple zone can start empty. Leave existing VNets and their aliases alone. Keep direct access restricted to administrators and the service account.
2. Verify repeated applies during maintenance. Compare SNAT and conntrack counts, ordering and outbound connectivity before and after each apply. PVMSS cannot inspect or install a host fix. The confirmation records an operator decision. The IPv4 audit alone cannot certify a fix.
3. In addition to audit and use permissions, the service token needs `SDN.Allocate` on `/sdn` including the target zone, host network and task visibility (`Sys.Audit`) and access to all guests and snapshots. This grants broad write access. Protect the token, database and encryption key.
4. Release existing claims, disable reservations and choose **On demand** in **Infrastructure > Bridges**. Confirm the host checks. Avoid simultaneous host network maintenance. The SDN lock cannot prevent concurrent edits to the node interfaces.

PVMSS journals one operation per cluster, checks host changes before locking and again before apply, and requests a lock that rejects pending SDN changes. It checks guest references and the VNet ownership alias before deletion. It checks the global task, node networking reload and live state before publishing. Previously generated identifiers stay retired.

### Interrupted operations

A staging failure can trigger SDN rollback under the original clean lock. An uncertain result blocks further reservations and attachments. Inspect the displayed VNet, host diff, SDN changes and both tasks in Proxmox. Wait for running tasks to finish. Verify guest connectivity and rules. Use the recovery control in **Infrastructure > Bridges** to reconcile the live state without another apply. If staging survived a crash, resolve only the identified PVMSS change in Proxmox before checking again. Never force a lock or discard unrelated work. If ownership or task results remain uncertain, keep the operation blocked and investigate before restoring a database.
