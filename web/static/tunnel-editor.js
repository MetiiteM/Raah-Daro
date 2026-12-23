export function editorTools({$,h,state,t,fa,field,pair,input,select,action,cancel,openModal,closeModal,openImportModal,defaultPort,buildEndpoint,TRANSPORTS,toast,api,tunnelsURL,pathFor,applyControlPermission,loadAll,openShareModal}) {
function startSetup(){
const choice=(title,desc,go)=>{
const btn=action("",go,"ghost");
btn.classList.add("choice");
btn.append(h("strong",{text:title}),h("span",{text:desc}));
return btn;
};
openModal(fa("این سرور کدام سمت است؟","Which side are you setting up?"),[
choice(fa("ایران · ساخت تونل","Iran · Create tunnel"),fa("کاربران به این سرور متصل می‌شوند. بعد از ساخت، لینک را به سمت دوم ببرید.","Users connect here. Share the setup link with the second server."),()=>openNewTunnelModal({},true)),
choice(fa("خارج · ورود با لینک","Remote · Import link"),fa("لینک ⁦rd://⁩ سرور ایران را اینجا وارد کنید.","Paste the rd:// link from the Iran server."),openImportModal),
action(fa("تنظیم دستی","Configure manually"),()=>openNewTunnelModal(),"ghost")
],[cancel()]);
}
function openNewTunnelModal(pf={},guided=false) {
const name = input(pf.name || (state.tunnels.length ? "" : "iran-main"));
const dir = select(["reverse","direct"],pf.direction);
const proto = select(TRANSPORTS,pf.protocol);
const wire = select(["fake-tcp","udp"]);
const wp = field(fa("پروفایل انتقال","Wire profile"),wire);
const host = input("0.0.0.0");
const port = input(0,"number",{min:1,max:65535});
proto.onchange = () => {
port.value=defaultPort(proto.value);
wp.hidden=proto.value!=="asymmetric-quic";
};
proto.onchange();
const preset = select(["balance","turbo","aggressive","throughput"],pf.preset);
const help=h("p",{class:"direction-note"});
dir.onchange=()=>{help.textContent=dir.value==="reverse"?fa("اتصال از خارج به ایران آغاز می‌شود.","The remote server connects to Iran."):fa("اتصال از ایران به خارج آغاز می‌شود.","Iran connects to the remote server.");};
dir.onchange();
editor(null,pf,preset,[
pair(field(fa("نام تونل","Name"),name),field(fa("جهت","Direction"),dir)),
help,field(fa("پروتکل","Transport"),proto),wp,
pair(field(fa("میزبان","Host"),host),field(fa("پورت","Port"),port))
], () => {
const data = {name:name.value.trim(),direction:dir.value,
endpoint:buildEndpoint(proto.value,host.value.trim(),+port.value),carry_udp:true,enabled:true};
if (!wp.hidden) data.wire_profile=wire.value;
if (proto.value==="l3") Object.assign(data,{carry_udp:false,mode:"l3",tun_name:"rdtun0",tun_cidr:"10.200.0.1/30",peer_cidr:"10.200.0.2/30",mtu:1380});
return data;
},guided);
}
function openEditModal(tn) {
const endpoint = input(tn.endpoint);
const fields=[field(fa("نشانی","Endpoint"),endpoint)];
const listen=input("","text",{id:"map-listen",required:false,placeholder:"127.0.0.1:8080"});
const target=input("","text",{id:"map-target",required:false,placeholder:"127.0.0.1:80"});
if(tn.mode!=="l3"){
  const mappings=(tn.mappings||[]).map(m=>h("bdi",{dir:"ltr",text:m.Listen+" → "+m.Target}));
  fields.push(h("details",{class:"advanced"},
    h("summary",{text:fa("افزودن نگاشت سرویس","Add service mapping")}),
    ...mappings,h("p",{class:"muted",text:fa("آدرس محلی روی همین سرور باز می‌شود. سرویس مقصد در سمت مقابل است.","The listener opens on this server. The target is reached from the other end.")}),
    field(fa("نشانی و پورت محلی","Local listener"),listen),
    field(fa("نشانی و پورت مقصد","Remote target"),target)));
}
editor(tn,tn,input(tn.preset || "balance"),fields,()=>{
  const patch={endpoint:endpoint.value.trim()};
  if(listen.value.trim()||target.value.trim())patch.append_mapping={listen:listen.value.trim(),target:target.value.trim()};
  return patch;
});
}
function editor(tn,initial,preset,fields,read,guided=false) {
const revision = state.revision;
const quota = input(initial.quota_gb || 0,"number",{min:0,step:"any"});
const mss = input(initial.tcp_mss_clamp || 0,"number",{min:0});
const title = tn ? t("edit")+" · "+tn.name : t("new_tunnel");
const advanced=h("details",{class:"advanced",open:!!tn||!!initial.preset},
h("summary",{text:fa("تنظیمات پیشرفته","Advanced settings")}),field(fa("پیش‌تنظیم","Preset"),preset),
pair(field(fa("سهمیه (GB) · صفر یعنی نامحدود","Quota (GB) · 0 for unlimited"),quota),field(fa("TCP MSS · صفر یعنی خودکار","TCP MSS · 0 for auto"),mss)));
const body=[...fields,advanced];
const form = () => openModal(title+(guided?" · 2/3":" · 1/2"),body,[guided?action(fa("بازگشت","Back"),startSetup,"ghost",false):cancel(),review]);
const review = action(t("review_changes"),async () => {
for (const el of $("modal-body").querySelectorAll("input")) if (!el.checkValidity()) { if (advanced.contains(el)) advanced.open=true; el.reportValidity(); return; }
const data = {...read(),preset:preset.value.trim(),quota_gb:+quota.value,tcp_mss_clamp:+mss.value};
if((tn||data).mode==="l3"&&(data.tcp_mss_clamp||data.preset!=="balance"))return toast(fa("برای L3 حالت balance و MSS صفر را انتخاب کنید.","L3 requires balance and zero MSS."),"err");
if (tn) {
for (const k in data) if (data[k]===tn[k] || (k==="preset" && !tn.preset && data[k]==="balance") ||
(k==="tcp_mss_clamp" && !tn[k] && !data[k])) delete data[k];
if (!Object.keys(data).length) return toast(fa("تغییری ثبت نشده","No changes"));
data.revision=revision;
}
const url = tn ? pathFor(tn.name) : tunnelsURL;
const opts = {method:tn?"PATCH":"POST",body:data};
review.disabled=true;
try {
const dry = await api(url+"?dry_run=true",opts);
if (!review.isConnected || $("modal-backdrop").classList.contains("hidden") || !dry?.dry_run) return;
const labels = {append_mapping:"نگاشت جدید",name:"نام",direction:"جهت",endpoint:"نشانی",carry_udp:"انتقال UDP",enabled:"فعال",preset:"پیش‌تنظیم",quota_gb:"سهمیه (GB)",tcp_mss_clamp:"TCP MSS"};
Object.assign(labels,{wire_profile:"پروفایل انتقال",mode:"حالت",tun_name:"نام رابط",tun_cidr:"شبکهٔ رابط",peer_cidr:"شبکهٔ همتا"});
const changes = Object.entries(data).filter(([k])=>k!=="revision").map(([k,v]) =>
h("div",{class:"diff-row"},h("strong",{text:fa(labels[k]||k,k.replaceAll("_"," "))}),
tn && k!=="append_mapping" && h("bdi",{class:"muted",text:String(tn[k]??"—")+" →"}),
h("bdi",{dir:"auto",text:k==="append_mapping"?v.listen+" → "+v.target:typeof v==="boolean"?v?fa("بله","Yes"):fa("خیر","No"):String(v)})));
const save = action(t("apply"),async () => {
save.disabled=true;
try {
await api(url,opts);
const guide=guided && save.isConnected && ["dashboard","tunnels"].includes(state.view);
if (save.isConnected) closeModal();
await loadAll();
if(guide && $("modal-backdrop").classList.contains("hidden") && state.tunnels.some(x=>x.name===data.name)){
  openModal(fa("تونل ساخته شد","Tunnel created"),[
    h("p",{text:fa("برای راه‌اندازی سرور دوم، لینک را فقط با مدیر آن به اشتراک بگذارید.","Share the setup link only with the operator of the second server.")})
  ],[action(fa("بستن","Close"),closeModal,"ghost",false),action(t("share_qr"),()=>openShareModal(data.name))]);
}
} catch(e) { toast(e.message,"err"); applyControlPermission(save); }
});
openModal(t("review_changes")+(guided?" · 3/3":" · 2/2"),changes,[action(fa("بازگشت","Back"),form,"ghost",false),save]);
} catch(e) { toast(e.message,"err"); }
finally { applyControlPermission(review); }
});
form();
}
return {startSetup,openNewTunnelModal,openEditModal};
}
