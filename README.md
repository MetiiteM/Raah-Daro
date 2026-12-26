# Raah-Daro

Encrypted server-to-server tunnels with Ed25519 mutual TLS 1.3, direct and reverse connections, ten transports, optional L3 TUN, a terminal menu and a self-hosted web panel.

[![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-007D9C)](go.mod)
[![Linux amd64 and arm64](https://img.shields.io/badge/Linux-amd64%20%7C%20arm64-334155)](https://github.com/MetiiteM/Raah-Daro/releases)
[![MIT License](https://img.shields.io/badge/license-MIT-217346)](LICENSE)

[Release notes](https://github.com/MetiiteM/Raah-Daro/releases/tag/v2.1.0) · [Operator guide](docs/GUIDE.md) · [Tunnel configuration](docs/TUNNELS.md) · [Graceful updates](docs/GRACEFUL_UPDATES.md)

## Quick start

On each Linux server, run the following in a **root Bash shell**. The installer needs systemd, curl, flock, and standard Linux utilities. It downloads the binary for your CPU and verifies its SHA-256 checksum. No Go or Python installation is required.

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/MetiiteM/Raah-Daro/main/install.sh)
```

This command uses the installer on `main` and the latest stable release. If none exists, it selects the newest published prerelease. **It does not install the code from a development branch.** For a private copy, use [authenticated or offline installation](docs/GUIDE.md#installation).

Already installed? Run `rd version` to identify the build and `sudo rd` to reopen the menu. An update can restart active services. Save a backup before updating and see the [operator guide](docs/GUIDE.md) for rollback instructions.

On a fresh interactive install, the 3-entry menu opens automatically:

1. **Setup Iran** — choose Reverse (recommended) or Direct, pick Quick or Custom, choose from 10 transports (or L3 TUN), save directly to `tunnels.yaml`, and copy the single generated `rd://...` link (with terminal QR code).
2. **Setup Kharej** — paste the `rd://...` link (or run `sudo rd addtunnel 'rd://...'`). Keep the first menu open until pairing finishes. In Direct mode, confirm the Iran pairing address separately from the Kharej tunnel address.
3. **Manage** — Review tunnels, run a connection test, open usage history, configure the panel or local proxy, diagnose problems and manage backups.

Treat setup links as secrets. Online pairing tokens expire after 15 minutes and can be used once. Verify both profiles with `rd status`. Importing an offline profile alone does not confirm reciprocal pairing or forwarding.

To reopen the menu from a root SSH session, run:

```bash
rd
```

For headless dual-side connection testing:

```bash
rd test host --host IRAN_IP      # Run on Iran; prints one join command
rd test join 'RD-TEST1|...'      # Run on Kharej; live Reverse + Direct sync
```

From a non-root account with administrator privileges, use `sudo rd`.

### Operations and recovery

Use **G** in `rd` to check existing Blue and Green profiles and prepare a
[graceful rollout](docs/GRACEFUL_UPDATES.md). **U** opens the update center.
The web panel also shows worker health, versions, open streams and pending
approvals. See [capacity tests](docs/CAPACITY.md) for local load measurements.

TCP Resume is off by default, including during graceful updates. For long-lived connections
on unstable links, test [negotiated Resume](docs/TUNNELS.md#tcp-resume)
on both endpoints. It needs a surviving session to recover a stalled stream
and can substantially reduce single-stream throughput.

Use `rd health` or press **H** in `rd` for a read-only installation report.
`rd health --json` returns exit code 0 when local checks pass, 1 when setup
needs attention and 2 for invalid usage. Check a client request separately.

Regular updates restart active services. [Graceful TCP updates](docs/GRACEFUL_UPDATES.md)
require an explicitly prepared two-slot installation. Changing a profile's
rate, raising its quota or adding a mapping can be applied live. Removing
or replacing a target can still interrupt active traffic.

### Offline installation

Transfer the current Bash installer, the matching Linux binary, and its `SHA256SUMS` from a trusted source to the same directory. For ARM64, replace `amd64` with `arm64`.

```bash
sudo bash install.sh --offline ./raah-daro-linux-amd64
```

Keep the binary's original filename so it matches the entry in `SHA256SUMS`. A checksum error stops the install. Recheck that both files came from the same release. On a fresh node, configure the tunnel before expecting the daemon to be active.

### First checks

| Symptom | What to check |
| --- | --- |
| No menu appeared | Run `/usr/local/bin/rd version` to verify installation. Open an interactive SSH session and run `sudo /usr/local/bin/rd`. |
| Missing `flock` | Install the Linux distribution's `util-linux` package, then retry. |
| The profile exists but the connection is down | Check `sudo rd status --dir /var/lib/raah-daro` on both nodes and run the connection test from Manage. Verify the forwarded service separately. |

## Web panel

![Dashboard showing the active route, resource usage and tunnel status](docs/images/dashboard.png)

The panel supports English and Persian. The dashboard above uses sample data. Use **Tunnels** to review port changes before saving. A listener accepts connections on its own server and forwards to the service on the peer. Pairing links omit local listeners by default.

**Link test** compares direct and reverse paths. **Monitor** shows events and traffic history. **Settings** includes diagnostics, access controls and backups.

## Key features

- **Multiple tunnels** — Define direct and reverse tunnels together in [`tunnels.yaml`](docs/TUNNELS.md), with independent settings for each tunnel.
- **Peer authentication** — Pair nodes using short-lived codes and pin Ed25519 identities for mutual TLS 1.3.
- **Continuous health checks** — Track path quality and fail over when a path fails. Hybrid routing waits for a stable recovery before returning to the primary.
- **Bidirectional link tests** — Compare direct and reverse connections with separate upload, download, and stability results.
- **Optional management tools** — Use the web panel with passkeys or TOTP two-factor authentication, enable Telegram alerts, and create encrypted backups.

## Transports

| Name | Transport |
| --- | --- |
| `tcp-tls` | TLS over TCP |
| `wss-tls` | WebSocket over TLS |
| `h2-tls` | Multiplexed HTTP/2 streams |
| `split-http` | Separate HTTP download and pipelined upload requests |
| `quic` | Native QUIC over UDP |
| `udp-obfs` | QUIC with padded UDP framing |
| `wg-udp` | Authenticated UDP with WireGuard-style framing |
| `asymmetric-quic` | Optional asymmetric QUIC transport |
| `dnstt` | Low-bandwidth DNS TXT transport, disabled by default |
| `icmp` | Emergency ICMP Echo (`icmp://`, `RoleEmergency`), opt-in and disabled by default |

## Common commands

| Task | Command |
| --- | --- |
| Show the installed version | `rd version` |
| Inspect node status | `sudo rd status --dir /var/lib/raah-daro` |
| Check the daemon | `sudo systemctl status raah-daro` |
| Follow logs | `sudo journalctl -fu raah-daro` |
| Inspect node diagnostics | `sudo rd doctor --mask` |
| Migrate legacy `daemon.env` | `sudo rd migrate` |
| Compare both directions | `rd test host --host IRAN_IP` |
| List installer options | `bash install.sh --help` |

See the [operator guide](docs/GUIDE.md) for updates, rollback, and removal, or browse the [documentation](docs/).

## Layer 3 and Layer 4

Profiles default to Layer 4 port forwarding. Linux operators can opt into a point-to-point IPv4 TUN interface with `mode: l3` over pinned TCP-TLS. This requires access to the TUN device and network administration privileges. Setup does not grant additional capabilities automatically.

See [the profile reference](docs/TUNNELS.md#optional-layer-3-profiles) for paired configurations, constraints, and [explicit UDP settings](docs/TUNNELS.md#udp-profile-settings). The catalog includes ten transports, including the opt-in emergency `icmp://` (ICMP Echo) carrier.

## Operator tools

| Task | Command |
| --- | --- |
| Export a checksummed profile | `rd link export --tunnel office` |
| Import a trusted profile | `rd link apply 'rd://PAYLOAD'` |
| Start a local SOCKS5 listener | `rd proxy enable socks5 127.0.0.1:1080` |
| Inspect or stop the listener | `rd proxy status` or `rd proxy disable` |

The local proxy also supports HTTP CONNECT and optional credentials. Linux link tests report IPv4 path MTU and a recommended TCP MSS. Each profile can set a cumulative `quota_gb` and distribute connections across healthy TCP backends using `|` in the target.

See [setup links, quota controls, backend pools and diagnostics](docs/TUNNELS.md) for configuration examples and limits. These features require a build from this branch on the participating nodes.

## Checking tunnel health

Run `sudo rd doctor` for a read-only report. Use `sudo rd doctor --json --mask` to redact IP addresses before reviewing a report for sharing. Profile names and paths may still identify your installation. Failures return exit code 1. Add `--strict` to treat warnings as failures too.

| Observation | Meaning |
|---|---|
| Daemon active | The local status API responded. Check each profile separately. |
| Pairing incomplete | The profile still needs a verified peer identity. See recovery below. |
| Waiting or stale | The current path could not be confirmed. An UP sample older than 10 seconds is stale. |
| UP with local or remote ports | A path is active and at least one mapping is reported. Check the application separately. |
| Remote mappings unknown | There is no local mapping and no current report from the peer. |
| No mappings on either node | The path is up, but neither node reports a forwarding port. L3 profiles do not require port mappings. |

Doctor does not send test traffic or change profiles. An idle tunnel can be healthy. To confirm end-to-end availability, verify a request through the intended service.

## Reading connection test results

In the two-node Connection Test, **Quick** measures echo stability, latency and loss. It skips throughput transfers. **Standard** and **Deep** also measure upload and download. The average includes slow starts and stalls during the transfer. The peak is a separate measurement.

Direct and Reverse are ranked separately. A healthy result takes precedence over an unstable result, followed by the higher score. An incomplete speed result cannot win. If no eligible result remains, there is no recommended preset. Quick scores describe echo quality only.

## Recovering an incomplete pairing

If both nodes already trust each other but one profile shows `pending_peer`, compare the remote node's `rd status` with the local `rd peers list`. Confirm the entire fingerprint and node ID. On the pending node, open **Manage → Tunnels → select the profile → Repair pairing** or run

```sh
sudo rd link repair --tunnel NAME --peer NODE_ID --fingerprint FULL_SHA256_HEX
```

This updates one pending peer reference and saves the previous YAML as `tunnels.yaml.bak`. It preserves other profiles, mappings and existing trust records. Verify the connection on both nodes and test a configured mapping separately. If the peer is missing or revoked, review trust before pairing again. Reimporting a duplicate profile is rejected.

## Updating an existing installation

In regular mode, the root `install.sh` update and rollback commands restart active Raah-Daro units using the managed executable. Allow for a brief interruption. Three consecutive process checks verify a stable PID and the executable on disk. If recovery fails, inspect systemd before retrying. Check tunnel status separately after an upgrade.

For a prepared supervised installation, follow the [Graceful update procedure](docs/GRACEFUL_UPDATES.md#update-rollback-and-diagnosis).
Rollback swaps the binary only. Back up configurations and state separately.

## Building from source

Use Go 1.26 or later, GNU Make, and the checked-in vendor directory. The release workflow uses Go 1.27.4. Race tests require a C compiler on Linux.

```bash
make build     # Build bin/raah-daro
make check     # Check formatting, run vet and tests, including race tests
make release   # Create Linux binaries, installers and SHA256SUMS in dist/
```

## License

Released under the [MIT License](LICENSE). Vendored dependencies retain their own licenses.
