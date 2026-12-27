// The script Rıhtım puts in a page while its errors are collected (internal/pageprobe/probe.js).
// Run with node --test cmd/rihtim-desktop/tests/pageprobe.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

const src = readFileSync(join(__dirname, "../../../internal/pageprobe/probe.js"), "utf8");
// extra: what else the browser has. wait lets that much time pass, flush all that is still to come.
function open(fetch = async () => ({ status: 200 }), extra = {}) {
  const sent = [], on = {}, written = [], timers = new Map(), observers = {};
  let clock = 5, ids = 0;
  const w = {
    document: { currentScript: { dataset: { to: "/shop/__rihtim/browser" } }, baseURI: "http://localhost/shop/", addEventListener: (name, fn) => { on["document " + name] = fn; } },
    navigator: { sendBeacon: (to, body) => sent.push([to, JSON.parse(body)]) }, performance: { now: () => clock }, location: { origin: "http://localhost", pathname: "/shop/" },
    addEventListener: (name, fn) => { on[name] = fn; }, setTimeout: (fn, ms = 0) => { timers.set(++ids, { at: clock + ms, fn }); return ids; }, clearTimeout: (id) => timers.delete(id),
    PerformanceObserver: class { constructor(fn) { this.fn = fn; } observe({ type }) { const before = observers[type], fn = this.fn; observers[type] = (...e) => { before?.(...e); fn({ getEntries: () => e }); }; } },
    console: { error: (...a) => written.push(a) }, fetch, Request: class {}, XMLHttpRequest: class { open() {} send() {} addEventListener(n, fn) { this[n] = fn; } }, URL, ...extra,
  };
  w.window = w;
  vm.createContext(w);
  vm.runInContext(src, w);
  const wait = (ms) => {
    for (const end = clock + ms; ;) {
      const [id, t] = [...timers].filter(([, x]) => x.at <= end).sort((a, b) => a[1].at - b[1].at)[0] || [];
      if (!t) { if (ms < 1e6) clock = end; return; }
      timers.delete(id);
      clock = Math.max(clock, t.at);
      t.fn();
    }
  };
  return { w, on, sent, written, observers, wait, flush: () => { wait(1e6); return sent.flatMap(([, b]) => b.reports).filter((r) => r.kind !== "page" && r.kind !== "wait"); }, told: (kind) => sent.flatMap(([, b]) => b.reports).filter((r) => r.kind === kind) };
}

test("an error in a loop is one report, told at once with the page", () => {
  const p = open();
  for (let i = 0; i < 1000; i++) p.w.console.error("same", { a: 1 });
  assert.equal(p.written.length, 1000); // the page's console has them all
  const [r, ...more] = p.flush();
  assert.equal(more.length, 0);
  assert.equal(`${r.kind} ${r.text} ${r.count}`, 'console same {"a":1} 1000');
  assert.equal(p.sent[0][0], "/shop/__rihtim/browser");
  assert.equal(p.sent[0][1].page, "/shop/");
});

test("one error told in two ways is one", () => {
  const p = open(), e = vm.runInContext("new Error('x')", p.w);
  p.w.console.error("caught:", e);
  p.on.error({ target: p.w, error: e });
  p.on.unhandledrejection({ reason: e });
  assert.equal(p.flush().length, 1);
});

test("a page that never stops failing tells 64 things at a time", () => {
  const p = open();
  for (let i = 0; i < 5000; i++) p.w.console.error("no " + i, "x".repeat(5000));
  const got = p.flush();
  assert.ok(got.length <= 64);
  assert.ok(got.every((r) => r.text.length <= 1000 && r.stack.length <= 4000));
  assert.ok(p.sent.every(([, b]) => JSON.stringify(b).length < 64 * 1024)); // more than that a beacon refuses
});

test("a request that failed is told without its values, and the page has its answer", async () => {
  const stop = Object.assign(new Error("stopped"), { name: "AbortError" });
  const p = open(async (url) => { if (/stop/.test(url)) throw stop; if (/down/.test(url)) throw new TypeError("Failed to fetch"); return { status: /missing/.test(url) ? 404 : 200 }; });
  assert.equal((await p.w.fetch("/missing?token=secret", { method: "post" })).status, 404);
  assert.equal((await p.w.fetch("/fine")).status, 200);
  await assert.rejects(p.w.fetch("/down"), /Failed/);
  await assert.rejects(p.w.fetch("/stop"), /stopped/); // the page itself ended it
  assert.deepEqual(p.flush().map((r) => `${r.method} ${r.url} ${r.status}`), ["POST http://localhost/missing?… 404", "GET http://localhost/down 0"]);
  assert.doesNotMatch(JSON.stringify(p.sent), /secret/);
});

test("a file that did not load, and XMLHttpRequest", () => {
  const p = open();
  p.on.error({ target: { tagName: "IMG", src: "http://localhost/logo.png?v=1" } });
  const x = new p.w.XMLHttpRequest();
  x.open("GET", "/api");
  x.send();
  x.status = 500;
  x.load.call(x);
  assert.deepEqual(p.flush().map((r) => [r.kind, r.text, r.url, r.status].join(" ")), ["load img http://localhost/logo.png?…  ".trimEnd() + " ", "http  http://localhost/api 500"]);
});

const speed = (p) => p.flush().map((r) => [r.kind, r.url, r.times ?? r.ms, r.distinct]);

test("a request for every row is told once, with how many there were", async () => {
  const p = open();
  for (let i = 1; i <= 8; i++) { await p.w.fetch(`/stock/${i}.json?token=secret`); p.wait(50); }
  assert.deepEqual(speed(p), [["repeat", "http://localhost/stock/1.json?…", 8, 8]]);
});

test("the same request twice at once is told; a few that differ, a POST and a poll are not", async () => {
  const p = open();
  await p.w.fetch("/a"); await p.w.fetch("/a");
  for (const x of [1, 2, 3]) await p.w.fetch("/order/" + x);
  await p.w.fetch("/b", { method: "POST" }); await p.w.fetch("/b", { method: "POST" });
  for (let i = 0; i < 5; i++) { p.wait(2000); await p.w.fetch("/poll"); }
  assert.deepEqual(speed(p), [["repeat", "http://localhost/a", 2, 1]]);
});

test("requests that never pause are told all the same", async () => {
  const p = open();
  for (let i = 0; i < 60; i++) { await p.w.fetch("/busy"); p.wait(200); }
  assert.ok(speed(p).length >= 2);
});

test("a slow answer says how long the server took, and what it told of it", async () => {
  let p;
  p = open(async (url) => {
    p.wait(/fast/.test(url) ? 100 : 1200);
    p.observers.resource({ name: "http://localhost/report?month=12", requestStart: 10, responseStart: 1010, encodedBodySize: 700, serverTiming: [{ name: "db", duration: 950.4 }, { name: "miss", duration: 0 }] });
    return { status: 200 };
  });
  await p.w.fetch("/report?month=12");
  await p.w.fetch("/fast");
  const [r, ...more] = p.flush();
  assert.equal(more.length, 0);
  assert.deepEqual([r.kind, r.url, r.ms, r.wait, r.size, r.text], ["slow", "http://localhost/report?…", 1200, 1000, 700, "db 950 ms"]);
});

test("a picture far larger than it is shown", () => {
  const p = open(), img = (o) => p.on["document load"]({ target: { tagName: "IMG", naturalWidth: 2400, naturalHeight: 1600, clientWidth: 120, clientHeight: 80, ...o } });
  p.observers.resource({ name: "http://localhost/small.jpg", encodedBodySize: 9e3 }, { name: "http://localhost/big.jpg", encodedBodySize: 2e5 });
  for (const src of ["big.jpg", "big.jpg", "small.jpg", "drawn.svg"]) img({ currentSrc: "http://localhost/" + src });
  img({ currentSrc: "http://localhost/fits.jpg", clientWidth: 1300, clientHeight: 900 });
  img({ currentSrc: "http://localhost/hidden.jpg", clientWidth: 0 });
  assert.deepEqual(p.flush().map((r) => [r.url, r.size, r.natural, r.shown]), [["http://localhost/big.jpg", 2e5, "2400×1600", "120×80"]]);
});

test("a freeze has the function most of it went to", async () => {
  const at = (t, stackId) => ({ timestamp: t, stackId });
  const trace = {
    resources: ["http://localhost/app.js"],
    frames: [{ name: "click", resourceId: 0, line: 1, column: 5 }, { name: "compare", resourceId: 0, line: 2, column: 9 }, { name: "other", resourceId: 0, line: 3, column: 1 }],
    stacks: [{ frameId: 0 }, { frameId: 1, parentId: 0 }, { frameId: 2, parentId: 0 }],
    samples: [at(5, 2), at(110, 1), at(120, 1), at(130, 2), at(140, 1), at(900, 2)],
  };
  const p = open(undefined, { Profiler: class { addEventListener() {} async stop() { return trace; } } });
  p.observers.longtask({ startTime: 0, duration: 120 }, { startTime: 100, duration: 300 });
  await new Promise(setImmediate);
  const [r, ...more] = p.flush();
  assert.equal(more.length, 0);
  assert.equal(r.ms, 300);
  assert.equal(r.stack, "    at compare (http://localhost/app.js:2:9)\n    at click (http://localhost/app.js:1:5)");
});

test("a freeze in a browser without a profiler is told without a place", async () => {
  const p = open();
  p.observers.longtask({ startTime: 0, duration: 250 });
  await new Promise(setImmediate);
  assert.deepEqual(p.flush().map((r) => [r.kind, r.ms, r.stack]), [["freeze", 250, ""]]);
});

test("a request that is not answered yet is told at once, three times at most, without its values", async () => {
  let answer;
  const p = open(() => new Promise((r) => { answer ||= r; }));
  const asked = p.w.fetch("/report/7?token=secret");
  p.w.fetch("http://elsewhere.example/x");
  p.wait(300);
  assert.equal(p.told("wait").length, 0);
  p.wait(100);
  assert.deepEqual(p.told("wait").map((r) => `${r.method} ${r.url} ${r.ms}`), ["GET http://localhost/report/7?… 350"]);
  p.wait(60000);
  assert.equal(p.told("wait").length, 3);
  answer({ status: 200 });
  await asked;
});

test("an answered request is not told as waiting, and many at once are told as one", async () => {
  const p = open(async () => ({ status: 200 }));
  await p.w.fetch("/fast");
  p.wait(5000);
  assert.equal(p.told("wait").length, 0);
  const q = open(() => new Promise(() => {}));
  for (let i = 0; i < 50; i++) q.w.fetch("/row/" + i);
  q.wait(400);
  assert.equal(q.told("wait").length, 1);
});

test("what opening the page took, only when it was looked at", () => {
  const visit = (hidden) => {
    const p = open(undefined, { performance: { now: () => 5, getEntriesByType: (t) => t === "navigation" ? [{ loadEventEnd: 900.4, encodedBodySize: 1000 }] : [{ name: "http://localhost/a.js", encodedBodySize: 500 }, { name: "http://localhost/shop/__rihtim/browser.js", encodedBodySize: 9 }] } });
    p.w.document.hidden = hidden;
    p.observers["largest-contentful-paint"]({ startTime: 300 }, { startTime: 700.6 });
    p.observers.longtask({ startTime: 0, duration: 150 }, { startTime: 200, duration: 90 });
    p.on.load({ target: p.w.document });
    return p.flush().filter((r) => r.kind === "visit").map((r) => r.visit);
  };
  assert.deepEqual(visit(false), [{ shown: 701, load: 900, requests: 1, size: 1500, frozen: 140 }]);
  assert.deepEqual(visit(true), []);
});
