#!/usr/bin/env bash
# Checks sync.sh on a copy of the version spots: --check passes on a copy that
# agrees, fails on a stale or missing spot, and the default mode and --set fix
# it. The copy lives in a temp dir; the repo is only read.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
SYNC="$ROOT/tools/version/sync.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

"$SYNC" --check >/dev/null || fail "the repo does not pass --check"

cp "$ROOT/VERSION" "$WORK/VERSION"
"$SYNC" --files | while read -r f; do
	mkdir -p "$WORK/$(dirname "$f")"
	cp "$ROOT/$f" "$WORK/$f"
done
export PVMSS_VERSION_ROOT="$WORK"

"$SYNC" --check >/dev/null || fail "the copy does not pass --check"

# A stale Helm appVersion must fail, be named, and be fixed by the default mode.
sed -i.bak -E 's/^appVersion: "[^"]*"/appVersion: "0.0.1"/' "$WORK/helm/Chart.yaml"
if out=$("$SYNC" --check 2>&1); then fail "--check passed on a stale helm/Chart.yaml"; fi
grep -q 'helm/Chart.yaml' <<<"$out" || fail "--check did not name helm/Chart.yaml: $out"
"$SYNC" >/dev/null || fail "the default mode failed on the stale copy"
"$SYNC" --check >/dev/null || fail "--check still fails after the rewrite"

# A missing spot (sentence removed) must fail as well.
sed -i.bak -E 's/For [0-9.]+, use one replica/Use one replica/' "$WORK/docs/configuration.md"
if out=$("$SYNC" --check 2>&1); then fail "--check passed with a missing spot"; fi
grep -q 'docs/configuration.md' <<<"$out" || fail "missing spot not named: $out"
cp "$ROOT/docs/configuration.md" "$WORK/docs/configuration.md"

# --set rewrites every spot to the new version; an invalid version is refused.
"$SYNC" --set 9.9.9 >/dev/null || fail "--set 9.9.9 failed"
[[ $(<"$WORK/VERSION") == 9.9.9 ]] || fail "--set did not write VERSION"
"$SYNC" --check >/dev/null || fail "--check fails after --set 9.9.9"
if "$SYNC" --set 'bad' >/dev/null 2>&1; then fail "--set accepted 'bad'"; fi
[[ $(<"$WORK/VERSION") == 9.9.9 ]] || fail "an invalid --set changed VERSION"

echo "test-sync: ok"
