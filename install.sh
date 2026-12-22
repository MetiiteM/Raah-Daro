#!/usr/bin/env bash
set -euo pipefail
umask 077

usage() {
  cat <<'HELP'
Usage: bash install.sh [install|update|rollback|enable-graceful|disable-graceful|uninstall] [options]
  install              Install on a fresh Linux system, then open the menu on a TTY
  apply rd://LINK      Install if needed, then import a trusted profile
  update               Replace the binary and save the previous version
  rollback             Swap the installed and previous versions
  enable-graceful      Enable prepared two-slot TCP ingress with the service stopped
  disable-graceful     Restore the regular unit with the service stopped
  uninstall            Remove managed binaries and service, retain settings and data
  --repo OWNER/REPO    GitHub source (default RAAH_DARO_REPO or MetiiteM/Raah-Daro)
  --version TAG        Use this release instead of the latest stable or prerelease
  --offline FILE       Use a local binary with adjacent SHA256SUMS or --sha256
  --sha256 HEX         Pin the expected SHA-256 digest
  --token TOKEN        Private GitHub access (prefer GH_TOKEN to avoid shell history)
  --panel-confirm      Wait for one panel or terminal approval (supervised update/rollback)
  --no-menu            Skip the interactive menu
  -h, --help           Show this help

Run as root on Linux with Bash 4+, systemd, flock and standard account/core utilities.
Online downloads require curl. Configure the node before enabling its service.
HELP
}
die() { echo "Error: $*" >&2; exit 1; }
exists() { [[ -e $1 || -L $1 ]]; }

action=install
setup_link=
repo=${RAAH_DARO_REPO:-MetiiteM/Raah-Daro}
token=${GH_TOKEN:-}
unset GH_TOKEN
tag= file= pin= trusted= no_menu= panel_confirm=
case ${1:-} in
  apply) [[ ${2:-} == rd://?* ]] || die "Expected rd:// link"; setup_link=$2; shift 2 ;;
  install|update|rollback|enable-graceful|disable-graceful|uninstall) action=$1; shift ;;
esac
while (($#)); do
  case $1 in
    -h|--help) usage; exit 0 ;;
    --panel-confirm) panel_confirm=1; shift; continue ;;
    --no-menu) no_menu=1; shift; continue ;;
    --repo|--version|--offline|--sha256|--token|--bin)
      [[ -n ${2:-} && $2 != --* ]] || die "Missing value for $1" ;;
    *) die "Unknown argument: $1" ;;
  esac
  case $1 in
    --repo) repo=$2 ;;
    --version) tag=$2 ;;
    --offline) trusted=; file=$2 ;;
    --bin) file=$2; trusted=1 ;; # Preverified local handoff from quick-install.sh
    --sha256) pin=$2 ;;
    --token) token=$2 ;;
  esac
  shift 2
done
[[ $repo =~ ^[a-zA-Z0-9_-]+/[a-zA-Z0-9_][a-zA-Z0-9_.-]*$ ]] || die "Invalid repository"
[[ -z $tag || $tag =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$ ]] || die "Invalid release tag"
[[ -z $pin || $pin =~ ^[a-fA-F0-9]{64}$ ]] || die "Invalid SHA-256"
[[ -z $token || $token =~ ^[a-zA-Z0-9_.-]+$ ]] || die "Invalid token"
[[ -z $file || -z $tag ]] || die "Choose --offline or --version"
[[ $(uname -s) == Linux && $EUID == 0 ]] || die "Run as root on Linux. For a local copy, use sudo bash install.sh with your options."
(( BASH_VERSINFO[0] >= 4 )) || die "Bash 4 or newer is required"
case $(uname -m) in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) die "Unsupported CPU: $(uname -m). Supported Linux architectures: amd64 and arm64." ;;
esac

bin=/usr/local/bin/raah-daro
link=/usr/local/bin/rd
prev=$bin.prev
data=/var/lib/raah-daro
etc=/etc/raah-daro
unit=/etc/systemd/system/raah-daro.service
service=raah-daro.service
gate=$bin.supervisor
drop=$unit.d/50-rollout.conf
name=raah-daro-linux-$arch
api=https://api.github.com/repos/$repo
command -v systemctl >/dev/null || die "systemd required"
command -v flock >/dev/null || die "Missing flock. Install util-linux and retry."
if [[ -n $panel_confirm ]]; then
  [[ $action == update || $action == rollback ]] && exists "$drop" || die "Panel confirmation requires a supervised update or rollback"
  [[ $action == rollback || ( -n $file && -n $pin && -z $trusted ) ]] || die "Use --offline with --sha256 for a panel-confirmed update"
fi
if [[ -n $setup_link || -n $panel_confirm ]]; then
  command -v runuser >/dev/null || die "Missing runuser. Install util-linux and retry."
fi
mkdir -p /usr/local/bin
exec 9</usr/local/bin
flock -n 9 || die "Another installation is in progress"
tmp=$(mktemp -d /usr/local/bin/.rd-install.XXXXXXXX)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 130' INT TERM HUP

# Authorization is read from stdin and curl drops it on cross-host redirects.
fetch() {
  local accept=application/vnd.github+json
  [[ $1 != releases/assets/* ]] || accept=application/octet-stream
  printf '%s\n' "${token:+Authorization: Bearer $token}" |
    curl -q -sSL --proto '=https' --proto-redir '=https' --retry 2 --connect-timeout 15 \
      --max-time 300 -H @- -H "Accept: $accept" -o "$2" -w '%{http_code}' "$api/$1"
}

# Read only the release fields and asset IDs. Skip quoted text, including release notes.
metadata() {
  LC_ALL=C awk -v binary="$name" '
    {
      while (match($0, /"([^"\\]|\\.)*"|[][{}:]|true|false|[0-9]+/)) {
        t=substr($0,RSTART,RLENGTH); $0=substr($0,RSTART+RLENGTH)
        if (t=="{") {
          if (++d==1) { tag=draft=pre=bin=sum=""; assets=0 }
          if (d==2) id=name=""
        } else if (t=="}") {
          if (d==2 && assets && id ~ /^[0-9]+$/) {
            if (name==binary) bin=id
            if (name=="SHA256SUMS") sum=id
          }
          if (d==1 && draft=="false" && tag ~ /^[A-Za-z0-9_][A-Za-z0-9_.-]*$/)
            print tag,pre,(bin ? bin : "0"),(sum ? sum : "0")
          d--
        } else if (t=="[") { if (d==1 && key=="assets") assets=1 }
        else if (t=="]") { if (d==1) assets=0 }
        else if (t==":") key=last
        else {
          gsub(/^"|"$/,"",t)
          if (d==1 && key=="tag_name") tag=t
          if (d==1 && key=="draft") draft=t
          if (d==1 && key=="prerelease") pre=t
          if (d==2 && key=="id") id=t
          if (d==2 && key=="name") name=t
          key=""; last=t
        }
      }
    }' "$tmp/json"
}

download() {
  local status row version pre bid sid
  status=$(fetch "releases/${tag:+tags/}${tag:-latest}" "$tmp/json")
  if [[ $status == 404 && -z $tag ]]; then
    status=$(fetch 'releases?per_page=100' "$tmp/json")
    [[ $status == 200 ]] || die "Releases unavailable (HTTP $status). Check repository access."
    row=$(metadata | awk '$2=="true" && !found++ {print}')
  else
    [[ $status == 200 ]] || die "Release unavailable (HTTP $status)"
    row=$(metadata)
  fi
  [[ -n $row ]] || die "No matching published release"
  read -r version pre bid sid <<< "$row"
  [[ -z $tag || $tag == "$version" ]] || die "Release tag mismatch"
  [[ $bid =~ ^[1-9][0-9]*$ && $sid =~ ^[1-9][0-9]*$ ]] || die "Missing release assets"
  echo "Downloading $repo $version ($arch)"
  [[ $(fetch "releases/assets/$sid" "$tmp/sums") == 200 ]] || die "Checksum download failed"
  [[ $(fetch "releases/assets/$bid" "$tmp/new") == 200 ]] || die "Binary download failed"
}

stage() {
  command -v sha256sum >/dev/null || die "Missing sha256sum. Install coreutils and retry."
  local expected actual
  if [[ -n $file ]]; then
    [[ -f $file && -s $file ]] || die "Missing offline binary"
    cp -- "$file" "$tmp/new"
    if [[ -z $trusted && -z $pin ]]; then
      name=$(basename -- "$file")
      local sums
      sums=$(dirname -- "$file")/SHA256SUMS
      [[ -f $sums && -r $sums ]] || die "Place SHA256SUMS beside the offline binary or pass --sha256 with a trusted digest."
      cp -- "$sums" "$tmp/sums"
    fi
  else
    command -v curl >/dev/null || die "Install curl or use --offline FILE with SHA256SUMS."
    download
  fi
  if [[ -f $tmp/sums ]]; then
    expected=$(awk -v n="$name" 'NF==2 && ($2==n || $2=="*"n) {print $1}' "$tmp/sums")
    [[ $expected =~ ^[a-fA-F0-9]{64}$ ]] || die "Missing or ambiguous checksum for $name. Keep the original filename and matching SHA256SUMS."
    [[ -z $pin || ${expected,,} == "${pin,,}" ]] || die "Pinned digest differs"
    pin=$expected
  fi
  if [[ -n $pin ]]; then
    actual=$(sha256sum "$tmp/new")
    [[ ${actual%% *} == "${pin,,}" ]] || die "SHA-256 mismatch"
  fi
  unset token
  chmod 755 "$tmp/new"
  "$tmp/new" version
}

configure() {
  getent group raah-daro >/dev/null || groupadd --system raah-daro
  id raah-daro >/dev/null 2>&1 || useradd --system --gid raah-daro --home-dir "$data" \
    --no-create-home --shell /usr/sbin/nologin raah-daro
  [[ $(id -u raah-daro) != 0 ]] || die "Refusing privileged service account"
  exists "$data" || install -d -m 700 -o raah-daro -g raah-daro "$data"
  exists "$etc" || install -d -m 750 -g raah-daro "$etc"
  if ! exists "$etc/daemon.env"; then
    echo 'RAAH_DARO_ARGS=' > "$tmp/env"
    install -m 640 -g raah-daro "$tmp/env" "$etc/daemon.env"
  fi
  if ! exists "$unit"; then
    cat > "$tmp/service" <<'UNIT'
# Managed by Raah-Daro install.sh
[Unit]
Description=Raah-Daro Resilient Tunnel Daemon
Documentation=https://github.com/MetiiteM/Raah-Daro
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
UNIT
    install -m 644 "$tmp/service" "$unit"
  fi
  systemctl daemon-reload
}

# Only restart active units configured to run this installation. The running
# executable may already be stale after an earlier upgrade.
active=()
snapshot_units() {
  local svc rc start deps daemon_active=
  for svc in "$service" raah-daro-panel.service raah-daro-bot.service; do
    if systemctl is-active --quiet "$svc"; then
      [[ $svc != "$service" ]] || daemon_active=1
      start=$(systemctl show -p ExecStart --value "$svc") || die "Cannot inspect $svc"
      [[ $start == *"path=$bin ;"* ]] || continue
      if [[ -z $daemon_active ]]; then
        deps=$(systemctl show -p Wants -p Requires --value "$svc") || die "Cannot inspect $svc dependencies"
        [[ " ${deps//$'\n'/ } " != *" $service "* ]] || die "Restarting $svc would start the inactive daemon"
      fi
      active+=("$svc")
    else
      rc=$?
      [[ $rc == 3 || $rc == 4 ]] || die "Cannot determine state of $svc"
    fi
  done
}

# A simple service can exit after systemctl restart returns successfully.
# Check the actual executable and require the same PID over consecutive samples.
restart_active() {
  local svc pid pass failed=
  local -A pids=()
  for svc in "${active[@]}"; do
    if ! systemctl restart "$svc"; then
      echo "Restart failed for $svc" >&2
      failed=1
    fi
  done
  [[ -z $failed ]] || return 1
  for pass in 1 2 3; do
    sleep 1
    for svc in "${active[@]}"; do
      pid=$(systemctl show -p MainPID --value "$svc") || return 1
      if ! systemctl is-active --quiet "$svc" ||
         [[ ! $pid =~ ^[1-9][0-9]*$ || ${pids[$svc]:-$pid} != "$pid" || ! /proc/$pid/exe -ef $bin ]]; then
        echo "Process health check failed for $svc" >&2
        return 1
      fi
      pids[$svc]=$pid
    done
  done
}

if exists "$link"; then
  [[ -L $link && $(readlink -m "$link") == "$bin" ]] || die "Unrelated $link exists"
fi
for path in "$bin" "$prev" "$etc" "$data"; do
  [[ ! -L $path ]] || die "Refusing symlink: $path"
done
case $action in
  install)
    if ! exists "$bin"; then
      stage
      configure
      mv -T "$tmp/new" "$bin"
    elif [[ -z $setup_link ]]; then
      die "Already installed. Run rd to open the menu or use the update subcommand to replace the binary."
    fi
    [[ -L $link ]] || ln -s "$bin" "$link"
    if [[ -n $setup_link ]]; then
      runuser -u raah-daro -- "$bin" link apply --dir "$data" "$setup_link"
    fi
    echo "Installed. Run rd to configure the node. Check readiness with rd health."
    if "$bin" rollout supported >/dev/null 2>&1; then
      "$bin" health || echo "Complete node setup and start the daemon, then repeat rd health."
    fi
    if [[ -t 0 && -t 1 && -z $no_menu ]]; then
      rm -rf -- "$tmp"
      exec 9<&-
      exec "$link"
    fi ;;
  enable-graceful|disable-graceful)
    [[ -f $unit && -x $bin ]] || die "Install first"
    for svc in "$service" raah-daro-panel.service raah-daro-bot.service; do
      if systemctl is-active --quiet "$svc"; then die "Stop $svc before changing mode"; else
        rc=$?
        [[ $rc == 3 || $rc == 4 ]] || die "Cannot verify service state"
      fi
    done
    if [[ $action == disable-graceful ]]; then
      [[ -f $drop && ! -L $drop ]] && grep -Fxq '# Raah-Daro rollout' "$drop" || die "No managed override"
      rm -- "$drop"
      rm -f -- "$gate"
      systemctl daemon-reload
      echo "Regular service restored. Review the original profile before starting."
      exit 0
    fi
    ! exists "$drop" || die "Rollout override already exists"
    ! exists "$gate" || die "Supervisor binary already exists. Inspect it before enabling."
    [[ -r $etc/rollout.json && -f $data/blue/tunnels.yaml && -f $data/green/tunnels.yaml ]] || die "Prepare rollout.json and blue/green profiles first"
    "$bin" rollout supported || die "Install an RC.2-compatible supervisor first"
    install -m 755 "$bin" "$tmp/supervisor"
    mv -T "$tmp/supervisor" "$gate"
    mkdir -p "$unit.d"
    cat > "$tmp/override" <<'UNIT'
# Raah-Daro rollout
[Service]
RuntimeDirectory=raah-daro-rollout
RuntimeDirectoryMode=0700
ExecStart=
ExecStart=/usr/local/bin/raah-daro.supervisor rollout serve
UNIT
    install -m 644 "$tmp/override" "$drop"
    systemctl daemon-reload
    echo "Prepared. Start raah-daro.service and verify rd health before switching."
    ;;
  update|rollback)
    if exists "$drop"; then
      [[ -f $drop && ! -L $drop && -x $gate && ! -L $gate ]] && grep -Fxq '# Raah-Daro rollout' "$drop" || die "Unknown supervisor override"
      systemctl is-active --quiet "$service" || die "Graceful mode needs a running supervisor"
      [[ /proc/$(systemctl show -p MainPID --value "$service")/exe -ef $gate ]] || die "Supervisor is not running"
      for svc in raah-daro-panel.service raah-daro-bot.service; do
        if [[ $svc == raah-daro-panel.service && -n $panel_confirm ]]; then continue; fi
        if systemctl is-active --quiet "$svc"; then die "Manage panel and bot separately before switching"; else
          rc=$?
          [[ $rc == 3 || $rc == 4 ]] || die "Cannot verify service state"
        fi
      done
    fi
    [[ -f $bin && -x $bin ]] || die "No installation"
    if [[ $action == rollback ]]; then
      [[ -f $prev && -x $prev ]] || die "No previous binary"
      file=$prev
      trusted=1
    fi
    stage
    if ! exists "$drop"; then snapshot_units; fi
    report_result() {
      if [[ -n $panel_confirm ]]; then
        runuser -u raah-daro -- "$gate" rollout finish "$1" || echo "Could not record result" >&2
      fi
    }
    if [[ -n $panel_confirm ]]; then
      digest=$(sha256sum "$tmp/new")
      read -r _ _ target_version _ <<< "$("$tmp/new" version)"
      echo "Awaiting a single decision in the update center (120 seconds)"
      runuser -u raah-daro -- "$gate" rollout await "$action" "$target_version" "${digest%% *}" || die "No approval. Installed version unchanged."
    fi
    ln "$bin" "$tmp/old"
    mv -T "$tmp/new" "$bin"
    if exists "$drop"; then
      if ! "$gate" rollout switch; then
        mv -T "$tmp/old" "$bin"
        report_result restored
        die "Health gate failed. Restored the previous binary; check supervisor status."
      fi
    elif ((${#active[@]})) && ! restart_active; then
      mv -T "$tmp/old" "$bin"
      restart_active || die "Original binary restored but service recovery failed. Check systemd."
      die "Restart failed. Restored the original binary."
    fi
    mv -T "$tmp/old" "$prev"
    report_result completed
    echo "Completed $action"
    if "$bin" rollout supported >/dev/null 2>&1; then
      "$bin" health || echo "Local checks need attention. Run rd health for details."
    fi ;;
  uninstall)
    ! exists "$drop" || die "Disable graceful mode first"
    [[ -f $bin && -L $link ]] || die "No managed installation"
    [[ -f $unit && ! -L $unit ]] || die "Missing or redirected service unit"
    grep -Fxq '# Managed by Raah-Daro install.sh' "$unit" || die "Unmanaged service. Inspect $unit first."
    systemctl disable --now "$service"
    rm -f -- "$unit"
    systemctl daemon-reload
    rm -f -- "$link" "$bin" "$prev"
    echo "Removed Raah-Daro. Retained $etc, $data and the service account." ;;
esac
