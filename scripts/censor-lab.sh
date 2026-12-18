#!/usr/bin/env bash
# Raah-Daro Censorship Simulation Lab (Linux Network Namespaces + tc netem + iptables)
# Simulates realistic filtered-network conditions locally without external servers:
#   ns-iran (10.200.1.2/24) <--> ns-censor (10.200.1.1 / 10.200.2.1) <--> ns-foreign (10.200.2.2/24)
#
# Usage (requires root / CAP_NET_ADMIN):
#   sudo ./scripts/censor-lab.sh setup
#   sudo ./scripts/censor-lab.sh udp-loss        # 30% UDP loss + 60ms jitter + MTU 1360
#   sudo ./scripts/censor-lab.sh quic-block      # Drop raw QUIC UDP/443 while passing udp-obfs
#   sudo ./scripts/censor-lab.sh port-blackhole [PORT] [DELAY_SEC]
#   sudo ./scripts/censor-lab.sh tcp-rst         # Drop/delay TCP to verify 1500ms resume failover
#   sudo ./scripts/censor-lab.sh status
#   sudo ./scripts/censor-lab.sh cleanup
set -euo pipefail

NS_IRAN="rd-iran"
NS_CENSOR="rd-censor"
NS_FOREIGN="rd-foreign"

require_root() {
  if [[ "${EUID}" -ne 0 ]]; then
    echo "Error: run as root (sudo $0 $*)" >&2
    exit 1
  fi
}

cmd_cleanup() {
  for ns in "${NS_IRAN}" "${NS_CENSOR}" "${NS_FOREIGN}"; do
    ip netns del "${ns}" 2>/dev/null || true
  done
  echo "[censor-lab] Cleaned up namespaces."
}

cmd_setup() {
  cmd_cleanup
  ip netns add "${NS_IRAN}"
  ip netns add "${NS_CENSOR}"
  ip netns add "${NS_FOREIGN}"

  ip link add veth-ir type veth peer name veth-c-ir
  ip link add veth-fr type veth peer name veth-c-fr

  ip link set veth-ir netns "${NS_IRAN}"
  ip link set veth-c-ir netns "${NS_CENSOR}"
  ip link set veth-c-fr netns "${NS_CENSOR}"
  ip link set veth-fr netns "${NS_FOREIGN}"

  ip netns exec "${NS_IRAN}" ip addr add 10.200.1.2/24 dev veth-ir
  ip netns exec "${NS_IRAN}" ip link set lo up
  ip netns exec "${NS_IRAN}" ip link set veth-ir up
  ip netns exec "${NS_IRAN}" ip route add default via 10.200.1.1

  ip netns exec "${NS_CENSOR}" ip addr add 10.200.1.1/24 dev veth-c-ir
  ip netns exec "${NS_CENSOR}" ip addr add 10.200.2.1/24 dev veth-c-fr
  ip netns exec "${NS_CENSOR}" ip link set lo up
  ip netns exec "${NS_CENSOR}" ip link set veth-c-ir up
  ip netns exec "${NS_CENSOR}" ip link set veth-c-fr up
  ip netns exec "${NS_CENSOR}" sysctl -q -w net.ipv4.ip_forward=1

  ip netns exec "${NS_FOREIGN}" ip addr add 10.200.2.2/24 dev veth-fr
  ip netns exec "${NS_FOREIGN}" ip link set lo up
  ip netns exec "${NS_FOREIGN}" ip link set veth-fr up
  ip netns exec "${NS_FOREIGN}" ip route add default via 10.200.2.1

  echo "[censor-lab] Ready:"
  echo "  Iran node   : ip netns exec ${NS_IRAN}    (10.200.1.2)"
  echo "  Censor box  : ip netns exec ${NS_CENSOR}  (10.200.1.1 <-> 10.200.2.1)"
  echo "  Foreign node: ip netns exec ${NS_FOREIGN} (10.200.2.2)"
}

reset_censor_rules() {
  ip netns exec "${NS_CENSOR}" iptables -F FORWARD
  ip netns exec "${NS_CENSOR}" tc qdisc del dev veth-c-fr root 2>/dev/null || true
  ip netns exec "${NS_CENSOR}" tc qdisc del dev veth-c-ir root 2>/dev/null || true
  ip netns exec "${NS_CENSOR}" ip link set dev veth-c-fr mtu 1500
  ip netns exec "${NS_CENSOR}" ip link set dev veth-c-ir mtu 1500
}

cmd_udp_loss() {
  reset_censor_rules
  ip netns exec "${NS_CENSOR}" ip link set dev veth-c-fr mtu 1360
  ip netns exec "${NS_CENSOR}" ip link set dev veth-c-ir mtu 1360
  ip netns exec "${NS_CENSOR}" tc qdisc add dev veth-c-fr root netem delay 60ms 20ms loss 30%
  ip netns exec "${NS_CENSOR}" tc qdisc add dev veth-c-ir root netem delay 60ms 20ms loss 15%
  echo "[censor-lab] Applied profile: udp-loss (30% outbound / 15% inbound loss, 60ms+-20ms, MTU 1360)."
  echo "  Tip: test with --udp-fec-group 5 --udp-obfs-masquerade stun"
}

cmd_quic_block() {
  reset_censor_rules
  # Block standard UDP/443 and QUIC v1 Initial long-header packets (first byte 0xc0..0xff with version 0x00000001).
  ip netns exec "${NS_CENSOR}" iptables -A FORWARD -p udp --dport 443 -j DROP
  ip netns exec "${NS_CENSOR}" iptables -A FORWARD -p udp -m u32 --u32 "28&0xC0000000=0xC0000000&&29=0x00000001" -j DROP
  echo "[censor-lab] Applied profile: quic-block (raw QUIC/443 & QUICv1 long headers dropped; udp-obfs passes)."
}

cmd_port_blackhole() {
  local port="${1:-20000}"
  local delay="${2:-15}"
  reset_censor_rules
  echo "[censor-lab] Allowing UDP/${port} for ${delay}s, then blackholing it to test port-hopping & failover..."
  sleep "${delay}"
  ip netns exec "${NS_CENSOR}" iptables -A FORWARD -p udp --dport "${port}" -j DROP
  ip netns exec "${NS_CENSOR}" iptables -A FORWARD -p udp --sport "${port}" -j DROP
  echo "[censor-lab] Blackholed UDP/${port}."
}

cmd_tcp_rst() {
  reset_censor_rules
  # Reject new/active TCP packets on port 9091 with RST to verify resume_conn 1500ms failover.
  ip netns exec "${NS_CENSOR}" iptables -A FORWARD -p tcp --dport 9091 -m statistic --mode random --probability 0.25 -j REJECT --reject-with tcp-reset
  echo "[censor-lab] Applied profile: tcp-rst (25% random TCP RST on port 9091)."
}

cmd_status() {
  echo "=== Namespaces ==="
  ip netns list | grep -E "rd-(iran|censor|foreign)" || echo "(not created)"
  if ip netns list | grep -q "${NS_CENSOR}"; then
    echo "=== Censor iptables FORWARD ==="
    ip netns exec "${NS_CENSOR}" iptables -S FORWARD
    echo "=== Censor tc qdisc ==="
    ip netns exec "${NS_CENSOR}" tc qdisc show dev veth-c-fr
  fi
}

case "${1:-}" in
  setup)          require_root "$@"; cmd_setup ;;
  udp-loss)       require_root "$@"; cmd_udp_loss ;;
  quic-block)     require_root "$@"; cmd_quic_block ;;
  port-blackhole) require_root "$@"; shift; cmd_port_blackhole "$@" ;;
  tcp-rst)        require_root "$@"; cmd_tcp_rst ;;
  status)         require_root "$@"; cmd_status ;;
  cleanup)        require_root "$@"; cmd_cleanup ;;
  *)
    echo "Usage: sudo $0 {setup|udp-loss|quic-block|port-blackhole [port] [delay]|tcp-rst|status|cleanup}"
    exit 1
    ;;
esac
