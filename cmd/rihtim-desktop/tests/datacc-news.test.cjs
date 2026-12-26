// Run with node --test cmd/rihtim-desktop/tests/datacc-news.test.cjs
// datacc updated itself (explorer:newversion): the card on the Tools screen follows.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/explorer.js"), "utf8");
const start = src.indexOf("function onDataccNews");
const code = src.slice(start, src.indexOf("\n}\n", start) + 3);

function run(news, view, versions) {
  const calls = [];
  const context = vm.createContext({
    XI: { updates: { "getccapps/datacc:latest": { newer: true } }, versions },
    state: { view },
    xpCheckUpdates: () => calls.push("check"),
    xpLoadImages: () => calls.push("images"),
    xpLoadVersions: () => calls.push("versions"),
  });
  vm.runInContext(code + "\nthis.onDataccNews = onDataccNews;", context);
  context.onDataccNews(news);
  return { calls: calls.join(), updates: Object.keys(context.XI.updates).length };
}

test("the card follows what became of datacc", () => {
  const installed = { version: "0.19.0", installed: true };
  assert.deepEqual(run(installed, "tools", null), { calls: "images", updates: 0 });
  assert.deepEqual(run(installed, "tools", {}), { calls: "versions,images", updates: 0 });
  assert.deepEqual(run({ version: "0.19.0", installed: false }, "tools", null), { calls: "check", updates: 0 });
  assert.deepEqual(run(installed, "docker", {}), { calls: "", updates: 0 }, "read again when the screen opens");
});
