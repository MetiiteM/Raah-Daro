const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const source = fs.readFileSync(__dirname+"/../web/static/operations.js");
const moduleReady = import("data:text/javascript;base64,"+source.toString("base64"));

test("resource history retains gaps and actual zero, limits memory",async()=>{
  const {resourceSeries}=await moduleReady;
  let history=resourceSeries([],null);
  history=resourceSeries(history,{cpu_pct:0,ram_pct:110,disk_pct:75});
  assert.deepEqual(history,[[null,null,null],[0,null,75]]);
  for(let i=0;i<70;i++)history=resourceSeries(history,{cpu_pct:i});
  assert.equal(history.length,45);
  assert.equal(history.at(-1)[0],69);
});
test("remote changes pin the node and preserve revision and profile fields",async()=>{
  const {saveRequest}=await moduleReady;
  const profile={Name:"site",Enabled:true,QuotaGB:10,Peer:"a",Mappings:[{Listen:"1234"}]};
  const snapshot={id:"b",revision:"rev1",writable:true};
  const req=saveRequest("b",snapshot,profile);
  assert.deepEqual(req,{node:"b",action:"save",revision:"rev1",original:"site",profile:{...profile,Enabled:false}});
  assert.equal(profile.Enabled,true);
  for(const patch of [{id:"a"},{writable:false},{revision:""}])
    assert.throws(()=>saveRequest("b",{...snapshot,...patch},profile));
  assert.throws(()=>saveRequest("",snapshot,profile));
});
