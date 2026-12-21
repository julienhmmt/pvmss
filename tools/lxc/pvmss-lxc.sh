#!/usr/bin/env bash
# Creates an unprivileged Debian 13 LXC on a Proxmox VE node and installs the
# PVMSS release tarball inside it. Run as root on the PVE host. See docs/lxc.md.
#
# Usage: pvmss-lxc.sh [options]   (run with --help for the list)
set -euo pipefail

readonly REPO="julienhmmt/pvmss"
readonly CONF_DIR="/etc/pvmss"
readonly ENV_FILE="$CONF_DIR/pvmss.env"

# Defaults; each one can be overridden by an option below.
CTID=""
HOSTNAME_CT="pvmss"
STORAGE="local-lvm"
TEMPLATE_STORAGE="local"
BRIDGE="vmbr0"
MEMORY_MB="512"
DISK_GB="4"
VERSION=""
PVE_URL=""
TOKEN_NAME=""
TOKEN_FILE=""
ADMIN_PASSWORD_FILE=""
ADMIN_HASH=""
PORT="50000"
DRY_RUN=0

WORK=""
ARCH=""
TAG=""
TARBALL=""
TEMPLATE=""
TOKEN_VALUE=""

say() {
	printf '%s\n' "$*" >&2
}

die() {
	say "error: $*"
	exit 1
}

usage() {
	cat <<'EOF'
Usage: pvmss-lxc.sh [options]

Creates an unprivileged Debian 13 container, installs the PVMSS release
tarball in it and starts the pvmss service. Run as root on a Proxmox VE node.

Options:
  --ctid ID             container id (default: next free id from pvesh)
  --hostname NAME       container hostname (default: pvmss)
  --storage NAME        storage for the root disk (default: local-lvm)
  --template-storage N  storage holding CT templates (default: local)
  --bridge NAME         bridge for eth0, DHCP (default: vmbr0)
  --memory MB           RAM in MB (default: 512)
  --disk GB             root disk in GB (default: 4)
  --version TAG         release tag, e.g. v1.1.0 (default: latest release)
  --pve-url URL         Proxmox API URL PVMSS will use (asked if omitted)
  --token-name NAME     Proxmox API token id, user@realm!name (asked if omitted)
  --token-file FILE     read the token secret from FILE (first line).
                        Without it the secret is asked for silently.
  --admin-password-file FILE  first line is the local admin password (default: silent prompt)
  --port PORT           PVMSS listen port inside the container (default: 50000)
  --dry-run             print the commands and the plan; change nothing
  -h, --help            show this help
EOF
}

# Runs a command, or prints it in --dry-run mode.
run() {
	if [ "$DRY_RUN" = 1 ]; then
		printf '+ %s\n' "$(printf '%q ' "$@")" >&2
		return 0
	fi
	"$@"
}

have() {
	command -v "$1" >/dev/null 2>&1
}

require_tools() {
	local tool
	[ "$DRY_RUN" = 1 ] && return 0
	[ "$(id -u)" -eq 0 ] || die "run as root on the Proxmox VE node"
	for tool in pct pveam pvesh curl openssl sha256sum python3; do
		have "$tool" || die "$tool not found; run this on a Proxmox VE node"
	done
}

is_uint() {
	case "$1" in
	'' | *[!0-9]*) return 1 ;;
	*) return 0 ;;
	esac
}

# Rejects values that would break the single-quoted env file or the shell.
check_plain() {
	local what="$1" value="$2"
	[ -n "$value" ] || die "$what is empty"
	case "$value" in
	*\'* | *[[:cntrl:]]*) die "$what must not contain quotes or control characters" ;;
	esac
}

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--ctid) CTID="${2:?--ctid needs a value}"; shift 2 ;;
		--hostname) HOSTNAME_CT="${2:?--hostname needs a value}"; shift 2 ;;
		--storage) STORAGE="${2:?--storage needs a value}"; shift 2 ;;
		--template-storage) TEMPLATE_STORAGE="${2:?--template-storage needs a value}"; shift 2 ;;
		--bridge) BRIDGE="${2:?--bridge needs a value}"; shift 2 ;;
		--memory) MEMORY_MB="${2:?--memory needs a value}"; shift 2 ;;
		--disk) DISK_GB="${2:?--disk needs a value}"; shift 2 ;;
		--version) VERSION="${2:?--version needs a value}"; shift 2 ;;
		--pve-url) PVE_URL="${2:?--pve-url needs a value}"; shift 2 ;;
		--token-name) TOKEN_NAME="${2:?--token-name needs a value}"; shift 2 ;;
		--admin-password-file) ADMIN_PASSWORD_FILE="${2:?--admin-password-file needs a value}"; shift 2 ;;
		--token-file) TOKEN_FILE="${2:?--token-file needs a value}"; shift 2 ;;
		--port) PORT="${2:?--port needs a value}"; shift 2 ;;
		--dry-run) DRY_RUN=1; shift ;;
		-h | --help) usage; exit 0 ;;
		*) die "unknown option: $1 (see --help)" ;;
		esac
	done
}

validate_args() {
	[ -z "$CTID" ] || { is_uint "$CTID" && [ "$CTID" -ge 100 ]; } || die "--ctid must be a number >= 100"
	case "$HOSTNAME_CT" in
	*[!a-zA-Z0-9-]* | -* | '') die "--hostname may only contain letters, digits and dashes" ;;
	esac
	is_uint "$MEMORY_MB" && [ "$MEMORY_MB" -ge 256 ] || die "--memory must be an integer of at least 256 (MB)"
	is_uint "$DISK_GB" && [ "$DISK_GB" -ge 2 ] || die "--disk must be an integer of at least 2 (GB)"
	is_uint "$PORT" && [ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] || die "--port must be 1-65535"
	if [ -n "$VERSION" ]; then
		case "$VERSION" in
		v[0-9]*.[0-9]*.[0-9]*) ;;
		*) die "--version must look like v1.1.0" ;;
		esac
	fi
}

# Maps the host CPU to the Debian template architecture (same as the node).
detect_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) ARCH="amd64" ;;
	aarch64 | arm64) ARCH="arm64" ;;
	*) die "unsupported architecture: $(uname -m)" ;;
	esac
}

pick_ctid() {
	if [ -n "$CTID" ]; then
		return
	fi
	if have pvesh; then
		CTID="$(pvesh get /cluster/nextid)"
	elif [ "$DRY_RUN" = 1 ]; then
		CTID="100"
	else
		die "cannot find a free id: pvesh is missing (pass --ctid)"
	fi
	is_uint "$CTID" || die "pvesh returned an unexpected id: $CTID"
}

check_ctid_free() {
	if [ "$DRY_RUN" = 1 ] && ! have pct; then
		return
	fi
	if pct status "$CTID" >/dev/null 2>&1; then
		die "container $CTID already exists; choose another --ctid"
	fi
}

resolve_version() {
	if [ -z "$VERSION" ]; then
		local final_url
		final_url="$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest")" ||
			die "cannot reach GitHub to find the latest release (pass --version)"
		VERSION="${final_url##*/}"
	fi
	case "$VERSION" in
	v[0-9]*.[0-9]*.[0-9]*) ;;
	*) die "release tag '$VERSION' does not look like vX.Y.Z" ;;
	esac
	TAG="$VERSION"
	TARBALL="pvmss-${TAG#v}-linux-$ARCH.tar.gz"
}

# Picks the newest Debian 13 standard template for this architecture.
resolve_template() {
	local pattern="^debian-13-standard_.*_${ARCH}\\.tar\\.zst\$"
	if [ "$DRY_RUN" = 1 ] && ! have pveam; then
		TEMPLATE="debian-13-standard_13.0-1_${ARCH}.tar.zst"
		return
	fi
	run pveam update
	TEMPLATE="$(pveam available --section system | awk '{print $2}' |
		grep -E "$pattern" | sort -V | tail -n 1)"
	[ -n "$TEMPLATE" ] || die "no Debian 13 template found for $ARCH; check 'pveam available'"
}

ensure_template() {
	local listing=""
	if [ "$DRY_RUN" = 0 ]; then
		listing="$(pveam list "$TEMPLATE_STORAGE")"
	fi
	case "$listing" in
	*"$TEMPLATE"*)
		say "template $TEMPLATE already on $TEMPLATE_STORAGE"
		return
		;;
	esac
	run pveam download "$TEMPLATE_STORAGE" "$TEMPLATE"
}

fetch_release() {
	local base="https://github.com/$REPO/releases/download/$TAG"
	run curl -fsSL -o "$WORK/SHA256SUMS" "$base/SHA256SUMS"
	run curl -fsSL -o "$WORK/$TARBALL" "$base/$TARBALL"
	if [ "$DRY_RUN" = 1 ]; then
		say "would check $TARBALL against SHA256SUMS"
		return
	fi
	awk -v f="$TARBALL" '$2 == f' "$WORK/SHA256SUMS" >"$WORK/check.sum"
	[ -s "$WORK/check.sum" ] || die "SHA256SUMS has no line for $TARBALL"
	(cd "$WORK" && sha256sum -c check.sum >/dev/null) || die "checksum mismatch for $TARBALL; nothing installed"
	say "checksum of $TARBALL verified"
}

# Reads the token secret without echoing it. In --dry-run it is never read.
read_token_value() {
	if [ "$DRY_RUN" = 1 ]; then
		TOKEN_VALUE="<token-secret>"
	elif [ -n "$TOKEN_FILE" ]; then
		[ -r "$TOKEN_FILE" ] || die "cannot read --token-file"
		IFS= read -r TOKEN_VALUE <"$TOKEN_FILE" || [ -n "$TOKEN_VALUE" ] || die "--token-file is empty"
	else
		[ -t 0 ] || die "no terminal for the token prompt; pass --token-file"
		printf 'Proxmox API token secret (hidden): ' >&2
		IFS= read -rs TOKEN_VALUE || die "no token secret entered"
		printf '\n' >&2
	fi
	check_plain "token secret" "$TOKEN_VALUE"
}

# Asks for a value unless it was given; in --dry-run a placeholder is used.
ask() {
	local current="$1" label="$2" default="$3"
	if [ -n "$current" ]; then
		printf '%s' "$current"
	elif [ "$DRY_RUN" = 1 ] || [ ! -t 0 ]; then
		if [ -n "$default" ]; then
			printf '%s' "$default"
		else
			printf '<%s>' "$label"
		fi
	else
		local answer
		read -r -p "$label [$default]: " answer >&2 || die "no answer for $label"
		printf '%s' "${answer:-$default}"
	fi
}

admin_password_hash() {
	python3 -I - "$ADMIN_PASSWORD_FILE" <<'PYTHON'
import getpass
import sys
import warnings

try:
    import bcrypt
except ImportError:
    sys.exit("Install python3-bcrypt on the Proxmox node first.")

if sys.argv[1]:
    with open(sys.argv[1], "rb") as source:
        password = source.readline(75).removesuffix(b"\n").removesuffix(b"\r")
else:
    warnings.simplefilter("error", getpass.GetPassWarning)
    try:
        password = getpass.getpass("PVMSS admin password: ").encode()
        if password != getpass.getpass("Confirm admin password: ").encode():
            sys.exit("Admin passwords do not match.")
    except getpass.GetPassWarning:
        sys.exit("No terminal for the admin password. Use --admin-password-file.")

try:
    length = len(password.decode())
except UnicodeDecodeError:
    sys.exit("Admin password must be UTF-8.")
if length < 8 or len(password) > 72 or b"\0" in password:
    sys.exit("Admin password must be at least 8 characters and at most 72 bytes.")
print(bcrypt.hashpw(password, bcrypt.gensalt()).decode())
PYTHON
}

gather_settings() {
	local host_ip
	host_ip="$(hostname -I 2>/dev/null | awk '{print $1}')" || true
	PVE_URL="$(ask "$PVE_URL" "Proxmox API URL" "https://${host_ip:-<pve-host>}:8006/api2/json")"
	TOKEN_NAME="$(ask "$TOKEN_NAME" "API token id (user@realm!name)" "")"
	check_plain "Proxmox API URL" "$PVE_URL"
	check_plain "API token id" "$TOKEN_NAME"
	read_token_value
	if [ "$DRY_RUN" = 0 ]; then
		ADMIN_HASH="$(admin_password_hash)" || die "cannot set the admin password"
	fi
}

write_env_file() {
	local session_secret target="$1"
	if [ "$DRY_RUN" = 1 ]; then
		session_secret="<generated with openssl rand -base64 48>"
	else
		session_secret="$(openssl rand -base64 48)"
	fi
	# Owner-only from the first byte: the file holds the token and the secret.
	(
		umask 077
		printf '%s\n' \
			"PVMSS_PORT=$PORT" \
			"PVMSS_HOST=0.0.0.0" \
			"PVMSS_DB_PATH=/var/lib/pvmss/pvmss.db" \
			"PVMSS_CLUSTER_SOURCE=proxmox" \
			"PROXMOX_URL='$PVE_URL'" \
			"PROXMOX_API_TOKEN_NAME='$TOKEN_NAME'" \
			"PROXMOX_API_TOKEN_VALUE='$TOKEN_VALUE'" \
			"ADMIN_PASSWORD_HASH='$ADMIN_HASH'" \
			"SESSION_SECRET='$session_secret'" \
			"LOG_LEVEL=info" \
			"LOG_FORMAT=console" \
			"LOG_OUTPUT=stdout" >"$target"
	)
}

create_container() {
	local rootfs_ref="$STORAGE:$DISK_GB"
	local net="name=eth0,bridge=$BRIDGE,ip=dhcp"
	run pct create "$CTID" "$TEMPLATE_STORAGE:vztmpl/$TEMPLATE" \
		--hostname "$HOSTNAME_CT" \
		--unprivileged 1 \
		--features nesting=0 \
		--ostype debian \
		--memory "$MEMORY_MB" \
		--swap 0 \
		--cores 1 \
		--rootfs "$rootfs_ref" \
		--net0 "$net" \
		--onboot 1
}

wait_for_container() {
	local tries=0
	run pct start "$CTID"
	[ "$DRY_RUN" = 1 ] && return
	until pct exec "$CTID" -- test -d /run/systemd/system 2>/dev/null; do
		tries=$((tries + 1))
		[ "$tries" -lt 60 ] || die "container $CTID did not finish booting"
		sleep 2
	done
}

# Installs the tarball and config inside the container. Each step is a fixed
# argument list, so nothing from the input reaches a shell inside the container.
install_in_container() {
	local ct="$CTID"
	run pct push "$ct" "$WORK/$TARBALL" "/root/$TARBALL"
	run pct push "$ct" "$WORK/pvmss.env" "/root/pvmss.env"
	run pct exec "$ct" -- sh -c 'id -u pvmss >/dev/null 2>&1 || useradd --system --home-dir /var/lib/pvmss --no-create-home --shell /usr/sbin/nologin pvmss'
	run pct exec "$ct" -- mkdir -p /opt/pvmss "$CONF_DIR"
	run pct exec "$ct" -- tar --no-same-owner -xzf "/root/$TARBALL" -C /opt/pvmss
	run pct exec "$ct" -- install -m 0644 /opt/pvmss/pvmss.service /etc/systemd/system/pvmss.service
	run pct exec "$ct" -- install -m 0640 -o root -g pvmss /root/pvmss.env "$ENV_FILE"
	run pct exec "$ct" -- rm -f "/root/pvmss.env" "/root/$TARBALL"
	run pct exec "$ct" -- systemctl daemon-reload
	run pct exec "$ct" -- systemctl enable --now pvmss.service
}

container_ip() {
	if [ "$DRY_RUN" = 1 ]; then
		printf '<container-ip>'
		return
	fi
	pct exec "$CTID" -- hostname -I 2>/dev/null | awk '{print $1}'
}

report() {
	local ip
	if [ "$DRY_RUN" = 1 ]; then
		say ""
		say "Dry run complete. Nothing was changed."
		return
	fi
	ip="$(container_ip)"
	ip="${ip:-<container-ip>}"
	if [ "$DRY_RUN" = 0 ] && ! pct exec "$CTID" -- systemctl is-active --quiet pvmss.service; then
		die "pvmss did not start; see: pct exec $CTID -- journalctl -u pvmss -n 50"
	fi
	say ""
	say "PVMSS $TAG is running in container $CTID."
	say "  URL:    http://$ip:$PORT   (plain HTTP: sign-in needs HTTPS, see docs/lxc.md)"
	say "  Logs:   pct exec $CTID -- journalctl -u pvmss -f"
	say "  Config: pct enter $CTID, edit $ENV_FILE, then: systemctl restart pvmss"
}

print_plan() {
	say "Plan: container $CTID ($HOSTNAME_CT), $ARCH, ${MEMORY_MB} MB RAM, ${DISK_GB} GB on $STORAGE"
	say "      template $TEMPLATE_STORAGE:vztmpl/$TEMPLATE, bridge $BRIDGE, unprivileged, nesting off"
	say "      local bootstrap admin (bcrypt password)"
	say "      release $TAG ($TARBALL), PVMSS port $PORT"
	[ "$DRY_RUN" = 1 ] && say "      --dry-run: nothing is changed; commands are printed."
	return 0
}

cleanup() {
	if [ -n "$WORK" ]; then
		rm -rf "$WORK"
	fi
}

main() {
	parse_args "$@"
	require_tools
	validate_args
	detect_arch
	pick_ctid
	check_ctid_free
	resolve_version
	gather_settings
	print_plan

	WORK="$(mktemp -d)"
	trap cleanup EXIT

	resolve_template
	ensure_template
	fetch_release
	write_env_file "$WORK/pvmss.env"
	create_container
	wait_for_container
	install_in_container
	report
}

if [[ -z "${BASH_SOURCE[0]:-}" || "${BASH_SOURCE[0]:-}" == "$0" ]]; then
	main "$@"
fi
