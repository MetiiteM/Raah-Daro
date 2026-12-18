# Web Panel Minimal Redesign Spec (for Antigravity / Frontend Polish)

## Goal
Compress the current 6-tab Web Panel (`web/static/index.html`, `web/static/style.css`, `web/src/js/`) into a sleek, clutter-free **4-tab dock** inspired by modern minimal tunnel consoles while preserving Persian RTL + English toggle, dark/light tokens, and all Raah-Daro security controls (Passkey, 2FA, Bearer token).

## Target Navigation Dock (4 Tabs Only)
1. **Overview (`overview`)**
   - Single-viewport summary (no vertical clutter):
     - Live status pill (`Online` / `Degraded` / `Offline`), active carrier badge, paired peer ID, uptime.
     - 4 compact KPI cards: `RTT (ms)`, `Loss (%)`, `Active Streams`, `Total Traffic`.
     - Quick action bar: `Copy Setup / Pair Code`, `Drain / Undrain`, `Restart`.
2. **Link Test (`linktest`)**
   - Compact form: `Target Host (Kharej IP)`, `One-Time Token (LT1-...)`, `Base Port` (default `9990`), optional `SNI`, primary CTA button **`Run Bidirectional Test`**.
   - Calls **`POST /api/v1/linktest`** (already implemented in `internal/panel/handlers_linktest.go`):
     ```json
     {
       "target_host": "203.0.113.10",
       "base_port": 9990,
       "token": "LT1-...",
       "sni": ""
     }
     ```
   - Renders live result table: `Protocol | Status | RTT | Jitter | Loss | Up (Mbps) | Down (Mbps) | Score`, highlighting `recommended: true` with a subtle accent badge and a 1-click **`Apply Carrier`** button (calls existing `POST /api/v1/transports/update`).
3. **Tunnels & Ports (`tunnels`)**
   - Merges former `routing` + `mappings`:
     - Top grid: 1 compact card per registered carrier (`tcp-tls`, `wss-tls`, `quic`, `asymmetric-quic` tagged `Emergency`) with enable/disable toggle and priority badge.
     - Bottom section: concise port-mapping table (`Listen -> Target`, `TCP/UDP`, `PROXY v2`) + `Sync Xray / 3x-ui` button.
4. **Manage (`manage`)**
   - Merges former `system` + `settings` into 4 clean sub-pills: `Security (2FA / Passkeys)`, `Telegram Bot`, `Backup & Restore`, `Doctor & Logs`.

## Strict Copy & Visual Rules
- Remove all multi-sentence instructional paragraphs from cards; use 1-3 word labels + concise input placeholders only.
- Keep `web/static/vazirmatn.woff2` for Persian RTL and monospace for IP/port/RTT/Mbps numbers (`ltr-val`).
- After editing, run `make web` (if rebuilding bundle), verify desktop (1280px) and mobile (390px) screenshots in both dark and light themes, and ensure `go test -mod=vendor ./web/... ./internal/panel/...` passes.
