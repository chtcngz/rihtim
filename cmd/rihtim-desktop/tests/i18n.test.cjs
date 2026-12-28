// Run with node --test cmd/rihtim-desktop/tests/i18n.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync, readdirSync } = require("node:fs");
const path = require("node:path");

const dir = path.join(__dirname, "../frontend");
const { I18N_TR } = require("../frontend/i18n-tr.js");
globalThis.RIHTIM_SAVED = { language: "tr" };
const tr = require("../frontend/i18n.js");

// Every __("…") of the frontend, as its text at run time.
function keys() {
  const out = new Set();
  for (const f of readdirSync(dir).filter((f) => f.endsWith(".js") && !f.startsWith("i18n"))) {
    const src = readFileSync(path.join(dir, f), "utf8");
    for (const m of src.matchAll(/\b__\(("(?:[^"\\]|\\.)*")/g)) out.add(JSON.parse(m[1]));
  }
  return out;
}

test("every text of the interface has its Turkish", () => {
  const missing = [...keys()].filter((k) => !(k in I18N_TR));
  assert.deepEqual(missing, []);
});

test("a translation keeps the markup of its text and takes no argument the text has not", () => {
  for (const [en, t] of Object.entries(I18N_TR)) {
    const tags = (s) => (s.match(/<\/?\w+/g) || []).sort();
    assert.deepEqual(tags(t), tags(en), en);
    const own = new Set(en.match(/\{\d+\}/g) || []);
    for (const p of t.match(/\{\d+\}/g) || []) assert.ok(own.has(p), `${en}: ${p}`);
  }
});

test("__ fills the arguments in the language picked", () => {
  assert.equal(tr.LANG, "tr");
  assert.equal(tr.__("Start all"), "Tümünü başlat");
  assert.equal(tr.__("{0} min ago", 5), "5 dk önce");
  assert.equal(tr.__("No such text {0}", 1), "No such text 1");
  assert.equal(tr.__("{0} of {1} up", 3, 5), "5 içinden 3 ayakta");
});

test("another language ends the logs this page follows before it loads again", async () => {
  const { runInNewContext } = require("node:vm");
  const src = readFileSync(path.join(dir, "i18n.js"), "utf8").split("if (typeof module")[0];
  const pick = async (App) => {
    const calls = [];
    let loaded;
    const done = new Promise((r) => { loaded = r; });
    const window = { go: { main: { App: App(calls) } } };
    runInNewContext(`${src}\ni18nSetLang("tr");`, { window, location: { reload: () => { calls.push("reload"); loaded(); } } });
    await done;
    return calls;
  };
  const app = (calls) => ({ SetLanguage: async (l) => { calls.push(l); }, PageLeaves: async () => { calls.push("leaves"); } });
  assert.deepEqual(await pick(app), ["tr", "leaves", "reload"]);
  // One that fails does not keep the language from changing.
  const failing = (calls) => ({ ...app(calls), PageLeaves: async () => { throw new Error("x"); } });
  assert.deepEqual(await pick(failing), ["tr", "reload"]);
});
