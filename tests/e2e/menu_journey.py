"""Drive both setup menus in a disposable, loopback-only Linux namespace."""
from contextlib import ExitStack
import os
from pathlib import Path
import re
import socket
import socketserver
import subprocess as sp
import sys
import tempfile
import threading
from daemon_soak import Echo, ping
from panel_pair import port, stop, wait


def exercise(stack, rd):
    assert socket.if_nameindex() == [(1, "lo")]
    root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
    left, right = root/"left", root/"right"
    backend = stack.enter_context(socketserver.ThreadingTCPServer(("127.0.0.1", 0), Echo))
    threading.Thread(target=backend.serve_forever, daemon=True).start()
    stack.callback(backend.shutdown)
    listen = port()
    tunnel = port()
    while tunnel == listen:
        tunnel = port()

    def menu(node, keys):
        output = root/(node.name+".log")
        proc = sp.Popen([rd,"menu","--no-color","--dir",node],cwd=root,stdin=sp.PIPE,
                        stdout=stack.enter_context(output.open("wb")),stderr=sp.STDOUT,
                        env=dict(os.environ,PATH="/nonexistent"))
        stack.callback(stop,proc)
        proc.stdin.write(keys.encode())
        proc.stdin.flush()
        return output

    dst = backend.server_address[1]
    log = menu(left, f"1\n1\n2\n1\nlab\n127.0.0.1\n{tunnel.split(':')[1]}\n1\n0\n0\n{listen}=127.0.0.1:{dst}\n")
    token = wait("setup link", lambda: re.search(r"rd://\S{12,}", log.read_text(errors="replace")))
    menu(right,"2\n1\n"+token[0]+"\n")
    wait("import",lambda: (right/"tunnels.yaml").exists())
    for node in [left,right]:
        proc = sp.Popen([rd,"daemon","--dir",node,"--status-interval","0"],cwd=root,
                        stdout=sp.DEVNULL,stderr=sp.DEVNULL)
        stack.callback(stop,proc)

    def probe():
        with socket.create_connection(("127.0.0.1",int(listen.split(":")[1])),timeout=2) as sock:
            ping(sock,os.urandom(64))
        return True

    wait("terminal first echo",probe)
    print("::notice::Terminal creation, import, daemon startup and application echo passed")


if __name__ == "__main__":
    with ExitStack() as stack:
        exercise(stack,sys.argv[1])
