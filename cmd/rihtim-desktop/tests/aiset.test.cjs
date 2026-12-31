// Run with node --test cmd/rihtim-desktop/tests/aiset.test.cjs
// App Settings › AI: the Claude CLI's settings file as fields and as JSON.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8").replace(/\r\n/g, "\n");
const TEXT = '{\n  "env": {\n    "ANTHROPIC_AUTH_TOKEN": "•••• 7f2a"\n  }\n}\n';
const FILE = { path: "~/.claude/settings.json", new: false, stamp: "s1", text: TEXT, url: "https://llm.example", key: "•••• 7f2a", keyName: "ANTHROPIC_AUTH_TOKEN", model: "qwen", modelName: "model", helper: false, managed: [] };

// A window with that tab open; what goes to the Go side is kept in x.did.
async function world(file = {}, more = {}) {
  const did = [], on = {};
  const x = vm.createContext({
    did, __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]), esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    state: { view: "settings" }, PF: { tab: "ai" }, IC: { eye: "" }, AI_ICONS: { check: "", again: "" }, AI: { models: { names: ["old"] }, first: false, lang: "en" }, I18N_LANGS: [["en", "English"], ["tr", "Türkçe"]], aiLookWhere: async () => { x.AI.goes = x.goes; }, aiGoesText: () => (x.AI.goes ? `goes to ${x.AI.goes.to}` : ""), aiSetLang: (v) => did.push(["lang", v]), aiSetFirst: (v) => did.push(["first", v]),
    paintPrefs() { x.painted = (x.painted || 0) + 1; }, codeEditor: (o) => `[editor ${o.text.length}]`, toast: (...t) => did.push(["toast", ...t]), kmIs: () => false, morphHTML() {},
    document: { addEventListener: (type, fn) => (on[type] ||= []).push(fn), getElementById: () => null, querySelector: () => null },
    api: () => ({
      AIVersion: async () => ({ path: "/bin/claude", version: "2.1.358" }),
      AISettings: async (show) => ({ ...FILE, ...file, ...(show ? { key: "secret-7f2a", text: TEXT.replace("•••• 7f2a", "secret-7f2a") } : {}) }),
      AIEditSettings: async (text, stamp, fields, show) => { did.push(["edit", { ...fields }, show]); if (x.refuse) throw x.refuse; return { ...FILE, ...fields, text: Object.keys(fields).length ? text.replace("}\n}", `},\n  "x": 1\n}`) : text }; },
      AISaveSettings: async (text, stamp) => { did.push(["save", text, stamp]); return "settings.json.bak"; },
      AITryServer: async (text) => { did.push(["try"]); return { server: "llm.example", names: ["glm", "qwen"], default: "qwen" }; },
      ...more,
    }),
  });
  x.on = on;
  vm.runInContext(read("aiset.js") + "\nObject.assign(this, { AS, asOpen, asRead, asDirty, asValid, asTry, asSave, asView, asCancel, asChanged, asInput, asFoot, asDo, asDraft, pfAI });", x);
  await x.asOpen();
  return x;
}
const type = (x, field, value) => x.asInput({ id: "", tagName: "INPUT", value, dataset: { asField: field } });

test("the tab shows the CLI, the file's fields and a covered key", async () => {
  const x = await world();
  const html = x.pfAI();
  for (const want of [/Version 2\.1\.358/, /~\/\.claude\/settings\.json/, /value="https:\/\/llm\.example"/, /value="•••• 7f2a"/, /Show before sending/]) assert.match(html, want);
  assert.match(x.asFoot(), /data-as="save" disabled/);
});

test("a field is saved through the draft, by the file it was read from", async () => {
  const x = await world();
  type(x, "url", " https://new.example ");
  assert.equal(x.asDirty(), true);
  assert.match(x.asFoot(), /data-as="save" >/);
  await x.asSave();
  assert.deepEqual(x.did.slice(0, 2).map((d) => d[0]), ["edit", "save"]);
  assert.equal(x.did[0][1].url, "https://new.example");
  assert.equal(x.did[1][2], "s1");
  assert.match(x.did[2].join(" "), /settings\.json\.bak/);
  assert.deepEqual([x.asDirty(), x.AI.models], [false, null]); // the panel asks the new server
  // What is as it was is no change.
  type(x, "url", "x"); type(x, "url", FILE.url);
  assert.equal(x.asDirty(), false);
});

test("what cannot be saved stays, and says why", async () => {
  const x = await world();
  x.refuse = "a key has no spaces in it";
  type(x, "key", "a b");
  await x.asSave();
  assert.deepEqual([x.did.some((d) => d[0] === "save"), x.AS.edits.key, x.asDirty(), x.AS.stale], [false, "a b", true, false]);
  assert.match(x.asFoot(), /a key has no spaces in it/);
  // Another program changed the file: reading it again is offered.
  const y = await world({}, { AISaveSettings: async () => { throw "changed"; } });
  type(y, "url", "https://b");
  y.AS.base.stamp = "older"; // the file on disk is another one now
  await y.asSave();
  assert.match(y.asFoot(), /changed.*Read the file again/s);
  await y.asRead();
  assert.deepEqual([y.asDirty(), y.AS.error], [false, ""]);
});

test("JSON: only valid text can be saved, the changed lines are counted", async () => {
  const x = await world();
  await x.asView(true);
  assert.match(x.pfAI(), /\[editor/);
  const typed = (value) => x.asInput({ id: "as-json", value, dataset: {} });
  typed(TEXT.replace("  }\n}", "  },\n  \"model\": \"m\"\n}"));
  assert.match(x.asFoot(), /Valid JSON, 2 lines changed/);
  for (const bad of ["{", "[]", "", "3", "null"]) {
    typed(bad);
    assert.match(x.asFoot(), /Not valid JSON[^]*data-as="save" disabled/, bad);
  }
  x.asCancel();
  assert.deepEqual([x.AS.now.text, x.asDirty()], [TEXT, false]);
});

test("a broken file opens as JSON, a draft that is not saved is not read over", async () => {
  const x = await world({ error: "the settings are not valid JSON, look at line 3", text: "{ oops" });
  assert.equal(x.AS.json, true);
  const y = await world();
  type(y, "model", "glm");
  await y.asOpen();
  assert.equal(y.AS.edits.model, "glm");
});

test("the trial names the server's models, and they can be chosen from", async () => {
  const x = await world();
  await x.asTry();
  assert.match(x.pfAI(), /Connected to the server, 2 models[^]*<option selected>qwen/);
  x.asInput({ id: "", tagName: "SELECT", value: " type", dataset: { asField: "model" } });
  assert.match(x.pfAI(), /<input type="text" data-as-field="model"/);
  assert.equal(x.asDirty(), false);
  const y = await world({}, { AITryServer: async () => ({ names: [], error: "refused <key>" }) });
  await y.asTry();
  assert.match(y.pfAI(), /refused &lt;key&gt;/);
  // A refusal later does not take the list away.
  x.api = y.api;
  x.AS.typing = false;
  await x.asTry();
  assert.match(x.pfAI(), /refused[^]*<option >glm/);
});

test("keys are shown on request, and covered again when the tab was left", async () => {
  const x = await world();
  await x.asDo("show", () => x.asDraft(true));
  assert.deepEqual([x.AS.show, x.AS.base.key], [true, "secret-7f2a"]);
  x.AS.now = { ...x.AS.base };
  x.state.view = "service";
  for (const fn of x.on.click) fn({ target: { closest: () => null } });
  assert.deepEqual([x.AS.show, x.AS.now], [false, null]);
});

test("what the company sets is told and cannot be typed; without the CLI only that is said", async () => {
  const x = await world({ managed: ["url"] });
  assert.match(x.pfAI(), /managed-settings\.json[^]*Set by your company[^]*data-as-field="url"[^>]*disabled/);
  const y = await world({ new: true }, { AIVersion: async () => ({ path: "", version: "" }) });
  assert.match(y.pfAI(), /Not installed on this computer/);
  assert.doesNotMatch(y.pfAI(), /data-as-field|data-as="try"/);
});

test("changed lines", async () => {
  const x = await world();
  for (const [a, b, n] of [["a\nb\nc", "a\nx\nc", 1], ["a\nb", "a\nb\nc", 1], ["a\nb\nc", "a\nc", 1], ["a", "a", 0], ["a\nb\nc\nd", "x\nb\nc\ny", 2]]) assert.equal(x.asChanged(a, b), n, `${a} / ${b}`);
});

test("the language of the answers is chosen here", async () => {
  const x = await world();
  assert.match(x.pfAI(), /id="as-lang"[^]*<option value="" >Same as the interface<\/option><option value="en" selected>English<\/option><option value="tr" >Türkçe/);
  for (const fn of x.on.change) fn({ target: { id: "as-lang", value: "tr" } });
  assert.deepEqual([x.did.at(-1), x.asDirty()], [["lang", "tr"], false]); // no setting of the CLI's file
});

test("the tab says where questions go, and how to have them go to a server", async () => {
  const x = await world({ url: "" });
  x.goes = { to: "anthropic", by: "account" };
  await x.asRead();
  assert.match(x.pfAI(), /note warn" id="as-goes">goes to anthropic No server address is set/);
  x.goes = { to: "server", name: "llm.example" };
  type(x, "url", "https://llm.example");
  await x.asSave();
  assert.match(x.pfAI(), /note " id="as-goes">goes to server</);
});
