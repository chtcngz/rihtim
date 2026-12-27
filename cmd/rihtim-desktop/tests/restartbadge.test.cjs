// Run with node --test cmd/rihtim-desktop/tests/restartbadge.test.cjs
// How often Docker restarted a container shows beside its state: in the container list and on the
// service's page.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");
const fnOf = (src, name) => { const i = src.indexOf(`function ${name}(`); assert.ok(i >= 0, name); return src.slice(i, src.indexOf("\n}\n", i) + 3); };

const ID = "0123456789abcdef0123456789abcdef";

function screen({ lang = "en", containers = [] } = {}) {
  const ctx = vm.createContext({
    RIHTIM_SAVED: { language: lang }, window: { addEventListener() {} }, document: { addEventListener() {} },
    IC: {}, WHERE: { docker: "In Docker" }, esc: (s) => String(s ?? ""), ago: () => "", bytes: () => "", pct: () => "",
    dk: { containers, stats: {}, busy: {} }, state: { stats: {}, tasks: [], facts: { realm: {}, drift: {} }, profiles: [], workspace: {} },
    displayWhere: (s) => s.where, busy: () => false, startsUnderWay: () => [], stopBlocked: () => false, driftBadge: () => "",
    imageFacts: () => "", domainLink: () => "", portLinks: () => "", explorerButton: () => "", panelOf: () => undefined,
  });
  for (const f of ["i18n-tr.js", "i18n.js"]) vm.runInContext(read(f), ctx);
  for (const f of ["isServer", "containerState", "restartBadge", "containerRow", "statusText"]) vm.runInContext(fnOf(read("docker.js"), f), ctx);
  for (const f of ["statsOf", "dockerContainerOf", "serviceHeader"]) vm.runInContext(fnOf(read("app.js"), f), ctx);
  return ctx;
}

const container = (over) => ({ id: ID, name: "shop-api-1", service: "api", image: "api:1", state: "running", status: "Up 5 minutes", ...over });
const service = (over) => ({ name: "api", label: "api", where: "docker", enabled: true, imageName: "api:1", image: {}, container: { id: ID.slice(0, 12), state: "running", status: "Up 5 minutes" }, ...over });
const badge = (html) => (/<span class="tag warnt restarts"[^>]*>([^<]*)<\/span>/.exec(html) || [])[1];

test("the container list shows the count, running again or down for good", () => {
  const { containerRow } = screen();
  assert.equal(badge(containerRow(container({ restartCount: 1 }))), "↻ 1");
  assert.equal(badge(containerRow(container({ restartCount: 12, state: "exited", status: "Exited (1) 2 minutes ago" }))), "↻ 12");
});

test("a container that was never restarted has no badge", () => {
  const { containerRow } = screen();
  assert.equal(badge(containerRow(container({}))), undefined); // the backend leaves a 0 out
  assert.equal(badge(containerRow(container({ restartCount: 0 }))), undefined);
});

test("a stopped container shows no CPU and memory of before", () => {
  const ctx = screen({ containers: [container()] });
  Object.assign(ctx, { pct: (n) => `cpu${n}`, bytes: (n) => `mem${n}` });
  ctx.dk.stats[ID] = { cpu: 7, memory: 9 };
  ctx.state.stats.api = { cpu: "7%", memory: "9MiB / 1GiB" };
  assert.match(ctx.containerRow(container()), /cpu7[^]*mem9/);
  assert.doesNotMatch(ctx.containerRow(container({ state: "exited", status: "Exited (0) 1 minute ago" })), /cpu7|mem9/);
  assert.equal(ctx.statsOf(service()).cpu, "7%");
  assert.equal(ctx.statsOf(service({ container: { id: ID, state: "exited" } })), undefined);
  assert.equal(ctx.statsOf(service({ container: null })), undefined);
});

test("a server that ended with 0 is stopped, a job completed", () => {
  const ctx = screen(), ended = (over) => container({ state: "exited", status: "Exited (0) 1 minute ago", ...over });
  assert.equal(ctx.containerState(ended()).label, "Completed");
  assert.equal(ctx.containerState(ended({ serves: true })).label, "Stopped");
  // The workspace knows its own services better than Docker does.
  ctx.state.services = [service({ where: "done" })];
  assert.equal(ctx.containerState(ended({ serves: true })).label, "Completed");
  ctx.state.services = [service({ where: "stopped" })];
  assert.equal(ctx.containerState(ended()).label, "Stopped");
});

test("the service's page shows its own container's count", () => {
  const other = container({ id: "f".repeat(32), restartCount: 9 });
  const { serviceHeader } = screen({ containers: [other, container({ restartCount: 2 })] });
  assert.equal(badge(serviceHeader(service())), "↻ 2");
});

test("the service's page has no badge without a restart, a container or the collector's first pass", () => {
  const restarted = container({ restartCount: 2 });
  assert.equal(badge(screen({ containers: [container({})] }).serviceHeader(service())), undefined);
  assert.equal(badge(screen({ containers: null }).serviceHeader(service())), undefined);
  assert.equal(badge(screen({ containers: [restarted] }).serviceHeader(service({ container: null }))), undefined);
  assert.equal(badge(screen({ containers: [restarted] }).serviceHeader(service({ container: { id: "", state: "running", status: "" } }))), undefined);
});

test("the tooltip says what is counted, in the interface's language", () => {
  assert.match(screen().restartBadge({ restartCount: 3 }), /title="Docker restarted it 3× after it stopped on its own\./);
  assert.match(screen({ lang: "tr" }).restartBadge({ restartCount: 3 }), /title="Kendiliğinden durduktan sonra Docker 3× yeniden başlattı\./);
});
