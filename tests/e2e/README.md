# Isolated Linux Network Namespace E2E Verification (`Phase 1 / Slice 9`)

This harness validates Raah-Daro end-to-end inside ephemeral Linux network namespaces (`ip netns`) connected by a virtual Ethernet pair (`veth`), with all `tc netem` fault injection strictly scoped inside those isolated namespaces.

## Safety Guarantees

- **Zero host network modification:** Host physical NICs (`eth0`, `ens*`), host routes, `iptables`/`nftables`, `sysctl`, and `systemd` are never altered.
- **Self-cleaning teardown:** An `EXIT INT TERM` trap kills tracked test processes, deletes both temporary namespaces (`rd_ir_<pid>`, `rd_kh_<pid>`) and their `veth` interfaces, and removes the temporary `/tmp/rd-netns-e2e.*` workspace.

## Scenarios Covered

1. **Isolated Pairing & Replay Rejection:** Single-use `RD1-...` pairing across namespaces and rejection of replayed pairing codes plus unauthorized mTLS tunnel handshakes.
2. **Bidirectional Port Forwarding:** Simultaneous forward (`Iran -> Kharej`) and reverse (`Kharej -> Iran`) HTTP forwarding across distinct loopback namespaces.
3. **Impaired WAN (`tc netem`):** `100ms +- 15ms` latency + `5%` packet loss inside namespaces, verifying uninterrupted forwarding and EWMA RTT telemetry.
4. **Silent Blackhole & Recovery:** `100%` packet loss triggers keepalive `DeadTimeout` path drop followed by automatic exponential-backoff reconnection once restored.
5. **Concurrent Burst & Resource Hygiene:** `40` concurrent multiplexed requests per direction followed by verifying file descriptor (`FD`) stability, RSS metrics, `doctor` health, and zero secret leaks in logs.

## Running

```bash
make build
sudo make e2e-netns
```
