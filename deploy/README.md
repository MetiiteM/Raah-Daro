# Manual Deployment & systemd Setup

Raah-Daro is modular by design: the core tunnel daemon (`raah-daro.service`) runs independently of optional sidecars (`raah-daro-panel.service`, `raah-daro-bot.service`), and Raah-Daro never modifies firewall rules, kernel `sysctl` parameters, or system files automatically.
Follow these explicit steps to deploy safely as a dedicated non-root user.

## 1. Verify binary checksum and install
```bash
sha256sum ./bin/raah-daro
sudo install -m 0755 ./bin/raah-daro /usr/local/bin/raah-daro
```

## 2. Create non-root system user and data directory
```bash
sudo useradd --system --home-dir /var/lib/raah-daro --create-home --shell /usr/sbin/nologin raah-daro
sudo chmod 0700 /var/lib/raah-daro
```

## 3. Initialize identity, pair nodes, and configure mappings (as `raah-daro` user)
```bash
sudo -u raah-daro /usr/local/bin/raah-daro init --dir /var/lib/raah-daro --role primary
sudo -u raah-daro /usr/local/bin/raah-daro doctor --dir /var/lib/raah-daro
```

## 4. Configure environment & install systemd unit
```bash
sudo mkdir -p /etc/raah-daro && sudo chmod 0750 /etc/raah-daro
sudo cp ./deploy/daemon.env.example /etc/raah-daro/daemon.env
sudo chmod 0640 /etc/raah-daro/daemon.env
sudo chown root:raah-daro /etc/raah-daro/daemon.env

# Edit /etc/raah-daro/daemon.env with explicit --listen / --connect endpoints
sudo cp ./deploy/raah-daro.service /etc/systemd/system/raah-daro.service
sudo systemctl daemon-reload
sudo systemctl enable --now raah-daro
```

## 5. Verify status safely
```bash
sudo -u raah-daro /usr/local/bin/raah-daro status --dir /var/lib/raah-daro
sudo -u raah-daro /usr/local/bin/raah-daro paths --dir /var/lib/raah-daro
sudo -u raah-daro /usr/local/bin/raah-daro logs --dir /var/lib/raah-daro --tail 50
```

## 6. Read-Only Web Panel & Prometheus Metrics (Phase 5)
The embedded web panel is strictly read-only (`GET`/`HEAD` only) and defaults to loopback (`127.0.0.1`).
Access remotely via SSH local port forwarding (`ssh -L 8088:127.0.0.1:8088 ...`):

```bash
# Standalone decoupled panel process:
sudo -u raah-daro /usr/local/bin/raah-daro panel --dir /var/lib/raah-daro --listen 127.0.0.1:8088

# Or embedded read-only listener inside daemon args:
# --panel-listen 127.0.0.1:8088 --panel-token "<random-bearer-token>"
```

Prometheus metrics are served at `GET /metrics` (on both the local Unix socket API and the read-only panel).

## 7. Independent Telegram Alert Bot — Kharej Server Only (Phase 5)
Deploy the Telegram bot **only on the Kharej (foreign) server** so Telegram Bot API calls do not cross restricted domestic links and never impact the tunnel Data Plane:

```bash
# Supply bot token via env var to keep shell history clean:
export RAAH_DARO_BOT_TOKEN="<your-telegram-bot-token>"
sudo -u raah-daro -E /usr/local/bin/raah-daro bot init --dir /var/lib/raah-daro --chat-ids 123456789
unset RAAH_DARO_BOT_TOKEN

# Verify 0600 permissions and inspect redacted status:
sudo -u raah-daro /usr/local/bin/raah-daro bot status --dir /var/lib/raah-daro

# Disable / re-enable the module later without losing keys or chat IDs:
sudo -u raah-daro /usr/local/bin/raah-daro bot disable --dir /var/lib/raah-daro
sudo -u raah-daro /usr/local/bin/raah-daro bot enable --dir /var/lib/raah-daro

# Install independent systemd service (no failure propagation to tunnel daemon):
sudo cp ./deploy/raah-daro-bot.service /etc/systemd/system/raah-daro-bot.service
sudo systemctl daemon-reload
sudo systemctl enable --now raah-daro-bot
```

## 8. Read-Only Xray & 3x-ui Port Mapping Integration (Phase 6)
Raah-Daro **never accesses `x-ui.db` directly, never edits Xray JSON configs, and never restarts existing proxy services**. Discovery is strictly read-only via Xray config inspection or the 3x-ui Panel REST API:

```bash
# On Kharej server (pass 3x-ui password via env var to keep shell history clean):
export RAAH_DARO_XUI_USER="admin"
export RAAH_DARO_XUI_PASS="<your-panel-password>"
sudo -u raah-daro -E /usr/local/bin/raah-daro integrate discover --xui-url http://127.0.0.1:2053 --json > /tmp/kharej-inbounds.json
unset RAAH_DARO_XUI_USER RAAH_DARO_XUI_PASS

# Or read-only from Xray JSON config(s) on Kharej:
raah-daro integrate discover --xray-config /usr/local/x-ui/bin/config.json --json > /tmp/kharej-inbounds.json

# On Iran primary node — preview plan (dry-run, detects conflicts & auto-matches acceptProxyProtocol):
sudo -u raah-daro /usr/local/bin/raah-daro integrate plan --dir /var/lib/raah-daro --from-discovery /tmp/kharej-inbounds.json --emit-commands

# Apply cleanly into mappings.json (creates 0600 mappings.json.bak before writing):
sudo -u raah-daro /usr/local/bin/raah-daro integrate apply --dir /var/lib/raah-daro --from-discovery /tmp/kharej-inbounds.json
```

## 9. Encrypted Backups, Signed Updates, Auto-Rollback & Air-Gapped Install (Phase 7)
Raah-Daro encrypts state backups (`AES-256-GCM` + `PBKDF2-HMAC-SHA256`), verifies releases offline using `Ed25519` + `SHA-256` before touching disk, saves pre-update `.bak` binaries, and **automatically rolls back** if post-swap health checks fail. Never relies on `curl | bash`.

### Encrypted Node State Backup & Verified Restore
```bash
# Supply passphrase via env var to keep shell history clean:
export RAAH_DARO_BACKUP_PASSPHRASE="<strong-backup-passphrase>"
sudo -u raah-daro -E /usr/local/bin/raah-daro backup create --dir /var/lib/raah-daro --out /var/backups/raah-daro-node.rdbak
sudo -u raah-daro -E /usr/local/bin/raah-daro backup inspect --in /var/backups/raah-daro-node.rdbak

# Stop daemon, dry-run restore, then restore (automatically creates 0600 pre-restore snapshot first):
sudo systemctl stop raah-daro
sudo -u raah-daro -E /usr/local/bin/raah-daro backup restore --dir /var/lib/raah-daro --in /var/backups/raah-daro-node.rdbak --dry-run
sudo -u raah-daro -E /usr/local/bin/raah-daro backup restore --dir /var/lib/raah-daro --in /var/backups/raah-daro-node.rdbak --yes
unset RAAH_DARO_BACKUP_PASSPHRASE
```

### Signed Release Verification, Atomic Upgrade & Auto-Rollback
```bash
# 1. Generate offline Ed25519 signing keypair (keep private key offline!):
raah-daro update keygen --key-out ./release-signing.key --pub-out ./release-signing.pub

# 2. Sign release binary & produce SHA-256 + Ed25519 manifest:
raah-daro update sign --bin ./bin/raah-daro --key ./release-signing.key --version v0.7.0 --out ./bin/raah-daro.manifest.json

# 3. Verify & atomically upgrade target binary (with doctor + systemd service health probe):
#    On ANY health check failure, Raah-Daro automatically restores /usr/local/bin/raah-daro.bak.
sudo /usr/local/bin/raah-daro update apply \
  --bin ./bin/raah-daro \
  --manifest ./bin/raah-daro.manifest.json \
  --pub ./release-signing.pub \
  --target-bin /usr/local/bin/raah-daro \
  --dir /var/lib/raah-daro \
  --health-cmd "systemctl restart raah-daro && /usr/local/bin/raah-daro status --dir /var/lib/raah-daro >/dev/null" \
  --rollback-cmd "systemctl restart raah-daro" \
  --yes

# Manual rollback if ever needed later:
sudo /usr/local/bin/raah-daro update rollback --target-bin /usr/local/bin/raah-daro --dir /var/lib/raah-daro --yes
```

### Air-Gapped Offline Bundle & 24h Isolated Soak Test
```bash
# Package signed binary, public key, manifest, deploy units, SHA256SUMS & install-offline.sh:
raah-daro update bundle --bin ./bin/raah-daro --manifest ./bin/raah-daro.manifest.json --pub ./release-signing.pub --deploy-dir ./deploy --out ./bin/raah-daro-offline.tar.gz

# On air-gapped server:
sha256sum -c raah-daro-offline.tar.gz.sha256
tar -xzf raah-daro-offline.tar.gz && cd raah-daro-*/
sudo ./install-offline.sh --bin-dest /usr/local/bin/raah-daro --dir /var/lib/raah-daro --yes

# Execute isolated Linux netns long soak (defaults to DURATION=24h; example below 30m):
sudo DURATION=30m REPORT_INTERVAL=60s make soak
```

## 10. Anti-Censorship Stealth, Decoy WSS, Isolated Nginx & Panel 2FA (Phase 8)
All Phase 8 anti-censorship features preserve **end-to-end TLS 1.3 pinned Ed25519 SPKI mTLS** without ever relaxing authentication or automatically mutating global Nginx configs.

### Covert & Active-Probe Decoy Transport Profiles
```bash
# Server (Iran primary) with active-probe HTTP decoy defense on wss-tls + covert ALPN:
sudo -u raah-daro /usr/local/bin/raah-daro daemon --dir /var/lib/raah-daro \
  --listen 0.0.0.0:9091 \
  --listen-wss 0.0.0.0:9443/secret-tunnel-path \
  --stealth decoy \
  --wss-decoy-title "Edge Media Cache"

# Client (Kharej secondary) with covert ALPN, SNI camouflage, Host override & TLS ClientHello splitting:
sudo -u raah-daro /usr/local/bin/raah-daro daemon --dir /var/lib/raah-daro \
  --connect 198.51.100.10:9091,wss://198.51.100.10:9443/secret-tunnel-path \
  --stealth covert \
  --sni cdn.example.com \
  --wss-host cdn.example.com \
  --tls-fragment 24-64 \
  --tls-fragment-delay 500us-2ms
```

### Isolated Nginx `conf.d` Integration (Never Touches `/etc/nginx/nginx.conf`)
```bash
# 1. Preview generated snippet & UDP/QUIC caveats without touching disk:
raah-daro nginx plan --server-name edge.example.com --ws-path /secret-tunnel-path --tunnel-upstream 127.0.0.1:9443

# 2. Apply isolated snippet (0600 .bak created before overwriting, validated via nginx -t,
#    and AUTOMATICALLY ROLLED BACK on any validation or reload failure):
sudo /usr/local/bin/raah-daro nginx apply \
  --out /etc/nginx/conf.d/raah-daro.conf \
  --server-name edge.example.com \
  --ssl-cert /etc/ssl/certs/fullchain.pem \
  --ssl-key /etc/ssl/private/privkey.pem \
  --ws-path /secret-tunnel-path \
  --tunnel-upstream https://127.0.0.1:9443 \
  --panel-upstream http://127.0.0.1:8088 \
  --reload --yes

# 3. Revert manually from .bak if needed:
sudo /usr/local/bin/raah-daro nginx rollback --out /etc/nginx/conf.d/raah-daro.conf --reload --yes
```
* **UDP / QUIC Limitation**: Nginx `http` `server {}` blocks only reverse-proxy HTTP/WebSocket over TCP (`wss-tls` carries tunneled UDP frames inside its multiplexed stream; raw external UDP/QUIC cannot share HTTP `location proxy_pass`).

### Optional Panel 2FA (RFC 6238 TOTP)
```bash
# Generate Base32 secret & otpauth:// QR provisioning URI:
raah-daro panel totp-init --issuer "Raah-Daro" --account "node-panel"

# Enforce both Bearer token and X-Raah-Daro-TOTP (via env var to avoid shell history):
export RAAH_DARO_PANEL_TOKEN="<bearer-token>"
export RAAH_DARO_PANEL_TOTP_SECRET="<base32-secret>"
sudo -u raah-daro -E /usr/local/bin/raah-daro panel --dir /var/lib/raah-daro --listen 127.0.0.1:8088
unset RAAH_DARO_PANEL_TOKEN RAAH_DARO_PANEL_TOTP_SECRET
```

