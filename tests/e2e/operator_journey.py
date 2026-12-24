"""Run only on disposable Linux with loopback as the sole network interface."""
from contextlib import ExitStack
import os
from pathlib import Path
import secrets
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
from playwright.sync_api import sync_playwright
from daemon_soak import Echo
from panel_pair import Panel, port, stop, wait


def notice(message):
    print("::notice::" + message, flush=True)


def run(rd, root, stack):
    assert os.listdir("/sys/class/net") == ["lo"] or socket.if_nameindex() == [(1, "lo")]
    env = {k: v for k, v in os.environ.items() if not k.startswith("RAAH_DARO_")}
    start = time.monotonic()
    pages, panels = [], []
    def launch(*args, token=""):
        proc = subprocess.Popen([rd, *map(str, args)], cwd=root, stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=dict(env, RAAH_DARO_PANEL_TOKEN=token))
        stack.callback(stop, proc)
        return proc

    pw = stack.enter_context(sync_playwright())
    browser = pw.chromium.launch(channel="chrome", args=["--disable-background-networking"])
    stack.callback(browser.close)
    for role, language in [("primary","en"),("secondary","fa")]:
        node = root / role
        assert launch("init","--dir",node,"--role",role).wait(15)==0
        daemon = launch("daemon","--dir",node,"--status-interval","0")
        wait(role, lambda: (node/"raah-daro.sock").exists() or daemon.poll() is not None)
        assert daemon.poll() is None
        panel, token = Panel(), secrets.token_hex(32)
        launch("panel","--dir",node,"--listen",panel.addr,"--base-path","/lab/",
               "--tls-mode","off","--enable-controls", token=token)
        wait("panel", lambda: panel.call("auth/status"))
        panel.call("resources", expected=401)
        panel.call("auth/login", {"token":token})
        page = browser.new_page(viewport={"width":1366 if role=="primary" else 390,"height":900})
        page.on("response", lambda response: notice("HTTP "+str(response.status)+" "+response.url.split("?")[0].split("/lab/")[-1][:70]) if response.status >= 400 and "/lab/api/" in response.url else None)
        page.on("pageerror",lambda _:notice("Browser script error"))
        page.set_default_timeout(12000)
        page.add_init_script(f"localStorage.setItem('rd_lang','{language}')")
        page.goto("http://"+panel.addr+"/lab/")
        page.fill("#login-pass[name=token]",token)
        page.click("#login-btn")
        page.wait_for_selector("#resources .meter")
        assert page.locator("html").get_attribute("dir")==("ltr" if language=="en" else "rtl")
        assert not panel.call("tunnels").get("tunnels")
        panels.append(panel)
        pages.append(page)
        notice(role+" panel sign-in "+language)
    a,b = pages
    left,right = panels
    def commit(p):
        p.locator("#modal-foot button").last.click()
        p.wait_for_selector("#modal-body .diff-row:visible")
        p.locator("#modal-foot button").last.click()
    a.click("#qa-new-tunnel")
    a.locator(".choice").first.click()
    a.locator("#modal-body input").first.fill("lab")
    a.locator("#modal-body input[type=number]").first.fill(port().split(":")[1])
    commit(a)
    a.wait_for_selector("#modal-body p")
    a.locator("#modal-foot button").last.click()
    link = a.locator("#modal-body .code-box").first.inner_text()
    assert link.startswith("rd://")
    notice("Saved and exported first profile")
    b.click("#qa-import")
    b.fill("#modal-body textarea",link)
    b.locator("#modal-foot button").last.click()
    b.wait_for_selector("#modal-body .code-box",timeout=30000)
    b.wait_for_selector(".link-status.linked",timeout=30000)
    a.wait_for_selector(".link-status.linked",timeout=30000)
    wait("both up",lambda: all(n.live().get("state")=="UP" for n in panels))
    notice("Both daemons UP after browser pairing")
    server=stack.enter_context(socketserver.ThreadingTCPServer(("127.0.0.1",0),Echo))
    threading.Thread(target=server.serve_forever,daemon=True).start()
    stack.callback(server.shutdown)
    addr=port()
    b.click(".link-status button")
    b.wait_for_selector("#map-listen")
    b.fill("#map-listen",addr)
    b.fill("#map-target","127.0.0.1:"+str(server.server_address[1]))
    commit(b)
    b.wait_for_selector("#modal-backdrop",state="hidden")
    def connect():
        return socket.create_connection(("127.0.0.1",int(addr.split(":")[1])),timeout=2)
    def exchange(s):
        payload=secrets.token_bytes(2048)
        s.sendall(payload)
        assert s.recv(len(payload),socket.MSG_WAITALL)==payload
    def probe():
        with connect() as s:
            exchange(s)
        return True
    wait("initial echo",probe)
    notice(f"First reply after {time.monotonic()-start:.2f}s including browser startup and setup")
    with connect() as stream:
        for _ in range(20):
            exchange(stream)
            probe()
    b.click("[data-view=tunnels]:visible")
    def edit_ports():
        b.click("#btn-refresh-tunnels")
        b.locator(".tc-actions button").nth(1).click()
        b.click("#modal-body details:has(#map-listen) summary")
    def saved(count):
        b.wait_for_selector("#modal-backdrop",state="hidden")
        wait("saved mappings",lambda:len(right.call("tunnels")["tunnels"][0].get("mappings",[]))==count)
    extra=[port(),port()]
    target_addr="127.0.0.1:"+str(server.server_address[1])
    edit_ports()
    batch=b.locator(".ports textarea")
    batch.fill(addr+"="+target_addr)
    b.locator("#modal-foot button").last.click()
    b.wait_for_selector(".ports .form-err:visible")
    batch.fill("\n".join(x+"="+target_addr for x in extra))
    with connect() as retained:
        exchange(retained)
        commit(b)
        saved(3)
        b.wait_for_function("document.querySelector('.tc-actions') !== null")
        time.sleep(2)
        exchange(retained)
    edit_ports()
    b.locator(".mapping-row input").nth(3).fill("127.0.0.1:81")
    b.locator(".mapping-row button").nth(2).click()
    commit(b)
    saved(2)
    assert any(m["Target"]=="127.0.0.1:81" for m in right.call("tunnels")["tunnels"][0]["mappings"])
    wait("profile restored",probe)
    notice("Duplicate blocked, bulk append preserved stream, target edit and removal verified")
    for target in ["OFF","UP"]:
        b.locator(".tc-actions button").nth(2).click()
        wait(target,lambda:right.live().get("state")==target)
        b.click("#btn-refresh-tunnels")
        b.wait_for_selector('article[data-status="'+target.lower()+'"]')
    wait("recovery",probe)
    for panel in panels:
        sample=panel.call("resources")
        assert all(0<=sample[k]<=100 for k in ["cpu_pct","disk_pct","ram_pct"])
    notice("20 persistent + 20 fresh echoes, stop/start, recovery and Linux resources passed")


if __name__=="__main__":
    try:
        with tempfile.TemporaryDirectory() as temp, ExitStack() as stack:
            run(str(Path(sys.argv[1]).absolute()),Path(temp),stack)
    except Exception as exc:
        import traceback
        lines=[str(frame.lineno) for frame in traceback.extract_tb(exc.__traceback__) if frame.filename==__file__]
        print("::error::"+type(exc).__name__+" in journey lines "+",".join(lines))
        sys.exit(1)
