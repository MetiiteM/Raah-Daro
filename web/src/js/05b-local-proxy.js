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
