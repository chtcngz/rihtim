// Run with node --test cmd/rihtim-desktop/tests/spring.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/spring.js"), "utf8");
function page(app = {}) {
  const calls = [];
  const context = vm.createContext({
    __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
    esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    state: { workspace: { root: "/w" }, view: "service", selected: "shop", tab: "logs" },
    document: { addEventListener() {} }, $: () => null, busy: () => false, loadingNote: (x) => `loading ${x || ""}`,
    refreshService: () => calls.push("refresh"), renderTab() {}, setTimeout: () => 0, clearTimeout() {},
    api: () => new Proxy({}, { get: (_, fn) => async (...args) => { calls.push([fn, ...args].join(" ")); return app[fn] ? app[fn](...args) : null; } }),
  });
  vm.runInContext(src + "\nObject.assign(this, { SP, springTab, spOf, spNames, spShown, spHTML, spPopHTML, spLook });", context);
  return { ...context, calls };
}
const settle = () => new Promise((r) => setImmediate(r));
const logger = (name, level = "INFO", configured = "") => ({ name, level, configured });
const service = (id = "c1") => ({ name: "shop", where: "docker", container: { id, state: "running" } });
const LOGGERS = ["ROOT", "com.example", "com.example.Shop", "com.example.OrderListener", "org.apache.kafka", "org.apache.kafka.clients.consumer.internals.ConsumerCoordinator",
  "org.apache.kafka.clients.consumer.internals.ConsumerRebalanceListenerInvoker", "org.apache.catalina.core.ContainerBase.[Tomcat].[localhost].[/]", "org.springframework", "org.hibernate.SQL",
  "org.apache.catalina.util.LifecycleBase"].map((n) => logger(n));
const app = (view, more) => ({ app: { spring: true, version: "3.5.8", main: "com.example.Shop", where: "container" }, view, error: "", query: "", ...more });
const ready = (more) => ({ state: "ready", where: "container", loggers: LOGGERS, topics: [{ id: "sql", tool: "p6spy", on: false }], changes: [], ...more });

test("only a Spring service has the tab, and it is asked once until its container changes", async () => {
  const p = page({ SpringApp: async () => ({ spring: true, version: "3.5.8" }) });
  assert.equal(p.springTab({ name: "gateway", generated: true }), false);
  assert.equal(p.springTab(service()), false);
  await settle();
  assert.equal(p.springTab(service()), true);
  assert.deepEqual(p.calls, ["SpringApp /w shop", "refresh"]);
  // Made again: asked again, the tab stays meanwhile.
  assert.equal(p.springTab(service("c2")), true);
  assert.equal(p.calls.filter((c) => c.startsWith("SpringApp")).length, 2);
  p.state.workspace.root = "/other";
  assert.equal(p.springTab(service("c2")), false);
});

test("an answer about a container made again meanwhile is not taken", async () => {
  let n = 0, p;
  p = page({ SpringApp: async () => ({ spring: true }), SpringLook: async () => { if (++n === 1) p.spOf("shop").key = "new"; return { spring: true, state: n === 1 ? "closed" : "ready", where: "container" }; } });
  await p.spLook("shop");
  assert.equal(n, 2);
  assert.equal(p.spOf("shop").view.state, "ready");
});

test("a log line's shortened name finds its logger", () => {
  const { spNames } = page();
  const cases = {
    "org.hibernate.SQL": ["org.hibernate.SQL"],
    "o.a.k.c.c.internals.ConsumerCoordinator": ["org.apache.kafka.clients.consumer.internals.ConsumerCoordinator"],
    // Cut off at its start too, to fit in 40 characters.
    "k.c.c.i.ConsumerRebalanceListenerInvoker": ["org.apache.kafka.clients.consumer.internals.ConsumerRebalanceListenerInvoker"],
    "o.a.c.c.C.[Tomcat].[localhost].[/]": ["org.apache.catalina.core.ContainerBase.[Tomcat].[localhost].[/]"],
    OrderListener: ["com.example.OrderListener"],
    "c.x.OrderListener": [],
    "o.OrderListener": [],
  };
  for (const [text, want] of Object.entries(cases)) assert.deepEqual([...spNames(text, LOGGERS)], want, text);
});

test("without a search the developer's code comes first, Spring Boot's own settings are left out", () => {
  const { spShown } = page();
  const list = [...LOGGERS.slice(0, -1), logger("org.apache.catalina.util.LifecycleBase", "ERROR", "ERROR"), logger("org.acme", "WARN", "WARN")];
  assert.deepEqual([...spShown(list, "com.example", "")].map((l) => l.name), ["ROOT", "com.example", "com.example.Shop", "com.example.OrderListener", "org.apache.kafka", "org.springframework", "org.acme"]);
  assert.deepEqual([...spShown(list, "com.example", "lifecycle")].map((l) => l.name), ["org.apache.catalina.util.LifecycleBase"]);
});

test("the levels, the switches and what was changed", () => {
  const { spHTML } = page();
  const html = spHTML(service(), app(ready({
    topics: [{ id: "sql", tool: "p6spy", on: true }], loggers: [logger("ROOT"), logger("com.example", "DEBUG", "DEBUG")],
    changes: [{ name: "com.example", level: "DEBUG", was: "", from: "INFO", topic: "" }, { name: "p6spy", level: "INFO", was: "OFF", topic: "sql" }, { name: "x", level: "DEBUG", was: "", topic: "sql" }],
  })));
  assert.match(html, /aria-checked="true" data-sp-topic="sql" data-on=""/);
  assert.match(html, /DEBUG, it was INFO/);
  assert.match(html, /data-sp-level="DEBUG" data-sp-name="com.example" aria-pressed="true" class="on set"/);
  assert.equal(html.match(/class="sp-changed"/g).length, 2, "a switch is one change, however many loggers it turns");
  assert.doesNotMatch(html, /data-sp="shut"/);
  const many = Array.from({ length: 400 }, (_, i) => logger(`com.example.C${i}`));
  assert.match(spHTML(service(), app(ready({ loggers: many }))), /250 more/);
  assert.match(spHTML(service(), app(ready({ loggers: [logger('<b>"')] }), { query: "b" })), /&lt;b&gt;&quot;/);
});

test("each state says what to do about it", () => {
  const { spHTML } = page(), html = (state, more, where = "container") => spHTML(service(), { ...app({ state, where, values: { K: "v,w" }, ...more }), app: { spring: true, where } });
  assert.match(html("closed"), /data-sp="open"/);
  assert.match(html("closed", { opened: true }), /management\.endpoint\.loggers/);
  assert.match(html("closed", {}, "ide"), /data-sp-copy="K=v,w"/);
  assert.doesNotMatch(html("closed", {}, "ide"), /data-sp="open"/);
  assert.match(html("login"), /type="password"/);
  assert.match(html("missing"), /spring-boot-starter-actuator/);
  assert.doesNotMatch(html("missing"), /data-sp="add"/);
  assert.match(html("missing", { canAdd: true }), /data-sp="add"[\s\S]*spring-boot-starter-actuator/);
  assert.match(html("missing", { added: true }), /does not answer[\s\S]*data-sp="take"/);
  assert.match(html("", { added: true }, ""), /not running[\s\S]*data-sp="take"/);
  assert.match(html("ready", { loggers: LOGGERS, topics: [], changes: [], added: true, opened: true }), /data-sp="take"/);
  assert.match(html("starting"), /^loading Waiting/);
  assert.match(html("", {}, ""), /not running/);
  assert.match(spHTML(service(), app(null, { error: "no <way>" })), /no &lt;way&gt;/);
});

test("the level of a class in the logs, or of its package", () => {
  const { spPopHTML } = page();
  const pop = (text, view, more) => spPopHTML({ text, pkg: false, choice: "", ...more }, app(view));
  assert.match(pop("c.e.OrderListener", ready()), /data-sp-level="DEBUG" data-sp-name="com.example.OrderListener"/);
  assert.match(pop("c.e.OrderListener", ready(), { pkg: true }), /data-sp-level="DEBUG" data-sp-name="com.example"/);
  assert.match(pop("c.e.OrderListener", ready({ changes: [{ name: "com.example.OrderListener", from: "WARN" }] })), /It was WARN\..*data-sp-undo="com.example.OrderListener"/);
  assert.match(pop("x.y.Z", ready()), /does not list this name/);
  assert.match(pop("x.y.Z", { state: "closed" }), /data-sp="tab"/);
  const two = pop("Shop", ready({ loggers: [logger("a.Shop"), logger("b.Shop")] }), { choice: "b.Shop" });
  assert.match(two, /<select/);
  assert.match(two, /data-sp-name="b.Shop"/);
});
