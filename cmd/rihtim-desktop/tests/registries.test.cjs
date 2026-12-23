// Run with node --test cmd/rihtim-desktop/tests/registries.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

// Docker → Settings → Registries' helpers of registries.js, on their own.
const src = readFileSync(require.resolve("../frontend/registries.js"), "utf8");
const part = src.slice(src.indexOf("const RG ="), src.indexOf("async function rgLoad"));
const context = vm.createContext({
  __: (s, ...a) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
});
vm.runInContext(part + "\nthis.h = { RG, rgSplit, rgClean, rgDirty, rgViaText, rgPlanLines };", context);
const { RG, rgSplit, rgClean, rgDirty, rgViaText, rgPlanLines } = context.h;

test("targets are typed separated by commas or spaces", () => {
  assert.deepEqual([...rgSplit(" nexus:8082/hub, harbor.corp  mirror ")], ["nexus:8082/hub", "harbor.corp", "mirror"]);
  assert.deepEqual([...rgSplit("")], []);
  assert.deepEqual([...rgSplit(undefined)], []);
});

test("strict mode is off where the settings do not say", () => {
  assert.equal(JSON.stringify(rgClean(null)), JSON.stringify({ strict: false, rules: [] }));
  assert.equal(JSON.stringify(rgClean({ rules: [{ source: " docker.io ", targets: ["a"] }] })),
    JSON.stringify({ strict: false, rules: [{ source: "docker.io", targets: ["a"] }] }));
});

test("Save is offered only for a change", () => {
  RG.view = { settings: { strict: false, rules: [{ source: "docker.io", targets: ["nexus:8082"] }] } };
  RG.edit = rgClean(RG.view.settings);
  assert.equal(rgDirty(), false);
  RG.edit.strict = true;
  assert.equal(rgDirty(), true);
  RG.edit.strict = false;
  RG.edit.rules[0].targets = ["nexus:8082", "harbor.corp"];
  assert.equal(rgDirty(), true);
  RG.view = null;
  assert.equal(rgDirty(), false);
});

test("where a login is kept", () => {
  assert.equal(rgViaText("auths"), "config.json");
  assert.equal(rgViaText("credHelpers:gh"), "credential helper gh");
  assert.equal(rgViaText("credsStore:desktop"), "credential store desktop");
});

test("Try an image lists the candidates in order", () => {
  assert.deepEqual([...rgPlanLines(null)], []);
  const lines = rgPlanLines({ candidates: [
    { ref: "nexus:8082/postgres:16", registry: "nexus:8082", loggedIn: true },
    { ref: "postgres:16", registry: "docker.io", own: true },
  ] });
  assert.equal(JSON.stringify(lines), JSON.stringify([
    { n: 1, ref: "nexus:8082/postgres:16", from: "nexus:8082 (logged in)", own: false },
    { n: 2, ref: "postgres:16", from: "Docker Hub", own: true },
  ]));
});
