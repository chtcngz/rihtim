// Run with node --test cmd/rihtim-desktop/tests/mackeys.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const code = readFileSync(require.resolve("../frontend/i18n.js"), "utf8");
const { I18N_TR } = require("../frontend/i18n-tr.js");
function page(platform, language) {
  const c = vm.createContext({ navigator: { platform }, RIHTIM_SAVED: { language }, I18N_TR });
  vm.runInContext(code + "\nthis.i18nKeys = i18nKeys;", c);
  return c;
}

test("a Mac's hints name its own keys", () => {
  const mac = page("MacIntel", "en"), win = page("Win32", "en");
  for (const [text, want] of Object.entries({
    "Save (Ctrl+S)": "Save (⌘S)",
    "Ctrl+K": "⌘K",
    "Larger (Ctrl +)": "Larger (⌘ +)",
    "Smaller (Ctrl −)": "Smaller (⌘ −)",
    "The default (Ctrl 0)": "The default (⌘ 0)",
    "Expand (Ctrl+=)": "Expand (⌘=)",
    "New terminal tab in active workspace (Ctrl+Shift+T)": "New terminal tab in active workspace (⇧⌘T)",
    "Replace every match (Ctrl+Alt+Enter)": "Replace every match (⌥⌘Enter)",
    "Up (Alt+↑)": "Up (⌥↑)",
    "Previous match (Shift+Enter)": "Previous match (⇧Enter)",
    "Ctrl + / − / 0 change the text size": "⌘ + / − / 0 change the text size",
    "A key that types needs Ctrl, Alt with it": "A key that types needs Ctrl, Alt with it",
    "Follow the logs": "Follow the logs",
  })) {
    assert.equal(mac.__(text), want);
    assert.equal(win.__(text), text);
  }
});

test("in Turkish too, and what is filled in stays as it is", () => {
  const mac = page("MacIntel", "tr");
  assert.equal(mac.__("Save (Ctrl+S)"), "Kaydet (⌘S)");
  assert.equal(mac.__("{0} (Ctrl+F)", "Ctrl+X.log"), "Ctrl+X.log (⌘F)");
  const left = Object.keys(I18N_TR).map((s) => mac.__(s)).filter((s) => /Ctrl ?[+−0]/.test(s));
  assert.deepEqual(left, []);
});
