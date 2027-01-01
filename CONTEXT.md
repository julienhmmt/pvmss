# PVMSS glossary

Use these terms in code, tests and documentation. See [product goals](PRODUCT.md)
for the audience and [features and workflows](docs/FEATURES.md) for user actions.

## Identity and access

- **Realm** is the Proxmox authentication backend after `@`. The sign-in picker lists the cluster's password realms. A typed `user@realm` is forwarded to Proxmox and overrides it. Only the `pve` realm supports the generated `pvmss-` short-name shortcut.
- **Realm policy** records which realms are available and enabled on one cluster. A disappearance or type change advances the realm's review generation so older grants can be identified for individual review.
- **Assigned pool** is a managed pool recorded for one identity. Password sign-in needs it, except for Proxmox administrators; a Proxmox ACL alone is not enough.
- **Linked account** is an existing Proxmox identity (any realm) that an administrator granted a personal managed pool. PVMSS never sets or resets its password, and never deletes it.
- **TOTP challenge** is a pending password login. Proxmox verifies the time-based one-time password. PVMSS holds the challenge ticket for up to two minutes and issues a single-use ID per attempt.
- **TOTP enrollment** adds the factor to a Proxmox account from PVMSS with that person's password. **TOTP reset** removes all their second factors with a Proxmox administrator's credentials.
- **Recovery key** is one of ten single-use Proxmox codes that replace a TOTP code. PVMSS shows them once and never stores them. A new set cancels the old one.
- **Require TOTP** blocks password-only sessions on a cluster, including for Proxmox administrators, until they enroll. It needs TLS certificate verification. Local administrators and OIDC use independent paths.
- **OIDC realm** is the cluster's browser [SSO](docs/oidc.md) realm. Proxmox verifies the identity. Ordinary users need **Grant access** first.
- **Handshake state** is the signed, single-use `pvmss_oidc` cookie binding the callback to a cluster, Proxmox state, return path and expiry.
- **Provider** records the source of session credentials (`pve`, `local` or `bootstrap`). A realm belongs to Proxmox.
- **Proxmox administrator** has `Permissions.Modify` on `/` at sign-in. The built-in `PVEAdmin` role alone lacks it. The session keeps this decision.
- **Self-service exclusion** blocks VM creation, cloning and automatic pool grants for local administrators, root Administrator or PVEAdmin assignments (including groups), and effective root Permissions.Modify. It grants no portal privileges.

- **Local administrator** signs in against SQLite. The [local role](docs/configuration.md#local-administrator-roles) grants administrator, operator or auditor permissions. Ownership is separate.
- **Bootstrap administrator (owner)** is the environment-defined `admin`. Rotate `ADMIN_PASSWORD_HASH` and restart to change its password. It cannot be locked and does not count toward the local account limit. Without that hash, the setup account is owner. Only the owner manages local accounts.

## Clusters and inventory

- **Setup mode** serves a reduced set of routes when a live installation has no cluster or seed credentials. Registering the first cluster enables the full portal without a restart.
- **PVMSS user** is a managed VM pool `pvmss-<name>` plus its `pvmss-<name>@pve` login. The UI says "user", not "pool"; code, routes and `/admin/pools` keep `pool`.
- **Adoption** rebuilds local records for orphan pools and tags from a live cluster. Loose tagged VMs are informational. [Recovery](docs/FEATURES.md#adopt-leftovers-from-a-previous-install) leaves Proxmox tags unchanged.
- **Cluster id** (`clusters.name`) identifies a connection in URLs, settings and audit history. Use `^[a-z0-9-]+$`. The seeded id is `default`. Renaming moves history and breaks old links.
- **Cluster display label** (`clusters.display_name`) is the editable UI name. It falls back to the id. A connection test fills only an empty label.
- **Cluster TLS trust** controls verification of the Proxmox API. Pinned fingerprints replace CA and hostname checks. A client certificate authenticates PVMSS separately. See [cluster TLS](docs/FEATURES.md#configure-cluster-tls).
- **Projection** is the SQLite inventory snapshot for lists and bulk reads. Incremental refreshes can miss configuration-only edits until a full refresh. Writes trigger a full cluster refresh.
- **Live status** reads one VM's power state, lock and uptime directly from Proxmox. Use it for transitions, retries and idempotence checks.
- **Convergence** is bounded polling until live status confirms or corrects the optimistic state shown after an action.

## Policy and provisioning

- **Gabarit** caps CPU, memory and disk size per VM.
- **Quota** caps VM count, total vCPUs and configured RAM per pool within one cluster. Each dimension can inherit or override its cluster default. Unlimited is -1 for VM count and 0 for CPU and RAM.
- **Node capacity** limits aggregate VM resources on one node. Use "limits" only when the distinction between these three policies is irrelevant.
- **VMID range** bounds allocation within a cluster. Use the lowest free ID in range, or Proxmox's next free ID when both bounds are zero. Exhaustion returns 409 `vmid_range_exhausted`.
- **Shared storage** is a datastore Proxmox marks shared. Approve it once per cluster for all nodes that see it.
- **Node readiness** requires approved storage, a bridge and an ISO or template on the node. The dashboard and creation form use `catalog.NodeReadiness`. An offline node can still meet these catalog requirements.
- **Profile description** is an optional escaped Markdown note of up to 500 characters on the size picker. It changes neither the profile label nor the requested resources.
- **Lease** is a VM's expiry date, given at creation or duplication when the cluster has a lease length. The owner extends it. Its **stage** (`active`, `soon`, `last_day`, `expired`, `grace`) comes from `vm.LeaseStatusOf`, for every page and notification.
- **Grace period (délai de grâce)** is the time between the stop of an expired VM and its deletion. It counts from the stop, and an extension ends it.
- **Disk bus** is the controller family (`virtio`, `scsi`, `sata` or `ide`). It determines drivers and [slot limits](docs/FEATURES.md#installation-choices).
- **Disk slot** is a numbered attachment point such as `scsi0`. Extra disks take the next free slot on their bus. Reserve `ide2` for CD-ROM and `ide3` for cloud-init.
- **Boot disk** is the first disk in the creation layout. ISO installs place it at slot zero. Clones retain the template's boot bus. Extra disks never replace it.

## VM operations

- **UPID** identifies an asynchronous Proxmox operation. Interactive power actions follow live status instead of waiting on the UPID.
- **Task (tâche)** is an operation tracked by UPID. It runs until `ok` or `error`. Proxmox warnings count as success with details. If polling stops, report that tracking ended without claiming failure.
- **Proxmox lock (verrou)** blocks competing operations on a VM independently of power state. Snapshot retries are bounded. Persistent locks require operator review.
- **Migration** moves a managed VM between nodes in one cluster, live or offline. Local disks travel with it. Proxmox acceptance triggers the `vm.migrate` audit event.
- **Migration preflight** checks live state, locks, local resources and approved online targets. Capacity warnings are advisory. The server repeats the check at [dispatch](docs/FEATURES.md#migrate-a-vm-to-another-node).
- **Rollback** stops the VM, restores snapshot disks and restarts it. Explain this interruption before confirmation. Without saved RAM the guest boots afresh.
- **Snapshot with RAM state (vmstate)** lets rollback resume execution at the captured point. It requires a running VM, a VM that can be snapshotted and one storage that accepts RAM state. Explain why the option is unavailable.
- **Snapshot capability** is Proxmox's own answer (`GET .../feature?feature=snapshot`) on whether every volume of a VM, EFI and TPM included, can be snapshotted. Local storage rules only name the disk at fault, or decide when Proxmox does not answer.

## Announcements and maintenance

- **Announcement** is an admin-authored banner in plain text, with an optional start and end. It is shown to signed-in users, and on public pages when chosen.
- **Maintenance mode** is the state while an enabled announcement that blocks access is within its dates. The server refuses everyone without an administrator, operator or auditor role. It covers the whole instance.
- **Lease hold** keeps expired leases from being acted on (no stop, no deletion) during a maintenance and for 24 hours after it ends. It is not the grace period.

## Diagnostics

- **Request ID (requestId)** identifies one HTTP request in `X-Request-Id` and [request logs](docs/observability.md#reading-the-logs). A trace ID identifies an OpenTelemetry trace.
- **Outgoing notification** is one event queued in SQLite and sent to the administrator's [webhook](docs/configuration.md#outgoing-webhook) or by [SMTP](docs/configuration.md#outgoing-email). The header bell is separate: it shows notices inside PVMSS to pool users.
- **Audit mirror** is the single `event=audit` log record emitted per SQLite audit row. The table remains authoritative for activity and retention.
