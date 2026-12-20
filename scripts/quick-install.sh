#!/usr/bin/env bash
set -eu
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
exec python3 -I - "$@" <<'RD_PY'
import argparse
import fcntl
import hashlib
import json
import os
import platform
import pwd
import grp
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

BIN = Path("/usr/local/bin/raah-daro")
PREV = BIN.with_suffix(".prev")
LINK = BIN.with_name("rd")
DATA = Path("/var/lib/raah-daro")
ENV = Path("/etc/raah-daro/daemon.env")
UNIT = Path("/etc/systemd/system/raah-daro.service")
SERVICE = UNIT.name
UNIT_TEXT = """[Unit]
Description=Raah-Daro Resilient Tunnel Daemon
Documentation=https://github.com/raah-daro
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=simple
User=raah-daro
Group=raah-daro
WorkingDirectory=/var/lib/raah-daro
StateDirectory=raah-daro
StateDirectoryMode=0700

# Set RAAH_DARO_ARGS in /etc/raah-daro/daemon.env (no default session port)
Environment=GOMEMLIMIT=200MiB
EnvironmentFile=-/etc/raah-daro/daemon.env
ExecStart=/usr/local/bin/raah-daro daemon --dir /var/lib/raah-daro $RAAH_DARO_ARGS

Restart=on-failure
RestartSec=3s
TimeoutStopSec=15s

# Resource Limits
MemoryMax=256M
MemoryHigh=192M
CPUQuota=150%
TasksMax=256
LimitNOFILE=65536

# Security Hardening (non-root, strict read-only rootfs except StateDirectory)
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/raah-daro
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0077

StandardOutput=journal
StandardError=journal
SyslogIdentifier=raah-daro

[Install]
WantedBy=multi-user.target
"""
TOKEN = os.environ.pop("GH_TOKEN", "")


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


class Redirect(urllib.request.HTTPRedirectHandler):
    # A signed download URL needs no GitHub credentials.
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        require(newurl.startswith("https://"), "Rejected insecure redirect")
        return urllib.request.Request(newurl, headers={"Accept": "application/octet-stream"})


def fetch(path, asset=False):
    req = urllib.request.Request("https://api.github.com/repos/" + path)
    req.add_unredirected_header("Authorization", "Bearer " + TOKEN)
    req.add_header("Accept", "application/octet-stream" if asset else "application/vnd.github+json")
    try:
        return urllib.request.build_opener(Redirect()).open(req, timeout=45)
    except OSError as exc:
        raise RuntimeError("GitHub download failed (check repository, release and Contents read access)") from exc


def limited(stream):
    raw = stream.read(2**20 + 1)
    require(len(raw) <= 2**20, "Oversized metadata")
    return raw.decode("utf-8")


def download(repo, tag, name, dest):
    require(re.fullmatch(r"[A-Za-z0-9_-][\w.-]*/[A-Za-z0-9_-][\w.-]*", repo or ""), "Use --repo OWNER/REPO")
    require(TOKEN and not any(c.isspace() for c in TOKEN), "Set GH_TOKEN")
    require(re.fullmatch(r"[\w.-]+", tag) and tag not in (".", ".."), "Invalid tag")
    suffix = "latest" if tag == "latest" else "tags/" + tag
    with fetch(repo + "/releases/" + suffix) as response:
        release = json.loads(limited(response))
    require(not release.get("draft") and (tag == "latest" or release.get("tag_name") == tag), "Wrong release")

    def asset(filename):
        ids = [a["id"] for a in release["assets"] if a["name"] == filename]
        require(len(ids) == 1 and type(ids[0]) is int, "Missing or duplicate " + filename)
        return fetch(repo + "/releases/assets/" + str(ids[0]), True)

    with asset("SHA256SUMS") as response:
        sums = limited(response)
    with asset(name) as response, dest.open("xb") as out:
        total = 0
        while True:
            block = response.read(1024 * 1024)
            if not block:
                break
            total += len(block)
            require(total <= MAX_BINARY, "Release asset too large")
            out.write(block)
    return sums


def checksum(sums, name):
    hits = [x.split()[0] for x in sums.splitlines()
            if len(x.split()) == 2 and x.split()[1].lstrip("*") == name]
    require(len(hits) == 1 and re.fullmatch("[0-9a-fA-F]{64}", hits[0]), "Missing or ambiguous checksum for " + name)
    return hits[0].lower()


def version(path):
    v = json.loads(subprocess.check_output([path, "version", "--json"], timeout=8))["version"]
    require(isinstance(v, str) and v, "Invalid version")
    return v


def candidate(opts, path):
    arch = {"x86_64": "amd64", "aarch64": "arm64", "arm64": "arm64"}.get(platform.machine())
    require(arch, "Unsupported Linux CPU")
    name = "raah-daro-linux-" + arch
    if opts.offline:
        src = Path(opts.offline)
        require(src.is_file() and 0 < src.stat().st_size <= MAX_BINARY, "Missing or oversized offline binary")
        sums = "" if opts.sha256 else src.with_name("SHA256SUMS").read_text()
        shutil.copyfile(src, path)
    else:
        sums = download(opts.repo, opts.tag, name, path)
    expected = opts.sha256.lower() if opts.offline and opts.sha256 else checksum(sums, name)
    if opts.sha256:
        require(opts.sha256.lower() == expected, "Pinned digest differs")
    digest = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1048576), b""):
            digest.update(block)
    require(digest.hexdigest() == expected, "SHA256 mismatch")
    path.chmod(0o755)
    new = version(path)
    if not opts.offline and opts.tag != "latest":
        require(new == opts.tag, "Binary version differs from requested tag")
    return new


def ctl(*args):
    subprocess.run(["systemctl", *args, SERVICE], check=True, timeout=2 if args[0]=="is-active" else 45)


def setup():
    try:
        grp.getgrnam("raah-daro")
    except KeyError:
        subprocess.run(["groupadd", "--system", "raah-daro"], check=True)
    try:
        pwd.getpwnam("raah-daro")
    except KeyError:
        subprocess.run(["useradd", "--system", "--gid", "raah-daro", "--home-dir", DATA,
                        "--no-create-home", "--shell", "/usr/sbin/nologin", "raah-daro"], check=True)
    account = pwd.getpwnam("raah-daro")
    require(account.pw_uid != 0, "Service account must not be root")
    if not DATA.exists():
        DATA.mkdir(mode=0o700)
        os.chown(DATA, account.pw_uid, grp.getgrnam("raah-daro").gr_gid)
    require(DATA.is_dir() and not DATA.is_symlink() and DATA.stat().st_uid == account.pw_uid,
            "Check existing service directory ownership")


def fresh_files():
    ENV.parent.mkdir(mode=0o750, parents=True, exist_ok=True)
    for path, text, mode in [(ENV, "RAAH_DARO_ARGS=\n", 0o600), (UNIT, UNIT_TEXT, 0o644)]:
        require(not path.is_symlink(), "Unexpected symlink " + str(path))
        if not path.exists():
            with path.open("x") as f:
                f.write(text)
            path.chmod(mode)
    subprocess.run(["systemctl", "daemon-reload"], check=True)


MAX_BINARY = 64 * 1024**2
PANEL = "raah-daro-panel.service"
LEGACY = b'#!/bin/sh\nexec /usr/local/bin/raah-daro-terminal-0912 menu "$@"\n'


def capacity(path, needed):
    free = shutil.disk_usage(path).free
    reserve = 64 * 1024**2
    stat = os.statvfs(path)
    require(free >= reserve + needed and (not stat.f_files or stat.f_favail >= 16),
            f"Insufficient space or inodes on {path}: free={free}, required={reserve+needed}")


def echo(port):
    # Explicit, operator-owned loopback echo mapping only. Never guess a user protocol.
    nonce = os.urandom(16)
    with socket.create_connection(("127.0.0.1", port), timeout=.45) as c:
        c.sendall(nonce)
        reply = b""
        end = time.monotonic() + .45
        while len(reply) < len(nonce):
            c.settimeout(max(.001, end - time.monotonic()))
            part = c.recv(len(nonce) - len(reply))
            if not part or time.monotonic() >= end:
                return False
            reply += part
        return reply == nonce


def healthy(ver, ports=(), timeout=4):
    last = None
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        try:
            ctl("is-active", "--quiet")
            pid = subprocess.check_output(["systemctl", "show", "-p", "MainPID", "--value", SERVICE],
                                          timeout=2).strip()
            data = json.loads(subprocess.check_output([BIN, "status", "--dir", DATA, "--json"],
                                                       stderr=subprocess.DEVNULL, timeout=2))
            good = (pid.isdigit() and int(pid) and data.get("daemon_running") is True
                    and data.get("version") == ver and all(echo(port) for port in ports))
            if good and pid == last and time.monotonic() < end:
                return True
            last = pid if good else None
        except (OSError, ValueError, subprocess.SubprocessError):
            last = None
        time.sleep(.15)
    return False


def restart(ver, ports=(), timeout=4):
    ctl("restart")
    require(healthy(ver, ports, timeout), "Daemon failed live status or forwarding check")


def panel_active():
    result = subprocess.run(["systemctl", "show", "-p", "ActiveState", "--value", PANEL],
                            stdout=subprocess.PIPE, timeout=4)
    state = result.stdout.strip()
    require(result.returncode == 0 or (result.returncode == 4 and state == b"inactive"), "Cannot determine panel state")
    require(state in (b"active", b"inactive", b"failed"), "Panel is transitioning")
    if state == b"active":
        require(panel_matches(), "Standalone panel does not use this executable")
        return True
    return False


def panel_matches():
    pid = int(subprocess.check_output(["systemctl", "show", "-p", "MainPID", "--value", PANEL], timeout=3))
    return pid > 1 and BIN.samefile("/proc/%d/exe" % pid)


def restart_panel():
    subprocess.run(["systemctl", "restart", PANEL], check=True, timeout=45)
    for _ in range(2):
        time.sleep(.35)
        subprocess.run(["systemctl", "is-active", "--quiet", PANEL], check=True, timeout=3)
        require(panel_matches(), "Panel executable mismatch")


def backup(source, dest, tmp):
    stage = tmp / ("keep-" + dest.name)
    os.link(source, stage, follow_symlinks=False)
    os.replace(stage, dest)


def apply(opts, tmp):
    update = opts.command != "install"
    undo = opts.command == "rollback"
    menu = BIN.with_name("rd-menu")
    prior_menu = BIN.with_name("rd-menu.prev")
    require(not BIN.is_symlink() and not PREV.is_symlink(), "Unexpected executable symlink")
    require(not os.path.lexists(LINK) or (LINK.is_symlink() and LINK.resolve() == BIN), "rd already used")
    require(BIN.is_file() if update else not BIN.exists(), "Use update for existing installations, install for new ones")
    menu_present = os.path.lexists(menu)
    if menu_present:
        require((menu.is_symlink() and menu.resolve() == BIN) or
                (not menu.is_symlink() and menu.is_file() and menu.stat().st_size == len(LEGACY)
                 and menu.read_bytes() == LEGACY), "Unknown rd-menu launcher, refusing to replace it")
    if undo:
        require(opts.sha256 and not opts.offline, "rollback requires a trusted --sha256 of .prev")
        opts.offline = str(PREV)
    ports = opts.probe_port or []
    if update:
        require(bool(ports) != opts.local_only, "Specify --probe-port for a loopback echo mapping or explicitly --local-only")
        require(len(ports) <= 4 and all(1 <= n <= 65535 for n in ports), "Invalid probe ports")
        if opts.local_only:
            print("WARNING: forwarding check disabled explicitly", file=sys.stderr)
    size = Path(opts.offline).stat().st_size if opts.offline else MAX_BINARY
    capacity(BIN.parent, size + 1048576)
    if update:
        capacity(DATA, 0)
    new = tmp / "candidate"
    ver = candidate(opts, new)
    capacity(BIN.parent, 0)
    if not update:
        setup()
        fresh_files()
        os.replace(new, BIN)
        if not os.path.lexists(LINK):
            LINK.symlink_to(BIN.name)
        print("Installed", ver, "Run rd to configure the node before enabling the service.")
        return
    old = version(BIN)
    require(healthy(old, ports, opts.health_timeout), "Existing daemon or forwarding unhealthy; no changes made")
    panel = panel_active()
    link_present = os.path.lexists(LINK)
    backup(BIN, PREV, tmp)
    if menu_present:
        if undo and prior_menu.exists() and not prior_menu.is_symlink():
            require(prior_menu.stat().st_size == len(LEGACY) and prior_menu.read_bytes() == LEGACY,
                    "Unknown previous launcher")
            backup(prior_menu, tmp / "restore-menu", tmp)
        backup(menu, tmp / "old-menu", tmp)
        backup(menu, prior_menu, tmp)
    panel_attempted = False
    try:
        os.replace(new, BIN)
        restart(ver, ports, opts.health_timeout)
        if panel:
            panel_attempted = True
            restart_panel()
        if not link_present:
            LINK.symlink_to(BIN.name)
        if menu_present:
            staged = tmp / "restore-menu"
            if not staged.exists():
                staged.symlink_to(BIN.name)
            os.replace(staged, menu)
        require(version(LINK) == ver, "Terminal version mismatch")
        if menu_present and menu.is_symlink():
            require(menu.resolve() == BIN, "Terminal launcher mismatch")
        require(healthy(ver, ports, opts.health_timeout), "Post-update verification failed")
    except BaseException:
        print("Update failed. Restoring previous executable.", file=sys.stderr)
        backup(PREV, BIN, tmp)
        failures = []
        def restore(action, label):
            try:
                action()
            except Exception as exc:
                failures.append(label + ": " + str(exc))
        if menu_present:
            restore(lambda: os.replace(tmp / "old-menu", menu), "launcher")
        if not link_present and LINK.is_symlink():
            restore(LINK.unlink, "alias")
        # The peer may still be backing off after consecutive disconnects.
        restore(lambda: restart(old, ports, max(15, opts.health_timeout)), "daemon")
        if panel_attempted:
            restore(restart_panel, "panel")
        require(not failures, "Rollback incomplete: " + ", ".join(failures))
        print("Rollback verified", old, file=sys.stderr)
        raise
    print("Installed", ver)


def wizard(opts, tmp):
    require(not opts.offline and opts.tag != "latest", "Wizard requires an explicit release tag")
    require(not any(os.path.lexists(p) for p in (BIN, DATA, ENV, UNIT, LINK)),
            "Existing installation detected. Back up and use the update procedure.")
    binary = tmp / "raah-daro"
    script = tmp / "install.sh"
    with open("/dev/tty", "r") as tty:
        print("Downloading Raah-Daro", opts.tag, "for", platform.machine(), flush=True)
        candidate(opts, binary)
        sums = download(opts.repo, opts.tag, script.name, script)
        require(hashlib.sha256(script.read_bytes()).hexdigest() == checksum(sums, script.name),
                "Installer SHA256 mismatch")
        print("Verified binary and installer. Starting setup.", flush=True)
        subprocess.run(["/bin/bash", str(script), "--bin", str(binary)], stdin=tty, check=True)


def main():
    p = argparse.ArgumentParser(prog="quick-install.sh")
    p.add_argument("command", nargs="?", choices=["wizard", "install", "update", "rollback"], default="install")
    p.add_argument("--repo", default=os.environ.get("GH_REPO"))
    p.add_argument("--tag", default="latest")
    p.add_argument("--offline")
    p.add_argument("--sha256")
    p.add_argument("--probe-port", type=int, action="append", help="Loopback TCP mapping to a trusted peer echo service")
    p.add_argument("--health-timeout", type=int, choices=range(2, 31), default=4)
    p.add_argument("--local-only", action="store_true", help="Explicitly skip data-plane verification")
    opts = p.parse_args()
    require(sys.platform == "linux" and os.geteuid() == 0, "Run as root on Linux")
    os.umask(0o077)
    BIN.parent.mkdir(parents=True, exist_ok=True)
    lock = os.open(BIN.parent, os.O_DIRECTORY)
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        with tempfile.TemporaryDirectory(prefix=".rd-install-", dir=BIN.parent) as tmp:
            if opts.command == "wizard":
                wizard(opts, Path(tmp))
            else:
                apply(opts, Path(tmp))
    finally:
        os.close(lock)


if __name__ == "__main__":
    def interrupted(*args):
        raise InterruptedError("Installer interrupted")
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGHUP, interrupted)
    try:
        main()
    except Exception as exc:
        print("Installation failed:", str(exc).replace(TOKEN, "***") if TOKEN else str(exc), file=sys.stderr)
        sys.exit(1)
RD_PY
