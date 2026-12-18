#!/usr/bin/env bash
set -euo pipefail

# Raah-Daro (راه درو) Single-Command Installer & Migration Setup
# Works offline or from a local `git clone`. Never runs `curl | bash`,
# never auto-modifies host firewall rules, and never changes sysctl silently.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_DEST="/usr/local/bin/raah-daro"
DATA_DIR="/var/lib/raah-daro"
ENV_DIR="/etc/raah-daro"
SYSTEMD_DIR="/etc/systemd/system"
SERVICE_USER="raah-daro"
SERVICE_GROUP="raah-daro"

MODE=""
BIN_SRC=""
BACKUP_FILE=""
CONFIG_BACKUP_FILE=""
PASS_ENV=""
YES_FLAG=0
SKIP_PANEL=0
SKIP_BOT=0
PANEL_MODE=""
PANEL_LISTEN=""
PANEL_PATH=""
PANEL_USER=""
PANEL_PASS=""
PANEL_TLS=""
PANEL_CERT=""
PANEL_KEY=""
LISTEN_TCP=""
LISTEN_WSS=""
LISTEN_QUIC=""
CONNECT_EPS=""
PERF_PROFILE="balanced"
POOL_SIZE="1"
TLS_FINGERPRINT="off"
SKIP_DOCTOR=0
ENABLE_ASYMMETRIC=0

usage() {
  cat <<'EOF'
Raah-Daro Installer & Migration Script

Usage:
  sudo ./install.sh [options]

Options:
  --mode <mode>            Setup mode:
                             fresh-iran     Initialize Iran (primary) node + daemon.env + optional panel
                             fresh-kharej   Initialize Kharej (secondary) node + daemon.env + optional bot
                             restore        Install & restore node state from .rdbak archive
                             upgrade-only   Upgrade binary & systemd units, keep existing config
  --bin <path>             Use a precompiled raah-daro binary instead of building
  --backup <path.rdbak>    Backup archive for --mode restore
  --config-backup <path>   Optional .tar.gz containing daemon.env / panel.env / bot.env
  --bin-dest <path>        Binary destination (default: /usr/local/bin/raah-daro)
  --data-dir <path>        Node state directory (default: /var/lib/raah-daro)
  --env-dir <path>         Environment file directory (default: /etc/raah-daro)
  --panel-mode <mode>      Optional Web Panel mode: readonly | interactive
  --panel-listen <addr>    Web Panel bind address (e.g. 0.0.0.0:24580, random, or 127.0.0.1:8088)
  --panel-path <path>      Secret Web Panel URL path prefix (e.g. /rd-panel/ or random)
  --panel-user <user>      Web Panel admin username (default: admin)
  --panel-pass <pass>      Web Panel admin password (random generated if omitted externally)
  --panel-tls <mode>       Web Panel TLS mode: auto | custom | off (default: auto for external)
  --panel-cert <path>      Custom TLS certificate PEM path (with --panel-tls custom)
  --panel-key <path>       Custom TLS private key PEM path (with --panel-tls custom)
  --listen-tcp <addr>      Tunnel TCP-TLS session listen bind (e.g. 0.0.0.0:19443)
  --listen-wss <addr>      Tunnel WSS-TLS session listen bind (e.g. 0.0.0.0:19444/rd-ws)
  --listen-quic <addr>     Tunnel QUIC mTLS UDP listen bind (e.g. 0.0.0.0:19445)
  --connect <endpoints>    Comma-separated outbound tunnel endpoints (incl. wss://, quic://)
  --perf-profile <mode>    Data-plane tuning profile: balanced | low-latency | high-throughput
  --pool-size <1-16>       Parallel outbound sessions per --connect target (1..16)
  --tls-fingerprint <fp>   ClientHello mimicry (tcp-tls/wss-tls): off | chrome | firefox | ios | random
  --skip-panel             Do not configure/enable raah-daro-panel service
  --skip-bot               Do not prompt for/enable raah-daro-bot service
  --skip-doctor            Skip final doctor diagnostic check
  --yes, -y                Accept defaults non-interactively
  -h, --help               Show this help message

Interactive launch:
  Run `sudo ./install.sh` without flags for the streamlined setup wizard.
  After installation, simply type `sudo raah-daro` to open the terminal control panel.
EOF
}

RD_C_RESET=""
RD_C_CYAN=""
RD_C_BOLD=""
RD_C_MUTED=""
RD_C_GREEN=""
RD_C_YELLOW=""
RD_C_RED=""
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-}" != "dumb" ]; then
  RD_C_RESET=$'\033[0m'
  RD_C_CYAN=$'\033[1;36m'
  RD_C_BOLD=$'\033[1;97m'
  RD_C_MUTED=$'\033[90m'
  RD_C_GREEN=$'\033[92m'
  RD_C_YELLOW=$'\033[93m'
  RD_C_RED=$'\033[91m'
fi

log_info()  { printf '%s•%s %s\n' "$RD_C_CYAN" "$RD_C_RESET" "$*"; }
log_ok()    { printf '%s✓ %s%s\n' "$RD_C_GREEN" "$*" "$RD_C_RESET"; }
log_warn()  { printf '%s▲ %s%s\n' "$RD_C_YELLOW" "$*" "$RD_C_RESET" >&2; }
log_err()   { printf '%s✕ %s%s\n' "$RD_C_RED" "$*" "$RD_C_RESET" >&2; }

prompt_input() {
  local prompt="$1"
  local def_val="${2:-}"
  local ans=""
  if [ "$YES_FLAG" -eq 1 ]; then
    printf '%s' "$def_val"
    return 0
  fi
  if [ -n "$def_val" ]; then
    printf '  %s▸%s %s %s[%s]%s: ' "$RD_C_CYAN" "$RD_C_RESET" "$prompt" "$RD_C_MUTED" "$def_val" "$RD_C_RESET" >&2
  else
    printf '  %s▸%s %s: ' "$RD_C_CYAN" "$RD_C_RESET" "$prompt" >&2
  fi
  IFS= read -r ans || true
  if [ -z "$ans" ]; then
    ans="$def_val"
  fi
  printf '%s' "$ans"
}

prompt_secret() {
  local prompt="$1"
  local ans=""
  printf '%s: ' "$prompt" >&2
  if [ -t 0 ]; then
    IFS= read -r -s ans || true
    printf '\n' >&2
  else
    IFS= read -r ans || true
  fi
  printf '%s' "$ans"
}

prompt_confirm() {
  local prompt="$1"
  local def="${2:-N}"
  local ans=""
  if [ "$YES_FLAG" -eq 1 ]; then
    [ "$def" = "Y" ]
    return $?
  fi
  local hint="[y/N]"
  [ "$def" = "Y" ] && hint="[Y/n]"
  printf '%s %s: ' "$prompt" "$hint" >&2
  IFS= read -r ans || true
  ans="$(printf '%s' "$ans" | tr '[:upper:]' '[:lower:]')"
  if [ -z "$ans" ]; then
    [ "$def" = "Y" ]
    return $?
  fi
  [ "$ans" = "y" ] || [ "$ans" = "yes" ]
}

run_as_service_user() {
  if command -v runuser >/dev/null 2>&1; then
    runuser -u "$SERVICE_USER" -- "$@"
  elif command -v sudo >/dev/null 2>&1; then
    sudo -u "$SERVICE_USER" --preserve-env=RAAH_DARO_BACKUP_PASSPHRASE,RAAH_DARO_BOT_TOKEN "$@"
  else
    su -s /bin/sh "$SERVICE_USER" -c 'exec "$@"' _ "$@"
  fi
}

gen_token() {
  dd if=/dev/urandom bs=24 count=1 2>/dev/null | base64 | tr '+/' '-_' | tr -d '=\n'
}

parse_args() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --mode)
        MODE="${2:?--mode requires a value}"; shift 2 ;;
      --bin)
        BIN_SRC="${2:?--bin requires a path}"; shift 2 ;;
      --backup)
        BACKUP_FILE="${2:?--backup requires a path}"; shift 2 ;;
      --config-backup)
        CONFIG_BACKUP_FILE="${2:?--config-backup requires a path}"; shift 2 ;;
      --bin-dest)
        BIN_DEST="${2:?--bin-dest requires a path}"; shift 2 ;;
      --data-dir)
        DATA_DIR="${2:?--data-dir requires a path}"; shift 2 ;;
      --env-dir)
        ENV_DIR="${2:?--env-dir requires a path}"; shift 2 ;;
      --panel-mode)
        PANEL_MODE="${2:?--panel-mode requires readonly or interactive}"; shift 2 ;;
      --panel-listen)
        PANEL_LISTEN="${2:?--panel-listen requires address or random}"; shift 2 ;;
      --panel-path)
        PANEL_PATH="${2:?--panel-path requires path or random}"; shift 2 ;;
      --panel-user)
        PANEL_USER="${2:?--panel-user requires username}"; shift 2 ;;
      --panel-pass)
        PANEL_PASS="${2:?--panel-pass requires password}"; shift 2 ;;
      --panel-tls)
        PANEL_TLS="${2:?--panel-tls requires auto|custom|off}"; shift 2 ;;
      --panel-cert)
        PANEL_CERT="${2:?--panel-cert requires certificate path}"; shift 2 ;;
      --panel-key)
        PANEL_KEY="${2:?--panel-key requires key path}"; shift 2 ;;
      --listen-tcp)
        LISTEN_TCP="${2:?--listen-tcp requires bind address}"; shift 2 ;;
      --listen-wss)
        LISTEN_WSS="${2:?--listen-wss requires bind address}"; shift 2 ;;
      --listen-quic)
        LISTEN_QUIC="${2:?--listen-quic requires UDP bind address}"; shift 2 ;;
      --connect)
        CONNECT_EPS="${2:?--connect requires endpoint list}"; shift 2 ;;
      --perf-profile)
        PERF_PROFILE="${2:?--perf-profile requires balanced|low-latency|high-throughput}"; shift 2 ;;
      --pool-size)
        POOL_SIZE="${2:?--pool-size requires integer 1..16}"; shift 2 ;;
      --tls-fingerprint)
        TLS_FINGERPRINT="${2:?--tls-fingerprint requires off|chrome|firefox|ios|random}"; shift 2 ;;
      --skip-panel)
        SKIP_PANEL=1; shift ;;
      --skip-bot)
        SKIP_BOT=1; shift ;;
      --skip-doctor)
        SKIP_DOCTOR=1; shift ;;
      --enable-asymmetric)
        ENABLE_ASYMMETRIC=1; shift ;;
      --yes|-y)
        YES_FLAG=1; shift ;;
      -h|--help)
        usage; exit 0 ;;
      *)
        log_err "Unknown option: $1"
        usage >&2
        exit 2 ;;
    esac
  done
}

require_root() {
  if [ "${EUID:-$(id -u)}" -ne 0 ]; then
    log_err "Please run as root (e.g., sudo $0)."
    exit 1
  fi
}

check_host_platform() {
  local os arch
  os="$(uname -s)"
  arch="$(uname -m)"
  if [ "$os" != "Linux" ]; then
    log_err "This installer targets Linux servers (detected: $os)."
    exit 1
  fi
  case "$arch" in
    x86_64|amd64)  HOST_ARCH="amd64" ;;
    aarch64|arm64) HOST_ARCH="arm64" ;;
    armv7l)        HOST_ARCH="armv7" ;;
    *)             HOST_ARCH="$arch" ;;
  esac
  log_info "Detected host: Linux ($HOST_ARCH)"
}

ensure_service_user_and_dirs() {
  if ! getent group "$SERVICE_GROUP" >/dev/null 2>&1; then
    groupadd --system "$SERVICE_GROUP"
    log_ok "Created system group '$SERVICE_GROUP'"
  fi
  if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
    useradd --system --gid "$SERVICE_GROUP" --home-dir "$DATA_DIR" --create-home --shell /usr/sbin/nologin "$SERVICE_USER"
    log_ok "Created non-root system user '$SERVICE_USER'"
  fi
  install -d -m 0700 -o "$SERVICE_USER" -g "$SERVICE_GROUP" "$DATA_DIR"
  install -d -m 0750 -o root -g "$SERVICE_GROUP" "$ENV_DIR"
}

resolve_or_build_binary() {
  if [ -x /usr/local/go/bin/go ] && ! command -v go >/dev/null 2>&1; then
    export PATH="/usr/local/go/bin:${PATH}"
  fi
  local candidate=""
  if [ -n "$BIN_SRC" ]; then
    if [ ! -f "$BIN_SRC" ]; then
      log_err "Specified binary not found: $BIN_SRC"
      exit 1
    fi
    chmod +x "$BIN_SRC"
    if ! "$BIN_SRC" version >/dev/null 2>&1; then
      log_err "Specified binary failed sanity check ($BIN_SRC version)."
      exit 1
    fi
    candidate="$BIN_SRC"
  else
    local local_bin=""
    if [ -x "${SCRIPT_DIR}/raah-daro" ] && "${SCRIPT_DIR}/raah-daro" version >/dev/null 2>&1; then
      log_info "Using precompiled standalone binary: ${SCRIPT_DIR}/raah-daro"
      candidate="${SCRIPT_DIR}/raah-daro"
    elif [ -x "${SCRIPT_DIR}/bin/raah-daro" ] && "${SCRIPT_DIR}/bin/raah-daro" version >/dev/null 2>&1; then
      log_info "Using existing precompiled binary: ${SCRIPT_DIR}/bin/raah-daro"
      candidate="${SCRIPT_DIR}/bin/raah-daro"
    elif [ -f "${SCRIPT_DIR}/go.mod" ] && command -v go >/dev/null 2>&1; then
      local_bin="${SCRIPT_DIR}/bin/raah-daro"
      if [ -x "$local_bin" ] && "$local_bin" version >/dev/null 2>&1; then
        if [ "$YES_FLAG" -eq 1 ] || prompt_confirm "Found existing ./bin/raah-daro and Go toolchain. Rebuild from source cleanly?" "Y"; then
          log_info "Building raah-daro with $(go version)..."
          (cd "$SCRIPT_DIR" && make build)
        fi
      else
        log_info "Building raah-daro with $(go version)..."
        (cd "$SCRIPT_DIR" && make build)
      fi
      candidate="$local_bin"
    elif [ -x "${SCRIPT_DIR}/bin/raah-daro" ] && "${SCRIPT_DIR}/bin/raah-daro" version >/dev/null 2>&1; then
      log_info "Using existing precompiled binary: ${SCRIPT_DIR}/bin/raah-daro"
      candidate="${SCRIPT_DIR}/bin/raah-daro"
    else
      log_warn "Go toolchain is not installed and no working ./bin/raah-daro was found."
      if [ "$YES_FLAG" -eq 0 ] && [ -f "${SCRIPT_DIR}/go.mod" ] && command -v apt-get >/dev/null 2>&1; then
        if prompt_confirm "Install 'golang-go' + 'make' via apt-get to compile from source?" "N"; then
          apt-get update -y
          DEBIAN_FRONTEND=noninteractive apt-get install -y golang-go make
          (cd "$SCRIPT_DIR" && make build)
          candidate="$local_bin"
        fi
      fi
      if [ -z "$candidate" ] && [ "$YES_FLAG" -eq 0 ]; then
        local manual_bin
        manual_bin="$(prompt_input "Enter path to precompiled raah-daro Linux/$HOST_ARCH binary (or leave blank to abort)" "")"
        if [ -n "$manual_bin" ] && [ -f "$manual_bin" ]; then
          chmod +x "$manual_bin"
          if "$manual_bin" version >/dev/null 2>&1; then
            candidate="$manual_bin"
          fi
        fi
      fi
      if [ -z "$candidate" ]; then
        log_err "Cannot obtain runnable raah-daro binary. Install Go >= 1.22, or pass --bin <path-to-binary>."
        exit 1
      fi
    fi
  fi

  install -d -m 0755 "$(dirname "$BIN_DEST")"
  if [ -f "$BIN_DEST" ]; then
    cp -f "$BIN_DEST" "${BIN_DEST}.bak"
    chmod 0755 "${BIN_DEST}.bak"
  fi
  local tmp_bin="${BIN_DEST}.tmp.$$"
  install -m 0755 "$candidate" "$tmp_bin"
  mv -f "$tmp_bin" "$BIN_DEST"
  local shortcut
  shortcut="$(dirname "$BIN_DEST")/rd"
  if [ ! -e "$shortcut" ] && [ ! -L "$shortcut" ]; then
    ln -s "$(basename "$BIN_DEST")" "$shortcut" || log_warn "Could not create $shortcut"
  fi
  log_ok "Installed $BIN_DEST ($("$BIN_DEST" version))"
}

install_systemd_units() {
  if ! command -v systemctl >/dev/null 2>&1; then
    log_warn "systemctl not found; skipping systemd unit installation."
    return 0
  fi

  local units=(
    "raah-daro.service"
    "raah-daro-panel.service"
    "raah-daro-bot.service"
    "raah-daro@.service"
  )
  for u in "${units[@]}"; do
    local src="${SCRIPT_DIR}/deploy/${u}"
    local dst="${SYSTEMD_DIR}/${u}"
    local tmp_u="${dst}.tmp.$$"
    if [ -f "$src" ]; then
      sed \
        -e "s|/usr/local/bin/raah-daro|${BIN_DEST}|g" \
        -e "s|/var/lib/raah-daro|${DATA_DIR}|g" \
        -e "s|/etc/raah-daro|${ENV_DIR}|g" \
        "$src" > "$tmp_u"
    else
      # Standalone fallback when deploy/ folder is omitted (packed release bundle)
      case "$u" in
        raah-daro.service)
          cat <<EOF > "$tmp_u"
[Unit]
Description=Raah-Daro Resilient Tunnel Daemon
Documentation=https://github.com/raah-daro
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_GROUP}
WorkingDirectory=${DATA_DIR}
StateDirectory=raah-daro
StateDirectoryMode=0700
Environment=GOMEMLIMIT=200MiB
EnvironmentFile=${ENV_DIR}/daemon.env
ExecStart=${BIN_DEST} daemon --dir ${DATA_DIR} \$RAAH_DARO_ARGS
Restart=on-failure
RestartSec=3s
TimeoutStopSec=15s
MemoryMax=256M
MemoryHigh=192M
CPUQuota=150%
TasksMax=256
LimitNOFILE=65536
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=${DATA_DIR}
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0077
StandardOutput=journal
StandardError=journal
SyslogIdentifier=raah-daro

[Install]
WantedBy=multi-user.target
EOF
          ;;
        raah-daro-panel.service)
          cat <<EOF > "$tmp_u"
[Unit]
Description=Raah-Daro Web Monitoring Panel
Documentation=https://github.com/raah-daro
After=network-online.target raah-daro.service
Wants=raah-daro.service

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_GROUP}
WorkingDirectory=${DATA_DIR}
StateDirectory=raah-daro
StateDirectoryMode=0700
Environment=GOMEMLIMIT=64MiB
EnvironmentFile=-${ENV_DIR}/panel.env
ExecStart=${BIN_DEST} panel --dir ${DATA_DIR} \$RAAH_DARO_PANEL_ARGS
Restart=always
RestartSec=3s
TimeoutStopSec=10s
MemoryMax=96M
MemoryHigh=72M
CPUQuota=25%
TasksMax=64
LimitNOFILE=1024
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=${DATA_DIR}
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
CapabilityBoundingSet=CAP_NET_BIND_SERVICE CAP_NET_RAW
AmbientCapabilities=CAP_NET_BIND_SERVICE CAP_NET_RAW
UMask=0077
StandardOutput=journal
StandardError=journal
SyslogIdentifier=raah-daro-panel

[Install]
WantedBy=multi-user.target
EOF
          ;;
        raah-daro-bot.service)
          cat <<EOF > "$tmp_u"
[Unit]
Description=Raah-Daro Independent Telegram Alert Bot (Kharej Server)
Documentation=https://github.com/raah-daro
After=network-online.target raah-daro.service
Wants=network-online.target raah-daro.service

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_GROUP}
WorkingDirectory=${DATA_DIR}
StateDirectory=raah-daro
StateDirectoryMode=0700
Environment=GOMEMLIMIT=48MiB
EnvironmentFile=-${ENV_DIR}/bot.env
ExecStart=${BIN_DEST} bot run --dir ${DATA_DIR} --quiet
Restart=on-failure
RestartSec=5s
TimeoutStopSec=10s
MemoryMax=64M
MemoryHigh=48M
CPUQuota=25%
TasksMax=64
LimitNOFILE=1024
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=${DATA_DIR}
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0077
StandardOutput=journal
StandardError=journal
SyslogIdentifier=raah-daro-bot

[Install]
WantedBy=multi-user.target
EOF
          ;;
        *)
          continue ;;
      esac
    fi
    chmod 0644 "$tmp_u"
    mv -f "$tmp_u" "$dst"
    log_ok "Installed unit: $dst"
  done
  if [ "$ENABLE_ASYMMETRIC" -eq 1 ]; then
    mkdir -p "${SYSTEMD_DIR}/raah-daro.service.d"
    cat <<'EOF' > "${SYSTEMD_DIR}/raah-daro.service.d/asymmetric.conf"
[Service]
CapabilityBoundingSet=CAP_NET_RAW
AmbientCapabilities=CAP_NET_RAW
EOF
    chmod 0644 "${SYSTEMD_DIR}/raah-daro.service.d/asymmetric.conf"
    log_ok "Installed CAP_NET_RAW drop-in: ${SYSTEMD_DIR}/raah-daro.service.d/asymmetric.conf"
  fi
  systemctl daemon-reload
}

fix_data_ownership() {
  chown -R "${SERVICE_USER}:${SERVICE_GROUP}" "$DATA_DIR"
  chmod 0700 "$DATA_DIR"
  if [ -d "$ENV_DIR" ]; then
    chown root:"$SERVICE_GROUP" "$ENV_DIR"
    chmod 0750 "$ENV_DIR"
    find "$ENV_DIR" -maxdepth 1 -type f -name '*.env*' -exec chown root:"$SERVICE_GROUP" {} + -exec chmod 0640 {} +
  fi
}

write_env_file() {
  local path="$1"
  local content="$2"
  if [ -f "$path" ]; then
    cp -f "$path" "${path}.bak"
    chown root:"$SERVICE_GROUP" "${path}.bak"
    chmod 0640 "${path}.bak"
  fi
  local tmp="${path}.tmp.$$"
  printf '%s\n' "$content" > "$tmp"
  chown root:"$SERVICE_GROUP" "$tmp"
  chmod 0640 "$tmp"
  mv -f "$tmp" "$path"
}

init_node_identity() {
  local role="$1"
  if [ -f "${DATA_DIR}/node.json" ]; then
    log_info "Node identity already present in ${DATA_DIR}/node.json (preserving existing keys)."
    fix_data_ownership
    return 0
  fi
  run_as_service_user "$BIN_DEST" init --dir "$DATA_DIR" --role "$role"
  fix_data_ownership
  log_ok "Initialized node identity ($role) in $DATA_DIR"
}

configure_daemon_env_interactive() {
  local role="$1"
  local env_file="${ENV_DIR}/daemon.env"
  if [ -f "$env_file" ] && [ "$YES_FLAG" -eq 0 ]; then
    if ! prompt_confirm "$env_file already exists. Reconfigure tunnel endpoints?" "N"; then
      return 0
    fi
  fi

  local listen_tcp="${LISTEN_TCP}" listen_wss="${LISTEN_WSS}" listen_quic="${LISTEN_QUIC}" connect_eps="${CONNECT_EPS}"
  local stealth="decoy" decoy_title="EdgeGateway" frag="24-64" frag_delay="500us-2ms" sni=""
  local tls_fp="${TLS_FINGERPRINT}" perf_profile="${PERF_PROFILE}" pool_size="${POOL_SIZE}"
  if [ "$role" = "primary" ]; then
    if [ -z "$listen_tcp" ] && [ -z "$listen_wss" ] && [ -z "$listen_quic" ]; then
      listen_tcp="$(prompt_input "TCP-TLS session listen bind" "0.0.0.0:19443")"
      listen_wss="$(prompt_input "WSS-TLS session listen bind (blank to skip)" "0.0.0.0:19444/rd-ws")"
      listen_quic="$(prompt_input "QUIC mTLS UDP session listen bind (e.g. 0.0.0.0:19445, blank to skip)" "")"
    elif [ "$YES_FLAG" -eq 0 ]; then
      listen_tcp="$(prompt_input "TCP-TLS session listen bind (blank to skip)" "$listen_tcp")"
      listen_wss="$(prompt_input "WSS-TLS session listen bind (blank to skip)" "$listen_wss")"
      listen_quic="$(prompt_input "QUIC mTLS UDP session listen bind (blank to skip)" "$listen_quic")"
    fi
  else
    if [ -z "$connect_eps" ] || [ "$YES_FLAG" -eq 0 ]; then
      connect_eps="$(prompt_input "Iran primary --connect endpoints (e.g. IRAN_IP:19443,wss://IRAN_IP:19444/rd-ws,quic://IRAN_IP:19445)" "$connect_eps")"
    fi
  fi

  if [ "$YES_FLAG" -eq 0 ]; then
    if ! prompt_confirm "Use recommended anti-censorship Decoy+TLS-Fragment preset (decoy + 24-64B)?" "Y"; then
      stealth="$(prompt_input "Stealth profile (off|covert|decoy)" "off")"
      decoy_title=""
      frag=""
      frag_delay=""
      if [ "$stealth" = "decoy" ]; then
        decoy_title="$(prompt_input "Decoy HTTP title for active probes" "EdgeGateway")"
      fi
      if [ "$stealth" = "covert" ] || [ "$stealth" = "decoy" ]; then
        frag="$(prompt_input "TLS ClientHello fragment range ('off' or min-max bytes)" "24-64")"
        [ "$frag" != "off" ] && [ -n "$frag" ] && frag_delay="$(prompt_input "TLS fragment delay range" "500us-2ms")"
        sni="$(prompt_input "Optional SNI camouflage hostname (blank to skip)" "")"
      fi
      tls_fp="$(prompt_input "TLS ClientHello fingerprint mimicry (off|chrome|firefox|ios|random)" "$tls_fp")"
    fi
    if prompt_confirm "Customize performance profile (${perf_profile}) or pool size (${pool_size})?" "N"; then
      perf_profile="$(prompt_input "Performance profile (balanced|low-latency|high-throughput)" "$perf_profile")"
      pool_size="$(prompt_input "Outbound pool size per target (1-16)" "$pool_size")"
    fi
  fi

  local args=""
  [ -n "$listen_tcp" ] && args="${args} --listen ${listen_tcp}"
  [ -n "$listen_wss" ] && args="${args} --listen-wss ${listen_wss}"
  [ -n "$listen_quic" ] && args="${args} --listen-quic ${listen_quic}"
  [ -n "$connect_eps" ] && args="${args} --connect ${connect_eps}"
  if [ -n "$stealth" ] && [ "$stealth" != "off" ]; then
    args="${args} --stealth ${stealth}"
  fi
  if [ -n "$tls_fp" ] && [ "$tls_fp" != "off" ]; then
    args="${args} --tls-fingerprint ${tls_fp}"
  fi
  if [ "$stealth" = "decoy" ] && [ -n "$decoy_title" ]; then
    args="${args} --wss-decoy-title ${decoy_title}"
  fi
  [ -n "$sni" ] && args="${args} --sni ${sni}"
  if [ -n "$frag" ] && [ "$frag" != "off" ]; then
    args="${args} --tls-fragment ${frag}"
    [ -n "$frag_delay" ] && args="${args} --tls-fragment-delay ${frag_delay}"
  fi
  if [ -n "$perf_profile" ] && [ "$perf_profile" != "balanced" ]; then
    args="${args} --perf-profile ${perf_profile}"
  fi
  local max_warm=4
  if [ -n "$pool_size" ] && [ "$pool_size" -gt 1 ] 2>/dev/null; then
    if [ "$pool_size" -gt 16 ]; then
      pool_size=16
    fi
    args="${args} --pool-size ${pool_size}"
    local needed=$((pool_size * 2 + 4))
    [ "$needed" -gt "$max_warm" ] && max_warm="$needed"
  fi
  args="${args} --max-warm-paths ${max_warm}"
  args="${args# }"

  if [ -z "$listen_tcp" ] && [ -z "$listen_wss" ] && [ -z "$listen_quic" ] && [ -z "$connect_eps" ]; then
    log_warn "No --listen, --listen-wss, --listen-quic, or --connect configured yet; writing example template in $env_file."
    if [ -f "${SCRIPT_DIR}/deploy/daemon.env.example" ]; then
      cp -f "${SCRIPT_DIR}/deploy/daemon.env.example" "$env_file"
      chown root:"$SERVICE_GROUP" "$env_file"
      chmod 0640 "$env_file"
    fi
    return 1
  fi

  write_env_file "$env_file" "# Managed by install.sh / raah-daro menu
RAAH_DARO_ARGS=${args}"
  log_ok "Saved $env_file (0640 root:${SERVICE_GROUP})"
  return 0
}

configure_panel_setup() {
  [ "$SKIP_PANEL" -eq 1 ] && return 0
  local panel_env="${ENV_DIR}/panel.env"
  local panel_cfg="${DATA_DIR}/panel-config.json"

  local desired_controls=""
  if [ "$PANEL_MODE" = "interactive" ]; then
    desired_controls="true"
  elif [ "$PANEL_MODE" = "readonly" ]; then
    desired_controls="false"
  fi

  local cli_panel_requested=0
  if [ -n "$PANEL_LISTEN" ] || [ -n "$PANEL_PATH" ] || [ -n "$PANEL_USER" ] || [ -n "$PANEL_PASS" ] || [ -n "$PANEL_TLS" ]; then
    cli_panel_requested=1
  fi

  # Preserve existing modern config unless CLI flags explicitly requested an update.
  if [ -f "$panel_cfg" ] && [ "$cli_panel_requested" -eq 0 ]; then
    log_info "Panel configuration already exists in $panel_cfg (preserving existing access & credentials)."
    if [ -n "$desired_controls" ]; then
      local ctrl_flag=()
      [ "$desired_controls" = "true" ] && ctrl_flag=(--enable-controls)
      "$BIN_DEST" panel init --dir "$DATA_DIR" "${ctrl_flag[@]}" >/dev/null || true
    fi
    fix_data_ownership
    if command -v systemctl >/dev/null 2>&1; then
      systemctl enable --now raah-daro-panel >/dev/null 2>&1 || true
      log_ok "raah-daro-panel is $(systemctl is-active raah-daro-panel 2>/dev/null || echo inactive)"
    fi
    return 0
  fi

  local setup_kind=""
  if [ "$cli_panel_requested" -eq 1 ]; then
    setup_kind="cli"
  elif [ "$YES_FLAG" -eq 1 ] && [ -z "$PANEL_MODE" ]; then
    # Default non-interactive unattended mode preserves minimal loopback panel unless flags supplied.
    setup_kind="local"
  elif [ "$YES_FLAG" -eq 0 ]; then
    printf '\nWeb Panel Access Mode:\n' >&2
    printf '  1) External HTTPS Panel (recommended for headless Linux VPS: random port + secret URL path)\n' >&2
    printf '  2) Localhost SSH-Tunnel Only (127.0.0.1:8088)\n' >&2
    printf '  0) Skip Web Panel setup for now\n' >&2
    local pch
    pch="$(prompt_input "Select Web Panel option" "1")"
    case "$pch" in
      1) setup_kind="external" ;;
      2) setup_kind="local" ;;
      0|s|skip)
        log_info "Skipped Web Panel (configure anytime via 'sudo raah-daro' -> [6])."
        return 0 ;;
      *)
        setup_kind="external" ;;
    esac
  else
    setup_kind="external"
  fi

  if [ "$setup_kind" = "local" ]; then
    if [ -f "$panel_env" ] && grep -qE '^RAAH_DARO_PANEL_TOKEN=.+' "$panel_env" && ! grep -q 'replace-with-strong-random-token' "$panel_env"; then
      log_info "Panel token already configured in $panel_env"
    else
      [ -z "$desired_controls" ] && desired_controls="false"
      local tok
      tok="$(gen_token)"
      write_env_file "$panel_env" "# Raah-Daro Web Monitoring & Management Panel (0640 root:${SERVICE_GROUP})
RAAH_DARO_PANEL_TOKEN=${tok}
RAAH_DARO_PANEL_CONTROLS=${desired_controls}"
      log_ok "Configured loopback $panel_env (controls=${desired_controls})"
      printf '\n  [SECRET] Web Panel Bearer Token (save safely): %s\n\n' "$tok"
    fi
  else
    local init_args=(panel init --dir "$DATA_DIR")
    local listen_val="${PANEL_LISTEN:-random}"
    local path_val="${PANEL_PATH:-random}"
    local user_val="${PANEL_USER:-admin}"
    local pass_val="$PANEL_PASS"
    local tls_val="${PANEL_TLS:-auto}"

    if [ "$setup_kind" = "external" ] && [ "$YES_FLAG" -eq 0 ]; then
      listen_val="$(prompt_input "Panel listen IP:Port (or port / 'random')" "random")"
      path_val="$(prompt_input "Secret panel URL path (or 'random')" "random")"
      user_val="$(prompt_input "Admin username" "$user_val")"
      if [ -z "$pass_val" ]; then
        pass_val="$(prompt_secret "Admin password (min 6 chars; leave blank to auto-generate strong password)")"
      fi
    fi

    if [ -z "$desired_controls" ]; then
      desired_controls="true"
      if [ "$setup_kind" = "external" ] && [ "$YES_FLAG" -eq 0 ]; then
        if ! prompt_confirm "Enable interactive panel management controls?" "Y"; then
          desired_controls="false"
        fi
      fi
    fi

    case "$listen_val" in
      random) init_args+=(--listen 0.0.0.0:0 --random-port) ;;
      *:*)    init_args+=(--listen "$listen_val") ;;
      *)      init_args+=(--listen "0.0.0.0:${listen_val}") ;;
    esac
    if [ "$path_val" = "random" ]; then
      init_args+=(--random-path)
    else
      init_args+=(--base-path "$path_val")
    fi
    init_args+=(--tls-mode "$tls_val")
    [ -n "$PANEL_CERT" ] && init_args+=(--tls-cert "$PANEL_CERT")
    [ -n "$PANEL_KEY" ] && init_args+=(--tls-key "$PANEL_KEY")
    init_args+=(--username "$user_val")
    if [ -n "$pass_val" ]; then
      init_args+=(--password "$pass_val")
    else
      init_args+=(--random-password)
    fi
    if [ "$desired_controls" = "true" ]; then
      init_args+=(--enable-controls)
    fi

    if [ ! -f "$panel_env" ]; then
      write_env_file "$panel_env" "# Raah-Daro Web Monitoring & Management Panel Environment (0640 root:${SERVICE_GROUP})
# Primary settings live in ${panel_cfg}
RAAH_DARO_PANEL_CONTROLS=${desired_controls}"
    fi

    "$BIN_DEST" "${init_args[@]}"
    fix_data_ownership
  fi

  if command -v systemctl >/dev/null 2>&1; then
    systemctl enable --now raah-daro-panel
    log_ok "raah-daro-panel is $(systemctl is-active raah-daro-panel)"
  fi
}

configure_bot_setup() {
  [ "$SKIP_BOT" -eq 1 ] && return 0
  local bot_cfg="${DATA_DIR}/bot.yaml"

  if [ -f "$bot_cfg" ]; then
    log_info "Telegram bot configuration already exists at $bot_cfg (preserving existing keys)."
    if command -v systemctl >/dev/null 2>&1 && [ "$YES_FLAG" -eq 0 ]; then
      if ! grep -qE '^[[:space:]]*enabled:[[:space:]]*(false|no|off)' "$bot_cfg"; then
        if prompt_confirm "Enable and start raah-daro-bot service using existing bot.yaml?" "N"; then
          systemctl enable --now raah-daro-bot
          log_ok "raah-daro-bot is $(systemctl is-active raah-daro-bot)"
        fi
      fi
    fi
    return 0
  fi

  if [ "$YES_FLAG" -eq 1 ]; then
    log_info "Telegram Alert Bot is optional and disabled by default (configure anytime via 'sudo raah-daro menu' -> [7])."
    return 0
  fi

  if ! prompt_confirm "Optional: Configure independent Telegram Alert Bot on this Kharej server?" "N"; then
    log_info "Skipped Telegram Alert Bot (you can enable it anytime via 'sudo raah-daro menu' -> [7])."
    return 0
  fi

  local bot_tok chat_ids
  bot_tok="$(prompt_secret "Telegram Bot Token from @BotFather (leave blank to skip)")"
  if [ -z "$bot_tok" ]; then
    log_info "Skipped Telegram Alert Bot setup."
    return 0
  fi
  chat_ids="$(prompt_input "Allowed owner Telegram Chat IDs (comma-separated integers)" "")"
  if [ -z "$chat_ids" ]; then
    log_warn "No Chat ID supplied; skipping Telegram Alert Bot setup (configure later via 'sudo raah-daro menu' -> [7])."
    return 0
  fi

  export RAAH_DARO_BOT_TOKEN="$bot_tok"
  if run_as_service_user "$BIN_DEST" bot init --dir "$DATA_DIR" --chat-ids "$chat_ids"; then
    unset RAAH_DARO_BOT_TOKEN bot_tok
    fix_data_ownership
    log_ok "Saved 0600 ${bot_cfg}"
    if prompt_confirm "Verify Telegram Bot API connection (getMe) right now?" "Y"; then
      local test_args=(bot test --dir "$DATA_DIR")
      if prompt_confirm "Also send a test notification message to ${chat_ids}?" "N"; then
        test_args+=(--send)
      fi
      run_as_service_user "$BIN_DEST" "${test_args[@]}" || log_warn "Telegram bot API test failed; retry anytime via 'sudo raah-daro menu' -> [7]."
    fi
    if command -v systemctl >/dev/null 2>&1; then
      if prompt_confirm "Enable and start raah-daro-bot service now?" "Y"; then
        systemctl enable --now raah-daro-bot
        log_ok "raah-daro-bot is $(systemctl is-active raah-daro-bot)"
      fi
    fi
  else
    unset RAAH_DARO_BOT_TOKEN bot_tok
    log_warn "Telegram bot initialization failed; configure anytime via 'sudo raah-daro menu' -> [7]."
  fi
}

offer_initial_pairing() {
  local role="$1"
  [ "$YES_FLAG" -eq 1 ] && return 0
  if [ "$role" = "primary" ]; then
    if prompt_confirm "Start one-time pairing listener now so Kharej server can join?" "N"; then
      local bind_p pub_p
      bind_p="$(prompt_input "Pairing listen bind" "0.0.0.0:8443")"
      pub_p="$(prompt_input "Public IP:Port for peer to dial" "$bind_p")"
      run_as_service_user "$BIN_DEST" pair listen --dir "$DATA_DIR" --bind "$bind_p" --public "$pub_p" || true
      fix_data_ownership
    fi
  else
    if prompt_confirm "Do you have a pairing code (RD1-...) to join Iran server right now?" "N"; then
      local pcode
      pcode="$(prompt_input "Paste RD1-... pairing code" "")"
      if [ -n "$pcode" ]; then
        run_as_service_user "$BIN_DEST" pair join --dir "$DATA_DIR" "$pcode" || true
        fix_data_ownership
      fi
    fi
  fi
}

mode_fresh() {
  local role="$1"
  init_node_identity "$role"

  local endpoints_ready=0
  if configure_daemon_env_interactive "$role"; then
    endpoints_ready=1
  fi

  offer_initial_pairing "$role"

  if [ "$endpoints_ready" -eq 1 ] && command -v systemctl >/dev/null 2>&1; then
    if [ "$YES_FLAG" -eq 1 ] || prompt_confirm "Enable and start raah-daro tunnel daemon service now?" "Y"; then
      systemctl enable --now raah-daro
      sleep 1
      log_ok "raah-daro daemon is $(systemctl is-active raah-daro)"
    fi
  else
    log_warn "Configure endpoints in ${ENV_DIR}/daemon.env (or run 'raah-daro menu') before starting raah-daro.service."
  fi

  if [ "$role" = "primary" ]; then
    configure_panel_setup
  elif [ "$SKIP_PANEL" -eq 0 ]; then
    if [ -n "$PANEL_MODE" ]; then
      configure_panel_setup
    elif [ "$YES_FLAG" -eq 0 ] && prompt_confirm "Optional: Also configure local Web Panel on this Kharej server?" "N"; then
      configure_panel_setup
    fi
  fi

  if [ "$role" = "secondary" ]; then
    configure_bot_setup
  fi
}

mode_restore() {
  if [ -z "$BACKUP_FILE" ]; then
    BACKUP_FILE="$(prompt_input "Path to .rdbak backup archive" "")"
  fi
  if [ -z "$BACKUP_FILE" ] || [ ! -f "$BACKUP_FILE" ]; then
    log_err "Backup archive not found: ${BACKUP_FILE:-<empty>}"
    exit 1
  fi

  local pass="${RAAH_DARO_BACKUP_PASSPHRASE:-}"
  if [ -z "$pass" ] && [ "$YES_FLAG" -eq 0 ]; then
    pass="$(prompt_secret "Backup AES-256-GCM passphrase (leave blank if unencrypted)")"
  fi

  if [ -z "$CONFIG_BACKUP_FILE" ] && [ "$YES_FLAG" -eq 0 ]; then
    CONFIG_BACKUP_FILE="$(prompt_input "Optional /etc/raah-daro env tar.gz backup path (blank to skip)" "")"
  fi

  if command -v systemctl >/dev/null 2>&1; then
    for u in raah-daro-bot raah-daro-panel raah-daro; do
      if systemctl is-active --quiet "$u" 2>/dev/null; then
        log_info "Stopping running service $u before restore..."
        systemctl stop "$u"
      fi
    done
  fi

  log_info "Dry-run verifying backup archive $BACKUP_FILE..."
  export RAAH_DARO_BACKUP_PASSPHRASE="$pass"
  run_as_service_user "$BIN_DEST" backup restore --dir "$DATA_DIR" --in "$BACKUP_FILE" --dry-run

  log_info "Restoring node identity, peers, mappings, and policy into $DATA_DIR..."
  run_as_service_user "$BIN_DEST" backup restore --dir "$DATA_DIR" --in "$BACKUP_FILE" --yes
  unset RAAH_DARO_BACKUP_PASSPHRASE pass
  fix_data_ownership
  log_ok "Restored $DATA_DIR cleanly."

  if [ -n "$CONFIG_BACKUP_FILE" ]; then
    if [ ! -f "$CONFIG_BACKUP_FILE" ]; then
      log_warn "Config backup not found: $CONFIG_BACKUP_FILE (skipping)"
    else
      log_info "Restoring environment files safely from $CONFIG_BACKUP_FILE into $ENV_DIR..."
      local stage_dir
      stage_dir="$(mktemp -d)"
      tar -xzf "$CONFIG_BACKUP_FILE" -C "$stage_dir"
      find "$stage_dir" -type f \( -name 'daemon.env' -o -name 'panel.env' -o -name 'bot.env' \) | while IFS= read -r f; do
        local base
        base="$(basename "$f")"
        install -m 0640 -o root -g "$SERVICE_GROUP" "$f" "${ENV_DIR}/${base}"
        log_ok "Restored ${ENV_DIR}/${base}"
      done
      rm -rf "$stage_dir"
    fi
  fi

  fix_data_ownership

  if command -v systemctl >/dev/null 2>&1; then
    if [ -f "${ENV_DIR}/daemon.env" ] && grep -qE '^RAAH_DARO_ARGS=.+' "${ENV_DIR}/daemon.env"; then
      if [ "$YES_FLAG" -eq 1 ] || prompt_confirm "Enable and start raah-daro daemon now?" "Y"; then
        systemctl enable --now raah-daro
        log_ok "raah-daro is $(systemctl is-active raah-daro)"
      fi
    else
      log_warn "No ${ENV_DIR}/daemon.env configured yet; run 'sudo raah-daro menu' -> [2] -> [2] to configure endpoints."
    fi
    if [ "$SKIP_PANEL" -eq 0 ] && [ -f "${ENV_DIR}/panel.env" ]; then
      if [ "$YES_FLAG" -eq 1 ] || prompt_confirm "Enable and start raah-daro-panel service?" "Y"; then
        systemctl enable --now raah-daro-panel
        log_ok "raah-daro-panel is $(systemctl is-active raah-daro-panel)"
      fi
    fi
    if [ "$SKIP_BOT" -eq 0 ] && [ -f "${DATA_DIR}/bot.yaml" ] && ! grep -qE '^[[:space:]]*enabled:[[:space:]]*(false|no|off)' "${DATA_DIR}/bot.yaml"; then
      if [ "$YES_FLAG" -eq 1 ] || prompt_confirm "Enable and start raah-daro-bot service?" "Y"; then
        systemctl enable --now raah-daro-bot
        log_ok "raah-daro-bot is $(systemctl is-active raah-daro-bot)"
      fi
    fi
  fi
}

mode_upgrade_only() {
  fix_data_ownership
  if [ -n "$PANEL_LISTEN" ] || [ -n "$PANEL_PATH" ] || [ -n "$PANEL_USER" ] || [ -n "$PANEL_PASS" ] || [ -n "$PANEL_TLS" ] || [ -n "$PANEL_MODE" ]; then
    configure_panel_setup
  fi
  if command -v systemctl >/dev/null 2>&1; then
    for u in raah-daro raah-daro-panel raah-daro-bot; do
      if systemctl is-active --quiet "$u" 2>/dev/null; then
        if [ "$YES_FLAG" -eq 1 ] || prompt_confirm "Restart running service $u cleanly to use upgraded binary?" "Y"; then
          systemctl restart "$u"
          [ "$u" = "raah-daro" ] && sleep 1
          log_ok "Restarted $u ($(systemctl is-active "$u"))"
        fi
      fi
    done
  fi
}

print_post_install_hints() {
  local daemon_state="not-installed" panel_state="optional/inactive" bot_state="optional/inactive"
  if command -v systemctl >/dev/null 2>&1; then
    daemon_state="$(systemctl is-active raah-daro 2>/dev/null || true)"
    panel_state="$(systemctl is-active raah-daro-panel 2>/dev/null || true)"
    bot_state="$(systemctl is-active raah-daro-bot 2>/dev/null || true)"
    [ -z "$daemon_state" ] && daemon_state="inactive"
    [ -z "$panel_state" ] && panel_state="inactive"
    [ -z "$bot_state" ] && bot_state="inactive"
  fi

  printf '\n%s  ╭─ %sRaah-Daro Setup Summary%s ────────────────────────────────────────────────╮%s\n' "$RD_C_MUTED" "$RD_C_BOLD" "$RD_C_MUTED" "$RD_C_RESET"
  printf '  Binary:       %s\n' "$BIN_DEST"
  printf '  Data Dir:     %s %s(owner: %s:%s, mode 0700)%s\n' "$DATA_DIR" "$RD_C_MUTED" "$SERVICE_USER" "$SERVICE_GROUP" "$RD_C_RESET"
  printf '  Env Dir:      %s %s(mode 0750)%s\n' "$ENV_DIR" "$RD_C_MUTED" "$RD_C_RESET"
  printf '  TUI Menu:     %ssudo raah-daro%s\n' "$RD_C_CYAN" "$RD_C_RESET"
  printf '\n  %sModular Components (optional & toggleable via menu):%s\n' "$RD_C_CYAN" "$RD_C_RESET"
  printf '    • Core Tunnel Daemon (raah-daro):     %s\n' "$daemon_state"
  printf '    • Web Panel (raah-daro-panel):        %s  %s[menu -> 6]%s\n' "$panel_state" "$RD_C_MUTED" "$RD_C_RESET"
  printf '    • Telegram Alert Bot (raah-daro-bot): %s  %s[menu -> 7]%s\n' "$bot_state" "$RD_C_MUTED" "$RD_C_RESET"
  printf '\n'

  if [ "$SKIP_DOCTOR" -eq 0 ] && [ -f "${DATA_DIR}/node.json" ]; then
    log_info "Running read-only node diagnostics (raah-daro doctor)..."
    if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet raah-daro 2>/dev/null; then
      run_as_service_user "$BIN_DEST" doctor --dir "$DATA_DIR" --strict || true
    else
      run_as_service_user "$BIN_DEST" doctor --dir "$DATA_DIR" || true
    fi
  fi

  printf '\n  %s▸ Read-Only Guidance (Never Modified Automatically)%s\n' "$RD_C_CYAN" "$RD_C_RESET"
  printf '  1. Open only your chosen tunnel/ingress ports in your server firewall (e.g. UFW):\n'
  if [ -f "${ENV_DIR}/daemon.env" ]; then
    local args_line
    args_line="$(grep -E '^RAAH_DARO_ARGS=' "${ENV_DIR}/daemon.env" 2>/dev/null | head -n1 || true)"
    [ -n "$args_line" ] && printf '     Active args: %s%s%s\n' "$RD_C_MUTED" "${args_line#RAAH_DARO_ARGS=}" "$RD_C_RESET"
  fi
  printf '     Inspect exact recommended UFW rules in `sudo raah-daro` -> option 9.\n'
  printf '\n  2. Optional Linux TCP BBR tuning command (run manually if desired):\n'
  printf '     cat <<EOF | sudo tee /etc/sysctl.d/99-zz-raah-daro-bbr.conf && sudo sysctl --system\n'
  printf '     net.core.default_qdisc = fq\n'
  printf '     net.ipv4.tcp_congestion_control = bbr\n'
  printf '     EOF\n'
  printf '\n  3. Web Panel Access (view URL / setup external HTTPS via `sudo raah-daro` -> [6]):\n'
  if [ -f "${DATA_DIR}/panel-config.json" ]; then
    printf '     Config: %s/panel-config.json\n' "$DATA_DIR"
  else
    printf '     Localhost fallback: ssh -N -L 8088:127.0.0.1:8088 root@<SERVER_IP> -> http://127.0.0.1:8088/\n'
  fi
  printf '     Terminal Control Panel: simply run %ssudo raah-daro%s in SSH\n' "$RD_C_CYAN" "$RD_C_RESET"
  printf '  %s╰────────────────────────────────────────────────────────────────────────╯%s\n' "$RD_C_MUTED" "$RD_C_RESET"
}

main() {
  parse_args "$@"
  if [ -n "$PANEL_MODE" ] && [ "$PANEL_MODE" != "readonly" ] && [ "$PANEL_MODE" != "interactive" ]; then
    log_err "Unsupported --panel-mode '$PANEL_MODE' (expected readonly|interactive)"
    exit 2
  fi
  case "$PERF_PROFILE" in
    balanced|low-latency|high-throughput) ;;
    *)
      log_err "Unsupported --perf-profile '$PERF_PROFILE' (expected balanced|low-latency|high-throughput)"
      exit 2 ;;
  esac
  if ! [ "$POOL_SIZE" -eq "$POOL_SIZE" ] 2>/dev/null || [ "$POOL_SIZE" -lt 1 ] || [ "$POOL_SIZE" -gt 16 ]; then
    log_err "Unsupported --pool-size '$POOL_SIZE' (expected integer 1..16)"
    exit 2
  fi
  case "$TLS_FINGERPRINT" in
    off|chrome|firefox|ios|random) ;;
    *)
      log_err "Unsupported --tls-fingerprint '$TLS_FINGERPRINT' (expected off|chrome|firefox|ios|random)"
      exit 2 ;;
  esac
  require_root
  check_host_platform

  if [ -z "$MODE" ]; then
    if [ "$YES_FLAG" -eq 1 ]; then
      MODE="upgrade-only"
    else
      printf '\n  %s█▀▀▄ ▄▀▀▄ ▄▀▀▄ █  █    █▀▀▄ ▄▀▀▄ █▀▀▄ ▄▀▀▄%s\n' "$RD_C_CYAN" "$RD_C_RESET"
      printf '  %s█▄▄▀ █▄▄█ █▄▄█ █▀▀█ ━━ █  █ █▄▄█ █▄▄▀ █  █%s\n' "$RD_C_CYAN" "$RD_C_RESET"
      printf '  %s█  █ █  █ █  █ █  █    █▄▄▀ █  █ █  █ ▀▄▄▀%s  %sInteractive Setup%s\n\n' "$RD_C_CYAN" "$RD_C_RESET" "$RD_C_MUTED" "$RD_C_RESET"
      printf '  %s[1]%s Fresh Install — Iran Primary Server\n' "$RD_C_CYAN" "$RD_C_RESET"
      printf '  %s[2]%s Fresh Install — Kharej Secondary Server\n' "$RD_C_CYAN" "$RD_C_RESET"
      printf '  %s[3]%s Migrate / Restore from Encrypted Backup (.rdbak)\n' "$RD_C_CYAN" "$RD_C_RESET"
      printf '  %s[4]%s Upgrade Binary & Systemd Units Only (keep existing state)\n' "$RD_C_CYAN" "$RD_C_RESET"
      printf '  %s[0]%s Cancel\n\n' "$RD_C_MUTED" "$RD_C_RESET"
      local ch
      ch="$(prompt_input "Select installation mode" "1")"
      case "$ch" in
        1) MODE="fresh-iran" ;;
        2) MODE="fresh-kharej" ;;
        3) MODE="restore" ;;
        4) MODE="upgrade-only" ;;
        0|q|quit|exit) log_info "Cancelled."; exit 0 ;;
        *) log_err "Invalid selection: $ch"; exit 2 ;;
      esac
    fi
  fi

  case "$MODE" in
    fresh-iran|fresh-kharej|restore|upgrade-only) ;;
    *)
      log_err "Unsupported --mode '$MODE' (expected fresh-iran|fresh-kharej|restore|upgrade-only)"
      exit 2 ;;
  esac

  ensure_service_user_and_dirs
  resolve_or_build_binary
  install_systemd_units

  case "$MODE" in
    fresh-iran)   mode_fresh "primary" ;;
    fresh-kharej) mode_fresh "secondary" ;;
    restore)      mode_restore ;;
    upgrade-only) mode_upgrade_only ;;
  esac

  print_post_install_hints
}

main "$@"
