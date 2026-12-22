# RC.2 · Graceful TCP updates on Linux

## When this works

An opt-in systemd supervisor owns one stable TCP listener. Each incoming connection
is assigned to one of two independently enrolled local daemons. It keeps that
worker until the stream finishes or the drain deadline expires. Subsequent
connections use the selected worker. Updating the worker binary leaves the
supervisor running. A service restart, host reboot, lost peer, backend failure or
crash of the active worker can still interrupt connections.

Use this mode on a dedicated ingress node with two working routes to the same
application. It adds a local TCP relay and an extra process. The backend sees
the relay's address. It does not migrate a live socket owned by an older
unsupervised daemon. Schedule a maintenance window for the initial conversion,
the supervisor's own replacement and any return to the standard unit.

Each slot must contain exactly one enabled direct profile with one loopback
TCP mapping. The two listen ports must differ. Both mappings must name the
same target. UDP carriage, Layer 3, PROXY headers and profile quotas are
excluded. The automated rehearsal uses two independent peers. Validate that
both endpoints actually serve the same application and have capacity for
simultaneous workers. The supervisor does not synchronize configuration,
identity, counters, credentials or application state across slots.

## Prepare in a disposable environment

1. Install the RC.2 package using the matching root `install.sh`. Complete
   the two enrollments in independent data directories under
   `/var/lib/raah-daro/blue` and `/var/lib/raah-daro/green`. Give each directory
   to the raah-daro service user, restrict it to mode 0700 and keep keys private.
   Do not reuse node identities. Keep the original single-node directory for
   recovery.
2. Check each slot's `tunnels.yaml` independently. An example mapping for blue
   is `127.0.0.1:18101` to `127.0.0.1:8080`. Green could use
   `127.0.0.1:18102` to the same remote target. Verify that the intended
   backend returns HTTP 200 on a harmless readiness path.
3. Place the following JSON in `/etc/raah-daro/rollout.json`, readable by
   the service account, owned by root with group raah-daro and mode 0640.
   The example exposes the stable port only on localhost.

```json
{"listen":"127.0.0.1:18100","check":"/ready","drain_seconds":300}
```

Choose a numeric listening address and an unused unprivileged port. The probe
accepts an HTTP origin path with a 200 response and no redirects. It does
not negotiate TLS. Use `"check":"echo"` only for a raw byte echo application.
Never send an echo challenge to an arbitrary backend. If neither check is
appropriate, use standard installation mode.

4. With raah-daro, its panel and bot stopped, use the RC.2 installer in a
   maintenance window. The regular daemon's extra arguments in daemon.env
   are not forwarded to workers. Do not use this mode if they are required.

```bash
sudo bash install.sh enable-graceful
sudo systemctl start raah-daro.service
sudo rd health
```

The drop-in is `/etc/systemd/system/raah-daro.service.d/50-rollout.conf`.
The supervisor copy is `/usr/local/bin/raah-daro.supervisor`. The first slot is
blue. The last selected name is stored in `/var/lib/raah-daro/active-slot`.
Open the menu again after a switch to resolve the active directory. Older
workers may lack the health command. Use the explicit slot directory for tools
that do not read the marker. Verify an application request via the stable
port before moving traffic.

## Update, rollback and diagnosis

Use the RC.2 root installer for both operations. Keep the separate panel and
bot services inactive during rollout. The legacy quick installer, earlier
installer scripts, self-updaters and manual service restarts do not implement
this handover protocol. Never change slot bindings during a switch.

```bash
sudo bash install.sh update --offline ./raah-daro-linux-amd64
sudo bash install.sh rollback
```

Use the matching architecture and trusted SHA256SUMS. The supervisor starts
the inactive slot or reuses a still-draining worker with the same binary digest.
It requires a healthy daemon profile and two consecutive successful end-to-end
checks on new connections within an 18-second gate. Only then does it switch
new admissions. A rejected candidate leaves the active route selected and
the installer restores the original executable. The check is a deployment
gate, not a continuous post-deployment failover policy. After a timeout or
interrupted installer, compare the active marker, running worker version,
installed version, and actual client responses before retrying.

Draining ends on the last disconnect or at the configured limit (1–86400
seconds). Connections still open at the deadline can be closed. A third
distinct build is refused while both slots are occupied. Manual rollback
swaps the binary, not changes to the application or its data. A worker that
was still draining can receive new sessions again after revalidation.

To restore standard service mode, stop the service, run
`sudo bash install.sh disable-graceful`, review the original data directory
and daemon.env, then start the standard unit in a maintenance window.

## Live configuration boundaries

The existing profile watcher can update the shared bandwidth budget, add
listeners and reorder mappings without replacing active TCP streams or UDP
associations. A failed addition retains the original listeners and rate.
Removing or retargeting a mapping, changing max connections, endpoint or
carrier can replace a profile. Reaching a traffic quota or disabling the
profile can deliberately stop it. In supervised mode keep one mapping per
slot and coordinate both configurations independently.

## Tests

The operator workflow runs a standard systemd restart baseline and then
`tests/e2e/rollout_lab.py` on a fresh hosted VM. The test keeps connections
open through update and rollback, compares worker selections and binaries,
checks new requests and injects unhealthy candidates. It deliberately refuses
to run on an existing installation. For the two-hour standalone daemon test,
the workflow accepts the commit marker `[soak-2h]`. Ordinary pushes use 900
seconds. A successful sampled test does not prove continuous availability.
