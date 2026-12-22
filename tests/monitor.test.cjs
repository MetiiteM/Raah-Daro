// Exercise the polling lifecycle without a browser, a network or npm packages.
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");
const source = fs.readFileSync(path.join(__dirname,"../web/src/js/04-monitor.js"),"utf8");

function mount(logs=false) {
  const pending = [];
  let tick;
  function h(tag, attrs, ...children) {
    return Object.assign({
      tag, children, value:"", selectedIndex:0, isConnected:true,
      setAttribute() {},
      append(...nodes) { this.children.push(...nodes); },
      replaceChildren(...nodes) { this.children=nodes; },
      get textContent() { return this.text || this.children.map(c=>c.textContent).join(" "); },
      set textContent(text) { this.text=text; }
    },attrs);
  }
  const root = h("section");
  const ctx = vm.createContext({
    AbortSignal, document:{hidden:false}, state:{lang:"en"},
    h, $:()=>root, clear:el=>el.replaceChildren(),
    input:()=>h("input"), select:()=>h("select"),
    action:(text,click)=>h("button",{text,click}),
    fa:(_,en)=>en, t:k=>k, badge:text=>h("span",{text}),
    field:(_,el)=>el, pair:(...els)=>h("div",{},...els),
    setInterval:fn=>tick=fn, clearInterval:()=>tick=null,
    api:url=>new Promise((resolve,reject)=>pending.push({url,resolve,reject}))
  });
  vm.runInContext(source,ctx);
  ctx.monitor(logs);
  const [filters,query,toolbar,feed]=root.children;
  const [buttons,status]=toolbar.children;
  const [pause,refresh]=buttons.children;
  const [sourceSelect,level]=filters.children;
  return {ctx,pending,query,sourceSelect,level,pause,refresh,status,feed,timer:()=>tick};
}

const settle = () => new Promise(resolve=>setImmediate(resolve));

test("doctor shortcut opens logs and pause ignores pending responses",async()=>{
  const m=mount(true);
  assert.match(m.pending[0].url,/logs\?tail=100$/);
  m.pause.click();
  m.pending[0].resolve({entries:[{msg:"late"}]});
  await settle();
  assert.equal(m.status.textContent,"Paused");
  assert.doesNotMatch(m.feed.textContent,/late/);
  m.pause.click();
  assert.equal(m.pending.length,2);
});

test("late events cannot replace logs and failed refresh preserves the snapshot",async()=>{
  const m=mount();
  m.sourceSelect.selectedIndex=1;
  m.sourceSelect.onchange();
  assert.match(m.pending[1].url,/logs\?tail=100$/);
  m.pending[1].resolve({entries:[{ts:"2026-01-01T00:00:00Z",component:"panel",level:"ERROR",msg:"disk full"}]});
  await settle();
  m.pending[0].resolve({events:[]});
  await settle();
  assert.match(m.feed.textContent,/disk full/);
  m.refresh.click();
  m.pending[2].reject(new Error("offline"));
  await settle();
  assert.match(m.feed.textContent,/disk full/);
  assert.equal(m.status.textContent,"Refresh failed");
});

test("polling skips pending, paused and hidden pages and stops on exit",async()=>{
  const m=mount();
  m.timer()();
  assert.equal(m.pending.length,1);
  m.pending[0].resolve({events:[
    {type:"health",severity:"warn",message:"slow"},
    {type:"peer",severity:"critical",message:"unavailable"}
  ]});
  await settle();
  assert.match(m.feed.children[0].textContent,/unavailable/);
  m.level.selectedIndex=2;
  m.level.value="ERROR";
  m.level.onchange();
  assert.equal(m.feed.children.length,1);
  m.query.value="slow";
  m.query.oninput();
  assert.equal(m.feed.textContent,"No matches");
  m.pause.click();
  m.timer()();
  assert.equal(m.pending.length,1);
  m.pause.click();
  assert.equal(m.pending.length,2);
  m.pending[1].resolve({events:[]});
  await settle();
  m.ctx.document.hidden=true;
  m.timer()();
  assert.equal(m.pending.length,2);
  m.ctx.stopMonitor();
  assert.equal(m.timer(),null);
});
