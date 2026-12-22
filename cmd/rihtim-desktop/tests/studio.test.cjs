const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");
const source = ["studio-history", "studio"].map(file => readFileSync(require.resolve("../frontend/"+file+".js"), "utf8")).join("\n");
const ui = vm.createContext({esc: text => text.replaceAll("<", "&lt;")});
vm.runInContext(source, ui);

test("history keeps duplicate multiplicity and caps the rolling window", () => {
  const a = {LogID:"a"}, b = {LogID:"b"}, c = {LogID:"c"};
  const rows = ui.studioMerge([a], [a,a,b]);
  assert.deepEqual(Array.from(rows), [b,a,a]);
  assert.equal(ui.studioMerge(rows, [a,a,b]), rows);
  assert.deepEqual(Array.from(ui.studioMerge([], [b,c], 5000, ["b"])), [c]);
  assert.deepEqual(Array.from(ui.studioMerge(rows, [b,c], 2)), [c,b]);
  assert.notEqual(ui.studioHistoryKey("local","a","p"), ui.studioHistoryKey("remote","a","p"));
});

test("saved history is scoped, optional and validated", () => {
  const db = new Map();
  ui.localStorage = {getItem: k => db.get(k) ?? null};
  ui.__ = String;
  assert.equal(ui.studioReadHistory("ws"), null);
  db.set("ws", JSON.stringify({rows: [], cursor:"", gateway:"demo", cleared:[]}));
  assert.equal(ui.studioReadHistory("ws").gateway, "demo");
  db.set("ws", JSON.stringify({rows: [{}], cursor:"", gateway:"demo", cleared:[]}));
  assert.throws(() => ui.studioReadHistory("ws"));
});

test("rolling history stays bounded under overlapping bursts", () => {
  let rows = [];
  for (let n = 0; n < 40; n++) {
    const batch = Array.from({length: 501}, (_, i) => ({LogID: String(n * 500 + i)}));
    rows = ui.studioMerge(rows, batch);
  }
  assert.equal(rows.length, 5000);
  assert.equal(new Set(rows.map(row => row.LogID)).size, 5000);
  assert.equal(rows[0].LogID, "20000");
  assert.equal(rows.at(-1).LogID, "15001");
});

test("map groups observed destinations without guessing missing services", () => {
  const r = {RouterName:"<test>", ServiceName:"api", ServiceAddr:"host:1", DurationMS:2, DownstreamStatus:200};
  const rows = [r,r,{...r,ServiceAddr:"host:2"}, {...r,ServiceAddr:""}];
  assert.equal(ui.studioRoutes(rows).length,3);
  assert.equal(ui.studioRoutes(rows)[0].requests.length,2);
  assert.match(ui.studioMap(rows), /&lt;test>/);
});

test("Studio uses the filtered sample, downstream status and nearest rank", () => {
  assert.equal(ui.studioPeak([]), "—");
  assert.equal(ui.studioPeak(["01.1", "02.1", "01.2"].map(s => ({StartUTC:"2026-12-22T12:00:"+s+"Z"}))), 2);
  const rows = Array.from({length: 100}, (_, i) => ({
    DurationMS: 100 - i, DownstreamStatus: i < 80 ? 200 : i < 95 ? 404 : 502, OriginStatus: 200,
  }));
  assert.deepEqual({...ui.studioStats(rows)}, {p95: 95, p99: 99, client: "15.0%", server: "5.0%"});
  assert.equal(rows[0].DurationMS, 100);
  assert.equal(ui.studioStats(rows.slice(0, 1)).p95, 100);
  assert.equal(ui.studioStats([]).client, "—");
  assert.equal(ui.studioTime(ui.studioStats([]).p99), "—");
});

test("Studio escapes paths and distinguishes absent origin from zero latency", () => {
  const html = ui.studioDetail({RequestPath: "/<img>", OriginStatus: 0, DurationMS: 0});
  assert.match(html, /&lt;img>/);
  assert.match(html, /OriginStatus<\/span> <b>—/);
  assert.match(html, /<b>0<\/b>/);
});

test("refresh replaces overlapping samples, inspecting pauses, close stops polling", async () => {
  const fields = {}, timers = new Set();
  const panel = {
    querySelector(key) { return fields[key] ??= {value: "", appendChild(node) { this.child = node; }}; },
    showModal() { this.open = true; },
    close() { this.open = false; this.onclose(); },
    remove() {},
  };
  const row = { StartUTC: "2026-12-22T12:00:00Z", RequestPath: "/a", RequestMethod: "GET",
    DurationMS: 2, DownstreamStatus: 200 };
  let calls = 0;
  const ctx = vm.createContext({
    document: {createElement: tag => tag === "dialog" ? panel : {}, body: {appendChild() {}}},
    state: {workspace: {root: "ws", project: "demo"}}, CTX: {active: {id: "local"}},
    esc: String, __: String,
    setTimeout(fn) { timers.add(fn); return fn; },
    clearTimeout(fn) { timers.delete(fn); },
    api: () => ({
      ActiveDockerContext: async () => ({id: "local"}),
      TraefikTraffic: async () => { calls++; return {Requests: [row, row], Skipped: 0}; },
    }),
  });
  vm.runInContext(source, ctx);
  ctx.openTrafficStudio();
  await new Promise(resolve => setImmediate(resolve));
  const [tick] = timers;
  timers.delete(tick);
  await tick();
  const list = fields[".studio-list"];
  assert.equal(calls, 2);
  assert.equal(list.innerHTML.match(/data-index/g).length, 2);
  list.onclick({target: {closest: () => ({dataset: {index: 0}})}});
  assert.equal(timers.size, 0);
  assert.match(fields[".studio-detail"].innerHTML, /\/a/);
  assert.match(fields[".studio-detail"].child.textContent, /localhost/);
  fields["[data-pause]"].onclick();
  panel.close();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(timers.size, 0);
});

// openTrafficStudio on a page of stubs; answer() makes each TraefikTraffic result.
async function openStudio(answer) {
  const fields = {}, timers = new Set();
  const panel = {
    querySelector(key) { return fields[key] ??= {value: "", appendChild() {}, replaceChildren() {}}; },
    showModal() { this.open = true; },
    close() { this.open = false; this.onclose(); },
    remove() {},
  };
  const ctx = vm.createContext({
    document: {createElement: tag => tag === "dialog" ? panel : {}, body: {appendChild() {}}},
    state: {workspace: {root: "ws", project: "demo"}}, CTX: {active: {id: "local"}},
    localStorage: {getItem: () => null, removeItem() {}, setItem() {}},
    esc: String, __: String,
    setTimeout(fn) { timers.add(fn); return fn; },
    clearTimeout(fn) { timers.delete(fn); },
    api: () => ({ActiveDockerContext: async () => ({id: "local"}), TraefikTraffic: answer}),
  });
  vm.runInContext(source, ctx);
  ctx.openTrafficStudio();
  const settle = () => new Promise(resolve => setImmediate(resolve));
  await settle();
  return {ctx, fields, panel, timers, settle, async tick() {
    const [next] = timers;
    timers.delete(next);
    await next();
  }};
}
const request = path => ({LogID: path, StartUTC: "2026-12-22T12:00:00Z", RequestPath: path, RequestMethod: "GET", DurationMS: 2, DownstreamStatus: 200});

test("an answer for the workspace or context left behind is not shown", async () => {
  for (const leave of [ctx => { ctx.state.workspace = {root: "other"}; }, ctx => { ctx.CTX.active = {id: "remote"}; }]) {
    let resolve;
    const ui = await openStudio(() => new Promise(done => { resolve = done; }));
    leave(ui.ctx);
    resolve({Requests: [request("/late")], Skipped: 0, Cursor: "", Gateway: "g"});
    await ui.settle();
    assert.equal(ui.panel.open, false);
    assert.equal(ui.timers.size, 0);
    assert.doesNotMatch(ui.fields[".studio-list"].innerHTML || "", /late/);
  }
});

test("a failed read is told apart from no traffic and keeps the rows", async () => {
  const answers = [{Requests: [], Skipped: 0, Cursor: "", Gateway: "g"},
    {Requests: [request("/kept")], Skipped: 0, Cursor: "1", Gateway: "g"}, Error("Docker unavailable")];
  const ui = await openStudio(async () => { const a = answers.shift(); if (a instanceof Error) throw a; return a; });
  assert.match(ui.fields[".studio-list"].innerHTML, /No valid access records/);
  assert.doesNotMatch(ui.fields["[data-status]"].textContent, /Cannot read/);
  await ui.tick();
  await ui.tick();
  assert.match(ui.fields["[data-status]"].textContent, /Cannot read traffic.*Docker unavailable/);
  assert.match(ui.fields[".studio-list"].innerHTML, /\/kept/);
  assert.equal(ui.timers.size, 1);
});

test("an answer that comes while a request is inspected does not move the selection", async () => {
  let resolve, calls = 0;
  const ui = await openStudio(() => calls++ ? new Promise(done => { resolve = done; })
    : Promise.resolve({Requests: [request("/picked")], Skipped: 0, Cursor: "1", Gateway: "g"}));
  const reading = ui.tick();
  await ui.settle();
  ui.fields[".studio-list"].onclick({target: {closest: () => ({dataset: {index: 0}})}});
  resolve({Requests: [request("/newer")], Skipped: 0, Cursor: "2", Gateway: "g"});
  await reading;
  assert.match(ui.fields[".studio-detail"].innerHTML, /\/picked/);
  assert.doesNotMatch(ui.fields[".studio-list"].innerHTML, /newer/);
});

test("a new gateway is reported as a possible gap", async () => {
  const answers = ["g1", "g2"].map((g, i) => ({Requests: [request("/" + g)], Skipped: 0, Cursor: String(i), Gateway: g}));
  const ui = await openStudio(async () => answers.shift());
  assert.ok(!ui.fields["[data-warning]"].textContent);
  await ui.tick();
  assert.equal(ui.fields["[data-warning]"].textContent, "History may have gaps");
});
