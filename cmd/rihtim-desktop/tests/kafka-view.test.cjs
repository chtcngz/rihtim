// Run with node --test cmd/rihtim-desktop/tests/kafka-view.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const {readFileSync} = require("node:fs");
const load = name => readFileSync(require.resolve("../../kafka-agent/" + name), "utf8");

function scale() {
  const elements = {};
  const get = id => elements[id] ||= {style: {}, attributes: {}, classList: {toggle() {}}, setAttribute(k, v) { this.attributes[k] = v; }};
  const ctx = {$: get};
  vm.runInNewContext(load("scale.js"), ctx);
  return {ctx, get};
}
test("the scale places 64-bit offsets without losing digits", () => {
  const {ctx} = scale(), start = "9007199254740993", end = "9007199254741993";
  assert.equal(ctx.permille("9007199254741493", start, end), 500);
  assert.equal(ctx.offsetAt(1, start, end), "9007199254740994");
  assert.equal(ctx.offsetAt(0, start, end), start);
  // The end offset is not a record yet: the far right is the last one.
  assert.equal(ctx.offsetAt(1000, start, end), "9007199254741992");
  assert.equal(ctx.permille("5", "5", "5"), 0);
  assert.equal(ctx.offsetAt(700, "5", "5"), "5");
});
test("the scale shows the page on screen, an empty partition and no page", () => {
  const {ctx, get} = scale();
  ctx.drawScale({Start: "100", Next: "300", End: "500"}, "200");
  assert.equal(get("window").style.left, "25%");
  assert.equal(get("window").style.width, "25%");
  assert.equal(get("seekbar").attributes["aria-valuetext"], "200");
  ctx.drawScale({Start: "7", Next: "7", End: "7"});
  assert.equal(get("seekbar").disabled, true);
  ctx.drawScale(null);
  assert.equal(get("scale").hidden, true);
});
test("one view shows at a time, and a fault survives the change", () => {
  const {ctx, get} = scale();
  get("status").textContent = "Loaded";
  ctx.setView("groups");
  assert.deepEqual(["messagesView", "groupsView", "clusterView"].map(id => get(id).hidden), [true, false, true]);
  assert.equal(get("status").textContent, "");
  Object.assign(get("status"), {className: "error", textContent: "Broker down"});
  ctx.setView("monitor");
  assert.equal(get("status").textContent, "Broker down");
});
test("a record's time is local and names its day only when it is not today", () => {
  const src = load("extras.js"), ctx = {Date};
  vm.runInNewContext(src.slice(src.indexOf("const pad"), src.indexOf("// One width")), ctx);
  assert.match(ctx.localTime(new Date().toISOString()), /^\d\d:\d\d:\d\d\.\d{3}$/);
  assert.equal(ctx.localTime(new Date(2020, 0, 2, 3, 4, 5, 6).toISOString()), "2020-01-02 03:04:05.006");
  assert.equal(ctx.localTime("-1 (none)"), "-1 (none)");
});
test("every text of the page has a Turkish one", () => {
  const src = load("extras.js"), html = load("index.html");
  const ctx = {};
  vm.runInNewContext("this.tr = " + src.slice(src.indexOf("const tr = ") + 11, src.indexOf("function T(")), ctx);
  const same = new Set(["Partition", "Offset", "JSONPath", "Regex", "Schema Registry", "n", "f", "/", "★", "☆"]);
  const texts = [...html.matchAll(/<(?:button|option|h2|span|p|dd)[^>]*>([^<]+)</g), ...html.matchAll(/(?:placeholder|title|aria-label)="([^"]+)"/g)].map(m => m[1].trim()).filter(Boolean);
  assert.ok(texts.length > 30);
  assert.deepEqual(texts.filter(s => !same.has(s) && !Object.hasOwn(ctx.tr, s)), []);
});
