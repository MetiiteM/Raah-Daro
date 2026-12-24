"""Drive both setup menus in a disposable, pair of Linux namespaces without a default route."""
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
from daemon_soak import Echo
from panel_pair import port, stop, wait


def exercise(stack, rd):
    assert {n for _,n in socket.if_nameindex()} == {"lo","lab0"}
    assert not sp.check_output(["ip","route","show","default"])
    peer = ["sudo","-n","ip","netns","exec","rd-peer","runuser","-u","runner","--"]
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
        prefix = peer if node == right else []
        proc = sp.Popen(prefix+["/usr/bin/env","PATH=/nonexistent",rd,"menu","--no-color","--dir",node],cwd=root,stdin=sp.PIPE,
                        stdout=stack.enter_context(output.open("wb")),stderr=sp.STDOUT,
                        env=os.environ)
        stack.callback(stop,proc)
        proc.stdin.write(keys.encode())
        proc.stdin.flush()
        return output

    dst = backend.server_address[1]
    log = menu(left, f"1\n1\n2\n1\nlab\n192.0.2.1\n{tunnel.split(':')[1]}\n1\n0\n0\n{listen}=127.0.0.1:{dst}\n")
    token = wait("setup link", lambda: re.search(r"rd://\S{12,}", log.read_text(errors="replace")))
    menu(right,"2\n1\n"+token[0]+"\n")
    wait("import",lambda: (right/"tunnels.yaml").exists())
    for node in [left,right]:
        prefix = peer if node == right else []
        proc = sp.Popen(prefix+[rd,"daemon","--dir",node,"--status-interval","0"],cwd=root,
                        stdout=sp.DEVNULL,stderr=sp.DEVNULL)
        stack.callback(stop,proc)

    def probe():
        # Both profiles retain the forwarding rule. Dial the secondary listener
        # so the request crosses the veth to the primary echo service.
        script = "import socket,sys; s=socket.create_connection(('127.0.0.1',int(sys.argv[1])),2); s.sendall(b'first'); assert s.recv(5,socket.MSG_WAITALL)==b'first'"
        if sp.run(peer+["python3","-c",script,listen.split(":")[1]],timeout=6,stderr=sp.DEVNULL).returncode:
            return False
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
