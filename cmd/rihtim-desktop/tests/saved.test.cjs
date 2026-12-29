// Run with node --test cmd/rihtim-desktop/tests/saved.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8");

// The head of the page as it opens with what the settings file has.
function page(saved, app = {}) {
  const css = {};
  const root = { dataset: {}, style: { setProperty(k, v) { css[k] = v; }, removeProperty(k) { delete css[k]; } } };
  const document = { documentElement: root, addEventListener() {}, dispatchEvent() {}, getElementById: () => null };
  const ctx = vm.createContext({
    window: { addEventListener() {}, go: { main: { App: app } } }, document, navigator: { platform: "Win32", language: "en-US" },
    CustomEvent: class {}, Event: class {}, ...(saved ? { RIHTIM_SAVED: saved } : {}),
  });
  for (const f of ["i18n-tr.js", "i18n.js", "keymap.js", "appearance.js"]) vm.runInContext(read(f), ctx, { filename: f });
  return { root, css, get: (code) => vm.runInContext(code, ctx) };
}

test("the page opens with the settings file's choices", () => {
  const p = page({ theme: "light", textSize: 15, editorZoom: 4, logZoom: -2, language: "tr", keymap: { "nav.services": ["Ctrl+Shift+K"] } });
  assert.equal(p.root.dataset.theme, "light");
  assert.equal(p.css["--ed-font"], "19px");
  assert.equal(p.css["--log-font"], "13px");
  assert.equal(p.get("LANG"), "tr");
  assert.equal(p.get('kmKeys("nav.services").join()'), "Ctrl+Shift+K");
});

test("nothing kept yet: dark, the default size and keys, the system's language", () => {
  for (const saved of [undefined, { theme: "", textSize: 0, editorZoom: 0, language: "", keymap: null }]) {
    const p = page(saved);
    assert.equal(p.root.dataset.theme, "dark");
    assert.equal(p.css["--ed-font"] + p.css["--ed-line"] + p.css["--log-font"] + p.css["--log-line"], "13px21px13px21px");
    assert.equal(p.get("LANG"), "en");
    assert.equal(p.get('kmKeys("nav.services").join()'), "Ctrl+K");
  }
});

test("the settings file's script is loaded before the ones that read it", () => {
  const scripts = [...read("index.html").matchAll(/<script src="([^"]+)"/g)].map((m) => m[1]);
  assert.equal(scripts[0], "saved-settings.js");
});

test("a fast zoom: one save at a time, the last one with the last value", async () => {
  const calls = [];
  let under = 0;
  const p = page(undefined, {
    SetTextSize: async (size, zoom, log) => { assert.equal(++under, 1); await new Promise(setImmediate); under--; calls.push([size, zoom, log]); },
  });
  p.get("for (let i = 0; i < 6; i++) lookEdZoom(1)");
  for (let i = 0; i < 10; i++) await new Promise(setImmediate);
  assert.deepEqual(calls, [[13, 1, 0], [13, 6, 0]]);
});

test("the dark theme's colors: kept, chosen, and an unknown name is the first", () => {
  assert.equal(page({ palette: "yosun" }).root.dataset.palette, "yosun");
  assert.equal(page({ palette: "nope" }).root.dataset.palette, "");
  const kept = [];
  const p = page({ theme: "light" }, { SetAppearance: async (t) => kept.push(t), SetPalette: async (n) => kept.push(n) });
  p.get('lookSet({ palette: "derin-su", theme: "dark" })');
  assert.deepEqual([p.root.dataset.theme, p.root.dataset.palette, ...kept], ["dark", "derin-su", "dark", "derin-su"]);
  assert.equal(p.get('lookTerm({ red: "r", background: "b" }).background'), "#1d2930");
});

test("the logs have a size of their own over the text size, within its ends", () => {
  const p = page({ textSize: 14 });
  p.get("lookLogZoom(1); lookLogZoom(1)");
  assert.deepEqual([p.css["--log-font"], p.css["--log-line"], p.css["--ed-font"]], ["16px", "26px", "14px"]);
  p.get("for (let i = 0; i < 40; i++) lookLogZoom(1)");
  assert.equal(p.css["--log-font"], "24px");
  p.get("lookLogZoom(0)");
  assert.deepEqual([p.css["--log-font"], p.get("look.logZoom")], ["14px", 0]);
});
