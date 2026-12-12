#!/usr/bin/env bash
#
# Tocsin installer for Debian/Ubuntu/RHEL-family Linux servers.
#
#   curl -fsSL https://raw.githubusercontent.com/n4od/tocsin-server-monitoring/main/deploy/install.sh | sudo bash
#
# Options:
#   --version vX.Y.Z   Install a specific release (default: latest)
#   --no-start         Install files but do not enable/start the service
#   --uninstall        Remove the service and binary (keeps config and data)
#   -h, --help         Show this help
#
set -euo pipefail

REPO="${TOCSIN_REPO:-n4od/tocsin-server-monitoring}"
BIN="tocsin"
SERVICE="tocsin"
PREFIX="/usr/local"
CONFIG_DIR="/etc/tocsin"
DATA_DIR="/var/lib/tocsin"
SYSTEMD_DIR="/etc/systemd/system"

VERSION="${TOCSIN_VERSION:-}"
START=1
UNINSTALL=0

log()  { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Tocsin installer

Usage: install.sh [options]

  --version vX.Y.Z   Install a specific release (default: latest)
  --no-start         Install files but do not enable/start the service
  --uninstall        Remove the service and binary (keeps config and data)
  -h, --help         Show this help

Environment:
  TOCSIN_VERSION     Same as --version
  TOCSIN_REPO        GitHub repository (default: n4od/tocsin-server-monitoring)
EOF
}

while (($#)); do
  case "$1" in
    --version) VERSION="${2:?--version requires a value}"; shift 2 ;;
    --no-start) START=0; shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

[[ "$(uname -s)" == "Linux" ]] || die "Tocsin currently supports Linux only"
[[ "$(id -u)" -eq 0 ]] || die "run as root, e.g. curl ... | sudo bash"

if [[ "$UNINSTALL" -eq 1 ]]; then
  if command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now "$SERVICE" 2>/dev/null || true
    rm -f "$SYSTEMD_DIR/$SERVICE.service"
    systemctl daemon-reload || true
  fi
  rm -f "$PREFIX/bin/$BIN"
  log "Removed the $SERVICE service and binary."
  log "Kept configuration in $CONFIG_DIR and data in $DATA_DIR."
  exit 0
fi

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"
if [[ "$START" -eq 1 ]]; then
  command -v systemctl >/dev/null 2>&1 || die "systemd is required (or pass --no-start)"
fi

case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  armv7l|armv7) ARCH="armv7" ;;
  *) die "unsupported architecture: $(uname -m)" ;;
esac

if [[ -z "$VERSION" ]]; then
  log "Resolving the latest release"
  VERSION="$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
    "https://github.com/$REPO/releases/latest" | sed -n 's#.*/tag/##p')"
  [[ -n "$VERSION" ]] || die "could not resolve a release; set TOCSIN_VERSION=vX.Y.Z"
fi

VER="${VERSION#v}"
ASSET="${BIN}_${VER}_linux_${ARCH}.tar.gz"
CHECKSUMS="${BIN}_${VER}_checksums.txt"
BASE="https://github.com/$REPO/releases/download/$VERSION"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

log "Downloading $ASSET"
curl -fsSL "$BASE/$ASSET" -o "$TMP/$ASSET" \
  || die "download failed: $BASE/$ASSET (does the release exist?)"
curl -fsSL "$BASE/$CHECKSUMS" -o "$TMP/$CHECKSUMS" \
  || die "checksum download failed: $BASE/$CHECKSUMS"

log "Verifying SHA-256 checksum"
( cd "$TMP" && grep " $ASSET\$" "$CHECKSUMS" | sha256sum -c - >/dev/null ) \
  || die "checksum verification failed — refusing to install"

tar -xzf "$TMP/$ASSET" -C "$TMP"
[[ -f "$TMP/$BIN" ]] || die "archive did not contain the $BIN binary"

log "Installing $BIN $VER ($ARCH)"
install -d -m 0755 "$PREFIX/bin"
install -m 0755 "$TMP/$BIN" "$PREFIX/bin/$BIN"

if ! id -u tocsin >/dev/null 2>&1; then
  log "Creating the tocsin system user"
  useradd --system --home-dir "$DATA_DIR" --no-create-home \
    --shell /usr/sbin/nologin tocsin
fi

install -d -m 0755 "$CONFIG_DIR"
install -d -m 0750 -o tocsin -g tocsin "$DATA_DIR"

if [[ ! -f "$CONFIG_DIR/config.yaml" ]]; then
  log "Writing default configuration to $CONFIG_DIR/config.yaml"
  cat >"$CONFIG_DIR/config.yaml" <<'EOF'
# Tocsin configuration. Every key can also be set with TOCSIN_* env vars.
mode: all-in-one          # hub | agent | all-in-one
data_dir: /var/lib/tocsin
listen: 127.0.0.1:8080

log_level: info           # debug | info | warn | error
log_format: text          # text | json

# Public URL used when generating agent install commands (optional).
public_url: ""

# Automatic HTTPS. Set enabled + acme and point a DNS record at this host.
# Requires ports 80 and 443 to be reachable.
tls:
  enabled: false
  acme: false
  domain: ""
  email: ""
  # Or bring your own certificate:
  cert_file: ""
  key_file: ""
  min_version: "1.2"

# Only used in agent mode. Register the node on the hub with:
#   sudo -u tocsin tocsin node add <name>
agent:
  hub_url: ""
  token: ""
  interval: 10s
  request_timeout: 15s
  insecure_skip_verify: false
  buffer_max_samples: 8640

# How long a node may stay silent before it is marked offline.
hub:
  offline_after: 60s

# Raw samples are kept for 48h, minute rollups for 30d, hourly for 1y.
retention:
  raw: 48h
  minute: 720h
  hour: 8760h
EOF
  chown root:tocsin "$CONFIG_DIR/config.yaml"
  chmod 0640 "$CONFIG_DIR/config.yaml"
else
  log "Keeping existing configuration at $CONFIG_DIR/config.yaml"
fi

log "Installing systemd unit"
cat >"$SYSTEMD_DIR/$SERVICE.service" <<'EOF'
[Unit]
Description=Tocsin server monitoring
Documentation=https://github.com/n4od/tocsin-server-monitoring
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
User=tocsin
Group=tocsin
ExecStart=/usr/local/bin/tocsin run --config /etc/tocsin/config.yaml
Restart=on-failure
RestartSec=5s

# Filesystem layout.
StateDirectory=tocsin
StateDirectoryMode=0750
ConfigurationDirectory=tocsin
ConfigurationDirectoryMode=0755

# Hardening. The collector only needs to read /proc, /sys and the
# filesystem, never to write outside its state directory.
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
ProtectClock=true
ProtectHostname=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
MemoryDenyWriteExecute=true
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM
UMask=0027

# Allow binding :443 for built-in ACME without running as root.
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 "$SYSTEMD_DIR/$SERVICE.service"

if [[ "$START" -eq 1 ]]; then
  log "Enabling and starting $SERVICE"
  systemctl daemon-reload
  systemctl enable "$SERVICE" >/dev/null
  systemctl restart "$SERVICE"

  for _ in $(seq 1 20); do
    if systemctl is-active --quiet "$SERVICE"; then
      break
    fi
    sleep 0.5
  done

  if ! systemctl is-active --quiet "$SERVICE"; then
    warn "service did not become active; recent logs:"
    journalctl -u "$SERVICE" -n 30 --no-pager || true
    exit 1
  fi

  log "Tocsin $VER is running."
  log "Open http://127.0.0.1:8080 (or the address in $CONFIG_DIR/config.yaml)."
  log "For remote access, configure TLS or put Caddy/nginx in front."
  log "Logs: journalctl -u $SERVICE -f"
else
  log "Installed without starting. Enable it with:"
  log "  systemctl daemon-reload && systemctl enable --now $SERVICE"
fi
