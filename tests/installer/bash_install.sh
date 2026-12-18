#!/usr/bin/env bash
# All filesystem paths, accounts, systemd calls and HTTP responses are isolated.
set -euo pipefail
bash -n install.sh
bash install.sh --help >/dev/null
root=$(mktemp -d)
export root
trap 'rm -rf -- "$root"' EXIT
mkdir -p "$root"/{etc/systemd/system,var/lib,usr/local/bin}
sed -e 's/\$EUID == 0/1 == 1/' -e "s|/usr/local/bin|$root/usr/local/bin|g" \
    -e "s|/etc/|$root/etc/|g" -e "s|/var/lib/|$root/var/lib/|g" install.sh > "$root/run"
! grep -E '^(bin|unit|etc|data|prev|link)=/(usr|etc|var)/' "$root/run" || exit 1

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
  if [[ $1 == is-active ]]; then [[ -e $root/active ]] || return 3; return 0; fi
  if [[ $1 == restart && -e $root/fail ]]; then rm "$root/fail"; return 1; fi
  return 0
}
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
export -f uname getent id useradd groupadd install systemctl curl
run() { bash "$root/run" "$@" --no-menu; }
reject() { if run "$@"; then echo "Unexpected success: $*" >&2; exit 1; fi; }
bin=$root/usr/local/bin/raah-daro
envfile=$root/etc/raah-daro/daemon.env
printf '#!/bin/bash\necho first\n' > "$root/asset"
printf '#!/bin/bash\necho second\n' > "$root/next"
digest=$(sha256sum "$root/asset")
echo "${digest%% *}  raah-daro-linux-amd64" > "$root/SHA256SUMS"
cat > "$root/stable" <<'JSON'
{"id":32,"tag_name":"v1","draft":false,"prerelease":false,
"assets":[{"id":123456789,"name":"raah-daro-linux-amd64","uploader":{"id":22}},
{"name":"SHA256SUMS","id":987654321}],"body":"ignore \"id\" [ { }"}
JSON
{ echo '[{"tag_name":"v2","draft":true,"prerelease":true},'
  sed 's/"prerelease":false/"prerelease":true/' "$root/stable"
  echo ']'
} > "$root/releases"
reject --sha256 "$(printf '%064d' 0)"
[[ ! -e $bin ]]
run
[[ $("$bin") == first && -L $root/usr/local/bin/rd ]]
echo retained > "$envfile"
reject install
sum=$(sha256sum "$root/next")
run update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == second ]]
run rollback
[[ $("$bin") == first ]]
touch "$root/active" "$root/fail"
reject update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == first && ! -e $root/fail ]]
run uninstall
[[ ! -e $bin && $(cat "$envfile") == retained ]]
run install --version v1 --repo owner/repo --token demo
[[ $(cat "$envfile") == retained ]]
run uninstall
run --bin "$root/asset"
run uninstall
cp "$root/asset" "$root/raah-daro-linux-amd64"
run --offline "$root/raah-daro-linux-amd64"
run uninstall
sed 's/amd64/arm64/g' "$root/stable" > "$root/latest"
sed -i 's/amd64/arm64/g' "$root/SHA256SUMS"
cpu=aarch64 run
[[ $("$bin") == first ]]
echo "Bash installer lifecycle passed"
