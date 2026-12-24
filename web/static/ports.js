export function parseBatch(text) {
  return text.split(/\r?\n/).map(s=>s.trim()).filter(Boolean).map((line,i)=>{
    const parts=line.split("=").map(s=>s.trim());
    if(parts.length!==2||parts.some(s=>!s))throw Error(String(i+1));
    return {Listen:parts[0],Target:parts[1],Proxy:""};
  });
}

export function mappingDiff(before,after){
  const left=new Map(before.map(m=>[m.Listen,m]));
  const right=new Map(after.map(m=>[m.Listen,m]));
  return [...new Set([...left.keys(),...right.keys()])].flatMap(key=>{
    const from=left.get(key),to=right.get(key);
    if(from && to && from.Target===to.Target && (from.Proxy||"")===(to.Proxy||""))return [];
    return [{key,from,to}];
  });
}

export function portFields(tn,{h,fa,field,input,action,pair}){
  const initial=tn.mappings||[];
  const rows=h("div",{class:"mapping-rows"});
  const error=h("p",{class:"form-err",role:"alert"});
  const entries=[];
  function add(m={},first=false){
    const listen=input(m.Listen||"","text",{id:first?"map-listen":null,required:false,placeholder:"127.0.0.1:8080"});
    const target=input(m.Target||"","text",{id:first?"map-target":null,required:false,placeholder:"127.0.0.1:80"});
    const entry={listen,target,proxy:m.Proxy||"",original:!!m.Listen};
    entries.push(entry);
    const row=h("div",{class:"mapping-row"},
      pair(field(fa("ورودی این سرور","Listener on this server"),listen),field(fa("سرویس سمت مقابل","Service on the peer"),target)),
      entry.proxy?h("small",{text:"PROXY "+entry.proxy}):null,
      action(fa("حذف ردیف","Remove row"),()=>{
        entries.splice(entries.indexOf(entry),1);
        row.remove();
        more.focus();
      },"ghost btn-sm",false));
    rows.append(row);
    return listen;
  }
  const more=action(fa("افزودن ردیف","Add row"),()=>add().focus(),"ghost btn-sm",false);
  initial.forEach(m=>add(m));
  add({},true);
  const batch=h("textarea",{rows:3,class:"input ltr-val",placeholder:"127.0.0.1:8081=127.0.0.1:81\n127.0.0.1:8082=127.0.0.1:82",spellcheck:"false"});
  const view=h("details",{class:"advanced ports"},
    h("summary",{text:fa("پورت‌های ورودی","Incoming ports")+" · "+(initial.length||fa("اختیاری","Optional"))}),
    h("p",{class:"muted",text:fa("اتصال از آدرس محلی این سرور به سرویس سمت مقابل می‌رسد. برای دسترسی محلی از 127.0.0.1 استفاده کنید.","The listener runs here. The target is reached from the other server. Use 127.0.0.1 for local access only.")}),
    rows,more,
    field(fa("افزودن گروهی · هر نگاشت در یک خط","Bulk add · one listener=target per line"),batch),error);
  function read(){
    error.textContent="";
    const fail=(message,el)=>{
      view.open=true;
      el.focus();
      error.textContent=message;
      return null;
    };
    const next=[];
    const seen=new Set();
    let extra;
    try{extra=parseBatch(batch.value);}catch(e){return fail(fa("ساختار نامعتبر در ردیف ","Invalid mapping on row ")+e.message,batch);}
    const all=entries.map(e=>({Listen:e.listen.value.trim(),Target:e.target.value.trim(),Proxy:e.proxy,el:e.listen,original:e.original}));
    for(const {Listen,Target,Proxy,el,original} of [...all,...extra]){
      if(!Listen&&!Target&&el&&!original)continue;
      if(!Listen||!Target)return fail(fa("هر دو نشانی را وارد کنید یا ردیف را حذف کنید.","Complete both addresses or remove the row."),el||batch);
      if(seen.has(Listen))return fail(fa("نشانی محلی تکراری است. ","Duplicate listener: ")+Listen,el||batch);
      seen.add(Listen);
      next.push({Listen,Target,Proxy});
    }
    return mappingDiff(initial,next).length ? {mappings:next} : {};
  }
  return {view,read};
}
