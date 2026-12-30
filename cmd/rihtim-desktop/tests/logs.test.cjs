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
function logPage(startLogs, goOn = async () => "wait") {
  const on = {}, painted = [], rendered = [], ticks = [], asked = [], stopped = [];
  const c = vm.createContext({
    __: (s) => s, setTimeout() {}, setInterval: (f) => ticks.push(f), clearInterval: (n) => { ticks[n - 1] = null; }, svc: () => c.service, service: null, paintLog() {}, paintLogEnd() {}, fillLog() {}, onSearchProgress() {},
    renderTab: () => rendered.push(c.state.selected), receiveLog: (text) => painted.push(text), on: (name, f) => { on[name] = f; },
    state: { view: "service", tab: "logs", selected: "mig", logs: { id: null, stream: 0, service: null, lines: [], follow: true } },
    api: () => ({ StopLogs: (id) => stopped.push(id), StartLogs: (id, name) => startLogs(on, id, name), GoOnLogs: (id, after, name, keep) => { asked.push([after, name, keep]); return goOn(on, id); } }),
  });
  vm.runInContext(readFileSync(require.resolve("../frontend/kept.js"), "utf8") + slice("async function startLogs", "// The heads of the log lines") + slice('  on("logs:output"', '  on("notice"') + "\nObject.assign(globalThis, { startLogs, logsTaskDone, logsGoOn });", c);
  return { c, on, painted, rendered, asked, stopped, tick: async () => { for (const f of [...ticks]) if (f) await f(); }, logs: () => c.state.logs };
}

test("a stopped container's log, over before the call that asks for it returns, is shown", async () => {
  const p = logPage(async (on, id) => { on["logs:output"]({ id, text: "it failed\n" }); on["logs:end"]({ id, error: "" }); });
  await p.c.startLogs("mig");
  assert.deepEqual(p.painted, ["it failed\n"]);
  assert.deepEqual([p.logs().ended, p.logs().id], [true, null]);
});

test("a service made anew that fails at once: its log is read again once the start is over", async () => {
  const p = logPage(async (on, id) => on["logs:end"]({ id, error: "" }), async () => "new");
  await p.c.startLogs("mig");
  await p.c.logsTaskDone({ service: "other" });
  assert.deepEqual(p.rendered, []);
  await p.c.logsTaskDone({ service: "mig" });
  assert.deepEqual(p.rendered, ["mig"]);
  assert.equal(p.logs().service, null, "renderTab starts it");
});

// --- a container that keeps restarting ---------------------------------------------------------------
const crashed = async (goOn) => {
  const p = logPage(async (on, id) => on["logs:end"]({ id, error: "" }), goOn);
  await p.c.startLogs("mig");
  p.c.service = { container: { state: "restarting" } };
  return p;
};

test("a restart leaves the lines, the pause and the place read as they are", async () => {
  const p = await crashed(async () => "on");
  const lines = [{ text: "ERROR it failed" }], held = [{ text: "more" }], first = p.logs().over;
  Object.assign(p.logs(), { lines, held, paused: true, follow: false });
  await p.tick();
  assert.deepEqual(p.asked, [[first, "mig", true]]);
  const l = p.logs();
  assert.deepEqual([l.lines === lines, l.held === held, l.paused, l.follow, l.ended], [true, true, true, false, false]);
  assert.deepEqual(p.rendered, [], "the tab is not drawn anew");
  // What the new run writes comes under the new name, and its end is waited out like the first.
  p.on["logs:output"]({ id: l.id, text: "again\n" });
  assert.deepEqual(p.painted, ["again\n"]);
  p.on["logs:end"]({ id: l.id, error: "" });
  await p.tick();
  assert.equal(p.asked.length, 2);
  assert.notEqual(p.asked[1][0], first);
});

test("the log is asked for only while the container may run, and one time for each end", async () => {
  const p = await crashed(async () => "wait");
  p.c.service.container.state = "exited";
  await p.tick();
  assert.equal(p.asked.length, 0);
  p.c.service.container.state = "restarting";
  await p.tick();
  await p.tick();
  assert.equal(p.asked.length, 2, "not started again yet: asked again");
  assert.deepEqual([p.logs().ended, p.logs().id], [true, null]);
  await p.c.startLogs("other");
  p.asked.length = 0;
  p.c.state.logs.ended = false;
  await p.tick();
  assert.equal(p.asked.length, 0, "another service's log is open");
});

test("a run that is over before the answer comes is still waited for", async () => {
  const p = await crashed(async (on, id) => { on["logs:output"]({ id, text: "short\n" }); on["logs:end"]({ id, error: "" }); return "on"; });
  await p.tick();
  assert.deepEqual(p.painted, ["short\n"]);
  assert.deepEqual([p.logs().ended, p.logs().id], [true, null]);
  assert.deepEqual(p.stopped, []);
  await p.tick();
  assert.equal(p.asked.length, 2);
});

test("lines that come after the word of the log's end are not lost", async () => {
  const p = await crashed(async () => "wait");
  p.on["logs:output"]({ id: p.logs().over, text: "late\n" });
  p.on["logs:output"]({ id: "log-of-another", text: "no\n" });
  assert.deepEqual(p.painted, ["late\n"]);
});

test("a log left while it was asked for is not followed", async () => {
  let answer;
  const p = await crashed(() => new Promise((r) => { answer = r; }));
  const going = p.c.logsGoOn(), id = p.logs().id;
  await p.c.startLogs("other");
  answer("on");
  await going;
  assert.ok(p.stopped.includes(id));
});

test("between two runs stands a note, and the new run's lines are no rest of the old one's error", () => {
  const lines = parse(["ERROR it failed", "    at a.b.C.d(C.java:1)", "\x1erihtim:started 137", "a line with no level", "\x1erihtim:started", "x"]);
  assert.deepEqual(lines.map((l) => [l.note || "", l.code ?? "", l.level]), [["", "", "error"], ["", "", "error"], ["again", "137", ""], ["", "", ""], ["again", "", ""], ["", "", ""]]);
});

test("the way to stop it is shown while it keeps restarting", () => {
  const note = (c, more) => {
    const x = vm.createContext({ __: (s, n) => s.replace("{0}", n), esc: String, IC: {}, dockerContainerOf: () => c, stopBlocked: () => false });
    vm.runInContext(slice("function logNote(", "async function startLogs") + "\nthis.logNote = logNote;", x);
    return x.logNote({ name: "mig", label: "Mig", where: "restarting", ...more });
  };
  assert.match(note({ crashLoop: true, restartCount: 7 }), /7 times[\s\S]*data-op="stop"/);
  for (const c of [undefined, { crashLoop: false, restartCount: 9 }, { crashLoop: true, restartCount: 1 }]) assert.equal(note(c), "");
  assert.match(note({ crashLoop: true, restartCount: 7 }, { where: "host", switch: true }), /runs on your machine/);
});
