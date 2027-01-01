# How to contribute?

Thanks for your interest in this project! 🎉

If you'd like to contribute, here's how:

- have an idea or found a bug? great! please open an issue first to discuss it
- want to contribute code? let's do it, look at the [Quick contribution](#quick-contribution) section below

## Quick contribution

1. **Fork** this repository
2. **Create** a branch: `git checkout -b my-contribution`
3. **Commit** your changes: `git commit -m "Clear description"`
4. **Push** your branch: `git push origin my-contribution`
5. **Open** a Pull Request

## Types of contributions

- 🐛 Report a bug → Open an issue
- ✨ New feature → Open an issue
- 📝 Documentation → Direct PR welcome
- 🔧 Minor fixes → Direct PR welcome

## Simple guidelines

- Clear commit messages in English
- Test your code before submitting: `make test` (Go uses the mock Proxmox server - no Proxmox needed) and `make lint` (includes the web type-check)
- Touching a user-facing feature? Update [features and workflows](docs/FEATURES.md) and the in-app pages under `server/internal/docs/seed/` (EN + FR) and the UI strings in `web/messages/` (EN, FR, DE, IT)
- Follow existing code style. Read [AGENTS.md](AGENTS.md) for project rules before a non-trivial change.
- Touching logging or the SIEM sink? Update `docs/observability.md` (and the `PVMSS_SYSLOG_*` rows in the READMEs)
- Avoid the em-dash character (U+2014) in code and docs: use a spaced hyphen `-`
- Be respectful and constructive
- AI-generated code is welcome, but must be reviewed by a human before merging

## Engineering rules

Organize Go by domain and the web app by feature. Keep route files thin.
Prefer platform features and the standard library. Extract shared code when
a second caller needs it. Explain exceptions in the pull request.

### API and VM access

- Expose UI operations through the same API and permissions as automation.
  Validate input and enforce policy on the server. Load [limits](CONTEXT.md#policy-and-provisioning)
  from the API.
- Identify a VM by cluster and VMID. Keep service credentials per cluster.
  Before changing an existing VM, use [vm.Resolve](server/internal/vm/resolve.go)
  for cluster scope, the `pvmss` tag and pool ownership. Admins bypass only
  the pool check. Use the returned source node, even during migration.
- Use the inventory projection for lists and live status for transitions.
  Refresh the affected cluster after writes. Keep persistent state in SQLite
  with WAL enabled and avoid mutable global state.
- Implement cluster operations through `cluster.Client`, and answer the same
  Proxmox requests in `server/internal/pvemock` so that tests and the demo
  cover them.
- Wrap Go errors with context and use sentinel errors for expected cases.
  Show actionable errors to users and keep sensitive details out of responses.

### Svelte and UI

- Use Svelte 5 runes. Provide state classes via `createContext` and replace
  API snapshots held in `$state.raw` as a whole. Use the [shared API client](web/src/lib/shared/api/client.ts)
  and its error model.
- Prefer `load`, `$derived`, window or document events and `{@attach}` before
  reaching for `$effect`. Avoid legacy stores, slots and event directives.
- Follow the [design system](DESIGN.md) for tokens, shared controls, icons,
  accessibility and Paraglide. Announce asynchronous results in live regions.

### Review and tests

- Keep pages within 150 lines, files within 400, functions within 50 and
  nesting within four levels. Document exceptions in the pull request.
- Test Go business rules without HTTP or Proxmox and Svelte state without the
  DOM. Keep `svelte-check` free of errors and warnings. For security fixes,
  include a regression test that fails before the fix.
- Document each workflow with audience, entry, route, API calls, steps,
  states and safety nets. Check routes against the server routers.
- Deliver each user workflow end to end. Describe how to try it on
  `make demo` and cover that path in Playwright against the built app. Keep edge
  cases in unit tests.

## Development stack

Dev stacks, scratch space and local artefacts live under [`.dev/`](.dev/README.md).

- `make up` starts `pvmss-dev` behind five reverse proxies (HAProxy on
  `https://localhost:50000`, nginx `:50001`, Caddy `:50002`, Traefik `:50003`,
  Nginx Proxy Manager `https://pvmss.localhost:50004`). Configs live in
  [`.dev/proxies/`](.dev/proxies/). The stack runs mutual TLS on both hops:
  import `.dev/proxies/certs/client.p12` (password `pvmss`) and trust `ca.crt`
  once. Traefik (`:50003`) alone also accepts a browser without the client
  certificate. Details in [docs/tls.md](docs/tls.md).
- `make e2e-proxies` checks the VNC console WebSocket through each proxy
  (Playwright, mock clusters, its own database).
- `make e2e-setup` checks the first start, where creating the administrator needs
  the setup code PVMSS prints.
- `make e2e` runs the full Playwright suite in Docker against the mock
  clusters below. No browser is installed on the host; the first run downloads the
  pinned Playwright image and browser artifacts stay in Docker. The host-run
  suites are `make e2e-pve` (read-only smoke against the real Proxmox
  endpoint configured in `.env`), `make e2e-proxies`, and the
  `cd web && bun run test:e2e` fallback; those need
  `cd web && bun run test:e2e:install` once. CI does not run
  any of them, to stay fast: run `make e2e` before you ask for a review of a
  change that users can see. It includes the accessibility checks.
- `make demo` starts PVMSS on the mock clusters with a fresh database, at
  `http://127.0.0.1:50101`. It needs Go and Bun, but no Docker and no Proxmox.
  Sign in as `alice` / `pvmss-alice`, `bob` / `pvmss-bob` or `admin` /
  `pvmss-admin`. The local administrator password is `pvmss-e2e-admin`.
- `make mock` runs `server/cmd/pvemock`, two mock Proxmox clusters that answer
  over HTTP. Point PVMSS at them with
  `PROXMOX_URL=http://127.0.0.1:18006` and the API token it prints. Requests go
  through the real Proxmox client. The mock is a development tool and is not in
  the released binary or image. Its code is in `server/internal/pvemock`; its `-seed`
  option fills a PVMSS through the admin API (`server/cmd/pvemock/seed.go`). Go
  tests get a private mock cluster and the real client connected to it with
  `clustertest.New(t)`: `Writes` and `Steps` tell what PVMSS asked, `Mock.Fail`
  and `Mock.Change` prepare the case.
  When PVMSS calls a new Proxmox endpoint, add it there with the parameters,
  status codes and messages of the real API. It imitates Proxmox from its
  documentation and code, so still check changes to the client on a real one.
- `make sonar` scans `pvmss-server` and `pvmss-web` into the shared local
  SonarQube (`~/sonarqube`); results at `http://localhost:9000/projects`,
  stop it with `make -C ~/sonarqube down`.

## Releases

### Releasing a version

1. Finalize the `CHANGELOG.md` entries under the new version heading.
2. Run `make version V=X.Y.Z`. It writes `VERSION` and updates every current
   version spot: the Go `appVersion`, `web/package.json`, the Helm chart
   `version` and `appVersion`, and the image tags and "PVMSS X.Y.Z" sentence
   in the READMEs, compose, Kubernetes and docs. `make version-check` (also in
   `make lint` and CI) fails if any spot differs from `VERSION`. The spots are
   listed in `tools/version/sync.sh`; add one there if a new place states the
   version.
3. Review `git diff`: only version lines should change. Open a PR to `main`.
4. After merge, tag `vX.Y.Z` on `main`. The release workflow refuses the tag if
   `VERSION` or any version string differs from it.

Pushing a tag `vX.Y.Z` runs `.github/workflows/release.yml`. The tag must match
the version in `server/cmd/pvmss/main.go`, `web/package.json` and
`helm/Chart.yaml`, or the run stops before building. It then pushes the image
`jhmmt/pvmss:X.Y.Z` and `jhmmt/pvmss:latest`, attaches the packaged Helm chart
to the GitHub release and pushes it to `oci://ghcr.io/julienhmmt/charts/pvmss`.
The repository needs two secrets (names only): `DOCKERHUB_USERNAME` and
`DOCKERHUB_TOKEN`.

The chart is pushed only if `jhmmt/pvmss:X.Y.Z` is on Docker Hub, and a
published chart version is never replaced. To publish the chart without a tag,
run the `chart` workflow by hand from `main`.

### Development image

To test `main` before a release, run the `dev-image` workflow by hand from `main`.
It pushes `jhmmt/pvmss:dev` and replaces the previous one. It never touches
`latest` or a version tag. The image shows the version in `VERSION`, not "dev".

### Artifact Hub

Artifact Hub reads the chart from `oci://ghcr.io/julienhmmt/charts/pvmss`; the
package must be public. For the "Verified publisher" badge, create
`helm/artifacthub-repo.yml` with one line, `repositoryID: <ID shown in the
Artifact Hub control panel>`, then run the `chart` workflow. The display
metadata lives in the `annotations` of `helm/Chart.yaml`.

## Need help?

Open an issue with the `question` label or reach out to us!

## Review process

PRs are typically reviewed within 2-3 days. Please be patient and responsive to feedback. If you don't get a response within 5 days, feel free to ping us.

Thanks for contributing! 🙏
