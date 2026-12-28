// Run with node --test cmd/rihtim-desktop/tests/logs.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

// The log parser of app.js (its formats and parseLines), run on its own.
const app = readFileSync(require.resolve("../frontend/app.js"), "utf8").replace(/\r\n/g, "\n");
const from = app.indexOf("const LOG_TIME");
const to = app.indexOf("\n}\n", app.indexOf("function parseLines(")) + 3;
const context = vm.createContext({});
vm.runInContext(app.slice(from, to) + "\nthis.parseLines = parseLines;", context);
// As plain values of this realm: assert compares prototypes too.
const parse = (lines) => JSON.parse(JSON.stringify(context.parseLines(lines, "")));
const levels = (lines) => parse(lines).map((l) => l.level);

test("JSON lines are records of their own, with their levels", () => {
  assert.deepEqual(levels([
    '{"ts":"2026-12-17T17:06:20Z","level":"INFO","service":"checkout","msg":"cache hit"}',
    '{"ts":"2026-12-17T17:06:21Z","level":"ERROR","msg":"upstream returned 503"}',
    "java.lang.IllegalStateException: upstream returned 503",
    "    at com.example.Service.handle(Service.java:22)",
    // After an error and its stack trace, the next record is not an error.
    '{"ts":"2026-12-17T17:06:22Z","level":"WARN","msg":"slow query"}',
    '{"level":30,"msg":"pino info"}',
    '{"@l":"Error","@mt":"serilog"}',
    '{"event":"no level"}',
  ]), ["info", "error", "error", "error", "warn", "info", "error", ""]);
});

test("a JSON line's level and message stand out", () => {
  const [line] = parse(['{"level":"warn","msg":"retrying"}']);
  assert.deepEqual(line.parts.filter(([cls]) => cls !== "dim").map(([cls, text]) => [cls, text]), [["level", "warn"], ["msg", "retrying"]]);
  assert.equal(line.parts.map(([, text]) => text).join(""), '{"level":"warn","msg":"retrying"}');
});

test("Traefik's and zerolog's short level names", () => {
  // Docker's timestamp first, as the app reads the log.
  const stamped = (lines) => lines.map((l) => "2026-12-17T17:05:09.123456789Z " + l);
  assert.deepEqual(levels(stamped([
    "2026-12-17T17:05:09Z WRN Traefik can reject some encoded characters",
    "2026-12-17T17:05:09Z INF Starting provider *docker.Provider",
    "2026-12-17T17:05:09Z ERR error=\"x\"",
  ])), ["warn", "info", "error"]);
});

test("lines without a date have the level they name, not the one of the line above", () => {
  assert.deepEqual(levels([
    "INFO satır 7",
    "ERROR hata 7",
    "  at com.ornek.Sinif(Sinif.java:12)",
    "INFO satır 8",
    "WARN: disk is filling up",
    "[error] no route",
    "16:56:09.123 [main] ERROR c.e.App -- it failed",
    "java.lang.IllegalStateException: it failed",
    "16:56:09.200 [main] INFO  c.e.App -- going on",
    "ERRORS found so far: 0", // a word, not a level
    "    ERROR in a quoted block stays with its line",
  ]), ["info", "error", "error", "info", "warn", "error", "error", "error", "info", "info", "info"]);
  const [line] = parse(["ERROR hata 7"]);
  assert.deepEqual(line.parts, [["", ""], ["level", "ERROR"], ["msg", " hata 7"]]);
});

test("a line of millions of characters is kept and shown only in part", () => {
  const huge = (n) => "2026-12-17T17:05:09.123456789Z " + `{"level":"error","msg":"dump","data":"${"x".repeat(n)}"}`;
  const [json, plain, usual] = parse([huge(3e6), "y".repeat(25000), huge(100)]);
  assert.equal(json.level, "error"); // read whole, then cut
  assert.equal(json.text.length, 20000);
  assert.equal(json.parts.map(([, text]) => text).join(""), json.text);
  assert.equal(json.text.length + json.more, huge(3e6).length - 31);
  assert.deepEqual([plain.text.length, plain.more], [20000, 5000]);
  assert.equal(usual.more, undefined);
});

// --- the log of a service that is not running ------------------------------------------------------
const slice = (a, b) => { const i = app.indexOf(a), j = app.indexOf(b, i); assert.ok(i >= 0 && j > i, a); return app.slice(i, j); };
function logPage(startLogs) {
  const on = {}, painted = [], rendered = [];
  const c = vm.createContext({
    __: (s) => s, setTimeout() {}, setInterval: () => 1, clearInterval() {}, svc: () => null, paintLog() {}, fillLog() {}, onSearchProgress() {},
    renderTab: () => rendered.push(c.state.selected), receiveLog: (text) => painted.push(text), on: (name, f) => { on[name] = f; },
    state: { view: "service", tab: "logs", selected: "mig", logs: { id: null, stream: 0, service: null, lines: [], follow: true } },
    api: () => ({ StopLogs() {}, StartLogs: (id, name) => startLogs(on, id, name) }),
  });
  vm.runInContext(readFileSync(require.resolve("../frontend/kept.js"), "utf8") + slice("async function startLogs", "// The heads of the log lines") + slice('  on("logs:output"', '  on("notice"') + "\nObject.assign(globalThis, { startLogs, logsTaskDone });", c);
  return { c, painted, rendered, logs: () => c.state.logs };
}

test("a stopped container's log, over before the call that asks for it returns, is shown", async () => {
  const p = logPage(async (on, id) => { on["logs:output"]({ id, text: "it failed\n" }); on["logs:end"]({ id, error: "" }); });
  await p.c.startLogs("mig");
  assert.deepEqual(p.painted, ["it failed\n"]);
  assert.deepEqual([p.logs().ended, p.logs().id], [true, null]);
});

test("a service that fails at once: its log is read again once the start is over", async () => {
  const p = logPage(async (on, id) => on["logs:end"]({ id, error: "" }));
  await p.c.startLogs("mig");
  p.c.logsTaskDone({ service: "other" });
  assert.deepEqual(p.rendered, []);
  p.c.logsTaskDone({ service: "mig" });
  assert.deepEqual(p.rendered, ["mig"]);
  assert.equal(p.logs().service, null, "renderTab starts it");
  // Reading up in an old log: it stays where it is.
  await p.c.startLogs("mig");
  Object.assign(p.logs(), { follow: false, lines: [{}] });
  p.c.logsTaskDone({ service: "*" });
  assert.deepEqual(p.rendered, ["mig"]);
});
