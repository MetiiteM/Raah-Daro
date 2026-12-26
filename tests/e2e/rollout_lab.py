"""Isolated Linux rehearsal after systemd_lab.py, on the same disposable VM."""
from contextlib import ExitStack
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import socket
import socketserver
import subprocess as sp
import sys
import tempfile
import threading
import time

from daemon_soak import ping
from panel_pair import Panel, port, wait, stop


class Echo(socketserver.BaseRequestHandler):
    reject = threading.Event()
    rejected = threading.Event()

    def handle(self):
        while data := self.request.recv(65536):
            if self.reject.is_set():
                self.rejected.set()
                self.request.sendall(bytes(len(data)))
            else:
                self.request.sendall(data)



def rehearsal(work, stack):
    if os.environ.get("RD_LAB_RUNNER") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise RuntimeError("requires a disposable Actions VM")
    unit = "raah-daro.service"
    binary = Path("/usr/local/bin/raah-daro")
    root = Path("/var/lib/raah-daro")
    rc1, rc2 = work/"rc", work/"rc2"
    assert binary.read_bytes() == (work/"base").read_bytes()
    assert sp.run(["systemctl","is-active","--quiet",unit]).returncode == 3
    tmp = Path(stack.enter_context(tempfile.TemporaryDirectory()))
    def deploy(action,asset=None):
        args=["sudo","-n","bash","install.sh",action,"--no-menu"]
        if asset:
            args += ["--offline",str(asset),"--sha256",hashlib.sha256(asset.read_bytes()).hexdigest()]
        return args
    # Enable graceful mode with the candidate supervisor. The stable
    # supervisor remains pinned when only the worker binary is updated.
    sp.run(deploy("update",rc2),check=True)
    backend=stack.enter_context(socketserver.ThreadingTCPServer(("127.0.0.1",0),Echo))
    backend.daemon_threads=True
    threading.Thread(target=backend.serve_forever,daemon=True).start()
    stack.callback(backend.shutdown)
    public=port()
    client=("127.0.0.1",int(public.split(":")[1]))
    target="127.0.0.1:"+str(backend.server_address[1])
    slots={}
    seen={public,target}
    def unique():
        while True:
            addr=port()
            if addr not in seen:
                seen.add(addr)
                return addr
    for name in ("blue","green"):
        remote,local=tmp/(name+"-remote"),tmp/name
        for d,role in [(remote,"primary"),(local,"secondary")]:
            sp.run([rc1,"init","--role",role,"--dir",d],stdout=sp.DEVNULL,check=True)
        addr=unique()
        log=tmp/(name+"-pair")
        output=stack.enter_context(log.open("wb"))
        pair=sp.Popen([rc1,"pair","listen","--dir",remote,"--bind",addr,"--public",addr],stdout=output,stderr=sp.STDOUT)
        stack.callback(stop,pair)
        code=wait("pair",lambda:re.search(r"RD1-[A-Z2-7]+",log.read_text(errors="replace")))
        sp.run([rc1,"pair","join","--dir",local,code[0]],check=True,stdout=sp.DEVNULL)
        assert pair.wait(15)==0
        endpoint=unique()
        slots[name]=unique()
        for d,peer,direction in [(remote,local,"reverse"),(local,remote,"direct")]:
            spec=dict(name="lab",direction=direction,endpoint=endpoint,preset="balance",
                      peer_id=json.loads((peer/"node.json").read_text())["node_id"])
            if d==local:
                spec["mappings"]=[dict(listen=slots[name],target=target)]
            (d/"tunnels.yaml").write_text(json.dumps(dict(version=1,tunnels=[spec])))
        sp.run(["sudo","cp","-a",local,root/name],check=True)
        sp.run(["sudo","chown","-R","raah-daro:raah-daro",root/name],check=True)
        proc=sp.Popen([rc1,"daemon","--dir",remote,"--status-interval","0"],stdout=sp.DEVNULL,stderr=sp.DEVNULL)
        stack.callback(stop,proc)
    cfg=tmp/"rollout.json"
    cfg.write_text(json.dumps(dict(listen=public,check="echo",drain_seconds=90)))
    sp.run(["sudo","install","-g","raah-daro","-m","640",cfg,"/etc/raah-daro/rollout.json"],check=True)
    sp.run(deploy("enable-graceful"),check=True)
    assert Path(str(binary)+".supervisor").read_bytes()==rc2.read_bytes()
    stack.callback(sp.run,["sudo","systemctl","stop",unit])
    sp.run(["sudo","systemctl","start",unit],check=True)
    def fresh():
        with socket.create_connection(client,timeout=2) as s:
            ping(s,os.urandom(64))
        return True
    def slot():
        return sp.check_output(["sudo","cat",root/"active-slot"]).decode()
    def pid():
        return int(sp.check_output(["systemctl","show","-p","MainPID","--value",unit]))
    def idle(name):
        with socket.socket() as s:
            return s.connect_ex(("127.0.0.1",int(slots[name].split(":")[1])))!=0
    wait("stable entry",fresh)
    main=pid()
    assert main>0 and slot()=="blue"
    panel=Panel()
    token=secrets.token_hex(32)
    ui=sp.Popen(["sudo","-u","raah-daro","--preserve-env=RAAH_DARO_PANEL_TOKEN",str(binary)+".supervisor","panel",
                  "--dir",str(root),"--listen",panel.addr,"--base-path","/lab/","--tls-mode","off","--enable-controls"],
                 env=dict(os.environ,RAAH_DARO_PANEL_TOKEN=token),stdout=sp.DEVNULL,stderr=sp.DEVNULL)
    stack.callback(stop,ui)
    wait("rollout panel",lambda:panel.call("auth/status"))
    panel.call("system/rollout",expected=401)
    assert panel.call("auth/login",{"token":token})["authenticated"]
    def decide(body,expected=200):
        panel.client.addheaders=[("X-RD-Rollout","1")]
        try:
            return panel.call("system/rollout/command",body,expected=expected)
        finally:
            panel.client.addheaders=[]
    assert decide(dict(action="plan",config=json.loads(cfg.read_text())))["ready"]
    assert panel.call("system/rollout")["supervisor"]["active"]=="blue"
    sp.run(deploy("update",rc1),check=True)
    assert slot()=="green"
    wait("initial drain",lambda:idle("blue"))
    def configs():
        return [sp.check_output(["sudo","cat",root/name/"tunnels.yaml"]) for name in slots]
    original=configs()
    held=[]
    def hold():
        s=stack.enter_context(socket.create_connection(client,timeout=2))
        ping(s,b"start")
        held.append(s)
    hold()
    for action,asset in [("update",rc2),("rollback",None)]:
        before=slot()
        args=deploy(action,asset)+["--panel-confirm"]
        cmd=sp.Popen(args)
        stack.callback(stop,cmd)
        def pending():
            view=panel.call("system/rollout")
            op=view.get("operation") or {}
            return op if op.get("state")=="waiting" else None
        op=wait("request",pending)
        assert op["action"]==action and op["sha256"]==hashlib.sha256((asset or rc1).read_bytes()).hexdigest()
        decision={"action":"approve","id":op["id"]}
        panel.call("system/rollout/command",decision,expected=403)
        assert decide(decision)["accepted"]
        start=last=time.monotonic()
        longest=0
        count=0
        while True:
            for s in held:
                ping(s,os.urandom(128))
            fresh()
            count+=1
            now=time.monotonic()
            longest=max(longest,now-last)
            last=now
            if cmd.poll() is not None:
                break
            assert now-start<60
            time.sleep(.05)
        assert cmd.wait()==0 and pid()==main and slot()!=before
        assert binary.read_bytes()==(asset or rc1).read_bytes()
        assert configs()==original, "slot configuration changed"
        for s in held:
            ping(s,b"still open")
        print("::notice title=Graceful "+action+"::"+json.dumps(dict(
            open_streams_survived=len(held),fresh_successes=count,failed_requests=0,
            max_success_gap_s=round(longest,3),elapsed_s=round(last-start,3))),flush=True)
        view=panel.call("system/rollout")
        assert view["supervisor"]["active"]==slot()
        check=view["supervisor"]["check"]
        assert check["reason"]=="ready" and check["passed"]==2 and check["slot"]==slot()
        assert check["reuse"]==(action=="rollback")
        assert any(x["state"]=="active" and x.get("health")=="UP" for x in view["supervisor"]["slots"])
        assert view["operation"]["state"]=="completed"
        assert any(x["state"]=="draining" and x["clients"]>=1 for x in view["supervisor"]["slots"])
        decide(decision,expected=409)
        if action=="update":
            report=json.loads(sp.check_output(["sudo","/usr/local/bin/rd","health","--json"]))
            assert report["ready"] and report["up"]==1
            hold()
    held.pop().close()
    wait("retired worker stopped",lambda:idle("blue"))
    # The worker is running and its profile is UP, but the target returns bad data.
    Echo.reject.set()
    try:
        assert sp.run(deploy("update",rc2),timeout=45).returncode!=0
        assert Echo.rejected.is_set()
        assert panel.call("system/rollout")["supervisor"]["check"]["reason"]=="echo_mismatch"
    finally:
        Echo.reject.clear()
    assert slot()=="green" and pid()==main and binary.read_bytes()==rc1.read_bytes()
    ping(held[0],b"verified after target rejection")
    assert fresh()
    print("::notice title=Application gate::Wrong echo rejected while worker was UP; existing stream verified.")
    # A live process and a valid profile are insufficient. Break only the candidate's
    # peer, leave the current route running and verify restoration of the binary.
    wrong=json.loads((tmp/"blue"/"tunnels.yaml").read_text())
    wrong["tunnels"][0]["endpoint"]=unique()
    sp.run(["sudo","tee",root/"blue"/"tunnels.yaml"],input=json.dumps(wrong).encode(),stdout=sp.DEVNULL,check=True)
    assert sp.run(deploy("update",rc2),timeout=45).returncode!=0
    assert slot()=="green" and pid()==main and binary.read_bytes()==rc1.read_bytes()
    ping(held[0],b"after rejection")
    assert fresh()
    print("::notice title=Recovery::Failed candidate rejected; current binary, old stream and fresh echo verified.")


if __name__=="__main__":
    with ExitStack() as stack:
        rehearsal(Path(sys.argv[1]).resolve(),stack)
