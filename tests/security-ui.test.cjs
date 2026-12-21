const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const script = fs.readFileSync(path.join(__dirname,"../web/static/security.js"));
const modulePromise = import("data:text/javascript;base64,"+script.toString("base64"));

function element(tag,attrs,...children) {
  return Object.assign({
    tag,hidden:false,style:{},children:children.flat().filter(Boolean),
    append(...items){this.children.push(...items);},
    prepend(item){this.children.unshift(item);},
    replaceChildren(...items){this.children=items;},
    after(item){this.extra=item;},
    focus(){}, parentNode:{},previousElementSibling:{}
  },attrs);
}
function find(node,text) {
  if (node.text===text) return node;
  for(const child of node.children||[]) {
    const match=find(child,text);
    if(match) return match;
  }
}

async function mount(t,auth,settings) {
  const {security} = await modulePromise;
  const login = Object.fromEntries(["form","user","pass","totp"].map(k=>["login-"+k,element(k)]));
  global.window={isSecureContext:false};
  global.document={getElementById:id=>login[id]};
  t.after(()=>{delete global.window;delete global.document;});
  const box=element("main",{isConnected:true});
  security({
    h:element, t:k=>k, fa:(_,en)=>en,
    action:(text,click)=>element("button",{text,click}),
    field:(text,input)=>element("label",{text},input),
    api:async url=>{assert.equal(url,"/api/v1/panel/settings");return settings;}
  },box,auth);
  await new Promise(resolve=>setImmediate(resolve));
  return {box,login};
}

test("recovery and TOTP use separate fields and clear the prior entry",async t=>{
  const {login}=await mount(t,{password_enabled:true,totp_enabled:true});
  const factor=login["login-totp"];
  const toggle=find(login["login-form"].extra,"Recovery code");
  factor.value="123456";
  toggle.click();
  assert.equal(factor.name,"recovery_code");
  assert.equal(factor.value,"");
  assert.equal(factor.maxLength,9);
  toggle.click();
  assert.equal(factor.name,"totp_code");
  assert.equal(factor.maxLength,6);
});

test("token-only login uses token rather than password",async t=>{
  const {login}=await mount(t,{token_enabled:true});
  assert.equal(login["login-pass"].name,"token");
  assert.equal(login["login-user"].parentNode.hidden,true);
});

test("no removal button for last passkey without a fallback",async t=>{
  const {box}=await mount(t,null,{config_file:"test",passkeys:[{label:"test device"}]});
  assert.ok(find(box,"test device"));
  assert.equal(find(box,"del"),undefined);
});

test("read-only tunnel controls do not block persisted account settings",async t=>{
  const {box}=await mount(t,null,{config_file:"test",controls_enabled:false,has_password:true,passkeys:[{label:"test device"}]});
  assert.ok(find(box,"del"));
  assert.ok(find(box,"enable"));
});

test("without persistent storage do not offer security changes",async t=>{
  const {box}=await mount(t,null,{has_password:true,totp_enabled:true});
  for(const text of ["password","disable","New codes","Register passkey"])
    assert.equal(find(box,text),undefined);
});
