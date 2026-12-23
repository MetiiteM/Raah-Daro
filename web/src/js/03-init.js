function applyLang() {
if(state.view==="test")testOptions();
  const isFa = state.lang === "fa";
  document.documentElement.lang = isFa ? "fa" : "en";
  document.documentElement.dir = isFa ? "rtl" : "ltr";
  document.querySelectorAll("[data-i18n]").forEach((node) => {
    const k = node.getAttribute("data-i18n");
    if (k) node.textContent = t(k);
  });
  $("find-tunnel").placeholder=fa("جست‌وجوی نام تونل","Search tunnels by name");
  $("find-tunnel").ariaLabel=$("find-tunnel").placeholder;
  for(const key of ["lang-toggle","login-lang"])$(key).textContent=isFa?"English":"فارسی";
  updateViewTitle();
  paintStatus();
  if(!$("app-shell").classList.contains("hidden"))sampleResources();
  applyPermissions();
  $("modal-close").ariaLabel=fa("بستن","Close");
}

async function showServers(){
  const root=h("div",{text:"…"});
  $("fleet").replaceChildren(root);
  try{
    const mod=await import("./operations.js");
    if(root.isConnected)await mod.fleet({api,state,h,t,fa,action,badge,openModal,closeModal,cancel,toast,applyControlPermission},root);
  }catch(e){root.textContent=e.message;}
}

function updateViewTitle() {
  $("view-title").textContent = t("nav_"+state.view);
}

function switchView(view,logs=false,filter="") {
  stopMonitor();
  state.view = view;
  window.scrollTo(0,0);
  ["dashboard", "tunnels", "test", "servers", "monitor", "settings"].forEach((v) => {
    $("view-" + v).classList.toggle("hidden", v !== view);
  });
  document.querySelectorAll(".nav-item, .mnav-item").forEach((btn) => {
    btn.classList.toggle("active", btn.getAttribute("data-view") === view);
    btn.ariaCurrent=btn.classList.contains("active")?"page":null;
    if(btn.ariaCurrent==="page"&&btn.classList.contains("mnav-item"))btn.scrollIntoView({inline:"nearest",block:"nearest"});
  });
  updateViewTitle();
  clear($("fleet"));
  if(view==="servers")showServers();
  if (view === "monitor") monitor(logs,filter);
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
refreshPulse();
  const on = state.status?.daemon_running;
  const pill = $("daemon-pill");
  pill.textContent = on == null ? state.loading?"…":fa("وضعیت نامشخص","Unavailable") : t(on ? "online" : "offline");
  pill.className = on == null ? "pill" : pillClass(on ? "up" : "off");
  $("role-pill").textContent = (state.status?.role || "NODE").toUpperCase();
}

let series=[],sampleID=0;
async function sampleResources(){
  const id=++sampleID;
  const root=$("resources");
  try{
    const mod=await import("./operations.js");
    const data=await api("/api/v1/resources",{signal:AbortSignal.timeout(3600)}).catch(()=>null);
    if(id!==sampleID)return;
    series=mod.resourceSeries(series,data);
    mod.resources({h,fa,fmtBytes},root,series,data);
  }catch{if(id===sampleID)clear(root);}
}

async function loadAll() {
  const id = ++refreshID;
  if(!document.hidden) sampleResources();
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
    if (!state.loading && (["dashboard","tunnels"].includes(state.view) || window.matchMedia("(min-width:901px)").matches && !document.hidden)) loadAll();
  }, 4000);
}

function showLogin() {
testSide="";
  stopMonitor();
  ++refreshID;
  state.ready = state.loading = false;
  state.status = null;
  state.tunnels = [];
  traffic.length = 0;
  ++sampleID;series=[];clear($("resources"));clear($("fleet"));$("find-tunnel").value="";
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
    if (state.view === "servers") showServers();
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
$("qa-new-tunnel").addEventListener("click", () => { startSetup(); });
  $("qa-run-test").addEventListener("click", () => { switchView("test"); });
  $("qa-run-doctor").addEventListener("click", () => { state.subtab = "doctor"; switchView("settings"); });
$("btn-new-tunnel").addEventListener("click", startSetup);
$("qa-import").addEventListener("click", openImportModal);
$("all-tunnels").addEventListener("click",()=>switchView("tunnels"));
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
