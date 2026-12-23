const I18N = {
  fa: {
    login_title: "ورود به پنل راه‌درو",
    login_sub: "احراز هویت امن برای مدیریت تونل‌ها",
    username: "نام کاربری",
    password: "رمز عبور",
    totp_opt: "کد ۲FA (اختیاری)",
    sign_in: "ورود",
    logout: "خروج",
    nav_dashboard: "داشبورد", nav_servers:"سرورها",no_match:"تونلی پیدا نشد",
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
    login_sub: "Manage tunnels and check server health.",
    username: "Username",
    password: "Password",
    totp_opt: "Two-factor code (if enabled)",
    sign_in: "Sign in",
    logout: "Sign out",
    nav_dashboard: "Dashboard", nav_servers:"Servers",no_match:"No matching tunnels",
    nav_tunnels: "Tunnels",
    nav_test: "Link test",
    nav_monitor: "Monitor",
    nav_settings: "Settings",
    offline: "Offline",
    access_pending: "Checking access…",
    access_unknown: "Access unknown",
    access_read: "Read-only tunnels",
    access_write: "Edit access",
    online: "Online",
    quick_actions: "Quick Actions",
    new_tunnel: "+ New Tunnel",
    import_rd: "Import rd://",
    refresh: "Refresh",
    run_conn_test: "Test a connection",
    run_doctor: "Run diagnostics",
    tunnels_summary: "Tunnel overview",
    active_tunnels: "Active Tunnels",
    live_throughput: "Live Throughput",
    avg_rtt: "Avg RTT",
    daemon_status: "Daemon Status",
    depth:"Depth",scope:"Direction",rev:"Reverse · Remote to Iran",dir:"Direct · Iran to remote",
    host_iran: "Host in Iran",
    iran_pub_ip: "Public IP in Iran (optional)",
    start_test: "Start Test",
    stop_test: "Stop",
    join_kharej: "Join from abroad",
    join_code_label: "Test code",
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
    create_winner: "Use recommended settings",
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
  if(state.view==="servers")showServers();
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
  // Exporting a setup link can issue a one-time pairing code even on GET.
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
  if (/^(connecting|waiting|queued|pending|unstable|warn|warning)$/.test(s)) return "pill pill-amber";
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
