# Raah-Daro v5 Survival Suite Changelog

This document records all v5 transport, survival, discovery, and testing upgrades built on top of the v4 optimizations (`docs/CHANGELOG_V4_OPTIMIZATIONS.md`).

## 1. UDP Protocol Masquerading & Junk Handshake Burst (`internal/transport/udp_obfs.go`)
- Added **entropy/header shaping** (`UDPObfsOptions.Masquerade`, CLI `--udp-obfs-masquerade`):
  - `none` (default): raw ChaCha20 + random padding wire format (backwards compatible).
  - `stun`: prepends an 8-byte STUN Binding Indication header (`0x00 0x11 <len> 0x21 0x12 0xA4 0x42`) before ChaCha20 payload on TX and validates/strips it on RX.
  - `dtls`: prepends a 13-byte DTLS 1.2 ApplicationData record header (`0x17 0xFE 0xFD <epoch=1> <seq> <len>`) on TX and strips it on RX.
- Added **junk handshake burst** (`UDPObfsOptions.JunkCount`, CLI `--udp-obfs-junk`, `0..8`): emits `N` random-sized (`48..192` bytes) decoy datagrams with matching masquerade headers before QUIC Initial packets on `Dial()`. Server drops non-authenticated junk datagrams cleanly via `obfs.Open`.

## 2. Systematic XOR Block FEC (`internal/transport/fec_packetconn.go`, `fec_packetconn_test.go`)
- Implemented pure-Go, zero-dependency **systematic N+1 XOR Forward Error Correction** (`FECPacketConn`, CLI `--udp-fec-group`, `0` = off or `2..16`, e.g. `5` for 20% parity overhead).
- Data packets are forwarded immediately with zero added latency; every `N` packets emit 1 XOR parity packet (including XORed original packet length) enabling instant `< 1ms` single-packet loss recovery per group without waiting for QUIC RTO.
- Wired into both `UDPObfsCarrier` (inside `obfsPacketConn`, so FEC headers are encrypted on the wire) and `AsymmetricQUICCarrier` (`asymmetric.Config.FECGroup`).

## 3. Decoupled Split-HTTP / xhttp Carrier (`internal/transport/split_http.go`, `split_http_test.go`)
- Added `CarrierSplitHTTP` (`split-http://host:port/path` and alias `xhttp://host:port/path`), registered in `types.go`, `carrier.go`, `registry.go`, `path_manager.go`, and `cmd_daemon.go` (`--listen-split-http`).
- Decouples traffic across independent HTTP requests over pinned mTLS 1.3 (+ `uTLS` + `ClientHelloFragmenter` + SNI):
  - Downlink (`Server -> Client`): persistent streaming `GET <path>?sid=<sid>`.
  - Uplink (`Client -> Server`): independent sequenced `POST <path>?sid=<sid>&seq=<n>` chunks.
- Designed to traverse CDNs/reverse proxies and defeat bidirectional single-flow DPI heuristics.

## 4. Transparent Raw Upstream Splice (`internal/stealth/decoy.go`)
- Added `SpliceRawUpstream(conn, prebuffered, upstreamAddr, dialTimeout)` for REALITY-style transparent bidirectional TCP/TLS fallback relay to a real upstream server when unauthorized probes hit a decoy port.

## 5. Signed Dead-Drop & DNS TXT Rendezvous (`internal/discovery/deaddrop.go`, `deaddrop_test.go`)
- Added Ed25519-signed, expiration-checked, anti-replay (`seq >= minSeq`) endpoint distribution tokens (`rd1:<base64url(json)>.<base64url(sig)>`).
- Supports `FetchFromDNSTXT` (DNS TXT lookup) and `FetchFromURL` (HTTPS dead-drop feed), automatically selecting the highest valid `seq`.

## 6. Active-Active Multi-Path Racing Dialer (`internal/core/race_dial.go`, `race_dial_test.go`)
- Added Happy-Eyeballs style `RaceDial(ctx, endpoints, stagger, dialFn)` to race multiple candidate endpoints in parallel with configurable stagger, immediately returning the fastest surviving connection while canceling and closing slower attempts cleanly.

## 7. Local Censorship Simulation Lab (`scripts/censor-lab.sh`)
- Added a self-contained Linux `ip netns` + `tc netem` + `iptables` testbed (`rd-iran <-> rd-censor <-> rd-foreign`) with ready-made profiles: `setup`, `udp-loss` (30% loss + 60ms jitter + MTU 1360), `quic-block`, `port-blackhole`, `tcp-rst`, `status`, and `cleanup`.

## Verification Command
```bash
go test -mod=vendor -v ./internal/transport/... ./internal/discovery/... ./internal/core/... ./internal/forwarder/... ./internal/stealth/... && make check
```
