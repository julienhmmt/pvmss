#!/usr/bin/env bash
# Runs pvmss-lxc.sh in --dry-run mode on any machine (no Proxmox needed) and
# checks the printed plan, the argument validation and that the API token
# secret is never printed.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
SCRIPT="$ROOT/tools/lxc/pvmss-lxc.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

SECRET="s3cret-token-value-for-test"
printf '%s\n' "$SECRET" >"$WORK/token"

output="$WORK/out"
"$SCRIPT" --dry-run --ctid 150 --version v1.1.0 \
	--pve-url 'https://pve.example.lan:8006/api2/json' \
	--token-name 'pvmss@pve!pvmss' --token-file "$WORK/token" >"$output" 2>&1 ||
	{ cat "$output" >&2; fail "dry run exited with an error"; }

for expected in \
	'pct create 150' \
	'--unprivileged 1' \
	'nesting=0' \
	'pct start 150' \
	'pvmss-1.1.0-linux-' \
	'SHA256SUMS' \
	'pct push 150' \
	'pct exec 150 -- systemctl enable --now pvmss.service' \
	'--dry-run: nothing is changed'; do
	grep -qF -- "$expected" "$output" || { cat "$output" >&2; fail "plan lacks: $expected"; }
done

grep -qF -- "$SECRET" "$output" && fail "the token secret was printed"

# Each bad input must stop the script before anything runs.
expect_refusal() {
	if "$SCRIPT" --dry-run "$@" >/dev/null 2>&1; then
		fail "accepted bad input: $*"
	fi
}
expect_refusal --ctid 42 --version v1.1.0
expect_refusal --ctid 150 --version 1.1.0
expect_refusal --ctid 150 --version v1.1.0 --hostname 'bad host'
expect_refusal --ctid 150 --version v1.1.0 --memory 10
expect_refusal --ctid 150 --version v1.1.0 --port 70000
expect_refusal --ctid 150 --version v1.1.0 --bogus

echo "ok: pvmss-lxc.sh dry run plan, secret handling and input checks"
