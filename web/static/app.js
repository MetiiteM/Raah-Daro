(function () {
"use strict";
const THEME_KEY = "raah_daro_theme";
const TAB_KEY = "raah_daro_tab";
const SUBTAB_KEY = "raah_daro_manage_subtab";
const LANG_KEY = "raah_daro_lang";
const I18N = {
fa: {
local_proxy_title: "پراکسی محلی (SOCKS5 / HTTP)",
lp_kind_lbl: "نوع پراکسی",
lp_bind_lbl: "نشانی محلی (Loopback)",
lp_enable_btn: "فعال‌سازی",
lp_disable_btn: "توقف",
lp_user_lbl: "نام کاربری (اختیاری)",
lp_pass_lbl: "رمز عبور (اختیاری)",
rx_label: "↓ دریافت",
tx_label: "↑ ارسال",
recent_events: "آخرین رویدادها",
all_events: "همهٔ رویدادها",
node_summary: "وضعیت گره",
node_actions: "اقدامات و اطلاعات نشست",
actions: "اقدامات",
advanced_fields: "تنظیمات بیشتر",
skip_to_content: "پرش به محتوای اصلی",
boot_checking: "در حال بررسی نشست...",
brand_name: "راه درو",
brand_sub: "کنسول مدیریت تونل",
theme_light: "تم روشن",
theme_dark: "تم تیره",
lang_switch: "English",
login_passkey_btn: "ورود سریع با Passkey",
login_or_userpass: "یا ورود با حساب کاربری",
login_user_lbl: "نام کاربری",
login_pass_lbl: "رمز عبور",
login_totp_lbl: "کد ۲FA / بازیابی",
login_bearer_sum: "ورود با توکن دسترسی",
login_bearer_lbl: "توکن پنل",
login_remember: "مرا به خاطر بسپار (۷ روز)",
login_submit: "ورود به پنل",
logout: "خروج",
session_user: "کاربر",
panel_path: "مسیر پنل",
live_label: "زنده",
paused_label: "متوقف",
refresh_btn: "بروزرسانی",
loading_status: "در حال دریافت وضعیت...",
retry_btn: "تلاش مجدد",
readonly_notice: "حالت پایش (فقط‌خواندنی)",
enable_in_manage: "تنظیم در مدیریت",
close_btn: "بستن",
tab_overview: "نمای کلی",
tab_linktest: "آزمایش لینک",
tab_tunnels: "تونل و پورت‌ها",
tab_manage: "مدیریت",
tab_overview_short: "نمای کلی",
tab_linktest_short: "تست لینک",
tab_tunnels_short: "تونل‌ها",
tab_manage_short: "مدیریت",
active_carrier_lbl: "حامل",
paired_peer_lbl: "همتا",
uptime_lbl: "آپتایم",
qa_copy_pair: "کپی کد جفت‌سازی",
qa_pair_setup: "کد جفت‌سازی",
qa_copy_setup: "کپی لینک تنظیمات",
qa_paste_setup: "اعمال لینک تنظیمات",
qa_drain: "تخلیه مسیر",
qa_undrain: "بازگردانی مسیر",
qa_restart: "راه‌اندازی مجدد",
quota_lbl: "سهمیه ترافیک",
quota_cfg_btn: "تنظیم سهمیه",
quota_unlimited: "نامحدود",
fb_enable_lbl: "مسیر پشتیبان CDN (wss-tls)",
save_btn: "ذخیره",
kpi_rtt_lbl: "تأخیر (RTT)",
kpi_loss_lbl: "افت بسته (Loss)",
kpi_streams_lbl: "جریان‌های فعال",
kpi_traffic_lbl: "حجم کل ترافیک",
ov_trend_title: "ترافیک شبکه",
chart_waiting: "در انتظار نمونه ترافیک",
stat_avg: "میانگین:",
stat_peak: "اوج:",
stat_min_rtt: "کمینه RTT:",
ov_paths_title: "مسیرهای زنده",
ov_kernel_lbl: "هسته و BBR",
dir_outbound: "خروجی",
dir_inbound: "ورودی",
conn_outbound_lbl: "کانکتور خروجی",
path_best_lbl: "بهترین",
view_all: "مدیریت",
gauge_health_lbl: "سلامت مسیر",
probe_opennet_btn: "تست اینترنت آزاد",
lt_direction:"جهت اتصال", lt_emergency:"اضطراری، پهنای باند کم",
lt_mode_quick: "سریع",
lt_mode_full: "کامل و هوشمند",
lt_mode_agg: "نهایت توان (نهایی)",
lt_mode_quick_hint: "۵ اکو و ۵۰۰ کیلوبایت در هر جهت",
lt_mode_full_hint: "۲۰ اکو و ۸ تا ۱۵ ثانیه کشف سقف (۴←۸ استریم)",
lt_mode_agg_hint: "۴۰ اکو و ۱۴ تا ۲۵ ثانیه اشباع کامل (۶←۱۲ استریم)",
lt_cancel_btn: "توقف",
lt_col_port: "پورت",
lt_col_progress: "اکو / پیشرفت",
lt_apply_best_btn: "اعمال بهترین حامل",
ops_kernel_title: "بهینه‌سازی کرنل (BBR / MTU) و ساعت سیستم",
ops_clock_btn: "بررسی اختلاف ساعت",
ops_tune_btn: "اعمال بهینه‌سازی BBR/MTU",
lt_serve_title: "گیرنده تست (پنل سرور خارج)",
lt_serve_idle: "خاموش",
lt_serve_active: "آماده دریافت",
lt_serve_pub_lbl: "آی‌پی یا دامنه سرور (اختیاری)",
lt_serve_start_btn: "شروع حالت دریافت تست",
lt_serve_stop_btn: "توقف گیرنده",
lt_serve_code_lbl: "کد آماده تست (در سرور ایران Paste کنید):",
lt_copy_code_btn: "کپی کد تست",
lt_matrix_badge: "۱۱ پروتکل",
lt_empty_hint: "ابتدا روی پنل سرور خارج «شروع حالت دریافت تست» را بزنید، کد را کپی و اینجا وارد کنید.",
lt_title: "اجرای تست دوطرفه (پنل سرور ایران)",
lt_host_lbl: "نشانی سرور خارج",
lt_token_lbl: "کد یا توکن تست (اختیاری اگر جفت شده)",
lt_port_lbl: "پورت پایه",
lt_sni_lbl: "SNI (اختیاری)",
lt_spoof_ips_lbl: "آی‌پی‌های Spoof (اختیاری)",
lt_spoof_title: "اسکنر آی‌پی Spoof برای Asymmetric",
lt_spoof_cands_lbl: "آدرس یا رنج IPv4 (خالی = انتخاب خودکار)",
lt_spoof_scan_btn: "شروع اسکن Spoof",
lt_spoof_apply_btn: "اعمال در تست",
lt_spoof_preview_btn: "پیش‌نمایش رنج",
lt_spoof_stop_btn: "توقف آزمون",
lt_spoof_download_btn: "دریافت گزارش JSON",
lt_spoof_open_btn: "باز کردن گزارش",
lt_run_btn: "اجرای تست دوطرفه",
lt_running: "در حال تست...",
lt_col_proto: "پروتکل",
lt_col_status: "وضعیت",
lt_col_rtt: "RTT",
lt_col_jitter: "Jitter",
lt_col_loss: "Loss",
lt_col_up: "رفت (Mbps)",
lt_col_down: "برگشت (Mbps)",
lt_col_score: "امتیاز",
lt_col_action: "اعمال",
lt_recommended: "پیشنهادی",
lt_apply_btn: "اعمال حامل",
scope_hc: "تست سلامت",
scope_traffic: "ترافیک اصلی",
scope_lb: "تقسیم بار",
local_speed_title: "تست هوشمند سقف سرعت پنل",
local_speed_btn: "سنجش محلی",
speed_ping: "پینگ",
speed_down: "دانلود",
speed_up: "آپلود",
speed_status: "وضعیت",
policy_title: "سیاست مسیریابی",
unpin_btn: "لغو پین",
mode_quality: "کیفیت‌محور",
mode_weighted: "وزن‌دار",
mode_failover: "فقط جایگزین",
mode_hybrid: "ترکیبی",
mode_pinned: "پین دستی",
carriers_grid_title: "حامل‌های شبکه",
live_paths_detail_title: "مسیرهای فعال و اتصال‌دهنده‌ها",
mappings_title: "جدول انتقال پورت‌ها",
sync_xui_btn: "همگام‌سازی Xray / 3x-ui",
add_port_btn: "+ افزودن پورت",
map_col_route: "مبدا ← مقصد",
map_col_proto: "پروتکل",
map_col_proxy: "PROXY v2",
map_col_traffic: "ترافیک / جریان",
map_col_action: "عملیات",
sub_security: "امنیت و دسترسی",
sub_bot: "ربات تلگرام",
sub_backup: "بکاپ و بازیابی",
sub_doctor: "سلامت و لاگ",
sec_access_title: "درگاه، مسیر مخفی و TLS",
live_url_lbl: "نشانی فعلی:",
listen_addr_lbl: "نشانی شنود",
rand_btn: "تصادفی",
base_path_lbl: "مسیر مخفی",
show_btn: "نمایش",
hide_btn: "مخفی",
copy_btn: "کپی",
copied_btn: "کپی شد",
tls_mode_lbl: "حالت TLS",
tls_auto: "خودکار (Self-Signed)",
tls_custom: "گواهی دلخواه (Custom)",
tls_off: "خاموش (HTTP محلی)",
cert_path_lbl: "فایل گواهی",
key_path_lbl: "کلید خصوصی",
controls_switch_lbl: "فعال‌سازی کنترل‌های مدیریتی",
save_apply_btn: "ذخیره و اعمال",
domain_title: "دامنه و گواهی SAN",
domain_input_lbl: "نام دامنه",
domain_apply_btn: "ثبت دامنه",
domain_direct_url: "نشانی مستقیم:",
cred_title: "نام کاربری و رمز عبور",
cred_cur_lbl: "رمز فعلی",
cred_user_lbl: "نام کاربری",
cred_new_lbl: "رمز جدید",
cred_save_btn: "به‌روزرسانی رمز",
twofa_pk_title: "۲FA آفلاین و Passkeys",
totp_setup_btn: "راه‌اندازی TOTP QR",
totp_verify_btn: "تأیید کد",
recovery_left_lbl: "کد بازیابی باقی‌مانده:",
regen_rec_btn: "تولید مجدد کد",
disable_2fa_btn: "غیرفعال‌سازی",
pk_heading: "کلیدهای Passkey (WebAuthn)",
pk_add_btn: "+ ثبت Passkey",
bot_title: "ربات هشدار تلگرام",
bot_enable_lbl: "فعال‌سازی ربات تلگرام",
bot_token_lbl: "توکن ربات (Bot Token)",
bot_chats_lbl: "شناسه چت‌های مجاز",
bot_save_btn: "ذخیره",
bot_test_btn: "ارسال تست",
bot_restart_btn: "ری‌استارت سرویس",
peers_title: "همتاهای جفت‌شده",
pair_center_btn: "+ جفت‌سازی",
peer_col_id: "شناسه",
peer_col_role: "نقش",
peer_col_addr: "نشانی",
peer_col_fp: "اثرانگشت",
peer_col_act: "حذف",
backup_state_title: "بکاپ و بازگشت نسخه",
doctor_title: "سلامت گره (Doctor)",
doctor_rerun_btn: "اجرای مجدد",
events_title: "رخدادهای مسیر",
logs_title: "لاگ‌های سرویس",
log_all: "همه",
clear_logs_btn: "پاک‌کردن نما",
state_online: "آنلاین",
state_degraded: "افت کیفیت",
state_offline: "آفلاین",
state_stopped: "متوقف",
role_primary: "ایران (ورودی)",
role_secondary: "خارج (خروجی)",
carrier_emergency: "Emergency",
carrier_primary: "اصلی",
carrier_backup: "پشتیبانی",
carrier_active: "فعال",
carrier_inactive: "خاموش",
empty_mappings: "قانون پورتی ثبت نشده است",
empty_peers: "همتایی جفت نشده است",
empty_paths: "مسیر فعالی متصل نیست",
delete_btn: "حذف"
},
en: {
local_proxy_title: "Local Proxy (SOCKS5 / HTTP)",
lp_kind_lbl: "Proxy Type",
lp_bind_lbl: "Loopback Address",
lp_enable_btn: "Enable",
lp_disable_btn: "Disable",
lp_user_lbl: "Username (optional)",
lp_pass_lbl: "Password (optional)",
rx_label: "↓ Received",
tx_label: "↑ Sent",
recent_events: "Recent events",
all_events: "All events",
node_summary: "Node status",
node_actions: "Actions and session",
actions: "Actions",
advanced_fields: "More settings",
skip_to_content: "Skip to content",
boot_checking: "Checking session...",
brand_name: "Raah-Daro",
brand_sub: "Tunnel Console",
theme_light: "Light",
theme_dark: "Dark",
lang_switch: "فارسی",
login_passkey_btn: "Sign in with Passkey",
login_or_userpass: "or credentials",
login_user_lbl: "Username",
login_pass_lbl: "Password",
login_totp_lbl: "2FA / Recovery Code",
login_bearer_sum: "Bearer Token",
login_bearer_lbl: "Panel Token",
login_remember: "Remember me (7d)",
login_submit: "Sign In",
logout: "Sign Out",
session_user: "User",
panel_path: "Panel Path",
live_label: "Live",
paused_label: "Paused",
refresh_btn: "Refresh",
loading_status: "Fetching telemetry...",
retry_btn: "Retry",
readonly_notice: "Read-only mode",
enable_in_manage: "Enable in Manage",
close_btn: "Close",
tab_overview: "Overview",
tab_linktest: "Link Test",
tab_tunnels: "Tunnels & Ports",
tab_manage: "Manage",
tab_overview_short: "Overview",
tab_linktest_short: "Link Test",
tab_tunnels_short: "Tunnels",
tab_manage_short: "Manage",
active_carrier_lbl: "Carrier",
paired_peer_lbl: "Peer",
uptime_lbl: "Uptime",
qa_copy_pair: "Copy Pair Code",
qa_pair_setup: "Pair / Setup Code",
qa_copy_setup: "Copy Setup Link",
qa_paste_setup: "Paste Setup Link",
qa_drain: "Drain Path",
qa_undrain: "Undrain Path",
qa_restart: "Restart",
quota_lbl: "Traffic Quota",
quota_cfg_btn: "Quota",
quota_unlimited: "Unlimited",
fb_enable_lbl: "CDN Backup (wss-tls)",
save_btn: "Save",
kpi_rtt_lbl: "RTT (ms)",
kpi_loss_lbl: "Loss (%)",
kpi_streams_lbl: "Active Streams",
kpi_traffic_lbl: "Total Traffic",
ov_trend_title: "Network traffic",
chart_waiting: "Waiting for traffic samples",
stat_avg: "Avg:",
stat_peak: "Peak:",
stat_min_rtt: "Min RTT:",
ov_paths_title: "Live Paths",
ov_kernel_lbl: "Kernel & BBR",
dir_outbound: "Out",
dir_inbound: "In",
conn_outbound_lbl: "Connector",
path_best_lbl: "Best",
view_all: "Manage",
gauge_health_lbl: "Path Health",
probe_opennet_btn: "Probe Open Net",
lt_direction:"Connection direction", lt_emergency:"Emergency, low bandwidth",
lt_mode_quick: "Quick",
lt_mode_full: "Full · Smart Ceiling",
lt_mode_agg: "Max Capacity",
lt_mode_quick_hint: "5 echoes and 500 KB each way",
lt_mode_full_hint: "20 echoes and 8-15s adaptive ceiling (4->8 streams)",
lt_mode_agg_hint: "40 echoes and 14-25s full saturation (6->12 streams)",
lt_cancel_btn: "Stop",
lt_col_port: "Port",
lt_col_progress: "Echoes / Progress",
lt_apply_best_btn: "Apply Best Carrier",
ops_kernel_title: "Kernel Tuning (BBR / MTU) & Clock",
ops_clock_btn: "Check Clock Skew",
ops_tune_btn: "Apply BBR/MTU Tuning",
lt_serve_title: "Test Receiver (Kharej Panel)",
lt_serve_idle: "Off",
lt_serve_active: "Listening",
lt_serve_pub_lbl: "Public Host / IP (optional)",
lt_serve_start_btn: "Start Test Receiver",
lt_serve_stop_btn: "Stop Receiver",
lt_serve_code_lbl: "Ready Test Code (paste in Iran panel):",
lt_copy_code_btn: "Copy Test Code",
lt_matrix_badge: "11 Protocols",
lt_empty_hint: "Start the test receiver on your Kharej panel, copy the generated code, and paste it above.",
lt_title: "Run Bidirectional Test (Iran Panel)",
lt_host_lbl: "Target Host (Kharej IP)",
lt_token_lbl: "Test Code or Token (optional if paired)",
lt_port_lbl: "Base Port",
lt_sni_lbl: "SNI (optional)",
lt_spoof_ips_lbl: "Spoof Source IPs (optional)",
lt_spoof_title: "Asymmetric Spoof IP Scanner",
lt_spoof_cands_lbl: "IPv4 address or range (empty = auto)",
lt_spoof_scan_btn: "Scan Spoof IPs",
lt_spoof_apply_btn: "Apply to Test",
lt_spoof_preview_btn: "Preview range",
lt_spoof_stop_btn: "Stop test",
lt_spoof_download_btn: "Download JSON report",
lt_spoof_open_btn: "Open report",
lt_run_btn: "Run Bidirectional Test",
lt_running: "Testing...",
lt_col_proto: "Protocol",
lt_col_status: "Status",
lt_col_rtt: "RTT",
lt_col_jitter: "Jitter",
lt_col_loss: "Loss",
lt_col_up: "Up (Mbps)",
lt_col_down: "Down (Mbps)",
lt_col_score: "Score",
lt_col_action: "Action",
lt_recommended: "Recommended",
lt_apply_btn: "Apply Carrier",
scope_hc: "Health Check",
scope_traffic: "Real Traffic",
scope_lb: "Load Balance",
local_speed_title: "Adaptive Panel Speedtest",
local_speed_btn: "Run Loop Check",
speed_ping: "Ping",
speed_down: "Down",
speed_up: "Up",
speed_status: "Status",
policy_title: "Routing Policy",
unpin_btn: "Unpin",
mode_quality: "Quality",
mode_weighted: "Weighted",
mode_failover: "Failover",
mode_hybrid: "Hybrid",
mode_pinned: "Pinned",
carriers_grid_title: "Transport Carriers",
live_paths_detail_title: "Active Paths & Connectors",
mappings_title: "Port Mappings",
sync_xui_btn: "Sync Xray / 3x-ui",
add_port_btn: "+ Add Port",
map_col_route: "Listen -> Target",
map_col_proto: "Protocol",
map_col_proxy: "PROXY v2",
map_col_traffic: "Traffic / Streams",
map_col_action: "Actions",
sub_security: "Security (2FA / Passkeys)",
sub_bot: "Telegram Bot",
sub_backup: "Backup & Restore",
sub_doctor: "Doctor & Logs",
sec_access_title: "Listener, Stealth Path & TLS",
live_url_lbl: "Live URL:",
listen_addr_lbl: "Listen Address",
rand_btn: "Random",
base_path_lbl: "Secret Base Path",
show_btn: "Show",
hide_btn: "Hide",
copy_btn: "Copy",
copied_btn: "Copied",
tls_mode_lbl: "TLS Mode",
tls_auto: "Auto Self-Signed",
tls_custom: "Custom Cert & Key",
tls_off: "Off (Local HTTP)",
cert_path_lbl: "Certificate File",
key_path_lbl: "Private Key File",
controls_switch_lbl: "Enable Web Controls",
save_apply_btn: "Save & Apply",
domain_title: "Domain & SAN Certificate",
domain_input_lbl: "Panel Domain",
domain_apply_btn: "Apply Domain",
domain_direct_url: "Direct URL:",
cred_title: "Credentials",
cred_cur_lbl: "Current Password",
cred_user_lbl: "Username",
cred_new_lbl: "New Password",
cred_save_btn: "Update Credentials",
twofa_pk_title: "Offline 2FA & Passkeys",
totp_setup_btn: "Setup TOTP QR",
totp_verify_btn: "Verify & Enable",
recovery_left_lbl: "Recovery codes left:",
regen_rec_btn: "Regenerate Codes",
disable_2fa_btn: "Disable 2FA",
pk_heading: "Passkeys (WebAuthn)",
pk_add_btn: "+ Enroll Passkey",
bot_title: "Telegram Bot",
bot_enable_lbl: "Enable Telegram Bot",
bot_token_lbl: "Bot Token",
bot_chats_lbl: "Allowed Chat IDs",
bot_save_btn: "Save",
bot_test_btn: "Send Test",
bot_restart_btn: "Restart Service",
peers_title: "Paired Peers",
pair_center_btn: "+ Pair Center",
peer_col_id: "Node ID",
peer_col_role: "Role",
peer_col_addr: "Address",
peer_col_fp: "Fingerprint",
peer_col_act: "Remove",
backup_state_title: "Backup & Rollback",
doctor_title: "Node Doctor",
doctor_rerun_btn: "Re-run Checks",
events_title: "Path Events",
logs_title: "Service Logs",
log_all: "All",
clear_logs_btn: "Clear View",
state_online: "Online",
state_degraded: "Degraded",
state_offline: "Offline",
state_stopped: "Stopped",
role_primary: "Iran (Ingress)",
role_secondary: "Kharej (Egress)",
carrier_emergency: "Emergency",
carrier_primary: "Primary",
carrier_backup: "Backup",
carrier_active: "Enabled",
carrier_inactive: "Disabled",
empty_mappings: "No port mappings",
empty_peers: "No paired peers",
empty_paths: "No active paths",
delete_btn: "Remove"
}
};
const state = {
theme: "dark",
lang: "fa",
tab: "overview",
manageSubtab: "security",
paused: false,
refreshInFlight: false,
authStatus: null,
controlsEnabled: false,
status: null,
paths: null,
peers: null,
mappings: null,
policy: null,
transports: null,
events: null,
logs: [],
doctor: null,
panelSettings: null,
systemIntegrations: null,
pairInfo: null,
opsTelemetry: null,
netProbes: null,
ltMode: "quick",
ltJobId: null,
ltJobTimer: null,
linktestReport: null,
logFilter: "all",
samples: [],
prevCounters: null,
pendingTOTPSecret: "",
lastTrigger: null,
pollTimer: null
};
function getLang() {
return state.lang || "fa";
}
function t(key, fallback) {
const lang = getLang();
if (I18N[lang] && I18N[lang][key]) return I18N[lang][key];
if (I18N.fa && I18N.fa[key]) return I18N.fa[key];
return fallback || key;
}
function setLanguage(lang) {
state.lang = lang === "en" ? "en" : "fa";
try { localStorage.setItem(LANG_KEY, state.lang); } catch (_) {}
document.documentElement.setAttribute("lang", state.lang);
document.documentElement.setAttribute("dir", state.lang === "fa" ? "rtl" : "ltr");
const langSwitchText = t("lang_switch", "English");
if ($("lang-btn-text")) $("lang-btn-text").textContent = langSwitchText;
if ($("btn-login-lang")) $("btn-login-lang").textContent = langSwitchText;
if ($("btn-lang-mob")) $("btn-lang-mob").textContent = state.lang === "fa" ? "EN" : "FA";
document.title = state.lang === "fa" ? "راه درو — کنسول پایش و مدیریت تونل" : "Raah-Daro — Tunnel Console";
document.querySelectorAll("[data-i18n]").forEach(function (node) {
const k = node.getAttribute("data-i18n");
const trans = t(k, null);
if (trans) node.textContent = trans;
});
setTheme(state.theme);
if (typeof renderRailBasePath === "function") {
renderRailBasePath();
}
if ($("btn-toggle-base-path")) {
const showing = $("btn-toggle-base-path").getAttribute("aria-pressed") === "true";
$("btn-toggle-base-path").textContent = showing ? t("hide_btn", "مخفی") : t("show_btn", "نمایش");
}
if (state.tab) setTab(state.tab);
if (state.status && typeof renderAll === "function") {
renderAll();
}
if (state.panelSettings && typeof renderSettingsView === "function") {
renderSettingsView(state.panelSettings);
}
if (state.linktestReport && typeof renderLinkTestResults === "function") {
renderLinkTestResults(state.linktestReport);
}
}
function $(id) { return document.getElementById(id); }
function apiURL(relPath) {
if (!relPath) return "./";
if (relPath.startsWith("./") || relPath.startsWith("http")) return relPath;
if (relPath.startsWith("/")) return "." + relPath;
return "./" + relPath;
}
function clearEl(node) {
if (!node) return;
while (node.firstChild) node.removeChild(node.firstChild);
}
const TRUSTED_SVGS = Object.freeze({
pair: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>',
portLg: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7 7h10v10"/><path d="M7 17 17 7"/></svg>',
check: '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12"/></svg>'
});
function setHTML(node, trustedIconKey) {
if (!node) return;
if (!Object.prototype.hasOwnProperty.call(TRUSTED_SVGS, trustedIconKey)) {
throw new TypeError("setHTML refused unknown key: " + String(trustedIconKey));
}
node.innerHTML = TRUSTED_SVGS[trustedIconKey];
}
function el(tag, attrs) {
const node = document.createElement(tag);
if (attrs) {
for (const k of Object.keys(attrs)) {
const v = attrs[k];
if (v == null) continue;
if (k === "class") node.className = v;
else if (k === "text") node.textContent = String(v);
else if (k === "svg") setHTML(node, v);
else if (k === "style") node.setAttribute("style", v);
else node.setAttribute(k, String(v));
}
}
for (let i = 2; i < arguments.length; i++) {
const child = arguments[i];
if (child == null || child === false) continue;
if (typeof child === "string" || typeof child === "number") {
node.appendChild(document.createTextNode(String(child)));
} else {
node.appendChild(child);
}
}
return node;
}
function faDigits(val) {
if (state.lang === "en") return String(val);
return String(val).replace(/[0-9]/g, function (d) {
return "۰۱۲۳۴۵۶۷۸۹"[Number(d)];
});
}
function shortFingerprint(fp) {
if (!fp || fp === "-") return "—";
const s = String(fp).trim();
return s.length > 14 ? s.slice(0, 8) + "…" + s.slice(-4) : s;
}
function renderMaskedSecret(container, maskedLabel, fullValue, copyValue) {
if (!container) return;
clearEl(container);
const valSpan = el("span", { class: "mono ltr-val secret-val", text: maskedLabel });
const showBtn = el("button", { type: "button", class: "mini-link-btn", text: t("show_btn", "نمایش"), "aria-expanded": "false" });
const copyBtn = el("button", { type: "button", class: "mini-link-btn", text: t("copy_btn", "کپی") });
let revealed = false;
showBtn.addEventListener("click", function () {
revealed = !revealed;
valSpan.textContent = revealed ? fullValue : maskedLabel;
showBtn.textContent = revealed ? t("hide_btn", "مخفی") : t("show_btn", "نمایش");
showBtn.setAttribute("aria-expanded", revealed ? "true" : "false");
});
copyBtn.addEventListener("click", function () {
copyToClipboard(copyValue || fullValue, copyBtn, t("copied_btn", "کپی شد"));
});
container.append(valSpan, showBtn, copyBtn);
}
function unitValEl(numText, unitText, extraCls) {
const cls = "unit-val ltr-val" + (extraCls ? " " + extraCls : "");
const bdi = el("bdi", { class: cls, dir: "ltr" });
bdi.appendChild(el("span", { class: "mono", text: String(numText) }));
if (unitText) {
bdi.appendChild(document.createTextNode("\u00a0"));
bdi.appendChild(el("span", { class: "unit-lbl", text: String(unitText) }));
}
return bdi;
}
function unitTextEl(fullText, extraCls) {
const s = String(fullText == null ? "—" : fullText).trim();
const m = s.match(/^([0-9.,+-]+)\s*([A-Za-z%]+)$/);
if (m) return unitValEl(m[1], m[2], extraCls);
return el("bdi", { class: "unit-val ltr-val mono" + (extraCls ? " " + extraCls : ""), dir: "ltr", text: s });
}
function fmtBytes(n) {
const num = Number(n || 0);
if (num < 1000) return num + "\u00a0B";
if (num < 1e6) return (num / 1e3).toFixed(1) + "\u00a0KB";
if (num < 1e9) return (num / 1e6).toFixed(2) + "\u00a0MB";
if (num < 1e12) return (num / 1e9).toFixed(2) + "\u00a0GB";
if (num < 1e15) return (num / 1e12).toFixed(2) + "\u00a0TB";
return (num / 1e15).toFixed(2) + "\u00a0PB";
}
function formatPathMeta(p) {
const info = (p && p.info) || {};
const pid = String(info.path_id || "");
const parts = pid.split(":");
const sid = parts.length >= 3 ? parts[parts.length - 1].slice(0, 6) : (pid ? pid.slice(-6) : "");
const peerList = (state.peers && state.peers.peers) || [];
const peerIP = peerList[0] && peerList[0].last_address ? peerList[0].last_address : "";
const endpoint = String(p && p.target_addr || info.remote_addr || peerIP || "").trim();
const dir = String(p && p.direction || "").toLowerCase();
const dirLabel = dir === "outbound"
? t("dir_outbound", "خروجی")
: dir === "inbound"
? t("dir_inbound", "ورودی")
: "";
return {
pid: pid,
carrier: String(info.carrier || "tcp-tls"),
endpoint: endpoint,
sid: sid,
dirLabel: dirLabel,
label: (endpoint || "Peer") + (sid ? " · #" + sid : "")
};
}
function fmtDurNsMs(ns) {
const v = Number(ns || 0);
return v <= 0 ? 0 : v / 1e6;
}
function fmtDurText(ns) {
const v = Number(ns || 0);
if (v <= 0) return "—";
if (v < 1e6) return (v / 1e3).toFixed(0) + "\u00a0us";
return (v / 1e6).toFixed(1) + "\u00a0ms";
}
function fmtUptimePair(sec) {
const total = Math.max(0, Math.floor(Number(sec || 0)));
if (total < 60) return { num: String(total), unit: "s" };
if (total < 3600) return { num: String(Math.floor(total / 60)), unit: "m" };
if (total < 86400) return { num: (total / 3600).toFixed(1), unit: "h" };
return { num: (total / 86400).toFixed(1), unit: "d" };
}
function fmtClockShort(iso) {
if (!iso) return "—";
const d = new Date(iso);
if (isNaN(d.getTime())) return String(iso);
return d.toISOString().slice(11, 19);
}
function fmtDateTime(iso) {
if (!iso) return "—";
const d = new Date(iso);
if (isNaN(d.getTime())) return String(iso);
return d.toISOString().replace("T", " ").slice(0, 19) + " UTC";
}
function toast(msg, tone) {
const region = $("toast-region");
if (!region) return;
const dotCls = tone === "warn" ? "dot is-warn" : tone === "bad" ? "dot is-bad" : "dot";
const item = el("div", { class: "toast" },
el("span", { class: dotCls }),
el("span", { text: msg })
);
region.appendChild(item);
setTimeout(function () {
if (item.parentNode) item.parentNode.removeChild(item);
}, 3600);
}
function setTheme(theme) {
state.theme = theme === "light" ? "light" : "dark";
document.documentElement.setAttribute("data-theme", state.theme);
const metaTheme = $("meta-theme-color");
if (metaTheme) metaTheme.setAttribute("content", state.theme === "light" ? "#f2f5fb" : "#060911");
try { localStorage.setItem(THEME_KEY, state.theme); } catch (_) {}
const label = state.theme === "dark" ? t("theme_light", "تم روشن") : t("theme_dark", "تم تیره");
if ($("theme-lbl")) $("theme-lbl").textContent = label;
if ($("btn-login-theme")) $("btn-login-theme").textContent = label;
}
function stateBadgeInfo(st) {
const up = String(st || "").toUpperCase();
const en = state.lang === "en";
switch (up) {
case "UP":
case "CONNECTED":
return { cls: "badge-ok", label: en ? "Online" : "متصل" };
case "PASS":
return { cls: "badge-ok", label: en ? "PASS" : "سالم" };
case "PAIRED":
case "ACTIVE":
return { cls: "badge-ok", label: en ? "Active" : "فعال" };
case "DRAINING":
case "DRAINED":
return { cls: "badge-info", label: en ? "Draining" : "تخلیه موقت" };
case "WAITING":
return { cls: "badge-muted", label: en ? "Waiting" : "در انتظار" };
case "TESTING":
return { cls: "badge-info", label: en ? "Testing" : "در حال تست" };
case "QUEUED":
return { cls: "badge-muted", label: en ? "Queued" : "در صف سرعت" };
case "SPEED":
return { cls: "badge-info", label: en ? "Speed" : "تست سرعت" };
case "UNSTABLE":
case "DEGRADED":
case "LOSSY":
return { cls: "badge-warn", label: en ? up : "ناپایدار" };
case "WARN":
return { cls: "badge-warn", label: en ? "Warn" : "هشدار" };
case "BACKOFF":
case "CONNECTING":
return { cls: "badge-warn", label: en ? "Connecting" : "در حال اتصال" };
case "STALLED":
case "ONE_WAY":
case "FAIL":
case "BLOCKED":
case "DOWN":
case "REVOKED":
return { cls: "badge-bad", label: en ? up : "قطع" };
case "SKIPPED":
return { cls: "badge-warn", label: en ? "Skipped" : "رد شده" };
default:
return { cls: "badge-muted", label: st || "—" };
}
}
function setViewMode(mode) {
const boot = $("boot-screen");
const login = $("login-view");
const shell = $("app-shell");
if (boot) boot.classList.toggle("hidden", mode !== "boot");
if (login) login.classList.toggle("hidden", mode !== "login");
if (shell) shell.classList.toggle("hidden", mode !== "app");
}
async function apiRequest(method, path, body, allow401, signal) {
const opts = {
method: method,
credentials: "same-origin",
cache: "no-store",
signal: signal,
headers: {}
};
if (body !== undefined && body !== null) {
opts.headers["Content-Type"] = "application/json";
opts.body = JSON.stringify(body);
}
const res = await fetch(apiURL(path), opts);
let data = null;
const ct = res.headers.get("Content-Type") || "";
if (ct.indexOf("application/json") >= 0) {
try { data = await res.json(); } catch (_) {}
} else {
try {
const txt = await res.text();
if (txt) data = { raw: txt };
} catch (_) {}
}
if (res.status === 401 && !allow401) {
stopPolling();
await initAuthSession();
throw new Error((data && data.error) || "Session expired");
}
if (!res.ok) {
const err = new Error((data && data.error) || ("HTTP " + res.status));
err.status = res.status;
err.payload = data;
throw err;
}
return data;
}
function apiGet(path) {
return apiRequest("GET", path, null, false);
}
function apiPost(path, body, allow401, signal) {
return apiRequest("POST", path, body || {}, allow401, signal);
}
function b64urlToBuf(str) {
const clean = String(str || "").replace(/-/g, "+").replace(/_/g, "/");
const padLen = (4 - (clean.length % 4)) % 4;
const bin = atob(clean + "=".repeat(padLen));
const arr = new Uint8Array(bin.length);
for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
return arr;
}
function bufToB64url(buf) {
if (!buf) return "";
const bytes = new Uint8Array(buf);
let bin = "";
for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}
function setButtonLoading(btn, label) {
if (!btn) return;
if (!btn._origChildren) {
btn._origChildren = Array.from(btn.childNodes).map(function (n) { return n.cloneNode(true); });
}
btn.disabled = true;
btn.setAttribute("aria-busy", "true");
clearEl(btn);
btn.appendChild(el("span", { class: "spinner-sm", "aria-hidden": "true" }));
btn.appendChild(document.createTextNode(" "));
btn.appendChild(el("span", { text: label || "..." }));
}
function clearButtonLoading(btn) {
if (!btn) return;
btn.disabled = false;
btn.removeAttribute("aria-busy");
if (btn._origChildren) {
clearEl(btn);
for (const n of btn._origChildren) btn.appendChild(n);
btn._origChildren = null;
}
}
function openConfirmModal(opts) {
const body = el("div", { class: "stack-gap" },
el("div", { style: "font-size:13.5px;color:var(--text-1);", text: opts.message || "تأیید عملیات؟" }),
opts.warning ? el("div", { class: "confirm-danger-note", text: opts.warning }) : null,
opts.code ? el("div", { class: "code-snippet", text: opts.code }) : null
);
const cancelBtn = el("button", { type: "button", class: "btn", text: state.lang === "en" ? "Cancel" : "انصراف" });
cancelBtn.onclick = closeModal;
const confirmBtn = el("button", { type: "button", class: "btn " + (opts.btnClass || "btn-danger"), text: opts.confirmLabel || "Confirm" });
confirmBtn.onclick = function () {
closeModal();
if (typeof opts.onConfirm === "function") opts.onConfirm();
};
openModal(opts.title || "Confirm", body, [cancelBtn, confirmBtn], opts.trigger || null);
}
async function runAction(btn, fn, loadingLabel) {
setButtonLoading(btn, loadingLabel || "...");
try {
await fn();
await refreshAll();
} catch (err) {
toast("خطا: " + err.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
function setTab(tab) {
const valid = ["overview", "linktest", "tunnels", "manage"];
if (valid.indexOf(tab) === -1) tab = "overview";
if (state.tab !== tab) {
document.querySelector(".workspace").scrollTop = 0;
window.scrollTo(0, 0);
}
state.tab = tab;
$("open-test").hidden = $("open-actions").hidden = tab !== "overview";
try { localStorage.setItem(TAB_KEY, tab); } catch (_) {}
const titles = {
overview: t("tab_overview", "نمای کلی"),
linktest: t("tab_linktest", "آزمایش لینک"),
tunnels: t("tab_tunnels", "تونل و پورت‌ها"),
manage: t("tab_manage", "مدیریت")
};
if ($("page-title")) $("page-title").textContent = titles[tab];
document.querySelectorAll(".tab-view").forEach(function (sec) {
sec.classList.toggle("hidden", sec.id !== "view-" + tab);
});
document.querySelectorAll('.nav-item[role="tab"], .mtab-btn[role="tab"]').forEach(function (btn) {
const sel = btn.getAttribute("data-tab") === tab;
btn.setAttribute("aria-selected", sel ? "true" : "false");
btn.setAttribute("tabindex", sel ? "0" : "-1");
});
if (tab === "linktest") {
syncLinkTestPrefill();
if (typeof refreshLinkTestServeStatus === "function") {
refreshLinkTestServeStatus().catch(function () {});
}
} else if (tab === "tunnels") {
if (typeof refreshLocalProxyStatus === "function") refreshLocalProxyStatus();
} else if (tab === "manage") {
loadManageData().catch(function () {});
}
}
function setManageSubtab(subtab) {
const valid = ["security", "bot", "backup", "doctor"];
if (valid.indexOf(subtab) === -1) subtab = "security";
state.manageSubtab = subtab;
try { localStorage.setItem(SUBTAB_KEY, subtab); } catch (_) {}
document.querySelectorAll(".subpill[data-subtab]").forEach(function (btn) {
const sel = btn.getAttribute("data-subtab") === subtab;
btn.setAttribute("aria-selected", sel ? "true" : "false");
btn.setAttribute("tabindex", sel ? "0" : "-1");
});
for (const id of valid) {
const pane = $("manage-" + id);
if (pane) pane.classList.toggle("hidden", id !== subtab);
}
if (subtab === "security" || subtab === "backup") {
loadManageData().catch(function () {});
} else if (subtab === "bot") {
loadBotStatus().catch(function () {});
}
}
async function initAuthSession() {
try {
const auth = await apiRequest("GET", "/api/v1/auth/status", null, true);
state.authStatus = auth;
if (auth && auth.authenticated) {
enterAuthenticatedWorkspace(auth);
} else {
renderLoginScreen(auth || {});
setViewMode("login");
}
} catch (err) {
renderLoginScreen({});
setViewMode("login");
showLoginError(err.message);
}
}
function showLoginError(msg) {
const box = $("login-error");
if (!box) return;
if (!msg) {
box.classList.add("hidden");
box.textContent = "";
return;
}
box.textContent = msg;
box.classList.remove("hidden");
}
function renderLoginScreen(auth) {
showLoginError("");
const passEnabled = Boolean(auth.password_enabled);
const tokEnabled = Boolean(auth.token_enabled);
const totpEnabled = Boolean(auth.totp_enabled);
const pkEnabled = Boolean(auth.passkey_enabled);
const pkElig = Boolean(auth.passkey_eligible);
const tlsActive = Boolean(auth.tls_active);
if ($("login-tls-badge")) {
$("login-tls-badge").textContent = tlsActive ? "HTTPS" : "HTTP";
$("login-tls-badge").className = tlsActive ? "badge badge-ok mono ltr-val" : "badge badge-muted mono ltr-val";
}
const pkSec = $("login-passkey-section");
const pkNote = $("login-passkey-note");
if (pkEnabled && pkElig && window.PublicKeyCredential) {
if (pkSec) pkSec.classList.remove("hidden");
if (pkNote) pkNote.classList.add("hidden");
} else if (pkEnabled && !pkElig && pkNote) {
if (pkSec) pkSec.classList.add("hidden");
pkNote.textContent = auth.passkey_reason || "Passkey unavailable";
pkNote.classList.remove("hidden");
} else {
if (pkSec) pkSec.classList.add("hidden");
if (pkNote) pkNote.classList.add("hidden");
}
const upFields = $("login-userpass-fields");
const tokDetails = $("login-token-details");
if (upFields) upFields.classList.toggle("hidden", !passEnabled && tokEnabled);
if (tokDetails) {
tokDetails.classList.toggle("hidden", !tokEnabled);
if (!passEnabled && tokEnabled) tokDetails.open = true;
}
if ($("login-2fa-step")) {
$("login-2fa-step").classList.toggle("hidden", !totpEnabled);
}
}
async function handleLoginSubmit(e) {
e.preventDefault();
showLoginError("");
const username = ($("login-username") && $("login-username").value || "").trim();
const password = ($("login-password") && $("login-password").value) || "";
const token = ($("login-token") && $("login-token").value || "").trim();
const twoFA = ($("login-totp") && $("login-totp").value || "").trim();
const rememberMe = Boolean($("login-remember") && $("login-remember").checked);
const payload = {
username: username,
password: password,
token: token,
remember_me: rememberMe
};
const twoFACompact = twoFA.replace(/[\s-]+/g, "");
if (/^\d{6}$/.test(twoFACompact)) {
payload.totp_code = twoFACompact;
} else if (twoFA) {
payload.recovery_code = twoFA;
}
const btn = $("btn-login-submit");
if (btn) btn.disabled = true;
try {
const res = await apiPost("/api/v1/auth/login", payload, true);
if (res && res.used_recovery) {
toast("ورود با کد بازیابی انجام شد؛ این کد باطل گردید.", "warn");
}
const nextAuth = await apiRequest("GET", "/api/v1/auth/status", null, true);
state.authStatus = nextAuth;
if ($("login-password")) $("login-password").value = "";
if ($("login-totp")) $("login-totp").value = "";
enterAuthenticatedWorkspace(nextAuth || { authenticated: true });
} catch (err) {
if (err.payload && err.payload.requires_totp && $("login-2fa-step")) {
$("login-2fa-step").classList.remove("hidden");
$("login-totp").focus();
}
showLoginError(err.message);
} finally {
if (btn) btn.disabled = false;
}
}
async function handlePasskeySignIn() {
if (!window.PublicKeyCredential) {
showLoginError("WebAuthn / Passkey unsupported");
return;
}
showLoginError("");
const btn = $("btn-passkey-signin");
if (btn) btn.disabled = true;
try {
const opts = await apiPost("/api/v1/auth/passkey/login/options", {}, true);
const pkOpts = {
challenge: b64urlToBuf(opts.challenge),
rpId: opts.rpId,
timeout: opts.timeout || 180000,
userVerification: opts.userVerification || "preferred",
allowCredentials: (opts.allowCredentials || []).map(function (c) {
return { type: c.type || "public-key", id: b64urlToBuf(c.id) };
})
};
const cred = await navigator.credentials.get({ publicKey: pkOpts });
if (!cred) throw new Error("Passkey cancelled");
const assertion = {
id: cred.id,
rawId: bufToB64url(cred.rawId),
type: cred.type,
response: {
clientDataJSON: bufToB64url(cred.response.clientDataJSON),
authenticatorData: bufToB64url(cred.response.authenticatorData),
signature: bufToB64url(cred.response.signature),
userHandle: cred.response.userHandle ? bufToB64url(cred.response.userHandle) : ""
}
};
await apiPost("/api/v1/auth/passkey/login/finish", assertion, true);
const nextAuth = await apiRequest("GET", "/api/v1/auth/status", null, true);
state.authStatus = nextAuth;
enterAuthenticatedWorkspace(nextAuth || { authenticated: true });
} catch (err) {
showLoginError(err.message);
} finally {
if (btn) btn.disabled = false;
}
}
async function handleLogout() {
stopPolling();
try {
await apiPost("/api/v1/auth/logout", {}, true);
} catch (_) {}
state.status = null;
state.paths = null;
state.peers = null;
state.mappings = null;
state.policy = null;
state.transports = null;
state.panelSettings = null;
state.systemIntegrations = null;
state.pairInfo = null;
state.linktestReport = null;
resetSpoofReview();
state.samples = [];
state.prevCounters = null;
await initAuthSession();
}
function renderRailBasePath() {
if (!$("rail-base-path")) return;
if (state.secretBasePath && state.secretBasePath !== "/") {
renderMaskedSecret($("rail-base-path"), "/••••••/", state.secretBasePath, window.location.origin + state.secretBasePath);
} else {
clearEl($("rail-base-path"));
$("rail-base-path").appendChild(el("span", { class: "mono ltr-val", text: "/" }));
}
}
function enterAuthenticatedWorkspace(auth) {
setViewMode("app");
if ($("rail-auth-user")) $("rail-auth-user").textContent = (auth && auth.username) || "panel";
state.secretBasePath = (auth && auth.base_path) || "/";
renderRailBasePath();
try {
const savedSub = localStorage.getItem(SUBTAB_KEY);
if (savedSub) setManageSubtab(savedSub);
const savedTab = localStorage.getItem(TAB_KEY);
setTab(savedTab || "overview");
} catch (_) {
setTab("overview");
}
refreshAll();
startPolling();
}
function startPolling() {
stopPolling();
state.pollTimer = setInterval(function () {
if (!state.paused) refreshAll();
}, 4500);
}
function stopPolling() {
if (state.pollTimer) {
clearInterval(state.pollTimer);
state.pollTimer = null;
}
}
async function refreshAll(opts) {
if (state.refreshInFlight) return;
state.refreshInFlight = true;
const revision = protocolRevision;
const showLoading = Boolean((opts && opts.showLoading) || !state.status);
const loadBar = $("global-loading-bar");
const errBox = $("global-error-box");
if (showLoading && loadBar) {
loadBar.classList.remove("hidden");
}
try {
const [caps, st, ps, peers, mp, pol, tr, ev, lg, doc, pairInfo, quotaInfo, opsTel] = await Promise.all([
apiGet("/api/v1/capabilities"),
apiGet("/api/v1/status"),
apiGet("/api/v1/paths"),
apiGet("/api/v1/peers"),
apiGet("/api/v1/mappings"),
apiGet("/api/v1/policy"),
apiGet("/api/v1/transports"),
apiGet("/api/v1/events?limit=60"),
apiGet("/api/v1/logs?tail=80"),
apiGet("/api/v1/doctor"),
apiGet("/api/v1/pair/info").catch(function () { return null; }),
apiGet("/api/v1/quota").catch(function () { return null; }),
apiGet("/api/v1/ops/telemetry").catch(function () { return null; })
]);
state.controlsEnabled = Boolean(caps && caps.controls_enabled);
state.status = st;
state.paths = ps;
state.peers = peers;
state.mappings = mp;
state.policy = pol;
if (revision === protocolRevision) state.transports = tr;
state.events = ev;
state.logs = (lg && lg.entries) || [];
state.doctor = doc;
if (pairInfo) state.pairInfo = pairInfo;
if (quotaInfo) state.quota = quotaInfo;
if (opsTel) state.opsTelemetry = opsTel;
if (errBox) errBox.classList.add("hidden");
if ($("readonly-banner")) $("readonly-banner").classList.toggle("hidden", state.controlsEnabled);
recordLiveSample(st, ps);
renderAll();
if (state.tab === "linktest") {
syncLinkTestPrefill();
if (typeof refreshLinkTestServeStatus === "function") {
refreshLinkTestServeStatus().catch(function () {});
}
}
} catch (err) {
state.prevCounters = null;
if (errBox) {
if ($("global-error-text")) $("global-error-text").textContent = err.message || "Connection error";
errBox.classList.remove("hidden");
}
} finally {
if (loadBar) loadBar.classList.add("hidden");
state.refreshInFlight = false;
}
}
function recordLiveSample(st, ps) {
const totals = (st && st.forwarder_totals) || {};
const txBytes = Number(totals.bytes_sent || 0);
const rxBytes = Number(totals.bytes_received || 0);
const nowMs = Date.now();
let totalMbps = null, txMbps = null, rxMbps = null;
if (state.prevCounters && nowMs > state.prevCounters.ts && st.forwarder_totals && txBytes >= state.prevCounters.txBytes && rxBytes >= state.prevCounters.rxBytes) {
const dtSec = (nowMs - state.prevCounters.ts) / 1000;
if (dtSec > 0.2) {
txMbps = ((txBytes - state.prevCounters.txBytes) * 8) / (dtSec * 1e6);
rxMbps = ((rxBytes - state.prevCounters.rxBytes) * 8) / (dtSec * 1e6);
totalMbps = Math.max(0, txMbps + rxMbps);
}
} else if (ps && ps.active_paths && ps.active_paths.length) {
const bestSnap = ps.active_paths.find(function (p) { return p.info && p.info.path_id === st.best_path_id; }) || ps.active_paths[0];
if (bestSnap && bestSnap.info && bestSnap.info.goodput_bps > 0) {
totalMbps = Number(bestSnap.info.goodput_bps) / 1e6;
}
}
state.prevCounters = st.forwarder_totals ? { ts: nowMs, txBytes: txBytes, rxBytes: rxBytes } : null;
let rttMs = 0;
if (ps && ps.active_paths && ps.active_paths.length) {
const bestSnap = ps.active_paths.find(function (p) { return p.info && p.info.path_id === st.best_path_id; }) || ps.active_paths[0];
if (bestSnap && bestSnap.info) {
rttMs = fmtDurNsMs(bestSnap.info.ewma_rtt || bestSnap.info.last_rtt);
}
}
state.samples.push({
ts: new Date().toISOString(),
bw: totalMbps, tx: txMbps, rx: rxMbps,
rtt: rttMs > 0 ? Number(rttMs.toFixed(1)) : null
});
if (state.samples.length > 1000) {
state.samples = state.samples.slice(state.samples.length - 1000);
}
}
function renderAll() {
renderOverview();
renderChart();
renderTunnels();
renderMappings();
renderManage();
syncPermissionLocks();
}
function syncPermissionLocks() {
document.querySelectorAll(".ctrl-need").forEach(function (node) {
if (node.dataset.noAutoUnlock === "1") return;
node.disabled = !state.controlsEnabled;
});
document.querySelectorAll(".seg-btn").forEach(function (btn) {
btn.disabled = !state.controlsEnabled;
});
document.querySelectorAll(".carrier-ctrl").forEach(function (node) {
node.disabled = !state.controlsEnabled || !!node.closest('[aria-busy="true"]');
});
const ovDrain = $("btn-ov-drain");
if (ovDrain) {
const hasPath = Boolean(getPrimaryActionPath());
ovDrain.disabled = !state.controlsEnabled || !hasPath;
}
}
function roleLabel(role) {
if (role === "primary") return t("role_primary", "ایران (ورودی)");
if (role === "secondary") return t("role_secondary", "خارج (خروجی)");
return role || "—";
}
function getPrimaryActionPath() {
const st = state.status || {};
const ps = state.paths || {};
const active = ps.active_paths || [];
if (!st.daemon_running || st.peer_reachable === false || !st.best_path_id) return null;
return active.find(p => p.info && p.info.path_id === st.best_path_id && !p.stale && p.info.state !== "DOWN") || null;
}
function renderOverview() {
const st = state.status || {};
const ps = state.paths || {};
const active = ps.active_paths || [];
const maxWarm = ps.max_warm_paths || st.max_warm_paths || active.length;
const peers = (state.peers && state.peers.peers) || [];
const maps = (state.mappings && state.mappings.mappings) || [];
const pol = (state.policy && state.policy.policy) || {};
const drained = new Set(pol.drained_paths || []);
const upPaths = active.filter(function (p) { return p.info && p.info.state === "UP"; });
const degradedPaths = active.filter(function (p) {
return p.info && (p.info.state === "DEGRADED" || p.info.state === "STALLED" || p.info.state === "ONE_WAY");
});
if ($("clock-readout")) {
$("clock-readout").textContent = st.observed_at ? fmtClockShort(st.observed_at) + " UTC" : "--:--:-- UTC";
}
if ($("rail-role-label")) {
$("rail-role-label").textContent = st.role === "primary" ? (state.lang === "en" ? "Iran" : "ایران") : st.role === "secondary" ? (state.lang === "en" ? "Kharej" : "خارج") : "—";
}
if ($("rail-version")) {
const rv = st.version ? String(st.version).trim() : "";
$("rail-version").textContent = rv ? (rv.startsWith("v") ? rv : "v" + rv) : "-";
}
if ($("header-node-role")) $("header-node-role").textContent = roleLabel(st.role);
if ($("header-node-id")) $("header-node-id").textContent = st.node_id ? st.node_id.slice(0, 12) : "-";
if ($("header-mode-label")) {
$("header-mode-label").textContent = state.controlsEnabled
? (state.lang === "en" ? "Interactive" : "مدیریت فعال")
: (state.lang === "en" ? "Read-Only" : "فقط‌خواندنی");
}
if ($("nav-paths-count")) $("nav-paths-count").textContent = active.length + "/" + maxWarm;
if ($("nav-maps-count")) $("nav-maps-count").textContent = String(maps.length);
const pill = $("ov-status-pill");
const statusDot = $("ov-status-dot");
const statusTxt = $("ov-status-text");
const liveDot = $("live-dot");
let statusClass = "is-up";
let statusLabel = t("state_online", "آنلاین");
const pathUnit = state.lang === "en" ? " paths" : " مسیر";
let mobLine = upPaths.length + "/" + maxWarm + pathUnit;
if (!st.daemon_running) {
statusClass = "is-down";
statusLabel = t("state_stopped", "متوقف");
mobLine = statusLabel;
} else if (peers.length === 0 || st.peer_reachable === false || (upPaths.length === 0 && degradedPaths.length === 0)) {
statusClass = "is-down";
statusLabel = t("state_offline", "آفلاین");
mobLine = statusLabel;
} else if (degradedPaths.length > 0 || upPaths.length < active.length) {
statusClass = "is-degraded";
statusLabel = t("state_degraded", "افت کیفیت");
mobLine = upPaths.length + "/" + active.length + pathUnit;
}
const profiles = (st.profiles || []).filter(p=>p.state!=="OFF");
if (st.daemon_running && profiles.length) {
const healthy = profiles.filter(p=>p.state==="UP").length;
if (healthy || profiles.some(p=>p.state==="DEGRADED") || upPaths.length) {
const degraded = healthy < profiles.length || degradedPaths.length > 0;
statusClass = degraded ? "is-degraded" : "is-up";
statusLabel = degraded ? t("state_degraded","افت کیفیت") : t("state_online","آنلاین");
mobLine = healthy + "/" + profiles.length + (state.lang==="en" ? " tunnels" : " تونل");
}
}
if (pill) pill.className = "status-pill " + statusClass;
if (statusDot) statusDot.className = "dot " + (statusClass === "is-down" ? "is-bad" : statusClass === "is-degraded" ? "is-warn" : "");
if (typeof updateOfflineDiagnostic === "function") updateOfflineDiagnostic(!st.daemon_running);
if (statusTxt) statusTxt.textContent = statusLabel;
if (liveDot) {
liveDot.className = "dot" + (state.paused ? " is-muted" : statusClass === "is-down" ? " is-bad" : statusClass === "is-degraded" ? " is-warn" : "");
}
if ($("mob-status-line")) $("mob-status-line").textContent = mobLine;
const primarySnap = getPrimaryActionPath();
const bestInfo = (primarySnap && primarySnap.info) || {};
$("ov-active-carrier").textContent = bestInfo.carrier || "—";
const firstPeer = peers.find(p => p.node_id === bestInfo.remote_node_id) || (peers.length === 1 ? peers[0] : null);
renderRouteSummary(st, active, bestInfo, drained);
if ($("ov-peer-id")) {
if (!firstPeer) {
$("ov-peer-id").textContent = "—";
$("ov-peer-id").removeAttribute("title");
} else {
const rawPid = String(firstPeer.node_id || "");
const pName = String(firstPeer.name || "").trim();
const pAddr = String(firstPeer.last_address || "").trim();
const shortTag = rawPid ? "#" + rawPid.slice(0, 6) : "";
let disp = "";
if (pName && pName !== rawPid) {
disp = pAddr ? (pName + " (" + pAddr + ")") : pName;
} else if (pAddr) {
disp = pAddr + (shortTag ? " · " + shortTag : "");
} else {
disp = shortTag || "—";
}
$("ov-peer-id").textContent = disp;
if (rawPid) $("ov-peer-id").setAttribute("title", rawPid);
}
}
const upPair = fmtUptimePair(st.uptime_seconds);
if ($("ov-uptime")) {
clearEl($("ov-uptime"));
$("ov-uptime").appendChild(st.daemon_running ? unitValEl(upPair.num, upPair.unit) : el("bdi", { class: "unit-val ltr-val mono", dir: "ltr", text: "—" }));
}
const copyPairLbl = $("btn-ov-copy-pair-lbl");
if (copyPairLbl) {
copyPairLbl.textContent = (state.pairInfo && state.pairInfo.active_code)
? t("qa_copy_pair", "کپی کد جفت‌سازی")
: t("qa_pair_setup", "کد جفت‌سازی");
}
const drainLbl = $("btn-ov-drain-lbl");
if (drainLbl) {
const pid = primarySnap && primarySnap.info && primarySnap.info.path_id;
const isDrained = pid && drained.has(pid);
drainLbl.textContent = isDrained ? t("qa_undrain", "بازگردانی مسیر") : t("qa_drain", "تخلیه مسیر");
}
const bestRTT = bestInfo.ewma_rtt || bestInfo.last_rtt || 0;
const bestLoss = Number(bestInfo.loss_rate || 0) * 100;
if ($("kpi-rtt")) {
clearEl($("kpi-rtt"));
$("kpi-rtt").appendChild(unitTextEl(bestRTT > 0 ? fmtDurText(bestRTT) : "—"));
}
if ($("kpi-jitter")) {
clearEl($("kpi-jitter"));
$("kpi-jitter").append("Jitter ", unitTextEl(bestInfo.jitter ? fmtDurText(bestInfo.jitter) : "—"));
}
if ($("kpi-loss")) {
clearEl($("kpi-loss"));
$("kpi-loss").appendChild(primarySnap ? unitValEl(bestLoss.toFixed(1), "%") : el("bdi", { class: "unit-val ltr-val mono", dir: "ltr", text: "—" }));
}
if ($("kpi-paths-hint")) {
$("kpi-paths-hint").textContent = faDigits(upPaths.length) + "/" + faDigits(maxWarm);
}
const tot = st.forwarder_totals || {};
if ($("kpi-streams")) {
$("kpi-streams").textContent = String(tot.active_streams || 0);
}
if ($("kpi-maps-hint")) {
$("kpi-maps-hint").textContent = faDigits(maps.length) + (state.lang === "en" ? " rules" : " پورت");
}
const latestSample = state.samples[state.samples.length - 1] || { bw: null };
if ($("kpi-bytes")) {
clearEl($("kpi-bytes"));
$("kpi-bytes").appendChild(unitTextEl(fmtBytes(Number(tot.bytes_sent || 0) + Number(tot.bytes_received || 0))));
}
if ($("kpi-speed")) {
clearEl($("kpi-speed"));
$("kpi-speed").appendChild(unitValEl(rateText(latestSample.bw), "Mbps"));
}
const ringCirc = 138.23; // 2 * PI * 22
function setGauge(arcId, valId, pct, label, forceTone) {
const arc = $(arcId);
const vEl = $(valId);
const clamped = Math.max(0, Math.min(100, Number(pct || 0)));
if (arc) {
arc.setAttribute("stroke-dasharray", ((clamped / 100) * ringCirc).toFixed(1) + " " + ringCirc.toFixed(1));
if (forceTone) arc.setAttribute("class", "radial-arc " + forceTone);
}
if (vEl) vEl.textContent = label != null ? label : (Math.round(clamped) + "%");
}
const healthScore = st.best_path_score > 0
? Number(st.best_path_score)
: (upPaths.length > 0 ? 100 : (degradedPaths.length > 0 ? 60 : 0));
const healthTone = healthScore >= 75 ? "is-ok" : healthScore >= 40 ? "is-warn" : "is-bad";
setGauge("gauge-health-arc", "gauge-health-val", healthScore, st.daemon_running ? Math.round(healthScore) + "%" : "—", healthTone);
const sysTel = (state.opsTelemetry && state.opsTelemetry.system) || null;
const kernelAud = (state.opsTelemetry && state.opsTelemetry.kernel_audit) || null;
if (sysTel) {
const cpuP = Number(sysTel.cpu_percent || 0);
const ramP = Number(sysTel.ram_percent || 0);
setGauge("gauge-cpu-arc", "gauge-cpu-val", cpuP, cpuP.toFixed(0) + "%", cpuP > 85 ? "is-warn" : "is-cobalt");
setGauge("gauge-ram-arc", "gauge-ram-val", ramP, ramP.toFixed(0) + "%", ramP > 85 ? "is-warn" : "is-sapphire");
if ($("gauge-ram-sub") && sysTel.ram_total_mb > 0) {
$("gauge-ram-sub").textContent = "RAM " + Math.round(sysTel.ram_used_mb || 0) + "M";
}
if ($("lt-spoof-cap-badge")) {
const capOk = Boolean(sysTel.raw_cap_available);
$("lt-spoof-cap-badge").className = "badge " + (capOk ? "badge-ok" : "badge-warn") + " mono ltr-val";
$("lt-spoof-cap-badge").textContent = capOk
? "CAP_NET_RAW: OK"
: (state.lang === "en" ? "CAP_NET_RAW: Off" : "CAP_NET_RAW: نیازمند مجوز");
}
}
if ($("ov-kernel-score")) {
const kEl = $("ov-kernel-score");
if (!kernelAud) {
kEl.textContent = "—";
kEl.style.color = "";
} else {
const kParams = kernelAud.params || [];
const ccParam = kParams.find(function (x) { return x.key === "tcp_congestion_control"; });
const bbrOn = ccParam ? String(ccParam.current || "").toLowerCase() === "bbr" : Boolean(kernelAud.aligned_count >= kernelAud.total_count);
const ratio = faDigits(kernelAud.aligned_count) + "/" + faDigits(kernelAud.total_count);
if (state.lang === "en") {
kEl.textContent = (bbrOn ? "BBR On · " : "BBR Off · ") + (kernelAud.aligned_count + "/" + kernelAud.total_count);
} else {
kEl.textContent = (bbrOn ? "BBR فعال · " : "BBR غیرفعال · ") + ratio;
}
kEl.style.color = (bbrOn && kernelAud.aligned_count >= kernelAud.total_count)
? "var(--ok-text)"
: bbrOn ? "var(--text-1)" : "var(--warn-text)";
}
}
const probes = state.netProbes || (state.opsTelemetry && state.opsTelemetry.net_probes) || [];
function setNetChip(id, name) {
const elNode = $(id);
if (!elNode) return;
const hit = probes.find(function (p) { return String(p.name || "").toLowerCase() === name; });
if (!hit) {
elNode.textContent = "—";
elNode.style.color = "";
return;
}
if (hit.reachable) {
elNode.textContent = Number(hit.rtt_ms || 0).toFixed(0) + " ms";
elNode.style.color = "var(--ok-text)";
} else {
elNode.textContent = state.lang === "en" ? "Blocked" : "مسدود";
elNode.style.color = "var(--bad-text)";
}
}
setNetChip("ov-google-rtt", "google");
setNetChip("ov-github-rtt", "github");
const qSnap = st.quota || (state.quota && state.quota.quota) || null;
const qText = $("ov-quota-text");
const qFill = $("ov-quota-fill");
const qWrap = $("ov-quota-bar-wrap");
const rSched = $("ov-restart-sched");
if (qText && qFill) {
if (qSnap && Number(qSnap.limit_bytes || 0) > 0) {
const pct = Math.max(0, Math.min(100, Number(qSnap.used_percent || 0)));
qText.textContent = fmtBytes(qSnap.used_bytes || 0) + " / " + fmtBytes(qSnap.limit_bytes) + " (" + pct.toFixed(0) + "%)";
qFill.style.width = pct.toFixed(1) + "%";
qFill.className = "quota-fill" + (qSnap.exceeded ? " is-bad" : qSnap.warn_triggered ? " is-warn" : "");
if (qWrap) qWrap.setAttribute("aria-valuenow", String(Math.round(pct)));
} else {
const curUsed = qSnap ? (qSnap.used_bytes || 0) : (Number(tot.bytes_sent || 0) + Number(tot.bytes_received || 0));
qText.textContent = fmtBytes(curUsed) + " / " + t("quota_unlimited", "نامحدود");
qFill.style.width = "0%";
qFill.className = "quota-fill";
if (qWrap) qWrap.setAttribute("aria-valuenow", "0");
}
}
if (rSched) {
if (qSnap && qSnap.next_restart_at) {
rSched.className = "badge badge-info mono ltr-val";
rSched.textContent = (state.lang === "en" ? "Restart: " : "ری‌استارت: ") + fmtClockShort(qSnap.next_restart_at) + " UTC";
} else {
rSched.className = "badge badge-muted";
rSched.textContent = state.lang === "en" ? "No auto-restart" : "ری‌استارت زمان‌بندی خاموش";
}
}
const pathsBox = $("overview-paths");
if (pathsBox) {
clearEl(pathsBox);
if (active.length === 0) {
pathsBox.appendChild(el("div", { class: "empty-inline", text: t("empty_paths", "مسیر فعالی متصل نیست") }));
} else {
for (const p of active.slice(0, 4)) {
const info = p.info || {};
const pm = formatPathMeta(p);
const pid = pm.pid;
const isBest = pid !== "" && pid === st.best_path_id;
const isDrained = drained.has(pid);
const stInfo = stateBadgeInfo(isDrained ? "DRAINING" : info.state);
pathsBox.appendChild(el("div", { class: "ledger-row" + (isBest ? " is-best" : ""), title: pid },
el("div", { class: "head-actions" },
el("span", { class: "badge badge-muted mono ltr-val", text: pm.carrier }),
pm.dirLabel ? el("span", { class: "badge badge-muted", text: pm.dirLabel }) : null,
el("span", { class: "mono ltr-val", style: "font-size:12px;color:var(--text-2);", text: pm.label })
),
el("div", { class: "head-actions" },
isBest ? el("span", { class: "badge badge-info", text: t("path_best_lbl", "بهترین") }) : null,
unitTextEl(fmtDurText(info.ewma_rtt || info.last_rtt)),
el("span", { class: "badge " + stInfo.cls, text: stInfo.label })
)
));
}
}
}
}
function rateText(value) {
return Number.isFinite(value) ? value.toFixed(1) : "—";
}
function renderChart() {
const svgEl = $("chart-svg");
const emptyEl = $("chart-empty");
const statsEl = $("chart-stats");
const cutoff = Date.now() - Number($("chart-window").value) * 1000;
const samples = state.samples.filter(sample => Date.parse(sample.ts) >= cutoff);
const hasData = samples.filter(sample => Number.isFinite(sample.rx)).length >= 2;
$("chart-now").replaceChildren(unitValEl(rateText(samples.at(-1)?.bw), "Mbps"));
if (!hasData) {
if (svgEl) svgEl.classList.add("hidden");
if (statsEl) statsEl.classList.add("hidden");
if (emptyEl) emptyEl.classList.remove("hidden");
return;
}
if (svgEl) svgEl.classList.remove("hidden");
if (statsEl) statsEl.classList.remove("hidden");
if (emptyEl) emptyEl.classList.add("hidden");
const bw = samples.map(sample => sample.bw);
const validBw = bw.filter(Number.isFinite);
const liveRtts = samples.map(sample => sample.rtt).filter(v => v > 0);
const ceiling = Math.max(1, Math.ceil(Math.max(...samples.map(s => Math.max(s.rx || 0, s.tx || 0))) * 1.1));
$("tick-hi").textContent = String(ceiling);
$("tick-mid").textContent = String(ceiling / 2);
const start = Date.parse(samples[0].ts);
const span = Math.max(1, Date.parse(samples.at(-1).ts) - start);
for (const key of ["rx", "tx"]) {
let line = "", area = "", segment = "", firstX, lastX;
for (const sample of samples) {
const x = (42 + 552 * (Date.parse(sample.ts) - start) / span).toFixed(1);
if (sample[key] == null || (lastX && x - lastX > 552 * 12000 / span)) {
if (segment) area += segment + " L" + lastX + " 124 L" + firstX + " 124 Z ";
segment = "";
if (sample[key] == null) continue;
}
if (!segment) firstX = x;
const point = (segment ? "L" : "M") + x + " " + (124 - sample[key] * 100 / ceiling).toFixed(1);
line += point;
segment += point;
lastX = x;
}
if (segment) area += segment + " L" + lastX + " 124 L" + firstX + " 124 Z";
$(key === "rx" ? "svg-bw" : "svg-tx").setAttribute("d", line);
if (key === "rx") $("svg-area").setAttribute("d", area);
}
const avg = validBw.length ? validBw.reduce(function (a, b) { return a + b; }, 0) / validBw.length : null;
if ($("stat-avg")) {
clearEl($("stat-avg"));
$("stat-avg").appendChild(unitValEl(rateText(avg), "Mbps"));
}
if ($("stat-peak")) {
clearEl($("stat-peak"));
$("stat-peak").appendChild(unitValEl(validBw.length ? Math.max.apply(null, validBw).toFixed(1) : "—", "Mbps"));
}
if ($("stat-min-rtt")) {
clearEl($("stat-min-rtt"));
$("stat-min-rtt").appendChild(liveRtts.length ? unitValEl(Math.min.apply(null, liveRtts).toFixed(1), "ms") : el("bdi", { class: "unit-val ltr-val mono", dir: "ltr", text: "—" }));
}
}
function handleQuickCopyPair(btn) {
if (state.pairInfo && state.pairInfo.active_code) {
copyToClipboard(state.pairInfo.active_code, btn, t("copied_btn", "کپی شد"));
return;
}
openPairModal(btn);
}
async function handleQuickCopySetup(btn) {
setButtonLoading(btn, "...");
try {
const res = state.controlsEnabled
? await apiPost("/api/v1/setup-link/generate", {})
: await apiGet("/api/v1/setup-link");
if (res && res.setup_link) {
copyToClipboard(res.setup_link, btn, t("copied_btn", "کپی شد"));
toast(state.lang === "en" ? "Setup link copied (RD-SETUP1)" : "لینک تنظیمات کپی شد (RD-SETUP1)", "ok");
}
} catch (err) {
toast(err.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
function handleQuickDrain(btn) {
const snap = getPrimaryActionPath();
if (!snap || !snap.info || !snap.info.path_id) return;
const pid = snap.info.path_id;
const pol = (state.policy && state.policy.policy) || {};
const drained = new Set(pol.drained_paths || []);
const isDrained = drained.has(pid);
const execDrain = function () {
runAction(btn, async function () {
await apiPost("/api/v1/paths/drain", { path_id: pid, drain: !isDrained });
toast(isDrained ? "مسیر به سرویس برگشت." : "مسیر در حالت Drain قرار گرفت.", "ok");
});
};
if (!isDrained) {
openConfirmModal({
title: t("qa_drain", "تخلیه مسیر"),
message: state.lang === "en" ? "Drain active traffic from this path?" : "ترافیک از این مسیر تخلیه شود؟",
code: pid,
confirmLabel: t("qa_drain", "تخلیه مسیر"),
trigger: btn,
onConfirm: execDrain
});
} else {
execDrain();
}
}
function extractHostFromAddr(addr) {
const s = String(addr || "").trim();
if (!s) return "";
if (s.startsWith("[")) {
const end = s.indexOf("]");
return end > 1 ? s.slice(1, end) : s;
}
const lastColon = s.lastIndexOf(":");
if (lastColon > 0 && s.indexOf(":") === lastColon) {
return s.slice(0, lastColon);
}
return s;
}
function syncLinkTestPrefill() {
const view = $("view-linktest");
if (view && state.status) {
view.classList.toggle("lt-role-iran", state.status.role === "primary");
}
const hostInp = $("lt-host");
if (hostInp && hostInp.value.trim() === "") {
const peers = (state.peers && state.peers.peers) || [];
if (peers.length > 0 && peers[0].last_address) {
hostInp.value = extractHostFromAddr(peers[0].last_address);
}
}
const pubInp = $("lt-serve-pub");
if (pubInp && pubInp.value.trim() === "" && window.location && window.location.hostname) {
const h = window.location.hostname;
if (h !== "127.0.0.1" && h !== "localhost" && h !== "::1") {
pubInp.placeholder = h;
}
}
}
function applyPastedLinktestCode(raw) {
const txt = String(raw || "").trim();
if (!txt.startsWith("RD-LT1|")) return false;
const parts = txt.split("|");
if (parts.length < 4) return false;
if ($("lt-host") && parts[1].trim()) $("lt-host").value = parts[1].trim();
if ($("lt-port") && parts[2].trim()) $("lt-port").value = parts[2].trim();
if ($("lt-token") && parts[3].trim()) $("lt-token").value = parts[3].trim();
return true;
}
let ltServeTimer = null;
function renderLinkTestServeStatus(st) {
const active = Boolean(st && st.active);
const badge = $("lt-serve-badge");
const box = $("lt-serve-active");
const startBtn = $("btn-lt-serve-start");
const stopBtn = $("btn-lt-serve-stop");
if (badge) {
badge.className = active ? "badge badge-ok" : "badge badge-muted";
badge.textContent = active ? t("lt_serve_active", "آماده دریافت") : t("lt_serve_idle", "خاموش");
}
if (startBtn) startBtn.classList.toggle("hidden", active);
if (stopBtn) stopBtn.classList.toggle("hidden", !active);
if (box) box.classList.toggle("hidden", !active);
if (ltServeTimer) {
clearInterval(ltServeTimer);
ltServeTimer = null;
}
if (!active) return;
if ($("lt-serve-code")) $("lt-serve-code").textContent = st.connect_code || st.token || "—";
if ($("lt-serve-port") && st.base_port) $("lt-serve-port").value = String(st.base_port);
if ($("lt-serve-ports")) {
const pMap = st.protocol_ports || {};
const vals = Object.keys(pMap).map(function (k) { return Number(pMap[k] || 0); }).filter(function (v) { return v > 0; });
if (vals.length > 0) {
const minP = Math.min.apply(null, vals);
const maxP = Math.max.apply(null, vals);
$("lt-serve-ports").textContent = "Ports " + minP + "–" + maxP;
} else {
$("lt-serve-ports").textContent = "Port " + String(st.base_port || 9990);
}
}
if ($("lt-serve-asym-badge")) {
const asymOk = Boolean(st.asym_ready);
$("lt-serve-asym-badge").className = asymOk ? "badge badge-ok" : "badge badge-warn";
$("lt-serve-asym-badge").textContent = asymOk
? "asymmetric: OK"
: (state.lang === "en" ? "asymmetric: CAP_NET_RAW needed" : "asymmetric: نیازمند CAP_NET_RAW");
}
function updateCountdown() {
const expEl = $("lt-serve-exp");
if (!expEl || !st.expires_at) return;
const ms = new Date(st.expires_at).getTime() - Date.now();
if (isNaN(ms) || ms <= 0) {
expEl.textContent = "00:00";
clearInterval(ltServeTimer);
ltServeTimer = null;
return;
}
const totalSec = Math.floor(ms / 1000);
const m = String(Math.floor(totalSec / 60)).padStart(2, "0");
const s = String(totalSec % 60).padStart(2, "0");
expEl.textContent = m + ":" + s;
}
updateCountdown();
ltServeTimer = setInterval(updateCountdown, 1000);
}
async function refreshLinkTestServeStatus() {
const st = await apiGet("/api/v1/linktest/serve/status");
renderLinkTestServeStatus(st);
return st;
}
async function startLinkTestServer(btn) {
const basePort = parseInt(($("lt-serve-port") && $("lt-serve-port").value) || "9990", 10) || 9990;
const pubHost = ($("lt-serve-pub") && $("lt-serve-pub").value || "").trim();
setButtonLoading(btn, "...");
try {
const st = await apiPost("/api/v1/linktest/serve/start", {
base_port: basePort,
public_host: pubHost,
enable_dns: $("lt-enable-dns").checked,
ttl_seconds: 600
});
renderLinkTestServeStatus(st);
toast(t("lt_serve_active", "آماده دریافت"), "ok");
} catch (err) {
toast(err.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
async function stopLinkTestServer(btn) {
setButtonLoading(btn, "...");
try {
const st = await apiPost("/api/v1/linktest/serve/stop", {});
renderLinkTestServeStatus(st);
toast(t("lt_serve_idle", "خاموش"), "warn");
} catch (err) {
toast(err.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
function mapLinktestProtoToCarrier(proto) {
const p = String(proto || "").toLowerCase();
if (p === "tcp-tls-stealth" || p === "tcp-tls-chrome" || p === "tcp-tls") return "tcp-tls";
if (p === "h2-tls") return "h2-tls";
if (p === "wss-tls" || p === "ws-plain") return "wss-tls";
if (p === "split-http" || p === "xhttp") return "split-http";
if (p === "quic") return "quic";
if (["udp-obfs","wg-udp","dnstt"].includes(p)) return p;
if (p === "asymmetric-quic" || p === "asymmetric-spoof") return "asymmetric-quic";
return p;
}
async function applyLinktestCarrier(proto, btn) {
const carrierName = mapLinktestProtoToCarrier(proto);
runAction(btn, async function () {
await apiPost("/api/v1/transports/update", {name:carrierName, enabled:true});
toast((state.lang === "en" ? "Applied carrier: " : "حامل فعال شد: ") + carrierName, "ok");
});
}
function stopLinktestJobTimer() {
if (state.ltJobTimer) {
clearTimeout(state.ltJobTimer);
state.ltJobTimer = null;
}
}
async function cancelLinkTestJob() {
const jid = state.ltJobId;
const btn = $("btn-cancel-linktest");
if (!jid || btn.disabled) return;
btn.disabled = true;
try {
await apiPost("/api/v1/linktest/cancel?id=" + encodeURIComponent(jid), {});
} catch (err) {
if (state.ltJobId === jid) {
btn.disabled = false;
$("lt-error").textContent = err.message;
$("lt-error").classList.remove("hidden");
}
}
}
async function handleLinkTestSubmit(e) {
e.preventDefault();
const errEl = $("lt-error");
if (errEl) errEl.classList.add("hidden");
const rawTok = ($("lt-token") && $("lt-token").value || "").trim();
applyPastedLinktestCode(rawTok);
const targetHost = ($("lt-host") && $("lt-host").value || "").trim();
const token = ($("lt-token") && $("lt-token").value || "").trim();
const basePort = parseInt(($("lt-port") && $("lt-port").value) || "9990", 10) || 9990;
const sni = ($("lt-sni") && $("lt-sni").value || "").trim();
const spoofRaw = ($("lt-spoof-ips") && $("lt-spoof-ips").value || "").trim();
const spoofSourceIPs = spoofRaw ? spoofRaw.split(",").map(function (x) { return x.trim(); }).filter(Boolean) : [];
const mode = state.ltMode || "quick";
if (!targetHost) {
if (errEl) {
errEl.textContent = state.lang === "en" ? "Target host is required." : "نشانی سرور خارج الزامی است.";
errEl.classList.remove("hidden");
}
return;
}
const hasPairedPeers = Boolean(state.peers && state.peers.peers && state.peers.peers.length > 0);
if (!token && !hasPairedPeers) {
if (errEl) {
errEl.textContent = state.lang === "en" ? "Test token is required when no peers are paired." : "کد یا توکن تست (یا جفت‌سازی قبلی با سرور خارج) الزامی است.";
errEl.classList.remove("hidden");
}
return;
}
stopLinktestJobTimer();
const btn = $("btn-run-linktest");
const cancelBtn = $("btn-cancel-linktest");
setButtonLoading(btn, t("lt_running", "در حال تست..."));
if (cancelBtn) cancelBtn.classList.add("hidden");
try {
const ltPayload = {
direction: $("lt-direction").value,
target_host: targetHost,
base_port: basePort,
token: token,
sni: sni,
spoof_source_ips: spoofSourceIPs
};
if (mode === "aggressive" || mode === "turbo") {
ltPayload.preset = mode;
} else {
ltPayload.mode = mode;
}
const initRep = await apiPost("/api/v1/linktest/start", ltPayload);
state.ltJobId = initRep.job_id || null;
state.linktestReport = initRep;
renderLinkTestResults(initRep);
if (!initRep.job_id || initRep.done) {
clearButtonLoading(btn);
if (cancelBtn) cancelBtn.classList.add("hidden");
return;
}
const jobID = initRep.job_id;
if (cancelBtn) {
cancelBtn.disabled = false;
cancelBtn.classList.remove("hidden");
}
const pollOnce = async function () {
if (state.ltJobId !== jobID) return;
try {
const snap = await apiGet("/api/v1/linktest/job?id=" + encodeURIComponent(jobID));
if (state.ltJobId !== jobID) return;
state.linktestReport = snap;
if ($("nav-linktest-badge") && snap && snap.recommended) {
$("nav-linktest-badge").textContent = snap.recommended;
}
renderLinkTestResults(snap);
if (snap.done) {
stopLinktestJobTimer();
state.ltJobId = null;
clearButtonLoading(btn);
if (cancelBtn) cancelBtn.classList.add("hidden");
} else {
state.ltJobTimer = setTimeout(pollOnce, 450);
}
} catch (pollErr) {
if (state.ltJobId !== jobID) return;
stopLinktestJobTimer();
state.ltJobId = null;
clearButtonLoading(btn);
if (cancelBtn) cancelBtn.classList.add("hidden");
if (errEl) {
errEl.textContent = pollErr.message;
errEl.classList.remove("hidden");
}
}
};
state.ltJobTimer = setTimeout(pollOnce, 450);
} catch (err) {
clearButtonLoading(btn);
if (cancelBtn) cancelBtn.classList.add("hidden");
if (errEl) {
errEl.textContent = err.message;
errEl.classList.remove("hidden");
}
toast(err.message, "bad");
}
}
function linkTestPhaseLabel(phase) {
const labels = {
STARTING: ["در حال شروع", "Starting"],
WAITING: ["در انتظار", "Waiting"],
STABILITY: ["سنجش پایداری", "Stability"],
QUEUED: ["در صف سنجش سرعت", "Queued for speed"],
MTU_PROBE: ["اندازه‌گیری MTU", "Measuring MTU"],
SPEED: ["سنجش سرعت", "Speed"],
UPLOAD: ["رفت، فرستنده به گیرنده", "Upload · sender to receiver"],
DOWNLOAD: ["برگشت، گیرنده به فرستنده", "Download · receiver to sender"],
COMPLETE: ["پایان تست", "Complete"],
TIMED_OUT: ["پایان مهلت", "Timed out"],
CANCELLED: ["لغوشده", "Cancelled"],
NOT_RUN: ["اجرا نشده", "Not run"],
RUNNING: ["در حال اجرا", "Running"],
PASS: ["موفق", "Passed"],
PARTIAL: ["ناقص", "Partial"],
FAILED: ["ناموفق", "Failed"]
};
const label = labels[phase];
return label ? label[state.lang === "en" ? 1 : 0] : (phase || "");
}
function renderLinkTestResults(rep) {
const tbody = $("lt-tbody");
const mob = $("lt-mobile");
const metaBar = $("lt-meta-bar");
const emptyEl = $("lt-empty");
const jobBar = $("lt-job-bar");
const bestCard = $("lt-best-card");
if (!tbody || !mob) return;
clearEl(tbody);
clearEl(mob);
const results = (rep && rep.results) || [];
if (results.length === 0) {
if (metaBar) metaBar.classList.add("hidden");
if (jobBar) {
const pending = !!rep?.job_id && !rep.done;
jobBar.classList.toggle("hidden", !pending);
if (pending) {
$("lt-job-phase").textContent = t("lt_running", "در حال تست...");
$("lt-job-count").textContent = "";
$("lt-job-mtu").classList.add("hidden");
$("lt-job-pct").textContent = "0%";
$("lt-job-fill").style.width = "0%";
$("lt-job-progress-wrap").setAttribute("aria-valuenow", "0");
}
}
if (bestCard) bestCard.classList.add("hidden");
if (emptyEl) emptyEl.classList.remove("hidden");
return;
}
if (emptyEl) emptyEl.classList.add("hidden");
if ($("lt-matrix-badge")) {
$("lt-matrix-badge").textContent = state.lang === "en"
? (results.length + " Protocols")
: (results.length + " پروتکل");
}
if (jobBar) {
const showBar = Boolean(rep.job_id || !rep.done || rep.phase);
jobBar.classList.toggle("hidden", !showBar);
if (showBar) {
const pct = Math.max(0, Math.min(100, Math.round(rep.progress_pct || 0)));
const modeLabel = rep.mode ? t("lt_mode_" + rep.mode, rep.mode) : (rep.preset || "");
if ($("lt-job-phase")) $("lt-job-phase").textContent = [modeLabel, linkTestPhaseLabel(rep.phase)].filter(Boolean).join(" · ");
if ($("lt-job-count")) {
const finished = rep.finished_count ?? (rep.done ? results.length : 0);
$("lt-job-count").textContent = state.lang === "en"
? finished + " of " + results.length + " finished"
: faDigits(finished) + " از " + faDigits(results.length) + " پایان یافته";
}
$("progress-arc").setAttribute("stroke-dasharray", pct + " 100");
if ($("lt-job-pct")) $("lt-job-pct").textContent = pct + "%";
const mtuBadge = $("lt-job-mtu");
if (mtuBadge) {
mtuBadge.classList.toggle("hidden", !(rep.path_mtu > 0));
mtuBadge.textContent = rep.path_mtu > 0 ? "MTU " + rep.path_mtu + " · MSS " + (rep.recommended_mss || "—") : "";
}
if ($("lt-job-fill")) $("lt-job-fill").style.width = pct + "%";
if ($("lt-job-progress-wrap")) $("lt-job-progress-wrap").setAttribute("aria-valuenow", String(pct));
}
}
if (metaBar) {
if (!rep.done) {
metaBar.classList.add("hidden");
} else if (rep.phase === "CANCELLED" || rep.phase === "TIMED_OUT") {
metaBar.classList.add("hidden");
} else {
metaBar.classList.remove("hidden");
const recBadge = $("lt-rec-badge");
const recNote = $("lt-rec-note");
if (rep.recommended) {
metaBar.classList.remove("is-bad");
if (recBadge) {
recBadge.className = "badge badge-ok";
recBadge.textContent = rep.recommended;
}
if (recNote) recNote.textContent = rep.recommended_note || "";
} else {
metaBar.classList.add("is-bad");
if (recBadge) {
recBadge.className = "badge badge-bad";
recBadge.textContent = state.lang === "en" ? "No Passing Protocol" : "مسیر سالم یافت نشد";
}
if (recNote) {
recNote.textContent = state.lang === "en"
? "Check Kharej Test Receiver and firewall/CAP_NET_RAW"
: "گیرنده تست را در سرور خارج روشن نگه دارید یا خطای هر ردیف را بررسی کنید";
}
}
}
}
for (const r of results) {
const stInfo = r.status === "CANCELLED"
? { cls: "badge-muted", label: linkTestPhaseLabel(rep.phase === "TIMED_OUT" ? "TIMED_OUT" : "CANCELLED") }
: stateBadgeInfo(r.status);
const isRec = Boolean(r.recommended);
const measuredBoth = r.upload && r.download
? r.upload.status === "PASS" && r.download.status === "PASS"
: r.upload_mbps > 0 && r.download_mbps > 0;
const canApply = rep.done && rep.phase === "COMPLETE" && measuredBoth;
const pct = Math.max(0, Math.min(100, Math.round(r.progress_pct || (rep.done ? 100 : 0))));
const echoTxt = r.echoes_total > 0 ? ((r.echoes_done || 0) + "/" + r.echoes_total) : "—";
const portTxt = (r.port || "—") + (r.port_proto ? ("/" + r.port_proto) : "");
const progFillCls = "lt-mini-fill" + (r.status === "PASS" ? " is-ok" : (r.status === "BLOCKED" ? " is-bad" : (r.status === "UNSTABLE" || r.status === "LOSSY" ? " is-warn" : "")));
const makeApplyBtn = function () {
const b = el("button", {
type: "button",
class: "btn btn-sm " + (isRec ? "btn-primary" : "") + " ctrl-need",
text: t("lt_apply_btn", "اعمال حامل")
});
b.disabled = !state.controlsEnabled || !canApply;
b.addEventListener("click", function () { applyLinktestCarrier(r.protocol, b); });
return b;
};
const protoCell = el("div", null,
el("div", { class: "head-actions" },
el("strong", { class: "mono ltr-val", text: r.protocol + (r.direction ? " · "+r.direction : "") }),
isRec ? el("span", { class: "badge badge-ok", text: t("lt_recommended", "پیشنهادی") }) : null
),
r.kind ? el("div", { class: "lt-row-note", text: r.kind }) : null
);
const statusNote = r.error ? String(r.error) : "";
const statusCell = el("div", null,
el("span", { class: "badge " + stInfo.cls, text: stInfo.label }),
statusNote ? el("div", { class: "lt-row-note", text: statusNote }) : null
);
const makeProgCell = function () {
return el("div", { class: "lt-proto-prog" },
el("div", { class: "lt-proto-prog-meta mono ltr-val" },
el("span", { text: echoTxt }),
el("span", { text: pct + "%" })
),
el("div", { class: "lt-row-note", text: linkTestPhaseLabel(r.phase) }),
el("div", { class: "lt-mini-track", role: "progressbar", "aria-label": r.protocol, "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": String(pct) },
el("div", { class: progFillCls, style: "width:" + pct + "%" })
)
);
};
function speedCell(direction, legacyMbps) {
if (!direction) return legacyMbps > 0 ? unitValEl(legacyMbps.toFixed(1), "Mbps") : el("span", { text: "—" });
const measured = direction.status === "PASS" || direction.status === "PARTIAL";
const target = Number(direction.target_bytes || 0);
const bytes = Number(direction.bytes || 0);
const progress = target ? Math.min(100, Math.floor(bytes * 100 / target)) : 0;
return el("div", { class: "lt-direction" },
el("span", { class: "lt-direction-label", text: linkTestPhaseLabel(direction.status) }),
measured ? unitValEl(Number(direction.mbps || 0).toFixed(1), "Mbps") : null,
direction.status === "RUNNING" && target ? el("progress", {
max: "100", value: String(progress), "aria-label": linkTestPhaseLabel("SPEED")
}) : null,
direction.error ? el("div", { class: "lt-row-note", text: direction.error }) : null);
}
tbody.appendChild(el("tr", { class: isRec ? "is-recommended" : "" },
el("td", null, protoCell),
el("td", null, el("span", { class: "badge badge-muted mono ltr-val", text: portTxt })),
el("td", null, statusCell),
el("td", null, makeProgCell()),
el("td", null, r.avg_rtt_ms > 0 ? unitValEl(r.avg_rtt_ms.toFixed(1), "ms") : el("span", { text: "—" })),
el("td", null, r.jitter_ms > 0 ? unitValEl(r.jitter_ms.toFixed(1), "ms") : el("span", { text: "—" })),
el("td", null, unitValEl(Number(r.loss_pct || 0).toFixed(1), "%")),
el("td", null, speedCell(r.upload, r.upload_mbps)),
el("td", null, speedCell(r.download, r.download_mbps)),
el("td", { class: "mono ltr-val", text: String(Math.round(r.score || 0)) }),
el("td", null, makeApplyBtn())
));
mob.appendChild(el("div", { class: "mobile-card" + (isRec ? " is-recommended" : "") },
el("div", { class: "mobile-card-head" },
el("div", { class: "head-actions" },
el("strong", { class: "mono ltr-val", text: r.protocol + (r.direction ? " · "+r.direction : "") }),
el("span", { class: "badge badge-muted mono ltr-val", text: portTxt }),
isRec ? el("span", { class: "badge badge-ok", text: t("lt_recommended", "پیشنهادی") }) : null
),
el("span", { class: "badge " + stInfo.cls, text: stInfo.label })
),
makeProgCell(),
statusNote ? el("div", { class: "lt-row-note", text: statusNote }) : null,
el("div", { class: "mobile-card-grid" },
el("div", null, el("div", { class: "mobile-card-lbl", text: "RTT / Loss" }), el("div", null, r.avg_rtt_ms > 0 ? unitValEl(r.avg_rtt_ms.toFixed(1), "ms") : "—", " · ", unitValEl(Number(r.loss_pct || 0).toFixed(1), "%"))),
el("div", null, el("div", { class: "mobile-card-lbl", text: linkTestPhaseLabel("UPLOAD") }), speedCell(r.upload, r.upload_mbps)),
el("div", null, el("div", { class: "mobile-card-lbl", text: linkTestPhaseLabel("DOWNLOAD") }), speedCell(r.download, r.download_mbps))
),
el("div", { class: "mobile-card-foot" },
el("span", { class: "mono ltr-val", text: "Score: " + Math.round(r.score || 0) }),
makeApplyBtn()
)
));
}
if (bestCard) {
const bs = rep.done ? rep.best_settings : null;
if (!bs) {
bestCard.classList.add("hidden");
} else {
bestCard.classList.remove("hidden");
const grid = $("lt-best-grid");
if (grid) {
clearEl(grid);
const kv = function (k, v) {
return el("div", { class: "lt-best-item" },
el("span", { class: "meta-k", text: k }),
el("strong", { class: "mono ltr-val", text: v })
);
};
const fa = state.lang !== "en";
const bestHead = bestCard.querySelector(".lt-best-head .sub-heading");
if (bestHead) bestHead.textContent = fa ? "بهترین تنظیمات پیشنهادی" : "BEST SETTINGS";
grid.append(
kv(fa ? "حامل پیشنهادی" : "Transport", bs.protocol + " (:" + bs.port + ")"),
kv(fa ? "دانلود میانگین / اوج" : "Download avg / peak", bs.sustained_down_mbps.toFixed(1) + " / " + bs.peak_down_mbps.toFixed(1) + " Mbps"),
kv(fa ? "آپلود میانگین / اوج" : "Upload avg / peak", bs.sustained_up_mbps.toFixed(1) + " / " + bs.peak_up_mbps.toFixed(1) + " Mbps"),
kv(fa ? "تأخیر میانگین / بیشینه" : "Latency avg / max", bs.avg_rtt_ms.toFixed(0) + " / " + bs.max_rtt_ms.toFixed(0) + " ms"),
kv("Path MTU", String(rep.path_mtu || "—")),
kv("TCP MSS Clamp", String(rep.recommended_mss || bs.suggested_mss_clamp || "—")),
kv(fa ? "پروفایل کارایی" : "Perf Profile", bs.perf_profile || "balanced"),
kv(fa ? "Keepalive / تپش" : "Keepalive / HB", bs.keepalive_sec + "s / " + bs.heartbeat_sec + "s")
);
}
const notesEl = $("lt-notes-list");
if (notesEl) {
clearEl(notesEl);
const notes = rep.notes || [];
notesEl.classList.toggle("hidden", notes.length === 0);
for (const n of notes) {
notesEl.appendChild(el("div", { class: "mono ltr-val", text: "• " + n }));
}
}
}
}
}
let speedTestInFlight = false;
async function runSpeedTest() {
if (speedTestInFlight) return;
speedTestInFlight = true;
const btn = $("btn-start-speedtest");
const statusLine = $("speedtest-status-line");
setButtonLoading(btn, "...");
async function runAdaptivePhase(kind, valElId) {
const minMs = 10000;
const maxMs = 22000;
const maxStreams = 12;
const ctrl = new AbortController();
const t0 = performance.now();
let totalBytes = 0;
let winBytes = 0;
let winAt = t0;
let peakMbps = 0;
let activeStreams = 4;
const steadySamples = [];
const workerPromises = [];
const ulSmall = kind === "up" ? new Uint8Array(250 * 1000) : null;
const ulMed = kind === "up" ? new Uint8Array(1000 * 1000) : null;
const ulBig = kind === "up" ? new Uint8Array(2000 * 1000) : null;
function pickUploadChunk() {
const ref = Math.max(peakMbps, steadySamples.length ? steadySamples[steadySamples.length - 1] : 0);
if (ref >= 120) return ulBig;
if (ref >= 25) return ulMed;
return ulSmall;
}
async function spawnWorker() {
while (!ctrl.signal.aborted && (performance.now() - t0) < maxMs) {
try {
if (kind === "down") {
const res = await fetch(apiURL("api/v1/speedtest/download?size=50000000"), {
cache: "no-store",
signal: ctrl.signal
});
if (!res.ok || !res.body) break;
const reader = res.body.getReader();
while (true) {
const chunk = await reader.read();
if (chunk.done) break;
totalBytes += chunk.value.length;
}
} else {
const bodyChunk = pickUploadChunk();
const res = await fetch(apiURL("api/v1/speedtest/upload"), {
method: "POST",
headers: { "Content-Type": "application/octet-stream" },
credentials: "same-origin",
body: bodyChunk,
signal: ctrl.signal
});
if (!res.ok) break;
const json = await res.json();
totalBytes += Number(json.bytes_received || bodyChunk.length);
}
} catch (e) {
if (ctrl.signal.aborted) break;
throw e;
}
}
}
for (let i = 0; i < activeStreams; i++) {
workerPromises.push(spawnWorker());
}
const timer = setInterval(function () {
const now = performance.now();
const elMs = now - t0;
const winSec = (now - winAt) / 1000;
let intervalMbps = 0;
if (winSec >= 0.45) {
intervalMbps = ((totalBytes - winBytes) * 8) / (winSec * 1e6);
winAt = now;
winBytes = totalBytes;
if (intervalMbps > peakMbps) peakMbps = intervalMbps;
if (elMs >= 1000) steadySamples.push(intervalMbps);
let desiredStreams = activeStreams;
if (elMs >= 4000 && Math.max(intervalMbps, peakMbps) >= 120) desiredStreams = Math.min(maxStreams, 12);
else if (elMs >= 2000 && Math.max(intervalMbps, peakMbps) >= 25) desiredStreams = Math.min(maxStreams, 8);
while (activeStreams < desiredStreams && !ctrl.signal.aborted) {
activeStreams++;
workerPromises.push(spawnWorker());
}
}
const displayMbps = steadySamples.length
? steadySamples[steadySamples.length - 1]
: (totalBytes * 8) / (Math.max(elMs / 1000, 0.1) * 1e6);
if ($(valElId) && (kind === "down" || totalBytes > 0)) {
clearEl($(valElId));
$(valElId).appendChild(unitValEl(displayMbps.toFixed(1), "Mbps"));
}
if (statusLine) {
const dirTag = kind === "down" ? "↓" : "↑";
statusLine.textContent = dirTag + " " + activeStreams + "x · " + (elMs / 1000).toFixed(1) + "s · Peak " + peakMbps.toFixed(1) + " Mbps";
}
if (elMs >= minMs && steadySamples.length >= 6) {
const tail = steadySamples.slice(-6);
const minW = Math.min.apply(null, tail);
const maxW = Math.max.apply(null, tail);
if (maxW > 0 && (maxW - minW) / maxW <= 0.14 && maxW <= peakMbps * 1.03) {
ctrl.abort();
return;
}
}
if (elMs >= maxMs) ctrl.abort();
}, 500);
await Promise.all(workerPromises);
clearInterval(timer);
const endElSec = Math.max((performance.now() - t0) / 1000, 0.1);
let sustainedMbps = (totalBytes * 8) / (endElSec * 1e6);
if (steadySamples.length >= 4) {
const sorted = steadySamples.slice().sort(function (a, b) { return a - b; });
const startIdx = Math.floor(sorted.length * 0.4);
const slice = sorted.slice(startIdx);
sustainedMbps = slice.reduce(function (a, b) { return a + b; }, 0) / slice.length;
}
peakMbps = Math.max(peakMbps, sustainedMbps);
if ($(valElId)) {
clearEl($(valElId));
$(valElId).appendChild(unitValEl(sustainedMbps.toFixed(1), "Mbps"));
}
return { avg: sustainedMbps, peak: peakMbps };
}
try {
const pingData = await apiGet("/api/v1/speedtest/ping");
if ($("speed-val-ping")) {
clearEl($("speed-val-ping"));
$("speed-val-ping").appendChild(unitValEl(Number(pingData.best_rtt_ms || 0).toFixed(1), "ms"));
}
const dlRes = await runAdaptivePhase("down", "speed-val-down");
const ulRes = await runAdaptivePhase("up", "speed-val-up");
if (statusLine) {
statusLine.textContent = "Peak ↓ " + dlRes.peak.toFixed(1) + " / ↑ " + ulRes.peak.toFixed(1) + " Mbps";
}
} catch (err) {
if (statusLine) statusLine.textContent = err.message;
} finally {
speedTestInFlight = false;
clearButtonLoading(btn);
}
}
function renderRouteSummary(st, active, best, drained) {
const fa = state.lang === "fa";
const primary = st.role === "primary";
$("local-role").textContent = primary ? (fa ? "ایران" : "Iran") : (fa ? "خارج" : "Remote");
$("peer-role").textContent = primary ? (fa ? "خارج" : "Remote") : (fa ? "ایران" : "Iran");
$("local-id").textContent = st.node_id ? "#" + st.node_id.slice(0, 8) : "—";
const backups = active.filter(p => best.path_id && p.info &&
p.info.remote_node_id === best.remote_node_id && p.info.path_id !== best.path_id &&
p.info.state === "UP" && !p.stale && !drained.has(p.info.path_id));
const backup = backups.find(p => p.resume_ready) || backups[0];
$("topology").classList.toggle("connected", !!best.path_id);
$("topology").classList.toggle("has-backup", !!backup);
const caption = $("backup-caption");
caption.textContent = best.path_id ? (fa ? "بدون مسیر دوم سالم" : "No healthy alternate") : "—";
if (backup) {
caption.replaceChildren(el("bdi", {class: "mono", text: backup.info.carrier}),
backup.resume_ready ? (fa ? " · آمادهٔ بازیابی" : " · Resume ready") : (fa ? " · متصل" : " · Connected"));
}
const sample = state.samples.at(-1);
for (const key of ["rx", "tx"]) {
const value = st.daemon_running ? sample?.[key] : null;
$(key + "-rate").replaceChildren(unitValEl(rateText(value), "Mbps"));
}
const box = $("recent-events");
const labels = fa ? {
path_up: "اتصال مسیر", path_down: "قطع مسیر", path_health: "تغییر سلامت مسیر",
route_switch: "تغییر مسیر", mapping_added: "افزودن پورت", mapping_removed: "حذف پورت"
} : {};
const events = (state.events?.events || []).slice(-3).reverse();
box.replaceChildren();
if (!events.length) box.textContent = fa ? "هنوز رویدادی ثبت نشده است." : "No events yet.";
for (const event of events) {
const title = labels[event.type] || String(event.type || "event").replaceAll("_", " ");
const tone = event.type === "path_up" ? "rx" :
event.type === "path_down" || event.severity === "warn" ? "event-warning" : "tx";
const detail = [event.carrier, event.state, event.reason || event.message].filter(Boolean).join(" · ");
box.appendChild(el("div", { class: "recent-row" },
el("span", { class: "event-icon " + tone, text: event.type === "route_switch" ? "⇄" : "●" }),
el("div", {}, el("strong", { text: title }), el("bdi", { text: detail, title: detail })),
el("time", { class: "mono ltr-val", text: fmtClockShort(event.timestamp) })));
}
}
function bindOverviewTools() {
$("chart-window").addEventListener("change", renderChart);
$("open-actions").addEventListener("click", function () {
const actions = $("node-actions");
actions.open = true;
actions.querySelector("summary").focus();
actions.scrollIntoView({block:"center"});
});
$("all-events").addEventListener("click", function () {
setTab("manage");
setManageSubtab("doctor");
$("events-stream").scrollIntoView({block:"center"});
});
document.addEventListener("keydown", function (event) {
const dialog = $("dialog-backdrop");
if (event.key !== "Tab" || dialog.classList.contains("hidden")) return;
const controls = Array.from(dialog.querySelectorAll("button,input,select,textarea,a[href],[tabindex]"))
.filter(node => node.tabIndex >= 0 && !node.disabled && node.getClientRects().length);
const first = controls[0], last = controls.at(-1);
if (first && document.activeElement === (event.shiftKey ? first : last)) {
event.preventDefault();
(event.shiftKey ? last : first).focus();
}
});
}
function managedText(en, fa) { return state.lang === "en" ? en : fa; }
function profileQuota(row) {
const limit=Number(row.quota_gb||0), used=Number(row.used_bytes||0)/1e9;
const pct=limit?Math.min(100,100*used/limit):0;
const reached=limit>0&&(row.limit_reached||pct>=100);
const title=reached?managedText("Limit reached","سقف مصرف پر شد"):managedText("Traffic","ترافیک");
const value=used.toLocaleString("en",{maximumFractionDigits:3})+" / "+(limit?limit+" GB":"∞ GB");
const box=el("div",{class:"rd-quota",dir:"ltr"});
box.append(el("span",null,el("bdi",{text:title})," · ",el("bdi",{dir:"ltr",text:value})));
if(limit){
const bar=el("progress",{max:"100",value:String(pct),"aria-label":title+" "+value});
bar.dataset.level=pct>=90?"red":pct>=70?"amber":"normal";
box.append(bar);
}
return box;
}
function managedButton(id, name, handler, primary) {
const b = el("button",{id,type:"button",class:"btn"+(primary?" btn-primary":""),text:name});
b.addEventListener("click",handler);
return b;
}
function profileLink(id,p){
const raw=JSON.stringify({v:1,from:id,to:p.Peer,profile:p});
const bytes=new TextEncoder().encode(raw);
if(bytes.length>96000)throw Error("Profile too large");
return "raahdaro://"+btoa(Array.from(bytes,b=>String.fromCharCode(b)).join("")).replaceAll("+","-").replaceAll("/","_").replace(/=+$/,"");
}
function peerProfile(raw,view){
if(!/^raahdaro:\/\/[\w-]{8,128000}$/.test(raw))throw Error("Invalid setup link");
const buffer=Uint8Array.from(atob(raw.slice("raahdaro://".length).replaceAll("-","+").replaceAll("_","/")),c=>c.charCodeAt(0));
const {v,from,to,profile:p}=JSON.parse(new TextDecoder("utf-8",{fatal:true}).decode(buffer));
if(v!==1||to!==view.id||!(view.peers||[]).includes(from)||p.Peer!==to||!["direct","reverse"].includes(p.Direction)||!Array.isArray(p.Mappings||[])||p.Mappings?.length>256)throw Error(managedText("Check paired nodes and link","لینک و شناسهٔ دو گره را بررسی کنید"));
return {...p,Peer:from,Direction:p.Direction==="direct"?"reverse":"direct",Enabled:false};
}
async function switchLocal(row,b){
openConfirmModal({
title: managedText("Toggle tunnel", "تغییر وضعیت تونل"),
message: managedText("Toggle tunnel? Open sessions may disconnect.", "وضعیت تونل تغییر کند؟ احتمال قطع اتصال‌های باز وجود دارد.") + " " + row.name,
confirmLabel: managedText("Confirm", "تأیید"),
btnClass: "btn-primary",
trigger: b,
onConfirm: async function () {
b.disabled=true;
try{
const req=q=>apiPost("/api/v1/managed",q);
const v=await req({action:"list",node:""});
const p=v.profiles.find(p=>p.Name===row.name&&p.Peer===row.peer_id);
if(!p||!v.writable||(p.Enabled===false)!==(row.state==="OFF"))throw Error(managedText("State changed. Refresh.","وضعیت تغییر کرده است. تازه‌سازی کنید."));
await req({action:"save",node:"",original:p.Name,revision:v.revision,profile:{...p,Enabled:p.Enabled===false}});
toast(managedText("Tunnel updated", "وضعیت تونل به‌روز شد"), "ok");
}catch(e){toast(e.message||String(e),"bad");}
finally{b.disabled=false;}
}
});
}
function initManaged() {
const box = $("managed-box");
if (!box) return;
box.hidden = !state.controlsEnabled;
if (box.hidden) { clearEl(box); delete box.dataset.lang; return; }
if (box.dataset.lang === state.lang) return;
clearEl(box);
box.dataset.lang = state.lang;
const txt = managedText;
const header = el("div",{class:"mg-toolbar"});
const action = managedButton("mg-open",txt("Manage nodes","مدیریت گره‌ها"),()=>load(""));
const label = el("strong",{text:txt("Tunnel management","مدیریت تونل‌ها")});
header.append(label,action);
const body = el("div",{class:"mg-list"});
const reports = el("div",{class:"mg-report","aria-live":"polite"});
const note = el("div",{role:"status",class:"mg-note"});
box.append(header,note,body,reports);
let nodes=[], epoch=0, localID="", selected="", running=false;
const request = data=>apiPost("/api/v1/managed",data);
const fail = e=>{note.textContent=e.message||String(e);};
async function load(node) {
const seq=++epoch;
if(node!==selected&&!running)clearEl(reports);
selected=node;
clearEl(body);
note.textContent=txt("Reading node…","در حال دریافت اطلاعات گره…");
try {
const view=await request({action:"list",node});
if (seq!==epoch || !body.isConnected) return;
if (!node) {nodes=view.nodes||[]; localID=view.id;}
draw(view,node);
note.textContent="";
} catch(e){if(seq===epoch)fail(e);}
}
function draw(view,node) {
clearEl(header); clearEl(body);
const select=el("select",{id:"mg-node",class:"input","aria-label":txt("Selected node","گره انتخاب‌شده")});
select.add(new Option(txt("Local","محلی")+" · "+localID,""));
nodes.forEach(n=>select.add(new Option(txt("Remote","سمت مقابل")+" · "+n,n)));
select.value=node;
select.onchange=()=>load(select.value);
header.append(select,managedButton("mg-refresh",txt("Refresh","تازه‌سازی"),()=>load(select.value)));
if(view.writable) header.append(managedButton("mg-new",txt("New tunnel","ساخت تونل"),ev=>editor(view,node,null,ev.currentTarget),true));
if(view.writable)header.append(managedButton("mg-import",txt("Import rd:// link","ورود لینک rd://"),ev=>{
const ta=el("textarea",{class:"input mono ltr-val",rows:"3",placeholder:"rd://...  (or raahdaro://...)",autocomplete:"off",spellcheck:"false"});
const errBox=el("div",{class:"inline-error hidden",role:"alert"});
const body=el("div",{class:"stack-gap"},
el("small",{text:txt("Paste a trusted rd:// profile link or legacy raahdaro:// link. Review ports before saving.","لینک معتبر rd:// یا raahdaro:// را وارد کنید. پیش از ذخیره پورت‌ها را بررسی کنید.")}),
ta,errBox);
const applyBtn=managedButton("mg-import-apply",txt("Import","ورود و بررسی"),async()=>{
const raw=ta.value.trim();
if(!raw)return;
errBox.classList.add("hidden");
if(raw.startsWith("rd://") && !node){
applyBtn.disabled=true;
try{
const next=await apiPost("/api/v1/tunnels/link/apply",{link:raw});
closeModal();
++epoch;draw(next,node);
toast(txt("Profile imported from rd:// link","پروفایل از لینک rd:// وارد شد"),"ok");
}catch(e){errBox.textContent=e.message||String(e);errBox.classList.remove("hidden");}
finally{applyBtn.disabled=false;}
}else{
try{
const parsed=peerProfile(raw,view);
closeModal();
editor(view,node,null,ev.currentTarget,parsed);
}catch(e){errBox.textContent=e.message||String(e);errBox.classList.remove("hidden");}
}
},true);
openModal(txt("Import setup link","ورود لینک راه‌اندازی"),body,[managedButton(null,txt("Cancel","انصراف"),closeModal),applyBtn],ev.currentTarget);
}));
if(node){
const btn=managedButton("mg-test",txt("Test both directions","تست خودکار دوطرفه"),()=>startTest(node));
btn.disabled=running||!view.can_test;
if(!view.can_test)btn.title=txt("Enable test permission and ports on both nodes","مجوز و پورت تست باید روی هر دو گره تنظیم شود");
header.append(managedButton("mg-history",txt("24h history","تاریخچهٔ ۲۴ ساعته"),async()=>{
try{
const {job}=await request({action:"history",node});
if(selected!==node||running)return;
reports.textContent=txt("Last 24h","۲۴ ساعت اخیر")+" · "+node+" · "+(job.best||"—");
for(const r of job.rows||[])reports.append(el("div",{dir:"ltr",text:fmtDateTime(r.at)+" · "+r.direction+" · "+r.protocol+" · "+(r.passed?"↑ "+r.up+" ↓ "+r.down+" Mbps":"—")+" · RTT "+r.rtt+" ms · "+r.loss+"%"}));
}catch(e){fail(e);}
}),btn);
}
body.append(el("small",{text:txt("Selected node","گره مقصد")+" · "+view.id+(view.writable?"":txt(" · read only"," · فقط خواندنی"))}));
if(!(view.profiles||[]).length)body.append(el("div",{text:txt("No profiles on this node.","این گره هنوز تونلی ندارد.")}));
for(const p of view.profiles||[]){
const live=(view.status||[]).find(v=>v.name===p.Name);
const line=el("div",{class:"mg-row"});
const modeTag=p.Mode==="l3"?"L3 TUN":"L4";
const meta=[p.Direction,modeTag,p.WireProfile||null,p.Endpoint].filter(Boolean).join(" · ");
line.append(el("div",null,el("strong",{text:p.Name}),el("small",{dir:"ltr",class:"mg-endpoint mono",text:meta})),
el("span",{class:"badge "+(live&&live.state==="UP"?"badge-ok":live&&live.state==="LIMIT_REACHED"?"badge-bad":"badge-muted"),text:live?live.state:"—"}));
line.firstChild.append(profileQuota({...live,quota_gb:p.QuotaGB||0}));
if(!node){
line.append(managedButton(null,txt("rd://","لینک rd://"),async ev=>{
try{
const res=await apiGet("/api/v1/tunnels/link?name="+encodeURIComponent(p.Name));
const ta=el("textarea",{class:"input mono ltr-val",rows:"3",readonly:""});
ta.readOnly=true; ta.value=(res&&res.link)||"";
const copyBtn=managedButton(null,txt("Copy link","کپی لینک"),()=>copyToClipboard(ta.value,copyBtn,txt("Copied","کپی شد")),true);
openModal(txt("Setup link (rd://)","لینک راه‌اندازی (rd://)")+" · "+p.Name,el("div",{class:"stack-gap"},ta),
[managedButton(null,txt("Close","بستن"),closeModal),copyBtn],ev.currentTarget);
}catch(e){toast(e.message||String(e),"bad");}
}));
}
if(view.writable){
line.append(managedButton(null,txt("Edit","ویرایش"),ev=>editor(view,node,p,ev.currentTarget)),
managedButton(null,p.Enabled===false?txt("Start","روشن"):txt("Stop","خاموش"),ev=>{
const b=ev.currentTarget;
openConfirmModal({
title:p.Name,
message:(p.Enabled===false?txt("Start tunnel?","تونل روشن شود؟"):txt("Stop and disconnect sessions?","تونل خاموش شود؟ اتصال‌های این تونل قطع می‌شوند."))+" "+p.Name,
confirmLabel:p.Enabled===false?txt("Start","روشن"):txt("Stop","خاموش"),
btnClass:p.Enabled===false?"btn-primary":"btn-danger",
trigger:b,
onConfirm:()=>{
b.disabled=true;
save(view,node,p.Name,{...p,Enabled:p.Enabled===false}).catch(fail).finally(()=>{b.disabled=false;});
}
});
}));
}
body.append(line);
}
}
async function save(view,node,original,profile){
const next=await request({action:"save",node,revision:view.revision,original,profile});
if(selected===node && body.isConnected){
++epoch;draw(next,node);
note.textContent=txt("Saved. Refresh after 5 seconds to check live state.","ذخیره شد. برای بررسی وضعیت اجرا، ۵ ثانیه بعد تازه‌سازی کنید.");
const seq=epoch;
setTimeout(()=>{if(body.isConnected&&seq===epoch)load(node);},5500);
}
}
async function startTest(node){
if(running||!confirm(txt("Run a temporary test from both ends?","تست موقت از هر دو سمت شروع شود؟")+" "+node))return;
running=true;
if($("mg-test"))$("mg-test").disabled=true;
try{
let response=await request({action:"test",node});
while(reports.isConnected){
const j=response.job;
if(!j||j.node!==node)throw Error(txt("Job unavailable","نتیجهٔ تست در دسترس نیست"));
if(j.error)throw Error(j.error);
reports.textContent=node+" · "+j.phase+" · "+j.percent+"%";
if(j.done){
reports.append(el("strong",{text:txt("Best measured","بهترین نتیجه")+" · "+(j.best||"—")}));
for(const r of j.rows||[])reports.append(el("div",{dir:"ltr",text:fmtDateTime(r.at)+" · "+r.direction+" · "+r.protocol+" · "+(r.passed ? "↑ "+r.up+" ↓ "+r.down+" Mbps":"—")}));
break;
}
await new Promise(resolve=>setTimeout(resolve,1200));
if(!reports.isConnected)return;
response=await request({action:"job"});
}
}catch(e){reports.textContent=e.message||String(e);}
finally{running=false;if($("mg-test"))$("mg-test").disabled=false;}
}
function editor(view,node,prior,trigger,imported){
const p=prior||imported||{Direction:"direct",Peer:(view.peers||[])[0],Enabled:false};
const fine=p.Fine||{};
const form=el("form",{id:"mg-form",class:"mg-form"});
const msg=el("div",{role:"alert",class:"mg-error"});
const fields={};
function field(root,key,title,v,options,required=false){
const attrs={class:"input",id:"mg-"+key,dir:key==="Name"?"auto":"ltr"};
const n=el(options?"select":"input",attrs);
if(options) for(const value of options)n.add(new Option(value,value));
n.required=required;
if(v!=null)n.value=v;
if(!required&&!options){n.type="number";n.min="0";n.step=["QuotaGB","MaxMbps"].includes(key)?"any":"1";}
root.append(el("label",null,el("span",{text:title}),n));
fields[key]=n;
return n;
}
form.append(el("bdi",{class:"mg-full",text:txt("Destination","گره مقصد")+" · "+view.id}));
field(form,"Name",txt("Name","نام تونل"),p.Name,null,true);
field(form,"Peer",txt("Paired peer","همتای جفت‌شده"),p.Peer,view.peers||[],true);
field(form,"Direction",txt("Direction","جهت"),p.Direction,["direct","reverse"]);
field(form,"Mode",txt("Tunnel mode","حالت تونل"),p.Mode||"l4",["l4","l3"]);
field(form,"Endpoint",txt("Endpoint","نشانی اتصال"),p.Endpoint,null,true).placeholder="tcp-tls://IP:port";
field(form,"Preset",txt("Preset","پروفایل عملکرد"),p.Preset||"balance",["balance","turbo","aggressive","throughput"]);
field(form,"WireProfile",txt("Wire profile","پروفایل بسته‌بندی"),p.WireProfile||"",["","udp","fake-tcp"]);
field(form,"MTU","MTU (0 = auto)",p.MTU||0);
field(form,"BrutalMbps","Brutal Mbps",p.BrutalMbps||0);
field(form,"FECGroup","FEC Group",p.FECGroup||0);
field(form,"TunName","TUN Name (L3)",p.TunName||"").type="text";
field(form,"TunCIDR","TUN CIDR (L3)",p.TunCIDR||"").type="text";
field(form,"PeerCIDR","Peer CIDR (L3)",p.PeerCIDR||"").type="text";
field(form,"MaxConns",txt("Connection cap","سقف اتصال"),p.MaxConns||0);
field(form,"QuotaGB",txt("Traffic quota · GB (0 = unlimited)","سهمیهٔ گیگابایت (۰ نامحدود)"),p.QuotaGB||0);
field(form,"MaxMbps",txt("Speed cap · Mbps","سقف سرعت · Mbps"),p.MaxMbps||0);
field(form,"MSS","TCP MSS",p.MSS||0);
const flags=el("div",{class:"mg-full mg-flags"});
for(const [key,title] of [["Enabled",txt("Enabled","فعال")],["CarryUDP",txt("Include UDP","انتقال UDP")]]){
const check=el("input",{type:"checkbox",id:"mg-"+key});
check.checked=key==="Enabled"?p.Enabled!==false:!!p.CarryUDP;
fields[key]=check;flags.append(el("label",null,check,title));
}
form.append(flags);
const advanced=el("details",{class:"mg-full"},el("summary",{text:txt("Fine tune","تنظیمات پیشرفته")}));
const extra=el("div",{class:"mg-form"});
field(extra,"Pool","Pool",fine.Pool||0);
field(extra,"Buffers",txt("Buffers","بافر"),fine.Buffers||"",["","balanced","high-throughput","low-latency"]);
field(extra,"FEC","FEC",fine.FEC||0);
field(extra,"Brutal","Brutal Mbps",fine.Brutal||0);
advanced.append(extra);form.append(advanced);
const mappings=el("div",{class:"mg-full"});
const entries=[];
function mapping(m){
const row=el("div",{class:"mg-mapping"});
const n=entries.length;
const a=field(row,"Listen"+n,txt("Listen","ورودی"),m.Listen,null,true);
const b=field(row,"Target"+n,txt("Target","مقصد"),m.Target,null,true);
const c=field(row,"Proxy"+n,"PROXY",m.Proxy||"off",["off","v1","v2"]);
row.append(managedButton(null,txt("Remove","حذف"),()=>row.remove()));
entries.push({row,a,b,c});mappings.append(row);
}
form.append(mappings,managedButton("mg-add",txt("Add mapping","افزودن نگاشت"),()=>mapping({})));
for(const m of p.Mappings||[])mapping(m);
form.append(msg);
const submit=managedButton("mg-save",txt("Save on selected node","ذخیره روی گره مقصد"),()=>form.requestSubmit(),true);
function collect(){
const value=k=>fields[k].value.trim();
const n=k=>Number(value(k));
const profile={...p,Name:value("Name"),Peer:value("Peer"),Endpoint:value("Endpoint"),Direction:value("Direction"),Mode:value("Mode"),WireProfile:value("WireProfile"),MTU:n("MTU"),BrutalMbps:n("BrutalMbps"),FECGroup:n("FECGroup"),TunName:value("TunName"),TunCIDR:value("TunCIDR"),PeerCIDR:value("PeerCIDR"),Preset:value("Preset"),Enabled:fields.Enabled.checked,CarryUDP:fields.CarryUDP.checked,MaxConns:n("MaxConns"),QuotaGB:n("QuotaGB"),MaxMbps:n("MaxMbps"),MSS:n("MSS"),
Fine:{Pool:n("Pool"),Buffers:value("Buffers"),FEC:n("FEC"),Brutal:n("Brutal")},
Mappings:entries.filter(v=>v.row.isConnected).map(v=>({Listen:v.a.value.trim(),Target:v.b.value.trim(),Proxy:v.c.value}))};
return profile;
}
let step=0;
const stages=[txt("Role","نقش"),txt("Direction","جهت"),txt("Protocol","پروتکل"),txt("Ports","پورت‌ها"),txt("Preset","پروفایل"),txt("Summary","خلاصه")];
const wizard=!prior&&!imported;
const bar=el("div",{class:"mg-full rd-steps"});
const summary=el("section",{class:"mg-full rd-summary"});
const extras=el("div",{class:"mg-full rd-templates"});
const role=field(form,"Role",txt("Role of selected node","نقش گره انتخاب‌شده"),"Dialer",["Dialer","Listener"]);
role.options[0].text=txt("Dialer","شروع‌کننده اتصال");role.options[1].text=txt("Listener","پذیرنده اتصال");
const proto=field(form,"Protocol",txt("Protocol","پروتکل"),"tcp-tls",["tcp-tls","wss-tls","quic","h2-tls","split-http","udp-obfs","wg-udp","asymmetric-quic","dnstt","icmp"]);
role.onchange=()=>fields.Direction.value=role.value==="Listener"?"reverse":"direct";
fields.Direction.onchange=()=>role.value=fields.Direction.value==="direct"?"Dialer":"Listener";
proto.onchange=()=>fields.Endpoint.value=proto.value+"://"+fields.Endpoint.value.replace(/^[\w-]+:\/\//,"");
fields.Endpoint.onchange=()=>{
if(!wizard)return;
const v=fields.Endpoint.value.trim();
if(!v.includes("://")){proto.onchange();return;}
const scheme=v.split("://")[0];
if([...proto.options].some(o=>o.value===scheme))proto.value=scheme;
};
const hint=el("small",{class:"mg-full",role:"status"});
let dnsRow;
for(const [title,scheme,preset,reverse,udp,dns] of [
[txt("CDN Download","دانلود CDN"),"wss-tls","throughput",false,false],
[txt("Low-Ping Gaming","بازی کم‌تأخیر"),"quic","turbo",false,true],
[txt("Strict-Network Reverse","معکوس در شبکه محدود"),"tcp-tls","balance",true,false],
[txt("Emergency DNS","DNS اضطراری"),"tcp-tls","balance",false,true,true]]){
const b=managedButton(null,title,()=>{
if(dnsRow){dnsRow.remove();dnsRow=null;}
if(dns){
mapping({Listen:"127.0.0.1:1053",Target:"127.0.0.1:53",Proxy:"off"});
dnsRow=entries.at(-1).row;
}
proto.value=scheme;proto.onchange();fields.Preset.value=preset;fields.Direction.value=reverse?"reverse":"direct";fields.Direction.onchange();fields.CarryUDP.checked=udp;
for(const t of extras.children)t.setAttribute("aria-pressed",String(t===b));
hint.textContent=dns?txt("DNS over the selected tunnel. Check the peer resolver on port 53.","انتقال درخواست DNS داخل تونل انتخابی. پورت ۵۳ حل‌کنندهٔ مقابل را بررسی کنید."):title+" · "+scheme+" · "+preset;
});
extras.append(b);
}
extras.append(el("small",{text:txt("Emergency DNS forwarding · DNSTT and ICMP Echo are opt-in emergency carriers","انتقال DNS اضطراری · حامل‌های DNSTT و ICMP Echo به صورت اختیاری در دسترس هستند")}));
form.prepend(bar);form.append(extras,hint,summary);
const group=(...names)=>names.map(n=>fields[n].closest("label"));
const parts=[[...group("Name","Peer","Role","Mode"),extras,hint],group("Direction"),group("Protocol","WireProfile"),[...group("Endpoint","TunName","TunCIDR","PeerCIDR"),mappings,form.querySelector("#mg-add")],[...group("Preset","MaxConns","MaxMbps","QuotaGB","MSS","MTU","BrutalMbps","FECGroup"),advanced,flags],[summary]];
const prev=managedButton("mg-prev",txt("Back","قبلی"),()=>show(step-1));
const next=managedButton("mg-next",txt("Next","بعدی"),()=>form.requestSubmit(),true);
function review(){
const q=collect(); clearEl(summary);
const link=el("textarea",{readonly:"",dir:"ltr","aria-label":"Setup link"});
link.readOnly=true;
const refresh=()=>link.value=profileLink(view.id,collect());
refresh();
summary.append(el("strong",{text:q.Name+" · "+q.Direction+" · "+q.Preset}),
el("bdi",{text:q.Endpoint+" · "+(q.Enabled?"ON":"OFF")}),
profileQuota({quota_gb:q.QuotaGB}),el("small",{text:txt("Peer","همتا")+" · "+q.Peer}),
...q.Mappings.map(m=>el("bdi",{dir:"ltr",text:m.Listen+" → "+m.Target+" · "+m.Proxy})),
el("small",{text:txt("Private configuration. Peer imports disabled with opposite direction. Verify bind addresses and ports.","تنظیمات خصوصی است. سمت مقابل با جهت مکمل و حالت خاموش وارد می‌شود. نشانی و پورت‌ها را بررسی کنید.")}),
link,managedButton("mg-copy",txt("Copy setup link","کپی لینک راه‌اندازی"),async ev=>{
const b=ev.currentTarget;refresh();
try{await navigator.clipboard.writeText(link.value);b.textContent=txt("Copied","کپی شد");}catch{link.focus();link.select();}
}));
}
function show(i){
step=i;prev.hidden=!wizard||i===0;next.hidden=!wizard||i===5;submit.hidden=wizard&&i<5;submit.disabled=submit.hidden;
bar.hidden=!wizard;
if(wizard){
bar.textContent=stages[i]+"  ·  "+(i+1)+txt(" of 6"," از ۶");
for(const [j,part] of parts.entries())for(const f of part)f.hidden=j!==i;
if(i===3&&!fields.Endpoint.value)proto.onchange();
if(i===5)review();
}else{
for(const f of [...group("Role","Protocol"),extras,hint])f.hidden=true;
review();
}
}
if(imported)msg.textContent=txt("Review all imported addresses. Nothing saved yet.","همهٔ نشانی‌های واردشده را بررسی کنید. هنوز ذخیره نشده است.");
if(!wizard){form.addEventListener("input",()=>review());form.addEventListener("click",e=>{if(e.target.closest("button")&&!e.target.closest(".rd-summary"))review();});}
show(0);
form.noValidate=true;
form.onsubmit=async ev=>{
ev.preventDefault();
for(const f of form.querySelectorAll("select,input")){
if(f.closest("[hidden]"))continue;
if(!f.checkValidity()){if(advanced.contains(f))advanced.open=true;f.reportValidity();return;}
}
if(wizard&&step===3&&!/^[\w-]+:\/\/(\[[^\]]+\]|[^:/\s]+):\d{1,5}(\/.*)?$/.test(fields.Endpoint.value)){msg.textContent=txt("Enter host and port","نشانی و پورت را وارد کنید");return;}
msg.textContent="";
if(wizard&&step<5){show(step+1);return;}
if(submit.disabled)return;
const profile=collect();
if(prior){
const keys=[["Name","Name"],["Direction","Direction"],["Endpoint","Endpoint"],["Mode","Mode"],["WireProfile","WireProfile"],["Preset","Preset"],["QuotaGB","Quota (GB)"],["MaxMbps","Max Mbps"],["MaxConns","Max Conns"],["MSS","TCP MSS"],["MTU","MTU"],["TunName","TUN Name"],["TunCIDR","TUN CIDR"],["PeerCIDR","Peer CIDR"],["CarryUDP","Carry UDP"],["Enabled","Enabled"]];
const diffs=keys.filter(([k])=>String(prior[k]??"")!==String(profile[k]??""));
const body=el("div",{class:"rd-diff-wrap"});
const tbl=el("table",{class:"rd-diff-tbl"});
tbl.append(el("thead",null,el("tr",null,el("th",{text:txt("Field","فیلد")}),el("th",{text:txt("Before","قبل")}),el("th",{text:txt("After","بعد")}))));
const tb=el("tbody");
if(diffs.length===0){tb.append(el("tr",null,el("td",{colspan:"3",text:txt("No field changes detected.","تغییری در فیلدها یافت نشد.")})));}
else{for(const [k,label] of diffs){tb.append(el("tr",null,el("td",{text:label}),el("td",{class:"mono ltr-val",text:String(prior[k]??"—")}),el("td",{class:"mono ltr-val rd-diff-new",text:String(profile[k]??"—")})));}}
tbl.append(tb);
body.append(el("p",{text:txt("Review changes before applying to the live tunnel.","قبل از اعمال روی تونل فعال، تغییرات را بررسی کنید.")}),tbl);
const confirmBtn=managedButton("mg-diff-confirm",txt("Confirm & Apply","تأیید و اعمال"),async()=>{
confirmBtn.disabled=true;
try{await save(view,node,prior.Name,profile);closeModal();}
catch(e){confirmBtn.disabled=false;toast(e.message||String(e),"bad");}
},true);
openModal(txt("Review Changes","بررسی تغییرات"),body,[managedButton(null,txt("Back","بازگشت"),closeModal),confirmBtn],submit,{wide:true});
return;
}
submit.disabled=true;
try{await save(view,node,"",profile);if(form.isConnected)closeModal();}
catch(e){msg.textContent=e.message||String(e);msg.scrollIntoView({block:"nearest"});}
finally{submit.disabled=false;}
};
openModal(prior?txt("Edit tunnel","ویرایش تونل"):txt("New tunnel","ساخت تونل"),form,[managedButton(null,txt("Cancel","انصراف"),closeModal),prev,next,submit],trigger,{wide:true});
if(imported&&imported._winner){
if(imported._winner.protocol)proto.value=imported._winner.protocol;
if(imported._winner.direction)fields.Direction.value=imported._winner.direction;
if(imported._winner.preset)fields.Preset.value=imported._winner.preset;
if(imported._winner.tcp_mss_clamp)fields.MSS.value=String(imported._winner.tcp_mss_clamp);
}
}
window.rdOpenWinnerTunnel=function(winner){
const pref={Name:"winner-"+(winner.protocol||"tcp"),Direction:winner.direction||"reverse",Endpoint:(winner.protocol||"tcp-tls")+"://0.0.0.0:19443",Preset:winner.preset||"balance",MSS:winner.tcp_mss_clamp||0,Enabled:true,CarryUDP:true,_winner:winner};
const target=selected||localID||"";
const v={id:target,profiles:[],revision:""};
openEditor(v,target,null,null,pref);
};
}
const pendingProtocols = new Set();
let protocolRevision = 0;
async function saveProtocol(payload) {
const name = payload.name;
if (!state.controlsEnabled || pendingProtocols.has(name)) return;
pendingProtocols.add(name);
renderTunnels();
try {
const reply = await apiPost("/api/v1/transports/update", payload);
const changed = reply?.transports?.find(e => e.spec.name === name);
if (!changed) throw new Error(state.lang === "en" ? "Missing protocol status" : "وضعیت پروتکل دریافت نشد");
protocolRevision++;
state.transports.transports = state.transports.transports.map(e => e.spec.name === name ? changed : e);
toast(state.lang === "en" ? "Protocol saved" : "وضعیت پروتکل ذخیره شد", "ok");
} catch (err) {
toast(err.message, "bad");
} finally {
pendingProtocols.delete(name);
renderTunnels();
}
}
const profileTimings=new Map();
function renderProfileMonitor(rows) {
const banner = $("profile-recommendations");
if (banner) {
clearEl(banner);
for (const row of rows.filter(p=>p.best)) {
const paired = new Set((row.history || []).map(h=>h.direction)).size===2;
const heading = state.lang==="en" ? (paired ? "Recommended" : "Only direction measured") : (paired ? "پیشنهاد بر اساس دو جهت" : "فقط یک جهت اندازه‌گیری شده");
banner.appendChild(el("div",{class:"lt-meta-bar"},el("span",{text:heading+" · "+row.name}),el("bdi",{class:"badge badge-ok",text:row.best})));
}
banner.hidden = !banner.children.length;
}
const box = $("profile-monitor");
if (!box) return;
const open = new Set(Array.from(box.querySelectorAll("details[open]"), d => d.dataset.name));
const focused = box.contains(document.activeElement) && document.activeElement.closest("details");
clearEl(box);
box.hidden = !rows.length;
if (box.hidden) return;
const fa = state.lang !== "en";
const label = (en, persian) => fa ? persian : en;
const states = {LIMIT_REACHED:"سقف مصرف پر شد", UP:"متصل", WAITING:"در انتظار", RECOVERING:"بازیابی", DEGRADED:"افت کیفیت", ONE_WAY:"قطع یک‌طرفه", STALLED:"توقف انتقال", ERROR:"خطا", OFF:"خاموش", DOWN:"قطع"};
const short=id=>id?String(id).slice(0,10):"—";
const peers=[...new Set(rows.map(r=>r.peer_id).filter(Boolean))];
const active=rows.filter(r=>r.paths>0&&["UP","DEGRADED"].includes(r.state)&&!(Date.now()-Date.parse(r.observed)>20000));
const lat=active.filter(r=>r.rtt>0);
const speed=active.reduce((a,r)=>a+(r.up||0)+(r.down||0),0);
const side=(title,id)=>el("div",null,el("small",{text:title}),el("bdi",{text:id}));
box.append(el("div",{class:"rd-route"},
side(label("Local","محلی"),short(state.status?.node_id)),
el("div",null,el("bdi",{dir:"ltr",text:"⇄  "+(lat.length?Math.round(lat.reduce((n,r)=>n+r.rtt,0)/lat.length)+" ms":"—")+" · "+(active.length?speed.toFixed(1)+" Mbps":"—")+"  ⇄"}),
el("small",{text:label("Active tunnels","تونل فعال")+" · "+active.length+" / "+rows.length})),
side(label("Remote","مقابل"),peers.length>1?peers.length+label(" nodes"," گره"):short(peers[0]))));
const title = label("Independent tunnels", "تونل‌های مستقل");
box.appendChild(el("div", {class:"section-label-row"}, el("h2",{class:"sub-heading",text:title}),
el("span",{class:"badge badge-muted",text:String(rows.length)})));
const list = el("div",{class:"profile-list"});
box.appendChild(list);
const number = n => Number(n || 0).toFixed(1);
const cell = (key, val) => el("div",{class:"profile-cell"},el("span",{text:key}),el("bdi",{text:val}));
for (const row of rows) {
const item = el("details",{class:"profile-item"});
item.dataset.name = row.name;
item.open = open.has(row.name);
const online = row.paths > 0;
const stale = Date.now() - Date.parse(row.observed) > 20000 && Math.abs(Date.now() - Date.parse(state.status.observed_at)) < 20000;
const status = stale ? label("Stale","قدیمی") : fa ? states[row.state] || row.state : row.state;
const fmtUp = sec => sec > 3600 ? Math.floor(sec/3600)+"h "+Math.floor((sec%3600)/60)+"m" : sec > 60 ? Math.floor(sec/60)+"m" : sec > 0 ? sec+"s" : "—";
const top = el("summary",null,
el("div",{class:"profile-name"},el("bdi",{text:row.name}),el("small",{dir:"ltr",text:(row.direction||"")+" · "+row.protocol+(row.peer_ip?" · "+row.peer_ip:"")})),
el("span",{class:"profile-health", text:status}),
cell(label("Connections","اتصال فعال"), String(row.connections)+(row.uptime_sec?" · "+fmtUp(row.uptime_sec):"")),
cell(label("Send / receive","ارسال / دریافت"), online ? number(row.up)+" / "+number(row.down)+" Mbps":"—"),
cell(label("RTT / loss / retx","تأخیر / افت / بازارسال"),online ? number(row.rtt)+" ms / "+number(row.loss)+"%"+(row.retransmit_pct!=null?" / "+number(row.retransmit_pct)+"%":""):"—"),
el("span",{class:"profile-arrow",text:"⌄"}));
item.dataset.state = stale ? "STALE" : row.state;
const tools=el("div",{class:"rd-tools"});
const history=profileTimings.get(row.name)||[];
if(row.observed&&history.at(-1)?.at!==row.observed){
history.push({at:row.observed,v:online?row.rtt:0});if(history.length>24)history.shift();
profileTimings.set(row.name,history);
}
const spark=el("div",{class:"rd-spark",role:"img","aria-label":"RTT · ms",dir:"ltr"});
const peak=Math.max(1,...history.map(x=>x.v||0));
for(const h of history){
const bar=el("i",{title:h.v?Number(h.v).toFixed(1)+" ms":"—"});
bar.style.height=Math.max(2,Math.round(24*h.v/peak))+"px";spark.append(bar);
}
tools.append(el("bdi",{class:"rd-dir",text:row.direction==="direct"?"Direct":"Reverse"}),spark,
el("bdi",{text:label("Ports","پورت‌ها")+" · "+(row.ports?.join(", ")||"—")}));
if(state.controlsEnabled){
const sw=managedButton(null,row.state==="OFF"?"OFF":"ON",e=>switchLocal(row,e.currentTarget));
sw.setAttribute("role","switch");sw.setAttribute("aria-checked",String(row.state!=="OFF"));sw.setAttribute("aria-label",row.name);
tools.append(sw);
}
tools.append(profileQuota(row));
item.appendChild(top);
const info = el("div",{class:"profile-info"});
info.appendChild(cell(label("Sent / received","حجم ارسال / دریافت"),fmtBytes(row.tx)+" / "+fmtBytes(row.rx)));
info.appendChild(cell(label("Jitter","نوسان"), online ? number(row.jitter)+" ms":"—"));
info.appendChild(cell(label("Last outage","آخرین قطعی"),row.outage ? fmtDateTime(row.outage):"—"));
info.appendChild(cell(label("Recovered","بازگشت اتصال"),row.recovery ? fmtDateTime(row.recovery):"—"));
const peer = row.peer;
if (peer) {
info.appendChild(cell(label("Remote ports","پورت‌های سمت مقابل"), peer.stale ? label("Stale","قدیمی") :
(peer.port_sync||[]).map(p=>p.port+(p.udp?" TCP+UDP":" TCP")).join(", ") || "—"));
if (!peer.stale && peer.test_sync) info.appendChild(cell(label("Peer test","تست سمت مقابل"),peer.test_sync.progress+"%"));
}
if (row.test) info.appendChild(cell(label("Local test","تست محلی"),row.test.progress+"%"));
if (row.best) info.appendChild(cell(label("Best measured · 24h","بهترین نتیجهٔ ثبت‌شده در ۲۴ ساعت"), row.best));
item.appendChild(info);
if (row.history && row.history.length) {
const log = el("div",{class:"profile-log"});
log.appendChild(el("strong",{text:label("Link tests · last 24 hours · tester TX / RX","تست‌های ۲۴ ساعت اخیر · ارسال / دریافت از دید آزمایش‌کننده")}));
for (const v of row.history) log.appendChild(el("div",{dir:"ltr",text:fmtDateTime(v.at)+" · "+v.protocol+" / "+v.direction+" · "+(v.passed ? number(v.up)+" / "+number(v.down)+" Mbps" : label("incomplete","ناقص"))+" · RTT "+number(v.rtt)+" ms · Jitter "+number(v.jitter)+" ms · Loss "+number(v.loss)+"%"}));
item.appendChild(log);
}
list.appendChild(el("article",{class:"rd-card"},item,tools));
if (focused && focused.dataset.name===row.name) top.focus({preventScroll:true});
}
}
function renderTunnels() {
initManaged();
renderProfileMonitor((state.status || {}).profiles || []);
const st = state.status || {};
const ps = state.paths || {};
const polResp = state.policy || {};
const pol = polResp.policy || {};
const trResp = state.transports || {};
const active = ps.active_paths || [];
const conns = ps.connectors || [];
const drained = new Set(pol.drained_paths || []);
const effMode = pol.mode || st.routing_mode || "quality";
document.querySelectorAll(".seg-btn").forEach(function (btn) {
btn.setAttribute("aria-pressed", btn.getAttribute("data-mode") === effMode ? "true" : "false");
});
if ($("policy-pin-badge")) {
const pinPath = pol.pinned_path_id || "";
const pinCar = pol.pinned_carrier || "";
let pinTxt = state.lang === "en" ? "auto" : "خودکار";
if (pinPath) {
const pParts = pinPath.split(":");
pinTxt = "pin: " + (pParts[0] || pinPath) + (pParts.length >= 3 ? " #" + pParts[pParts.length - 1].slice(0, 6) : "");
} else if (pinCar) {
pinTxt = "pin: " + pinCar;
}
$("policy-pin-badge").textContent = pinTxt;
}
const fbPol = pol.fallback || {};
const fbState = st.fallback_state || "PRIMARY";
const fbBadge = $("tunnels-fallback-badge");
if (fbBadge) {
const isCdn = String(fbState).toUpperCase() === "CDN_FALLBACK";
fbBadge.className = "badge mono ltr-val " + (isCdn ? "badge-warn" : "badge-ok");
fbBadge.textContent = fbState;
}
if ($("fb-enabled") && document.activeElement !== $("fb-enabled")) {
$("fb-enabled").checked = Boolean(fbPol.enabled);
}
if ($("fb-endpoints") && document.activeElement !== $("fb-endpoints")) {
const eps = fbPol.backup_endpoints || st.backup_endpoints || [];
$("fb-endpoints").value = eps.join(", ");
}
const trList = trResp.transports || [];
if ($("carriers-count")) $("carriers-count").textContent = String(trList.length);
const grid = $("carriers-grid");
if (grid) {
const en = state.lang === "en";
const focus = grid.contains(document.activeElement) ? document.activeElement.dataset.control : "";
const opened = new Set(Array.from(grid.querySelectorAll("details[open]"), d => d.dataset.name));
const items = document.createDocumentFragment();
for (const entry of trList) {
const spec = entry.spec || {}, elig = spec.eligible_for || {}, av = entry.availability || {};
const name = spec.name;
if (!name) continue;
const title = entry.display_name || name;
const emergency = spec.role === "emergency";
const on = !!(spec.enabled && elig.real_traffic);
const healthOnly = !!(spec.enabled && elig.health_check && !on);
const status = on ? (en ? "ON" : "روشن") : healthOnly ? (en ? "Health only" : "فقط سلامت")
: spec.enabled ? (en ? "No traffic" : "بدون ترافیک") : (en ? "OFF" : "خاموش");
const role = emergency ? t("carrier_emergency", "Emergency") :
spec.role === "primary" ? t("carrier_primary", "Primary") : t("carrier_backup", "Backup");
const control = key => name + "/" + key;
const locked = !state.controlsEnabled || pendingProtocols.has(name);
const sw = el("button", {
type: "button", class: "switch-btn carrier-ctrl", role: "switch",
"data-control": control("traffic"), "aria-checked": String(on),
"aria-label": title + (en ? " real traffic" : " ترافیک واقعی")
}, el("span", {class: "switch-knob"}));
sw.disabled = locked;
function change(trigger, payload) {
const apply = () => saveProtocol(payload);
const stopping = on && (!payload.enabled || payload.eligible_for?.real_traffic === false);
if (stopping || (emergency && !spec.enabled && payload.enabled)) {
openConfirmModal({
title, trigger, onConfirm: apply,
message: stopping ? (en ? "Stop real traffic on this protocol?" : "ترافیک واقعی این پروتکل قطع شود؟")
: (en ? "Enable emergency protocol?" : "پروتکل اضطراری فعال شود؟"),
warning: stopping ? (en ? "Active connections may drop." : "ممکن است اتصال‌های فعال قطع شوند.")
: (en ? "Requires CAP_NET_RAW on both peers." : "هر دو گره به مجوز CAP_NET_RAW نیاز دارند."),
confirmLabel: en ? "Confirm" : "تأیید"
});
} else apply();
}
sw.onclick = () => change(sw, {name, enabled: !on});
function option(key, label, checked) {
const cb = el("input", {type:"checkbox", class:"carrier-ctrl", "data-control":control(key)});
cb.checked = checked;
cb.disabled = locked;
cb.onchange = function () {
const value = cb.checked;
cb.checked = checked;
const scopes = {health_check:!!elig.health_check, real_traffic:!!elig.real_traffic,
load_balancing:!!elig.load_balancing};
let enabled = !!spec.enabled;
if (key === "only") {
enabled = value;
scopes.real_traffic = false;
if (value) scopes.health_check = true;
} else {
scopes[key] = value;
if (key === "health_check" && healthOnly && !value) enabled = false;
}
change(cb, {name, enabled, eligible_for:scopes});
};
return el("label", {class:"scope-chk"}, cb, label);
}
const advanced = el("details", {"data-name":name, class:"protocol-options"},
el("summary", {"data-control":control("advanced"), text:en ? "Advanced" : "پیشرفته"}),
el("div", {class:"carrier-scopes"},
option("only", en ? "Health only" : "فقط بررسی سلامت", healthOnly),
option("health_check", t("scope_hc", "Health checks"), !!elig.health_check),
option("load_balancing", t("scope_lb", "Load balancing"), !!elig.load_balancing)));
advanced.open = opened.has(name);
items.appendChild(el("div", {class:"carrier-card"+(on?" is-enabled":"")+(emergency?" is-emergency":""),
"aria-busy":String(pendingProtocols.has(name))},
el("div",{class:"carrier-head"},el("strong",{dir:"ltr",text:title}),sw),
el("div",{class:"carrier-badges"},
el("span",{class:"badge "+(on?"badge-ok":healthOnly?"badge-warn":"badge-muted"), text:status}),
el("span",{class:"badge "+(emergency?"badge-emergency":"badge-muted"),text:role}),
el("span",{class:"mono",text:(en?"Priority ":"اولویت ")+(spec.priority||0)})),
advanced,
el("div",{class:"carrier-foot"},
el("bdi",{class:"mono",text:name}),
el("span",{text:(en?"Paths ":"مسیر ")+(av.active_paths||0)+" · "+(en?"Errors ":"خطا ")+(av.consecutive_failures||0)}))));
}
grid.replaceChildren(items);
if (focus) Array.from(grid.querySelectorAll("[data-control]")).find(c => c.dataset.control === focus)?.focus({preventScroll:true});
}
const pathsBox = $("active-paths-box");
const pathsList = $("live-paths-list");
if ($("connectors-count")) $("connectors-count").textContent = active.length + " / " + conns.length;
if (pathsBox && pathsList) {
clearEl(pathsList);
if (active.length === 0 && conns.length === 0) {
pathsBox.classList.add("hidden");
} else {
pathsBox.classList.remove("hidden");
const stack = el("div", { class: "compact-list" });
for (const p of active) {
const info = p.info || {};
const pm = formatPathMeta(p);
const pid = pm.pid;
const isBest = pid !== "" && pid === st.best_path_id;
const isDrained = drained.has(pid);
const isPinned = pol.pinned_path_id === pid;
const stInfo = stateBadgeInfo(isDrained ? "DRAINING" : info.state);
const pinBtn = el("button", { type: "button", class: "btn btn-sm ctrl-need", text: isPinned ? t("unpin_btn", "لغو پین") : (state.lang === "en" ? "Pin" : "پین") });
pinBtn.disabled = !state.controlsEnabled;
pinBtn.addEventListener("click", function () {
runAction(pinBtn, async function () {
await apiPost("/api/v1/policy/pin", isPinned ? { unpin: true } : { path_id: pid, strict: false });
});
});
const drainBtn = el("button", { type: "button", class: "btn btn-sm ctrl-need", text: isDrained ? t("qa_undrain", "بازگردانی") : t("qa_drain", "تخلیه") });
drainBtn.disabled = !state.controlsEnabled;
drainBtn.addEventListener("click", function () {
runAction(drainBtn, async function () {
await apiPost("/api/v1/paths/drain", { path_id: pid, drain: !isDrained });
});
});
stack.appendChild(el("div", { class: "ledger-row" + (isBest ? " is-best" : ""), title: pid },
el("div", { class: "head-actions" },
el("span", { class: "badge badge-muted mono ltr-val", text: pm.carrier }),
pm.dirLabel ? el("span", { class: "badge badge-muted", text: pm.dirLabel }) : null,
el("strong", { class: "mono ltr-val", style: "font-size:12.5px;", text: pm.label }),
isBest ? el("span", { class: "badge badge-info", text: t("path_best_lbl", "بهترین") }) : null,
el("span", { class: "badge " + stInfo.cls, text: stInfo.label }),
unitTextEl(fmtDurText(info.ewma_rtt || info.last_rtt)),
unitValEl((Number(info.loss_rate || 0) * 100).toFixed(1), "%")
),
el("div", { class: "head-actions" }, pinBtn, drainBtn)
));
}
for (const c of conns) {
const cBadge = stateBadgeInfo(c.state);
const noteTxt = c.last_error
? c.last_error
: (c.attempts > 0 ? ((state.lang === "en" ? "attempts: " : "تلاش ") + c.attempts) : "");
stack.appendChild(el("div", { class: "ledger-row" },
el("div", { class: "head-actions" },
el("span", { class: "badge badge-muted", text: t("conn_outbound_lbl", "کانکتور خروجی") }),
el("span", { class: "mono ltr-val", style: "font-size:12.5px;", text: c.target_addr }),
el("span", { class: "badge " + cBadge.cls, text: cBadge.label })
),
noteTxt ? el("span", { class: "mono ltr-val", style: "font-size:12px;color:var(--text-3);", text: noteTxt }) : null
));
}
pathsList.appendChild(stack);
}
}
}
function renderMappings() {
const list = (state.mappings && state.mappings.mappings) || [];
const tbody = $("mappings-tbody");
const mob = $("mappings-mobile");
if (!tbody || !mob) return;
clearEl(tbody);
clearEl(mob);
if (list.length === 0) {
function makeEmpty() {
const box = el("div", { class: "empty-state-box" },
el("div", { svg: "portLg" }),
el("div", { class: "empty-state-title", text: t("empty_mappings", "قانون پورتی ثبت نشده است") })
);
const addBtn = el("button", { type: "button", class: "btn btn-sm btn-primary ctrl-need", text: t("add_port_btn", "+ افزودن پورت") });
addBtn.disabled = !state.controlsEnabled;
addBtn.addEventListener("click", function () {
if ($("btn-add-map")) $("btn-add-map").click();
});
box.appendChild(addBtn);
return box;
}
tbody.appendChild(el("tr", null, el("td", { colspan: "5" }, makeEmpty())));
mob.appendChild(makeEmpty());
return;
}
for (const m of list) {
const r = m.rule || {};
const rid = r.id || "";
const proxyV2 = r.proxy_protocol && r.proxy_protocol !== "none";
const totalBytes = Number(m.bytes_sent || 0) + Number(m.bytes_received || 0);
const qBytes = Number(r.quota_bytes || 0);
const rMbps = Number(r.rate_limit_mbps || 0);
const qHit = Boolean(m.quota_exceeded);
const makeLimitsBtn = function () {
const b = el("button", {
type: "button",
class: "btn btn-sm ctrl-need",
text: state.lang === "en" ? "Limits" : "سهمیه"
});
b.disabled = !state.controlsEnabled;
b.addEventListener("click", function () { openMappingLimitsModal(m, b); });
return b;
};
const makeDel = function () {
const btn = el("button", { type: "button", class: "btn btn-sm btn-danger ctrl-need", text: t("delete_btn", "حذف") });
btn.disabled = !state.controlsEnabled;
btn.addEventListener("click", function () {
openConfirmModal({
title: t("delete_btn", "حذف") + " " + rid,
message: (r.listen_addr || "-") + " -> " + (r.target_addr || "-"),
confirmLabel: t("delete_btn", "حذف"),
trigger: btn,
onConfirm: function () {
runAction(btn, async function () {
await apiPost("/api/v1/mappings/remove", { id: rid });
toast(rid + " removed", "warn");
});
}
});
});
return btn;
};
const capNotes = [];
if (qBytes > 0) capNotes.push((state.lang === "en" ? "Cap " : "سقف ") + fmtBytes(qBytes));
if (rMbps > 0) capNotes.push(rMbps.toFixed(1) + " Mbps");
tbody.appendChild(el("tr", null,
el("td", null,
el("div", { class: "mono ltr-val", style: "font-weight:600;", text: (r.listen_addr || "-") + " → " + (r.target_addr || "-") }),
el("div", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: rid })
),
el("td", null, el("span", { class: "badge badge-muted mono ltr-val", text: String(r.protocol || "tcp").toUpperCase() })),
el("td", null, proxyV2 ? el("span", { class: "badge badge-info", text: "v2" }) : el("span", { style: "color:var(--text-3);", text: "—" })),
el("td", null,
el("div", { class: "head-actions" },
unitTextEl(fmtBytes(totalBytes)),
el("span", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: "(" + (m.active_streams || 0) + "/" + (m.total_streams || 0) + ")" }),
qHit ? el("span", { class: "badge badge-bad", text: state.lang === "en" ? "Quota" : "سقف تکمیل" }) : null
),
capNotes.length ? el("div", { class: "lt-row-note mono ltr-val", text: capNotes.join(" · ") }) : null
),
el("td", null, el("div", { class: "head-actions" }, makeLimitsBtn(), makeDel()))
));
mob.appendChild(el("div", { class: "mobile-card" },
el("div", { class: "mobile-card-head" },
el("strong", { class: "mono ltr-val", text: (r.listen_addr || "-") + " -> " + (r.target_addr || "-") }),
el("span", { class: "badge badge-muted mono ltr-val", text: String(r.protocol || "tcp").toUpperCase() })
),
capNotes.length ? el("div", { class: "lt-row-note mono ltr-val", text: capNotes.join(" · ") }) : null,
el("div", { class: "mobile-card-foot" },
el("div", { class: "head-actions" },
proxyV2 ? el("span", { class: "badge badge-info", text: "PROXY v2" }) : null,
qHit ? el("span", { class: "badge badge-bad", text: "Quota" }) : null,
unitTextEl(fmtBytes(totalBytes))
),
el("div", { class: "head-actions" }, makeLimitsBtn(), makeDel())
)
));
}
}
function renderManage() {
renderBackupTab();
renderDoctorAndLogs();
}
function renderBackupTab() {
const peersList = (state.peers && state.peers.peers) || [];
const peersBody = $("peers-body");
const peersMob = $("peers-mobile");
if (peersBody && peersMob) {
clearEl(peersBody);
clearEl(peersMob);
if (peersList.length === 0) {
peersBody.appendChild(el("tr", null, el("td", { colspan: "5", class: "empty-inline", text: t("empty_peers", "همتایی جفت نشده است") })));
peersMob.appendChild(el("div", { class: "empty-inline", text: t("empty_peers", "همتایی جفت نشده است") }));
} else {
for (const p of peersList) {
const nodeID = p.node_id || "";
const fp = p.fingerprint || "-";
const fpCell = el("td", null);
if (fp !== "-") {
const fpWrap = el("span", { class: "secret-inline" });
renderMaskedSecret(fpWrap, shortFingerprint(fp), fp, fp);
fpCell.appendChild(fpWrap);
} else {
fpCell.textContent = "—";
}
const makeRevoke = function () {
const b = el("button", { type: "button", class: "btn btn-sm btn-danger ctrl-need", text: t("delete_btn", "حذف") });
b.disabled = !state.controlsEnabled;
b.addEventListener("click", function () { openRevokeConfirm(nodeID, b); });
return b;
};
peersBody.appendChild(el("tr", null,
el("td", { class: "mono ltr-val", text: nodeID.slice(0, 14) + (nodeID.length > 14 ? "…" : "") }),
el("td", { text: roleLabel(p.role) }),
el("td", { class: "mono ltr-val", text: p.last_address || "—" }),
fpCell,
el("td", null, makeRevoke())
));
peersMob.appendChild(el("div", { class: "mobile-card" },
el("div", { class: "mobile-card-head" },
el("strong", { class: "mono ltr-val", text: nodeID.slice(0, 14) }),
el("span", { class: "badge badge-ok", text: roleLabel(p.role) })
),
el("div", { class: "mobile-card-foot" },
el("span", { class: "mono ltr-val", text: p.last_address || shortFingerprint(fp) }),
makeRevoke()
)
));
}
}
}
const up = (state.systemIntegrations && state.systemIntegrations.updater) || {};
const rbBadge = $("updater-rollback-badge");
if (rbBadge) {
rbBadge.textContent = up.has_rollback_backup
? (state.lang === "en" ? "Rollback Ready" : "بکاپ بازگشت موجود")
: (up.has_state ? (up.version || "tracked") : (state.lang === "en" ? "CLI Backup" : "بکاپ CLI"));
rbBadge.className = "badge " + (up.has_rollback_backup ? "badge-ok" : "badge-muted");
}
const statusRows = $("backup-status-rows");
if (statusRows) {
clearEl(statusRows);
const mkRow = function (k, v) {
return el("div", { class: "ledger-row" },
el("span", { class: "meta-k", text: k }),
el("span", { class: "mono ltr-val", text: v || "—" })
);
};
statusRows.append(
mkRow(state.lang === "en" ? "Updater Version" : "نسخه ثبت‌شده", up.version || (state.status && state.status.version) || "—"),
mkRow(state.lang === "en" ? "Last Operation" : "آخرین عملیات", up.last_operation || "—"),
mkRow(state.lang === "en" ? "Active SHA-256" : "SHA-256 فعال", up.active_sha256 ? shortFingerprint(up.active_sha256) : "—")
);
}
const cliList = $("backup-cli-list");
if (cliList) {
clearEl(cliList);
const cmds = [
"sudo raah-daro backup create --dir /var/lib/raah-daro --out ./node-backup.rdbak",
"sudo raah-daro backup inspect --in ./node-backup.rdbak",
"sudo raah-daro backup restore --dir /var/lib/raah-daro --in ./node-backup.rdbak --dry-run"
];
for (const cmd of cmds) {
const cpBtn = el("button", { type: "button", class: "mini-link-btn", text: t("copy_btn", "کپی") });
cpBtn.addEventListener("click", function () { copyToClipboard(cmd, cpBtn, t("copied_btn", "کپی شد")); });
cliList.appendChild(el("div", { class: "cli-row" },
el("code", { class: "cli-code", text: cmd }),
cpBtn
));
}
}
}
function renderDoctorAndLogs() {
const docBox = $("doctor-list");
if (docBox) {
clearEl(docBox);
const checks = (state.doctor && state.doctor.checks) || [];
if (checks.length === 0) {
docBox.appendChild(el("div", { class: "empty-inline", text: "—" }));
} else {
for (const c of checks) {
const bInfo = stateBadgeInfo(c.status);
docBox.appendChild(el("div", { class: "ledger-row" },
el("div", null,
el("div", { style: "font-weight:600;", text: c.name }),
el("div", { style: "font-size:12px;color:var(--text-3);", text: c.summary }),
el("div", {class:"doctor-remedy",text:(state.lang==="fa" && c.suggestion_fa) || c.suggestion || ""})
),
el("span", { class: "badge " + bInfo.cls, text: bInfo.label })
));
}
}
}
const evBox = $("events-stream");
if (evBox) {
clearEl(evBox);
if ($("events-seq")) $("events-seq").textContent = "seq: " + ((state.events && state.events.latest_seq) || 0);
const events = ((state.events && state.events.events) || []).slice().reverse();
if (events.length === 0) {
evBox.appendChild(el("div", { style: "color:var(--text-3);", text: "—" }));
} else {
for (const ev of events) {
evBox.appendChild(el("div", {
class: "log-line",
style: ev.severity === "critical" ? "color:var(--bad-text);" : ev.severity === "warn" ? "color:var(--warn-text);" : "color:var(--text-2);",
text: "[" + fmtClockShort(ev.timestamp) + "] [" + String(ev.severity || "info").toUpperCase() + "] " + ev.type + " | " + (ev.path_id || ev.to_path_id || "-") + " | " + (ev.message || "")
}));
}
}
}
const kernBox = $("ops-kernel-list");
const kernBadge = $("ops-kernel-badge");
const kernAudit = (state.opsTelemetry && state.opsTelemetry.kernel_audit) || null;
if (kernBadge) {
if (kernAudit) {
kernBadge.textContent = kernAudit.score_pct + "% (" + kernAudit.aligned_count + "/" + kernAudit.total_count + ")";
kernBadge.className = "badge " + (kernAudit.score_pct >= 80 ? "badge-ok" : "badge-warn") + " mono ltr-val";
} else {
kernBadge.textContent = "—";
}
}
if (kernBox) {
clearEl(kernBox);
const params = (kernAudit && kernAudit.params) || [];
if (params.length === 0) {
kernBox.appendChild(el("div", { class: "empty-inline", text: "—" }));
} else {
for (const p of params) {
kernBox.appendChild(el("div", { class: "ops-param-row" },
el("div", null,
el("div", { class: "mono ltr-val", style: "font-weight:600;", text: p.key }),
el("div", { class: "ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: p.description + " (rec: " + p.recommended + ")" })
),
el("div", { class: "head-actions" },
el("span", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-2);", text: p.current || "—" }),
el("span", { class: "badge " + (p.aligned ? "badge-ok" : "badge-warn"), text: p.aligned ? "OK" : "Tune" })
)
));
}
}
}
renderLogEntries();
}
function renderLogEntries() {
const logBox = $("log-stream");
if (!logBox) return;
clearEl(logBox);
const filtered = state.logs.slice().reverse().filter(function (l) {
return state.logFilter === "all" || l.level === state.logFilter;
});
if (filtered.length === 0) {
logBox.appendChild(el("div", { style: "color:var(--text-3);", text: "—" }));
return;
}
for (const l of filtered) {
const color = l.level === "ERROR" ? "var(--bad-text)" : l.level === "WARN" ? "var(--warn-text)" : "var(--text-2)";
logBox.appendChild(el("div", {
class: "log-line",
style: "color:" + color + ";",
text: "[" + fmtDateTime(l.ts) + "] [" + (l.level || "INFO") + "] [" + (l.component || "core") + "] " + (l.msg || "")
}));
}
}
async function loadManageData() {
const [cfg, integ] = await Promise.all([
apiGet("/api/v1/panel/settings"),
apiGet("/api/v1/system/integrations").catch(function () { return null; })
]);
state.panelSettings = cfg;
state.systemIntegrations = integ;
renderSettingsView(cfg);
renderBackupTab();
loadDomainStatus().catch(function () {});
loadBotStatus().catch(function () {});
}
function toggleCustomTLSFields(mode) {
if ($("set-custom-tls-box")) {
$("set-custom-tls-box").classList.toggle("hidden", mode !== "custom");
}
}
function renderSettingsView(cfg) {
if (!cfg) return;
if ($("set-listen-addr") && document.activeElement !== $("set-listen-addr")) {
$("set-listen-addr").value = cfg.listen_addr || "";
}
if ($("set-base-path") && document.activeElement !== $("set-base-path")) {
$("set-base-path").value = cfg.base_path || "/";
}
if ($("set-tls-mode")) {
$("set-tls-mode").value = cfg.tls_mode || "auto";
toggleCustomTLSFields(cfg.tls_mode);
}
if ($("set-tls-cert") && document.activeElement !== $("set-tls-cert")) {
$("set-tls-cert").value = cfg.tls_cert_path || "";
}
if ($("set-tls-key") && document.activeElement !== $("set-tls-key")) {
$("set-tls-key").value = cfg.tls_key_path || "";
}
if ($("set-controls-switch")) {
$("set-controls-switch").setAttribute("aria-checked", cfg.controls_enabled ? "true" : "false");
}
if ($("set-tls-badge")) {
$("set-tls-badge").textContent = cfg.tls_mode === "off" ? "HTTP" : ("HTTPS · " + cfg.tls_mode);
$("set-tls-badge").className = cfg.tls_mode === "off" ? "badge badge-muted" : "badge badge-ok";
}
if ($("set-live-url")) {
const bp = cfg.base_path || "/";
const fullURL = window.location.origin + bp;
const maskedURL = bp !== "/" ? (window.location.origin + "/••••••/") : fullURL;
renderMaskedSecret($("set-live-url"), maskedURL, fullURL, fullURL);
}
if ($("cred-username") && document.activeElement !== $("cred-username")) {
$("cred-username").value = cfg.username || "";
}
if ($("set-auth-method-badge")) {
$("set-auth-method-badge").textContent = cfg.has_password ? "PBKDF2" : (cfg.has_token ? "Token" : "Loopback");
}
const totpOn = Boolean(cfg.totp_enabled);
if ($("set-totp-badge")) {
$("set-totp-badge").textContent = totpOn ? t("carrier_active", "فعال") : t("carrier_inactive", "خاموش");
$("set-totp-badge").className = totpOn ? "badge badge-ok" : "badge badge-muted";
}
if ($("totp-off-panel")) $("totp-off-panel").classList.toggle("hidden", totpOn);
if ($("totp-on-panel")) $("totp-on-panel").classList.toggle("hidden", !totpOn);
if ($("set-rec-remaining")) $("set-rec-remaining").textContent = String(cfg.recovery_codes_remaining || 0);
const pks = cfg.passkeys || [];
if ($("set-pk-count-badge")) $("set-pk-count-badge").textContent = String(pks.length);
const elig = cfg.passkey_eligibility || {};
const eligBox = $("pk-eligibility-box");
const enrollBtn = $("btn-pk-enroll");
if (eligBox) {
if (elig.eligible && window.PublicKeyCredential) {
eligBox.className = "notice-box is-ok";
eligBox.textContent = "WebAuthn OK (" + (elig.rp_id || window.location.hostname) + ")";
if (enrollBtn) enrollBtn.disabled = false;
} else {
eligBox.className = "notice-box is-warn";
eligBox.textContent = elig.reason_text || "Requires HTTPS + Domain";
if (enrollBtn) enrollBtn.disabled = true;
}
}
const pkList = $("pk-list");
if (pkList) {
clearEl(pkList);
if (pks.length === 0) {
pkList.appendChild(el("div", { class: "empty-inline", text: "—" }));
} else {
for (const pk of pks) {
const delPkBtn = el("button", { type: "button", class: "btn btn-sm btn-danger", text: t("delete_btn", "حذف") });
delPkBtn.addEventListener("click", function () {
openConfirmModal({
title: pk.label || "Passkey",
message: (pk.label || "Passkey") + "?",
confirmLabel: t("delete_btn", "حذف"),
trigger: delPkBtn,
onConfirm: function () {
runAction(delPkBtn, async function () {
await apiPost("/api/v1/panel/passkeys/remove", { id: pk.id });
toast("Passkey removed", "warn");
await loadManageData();
});
}
});
});
pkList.appendChild(el("div", { class: "ledger-row" },
el("div", null,
el("div", { style: "font-weight:600;", text: pk.label || "Passkey" }),
el("div", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: (pk.rp_id || "-") + " · " + fmtDateTime(pk.created_at) })
),
delPkBtn
));
}
}
}
}
async function loadDomainStatus() {
const data = await apiGet("/api/v1/panel/domain");
if (!data) return;
if ($("set-domain-input") && document.activeElement !== $("set-domain-input")) {
$("set-domain-input").value = data.domain || "";
}
if ($("set-domain-url-preview")) {
if (data.domain) {
const port = window.location.port ? ":" + window.location.port : "";
const proto = window.location.protocol;
const base = (state.panelSettings && state.panelSettings.base_path) || "/";
const cleanBase = base.startsWith("/") ? base : "/" + base;
const fullUrl = proto + "//" + data.domain + port + cleanBase;
const maskedUrl = cleanBase !== "/" ? (proto + "//" + data.domain + port + "/••••••/") : fullUrl;
$("set-domain-url-preview").textContent = maskedUrl;
$("set-domain-url-preview").href = fullUrl;
} else {
$("set-domain-url-preview").textContent = "—";
$("set-domain-url-preview").removeAttribute("href");
}
}
if ($("domain-sans-list")) {
clearEl($("domain-sans-list"));
(data.sans_dns || []).forEach(function (dns) {
$("domain-sans-list").appendChild(el("span", { class: "chip chip-dns", text: dns }));
});
(data.sans_ip || []).forEach(function (ip) {
$("domain-sans-list").appendChild(el("span", { class: "chip chip-ip", text: ip }));
});
}
if ($("domain-dns-badge")) {
const badge = $("domain-dns-badge");
if (!data.domain) {
badge.textContent = "—";
badge.className = "badge badge-muted";
} else if (data.dns_resolves_to_server) {
badge.textContent = "DNS OK";
badge.className = "badge badge-ok";
} else {
badge.textContent = "DNS Pending";
badge.className = "badge badge-warn";
}
}
}
async function applyDomain() {
const domain = $("set-domain-input") ? $("set-domain-input").value.trim() : "";
if (!domain) {
toast("Domain required", "warn");
return;
}
const btn = $("btn-apply-domain");
setButtonLoading(btn, "...");
try {
const data = await apiPost("/api/v1/panel/domain/apply", { domain: domain });
toast(data.message || "Domain applied", "ok");
await loadDomainStatus();
} catch (e) {
toast(e.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
async function loadBotStatus() {
const data = await apiGet("/api/v1/panel/bot");
if (!data) return;
if ($("bot-enabled-toggle")) $("bot-enabled-toggle").checked = Boolean(data.enabled);
if ($("bot-token-input") && data.token_masked) $("bot-token-input").placeholder = data.token_masked;
if ($("bot-chats-input") && document.activeElement !== $("bot-chats-input") && data.allowed_chat_ids) {
$("bot-chats-input").value = data.allowed_chat_ids.join(", ");
}
if ($("bot-service-badge")) {
const st = data.service_status || "inactive";
$("bot-service-badge").textContent = st;
$("bot-service-badge").className = "badge " + (st === "active" ? "badge-ok" : st === "failed" ? "badge-bad" : "badge-muted");
}
}
async function saveBotConfig() {
const token = $("bot-token-input") ? $("bot-token-input").value.trim() : "";
const rawChats = $("bot-chats-input") ? $("bot-chats-input").value.trim() : "";
const enabled = $("bot-enabled-toggle") ? $("bot-enabled-toggle").checked : true;
const chatIDs = rawChats.split(/[\s,]+/).map(Number).filter(function (n) { return !isNaN(n) && n !== 0; });
const btn = $("btn-save-bot");
setButtonLoading(btn, "...");
try {
const data = await apiPost("/api/v1/panel/bot", {
enabled: enabled,
bot_token: token,
allowed_chat_ids: chatIDs,
restart_service: true
});
toast(data.message || "Bot saved", "ok");
if ($("bot-token-input")) $("bot-token-input").value = "";
await loadBotStatus();
} catch (e) {
toast(e.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
async function testBotAlert() {
const btn = $("btn-test-bot");
setButtonLoading(btn, "...");
try {
const data = await apiPost("/api/v1/panel/bot/test", {});
toast(data.message || "Sent", "ok");
} catch (e) {
toast(e.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
function restartBotService() {
const btn = $("btn-restart-bot");
openConfirmModal({
title: "raah-daro-bot",
message: "Restart raah-daro-bot service?",
confirmLabel: "Restart",
btnClass: "btn-primary",
trigger: btn,
onConfirm: async function () {
setButtonLoading(btn, "...");
try {
const data = await apiPost("/api/v1/panel/bot/service", { action: "restart" });
toast(data.message || "Restarted", "ok");
await loadBotStatus();
} catch (e) {
toast(e.message, "bad");
} finally {
clearButtonLoading(btn);
}
}
});
}
function renderLocalProxyStatus(st) {
const badge = $("lp-status-badge");
const enBtn = $("btn-lp-enable");
const disBtn = $("btn-lp-disable");
if (!badge) return;
const on = Boolean(st && st.Enabled);
badge.className = "badge mono ltr-val " + (on ? "badge-ok" : "badge-muted");
badge.textContent = on
? ((st.Kind || "socks5") + " · " + (st.Bind || "") + (st.Auth ? " · Auth" : ""))
: (state.lang === "en" ? "Disabled" : "خاموش");
if (enBtn) enBtn.classList.toggle("hidden", on);
if (disBtn) disBtn.classList.toggle("hidden", !on);
}
async function refreshLocalProxyStatus() {
if (!$("lp-status-badge")) return;
try {
const st = await apiGet("/api/v1/proxy/status");
renderLocalProxyStatus(st);
} catch (_) {
renderLocalProxyStatus(null);
}
}
function bindLocalProxyControls() {
const enBtn = $("btn-lp-enable");
const disBtn = $("btn-lp-disable");
if (enBtn && !enBtn._lpBound) {
enBtn._lpBound = true;
enBtn.addEventListener("click", function () {
const kind = ($("lp-kind") && $("lp-kind").value) || "socks5";
const bind = ($("lp-bind") && $("lp-bind").value || "").trim();
const user = ($("lp-user") && $("lp-user").value || "").trim();
const pass = ($("lp-pass") && $("lp-pass").value) || "";
runAction(enBtn, async function () {
const st = await apiPost("/api/v1/proxy", { action: "enable", kind: kind, bind: bind, user: user, pass: pass });
renderLocalProxyStatus(st);
toast(state.lang === "en" ? "Local proxy enabled" : "پراکسی محلی فعال شد", "ok");
});
});
}
if (disBtn && !disBtn._lpBound) {
disBtn._lpBound = true;
disBtn.addEventListener("click", function () {
runAction(disBtn, async function () {
const st = await apiPost("/api/v1/proxy", { action: "disable" });
renderLocalProxyStatus(st);
toast(state.lang === "en" ? "Local proxy stopped" : "پراکسی محلی متوقف شد", "warn");
});
});
}
refreshLocalProxyStatus();
}
let _lastOfflineDiagAt = 0;
async function updateOfflineDiagnostic(isOffline) {
const card = $("offline-diag-card");
const srcBadge = $("tunnels-config-source-badge");
if (!card && !srcBadge) return;
if (!isOffline) {
if (card) card.classList.add("hidden");
}
const now = Date.now();
if (!isOffline && srcBadge && srcBadge.dataset.loaded === "1") return;
if (isOffline && now - _lastOfflineDiagAt < 5000) return;
_lastOfflineDiagAt = now;
try {
const d = await apiGet("/api/v1/diagnostics/offline");
if (srcBadge && d && d.config_source) {
srcBadge.textContent = d.config_source;
srcBadge.dataset.loaded = "1";
}
if (!card) return;
if (!d || d.daemon_reachable) {
card.classList.add("hidden");
return;
}
card.classList.remove("hidden");
const title = $("offline-diag-title");
const reason = $("offline-diag-reason");
const summary = $("offline-diag-summary");
const cmd = $("offline-diag-cmd");
const src = $("offline-diag-source");
if (title) title.textContent = state.lang === "en" ? "Tunnel daemon is offline" : "دیمن تانل آفلاین است";
if (reason) reason.textContent = d.reason || "service_stopped";
if (summary) summary.textContent = d.summary || "";
if (cmd) cmd.textContent = d.fix_command || "sudo rd";
if (src) src.textContent = d.config_source || "none";
} catch (_) {
if (card && isOffline) card.classList.remove("hidden");
}
}
let _coordES = null;
let _lastCoordSnap = null;
function renderCoordRows(tbodyId, rows) {
const tb = $(tbodyId);
if (!tb) return;
tb.textContent = "";
(rows || []).forEach(function (r) {
const tr = document.createElement("tr");
const badgeCls = r.status === "OK" ? "badge-ok"
: r.status === "UNSTABLE" ? "badge-warn"
: r.status === "TESTING" ? "badge-accent"
: r.status === "DOWN" ? "badge-bad" : "badge-muted";
const cells = [
{ cls: "mono ltr-val", text: r.protocol || "-" },
{ badge: badgeCls, text: r.status || "QUEUED" },
{ cls: "mono ltr-val", text: r.rtt_ms ? r.rtt_ms.toFixed(1) + " ms" : "—" },
{ cls: "mono ltr-val", text: r.status === "OK" || r.status === "UNSTABLE" || r.status === "DOWN" ? (r.loss_pct || 0).toFixed(1) + "%" : "—" },
{ cls: "mono ltr-val", text: (r.up_mbps || r.down_mbps) ? (r.up_mbps || 0).toFixed(1) + " / " + (r.down_mbps || 0).toFixed(1) : "—" },
{ cls: "mono ltr-val", text: r.score ? String(r.score) : "—" }
];
cells.forEach(function (c) {
const td = document.createElement("td");
if (c.badge) {
const sp = document.createElement("span");
sp.className = "badge mono ltr-val " + c.badge;
sp.textContent = c.text;
td.appendChild(sp);
} else {
td.className = c.cls || "";
td.textContent = c.text;
}
tr.appendChild(td);
});
tb.appendChild(tr);
});
}
function renderCoordSnapshot(snap) {
if (!snap) return;
_lastCoordSnap = snap;
const phaseB = $("coord-phase-badge");
const pctB = $("coord-pct-badge");
const codeWrap = $("coord-code-wrap");
const joinCmd = $("coord-join-cmd");
const resWrap = $("coord-results");
const bestCard = $("coord-best-card");
const bestSum = $("coord-best-summary");
const stopBtn = $("btn-coord-stop");
const startBtn = $("btn-coord-start");
if (phaseB) phaseB.textContent = snap.phase || "idle";
if (pctB) pctB.textContent = String(snap.percent || 0) + "%";
if (snap.code && codeWrap && joinCmd) {
codeWrap.classList.remove("hidden");
joinCmd.textContent = snap.join_command || snap.code;
}
const active = snap.phase && snap.phase !== "idle" && !snap.done;
if (stopBtn) stopBtn.classList.toggle("hidden", !active);
if (startBtn) startBtn.classList.toggle("hidden", Boolean(active));
if (resWrap && (snap.reverse_rows || snap.direct_rows)) {
resWrap.classList.remove("hidden");
renderCoordRows("coord-rev-tbody", snap.reverse_rows);
renderCoordRows("coord-dir-tbody", snap.direct_rows);
}
if (bestCard && bestSum && snap.best) {
const parts = [];
if (snap.best.best_reverse) parts.push("Rev: " + snap.best.best_reverse.protocol + " (" + snap.best.best_reverse.score + ")");
if (snap.best.best_direct) parts.push("Dir: " + snap.best.best_direct.protocol + " (" + snap.best.best_direct.score + ")");
if (snap.best.path_mtu) parts.push("MTU " + snap.best.path_mtu);
if (snap.best.tcp_mss_clamp) parts.push("MSS " + snap.best.tcp_mss_clamp);
if (snap.best.recommended_preset) parts.push("Preset " + snap.best.recommended_preset);
bestCard.classList.toggle("hidden", parts.length === 0);
bestSum.textContent = parts.join(" · ");
}
}
function openCoordStream() {
if (_coordES || typeof EventSource !== "function") return;
try {
const base = (typeof apiUrl === "function") ? apiUrl("/api/v1/linktest/coordinator/stream") : "/api/v1/linktest/coordinator/stream";
_coordES = new EventSource(base, { withCredentials: true });
_coordES.onmessage = function (ev) {
try { renderCoordSnapshot(JSON.parse(ev.data)); } catch (_) {}
};
_coordES.onerror = function () {
if (_coordES) { _coordES.close(); _coordES = null; }
};
} catch (_) {}
}
function initCoordinatorUI() {
const startBtn = $("btn-coord-start");
const stopBtn = $("btn-coord-stop");
const joinBtn = $("btn-coord-join");
const copyBtn = $("btn-coord-copy");
const winBtn = $("btn-coord-apply-winner");
if (!startBtn && !joinBtn) return;
if (startBtn && !startBtn._coordBound) {
startBtn._coordBound = true;
startBtn.addEventListener("click", function () {
const host = ($("coord-iran-host") && $("coord-iran-host").value || "").trim();
runAction(startBtn, async function () {
const snap = await apiPost("/api/v1/linktest/coordinator/start", { host: host });
renderCoordSnapshot(snap);
openCoordStream();
toast(state.lang === "en" ? "Coordinator started on Iran" : "هماهنگ‌کننده تست روی ایران فعال شد", "ok");
});
});
}
if (stopBtn && !stopBtn._coordBound) {
stopBtn._coordBound = true;
stopBtn.addEventListener("click", function () {
runAction(stopBtn, async function () {
await apiPost("/api/v1/linktest/coordinator/stop", {});
if (_coordES) { _coordES.close(); _coordES = null; }
if ($("coord-phase-badge")) $("coord-phase-badge").textContent = "idle";
stopBtn.classList.add("hidden");
if (startBtn) startBtn.classList.remove("hidden");
});
});
}
if (joinBtn && !joinBtn._coordBound) {
joinBtn._coordBound = true;
joinBtn.addEventListener("click", function () {
const code = ($("coord-join-input") && $("coord-join-input").value || "").trim();
if (!code) { toast(state.lang === "en" ? "Paste RD-TEST1| code first" : "ابتدا کد RD-TEST1| را وارد کنید", "warn"); return; }
runAction(joinBtn, async function () {
await apiPost("/api/v1/linktest/coordinator/join", { code: code });
openCoordStream();
toast(state.lang === "en" ? "Joined Iran coordinator" : "به تست ایران متصل شد", "ok");
});
});
}
if (copyBtn && !copyBtn._coordBound) {
copyBtn._coordBound = true;
copyBtn.addEventListener("click", function () {
const txt = (_lastCoordSnap && _lastCoordSnap.join_command) || ($("coord-join-cmd") && $("coord-join-cmd").textContent) || "";
if (txt && navigator.clipboard) navigator.clipboard.writeText(txt).then(function () { toast("Copied!", "ok"); });
});
}
if (winBtn && !winBtn._coordBound) {
winBtn._coordBound = true;
winBtn.addEventListener("click", function () {
const best = _lastCoordSnap && _lastCoordSnap.best;
const b = best && (best.best_reverse || best.best_direct);
if (!b) return;
if (typeof switchTab === "function") switchTab("tunnels");
setTimeout(function () {
if (typeof window.rdOpenWinnerTunnel === "function") {
window.rdOpenWinnerTunnel({
protocol: b.protocol,
direction: b.direction,
preset: best.recommended_preset || "balance",
tcp_mss_clamp: best.tcp_mss_clamp || 0
});
} else {
toast((state.lang === "en" ? "Winner ready: " : "تنظیم برنده آماده است: ") + b.protocol + " (" + b.direction + ")", "ok");
}
}, 80);
});
}
apiGet("/api/v1/linktest/coordinator/status").then(function (snap) {
if (snap && snap.phase && snap.phase !== "idle") {
renderCoordSnapshot(snap);
if (!snap.done) openCoordStream();
}
}).catch(function () {});
}
function showRecoveryCodes(codes) {
const box = $("recovery-codes-box");
const grid = $("recovery-codes-grid");
if (!box || !grid) return;
clearEl(grid);
for (const c of (codes || [])) {
grid.appendChild(el("div", { class: "recovery-chip", text: c }));
}
box.classList.remove("hidden");
}
let pairingPollTimer = null;
function openModal(title, bodyNode, footNodes, triggerEl, opts) {
state.lastTrigger = triggerEl || document.activeElement;
if ($("dialog-title")) $("dialog-title").textContent = title;
const bodyEl = $("dialog-body");
const footEl = $("dialog-foot");
const dlgEl = $("dialog-backdrop") && $("dialog-backdrop").querySelector(".dialog");
if (dlgEl) dlgEl.classList.toggle("is-wide", Boolean(opts && opts.wide));
clearEl(bodyEl);
clearEl(footEl);
bodyEl.appendChild(bodyNode);
for (const fn of footNodes) footEl.appendChild(fn);
$("dialog-backdrop").classList.remove("hidden");
$("app-shell").classList.add("is-modal-open");
$("app-shell").setAttribute("inert", "");
const firstInput = bodyEl.querySelector("input:not(:disabled), button:not(:disabled), select:not(:disabled)") || $("dialog-close");
setTimeout(function () { if (firstInput) firstInput.focus(); }, 20);
}
function closeModal() {
if (pairingPollTimer) {
clearInterval(pairingPollTimer);
pairingPollTimer = null;
}
$("dialog-backdrop").classList.add("hidden");
const dlgEl = $("dialog-backdrop") && $("dialog-backdrop").querySelector(".dialog");
if (dlgEl) dlgEl.classList.remove("is-wide");
$("app-shell").classList.remove("is-modal-open");
$("app-shell").removeAttribute("inert");
if (state.lastTrigger && typeof state.lastTrigger.focus === "function") {
state.lastTrigger.focus();
}
}
async function copyToClipboard(text, btn, successLabel) {
try {
if (navigator.clipboard && navigator.clipboard.writeText) {
await navigator.clipboard.writeText(text);
} else {
const ta = document.createElement("textarea");
ta.value = text;
ta.style.position = "fixed";
ta.style.opacity = "0";
document.body.appendChild(ta);
ta.select();
document.execCommand("copy");
document.body.removeChild(ta);
}
if (btn) {
const orig = btn.textContent;
btn.textContent = successLabel || t("copied_btn", "کپی شد");
setTimeout(function () { btn.textContent = orig; }, 1800);
}
} catch (e) {
toast("Clipboard error: " + (e.message || e), "bad");
}
}
function openSetupLinkModal(trigger) {
const ta = el("textarea", {
class: "input mono ltr-val",
rows: "3",
placeholder: "RD-SETUP1|..."
});
const previewBox = el("div", { class: "notice-box hidden" });
const verifyBtn = el("button", { type: "button", class: "btn btn-sm", text: state.lang === "en" ? "Preview" : "بررسی لینک" });
const applyBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: state.lang === "en" ? "Apply Setup" : "تایید و اعمال" });
verifyBtn.onclick = async function () {
const raw = ta.value.trim();
if (!raw) return;
setButtonLoading(verifyBtn, "...");
try {
const res = await apiPost("/api/v1/setup-link/apply", { setup_link: raw, dry_run: true });
const b = (res && res.bundle) || {};
previewBox.className = "notice-box is-ok";
const eps = (b.endpoints || []).join(", ") || "—";
const cdns = (b.backup_cdn || []).join(", ");
previewBox.textContent = "Endpoints: " + eps + (cdns ? " | CDN: " + cdns : "") + (b.pair_code ? " | PairCode: OK" : "");
} catch (e) {
previewBox.className = "notice-box is-bad";
previewBox.textContent = e.message;
} finally {
clearButtonLoading(verifyBtn);
}
};
applyBtn.onclick = async function () {
const raw = ta.value.trim();
if (!raw) return;
setButtonLoading(applyBtn, "...");
try {
const res = await apiPost("/api/v1/setup-link/apply", { setup_link: raw, dry_run: false });
toast(res && res.paired ? (state.lang === "en" ? "Setup applied & paired!" : "لینک تنظیمات و جفت‌سازی اعمال شد") : (state.lang === "en" ? "Setup link applied!" : "لینک تنظیمات اعمال شد"), "ok");
closeModal();
refreshAll();
} catch (e) {
previewBox.className = "notice-box is-bad";
previewBox.textContent = e.message;
} finally {
clearButtonLoading(applyBtn);
}
};
const body = el("div", { class: "stack-gap" },
el("div", { class: "field" }, el("label", { text: "RD-SETUP1|..." }), ta),
el("div", { class: "head-actions" }, verifyBtn),
previewBox
);
openModal(t("qa_paste_setup", "اعمال لینک تنظیمات"), body, [
el("button", { type: "button", class: "btn btn-sm", text: t("close_btn", "بستن"), onclick: closeModal }),
applyBtn
], trigger);
}
function openQuotaModal(trigger) {
const qCfg = (state.quota && state.quota.config) || (state.policy && state.policy.policy && state.policy.policy.quota) || {};
const curGB = Number(qCfg.limit_bytes || 0) > 0 ? (Number(qCfg.limit_bytes) / 1e9).toFixed(1) : "0";
const gbInp = el("input", { type: "number", min: "0", step: "0.5", class: "input mono ltr-val", value: curGB });
const warnInp = el("input", { type: "number", min: "1", max: "100", class: "input mono ltr-val", value: String(qCfg.warn_percent || 80) });
const schedInp = el("input", { type: "text", class: "input mono ltr-val", placeholder: "04:30", value: qCfg.restart_at_utc || "" });
const enfChk = el("input", { type: "checkbox" });
enfChk.checked = Boolean(qCfg.enforce);
const saveBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("save_btn", "ذخیره") });
const resetBtn = el("button", { type: "button", class: "btn btn-sm btn-danger", text: state.lang === "en" ? "Reset Usage" : "صفرکردن مصرف" });
saveBtn.onclick = async function () {
setButtonLoading(saveBtn, "...");
try {
await apiPost("/api/v1/quota/update", {
limit_gb: parseFloat(gbInp.value || "0") || 0,
warn_percent: parseFloat(warnInp.value || "80") || 80,
enforce: enfChk.checked,
restart_at_utc: schedInp.value.trim()
});
toast(state.lang === "en" ? "Quota saved" : "سهمیه ذخیره شد", "ok");
closeModal();
refreshAll();
} catch (e) {
toast(e.message, "bad");
} finally {
clearButtonLoading(saveBtn);
}
};
resetBtn.onclick = async function () {
setButtonLoading(resetBtn, "...");
try {
await apiPost("/api/v1/quota/reset", {});
toast(state.lang === "en" ? "Quota counters reset" : "مصرف سهمیه صفر شد", "ok");
closeModal();
refreshAll();
} catch (e) {
toast(e.message, "bad");
} finally {
clearButtonLoading(resetBtn);
}
};
const body = el("div", { class: "stack-gap" },
el("div", { class: "form-2col" },
el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Limit (GB, 0=unlimited)" : "سقف حجم (GB - صفر=نامحدود)" }), gbInp),
el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Warn At (%)" : "هشدار در درصد (%)" }), warnInp)
),
el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Scheduled Daily Restart (HH:MM UTC)" : "ساعت ری‌استارت روزانه (UTC - مثلاً 04:30)" }), schedInp),
el("label", { class: "scope-chk" }, enfChk, el("span", { text: state.lang === "en" ? "Enforce hard cap when reached" : "محدودکردن ترافیک هنگام تکمیل سقف" }))
);
openModal(t("quota_cfg_btn", "تنظیم سهمیه"), body, [
resetBtn,
el("button", { type: "button", class: "btn btn-sm", text: t("close_btn", "بستن"), onclick: closeModal }),
saveBtn
], trigger);
}
function openRestartModal(trigger) {
const cliCmd = "sudo systemctl restart raah-daro";
const copyCliBtn = el("button", { type: "button", class: "mini-link-btn", text: t("copy_btn", "کپی") });
copyCliBtn.onclick = function () { copyToClipboard(cliCmd, copyCliBtn, t("copied_btn", "کپی شد")); };
const botRestartBtn = el("button", { type: "button", class: "btn btn-sm", text: t("bot_restart_btn", "ری‌استارت ربات تلگرام") });
botRestartBtn.onclick = function () {
runAction(botRestartBtn, async function () {
const d = await apiPost("/api/v1/panel/bot/service", { action: "restart" });
toast(d.message || "Bot restarted", "ok");
});
};
const probeNowBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("refresh_btn", "بروزرسانی و پایش فوری") });
probeNowBtn.onclick = function () {
closeModal();
refreshAll({ showLoading: true });
};
const body = el("div", { class: "stack-gap" },
el("div", { class: "cli-row" },
el("code", { class: "cli-code", text: cliCmd }),
copyCliBtn
),
el("div", { class: "head-actions" }, botRestartBtn)
);
const closeBtn = el("button", { type: "button", class: "btn", text: t("close_btn", "بستن") });
closeBtn.onclick = closeModal;
openModal(t("qa_restart", "راه‌اندازی مجدد"), body, [closeBtn, probeNowBtn], trigger);
}
function openAddMapModal(trigger, prefill) {
const pf = prefill || {};
const inListen = el("input", { id: "map-listen", type: "text", class: "input mono ltr-val", value: pf.listen_addr || "0.0.0.0:443" });
const inTarget = el("input", { id: "map-target", type: "text", class: "input mono ltr-val", value: pf.target_addr || "127.0.0.1:443" });
const selProto = el("select", { id: "map-proto", class: "select-input mono ltr-val" },
el("option", { value: "tcp", text: "TCP" }),
el("option", { value: "udp", text: "UDP" })
);
selProto.value = pf.protocol === "udp" ? "udp" : "tcp";
const inQuotaGB = el("input", { id: "map-quota-gb", type: "number", min: "0", step: "0.5", class: "input mono ltr-val", value: "0", placeholder: "0" });
const inRateMbps = el("input", { id: "map-rate-mbps", type: "number", min: "0", step: "1", class: "input mono ltr-val", value: "0", placeholder: "0" });
const proxySwitch = el("button", {
type: "button",
id: "map-proxy-switch",
class: "switch-btn",
role: "switch",
"aria-checked": pf.proxy_protocol === "v2" ? "true" : "false",
"aria-label": "PROXY v2"
}, el("span", { class: "switch-knob" }));
proxySwitch.onclick = function () {
proxySwitch.setAttribute("aria-checked", proxySwitch.getAttribute("aria-checked") !== "true" ? "true" : "false");
};
const errBox = el("div", { class: "field-error hidden" });
const body = el("div", { class: "stack-gap" },
el("div", { class: "form-2col" },
el("div", { class: "field" }, el("label", { for: "map-listen", text: state.lang === "en" ? "Listen" : "مبدا (Listen)" }), inListen),
el("div", { class: "field" }, el("label", { for: "map-target", text: state.lang === "en" ? "Target" : "مقصد (Target)" }), inTarget)
),
el("div", { class: "field" }, el("label", { for: "map-proto", text: state.lang === "en" ? "Protocol" : "پروتکل" }), selProto),
el("div", { class: "form-2col" },
el("div", { class: "field" }, el("label", { for: "map-quota-gb", text: state.lang === "en" ? "Port Quota (GB, 0=unlimited)" : "سهمیه پورت (GB - صفر=نامحدود)" }), inQuotaGB),
el("div", { class: "field" }, el("label", { for: "map-rate-mbps", text: state.lang === "en" ? "Rate Cap (Mbps, 0=unlimited)" : "سقف سرعت (Mbps - صفر=نامحدود)" }), inRateMbps)
),
el("div", { class: "switch-row" },
el("span", { class: "switch-label", text: "PROXY protocol v2 (TCP)" }),
proxySwitch
),
errBox
);
const cancelBtn = el("button", { type: "button", class: "btn", text: state.lang === "en" ? "Cancel" : "انصراف" });
cancelBtn.onclick = closeModal;
const saveBtn = el("button", { type: "button", class: "btn btn-primary", text: t("save_apply_btn", "ثبت") });
saveBtn.onclick = function () {
const listen = inListen.value.trim();
const target = inTarget.value.trim();
const proto = selProto.value;
const proxyProto = (proto === "tcp" && proxySwitch.getAttribute("aria-checked") === "true") ? "v2" : "none";
const qGB = parseFloat(inQuotaGB.value || "0") || 0;
const rMbps = parseFloat(inRateMbps.value || "0") || 0;
if (!listen || !target) {
errBox.textContent = state.lang === "en" ? "Listen and target required" : "مبدا و مقصد الزامی است";
errBox.classList.remove("hidden");
return;
}
saveBtn.disabled = true;
apiPost("/api/v1/mappings/add", {
listen_addr: listen,
target_addr: target,
protocol: proto,
proxy_protocol: proxyProto,
quota_bytes: qGB > 0 ? Math.round(qGB * 1e9) : 0,
rate_limit_mbps: rMbps > 0 ? rMbps : 0
}).then(function (res) {
closeModal();
toast(res && res.hot_applied ? "Active" : "Saved", "ok");
return refreshAll();
}).catch(function (err) {
errBox.textContent = err.message;
errBox.classList.remove("hidden");
}).finally(function () {
saveBtn.disabled = false;
});
};
openModal(t("add_port_btn", "+ افزودن پورت"), body, [cancelBtn, saveBtn], trigger);
}
function openMappingLimitsModal(entry, trigger) {
const r = (entry && entry.rule) || {};
const curGB = Number(r.quota_bytes || 0) > 0 ? (Number(r.quota_bytes) / 1e9).toFixed(2) : "0";
const gbInp = el("input", { type: "number", min: "0", step: "0.5", class: "input mono ltr-val", value: curGB });
const rateInp = el("input", { type: "number", min: "0", step: "1", class: "input mono ltr-val", value: String(r.rate_limit_mbps || 0) });
const resetChk = el("input", { type: "checkbox" });
const saveBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("save_btn", "ذخیره") });
saveBtn.onclick = async function () {
setButtonLoading(saveBtn, "...");
try {
const qGB = parseFloat(gbInp.value || "0") || 0;
const rMbps = parseFloat(rateInp.value || "0") || 0;
await apiPost("/api/v1/mappings/limits", {
id: r.id,
quota_bytes: qGB > 0 ? Math.round(qGB * 1e9) : 0,
rate_limit_mbps: rMbps > 0 ? rMbps : 0,
reset_usage: resetChk.checked
});
toast(state.lang === "en" ? "Port limits updated" : "محدودیت پورت ذخیره شد", "ok");
closeModal();
refreshAll();
} catch (err) {
toast(err.message, "bad");
} finally {
clearButtonLoading(saveBtn);
}
};
const body = el("div", { class: "stack-gap" },
el("div", { class: "kv-banner mono ltr-val", text: (r.listen_addr || "-") + " -> " + (r.target_addr || "-") }),
el("div", { class: "form-2col" },
el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Port Quota (GB, 0=unlimited)" : "سهمیه حجم (GB)" }), gbInp),
el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Rate Limit (Mbps, 0=unlimited)" : "سقف سرعت (Mbps)" }), rateInp)
),
el("label", { class: "scope-chk" }, resetChk, el("span", { text: state.lang === "en" ? "Reset accumulated port usage" : "صفرکردن مصرف فعلی این پورت" }))
);
openModal(state.lang === "en" ? "Port Quota & Rate" : "سهمیه و سرعت پورت", body, [
el("button", { type: "button", class: "btn btn-sm", text: t("close_btn", "بستن"), onclick: closeModal }),
saveBtn
], trigger);
}
async function open3xuiModal(trigger) {
const wrap = el("div", { class: "stack-gap" },
el("div", { class: "inline-loading-bar", role: "status" },
el("span", { class: "spinner-sm", "aria-hidden": "true" }),
el("span", { text: "Scanning Xray / 3x-ui..." })
)
);
const closeBtn = el("button", { type: "button", class: "btn", text: t("close_btn", "بستن") });
closeBtn.onclick = closeModal;
openModal(t("sync_xui_btn", "همگام‌سازی Xray / 3x-ui"), wrap, [closeBtn], trigger, { wide: true });
try {
const res = await apiGet("/api/v1/integrate/discover");
if ($("dialog-backdrop").classList.contains("hidden")) return;
clearEl(wrap);
const suggestions = (res && res.suggestions) || [];
if (suggestions.length === 0) {
wrap.appendChild(el("div", { class: "code-snippet", text: "sudo raah-daro integrate discover --xray-config /usr/local/x-ui/bin/config.json" }));
return;
}
const existingKeys = new Set();
for (const m of ((state.mappings && state.mappings.mappings) || [])) {
const mr = m.rule || {};
if (mr.listen_addr) {
existingKeys.add(String(mr.protocol || "tcp").toLowerCase() + "|" + String(mr.listen_addr).toLowerCase());
}
}
const items = suggestions.map(function (s, idx) {
const rule = s.rule || {};
const proto = String(rule.protocol || "tcp").toLowerCase() || "tcp";
const key = proto + "|" + String(rule.listen_addr || "").toLowerCase();
const isSkipped = s.action === "skip" || !rule.listen_addr || !rule.target_addr;
const isExisting = s.action === "already_mapped" || existingKeys.has(key);
const selectable = !isSkipped && !isExisting;
return { idx: idx, s: s, rule: rule, proto: proto, isSkipped: isSkipped, isExisting: isExisting, selectable: selectable, checked: selectable && state.controlsEnabled };
});
const selectableItems = items.filter(function (it) { return it.selectable; });
const countBadge = el("span", { class: "badge badge-info", text: "" });
const selectAllCb = el("input", { type: "checkbox", class: "discover-check", id: "discover-select-all" });
selectAllCb.disabled = !state.controlsEnabled || selectableItems.length === 0;
let forceTCPProxyV2 = false;
const proxySwitch = el("button", {
type: "button",
class: "switch-btn",
role: "switch",
"aria-checked": "false",
"aria-label": "Force PROXY v2"
}, el("span", { class: "switch-knob" }));
proxySwitch.disabled = !state.controlsEnabled || selectableItems.length === 0;
proxySwitch.onclick = function () {
forceTCPProxyV2 = !forceTCPProxyV2;
proxySwitch.setAttribute("aria-checked", forceTCPProxyV2 ? "true" : "false");
};
const errBox = el("div", { class: "field-error hidden" });
const submitBtn = el("button", { type: "button", class: "btn btn-primary ctrl-need", text: t("save_apply_btn", "ثبت") });
const updateSummary = function () {
const cnt = selectableItems.filter(function (it) { return it.checked; }).length;
countBadge.textContent = cnt + " / " + selectableItems.length;
selectAllCb.checked = selectableItems.length > 0 && cnt === selectableItems.length;
submitBtn.disabled = !state.controlsEnabled || cnt === 0;
};
const listEl = el("div", { class: "discover-list" });
for (const it of items) {
const cbId = "discover-item-" + it.idx;
const cb = el("input", { type: "checkbox", class: "discover-check", id: cbId });
cb.checked = it.checked;
cb.disabled = !state.controlsEnabled || !it.selectable;
const itemRow = el("div", { class: "discover-item" + (it.checked ? " is-selected" : "") + (!it.selectable ? " is-disabled" : "") },
el("label", { class: "discover-item-label", for: cbId },
cb,
el("div", { class: "discover-item-body" },
el("div", { class: "discover-item-title" },
el("span", { text: it.s.inbound_ref || ("#" + (it.idx + 1)) }),
el("span", { class: "badge badge-muted mono ltr-val", text: it.proto.toUpperCase() }),
it.isExisting ? el("span", { class: "badge badge-ok", text: "Mapped" }) : null,
it.isSkipped ? el("span", { class: "badge badge-warn", text: "Skip" }) : null
),
el("div", { class: "discover-item-meta mono ltr-val", text: (it.rule.listen_addr || "-") + " -> " + (it.rule.target_addr || "-") })
)
)
);
cb.addEventListener("change", function () {
it.checked = cb.checked;
itemRow.classList.toggle("is-selected", it.checked);
updateSummary();
});
it._cb = cb;
it._row = itemRow;
listEl.appendChild(itemRow);
}
selectAllCb.addEventListener("change", function () {
for (const it of selectableItems) {
it.checked = selectAllCb.checked;
if (it._cb) it._cb.checked = selectAllCb.checked;
if (it._row) it._row.classList.toggle("is-selected", selectAllCb.checked);
}
updateSummary();
});
wrap.append(
el("div", { class: "discover-toolbar" },
el("label", { class: "check-label", for: "discover-select-all" }, selectAllCb, el("span", { text: state.lang === "en" ? "Select All" : "انتخاب همه" })),
countBadge
),
el("div", { class: "switch-row" }, el("span", { class: "switch-label", text: "PROXY v2 (TCP)" }), proxySwitch),
listEl,
errBox
);
submitBtn.onclick = function () {
const chosen = selectableItems.filter(function (it) { return it.checked; });
if (chosen.length === 0) return;
const rulesPayload = chosen.map(function (it) {
let proxyProto = it.rule.proxy_protocol || "none";
if (it.proto === "udp") proxyProto = "none";
else if (forceTCPProxyV2) proxyProto = "v2";
return {
listen_addr: it.rule.listen_addr,
target_addr: it.rule.target_addr,
protocol: it.proto,
proxy_protocol: proxyProto
};
});
submitBtn.disabled = true;
apiPost("/api/v1/mappings/batch", { rules: rulesPayload }).then(function (batchRes) {
closeModal();
toast((batchRes && batchRes.added_count || rulesPayload.length) + " rules applied", "ok");
return refreshAll();
}).catch(function (err) {
errBox.textContent = err.message;
errBox.classList.remove("hidden");
updateSummary();
});
};
const footEl = $("dialog-foot");
if (footEl) {
clearEl(footEl);
footEl.append(closeBtn, submitBtn);
}
updateSummary();
} catch (err) {
if ($("dialog-backdrop").classList.contains("hidden")) return;
clearEl(wrap);
wrap.appendChild(el("div", { class: "inline-error", text: err.message }));
}
}
async function openPairModal(trigger) {
if (pairingPollTimer) {
clearInterval(pairingPollTimer);
pairingPollTimer = null;
}
const wrap = el("div", { class: "stack-gap" },
el("div", { class: "inline-loading-bar" }, el("span", { class: "spinner-sm" }), el("span", { text: "Loading node info..." }))
);
const closeBtn = el("button", { type: "button", class: "btn", text: t("close_btn", "بستن") });
closeBtn.onclick = closeModal;
openModal(t("pair_center_btn", "مرکز جفت‌سازی"), wrap, [closeBtn], trigger, { wide: true });
let info;
try {
info = await apiGet("/api/v1/pair/info");
state.pairInfo = info;
} catch (e) {
clearEl(wrap);
wrap.appendChild(el("div", { class: "inline-error", text: e.message || e }));
return;
}
clearEl(wrap);
const fpWrap = el("span", { class: "secret-inline" });
renderMaskedSecret(fpWrap, shortFingerprint(info.fingerprint), info.fingerprint || "-", info.fingerprint || "-");
wrap.appendChild(el("div", { class: "kv-banner" },
el("div", { class: "head-actions" },
el("strong", { class: "mono ltr-val", text: info.node_id }),
el("span", { class: "badge badge-info", text: roleLabel(info.role) })
),
fpWrap
));
const tabListen = el("button", { type: "button", class: "subpill", role: "tab", "aria-selected": "true", text: state.lang === "en" ? "Listen (Issue Code)" : "صدور کد" });
const tabJoin = el("button", { type: "button", class: "subpill", role: "tab", "aria-selected": "false", text: state.lang === "en" ? "Join (Enter Code)" : "اتصال با کد" });
wrap.appendChild(el("div", { class: "subpills" }, tabListen, tabJoin));
const bodyArea = el("div", { class: "stack-gap" });
wrap.appendChild(bodyArea);
function renderListen() {
tabListen.setAttribute("aria-selected", "true");
tabJoin.setAttribute("aria-selected", "false");
clearEl(bodyArea);
const pubInp = el("input", { type: "text", class: "input mono ltr-val", value: info.public_hint ? (info.public_hint + ":8443") : "0.0.0.0:8443", placeholder: "203.0.113.10:8443" });
const bindInp = el("input", { type: "text", class: "input mono ltr-val", value: "0.0.0.0:8443" });
const startBtn = el("button", { type: "button", class: "btn btn-primary", text: state.lang === "en" ? "Generate RD1 Code" : "صدور کد جفت‌سازی" });
const activeArea = el("div", { class: "stack-gap hidden" });
bodyArea.append(
el("div", { class: "form-2col" },
el("div", { class: "field" }, el("label", { text: "Public Host:Port" }), pubInp),
el("div", { class: "field" }, el("label", { text: "Bind" }), bindInp)
),
el("div", { class: "head-actions" }, startBtn),
activeArea
);
function showSession(sess) {
activeArea.classList.remove("hidden");
clearEl(activeArea);
const cpBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("copy_btn", "کپی") });
cpBtn.onclick = function () { copyToClipboard(sess.code, cpBtn, t("copied_btn", "کپی شد")); };
const cancelBtn = el("button", { type: "button", class: "btn btn-sm btn-danger", text: state.lang === "en" ? "Cancel" : "توقف" });
cancelBtn.onclick = async function () {
await apiPost("/api/v1/pair/cancel", {}).catch(function () {});
activeArea.classList.add("hidden");
startBtn.disabled = false;
};
activeArea.append(
el("div", { class: "code-snippet", text: sess.code }),
sess.qr_data_uri ? el("div", { class: "qr-wrap" }, el("div", { class: "qr-frame" }, el("img", { src: sess.qr_data_uri, alt: "QR" }))) : null,
el("div", { class: "head-actions" }, cpBtn, cancelBtn)
);
if (pairingPollTimer) clearInterval(pairingPollTimer);
pairingPollTimer = setInterval(async function () {
try {
const st = await apiGet("/api/v1/pair/status");
if (!st.active && st.status === "paired") {
clearInterval(pairingPollTimer);
pairingPollTimer = null;
toast("Paired!", "ok");
closeModal();
refreshAll();
}
} catch (_) {}
}, 1800);
}
if (info.active_listener && info.active_code) {
startBtn.disabled = true;
showSession({ code: info.active_code, qr_data_uri: info.active_qr });
}
startBtn.onclick = async function () {
setButtonLoading(startBtn, "...");
try {
const res = await apiPost("/api/v1/pair/listen", {
public: pubInp.value.trim(),
bind: bindInp.value.trim(),
ttl_seconds: 600
});
clearButtonLoading(startBtn);
startBtn.disabled = true;
showSession(res);
refreshAll();
} catch (e) {
clearButtonLoading(startBtn);
toast(e.message, "bad");
}
};
}
function renderJoin() {
if (pairingPollTimer) { clearInterval(pairingPollTimer); pairingPollTimer = null; }
tabListen.setAttribute("aria-selected", "false");
tabJoin.setAttribute("aria-selected", "true");
clearEl(bodyArea);
const codeInp = el("textarea", { class: "input mono ltr-val", rows: "3", placeholder: "RD1-..." });
const decodeBtn = el("button", { type: "button", class: "btn btn-sm", text: state.lang === "en" ? "Verify" : "بررسی" });
const joinBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: state.lang === "en" ? "Pair Now" : "اتصال" });
const outBox = el("div", { class: "notice-box hidden" });
decodeBtn.onclick = async function () {
const raw = codeInp.value.trim();
if (!raw) return;
setButtonLoading(decodeBtn, "...");
try {
const d = await apiPost("/api/v1/pair/decode", { code: raw });
outBox.className = "notice-box " + (d.expired ? "is-warn" : "is-ok");
outBox.textContent = d.address + " (" + shortFingerprint(d.fingerprint) + ")";
} catch (e) {
outBox.className = "notice-box is-bad";
outBox.textContent = e.message;
} finally {
clearButtonLoading(decodeBtn);
}
};
joinBtn.onclick = async function () {
const raw = codeInp.value.trim();
if (!raw) return;
setButtonLoading(joinBtn, "...");
try {
await apiPost("/api/v1/pair/join", { code: raw, timeout_seconds: 20 });
toast("Paired!", "ok");
closeModal();
refreshAll();
} catch (e) {
outBox.className = "notice-box is-bad";
outBox.textContent = e.message;
} finally {
clearButtonLoading(joinBtn);
}
};
bodyArea.append(
el("div", { class: "field" }, el("label", { text: "RD1-... Code" }), codeInp),
el("div", { class: "head-actions" }, decodeBtn, joinBtn),
outBox
);
}
tabListen.onclick = renderListen;
tabJoin.onclick = renderJoin;
renderListen();
}
function openRevokeConfirm(nodeID, trigger) {
openConfirmModal({
title: t("delete_btn", "حذف"),
message: state.lang === "en" ? "Revoke peer and close sessions?" : "دسترسی این همتا لغو شود؟",
code: nodeID,
confirmLabel: t("delete_btn", "حذف"),
trigger: trigger,
onConfirm: function () {
runAction(trigger, async function () {
await apiPost("/api/v1/peers/remove", { node_id: nodeID });
toast("Peer removed", "warn");
});
}
});
}
function bindEvents() {
bindOverviewTools();
document.querySelectorAll('.nav-item[role="tab"], .mtab-btn[role="tab"]').forEach(function (btn) {
btn.addEventListener("click", function () { setTab(btn.getAttribute("data-tab")); });
});
document.querySelectorAll(".subpill[data-subtab]").forEach(function (btn) {
btn.addEventListener("click", function () { setManageSubtab(btn.getAttribute("data-subtab")); });
});
document.querySelectorAll('[role="tablist"]').forEach(function (list) {
list.addEventListener("keydown", function (e) {
if (e.key !== "ArrowLeft" && e.key !== "ArrowRight" && e.key !== "Home" && e.key !== "End") return;
const tabs = Array.from(list.querySelectorAll('[role="tab"]'));
const cur = tabs.indexOf(document.activeElement);
if (cur === -1 || tabs.length === 0) return;
e.preventDefault();
const rtl = document.documentElement.dir === "rtl";
let next = cur;
if (e.key === "Home") next = 0;
else if (e.key === "End") next = tabs.length - 1;
else if ((e.key === "ArrowRight" && !rtl) || (e.key === "ArrowLeft" && rtl)) next = (cur + 1) % tabs.length;
else next = (cur - 1 + tabs.length) % tabs.length;
tabs[next].focus();
tabs[next].click();
});
});
document.addEventListener("click", function (e) {
const jump = e.target.closest("[data-jump]");
if (jump) {
setTab(jump.getAttribute("data-jump"));
return;
}
const modeBtn = e.target.closest(".seg-btn");
if (modeBtn && !modeBtn.disabled) {
const mode = modeBtn.getAttribute("data-mode");
runAction(modeBtn, async function () {
await apiPost("/api/v1/policy/mode", { mode: mode });
toast("Policy: " + mode, "ok");
});
}
});
const toggleTheme = function () { setTheme(state.theme === "dark" ? "light" : "dark"); };
const toggleLang = function () { setLanguage(state.lang === "fa" ? "en" : "fa"); };
if ($("btn-theme")) $("btn-theme").onclick = toggleTheme;
if ($("btn-theme-mob")) $("btn-theme-mob").onclick = toggleTheme;
if ($("btn-login-theme")) $("btn-login-theme").onclick = toggleTheme;
if ($("btn-lang")) $("btn-lang").onclick = toggleLang;
if ($("btn-lang-mob")) $("btn-lang-mob").onclick = toggleLang;
if ($("btn-login-lang")) $("btn-login-lang").onclick = toggleLang;
if ($("btn-login-pass-eye")) {
$("btn-login-pass-eye").onclick = function () {
const inp = $("login-password");
if (inp) inp.type = inp.type === "password" ? "text" : "password";
};
}
if ($("login-form")) $("login-form").addEventListener("submit", handleLoginSubmit);
if ($("btn-passkey-signin")) $("btn-passkey-signin").addEventListener("click", handlePasskeySignIn);
if ($("btn-logout")) $("btn-logout").addEventListener("click", handleLogout);
if ($("btn-logout-mob")) $("btn-logout-mob").addEventListener("click", handleLogout);
if ($("btn-refresh-now")) {
$("btn-refresh-now").addEventListener("click", function () {
runAction(this, async function () {}, "...");
});
}
if ($("btn-global-retry")) {
$("btn-global-retry").addEventListener("click", function () { refreshAll({ showLoading: true }); });
}
if ($("btn-goto-security")) {
$("btn-goto-security").addEventListener("click", function () {
setManageSubtab("security");
setTab("manage");
});
}
if ($("btn-live-toggle")) {
$("btn-live-toggle").addEventListener("click", function () {
state.paused = !state.paused;
this.setAttribute("aria-pressed", state.paused ? "true" : "false");
const span = $("live-text") && $("live-text").querySelector("[data-i18n]");
if (span) span.textContent = state.paused ? t("paused_label", "متوقف") : t("live_label", "زنده");
renderOverview();
});
}
if ($("btn-ov-copy-pair")) {
$("btn-ov-copy-pair").addEventListener("click", function () { handleQuickCopyPair(this); });
}
if ($("btn-ov-copy-setup")) {
$("btn-ov-copy-setup").addEventListener("click", function () { handleQuickCopySetup(this); });
}
if ($("btn-ov-paste-setup")) {
$("btn-ov-paste-setup").addEventListener("click", function () { openSetupLinkModal(this); });
}
if ($("btn-ov-quota")) {
$("btn-ov-quota").addEventListener("click", function () { openQuotaModal(this); });
}
if ($("btn-ov-drain")) {
$("btn-ov-drain").addEventListener("click", function () { handleQuickDrain(this); });
}
if ($("btn-ov-restart")) {
$("btn-ov-restart").addEventListener("click", function () { openRestartModal(this); });
}
if ($("btn-ov-probe-net")) {
$("btn-ov-probe-net").addEventListener("click", function () {
const b = this;
runAction(b, async function () {
const tel = await apiGet("/api/v1/ops/telemetry?probe=1");
if (tel) {
state.opsTelemetry = tel;
state.netProbes = tel.net_probes || [];
}
toast(state.lang === "en" ? "Open-internet check finished" : "بررسی دسترسی اینترنت آزاد انجام شد", "ok");
});
});
}
document.querySelectorAll("#lt-preset-group .preset-card").forEach(function (btn) {
btn.addEventListener("click", function () {
state.ltMode = btn.getAttribute("data-mode") || "quick";
document.querySelectorAll("#lt-preset-group .preset-card").forEach(function (other) {
other.setAttribute("aria-pressed", other === btn ? "true" : "false");
});
});
});
if ($("btn-cancel-linktest")) {
$("btn-cancel-linktest").addEventListener("click", function () { cancelLinkTestJob(); });
}
if ($("btn-lt-apply-best")) {
$("btn-lt-apply-best").addEventListener("click", function () {
const bs = state.linktestReport && state.linktestReport.best_settings;
if (bs && bs.protocol) applyLinktestCarrier(bs.protocol, this);
});
}
if ($("btn-ops-tune")) {
$("btn-ops-tune").addEventListener("click", function () {
runAction(this, async function () {
const res = await apiPost("/api/v1/ops/tune", { dry_run: false });
toast((state.lang === "en" ? "Kernel tuned: " : "بهینه‌سازی کرنل اعمال شد: ") + (res && res.applied ? res.applied : 0), "ok");
});
});
}
if ($("btn-ops-clock-sync")) {
$("btn-ops-clock-sync").addEventListener("click", function () {
runAction(this, async function () {
const res = await apiPost("/api/v1/ops/clock-sync", { apply: true });
const skew = res && res.clock_skew_sec != null ? res.clock_skew_sec : 0;
toast((state.lang === "en" ? "Clock checked (skew " : "ساعت بررسی شد (اختلاف ") + skew + "s)", "ok");
});
});
}
if ($("btn-lt-serve-start")) {
$("btn-lt-serve-start").addEventListener("click", function () { startLinkTestServer(this); });
}
if ($("btn-lt-serve-stop")) {
$("btn-lt-serve-stop").addEventListener("click", function () { stopLinkTestServer(this); });
}
if ($("btn-lt-serve-copy")) {
$("btn-lt-serve-copy").addEventListener("click", function () {
const txt = ($("lt-serve-code") && $("lt-serve-code").textContent || "").trim();
if (txt && txt !== "—") copyText(txt, this);
});
}
if ($("lt-token")) {
$("lt-token").addEventListener("input", function () {
applyPastedLinktestCode(this.value);
});
}
if ($("linktest-form")) $("linktest-form").addEventListener("submit", handleLinkTestSubmit);
bindSpoofReview();
if (typeof bindLocalProxyControls === "function") bindLocalProxyControls();
if (typeof initCoordinatorUI === "function") initCoordinatorUI();
if ($("btn-start-speedtest")) $("btn-start-speedtest").addEventListener("click", runSpeedTest);
if ($("btn-save-fallback")) {
$("btn-save-fallback").addEventListener("click", function () {
const eps = ($("fb-endpoints") && $("fb-endpoints").value || "")
.split(",").map(function (x) { return x.trim(); }).filter(Boolean);
const en = Boolean($("fb-enabled") && $("fb-enabled").checked);
runAction(this, async function () {
await apiPost("/api/v1/policy/fallback", { enabled: en, backup_endpoints: eps });
toast(state.lang === "en" ? "CDN fallback saved" : "تنظیمات پشتیبان CDN ذخیره شد", "ok");
});
});
}
if ($("btn-unpin-all")) {
$("btn-unpin-all").addEventListener("click", function () {
runAction(this, async function () {
await apiPost("/api/v1/policy/pin", { unpin: true });
toast("Unpinned", "ok");
});
});
}
if ($("btn-add-map")) $("btn-add-map").addEventListener("click", function () { openAddMapModal(this); });
if ($("btn-scan-3xui")) $("btn-scan-3xui").addEventListener("click", function () { open3xuiModal(this); });
if ($("btn-open-pair")) $("btn-open-pair").addEventListener("click", function () { openPairModal(this); });
if ($("btn-run-doctor")) {
$("btn-run-doctor").addEventListener("click", function () {
runAction(this, async function () { toast("Doctor refreshed", "ok"); });
});
}
if ($("log-filter")) {
$("log-filter").addEventListener("change", function () {
state.logFilter = this.value;
renderLogEntries();
});
}
if ($("btn-clear-logs")) {
$("btn-clear-logs").addEventListener("click", function () {
state.logs = [];
renderLogEntries();
});
}
if ($("dialog-close")) $("dialog-close").addEventListener("click", closeModal);
if ($("dialog-backdrop")) {
$("dialog-backdrop").addEventListener("click", function (e) {
if (e.target === $("dialog-backdrop")) closeModal();
});
}
document.addEventListener("keydown", function (e) {
if (e.key === "Escape" && $("dialog-backdrop") && !$("dialog-backdrop").classList.contains("hidden")) {
closeModal();
}
});
if ($("set-tls-mode")) {
$("set-tls-mode").addEventListener("change", function () { toggleCustomTLSFields(this.value); });
}
if ($("set-controls-switch")) {
$("set-controls-switch").addEventListener("click", function () {
this.setAttribute("aria-checked", this.getAttribute("aria-checked") !== "true" ? "true" : "false");
});
}
if ($("btn-toggle-base-path")) {
$("btn-toggle-base-path").addEventListener("click", function () {
const inp = $("set-base-path");
if (!inp) return;
const showing = inp.type === "text";
inp.type = showing ? "password" : "text";
this.textContent = showing ? t("show_btn", "نمایش") : t("hide_btn", "مخفی");
this.setAttribute("aria-pressed", showing ? "false" : "true");
});
}
function submitSettings(extra) {
const btn = $("btn-save-panel-settings");
setButtonLoading(btn, "...");
const payload = Object.assign({
listen_addr: $("set-listen-addr").value.trim(),
base_path: $("set-base-path").value.trim(),
tls_mode: $("set-tls-mode").value,
tls_cert_path: $("set-tls-cert").value.trim(),
tls_key_path: $("set-tls-key").value.trim(),
controls_enabled: $("set-controls-switch").getAttribute("aria-checked") === "true"
}, extra || {});
apiPost("/api/v1/panel/settings", payload).then(function (res) {
renderSettingsView(res);
if (res && res.redirect_url && (res.redirect_url !== (window.location.origin + window.location.pathname))) {
setTimeout(function () { window.location.assign(res.redirect_url); }, 650);
return;
}
toast("Saved", "ok");
return refreshAll();
}).catch(function (err) {
toast(err.message, "bad");
}).finally(function () {
clearButtonLoading(btn);
});
}
if ($("btn-save-panel-settings")) $("btn-save-panel-settings").addEventListener("click", function () { submitSettings({}); });
if ($("btn-rand-port")) $("btn-rand-port").addEventListener("click", function () { submitSettings({ generate_random_port: true }); });
if ($("btn-rand-path")) $("btn-rand-path").addEventListener("click", function () { submitSettings({ generate_random_path: true }); });
if ($("btn-apply-domain")) $("btn-apply-domain").addEventListener("click", applyDomain);
if ($("btn-save-credentials")) {
$("btn-save-credentials").addEventListener("click", function () {
const btn = this;
setButtonLoading(btn, "...");
apiPost("/api/v1/panel/credentials", {
current_password: $("cred-current-pass").value,
username: $("cred-username").value.trim(),
new_password: $("cred-new-pass").value
}).then(function () {
$("cred-current-pass").value = "";
$("cred-new-pass").value = "";
toast("Updated", "ok");
return loadManageData();
}).catch(function (err) {
toast(err.message, "bad");
}).finally(function () {
clearButtonLoading(btn);
});
});
}
if ($("btn-totp-setup")) {
$("btn-totp-setup").addEventListener("click", function () {
const btn = this;
setButtonLoading(btn, "...");
apiPost("/api/v1/panel/totp/setup", {}).then(function (res) {
state.pendingTOTPSecret = res.secret || "";
$("totp-qr-img").src = res.qr_svg_data_uri || "";
$("totp-secret-text").textContent = res.secret || "";
$("totp-wizard").classList.remove("hidden");
}).catch(function (err) {
toast(err.message, "bad");
}).finally(function () {
clearButtonLoading(btn);
});
});
}
if ($("btn-totp-enable")) {
$("btn-totp-enable").addEventListener("click", function () {
const code = ($("totp-verify-code").value || "").trim();
if (!state.pendingTOTPSecret || !code) return;
const btn = this;
setButtonLoading(btn, "...");
apiPost("/api/v1/panel/totp/enable", { secret: state.pendingTOTPSecret, code: code }).then(function (res) {
$("totp-wizard").classList.add("hidden");
$("totp-verify-code").value = "";
state.pendingTOTPSecret = "";
if (res && res.recovery_codes) showRecoveryCodes(res.recovery_codes);
toast("2FA Enabled", "ok");
return loadManageData();
}).catch(function (err) {
toast(err.message, "bad");
}).finally(function () {
clearButtonLoading(btn);
});
});
}
if ($("btn-regen-recovery")) {
$("btn-regen-recovery").addEventListener("click", function () {
const btn = this;
openConfirmModal({
title: t("regen_rec_btn", "تولید مجدد کد"),
message: "Generate 8 new recovery codes?",
confirmLabel: t("regen_rec_btn", "تولید"),
btnClass: "btn-primary",
trigger: btn,
onConfirm: function () {
setButtonLoading(btn, "...");
apiPost("/api/v1/panel/recovery/regenerate", {}).then(function (res) {
if (res && res.recovery_codes) showRecoveryCodes(res.recovery_codes);
return loadManageData();
}).catch(function (err) {
toast(err.message, "bad");
}).finally(function () {
clearButtonLoading(btn);
});
}
});
});
}
if ($("btn-totp-disable")) {
$("btn-totp-disable").addEventListener("click", function () {
const pass = $("totp-disable-pass").value;
if (!pass) { toast("Password required", "warn"); return; }
const btn = this;
openConfirmModal({
title: t("disable_2fa_btn", "غیرفعال‌سازی 2FA"),
message: "Disable TOTP 2FA?",
confirmLabel: t("disable_2fa_btn", "غیرفعال‌سازی"),
trigger: btn,
onConfirm: function () {
setButtonLoading(btn, "...");
apiPost("/api/v1/panel/totp/disable", { password: pass }).then(function () {
$("totp-disable-pass").value = "";
$("recovery-codes-box").classList.add("hidden");
toast("2FA Disabled", "warn");
return loadManageData();
}).catch(function (err) {
toast(err.message, "bad");
}).finally(function () {
clearButtonLoading(btn);
});
}
});
});
}
if ($("btn-pk-enroll")) {
$("btn-pk-enroll").addEventListener("click", function () {
if (!window.PublicKeyCredential) return;
const label = ($("pk-label-input").value || "").trim() || "Passkey";
const btn = this;
setButtonLoading(btn, "...");
apiPost("/api/v1/panel/passkeys/register/options", { label: label }).then(async function (opts) {
const publicKey = {
challenge: b64urlToBuf(opts.challenge),
rp: opts.rp,
user: { id: b64urlToBuf(opts.user.id), name: opts.user.name, displayName: opts.user.displayName },
pubKeyCredParams: opts.pubKeyCredParams,
timeout: opts.timeout || 180000,
attestation: opts.attestation || "none",
authenticatorSelection: opts.authenticatorSelection,
excludeCredentials: (opts.excludeCredentials || []).map(function (c) { return { type: c.type || "public-key", id: b64urlToBuf(c.id) }; })
};
const cred = await navigator.credentials.create({ publicKey: publicKey });
if (!cred) throw new Error("Cancelled");
await apiPost("/api/v1/panel/passkeys/register/finish", {
id: cred.id,
rawId: bufToB64url(cred.rawId),
type: cred.type,
label: label,
response: { clientDataJSON: bufToB64url(cred.response.clientDataJSON), attestationObject: bufToB64url(cred.response.attestationObject) }
});
$("pk-label-input").value = "";
toast("Passkey enrolled", "ok");
return loadManageData();
}).catch(function (err) {
toast(err.message, "bad");
}).finally(function () {
clearButtonLoading(btn);
});
});
}
if ($("btn-save-bot")) $("btn-save-bot").addEventListener("click", saveBotConfig);
if ($("btn-test-bot")) $("btn-test-bot").addEventListener("click", testBotAlert);
if ($("btn-restart-bot")) $("btn-restart-bot").addEventListener("click", restartBotService);
if ($("btn-bot-token-eye")) {
$("btn-bot-token-eye").addEventListener("click", function () {
const inp = $("bot-token-input");
if (inp) inp.type = inp.type === "password" ? "text" : "password";
});
}
}
try {
const savedTheme = localStorage.getItem(THEME_KEY);
setTheme(savedTheme === "light" ? "light" : "dark");
} catch (_) {
setTheme("dark");
}
try {
const savedLang = localStorage.getItem(LANG_KEY);
setLanguage(savedLang === "en" ? "en" : "fa");
} catch (_) {
setLanguage("fa");
}
bindEvents();
initAuthSession();
function spoofText(english, persian) {
return state.lang === "en" ? english : persian;
}
function spoofCandidates() {
return ($("lt-spoof-candidates")?.value || "").split(",").map(x => x.trim()).filter(Boolean);
}
function spoofCoverageLabel(coverage) {
const number = new Intl.NumberFormat(state.lang === "en" ? "en" : "fa");
const value = key => number.format(coverage[key]);
if (coverage.requested_ipv4 == null) {
return spoofText(
"Auto selection · " + value("tested") + " tested · active limit " + value("active_limit"),
"انتخاب خودکار · " + value("tested") + " آزموده · سقف آزمون فعال " + value("active_limit")
);
}
return [
value("requested_ipv4") + spoofText(" unique IPv4 addresses", " آدرس یکتای IPv4"),
value("candidate_ipv4") + spoofText(" candidates", " نامزد آزمون"),
value("tested") + spoofText(" tested", " آزموده"),
value("untested_ipv4") + spoofText(" untested in range", " آزمون‌نشده در رنج"),
spoofText("active limit ", "سقف آزمون فعال ") + value("active_limit")
].join(" · ");
}
function spoofPreviewLabel(coverage) {
if (coverage.requested_ipv4 == null) return spoofCoverageLabel(coverage);
const number = new Intl.NumberFormat(state.lang === "en" ? "en" : "fa");
const total = number.format(coverage.requested_ipv4);
const candidates = number.format(coverage.candidate_ipv4);
const limit = number.format(coverage.active_limit);
return spoofText(
"Offline preview · " + total + " unique addresses · " + candidates + " candidates · active limit " + limit,
"پیش‌نمایش آفلاین · " + total + " آدرس یکتا · " + candidates + " نامزد · سقف آزمون فعال " + limit
);
}
function setSpoofLine(id, text) {
const node = $(id);
node.textContent = text;
node.classList.toggle("hidden", !text);
}
function spoofReference(target) {
const report = state.linktestReport;
if (!report?.done || !report.started_at ||
String(report.target_host || "").trim().toLowerCase() !== target.trim().toLowerCase()) {
return null;
}
const carriers = (report.results || []).filter(row =>
row.protocol === "tcp-tls" || row.protocol === "wss-tls"
).map(row => ({
protocol: row.protocol,
upload: row.upload?.status || "NOT_RUN",
download: row.download?.status || "NOT_RUN"
}));
return carriers.length ? { started_at: report.started_at, carriers: carriers } : null;
}
function renderSpoofReview() {
const report = state.spoofReport;
const box = $("lt-spoof-results");
const summary = $("lt-spoof-summary");
if (!box || !summary) return;
clearEl(box);
clearEl(summary);
box.classList.toggle("hidden", !report?.results?.length);
summary.classList.toggle("hidden", !report);
$("btn-spoof-download").classList.toggle("hidden", !report);
$("btn-apply-spoof").classList.toggle("hidden", !report?.recommended_csv);
if (!report) return;
if (report.completed_at) summary.appendChild(el("p", {
text: spoofText("Completed ", "زمان تکمیل ") + fmtDateTime(report.completed_at)
}));
if (report.coverage) summary.appendChild(el("p", { text: spoofCoverageLabel(report.coverage) }));
if (report.kernel_rst_check) {
const rstCls = report.kernel_rst_check === "ok" ? "is-ok" : report.kernel_rst_check === "missing_rst_drop" ? "is-warn" : "";
const rstLbl = report.kernel_rst_check === "ok"
? spoofText("Kernel TCP RST DROP: Verified", "حذف TCP RST کرنل: فعال و تاییدشده")
: report.kernel_rst_check === "missing_rst_drop"
? spoofText("Kernel TCP RST DROP: Missing!", "هشدار: قانون حذف TCP RST کرنل یافت نشد!")
: spoofText("Kernel TCP RST DROP: Check peers", "بررسی حذف TCP RST کرنل روی هر دو سرور");
summary.appendChild(el("div", { class: "lt-rst-note " + rstCls },
el("strong", { text: rstLbl }),
report.kernel_rst_hint ? el("div", { class: "mono ltr-val", style: "margin-top:4px;font-size:11px;", text: report.kernel_rst_hint }) : null
));
}
if (report.control) {
const { before_ms: before, after_ms: after, return_path: rp, return_hits: rh, return_note: rn } = report.control;
let retText;
if (rp === "measured_ok") {
retText = spoofText(
"Bidirectional verified: control " + before + "/" + after + " ms · return probes OK (" + (rh || 0) + " hits: " + (rn || "raw") + ").",
"تست دوطرفه تایید شد: کنترل " + before + "/" + after + " میلی‌ثانیه · مسیر برگشت سالم (" + (rh || 0) + " بسته: " + (rn || "raw") + ")."
);
} else if (rp === "measured_blocked") {
retText = spoofText(
"Return path blocked: control " + before + "/" + after + " ms · 0 return L3 packets reached Iran.",
"مسیر برگشت مسدود است: کنترل " + before + "/" + after + " میلی‌ثانیه · هیچ بسته L3 به ایران نرسید."
);
} else {
retText = spoofText(
"Authenticated control: " + before + " ms before, " + after + " ms after. Return L3 not measured.",
"تبادل کنترل احرازشده: " + before + " میلی‌ثانیه قبل، " + after + " میلی‌ثانیه بعد. مسیر برگشت L3 سنجیده نشد."
);
}
summary.appendChild(el("p", { text: retText }));
}
if (Array.isArray(report.matrix) && report.matrix.length) {
const mStrip = el("div", { class: "lt-matrix-strip" });
for (const m of report.matrix) {
mStrip.appendChild(el("span", {
class: "lt-matrix-chip " + (m.passed ? "is-ok" : "is-bad"),
title: m.note || ""
},
el("strong", { class: "mono ltr-val", text: m.profile + ":" + (m.port || "") }),
el("span", { class: "badge " + (m.passed ? "badge-ok" : "badge-bad"), text: (m.hits || 0) + "/" + (m.sent || 0) })
));
}
summary.appendChild(mStrip);
}
if (report.reference_linktest) {
const ref = report.reference_linktest;
const time = fmtDateTime(ref.started_at);
const rows = ref.carriers.map(row => row.protocol + ": " +
spoofText("send ", "ارسال ") + stateBadgeInfo(row.upload).label + " / " +
spoofText("receive ", "دریافت ") + stateBadgeInfo(row.download).label);
summary.appendChild(el("p", { text: spoofText("Earlier link test for this peer: ", "آزمون قبلی همین همتا: ") +
time + " · " + rows.join(" · ") }));
} else {
summary.appendChild(el("p", { text: spoofText(
"No completed TCP/TLS or WSS reference test for this peer is loaded.",
"آزمون تکمیل‌شدهٔ TCP/TLS یا WSS برای مقایسهٔ همین همتا در پنل موجود نیست."
) }));
}
for (const item of report.results || []) {
const evidence = item.evidence;
const label = evidence === "received_as_sent"
? spoofText("Received", "دریافت شد")
: evidence === "received_rewritten"
? spoofText("Source rewritten", "مبدأ تغییر کرد")
: spoofText("Unobserved", "مشاهده نشد");
box.appendChild(el("div", { class: "lt-spoof-chip " + (item.passed ? "is-ok" : "") },
el("div", null,
el("strong", { class: "mono ltr-val", text: item.ip }),
el("div", { class: "lt-row-note ltr-val", text: evidence === "not_observed"
? spoofText("Peer recorded no matching packet; cause unknown.", "همتا بستهٔ منطبق ثبت نکرد؛ علت مشخص نیست.")
: item.note || "" })
),
el("span", { class: "badge " + (item.passed ? "badge-ok" : "badge-muted"),
text: label + " · " + (item.hits || 0) + "/" + (item.sent || 0) })
));
}
}
function resetSpoofReview() {
state.spoofRun?.abort();
state.spoofPreview?.abort();
state.spoofRun = null;
state.spoofPreview = null;
state.spoofReport = null;
if ($("lt-spoof-preview")) {
$("btn-spoof-stop").classList.add("hidden");
setSpoofLine("lt-spoof-preview", "");
setSpoofLine("lt-spoof-progress", "");
renderSpoofReview();
}
}
function parseSpoofArchive(input) {
const report = JSON.parse(input);
const limit = 64;
const validCount = (n, max) => Number.isSafeInteger(n) && n >= 0 && n <= max;
const hasRows = Array.isArray(report?.results) && report.results.length <= limit;
if (!hasRows || !validCount(report.total_tested, limit)) {
throw new Error(spoofText("Invalid link test report.", "فایل گزارش آزمون معتبر نیست."));
}
const results = report.results.map(row => {
if (!row || typeof row.ip !== "string" || row.ip.length > 45 ||
!validCount(row.sent, 1000) || !validCount(row.hits, 1000000) ||
!["received_as_sent", "received_rewritten", "not_observed"].includes(row.evidence)) {
throw new Error(spoofText("Invalid observation in report.", "یکی از مشاهدات گزارش معتبر نیست."));
}
return { ip: row.ip, sent: row.sent, hits: row.hits, evidence: row.evidence,
passed: row.evidence === "received_as_sent", note: typeof row.note === "string" ? row.note.slice(0, 160) : "" };
});
const coverage = { tested: report.total_tested, active_limit: limit };
const counts = report.coverage;
if (counts?.mode === "explicit" &&
["requested_ipv4", "candidate_ipv4", "untested_ipv4"].every(key => validCount(counts[key], 4294967296))) {
Object.assign(coverage, { mode: "explicit", requested_ipv4: counts.requested_ipv4,
candidate_ipv4: counts.candidate_ipv4, untested_ipv4: counts.untested_ipv4 });
}
const parsed = { coverage: coverage, results: results, total_tested: report.total_tested };
if (typeof report.completed_at === "string" && Number.isFinite(Date.parse(report.completed_at))) {
parsed.completed_at = report.completed_at;
}
if (typeof report.target_host === "string" && report.target_host.length <= 255) parsed.target_host = report.target_host;
if (validCount(report.control?.before_ms, 300000) && validCount(report.control?.after_ms, 300000)) {
const rp = ["measured_ok", "measured_blocked", "not_measured"].includes(report.control?.return_path)
? report.control.return_path : "not_measured";
parsed.control = {
before_ms: report.control.before_ms,
after_ms: report.control.after_ms,
return_path: rp,
return_hits: validCount(report.control.return_hits, 10000) ? report.control.return_hits : 0,
return_note: typeof report.control.return_note === "string" ? report.control.return_note.slice(0, 160) : ""
};
}
if (typeof report.kernel_rst_check === "string" && ["ok", "missing_rst_drop", "unknown"].includes(report.kernel_rst_check)) {
parsed.kernel_rst_check = report.kernel_rst_check;
if (typeof report.kernel_rst_hint === "string") parsed.kernel_rst_hint = report.kernel_rst_hint.slice(0, 240);
}
if (Array.isArray(report.matrix) && report.matrix.length <= 16) {
parsed.matrix = report.matrix.filter(m => m && typeof m.profile === "string").map(m => ({
profile: m.profile.slice(0, 32),
port: validCount(m.port, 65535) ? m.port : 0,
sent: validCount(m.sent, 100) ? m.sent : 0,
hits: validCount(m.hits, 1000) ? m.hits : 0,
passed: Boolean(m.passed),
note: typeof m.note === "string" ? m.note.slice(0, 160) : ""
}));
}
const reference = report.reference_linktest;
const outcomes = ["PASS", "PARTIAL", "FAILED", "CANCELLED", "NOT_RUN"];
if (typeof reference?.started_at === "string" && Number.isFinite(Date.parse(reference.started_at)) &&
Array.isArray(reference.carriers) && reference.carriers.length <= 2) {
const carriers = reference.carriers
.filter(row => row && ["tcp-tls", "wss-tls"].includes(row.protocol))
.map(row => ({ protocol: row.protocol,
upload: outcomes.includes(row.upload) ? row.upload : "NOT_RUN",
download: outcomes.includes(row.download) ? row.download : "NOT_RUN" }));
if (carriers.length) parsed.reference_linktest = { started_at: reference.started_at, carriers: carriers };
}
return parsed;
}
function bindSpoofReview() {
const preview = $("btn-spoof-preview");
const scan = $("btn-spoof-scan");
if (!preview || !scan) return;
const stop = $("btn-spoof-stop");
$("lt-spoof-candidates").addEventListener("input", function () {
state.spoofPreview?.abort();
setSpoofLine("lt-spoof-preview", "");
});
preview.addEventListener("click", async function () {
if (state.spoofPreview) return;
const request = new AbortController();
state.spoofPreview = request;
setButtonLoading(preview, "…");
try {
const result = await apiPost("/api/v1/linktest/spoof-preview",
{ candidates: spoofCandidates() }, false, request.signal);
if (!request.signal.aborted) setSpoofLine("lt-spoof-preview", spoofPreviewLabel(result));
} catch (err) {
if (!request.signal.aborted) setSpoofLine("lt-spoof-preview", err.message);
} finally {
if (state.spoofPreview === request) state.spoofPreview = null;
clearButtonLoading(preview);
}
});
scan.addEventListener("click", async function () {
if (state.spoofRun) return;
applyPastedLinktestCode(($("lt-token")?.value || "").trim());
const host = ($("lt-host")?.value || "").trim();
if (!host) {
toast(spoofText("Target host is required.", "نشانی همتا الزامی است."), "warn");
return;
}
const request = new AbortController();
state.spoofRun = request;
state.spoofPreview?.abort();
setSpoofLine("lt-spoof-preview", "");
setButtonLoading(scan, "…");
stop.classList.remove("hidden");
setSpoofLine("lt-spoof-progress", spoofText("Test running…", "آزمون در حال اجراست…"));
try {
const report = await apiPost("/api/v1/linktest/spoof-scan", {
target_host: host,
base_port: parseInt($("lt-port")?.value, 10) || 9990,
token: ($("lt-token")?.value || "").trim() || "AUTO",
candidates: spoofCandidates(),
probes_per: 3
}, false, request.signal);
if (request.signal.aborted) return;
state.spoofReport = Object.assign({}, report, { reference_linktest: spoofReference(host) });
renderSpoofReview();
setSpoofLine("lt-spoof-progress", "");
} catch (err) {
if (!request.signal.aborted) setSpoofLine("lt-spoof-progress", err.message);
} finally {
if (state.spoofRun === request) {
state.spoofRun = null;
stop.classList.add("hidden");
}
clearButtonLoading(scan);
}
});
stop.addEventListener("click", function () {
if (!state.spoofRun) return;
state.spoofRun.abort();
setSpoofLine("lt-spoof-progress", state.spoofReport ? spoofText(
"Test cancelled. Previous completed report is kept.",
"آزمون متوقف شد. گزارش تکمیل‌شدهٔ قبلی حفظ شد."
) : spoofText("Test cancelled.", "آزمون متوقف شد."));
});
$("btn-spoof-download").addEventListener("click", function () {
if (!state.spoofReport) return;
const blob = new Blob([JSON.stringify(state.spoofReport, null, 2)], { type: "application/json" });
const url = URL.createObjectURL(blob);
const link = document.createElement("a");
link.href = url;
link.download = "raah-daro-spoof-report.json";
document.body.appendChild(link);
link.click();
link.remove();
setTimeout(() => URL.revokeObjectURL(url), 1000);
});
const reportFile = $("lt-spoof-report-file");
$("btn-spoof-open").addEventListener("click", function () {
if (!state.spoofRun) reportFile.click();
});
reportFile.addEventListener("change", async function () {
const file = reportFile.files[0];
reportFile.value = "";
if (!file || state.spoofRun) return;
const auth = state.authStatus;
try {
if (file.size > 250 * 1000) {
throw new Error(spoofText("Report exceeds 250 KB.", "حجم گزارش بیشتر از ۲۵۰ کیلوبایت است."));
}
const report = parseSpoofArchive(await file.text());
if (state.spoofRun || state.authStatus !== auth) return;
state.spoofReport = report;
renderSpoofReview();
setSpoofLine("lt-spoof-progress", spoofText("Saved report opened locally.", "گزارش ذخیره‌شده به‌صورت محلی باز شد."));
} catch (err) {
if (state.authStatus === auth) setSpoofLine("lt-spoof-progress", err.message);
}
});
$("btn-apply-spoof").addEventListener("click", function () {
const ipInput = $("lt-spoof-ips");
if (ipInput && state.spoofReport?.recommended_csv) {
ipInput.value = state.spoofReport.recommended_csv;
toast(spoofText("Addresses copied to test form", "آدرس‌ها به فرم تست منتقل شدند"), "ok");
}
});
}
})();
