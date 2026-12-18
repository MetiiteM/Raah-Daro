#!/usr/bin/env bash
set -euo pipefail

# Isolated Linux Network Namespace E2E verification harness for Raah-Daro (Phase 1 / Slice 9).
# SAFETY: All netns, veth interfaces, and tc netem rules are strictly scoped to ephemeral
# namespaces deleted on EXIT. Host NICs, iptables, sysctl, and systemd are NEVER modified.

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BIN="${BIN:-${ROOT_DIR}/bin/raah-daro}"

if [ "$(id -u)" -ne 0 ]; then
  echo "Error: netns E2E test requires root privileges for 'ip netns' and 'tc netem'." >&2
  exit 1
fi

for cmd in ip tc python3 curl awk stat mktemp; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "Error: required command '$cmd' not found in PATH" >&2
    exit 1
  fi
done

if [ ! -x "$BIN" ]; then
  echo "Error: binary not found or not executable at $BIN (run 'make build' first)" >&2
  exit 1
fi

TAG="$$"
NS_IR="rd_ir_${TAG}"
NS_KH="rd_kh_${TAG}"
VETH_IR="r0_${TAG}"
VETH_KH="r1_${TAG}"
VETH2_IR="r2_${TAG}"
VETH2_KH="r3_${TAG}"
WORKDIR="$(mktemp -d /tmp/rd-netns-e2e.XXXXXX)"

TRACKED_PIDS=()

HOST_CC_BEFORE="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_BEFORE="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
HOST_IPV6_BEFORE="$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null || echo unknown)"

cleanup() {
  local rc=$?
  set +e

  for p in "${TRACKED_PIDS[@]}"; do
    if [ -n "$p" ] && kill -0 "$p" 2>/dev/null; then
      kill -TERM "$p" 2>/dev/null || true
    fi
  done
  sleep 0.4
  for p in "${TRACKED_PIDS[@]}"; do
    if [ -n "$p" ] && kill -0 "$p" 2>/dev/null; then
      kill -KILL "$p" 2>/dev/null || true
    fi
    if [ -n "$p" ]; then
      wait "$p" 2>/dev/null || true
    fi
  done

  ip netns del "$NS_IR" 2>/dev/null || true
  ip netns del "$NS_KH" 2>/dev/null || true
  ip link del "$VETH_IR" 2>/dev/null || true
  ip link del "$VETH2_IR" 2>/dev/null || true

  if [ "${RAAH_DARO_KEEP_TMP:-0}" != "1" ]; then
    rm -rf "$WORKDIR"
  else
    echo "[DEBUG] Kept temporary workspace: $WORKDIR"
  fi
  return "$rc"
}
trap cleanup EXIT INT TERM

log() {
  printf '[E2E %s] %s\n' "$(date -u +'%H:%M:%S')" "$*"
}

proc_metrics() {
  local pid="$1"
  local fds rss threads
  fds="$(ls -1 "/proc/${pid}/fd" 2>/dev/null | wc -l | tr -d ' ')"
  rss="$(awk '/^VmRSS:/ {print $2}' "/proc/${pid}/status" 2>/dev/null || echo 0)"
  threads="$(awk '/^Threads:/ {print $2}' "/proc/${pid}/status" 2>/dev/null || echo 0)"
  echo "fds=${fds} rss_kib=${rss} threads=${threads}"
}

proc_fd_count() {
  local pid="$1"
  ls -1 "/proc/${pid}/fd" 2>/dev/null | wc -l | tr -d ' '
}

wait_http_ns() {
  local ns="$1"
  local url="$2"
  local expected="$3"
  local max_tries="${4:-50}"
  local sleep_sec="${5:-0.25}"
  local body=""

  for _ in $(seq 1 "$max_tries"); do
    body="$(ip netns exec "$ns" curl -sS --max-time 3 "$url" 2>/dev/null || true)"
    if [ "$body" = "$expected" ]; then
      return 0
    fi
    sleep "$sleep_sec"
  done
  echo "Error: timed out waiting for $url in $ns (last body: '$body', want '$expected')" >&2
  return 1
}

cat >"${WORKDIR}/http_server.py" <<'PY'
import sys, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PAYLOAD = sys.argv[2].encode("utf-8")
CHUNK = b"R" * 65536

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.startswith("/slow/"):
            parts = self.path.split("/")
            chunks = int(parts[2])
            csize = int(parts[3])
            delay_ms = int(parts[4].split("?", 1)[0])
            total = chunks * csize
            self.send_response(200)
            self.send_header("Content-Length", str(total))
            self.send_header("Connection", "close")
            self.end_headers()
            piece = b"S" * csize
            for i in range(chunks):
                self.wfile.write(piece)
                self.wfile.flush()
                if i + 1 < chunks and delay_ms > 0:
                    time.sleep(delay_ms / 1000.0)
            return
        if self.path.startswith("/bytes/"):
            try:
                total = int(self.path.split("/bytes/", 1)[1].split("?", 1)[0])
            except ValueError:
                total = 0
            if total < 0:
                total = 0
            self.send_response(200)
            self.send_header("Content-Length", str(total))
            self.send_header("Connection", "close")
            self.end_headers()
            rem = total
            while rem > 0:
                n = min(rem, len(CHUNK))
                self.wfile.write(CHUNK[:n])
                rem -= n
            self.wfile.flush()
            return
        self.send_response(200)
        self.send_header("Content-Length", str(len(PAYLOAD)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(PAYLOAD)
    def log_message(self, *args):
        pass

srv = ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler)
srv.serve_forever()
PY

cat >"${WORKDIR}/loss_stream.py" <<'PY'
import sys, time, urllib.request

url = sys.argv[1]
min_reqs = int(sys.argv[2])
min_secs = float(sys.argv[3])
expected_len = int(sys.argv[4])

start = time.monotonic()
count = 0
total_bytes = 0
while count < min_reqs or (time.monotonic() - start) < min_secs:
    with urllib.request.urlopen(url, timeout=15) as r:
        data = r.read()
        if len(data) != expected_len:
            raise RuntimeError(f"byte length mismatch: got {len(data)} want {expected_len}")
        total_bytes += len(data)
    count += 1

print(f"STREAM_OK count={count} bytes={total_bytes} elapsed={time.monotonic()-start:.2f}s")
PY

cat >"${WORKDIR}/stall_server.py" <<'PY'
import os, socket, sys, threading, time

port = int(sys.argv[1])
flag_path = sys.argv[2]

def handle_conn(conn):
    try:
        conn.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4096)
    except OSError:
        pass
    try:
        while not os.path.exists(flag_path):
            time.sleep(0.05)
        conn.settimeout(2.0)
        while True:
            try:
                data = conn.recv(65536)
                if not data:
                    break
            except socket.timeout:
                break
            except OSError:
                break
    finally:
        try:
            conn.close()
        except OSError:
            pass

srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
try:
    srv.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4096)
except OSError:
    pass
srv.bind(("127.0.0.1", port))
srv.listen(16)

while True:
    c, _ = srv.accept()
    t = threading.Thread(target=handle_conn, args=(c,), daemon=True)
    t.start()
PY

cat >"${WORKDIR}/stall_client.py" <<'PY'
import signal, socket, sys

host = sys.argv[1]
port = int(sys.argv[2])
running = True

def stop_handler(_sig, _frame):
    global running
    running = False

signal.signal(signal.SIGTERM, stop_handler)
signal.signal(signal.SIGINT, stop_handler)

chunk = b"S" * 65536
s = socket.create_connection((host, port), timeout=15)
s.settimeout(20)
try:
    for _ in range(256):
        if not running:
            break
        s.sendall(chunk)
except (OSError, BrokenPipeError, TimeoutError):
    pass
finally:
    try:
        s.close()
    except OSError:
        pass
PY

cat >"${WORKDIR}/http_burst.py" <<'PY'
import sys
import urllib.request
from concurrent.futures import ThreadPoolExecutor

url = sys.argv[1]
expected = sys.argv[2]
total = int(sys.argv[3])
workers = int(sys.argv[4])

def one(_):
    with urllib.request.urlopen(url, timeout=8) as r:
        data = r.read().decode("utf-8")
        if data != expected:
            raise RuntimeError(f"mismatch: {data!r} != {expected!r}")
    return True

with ThreadPoolExecutor(max_workers=workers) as ex:
    results = list(ex.map(one, range(total)))

if len(results) != total:
    sys.exit(1)
print(f"BURST_OK count={len(results)} workers={workers}")
PY

log "1. Creating isolated network namespaces ($NS_IR <-> $NS_KH)..."
ip netns add "$NS_IR"
ip netns add "$NS_KH"
ip link add "$VETH_IR" type veth peer name "$VETH_KH"
ip link set "$VETH_IR" netns "$NS_IR"
ip link set "$VETH_KH" netns "$NS_KH"

ip -n "$NS_IR" link set lo up
ip -n "$NS_KH" link set lo up
ip -n "$NS_IR" addr add 10.200.1.1/30 dev "$VETH_IR"
ip -n "$NS_KH" addr add 10.200.1.2/30 dev "$VETH_KH"
ip -n "$NS_IR" link set "$VETH_IR" up
ip -n "$NS_KH" link set "$VETH_KH" up

ip netns exec "$NS_IR" ping -c 1 -W 2 10.200.1.2 >/dev/null

log "2. Initializing nodes and executing single-use pairing..."
$BIN init --dir "${WORKDIR}/node-iran" --role primary >/dev/null
$BIN init --dir "${WORKDIR}/node-kharej" --role secondary >/dev/null
$BIN init --dir "${WORKDIR}/node-rogue" --role secondary >/dev/null

ip netns exec "$NS_IR" "$BIN" pair listen --dir "${WORKDIR}/node-iran" \
  --bind 10.200.1.1:18443 --public 10.200.1.1:18443 >"${WORKDIR}/pair.out" 2>&1 &
PAIR_PID=$!
TRACKED_PIDS+=("$PAIR_PID")

PAIR_CODE=""
for _ in $(seq 1 40); do
  PAIR_CODE="$(grep -oE 'RD1-[A-Z2-7]+' "${WORKDIR}/pair.out" | head -n 1 || true)"
  if [ -n "$PAIR_CODE" ]; then
    break
  fi
  sleep 0.1
done
test -n "$PAIR_CODE"

ip netns exec "$NS_KH" "$BIN" pair join --dir "${WORKDIR}/node-kharej" "$PAIR_CODE" >/dev/null
wait "$PAIR_PID"

log "3. Verifying pairing code replay is rejected..."
ip netns exec "$NS_IR" "$BIN" pair listen --dir "${WORKDIR}/node-iran" \
  --bind 10.200.1.1:18443 --public 10.200.1.1:18443 >"${WORKDIR}/pair-replay.out" 2>&1 &
PAIR_REPLAY_PID=$!
TRACKED_PIDS+=("$PAIR_REPLAY_PID")

for _ in $(seq 1 30); do
  if grep -q "Waiting for peer" "${WORKDIR}/pair-replay.out" 2>/dev/null; then
    break
  fi
  sleep 0.1
done

set +e
ip netns exec "$NS_KH" "$BIN" pair join --dir "${WORKDIR}/node-rogue" --timeout 3s "$PAIR_CODE" >"${WORKDIR}/rogue-pair.out" 2>&1
REPLAY_EC=$?
set -e
kill -TERM "$PAIR_REPLAY_PID" 2>/dev/null || true
wait "$PAIR_REPLAY_PID" 2>/dev/null || true

if [ "$REPLAY_EC" -eq 0 ]; then
  echo "Error: replayed pairing code succeeded unexpectedly!" >&2
  exit 1
fi
log "   PAIRING_REPLAY_REJECTED=PASS (exit=$REPLAY_EC)"

log "4. Configuring bidirectional port mappings & starting isolated HTTP backends..."
$BIN map add --dir "${WORKDIR}/node-iran" --listen 127.0.0.1:18080 --target 127.0.0.1:19080 >/dev/null
$BIN map add --dir "${WORKDIR}/node-kharej" --listen 127.0.0.1:18081 --target 127.0.0.1:19081 >/dev/null

ip netns exec "$NS_KH" python3 "${WORKDIR}/http_server.py" 19080 "KHAREJ_BACKEND_OK" >"${WORKDIR}/http-kh.log" 2>&1 &
HTTP_KH_PID=$!
TRACKED_PIDS+=("$HTTP_KH_PID")

ip netns exec "$NS_IR" python3 "${WORKDIR}/http_server.py" 19081 "IRAN_BACKEND_OK" >"${WORKDIR}/http-ir.log" 2>&1 &
HTTP_IR_PID=$!
TRACKED_PIDS+=("$HTTP_IR_PID")

log "5. Starting daemons inside isolated namespaces & verifying mTLS authorization + baseline forwarding..."
ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/node-iran" \
  --listen 10.200.1.1:19091 --heartbeat 1s --dead-timeout 4s --status-interval 0 \
  >"${WORKDIR}/daemon-iran.log" 2>&1 &
DAEMON_IR_PID=$!
TRACKED_PIDS+=("$DAEMON_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/node-kharej" \
  --connect 10.200.1.1:19091 --heartbeat 1s --dead-timeout 4s \
  --reconnect-min 500ms --reconnect-max 2s --healthy-reset 4s --status-interval 0 \
  >"${WORKDIR}/daemon-kharej.log" 2>&1 &
DAEMON_KH_PID=$!
TRACKED_PIDS+=("$DAEMON_KH_PID")

wait_http_ns "$NS_IR" "http://127.0.0.1:18080/" "KHAREJ_BACKEND_OK" 50 0.2
wait_http_ns "$NS_KH" "http://127.0.0.1:18081/" "IRAN_BACKEND_OK" 50 0.2
log "   BIDIRECTIONAL_FORWARDING=PASS"

set +e
ip netns exec "$NS_KH" timeout 5s "$BIN" session connect --dir "${WORKDIR}/node-rogue" 10.200.1.1:19091 >"${WORKDIR}/rogue-sess.out" 2>&1
ROGUE_SESS_EC=$?
set -e
if [ "$ROGUE_SESS_EC" -eq 0 ]; then
  echo "Error: unauthorized rogue node was allowed into tunnel session!" >&2
  exit 1
fi
log "   UNAUTHORIZED_MTLS_REJECTED=PASS (exit=$ROGUE_SESS_EC)"

BASE_IR_METRICS="$(proc_metrics "$DAEMON_IR_PID")"
BASE_KH_METRICS="$(proc_metrics "$DAEMON_KH_PID")"
BASE_IR_FDS="$(proc_fd_count "$DAEMON_IR_PID")"
BASE_KH_FDS="$(proc_fd_count "$DAEMON_KH_PID")"
log "   BASELINE_METRICS iran=[$BASE_IR_METRICS] kharej=[$BASE_KH_METRICS]"

log "6. Injecting scoped WAN impairments via tc netem inside namespaces (delay=100ms+-15ms, loss=5%)..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 100ms 15ms loss 5%
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 100ms 15ms
sleep 2.5

for i in $(seq 1 5); do
  BODY_F="$(ip netns exec "$NS_IR" curl -sS --max-time 10 "http://127.0.0.1:18080/")"
  BODY_R="$(ip netns exec "$NS_KH" curl -sS --max-time 10 "http://127.0.0.1:18081/")"
  test "$BODY_F" = "KHAREJ_BACKEND_OK"
  test "$BODY_R" = "IRAN_BACKEND_OK"
done

EWMA_MS="$($BIN paths --dir "${WORKDIR}/node-kharej" --json | python3 -c '
import json, sys
d = json.load(sys.stdin)
paths = d.get("active_paths") or []
assert len(paths) >= 1, f"expected >=1 active path, got {d}"
ewma_ns = paths[0]["info"]["ewma_rtt"]
assert ewma_ns > 10_000_000, f"expected elevated EWMA RTT under netem delay, got {ewma_ns}"
print(f"{ewma_ns/1e6:.1f}")
')"
log "   IMPAIRED_WAN_FORWARDING=PASS (5x forward + 5x reverse ok, measured_ewma_rtt_ms=${EWMA_MS})"

log "7. Simulating complete silent blackhole (100% packet loss inside namespaces) -> testing DeadTimeout & auto-recovery..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem loss 100%
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%

DROPPED=0
for _ in $(seq 1 30); do
  ACTIVE_CNT="$($BIN paths --dir "${WORKDIR}/node-kharej" --json | python3 -c '
import json, sys
d = json.load(sys.stdin)
print(len(d.get("active_paths") or []))
')"
  if [ "$ACTIVE_CNT" -eq 0 ]; then
    DROPPED=1
    break
  fi
  sleep 0.4
done
if [ "$DROPPED" -ne 1 ]; then
  echo "Error: daemon did not detect 100% blackhole path failure within timeout!" >&2
  exit 1
fi
log "   BLACKHOLE_DEAD_TIMEOUT_DETECTION=PASS"

log "   Restoring virtual links and verifying zero-intervention automatic reconnect..."
ip netns exec "$NS_IR" tc qdisc del dev "$VETH_IR" root
ip netns exec "$NS_KH" tc qdisc del dev "$VETH_KH" root

wait_http_ns "$NS_IR" "http://127.0.0.1:18080/" "KHAREJ_BACKEND_OK" 80 0.25
wait_http_ns "$NS_KH" "http://127.0.0.1:18081/" "IRAN_BACKEND_OK" 40 0.25
log "   AUTO_RECOVERY_AFTER_BLACKHOLE=PASS"

log "8. Running concurrent multi-stream burst (40 requests x 8 workers each way) and verifying FD stability..."
ip netns exec "$NS_IR" python3 "${WORKDIR}/http_burst.py" "http://127.0.0.1:18080/" "KHAREJ_BACKEND_OK" 40 8
ip netns exec "$NS_KH" python3 "${WORKDIR}/http_burst.py" "http://127.0.0.1:18081/" "IRAN_BACKEND_OK" 40 8

sleep 1.5
POST_IR_METRICS="$(proc_metrics "$DAEMON_IR_PID")"
POST_KH_METRICS="$(proc_metrics "$DAEMON_KH_PID")"
POST_IR_FDS="$(proc_fd_count "$DAEMON_IR_PID")"
POST_KH_FDS="$(proc_fd_count "$DAEMON_KH_PID")"
log "   POST_CHURN_METRICS iran=[$POST_IR_METRICS] kharej=[$POST_KH_METRICS]"

if [ "$POST_IR_FDS" -gt "$((BASE_IR_FDS + 4))" ] || [ "$POST_KH_FDS" -gt "$((BASE_KH_FDS + 4))" ]; then
  echo "Error: file descriptor leak detected! iran=${BASE_IR_FDS}->${POST_IR_FDS} kharej=${BASE_KH_FDS}->${POST_KH_FDS}" >&2
  exit 1
fi
log "   FD_STABILITY_CHECK=PASS"

log "9. Verifying read-only doctor, zero host network changes, and secret-free logs..."
ip netns exec "$NS_IR" "$BIN" doctor --dir "${WORKDIR}/node-iran" >/dev/null

HOST_CC_AFTER="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER"

kill -TERM "$DAEMON_KH_PID" "$DAEMON_IR_PID"
wait "$DAEMON_KH_PID" "$DAEMON_IR_PID" || true

if grep -qE "BEGIN .*PRIVATE KEY|${PAIR_CODE}" "${WORKDIR}/node-iran/logs/"* "${WORKDIR}/node-kharej/logs/"* 2>/dev/null; then
  echo "Error: sensitive secret detected in daemon log files!" >&2
  exit 1
fi
log "   LOG_REDACTION_AND_HOST_HYGIENE=PASS"
log "ALL PHASE 1 NETWORK NAMESPACE E2E CHECKS PASSED."

# ==============================================================================
# PHASE 2 E2E SUITE (SLICE 3): LOSS SWEEP, DUAL-PATH SCORE, ONE_WAY & STALLED
# ==============================================================================

measure_loss_tier() {
  local pct="$1"
  local chunk_bytes="$2"
  local min_reqs="$3"
  local out_file="$4"

  if [ "$pct" -eq 0 ]; then
    ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 3ms
  else
    ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 3ms loss "${pct}%"
  fi
  sleep 0.25

  ip netns exec "$NS_IR" python3 "${WORKDIR}/loss_stream.py" \
    "http://127.0.0.1:18080/bytes/${chunk_bytes}" "$min_reqs" "1.55" "$chunk_bytes" \
    >"${WORKDIR}/stream-${pct}.log" 2>&1 &
  local spid=$!
  TRACKED_PIDS+=("$spid")

  sleep 1.40
  "$BIN" paths --dir "${WORKDIR}/node-kharej" --json >"$out_file"
  if ! wait "$spid"; then
    echo "Error: loss_stream tier ${pct}% failed:" >&2
    cat "${WORKDIR}/stream-${pct}.log" >&2 || true
    return 1
  fi
}

log "10. Phase 2A: Running multi-level packet loss sweep (0% -> 1% -> 5% -> 10% -> 20%) via tc netem..."
ip netns exec "$NS_IR" tc qdisc del dev "$VETH_IR" root 2>/dev/null || true
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 3ms

ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/node-iran" \
  --listen 0.0.0.0:19092 --heartbeat 350ms --dead-timeout 8s --stall-timeout 6s --status-interval 0 \
  >"${WORKDIR}/daemon-iran-p2a.log" 2>&1 &
P2A_IR_PID=$!
TRACKED_PIDS+=("$P2A_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/node-kharej" \
  --connect 10.200.1.1:19092 --heartbeat 350ms --dead-timeout 8s --stall-timeout 6s \
  --reconnect-min 300ms --reconnect-max 1s --healthy-reset 2s --status-interval 0 \
  >"${WORKDIR}/daemon-kharej-p2a.log" 2>&1 &
P2A_KH_PID=$!
TRACKED_PIDS+=("$P2A_KH_PID")

wait_http_ns "$NS_IR" "http://127.0.0.1:18080/" "KHAREJ_BACKEND_OK" 50 0.2
for _ in $(seq 1 30); do
  if "$BIN" paths --dir "${WORKDIR}/node-kharej" --json | python3 -c '
import json, sys
d = json.load(sys.stdin)
p = d.get("active_paths") or []
sys.exit(0 if len(p) == 1 and p[0]["info"]["ewma_rtt"] > 0 else 1)
' 2>/dev/null; then
    break
  fi
  sleep 0.15
done

measure_loss_tier 0  65536  4 "${WORKDIR}/loss_0.json"
measure_loss_tier 1  262144 4 "${WORKDIR}/loss_1.json"
measure_loss_tier 5  131072 4 "${WORKDIR}/loss_5.json"
measure_loss_tier 10 98304  4 "${WORKDIR}/loss_10.json"
measure_loss_tier 20 81920  4 "${WORKDIR}/loss_20.json"

python3 - "${WORKDIR}" <<'PY'
import json, os, sys

workdir = sys.argv[1]
tiers = [0, 1, 5, 10, 20]
snaps = {}
for t in tiers:
    with open(os.path.join(workdir, f"loss_{t}.json")) as f:
        d = json.load(f)
    paths = d.get("active_paths") or []
    assert len(paths) == 1, f"tier {t}% expected 1 active path, got {len(paths)}"
    info = paths[0]["info"]
    snaps[t] = info
    print(
        f"   loss={t:2d}% -> state={info['state']:8s} score={info['score']:5.2f} "
        f"loss_rate={info['loss_rate']*100:5.2f}% retrans_rate={info['retrans_rate']*100:5.2f}% "
        f"total_retrans={info.get('total_retrans', 0)} goodput_mbps={info['goodput_bps']/1e6:.2f}"
    )

assert snaps[0]["state"] == "UP", f"0% must be UP, got {snaps[0]['state']}"
assert snaps[0]["score"] >= 80.0, f"0% score too low: {snaps[0]['score']}"
assert snaps[1].get("total_retrans", 0) > snaps[0].get("total_retrans", 0), "1% loss must trigger kernel retransmits"
assert snaps[1]["score"] < snaps[0]["score"], f"expected score(1%) < score(0%): {snaps[1]['score']} vs {snaps[0]['score']}"
assert snaps[5]["state"] == "DEGRADED", f"5% loss must trigger DEGRADED, got {snaps[5]['state']} (loss={snaps[5]['loss_rate']})"
assert snaps[5]["loss_rate"] >= 0.02, f"5% loss_rate too low: {snaps[5]['loss_rate']}"
assert snaps[5]["score"] < snaps[1]["score"], f"expected score(5%) < score(1%): {snaps[5]['score']} vs {snaps[1]['score']}"
assert snaps[10].get("total_retrans", 0) > snaps[5].get("total_retrans", 0), "10% loss must accumulate more retransmits than 5%"
assert snaps[10]["loss_rate"] >= 0.05, f"10% tier loss_rate too low: {snaps[10]['loss_rate']}"
assert snaps[10]["score"] < snaps[5]["score"], f"expected score(10%) < score(5%): {snaps[10]['score']} vs {snaps[5]['score']}"
assert snaps[20].get("total_retrans", 0) > snaps[10].get("total_retrans", 0), "20% loss must accumulate more retransmits than 10%"
assert snaps[20]["loss_rate"] >= 0.11 and snaps[20]["loss_rate"] > snaps[5]["loss_rate"], f"20% loss_rate too low: {snaps[20]['loss_rate']} vs 5%={snaps[5]['loss_rate']}"
assert snaps[20]["score"] < snaps[10]["score"], f"expected score(20%) < score(10%): {snaps[20]['score']} vs {snaps[10]['score']}"
assert snaps[20]["state"] != "DOWN", f"20% loss path must degrade gracefully instead of hard DOWN: {snaps[20]['state']}"
PY
log "   LOSS_SWEEP_0_TO_20_PASS"

kill -TERM "$P2A_KH_PID" "$P2A_IR_PID"
wait "$P2A_KH_PID" "$P2A_IR_PID" || true

log "11. Phase 2B: Setting up dual warm paths (Path 1=4ms, Path 2=40ms) & stalled backend inside netns..."
ip link add "$VETH2_IR" type veth peer name "$VETH2_KH"
ip link set "$VETH2_IR" netns "$NS_IR"
ip link set "$VETH2_KH" netns "$NS_KH"
ip -n "$NS_IR" addr add 10.200.2.1/30 dev "$VETH2_IR"
ip -n "$NS_KH" addr add 10.200.2.2/30 dev "$VETH2_KH"
ip -n "$NS_IR" link set "$VETH2_IR" up
ip -n "$NS_KH" link set "$VETH2_KH" up
ip netns exec "$NS_IR" ping -c 1 -W 2 10.200.2.2 >/dev/null

ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 90ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 90ms

"$BIN" map add --dir "${WORKDIR}/node-kharej" --listen 127.0.0.1:18082 --target 127.0.0.1:19082 >/dev/null
rm -f "${WORKDIR}/unstall_flag"
ip netns exec "$NS_IR" python3 "${WORKDIR}/stall_server.py" 19082 "${WORKDIR}/unstall_flag" \
  >"${WORKDIR}/stall-srv.log" 2>&1 &
STALL_SRV_PID=$!
TRACKED_PIDS+=("$STALL_SRV_PID")

cat >"${WORKDIR}/p2b-policy.yaml" <<'YAML'
version: 1
mode: quality
hysteresis:
  min_hold_time: 100ms
  switch_margin: 0.25
  sustain_duration: 200ms
  immediate_on_unhealthy: true
recovery:
  warmup_duration: 400ms
  initial_weight_factor: 0.5
YAML

ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/node-iran" \
  --listen 0.0.0.0:19093 --heartbeat 400ms --dead-timeout 6s --stall-timeout 900ms \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/daemon-iran-p2b.log" 2>&1 &
P2B_IR_PID=$!
TRACKED_PIDS+=("$P2B_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/node-kharej" \
  --policy "${WORKDIR}/p2b-policy.yaml" \
  --connect 10.200.1.1:19093,10.200.2.1:19093 --heartbeat 400ms --dead-timeout 6s --stall-timeout 900ms \
  --reconnect-min 350ms --reconnect-max 1s --healthy-reset 2s --max-warm-paths 4 --status-interval 0 \
  >"${WORKDIR}/daemon-kharej-p2b.log" 2>&1 &
P2B_KH_PID=$!
TRACKED_PIDS+=("$P2B_KH_PID")

wait_http_ns "$NS_KH" "http://127.0.0.1:18081/" "IRAN_BACKEND_OK" 50 0.2

wait_dual_path1_best() {
  local max_tries="${1:-50}"
  for _ in $(seq 1 "$max_tries"); do
    if python3 - "$BIN" "${WORKDIR}/node-kharej" <<'PY'
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
st = json.loads(subprocess.check_output([bin_path, "status", "--dir", ddir, "--json"]))
ps = json.loads(subprocess.check_output([bin_path, "paths", "--dir", ddir, "--json"]))
paths = ps.get("active_paths") or []
by_addr = {p["info"]["remote_addr"]: p["info"] for p in paths}
p1 = by_addr.get("10.200.1.1:19093")
p2 = by_addr.get("10.200.2.1:19093")
if not (p1 and p2):
    sys.exit(1)
if p1["state"] != "UP" or p2["state"] != "UP":
    sys.exit(1)
if p1["ewma_rtt"] <= 0 or p2["ewma_rtt"] <= 0:
    sys.exit(1)
if st.get("best_path_id") != p1["path_id"]:
    sys.exit(1)
sys.exit(0)
PY
    then
      return 0
    fi
    sleep 0.2
  done
  return 1
}

if ! wait_dual_path1_best 40; then
  echo "Error: expected both warm paths UP with Path 1 (10.200.1.1) as best_path_id initially" >&2
  "$BIN" paths --dir "${WORKDIR}/node-kharej" >&2 || true
  exit 1
fi

log "   DUAL_PATH_SCORE_BASELINE=PASS (Path 1 4ms selected over Path 2 40ms)"

log "   Testing score-based failover when Path 1 suffers 10% packet loss while Path 2 remains clean..."
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms loss 10%
ip netns exec "$NS_IR" python3 "${WORKDIR}/loss_stream.py" \
  "http://127.0.0.1:18080/bytes/98304" 5 1.2 98304 >/dev/null 2>&1 &
P2B_LOSS_PID=$!
TRACKED_PIDS+=("$P2B_LOSS_PID")

SW_LOSS=0
for _ in $(seq 1 25); do
  if python3 - "$BIN" "${WORKDIR}/node-kharej" <<'PY'
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
st = json.loads(subprocess.check_output([bin_path, "status", "--dir", ddir, "--json"]))
ps = json.loads(subprocess.check_output([bin_path, "paths", "--dir", ddir, "--json"]))
by_addr = {p["info"]["remote_addr"]: p["info"] for p in (ps.get("active_paths") or [])}
p2 = by_addr.get("10.200.2.1:19093")
sys.exit(0 if (p2 and st.get("best_path_id") == p2["path_id"]) else 1)
PY
  then
    SW_LOSS=1
    break
  fi
  sleep 0.15
done
wait "$P2B_LOSS_PID" || true
if [ "$SW_LOSS" -ne 1 ]; then
  echo "Error: PathManager did not switch best_path_id from lossy Path 1 to clean Path 2!" >&2
  "$BIN" paths --dir "${WORKDIR}/node-kharej" >&2 || true
  exit 1
fi
log "   QUALITY_LOSS_FAILOVER_TO_CLEAN_PATH2=PASS"

ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
if ! wait_dual_path1_best 50; then
  echo "Error: Path 1 did not recover to best_path_id after clearing packet loss" >&2
  exit 1
fi

log "12. Injecting asymmetric ONE_WAY outbound block on Path 1 ($VETH_KH=100% drop, $VETH_IR=open)..."
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%

OW_DETECTED=0
for _ in $(seq 1 28); do
  if python3 - "$BIN" "${WORKDIR}/node-kharej" <<'PY'
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
st = json.loads(subprocess.check_output([bin_path, "status", "--dir", ddir, "--json"]))
ps = json.loads(subprocess.check_output([bin_path, "paths", "--dir", ddir, "--json"]))
by_addr = {p["info"]["remote_addr"]: p["info"] for p in (ps.get("active_paths") or [])}
p1 = by_addr.get("10.200.1.1:19093")
p2 = by_addr.get("10.200.2.1:19093")
if p1 and p2 and p1["state"] == "ONE_WAY" and p1.get("one_way_direction") == "outbound" and p1["score"] <= 5.0 and st.get("best_path_id") == p2["path_id"]:
    print(f"   ONE_WAY_CAPTURED path1={p1['path_id']} dir={p1.get('one_way_direction')} score={p1['score']:.2f} -> best={p2['path_id']}")
    sys.exit(0)
sys.exit(1)
PY
  then
    OW_DETECTED=1
    break
  fi
  sleep 0.2
done
if [ "$OW_DETECTED" -ne 1 ]; then
  echo "Error: failed to observe ONE_WAY(outbound) and immediate failover to Path 2 before DeadTimeout!" >&2
  "$BIN" paths --dir "${WORKDIR}/node-kharej" >&2 || true
  exit 1
fi

for _ in $(seq 1 10); do
  BODY_OW="$(ip netns exec "$NS_KH" curl -sS --max-time 4 "http://127.0.0.1:18081/")"
  test "$BODY_OW" = "IRAN_BACKEND_OK"
done
log "   ONE_WAY_FAILOVER_TRAFFIC_OK=PASS (10/10 requests succeeded via Path 2 while Path 1 ONE_WAY)"

ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
if ! wait_dual_path1_best 60; then
  echo "Error: Path 1 did not recover to UP & best_path_id after restoring asymmetric link" >&2
  "$BIN" paths --dir "${WORKDIR}/node-kharej" >&2 || true
  exit 1
fi

log "13. Triggering live data-plane STALLED state via frozen backend while Stream 0 keepalive stays alive..."
rm -f "${WORKDIR}/unstall_flag"
ip netns exec "$NS_KH" python3 "${WORKDIR}/stall_client.py" 127.0.0.1 18082 \
  >"${WORKDIR}/stall-cli.log" 2>&1 &
STALL_CLI_PID=$!
TRACKED_PIDS+=("$STALL_CLI_PID")

STALL_DETECTED=0
for _ in $(seq 1 30); do
  if python3 - "$BIN" "${WORKDIR}/node-kharej" <<'PY'
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
st = json.loads(subprocess.check_output([bin_path, "status", "--dir", ddir, "--json"]))
ps = json.loads(subprocess.check_output([bin_path, "paths", "--dir", ddir, "--json"]))
by_addr = {p["info"]["remote_addr"]: p for p in (ps.get("active_paths") or [])}
e1 = by_addr.get("10.200.1.1:19093")
e2 = by_addr.get("10.200.2.1:19093")
if not (e1 and e2):
    sys.exit(1)
p1, p2 = e1["info"], e2["info"]
if p1["state"] == "STALLED" and p1["score"] <= 5.0 and e1["age_seconds"] < 2.0 and st.get("best_path_id") == p2["path_id"]:
    print(f"   STALLED_CAPTURED path1={p1['path_id']} score={p1['score']:.2f} keepalive_age={e1['age_seconds']:.2f}s -> best={p2['path_id']}")
    sys.exit(0)
sys.exit(1)
PY
  then
    STALL_DETECTED=1
    break
  fi
  sleep 0.2
done
if [ "$STALL_DETECTED" -ne 1 ]; then
  echo "Error: failed to detect STALLED path while keepalive responsive and fail over to Path 2!" >&2
  "$BIN" paths --dir "${WORKDIR}/node-kharej" >&2 || true
  exit 1
fi

for _ in $(seq 1 10); do
  BODY_ST="$(ip netns exec "$NS_KH" curl -sS --max-time 4 "http://127.0.0.1:18081/")"
  test "$BODY_ST" = "IRAN_BACKEND_OK"
done
log "   STALLED_FAILOVER_TRAFFIC_OK=PASS (10/10 requests succeeded via Path 2 while Path 1 STALLED)"

touch "${WORKDIR}/unstall_flag"
kill -TERM "$STALL_CLI_PID" 2>/dev/null || true
wait "$STALL_CLI_PID" 2>/dev/null || true
if ! wait_dual_path1_best 50; then
  echo "Error: Path 1 did not recover to UP after clearing stalled consumer" >&2
  "$BIN" paths --dir "${WORKDIR}/node-kharej" >&2 || true
  exit 1
fi
log "   STALLED_RECOVERY_PASS"

log "14. Stopping Phase 2 daemons and verifying host hygiene & secret redaction..."
kill -TERM "$P2B_KH_PID" "$P2B_IR_PID" "$STALL_SRV_PID" 2>/dev/null || true
wait "$P2B_KH_PID" "$P2B_IR_PID" 2>/dev/null || true

HOST_CC_AFTER_P2="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER_P2="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER_P2"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER_P2"

if grep -qE "BEGIN .*PRIVATE KEY|${PAIR_CODE}" "${WORKDIR}/node-iran/logs/"* "${WORKDIR}/node-kharej/logs/"* 2>/dev/null; then
  echo "Error: sensitive secret detected in Phase 2 daemon log files!" >&2
  exit 1
fi
log "   PHASE2_HOST_HYGIENE_AND_REDACTION=PASS"
log "ALL PHASE 1 + PHASE 2 NETWORK NAMESPACE E2E CHECKS PASSED."

# ==============================================================================
# PHASE 3 E2E SUITE: WSS-TLS CARRIER, OWNER POLICY, ANTI-FLAPPING & DRAIN
# ==============================================================================

log "15. Phase 3: Initializing policy.yaml (verifying .bak & owner eligibility isolation)..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 5ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 5ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 25ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 25ms

"$BIN" policy init --dir "${WORKDIR}/node-kharej" >/dev/null
"$BIN" transport enable --dir "${WORKDIR}/node-kharej" --health-check=true --real-traffic=false wss-tls >/dev/null

test -s "${WORKDIR}/node-kharej/policy.yaml"
test -s "${WORKDIR}/node-kharej/policy.yaml.bak"
test "$(stat -c '%a' "${WORKDIR}/node-kharej/policy.yaml")" = "600"
test "$(stat -c '%a' "${WORKDIR}/node-kharej/policy.yaml.bak")" = "600"
log "   POLICY_BACKUP_AND_PERMS_0600=PASS"

ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/node-iran" \
  --listen 10.200.1.1:19094 --listen-wss 10.200.2.1:19443 \
  --heartbeat 400ms --dead-timeout 6s --stall-timeout 900ms \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/daemon-iran-p3.log" 2>&1 &
P3_IR_PID=$!
TRACKED_PIDS+=("$P3_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/node-kharej" \
  --connect 10.200.1.1:19094,wss://10.200.2.1:19443/ws \
  --heartbeat 400ms --dead-timeout 6s --stall-timeout 900ms \
  --reconnect-min 400ms --reconnect-max 1s --healthy-reset 2s \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/daemon-kharej-p3.log" 2>&1 &
P3_KH_PID=$!
TRACKED_PIDS+=("$P3_KH_PID")

wait_http_ns "$NS_KH" "http://127.0.0.1:18081/" "IRAN_BACKEND_OK" 50 0.2

P3_READY_INFO="$(for _ in $(seq 1 50); do
  OUT="$(python3 - "$BIN" "${WORKDIR}/node-kharej" <<'PY' 2>/dev/null || true
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
ps = json.loads(subprocess.check_output([bin_path, "paths", "--dir", ddir, "--json"]))
paths = ps.get("active_paths") or []
tcp_p = next((p["info"] for p in paths if p["info"].get("carrier") == "tcp-tls" and p["info"]["state"] == "UP" and p["info"]["ewma_rtt"] > 0), None)
wss_p = next((p["info"] for p in paths if p["info"].get("carrier") == "wss-tls" and p["info"]["state"] == "UP" and p["info"]["ewma_rtt"] > 15_000_000), None)
if tcp_p and wss_p and tcp_p.get("min_rtt", 0) > 0 and wss_p.get("min_rtt", 0) > 0:
    print(f"{tcp_p['path_id']} {wss_p['path_id']}")
PY
)"
  if [ -n "$OUT" ]; then
    echo "$OUT"
    break
  fi
  sleep 0.2
done)"
test -n "$P3_READY_INFO"
TCP_P3_ID="$(echo "$P3_READY_INFO" | awk '{print $1}')"
WSS_P3_ID="$(echo "$P3_READY_INFO" | awk '{print $2}')"
log "   DUAL_CARRIER_UP_AND_WSS_TCP_INFO=PASS (tcp=${TCP_P3_ID}, wss=${WSS_P3_ID})"

log "   Verifying owner real_traffic=false on wss-tls is NEVER bypassed when tcp-tls fails..."
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%
NO_BYPASS=0
for _ in $(seq 1 25); do
  if "$BIN" status --dir "${WORKDIR}/node-kharej" --json | python3 -c '
import json, sys
st = json.load(sys.stdin)
sys.exit(0 if not st.get("best_path_id") else 1)
' 2>/dev/null; then
    NO_BYPASS=1
    break
  fi
  sleep 0.2
done
test "$NO_BYPASS" -eq 1
set +e
ip netns exec "$NS_KH" curl -sS --max-time 2 "http://127.0.0.1:18081/" >/dev/null 2>&1
BYPASS_CURL_EC=$?
set -e
if [ "$BYPASS_CURL_EC" -eq 0 ]; then
  echo "Error: wss-tls carried real traffic while real_traffic=false!" >&2
  exit 1
fi
log "   OWNER_ELIGIBILITY_NON_BYPASS=PASS"

ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 5ms
wait_http_ns "$NS_KH" "http://127.0.0.1:18081/" "IRAN_BACKEND_OK" 50 0.2
"$BIN" transport enable --dir "${WORKDIR}/node-kharej" --health-check=true --real-traffic=true wss-tls >/dev/null

log "16. Verifying anti-flapping hysteresis holds during transient <1.5s impairment spike..."
BEST_BEFORE_SPIKE="$("$BIN" status --dir "${WORKDIR}/node-kharej" --json | python3 -c 'import json,sys; print(json.load(sys.stdin).get("best_path_id",""))')"
test -n "$BEST_BEFORE_SPIKE"
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 180ms 40ms loss 12%
sleep 0.7
BEST_DURING_SPIKE="$("$BIN" status --dir "${WORKDIR}/node-kharej" --json | python3 -c 'import json,sys; print(json.load(sys.stdin).get("best_path_id",""))')"
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 5ms
sleep 0.4
BEST_AFTER_SPIKE="$("$BIN" status --dir "${WORKDIR}/node-kharej" --json | python3 -c 'import json,sys; print(json.load(sys.stdin).get("best_path_id",""))')"
test "$BEST_BEFORE_SPIKE" = "$BEST_DURING_SPIKE"
test "$BEST_BEFORE_SPIKE" = "$BEST_AFTER_SPIKE"
log "   ANTI_FLAPPING_HYSTERESIS=PASS (held ${BEST_BEFORE_SPIKE})"

log "17. Blocking tcp-tls carrier -> verifying clean failover & HTTP traffic over wss-tls..."
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem loss 100%

WSS_SW=0
for _ in $(seq 1 35); do
  if python3 - "$BIN" "${WORKDIR}/node-kharej" "$WSS_P3_ID" <<'PY'
import json, subprocess, sys
bin_path, ddir, wss_id = sys.argv[1], sys.argv[2], sys.argv[3]
st = json.loads(subprocess.check_output([bin_path, "status", "--dir", ddir, "--json"]))
sys.exit(0 if st.get("best_path_id") == wss_id else 1)
PY
  then
    WSS_SW=1
    break
  fi
  sleep 0.2
done
test "$WSS_SW" -eq 1
for _ in $(seq 1 10); do
  BODY_WSS="$(ip netns exec "$NS_KH" curl -sS --max-time 4 "http://127.0.0.1:18081/")"
  test "$BODY_WSS" = "IRAN_BACKEND_OK"
done
log "   WSS_CARRIER_FAILOVER=PASS (10/10 requests over wss-tls)"

ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 5ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 5ms

log "18. Testing strict owner pin & graceful path drain..."
for _ in $(seq 1 40); do
  LIVE_TCP="$("$BIN" paths --dir "${WORKDIR}/node-kharej" --json | python3 -c '
import json, sys
paths = json.load(sys.stdin).get("active_paths") or []
m = [p["info"]["path_id"] for p in paths if p["info"].get("carrier") == "tcp-tls" and p["info"]["state"] == "UP"]
print(m[0] if m else "")
')"
  if [ -n "$LIVE_TCP" ]; then
    TCP_P3_ID="$LIVE_TCP"
    break
  fi
  sleep 0.25
done
test -n "$TCP_P3_ID"

"$BIN" policy pin --dir "${WORKDIR}/node-kharej" --carrier wss-tls --strict >/dev/null
PIN_BEST="$("$BIN" status --dir "${WORKDIR}/node-kharej" --json | python3 -c 'import json,sys; print(json.load(sys.stdin).get("best_path_id",""))')"
test "$PIN_BEST" = "$WSS_P3_ID"
BODY_PIN="$(ip netns exec "$NS_KH" curl -sS --max-time 4 "http://127.0.0.1:18081/")"
test "$BODY_PIN" = "IRAN_BACKEND_OK"
log "   OWNER_STRICT_PIN_WSS=PASS"

# Switch active flow onto TCP_P3_ID cleanly, start slow download, drain TCP_P3_ID mid-stream!
"$BIN" policy pin --dir "${WORKDIR}/node-kharej" --path "$TCP_P3_ID" >/dev/null
PIN_TCP_BEST="$("$BIN" status --dir "${WORKDIR}/node-kharej" --json | python3 -c 'import json,sys; print(json.load(sys.stdin).get("best_path_id",""))')"
test "$PIN_TCP_BEST" = "$TCP_P3_ID"
"$BIN" policy unpin --dir "${WORKDIR}/node-kharej" >/dev/null

ip netns exec "$NS_KH" python3 - <<'PY' >"${WORKDIR}/drain_stream.out" 2>&1 &
import sys, urllib.request
with urllib.request.urlopen("http://127.0.0.1:18081/slow/10/4096/130", timeout=10) as r:
    data = r.read()
if len(data) != 40960:
    raise RuntimeError(f"truncated stream: {len(data)}")
print(f"DRAIN_STREAM_COMPLETE={len(data)}")
PY
DRAIN_FLOW_PID=$!
TRACKED_PIDS+=("$DRAIN_FLOW_PID")

sleep 0.30
"$BIN" drain --dir "${WORKDIR}/node-kharej" "$TCP_P3_ID" >/dev/null
AFTER_DRAIN_BEST="$("$BIN" status --dir "${WORKDIR}/node-kharej" --json | python3 -c 'import json,sys; print(json.load(sys.stdin).get("best_path_id",""))')"
test "$AFTER_DRAIN_BEST" = "$WSS_P3_ID"
for _ in $(seq 1 5); do
  BODY_NEW="$(ip netns exec "$NS_KH" curl -sS --max-time 4 "http://127.0.0.1:18081/")"
  test "$BODY_NEW" = "IRAN_BACKEND_OK"
done
wait "$DRAIN_FLOW_PID"
grep -q "DRAIN_STREAM_COMPLETE=40960" "${WORKDIR}/drain_stream.out"
"$BIN" undrain --dir "${WORKDIR}/node-kharej" "$TCP_P3_ID" >/dev/null
log "   GRACEFUL_PATH_DRAIN=PASS (active 40960B stream finished while new flows routed to wss-tls)"

log "19. Verifying doctor policy check, Phase 3 shutdown, host hygiene & secret redaction..."
"$BIN" doctor --dir "${WORKDIR}/node-kharej" --json | python3 -c '
import json, sys
rep = json.load(sys.stdin)
assert rep["fail_count"] == 0, f"doctor failures: {rep}"
pol = [c for c in rep["checks"] if c["name"] == "policy_config"]
assert len(pol) == 1 and pol[0]["status"] == "PASS", f"expected PASS policy_config check: {pol}"
'
kill -TERM "$P3_KH_PID" "$P3_IR_PID" 2>/dev/null || true
wait "$P3_KH_PID" "$P3_IR_PID" 2>/dev/null || true

HOST_CC_AFTER_P3="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER_P3="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER_P3"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER_P3"

if grep -qE "BEGIN .*PRIVATE KEY|${PAIR_CODE}" "${WORKDIR}/node-iran/logs/"* "${WORKDIR}/node-kharej/logs/"* 2>/dev/null; then
  echo "Error: sensitive secret detected in Phase 3 daemon log files!" >&2
  exit 1
fi
log "   PHASE3_HOST_HYGIENE_AND_REDACTION=PASS"
log "ALL PHASE 1 + PHASE 2 + PHASE 3 NETWORK NAMESPACE E2E CHECKS PASSED."

# ==============================================================================
# PHASE 4 E2E SUITE: UDP, DUAL-STACK IPv6 & PROXY PROTOCOL v2
# ==============================================================================

log "20. Phase 4: Setting up dual-stack IPv6 netns links, IPv6 pairing & UDP/PROXY-v2 mappings..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 18ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 18ms

ip -n "$NS_IR" addr add fd00:200:1::1/64 dev "$VETH_IR" nodad
ip -n "$NS_KH" addr add fd00:200:1::2/64 dev "$VETH_KH" nodad
ip -n "$NS_IR" addr add fd00:200:2::1/64 dev "$VETH2_IR" nodad
ip -n "$NS_KH" addr add fd00:200:2::2/64 dev "$VETH2_KH" nodad

ip netns exec "$NS_IR" ping -6 -c 1 -W 2 fd00:200:1::2 >/dev/null
ip netns exec "$NS_IR" ping -6 -c 1 -W 2 fd00:200:2::2 >/dev/null

"$BIN" init --dir "${WORKDIR}/p4-iran" --role primary >/dev/null
"$BIN" init --dir "${WORKDIR}/p4-kharej" --role secondary >/dev/null

ip netns exec "$NS_IR" "$BIN" pair listen --dir "${WORKDIR}/p4-iran" \
  --bind "[fd00:200:1::1]:18444" --public "[fd00:200:1::1]:18444" >"${WORKDIR}/p4-pair.out" 2>&1 &
P4_PAIR_PID=$!
TRACKED_PIDS+=("$P4_PAIR_PID")

P4_PAIR_CODE=""
for _ in $(seq 1 40); do
  P4_PAIR_CODE="$(grep -oE 'RD1-[A-Z2-7]+' "${WORKDIR}/p4-pair.out" | head -n 1 || true)"
  if [ -n "$P4_PAIR_CODE" ]; then
    break
  fi
  sleep 0.1
done
test -n "$P4_PAIR_CODE"

ip netns exec "$NS_KH" "$BIN" pair join --dir "${WORKDIR}/p4-kharej" "$P4_PAIR_CODE" >/dev/null
wait "$P4_PAIR_PID"
log "   IPV6_PAIRING=PASS"

# Add simultaneous TCP+UDP on shared port (127.0.0.1:28080), PROXY v2 rules (v4 & v6), and IPv6 UDP
"$BIN" map add --dir "${WORKDIR}/p4-kharej" --proto tcp --listen 127.0.0.1:28080 --target 127.0.0.1:19081 >/dev/null
"$BIN" map add --dir "${WORKDIR}/p4-kharej" --proto udp --listen 127.0.0.1:28080 --target 127.0.0.1:19500 >/dev/null
"$BIN" map add --dir "${WORKDIR}/p4-kharej" --proto tcp --proxy-protocol v2 --listen 127.0.0.1:28081 --target 127.0.0.1:19501 >/dev/null
"$BIN" map add --dir "${WORKDIR}/p4-kharej" --proto tcp --proxy-protocol v2 --listen "[::1]:28082" --target "[::1]:19502" >/dev/null
"$BIN" map add --dir "${WORKDIR}/p4-kharej" --proto udp --listen "[::1]:28082" --target "[::1]:19503" >/dev/null

test -s "${WORKDIR}/p4-kharej/mappings.json"
test -s "${WORKDIR}/p4-kharej/mappings.json.bak"
test "$(stat -c '%a' "${WORKDIR}/p4-kharej/mappings.json")" = "600"
test "$(stat -c '%a' "${WORKDIR}/p4-kharej/mappings.json.bak")" = "600"
log "   MAPPINGS_BACKUP_AND_PERMS_0600=PASS"

cat >"${WORKDIR}/p4_backends.py" <<'PY'
import ipaddress, socket, struct, threading, sys

PP_SIG = b"\x0d\x0a\x0d\x0a\x00\x0d\x0a\x51\x55\x49\x54\x0a"

def recv_exact(conn, n):
    buf = bytearray()
    while len(buf) < n:
        chunk = conn.recv(n - len(buf))
        if not chunk:
            raise EOFError("unexpected EOF")
        buf.extend(chunk)
    return bytes(buf)

def serve_ppv2(fam_sock, bind_host, port):
    srv = socket.socket(fam_sock, socket.SOCK_STREAM)
    srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    srv.bind((bind_host, port))
    srv.listen(64)
    def handle(conn):
        with conn:
            hdr = recv_exact(conn, 16)
            if hdr[:12] != PP_SIG:
                raise RuntimeError("bad PROXY v2 sig")
            ver_cmd = hdr[12]
            fam_proto = hdr[13]
            plen = struct.unpack("!H", hdr[14:16])[0]
            body = recv_exact(conn, plen)
            if (ver_cmd & 0xF) != 1:
                raise RuntimeError(f"expected PROXY cmd, got {ver_cmd:#x}")
            fam = fam_proto >> 4
            if fam == 1:
                src_ip = str(ipaddress.IPv4Address(body[0:4]))
                src_port = struct.unpack("!H", body[8:10])[0]
            elif fam == 2:
                src_ip = str(ipaddress.IPv6Address(body[0:16]))
                src_port = struct.unpack("!H", body[32:34])[0]
            else:
                raise RuntimeError(f"unexpected fam {fam}")
            data = conn.recv(4096)
            resp = f"PPV2_OK|{src_ip}|{src_port}|{data.decode('utf-8')}".encode("utf-8")
            conn.sendall(resp)
    while True:
        c, _ = srv.accept()
        threading.Thread(target=handle, args=(c,), daemon=True).start()

def serve_udp_echo(fam_sock, bind_host, port):
    s = socket.socket(fam_sock, socket.SOCK_DGRAM)
    s.bind((bind_host, port))
    while True:
        data, addr = s.recvfrom(65535)
        s.sendto(data, addr)

threading.Thread(target=serve_udp_echo, args=(socket.AF_INET, "127.0.0.1", 19500), daemon=True).start()
threading.Thread(target=serve_ppv2, args=(socket.AF_INET, "127.0.0.1", 19501), daemon=True).start()
threading.Thread(target=serve_ppv2, args=(socket.AF_INET6, "::1", 19502), daemon=True).start()
threading.Thread(target=serve_udp_echo, args=(socket.AF_INET6, "::1", 19503), daemon=True).start()
print("P4_BACKENDS_READY", flush=True)
threading.Event().wait()
PY

ip netns exec "$NS_IR" python3 "${WORKDIR}/p4_backends.py" >"${WORKDIR}/p4-backends.log" 2>&1 &
P4_BKD_PID=$!
TRACKED_PIDS+=("$P4_BKD_PID")
for _ in $(seq 1 30); do
  if grep -q "P4_BACKENDS_READY" "${WORKDIR}/p4-backends.log" 2>/dev/null; then
    break
  fi
  sleep 0.1
done
grep -q "P4_BACKENDS_READY" "${WORKDIR}/p4-backends.log"

log "21. Starting Phase 4 dual-carrier IPv6 daemons ([fd00:200:1::1] tcp-tls + [fd00:200:2::1] wss-tls)..."
ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/p4-iran" \
  --listen "[fd00:200:1::1]:19095" --listen-wss "[fd00:200:2::1]:19444" \
  --heartbeat 400ms --dead-timeout 6s --stall-timeout 900ms \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p4-daemon-iran.log" 2>&1 &
P4_IR_PID=$!
TRACKED_PIDS+=("$P4_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/p4-kharej" \
  --connect "[fd00:200:1::1]:19095,wss://[fd00:200:2::1]:19444/ws" \
  --heartbeat 400ms --dead-timeout 6s --stall-timeout 900ms \
  --reconnect-min 400ms --reconnect-max 1s --healthy-reset 2s \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p4-daemon-kharej.log" 2>&1 &
P4_KH_PID=$!
TRACKED_PIDS+=("$P4_KH_PID")

P4_DUAL_READY=0
for _ in $(seq 1 50); do
  if python3 - "$BIN" "${WORKDIR}/p4-kharej" <<'PY' 2>/dev/null
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
ps = json.loads(subprocess.check_output([bin_path, "paths", "--dir", ddir, "--json"]))
paths = ps.get("active_paths") or []
has_tcp = any(p["info"].get("carrier") == "tcp-tls" and p["info"]["state"] == "UP" for p in paths)
has_wss = any(p["info"].get("carrier") == "wss-tls" and p["info"]["state"] == "UP" for p in paths)
sys.exit(0 if (has_tcp and has_wss) else 1)
PY
  then
    P4_DUAL_READY=1
    break
  fi
  sleep 0.2
done
test "$P4_DUAL_READY" -eq 1
log "   IPV6_DUAL_CARRIER_UP=PASS (tcp-tls + wss-tls over IPv6)"

log "22. Running simultaneous TCP HTTP + UDP IPv4/IPv6 concurrent bursts across same port (28080)..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 10ms loss 1%
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 10ms loss 1%

FD_P4_BEFORE="$(proc_fd_count "$P4_KH_PID")"
ip netns exec "$NS_KH" python3 - <<'PY'
import socket, sys, urllib.request
from concurrent.futures import ThreadPoolExecutor

def tcp_job(i):
    with urllib.request.urlopen("http://127.0.0.1:28080/", timeout=8) as r:
        body = r.read().decode("utf-8")
        if body != "IRAN_BACKEND_OK":
            raise RuntimeError(f"tcp mismatch {i}: {body!r}")

def udp_job_v4(cid):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(5.0)
    try:
        for m in range(15):
            msg = f"udp4-{cid}-{m}".encode("utf-8")
            s.sendto(msg, ("127.0.0.1", 28080))
            got, _ = s.recvfrom(2048)
            if got != msg:
                raise RuntimeError(f"udp4 mismatch: {got!r} != {msg!r}")
    finally:
        s.close()

def udp_job_v6(cid):
    s = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM)
    s.settimeout(5.0)
    try:
        for m in range(10):
            msg = f"udp6-{cid}-{m}".encode("utf-8")
            s.sendto(msg, ("::1", 28082))
            got, _ = s.recvfrom(2048)
            if got != msg:
                raise RuntimeError(f"udp6 mismatch: {got!r} != {msg!r}")
    finally:
        s.close()

with ThreadPoolExecutor(max_workers=12) as ex:
    futs = []
    for i in range(30):
        futs.append(ex.submit(tcp_job, i))
    for c in range(4):
        futs.append(ex.submit(udp_job_v4, c))
    for c in range(3):
        futs.append(ex.submit(udp_job_v6, c))
    for f in futs:
        f.result()
print("CONCURRENT_TCP_AND_UDP_OK")
PY

"$BIN" map list --dir "${WORKDIR}/p4-kharej" --json | python3 -c '
import json, sys
data = json.load(sys.stdin)
pkts_tx = sum(m.get("packets_sent", 0) for m in data["mappings"])
pkts_rx = sum(m.get("packets_received", 0) for m in data["mappings"])
assert pkts_tx >= 90 and pkts_rx >= 90, f"expected >=90 UDP pkts each way, got tx={pkts_tx} rx={pkts_rx}"
print(f"   UDP_PACKET_STATS tx={pkts_tx} rx={pkts_rx}")
'
FD_P4_AFTER="$(proc_fd_count "$P4_KH_PID")"
test "$FD_P4_AFTER" -le $((FD_P4_BEFORE + 16))
log "   SIMULTANEOUS_TCP_UDP_AND_FD_BOUND=PASS (fds: ${FD_P4_BEFORE} -> ${FD_P4_AFTER})"

ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms

log "23. Verifying PROXY Protocol v2 (IPv4 + IPv6) and full IPv6 WSS failover..."
verify_ppv2_ns() {
  ip netns exec "$NS_KH" python3 - <<'PY'
import socket

# IPv4 PROXY v2
s4 = socket.create_connection(("127.0.0.1", 28081), timeout=5)
_, lport4 = s4.getsockname()
s4.sendall(b"HELLO_V4")
resp4 = s4.recv(4096).decode("utf-8")
s4.close()
want4 = f"PPV2_OK|127.0.0.1|{lport4}|HELLO_V4"
assert resp4 == want4, f"IPv4 PROXY v2 mismatch: got={resp4!r} want={want4!r}"

# IPv6 PROXY v2
s6 = socket.socket(socket.AF_INET6, socket.SOCK_STREAM)
s6.settimeout(5)
s6.connect(("::1", 28082))
lport6 = s6.getsockname()[1]
s6.sendall(b"HELLO_V6")
resp6 = s6.recv(4096).decode("utf-8")
s6.close()
want6 = f"PPV2_OK|::1|{lport6}|HELLO_V6"
assert resp6 == want6, f"IPv6 PROXY v2 mismatch: got={resp6!r} want={want6!r}"
print("PPV2_V4_V6_VERIFIED")
PY
}

verify_ppv2_ns
log "   PROXY_PROTOCOL_V2_IPV4_IPV6=PASS"

# Block IPv6 tcp-tls path completely -> must fail over to IPv6 wss-tls seamlessly for TCP(PPV2) + UDP!
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem loss 100%

P4_WSS_SW=0
for _ in $(seq 1 40); do
  if python3 - "$BIN" "${WORKDIR}/p4-kharej" <<'PY' 2>/dev/null
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
st = json.loads(subprocess.check_output([bin_path, "status", "--dir", ddir, "--json"]))
sys.exit(0 if str(st.get("best_path_id", "")).startswith("wss-tls:") else 1)
PY
  then
    P4_WSS_SW=1
    break
  fi
  sleep 0.2
done
test "$P4_WSS_SW" -eq 1

verify_ppv2_ns
ip netns exec "$NS_KH" python3 - <<'PY'
import socket
s6 = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM)
s6.settimeout(5)
s6.sendto(b"failover-ipv6-udp-over-wss", ("::1", 28082))
got, _ = s6.recvfrom(2048)
s6.close()
assert got == b"failover-ipv6-udp-over-wss", f"unexpected failover udp6 reply: {got!r}"
PY
log "   IPV6_WSS_FAILOVER_TCP_AND_UDP=PASS"

log "24. Verifying doctor (Phase 4 stores), shutdown, host hygiene & secret redaction..."
"$BIN" doctor --dir "${WORKDIR}/p4-kharej" --json | python3 -c '
import json, sys
rep = json.load(sys.stdin)
assert rep["fail_count"] == 0, f"doctor failures in Phase 4: {rep}"
'
kill -TERM "$P4_KH_PID" "$P4_IR_PID" "$P4_BKD_PID" 2>/dev/null || true
wait "$P4_KH_PID" "$P4_IR_PID" 2>/dev/null || true

HOST_CC_AFTER_P4="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER_P4="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
HOST_IPV6_AFTER_P4="$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null || echo unknown)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER_P4"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER_P4"
test "$HOST_IPV6_BEFORE" = "$HOST_IPV6_AFTER_P4"

if grep -qE "BEGIN .*PRIVATE KEY|${P4_PAIR_CODE}" "${WORKDIR}/p4-iran/logs/"* "${WORKDIR}/p4-kharej/logs/"* 2>/dev/null; then
  echo "Error: sensitive secret detected in Phase 4 daemon log files!" >&2
  exit 1
fi
log "   PHASE4_HOST_HYGIENE_AND_REDACTION=PASS"
log "ALL PHASE 1 + PHASE 2 + PHASE 3 + PHASE 4 NETWORK NAMESPACE E2E CHECKS PASSED."

# ==============================================================================
# PHASE 5 E2E SUITE: WEB PANEL, METRICS, TELEGRAM BOT & ZERO DATA-PLANE IMPACT
# ==============================================================================

log "25. Phase 5: Starting mock Telegram Bot API, configuring 0600 bot.yaml/.bak, panel & standalone bot..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 18ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 18ms

E2E_BOT_TOKEN="555123456:Phase5SecretBotTokenForNetnsE2E999"
E2E_BOT_OLD_TOKEN="444000111:OldRotatedSecretBotTokenValue111"
E2E_PANEL_TOKEN="Phase5PanelBearerSecretToken777"
OWNER_CHAT_ID="777000111"
INTRUDER_CHAT_ID="999000888"

cat >"${WORKDIR}/mock_telegram.py" <<'PY'
import json, sys, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
STATE_LOCK = threading.Lock()
FAIL_MODE = False
SENT = []
UPDATES = []
NEXT_UID = 100

class TGHandler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        return

    def _read_json(self):
        n = int(self.headers.get("Content-Length", "0") or 0)
        if n <= 0:
            return {}
        return json.loads(self.rfile.read(n).decode("utf-8"))

    def _reply(self, code, obj):
        raw = json.dumps(obj).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path == "/_mock/sent":
            with STATE_LOCK:
                self._reply(200, {"sent": list(SENT)})
            return
        self._reply(404, {"error": "not found"})

    def do_POST(self):
        global FAIL_MODE, NEXT_UID
        body = self._read_json()

        if self.path == "/_mock/set_fail":
            with STATE_LOCK:
                FAIL_MODE = bool(body.get("fail", False))
            self._reply(200, {"fail": FAIL_MODE})
            return

        if self.path == "/_mock/push_update":
            with STATE_LOCK:
                NEXT_UID += 1
                UPDATES.append({
                    "update_id": NEXT_UID,
                    "message": {
                        "message_id": NEXT_UID,
                        "chat": {"id": int(body["chat_id"]), "type": "private"},
                        "text": str(body["text"]),
                    }
                })
            self._reply(200, {"ok": True, "update_id": NEXT_UID})
            return

        with STATE_LOCK:
            fail = FAIL_MODE

        if self.path.endswith("/getMe"):
            if fail:
                self._reply(500, {"ok": False, "error_code": 500, "description": "simulated outage on " + self.path})
                return
            self._reply(200, {"ok": True, "result": {"id": 555123456, "is_bot": True, "first_name": "RaahDaro", "username": "raah_daro_e2e_bot"}})
            return

        if self.path.endswith("/getUpdates"):
            if fail:
                self._reply(500, {"ok": False, "error_code": 500, "description": "simulated outage on " + self.path})
                return
            offset = int(body.get("offset", 0) or 0)
            with STATE_LOCK:
                out = [u for u in UPDATES if u["update_id"] >= offset]
                UPDATES[:] = [u for u in UPDATES if u["update_id"] >= offset and u not in out]
            self._reply(200, {"ok": True, "result": out})
            return

        if self.path.endswith("/sendMessage"):
            if fail:
                self._reply(500, {"ok": False, "error_code": 500, "description": "simulated outage on https://api.telegram.org" + self.path})
                return
            with STATE_LOCK:
                SENT.append({"chat_id": int(body["chat_id"]), "text": str(body["text"])})
                mid = len(SENT)
            self._reply(200, {"ok": True, "result": {"message_id": mid}})
            return

        self._reply(404, {"ok": False, "error_code": 404, "description": "unknown method"})

ThreadingHTTPServer(("127.0.0.1", PORT), TGHandler).serve_forever()
PY

ip netns exec "$NS_KH" python3 "${WORKDIR}/mock_telegram.py" 18999 >"${WORKDIR}/p5-mock-tg.log" 2>&1 &
P5_MOCK_TG_PID=$!
TRACKED_PIDS+=("$P5_MOCK_TG_PID")
for _ in $(seq 1 30); do
  if ip netns exec "$NS_KH" curl -sS "http://127.0.0.1:18999/_mock/sent" >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done

ip netns exec "$NS_IR" python3 "${WORKDIR}/p4_backends.py" >"${WORKDIR}/p5-backends.log" 2>&1 &
P5_BKD_PID=$!
TRACKED_PIDS+=("$P5_BKD_PID")
for _ in $(seq 1 30); do
  if grep -q "P4_BACKENDS_READY" "${WORKDIR}/p5-backends.log" 2>/dev/null; then
    break
  fi
  sleep 0.1
done

# Initialize bot.yaml twice via RAAH_DARO_BOT_TOKEN env var to verify .bak backup & 0600 perms
RAAH_DARO_BOT_TOKEN="$E2E_BOT_OLD_TOKEN" "$BIN" bot init --dir "${WORKDIR}/p4-kharej" \
  --chat-ids "$OWNER_CHAT_ID" --api-base-url "http://127.0.0.1:18999" \
  --poll-interval 300ms --long-poll-timeout 1s --cooldown 2s --queue-max 50 >/dev/null

BOT_INIT_OUT="$(RAAH_DARO_BOT_TOKEN="$E2E_BOT_TOKEN" "$BIN" bot init --dir "${WORKDIR}/p4-kharej" \
  --chat-ids "$OWNER_CHAT_ID" --api-base-url "http://127.0.0.1:18999" \
  --poll-interval 300ms --long-poll-timeout 1s --cooldown 2s --queue-max 50 --force --json)"

if echo "$BOT_INIT_OUT" | grep -q "$E2E_BOT_TOKEN"; then
  echo "Error: bot init leaked raw bot_token to output!" >&2
  exit 1
fi
test -s "${WORKDIR}/p4-kharej/bot.yaml"
test -s "${WORKDIR}/p4-kharej/bot.yaml.bak"
test "$(stat -c '%a' "${WORKDIR}/p4-kharej/bot.yaml")" = "600"
test "$(stat -c '%a' "${WORKDIR}/p4-kharej/bot.yaml.bak")" = "600"
log "   BOT_CONFIG_BACKUP_AND_PERMS_0600=PASS"

ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/p4-iran" \
  --listen 10.200.1.1:19096 --listen-wss 10.200.2.1:19446 \
  --heartbeat 400ms --dead-timeout 3s --stall-timeout 900ms \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p5-daemon-iran.log" 2>&1 &
P5_IR_PID=$!
TRACKED_PIDS+=("$P5_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/p4-kharej" \
  --connect 10.200.1.1:19096,wss://10.200.2.1:19446/ws \
  --panel-listen 127.0.0.1:18088 --panel-token "$E2E_PANEL_TOKEN" \
  --heartbeat 400ms --dead-timeout 3s --stall-timeout 900ms \
  --reconnect-min 350ms --reconnect-max 1s --healthy-reset 2s \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p5-daemon-kharej.log" 2>&1 &
P5_KH_PID=$!
TRACKED_PIDS+=("$P5_KH_PID")

wait_http_ns "$NS_KH" "http://127.0.0.1:28080/" "IRAN_BACKEND_OK" 50 0.2

P5_DUAL_READY=0
for _ in $(seq 1 50); do
  if python3 - "$BIN" "${WORKDIR}/p4-kharej" <<'PY' 2>/dev/null
import json, subprocess, sys
bin_path, ddir = sys.argv[1], sys.argv[2]
st = json.loads(subprocess.check_output([bin_path, "status", "--dir", ddir, "--json"]))
ps = json.loads(subprocess.check_output([bin_path, "paths", "--dir", ddir, "--json"]))
paths = ps.get("active_paths") or []
has_tcp = any(p["info"].get("carrier") == "tcp-tls" and p["info"]["state"] == "UP" for p in paths)
has_wss = any(p["info"].get("carrier") == "wss-tls" and p["info"]["state"] == "UP" for p in paths)
sys.exit(0 if (st.get("peer_reachable") and has_tcp and has_wss) else 1)
PY
  then
    P5_DUAL_READY=1
    break
  fi
  sleep 0.2
done
test "$P5_DUAL_READY" -eq 1

# Start standalone web panel process AND standalone Telegram bot process in $NS_KH
ip netns exec "$NS_KH" "$BIN" panel --dir "${WORKDIR}/p4-kharej" --listen 127.0.0.1:18089 >"${WORKDIR}/p5-panel-standalone.log" 2>&1 &
P5_PANEL_PID=$!
TRACKED_PIDS+=("$P5_PANEL_PID")

ip netns exec "$NS_KH" "$BIN" bot run --dir "${WORKDIR}/p4-kharej" >"${WORKDIR}/p5-bot.log" 2>&1 &
P5_BOT_PID=$!
TRACKED_PIDS+=("$P5_BOT_PID")

sleep 0.6

log "26. Verifying read-only web panel, auth (401/200), method lock (405), /metrics & Telegram bot commands..."
ip netns exec "$NS_KH" python3 - "$E2E_PANEL_TOKEN" "$E2E_BOT_TOKEN" <<'PY'
import json, sys, urllib.error, urllib.request

panel_tok, bot_tok = sys.argv[1], sys.argv[2]

def req(url, method="GET", token=None, body=None):
    r = urllib.request.Request(url, data=body, method=method)
    if token:
        r.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(r, timeout=4) as resp:
            return resp.status, dict(resp.headers), resp.read().decode("utf-8")
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read().decode("utf-8")

# Static UI + security headers
code, hdrs, html = req("http://127.0.0.1:18088/")
assert code == 200 and 'dir="rtl"' in html, f"bad UI root: {code}"
assert hdrs.get("X-Frame-Options") == "DENY" and hdrs.get("X-Content-Type-Options") == "nosniff"

# Unauthenticated API must return 401; valid token returns 200
code401, _, _ = req("http://127.0.0.1:18088/api/v1/status")
assert code401 == 401, f"expected 401 without token, got {code401}"

for ep in ["/api/v1/status", "/api/v1/paths", "/api/v1/peers", "/api/v1/mappings", "/api/v1/policy", "/api/v1/transports", "/api/v1/events", "/api/v1/logs", "/api/v1/doctor"]:
    c, _, body = req("http://127.0.0.1:18088" + ep, token=panel_tok)
    assert c == 200, f"GET {ep} failed: {c} {body}"
    assert bot_tok not in body and panel_tok not in body, f"secret leak in {ep}!"

mc, _, metrics_txt = req("http://127.0.0.1:18088/metrics", token=panel_tok)
assert mc == 200 and "raah_daro_peer_reachable{" in metrics_txt and "raah_daro_path_score{" in metrics_txt

# Strict read-only enforcement (405 on POST/DELETE, 404 on unmounted mutating GET routes)
for m in ["POST", "PUT", "DELETE", "PATCH"]:
    c405, _, _ = req("http://127.0.0.1:18088/api/v1/policy/mode", method=m, token=panel_tok, body=b'{"mode":"pinned"}')
    assert c405 == 405, f"expected 405 on {m}, got {c405}"
c404, _, _ = req("http://127.0.0.1:18088/api/v1/policy/mode", method="GET", token=panel_tok)
assert c404 == 404, f"expected 404 on unmounted mutating GET, got {c404}"

# Standalone panel also live
sc, _, sbody = req("http://127.0.0.1:18089/api/v1/status")
assert sc == 200 and json.loads(sbody)["peer_reachable"] is True
print("WEB_PANEL_READONLY_AUTH_METRICS_OK")
PY
log "   WEB_PANEL_READONLY_AUTH_AND_METRICS=PASS"

# Test Telegram owner commands + unauthorized chat rejection
ip netns exec "$NS_KH" python3 - "$INTRUDER_CHAT_ID" "$OWNER_CHAT_ID" <<'PY'
import json, sys, urllib.request
intruder, owner = int(sys.argv[1]), int(sys.argv[2])

def push(cid, txt):
    r = urllib.request.Request(
        "http://127.0.0.1:18999/_mock/push_update",
        data=json.dumps({"chat_id": cid, "text": txt}).encode("utf-8"),
        method="POST",
    )
    with urllib.request.urlopen(r, timeout=3) as resp:
        assert resp.status == 200

push(intruder, "/status")
push(owner, "/status")
push(owner, "/paths")
push(owner, "/mappings")
push(owner, "/doctor")
PY

BOT_CMDS_OK=0
for _ in $(seq 1 35); do
  if ip netns exec "$NS_KH" python3 - "$OWNER_CHAT_ID" "$INTRUDER_CHAT_ID" <<'PY' 2>/dev/null
import json, sys, urllib.request
owner, intruder = int(sys.argv[1]), int(sys.argv[2])
with urllib.request.urlopen("http://127.0.0.1:18999/_mock/sent", timeout=3) as r:
    sent = json.load(r).get("sent") or []
owner_msgs = [m["text"] for m in sent if m["chat_id"] == owner]
intruder_msgs = [m for m in sent if m["chat_id"] == intruder]
assert len(intruder_msgs) == 0, f"bot replied to intruder chat: {intruder_msgs}"
joined = "\n---\n".join(owner_msgs)
if ("Peer Reachable" in joined and "tcp-tls:" in joined and "127.0.0.1:28080" in joined and "Doctor Report:" in joined):
    sys.exit(0)
sys.exit(1)
PY
  then
    BOT_CMDS_OK=1
    break
  fi
  sleep 0.2
done
test "$BOT_CMDS_OK" -eq 1
log "   TELEGRAM_BOT_COMMANDS_AND_AUTHZ=PASS"

log "27. Fault-injection: blackholing Telegram & SIGKILLing standalone panel + bot mid-stream..."
FD_P5_BEFORE="$(proc_fd_count "$P5_KH_PID")"

ip netns exec "$NS_KH" python3 - <<'PY' >"${WORKDIR}/p5_dataplane.out" 2>&1 &
import socket, time, urllib.request
end = time.time() + 4.0
tcp_ok = 0
udp_ok = 0
sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
sock.settimeout(3.0)
try:
    while time.time() < end:
        with urllib.request.urlopen("http://127.0.0.1:28080/", timeout=4) as r:
            if r.read().decode("utf-8") != "IRAN_BACKEND_OK":
                raise RuntimeError("tcp body mismatch")
        tcp_ok += 1
        msg = f"p5-dp-{udp_ok}".encode("utf-8")
        sock.sendto(msg, ("127.0.0.1", 28080))
        got, _ = sock.recvfrom(2048)
        if got != msg:
            raise RuntimeError("udp reply mismatch")
        udp_ok += 1
        time.sleep(0.05)
finally:
    sock.close()
assert tcp_ok >= 15 and udp_ok >= 15, f"insufficient cycles: tcp={tcp_ok} udp={udp_ok}"
print(f"P5_DATAPLANE_ZERO_IMPACT tcp_ok={tcp_ok} udp_ok={udp_ok}")
PY
P5_DP_PID=$!
TRACKED_PIDS+=("$P5_DP_PID")

sleep 0.8
ip netns exec "$NS_KH" curl -sS -X POST "http://127.0.0.1:18999/_mock/set_fail" -d '{"fail":true}' >/dev/null
ip netns exec "$NS_KH" curl -sS -X POST -H "Authorization: Bearer ${E2E_PANEL_TOKEN}" "http://127.0.0.1:18088/api/v1/policy/mode" -d '{"mode":"pinned"}' >/dev/null || true
kill -KILL "$P5_PANEL_PID" "$P5_BOT_PID" 2>/dev/null || true
wait "$P5_PANEL_PID" "$P5_BOT_PID" 2>/dev/null || true

wait "$P5_DP_PID"
grep -q "P5_DATAPLANE_ZERO_IMPACT" "${WORKDIR}/p5_dataplane.out"
log "   ZERO_DATA_PLANE_IMPACT_ON_PANEL_BOT_KILL=PASS ($(cat "${WORKDIR}/p5_dataplane.out"))"

log "28. Testing persistent alert queueing during Telegram outage & all_paths_lost -> paths_recovered delivery..."
ip netns exec "$NS_KH" "$BIN" bot run --dir "${WORKDIR}/p4-kharej" >"${WORKDIR}/p5-bot-restart.log" 2>&1 &
P5_BOT_PID=$!
TRACKED_PIDS+=("$P5_BOT_PID")
sleep 0.8

# Sever BOTH paths so peer becomes completely unreachable while Telegram API is STILL failing
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem loss 100%
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem loss 100%
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem loss 100%

P5_OUTAGE_QUEUED=0
for _ in $(seq 1 40); do
  if ip netns exec "$NS_KH" python3 - "${WORKDIR}/p4-kharej/bot-alerts.queue.json" "$E2E_PANEL_TOKEN" <<'PY' 2>/dev/null
import json, os, sys, urllib.request
qpath, tok = sys.argv[1], sys.argv[2]
req = urllib.request.Request("http://127.0.0.1:18088/api/v1/status", headers={"Authorization": "Bearer " + tok})
with urllib.request.urlopen(req, timeout=3) as r:
    st = json.load(r)
if st.get("peer_reachable") is not False or not st.get("unreachable_since") or not st.get("last_peer_seen_at"):
    sys.exit(1)
if not os.path.exists(qpath):
    sys.exit(1)
with open(qpath) as f:
    q = json.load(f) or []
if any(item.get("key") == "all_paths_lost" for item in q):
    sys.exit(0)
sys.exit(1)
PY
  then
    P5_OUTAGE_QUEUED=1
    break
  fi
  sleep 0.25
done
test "$P5_OUTAGE_QUEUED" -eq 1
test "$(stat -c '%a' "${WORKDIR}/p4-kharej/bot-alerts.queue.json")" = "600"
log "   PERSISTENT_OUTAGE_QUEUE_0600=PASS"

# Unblock Telegram mock API -> verify queued all_paths_lost alert (with exact timestamp) drains!
ip netns exec "$NS_KH" curl -sS -X POST "http://127.0.0.1:18999/_mock/set_fail" -d '{"fail":false}' >/dev/null

P5_ALERT_DELIVERED=0
for _ in $(seq 1 35); do
  if ip netns exec "$NS_KH" python3 - "$OWNER_CHAT_ID" <<'PY' 2>/dev/null
import json, sys, urllib.request
owner = int(sys.argv[1])
with urllib.request.urlopen("http://127.0.0.1:18999/_mock/sent", timeout=3) as r:
    sent = json.load(r).get("sent") or []
msgs = [m["text"] for m in sent if m["chat_id"] == owner]
sys.exit(0 if any("All Tunnel Paths Lost" in t and "Last Peer Seen:" in t for t in msgs) else 1)
PY
  then
    P5_ALERT_DELIVERED=1
    break
  fi
  sleep 0.2
done
test "$P5_ALERT_DELIVERED" -eq 1
log "   QUEUED_UNREACHABLE_ALERT_DELIVERED=PASS"

# Restore links -> verify peer recovery + Tunnel Recovered Telegram alert!
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 18ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 18ms

P5_RECOVER_ALERT=0
for _ in $(seq 1 40); do
  if ip netns exec "$NS_KH" python3 - "$OWNER_CHAT_ID" <<'PY' 2>/dev/null
import json, sys, urllib.request
owner = int(sys.argv[1])
with urllib.request.urlopen("http://127.0.0.1:18999/_mock/sent", timeout=3) as r:
    sent = json.load(r).get("sent") or []
msgs = [m["text"] for m in sent if m["chat_id"] == owner]
sys.exit(0 if any("Tunnel Recovered" in t for t in msgs) else 1)
PY
  then
    P5_RECOVER_ALERT=1
    break
  fi
  sleep 0.25
done
test "$P5_RECOVER_ALERT" -eq 1
wait_http_ns "$NS_KH" "http://127.0.0.1:28080/" "IRAN_BACKEND_OK" 40 0.2
log "   RECOVERY_ALERT_AND_TRAFFIC_OK=PASS"

FD_P5_AFTER="$(proc_fd_count "$P5_KH_PID")"
test "$FD_P5_AFTER" -le $((FD_P5_BEFORE + 16))
log "   PHASE5_FD_BOUND=PASS (fds: ${FD_P5_BEFORE} -> ${FD_P5_AFTER})"

log "29. Shutting down Phase 5 processes and verifying file permissions, secret redaction & host hygiene..."
kill -TERM "$P5_BOT_PID" "$P5_KH_PID" "$P5_IR_PID" "$P5_BKD_PID" "$P5_MOCK_TG_PID" 2>/dev/null || true
wait "$P5_BOT_PID" "$P5_KH_PID" "$P5_IR_PID" 2>/dev/null || true

HOST_CC_AFTER_P5="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER_P5="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
HOST_IPV6_AFTER_P5="$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null || echo unknown)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER_P5"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER_P5"
test "$HOST_IPV6_BEFORE" = "$HOST_IPV6_AFTER_P5"

if grep -qE "BEGIN .*PRIVATE KEY|${P4_PAIR_CODE}|${E2E_BOT_TOKEN}|${E2E_BOT_OLD_TOKEN}|${E2E_PANEL_TOKEN}" \
  "${WORKDIR}/p4-iran/logs/"* "${WORKDIR}/p4-kharej/logs/"* "${WORKDIR}/p4-kharej/bot-alerts.queue.json" \
  "${WORKDIR}/p5-bot.log" "${WORKDIR}/p5-bot-restart.log" 2>/dev/null; then
  echo "Error: sensitive secret detected in Phase 5 logs or queue files!" >&2
  exit 1
fi
log "   PHASE5_HOST_HYGIENE_AND_SECRET_REDACTION=PASS"

# ==============================================================================
# PHASE 6 E2E SUITE: READ-ONLY XRAY & 3x-ui INTEGRATION (UNTOUCHED SERVICES)
# ==============================================================================

log "30. Phase 6: Starting untouched mock Xray backends, commented Xray config, dummy x-ui.db & mock 3x-ui REST API..."
P6_XUI_USER="xuiOwnerAdmin"
P6_XUI_PASS="P6XuiSecretPassword!987"
P6_XUI_COOKIE="P6XuiSessionCookieSecret456"
P6_CLIENT_UUID="99999999-8888-7777-6666-555555555555"
P6_REALITY_PRIV="P6_SUPER_SECRET_REALITY_PRIVKEY_321"

mkdir -p "${WORKDIR}/p6-xray" "${WORKDIR}/p6-iran" "${WORKDIR}/p6-kharej"

cat >"${WORKDIR}/p6-xray/config.json" <<EOF
{
  // Realistic commented Xray config - MUST remain byte-for-byte untouched
  "inbounds": [
    {
      "tag": "api",
      "listen": "127.0.0.1",
      "port": 62789,
      "protocol": "dokodemo-door",
      "settings": { "address": "127.0.0.1" }
    },
    {
      "tag": "xray-vless-ppv2",
      "listen": "127.0.0.1",
      "port": 24430,
      "protocol": "vless",
      "settings": {
        "clients": [{ "id": "${P6_CLIENT_UUID}", "email": "owner@p6.local" }],
        "decryption": "none",
      },
      "streamSettings": {
        "network": "tcp",
        "security": "reality",
        "realitySettings": { "privateKey": "${P6_REALITY_PRIV}" },
        "sockopt": { "acceptProxyProtocol": true }
      }
    },
    {
      "tag": "xray-ss-dual",
      "listen": "0.0.0.0",
      "port": 24431,
      "protocol": "shadowsocks",
      "settings": { "network": "tcp,udp", "password": "${P6_XUI_PASS}" },
      "streamSettings": { "network": "tcp" }
    }
  ]
}
EOF

printf 'SQLite format 3\000DUMMY_3XUI_DB_DO_NOT_TOUCH' > "${WORKDIR}/p6-xray/x-ui.db"
XRAY_CFG_SHA_BEFORE="$(sha256sum "${WORKDIR}/p6-xray/config.json" | awk '{print $1}')"
XUI_DB_SHA_BEFORE="$(sha256sum "${WORKDIR}/p6-xray/x-ui.db" | awk '{print $1}')"

cat >"${WORKDIR}/p6_mock_xray_and_xui.py" <<'PY'
import http.cookies, json, socket, struct, sys, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

XUI_USER = sys.argv[1]
XUI_PASS = sys.argv[2]
XUI_COOKIE = sys.argv[3]
CLIENT_UUID = sys.argv[4]

PROXY_SIG = b"\r\n\r\n\x00\r\nQUIT\n"
MUTATION_ATTEMPTS = []

def recv_exact(sock, n):
    buf = bytearray()
    while len(buf) < n:
        chunk = sock.recv(n - len(buf))
        if not chunk:
            raise EOFError("unexpected EOF")
        buf.extend(chunk)
    return bytes(buf)

def parse_proxy_v2_and_echo(conn):
    try:
        hdr = recv_exact(conn, 16)
        if hdr[:12] != PROXY_SIG:
            conn.sendall(b"ERR_INVALID_PROXY_V2_SIG")
            return
        ver_cmd = hdr[12]
        fam_proto = hdr[13]
        plen = struct.unpack("!H", hdr[14:16])[0]
        payload = recv_exact(conn, plen) if plen > 0 else b""
        fam = fam_proto >> 4
        if fam == 1 and plen >= 12:
            src_ip = socket.inet_ntop(socket.AF_INET, payload[0:4])
            sport = struct.unpack("!H", payload[8:10])[0]
        elif fam == 2 and plen >= 36:
            src_ip = socket.inet_ntop(socket.AF_INET6, payload[0:16])
            sport = struct.unpack("!H", payload[32:34])[0]
        else:
            src_ip, sport = "unknown", 0
        body = conn.recv(4096)
        conn.sendall(f"XRAY_PPV2_OK src={src_ip}:{sport} cmd={ver_cmd & 0x0f} body={body.decode('utf-8', 'replace')}".encode("utf-8"))
    finally:
        conn.close()

def run_ppv2_tcp(family, bind_ip, port):
    s = socket.socket(family, socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind((bind_ip, port))
    s.listen(32)
    while True:
        c, _ = s.accept()
        threading.Thread(target=parse_proxy_v2_and_echo, args=(c,), daemon=True).start()

def run_plain_tcp_echo(bind_ip, port):
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind((bind_ip, port))
    s.listen(32)
    while True:
        c, _ = s.accept()
        def h(conn=c):
            try:
                data = conn.recv(4096)
                if data:
                    conn.sendall(b"XRAY_SS_TCP:" + data)
            finally:
                conn.close()
        threading.Thread(target=h, daemon=True).start()

def run_udp_echo(bind_ip, port):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind((bind_ip, port))
    while True:
        data, addr = s.recvfrom(4096)
        s.sendto(b"XRAY_SS_UDP:" + data, addr)

class XUIHandler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        return

    def _send_json(self, code, obj, extra_cookie=None):
        raw = json.dumps(obj).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        if extra_cookie:
            self.send_header("Set-Cookie", extra_cookie)
        self.end_headers()
        self.wfile.write(raw)

    def do_POST(self):
        if self.path == "/subpath/login":
            n = int(self.headers.get("Content-Length", "0") or 0)
            req = json.loads(self.rfile.read(n).decode("utf-8")) if n > 0 else {}
            if req.get("username") != XUI_USER or req.get("password") != XUI_PASS:
                self._send_json(200, {"success": False, "msg": "bad login"})
                return
            self._send_json(200, {"success": True, "msg": "", "obj": None}, extra_cookie=f"3x-ui={XUI_COOKIE}; Path=/; HttpOnly")
            return
        if any(tok in self.path for tok in ("add", "update", "del", "restart")):
            MUTATION_ATTEMPTS.append(self.path)
        self._send_json(404, {"success": False, "msg": "not found"})

    def do_GET(self):
        if self.path == "/subpath/_health":
            self._send_json(200, {"ok": True, "mutations": list(MUTATION_ATTEMPTS)})
            return
        if self.path == "/subpath/panel/api/inbounds/list":
            c = http.cookies.SimpleCookie(self.headers.get("Cookie", ""))
            if "3x-ui" not in c or c["3x-ui"].value != XUI_COOKIE:
                self._send_json(401, {"success": False, "msg": "unauthorized"})
                return
            inbounds = [
                {
                    "id": 1,
                    "enable": True,
                    "remark": "vless-ppv2-v4",
                    "listen": "127.0.0.1",
                    "port": 24430,
                    "protocol": "vless",
                    "settings": json.dumps({"clients": [{"id": CLIENT_UUID, "email": "vip"}], "decryption": "none"}),
                    "streamSettings": json.dumps({"network": "tcp", "security": "reality", "sockopt": {"acceptProxyProtocol": True}}),
                    "tag": "inbound-24430",
                },
                {
                    "id": 2,
                    "enable": True,
                    "remark": "ss-tcp-udp",
                    "listen": "0.0.0.0",
                    "port": 24431,
                    "protocol": "shadowsocks",
                    "settings": json.dumps({"network": "tcp,udp", "password": XUI_PASS}),
                    "streamSettings": json.dumps({"network": "tcp"}),
                    "tag": "inbound-24431",
                },
                {
                    "id": 3,
                    "enable": True,
                    "remark": "dokodemo-v6-ppv2",
                    "listen": "::1",
                    "port": 24432,
                    "protocol": "dokodemo-door",
                    "settings": json.dumps({"network": "tcp", "address": "::1"}),
                    "streamSettings": json.dumps({"network": "tcp", "tcpSettings": {"acceptProxyProtocol": True}}),
                    "tag": "inbound-24432",
                },
                {
                    "id": 4,
                    "enable": False,
                    "remark": "disabled-test",
                    "listen": "0.0.0.0",
                    "port": 24433,
                    "protocol": "vmess",
                    "settings": "{}",
                    "streamSettings": json.dumps({"network": "tcp"}),
                    "tag": "inbound-24433",
                },
                {
                    "id": 99,
                    "enable": True,
                    "remark": "panel-api",
                    "listen": "127.0.0.1",
                    "port": 62789,
                    "protocol": "dokodemo-door",
                    "settings": "{}",
                    "streamSettings": json.dumps({"network": "tcp"}),
                    "tag": "api",
                },
            ]
            self._send_json(200, {"success": True, "msg": "", "obj": inbounds})
            return
        self._send_json(404, {"success": False, "msg": "not found"})

threading.Thread(target=run_ppv2_tcp, args=(socket.AF_INET, "127.0.0.1", 24430), daemon=True).start()
threading.Thread(target=run_plain_tcp_echo, args=("127.0.0.1", 24431), daemon=True).start()
threading.Thread(target=run_udp_echo, args=("127.0.0.1", 24431), daemon=True).start()
threading.Thread(target=run_ppv2_tcp, args=(socket.AF_INET6, "::1", 24432), daemon=True).start()
print("P6_MOCK_SERVICES_READY", flush=True)
ThreadingHTTPServer(("127.0.0.1", 22053), XUIHandler).serve_forever()
PY

ip netns exec "$NS_KH" python3 "${WORKDIR}/p6_mock_xray_and_xui.py" \
  "$P6_XUI_USER" "$P6_XUI_PASS" "$P6_XUI_COOKIE" "$P6_CLIENT_UUID" >"${WORKDIR}/p6-xray.log" 2>&1 &
P6_XRAY_PID=$!
TRACKED_PIDS+=("$P6_XRAY_PID")
for _ in $(seq 1 30); do
  if grep -q "P6_MOCK_SERVICES_READY" "${WORKDIR}/p6-xray.log" 2>/dev/null; then
    break
  fi
  sleep 0.1
done

# Pre-check: direct Xray access works before Raah-Daro is involved
ip netns exec "$NS_KH" python3 - <<'PY'
import socket
s = socket.create_connection(("127.0.0.1", 24431), timeout=3)
s.sendall(b"DIRECT_PRE")
assert s.recv(1024) == b"XRAY_SS_TCP:DIRECT_PRE"
s.close()
PY

log "31. Running read-only integrate discover & plan (Xray config + 3x-ui REST API) with zero secret leaks..."
ip netns exec "$NS_KH" env RAAH_DARO_XUI_USER="$P6_XUI_USER" RAAH_DARO_XUI_PASS="$P6_XUI_PASS" \
  "$BIN" integrate discover --xui-url "http://127.0.0.1:22053/subpath" --json > "${WORKDIR}/p6-xui-discovery.json"
ip netns exec "$NS_KH" "$BIN" integrate discover --xray-config "${WORKDIR}/p6-xray/config.json" --json > "${WORKDIR}/p6-xray-discovery.json"

for secret in "$P6_XUI_USER" "$P6_XUI_PASS" "$P6_XUI_COOKIE" "$P6_CLIENT_UUID" "$P6_REALITY_PRIV"; do
  if grep -qF "$secret" "${WORKDIR}/p6-xui-discovery.json" "${WORKDIR}/p6-xray-discovery.json"; then
    echo "Error: secret $secret leaked into discovery JSON!" >&2
    exit 1
  fi
done

"$BIN" init --dir "${WORKDIR}/p6-iran" --role primary >/dev/null
"$BIN" init --dir "${WORKDIR}/p6-kharej" --role secondary >/dev/null

# Pair Phase 6 nodes over ephemeral veth in isolated netns
ip netns exec "$NS_IR" "$BIN" pair listen --dir "${WORKDIR}/p6-iran" --bind 10.200.1.1:19105 --public 10.200.1.1:19105 --ttl 2m >"${WORKDIR}/p6-pair.log" 2>&1 &
P6_PAIR_PID=$!
TRACKED_PIDS+=("$P6_PAIR_PID")
P6_PAIR_CODE=""
for _ in $(seq 1 40); do
  if grep -q "RD1-" "${WORKDIR}/p6-pair.log" 2>/dev/null; then
    P6_PAIR_CODE="$(grep -oE 'RD1-[A-Z0-9=]+' "${WORKDIR}/p6-pair.log" | head -n1)"
    break
  fi
  sleep 0.1
done
test -n "$P6_PAIR_CODE"
ip netns exec "$NS_KH" "$BIN" pair join --dir "${WORKDIR}/p6-kharej" "$P6_PAIR_CODE" >/dev/null
wait "$P6_PAIR_PID" 2>/dev/null || true

# Seed 1 pre-existing mapping on Iran node to test 0600 .bak preservation across transactional apply
"$BIN" map add --dir "${WORKDIR}/p6-iran" --proto tcp --listen 0.0.0.0:29999 --target 127.0.0.1:29999 >/dev/null
P6_PRE_MAP_SHA="$(sha256sum "${WORKDIR}/p6-iran/mappings.json" | awk '{print $1}')"

log "32. Testing integrate plan, dry-run, transactional apply (.bak 0600) & idempotency..."
"$BIN" integrate plan --dir "${WORKDIR}/p6-iran" --from-discovery "${WORKDIR}/p6-xui-discovery.json" --emit-commands --json > "${WORKDIR}/p6-plan.json"

python3 - "${WORKDIR}/p6-plan.json" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
s = data["plan"]["summary"]
assert s["add_count"] == 4, f"expected 4 additions (24430 tcp, 24431 tcp+udp, 24432 ipv6 tcp), got {s}"
assert s["skipped_count"] == 2, f"expected 2 skipped (disabled 24433 + internal api 62789), got {s}"
assert len(data["commands"]) == 4
PY

# Dry-run MUST leave mappings.json untouched
"$BIN" integrate apply --dir "${WORKDIR}/p6-iran" --from-discovery "${WORKDIR}/p6-xui-discovery.json" --dry-run --json >/dev/null
P6_POST_DRY_SHA="$(sha256sum "${WORKDIR}/p6-iran/mappings.json" | awk '{print $1}')"
test "$P6_PRE_MAP_SHA" = "$P6_POST_DRY_SHA"

# Transactional apply (--yes) creates exact 0600 .bak of seed file & adds 4 rules cleanly
"$BIN" integrate apply --dir "${WORKDIR}/p6-iran" --from-discovery "${WORKDIR}/p6-xui-discovery.json" --yes --json > "${WORKDIR}/p6-apply.json"
P6_BAK_SHA="$(sha256sum "${WORKDIR}/p6-iran/mappings.json.bak" | awk '{print $1}')"
test "$P6_PRE_MAP_SHA" = "$P6_BAK_SHA"
test "$(stat -c '%a' "${WORKDIR}/p6-iran/mappings.json")" = "600"
test "$(stat -c '%a' "${WORKDIR}/p6-iran/mappings.json.bak")" = "600"

# Re-running apply is 100% idempotent (0 new additions)
"$BIN" integrate apply --dir "${WORKDIR}/p6-iran" --from-discovery "${WORKDIR}/p6-xui-discovery.json" --yes --json > "${WORKDIR}/p6-apply-2.json"
python3 - "${WORKDIR}/p6-apply-2.json" <<'PY'
import json, sys
res = json.load(open(sys.argv[1]))["result"]
assert len(res["added"]) == 0 and len(res["already_mapped"]) == 4, f"expected idempotent apply: {res}"
PY
log "   INTEGRATE_PLAN_APPLY_BACKUP_IDEMPOTENT=PASS"

log "33. Starting Phase 6 daemons & verifying live TCP/UDP/IPv6/PROXYv2 traffic while existing services run untouched..."
ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/p6-iran" \
  --listen 10.200.1.1:19106 --heartbeat 400ms --dead-timeout 3s --status-interval 0 >"${WORKDIR}/p6-daemon-iran.log" 2>&1 &
P6_IR_PID=$!
TRACKED_PIDS+=("$P6_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/p6-kharej" \
  --connect 10.200.1.1:19106 --heartbeat 400ms --dead-timeout 3s --reconnect-min 300ms --status-interval 0 >"${WORKDIR}/p6-daemon-kharej.log" 2>&1 &
P6_KH_PID=$!
TRACKED_PIDS+=("$P6_KH_PID")

P6_READY=0
for _ in $(seq 1 50); do
  if python3 - "$BIN" "${WORKDIR}/p6-iran" <<'PY' 2>/dev/null
import json, subprocess, sys
st = json.loads(subprocess.check_output([sys.argv[1], "status", "--dir", sys.argv[2], "--json"]))
sys.exit(0 if st.get("peer_reachable") and st.get("active_paths_count", 0) >= 1 else 1)
PY
  then
    P6_READY=1
    break
  fi
  sleep 0.2
done
test "$P6_READY" -eq 1
FD_P6_BEFORE="$(proc_fd_count "$P6_IR_PID")"

# Test 1: IPv4 TCP with auto-detected PROXY protocol v2 + Test 2: Shadowsocks TCP+UDP + Test 3: IPv6 PROXY v2 + Test 4: Disabled/Internal NOT exposed
ip netns exec "$NS_IR" python3 - <<'PY'
import socket

# 1. VLESS TCP with auto PROXY v2 preserving client IPv4:port
c4 = socket.create_connection(("127.0.0.1", 24430), timeout=4)
src4, sport4 = c4.getsockname()
c4.sendall(b"HELLO_VLESS_V4")
resp4 = c4.recv(4096).decode("utf-8")
c4.close()
assert resp4 == f"XRAY_PPV2_OK src={src4}:{sport4} cmd=1 body=HELLO_VLESS_V4", f"v4 ppv2 mismatch: {resp4!r}"

# 2. Shadowsocks simultaneous TCP & UDP (no PROXY v2)
stcp = socket.create_connection(("127.0.0.1", 24431), timeout=4)
stcp.sendall(b"SS_TCP_OK")
assert stcp.recv(4096) == b"XRAY_SS_TCP:SS_TCP_OK"
stcp.close()

sudp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
sudp.settimeout(4)
sudp.sendto(b"SS_UDP_OK", ("127.0.0.1", 24431))
gotu, _ = sudp.recvfrom(4096)
sudp.close()
assert gotu == b"XRAY_SS_UDP:SS_UDP_OK", f"udp mismatch: {gotu!r}"

# 3. IPv6 Dokodemo-door with auto PROXY v2 preserving client [::1]:port
c6 = socket.socket(socket.AF_INET6, socket.SOCK_STREAM)
c6.settimeout(4)
c6.connect(("::1", 24432))
src6, sport6 = c6.getsockname()[:2]
c6.sendall(b"HELLO_V6_PPV2")
resp6 = c6.recv(4096).decode("utf-8")
c6.close()
assert resp6 == f"XRAY_PPV2_OK src={src6}:{sport6} cmd=1 body=HELLO_V6_PPV2", f"v6 ppv2 mismatch: {resp6!r}"

# 4. Disabled inbound (24433) and internal api inbound (62789) MUST NOT be exposed!
for forbidden_port in (24433, 62789):
    try:
        bad = socket.create_connection(("127.0.0.1", forbidden_port), timeout=1)
        bad.close()
        raise AssertionError(f"forbidden port {forbidden_port} was exposed!")
    except OSError:
        pass
print("PHASE6_LIVE_TRAFFIC_AND_BOUNDARIES_OK")
PY

# Verify existing mock Xray direct traffic in $NS_KH STILL works simultaneously & untouched
ip netns exec "$NS_KH" python3 - <<'PY'
import json, socket, urllib.request
s = socket.create_connection(("127.0.0.1", 24431), timeout=3)
s.sendall(b"DIRECT_DURING_TUNNEL")
assert s.recv(1024) == b"XRAY_SS_TCP:DIRECT_DURING_TUNNEL"
s.close()

with urllib.request.urlopen("http://127.0.0.1:22053/subpath/_health", timeout=3) as r:
    h = json.load(r)
assert h["ok"] is True and h["mutations"] == [], f"unexpected 3x-ui mutations: {h}"
PY
log "   PHASE6_LIVE_TRAFFIC_UNTOUCHED_SERVICES=PASS"

log "34. Verifying untouched file checksums, FD bound, secret redaction & Phase 6 host hygiene..."
FD_P6_AFTER="$(proc_fd_count "$P6_IR_PID")"
test "$FD_P6_AFTER" -le $((FD_P6_BEFORE + 16))

XRAY_CFG_SHA_AFTER="$(sha256sum "${WORKDIR}/p6-xray/config.json" | awk '{print $1}')"
XUI_DB_SHA_AFTER="$(sha256sum "${WORKDIR}/p6-xray/x-ui.db" | awk '{print $1}')"
test "$XRAY_CFG_SHA_BEFORE" = "$XRAY_CFG_SHA_AFTER"
test "$XUI_DB_SHA_BEFORE" = "$XUI_DB_SHA_AFTER"
kill -0 "$P6_XRAY_PID"

kill -TERM "$P6_IR_PID" "$P6_KH_PID" "$P6_XRAY_PID" 2>/dev/null || true
wait "$P6_IR_PID" "$P6_KH_PID" 2>/dev/null || true

HOST_CC_AFTER_P6="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER_P6="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
HOST_IPV6_AFTER_P6="$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null || echo unknown)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER_P6"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER_P6"
test "$HOST_IPV6_BEFORE" = "$HOST_IPV6_AFTER_P6"

if grep -qE "BEGIN .*PRIVATE KEY|${P6_PAIR_CODE}|${P6_XUI_PASS}|${P6_XUI_COOKIE}|${P6_CLIENT_UUID}|${P6_REALITY_PRIV}" \
  "${WORKDIR}/p6-iran/logs/"* "${WORKDIR}/p6-kharej/logs/"* "${WORKDIR}/p6-iran/mappings.json" "${WORKDIR}/p6-iran/mappings.json.bak" \
  "${WORKDIR}/p6-plan.json" "${WORKDIR}/p6-apply.json" 2>/dev/null; then
  echo "Error: sensitive secret detected in Phase 6 logs or files!" >&2
  exit 1
fi
log "   PHASE6_HOST_HYGIENE_AND_SECRET_REDACTION=PASS (fds: ${FD_P6_BEFORE} -> ${FD_P6_AFTER})"
log "ALL PHASE 1 + PHASE 2 + PHASE 3 + PHASE 4 + PHASE 5 + PHASE 6 NETWORK NAMESPACE E2E CHECKS PASSED."

# ==============================================================================
# PHASE 7 E2E SUITE: ENCRYPTED BACKUP/RESTORE, SIGNED UPDATES + AUTO-ROLLBACK,
#                    OFFLINE INSTALLER BUNDLE & DUAL-CARRIER SOAK STRESS
# ==============================================================================

log "35. Phase 7: Testing AES-256-GCM encrypted backup, wrong-pass/tamper rejection & restore -> live tunnel recovery..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 18ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 18ms

P7_BACKUP_PASS="Phase7SuperSecretBackupKey!2026"
P7_BAD_PASS="Phase7WrongPasswordAttempt!999"
mkdir -p "${WORKDIR}/p7-iran" "${WORKDIR}/p7-kharej" "${WORKDIR}/p7-backups"

"$BIN" init --dir "${WORKDIR}/p7-iran" --role primary >/dev/null
"$BIN" init --dir "${WORKDIR}/p7-kharej" --role secondary >/dev/null
P7_ORIG_IR_NODE_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["node_id"])' "${WORKDIR}/p7-iran/node.json")"

ip netns exec "$NS_IR" "$BIN" pair listen --dir "${WORKDIR}/p7-iran" --bind 10.200.1.1:19205 --public 10.200.1.1:19205 --ttl 2m >"${WORKDIR}/p7-pair.log" 2>&1 &
P7_PAIR_PID=$!
TRACKED_PIDS+=("$P7_PAIR_PID")
P7_PAIR_CODE=""
for _ in $(seq 1 40); do
  P7_PAIR_CODE="$(grep -oE 'RD1-[A-Z0-9=]+' "${WORKDIR}/p7-pair.log" 2>/dev/null | head -n1 || true)"
  if [ -n "$P7_PAIR_CODE" ]; then
    break
  fi
  sleep 0.1
done
test -n "$P7_PAIR_CODE"
ip netns exec "$NS_KH" "$BIN" pair join --dir "${WORKDIR}/p7-kharej" "$P7_PAIR_CODE" >/dev/null
wait "$P7_PAIR_PID" 2>/dev/null || true

"$BIN" map add --dir "${WORKDIR}/p7-kharej" --proto tcp --listen 127.0.0.1:24500 --target 127.0.0.1:24600 >/dev/null
"$BIN" map add --dir "${WORKDIR}/p7-kharej" --proto udp --listen 127.0.0.1:24501 --target 127.0.0.1:24601 >/dev/null
"$BIN" policy init --dir "${WORKDIR}/p7-kharej" >/dev/null
"$BIN" policy mode --dir "${WORKDIR}/p7-kharej" quality >/dev/null
"$BIN" transport enable --dir "${WORKDIR}/p7-kharej" --health-check=true --real-traffic=true wss-tls >/dev/null

RAAH_DARO_BACKUP_PASSPHRASE="$P7_BACKUP_PASS" "$BIN" backup create --dir "${WORKDIR}/p7-iran" \
  --out "${WORKDIR}/p7-backups/p7-iran.rdbak" --json > "${WORKDIR}/p7-bak-ir.json"
RAAH_DARO_BACKUP_PASSPHRASE="$P7_BACKUP_PASS" "$BIN" backup create --dir "${WORKDIR}/p7-kharej" \
  --out "${WORKDIR}/p7-backups/p7-kharej.rdbak" --json > "${WORKDIR}/p7-bak-kh.json"

test "$(stat -c '%a' "${WORKDIR}/p7-backups/p7-iran.rdbak")" = "600"
test "$(stat -c '%a' "${WORKDIR}/p7-backups/p7-kharej.rdbak")" = "600"

# Wrong passphrase MUST fail cleanly without revealing passphrase
set +e
RAAH_DARO_BACKUP_PASSPHRASE="$P7_BAD_PASS" "$BIN" backup inspect --in "${WORKDIR}/p7-backups/p7-iran.rdbak" >"${WORKDIR}/p7-badpass.out" 2>&1
BADPASS_EC=$?
set -e
test "$BADPASS_EC" -ne 0
if grep -qF "$P7_BAD_PASS" "${WORKDIR}/p7-badpass.out"; then
  echo "Error: wrong passphrase leaked in backup inspect output!" >&2
  exit 1
fi

# 1-byte tampered archive MUST fail GCM authentication
cp "${WORKDIR}/p7-backups/p7-iran.rdbak" "${WORKDIR}/p7-backups/p7-iran-tampered.rdbak"
python3 - "${WORKDIR}/p7-backups/p7-iran-tampered.rdbak" <<'PY'
import sys
p = sys.argv[1]
with open(p, "r+b") as f:
    b = bytearray(f.read())
    b[-5] ^= 0x55
    f.seek(0)
    f.write(b)
PY
if RAAH_DARO_BACKUP_PASSPHRASE="$P7_BACKUP_PASS" "$BIN" backup inspect --in "${WORKDIR}/p7-backups/p7-iran-tampered.rdbak" >/dev/null 2>&1; then
  echo "Error: tampered encrypted backup archive passed inspect!" >&2
  exit 1
fi

# Destroy/replace identity on p7-iran, verify --dry-run leaves dirty node intact, then restore cleanly
"$BIN" init --force --dir "${WORKDIR}/p7-iran" --role primary >/dev/null
P7_DIRTY_NODE_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["node_id"])' "${WORKDIR}/p7-iran/node.json")"
test "$P7_DIRTY_NODE_ID" != "$P7_ORIG_IR_NODE_ID"

RAAH_DARO_BACKUP_PASSPHRASE="$P7_BACKUP_PASS" "$BIN" backup restore --dir "${WORKDIR}/p7-iran" \
  --in "${WORKDIR}/p7-backups/p7-iran.rdbak" --dry-run --json >/dev/null
P7_AFTER_DRY_NODE_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["node_id"])' "${WORKDIR}/p7-iran/node.json")"
test "$P7_AFTER_DRY_NODE_ID" = "$P7_DIRTY_NODE_ID"

RAAH_DARO_BACKUP_PASSPHRASE="$P7_BACKUP_PASS" "$BIN" backup restore --dir "${WORKDIR}/p7-iran" \
  --in "${WORKDIR}/p7-backups/p7-iran.rdbak" --yes --json > "${WORKDIR}/p7-restore-ir.json"

P7_RESTORED_IR_NODE_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["node_id"])' "${WORKDIR}/p7-iran/node.json")"
test "$P7_RESTORED_IR_NODE_ID" = "$P7_ORIG_IR_NODE_ID"
test "$(stat -c '%a' "${WORKDIR}/p7-iran/key.pem")" = "600"
test "$(stat -c '%a' "${WORKDIR}/p7-iran/peers.json")" = "600"

PRE_RESTORE_SNAP="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["pre_restore_backup"])' "${WORKDIR}/p7-restore-ir.json")"
test -s "$PRE_RESTORE_SNAP"
test "$(stat -c '%a' "$PRE_RESTORE_SNAP")" = "600"

# Cold disaster-recovery test on p7-kharej: wipe state dir completely and restore mappings/policy/keys from encrypted archive
rm -rf "${WORKDIR}/p7-kharej"
RAAH_DARO_BACKUP_PASSPHRASE="$P7_BACKUP_PASS" "$BIN" backup restore --dir "${WORKDIR}/p7-kharej" \
  --in "${WORKDIR}/p7-backups/p7-kharej.rdbak" --yes --json > "${WORKDIR}/p7-restore-kh.json"
test "$(stat -c '%a' "${WORKDIR}/p7-kharej/mappings.json")" = "600"
test "$(stat -c '%a' "${WORKDIR}/p7-kharej/policy.yaml")" = "600"
log "   ENCRYPTED_BACKUP_AND_RESTORE=PASS (dirty+cold restore ok, pre-restore=${PRE_RESTORE_SNAP})"

log "36. Testing Ed25519 update keygen/sign/verify, tamper rejection & AUTOMATIC ROLLBACK on failed health check..."
mkdir -p "${WORKDIR}/p7-target" "${WORKDIR}/p7-keys"
if command -v go >/dev/null 2>&1; then
  (cd "$ROOT_DIR" && go build -ldflags "-X main.Version=v0.6.0-prev" -o "${WORKDIR}/p7-target/raah-daro" ./cmd/raah-daro)
else
  cat >"${WORKDIR}/p7-target/raah-daro" <<'SH'
#!/usr/bin/env bash
if [ "${1:-}" = "version" ]; then
  printf '{"version":"v0.6.0-prev","commit":"prev"}\n'
  exit 0
fi
exit 0
SH
fi
chmod 0755 "${WORKDIR}/p7-target/raah-daro"
P7_PREV_BIN_SHA="$(sha256sum "${WORKDIR}/p7-target/raah-daro" | awk '{print $1}')"

"$BIN" update keygen --key-out "${WORKDIR}/p7-keys/rel.key" --pub-out "${WORKDIR}/p7-keys/rel.pub" --json > "${WORKDIR}/p7-keygen.json"
"$BIN" update keygen --key-out "${WORKDIR}/p7-keys/evil.key" --pub-out "${WORKDIR}/p7-keys/evil.pub" --json >/dev/null
test "$(stat -c '%a' "${WORKDIR}/p7-keys/rel.key")" = "600"
P7_SIGNER_FP="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["fingerprint"])' "${WORKDIR}/p7-keygen.json")"

cp "$BIN" "${WORKDIR}/p7-cand-good"
chmod 0755 "${WORKDIR}/p7-cand-good"
P7_ORIG_BIN_SHA="$(sha256sum "${WORKDIR}/p7-cand-good" | awk '{print $1}')"
test "$P7_PREV_BIN_SHA" != "$P7_ORIG_BIN_SHA"
"$BIN" update sign --bin "${WORKDIR}/p7-cand-good" --key "${WORKDIR}/p7-keys/rel.key" \
  --version "v0.7.0-e2e" --out "${WORKDIR}/p7-cand-good.manifest.json" --json >/dev/null

"$BIN" update verify --bin "${WORKDIR}/p7-cand-good" --manifest "${WORKDIR}/p7-cand-good.manifest.json" \
  --pub "${WORKDIR}/p7-keys/rel.pub" --fingerprint "$P7_SIGNER_FP" --json >/dev/null

# Tampered binary & wrong key MUST be rejected before touching target binary
cp "${WORKDIR}/p7-cand-good" "${WORKDIR}/p7-cand-tampered"
printf 'X' >> "${WORKDIR}/p7-cand-tampered"
if "$BIN" update verify --bin "${WORKDIR}/p7-cand-tampered" --manifest "${WORKDIR}/p7-cand-good.manifest.json" \
  --pub "${WORKDIR}/p7-keys/rel.pub" --fingerprint "$P7_SIGNER_FP" >/dev/null 2>&1; then
  echo "Error: tampered candidate binary passed Ed25519+SHA256 verification!" >&2
  exit 1
fi
if "$BIN" update verify --bin "${WORKDIR}/p7-cand-good" --manifest "${WORKDIR}/p7-cand-good.manifest.json" \
  --pub "${WORKDIR}/p7-keys/evil.pub" >/dev/null 2>&1; then
  echo "Error: wrong public key accepted!" >&2
  exit 1
fi

# Dry-run apply -> leaves v0.6.0-prev target unchanged
"$BIN" update apply --bin "${WORKDIR}/p7-cand-good" --manifest "${WORKDIR}/p7-cand-good.manifest.json" \
  --pub "${WORKDIR}/p7-keys/rel.pub" --fingerprint "$P7_SIGNER_FP" \
  --target-bin "${WORKDIR}/p7-target/raah-daro" --dir "${WORKDIR}/p7-iran" --dry-run --json >/dev/null
test "$(sha256sum "${WORKDIR}/p7-target/raah-daro" | awk '{print $1}')" = "$P7_PREV_BIN_SHA"

# Healthy signed upgrade v0.6.0-prev -> v0.7.0-e2e with doctor + custom health command
"$BIN" update apply --bin "${WORKDIR}/p7-cand-good" --manifest "${WORKDIR}/p7-cand-good.manifest.json" \
  --pub "${WORKDIR}/p7-keys/rel.pub" --fingerprint "$P7_SIGNER_FP" \
  --target-bin "${WORKDIR}/p7-target/raah-daro" --dir "${WORKDIR}/p7-iran" \
  --health-cmd '"$RAAH_DARO_BIN" doctor --dir "$RAAH_DARO_DIR" --json >/dev/null' \
  --yes --json > "${WORKDIR}/p7-apply-good.json"

python3 - "${WORKDIR}/p7-apply-good.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
assert r["status"] == "applied" and r["rolled_back"] is False, f"unexpected healthy update res: {r}"
PY
test "$(sha256sum "${WORKDIR}/p7-target/raah-daro" | awk '{print $1}')" = "$P7_ORIG_BIN_SHA"
test "$(sha256sum "${WORKDIR}/p7-target/raah-daro.bak" | awk '{print $1}')" = "$P7_PREV_BIN_SHA"
test "$(stat -c '%a' "${WORKDIR}/p7-target/raah-daro.bak")" = "700"
test "$(stat -c '%a' "${WORKDIR}/p7-iran/updates/update-state.json")" = "600"

# Signed broken candidate -> MUST trigger AUTOMATIC ROLLBACK restoring exact previous SHA-256!
cat >"${WORKDIR}/p7-cand-broken" <<'SH'
#!/usr/bin/env bash
echo "simulated broken release startup failure" >&2
exit 42
SH
chmod 0755 "${WORKDIR}/p7-cand-broken"
"$BIN" update sign --bin "${WORKDIR}/p7-cand-broken" --key "${WORKDIR}/p7-keys/rel.key" \
  --version "v0.7.1-broken" --out "${WORKDIR}/p7-cand-broken.manifest.json" --json >/dev/null

P7_RB_HOOK="${WORKDIR}/p7-rollback-hook-executed"
set +e
"$BIN" update apply --bin "${WORKDIR}/p7-cand-broken" --manifest "${WORKDIR}/p7-cand-broken.manifest.json" \
  --pub "${WORKDIR}/p7-keys/rel.pub" --fingerprint "$P7_SIGNER_FP" \
  --target-bin "${WORKDIR}/p7-target/raah-daro" --dir "${WORKDIR}/p7-iran" \
  --rollback-cmd "touch ${P7_RB_HOOK}" \
  --yes --json > "${WORKDIR}/p7-apply-fail.json"
P7_FAIL_EC=$?
set -e
test "$P7_FAIL_EC" -ne 0
test -f "$P7_RB_HOOK"

P7_AFTER_RB_SHA="$(sha256sum "${WORKDIR}/p7-target/raah-daro" | awk '{print $1}')"
test "$P7_AFTER_RB_SHA" = "$P7_ORIG_BIN_SHA"
python3 - "${WORKDIR}/p7-apply-fail.json" "$P7_ORIG_BIN_SHA" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
want_sha = sys.argv[2]
assert r["status"] == "rolled_back" and r["rolled_back"] is True, f"expected rolled_back status: {r}"
assert r["active_sha256_after"] == want_sha, f"rolled back SHA mismatch: {r}"
assert r["rollback_cmd_ran"] is True
PY

# Verify explicit failing --health-cmd on a REAL binary also auto-rolls back identically!
set +e
"$BIN" update apply --bin "${WORKDIR}/p7-cand-good" --manifest "${WORKDIR}/p7-cand-good.manifest.json" \
  --pub "${WORKDIR}/p7-keys/rel.pub" --fingerprint "$P7_SIGNER_FP" \
  --target-bin "${WORKDIR}/p7-target/raah-daro" --dir "${WORKDIR}/p7-iran" \
  --health-cmd 'echo "service readiness probe failed" >&2; exit 1' \
  --yes --json > "${WORKDIR}/p7-apply-fail-cmd.json"
P7_FAIL_CMD_EC=$?
set -e
test "$P7_FAIL_CMD_EC" -ne 0
test "$(sha256sum "${WORKDIR}/p7-target/raah-daro" | awk '{print $1}')" = "$P7_ORIG_BIN_SHA"
log "   SIGNED_UPDATE_AND_AUTO_ROLLBACK=PASS (verified auto-revert SHA256=${P7_ORIG_BIN_SHA:0:16}...)"

log "37. Testing offline air-gapped installer bundle creation, SHA256SUMS, Ed25519 verify & dry/real install..."
mkdir -p "${WORKDIR}/p7-offline-extract" "${WORKDIR}/p7-offline-dest"
"$BIN" update bundle --bin "${WORKDIR}/p7-cand-good" --manifest "${WORKDIR}/p7-cand-good.manifest.json" \
  --pub "${WORKDIR}/p7-keys/rel.pub" --fingerprint "$P7_SIGNER_FP" \
  --deploy-dir "${ROOT_DIR}/deploy" --out "${WORKDIR}/raah-daro-p7-offline.tar.gz" --json > "${WORKDIR}/p7-bundle.json"

(cd "${WORKDIR}" && sha256sum -c raah-daro-p7-offline.tar.gz.sha256 >/dev/null)
tar -xzf "${WORKDIR}/raah-daro-p7-offline.tar.gz" -C "${WORKDIR}/p7-offline-extract"
OFFLINE_ROOT="$(find "${WORKDIR}/p7-offline-extract" -mindepth 1 -maxdepth 1 -type d | head -n1)"
test -x "${OFFLINE_ROOT}/install-offline.sh"
if grep -qE 'curl |wget ' "${OFFLINE_ROOT}/install-offline.sh"; then
  echo "Error: offline installer contains forbidden curl/wget download command!" >&2
  exit 1
fi

"${OFFLINE_ROOT}/install-offline.sh" --bin-dest "${WORKDIR}/p7-offline-dest/raah-daro" \
  --dir "${WORKDIR}/p7-iran" --fingerprint "$P7_SIGNER_FP" --dry-run >/dev/null
test ! -e "${WORKDIR}/p7-offline-dest/raah-daro"

"${OFFLINE_ROOT}/install-offline.sh" --bin-dest "${WORKDIR}/p7-offline-dest/raah-daro" \
  --dir "${WORKDIR}/p7-iran" --fingerprint "$P7_SIGNER_FP" --yes >/dev/null
"${WORKDIR}/p7-offline-dest/raah-daro" doctor --dir "${WORKDIR}/p7-iran" --json | python3 -c '
import json, sys
rep = json.load(sys.stdin)
assert rep["fail_count"] == 0, f"doctor fail after offline install: {rep}"
'
log "   AIR_GAPPED_OFFLINE_BUNDLE_INSTALL=PASS"

log "38. Starting restored p7-iran <-> p7-kharej dual-carrier tunnel & running bounded concurrent TCP/UDP soak with carrier fault..."
cat >"${WORKDIR}/p7_backends.py" <<'PY'
import socket, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

class H(BaseHTTPRequestHandler):
    def log_message(self, *args): return
    def do_POST(self):
        n = int(self.headers.get("Content-Length", "0") or 0)
        b = self.rfile.read(n) if n > 0 else b""
        self.send_response(200)
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

def udp_echo():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.bind(("127.0.0.1", 24601))
    while True:
        d, a = s.recvfrom(65535)
        s.sendto(d, a)

threading.Thread(target=udp_echo, daemon=True).start()
print("P7_BACKENDS_READY", flush=True)
ThreadingHTTPServer(("127.0.0.1", 24600), H).serve_forever()
PY

ip netns exec "$NS_IR" python3 "${WORKDIR}/p7_backends.py" >"${WORKDIR}/p7-backends.log" 2>&1 &
P7_BKD_PID=$!
TRACKED_PIDS+=("$P7_BKD_PID")
for _ in $(seq 1 30); do
  if grep -q "P7_BACKENDS_READY" "${WORKDIR}/p7-backends.log" 2>/dev/null; then
    break
  fi
  sleep 0.1
done

ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/p7-iran" \
  --listen 10.200.1.1:19206 --listen-wss 10.200.2.1:19447 \
  --heartbeat 400ms --dead-timeout 3s --stall-timeout 900ms \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p7-daemon-iran.log" 2>&1 &
P7_IR_PID=$!
TRACKED_PIDS+=("$P7_IR_PID")

ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/p7-kharej" \
  --connect 10.200.1.1:19206,wss://10.200.2.1:19447/ws \
  --heartbeat 400ms --dead-timeout 3s --stall-timeout 900ms \
  --reconnect-min 300ms --reconnect-max 1s --healthy-reset 2s \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p7-daemon-kharej.log" 2>&1 &
P7_KH_PID=$!
TRACKED_PIDS+=("$P7_KH_PID")

P7_DUAL_READY=0
for _ in $(seq 1 50); do
  if python3 - "$BIN" "${WORKDIR}/p7-kharej" <<'PY' 2>/dev/null
import json, subprocess, sys
st = json.loads(subprocess.check_output([sys.argv[1], "status", "--dir", sys.argv[2], "--json"]))
ps = json.loads(subprocess.check_output([sys.argv[1], "paths", "--dir", sys.argv[2], "--json"]))
paths = ps.get("active_paths") or []
has_tcp = any(p["info"].get("carrier") == "tcp-tls" and p["info"]["state"] == "UP" for p in paths)
has_wss = any(p["info"].get("carrier") == "wss-tls" and p["info"]["state"] == "UP" for p in paths)
sys.exit(0 if (st.get("peer_reachable") and has_tcp and has_wss) else 1)
PY
  then
    P7_DUAL_READY=1
    break
  fi
  sleep 0.2
done
test "$P7_DUAL_READY" -eq 1

FD_P7_BEFORE="$(proc_fd_count "$P7_KH_PID")"
RSS_P7_BEFORE="$(awk '/VmRSS:/{print $2}' "/proc/${P7_KH_PID}/status")"

ip netns exec "$NS_KH" python3 - <<'PY' >"${WORKDIR}/p7-soak-wave.out" 2>&1 &
import socket, threading, time, urllib.request

stop = threading.Event()
lock = threading.Lock()
res = {"tcp": 0, "udp": 0, "err": 0}

def w_tcp(i):
    seq = 0
    while not stop.is_set():
        seq += 1
        data = f"p7-soak-{i}-{seq}".encode("utf-8") * 12
        try:
            req = urllib.request.Request("http://127.0.0.1:24500/", data=data, method="POST")
            with urllib.request.urlopen(req, timeout=4) as r:
                assert r.read() == data
            with lock:
                res["tcp"] += 1
        except Exception:
            with lock:
                res["err"] += 1
        time.sleep(0.05)

def w_udp(i):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(3.0)
    seq = 0
    try:
        while not stop.is_set():
            seq += 1
            msg = f"p7-udp-{i}-{seq}".encode("utf-8")
            try:
                s.sendto(msg, ("127.0.0.1", 24501))
                got, _ = s.recvfrom(4096)
                assert got == msg
                with lock:
                    res["udp"] += 1
            except Exception:
                with lock:
                    res["err"] += 1
            time.sleep(0.05)
    finally:
        s.close()

threads = [threading.Thread(target=w_tcp, args=(i,), daemon=True) for i in range(3)] + \
          [threading.Thread(target=w_udp, args=(i,), daemon=True) for i in range(2)]
for t in threads: t.start()
time.sleep(6.0)
stop.set()
for t in threads: t.join(timeout=4)
total = res["tcp"] + res["udp"]
assert res["tcp"] >= 30 and res["udp"] >= 20, f"insufficient soak ops: {res}"
assert (res["err"] / max(1, total)) < 0.03, f"too many errors during fault soak: {res}"
print(f"P7_SOAK_WAVE_OK tcp={res['tcp']} udp={res['udp']} err={res['err']}")
PY
P7_SOAK_PID=$!
TRACKED_PIDS+=("$P7_SOAK_PID")

# Mid-soak fault: cut veth1 tcp-tls for 2s -> forces failover to wss-tls, then restore veth1!
sleep 1.5
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem loss 100%
sleep 2.0
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms

wait "$P7_SOAK_PID"
grep -q "P7_SOAK_WAVE_OK" "${WORKDIR}/p7-soak-wave.out"
sleep 0.5
FD_P7_AFTER="$(proc_fd_count "$P7_KH_PID")"
RSS_P7_AFTER="$(awk '/VmRSS:/{print $2}' "/proc/${P7_KH_PID}/status")"
test "$FD_P7_AFTER" -le $((FD_P7_BEFORE + 16))
test "$RSS_P7_AFTER" -le 131072
log "   PHASE7_DUAL_CARRIER_SOAK=PASS ($(cat "${WORKDIR}/p7-soak-wave.out"), fds=${FD_P7_BEFORE}->${FD_P7_AFTER}, rss_kb=${RSS_P7_BEFORE}->${RSS_P7_AFTER})"

log "39. Final Phase 7 shutdown, secret redaction & host hygiene verification..."
kill -TERM "$P7_KH_PID" "$P7_IR_PID" "$P7_BKD_PID" 2>/dev/null || true
wait "$P7_KH_PID" "$P7_IR_PID" 2>/dev/null || true

HOST_CC_AFTER_P7="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER_P7="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
HOST_IPV6_AFTER_P7="$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null || echo unknown)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER_P7"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER_P7"
test "$HOST_IPV6_BEFORE" = "$HOST_IPV6_AFTER_P7"

if grep -qE "BEGIN .*PRIVATE KEY|${P7_PAIR_CODE}|${P7_BACKUP_PASS}|${P7_BAD_PASS}" \
  "${WORKDIR}/p7-iran/logs/"* "${WORKDIR}/p7-kharej/logs/"* \
  "${WORKDIR}/p7-iran/updates/update-state.json" \
  "${WORKDIR}/p7-bak-ir.json" "${WORKDIR}/p7-restore-ir.json" \
  "${WORKDIR}/p7-apply-good.json" "${WORKDIR}/p7-apply-fail.json" "${WORKDIR}/p7-bundle.json" 2>/dev/null; then
  echo "Error: sensitive secret detected in Phase 7 logs or summaries!" >&2
  exit 1
fi
log "   PHASE7_HOST_HYGIENE_AND_SECRET_REDACTION=PASS"
log "ALL PHASE 1 THROUGH PHASE 7 NETWORK NAMESPACE E2E CHECKS PASSED."

# ==============================================================================
# PHASE 8 E2E SUITE: STEALTH COVERT ALPN, CLIENTHELLO SPLITTING, DECOY WSS PROBE
#                    DEFENSE, PANEL RFC-6238 2FA TOTP & ISOLATED NGINX ROLLBACK
# ==============================================================================

log "40. Phase 8: Initializing stealth covert/decoy nodes, TOTP 2FA secret, wire sniffer & decoy WSS tunnel..."
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem delay 4ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem delay 4ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 10ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 10ms

mkdir -p "${WORKDIR}/p8-iran" "${WORKDIR}/p8-kharej" "${WORKDIR}/p8-nginx"
"$BIN" init --dir "${WORKDIR}/p8-iran" --role primary >/dev/null
"$BIN" init --dir "${WORKDIR}/p8-kharej" --role secondary >/dev/null

ip netns exec "$NS_IR" "$BIN" pair listen --dir "${WORKDIR}/p8-iran" --bind 10.200.1.1:19215 --public 10.200.1.1:19215 --ttl 2m >"${WORKDIR}/p8-pair.log" 2>&1 &
P8_PAIR_PID=$!
TRACKED_PIDS+=("$P8_PAIR_PID")
P8_PAIR_CODE=""
for _ in $(seq 1 40); do
  P8_PAIR_CODE="$(grep -oE 'RD1-[A-Z0-9=]+' "${WORKDIR}/p8-pair.log" 2>/dev/null | head -n1 || true)"
  if [ -n "$P8_PAIR_CODE" ]; then
    break
  fi
  sleep 0.1
done
test -n "$P8_PAIR_CODE"
ip netns exec "$NS_KH" "$BIN" pair join --dir "${WORKDIR}/p8-kharej" "$P8_PAIR_CODE" >/dev/null
wait "$P8_PAIR_PID" 2>/dev/null || true

"$BIN" map add --dir "${WORKDIR}/p8-kharej" --proto tcp --listen 127.0.0.1:24800 --target 127.0.0.1:24900 >/dev/null
"$BIN" map add --dir "${WORKDIR}/p8-kharej" --proto udp --listen 127.0.0.1:24801 --target 127.0.0.1:24901 >/dev/null
"$BIN" policy init --dir "${WORKDIR}/p8-kharej" >/dev/null
"$BIN" policy mode --dir "${WORKDIR}/p8-kharej" quality >/dev/null
"$BIN" transport enable --dir "${WORKDIR}/p8-kharej" --health-check=true --real-traffic=true wss-tls >/dev/null

P8_PANEL_TOK="Phase8PanelBearerSecretToken888"
"$BIN" panel totp-init --issuer "Raah-Daro" --account "p8-node" --json > "${WORKDIR}/p8-totp-init.json"
P8_TOTP_SECRET="$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert d["otpauth_uri"].startswith("otpauth://totp/"); print(d["secret"])' "${WORKDIR}/p8-totp-init.json")"
test -n "$P8_TOTP_SECRET"

cat >"${WORKDIR}/p8_backends.py" <<'PY'
import socket, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

class H(BaseHTTPRequestHandler):
    def log_message(self, *args): return
    def do_GET(self):
        body = b"PHASE8_STEALTH_BACKEND_OK"
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

def udp_echo():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.bind(("127.0.0.1", 24901))
    while True:
        d, a = s.recvfrom(65535)
        s.sendto(d, a)

threading.Thread(target=udp_echo, daemon=True).start()
print("P8_BACKENDS_READY", flush=True)
ThreadingHTTPServer(("127.0.0.1", 24900), H).serve_forever()
PY

ip netns exec "$NS_IR" python3 "${WORKDIR}/p8_backends.py" >"${WORKDIR}/p8-backends.log" 2>&1 &
P8_BKD_PID=$!
TRACKED_PIDS+=("$P8_BKD_PID")
for _ in $(seq 1 30); do
  if grep -q "P8_BACKENDS_READY" "${WORKDIR}/p8-backends.log" 2>/dev/null; then
    break
  fi
  sleep 0.1
done

cat >"${WORKDIR}/p8_wire_sniffer.py" <<'PY'
import json, socket, struct, sys, time

iface, dst_port, cap_file = sys.argv[1], int(sys.argv[2]), sys.argv[3]
s = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(0x0003))
s.bind((iface, 0))
s.settimeout(10.0)

chunks = []
buf = bytearray()
tracked_sport = None
target_len = None

print("P8_WIRE_SNIFFER_READY", flush=True)
deadline = time.time() + 10.0
while time.time() < deadline:
    try:
        pkt, _ = s.recvfrom(65535)
    except TimeoutError:
        break
    if len(pkt) < 34:
        continue
    eth_proto = struct.unpack("!H", pkt[12:14])[0]
    if eth_proto != 0x0800:
        continue
    ihl = (pkt[14] & 0x0F) * 4
    if ihl < 20 or len(pkt) < 14 + ihl + 20 or pkt[14 + 9] != 6:
        continue
    tcp_off = 14 + ihl
    sport, dport = struct.unpack("!HH", pkt[tcp_off:tcp_off + 4])
    if dport != dst_port:
        continue
    doff = ((pkt[tcp_off + 12] >> 4) & 0x0F) * 4
    payload_off = tcp_off + doff
    if payload_off >= len(pkt):
        continue
    payload = pkt[payload_off:]
    if not payload:
        continue
    if tracked_sport is None:
        if payload[0] != 0x16:
            continue
        tracked_sport = sport
    elif sport != tracked_sport:
        continue

    chunks.append(len(payload))
    buf.extend(payload)
    if target_len is None and len(buf) >= 5:
        target_len = 5 + struct.unpack("!H", buf[3:5])[0]
    if target_len is not None and len(buf) >= target_len:
        break

if not buf:
    raise RuntimeError("did not capture any TLS ClientHello wire packets")

with open(cap_file, "w") as f:
    json.dump({
        "chunks": chunks,
        "total_captured": len(buf),
        "ascii_lossy": buf.decode("latin1"),
    }, f)
PY

ip netns exec "$NS_IR" python3 "${WORKDIR}/p8_wire_sniffer.py" "$VETH2_IR" 19451 "${WORKDIR}/p8-wire.json" >"${WORKDIR}/p8-wire-sniffer.log" 2>&1 &
P8_SNIFFER_PID=$!
TRACKED_PIDS+=("$P8_SNIFFER_PID")
for _ in $(seq 1 30); do
  if grep -q "P8_WIRE_SNIFFER_READY" "${WORKDIR}/p8-wire-sniffer.log" 2>/dev/null; then
    break
  fi
  sleep 0.1
done

ip netns exec "$NS_IR" "$BIN" daemon --dir "${WORKDIR}/p8-iran" \
  --listen 10.200.1.1:19210 --listen-wss 10.200.2.1:19451/v8secretws \
  --stealth decoy --wss-decoy-title "Nordic Edge Portal" \
  --heartbeat 400ms --dead-timeout 3s --stall-timeout 900ms \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p8-daemon-iran.log" 2>&1 &
P8_IR_PID=$!
TRACKED_PIDS+=("$P8_IR_PID")

RAAH_DARO_PANEL_TOTP_SECRET="$P8_TOTP_SECRET" ip netns exec "$NS_KH" "$BIN" daemon --dir "${WORKDIR}/p8-kharej" \
  --connect "10.200.1.1:19210,wss://10.200.2.1:19451/v8secretws" \
  --stealth covert --sni "edge.nordic-cdn.test" --wss-host "edge.nordic-cdn.test" \
  --tls-fragment 24-48 --tls-fragment-delay 400us-1ms \
  --panel-listen 127.0.0.1:18098 --panel-token "$P8_PANEL_TOK" \
  --heartbeat 400ms --dead-timeout 3s --stall-timeout 900ms \
  --reconnect-min 350ms --reconnect-max 1s --healthy-reset 2s \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/p8-daemon-kharej.log" 2>&1 &
P8_KH_PID=$!
TRACKED_PIDS+=("$P8_KH_PID")

P8_DUAL_READY=0
for _ in $(seq 1 50); do
  if [ -s "${WORKDIR}/p8-wire.json" ] && python3 - "$BIN" "${WORKDIR}/p8-kharej" <<'PY' 2>/dev/null
import json, subprocess, sys
ps = json.loads(subprocess.check_output([sys.argv[1], "paths", "--dir", sys.argv[2], "--json"]))
paths = ps.get("active_paths") or []
has_tcp = any(p["info"].get("carrier") == "tcp-tls" and p["info"]["state"] == "UP" for p in paths)
has_wss = any(p["info"].get("carrier") == "wss-tls" and p["info"]["state"] == "UP" for p in paths)
sys.exit(0 if (has_tcp and has_wss) else 1)
PY
  then
    P8_DUAL_READY=1
    break
  fi
  sleep 0.2
done
test "$P8_DUAL_READY" -eq 1
wait "$P8_SNIFFER_PID" 2>/dev/null || true

python3 - "${WORKDIR}/p8-wire.json" <<'PY'
import json, sys
cap = json.load(open(sys.argv[1]))
raw = cap["ascii_lossy"]
chunks = cap["chunks"]
assert "raah-daro" not in raw, f"plaintext ClientHello leaked 'raah-daro'! chunks={chunks}"
assert "edge.nordic-cdn.test" in raw, f"expected camouflage SNI in ClientHello! chunks={chunks}"
assert "http/1.1" in raw, f"expected covert http/1.1 ALPN in ClientHello! chunks={chunks}"
assert len(chunks) >= 3 and max(chunks[:3]) <= 64, f"expected wire ClientHello fragmented into <=64B segments, got chunks={chunks}"
print(f"WIRE_CLIENTHELLO_OK chunks={chunks} sni=edge.nordic-cdn.test")
PY
log "   STEALTH_CLIENTHELLO_SPLIT_AND_COVERT_ALPN=PASS"

log "41. Testing active HTTPS/WSS prober defense (200 OK HTTP decoy) & live decoy WSS failover..."
ip netns exec "$NS_KH" python3 - <<'PY'
import http.client, ssl

ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE
ctx.minimum_version = ssl.TLSVersion.TLSv1_3
ctx.set_alpn_protocols(["http/1.1"])

for path, want_sub in [("/", "Nordic Edge Portal"), ("/robots.txt", "User-agent: *")]:
    c = http.client.HTTPSConnection("10.200.2.1", 19451, context=ctx, timeout=4)
    c.request("GET", path, headers={"Host": "edge.nordic-cdn.test"})
    r = c.getresponse()
    body = r.read().decode("utf-8", errors="replace")
    c.close()
    assert r.status == 200 and r.getheader("Server") == "nginx", f"bad decoy {path}: {r.status} {r.getheaders()}"
    assert want_sub in body, f"decoy body missing {want_sub!r} on {path}: {body!r}"

# Active prober mimicking WebSocket upgrade on the exact secret path WITHOUT mTLS cert -> STILL 200 decoy HTML, never 101!
c2 = http.client.HTTPSConnection("10.200.2.1", 19451, context=ctx, timeout=4)
c2.request("GET", "/v8secretws", headers={
    "Host": "edge.nordic-cdn.test",
    "Upgrade": "websocket",
    "Connection": "Upgrade",
    "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==",
    "Sec-WebSocket-Version": "13",
})
r2 = c2.getresponse()
b2 = r2.read().decode("utf-8", errors="replace")
c2.close()
assert r2.status == 200 and "Nordic Edge Portal" in b2, f"unauthenticated WS probe did not receive HTTP 200 decoy: {r2.status} {b2!r}"
print("DECOY_ACTIVE_PROBE_DEFENSE_OK")
PY

FD_P8_BEFORE="$(proc_fd_count "$P8_KH_PID")"
# Force all traffic over fragmented covert+decoy wss-tls by blackholing veth1
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH_KH" root netem loss 100%
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH_IR" root netem loss 100%

P8_WSS_ONLY=0
for _ in $(seq 1 40); do
  if python3 - "$BIN" "${WORKDIR}/p8-kharej" <<'PY' 2>/dev/null
import json, subprocess, sys
st = json.loads(subprocess.check_output([sys.argv[1], "status", "--dir", sys.argv[2], "--json"]))
sys.exit(0 if str(st.get("best_path_id", "")).startswith("wss-tls:") else 1)
PY
  then
    P8_WSS_ONLY=1
    break
  fi
  sleep 0.2
done
test "$P8_WSS_ONLY" -eq 1

ip netns exec "$NS_KH" python3 - <<'PY'
import socket, urllib.request
with urllib.request.urlopen("http://127.0.0.1:24800/", timeout=5) as r:
    assert r.read() == b"PHASE8_STEALTH_BACKEND_OK"
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(4.0)
s.sendto(b"phase8-udp-over-decoy-wss", ("127.0.0.1", 24801))
got, _ = s.recvfrom(2048)
s.close()
assert got == b"phase8-udp-over-decoy-wss", f"unexpected udp reply: {got!r}"
print("DECOY_WSS_TCP_UDP_TRAFFIC_OK")
PY

FD_P8_AFTER="$(proc_fd_count "$P8_KH_PID")"
test "$FD_P8_AFTER" -le $((FD_P8_BEFORE + 16))
log "   DECOY_PROBE_AND_STEALTH_WSS_FAILOVER=PASS (fds=${FD_P8_BEFORE}->${FD_P8_AFTER})"

log "42. Testing Web Panel RFC 6238 2FA TOTP enforcement (401 without TOTP / 200 with TOTP / 405 read-only)..."
ip netns exec "$NS_KH" python3 - "$P8_PANEL_TOK" "$P8_TOTP_SECRET" <<'PY'
import base64, hashlib, hmac, json, struct, sys, time, urllib.error, urllib.request

tok, b32 = sys.argv[1], sys.argv[2]

def totp_now(secret_b32):
    pad = secret_b32 + ("=" * ((8 - len(secret_b32) % 8) % 8))
    key = base64.b32decode(pad.upper())
    step = int(time.time() // 30)
    digest = hmac.new(key, struct.pack(">Q", step), hashlib.sha1).digest()
    off = digest[-1] & 0x0f
    code = (struct.unpack(">I", digest[off:off+4])[0] & 0x7fffffff) % 1000000
    return f"{code:06d}"

def call(ep, method="GET", token=None, totp=None):
    req = urllib.request.Request("http://127.0.0.1:18098" + ep, method=method, data=(b"{}" if method != "GET" else None))
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if totp:
        req.add_header("X-Raah-Daro-TOTP", totp)
    try:
        with urllib.request.urlopen(req, timeout=4) as r:
            return r.status, {k.lower(): v for k, v in r.headers.items()}, r.read().decode("utf-8")
    except urllib.error.HTTPError as e:
        return e.code, {k.lower(): v for k, v in e.headers.items()}, e.read().decode("utf-8")

# 1. Bearer token alone WITHOUT TOTP -> 401 + X-Raah-Daro-TOTP-Required
c1, h1, _ = call("/api/v1/status", token=tok)
assert c1 == 401 and h1.get("x-raah-daro-totp-required") == "true", f"expected 401 requiring TOTP, got {c1} {h1}"

# 2. Invalid TOTP -> 401
live_code = totp_now(b32)
bad_code = "000000" if live_code != "000000" else "111111"
c2, _, _ = call("/api/v1/status", token=tok, totp=bad_code)
assert c2 == 401, f"expected 401 on wrong TOTP, got {c2}"

# 3. Valid Bearer + RFC 6238 TOTP -> 200 across API & /metrics
for ep in ["/api/v1/status", "/api/v1/paths", "/metrics"]:
    c3, _, body3 = call(ep, token=tok, totp=live_code)
    assert c3 == 200, f"GET {ep} with valid 2FA failed: {c3} {body3}"
    assert b32 not in body3 and tok not in body3, f"secret leaked on {ep}!"

# 4. Mutating POST with valid Bearer + valid TOTP MUST return 405 Method Not Allowed
c4, _, _ = call("/api/v1/status", method="POST", token=tok, totp=live_code)
assert c4 == 405, f"expected 405 on POST even with valid 2FA, got {c4}"
print("PANEL_TOTP_2FA_ENFORCEMENT_OK")
PY
log "   PANEL_RFC6238_TOTP_2FA=PASS"

log "43. Testing isolated Nginx snippet plan, safety guard, failing test-cmd auto-rollback, apply & rollback..."
NGX_CONF="${WORKDIR}/p8-nginx/raah-daro.conf"
cat >"$NGX_CONF" <<'EOF'
# pre-existing isolated snippet
server { listen 8080; server_name _; return 200 "ORIG"; }
EOF
ORIG_NGX_SHA="$(sha256sum "$NGX_CONF" | awk '{print $1}')"

# Main nginx.conf protection
if "$BIN" nginx apply --out "${WORKDIR}/p8-nginx/nginx.conf" --yes >/dev/null 2>&1; then
  echo "Error: nginx apply allowed writing main nginx.conf!" >&2
  exit 1
fi

# Plan is dry-run and explicitly documents UDP/QUIC limitation
"$BIN" nginx plan --out "$NGX_CONF" --server-name "edge.nordic-cdn.test" \
  --port 8443 --ws-path "/v8secretws" --tunnel-upstream "10.200.2.1:19451" \
  --panel-upstream "127.0.0.1:18098" --json > "${WORKDIR}/p8-nginx-plan.json"
test "$(sha256sum "$NGX_CONF" | awk '{print $1}')" = "$ORIG_NGX_SHA"
python3 - "${WORKDIR}/p8-nginx-plan.json" <<'PY'
import json, sys
p = json.load(open(sys.argv[1]))
assert "UDP" in p["udp_quic_caveat"] and "QUIC" in p["udp_quic_caveat"], p
assert "location = /v8secretws" in p["snippet"]
PY

# Failing validation command MUST automatically restore exact original snippet + preserve 0600 .bak
set +e
"$BIN" nginx apply --out "$NGX_CONF" --server-name "edge.nordic-cdn.test" \
  --port 8443 --ws-path "/v8secretws" --tunnel-upstream "10.200.2.1:19451" \
  --test-cmd 'echo "nginx: [emerg] simulated syntax failure" >&2; exit 1' \
  --yes --json > "${WORKDIR}/p8-nginx-fail.json"
NGX_FAIL_EC=$?
set -e
test "$NGX_FAIL_EC" -ne 0
test "$(sha256sum "$NGX_CONF" | awk '{print $1}')" = "$ORIG_NGX_SHA"
test "$(stat -c '%a' "${NGX_CONF}.bak")" = "600"
python3 - "${WORKDIR}/p8-nginx-fail.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
assert r["status"] == "rolled_back" and r["rolled_back"] is True, r
PY

# Passing validation (use real nginx -t if installed, else verify file non-empty via hook) -> applies cleanly, then rollback restores original
NGX_TEST_CMD='test -s "$RAAH_DARO_NGINX_CONF"'
if command -v nginx >/dev/null 2>&1; then
  cat >"${WORKDIR}/p8-nginx-harness.conf" <<EOF
pid ${WORKDIR}/p8-nginx.pid;
error_log stderr warn;
events {}
http {
    access_log off;
    include ${NGX_CONF};
}
EOF
  NGX_TEST_CMD="nginx -t -c ${WORKDIR}/p8-nginx-harness.conf"
fi

"$BIN" nginx apply --out "$NGX_CONF" --server-name "edge.nordic-cdn.test" \
  --port 8443 --ws-path "/v8secretws" --tunnel-upstream "10.200.2.1:19451" \
  --test-cmd "$NGX_TEST_CMD" --yes --json > "${WORKDIR}/p8-nginx-good.json"
test "$(sha256sum "$NGX_CONF" | awk '{print $1}')" != "$ORIG_NGX_SHA"

"$BIN" nginx rollback --out "$NGX_CONF" --test-cmd "$NGX_TEST_CMD" --yes --json >/dev/null
test "$(sha256sum "$NGX_CONF" | awk '{print $1}')" = "$ORIG_NGX_SHA"
log "   ISOLATED_NGINX_PLAN_APPLY_ROLLBACK=PASS"

log "44. Final Phase 8 shutdown, secret redaction & host hygiene verification..."
kill -TERM "$P8_KH_PID" "$P8_IR_PID" "$P8_BKD_PID" "$P8_SNIFFER_PID" 2>/dev/null || true
wait "$P8_KH_PID" "$P8_IR_PID" 2>/dev/null || true

HOST_CC_AFTER_P8="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unknown)"
HOST_LINKS_AFTER_P8="$(ip -o link show | awk -F': ' '{print $2}' | cut -d'@' -f1 | sort)"
HOST_IPV6_AFTER_P8="$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null || echo unknown)"
test "$HOST_CC_BEFORE" = "$HOST_CC_AFTER_P8"
test "$HOST_LINKS_BEFORE" = "$HOST_LINKS_AFTER_P8"
test "$HOST_IPV6_BEFORE" = "$HOST_IPV6_AFTER_P8"

if grep -qE "BEGIN .*PRIVATE KEY|${P8_PAIR_CODE}|${P8_PANEL_TOK}|${P8_TOTP_SECRET}|otpauth://" \
  "${WORKDIR}/p8-iran/logs/"* "${WORKDIR}/p8-kharej/logs/"* \
  "${WORKDIR}/p8-daemon-iran.log" "${WORKDIR}/p8-daemon-kharej.log" 2>/dev/null; then
  echo "Error: sensitive secret detected in Phase 8 logs!" >&2
  exit 1
fi
log "   PHASE8_HOST_HYGIENE_AND_SECRET_REDACTION=PASS"
log "ALL PHASE 1 THROUGH PHASE 8 NETWORK NAMESPACE E2E CHECKS PASSED."
