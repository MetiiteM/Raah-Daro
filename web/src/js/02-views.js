function renderDashboard() {
  const kpi = $("kpi-grid");
  clear(kpi);
  const total = state.tunnels.length;
  let upCount = 0;
  let rxSum = 0;
  let txSum = 0;
  let rttSum = 0;
  let rttN = 0;
  state.tunnels.forEach(function (tn) {
    if (String(tn.state).toUpperCase() === "UP" || tn.state === "CONNECTED") upCount++;
    rxSum += Number(tn.down) || 0;
    txSum += Number(tn.up) || 0;
    if (Number(tn.rtt) > 0) { rttSum += Number(tn.rtt); rttN++; }
  });
  const daemonOn = Boolean(state.status && state.status.daemon_running);
  const role = (state.status && state.status.role) || "NODE";
  const cards = [
    { label: t("active_tunnels"), val: upCount + " / " + total, sub: "tunnels.yaml" },
    { label: t("live_throughput"), val: rxSum.toFixed(1) + " / " + txSum.toFixed(1), sub: "↓ / ↑ Mbps" },
    { label: t("avg_rtt"), val: rttN > 0 ? (rttSum / rttN).toFixed(1) + " ms" : "—", sub: "Ed25519 mTLS 1.3" },
    { label: t("daemon_status"), val: daemonOn ? t("online") : t("offline"), sub: role.toUpperCase() }
  ];
  cards.forEach(function (c) {
    kpi.appendChild(h("div", { class: "kpi-card" },
      h("div", { class: "kpi-label", text: c.label }),
      h("div", { class: "kpi-value ltr-val", text: c.val }),
      h("div", { class: "kpi-sub ltr-val", text: c.sub })
    ));
  });

  const wrap = $("dash-tunnels-wrap");
  clear(wrap);
  if (total === 0) {
    wrap.appendChild(h("p", { class: "muted", text: t("no_tunnels") }));
    return;
  }
  const rows = state.tunnels.map(function (tn) {
    return h("tr", null,
      h("td", { class: "ltr-val", text: tn.name }),
      h("td", null, h("span", { class: pillClass(tn.state), text: tn.state || "OFF" })),
      h("td", null, h("span", { class: "pill pill-cyan ltr-val", text: tn.direction })),
      h("td", { class: "ltr-val", text: tn.protocol || "tcp-tls" }),
      h("td", { class: "ltr-val", text: tn.rtt > 0 ? tn.rtt.toFixed(1) + " ms" : "—" })
    );
  });
  wrap.appendChild(h("table", null,
    h("thead", null, h("tr", null,
      h("th", { text: "Name" }), h("th", { text: "State" }), h("th", { text: "Dir" }), h("th", { text: "Transport" }), h("th", { text: "RTT" })
    )),
    h("tbody", null, rows)
  ));
}

function renderTunnels() {
  const grid = $("tunnels-grid");
  clear(grid);
  if (state.tunnels.length === 0) {
    grid.appendChild(h("div", { class: "card" }, h("p", { class: "muted", text: t("no_tunnels") })));
    return;
  }
  state.tunnels.forEach(function (tn) {
    const quotaPct = tn.quota_gb > 0 ? Math.min(100, (Number(tn.used_bytes || 0) / (tn.quota_gb * 1e9)) * 100) : 0;
    const fillCls = "quota-fill" + (quotaPct >= 90 ? " crit" : quotaPct >= 70 ? " warn" : "");
    const card = h("article", { class: "tunnel-card" },
      h("div", { class: "tc-head" },
        h("div", { class: "tc-name ltr-val", text: tn.name }),
        h("span", { class: pillClass(tn.state), text: tn.state || "OFF" })
      ),
      h("div", { class: "tc-badges" },
        h("span", { class: "pill pill-cyan ltr-val", text: tn.direction }),
        h("span", { class: "pill pill-amber ltr-val", text: tn.protocol || "tcp-tls" }),
        tn.mode === "l3" ? h("span", { class: "pill pill-info ltr-val", text: "L3 TUN" }) : null
      ),
      h("div", { class: "muted ltr-val", text: tn.endpoint + (tn.peer_ip ? "  ⇄  " + tn.peer_ip : "") }),
      h("div", { class: "tc-stats" },
        h("div", { class: "tc-stat" }, h("span", { text: "RTT / Jitter" }), h("strong", { class: "ltr-val", text: (tn.rtt > 0 ? tn.rtt.toFixed(1) : "—") + " / " + (tn.jitter > 0 ? tn.jitter.toFixed(1) : "—") + " ms" })),
        h("div", { class: "tc-stat" }, h("span", { text: "Loss / Retx" }), h("strong", { class: "ltr-val", text: Number(tn.loss || 0).toFixed(1) + "% / " + Number(tn.retransmit_pct || 0).toFixed(1) + "%" })),
        h("div", { class: "tc-stat" }, h("span", { text: "Speed ↓/↑" }), h("strong", { class: "ltr-val", text: Number(tn.down || 0).toFixed(1) + " / " + Number(tn.up || 0).toFixed(1) + " Mbps" })),
        h("div", { class: "tc-stat" }, h("span", { text: "Uptime" }), h("strong", { class: "ltr-val", text: fmtUptime(tn.uptime_sec) }))
      ),
      tn.quota_gb > 0 ? h("div", null,
        h("div", { class: "muted ltr-val", text: "Quota: " + fmtBytes(tn.used_bytes) + " / " + tn.quota_gb + " GB (" + quotaPct.toFixed(0) + "%)" }),
        h("div", { class: "quota-bar" }, h("div", { class: fillCls, style: "width:" + quotaPct.toFixed(1) + "%" }))
      ) : null,
      h("div", { class: "tc-actions" },
        h("button", { class: "btn btn-amber btn-sm", type: "button", text: t("share_qr"), onClick: function () { openShareModal(tn.name); } }),
        h("button", { class: "btn btn-ghost btn-sm", type: "button", text: t("edit"), onClick: function () { openEditModal(tn); } }),
        h("button", { class: "btn btn-ghost btn-sm", type: "button", text: tn.enabled ? t("disable") : t("enable"), onClick: function () { toggleTunnel(tn); } }),
        h("button", { class: "btn btn-danger btn-sm", type: "button", text: t("del"), onClick: function () { confirmDelete(tn.name); } })
      )
    );
    grid.appendChild(card);
  });
}

function openNewTunnelModal(prefill) {
  const pf = prefill || {};
  const nameInp = h("input", { class: "input ltr-val", type: "text", value: pf.name || "iran-main" });
  const dirSel = h("select", { class: "input ltr-val" },
    h("option", { value: "reverse", text: "reverse (Kharej → Iran)" }),
    h("option", { value: "direct", text: "direct (Iran → Kharej)" })
  );
  if (pf.direction) dirSel.value = pf.direction;
  const protoSel = h("select", { class: "input ltr-val" }, TRANSPORTS.map(function (tr) {
    const lbl = tr === "asymmetric-quic" ? "asymmetric-quic (Fake-TCP / Asymmetric Spoof)" : tr;
    return h("option", { value: tr, text: lbl });
  }));
  if (pf.protocol && TRANSPORTS.indexOf(pf.protocol) >= 0) protoSel.value = pf.protocol;
  const wpSel = h("select", { class: "input ltr-val" }, h("option", { value: "fake-tcp", text: "fake-tcp" }), h("option", { value: "udp", text: "udp" }));
  const wpWrap = h("label", { class: "field" + (protoSel.value === "asymmetric-quic" ? "" : " hidden") }, h("span", { text: "Wire Profile" }), wpSel);
  const hostInp = h("input", { class: "input ltr-val", type: "text", value: "0.0.0.0", placeholder: "0.0.0.0 or 198.51.100.20" });
  const portInp = h("input", { class: "input ltr-val", type: "number", value: String(defaultPort(protoSel.value)) });
  protoSel.addEventListener("change", function () {
    portInp.value = String(defaultPort(protoSel.value));
    wpWrap.classList.toggle("hidden", protoSel.value !== "asymmetric-quic");
  });
  const presetSel = h("select", { class: "input ltr-val" }, ["balance", "turbo", "aggressive", "throughput"].map(function (pr) {
    return h("option", { value: pr, text: pr });
  }));
  if (pf.preset) presetSel.value = pf.preset;
  const quotaInp = h("input", { class: "input ltr-val", type: "number", step: "0.1", value: "0" });
  const mssInp = h("input", { class: "input ltr-val", type: "number", value: String(pf.tcp_mss_clamp || 0) });

  const body = [
    h("label", { class: "field" }, h("span", { text: "Name" }), nameInp),
    h("label", { class: "field" }, h("span", { text: "Direction" }), dirSel),
    h("label", { class: "field" }, h("span", { text: "Transport" }), protoSel),
    wpWrap,
    h("div", { class: "split-grid" },
      h("label", { class: "field" }, h("span", { text: "Host" }), hostInp),
      h("label", { class: "field" }, h("span", { text: "Port" }), portInp)
    ),
    h("div", { class: "split-grid" },
      h("label", { class: "field" }, h("span", { text: "Preset" }), presetSel),
      h("label", { class: "field" }, h("span", { text: "Quota GB (0=∞)" }), quotaInp)
    ),
    h("label", { class: "field" }, h("span", { text: "TCP MSS Clamp (0=auto)" }), mssInp)
  ];
  const saveBtn = h("button", { class: "btn btn-amber", type: "button", text: t("save"), onClick: async function () {
    const payload = {
      name: nameInp.value.trim(),
      direction: dirSel.value,
      endpoint: buildEndpoint(protoSel.value, hostInp.value.trim() || "0.0.0.0", Number(portInp.value) || 19443),
      preset: presetSel.value,
      quota_gb: Number(quotaInp.value) || 0,
      tcp_mss_clamp: Number(mssInp.value) || 0,
      carry_udp: true,
      enabled: true
    };
    if (protoSel.value === "asymmetric-quic") payload.wire_profile = wpSel.value;
    if (protoSel.value === "l3") {
      payload.mode = "l3";
      payload.tun_name = "rdtun0";
      payload.tun_cidr = "10.200.0.1/30";
      payload.peer_cidr = "10.200.0.2/30";
      payload.mtu = 1380;
    }
    try {
      await api("/api/v1/tunnels", { method: "POST", body: payload });
      closeModal();
      toast("Saved " + payload.name);
      await loadAll();
    } catch (e) { toast(e.message, "err"); }
  }});
  openModal(t("new_tunnel"), body, [h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), saveBtn]);
}

function openImportModal() {
  const ta = h("textarea", { class: "input ltr-val", rows: "4", placeholder: "rd://..." });
  const resBox = h("div", { class: "hidden" });
  const applyBtn = h("button", { class: "btn btn-amber", type: "button", text: t("apply"), onClick: async function () {
    try {
      const res = await api("/api/v1/tunnels/import", { method: "POST", body: { link: ta.value.trim(), role: "secondary" } });
      clear(resBox);
      resBox.className = "code-box";
      const hs = res.handshake || {};
      resBox.appendChild(h("div", null,
        h("span", { class: pillClass(hs.code), text: hs.code || "IMPORTED" }),
        "  " + (hs.detail || "")
      ));
      toast("Imported " + ((res.profile && res.profile.name) || ""));
      await loadAll();
    } catch (e) { toast(e.message, "err"); }
  }});
  openModal(t("import_rd"), [h("label", { class: "field" }, h("span", { text: "rd:// Setup Link" }), ta), resBox],
    [h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), applyBtn]);
}

async function openShareModal(name) {
  try {
    const data = await api("/api/v1/tunnels/" + encodeURIComponent(name) + "/link");
    const cmd = "sudo rd addtunnel '" + data.link + "'";
    const nodes = [
      data.qr_data_uri ? h("img", { class: "qr-img", src: data.qr_data_uri, alt: "QR code" }) : null,
      h("div", { class: "code-box", text: data.link }),
      h("div", { class: "code-box", text: cmd })
    ];
    openModal(t("share_qr") + " — " + name, nodes, [
      h("button", { class: "btn btn-ghost", type: "button", text: "Copy rd://", onClick: function () { copyText(data.link); } }),
      h("button", { class: "btn btn-amber", type: "button", text: "Copy CLI", onClick: function () { copyText(cmd); } })
    ]);
  } catch (e) { toast(e.message, "err"); }
}

function openEditModal(tn) {
  const epInp = h("input", { class: "input ltr-val", type: "text", value: tn.endpoint });
  const presetInp = h("input", { class: "input ltr-val", type: "text", value: tn.preset || "balance" });
  const quotaInp = h("input", { class: "input ltr-val", type: "number", step: "0.1", value: String(tn.quota_gb || 0) });
  const mssInp = h("input", { class: "input ltr-val", type: "number", value: String(tn.tcp_mss_clamp || 0) });
  const buildPayload = function () {
    return {
      name: tn.name, peer_id: tn.peer_id, enabled: tn.enabled, direction: tn.direction,
      endpoint: epInp.value.trim(), preset: presetInp.value.trim(),
      quota_gb: Number(quotaInp.value) || 0, tcp_mss_clamp: Number(mssInp.value) || 0, carry_udp: true
    };
  };
  const reviewBtn = h("button", { class: "btn btn-amber", type: "button", text: t("review_changes"), onClick: async function () {
    const payload = buildPayload();
    try {
      const dry = await api("/api/v1/tunnels/" + encodeURIComponent(tn.name) + "?dry_run=true", { method: "PUT", body: payload });
      const diffs = dry.diff || [];
      const diffNodes = diffs.length === 0 ? [h("p", { class: "muted", text: "No changes." })] : diffs.map(function (d) {
        return h("div", { class: "diff-row ltr-val" }, h("strong", { text: d.field }), h("span", { class: "muted", text: d.old || "—" }), h("span", { style: "color:var(--amber)", text: d.new || "—" }));
      });
      const confirmBtn = h("button", { class: "btn btn-amber", type: "button", text: t("apply"), onClick: async function () {
        try {
          await api("/api/v1/tunnels/" + encodeURIComponent(tn.name), { method: "PUT", body: payload });
          closeModal();
          toast("Updated " + tn.name);
          await loadAll();
        } catch (e) { toast(e.message, "err"); }
      }});
      openModal(t("review_changes") + " — " + tn.name, diffNodes, [h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), confirmBtn]);
    } catch (e) { toast(e.message, "err"); }
  }});
  openModal(t("edit") + " — " + tn.name, [
    h("label", { class: "field" }, h("span", { text: "Endpoint" }), epInp),
    h("label", { class: "field" }, h("span", { text: "Preset" }), presetInp),
    h("div", { class: "split-grid" },
      h("label", { class: "field" }, h("span", { text: "Quota GB" }), quotaInp),
      h("label", { class: "field" }, h("span", { text: "TCP MSS" }), mssInp)
    )
  ], [h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }), reviewBtn]);
}

async function toggleTunnel(tn) {
  try {
    await api("/api/v1/tunnels/" + encodeURIComponent(tn.name), {
      method: "PUT",
      body: { name: tn.name, peer_id: tn.peer_id, enabled: !tn.enabled, direction: tn.direction, endpoint: tn.endpoint, preset: tn.preset || "balance", quota_gb: tn.quota_gb || 0, tcp_mss_clamp: tn.tcp_mss_clamp || 0, carry_udp: true }
    });
    await loadAll();
  } catch (e) { toast(e.message, "err"); }
}

function confirmDelete(name) {
  openModal(t("del") + " — " + name, [h("p", { class: "muted", text: "Atomically remove tunnel from tunnels.yaml (.bak saved)?" })], [
    h("button", { class: "btn btn-ghost", type: "button", text: t("cancel"), onClick: closeModal }),
    h("button", { class: "btn btn-danger", type: "button", text: t("del"), onClick: async function () {
      try {
        await api("/api/v1/tunnels/" + encodeURIComponent(name), { method: "DELETE" });
        closeModal();
        toast("Deleted " + name);
        await loadAll();
      } catch (e) { toast(e.message, "err"); }
    }})
  ]);
}

function renderCoordSnapshot(snap) {
  state.coordSnap = snap;
  if (!snap) return;
  const codeBox = $("coord-code-box");
  if (snap.join_command) {
    clear(codeBox);
    codeBox.classList.remove("hidden");
    codeBox.appendChild(h("div", { text: snap.join_command }));
    codeBox.appendChild(h("button", { class: "btn btn-ghost btn-sm", type: "button", style: "margin-top:8px", text: t("copy"), onClick: function () { copyText(snap.join_command); } }));
  }
  const meta = $("coord-meta");
  clear(meta);
  if (snap.host) meta.appendChild(h("span", { class: "pill pill-cyan ltr-val", text: snap.host + " <-> " + (snap.peer_addr || "waiting") }));
  meta.appendChild(h("span", { class: "pill pill-amber ltr-val", text: (snap.depth || "standard") + "/" + (snap.direction_scope || "both") }));
  meta.appendChild(h("span", { class: "pill pill-amber ltr-val", text: "Phase: " + (snap.phase || "idle") + " " + (snap.percent || 0) + "%" }));
  if (snap.elapsed_sec > 0) meta.appendChild(h("span", { class: "pill pill-info ltr-val", text: snap.elapsed_sec + "s" }));
  if (snap.path_mtu > 0) meta.appendChild(h("span", { class: "pill pill-emerald ltr-val", text: "MTU " + snap.path_mtu + " / MSS " + (snap.tcp_mss_clamp || 0) }));
  meta.appendChild(h("span", { class: "muted ltr-val", text: "UP=Dialer->Listener · DOWN=Listener->Dialer" }));

  renderCoordTable($("coord-rev-table"), snap.reverse_rows || []);
  renderCoordTable($("coord-dir-table"), snap.direct_rows || []);

  const win = $("coord-winner");
  clear(win);
  if (snap.done && snap.best && (snap.best.best_reverse || snap.best.best_direct)) {
    win.classList.remove("hidden");
    const br = snap.best.best_reverse;
    const bd = snap.best.best_direct;
    win.appendChild(h("div", { class: "card-head" }, h("h3", { class: "ltr-val", text: "BEST SETTINGS" })));
    if (br) win.appendChild(h("div", { class: "muted ltr-val", text: "Best Reverse: " + br.protocol + " · RTT " + Number(br.rtt_ms || 0).toFixed(1) + "ms · Score " + br.score }));
    if (bd) win.appendChild(h("div", { class: "muted ltr-val", text: "Best Direct: " + bd.protocol + " · RTT " + Number(bd.rtt_ms || 0).toFixed(1) + "ms · Score " + bd.score }));
    const pick = snap.best.recommended_direction === "direct" && bd ? bd : br || bd;
    const pickDir = pick === bd ? "direct" : "reverse";
    win.appendChild(h("div", { class: "btn-row", style: "margin-top:12px" },
      h("button", { class: "btn btn-amber", type: "button", text: t("create_winner"), onClick: function () {
        switchView("tunnels");
        openNewTunnelModal({ protocol: pick.protocol, direction: pickDir, preset: snap.best.recommended_preset || "balance", tcp_mss_clamp: snap.best.tcp_mss_clamp || 0 });
      }})
    ));
  } else {
    win.classList.add("hidden");
  }
}

function renderCoordTable(el, rows) {
  clear(el);
  if (!rows.length) {
    el.appendChild(h("p", { class: "muted", text: "Waiting for coordinator measurements…" }));
    return;
  }
  const bodyRows = rows.map(function (r) {
    return h("tr", null,
      h("td", { class: "ltr-val", text: r.protocol }),
      h("td", null, h("span", { class: pillClass(r.status), text: r.status || "PENDING" })),
      h("td", { class: "ltr-val", text: r.rtt_ms > 0 ? r.rtt_ms.toFixed(1) + " ms" : "—" }),
      h("td", { class: "ltr-val", text: r.jitter_ms > 0 ? r.jitter_ms.toFixed(1) + " ms" : "—" }),
      h("td", { class: "ltr-val", text: Number(r.loss_pct || 0).toFixed(1) + "%" }),
      h("td", { class: "ltr-val", text: r.up_mbps > 0 ? r.up_mbps.toFixed(1) : "—" }),
      h("td", { class: "ltr-val", text: r.down_mbps > 0 ? r.down_mbps.toFixed(1) : "—" }),
      h("td", { class: "ltr-val", text: String(r.score || 0) }),
      h("td", { class: "muted ltr-val", text: r.detail || "" })
    );
  });
  el.appendChild(h("table", null,
    h("thead", null, h("tr", null, ["Protocol", "Status", "RTT", "Jitter", "Loss", "Up", "Down", "Score", "Note"].map(function (lbl) { return h("th", { text: lbl }); }))),
    h("tbody", null, bodyRows)
  ));
}

function stopCoordPoll() {
  if (state.coordPoll) { clearInterval(state.coordPoll); state.coordPoll = null; }
}

function startCoordPoll() {
  if (state.coordPoll) return;
  state.coordPoll = setInterval(async function () {
    try {
      const s = await api("/api/v1/test/status");
      if (s && s.phase) {
        renderCoordSnapshot(s);
        if (s.done) stopCoordPoll();
      }
    } catch (_) {}
  }, 1000);
}

function connectCoordSSE() {
  api("/api/v1/test/status").then(function (s) {
    if (s && s.phase && s.phase !== "idle") renderCoordSnapshot(s);
  }).catch(function () {});
  if (state.sse) return;
  try {
    state.sse = new EventSource(apiURL("/api/v1/test/stream"), { withCredentials: true });
    state.sse.onmessage = function (ev) {
      stopCoordPoll();
      try {
        const s = JSON.parse(ev.data);
        renderCoordSnapshot(s);
        if (s.done && state.sse) { state.sse.close(); state.sse = null; }
      } catch (_) {}
    };
    state.sse.onerror = function () {
      if (state.sse) { state.sse.close(); state.sse = null; }
      if (!state.coordSnap || !state.coordSnap.done) startCoordPoll();
    };
  } catch (_) {
    startCoordPoll();
  }
}

async function renderSettings() {
  const box = $("settings-body");
  clear(box);
  if (state.subtab === "doctor") {
    box.appendChild(h("p", { class: "muted", text: "Loading diagnostics…" }));
    try {
      const rep = await api("/api/v1/doctor?mask=true");
      clear(box);
      const checks = (rep.checks || []).slice();
      const priority = { FAIL: 0, WARN: 1, INFO: 2, PASS: 3 };
      checks.sort(function (a, b) { return priority[a.status] - priority[b.status]; });
      box.appendChild(h("div", { class: "card-head" },
        h("h3", { class: "ltr-val", text: "Overall: " + (rep.overall_status || "UNKNOWN") }),
        h("button", { class: "btn btn-amber btn-sm", type: "button", text: t("copy_masked"), onClick: function () { copyText(JSON.stringify(rep, null, 2)); } })
      ));
      checks.forEach(function (c) {
        const hint = state.lang === "fa" && c.suggestion_fa ? c.suggestion_fa : c.suggestion;
        box.appendChild(h("div", { style: "display:flex;flex-wrap:wrap;gap:10px;padding:8px 0;border-bottom:1px solid var(--border);align-items:baseline" },
          h("span", { class: pillClass(c.status), text: c.status }),
          h("strong", { class: "ltr-val", text: c.name }),
          h("div", { style: "flex:1 1 240px;min-width:0;overflow-wrap:anywhere" },
            h("div", { class: "ltr-val", text: c.summary }),
            hint ? h("div", { class: "muted", dir: "auto", text: hint }) : null)
        ));
      });
    } catch (e) { clear(box); box.appendChild(h("div", { class: "form-err", text: e.message })); }
    return;
  }
  if (state.subtab === "proxy") {
    try {
      const st = await api("/api/v1/proxy/status");
      const kindSel = h("select", { class: "input ltr-val" }, h("option", { value: "socks5", text: "socks5" }), h("option", { value: "http", text: "http" }));
      const bindInp = h("input", { class: "input ltr-val", type: "text", value: st.bind || "127.0.0.1:1080" });
      box.appendChild(h("div", { class: "muted ltr-val", style: "margin-bottom:12px", text: "Enabled: " + Boolean(st.enabled) + " · Bind: " + (st.bind || "—") }));
      box.appendChild(h("div", { class: "split-grid" }, h("label", { class: "field" }, h("span", { text: "Kind" }), kindSel), h("label", { class: "field" }, h("span", { text: "Bind" }), bindInp)));
      box.appendChild(h("div", { class: "btn-row" },
        h("button", { class: "btn btn-amber", type: "button", text: t("enable"), onClick: async function () {
          try { await api("/api/v1/proxy", { method: "POST", body: { action: "enable", kind: kindSel.value, bind: bindInp.value.trim() } }); toast("Proxy enabled"); renderSettings(); } catch (e) { toast(e.message, "err"); }
        }}),
        h("button", { class: "btn btn-danger", type: "button", text: t("disable"), onClick: async function () {
          try { await api("/api/v1/proxy", { method: "POST", body: { action: "disable" } }); toast("Proxy disabled"); renderSettings(); } catch (e) { toast(e.message, "err"); }
        }})
      ));
    } catch (e) { box.appendChild(h("div", { class: "form-err", text: e.message })); }
    return;
  }
  if (state.subtab === "access") {
    try {
      const s = await api("/api/v1/settings");
      const p = s.panel || {};
      const c = s.config || {};
      box.appendChild(h("div", { class: "form-stack ltr-val" },
        h("div", { class: "muted", text: "Listen: " + (c.listen_addr || "—") + " · BasePath: " + (p.base_path || "/") }),
        h("div", { class: "muted", text: "Domain: " + (c.domain || "—") + " · TLS: " + (p.tls_mode || "off") }),
        h("div", { class: "muted", text: "2FA TOTP: " + Boolean(p.totp_enabled) + " · Passkeys: " + (p.passkeys_count || 0) })
      ));
    } catch (e) { box.appendChild(h("div", { class: "form-err", text: e.message })); }
    return;
  }
  let capRow = h("div", { class: "muted", text: "Checking CAP_NET_RAW…" });
  try {
    const cap = await api("/api/v1/system/capabilities");
    capRow = h("div", { class: "btn-row" },
      h("span", { class: pillClass(cap.enabled ? "ok" : "warn"), text: "CAP_NET_RAW: " + (cap.status || (cap.enabled ? "ENABLED" : "MISSING")) }),
      h("button", { class: "btn btn-amber btn-sm", type: "button", text: "Enable CAP_NET_RAW (1-Click)", onClick: async function () {
        try {
          await api("/api/v1/system/capabilities", { method: "POST", body: {} });
          toast("CAP_NET_RAW enabled");
          renderSettings();
        } catch (e) { toast(e.message, "err"); }
      }})
    );
  } catch (_) {}
  box.appendChild(h("div", { class: "form-stack" },
    capRow,
    h("div", { class: "code-box", text: "sudo bash scripts/tune-linux-tunnel.sh" }),
    h("div", { class: "code-box", text: "sudo rd backup create --out /root/node.rdbak" }),
    h("div", { class: "code-box", text: "sudo journalctl -u raah-daro -n 50 --no-pager" })
  ));
}
