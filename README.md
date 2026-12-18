<div align="center">

# Raah-Daro · راه‌درو

تونل رمزنگاری‌شده بین دو سرور با مدیریت از طریق ترمینال و پنل وب

**Linux** · **amd64 / arm64** · **v1.0.0-rc.2**

[نصب سریع](#install) · [دانلود نسخه](https://github.com/MetiiteM/Raah-Daro/releases/tag/v1.0.0-rc.2) · [مدیریت سرورها](docs/MANAGED_NODES_FA.md) · [English guide](docs/GUIDE.md)

</div>

---

<a id="install"></a>
## نصب سریع

روی هر **سرور تازه** با Linux و systemd، در ترمینال SSH اجرا کن. به Bash، curl، Python 3 و دسترسی sudo نیاز داری. اگر با root وارد شده‌ای، `sudo` را از اول دستور بردار.

```bash
sudo bash -ec 'read -rsp "GitHub token: " t; echo; s=$(echo "Authorization: Bearer $t" | curl -qfsS -H @- -H "Accept: application/vnd.github.raw+json" "https://api.github.com/repos/MetiiteM/Raah-Daro/contents/scripts/quick-install.sh?ref=v1.0.0-rc.2"); GH_TOKEN=$t bash -c "$s" rd wizard --repo MetiiteM/Raah-Daro --tag v1.0.0-rc.2'
```

۱. در [تنظیمات GitHub](https://github.com/settings/personal-access-tokens/new) یک توکن کوتاه‌مدت از نوع Fine-grained بساز. فقط مخزن `MetiiteM/Raah-Daro` را انتخاب کن و مجوز **Contents → Read-only** بده.

۲. توکن را در اعلان `GitHub token` وارد کن. هنگام تایپ نمایش داده نمی‌شود. آن را داخل فرمان ننویس.

۳. نصب‌کننده باینری متناسب با پردازنده و اسکریپت نصب را می‌گیرد، SHA-256 هر دو و نسخهٔ باینری را بررسی می‌کند و منوی راه‌اندازی را باز می‌کند. نیازی به نصب Go یا کلون مخزن روی سرور نیست.

۴. روی سرور اول **Iran Primary** و روی سرور دوم **Kharej Secondary** را انتخاب کن. برای اتصال دو طرف، مراحل جفت‌سازی منو را دنبال کن.

> این نسخه آزمایشی است. نصب سریع در صورت تشخیص نصب قبلی متوقف می‌شود. برای ارتقا ابتدا از داده‌ها بکاپ بگیر و [راهنمای نگهداری](docs/GUIDE.md) را ببین.

## بعد از نصب

| کار | فرمان |
| ---: | :--- |
| باز کردن منو در همان SSH | `sudo raah-daro menu` |
| دیدن وضعیت سرویس | `sudo systemctl status raah-daro --no-pager` |
| دیدن ۵۰ خط آخر گزارش | `sudo journalctl -u raah-daro -n 50 --no-pager` |
| بررسی نسخه | `raah-daro version` |

## راهنماها

- [مدیریت دو سرور از یک پنل](docs/MANAGED_NODES_FA.md)
- [تنظیم مستقل چند تونل](docs/TUNNELS.md)
- [راهنمای اپراتور](docs/OPERATOR_PHASE5_FA.md)
- [ساخت از سورس، بکاپ و بازیابی](docs/GUIDE.md)
- [تغییرات پروتکل‌ها](docs/CHANGELOG_V7_ADDON_PROTOCOLS.md) · [گزارش بررسی RC.2](docs/RC2_AUDIT_FA.md)

<details>
<summary>نصب آفلاین و رفع خطا</summary>

از [صفحهٔ انتشار](https://github.com/MetiiteM/Raah-Daro/releases/tag/v1.0.0-rc.2) فایل‌های `install.sh`، `SHA256SUMS` و باینری متناسب با معماری را در یک پوشهٔ خالی قرار بده. برای x86_64 از amd64 و برای aarch64 از arm64 استفاده کن. نمونهٔ amd64 در همان پوشه

```bash
grep -E '  (install\.sh|raah-daro-linux-amd64)$' SHA256SUMS > selected.sha256 &&
test "$(wc -l < selected.sha256)" -eq 2 &&
sha256sum -c selected.sha256 &&
sudo bash install.sh --bin ./raah-daro-linux-amd64
```

اگر GitHub خطای ۴۰۱ یا ۴۰۴ داد، اعتبار توکن، دسترسی به مخزن و وجود نسخه را بررسی کن. در صورت خطای هش، نصب را متوقف کن و فایل‌ها را دوباره از همان نسخه بگیر.

</details>
