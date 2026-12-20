  function showRecoveryCodes(codes) {
    const box = $("recovery-codes-box");
    const grid = $("recovery-codes-grid");
    if (!box || !grid) return;
    clearEl(grid);
    for (const c of (codes || [])) {
      grid.appendChild(el("div", { class: "recovery-chip", text: c }));
    }
    box.classList.remove("hidden");
  }

  /* =========================================================
     MODALS (ADD PORT, SYNC XRAY, PAIR CENTER, RESTART, REVOKE)
  ========================================================= */
  let pairingPollTimer = null;

  function openModal(title, bodyNode, footNodes, triggerEl, opts) {
    state.lastTrigger = triggerEl || document.activeElement;
    if ($("dialog-title")) $("dialog-title").textContent = title;
    const bodyEl = $("dialog-body");
    const footEl = $("dialog-foot");
    const dlgEl = $("dialog-backdrop") && $("dialog-backdrop").querySelector(".dialog");
    if (dlgEl) dlgEl.classList.toggle("is-wide", Boolean(opts && opts.wide));
    clearEl(bodyEl);
    clearEl(footEl);
    bodyEl.appendChild(bodyNode);
    for (const fn of footNodes) footEl.appendChild(fn);

    $("dialog-backdrop").classList.remove("hidden");
    $("app-shell").classList.add("is-modal-open");
    $("app-shell").setAttribute("inert", "");
    const firstInput = bodyEl.querySelector("input:not(:disabled), button:not(:disabled), select:not(:disabled)") || $("dialog-close");
    setTimeout(function () { if (firstInput) firstInput.focus(); }, 20);
  }

  function closeModal() {
    if (pairingPollTimer) {
      clearInterval(pairingPollTimer);
      pairingPollTimer = null;
    }
    $("dialog-backdrop").classList.add("hidden");
    const dlgEl = $("dialog-backdrop") && $("dialog-backdrop").querySelector(".dialog");
    if (dlgEl) dlgEl.classList.remove("is-wide");
    $("app-shell").classList.remove("is-modal-open");
    $("app-shell").removeAttribute("inert");
    if (state.lastTrigger && typeof state.lastTrigger.focus === "function") {
      state.lastTrigger.focus();
    }
  }

  async function copyToClipboard(text, btn, successLabel) {
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
      } else {
        const ta = document.createElement("textarea");
        ta.value = text;
        ta.style.position = "fixed";
        ta.style.opacity = "0";
        document.body.appendChild(ta);
        ta.select();
        document.execCommand("copy");
        document.body.removeChild(ta);
      }
      if (btn) {
        const orig = btn.textContent;
        btn.textContent = successLabel || t("copied_btn", "کپی شد");
        setTimeout(function () { btn.textContent = orig; }, 1800);
      }
    } catch (e) {
      toast("Clipboard error: " + (e.message || e), "bad");
    }
  }

  function openSetupLinkModal(trigger) {
    const ta = el("textarea", {
      class: "input mono ltr-val",
      rows: "3",
      placeholder: "RD-SETUP1|..."
    });
    const previewBox = el("div", { class: "notice-box hidden" });
    const verifyBtn = el("button", { type: "button", class: "btn btn-sm", text: state.lang === "en" ? "Preview" : "بررسی لینک" });
    const applyBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: state.lang === "en" ? "Apply Setup" : "تایید و اعمال" });

    verifyBtn.onclick = async function () {
      const raw = ta.value.trim();
      if (!raw) return;
      setButtonLoading(verifyBtn, "...");
      try {
        const res = await apiPost("/api/v1/setup-link/apply", { setup_link: raw, dry_run: true });
        const b = (res && res.bundle) || {};
        previewBox.className = "notice-box is-ok";
        const eps = (b.endpoints || []).join(", ") || "—";
        const cdns = (b.backup_cdn || []).join(", ");
        previewBox.textContent = "Endpoints: " + eps + (cdns ? " | CDN: " + cdns : "") + (b.pair_code ? " | PairCode: OK" : "");
      } catch (e) {
        previewBox.className = "notice-box is-bad";
        previewBox.textContent = e.message;
      } finally {
        clearButtonLoading(verifyBtn);
      }
    };

    applyBtn.onclick = async function () {
      const raw = ta.value.trim();
      if (!raw) return;
      setButtonLoading(applyBtn, "...");
      try {
        const res = await apiPost("/api/v1/setup-link/apply", { setup_link: raw, dry_run: false });
        toast(res && res.paired ? (state.lang === "en" ? "Setup applied & paired!" : "لینک تنظیمات و جفت‌سازی اعمال شد") : (state.lang === "en" ? "Setup link applied!" : "لینک تنظیمات اعمال شد"), "ok");
        closeModal();
        refreshAll();
      } catch (e) {
        previewBox.className = "notice-box is-bad";
        previewBox.textContent = e.message;
      } finally {
        clearButtonLoading(applyBtn);
      }
    };

    const body = el("div", { class: "stack-gap" },
      el("div", { class: "field" }, el("label", { text: "RD-SETUP1|..." }), ta),
      el("div", { class: "head-actions" }, verifyBtn),
      previewBox
    );
    openModal(t("qa_paste_setup", "اعمال لینک تنظیمات"), body, [
      el("button", { type: "button", class: "btn btn-sm", text: t("close_btn", "بستن"), onclick: closeModal }),
      applyBtn
    ], trigger);
  }

  function openQuotaModal(trigger) {
    const qCfg = (state.quota && state.quota.config) || (state.policy && state.policy.policy && state.policy.policy.quota) || {};
    const curGB = Number(qCfg.limit_bytes || 0) > 0 ? (Number(qCfg.limit_bytes) / 1e9).toFixed(1) : "0";
    const gbInp = el("input", { type: "number", min: "0", step: "0.5", class: "input mono ltr-val", value: curGB });
    const warnInp = el("input", { type: "number", min: "1", max: "100", class: "input mono ltr-val", value: String(qCfg.warn_percent || 80) });
    const schedInp = el("input", { type: "text", class: "input mono ltr-val", placeholder: "04:30", value: qCfg.restart_at_utc || "" });
    const enfChk = el("input", { type: "checkbox" });
    enfChk.checked = Boolean(qCfg.enforce);

    const saveBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("save_btn", "ذخیره") });
    const resetBtn = el("button", { type: "button", class: "btn btn-sm btn-danger", text: state.lang === "en" ? "Reset Usage" : "صفرکردن مصرف" });

    saveBtn.onclick = async function () {
      setButtonLoading(saveBtn, "...");
      try {
        await apiPost("/api/v1/quota/update", {
          limit_gb: parseFloat(gbInp.value || "0") || 0,
          warn_percent: parseFloat(warnInp.value || "80") || 80,
          enforce: enfChk.checked,
          restart_at_utc: schedInp.value.trim()
        });
        toast(state.lang === "en" ? "Quota saved" : "سهمیه ذخیره شد", "ok");
        closeModal();
        refreshAll();
      } catch (e) {
        toast(e.message, "bad");
      } finally {
        clearButtonLoading(saveBtn);
      }
    };

    resetBtn.onclick = async function () {
      setButtonLoading(resetBtn, "...");
      try {
        await apiPost("/api/v1/quota/reset", {});
        toast(state.lang === "en" ? "Quota counters reset" : "مصرف سهمیه صفر شد", "ok");
        closeModal();
        refreshAll();
      } catch (e) {
        toast(e.message, "bad");
      } finally {
        clearButtonLoading(resetBtn);
      }
    };

    const body = el("div", { class: "stack-gap" },
      el("div", { class: "form-2col" },
        el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Limit (GB, 0=unlimited)" : "سقف حجم (GB - صفر=نامحدود)" }), gbInp),
        el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Warn At (%)" : "هشدار در درصد (%)" }), warnInp)
      ),
      el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Scheduled Daily Restart (HH:MM UTC)" : "ساعت ری‌استارت روزانه (UTC - مثلاً 04:30)" }), schedInp),
      el("label", { class: "scope-chk" }, enfChk, el("span", { text: state.lang === "en" ? "Enforce hard cap when reached" : "محدودکردن ترافیک هنگام تکمیل سقف" }))
    );

    openModal(t("quota_cfg_btn", "تنظیم سهمیه"), body, [
      resetBtn,
      el("button", { type: "button", class: "btn btn-sm", text: t("close_btn", "بستن"), onclick: closeModal }),
      saveBtn
    ], trigger);
  }

  function openRestartModal(trigger) {
    const cliCmd = "sudo systemctl restart raah-daro";
    const copyCliBtn = el("button", { type: "button", class: "mini-link-btn", text: t("copy_btn", "کپی") });
    copyCliBtn.onclick = function () { copyToClipboard(cliCmd, copyCliBtn, t("copied_btn", "کپی شد")); };

    const botRestartBtn = el("button", { type: "button", class: "btn btn-sm", text: t("bot_restart_btn", "ری‌استارت ربات تلگرام") });
    botRestartBtn.onclick = function () {
      runAction(botRestartBtn, async function () {
        const d = await apiPost("/api/v1/panel/bot/service", { action: "restart" });
        toast(d.message || "Bot restarted", "ok");
      });
    };

    const probeNowBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("refresh_btn", "بروزرسانی و پایش فوری") });
    probeNowBtn.onclick = function () {
      closeModal();
      refreshAll({ showLoading: true });
    };

    const body = el("div", { class: "stack-gap" },
      el("div", { class: "cli-row" },
        el("code", { class: "cli-code", text: cliCmd }),
        copyCliBtn
      ),
      el("div", { class: "head-actions" }, botRestartBtn)
    );
    const closeBtn = el("button", { type: "button", class: "btn", text: t("close_btn", "بستن") });
    closeBtn.onclick = closeModal;

    openModal(t("qa_restart", "راه‌اندازی مجدد"), body, [closeBtn, probeNowBtn], trigger);
  }

  function openAddMapModal(trigger, prefill) {
    const pf = prefill || {};
    const inListen = el("input", { id: "map-listen", type: "text", class: "input mono ltr-val", value: pf.listen_addr || "0.0.0.0:443" });
    const inTarget = el("input", { id: "map-target", type: "text", class: "input mono ltr-val", value: pf.target_addr || "127.0.0.1:443" });
    const selProto = el("select", { id: "map-proto", class: "select-input mono ltr-val" },
      el("option", { value: "tcp", text: "TCP" }),
      el("option", { value: "udp", text: "UDP" })
    );
    selProto.value = pf.protocol === "udp" ? "udp" : "tcp";
    const inQuotaGB = el("input", { id: "map-quota-gb", type: "number", min: "0", step: "0.5", class: "input mono ltr-val", value: "0", placeholder: "0" });
    const inRateMbps = el("input", { id: "map-rate-mbps", type: "number", min: "0", step: "1", class: "input mono ltr-val", value: "0", placeholder: "0" });

    const proxySwitch = el("button", {
      type: "button",
      id: "map-proxy-switch",
      class: "switch-btn",
      role: "switch",
      "aria-checked": pf.proxy_protocol === "v2" ? "true" : "false",
      "aria-label": "PROXY v2"
    }, el("span", { class: "switch-knob" }));
    proxySwitch.onclick = function () {
      proxySwitch.setAttribute("aria-checked", proxySwitch.getAttribute("aria-checked") !== "true" ? "true" : "false");
    };

    const errBox = el("div", { class: "field-error hidden" });
    const body = el("div", { class: "stack-gap" },
      el("div", { class: "form-2col" },
        el("div", { class: "field" }, el("label", { for: "map-listen", text: state.lang === "en" ? "Listen" : "مبدا (Listen)" }), inListen),
        el("div", { class: "field" }, el("label", { for: "map-target", text: state.lang === "en" ? "Target" : "مقصد (Target)" }), inTarget)
      ),
      el("div", { class: "field" }, el("label", { for: "map-proto", text: state.lang === "en" ? "Protocol" : "پروتکل" }), selProto),
      el("div", { class: "form-2col" },
        el("div", { class: "field" }, el("label", { for: "map-quota-gb", text: state.lang === "en" ? "Port Quota (GB, 0=unlimited)" : "سهمیه پورت (GB - صفر=نامحدود)" }), inQuotaGB),
        el("div", { class: "field" }, el("label", { for: "map-rate-mbps", text: state.lang === "en" ? "Rate Cap (Mbps, 0=unlimited)" : "سقف سرعت (Mbps - صفر=نامحدود)" }), inRateMbps)
      ),
      el("div", { class: "switch-row" },
        el("span", { class: "switch-label", text: "PROXY protocol v2 (TCP)" }),
        proxySwitch
      ),
      errBox
    );

    const cancelBtn = el("button", { type: "button", class: "btn", text: state.lang === "en" ? "Cancel" : "انصراف" });
    cancelBtn.onclick = closeModal;

    const saveBtn = el("button", { type: "button", class: "btn btn-primary", text: t("save_apply_btn", "ثبت") });
    saveBtn.onclick = function () {
      const listen = inListen.value.trim();
      const target = inTarget.value.trim();
      const proto = selProto.value;
      const proxyProto = (proto === "tcp" && proxySwitch.getAttribute("aria-checked") === "true") ? "v2" : "none";
      const qGB = parseFloat(inQuotaGB.value || "0") || 0;
      const rMbps = parseFloat(inRateMbps.value || "0") || 0;
      if (!listen || !target) {
        errBox.textContent = state.lang === "en" ? "Listen and target required" : "مبدا و مقصد الزامی است";
        errBox.classList.remove("hidden");
        return;
      }
      saveBtn.disabled = true;
      apiPost("/api/v1/mappings/add", {
        listen_addr: listen,
        target_addr: target,
        protocol: proto,
        proxy_protocol: proxyProto,
        quota_bytes: qGB > 0 ? Math.round(qGB * 1e9) : 0,
        rate_limit_mbps: rMbps > 0 ? rMbps : 0
      }).then(function (res) {
        closeModal();
        toast(res && res.hot_applied ? "Active" : "Saved", "ok");
        return refreshAll();
      }).catch(function (err) {
        errBox.textContent = err.message;
        errBox.classList.remove("hidden");
      }).finally(function () {
        saveBtn.disabled = false;
      });
    };

    openModal(t("add_port_btn", "+ افزودن پورت"), body, [cancelBtn, saveBtn], trigger);
  }

  function openMappingLimitsModal(entry, trigger) {
    const r = (entry && entry.rule) || {};
    const curGB = Number(r.quota_bytes || 0) > 0 ? (Number(r.quota_bytes) / 1e9).toFixed(2) : "0";
    const gbInp = el("input", { type: "number", min: "0", step: "0.5", class: "input mono ltr-val", value: curGB });
    const rateInp = el("input", { type: "number", min: "0", step: "1", class: "input mono ltr-val", value: String(r.rate_limit_mbps || 0) });
    const resetChk = el("input", { type: "checkbox" });

    const saveBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("save_btn", "ذخیره") });
    saveBtn.onclick = async function () {
      setButtonLoading(saveBtn, "...");
      try {
        const qGB = parseFloat(gbInp.value || "0") || 0;
        const rMbps = parseFloat(rateInp.value || "0") || 0;
        await apiPost("/api/v1/mappings/limits", {
          id: r.id,
          quota_bytes: qGB > 0 ? Math.round(qGB * 1e9) : 0,
          rate_limit_mbps: rMbps > 0 ? rMbps : 0,
          reset_usage: resetChk.checked
        });
        toast(state.lang === "en" ? "Port limits updated" : "محدودیت پورت ذخیره شد", "ok");
        closeModal();
        refreshAll();
      } catch (err) {
        toast(err.message, "bad");
      } finally {
        clearButtonLoading(saveBtn);
      }
    };

    const body = el("div", { class: "stack-gap" },
      el("div", { class: "kv-banner mono ltr-val", text: (r.listen_addr || "-") + " -> " + (r.target_addr || "-") }),
      el("div", { class: "form-2col" },
        el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Port Quota (GB, 0=unlimited)" : "سهمیه حجم (GB)" }), gbInp),
        el("div", { class: "field" }, el("label", { text: state.lang === "en" ? "Rate Limit (Mbps, 0=unlimited)" : "سقف سرعت (Mbps)" }), rateInp)
      ),
      el("label", { class: "scope-chk" }, resetChk, el("span", { text: state.lang === "en" ? "Reset accumulated port usage" : "صفرکردن مصرف فعلی این پورت" }))
    );

    openModal(state.lang === "en" ? "Port Quota & Rate" : "سهمیه و سرعت پورت", body, [
      el("button", { type: "button", class: "btn btn-sm", text: t("close_btn", "بستن"), onclick: closeModal }),
      saveBtn
    ], trigger);
  }

  async function open3xuiModal(trigger) {
    const wrap = el("div", { class: "stack-gap" },
      el("div", { class: "inline-loading-bar", role: "status" },
        el("span", { class: "spinner-sm", "aria-hidden": "true" }),
        el("span", { text: "Scanning Xray / 3x-ui..." })
      )
    );
    const closeBtn = el("button", { type: "button", class: "btn", text: t("close_btn", "بستن") });
    closeBtn.onclick = closeModal;
    openModal(t("sync_xui_btn", "همگام‌سازی Xray / 3x-ui"), wrap, [closeBtn], trigger, { wide: true });

    try {
      const res = await apiGet("/api/v1/integrate/discover");
      if ($("dialog-backdrop").classList.contains("hidden")) return;
      clearEl(wrap);
      const suggestions = (res && res.suggestions) || [];
      if (suggestions.length === 0) {
        wrap.appendChild(el("div", { class: "code-snippet", text: "sudo raah-daro integrate discover --xray-config /usr/local/x-ui/bin/config.json" }));
        return;
      }

      const existingKeys = new Set();
      for (const m of ((state.mappings && state.mappings.mappings) || [])) {
        const mr = m.rule || {};
        if (mr.listen_addr) {
          existingKeys.add(String(mr.protocol || "tcp").toLowerCase() + "|" + String(mr.listen_addr).toLowerCase());
        }
      }

      const items = suggestions.map(function (s, idx) {
        const rule = s.rule || {};
        const proto = String(rule.protocol || "tcp").toLowerCase() || "tcp";
        const key = proto + "|" + String(rule.listen_addr || "").toLowerCase();
        const isSkipped = s.action === "skip" || !rule.listen_addr || !rule.target_addr;
        const isExisting = s.action === "already_mapped" || existingKeys.has(key);
        const selectable = !isSkipped && !isExisting;
        return { idx: idx, s: s, rule: rule, proto: proto, isSkipped: isSkipped, isExisting: isExisting, selectable: selectable, checked: selectable && state.controlsEnabled };
      });
      const selectableItems = items.filter(function (it) { return it.selectable; });

      const countBadge = el("span", { class: "badge badge-info", text: "" });
      const selectAllCb = el("input", { type: "checkbox", class: "discover-check", id: "discover-select-all" });
      selectAllCb.disabled = !state.controlsEnabled || selectableItems.length === 0;

      let forceTCPProxyV2 = false;
      const proxySwitch = el("button", {
        type: "button",
        class: "switch-btn",
        role: "switch",
        "aria-checked": "false",
        "aria-label": "Force PROXY v2"
      }, el("span", { class: "switch-knob" }));
      proxySwitch.disabled = !state.controlsEnabled || selectableItems.length === 0;
      proxySwitch.onclick = function () {
        forceTCPProxyV2 = !forceTCPProxyV2;
        proxySwitch.setAttribute("aria-checked", forceTCPProxyV2 ? "true" : "false");
      };

      const errBox = el("div", { class: "field-error hidden" });
      const submitBtn = el("button", { type: "button", class: "btn btn-primary ctrl-need", text: t("save_apply_btn", "ثبت") });

      const updateSummary = function () {
        const cnt = selectableItems.filter(function (it) { return it.checked; }).length;
        countBadge.textContent = cnt + " / " + selectableItems.length;
        selectAllCb.checked = selectableItems.length > 0 && cnt === selectableItems.length;
        submitBtn.disabled = !state.controlsEnabled || cnt === 0;
      };

      const listEl = el("div", { class: "discover-list" });
      for (const it of items) {
        const cbId = "discover-item-" + it.idx;
        const cb = el("input", { type: "checkbox", class: "discover-check", id: cbId });
        cb.checked = it.checked;
        cb.disabled = !state.controlsEnabled || !it.selectable;
        const itemRow = el("div", { class: "discover-item" + (it.checked ? " is-selected" : "") + (!it.selectable ? " is-disabled" : "") },
          el("label", { class: "discover-item-label", for: cbId },
            cb,
            el("div", { class: "discover-item-body" },
              el("div", { class: "discover-item-title" },
                el("span", { text: it.s.inbound_ref || ("#" + (it.idx + 1)) }),
                el("span", { class: "badge badge-muted mono ltr-val", text: it.proto.toUpperCase() }),
                it.isExisting ? el("span", { class: "badge badge-ok", text: "Mapped" }) : null,
                it.isSkipped ? el("span", { class: "badge badge-warn", text: "Skip" }) : null
              ),
              el("div", { class: "discover-item-meta mono ltr-val", text: (it.rule.listen_addr || "-") + " -> " + (it.rule.target_addr || "-") })
            )
          )
        );
        cb.addEventListener("change", function () {
          it.checked = cb.checked;
          itemRow.classList.toggle("is-selected", it.checked);
          updateSummary();
        });
        it._cb = cb;
        it._row = itemRow;
        listEl.appendChild(itemRow);
      }

      selectAllCb.addEventListener("change", function () {
        for (const it of selectableItems) {
          it.checked = selectAllCb.checked;
          if (it._cb) it._cb.checked = selectAllCb.checked;
          if (it._row) it._row.classList.toggle("is-selected", selectAllCb.checked);
        }
        updateSummary();
      });

      wrap.append(
        el("div", { class: "discover-toolbar" },
          el("label", { class: "check-label", for: "discover-select-all" }, selectAllCb, el("span", { text: state.lang === "en" ? "Select All" : "انتخاب همه" })),
          countBadge
        ),
        el("div", { class: "switch-row" }, el("span", { class: "switch-label", text: "PROXY v2 (TCP)" }), proxySwitch),
        listEl,
        errBox
      );

      submitBtn.onclick = function () {
        const chosen = selectableItems.filter(function (it) { return it.checked; });
        if (chosen.length === 0) return;
        const rulesPayload = chosen.map(function (it) {
          let proxyProto = it.rule.proxy_protocol || "none";
          if (it.proto === "udp") proxyProto = "none";
          else if (forceTCPProxyV2) proxyProto = "v2";
          return {
            listen_addr: it.rule.listen_addr,
            target_addr: it.rule.target_addr,
            protocol: it.proto,
            proxy_protocol: proxyProto
          };
        });
        submitBtn.disabled = true;
        apiPost("/api/v1/mappings/batch", { rules: rulesPayload }).then(function (batchRes) {
          closeModal();
          toast((batchRes && batchRes.added_count || rulesPayload.length) + " rules applied", "ok");
          return refreshAll();
        }).catch(function (err) {
          errBox.textContent = err.message;
          errBox.classList.remove("hidden");
          updateSummary();
        });
      };

      const footEl = $("dialog-foot");
      if (footEl) {
        clearEl(footEl);
        footEl.append(closeBtn, submitBtn);
      }
      updateSummary();
    } catch (err) {
      if ($("dialog-backdrop").classList.contains("hidden")) return;
      clearEl(wrap);
      wrap.appendChild(el("div", { class: "inline-error", text: err.message }));
    }
  }

  async function openPairModal(trigger) {
    if (pairingPollTimer) {
      clearInterval(pairingPollTimer);
      pairingPollTimer = null;
    }

    const wrap = el("div", { class: "stack-gap" },
      el("div", { class: "inline-loading-bar" }, el("span", { class: "spinner-sm" }), el("span", { text: "Loading node info..." }))
    );
    const closeBtn = el("button", { type: "button", class: "btn", text: t("close_btn", "بستن") });
    closeBtn.onclick = closeModal;
    openModal(t("pair_center_btn", "مرکز جفت‌سازی"), wrap, [closeBtn], trigger, { wide: true });

    let info;
    try {
      info = await apiGet("/api/v1/pair/info");
      state.pairInfo = info;
    } catch (e) {
      clearEl(wrap);
      wrap.appendChild(el("div", { class: "inline-error", text: e.message || e }));
      return;
    }
    clearEl(wrap);

    const fpWrap = el("span", { class: "secret-inline" });
    renderMaskedSecret(fpWrap, shortFingerprint(info.fingerprint), info.fingerprint || "-", info.fingerprint || "-");

    wrap.appendChild(el("div", { class: "kv-banner" },
      el("div", { class: "head-actions" },
        el("strong", { class: "mono ltr-val", text: info.node_id }),
        el("span", { class: "badge badge-info", text: roleLabel(info.role) })
      ),
      fpWrap
    ));

    const tabListen = el("button", { type: "button", class: "subpill", role: "tab", "aria-selected": "true", text: state.lang === "en" ? "Listen (Issue Code)" : "صدور کد" });
    const tabJoin = el("button", { type: "button", class: "subpill", role: "tab", "aria-selected": "false", text: state.lang === "en" ? "Join (Enter Code)" : "اتصال با کد" });
    wrap.appendChild(el("div", { class: "subpills" }, tabListen, tabJoin));

    const bodyArea = el("div", { class: "stack-gap" });
    wrap.appendChild(bodyArea);

    function renderListen() {
      tabListen.setAttribute("aria-selected", "true");
      tabJoin.setAttribute("aria-selected", "false");
      clearEl(bodyArea);

      const pubInp = el("input", { type: "text", class: "input mono ltr-val", value: info.public_hint ? (info.public_hint + ":8443") : "0.0.0.0:8443", placeholder: "203.0.113.10:8443" });
      const bindInp = el("input", { type: "text", class: "input mono ltr-val", value: "0.0.0.0:8443" });
      const startBtn = el("button", { type: "button", class: "btn btn-primary", text: state.lang === "en" ? "Generate RD1 Code" : "صدور کد جفت‌سازی" });
      const activeArea = el("div", { class: "stack-gap hidden" });

      bodyArea.append(
        el("div", { class: "form-2col" },
          el("div", { class: "field" }, el("label", { text: "Public Host:Port" }), pubInp),
          el("div", { class: "field" }, el("label", { text: "Bind" }), bindInp)
        ),
        el("div", { class: "head-actions" }, startBtn),
        activeArea
      );

      function showSession(sess) {
        activeArea.classList.remove("hidden");
        clearEl(activeArea);
        const cpBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: t("copy_btn", "کپی") });
        cpBtn.onclick = function () { copyToClipboard(sess.code, cpBtn, t("copied_btn", "کپی شد")); };
        const cancelBtn = el("button", { type: "button", class: "btn btn-sm btn-danger", text: state.lang === "en" ? "Cancel" : "توقف" });
        cancelBtn.onclick = async function () {
          await apiPost("/api/v1/pair/cancel", {}).catch(function () {});
          activeArea.classList.add("hidden");
          startBtn.disabled = false;
        };
        activeArea.append(
          el("div", { class: "code-snippet", text: sess.code }),
          sess.qr_data_uri ? el("div", { class: "qr-wrap" }, el("div", { class: "qr-frame" }, el("img", { src: sess.qr_data_uri, alt: "QR" }))) : null,
          el("div", { class: "head-actions" }, cpBtn, cancelBtn)
        );

        if (pairingPollTimer) clearInterval(pairingPollTimer);
        pairingPollTimer = setInterval(async function () {
          try {
            const st = await apiGet("/api/v1/pair/status");
            if (!st.active && st.status === "paired") {
              clearInterval(pairingPollTimer);
              pairingPollTimer = null;
              toast("Paired!", "ok");
              closeModal();
              refreshAll();
            }
          } catch (_) {}
        }, 1800);
      }

      if (info.active_listener && info.active_code) {
        startBtn.disabled = true;
        showSession({ code: info.active_code, qr_data_uri: info.active_qr });
      }

      startBtn.onclick = async function () {
        setButtonLoading(startBtn, "...");
        try {
          const res = await apiPost("/api/v1/pair/listen", {
            public: pubInp.value.trim(),
            bind: bindInp.value.trim(),
            ttl_seconds: 600
          });
          clearButtonLoading(startBtn);
          startBtn.disabled = true;
          showSession(res);
          refreshAll();
        } catch (e) {
          clearButtonLoading(startBtn);
          toast(e.message, "bad");
        }
      };
    }

    function renderJoin() {
      if (pairingPollTimer) { clearInterval(pairingPollTimer); pairingPollTimer = null; }
      tabListen.setAttribute("aria-selected", "false");
      tabJoin.setAttribute("aria-selected", "true");
      clearEl(bodyArea);

      const codeInp = el("textarea", { class: "input mono ltr-val", rows: "3", placeholder: "RD1-..." });
      const decodeBtn = el("button", { type: "button", class: "btn btn-sm", text: state.lang === "en" ? "Verify" : "بررسی" });
      const joinBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", text: state.lang === "en" ? "Pair Now" : "اتصال" });
      const outBox = el("div", { class: "notice-box hidden" });

      decodeBtn.onclick = async function () {
        const raw = codeInp.value.trim();
        if (!raw) return;
        setButtonLoading(decodeBtn, "...");
        try {
          const d = await apiPost("/api/v1/pair/decode", { code: raw });
          outBox.className = "notice-box " + (d.expired ? "is-warn" : "is-ok");
          outBox.textContent = d.address + " (" + shortFingerprint(d.fingerprint) + ")";
        } catch (e) {
          outBox.className = "notice-box is-bad";
          outBox.textContent = e.message;
        } finally {
          clearButtonLoading(decodeBtn);
        }
      };

      joinBtn.onclick = async function () {
        const raw = codeInp.value.trim();
        if (!raw) return;
        setButtonLoading(joinBtn, "...");
        try {
          await apiPost("/api/v1/pair/join", { code: raw, timeout_seconds: 20 });
          toast("Paired!", "ok");
          closeModal();
          refreshAll();
        } catch (e) {
          outBox.className = "notice-box is-bad";
          outBox.textContent = e.message;
        } finally {
          clearButtonLoading(joinBtn);
        }
      };

      bodyArea.append(
        el("div", { class: "field" }, el("label", { text: "RD1-... Code" }), codeInp),
        el("div", { class: "head-actions" }, decodeBtn, joinBtn),
        outBox
      );
    }

    tabListen.onclick = renderListen;
    tabJoin.onclick = renderJoin;
    renderListen();
  }

  function openRevokeConfirm(nodeID, trigger) {
    openConfirmModal({
      title: t("delete_btn", "حذف"),
      message: state.lang === "en" ? "Revoke peer and close sessions?" : "دسترسی این همتا لغو شود؟",
      code: nodeID,
      confirmLabel: t("delete_btn", "حذف"),
      trigger: trigger,
      onConfirm: function () {
        runAction(trigger, async function () {
          await apiPost("/api/v1/peers/remove", { node_id: nodeID });
          toast("Peer removed", "warn");
        });
      }
    });
  }

  /* =========================================================
     EVENT WIRING & BOOTSTRAP
  ========================================================= */
  function bindEvents() {
    bindOverviewTools();
    document.querySelectorAll('.nav-item[role="tab"], .mtab-btn[role="tab"]').forEach(function (btn) {
      btn.addEventListener("click", function () { setTab(btn.getAttribute("data-tab")); });
    });

    document.querySelectorAll(".subpill[data-subtab]").forEach(function (btn) {
      btn.addEventListener("click", function () { setManageSubtab(btn.getAttribute("data-subtab")); });
    });

    document.querySelectorAll('[role="tablist"]').forEach(function (list) {
      list.addEventListener("keydown", function (e) {
        if (e.key !== "ArrowLeft" && e.key !== "ArrowRight" && e.key !== "Home" && e.key !== "End") return;
        const tabs = Array.from(list.querySelectorAll('[role="tab"]'));
        const cur = tabs.indexOf(document.activeElement);
        if (cur === -1 || tabs.length === 0) return;
        e.preventDefault();
        const rtl = document.documentElement.dir === "rtl";
        let next = cur;
        if (e.key === "Home") next = 0;
        else if (e.key === "End") next = tabs.length - 1;
        else if ((e.key === "ArrowRight" && !rtl) || (e.key === "ArrowLeft" && rtl)) next = (cur + 1) % tabs.length;
        else next = (cur - 1 + tabs.length) % tabs.length;
        tabs[next].focus();
        tabs[next].click();
      });
    });

    document.addEventListener("click", function (e) {
      const jump = e.target.closest("[data-jump]");
      if (jump) {
        setTab(jump.getAttribute("data-jump"));
        return;
      }
      const modeBtn = e.target.closest(".seg-btn");
      if (modeBtn && !modeBtn.disabled) {
        const mode = modeBtn.getAttribute("data-mode");
        runAction(modeBtn, async function () {
          await apiPost("/api/v1/policy/mode", { mode: mode });
          toast("Policy: " + mode, "ok");
        });
      }
    });

    const toggleTheme = function () { setTheme(state.theme === "dark" ? "light" : "dark"); };
    const toggleLang = function () { setLanguage(state.lang === "fa" ? "en" : "fa"); };

    if ($("btn-theme")) $("btn-theme").onclick = toggleTheme;
    if ($("btn-theme-mob")) $("btn-theme-mob").onclick = toggleTheme;
    if ($("btn-login-theme")) $("btn-login-theme").onclick = toggleTheme;
    if ($("btn-lang")) $("btn-lang").onclick = toggleLang;
    if ($("btn-lang-mob")) $("btn-lang-mob").onclick = toggleLang;
    if ($("btn-login-lang")) $("btn-login-lang").onclick = toggleLang;

    if ($("btn-login-pass-eye")) {
      $("btn-login-pass-eye").onclick = function () {
        const inp = $("login-password");
        if (inp) inp.type = inp.type === "password" ? "text" : "password";
      };
    }

    if ($("login-form")) $("login-form").addEventListener("submit", handleLoginSubmit);
    if ($("btn-passkey-signin")) $("btn-passkey-signin").addEventListener("click", handlePasskeySignIn);
    if ($("btn-logout")) $("btn-logout").addEventListener("click", handleLogout);
    if ($("btn-logout-mob")) $("btn-logout-mob").addEventListener("click", handleLogout);

    if ($("btn-refresh-now")) {
      $("btn-refresh-now").addEventListener("click", function () {
        runAction(this, async function () {}, "...");
      });
    }
    if ($("btn-global-retry")) {
      $("btn-global-retry").addEventListener("click", function () { refreshAll({ showLoading: true }); });
    }
    if ($("btn-goto-security")) {
      $("btn-goto-security").addEventListener("click", function () {
        setManageSubtab("security");
        setTab("manage");
      });
    }

    if ($("btn-live-toggle")) {
      $("btn-live-toggle").addEventListener("click", function () {
        state.paused = !state.paused;
        this.setAttribute("aria-pressed", state.paused ? "true" : "false");
        const span = $("live-text") && $("live-text").querySelector("[data-i18n]");
        if (span) span.textContent = state.paused ? t("paused_label", "متوقف") : t("live_label", "زنده");
        renderOverview();
      });
    }

    // Overview Quick Actions & Quota
    if ($("btn-ov-copy-pair")) {
      $("btn-ov-copy-pair").addEventListener("click", function () { handleQuickCopyPair(this); });
    }
    if ($("btn-ov-copy-setup")) {
      $("btn-ov-copy-setup").addEventListener("click", function () { handleQuickCopySetup(this); });
    }
    if ($("btn-ov-paste-setup")) {
      $("btn-ov-paste-setup").addEventListener("click", function () { openSetupLinkModal(this); });
    }
    if ($("btn-ov-quota")) {
      $("btn-ov-quota").addEventListener("click", function () { openQuotaModal(this); });
    }
    if ($("btn-ov-drain")) {
      $("btn-ov-drain").addEventListener("click", function () { handleQuickDrain(this); });
    }
    if ($("btn-ov-restart")) {
      $("btn-ov-restart").addEventListener("click", function () { openRestartModal(this); });
    }
    if ($("btn-ov-probe-net")) {
      $("btn-ov-probe-net").addEventListener("click", function () {
        const b = this;
        runAction(b, async function () {
          const tel = await apiGet("/api/v1/ops/telemetry?probe=1");
          if (tel) {
            state.opsTelemetry = tel;
            state.netProbes = tel.net_probes || [];
          }
          toast(state.lang === "en" ? "Open-internet check finished" : "بررسی دسترسی اینترنت آزاد انجام شد", "ok");
        });
      });
    }

    // Link Test + Speedcheck
    document.querySelectorAll("#lt-preset-group .preset-card").forEach(function (btn) {
      btn.addEventListener("click", function () {
        state.ltMode = btn.getAttribute("data-mode") || "quick";
        document.querySelectorAll("#lt-preset-group .preset-card").forEach(function (other) {
          other.setAttribute("aria-pressed", other === btn ? "true" : "false");
        });
      });
    });
    if ($("btn-cancel-linktest")) {
      $("btn-cancel-linktest").addEventListener("click", function () { cancelLinkTestJob(); });
    }
    if ($("btn-lt-apply-best")) {
      $("btn-lt-apply-best").addEventListener("click", function () {
        const bs = state.linktestReport && state.linktestReport.best_settings;
        if (bs && bs.protocol) applyLinktestCarrier(bs.protocol, this);
      });
    }
    if ($("btn-ops-tune")) {
      $("btn-ops-tune").addEventListener("click", function () {
        runAction(this, async function () {
          const res = await apiPost("/api/v1/ops/tune", { dry_run: false });
          toast((state.lang === "en" ? "Kernel tuned: " : "بهینه‌سازی کرنل اعمال شد: ") + (res && res.applied ? res.applied : 0), "ok");
        });
      });
    }
    if ($("btn-ops-clock-sync")) {
      $("btn-ops-clock-sync").addEventListener("click", function () {
        runAction(this, async function () {
          const res = await apiPost("/api/v1/ops/clock-sync", { apply: true });
          const skew = res && res.clock_skew_sec != null ? res.clock_skew_sec : 0;
          toast((state.lang === "en" ? "Clock checked (skew " : "ساعت بررسی شد (اختلاف ") + skew + "s)", "ok");
        });
      });
    }
    if ($("btn-lt-serve-start")) {
      $("btn-lt-serve-start").addEventListener("click", function () { startLinkTestServer(this); });
    }
    if ($("btn-lt-serve-stop")) {
      $("btn-lt-serve-stop").addEventListener("click", function () { stopLinkTestServer(this); });
    }
    if ($("btn-lt-serve-copy")) {
      $("btn-lt-serve-copy").addEventListener("click", function () {
        const txt = ($("lt-serve-code") && $("lt-serve-code").textContent || "").trim();
        if (txt && txt !== "—") copyText(txt, this);
      });
    }
    if ($("lt-token")) {
      $("lt-token").addEventListener("input", function () {
        applyPastedLinktestCode(this.value);
      });
    }
    if ($("linktest-form")) $("linktest-form").addEventListener("submit", handleLinkTestSubmit);
    bindSpoofReview();
    if (typeof bindLocalProxyControls === "function") bindLocalProxyControls();
    if (typeof initCoordinatorUI === "function") initCoordinatorUI();
    if ($("btn-start-speedtest")) $("btn-start-speedtest").addEventListener("click", runSpeedTest);

    // Tunnels & Ports
    if ($("btn-save-fallback")) {
      $("btn-save-fallback").addEventListener("click", function () {
        const eps = ($("fb-endpoints") && $("fb-endpoints").value || "")
          .split(",").map(function (x) { return x.trim(); }).filter(Boolean);
        const en = Boolean($("fb-enabled") && $("fb-enabled").checked);
        runAction(this, async function () {
          await apiPost("/api/v1/policy/fallback", { enabled: en, backup_endpoints: eps });
          toast(state.lang === "en" ? "CDN fallback saved" : "تنظیمات پشتیبان CDN ذخیره شد", "ok");
        });
      });
    }
    if ($("btn-unpin-all")) {
      $("btn-unpin-all").addEventListener("click", function () {
        runAction(this, async function () {
          await apiPost("/api/v1/policy/pin", { unpin: true });
          toast("Unpinned", "ok");
        });
      });
    }
    if ($("btn-add-map")) $("btn-add-map").addEventListener("click", function () { openAddMapModal(this); });
    if ($("btn-scan-3xui")) $("btn-scan-3xui").addEventListener("click", function () { open3xuiModal(this); });

    // Manage: Backup & Peers
    if ($("btn-open-pair")) $("btn-open-pair").addEventListener("click", function () { openPairModal(this); });
    if ($("btn-run-doctor")) {
      $("btn-run-doctor").addEventListener("click", function () {
        runAction(this, async function () { toast("Doctor refreshed", "ok"); });
      });
    }
    if ($("log-filter")) {
      $("log-filter").addEventListener("change", function () {
        state.logFilter = this.value;
        renderLogEntries();
      });
    }
    if ($("btn-clear-logs")) {
      $("btn-clear-logs").addEventListener("click", function () {
        state.logs = [];
        renderLogEntries();
      });
    }

    // Dialog close
    if ($("dialog-close")) $("dialog-close").addEventListener("click", closeModal);
    if ($("dialog-backdrop")) {
      $("dialog-backdrop").addEventListener("click", function (e) {
        if (e.target === $("dialog-backdrop")) closeModal();
      });
    }
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && $("dialog-backdrop") && !$("dialog-backdrop").classList.contains("hidden")) {
        closeModal();
      }
    });

    // Manage: Security & Settings
    if ($("set-tls-mode")) {
      $("set-tls-mode").addEventListener("change", function () { toggleCustomTLSFields(this.value); });
    }
    if ($("set-controls-switch")) {
      $("set-controls-switch").addEventListener("click", function () {
        this.setAttribute("aria-checked", this.getAttribute("aria-checked") !== "true" ? "true" : "false");
      });
    }
    if ($("btn-toggle-base-path")) {
      $("btn-toggle-base-path").addEventListener("click", function () {
        const inp = $("set-base-path");
        if (!inp) return;
        const showing = inp.type === "text";
        inp.type = showing ? "password" : "text";
        this.textContent = showing ? t("show_btn", "نمایش") : t("hide_btn", "مخفی");
        this.setAttribute("aria-pressed", showing ? "false" : "true");
      });
    }

    function submitSettings(extra) {
      const btn = $("btn-save-panel-settings");
      setButtonLoading(btn, "...");
      const payload = Object.assign({
        listen_addr: $("set-listen-addr").value.trim(),
        base_path: $("set-base-path").value.trim(),
        tls_mode: $("set-tls-mode").value,
        tls_cert_path: $("set-tls-cert").value.trim(),
        tls_key_path: $("set-tls-key").value.trim(),
        controls_enabled: $("set-controls-switch").getAttribute("aria-checked") === "true"
      }, extra || {});
      apiPost("/api/v1/panel/settings", payload).then(function (res) {
        renderSettingsView(res);
        if (res && res.redirect_url && (res.redirect_url !== (window.location.origin + window.location.pathname))) {
          setTimeout(function () { window.location.assign(res.redirect_url); }, 650);
          return;
        }
        toast("Saved", "ok");
        return refreshAll();
      }).catch(function (err) {
        toast(err.message, "bad");
      }).finally(function () {
        clearButtonLoading(btn);
      });
    }

    if ($("btn-save-panel-settings")) $("btn-save-panel-settings").addEventListener("click", function () { submitSettings({}); });
    if ($("btn-rand-port")) $("btn-rand-port").addEventListener("click", function () { submitSettings({ generate_random_port: true }); });
    if ($("btn-rand-path")) $("btn-rand-path").addEventListener("click", function () { submitSettings({ generate_random_path: true }); });

    if ($("btn-apply-domain")) $("btn-apply-domain").addEventListener("click", applyDomain);
    if ($("btn-save-credentials")) {
      $("btn-save-credentials").addEventListener("click", function () {
        const btn = this;
        setButtonLoading(btn, "...");
        apiPost("/api/v1/panel/credentials", {
          current_password: $("cred-current-pass").value,
          username: $("cred-username").value.trim(),
          new_password: $("cred-new-pass").value
        }).then(function () {
          $("cred-current-pass").value = "";
          $("cred-new-pass").value = "";
          toast("Updated", "ok");
          return loadManageData();
        }).catch(function (err) {
          toast(err.message, "bad");
        }).finally(function () {
          clearButtonLoading(btn);
        });
      });
    }

    if ($("btn-totp-setup")) {
      $("btn-totp-setup").addEventListener("click", function () {
        const btn = this;
        setButtonLoading(btn, "...");
        apiPost("/api/v1/panel/totp/setup", {}).then(function (res) {
          state.pendingTOTPSecret = res.secret || "";
          $("totp-qr-img").src = res.qr_svg_data_uri || "";
          $("totp-secret-text").textContent = res.secret || "";
          $("totp-wizard").classList.remove("hidden");
        }).catch(function (err) {
          toast(err.message, "bad");
        }).finally(function () {
          clearButtonLoading(btn);
        });
      });
    }

    if ($("btn-totp-enable")) {
      $("btn-totp-enable").addEventListener("click", function () {
        const code = ($("totp-verify-code").value || "").trim();
        if (!state.pendingTOTPSecret || !code) return;
        const btn = this;
        setButtonLoading(btn, "...");
        apiPost("/api/v1/panel/totp/enable", { secret: state.pendingTOTPSecret, code: code }).then(function (res) {
          $("totp-wizard").classList.add("hidden");
          $("totp-verify-code").value = "";
          state.pendingTOTPSecret = "";
          if (res && res.recovery_codes) showRecoveryCodes(res.recovery_codes);
          toast("2FA Enabled", "ok");
          return loadManageData();
        }).catch(function (err) {
          toast(err.message, "bad");
        }).finally(function () {
          clearButtonLoading(btn);
        });
      });
    }

    if ($("btn-regen-recovery")) {
      $("btn-regen-recovery").addEventListener("click", function () {
        const btn = this;
        openConfirmModal({
          title: t("regen_rec_btn", "تولید مجدد کد"),
          message: "Generate 8 new recovery codes?",
          confirmLabel: t("regen_rec_btn", "تولید"),
          btnClass: "btn-primary",
          trigger: btn,
          onConfirm: function () {
            setButtonLoading(btn, "...");
            apiPost("/api/v1/panel/recovery/regenerate", {}).then(function (res) {
              if (res && res.recovery_codes) showRecoveryCodes(res.recovery_codes);
              return loadManageData();
            }).catch(function (err) {
              toast(err.message, "bad");
            }).finally(function () {
              clearButtonLoading(btn);
            });
          }
        });
      });
    }

    if ($("btn-totp-disable")) {
      $("btn-totp-disable").addEventListener("click", function () {
        const pass = $("totp-disable-pass").value;
        if (!pass) { toast("Password required", "warn"); return; }
        const btn = this;
        openConfirmModal({
          title: t("disable_2fa_btn", "غیرفعال‌سازی 2FA"),
          message: "Disable TOTP 2FA?",
          confirmLabel: t("disable_2fa_btn", "غیرفعال‌سازی"),
          trigger: btn,
          onConfirm: function () {
            setButtonLoading(btn, "...");
            apiPost("/api/v1/panel/totp/disable", { password: pass }).then(function () {
              $("totp-disable-pass").value = "";
              $("recovery-codes-box").classList.add("hidden");
              toast("2FA Disabled", "warn");
              return loadManageData();
            }).catch(function (err) {
              toast(err.message, "bad");
            }).finally(function () {
              clearButtonLoading(btn);
            });
          }
        });
      });
    }

    if ($("btn-pk-enroll")) {
      $("btn-pk-enroll").addEventListener("click", function () {
        if (!window.PublicKeyCredential) return;
        const label = ($("pk-label-input").value || "").trim() || "Passkey";
        const btn = this;
        setButtonLoading(btn, "...");
        apiPost("/api/v1/panel/passkeys/register/options", { label: label }).then(async function (opts) {
          const publicKey = {
            challenge: b64urlToBuf(opts.challenge),
            rp: opts.rp,
            user: { id: b64urlToBuf(opts.user.id), name: opts.user.name, displayName: opts.user.displayName },
            pubKeyCredParams: opts.pubKeyCredParams,
            timeout: opts.timeout || 180000,
            attestation: opts.attestation || "none",
            authenticatorSelection: opts.authenticatorSelection,
            excludeCredentials: (opts.excludeCredentials || []).map(function (c) { return { type: c.type || "public-key", id: b64urlToBuf(c.id) }; })
          };
          const cred = await navigator.credentials.create({ publicKey: publicKey });
          if (!cred) throw new Error("Cancelled");
          await apiPost("/api/v1/panel/passkeys/register/finish", {
            id: cred.id,
            rawId: bufToB64url(cred.rawId),
            type: cred.type,
            label: label,
            response: { clientDataJSON: bufToB64url(cred.response.clientDataJSON), attestationObject: bufToB64url(cred.response.attestationObject) }
          });
          $("pk-label-input").value = "";
          toast("Passkey enrolled", "ok");
          return loadManageData();
        }).catch(function (err) {
          toast(err.message, "bad");
        }).finally(function () {
          clearButtonLoading(btn);
        });
      });
    }

    if ($("btn-save-bot")) $("btn-save-bot").addEventListener("click", saveBotConfig);
    if ($("btn-test-bot")) $("btn-test-bot").addEventListener("click", testBotAlert);
    if ($("btn-restart-bot")) $("btn-restart-bot").addEventListener("click", restartBotService);
    if ($("btn-bot-token-eye")) {
      $("btn-bot-token-eye").addEventListener("click", function () {
        const inp = $("bot-token-input");
        if (inp) inp.type = inp.type === "password" ? "text" : "password";
      });
    }
  }

  try {
    const savedTheme = localStorage.getItem(THEME_KEY);
    setTheme(savedTheme === "light" ? "light" : "dark");
  } catch (_) {
    setTheme("dark");
  }

  try {
    const savedLang = localStorage.getItem(LANG_KEY);
    setLanguage(savedLang === "en" ? "en" : "fa");
  } catch (_) {
    setLanguage("fa");
  }

  bindEvents();
  initAuthSession();
