// Run with node --test cmd/rihtim-desktop/tests/startall.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const app = readFileSync(require.resolve("../frontend/app.js"), "utf8").replace(/\r\n/g, "\n");
const from = app.indexOf("function nothingToStart");
const context = vm.createContext({});
vm.runInContext(app.slice(from, app.indexOf("\n}\n", from) + 3) + "\nthis.nothingToStart = nothingToStart;", context);
const nothing = context.nothingToStart;

const web = { enabled: true, where: "docker" };
const gateway = { enabled: true, where: "missing", generated: true };

test("Start all is off for a project docker compose started, though it has no gateway yet", () => {
  assert.equal(nothing([web, { ...gateway, idle: true }]), true);
});

test("Start all is on while something is to be started", () => {
  assert.equal(nothing([web, gateway]), false);
  assert.equal(nothing([web, { enabled: true, where: "stopped" }, { ...gateway, idle: true }]), false);
  assert.equal(nothing([]), false);
  assert.equal(nothing([web, { enabled: false, where: "off" }]), true);
});
