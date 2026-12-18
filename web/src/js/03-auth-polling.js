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
