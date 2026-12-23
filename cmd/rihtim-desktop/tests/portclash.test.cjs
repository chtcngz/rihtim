// Run with node --test cmd/rihtim-desktop/tests/portclash.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");
const cut = (source, start) => {
  const from = source.indexOf(start);
  return source.slice(from, source.indexOf("\n}\n", from) + 3);
};
const code = cut(read("variant.js"), "async function startAll(") + cut(read("app.js"), "function gatewayMoves(");

// startAll with these clashes, and the answer the dialog would get.
async function start(clashes, answer) {
  const seen = { toasts: [], tasks: [], asked: 0 };
  const context = vm.createContext({
    api: () => ({ CheckStart: async () => clashes }),
    toast: (...args) => seen.toasts.push(args),
    stackTask: (...args) => seen.tasks.push(args[0]),
    askPortClash: async () => { seen.asked++; return answer; },
    __: (s, ...args) => s.replace(/\{(\d+)\}/g, (_, i) => args[i]),
  });
  vm.runInContext(code + "\nthis.startAll = startAll; this.gatewayMoves = gatewayMoves;", context);
  await context.startAll();
  return { ...seen, moves: context.gatewayMoves(clashes) };
}

const gateway = { port: 80, service: "traefik", containerId: "", instead: 8080 };

test("a program on the gateway's port is a warning, and the stack starts", async () => {
  const r = await start([gateway]);
  assert.equal(r.asked, 0);
  assert.deepEqual(r.tasks, ["Up"]);
  assert.equal(r.toasts.length, 1);
  assert.match(r.toasts[0].join(" "), /80 is in use.*8080.*warn/);
});

test("a container on it, or another service's port, is still asked", async () => {
  for (const clashes of [
    [{ ...gateway, containerId: "c1" }],
    [gateway, { port: 5432, service: "db", containerId: "" }],
    [{ port: 80, service: "traefik", containerId: "" }], // no free port
  ]) {
    const r = await start(clashes, null);
    assert.equal(r.asked, 1);
    assert.deepEqual(r.tasks, []);
    assert.equal(r.toasts.length, 0);
  }
});

test("the dialogs say which port the gateway takes", async () => {
  assert.match((await start([gateway])).moves, /port 8080 while 80 is held/);
  assert.equal((await start([{ port: 5432, containerId: "" }], null)).moves, "");
});

test("nothing held: it only starts", async () => {
  const r = await start([]);
  assert.deepEqual([r.asked, r.toasts.length, r.tasks], [0, 0, ["Up"]]);
});
