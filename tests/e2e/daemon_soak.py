"""Paired loopback daemons, persistent and fresh TCP echo, sampled process metrics.

Use python3 -B tests/e2e/daemon_soak.py bin/raah-daro --seconds 600 on Linux.
Go scheduler snapshots add diagnostic overhead. Only summary numbers are printed.
"""
import argparse
from contextlib import ExitStack
import json
import os
from pathlib import Path
import re
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time

from panel_pair import port, stop, wait


class Echo(socketserver.BaseRequestHandler):
    def handle(self):
        while data := self.request.recv(65536):
            self.request.sendall(data)


def start_pair(binary, root, stack, ingress, target, *, relay=None, resume=True):
    env = {k: v for k, v in os.environ.items() if not k.startswith("RAAH_DARO_")}

    def launch(label, *args, trace=False):
        out = stack.enter_context((root / label).open("wb"))
        p = subprocess.Popen([binary, *map(str, args)], cwd=root, stdin=subprocess.DEVNULL,
                             stdout=out, stderr=subprocess.STDOUT,
                             env=dict(env, GODEBUG="schedtrace=5000,scheddetail=1" if trace else ""))
        stack.callback(stop, p)
        return p

    a, b = root / "a", root / "b"
    for node, role in [(a, "primary"), (b, "secondary")]:
        if launch(role, "init", "--role", role, "--dir", node).wait(15):
            raise RuntimeError("init failed")
    addr = port()
    pairing = launch("pair", "pair", "listen", "--dir", a, "--bind", addr, "--public", addr)
    code = wait("pair ready", lambda: re.search(r"RD1-[A-Z2-7]+", (root / "pair").read_text(errors="replace")))
    if launch("join", "pair", "join", "--dir", b, code[0]).wait(15) or pairing.wait(15):
        raise RuntimeError("pairing failed")
    endpoint = port()
    if relay:
        relay.target = endpoint
    processes = {}
    for node, peer, direction in [(a, b, "reverse"), (b, a, "direct")]:
        profile = dict(name="lab", direction=direction, endpoint=endpoint, preset="balance",
                       peer_id=json.loads((peer / "node.json").read_text())["node_id"])
        if relay:
            profile["fine_tune"] = {"pool_size": 2}
            if node == b:
                profile["endpoint"] = "127.0.0.1:" + str(relay.server_address[1])
        if node == b:
            profile["mappings"] = [dict(listen=ingress, target=target)]
        (node / "tunnels.yaml").write_text(json.dumps(dict(version=1, tunnels=[profile])))
        processes[direction] = launch(direction, "daemon", "--dir", node, "--status-interval", "0", *(["--resume-tcp"] if relay and resume else []), trace=True)
    return processes


def resources(proc):
    if proc.poll() is not None:
        raise RuntimeError("daemon exited")
    if sys.platform != "linux":
        return {}
    folder = Path("/proc") / str(proc.pid)
    fields = (folder / "stat").read_text().rsplit(")", 1)[1].split()
    return dict(cpu_s=(int(fields[11]) + int(fields[12])) / os.sysconf("SC_CLK_TCK"),
                rss_bytes=int(fields[21]) * os.sysconf("SC_PAGESIZE"),
                fds=len(list((folder / "fd").iterdir())))


def summarize(rows, log):
    result = {}
    for key in rows[0]:
        values = [row[key] for row in rows]
        result[key] = dict(first=values[0], last=values[-1], peak=max(values))
    # Exclude the initial trace at startup and dead (Gdead=6) scheduler slots.
    snapshots = re.split(r"(?m)^SCHED \d+ms:", log.read_text(errors="replace"))[2:]
    live = [len(re.findall(r"(?m)^\s*G\d+: status=(?!6\b)\d+", block)) for block in snapshots]
    if live:
        result["live_goroutines"] = dict(first=live[0], last=live[-1], peak=max(live), samples=len(live))
    return result


def ping(sock, data):
    sock.sendall(data)
    reply = bytearray()
    while len(reply) < len(data):
        chunk = sock.recv(len(data) - len(reply))
        if not chunk:
            raise ConnectionError("unexpected EOF")
        reply.extend(chunk)
    if reply != data:
        raise RuntimeError("echo mismatch")


def run(binary, seconds, stack):
    root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
    backend = stack.enter_context(socketserver.ThreadingTCPServer(("127.0.0.1", 0), Echo))
    backend.daemon_threads = True
    threading.Thread(target=backend.serve_forever, daemon=True).start()
    stack.callback(backend.shutdown)
    ingress = port()
    addr = ("127.0.0.1", int(ingress.split(":")[1]))
    daemons = start_pair(binary, root, stack, ingress, "127.0.0.1:" + str(backend.server_address[1]))
    rows = {name: [] for name in daemons}

    def fresh():
        with socket.create_connection(addr, timeout=3) as s:
            ping(s, os.urandom(4096))
        return True

    wait("first forwarded echo", fresh)
    persistent = stack.enter_context(socket.create_connection(addr, timeout=3))
    ping(persistent, b"ready")
    start = time.monotonic()
    held = opened = 0
    next_open = next_sample = start
    while time.monotonic() - start < seconds:
        ping(persistent, os.urandom(32768))
        held += 1
        now = time.monotonic()
        if now >= next_open:
            fresh()
            opened += 1
            next_open = now + 1
        if now >= next_sample:
            for name, proc in daemons.items():
                rows[name].append(resources(proc))
            next_sample = now + 5
        time.sleep(.1)
    duration = time.monotonic() - start
    if held < seconds or opened < seconds / 3:
        raise RuntimeError("insufficient traffic samples")
    summary = dict(seconds=round(duration, 2), persistent_echoes=held, new_connections=opened,
                   payload_bytes_each_way=held * 32768 + opened * 4096)
    for name, proc in daemons.items():
        rows[name].append(resources(proc))
        summary[name] = summarize(rows[name], root / name)
        if seconds >= 15 and "live_goroutines" not in summary[name]:
            raise RuntimeError("missing Go scheduler trace")
    print(json.dumps(summary), flush=True)
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
            out.write("### Loopback daemon soak\n\n```json\n" + json.dumps(summary, indent=2) + "\n```\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--seconds", type=int, default=600)
    args = parser.parse_args()
    if args.seconds < 5:
        parser.error("minimum duration is five seconds")
    with ExitStack() as cleanup:
        run(args.binary.resolve(), args.seconds, cleanup)
