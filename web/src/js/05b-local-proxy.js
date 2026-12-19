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
