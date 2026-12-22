#!/usr/bin/env bash
# Run from the project root on an unprivileged Linux runner with v2.0.2 fetched.
set -euo pipefail
[[ $EUID != 0 && $(uname -s) == Linux ]] || { echo "Use a non-root Linux runner" >&2; exit 1; }
export GOPROXY=off GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux
export GOARCH="$(go env GOHOSTARCH)"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
base=$(git rev-parse 'refs/tags/v2.0.2^{commit}')
head=$(git rev-parse HEAD)
[[ $base == bb04be1e425247d31dd9631263201caca545f236 && $head != "$base" ]]
mkdir "$work/base"
git archive "$base" | tar -x -C "$work/base"

build() (
  cd "$1"
  go build -mod=vendor -trimpath -buildvcs=false \
    -ldflags "-s -w -X main.Version=$(cat VERSION) -X main.Commit=$2 -X main.BuildDate=$(date -u +%FT%TZ)" \
    -o "$work/$2" ./cmd/raah-daro
)
build "$work/base" "$base"
build . "$head"

deploy() {
  local sum
  sum=$(sha256sum "$work/$2")
  run "$1" --offline "$work/$2" --sha256 "${sum%% *}"
}
check_binary() {
  cmp "$work/$1" "$bin"
  [[ -L $link && $link -ef $bin && $("$link" version) == *"commit: $1,"* ]]
}
fresh() {
  deploy install "$1"
  check_binary "$1"
  [[ -f $envfile && -f $unit && -d $data && ! -e $root/restarted ]]
  "$link" init --dir "$data" --role primary >/dev/null
  [[ $(stat -c %a "$data/key.pem") == 600 ]]
}
exercise() (
  source tests/installer/sandbox.sh
  link=$root/usr/local/bin/rd
  data=$root/var/lib/raah-daro
  unit=$root/etc/systemd/system/raah-daro.service
  stage_installer "$1"
  fresh "$2"
  echo "Fresh offline install and node initialization passed ($2)"
  if [[ $2 == "$head" ]]; then exit 0; fi

  echo '# retained local override' >> "$envfile"
  echo 'tunnels: []' > "$data/tunnels.yaml"
  echo '{"version":1}' > "$data/panel-config.json"
  chmod 600 "$data"/{tunnels.yaml,panel-config.json}
  state() {
    sha256sum "$envfile" "$unit" "$data"/*
    stat -c '%n %a %u %g' "$envfile" "$unit" "$data" "$data"/*
  }
  state > "$root/before"
  stage_installer install.sh
  touch "$root/active.11" "$root/active.12"
  verify() {
    check_binary "$1"
    [[ $bin -ef $root/proc/11/exe && $bin -ef $root/proc/12/exe ]]
    state | cmp "$root/before" -
    [[ $(cat "$root/restarted") == "$2" ]]
    : > "$root/restarted"
  }
  deploy update "$head"
  verify "$head" $'11\n12'
  cmp "$work/$base" "$bin.prev"
  run rollback
  verify "$base" $'11\n12'
  cmp "$work/$head" "$bin.prev"
  touch "$root/fail.12"
  if deploy update "$head"; then echo "Expected restart rejection" >&2; exit 1; fi
  verify "$base" $'11\n12\n11\n12'
  echo "Upgrade, manual rollback and injected startup failure recovery passed; node and config checksums unchanged"
)
exercise install.sh "$head"
exercise "$work/base/install.sh" "$base"
