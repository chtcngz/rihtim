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
  const html = ui.studioDetail({RequestMethod: "GET", RequestPath: "/<img>", OriginStatus: 0, DurationMS: 0});
  assert.match(html, /&lt;img>/);
  assert.match(html, /Status from the service<\/span> <b>—/);
  assert.match(html, /Total time<\/span> <b>0\.00 ms</);
  assert.match(html, /Time in the service<\/span> <b>—/);
  assert.match(ui.studioDetail({RequestMethod: "GET", RequestPath: "/a", DurationMS: 0.001}), /Total time<\/span> <b>&lt;0\.01 ms</);
});

test("refresh replaces overlapping samples, inspecting pauses, close stops polling", async () => {
  const fields = {}, timers = new Set();
  const panel = {
    querySelector(key) { return fields[key] ??= {value: "", appendChild(node) { this.child = node; }}; },
    show() { this.open = true; },
    close() { this.open = false; this.onclose(); },
    remove() {},
    focus() {},
  };
  const row = { StartUTC: "2026-12-22T12:00:00Z", RequestPath: "/a", RequestMethod: "GET",
    DurationMS: 2, DownstreamStatus: 200 };
  let calls = 0;
  const ctx = vm.createContext({
    document: {createElement: tag => tag === "dialog" ? panel : {}, body: {appendChild() {}}},
    PN: {panes: {}}, openPane() {}, panelGo() {}, closePane() { panel.remove(); },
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
  list.onclick({target: {closest: key => key === "[data-index]" ? {dataset: {index: 0}} : null}});
  assert.equal(timers.size, 0);
  assert.match(fields[".studio-detail"].innerHTML, /\/a/);
  assert.match(fields[".studio-detail"].child.textContent, /Send again/);
  fields["[data-pause]"].onclick();
  panel.close();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(timers.size, 0);
});

// openTrafficStudio on a page of stubs; answer() makes each TraefikTraffic result.
async function openStudio(answer, storage = {getItem: () => null, removeItem() {}, setItem() {}}) {
  const fields = {}, timers = new Set();
  const panel = {
    querySelector(key) { return fields[key] ??= {value: "", appendChild() {}, replaceChildren() {}}; },
    show() { this.open = true; },
    close() { this.open = false; this.onclose(); },
    remove() {},
    focus() {},
  };
  const ctx = vm.createContext({
    document: {createElement: tag => tag === "dialog" ? panel : {}, body: {appendChild() {}}},
    PN: {panes: {}}, openPane() {}, panelGo() {}, closePane() { panel.remove(); },
    state: {workspace: {root: "ws", project: "demo"}}, CTX: {active: {id: "local"}},
    localStorage: storage,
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
  assert.match(ui.fields[".studio-list"].innerHTML, /No requests yet/);
  assert.doesNotMatch(ui.fields["[data-status]"].textContent, /Cannot read/);
  await ui.tick();
  await ui.tick();
  assert.match(ui.fields["[data-status]"].textContent, /Cannot read traffic.*Docker unavailable/);
  assert.equal(ui.fields["[data-status]"].className, "bad-text");
  assert.match(ui.fields[".studio-list"].innerHTML, /\/kept/);
  assert.equal(ui.timers.size, 1);
  answers.push({Requests: [], Skipped: 0, Cursor: "2", Gateway: "g"});
  await ui.tick();
  assert.equal(ui.fields["[data-status]"].className, "small dim", "the failure is over");
});

test("an answer that comes while a request is inspected does not move the selection", async () => {
  let resolve, calls = 0;
  const ui = await openStudio(() => calls++ ? new Promise(done => { resolve = done; })
    : Promise.resolve({Requests: [request("/picked")], Skipped: 0, Cursor: "1", Gateway: "g"}));
  const reading = ui.tick();
  await ui.settle();
  ui.fields[".studio-list"].onclick({target: {closest: key => key === "[data-index]" ? {dataset: {index: 0}} : null}});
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
  assert.equal(ui.fields["[data-warning]"].textContent, "The gateway was started again: requests from just before are not listed.");
});

test("a list that starts in the middle says so, and later on what was missed", async () => {
  const answers = ["1", "2"].map((c) => ({Requests: [request("/" + c)], Skipped: 0, Cursor: c, Gateway: "g", Limited: true}));
  const ui = await openStudio(async () => answers.shift());
  assert.equal(ui.fields["[data-warning]"].textContent, "The list starts with the newest requests; older ones are not listed.");
  await ui.tick();
  assert.match(ui.fields["[data-warning]"].textContent, /^Requests came faster than they are read/);
});

test("closing the details goes on reading, unless reading was paused before", async () => {
  const pick = {target: {closest: key => key === "[data-index]" ? {dataset: {index: 0}} : null}};
  const escape = {key: "Escape", preventDefault() { this.stopped = true; }};
  const ui = await openStudio(async () => ({Requests: [request("/a")], Skipped: 0, Cursor: "1", Gateway: "g"}));
  ui.fields[".studio-detail"].hidden = true;
  ui.fields[".studio-list"].onclick(pick);
  assert.equal(ui.timers.size, 0);
  ui.panel.onkeydown(escape);
  assert.ok(escape.stopped, "Escape closes the details first");
  assert.equal(ui.fields[".studio-detail"].hidden, true);
  await ui.settle();
  assert.equal(ui.timers.size, 1);
  ui.fields["[data-pause]"].onclick();
  ui.fields[".studio-list"].onclick(pick);
  ui.panel.onkeydown(escape);
  await ui.settle();
  assert.equal(ui.timers.size, 0);
  const second = {key: "Escape", preventDefault() { this.stopped = true; }};
  ui.panel.onkeydown(second);
  assert.ok(!second.stopped, "Escape is then the window's (panels.js)");
});

test("the map names requests no route matched", () => {
  assert.match(ui.studioMap([{DurationMS: 1, DownstreamStatus: 404}]), /No route matched/);
});

test("a route's title says what it does, escaped", () => {
  const ctx = vm.createContext({esc: text => String(text).replaceAll("<", "&lt;"), __: String});
  vm.runInContext(readFileSync(require.resolve("../frontend/studio-tools.js"), "utf8"), ctx);
  const rule = {Name: "<x>", Path: "/a", Host: "api.localhost", Mode: "split", Target: "api", Secondary: "next", Percent: 20};
  const title = ctx.studioRuleTitle(rule);
  assert.match(title, /&lt;x>/);
  assert.match(title, /Split between two services/);
  assert.match(title, /api\.localhost\/a → api \+ next 20%/);
  assert.match(ctx.studioRuleTitle({...rule, Disabled: true}), />Off</);
  assert.doesNotMatch(ctx.studioRuleTitle({...rule, Mode: "docker"}), /next/);
});

test("times to compare are short, and never round a wait away", () => {
  const short = {0: "0.00 ms", 0.004: "&lt;0.01 ms", 0.42: "0.42 ms", 3: "3.0 ms", 228.6: "229 ms", 1234: "1.23 s", 123456: "123.46 s"};
  for (const [ms, text] of Object.entries(short)) assert.equal(ui.studioShort(Number(ms)), text);
  assert.equal(ui.studioShort(undefined), "—");
});

test("4xx and 5xx light up when there are any, and show only theirs", async () => {
  const ui = await openStudio(async () => ({Requests: [request("/ok"), {...request("/broken"), DownstreamStatus: 502}], Skipped: 0, Cursor: "1", Gateway: "g"}));
  const stats = ui.fields[".studio-stats"], list = ui.fields[".studio-list"];
  assert.match(stats.innerHTML, /class="bad-text">50\.0%/);
  assert.match(stats.innerHTML, /class="">0\.0%/);
  const click = {target: {closest: () => ({dataset: {filter: "5xx"}})}};
  stats.onclick(click);
  assert.match(list.innerHTML, /\/broken/);
  assert.doesNotMatch(list.innerHTML, /\/ok/);
  stats.onclick(click);
  assert.match(list.innerHTML, /\/ok/);
});

test("the traffic list is cleared only after a yes", async () => {
  const ui = await openStudio(async () => ({Requests: [request("/a")], Skipped: 0, Cursor: "1", Gateway: "g"}));
  const asked = [];
  let answer = false;
  ui.ctx.askConfirm = async title => { asked.push(title); return answer; };
  await ui.fields["[data-clear]"].onclick();
  assert.match(ui.fields[".studio-list"].innerHTML, /\/a/);
  answer = true;
  await ui.fields["[data-clear]"].onclick();
  assert.match(ui.fields[".studio-list"].innerHTML, /No requests yet/);
  assert.equal(asked.length, 2);
});

test("new requests do not move the list under its reader", async () => {
  const answers = [[request("/a")], [request("/b"), request("/c")]];
  const ui = await openStudio(async () => ({Requests: answers.shift(), Skipped: 0, Cursor: "1", Gateway: "g"}));
  const list = ui.fields[".studio-list"];
  list.querySelector = () => ({offsetHeight: 30, focus() {}});
  list.scrollTop = 100;
  await ui.tick();
  assert.equal(list.scrollTop, 160);
});

test("the lamp says live, paused or failed", async () => {
  const answers = [{Requests: [], Skipped: 0, Cursor: "", Gateway: "g"}, Error("down")];
  const ui = await openStudio(async () => { const a = answers.shift(); if (a instanceof Error) throw a; return a; });
  const lamp = ui.fields["[data-lamp]"];
  assert.equal(lamp.className, "dot docker");
  await ui.tick();
  assert.equal(lamp.className, "dot down");
  ui.fields["[data-pause]"].onclick();
  assert.equal(lamp.className, "dot paused");
});

test("a timed route in effect says when it ends", () => {
  const ctx = vm.createContext({esc: String, __: (s, ...a) => s.replace("{0}", a[0])});
  vm.runInContext(readFileSync(require.resolve("../frontend/studio-tools.js"), "utf8"), ctx);
  const mock = {Name: "m", Mode: "mock", Seconds: 60}, store = {Revision: 1000, Current: {Rules: [mock, {Name: "d", Mode: "docker", Seconds: 60}]}};
  assert.equal(ctx.studioExpiry(mock, store), 61000);
  assert.equal(ctx.studioExpiry(mock, {...store, Revision: 1999}), 61000, "as the agent counts");
  assert.equal(ctx.studioExpiry({...mock, Seconds: 600}, store), 61000, "a draft's time is not in effect");
  assert.equal(ctx.studioExpiry({...mock, Name: "new"}, store), 0);
  assert.equal(ctx.studioExpiry({...mock, Disabled: true}, store), 0);
  assert.equal(ctx.studioExpiry(store.Current.Rules[1], store), 0);
  assert.match(ctx.studioExpiryTag(61000, 60000), /until /);
  assert.match(ctx.studioExpiryTag(61000, 61000), /time is over/);
  assert.equal(ctx.studioExpiryTag(0), "");
});

test("a route's switch reads as on when the route is not disabled", () => {
  const ctx = vm.createContext({esc: String, __: String});
  vm.runInContext(readFileSync(require.resolve("../frontend/studio-tools.js"), "utf8"), ctx);
  const read = checked => ctx.studioReadPolicy({
    querySelectorAll: () => [{querySelectorAll: () => [{name: "Disabled", type: "checkbox", checked, dataset: {inverted: ""}}, {name: "TLS", type: "checkbox", checked: true, dataset: {}}]}],
    querySelector: () => ({checked: false}),
  }, {}).Rules[0];
  assert.deepEqual({...read(true)}, {Disabled: false, TLS: true});
  assert.deepEqual({...read(false)}, {Disabled: true, TLS: true});
});

test("a few errors are never shown as none, nor nearly all as all", () => {
  const cases = [[0, 5000, "0.0%"], [1, 5000, "&lt;0.1%"], [3, 5000, "0.1%"], [2500, 5000, "50.0%"], [4999, 5000, "&gt;99.9%"], [5000, 5000, "100.0%"], [0, 0, "—"]];
  for (const [n, all, text] of cases) assert.equal(ui.studioShare(n, all), text);
  const rows = Array.from({length: 5000}, (_, i) => ({DurationMS: 1, DownstreamStatus: i ? 200 : 502}));
  assert.match(ui.studioMap(rows), /class="bad-text">&lt;0\.1%/);
});

test("the 4xx filter goes by the status, not by a path with that text", async () => {
  const ui = await openStudio(async () => ({Requests: [request("/docs/4xx"), {...request("/gone"), DownstreamStatus: 404}], Skipped: 0, Cursor: "1", Gateway: "g"}));
  ui.fields['input[type="search"]'].value = "4xx";
  ui.fields['input[type="search"]'].oninput();
  assert.match(ui.fields[".studio-list"].innerHTML, /\/gone/);
  assert.doesNotMatch(ui.fields[".studio-list"].innerHTML, /docs/);
});

test("clearing keeps the requests that came while it was asked", async () => {
  const answers = [[request("/old")], [request("/old"), request("/meanwhile")], [request("/old"), request("/meanwhile")]];
  const ui = await openStudio(async () => ({Requests: answers.shift(), Skipped: 0, Cursor: "1", Gateway: "g"}));
  ui.ctx.askConfirm = async () => { await ui.tick(); return true; };
  await ui.fields["[data-clear]"].onclick();
  const list = ui.fields[".studio-list"];
  assert.match(list.innerHTML, /meanwhile/);
  assert.doesNotMatch(list.innerHTML, /\/old/);
  await ui.tick();
  assert.doesNotMatch(list.innerHTML, /\/old/, "a cleared request does not come back");
  assert.equal(list.innerHTML.match(/data-index/g).length, 1);
});

test("a request of another day says so", async () => {
  const now = new Date(), before = new Date(now - 3 * 864e5);
  const at = (path, d) => ({...request(path), StartUTC: d.toISOString()});
  const ui = await openStudio(async () => ({Requests: [at("/before", before), at("/now", now)], Skipped: 0, Cursor: "1", Gateway: "g"}));
  const html = ui.fields[".studio-list"].innerHTML;
  assert.equal(html.match(/studio-day/g).length, 1);
  assert.ok(html.indexOf("/now") < html.indexOf(before.toLocaleDateString()) && html.indexOf(before.toLocaleDateString()) < html.indexOf("/before"));
});

test("the form keeps every field and value of a route, also what is no longer on offer", () => {
  const ctx = vm.createContext({esc: String, __: String});
  vm.runInContext(readFileSync(require.resolve("../frontend/studio-tools.js"), "utf8"), ctx);
  const go = readFileSync(require.resolve("../../../internal/generate/studio.go"), "utf8");
  const body = go.match(/type StudioRule struct \{([^}]*)\}/)[1];
  const fields = [...body.matchAll(/^\s*([\w, ]+?)\s+(?:string|int|bool)\s*$/gm)].flatMap(m => m[1].split(/,\s*/));
  assert.ok(fields.length > 20, String(fields));
  const form = ctx.studioRuleForm({Name: "a", Mode: "split", Target: "gone", Secondary: "gone-too", Body: "\nx"}, {Targets: ["api"], Entries: ["web"]}, 0);
  for (const f of fields) assert.ok(form.includes('name="' + f + '"'), f + " would be lost");
  assert.match(form, /value="gone" selected>gone \(not found\)/);
  assert.match(form, /value="gone-too" selected/);
  assert.ok(form.includes('name="Body" rows="3">\n\nx'), "HTML drops the first line break of a textarea");
});

test("an error names the route, and no service that only looks like one", () => {
  const ctx = vm.createContext({esc: String, __: String});
  vm.runInContext(readFileSync(require.resolve("../frontend/studio-tools.js"), "utf8"), ctx);
  const rules = [{Name: "api"}, {Name: "a.*b"}];
  assert.equal(ctx.studioError("studio-api-1798000000000@file: disabled", rules), "api: disabled");
  assert.equal(ctx.studioError("service studio-api: not found, studio-other-1798000000000", rules), "service studio-api: not found, studio-other-1798000000000");
});

// Random use of the window against a gateway log kept apart: what is shown is what is in the log.
test("whatever is done in the window, the list and its numbers are those of the log", async () => {
  const done = {};
  for (let seed = 1; seed <= 60; seed++) {
    let n = seed;
    const random = max => { // mulberry32
      n = (n + 0x6D2B79F5) | 0;
      let t = Math.imul(n ^ (n >>> 15), 1 | n);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) % max;
    };
    const log = [], db = new Map();
    let clock = Date.now() - 1e6, seen = 0, clearedTo = 0;
    const write = () => {
      for (let i = random(4); i >= 0; i--) {
        // Some entries have the same Docker timestamp, some are the same line twice.
        if (random(3)) clock += 1 + random(900);
        const at = new Date(clock).toISOString();
        const path = "/p" + random(3);
        log.push({at, row: {...request(path), LogID: at + path, StartUTC: at, DurationMS: random(3000) / 7, DownstreamStatus: [200, 200, 404, 502][random(4)]}});
      }
    };
    // As the backend: from the cursor's timestamp on, that one included.
    const answer = async (_, __, ___, ____, cursor) => {
      const from = log.filter(e => !cursor || e.at >= cursor);
      seen = log.length;
      return {Requests: from.map(e => ({...e.row})), Skipped: 0, Cursor: log.at(-1)?.at || "", Gateway: "g"};
    };
    const storage = {getItem: k => db.get(k) ?? null, setItem: (k, v) => db.set(k, v), removeItem: k => db.delete(k)};
    write();
    let ui = await openStudio(answer, storage);
    ui.fields["[data-save]"].checked = true;
    ui.fields["[data-save]"].onchange();
    let paused = false, q = "";
    const steps = [];
    for (let step = 0; step < 40; step++) {
      const op = ["read", "read", "read", "filter", "pause", "detail", "clear", "reopen"][random(8)];
      steps.push(op);
      done[op] = (done[op] || 0) + 1;
      write();
      const list = ui.fields[".studio-list"];
      if (op === "read") { if (ui.timers.size) await ui.tick(); }
      if (op === "filter") {
        q = ["", "/p1", "5xx", "4xx"][random(4)];
        ui.fields['input[type="search"]'].value = q;
        ui.fields['input[type="search"]'].oninput();
      }
      if (op === "pause") { ui.fields["[data-pause]"].onclick(); paused = !paused; }
      if (op === "detail" && /data-index/.test(list.innerHTML)) {
        list.onclick({target: {closest: key => key === "[data-index]" ? {dataset: {index: 0}} : null}});
        ui.panel.onkeydown({key: "Escape", preventDefault() {}});
      }
      if (op === "clear") {
        const before = seen;
        ui.ctx.askConfirm = async () => { write(); if (ui.timers.size) await ui.tick(); return true; };
        await ui.fields["[data-clear]"].onclick();
        clearedTo = Math.max(clearedTo, before);
      }
      if (op === "reopen") {
        ui.panel.close();
        ui = await openStudio(answer, storage);
        paused = false;
        q = "";
      }
      await ui.settle();
      const context = "seed " + seed + ": " + steps.join(" ");
      assert.equal(ui.timers.size, paused ? 0 : 1, "reading goes on unless paused, " + context);
      const want = log.slice(clearedTo, seen).map(e => e.row).reverse()
        .filter(r => !q || (q === "/p1" ? r.RequestPath === q : Math.floor(r.DownstreamStatus / 100) === Number(q[0])));
      const html = ui.fields[".studio-list"].innerHTML;
      const shown = [...html.matchAll(/title="([^"]+Z)">[^]*?<b class="[^"]*">(\d+)<[^]*?title="([^"]+)"/g)].map(m => m.slice(1).join(" "));
      assert.deepEqual(shown, want.slice(0, 150).map(r => [r.StartUTC, r.DownstreamStatus, r.RequestPath].join(" ")), context);
      const stats = [...ui.fields[".studio-stats"].innerHTML.matchAll(/<strong[^>]*>([^]*?)<\/strong>/g)].map(m => m[1]);
      assert.equal(stats[0], String(want.length), context);
      const failed = want.filter(r => r.DownstreamStatus === 502).length;
      assert.equal(stats[2], want.length ? (100 * failed / want.length).toFixed(1) + "%" : "—", context);
      const times = want.map(r => r.DurationMS).sort((a, b) => a - b);
      assert.equal(stats[3], ui.ctx.studioShort(times[Math.ceil(times.length * .95) - 1]), context);
    }
  }
  for (const op of ["read", "filter", "pause", "detail", "clear", "reopen"]) assert.ok(done[op] > 100, op + " was hardly tried: " + done[op]);
});

test("coming back from the tools leaves the reading as it was", async () => {
  for (const paused of [false, true]) {
    const ui = await openStudio(async () => ({Requests: [request("/a")], Skipped: 0, Cursor: "1", Gateway: "g"}));
    let back;
    ui.ctx.openStudioTools = (...args) => { back = args.at(-1); };
    if (paused) ui.fields["[data-pause]"].onclick();
    ui.fields["[data-tools]"].onclick();
    assert.equal(ui.timers.size, 0);
    back();
    await ui.settle();
    assert.equal(ui.timers.size, paused ? 0 : 1);
  }
});

test("leaving a request's details by another way goes on reading too", async () => {
  const pick = {target: {closest: key => key === "[data-index]" ? {dataset: {index: 0}} : null}};
  for (const leave of ["filter", "map", "clear"]) {
    const ui = await openStudio(async () => ({Requests: [request("/a")], Skipped: 0, Cursor: "1", Gateway: "g"}));
    ui.ctx.askConfirm = async () => true;
    ui.fields[".studio-list"].onclick(pick);
    if (leave === "filter") ui.fields['input[type="search"]'].oninput();
    if (leave === "map") ui.fields["[data-map]"].onclick();
    if (leave === "clear") await ui.fields["[data-clear]"].onclick();
    await ui.settle();
    assert.equal(ui.timers.size, 1, leave);
  }
});
