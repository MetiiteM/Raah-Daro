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

test("per-direction highlights skip failed probes and distinguish timing from throughput",async()=>{
  const {highlights}=await load("measurements");
  const a={protocol:"tcp-tls",status:"OK",up_mbps:34,down_mbps:56,rtt_ms:34,jitter_ms:2,loss_pct:0};
  const b={...a,protocol:"quic",down_mbps:95,up_mbps:22,rtt_ms:20,jitter_ms:4};
  const rows=[a,b,{...b,status:"DOWN",up_mbps:999,rtt_ms:1},{...b,status:"UNSTABLE",down_mbps:666}];
  assert.deepEqual(highlights(rows),{up:a,down:b,interactive:b,steady:a});
  assert.equal(highlights([{...a,loss_pct:0.5}]).interactive,undefined);
  assert.equal(highlights([{...a,down_mbps:0}]).down,undefined);
  assert.equal(highlights([]).steady,undefined);
});
