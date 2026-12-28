// The Performance screen and a service's Performance tab.
// Run with node --test cmd/rihtim-desktop/tests/perf.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const read = (name) => readFileSync(require.resolve("../frontend/" + name), "utf8");
const src = read("perf.js");
const NAMES = "PM, pmTime, pmPercent, pmMemory, pmQuery, pmUses, pmCount, pmLongest, pmTree, pmAlert, pmWatchLine, pmHTML, pmServiceHTML, pmFact, pmPause, pmWatch, pmRead, pmLeave, pmTaskDone, pmDetailHTML, pmAsk, pmSample, pmSorted, pmTopRows";

function page(app = {}, LANG = "en") {
  const calls = [];
  const services = ["orders", "reports", "db"].map((name) => ({ name, label: name, where: "docker", enabled: true }));
  const context = vm.createContext({
    __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
    esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    state: { workspace: { root: "/w" }, view: "performance", selected: "orders", tab: "logs", services, stats: { orders: { cpu: "1.25%", memory: "210.4MiB" } } },
    LANG, svc: (n) => services.find((s) => s.name === n), displayWhere: (s) => s.where, busy: () => false, loadingNote: () => "loading",
    setTimeout: (fn, ms) => { calls.push(`timer ${ms}`); context.next = fn; return 1; }, clearTimeout() {}, $: () => null, morphHTML() {}, refreshService() {}, toast() {},
    api: () => new Proxy({}, { get: (_, fn) => async (...args) => { calls.push([fn, ...args].join(" ")); return app[fn] ? app[fn](...args) : null; } }),
  });
  vm.runInContext(`${src}\nObject.assign(this, { ${NAMES} });`, context);
  context.PM.root = "/w";
  return Object.assign(context, { calls });
}

const op = (pid, who, more) => ({ pid, who, state: "running", ms: 1200, queryMs: 1200, db: "shop", user: "app", app: "", addr: "172.18.0.4", query: "select ?", cut: false, by: [], ...more });
const group = (name, more) => ({ name, kind: "service", total: 1, active: 0, idle: 1, tx: 0, left: 0, longest: 0, ...more });
const server = (more) => ({ id: "c1", service: "db", version: "17.5", error: "", limited: false, statistics: "off", total: 0, max: 100, groups: [], ops: [], alert: null, ...more });
const view = (servers, more) => ({ servers, traffic: "off", requests: {}, ...more });
const BLOCKED = server({ total: 3, groups: [group("orders", { total: 2, tx: 1, left: 1, longest: 7 }), group("reports", { idle: 0, active: 1, longest: 8 })],
  ops: [op(7, "orders", { state: "left", ms: 65000 }), op(8, "reports", { state: "waiting", ms: 60000, by: [7], query: "update stock set n = ?" })],
  alert: { kind: "blocked", who: "orders", other: "reports", pid: 7, ms: 65000, state: "left", count: 0 } });

test("times, shares and sizes read well in both languages", () => {
  const en = page(), tr = page({}, "tr");
  const cases = { 0.123: "0.12 ms", 4.25: "4.3 ms", 879: "879 ms", 1200: "1.2 s", 12000: "12 s", 65000: "1 min", 3700000: "1 h 1 min" };
  for (const [ms, want] of Object.entries(cases)) assert.equal(en.pmTime(+ms), want);
  assert.equal(en.pmTime(65000, true), "1 min 5 s");
  assert.equal(en.pmPercent("1.25%"), "1.3%");
  assert.equal(tr.pmPercent("1.25%"), "%1,3");
  assert.equal(en.pmMemory("210.4MiB"), "210 MB");
  assert.equal(tr.pmMemory("1.52GiB"), "1,5 GB");
});

test("a query's text is never taken as HTML, and its hidden values are marked", () => {
  const p = page();
  assert.equal(p.pmQuery("select '<img src=x>'\n  where a = ?"), "select '&lt;img src=x&gt;' where a = <s>?</s>");
  p.PM.values = true;
  assert.equal(p.pmQuery("a ? b"), "a ? b", "with the values shown a ? is the query's own");
  p.PM.view = view([server({ total: 1, groups: [group('"><b>x', { kind: "other" })], ops: [op(1, '"><b>x', { query: "<b>y" })] })]);
  for (const tab of ["services", "connections", "queries"]) { p.PM.tab = tab; assert.doesNotMatch(p.pmHTML(), /<b>[xy]/, tab); }
});

test("a service's connections are summed over its servers, and its longest operation is found", () => {
  const p = page();
  p.PM.view = view([BLOCKED, server({ id: "c2", service: "db2", groups: [group("orders", { total: 5, longest: 9 })], ops: [op(9, "orders", { ms: 90000, query: "select slow" })] })]);
  assert.equal(p.pmCount("orders"), 7);
  assert.equal(p.pmLongest("orders").op.pid, 9);
  assert.equal(p.pmCount("db"), 0);
  assert.match(p.pmFact({ name: "orders" }), /<b>7<\/b>/);
  assert.equal(p.pmFact({ name: "db" }), "", "no connection, nothing in the head");
  assert.match(p.pmHTML(), /data-pm-row="orders"[^]*1\.3%[^]*210 MB[^]*>7<span/);
});

test("the bars under CPU and memory: a quiet service has a short one, nothing used has none", () => {
  const p = page(), share = (name) => [...p.pmHTML().match(new RegExp(`data-pm-row="${name}"[^]*?</div>`))[0].matchAll(/--p:([\d.]+)%/g)].map((m) => +m[1]);
  p.PM.view = view([]);
  p.state.stats = { orders: { cpu: "0.50%", memory: "25.6MiB" }, reports: { cpu: "0.00%", memory: "128MiB" } };
  assert.deepEqual(share("orders"), [0, 10], "too short to be seen");
  assert.deepEqual(share("reports"), [0, 50]);
  p.state.stats.db = { cpu: "200.00%", memory: "1GiB" };
  assert.deepEqual(share("db"), [100, 100]);
  assert.deepEqual(share("reports"), [0, 12.5]);
});

test("a click on a column puts the largest first; the rows stay while the mouse is on them", () => {
  const p = page(), names = () => Array.from(p.pmHTML().matchAll(/data-pm-row="(\w+)"/g), (m) => m[1]).join();
  p.PM.view = view([BLOCKED]);
  p.state.stats = { orders: { cpu: "1%", memory: "900KiB" }, reports: { cpu: "7%", memory: "1MiB" }, db: { cpu: "3%", memory: "2GiB" } };
  assert.equal(names(), "orders,reports,db");
  p.PM.sort = "cpu"; assert.equal(names(), "reports,db,orders");
  p.state.stats.orders.cpu = "50%";
  p.$ = () => ({}); assert.equal(names(), "reports,db,orders", "the mouse is on a row");
  p.$ = () => null; assert.equal(names(), "orders,reports,db");
  p.PM.order = []; p.PM.sort = "memory"; assert.equal(names(), "db,reports,orders");
  p.PM.sort = "longest"; assert.equal(names(), "orders,reports,db");
});

test("the two services the line above names are marked in the table", () => {
  const p = page(), told = () => Array.from(p.pmHTML().matchAll(/pm-row c1 told" data-pm-row="(\w+)"/g), (m) => m[1]).join();
  p.PM.view = view([BLOCKED]); assert.equal(told(), "orders,reports");
  p.PM.view = view([]); assert.equal(told(), "");
});

test("a service's connections are drawn by what they do", () => {
  const p = page();
  p.PM.tab = "connections";
  p.PM.view = view([server({ total: 12, groups: [group("orders", { total: 10, active: 2, idle: 5, tx: 3, left: 1 }), group("reports", { total: 2, idle: 2 })] })]);
  const parts = Array.from(p.pmHTML().matchAll(/class="pm-parts".*?<\/span>/g), (m) => Array.from(m[0].matchAll(/class="(\w+)" style="width:(\d+)%/g), (x) => x[1] + x[2]).join());
  assert.deepEqual(parts, ["run20,idle50,open20,left10", "idle20"]);
  assert.match(p.pmHTML(), /class="pm-bar"><i class="run" style="width:2%"[^>]*><\/i><i class="idle" style="width:7%"/, "all of them, of the 100 there may be");
  assert.match(p.pmHTML(), /<b class="">12</);
  p.PM.view.servers[0].total = 85;
  assert.match(p.pmHTML(), /<b class="w">85</, "nearly full");
});

test("the queries' part of the whole time", () => {
  const html = page().pmTopRows([{ query: "a", calls: 1, mean: 1, total: 75 }, { query: "b", calls: 1, mean: 1, total: 25 }], false);
  assert.match(html, /75% of the time[^]*width:75%[^]*25% of the time[^]*width:25%/);
  assert.doesNotMatch(page().pmTopRows([{ query: "a", calls: 1, mean: 0, total: 0 }], false), /NaN/);
});

test("the line of the last readings: at most 30, none for a service that is gone", () => {
  const p = page(), orders = p.svc("orders");
  p.PM.view = view([]);
  p.pmSample({ orders: { cpu: "1%", memory: "1MiB" }, db: { cpu: "1%", memory: "1MiB" } });
  assert.doesNotMatch(p.pmServiceHTML(orders), /pm-line/, "one reading is no line");
  for (let i = 0; i < 40; i++) p.pmSample({ orders: { cpu: i + "%", memory: "1MiB" } });
  assert.equal(p.PM.past.orders.cpu.length, 30);
  assert.equal(p.PM.past.db, undefined);
  assert.equal(p.pmServiceHTML(orders).match(/<polyline/g).length, 2);
  p.state.workspace.root = "/other";
  p.pmSample({});
  assert.deepEqual(Object.keys(p.PM.past), []);
});

test("the one that waits comes under the one it waits for, a circle ends", () => {
  const p = page(), order = (ops) => Array.from(p.pmTree(server({ ops })), ([o, deep]) => (deep ? ">" : "") + o.pid);
  assert.deepEqual(order([op(1, "a"), op(2, "b", { by: [3] }), op(3, "c")]), ["1", "3", ">2"]);
  assert.deepEqual(order([op(1, "a", { by: [2] }), op(2, "b", { by: [1] })]), ["1", ">2"]);
});

test("the line above tells the one thing to look at: who blocks before what is full", () => {
  const p = page();
  assert.match(p.pmWatchLine(), /Reading/);
  p.PM.view = view([]);
  assert.match(p.pmWatchLine(), /Nothing needs attention/);
  const full = server({ id: "c2", service: "db2", total: 95, alert: { kind: "full", who: "orders", other: "", pid: 0, ms: 0, state: "", count: 80 } });
  p.PM.view = view([full]);
  assert.match(p.pmWatchLine(), /95 \/ 100\. <b>orders<\/b> opened the most, 80 of them idle/);
  p.PM.view = view([full, BLOCKED]);
  assert.match(p.pmWatchLine(), /<b>orders<\/b> has kept a transaction open for 1 min, <b>reports<\/b> waits for it/);
  p.PM.view = view([server({ error: "its login was refused" })]);
  assert.match(p.pmWatchLine(), /warn[^]*its login was refused/);
});

test("a service's own list is shown only where it can be told apart", () => {
  const p = page(), orders = p.svc("orders"), top = (more) => { p.PM.top["c1\norders"] = { data: { statistics: "on", since: "", rows: [{ query: "select 1", calls: 7, total: 70, mean: 10 }], split: { exact: true, by: "user", with: [], also: [] }, ...more } }; return p.pmServiceHTML(orders); };
  p.PM.view = view([BLOCKED]);
  assert.match(top(), /a user of its own[^]*/);
  assert.match(top(), /select 1/);
  const shared = top({ split: { exact: false, by: "", with: ["reports", ""], also: [] } });
  assert.match(shared, /same user as reports and a program on this computer/);
  assert.doesNotMatch(shared, /select 1/);
  assert.match(top({ statistics: "off" }), /query statistics are off/);
  assert.match(p.pmServiceHTML(p.svc("db")), /of 100 open/);
});

test("it reads only while it is on the screen, and a slow server is asked less", async () => {
  const p = page({ PerfRead: async () => view([BLOCKED]) });
  await p.pmRead();
  assert.deepEqual(p.calls, ["PerfRead /w false", "timer 2000"]);
  p.PM.took = 900;
  assert.equal(p.pmPause(), 9000);
  p.PM.took = 60000;
  assert.equal(p.pmPause(), 60000);
  p.PM.took = 5;
  p.state.view = "service";
  assert.equal(p.pmPause(), 10000, "beside a service's page only the count is shown");
  p.calls.length = 0;
  p.state.view = "activity";
  p.pmWatch(true);
  assert.deepEqual(p.calls, []);
  // Minimised: the clock goes on, nothing is asked.
  Object.assign(p.state, { view: "performance", hidden: true });
  p.pmWatch(true); p.next();
  assert.deepEqual(p.calls.filter((c) => c.startsWith("Perf")), []);
});

test("an answer about another workspace, or with values no longer asked for, is thrown away", async () => {
  let p;
  p = page({ PerfRead: async () => { p.PM.values = false; return view([BLOCKED]); } });
  p.PM.values = true;
  await p.pmRead();
  assert.equal(p.PM.view, null);
  assert.equal(p.calls.at(-1), "timer 0", "it is read again at once");
  p = page({ PerfRead: async () => { p.state.workspace.root = "/other"; p.PM.root = "/other"; return view([BLOCKED]); } });
  await p.pmRead();
  assert.equal(p.PM.view, null);
});

test("values shown once are gone when the screen is left", () => {
  const p = page();
  Object.assign(p.PM, { values: true, view: view([BLOCKED]) });
  p.pmLeave();
  assert.equal(p.PM.values, true, "still on the screen");
  p.state.view = "activity";
  p.pmLeave();
  assert.deepEqual([p.PM.values, p.PM.view], [false, null]);
});

test("the statistics are asked again after they were turned on or off, and by themselves only now and then", async () => {
  const p = page({ PerfTop: async () => ({ statistics: "off" }) });
  await p.pmAsk("c1", ""); await p.pmAsk("c1", "");
  assert.equal(p.calls.filter((c) => c.startsWith("PerfTop")).length, 1);
  p.pmTaskDone({ title: "Restart db" });
  assert.equal(Object.keys(p.PM.top).length, 1);
  p.pmTaskDone({ title: "Query statistics on: db" });
  assert.equal(Object.keys(p.PM.top).length, 0);
});

test("an operation that ended stays open as it was last seen", () => {
  const p = page();
  p.PM.view = view([BLOCKED]);
  p.PM.op = { server: "c1", pid: 7, last: BLOCKED.ops[0], name: "db" };
  assert.match(p.pmDetailHTML(), /Left open[^]*Who waits for whom[^]*reports[^]*waits for it/);
  p.PM.view = view([server()]);
  assert.match(p.pmDetailHTML(), /It has ended[^]*select/);
});

test("nothing moves with the amount of data, and nothing is wider than its place", { skip: !hasBrowser && "no browser" }, async (t) => {
  const many = Array.from({ length: 60 }, (_, i) => op(100 + i, i % 2 ? "orders" : "reports", { query: "select " + "a_very_long_column_name, ".repeat(40), ms: 1e7 + i }));
  const much = server({ total: 97, groups: [group("orders", { total: 60, idle: 52, active: 8, tx: 3, left: 2, longest: 100 }), group("reports", { total: 30, longest: 101 }), ...Array.from({ length: 20 }, (_, i) => group("a-service-with-quite-a-long-name-" + i, { kind: "other" }))], ops: many,
    alert: { kind: "blocked", who: "orders", other: "reports", pid: 100, ms: 1e7, state: "running", count: 0 } });
  const views = { none: view([server()]), little: view([BLOCKED]), much: view([much], { traffic: "on", requests: { orders: { perMinute: 123456, meanMs: 98765 } } }) };
  const html = `<!doctype html><meta charset="utf-8"><style>${read("style.css")}${read("engine.css")}</style><body style="display:block;overflow:auto"><div id="col"><div class="scroll"><div class="pm" id="pm"></div></div></div>
<script>window.__ = (s, ...a) => s.replace(/\\{(\\d+)\\}/g, (_, i) => a[i]); const LANG = "en", $ = (q) => document.querySelector(q), esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => "&#" + c.charCodeAt(0) + ";");
const state = { workspace: { root: "/w" }, view: "performance", services: ["orders", "reports", "db"].map((name) => ({ name, label: name, where: "docker", enabled: true })), stats: { orders: { cpu: "1234.5%", memory: "123.4GiB" } } };
const svc = (n) => state.services.find((s) => s.name === n), displayWhere = () => "docker", busy = () => false, loadingNote = () => "";</script>
<script>${src.replaceAll("</script", "<\\/script")}</script>
<script>const views = ${JSON.stringify(views).replaceAll("<", "\\u003c")}, out = { places: {}, wide: [] }, box = $("#pm");
const at = (q) => { const r = $(q).getBoundingClientRect(); return [r.x, r.y, r.width, r.height].map(Math.round).join(); };
for (const width of [704, 1200]) for (const [name, v] of Object.entries(views)) { $("#col").style.width = width + "px"; Object.assign(PM, { root: "/w", view: v });
  for (const [tab, seen] of [["services", [".pm-watch", ".pm-row.h", '[data-pm-row="orders"]', '[data-pm-row="db"]']], ["connections", [".pm-watch", ".pm-top", ".pm-bar", ".pm-row.h"]], ["queries", [".pm-watch", ".pm-top", ".pm-row.h"]], ["tab", [".pm-tiles", ".pm-tiles > div:nth-child(3)"]]]) {
    PM.tab = tab; box.innerHTML = tab === "tab" ? pmServiceHTML(svc("orders")) : pmHTML();
    (out.places[width + " " + tab] ||= {})[name] = seen.map(at).join(" | ");
    if (box.scrollWidth > box.clientWidth) out.wide.push([width, name, tab, box.scrollWidth, box.clientWidth].join(" ")); } }
fetch("/", { method: "POST", body: JSON.stringify(out) });</script>`;
  const got = JSON.parse(await runPage(t, html));
  assert.deepEqual(got.wide, []);
  for (const [where, p] of Object.entries(got.places)) { assert.equal(p.little, p.none, where + ", little"); assert.equal(p.much, p.none, where + ", much"); }
});
