function placeholder(el) {
  if (state.tunnels.length) return false;
  const msg = state.ready ? t("no_tunnels") : state.loading ? "…" :
    state.lang === "fa" ? "دریافت تونل‌ها ناموفق بود" : "Unable to load tunnels";
  el.append(h("p", {class:"muted", text:msg, role:"status"}));
  if (!state.ready && !state.loading) el.append(h("button",{class:"btn btn-ghost",text:t("refresh"),onClick:loadAll}));
  return true;
}

function drawRoute(list,active) {
  const box = $("route");
  const current = list.find(x => x.name === state.focus) || active[0] || list[0];
  if (!current || !state.status?.daemon_running) return clear(box);
  const old = box.firstChild;
  const picker = old && old.matches(":focus") ? old : select(list.map(x=>x.name),current.name);
  picker.setAttribute("aria-label",t("nav_tunnels"));
  picker.onchange = () => {
    state.focus=picker.value;
    drawRoute(list,active);
    box.querySelector("select").focus();
  };
  const station = (name,label) => h("div",{class:"station"},
    h("div",{class:"muted",text:label}),
    h("bdi",{class:"ltr-val",title:name,text:name||"—"}));
  const path = h("div",{class:"path"},
    h("span",{class:pillClass(current.state),text:current.state||"—"}),
    h("small",{class:"ltr-val",text:[current.protocol,current.direction,current.rtt>0?current.rtt.toFixed(1)+" ms":""].join(" · ").replace(/ · $/,"")}));
  if (picker!==old) box.replaceChildren(picker);
  box.lastElementChild!==picker && box.lastElementChild.remove();
  box.append(h("div",{class:"route-line"},
    station(state.status.node_id||state.status.role,fa("این نود","Local")),
    path,station(current.peer_id||current.peer_ip,fa("همتا","Peer"))));
}


function renderDashboard(sample) {
  const grid = $("kpi-grid"), wrap = $("dash-tunnels-wrap");
  clear(grid);
  clear(wrap);
  const list = state.tunnels;
  const up = list.filter(x => /^(up|connected)$/i.test(x.state));
  drawRoute(list,up);
  const total = k => list.reduce((n,x) => n + (+x[k] || 0),0);
  const count = list.filter(x => x.rtt > 0).length;
  const rx = total("down"), tx = total("up");
  const valid = state.ready && state.status?.daemon_running;
  const card = (label,value) => grid.append(h("div",{class:"kpi-card"},
    h("div",{class:"kpi-label",text:label}),
    h("div",{class:"kpi-value ltr-val",text:valid ? value : "—"})));
  card(t("active_tunnels"), up.length + " / " + list.length);
  card("↓ Mbps",rx.toFixed(1));
  card("↑ Mbps",tx.toFixed(1));
  card(t("avg_rtt"),count ? (total("rtt")/count).toFixed(1)+" ms" : "—");
  const canvas = $("traffic");
  if (!valid || !list.length) traffic.length = 0;
  else if (sample) {
    traffic.push([rx,tx]);
    if (traffic.length > 60) traffic.shift();
  }
  canvas.hidden = traffic.length < 2;
  if (!canvas.hidden) {
    const ctx = canvas.getContext("2d");
    ctx.clearRect(0,0,960,100);
    const peak = Math.max(1,...traffic.flat());
    ["#56e7bf","#8babff"].forEach((color,i) => {
      ctx.beginPath();
      traffic.forEach((v,j) => ctx.lineTo(960*j/(traffic.length-1),97-94*v[i]/peak));
      ctx.lineWidth = 3;
      ctx.strokeStyle = color;
      ctx.stroke();
    });
  }
  if (placeholder(wrap)) return;
  const rows = state.tunnels.map((tn) => {
    return h("tr", null,
      h("td", { class: "ltr-val", text: tn.name }),
      h("td", null, h("span", { class: pillClass(tn.state), text: tn.state || "OFF" })),
      h("td", null, h("span", { class: "pill pill-cyan ltr-val", text: tn.direction })),
      h("td", { class: "ltr-val", text: tn.protocol || "tcp-tls" }),
      h("td", { class: "ltr-val", text: tn.rtt > 0 ? tn.rtt.toFixed(1) + " ms" : "—" })
    );
  });
  wrap.appendChild(h("table", null,
    h("thead", null, h("tr", null, (state.lang === "fa" ?
      ["نام","وضعیت","جهت","پروتکل","تأخیر"] :
      ["Name","State","Dir","Transport","RTT"]).map(text => h("th",{text})))),
    h("tbody", null, rows)
  ));
}

function renderTunnels() {
  const grid = $("tunnels-grid");
  clear(grid);
  if (placeholder(grid)) return;
  state.tunnels.forEach((tn) => {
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
        action(t("share_qr"),()=>openShareModal(tn.name),"amber btn-sm"),
        action(t("edit"),()=>openEditModal(tn),"ghost btn-sm"),
        action(t(tn.enabled?"disable":"enable"),()=>toggleTunnel(tn),"ghost btn-sm"),
        action(t("del"),()=>confirmDelete(tn.name),"danger btn-sm")
      )
    );
    grid.appendChild(card);
  });
}

const tunnelsURL = "/api/v1/tunnels";
const pathFor = name => tunnelsURL + "/" + encodeURIComponent(name);
const fa = (a,b) => state.lang === "fa" ? a : b;
const field = (text, el) => h("label",{class:"field"},h("span",{text}),el);
const pair = (...items) => h("div",{class:"split-grid"},items);
const input = (value,type="text",attrs={}) => h("input",{class:"input ltr-val",type,value,required:true,...attrs});
function select(items, value) {
  const el = h("select",{class:"input ltr-val"},items.map(v => h("option",{text:v})));
  if (items.includes(value)) el.value=value;
  return el;
}
function action(text,onClick,color="amber",control=true) {
  return h("button",{class:"btn btn-"+color,type:"button",text,onClick,"data-control":control});
}
const cancel = () => action(t("cancel"),closeModal,"ghost",false);

function openNewTunnelModal(pf={}) {
  const name = input(pf.name || (state.tunnels.length ? "" : "iran-main"));
  const dir = select(["reverse","direct"],pf.direction);
  const proto = select(TRANSPORTS,pf.protocol);
  const wire = select(["fake-tcp","udp"]);
  const wp = field("Wire Profile",wire);
  const host = input("0.0.0.0");
  const port = input(0,"number",{min:1,max:65535});
  proto.onchange = () => {
    port.value=defaultPort(proto.value);
    wp.hidden=proto.value!=="asymmetric-quic";
  };
  proto.onchange();
  const preset = select(["balance","turbo","aggressive","throughput"],pf.preset);
  editor(null,pf,preset,[
    pair(field(fa("نام تونل","Name"),name),field(fa("جهت","Direction"),dir)),
    field(fa("پروتکل","Transport"),proto),wp,
    pair(field(fa("میزبان","Host"),host),field(fa("پورت","Port"),port))
  ], () => {
    const data = {name:name.value.trim(),direction:dir.value,
      endpoint:buildEndpoint(proto.value,host.value.trim(),+port.value),carry_udp:true,enabled:true};
    if (!wp.hidden) data.wire_profile=wire.value;
    if (proto.value==="l3") Object.assign(data,{mode:"l3",tun_name:"rdtun0",tun_cidr:"10.200.0.1/30",peer_cidr:"10.200.0.2/30",mtu:1380});
    return data;
  });
}

function openEditModal(tn) {
  const endpoint = input(tn.endpoint);
  editor(tn,tn,input(tn.preset || "balance"),[field(fa("نشانی","Endpoint"),endpoint)],()=>({endpoint:endpoint.value.trim()}));
}

function editor(tn,initial,preset,fields,read) {
  const revision = state.revision;
  const quota = input(initial.quota_gb || 0,"number",{min:0,step:"any"});
  const mss = input(initial.tcp_mss_clamp || 0,"number",{min:0});
  const title = tn ? t("edit")+" · "+tn.name : t("new_tunnel");
  const body = [...fields,field(fa("پیش‌تنظیم","Preset"),preset),
    pair(field(fa("سهمیه","Quota")+" GB (0=∞)",quota),field("TCP MSS (0=auto)",mss))];
  const form = () => openModal(title+" · 1/2",body,[cancel(),review]);
  const review = action(t("review_changes"),async () => {
    for (const el of $("modal-body").querySelectorAll("input")) if (!el.reportValidity()) return;
    const data = {...read(),preset:preset.value.trim(),quota_gb:+quota.value,tcp_mss_clamp:+mss.value};
    if (tn) {
      for (const k in data) if (data[k]===tn[k] || (k==="preset" && !tn.preset && data[k]==="balance") ||
        (k==="tcp_mss_clamp" && !tn[k] && !data[k])) delete data[k];
      if (!Object.keys(data).length) return toast(fa("تغییری ثبت نشده","No changes"));
      data.revision=revision;
    }
    const url = tn ? pathFor(tn.name) : tunnelsURL;
    const opts = {method:tn?"PATCH":"POST",body:data};
    review.disabled=true;
    try {
      const dry = await api(url+"?dry_run=true",opts);
      if (!review.isConnected || $("modal-backdrop").classList.contains("hidden") || !dry?.dry_run) return;
      const labels = {name:"نام",direction:"جهت",endpoint:"نشانی",carry_udp:"انتقال UDP",enabled:"فعال",preset:"پیش‌تنظیم",quota_gb:"سهمیه (GB)",tcp_mss_clamp:"TCP MSS"};
      const changes = Object.entries(data).filter(([k])=>k!=="revision").map(([k,v]) =>
        h("div",{class:"diff-row"},h("strong",{text:fa(labels[k]||k,k)}),
          tn && h("bdi",{class:"muted",text:String(tn[k]??"—")+" →"}),
          h("bdi",{class:"ltr-val",text:String(v)})));
      const save = action(t("apply"),async () => {
        save.disabled=true;
        try {
          await api(url,opts);
          if (save.isConnected) closeModal();
          await loadAll();
        } catch(e) { toast(e.message,"err"); applyControlPermission(save); }
      });
      openModal(t("review_changes")+" · 2/2",changes,[action(fa("بازگشت","Back"),form,"ghost",false),save]);
    } catch(e) { toast(e.message,"err"); }
    finally { applyControlPermission(review); }
  });
  form();
}

async function toggleTunnel(tn) {
  try {
    await api(pathFor(tn.name),{method:"PATCH",body:{revision:state.revision,enabled:!tn.enabled}});
    await loadAll();
  } catch(e) { toast(e.message,"err"); }
}


function openImportModal() {
  const ta = h("textarea", { class: "input ltr-val", rows: "4", placeholder: "rd://..." });
  const resBox = h("div", { class: "hidden" });
  const applyBtn = h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("apply"), onClick: async () => {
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
    [cancel(), applyBtn]);
}

async function openShareModal(name) {
  try {
    const data = await api(pathFor(name) + "/link");
    const cmd = "sudo rd addtunnel '" + data.link + "'";
    const nodes = [
      data.qr_data_uri ? h("img", { class: "qr-img", src: data.qr_data_uri, alt: "QR code" }) : null,
      h("div", { class: "code-box", text: data.link }),
      h("div", { class: "code-box", text: cmd })
    ];
    openModal(t("share_qr") + " — " + name, nodes, [
      h("button", { class: "btn btn-ghost", type: "button", text: "Copy rd://", onClick: () => { copyText(data.link); } }),
      h("button", { class: "btn btn-amber", type: "button", text: "Copy CLI", onClick: () => { copyText(cmd); } })
    ]);
  } catch (e) { toast(e.message, "err"); }
}

function confirmDelete(name) {
  openModal(t("del") + " — " + name, [h("p", { class: "muted", text: "Atomically remove tunnel from tunnels.yaml (.bak saved)?" })], [
    cancel(),
    h("button", { "data-control": true, class: "btn btn-danger", type: "button", text: t("del"), onClick: async () => {
      try {
        await api(pathFor(name), { method: "DELETE" });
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
    codeBox.appendChild(h("button", { class: "btn btn-ghost btn-sm", type: "button", style: "margin-top:8px", text: t("copy"), onClick: () => { copyText(snap.join_command); } }));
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
      h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("create_winner"), onClick: () => {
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
  const bodyRows = rows.map((r) => {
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
    h("thead", null, h("tr", null, ["Protocol", "Status", "RTT", "Jitter", "Loss", "Up", "Down", "Score", "Note"].map((lbl) => { return h("th", { text: lbl }); }))),
    h("tbody", null, bodyRows)
  ));
}

function stopCoordPoll() {
  if (state.coordPoll) { clearInterval(state.coordPoll); state.coordPoll = null; }
}

function startCoordPoll() {
  if (state.coordPoll) return;
  state.coordPoll = setInterval(async () => {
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
  api("/api/v1/test/status").then((s) => {
    if (s && s.phase && s.phase !== "idle") renderCoordSnapshot(s);
  }).catch(() => {});
  if (state.sse) return;
  try {
    state.sse = new EventSource(apiURL("/api/v1/test/stream"), { withCredentials: true });
    state.sse.onmessage = (ev) => {
      stopCoordPoll();
      try {
        const s = JSON.parse(ev.data);
        renderCoordSnapshot(s);
        if (s.done && state.sse) { state.sse.close(); state.sse = null; }
      } catch (_) {}
    };
    state.sse.onerror = () => {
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
        h("button", { class: "btn btn-amber btn-sm", type: "button", text: t("copy_masked"), onClick: () => { copyText(JSON.stringify(rep, null, 2)); } })
      ));
      checks.forEach((c) => {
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
      const kindSel = h("select", { "data-control": true, class: "input ltr-val" }, h("option", { value: "socks5", text: "socks5" }), h("option", { value: "http", text: "http" }));
      const bindInp = h("input", { "data-control": true, class: "input ltr-val", type: "text", value: st.bind || "127.0.0.1:1080" });
      box.appendChild(h("div", { class: "muted ltr-val", style: "margin-bottom:12px", text: "Enabled: " + Boolean(st.enabled) + " · Bind: " + (st.bind || "—") }));
      box.appendChild(h("div", { class: "split-grid" }, h("label", { class: "field" }, h("span", { text: "Kind" }), kindSel), h("label", { class: "field" }, h("span", { text: "Bind" }), bindInp)));
      box.appendChild(h("div", { class: "btn-row" },
        h("button", { "data-control": true, class: "btn btn-amber", type: "button", text: t("enable"), onClick: async () => {
          try { await api("/api/v1/proxy", { method: "POST", body: { action: "enable", kind: kindSel.value, bind: bindInp.value.trim() } }); toast("Proxy enabled"); renderSettings(); } catch (e) { toast(e.message, "err"); }
        }}),
        h("button", { "data-control": true, class: "btn btn-danger", type: "button", text: t("disable"), onClick: async () => {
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
      h("button", { "data-control": true, class: "btn btn-amber btn-sm", type: "button", text: "Enable CAP_NET_RAW (1-Click)", onClick: async () => {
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
