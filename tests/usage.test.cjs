const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const src=fs.readFileSync(path.join(__dirname,"../web/static/usage.js"));
const mod=import("data:text/javascript;base64,"+src.toString("base64"));
const at=seconds=>new Date(1760000000000+seconds*1000).toISOString();
test("live comparison rejects old feeds, malformed timestamps and clock drift",async()=>{
  const {liveSnapshot}=await mod;
  const now=Date.parse(at(200));
  const data={version:1,observed_at:at(200),samples:[point(150)]};
  assert.equal(liveSnapshot(data,now).samples.length,1);
  assert.throws(()=>liveSnapshot(data,now+31000),/clock/);
  assert.throws(()=>liveSnapshot({...data,observed_at:"invalid"},now),/clock/);
  assert.throws(()=>liveSnapshot({...data,samples:[point(50)]},now),/stale/);
  assert.throws(()=>liveSnapshot({...data,samples:[]},now),/stale/);
});
const point=(s,state="UP",gap=false)=>({at:at(s),rx:10,tx:5,rtt:30,state,break:gap});
test("order requires overlapping recoveries and disjoint onset intervals beyond clock tolerance",async()=>{
  const {summarize,incidentOrder}=await mod;
  const series=(...points)=>summarize(points,Date.parse(at(300)),1);
  const first=series(point(0),point(10,"DOWN"),point(70,"DOWN"),point(120));
  const later=series(point(0),point(45),point(55,"DOWN"),point(110));
  assert.equal(incidentOrder(first,later,true),"local");
  assert.equal(incidentOrder(later,first,true),"peer");
  assert.equal(incidentOrder(first,later,false),"unverified");
  assert.equal(incidentOrder(first,first,true),"uncertain");
  assert.equal(incidentOrder(first,series(point(40),point(55,"DOWN"),point(110)),true),"uncertain");
  assert.equal(incidentOrder(first,series(point(140),point(150,"DOWN"),point(205)),true),"uncertain");
  assert.equal(incidentOrder(first,series(point(45),point(55,"DOWN"),point(110,"UP",true)),true),"incomplete");
  assert.equal(incidentOrder(first,series(point(45),point(55,"DOWN")),true),"incomplete");
  assert.equal(incidentOrder(first,series(),true),"missing");
  assert.equal(incidentOrder(first,series(point(5),point(15,"DOWN"),point(30),point(45),point(55,"DOWN"),point(110)),true),"uncertain");
});
test("history distinguishes outages from gaps, restarts and manual stops",async()=>{
  const {summarize}=await mod;
  const samples=[point(0),point(20,"DOWN"),point(42),point(60,"OFF"),point(100),point(200,"DOWN"),point(201),point(210,"WAITING",true),point(220)];
  const r=summarize(samples,Date.parse(at(220)),1);
  assert.equal(r.outages.length,1);
  assert.equal(r.outages[0].end-r.outages[0].at,22000);
  assert.equal(r.gaps,2);
  assert.equal(r.buckets.reduce((a,b)=>a+b,0),135);
  assert.equal(r.p95,30);
  assert.equal(summarize(samples,Date.parse(at(3610)),1).count,8);
});
test("comparison strips identifiers and rejects invalid records",async()=>{
  const {snapshot}=await mod;
  const one={...point(0),peer_id:"private"};
  const safe=snapshot({version:1,name:"private",samples:[one]});
  assert.doesNotMatch(JSON.stringify(safe),/private/);
  for(const samples of [[one,one],[{...one,rx:-1}],[{...one,state:"bad"}],[{...one,loss:101}]])
    assert.throws(()=>snapshot({version:1,samples}));
});

test("operator errors translate exact matches and retain unknown details",async()=>{
  const code=fs.readFileSync(path.join(__dirname,"../web/static/api-errors.js"));
  const {translate}=await import("data:text/javascript;base64,"+code.toString("base64"));
  assert.match(translate("configuration changed, refresh before saving"),/ذخیره/);
  assert.equal(translate("tunnel not found: test"),"tunnel not found: test");
  assert.equal(translate("constructor"),"constructor");
});
