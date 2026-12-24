# Independent tunnel profiles

## Optional Layer 3 profiles

Omitting `mode` preserves the existing Layer 4 mapping behavior. Use `mode: l4` to make it explicit. A Linux `mode: l3` profile creates one nonpersistent point-to-point TUN device for a pair of private IPv4 hosts. Each side needs its own local configuration and a previously paired Ed25519 identity. Use a build containing this feature at both ends.

Example on the dialing node

```yaml
version: 1
tunnels:
  - name: lab
    mode: l3
    direction: direct
    peer_id: REPLACE_WITH_LISTENER_ID
    endpoint: tcp-tls://192.0.2.10:9443
    tun_name: rd-lab
    tun_cidr: 10.42.0.1/30
    peer_cidr: 10.42.0.2/30
    mtu: 1400
```

Example on the listening node

```yaml
version: 1
tunnels:
  - name: lab
    mode: l3
    direction: reverse
    peer_id: REPLACE_WITH_DIALER_ID
    endpoint: tcp-tls://192.0.2.10:9443
    tun_name: rd-lab
    tun_cidr: 10.42.0.2/30
    peer_cidr: 10.42.0.1/30
    mtu: 1400
```

Replace the documentation address with the listener's actual address. The outer endpoint uses TCP with pinned mutual TLS 1.3. Both sides must agree on the inner addresses and MTU. Packet records use ChaCha20-Poly1305 with separate directional keys derived from the authenticated session. A corrupt, repeated, or out-of-order record ends that session. Only packets matching the two exact inner addresses are accepted.

- Choose a unique `tun_name` of 1–15 ASCII letters, digits, periods, underscores or hyphens, starting with a letter or digit. The engine refuses to attach to an existing interface.
- `tun_cidr` and `peer_cidr` identify two distinct private IPv4 hosts. The device uses point-to-point host addressing. The prefixes do not export an entire subnet. Choose unused addresses that do not overlap local services or the outer path.
- `mtu` defaults to 1400. Explicit nonzero values must be 576–9000. Both hosts need access to `/dev/net/tun` and permission to administer the interface in their network namespace. The installer does not elevate the service or modify default routes, forwarding, NAT or firewall rules.
- Do not mix L3 with port mappings, `carry_udp`, MSS clamping, L4 resource limits or transport tuning. `quota_gb` is supported and counts inner packet bytes. Disabling a profile closes its interface. Use a local operator for privileged profile edits.
- Non-Linux builds can parse the configuration but refuse to start a TUN device. Use L4 profiles there.

## UDP profile settings

Existing `asymmetric-quic` profiles without the new fields retain their prior behavior. The explicit settings below apply to both direct and reverse profiles with an enrolled peer IPv4 address. The dialing address must match the recorded peer. No source address override is accepted.

| Field | Validation |
| --- | --- |
| `wire_profile` | Set to `udp` or `fake-tcp` to opt into explicit wire profile settings. |
| `mtu` | Zero selects the carrier default. The supported explicit range is 1350–9000. This setting is passed to the carrier configuration. The underlying QUIC initial packet size remains fixed. |
| `brutal_mbps` | Zero disables fixed pacing. Otherwise use 1–1000000 Mbps. |
| `fec_group` | Zero disables parity. Otherwise use 2–16. |

Use the profile-level fields for UDP/Fake-TCP. Do not also specify nonzero pacing or FEC under `fine_tune`. The transport catalog includes ten entries, including the opt-in emergency `icmp://` (ICMP Echo, `RoleEmergency`) carrier.

## Sharing a setup link

```bash
rd link export --tunnel office
rd link apply 'rd://PAYLOAD'
sudo bash install.sh apply 'rd://PAYLOAD'
```

The link carries **one local profile**, including its name, paired peer ID, direction, endpoint, mappings, UDP setting, quota limit, and tuning. It contains no private keys or usage counter. This is a copy of the local configuration for a node with the same peer relationship. It does not invert direction, exchange identities, or enroll a new peer. Pair the intended peer separately before activation. The existing web setup links and pairing codes keep their own formats.

Only import links from a trusted operator. A truncated SHA-256 checksum detects accidental changes. Anyone can construct a new valid link. Links expose endpoint and mapping details and can appear in shell history. A conflicting name is rejected. Online edits use the daemon's revision and paired-peer checks. Offline edits use `<dir>/tunnels.yaml` and can be staged before first startup. Use `link apply --dir /path 'rd://...'` or `link export --dir /path --tunnel office` to select another data directory. The installer passes the link to the installed CLI as the service user. Use a build that includes the link command.

## Quotas and backend pools

```yaml
version: 1
tunnels:
  - name: office
    peer_id: paired-node-id
    direction: direct
    endpoint: 192.0.2.10:9443
    quota_gb: 50
    preset: balance
    mappings:
      - "8443=127.0.0.1:2096|127.0.0.1:2097"
      - listen: "127.0.0.1:8080"
        target: "127.0.0.1:8081|127.0.0.1:8082"
```

A bare listen port binds to 127.0.0.1. The target addresses are resolved on the egress node. Separate up to 16 targets with `|`. Both peers need pool support. Each egress session rotates new TCP connections among healthy targets, tries alternatives on failure, and probes recently used pools every five seconds. A health check opens and closes a TCP connection. Existing connections stay on their chosen backend. UDP selects one address per flow and has no UDP health probe.

The optional `quota_gb` is a cumulative bidirectional allowance in decimal GB. Zero or omission means unlimited. The meter counts data-stream bytes in both directions, including forwarding headers, excluding session control traffic. The daemon checkpoints changed counters atomically each second and at shutdown beside the profile file as `<name>.quota.json` (special characters are escaped). An abrupt crash may lose the latest unflushed changes. Back up these files with the profiles. Renaming a tunnel selects a different counter. Reusing a name retains its prior usage.

At the limit, the profile stops and reports `LIMIT_REACHED`. Raise the limit above current usage or set it to zero to resume an enabled profile. The daemon checks the file every 750 ms. Peer availability and connection negotiation still affect time to first traffic. A manually disabled profile stays off.

The panel shows usage and the limit, with amber at 70% and red at 90%. Edit the limit in the tunnel editor or use the authenticated local panel API.

- `GET /api/v1/tunnels/quota?name=office` returns the profile status, including `quota_gb`, `used_bytes` and `limit_reached`. Omit the name to list all profiles.
- `POST /api/v1/tunnels/quota` with JSON `{"name":"office","quota_gb":75}` updates only the selected limit through the profile editor. Interactive controls and normal write authorization are required.

## Path MTU and TCP MSS

Linux link tests send authenticated, non-fragmentable IPv4 UDP probes to the receiver's TCP base port number **over UDP**. A binary search checks 1200 through 1500 bytes, including IP and UDP headers. The small authenticated reply confirms outbound delivery. This measures the client-to-receiver network path, not each carrier's inner payload size. Packet loss can lower the estimate.

`path_mtu` and `recommended_mss` appear in the report. The IPv4 TCP recommendation subtracts 40 bytes for standard headers. Review any extra encapsulation overhead before setting `tcp_mss_clamp`. No settings change automatically. Unsupported platforms, IPv6-only paths and unavailable probes show unavailable values (zero in JSON).

## Local proxy

```bash
rd proxy enable socks5 127.0.0.1:1080
rd proxy status
rd proxy disable
rd proxy enable http 127.0.0.1:8080 --user operator --pass PASSWORD
rd proxy disable
```

The running daemon owns one loopback TCP listener. SOCKS5 supports CONNECT and optional username/password authentication. HTTP CONNECT supports optional Basic proxy authentication. Supply both credentials or neither. Prefer the menu for a hidden password prompt. Without authentication any local process can use the listener. Connections use the daemon host's ordinary network routes. To use a forwarded service, target its local mapping. Disabling the proxy or stopping the daemon closes active connections. Settings are in memory only.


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

## TCP Resume

Named TCP/TLS profiles can negotiate stream recovery when both peers support
it. Ordinary daemons default to off. For an isolated test, add `--resume-tcp`
to the **existing** daemon arguments on both endpoints. For a standard unit
installed by the root script, preserve all other values in `RAAH_DARO_ARGS`
in `/etc/raah-daro/daemon.env`. Applying changed arguments requires restarting
the relevant daemon during maintenance. Remove that flag to opt out.

A [supervised direct worker](GRACEFUL_UPDATES.md#tcp-session-isolation)
defaults to off too. To opt in, set `RAAH_DARO_ROLLOUT_RESUME_TCP=1` in the
supervisor environment and restart it during maintenance. The opposite
daemon must opt in with `--resume-tcp`. Mixed UDP and
L3 profiles do not participate. No YAML resume flag is required. Use
`fine_tune: {pool_size: 2}` on a direct profile to keep a second session
available. Explicit pool sizes override the supervised default.

Resume keeps one unacknowledged frame per direction. Throughput depends
on frame size, latency and loss. Compare download and upload separately
with identical payloads, concurrency and session counts. Prefer ordinary
forwarding when bulk speed matters more than session recovery. An outage
affecting every session can still interrupt applications.

## Additional profiles

The same direction and peer checks apply to `wg-udp` and `dnstt`. DNS is emergency-only and requires an explicit endpoint. `asymmetric-quic` accepts a unicast IPv4 endpoint with no URL options, requires an enrolled IPv4 peer and does not enable source overrides. See [carrier and test matrix](CHANGELOG_V7_ADDON_PROTOCOLS.md).

## Choosing where a port opens in 2.1

The listener accepts clients on its own host. The target is reached from the opposite host. Direct and reverse describe which peer dials the tunnel. Either peer can own a listener.

For a local web service on server B, create a forward on A such as `127.0.0.1:8080=127.0.0.1:80`. Leave forwarding rules out of the pairing link. Import it on B and test port 8080 on A. To accept connections on B instead, configure the forward there or choose the importing host in the terminal wizard. Mirroring opens a second listener with the same address and reverses the target perspective. Check both hosts for conflicts and unintended public exposure.

New interactive pairing exports omit mappings by default. For the panel, request `GET /api/v1/tunnels/{name}/link?include_mappings=true` to include them. Pass `accept_mappings` on import to accept or drop included listeners. Omitting the import field retains the legacy behavior for API clients. Existing profiles and offline configuration links are unchanged.
