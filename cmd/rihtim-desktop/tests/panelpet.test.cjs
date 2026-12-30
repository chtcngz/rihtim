// Run with node --test cmd/rihtim-desktop/tests/panelpet.test.cjs
// The mascot's part of the script the proxy puts into a panel's page (internal/explorer/panelpet.js): silent until
// the window asks, the mouse at most 16 times a second and only while it moves, the rest at once, and nothing left
// listening once told to stop. A page inside the tool's own tells it on through this one.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const script = readFileSync(require.resolve("../../../internal/explorer/panelpet.js"), "utf8");
const ORIGIN = "http://127.0.0.1:5000";

function panel() {
  const t = { now: 0, timers: new Map(), n: 0, sent: [], heard: [] };
  const on = new Map(), key = (target, type) => target.name + ":" + type;
  const target = (name) => ({
    name,
    addEventListener(type, fn) { if (type === "message" && name === "window") t.heard.push(fn); else on.set(key(this, type), fn); },
    removeEventListener(type, fn) { if (on.get(key(this, type)) === fn) on.delete(key(this, type)); },
  });
  const parent = { postMessage: (m, to) => { assert.equal(to, "*"); t.sent.push(JSON.parse(JSON.stringify(m))); } };
  const child = { got: [], postMessage: (m, to) => { assert.equal(to, ORIGIN); child.got.push(JSON.parse(JSON.stringify(m))); } };
  const frame = { contentWindow: child, getBoundingClientRect: () => ({ left: 30, top: 50 }) };
  const window = Object.assign(target("window"), { parent, length: 1, 0: child });
  const document = Object.assign(target("document"), { hidden: false, hasFocus: () => true, querySelectorAll: () => [frame] });
  vm.runInContext(script, vm.createContext({ window, document, location: { origin: ORIGIN }, Map, Math,
    setTimeout: (f, ms) => { t.timers.set(++t.n, { f, at: t.now + ms }); return t.n; }, clearTimeout: (i) => t.timers.delete(i) }));
  t.fire = (where, type, ev = {}) => { const f = on.get(where + ":" + type); if (f) f(ev); return !!f; };
  t.say = (data, source = parent, origin = ORIGIN) => t.heard.forEach((f) => f({ data, source, origin }));
  t.go = (ms) => { const end = t.now + ms; for (;;) { const due = [...t.timers].filter(([, q]) => q.at <= end).sort((a, b) => a[1].at - b[1].at)[0]; if (!due) break; t.now = due[1].at; t.timers.delete(due[0]); due[1].f(); } t.now = end; };
  t.listening = () => on.size;
  return Object.assign(t, { child, parent });
}
const moves = (t) => t.sent.filter((m) => m.ev === "move");

test("until the window asks it says nothing and listens to nothing but messages", () => {
  const t = panel();
  assert.deepEqual(t.sent, [{ type: "rihtim-pet-ask" }]);
  assert.equal(t.listening(), 0);
  t.say({ type: "rihtim-pet-on" }, {}); // from a stranger
  assert.equal(t.listening(), 0);
});

test("the mouse at most 16 times a second, its last place, and nothing once it stops", () => {
  const t = panel(); t.say({ type: "rihtim-pet-on", hz: 16 }); t.sent.length = 0;
  for (let i = 0; i < 200; i++) { t.fire("window", "pointermove", { clientX: i, clientY: 2 * i, timeStamp: t.now }); t.go(5); }
  const m = moves(t);
  assert.ok(m.length >= 14 && m.length <= 17, `${m.length} messages in a second`);
  t.go(100); const last = moves(t).at(-1); assert.deepEqual([last.x, last.y], [199, 398]);
  const n = t.sent.length; t.go(5000);
  assert.equal(t.sent.length, n, "messages while the mouse is still"); assert.equal(t.timers.size, 0, "a timer left");
  t.say({ type: "rihtim-pet-on", hz: 200 }); for (let i = 0; i < 100; i++) { t.fire("window", "pointermove", { clientX: 1, clientY: 1 }); t.go(5); }
  assert.ok(moves(t).length - m.length - 1 <= 9, "more than 16 a second when asked for more");
});

test("a press, the mouse leaving, the focus and the page hidden are told at once", () => {
  const t = panel(); t.say({ type: "rihtim-pet-on" });
  assert.deepEqual(t.sent.at(-1), { type: "rihtim-pet", ev: "focus" }, "the focus it has when asked");
  t.fire("window", "pointerdown", { clientX: 5, clientY: 6, button: 0 }); t.fire("document", "pointerleave"); t.fire("window", "blur"); t.fire("window", "focus"); t.fire("document", "visibilitychange");
  assert.deepEqual(t.sent.slice(-5).map((m) => m.ev), ["down", "leave", "blur", "focus", "vis"]);
  assert.deepEqual(t.sent.at(-5), { type: "rihtim-pet", ev: "down", x: 5, y: 6, button: 0 });
});

test("told to stop, nothing of it listens any more, and the page inside is told too", () => {
  const t = panel(); t.say({ type: "rihtim-pet-on" });
  assert.ok(t.listening() >= 6); assert.deepEqual(t.child.got.at(-1), { type: "rihtim-pet-on", hz: 16 });
  t.fire("window", "pointermove", { clientX: 1, clientY: 1 });
  t.say({ type: "rihtim-pet-off" });
  assert.equal(t.listening(), 0); assert.equal(t.timers.size, 0);
  assert.deepEqual(t.child.got.at(-1), { type: "rihtim-pet-off" });
  const n = t.sent.length; t.go(1000); assert.equal(t.sent.length, n);
});

test("a page inside the tool's own: asked, it is told; its mouse goes on moved by where its frame is", () => {
  const t = panel();
  t.say({ type: "rihtim-pet-ask" }, t.child); assert.deepEqual(t.child.got.at(-1), { type: "rihtim-pet-off" });
  t.say({ type: "rihtim-pet", ev: "move", x: 1, y: 2 }, t.child); assert.equal(moves(t).length, 0, "while off");
  t.say({ type: "rihtim-pet-on" });
  t.say({ type: "rihtim-pet", ev: "move", x: 1, y: 2 }, t.child);
  assert.deepEqual(moves(t).at(-1), { type: "rihtim-pet", ev: "move", x: 31, y: 52 });
  t.say({ type: "rihtim-pet", ev: "move", x: 1, y: 2 }, t.child, "http://evil"); assert.equal(moves(t).length, 1, "another origin");
  t.say({ type: "rihtim-pet", ev: "move", x: 1, y: 2 }, {}); assert.equal(moves(t).length, 1, "not a page inside");
});
