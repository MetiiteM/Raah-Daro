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
nav_monitor: "پایش",
nav_settings: "تنظیمات",
offline: "آفلاین",
access_pending: "بررسی دسترسی…",
access_unknown: "دسترسی نامشخص",
access_read: "تونل‌ها فقط خواندنی",
access_write: "امکان تغییر",
online: "آنلاین",
quick_actions: "دسترسی سریع",
new_tunnel: "+ تونل جدید",
import_rd: "ورود با لینک",
refresh: "به‌روزرسانی",
run_conn_test: "اجرای تست اتصال",
run_doctor: "اجرای عیب‌یابی",
tunnels_summary: "خلاصه تونل‌ها",
active_tunnels: "تونل‌های فعال",
live_throughput: "ترافیک لحظه‌ای",
avg_rtt: "میانگین پینگ",
daemon_status: "وضعیت سرویس",
depth:"مدت تست",scope:"جهت",rev:"معکوس · خارج به ایران",dir:"مستقیم · ایران به خارج",
host_iran: "میزبانی روی ایران",
iran_pub_ip: "آی‌پی عمومی ایران (اختیاری)",
start_test: "شروع تست",
stop_test: "توقف",
join_kharej: "اتصال از سرور خارج",
join_code_label: "کد پیوستن به تست",
join_test: "اتصال و همگام‌سازی",
tab_doctor: "عیب‌یابی (Doctor)",
tab_proxy: "پروکسی محلی",
tab_access: "دسترسی و امنیت",
tab_alerts: "اعلان‌ها",
tab_system: "بکاپ و سیستم",
no_tunnels: "هیچ تونلی ثبت نشده است.",
share_qr: "اشتراک",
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
nav_monitor: "Monitor",
nav_settings: "Settings",
offline: "Offline",
access_pending: "Checking access…",
access_unknown: "Access unknown",
access_read: "Read-only tunnels",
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
depth:"Depth",scope:"Direction",rev:"Reverse · Kharej to Iran",dir:"Direct · Iran to Kharej",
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
tab_alerts: "Alerts",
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
return I18N[state.lang]?.[key] || I18N.en[key] || key;
}
function $(id) {
return document.getElementById(id);
}
function clear(node) {
node?.replaceChildren();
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
(!["GET", "HEAD"].includes((o.method || "GET").toUpperCase()) && !/^\/api\/v1\/(auth\/|panel\/(credentials$|bot(?:\/(?:test|service))?$|totp\/|recovery\/|passkeys\/))/.test(path));
if (mutation && state.access !== "access_write") throw new Error(t(state.access));
if (o.body && typeof o.body === "object") {
o.headers["Content-Type"] = "application/json";
o.body = JSON.stringify(o.body);
}
const res = await fetch(apiURL(path), o);
let data = null;
try { data = await res.json(); } catch (_) { data = null; }
if (!res.ok) {
if (res.status===401 && (!o.method||o.method==="GET") && !path.endsWith("/auth/status")) location.reload();
if (mutation && res.status === 405) refreshPermissions();
const message=(data && data.error) || ("HTTP " + res.status);
if(state.lang==="fa"){
const mod=await import("./api-errors.js").catch(()=>null);
if(mod)throw new Error(mod.translate(message));
}
throw new Error(message);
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
async function copyText(str){
try{await navigator.clipboard.writeText(str);toast(t("copied"));}
catch{toast(fa("کپی نشد. متن را دستی کپی کنید.","Copy failed. Select the text manually."),"err");}
}
let opener;
function openModal(title, bodyNodes, footNodes) {
const modal=$("modal-backdrop");
if(modal.classList.contains("hidden"))opener=document.activeElement;
$("modal-title").textContent=title;
$("modal-body").replaceChildren(...bodyNodes.filter(Boolean));
$("modal-foot").replaceChildren(...footNodes.filter(Boolean));
$("app-shell").inert=true;
modal.classList.remove("hidden");
(modal.querySelector("#modal-body :is(input,textarea,select):enabled")||$("modal-close")).focus();
}
function closeModal(){
$("modal-backdrop").classList.add("hidden");
$("app-shell").inert=false;
clear($("modal-body"));clear($("modal-foot"));
opener?.focus();opener=null;
}
function pillClass(st) {
const s = String(st || "").toLowerCase();
if (/^(up|ok|pass|connected|active)$/.test(s)) return "pill pill-emerald";
if (/^(connecting|unstable|warn|warning)$/.test(s)) return "pill pill-amber";
if (/^(testing|info|debug|skipped)$/.test(s)) return "pill pill-cyan";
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
const badge = text => h("span",{class:pillClass(text),text});
const muted = text => h("div",{class:"muted ltr-val",text});
function placeholder(el) {
if (state.tunnels.length) return false;
const msg = state.ready ? t("no_tunnels") : state.loading ? "…" :
state.lang === "fa" ? "دریافت تونل‌ها ناموفق بود" : "Unable to load tunnels";
el.append(h("p", {class:"muted", text:msg, role:"status"}));
if (!state.ready && !state.loading) el.append(h("button",{class:"btn btn-ghost",text:t("refresh"),onClick:loadAll}));
return true;
}
function drawRoute(list,active) {
const box = $("route");
const current = list.find(x => x.name === state.focus) || active[0] || list[0];
if (!current || !state.status?.daemon_running) return clear(box);
const old = box.firstChild;
const picker = old && old.matches(":focus") ? old : select(list.map(x=>x.name),current.name);
picker.setAttribute("aria-label",t("nav_tunnels"));
picker.onchange = () => {
state.focus=picker.value;
drawRoute(list,active);
box.querySelector("select").focus();
};
const station = (name,label) => h("div",{class:"station"},
h("div",{class:"muted",text:label}),
h("bdi",{class:"ltr-val",title:name,text:name||"—"}));
const path = h("div",{class:"path"},
badge(current.state||"—"),
h("small",{class:"ltr-val",text:[current.protocol,current.direction,current.rtt>0?current.rtt.toFixed(1)+" ms":""].join(" · ").replace(/ · $/,"")}));
if (picker!==old) box.replaceChildren(picker);
box.lastElementChild!==picker && box.lastElementChild.remove();
box.append(h("div",{class:"route-line"},
station(state.status.node_id||state.status.role,fa("این نود","Local")),
path,station(current.peer_id||current.peer_ip,fa("همتا","Peer"))));
}
function renderDashboard(sample) {
const grid = $("kpi-grid"), wrap = $("dash-tunnels-wrap");
clear(grid);
clear(wrap);
const list = state.tunnels;
const up = list.filter(x => /^(up|connected)$/i.test(x.state));
drawRoute(list,up);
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
h("td", null, badge(tn.state || "OFF")),
h("td", null, h("span", { class: "pill pill-cyan ltr-val", text: tn.direction })),
h("td", { class: "ltr-val", text: tn.protocol || "tcp-tls" }),
h("td", { class: "ltr-val", text: tn.rtt > 0 ? tn.rtt.toFixed(1) + " ms" : "—" })
);
});
wrap.append(h("table", null,
h("thead", null, h("tr", null, (state.lang === "fa" ?
["نام","وضعیت","جهت","پروتکل","تأخیر"] :
["Name","State","Dir","Transport","RTT"]).map(text => h("th",{text})))),
h("tbody", null, rows)
));
}
function renderTunnels() {
const stat=(title,text)=>h("div",{class:"tc-stat"},h("span",null,title),h("strong",{class:"ltr-val",text}));
const grid = $("tunnels-grid");
clear(grid);
if (placeholder(grid)) return;
state.tunnels.forEach((tn) => {
const quotaPct = tn.quota_gb > 0 ? Math.min(100, (Number(tn.used_bytes || 0) / (tn.quota_gb * 1e9)) * 100) : 0;
const fillCls = "quota-fill" + (quotaPct >= 90 ? " crit" : quotaPct >= 70 ? " warn" : "");
const card = h("article", { class: "tunnel-card","aria-label":tn.name },
h("div", { class: "tc-head" },
h("div", { class: "tc-name ltr-val", text: tn.name }),
badge(tn.state || "OFF")
),
h("div", { class: "tc-badges" },
h("span", { class: "pill pill-cyan ltr-val", text: tn.direction }),
h("span", { class: "pill pill-amber ltr-val", text: tn.protocol || "tcp-tls" }),
tn.mode === "l3" ? h("span", { class: "pill pill-info ltr-val", text: "L3 TUN" }) : null
),
muted(tn.endpoint + (tn.peer_ip ? "  ⇄  " + tn.peer_ip : "")),
h("div", { class: "tc-stats" },
stat(fa("تأخیر / نوسان","RTT / Jitter"),(tn.rtt > 0 ? tn.rtt.toFixed(1) : "—") + " / " + (tn.jitter > 0 ? tn.jitter.toFixed(1) : "—") + " ms"),
stat(fa("افت / ارسال مجدد","Loss / Retx"),Number(tn.loss || 0).toFixed(1) + "% / " + Number(tn.retransmit_pct || 0).toFixed(1) + "%"),
stat(fa("سرعت ↓/↑","Speed ↓/↑"),Number(tn.down || 0).toFixed(1) + " / " + Number(tn.up || 0).toFixed(1) + " Mbps"),
stat(fa("مدت فعالیت","Uptime"),fmtUptime(tn.uptime_sec))
),
tn.quota_gb > 0 ? h("div", null,
h("div",{class:"muted"},quotaPct>=100?fa("سهمیه تمام شد","Limit reached"):fa("مصرف","Usage")," · ",
h("bdi",{dir:"ltr",text:fmtBytes(tn.used_bytes)+" / "+tn.quota_gb+" GB ("+Math.floor(quotaPct)+"%)"})),
h("div", { class: "quota-bar" }, h("div", { class: fillCls, style: "width:" + quotaPct.toFixed(1) + "%" }))
) : null,
h("div", { class: "tc-actions" },
action(t("share_qr"),()=>openShareModal(tn.name),"amber btn-sm"),
action(t("edit"),()=>openEditModal(tn),"ghost btn-sm"),
action(t(tn.enabled?"disable":"enable"),()=>toggleTunnel(tn),"ghost btn-sm"),
action(t("del"),()=>confirmDelete(tn.name),"danger btn-sm")
)
);
grid.append(card);
});
}
const tunnelsURL = "/api/v1/tunnels";
const pathFor = name => tunnelsURL + "/" + encodeURIComponent(name);
const fa = (a,b) => state.lang === "fa" ? a : b;
const field = (text, el) => h("label",{class:"field"},h("span",{text}),el);
const pair = (...items) => h("div",{class:"split-grid"},items);
const input = (value,type="text",attrs={}) => h("input",{class:"input ltr-val",type,value,required:true,...attrs});
function select(items, value) {
const el = h("select",{class:"input ltr-val"},items.map(v => h("option",{text:v})));
if (items.includes(value)) el.value=value;
return el;
}
function action(text,onClick,color="amber",control=true) {
return h("button",{class:"btn btn-"+color,type:"button",text,onClick,"data-control":control});
}
const cancel = () => action(t("cancel"),closeModal,"ghost",false);
function openNewTunnelModal(pf={}) {
const name = input(pf.name || (state.tunnels.length ? "" : "iran-main"));
const dir = select(["reverse","direct"],pf.direction);
const proto = select(TRANSPORTS,pf.protocol);
const wire = select(["fake-tcp","udp"]);
const wp = field(fa("پروفایل انتقال","Wire profile"),wire);
const host = input("0.0.0.0");
const port = input(0,"number",{min:1,max:65535});
proto.onchange = () => {
port.value=defaultPort(proto.value);
wp.hidden=proto.value!=="asymmetric-quic";
};
proto.onchange();
const preset = select(["balance","turbo","aggressive","throughput"],pf.preset);
editor(null,pf,preset,[
pair(field(fa("نام تونل","Name"),name),field(fa("جهت","Direction"),dir)),
field(fa("پروتکل","Transport"),proto),wp,
pair(field(fa("میزبان","Host"),host),field(fa("پورت","Port"),port))
], () => {
const data = {name:name.value.trim(),direction:dir.value,
endpoint:buildEndpoint(proto.value,host.value.trim(),+port.value),carry_udp:true,enabled:true};
if (!wp.hidden) data.wire_profile=wire.value;
if (proto.value==="l3") Object.assign(data,{carry_udp:false,mode:"l3",tun_name:"rdtun0",tun_cidr:"10.200.0.1/30",peer_cidr:"10.200.0.2/30",mtu:1380});
return data;
});
}
function openEditModal(tn) {
const endpoint = input(tn.endpoint);
editor(tn,tn,input(tn.preset || "balance"),[field(fa("نشانی","Endpoint"),endpoint)],()=>({endpoint:endpoint.value.trim()}));
}
function editor(tn,initial,preset,fields,read) {
const revision = state.revision;
const quota = input(initial.quota_gb || 0,"number",{min:0,step:"any"});
const mss = input(initial.tcp_mss_clamp || 0,"number",{min:0});
const title = tn ? t("edit")+" · "+tn.name : t("new_tunnel");
const body = [...fields,field(fa("پیش‌تنظیم","Preset"),preset),
pair(field(fa("سهمیه (GB) · صفر یعنی نامحدود","Quota (GB) · 0 for unlimited"),quota),field(fa("TCP MSS · صفر یعنی خودکار","TCP MSS · 0 for auto"),mss))];
const form = () => openModal(title+" · 1/2",body,[cancel(),review]);
const review = action(t("review_changes"),async () => {
for (const el of $("modal-body").querySelectorAll("input")) if (!el.reportValidity()) return;
const data = {...read(),preset:preset.value.trim(),quota_gb:+quota.value,tcp_mss_clamp:+mss.value};
if((tn||data).mode==="l3"&&(data.tcp_mss_clamp||data.preset!=="balance"))return toast(fa("برای L3 حالت balance و MSS صفر را انتخاب کنید.","L3 requires balance and zero MSS."),"err");
if (tn) {
for (const k in data) if (data[k]===tn[k] || (k==="preset" && !tn.preset && data[k]==="balance") ||
(k==="tcp_mss_clamp" && !tn[k] && !data[k])) delete data[k];
if (!Object.keys(data).length) return toast(fa("تغییری ثبت نشده","No changes"));
data.revision=revision;
}
const url = tn ? pathFor(tn.name) : tunnelsURL;
const opts = {method:tn?"PATCH":"POST",body:data};
review.disabled=true;
try {
const dry = await api(url+"?dry_run=true",opts);
if (!review.isConnected || $("modal-backdrop").classList.contains("hidden") || !dry?.dry_run) return;
const labels = {name:"نام",direction:"جهت",endpoint:"نشانی",carry_udp:"انتقال UDP",enabled:"فعال",preset:"پیش‌تنظیم",quota_gb:"سهمیه (GB)",tcp_mss_clamp:"TCP MSS"};
Object.assign(labels,{wire_profile:"پروفایل انتقال",mode:"حالت",tun_name:"نام رابط",tun_cidr:"شبکهٔ رابط",peer_cidr:"شبکهٔ همتا"});
const changes = Object.entries(data).filter(([k])=>k!=="revision").map(([k,v]) =>
h("div",{class:"diff-row"},h("strong",{text:fa(labels[k]||k,k.replaceAll("_"," "))}),
tn && h("bdi",{class:"muted",text:String(tn[k]??"—")+" →"}),
h("bdi",{text:typeof v==="boolean"?v?fa("بله","Yes"):fa("خیر","No"):String(v)})));
const save = action(t("apply"),async () => {
save.disabled=true;
try {
await api(url,opts);
if (save.isConnected) closeModal();
await loadAll();
} catch(e) { toast(e.message,"err"); applyControlPermission(save); }
});
openModal(t("review_changes")+" · 2/2",changes,[action(fa("بازگشت","Back"),form,"ghost",false),save]);
} catch(e) { toast(e.message,"err"); }
finally { applyControlPermission(review); }
});
form();
}
async function toggleTunnel(tn) {
try {
await api(pathFor(tn.name),{method:"PATCH",body:{revision:state.revision,enabled:!tn.enabled}});
await loadAll();
} catch(e) { toast(e.message,"err"); }
}
function openImportModal() {
const ta = h("textarea", { class: "input ltr-val", rows: "4", placeholder: "rd://...",spellcheck:"false",autocomplete:"off",required:true });
const resBox = h("div", { class: "hidden",role:"status" });
const applyBtn = action(t("apply"), async () => {
if (!ta.reportValidity()) return;
try {
const res = await api("/api/v1/tunnels/import", { method: "POST", body: { link: ta.value.trim(), role: "secondary" } });
clear(resBox);
resBox.className = "code-box";
const hs = res.handshake || {};
resBox.append(h("div", null,
badge(hs.code || "IMPORTED"),
"  " + (hs.detail || "")
));
toast(fa("وارد شد · ","Imported ") + (res.profile?.name || ""));
await loadAll();
} catch (e) { toast(e.message, "err"); }
});
openModal(t("import_rd"), [field(fa("لینک راه‌اندازی","Setup link"),ta), resBox],
[cancel(), applyBtn]);
}
async function openShareModal(name) {
try {
const data = await api(pathFor(name) + "/link");
const cmd = "sudo rd addtunnel '" + data.link + "'";
const nodes = [
data.qr_data_uri ? h("img", { class: "qr-img", src: data.qr_data_uri, alt: fa("کد اتصال","Setup QR code") }) : null,
h("div", { class: "code-box", text: data.link }),
h("div", { class: "code-box", text: cmd })
];
openModal(t("share_qr") + " — " + name, nodes, [
action(t("copy")+" rd://",()=>copyText(data.link),"ghost",false),
action(fa("کپی دستور","Copy command"),()=>copyText(cmd),"amber",false)
]);
} catch (e) { toast(e.message, "err"); }
}
function confirmDelete(name) {
openModal(t("del") + " — " + name, [h("p", { class: "muted", text: fa("این تونل از تنظیمات حذف شود؟ یک نسخهٔ پشتیبان ذخیره می‌شود.","Delete this tunnel from tunnels.yaml? A backup will be saved.") })], [
cancel(),
action(t("del"), async () => {
try {
await api(pathFor(name), { method: "DELETE" });
closeModal();
toast(fa("حذف شد · ","Deleted ") + name);
await loadAll();
} catch (e) { toast(e.message, "err"); }
}, "danger")
]);
}
let stopTest=()=>{};
let testID=0;
async function showTest(){
const id=++testID;
stopTest();
try{
const mod=await import("./measurements.js");
if(id===testID&&state.view==="test")stopTest=mod.connect({$,h,state,t,fa,api,apiURL,action,badge,clear,muted,copyText,toast,switchView,openNewTunnelModal,applyControlPermission});
}catch(e){$("coord-meta").textContent=e.message;}
}
async function renderSettings() {
document.querySelectorAll(".subtab").forEach(b=>{
b.ariaSelected=String(b.classList.toggle("active",b.dataset.subtab===state.subtab));
});
const box = h("div");
$("settings-body").replaceChildren(box);
if (state.subtab === "doctor") {
box.textContent="…";
try {
const {diagnostics}=await import("./diagnostics.js");
await diagnostics({api,h,fa,t,action,badge,pair,switchView,renderSettings,toast},box);
} catch(e) { box.textContent=e.message; }
return;
}
if(state.subtab==="proxy"){
try{await (await import("./proxy.js")).proxy({api,fa,h,field,pair,action,input,select,applyControlPermission,renderSettings,t},box);}
catch(e){box.textContent=e.message;}
return;
}
if (state.subtab === "access") {
try { await securityPanel(box); }
catch(e) { box.textContent=e.message; }
return;
}
try {
if(state.subtab==="alerts") await (await import("./alerts.js")).alerts({api,fa,h,field,pair,action},box);
else await (await import("./system.js")).system({api,apiURL,h,fa,field,pair,fmtBytes,pillClass,action,toast,renderSettings},box);
} catch(e) { box.textContent=e.message; }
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
$("modal-close").ariaLabel=fa("بستن","Close");
}
function updateViewTitle() {
$("view-title").textContent = t("nav_"+state.view);
}
function switchView(view,logs=false) {
stopMonitor();
state.view = view;
window.scrollTo(0,0);
["dashboard", "tunnels", "test", "monitor", "settings"].forEach((v) => {
$("view-" + v).classList.toggle("hidden", v !== view);
});
document.querySelectorAll(".nav-item, .mnav-item").forEach((btn) => {
btn.classList.toggle("active", btn.getAttribute("data-view") === view);
btn.ariaCurrent=btn.classList.contains("active")?"page":null;
});
updateViewTitle();
if (view === "monitor") monitor(logs);
if (view === "dashboard") renderDashboard();
if (view === "tunnels") renderTunnels();
if(view==="test")showTest();else stopTest();
if (view !== "settings") clear($("settings-body"));
if (view === "settings") {
renderSettings();
}
}
let refreshID = 0;
const traffic = [];
function paintStatus() {
const on = state.status?.daemon_running;
const pill = $("daemon-pill");
pill.textContent = on == null ? state.loading?"…":fa("وضعیت نامشخص","Unavailable") : t(on ? "online" : "offline");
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
state.revision = tn?.revision;
state.ready = Array.isArray(tn?.tunnels);
state.tunnels = state.ready ? tn.tunnels : [];
paintStatus();
if (state.view === "dashboard") renderDashboard(true);
if (state.view === "tunnels"&&!$("app-shell").inert) renderTunnels();
}
async function securityPanel(box,auth) {
const mod=await import("./security.js");
mod.security({api,fa,h,t,field,action,showApp},box,auth);
}
function showApp() {
$("login-form").reset();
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
stopMonitor();
++refreshID;
state.ready = state.loading = false;
state.status = null;
state.tunnels = [];
traffic.length = 0;
closeModal();
stopTest();
state.view = "dashboard";
resetPermissions();
$("app-shell").classList.add("hidden");
$("auth-gate").classList.remove("hidden");
if (state.pollTimer) { clearInterval(state.pollTimer); state.pollTimer = null; }
}
function bindEvents() {
$("login-lang").onclick=()=>{
localStorage.setItem("rd_lang",fa("en","fa"));
location.reload();
};
document.addEventListener("keydown",e=>{
if(!$("app-shell").inert)return;
if(e.key==="Escape")closeModal();
if(e.key!=="Tab")return;
const els=[...$("modal-backdrop").querySelectorAll("button,input,textarea,select,a[href]")].filter(n=>!n.disabled&&n.getClientRects().length);
const end=els.at(-1);
if(document.activeElement===(e.shiftKey?els[0]:end)){
e.preventDefault();
(e.shiftKey?end:els[0]).focus();
}
});
document.querySelectorAll(".nav-item, .mnav-item").forEach((btn) => {
btn.addEventListener("click", () => { switchView(btn.getAttribute("data-view")); });
});
document.querySelectorAll(".subtab").forEach((btn) => {
btn.addEventListener("click", () => {
state.subtab = btn.getAttribute("data-subtab");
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
if(state.view==="test")showTest();
if (state.view === "monitor") monitor($("monitor").querySelector("select")?.selectedIndex===1);
});
$("logout-btn").addEventListener("click", async () => {
try {
await api("/api/v1/auth/logout",{method:"POST"});
location.reload();
} catch(e) { toast(e.message,"err"); }
});
$("login-form").addEventListener("submit", async (ev) => {
ev.preventDefault();
$("login-error").classList.add("hidden");
try {
const result=await api("/api/v1/auth/login", {
method: "POST",
body: {
username: $("login-user").value.trim(),
[$("login-pass").name||"password"]: $("login-pass").value,
[$("login-totp").name||"totp_code"]: $("login-totp").value.trim()
}
});
if(result?.authenticated) showApp();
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
}
async function boot() {
applyLang();
bindEvents();
try {
const auth = await api("/api/v1/auth/status");
if (auth?.authenticated) showApp();
else {
showLogin();
if(auth) await securityPanel(null,auth);
}
} catch (_) {
showLogin();
}
}
document.addEventListener("DOMContentLoaded", boot);
let monitorTimer;
function stopMonitor() {
clearInterval(monitorTimer);
clear($("monitor"));
}
function monitor(logs=false) {
stopMonitor();
const root = $("monitor");
const events = fa("رویدادها","Events");
const source = select([events,fa("لاگ سرویس","Service log")]);
if(logs) source.selectedIndex=1;
const all = fa("همه","All");
const level = select([all,"WARN","ERROR","INFO","DEBUG"]);
const search = input("","search",{required:false,placeholder:fa("جست‌وجو","Search")});
search.className="input";
search.setAttribute("aria-label",search.placeholder);
const stamp = h("small",{class:"muted",role:"status"});
const feed = h("div");
const pause = action(fa("توقف","Pause"),()=>{
paused=!paused;
pause.textContent=paused?fa("ادامه","Resume"):fa("توقف","Pause");
if (!paused) load();
else {request++;refresh.disabled=false;stamp.textContent=fa("متوقف شد","Paused");}
},"ghost",false);
const refresh = action(t("refresh"),load,"ghost",false);
root.append(pair(field(fa("منبع","Source"),source),field(fa("شدت","Severity"),level)),
search,h("div",{class:"view-toolbar"},h("div",{class:"btn-row"},pause,refresh,
action(t("tab_doctor"),()=>$("qa-run-doctor").click(),"ghost",false),
action(fa("تاریخچه و مقایسه","History & comparison"),async()=>{
stopMonitor();
const box=h("div",{text:"…"});
root.append(box);
try{await (await import("./usage.js")).usage({api,h,fa,t,action,field,select,fmtBytes,pair,monitor},box);}
catch(e){box.textContent=e.message;}
},"amber",false)),stamp),feed);
let rows=[], paused=false, request=0;
function paint() {
const list=rows.filter(r=>(!level.selectedIndex || level.value===r.level) &&
r.textContent.toLowerCase().includes(search.value.trim().toLowerCase()));
feed.replaceChildren(...list);
if (!list.length) feed.textContent=rows.length?fa("موردی یافت نشد","No matches"):fa("سابقه‌ای نیست","No entries");
}
async function load() {
const id=++request;
const log=source.selectedIndex;
refresh.disabled=true;
stamp.textContent="…";
try {
const data=await api(log?"/api/v1/logs?tail=100":"/api/v1/events?limit=256",{signal:AbortSignal.timeout(10000)});
if (id!==request || !feed.isConnected) return;
const items=data[log?"entries":"events"];
if (items!==null && !Array.isArray(items)) throw Error();
rows=(items||[]).slice().reverse().map(x=>{
const severity=(x.severity||x.level||"info").toUpperCase().replace(/^WARNING$/,"WARN");
const time=new Date(x.timestamp||x.ts).toLocaleString(state.lang);
const row=h("div",{class:"diff-row",dir:"ltr"},
h("small",{class:"muted",text:time}),
h("strong",{text:x.type||x.component}),
badge(severity),
h("div",{dir:"auto",text:[x.path_id,x.reason,x.message||x.msg,x.repeat_count?"×"+x.repeat_count:""].filter(Boolean).join(" · ")}));
row.level=/ERROR|CRITICAL|FATAL/.test(severity)?"ERROR":severity;
return row;
});
stamp.textContent=rows.length+fa(" مورد · آخرین دریافت "," entries · Updated ")+new Date().toLocaleTimeString(state.lang)+(paused?"":fa(" · هر ۱۰ ثانیه"," · every 10s"));
paint();
} catch {
if (id===request) stamp.textContent=fa("دریافت ناموفق","Refresh failed");
} finally { if(id===request)refresh.disabled=false; }
}
search.oninput=level.onchange=paint;
source.onchange=()=>{rows=[];clear(feed);load()};
load();
monitorTimer=setInterval(()=>{if(!paused&&!refresh.disabled&&!document.hidden)load()},10000);
}
})();
