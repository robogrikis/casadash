#!/usr/bin/env bash
# CasaDash installer for a Debian/Ubuntu LXC (or any systemd Linux).
#
#   Install or update to the latest release:
#     bash install.sh
#   Specific release / local binary (e.g. copied in with scp):
#     bash install.sh --version v0.2.0
#     bash install.sh --binary ./casadash-linux-amd64
#   Remove (keep data) / remove everything:
#     bash install.sh --uninstall [--purge]
#   Docker agent only, on another Docker host (no dashboard):
#     bash install.sh --agent [--port 9380]
#     bash install.sh --agent --uninstall
#
# Optional: GITHUB_TOKEN, only for installing from a private fork
# (fine-grained token, that repo only, "Contents: read").
set -euo pipefail

REPO="${CASADASH_REPO:-robogrikis/casadash}"
# CASADASH_TEST_ROOT installs into a scratch directory and skips systemd/useradd (for testing only).
ROOT="${CASADASH_TEST_ROOT:-}"
BIN="$ROOT/usr/local/bin/casadash"
UNIT="$ROOT/etc/systemd/system/casadash.service"
UPD_UNIT="$ROOT/etc/systemd/system/casadash-update.service"
UPD_PATH="$ROOT/etc/systemd/system/casadash-update.path"
UPD_DIR="$ROOT/var/lib/casadash-update"
ETC="$ROOT/etc/casadash"
DATA="$ROOT/var/lib/casadash"
USER_NAME=casadash

VERSION="latest"
LOCAL_BIN=""
PORT=""
FORCE=0
UNINSTALL=0
PURGE=0
AGENT=0
AGENT_UNIT="$ROOT/etc/systemd/system/casadash-agent.service"
AGENT_ENV="$ROOT/etc/casadash/agent.env"

log() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

unit_file() {
	cat <<'UNIT'
[Unit]
Description=CasaDash homelab dashboard
Documentation=https://github.com/robogrikis/casadash
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
User=casadash
Group=casadash
Environment=CASADASH_ADDR=:3000
Environment=CASADASH_DATA=/var/lib/casadash
EnvironmentFile=-/etc/casadash/casadash.env
ExecStart=/usr/local/bin/casadash
Restart=always
RestartSec=3

# systemd creates /var/lib/casadash owned by the service user
StateDirectory=casadash
StateDirectoryMode=0750

# Sandboxing. If the service fails with status 226/NAMESPACE inside an old
# unprivileged LXC, enable "nesting" on the container (Options -> Features).
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
CapabilityBoundingSet=
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources
SystemCallErrorNumber=EPERM
UMask=0027

[Install]
WantedBy=multi-user.target
UNIT
}

agent_unit_file() {
	cat <<'UNIT'
[Unit]
Description=CasaDash Docker agent (list + start/stop/restart only)
Documentation=https://github.com/robogrikis/casadash
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=simple
User=casadash
Group=casadash
# access to /var/run/docker.sock
SupplementaryGroups=docker
Environment=CASADASH_AGENT_ADDR=:9380
EnvironmentFile=/etc/casadash/agent.env
ExecStart=/usr/local/bin/casadash agent
Restart=always
RestartSec=3

NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
CapabilityBoundingSet=
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources
SystemCallErrorNumber=EPERM
UMask=0077

[Install]
WantedBy=multi-user.target
UNIT
}

update_unit_file() {
	cat <<'UNIT'
[Unit]
Description=CasaDash update (runs when the dashboard asks for one)
Documentation=https://github.com/robogrikis/casadash
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
Environment=CASADASH_ADDR=:3000
Environment=CASADASH_DATA=/var/lib/casadash
EnvironmentFile=-/etc/casadash/casadash.env
ExecStart=/usr/local/bin/casadash update-run
TimeoutStartSec=15min

# Runs as root, because the CasaDash service itself is sandboxed and can't
# replace its own binary or restart itself. It acts only on a request file
# the dashboard writes, installs only a release newer than the one
# installed, downloaded from the official GitHub release and checked
# against its SHA256SUMS, and puts the old version back if the new one
# doesn't start. It may write only the binary, the dashboard's data (to
# back up and restore the database) and its own status folder.
ProtectSystem=strict
ReadWritePaths=/usr/local/bin /var/lib/casadash /var/lib/casadash-update
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
NoNewPrivileges=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
SystemCallArchitectures=native
UMask=0022
UNIT
}

update_path_file() {
	cat <<'UNIT'
[Unit]
Description=Start a CasaDash update when the dashboard asks for one
Documentation=https://github.com/robogrikis/casadash

[Path]
PathExists=/var/lib/casadash/update-request
Unit=casadash-update.service

[Install]
WantedBy=multi-user.target
UNIT
}

usage() { sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }

while [ $# -gt 0 ]; do
	case "$1" in
	--version) VERSION="${2:?--version needs a tag}"; shift 2 ;;
	--binary) LOCAL_BIN="${2:?--binary needs a path}"; shift 2 ;;
	--port) PORT="${2:?--port needs a number}"; shift 2 ;;
	--force) FORCE=1; shift ;;
	--uninstall) UNINSTALL=1; shift ;;
	--purge) PURGE=1; shift ;;
	--agent) AGENT=1; shift ;;
	--print-unit) unit_file; exit 0 ;;
	--print-agent-unit) agent_unit_file; exit 0 ;;
	--print-update-unit) update_unit_file; exit 0 ;;
	--print-update-path) update_path_file; exit 0 ;;
	-h | --help) usage 0 ;;
	*) warn "unknown option: $1"; usage 1 ;;
	esac
done

testing() { [ -n "$ROOT" ]; }
systemctl_() { if testing; then echo "[test] systemctl $*"; else systemctl "$@"; fi; }

if ! testing; then
	[ "$(id -u)" -eq 0 ] || die "run as root (inside the LXC: just run it, you are root)"
	command -v systemctl >/dev/null || die "systemd is required"
fi

# ---------------------------------------------------------------- uninstall
if [ "$UNINSTALL" -eq 1 ] && [ "$AGENT" -eq 1 ]; then
	log "Stopping and removing the CasaDash agent"
	systemctl_ disable --now casadash-agent.service 2>/dev/null || true
	rm -f "$AGENT_UNIT" "$AGENT_ENV"
	systemctl_ daemon-reload || true
	[ -f "$UNIT" ] || rm -f "$BIN" # keep the binary if the dashboard is installed too
	exit 0
fi
if [ "$UNINSTALL" -eq 1 ]; then
	log "Stopping and removing CasaDash"
	systemctl_ disable --now casadash-update.path 2>/dev/null || true
	systemctl_ disable --now casadash.service 2>/dev/null || true
	rm -f "$UNIT" "$UPD_UNIT" "$UPD_PATH" "$UPD_DIR/enabled"
	[ -f "$AGENT_UNIT" ] || rm -f "$BIN" # keep the binary if the agent is installed too
	systemctl_ daemon-reload || true
	if [ "$PURGE" -eq 1 ]; then
		log "Purging data, config and update backups ($DATA, $ETC, $UPD_DIR)"
		rm -rf "$DATA" "$ETC" "$UPD_DIR"
		testing || userdel "$USER_NAME" 2>/dev/null || true
	else
		log "Kept data in $DATA (use --purge to delete it)"
	fi
	exit 0
fi

# ---------------------------------------------------------------- arch & deps
case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) die "unsupported architecture: $(uname -m)" ;;
esac

need=()
if [ -z "$LOCAL_BIN" ]; then
	command -v curl >/dev/null || need+=(curl)
	command -v jq >/dev/null || need+=(jq)
	[ -e /etc/ssl/certs/ca-certificates.crt ] || need+=(ca-certificates)
fi
if [ ${#need[@]} -gt 0 ]; then
	if command -v apt-get >/dev/null && ! testing; then
		log "Installing ${need[*]}"
		apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "${need[@]}" >/dev/null
	else
		die "missing: ${need[*]}"
	fi
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# ---------------------------------------------------------------- fetch binary
if [ -n "$LOCAL_BIN" ]; then
	[ -f "$LOCAL_BIN" ] || die "no such file: $LOCAL_BIN"
	cp "$LOCAL_BIN" "$TMP/casadash"
	chmod +x "$TMP/casadash"
	"$TMP/casadash" --version >/dev/null 2>&1 || die "$LOCAL_BIN is not a CasaDash binary for this machine ($ARCH)"
else
	api=(-fsSL -H "Accept: application/vnd.github+json")
	[ -n "${GITHUB_TOKEN:-}" ] && api+=(-H "Authorization: Bearer $GITHUB_TOKEN")
	if [ "$VERSION" = latest ]; then rel_url="https://api.github.com/repos/$REPO/releases/latest"
	else rel_url="https://api.github.com/repos/$REPO/releases/tags/$VERSION"; fi

	log "Looking up release $VERSION of $REPO"
	if ! curl "${api[@]}" "$rel_url" -o "$TMP/release.json"; then
		[ -z "${GITHUB_TOKEN:-}" ] && die "release not found (private fork? set GITHUB_TOKEN, or use --binary)"
		die "release not found ($rel_url)"
	fi
	TAG="$(jq -r .tag_name "$TMP/release.json")"

	if [ -x "$BIN" ] && [ "$FORCE" -eq 0 ] && [ "$("$BIN" --version 2>/dev/null || true)" = "$TAG" ]; then
		log "CasaDash $TAG is already installed (use --force to reinstall)"
		INSTALLED_SAME=1
	fi

	if [ -z "${INSTALLED_SAME:-}" ]; then
		asset() { jq -r --arg n "$1" '.assets[] | select(.name==$n) | .url' "$TMP/release.json"; }
		bin_url="$(asset "casadash-linux-$ARCH")"
		sum_url="$(asset SHA256SUMS)"
		[ -n "$bin_url" ] || die "release $TAG has no casadash-linux-$ARCH asset"
		dl=(-fsSL -H "Accept: application/octet-stream")
		[ -n "${GITHUB_TOKEN:-}" ] && dl+=(-H "Authorization: Bearer $GITHUB_TOKEN")

		log "Downloading casadash-linux-$ARCH ($TAG)"
		curl "${dl[@]}" "$bin_url" -o "$TMP/casadash-linux-$ARCH"
		if [ -n "$sum_url" ]; then
			curl "${dl[@]}" "$sum_url" -o "$TMP/SHA256SUMS"
			(cd "$TMP" && grep " casadash-linux-$ARCH\$" SHA256SUMS | sha256sum -c --quiet -) || die "checksum mismatch"
		else
			warn "release has no SHA256SUMS; skipping checksum check"
		fi
		mv "$TMP/casadash-linux-$ARCH" "$TMP/casadash"
		chmod +x "$TMP/casadash"
	fi
fi

# ---------------------------------------------------------------- install
CHANGED=0
FRESH=0
[ -x "$BIN" ] || FRESH=1

if [ "$AGENT" -eq 1 ] && ! testing; then
	getent group docker >/dev/null || die "no 'docker' group here: install Docker first (the agent runs next to Docker)"
	[ -S /var/run/docker.sock ] || warn "/var/run/docker.sock not found; is Docker running?"
fi

if ! testing && ! id "$USER_NAME" >/dev/null 2>&1; then
	log "Creating system user $USER_NAME"
	useradd --system --home-dir /var/lib/casadash --no-create-home --shell /usr/sbin/nologin "$USER_NAME"
fi

mkdir -p "$(dirname "$BIN")" "$(dirname "$UNIT")" "$ETC" "$DATA"
testing || chown "$USER_NAME:$USER_NAME" "$DATA"
chmod 0750 "$DATA"

if [ -f "$TMP/casadash" ]; then
	install -m 0755 "$TMP/casadash" "$BIN.new"
	mv -f "$BIN.new" "$BIN" # atomic replace, safe while running
	CHANGED=1
	log "Installed $("$BIN" --version) to $BIN"
fi

# ---------------------------------------------------------------- agent mode
if [ "$AGENT" -eq 1 ]; then
	NEW_TOKEN=""
	if [ ! -f "$AGENT_ENV" ]; then
		NEW_TOKEN="$("$BIN" token)"
		(
			umask 077
			printf '%s\n' \
				"# CasaDash agent. Restart after changes: systemctl restart casadash-agent" \
				"CASADASH_AGENT_ADDR=:${PORT:-9380}" \
				"CASADASH_AGENT_TOKEN=$NEW_TOKEN" >"$AGENT_ENV"
		)
		chmod 0600 "$AGENT_ENV" # read by systemd (root) only
		CHANGED=1
	elif [ -n "$PORT" ] && ! grep -qx "CASADASH_AGENT_ADDR=:$PORT" "$AGENT_ENV"; then
		sed -i "s/^CASADASH_AGENT_ADDR=.*/CASADASH_AGENT_ADDR=:$PORT/" "$AGENT_ENV"
		CHANGED=1
	fi
	agent_unit_file >"$AGENT_UNIT.new"
	if ! cmp -s "$AGENT_UNIT.new" "$AGENT_UNIT" 2>/dev/null; then
		mv -f "$AGENT_UNIT.new" "$AGENT_UNIT"
		systemctl_ daemon-reload
		CHANGED=1
	else
		rm -f "$AGENT_UNIT.new"
	fi
	if [ "$CHANGED" -eq 1 ]; then
		systemctl_ enable --quiet casadash-agent.service
		systemctl_ restart casadash-agent.service
	else
		systemctl_ enable --quiet --now casadash-agent.service
	fi
	if ! testing; then
		sleep 1
		if ! systemctl is-active --quiet casadash-agent.service; then
			journalctl -u casadash-agent.service -n 20 --no-pager >&2 || true
			die "the agent failed to start (see the log above)"
		fi
	fi
	port="$(sed -n 's/^CASADASH_AGENT_ADDR=.*:\([0-9]*\)$/\1/p' "$AGENT_ENV")"
	ip="$( (hostname -I 2>/dev/null || true) | awk '{print $1}')"
	log "CasaDash agent is running. In CasaDash -> Settings -> Docker add:"
	log "  Agent URL:   http://${ip:-<this-host-ip>}:${port:-9380}"
	if [ -n "$NEW_TOKEN" ]; then
		log "  Agent token: $NEW_TOKEN"
		log "(stored in $AGENT_ENV; this is the only time it is printed)"
	else
		log "  Agent token: unchanged (see $AGENT_ENV)"
	fi
	warn "allow port ${port:-9380} only from the CasaDash machine (firewall)"
	exit 0
fi

if [ ! -f "$ETC/casadash.env" ]; then
	cat >"$ETC/casadash.env" <<EOF
# CasaDash settings. Restart after changes: systemctl restart casadash
CASADASH_ADDR=:${PORT:-3000}
CASADASH_DATA=/var/lib/casadash
# Set to 1 when CasaDash is served over HTTPS (e.g. behind Nginx Proxy Manager):
#CASADASH_SECURE_COOKIE=1
# Disk shown in the host widget:
#CASADASH_DISK=/
EOF
	chmod 0644 "$ETC/casadash.env"
	CHANGED=1
elif [ -n "$PORT" ] && ! grep -qx "CASADASH_ADDR=:$PORT" "$ETC/casadash.env"; then
	sed -i "s/^CASADASH_ADDR=.*/CASADASH_ADDR=:$PORT/" "$ETC/casadash.env"
	CHANGED=1
fi

unit_file >"$UNIT.new"
if ! cmp -s "$UNIT.new" "$UNIT" 2>/dev/null; then
	mv -f "$UNIT.new" "$UNIT"
	systemctl_ daemon-reload
	CHANGED=1
else
	rm -f "$UNIT.new"
fi

# updating from the dashboard: a root unit, started through a path unit
# when the (sandboxed) dashboard writes an update request
mkdir -p "$UPD_DIR"
chmod 0755 "$UPD_DIR" # root-owned: status readable by the dashboard, backups inside are 0700
update_unit_file >"$UPD_UNIT.new"
update_path_file >"$UPD_PATH.new"
if ! cmp -s "$UPD_UNIT.new" "$UPD_UNIT" 2>/dev/null || ! cmp -s "$UPD_PATH.new" "$UPD_PATH" 2>/dev/null; then
	mv -f "$UPD_UNIT.new" "$UPD_UNIT"
	mv -f "$UPD_PATH.new" "$UPD_PATH"
	systemctl_ daemon-reload
else
	rm -f "$UPD_UNIT.new" "$UPD_PATH.new"
fi
touch "$UPD_DIR/enabled"
systemctl_ enable --quiet --now casadash-update.path

if [ "$CHANGED" -eq 1 ]; then
	systemctl_ enable --quiet casadash.service
	systemctl_ restart casadash.service
else
	systemctl_ enable --quiet --now casadash.service # make sure it's running
fi

if ! testing; then
	sleep 1
	if ! systemctl is-active --quiet casadash.service; then
		journalctl -u casadash.service -n 20 --no-pager >&2 || true
		die "CasaDash failed to start (see the log above)"
	fi
fi

port="$(sed -n 's/^CASADASH_ADDR=.*:\([0-9]*\)$/\1/p' "$ETC/casadash.env")"
ip="$( (hostname -I 2>/dev/null || true) | awk '{print $1}')"
if [ "$CHANGED" -eq 0 ]; then
	log "Nothing to do. CasaDash is running at http://${ip:-<lxc-ip>}:${port:-3000}"
elif [ "$FRESH" -eq 1 ]; then
	log "Done! Open http://${ip:-<lxc-ip>}:${port:-3000} and set the admin password."
else
	log "Updated. CasaDash is running at http://${ip:-<lxc-ip>}:${port:-3000}"
fi
