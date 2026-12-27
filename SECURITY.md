# Security policy

## Reporting a vulnerability

Please do not open a public issue. Use
[private vulnerability reporting](https://github.com/julienhmmt/pvmss/security/advisories/new)
on GitHub.

Include the PVMSS version, how it is deployed, the steps to reproduce and what an
attacker gains. Remove tokens, passwords and host names from logs.

PVMSS is maintained by one person: reports are handled on a best-effort basis.

## Supported versions

Fixes go into the latest release. Upgrade to it before reporting.

## Scope

PVMSS holds a Proxmox API token and enforces ownership and quotas on every
request. Of particular interest:

- reaching a VM, console or pool that belongs to another user;
- bypassing quotas, the approved catalog or an administrator role;
- reading secrets (API token, session secret, passwords).

No formal penetration test has been run so far.

The demo (`docker-compose.demo.yml`, `make demo`) and the mock server use public
passwords on purpose and are not in scope.
