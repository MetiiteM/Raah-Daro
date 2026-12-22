// The daemon returns Go field names. Also accept lower-case status keys.
export async function proxy({api,fa,h,field,pair,action,input,select,applyControlPermission,renderSettings,t},box) {
  const note=text=>h("div",{class:"muted",text});
  const row=(...items)=>h("div",{class:"btn-row"},...items);
  const refresh=action(t("refresh"),renderSettings,"ghost",false);
  const label=fa("پروکسی محلی","Local proxy");
  const path="/api/v1/proxy";
  box.replaceChildren(note(fa("در حال بررسی پروکسی…","Checking proxy status…")));
  let enabled,auth,kind,bind;
  try {
    const s=await api(path+"/status",{signal:AbortSignal.timeout(10000)});
    enabled=s.enabled??s.Enabled;
    auth=s.auth??s.Auth;
    kind=s.kind??s.Kind;
    bind=s.bind??s.Bind;
    if(typeof enabled!=="boolean" || (enabled&&(!kind||!bind))) throw Error();
  } catch {
    box.replaceChildren(row(h("strong",{text:label}),refresh),
      h("p",{role:"alert",class:"form-err",text:fa("وضعیت پروکسی در دسترس نیست. اتصال دیمون را بررسی کنید.","Proxy status unavailable. Check the daemon connection.")}));
    return;
  }

  const panel=h("section",{class:"tunnel-card"},
    row(h("strong",{class:"tc-name",text:label}),
      h("span",{class:"pill "+(enabled?"pill-ok":"pill-info"),text:enabled?fa("فعال","Running"):fa("متوقف","Stopped")}),refresh));
  const protocol=fa("پروتکل","Protocol");
  const address=fa("نشانی محلی و پورت","Local address and port");
  let protocolInput,bindInput;
  if(enabled){
    const stat=(text,value)=>h("div",{class:"tc-stat"},h("span",{text}),h("bdi",{dir:"ltr",text:value}));
    panel.append(pair(stat(protocol,String(kind).toUpperCase()),stat(address,bind)),
      note(auth===true?fa("احراز هویت فعال است. برای راه‌اندازی دوباره با رمز از ترمینال استفاده کنید.","Authentication enabled. Use the terminal to restart with credentials."):
        auth===false?fa("احراز هویت غیرفعال است.","Authentication disabled."):fa("وضعیت احراز هویت نامشخص است.","Authentication status unknown.")));
  } else {
    protocolInput=select(["socks5","http"],kind);
    bindInput=input(bind||"127.0.0.1:1080");
    for(const control of [protocolInput,bindInput]){
      control.dataset.control="";
      applyControlPermission(control);
    }
    panel.append(pair(field(protocol,protocolInput),field(address,bindInput)),
      note(fa("فقط نشانی محلی مجاز است. پروکسی از پنل بدون رمز فعال می‌شود.","Use a loopback IP only. Starting from the panel does not set a password.")));
  }
  const feedback=h("div",{role:"status"});
  const toggle=action(enabled?t("disable"):fa("فعال‌سازی","Start"),async()=>{
    if(toggle.disabled) return;
    if(enabled&&!confirm(auth!==false?
      fa("اتصال‌ها قطع می‌شوند و برای فعال‌سازی مجدد با رمز به ترمینال نیاز دارید. پروکسی متوقف شود؟","Stopping closes active connections. Restarting with credentials requires the terminal. Stop the proxy?"):
      fa("پروکسی و اتصال‌های فعال آن متوقف شوند؟","Stop the proxy and close its active connections?"))) return;
    if(!enabled&&!bindInput.reportValidity()) return;
    const body=enabled?{action:"disable"}:{action:"enable",kind:protocolInput.value,bind:bindInput.value.trim()};
    toggle.disabled=refresh.disabled=true;
    feedback.className="muted";
    feedback.textContent=fa("در حال اعمال تغییر…","Applying change…");
    try {
      await api(path,{method:"POST",body});
      if(box.isConnected) renderSettings();
    } catch(e) {
      feedback.className="form-err";
      feedback.textContent=fa("تغییر انجام نشد. وضعیت را دوباره بررسی کنید.","Change failed. Refresh the status and retry.")+" "+e.message;
      refresh.disabled=false;
      applyControlPermission(toggle);
    }
  },enabled?"danger":"amber");
  panel.append(row(toggle),feedback);
  box.replaceChildren(panel);
}
