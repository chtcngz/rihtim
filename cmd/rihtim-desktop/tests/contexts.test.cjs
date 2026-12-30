// Run with node --test cmd/rihtim-desktop/tests/contexts.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const code = readFileSync(require.resolve("../frontend/contexts.js"), "utf8");

test("when Rıhtım goes to another engine by itself, the window follows", async () => {
  const on = {}, done = [];
  const c = vm.createContext({
    __: (s) => s, $: () => null, console, document: { addEventListener() {}, getElementById: () => null, querySelector: () => null },
    window: { addEventListener() {}, runtime: { EventsOn: (n, fn) => { on[n] = fn; } } },
    api: () => ({ DockerContexts: async () => [{ id: "local" }], ActiveDockerContext: async () => ({ id: "local" }) }),
    oeLoad: async () => done.push("engine"), dsLoad: () => done.push("settings"), state: { view: "docker" }, dk: { tab: "settings" },
  });
  vm.runInContext(code + "\nthis.CTX = CTX; paintContextSwitcher = () => {}; CTX.active = { id: 'rihtim-engine' };", c);
  await on["docker:context"]();
  assert.equal(c.CTX.active.id, "local");
  assert.deepEqual(done, ["engine", "settings"]);
});
