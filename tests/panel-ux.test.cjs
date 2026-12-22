const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const vm=require("node:vm");
const read=file=>fs.readFileSync(path.join(__dirname,"../web",file),"utf8");
const load=file=>import("data:text/javascript;base64,"+Buffer.from(read("static/"+file+".js")).toString("base64"));
const h=(tag,attrs,...children)=>({tag,...attrs,children:children.flat(),options:[],classList:{add(){},remove(){}},
  append(...items){this.children.push(...items)},replaceChildren(...items){this.children=items}});
const fa=(_,en)=>en;
const tick=()=>new Promise(r=>setImmediate(r));

test("coordinator clears consumed codes and ignores late status and events",async t=>{
  const {connect}=await load("measurements");
  const nodes={},state={},pending=[];
  const $=name=>nodes[name]??=h("div");
  let source;
  const saved=global.EventSource;
  global.EventSource=class{constructor(){source=this}close(){this.closed=true}};
  t.after(()=>{global.EventSource=saved});
  const stop=connect({$,h,state,fa,api:()=>new Promise(r=>pending.push(r)),apiURL:s=>s,
    clear:n=>n.replaceChildren(),action:()=>h("button"),t:k=>k,applyControlPermission(){}});
  const emit=obj=>source.onmessage({data:JSON.stringify(obj)});
  emit({phase:"waiting_peer",join_command:"temporary"});
  assert.match(JSON.stringify($("coord-code-box")),/temporary/);
  emit({phase:"direct",peer_connected:true,join_command:"temporary"});
  pending.shift()({phase:"waiting_peer",join_command:"temporary"});
  await tick();
  assert.equal(state.coordSnap.phase,"direct");
  assert.equal($("coord-code-box").children.length,0);
  emit({phase:"error",done:true,error:"interrupted"});
  assert.match(JSON.stringify($("coord-meta")),/interrupted/);
  assert.equal(source.closed,true);
  stop();
  emit({phase:"idle"});
  assert.equal(state.coordSnap,null);
});

test("failed clipboard operations never echo the value or report success",async()=>{
  const messages=[];
  const ctx=vm.createContext({localStorage:{getItem:()=>null},navigator:{},fa});
  vm.runInContext(read("src/js/01-core.js"),ctx);
  ctx.toast=(...args)=>messages.push(args);
  await ctx.copyText("sample-secret");
  ctx.navigator.clipboard={writeText:async()=>{throw Error("denied")}};
  await ctx.copyText("sample-secret");
  assert.equal(messages.length,2);
  assert.ok(messages.every(([msg,kind])=>kind==="err"&&!msg.includes("sample-secret")));
});

test("active proxy status supports daemon and legacy field casing",async()=>{
  const {proxy}=await load("proxy");
  for(const data of [{Enabled:true,Kind:"http",Bind:"127.0.0.1:8100",Auth:true},
    {enabled:true,kind:"http",bind:"127.0.0.1:8100",auth:true}]){
    const box=h("div");
    await proxy({h,fa,t:k=>k,api:async()=>data,action:label=>h("button",{label}),pair:(...items)=>items},box);
    const page=JSON.stringify(box);
    assert.match(page,/127.0.0.1:8100/);
    assert.match(page,/Authentication enabled/);
    assert.match(page,/disable/);
  }
});
