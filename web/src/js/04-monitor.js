let monitorTimer;
function stopMonitor() {
  clearInterval(monitorTimer);
  clear($("monitor"));
}

function monitor(logs=false,filter="") {
  stopMonitor();
  const root = $("monitor");
  const events = fa("رویدادها","Events");
  const source = select([events,fa("لاگ سرویس","Service log")]);
  if(logs) source.selectedIndex=1;
  const all = fa("همه","All");
  const level = select([all,"WARN","ERROR","INFO","DEBUG"]);
  const search = input(filter,"search",{required:false,placeholder:fa("جست‌وجو","Search")});
  search.className="input";
  search.setAttribute("aria-label",search.placeholder);
  const stamp = h("small",{class:"muted",role:"status"});
  const feed = h("div");
  const pause = action(fa("توقف","Pause"),()=>{
    paused=!paused;
    pause.textContent=paused?fa("ادامه","Resume"):fa("توقف","Pause");
    if (!paused) load();
    else {request++;refresh.disabled=false;stamp.textContent=fa("متوقف شد","Paused");}
  },"ghost",false);
  const refresh = action(t("refresh"),load,"ghost",false);
  root.append(pair(field(fa("منبع","Source"),source),field(fa("شدت","Severity"),level)),
    search,h("div",{class:"view-toolbar"},h("div",{class:"btn-row"},pause,refresh,
      action(t("tab_doctor"),()=>$("qa-run-doctor").click(),"ghost",false),
      action(fa("تاریخچه و مقایسه","History & comparison"),async()=>{
        stopMonitor();
        const box=h("div",{text:"…"});
        root.append(box);
        try{await (await import("./usage.js")).usage({api,h,fa,t,action,field,select,fmtBytes,pair,monitor},box);}
        catch(e){box.textContent=e.message;}
      },"amber",false)),stamp),feed);
  let rows=[], paused=false, request=0;
  function paint() {
    const list=rows.filter(r=>(!level.selectedIndex || level.value===r.level) &&
      r.textContent.toLowerCase().includes(search.value.trim().toLowerCase()));
    feed.replaceChildren(...list);
    if (!list.length) feed.textContent=rows.length?fa("موردی یافت نشد","No matches"):fa("سابقه‌ای نیست","No entries");
  }
  async function load() {
    const id=++request;
    const log=source.selectedIndex;
    refresh.disabled=true;
    stamp.textContent="…";
    try {
      const data=await api(log?"/api/v1/logs?tail=100":"/api/v1/events?limit=256",{signal:AbortSignal.timeout(10000)});
      if (id!==request || !feed.isConnected) return;
      const items=data[log?"entries":"events"];
      if (items!==null && !Array.isArray(items)) throw Error();
      rows=(items||[]).slice().reverse().map(x=>{
        const severity=(x.severity||x.level||"info").toUpperCase().replace(/^WARNING$/,"WARN");
        const time=new Date(x.timestamp||x.ts).toLocaleString(state.lang);
        const row=h("div",{class:"diff-row",dir:"ltr"},
          h("small",{class:"muted",text:time}),
          h("strong",{text:x.type||x.component}),
          badge(severity),
          h("div",{dir:"auto",text:[x.path_id,x.reason,x.message||x.msg,x.repeat_count?"×"+x.repeat_count:""].filter(Boolean).join(" · ")}));
        row.level=/ERROR|CRITICAL|FATAL/.test(severity)?"ERROR":severity;
        return row;
      });
      stamp.textContent=rows.length+fa(" مورد · آخرین دریافت "," entries · Updated ")+new Date().toLocaleTimeString(state.lang)+(paused?"":fa(" · هر ۱۰ ثانیه"," · every 10s"));
      paint();
    } catch {
      if (id===request) stamp.textContent=fa("دریافت ناموفق","Refresh failed");
    } finally { if(id===request)refresh.disabled=false; }
  }
  search.oninput=level.onchange=paint;
  source.onchange=()=>{rows=[];clear(feed);load()};
  load();
  monitorTimer=setInterval(()=>{if(!paused&&!refresh.disabled&&!document.hidden)load()},10000);
}
