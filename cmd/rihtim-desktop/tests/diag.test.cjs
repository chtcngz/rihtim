// Run with node --test cmd/rihtim-desktop/tests/diag.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const source = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8");

function page(app = {}) {
  const heard = {}, rows = [], timers = [];
  let now = 1e6;
  const window = { addEventListener: (t, f) => { heard[t] = f; }, go: { main: { App: { WindowLog: async (r) => { rows.push(...r); }, ...app } } } };
  const context = vm.createContext({ window, navigator: { userAgent: "Edg/143" }, performance: { now: () => now }, Date: { now: () => now }, setTimeout: (f) => timers.push(f), Proxy, console });
  vm.runInContext(source("diag.js") + "\nthis.calls = diagCalls; this.log = diagLog; this.mark = diagMark;", context);
  return { context, window, heard, rows, pass: (ms) => { now += ms; }, run: () => { while (timers.length) timers.shift()(); return rows; } };
}
const el = (tag, id, dataset) => { const e = { tagName: tag, id, dataset }; e.closest = () => e; return e; };

test("a call that fails is written by its name, without what it was given, and still fails", async () => {
  const p = page({ SignIn: async () => { throw "wrong password"; }, Up: async () => "t1" });
  const api = p.context.calls(p.window.go.main.App);
  await assert.rejects(async () => { await api.SignIn("ayse", "hunter2"); }, (e) => e === "wrong password");
  assert.equal(await api.Up(), "t1");
  assert.equal(p.context.calls(p.window.go.main.App), api, "one wrapper, not one for each use");
  p.heard.unhandledrejection({ reason: "wrong password" });
  const failed = p.run().filter((r) => r.text !== "the page opens");
  assert.equal(failed.length, 1, "told once");
  assert.equal(failed[0].name, "SignIn");
  assert.equal(failed[0].detail, "wrong password");
  assert.doesNotMatch(JSON.stringify(p.rows), /hunter2|ayse/);
});

test("a slow call is written, one that waits for the person is not", async () => {
  const p = page({ Status: async () => p.pass(20000), ChooseFolder: async () => p.pass(20000) });
  const api = p.context.calls(p.window.go.main.App);
  await api.Status(); await api.ChooseFolder();
  await new Promise(setImmediate);
  assert.deepEqual(p.run().filter((r) => r.text === "slow call").map((r) => r.name), ["Status"]);
});

test("a fault of the page is written with its stack", () => {
  const p = page();
  p.heard.error({ error: { stack: "TypeError: x\n at app.js:3" }, target: p.window });
  p.heard.unhandledrejection({ reason: { stack: "Error: y\n at b" } });
  p.heard.error({ target: { tagName: "SCRIPT", src: "app.js" } });
  assert.deepEqual(p.run().filter((r) => r.level === "error").map((r) => r.detail), ["TypeError: x\n at app.js:3", "Error: y\n at b", "app.js"]);
});

test("a click is its button's mark; a name in it is left out", () => {
  const p = page();
  assert.equal(p.context.mark(el("BUTTON", "", { view: "docker" })), "button view:docker");
  assert.equal(p.context.mark(el("BUTTON", "go", { path: "C:\\Acme\\x", svc: "Acme_1" })), "button #go path svc");
});

test("a flood of the page is cut, and told", () => {
  const p = page();
  for (let i = 0; i < 1000; i++) p.context.log("error", "x" + i);
  assert.equal(p.run().length, 120);
  p.pass(61000);
  p.context.log("info", "after");
  const last = p.run().slice(-2);
  assert.match(last[0].text, /more to say/);
  assert.equal(last[0].detail, "881");
});

test("the dialog shows the words kept and a crash, and says where the report went", () => {
  const context = vm.createContext({ esc: (s) => String(s).replace(/</g, "&lt;"), IC: { folder: "", copy: "" }, __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]),
    document: { addEventListener() {} }, window: { addEventListener() {} } });
  vm.runInContext(source("diagreport.js") + "\nthis.dialog = diagDialogHTML; this.done = diagDoneHTML; this.words = diagWords;", context);
  assert.match(context.dialog({ words: ["Acme", "Yıldız"], crashed: true }), /value="Acme, Yıldız"[^]*/);
  assert.match(context.dialog({ words: [], crashed: true }), /ended unexpectedly/);
  assert.doesNotMatch(context.dialog({ words: [] }), /ended unexpectedly/);
  assert.doesNotMatch(context.dialog({ words: [] }), /id="dg-logs" checked/);
  assert.match(context.dialog({ words: [] }), /workspace's files are not in it/);
  assert.match(context.done({ path: "C:\\<x>.txt", kb: 12, names: "" }), /12 KB[^]*C:\\&lt;x>\.txt/);
  assert.deepEqual([...context.words(" Acme, ,Yıldız\nX ")], ["Acme", "Yıldız", "X"]);
});
