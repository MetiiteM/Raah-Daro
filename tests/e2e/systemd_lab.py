"""Only for a disposable GitHub-hosted Linux VM. Never run against existing state."""
from contextlib import ExitStack
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import socketserver
import subprocess as sp
import sys
import tempfile
import threading
import time

from daemon_soak import Echo, ping
from panel_pair import port, wait, stop


def lab(folder, stack):
    data = Path("/var/lib/raah-daro")
    binary = Path("/usr/local/bin/raah-daro")
    unit = "raah-daro.service"
    if (os.getenv("RD_LAB_RUNNER") != "github-hosted" or os.getenv("GITHUB_ACTIONS") != "true"
            or Path("/proc/1/comm").read_text().strip() != "systemd" or os.geteuid() == 0):
        raise RuntimeError("requires an ephemeral Actions runner")
    for path in (data, binary, "/usr/local/bin/rd", "/etc/raah-daro", "/etc/systemd/system/"+unit):
        if os.path.lexists(path):
            raise RuntimeError("not a clean runner")
    rc, base = folder/"rc", folder/"base"
    def deploy(action, asset=None):
        args = ["sudo", "-n", "bash", str(folder/"install.sh"), action, "--no-menu"]
        if asset:
            args.extend(["--offline", str(asset), "--sha256", hashlib.sha256(asset.read_bytes()).hexdigest()])
        return args

    # Rehearse a fresh RC installation, then put the previous binary in service.
    sp.run(deploy("install", rc), check=True)
    assert binary.read_bytes() == rc.read_bytes()
    assert Path("/usr/local/bin/rd").samefile(binary)
    sp.run(deploy("update", base), check=True)
    assert binary.read_bytes() == base.read_bytes()
    root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
    a, b = root/"a", root/"b"
    for node, role in [(a,"primary"),(b,"secondary")]:
        sp.run([base,"init","--role",role,"--dir",node], check=True, stdout=sp.DEVNULL)
    addr = port()
    output = stack.enter_context((root/"pair").open("wb"))
    pair = sp.Popen([base,"pair","listen","--dir",a,"--bind",addr,"--public",addr], stdout=output,stderr=sp.STDOUT)
    stack.callback(stop,pair)
    code = wait("pair", lambda: re.search(r"RD1-[A-Z2-7]+",(root/"pair").read_text(errors="replace")))
    sp.run([base,"pair","join","--dir",b,code[0]],check=True,stdout=sp.DEVNULL)
    assert pair.wait(15)==0
    server = stack.enter_context(socketserver.ThreadingTCPServer(("127.0.0.1",0),Echo))
    server.daemon_threads=True
    threading.Thread(target=server.serve_forever,daemon=True).start()
    stack.callback(server.shutdown)
    ingress, endpoint = port(), port()
    client = ("127.0.0.1",int(ingress.split(":")[1]))
    for node,peer,direction in [(a,b,"reverse"),(b,a,"direct")]:
        spec = dict(name="lab", direction=direction, endpoint=endpoint, preset="balance",
                    peer_id=json.loads((peer/"node.json").read_text())["node_id"])
        if node==b:
            spec["mappings"]=[dict(listen=ingress,target="127.0.0.1:"+str(server.server_address[1]))]
        (node/"tunnels.yaml").write_text(json.dumps(dict(version=1,tunnels=[spec])))
    sp.run(["sudo","cp","-a",str(b)+"/.",data],check=True)
    sp.run(["sudo","chown","-R","raah-daro:raah-daro",data],check=True)
    peer = sp.Popen([base,"daemon","--dir",a,"--status-interval","0"],stdout=sp.DEVNULL,stderr=sp.DEVNULL)
    stack.callback(stop,peer)
    stack.callback(sp.run,["sudo","systemctl","stop",unit])
    sp.run(["sudo","systemctl","start",unit],check=True)
    def pid():
        return int(sp.check_output(["systemctl","show","-p","MainPID","--value",unit]))
    def config():
        return sp.check_output(["sudo","sha256sum",data/"tunnels.yaml",data/"key.pem","/etc/raah-daro/daemon.env"])
    def echo():
        with socket.create_connection(client,timeout=.5) as conn:
            ping(conn,os.urandom(64))
        return True
    wait("first echo",echo)
    original = config()
    for action,asset in [("update",rc),("rollback",None)]:
        before=pid()
        assert before>0 and Path("/proc",str(before)).stat().st_uid!=0
        with socket.create_connection(client,timeout=1) as held:
            ping(held,b"before")
            start=last=time.monotonic()
            failures=0
            first_failure=recovered=None
            longest=0
            change=sp.Popen(deploy(action,asset))
            stack.callback(stop,change)
            while time.monotonic()-start<45:
                try:
                    echo()
                    now=time.monotonic()
                    longest=max(longest,now-last)
                    last=now
                    if first_failure is not None and recovered is None:
                        recovered=now
                    if change.poll() is not None and pid()!=before:
                        break
                except OSError:
                    failures+=1
                    if first_failure is None:
                        first_failure=time.monotonic()
                time.sleep(.05)
            else:
                raise RuntimeError("no successful request after "+action)
            assert change.wait()==0 and pid()>0 and config()==original
            assert binary.read_bytes()==(asset or base).read_bytes()
            try:
                ping(held,b"after")
                survived=True
            except OSError:
                survived=False
            report=dict(action=action,failed_requests=failures,open_stream_survived=survived,
                        max_success_gap_s=round(longest,3),first_failure_to_success_s=
                        round(recovered-first_failure,3) if recovered else None)
            print("::notice title=systemd "+action+"::"+json.dumps(report),flush=True)


if __name__=="__main__":
    with ExitStack() as cleanup:
        lab(Path(sys.argv[1]).resolve(),cleanup)
