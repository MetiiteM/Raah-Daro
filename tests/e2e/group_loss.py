"""Map each user socket to a physical loopback session by measured byte deltas."""
from contextlib import ExitStack
from pathlib import Path
import os
import socket
import socketserver
import sys
import tempfile
import threading
import time
from daemon_soak import Echo, ping, port, start_pair, wait


class Carrier(socketserver.BaseRequestHandler):
    def handle(self):
        with socket.create_connection(("127.0.0.1", int(self.server.target.split(":")[1]))) as upstream:
            self.upstream = upstream
            self.count = 0
            self.server.paths.append(self)

            def copy(src, dst):
                try:
                    while data := src.recv(65536):
                        if src is self.request:
                            self.count += len(data)
                        dst.sendall(data)
                except OSError:
                    pass
                finally:
                    try:
                        dst.shutdown(socket.SHUT_WR)
                    except OSError:
                        pass

            threading.Thread(target=copy, args=(upstream, self.request), daemon=True).start()
            copy(self.request, upstream)


class Target(Echo):
    def handle(self):
        self.server.opens.append(1)
        super().handle()


def exercise(binary, resume):
    with ExitStack() as stack:
        root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        relay, target = (stack.enter_context(socketserver.ThreadingTCPServer(("127.0.0.1", 0), cls))
                         for cls in (Carrier, Target))
        relay.paths, target.opens = [], []
        for server in (relay, target):
            server.daemon_threads = True
            threading.Thread(target=server.serve_forever, daemon=True).start()
            stack.callback(server.shutdown)
        addr = port()
        start_pair(binary, root, stack, addr, "127.0.0.1:"+str(target.server_address[1]),
                   relay=relay, resume=resume)
        wait("two sessions", lambda: len(relay.paths) >= 2)
        time.sleep(1)
        flows = []
        for k in range(12):
            c = stack.enter_context(socket.create_connection(("127.0.0.1", int(addr.split(":")[1])), 8))
            before = [x.count for x in relay.paths]
            ping(c, os.urandom(16384))
            hit = [j for j, (x, n) in enumerate(zip(relay.paths, before)) if x.count-n >= 16384]
            assert len(hit) == 1, hit
            flows.append((k,c,hit[0]))
        assert len(relay.paths)==2 and len(target.opens)==12
        victim = flows[0][2]
        assigned = [k for k,_,idx in flows if idx==victim]
        assert 0 < len(assigned) < 12
        relay.paths[victim].request.shutdown(socket.SHUT_RDWR)
        time.sleep(.4)
        failed = []
        for k,c,_ in flows:
            try:
                ping(c, os.urandom(4096))
            except OSError:
                failed.append(k)
        print(f"::notice::Resume={resume} assigned={assigned} failed={failed} backend_opens={len(target.opens)}",flush=True)
        assert failed == ([] if resume else assigned)
        assert len(target.opens)==12


if __name__ == "__main__":
    for enabled in (False,True):
        exercise(Path(sys.argv[1]).resolve(),enabled)
