export function setupTools({$,h,fa,t,action,field,openModal,closeModal,cancel,api,toast,copyText,pathFor,loadAll,openEditModal,applyControlPermission,stateProfile}){
  function connection(name,imported=false){
    const status=h("div",{class:"link-status",role:"status"});
    const message=h("strong",{text:fa("در انتظار اتصال","Waiting for connection")});
    const detail=h("p",{class:"muted"});
    const service=action(fa("تنظیم سرویس","Configure service"),()=>{
      if(!selected)return;
      closeModal();
      openEditModal(selected,true);
    },"ghost btn-sm");
    let selected;
    service.hidden=true;
    status.append(message,detail,service);
    async function tick(){
      if(!status.isConnected)return;
      try{
        await loadAll();
        if(!status.isConnected)return;
        const profile=stateProfile(name);
        const up=/^(UP|CONNECTED)$/i.test(profile?.state);
        message.textContent=up?fa("تونل متصل است","Tunnel connected"):fa("در انتظار اتصال","Waiting for connection");
        status.classList.toggle("linked",up);
        detail.textContent=up?[name,profile.protocol,profile.rtt>0?profile.rtt.toFixed(1)+" ms":""].filter(Boolean).join(" · "):
          profile?.reason||(imported?fa('لینک وارد شد. فعال بودن سرویس را در هر دو سمت بررسی کنید.','Link imported. Check that both services are running.'):fa("لینک را در پنل سمت مقابل وارد کنید و فعال بودن هر دو سرویس را بررسی کنید.","Import the link on the other server and check that both services are running."));
        selected=profile;
        service.hidden=!up||profile.mode==="l3";
        if(up)return;
      }catch{detail.textContent=fa("وضعیت در دسترس نیست.","Status unavailable.");}
      if(status.isConnected)setTimeout(tick,3000);
    }
    setTimeout(tick,100);
    return status;
  }
  function permission(box,label,note){
    return h("label",{class:"port-permission"},box,h("span",null,
      h("strong",{text:label}),h("small",{class:"muted",text:note})));
  }
  function openImportModal(){
    const accept=h("input",{type:"checkbox",autocomplete:"off"});
    const consent=permission(accept,
      fa("نگاشت‌های لینک روی این سرور هم فعال شوند","Also open the linked ports on this server"),
      fa("پیش‌فرض فقط اتصال تونل است. این گزینه ممکن است درگاه عمومی باز کند. تنها برای لینک مطمئن فعال کنید.","By default, only the tunnel is paired. Enable this only for a trusted link. It may open public ports."));
    const ta=h("textarea",{class:"input ltr-val",rows:"4",placeholder:"rd://...",spellcheck:"false",autocomplete:"off",required:true});
    const feedback=h("p",{role:"status",class:"muted"});
    const apply=action(t("apply"),async()=>{
      if(!ta.reportValidity()||apply.disabled)return;
      apply.disabled=true;
      feedback.textContent=fa("در حال جفت‌سازی…","Pairing…");
      try{
        const res=await api("/api/v1/tunnels/import",{method:"POST",body:{link:ta.value.trim(),role:"secondary",accept_mappings:accept.checked}});
        ta.value="";
        if(!apply.isConnected){await loadAll();return;}
        const name=res.profile?.name||res.profile?.Name;
        const hs=res.handshake||{};
        openModal(fa("نتیجهٔ جفت‌سازی","Pairing result"),[
          h("div",{class:"code-box",dir:"auto",text:[name,hs.code,hs.detail].filter(Boolean).join(" · ")}),
          name?connection(name,true):null
        ],[action(fa("بستن","Close"),closeModal,"ghost",false)]);
      }catch(e){feedback.textContent=e.message;applyControlPermission(apply);}
    });
    openModal(t("import_rd"),[field(fa("لینک راه‌اندازی","Setup link"),ta),consent,feedback],[cancel(),apply]);
  }
  async function openShareModal(name){
    const mirror=h("input",{type:"checkbox",autocomplete:"off"});
    const note=permission(mirror,
      fa("نگاشت‌های این سرور در لینک هم قرار بگیرند","Include this server’s port mappings in the link"),
      fa("در حالت عادی ورودی فقط اینجاست. با تغییر گزینه، لینک و کد جدید را دوباره کپی کنید.","Listeners stay here by default. After changing this option, copy the new link or scan the new QR code."));
    const content=h("div",{class:"share-content","aria-live":"polite"});
    let link="",cmd="";
    const copy=action(t("copy")+" rd://",()=>{if(link)copyText(link);},"ghost btn-sm",false);
    const terminal=action(fa("کپی دستور","Copy command"),()=>{if(cmd)copyText(cmd);},"amber",false);
    async function refresh(){
      link=cmd="";
      copy.disabled=terminal.disabled=mirror.disabled=true;
      content.replaceChildren(h("p",{class:"muted",text:fa("در حال آماده‌سازی…","Preparing setup link…")}));
      try{
        const data=await api(pathFor(name)+"/link"+(mirror.checked?"?include_mappings=true":""));
        if(!content.isConnected)return;
        if(!data?.link?.startsWith("rd://"))throw Error(fa("لینک معتبر دریافت نشد.","Invalid setup link."));
        link=data.link;
        cmd="sudo rd addtunnel '"+link+"'";
        content.replaceChildren(...[
          data.qr_data_uri?h("img",{class:"qr-img",src:data.qr_data_uri,alt:fa("کد اتصال","Setup QR code")}):null,
          h("div",{class:"code-box",dir:"ltr",text:data.link}),
          h("details",null,h("summary",{text:fa("دستور ترمینال","Terminal command")}),h("div",{class:"code-box",dir:"ltr",text:cmd}))
        ].filter(Boolean));
        copy.disabled=terminal.disabled=false;
      }catch(e){
        content.replaceChildren(h("p",{class:"form-err",text:e.message}),
          action(fa("تلاش دوباره","Try again"),refresh,"ghost btn-sm",false));
      }finally{mirror.disabled=false;}
    }
    mirror.addEventListener("change",refresh);
    openModal(t("share_qr")+" — "+name,[
      h("p",{text:fa("این لینک خصوصی را فقط در سرور دوم وارد کنید.","Import this private link only on your second server.")}),
      stateProfile(name)?.mappings?.length?note:null,connection(name),content
    ],[copy,terminal]);
    await refresh();
  }
  return {openShareModal,openImportModal};
}
