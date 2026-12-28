// Run with node --test cmd/rihtim-desktop/tests/kept.test.cjs
// A service's tabs and log that were shown before are there at once on coming back, and read again behind it.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8").replace(/\r\n/g, "\n");
const app = read("app.js"), kept = read("kept.js");
const cut = (from) => { const i = app.indexOf(from); assert.ok(i >= 0, from); return app.slice(i, app.indexOf("\n}\n", i) + 3); };
const settle = () => new Promise((r) => setTimeout(r, 5));

function page(calls = {}) {
  const did = [], timers = [];
  const ctx = vm.createContext({
    did, console, JSON, workspaceEpoch: 1, setTimeout: (f) => { timers.push(f); return timers.length; }, timers,
    state: { view: "service", selected: "a", tab: "env", env: { service: null, docker: [], edits: {}, host: null }, files: { service: null }, yaml: { service: null },
      logs: { box: "log", lines: [], view: [], next: {}, rest: "", stream: 0 } },
    SW: { service: null, data: null, draft: null }, swDirty: () => !!ctx.swTyped, swFromData: (d) => ({ of: d }),
    api: () => new Proxy({}, { get: (_, name) => async (...a) => { did.push(name + " " + a[0]); if (!calls[name]) return null; return calls[name](...a); } }),
    __: (s) => s, loadingNote: () => "LOADING", esc: String, anyYamlDirty: () => false, fileDirty: () => ctx.state.files.draft !== ctx.state.files.content,
    allFiles: (d) => d.files, paintYaml: () => did.push("paint yaml"), paintTree: () => did.push("paint tree"), paintSwitch: () => did.push("paint switch"), renderTab: () => did.push("tab"),
    addLines: (l, raws) => { const n = raws.map((text) => ({ text, at: "t" })); l.lines.push(...n); return n; },
    showAdded: () => did.push("added"), fillLog() {}, paintLog: (l) => did.push("log " + l.lines.map((x) => x.text).join(",")), MAX_OLDER_LINES: 10000,
  });
  vm.runInContext(kept + cut("function resetService(") + cut("async function loadEnv(") + cut("async function startLogs(") + cut("function appendLog("), ctx);
  return ctx;
}

test("the environment of a service left is taken back, and read again behind it", async () => {
  let value = "1";
  const p = page({ DockerEnv: async () => [{ key: "K", value }], HostEnv: async () => ({ vars: [] }) });
  await p.loadEnv("a");
  p.resetService();
  assert.equal(p.state.env.service, null);
  p.state.env = p.keptTake("env", "a");
  p.did.length = 0;
  await p.keptEnvAgain("a");
  assert.ok(!p.did.includes("tab"), "nothing changed: nothing is painted");
  value = "2";
  await p.keptEnvAgain("a");
  assert.ok(p.did.includes("tab"));
  assert.equal(p.state.env.docker[0].value, "2");
});

test("what is typed meanwhile stays", async () => {
  const p = page({ DockerEnv: async () => [{ key: "K", value: "new" }], HostEnv: async () => null });
  p.state.env = { service: "a", docker: [{ key: "K", value: "old" }], edits: {}, host: null };
  const again = p.keptEnvAgain("a");
  p.state.env.edits.K = "typed";
  await again;
  assert.deepEqual(Object.values(p.state.env.edits), ["typed"]);
  assert.equal(p.state.env.docker[0].value, "old");
});

test("edits that were given up do not come back", () => {
  const p = page();
  p.state.env = { service: "a", docker: [], edits: { K: "x" }, host: null };
  p.state.files = { service: "a", data: { files: [] }, content: "x", draft: "y" };
  Object.assign(p.SW, { service: "a", data: {} });
  p.swTyped = true;
  p.resetService();
  for (const kind of ["env", "files", "switch"]) assert.equal(p.keptTake(kind, "a"), undefined, kind);
});

test("a changed configuration and another workspace drop what was kept", () => {
  const p = page();
  p.keptPut("env", "a", 1); p.keptPut("logs", "a", 1);
  p.keptDrop(false);
  assert.equal(p.keptTake("env", "a"), undefined);
  assert.equal(p.keptTake("logs", "a"), 1);
  p.keptPut("logs", "a", 1);
  p.keptDrop();
  assert.equal(p.keptTake("logs", "a"), undefined);
});

test("lines from before do not stay when nothing new comes", async () => {
  const p = page({ StartLogs: async () => null });
  await p.startLogs("a");
  p.appendLog("one\n");
  await p.startLogs("b");
  p.timers.length = 0;
  await p.startLogs("a");
  p.timers.shift()(); // the log had its time to come
  assert.equal(p.state.logs.lines.length, 1);
  p.timers.shift()();
  assert.equal(p.state.logs.lines.length, 0);
  assert.equal(p.state.logs.stale, false);
});

test("only so many services are kept, the ones left longest ago go", () => {
  const p = page();
  for (let i = 0; i < 40; i++) p.keptPut("env", "s" + i, i);
  assert.equal(p.keptTake("env", "s0"), undefined);
  assert.equal(p.keptTake("env", "s39"), 39);
});

test("a log shows its lines from before until the new ones come, never both", async () => {
  const p = page();
  await p.startLogs("a");
  p.appendLog("one\ntwo\n");
  await p.startLogs("b");
  assert.equal(p.state.logs.lines.length, 0, "b has none yet");
  p.did.length = 0;
  await p.startLogs("a");
  assert.equal(p.did.find((x) => x.startsWith("log")), "log one,two");
  assert.equal(p.state.logs.stale, true);
  p.appendLog("one\ntwo\nthree\n");
  assert.deepEqual(p.state.logs.lines.map((x) => x.text).join(), "one,two,three");
  assert.equal(p.state.logs.stale, false);
  await settle();
});

test("a log known to be empty does not say that it is waited for", async () => {
  const p = page();
  await p.startLogs("a");
  p.state.logs.loaded = true;
  await p.startLogs("b");
  assert.equal(p.state.logs.loaded, false);
  await p.startLogs("a");
  assert.equal(p.state.logs.loaded, true);
});

test("a batch that ends inside its first line leaves the lines from before", async () => {
  const p = page();
  await p.startLogs("a");
  p.appendLog("one\n");
  await p.startLogs("b");
  await p.startLogs("a");
  p.appendLog("on");
  assert.equal(p.state.logs.lines.length, 1);
  p.appendLog("e\n");
  assert.equal(p.state.logs.lines.map((x) => x.text).join(), "one");
});

test("a file that is gone is left for another one", async () => {
  const p = page({ ServiceFiles: async () => ({ files: [{ path: "b" }] }) });
  p.state.tab = "files";
  p.state.files = { service: "a", data: { files: [{ path: "a" }] }, path: "a", content: "x", draft: "x" };
  await p.keptFilesAgain("a");
  assert.equal(p.state.files.data, null);
  assert.ok(p.did.includes("tab"));
});

test("a log that ends with nothing to say does not keep the lines from before", async () => {
  const p = page();
  await p.startLogs("a");
  p.appendLog("one\n");
  await p.startLogs("b");
  await p.startLogs("a");
  assert.equal(p.keptLogOver(p.state.logs), true);
  assert.equal(p.state.logs.lines.length, 0);
  assert.equal(p.keptLogOver(p.state.logs), false);
});
