const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const src=fs.readFileSync(path.join(__dirname,"../web/static/measurements.js"));
const mod=import("data:text/javascript;base64,"+src.toString("base64"));
test("ETA requires observed durations and never extrapolates a stalled protocol",async()=>{
  const {estimate}=await mod;
  const rows=[{stage:"OK",seconds:6},{stage:"SKIPPED",seconds:40},{stage:"TESTING",seconds:2},{stage:"QUEUED"}];
  assert.equal(estimate([{rows}]),null);
  rows.push({stage:"OK",seconds:8});
  assert.equal(estimate([{rows}]),12);
  rows[2].seconds=9;
  assert.equal(estimate([{rows}]),null);
});

test("only successful canonical rows are ranked and archived without metadata",async()=>{
  const {rankedSamples,archive}=await mod;
  const row={protocol:"quic",status:"OK",score:80,rtt_ms:20,detail:"secret",up_mbps:0,down_mbps:9};
  const snap={started_at:"2026-01-01T10:00:00Z",phase:"done",done:true,depth:"secret",code:"secret",
    host:"secret",join_command:"secret",reverse_rows:[row,{...row,status:"DOWN",score:99}],
    direct_rows:[{...row,score:90},{...row,protocol:"secret"},{...row,score:"secret"}]};
  assert.deepEqual(rankedSamples(snap).map(r=>r.direction),["direct","reverse"]);
  assert.equal(archive(snap).rows[0].up,null);
  assert.doesNotMatch(JSON.stringify(archive(snap)),/secret/);
  assert.equal(archive({...snap,error:"failed"}),null);
  assert.equal(archive({...snap,done:false}),null);
});

test("observed stages keep direction-specific clocks and finish once",async()=>{
  const {measurementBoard,duration}=await mod;
  const seen=new Map();
  const frame=(elapsed_sec,status)=>measurementBoard({phase:"reverse",elapsed_sec,
    reverse_rows:[{protocol:"tcp",status}],direct_rows:[{protocol:"tcp",status:"QUEUED"}]},seen);
  assert.equal(frame(5,"TESTING").groups[0].rows[0].seconds,0);
  const result=frame(11,"OK");
  assert.equal(result.groups[0].finished,1);
  assert.equal(result.groups[1].rows[0].seconds,null);
  assert.equal(frame(12,"OK").groups[0].rows[0].seconds,6);
  assert.equal(duration(126),"02:06");
});

test("missing timing stays unknown and interrupted rows do not complete",async()=>{
  const {measurementBoard,duration}=await mod;
  const result=measurementBoard({done:true,phase:"error",direct_rows:[
    {protocol:"a",status:"TESTING"},{protocol:"b",status:"SKIPPED"}]});
  assert.equal(result.percent,null);
  assert.equal(result.running,false);
  assert.equal(result.groups[0].rows[0].stage,"STOPPED");
  assert.equal(result.groups[0].finished,1);
  assert.equal(duration(result.elapsed),"—");
  assert.equal(measurementBoard({percent:110}).percent,100);
});
