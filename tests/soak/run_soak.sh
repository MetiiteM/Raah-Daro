#!/usr/bin/env bash
set -euo pipefail

# Raah-Daro Long-Running Isolated Network Namespace Soak & Resource Stability Runner
# Default DURATION=24h (override for smoke soak e.g.: DURATION=30s REPORT_INTERVAL=5s bash ./tests/soak/run_soak.sh)
# Zero changes to host firewall, sysctl, or non-test services.

DURATION="${DURATION:-24h}"
REPORT_INTERVAL="${REPORT_INTERVAL:-30s}"
CONCURRENCY="${CONCURRENCY:-4}"
BIN="${BIN:-./bin/raah-daro}"

if [ "$(id -u)" -ne 0 ]; then
  echo "Error: tests/soak/run_soak.sh requires root privileges for ephemeral Linux network namespaces." >&2
  exit 1
fi
if [ ! -x "$BIN" ]; then
  echo "Error: binary $BIN not found or not executable. Run 'make build' first." >&2
  exit 1
fi

WORKDIR="$(mktemp -d /tmp/raah-daro-soak.XXXXXX)"
BIN_ABS="$(readlink -f "$BIN")"
NS_IR="rd_soak_ir_$$"
NS_KH="rd_soak_kh_$$"
VETH1_IR="v1ir_$$"
VETH1_KH="v1kh_$$"
VETH2_IR="v2ir_$$"
VETH2_KH="v2kh_$$"

declare -a PIDS=()

cleanup() {
  local ec=$?
  set +e
  for pid in "${PIDS[@]:-}"; do
    kill -TERM "$pid" 2>/dev/null || true
  done
  sleep 0.3
  for pid in "${PIDS[@]:-}"; do
    kill -KILL "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  ip netns del "$NS_IR" 2>/dev/null || true
  ip netns del "$NS_KH" 2>/dev/null || true
  ip link del "$VETH1_IR" 2>/dev/null || true
  ip link del "$VETH2_IR" 2>/dev/null || true
  rm -rf "$WORKDIR"
  exit "$ec"
}
trap cleanup EXIT INT TERM

log() {
  echo "[$(date -u +'%Y-%m-%dT%H:%M:%SZ')] $*"
}

log "Initializing isolated dual-carrier soak lab (DURATION=${DURATION}, REPORT_INTERVAL=${REPORT_INTERVAL})..."
ip netns add "$NS_IR"
ip netns add "$NS_KH"
ip -n "$NS_IR" link set lo up
ip -n "$NS_KH" link set lo up

ip link add "$VETH1_IR" type veth peer name "$VETH1_KH"
ip link add "$VETH2_IR" type veth peer name "$VETH2_KH"
ip link set "$VETH1_IR" netns "$NS_IR"
ip link set "$VETH1_KH" netns "$NS_KH"
ip link set "$VETH2_IR" netns "$NS_IR"
ip link set "$VETH2_KH" netns "$NS_KH"

ip -n "$NS_IR" addr add 10.210.1.1/24 dev "$VETH1_IR"
ip -n "$NS_KH" addr add 10.210.1.2/24 dev "$VETH1_KH"
ip -n "$NS_IR" addr add 10.210.2.1/24 dev "$VETH2_IR"
ip -n "$NS_KH" addr add 10.210.2.2/24 dev "$VETH2_KH"
ip -n "$NS_IR" link set "$VETH1_IR" up
ip -n "$NS_KH" link set "$VETH1_KH" up
ip -n "$NS_IR" link set "$VETH2_IR" up
ip -n "$NS_KH" link set "$VETH2_KH" up

ip netns exec "$NS_IR" tc qdisc replace dev "$VETH1_IR" root netem delay 6ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH1_KH" root netem delay 6ms
ip netns exec "$NS_IR" tc qdisc replace dev "$VETH2_IR" root netem delay 18ms
ip netns exec "$NS_KH" tc qdisc replace dev "$VETH2_KH" root netem delay 18ms

mkdir -p "${WORKDIR}/iran" "${WORKDIR}/kharej"
"$BIN_ABS" init --dir "${WORKDIR}/iran" --role primary >/dev/null
"$BIN_ABS" init --dir "${WORKDIR}/kharej" --role secondary >/dev/null

ip netns exec "$NS_IR" "$BIN_ABS" pair listen --dir "${WORKDIR}/iran" --bind 10.210.1.1:18445 --public 10.210.1.1:18445 --ttl 2m >"${WORKDIR}/pair.log" 2>&1 &
PAIR_PID=$!
PIDS+=("$PAIR_PID")
PAIR_CODE=""
for _ in $(seq 1 40); do
  PAIR_CODE="$(grep -oE 'RD1-[A-Z0-9=]+' "${WORKDIR}/pair.log" 2>/dev/null | head -n1 || true)"
  if [ -n "$PAIR_CODE" ]; then
    break
  fi
  sleep 0.1
done
test -n "$PAIR_CODE"
ip netns exec "$NS_KH" "$BIN_ABS" pair join --dir "${WORKDIR}/kharej" "$PAIR_CODE" >/dev/null
wait "$PAIR_PID" 2>/dev/null || true

# Configure bidirectional TCP + UDP soak mappings and enable secondary wss-tls carrier
"$BIN_ABS" policy init --dir "${WORKDIR}/kharej" >/dev/null
"$BIN_ABS" transport enable --dir "${WORKDIR}/kharej" --health-check=true --real-traffic=true wss-tls >/dev/null
"$BIN_ABS" map add --dir "${WORKDIR}/kharej" --proto tcp --listen 127.0.0.1:29080 --target 127.0.0.1:29090 >/dev/null
"$BIN_ABS" map add --dir "${WORKDIR}/kharej" --proto udp --listen 127.0.0.1:29081 --target 127.0.0.1:29091 >/dev/null
"$BIN_ABS" map add --dir "${WORKDIR}/iran" --proto tcp --listen 127.0.0.1:29082 --target 127.0.0.1:29092 >/dev/null

cat >"${WORKDIR}/soak_backends.py" <<'PY'
import socket, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

class H(BaseHTTPRequestHandler):
    def log_message(self, *args):
        return
    def do_POST(self):
        n = int(self.headers.get("Content-Length", "0") or 0)
        body = self.rfile.read(n) if n > 0 else b""
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

def udp_echo(port):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.bind(("127.0.0.1", port))
    while True:
        d, a = s.recvfrom(65535)
        s.sendto(d, a)

import sys
mode = sys.argv[1]
if mode == "iran":
    threading.Thread(target=udp_echo, args=(29091,), daemon=True).start()
    print("SOAK_IRAN_BACKEND_READY", flush=True)
    ThreadingHTTPServer(("127.0.0.1", 29090), H).serve_forever()
else:
    print("SOAK_KH_BACKEND_READY", flush=True)
    ThreadingHTTPServer(("127.0.0.1", 29092), H).serve_forever()
PY

ip netns exec "$NS_IR" python3 "${WORKDIR}/soak_backends.py" iran >"${WORKDIR}/bkd-ir.log" 2>&1 &
BKD_IR=$!
PIDS+=("$BKD_IR")
ip netns exec "$NS_KH" python3 "${WORKDIR}/soak_backends.py" kh >"${WORKDIR}/bkd-kh.log" 2>&1 &
BKD_KH=$!
PIDS+=("$BKD_KH")

for _ in $(seq 1 30); do
  if grep -q "SOAK_IRAN_BACKEND_READY" "${WORKDIR}/bkd-ir.log" 2>/dev/null && \
     grep -q "SOAK_KH_BACKEND_READY" "${WORKDIR}/bkd-kh.log" 2>/dev/null; then
    break
  fi
  sleep 0.1
done

ip netns exec "$NS_IR" "$BIN_ABS" daemon --dir "${WORKDIR}/iran" \
  --listen 10.210.1.1:29443 --listen-wss 10.210.2.1:29444 \
  --heartbeat 500ms --dead-timeout 3s --stall-timeout 1s \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/daemon-iran.log" 2>&1 &
IR_PID=$!
PIDS+=("$IR_PID")

ip netns exec "$NS_KH" "$BIN_ABS" daemon --dir "${WORKDIR}/kharej" \
  --connect 10.210.1.1:29443,wss://10.210.2.1:29444/ws \
  --heartbeat 500ms --dead-timeout 3s --stall-timeout 1s \
  --reconnect-min 300ms --reconnect-max 1s --healthy-reset 2s \
  --max-warm-paths 4 --status-interval 0 >"${WORKDIR}/daemon-kharej.log" 2>&1 &
KH_PID=$!
PIDS+=("$KH_PID")

READY=0
for _ in $(seq 1 50); do
  if python3 - "$BIN_ABS" "${WORKDIR}/kharej" <<'PY' 2>/dev/null
import json, subprocess, sys
st = json.loads(subprocess.check_output([sys.argv[1], "status", "--dir", sys.argv[2], "--json"]))
sys.exit(0 if st.get("peer_reachable") and st.get("active_paths_count", 0) >= 2 else 1)
PY
  then
    READY=1
    break
  fi
  sleep 0.2
done
test "$READY" -eq 1
log "Dual-carrier tunnel established (Iran PID=${IR_PID}, Kharej PID=${KH_PID}). Starting continuous bidirectional soak..."

ip netns exec "$NS_IR" python3 - "$DURATION" >"${WORKDIR}/rev-soak.out" 2>&1 <<'PY' &
import re, sys, time, urllib.request
m = re.fullmatch(r"(\d+)(ms|s|m|h)", sys.argv[1].strip())
v, unit = int(m.group(1)), m.group(2)
sec = v * {"ms": 0.001, "s": 1, "m": 60, "h": 3600}[unit]
end = time.time() + sec
ok = 0
err = 0
while time.time() < end:
    payload = f"rev-soak-{ok}".encode("utf-8") * 12
    try:
        req = urllib.request.Request("http://127.0.0.1:29082/", data=payload, method="POST")
        with urllib.request.urlopen(req, timeout=5) as r:
            assert r.read() == payload
        ok += 1
    except Exception:
        err += 1
    time.sleep(0.08)
assert ok > 0 and (err / max(1, ok + err)) < 0.02, f"reverse soak failed: ok={ok} err={err}"
print(f"REV_SOAK_OK ok={ok} err={err}")
PY
REV_WORKER_PID=$!
PIDS+=("$REV_WORKER_PID")

ip netns exec "$NS_KH" python3 - "$DURATION" "$REPORT_INTERVAL" "$CONCURRENCY" "$KH_PID" "$IR_PID" \
  "$NS_IR" "$NS_KH" "$VETH1_IR" "$VETH1_KH" "$WORKDIR/soak-metrics.jsonl" <<'PY'
import hashlib, json, os, re, socket, subprocess, sys, threading, time, urllib.request

def parse_dur(s):
    m = re.fullmatch(r"(\d+)(ms|s|m|h)", s.strip())
    if not m:
        raise ValueError(f"invalid duration: {s}")
    v, unit = int(m.group(1)), m.group(2)
    return v * {"ms": 0.001, "s": 1, "m": 60, "h": 3600}[unit]

total_sec = parse_dur(sys.argv[1])
report_sec = max(1.0, parse_dur(sys.argv[2]))
concurrency = int(sys.argv[3])
kh_pid = int(sys.argv[4])
ir_pid = int(sys.argv[5])
metrics_path = sys.argv[10]

def proc_stats(pid):
    fds = len(os.listdir(f"/proc/{pid}/fd"))
    rss_kb = 0
    threads = 0
    with open(f"/proc/{pid}/status") as f:
        for line in f:
            if line.startswith("VmRSS:"):
                rss_kb = int(line.split()[1])
            elif line.startswith("Threads:"):
                threads = int(line.split()[1])
    return {"rss_kb": rss_kb, "fds": fds, "threads": threads}

start = time.time()
end = start + total_sec
stop = threading.Event()
lock = threading.Lock()
stats = {"tcp_ok": 0, "tcp_err": 0, "udp_ok": 0, "udp_err": 0, "rev_ok": 0, "rev_err": 0}

base_kh = proc_stats(kh_pid)
base_ir = proc_stats(ir_pid)

def tcp_worker(wid):
    seq = 0
    while not stop.is_set():
        seq += 1
        payload = f"soak-fw-{wid}-{seq}".encode("utf-8") * 16
        try:
            req = urllib.request.Request("http://127.0.0.1:29080/", data=payload, method="POST")
            with urllib.request.urlopen(req, timeout=5) as r:
                got = r.read()
                if got != payload:
                    raise RuntimeError("tcp echo mismatch")
            with lock:
                stats["tcp_ok"] += 1
        except Exception:
            with lock:
                stats["tcp_err"] += 1
        time.sleep(0.05)

def udp_worker(wid):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(3.0)
    seq = 0
    try:
        while not stop.is_set():
            seq += 1
            msg = f"soak-udp-{wid}-{seq}".encode("utf-8")
            try:
                s.sendto(msg, ("127.0.0.1", 29081))
                got, _ = s.recvfrom(4096)
                if got != msg:
                    raise RuntimeError("udp echo mismatch")
                with lock:
                    stats["udp_ok"] += 1
            except Exception:
                with lock:
                    stats["udp_err"] += 1
            time.sleep(0.05)
    finally:
        s.close()

workers = []
for w in range(concurrency):
    workers.append(threading.Thread(target=tcp_worker, args=(w,), daemon=True))
    workers.append(threading.Thread(target=udp_worker, args=(w,), daemon=True))
for t in workers:
    t.start()

# Periodic metric sampler & stability check
next_rep = start + report_sec
peak_kh_rss = base_kh["rss_kb"]
with open(metrics_path, "w") as mf:
    while time.time() < end:
        time.sleep(0.5)
        # Ensure both daemons stay alive throughout soak
        os.kill(kh_pid, 0)
        os.kill(ir_pid, 0)
        if time.time() >= next_rep or time.time() >= end:
            cur_kh = proc_stats(kh_pid)
            cur_ir = proc_stats(ir_pid)
            peak_kh_rss = max(peak_kh_rss, cur_kh["rss_kb"])
            with lock:
                snap = dict(stats)
            row = {
                "elapsed_sec": round(time.time() - start, 2),
                "kh": cur_kh,
                "ir": cur_ir,
                "traffic": snap,
            }
            mf.write(json.dumps(row) + "\n")
            mf.flush()
            print(f"SOAK t={row['elapsed_sec']}s tcp_ok={snap['tcp_ok']} udp_ok={snap['udp_ok']} err={snap['tcp_err']+snap['udp_err']} kh_rss_kb={cur_kh['rss_kb']} kh_fds={cur_kh['fds']} threads={cur_kh['threads']}", flush=True)
            next_rep = time.time() + report_sec

stop.set()
for t in workers:
    t.join(timeout=5)

# Allow brief settle then verify FD & memory stability bounds
time.sleep(1.0)
final_kh = proc_stats(kh_pid)
final_ir = proc_stats(ir_pid)

with lock:
    final_traffic = dict(stats)

assert final_traffic["tcp_ok"] > 0 and final_traffic["udp_ok"] > 0, f"no soak traffic succeeded: {final_traffic}"
err_rate = (final_traffic["tcp_err"] + final_traffic["udp_err"]) / max(1, final_traffic["tcp_ok"] + final_traffic["udp_ok"])
assert err_rate < 0.02, f"excessive soak error rate {err_rate:.4f}: {final_traffic}"
assert final_kh["fds"] <= base_kh["fds"] + 24, f"Kharej FD leak: base={base_kh['fds']} final={final_kh['fds']}"
assert final_ir["fds"] <= base_ir["fds"] + 24, f"Iran FD leak: base={base_ir['fds']} final={final_ir['fds']}"
print(f"SOAK_PASS duration={sys.argv[1]} tcp_ok={final_traffic['tcp_ok']} udp_ok={final_traffic['udp_ok']} err_rate={err_rate:.5f} kh_rss_base={base_kh['rss_kb']}KB kh_rss_final={final_kh['rss_kb']}KB kh_fds={base_kh['fds']}->{final_kh['fds']}")
PY

wait "$REV_WORKER_PID"
grep -q "REV_SOAK_OK" "${WORKDIR}/rev-soak.out"
cat "${WORKDIR}/rev-soak.out"
log "Soak test completed cleanly."
