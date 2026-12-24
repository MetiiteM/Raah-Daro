const test=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const moduleReady=import("data:text/javascript;base64,"+fs.readFileSync(__dirname+"/../web/static/ports.js").toString("base64"));

test("bulk paste keeps IPv6 and multiple targets without dropping malformed entries",async()=>{
  const {parseBatch}=await moduleReady;
  const rows=parseBatch(" [::1]:8100 = [::1]:80 | [::1]:81 \r\n\n127.0.0.1:8080=127.0.0.1:80");
  assert.equal(rows.length,2);
  assert.equal(rows[0].Target,"[::1]:80 | [::1]:81");
  for(const invalid of ["a=b=c","a=","=b","a=b\nmalformed"])assert.throws(()=>parseBatch(invalid));
});

test("review distinguishes removal, change and addition from reordering",async()=>{
  const {mappingDiff}=await moduleReady;
  const a={Listen:"127.0.0.1:1",Target:"localhost:80",Proxy:"v1"};
  const b={Listen:"127.0.0.1:2",Target:"localhost:81"};
  assert.deepEqual(mappingDiff([a,b],[b,a]),[]);
  assert.equal(mappingDiff([a],[{...a,Proxy:""}]).length,1);
  assert.deepEqual(mappingDiff([a],[b]).map(x=>x.key),[a.Listen,b.Listen]);
  assert.equal(mappingDiff([a],[])[0].from,a);
});
