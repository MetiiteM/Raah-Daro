// No file paths, credentials or shell commands enter the decision protocol.
export function decision(op,now=Date.now()){
  return !!op && op.state==="waiting" && ["update","rollback"].includes(op.action)
    && /^[a-f0-9]{32}$/.test(op.id) && /^[a-f0-9]{64}$/.test(op.sha256)
    && Date.parse(op.expires)>now;
}

export function stepFor(operation,stage){
  if(operation?.state==="waiting")return 1;
  if(operation?.state==="restored"||stage==="failed")return 0;
  if(stage==="checking"||operation?.state==="applying")return 2;
  if(stage==="draining")return 3;
  return operation?.state==="completed"?4:0;
}

function guidance(s){
  const phrases=[
    ["Create an independent","پوشهٔ مستقل این گره را بسازید و آن را با همتای خود جفت کنید."],
    ["Provide exactly","در tunnels.yaml فقط یک پروفایل معتبر قرار دهید."],
    ["Use a printable","نام خوانا برای پروفایل انتخاب کنید."],
    ["Use one enabled","یک نگاشت مستقیم TCP فعال بدون UDP، لایهٔ ۳ یا سهمیه لازم است."],
    ["Use a numeric loopback","نگاشت باید از آدرس محلی عددی و بدون PROXY استفاده کند."],
    ["Check the local","هویت، گواهی و دسترسی به کلید این گره را بررسی کنید."],
    ["Pair the configured","جفت‌سازی و اثر انگشت همتای ثبت‌شده را بررسی کنید."],
    ["Use different","برای دو گره هویت‌های مجزا لازم است."],
    ["Use a numeric stable","آدرس عددی و پورت معتبر وارد کنید."],
    ["Drain time","مهلت تخلیه باید بین ۱ و ۸۶۴۰۰ ثانیه باشد."],
    ["Use an HTTP","مسیر سلامت را بدون پارامتر یا رمز وارد کنید."],
    ["Check that both","دو پورت محلی متفاوت، مقصد یکسان و پورت ورودی مجزا لازم است."],
    ["Verify both","هر دو مسیر را جداگانه تست کنید و زمان وقفه را مشخص کنید."],
    ["Stop the daemon","دیمون، پنل و بات را در زمان تعیین‌شده متوقف کنید."],
    ["Verify a real","یک درخواست واقعی از ورودی ثابت بفرستید."]
  ];
  const file=/^Check ([a-zA-Z0-9_.-]+) and complete/.exec(s);
  return file?"فایل "+file[1]+" و ثبت گره را بررسی کنید.":phrases.find(([p])=>s.startsWith(p))?.[1]||s;
}

export function center({api,h,fa,field,pair,action,info},box){
  const url="/api/v1/system/rollout";
  const post=body=>api(url+"/command",{method:"POST",headers:{"X-RD-Rollout":"1"},body});
  const stack=(...items)=>h("div",{class:"form-stack"},...items);
  const row=(...items)=>h("div",{class:"btn-row"},...items);
  const text=(value,cls="muted")=>h("div",{class:cls,dir:"auto",text:value});
  const code=value=>h("div",{dir:"ltr",class:"code-box",style:"word-break:normal;overflow-wrap:anywhere",text:value});
  const button=(label,fn)=>action(label,fn,"ghost",false);
  const note=h("div",{role:"status",class:"muted"});
  const live=stack(),confirm=stack(),wizard=stack();
  const canWrite=info.controls&&window.isSecureContext;
  const labels={idle:"بدون عملیات",checking:"در حال بررسی",failed:"بررسی ناموفق",active:"فعال",
    draining:"تخلیهٔ اتصال‌ها",standby:"آماده‌باش",waiting:"منتظر تأیید",applying:"در حال اعمال",
    completed:"انجام شد",restored:"نسخهٔ قبلی بازیابی شد",cancelled:"لغو شد",expired:"مهلت تمام شد"};
  const label=s=>fa(labels[s]||s,s);
  const badge=s=>h("span",{class:"pill pill-"+(["UP","idle","active","completed"].includes(s)?"ok":["DOWN","failed"].includes(s)?"fail":"warn"),text:label(s)});
  const time=t=>new Date(t).toLocaleTimeString(fa("fa-IR","en-GB"));
  let timer,seq=0,current,previous="",sending=false;
  function slot(s){
    const blue=s.name==="blue";
    return h("section",{class:"tunnel-card",style:"border-inline-start:3px solid var(--"+(blue?"cyan":"emerald")+")"},
      h("div",{class:"tc-head"},h("strong",{dir:"ltr",text:blue?"Blue":"Green"}),row(badge(s.state),s.health&&badge(s.health))),
      h("div",{class:"tc-head"},row(h("b",{dir:"ltr",text:s.clients}),text(fa("اتصال باز","open streams"))),s.version&&h("code",{dir:"ltr",text:s.version})),
      s.deadline&&text(fa("مهلت تخلیه تا ","Drain deadline ")+time(s.deadline)));
  }
  function render(data){
    const v=data.supervisor,op=data.operation;
    const items=[];
    if(v)items.push(row(badge(v.stage),text(fa("به‌روزرسانی هر ۳ ثانیه","Refreshes every 3 seconds"))),pair(...v.slots.map(slot)));
    else items.push(text(data.installed?fa("تنظیمات موجود است. وضعیت زنده در دسترس نیست.","Configured. Live status unavailable."):
      fa("وضعیت زنده در دسترس نیست. راه‌اندازی دو مسیر را بررسی کنید.","Live status unavailable. Check two-slot setup.")));
    if(v?.check){
      const c=v.check;
      const reasons={degraded:"کیفیت مسیر پایین است",not_up:"مسیر آماده نیست",status_unavailable:"وضعیت دیمون در دسترس نیست",
        profile_count:"تعداد پروفایل نامعتبر است",probe_timeout:"زمان پاسخ به پایان رسید",probe_failed:"آزمون اتصال ناموفق بود",
        echo_mismatch:"پاسخ با دادهٔ ارسالی یکسان نیست",http_status:"پاسخ HTTP موفق نبود",drain_expired:"مهلت تخلیه تمام شد",
        waiting_drain:"منتظر پایان اتصال‌ها",drain_busy:"نسخهٔ دیگر هنوز اتصال دارد",probing:"در حال آزمون",confirming:"منتظر آزمون دوم",
        ready:"تأیید شد",exited:"دیمون متوقف شد",deployment_failed:"اعمال تغییر ناموفق بود"};
      items.push(row(text(c.slot+" · "+fa(reasons[c.reason]||c.reason,c.reason.replaceAll("_"," "))),
        text(c.passed+"/2 · "+(c.elapsed_ms/1000).toFixed(1)+" s"),text(c.reuse?fa("استفادهٔ مجدد","Reused worker"):fa("اجرای تازه","New worker"))));
      if(v.stage==="failed")items.push(text(fa("مسیر فعال تغییر نکرد. سلامت مقصد و اتصال‌های باقی‌مانده را پیش از تلاش مجدد بررسی کنید.",
        "Active slot unchanged. Check destination health and remaining streams before retrying."),"form-err"));
    }
    const step=stepFor(op,v?.stage);
    if(step){
      const phases=fa(["تأیید","بررسی سلامت","تخلیه","پایان"],["Approval","Health check","Drain","Complete"]);
      items.push(h("div",{style:"display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:6px"},
        phases.map((value,i)=>h("span",{class:"muted",style:"font-size:12px;padding-top:6px;border-top:3px solid var(--"+(i<step?"emerald":"border")+")",text:value,"aria-current":i+1===step?"step":null}))));
    }
    if(op){
      const verb=op.action==="rollback"?fa("بازگشت","Rollback"):fa("ارتقا","Update");
      items.push(row(h("strong",{text:verb}),h("code",{dir:"ltr",text:op.target}),badge(op.state)));
      if(decision(op)){
        items.push(text(fa("هش را با بستهٔ مورد اعتماد تطبیق دهید. مهلت تأیید تا ","Check the trusted package digest. Confirm by ")+time(op.expires)),code(op.sha256));
        if(canWrite)items.push(row(action(fa("بررسی نهایی","Review"),()=>review(op,verb)),
          button(fa("رد درخواست","Reject"),()=>submit(op,false))));
      }
    }
    if(!decision(op)&&op?.state!=="applying"){
      items.push(h("details",live.querySelector("details")?.open?{open:true}:{},h("summary",{text:fa("آماده‌سازی ارتقا یا بازگشت","Stage update or rollback")}),
        text(fa("در ترمینال بستهٔ تأییدشده، یکی از این فرمان‌ها را اجرا کنید. برای تأیید ۱۲۰ ثانیه فرصت دارید.",
        "Run one command in the verified package directory. Approval expires in 120 seconds.")),
        code("sudo bash install.sh update --offline ./raah-daro-linux-amd64 --sha256 \"$EXPECTED_SHA256\" --panel-confirm"),
        code("sudo bash install.sh rollback --panel-confirm"),
        text(fa("ابتدا هش معتبر را در EXPECTED_SHA256 قرار دهید. برای ARM64 نام فایل را اصلاح کنید. روت و حالت Graceful لازم‌اند.","Set EXPECTED_SHA256 to the trusted digest first. Adjust the filename for ARM64. Requires root and supervised mode."))));
    }
    live.replaceChildren(...items);
  }
  function review(op,verb){
    confirm.replaceChildren(text(verb+" · "+op.target,"tc-name"),
      text(fa("اتصال‌های باز پس از پایان مهلت تخلیه ممکن است قطع شوند.","Open connections may close at the drain deadline.")),
      row(action(fa("تأیید و اجرا","Confirm and apply"),()=>submit(op,true)),button(fa("انصراف","Back"),()=>confirm.replaceChildren())));
  }
  async function submit(op,accept){
    if(sending||!decision(current)||op.id!==current.id)return refresh();
    sending=true;confirm.replaceChildren();
    try{
      await post({action:accept?"approve":"cancel",id:op.id});
      note.textContent=accept?fa("تأیید ثبت شد.","Approved."):fa("درخواست رد شد.","Request rejected.");
    }catch{note.textContent=fa("تصمیم ثبت نشد. وضعیت را دوباره بررسی کنید.","Decision not recorded. Check status again.");}
    finally{sending=false;refresh();}
  }
  async function refresh(){
    clearTimeout(timer);
    const id=++seq;
    if(!box.isConnected)return;
    try{
      if(document.hidden)return;
      const data=await api(url,{signal:AbortSignal.timeout(7000)});
      if(id!==seq||!box.isConnected)return;
      const key=JSON.stringify([data,decision(data.operation)]);
      if(current?.id!==data.operation?.id||!decision(data.operation))confirm.replaceChildren();
      current=data.operation;
      if(key!==previous){render(data);previous=key;}
    }catch{
      if(id===seq){
        current=null;previous="";confirm.replaceChildren();
        live.replaceChildren(text(fa("دریافت وضعیت ممکن نیست. تلاش مجدد خودکار است.","Cannot read status. Retrying automatically.")));
      }
    }finally{if(id===seq&&box.isConnected)timer=setTimeout(refresh,3000);}
  }
  function setup(){
    if(wizard.childElementCount){wizard.replaceChildren();return;}
    const input=(value,type="text")=>h("input",{class:"input",dir:"ltr",type,value,required:true});
    const listen=input("127.0.0.1:18100"),path=input("/ready"),seconds=input("300","number");
    seconds.min=1;seconds.max=86400;
    const result=stack();
    let revision=0;
    const reset=()=>{revision++;result.replaceChildren();};
    for(const el of [listen,path,seconds])el.oninput=reset;
    async function check(save){
      if(![listen,path,seconds].every(x=>x.reportValidity()))return;
      const token=++revision;
      const config={listen:listen.value.trim(),check:path.value.trim(),drain_seconds:Number(seconds.value)};
      const pending=text(fa("در حال بررسی…","Checking…"));
      result.replaceChildren(pending);
      try{
        const p=await post({action:save?"save":"plan",config});
        if(token!==revision)return;
        const fields=p.slots.map(s=>stack(row(h("b",{text:s.name}),badge(s.ready?"idle":"failed")),
          s.profile&&text(s.profile),s.listen&&code(s.listen),s.issue&&text(fa(guidance(s.issue),s.issue))));
        result.replaceChildren(text(fa("۲ · بررسی محلی دو مسیر","2 · Validate both slots"),"tc-name"),pair(...fields),
          ...p.issues.map(x=>text(fa(guidance(x),x),"form-err")));
        if(!p.ready){
          result.append(text(fa("در ترمینال هر مسیر را جداگانه بسازید و جفت کنید. سپس دوباره بررسی کنید.",
            "Set up and pair each independent node, then check again.")),
            code("sudo -u raah-daro rd menu --dir /var/lib/raah-daro/blue"),
            code("sudo -u raah-daro rd menu --dir /var/lib/raah-daro/green"));
          return;
        }
        result.append(text(fa("۳ · تنظیمات و فعال‌سازی","3 · Configuration and activation"),"tc-name"),code(p.config_json),
          text(fa("ذخیره، سرویسی را ری‌استارت نمی‌کند. فعال‌سازی اولیه به وقفهٔ برنامه‌ریزی‌شده نیاز دارد.",
            "Saving does not restart services. Plan downtime for the initial conversion.")));
        if(save){result.append(text(fa("ذخیره شد.","Saved.")));refresh();}
        else result.append(row(action(fa("ذخیره روی میزبان","Save on host"),()=>check(true)),
          button(fa("دانلود تنظیمات","Download configuration"),()=>{
            const href=URL.createObjectURL(new Blob([p.config_json],{type:"application/json"}));
            h("a",{href,download:"rollout.json"}).click();setTimeout(()=>URL.revokeObjectURL(href),30000);
          })));
        result.append(...p.steps.map(s=>s.startsWith("sudo ")?code(s):text(fa(guidance(s),s))));
      }catch{
        if(token!==revision)return;
        result.replaceChildren(text(save?fa("ذخیره نشد. مجوز یا فایل قبلی را بررسی کنید و از G در ترمینال کمک بگیرید.",
        "Cannot save. Check permissions or an existing file, or use G in the terminal."):fa("بررسی انجام نشد.","Check failed."),"form-err"));
      }
    }
    wizard.replaceChildren(text(fa("۱ · ورودی ثابت TCP","1 · Stable TCP ingress"),"tc-name"),
      pair(field(fa("آدرس ورودی","Listen address"),listen),field(fa("مهلت تخلیه · ثانیه","Drain time · seconds"),seconds)),
      field(fa("مسیر سلامت HTTP یا echo","HTTP readiness path or echo"),path),
      text(fa("فقط برای سرویس بازتاب بایت، echo وارد کنید. این مرحله به مقصد وصل نمی‌شود.",
        "Use echo only for a byte echo service. This step does not connect to the backend.")),
      row(action(fa("بررسی مسیرها","Check slots"),()=>check(false)),button(fa("بستن","Close"),setup)),result);
  }
  box.replaceChildren(row(h("strong",{class:"tc-name",text:fa("مرکز به‌روزرسانی","Update center")}),
    button(fa("تازه‌سازی وضعیت","Refresh status"),refresh),
    canWrite&&button(fa("راه‌اندازی Graceful","Graceful setup"),setup)),
    !canWrite?text(fa("مدیریت به مجوز نوشتن و اتصال امن نیاز دارد.","Write access and a secure connection are required.")):note,live,confirm,wizard);
  refresh();
}
