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
before, after = 'v0.9.12', 'v1.0.0-rc.2'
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


def echo():
    while True:
        c, _ = server.accept()
        with c:
            try:
                c.sendall(c.recv(64))
            except OSError:
                pass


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
        self.inject = False
        shutil.copy2(old, self.bin)
        node = json.loads(sp.check_output([self.bin, 'init', '--role', role, '--dir', self.data, '--json']))
        self.peer = dict(node_id=node['node_id'], fingerprint=node['fingerprint'], role=role,
                         status='paired', last_address=host)
        self.endpoint = '--listen' if role == 'primary' else '--connect'

    def stop(self):
        if self.child and self.child.poll() is None:
            self.child.terminate()
            self.child.wait(10)

    def restart(self):
        self.stop()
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
        pre = digest(self.bin)
        wanted = digest(source)
        self.inject = fail
        rd.update(panel_active=lambda:False, BIN=self.bin, PREV=self.prev, LINK=self.root/'rd', DATA=self.data, ctl=self.control)
        args = ['installer', 'update', '--probe-port','19433','--offline', str(source), '--sha256', wanted]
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


if __name__ == "__main__":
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
            b.change(b.prev)
            verify('dialer-back',after,before)
            a.change(a.prev)
            verify('both-back',before,before)
            b.change(new,fail=True)
            verify('auto-back',before,before)
            log('original SHA256 restored',digest(old))
        finally:
            a.stop()
            b.stop()
