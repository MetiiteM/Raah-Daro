# Changelog: v4 Transport Optimization, QUIC Bypass & Asymmetric-QUIC Fixes

This document records the concrete fixes and performance upgrades applied on top of `Raah-Daro-Latest-2026-12-12.zip` so all developers and coding agents (Codex / Antigravity) stay in sync.

## Phase 1: Getting QUIC Through Filtered Networks (`udp-obfs` + `quic.go`)
1. **Safe MTU Clamping (`internal/transport/quic.go`):**
   - Added `InitialPacketSize` and `DisablePathMTUDiscovery` to `QUICOptions` and wired them into `buildQUICConfig()`.
   - Both `UDPObfsCarrier` and `AsymmetricQUICCarrier` enforce `InitialPacketSize = 1200` and `DisablePathMTUDiscovery = true` so outer obfuscation/Fake-TCP overhead never triggers silent DF/PPPoE drops.
2. **Per-Pair Derived Obfuscation Keys (`internal/transport/udp_obfs.go`):**
   - Added `derivePairObfsKey`: when a node has one paired peer and no manual `--asymmetric-obfs-key` is supplied, both sides automatically derive an identical SHA-256 key from their sorted Ed25519 fingerprints instead of using a static hardcoded binary key.
3. **UDP Port-Hopping (`internal/transport/udp_obfs.go`, `internal/transport/carrier.go`):**
   - Added support for `udp-obfs://host:start-end` (up to 64 ports) with `multiPortPacketConn` on the listener and `hoppingPacketConn` on the client (rotates destination port every `--udp-obfs-hop-interval`, default `20s`) to defeat single-4-tuple UDP throttling without breaking the QUIC session.
   - Added pooled TX/RX buffers (`sync.Pool`) in `obfsPacketConn`.

## Phase 2: Fixing & Optimizing `asymmetric-quic` (`asymmetric/*`, `asymmetric_carrier.go`, `cmd_daemon.go`)
1. **Fixed Daemon `Listen` and `Dial` Bugs:**
   - Added `--asymmetric-peer` (`IPv4[:port]`), `--asymmetric-local` (optional), and `--udp-obfs-hop-interval` flags to `cmd/raah-daro/cmd_daemon.go`.
   - `AsymmetricQUICCarrier.Listen` now falls back to the paired peer's recorded IPv4 in `peer.Store` if `--asymmetric-peer` is omitted and allows port `0` (dynamic remote port learning).
   - `AsymmetricQUICCarrier.Dial` auto-detects the local IPv4 route and ephemeral port if `LocalAddr` is empty.
2. **Dynamic Peer Port Learning & Closed-Loop `SourcePool` Rotation (`packetconn_linux.go`, `config.go`):**
   - Listener learns the authenticated peer's remote port on every valid ChaCha20-decrypted packet while keeping destination IP strictly peer-bound.
   - Closed-loop silence detector: if 24+ outbound packets are sent over >= 3s with zero inbound replies, the active spoofed source IP is automatically marked failed in `SourcePool` so it enters cooldown and rotates to the next healthy IP.
3. **Zero-Alloc Hot Path (`obfs.go`, `wire.go`, `packetconn_linux.go`):**
   - Added `Obfuscator.SealInto`, `BuildIPv4UDPInto`, `BuildIPv4FakeTCPInto`, replaced per-packet `big.Int` padding sampling with 1-byte `rand.Reader`, and pooled TX buffers in `PacketConn`.

## Phase 3: Faster Resumable TCP Failover (`internal/forwarder/resume_conn.go`)
- Tuned `resumeAckTimeout` from `4s` to `1500ms` to cut failover stall time below 2s when switching active TCP connections across carriers.

## Verification
```bash
go test -mod=vendor -v ./internal/transport/... ./internal/forwarder/... ./internal/core/... && make check
```
