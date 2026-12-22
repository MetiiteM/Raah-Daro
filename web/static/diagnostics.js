// Read-only snapshot. Only fixed categories and derived quantities may leave
// the page in a support report. Free text can include operator-defined names.
const names={
  identity_integrity:["هویت گره","Node identity"],stores_integrity:["همتاها و نگاشت‌ها","Peers and mappings"],
  tunnels_yaml:["تنظیمات تونل‌ها","Tunnel configuration"],policy_config:["سیاست مسیریابی","Routing policy"],
  daemon_runtime:["ارتباط با دیمون","Daemon connection"],component_version:["نسخهٔ اجزا","Component versions"],
  tunnel_health:["سلامت تونل","Tunnel health"],fd_limit:["سقف فایل‌های باز","Open file limit"],
  disk_space:["فضای دیسک","Disk space"],system_clock:["ساعت سیستم","System clock"],
  network_tuning_hint:["تنظیمات شبکه","Network settings"]
};
const levels=["FAIL","WARN","INFO","PASS","UNKNOWN"];
const checkLevel=value=>levels.includes(value)?value:"UNKNOWN";
const time=value=>typeof value==="string"&&Number.isFinite(Date.parse(value))?Date.parse(value):null;

export function incidents(data){
  if(!data||!Array.isArray(data.events)&&data.events!==null) return null;
  const rows=[];
  let pending;
  for(const e of data.events||[]){
    if(e.type==="all_paths_lost"){
      pending={start:time(e.timestamp),end:null,reason:e.reason,active:false};
      rows.push(pending);
    }else if(e.type==="paths_recovered"){
      if(!pending) rows.push({start:null,end:time(e.timestamp),active:false});
      else pending.end=time(e.timestamp);
      pending=null;
    }
  }
  const since=time(data.unreachable_since);
  if(data.peer_reachable===false&&since!==null){
    if(pending) Object.assign(pending,{start:since,active:true});
    else rows.push({start:since,end:null,active:true});
  }
  for(const r of rows){
    const end=r.active?time(data.observed_at):r.end;
    r.ms=r.start!==null&&end!==null&&end>=r.start?end-r.start:null;
  }
  return rows.reverse();
}

export function supportReport(doctor,events,logs){
  const checks=doctor?.checks?.map(c=>({
    name:Object.hasOwn(names,c.name)&&typeof c.name==="string"?c.name:"other",
    status:checkLevel(c.status)
  }))??null;
  const counts=logs&&("entries" in logs)?{ERROR:0,WARN:0,INFO:0,DEBUG:0,OTHER:0}:null;
  if(counts) for(const row of logs.entries||[]){
    const level=String(row.level).toUpperCase();
    const normalized=["CRITICAL","FATAL"].includes(level)?"ERROR":level==="WARNING"?"WARN":level;
    counts[Object.hasOwn(counts,normalized)?normalized:"OTHER"]++;
  }
  return {overall:checkLevel(doctor?.overall_status),checks,log_counts:counts,
    outages:incidents(events)?.map(r=>({ongoing:r.active,duration_ms:r.ms,recovered:r.end!==null}))??null};
}

export async function diagnostics({api,h,fa,t,action,badge,pair,switchView,renderSettings,toast},box){
  const get=path=>api("/api/v1/"+path,{signal:AbortSignal.timeout(10000)}).catch(()=>null);
  const [doctor,events,logs]=await Promise.all([get("doctor?mask=true"),get("events?limit=256"),get("logs?tail=100")]);
  if(!box.isConnected) return;
  const report=supportReport(doctor,events,logs);
  const history=incidents(events);
  const labels={FAIL:fa("خطا","Failed"),WARN:fa("هشدار","Warning"),PASS:fa("سالم","Passed"),
    INFO:fa("اطلاعات","Info"),UNKNOWN:fa("نامشخص","Unknown")};
  const status=level=>{
    const tag=badge(level);
    tag.textContent=labels[level];
    return tag;
  };
  const text=(tag,value)=>h(tag,{text:value});
  const title=value=>text("strong",value);
  const note=value=>h("div",{class:"muted",dir:"auto",text:value});
  const row=(...items)=>h("div",{class:"btn-row"},...items);
  const card=(...items)=>h("section",{class:"tunnel-card"},...items);
  const btn=(label,fn,style="ghost")=>action(label,fn,style,false);
  const date=value=>value===null?"—":new Date(value).toLocaleString(fa("fa-IR","en-GB"));
  const data=JSON.stringify(report,null,2);
  function download(){
    const url=URL.createObjectURL(new Blob([data],{type:"application/json"}));
    h("a",{href:url,download:"raah-daro-diagnostics.json"}).click();
    setTimeout(()=>URL.revokeObjectURL(url),30000);
  }
  async function copy(){
    try{await navigator.clipboard.writeText(data);toast(t("copied"));}
    catch{toast(fa("کپی ممکن نیست. گزارش را دانلود کنید.","Clipboard unavailable. Download the report."),"err");}
  }
  const checks=[...(doctor?.checks||[])].sort((a,b)=>levels.indexOf(checkLevel(a.status))-levels.indexOf(checkLevel(b.status)));
  const counts=report.log_counts;
  const stats=card(h("div",{class:"tc-head"},title(fa("سلامت گره","Node health")),status(report.overall)),
    doctor?row(...["FAIL","WARN","PASS"].map(level=>row(status(level),title(checks.filter(c=>c.status===level).length)))):note(fa("دریافت نتیجهٔ بررسی ناموفق بود.","Checks unavailable.")),
    note(fa("آخرین بررسی · ","Checked · ")+date(time(doctor?.observed_at))));
  const logCard=card(title(fa("لاگ سرویس","Service log")),
    counts?row(badge("ERROR"),title(counts.ERROR),badge("WARN"),title(counts.WARN),note(fa("از ","of ")+Object.values(counts).reduce((a,b)=>a+b,0)+fa(" رکورد اخیر"," recent entries"))):
      note(fa("لاگ سرویس در دسترس نیست.","Service log unavailable.")),
    row(btn(fa("لاگ زنده","Live logs"),()=>switchView("monitor",true),"amber"),btn(fa("رویدادها","Events"),()=>switchView("monitor"))));
  const problems=[],rest=[];
  for(const c of checks){
    const level=checkLevel(c.status);
    const name=Object.hasOwn(names,c.name)?fa(...names[c.name]):c.name;
    const hint=fa(c.suggestion_fa,c.suggestion)||c.suggestion;
    const summary=fa(persianSummary(c.summary),c.summary);
    const original=summary!==c.summary?h("details",{},text("summary","جزئیات فنی"),h("div",{dir:"ltr",text:c.summary})):null;
    const item=h("div",{class:"diag-check"},row(status(level),title(name)),
      h("div",{dir:"auto",text:summary}),original,hint&&note(fa("پیشنهاد · ","Next step · ")+hint));
    (level==="PASS"||level==="INFO"?rest:problems).push(item);
  }
  const results=card(title(fa("نتیجهٔ بررسی‌ها","Check results")),...problems,
    rest.length?h("details",{},text("summary",fa("موارد سالم و اطلاعاتی","Passed and informational")+" · "+rest.length),...rest):null);
  const list=card(title(fa("قطعی و بازیابی","Outages and recoveries")),
    note(history===null?fa("رویدادها در دسترس نیستند.","Events unavailable."):
      fa("بر اساس حداکثر ۲۵۶ رویداد اخیر دیمون","Based on up to 256 recent daemon events")));
  if(history?.length===0) list.append(note(fa("قطع کامل مسیرها در این بازه ثبت نشده است.","No total path loss recorded in this window.")));
  const more=h("details",{},text("summary",fa("نمایش موارد قدیمی‌تر","Show older incidents")));
  for(const [i,r] of (history||[]).entries()){
    const tag=badge(r.active?"FAIL":r.end!==null?"PASS":"WARN");
    tag.textContent=r.active?fa("ادامه دارد","Ongoing"):r.end!==null?fa("بازیابی شد","Recovered"):fa("پایان نامشخص","End unknown");
    const duration=r.ms===null?fa("مدت نامشخص","Duration unknown"):
      (r.ms/1000).toLocaleString(fa("fa-IR","en-GB"))+fa(" ثانیه"," s");
    (i<3?list:more).append(h("div",{class:"diag-check"},row(tag,title(duration)),
      note(fa("شروع · ","Start · ")+date(r.start)),r.end!==null&&note(fa("پایان · ","End · ")+date(r.end)),
      r.reason&&row(note(fa("علت ثبت‌شده","Recorded reason")),h("code",{dir:"auto",text:r.reason}))));
  }
  if(history?.length>3) list.append(more);
  const tools=row(btn(t("refresh"),renderSettings),btn(fa("دانلود گزارش","Download report"),download,"amber"),btn(t("copy_masked"),copy));
  box.replaceChildren(h("div",{class:"form-stack"},pair(stats,logCard),tools,
    note(fa("گزارش اشتراکی فقط شامل نتیجهٔ بررسی‌ها، تعداد لاگ‌ها و مدت قطعی‌هاست.","Shared reports contain only check outcomes, log counts and outage durations.")),
    list,checks.length?results:null));
}

const translations=[
  ["stores valid, but 0 paired peers configured","فایل‌ها معتبرند اما هنوز همتایی ثبت نشده است."],
  ["tunnels.yaml has 0 configured tunnels","هنوز تونلی در تنظیمات ثبت نشده است."],
  ["daemon stopped or socket unavailable","دیمون متوقف است یا سوکت آن در دسترس نیست."],
  ["unable to read RLIMIT_NOFILE","خواندن سقف فایل‌های باز ممکن نشد."],
  ["open file descriptor soft limit is low","سقف فایل‌های باز پایین است. مقدار پیشنهادی حداقل ۶۵۵۳۶ است."],
  ["open file descriptor limit sufficient","سقف فایل‌های باز کافی است."],
  ["unable to inspect disk space","بررسی فضای دیسک ممکن نشد."],
  ["critically low free disk space","فضای دیسک در آستانهٔ اتمام است."],
  ["low free disk space","فضای آزاد دیسک کم است."],
  ["disk space healthy","فضای آزاد دیسک کافی است."],
  ["system clock appears severely skewed","خطای ساعت سیستم می‌تواند اعتبار گواهی و کد اتصال را مختل کند."],
  ["system clock reports NTP not synchronized","ساعت با NTP همگام نیست. زمان اعتبار کد اتصال را بررسی کنید."],
  ["UTC clock appears healthy and NTP synchronized","ساعت سیستم با NTP همگام است."],
  ["UTC clock synchronized via NTP","ساعت سیستم با NTP همگام است."],
  ["UTC clock sanity check passed","بررسی اولیهٔ ساعت سیستم موفق بود."],
  ["kernel TCP congestion settings unavailable","تنظیمات کنترل ازدحام TCP در دسترس نیست."],
  ["TCP congestion control is BBR","کنترل ازدحام TCP روی BBR تنظیم شده است."],
  ["current TCP congestion control is ","الگوریتم کنترل ازدحام TCP را در جزئیات ببینید. تنظیمات تغییر نکرده‌اند."]
];
export function persianSummary(value){
  return translations.find(([prefix])=>typeof value==="string"&&value.startsWith(prefix))?.[1]??value;
}
