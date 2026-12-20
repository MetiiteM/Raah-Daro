  let _coordES = null;
  let _lastCoordSnap = null;

  function renderCoordRows(tbodyId, rows) {
    const tb = $(tbodyId);
    if (!tb) return;
    tb.textContent = "";
    (rows || []).forEach(function (r) {
      const tr = document.createElement("tr");
      const badgeCls = r.status === "OK" ? "badge-ok"
        : r.status === "UNSTABLE" ? "badge-warn"
        : r.status === "TESTING" ? "badge-accent"
        : r.status === "DOWN" ? "badge-bad" : "badge-muted";
      const cells = [
        { cls: "mono ltr-val", text: r.protocol || "-" },
        { badge: badgeCls, text: r.status || "QUEUED" },
        { cls: "mono ltr-val", text: r.rtt_ms ? r.rtt_ms.toFixed(1) + " ms" : "—" },
        { cls: "mono ltr-val", text: r.status === "OK" || r.status === "UNSTABLE" || r.status === "DOWN" ? (r.loss_pct || 0).toFixed(1) + "%" : "—" },
        { cls: "mono ltr-val", text: (r.up_mbps || r.down_mbps) ? (r.up_mbps || 0).toFixed(1) + " / " + (r.down_mbps || 0).toFixed(1) : "—" },
        { cls: "mono ltr-val", text: r.score ? String(r.score) : "—" }
      ];
      cells.forEach(function (c) {
        const td = document.createElement("td");
        if (c.badge) {
          const sp = document.createElement("span");
          sp.className = "badge mono ltr-val " + c.badge;
          sp.textContent = c.text;
          td.appendChild(sp);
        } else {
          td.className = c.cls || "";
          td.textContent = c.text;
        }
        tr.appendChild(td);
      });
      tb.appendChild(tr);
    });
  }

  function renderCoordSnapshot(snap) {
    if (!snap) return;
    _lastCoordSnap = snap;
    const phaseB = $("coord-phase-badge");
    const pctB = $("coord-pct-badge");
    const codeWrap = $("coord-code-wrap");
    const joinCmd = $("coord-join-cmd");
    const resWrap = $("coord-results");
    const bestCard = $("coord-best-card");
    const bestSum = $("coord-best-summary");
    const stopBtn = $("btn-coord-stop");
    const startBtn = $("btn-coord-start");

    if (phaseB) phaseB.textContent = snap.phase || "idle";
    if (pctB) pctB.textContent = String(snap.percent || 0) + "%";
    if (snap.code && codeWrap && joinCmd) {
      codeWrap.classList.remove("hidden");
      joinCmd.textContent = snap.join_command || snap.code;
    }
    const active = snap.phase && snap.phase !== "idle" && !snap.done;
    if (stopBtn) stopBtn.classList.toggle("hidden", !active);
    if (startBtn) startBtn.classList.toggle("hidden", Boolean(active));

    if (resWrap && (snap.reverse_rows || snap.direct_rows)) {
      resWrap.classList.remove("hidden");
      renderCoordRows("coord-rev-tbody", snap.reverse_rows);
      renderCoordRows("coord-dir-tbody", snap.direct_rows);
    }
    if (bestCard && bestSum && snap.best) {
      const parts = [];
      if (snap.best.best_reverse) parts.push("Rev: " + snap.best.best_reverse.protocol + " (" + snap.best.best_reverse.score + ")");
      if (snap.best.best_direct) parts.push("Dir: " + snap.best.best_direct.protocol + " (" + snap.best.best_direct.score + ")");
      if (snap.best.path_mtu) parts.push("MTU " + snap.best.path_mtu);
      if (snap.best.tcp_mss_clamp) parts.push("MSS " + snap.best.tcp_mss_clamp);
      if (snap.best.recommended_preset) parts.push("Preset " + snap.best.recommended_preset);
      bestCard.classList.toggle("hidden", parts.length === 0);
      bestSum.textContent = parts.join(" · ");
    }
  }

  function openCoordStream() {
    if (_coordES || typeof EventSource !== "function") return;
    try {
      const base = (typeof apiUrl === "function") ? apiUrl("/api/v1/linktest/coordinator/stream") : "/api/v1/linktest/coordinator/stream";
      _coordES = new EventSource(base, { withCredentials: true });
      _coordES.onmessage = function (ev) {
        try { renderCoordSnapshot(JSON.parse(ev.data)); } catch (_) {}
      };
      _coordES.onerror = function () {
        if (_coordES) { _coordES.close(); _coordES = null; }
      };
    } catch (_) {}
  }

  function initCoordinatorUI() {
    const startBtn = $("btn-coord-start");
    const stopBtn = $("btn-coord-stop");
    const joinBtn = $("btn-coord-join");
    const copyBtn = $("btn-coord-copy");
    const winBtn = $("btn-coord-apply-winner");
    if (!startBtn && !joinBtn) return;

    if (startBtn && !startBtn._coordBound) {
      startBtn._coordBound = true;
      startBtn.addEventListener("click", function () {
        const host = ($("coord-iran-host") && $("coord-iran-host").value || "").trim();
        runAction(startBtn, async function () {
          const snap = await apiPost("/api/v1/linktest/coordinator/start", { host: host });
          renderCoordSnapshot(snap);
          openCoordStream();
          toast(state.lang === "en" ? "Coordinator started on Iran" : "هماهنگ‌کننده تست روی ایران فعال شد", "ok");
        });
      });
    }
    if (stopBtn && !stopBtn._coordBound) {
      stopBtn._coordBound = true;
      stopBtn.addEventListener("click", function () {
        runAction(stopBtn, async function () {
          await apiPost("/api/v1/linktest/coordinator/stop", {});
          if (_coordES) { _coordES.close(); _coordES = null; }
          if ($("coord-phase-badge")) $("coord-phase-badge").textContent = "idle";
          stopBtn.classList.add("hidden");
          if (startBtn) startBtn.classList.remove("hidden");
        });
      });
    }
    if (joinBtn && !joinBtn._coordBound) {
      joinBtn._coordBound = true;
      joinBtn.addEventListener("click", function () {
        const code = ($("coord-join-input") && $("coord-join-input").value || "").trim();
        if (!code) { toast(state.lang === "en" ? "Paste RD-TEST1| code first" : "ابتدا کد RD-TEST1| را وارد کنید", "warn"); return; }
        runAction(joinBtn, async function () {
          await apiPost("/api/v1/linktest/coordinator/join", { code: code });
          openCoordStream();
          toast(state.lang === "en" ? "Joined Iran coordinator" : "به تست ایران متصل شد", "ok");
        });
      });
    }
    if (copyBtn && !copyBtn._coordBound) {
      copyBtn._coordBound = true;
      copyBtn.addEventListener("click", function () {
        const txt = (_lastCoordSnap && _lastCoordSnap.join_command) || ($("coord-join-cmd") && $("coord-join-cmd").textContent) || "";
        if (txt && navigator.clipboard) navigator.clipboard.writeText(txt).then(function () { toast("Copied!", "ok"); });
      });
    }
    if (winBtn && !winBtn._coordBound) {
      winBtn._coordBound = true;
      winBtn.addEventListener("click", function () {
        const best = _lastCoordSnap && _lastCoordSnap.best;
        const b = best && (best.best_reverse || best.best_direct);
        if (!b) return;
        if (typeof switchTab === "function") switchTab("tunnels");
        setTimeout(function () {
          if (typeof window.rdOpenWinnerTunnel === "function") {
            window.rdOpenWinnerTunnel({
              protocol: b.protocol,
              direction: b.direction,
              preset: best.recommended_preset || "balance",
              tcp_mss_clamp: best.tcp_mss_clamp || 0
            });
          } else {
            toast((state.lang === "en" ? "Winner ready: " : "تنظیم برنده آماده است: ") + b.protocol + " (" + b.direction + ")", "ok");
          }
        }, 80);
      });
    }
    apiGet("/api/v1/linktest/coordinator/status").then(function (snap) {
      if (snap && snap.phase && snap.phase !== "idle") {
        renderCoordSnapshot(snap);
        if (!snap.done) openCoordStream();
      }
    }).catch(function () {});
  }
