// The .zip bundle's list and the values its importer asks for (frontend/export.js).
// Run with node --test cmd/rihtim-desktop/tests/export.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const source = readFileSync(require.resolve("../frontend/export.js"), "utf8");
const esc = (s) => String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;");
function page(more = {}) {
  const ctx = vm.createContext({ esc, __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), Set, setTimeout, clearTimeout, ...more });
  vm.runInContext(source, ctx);
  return ctx;
}
const report = {
  id: "r1", files: 3,
  taken: [{ file: "api.env", names: ["API_KEY"] }], leftOut: [{ file: "server.key", why: "key" }],
  questions: [{ id: "name:a.json", file: "a.json", names: ["<b>"], why: "name", out: true }, { id: "file:ca.pem", file: "ca.pem", why: "certificate", out: false }],
};

test("the list names what is taken out, left out and not certain", () => {
  const ctx = page(), html = ctx.zipReportHTML(report, {});
  assert.match(html, /api\.env<\/span>[^]*API_KEY/);
  assert.match(html, /server\.key<\/span>[^]*a private key/);
  assert.match(html, /data-zx-ask="name:a\.json" checked/);
  assert.match(html, /data-zx-ask="file:ca\.pem" >/);
  assert.ok(!html.includes("<b>"), "a name from a file is no markup");
  assert.match(ctx.zipReportHTML(report, { "file:ca.pem": true }), /data-zx-ask="file:ca\.pem" checked/);
  assert.match(ctx.zipReportHTML({ files: 1, taken: null, leftOut: null, questions: null }, {}), /Nothing that looks like a password/);
});

test("nothing is written until the list is accepted, and then with the choices", async () => {
  let back;
  const calls = [], toasts = [];
  const ctx = page({
    toast: (...a) => toasts.push(a),
    window: { addEventListener() {}, removeEventListener() {} },
    document: {
      activeElement: null, body: { appendChild(el) { back = el; } },
      createElement: () => ({ on: {}, addEventListener(t, f) { this.on[t] = f; }, remove() {}, querySelector: () => ({ focus() {} }) }),
    },
    api: () => ({ PreviewZip: async () => report, ExportZip: async (...a) => { calls.push(a); return "/x.zip"; } }),
  });
  const press = (zx) => back.on.click({ stopPropagation() {}, target: { closest: () => ({ dataset: { zx } }) } });
  let run = ctx.exportZip();
  await new Promise(setImmediate);
  assert.equal(calls.length, 0);
  press("no");
  await run;
  assert.equal(calls.length, 0);
  run = ctx.exportZip();
  await new Promise(setImmediate);
  back.on.change({ stopPropagation() {}, target: { checked: true, dataset: { zxAsk: "file:ca.pem" } } });
  press("yes");
  await run;
  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [["r1", { "file:ca.pem": true }]]);
  assert.equal(toasts.length, 1);
});

test("the importer asks for each value and keeps what is typed", () => {
  const ctx = page();
  const src = { needs: [{ name: "FILL_IN_API_KEY", places: [{ file: "a.env" }, { file: ".env.example" }] }, { name: "FILL_IN_PRIVATE_KEY", lines: true, places: [{ file: "b" }] }], missing: ["server.key"] };
  const html = ctx.bundleNeedsHTML(src, { FILL_IN_API_KEY: 'x"y' });
  assert.match(html, /<input type="password" data-imp-need="FILL_IN_API_KEY"[^>]*value="x&quot;y"/);
  assert.match(html, /<textarea[^>]*data-imp-need="FILL_IN_PRIVATE_KEY"/);
  assert.match(html, /a\.env, \.env</);
  assert.match(html, /server\.key/);
  assert.equal(ctx.bundleNeedsHTML({}, {}), "");
  assert.equal(ctx.unfilledNote(null), "");
  assert.match(ctx.unfilledNote(src.needs), /FILL_IN_API_KEY/);
});
