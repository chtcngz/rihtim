// Run with node --test cmd/rihtim-desktop/tests/sharedroute.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const app = readFileSync(require.resolve("../frontend/app.js"), "utf8");
const from = app.indexOf("function traefikHTML(s)");
const context = vm.createContext({
  __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
  esc: String, busy: () => false, traceHTML: () => "", WHERE: {},
  state: {
    workspace: {}, trace: {}, traefik: { data: { routes: [] } },
    services: [
      { name: "user", label: "user", route: "/api/user", where: "docker", url: "http://localhost/api/user/" },
      { name: "user-ter", label: "user-ter", route: "/api/user", where: "docker", routeTo: "user", url: "" },
    ],
  },
});
vm.runInContext(app.slice(from, app.indexOf("\n}\n", from) + 3) + "\nthis.traefikHTML = traefikHTML;", context);

test("a service whose route another one gets says where it goes", () => {
  const rows = context.traefikHTML({ name: "traefik" }).split("<tr>").filter((r) => r.includes('data-select="user'));
  assert.equal(rows.length, 2);
  assert.match(rows[0], />container</);
  assert.doesNotMatch(rows[0], /goes to user/);
  assert.match(rows[1], /goes to user</);
  assert.doesNotMatch(rows[1], />container</);
});
