# Roadmap and known limitations

PVMSS 1.x supports one replica. See the [changelog](CHANGELOG.md) for release
history and the [upgrade guide](docs/upgrade.md) for database compatibility.

## Open work

- **Clones and PVMSS restarts.** Closing the browser no longer interrupts a
  clone, but stopping PVMSS does: the VM is kept without its remaining settings
  and marked `interrupted` in the `vm_creations` table. An interrupted template
  clone has no `pvmss` tag, so its owner cannot see it. An interrupted copy can
  keep the fixed address of its source. Resume these clones at startup, with
  steps that can be retried safely. A cloud-init password is not stored, so a VM
  waiting for one has to stay stopped with a warning.
- **SSO behind a load balancer.** Test whether the callback must reach the
  Proxmox node that issued the OIDC state. Document any routing requirements
  in the [SSO guide](docs/oidc.md).

- **Email notifications.** Events go to one webhook only. Email comes next,
  over SMTP. A user's address will be the one on the Proxmox account, replaceable
  in the PVMSS profile. Users will be able to turn off every email except lease
  warnings.
- **Lease notifications.** No event exists yet for a lease about to expire or
  expired. Queue them with `store.EnqueueNotification` once the lease warning
  and grace period are in place.

## Before running multiple replicas

- Coordinate first-login pool creation and ACL grants across processes.
  The mutex in `server/internal/pools/sso.go` protects only one process.
- Share VM name reservations through SQLite. Today the in-memory map in
  `server/internal/policy/reserve.go` can hold a name for up to 15 minutes
  after an external rename or deletion. Inventory refresh could release it sooner.

## Accepted limitations

These are deliberate rulings, documented so they are not reopened accidentally.

- **`Identity.IsAdmin` is a login-time snapshot.** It is read from Proxmox once
  at login and stored in the session. A user whose admin rights are revoked
  keeps them until the session ends - at most `auth.MaxSessionAge` (24h; the
  idle TTL is 8h). Re-checking live would need broader service-token rights on
  a timer, and 8h is short enough.
- **The SSH connection card shows agent-reported info only - no probe.** It
  does not test sshd liveness. A TCP probe would trust guest-reported addresses
  (SSRF risk); a guest-agent probe is intrusive. The card presents the reported
  address and user without claiming liveness.
- **OIDC logout is local only.** The IdP session stays open, as documented in
  `docs/oidc.md`. Proxmox owns the SSO session semantics.
- **Pool password reset recreates the Proxmox user.** PVE refuses
  `PUT /access/password` to API tokens, so `SetUserPassword` deletes and
  recreates the pool user and re-grants the ACL (`cluster/proxmox_pools.go`,
  `pools/reset.go`). The managed pool user carries no settings worth preserving.
- **Template clones keep secondary volumes where the template has them.** A
  template disk such as `efidisk0` on unapproved storage stays there; PVMSS only
  places the boot disk on approved storage. Operators are expected to keep
  templates on approved storage (`vm/create_template.go`).
- **Template disk fallback is count-only when discovery is down.** The catalog
  stores how many disks a template has, not their per-bus distribution or total
  bytes. Clone-time validation uses the live layout when discovery works. If
  discovery is down, bus-slot validation deliberately becomes over-strict,
  while server size checks and wizard GB hints omit secondary-disk bytes. Add
  persistent layout columns if that fallback becomes too coarse.
