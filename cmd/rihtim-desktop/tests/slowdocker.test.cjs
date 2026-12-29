// Run with node --test cmd/rihtim-desktop/tests/slowdocker.test.cjs
// Docker too busy to answer in time: what was known of its containers stays, and a service's page follows the list.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const docker = readFileSync(require.resolve("../frontend/docker.js"), "utf8").replace(/\r\n/g, "\n");
const db = { id: "0123456789abcdef", name: "shop-db-1", state: "running", explorerType: "postgres", restartCount: 0 };

function page(view = "service") {
  const ctx = vm.createContext({
    dk: { containers: null, history: {} }, state: { view, selected: "db" }, painted: 0,
    svc: (name) => ({ name, container: { id: "0123456789ab" } }), paintDocker() {},
  });
  vm.runInContext(`dockerContainerOf = (s) => (dk.containers || []).find((c) => c.id.startsWith(s.container.id)); refreshService = () => { painted++; };`, ctx);
  vm.runInContext(docker.slice(docker.indexOf("// A Docker too busy"), docker.indexOf("async function dkPoll")), ctx);
  return ctx;
}

test("a pass that ran out of time does not empty the list", () => {
  const p = page();
  p.applyDockerSnapshot({ containers: [db] });
  p.applyDockerSnapshot({ containers: [], stats: [], error: 'Get "http://docker/containers/json": context deadline exceeded' });
  assert.equal(p.dk.containers.length, 1);
  assert.match(p.dk.error, /deadline exceeded/);
});

test("a Docker that is gone has no containers", () => {
  const p = page();
  p.applyDockerSnapshot({ containers: [db] });
  p.applyDockerSnapshot({ containers: [], error: "dial unix /var/run/docker.sock: connect: no such file or directory" });
  assert.equal(p.dk.containers.length, 0);
});

test("a service's page is painted again when its container comes into the list, and only then", () => {
  const p = page();
  p.applyDockerSnapshot({ containers: [] });
  const before = p.painted;
  p.applyDockerSnapshot({ containers: [db] });
  assert.equal(p.painted, before + 1);
  p.applyDockerSnapshot({ containers: [{ ...db, status: "Up 2 minutes" }] });
  assert.equal(p.painted, before + 1);
  p.applyDockerSnapshot({ containers: [{ ...db, restartCount: 1 }] });
  assert.equal(p.painted, before + 2);
});

test("no page of a service, nothing is painted", () => {
  const p = page("docker");
  p.applyDockerSnapshot({ containers: [db] });
  assert.equal(p.painted, 0);
});
