const badge = text => h("span",{class:pillClass(text),text});
const muted = text => h("div",{class:"muted ltr-val",text});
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
    badge(current.state||"—"),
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
      h("td", null, badge(tn.state || "OFF")),
      h("td", null, h("span", { class: "pill pill-cyan ltr-val", text: tn.direction })),
      h("td", { class: "ltr-val", text: tn.protocol || "tcp-tls" }),
      h("td", { class: "ltr-val", text: tn.rtt > 0 ? tn.rtt.toFixed(1) + " ms" : "—" })
    );
  });
  wrap.append(h("table", null,
    h("thead", null, h("tr", null, (state.lang === "fa" ?
      ["نام","وضعیت","جهت","پروتکل","تأخیر"] :
      ["Name","State","Dir","Transport","RTT"]).map(text => h("th",{text})))),
    h("tbody", null, rows)
  ));
}

function renderTunnels() {
  const stat=(title,text)=>h("div",{class:"tc-stat"},h("span",null,title),h("strong",{class:"ltr-val",text}));
  const grid = $("tunnels-grid");
  clear(grid);
  if (placeholder(grid)) return;
  state.tunnels.forEach((tn) => {
    const quotaPct = tn.quota_gb > 0 ? Math.min(100, (Number(tn.used_bytes || 0) / (tn.quota_gb * 1e9)) * 100) : 0;
    const fillCls = "quota-fill" + (quotaPct >= 90 ? " crit" : quotaPct >= 70 ? " warn" : "");
    const card = h("article", { class: "tunnel-card" },
      h("div", { class: "tc-head" },
        h("div", { class: "tc-name ltr-val", text: tn.name }),
        badge(tn.state || "OFF")
      ),
      h("div", { class: "tc-badges" },
        h("span", { class: "pill pill-cyan ltr-val", text: tn.direction }),
        h("span", { class: "pill pill-amber ltr-val", text: tn.protocol || "tcp-tls" }),
        tn.mode === "l3" ? h("span", { class: "pill pill-info ltr-val", text: "L3 TUN" }) : null
      ),
      muted(tn.endpoint + (tn.peer_ip ? "  ⇄  " + tn.peer_ip : "")),
      h("div", { class: "tc-stats" },
        stat("RTT / Jitter",(tn.rtt > 0 ? tn.rtt.toFixed(1) : "—") + " / " + (tn.jitter > 0 ? tn.jitter.toFixed(1) : "—") + " ms"),
        stat("Loss / Retx",Number(tn.loss || 0).toFixed(1) + "% / " + Number(tn.retransmit_pct || 0).toFixed(1) + "%"),
        stat("Speed ↓/↑",Number(tn.down || 0).toFixed(1) + " / " + Number(tn.up || 0).toFixed(1) + " Mbps"),
        stat("Uptime",fmtUptime(tn.uptime_sec))
      ),
      tn.quota_gb > 0 ? h("div", null,
        muted("Quota: " + fmtBytes(tn.used_bytes) + " / " + tn.quota_gb + " GB (" + quotaPct.toFixed(0) + "%)"),
        h("div", { class: "quota-bar" }, h("div", { class: fillCls, style: "width:" + quotaPct.toFixed(1) + "%" }))
      ) : null,
      h("div", { class: "tc-actions" },
        action(t("share_qr"),()=>openShareModal(tn.name),"amber btn-sm"),
        action(t("edit"),()=>openEditModal(tn),"ghost btn-sm"),
        action(t(tn.enabled?"disable":"enable"),()=>toggleTunnel(tn),"ghost btn-sm"),
        action(t("del"),()=>confirmDelete(tn.name),"danger btn-sm")
      )
    );
    grid.append(card);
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
  const applyBtn = action(t("apply"), async () => {
    try {
      const res = await api("/api/v1/tunnels/import", { method: "POST", body: { link: ta.value.trim(), role: "secondary" } });
      clear(resBox);
      resBox.className = "code-box";
      const hs = res.handshake || {};
      resBox.append(h("div", null,
        badge(hs.code || "IMPORTED"),
        "  " + (hs.detail || "")
      ));
      toast("Imported " + ((res.profile && res.profile.name) || ""));
      await loadAll();
    } catch (e) { toast(e.message, "err"); }
  });
  openModal(t("import_rd"), [field("rd:// Setup Link",ta), resBox],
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
      action("Copy rd://",()=>copyText(data.link),"ghost",false),
      action("Copy CLI",()=>copyText(cmd),"amber",false)
    ]);
  } catch (e) { toast(e.message, "err"); }
}

function confirmDelete(name) {
  openModal(t("del") + " — " + name, [h("p", { class: "muted", text: "Atomically remove tunnel from tunnels.yaml (.bak saved)?" })], [
    cancel(),
    action(t("del"), async () => {
      try {
        await api(pathFor(name), { method: "DELETE" });
        closeModal();
        toast("Deleted " + name);
        await loadAll();
      } catch (e) { toast(e.message, "err"); }
    }, "danger")
  ]);
}

function renderCoordSnapshot(snap) {
  state.coordSnap = snap;
  if (!snap) return;
  const codeBox = $("coord-code-box");
  if (snap.join_command) {
    clear(codeBox);
    codeBox.classList.remove("hidden");
    codeBox.append(h("div", { text: snap.join_command }));
    codeBox.append(action(t("copy"),()=>copyText(snap.join_command),"ghost btn-sm",false));
  }
  const meta = $("coord-meta");
  clear(meta);
  if (snap.host) meta.append(h("span", { class: "pill pill-cyan ltr-val", text: snap.host + " <-> " + (snap.peer_addr || "waiting") }));
  meta.append(h("span", { class: "pill pill-amber ltr-val", text: (snap.depth || "standard") + "/" + (snap.direction_scope || "both") }));
  meta.append(h("span", { class: "pill pill-amber ltr-val", text: "Phase: " + (snap.phase || "idle") + " " + (snap.percent || 0) + "%" }));
  if (snap.elapsed_sec > 0) meta.append(h("span", { class: "pill pill-info ltr-val", text: snap.elapsed_sec + "s" }));
  if (snap.path_mtu > 0) meta.append(h("span", { class: "pill pill-emerald ltr-val", text: "MTU " + snap.path_mtu + " / MSS " + (snap.tcp_mss_clamp || 0) }));
  meta.append(h("span", { class: "muted ltr-val", text: "UP=Dialer->Listener · DOWN=Listener->Dialer" }));

  renderCoordTable($("coord-rev-table"), snap.reverse_rows || []);
  renderCoordTable($("coord-dir-table"), snap.direct_rows || []);

  const win = $("coord-winner");
  clear(win);
  if (snap.done && snap.best && (snap.best.best_reverse || snap.best.best_direct)) {
    win.classList.remove("hidden");
    const br = snap.best.best_reverse;
    const bd = snap.best.best_direct;
    win.append(h("div", { class: "card-head" }, h("h3", { class: "ltr-val", text: "BEST SETTINGS" })));
    if (br) win.append(muted("Best Reverse: " + br.protocol + " · RTT " + Number(br.rtt_ms || 0).toFixed(1) + "ms · Score " + br.score));
    if (bd) win.append(muted("Best Direct: " + bd.protocol + " · RTT " + Number(bd.rtt_ms || 0).toFixed(1) + "ms · Score " + bd.score));
    const pick = snap.best.recommended_direction === "direct" && bd ? bd : br || bd;
    const pickDir = pick === bd ? "direct" : "reverse";
    win.append(h("div", { class: "btn-row", style: "margin-top:12px" },
      action(t("create_winner"), () => {
        switchView("tunnels");
        openNewTunnelModal({ protocol: pick.protocol, direction: pickDir, preset: snap.best.recommended_preset || "balance", tcp_mss_clamp: snap.best.tcp_mss_clamp || 0 });
      })
    ));
  } else {
    win.classList.add("hidden");
  }
}

function renderCoordTable(el, rows) {
  clear(el);
  if (!rows.length) {
    el.append(h("p", { class: "muted", text: "Waiting for coordinator measurements…" }));
    return;
  }
  const metric = (n,unit="") => n>0?n.toFixed(1)+unit:"—";
  const cell = text => h("td",{class:"ltr-val",text});
  const bodyRows = rows.map(r => h("tr",null,
    cell(r.protocol),h("td",null,badge(r.status||"PENDING")),
    cell(metric(r.rtt_ms," ms")),cell(metric(r.jitter_ms," ms")),cell(Number(r.loss_pct||0).toFixed(1)+"%"),
    cell(metric(r.up_mbps)),cell(metric(r.down_mbps)),cell(String(r.score||0)),cell(r.detail||"")));
  el.append(h("table", null,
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
  const box = h("div");
  $("settings-body").replaceChildren(box);
  if (state.subtab === "doctor") {
    box.textContent="…";
    try {
      const rep=await api("/api/v1/doctor?mask=true");
      const checks=rep.checks || [];
      const rank=c=>["FAIL","WARN","INFO","PASS"].indexOf(c.status);
      checks.sort((a,b)=>rank(a)-rank(b));
      box.replaceChildren(h("div",{class:"view-toolbar"},
        h("strong",{text:rep.overall_status||"—"}),
        action(t("nav_monitor"),()=>switchView("monitor"),"ghost",false),
        action(t("copy_masked"),()=>copyText(JSON.stringify(rep,null,2)),"amber",false)));
      for(const c of checks) {
        const hint=fa(c.suggestion_fa,c.suggestion)||c.suggestion;
        box.append(h("div",{class:"diff-row"},badge(c.status),h("strong",{text:c.name}),
          h("div",{dir:"auto",text:c.summary}),hint && h("small",{class:"muted",dir:"auto",text:hint})));
      }
    } catch(e) { box.textContent=e.message; }
    return;
  }
  if (state.subtab === "proxy") {
    try {
      const st = await api("/api/v1/proxy/status");
      const kind = select(["socks5","http"],st.kind);
      const bind = input(st.bind || "127.0.0.1:1080");
      for (const el of [kind,bind]) {
        el.dataset.control="";
        applyControlPermission(el);
      }
      const toggle = (op,color) => action(t(op),async () => {
        try {
          const body = op==="enable"?{action:op,kind:kind.value,bind:bind.value.trim()}:{action:op};
          await api("/api/v1/proxy",{method:"POST",body});
          if(box.isConnected) renderSettings();
        } catch(e) { toast(e.message,"err"); }
      },color);
      box.append(muted("Enabled: "+Boolean(st.enabled)+" · "+(st.bind||"—")),
        pair(field("Kind",kind),field("Bind",bind)),
        h("div",{class:"btn-row"},toggle("enable"),toggle("disable","danger")));
    } catch(e) { box.textContent=e.message; }
    return;
  }
  if (state.subtab === "access") {
    try {
      const s = await api("/api/v1/settings");
      const p = s.panel || {};
      const c = s.config || {};
      box.append(h("div", { class: "form-stack ltr-val" },
        h("div", { class: "muted", text: "Listen: " + (c.listen_addr || "—") + " · BasePath: " + (p.base_path || "/") }),
        h("div", { class: "muted", text: "Domain: " + (c.domain || "—") + " · TLS: " + (p.tls_mode || "off") }),
        h("div", { class: "muted", text: "2FA TOTP: " + Boolean(p.totp_enabled) + " · Passkeys: " + (p.passkeys_count || 0) })
      ));
    } catch (e) { box.append(h("div", { class: "form-err", text: e.message })); }
    return;
  }
  let capRow = h("div", { class: "muted", text: "Checking CAP_NET_RAW…" });
  try {
    const cap = await api("/api/v1/system/capabilities");
    capRow = h("div", { class: "btn-row" },
      h("span", { class: pillClass(cap.enabled ? "ok" : "warn"), text: "CAP_NET_RAW: " + (cap.status || (cap.enabled ? "ENABLED" : "MISSING")) }),
      action("Enable CAP_NET_RAW (1-Click)", async () => {
        try {
          await api("/api/v1/system/capabilities", { method: "POST", body: {} });
          toast("CAP_NET_RAW enabled");
          renderSettings();
        } catch (e) { toast(e.message, "err"); }
      }, "amber btn-sm")
    );
  } catch (_) {}
  box.append(h("div", { class: "form-stack" },
    capRow,
    h("div", { class: "code-box", text: "sudo bash scripts/tune-linux-tunnel.sh" }),
    h("div", { class: "code-box", text: "sudo rd backup create --out /root/node.rdbak" }),
    h("div", { class: "code-box", text: "sudo journalctl -u raah-daro -n 50 --no-pager" })
  ));
}
