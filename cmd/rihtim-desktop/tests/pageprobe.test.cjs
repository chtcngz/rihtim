// The script Rıhtım puts in a page while its errors are collected (internal/pageprobe/probe.js).
// Run with node --test cmd/rihtim-desktop/tests/pageprobe.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

const src = readFileSync(join(__dirname, "../../../internal/pageprobe/probe.js"), "utf8");
function open(fetch = async () => ({ status: 200 })) {
  const sent = [], on = {}, written = [];
  let timer;
  const w = {
    document: { currentScript: { dataset: { to: "/shop/__rihtim/browser" } }, baseURI: "http://localhost/shop/" },
    navigator: { sendBeacon: (to, body) => sent.push([to, JSON.parse(body)]) }, performance: { now: () => 5 }, location: { origin: "http://localhost", pathname: "/shop/" },
    addEventListener: (name, fn) => { on[name] = fn; }, setTimeout: (fn) => { timer = fn; return 1; }, clearTimeout() {},
    console: { error: (...a) => written.push(a) }, fetch, Request: class {}, XMLHttpRequest: class { open() {} send() {} addEventListener(n, fn) { this[n] = fn; } }, URL,
  };
  w.window = w;
  vm.createContext(w);
  vm.runInContext(src, w);
  return { w, on, sent, written, flush: () => { timer?.(); return sent.flatMap(([, b]) => b.reports).filter((r) => r.kind !== "page"); } };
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
