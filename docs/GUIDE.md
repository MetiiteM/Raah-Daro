# Raah-Daro (راه درو)

**Next-Generation Resilient Bidirectional Tunnel & Anti-Censorship Transport** — written in stdlib-first Go (with minimal vendored transport dependencies for QUIC and TLS fingerprint mimicry) and non-root systemd isolation.

## Key Features

- **Pinned Ed25519 SPKI mTLS 1.3 + Pairing**: Zero shared passwords; nodes pair once via short-lived `RD1-...` codes bound to TLS exporter keying material and pin peer Ed25519 identities.
- **Multi-Carrier Bidirectional Data Plane**: `tcp-tls`, `wss-tls` (WebSocket over TLS), and `quic-tls` (QUIC UDP) carriers with `smux`-style binary frame multiplexing, TCP + UDP forwarding, and PROXY protocol v2 support.
- **Continuous Health & Failover**: EWMA RTT, jitter, packet/retransmission loss scoring, dead-peer detection, graceful `drain`/`undrain`, and routing policies (`quality`, `weighted`, `failover_only`, `hybrid`, `pinned`).
- **Stealth & Anti-Probe Profiles**: `--stealth covert` / `--stealth decoy` (active-probe HTTP decoy defense, secret WebSocket path, SNI/Host camouflage, TLS ClientHello fragmentation & uTLS fingerprint mimicry).
- **Modular Opt-In Operational Stack** (enable only what you need; sidecars can be toggled or disabled anytime without affecting the tunnel Data Plane):
  - **Terminal Control Panel**: `sudo raah-daro menu` (always available locally)
  - **Web Monitoring & Management Panel**: Optional standalone `raah-daro-panel.service` on `127.0.0.1:8088` with Bearer token, optional interactive POST controls (`readonly` vs `interactive`), and optional RFC 6238 TOTP 2FA (`ssh -N -L 8088:127.0.0.1:8088 ...`).
  - **Telegram Alert Bot (Kharej)**: Optional standalone `raah-daro-bot.service` with offline alert queue, read-only status/policy commands, and instant toggle via `raah-daro bot enable`/`disable` or `raah-daro menu`.
  - **AES-256-GCM Encrypted Backups & Migration**: Single-file `.rdbak` archives + single-command restore.

## Dependencies & Versioning

Core logic (multiplexing, health scoring, pairing, web panel, TUI, backups, Ed25519 release signing) uses the Go standard library only. Two direct external modules are required in [go.mod](../go.mod) and vendored in `vendor/` for offline builds (`make build` runs with `-mod=vendor`, requiring Go 1.26+):
- `github.com/quic-go/quic-go` (`v0.65.0`): implements the native QUIC mTLS 1.3 UDP carrier (`quic://`).
- `github.com/refraction-networking/utls` (`v1.8.2`): implements browser TLS ClientHello fingerprint mimicry (`--tls-fingerprint`) for anti-censorship stealth.
- Indirect dependencies pulled by those two modules: `golang.org/x/crypto`, `golang.org/x/net`, `golang.org/x/sys`, `github.com/andybalholm/brotli`, `github.com/klauspost/compress`.

Release versions follow git tags (e.g. `v0.8.1`), with the root [VERSION](../VERSION) file acting as the canonical fallback when building outside a git repository.

---

## Modular Components & Optional Activation

| Component | Default State | How to Enable / Disable Anytime |
|---|---|---|
| Core Tunnel Daemon (`raah-daro.service`) | Always installed | `sudo raah-daro menu` (`[2]`) / `systemctl enable\|disable --now raah-daro` |
| Web Panel (`raah-daro-panel.service`) | Optional (`--skip-panel` skips) | `install.sh --panel-mode readonly\|interactive` or `menu -> [6]` |
| Panel Interactive Controls (`POST /api/v1/*`) | Opt-in (`false` unless selected) | `RAAH_DARO_PANEL_CONTROLS=true\|false` or `menu -> [6] -> [5]` |
| Telegram Alert Bot (`raah-daro-bot.service`) | Optional & disabled by default | `menu -> [7]` or `raah-daro bot init` + `bot enable\|disable` |
| Xray / 3x-ui Sync (`integrate`) | On-demand only (never auto-runs) | `menu -> [5]` or `raah-daro integrate` |

---

## Quick Start (`git clone` -> One-Command Setup)

```bash
git clone https://github.com/MetiiteM/Raah-Daro.git raah-daro
cd raah-daro
sudo ./install.sh
```

`install.sh` never runs `curl | bash`, never mutates `iptables`/`ufw`, and never changes `sysctl` silently. It handles:
1. Building from source cleanly (or using a supplied/local `./bin/raah-daro` or `--bin <path>`).
2. Creating non-root system user `raah-daro:raah-daro`, `/var/lib/raah-daro` (`0700`), and `/etc/raah-daro` (`0750`).
3. Installing hardened systemd units (`raah-daro.service`, `raah-daro-panel.service`, `raah-daro-bot.service`, `raah-daro@.service`).
4. Guiding you through:
   - **Fresh Iran (`primary`)** setup (`init`, `daemon.env`, optional pairing, optional loopback Web Panel + token)
   - **Fresh Kharej (`secondary`)** setup (`init`, `daemon.env`, pairing join)
   - **Migrate / Restore** from an encrypted `.rdbak` backup archive
   - **Upgrade Binary & Units Only** cleanly preserving existing state

Non-interactive example:
```bash
sudo ./install.sh --mode restore --backup /root/node.rdbak --yes
```

### Verified Remote Install & Signed Updates (`setup.sh` / `update.sh`)
Remote bootstrap (`setup.sh`) and upgrades (`update.sh`) never hardcode server addresses, reject plain HTTP and unencrypted `git://` remotes, and fail closed without modifying disk on any verification error:
- Configure `RAAH_DARO_RELEASE_URL` (`https://` only), `RAAH_DARO_VERSION`, and a locally provisioned Ed25519 public key (`RAAH_DARO_SIGNING_PUBKEY`, default `/etc/raah-daro/release-signing.pub`) via environment variables or `/etc/raah-daro/update.env` (see [deploy/update.env.example](../deploy/update.env.example)).
- Both scripts verify the archive SHA-256 and invoke `raah-daro update verify` / `raah-daro update apply` (`internal/update`) to verify the Ed25519 release manifest and apply atomic swaps with automatic rollback.
- Optional source upgrades (`./update.sh --mode source --ref <signed-tag>`) require an `https://` or `ssh://` remote and a cryptographically verified git tag (`git verify-tag`).

---

## Interactive Terminal Control Panel (`raah-daro menu`)

Run at any time on an installed node:

```bash
sudo raah-daro menu
```

| Option | Capabilities |
|---|---|
| `w` | **Guided First-Run Setup Wizard** (step-by-step: identity → pair → endpoints → ports/panel; highlighted automatically on fresh nodes) |
| `1` | Node identity initialization, pairing (`listen` / `join` / `decode`), list/revoke peers |
| `2` | `daemon.env` configuration wizard, start/stop/restart systemd service, redacted logs & journalctl |
| `3` | Live tunnel status, active paths & backoff state, `doctor --strict`, path events |
| `4` | Routing mode (`quality`/`weighted`/`failover_only`/`hybrid`/`pinned`), pin/unpin, drain/undrain, toggle carriers |
| `5` | Port mappings (`tcp`/`udp`/`proxy-v2`) & read-only Xray / 3x-ui discovery + `mappings.json` sync |
| `6` | Web Panel token rotation (`panel.env`), RFC 6238 TOTP 2FA setup, SSH tunnel command, service control |
| `7` | Telegram Alert Bot configuration (`0600 bot.yaml`), `getMe` check, alert queue depth, service control |
| `8` | AES-256-GCM `.rdbak` backup creation, verification & safe stop/restore/start migration |
| `9` | Read-only UFW / iptables port hints & TCP BBR kernel tuning guide |

---

Hybrid routing is opt-in. It uses the same immediate failure handling as
`failover_only`. While a backup still carries traffic, voluntary return waits
for the primary to stay UP with fresh bidirectional probe evidence for
`recovery.warmup_duration`. Existing per-flow stream-open fallback still applies.

Experimental TCP resumption is enabled with `raah-daro daemon --resume-tcp`
on both paired nodes. It negotiates on TCP/TLS and WSS and leaves the existing
forwarding protocol in use with older peers. A detached TCP mapping can
reattach to the same peer for up to 30 seconds while both application sockets
remain open. Each direction keeps one unacknowledged frame of up to 64 KiB
and discards frames already delivered. The small window is intended for
resilience testing and limits bulk throughput on high-RTT links.

In hybrid mode, a TCP/TLS stream with pending data can reattach early when
path health reports a sustained fault and a recent forwarding check confirms
that a WSS path to the same peer is ready. If the WSS handshake fails, the
stream continues to use its normal acknowledgement timeout and retry behavior.

`GET /v1/paths` reports `resume_ready` after a successful forwarding check on
WSS. `GET /v1/mappings` reports `resumed_streams`, `max_resume_ms` from
detachment to fresh inbound data, and `max_resume_gap_ms` between inbound
data samples around a resume.

The link-test panel and CLI can preview a complete IPv4 range without any
network requests to a peer. For example,
`raah-daro linktest spoof-scan --preview --candidates 198.51.100.0/24 --json`
reports the distinct input addresses, candidate addresses, and active test
limit. A completed scan reports receiver observations and the timings of
the authenticated control exchanges. The control exchanges do not measure
the return direction of the data path. The panel can export the last completed
report as JSON, including after a subsequent test is cancelled. Opening a saved
report in the panel is a local file operation.

## Server Migration (Backup & Restore)

On the old server:
```bash
export RAAH_DARO_BACKUP_PASSPHRASE="your-strong-passphrase"
sudo -E raah-daro backup create --dir /var/lib/raah-daro --out /root/node-backup.rdbak
tar -czf /root/node-env.tar.gz -C /etc/raah-daro daemon.env panel.env 2>/dev/null || true
```

On the new server after cloning `raah-daro`:
```bash
sudo ./install.sh --mode restore --backup /root/node-backup.rdbak --config-backup /root/node-env.tar.gz
```

---

## Accessing the Web Panel Safely

By default `raah-daro-panel` binds strictly to `127.0.0.1:8088` and requires a Bearer token (`RAAH_DARO_PANEL_TOKEN` in `/etc/raah-daro/panel.env`). Forward port `8088` over SSH from your PC:

```bash
ssh -N -L 8088:127.0.0.1:8088 root@<SERVER_IP>
```

Then open `http://127.0.0.1:8088/` in your browser. The web panel interface is Persian (RTL) with English technical identifiers (`RTT`, `EWMA`, `Loss`, `TLS`, `PROXY v2`) and supports dark/light themes as well as English toggle.

---

## Development, Testing & Advanced Operations

```bash
make check       # go fmt, go vet, and full unit/integration test suite
make test-race   # run full suite with race detector
make build       # compile ./bin/raah-daro
sudo make soak   # run isolated Linux network namespace soak harness
```

For manual CLI deployment, Ed25519 signed updates (`raah-daro update`), isolated Nginx `conf.d` reverse proxy snippets, and Telegram Bot details, see [deploy/README.md](../deploy/README.md).
