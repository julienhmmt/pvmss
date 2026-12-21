#!/usr/bin/env bash
# Builds one release tarball: the pvmss binary, the SPA build and the install
# kit (env template, systemd unit, INSTALL.md, LICENCE). Writes SHA256SUMS
# next to it. Used by `make dist` and by the release workflow.
#
# Usage: tools/dist/package.sh [--arch amd64|arm64] [--version X.Y.Z] [--out DIR]
#
# Test hook: PVMSS_DIST_SKIP_BUILD=1 packages PVMSS_DIST_BINARY and
# PVMSS_DIST_WEB_DIR instead of building them (see test-package.sh).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
KIT="$ROOT/tools/dist"
ARCH=""
VERSION=""
OUT_DIR="$ROOT/dist"

die() {
	echo "error: $*" >&2
	exit 1
}

usage() {
	sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'
}

host_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) echo amd64 ;;
	aarch64 | arm64) echo arm64 ;;
	*) die "unsupported host architecture: $(uname -m); pass --arch" ;;
	esac
}

app_version() {
	sed -n 's/^[[:space:]]*appVersion = "\(.*\)"$/\1/p' "$ROOT/server/cmd/pvmss/main.go"
}

sha256_line() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1"
	else
		shasum -a 256 "$1"
	fi
}

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--arch) ARCH="${2:?--arch needs a value}"; shift 2 ;;
		--version) VERSION="${2:?--version needs a value}"; shift 2 ;;
		--out) OUT_DIR="${2:?--out needs a value}"; shift 2 ;;
		-h | --help) usage; exit 0 ;;
		*) die "unknown argument: $1 (see --help)" ;;
		esac
	done
	[ -n "$ARCH" ] || ARCH="$(host_arch)"
	[ -n "$VERSION" ] || VERSION="$(app_version)"
	case "$ARCH" in amd64 | arm64) ;; *) die "--arch must be amd64 or arm64" ;; esac
	case "$VERSION" in
	[0-9]*.[0-9]*.[0-9]*) ;;
	*) die "version '$VERSION' is not X.Y.Z" ;;
	esac
}

# Sets BIN and WEB to the inputs to package, building them unless the test hook is set.
build_inputs() {
	if [ -n "${PVMSS_DIST_SKIP_BUILD:-}" ]; then
		BIN="${PVMSS_DIST_BINARY:?PVMSS_DIST_BINARY is required with PVMSS_DIST_SKIP_BUILD}"
		WEB="${PVMSS_DIST_WEB_DIR:?PVMSS_DIST_WEB_DIR is required with PVMSS_DIST_SKIP_BUILD}"
		return
	fi
	BIN="$STAGE/pvmss"
	WEB="$ROOT/web/build"
	(
		cd "$ROOT/server"
		CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build \
			-trimpath -ldflags='-w -s' -tags netgo -o "$BIN" ./cmd/pvmss
	)
	(
		cd "$ROOT/web"
		bun install --frozen-lockfile
		bun run build
	)
}

stage_kit() {
	local pkg="$STAGE/pkg"
	mkdir -p "$pkg/web"
	install -m 0755 "$BIN" "$pkg/pvmss"
	[ -f "$WEB/index.html" ] || die "web build not found at $WEB (run 'cd web && bun run build')"
	cp -R "$WEB" "$pkg/web/build"
	install -m 0644 "$KIT/pvmss.env.example" "$pkg/pvmss.env.example"
	install -m 0644 "$KIT/pvmss.service" "$pkg/pvmss.service"
	install -m 0644 "$KIT/INSTALL.md" "$pkg/INSTALL.md"
	install -m 0644 "$ROOT/LICENCE" "$pkg/LICENCE"
}

# Every file a user needs; the tarball is refused if one is missing.
REQUIRED_ENTRIES=(
	pvmss
	web/build/index.html
	pvmss.env.example
	pvmss.service
	INSTALL.md
	LICENCE
)

write_archive() {
	local pkg="$STAGE/pkg"
	TARBALL="pvmss-${VERSION}-linux-${ARCH}.tar.gz"
	# Root-owned entries: the build user's uid must not end up on the target.
	local owner_flags
	if [[ "$(tar --version 2>/dev/null)" == *GNU* ]]; then
		owner_flags=(--owner=0 --group=0 --numeric-owner)
	else
		owner_flags=(--uid 0 --gid 0 --uname root --gname root --numeric-owner)
	fi
	tar "${owner_flags[@]}" -C "$pkg" -czf "$OUT_DIR/$TARBALL" \
		pvmss web pvmss.env.example pvmss.service INSTALL.md LICENCE
	local listing entry
	listing="$(tar -tzf "$OUT_DIR/$TARBALL")"
	for entry in "${REQUIRED_ENTRIES[@]}"; do
		grep -qxF "$entry" <<<"$listing" || die "$TARBALL is missing $entry"
	done
}

write_checksums() {
	(cd "$OUT_DIR" && sha256_line "$TARBALL" >SHA256SUMS)
}

main() {
	parse_args "$@"
	STAGE="$(mktemp -d)"
	trap 'rm -rf "$STAGE"' EXIT
	mkdir -p "$OUT_DIR"
	build_inputs
	stage_kit
	write_archive
	write_checksums
	echo "Wrote $OUT_DIR/$TARBALL"
	echo "Wrote $OUT_DIR/SHA256SUMS"
}

main "$@"
