# Single sign-on (OIDC)

PVMSS signs users in through the **OpenID Connect realm of the Proxmox
cluster**. It is not an OIDC client itself: Proxmox talks to the identity
provider (IdP), verifies the ID token and issues the ticket. PVMSS only relays
the authorization code. Identity, ACLs and the admin flag stay in Proxmox.

```text
browser -> /api/v1/auth/oidc/start  -> Proxmox /access/openid/auth-url -> IdP
IdP -> /api/v1/auth/oidc/callback   -> Proxmox /access/openid/login   -> PVMSS session
```

## Setup

1. **IdP**: create a confidential web client. Allowed redirect URI:
   `https://<pvmss-host>/api/v1/auth/oidc/callback` (the exact origin users
   type in their browser). Scopes `openid email profile`.
2. **Proxmox**: Datacenter > Permissions > Realms > Add > OpenID Connect.
   Issuer URL = the IdP issuer, client ID/secret from step 1, username claim
   (e.g. `preferred_username`), Autocreate on. The Proxmox nodes must reach
   the issuer URL themselves. Note the realm id (e.g. `zitadel`).
   The username claim is exact (`preferred_username`, underscore) and cannot
   be changed afterwards: delete and re-add the realm to fix it.
3. **PVMSS**: Admin > Clusters > edit the cluster > **SSO realm** = the realm
   id. Empty disables SSO for that cluster.
4. **Enable the realm**: Admin > Clusters > the cluster > **Realms**, as a local
   PVMSS administrator. A new realm is off until enabled. `/login` then shows
   "Continue with SSO" for that cluster.
5. **Grant access**: Admin > Users > Grant access, once per user.

## Who gets what

- The PVMSS user is the Proxmox user `<claim>@<realm>` (e.g. `alice@zitadel`).
- **Admin**: `Permissions.Modify` on `/`, granted in Proxmox, exactly as for
  password sign-in.
- **Pool**: the user's own ACL with the `PVMSSUser` role on a `/pool/pvmss-*`
  path. Group and inherited grants are ignored on purpose. Several matches
  keep the first by name (logged at `warn`). The service token reads `GET /access/acl`, which needs
  `Sys.Audit` on `/access` or `Pool.Allocate` on those pool paths. The documented
  `PVMSS_Service` role has both.
- **Self-service exclusion**: Root Administrator, PVEAdmin and effective
  Permissions.Modify holders cannot be granted a pool. PVEAdmin alone grants no
  portal administrator rights.

- **No automatic provisioning**: a non-admin who was never given a pool through
  **Grant access** is refused (`no_pool_access`). Pools created by earlier
  versions keep working.
- If the pool lookup itself fails (`GET /access/acl`), the SSO login is
  refused rather than treated as "no pool".
- To revoke a user, disable it in PVMSS, Proxmox or at the IdP.
- Deleting the pool in Admin > Users leaves the Proxmox user, who has no access
  until granted again. An SSO pool has no password: PVMSS shows the realm user
  and no "Reset password" (the API answers `sso_pool`).
- Disabling the realm in PVMSS ends its sessions at once and refuses pending
  sign-ins. Enabling it again restores the grants.
- A user unknown to Proxmox with Autocreate off is refused by Proxmox.
- SSO users have no PVMSS password form; the IdP owns the password.

## Behind a reverse proxy

The callback URL is built from the request: `Host`, and `X-Forwarded-Proto` /
`X-Forwarded-Host` only when `PVMSS_TRUSTED_PROXY_HOPS > 0`. A proxy that
rewrites `Host` must send `X-Forwarded-Host`, or the IdP rejects the redirect.

## Security

- The handshake cookie `pvmss_oidc` (HttpOnly, `SameSite=Lax`, 10 minutes,
  path `/api/v1/auth/oidc`) carries the cluster, Proxmox's `state`, the realm and the
  `next` path, signed with `SESSION_SECRET`. It is one-shot.
- `next` accepts only an in-app path (no scheme, `//`, backslash or `/api/`).
- Failed callbacks count toward the login failure limiter; a cancel at the
  IdP does not. Code, state and ticket are never logged.
- Failures land on `/login?oidc=error&reason=<code>`.

## Troubleshooting

`/login?oidc=error&reason=oidc_rejected` means Proxmox refused the login. It
answers a generic 401 on purpose; the reason is only in the node's log:
`journalctl -u pvedaemon | grep -i openid`.

- `Invalid audiences: <id> is not a trusted audience`: the IdP adds an
  audience beside the client ID (Zitadel adds its project ID). Trust it:
  `pveum realm modify <realm> --audiences <id>`.
- A missing-claim error: the username claim is misspelled (see step 2).
- Always signed in as the same IdP account: the IdP reuses its browser
  session. `pveum realm modify <realm> --prompt select_account` shows the
  account picker on every login.

## Limits

- Logout is local only: the IdP session stays open.
- No group-to-role mapping: admin status comes from Proxmox ACLs.
- Not yet verified on a multi-node cluster behind a load balancer: Proxmox
  may keep the `state` on the node that issued it. Point the cluster URL at
  one node if the callback fails with `oidc_rejected`.

## Dev test IdP

`ZITADEL_DOMAIN=<LAN IP> make up` starts Zitadel on
`http://<LAN IP>:8080` (console `/ui/console`, admin
`zitadel-admin@zitadel.localhost` / `Password1!`). Use the nginx dev proxy
(`https://localhost:50001`): the haproxy one rewrites `Host`. With
`make demo` the `zitadel` realm is simulated and needs no IdP.

## Realm policy and grant review

Each cluster keeps its own switches for AD, LDAP, PAM and OpenID realms. `pve`
and local PVMSS administrators always sign in. The list is read from Proxmox
when the Realms tab is opened or refreshed, never in the background. A failed
read keeps the saved settings.

A realm that disappears or changes type is disabled. Once enabled again, each
earlier grant stays suspended until a local administrator approves it in
**Review grants**, after confirming that the account belongs to the pool's
owner. There is no bulk approval. A missing account is shown as orphaned, a
failed lookup blocks approval, and neither removes pools or VMs.

Proxmox only reports a realm's name and type. A directory replaced behind the
same name and type cannot be detected: use **Require revalidation**.
