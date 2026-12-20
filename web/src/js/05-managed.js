  // Management stays outside the periodically re-rendered telemetry tree.
  function managedText(en, fa) { return state.lang === "en" ? en : fa; }
  function profileQuota(row) {
    const limit=Number(row.quota_gb||0), used=Number(row.used_bytes||0)/1e9;
    const pct=limit?Math.min(100,100*used/limit):0;
    const reached=limit>0&&(row.limit_reached||pct>=100);
    const title=reached?managedText("Limit reached","سقف مصرف پر شد"):managedText("Traffic","ترافیک");
    const value=used.toLocaleString("en",{maximumFractionDigits:3})+" / "+(limit?limit+" GB":"∞ GB");
    const box=el("div",{class:"rd-quota",dir:"ltr"});
    box.append(el("span",null,el("bdi",{text:title})," · ",el("bdi",{dir:"ltr",text:value})));
    if(limit){
      const bar=el("progress",{max:"100",value:String(pct),"aria-label":title+" "+value});
      bar.dataset.level=pct>=90?"red":pct>=70?"amber":"normal";
      box.append(bar);
    }
    return box;
  }
  function managedButton(id, name, handler, primary) {
    const b = el("button",{id,type:"button",class:"btn"+(primary?" btn-primary":""),text:name});
    b.addEventListener("click",handler);
    return b;
  }
  function profileLink(id,p){
    const raw=JSON.stringify({v:1,from:id,to:p.Peer,profile:p});
    const bytes=new TextEncoder().encode(raw);
    if(bytes.length>96000)throw Error("Profile too large");
    return "raahdaro://"+btoa(Array.from(bytes,b=>String.fromCharCode(b)).join("")).replaceAll("+","-").replaceAll("/","_").replace(/=+$/,"");
  }
  function peerProfile(raw,view){
    if(!/^raahdaro:\/\/[\w-]{8,128000}$/.test(raw))throw Error("Invalid setup link");
    const buffer=Uint8Array.from(atob(raw.slice("raahdaro://".length).replaceAll("-","+").replaceAll("_","/")),c=>c.charCodeAt(0));
    const {v,from,to,profile:p}=JSON.parse(new TextDecoder("utf-8",{fatal:true}).decode(buffer));
    if(v!==1||to!==view.id||!(view.peers||[]).includes(from)||p.Peer!==to||!["direct","reverse"].includes(p.Direction)||!Array.isArray(p.Mappings||[])||p.Mappings?.length>256)throw Error(managedText("Check paired nodes and link","لینک و شناسهٔ دو گره را بررسی کنید"));
    return {...p,Peer:from,Direction:p.Direction==="direct"?"reverse":"direct",Enabled:false};
  }
  async function switchLocal(row,b){
    openConfirmModal({
      title: managedText("Toggle tunnel", "تغییر وضعیت تونل"),
      message: managedText("Toggle tunnel? Open sessions may disconnect.", "وضعیت تونل تغییر کند؟ احتمال قطع اتصال‌های باز وجود دارد.") + " " + row.name,
      confirmLabel: managedText("Confirm", "تأیید"),
      btnClass: "btn-primary",
      trigger: b,
      onConfirm: async function () {
        b.disabled=true;
        try{
          const req=q=>apiPost("/api/v1/managed",q);
          const v=await req({action:"list",node:""});
          const p=v.profiles.find(p=>p.Name===row.name&&p.Peer===row.peer_id);
          if(!p||!v.writable||(p.Enabled===false)!==(row.state==="OFF"))throw Error(managedText("State changed. Refresh.","وضعیت تغییر کرده است. تازه‌سازی کنید."));
          await req({action:"save",node:"",original:p.Name,revision:v.revision,profile:{...p,Enabled:p.Enabled===false}});
          toast(managedText("Tunnel updated", "وضعیت تونل به‌روز شد"), "ok");
        }catch(e){toast(e.message||String(e),"bad");}
        finally{b.disabled=false;}
      }
    });
  }
  function initManaged() {
    const box = $("managed-box");
    if (!box) return;
    box.hidden = !state.controlsEnabled;
    if (box.hidden) { clearEl(box); delete box.dataset.lang; return; }
    if (box.dataset.lang === state.lang) return;
    clearEl(box);
    box.dataset.lang = state.lang;
    const txt = managedText;
    const header = el("div",{class:"mg-toolbar"});
    const action = managedButton("mg-open",txt("Manage nodes","مدیریت گره‌ها"),()=>load(""));
    const label = el("strong",{text:txt("Tunnel management","مدیریت تونل‌ها")});
    header.append(label,action);
    const body = el("div",{class:"mg-list"});
    const reports = el("div",{class:"mg-report","aria-live":"polite"});
    const note = el("div",{role:"status",class:"mg-note"});
    box.append(header,note,body,reports);
    let nodes=[], epoch=0, localID="", selected="", running=false;
    const request = data=>apiPost("/api/v1/managed",data);
    const fail = e=>{note.textContent=e.message||String(e);};
    async function load(node) {
      const seq=++epoch;
      if(node!==selected&&!running)clearEl(reports);
      selected=node;
      clearEl(body);
      note.textContent=txt("Reading node…","در حال دریافت اطلاعات گره…");
      try {
        const view=await request({action:"list",node});
        if (seq!==epoch || !body.isConnected) return;
        if (!node) {nodes=view.nodes||[]; localID=view.id;}
        draw(view,node);
        note.textContent="";
      } catch(e){if(seq===epoch)fail(e);}
    }
    function draw(view,node) {
      clearEl(header); clearEl(body);
      const select=el("select",{id:"mg-node",class:"input","aria-label":txt("Selected node","گره انتخاب‌شده")});
      select.add(new Option(txt("Local","محلی")+" · "+localID,""));
      nodes.forEach(n=>select.add(new Option(txt("Remote","سمت مقابل")+" · "+n,n)));
      select.value=node;
      select.onchange=()=>load(select.value);
      header.append(select,managedButton("mg-refresh",txt("Refresh","تازه‌سازی"),()=>load(select.value)));
      if(view.writable) header.append(managedButton("mg-new",txt("New tunnel","ساخت تونل"),ev=>editor(view,node,null,ev.currentTarget),true));
      if(view.writable)header.append(managedButton("mg-import",txt("Import rd:// link","ورود لینک rd://"),ev=>{
        const ta=el("textarea",{class:"input mono ltr-val",rows:"3",placeholder:"rd://...  (or raahdaro://...)",autocomplete:"off",spellcheck:"false"});
        const errBox=el("div",{class:"inline-error hidden",role:"alert"});
        const body=el("div",{class:"stack-gap"},
          el("small",{text:txt("Paste a trusted rd:// profile link or legacy raahdaro:// link. Review ports before saving.","لینک معتبر rd:// یا raahdaro:// را وارد کنید. پیش از ذخیره پورت‌ها را بررسی کنید.")}),
          ta,errBox);
        const applyBtn=managedButton("mg-import-apply",txt("Import","ورود و بررسی"),async()=>{
          const raw=ta.value.trim();
          if(!raw)return;
          errBox.classList.add("hidden");
          if(raw.startsWith("rd://") && !node){
            applyBtn.disabled=true;
            try{
              const next=await apiPost("/api/v1/tunnels/link/apply",{link:raw});
              closeModal();
              ++epoch;draw(next,node);
              toast(txt("Profile imported from rd:// link","پروفایل از لینک rd:// وارد شد"),"ok");
            }catch(e){errBox.textContent=e.message||String(e);errBox.classList.remove("hidden");}
            finally{applyBtn.disabled=false;}
          }else{
            try{
              const parsed=peerProfile(raw,view);
              closeModal();
              editor(view,node,null,ev.currentTarget,parsed);
            }catch(e){errBox.textContent=e.message||String(e);errBox.classList.remove("hidden");}
          }
        },true);
        openModal(txt("Import setup link","ورود لینک راه‌اندازی"),body,[managedButton(null,txt("Cancel","انصراف"),closeModal),applyBtn],ev.currentTarget);
      }));
      if(node){
        const btn=managedButton("mg-test",txt("Test both directions","تست خودکار دوطرفه"),()=>startTest(node));
        btn.disabled=running||!view.can_test;
        if(!view.can_test)btn.title=txt("Enable test permission and ports on both nodes","مجوز و پورت تست باید روی هر دو گره تنظیم شود");
        header.append(managedButton("mg-history",txt("24h history","تاریخچهٔ ۲۴ ساعته"),async()=>{
          try{
            const {job}=await request({action:"history",node});
            if(selected!==node||running)return;
            reports.textContent=txt("Last 24h","۲۴ ساعت اخیر")+" · "+node+" · "+(job.best||"—");
            for(const r of job.rows||[])reports.append(el("div",{dir:"ltr",text:fmtDateTime(r.at)+" · "+r.direction+" · "+r.protocol+" · "+(r.passed?"↑ "+r.up+" ↓ "+r.down+" Mbps":"—")+" · RTT "+r.rtt+" ms · "+r.loss+"%"}));
          }catch(e){fail(e);}
        }),btn);
      }
      body.append(el("small",{text:txt("Selected node","گره مقصد")+" · "+view.id+(view.writable?"":txt(" · read only"," · فقط خواندنی"))}));
      if(!(view.profiles||[]).length)body.append(el("div",{text:txt("No profiles on this node.","این گره هنوز تونلی ندارد.")}));
      for(const p of view.profiles||[]){
        const live=(view.status||[]).find(v=>v.name===p.Name);
        const line=el("div",{class:"mg-row"});
        const modeTag=p.Mode==="l3"?"L3 TUN":"L4";
        const meta=[p.Direction,modeTag,p.WireProfile||null,p.Endpoint].filter(Boolean).join(" · ");
        line.append(el("div",null,el("strong",{text:p.Name}),el("small",{dir:"ltr",class:"mg-endpoint mono",text:meta})),
          el("span",{class:"badge "+(live&&live.state==="UP"?"badge-ok":live&&live.state==="LIMIT_REACHED"?"badge-bad":"badge-muted"),text:live?live.state:"—"}));
        line.firstChild.append(profileQuota({...live,quota_gb:p.QuotaGB||0}));
        if(!node){
          line.append(managedButton(null,txt("rd://","لینک rd://"),async ev=>{
            try{
              const res=await apiGet("/api/v1/tunnels/link?name="+encodeURIComponent(p.Name));
              const ta=el("textarea",{class:"input mono ltr-val",rows:"3",readonly:""});
              ta.readOnly=true; ta.value=(res&&res.link)||"";
              const copyBtn=managedButton(null,txt("Copy link","کپی لینک"),()=>copyToClipboard(ta.value,copyBtn,txt("Copied","کپی شد")),true);
              openModal(txt("Setup link (rd://)","لینک راه‌اندازی (rd://)")+" · "+p.Name,el("div",{class:"stack-gap"},ta),
                [managedButton(null,txt("Close","بستن"),closeModal),copyBtn],ev.currentTarget);
            }catch(e){toast(e.message||String(e),"bad");}
          }));
        }
        if(view.writable){
          line.append(managedButton(null,txt("Edit","ویرایش"),ev=>editor(view,node,p,ev.currentTarget)),
            managedButton(null,p.Enabled===false?txt("Start","روشن"):txt("Stop","خاموش"),ev=>{
              const b=ev.currentTarget;
              openConfirmModal({
                title:p.Name,
                message:(p.Enabled===false?txt("Start tunnel?","تونل روشن شود؟"):txt("Stop and disconnect sessions?","تونل خاموش شود؟ اتصال‌های این تونل قطع می‌شوند."))+" "+p.Name,
                confirmLabel:p.Enabled===false?txt("Start","روشن"):txt("Stop","خاموش"),
                btnClass:p.Enabled===false?"btn-primary":"btn-danger",
                trigger:b,
                onConfirm:()=>{
                  b.disabled=true;
                  save(view,node,p.Name,{...p,Enabled:p.Enabled===false}).catch(fail).finally(()=>{b.disabled=false;});
                }
              });
            }));
        }
        body.append(line);
      }
    }
    async function save(view,node,original,profile){
      const next=await request({action:"save",node,revision:view.revision,original,profile});
      if(selected===node && body.isConnected){
        ++epoch;draw(next,node);
        note.textContent=txt("Saved. Refresh after 5 seconds to check live state.","ذخیره شد. برای بررسی وضعیت اجرا، ۵ ثانیه بعد تازه‌سازی کنید.");
        const seq=epoch;
        setTimeout(()=>{if(body.isConnected&&seq===epoch)load(node);},5500);
      }
    }
    async function startTest(node){
      if(running||!confirm(txt("Run a temporary test from both ends?","تست موقت از هر دو سمت شروع شود؟")+" "+node))return;
      running=true;
      if($("mg-test"))$("mg-test").disabled=true;
      try{
        let response=await request({action:"test",node});
        while(reports.isConnected){
          const j=response.job;
          if(!j||j.node!==node)throw Error(txt("Job unavailable","نتیجهٔ تست در دسترس نیست"));
          if(j.error)throw Error(j.error);
          reports.textContent=node+" · "+j.phase+" · "+j.percent+"%";
          if(j.done){
            reports.append(el("strong",{text:txt("Best measured","بهترین نتیجه")+" · "+(j.best||"—")}));
            for(const r of j.rows||[])reports.append(el("div",{dir:"ltr",text:fmtDateTime(r.at)+" · "+r.direction+" · "+r.protocol+" · "+(r.passed ? "↑ "+r.up+" ↓ "+r.down+" Mbps":"—")}));
            break;
          }
          await new Promise(resolve=>setTimeout(resolve,1200));
          if(!reports.isConnected)return;
          response=await request({action:"job"});
        }
      }catch(e){reports.textContent=e.message||String(e);}
      finally{running=false;if($("mg-test"))$("mg-test").disabled=false;}
    }
    function editor(view,node,prior,trigger,imported){
      const p=prior||imported||{Direction:"direct",Peer:(view.peers||[])[0],Enabled:false};
      const fine=p.Fine||{};
      const form=el("form",{id:"mg-form",class:"mg-form"});
      const msg=el("div",{role:"alert",class:"mg-error"});
      const fields={};
      function field(root,key,title,v,options,required=false){
        const attrs={class:"input",id:"mg-"+key,dir:key==="Name"?"auto":"ltr"};
        const n=el(options?"select":"input",attrs);
        if(options) for(const value of options)n.add(new Option(value,value));
        n.required=required;
        if(v!=null)n.value=v;
        if(!required&&!options){n.type="number";n.min="0";n.step=["QuotaGB","MaxMbps"].includes(key)?"any":"1";}
        root.append(el("label",null,el("span",{text:title}),n));
        fields[key]=n;
        return n;
      }
      form.append(el("bdi",{class:"mg-full",text:txt("Destination","گره مقصد")+" · "+view.id}));
      field(form,"Name",txt("Name","نام تونل"),p.Name,null,true);
      field(form,"Peer",txt("Paired peer","همتای جفت‌شده"),p.Peer,view.peers||[],true);
      field(form,"Direction",txt("Direction","جهت"),p.Direction,["direct","reverse"]);
      field(form,"Mode",txt("Tunnel mode","حالت تونل"),p.Mode||"l4",["l4","l3"]);
      field(form,"Endpoint",txt("Endpoint","نشانی اتصال"),p.Endpoint,null,true).placeholder="tcp-tls://IP:port";
      field(form,"Preset",txt("Preset","پروفایل عملکرد"),p.Preset||"balance",["balance","turbo","aggressive","throughput"]);
      field(form,"WireProfile",txt("Wire profile","پروفایل بسته‌بندی"),p.WireProfile||"",["","udp","fake-tcp"]);
      field(form,"MTU","MTU (0 = auto)",p.MTU||0);
      field(form,"BrutalMbps","Brutal Mbps",p.BrutalMbps||0);
      field(form,"FECGroup","FEC Group",p.FECGroup||0);
      field(form,"TunName","TUN Name (L3)",p.TunName||"").type="text";
      field(form,"TunCIDR","TUN CIDR (L3)",p.TunCIDR||"").type="text";
      field(form,"PeerCIDR","Peer CIDR (L3)",p.PeerCIDR||"").type="text";
      field(form,"MaxConns",txt("Connection cap","سقف اتصال"),p.MaxConns||0);
      field(form,"QuotaGB",txt("Traffic quota · GB (0 = unlimited)","سهمیهٔ گیگابایت (۰ نامحدود)"),p.QuotaGB||0);
      field(form,"MaxMbps",txt("Speed cap · Mbps","سقف سرعت · Mbps"),p.MaxMbps||0);
      field(form,"MSS","TCP MSS",p.MSS||0);
      const flags=el("div",{class:"mg-full mg-flags"});
      for(const [key,title] of [["Enabled",txt("Enabled","فعال")],["CarryUDP",txt("Include UDP","انتقال UDP")]]){
        const check=el("input",{type:"checkbox",id:"mg-"+key});
        check.checked=key==="Enabled"?p.Enabled!==false:!!p.CarryUDP;
        fields[key]=check;flags.append(el("label",null,check,title));
      }
      form.append(flags);
      const advanced=el("details",{class:"mg-full"},el("summary",{text:txt("Fine tune","تنظیمات پیشرفته")}));
      const extra=el("div",{class:"mg-form"});
      field(extra,"Pool","Pool",fine.Pool||0);
      field(extra,"Buffers",txt("Buffers","بافر"),fine.Buffers||"",["","balanced","high-throughput","low-latency"]);
      field(extra,"FEC","FEC",fine.FEC||0);
      field(extra,"Brutal","Brutal Mbps",fine.Brutal||0);
      advanced.append(extra);form.append(advanced);
      const mappings=el("div",{class:"mg-full"});
      const entries=[];
      function mapping(m){
        const row=el("div",{class:"mg-mapping"});
        const n=entries.length;
        const a=field(row,"Listen"+n,txt("Listen","ورودی"),m.Listen,null,true);
        const b=field(row,"Target"+n,txt("Target","مقصد"),m.Target,null,true);
        const c=field(row,"Proxy"+n,"PROXY",m.Proxy||"off",["off","v1","v2"]);
        row.append(managedButton(null,txt("Remove","حذف"),()=>row.remove()));
        entries.push({row,a,b,c});mappings.append(row);
      }
      form.append(mappings,managedButton("mg-add",txt("Add mapping","افزودن نگاشت"),()=>mapping({})));
      for(const m of p.Mappings||[])mapping(m);
      form.append(msg);
      const submit=managedButton("mg-save",txt("Save on selected node","ذخیره روی گره مقصد"),()=>form.requestSubmit(),true);
      function collect(){
        const value=k=>fields[k].value.trim();
        const n=k=>Number(value(k));
        const profile={...p,Name:value("Name"),Peer:value("Peer"),Endpoint:value("Endpoint"),Direction:value("Direction"),Mode:value("Mode"),WireProfile:value("WireProfile"),MTU:n("MTU"),BrutalMbps:n("BrutalMbps"),FECGroup:n("FECGroup"),TunName:value("TunName"),TunCIDR:value("TunCIDR"),PeerCIDR:value("PeerCIDR"),Preset:value("Preset"),Enabled:fields.Enabled.checked,CarryUDP:fields.CarryUDP.checked,MaxConns:n("MaxConns"),QuotaGB:n("QuotaGB"),MaxMbps:n("MaxMbps"),MSS:n("MSS"),
          Fine:{Pool:n("Pool"),Buffers:value("Buffers"),FEC:n("FEC"),Brutal:n("Brutal")},
          Mappings:entries.filter(v=>v.row.isConnected).map(v=>({Listen:v.a.value.trim(),Target:v.b.value.trim(),Proxy:v.c.value}))};
        return profile;
      }
      let step=0;
      const stages=[txt("Role","نقش"),txt("Direction","جهت"),txt("Protocol","پروتکل"),txt("Ports","پورت‌ها"),txt("Preset","پروفایل"),txt("Summary","خلاصه")];
      const wizard=!prior&&!imported;
      const bar=el("div",{class:"mg-full rd-steps"});
      const summary=el("section",{class:"mg-full rd-summary"});
      const extras=el("div",{class:"mg-full rd-templates"});
      const role=field(form,"Role",txt("Role of selected node","نقش گره انتخاب‌شده"),"Dialer",["Dialer","Listener"]);
      role.options[0].text=txt("Dialer","شروع‌کننده اتصال");role.options[1].text=txt("Listener","پذیرنده اتصال");
      const proto=field(form,"Protocol",txt("Protocol","پروتکل"),"tcp-tls",["tcp-tls","wss-tls","quic","h2-tls","split-http","udp-obfs","wg-udp","asymmetric-quic","dnstt","icmp"]);
      role.onchange=()=>fields.Direction.value=role.value==="Listener"?"reverse":"direct";
      fields.Direction.onchange=()=>role.value=fields.Direction.value==="direct"?"Dialer":"Listener";
      proto.onchange=()=>fields.Endpoint.value=proto.value+"://"+fields.Endpoint.value.replace(/^[\w-]+:\/\//,"");
      fields.Endpoint.onchange=()=>{
        if(!wizard)return;
        const v=fields.Endpoint.value.trim();
        if(!v.includes("://")){proto.onchange();return;}
        const scheme=v.split("://")[0];
        if([...proto.options].some(o=>o.value===scheme))proto.value=scheme;
      };
      const hint=el("small",{class:"mg-full",role:"status"});
      let dnsRow;
      for(const [title,scheme,preset,reverse,udp,dns] of [
        [txt("CDN Download","دانلود CDN"),"wss-tls","throughput",false,false],
        [txt("Low-Ping Gaming","بازی کم‌تأخیر"),"quic","turbo",false,true],
        [txt("Strict-Network Reverse","معکوس در شبکه محدود"),"tcp-tls","balance",true,false],
        [txt("Emergency DNS","DNS اضطراری"),"tcp-tls","balance",false,true,true]]){
        const b=managedButton(null,title,()=>{
          if(dnsRow){dnsRow.remove();dnsRow=null;}
          if(dns){
            mapping({Listen:"127.0.0.1:1053",Target:"127.0.0.1:53",Proxy:"off"});
            dnsRow=entries.at(-1).row;
          }
          proto.value=scheme;proto.onchange();fields.Preset.value=preset;fields.Direction.value=reverse?"reverse":"direct";fields.Direction.onchange();fields.CarryUDP.checked=udp;
          for(const t of extras.children)t.setAttribute("aria-pressed",String(t===b));
          hint.textContent=dns?txt("DNS over the selected tunnel. Check the peer resolver on port 53.","انتقال درخواست DNS داخل تونل انتخابی. پورت ۵۳ حل‌کنندهٔ مقابل را بررسی کنید."):title+" · "+scheme+" · "+preset;
        });
        extras.append(b);
      }
      extras.append(el("small",{text:txt("Emergency DNS forwarding · DNSTT and ICMP Echo are opt-in emergency carriers","انتقال DNS اضطراری · حامل‌های DNSTT و ICMP Echo به صورت اختیاری در دسترس هستند")}));
      form.prepend(bar);form.append(extras,hint,summary);
      const group=(...names)=>names.map(n=>fields[n].closest("label"));
      const parts=[[...group("Name","Peer","Role","Mode"),extras,hint],group("Direction"),group("Protocol","WireProfile"),[...group("Endpoint","TunName","TunCIDR","PeerCIDR"),mappings,form.querySelector("#mg-add")],[...group("Preset","MaxConns","MaxMbps","QuotaGB","MSS","MTU","BrutalMbps","FECGroup"),advanced,flags],[summary]];
      const prev=managedButton("mg-prev",txt("Back","قبلی"),()=>show(step-1));
      const next=managedButton("mg-next",txt("Next","بعدی"),()=>form.requestSubmit(),true);
      function review(){
        const q=collect(); clearEl(summary);
        const link=el("textarea",{readonly:"",dir:"ltr","aria-label":"Setup link"});
        link.readOnly=true;
        const refresh=()=>link.value=profileLink(view.id,collect());
        refresh();
        summary.append(el("strong",{text:q.Name+" · "+q.Direction+" · "+q.Preset}),
          el("bdi",{text:q.Endpoint+" · "+(q.Enabled?"ON":"OFF")}),
          profileQuota({quota_gb:q.QuotaGB}),el("small",{text:txt("Peer","همتا")+" · "+q.Peer}),
          ...q.Mappings.map(m=>el("bdi",{dir:"ltr",text:m.Listen+" → "+m.Target+" · "+m.Proxy})),
          el("small",{text:txt("Private configuration. Peer imports disabled with opposite direction. Verify bind addresses and ports.","تنظیمات خصوصی است. سمت مقابل با جهت مکمل و حالت خاموش وارد می‌شود. نشانی و پورت‌ها را بررسی کنید.")}),
          link,managedButton("mg-copy",txt("Copy setup link","کپی لینک راه‌اندازی"),async ev=>{
            const b=ev.currentTarget;refresh();
            try{await navigator.clipboard.writeText(link.value);b.textContent=txt("Copied","کپی شد");}catch{link.focus();link.select();}
          }));
      }
      function show(i){
        step=i;prev.hidden=!wizard||i===0;next.hidden=!wizard||i===5;submit.hidden=wizard&&i<5;submit.disabled=submit.hidden;
        bar.hidden=!wizard;
        if(wizard){
          bar.textContent=stages[i]+"  ·  "+(i+1)+txt(" of 6"," از ۶");
          for(const [j,part] of parts.entries())for(const f of part)f.hidden=j!==i;
          if(i===3&&!fields.Endpoint.value)proto.onchange();
          if(i===5)review();
        }else{
          for(const f of [...group("Role","Protocol"),extras,hint])f.hidden=true;
          review();
        }
      }
      if(imported)msg.textContent=txt("Review all imported addresses. Nothing saved yet.","همهٔ نشانی‌های واردشده را بررسی کنید. هنوز ذخیره نشده است.");
      if(!wizard){form.addEventListener("input",()=>review());form.addEventListener("click",e=>{if(e.target.closest("button")&&!e.target.closest(".rd-summary"))review();});}
      show(0);
      form.noValidate=true;
      form.onsubmit=async ev=>{
        ev.preventDefault();
        for(const f of form.querySelectorAll("select,input")){
          if(f.closest("[hidden]"))continue;
          if(!f.checkValidity()){if(advanced.contains(f))advanced.open=true;f.reportValidity();return;}
        }
        if(wizard&&step===3&&!/^[\w-]+:\/\/(\[[^\]]+\]|[^:/\s]+):\d{1,5}(\/.*)?$/.test(fields.Endpoint.value)){msg.textContent=txt("Enter host and port","نشانی و پورت را وارد کنید");return;}
        msg.textContent="";
        if(wizard&&step<5){show(step+1);return;}
        if(submit.disabled)return;
        const profile=collect();
        if(prior){
          const keys=[["Name","Name"],["Direction","Direction"],["Endpoint","Endpoint"],["Mode","Mode"],["WireProfile","WireProfile"],["Preset","Preset"],["QuotaGB","Quota (GB)"],["MaxMbps","Max Mbps"],["MaxConns","Max Conns"],["MSS","TCP MSS"],["MTU","MTU"],["TunName","TUN Name"],["TunCIDR","TUN CIDR"],["PeerCIDR","Peer CIDR"],["CarryUDP","Carry UDP"],["Enabled","Enabled"]];
          const diffs=keys.filter(([k])=>String(prior[k]??"")!==String(profile[k]??""));
          const body=el("div",{class:"rd-diff-wrap"});
          const tbl=el("table",{class:"rd-diff-tbl"});
          tbl.append(el("thead",null,el("tr",null,el("th",{text:txt("Field","فیلد")}),el("th",{text:txt("Before","قبل")}),el("th",{text:txt("After","بعد")}))));
          const tb=el("tbody");
          if(diffs.length===0){tb.append(el("tr",null,el("td",{colspan:"3",text:txt("No field changes detected.","تغییری در فیلدها یافت نشد.")})));}
          else{for(const [k,label] of diffs){tb.append(el("tr",null,el("td",{text:label}),el("td",{class:"mono ltr-val",text:String(prior[k]??"—")}),el("td",{class:"mono ltr-val rd-diff-new",text:String(profile[k]??"—")})));}}
          tbl.append(tb);
          body.append(el("p",{text:txt("Review changes before applying to the live tunnel.","قبل از اعمال روی تونل فعال، تغییرات را بررسی کنید.")}),tbl);
          const confirmBtn=managedButton("mg-diff-confirm",txt("Confirm & Apply","تأیید و اعمال"),async()=>{
            confirmBtn.disabled=true;
            try{await save(view,node,prior.Name,profile);closeModal();}
            catch(e){confirmBtn.disabled=false;toast(e.message||String(e),"bad");}
          },true);
          openModal(txt("Review Changes","بررسی تغییرات"),body,[managedButton(null,txt("Back","بازگشت"),closeModal),confirmBtn],submit,{wide:true});
          return;
        }
        submit.disabled=true;
        try{await save(view,node,"",profile);if(form.isConnected)closeModal();}
        catch(e){msg.textContent=e.message||String(e);msg.scrollIntoView({block:"nearest"});}
        finally{submit.disabled=false;}
      };
      openModal(prior?txt("Edit tunnel","ویرایش تونل"):txt("New tunnel","ساخت تونل"),form,[managedButton(null,txt("Cancel","انصراف"),closeModal),prev,next,submit],trigger,{wide:true});
      if(imported&&imported._winner){
        if(imported._winner.protocol)proto.value=imported._winner.protocol;
        if(imported._winner.direction)fields.Direction.value=imported._winner.direction;
        if(imported._winner.preset)fields.Preset.value=imported._winner.preset;
        if(imported._winner.tcp_mss_clamp)fields.MSS.value=String(imported._winner.tcp_mss_clamp);
      }
    }
    window.rdOpenWinnerTunnel=function(winner){
      const pref={Name:"winner-"+(winner.protocol||"tcp"),Direction:winner.direction||"reverse",Endpoint:(winner.protocol||"tcp-tls")+"://0.0.0.0:19443",Preset:winner.preset||"balance",MSS:winner.tcp_mss_clamp||0,Enabled:true,CarryUDP:true,_winner:winner};
      const target=selected||localID||"";
      const v={id:target,profiles:[],revision:""};
      openEditor(v,target,null,null,pref);
    };
  }
