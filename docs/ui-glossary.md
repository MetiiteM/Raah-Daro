# Raah-Daro UI & TUI Terminology Glossary

Language convention (per owner decision):
- **Web Panel (`web/static`):** Persian (RTL) primary UI with standardized Persian state labels and English technical protocol/metric identifiers.
- **Terminal UI (`internal/menu`):** English labels throughout for safe 80×24 SSH rendering without RTL/bidi corruption.

## Canonical State Labels (One Label per State)

| Canonical State | Web Panel (Persian) | TUI / API (English) | Where Used |
|---|---|---|---|
| Connected / Healthy | متصل | `UP` / `CONNECTED` | Overview Health Hero, Bridge badge, Path cards, Connectors table |
| Degraded Quality | افت کیفیت | `DEGRADED` | Overview Health Hero, Bridge badge, Path cards, Routing help banner |
| Stalled Flow | متوقف‌شده | `STALLED` | Path cards, Routing status |
| One-Way Path | یک‌طرفه | `ONE_WAY` | Path cards, Routing status |
| Draining / Drained | در حال تخلیه | `DRAINING` / `DRAINED` | Path cards, Routing drain controls |
| Disconnected / Down | قطع | `DOWN` / `STOPPED` | Overview Health Hero, Bridge badge, Peer status, Path cards |
| Connecting / Backoff | در حال اتصال | `CONNECTING` / `BACKOFF` | Outbound connectors, Path reconnect state |
| Diagnostic Pass / Warn / Fail | سالم / هشدار / خطا | `PASS` / `WARN` / `FAIL` | Doctor diagnostics checks |

## Node Roles & Technical Terms

| Term | Web Panel (Persian) | TUI / API (English) | Where Used |
|---|---|---|---|
| Primary Node | ایران (ورودی) | `primary` (IRAN) | Sidebar, Topbar subtitle, Bridge local card, Init wizard |
| Secondary Node | خارج (خروجی) | `secondary` (KHAREJ) | Sidebar, Topbar subtitle, Bridge peer card, Init wizard |
| Fingerprint | اثرانگشت | `Fingerprint` | Overview node card (masked `first8…last4`), Peers table, Pairing modal |
| Secret Base Path | مسیر مخفی پنل | `Base Path` | Sidebar session card (masked `/••••••/`), Settings view |
| RTT / EWMA | تأخیر (`RTT` / `EWMA`) | `RTT` / `EWMA` | Overview KPI ledger, Routing path cards & help banner, Speedtest |
| Jitter | نوسان تأخیر (`Jitter`) | `Jitter` | Overview KPI hint, Routing path cards & help banner, Speedtest |
| Packet Loss | افت بسته (`Loss`) | `Loss` | Overview Health Hero, Routing path cards & help banner, Speedtest |
| mTLS | نشست رمزنگاری‌شده `mTLS` | `mTLS 1.3` | Bridge subtitle, Daemon status, Pairing center |
| Drain | تخلیه موقت (`Drain`) | `drain` | Routing path actions, Health Hero degraded guidance |
| Port Mapping | قانون پورت | `Port Mapping` | Overview KPI, Mappings tab, TUI `[5]` |
| Passkey / TOTP | کلید عبور (`Passkey`) / `TOTP` | `Passkey` / `TOTP` | Login screen, Settings & Security tab, TUI `[6]` |
