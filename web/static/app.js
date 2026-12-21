(function () {
"use strict";
const I18N = {
fa: {
login_title: "ورود به پنل راه‌درو",
login_sub: "احراز هویت امن برای مدیریت تونل‌ها",
username: "نام کاربری",
password: "رمز عبور",
totp_opt: "کد ۲FA (اختیاری)",
sign_in: "ورود",
logout: "خروج",
nav_dashboard: "داشبورد",
nav_tunnels: "تونل‌ها",
nav_test: "تست اتصال",
nav_settings: "تنظیمات و عیب‌یابی",
offline: "آفلاین",
access_pending: "بررسی دسترسی…",
access_unknown: "دسترسی نامشخص",
access_read: "فقط خواندنی",
access_write: "امکان تغییر",
online: "آنلاین",
quick_actions: "دسترسی سریع",
new_tunnel: "+ تونل جدید",
import_rd: "ایمپورت rd://",
refresh: "به‌روزرسانی",
run_conn_test: "اجرای تست اتصال",
run_doctor: "اجرای عیب‌یابی",
tunnels_summary: "خلاصه تونل‌ها",
active_tunnels: "تونل‌های فعال",
live_throughput: "ترافیک لحظه‌ای",
avg_rtt: "میانگین پینگ",
daemon_status: "وضعیت سرویس",
host_iran: "میزبانی روی ایران (Coordinator)",
iran_pub_ip: "آی‌پی عمومی ایران (اختیاری)",
start_test: "شروع تست",
stop_test: "توقف",
join_kharej: "اتصال از سرور خارج",
join_code_label: "کد تست (RD-TEST1|...)",
join_test: "اتصال و همگام‌سازی",
tab_doctor: "عیب‌یابی (Doctor)",
tab_proxy: "پروکسی محلی",
tab_access: "دسترسی و امنیت",
tab_system: "بکاپ و سیستم",
no_tunnels: "هیچ تونلی ثبت نشده است.",
share_qr: "اشتراک rd://",
edit: "ویرایش",
enable: "فعال",
disable: "توقف",
del: "حذف",
copy: "کپی",
copied: "کپی شد",
cancel: "انصراف",
save: "ذخیره",
apply: "اعمال",
review_changes: "بازبینی تغییرات",
create_winner: "ساخت تونل با برنده",
copy_masked: "کپی گزارش ماسک‌شده"
},
en: {
login_title: "Sign in to Raah-Daro",
login_sub: "Secure zero-trust tunnel control",
username: "Username",
password: "Password",
totp_opt: "2FA Code (optional)",
sign_in: "Sign in",
logout: "Sign out",
nav_dashboard: "Dashboard",
nav_tunnels: "Tunnels",
nav_test: "Connection Test",
nav_settings: "Settings & Doctor",
offline: "Offline",
access_pending: "Checking access…",
access_unknown: "Access unknown",
access_read: "Read-only",
access_write: "Can edit",
online: "Online",
quick_actions: "Quick Actions",
new_tunnel: "+ New Tunnel",
import_rd: "Import rd://",
refresh: "Refresh",
run_conn_test: "Run Connection Test",
run_doctor: "Run Doctor",
tunnels_summary: "Tunnels Summary",
active_tunnels: "Active Tunnels",
live_throughput: "Live Throughput",
avg_rtt: "Avg RTT",
daemon_status: "Daemon Status",
host_iran: "Host on Iran (Coordinator)",
iran_pub_ip: "Iran Public IP (optional)",
start_test: "Start Test",
stop_test: "Stop",
join_kharej: "Join from Kharej",
join_code_label: "Test Code (RD-TEST1|...)",
join_test: "Join & Sync",
tab_doctor: "Doctor",
tab_proxy: "Local Proxy",
tab_access: "Access & Security",
tab_system: "Backup & System",
no_tunnels: "No tunnels configured yet.",
share_qr: "Share rd://",
edit: "Edit",
enable: "Start",
disable: "Stop",
del: "Delete",
copy: "Copy",
copied: "Copied",
cancel: "Cancel",
save: "Save",
apply: "Apply",
review_changes: "Review Changes",
create_winner: "Create Tunnel with Winner",
copy_masked: "Copy Masked Report"
}
};
const TRANSPORTS = [
"tcp-tls", "wss-tls", "h2-tls", "split-http", "quic",
"udp-obfs", "wg-udp", "asymmetric-quic", "dnstt", "icmp", "l3"
];
const state = {
lang: localStorage.getItem("rd_lang") || "fa",
view: "dashboard",
subtab: "doctor",
status: null,
access: "access_pending",
tunnels: [],
coordSnap: null,
sse: null,
coordPoll: null,
pollTimer: null
};
function t(key) {
return (I18N[state.lang] && I18N[state.lang][key]) || I18N.en[key] || key;
}
function $(id) {
return document.getElementById(id);
}
function clear(node) {
while (node && node.firstChild) {
node.removeChild(node.firstChild);
}
}
function h(tag, attrs, ...children) {
const node = document.createElement(tag);
if (attrs) {
Object.keys(attrs).forEach((k) => {
const v = attrs[k];
if (v === null || v === undefined || v === false) return;
if (k === "text") node.textContent = String(v);
else if (k === "class") node.className = v;
else if (k.startsWith("on") && typeof v === "function") node.addEventListener(k.slice(2).toLowerCase(), v);
else if (v === true) node.setAttribute(k, "");
else node.setAttribute(k, String(v));
});
}
if (attrs && attrs["data-control"]) applyControlPermission(node);
node.append(...children.flat().filter(x => x != null && x !== false));
return node;
}
let permissionRequest = 0;
function applyControlPermission(node) {
node.disabled = state.access !== "access_write";
if (node.disabled) {
node.title = t(state.access);
node.setAttribute("aria-describedby", "permission-pill");
} else {
node.removeAttribute("title");
node.removeAttribute("aria-describedby");
}
}
function applyPermissions() {
const badge = $("permission-pill");
badge.textContent = t(state.access);
badge.className = pillClass(state.access === "access_write" ? "ok" : "warn");
["qa-new-tunnel", "qa-run-test", "btn-new-tunnel", "btn-import-link",
"btn-coord-start", "btn-coord-stop", "btn-coord-join", "coord-host-ip",
"coord-depth", "coord-scope", "coord-join-code"].forEach((id) => {
applyControlPermission($(id));
});
document.querySelectorAll("[data-control]").forEach(applyControlPermission);
}
function resetPermissions() {
permissionRequest++;
state.access = "access_pending";
applyPermissions();
}
async function refreshPermissions() {
resetPermissions();
const request = permissionRequest;
let caps;
try { caps = await api("/api/v1/capabilities"); } catch (_) { caps = null; }
if (request !== permissionRequest) return;
state.access = caps && typeof caps.controls_enabled === "boolean"
? (caps.controls_enabled ? "access_write" : "access_read") : "access_unknown";
applyPermissions();
}
function toast(msg, kind) {
const el = $("toast");
el.textContent = msg;
el.className = "toast";
el.style.borderColor = kind === "err" ? "rgba(239,68,68,0.5)" : "rgba(16,185,129,0.5)";
el.classList.remove("hidden");
clearTimeout(toast._t);
toast._t = setTimeout(() => { el.classList.add("hidden"); }, 3000);
}
function apiURL(path) {
let base = window.location.pathname || "/";
if (!base.endsWith("/")) base += "/";
return base + String(path || "").replace(/^\//, "");
}
async function api(path, opts) {
const o = Object.assign({ credentials: "same-origin", headers: {} }, opts || {});
const mutation = /^\/api\/v1\/tunnels\/(?:[^/]+\/)?link(?:\?|$)/.test(path) ||
(!["GET", "HEAD"].includes((o.method || "GET").toUpperCase()) && !path.startsWith("/api/v1/auth/"));
if (mutation && state.access !== "access_write") throw new Error(t(state.access));
if (o.body && typeof o.body === "object") {
o.headers["Content-Type"] = "application/json";
o.body = JSON.stringify(o.body);
}
const res = await fetch(apiURL(path), o);
let data = null;
try { data = await res.json(); } catch (_) { data = null; }
if (!res.ok) {
if (mutation && res.status === 405) refreshPermissions();
throw new Error((data && data.error) || ("HTTP " + res.status));
}
return data;
}
function fmtBytes(b) {
const n = Number(b) || 0;
if (n >= 1e9) return (n / 1e9).toFixed(2) + " GB";
if (n >= 1e6) return (n / 1e6).toFixed(1) + " MB";
if (n >= 1e3) return (n / 1e3).toFixed(1) + " KB";
return n + " B";
}
function fmtUptime(sec) {
const s = Math.floor(Number(sec) || 0);
if (s <= 0) return "—";
const d = Math.floor(s / 86400);
const hh = Math.floor((s % 86400) / 3600);
const m = Math.floor((s % 3600) / 60);
if (d > 0) return d + "d " + hh + "h";
if (hh > 0) return hh + "h " + m + "m";
return m + "m";
}
function copyText(str) {
if (navigator.clipboard && navigator.clipboard.writeText) {
navigator.clipboard.writeText(str).then(() => { toast(t("copied")); }).catch(() => { toast(str); });
} else {
toast(t("copied"));
}
}
function openModal(title, bodyNodes, footNodes) {
$("modal-title").textContent = title;
const mb = $("modal-body");
const mf = $("modal-foot");
clear(mb);
clear(mf);
(bodyNodes || []).forEach((n) => { if (n) mb.appendChild(n); });
(footNodes || []).forEach((n) => { if (n) mf.appendChild(n); });
$("modal-backdrop").classList.remove("hidden");
}
function closeModal() {
$("modal-backdrop").classList.add("hidden");
}
function pillClass(st) {
const s = String(st || "").toLowerCase();
if (s === "up" || s === "ok" || s === "pass" || s === "connected" || s === "active") return "pill pill-emerald";
if (s === "connecting" || s === "unstable" || s === "warn") return "pill pill-amber";
if (s === "testing" || s === "info" || s === "skipped") return "pill pill-cyan";
return "pill pill-off";
}
function defaultPort(proto) {
const map = { "tcp-tls": 19443, "wss-tls": 19444, "quic": 19445, "h2-tls": 19446, "udp-obfs": 19447, "split-http": 19448, "wg-udp": 19449, "asymmetric-quic": 19450, "icmp": 19451, "dnstt": 5353, "l3": 19443 };
return map[proto] || 19443;
}
function buildEndpoint(proto, host, port) {
const hp = host + ":" + port;
if (proto === "wss-tls") return "wss://" + hp + "/rd-ws";
if (proto === "h2-tls") return "h2://" + hp;
if (proto === "split-http") return "split-http://" + hp + "/api/v1/stream";
if (proto === "dnstt") return "dnstt://" + hp + "/t.example.com";
if (proto === "tcp-tls" || proto === "l3") return hp;
return proto + "://" + hp;
}
function placeholder(el) {
if (state.tunnels.length) return false;
const msg = state.ready ? t("no_tunnels") : state.loading ? "…" :
state.lang === "fa" ? "دریافت تونل‌ها ناموفق بود" : "Unable to load tunnels";
el.append(h("p", {class:"muted", text:msg, role:"status"}));
if (!state.ready && !state.loading) el.append(h("button",{class:"btn btn-ghost",text:t("refresh"),onClick:loadAll}));
return true;
}
function renderDashboard(sample) {
const grid = $("kpi-grid"), wrap = $("dash-tunnels-wrap");
clear(grid);
clear(wrap);
const list = state.tunnels;
const up = list.filter(x => /^(up|connected)$/i.test(x.state));
const total = k => list.reduce((n,x) => n + (+x[k] || 0),0);
const count = list.filter(x => x.rtt > 0).length;
const rx = total("down"), tx = total("up");
const valid = state.ready && state.status?.daemon_running;
const card = (label,value) => grid.append(h("div",{class:"kpi-card"},
h("div",{class:"kpi-label",text:label}),
h("div",{class:"kpi-value ltr-val",text:valid ? value : "—"})));
card(t("active_tunnels"), up.length + " / " + list.length);
card("↓ Mbps",rx.toFixed(1));
card("↑ Mbps",tx.toFixed(1));
card(t("avg_rtt"),count ? (total("rtt")/count).toFixed(1)+" ms" : "—");
const canvas = $("traffic");
if (!valid || !list.length) traffic.length = 0;
else if (sample) {
traffic.push([rx,tx]);
if (traffic.length > 60) traffic.shift();
}
canvas.hidden = traffic.length < 2;
if (!canvas.hidden) {
const ctx = canvas.getContext("2d");
ctx.clearRect(0,0,960,100);
const peak = Math.max(1,...traffic.flat());
["#56e7bf","#8babff"].forEach((color,i) => {
ctx.beginPath();
traffic.forEach((v,j) => ctx.lineTo(960*j/(traffic.length-1),97-94*v[i]/peak));
ctx.lineWidth = 3;
ctx.strokeStyle = color;
ctx.stroke();
});
}
if (placeholder(wrap)) return;
const rows = state.tunnels.map((tn) => {
return h("tr", null,
h("td", { class: "ltr-val", text: tn.name }),
h("td", null, h("span", { class: pillClass(tn.state), text: tn.state || "OFF" })),
h("td", null, h("span", { class: "pill pill-cyan ltr-val", text: tn.direction })),
h("td", { class: "ltr-val", text: tn.protocol || "tcp-tls" }),
h("td", { class: "ltr-val", text: tn.rtt > 0 ? tn.rtt.toFixed(1) + " ms" : "—" })
);
});
wrap.appendChild(h("table", null,
h("thead", null, h("tr", null, (state.lang === "fa" ?
["نام","وضعیت","جهت","پروتکل","تأخیر"] :
["Name","State","Dir","Transport","RTT"]).map(text => h("th",{text})))),
h("tbody", null, rows)
));
}
function renderTunnels() {
const grid = $("tunnels-grid");
clear(grid);
if (placeholder(grid)) return;
state.tunnels.forEach((tn) => {
const quotaPct = tn.quota_gb > 0 ? Math.min(100, (Number(tn.used_bytes || 0) / (tn.quota_gb * 1e9)) * 100) : 0;
const fillCls = "quota-fill" + (quotaPct >= 90 ? " crit" : quotaPct >= 70 ? " warn" : "");
const card = h("article", { class: "tunnel-card" },
h("div", { class: "tc-head" },
h("div", { class: "tc-name ltr-val", text: tn.name }),
h("span", { class: pillClass(tn.state), text: tn.state || "OFF" })
),
h("div", { class: "tc-badges" },
h("span", { class: "pill pill-cyan ltr-val", text: tn.direction }),
h("span", { class: "pill pill-amber ltr-val", text: tn.protocol || "tcp-tls" }),
tn.mode === "l3" ? h("span", { class: "pill pill-info ltr-val", text: "L3 TUN" }) : null
),
h("div", { class: "muted ltr-val", text: tn.endpoint + (tn.peer_ip ? "  ⇄  " + tn.peer_ip : "") }),
h("div", { class: "tc-stats" },
h("div", { class: "tc-stat" }, h("span", { text: "RTT / Jitter" }), h("strong", { class: "ltr-val", text: (tn.rtt > 0 ? tn.rtt.toFixed(1) : "—") + " / " + (tn.jitter > 0 ? tn.jitter.toFixed(1) : "—") + " ms" })),
h("div", { class: "tc-stat" }, h("span", { text: "Loss / Retx" }), h("strong", { class: "ltr-val", text: Number(tn.loss || 0).toFixed(1) + "% / " + Number(tn.retransmit_pct || 0).toFixed(1) + "%" })),
h("div", { class: "tc-stat" }, h("span", { text: "Speed ↓/↑" }), h("strong", { class: "ltr-val", text: Number(tn.down || 0).toFixed(1) + " / " + Number(tn.up || 0).toFixed(1) + " Mbps" })),
h("div", { class: "tc-stat" }, h("span", { text: "Uptime" }), h("strong", { class: "ltr-val", text: fmtUptime(tn.uptime_sec) }))
),
tn.quota_gb > 0 ? h("div", null,
h("div", { class: "muted ltr-val", text: "Quota: " + fmtBytes(tn.used_bytes) + " / " + tn.quota_gb + " GB (" + quotaPct.toFixed(0) + "%)" }),
h("div", { class: "quota-bar" }, h("div", { class: fillCls, style: "width:" + quotaPct.toFixed(1) + "%" }))
) : null,
h("div", { class: "tc-actions" },
h("button", { "data-control": true, class: "btn btn-amber btn-sm", type: "button", text: t("share_qr"), onClick: () => { openShareModal(tn.name); } }),
h("button", { "data-control": true, class: "btn btn-ghost btn-sm", type: "button", text: t("edit"), onClick: () => { openEditModal(tn); } }),
h("button", { "data-control": true, class: "btn btn-ghost btn-sm", type: "button", text: tn.enabled ? t("disable") : t("enable"), onClick: () => { toggleTunnel(tn); } }),
h("button", { "data-control": true, class: "btn btn-danger btn-sm", type: "button", text: t("del"), onClick: () => { confirmDelete(tn.name); } })
)
);
grid.appendChild(card);
});
}
function openNewTunnelModal(prefill) {
const pf = prefill || {};
const nameInp = h("input", { class: "input ltr-val", type: "text", value: pf.name || "iran-main" });
const dirSel = h("select", { class: "input ltr-val" },
h("option", { value: "reverse", text: "reverse (Kharej → Iran)" }),
h("option", { value: "direct", text: "direct (Iran → Kharej)" })
);
if (pf.direction) dirSel.value = pf.direction;
const protoSel = h("select", { class: "input ltr-val" }, TRANSPORTS.map((tr) => {
const lbl = tr === "asymmetric-quic" ? "asymmetric-quic (Fake-TCP / Asymmetric Spoof)" : tr;
return h("option", { value: tr, text: lbl });
}));
if (pf.protocol && TRANSPORTS.indexOf(pf.protocol) >= 0) protoSel.value = pf.protocol;
const wpSel = h("select", { class: "input ltr-val" }, h("option", { value: "fake-tcp", text: "fake-tcp" }), h("option", { value: "udp", text: "udp" }));
const wpWrap = h("label", { class: "field" + (protoSel.value === "asymmetric-quic" ? "" : " hidden") }, h("span", { text: "Wire Profile" }), wpSel);
const hostInp = h("input", { class: "input ltr-val", type: "text", value: "0.0.0.0", placeholder: "0.0.0.0 or 198.51.100.20" });
const portInp = h("input", { class: "input ltr-val", type: "number", value: String(defaultPort(protoSel.value)) });
protoSel.addEventListener("change", () => {
portInp.value = String(defaultPort(protoSel.value));
wpWrap.classList.toggle("hidden", protoSel.value !== "asymmetric-quic");
});
const presetSel = h("select", { class: "input ltr-val" }, ["balance", "turbo", "aggressive", "throughput"].map((pr) => {
return h("option", { value: pr, text: pr });
}));
if (pf.preset) presetSel.value = pf.preset;
const quotaInp = h("input", { class: "input ltr-val", type: "number", step: "0.1", value: "0" });
const mssInp = h("input", { class: "input ltr-val", type: "number", value: String(pf.tcp_mss_clamp || 0) });
const body = [
h("label", { class: "field" }, h("span", { text: "Name" }), nameInp),
h("label", { class: "field" }, h("span", { text: "Direction" }), dirSel),
h("label", { class: "field" }, h("span", { text: "Transport" }), protoSel),
wpWrap,
h("div", { class: "split-grid" },
h("label", { class: "field" }, h("span", { text: "Host" }), hostInp),
h("label", { class: "field" }, h("span", { text: "Port" }), portInp)
),
h("div", { class: "split-grid" },
h("label", { class: "field" }, h("span", { text: "Preset" }), presetSel),
h("label", { class: "field" }, h("span", { text: "Quota GB (0=∞)" }), quotaInp)
),
h("label", { class: "field" }, h("span", { text: "TCP MSS Clamp (0=auto)" }), mssInp)
];
const saveBtn = h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("save"), onClick: async () => {
const payload = {
name: nameInp.value.trim(),
direction: dirSel.value,
endpoint: buildEndpoint(protoSel.value, hostInp.value.trim() || "0.0.0.0", Number(portInp.value) || 19443),
preset: presetSel.value,
quota_gb: Number(quotaInp.value) || 0,
tcp_mss_clamp: Number(mssInp.value) || 0,
carry_udp: true,
enabled: true
};
if (protoSel.value === "asymmetric-quic") payload.wire_profile = wpSel.value;
if (protoSel.value === "l3") {
payload.mode = "l3";
payload.tun_name = "rdtun0";
payload.tun_cidr = "10.200.0.1/30";
payload.peer_cidr = "10.200.0.2/30";
payload.mtu = 1380;
}
try {
await api("/api/v1/tunnels", { method: "POST", body: payload });
closeModal();
toast("Saved " + payload.name);
await loadAll();
} catch (e) { toast(e.message, "err"); }
}});
openModal(t("new_tunnel"), body, [h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), saveBtn]);
}
function openImportModal() {
const ta = h("textarea", { class: "input ltr-val", rows: "4", placeholder: "rd://..." });
const resBox = h("div", { class: "hidden" });
const applyBtn = h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("apply"), onClick: async () => {
try {
const res = await api("/api/v1/tunnels/import", { method: "POST", body: { link: ta.value.trim(), role: "secondary" } });
clear(resBox);
resBox.className = "code-box";
const hs = res.handshake || {};
resBox.appendChild(h("div", null,
h("span", { class: pillClass(hs.code), text: hs.code || "IMPORTED" }),
"  " + (hs.detail || "")
));
toast("Imported " + ((res.profile && res.profile.name) || ""));
await loadAll();
} catch (e) { toast(e.message, "err"); }
}});
openModal(t("import_rd"), [h("label", { class: "field" }, h("span", { text: "rd:// Setup Link" }), ta), resBox],
[h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), applyBtn]);
}
async function openShareModal(name) {
try {
const data = await api("/api/v1/tunnels/" + encodeURIComponent(name) + "/link");
const cmd = "sudo rd addtunnel '" + data.link + "'";
const nodes = [
data.qr_data_uri ? h("img", { class: "qr-img", src: data.qr_data_uri, alt: "QR code" }) : null,
h("div", { class: "code-box", text: data.link }),
h("div", { class: "code-box", text: cmd })
];
openModal(t("share_qr") + " — " + name, nodes, [
h("button", { class: "btn btn-ghost", type: "button", text: "Copy rd://", onClick: () => { copyText(data.link); } }),
h("button", { class: "btn btn-amber", type: "button", text: "Copy CLI", onClick: () => { copyText(cmd); } })
]);
} catch (e) { toast(e.message, "err"); }
}
function openEditModal(tn) {
const epInp = h("input", { class: "input ltr-val", type: "text", value: tn.endpoint });
const presetInp = h("input", { class: "input ltr-val", type: "text", value: tn.preset || "balance" });
const quotaInp = h("input", { class: "input ltr-val", type: "number", step: "0.1", value: String(tn.quota_gb || 0) });
const mssInp = h("input", { class: "input ltr-val", type: "number", value: String(tn.tcp_mss_clamp || 0) });
const buildPayload = () => {
return {
name: tn.name, peer_id: tn.peer_id, enabled: tn.enabled, direction: tn.direction,
endpoint: epInp.value.trim(), preset: presetInp.value.trim(),
quota_gb: Number(quotaInp.value) || 0, tcp_mss_clamp: Number(mssInp.value) || 0, carry_udp: true
};
};
const reviewBtn = h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("review_changes"), onClick: async () => {
const payload = buildPayload();
try {
const dry = await api("/api/v1/tunnels/" + encodeURIComponent(tn.name) + "?dry_run=true", { method: "PUT", body: payload });
const diffs = dry.diff || [];
const diffNodes = diffs.length === 0 ? [h("p", { class: "muted", text: "No changes." })] : diffs.map((d) => {
return h("div", { class: "diff-row ltr-val" }, h("strong", { text: d.field }), h("span", { class: "muted", text: d.old || "—" }), h("span", { style: "color:var(--amber)", text: d.new || "—" }));
});
const confirmBtn = h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("apply"), onClick: async () => {
try {
await api("/api/v1/tunnels/" + encodeURIComponent(tn.name), { method: "PUT", body: payload });
closeModal();
toast("Updated " + tn.name);
await loadAll();
} catch (e) { toast(e.message, "err"); }
}});
openModal(t("review_changes") + " — " + tn.name, diffNodes, [h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), confirmBtn]);
} catch (e) { toast(e.message, "err"); }
}});
openModal(t("edit") + " — " + tn.name, [
h("label", { class: "field" }, h("span", { text: "Endpoint" }), epInp),
h("label", { class: "field" }, h("span", { text: "Preset" }), presetInp),
h("div", { class: "split-grid" },
h("label", { class: "field" }, h("span", { text: "Quota GB" }), quotaInp),
h("label", { class: "field" }, h("span", { text: "TCP MSS" }), mssInp)
)
], [h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), reviewBtn]);
}
async function toggleTunnel(tn) {
try {
await api("/api/v1/tunnels/" + encodeURIComponent(tn.name), {
method: "PUT",
body: { name: tn.name, peer_id: tn.peer_id, enabled: !tn.enabled, direction: tn.direction, endpoint: tn.endpoint, preset: tn.preset || "balance", quota_gb: tn.quota_gb || 0, tcp_mss_clamp: tn.tcp_mss_clamp || 0, carry_udp: true }
});
await loadAll();
} catch (e) { toast(e.message, "err"); }
}
function confirmDelete(name) {
openModal(t("del") + " — " + name, [h("p", { class: "muted", text: "Atomically remove tunnel from tunnels.yaml (.bak saved)?" })], [
h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }),
h("button", { "data-control": true, class: "btn btn-danger", type: "button", text: t("del"), onClick: async () => {
try {
await api("/api/v1/tunnels/" + encodeURIComponent(name), { method: "DELETE" });
closeModal();
toast("Deleted " + name);
await loadAll();
} catch (e) { toast(e.message, "err"); }
}})
]);
}
function renderCoordSnapshot(snap) {
state.coordSnap = snap;
if (!snap) return;
const codeBox = $("coord-code-box");
if (snap.join_command) {
clear(codeBox);
codeBox.classList.remove("hidden");
codeBox.appendChild(h("div", { text: snap.join_command }));
codeBox.appendChild(h("button", { class: "btn btn-ghost btn-sm", type: "button", style: "margin-top:8px", text: t("copy"), onClick: () => { copyText(snap.join_command); } }));
}
const meta = $("coord-meta");
clear(meta);
if (snap.host) meta.appendChild(h("span", { class: "pill pill-cyan ltr-val", text: snap.host + " <-> " + (snap.peer_addr || "waiting") }));
meta.appendChild(h("span", { class: "pill pill-amber ltr-val", text: (snap.depth || "standard") + "/" + (snap.direction_scope || "both") }));
meta.appendChild(h("span", { class: "pill pill-amber ltr-val", text: "Phase: " + (snap.phase || "idle") + " " + (snap.percent || 0) + "%" }));
if (snap.elapsed_sec > 0) meta.appendChild(h("span", { class: "pill pill-info ltr-val", text: snap.elapsed_sec + "s" }));
if (snap.path_mtu > 0) meta.appendChild(h("span", { class: "pill pill-emerald ltr-val", text: "MTU " + snap.path_mtu + " / MSS " + (snap.tcp_mss_clamp || 0) }));
meta.appendChild(h("span", { class: "muted ltr-val", text: "UP=Dialer->Listener · DOWN=Listener->Dialer" }));
renderCoordTable($("coord-rev-table"), snap.reverse_rows || []);
renderCoordTable($("coord-dir-table"), snap.direct_rows || []);
const win = $("coord-winner");
clear(win);
if (snap.done && snap.best && (snap.best.best_reverse || snap.best.best_direct)) {
win.classList.remove("hidden");
const br = snap.best.best_reverse;
const bd = snap.best.best_direct;
win.appendChild(h("div", { class: "card-head" }, h("h3", { class: "ltr-val", text: "BEST SETTINGS" })));
if (br) win.appendChild(h("div", { class: "muted ltr-val", text: "Best Reverse: " + br.protocol + " · RTT " + Number(br.rtt_ms || 0).toFixed(1) + "ms · Score " + br.score }));
if (bd) win.appendChild(h("div", { class: "muted ltr-val", text: "Best Direct: " + bd.protocol + " · RTT " + Number(bd.rtt_ms || 0).toFixed(1) + "ms · Score " + bd.score }));
const pick = snap.best.recommended_direction === "direct" && bd ? bd : br || bd;
const pickDir = pick === bd ? "direct" : "reverse";
win.appendChild(h("div", { class: "btn-row", style: "margin-top:12px" },
h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("create_winner"), onClick: () => {
switchView("tunnels");
openNewTunnelModal({ protocol: pick.protocol, direction: pickDir, preset: snap.best.recommended_preset || "balance", tcp_mss_clamp: snap.best.tcp_mss_clamp || 0 });
}})
));
} else {
win.classList.add("hidden");
}
}
function renderCoordTable(el, rows) {
clear(el);
if (!rows.length) {
el.appendChild(h("p", { class: "muted", text: "Waiting for coordinator measurements…" }));
return;
}
const bodyRows = rows.map((r) => {
return h("tr", null,
h("td", { class: "ltr-val", text: r.protocol }),
h("td", null, h("span", { class: pillClass(r.status), text: r.status || "PENDING" })),
h("td", { class: "ltr-val", text: r.rtt_ms > 0 ? r.rtt_ms.toFixed(1) + " ms" : "—" }),
h("td", { class: "ltr-val", text: r.jitter_ms > 0 ? r.jitter_ms.toFixed(1) + " ms" : "—" }),
h("td", { class: "ltr-val", text: Number(r.loss_pct || 0).toFixed(1) + "%" }),
h("td", { class: "ltr-val", text: r.up_mbps > 0 ? r.up_mbps.toFixed(1) : "—" }),
h("td", { class: "ltr-val", text: r.down_mbps > 0 ? r.down_mbps.toFixed(1) : "—" }),
h("td", { class: "ltr-val", text: String(r.score || 0) }),
h("td", { class: "muted ltr-val", text: r.detail || "" })
);
});
el.appendChild(h("table", null,
h("thead", null, h("tr", null, ["Protocol", "Status", "RTT", "Jitter", "Loss", "Up", "Down", "Score", "Note"].map((lbl) => { return h("th", { text: lbl }); }))),
h("tbody", null, bodyRows)
));
}
function stopCoordPoll() {
if (state.coordPoll) { clearInterval(state.coordPoll); state.coordPoll = null; }
}
function startCoordPoll() {
if (state.coordPoll) return;
state.coordPoll = setInterval(async () => {
try {
const s = await api("/api/v1/test/status");
if (s && s.phase) {
renderCoordSnapshot(s);
if (s.done) stopCoordPoll();
}
} catch (_) {}
}, 1000);
}
function connectCoordSSE() {
api("/api/v1/test/status").then((s) => {
if (s && s.phase && s.phase !== "idle") renderCoordSnapshot(s);
}).catch(() => {});
if (state.sse) return;
try {
state.sse = new EventSource(apiURL("/api/v1/test/stream"), { withCredentials: true });
state.sse.onmessage = (ev) => {
stopCoordPoll();
try {
const s = JSON.parse(ev.data);
renderCoordSnapshot(s);
if (s.done && state.sse) { state.sse.close(); state.sse = null; }
} catch (_) {}
};
state.sse.onerror = () => {
if (state.sse) { state.sse.close(); state.sse = null; }
if (!state.coordSnap || !state.coordSnap.done) startCoordPoll();
};
} catch (_) {
startCoordPoll();
}
}
async function renderSettings() {
const box = $("settings-body");
clear(box);
if (state.subtab === "doctor") {
box.appendChild(h("p", { class: "muted", text: "Loading diagnostics…" }));
try {
const rep = await api("/api/v1/doctor?mask=true");
clear(box);
const checks = (rep.checks || []).slice();
const priority = { FAIL: 0, WARN: 1, INFO: 2, PASS: 3 };
checks.sort(function (a, b) { return priority[a.status] - priority[b.status]; });
box.appendChild(h("div", { class: "card-head" },
h("h3", { class: "ltr-val", text: "Overall: " + (rep.overall_status || "UNKNOWN") }),
h("button", { class: "btn btn-amber btn-sm", type: "button", text: t("copy_masked"), onClick: () => { copyText(JSON.stringify(rep, null, 2)); } })
));
checks.forEach((c) => {
const hint = state.lang === "fa" && c.suggestion_fa ? c.suggestion_fa : c.suggestion;
box.appendChild(h("div", { style: "display:flex;flex-wrap:wrap;gap:10px;padding:8px 0;border-bottom:1px solid var(--border);align-items:baseline" },
h("span", { class: pillClass(c.status), text: c.status }),
h("strong", { class: "ltr-val", text: c.name }),
h("div", { style: "flex:1 1 240px;min-width:0;overflow-wrap:anywhere" },
h("div", { class: "ltr-val", text: c.summary }),
hint ? h("div", { class: "muted", dir: "auto", text: hint }) : null)
));
});
} catch (e) { clear(box); box.appendChild(h("div", { class: "form-err", text: e.message })); }
return;
}
if (state.subtab === "proxy") {
try {
const st = await api("/api/v1/proxy/status");
const kindSel = h("select", { "data-control": true, class: "input ltr-val" }, h("option", { value: "socks5", text: "socks5" }), h("option", { value: "http", text: "http" }));
const bindInp = h("input", { "data-control": true, class: "input ltr-val", type: "text", value: st.bind || "127.0.0.1:1080" });
box.appendChild(h("div", { class: "muted ltr-val", style: "margin-bottom:12px", text: "Enabled: " + Boolean(st.enabled) + " · Bind: " + (st.bind || "—") }));
box.appendChild(h("div", { class: "split-grid" }, h("label", { class: "field" }, h("span", { text: "Kind" }), kindSel), h("label", { class: "field" }, h("span", { text: "Bind" }), bindInp)));
box.appendChild(h("div", { class: "btn-row" },
h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("enable"), onClick: async () => {
try { await api("/api/v1/proxy", { method: "POST", body: { action: "enable", kind: kindSel.value, bind: bindInp.value.trim() } }); toast("Proxy enabled"); renderSettings(); } catch (e) { toast(e.message, "err"); }
}}),
h("button", { "data-control": true, class: "btn btn-danger", type: "button", text: t("disable"), onClick: async () => {
try { await api("/api/v1/proxy", { method: "POST", body: { action: "disable" } }); toast("Proxy disabled"); renderSettings(); } catch (e) { toast(e.message, "err"); }
}})
));
} catch (e) { box.appendChild(h("div", { class: "form-err", text: e.message })); }
return;
}
if (state.subtab === "access") {
try {
const s = await api("/api/v1/settings");
const p = s.panel || {};
const c = s.config || {};
box.appendChild(h("div", { class: "form-stack ltr-val" },
h("div", { class: "muted", text: "Listen: " + (c.listen_addr || "—") + " · BasePath: " + (p.base_path || "/") }),
h("div", { class: "muted", text: "Domain: " + (c.domain || "—") + " · TLS: " + (p.tls_mode || "off") }),
h("div", { class: "muted", text: "2FA TOTP: " + Boolean(p.totp_enabled) + " · Passkeys: " + (p.passkeys_count || 0) })
));
} catch (e) { box.appendChild(h("div", { class: "form-err", text: e.message })); }
return;
}
let capRow = h("div", { class: "muted", text: "Checking CAP_NET_RAW…" });
try {
const cap = await api("/api/v1/system/capabilities");
capRow = h("div", { class: "btn-row" },
h("span", { class: pillClass(cap.enabled ? "ok" : "warn"), text: "CAP_NET_RAW: " + (cap.status || (cap.enabled ? "ENABLED" : "MISSING")) }),
h("button", { "data-control": true, class: "btn btn-amber btn-sm", type: "button", text: "Enable CAP_NET_RAW (1-Click)", onClick: async () => {
try {
await api("/api/v1/system/capabilities", { method: "POST", body: {} });
toast("CAP_NET_RAW enabled");
renderSettings();
} catch (e) { toast(e.message, "err"); }
}})
);
} catch (_) {}
box.appendChild(h("div", { class: "form-stack" },
capRow,
h("div", { class: "code-box", text: "sudo bash scripts/tune-linux-tunnel.sh" }),
h("div", { class: "code-box", text: "sudo rd backup create --out /root/node.rdbak" }),
h("div", { class: "code-box", text: "sudo journalctl -u raah-daro -n 50 --no-pager" })
));
}
function applyLang() {
const isFa = state.lang === "fa";
document.documentElement.lang = isFa ? "fa" : "en";
document.documentElement.dir = isFa ? "rtl" : "ltr";
document.querySelectorAll("[data-i18n]").forEach((node) => {
const k = node.getAttribute("data-i18n");
if (k) node.textContent = t(k);
});
updateViewTitle();
paintStatus();
applyPermissions();
}
function updateViewTitle() {
const map = { dashboard: "nav_dashboard", tunnels: "nav_tunnels", test: "nav_test", settings: "nav_settings" };
$("view-title").textContent = t(map[state.view] || "nav_dashboard");
}
function switchView(view) {
state.view = view;
["dashboard", "tunnels", "test", "settings"].forEach((v) => {
$("view-" + v).classList.toggle("hidden", v !== view);
});
document.querySelectorAll(".nav-item, .mnav-item").forEach((btn) => {
btn.classList.toggle("active", btn.getAttribute("data-view") === view);
});
updateViewTitle();
if (view === "dashboard") renderDashboard();
if (view === "tunnels") renderTunnels();
if (view === "test") connectCoordSSE();
if (view === "settings") {
document.querySelectorAll(".subtab").forEach(b => b.classList.toggle("active", b.dataset.subtab === state.subtab));
renderSettings();
}
}
let refreshID = 0;
const traffic = [];
function paintStatus() {
const on = state.status?.daemon_running;
const pill = $("daemon-pill");
pill.textContent = on == null ? "—" : t(on ? "online" : "offline");
pill.className = on == null ? "pill" : pillClass(on ? "up" : "off");
$("role-pill").textContent = (state.status?.role || "NODE").toUpperCase();
}
async function loadAll() {
const id = ++refreshID;
const abort = new AbortController();
const timer = setTimeout(() => abort.abort(), 9000);
const get = path => api("/api/v1/" + path, {signal: abort.signal}).catch(() => null);
state.loading = true;
const [st, tn] = await Promise.all([get("status"), get("tunnels")]);
clearTimeout(timer);
if (id !== refreshID) return;
state.loading = false;
state.status = typeof st?.daemon_running === "boolean" ? st : null;
state.ready = Array.isArray(tn?.tunnels);
state.tunnels = state.ready ? tn.tunnels : [];
paintStatus();
if (state.view === "dashboard") renderDashboard(true);
if (state.view === "tunnels") renderTunnels();
}
function showApp() {
$("auth-gate").classList.add("hidden");
$("app-shell").classList.remove("hidden");
refreshPermissions();
loadAll();
switchView(state.view);
if (state.pollTimer) clearInterval(state.pollTimer);
state.pollTimer = setInterval(() => {
if (!state.loading && ["dashboard","tunnels"].includes(state.view)) loadAll();
}, 4000);
}
function showLogin() {
++refreshID;
state.ready = state.loading = false;
state.status = null;
state.tunnels = [];
traffic.length = 0;
closeModal();
stopCoordPoll();
state.sse?.close();
state.sse = state.coordSnap = null;
state.view = "dashboard";
resetPermissions();
$("app-shell").classList.add("hidden");
$("auth-gate").classList.remove("hidden");
if (state.pollTimer) { clearInterval(state.pollTimer); state.pollTimer = null; }
}
function bindEvents() {
document.querySelectorAll(".nav-item, .mnav-item").forEach((btn) => {
btn.addEventListener("click", () => { switchView(btn.getAttribute("data-view")); });
});
document.querySelectorAll(".subtab").forEach((btn) => {
btn.addEventListener("click", () => {
state.subtab = btn.getAttribute("data-subtab");
document.querySelectorAll(".subtab").forEach((b) => { b.classList.toggle("active", b === btn); });
renderSettings();
});
});
$("lang-toggle").addEventListener("click", () => {
state.lang = state.lang === "fa" ? "en" : "fa";
localStorage.setItem("rd_lang", state.lang);
applyLang();
if (state.view === "dashboard") renderDashboard();
if (state.view === "tunnels") renderTunnels();
if (state.view === "settings") renderSettings();
});
$("logout-btn").addEventListener("click", async () => {
await api("/api/v1/auth/logout", { method: "POST" }).catch(() => {});
showLogin();
});
$("login-form").addEventListener("submit", async (ev) => {
ev.preventDefault();
$("login-error").classList.add("hidden");
try {
await api("/api/v1/auth/login", {
method: "POST",
body: {
username: $("login-user").value.trim(),
password: $("login-pass").value,
totp_code: $("login-totp").value.trim()
}
});
showApp();
} catch (e) {
$("login-error").textContent = e.message;
$("login-error").classList.remove("hidden");
}
});
$("modal-close").addEventListener("click", closeModal);
$("modal-backdrop").addEventListener("click", (ev) => {
if (ev.target === $("modal-backdrop")) closeModal();
});
$("qa-new-tunnel").addEventListener("click", () => { switchView("tunnels"); openNewTunnelModal(); });
$("qa-run-test").addEventListener("click", () => { switchView("test"); });
$("qa-run-doctor").addEventListener("click", () => { state.subtab = "doctor"; switchView("settings"); });
$("btn-new-tunnel").addEventListener("click", () => { openNewTunnelModal(); });
$("btn-import-link").addEventListener("click", openImportModal);
$("btn-refresh-tunnels").addEventListener("click", loadAll);
$("btn-coord-start").addEventListener("click", async () => {
try {
const snap = await api("/api/v1/test/start", {
method: "POST",
body: {
host: $("coord-host-ip").value.trim(),
depth: $("coord-depth").value,
direction_scope: $("coord-scope").value
}
});
renderCoordSnapshot(snap);
connectCoordSSE();
} catch (e) { toast(e.message, "err"); }
});
$("btn-coord-stop").addEventListener("click", async () => {
try { await api("/api/v1/test/stop", { method: "POST", body: {} }); toast("Stopped"); } catch (e) { toast(e.message, "err"); }
});
$("btn-coord-join").addEventListener("click", async () => {
try {
await api("/api/v1/test/join", { method: "POST", body: { code: $("coord-join-code").value.trim() } });
connectCoordSSE();
toast("Joined coordinator");
} catch (e) { toast(e.message, "err"); }
});
}
async function boot() {
applyLang();
bindEvents();
try {
const auth = await api("/api/v1/auth/status");
if (!auth || (auth.auth_required && !auth.authenticated)) showLogin();
else showApp();
} catch (_) {
showLogin();
}
}
document.addEventListener("DOMContentLoaded", boot);
})();
