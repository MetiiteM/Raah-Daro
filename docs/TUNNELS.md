# Independent tunnel profiles

Profiles are optional. No tunnel is created by installation. Legacy flags, policy and mappings keep their existing behavior. Start the daemon with a file named `tunnels.yaml` in the node directory or pass `daemon --dir <node> --tunnels <file>`. The daemon selects the file at startup. To opt in without creating profiles use this entire file.

```yaml
version: 1
tunnels: []
```

Use an operator-owned, access-restricted file. Save by atomic replacement. The daemon checks it every five seconds. Invalid YAML, unknown keys, duplicate names or invalid settings reject the whole candidate. A missing file during reload retains active profiles. An explicit empty list stops all named profiles. Changes to one entry recreate that entry, which can interrupt its sessions. Removing or renaming an entry stops its old instance. Renames are delete and add operations. Existing legacy mappings are never imported, deleted or duplicated by this loader.

## Entry reference

The following is a disabled template for documentation only. Replace the peer ID and addresses with your own paired endpoints. Never enable PROXY headers unless the destination expects them and restricts access to trusted senders.

```yaml
version: 1
tunnels:
  - name: replace-me
    enabled: false
    peer_id: "replace-with-paired-node-id"
    direction: direct
    endpoint: "tcp-tls://127.0.0.1:18080"
    carry_udp: false
    max_mbps: 0
    max_conns: 0
    tcp_mss_clamp: 0
    preset: balance
    fine_tune:
      pool_size: 1
      buffers: balanced
      fec_group: 0
      brutal_mbps: 0
    mappings:
      - listen: "127.0.0.1:18081"
        target: "127.0.0.1:18082"
        proxy_protocol: off
```

- The name identifies the profile locally. Names are unique ignoring case. Set enabled explicitly. Omission enables the entry. Limit the file to 1 MiB, 128 entries and 256 mappings per profile.
- Direct dials the paired remote endpoint. Reverse listens on a local IP and waits for its counterpart to dial. Use complementary directions and corresponding peer IDs. The name is local and is never used as authentication. Use separate listener addresses for distinct tunnels. The new loader excludes the emergency asymmetric carrier.
- Both sides can expose local ingress mappings. A target is resolved on the other side. Omitting mappings is valid. Only configure mappings where traffic enters. Local binds require explicit IP addresses and ports. Carry UDP opens UDP on every TCP mapping port. The PROXY option applies only to TCP. Both ends need v1 support before selecting it.
- Max connections counts simultaneous inbound TCP clients and UDP associations across the profile. Max Mbps is an aggregate payload token bucket across both directions of these local mappings, with short bursts. Zero means unlimited. These settings do not bound remote ingress, wire overhead, CPU or RAM. Configure each ingress side separately.
- TCP MSS uses Linux TCP_MAXSEG on TCP mapping listeners before bind. Zero keeps OS defaults. It does not change firewall rules or system-wide MTU. Nonzero values require Linux and a mapping.
- A per-profile manager owns health monitoring, reconnect backoff, session pool, registration, routing and resume state. This schema has one endpoint per profile. Recovery retries that endpoint independently. An unavailable endpoint never borrows another profile's paths. Profile configuration is independent of legacy panel toggles. Use daemon logs tagged with the profile name for diagnostics.
- A failed bind reports the affected profile, address and protocol. Other profiles continue. A preflight failure leaves an existing instance running. If binding fails after the old instance stops, the daemon attempts to recreate it. The next poll retries failed entries. Successful binding does not guarantee remote connectivity.

## Profile monitoring

Use `raah-daro status --dir <node>` or add `--json` to inspect the profiles array. The SSH status screen uses the same snapshot. In the web panel, open Tunnels and expand a named entry for local traffic, the last observed interruption and recovery, remote ports and recent tests. No profile file is needed for the legacy daemon. The legacy paths, peer and totals fields still describe its own manager and mappings.

The sampling interval is one second. Connection and byte counts cover local mapping ingress. Rates in decimal Mbps are changes since the previous observation. Path health and RTT describe an active path, preferring an UP path. A loss of all usable paths after a working sample starts an interruption. The recovery timestamp records a subsequent UP or DEGRADED sample. This is not an application request timer. Shorter interruptions can go unseen. Counters and interruption state reset on profile replacement.

Both endpoints must run compatible code to see remote observations. Each named session carries versioned read-only port and test snapshots on the existing authenticated control stream. A snapshot lists active TCP listening ports and indicates any matching UDP listeners. No target addresses, keys or test tokens are in this message. The profile name is local. Sequence checks apply to the individual session. A new session can restart its sequence. A disconnected profile or more than 15 seconds without an update marks peer data stale. The update interval follows the session heartbeat. Short jobs may appear only as a final result. No remote configuration or command is accepted through these messages.

For automatic testing and remote editing, see [Managed nodes](MANAGED_NODES.md). Manual tests can still be initiated separately on each end using the corresponding receiver. The daemon matches the test target host to one non-revoked paired node by its saved last address. A missing or ambiguous match prevents publication to other nodes. In the web panel, use the daemon API client as the backend. CLI tests use the socket under the selected node directory. A test you initiate appears as Direct locally and Reverse on the other side. Up and down always refer to the tester. The same peer's tests may appear under several profiles. They are measurements of test paths, not individual user flows.

The latest 48 protocol observations per peer persist in link-history.json for up to 24 hours, including across daemon restarts. The latest result per protocol and direction is considered. A partial transfer is ineligible. Successful results are rescored together with one shared throughput reference, loss, latency and jitter. A suggestion is advisory and never modifies settings. A single direction cannot establish superiority over an untested one.

## Tuning

| Preset | Outbound pool | Buffer profile |
| --- | ---: | --- |
| balance | 1 | balanced |
| turbo | 2 | low-latency |
| aggressive | 4 | low-latency |
| throughput | 4 | high-throughput |

Fine tune overrides the preset. Pool size is 1 through 16. Match the receiving capacity on the remote end. FEC and fixed-rate pacing default to disabled for every preset. FEC groups 2 through 16 apply only to UDP Obfuscated. Fixed-rate pacing applies only to QUIC-based transports. The fixed-rate setting does not replace the aggregate payload limit. No preset selects a workload or creates a tunnel.

### RC.2 additional profiles

The same direction and peer checks apply to `wg-udp` and `dnstt`. DNS is emergency-only and requires an explicit endpoint. `asymmetric-quic` accepts a unicast IPv4 endpoint with no URL options, requires an enrolled IPv4 peer and does not enable source overrides. See [carrier and test matrix](CHANGELOG_V7_ADDON_PROTOCOLS.md).
