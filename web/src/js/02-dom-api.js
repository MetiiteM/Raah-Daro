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

  // Frozen registry of static trusted SVG icons — the ONLY HTML string accepted into DOM.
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
      if (typeof window.rdAutoLoadTunnels === "function") window.rdAutoLoadTunnels();
      if (typeof refreshLocalProxyStatus === "function") refreshLocalProxyStatus();
    } else if (tab === "manage") {
      loadManageData().catch(function () {});
    }
  }

  function setManageSubtab(subtab) {
    const valid = ["security", "bot", "backup", "doctor", "advanced"];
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
    } else if (subtab === "advanced") {
      if (typeof refreshLocalProxyStatus === "function") refreshLocalProxyStatus();
    }
  }
