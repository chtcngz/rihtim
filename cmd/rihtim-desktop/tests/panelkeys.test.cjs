// Run with node --test cmd/rihtim-desktop/tests/panelkeys.test.cjs
// Rıhtım's shortcuts while a panel's iframe has the focus: the script in the tool's page
// (internal/explorer/panelkeys.js) and the window's side of it (explorer.js), over the real keymap.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (p) => readFileSync(require.resolve(p), "utf8");
const keymap = read("../frontend/keymap.js"), explorer = read("../frontend/explorer.js");
const script = read("../../../internal/explorer/panelkeys.js");
const ORIGIN = "http://127.0.0.1:5000";

class FakeKey {
  constructor(type, init) { Object.assign(this, { type, key: "", code: "" }, init); }
}
const press = (key, code, mods = "") => ({
  key, code, ctrlKey: /C/.test(mods), altKey: /A/.test(mods), shiftKey: /S/.test(mods), metaKey: /M/.test(mods),
  defaultPrevented: false, timeStamp: 0,
  preventDefault() { this.defaultPrevented = true; },
  getModifierState: (m) => m === "AltGraph" && /G/.test(mods),
});

// The page in the iframe: its listeners by phase, as the browser runs them.
function toolPage() {
  const on = { true: [], false: [] }, sent = [], heard = [];
  const parent = { postMessage: (m) => sent.push(m) };
  const child = { got: [], postMessage: (m, to) => { assert.equal(to, ORIGIN); child.got.push(m); } };
  const window = {
    parent, length: 1, 0: child,
    addEventListener(type, fn, capture = false) {
      if (type === "message") heard.push(fn);
      if (type === "keydown") on[capture].push(fn);
    },
    removeEventListener(type, fn, capture = false) { if (type === "keydown") on[capture] = on[capture].filter((f) => f !== fn); },
  };
  vm.runInContext(script, vm.createContext({ window, location: { origin: ORIGIN } }));
  return {
    window, sent, child,
    hear: (data, source, origin = ORIGIN) => heard.forEach((f) => f({ source, data, origin })),
    want: (keys, source = parent) => heard.forEach((f) => f({ source, data: { type: "rihtim-keys", keys } })),
    key(ev) { for (const phase of [true, false]) for (const f of [...on[phase]]) f(ev); return ev; },
  };
}

function rihtim(type = "redis") {
  const events = [], posted = [], doc = {};
  const frame = {
    dataset: { xpFrame: "s1" }, src: ORIGIN + "/api/explorer-proxy/s1.m/", blurred: 0,
    contentWindow: { postMessage: (m, to) => posted.push([m, to]) },
    dispatchEvent: (ev) => events.push(ev), blur() { this.blurred++; },
  };
  const document = { activeElement: frame, querySelectorAll: () => [frame], addEventListener: (t, f) => { doc[t] = f; } };
  const ctx = vm.createContext({ __: (s) => s, document, URL, KeyboardEvent: FakeKey, XP: { sessions: { s1: { id: "s1", type } } } });
  const part = explorer.slice(explorer.indexOf("// The keys that work anywhere"), explorer.indexOf("// The panel to see ("));
  vm.runInContext(keymap + "\n" + part + "\nthis.h = { KM, kmNames, kmIs, panelKeys, panelKeyMessage };", ctx);
  return { ...ctx.h, frame, document, doc, events, posted, say: (data, origin = ORIGIN, source = frame.contentWindow) => ctx.h.panelKeyMessage({ data, origin, source }) };
}

test("Ctrl+K in a panel opens the service search of the window", () => {
  const page = toolPage(), app = rihtim();
  assert.equal(page.sent.shift().type, "rihtim-keys-ask");
  app.say({ type: "rihtim-keys-ask" });
  const [msg, to] = app.posted[0];
  assert.equal(to, ORIGIN);
  page.want(msg.keys);

  for (const [ev, action] of [
    [press("k", "KeyK", "C"), "nav.services"], [press("t", "KeyT", "C"), "view.terminal"],
    [press("F", "KeyF", "CS"), "nav.findInFiles"], [press("s", "KeyS", "CA"), "view.settings"],
  ]) {
    page.key(ev);
    assert.ok(ev.defaultPrevented, action);
    assert.equal(page.sent.length, 1, action);
    assert.ok(app.say(page.sent.shift()));
    assert.ok(app.kmIs(app.events.pop(), action), action);
  }
});

test("other keys, and what the user types, stay in the panel", () => {
  const page = toolPage();
  page.sent.length = 0;
  page.want(rihtim().panelKeys("redis"));
  for (const ev of [press("k", "KeyK"), press("c", "KeyC", "C"), press("f", "KeyF", "C"), press("Escape", "Escape"), press("s", "KeyS", "CAG")]) {
    page.key(ev);
    assert.ok(!ev.defaultPrevented, ev.code);
  }
  assert.deepEqual(page.sent, []);
});

test("a key the tool uses is the tool's, also by a listener added later", () => {
  const page = toolPage();
  page.sent.length = 0;
  page.want(["Ctrl+E", "Ctrl+K"]);
  page.window.addEventListener("keydown", (ev) => { if (ev.key === "e") ev.preventDefault(); });
  page.key(press("e", "KeyE", "C"));
  assert.deepEqual(page.sent, []);
  page.key(press("k", "KeyK", "C"));
  assert.equal(page.sent.length, 1);
});

test("Shift twice goes over, but not on PostgreSQL, where datacc searches with it", () => {
  const page = toolPage(), app = rihtim("kafka");
  page.sent.length = 0;
  page.want(app.panelKeys("kafka"));
  const shift = (at) => Object.assign(press("Shift", "ShiftLeft", "S"), { timeStamp: at });
  page.key(shift(1000));
  page.key(shift(2000)); // too late
  assert.equal(page.sent.length, 0);
  page.key(shift(2200));
  assert.equal(page.sent[0].name, "Shift Shift");
  app.say(page.sent[0]);
  assert.ok(app.kmIs(app.events[0], "nav.searchEverywhere"));
  assert.ok(!app.panelKeys("postgres").includes("Shift Shift"));
});

test("Shift twice stays with a datacc that searches with it on Redis, Kafka and NATS too (0.16.0)", () => {
  for (const type of ["redis", "kafka", "nats"]) {
    const page = toolPage(), app = rihtim(type);
    page.want(app.panelKeys(type));
    page.sent.length = 0;
    const shift = (at) => Object.assign(press("Shift", "ShiftLeft", "S"), { timeStamp: at });
    // datacc's own listener marks the second press as used.
    page.window.addEventListener("keydown", (ev) => { if (ev.timeStamp === 1200) ev.preventDefault(); });
    page.key(shift(1000));
    page.key(shift(1200));
    assert.equal(page.sent.length, 0, type);
  }
});

test("a changed keymap reaches the open panels", () => {
  const app = rihtim();
  app.KM.user["nav.services"] = ["Ctrl+J"];
  app.doc["keymap:change"]();
  assert.ok(app.posted[0][0].keys.includes("Ctrl+J"));
  assert.ok(!app.posted[0][0].keys.includes("Ctrl+K"));
});

test("only the panel in front, from its own origin, with a key it was asked for", () => {
  const app = rihtim(), k = { type: "rihtim-key", name: "Ctrl+K", key: "k", code: "KeyK", ctrlKey: true };
  app.say(k, "https://evil.example");
  app.say(k, ORIGIN, {});
  app.say({ ...k, name: "Ctrl+S" }); // not a key of the whole app
  app.document.activeElement = {};
  app.say(k);
  assert.equal(app.events.length, 0);
  assert.equal(app.say({ type: "kafka-load" }), false);
  const page = toolPage();
  page.sent.length = 0;
  page.want(["Ctrl+K"], {}); // not from its parent
  page.key(press("k", "KeyK", "C"));
  assert.deepEqual(page.sent, []);
});

test("a page inside the tool's page gets the keys, and hands them over through it", () => {
  const page = toolPage(), key = { type: "rihtim-key", name: "Ctrl+K", key: "k", code: "KeyK", ctrlKey: true };
  page.sent.length = 0;
  page.hear({ type: "rihtim-keys-ask" }, page.child);
  page.want(["Ctrl+K"]);
  assert.deepEqual(page.child.got.map((m) => [...m.keys]), [[], ["Ctrl+K"]], "also those that come after it asked");
  page.hear(key, page.child);
  assert.deepEqual(page.sent, [key]);
  page.hear({ ...key, name: "Ctrl+S" }, page.child); // not asked for
  page.hear(key, page.child, "https://evil.example");
  page.hear(key, {});
  page.hear({ type: "rihtim-keys", keys: ["A"] }, page.child); // no parent of its
  assert.equal(page.sent.length, 1);
});

test("the focus leaves the panel, but not for the text size", () => {
  const app = rihtim();
  app.say({ type: "rihtim-key", name: "Ctrl+0", key: "0", code: "Digit0", ctrlKey: true });
  assert.equal(app.frame.blurred, 0);
  app.say({ type: "rihtim-key", name: "Ctrl+Shift+W", key: "W", code: "KeyW", ctrlKey: true, shiftKey: true });
  assert.equal(app.frame.blurred, 1);
});

test("the script names the keys as the keymap does", () => {
  const app = rihtim();
  const keys = [["k", "KeyK"], ["ı", "KeyI"], ["=", "Equal"], ["+", "Equal"], ["-", "Slash"], ["é", "Digit2"], ["0", "Digit0"],
    ["!", "Digit1"], ["+", "NumpadAdd"], ["0", "Numpad0"], ["ArrowUp", "ArrowUp"], [" ", "Space"], ["F3", "F3"], ["*", "Minus"], ["ş", "Semicolon"]];
  for (const [key, code] of keys) for (const mods of ["C", "CS", "CA", "M", "A"]) {
    const ev = press(key, code, mods);
    for (const name of app.kmNames(ev)) {
      const page = toolPage();
      page.sent.length = 0;
      page.want([name]);
      page.key(press(key, code, mods));
      assert.equal(page.sent[0] && page.sent[0].name, name, `${mods} ${key} ${code}`);
    }
  }
});

test("Escape closes the workspace menu and leaves the panel behind it", () => {
  const app = read("../frontend/app.js");
  const at = app.lastIndexOf('document.addEventListener("keydown"', app.indexOf("if (state.wsMenuOpen) { ev.preventDefault()"));
  let onKey;
  const ctx = vm.createContext({ state: { wsMenuOpen: true }, renderWorkspaceSwitcher() {}, document: { addEventListener: (t, f) => { onKey = f; } } });
  vm.runInContext(app.slice(at, app.indexOf("\n});", at) + 4), ctx);
  const ev = press("Escape", "Escape");
  onKey(ev);
  assert.equal(ctx.state.wsMenuOpen, false);
  assert.ok(ev.defaultPrevented); // panels.js leaves the panel only on an Escape nobody used
});
