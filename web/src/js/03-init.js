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
  state.revision = tn?.revision;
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
