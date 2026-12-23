const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const src=fs.readFileSync(path.join(__dirname,"../web/static/measurements.js"));
const mod=import("data:text/javascript;base64,"+src.toString("base64"));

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
