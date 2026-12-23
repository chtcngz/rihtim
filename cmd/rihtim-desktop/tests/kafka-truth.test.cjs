// Run with node --test cmd/rihtim-desktop/tests/kafka-truth.test.cjs
// What the Kafka screen shows must be what Kafka holds.
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const {readFileSync} = require("node:fs");
const load = name => readFileSync(require.resolve("../../kafka-agent/" + name), "utf8").replace(/\r\n/g, "\n");
const cut = (src, from, to) => { const i = src.indexOf(from); assert.ok(i >= 0, from); return src.slice(i, src.indexOf(to, i)); };
const plain = v => JSON.parse(JSON.stringify(v));

function extras() {
  const ctx = {T: s => s, TextDecoder, atob};
  vm.runInNewContext(cut(load("ui.js"), "function decode", "function showRecord") + cut(load("extras.js"), "function decodedValue", "function searchable") +
    cut(load("extras.js"), "// Preserve large", "const pad") + cut(load("extras.js"), "// What differs", "function compareRows"), ctx);
  return ctx;
}
const b64 = s => Buffer.from(s).toString("base64");

test("the tree tells a number from text, and keeps every digit", () => {
  const {parseExact, leaf} = extras();
  const v = parseExact('{"n":9007199254740993,"s":"9007199254740993","e":1.0e400,"z":1.50,"b":false,"x":null}');
  assert.deepEqual(["n", "s", "e", "z", "b", "x"].map(k => leaf(v[k])), ["9007199254740993", '"9007199254740993"', "1.0e400", "1.50", "false", "null"]);
});
test("a field written twice is not hidden by the tree", () => {
  const {parseExact} = extras();
  assert.equal(parseExact('{"a":1,"a":2}'), null);
  assert.equal(parseExact('{"o":[{"k":1,"k":1}]}'), null);
  assert.ok(parseExact('{"a:b":"x:\\":y","o":[{"k":1},{"k":2}],"__proto__":3}'));
  assert.equal(parseExact("not json"), null);
});
test("comparing two records speaks of keys, headers, bytes and null", () => {
  const {difference} = extras();
  const r = {Key: b64("k"), Value: b64('{"a":1}'), Headers: null};
  assert.match(difference(r, {...r}), /^Same key, value and headers/);
  assert.match(difference(r, {...r, Value: b64('{ "a": 1 }')}), /Same content, different bytes/);
  assert.match(difference(r, {...r, Key: null}), /Different keys/);
  assert.match(difference(r, {...r, Headers: [{Key: "h", Value: ""}]}), /Different headers/);
  assert.match(difference({...r, Value: null}, {...r, Value: b64("∅ null")}), /Same content, different bytes/);
  assert.match(difference(r, {...r, Value: b64('{"a":2}')}), /- 2 .*1\n\+ 2 .*2/);
});

function page() {
  const elements = new Map(), pending = [];
  const element = () => ({children: [], value: "", classList: {toggle() {}}, setAttribute() {}, append(...x) { this.children.push(...x); }, replaceChildren(...x) { this.children = x; }, get childElementCount() { return this.children.length; }});
  const get = id => { if (!elements.has(id)) elements.set(id, element()); return elements.get(id); };
  const ctx = {T: s => s, turkish: false, preferences: {favorites: []}, favoritesOnly: false, onCluster() {}, setView() {}, drawScale() {}, marked() {}, fitColumns() {}, view: "groups", scan: null,
    grid: (c, rows) => ({rows}), lagBar() {}, plot(host, title, points) { host.replaceChildren(points.at(-1).label); }, document: {getElementById: get, createElement: element, addEventListener() {}},
    TextDecoder, atob, URLSearchParams, AbortController, Option: function (t, v) { this.value = v; }, setTimeout: () => 1, clearTimeout() {}, window: undefined,
    apiGet: path => ctx.fetchJSON(path), node: undefined,
    fetch: path => new Promise(resolve => pending.push({path, resolve}))};
  delete ctx.window; delete ctx.node;
  const actions = load("actions.js");
  vm.runInNewContext(cut(actions, "let monitorTimer", "function cancelSearch") + "function cancelSearch(){}\n" + load("ui.js") + cut(actions, "function trackLag", "async function monitor"), ctx);
  const settle = () => new Promise(r => setImmediate(r));
  return {ctx, get, pending,
    answer: async (req, data) => { req.resolve({ok: true, json: async () => data}); await settle(); },
    refuse: async (req, text) => { req.resolve({ok: false, status: 403, text: async () => text}); await settle(); }};
}
const row = (Topic, Lag, Problem = "") => ({Topic, Partition: 0, Commit: "1", End: "2", Lag, Problem});
test("a group's lag never stands under another group's name or a failed read", async () => {
  const {ctx, get, pending, answer, refuse} = page();
  pending.length = 0;
  get("groupList").value = "one";
  ctx.showLag();
  await answer(pending.shift(), [row("t", "5")]);
  const members = pending.shift();
  assert.equal(get("lagData").childElementCount, 1);
  assert.deepEqual(plain(get("history").children), ["5"]);
  get("groupList").value = "two";
  ctx.showLag();
  assert.equal(get("lagData").childElementCount, 0, "the first group's table is gone at once");
  assert.equal(get("history").childElementCount, 0);
  await answer(members, {State: "Stable", Members: []});
  assert.equal(get("lagData").childElementCount, 0, "the first group's members came late");
  await answer(pending.shift(), [row("t", "7")]);
  await answer(pending.shift(), {State: "Empty", Members: []});
  assert.equal(get("lagData").childElementCount, 2);
  ctx.showLag();
  assert.equal(get("lagData").childElementCount, 2, "the same group stays while it is read again");
  await refuse(pending.shift(), "denied");
  assert.equal(get("lagData").childElementCount, 0, "numbers that could not be read again are not shown");
  assert.equal(get("history").childElementCount, 0);
});
test("a total that misses a partition is not given", async () => {
  const {ctx, get, pending, answer} = page();
  pending.length = 0;
  get("groupList").value = "one";
  ctx.showLag();
  await answer(pending.shift(), [row("t", "5"), row("u", "", "no commit")]);
  assert.match(get("history").children[0].textContent, /Total lag is not known.*1/);
});
test("every text written by the scripts has a Turkish one", () => {
  const src = load("extras.js"), ctx = {};
  vm.runInNewContext("this.tr = " + src.slice(src.indexOf("const tr = ") + 11, src.indexOf("function T(")), ctx);
  const same = new Set(["Schema Registry", "Partition", "Offset", "Topic", "Host", "Base64", "JSON"]);
  const texts = ["ui.js", "extras.js", "actions.js", "admin.js"].flatMap(f => [...load(f).matchAll(/\bT\("([^"]+)"\)|\b(?:action|notice|modal)\("([^"]+)"/g)].map(m => m[1] ?? m[2]));
  assert.deepEqual([...new Set(texts)].filter(s => !same.has(s) && !Object.hasOwn(ctx.tr, s)), []);
});
