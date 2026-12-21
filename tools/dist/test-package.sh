#!/usr/bin/env bash
# Checks package.sh without building Go or the SPA: the tarball must hold
# exactly the install kit, its checksum must verify, and a missing web build
# must fail the packaging.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PACKAGE="$ROOT/tools/dist/package.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

sha_check() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum -c "$1"
	else
		shasum -a 256 -c "$1"
	fi
}

# Fake inputs: the test hook packages these instead of building.
printf '#!/bin/sh\necho fake pvmss\n' >"$WORK/pvmss"
mkdir -p "$WORK/web/build/_app"
printf '<!doctype html>\n' >"$WORK/web/build/index.html"
printf 'x\n' >"$WORK/web/build/_app/app.js"
export PVMSS_DIST_SKIP_BUILD=1 PVMSS_DIST_BINARY="$WORK/pvmss" PVMSS_DIST_WEB_DIR="$WORK/web/build"

OUT="$WORK/out"
"$PACKAGE" --arch amd64 --version 9.9.9 --out "$OUT" >/dev/null
TARBALL="$OUT/pvmss-9.9.9-linux-amd64.tar.gz"
[ -f "$TARBALL" ] || fail "tarball not written to $TARBALL"

# Exact content: no extra files, no top-level directory.
expected=$(printf '%s\n' INSTALL.md LICENCE pvmss pvmss.env.example pvmss.service \
	web/build/_app/app.js web/build/index.html | sort)
got=$(tar -tzf "$TARBALL" | grep -v '/$' | sort)
[ "$got" = "$expected" ] || fail "unexpected tarball content:
$got"

(cd "$OUT" && sha_check SHA256SUMS >/dev/null) || fail "SHA256SUMS does not verify"

# The shipped config must not carry Docker-style "$$" escapes or unquoted "$".
env_example="$ROOT/tools/dist/pvmss.env.example"
! grep -q '\$\$' "$env_example" || fail "pvmss.env.example uses \$\$ escapes (systemd does not need them)"
grep -q '^EnvironmentFile=/etc/pvmss/pvmss.env$' "$ROOT/tools/dist/pvmss.service" ||
	fail "pvmss.service does not read /etc/pvmss/pvmss.env"

# A missing web build must stop the packaging.
mkdir -p "$WORK/empty-web"
if PVMSS_DIST_WEB_DIR="$WORK/empty-web" "$PACKAGE" --arch amd64 --version 9.9.9 --out "$WORK/out2" >/dev/null 2>&1; then
	fail "packaging succeeded without a web build"
fi

echo "ok: package.sh tarball, checksum and guards"
