# Development environment

Everything a developer needs to run PVMSS locally lives here, so the root of
the repository only shows production code, build and release files, and docs.

## What lives here

| Path | Tracked | What it is |
|------|---------|------------|
| `docker-compose.dev.yml` | yes | Dev stack: `pvmss-dev`, test IdP (Zitadel), SIEM receiver, Jaeger, five reverse proxies |
| `docker-compose.e2e.yml` | yes | Docker end-to-end suite (`make e2e`) |
| `demo.sh` | yes | PVMSS on the mock Proxmox clusters (`make demo`), also the server of the Playwright suite |
| `proxies/` | yes | Reverse proxy configs, `gen-cert.sh`, `npm-setup.sh`, and `proxies/certs/` (generated PKI, ignored) |
| `victorialogs/` | yes | `gen-cert.sh` for the SIEM receiver, and `victorialogs/tls/` (generated PKI, ignored) |
| `scratch/`, `tmp/`, `bin/` | no | Scratch notes, temporary files, local binaries |
| `sonar/`, `sonar-projects/`, `golint.txt`, `coverage.out`, `*.log` | no | Analysis output and local SonarQube state |

The ignored entries are listed in [`.dev/.gitignore`](.gitignore). Never commit
keys, `.env` files or scratch output. `make sonar` writes its coverage and lint
reports to `.dev/sonar/` and reads the scanner settings from `.dev/sonar-projects/`.

## Start the dev stack

Run these from the repository root. Compose keeps the root as its project
directory, so `.env`, the build context and the volume names stay the same.

1. `make up`: builds and starts `pvmss-dev` and the test IdP, at https://localhost:50000
2. `make dev`: the same stack, plus Vite at http://localhost:5173
3. `make up-siem` or `make up-perf`: adds the SIEM receiver or Jaeger
4. `make down` stops everything; `make logs` follows the containers
5. `make e2e` runs the Docker e2e suite; `make e2e-proxies` checks each proxy
6. `make demo` starts PVMSS on two mock clusters at http://127.0.0.1:50101, without Docker

## One-time migration for an existing checkout

Run this in your main checkout after `git pull` on `main`. It only moves local
files, and it never overwrites: if a target already exists, the source is kept.

```bash
cd /path/to/pvmss
mkdir -p .dev/bin
for pair in .scratch:.dev/scratch tmp:.dev/tmp .sonar:.dev/sonar sonar-projects:.dev/sonar-projects golint.txt:.dev/golint.txt pvmss:.dev/bin/pvmss dev/proxies/certs:.dev/proxies/certs dev/victorialogs/tls:.dev/victorialogs/tls; do
  src=${pair%%:*}; dst=${pair#*:}
  [ -e "$src" ] || continue
  if [ -e "$dst" ]; then echo "kept $src: $dst already exists"; else mv "$src" "$dst"; fi
done
rmdir dev/proxies dev/victorialogs dev 2>/dev/null || true
```

`rmdir` only removes empty folders. Once the migration is done you can delete
the legacy `dev/`, `.scratch/`, `tmp/`, `.sonar/`, `sonar-projects/`,
`golint.txt` and `/pvmss` lines in the root `.gitignore`.
