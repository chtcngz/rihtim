// The tab rows (frontend/tabs.js) without a browser; how they look and fit is in narrow.test.cjs.
// Run with node --test cmd/rihtim-desktop/tests/tabs.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve("../frontend/" + name), "utf8");
const plain = (v) => JSON.parse(JSON.stringify(v));

test("only as many tabs go into the menu as must, and one always stays", () => {
  const ctx = vm.createContext({ document: { addEventListener() {}, getElementById: () => null } });
  vm.runInContext(read("tabs.js"), ctx);
  const hidden = (n, need) => { let asked = 0; const got = ctx.tabsHidden(n, (k) => { asked++; return k >= need; }); return [got, asked]; };
  for (let n = 2; n < 40; n++) for (let need = 1; need <= n; need++) {
    const [got, asked] = hidden(n, need);
    assert.equal(got, Math.min(need, n - 1), `${n} tabs, ${need} do not fit`);
    assert.ok(asked <= Math.ceil(Math.log2(n)), `${asked} measures for ${n} tabs`);
  }
});

function service(container, tab = "logs", more = {}) {
  const app = read("app.js");
  const ctx = vm.createContext({ __: (s) => s, state: { tab, workspace: {} } });
  vm.runInContext(app.slice(app.indexOf("function serviceTabs"), app.indexOf("// Re-renders the header only")), ctx);
  const tabs = ctx.serviceTabs({ name: "api", container, ...more });
  return { tabs: plain(tabs), html: ctx.tabButtons(tabs) };
}

test("the Terminal tab keeps its place when the container stops, and cannot be opened", () => {
  const on = service({ id: "c1", state: "running" }), off = service({ id: "c1", state: "exited" }), none = service(null);
  for (const s of [off, none]) {
    assert.deepEqual(s.tabs.map((t) => t[0]), on.tabs.map((t) => t[0]));
    assert.match(s.html, /data-tab="terminal" disabled title="Its container is not running"/);
  }
  assert.equal(on.tabs[1][0], "terminal");
  assert.doesNotMatch(on.html, /disabled/);
  assert.doesNotMatch(service({ id: "c1", state: "exited" }, "terminal").html, /disabled/, "a terminal that is open stays to be read");
});

test("Search Everywhere does not list a tab that cannot be opened", () => {
  const goto = read("goto.js"), at = goto.indexOf("for (const [tab, name, off] of serviceTabs(s))");
  assert.ok(at > 0);
  assert.match(goto.slice(at, at + 120), /if \(off\) continue;/);
});
