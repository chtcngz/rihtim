// Run with node --test cmd/rihtim-desktop/tests/banner.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");

const css = readFileSync(require.resolve("../frontend/style.css"), "utf8");
const px = (rule, property) => Number(css.match(new RegExp(`^\\${rule} \\{[^}]*[ ;]${property}: (\\d+)px`, "m"))[1]);

// It stays while Docker is slow, and then the workspace menu, Start all and Stop are what is needed.
test("the banner leaves the title bar's buttons free", () => {
  assert.ok(px(".banner", "top") >= px(".titlebar", "height"), "the banner lies over the title bar");
});
