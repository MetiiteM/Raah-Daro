"""Run in an isolated Linux network namespace. Requires a trusted v0.9.12 binary."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess as sp
import sys
import tempfile
import threading
import time
from unittest.mock import patch

old, dist = map(lambda arg: Path(arg).resolve(), sys.argv[1:3])
new = dist / 'raah-daro-linux-amd64'
before, after = os.environ.get('BASELINE','v0.9.12'), os.environ.get('CANDIDATE','v1.0.0-rc.2')
short=os.environ.get('SHORT')=='1'
script = (dist / 'quick-install.sh').read_text()
rd = {'__name__': 'rc_test'}
exec(compile(script.split("<<'RD_PY'\n", 1)[1].rsplit("\nRD_PY", 1)[0], 'quick-install.sh', 'exec'), rd)
assert rd['version'](old) == before and rd['version'](new) == after
real_run = sp.run
clock = time.monotonic
host = '127.0.0.1'
addr = host + ':19091'


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def log(*args):
    print('RC-AUDIT', *args, flush=True)


def service(c):
    with c:
        try:
            while data:=c.recv(64):
                c.sendall(data)
        except OSError:
            pass

def echo():
    while True:
        c, _ = server.accept()
        threading.Thread(target=service,args=(c,),daemon=True).start()


def live():
    c=socket.create_connection((host,19433),timeout=2)
    c.sendall(b"start")
    assert c.recv(5)==b"start"
    return c

def probe_gap(m):
    try:
        m.append(check())
    except Exception:
        m.append(None)


def check():
    end = clock() + 30
    while clock() < end:
        try:
            with socket.create_connection((host, 19433), timeout=.6) as c:
                token = os.urandom(16)
                c.sendall(token)
                if c.recv(16) == token:
                    return clock()
        except OSError:
            pass
        time.sleep(.05)
    raise RuntimeError('TCP echo not recovered within 30 seconds')


class Side:
    def __init__(self, role):
        self.root = base / role
        self.root.mkdir()
        self.data = self.root / 'node'
        self.bin = self.root / 'raah-daro'
        self.prev = self.root / 'raah-daro.prev'
        self.child = None
        self.menu=self.root/'rd-menu'
        self.menu.write_bytes(b'#!/bin/sh\nexec /usr/local/bin/raah-daro-terminal-0912 menu "$@"\n')
        self.menu.chmod(0o755)
        self.sent=False
        self.inject = False
        shutil.copy2(old, self.bin)
        node = json.loads(sp.check_output([self.bin, 'init', '--role', role, '--dir', self.data, '--json']))
        self.peer = dict(node_id=node['node_id'], fingerprint=node['fingerprint'], role=role,
                         status='paired', last_address=host)
        self.endpoint = '--listen' if role == 'primary' else '--connect'

    def stop(self):
        if self.child and self.child.poll() is None:
            self.child.terminate()
            if getattr(self,"marked",False) and not self.sent:
                self.sent=True
                def finalize():
                    time.sleep(.2)
                    try:
                        self.conn.settimeout(.6)
                        self.conn.sendall(b"finish")
                        self.finished=self.conn.recv(6)==b"finish"
                    except OSError:
                        self.finished=False
                    if short:self.conn.close()
                self.finisher=threading.Thread(target=finalize)
                self.finisher.start()
            self.child.wait(10)

    def restart(self):
        if self.child is not None and not getattr(self,"marked",False):
            self.marked=True
            self.t0=clock()
            self.ts=[]
        self.stop()
        if getattr(self,"marked",False) and not getattr(self,"started",False):
            self.started=True
            self.th=threading.Thread(target=probe_gap,args=(self.ts,))
            self.th.start()
        args = [self.bin, 'daemon', '--dir', self.data, self.endpoint, addr]
        if self.inject:
            assert digest(self.bin) == digest(new)
            self.inject = False
            args.append('--invalid-lab-flag')
        self.child = sp.Popen(args, stdout=sp.DEVNULL, stderr=sp.DEVNULL)

    def control(self, *args):
        if args == ('restart',):
            self.restart()
            return
        assert args == ('is-active', '--quiet')
        if self.child.poll() is not None:
            raise sp.CalledProcessError(3, 'test-service')

    def output(self, args, **kwargs):
        if args[0] == 'systemctl':
            return str(self.child.pid).encode()
        return real_run(args, check=True, stdout=sp.PIPE, **kwargs).stdout

    def change(self, source, fail=False):
        check()
        self.conn=conn=live()
        self.sent=False
        self.started=self.marked=False
        if os.getenv('RESTART_ONLY') == '1':
            self.restart()
        else:
            pre = digest(self.bin)
            wanted = digest(source)
            self.inject = fail
            rd.update(panel_active=lambda:False, BIN=self.bin, PREV=self.prev, LINK=self.root/'rd', DATA=self.data, ctl=self.control)
            args = ['installer', 'update', '--offline', str(source), '--sha256', wanted]
            if after.endswith('.2'):
                if source==self.prev:args=['installer','rollback','--sha256',wanted]
                args.extend(['--probe-port','19433'])
            with patch.object(os, 'geteuid', return_value=0), patch.object(sys, 'argv', args), \
                    patch.object(sp, 'check_output', self.output):
                try:
                    rd['main']()
                except RuntimeError as e:
                    assert "Rollback incomplete" not in str(e), str(e)
                    if not fail or 'live status' not in str(e):
                        raise
                else:
                    assert not fail
            if after.endswith('.2'):
                if fail or source==self.prev:
                    assert self.menu.read_bytes()==rd["LEGACY"]
                else:assert self.menu.is_symlink() and self.menu.resolve()==self.bin
        self.finisher.join(2)
        self.th.join(32)
        assert len(self.ts)==1 and self.ts[0]
        try:
            conn.sendall(b"resume")
            survived=conn.recv(6)==b"resume"
        except OSError:
            survived=False
        conn.close()
        log("GAP", self.root.name,rd["version"](self.bin),"auto" if fail else "normal",
            "to_echo_ms",round((self.ts[0]-self.t0)*1000,1),"old_socket",survived,"at_200ms",self.finished,"short",short)
        if os.getenv("RESTART_ONLY") == "1":
            assert not survived and self.finished == after.endswith("rc.2")
            return
        assert not self.inject and digest(self.prev) == pre
        assert digest(self.bin) == (pre if fail else wanted)
        assert not list(self.root.glob('.rd-install-*'))


def verify(label, left, right):
    for side, version in zip((a,b),(left,right)):
        status = json.loads(sp.check_output([side.bin, 'status', '--dir', side.data, '--json']))
        assert status['daemon_running'] and status['version'] == version
        assert status['node_id'] == side.peer['node_id']
        assert digest(Path('/proc')/str(side.child.pid)/'exe') == digest(side.bin)
    for _ in range(10):
        check()
    assert all(digest(f) == h for f,h in protected.items())
    log(label, left, right, 'TCP=10/10 identity+mapping=unchanged')


with tempfile.TemporaryDirectory() as t, socket.socket() as server:
    base = Path(t)
    server.bind((host, 19434))
    server.listen()
    threading.Thread(target=echo, daemon=True).start()
    a,b = Side('primary'),Side('secondary')
    for side,other in [(a,b),(b,a)]:
        (side.data/'peers.json').write_text(json.dumps([other.peer]))
    sp.check_call([a.bin,'map','add','--dir',a.data,'--listen',host+':19433','--target',host+':19434'],
                  stdout=sp.DEVNULL)
    protected = {f:digest(f) for s in (a,b) for f in s.data.iterdir()
                 if f.name in ('node.json','key.pem','cert.pem','mappings.json')}
    assert any('mapping' in f.name for f in protected), list(protected)
    try:
        a.restart()
        b.restart()
        check()
        verify('baseline',before,before)
        b.change(new)
        verify('dialer-up',before,after)
        a.change(new)
        verify('both-up',after,after)
        if os.getenv('RESTART_ONLY') == '1':
            assert before == after and digest(old) == digest(new)
            sys.exit(0)
        b.change(b.prev)
        verify('dialer-back',after,before)
        a.change(a.prev)
        verify('both-back',before,before)
        if not short:
            b.change(new,fail=True)
            verify('auto-back',before,before)
        log('original SHA256 restored',digest(old))
    finally:
        a.stop()
        b.stop()
