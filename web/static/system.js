export async function system({api,apiURL,h,fa,field,pair,fmtBytes,pillClass,action,toast,renderSettings},box){
  const root="/api/v1/system/";
  const note=text=>h("div",{class:"muted",text});
  const title=text=>h("strong",{class:"tc-name",text});
  const row=(...items)=>h("div",{class:"btn-row"},items);
  const stack=(...items)=>h("div",{class:"form-stack"},items);
  const card=(...items)=>h("section",{class:"tunnel-card"},...items);
  const badge=(text,kind)=>h("span",{class:"pill pill-"+kind,text});
  const stat=(label,value)=>h("div",{class:"tc-stat"},h("span",{text:label}),h("b",{dir:"ltr",text:value||"—"}));
  const secret=()=>h("input",{class:"input",type:"password",autocomplete:"new-password",required:true,maxlength:1024});
  const [info,status]=await Promise.all([api(root+"overview"),api("/api/v1/status").catch(()=>null)]);
  if(!info?.services || typeof info.services!=="object"){
    box.replaceChildren(note(fa("اطلاعات سیستم در دسترس نیست.","System information unavailable.")),action(fa("تازه‌سازی","Refresh"),renderSettings,"ghost",false));
    return;
  }
  const stats=h("div",{class:"tc-stats"},
    stat(fa("سیستم عامل","Platform"),info.platform),stat(fa("پردازندهٔ منطقی","Logical CPUs"),info.cpus),
    stat(fa("نسخهٔ پنل","Panel version"),info.panel_version),stat(fa("نسخهٔ دیمون","Daemon version"),status?.version));
  const states={active:"فعال",inactive:"غیرفعال",activating:"در حال شروع",deactivating:"در حال توقف",failed:"خطا",unknown:"نامشخص"};
  const serviceRows=Object.entries(info.services).map(([unit,state])=>
    h("div",{class:"tc-head"},h("code",{dir:"ltr",text:unit}),
      badge(fa(states[state]||state,state==="unknown"?"Unknown":state),state==="active"?"ok":state==="failed"?"fail":"warn")));
  const overview=pair(card(row(title(fa("مشخصات گره","Node")),
    badge(status?.daemon_running?fa("دیمون فعال","Daemon running"):status?.daemon_running===false?fa("دیمون متوقف","Daemon stopped"):fa("وضعیت نامشخص","Status unknown"),status?.daemon_running?"ok":"warn")),stats),
    card(row(title(fa("سرویس‌ها","Services")),action(fa("تازه‌سازی","Refresh"),renderSettings,"ghost",false)),serviceRows));
  const result=h("div",{class:"form-stack",role:"status"});
  let busy=false;
  const create=action(fa("ساخت و دانلود","Create and download"),()=>run(true));
  const preview=action(fa("بررسی و پیش‌نمایش","Verify and preview"),()=>run(false),"ghost");
  const key=secret(),repeat=secret(),password=secret(),unlock=secret();
  password.autocomplete="current-password";
  const file=h("input",{type:"file",hidden:true,accept:".rdbak,.enc,.bin,application/octet-stream"});
  const choose=action(fa("انتخاب فایل بکاپ","Select backup"),()=>file.click(),"ghost");
  const selected=note(fa("فایلی انتخاب نشده","No file selected"));
  selected.dir="auto";
  selected.setAttribute("role","status");
  file.addEventListener("change",()=>{
    selected.textContent=file.files[0]?.name||fa("فایلی انتخاب نشده","No file selected");
    result.replaceChildren();
  });
  const panels=pair(
    card(row(title(fa("بکاپ رمزنگاری‌شده","Encrypted backup")),badge("AES-256-GCM","ok")),
      note(fa("شامل کلید خصوصی و تنظیمات گره است. رمز را جداگانه نگه دارید.","Includes private keys and node settings. Keep the passphrase separately.")),
      info.identity?stack(field(fa("رمز بکاپ · حداقل ۱۲ کاراکتر","Passphrase · 12+ characters"),key),
        field(fa("تکرار رمز بکاپ","Repeat passphrase"),repeat),
        info.needs_password&&field(fa("رمز فعلی پنل","Current panel password"),password),create):
        note(fa("هویت گره کامل نیست. امکان ساخت بکاپ وجود ندارد.","Export requires a complete node identity."))),
    card(title(fa("پیش‌نمایش بازیابی","Restore preview")),
      note(fa("فایل رمزنگاری‌شده تا ۶۴ مگابایت. هیچ فایلی جایگزین نمی‌شود.","Encrypted file up to 64 MiB. Nothing will be restored.")),
      file,choose,selected,field(fa("رمز این فایل","File passphrase"),unlock),preview));
  async function run(exporting){
    if(busy) return;
    const fail=text=>result.replaceChildren(h("div",{class:"form-err",text}));
    const body=new FormData();
    const headers={"X-RD-Archive":"1"};
    if(exporting){
      if([...key.value.trim()].length<12) return fail(fa("رمز بکاپ حداقل ۱۲ کاراکتر باشد.","Use at least 12 characters."));
      if(key.value!==repeat.value) return fail(fa("رمزهای بکاپ یکسان نیستند.","Passphrases do not match."));
      if(info.needs_password&&!password.reportValidity()) return;
      headers["Content-Type"]="application/json";
    }else{
      if(!file.files.length) return fail(fa("فایل بکاپ را انتخاب کنید.","Choose a backup file."));
      if(!unlock.reportValidity()) return;
      if(file.files[0].size>64*1024*1024) return fail(fa("فایل بزرگ‌تر از ۶۴ مگابایت است.","File exceeds 64 MiB."));
      body.append("passphrase",unlock.value);
      body.append("archive",file.files[0]);
    }
    busy=true;
    create.disabled=preview.disabled=file.disabled=true;
    result.replaceChildren(note(exporting?fa("در حال رمزنگاری…","Encrypting…"):fa("در حال بررسی…","Verifying…")));
    try{
      const response=await fetch(apiURL(root+(exporting?"backup":"preview")),{method:"POST",headers,
        body:exporting?JSON.stringify({passphrase:key.value,password:password.value}):body});
      if(!response.ok){
        if(response.status===401) return location.reload();
        if(response.status===403) return fail(fa("رمز پنل و مجوز دسترسی را بررسی کنید.","Check panel password and permissions."));
        if([429,409].includes(response.status)) return fail(fa("کمی بعد دوباره امتحان کنید.","Please retry later."));
        return fail(exporting?fa("ساخت بکاپ ناموفق بود. فضای دیسک و فایل‌های گره را بررسی کنید.","Export failed. Check disk space and node files."):
          fa("فایل رمزنگاری‌شده یا رمز آن معتبر نیست.","Invalid encrypted archive or passphrase."));
      }
      if(exporting){
        const blob=await response.blob();
        const digest=Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256",await blob.arrayBuffer())),b=>b.toString(16).padStart(2,"0")).join("");
        if(digest!==response.headers.get("X-Archive-SHA256")) return fail(fa("بررسی صحت دانلود شکست خورد.","Download checksum mismatch."));
        const url=URL.createObjectURL(blob);
        const a=h("a",{href:url,download:"raah-daro-"+new Date().toISOString().replace(/[:.]/g,"-")+".rdbak"});
        a.click();
        setTimeout(()=>URL.revokeObjectURL(url),30000);
        result.replaceChildren(card(title(fa("صحت دانلود تأیید شد","Download verified")+" · "+fmtBytes(blob.size)),h("code",{dir:"ltr",text:"SHA-256 "+digest})));
        key.value=repeat.value="";
      }else{
        const data=await response.json();
        const names={add:fa("افزودن","Add"),replace:fa("جایگزینی","Replace"),blocked:fa("مسدود","Blocked")};
        const foreign=data.node_id&&status?.node_id&&data.node_id!==status.node_id;
        result.replaceChildren(card(row(title(fa("صحت آرشیو تأیید شد","Archive verified")),badge(fa("فقط پیش‌نمایش","Preview only"),"ok")),
          row(note(new Date(data.created_at).toLocaleString(fa("fa-IR","en-GB"))),badge(data.files.length+fa(" فایل"," files"),"info")),
          h("code",{dir:"ltr",text:[data.node_id,data.role].filter(Boolean).join(" · ")}),
          foreign&&h("div",{class:"form-err",text:fa("شناسهٔ گره با گره فعلی متفاوت است.","This archive belongs to another node.")}),
          data.files.map(f=>h("div",{class:"tc-head"},h("code",{dir:"ltr",text:f.name}),row(h("span",{class:"muted",dir:"ltr",text:fmtBytes(f.size)}),badge(names[f.action],f.action==="add"?"ok":f.action==="replace"?"warn":"fail"))))));
      }
    }catch{fail(fa("عملیات کامل نشد. اتصال پنل را بررسی کنید.","Operation interrupted. Check the panel connection."));}
    finally{busy=false;password.value=unlock.value="";create.disabled=preview.disabled=file.disabled=false;}
  }
  const reason=!info.controls?fa("برای بکاپ به دسترسی مدیریتی نیاز دارید.","Backups require management access."):
    !info.storage?fa("پوشهٔ داده تنظیم نشده است.","Data directory unavailable."):
    !window.isSecureContext?fa("برای بکاپ از HTTPS یا localhost استفاده کنید.","Open via HTTPS or localhost for backups."):"";
  const advanced=h("details",{},h("summary",{text:fa("ابزارهای سیستم","System tools")}));
  const updates=card();
  box.replaceChildren(stack(overview,updates,reason?note(reason):panels,result,advanced));
  import("./rollout.js").then(m=>m.center({api,h,fa,field,pair,action,info},updates))
    .catch(()=>updates.replaceChildren(note(fa("مرکز به‌روزرسانی در دسترس نیست.","Update center unavailable."))));
  let capRow = note(fa("وضعیت CAP_NET_RAW در دسترس نیست.","CAP_NET_RAW status unavailable."));
  try {
    const cap = await api("/api/v1/system/capabilities");
    capRow = h("div", { class: "btn-row" },
      h("span", { class: pillClass(cap.enabled ? "ok" : "warn"), text: "CAP_NET_RAW · " + (cap.enabled ? fa("فعال","Enabled") : fa("در دسترس نیست","Missing")) }),
      action(fa("فعال‌سازی CAP_NET_RAW","Enable CAP_NET_RAW"), async () => {
        try {
          const result=await api("/api/v1/system/capabilities", { method: "POST", body: {} });
          if(result.enabled) toast(fa("CAP_NET_RAW فعال شد.","CAP_NET_RAW enabled"));
          else toast(fa("فعال‌سازی CAP_NET_RAW تأیید نشد.","CAP_NET_RAW activation unconfirmed."),"err");
          renderSettings();
        } catch (e) { toast(e.message, "err"); }
      }, "amber btn-sm")
    );
  } catch (_) {}
  advanced.append(capRow,...["sudo bash scripts/tune-linux-tunnel.sh","sudo journalctl -u raah-daro -n 50 --no-pager"].map(text=>h("div",{class:"code-box",text})));
}
