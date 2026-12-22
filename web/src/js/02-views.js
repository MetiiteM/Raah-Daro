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
    const card = h("article", { class: "tunnel-card","aria-label":tn.name },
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
        stat(fa("تأخیر / نوسان","RTT / Jitter"),(tn.rtt > 0 ? tn.rtt.toFixed(1) : "—") + " / " + (tn.jitter > 0 ? tn.jitter.toFixed(1) : "—") + " ms"),
        stat(fa("افت / ارسال مجدد","Loss / Retx"),Number(tn.loss || 0).toFixed(1) + "% / " + Number(tn.retransmit_pct || 0).toFixed(1) + "%"),
        stat(fa("سرعت ↓/↑","Speed ↓/↑"),Number(tn.down || 0).toFixed(1) + " / " + Number(tn.up || 0).toFixed(1) + " Mbps"),
        stat(fa("مدت فعالیت","Uptime"),fmtUptime(tn.uptime_sec))
      ),
      tn.quota_gb > 0 ? h("div", null,
        h("div",{class:"muted"},quotaPct>=100?fa("سهمیه تمام شد","Limit reached"):fa("مصرف","Usage")," · ",
          h("bdi",{dir:"ltr",text:fmtBytes(tn.used_bytes)+" / "+tn.quota_gb+" GB ("+Math.floor(quotaPct)+"%)"})),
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
  const wp = field(fa("پروفایل انتقال","Wire profile"),wire);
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
    if (proto.value==="l3") Object.assign(data,{carry_udp:false,mode:"l3",tun_name:"rdtun0",tun_cidr:"10.200.0.1/30",peer_cidr:"10.200.0.2/30",mtu:1380});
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
    pair(field(fa("سهمیه (GB) · صفر یعنی نامحدود","Quota (GB) · 0 for unlimited"),quota),field(fa("TCP MSS · صفر یعنی خودکار","TCP MSS · 0 for auto"),mss))];
  const form = () => openModal(title+" · 1/2",body,[cancel(),review]);
  const review = action(t("review_changes"),async () => {
    for (const el of $("modal-body").querySelectorAll("input")) if (!el.reportValidity()) return;
    const data = {...read(),preset:preset.value.trim(),quota_gb:+quota.value,tcp_mss_clamp:+mss.value};
    if((tn||data).mode==="l3"&&(data.tcp_mss_clamp||data.preset!=="balance"))return toast(fa("برای L3 حالت balance و MSS صفر را انتخاب کنید.","L3 requires balance and zero MSS."),"err");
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
      Object.assign(labels,{wire_profile:"پروفایل انتقال",mode:"حالت",tun_name:"نام رابط",tun_cidr:"شبکهٔ رابط",peer_cidr:"شبکهٔ همتا"});
      const changes = Object.entries(data).filter(([k])=>k!=="revision").map(([k,v]) =>
        h("div",{class:"diff-row"},h("strong",{text:fa(labels[k]||k,k.replaceAll("_"," "))}),
          tn && h("bdi",{class:"muted",text:String(tn[k]??"—")+" →"}),
          h("bdi",{text:typeof v==="boolean"?v?fa("بله","Yes"):fa("خیر","No"):String(v)})));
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
  const ta = h("textarea", { class: "input ltr-val", rows: "4", placeholder: "rd://...",spellcheck:"false",autocomplete:"off",required:true });
  const resBox = h("div", { class: "hidden",role:"status" });
  const applyBtn = action(t("apply"), async () => {
    if (!ta.reportValidity()) return;
    try {
      const res = await api("/api/v1/tunnels/import", { method: "POST", body: { link: ta.value.trim(), role: "secondary" } });
      clear(resBox);
      resBox.className = "code-box";
      const hs = res.handshake || {};
      resBox.append(h("div", null,
        badge(hs.code || "IMPORTED"),
        "  " + (hs.detail || "")
      ));
      toast(fa("وارد شد · ","Imported ") + (res.profile?.name || ""));
      await loadAll();
    } catch (e) { toast(e.message, "err"); }
  });
  openModal(t("import_rd"), [field(fa("لینک راه‌اندازی","Setup link"),ta), resBox],
    [cancel(), applyBtn]);
}

async function openShareModal(name) {
  try {
    const data = await api(pathFor(name) + "/link");
    const cmd = "sudo rd addtunnel '" + data.link + "'";
    const nodes = [
      data.qr_data_uri ? h("img", { class: "qr-img", src: data.qr_data_uri, alt: fa("کد اتصال","Setup QR code") }) : null,
      h("div", { class: "code-box", text: data.link }),
      h("div", { class: "code-box", text: cmd })
    ];
    openModal(t("share_qr") + " — " + name, nodes, [
      action(t("copy")+" rd://",()=>copyText(data.link),"ghost",false),
      action(fa("کپی دستور","Copy command"),()=>copyText(cmd),"amber",false)
    ]);
  } catch (e) { toast(e.message, "err"); }
}

function confirmDelete(name) {
  openModal(t("del") + " — " + name, [h("p", { class: "muted", text: fa("این تونل از تنظیمات حذف شود؟ یک نسخهٔ پشتیبان ذخیره می‌شود.","Delete this tunnel from tunnels.yaml? A backup will be saved.") })], [
    cancel(),
    action(t("del"), async () => {
      try {
        await api(pathFor(name), { method: "DELETE" });
        closeModal();
        toast(fa("حذف شد · ","Deleted ") + name);
        await loadAll();
      } catch (e) { toast(e.message, "err"); }
    }, "danger")
  ]);
}

let stopTest=()=>{};
let testID=0;
async function showTest(){
  const id=++testID;
  stopTest();
  try{
    const mod=await import("./measurements.js");
    if(id===testID&&state.view==="test")stopTest=mod.connect({$,h,state,t,fa,api,apiURL,action,badge,clear,muted,copyText,toast,switchView,openNewTunnelModal,applyControlPermission});
  }catch(e){$("coord-meta").textContent=e.message;}
}

async function renderSettings() {
  document.querySelectorAll(".subtab").forEach(b=>{
    b.ariaSelected=String(b.classList.toggle("active",b.dataset.subtab===state.subtab));
  });
  const box = h("div");
  $("settings-body").replaceChildren(box);
  if (state.subtab === "doctor") {
    box.textContent="…";
    try {
      const {diagnostics}=await import("./diagnostics.js");
      await diagnostics({api,h,fa,t,action,badge,pair,switchView,renderSettings,toast},box);
    } catch(e) { box.textContent=e.message; }
    return;
  }
  if(state.subtab==="proxy"){
    try{await (await import("./proxy.js")).proxy({api,fa,h,field,pair,action,input,select,applyControlPermission,renderSettings,t},box);}
    catch(e){box.textContent=e.message;}
    return;
  }
  if (state.subtab === "access") {
    try { await securityPanel(box); }
    catch(e) { box.textContent=e.message; }
    return;
  }
  try {
    if(state.subtab==="alerts") await (await import("./alerts.js")).alerts({api,fa,h,field,pair,action},box);
    else await (await import("./system.js")).system({api,apiURL,h,fa,field,pair,fmtBytes,pillClass,action,toast,renderSettings},box);
  } catch(e) { box.textContent=e.message; }
}
