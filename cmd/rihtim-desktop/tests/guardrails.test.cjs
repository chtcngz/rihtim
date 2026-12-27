// Run with node --test cmd/rihtim-desktop/tests/guardrails.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

// Docker → Settings → Guardrails with the real guardrails.js: painting the tab builds its fields
// anew from the HTML, as the window does, so what a repaint forgets is gone here too.
const src = readFileSync(require.resolve("../frontend/guardrails.js"), "utf8");

function screen(over = {}) {
  const stored = {
    autoPrune: { enabled: false, thresholdGb: 10, intervalMinutes: 30, pruneDanglingImages: true, pruneBuildCache: true, dryRun: false },
    crashAlert: { enabled: false, webhookUrl: "", format: "generic", groups: ["core"], services: [], notifyAll: false, cooldownSeconds: 60 },
  };
  const copy = (x) => JSON.parse(JSON.stringify(x));
  const calls = [], toasts = [], on = {};
  let kept = copy(stored), fields = {};
  const backend = {
    GuardrailsConfig: async () => copy(kept),
    SaveGuardrailsConfig: async (c) => { calls.push(["save", copy(c)]); kept = copy(c); return copy(kept); },
    RunAutoPruneNow: async () => { calls.push(["prune", copy(kept)]); return { triggered: false, detail: "" }; },
    TestCrashWebhook: async (c) => { calls.push(["webhook", copy(c)]); },
    ...over,
  };
  const context = vm.createContext({
    __: (s, ...a) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
    esc: String, bytes: String, ago: String, loadingNote: String, IC: {}, window: {},
    api: () => backend, toast: (...a) => toasts.push(a), $: () => null,
    state: { view: "docker" }, dk: { tab: "settings" },
    document: {
      addEventListener: (type, fn) => { (on[type] = on[type] || []).push(fn); },
      getElementById: (id) => fields[id] || null,
    },
  });
  context.paintSettings = () => {
    const html = vm.runInContext("guardrailsHTML()", context);
    fields = {};
    for (const [tag, id] of html.matchAll(/<input [^>]*id="([^"]+)"[^>]*>/g)) {
      fields[id] = { id, value: (tag.match(/ value="([^"]*)"/) || [, ""])[1], checked: / checked/.test(tag) };
    }
    const sel = html.match(/<select id="gr-ca-fmt">([\s\S]*?)<\/select>/)[1];
    fields["gr-ca-fmt"] = { id: "gr-ca-fmt", value: sel.match(/value="(\w+)" selected/)[1] };
  };
  vm.runInContext(src, context);
  const fire = (type, target) => Promise.all(on[type].map((fn) => fn({ target })));
  return {
    calls, toasts, field: (id) => fields[id], repaint: context.paintSettings,
    load: () => vm.runInContext("grLoad()", context),
    dirty: () => vm.runInContext("GR.dirty", context),
    type: (id, props) => { Object.assign(fields[id], props); return fire("input", fields[id]); },
    press: (name) => { const el = { dataset: { [name]: "" }, closest: () => el }; return fire("click", el); },
  };
}

test("Save Guardrails saves what was typed and keeps showing it", async () => {
  const s = screen();
  await s.load();
  await s.type("gr-ca-url", { value: "http://127.0.0.1:9/hook" });
  await s.type("gr-ca-fmt", { value: "slack" });
  await s.type("gr-ap-gb", { value: "25" });
  await s.press("grSave");
  assert.equal(s.calls.length, 1);
  const saved = s.calls[0][1];
  assert.equal(saved.crashAlert.webhookUrl, "http://127.0.0.1:9/hook");
  assert.equal(saved.crashAlert.format, "slack");
  assert.equal(saved.autoPrune.thresholdGb, 25);
  assert.equal(s.field("gr-ca-url").value, "http://127.0.0.1:9/hook");
  assert.equal(s.dirty(), false);
});

test("Run prune check now obeys a Dry run only that is not saved yet", async () => {
  const s = screen();
  await s.load();
  await s.type("gr-ap-dry", { checked: true });
  await s.press("grPruneNow");
  assert.deepEqual(s.calls.map(([name]) => name), ["save", "prune"]);
  assert.equal(s.calls[1][1].autoPrune.dryRun, true);
  assert.equal(s.field("gr-ap-dry").checked, true);
});

test("nothing is pruned when the settings could not be saved", async () => {
  const s = screen({ SaveGuardrailsConfig: async () => { throw new Error("disk full"); } });
  await s.load();
  await s.type("gr-ap-dry", { checked: true });
  await s.press("grPruneNow");
  assert.deepEqual(s.calls, []);
  assert.equal(s.toasts[0][2], "error");
  assert.equal(s.field("gr-ap-dry").checked, true);
  assert.equal(s.dirty(), true);
});

test("Send test webhook uses the typed address and leaves it unsaved in the field", async () => {
  const s = screen();
  await s.load();
  await s.type("gr-ca-url", { value: "http://127.0.0.1:9/hook" });
  await s.press("grTestWh");
  assert.deepEqual(s.calls.map(([name]) => name), ["webhook"]);
  assert.equal(s.calls[0][1].webhookUrl, "http://127.0.0.1:9/hook");
  assert.equal(s.field("gr-ca-url").value, "http://127.0.0.1:9/hook");
  assert.equal(s.dirty(), true);
});

test("a repaint or a reload of the tab keeps unsaved values, Discard drops them", async () => {
  const s = screen();
  await s.load();
  await s.type("gr-ap-dry", { checked: true });
  s.repaint();
  assert.equal(s.field("gr-ap-dry").checked, true);
  await s.load();
  assert.equal(s.field("gr-ap-dry").checked, true);
  assert.equal(s.dirty(), true);
  await s.press("grDiscard");
  assert.equal(s.field("gr-ap-dry").checked, false);
  assert.equal(s.dirty(), false);
});

test("what is typed while a save is on its way is not lost", async () => {
  let finish;
  const s = screen({ SaveGuardrailsConfig: (c) => new Promise((ok) => { finish = () => ok(JSON.parse(JSON.stringify(c))); }) });
  await s.load();
  await s.type("gr-ap-gb", { value: "25" });
  const saving = s.press("grSave");
  await s.type("gr-ap-min", { value: "45" });
  finish();
  await saving;
  assert.equal(s.field("gr-ap-gb").value, "25");
  assert.equal(s.field("gr-ap-min").value, "45");
  assert.equal(s.dirty(), true);
});

test("a time that was never is not told as the last alert or check", () => {
  const app = readFileSync(require.resolve("../frontend/app.js"), "utf8");
  const context = vm.createContext({ __: (s, ...a) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])), esc: String, bytes: String, loadingNote: String, IC: {}, window: {}, document: { addEventListener() {}, getElementById: () => null } });
  vm.runInContext(app.slice(app.indexOf("function ago("), app.indexOf("\n}\n", app.indexOf("function ago(")) + 3) + src + "\nthis.show = (sent, ran) => { GR.cfg = { crashAlert: { groups: [], services: [], lastSent: sent }, autoPrune: { lastRun: ran } }; return guardrailsHTML(); };", context);
  assert.ok(!/Last alert|Last check/.test(context.show("0001-01-01T00:00:00Z", "0001-01-01T00:00:00Z")));
  const now = new Date().toISOString();
  assert.match(context.show(now, now), /Last alert: just now/);
  assert.match(context.show(now, now), /Last check: just now/);
});
