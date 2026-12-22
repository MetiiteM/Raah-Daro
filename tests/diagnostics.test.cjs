const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const src=fs.readFileSync(path.join(__dirname,"../web/static/diagnostics.js"));
const mod=import("data:text/javascript;base64,"+src.toString("base64"));
const event=(type,s)=>({type,timestamp:new Date(s*1000).toISOString(),reason:"private",path_id:"private"});
const down=s=>event("all_paths_lost",s);
const up=s=>event("paths_recovered",s);

test("only complete path loss creates an outage and timestamps bound duration",async()=>{
  const {incidents}=await mod;
  const rows=incidents({events:[up(1),event("path_down",2),down(3),event("route_switch",5),up(25),down(30)],
    peer_reachable:false,unreachable_since:down(30).timestamp,observed_at:up(35).timestamp});
  assert.deepEqual(rows.map(r=>r.ms),[5000,22000,null]);
  assert.equal(rows[0].active,true);
  assert.equal(incidents({events:[down(3),up(2)]})[0].ms,null);
  assert.equal(incidents({events:[down(3)],peer_reachable:true})[0].active,false);
  assert.equal(incidents(null),null);
  assert.deepEqual(incidents({events:null}),[]);
});
test("reports discard untrusted strings and preserve unavailable data",async()=>{
  const {supportReport}=await mod;
  const report=supportReport({overall_status:"private",data_dir:"private",checks:[
    {name:"tunnel_health",status:"FAIL",summary:"private",suggestion:"private"},
    {name:"private",status:"private"}]}, {events:[down(1),up(4)]},
    {entries:[{level:"critical",msg:"private"},{level:"private"},{level:"warning"}]});
  assert.doesNotMatch(JSON.stringify(report),/private/);
  assert.equal(report.checks[0].status,"FAIL");
  assert.equal(report.log_counts.ERROR,1);
  assert.equal(report.log_counts.WARN,1);
  assert.equal(report.outages[0].duration_ms,3000);
  assert.deepEqual(supportReport(null,null,null),{overall:"UNKNOWN",checks:null,outages:null,log_counts:null});
});

test("diagnostic summaries distinguish critical disk warnings and preserve unknown messages",async()=>{
  const {persianSummary}=await mod;
  assert.match(persianSummary("critically low free disk space on / (1 MB available)"),/اتمام/);
  assert.match(persianSummary("disk space healthy on /"),/کافی/);
  assert.equal(persianSummary("unknown disk condition"),"unknown disk condition");
  assert.equal(persianSummary(null),null);
});
