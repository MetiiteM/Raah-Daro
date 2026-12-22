#!/usr/bin/env bash
# All filesystem paths, accounts, systemd calls and HTTP responses are isolated.
set -euo pipefail
bash -n install.sh
bash install.sh --help >/dev/null
source tests/installer/sandbox.sh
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
mkdir "$root/offline"
cp "$root/asset" "$root/offline/renamed"
reject --offline "$root/offline/renamed" 2>"$root/error"
grep -Fq 'Place SHA256SUMS beside' "$root/error"
cp "$root/SHA256SUMS" "$root/offline/"
reject --offline "$root/offline/renamed" 2>"$root/error"
grep -Fq 'Missing or ambiguous checksum for renamed' "$root/error"
[[ ! -e $bin && ! -e $envfile && ! -e $root/etc/systemd/system/raah-daro.service ]]
reject update --panel-confirm
reject install --panel-confirm
reject --sha256 "$(printf '%064d' 0)"
[[ ! -e $bin ]]
run
[[ $("$bin") == first && -L $root/usr/local/bin/rd ]]
echo retained > "$envfile"
# Failed offline verification must leave the installed binary, predecessor and config intact.
cp "$root/next" "$root/offline/raah-daro-linux-amd64"
reject update --offline "$root/offline/raah-daro-linux-amd64" 2>"$root/error"
grep -Fq 'SHA-256 mismatch' "$root/error"
cat "$root/SHA256SUMS" >> "$root/offline/SHA256SUMS"
reject update --offline "$root/offline/raah-daro-linux-amd64" 2>"$root/error"
grep -Fq 'Missing or ambiguous checksum' "$root/error"
[[ $("$bin") == first && ! -e $bin.prev && $(cat "$envfile") == retained ]]
reject install 2>"$root/error"
grep -Fq 'Run rd to open the menu' "$root/error"
[[ $("$bin") == first && $(cat "$envfile") == retained ]]
sum=$(sha256sum "$root/next")
run update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == second ]]
run rollback
[[ $("$bin") == first ]]
[[ ! -e $root/restarted ]]
touch "$root/active.11" "$root/fail.11"
reject update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == first && ! -e $root/fail.11 ]]
touch "$root/active.12" "$root/active.13" "$root/unrelated.13" "$root/fail.12"
: > "$root/restarted"
reject update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == first && $(cat "$root/restarted") == $'11\n12\n11\n12' ]]
[[ $bin -ef $root/proc/11/exe && $bin -ef $root/proc/12/exe ]]
touch "$root/stale.12"
reject update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == first && $bin -ef $root/proc/12/exe ]]
rm "$root/unrelated.13"
run update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == second && $bin -ef $root/proc/13/exe ]]
run rollback
[[ $("$bin") == first && $bin -ef $root/proc/12/exe && $bin -ef $root/proc/13/exe ]]
rm "$root/active.11"
reject update --offline "$root/next" --sha256 "${sum%% *}"
[[ $("$bin") == first && $(cat "$envfile") == retained ]]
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
