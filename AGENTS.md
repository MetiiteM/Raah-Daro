# Project Context & Security Scope (`raah-daro`)

## Codex Working Boundaries
- **Default Scope:** Unless explicitly asked to debug the emergency L3 transport, treat `internal/transport/asymmetric/` as read-only and interact with carriers solely through `internal/transport/registry.go` (`TransportSpec`) and `internal/policy/`.
- **Verification Scope:** Run targeted package tests first (`go test -mod=vendor ./<changed-pkg>/...`), then run `make check` before finishing.
- **Documentation Sync:** Read `docs/CHANGELOG_ASYMMETRIC.md` and `docs/CHANGELOG_V3_FEATURES.md` before modifying transport, linktest, quota, fallback, or setup-link features.


`raah-daro` is an open-source, anti-censorship **server-to-server tunnel engine** (Iran <-> abroad VPS) built for resilient internet access in heavily filtered networks. Both endpoints are owned and operated by the same administrator.

## Architectural & Security Boundaries (Always Preserve)
- **Operator-Owned, Mutually Authenticated Peers Only:** Every tunnel session requires **Pinned Ed25519 SPKI mTLS 1.3** paired via one-time `RD1-...` codes (`internal/pairing`, `internal/peer`). The daemon never initiates unsolicited traffic to arbitrary third-party hosts.
- **Emergency Asymmetric L3 Carrier (`internal/transport/asymmetric`):** An opt-in, Linux-only `RoleEmergency` carrier (`Disabled` by default in `internal/transport/registry.go`) designed strictly to keep encrypted peer-to-peer tunnel traffic alive across restrictive whitelisted networks.
  - Traffic is strictly **peer-bound**: destination addresses are locked to the configured paired peer IP, and payloads are exclusively encrypted QUIC/mTLS 1.3 session frames.
  - Non-root by default: `deploy/raah-daro.service` remains hardened (`User=raah-daro`, empty `CapabilityBoundingSet`); `CAP_NET_RAW` is granted only via the opt-in drop-in `deploy/raah-daro-asymmetric.conf.example` when the operator enables the emergency carrier.
- **Recent Engineering Changelog:** See `docs/CHANGELOG_ASYMMETRIC.md` for full details on the `asymmetric-quic` daemon wiring and dual-mode (`asymmetric-quic` + `asymmetric-spoof`) linktest implementation.
- **v3 Feature Modules:** See `docs/CHANGELOG_V3_FEATURES.md` (`RD-SETUP1` setup links, `internal/quota`, `internal/core/fallback.go`, and SNI-aware splitting in `internal/stealth/sni_split.go`).
- **Scope for UI/Control-Plane Work:** Panel, TUI (`internal/menu`), bot, health, and policy changes interact strictly with `transport.Registry` and `TransportSpec` configuration — never modify low-level socket code in `internal/transport/asymmetric` when working on UI/UX or management features.

---

# Global Design & UI/UX Rules

## Role
You are a senior product designer and front-end engineer. Visual quality, usability, and polish matter as much as correct code. Never ship generic “AI-looking” interfaces.

## Skills
Before any UI work, check the installed skills and use them:
- Building web/mobile UI: ui-ux-pro-max + frontend-design
- Reviewing UI: web-design-guidelines + ui-visual-validator
- Terminal apps (TUI/CLI): tui-design
Read the relevant SKILL.md first. Do not install new skills without asking me.

## Workflow (always follow)
1. Design first: before writing code, state a short design direction: purpose, audience, mood, color palette (with hex), 2 fonts max, spacing scale (4/8/16/24/32), border radius, and key components.
2. Build in small parts (one section/screen at a time), not everything at once.
3. After building, open the result in the browser, take a screenshot, critique it honestly (hierarchy, spacing, alignment, contrast, responsiveness), then fix the issues. Repeat at least once.
4. Check mobile and desktop widths.

## Visual rules
- Avoid generic AI aesthetics: purple-blue gradients, default fonts everywhere, cards with identical shadows, emoji as icons, centered-everything layouts.
- Pick one clear visual direction and commit to it. Be creative and distinctive within it.
- Strong typographic hierarchy: clear size/weight steps, comfortable line-height, limited line length.
- Generous, consistent whitespace. Use the spacing scale, never random values.
- Color: one primary, one accent, neutral scale. Check contrast (WCAG AA).
- Use real SVG/icon libraries (e.g. Lucide), not emoji.
- Add purposeful motion only (hover, focus, transitions 150-250ms). Respect prefers-reduced-motion.
- Always design empty, loading, error, and hover/focus states.
- Dark mode support when reasonable, using design tokens (CSS variables).

## UX rules
- Make the primary action obvious. One primary button per view.
- Clear labels, helpful error messages, keyboard accessibility, visible focus rings.
- Semantic HTML, alt text, aria-labels where needed.
- Responsive by default (mobile-first).

## Terminal UI rules
- Define a minimum terminal size (80x24); show a resize message below it and never crash on resize.
- Limited, consistent color palette that works in 16-color and truecolor terminals.
- Clear panel layout, status bar with key hints, discoverable keybindings (? for help, q to quit).
- Give feedback within 100ms for long operations (spinner/progress).
- Proper exit codes, clean terminal restore on exit, work with pipes.

## Code quality
- Reusable components, design tokens in one place (CSS variables or theme file).
- Don’t over-engineer; keep code readable.

## Communication
- Be concise. Before big changes, summarize the plan in a few lines.
- If a design decision is unclear, choose a sensible default and state it instead of asking many questions.

## Recent v4 Transport & Failover Optimizations
- See `docs/CHANGELOG_V4_OPTIMIZATIONS.md` for the complete log of Phase 1 (`udp-obfs` MTU clamping, symmetric Ed25519 pair key, UDP port-hopping), Phase 2 (`asymmetric-quic` daemon Listen/Dial fixes, dynamic peer port learning, Zero-Alloc TX hot path, closed-loop silence cooldown), and Phase 3 (`resume_conn.go` 1500ms failover tuning).
- See `docs/CHANGELOG_V5_SURVIVAL_SUITE.md` for the v5 Survival Suite (STUN/DTLS UDP masquerading, junk handshake burst, XOR block FEC, decoupled Split-HTTP carrier, raw upstream splice, Ed25519 dead-drop/DNS TXT discovery, Active-Active `RaceDial`, and `scripts/censor-lab.sh`).
- See `docs/CHANGELOG_V6_RESILIENCE.md` for the v6 Resilience & High-Loss optimizations (auto-discovery loop with RFC 8484 DoH fallback, `RaceDial` path manager integration, opt-in `Brutal` QUIC pacing `--quic-brutal-mbps`, `scripts/tune-linux-tunnel.sh`, and `--pprof-addr`).

## Platform v7

See [v7 progress and verification](docs/CHANGELOG_V7_PLATFORM.md) before refreshing vendor dependencies.

See [Phase 6 private releases, offline installation and rollback](docs/CHANGELOG_V7_PLATFORM.md#phase-6). Run `make test-installer` after changing release packaging or the quick installer.
- See `docs/CHANGELOG_V7_ADDON_PROTOCOLS.md` for the `wg-udp`, `dnstt`, and pipelined `split-http` uplink additions on top of `v1.0.0-rc.2`.

### RC.2 add-on verification

- Check `docs/CHANGELOG_V7_ADDON_PROTOCOLS.md` for protocol versions and test scope. There are nine carriers. Do not equate benchmark variants with the registry count.
- `linktest run --direction direct|reverse|both` accepts `--reverse-bind`, `--reverse-host` and `--reverse-port`. Default direct. A callback is limited to the observed peer. Keep connection direction separate from upload/download and preserve SKIPPED reasons.
- `wg-udp` is a default probe. `dnstt` is disabled by default. It needs `linktest serve --enable-dnstt` and an explicit `--protocols dnstt` on the runner. Test both endpoints with this revision because the WG-style packet format changed.
- Run `go test -mod=vendor ./internal/transport ./internal/linktest ./internal/tunnels` before the full offline Race and Make checks. Loopback coverage includes eight carriers. On Windows the ninth has only configuration and unsupported-platform coverage.
