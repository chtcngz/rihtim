// Run with node --test cmd/rihtim-desktop/tests/confirm.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const source = readFileSync(require.resolve("../frontend/confirm.js"), "utf8");

function page(dialogs) {
  const keys = new Set(), body = {children: [], appendChild(el) { this.children.push(el); }};
  const context = vm.createContext({
    esc: String, __: String,
    document: {
      body, activeElement: null, querySelectorAll: () => dialogs,
      createElement: () => ({addEventListener() {}, remove() {}, querySelector: () => ({focus() {}}), querySelectorAll: () => []}),
    },
    window: {addEventListener: (_, fn) => keys.add(fn), removeEventListener: (_, fn) => keys.delete(fn)},
  });
  vm.runInContext(source, context);
  return {body, keys, document: context.document, ask: context.askConfirm};
}

test("a question over an open dialog is in it, and a no once the dialog closes", async () => {
  let close;
  const dialog = {children: [], getClientRects: () => [{}], appendChild(el) { this.children.push(el); }, addEventListener: (type, fn) => { if (type === "close") close = fn; }};
  const p = page([{getClientRects: () => [{}]}, dialog]);
  const answer = p.ask("Apply?", "");
  assert.equal(dialog.children.length, 1);
  assert.equal(p.body.children.length, 0);
  assert.equal(p.keys.size, 1);
  close();
  assert.equal(await answer, false);
  assert.equal(p.keys.size, 0, "the keyboard is free again");
});

test("a dialog that is not seen (a panel left open behind another screen) does not take the question", () => {
  const hidden = {children: [], getClientRects: () => [], appendChild(el) { this.children.push(el); }, addEventListener() {}};
  const p = page([hidden]);
  p.ask("Install?", "");
  assert.equal(hidden.children.length, 0);
  assert.equal(p.body.children.length, 1);
});

test("without a dialog the question is on the page", () => {
  const p = page([]);
  p.ask("Apply?", "");
  assert.equal(p.body.children.length, 1);
});

test("a third button gives its own answer, and is the one Enter presses", async () => {
  const p = page([]);
  let focused;
  const make = p.document.createElement;
  p.document.createElement = () => Object.assign(make(), {querySelector: sel => ({focus() { focused = sel; }})});
  const answer = p.ask("Save your changes?", "", {ok: "Discard", danger: true, also: {value: "save", label: "Save"}});
  const back = p.body.children[0];
  assert.match(back.innerHTML, /data-cf="no">Cancel<[^]*class="btn danger" data-cf="yes">Discard<[^]*class="btn primary" data-cf="also">Save</);
  assert.equal(focused, '[data-cf="also"]');
  const button = {dataset: {cf: "also"}, closest: () => button};
  p.document.activeElement = button;
  back.contains = () => true;
  for (const fn of [...p.keys]) fn({key: "Enter", preventDefault() {}, stopImmediatePropagation() {}});
  assert.equal(await answer, "save");
});
