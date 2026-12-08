#!/usr/bin/env bash
# CasaDash: create a Proxmox LXC and install CasaDash in it.
# Run on the Proxmox VE host as root. READ THIS SCRIPT BEFORE RUNNING IT.
#
#   Interactive (asks for each setting, Enter keeps the default):
#     bash proxmox-lxc.sh
#   Unattended (every setting can come from the environment):
#     CTID=150 IP=192.168.1.50/24 GW=192.168.1.1 bash proxmox-lxc.sh -y
#
# Optional: GITHUB_TOKEN, only for installing from a private fork (fine-grained,
# that repo only, "Contents: read"); it is passed to the LXC only for the install.
#
# Settings (environment variables, defaults in brackets):
#   CTID [next free]  CT_HOSTNAME [casadash]  CORES [1]  RAM [512 MB]  DISK [4 GB]
#   STORAGE [first storage for containers]  TEMPLATE_STORAGE [first storage for templates]
#   BRIDGE [vmbr0]  VLAN []  IP [dhcp | e.g. 192.168.1.50/24]  GW []
#   PORT [3000]  VERSION [latest | e.g. v0.2.0]  ONBOOT [1]
set -euo pipefail

REPO="${CASADASH_REPO:-robogrikis/casadash}"
YES=0

log() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
	-y | --yes) YES=1; shift ;;
	-h | --help) sed -n '2,21p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
	*) die "unknown option: $1 (try --help)" ;;
	esac
done

# ---------------------------------------------------------------- checks
[ "$(id -u)" -eq 0 ] || die "run as root on the Proxmox host"
for c in pct pveam pvesm pvesh curl; do
	command -v "$c" >/dev/null || die "'$c' not found. This script must run on a Proxmox VE host."
done

# ---------------------------------------------------------------- settings
first_storage() { pvesm status -content "$1" 2>/dev/null | awk 'NR>1 && $3=="active" {print $1; exit}'; }

CTID="${CTID:-$(pvesh get /cluster/nextid)}"
CT_HOSTNAME="${CT_HOSTNAME:-casadash}"
CORES="${CORES:-1}"
RAM="${RAM:-512}"
DISK="${DISK:-4}"
STORAGE="${STORAGE:-$(first_storage rootdir)}"
TEMPLATE_STORAGE="${TEMPLATE_STORAGE:-$(first_storage vztmpl)}"
BRIDGE="${BRIDGE:-vmbr0}"
VLAN="${VLAN:-}"
IP="${IP:-dhcp}"
GW="${GW:-}"
PORT="${PORT:-3000}"
VERSION="${VERSION:-latest}"
ONBOOT="${ONBOOT:-1}"

ask() { # ask VAR "Question"
	local var="$1" q="$2" cur="${!1}" ans
	[ "$YES" -eq 1 ] && return
	read -r -p "$q [$cur]: " ans </dev/tty || true
	[ -n "$ans" ] && printf -v "$var" '%s' "$ans"
	return 0
}

if [ "$YES" -eq 0 ]; then
	[ -t 0 ] || [ -e /dev/tty ] || die "no terminal for questions; use -y with environment variables"
	echo
	echo "CasaDash LXC setup. Press Enter to keep the value in brackets."
	ask CTID "Container ID"
	ask CT_HOSTNAME "Hostname"
	ask CORES "CPU cores"
	ask RAM "Memory (MB)"
	ask DISK "Disk size (GB)"
	ask STORAGE "Storage for the container disk"
	ask TEMPLATE_STORAGE "Storage for the Debian template"
	ask BRIDGE "Network bridge"
	ask VLAN "VLAN tag (empty = none)"
	ask IP "IPv4 address (dhcp or CIDR, e.g. 192.168.1.50/24)"
	[ "$IP" != dhcp ] && ask GW "Gateway"
	ask PORT "CasaDash port"
	ask VERSION "CasaDash version"
fi

# ---------------------------------------------------------------- validate
[[ "$CTID" =~ ^[0-9]+$ ]] || die "CTID must be a number"
pct status "$CTID" >/dev/null 2>&1 && die "container $CTID already exists"
[[ "$CT_HOSTNAME" =~ ^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?$ ]] || die "invalid hostname: $CT_HOSTNAME"
for n in CORES RAM DISK PORT; do [[ "${!n}" =~ ^[0-9]+$ ]] || die "$n must be a number"; done
[ -n "$STORAGE" ] || die "no storage for container disks found; set STORAGE"
[ -n "$TEMPLATE_STORAGE" ] || die "no storage for templates found; set TEMPLATE_STORAGE"
if [ "$IP" != dhcp ]; then
	[[ "$IP" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+/[0-9]+$ ]] || die "IP must be dhcp or CIDR like 192.168.1.50/24"
	[ -n "$GW" ] || die "a static IP needs a gateway (GW)"
fi
[ -z "$VLAN" ] || [[ "$VLAN" =~ ^[0-9]+$ ]] || die "VLAN must be a number"

net="name=eth0,bridge=$BRIDGE,ip=$IP"
[ -n "$GW" ] && net+=",gw=$GW"
[ -n "$VLAN" ] && net+=",tag=$VLAN"

echo
log "About to create:"
cat <<EOF
    CT $CTID  ($CT_HOSTNAME)   ${CORES} core(s), ${RAM} MB RAM, ${DISK} GB on $STORAGE
    network   $net
    os        Debian 12, unprivileged, nesting on, start at boot: $ONBOOT
    casadash  $VERSION on port $PORT
EOF
if [ "$YES" -eq 0 ]; then
	read -r -p "Continue? [y/N]: " ok </dev/tty || true
	[[ "$ok" =~ ^[Yy]$ ]] || die "aborted"
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# ---------------------------------------------------------------- fetch install.sh first (fail early)
# Use a local install.sh only when this script was run from a file (not piped from curl).
here=""
if [ -f "${BASH_SOURCE[0]:-}" ]; then here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"; fi
if [ -n "$here" ] && [ -f "$here/install.sh" ]; then
	cp "$here/install.sh" "$TMP/install.sh"
	log "Using install.sh next to this script"
else
	ref="main"
	[ "$VERSION" != latest ] && ref="$VERSION"
	hdr=(-H "Accept: application/vnd.github.raw")
	[ -n "${GITHUB_TOKEN:-}" ] && hdr+=(-H "Authorization: Bearer $GITHUB_TOKEN")
	log "Downloading install.sh ($ref)"
	curl -fsSL "${hdr[@]}" "https://api.github.com/repos/$REPO/contents/contrib/install.sh?ref=$ref" -o "$TMP/install.sh" ||
		die "could not download install.sh (private fork? set GITHUB_TOKEN)"
fi
bash -n "$TMP/install.sh" || die "downloaded install.sh is not a valid script"

# ---------------------------------------------------------------- template
log "Finding the Debian 12 template"
pveam update >/dev/null 2>&1 || warn "pveam update failed; using the cached template list"
TEMPLATE="$(pveam available --section system | awk '{print $2}' | grep -E '^debian-12-standard_.*_amd64\.tar\.(zst|gz)$' | sort -V | tail -1)"
[ -n "$TEMPLATE" ] || die "no debian-12-standard template found (pveam available)"
if ! pveam list "$TEMPLATE_STORAGE" | grep -q "$TEMPLATE"; then
	log "Downloading $TEMPLATE to $TEMPLATE_STORAGE"
	pveam download "$TEMPLATE_STORAGE" "$TEMPLATE" >/dev/null
fi

# ---------------------------------------------------------------- create & start
log "Creating container $CTID"
pct create "$CTID" "$TEMPLATE_STORAGE:vztmpl/$TEMPLATE" \
	--hostname "$CT_HOSTNAME" \
	--cores "$CORES" --memory "$RAM" --swap 512 \
	--rootfs "$STORAGE:$DISK" \
	--net0 "$net" \
	--unprivileged 1 --features nesting=1 \
	--onboot "$ONBOOT" \
	--tags casadash \
	--description "CasaDash homelab dashboard (https://github.com/$REPO)" \
	--ostype debian >/dev/null

log "Starting container $CTID"
pct start "$CTID"

log "Waiting for network"
for i in $(seq 1 60); do
	pct exec "$CTID" -- getent hosts api.github.com >/dev/null 2>&1 && break
	[ "$i" -eq 60 ] && die "container $CTID has no network/DNS after 60s (check bridge, IP, gateway)"
	sleep 1
done

# ---------------------------------------------------------------- install casadash
log "Updating the container's packages"
pct exec "$CTID" -- bash -c 'apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get -y -qq upgrade >/dev/null && apt-get install -y -qq curl ca-certificates jq >/dev/null'

pct push "$CTID" "$TMP/install.sh" /root/install.sh --perms 0755
args=(--port "$PORT")
[ "$VERSION" != latest ] && args+=(--version "$VERSION")
log "Installing CasaDash inside the container"
# The token goes through a root-only file, never on a command line (visible in `ps`).
(umask 077 && printf '%s' "${GITHUB_TOKEN:-}" >"$TMP/token")
pct push "$CTID" "$TMP/token" /root/.casadash-token --perms 0600
# shellcheck disable=SC2016 # expanded inside the container
pct exec "$CTID" -- bash -c 'GITHUB_TOKEN="$(cat /root/.casadash-token)"; rm -f /root/.casadash-token; export GITHUB_TOKEN; exec bash /root/install.sh "$@"' install "${args[@]}"

ip="$(pct exec "$CTID" -- hostname -I 2>/dev/null | awk '{print $1}' || true)"
echo
log "CasaDash is ready: http://${ip:-<container-ip>}:$PORT"
echo "    Update later with:   pct enter $CTID   then   bash /root/install.sh"
echo "    Logs:                pct exec $CTID -- journalctl -u casadash -f"
