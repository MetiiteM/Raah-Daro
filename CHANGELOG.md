# Changelog

All notable changes to Raah-Daro are documented in this file.

## v2.0.3

- Add optional Blue/Green TCP ingress, live worker health, bounded drain and a health gate for upgrade and rollback. Existing installations keep their regular service until an operator explicitly changes mode.
- Add setup and update controls in the panel and terminal. A staged installer operation can request one short-lived approval.
- Use two sessions by default for supervised direct TCP/TLS balance profiles. Preserve explicit pool settings. Named TCP/TLS profiles support negotiated resume on compatible peers. Resume is optional and can reduce bulk throughput.
- Verify both Linux architectures, release manifests and installer contents before publication. The release build uses the commit timestamp.

- Doctor now reports per-profile health in the CLI, daemon API and web panel. It distinguishes incomplete pairing, quota pauses, disabled profiles, stale samples and remote-only mappings. The requesting client reports version differences with the daemon.
- Status and periodic summaries display named tunnel counts separately from legacy path-manager counters. The panel lists failures first and shows localized hints.

- Coordinator Quick runs echo checks without throughput transfers. Standard and Deep report the average over the entire measured transfer. Partial speed tests show a reason and cannot win a recommendation.
- The coordinator now selects a direction and preset together. The menu and web panel use the same winner. Cancelling closes pending control connections and discards late updates from previous runs.

- Repair an existing pending profile from the tunnel menu or `rd link repair` using a verified, already paired identity. Duplicate imports are rejected before the exchange. Existing revoked or conflicting peer records block the operation.
- The root installer coordinates updates and rollbacks across active daemon, panel and bot units using the installed binary. It checks process stability and restores the previous binary if a restart or health check fails.

- Setup Iran now asks for the pairing address separately from the tunnel target in direct mode. Both directions request a live pairing endpoint. The menu and panel report setup failures instead of silently producing incomplete online links.
- Pairing checks the named profile before consuming the one-time token. A failed profile update after peer registration reports partial completion and requires a new link.
- An enabled profile awaiting pairing retains its existing error state and exposes the optional status reason `pending_peer`. Existing offline imports remain supported.

## v2.0.2 — Live Test Fixes: Panel Provisioning, 1-Click CAP_NET_RAW, Resilient SSE & Sustained Speed

### Fixed & Added
1. **Auto-Provision `raah-daro-panel.service` (`internal/panel/provision.go`, `internal/menu/manage.go`)**:
   - `[3] Manage -> [3] Web Panel -> [1] Enable / Restart Panel Service` now idempotently initializes `panel-config.json`, `/etc/raah-daro/panel.env`, and `/etc/systemd/system/raah-daro-panel.service` (with `CAP_NET_RAW CAP_NET_ADMIN`), reloads/restarts systemd, and prints the full clickable URL, username, and generated password.
2. **1-Click `CAP_NET_RAW` & `CAP_NET_ADMIN` Enablement (`internal/ops/caps.go`, `internal/panel/handlers_v2.go`, `internal/menu/manage.go`)**:
   - Added `CheckRawCapabilities()` and `EnableRawCapabilities(binaryPath, unitPaths)` + `EnsureUnitRawCapabilities`.
   - Exposed in CLI (`[3] Manage -> [7] System` + inline prompt in Connection Test) and Web Panel (`Settings -> Backup & System` button calling `POST /api/v1/system/capabilities` with live `ENABLED`/`MISSING` badge).
3. **Resilient Live Dual-Sync SSE + Polling Fallback (`web/src/js/01-core.js`, `02-views.js`, `internal/panel/server.go`, `handlers_coordinator.go`)**:
   - Registered `GET /api/v1/test/status`, flushed SSE headers/comments immediately with `X-Accel-Buffering: no`.
   - Fixed secret base-path URL resolution (`apiURL`), added `{ withCredentials: true }`, immediate status fetch on tab open, and automatic `1000ms` polling fallback if SSE drops while active.
4. **Selectable Test Depth & Direction Scope (`internal/linktest/coordinator.go`, `handlers_coordinator.go`, CLI, Web Panel)**:
   - Added `Depth` (`quick`: 3 pings / no speed, `standard`: 6 pings / 3s speed, `deep`: 10 pings / 6s speed) and `DirectionScope` (`both` | `reverse` | `direct`), forwarded to Kharej in `run_reverse` wire messages.
5. **Real Sustained Speed, Zero Contradictory `DOWN` Scores & Richer Table (`coordinator.go`, `coordinator_render.go`, `02-views.js`)**:
   - Replaced artificial `512 KB` payload ceiling with `64 MB` safety ceiling + true time-bounded streaming (`SpeedDuration`).
   - Enforced `Score = 0` invariant on `DOWN`/`SKIPPED` and classified ping-ok/speed-timeout as `UNSTABLE` with clear reason.
   - Added `Iran <-> Kharej` IPs, `Depth`, `Scope`, `Elapsed`, `UP/DOWN` legend, and `NOTE / REASON` column.
6. **Asymmetric / Fake-TCP Visibility (`setup.go`, `02-views.js`, `coordinator.go`)**:
   - Labeled `asymmetric-quic` as `asymmetric-quic (Fake-TCP / Asymmetric Spoof)` with `wire_profile` (`fake-tcp` | `udp`) selector in Web Panel `+ New Tunnel` modal, and explicit `needs CAP_NET_RAW` reason when skipped.

### Verified
- Added `TestProvisionPanelServiceCreatesConfigEnvAndUnit`, `TestEnsureUnitRawCapabilitiesIdempotent`, `TestDepthAndDirectionScopePresets`, `TestRendererShowsIPsDepthLegendAndNoteColumn`, and `TestV2TestStatusDepthAndCapabilities`.

## v2.0.1 — Hotfix: Auto-Preserve Data Ownership & Ignore Stale `daemon.env` Flags

### Fixed
- **Root-to-`raah-daro` Ownership Bug (`internal/tunnels/own_unix.go`, `history.go`, `internal/setuplink/bootstrap.go`, `cmd/raah-daro/cmd_operator.go`, `internal/menu/setup.go`, `manage.go`)**:
  - When `sudo rd` or `sudo rd addtunnel` wrote `tunnels.yaml`, `tunnels.yaml.bak`, `peers.json`, or `bootstrap_tokens.json` as `root`, the non-root `raah-daro` systemd daemon failed with `permission denied`.
  - `tunnels.ReplaceFile`, `saveBootstrapLocked`, `runAddTunnel`, `runSetupIran`, `runSetupKharej`, and `manageTunnels` import now automatically preserve the data directory's non-root ownership (`raah-daro:raah-daro`).
- **Stale `daemon.env` Flags Ignored When `tunnels.yaml` Exists (`cmd/raah-daro/cmd_daemon.go`)**:
  - Upgrading from v1 left old colliding flags (e.g. duplicate `TCP/8252`) in `/etc/raah-daro/daemon.env`, crash-looping the daemon before reading `tunnels.yaml`.
  - When `tunnels.yaml` is present, legacy listener/connect flags are now ignored with a clear notice so `tunnels.yaml` is truly the sole source of truth.
- **Optional `EnvironmentFile` & Updated Error Hints (`deploy/raah-daro.service`, `install.sh`, `scripts/quick-install.sh`, `cmd_daemon.go`)**:
  - Changed `EnvironmentFile=-/etc/raah-daro/daemon.env` (optional) across all three files so removing `daemon.env` never blocks systemd startup.
  - Replaced obsolete `[2] Service & Endpoints` daemon error hints with `[1] Setup Iran` / `[2] Setup Kharej`.

## v2.0.0 — Clean-Slate Rebuild (Unified Engine, 5-File CLI & Featherweight 49 KiB Web Panel)

### Highlights
- **Purged 22,800+ net lines of legacy UI/config debt** across Phases 1–3 (`v2.0.0-alpha.1` -> `v2.0.0-alpha.2` -> `v2.0.0`), keeping all **10 transports + `l3tun` + Ed25519 mTLS 1.3** core intact.
- **Single Source of Truth (`tunnels.yaml`) & Unified Setup Link (`rd://...`)**: Atomic validation, `.bak` backup, `RestoreBackup`, `DiffProfile`, daemon-hosted TLS 1.3 bootstrap RPC (`ensure_bootstrap`) with path-normalized hot-reload, real `VerifyTunnelHandshake` root-cause diagnostics, and standalone non-destructive `rd migrate`.
- **Clean 5-File Terminal CLI (`sudo rd`)**: Distinct amber/emerald/cyan identity with compact 3-line status strip, 3-entry main menu (`[1] Setup Iran`, `[2] Setup Kharej`, `[3] Manage`), flat operational submenu, role-aware Tunnels manager, `rd doctor --mask`, and in-place ANSI `CoordinatorRenderer` (zero duplicate table spam).
- **Brand-New Featherweight Offline-Safe Web Panel (`49.32 KiB` HTML+CSS+JS)**:
  - Distinct obsidian/carbon aesthetic (`#0B0D12` / `#131720`) with Amber (`#F59E0B`), Emerald (`#10B981`), and Cyan (`#06B6D4`) signal accents.
  - 100% self-hosted (`vazirmatn.woff2`, zero external CDNs), flawless Persian RTL / English LTR toggle, desktop sidebar + mobile bottom bar, zero `innerHTML`, zero orphaned DOM IDs.
  - Live-enriched `GET /api/v1/tunnels` merging `tunnels.yaml` profiles with runtime telemetry (`state`, `peer_ip`, `rtt`, `jitter`, `loss`, `retransmit_pct`, `up`, `down`, `used_bytes`, `quota_gb`, `uptime_sec`).
  - 4 clean views: **Dashboard**, **Tunnels** (card-first grid, `+ New Tunnel`, `Import rd://` w/ live handshake badge, `Share rd:// & QR`, `Edit` w/ `dry_run=true` diff review modal, Start/Stop, Delete), **Connection Test** (Iran coordinator + Kharej join + SSE dual Reverse/Direct tables + `BEST SETTINGS` winner pre-fill), and **Settings & Doctor** (Doctor w/ masked copy, Local Proxy, Access & Security, Backup & System).

### Verified
- Added `TestListTunnelsV2MergesLiveTelemetry`, `TestNoOrphanedDOMIDs`, `TestNoLegacyOrExternalCDNInStatic`, and zero-`innerHTML` enforcement in `web/web_test.go`.

## v2.0.0-alpha.2 — Phase 2: Clean-Slate Terminal CLI (`sudo rd`) with Distinct Raah-Daro Identity

### Removed
- Deleted all remaining legacy CLI menu bloat from `internal/menu/`: `menu_identity.go`, `menu_routing.go`, `menu_service.go`, `menu_v11.go`, `menu_ops.go`, `menu_panel.go`, `envfile.go`, `operator.go`, `prompt_helpers.go`, `systemd.go`, `tunnels_ui.go`, `ui.go`, `migrate.go`, plus obsolete legacy menu tests (`catalog_test.go`, `menu_safety_test.go`, `menu_test.go`, `menu_v11_test.go`).

### Added (Clean 5-File Architecture)
- **`internal/menu/compat.go`**: Minimal compatibility shims (`DaemonArgs`, `ValidateDaemonArgsPorts`, `ProbeLocalBindAvailability`, `ProbeEndpointPortFree`, `MigrateLegacyDaemonEnv`, `ServiceRunner`/`SystemdRunner`).
- **`internal/menu/theme.go`**: Distinct **Raah-Daro v2** obsidian/amber/emerald/cyan terminal palette (`NoColor` fallback), role pills (`IRAN / PRIMARY`, `KHAREJ / SECONDARY`, `UNCONFIGURED`), compact 3-line status strip, and crisp prompts.
- **`internal/menu/menu.go`**: Clean 3-entry main menu (`[1] Setup Iran`, `[2] Setup Kharej`, `[3] Manage`, `[0] Exit`).
- **`internal/menu/setup.go`**:
  - **`[1] Setup Iran`**: 4-step guided flow (`Direction` -> `Quick/Custom` -> `10 Transports + L3 TUN` -> `Endpoint & Live Port Probe`), atomic `tunnels.SaveAtomic`, daemon-hosted bootstrap via `EnsureDaemonBootstrap`, and ONE `rd://` link + `sudo rd addtunnel` + UTF-8 QR.
  - **`[2] Setup Kharej`**: 1-step `rd://` sync (reciprocal Ed25519 trust + inverted `ForceEndpointHost`) and dedicated `secondary`-role Manual setup, both verified immediately via `tunnels.VerifyTunnelHandshake`.
- **`internal/menu/manage.go`**: Flat `[3] Manage` submenu with `[1] Tunnels` (numbered table, role-aware add, import `rd://`, edit with diff preview, verify handshake, logs, atomic delete), `[2] Connection Test` (in-place ANSI `CoordinatorRenderer` + winner pre-fill), `[3] Web Panel`, `[4] Local Proxy`, `[5] Doctor & Diagnostics` (`[m]` IP-masked report), `[6] Backup & Restore` (`.rdbak`), and `[7] System` (`rd migrate`, BBR/Xray hints, service controls/logs).

### Verified
- Added `internal/menu/menu_v2_test.go` covering the 3-entry status strip, `Setup Iran` (reverse & direct), `Setup Kharej` (`rd://` import + manual), role-aware add, IP-masked doctor export, in-place ANSI renderer, and idempotent `MigrateLegacyDaemonEnv`.

## v2.0.0-alpha.1 — Phase 1: Legacy Purge, Unified Engine, In-Place Dual-Sync Test & Clean v2 API

### Removed (Legacy Debt Purge)
- Deleted legacy CLI menu clutter: `internal/menu/dashboard*.go`, `menu_wizard.go`, `menu_linktest*.go`, `profiles*.go`.
- Deleted legacy interactive references to `RD1-...`, `RD-SETUP1|...`, and `raahdaro://` from `internal/menu/menu_identity.go` and `menu_v11.go`.
- Deleted obsolete Panel handlers & tests: `internal/panel/handlers_v3*.go`, `handlers_linktest*.go`, `handlers_pairing.go`, `pairing_test.go`, and all dead routes from `internal/panel/server.go`.
- Deleted all 11 bloated legacy JS files in `web/src/js/*` (221 KB) and replaced `web/static/index.html` / `style.css` / `app.js` with a clean minimal Phase 1 obsidian/amber-emerald placeholder (`585 B` JS bundle).

### Added & Hardened
- **Standalone `rd migrate` (`cmd/raah-daro/cmd_operator.go`, `main.go`)**: Non-destructive CLI helper converting legacy `daemon.env` to `tunnels.yaml`.
- **Atomic `tunnels.yaml` & Rollback (`internal/tunnels/atomic.go`)**: Full schema/port validation, `.bak` backup, temp+`fsync`+rename commit (`SaveAtomic`), `RestoreBackup`, `DeleteProfile`, and `DiffProfile` for `dry_run=true`.
- **Real Live Handshake Verification (`internal/tunnels/verify.go`)**: `VerifyTunnelHandshake` distinguishes `CONNECTED` (mTLS 1.3 verified + RTT) from `PORT_IN_USE`, `FIREWALL_OR_TIMEOUT`, `PEER_UNTRUSTED`, and `DAEMON_OFFLINE`.
- **Normalized `SetOnBootstrapComplete` Path Matching (`cmd/raah-daro/cmd_daemon.go`)**: Compares `filepath.Clean` + `filepath.Abs` so daemon hot-reload always triggers regardless of relative path formatting.
- **In-Place Dual-Sync ANSI Renderer (`internal/linktest/coordinator_render.go`)**: Mutex-protected `CoordinatorRenderer` + `RenderCoordinatorFrame` throttled to 200ms (immediate flush on `Done`), using `\033[H\033[J` on TTY and single-line transitions on non-TTY. Wired into `rd test` and CLI Connection Test menu.
- **Clean v2 REST + SSE API Contract (`internal/panel/handlers_v2.go`)**:
  - `GET/POST /api/v1/tunnels`, `GET/PUT/DELETE /api/v1/tunnels/{name}` (with `?dry_run=true` diff preview)
  - `GET /api/v1/tunnels/{name}/link` (auto-resolved host + daemon-hosted bootstrap port + SVG QR)
  - `POST /api/v1/tunnels/import` (applies v2 `rd://` bundle + returns live handshake verification)
  - `POST /api/v1/test/start`, `POST /api/v1/test/join`, `POST /api/v1/test/stop`, `GET /api/v1/test/stream` (SSE)
  - `GET /api/v1/doctor` (`?mask=true` IP-masked support report) & `GET/PUT /api/v1/settings`
- **`rd doctor --mask` & `tunnels.yaml` Check (`internal/doctor/mask.go`, `doctor.go`, `cmd/raah-daro/cmd_daemon.go`)**: Validates `tunnels.yaml` and masks IPv4/IPv6 addresses safely while preserving loopback.

### Verified
- Added `TestSaveAtomicAndRollback`, `TestVerifyTunnelHandshakeRootCauses`, `TestRenderCoordinatorFrameTTYAndNonTTY`, `TestCoordinatorRendererThrottleAndFlushOnDone`, `TestMaskIPsAndReport`, `TestCheckTunnelsYAML`, and `TestV2APIContractAndLegacyRemoved`.

## v1.2.1 — Surgical Hotfix (Daemon-Hosted Bootstrap, Panel Host Auto-Resolve & Role-Aware Add)

### Fixed
- **Daemon-Hosted Bootstrap TLS 1.3 Listener (`internal/managed/service.go`, `internal/setuplink/bootstrap.go`, `bootstrap_mgr.go`, `bundle.go`, `cmd/raah-daro/cmd_daemon.go`)**:
  - Added `Action: "ensure_bootstrap"` RPC (`BootstrapPort` in `managed.Response`, `EnsureBootstrapFunc` on `managed.Service`) handled inside the persistent `raah-daro` daemon process so the bootstrap listener survives after `sudo rd` exits.
  - Updated `setuplink.EnsureDaemonBootstrap` to invoke the daemon over `socketPath` first (falling back to local `bootstrap.port` / `EnsureHostedBootstrap` only when no daemon socket is reachable).
  - Added `SetOnBootstrapComplete` callback in `bootstrap.go` wired in `cmd_daemon.go` to hot-reload `peerStore.Reload()` immediately when reciprocal Ed25519 trust completes.
- **Web Panel `Share rd://` Public Host Auto-Resolution (`internal/panel/handlers_operator.go`)**:
  - `exportTunnelLink` now auto-resolves the public host via `resolveCoordinatorPublicHost` when the `host` query param is omitted (never emitting empty or `0.0.0.0`), and `ExportBundle` automatically attaches a live `BootstrapPort`.
- **Role-Aware `[a] Add New Tunnel` (`internal/menu/tunnels_ui.go`)**:
  - `[a]` inside `[3] Manage -> [1] Tunnels` now checks node identity role (`secondary` -> `runSetupKharej`, `primary` -> `runSetupIran`, uninitialized -> prompt Iran vs Kharej).

### Verified
- Added `TestEnsureBootstrapAction`, `TestExportTunnelLinkAutoResolvesHostAndBootstrapPort`, and `TestTunnelsManagerAddIsRoleAware`.

## v1.2.0 — Clean-Slate Terminal & Web Panel UI/UX Overhaul

### Changed & Removed
- **Terminal UI (`internal/menu/menu.go`, `tunnels_ui.go`)**:
  - Retired the legacy 15-item live dashboard default route; the crisp **3-entry menu** (`[1] Setup Iran`, `[2] Setup Kharej`, `[3] Manage`, `[0] Exit`) is now the single default screen on all terminals with a compact 1-box Status Strip (Version, Role, Daemon `ACTIVE/OFF`, active tunnels, Panel URL).
  - Replaced the raw text `profiles.go` loop inside `[3] Manage -> [1] Tunnels` with a BackPack-grade interactive numbered Tunnels Manager (`[1..N]` per-tunnel screen with `Show rd:// Link & QR`, `Start/Stop/Restart`, `Edit`, `Live Logs`, `Delete`, plus `[a]` Add New & `[i]` Import `rd://`).
- **Daemon/Panel-Hosted Bootstrap Listener (`internal/setuplink/bootstrap_mgr.go`)**:
  - Moved the pinned TLS 1.3 bootstrap listener to a shared background manager (`EnsureHostedBootstrap` / `EnsureDaemonBootstrap`) backed by `bootstrap.port` with automatic 15m TTL shutdown when idle or consumed.
  - CLI `Setup Iran` returns immediately without freezing the terminal or killing the listener; Web Panel `Share rd:// & QR` automatically ensures the background bootstrap listener is active.
- **Clean-Slate Web Panel (`web/static/index.html`, `web/src/js/05-managed.js`, `02-dom-api.js`)**:
  - Rebuilt `web/static/index.html` cleanly from **1,260 -> 639 lines**.
  - **Tunnels tab**: Auto-loads tunnels immediately on open (deleted manual `"Manage nodes"` `#mg-open` gate); removed **`raahdaro://`** completely so **`rd://`** is the sole link format; added QR SVG display inside `Share rd:// & QR`; moved legacy engineering tables (`Port Mappings`, `Routing Policy`, `Local Proxy`, `10-Carrier Grid`, `Active Paths`) cleanly into `Settings -> Advanced & Logs`.
  - **Connection Test tab**: Deleted all 4 legacy duplicate test boxes (`lt_serve_title`, `lt_title`, `lt_spoof_title`, `local_speed_title`), leaving ONLY the clean dual-sync Iran Coordinator / Kharej Join screen with live SSE Reverse & Direct benchmark tables and `BEST SETTINGS` card.
  - **Settings tab**: Organized cleanly with horizontal sub-tabs including the new `Advanced & Logs` sub-tab.

### Verified Anti-Regression Checks
- `raahdaro://` in `web/` -> **0 matches**.
- `lt_serve_title`, `lt_spoof_title`, `local_speed_title` in `web/static/index.html` -> **0 matches**.
- Hardcoded production IPs -> **0 matches**.
- Added `TestDefaultMenuOptionsShowThreeEntryNotLegacyDashboard`, `TestHostedBootstrapPersistsAndCompletesExchange`, and `TestWebPanelRootCleanNoLegacyLinktestOrRaahdaro`.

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
