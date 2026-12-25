// Run with node --test cmd/rihtim-desktop/tests/panels.test.cjs
// Panels left open (panels.js): the page each belongs to, what a click brings to the front, and where the
// open ones are listed.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");

const service = (name, id, over) => ({ name, label: name, where: "docker", enabled: true, container: { id, state: "running" }, ...over });
const SERVICES = () => [service("postgres", "aaaa1111"), service("redis", "bbbb2222"), service("kafka", "cccc3333"), service("traefik", "dddd4444", { gateway: true, generated: true })];

function screen({ root = "/ws", services = SERVICES(), containers = [] } = {}) {
  const listeners = {}, closed = [];
  const add = (name, cb) => (listeners[name] = listeners[name] || []).push(cb);
  const app = new Proxy({}, { get: (_, name) => async (id) => { if (name === "CloseExplorer") closed.push(id); } });
  const ctx = vm.createContext({
    window: { addEventListener: add, go: { main: { App: app } }, runtime: { EventsOn() {} }, getSelection: () => "" },
    document: { addEventListener: add, removeEventListener() {}, querySelector: () => null, querySelectorAll: () => [], getElementById: () => null, documentElement: { dataset: {} }, body: {} },
    localStorage: { getItem: () => null, setItem() {} }, CSS: { escape: (s) => s },
    navigator: { platform: "Linux", userAgent: "" }, setTimeout, clearTimeout, setInterval() {}, clearInterval() {}, requestAnimationFrame() {}, ResizeObserver: class {}, console,
  });
  for (const f of ["i18n-tr.js", "i18n.js", "keymap.js", "app.js", "docker.js", "dkmake.js", "nats.js", "terminal.js", "explorer.js", "panels.js", "engine.js", "goto.js"]) vm.runInContext(read(f), ctx, { filename: f });
  ctx.given = { services, containers, workspace: { root } };
  vm.runInContext(`Object.assign(state, { workspace: given.workspace, services: given.services, view: "service", selected: "redis" }); dk.containers = given.containers;
    // Painted in the real app; here only what is shown and where is looked at.
    canLeave = async () => true; resetService = () => {}; render = () => enEnter(); renderSidebar = refreshService = enPaintPage = paintPanels = () => {};`, ctx);
  const run = (code) => vm.runInContext(code, ctx);
  const open = (id, type, targetId) => { ctx.s = { id, type, tool: type === "kafka" ? "Rıhtım Kafka" : "datacc", target: type + "-1", targetId, phase: "ready" }; run("XP.sessions[s.id] = s; XP.order.push(s.id);"); return run(`panelGo(${JSON.stringify(id)})`); };
  const click = (dataset) => { // on an element that carries dataset, outside the panel's own row
    const ev = { target: { closest: (q) => (q.startsWith("[data-panels]") ? { dataset } : null) }, preventDefault() {}, stopPropagation() { ev.stopped = true; } };
    const done = listeners.click.map((cb) => (ev.stopped ? undefined : cb(ev)));
    return Promise.all(done);
  };
  const press = (key, over) => listeners.keydown.forEach((cb) => cb({ key, target: {}, preventDefault() {}, ...over }));
  const seen = () => [run("state.view"), run("state.selected"), run("(panelShown() || {}).id")];
  return { ctx, run, open, click, press, seen, closed, select: (name) => run(`state.view = "service"; state.selected = ${JSON.stringify(name)}; render()`) };
}

test("a panel opens as a tab of its service's page, and waits behind another service", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111ffff");
  assert.deepEqual(s.seen(), ["service", "postgres", "p"]);
  s.select("redis");
  assert.deepEqual(s.seen(), ["service", "redis", undefined], "the clicked service is seen");
  assert.equal(s.run("panelList().length"), 1, "and the panel stays open");
  assert.deepEqual(s.closed, []);
  s.select("postgres");
  assert.deepEqual(s.seen(), ["service", "postgres", "p"], "back where it was left");
});

test("a tab of the page itself puts the panel behind, and its own tab brings it back", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111");
  s.run("panelLeave()");
  assert.deepEqual(s.seen(), ["service", "postgres", undefined]);
  s.select("redis");
  s.select("postgres");
  assert.deepEqual(s.seen(), ["service", "postgres", undefined], "the page is left on its own tab");
  assert.match(s.run("panelTabs()"), /class="tab pn-tab tool-datacc  "/);
  await s.click({ panelGo: "p" });
  assert.deepEqual(s.seen(), ["service", "postgres", "p"]);
  assert.match(s.run("panelTabs()"), /class="tab pn-tab tool-datacc active "/);
  assert.doesNotMatch(s.run('state.tab = "logs"; tabButtons([["logs", "Logs"]])').split("pn-tab")[0], /tab active/, "one open tab at a time");
});

test("the sidebar marks the services with a panel, each in its tool's color", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111");
  await s.open("k", "kafka", "cccc3333");
  assert.match(s.run('panelMarks("service", "postgres")'), /class="pn tool-datacc  ".*data-panel-go="p"/);
  assert.match(s.run('panelMarks("service", "kafka")'), /class="pn tool-kafka on "/, "the one that is seen is filled");
  assert.equal(s.run('panelMarks("service", "redis")'), "");
  for (const [phase, cls] of [["starting", "wait"], ["login", "ask"], ["error", "fail"]]) {
    s.run(`XP.sessions.p.phase = "${phase}"`);
    assert.match(s.run('panelMarks("service", "postgres")'), new RegExp(`tool-datacc  ${cls}"`));
  }
});

test("the count lists every panel, also one of no service here", async () => {
  const s = screen();
  assert.equal(s.run("panelsButton(panelList())"), "", "nothing is open: no button");
  await s.open("p", "postgres", "aaaa1111");
  assert.match(s.run("panelsButton(panelList())"), /<b>1<\/b><span>panel open</);
  s.run('state.view = "tools"');
  await s.open("x", "kafka", "external-1");
  assert.deepEqual(s.seen(), ["panel", "postgres", "x"], "a Kafka reached by its address has a screen of its own");
  s.run("PN.menu = true");
  const html = s.run("panelsButton(panelList())");
  assert.match(html, /<b>2<\/b><span>panels open</);
  assert.match(html, /data-panel-go="p"[\s\S]*<b>postgres<\/b><small>datacc</);
  assert.match(html, /data-panel-go="x"[\s\S]*<b>kafka-1<\/b><small>Rıhtım Kafka</);
  assert.match(html, /data-panel-close-all/);
  s.press("Escape");
  assert.equal(s.run("PN.menu"), false);
  assert.equal(s.seen()[2], "x", "the first Escape closes the menu alone");
  s.press("Escape");
  assert.deepEqual(s.seen(), ["tools", "postgres", undefined], "and the next goes back to where it was opened");
});

test("closing: only by ×, one or all, and the page stays", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111");
  await s.open("k", "kafka", "cccc3333");
  await s.click({ panelClose: "k" });
  assert.deepEqual(s.closed, ["k"]);
  assert.deepEqual(s.seen(), ["service", "kafka", undefined]);
  await s.open("r", "redis", "bbbb2222");
  await s.click({ panelCloseAll: "" });
  assert.deepEqual(s.closed, ["k", "p", "r"]);
  assert.equal(s.run("panelList().length + Object.keys(PN.front).length"), 0);
});

test("a container made again keeps its panel's page", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111");
  s.run("state.services[0].container = null");
  assert.deepEqual(s.seen(), ["service", "postgres", "p"]);
  s.run('state.services[0].container = { id: "eeee5555", state: "running" }');
  assert.deepEqual(s.seen(), ["service", "postgres", "p"]);
});

test("unsaved work on a service's page is asked about before a panel elsewhere is shown", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111");
  s.select("redis");
  s.run("canLeave = async () => false");
  await s.run('panelGo("p")');
  assert.deepEqual(s.seen(), ["service", "redis", undefined]);
});

test("Traefik Studio is on the gateway's page, NATS Studio on its server's once connected", async () => {
  const s = screen({ services: [...SERVICES(), service("nats", "ffff6666")] });
  s.run('PN.panes.traefik = { close() { delete PN.panes.traefik; panelForget("traefik"); } }');
  await s.run('panelGo("traefik")');
  assert.deepEqual(s.seen(), ["service", "traefik", "traefik"]);
  s.run('PN.panes.nats = { remove() {} }; state.view = "nats"; nsActive = { conn: null }');
  await s.run('panelGo("nats")');
  assert.deepEqual(s.seen(), ["panel", "traefik", "nats"], "its form belongs to no service");
  s.run('nsActive = { conn: { id: "1", address: "127.0.0.1:4222" }, target: "ffff6666" }');
  await s.run("natsMoved()");
  assert.deepEqual(s.seen(), ["service", "nats", "nats"]);
  s.select("redis");
  assert.equal(s.run("panelList().length"), 2, "connected, it goes on behind");
  s.select("nats");
  s.run("nsActive = { conn: null }");
  await s.run("natsMoved()");
  assert.deepEqual(s.seen(), ["panel", "nats", "nats"], "disconnected, its form is seen again");
  s.select("redis");
  assert.equal(s.run("panelList().length"), 1, "a form nobody looks at is no open panel");
  s.run('panelClose("traefik")');
  assert.equal(s.run("panelList().length"), 0);
});

test("A NATS service opens NATS Studio connected to it, and again after the tray", async () => {
  const s = screen({ services: [...SERVICES(), service("nats", "ffff6666"), service("bus", "eeee7777")] });
  s.run(`var rendered = []; openPane = (id, el) => (PN.panes[id] = el);
    document.createElement = () => ({ remove() {} });
    renderNATS = (el, reset, go) => { rendered.push(go || false); nsActive = { conn: null, busy: !!go, target: go && go.id || "", found: false }; natsMoved(); };`);
  const rendered = () => JSON.parse(s.run("JSON.stringify(rendered.splice(0))"));
  const button = s.run('explorerButton({ id: "ffff6666", state: "running", explorerType: "nats" }, "btn")');
  assert.match(button, /tool-nats" data-xp-open="ffff6666" data-xp-nats="1".*Open NATS Studio/);
  s.select("nats");
  await s.run('openTool("ffff6666", "nats")');
  assert.deepEqual(rendered(), [{ id: "ffff6666" }]);
  assert.deepEqual(s.seen(), ["service", "nats", "nats"], "on its page from the start");
  await s.run('openNATS("ffff6666")');
  assert.deepEqual(rendered(), [], "it is being connected to already");
  s.run('nsActive = { conn: null, busy: false, target: "ffff6666" }');
  assert.deepEqual(s.seen(), ["service", "nats", "nats"], "the form stays where it was opened");
  s.run('nsActive = { conn: { id: "1", address: "a" }, busy: true, target: "ffff6666", found: true }');
  await s.run("openNATS()");
  assert.deepEqual(rendered(), [], "connected, it is only shown");

  s.run("natsHide()");
  assert.deepEqual(rendered(), [false], "the tray keeps no connection");
  s.run("natsShow(); natsShow()");
  assert.deepEqual(rendered(), [{ id: "ffff6666" }], "connected again, once");
  s.run('nsActive = { conn: { id: "1", address: "a" }, target: "ffff6666", found: false }; natsHide(); natsShow()');
  assert.deepEqual(rendered(), [false], "a login that was typed is not kept");

  s.run('nsActive = { conn: { id: "1", address: "a" }, busy: true, target: "ffff6666", found: true }');
  await s.run('openNATS("eeee7777")');
  assert.deepEqual(rendered(), [{ id: "eeee7777" }], "another server takes its place");
});

test("Escape stays with a dialog, a panel that used it, and NATS Studio's forms", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111");
  s.press("Escape", { defaultPrevented: true });
  assert.equal(s.seen()[2], "p");
  s.run('document.querySelector = (q) => (q.includes("dialog:modal") ? {} : null)');
  s.press("Escape");
  assert.equal(s.seen()[2], "p");
  s.run("document.querySelector = () => null");
  s.press("Escape");
  assert.deepEqual(s.seen(), ["service", "postgres", undefined]);
  s.run('PN.panes.nats = {}; nsActive = { conn: { address: "a" } }');
  await s.run('panelGo("nats")');
  s.press("Escape");
  assert.equal(s.seen()[2], "nats");
});

test("without a workspace a panel is a tab of its container's page", async () => {
  const box = (name, id) => ({ id, name: "shop-" + name + "-1", service: name, project: "shop", state: "running", image: "", status: "Up", networks: [], ports: [], labels: {} });
  const s = screen({ root: "", services: [], containers: [box("db", "aaaa1111"), box("web", "bbbb2222")] });
  await s.open("p", "postgres", "aaaa1111");
  assert.deepEqual([s.run("state.view"), s.run("EN.sel.name"), s.seen()[2]], ["container", "shop-db-1", "p"]);
  assert.match(s.run("enRowHTML(dk.containers[0])"), /<\/span><span class="pn tool-datacc on /);
  assert.doesNotMatch(s.run("enRowHTML(dk.containers[1])"), /class="pn/);
  s.run('enOpen("bbbb2222")');
  assert.equal(s.seen()[2], undefined);
  s.run('dk.containers[0].id = "9999"; enOpen("9999")');
  assert.equal(s.seen()[2], "p", "made again under its name");
});

test("another workspace leaves nothing of the old one's panels", async () => {
  const s = screen();
  await s.open("p", "postgres", "aaaa1111");
  s.run('PN.panes.nats = { remove() { this.gone = true; } }; nsActive = { conn: { id: "n" } }; resetPanels()');
  assert.equal(s.run("Object.keys(PN.front).length + Object.keys(PN.places).length + Object.keys(PN.panes).length"), 0);
  assert.equal(s.run("nsActive"), null, "its NATS connection is closed");
});

test("the tools' colors are readable on their own tint, and none is a state's color", () => {
  const css = read("style.css");
  const rgb = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));
  const lum = (c) => c.map((v) => (v /= 255) <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4).reduce((a, v, i) => a + v * [0.2126, 0.7152, 0.0722][i], 0);
  for (const start of [":root {\n  color-scheme: dark", ':root[data-theme="light"] {\n  color-scheme: light']) {
    const at = css.indexOf(start), block = css.slice(at, css.indexOf("}", at));
    const color = (n) => rgb(block.match(new RegExp(`--${n}: (#[0-9a-f]{6})`))[1]);
    for (const tool of ["datacc", "kafka", "nats", "traefik"]) {
      const c = color("tool-" + tool), panel = color("panel");
      const tint = panel.map((v, i) => v + (c[i] - v) * 0.15), [low, high] = [lum(c), lum(tint)].sort((a, b) => a - b);
      assert.ok((high + 0.05) / (low + 0.05) >= 3, `${tool} on its tint`);
      for (const st of ["green", "amber", "red"]) assert.ok(Math.hypot(...color(st).map((v, i) => v - c[i])) > 40, `${tool} is not ${st}`);
    }
  }
});
