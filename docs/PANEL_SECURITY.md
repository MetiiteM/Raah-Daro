# Panel account security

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
