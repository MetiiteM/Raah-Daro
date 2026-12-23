export function resourceSeries(history, sample, limit=45) {
  return [...history,["cpu_pct","ram_pct","disk_pct"].map(key=>{
    const value=sample?.[key];
    return Number.isFinite(value)&&value>=0&&value<=100 ? value : null;
  })].slice(-limit);
}

export function resources({h,fa,fmtBytes},root,history,sample) {
  const latest=history.at(-1);
  const tiles=["CPU","RAM",fa("دیسک","Disk")].map((name,i)=>{
    const pct=latest[i];
    const total=[0,sample?.ram_total_bytes,sample?.disk_total_bytes][i];
    const label=total>0?fmtBytes(total):"";
    const graph=h("canvas",{width:280,height:56,"aria-hidden":"true"});
    const ctx=graph.getContext("2d");
    ctx.lineWidth=2.5;
    ctx.strokeStyle=pct>=90?"#ffad83":i===1?"#59e1be":"#86b9ff";
    ctx.beginPath();
    let gap=true;
    history.forEach((v,k)=>{
      if(v[i]===null){gap=true;return;}
      const x=276-(history.length-1-k)*6.15,y=52-v[i]*.48;
      if(gap)ctx.moveTo(x,y);else ctx.lineTo(x,y);
      gap=false;
    });
    ctx.stroke();
    if(pct!==null){
      ctx.fillStyle=ctx.strokeStyle;
      ctx.beginPath();ctx.arc(276,52-pct*.48,3.5,0,Math.PI*2);ctx.fill();
    }
    return h("div",{class:"meter"},h("div",null,h("span",{text:name}),
      h("small",{class:"muted ltr-val",text:label})),
      h("strong",{class:"ltr-val",text:pct===null?"—":pct.toFixed(1)+"%"}),graph);
  });
  root.replaceChildren(...tiles);
  root.setAttribute("aria-label",fa("منابع سرور محلی","Local server resources"));
  root.title=fa("نمونه‌های این نشست · خط تیره یعنی بدون داده","Session samples · A dash means unavailable");
}

export function saveRequest(node,snapshot,profile) {
  if(!node || snapshot.id!==node || !snapshot.writable || !snapshot.revision || !profile?.Name)
    throw new Error("Invalid node or revision");
  return {node,action:"save",revision:snapshot.revision,original:profile.Name,
    profile:{...profile,Enabled:profile.Enabled===false}};
}

export async function fleet({api,state,h,t,fa,action,badge,openModal,closeModal,cancel,toast,applyControlPermission},root) {
  const request=body=>api("/api/v1/managed",{method:"POST",body,signal:AbortSignal.timeout(12000)});
  const list=node=>request({node,action:"list"});
  if(state.access!=="access_write"){
    root.textContent=fa("دسترسی مدیریت سرورها فعال نیست.","Server management requires control access.");
    return;
  }
  const local=await list("");
  if(!local?.id) throw Error(fa("شناسهٔ سرور در دسترس نیست","Node ID unavailable"));
  const nodes=local.nodes||[];
  const head=h("div",{class:"card-head"},h("h3",{text:fa("این سرور","This server")}),h("bdi",{text:local.id}));
  root.replaceChildren(head,h("p",{class:"muted",text:nodes.length?
    fa("برای بررسی تونل‌های مشترک، سرور مجاز را انتخاب کنید.","Select a delegated server to inspect shared tunnels."):
    fa("سرور مدیریتی ثبت نشده است. ابتدا جفت‌سازی و مجوز مدیریت را تنظیم کنید.","No managed servers yet. Pair a node and grant management access first.")}));
  for(const node of nodes){
    const box=h("div",{class:"remote-body"});
    const refresh=action(fa("بررسی","Inspect"),load,"ghost");
    root.append(h("article",{class:"remote"},h("div",{class:"card-head"},h("bdi",{text:node}),refresh),box));
    async function load(){
      refresh.disabled=true;box.textContent="…";
      try{
        const data=await list(node);
        if(data.id!==node)throw Error(fa("شناسه همتا متفاوت است","Unexpected node ID"));
        const profiles=data.profiles||[];
        box.replaceChildren(h("p",{class:"muted",text:data.writable?fa("مدیریت مجاز","Management enabled"):fa("فقط خواندن","Read only")}));
        if(!profiles.length)box.append(h("p",{text:fa("تونل مشترک ندارد","No shared tunnels")}));
        for(const p of profiles){
          const status=data.status?.find(s=>s.name===p.Name);
          const label=t(p.Enabled===false?"enable":"disable");
          const row=h("div",{class:"remote-line"},h("bdi",{text:p.Name}),badge(status?.state||"—"),
            h("bdi",{class:"muted",text:p.Direction}),h("bdi",{class:"ltr-val",text:status?.rtt>0?status.rtt.toFixed(1)+" ms":"—"}));
          if(data.writable && data.revision)row.append(action(label,()=>{
            const save=action(label,async()=>{
              save.disabled=true;
              try {
                await request(saveRequest(node,data,p));
                if(save.isConnected)closeModal();
                if(root.isConnected)await load();
              }catch(e){
                if(save.isConnected)closeModal();
                toast(e.message,"err");
                if(root.isConnected)await load();
              }
            });
            openModal(label,[h("p",{text:fa("تغییر روی سرور دیگر اعمال می‌شود.","This changes the remote server.")}),
              h("bdi",{text:node+" / "+p.Name}),p.Enabled!==false?h("p",{class:"form-err",text:fa("اتصال‌های باز ممکن است قطع شوند.","Open connections may close.")}):null],[cancel(),save]);
          },"ghost btn-sm"));
          box.append(row);
        }
        refresh.textContent=t("refresh");
      }catch(e){box.textContent=e.message;}
      finally{applyControlPermission(refresh);}
    }
  }
}
