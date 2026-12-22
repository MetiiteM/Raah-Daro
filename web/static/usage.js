// Profiles are compared over the same absolute time window. The optional
// second snapshot stays in this tab and carries no node or profile identifiers.
const states=["UP","DEGRADED","ONE_WAY","STALLED","DOWN","WAITING","RECOVERING","ERROR","OFF","LIMIT_REACHED"];
export function snapshot(data){
  if(data.version!==1||!Array.isArray(data.samples)||data.samples.length>1800) throw Error();
  let prev=0;
  const samples=data.samples.map(s=>{
    const at=Date.parse(s.at);
    const values=[s.rx,s.tx,s.rtt??0,s.loss??0];
    if(!Number.isFinite(at)||at<=prev||!states.includes(s.state)||
      !values.every(n=>Number.isFinite(n)&&n>=0&&n<=Number.MAX_SAFE_INTEGER)||
      !Number.isSafeInteger(s.rx)||!Number.isSafeInteger(s.tx)||values[3]>100)throw Error();
    prev=at;
    return {at:new Date(at).toISOString(),rx:s.rx,tx:s.tx,state:s.state,rtt:values[2],loss:values[3],break:s.break===true};
  });
  return {version:1,samples};
}

export function summarize(samples,end,hours){
  const start=end-hours*3600000, step=(end-start)/24;
  const buckets=Array.from({length:24},()=>null);
  let rx=0,tx=0,prev,down=null,gaps=0,count=0;
  const delays=[],outages=[];
  for(const s of samples){
    const at=Date.parse(s.at);
    if(at<=start||at>end)continue;
    if(s.break||(prev&&at-prev.at>90000)){
      if(prev)gaps++;
      prev=down=null;
    }
    const up=s.state==="UP"||s.state==="DEGRADED";
    if(up&&s.rtt>0)delays.push(s.rtt);
    if(up||s.state==="OFF"||s.state==="LIMIT_REACHED"){
      if(down&&up)down.end=at;
      down=null;
    }else if(prev&&prev.up&&!down){
      down={at,end:null,lastHealthy:prev.at};
      outages.push(down);
    }
    prev={at,up};
    const i=Math.min(23,Math.ceil((at-start)/step)-1);
    buckets[i]=(buckets[i]??0)+s.rx+s.tx;
    rx+=s.rx;tx+=s.tx;count++;
  }
  delays.sort((a,b)=>a-b);
  return {rx,tx,buckets,start,step,count,gaps,outages,p95:delays[Math.ceil(.95*delays.length)-1]};
}

export function liveSnapshot(feed,now){
  const observed=Date.parse(feed.observed_at);
  if(!Number.isFinite(observed)||Math.abs(observed-now)>30000)throw Error("clock");
  const result=snapshot(feed);
  const last=Date.parse(result.samples.at(-1)?.at);
  if(!Number.isFinite(last)||observed-last>90000||last>observed+1000)throw Error("stale");
  return result;
}

// Only compare the latest event with one unambiguous, overlapping event.
// The live clock tolerance also applies to each side's sampling interval.
export function incidentOrder(a,b,live){
  if(!a.count||!b.count)return "missing";
  const x=a.outages.at(-1),y=b.outages.at(-1);
  if(!x&&!y)return "none";
  if(!x||!y||!x.end||!y.end)return "incomplete";
  if(!live)return "unverified";
  const slack=30000;
  if(Math.min(x.end,y.end)-Math.max(x.at,y.at)<=slack)return "uncertain";
  const ambiguous=(rows,other)=>rows.slice(0,-1).some(o=>
    (o.end??o.at)+slack>=other.at&&o.at<=other.end+slack);
  if(ambiguous(a.outages,y)||ambiguous(b.outages,x))return "uncertain";
  if(x.at+slack<y.lastHealthy)return "local";
  if(y.at+slack<x.lastHealthy)return "peer";
  return "uncertain";
}

function incidentText(order,fa){
  switch(order){
    case "local":return fa("این گره زودتر قطعی را ثبت کرد. اطمینان متوسط.","This node reported the outage first. Moderate confidence.");
    case "peer":return fa("گره دوم زودتر قطعی را ثبت کرد. اطمینان متوسط.","The peer reported the outage first. Moderate confidence.");
    case "missing":return fa("برای یکی از گره‌ها داده‌ای در این بازه نداریم.","One node has no samples in this window.");
    case "none":return fa("در این بازه شروع قطعی ثبت نشده است.","No outage onset recorded in this window.");
    case "incomplete":return fa("ثبت قطعی و بازیابی در هر دو سمت کامل نیست. ترتیب نامشخص است.","Both nodes need a complete outage and recovery to infer order.");
    case "unverified":return fa("ساعت گره در فایل قابل تأیید نیست. ترتیب نامشخص است.","File clock unverified. Order unknown.");
    default:return fa("زمان‌بندی دو قطعی برای تعیین ترتیب کافی نیست. اطمینان پایین.","Timing cannot establish a clear order. Low confidence.");
  }
}

export function usage({api,h,fa,t,action,field,select,fmtBytes,pair,monitor},box){
  const btn=(label,fn,color="ghost")=>action(label,fn,color,false);
  const note=text=>h("div",{class:"muted",text});
  const row=(...items)=>h("div",{class:"btn-row"},...items);
  const date=n=>new Date(n).toLocaleString(fa("fa-IR","en-GB"),{month:"short",day:"numeric",hour:"2-digit",minute:"2-digit"});
  const period=select(fa(["۱ ساعت","۶ ساعت","۲۴ ساعت"],["1 hour","6 hours","24 hours"]));
  period.selectedIndex=2;
  const profiles=select([]);
  const chart=h("div",{class:"form-stack"}),error=h("div",{role:"status"});
  let data,second,end,seq=0,timer,manual=false;
  const live=btn(fa("توقف مقایسه زنده","Pause live comparison"),()=>{
    if(!manual){manual=true;second=null;}
    else manual=false;
    read();
  });
  live.hidden=true;
  const status=h("small",{class:"muted",role:"status"});
  function draw(){
    if(!data)return;
    const hours=[1,6,24][period.selectedIndex];
    const list=[data,second].filter(Boolean).map(s=>summarize(s.samples,end,hours));
    const max=Math.max(1,...list.flatMap(r=>r.buckets));
    const cards=list.map((r,i)=>{
      const header=h("strong",{text:i?fa("گره مقایسه","Comparison node"):profiles.value||fa("این گره","This node")});
      if(!r.count)return h("section",{class:"tunnel-card"},header,note(fa("نمونه‌ای در این بازه نیست.","No samples in this window.")));
      const graph=h("div",{dir:"ltr",style:"display:flex;align-items:end;gap:2px;height:110px;border-bottom:1px solid var(--border)"});
      const detail=note(fa("برای جزئیات ستون را انتخاب کنید.","Select a bar for details."));
      r.buckets.forEach((v,k)=>{
        const label=date(r.start+k*r.step)+" · "+(v===null?fa("بدون داده","No data"):fmtBytes(v));
        const show=()=>detail.textContent=label;
        graph.append(h("button",{type:"button",title:label,"aria-label":label,onClick:show,onFocus:show,onMouseenter:show,
          style:"flex:1;min-width:0;cursor:pointer;border:0;padding:0;border-radius:3px 3px 0 0;background:"+
            (v===null?"var(--muted)":i?"var(--cyan)":"var(--emerald)")+";height:"+(v===null?1:Math.max(3,100*v/max))+"%"}));
      });
      const stat=(title,value)=>h("div",{class:"tc-stat"},h("span",{text:title}),h("bdi",{dir:"ltr",text:value}));
      const changes=h("details",{},h("summary",{text:fa("قطعی‌های ثبت‌شده","Observed outages")+" · "+r.outages.length}),
        ...r.outages.slice().reverse().map(o=>h("div",{class:"diff-row"},date(o.at),
          o.end?date(o.end)+" · "+((o.end-o.at)/1000).toFixed(1)+" s":fa("پایان ثبت نشده","End unknown"))));
      return h("section",{class:"tunnel-card"},header,h("div",{class:"tc-stats"},
        stat(fa("دریافت","Received"),fmtBytes(r.rx)),stat(fa("ارسال","Sent"),fmtBytes(r.tx)),
        stat("RTT · P95",r.p95?r.p95.toFixed(1)+" ms":"—"),stat(fa("نمونه‌ها","Samples"),r.count)),
        graph,detail,changes,r.gaps?note(fa("وقفه در ثبت · ","Recording gaps · ")+r.gaps):null);
    });
    const context=[note(date(list[0].start)+" — "+date(end))];
    if(second){
      const order=incidentOrder(list[0],list[1],!manual);
      context.push(h("div",{},h("strong",{text:fa("آخرین قطعی · ","Latest outage · ")+incidentText(order,fa)})));
      if(order==="local"||order==="peer"){
        const seconds=Math.abs(list[0].outages.at(-1).at-list[1].outages.at(-1).at)/1000;
        context.push(note(fa("فاصلهٔ ثبت دو رویداد ","Observed difference ")+seconds.toFixed(1)+
          fa(" ثانیه است. ترتیب ثبت، علت قطعی را مشخص نمی‌کند."," s. Reporting order does not establish the cause.")));
      }
    }
    chart.replaceChildren(...context,cards.length===2?pair(...cards):cards[0],
      note(fa("ستون‌ها مجموع ارسال و دریافت هستند. خاکستری یعنی داده نداریم. فاصله‌های ثبت‌نشده قطعی محسوب نمی‌شوند.",
      "Bars show total sent and received bytes. Grey means no data. Recording gaps do not count as outages.")));
  }
  const file=h("input",{type:"file",accept:".json",hidden:true});
  file.onchange=async()=>{
    const f=file.files[0];if(!f)return;
    try{
      if(f.size>1024*1024)throw Error();
      const imported=snapshot(JSON.parse(await f.text()));
      if(!box.isConnected)return;
      manual=true;second=imported;
      clearTimeout(timer);
      status.textContent=fa("مقایسه با فایل","Comparing a file");
      live.textContent=fa("مقایسه زنده","Compare live");
      error.textContent="";
      remove.hidden=false;
      draw();
    }catch{error.textContent=fa("گزارش معتبر نیست.","Invalid comparison report.");}
    file.value="";
  };
  const remove=btn(fa("حذف مقایسه","Clear comparison"),()=>{
    second=null;remove.hidden=true;status.textContent="";
    manual=!live.hidden;
    draw();
  });
  remove.hidden=true;
  const download=btn(fa("خروجی برای مقایسه","Export for comparison"),()=>{
    const url=URL.createObjectURL(new Blob([JSON.stringify(data)],{type:"application/json"}));
    h("a",{href:url,download:"raah-daro-usage.json"}).click();
    setTimeout(()=>URL.revokeObjectURL(url),30000);
  });
  async function read(quiet=false){
    clearTimeout(timer);
    if(!box.isConnected)return;
    if(quiet===true&&document.hidden){timer=setTimeout(()=>read(true),15000);return;}
    const id=++seq;
    download.disabled=profiles.disabled=true;
    if(quiet!==true)chart.replaceChildren(note(fa("در حال دریافت…","Loading…")));
    error.textContent="";
    data=null;
    if(!manual)second=null;
    if(!manual)status.textContent="";
    try{
      const res=await api("/api/v1/usage?name="+encodeURIComponent(profiles.value),{signal:AbortSignal.timeout(12000)});
      if(id!==seq||!box.isConnected)return;
      profiles.replaceChildren(...res.names.map(name=>h("option",{text:name,value:name})));
      profiles.value=res.names.includes(res.name)?res.name:res.names[0]||"";
      if(res.names.length&&profiles.value!==res.name)return read();
      end=Date.parse(res.observed_at);
      data=snapshot({version:1,samples:res.samples||[]});
      download.disabled=!data.samples.length;
      live.hidden=!res.peer_available;
      live.textContent=manual?fa("مقایسه زنده","Compare live"):fa("توقف مقایسه زنده","Pause live comparison");
      remove.hidden=!manual||!second;
      status.textContent=manual&&second?fa("مقایسه با فایل","Comparing a file"):"";
      draw();
      if(res.peer_available&&!manual){
        status.textContent=fa("در حال دریافت از گره دوم…","Reading peer…");
        try{
          const remote=await api("/api/v1/usage/peer?name="+encodeURIComponent(res.name),{signal:AbortSignal.timeout(8000)});
          if(id!==seq||!box.isConnected||manual)return;
          second=liveSnapshot(remote,end);
          end=Math.max(end,Date.parse(remote.observed_at));
          status.textContent=fa("مقایسه زنده · بررسی هر ۳۰ ثانیه · ","Live comparison · Checked every 30 s · ")+date(end);
          draw();
        }catch(e){
          if(id!==seq||manual)return;
          second=null;
          status.textContent=e.message==="clock"?fa("ساعت دو گره هماهنگ نیست.","Check node clocks."):
            e.message==="stale"?fa("گره دوم نمونهٔ تازه ندارد.","No recent peer sample."):
            fa("گره دوم در دسترس نیست. تلاش دوباره تا ۳۰ ثانیهٔ دیگر.","Peer unavailable. Retrying within 30 s.");
        }
      }
    }catch{
      if(id===seq)status.textContent="";
      if(id===seq)chart.replaceChildren(note(fa("دریافت تاریخچه ممکن نیست.","History unavailable.")));
    }finally{
      if(id===seq){
        profiles.disabled=false;
        if(!manual&&box.isConnected&&(!live.hidden||quiet===true))timer=setTimeout(()=>read(true),30000);
      }
    }
  }
  period.onchange=draw;profiles.onchange=read;
  box.replaceChildren(h("div",{class:"form-stack"},
    row(btn(fa("بازگشت به پایش","Back to monitor"),()=>monitor()),btn(t("refresh"),read)),
    pair(field(fa("تونل","Tunnel"),profiles),field(fa("بازه","Window"),period)),
    row(live,status),chart,row(download,btn(fa("مقایسه با فایل گره دیگر","Compare another node"),()=>file.click(),"amber"),file,remove),error,
    note(fa("گزارش شامل زمان، وضعیت، ترافیک، تأخیر و افت است. فایل دوم فقط در مرورگر خوانده می‌شود.",
       "Reports contain times, states, traffic, latency and loss. Imported reports stay in your browser."))));
  return read();
}
