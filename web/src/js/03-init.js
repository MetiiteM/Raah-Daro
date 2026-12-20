function applyLang() {
  const isFa = state.lang === "fa";
  document.documentElement.lang = isFa ? "fa" : "en";
  document.documentElement.dir = isFa ? "rtl" : "ltr";
  document.querySelectorAll("[data-i18n]").forEach(function (node) {
    const k = node.getAttribute("data-i18n");
    if (k) node.textContent = t(k);
  });
  updateViewTitle();
}

function updateViewTitle() {
  const map = { dashboard: "nav_dashboard", tunnels: "nav_tunnels", test: "nav_test", settings: "nav_settings" };
  $("view-title").textContent = t(map[state.view] || "nav_dashboard");
}

function switchView(view) {
  state.view = view;
  ["dashboard", "tunnels", "test", "settings"].forEach(function (v) {
    $("view-" + v).classList.toggle("hidden", v !== view);
  });
  document.querySelectorAll(".nav-item, .mnav-item").forEach(function (btn) {
    btn.classList.toggle("active", btn.getAttribute("data-view") === view);
  });
  updateViewTitle();
  if (view === "dashboard") renderDashboard();
  if (view === "tunnels") renderTunnels();
  if (view === "test") connectCoordSSE();
  if (view === "settings") renderSettings();
}

async function loadAll() {
  try {
    const [st, tn] = await Promise.all([
      api("/api/v1/status").catch(function () { return null; }),
      api("/api/v1/tunnels").catch(function () { return { tunnels: [] }; })
    ]);
    state.status = st;
    state.tunnels = (tn && tn.tunnels) || [];
    const on = Boolean(st && st.daemon_running);
    const pill = $("daemon-pill");
    pill.textContent = on ? t("online") : t("offline");
    pill.className = on ? "pill pill-emerald" : "pill pill-off";
    $("role-pill").textContent = ((st && st.role) || "NODE").toUpperCase();
    if (state.view === "dashboard") renderDashboard();
    if (state.view === "tunnels") renderTunnels();
  } catch (_) {}
}

function showApp() {
  $("auth-gate").classList.add("hidden");
  $("app-shell").classList.remove("hidden");
  loadAll();
  if (state.pollTimer) clearInterval(state.pollTimer);
  state.pollTimer = setInterval(function () {
    if (state.view === "dashboard" || state.view === "tunnels") loadAll();
  }, 4000);
}

function showLogin() {
  $("app-shell").classList.add("hidden");
  $("auth-gate").classList.remove("hidden");
  if (state.pollTimer) { clearInterval(state.pollTimer); state.pollTimer = null; }
}

function bindEvents() {
  document.querySelectorAll(".nav-item, .mnav-item").forEach(function (btn) {
    btn.addEventListener("click", function () { switchView(btn.getAttribute("data-view")); });
  });
  document.querySelectorAll(".subtab").forEach(function (btn) {
    btn.addEventListener("click", function () {
      state.subtab = btn.getAttribute("data-subtab");
      document.querySelectorAll(".subtab").forEach(function (b) { b.classList.toggle("active", b === btn); });
      renderSettings();
    });
  });
  $("lang-toggle").addEventListener("click", function () {
    state.lang = state.lang === "fa" ? "en" : "fa";
    localStorage.setItem("rd_lang", state.lang);
    applyLang();
    if (state.view === "dashboard") renderDashboard();
    if (state.view === "tunnels") renderTunnels();
    if (state.view === "settings") renderSettings();
  });
  $("logout-btn").addEventListener("click", async function () {
    await api("/api/v1/auth/logout", { method: "POST" }).catch(function () {});
    showLogin();
  });
  $("login-form").addEventListener("submit", async function (ev) {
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
  $("modal-backdrop").addEventListener("click", function (ev) {
    if (ev.target === $("modal-backdrop")) closeModal();
  });
  $("qa-new-tunnel").addEventListener("click", function () { switchView("tunnels"); openNewTunnelModal(); });
  $("qa-run-test").addEventListener("click", function () { switchView("test"); });
  $("qa-run-doctor").addEventListener("click", function () { state.subtab = "doctor"; switchView("settings"); });
  $("btn-new-tunnel").addEventListener("click", function () { openNewTunnelModal(); });
  $("btn-import-link").addEventListener("click", openImportModal);
  $("btn-refresh-tunnels").addEventListener("click", loadAll);
  $("btn-coord-start").addEventListener("click", async function () {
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
  $("btn-coord-stop").addEventListener("click", async function () {
    try { await api("/api/v1/test/stop", { method: "POST", body: {} }); toast("Stopped"); } catch (e) { toast(e.message, "err"); }
  });
  $("btn-coord-join").addEventListener("click", async function () {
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
    if (auth && auth.auth_required && !auth.authenticated) showLogin();
    else showApp();
  } catch (_) {
    showApp();
  }
}

document.addEventListener("DOMContentLoaded", boot);
