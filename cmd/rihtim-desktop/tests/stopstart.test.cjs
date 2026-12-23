// Run with node --test cmd/rihtim-desktop/tests/stopstart.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const app = readFileSync(require.resolve("../frontend/app.js"), "utf8").replace(/\r\n/g, "\n");
const from = app.indexOf("const startsUnderWay");
const code = app.slice(from, app.indexOf("\n};\n", from) + 4);

function blocked(tasks, name) {
  const context = vm.createContext({ state: { tasks, workspace: { root: "/shop" } } });
  vm.runInContext(code + "\nthis.stopBlocked = stopBlocked;", context);
  return context.stopBlocked(name);
}
const start = { running: true, starts: true, service: "*", root: "/shop" };

test("Stop stays usable while the stack or a service is started", () => {
  assert.equal(blocked([start], "*"), false);
  assert.equal(blocked([{ ...start, service: "web" }], "*"), false);
  assert.equal(blocked([{ ...start, service: "web" }], "web"), false);
  assert.equal(blocked([], "*"), false);
});

test("Stop waits for what it must not end", () => {
  assert.equal(blocked([{ ...start, starts: false }], "*"), true);
  assert.equal(blocked([{ ...start, root: "/other" }], "*"), true);
  assert.equal(blocked([start, { ...start, starts: false }], "*"), true);
  // One service of a stack that is being started: the whole start is ended with Cancel or Stop.
  assert.equal(blocked([start], "web"), true);
  assert.equal(blocked([{ ...start, starts: false, running: false }], "*"), false);
});
