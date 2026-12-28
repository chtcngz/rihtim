// scripts/shots.mjs, which pictures it takes. Run with node --test cmd/rihtim-desktop/tests/shots-script.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const script = import("../../../scripts/shots.mjs");

test("one picture for each screen, theme and size", async () => {
  const { plan } = await script;
  const p = plan(["api", "nav:docker", "--theme", "dark,light", "--size", "wide,800x600"]);
  assert.equal(p.list.length, 8);
  assert.deepEqual(p.list.at(-1), { screen: "nav:docker", lang: "en", theme: "light", size: [800, 600], name: "nav-docker_light_800x600" });
  assert.equal(new Set(p.list.map((x) => x.name)).size, 8);
});

test("without a screen it is the first one, and a wrong option is said", async () => {
  const { plan } = await script;
  assert.deepEqual(plan([], ["home"]).list.map((x) => x.name), ["home_dark_wide"]);
  assert.equal(plan(["--single"]).single, true);
  assert.throws(() => plan(["--them", "dark"]), /no such option/);
  assert.throws(() => plan(["--size", "big"]), /no such size/);
  assert.throws(() => plan(["--out"]), /needs a value/);
});
