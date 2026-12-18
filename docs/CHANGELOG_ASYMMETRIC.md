# Changelog: Asymmetric L3 Carrier & Dual-Mode Link Test Integration

This document records the exact fixes and architectural updates applied to `raah-daro` so coding agents (including Antigravity / Hydrogen) have full, accurate context without needing to re-discover prior changes.

## Root Causes Diagnosed
1. **Daemon Wiring Gap (`internal/core/path_manager.go` & `cmd/raah-daro/cmd_daemon.go`):**
   - `AsymmetricQUICCarrier` existed in `internal/transport/` and was registered in `internal/transport/registry.go` and `internal/policy/`, but `NewPathManager` only instantiated `tcp-tls`, `wss-tls`, and `quic` in its `carriers` map. As a result, enabling `asymmetric-quic` in the panel/policy did not attach a live carrier to `raah-daro daemon`.
2. **Link Test Only Covered Non-Spoofed Fake-TCP (`internal/linktest/`):**
   - `asymmetric-quic` in `internal/linktest/asymmetric_linux.go` sent Fake-TCP + ChaCha20 packets using the host's real IPv4 address (`localIP`), without a separate real source-IP spoofing probe (`asymmetric-spoof`) or return-IP mapping on the receiver for asymmetric return routing.
   - Note on environment behavior: Fake-TCP (`PSH+ACK` without a 3-way handshake) requires `CAP_NET_RAW` and can still be dropped as `INVALID` by stateful firewalls (host `ufw`/`iptables`, cloud provider firewalls, or ISP middleboxes) unless `RST` output suppression is configured. True source-IP spoofing (`asymmetric-spoof`) additionally requires a datacenter/provider that does not enforce BCP 38 / uRPF / hypervisor anti-spoof filtering.

## Changes Applied
1. **`internal/core/path_manager.go`:**
   - Added `Asymmetric asymmetric.Config` to `ManagerConfig`.
   - Wired `transport.NewAsymmetricQUICCarrier(...)` into `PathManager.carriers[transport.CarrierAsymmetricQUIC]`.
2. **`cmd/raah-daro/cmd_daemon.go`:**
   - Added opt-in daemon flags: `--listen-asymmetric`, `--asymmetric-source-ips`, `--asymmetric-profile` (`fake-tcp` default or `udp`), `--asymmetric-obfs-key`, and `--asymmetric-interface`.
   - Passed `Asymmetric` config into `core.ManagerConfig`, enabled `CarrierAsymmetricQUIC` via `pm.EnsureCarrierFromFlag` when `--listen-asymmetric` is set, and started the listener via `pm.StartListener`.
3. **Dual-Mode Asymmetric Probes in `internal/linktest/`:**
   - `types.go`: Added `AsymReturnIP` and `SpoofSourceIPs` to `ServerConfig`, `SpoofSourceIPs` to `RunConfig`, and `"asymmetric-spoof"` to `DefaultProtocols()`.
   - `asymmetric_linux.go` / `asymmetric_other.go` / `server.go` / `client.go`:
     - **`asymmetric-quic`**: Tests Fake-TCP + ChaCha20 using the host's real IPv4 (no spoof-capable datacenter required; tests whether stateless Fake-TCP passes).
     - **`asymmetric-spoof`**: Tests real source-IP spoofing using `SpoofSourceIPs` (with optional `AsymReturnIP` + server-side `SpoofSourceIPs` on `fakeTCPServerPacketConn` so replies route back to the client's real IP). Automatically `SKIPPED` with a clear hint if `SpoofSourceIPs` is not provided.
   - `cmd/raah-daro/cmd_linktest.go` & `internal/panel/handlers_linktest.go`: Exposed `--spoof-ips` / `--return-ip` CLI flags and `spoof_source_ips` / `asym_return_ip` JSON fields on `/api/v1/linktest` and `/api/v1/linktest/serve/start`.
   - `internal/linktest/linktest_test.go`: Updated protocol count assertion and skip handling for `asymmetric-spoof`.

## Verification Command (Run on Machine with Go 1.26+)
```bash
go test -mod=vendor -v ./internal/transport/... ./internal/linktest/... ./internal/core/... ./internal/policy/... ./internal/panel/... && make check
```
