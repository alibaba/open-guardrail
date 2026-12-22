const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");
const source = readFileSync(join(__dirname, "static/overview.js"), "utf8");

function page(api) {
  function element(tag) {
    return { tag, children: [], dataset: {}, classList: {add(){}}, setAttribute() {},
      append(...items) { this.children.push(...items); },
      replaceChildren(...items) { this.children = items; } };
  }
  const elements = new Map();
  function getElementById(id) {
    if (!elements.has(id)) elements.set(id, element(id));
    return elements.get(id);
  }
  const ctx = {window: {}, document: {getElementById, createElement: element}, api, language:"en", t:key => key};
  vm.runInNewContext(source, ctx);
  function nodes(root) { return [root, ...root.children.flatMap(nodes)]; }
  return {ui:ctx.window.OverviewUI, nodes:()=>nodes(getElementById("overview-content")), el:getElementById};
}

test("empty overview only reads one scoped snapshot, previews stay local", async () => {
  const calls = [];
  const p = page(async (...args) => { calls.push(args); return {items:[], more:false}; });
  await p.ui.show();
  p.nodes().find(n=>n.textContent === "overviewClean").onclick();
  assert.ok(p.nodes().some(n=>n.textContent === "python3 examples/cleanup-demo/demo.py"));
  assert.deepEqual(calls,[["/console/overview.json"]]);
});

test("truncated sample distinguishes uncovered days, decisions, results and encoded links", async () => {
  const createdAt = Math.floor(Date.now()/1000);
  const item = {id:"run_a",sceneKey:"<img>",createdAt,status:"FINISHED",decision:"DENY",result:"UNKNOWN"};
  const p = page(async () => ({items:[item,{...item,id:"run_b",createdAt:createdAt-9*86400}],more:true}));
  await p.ui.show();
  const all = p.nodes();
  for (const name of ["overviewPartial","overviewUnknown","DENY","UNKNOWN","1"]) {
    assert.ok(all.some(n=>String(n.textContent)===name),name);
  }
  assert.ok(all.some(n=>n.href==="#/runs/run_a"));
  assert.ok(all.some(n=>n.href==="#/runs?sceneKey=%3Cimg%3E"));
  assert.ok(!all.some(n=>n.href==="#/runs/run_b" || Object.hasOwn(n,"innerHTML")));
  item.id = "run_c";
  const q = page(async () => ({items:[item],more:true}));
  await q.ui.show();
  assert.equal(q.nodes().filter(n=>n.textContent==="—").length,6);
  assert.ok(q.nodes().some(n=>n.textContent==="1+"));
});

test("an error is not an empty workspace and old responses cannot replace a newer one", async () => {
  let resolve;
  const slow = new Promise(r=>{resolve=r;});
  let calls = 0;
  const p = page(async () => { if (++calls===1) return slow; throw Error("private"); });
  const first = p.ui.show();
  assert.equal(p.el("overview-message").textContent,"overviewWait");
  await p.ui.show();
  resolve({items:[],more:false});
  await first;
  assert.equal(p.el("overview-message").textContent,"overviewError");
  assert.equal(p.nodes().length,1);
});
