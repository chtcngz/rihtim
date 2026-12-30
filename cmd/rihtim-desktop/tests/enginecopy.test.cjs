// Run with node --test cmd/rihtim-desktop/tests/enginecopy.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const code = readFileSync(require.resolve("../frontend/enginecopy.js"), "utf8");
const settle = () => new Promise((r) => setImmediate(r));
const GB = 2 ** 30;

/** The file alone, with what it uses of the others. */
function page(data) {
  const asked = [], listeners = {}, body = {};
  const c = vm.createContext({
    __: (s, ...a) => s.replace(/\{(\d)\}/g, (m, i) => a[i] ?? m), esc: (s) => String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
    bytes: (n) => n + " B", meter: (a, b) => `<i class="meter">${a}/${b}</i>`, loadingNote: (t) => t,
    OE: { data, at: Date.now(), setup: null }, OE_EVERY: 1000, oeWant: () => asked.push("want"), oeBusy: () => !!c.busy, oeChanges: () => false, oeSetupHTML: () => "SETUP", oeLoad: async () => {}, oePaint: () => { c.painted = (c.painted || 0) + 1; },
    ds: { task: "" }, dk: { tab: "settings" }, dsIsRemote: () => !!c.remote, dsLoad: () => asked.push("dsLoad"), ctxLoad: async () => asked.push("ctxLoad"),
    toast: (...a) => asked.push(["toast", ...a]), askConfirm: async (title, text) => { c.question = title + " " + text; return c.yes; }, console, Date, Math,
    document: {
      addEventListener: (n, fn) => { listeners[n] = fn; }, activeElement: null, querySelector: () => null,
      getElementById: () => body.el || null, body: { appendChild: (el) => { body.el = el; } },
      createElement: () => ({ querySelector: (q) => (q === ".ec-lists" ? null : { focus() {} }), querySelectorAll: () => [], remove() { body.el = null; } }),
    },
    window: { runtime: { EventsOn: (n, fn) => { listeners[n] = fn; } } },
    api: () => ({
      EngineCopyState: async () => c.last || null, EngineCopyPlan: async () => { if (c.fails) throw c.fails; return c.plan; },
      CopyToOwnEngine: async (w) => { asked.push(JSON.parse(JSON.stringify(w))); }, UseOwnEngine: async (on) => { asked.push(["use", on]); if (c.fails) throw c.fails; }, SetUpOwnEngineBeside: async () => { asked.push("beside"); },
    }),
  });
  vm.runInContext(code + "\nObject.assign(this, { EC, ecCardHTML, ecSum });", c);
  return Object.assign(c, { asked, listeners, dialog: () => body.el?.innerHTML || "" });
}
const click = (c, key, value = "") => c.listeners.click({ target: { closest: () => ({ dataset: { [key]: value } }) } });
const pick = (c, dataset, value, checked) => c.listeners.change({ target: { dataset, value, checked } });
const here = { installed: true, desktop: true, used: false, version: "29.10.2" };
const plan = () => ({
  images: [{ names: ["postgres:16"], size: 400 }, { names: ["redis:7"], size: 100, target: "same" }, { names: ["shop:dev"], size: 50, target: "other" }],
  volumes: [{ name: "shop_db", size: 1000, running: ["db", "backup"] }, { name: "notes", size: 10, target: "other" }, { name: "nfs", size: 0, skip: "driver" }, { name: "tmp", size: 5, skip: "removes", running: ["once"] }],
  unnamed: ["web"], handmade: ["by-hand"], layers: 420, free: 100 * GB,
});

test("only a computer with Docker Desktop is offered to do without it", async () => {
  assert.equal(page(null).ecCardHTML(), "");
  assert.equal(page({ installed: false, desktop: false }).ecCardHTML(), "");
  const far = page({ installed: false, desktop: true });
  far.remote = true;
  assert.equal(far.ecCardHTML(), "");
  const c = page({ installed: false, desktop: true });
  assert.match(c.ecCardHTML(), /data-ec="offer".*Nothing is taken from Docker Desktop/s);
  assert.deepEqual(c.asked, []);
  await click(c, "ecSetup");
  assert.deepEqual(c.asked, ["beside"]);
  c.busy = true;
  assert.equal(c.ecCardHTML(), "SETUP");
});

test("set up, it leads through copying, trying and removing; one that is used cannot be removed", async () => {
  const c = page({ ...here });
  assert.match(c.ecCardHTML(), /data-ec="move".*data-ec-open.*data-ec-use="1".*data-oe-remove/s);
  await click(c, "ecUse", "1");
  assert.deepEqual(c.asked, [["use", true], "ctxLoad", "dsLoad"]);
  c.OE.data.used = true;
  assert.match(c.ecCardHTML(), /Go back to Docker Desktop/);
  assert.doesNotMatch(c.ecCardHTML(), /data-oe-remove/);
  c.fails = "no";
  await click(c, "ecUse", "");
  assert.deepEqual(c.asked.filter((a) => a[0] === "toast"), [["toast", "Not changed", "no", "error"]]);
});

test("what the engine lacks is chosen; what stops and what cannot be copied is told", async () => {
  const c = page({ ...here });
  c.plan = plan();
  const opened = click(c, "ecOpen");
  assert.match(c.dialog(), /Looking at both engines/);
  await opened;
  assert.deepEqual([[...c.EC.images], [...c.EC.volumes]], [["postgres:16"], ["shop_db"]]);
  const html = c.dialog();
  assert.match(html, /data-ec-stops>.*<b>db, backup<\/b>/);
  assert.match(html, /a plugin of Docker keeps its data/);
  assert.match(html, /once is removed when it stops/);
  assert.match(html, /They are of web/);
  assert.match(html, /by-hand/);
  assert.match(html, /value="redis:7"  disabled/);
  pick(c, { ecPick: "volume" }, "shop_db", false);
  assert.doesNotMatch(c.dialog(), /data-ec-stops/);
  pick(c, { ecAll: "volume" }, "", true);
  assert.deepEqual([...c.EC.volumes].sort(), ["notes", "shop_db"]);
  pick(c, { ecAll: "image" }, "", true);
  assert.equal(c.ecSum().size, 420 + 1010, "layers shared by images are counted once");
  pick(c, { ecAll: "image" }, "", false);
  pick(c, { ecAll: "volume" }, "", false);
  assert.match(c.dialog(), /data-ec-go disabled/);
});

test("a volume of the engine is replaced only after a question", async () => {
  const c = page({ ...here });
  c.plan = plan();
  await click(c, "ecOpen");
  pick(c, { ecPick: "volume" }, "notes", true);
  c.yes = false;
  await click(c, "ecGo");
  assert.match(c.question, /Replace volumes.*notes/);
  assert.deepEqual(c.asked, []);
  c.yes = true;
  await click(c, "ecGo");
  assert.deepEqual(c.asked, [{ images: ["postgres:16"], volumes: ["shop_db", "notes"] }]);
  assert.equal(c.dialog(), "");
});

test("a disk with too little room refuses, an engine that is away is told", async () => {
  const c = page({ ...here });
  c.plan = { ...plan(), free: GB };
  await click(c, "ecOpen");
  assert.match(c.dialog(), /ec-warn" data-ec-room.*data-ec-go disabled/s);
  c.fails = "Docker Desktop does not run: start it first";
  await click(c, "ecOpen");
  assert.match(c.dialog(), /note error selectable">Docker Desktop does not run/);
});

test("the plan of a dialog closed meanwhile is not taken", async () => {
  const c = page({ ...here });
  c.plan = plan();
  const opened = click(c, "ecOpen");
  c.listeners.keydown({ key: "Escape", stopPropagation() {} });
  await opened;
  assert.equal(c.EC.plan, null);
  assert.equal(c.dialog(), "");
});

test("the copying is shown while it runs and afterwards, also in a page loaded meanwhile", async () => {
  const c = page({ ...here });
  c.last = { items: [{ name: "postgres:16", state: "done" }, { name: "shop_db", state: "doing" }], done: 3, total: 9, stopped: ["db"] };
  c.ecCardHTML();
  await settle();
  assert.match(c.ecCardHTML(), /ec-progress="runs".*1 of 2 copied.*shop_db.*3\/9.*started again afterwards: db/s);
  c.listeners["engine:copy"]({ over: true, items: [{ name: "a", state: "done" }, { name: "b<", state: "failed", error: "no room" }] });
  assert.match(c.ecCardHTML(), /ec-progress="over".*1 of 2 copied\. Copy again.*b&lt;<\/span>: no room/s);
  c.listeners["engine:copy"]({ over: true, items: [{ name: "a", state: "done" }] });
  assert.match(c.ecCardHTML(), /Everything you chose was copied: 1/);
});
