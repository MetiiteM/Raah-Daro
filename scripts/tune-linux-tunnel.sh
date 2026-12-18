#!/usr/bin/env bash
# Raah-Daro Linux Tunnel Kernel Tuning Helper (idempotent & non-destructive)
# Configures BBR, Fair Queue pacing, large TCP/UDP socket buffers, and blackhole PMTUD
# without altering firewall/NAT rules.
set -euo pipefail

CONF_PATH="${1:-/etc/sysctl.d/99-raah-daro-tunnel.conf}"

if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
  echo "Error: run as root (e.g. sudo $0)" >&2
  exit 1
fi

mkdir -p "$(dirname "${CONF_PATH}")"
cat > "${CONF_PATH}" <<'EOF'
# Managed by Raah-Daro scripts/tune-linux-tunnel.sh (high-BDP & UDP/QUIC tunnel buffers)
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
net.core.rmem_max = 16777216
net.core.wmem_max = 16777216
net.core.rmem_default = 1048576
net.core.wmem_default = 1048576
net.ipv4.tcp_rmem = 4096 262144 16777216
net.ipv4.tcp_wmem = 4096 262144 16777216
net.ipv4.tcp_mtu_probing = 1
net.ipv4.tcp_slow_start_after_idle = 0
EOF

chmod 0644 "${CONF_PATH}"
sysctl -p "${CONF_PATH}"
echo "[tune-linux-tunnel] Applied ${CONF_PATH} cleanly."
