# Raah-Daro v6 Resilience & High-Loss Transport Changelog

This document covers the v6 resilience roadmap built on top of `docs/CHANGELOG_V4_OPTIMIZATIONS.md` and `docs/CHANGELOG_V5_SURVIVAL_SUITE.md`.

---

## Summary of Changes

### Phase 1: Baseline Verification (v4 + v5)
- Fixed test peer registration setup in `internal/transport/udp_obfs_test.go` (`AddOrUpdatePeer`).
- Verified `go test -mod=vendor -v ./internal/transport/... ./internal/discovery/... ./internal/core/... ./internal/forwarder/... ./internal/stealth/... && make check` (`fmt-check`, `vet`, `lint-text`, `lint-sh`, `test`, `test-race`) cleanly passes on Linux.

### Phase 2: Endpoint Auto-Discovery & Staggered `RaceDial` Integration
- **`internal/core/discovery_loop.go` & `internal/core/path_manager.go`**:
  - Added `PathManager.StartDiscoveryLoop`, `RunDiscoveryOnce`, and `ApplyDiscoveredEndpoints`.
  - Polls signed `rd1:` endpoint announcements from `--discovery-url`, `--discovery-doh` + `--discovery-dns`, and/or `--discovery-dns` on `--discovery-interval` (default `5m`), verifying Ed25519 signature (`--discovery-pubkey`), expiry timestamp, and strictly monotonic `seq` numbers.
  - Hot-updates backup endpoint pools and `discovery:race` outbound connectors without closing or disrupting existing healthy sessions.
  - Integrated `core.RaceDial` via `DialRaceEndpoints` and `StartRaceConnector` (and `|`-separated `--connect` multi-candidate lists) using `--dial-race-stagger` (default `150ms`) so the fastest reachable policy-eligible carrier wins while slower/failing dials cancel cleanly.
- **`cmd/raah-daro/cmd_daemon.go`**: Added `--discovery-dns`, `--discovery-url`, `--discovery-doh`, `--discovery-pubkey`, `--discovery-interval`, and `--dial-race-stagger`.

### Phase 3: Opt-In High-Loss `Brutal` Pacing for `quic-go`
- **`vendor/github.com/quic-go/quic-go/internal/congestion/brutal.go` & `brutal_test.go`**:
  - Implemented `BrutalSender` (fixed-rate pacing between 1–10,000 Mbps + EWMA loss compensation capped at 2x target rate and 16 MiB CWND safety ceiling).
  - Wired `quic.Config.BrutalTargetMbps` via `sentPacketHandler.SetBrutalMbps` (`sent_packet_handler.go`, `interface.go`, `connection.go`) using type assertion so default Cubic/Reno behavior and existing mocks remain untouched when `BrutalTargetMbps == 0`.
- **Carrier & Daemon Wiring**:
  - Wired `QUICOptions.BrutalMbps` -> `UDPObfsOptions.BrutalMbps` -> `ManagerConfig.QUICBrutalMbps` -> `--quic-brutal-mbps` (default `0` = disabled) across `quic`, `udp-obfs`, and `asymmetric-quic`.

### Phase 4: RFC 8484 DoH Control-Plane TXT Fallback
- **`internal/discovery/deaddrop.go` & `deaddrop_test.go`**:
  - Added `ParsePublicKey` (hex or base64/base64url 32-byte Ed25519 keys).
  - Added `FetchFromDoHTXT(ctx, client, dohURL, domain, pub, minSeq)` using standard `net/http` `POST application/dns-message` RFC 8484 wire queries and pure-Go DNS TXT response parsing (supporting DNS name pointer compression and multi-chunk TXT RDATA) with zero external dependencies.

### Phase 5: Kernel Tuning, Live Profiling & Reproducible Censor Benchmarks
- **`scripts/tune-linux-tunnel.sh`**: Idempotent, non-destructive sysctl helper configuring `net.core.rmem_max=16777216`, `net.core.wmem_max=16777216`, `net.core.default_qdisc=fq`, `net.ipv4.tcp_congestion_control=bbr`, `net.ipv4.tcp_mtu_probing=1`, and `net.ipv4.tcp_slow_start_after_idle=0`.
- **`cmd/raah-daro/cmd_daemon.go`**: Added `--pprof-addr` (default empty = disabled) binding an isolated `http.ServeMux` exposing `/debug/pprof/` endpoints.

---

## Reproducible Benchmark Procedure (`scripts/censor-lab.sh`)

> Run all steps as `root` on a Linux host with `iproute2`, `iptables`, `tc`, and `iperf3` (or `nc`) installed.

### 1. Prepare Network Namespaces & Kernel Tuning
```bash
sudo bash scripts/tune-linux-tunnel.sh
sudo bash scripts/censor-lab.sh setup
```
This creates three namespaces (`rd-iran` `10.200.1.2/24` ↔ `rd-censor` `10.200.1.1/24` / `10.200.2.1/24` ↔ `rd-foreign` `10.200.2.2/24`).

### 2. Baseline vs. `udp-loss` (`--udp-fec-group 5 --quic-brutal-mbps 50`)
1. Start the exit (`rd-foreign`) and client (`rd-iran`) daemons in separate terminals using `udp-obfs://10.200.2.2:19447` and forward TCP `127.0.0.1:15201 -> 127.0.0.1:5201`:
   - **Baseline run** (standard Cubic, FEC off): start without `--udp-fec-group` or `--quic-brutal-mbps`.
   - Measure baseline clean throughput: `ip netns exec rd-iran iperf3 -c 127.0.0.1 -p 15201 -t 20`
2. Inject severe packet loss + jitter (`30% outbound / 15% inbound` loss, `60ms ± 20ms` delay, `MTU 1360`):
   ```bash
   sudo bash scripts/censor-lab.sh udp-loss
   ```
3. Re-run `iperf3` under `udp-loss` for baseline (expect severe Cubic goodput collapse due to repeated window halving).
4. Restart the tunnel daemons with FEC + Brutal pacing enabled:
   ```bash
   raah-daro daemon --dir /tmp/rd-iran --connect udp-obfs://10.200.2.2:19447 \
     --udp-fec-group 5 --quic-brutal-mbps 50 ...
   ```
   (And matching `--udp-fec-group 5 --quic-brutal-mbps 50` on `rd-foreign`.)
5. Re-run `ip netns exec rd-iran iperf3 -c 127.0.0.1 -p 15201 -t 20` and compare sustained Mbps and retransmissions against the baseline `udp-loss` run.

### 3. `tcp-rst` Failover Latency Benchmark (`1500ms` Resume ACK Budget)
1. Configure hybrid paths (`--connect 10.200.2.2:9091 --connect wss://10.200.2.2:19444/rd-ws --resume-tcp`).
2. Start a steady TCP transfer across an active ingress mapping on `rd-iran`.
3. Inject 25% random TCP RSTs on primary TCP port `9091`:
   ```bash
   sudo bash scripts/censor-lab.sh tcp-rst
   ```
4. Observe daemon `PathManager` logs (`[Path DOWN]` -> `[Discovery]` / WSS backup stream handoff within `1500ms` `resumeAckTimeout`) without tearing down resumed client streams.

### 4. Cleanup
```bash
sudo bash scripts/censor-lab.sh cleanup
```
