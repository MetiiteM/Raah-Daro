"""Linux namespace integration: use local legacy CLI and candidate dist as arguments."""
from pathlib import Path
import secrets
import urllib.request

import os, socket, subprocess as sp, tempfile, time, threading, json, sys
from unittest.mock import patch
import upgrade_pair
from upgrade_pair import rd, real_run, old, new, host, Side, digest, check, log

bad_data = threading.Event()


def server_loop():
    while True:
        c, _ = server.accept()
        with c:
            try:
                data = c.recv(64)
                c.sendall(b'wrong' if bad_data.is_set() else data)
            except OSError:
                pass


def start_panel():
    global panel
    if panel and panel.poll() is None:
        panel.terminate()
        panel.wait(10)
    args=[a.bin,'panel','--dir',a.data,'--listen','127.0.0.1:19011','--base-path','/test/','--tls-mode','off']
    if fault=='panel' and digest(a.bin)==digest(new):
        args.append('--invalid-test-argument')
    panel=sp.Popen(args,env=dict(os.environ,RAAH_DARO_PANEL_TOKEN=token),
                   stdout=sp.DEVNULL,stderr=sp.DEVNULL)


def control(args, **kw):
    assert args[0]=='systemctl',args
    if args[1]=='show':
        return sp.CompletedProcess(args,0,stdout=b'active\n')
    assert args[-1]==rd['PANEL']
    if args[1]=='restart':
        start_panel()
    elif args[1]=='is-active':
        if panel.poll() is not None:
            raise RuntimeError('injected panel failure')
    else:
        raise AssertionError(args)


def output(args,**kw):
    if args[0]=='systemctl':
        return str(panel.pid if args[-1]==rd['PANEL'] else a.child.pid).encode()
    return real_run(args,stdout=sp.PIPE,check=True,**kw).stdout


def daemon(*args):
    a.control(*args)
    if args==('restart',):
        if fault=='data' and digest(a.bin)==digest(new):
            bad_data.set()
        else:
            bad_data.clear()


def status():
    r=urllib.request.Request('http://127.0.0.1:19011/test/api/v1/status',headers={'Authorization':'Bearer '+token})
    with urllib.request.urlopen(r,timeout=2) as f:
        return json.load(f)


def trip(which):
    global fault
    fault=which
    rollback=which=='rollback'
    args=['installer','rollback' if rollback else 'update','--probe-port','19433','--health-timeout','4',
          '--sha256',digest(old if rollback else new)]
    if not rollback:
        args.extend(['--offline',str(new)])
    with patch.object(sys,'argv',args), patch.object(os,'geteuid',return_value=0), \
         patch.object(sp,'run',control),patch.object(sp,'check_output',output):
        try:
            rd['main']()
        except RuntimeError as e:
            assert "Rollback incomplete" not in str(e), str(e)
            if which=='panel':
                assert 'injected panel' in str(e),str(e)
            elif which=='data':
                assert 'live status' in str(e),str(e)
            else:
                raise
        else:
            assert which in ('success','rollback')
    expected=new if which=='success' else old
    assert digest(a.bin)==digest(expected)
    assert digest(Path('/proc')/str(panel.pid)/'exe')==digest(expected)
    assert digest(Path('/proc')/str(a.child.pid)/'exe')==digest(expected)
    assert status()['version']==rd['version'](expected)
    assert menu.is_symlink() and menu.resolve()==a.bin if which=='success' else menu.read_bytes()==rd['LEGACY']
    if which in ('data','panel'):
        assert not alias.exists()
    check()
    log('coordinated',which,'daemon+panel+menu+echo PASS')


with tempfile.TemporaryDirectory() as tmp,socket.socket() as server:
    upgrade_pair.base=Path(tmp)
    server.bind((host,19434))
    server.listen()
    threading.Thread(target=server_loop,daemon=True).start()
    a,b=Side('primary'),Side('secondary')
    for side,other in [(a,b),(b,a)]:
        (side.data/'peers.json').write_text(json.dumps([other.peer]))
    sp.check_output([a.bin,'map','add','--dir',a.data,'--listen',host+':19433','--target',host+':19434'])
    menu=a.root/'rd-menu'
    menu.write_bytes(rd['LEGACY'])
    menu.chmod(0o755)
    alias=a.root/'rd'
    rd.update(BIN=a.bin,PREV=a.prev,LINK=alias,DATA=a.data,ctl=daemon)
    panel=None
    token=secrets.token_hex(32)
    fault=''
    try:
        a.restart()
        b.restart()
        check()
        start_panel()
        time.sleep(.8)
        assert status()['daemon_running']
        for case in ('data','panel','success','rollback'):
            # Reset the legacy dialer retry delay between independent scenarios.
            if case in ("panel", "success"):
                if os.environ.get('STABLE') == '1':
                    time.sleep(18)
                else:
                    b.restart()
                check()
            trip(case)
    finally:
        if panel and panel.poll() is None:
            panel.terminate()
            panel.wait(10)
        a.stop()
        b.stop()
