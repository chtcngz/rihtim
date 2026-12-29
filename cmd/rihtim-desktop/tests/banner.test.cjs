// Run with node --test cmd/rihtim-desktop/tests/banner.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8");

// It stays while Docker is slow, and then the title bar's buttons, the service's name and its buttons are
// what is needed: it is a row of its own between the title bar and the screen, and covers neither.
test("the banner is a row above the screen, not a layer over it", () => {
  const html = read("index.html"), at = (s) => { const i = html.indexOf(s); assert.ok(i >= 0, s); return i; };
  assert.ok(at('class="workspace-col"') < at('id="banner"') && at('id="banner"') < at('<main id="main"'), "it is not above the screen");
  const rule = read("style.css").match(/^\.banner \{[^}]*\}/m)[0];
  assert.doesNotMatch(rule, /position: *(fixed|absolute|sticky)/);
  assert.match(rule, /flex: none/); // a full screen does not squeeze it
});
