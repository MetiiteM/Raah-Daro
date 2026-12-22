"""Exercise two standalone daemons and panels on loopback, with disposable identities."""
import contextlib
import http.cookiejar
import json
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


def port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return "127.0.0.1:" + str(sock.getsockname()[1])


def wait(label, fn):
    start = time.monotonic()
    while time.monotonic() - start < 20:
        try:
            value = fn()
            if value:
                print(label, round(time.monotonic() - start, 3), "s", flush=True)
                return value
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(.15)
    raise RuntimeError(label + " timed out")


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


class Panel:
    def __init__(self):
        self.addr = port()
        self.client = urllib.request.build_opener(urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(self, path, body=None, method=None, expected=200):
        req = urllib.request.Request("http://" + self.addr + "/lab/api/v1/" + path,
            data=None if body is None else json.dumps(body).encode(),
            headers={"Content-Type":"application/json"}, method=method)
        try:
            resp = self.client.open(req, timeout=4)
        except urllib.error.HTTPError as err:
            resp = err
        with resp:
            if resp.status != expected:
                raise AssertionError(f"{req.method if method else req.get_method()} {path}: HTTP {resp.status}, expected {expected}")
            return json.load(resp)

    def live(self):
        return next((p for p in self.call("status").get("profiles", []) if p["name"] == "lab"), {})


def run(binary, tmp, stack):
    env = {k:v for k,v in os.environ.items() if not k.startswith("RAAH_DARO_")}
    def launch(label, *args, token=None, usage=None):
        output = stack.enter_context((tmp / label).open("wb"))
        child = subprocess.Popen([binary,*map(str,args)], cwd=tmp,
            env=dict(env, RAAH_DARO_PANEL_TOKEN=token or "", **(usage or {})), stdin=subprocess.DEVNULL,
            stdout=output, stderr=subprocess.STDOUT)
        stack.callback(stop, child)
        return child

    a,b = tmp/"a",tmp/"b"
    for node,role in [(a,"primary"),(b,"secondary")]:
        assert launch(role,"init","--role",role,"--dir",node).wait(10)==0
    addr = port()
    pairing = launch("pair","pair","listen","--dir",a,"--bind",addr,"--public",addr)
    match = wait("pair ready",lambda:re.search(r"RD1-[A-Z2-7]+",(tmp/"pair").read_text(errors="replace")))
    assert launch("join","pair","join","--dir",b,match[0]).wait(12)==0
    assert pairing.wait(12)==0
    endpoint = port()
    panels = [Panel(),Panel()]
    share_key=secrets.token_hex(32)
    for node,peer,direction in [(a,b,"reverse"),(b,a,"direct")]:
        peer_id=json.loads((peer/"node.json").read_text())["node_id"]
        profile={"name":"lab","direction":direction,"peer_id":peer_id,"endpoint":endpoint,"preset":"balance"}
        (node/"tunnels.yaml").write_text(json.dumps({"version":1,"tunnels":[profile]}))
        daemon=launch("daemon-"+node.name,"daemon","--dir",node,"--status-interval","0")
        wait("daemon "+node.name,lambda:(node/"raah-daro.sock").exists() or daemon.poll() is not None)
        assert daemon.poll() is None, "daemon exited"
        panel=panels[int(node==b)]
        usage = dict(RAAH_DARO_USAGE_LOCAL_PROFILE="lab",RAAH_DARO_USAGE_PEER_KEY=share_key,
                     RAAH_DARO_USAGE_PEER_URL="http://"+panels[1].addr+"/lab/") if node==a else dict(
                     RAAH_DARO_USAGE_SHARE_PROFILE="lab",RAAH_DARO_USAGE_SHARE_KEY=share_key)
        token=secrets.token_hex(32)
        launch("panel-"+node.name,"panel","--dir",node,"--listen",panel.addr,"--base-path","/lab/",
               "--tls-mode","off","--enable-controls",token=token,usage=usage)
        wait("panel "+node.name,lambda:panel.call("auth/status"))
        panel.call("status",expected=401)
        assert panel.call("auth/login",{"token":token})["authenticated"]
        assert panel.call("capabilities")["controls_enabled"]
        panel.call("usage/peer?name=unknown",expected=502)

    left,right=panels
    for p in panels:
        wait("paired profile up",lambda:p.live().get("state")=="UP")
        for api in ("doctor?mask=true","events","logs","tunnels","auth/sessions"):
            p.call(api)
    assert left.call("status")["node_id"]!=right.call("status")["node_id"]
    other=(b/"tunnels.yaml").read_bytes()
    rev=left.call("tunnels")["revision"]
    patch={"revision":rev,"quota_gb":5}
    assert left.call("tunnels/lab?dry_run=true",patch,"PATCH")["dry_run"]
    assert left.call("tunnels")["revision"]==rev
    left.call("tunnels/lab",patch,"PATCH")
    left.call("tunnels/lab",patch,"PATCH",409)
    wait("quota hot reload",lambda:left.live().get("quota_gb")==5)
    assert right.live().get("quota_gb",0)==0
    for enabled in (False,True):
        left.call("tunnels/lab",{"enabled":enabled,"revision":left.call("tunnels")["revision"]},"PATCH")
        target="UP" if enabled else "OFF"
        wait("profile "+target,lambda:left.live().get("state")==target)
    wait("peer reconnected",lambda:right.live().get("state")=="UP")
    def transition_recorded():
        samples = left.call("usage?name=lab")["samples"] or []
        states = [s["state"] for s in samples]
        return "OFF" in states and states[-1] == "UP"
    wait("persisted profile transitions", transition_recorded)
    assert left.call("usage?name=lab")["peer_available"]
    feed=left.call("usage/peer?name=lab")
    assert set(feed)=={"samples","version","observed_at"} and feed["samples"]
    assert all(s["state"]!="OFF" for s in feed["samples"])
    assert all(s["state"]!="OFF" for s in right.call("usage?name=lab")["samples"])
    draft={"name":"spare","direction":"reverse","endpoint":port(),"enabled":False}
    assert left.call("tunnels?dry_run=true",draft)["dry_run"]
    left.call("tunnels",draft)
    assert len(left.call("tunnels")["tunnels"])==2
    left.call("tunnels/spare",method="DELETE")
    assert len(left.call("tunnels")["tunnels"])==1
    assert (b/"tunnels.yaml").read_bytes()==other
    left.call("auth/logout",{})
    left.call("status",expected=401)
    assert right.call("status")["daemon_running"]
    print("PASS paired panels: isolation, dry run, conflict, reload, reconnect, CRUD, logout")


if __name__=="__main__":
    with tempfile.TemporaryDirectory(prefix="rd-") as directory, contextlib.ExitStack() as stack:
        run(Path(sys.argv[1]).resolve(), Path(directory), stack)
