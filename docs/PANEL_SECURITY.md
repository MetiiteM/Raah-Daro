# Panel account security

## Diagnostics and support reports

Open **Settings → Doctor** for a snapshot of checks, recent log counts and outages. Refresh to sample again. **Live logs** opens the monitor with the latest 100 entries. It polls every ten seconds while visible and supports search, severity filtering and pause. Counts refer to entries, not repeated messages.

Outage history uses the daemon's last 256 events. Losing one path or switching routes does not count as a full outage. An incomplete interval has unknown duration. Ongoing durations use the daemon's observation time. The event window can roll over or reset on restart.

The JSON download and clipboard share the same restricted fields. Only known check categories and statuses, severity counts, outage durations and recovery flags are included. The report excludes log messages, file paths, addresses, identifiers, free-form suggestions and timestamps. Unavailable sources return null. Review screenshots separately because the local view includes more detail.

## Backups and system status

**Settings → Backup & System** shows the panel host platform, logical CPU count, panel and daemon versions, and the systemd state of the daemon, panel and bot. Unknown means the service manager did not report a state. The daemon badge uses the daemon API independently.

Use HTTPS or localhost. Backup operations require an authenticated browser session, enabled management controls and a configured node directory. The panel handles one archive at a time. It uses private temporary storage and removes the working directory after the request.

- **Create and download** requires a complete node identity. Choose a separate passphrase of at least 12 characters, confirm it and enter the current panel password if configured. The server creates the encrypted CLI-compatible RDBK2 archive. The browser checks its SHA-256 digest before starting the download. Store the passphrase separately. The archive contains sensitive material including the node private key and any tracked bot and panel configuration. It is a configuration backup, not a disk image.
- **Verify and preview** uploads the encrypted archive and its passphrase to the panel. The limit is 64 MiB. Verification checks encryption, archive structure and file digests. Review the source node and the list of new, existing or blocked files. A different node ID triggers a warning when the daemon reports its ID. Existing regular files are marked for replacement even if their contents match. The preview neither writes node files nor runs a restore. It does not guarantee that a live restore can proceed.

Actual restoration remains a separate CLI operation. Keep the original archive until you have verified recovery in an isolated directory.

## Telegram alerts

Open **Settings → Alerts** to configure the bot. Only add trusted chat IDs. They also authorize bot commands. Leave the token blank to keep an existing one. If the panel uses `RAAH_DARO_BOT_TOKEN`, supply it separately to the bot service. The panel does not copy this override to disk. To change an API destination through the configuration API, supply an explicit token without an environment override.

**Save settings** writes `bot.yaml`. **Send test** contacts every saved chat after confirmation, even when monitoring is disabled. The result counts requests accepted by the API. It does not confirm that someone read a message. Restart the bot to apply changes or stop it after disabling monitoring. These service actions require systemd permissions and affect only `raah-daro-bot`.

All five events default to enabled. To mute selected events in YAML, use an inline list such as `muted_events: [route_switch]`. Other valid keys are `all_paths_lost`, `paths_recovered`, `daemon_unreachable` and `daemon_recovered`. Muted events are skipped when queued and discarded during queue delivery. The default `alert_cooldown: 30s` limits only route changes. The panel accepts 1–86400 seconds. The panel API preserves omitted preferences and accepts `muted_events: []` to unmute all events.

Open **Settings → Access & Security**. Tunnel control permissions and account settings are separate. A signed-in administrator can update the account when the server has persistent panel configuration, including when tunnel controls are read-only. Without persistent storage, this view reports status only.

## Password and sign-in

The password form requires the current password when one exists. Enter the new password twice. A successful change rotates the session key, signs out other browser sessions and renews the current one.

When token login is enabled alongside password login, select **Token** on the login form. If the panel requires a second factor, enter the authenticator code or explicitly switch to **Recovery code**.

## Browser sessions

Open **Sessions** to review sign-in time, last request and expiry. Browser and OS labels come from the browser and may be inaccurate. Background refresh also counts as activity. Use **Refresh** for a new snapshot. Revoke another session to reject its next authenticated request, or use **Logout** for this browser. Open event streams recheck access on updates and heartbeats. API tokens are managed separately.

After upgrading, sign in again once. Each panel process tracks up to 64 sessions, evicting the least recently active at capacity. With a persistent data directory and stable session key, sessions survive restarts. The panel stores hashed identifiers, device labels and timestamps in `panel-sessions.json`. Keep this file private and writable by the panel. Login and revocation save changes immediately. Activity timestamps are checkpointed on requests at most every five minutes between changes. Missing or invalid state requires a new login.

## Two-factor authentication

1. Select **Enable** under two-factor authentication.
2. Scan the QR code in an authenticator or enter the displayed setup key manually.
3. Submit the six-digit code to confirm enrollment.
4. Save the recovery codes privately before leaving the screen. The panel cannot show the same list again.

Each recovery code is single-use. **New codes** invalidates the entire previous set after confirmation. Disabling the second factor through this page requires an authenticator code.

## Passkeys

Use an eligible domain with HTTPS or localhost and a browser with WebAuthn JSON support. The form uses the server's eligibility result and the browser's available methods. If registration is unavailable, the panel shows an explanation. Enter a device label to register a key. The existing passkey login is a separate sign-in flow.

Keep a working sign-in method before removing a device. The page hides removal of the last passkey when there is no password or token fallback.

## Maintenance

The browser imports `web/static/security.js` on demand. It is embedded in the binary separately from the dashboard bundle. Rebuild the main bundle with `go run -mod=vendor ./scripts/build-web.go` after changing the files under `web/src/js`. Run `node --test tests/security-ui.test.cjs` and `go test -mod=vendor ./web ./internal/panel` to check the UI and server contracts.

## Usage history and peer comparison

Open **Monitor → History and comparison** to select a local tunnel and a 1, 6 or 24 hour window.
The authenticated `GET /api/v1/usage?name=<profile>` endpoint reads one profile at a time.
The terminal exposes the same local data under Manage, option 8, with UTC timestamps.

The daemon records interval RX/TX bytes, observed state changes and available RTT/loss
samples in `usage-history.json` under its data directory. It samples about once a minute
and on transitions. The file is replaced atomically with mode 0600. Retention is at most
24 hours and 1,800 samples per profile. A restart, counter reset or observation gap over
90 seconds breaks continuity. Missing observations do not prove an outage. These counters
describe observed traffic and are not a billing ledger or a client availability probe.

Export a JSON snapshot on the other node and open it in the local comparison view.
The browser compares both series over the same time window without uploading the imported
file. Check both clocks first. Exported samples omit profile names and addresses but still
reveal activity times, traffic volumes and health. Treat the file as sensitive.

### Automatic peer comparison (optional)

Use a separate, random 32-byte secret encoded as 64 hexadecimal characters. Never
reuse an administrator token or a pairing key. Set these variables in the respective
**panel** services' protected environments (not the daemon or a browser). Replace
all placeholders and restart the panels when ready.

On the node sharing one named profile, set:

```sh
RAAH_DARO_USAGE_SHARE_PROFILE=remote-profile
RAAH_DARO_USAGE_SHARE_KEY=<dedicated-secret>
```

On the authenticated panel showing the comparison, set:

```sh
RAAH_DARO_USAGE_LOCAL_PROFILE=local-profile
RAAH_DARO_USAGE_PEER_URL=https://peer.example/panel/
RAAH_DARO_USAGE_PEER_KEY=<same-dedicated-secret>
```

Use the peer panel's exact base URL with a trusted certificate. HTTP is accepted
only for literal loopback addresses in a local lab. The client does not follow
redirects or use proxy environment variables. The feed at `GET /api/v1/usage/feed`
accepts only its dedicated bearer token. This grants access to the selected
profile's time series even without a panel session. Keep that endpoint behind TLS
and restrict access to the management network. Unset the share key and restart
the sharing panel to revoke access. Changing the selected profile requires a restart.

Open Monitor → History & comparison and select the local profile. While visible,
the browser checks both snapshots every 30 seconds through its own panel. It
rejects a peer clock difference over 30 seconds or a latest peer sample older
than 90 seconds. Pausing or importing a file stops the automatic checks. The
charts share a time axis and scale. Align the two profiles yourself; names need
not match. These are observations, not proof of which host caused an outage.

### Terminal alert preferences

In `rd`, open Manage → 9 to view Telegram delivery settings, change the event
filters or adjust the cooldown (1–86400 seconds). Confirm the save, then restart
the bot separately to apply it. Protect the backup as carefully as the original
because it may contain the bot credential.

### Reading incident order

For live comparisons only, the panel considers the latest pair of completed
outages. It requires more than 30 seconds of overlap and the first recorded
outage to precede the other side's last healthy sample by more than 30 seconds.
Ambiguous overlaps and missing observations do not establish the order. Moderate
confidence means that a node *reported* failure earlier. This cannot identify
the cause of the failure. File comparisons cannot verify clock alignment.

Press `D` at the terminal home menu for status, 24-hour totals, gaps, the latest
observed outage and alert queue. Use Enter to refresh, N/P for pages, 8 for
history, 9 for alerts and 0 to return. Local history can include a private
`usage-history.json.delta` file. See [journal recovery](USAGE_SOAK.md).
