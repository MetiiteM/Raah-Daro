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

const setupReady=import("data:text/javascript;base64,"+fs.readFileSync(__dirname+"/../web/static/setup.js").toString("base64"));

async function setupFixture(api){
  const {setupTools}=await setupReady;
  const ui={};
  const h=(tag,attrs,...children)=>({
    tag,...attrs,children,checked:false,isConnected:true,
    append(...nodes){this.children.push(...nodes);},
    addEventListener(event,fn){this[event]=fn;},
    replaceChildren(...nodes){this.children=nodes;},
    reportValidity(){return true;}
  });
  const nodes=[];
  const capture=n=>{if(n){nodes.push(n);n.children?.forEach(capture);}};
  const tools=setupTools({
    api,h,fa:(_,en)=>en,t:key=>key,action:(text,click)=>h("button",{text,click}),
    field:(_,node)=>node,cancel:()=>null,pathFor:name=>"/"+name,stateProfile:()=>({mappings:[{}]}),
    openModal(title,body,buttons){nodes.length=0;body.forEach(capture);ui.buttons=buttons;
      // Polling belongs to the live panel, outside this fixture.
      for(const n of nodes)if(n.class==="link-status")n.isConnected=false;
    }
  });
  return {...tools,ui,find:tag=>nodes.find(n=>n.tag===tag||n.class===tag)};
}

test("sharing only includes ports on opt-in and drops previous QR and command after a failed refresh",async()=>{
  const requests=[];
  const {openShareModal,ui,find}=await setupFixture(async path=>{
    requests.push(path);
    if(requests.length===3)throw Error("network lost");
    return {link:"rd://"+requests.length,qr_data_uri:"qr"+requests.length};
  });
  await openShareModal("lab");
  const checkbox=find("input"),box=find("share-content");
  assert.equal(checkbox.checked,false);
  assert.equal(requests[0],"/lab/link");
  checkbox.checked=true;
  await checkbox.change();
  assert.equal(requests[1],"/lab/link?include_mappings=true");
  assert.equal(box.children[0].src,"qr2");
  assert.equal(box.children[1].text,"rd://2");
  assert.ok(ui.buttons.every(button=>!button.disabled));
  checkbox.checked=false;
  await checkbox.change();
  assert.equal(requests[2],"/lab/link");
  assert.ok(ui.buttons.every(button=>button.disabled));
  assert.equal(box.children[0].text,"network lost");
  assert.ok(!JSON.stringify(box).includes("rd://"));
});

test("import explicitly passes the listener choice, off by default",async()=>{
  for(const accept of [false,true]){
    let sent;
    const {openImportModal,ui,find}=await setupFixture(async(_,opts)=>{sent=opts.body;return {};});
    openImportModal();
    find("textarea").value="rd://test";
    if(accept)find("input").checked=true;
    await ui.buttons.at(-1).click();
    assert.deepEqual(sent,{link:"rd://test",role:"secondary",accept_mappings:accept});
  }
});
