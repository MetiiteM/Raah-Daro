# Raah-Daro (راه درو)

**Next-Generation Resilient Bidirectional Tunnel & Anti-Censorship Transport** — written in stdlib-first Go (with minimal vendored transport dependencies for QUIC and TLS fingerprint mimicry) and non-root systemd isolation.

## Key Features

- **Pinned Ed25519 SPKI mTLS 1.3 + Pairing**: Zero shared passwords; nodes pair once via short-lived `RD1-...` codes bound to TLS exporter keying material and pin peer Ed25519 identities.
- **Multi-Carrier Bidirectional Data Plane**: `tcp-tls`, `wss-tls` (WebSocket over TLS), and `quic-tls` (QUIC UDP) carriers with `smux`-style binary frame multiplexing, TCP + UDP forwarding, and PROXY protocol v2 support.
- **Continuous Health & Failover**: EWMA RTT, jitter, packet/retransmission loss scoring, dead-peer detection, graceful `drain`/`undrain`, and routing policies (`quality`, `weighted`, `failover_only`, `hybrid`, `pinned`).
- **Stealth & Anti-Probe Profiles**: `--stealth covert` / `--stealth decoy` (active-probe HTTP decoy defense, secret WebSocket path, SNI/Host camouflage, TLS ClientHello fragmentation & uTLS fingerprint mimicry).
- **Modular Opt-In Operational Stack** (enable only what you need; sidecars can be toggled or disabled anytime without affecting the tunnel Data Plane):
  - **Terminal Control Panel**: `rd` (always available locally)
  - **Web Monitoring & Management Panel**: Optional standalone `raah-daro-panel.service` on `127.0.0.1:8088` with Bearer token, optional interactive POST controls (`readonly` vs `interactive`), and optional RFC 6238 TOTP 2FA (`ssh -N -L 8088:127.0.0.1:8088 ...`).
  - **Telegram Alert Bot (Kharej)**: Optional standalone `raah-daro-bot.service` with offline alert queue, read-only status/policy commands, and instant toggle via `raah-daro bot enable`/`disable` or `rd`.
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
| Core Tunnel Daemon (`raah-daro.service`) | Always installed | `rd` (`[2]`) / `systemctl enable\|disable --now raah-daro` |
| Web Panel (`raah-daro-panel.service`) | Optional | Install the [panel unit](../deploy/raah-daro-panel.service) and configure it in the menu |
| Panel Interactive Controls (`POST /api/v1/*`) | Opt-in (`false` unless selected) | `RAAH_DARO_PANEL_CONTROLS=true\|false` or `menu -> [6] -> [5]` |
| Telegram Alert Bot (`raah-daro-bot.service`) | Optional & disabled by default | `menu -> [7]` or `raah-daro bot init` + `bot enable\|disable` |
| Xray / 3x-ui Sync (`integrate`) | On-demand only (never auto-runs) | `menu -> [5]` or `raah-daro integrate` |

---

## Installation

Use the [Bash installer](../install.sh) from the current source tree. The public one-liner is in the [README](../README.md#quick-start). Use a matching installer and binary from the same verified release.

For a private repository, copy the script from an authenticated checkout to the server. Run these commands in a root Bash shell with a short-lived, read-only Contents token. The token is passed only to the installer.

```bash
read -rsp 'GitHub token: ' token && echo
GH_TOKEN="$token" bash install.sh --repo MetiiteM/Raah-Daro
unset token
```

The repository defaults to `MetiiteM/Raah-Daro`. Override it with `RAAH_DARO_REPO` or `--repo`. Use `--version TAG` for a specific release. For an independent integrity check, pass a trusted 64-character digest with `--sha256`. A release checksum alone only checks consistency with the downloaded manifest.

The installer creates the service account, state directory, environment file, and hardened daemon unit. It preserves existing settings. Use `--no-menu` for unattended installation. Configure and pair the node before enabling the daemon. Additional units are available under [deploy](../deploy/).

### Maintenance

For [supervised ingress](GRACEFUL_UPDATES.md), follow its dedicated procedure. In regular mode, back up the node and plan for a daemon restart before upgrading. Updates restart an active daemon and leave an inactive one stopped. A successful restart command alone does not establish end-to-end connectivity. Check the node and traffic after updating. Restart optional standalone services separately if needed.

```bash
sudo bash install.sh update
sudo rd status --dir /var/lib/raah-daro
```

- `sudo bash install.sh rollback` swaps the binary with its saved predecessor. It does not restore configuration or data.
- `sudo bash install.sh uninstall` removes the managed daemon unit, binary, saved predecessor, and alias. It retains the account, configuration, and state. Stop and remove any optional services using the binary first.
- For offline updates, supply `update --offline FILE` with the matching `SHA256SUMS` beside the binary or pass `--sha256 HEX`.
- The [Python-based installer](../scripts/quick-install.sh) remains available for operators who need forwarding probes during updates. Its flags differ from those of the root installer.

---

## Interactive Terminal Control Panel (`rd`)

Open the menu in a root SSH session with the command below. Use `sudo rd` from an administrator account.

```bash
rd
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

For [named tunnels](TUNNELS.md#tcp-resume), use TCP/TLS only. For legacy mappings, experimental TCP resumption is enabled with `raah-daro daemon --resume-tcp`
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

On the new server, install with `--no-menu`, then follow the [backup and restore procedure](../deploy/README.md). Review environment files before restoring them to a different host.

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

## Operator interface

The web panel supports Persian (RTL) and English (LTR). Use the language control on the sign-in page or in the sidebar. Numeric readings, endpoint names and codes retain their left-to-right order.

- **Dashboard** displays the selected route and aggregate tunnel traffic. CPU, memory and disk refer to the local Linux host. Disk usage covers the filesystem containing the panel data directory. CPU needs two readings at least one second apart. A dash indicates missing data. The small charts retain the last 45 session samples and reset on sign-out. Use Monitor for saved traffic history.
- **Tunnels** filters by name. Logs opens Monitor with that name as a text filter. An empty result only means the visible log batch contains no match.
- **Servers** lists previously paired nodes with management grants. Inspect fetches shared profiles. Starting or stopping a profile requires delegated write access and confirmation with the current revision. Stopping can disconnect users. Server enrollment remains a separate operation.
- **Link test** displays overall progress, direct and reverse probe stages, and elapsed time. A running row indicates an active test, not a measured percentage. Each row clock begins when this tab first sees Testing. A missing duration remains unknown. Download and upload are relative to the dialer. Gaming ranks healthy zero-loss results by RTT plus jitter. Stability compares loss, then jitter and RTT.
- **Monitor** provides event and service logs, filters, pause and history. **Settings** includes diagnostics, access, notifications, proxy, backup and system management.

In the SSH menu use T for connection testing, W for web panel management, B for backups, D for dashboard and H for health. G and U open graceful setup and update controls. Numeric shortcuts remain available.

### First connection and port changes

1. Choose **New tunnel** on the first panel. Review the role and endpoint, save the profile and copy the setup link. Treat the link as a secret.
2. Import the link on the other panel. Keep the setup windows open to see the connection state on both hosts. In SSH, the equivalent starting points are **1** for setup and **2** for import.
3. Once connected, choose **Configure service** for a port-forwarding profile. Verify the application through its listener. A connected peer alone does not confirm that a backend is reachable.

Use **Add row** or paste one mapping per line in **Bulk add**. For example, the following listeners accept only local connections.

```text
127.0.0.1:8082=127.0.0.1:82
127.0.0.1:8083=127.0.0.1:83
```

Review additions, removals and destination changes before applying. Resolve duplicate listeners and wildcard conflicts first. Changing an existing destination or removing a listener can interrupt sessions. If another operator saved changes, reopen the editor and review the latest configuration.

### Reading link tests

The estimate needs at least two timed results. It can change as slower probes finish. Compare the same protocol and direction under similar conditions. The panel keeps up to eight result summaries in browser storage for this origin when available. They are local to that browser profile. Use **Clear history** on a shared device.

### TCP session recovery and rollback

For TCP-only TCP/TLS profiles, explicitly enable Resume on both ends when you need session recovery. Use `--resume-tcp` on the peer daemon and set `RAAH_DARO_ROLLOUT_RESUME_TCP=1` in the supervisor environment before starting its direct workers. Default installations keep Resume off. Profiles carrying UDP and Layer 3 profiles are excluded. Negotiation and an available healthy path are required. A worker restart cannot recover an in-memory stream.

The updated graceful readiness check runs in the supervisor. Replacing only the worker binary leaves the previous check in place. Plan the supervisor upgrade separately. A new worker must be UP. For an identical still-running draining worker, degraded health can be accepted only with recent and progressing peer status plus sustained successful service probes. Stale status, failed probes and expired leases still block promotion.

For a bounded diagnostic session set `RD_TRACE_STREAMS=1` before starting the supervisor and workers. Match the client port in RD_RELAY to its worker port, then match that port with RD_STREAM client_port. Track the process-local flow across attach and reattach events and match the opaque path tag to RD_PATH. Use the process and time window as part of the match because ports can be recycled. Logs include connection metadata. Restrict access and disable tracing after the test.
