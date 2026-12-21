# Panel account security

Open **Settings → Access & Security**. Tunnel control permissions and account settings are separate. A signed-in administrator can update the account when the server has persistent panel configuration, including when tunnel controls are read-only. Without persistent storage, this view reports status only.

## Password and sign-in

The password form requires the current password when one exists. Enter the new password twice. A successful change rotates the session key, signs out other browser sessions and renews the current one. This page does not enumerate individual sessions.

When token login is enabled alongside password login, select **Token** on the login form. If the panel requires a second factor, enter the authenticator code or explicitly switch to **Recovery code**.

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
