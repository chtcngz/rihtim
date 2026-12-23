// Run with node --test cmd/rihtim-desktop/tests/kafka-session.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const {readFileSync} = require("node:fs");
const read = path => readFileSync(require.resolve(path), "utf8").replace(/\r\n/g, "\n");
const cut = (src, from, to) => {
  const start = src.indexOf(from), end = src.indexOf(to, start);
  assert.ok(start >= 0 && end > start, from);
  return src.slice(start, end);
};
const plain = v => JSON.parse(JSON.stringify(v));

test("saved connections keep addresses only, newest first, without duplicates", () => {
  const ctx = {};
  vm.runInNewContext(cut(read("../frontend/explorer.js"), "function kafkaProfiles", "function configureKafka"), ctx);
  // The first version stored one object; damaged data must not block the dialog.
  assert.equal(ctx.kafkaProfiles('{"bootstrap":"a:1"}').length, 1);
  for (const raw of [null, "null", "{broken", "3"]) assert.equal(ctx.kafkaProfiles(raw).length, 0, String(raw));

  const login = {bootstrap:"a:1", network:"n", registry:"http://r", tlsPort:"", ca:"CA", cert:"C", key:"K",
    username:"u", password:"p", registryUser:"ru", registryPassword:"rp", manage:true};
  let list = ctx.rememberKafka([], login);
  assert.deepEqual(plain(list), [{bootstrap:"a:1", network:"n", registry:"http://r", tlsPort:"", tls:true}]);
  list = ctx.rememberKafka(plain(list), {...login, bootstrap:"b:1"});
  list = ctx.rememberKafka(plain(list), login);
  assert.deepEqual(plain(list).map(p => p.bootstrap), ["a:1", "b:1"]);
  for (let i = 0; i < 30; i++) list = ctx.rememberKafka(list, {bootstrap:"x:" + i});
  assert.equal(list.length, 20);
});

test("addresses that carry credentials are refused", () => {
  const ctx = {};
  vm.runInNewContext(cut(read("../frontend/explorer.js"), "function kafkaProfiles", "function configureKafka"), ctx);
  assert.equal(ctx.kafkaAddressOK("", "a:9092,b:9092"), true);
  assert.equal(ctx.kafkaAddressOK("https://registry:8081/path", undefined), true);
  for (const [registry, bootstrap] of [["http://u:p@r", ""], ["ftp://r", ""], ["http://r?token=1", ""], ["", "u:p@a:1"], ["", "https://a:1"]])
    assert.equal(ctx.kafkaAddressOK(registry, bootstrap), false, registry + bootstrap);
});

function agentRequests(replies) {
  const paths = [];
  const ctx = {AbortController, TypeError, setTimeout: fn => { setImmediate(fn); return 1; },
    fetch: async path => { paths.push(path); const [status, body] = replies.shift(); return {ok: status === 200, status, text: async () => body, json: async () => body}; }};
  vm.runInNewContext(cut(read("../../kafka-agent/ui.js"), "async function fetchJSON", "async function load("), ctx);
  return {ctx, paths};
}
test("background reads survive a busy agent but never repeat a definite refusal", async () => {
  const busy = agentRequests([[429, "Busy"], [502, "EOF"], [200, {ok:1}]]);
  assert.deepEqual(await busy.ctx.fetchJSON("end"), {ok:1});
  assert.equal(busy.paths.length, 3);
  for (const text of ["topic or cluster changed, refresh", "offset outside [1, 2]", "SASL_AUTHENTICATION_FAILED", "read incomplete (offsets may be compacted)"]) {
    const refused = agentRequests([[502, text], [200, {}]]);
    await assert.rejects(refused.ctx.fetchJSON("records"), e => e.message === text);
    assert.equal(refused.paths.length, 1, text);
  }
  const down = agentRequests([[502, "EOF"], [502, "EOF"], [502, "EOF"], [200, {}]]);
  await assert.rejects(down.ctx.fetchJSON("end"));
  assert.equal(down.paths.length, 3);
});

test("automatic refreshes wait for a scan or a read and then resume", () => {
  const timers = [];
  const ctx = {setTimeout: fn => timers.push(fn)};
  vm.runInNewContext(cut(read("../../kafka-agent/actions.js"), "function whenIdle", "function resetMonitor"), ctx);
  let busy = true, live = true, runs = 0;
  ctx.whenIdle(5000, () => live, () => busy, () => {}, () => runs++);
  timers.shift()();
  assert.equal(runs, 0);
  assert.equal(timers.length, 1, "still scheduled while busy");
  busy = false;
  timers.shift()();
  assert.equal(runs, 1);
  ctx.whenIdle(5000, () => live, () => busy, () => {}, () => runs++);
  live = false;
  timers.shift()();
  assert.equal(runs + timers.length, 1, "a closed panel stops for good");
});

function explorerPanel(open) {
  const calls = [];
  const ctx = {pendingKafka: new Set(), XP: {sessions: {}, order: [], active: null}, __: x => x, toast() {}, showExplorer() {}, closeExplorer() {},
    isKafka: s => s.type === "kafka", api: () => ({OpenKafka: id => { calls.push(id); return open(id); }})};
  const src = cut(read("../frontend/explorer.js"), "async function openExplorer(", "function closeExplorer(");
  vm.runInNewContext(src, ctx);
  return {ctx, calls};
}
test("a double click opens one Kafka session", async () => {
  let done;
  const {ctx, calls} = explorerPanel(id => new Promise(r => { done = () => r({id: "s1", targetId: id, type: "kafka", phase: "starting"}); }));
  const first = ctx.openExplorer("kafka-1", true), second = ctx.openExplorer("kafka-1", true);
  assert.deepEqual(calls, ["kafka-1"]);
  done();
  await Promise.all([first, second]);
  await ctx.openExplorer("kafka-1", true); // already open: shown again
  assert.equal(calls.length, 1);
  assert.deepEqual(plain(ctx.XP.order), ["s1"]);
});
test("a failed opening does not block the next try", async () => {
  const {ctx, calls} = explorerPanel(() => Promise.reject(new Error("no engine")));
  await ctx.openExplorer("kafka-1", true);
  await ctx.openExplorer("kafka-1", true);
  assert.equal(calls.length, 2);
});

function connection() {
  const ctx = {__: s => s};
  vm.runInNewContext(cut(read("../frontend/explorer.js"), "function kafkaBrokersProblem", "function configureKafka") + "\nthis.drafts = kafkaDrafts;", ctx);
  return ctx;
}
test("a broker address the agent would refuse is explained before connecting", () => {
  const {kafkaBrokersProblem: problem} = connection();
  for (const ok of ["a:9092", "a:9092, b.example.org:9093", "[2001:db8::1]:9092", "host.docker.internal:9092"]) assert.equal(problem(ok), "", ok);
  for (const [bad, why] of [["kafka", /port/], ["a:0", /port/], ["a:70000", /port/], ["a:9092,", /port/], ["http://a:1", /scheme/], ["u:p@a:1", /scheme/], ["localhost:9092", /localhost/], ["127.0.0.1:9092", /localhost/]])
    assert.match(problem(bad), why, bad);
});
test("a certificate, a key and an encrypted key are told apart", () => {
  const {kafkaPemProblem: problem} = connection();
  const pem = name => `-----BEGIN ${name}-----\nAAAA\n-----END ${name}-----\n`;
  assert.equal(problem(pem("CERTIFICATE"), "ca"), "");
  for (const name of ["PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY"]) assert.equal(problem(pem(name), "key"), "", name);
  assert.match(problem(pem("PRIVATE KEY"), "cert"), /not a certificate/);
  assert.match(problem(pem("CERTIFICATE"), "key"), /not a private key/);
  assert.match(problem(pem("ENCRYPTED PRIVATE KEY"), "key"), /passphrase/);
});
test("what was typed is found again by its container until it is dropped", () => {
  const ctx = connection(), typed = {ca: "CA"}, outside = {bootstrap: "b:1"};
  ctx.drafts.set(ctx.kafkaDraftKey("abcdef123456"), typed);
  assert.equal(ctx.kafkaDraft("abcdef1234567890"), typed);
  assert.equal(ctx.kafkaDraft("ffff"), null);
  assert.equal(ctx.kafkaDraft("external-1"), null);
  ctx.drafts.set(ctx.kafkaDraftKey("external-1"), outside);
  assert.equal(ctx.kafkaDraft("external-2"), outside);
  assert.equal(ctx.kafkaDraft(""), outside);
  ctx.dropKafkaDraft("external-2");
  assert.equal(ctx.kafkaDraft(""), null);
  ctx.dropKafkaDraft("abcdef1234567890");
  assert.equal(ctx.drafts.size, 0);
});
test("a login asked for later goes to the same broker with its certificates", async () => {
  const calls = [], handlers = {}, ctx = connection();
  const old = {id: "s1", type: "kafka", targetId: "external-9", tool: "Rıhtım Kafka"};
  Object.assign(ctx, {document: {addEventListener: (k, f) => { handlers[k] = f; }}, XP: {sessions: {s1: old}, order: ["s1"]}, isKafka: () => true, toast() {}, closeExplorer() {}, showExplorer() {},
    FormData: class { get(k) { return {mechanism: "PLAIN", username: "new", password: "right"}[k]; }},
    api: () => ({OpenKafka: async (id, login) => { calls.push([id, plain(login)]); return {id: "s2"}; }})});
  ctx.drafts.set("", {bootstrap: "b:9093", ca: "CA", username: "old", password: "wrong", manage: false});
  const src = read("../frontend/explorer.js"), start = src.indexOf('document.addEventListener("submit"');
  vm.runInNewContext(src.slice(start, src.indexOf("\n});\n", start) + 5), ctx);
  await handlers.submit({target: {closest: () => ({dataset: {xpLogin: "s1"}})}, preventDefault() {}});
  assert.deepEqual(calls, [["", {bootstrap: "b:9093", ca: "CA", username: "new", password: "right", manage: false, mechanism: "PLAIN"}]]);
});

// The panel's functions on a page with nothing drawn.
function panel() {
  const removed = [], ctx = {__: s => s, CSS: {escape: s => s}, document: {querySelector: () => null}, paintExplorer() {}, api: () => ({CloseExplorer: async id => { removed.push(id); }}), kafkaDrafts: null};
  const src = read("../frontend/explorer.js");
  delete ctx.kafkaDrafts;
  vm.runInNewContext("const XP = {sessions: {}, order: [], active: null, shown: false};\nthis.XP = XP;\nconst isKafka = s => s.type === 'kafka';\n" +
    cut(src, "const kafkaDrafts", "function configureKafka") + cut(src, "function closeExplorer(", "function explorerHost(") + "\nthis.drafts = kafkaDrafts;", ctx);
  const add = (id, targetId, type = "kafka") => { ctx.XP.sessions[id] = {id, targetId, type, phase: "ready"}; ctx.XP.order.push(id); ctx.XP.active = id; ctx.XP.shown = true; };
  return {ctx, removed, add};
}
test("hiding the panel keeps a Kafka session open, as the other tools", () => {
  const {ctx, removed, add} = panel();
  add("k", "abc");
  add("d", "def", "redis");
  ctx.showExplorer(false);
  assert.equal(ctx.XP.shown, false);
  assert.deepEqual(plain(ctx.XP.order), ["k", "d"]);
  assert.deepEqual(removed, []);
  ctx.showExplorer(true);
  assert.equal(ctx.XP.shown, true);
});
test("settings live as long as their session, and outlive one that is replaced", () => {
  const {ctx, add} = panel(), typed = {ca: "CA"};
  add("k", "abc");
  ctx.drafts.set("abc", typed);
  ctx.onExplorerStatus({id: "k", type: "kafka", targetId: "abc", phase: "ready"});
  assert.equal(ctx.kafkaDraft("abc"), typed, "an open session's settings can be changed");
  // Replaced: its tab is gone before the backend says closed, and the new one uses the same settings.
  ctx.closeExplorer("k");
  ctx.onExplorerStatus({id: "k", type: "kafka", targetId: "abc", phase: "closed"});
  assert.equal(ctx.kafkaDraft("abc"), typed);
  // Closed by the app itself (another workspace).
  add("k2", "abc");
  ctx.onExplorerStatus({id: "k2", type: "kafka", targetId: "abc", phase: "closed"});
  assert.equal(ctx.kafkaDraft("abc"), null);
  assert.deepEqual(plain(ctx.XP.order), []);
});
