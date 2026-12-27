// A file another program (an IDE) saved while it was open in Rıhtım: its text is not lost by a save here,
// and the editor shows it where nothing was typed.
// Run with node --test cmd/rihtim-desktop/tests/outsidechange.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const app = readFileSync(require.resolve("../frontend/app.js"), "utf8");
const part = (from, to) => { const i = app.indexOf(from), j = app.indexOf(to, i); assert.ok(i >= 0 && j > i, from); return app.slice(i, j); };

function page({ disk = "a", content = "a", draft = "mine", answer = false } = {}) {
  const asked = [], saves = [], store = { file: disk, rihtim: disk, env: "", yaml: disk, own: disk };
  const root = "/w", button = { textContent: "", disabled: false }, msg = { innerHTML: "" };
  const context = vm.createContext({
    __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), esc: String, toast() {}, render() {}, renderTab() {}, paintFiles() {}, paintYaml() {}, codeSync() {},
    document: { activeElement: null }, window: { addEventListener() {} }, console,
    $: (sel) => (sel === "#config-msg" ? msg : /save/.test(sel) ? button : null),
    askConfirm: async (title) => { asked.push(title); return answer; },
    refreshWorkspace: async () => {}, swDirty: () => false, swPortProblem: () => "", swSave: async () => {}, task: async (...a) => { saves.push(a.join(" ")); return true; },
    state: {
      view: "service", tab: "files", selected: "api", workspace: { root }, services: [],
      files: { root, service: "api", path: "/w/f.yml", content, draft, data: { mounts: [{ kind: "file", files: [{ path: "/w/f.yml", rel: "f.yml", text: true }] }] } },
      configTab: "rihtim", config: { root, file: "rihtim.yaml", rihtim: content, env: "", "file:own.env": content, envFiles: [] }, configDraft: { rihtim: draft, env: "", "file:own.env": draft },
      yaml: { root, service: "api", section: "compose", view: "compose", data: { sections: [{ id: "compose", file: "f.yml", text: content }] }, drafts: { compose: draft } }, env: {},
    },
    svc: () => ({ name: "api", label: "api" }), restartButton: () => "",
    api: () => ({
      ReadFile: async () => { if (store.file === null) throw Error("gone"); return store.file; }, SaveFile: async (_, text) => { saves.push(text); store.file = text; },
      ReadConfig: async () => ({ rihtim: store.rihtim, env: store.env, envFiles: [{ path: "own.env", content: store.own }] }),
      SaveConfig: async (rihtim) => { saves.push(rihtim); store.rihtim = rihtim; }, SaveEnvFile: async (_, text) => { saves.push(text); store.own = text; },
      ServiceYAML: async () => ({ sections: [{ id: "compose", file: "f.yml", text: store.yaml }] }), SaveServiceYAML: async (_, __, text) => { saves.push(text); store.yaml = text; },
    }),
  });
  const fn = (from) => part(from, "\n}\n") + "\n}\n";
  vm.runInContext([
    part("function anyConfigDirty", "// Whether what shows may be left"), part("async function canLeave(", "function resetService"), part("function configDirty", "async function configAction"), fn("async function configAction"),
    fn("function allFiles"), part("const baseName =", "\n"), part("async function fileOp", "// --- a new file"),
    fn("async function loadYaml"), part("const yamlSection =", "\n"), fn("function yamlDirty"), fn("async function yamlAction"),
    "Object.assign(globalThis, { fileOp, configAction, yamlAction, canLeave, canLeaveFile }); globalThis.freshFile = typeof freshFile === 'function' ? freshFile : async () => {};",
  ].join("\n"), context);
  return { context, state: context.state, asked, saves, store, msg, button };
}

const ways = {
  "a service's file": (p) => p.context.fileOp("save"),
  "rihtim.yaml": (p) => p.context.configAction("save"),
  "an env file": (p) => { p.state.configTab = "file:own.env"; return p.context.configAction("save"); },
  "a service's YAML": (p) => p.context.yamlAction("save"),
};
const shown = (p) => ({ "a service's file": p.state.files.content, "rihtim.yaml": p.state.config?.rihtim, "an env file": p.state.config?.["file:own.env"], "a service's YAML": p.state.yaml.data.sections[0].text });

for (const [what, save] of Object.entries(ways)) {
  test(`${what}: changed by another program, a save asks and No keeps both texts`, async () => {
    const p = page({ disk: "theirs" });
    await save(p);
    assert.equal(p.asked.length, 1);
    assert.deepEqual(p.saves, []);
    assert.equal(shown(p)[what], "theirs", "Revert gives the file as it is now");
  });
  test(`${what}: Yes saves over it`, async () => {
    const p = page({ disk: "theirs", answer: true });
    await save(p);
    assert.deepEqual(p.saves, ["mine"]);
  });
  test(`${what}: not changed meanwhile, nothing is asked`, async () => {
    const p = page();
    await save(p);
    assert.deepEqual([p.asked, p.saves], [[], ["mine"]]);
  });
}

test("a file that is gone is saved without a question", async () => {
  const p = page();
  p.store.file = null;
  await p.context.fileOp("save");
  assert.deepEqual([p.asked, p.saves], [[], ["mine"]]);
});

test("the open file is read again where nothing was typed, and left alone where something was", async () => {
  const clean = page({ disk: "theirs", draft: "a" });
  await clean.context.freshFile();
  assert.deepEqual([clean.state.files.content, clean.state.files.draft], ["theirs", "theirs"]);
  const typed = page({ disk: "theirs" });
  await typed.context.freshFile();
  assert.deepEqual([typed.state.files.content, typed.state.files.draft], ["a", "mine"]);
});

test("a save that did not happen gives the Save button back, in every language", async () => {
  const p = page({ disk: "theirs" });
  p.context.__ = (s) => "TR " + s;
  await p.context.configAction("save");
  assert.deepEqual([p.button.textContent, p.button.disabled], ["TR Save (Ctrl+S)", false]);
});

test("a save's own change of the file, told before the save is over, is no error", async () => {
  const p = page();
  const api = p.context.api();
  p.context.api = () => ({ ...api, SaveConfig: async (rihtim) => { p.saves.push(rihtim); p.state.config = null; } });
  await p.context.configAction("save");
  assert.deepEqual([p.saves, p.msg.innerHTML], [["mine"], ""]);
});

// --- leaving with something typed --------------------------------------------------------------------------

const left = (p) => ({ file: p.store.file, rihtim: p.store.rihtim, own: p.store.own, yaml: p.store.yaml });

test("leaving with Save saves everything typed, with Discard nothing, and Cancel stays", async () => {
  const saved = page({ answer: "save" });
  saved.state.env = { service: "api", edits: { A: "1" } };
  assert.equal(await saved.context.canLeave(true), true);
  assert.deepEqual(saved.asked, ["Save your changes?"]);
  assert.deepEqual(left(saved), { file: "mine", rihtim: "mine", own: "mine", yaml: "mine" });
  assert.ok(saved.saves.includes("SetEnv api [object Object]"));
  assert.equal(saved.state.configTab, "rihtim", "the tab that was open stays");
  for (const answer of [true, false]) {
    const p = page({ answer });
    assert.equal(await p.context.canLeave(true), answer);
    assert.deepEqual(p.saves, []);
  }
});

test("leaving a service leaves its workspace's configuration as it is typed", async () => {
  const p = page({ answer: "save" });
  assert.equal(await p.context.canLeave(false), true);
  assert.deepEqual(left(p), { file: "mine", rihtim: "a", own: "a", yaml: "mine" });
});

test("what could not be saved is not left", async () => {
  const p = page({ answer: "save" }), save = p.context.api;
  p.context.api = () => ({ ...save(), SaveFile: async () => { throw Error("read-only"); } });
  assert.equal(await p.context.canLeave(false), false);
  assert.equal(p.state.files.draft, "mine");
  assert.equal(await p.context.canLeaveFile(), false);
});

test("nothing typed, nothing asked; another file is opened once this one is saved", async () => {
  const clean = page({ draft: "a" });
  assert.equal(await clean.context.canLeave(true), true);
  assert.equal(await clean.context.canLeaveFile(), true);
  assert.deepEqual(clean.asked, []);
  const p = page({ answer: "save" });
  assert.equal(await p.context.canLeaveFile(), true);
  assert.deepEqual(p.saves, ["mine"]);
});
