// Run with node --test cmd/rihtim-desktop/tests/clickeddata.test.cjs
// A click is on what was pressed. Painting reuses elements (morphHTML), so a button painted again before its work is
// done can already be another one's: what it stood for is taken as it is pressed.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync, readdirSync } = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const dir = path.join(__dirname, "../frontend");
const read = (name) => readFileSync(path.join(dir, name), "utf8").replace(/\r\n/g, "\n");

test("a profile's switch changes that profile, also when the list is painted in another order", async () => {
  const app = read("app.js"), at = app.indexOf("  if (d.profile) {"), taken = app.slice(app.lastIndexOf("\n  const d = ", at), at).split("\n")[1];
  const el = { dataset: { profile: "spring" } }, asked = [];
  const ctx = vm.createContext({
    state: { profiles: [{ name: "spring", on: true, services: ["a"] }, { name: "extra", on: false, services: ["b"] }] },
    __: String, toast() {}, task: (...a) => asked.push(a), el,
    renderSidebar() { el.dataset.profile = "extra"; }, // the ones that are off come last: its element is the other's now
  });
  vm.runInContext(`(() => {\n${taken}\n${app.slice(at, app.indexOf("\n  }\n", at) + 4)}\n})()`, ctx);
  assert.deepEqual(asked, [["SetProfile", "spring", false]]);
});

test("no click keeps the live data of its element", () => {
  for (const f of readdirSync(dir).filter((f) => f.endsWith(".js"))) {
    assert.doesNotMatch(read(f), /const d = \w+\.dataset[;,]/, `${f}: take a copy, { ...el.dataset }`);
  }
});
