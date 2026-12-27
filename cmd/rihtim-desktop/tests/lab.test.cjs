// Run with node --test cmd/rihtim-desktop/tests/lab.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const { I18N_TR } = require("../frontend/i18n-tr.js");
const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8");
const state = { view: "tools", workspace: { root: "A" }, services: [] };
const ctx = vm.createContext({
  state, TL: { tool: "lab" }, LANG: "tr", URLSearchParams,
  WHERE: { docker: "Docker", down: "Down" }, displayWhere: (s) => s.where,
  __: (s, ...a) => (I18N_TR[s] || s).replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  esc: (s) => String(s ?? "").replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll('"', "&quot;"),
});
vm.runInContext(read("lab.js") + "\nObject.assign(this, { LAB, labWord });", ctx);
const plain = (v) => JSON.parse(JSON.stringify(v));

test("a late answer is dropped after a move to another screen or workspace", () => {
  const el = { isConnected: true };
  assert.equal(ctx.labCurrent(el, "A"), true);
  assert.equal(ctx.labCurrent(el, "B"), false);
  el.isConnected = false;
  assert.equal(ctx.labCurrent(el, "A"), false);
});

test("the map has one node a service and one line a pair, also in a cycle", () => {
  const html = ctx.labTopology([
    { Name: "first", Links: [{ Target: "db", Source: "depends_on" }, { Target: "db", Source: "env: DB_URL" }, { Target: "gone", Source: "depends_on" }] },
    { Name: "db", Links: [{ Target: "first", Source: "env: CALLBACK" }] }, { Name: "<img>", Links: [] }], "first");
  assert.equal(html.match(/data-live/g).length, 3);
  assert.equal(html.match(/marker-end=/g).length, 2);
  assert.equal(html.match(/stroke-dasharray/g).length, 1);
  assert.match(html, /depends_on, env: DB_URL/);
  assert.doesNotMatch(html, /NaN|Infinity|<img>/);
});

test("a neighbour is listed once, with its lamp; one that is no service is told apart", () => {
  const services = [{ Name: "a", Links: [{ Target: "db", Source: "depends_on" }, { Target: "db", Source: "env: DB" }, { Target: "<x>", Source: "env: <k>" }] }, { Name: "db", Links: [] }];
  assert.deepEqual(plain(ctx.labNeighbours(services, "a")).to[0], { Name: "db", Sources: ["depends_on", "env: DB"] });
  assert.deepEqual(plain(ctx.labNeighbours(services, "db")).from, [{ Name: "a", Sources: ["depends_on", "env: DB"] }]);
  const html = ctx.labNear(services, "a", [{ name: "db", where: "down" }]);
  assert.match(html, /class="dot mini down" data-lamp="db" title="Down"/);
  assert.match(html, /&lt;x> · \?/);
  assert.doesNotMatch(html, /<x>|<k>/);
  assert.deepEqual(plain(ctx.labWhere()), { kind: "missing", text: "—" });
});

test("variables are filtered, and told in the user's language", () => {
  const rows = [{ Key: "DB_HOST", Docker: "••••", IDE: "absent", Comparison: "one side only", Warning: "loopback inside container" },
    { Key: "MODE", Docker: "••••", IDE: "••••", Comparison: "equal", Warning: "" }];
  const all = ctx.labRows(rows, "", false);
  assert.match(all, /tek tarafta/);
  assert.match(all, /konteynerin kendisidir/);
  assert.match(all, /MODE/);
  assert.doesNotMatch(ctx.labRows(rows, "", true), /MODE/);
  assert.doesNotMatch(ctx.labRows(rows, "mode", false), /DB_HOST/);
  assert.match(ctx.labRows(rows, "zzz", false), /Eşleşen değişken yok/);
});

test("every word the Go side compares with is translated", () => {
  const go = readFileSync(require.resolve("../../../internal/lab/environment.go"), "utf8");
  const block = go.slice(go.indexOf("const (") + 7, go.indexOf(")\n", go.indexOf("const (")));
  const words = [...block.matchAll(/"([^"]+)"/g)].map((m) => m[1]).filter((w) => w !== "••••");
  assert.equal(words.length, 11);
  for (const w of words) assert.notEqual(ctx.labWord(w), w);
});

test("parameters are encoded into the path, required ones asked for, header ones kept apart", () => {
  const headers = {};
  const path = ctx.labParameters("/v/{id}", [{ In: "path", Name: "id", Value: "a/b" }, { In: "query", Name: "q", Value: "x y&z" }, { In: "header", Name: "X-Test", Value: "private" }], headers);
  assert.equal(path, "/v/a%2Fb?q=x+y%26z");
  assert.equal(headers["X-Test"], "private");
  assert.throws(() => ctx.labParameters("/v/{id}", [], {}));
  assert.throws(() => ctx.labParameters("/v/{id}", [{ In: "path", Name: "id", Value: ".." }], {}));
  assert.throws(() => ctx.labParameters("/v", [{ In: "query", Name: "q", Value: "", Required: true }], {}), /q parametresini/);
  assert.throws(() => ctx.labHeaders('{"a":1}'));
  assert.throws(() => ctx.labHeaders("x"));
  assert.deepEqual(plain(ctx.labHeaders(" ")), {});
});

test("the cURL command holds no token or header value, and survives a quote", () => {
  const cmd = ctx.labCurl(443, { Method: "POST", Headers: { "X-Test": "private" }, Body: "it's", Token: "secret", Path: "/v", HTTPS: true });
  assert.match(cmd, /'https:\/\/127\.0\.0\.1:443\/v'/);
  assert.match(cmd, /'it'\\''s'/);
  assert.doesNotMatch(cmd, /private|secret/);
  assert.match(ctx.labCurl(80, { Method: "HEAD", Headers: {}, Path: "/" }), /--head/);
});

test("a response is indented without changing a digit of it", () => {
  assert.equal(ctx.labPretty('{"id":9007199254740993,"total":129.90,"e":{},"l":[ ],"s":"a, {b}: \\"c\\""}'),
    '{\n  "id": 9007199254740993,\n  "total": 129.90,\n  "e": {},\n  "l": [],\n  "s": "a, {b}: \\"c\\""\n}');
  assert.equal(ctx.labPretty("[1,[2]]"), "[\n  1,\n  [\n    2\n  ]\n]");
  for (const raw of ["", "plain", "{broken", "12.50", '"text"', "null"]) assert.equal(ctx.labPretty(raw), raw);
  const big = JSON.stringify(Array.from({ length: 60000 }, (_, i) => ({ id: i, tags: [] })));
  assert.deepEqual(JSON.parse(ctx.labPretty(big)), JSON.parse(big));
});

test("what changes data asks once for each method, a read only where the port may be another program's", () => {
  const none = new Set(), some = new Set(["GET"]);
  assert.equal(ctx.labAsks("GET", none, false), true);
  assert.equal(ctx.labAsks("GET", none, true), false);
  assert.equal(ctx.labAsks("GET", some, false), false);
  for (const m of ["POST", "PUT", "PATCH", "DELETE"]) {
    assert.equal(ctx.labAsks(m, some, true), true);
    assert.equal(ctx.labAsks(m, new Set([m]), false), false);
  }
});

test("the port is the service's own while its container runs and publishes it", () => {
  const c = { id: "abc", state: "running", ports: [{ public: 8080, private: 80, protocol: "tcp" }] };
  let where = "docker";
  ctx.svc = (name) => (name === "api" ? { name, where } : undefined);
  ctx.dockerContainerOf = () => c;
  assert.equal(ctx.labOwnPort("api", 8080), true);
  assert.equal(ctx.labOwnPort("api", 9090), false);
  assert.equal(ctx.labOwnPort("gone", 8080), false);
  c.state = "exited";
  assert.equal(ctx.labOwnPort("api", 8080), false);
  c.state = "running"; where = "host"; // in the IDE: another program
  assert.equal(ctx.labOwnPort("api", 8080), false);
});

test("a request being written survives a look at another screen, not another workspace", async () => {
  let asked = 0;
  ctx.api = () => ({ LabInspect: () => { asked++; return new Promise(() => {}); } });
  const kept = {}, body = { got: null, replaceChildren(el) { this.got = el; }, firstChild: {} };
  Object.assign(ctx.LAB, { root: "A", el: kept });
  await ctx.renderLab(body);
  assert.equal(body.got, kept);
  assert.equal(asked, 0);
  state.workspace = { root: "B" };
  ctx.renderLab(body);
  assert.equal(asked, 1);
  assert.equal(ctx.LAB.el, null);
  state.workspace = { root: "A" };
});

test("a long name or state is cut to its box on the map", () => {
  assert.equal(ctx.labFit("Yeniden başlıyor (çökme döngüsü)", 26).length <= 26, true);
  assert.equal(ctx.labFit("shop-api", 21), "shop-api");
  const long = "settlement-orchestrator-service";
  const html = ctx.labTopology([{ Name: long, Links: [] }], long);
  assert.match(html, /<title>settlement-orchestrator-service<\/title>/);
  assert.match(html, />settlement-orchestra…<\/text>/);
});

// The options of the picker carry data-side too: the column's header is asked for by its tag.
test("the compared side names the table's column", () => {
  const nodes = {};
  const node = (q) => (nodes[q] ||= { value: "", checked: false, children: [], dataset: {}, append(o) { this.children.push(o); } });
  const mode = node("[data-mode]");
  Object.defineProperty(mode, "selectedOptions", { get: () => [mode.children[0]] });
  ctx.Option = function (text, value) { Object.assign(this, { text, value, dataset: {} }); };
  ctx.document = { createElement: () => node("group") };
  const svc = { Name: "a", Env: [] };
  ctx.labEnvView({ panel: {}, find: node, services: [svc], svc });
  assert.equal(nodes["th[data-side]"].textContent, "IDE");
});

test("a chaos test offers the clients that can use its address", () => {
  const db = { Name: "db", Ports: [15432], Inner: [5432], Links: [] };
  const api = { Name: "api", Ports: [], Inner: [], Links: [{ Target: "db", Source: "env: DB_URL" }] };
  const web = { Name: "web", Ports: [], Inner: [80], Links: [{ Target: "db", Source: "depends_on" }] };
  const values = (svc) => plain(ctx.labClients([db, api, web], svc)).map((c) => c[0]);
  // depends_on alone tells of no variable to lead to the test.
  assert.deepEqual(values(db), ["", "ide:api", "docker:api", "docker:web"]);
  assert.deepEqual(values(web), ["docker:db", "docker:api"]);
  assert.deepEqual(values(api), []);
  for (const s of [{}, { Client: "api" }, { Client: "web", Docker: true }]) assert.ok(values(db).includes(ctx.labClientOf(s)));
});

test("a fault is checked as the Go side checks it", () => {
  const f = { Seconds: 30, DelayMS: 0, KiB: 0, Disconnect: false }, problem = (x) => ctx.labFaultProblem({ ...f, ...x });
  for (const ok of [{ DelayMS: 1 }, { KiB: 1048576 }, { Disconnect: true }, { Seconds: 300, DelayMS: 10000 }]) assert.equal(problem(ok), "");
  for (const bad of [{}, { DelayMS: NaN }, { DelayMS: 10001 }, { KiB: 1.5 }, { KiB: -1 }, { Seconds: 0, Disconnect: true }, { Seconds: 301, DelayMS: 1 }]) assert.notEqual(problem(bad), "");
});

test("the session tells how to go back before the address closes, and escapes names", () => {
  const s = { Service: "db", Client: "<b>", Address: "127.0.0.1:4000", Target: "127.0.0.1:15432", File: "/w/.rihtim/chaos/x.env", Until: "2026-01-01T00:00:00Z" };
  const on = ctx.labSessionView(s), over = ctx.labSessionView({ ...s, Until: "" });
  assert.match(on, /data-stop/);
  assert.doesNotMatch(on, /data-close|<b>/);
  assert.match(over, /data-close/);
  assert.match(over, /bağlantılar normal geçiyor/);
  assert.match(over, /Adresi kapatmadan önce/);
  assert.match(ctx.labSessionView({ ...s, File: "", Docker: true }), /konteynerinin içinde/);
});
