// Run with node --test cmd/rihtim-desktop/tests/impprogress.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
require("../frontend/i18n.js");
const p = require("../frontend/impprogress.js");

test("a copy's steps follow the backend's events, with their times in the log", () => {
  const run = p.impNewRun("copy");
  assert.deepEqual(Object.keys(run.steps), ["read", "list", "copy", "write", "open", "load"]);
  p.impReduce(run, { step: "read", state: "run", text: "Reading the project", at: 0 });
  p.impReduce(run, { step: "read", state: "done", took: 1200, at: 1200 });
  p.impReduce(run, { step: "copy", state: "run", done: 50, total: 200, bytes: 500, totalBytes: 2000, current: "web/a.ts", at: 5000 });
  const copy = run.steps.copy;
  assert.equal(run.steps.read.state, "done");
  assert.equal(copy.state, "run");
  assert.equal(p.impPercent(copy), 25);
  assert.match(p.impStepDetail(copy, 9000), /50 \/ 200 files .* left/);
  assert.match(p.impLogText(run), /Read the project: done in 1\.2 s/);
});

test("an error marks its step and ends the run", () => {
  const run = p.impNewRun("inplace");
  p.impReduce(run, { step: "read", state: "run", at: 0 });
  p.impReduce(run, { step: "read", state: "error", text: "docker compose: no such service", at: 300, took: 300 });
  assert.equal(run.steps.read.state, "error");
  assert.deepEqual(run.failed, { step: "read", text: "docker compose: no such service" });
  assert.match(p.impLogText(run), /ERROR docker compose/);
});

test("a bundle that is a compose project gets the steps it takes", () => {
  const run = p.impNewRun("zip");
  p.impReduce(run, { step: "read", state: "run", at: 10 });
  assert.ok(run.steps.read);
  assert.equal(p.impDur(125000), "2 min 05 s");
});
