#!/usr/bin/env bash
set -euo pipefail

# Redaction and secret-leak scanner with line-precise allow-list and stale detection.
#
# Usage:
#   bash tests/security/redaction_scan.sh [TARGET_DIR] [--allowlist FILE | --no-allowlist]
#
# Allow-list format (one entry per line, # comments ignored):
#   path | pattern | line | exact_match | reason
#
# Environment variables:
#   RAAH_DARO_DENY_PREFIXES  Comma-separated IP prefixes that must NEVER appear
#                            anywhere (never hard-coded, never allow-listed).
#
# Exit codes:
#   0  Zero unallowed matches and zero stale allow-list entries.
#   1  One or more unallowed matches, stale allow-list entries, or invalid allow-list.
#   2  Invalid CLI arguments.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(git -C "${SCRIPT_DIR}/../.." rev-parse --show-toplevel 2>/dev/null || (cd "${SCRIPT_DIR}/../.." && pwd))"
DEFAULT_ALLOWLIST="${SCRIPT_DIR}/redaction_allowlist.txt"

TARGET="."
ALLOWLIST="${DEFAULT_ALLOWLIST}"
USE_ALLOWLIST="1"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --no-allowlist)
      USE_ALLOWLIST="0"
      ALLOWLIST=""
      shift
      ;;
    --allowlist)
      if [[ $# -lt 2 ]]; then
        echo "ERROR: --allowlist requires a path argument" >&2
        exit 2
      fi
      ALLOWLIST="$2"
      USE_ALLOWLIST="1"
      shift 2
      ;;
    -h|--help)
      sed -n '1,21p' "$0"
      exit 0
      ;;
    -*)
      echo "ERROR: unknown flag: $1" >&2
      exit 2
      ;;
    *)
      TARGET="$1"
      shift
      ;;
  esac
done

PY_BIN=""
if command -v python3 >/dev/null 2>&1; then
  PY_BIN="python3"
elif command -v python >/dev/null 2>&1; then
  PY_BIN="python"
else
  echo "ERROR: python3 is required to run redaction_scan.sh" >&2
  exit 2
fi

export RAAH_SCAN_REPO_ROOT="${REPO_ROOT}"
export RAAH_SCAN_TARGET="${TARGET}"
export RAAH_SCAN_ALLOWLIST="${ALLOWLIST}"
export RAAH_SCAN_USE_ALLOWLIST="${USE_ALLOWLIST}"

exec "${PY_BIN}" - <<'PYEOF'
import os
import re
import sys

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")
if hasattr(sys.stderr, "reconfigure"):
    sys.stderr.reconfigure(encoding="utf-8")

repo_root = os.environ["RAAH_SCAN_REPO_ROOT"]
target = os.environ["RAAH_SCAN_TARGET"]
allowlist_path = os.environ["RAAH_SCAN_ALLOWLIST"]
use_allowlist = os.environ["RAAH_SCAN_USE_ALLOWLIST"] == "1"
deny_env = os.environ.get("RAAH_DARO_DENY_PREFIXES", "").strip()
deny_prefixes = [p.strip() for p in deny_env.split(",") if p.strip()]

if not os.path.isdir(target):
    print("ERROR: target directory does not exist", file=sys.stderr)
    sys.exit(2)

repo_root_real = os.path.realpath(repo_root)
target_real = os.path.realpath(target)
try:
    common = os.path.commonpath([repo_root_real, target_real])
except ValueError:
    common = ""
if common != repo_root_real:
    print("ERROR: target path is outside the repository root; refusing to scan or print external paths", file=sys.stderr)
    sys.exit(2)

target_rel = os.path.relpath(target_real, repo_root_real).replace("\\", "/")

def safe_rel_label(p):
    try:
        pr = os.path.realpath(p)
        if os.path.commonpath([repo_root_real, pr]) == repo_root_real:
            return os.path.relpath(pr, repo_root_real).replace("\\", "/")
    except ValueError:
        pass
    return os.path.basename(p)

PATTERN_ORDER = [
    "deny_prefix_ip",
    "non_rfc1918_ipv4",
    "pem_private_key",
    "telegram_bot_token",
    "panel_token_assign",
    "bot_token_yaml",
    "password_assign",
]
VALID_PATTERNS = set(PATTERN_ORDER)

IP_RE = re.compile(
    r"\b(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\b"
)
REGEX_PATTERNS = [
    ("pem_private_key", re.compile(r"BEGIN (?:EC |OPENSSH |RSA )?PRIVATE KEY"), False),
    ("telegram_bot_token", re.compile(r"[0-9]{8,10}:AA[A-Za-z0-9_-]{30,}"), False),
    ("panel_token_assign", re.compile(r"RAAH_DARO_PANEL_TOKEN=[A-Za-z0-9]{8,}"), False),
    ("bot_token_yaml", re.compile(r"bot_token[:]\s*\S{10,}"), True),
    ("password_assign", re.compile(r"password\s*[:=]\s*\S{8,}", re.I), True),
]

BINARY_EXTS = (
    ".png", ".jpg", ".jpeg", ".gif", ".ico", ".woff", ".woff2",
    ".zip", ".tar", ".gz", ".bundle", ".exe", ".bin", ".pdf",
)

ALLOWLIST_FILENAMES = ("redaction_allowlist.txt", "evidence-allowlist.txt")

def is_rfc1918_or_loopback(ip):
    a, b, c, d = (int(x) for x in ip.split("."))
    if a in (0, 10, 127):
        return True
    if a == 172 and 16 <= b <= 31:
        return True
    if a == 192 and b == 168:
        return True
    return False

def load_allowlist(path):
    entries = {}
    if not use_allowlist or not path:
        return entries
    label = safe_rel_label(path)
    if not os.path.isfile(path):
        print(f"ERROR: allowlist file not found: {label}", file=sys.stderr)
        sys.exit(1)
    with open(path, "r", encoding="utf-8") as f:
        for lineno, raw in enumerate(f, 1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            parts = [p.strip() for p in line.split("|", 4)]
            if len(parts) != 5 or not all(parts):
                print(
                    f"ERROR: invalid allowlist entry at {label}:{lineno} "
                    f"(expected 'path | pattern | line | exact_match | reason')",
                    file=sys.stderr,
                )
                sys.exit(1)
            rel_file, pname, line_str, exact_match, reason = parts
            rel_file = rel_file.replace("\\", "/").lstrip("./")
            if rel_file.endswith("/") or "*" in rel_file or "?" in rel_file:
                print(
                    f"ERROR: allowlist entry at {label}:{lineno} must name a specific file, not a directory or glob: {rel_file}",
                    file=sys.stderr,
                )
                sys.exit(1)
            if os.path.isdir(os.path.join(target, rel_file)):
                print(
                    f"ERROR: allowlist entry at {label}:{lineno} points to a directory: {rel_file}",
                    file=sys.stderr,
                )
                sys.exit(1)
            if pname not in VALID_PATTERNS:
                print(
                    f"ERROR: unknown pattern {pname!r} in allowlist at {label}:{lineno}",
                    file=sys.stderr,
                )
                sys.exit(1)
            if pname == "deny_prefix_ip":
                print(
                    f"ERROR: deny_prefix_ip cannot be allow-listed ({label}:{lineno})",
                    file=sys.stderr,
                )
                sys.exit(1)
            try:
                target_line = int(line_str)
                if target_line < 1:
                    raise ValueError("line < 1")
            except ValueError:
                print(
                    f"ERROR: invalid line number {line_str!r} in allowlist at {label}:{lineno}",
                    file=sys.stderr,
                )
                sys.exit(1)
            key = (rel_file, pname, target_line, exact_match)
            if key in entries:
                print(
                    f"ERROR: duplicate allowlist entry at {label}:{lineno}: {key}",
                    file=sys.stderr,
                )
                sys.exit(1)
            entries[key] = reason
    return entries

allowlist = load_allowlist(allowlist_path)
matched_allow_keys = set()
counts_total = {p: 0 for p in PATTERN_ORDER}
counts_allowed = {p: 0 for p in PATTERN_ORDER}
counts_unallowed = {p: 0 for p in PATTERN_ORDER}
unallowed_hits = []
files_scanned = 0
active_allowlist_abs = os.path.abspath(allowlist_path) if (use_allowlist and allowlist_path) else ""

for dp, dirs, files in os.walk(target):
    dirs[:] = sorted(d for d in dirs if d not in (".git", "vendor"))
    for fn in sorted(files):
        if fn.lower().endswith(BINARY_EXTS):
            continue
        fp = os.path.join(dp, fn)
        rel = os.path.relpath(fp, target).replace("\\", "/")
        try:
            raw = open(fp, "rb").read()
        except OSError:
            continue
        if b"\x00" in raw[:4096]:
            continue
        files_scanned += 1
        is_test_fixture = rel.endswith("_test.go")
        is_allowlist_file = (
            (active_allowlist_abs and os.path.abspath(fp) == active_allowlist_abs)
            or (fn in ALLOWLIST_FILENAMES)
        )
        txt = raw.decode("utf-8", errors="ignore")

        for lineno, line in enumerate(txt.splitlines(), 1):
            # 1. Owner deny-list prefixes (enforced on ALL files, never allow-listed)
            for pref in deny_prefixes:
                if pref in line:
                    counts_total["deny_prefix_ip"] += 1
                    counts_unallowed["deny_prefix_ip"] += 1
                    unallowed_hits.append((rel, lineno, "deny_prefix_ip", "<REDACTED_DENY_PREFIX>"))

            if is_allowlist_file:
                continue

            # 2. Non-RFC1918 / non-loopback IPv4
            for m in IP_RE.finditer(line):
                ip = m.group(0)
                if not is_rfc1918_or_loopback(ip):
                    counts_total["non_rfc1918_ipv4"] += 1
                    key = (rel, "non_rfc1918_ipv4", lineno, ip)
                    if key in allowlist:
                        counts_allowed["non_rfc1918_ipv4"] += 1
                        matched_allow_keys.add(key)
                    else:
                        counts_unallowed["non_rfc1918_ipv4"] += 1
                        unallowed_hits.append((rel, lineno, "non_rfc1918_ipv4", ip))

            # 3-7. Regex patterns
            for pname, pat, skip_tests in REGEX_PATTERNS:
                if skip_tests and is_test_fixture:
                    continue
                for m in pat.finditer(line):
                    matched_text = m.group(0)
                    counts_total[pname] += 1
                    key = (rel, pname, lineno, matched_text)
                    if key in allowlist:
                        counts_allowed[pname] += 1
                        matched_allow_keys.add(key)
                    else:
                        counts_unallowed[pname] += 1
                        unallowed_hits.append((rel, lineno, pname, "<MATCH_REDACTED>"))

stale_entries = [k for k in allowlist.keys() if k not in matched_allow_keys]

print(
    f"=== Redaction Scan: target={target_rel} files_scanned={files_scanned} "
    f"allowlist={'enabled' if use_allowlist else 'disabled'} "
    f"allowlist_entries={len(allowlist)} deny_prefixes_configured={len(deny_prefixes)} ==="
)
for pname in PATTERN_ORDER:
    print(
        f"  PATTERN {pname:20s}: total={counts_total[pname]:3d} "
        f"allowed={counts_allowed[pname]:3d} unallowed={counts_unallowed[pname]:3d}"
    )

total_unallowed = sum(counts_unallowed.values())
if unallowed_hits:
    print(f"UNALLOWED MATCHES ({total_unallowed}):")
    for rel, lineno, pname, snippet in unallowed_hits[:50]:
        print(f"  FAIL {rel}:{lineno} [{pname}] {snippet}")
    if len(unallowed_hits) > 50:
        print(f"  ... ({len(unallowed_hits) - 50} more)")

if stale_entries:
    print(f"STALE ALLOWLIST ENTRIES ({len(stale_entries)}):")
    for rel, pname, lineno, exact_match in stale_entries:
        print(f"  STALE {rel}:{lineno} [{pname}] exact_match={exact_match!r}")

if unallowed_hits or stale_entries:
    print(
        f"SUMMARY: files_scanned={files_scanned} unallowed={total_unallowed} "
        f"stale={len(stale_entries)} status=FAIL"
    )
    sys.exit(1)

print(f"SUMMARY: files_scanned={files_scanned} unallowed=0 stale=0 status=PASS")
sys.exit(0)
PYEOF
