# Raah-Daro v7 platform plan

The working baseline is the December 16 source for v0.9.12. This document tracks development. The local release candidate has not been published or deployed.

## v1.0.0-rc.2 candidate audit

See [restart measurements](RC2_AUDIT_FA.md). SIGTERM and Ctrl-C close TCP admission and allow active streams up to `--drain-timeout` (default 2s, range 0s to 8s) to finish. A second signal forces shutdown. A longer drain delays new requests. Existing sockets cannot migrate between processes. UDP continuity is outside this guarantee. The outgoing process controls draining, so the first upgrade from older releases still interrupts open streams.

## v1.0.0-rc.1 candidate audit (historical)

The [six-phase audit](RC1_AUDIT_FA.md) records tested behavior and gaps. This is an unpublished candidate. The two deployed daemon and panel executables were byte-identical v0.9.12 builds. The independent rd-menu launcher still uses a separate binary. The default installer restarts only the daemon. A local status check does not guarantee forwarding or update the standalone panel. The quick installer's .prev and the signed update command's .bak are different rollback paths.

To repeat the upgrade exercise, use a dedicated unprivileged Linux amd64 sandbox with isolated loopback and temporary storage, a trusted copy of the old binary and the built dist directory. Run `python3 tests/installer/upgrade_pair.py /path/to/old-binary dist` inside the sandbox. The test uses temporary identities, legacy flags, synthetic port mappings and a process supervisor substitute. No production configuration is needed.

## 1. Reliability and verification — in progress

- Replaced unequal decay per ACK and loss with outcome counts over one second. The 100 monotonic buckets give 10 ms resolution. An event can expire up to 10 ms early. The counters measure reported outcomes, not later corrections of spurious losses.
- The controller remains opt-in. Its configured target now survives quic-go configuration normalization. Zero preserves the default. Compensation is capped at 50% loss and 2x nominal rate. The 16 MiB cap is applied before a potentially overflowing multiplication.
- Added deterministic tests for different outcome orderings, 0/20/30/40/50/90/100 percent loss, expiry, extreme RTT and config copying. These are calculations, not WAN throughput results.
- The Makefile checks seven vendored files before building, packaging or running check. Vendored tests are explicitly included in check because normal ./... excludes vendor.
- Split-HTTP remains sequential. Preserve ordering, cancellation, bounded memory and compatibility before accepting any change. Unauthorized TLS probes must not gain relay access.

### Offline maintenance

Keep a copy of the current vendor tree. Running go mod vendor directly replaces local customizations. The patch baseline was reconstructed locally from the vendored tree. It has not been compared to a pristine upstream checkout. After a vendor refresh, inspect the upstream diff and check applicability before applying anything.

```sh
git -c core.autocrlf=false apply --check patches/quic-go-brutal.patch
# Only after a clean applicability check and review on an unpatched tree
git -c core.autocrlf=false apply patches/quic-go-brutal.patch
make check-quic-patch test-quic-patch
```

Do not refresh the checksums just to clear a mismatch. Verify changes and re-run the tests.

## 2. Catalog and operating modes — existing transports implemented

The seven registered transports share display names across the API, CLI, terminal and web. Wire IDs and saved policy keys are unchanged. The catalog describes policy. ON permits real traffic but does not guarantee a connected path. OFF clears Enabled and RealTraffic in one policy update and keeps the health and load-balancing preferences for the next activation.

In the web catalog or terminal protocol menu, use the main switch for normal traffic. Advanced allows health-only operation and load-balancing preferences. Turning a health-only entry ON permits real traffic. Confirm disabling because it can interrupt sessions. The CLI accepts stable IDs from `raah-daro transport list`. For example, `raah-daro transport enable --health-check=true --real-traffic=false quic` selects health-only mode. Simple enable and disable preserve advanced preferences.

No profiles are created automatically. This catalog adds no new transports. WireGuard UDP and DNSTT are not registered.

December 17 validation used Go 1.27.2 linux/amd64 in isolated mount and network namespaces with loopback only. The internal and cmd race run and make check passed with Go caching enabled. An earlier run saw 49 sends recorded after all 50 UDP echoes arrived. The test now waits up to one second for post-write accounting and still requires exact totals. It passed 30 regular and 30 race runs. No forwarding code changed for this assertion. Chrome checks used a simulated API at 360, 390, 768, 1280 and 1440 pixels. CLI checks used a temporary offline policy.

## 3. Profiles and resource isolation — daemon implementation

The opt-in [tunnels.yaml schema](TUNNELS.md) keeps legacy service flags intact and adds independently supervised named profiles. Each binds one paired peer to a direct or reverse endpoint. TCP and optional UDP mappings share connection and rate budgets. TCP mappings accept PROXY off, v1 or v2 and optional Linux MSS settings. Reload reconciles entries by name. No automatic migration or example profiles are installed. YAML v3.0.1 is vendored with its license for offline builds.

Linux amd64 verification used Go 1.27.2, private mount and network namespaces, loopback only and an unprivileged test user. Five uncached race runs of the profile package passed. While one path reconnected the other carried 48, 44, 57, 38 and 51 successful requests on an existing socket. A separate two-process binary smoke test received 140/140 replies on one connection during file-driven disable of its sibling, then verified both after re-enable. Both processes exited 0. The standalone internal and cmd race run and make check passed with Go caching enabled. The interactive menu link test now retries bind conflicts outside the usual Linux ephemeral port range. No production profiles were created or deployed.

## 4. Profile management, measurements and health

Named tunnels expose health, traffic and evidence of recovery in the daemon status, terminal and web panel. Authenticated heartbeat snapshots share listening port numbers, TCP/UDP flags and measured link-test summaries with the paired opposite endpoint. The receiver rejects malformed or repeated sequence numbers per session. See [profile monitoring](TUNNELS.md#profile-monitoring) for scope and limitations.

Quick link tests now transfer 512 KiB per direction for each measured protocol. Results from independently initiated tests at both ends are labeled relative to the viewing node and scored against a common reference. Doctor offers Persian and English remedies. The panel now edits local and explicitly delegated remote profiles through a separate pinned TLS 1.3 connection. See [Managed nodes](MANAGED_NODES.md) for consent, configuration, testing and history retention. The existing telemetry stream stays read-only. Automatic tests coordinate two quick sweeps and retain measured results across restarts. No enrollment, deployment or production profile was performed.

## 5. Operator experience — original acceptance criteria

Build on the existing bilingual web dashboard and terminal. Add per-tunnel health cards, sparklines, wizard, summary, reversible toggles and accessible mobile layouts. Test scoped, expiring, one-use pairing and setup imports without embedding private keys. Verify encrypted backup restore, CLI parity, live logs and deduplicated state-change alerts. Require authorization and confirmation for remote changes. Do not send real notifications during tests.

## 6. Release and recovery — original acceptance criteria

Build static Linux amd64 and arm64 artifacts with SHA256SUMS. Test private release installation without logging tokens, verified offline installation, systemd readiness, rd alias conflicts, preservation of .prev and automatic rollback. Exercise upgrades from the current independent panel and rd-menu installations in a disposable environment.

## Exit criteria

Use LF files and offline vendored builds. Each phase requires targeted tests and make check. Final validation requires the following on a compatible toolchain with a race-enabled C compiler.

```sh
go test -mod=vendor -race ./internal/... ./cmd/... && make check
```

### December 17 local results

Windows amd64, Go 1.27.4, module minimum Go 1.26, GOPROXY off.
Both explicit quic-go packages passed. Patch replay on a reconstructed clean tree matched all seven hashes with Git autocrlf disabled.
The non-race run over internal, cmd and web passed 28 packages and failed four. API and the failed session cases passed on isolated rerun. The nginx Unix file permission assertion and the first echo after reconnect in TestPathManagerAutoReconnectAndForwarding failed on both the baseline and modified tree. One retry of the core package also failed the reconnect churn test. The targeted Split-HTTP loopback test passed. No high-latency benchmark was performed.
Race testing could not start with CGO disabled. GNU Make is missing. Repeat the release gates on Linux before proceeding. No production service was modified.

### Linux follow-up on December 17

Multiplexed streams are now visible to the reader before the SYN write can elicit an immediate reply. An unsuccessful open removes the stream and returns any buffered credit. No request is replayed. A deterministic net.Pipe regression delivered a greeting and FIN before the local write returned. It failed three out of three times on the original mux and passed ten out of ten after the change.

The manager now derives connector visibility from the same snapshot as the live paths. While a dead session is being unregistered, its connector no longer reports CONNECTED with a missing path. The healthy backoff timer rechecks if the first sample is unhealthy. The integration test checks the first echo immediately after WaitForPath and polls for the subsequent asynchronous reset instead of sleeping a fixed 250 ms.

Tests ran under Linux amd64, Go 1.27.2, without root privileges in separate network and mount namespaces. Only the private loopback was up. The original reconnect test passed 10/10 on Linux before changes too, so the historical intermittent EOF cannot be attributed conclusively to a single race. After changes the first echo passed 10/10. Time from local path readiness to echo completion ranged from 0.591 to 3.331 ms, median 0.869 ms. This excludes the outage and reconnect handshake. No production traffic was interrupted for a test.

The race run for internal and cmd passed all 31 packages. Both explicit vendored QUIC packages separately passed with the race detector.

The first make check subsequently exposed an HTTP/2 response writer race during handler teardown. Handlers now synchronize with writers before returning. Split-HTTP shutdown and replacement close old connections outside the session map lock and old callbacks cannot remove replacement sessions. Four focused HTTP lifecycle and loopback tests passed 20 runs each under the race detector. The final combined race command and make check exited 0 with the standard Go test cache. This covers the reliability fixes, not a Split-HTTP throughput upgrade or a raw decoy relay. No release binaries were installed.

### Operator-defined profiles and future recommendations

Start with the operator's existing configuration. Never create, rename, enable or switch tunnels based on example workloads. Download, gaming and backup are optional labels for interpreting a test. A future report can rank sustained throughput for downloads, tail latency and jitter for interactive use, and availability and recovery history for backup. Show the deciding metrics, direction, sample count and freshness. With insufficient observations, say so instead of declaring a winner. Recommendations are advisory and must not mutate profiles.

## Phase 5 operator interface

The tunnel view includes aggregate live telemetry, per-profile RTT history, ports and a confirmed configuration switch. The six-step form creates disabled profiles by default. The peer import link carries readable configuration and requires review. Compact join codes preserve the one-use pairing proof and do not delegate administrative rights. The DNS template forwards ordinary DNS requests over an existing encrypted carrier. DNSTT remains unavailable.

The interactive menu adds profile actions, managed tests, live logs and signed binary maintenance. Archive coverage includes the default profile and node grant files. Telegram actions are opt-in and private, with single-use callbacks and live carrier checks. See the [Persian operator guide](OPERATOR_PHASE5_FA.md).

## Phase 6

### Linux releases

Run `make release` with Go matching `go.mod`, GNU Make and coreutils. The target checks the vendored QUIC patch, uses the embedded web files and builds with `CGO_ENABLED=0`. The output in `dist/` contains `raah-daro-linux-amd64`, `raah-daro-linux-arm64`, `quick-install.sh`, `install.sh` and `SHA256SUMS`. Run `make web` first when changing JavaScript. The older archive targets remain available.

Before publishing, review the source, choose an unused version such as `vX.Y.Z`, update `VERSION` and commit the changes. A matching version tag pushed to a public or private GitHub repository triggers `.github/workflows/release.yml`. The workflow checks the version, runs the race suite, `make check` and `make test-installer`, then uploads the five files using the job's contents-write token. Tags with a prerelease suffix go to a prerelease. The Bash installer uses `--version` to select a release. The older quick installer uses `--tag`. Never reuse a published tag for different builds.

### Alternative installation with quick-install.sh

Use Linux x86-64 or ARM64 with Bash, Python 3.8+, systemd and standard account tools. No Go compiler or git checkout is needed. Stage the reviewed `quick-install.sh` once via a trusted channel. Verify its checksum independently before running it as root. Set `GH_TOKEN` privately using a short-lived token with only Contents read permission on the selected repository. Avoid entering a literal token in shell history.

```bash
read -rs -p 'GitHub token: ' GH_TOKEN && export GH_TOKEN
sudo --preserve-env=GH_TOKEN bash ./quick-install.sh --repo OWNER/REPO
unset GH_TOKEN
```

From an existing root shell with the environment prepared, the install command is `bash ./quick-install.sh --repo OWNER/REPO`. Alternatively set `GH_REPO`. This downloads the checksum list and the asset for the current CPU from the same release metadata response. The token is excluded from child process environments and redirected asset requests. The script supports an independently obtained `--sha256 HEX` pin. SHA256 alone cannot establish the publisher's identity if both assets and checksums have been replaced. The separate signed manifest update commands remain available.

For a single command on a clean server with curl, set `GH_TOKEN`, `GH_REPO`, `RELEASE_TAG` and the independently verified `INSTALLER_SHA256` in a root shell. Use a trusted repository and tag. The command checks the private script before execution. It does not follow redirects with credentials.

```bash
( set -eu; umask 077; f=$(mktemp); trap 'rm -f -- "$f"' EXIT; printf 'header = "Authorization: Bearer %s"\n' "$GH_TOKEN" | curl -qfsS --config - -H 'Accept: application/vnd.github.raw+json' "https://api.github.com/repos/${GH_REPO}/contents/scripts/quick-install.sh?ref=${RELEASE_TAG}" -o "$f"; printf '%s  %s\n' "$INSTALLER_SHA256" "$f" | sha256sum -c -; bash "$f" --repo "$GH_REPO" --tag "$RELEASE_TAG" )
```

The default installation creates a non-root service account and state directory, an empty argument file if absent, the hardened systemd unit and an `rd` alias. It does not choose a node role or create a tunnel. Run `sudo rd` to initialize the node, pair it and configure endpoints or a valid profile file. When ready run `sudo systemctl enable --now raah-daro.service`. Check `sudo rd status --json`. An existing unrelated `rd` or a symlinked binary blocks installation. Custom unit layouts and non-default data paths require separate review.

### Offline and update examples

Transfer the reviewed installer, the correct binary and `SHA256SUMS` together. The binary may be renamed. The checksum file uses original release asset names. An explicit trusted digest can replace the adjacent list.

```bash
sudo bash ./quick-install.sh --offline /media/usb/raah-daro
sudo bash ./quick-install.sh update --probe-port "$ECHO_MAPPING_PORT" --offline /media/usb/raah-daro --sha256 "$TRUSTED_SHA256"
sudo --preserve-env=GH_TOKEN bash ./quick-install.sh update --probe-port "$ECHO_MAPPING_PORT" --repo OWNER/REPO --tag "$RELEASE_TAG"
sudo bash ./quick-install.sh rollback --probe-port "$ECHO_MAPPING_PORT" --sha256 "$OLD_SHA256"
```

Use a dedicated loopback TCP mapping to a controlled echo service on the peer. Each `--probe-port` (up to four) receives 16 random bytes which must return unchanged. Never target customer ports or arbitrary services. Explicit `--local-only` skips forwarding checks. Before replacing a running default installation, the installer checks disk space, inodes, version, stable MainPID and forwarding. Allow the candidate size plus 65 MiB on the executable volume (129 MiB for online updates) and 64 MiB free on the state volume. The default health window is 4s per check. Set `--health-timeout` (2–30 seconds) for slow peers. Automatic recovery allows at least 15 seconds for verification and exits early on success. Wait for stable connectivity before another change.

The installer saves the binary as `.prev` and atomically replaces it. It verifies the daemon, restarts an active standalone panel using that binary, checks the panel process and aligns rd and the recognized legacy rd-menu launcher. Other services are excluded. Check the panel API separately. On failure it attempts restoration and returns nonzero. Inspect logs if recovery is unverified. Rollback requires the trusted digest of the previous executable. Preserve independent backups of configuration and binaries. The signed updater's `.bak` is separate. Power loss and SIGKILL can interrupt recovery.

### Verification

```bash
go test -mod=vendor -race ./internal/... ./cmd/... && make check
make test-installer
```

The installer integration test needs Python 3 and binutils. It verifies ELF metadata for both targets, executes the host architecture, checks checksum rejection, simulates private release responses and exercises live local daemon recovery with a substitute for systemd. No GitHub account or running system service is required.

On the isolated Linux amd64 host (Go 1.27.2), `make test-installer` and `go test -mod=vendor -race ./internal/... ./cmd/... && make check` exited 0. The first race pass covered 34 packages. The full check included web tests, both vendored QUIC test targets, formatting, shell syntax, LF and vet. The lab reinstalled the same build for the positive update scenario, then verified automatic restoration after a deliberately broken candidate. The ARM64 ELF was checked statically. No public or private release was published and host systemd was not exercised.
