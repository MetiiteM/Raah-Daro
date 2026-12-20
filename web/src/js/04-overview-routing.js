  function getPrimaryActionPath() {
    const st = state.status || {};
    const ps = state.paths || {};
    const active = ps.active_paths || [];
    if (!st.daemon_running || st.peer_reachable === false || !st.best_path_id) return null;
    return active.find(p => p.info && p.info.path_id === st.best_path_id && !p.stale && p.info.state !== "DOWN") || null;
  }

  function renderOverview() {
    const st = state.status || {};
    const ps = state.paths || {};
    const active = ps.active_paths || [];
    const maxWarm = ps.max_warm_paths || st.max_warm_paths || active.length;
    const peers = (state.peers && state.peers.peers) || [];
    const maps = (state.mappings && state.mappings.mappings) || [];
    const pol = (state.policy && state.policy.policy) || {};
    const drained = new Set(pol.drained_paths || []);
    const upPaths = active.filter(function (p) { return p.info && p.info.state === "UP"; });
    const degradedPaths = active.filter(function (p) {
      return p.info && (p.info.state === "DEGRADED" || p.info.state === "STALLED" || p.info.state === "ONE_WAY");
    });

    if ($("clock-readout")) {
      $("clock-readout").textContent = st.observed_at ? fmtClockShort(st.observed_at) + " UTC" : "--:--:-- UTC";
    }
    if ($("rail-role-label")) {
      $("rail-role-label").textContent = st.role === "primary" ? (state.lang === "en" ? "Iran" : "ایران") : st.role === "secondary" ? (state.lang === "en" ? "Kharej" : "خارج") : "—";
    }
    if ($("rail-version")) {
      const rv = st.version ? String(st.version).trim() : "";
      $("rail-version").textContent = rv ? (rv.startsWith("v") ? rv : "v" + rv) : "-";
    }
    if ($("header-node-role")) $("header-node-role").textContent = roleLabel(st.role);
    if ($("header-node-id")) $("header-node-id").textContent = st.node_id ? st.node_id.slice(0, 12) : "-";
    if ($("header-mode-label")) {
      $("header-mode-label").textContent = state.controlsEnabled
        ? (state.lang === "en" ? "Interactive" : "مدیریت فعال")
        : (state.lang === "en" ? "Read-Only" : "فقط‌خواندنی");
    }

    if ($("nav-paths-count")) $("nav-paths-count").textContent = active.length + "/" + maxWarm;
    if ($("nav-maps-count")) $("nav-maps-count").textContent = String(maps.length);

    // Live Status Pill (Online / Degraded / Offline)
    const pill = $("ov-status-pill");
    const statusDot = $("ov-status-dot");
    const statusTxt = $("ov-status-text");
    const liveDot = $("live-dot");

    let statusClass = "is-up";
    let statusLabel = t("state_online", "آنلاین");
    const pathUnit = state.lang === "en" ? " paths" : " مسیر";
    let mobLine = upPaths.length + "/" + maxWarm + pathUnit;

    if (!st.daemon_running) {
      statusClass = "is-down";
      statusLabel = t("state_stopped", "متوقف");
      mobLine = statusLabel;
    } else if (peers.length === 0 || st.peer_reachable === false || (upPaths.length === 0 && degradedPaths.length === 0)) {
      statusClass = "is-down";
      statusLabel = t("state_offline", "آفلاین");
      mobLine = statusLabel;
    } else if (degradedPaths.length > 0 || upPaths.length < active.length) {
      statusClass = "is-degraded";
      statusLabel = t("state_degraded", "افت کیفیت");
      mobLine = upPaths.length + "/" + active.length + pathUnit;
    }

    const profiles = (st.profiles || []).filter(p=>p.state!=="OFF");
    if (st.daemon_running && profiles.length) {
      const healthy = profiles.filter(p=>p.state==="UP").length;
      if (healthy || profiles.some(p=>p.state==="DEGRADED") || upPaths.length) {
        const degraded = healthy < profiles.length || degradedPaths.length > 0;
        statusClass = degraded ? "is-degraded" : "is-up";
        statusLabel = degraded ? t("state_degraded","افت کیفیت") : t("state_online","آنلاین");
        mobLine = healthy + "/" + profiles.length + (state.lang==="en" ? " tunnels" : " تونل");
      }
    }
    if (pill) pill.className = "status-pill " + statusClass;
    if (statusDot) statusDot.className = "dot " + (statusClass === "is-down" ? "is-bad" : statusClass === "is-degraded" ? "is-warn" : "");
    if (typeof updateOfflineDiagnostic === "function") updateOfflineDiagnostic(!st.daemon_running);
    if (statusTxt) statusTxt.textContent = statusLabel;
    if (liveDot) {
      liveDot.className = "dot" + (state.paused ? " is-muted" : statusClass === "is-down" ? " is-bad" : statusClass === "is-degraded" ? " is-warn" : "");
    }
    if ($("mob-status-line")) $("mob-status-line").textContent = mobLine;

    // Best Path, Active Carrier, Paired Peer, Uptime
    const primarySnap = getPrimaryActionPath();
    const bestInfo = (primarySnap && primarySnap.info) || {};
    $("ov-active-carrier").textContent = bestInfo.carrier || "—";
    const firstPeer = peers.find(p => p.node_id === bestInfo.remote_node_id) || (peers.length === 1 ? peers[0] : null);
    renderRouteSummary(st, active, bestInfo, drained);
    if ($("ov-peer-id")) {
      if (!firstPeer) {
        $("ov-peer-id").textContent = "—";
        $("ov-peer-id").removeAttribute("title");
      } else {
        const rawPid = String(firstPeer.node_id || "");
        const pName = String(firstPeer.name || "").trim();
        const pAddr = String(firstPeer.last_address || "").trim();
        const shortTag = rawPid ? "#" + rawPid.slice(0, 6) : "";
        let disp = "";
        if (pName && pName !== rawPid) {
          disp = pAddr ? (pName + " (" + pAddr + ")") : pName;
        } else if (pAddr) {
          disp = pAddr + (shortTag ? " · " + shortTag : "");
        } else {
          disp = shortTag || "—";
        }
        $("ov-peer-id").textContent = disp;
        if (rawPid) $("ov-peer-id").setAttribute("title", rawPid);
      }
    }

    const upPair = fmtUptimePair(st.uptime_seconds);
    if ($("ov-uptime")) {
      clearEl($("ov-uptime"));
      $("ov-uptime").appendChild(st.daemon_running ? unitValEl(upPair.num, upPair.unit) : el("bdi", { class: "unit-val ltr-val mono", dir: "ltr", text: "—" }));
    }

    // Quick Actions labels
    const copyPairLbl = $("btn-ov-copy-pair-lbl");
    if (copyPairLbl) {
      copyPairLbl.textContent = (state.pairInfo && state.pairInfo.active_code)
        ? t("qa_copy_pair", "کپی کد جفت‌سازی")
        : t("qa_pair_setup", "کد جفت‌سازی");
    }
    const drainLbl = $("btn-ov-drain-lbl");
    if (drainLbl) {
      const pid = primarySnap && primarySnap.info && primarySnap.info.path_id;
      const isDrained = pid && drained.has(pid);
      drainLbl.textContent = isDrained ? t("qa_undrain", "بازگردانی مسیر") : t("qa_drain", "تخلیه مسیر");
    }

    // 4 Compact KPI Cells: RTT, Loss, Active Streams, Total Traffic
    const bestRTT = bestInfo.ewma_rtt || bestInfo.last_rtt || 0;
    const bestLoss = Number(bestInfo.loss_rate || 0) * 100;
    if ($("kpi-rtt")) {
      clearEl($("kpi-rtt"));
      $("kpi-rtt").appendChild(unitTextEl(bestRTT > 0 ? fmtDurText(bestRTT) : "—"));
    }
    if ($("kpi-jitter")) {
      clearEl($("kpi-jitter"));
      $("kpi-jitter").append("Jitter ", unitTextEl(bestInfo.jitter ? fmtDurText(bestInfo.jitter) : "—"));
    }

    if ($("kpi-loss")) {
      clearEl($("kpi-loss"));
      $("kpi-loss").appendChild(primarySnap ? unitValEl(bestLoss.toFixed(1), "%") : el("bdi", { class: "unit-val ltr-val mono", dir: "ltr", text: "—" }));
    }
    if ($("kpi-paths-hint")) {
      $("kpi-paths-hint").textContent = faDigits(upPaths.length) + "/" + faDigits(maxWarm);
    }

    const tot = st.forwarder_totals || {};
    if ($("kpi-streams")) {
      $("kpi-streams").textContent = String(tot.active_streams || 0);
    }
    if ($("kpi-maps-hint")) {
      $("kpi-maps-hint").textContent = faDigits(maps.length) + (state.lang === "en" ? " rules" : " پورت");
    }

    const latestSample = state.samples[state.samples.length - 1] || { bw: null };
    if ($("kpi-bytes")) {
      clearEl($("kpi-bytes"));
      $("kpi-bytes").appendChild(unitTextEl(fmtBytes(Number(tot.bytes_sent || 0) + Number(tot.bytes_received || 0))));
    }
    if ($("kpi-speed")) {
      clearEl($("kpi-speed"));
      $("kpi-speed").appendChild(unitValEl(rateText(latestSample.bw), "Mbps"));
    }

    // Command Center Radial Gauges (Health Score, Host CPU, Host RAM) + Open-Net Chips
    const ringCirc = 138.23; // 2 * PI * 22
    function setGauge(arcId, valId, pct, label, forceTone) {
      const arc = $(arcId);
      const vEl = $(valId);
      const clamped = Math.max(0, Math.min(100, Number(pct || 0)));
      if (arc) {
        arc.setAttribute("stroke-dasharray", ((clamped / 100) * ringCirc).toFixed(1) + " " + ringCirc.toFixed(1));
        if (forceTone) arc.setAttribute("class", "radial-arc " + forceTone);
      }
      if (vEl) vEl.textContent = label != null ? label : (Math.round(clamped) + "%");
    }

    const healthScore = st.best_path_score > 0
      ? Number(st.best_path_score)
      : (upPaths.length > 0 ? 100 : (degradedPaths.length > 0 ? 60 : 0));
    const healthTone = healthScore >= 75 ? "is-ok" : healthScore >= 40 ? "is-warn" : "is-bad";
    setGauge("gauge-health-arc", "gauge-health-val", healthScore, st.daemon_running ? Math.round(healthScore) + "%" : "—", healthTone);

    const sysTel = (state.opsTelemetry && state.opsTelemetry.system) || null;
    const kernelAud = (state.opsTelemetry && state.opsTelemetry.kernel_audit) || null;
    if (sysTel) {
      const cpuP = Number(sysTel.cpu_percent || 0);
      const ramP = Number(sysTel.ram_percent || 0);
      setGauge("gauge-cpu-arc", "gauge-cpu-val", cpuP, cpuP.toFixed(0) + "%", cpuP > 85 ? "is-warn" : "is-cobalt");
      setGauge("gauge-ram-arc", "gauge-ram-val", ramP, ramP.toFixed(0) + "%", ramP > 85 ? "is-warn" : "is-sapphire");
      if ($("gauge-ram-sub") && sysTel.ram_total_mb > 0) {
        $("gauge-ram-sub").textContent = "RAM " + Math.round(sysTel.ram_used_mb || 0) + "M";
      }
      if ($("lt-spoof-cap-badge")) {
        const capOk = Boolean(sysTel.raw_cap_available);
        $("lt-spoof-cap-badge").className = "badge " + (capOk ? "badge-ok" : "badge-warn") + " mono ltr-val";
        $("lt-spoof-cap-badge").textContent = capOk
          ? "CAP_NET_RAW: OK"
          : (state.lang === "en" ? "CAP_NET_RAW: Off" : "CAP_NET_RAW: نیازمند مجوز");
      }
    }
    if ($("ov-kernel-score")) {
      const kEl = $("ov-kernel-score");
      if (!kernelAud) {
        kEl.textContent = "—";
        kEl.style.color = "";
      } else {
        const kParams = kernelAud.params || [];
        const ccParam = kParams.find(function (x) { return x.key === "tcp_congestion_control"; });
        const bbrOn = ccParam ? String(ccParam.current || "").toLowerCase() === "bbr" : Boolean(kernelAud.aligned_count >= kernelAud.total_count);
        const ratio = faDigits(kernelAud.aligned_count) + "/" + faDigits(kernelAud.total_count);
        if (state.lang === "en") {
          kEl.textContent = (bbrOn ? "BBR On · " : "BBR Off · ") + (kernelAud.aligned_count + "/" + kernelAud.total_count);
        } else {
          kEl.textContent = (bbrOn ? "BBR فعال · " : "BBR غیرفعال · ") + ratio;
        }
        kEl.style.color = (bbrOn && kernelAud.aligned_count >= kernelAud.total_count)
          ? "var(--ok-text)"
          : bbrOn ? "var(--text-1)" : "var(--warn-text)";
      }
    }
    const probes = state.netProbes || (state.opsTelemetry && state.opsTelemetry.net_probes) || [];
    function setNetChip(id, name) {
      const elNode = $(id);
      if (!elNode) return;
      const hit = probes.find(function (p) { return String(p.name || "").toLowerCase() === name; });
      if (!hit) {
        elNode.textContent = "—";
        elNode.style.color = "";
        return;
      }
      if (hit.reachable) {
        elNode.textContent = Number(hit.rtt_ms || 0).toFixed(0) + " ms";
        elNode.style.color = "var(--ok-text)";
      } else {
        elNode.textContent = state.lang === "en" ? "Blocked" : "مسدود";
        elNode.style.color = "var(--bad-text)";
      }
    }
    setNetChip("ov-google-rtt", "google");
    setNetChip("ov-github-rtt", "github");

    // Quota progress bar & scheduled restart indicator
    const qSnap = st.quota || (state.quota && state.quota.quota) || null;
    const qText = $("ov-quota-text");
    const qFill = $("ov-quota-fill");
    const qWrap = $("ov-quota-bar-wrap");
    const rSched = $("ov-restart-sched");
    if (qText && qFill) {
      if (qSnap && Number(qSnap.limit_bytes || 0) > 0) {
        const pct = Math.max(0, Math.min(100, Number(qSnap.used_percent || 0)));
        qText.textContent = fmtBytes(qSnap.used_bytes || 0) + " / " + fmtBytes(qSnap.limit_bytes) + " (" + pct.toFixed(0) + "%)";
        qFill.style.width = pct.toFixed(1) + "%";
        qFill.className = "quota-fill" + (qSnap.exceeded ? " is-bad" : qSnap.warn_triggered ? " is-warn" : "");
        if (qWrap) qWrap.setAttribute("aria-valuenow", String(Math.round(pct)));
      } else {
        const curUsed = qSnap ? (qSnap.used_bytes || 0) : (Number(tot.bytes_sent || 0) + Number(tot.bytes_received || 0));
        qText.textContent = fmtBytes(curUsed) + " / " + t("quota_unlimited", "نامحدود");
        qFill.style.width = "0%";
        qFill.className = "quota-fill";
        if (qWrap) qWrap.setAttribute("aria-valuenow", "0");
      }
    }
    if (rSched) {
      if (qSnap && qSnap.next_restart_at) {
        rSched.className = "badge badge-info mono ltr-val";
        rSched.textContent = (state.lang === "en" ? "Restart: " : "ری‌استارت: ") + fmtClockShort(qSnap.next_restart_at) + " UTC";
      } else {
        rSched.className = "badge badge-muted";
        rSched.textContent = state.lang === "en" ? "No auto-restart" : "ری‌استارت زمان‌بندی خاموش";
      }
    }

    // Overview Paths Strip
    const pathsBox = $("overview-paths");
    if (pathsBox) {
      clearEl(pathsBox);
      if (active.length === 0) {
        pathsBox.appendChild(el("div", { class: "empty-inline", text: t("empty_paths", "مسیر فعالی متصل نیست") }));
      } else {
        for (const p of active.slice(0, 4)) {
          const info = p.info || {};
          const pm = formatPathMeta(p);
          const pid = pm.pid;
          const isBest = pid !== "" && pid === st.best_path_id;
          const isDrained = drained.has(pid);
          const stInfo = stateBadgeInfo(isDrained ? "DRAINING" : info.state);
          pathsBox.appendChild(el("div", { class: "ledger-row" + (isBest ? " is-best" : ""), title: pid },
            el("div", { class: "head-actions" },
              el("span", { class: "badge badge-muted mono ltr-val", text: pm.carrier }),
              pm.dirLabel ? el("span", { class: "badge badge-muted", text: pm.dirLabel }) : null,
              el("span", { class: "mono ltr-val", style: "font-size:12px;color:var(--text-2);", text: pm.label })
            ),
            el("div", { class: "head-actions" },
              isBest ? el("span", { class: "badge badge-info", text: t("path_best_lbl", "بهترین") }) : null,
              unitTextEl(fmtDurText(info.ewma_rtt || info.last_rtt)),
              el("span", { class: "badge " + stInfo.cls, text: stInfo.label })
            )
          ));
        }
      }
    }
  }

  function rateText(value) {
    return Number.isFinite(value) ? value.toFixed(1) : "—";
  }

  function renderChart() {
    const svgEl = $("chart-svg");
    const emptyEl = $("chart-empty");
    const statsEl = $("chart-stats");
    const cutoff = Date.now() - Number($("chart-window").value) * 1000;
    const samples = state.samples.filter(sample => Date.parse(sample.ts) >= cutoff);
    const hasData = samples.filter(sample => Number.isFinite(sample.rx)).length >= 2;
    $("chart-now").replaceChildren(unitValEl(rateText(samples.at(-1)?.bw), "Mbps"));

    if (!hasData) {
      if (svgEl) svgEl.classList.add("hidden");
      if (statsEl) statsEl.classList.add("hidden");
      if (emptyEl) emptyEl.classList.remove("hidden");
      return;
    }

    if (svgEl) svgEl.classList.remove("hidden");
    if (statsEl) statsEl.classList.remove("hidden");
    if (emptyEl) emptyEl.classList.add("hidden");

    const bw = samples.map(sample => sample.bw);
    const validBw = bw.filter(Number.isFinite);
    const liveRtts = samples.map(sample => sample.rtt).filter(v => v > 0);

    const ceiling = Math.max(1, Math.ceil(Math.max(...samples.map(s => Math.max(s.rx || 0, s.tx || 0))) * 1.1));
    $("tick-hi").textContent = String(ceiling);
    $("tick-mid").textContent = String(ceiling / 2);
    const start = Date.parse(samples[0].ts);
    const span = Math.max(1, Date.parse(samples.at(-1).ts) - start);
    for (const key of ["rx", "tx"]) {
      let line = "", area = "", segment = "", firstX, lastX;
      for (const sample of samples) {
        const x = (42 + 552 * (Date.parse(sample.ts) - start) / span).toFixed(1);
        if (sample[key] == null || (lastX && x - lastX > 552 * 12000 / span)) {
          if (segment) area += segment + " L" + lastX + " 124 L" + firstX + " 124 Z ";
          segment = "";
          if (sample[key] == null) continue;
        }
        if (!segment) firstX = x;
        const point = (segment ? "L" : "M") + x + " " + (124 - sample[key] * 100 / ceiling).toFixed(1);
        line += point;
        segment += point;
        lastX = x;
      }
      if (segment) area += segment + " L" + lastX + " 124 L" + firstX + " 124 Z";
      $(key === "rx" ? "svg-bw" : "svg-tx").setAttribute("d", line);
      if (key === "rx") $("svg-area").setAttribute("d", area);
    }

    const avg = validBw.length ? validBw.reduce(function (a, b) { return a + b; }, 0) / validBw.length : null;
    if ($("stat-avg")) {
      clearEl($("stat-avg"));
      $("stat-avg").appendChild(unitValEl(rateText(avg), "Mbps"));
    }
    if ($("stat-peak")) {
      clearEl($("stat-peak"));
      $("stat-peak").appendChild(unitValEl(validBw.length ? Math.max.apply(null, validBw).toFixed(1) : "—", "Mbps"));
    }
    if ($("stat-min-rtt")) {
      clearEl($("stat-min-rtt"));
      $("stat-min-rtt").appendChild(liveRtts.length ? unitValEl(Math.min.apply(null, liveRtts).toFixed(1), "ms") : el("bdi", { class: "unit-val ltr-val mono", dir: "ltr", text: "—" }));
    }
  }

  function handleQuickCopyPair(btn) {
    if (state.pairInfo && state.pairInfo.active_code) {
      copyToClipboard(state.pairInfo.active_code, btn, t("copied_btn", "کپی شد"));
      return;
    }
    openPairModal(btn);
  }

  async function handleQuickCopySetup(btn) {
    setButtonLoading(btn, "...");
    try {
      const res = state.controlsEnabled
        ? await apiPost("/api/v1/setup-link/generate", {})
        : await apiGet("/api/v1/setup-link");
      if (res && res.setup_link) {
        copyToClipboard(res.setup_link, btn, t("copied_btn", "کپی شد"));
        toast(state.lang === "en" ? "Setup link copied (RD-SETUP1)" : "لینک تنظیمات کپی شد (RD-SETUP1)", "ok");
      }
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      clearButtonLoading(btn);
    }
  }

  function handleQuickDrain(btn) {
    const snap = getPrimaryActionPath();
    if (!snap || !snap.info || !snap.info.path_id) return;
    const pid = snap.info.path_id;
    const pol = (state.policy && state.policy.policy) || {};
    const drained = new Set(pol.drained_paths || []);
    const isDrained = drained.has(pid);

    const execDrain = function () {
      runAction(btn, async function () {
        await apiPost("/api/v1/paths/drain", { path_id: pid, drain: !isDrained });
        toast(isDrained ? "مسیر به سرویس برگشت." : "مسیر در حالت Drain قرار گرفت.", "ok");
      });
    };
    if (!isDrained) {
      openConfirmModal({
        title: t("qa_drain", "تخلیه مسیر"),
        message: state.lang === "en" ? "Drain active traffic from this path?" : "ترافیک از این مسیر تخلیه شود؟",
        code: pid,
        confirmLabel: t("qa_drain", "تخلیه مسیر"),
        trigger: btn,
        onConfirm: execDrain
      });
    } else {
      execDrain();
    }
  }

  /* =========================================================
     TAB 2: BIDIRECTIONAL LINK TEST + PANEL SPEEDCHECK
  ========================================================= */
  function extractHostFromAddr(addr) {
    const s = String(addr || "").trim();
    if (!s) return "";
    if (s.startsWith("[")) {
      const end = s.indexOf("]");
      return end > 1 ? s.slice(1, end) : s;
    }
    const lastColon = s.lastIndexOf(":");
    if (lastColon > 0 && s.indexOf(":") === lastColon) {
      return s.slice(0, lastColon);
    }
    return s;
  }

  function syncLinkTestPrefill() {
    const view = $("view-linktest");
    if (view && state.status) {
      view.classList.toggle("lt-role-iran", state.status.role === "primary");
    }
    const hostInp = $("lt-host");
    if (hostInp && hostInp.value.trim() === "") {
      const peers = (state.peers && state.peers.peers) || [];
      if (peers.length > 0 && peers[0].last_address) {
        hostInp.value = extractHostFromAddr(peers[0].last_address);
      }
    }
    const pubInp = $("lt-serve-pub");
    if (pubInp && pubInp.value.trim() === "" && window.location && window.location.hostname) {
      const h = window.location.hostname;
      if (h !== "127.0.0.1" && h !== "localhost" && h !== "::1") {
        pubInp.placeholder = h;
      }
    }
  }

  function applyPastedLinktestCode(raw) {
    const txt = String(raw || "").trim();
    if (!txt.startsWith("RD-LT1|")) return false;
    const parts = txt.split("|");
    if (parts.length < 4) return false;
    if ($("lt-host") && parts[1].trim()) $("lt-host").value = parts[1].trim();
    if ($("lt-port") && parts[2].trim()) $("lt-port").value = parts[2].trim();
    if ($("lt-token") && parts[3].trim()) $("lt-token").value = parts[3].trim();
    return true;
  }

  let ltServeTimer = null;
  function renderLinkTestServeStatus(st) {
    const active = Boolean(st && st.active);
    const badge = $("lt-serve-badge");
    const box = $("lt-serve-active");
    const startBtn = $("btn-lt-serve-start");
    const stopBtn = $("btn-lt-serve-stop");

    if (badge) {
      badge.className = active ? "badge badge-ok" : "badge badge-muted";
      badge.textContent = active ? t("lt_serve_active", "آماده دریافت") : t("lt_serve_idle", "خاموش");
    }
    if (startBtn) startBtn.classList.toggle("hidden", active);
    if (stopBtn) stopBtn.classList.toggle("hidden", !active);
    if (box) box.classList.toggle("hidden", !active);

    if (ltServeTimer) {
      clearInterval(ltServeTimer);
      ltServeTimer = null;
    }

    if (!active) return;

    if ($("lt-serve-code")) $("lt-serve-code").textContent = st.connect_code || st.token || "—";
    if ($("lt-serve-port") && st.base_port) $("lt-serve-port").value = String(st.base_port);
    if ($("lt-serve-ports")) {
      const pMap = st.protocol_ports || {};
      const vals = Object.keys(pMap).map(function (k) { return Number(pMap[k] || 0); }).filter(function (v) { return v > 0; });
      if (vals.length > 0) {
        const minP = Math.min.apply(null, vals);
        const maxP = Math.max.apply(null, vals);
        $("lt-serve-ports").textContent = "Ports " + minP + "–" + maxP;
      } else {
        $("lt-serve-ports").textContent = "Port " + String(st.base_port || 9990);
      }
    }
    if ($("lt-serve-asym-badge")) {
      const asymOk = Boolean(st.asym_ready);
      $("lt-serve-asym-badge").className = asymOk ? "badge badge-ok" : "badge badge-warn";
      $("lt-serve-asym-badge").textContent = asymOk
        ? "asymmetric: OK"
        : (state.lang === "en" ? "asymmetric: CAP_NET_RAW needed" : "asymmetric: نیازمند CAP_NET_RAW");
    }

    function updateCountdown() {
      const expEl = $("lt-serve-exp");
      if (!expEl || !st.expires_at) return;
      const ms = new Date(st.expires_at).getTime() - Date.now();
      if (isNaN(ms) || ms <= 0) {
        expEl.textContent = "00:00";
        clearInterval(ltServeTimer);
        ltServeTimer = null;
        return;
      }
      const totalSec = Math.floor(ms / 1000);
      const m = String(Math.floor(totalSec / 60)).padStart(2, "0");
      const s = String(totalSec % 60).padStart(2, "0");
      expEl.textContent = m + ":" + s;
    }
    updateCountdown();
    ltServeTimer = setInterval(updateCountdown, 1000);
  }

  async function refreshLinkTestServeStatus() {
    const st = await apiGet("/api/v1/linktest/serve/status");
    renderLinkTestServeStatus(st);
    return st;
  }

  async function startLinkTestServer(btn) {
    const basePort = parseInt(($("lt-serve-port") && $("lt-serve-port").value) || "9990", 10) || 9990;
    const pubHost = ($("lt-serve-pub") && $("lt-serve-pub").value || "").trim();
    setButtonLoading(btn, "...");
    try {
      const st = await apiPost("/api/v1/linktest/serve/start", {
        base_port: basePort,
        public_host: pubHost,
        enable_dns: $("lt-enable-dns").checked,
        ttl_seconds: 600
      });
      renderLinkTestServeStatus(st);
      toast(t("lt_serve_active", "آماده دریافت"), "ok");
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      clearButtonLoading(btn);
    }
  }

  async function stopLinkTestServer(btn) {
    setButtonLoading(btn, "...");
    try {
      const st = await apiPost("/api/v1/linktest/serve/stop", {});
      renderLinkTestServeStatus(st);
      toast(t("lt_serve_idle", "خاموش"), "warn");
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      clearButtonLoading(btn);
    }
  }

  function mapLinktestProtoToCarrier(proto) {
    const p = String(proto || "").toLowerCase();
    if (p === "tcp-tls-stealth" || p === "tcp-tls-chrome" || p === "tcp-tls") return "tcp-tls";
    if (p === "h2-tls") return "h2-tls";
    if (p === "wss-tls" || p === "ws-plain") return "wss-tls";
    if (p === "split-http" || p === "xhttp") return "split-http";
    if (p === "quic") return "quic";
    if (["udp-obfs","wg-udp","dnstt"].includes(p)) return p;
    if (p === "asymmetric-quic" || p === "asymmetric-spoof") return "asymmetric-quic";
    return p;
  }

  async function applyLinktestCarrier(proto, btn) {
    const carrierName = mapLinktestProtoToCarrier(proto);
    runAction(btn, async function () {
      await apiPost("/api/v1/transports/update", {name:carrierName, enabled:true});
      toast((state.lang === "en" ? "Applied carrier: " : "حامل فعال شد: ") + carrierName, "ok");
    });
  }

  function stopLinktestJobTimer() {
    if (state.ltJobTimer) {
      clearTimeout(state.ltJobTimer);
      state.ltJobTimer = null;
    }
  }

  async function cancelLinkTestJob() {
    const jid = state.ltJobId;
    const btn = $("btn-cancel-linktest");
    if (!jid || btn.disabled) return;
    btn.disabled = true;
    try {
      await apiPost("/api/v1/linktest/cancel?id=" + encodeURIComponent(jid), {});
      // The job remains visible until the server publishes its cancelled report.
    } catch (err) {
      if (state.ltJobId === jid) {
        btn.disabled = false;
        $("lt-error").textContent = err.message;
        $("lt-error").classList.remove("hidden");
      }
    }
  }

  async function handleLinkTestSubmit(e) {
    e.preventDefault();
    const errEl = $("lt-error");
    if (errEl) errEl.classList.add("hidden");

    const rawTok = ($("lt-token") && $("lt-token").value || "").trim();
    applyPastedLinktestCode(rawTok);

    const targetHost = ($("lt-host") && $("lt-host").value || "").trim();
    const token = ($("lt-token") && $("lt-token").value || "").trim();
    const basePort = parseInt(($("lt-port") && $("lt-port").value) || "9990", 10) || 9990;
    const sni = ($("lt-sni") && $("lt-sni").value || "").trim();
    const spoofRaw = ($("lt-spoof-ips") && $("lt-spoof-ips").value || "").trim();
    const spoofSourceIPs = spoofRaw ? spoofRaw.split(",").map(function (x) { return x.trim(); }).filter(Boolean) : [];
    const mode = state.ltMode || "quick";

    if (!targetHost) {
      if (errEl) {
        errEl.textContent = state.lang === "en" ? "Target host is required." : "نشانی سرور خارج الزامی است.";
        errEl.classList.remove("hidden");
      }
      return;
    }
    const hasPairedPeers = Boolean(state.peers && state.peers.peers && state.peers.peers.length > 0);
    if (!token && !hasPairedPeers) {
      if (errEl) {
        errEl.textContent = state.lang === "en" ? "Test token is required when no peers are paired." : "کد یا توکن تست (یا جفت‌سازی قبلی با سرور خارج) الزامی است.";
        errEl.classList.remove("hidden");
      }
      return;
    }

    stopLinktestJobTimer();
    const btn = $("btn-run-linktest");
    const cancelBtn = $("btn-cancel-linktest");
    setButtonLoading(btn, t("lt_running", "در حال تست..."));
    if (cancelBtn) cancelBtn.classList.add("hidden");

    try {
      const ltPayload = {
        direction: $("lt-direction").value,
        target_host: targetHost,
        base_port: basePort,
        token: token,
        sni: sni,
        spoof_source_ips: spoofSourceIPs
      };
      if (mode === "aggressive" || mode === "turbo") {
        ltPayload.preset = mode;
      } else {
        ltPayload.mode = mode;
      }
      const initRep = await apiPost("/api/v1/linktest/start", ltPayload);
      state.ltJobId = initRep.job_id || null;
      state.linktestReport = initRep;
      renderLinkTestResults(initRep);

      if (!initRep.job_id || initRep.done) {
        clearButtonLoading(btn);
        if (cancelBtn) cancelBtn.classList.add("hidden");
        return;
      }

      const jobID = initRep.job_id;
      if (cancelBtn) {
        cancelBtn.disabled = false;
        cancelBtn.classList.remove("hidden");
      }
      const pollOnce = async function () {
        if (state.ltJobId !== jobID) return;
        try {
          const snap = await apiGet("/api/v1/linktest/job?id=" + encodeURIComponent(jobID));
          if (state.ltJobId !== jobID) return;
          state.linktestReport = snap;
          if ($("nav-linktest-badge") && snap && snap.recommended) {
            $("nav-linktest-badge").textContent = snap.recommended;
          }
          renderLinkTestResults(snap);
          if (snap.done) {
            stopLinktestJobTimer();
            state.ltJobId = null;
            clearButtonLoading(btn);
            if (cancelBtn) cancelBtn.classList.add("hidden");
          } else {
            state.ltJobTimer = setTimeout(pollOnce, 450);
          }
        } catch (pollErr) {
          if (state.ltJobId !== jobID) return;
          stopLinktestJobTimer();
          state.ltJobId = null;
          clearButtonLoading(btn);
          if (cancelBtn) cancelBtn.classList.add("hidden");
          if (errEl) {
            errEl.textContent = pollErr.message;
            errEl.classList.remove("hidden");
          }
        }
      };

      state.ltJobTimer = setTimeout(pollOnce, 450);
    } catch (err) {
      clearButtonLoading(btn);
      if (cancelBtn) cancelBtn.classList.add("hidden");
      if (errEl) {
        errEl.textContent = err.message;
        errEl.classList.remove("hidden");
      }
      toast(err.message, "bad");
    }
  }

  function linkTestPhaseLabel(phase) {
    const labels = {
      STARTING: ["در حال شروع", "Starting"],
      WAITING: ["در انتظار", "Waiting"],
      STABILITY: ["سنجش پایداری", "Stability"],
      QUEUED: ["در صف سنجش سرعت", "Queued for speed"],
      MTU_PROBE: ["اندازه‌گیری MTU", "Measuring MTU"],
      SPEED: ["سنجش سرعت", "Speed"],
      UPLOAD: ["رفت، فرستنده به گیرنده", "Upload · sender to receiver"],
      DOWNLOAD: ["برگشت، گیرنده به فرستنده", "Download · receiver to sender"],
      COMPLETE: ["پایان تست", "Complete"],
      TIMED_OUT: ["پایان مهلت", "Timed out"],
      CANCELLED: ["لغوشده", "Cancelled"],
      NOT_RUN: ["اجرا نشده", "Not run"],
      RUNNING: ["در حال اجرا", "Running"],
      PASS: ["موفق", "Passed"],
      PARTIAL: ["ناقص", "Partial"],
      FAILED: ["ناموفق", "Failed"]
    };
    const label = labels[phase];
    return label ? label[state.lang === "en" ? 1 : 0] : (phase || "");
  }

  function renderLinkTestResults(rep) {
    const tbody = $("lt-tbody");
    const mob = $("lt-mobile");
    const metaBar = $("lt-meta-bar");
    const emptyEl = $("lt-empty");
    const jobBar = $("lt-job-bar");
    const bestCard = $("lt-best-card");
    if (!tbody || !mob) return;
    clearEl(tbody);
    clearEl(mob);

    const results = (rep && rep.results) || [];
    if (results.length === 0) {
      if (metaBar) metaBar.classList.add("hidden");
      if (jobBar) {
        const pending = !!rep?.job_id && !rep.done;
        jobBar.classList.toggle("hidden", !pending);
        if (pending) {
          $("lt-job-phase").textContent = t("lt_running", "در حال تست...");
          $("lt-job-count").textContent = "";
          $("lt-job-mtu").classList.add("hidden");
          $("lt-job-pct").textContent = "0%";
          $("lt-job-fill").style.width = "0%";
          $("lt-job-progress-wrap").setAttribute("aria-valuenow", "0");
        }
      }
      if (bestCard) bestCard.classList.add("hidden");
      if (emptyEl) emptyEl.classList.remove("hidden");
      return;
    }
    if (emptyEl) emptyEl.classList.add("hidden");
    if ($("lt-matrix-badge")) {
      $("lt-matrix-badge").textContent = state.lang === "en"
        ? (results.length + " Protocols")
        : (results.length + " پروتکل");
    }

    if (jobBar) {
      const showBar = Boolean(rep.job_id || !rep.done || rep.phase);
      jobBar.classList.toggle("hidden", !showBar);
      if (showBar) {
        const pct = Math.max(0, Math.min(100, Math.round(rep.progress_pct || 0)));
        const modeLabel = rep.mode ? t("lt_mode_" + rep.mode, rep.mode) : (rep.preset || "");
        if ($("lt-job-phase")) $("lt-job-phase").textContent = [modeLabel, linkTestPhaseLabel(rep.phase)].filter(Boolean).join(" · ");
        if ($("lt-job-count")) {
          const finished = rep.finished_count ?? (rep.done ? results.length : 0);
          $("lt-job-count").textContent = state.lang === "en"
            ? finished + " of " + results.length + " finished"
            : faDigits(finished) + " از " + faDigits(results.length) + " پایان یافته";
        }
        $("progress-arc").setAttribute("stroke-dasharray", pct + " 100");
        if ($("lt-job-pct")) $("lt-job-pct").textContent = pct + "%";
        const mtuBadge = $("lt-job-mtu");
        if (mtuBadge) {
          mtuBadge.classList.toggle("hidden", !(rep.path_mtu > 0));
          mtuBadge.textContent = rep.path_mtu > 0 ? "MTU " + rep.path_mtu + " · MSS " + (rep.recommended_mss || "—") : "";
        }
        if ($("lt-job-fill")) $("lt-job-fill").style.width = pct + "%";
        if ($("lt-job-progress-wrap")) $("lt-job-progress-wrap").setAttribute("aria-valuenow", String(pct));
      }
    }

    if (metaBar) {
      if (!rep.done) {
        metaBar.classList.add("hidden");
      } else if (rep.phase === "CANCELLED" || rep.phase === "TIMED_OUT") {
        metaBar.classList.add("hidden");
      } else {
        metaBar.classList.remove("hidden");
        const recBadge = $("lt-rec-badge");
        const recNote = $("lt-rec-note");
        if (rep.recommended) {
          metaBar.classList.remove("is-bad");
          if (recBadge) {
            recBadge.className = "badge badge-ok";
            recBadge.textContent = rep.recommended;
          }
          if (recNote) recNote.textContent = rep.recommended_note || "";
        } else {
          metaBar.classList.add("is-bad");
          if (recBadge) {
            recBadge.className = "badge badge-bad";
            recBadge.textContent = state.lang === "en" ? "No Passing Protocol" : "مسیر سالم یافت نشد";
          }
          if (recNote) {
            recNote.textContent = state.lang === "en"
              ? "Check Kharej Test Receiver and firewall/CAP_NET_RAW"
              : "گیرنده تست را در سرور خارج روشن نگه دارید یا خطای هر ردیف را بررسی کنید";
          }
        }
      }
    }

    for (const r of results) {
      const stInfo = r.status === "CANCELLED"
        ? { cls: "badge-muted", label: linkTestPhaseLabel(rep.phase === "TIMED_OUT" ? "TIMED_OUT" : "CANCELLED") }
        : stateBadgeInfo(r.status);
      const isRec = Boolean(r.recommended);
      const measuredBoth = r.upload && r.download
        ? r.upload.status === "PASS" && r.download.status === "PASS"
        : r.upload_mbps > 0 && r.download_mbps > 0;
      const canApply = rep.done && rep.phase === "COMPLETE" && measuredBoth;
      const pct = Math.max(0, Math.min(100, Math.round(r.progress_pct || (rep.done ? 100 : 0))));
      const echoTxt = r.echoes_total > 0 ? ((r.echoes_done || 0) + "/" + r.echoes_total) : "—";
      const portTxt = (r.port || "—") + (r.port_proto ? ("/" + r.port_proto) : "");
      const progFillCls = "lt-mini-fill" + (r.status === "PASS" ? " is-ok" : (r.status === "BLOCKED" ? " is-bad" : (r.status === "UNSTABLE" || r.status === "LOSSY" ? " is-warn" : "")));

      const makeApplyBtn = function () {
        const b = el("button", {
          type: "button",
          class: "btn btn-sm " + (isRec ? "btn-primary" : "") + " ctrl-need",
          text: t("lt_apply_btn", "اعمال حامل")
        });
        b.disabled = !state.controlsEnabled || !canApply;
        b.addEventListener("click", function () { applyLinktestCarrier(r.protocol, b); });
        return b;
      };

      const protoCell = el("div", null,
        el("div", { class: "head-actions" },
          el("strong", { class: "mono ltr-val", text: r.protocol + (r.direction ? " · "+r.direction : "") }),
          isRec ? el("span", { class: "badge badge-ok", text: t("lt_recommended", "پیشنهادی") }) : null
        ),
        r.kind ? el("div", { class: "lt-row-note", text: r.kind }) : null
      );

      const statusNote = r.error ? String(r.error) : "";
      const statusCell = el("div", null,
        el("span", { class: "badge " + stInfo.cls, text: stInfo.label }),
        statusNote ? el("div", { class: "lt-row-note", text: statusNote }) : null
      );

      const makeProgCell = function () {
        return el("div", { class: "lt-proto-prog" },
          el("div", { class: "lt-proto-prog-meta mono ltr-val" },
            el("span", { text: echoTxt }),
            el("span", { text: pct + "%" })
          ),
          el("div", { class: "lt-row-note", text: linkTestPhaseLabel(r.phase) }),
          el("div", { class: "lt-mini-track", role: "progressbar", "aria-label": r.protocol, "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": String(pct) },
            el("div", { class: progFillCls, style: "width:" + pct + "%" })
          )
        );
      };

      function speedCell(direction, legacyMbps) {
        if (!direction) return legacyMbps > 0 ? unitValEl(legacyMbps.toFixed(1), "Mbps") : el("span", { text: "—" });
        const measured = direction.status === "PASS" || direction.status === "PARTIAL";
        const target = Number(direction.target_bytes || 0);
        const bytes = Number(direction.bytes || 0);
        const progress = target ? Math.min(100, Math.floor(bytes * 100 / target)) : 0;
        return el("div", { class: "lt-direction" },
          el("span", { class: "lt-direction-label", text: linkTestPhaseLabel(direction.status) }),
          measured ? unitValEl(Number(direction.mbps || 0).toFixed(1), "Mbps") : null,
          direction.status === "RUNNING" && target ? el("progress", {
            max: "100", value: String(progress), "aria-label": linkTestPhaseLabel("SPEED")
          }) : null,
          direction.error ? el("div", { class: "lt-row-note", text: direction.error }) : null);
      }

      tbody.appendChild(el("tr", { class: isRec ? "is-recommended" : "" },
        el("td", null, protoCell),
        el("td", null, el("span", { class: "badge badge-muted mono ltr-val", text: portTxt })),
        el("td", null, statusCell),
        el("td", null, makeProgCell()),
        el("td", null, r.avg_rtt_ms > 0 ? unitValEl(r.avg_rtt_ms.toFixed(1), "ms") : el("span", { text: "—" })),
        el("td", null, r.jitter_ms > 0 ? unitValEl(r.jitter_ms.toFixed(1), "ms") : el("span", { text: "—" })),
        el("td", null, unitValEl(Number(r.loss_pct || 0).toFixed(1), "%")),
        el("td", null, speedCell(r.upload, r.upload_mbps)),
        el("td", null, speedCell(r.download, r.download_mbps)),
        el("td", { class: "mono ltr-val", text: String(Math.round(r.score || 0)) }),
        el("td", null, makeApplyBtn())
      ));

      mob.appendChild(el("div", { class: "mobile-card" + (isRec ? " is-recommended" : "") },
        el("div", { class: "mobile-card-head" },
          el("div", { class: "head-actions" },
            el("strong", { class: "mono ltr-val", text: r.protocol + (r.direction ? " · "+r.direction : "") }),
            el("span", { class: "badge badge-muted mono ltr-val", text: portTxt }),
            isRec ? el("span", { class: "badge badge-ok", text: t("lt_recommended", "پیشنهادی") }) : null
          ),
          el("span", { class: "badge " + stInfo.cls, text: stInfo.label })
        ),
        makeProgCell(),
        statusNote ? el("div", { class: "lt-row-note", text: statusNote }) : null,
        el("div", { class: "mobile-card-grid" },
          el("div", null, el("div", { class: "mobile-card-lbl", text: "RTT / Loss" }), el("div", null, r.avg_rtt_ms > 0 ? unitValEl(r.avg_rtt_ms.toFixed(1), "ms") : "—", " · ", unitValEl(Number(r.loss_pct || 0).toFixed(1), "%"))),
          el("div", null, el("div", { class: "mobile-card-lbl", text: linkTestPhaseLabel("UPLOAD") }), speedCell(r.upload, r.upload_mbps)),
          el("div", null, el("div", { class: "mobile-card-lbl", text: linkTestPhaseLabel("DOWNLOAD") }), speedCell(r.download, r.download_mbps))
        ),
        el("div", { class: "mobile-card-foot" },
          el("span", { class: "mono ltr-val", text: "Score: " + Math.round(r.score || 0) }),
          makeApplyBtn()
        )
      ));
    }

    if (bestCard) {
      const bs = rep.done ? rep.best_settings : null;
      if (!bs) {
        bestCard.classList.add("hidden");
      } else {
        bestCard.classList.remove("hidden");
        const grid = $("lt-best-grid");
        if (grid) {
          clearEl(grid);
          const kv = function (k, v) {
            return el("div", { class: "lt-best-item" },
              el("span", { class: "meta-k", text: k }),
              el("strong", { class: "mono ltr-val", text: v })
            );
          };
          const fa = state.lang !== "en";
          const bestHead = bestCard.querySelector(".lt-best-head .sub-heading");
          if (bestHead) bestHead.textContent = fa ? "بهترین تنظیمات پیشنهادی" : "BEST SETTINGS";
          grid.append(
            kv(fa ? "حامل پیشنهادی" : "Transport", bs.protocol + " (:" + bs.port + ")"),
            kv(fa ? "دانلود میانگین / اوج" : "Download avg / peak", bs.sustained_down_mbps.toFixed(1) + " / " + bs.peak_down_mbps.toFixed(1) + " Mbps"),
            kv(fa ? "آپلود میانگین / اوج" : "Upload avg / peak", bs.sustained_up_mbps.toFixed(1) + " / " + bs.peak_up_mbps.toFixed(1) + " Mbps"),
            kv(fa ? "تأخیر میانگین / بیشینه" : "Latency avg / max", bs.avg_rtt_ms.toFixed(0) + " / " + bs.max_rtt_ms.toFixed(0) + " ms"),
            kv("Path MTU", String(rep.path_mtu || "—")),
            kv("TCP MSS Clamp", String(rep.recommended_mss || bs.suggested_mss_clamp || "—")),
            kv(fa ? "پروفایل کارایی" : "Perf Profile", bs.perf_profile || "balanced"),
            kv(fa ? "Keepalive / تپش" : "Keepalive / HB", bs.keepalive_sec + "s / " + bs.heartbeat_sec + "s")
          );
        }
        const notesEl = $("lt-notes-list");
        if (notesEl) {
          clearEl(notesEl);
          const notes = rep.notes || [];
          notesEl.classList.toggle("hidden", notes.length === 0);
          for (const n of notes) {
            notesEl.appendChild(el("div", { class: "mono ltr-val", text: "• " + n }));
          }
        }
      }
    }
  }

  // Secondary Local Panel HTTP Speedtest (Intelligent Adaptive Multi-Stream Saturation)
  let speedTestInFlight = false;
  async function runSpeedTest() {
    if (speedTestInFlight) return;
    speedTestInFlight = true;
    const btn = $("btn-start-speedtest");
    const statusLine = $("speedtest-status-line");
    setButtonLoading(btn, "...");

    async function runAdaptivePhase(kind, valElId) {
      const minMs = 10000;
      const maxMs = 22000;
      const maxStreams = 12;
      const ctrl = new AbortController();
      const t0 = performance.now();
      let totalBytes = 0;
      let winBytes = 0;
      let winAt = t0;
      let peakMbps = 0;
      let activeStreams = 4;
      const steadySamples = [];
      const workerPromises = [];

      const ulSmall = kind === "up" ? new Uint8Array(250 * 1000) : null;
      const ulMed = kind === "up" ? new Uint8Array(1000 * 1000) : null;
      const ulBig = kind === "up" ? new Uint8Array(2000 * 1000) : null;

      function pickUploadChunk() {
        const ref = Math.max(peakMbps, steadySamples.length ? steadySamples[steadySamples.length - 1] : 0);
        if (ref >= 120) return ulBig;
        if (ref >= 25) return ulMed;
        return ulSmall;
      }

      async function spawnWorker() {
        while (!ctrl.signal.aborted && (performance.now() - t0) < maxMs) {
          try {
            if (kind === "down") {
              const res = await fetch(apiURL("api/v1/speedtest/download?size=50000000"), {
                cache: "no-store",
                signal: ctrl.signal
              });
              if (!res.ok || !res.body) break;
              const reader = res.body.getReader();
              while (true) {
                const chunk = await reader.read();
                if (chunk.done) break;
                totalBytes += chunk.value.length;
              }
            } else {
              const bodyChunk = pickUploadChunk();
              const res = await fetch(apiURL("api/v1/speedtest/upload"), {
                method: "POST",
                headers: { "Content-Type": "application/octet-stream" },
                credentials: "same-origin",
                body: bodyChunk,
                signal: ctrl.signal
              });
              if (!res.ok) break;
              const json = await res.json();
              totalBytes += Number(json.bytes_received || bodyChunk.length);
            }
          } catch (e) {
            if (ctrl.signal.aborted) break;
            throw e;
          }
        }
      }

      for (let i = 0; i < activeStreams; i++) {
        workerPromises.push(spawnWorker());
      }

      const timer = setInterval(function () {
        const now = performance.now();
        const elMs = now - t0;
        const winSec = (now - winAt) / 1000;
        let intervalMbps = 0;
        if (winSec >= 0.45) {
          intervalMbps = ((totalBytes - winBytes) * 8) / (winSec * 1e6);
          winAt = now;
          winBytes = totalBytes;
          if (intervalMbps > peakMbps) peakMbps = intervalMbps;
          if (elMs >= 1000) steadySamples.push(intervalMbps);

          // Adaptive stream scaling based on measured headroom
          let desiredStreams = activeStreams;
          if (elMs >= 4000 && Math.max(intervalMbps, peakMbps) >= 120) desiredStreams = Math.min(maxStreams, 12);
          else if (elMs >= 2000 && Math.max(intervalMbps, peakMbps) >= 25) desiredStreams = Math.min(maxStreams, 8);
          while (activeStreams < desiredStreams && !ctrl.signal.aborted) {
            activeStreams++;
            workerPromises.push(spawnWorker());
          }
        }

        const displayMbps = steadySamples.length
          ? steadySamples[steadySamples.length - 1]
          : (totalBytes * 8) / (Math.max(elMs / 1000, 0.1) * 1e6);
        if ($(valElId) && (kind === "down" || totalBytes > 0)) {
          clearEl($(valElId));
          $(valElId).appendChild(unitValEl(displayMbps.toFixed(1), "Mbps"));
        }
        if (statusLine) {
          const dirTag = kind === "down" ? "↓" : "↑";
          statusLine.textContent = dirTag + " " + activeStreams + "x · " + (elMs / 1000).toFixed(1) + "s · Peak " + peakMbps.toFixed(1) + " Mbps";
        }

        // Intelligent plateau detection after minMs
        if (elMs >= minMs && steadySamples.length >= 6) {
          const tail = steadySamples.slice(-6);
          const minW = Math.min.apply(null, tail);
          const maxW = Math.max.apply(null, tail);
          if (maxW > 0 && (maxW - minW) / maxW <= 0.14 && maxW <= peakMbps * 1.03) {
            ctrl.abort();
            return;
          }
        }
        if (elMs >= maxMs) ctrl.abort();
      }, 500);

      await Promise.all(workerPromises);
      clearInterval(timer);

      const endElSec = Math.max((performance.now() - t0) / 1000, 0.1);
      let sustainedMbps = (totalBytes * 8) / (endElSec * 1e6);
      if (steadySamples.length >= 4) {
        const sorted = steadySamples.slice().sort(function (a, b) { return a - b; });
        const startIdx = Math.floor(sorted.length * 0.4);
        const slice = sorted.slice(startIdx);
        sustainedMbps = slice.reduce(function (a, b) { return a + b; }, 0) / slice.length;
      }
      peakMbps = Math.max(peakMbps, sustainedMbps);
      if ($(valElId)) {
        clearEl($(valElId));
        $(valElId).appendChild(unitValEl(sustainedMbps.toFixed(1), "Mbps"));
      }
      return { avg: sustainedMbps, peak: peakMbps };
    }

    try {
      const pingData = await apiGet("/api/v1/speedtest/ping");
      if ($("speed-val-ping")) {
        clearEl($("speed-val-ping"));
        $("speed-val-ping").appendChild(unitValEl(Number(pingData.best_rtt_ms || 0).toFixed(1), "ms"));
      }

      const dlRes = await runAdaptivePhase("down", "speed-val-down");
      const ulRes = await runAdaptivePhase("up", "speed-val-up");

      if (statusLine) {
        statusLine.textContent = "Peak ↓ " + dlRes.peak.toFixed(1) + " / ↑ " + ulRes.peak.toFixed(1) + " Mbps";
      }
    } catch (err) {
      if (statusLine) statusLine.textContent = err.message;
    } finally {
      speedTestInFlight = false;
      clearButtonLoading(btn);
    }
  }
