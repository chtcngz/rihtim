// scripts/pr.mjs. Run with node --test cmd/rihtim-desktop/tests/pr-script.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const script = import("../../../scripts/pr.mjs");
const run = (id, name, conclusion) => ({ id, name, status: conclusion ? "completed" : "in_progress", conclusion });

test("a pull request is green only when every required check passed", async () => {
  const { verdict } = await script, need = ["test", "gate"];
  assert.equal(verdict([run(1, "test", "success"), run(2, "gate", "success"), run(3, "binaries-macos", "cancelled")], need).state, "green");
  assert.deepEqual(verdict([run(1, "test", "success")], need).waiting, ["gate"]);
  assert.equal(verdict([], need).state, "waiting");
  assert.equal(verdict([run(1, "test", "cancelled"), run(2, "gate", "success")], need).state, "failed");
});

test("the newer run of a check counts, in any order", async () => {
  const { verdict } = await script;
  assert.equal(verdict([run(9, "test", "success"), run(1, "test", "failure")], ["test"]).state, "green");
  assert.equal(verdict([run(9, "test"), run(1, "test", "success")], ["test"]).state, "waiting");
});

test("a merge publishes nothing unless told to", async () => {
  const { mergeTitle, publishes, REPOS } = await script;
  assert.equal(mergeTitle("fix(cli): a", 7, REPOS.rihtim.skip, false), "fix(cli): a (#7) [skip release]");
  assert.equal(mergeTitle("fix(cli): a (#7) [skip release]", 7, REPOS.rihtim.skip, false), "fix(cli): a (#7) [skip release]");
  assert.equal(mergeTitle("fix(cli): a [skip release]", 7, REPOS.rihtim.skip, true), "fix(cli): a (#7)");
  assert.ok(publishes("chore(main): release 0.21.1"));
  assert.ok(!publishes("chore: tidy the release notes"));
});

test("of a log only what failed is kept", async () => {
  const { failures } = await script;
  const log = ["2026-12-28T10:00:00.1234567Z ok  a", "2026-12-28T10:00:00.1234567Z --- FAIL: TestX (0.1s)", "    x_test.go:4: got 1", ...Array(9).fill("ok  b")].join("\n");
  assert.deepEqual(failures(log).slice(0, 2), ["--- FAIL: TestX (0.1s)", "    x_test.go:4: got 1"]);
  assert.equal(failures(log).length, 6);
  assert.equal(failures(Array(500).fill("FAIL x").join("\n")).length, 60);
  assert.equal(failures("a\nb").length, 2); // nothing known: its end
});
