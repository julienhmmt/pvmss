#!/bin/sh
# PVMSS on the mock Proxmox clusters, with a fresh database: `make demo`, and
# the server of the Playwright suite. Needs Go and a built web app (web/build).
set -eu

cd "$(dirname "$0")/.."

port="${PVMSS_PORT:-50101}"
db="$PWD/.dev/tmp/demo-$port.db"
bin="$PWD/.dev/tmp/bin"

mkdir -p "$bin"
rm -f "$db" "$db-wal" "$db-shm"
go build -C server -o "$bin/" ./cmd/pvmss ./cmd/pvemock

# No PROXMOX_* here: pvemock registers the clusters through the admin API.
unset PROXMOX_URL PROXMOX_API_TOKEN_NAME PROXMOX_API_TOKEN_VALUE
export PVMSS_PORT="$port"
export PVMSS_HOST=127.0.0.1
export PVMSS_CLUSTER_SOURCE=proxmox
export PVMSS_DB_PATH="$db"
export PVMSS_WEB_DIR="$PWD/web/build"
export PVMSS_COOKIE_SECURE=false
export LOG_LEVEL="${LOG_LEVEL:-info}"
export LOG_FORMAT="${LOG_FORMAT:-console}"
export LOG_OUTPUT="${LOG_OUTPUT:-stdout}"
export SESSION_SECRET=demo-session-secret-with-at-least-thirty-two-bytes
# bcrypt hash of "pvmss-e2e-admin"
export ADMIN_PASSWORD_HASH='$2a$04$W8Da6bYNWJPztehxCYwifOoPpt0GfHtyMKGBtgy2PWkcCI7In6nee'

"$bin/pvmss" &
pvmss=$!
"$bin/pvemock" -seed "http://127.0.0.1:$port" -seed-password pvmss-e2e-admin &
mock=$!
trap 'kill $pvmss $mock 2>/dev/null || true; wait' EXIT
trap 'exit 130' INT TERM

# Stop as soon as one of the two dies.
while kill -0 $pvmss 2>/dev/null && kill -0 $mock 2>/dev/null; do sleep 1; done
exit 1
