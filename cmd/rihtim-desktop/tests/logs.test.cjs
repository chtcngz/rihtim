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
