// Run with node --test cmd/rihtim-desktop/tests/springsql.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8");
const context = vm.createContext({
  __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]), LANG: "en",
  esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
  document: { addEventListener() {} }, state: { selected: "shop" }, busy: () => false, loadingNote: (x) => x, $: () => null,
  localStorage: { getItem: () => null, setItem() {} },
});
vm.runInContext(read("spring.js") + read("springsql.js") + "\nObject.assign(this, { SP, SQ_ON, SQ_SAFE, sqKey, sqFind, sqNow, sqSwitch, sqValues, springSQLPane, spHTML });", context);
const { SP, SQ_ON, SQ_SAFE, sqKey, sqFind, sqNow, sqSwitch, sqValues, springSQLPane, spHTML } = context;
const plain = (x) => JSON.parse(JSON.stringify(x));

const KEY = "acme.p6spy.excluded-class-prefixes";
const CLASSES = ["com.acme.App", "com.acme.db.Order", "com.acme.db.OrderLine", "com.acme.db.Stock", "com.acme.dbx.Other"];
const row = (key, value, more) => ({ key, value, masked: false, from: "file", ...more });
const make = (sql, more) => ({ key: "k", app: { spring: true, version: "3.5.8", where: "container" }, sqlUI: { open: {}, query: "", draft: null }, view: { state: "closed", where: "container", topics: [] },
  sql: { p6spy: "3.9.1", starter: true, cloud: false, classes: CLASSES, on: "", saved: {}, canSave: true, ...sql }, ...more });
const ready = (topics = []) => ({ state: "ready", where: "container", topics, loggers: [], changes: [] });

test("the project's setting is found by its name, not p6spy's own", () => {
  const list = ["decorator.datasource.p6spy.exclude-categories", "decorator.datasource.exclude-beans[0]", "spring.datasource.url", KEY + "[0]"].map((k) => row(k, "x"));
  assert.equal(sqKey(make({}, { set: { list } }), "/w"), KEY);
  assert.equal(sqKey(make({ saved: { [KEY]: "a" } }), "/w"), KEY);
  assert.equal(sqKey(make({}), "/w"), "");
});

test("whether p6spy is on: what is kept, else its logger, else not known", () => {
  const on = (sql, view) => sqNow(make(sql, view && { view }), "").on;
  assert.equal(on({ on: "true" }), true);
  assert.equal(on({ on: "false" }), false);
  assert.equal(on({}), null);
  assert.equal(on({}, ready()), false);
  assert.equal(on({}, ready([{ id: "sql", tool: "p6spy", on: true }])), true);
  assert.equal(on({}, ready([{ id: "sql", tool: "Hibernate", on: true }])), false);
});

test("the list in use: given live, else kept, else the project's own", () => {
  const list = [row(KEY + "[1]", "b"), row(KEY + "[0]", "a")];
  const off = (sql, set) => plain(sqNow(make(sql, { set }), KEY).off);
  assert.deepEqual(off({}, { list }), ["a", "b"]);
  assert.deepEqual(off({}, { list: [...list, row(KEY, "c, d")] }), ["c", "d"]);
  assert.deepEqual(off({ saved: { [KEY]: "x" } }, { list }), ["x"]);
  assert.deepEqual(off({ saved: { [KEY]: "x" } }, { list, changes: [{ key: KEY, value: "" }] }), []);
  const now = sqNow(make({}, { set: { list: [row(KEY + "[0]", "", { masked: true })] } }), KEY);
  assert.deepEqual([now.hidden, now.found, now.off.length], [1, true, 0]);
});

test("a class or a package is switched, and the rest stays as it was", () => {
  const s = (...args) => plain(sqSwitch(...args)).sort();
  assert.deepEqual(s([], CLASSES, ["com.acme.db.Stock"], false), ["com.acme.db.Stock"]);
  // The dot keeps com.acme.dbx out of it, and the package takes the place of its classes.
  assert.deepEqual(s(["com.acme.db.Stock"], CLASSES, CLASSES.slice(1, 4), false, "com.acme.db."), ["com.acme.db."]);
  assert.deepEqual(s(["com.acme.db."], CLASSES, ["com.acme.db.Stock"], true), ["com.acme.db.Order", "com.acme.db.OrderLine"]);
  // Order as a prefix takes OrderLine along, so OrderLine on needs Order on.
  assert.deepEqual(s(["com.acme.db.Order"], CLASSES, ["com.acme.db.OrderLine"], true), []);
  assert.deepEqual(s(["org.lib.X", "com.acme.db."], CLASSES, CLASSES.slice(1, 4), true), ["org.lib.X"]);
});

test("what is saved: only what changed, and back to the project's own", () => {
  const v = (a, draft) => { a.sqlUI.draft = draft; return plain(sqValues(a, KEY)); };
  assert.deepEqual(v(make({}), null), {});
  assert.deepEqual(v(make({}), { on: true }), { [SQ_ON]: "true" });
  assert.deepEqual(v(make({ on: "true", saved: { [SQ_ON]: "true" } }), { on: false }), { [SQ_ON]: null });
  assert.deepEqual(v(make({ on: "true" }), { on: false }), { [SQ_ON]: "false" });
  assert.deepEqual(v(make({ on: "true" }), { on: true, off: [] }), {});
  assert.deepEqual(v(make({ saved: { [KEY + "[0]"]: "a" } }), { off: ["b", "c"] }), { [KEY + "[0]"]: null, [KEY]: "b,c" });
});

test("with Spring Cloud the wrapped pool is kept out of its refresh, unless the project says itself", () => {
  const v = (a, on) => { a.sqlUI.draft = { on }; return plain(sqValues(a, KEY)); };
  const given = v(make({ cloud: true }), true);
  assert.match(given[SQ_SAFE], /HikariDataSource,.*DecoratedDataSource$/);
  assert.equal(SQ_SAFE in v(make({ cloud: true }, { set: { list: [row(SQ_SAFE + "[0]", "x")] } }), true), false);
  assert.deepEqual(v(make({ cloud: true, on: "true", saved: given }), false), { [SQ_ON]: null, [SQ_SAFE]: null });
});

test("the pane works without an Actuator, and is not there for a service in the IDE", () => {
  SP.pane = "sql";
  const a = make({}), html = spHTML({ name: "shop" }, a);
  assert.match(html, /data-sq="on"/);
  assert.match(html, /id="sq-key"/);
  a.app.where = a.view.where = "ide";
  a.view.values = {};
  assert.doesNotMatch(spHTML({ name: "shop" }, a), /data-sq|data-sp-pane="sql"/);
  SP.pane = "overview";
});

test("the pane: switches, a hint for a setting that is not there, apply now only for the list", () => {
  const a = make({}, { view: ready(), set: { open: true, live: true, list: [], changes: [] } });
  a.sqlUI.key = KEY;
  assert.match(springSQLPane(a), /does not have this setting now/);
  assert.doesNotMatch(springSQLPane(a), /data-sq="save"/);
  a.sqlUI.draft = { off: ["com.acme.db.Stock", "org.lib.X"] };
  let html = springSQLPane(a);
  assert.match(html, /data-sq="now"[\s\S]*data-sq="save"/);
  assert.match(html, /aria-checked="mixed"[^>]*data-sq-pkg="com\.acme\.db"/);
  assert.match(html, /data-sq-drop="org\.lib\.X"/);
  a.sqlUI.draft.on = true;
  assert.doesNotMatch(springSQLPane(a), /data-sq="now"/);
  a.sqlUI.query = "stock";
  html = springSQLPane(a);
  assert.match(html, /data-sq-class="com\.acme\.db\.Stock"/);
  assert.doesNotMatch(html, /data-sq-class="com\.acme\.App"/);
  assert.match(springSQLPane(make({ p6spy: "", jdbc: true })), /p6spy is not in this service/);
});

test("without p6spy, Hibernate's and JdbcTemplate's own logs are turned on and off", () => {
  const none = { p6spy: "", starter: false, hibernate: "6.6.36.Final", jdbc: true };
  const on = { "logging.level.org.hibernate.SQL": "DEBUG", "logging.level.org.hibernate.orm.jdbc.bind": "TRACE", "logging.level.org.springframework.jdbc.core": "DEBUG", "logging.level.org.springframework.jdbc.core.StatementCreatorUtils": "TRACE" };
  const draft = (a, v) => { a.sqlUI.draft = { on: v }; return plain(sqValues(a, "")); };
  assert.deepEqual(draft(make(none), true), on);
  assert.deepEqual(draft(make({ ...none, saved: on }), false), Object.fromEntries(Object.keys(on).map((k) => [k, null])));
  assert.deepEqual(draft(make({ ...none, saved: on }), true), {});
  assert.ok("logging.level.org.hibernate.type.descriptor.sql.BasicBinder" in draft(make({ ...none, hibernate: "5.6.15.Final" }), true));
  // Turned on by the project itself.
  assert.equal(draft(make(none, { view: ready([{ id: "sql", tool: "Hibernate", on: true }]) }), false)["logging.level.org.hibernate.SQL"], "INFO");
  const html = springSQLPane(make(none));
  assert.match(html, /data-sq="on"/);
  assert.match(html, /Hibernate 6\.6\.36\.Final, JdbcTemplate/);
  assert.doesNotMatch(html, /sq-key/);
  assert.match(springSQLPane(make({ ...none, hibernate: "", jdbc: false })), /Neither p6spy/);
});

test("what the project's own files leave out comes off, and can be turned on", () => {
  const project = { "acme.p6spy.excludedClassPrefixes[1]": "com.acme.db.Stock", "acme.p6spy.excludedClassPrefixes[0]": "com.acme.App", "acme.p6spy.slow": "5", "acme.name": "x" };
  const a = make({ project }), key = "acme.p6spy.excludedClassPrefixes";
  assert.deepEqual(plain(sqFind(a, "acme.p6spy")), [key]);
  assert.deepEqual(plain(sqFind(a, "acme.p6spy.excluded-class-prefixes")), [key]);
  assert.equal(plain(sqFind(make({ project: { "acme.a": "1", "acme.b": "2" } }), "acme")).length, 2);
  assert.equal(sqKey(a, "/w"), key);
  assert.deepEqual(plain(sqNow(a, key).off), ["com.acme.App", "com.acme.db.Stock"]);
  assert.match(springSQLPane(a), /2 already left out/);
  assert.match(springSQLPane(a), /aria-checked="false"[^>]*data-sq-class="com\.acme\.App"/);
  // One turned on: the others are written along; all on: an empty list.
  a.sqlUI.draft = { off: sqSwitch(sqNow(a, key).off, CLASSES, ["com.acme.App"], true) };
  assert.deepEqual(plain(sqValues(a, key)), { [key]: "com.acme.db.Stock" });
  a.sqlUI.draft = { off: [] };
  assert.deepEqual(plain(sqValues(a, key)), { [key]: "" });
  // The Actuator hides the values: the files tell them. Where it shows them, it is right.
  const set = (masked, value) => ({ set: { open: !masked, list: [row(key + "[0]", value, { masked })] } });
  assert.deepEqual([plain(sqNow(make({ project }, set(true, "")), key).off).length, sqNow(make({ project }, set(true, "")), key).hidden], [2, 0]);
  assert.deepEqual(plain(sqNow(make({ project }, set(false, "com.acme.db.Order")), key).off), ["com.acme.db.Order"]);
  // Back to the project's own.
  const b = make({ project, saved: { [key]: "" } });
  assert.deepEqual(plain(sqNow(b, key).off), []);
  assert.match(springSQLPane(b), /data-sq="own"/);
  b.sqlUI.draft = { off: sqNow(b, key).files, own: true };
  assert.deepEqual(plain(sqValues(b, key)), { [key]: null });
});
