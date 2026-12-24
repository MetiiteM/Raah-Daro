const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const src=fs.readFileSync(path.join(__dirname,"../web/static/diagnostics.js"));
const mod=import("data:text/javascript;base64,"+src.toString("base64"));
const en=(_,english)=>english;
const fa=persian=>persian;
const pass={name:"identity_integrity",status:"PASS"};
const lost={events:[],peer_reachable:false,unreachable_since:"2026-01-01T12:00:00Z",observed_at:"2026-01-01T12:01:00Z"};
async function run(checks=[pass],events={events:[]},logs={entries:[]},lang=en){
  const {diagnose,supportReport}=await mod;
  const rows=Array.isArray(checks)?checks:[];
  const doctor={checks,overall_status:rows.some(c=>c?.status==="FAIL")?"FAIL":rows.some(c=>c?.status==="WARN")?"WARN":"PASS"};
  return diagnose(doctor,supportReport(doctor,events,logs),lang);
}

test("a confirmed profile failure wins over a warning and a generic reachability issue",async()=>{
  const fail={name:"tunnel_health",status:"FAIL",summary:'"DOWN" · ONE_WAY',suggestion:"Compare both nodes.",suggestion_fa:"هر دو گره را مقایسه کنید."};
  const checks=[{name:"fd_limit",status:"WARN"},fail];
  const d=await run(checks,lost);
  assert.equal(d.check,fail);
  assert.match(d.cause,/only one direction/);
  assert.equal(d.next,fail.suggestion);
  const persian=await run(checks,lost,null,fa);
  assert.match(persian.cause,/یک جهت/);
  assert.equal(persian.next,fail.suggestion_fa);
});

test("quota, missing sample and incomplete pairing use fixed states only",async()=>{
  for(const [summary,pattern] of [
    ['"edge" · LIMIT_REACHED · paused',/traffic limit/],
    ['"edge" · STALE · missing or outdated live sample',/fresh tunnel/],
    ['"edge" · PAIRING INCOMPLETE',/pairing/],
    ['"ONE_WAY" · UNKNOWN',/unknown/]
  ]) assert.match((await run([{name:"tunnel_health",summary,status:"WARN"}])).cause,pattern);
});

test("ongoing loss takes precedence over warnings and is distinct from recovery",async()=>{
  assert.equal((await run([{name:"disk_space",status:"WARN"}],lost)).level,"FAIL");
  const recovered={events:[{type:"paths_recovered",timestamp:lost.observed_at}],peer_reachable:true};
  assert.match((await run([pass],recovered)).cause,/recovery/);
  for(const unreachable_since of ["0001-01-01T00:00:00Z","2027-01-01T00:00:00Z",null])
    assert.notEqual((await run([pass],{...lost,unreachable_since})).level,"FAIL");
});

test("missing, malformed or unknown evidence never produces a clean bill of health",async()=>{
  for(const result of [await run(null,null,null),await run([null]),await run({}),await run([pass],null),
    await run([pass],{events:[]},{entries:3}),await run([{status:"unexpected"}])])
    assert.equal(result.level,"UNKNOWN");
  assert.equal((await run()).level,"PASS");
});

test("recent errors alone are informational and free text is ignored",async()=>{
  const d=await run([pass],{events:[{type:"path_down",reason:"private"}]},{entries:[{level:"fatal",msg:"private ONE_WAY"}]});
  assert.equal(d.level,"INFO");
  assert.doesNotMatch(JSON.stringify(d),/private|ONE_WAY/);
  assert.match(d.evidence,/1$/);
});
