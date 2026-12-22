"""Bounded multi-client regression using two disposable loopback daemons."""
import argparse
from concurrent.futures import ThreadPoolExecutor, wait as wait_futures
from contextlib import ExitStack
import json
import math
import os
from pathlib import Path
import socket
import socketserver
import tempfile
import threading
import time

from daemon_soak import Echo, ping, port, resources, start_pair, wait


class Backend(socketserver.ThreadingTCPServer):
    request_queue_size = 512
    daemon_threads = True


def latencies(values):
    values.sort()
    return {f"p{p}": round(1000 * values[math.ceil(len(values)*p/100)-1], 2)
            for p in (50, 95, 99)} if values else {}


def stage(addr, daemons, clients, rounds):
    held, fresh, failures = [], [], []
    samples = {name: [] for name in daemons}
    began = None

    def sample():
        for name, proc in daemons.items():
            samples[name].append(resources(proc))

    def release():
        nonlocal began
        sample()
        began = time.monotonic()

    start = threading.Barrier(clients + 1, action=release, timeout=30)

    def client():
        try:
            with socket.create_connection(addr, timeout=10) as stream:
                ping(stream, os.urandom(32))
                start.wait()
                for n in range(rounds):
                    data = os.urandom(32768)
                    t = time.monotonic()
                    ping(stream, data)
                    held.append(time.monotonic()-t)
                    if n % 8 == 0:
                        data = os.urandom(4096)
                        t = time.monotonic()
                        with socket.create_connection(addr, timeout=10) as extra:
                            ping(extra, data)
                        fresh.append(time.monotonic()-t)
        except (OSError, RuntimeError) as exc:
            failures.append(type(exc).__name__)
            start.abort()

    with ThreadPoolExecutor(max_workers=clients) as pool:
        ramp = time.monotonic()
        tasks = [pool.submit(client) for _ in range(clients)]
        try:
            start.wait()
        except threading.BrokenBarrierError:
            failures.append("incomplete ramp")
        pending = tasks
        while pending:
            _, pending = wait_futures(pending, timeout=.1)
            sample()
        for task in tasks:
            task.result()
        elapsed = time.monotonic()-(began or ramp)
    size = len(held)*32768 + len(fresh)*4096
    result = dict(clients=clients, ready=clients if began else 0,
                  seconds=round(elapsed, 3), held=len(held),
                  fresh=len(fresh), errors=len(failures), bytes_each_way=size,
                  mbps_each_way=round(size*8/elapsed/1e6, 2),
                  held_ms=latencies(held), fresh_ms=latencies(fresh))
    if failures:
        result["first_error"] = failures[0]
    for name, rows in samples.items():
        if rows[0]:
            result[name] = dict(cpu_s=round(rows[-1]["cpu_s"]-rows[0]["cpu_s"], 3),
                                peak_rss_bytes=max(row["rss_bytes"] for row in rows),
                                peak_fds=max(row["fds"] for row in rows))
    line = json.dumps(result, separators=(",", ":"))
    if os.getenv("GITHUB_ACTIONS") == "true":
        print(f"::notice title=Capacity {clients}::{line}", flush=True)
    else:
        print(line, flush=True)
    if failures or len(held) != clients*rounds or len(fresh) != clients*math.ceil(rounds/8):
        raise RuntimeError("capacity stage incomplete")


def run(binary, stages, rounds):
    with ExitStack() as stack:
        root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        server = stack.enter_context(Backend(("127.0.0.1", 0), Echo))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        stack.callback(server.shutdown)
        ingress = port()
        addr = ("127.0.0.1", int(ingress.split(":")[1]))
        daemons = start_pair(binary, root, stack, ingress, f"127.0.0.1:{server.server_address[1]}")

        def ready():
            with socket.create_connection(addr, timeout=3) as conn:
                ping(conn, os.urandom(32))
            return True

        wait("initial echo", ready)
        for clients in stages:
            stage(addr, daemons, clients, rounds)
            ready()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--clients", type=int, nargs="+", default=[16, 64, 128])
    parser.add_argument("--rounds", type=int, default=32)
    args = parser.parse_args()
    if len(args.clients) > 5 or any(not 1 <= n <= 128 for n in args.clients) or not 1 <= args.rounds <= 128:
        parser.error("use 1–5 stages with 1–128 clients and 1–128 rounds")
    run(args.binary.resolve(), args.clients, args.rounds)
