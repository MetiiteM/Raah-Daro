# Changelog

All notable changes to Raah-Daro are documented in this file.

## v1.1.1 — Security Scrub, Mutual Ed25519 Bootstrap, Real TLS Coordinator & Panel Polish

### Security & Critical Fixes
- **OpSec IP Scrub**: Replaced all hardcoded production server IPs with RFC 5737 documentation IPs (`203.0.113.10`, `198.51.100.20`) across tests and `web/static/index.html` (zero remaining matches).
- **Mutual Ed25519 Trust in 1-Step `rd://` Setup (`internal/setuplink/bootstrap.go`, `bundle.go`)**:
  - Embedded a short-lived, single-use 128-bit bootstrap token (stored only as SHA-256 hash on Iran in `bootstrap_tokens.json`) inside v2 `rd://` links.
  - Added pinned TLS 1.3 bootstrap exchange (`StartBootstrapListener` / `ExchangeBootstrap`) verifying proof-of-possession of Kharej's Ed25519 client certificate, atomically burning the token, pinning Kharej in Iran's `peers.json`, and binding Iran's pending tunnel profile from `pending-peer` to Kharej's real `NodeID` (never self `NodeID`).
- **Direct Mode & Dedicated Kharej Manual Setup (`internal/setuplink/bundle.go`, `internal/menu/menu_v11.go`)**:
  - Added `ForceEndpointHost(endpoint, newHost)` so inverting `direct -> reverse` on Kharej always binds `0.0.0.0:<port>`.
  - Fixed `runSetupIran` Direct mode prompts/target IP and replaced the broken `runSetupIran` redirect inside `runSetupKharej` with a dedicated `runSetupKharejManual` flow using proper `secondary` role and direction semantics.
- **Encrypted TLS 1.3 Coordinator & Real Multi-Sample Benchmarks (`internal/linktest/coordinator.go`, `internal/panel/handlers_coordinator.go`)**:
  - Wrapped coordinator control channel in ephemeral TLS 1.3 with SHA-256 certificate pin inside `RD-TEST1|<host>|<port>|<token>|<pin>`.
  - Upgraded `probeProtocolReal` to execute real multi-sample ping/jitter/loss + throughput bursts via `linktest.Run`.
  - Replaced hardcoded `icmp` skip with runtime raw-socket privilege detection (`canProbeRawICMP`).
  - Added mutex protection around concurrent `enc.Encode` calls in `JoinCoordinator`.
  - Added `resolveCoordinatorPublicHost` so the Web Panel never emits `0.0.0.0` in `RD-TEST1|` join codes.
- **Web Panel Polish (`internal/tunnels/status.go`, `web/src/js/05-managed.js`, `05c-coordinator.js`, `05-mappings-system-settings.js`, `web/static/*`)**:
  - Populated `PeerIP`, `RetransmitPct` (from `best.RetransRate * 100`) live in `summarize()` and rendered direction, peer IP, uptime, and retransmit % on tunnel cards.
  - Wired `"Create Tunnel with Winner"` to open the `+ New Tunnel` modal pre-filled with winning `protocol`, `direction`, `preset`, and `tcp_mss_clamp`.
  - Replaced raw browser `confirm()` on tunnel edit with a structured `"Review Changes"` old-vs-new field diff modal.
  - Rebuilt `web/static/app.js` from 11 modules (`259428 -> 223033 bytes`).

## v1.1.0 — UX, Architecture & Dual-Sync Foundation Reset

### Added
- **Iran-Hosted Dual-Side Connection Test Coordinator (`internal/linktest/coordinator.go`)**:
  - Iran always hosts the temporary coordinator (`RD-TEST1|<host>|<port>|<token>`) with a single copyable join command (`rd test join '...'`).
  - Strictly separated **Phase A — Reverse** (Kharej dials Iran) and **Phase B — Direct** (Iran dials Kharej) suites across all 10 transports (`icmp` gracefully skipped when unprivileged).
  - Live snapshot streaming to both Iran and Kharej simultaneously (CLI and Web Panel SSE endpoint `/api/v1/linktest/coordinator/stream`).
  - `BEST SETTINGS` summary with separate Reverse/Direct winners, Path MTU, recommended TCP MSS clamp, preset, and heartbeat.
- **Unified v2 `rd://` Setup Link (`internal/setuplink/bundle.go`)**:
  - Checksummed `rd://` envelope embedding the originating node's Ed25519 identity metadata (`node_id`, `fingerprint`, `role`, `public_key`), tunnel direction, transport, endpoints, mappings (`|`), `l3tun`, quota, and MTU/MSS tuning.
  - Silent Ed25519 identity initialization (`EnsureIdentity`) and automatic peer pinning (`ApplyBundle`) — zero manual pairing step required.
  - Full backward compatibility with v1 bare-profile `rd://` links.
  - New CLI one-liner: `sudo rd addtunnel 'rd://...'`.
- **Clean 3-Entry CLI Menu (`internal/menu/menu_v11.go`, `menu.go`)**:
  - Top-level menu simplified to **`[1] Setup Iran`**, **`[2] Setup Kharej`**, **`[3] Manage`**, **`[0] Exit`**.
  - `[1] Setup Iran`: Reverse/Direct -> Quick/Custom -> Transport (10 carriers + L3 TUN) -> saves directly to `tunnels.yaml` -> prints one `rd://` link + scannable UTF-8 QR code.
  - `[2] Setup Kharej`: 1-step `rd://` link sync or manual custom setup.
  - `[3] Manage`: flat menu for Tunnels, Connection Test, Web Panel, Local Proxy, Backup & Restore, and Advanced (including non-destructive `daemon.env` -> `tunnels.yaml` migration helper).
- **Web Panel Redesign (`web/static/index.html`, `web/static/style.css`, `web/src/js/05c-coordinator.js`)**:
  - Tunnels tab promoted to a clean card-first `tunnels.yaml` workspace (`#managed-box` and `#profile-monitor` visible at top by default).
  - Legacy engineering tables (`Port Mappings`, `Routing Policy`, `Local Proxy`, `10-Carrier Grid`, `Active Paths`) moved into a collapsed `Advanced / Diagnostics` drawer.
  - Connection Test tab now features the Iran-hosted Coordinator & Kharej Join cards with live dual-synced Reverse/Direct tables and `BEST SETTINGS` winner card.
  - Panel `GET /api/v1/tunnels/link` upgraded to emit v2 `rd://` bundle + SVG QR data URI (`qr_data_uri`).
- **Dual-Side Telemetry Fields (`internal/tunnels/status.go`)**:
  - Added optional `peer_ip`, `peer_role`, `peer_version`, `retransmit_pct`, and `uptime_sec` fields to tunnel status snapshots.

### Fixed
- Upgraded `internal/menu` test coverage with `menu_v11_test.go`, `internal/setuplink/bundle_test.go`, `internal/linktest/coordinator_test.go`, and `internal/panel/handlers_coordinator_test.go`.

## v1.0.3
- Role-aware setup wizard (`Reverse` / `Direct` / `Advanced`) with pre-flight port-collision validation and host bind probe.
- Systemd restart-burst protection (`StartLimitIntervalSec=60`, `StartLimitBurst=5`) synced across `deploy/raah-daro.service`, `install.sh`, and `scripts/quick-install.sh`.
- Actionable Web Panel offline diagnostic card (`GET /api/v1/diagnostics/offline`).
- Graceful `icmp` linktest `SKIPPED` handling and fixed `split-http` GET-before-POST session registration race (`TestDurationSaturationMode`).

## v1.0.2
- Completed panel systemd auto-unit, Local Proxy & `rd://` UI/API, `icmp` linktest metadata, and fixed lost policy-change wakeup race in `PathManager.runConnector`.
