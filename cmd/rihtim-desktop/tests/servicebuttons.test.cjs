// Run with node --test cmd/rihtim-desktop/tests/servicebuttons.test.cjs
// The buttons on a service's page: Start while it does not run, Stop while it does, the gateway's Studio beside them.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");
const fnOf = (src, name) => { const i = src.indexOf(`function ${name}(`); assert.ok(i >= 0, name); return src.slice(i, src.indexOf("\n}\n", i) + 3); };

// Every script of the page is there, as in the app.
const ctx = vm.createContext({
  RIHTIM_SAVED: { language: "en" }, window: { addEventListener() {} }, document: { addEventListener() {} },
  IC: {}, WHERE: {}, esc: (s) => String(s ?? ""), ago: () => "", PN: { panes: {} }, panelIcon: () => "",
  dk: { containers: [] }, state: { stats: {}, tasks: [], facts: { realm: {}, drift: {} }, profiles: [], workspace: { gatewayKind: "traefik" } },
  displayWhere: (s) => s.where, busy: () => false, startsUnderWay: () => [], stopBlocked: () => false, driftBadge: () => "",
  explorerButton: () => "", panelOf: () => undefined, statusText: String,
});
for (const f of ["i18n-tr.js", "i18n.js"]) vm.runInContext(read(f), ctx);
for (const f of ["statsOf", "dockerContainerOf", "serviceHeader"]) vm.runInContext(fnOf(read("app.js"), f), ctx);
vm.runInContext(fnOf(read("studio.js"), "studioButton"), ctx);

const container = (state) => ({ id: "0123456789ab", state, status: "" });
const buttons = (over) => {
  const html = ctx.serviceHeader({ name: "api", label: "api", where: "docker", enabled: true, imageName: "api:1", image: {}, container: container("running"), ...over });
  return [...html.matchAll(/data-(?:op="(\w+)"|(studio)-open)/g)].map((m) => m[1] || m[2]).filter((op) => ["start", "stop", "studio"].includes(op));
};

test("a service that does not run can be started", () => {
  assert.deepEqual(buttons({ where: "missing", container: null }), ["start"]);
  assert.deepEqual(buttons({ where: "stopped", container: container("exited") }), ["start"]);
  assert.deepEqual(buttons({ where: "done", container: container("exited") }), ["start"]);
});

test("one that runs can be stopped, not started", () => assert.deepEqual(buttons({}), ["stop"]));

test("the project's own Traefik has its Studio beside them", () => {
  assert.deepEqual(buttons({ gateway: true }), ["stop", "studio"]);
  assert.deepEqual(buttons({ gateway: true, where: "missing", container: null }), ["start", "studio"]);
});
