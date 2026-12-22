#!/usr/bin/env bash
# Shared test-only filesystem, service manager and network fixtures.
root=$(mktemp -d)
export root
trap 'rm -rf -- "$root"' EXIT
mkdir -p "$root"/{etc/systemd/system,var/lib,usr/local/bin}
stage_installer() {
  sed -e 's/\$EUID == 0/1 == 1/' -e "s|/usr/local/bin|$root/usr/local/bin|g" -e "s|/proc/|$root/proc/|g" \
    -e "s|/etc/|$root/etc/|g" -e "s|/var/lib/|$root/var/lib/|g" "$1" > "$root/run"
  ! grep -E '^(bin|unit|etc|data|prev|link)=/(usr|etc|var)/' "$root/run" || exit 1
}
stage_installer install.sh

uname() { if [[ $1 == -s ]]; then echo Linux; else echo "${cpu:-x86_64}"; fi; }
getent() { return 0; }
id() { echo 987; }
useradd() { exit 99; }
groupadd() { exit 99; }
install() {
  local args=()
  while (($#)); do
    case $1 in -o|-g) shift 2 ;; *) args+=("$1"); shift ;; esac
  done
  command install "${args[@]}"
}
systemctl() {
  local svc=${!#} pid
  case $svc in
    raah-daro.service) pid=11 ;;
    raah-daro-panel.service) pid=12 ;;
    raah-daro-bot.service) pid=13 ;;
  esac
  case $1 in
    is-active) [[ -e $root/active.$pid ]] || return 3 ;;
    show)
      case $3 in
        ExecStart)
          if [[ -e $root/unrelated.$pid ]]; then echo '{ path=/another ; }'
          else echo "{ path=$bin ; }"; fi ;;
        MainPID) echo "$pid" ;;
        Wants) echo raah-daro.service ;;
        *) return 1 ;;
      esac ;;
    restart)
      echo "$pid" >> "$root/restarted"
      if [[ -e $root/fail.$pid ]]; then rm "$root/fail.$pid"; return 1; fi
      if [[ -e $root/stale.$pid ]]; then rm "$root/stale.$pid"; return 0; fi
      mkdir -p "$root/proc/$pid"
      ln -f "$bin" "$root/proc/$pid/exe" ;;
  esac
  return 0
}
sleep() { :; }
curl() {
  local url=${!#} dest
  cat >/dev/null
  while [[ $1 != -o ]]; do shift; done
  dest=$2
  case "$url" in
    */releases/latest)
      if [[ -f $root/latest ]]; then cat "$root/latest" > "$dest"; else echo 404; return; fi ;;
    */releases\?*) cat "$root/releases" > "$dest" ;;
    */releases/tags/v1) cat "$root/stable" > "$dest" ;;
    */assets/123456789) cp "$root/asset" "$dest" ;;
    */assets/987654321) cp "$root/SHA256SUMS" "$dest" ;;
    *) exit 44 ;;
  esac
  echo 200
}
export -f uname getent id useradd groupadd install systemctl curl sleep
run() { bash "$root/run" "$@" --no-menu; }
reject() { if run "$@"; then echo "Unexpected success: $*" >&2; exit 1; fi; }
bin=$root/usr/local/bin/raah-daro
envfile=$root/etc/raah-daro/daemon.env
