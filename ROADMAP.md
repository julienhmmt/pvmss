# Roadmap

PVMSS 1.0.0 is in preparation. The last published tag is `0.3.0`.

## History

### v0.1 - v0.3.0 (2025-10-13 to 2025-12-07): the original stack

First commit `3296f56d` ("pvmss 0.1"), 2025-10-13. Seven tags across the
original `backend/` + `frontend/` codebase:

| Tag     | Date       | Shape                                                                                                                                                                                                   |
| ------- | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0.1`   | 2025-10-13 | initial release                                                                                                                                                                                         |
| `0.1.1` | 2025-10-17 | first post-install fixes                                                                                                                                                                                |
| `0.1.2` | 2025-10-19 | VM detail page redesign                                                                                                                                                                                 |
| `0.1.3` | 2025-10-23 | node name shown next to VMBR name, plus fixes                                                                                                                                                           |
| `0.2`   | 2025-11-11 | 139 commits: VM resource editing, TPM/UEFI support, auto-start on create, cluster detection, app-info page, consolidation of the Proxmox API client (`resty_*.go` files merged into their domain files) |
| `0.2.1` | 2025-11-22 | 32 commits, mostly dependency updates                                                                                                                                                                   |
| `0.3.0` | 2025-12-07 | 78 commits since `0.2.1`                                                                                                                                                                                |

### Continued v0.3 development (2025-12-07 to 2026-07-21): 361 commits

The original stack kept growing for over seven months after the `0.3.0` tag,
before the rewrite branched off. Breakdown by commit type in that window:
68 `feat`, 67 `chore`, 54 `refactor`, 23 `docs`, 11 `fix`, 5 `test`. Notable
work in this period: server-side pagination/sorting/facets on the search
page, admin bulk VM actions and owner VM clone, a multi-cluster read-only
foundation, documentation UX (TOC, search, reading time), network card
management UI, and the removal of the legacy Telmate Proxmox client in favor
of a resty-based one.

### The v0.4 rewrite (2026-08-01 to 2026-08-12): 108 commits, 12 days

The `v0.4` branch forked from main on 2026-07-21 (commit `5216ebb0`). The
rewrite itself - the Go REST API (`server/`) and the SvelteKit SPA (`web/`)
replacing `backend/` + `frontend/` - was built in 108 commits over twelve
days, 2026-08-01 to 2026-08-12. In parallel, only 2 more commits landed on
the old stack before the cutover.

### T16 cutover (2026-08-12): the legacy tree deleted

Commit `a7a26f7a` ("cutover v0.4 -> main (T16) - delete legacy
backend/frontend"), 2026-08-12, removed `backend/` and `frontend/` on the
`v0.4` branch. From this point on, `server/` + `web/` is the only codebase;
`main` has since been updated and now carries this tree end to end.

### Post-cutover hardening (2026-08-12 to 2026-09-27): 472 commits

Since the cutover: the em-dash ban enforced across the whole tree, the
SonarQube quality gate cleared for both `server` and `web` projects, the
`graphify` / code-review-graph tooling removed in favor of `tools/pq` (a
stateless ripgrep-based locator, no index to go stale), personal API tokens
removed (schema V37, 2026-10-01), OIDC stubs deleted (2026-10-04), and a run of
cloud-init work ending with the removal of SSH publishing (2026-09-28): admins
paste a per-template command on each node, and PVMSS never writes on the nodes. Then the
"calm workspace" UI pass: admin dashboard with node alerts, node capacity
page, node and pool detail pages, page widths normalized, and lint/CodeQL
findings cleaned up.

## Current state

The Go API, SvelteKit portal and Helm chart target 1.0.0. The v0.4
development series had no release tag. Version 1.0 starts with a fresh
SQLite schema and supports one replica. See [the changelog](CHANGELOG.md)
and [installation guide](docs/upgrade.md).

## Now / next

- Complete the remaining quality checks and fresh-install smoke tests
  before publishing the image, chart or GitHub release.
- Keep multi-replica support out of 1.0. See [technical debt](TECH_DEBT.md).

## How this file gets updated

Re-derive the history section from git, not from prose memory:

```bash
git tag --sort=creatordate
git log <tagA>..<tagB> --oneline | wc -l
git log --format='%ad' --date=short <tagA>..<tagB> | tail -1   # earliest date in range
```

Update after a tagged release or another cutover-scale event, not on every
commit.

## Related

`TECH_DEBT.md` · `AGENTS.md` · `docs/FEATURES.md`
