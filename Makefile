# Makefile for PVMSS. Run `make` to list the targets.

.DEFAULT_GOAL := help

# Project directory stays the repo root: .env, build context and volume names do not change.
COMPOSE_DEV := docker compose --project-directory . -f .dev/docker-compose.dev.yml --profile oidc
# Every profile, so that down and reset leave no container behind.
COMPOSE_ALL := $(COMPOSE_DEV) --profile siem --profile perf
COMPOSE_E2E := docker compose --project-directory . -f .dev/docker-compose.e2e.yml
PROXIES     := proxy-haproxy proxy-nginx proxy-caddy proxy-traefik proxy-npm

# golangci-lint pinned outside go.mod: 'go run @version' builds it with the
# local toolchain (a prebuilt binary cannot read Go 1.27 export data).
# >= v2.15.0 required: x/tools v0.52.0 minimum to decode Go 1.27 export data.
# Keep in sync with .github/workflows/lint.yml.
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

GO_TEST_FLAGS ?=
PVMSS_TAG     ?= latest
SONAR_HOME    ?= $(HOME)/sonarqube

.PHONY: help mock demo up up-siem up-perf dev down logs reset test lint fmt \
        e2e e2e-setup e2e-proxies e2e-pve image dist update sonar version version-check

# The web check and builds regenerate shared files, so never run in parallel.
.NOTPARALLEL:

help: ## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

# --- Dev environment ---

up: ## Build and start the dev stack and test IdP (https://localhost:50000)
	$(COMPOSE_DEV) up -d --build

up-siem: ## up + VictoriaLogs SIEM (TLS syslog 6514, UI http://127.0.0.1:9428/select/vmui)
	PVMSS_SYSLOG_ADDR=victorialogs:6514 PVMSS_SYSLOG_TLS_CA_FILE=/syslog-tls/ca.crt $(COMPOSE_DEV) --profile siem up -d --build

up-perf: ## up + Jaeger (http://127.0.0.1:16686), metrics and pprof (http://127.0.0.1:9464)
	PVMSS_METRICS_PORT=9464 PVMSS_PPROF=true OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4318 $(COMPOSE_DEV) --profile perf up -d --build

dev: up ## Live web dev: dev stack (mTLS) + Vite on http://localhost:5173
	@for i in $$(seq 1 30); do \
		[ -f .dev/proxies/certs/proxy-client.crt ] && exit 0; \
		sleep 1; \
	done; \
	echo "Dev certs not found under .dev/proxies/certs"; exit 1
	cd web && bun install --frozen-lockfile
	cd web && VITE_BACKEND_URL=https://localhost:50000 VITE_BACKEND_TLS_DIR=../.dev/proxies/certs bun run dev

down: ## Stop and remove the dev containers
	$(COMPOSE_ALL) down --remove-orphans

logs: ## Follow the dev container logs
	$(COMPOSE_DEV) logs -f

reset: down ## Delete the database (dev volume and local pvmss.db*), then start again
	docker volume rm $$(docker volume ls -q -f name='pvmss_dev_data$$') 2>/dev/null || true
	rm -f pvmss.db pvmss.db-shm pvmss.db-wal
	@$(MAKE) up

# --- Quality ---

test: ## Run the Go and web unit tests
	cd server && go test $(GO_TEST_FLAGS) -race -timeout=5m ./...
	cd web && bun run test
	tools/dist/test-package.sh
	tools/lxc/test-dry-run.sh
	tools/version/test-sync.sh
	python3 -B tools/sdn/test_audit_snat.py
	python3 -B tools/pve/test_permissions.py

lint: ## Lint Go and web, then type-check the web and check the version strings
	tools/version/sync.sh --check
	cd server && $(GOLANGCI_LINT) run -v --timeout=5m ./...
	cd web && bun run lint
	cd web && bun run check

fmt: ## Format Go code and auto-fix web lint problems
	cd server && $(GOLANGCI_LINT) fmt ./...
	cd web && bun run lint:fix

# --- End-to-end ---

mock: ## Mock Proxmox clusters on http://127.0.0.1:18006 and :18007 (no Proxmox needed)
	cd server && go run ./cmd/pvemock

demo: ## PVMSS on the mock clusters, fresh database, http://127.0.0.1:50101
	cd web && bun install --frozen-lockfile && bun run build
	.dev/demo.sh

e2e: ## Full e2e suite in Docker against the mock clusters
	@mkdir -p .dev/tmp/e2e-docker/test-results .dev/tmp/e2e-docker/playwright-report
	@$(COMPOSE_E2E) up --build --force-recreate --abort-on-container-exit --exit-code-from playwright; \
	status=$$?; \
	$(COMPOSE_E2E) down --volumes --remove-orphans >/dev/null; \
	exit $$status

e2e-setup: ## First start: the administrator needs the printed setup code
	mkdir -p .dev/tmp/bin && go build -C server -o ../.dev/tmp/bin/ ./cmd/pvmss
	cd web && bun install --frozen-lockfile && bun run build && bunx playwright test -c playwright.setup.config.ts

e2e-proxies: ## VNC console through each dev reverse proxy (mock clusters, Playwright)
	$(COMPOSE_DEV) -f .dev/proxies/docker-compose.mock.yml up -d --build --wait pvmss-dev pvemock $(PROXIES)
	.dev/proxies/npm-setup.sh
	# Always put pvmss-dev back on the .env config (real cluster, real DB) afterwards.
	(cd web && bunx playwright test -c playwright.proxies.config.ts); \
		status=$$?; $(COMPOSE_DEV) -f .dev/proxies/docker-compose.mock.yml rm -sf pvemock; $(COMPOSE_DEV) up -d pvmss-dev; exit $$status

e2e-pve: ## Read-only e2e smoke test against the real Proxmox host from .env
	cd web && bun install --frozen-lockfile && bun run build && bunx playwright test -c playwright.pve.config.ts

# --- Maintenance ---

image: ## Build and push the multi-arch image by hand (PVMSS_TAG=v1.2.3); releases do it in CI
	docker buildx inspect pvmss-builder >/dev/null 2>&1 || docker buildx create --name pvmss-builder --driver docker-container
	docker buildx build --builder pvmss-builder --platform linux/amd64,linux/arm64 -t jhmmt/pvmss:$(PVMSS_TAG) --push .

dist: ## Build the release tarball for this host (ARCH=arm64 for another arch; output in dist/)
	tools/dist/package.sh $(if $(ARCH),--arch $(ARCH))

update: ## Update the Go version, Go modules (patch) and Bun dependencies
	cd server && go get go@latest && go get -u=patch ./... && go mod tidy
	cd web && bun update

version: ## Set the version everywhere (make version V=1.2.0)
	tools/version/sync.sh --set "$(V)"

version-check: ## Fail if a version string differs from VERSION
	tools/version/sync.sh --check

sonar: ## Coverage, ESLint and SonarQube scan (stop it: make -C ~/sonarqube down)
	GO_TEST_FLAGS="$(GO_TEST_FLAGS)" SERVER_DIR=server tools/sonar-coverage.sh
	tools/sonar-frontend-lint.sh
	$(SONAR_HOME)/scan.sh
