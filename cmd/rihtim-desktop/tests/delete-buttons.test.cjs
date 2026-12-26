// What deletes has a soft red before the mouse is on it, on every screen.
// Run with node --test cmd/rihtim-desktop/tests/delete-buttons.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readdirSync, readFileSync } = require("node:fs");
const { join } = require("node:path");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const frontend = join(__dirname, "../frontend");

test("every button that deletes has the red look", () => {
  let found = 0;
  for (const file of readdirSync(frontend).filter((f) => f.endsWith(".js") && f !== "i18n-tr.js")) {
    for (const [button] of readFileSync(join(frontend, file), "utf8").matchAll(/<button\b.*?<\/button>/g)) {
      // Clearing the log view empties the screen only: the container keeps its log.
      if (!/\$\{IC\.trash\}|>\$\{__\("Delete…?"\)\}<|data-dk-prune="\$\{|data-wipe/.test(button) || button.includes('data-log="clear"')) continue;
      found++;
      assert.match(button, /class="[^"]* danger[ "]/, `${file}: ${button}`);
    }
  }
  assert.ok(found >= 20, `${found} buttons were found`);
});

for (const theme of ["dark", "light"]) {
  test(`a button that deletes is red at rest and gray while disabled (${theme})`, { skip: !hasBrowser }, async (t) => {
    const page = `<!DOCTYPE html><html data-theme="${theme}"><meta charset="utf-8"><style>${readFileSync(join(frontend, "style.css"), "utf8")} * { transition: none !important; }</style>
      <i id="red" style="color:var(--delete)"></i>
      <button id="icon" class="icon-btn danger"></button><button id="small" class="btn small-btn danger"></button>
      <button id="off" class="icon-btn danger" disabled></button><button id="other" class="icon-btn"></button><script>
      const color = (id) => getComputedStyle(document.getElementById(id)).color;
      const seen = Object.fromEntries(["icon", "small", "off", "other"].map((id) => [id, color(id) === color("red")]));
      fetch("/", { method: "POST", body: JSON.stringify(seen) });</script></html>`;
    assert.deepEqual(JSON.parse(await runPage(t, page)), { icon: true, small: true, off: false, other: false });
  });
}
