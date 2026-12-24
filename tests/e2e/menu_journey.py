"""Drive both setup menus in a disposable pair of Linux namespaces without a default route."""
from contextlib import ExitStack
import os
from pathlib import Path
import re
import socket
import subprocess as sp
import sys
import tempfile
from daemon_soak import ping
from panel_pair import port, stop, wait


def exercise(stack, rd):
    assert {n for _,n in socket.if_nameindex()} == {"lo","lab0"}
    assert not sp.check_output(["ip","route","show","default"])
    peer = ["sudo","-n","ip","netns","exec","rd-peer","runuser","-u","runner","--"]
    root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
    left, right = root/"left", root/"right"
    # Only the peer has this echo service. It is unreachable from the
    # creator unless the primary listener forwards the request.
    server = """
import socketserver
class Echo(socketserver.BaseRequestHandler):
    def handle(self):
        while data := self.request.recv(256):
            self.request.sendall(data)
with socketserver.TCPServer(("127.0.0.1", 0), Echo) as srv:
    print(srv.server_address[1], flush=True)
    srv.serve_forever()
"""
    backend = sp.Popen(peer+["python3","-c",server], stdout=sp.PIPE)
    stack.callback(stop,backend)
    dst = int(backend.stdout.readline())
    listen = port()
    tunnel = port()
    while tunnel == listen:
        tunnel = port()

    def menu(node, keys):
        output = root/(node.name+".log")
        prefix = peer if node == right else []
        proc = sp.Popen(prefix+["/usr/bin/env","PATH=/nonexistent",rd,"menu","--no-color","--dir",node],cwd=root,stdin=sp.PIPE,
                        stdout=stack.enter_context(output.open("wb")),stderr=sp.STDOUT,
                        env=os.environ)
        stack.callback(stop,proc)
        proc.stdin.write(keys.encode())
        proc.stdin.flush()
        return output

    log = menu(left, f"1\n1\n2\n1\nlab\n192.0.2.1\n{tunnel.split(':')[1]}\n1\n0\n0\n{listen}=127.0.0.1:{dst}\n\n")
    token = wait("setup link", lambda: re.search(r"rd://\S{12,}", log.read_text(errors="replace")))
    menu(right,"2\n1\n"+token[0]+"\n")
    wait("import",lambda: (right/"tunnels.yaml").exists())
    for node in [left,right]:
        prefix = peer if node == right else []
        proc = sp.Popen(prefix+[rd,"daemon","--dir",node,"--status-interval","0"],cwd=root,
                        stdout=sp.DEVNULL,stderr=sp.DEVNULL)
        stack.callback(stop,proc)

    assert listen in (left/"tunnels.yaml").read_text()
    assert listen not in (right/"tunnels.yaml").read_text()

    def probe():
        with socket.create_connection(("127.0.0.1",int(listen.split(":")[1])),timeout=2) as sock:
            ping(sock,os.urandom(64))
        return True

    wait("terminal first echo",probe)
    print("::notice::Terminal creation, import, daemon startup and application echo passed")


if __name__ == "__main__":
    with ExitStack() as stack:
        try:
            exercise(stack,sys.argv[1])
        except RuntimeError as exc:
            print("::error::"+str(exc),flush=True)
            raise
