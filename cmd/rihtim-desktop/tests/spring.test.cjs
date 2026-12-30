// Run with node --test cmd/rihtim-desktop/tests/spring.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/spring.js"), "utf8");
function page(app = {}, LANG = "en") {
  const calls = [];
  const context = vm.createContext({
    __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
    esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    state: { workspace: { root: "/w" }, view: "service", selected: "shop", tab: "logs" },
    LANG, bytes: (n) => `${(n / 1e6).toFixed(1)} MB`, setTimeout: (fn, ms) => { calls.push(`timer ${ms}`); return 1; },
    document: { addEventListener() {} }, $: () => null, busy: () => false, loadingNote: (x) => `loading ${x || ""}`,
    refreshService: () => calls.push("refresh"), renderTab() {}, clearTimeout() {}, toast() {},
    api: () => new Proxy({}, { get: (_, fn) => async (...args) => { calls.push([fn, ...args].join(" ")); return app[fn] ? app[fn](...args) : null; } }),
  });
  vm.runInContext(src + "\nObject.assign(this, { SP, springTab, spOf, spNames, spShown, spHTML, spPopHTML, spLook, spTick, spOverview, spTime, spWhen, spJob, spEvery, spSettings, spPool, spFrame, spDump });", context);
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
  const { SP, spHTML } = page();
  SP.pane = "levels";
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
  const { SP, spHTML } = page(), html = (state, more, where = "container") => spHTML(service(), { ...app({ state, where, values: { K: "v,w" }, ...more }), app: { spring: true, where } });
  SP.pane = "levels";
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

const overview = (more) => ({ health: "UP", slow: false, metrics: true, checks: [], java: "21.0.5+11-LTS", started: 12.34, heap: 38e6, heapMax: 4e9, connections: 0, pool: 10, waiting: 0,
  threads: 29, blocked: 0, requests: [], more: 0, jobs: [], ...more });

test("the overview: health, memory, connections, requests and jobs", () => {
  const { spHTML } = page(), html = (o, more, view) => spHTML(service(), app(ready(view), { over: overview(o), ...more }));
  const all = html({ checks: [{ name: "db", status: "UP" }, { name: "ping", status: "UP" }],
    requests: [{ method: "GET", uri: "/a/<b>", count: 60, mean: 0.0142, max: 0.318, errors: 1 }, { method: "GET", uri: "/old", count: 1, mean: 0.0002, max: 0, errors: 0 }],
    jobs: [{ name: "com.example.Live$Jobs.stockCheck", cron: "", every: 60000, last: "2026-12-26T10:00:00Z", status: "ERROR", error: "no \"stock\"", next: null }, { name: "a.B.nightly", cron: "0 0 3 * * *", last: null }] });
  assert.match(all, /Spring Boot 3\.5\.8 · Java 21 · started in 12 s/);
  assert.match(all, /Healthy[\s\S]*database: no problem/);
  assert.match(all, /38\.0 MB <small>\/ 4000\.0 MB/);
  assert.match(all, /GET \/a\/&lt;b&gt;<\/span><span>60<\/span><span>14 ms<\/span><span>318 ms<\/span><span class="warn">1</);
  assert.match(all, /under 1 ms<\/span><span>–</);
  assert.match(all, /Jobs\.stockCheck<\/span>.*every 60 s.*class="bad" title="no &quot;stock&quot;">.*failed/);
  assert.match(all, /every day<\/span>.*not run yet/);
  assert.match(html({ health: "DOWN", checks: [{ name: "db", status: "DOWN", error: "refused <x>" }] }), /Not healthy[\s\S]*database: a problem[\s\S]*refused &lt;x&gt;/);
  assert.match(html({ health: "", slow: true }), /No answer/);
  assert.match(html({ heap: 3.9e9, waiting: 2, blocked: 3 }), /sp-meter high[\s\S]*2 waiting for one[\s\S]*3 waiting for a lock/);
  // What the service does not tell is left out.
  const little = html({ metrics: false, java: "", started: null, heap: null, heapMax: null, connections: null, pool: null, threads: null, blocked: null });
  assert.doesNotMatch(little, /Memory|Database connections|<span>Threads|<h3>|null|NaN/);
  assert.match(little, /data-sp="open"/);
  assert.match(html({ metrics: false }, { app: { spring: true, where: "ide" } }), /exposure\.include/);
  assert.doesNotMatch(html({ metrics: false }, {}, { opened: true }), /data-sp="open"/);
  assert.match(spHTML(service(), app(ready(), { over: null, overError: "gone <x>" })), /gone &lt;x&gt;/);
});

test("times and jobs are written shortly", () => {
  const { spTime, spWhen, spJob } = page({}, "tr"), now = new Date(2026, 11, 26, 18, 0);
  assert.equal(spTime(3.25), "3,3 s");
  assert.equal(spTime(600), "10 min");
  assert.equal(spWhen(new Date(2026, 11, 26, 18, 1, 5), now), "18:01:05");
  assert.equal(spWhen(new Date(2026, 11, 26, 9, 5), now), "09:05");
  assert.equal(spWhen(new Date(2026, 11, 27, 2, 59, 59, 999), now), "tomorrow 03:00");
  assert.equal(spWhen(new Date(2026, 11, 31, 3, 0), now), "31 Ara 03:00");
  assert.equal(spJob("com.example.Jobs.nightly"), "Jobs.nightly");
  assert.equal(spJob("com.example.Jobs$$Lambda/0x01@5f"), "com.example.Jobs$$Lambda/0x01@5f");
});

test("the overview is read only while it is looked at, and a lost service is looked for once", async () => {
  let fail = false;
  const p = page({ SpringLook: async () => ({ spring: true, ...ready() }), SpringOverview: async () => { if (fail) throw "refused"; return overview(); } });
  const reads = () => p.calls.filter((c) => c.startsWith("SpringOverview")).length;
  Object.assign(p.spOf("shop"), app(ready()));
  p.spTick("shop");
  assert.equal(reads(), 0, "another tab is open");
  p.state.tab = "spring";
  p.SP.pane = "levels";
  p.spTick("shop");
  assert.equal(reads(), 0, "the levels are open");
  p.SP.pane = "overview";
  p.spTick("shop");
  await settle();
  assert.equal(reads(), 1);
  assert.equal(p.calls.at(-1), "timer 5000");
  fail = true;
  await p.spOverview("shop");
  await settle();
  assert.equal(p.calls.filter((c) => c.startsWith("SpringLook")).length, 1);
  await p.spOverview("shop");
  assert.equal(p.calls.filter((c) => c.startsWith("SpringLook")).length, 1);
  assert.equal(p.spOf("shop").overError, "refused");
  fail = false;
  await p.spOverview("shop");
  assert.equal(p.spOf("shop").overError, "");
});

const setting = (key, value, more) => ({ key, value, masked: false, secret: false, from: "file", name: "application.yml", own: true, live: false, fixed: false, ...more });
const settings = (more) => ({ open: true, shown: true, cloud: false, live: false, canSave: true, canAllow: true, saved: [], changes: [], list: [
  setting("shop.timeout", "3000", { live: true }), setting("spring.datasource.password", "", { secret: true }), setting("PATH", "/bin", { own: false, fixed: true, from: "env", name: "PATH" })], ...more });

test("the settings: values, secrets, and what may be done with them", () => {
  const { SP, spHTML } = page();
  SP.pane = "settings";
  const html = (o, more) => spHTML(service(), app(ready(), { set: settings(o), revealed: {}, ...more }));
  const all = html();
  assert.match(all, /data-sp-edit="shop.timeout"[^>]*>3000</);
  assert.match(all, /••••••••<\/button> <button class="link" data-sp-reveal="spring.datasource.password"/);
  assert.doesNotMatch(all, /PATH|data-sp-allow="live"|With a restart/);
  assert.match(html({}, { revealed: { "spring.datasource.password": "p<w" } }), /p&lt;w/);
  assert.match(html({}, { setAll: true }), /PATH/);
  assert.doesNotMatch(html({}, { setAll: true }), /data-sp-edit="PATH"/);
  // Opened only where nobody else is led to its port, and only by asking.
  assert.match(html({ shown: false }), /data-sp-allow="values"[\s\S]*passwords included/);
  assert.doesNotMatch(html({ shown: false, canAllow: false }), /data-sp-allow/);
  assert.match(html({ cloud: true }), /data-sp-allow="live" data-on="1"/);
  assert.match(html({ live: true, cloud: true }), /At once[\s\S]*With a restart[\s\S]*data-sp-allow="live" data-on=""/);
  assert.match(html({ open: false }), /data-sp="open"/);
  // A name that is not there may be given a value.
  assert.match(html({}, { setQuery: "spring.jpa.show-sql" }), /data-sp-edit="spring.jpa.show-sql"/);
  assert.match(html({}, { setQuery: "nothing" }), /No setting with this name/);
  assert.doesNotMatch(html({ canSave: false }), /data-sp-edit/);
  const edit = { edit: { key: "shop.timeout", value: '5"' } };
  assert.match(html({}, edit), /value="5&quot;"[\s\S]*name="save"/);
  assert.doesNotMatch(html({}, edit), /name="now"/);
  assert.match(html({ live: true }, edit), /name="now"/);
  const changed = html({ live: true, saved: [{ key: "a.b", value: "1", secret: false }, { key: "a.token", value: "", secret: true }],
    changes: [{ key: "shop.timeout", value: "5", was: "3", undo: true }, { key: "shop.new", value: "x", undo: false }, { key: "shop.pwd", secret: true, undo: true }] });
  assert.match(changed, /5, it was 3/);
  assert.equal(changed.match(/data-sp-back=/g).length, 2);
  assert.equal(changed.match(/data-sp-keep=/g).length, 2, "a secret is not written into the page");
  assert.match(changed, /data-sp-drop="a.b"/);
});

test("the settings: what came from a config server, also where another value counts", () => {
  const { SP, spHTML } = page();
  SP.pane = "settings";
  const config = { uses: true, at: ["http://config:8888"], given: 3, lost: 1 };
  const list = [setting("shop.local", "yes"), setting("shop.max", "5", { from: "config", name: "orders.yml", given: { value: "5", name: "orders.yml" } }),
    setting("shop.region", "izmir", { from: "env", name: "SHOP_REGION", given: { value: "t<r", name: "application.yml" } }),
    setting("shop.pwd", "", { secret: true, from: "env", name: "SHOP_PWD", given: { value: "", secret: true, name: "orders.yml" } })];
  const html = (o, more) => spHTML(service(), app(ready(), { set: settings({ config, list, server: "config", ...o }), revealed: {}, ...more }));
  const all = html();
  assert.match(all, /http:\/\/config:8888[\s\S]*data-select="config"[\s\S]*3 settings came from it · 1 of them overridden/);
  assert.match(all, /orders\.yml \(config server\)</);
  assert.match(all, /izmir[\s\S]*the config server \(application\.yml\) gave <span class="mono">t&lt;r</);
  assert.match(all, /\(orders\.yml\) gave <span class="mono">••••••••</);
  assert.match(all, /shop\.local/);
  assert.doesNotMatch(html({}, { setAll: "config" }), /shop\.local/);
  // Made again without it: its list is not left empty.
  const none = html({ config: { uses: false, at: [], given: 0, lost: 0 }, list: list.slice(0, 1) }, { setAll: "config" });
  assert.match(none, /shop\.local/);
  assert.doesNotMatch(none, /onfig server/);
  assert.match(html({ config: { uses: true, at: [], given: 0, lost: 0 } }), /nothing came from it/);
  // What outranks the variables cannot be saved over, only changed while it runs.
  const above = [setting("shop.max", "5", { from: "config", above: true, live: true })];
  assert.doesNotMatch(html({ list: above }), /data-sp-edit/);
  const edit = html({ list: above, live: true }, { edit: { key: "shop.max", value: "6" } });
  assert.match(edit, /name="now"/);
  assert.doesNotMatch(edit, /name="save"/);
});

test("a config server is named as one", () => {
  const { spHTML } = page();
  assert.match(spHTML(service(), app(ready({ serves: true }))), /sp-meta">Config server · Spring Boot/);
  assert.doesNotMatch(spHTML(service(), app(ready())), /Config server/);
  // Its libraries tell it where its Actuator is not open.
  assert.match(spHTML(service(), app({ state: "closed", where: "container", serves: true })), /sp-meta">Config server · Spring Boot/);
});

test("a changed log level can be kept, in Docker", () => {
  const { SP, spHTML } = page();
  SP.pane = "levels";
  const view = ready({ topics: [{ id: "sql", on: true }], changes: [{ name: "ROOT", level: "DEBUG", from: "INFO", topic: "" }, { name: "a", level: "DEBUG", topic: "sql" }, { name: "b", level: "TRACE", topic: "sql" }] });
  const html = spHTML(service(), app(view));
  assert.ok(html.includes('data-sp-keep="{&quot;logging.level.root&quot;:&quot;DEBUG&quot;}"'));
  assert.ok(html.includes('data-sp-keep="{&quot;logging.level.a&quot;:&quot;DEBUG&quot;,&quot;logging.level.b&quot;:&quot;TRACE&quot;}"'));
  assert.doesNotMatch(spHTML(service(), app(view, { app: { spring: true, where: "ide" } })), /data-sp-keep/);
});

test("a refused change keeps the settings as they were", async () => {
  const p = page({ SpringSetting: async () => { throw "refused"; }, SpringSettings: async () => settings() });
  Object.assign(p.spOf("shop"), app(ready()));
  assert.equal(await p.spSettings("shop"), true);
  assert.equal(await p.spSettings("shop", "SpringSetting", "shop.timeout", "x", false), false);
  assert.equal(p.spOf("shop").set.list.length, 3);
  assert.equal(p.calls.at(-1), "SpringSetting /w shop shop.timeout x false");
});

test("the threads: deadlocks and the developer's code first, pools together", () => {
  const { SP, spHTML, spPool, spFrame, spDump } = page();
  SP.pane = "threads";
  const thread = (id, name, state, stack = [], owner = "") => ({ id, name, state, stack, owner, lock: "L" });
  const list = [thread(1, "http-nio-8080-exec-1", "waiting", ["jdk.internal.misc.Unsafe.park(Native Method)", "org.x.Pool.take(P.java:1)"]),
    thread(2, "http-nio-8080-exec-2", "sleeping", ["java.lang.Thread.sleep0(Native Method)", "com.example.Shop$$SpringCGLIB$$0.x(<generated>)", "com.example.Shop.slow(Shop.java:12)"]),
    thread(3, "poll", "network"), thread(4, "t-1", "blocked", ["com.example.Shop.a(Shop.java:3)"], "report<")];
  const html = (more, view) => spHTML(service(), app(ready(view), { threads: { open: true, list, dead: [] }, ...more }));
  const all = html();
  assert.match(all, /4 threads/);
  assert.match(all, /1 waits for a lock · 1 sleeping · 1 waits for the network · 1 idle/);
  assert.ok(all.indexOf("report&lt; holds the lock") < all.indexOf("http-nio-8080-exec <small>× 2") && all.indexOf("× 2") < all.indexOf(">poll<"));
  assert.doesNotMatch(all, /Deadlock|Shop\.slow/);
  const open = html({ openPools: { "http-nio-8080-exec": true }, openThreads: { 2: true } });
  assert.match(open, /title="Shop\.slow\(Shop\.java:12\)"/);
  assert.match(open, /<b>com\.example\.Shop\.slow/);
  assert.match(open, /Pool\.take/);
  assert.match(html({ threads: { open: true, list, dead: [["a", "b<"]] } }), /Deadlock<\/b> a → b&lt; → a/);
  assert.match(html({ threads: { open: false, list: [], dead: [] } }), /data-sp="open"/);
  assert.doesNotMatch(html({ threads: { open: false, list: [], dead: [] } }, { opened: true }), /data-sp="open"/);
  assert.equal(spPool("org.springframework.kafka.KafkaListenerEndpointContainer#0-0-C-1"), "org.springframework.kafka.KafkaListenerEndpointContainer#0");
  assert.equal(spPool("42"), "42");
  assert.equal(spFrame("com.example.Live$Jobs.run(Live.java:3)"), "Live$Jobs.run(Live.java:3)");
  assert.match(spDump(list), /"t-1" #4 blocked \(L <- "report<"\)\n    at com\.example\.Shop\.a/);
});

test("a package's level is shown on what is under it, as one change", () => {
  const { SP, spHTML } = page();
  SP.pane = "levels";
  const change = (name, more) => ({ name, level: "DEBUG", from: "INFO", was: "", topic: "", under: "", ...more });
  const html = spHTML(service(), app(ready({
    loggers: [logger("ROOT"), logger("com.example", "DEBUG", "DEBUG"), logger("com.example.Shop", "DEBUG"), logger("com.example.pay", "DEBUG", "DEBUG"), logger("com.example.own", "WARN", "WARN")],
    changes: [change("com.example"), change("com.example.pay", { under: "com.example", from: "ERROR" })] })));
  assert.equal(html.match(/class="sp-changed"/g).length, 1);
  assert.match(html, /title="com\.example\.pay: ERROR">with 1 under it/);
  assert.ok(html.includes("{&quot;logging.level.com.example&quot;:&quot;DEBUG&quot;,&quot;logging.level.com.example.pay&quot;:&quot;DEBUG&quot;}"), "kept together");
  for (const n of ["com.example", "com.example.Shop", "com.example.pay"]) assert.ok(html.includes(`data-sp-level="DEBUG" data-sp-name="${n}" aria-pressed="true" class="on set"`), n);
  assert.ok(html.includes('data-sp-level="WARN" data-sp-name="com.example.own" aria-pressed="true" class="on"'));
});
