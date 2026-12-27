// Run with node --test cmd/rihtim-desktop/tests/reload.test.cjs
// "Reload the UI" of a panel: its page is loaded again, and the panel is opened anew when its tool is gone.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/explorer.js"), "utf8").replace(/\r\n/g, "\n");
const cut = (from) => { const i = src.indexOf(from); assert.ok(i >= 0, from); return src.slice(i, src.indexOf("\n}\n", i) + 3); };

function panel({ alive = true, type = "redis", target = "c1", now = "c2", draft = null } = {}) {
  const did = [], s = { id: "s1", type, targetId: target };
  const ctx = vm.createContext({
    did, XP: { active: "s1", order: ["s1"], sessions: { s1: s } }, CSS: { escape: String },
    api: () => ({ ExplorerAlive: async () => { if (alive instanceof Error) throw alive; return alive; } }),
    document: { querySelector: () => ({ remove: () => did.push("frame") }) }, paintExplorer: () => did.push("paint"),
    closeExplorer: (id) => { did.push("close " + id); delete ctx.XP.sessions[id]; },
    openExplorer: (...a) => did.push("open " + a.join(",")), openNATSAddress: () => did.push("nats"), configureKafka: () => did.push("ask kafka"),
    isKafka: (x) => x.type === "kafka", kafkaDraft: () => draft, kafkaDraftKey: (x) => "key:" + x,
    panelList: () => [{ id: "s1" }], panelContainer: (p) => (p ? now : ""),
  });
  vm.runInContext(cut("function xpReopen(") + cut("async function xpReload("), ctx);
  return ctx;
}

test("a tool that runs has its page loaded again", async () => {
  const p = panel();
  await p.xpReload("s1");
  assert.deepEqual(p.did, ["frame", "paint"]);
});

test("one that is gone is opened anew, on the container the service has now", async () => {
  const p = panel({ alive: false });
  await p.xpReload("s1");
  assert.deepEqual(p.did, ["close s1", "open c2,false,"]);
  const gone = panel({ alive: false, now: "" });
  await gone.xpReload("s1");
  assert.deepEqual(gone.did, ["close s1", "open c1,false,"]);
});

test("a Kafka or a NATS given by its address keeps it, or asks for it", async () => {
  const typed = panel({ alive: false, type: "kafka", target: "external-1", now: "", draft: "typed" });
  await typed.xpReload("s1");
  assert.deepEqual(typed.did, ["close s1", "open key:external-1,true,typed"]);
  const forgotten = panel({ alive: false, type: "kafka", target: "external-1", now: "" });
  await forgotten.xpReload("s1");
  assert.deepEqual(forgotten.did, ["close s1", "ask kafka"]);
  const nats = panel({ alive: false, type: "nats", target: "external-2", now: "" });
  await nats.xpReload("s1");
  assert.deepEqual(nats.did, ["close s1", "nats"]);
});

test("one that cannot be asked about is only loaded again; one closed meanwhile is left", async () => {
  const p = panel({ alive: Error("no engine") });
  await p.xpReload("s1");
  assert.deepEqual(p.did, ["frame", "paint"]);
  const q = panel({ alive: false }), waiting = q.xpReload("s1");
  delete q.XP.sessions.s1;
  await waiting;
  assert.deepEqual(q.did, []);
});
