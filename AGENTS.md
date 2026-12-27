# PVMSS agent guide

PVMSS lets users manage Proxmox VMs. The Go API (`server/`, SQLite) and
SvelteKit SPA (`web/`, Svelte 5 runes, Bun) build separately.

For local skills, read only the matching `.agents/skills/<name>/SKILL.md`. Use `project-query` for navigation, `typescript-advanced-types` for complex TS, `tdd` for test-first work, and `golang-{security,testing,database,concurrency,observability}` for the relevant Go topic. Keep `grill-me` available for design interviews. Use `to-spec`, `to-tickets` and `implement` only on request.

## Before editing

- Use [tools/pq](tools/pq) before grep or globs. Start with `tools/pq def Foo`,
  then `tools/pq callers Foo`. Use `tree`, `api` and `file` to narrow the scope.
  Search text last with `tools/pq grep 'pattern' path`. Avoid repo-wide searches.
- Read recent relevant notes in `.agents/memory/`. Use the matching local skill,
  especially `diagnosing-bugs` for bugs and `svelte-code-writer` for Svelte files.
- Use the [glossary](CONTEXT.md). Flag conflicts and record agreed decisions there.
  See [engineering rules](CONTRIBUTING.md#engineering-rules) and [known limitations](ROADMAP.md).

## Change rules

- Write code and docs in English. Use `-` instead of em dashes.
- For user-facing changes, check [product goals](PRODUCT.md) and [design](DESIGN.md).
  Reuse [shared UI](web/src/lib/shared/ui). Admin handlers in `server/internal/httpapi/`
  must return all data their pages need.
- Update [features and workflows](docs/FEATURES.md),
  [in-app docs](server/internal/docs/seed) (EN/FR) and [UI messages](web/messages)
  (EN/FR/DE/IT) as applicable. Leave generated Paraglide files alone.
- Version strings: change `VERSION` with `make version V=X.Y.Z`, never by hand
  (see [releasing](CONTRIBUTING.md#releasing-a-version)).
- For deployment changes, check [configuration](docs/configuration.md),
  [TLS](docs/tls.md) and [upgrades](docs/upgrade.md).

## Server logging

- Use existing logging and metrics libraries. Follow [log levels](docs/observability.md#what-each-level-shows).
  Use `logctx.From(ctx)` or `FromOr` with context methods, static lowercase
  messages without trailing periods, and camelCase attributes.
- Log once. For 4xx/5xx, call `SetError` or `SetErrorMsg` and let the access log
  report it. Warn on errors handled with a 2xx. Audit rows log automatically.
- Never log secrets, bodies, headers, raw URLs or query strings. Syslog adds no fields.
- Limit metric labels to `route`, `method`, `status_class`, `cluster`, `action`,
  `result`, `status` and otelhttp conventions. Never label by VM, user or node.

## Verification

Run relevant checks from the root. See [Contributing](CONTRIBUTING.md) for
local setup and end-to-end tests, and the [Makefile](Makefile) for other targets.

- `make test` (Go on the mock Proxmox server, then web) and `make lint` (Go lint, web
  lint and type-check).
  Run `make lint` and `cd web && bun run build` sequentially. Both regenerate
  shared files and concurrent runs can produce a blank SPA.

## Local planning and notes

- For planned features use `/grill-with-docs` → `/to-spec` → `/to-tickets` →
  `/implement`. Implementation includes TDD and review. Avoid duplicate agents.
- Never commit `.dev/scratch/`. Use `.dev/scratch/<feature>/spec.md` and one
  `issues/NN-<slug>.md` per ticket starting at `01`. Put `Status:` near the top
  and append discussion under `## Comments`.
- For `/wayfinder`, track `Type:` and `Blocked by:`. Mark the first unblocked
  open ticket `claimed`, add `## Answer`, mark it `resolved` and link it in `map.md`.
- Append session notes to `.agents/memory/YYYY-MM-DD-<slug>.md` (suffix duplicates
  with `-2`, `-3`, etc.). Include What, Where, Why, Key insight, Verification
  performed and Verdict.
