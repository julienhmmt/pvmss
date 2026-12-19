# Local administrator roles

PVMSS delegates VM operations and audit access without editing Proxmox ACLs.
Store one role per local account. Resolve it alongside the disabled flag on
each session lookup. This avoids stale privileges in session copies. Change
the role and revoke local sessions in one SQLite transaction.

Keep ownership separate from the three assignable roles. A bootstrap owner
or active setup owner retains full access. Proxmox authorization is unchanged.

Authorize restricted roles by registered HTTP method and route pattern.
Unlisted routes are denied. A GET can open a console or export the database,
while the batch status POST only reads VM state.
