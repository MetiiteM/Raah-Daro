"""Pause one TCP session on loopback and verify the same application socket resumes."""
from contextlib import ExitStack
from pathlib import Path
import socket
import socketserver
import sys
import tempfile
import threading
import time

from daemon_soak import Echo, ping, port, start_pair, wait


class Relay(socketserver.BaseRequestHandler):
    def handle(self):
        with socket.create_connection(('127.0.0.1', int(self.server.target.split(':')[1]))) as peer:
            peer.settimeout(None)
            self.pause = threading.Event()
            self.blocked = threading.Event()
            self.count = 0
            self.server.paths.append(self)

            def copy(src, dst, outgoing):
                try:
                    while data := src.recv(65536):
                        if outgoing:
                            self.count += len(data)
                            if self.pause.is_set():
                                self.blocked.set()
                                self.server.release.wait(8)
                        dst.sendall(data)
                except OSError:
                    pass
                finally:
                    try:
                        dst.shutdown(socket.SHUT_WR)
                    except OSError:
                        pass
            threading.Thread(target=copy, args=(peer, self.request, False), daemon=True).start()
            copy(self.request, peer, True)


class CountEcho(Echo):
    def handle(self):
        self.server.opens.append(1)
        super().handle()


with ExitStack() as stack:
    root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
    relay, echo = (stack.enter_context(socketserver.ThreadingTCPServer(('127.0.0.1', 0), cls))
                   for cls in (Relay, CountEcho))
    relay.release = threading.Event()
    relay.paths, echo.opens = [], []
    for server in (relay, echo):
        server.daemon_threads = True
        threading.Thread(target=server.serve_forever, daemon=True).start()
        stack.callback(server.shutdown)
    entry = port()
    start_pair(Path(sys.argv[1]).resolve(), root, stack, entry,
               '127.0.0.1:' + str(echo.server_address[1]), relay=relay)
    stack.callback(relay.release.set)
    wait('two sessions', lambda: len(relay.paths) >= 2)
    time.sleep(1)
    sock = stack.enter_context(socket.create_connection(('127.0.0.1', int(entry.split(':')[1])), timeout=6))
    before = [r.count for r in relay.paths]
    ping(sock, b'x' * 8192)
    hot = max(zip(relay.paths, before), key=lambda p: p[0].count - p[1])[0]
    hot.pause.set()
    start = time.monotonic()
    ping(sock, b'while stalled')
    elapsed = time.monotonic() - start
    assert hot.blocked.is_set() and elapsed < 4, elapsed
    relay.release.set()
    ping(sock, b'after recovery')
    assert len(echo.opens) == 1 and len(relay.paths) == 2
    print('one backend socket, resumed in', round(elapsed, 3), 's')
