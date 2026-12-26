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
"$SCRIPT" --dry-run --ctid 150 --version v1.2.0 \
	--pve-url 'https://pve.example.lan:8006/api2/json' \
	--token-name 'pvmss@pve!pvmss' --token-file "$WORK/token" --admin-password-file "$WORK/not-read" >"$output" 2>&1 ||
	{ cat "$output" >&2; fail "dry run exited with an error"; }

for expected in \
	'bootstrap admin' \
	'pct create 150' \
	'--unprivileged 1' \
	'nesting=0' \
	'pct start 150' \
	'pvmss-1.2.0-linux-' \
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
expect_refusal --ctid 42 --version v1.2.0
expect_refusal --ctid 150 --version 1.2.0
expect_refusal --ctid 150 --version v1.2.0 --hostname 'bad host'
expect_refusal --ctid 150 --version v1.2.0 --memory 10
expect_refusal --ctid 150 --version v1.2.0 --port 70000
expect_refusal --ctid 150 --version v1.2.0 --bogus

# Exercise the real environment writer on hosts with the installer dependency.
if python3 -I -c 'import bcrypt' 2>/dev/null; then
	(
		env_path="$WORK/pvmss.env"
		password_path="$WORK/password"
		# shellcheck source=tools/lxc/pvmss-lxc.sh
		source "$SCRIPT"
		ADMIN_PASSWORD_FILE="$password_path"
		printf '%s\n' admin >"$password_path"
		if admin_password_hash >/dev/null 2>&1; then fail "accepted short password"; fi
		printf '%s\n' 'test pass !word' >"$password_path"
		ADMIN_HASH="$(admin_password_hash)"
		write_env_file "$env_path"
		python3 -I - "$env_path" <<'PYTHON'
import bcrypt, pathlib, sys
env = pathlib.Path(sys.argv[1]).read_bytes()
assert b"test pass !word" not in env
digest = env.split(b"ADMIN_PASSWORD_HASH='")[1].split(b"'")[0]
assert bcrypt.checkpw(b"test pass !word", digest)
PYTHON
	)
else
	echo "skip: bcrypt environment check requires python3-bcrypt"
fi

echo "ok: pvmss-lxc.sh dry run plan, secret handling and input checks"
