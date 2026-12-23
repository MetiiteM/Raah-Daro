// Compare within one dial direction. Never treat absent speeds as measurements.
export function highlights(rows) {
  const ok = rows.filter(r => r.status==="OK" && r.protocol);
  const positive = x => Number.isFinite(x) && x>0;
  const nonnegative = x => Number.isFinite(x) && x>=0;
  const speeds = key => ok.filter(r=>positive(r[key])).sort((a,b)=>b[key]-a[key])[0];
  const timing = ok.filter(r=>positive(r.rtt_ms) && nonnegative(r.jitter_ms) && nonnegative(r.loss_pct));
  return {
    down:speeds("down_mbps"),
    up:speeds("up_mbps"),
    interactive:timing.filter(r=>r.loss_pct===0).sort((a,b)=>a.rtt_ms+a.jitter_ms-b.rtt_ms-b.jitter_ms)[0],
    steady:timing.sort((a,b)=>a.loss_pct-b.loss_pct || a.jitter_ms-b.jitter_ms || a.rtt_ms-b.rtt_ms)[0]
  };
}

const terminal=["OK","UNSTABLE","DOWN","SKIPPED"];
export function duration(seconds){
  if(!Number.isFinite(seconds)||seconds<0)return "—";
  return [Math.floor(seconds/60),Math.floor(seconds%60)].map(n=>String(n).padStart(2,"0")).join(":");
}

// The wire format provides stage transitions, never a percentage per protocol.
// Start clocks only for stages actually observed in this tab.
export function measurementBoard(snap,seen=new Map()){
  const elapsed=Number.isFinite(snap.elapsed_sec)&&snap.elapsed_sec>=0?snap.elapsed_sec:null;
  const stopped=snap.done||["error","done","cancelled"].includes(snap.phase);
  const groups=[];
  for(const dir of ["reverse","direct"]){
    const source=snap[dir+"_rows"];
    if(!Array.isArray(source)||!source.length)continue;
    const rows=source.map(r=>{
      const key=dir+"/"+r.protocol;
      const stage=stopped&&r.status==="TESTING"?"STOPPED":r.status||"QUEUED";
      if(stage==="TESTING"&&elapsed!=null&&!seen.has(key))seen.set(key,{start:elapsed});
      const record=seen.get(key);
      if(record&&stage!=="TESTING"&&elapsed!=null)record.end??=elapsed;
      return {protocol:r.protocol,stage,seconds:record&&elapsed!=null?Math.max(0,(record.end??elapsed)-record.start):null};
    });
    groups.push({dir,rows,finished:rows.filter(r=>terminal.includes(r.stage)).length});
  }
  const percent=Number.isFinite(snap.percent)?Math.min(100,Math.max(0,Math.round(snap.percent))):null;
  return {groups,percent,elapsed,running:!stopped&&["direct","reverse"].includes(snap.phase)};
}

export function connect({$,h,state,t,fa,api,apiURL,action,badge,clear,muted,copyText,toast,switchView,openNewTunnelModal,applyControlPermission}){
const seen=new Map();
let clock,runID;
function progress(snap,meta,phaseLabel){
  clearInterval(clock);
  const id=snap.started_at||snap.host;
  if(runID!==id||["waiting_peer","idle"].includes(snap.phase))seen.clear();
  runID=id;
  const {groups,percent,elapsed,running}=measurementBoard(snap,seen);
  const clocks=[];
  const timing=(n,live)=>{
    const el=h("bdi",{dir:"ltr",class:"mb-time",text:duration(n)});
    if(live&&n!=null)clocks.push([el,n]);
    return el;
  };
  const stages={QUEUED:["صف","Queued"],PENDING:["انتظار","Pending"],TESTING:["سنجش","Testing"],
    OK:["موفق","Passed"],DOWN:["قطع","Down"],UNSTABLE:["ناپایدار","Unstable"],SKIPPED:["رد شده","Skipped"],STOPPED:["متوقف","Stopped"]};
  const lanes=groups.map(({dir,rows,finished})=>{
    const title=dir==="reverse"?fa("معکوس","Reverse"):fa("مستقیم","Direct");
    return h("section",{class:"mb-lane"},h("div",{class:"mb-head"},h("strong",{text:title}),
      h("span",{class:"muted"},fa("پایان‌یافته ","Finished "),h("bdi",{dir:"ltr",text:finished+" / "+rows.length}))),
      rows.map(({protocol,stage,seconds})=>{
        const kind=Object.hasOwn(stages,stage)?stage:"PENDING";
        return h("div",{class:"mb-track","data-stage":kind},
          h("bdi",{dir:"ltr",text:protocol}),h("span",{class:"mb-rail","aria-hidden":"true"}),
          h("span",{class:"mb-state",text:fa(...stages[kind])}),timing(seconds,running&&stage==="TESTING"));
      }));
  });
  const context=[snap.depth&&fa(({quick:"سریع",standard:"استاندارد",deep:"عمیق"})[snap.depth]||snap.depth,snap.depth),
    snap.direction_scope&&fa(({both:"هر دو",direct:"مستقیم",reverse:"معکوس"})[snap.direction_scope],snap.direction_scope)].filter(Boolean).join(" · ");
  const summary=h("div",{class:"mb-summary"},
    h("div",{class:"mb-dial",role:"progressbar","aria-label":fa("پیشرفت کل","Overall progress"),"aria-valuenow":percent,
      style:"--mb-value:"+(percent||0)+"%"},h("bdi",{dir:"ltr",text:percent==null?"—":percent+"%"})),
    h("div",{class:"mb-info"},h("strong",{text:phaseLabel}),h("small",{class:"muted",text:context}),
      h("div",{},fa("زمان سپری‌شده ","Elapsed "),timing(snap.phase==="waiting_peer"?null:elapsed,running))));
  meta.append(h("div",{class:"mb-board"},summary,...lanes));
  if(clocks.length){
    const since=Date.now();
    clock=setInterval(()=>{
      const delta=Math.floor((Date.now()-since)/1000);
      for(const [el,n] of clocks)el.textContent=duration(n+delta);
    },1000);
  }
}
function renderCoordSnapshot(snap) {
  state.coordSnap = snap;
  if (!snap) return;
  const codeBox = $("coord-code-box");
  clear(codeBox);
  codeBox.classList.add("hidden");
  if (snap.phase==="waiting_peer"&&!snap.done&&!snap.peer_connected&&snap.join_command) {

    codeBox.classList.remove("hidden");
    codeBox.append(h("div", { text: snap.join_command }));
    codeBox.append(action(t("copy"),()=>copyText(snap.join_command),"ghost btn-sm",false));
  }
  const meta = $("coord-meta");
  clear(meta);
  const phases={idle:"آماده",waiting_peer:"منتظر همتا",direct:"مستقیم",reverse:"معکوس",cancelled:"لغو شد",done:"تمام شد",error:"خطا"};
  if(snap.host) meta.append(h("bdi",{dir:"ltr",text:snap.host+" ↔ "+(snap.peer_addr||"…")}));
  const phase=snap.phase||"idle";
  meta.classList.remove("measuring");
  if(!snap.done && (phase==="direct"||phase==="reverse"))meta.classList.add("measuring");
  const label=fa(phases[phase]||phase,phase.replaceAll("_"," "));
  if(phase!=="idle")progress(snap,meta,label);
  else{
    seen.clear();
    clearInterval(clock);
    meta.append(h("span",{class:"pill pill-info",text:label}));
  }
  if(snap.error) meta.append(h("div",{role:"alert",class:"form-err",dir:"auto",text:snap.error}));
  if (snap.path_mtu > 0) meta.append(h("span", { class: "pill pill-emerald ltr-val", text: "MTU " + snap.path_mtu + " / MSS " + (snap.tcp_mss_clamp || 0) }));
  meta.append(h("span", { class: "muted", text: fa("↑ ارسال از آغازگر · ↓ دریافت در آغازگر","↑ From dialer · ↓ To dialer") }));

  renderCoordTable($("coord-rev-table"), snap.reverse_rows || []);
  renderCoordTable($("coord-dir-table"), snap.direct_rows || []);

  const win = $("coord-winner");
  clear(win);
  if (snap.done && snap.best && (snap.best.best_reverse || snap.best.best_direct)) {
    win.classList.remove("hidden");
    const br = snap.best.best_reverse;
    const bd = snap.best.best_direct;
    win.append(h("div", { class: "card-head" }, h("h3", { text:fa("بهترین نتایج","Best results") })));
    for(const [r,label] of [[br,fa("معکوس","Reverse")],[bd,fa("مستقیم","Direct")]]){
      if(r)win.append(h("div",{class:"btn-row"},label,h("bdi",{text:r.protocol+" · RTT "+Number(r.rtt_ms||0).toFixed(1)+" ms"}),fa("امتیاز ","Score ")+r.score));
    }
    if(snap.phase==="done" && !snap.error){
      for(const [dir,rows] of [["reverse",snap.reverse_rows],["direct",snap.direct_rows]]){
        if(!rows?.length) continue;
        const best=highlights(rows);
        const group=h("div",{class:"picks"});
        for(const [key,title] of [["down",fa("دریافت","Download")],["up",fa("ارسال","Upload")],
          ["interactive",fa("بازی","Gaming")],["steady",fa("پایداری","Stability")]]){
          const r=best[key];
          if(!r) continue;
          const value=key==="steady"?r.loss_pct.toFixed(1)+"% · "+r.jitter_ms.toFixed(1)+" ms":
            key==="interactive"?r.rtt_ms.toFixed(1)+" + "+r.jitter_ms.toFixed(1)+" ms":
            r[key+"_mbps"].toFixed(1)+" Mbps";
          const btn=action("",()=>{
            switchView("tunnels");
            openNewTunnelModal({protocol:r.protocol,direction:dir});
          },"ghost");
          btn.append(h("span",{text:title}),h("bdi",{text:r.protocol}),h("small",{class:"ltr-val",text:value}));
          group.append(btn);
        }
        if(group.childElementCount)win.append(
          h("h4",{text:dir==="direct"?fa("مستقیم · از دید ایران","Direct · Iran perspective"):fa("معکوس · از دید خارج","Reverse · Remote perspective")}),
          group,h("p",{class:"muted",text:fa("بازی بر اساس تأخیر + نوسان با افت صفر است. پایداری با افت، سپس نوسان سنجیده می‌شود. با انتخاب هر مورد فرم ساخت باز می‌شود.","Gaming uses RTT + jitter with zero loss. Stability favors low loss, then low jitter. Select a result to configure a tunnel.")}));
      }
    }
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
    el.append(h("p", { class: "muted", text: fa("هنوز نتیجه‌ای ثبت نشده است.","No measurements yet.") }));
    return;
  }
  const labels=fa(["پروتکل","وضعیت","تأخیر","نوسان","افت","ارسال","دریافت","امتیاز","توضیح"],
    ["Protocol","Status","RTT","Jitter","Loss","Up","Down","Score","Note"]);
  const metric=(n,unit)=>n>0?n.toFixed(1)+unit:"—";
  const body=rows.map(r=>{
    const measured=r.rtt_ms>0||r.up_mbps>0||r.down_mbps>0;
    const values=[r.protocol,badge(r.status||"PENDING"),metric(r.rtt_ms," ms"),metric(r.jitter_ms," ms"),
      measured||r.loss_pct>0?Number(r.loss_pct||0).toFixed(1)+"%":"—",metric(r.up_mbps," Mbps"),
      metric(r.down_mbps," Mbps"),measured||r.score?String(r.score||0):"—",r.detail||""];
    return h("tr",null,values.map((v,i)=>h("td",{"data-label":labels[i]},v? h("bdi",{dir:"auto"},v):null)));
  });
  el.append(h("table",null,h("thead",null,h("tr",null,labels.map(text=>h("th",{text})))),h("tbody",null,body)));
}

  const buttons=["start","join","stop"].map(k=>$("btn-coord-"+k));
  const host=$("coord-host-ip"),code=$("coord-join-code");
  const labels=[["سریع","استاندارد","عمیق"],["هر دو","معکوس","مستقیم"]];
  ["depth","scope"].forEach((name,i)=>Array.from($("coord-"+name).options).forEach((o,j)=>{
    if(!o.dataset.en)o.dataset.en=o.textContent;
    o.textContent=fa(labels[i][j],o.dataset.en);
  }));
  let closed=false,stream,timer,revision=0,busy=false;
  function reset(){
    revision++;
    stream?.close();stream=null;
    clearTimeout(timer);
    clearInterval(clock);
  }
  function render(s){
    if(closed)return;
    renderCoordSnapshot(s);
    if(s.done)reset();
  }
  async function read(poll=false){
    const id=revision;
    try{
      const s=await api("/api/v1/test/status",{signal:AbortSignal.timeout(9000)});
      if(id===revision)render(s);
    }catch{
      if(id===revision)clearInterval(clock);
      if(id===revision)$("coord-meta").textContent=fa("دریافت وضعیت ناموفق بود","Status unavailable");
    }
    if(poll&&id===revision&&!closed)timer=setTimeout(()=>read(true),2000);
  }
  function watch(){
    reset();
    const fallback=()=>{reset();read(true);};
    try{
      const es=stream=new EventSource(apiURL("/api/v1/test/stream"));
      es.onmessage=e=>{
        if(closed||es!==stream||busy)return;
        try{const data=JSON.parse(e.data);revision++;render(data);}catch{fallback();}
      };
      es.onerror=()=>{if(!closed&&stream===es)fallback();};
      read();
    }catch{fallback();}
  }
  async function submit(op,body){
    if(busy||closed)return;
    if(op==="join"&&!body.code)return code.focus();
    if(op!=="stop"&&state.coordSnap&&!state.coordSnap.done&&state.coordSnap.phase!=="idle"&&
       !confirm(fa("تست جاری جایگزین شود؟","Replace the current test?")))return;
    busy=true;
    reset();
    buttons.forEach(b=>b.disabled=true);
    try{
      const res=await api("/api/v1/test/"+op,{method:"POST",body});
      if(closed)return;
      code.value="";
      render(op==="start"?res:{phase:op==="stop"?"cancelled":"waiting_peer",done:op==="stop"});
    }catch(e){if(!closed)toast(e.message,"err");}
    finally{
      busy=false;
      if(!closed){buttons.forEach(applyControlPermission);watch();}
    }
  }
  buttons[0].onclick=()=>submit("start",{host:host.value.trim(),depth:$("coord-depth").value,direction_scope:$("coord-scope").value});
  buttons[1].onclick=()=>submit("join",{code:code.value.trim()});
  buttons[2].onclick=()=>submit("stop",{});
  buttons.forEach(applyControlPermission);
  render({phase:"idle"});
  watch();
  return ()=>{
    closed=true;
    reset();
    state.coordSnap=null;
    code.value="";
    clear($("coord-code-box"));
    $("coord-code-box").classList.add("hidden");
    buttons.forEach(b=>b.onclick=null);
  };
}
