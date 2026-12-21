// Run with node --test cmd/rihtim-desktop/tests/dockerpaint.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

// The Docker view's painting (paintDocker, closeModalDk) and its filter listener, run on their own.
const src = readFileSync(require.resolve("../frontend/docker.js"), "utf8").replace(/\r\n/g, "\n");
const fn = (name) => {
  const from = src.indexOf(`function ${name}(`);
  return src.slice(from, src.indexOf("\n}\n", from) + 3);
};
const from = src.indexOf("let dkFilterTimer");
const filterListener = src.slice(from, src.indexOf("\n});\n", from) + 5);

function view() {
  const inner = { querySelector: () => null };
  const calls = { morph: [], modal: 0 };
  const listeners = {};
  const ctx = vm.createContext({
    setTimeout, clearTimeout,
    state: { view: "docker" },
    dk: { tab: "containers", containers: [], filters: {}, modal: null, pendingRepaint: false },
    T: { sessions: [] },
    $: (sel) => (sel === "#dk-inner" ? inner : null),
    containerState: () => ({ cls: "" }),
    runningContainers: () => [],
    containersHTML: () => ctx.html,
    overviewHTML: () => "", computerHTML: () => "", imagesHTML: () => "", volumesHTML: () => "", networksHTML: () => "",
    morphHTML: (el, html) => calls.morph.push(html),
    paintModalDk: () => calls.modal++,
    stopDkLog() {},
    document: { addEventListener: (name, cb) => { listeners[name] = cb; } },
    html: "<table>a</table>",
  });
  vm.runInContext(fn("paintDocker") + fn("closeModalDk") + filterListener, ctx);
  return { ctx, calls, listeners };
}

test("a push while a dialog is open leaves the tab and repaints it when the dialog closes", () => {
  const { ctx, calls } = view();
  ctx.paintDocker(true);
  assert.equal(calls.morph.length, 1);
  ctx.dk.modal = { kind: "logs" };
  ctx.html = "<table>b</table>";
  ctx.paintDocker(true);
  ctx.paintDocker(true);
  assert.equal(calls.morph.length, 1, "no repaint under the log dialog");
  assert.equal(ctx.dk.pendingRepaint, true);
  ctx.closeModalDk();
  assert.deepEqual(calls.morph, ["<table>a</table>", "<table>b</table>"]);
  assert.equal(ctx.dk.pendingRepaint, false);
});

test("a container's details dialog still follows the pushes", () => {
  const { ctx, calls } = view();
  ctx.dk.modal = { kind: "detail" };
  ctx.paintDocker(true);
  assert.equal(calls.morph.length, 0);
  assert.equal(calls.modal, 1);
});

test("the same HTML again is not morphed", () => {
  const { ctx, calls } = view();
  ctx.paintDocker(true);
  ctx.paintDocker(true);
  ctx.paintDocker();
  assert.equal(calls.morph.length, 1);
  ctx.html = "<table>c</table>";
  ctx.paintDocker(true);
  assert.equal(calls.morph.length, 2);
});

test("typing in the filter paints once the typing pauses", async () => {
  const { ctx, calls, listeners } = view();
  for (const v of ["n", "no", "noi"]) listeners.input({ target: { id: "dk-filter", value: v } });
  assert.equal(ctx.dk.filters.containers, "noi");
  assert.equal(calls.morph.length, 0);
  await new Promise((r) => setTimeout(r, 150));
  assert.equal(calls.morph.length, 1);
  listeners.input({ target: { id: "other", value: "x" } });
  await new Promise((r) => setTimeout(r, 150));
  assert.equal(calls.morph.length, 1, "other inputs are not the filter");
});
