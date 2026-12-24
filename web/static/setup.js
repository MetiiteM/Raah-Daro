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
  function openImportModal(){
    const ta=h("textarea",{class:"input ltr-val",rows:"4",placeholder:"rd://...",spellcheck:"false",autocomplete:"off",required:true});
    const feedback=h("p",{role:"status",class:"muted"});
    const apply=action(t("apply"),async()=>{
      if(!ta.reportValidity()||apply.disabled)return;
      apply.disabled=true;
      feedback.textContent=fa("در حال جفت‌سازی…","Pairing…");
      try{
        const res=await api("/api/v1/tunnels/import",{method:"POST",body:{link:ta.value.trim(),role:"secondary"}});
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
    openModal(t("import_rd"),[field(fa("لینک راه‌اندازی","Setup link"),ta),feedback],[cancel(),apply]);
  }
  async function openShareModal(name){
    const source=document.activeElement;
    try{
      const data=await api(pathFor(name)+"/link");
      if(!source?.isConnected)return;
      const cmd="sudo rd addtunnel '"+data.link+"'";
      openModal(t("share_qr")+" — "+name,[
        h("p",{text:fa("این لینک خصوصی را فقط در سرور دوم وارد کنید.","Import this private link only on your second server.")}),
        connection(name),
        data.qr_data_uri?h("img",{class:"qr-img",src:data.qr_data_uri,alt:fa("کد اتصال","Setup QR code")}):null,
        h("div",{class:"code-box",dir:"ltr",text:data.link}),
        h("details",null,h("summary",{text:fa("دستور ترمینال","Terminal command")}),h("div",{class:"code-box",dir:"ltr",text:cmd}))
      ],[action(t("copy")+" rd://",()=>copyText(data.link),"ghost btn-sm",false),
         action(fa("کپی دستور","Copy command"),()=>copyText(cmd),"amber",false)]);
    }catch(e){toast(e.message,"err");}
  }
  return {openShareModal,openImportModal};
}
