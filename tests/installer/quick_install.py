"""Exercise the shipped installer with a real daemon and isolated systemd/GitHub substitutes."""
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import subprocess as sp
import sys
import tempfile
from unittest.mock import patch

dist = Path(sys.argv[1]).resolve()
script = (dist / "quick-install.sh").read_text()
sp.run(["bash", "-n", dist / "quick-install.sh"], check=True)
sp.run(["bash", dist / "quick-install.sh", "--help"], check=True, stdout=sp.DEVNULL)
rd = {"__name__": "isolated_test"}
exec(compile(script.split("<<'RD_PY'\n", 1)[1].rsplit("\nRD_PY", 1)[0], "quick-install.sh", "exec"), rd)
assert rd["UNIT_TEXT"] == Path("deploy/raah-daro.service").read_text()
for arch, machine in [("amd64", 62), ("arm64", 183)]:
    path = dist / ("raah-daro-linux-" + arch)
    with path.open("rb") as f:
        header = f.read(20)
    assert header[:4] == b"\x7fELF" and int.from_bytes(header[18:], "little") == machine
    assert b"INTERP" not in sp.check_output(["readelf", "-l", path])
    assert b"NEEDED" not in sp.check_output(["readelf", "-d", path])
print("INSTALLER static ELF amd64 + arm64 verified", flush=True)
name = "raah-daro-linux-" + {"aarch64": "arm64", "x86_64": "amd64"}[platform.machine()]
src = dist / name
sums = (dist / "SHA256SUMS").read_bytes()
digest = hashlib.sha256(src.read_bytes()).hexdigest()
assert rd["checksum"](sums.decode(), name) == digest
real_run = sp.run
child = None
starts = 0


def stop():
    global child
    if child is not None:
        if child.poll() is None:
            child.terminate()
        child.wait(timeout=10)
        child = None


def run(args, **kw):
    global child, starts
    if args[0] != "systemctl":
        assert args[0] == binary, args
        return real_run(args, **kw)
    if args[1] == "restart":
        stop()
        starts += 1
        child = sp.Popen([binary, "daemon", "--dir", data], stdout=sp.DEVNULL, stderr=sp.DEVNULL)
    elif args[1] == "is-active":
        if child is None or child.poll() is not None:
            raise sp.CalledProcessError(3, args)
    else:
        assert args[1] == "daemon-reload", args


def output(args, **kw):
    if args[0] == "systemctl":
        return str(child.pid).encode()
    return real_run(args, check=True, stdout=sp.PIPE, **kw).stdout


def execute(*args, fail=None):
    with patch.object(sys, "argv", ["installer", *map(str, args)]), patch.object(os, "geteuid", return_value=0):
        try:
            rd["main"]()
        except RuntimeError as e:
            if not fail or fail not in str(e):
                raise
        else:
            assert not fail, fail
    assert not list(root.glob(".rd-install-*"))


def fetch(path, asset=False):
    calls.append(path)
    if not asset:
        assets = [{"name": n, "id": i} for i, n in enumerate(["SHA256SUMS", name, "install.sh"])]
        return io.BytesIO(json.dumps({"assets": assets, "tag_name": tag}).encode())
    return {"/0": lambda: io.BytesIO(sums), "/1": lambda: src.open("rb"), "/2": lambda: io.BytesIO(installer)}[path[-2:]]()


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    binary, data = root / "raah-daro", root / "data"
    data.mkdir()
    rd.update(panel_active=lambda:False, BIN=binary, PREV=root / "raah-daro.prev", LINK=root / "rd", DATA=data,
              UNIT=root / "daemon.service", ENV=root / "etc/daemon.env", setup=lambda: None,
              fetch=fetch, TOKEN="synthetic")
    req = rd["urllib"].request.Request("https://api.github.com/test")
    req.add_unredirected_header("Authorization", "Bearer synthetic")
    target = rd["Redirect"]().redirect_request(req, None, 302, "", {}, "https://example.org/object")
    assert not target.has_header("Authorization")
    calls = []
    tag = Path("VERSION").read_text().strip()
    installer = (dist / "install.sh").read_bytes()
    assert installer == Path("install.sh").read_bytes()
    args = ("wizard", "--repo", "owner/project", "--tag", tag)
    execute(*args, fail="Existing installation")
    assert not calls
    data.rmdir()
    launched = []

    def launch(argv, **kw):
        if argv[0] != "/bin/bash":
            return real_run(argv, **kw)
        assert Path(argv[1]).read_bytes() == installer
        assert argv[2] == "--bin" and Path(argv[3]).read_bytes() == src.read_bytes()
        assert kw["stdin"].read() == "terminal"
        launched.append(True)

    with patch.dict(rd, {"open": lambda *a: io.StringIO("terminal")}), patch.object(sp, "run", launch):
        execute(*args)
        installer += b"# tampered"
        execute(*args, fail="Installer SHA256 mismatch")
        assert launched == [True] and not binary.exists()
    print("INSTALLER wizard verified downloads, terminal, existing node and tamper refusal", flush=True)
    calls.clear()
    data.mkdir()
    try:
        with patch.object(sp, "run", run), patch.object(sp, "check_output", output):
            with patch.object(rd["shutil"],"disk_usage",return_value=type("Usage",(),{"free":4096})()):
                execute("--offline",src,fail="Insufficient space")
            assert not binary.exists()
            print("INSTALLER low disk blocks changes", flush=True)
            execute("--offline", src, "--sha256", "0"*64, fail="SHA256 mismatch")
            assert not binary.exists()
            execute("--offline", src)
            assert not calls and rd["LINK"].resolve() == binary
            assert rd["UNIT"].read_text() == rd["UNIT_TEXT"]
            print("INSTALLER offline install, alias and checksum rejection passed", flush=True)
            rd["ENV"].write_text("# preserve\n")
            real_run([binary, "init", "--dir", data, "--role", "primary"], check=True, stdout=sp.DEVNULL)
            (data / "tunnels.yaml").write_text("version: 1\ntunnels: []\n")
            rd["restart"](rd["version"](binary))
            execute("update", "--offline",src, fail="Specify --probe-port")
            execute("update", "--offline",src, "--probe-port","18091","--health-timeout","2",fail="Existing daemon")
            assert starts==1 and not rd["PREV"].exists()
            print("INSTALLER refused missing or dead probe before swap",flush=True)
            execute("update", "--local-only", "--repo", "owner/project")
            assert calls == ["owner/project/releases/latest", "owner/project/releases/assets/0",
                             "owner/project/releases/assets/1"]
            assert starts == 2 and rd["ENV"].read_text() == "# preserve\n"
            print("INSTALLER mock private API, real daemon update and live health passed", flush=True)
            bad = root / "bad"
            bad.write_text('#!/bin/sh\nif [ "$1" = version ]; then echo \'{"version":"broken"}\'; else exit 1; fi\n')
            old = binary.stat().st_ino
            execute("update", "--local-only", "--offline", bad, "--sha256", hashlib.sha256(bad.read_bytes()).hexdigest(),
                    fail="live status")
            assert starts == 4 and binary.stat().st_ino == old and rd["PREV"].samefile(binary)
            assert rd["healthy"](rd["version"](binary)) and rd["ENV"].read_text() == "# preserve\n"
            print("INSTALLER failed candidate, automatic rollback, restart and live recovery passed", flush=True)
    finally:
        stop()
