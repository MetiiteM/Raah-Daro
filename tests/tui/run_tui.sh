#!/usr/bin/env bash
set -euo pipefail

# Scripted end-to-end interactive TUI session capture (C2).
# Exercises the interactive menu inside a throwaway data directory, visits top-level options,
# exercises invalid input and destructive confirmation prompts, quits cleanly,
# strips ANSI escapes into transcript.txt, and captures 80x24 tmux snapshots if available.

OUT="${1:-/tmp/tui-capture}"
mkdir -p "$OUT"
BIN="${RAAH_DARO_BIN:-./bin/raah-daro}"
TMP_DIR="$(mktemp -d /tmp/rd-tui-e2e-XXXXXX)"
trap 'rm -rf "$TMP_DIR"' EXIT

if [ ! -x "$BIN" ]; then
  echo "ERROR: binary not found or not executable: $BIN" >&2
  exit 1
fi

DATA_DIR="$TMP_DIR/data"
ENV_FILE="$TMP_DIR/daemon.env"
PANEL_ENV="$TMP_DIR/panel.env"

# Seed a disposable node identity so destructive confirmation prompts can be exercised safely.
"$BIN" init --dir "$DATA_DIR" --role primary >/dev/null 2>&1
"$BIN" map add --dir "$DATA_DIR" --proto tcp --listen 127.0.0.1:24443 --target 127.0.0.1:24444 >/dev/null 2>&1 || true

# 1. Interactive PTY drive (waits for prompts cleanly without race conditions).
python3 - "$BIN" "$DATA_DIR" "$ENV_FILE" "$PANEL_ENV" "$OUT/session.log" <<'PY'
import os, pty, select, struct, fcntl, termios, time, sys

bin_path, data_dir, env_file, panel_env, log_path = sys.argv[1:6]
master, slave = pty.openpty()
# Enforce strict 80x24 terminal geometry
fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 80, 0, 0))

pid = os.fork()
if pid == 0:
    os.setsid()
    os.dup2(slave, 0)
    os.dup2(slave, 1)
    os.dup2(slave, 2)
    os.close(master)
    os.close(slave)
    os.environ["COLUMNS"] = "80"
    os.environ["LINES"] = "24"
    os.environ["TERM"] = "xterm-256color"
    os.execv(bin_path, [
        bin_path, "menu",
        "--dir", data_dir,
        "--env-file", env_file,
        "--panel-env", panel_env,
        "--no-color",
    ])

os.close(slave)
transcript = bytearray()

def read_until(markers, timeout=5.0):
    end = time.time() + timeout
    while time.time() < end:
        r, _, _ = select.select([master], [], [], 0.15)
        if master in r:
            try:
                chunk = os.read(master, 4096)
            except OSError:
                break
            if not chunk:
                break
            transcript.extend(chunk)
            text = transcript.decode("utf-8", errors="replace")
            if any(m in text[-2500:] for m in markers):
                return True
    return False

def send(line):
    os.write(master, (line + "\n").encode("utf-8"))

# Main menu initial render
read_until(["Select option"])
# Try an invalid input
send("invalid99")
read_until(["Unknown selection", "Select option"])
# Guided first-run wizard [w] -> Existing node -> Return to Full Menu
send("w")
read_until(["new node or an existing node"])
send("2")
read_until(["Return to Full Menu"])
send("6")
read_until(["Select option"])
# Visit each top-level submenu 1..9 and return cleanly
for opt in ["1", "2", "3", "4", "6", "7", "8"]:
    send(opt)
    read_until(["[0]", "Back", "Select"])
    send("0")
    read_until(["Select option"])
# Visit [5] Port Mappings -> test destructive Remove Mapping default-No confirmation
send("5")
read_until(["Remove Port Mapping", "Select"])
send("3")
read_until(["Select Port Mapping to Remove", "No port mappings"])
send("1")
read_until(["[y/N]", "Aborted"])
send("")  # Default NO
read_until(["Select"])
send("0")
read_until(["Select option"])
# Visit [9] Firewall & Kernel Guide (press Enter on pause)
send("9")
read_until(["Press Enter"])
send("")
read_until(["Select option"])
# Quit cleanly
send("q")
read_until(["Exiting Raah-Daro menu."], timeout=3.0)
_, status = os.waitpid(pid, 0)
os.close(master)

with open(log_path, "wb") as f:
    f.write(transcript)
sys.exit(os.WEXITSTATUS(status) if os.WIFEXITED(status) else 1)
PY

# Strip ANSI CSI escape sequences into a clean readable transcript
sed -E 's/\x1B\[[0-9;?]*[A-Za-z]//g' "$OUT/session.log" | tr -d '\r' > "$OUT/transcript.txt"

# 2. Capture 80x24 tmux visual snapshots if tmux is available
if command -v tmux >/dev/null 2>&1; then
  SESS="rd_tui_snap_$$"
  tmux new-session -d -s "$SESS" -x 80 -y 24 \
    "$BIN menu --dir '$DATA_DIR' --env-file '$ENV_FILE' --panel-env '$PANEL_ENV' --no-color"
  sleep 1
  tmux capture-pane -t "$SESS" -p > "$OUT/tmux-main-80x24.txt"
  tmux send-keys -t "$SESS" "w" Enter
  sleep 0.6
  tmux capture-pane -t "$SESS" -p > "$OUT/tmux-wizard-80x24.txt"
  tmux send-keys -t "$SESS" "3" Enter
  sleep 0.6
  tmux send-keys -t "$SESS" "5" Enter
  sleep 0.6
  tmux capture-pane -t "$SESS" -p > "$OUT/tmux-mappings-80x24.txt"
  tmux send-keys -t "$SESS" "0" Enter
  sleep 0.4
  tmux send-keys -t "$SESS" "q" Enter
  sleep 0.4
  tmux kill-session -t "$SESS" 2>/dev/null || true
fi

# Assert zero panic / stack trace / runtime error in transcript
if grep -E "(panic:|runtime error:|goroutine [0-9]+ \[)" "$OUT/transcript.txt"; then
  echo "FAIL: runtime error or panic detected in TUI transcript!" >&2
  exit 1
fi

echo "saved $OUT/transcript.txt"
