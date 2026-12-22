#!/usr/bin/env bash
# Run on the Linux amd64 release runner after make test-installer.
set -euo pipefail
cmp install.sh dist/install.sh
cmp scripts/quick-install.sh dist/quick-install.sh
(cd dist && sha256sum -c --strict SHA256SUMS)
python3 - <<'PY'
import json
import pathlib
import subprocess

dist = pathlib.Path("dist")
expected = {"install.sh", "quick-install.sh", "raah-daro-linux-amd64", "raah-daro-linux-arm64"}
entries = [line.split()[1] for line in (dist / "SHA256SUMS").read_text().splitlines()]
assert sorted(entries) == sorted(expected), entries
for arch, machine in [("amd64", 62), ("arm64", 183)]:
    with (dist / ("raah-daro-linux-" + arch)).open("rb") as binary:
        header = binary.read(20)
    assert header[:6] == b"\x7fELF\x02\x01" and int.from_bytes(header[18:20], "little") == machine
info = json.loads(subprocess.check_output([dist / "raah-daro-linux-amd64", "version", "--json"]))
assert info["version"] == pathlib.Path("VERSION").read_text().strip()
assert info["commit"] == subprocess.check_output(["git", "rev-parse", "--short", "HEAD"], text=True).strip()
assert info["build_date"] == subprocess.check_output(["git", "show", "-s", "--format=%ct", "HEAD"], text=True).strip()
print("Release metadata and asset verification passed", info)
PY
while read -r digest asset; do
  echo "::notice title=Release asset::$asset $digest"
done < dist/SHA256SUMS
