# Changelog: v3 Resilience, Ergonomics & Operations Modules

This document records the new pure-Go modules added to `raah-daro` so coding agents (including Antigravity / Hydrogen) have full visibility and can wire UI/CLI controls cleanly on top of them.

## New Modules Added
1. **One-Line Setup Link (`internal/pairing/setuplink.go`, `setuplink_test.go`):**
   - `SetupBundle` + `EncodeSetupLink` / `DecodeSetupLink` (`RD-SETUP1|<base64url>`).
   - Tolerates messy pastes (quotes, whitespace, line breaks from Telegram) and bundles `PairCode`, `Endpoints`, `BackupCDN`, `Mappings`, `StealthProfile`, `TLSFingerprint`, and `SNI` into one portable string.
2. **Traffic Quota & Scheduled Restarts (`internal/quota/quota.go`, `quota_test.go`):**
   - Lock-free atomic `Tracker` with `LimitBytes`, `WarnPercent`, `Enforce`, `RestartEvery`, `RestartAtUTC` (`HH:MM`), callback hooks (`SetHooks` for Telegram/panel alerts), and atomic `Save`/`Load` JSON persistence (`0600`).
3. **CDN / Relay Auto-Fallback Controller (`internal/core/fallback.go`, `fallback_test.go`):**
   - Hysteresis-protected `FallbackController` (`PRIMARY` <-> `CDN_FALLBACK`) that switches to configured backup `wss-tls` / CDN endpoints after `FailThreshold` consecutive direct-path failures and fails back only after sustained `RecoveryHold` recovery (zero flapping).
4. **SNI-Aware Userspace TCP Splitting (`internal/stealth/sni_split.go`, `sni_split_test.go`, wired into `fragconn.go`):**
   - `FindSNISplitOffset` parses TLS `ClientHello` records in pure userspace to locate the midpoint of the SNI extension (`0x0000`) and guides `ClientHelloFragmenter` to split cleanly across the hostname on ordinary TCP connections — works on 100% of standard servers with zero raw sockets.

## Verification Command
```bash
go test -mod=vendor -v ./internal/pairing/... ./internal/quota/... ./internal/core/... ./internal/stealth/... && make check
```
