// Run with node --test cmd/rihtim-desktop/tests/ownengine.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const code = ["ownengine.js", "enginedisk.js"].map((f) => readFileSync(require.resolve(`../frontend/${f}`), "utf8")).join("\n");
const settle = () => new Promise((r) => setImmediate(r));

/** The file alone, with what it uses of the others. */
function page(data) {
  const asked = [], listeners = {}, painted = [];
  const on = (n, fn) => { const was = listeners[n]; listeners[n] = was ? (...a) => { const r = was(...a); return Promise.all([r, fn(...a)]); } : fn; };
  const c = vm.createContext({
    __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), esc: (s) => String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
    bytes: (n) => n + " B", meter: (a, b) => `<i class="meter">${a}/${b}</i>`, loadingNote: (t) => t, IC: { play: "" }, $: () => null,
    state: { view: "docker" }, dk: { tab: "overview" }, ds: { task: "" }, dsIsRemote: () => !!c.remote, dsRun: async (title, start) => { asked.push(title); await start(); },
    paintDocker: () => painted.push(1), paintSettings() {}, setBanner() {}, toast: (...a) => asked.push(["toast", ...a]), dkLoadInfo: async () => {}, askConfirm: async (title, text) => { c.question = title + " " + text; return c.yes; },
    setTimeout: (fn, ms) => { c.timer = { fn, ms }; return 1; }, clearTimeout() {}, console, Date, Math,
    document: { addEventListener: on, activeElement: null },
    window: { runtime: { EventsOn: on } },
    api: () => ({ OwnEngine: async () => c.data, SetUpOwnEngineFrom: async (anyway) => { asked.push("setup from" + (anyway ? " anyway" : "")); return c.file; }, UpdateOwnEngineFrom: async () => { asked.push("update from"); return c.file; }, UpdateOwnEngine: async () => { asked.push("update"); }, OwnEngineBack: async () => { asked.push("back"); }, SetUpOwnEngine: async (anyway) => { asked.push(anyway ? "setup anyway" : "setup"); }, SetUpOwnEngineBeside: async (anyway) => { asked.push(anyway ? "beside anyway" : "beside"); }, OwnEngineNap: async (n) => { asked.push("nap " + n); }, OwnEngineWay: async (w) => { asked.push("way " + w); }, CheckOwnEngineNetwork: async (h) => { asked.push("check " + h); return c.found; }, BackUpOwnEngine: async () => { asked.push("backup"); return c.chosen; }, ChooseOwnEngineBackup: async () => { asked.push("choose"); if (c.wrong) throw c.wrong; return c.file; }, RestoreOwnEngine: async (p) => { asked.push("restore " + p); return "1"; }, OwnEngineNotesRead: async () => { asked.push("read"); }, OwnEngineDrives: async () => c.drives, CompactOwnEngine: async () => { asked.push("compact"); }, MoveOwnEngine: async (to) => { asked.push("move " + to); }, RemoveOwnEngine: async () => { asked.push("remove"); }, DockerEngine: async (a) => { asked.push(a); } }),
  });
  vm.runInContext(code + "\nObject.assign(this, { OE, oeHTML, oeSetupHTML, oeLoad, oeTells, oeSettingsHTML, oeNewHTML, oeBannerHTML, oeAsleep, OE_CHANGE, OE_NET, OE_BY, OE_WHY, OE_STEPS, OE_JOBS, ED });", c);
  Object.assign(c, { data, asked, listeners, painted });
  return c;
}
const base = { installed: false, offer: false, begun: false, busy: false, status: {}, events: [], version: "29.10.2" };
const click = (c, key) => c.listeners.click({ target: { closest: (s) => (s.includes(`[data-${key.replace(/[A-Z]/g, (x) => "-" + x.toLowerCase())}]`) ? { dataset: { [key]: "" } } : null) } });

test("a computer with Docker Desktop, or an environment elsewhere, sees nothing of it", async () => {
  const c = page(base);
  await c.oeLoad();
  assert.equal(c.oeHTML("no answer"), "");
  assert.equal(c.oeTells(), false);
  const far = page({ ...base, offer: true });
  far.remote = true;
  await far.oeLoad();
  assert.equal(far.oeHTML("no answer"), "");
});

test("without Docker it is offered; nothing is set up until it is asked for", async () => {
  const c = page({ ...base, offer: true });
  await c.oeLoad();
  assert.equal(c.oeHTML(""), "", "Docker answers");
  assert.match(c.oeHTML("no answer"), /data-oe="offer".*There is no Docker on this computer/s);
  assert.equal(c.oeTells(), true);
  assert.deepEqual(c.asked, []);
  await click(c, "oeSetup");
  assert.deepEqual(c.asked, ["setup"]);
  c.data = { ...c.data, begun: true };
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /Go on with the setup/);
});

test("what is in the way is told before anything is set up", async () => {
  const f = (code, stops, anyway = stops) => ({ code, text: "<said>", stops, anyway });
  const c = page({ ...base, offer: true, found: [f("asks-admin", false)] });
  await c.oeLoad();
  assert.match(c.oeHTML("e"), /Set up Docker|data-oe-setup>/);
  assert.match(c.oeHTML("e"), /class="" data-oe-found="asks-admin".*administrator's password/s);
  c.data = { ...c.data, found: [f("wsl-policy", true), f("asks-admin", false)] };
  await c.oeLoad();
  let html = c.oeHTML("e");
  assert.match(html, /cannot be set up on this computer yet.*Nothing was installed.*class="stops" data-oe-found="wsl-policy" title="&lt;said>".*AllowWSL/s);
  assert.doesNotMatch(html, /data-oe-setup>/);
  assert.match(html, /data-oe-setup="anyway"/);
  await c.listeners.click({ target: { closest: () => ({ dataset: { oeSetup: "anyway" } }) } });
  assert.deepEqual(c.asked, ["setup anyway"]);
  c.data = { ...c.data, found: [f("wsl-policy", true), f("disk", true, false)] };
  await c.oeLoad();
  assert.doesNotMatch(c.oeHTML("e"), /data-oe-setup/, "a full disk is certain");
  c.data = { ...c.data, found: [] };
  await c.oeLoad();
  for (const [code, there] of [["blocked", true], ["network", false], ["windows", false]]) {
    c.listeners["engine:setup"]({ steps: [], problem: { code, text: "x" } });
    assert.equal(/data-oe-setup="anyway"/.test(c.oeHTML("e")), there, code);
  }
});

test("the setup shows each step, how much came, and why it stopped", async () => {
  const c = page({ ...base, offer: true });
  await c.oeLoad();
  const steps = Object.keys(c.OE_STEPS).map((id, i) => ({ id, state: i < 2 ? "done" : i === 2 ? "doing" : "todo", done: 5, total: 9 }));
  c.listeners["engine:setup"]({ steps });
  const html = c.oeHTML("no answer");
  assert.match(html, /data-oe="setup"/);
  assert.equal((html.match(/oe-step done/g) || []).length, 2);
  assert.match(html, /5\/9.*5 B \/ 9 B/s);
  assert.match(html, /You can go on working/);
  steps[2].state = "failed";
  c.listeners["engine:setup"]({ steps, problem: { code: "restart", text: "<b>words</b>" } });
  const stopped = c.oeHTML("no answer");
  assert.match(stopped, /data-oe-why="restart".*Restart the computer and open Rıhtım again/s);
  assert.match(stopped, /Try again/);
  assert.match(stopped, /&lt;b>words/);
});

test("one that is set up says why it does not run, with a way out", async () => {
  const at = "2026-12-27T10:00:00Z";
  const c = page({ ...base, installed: true, status: { state: "failed", problem: { code: "disk", text: "no space left on device", rows: ["a", "b"] } }, events: [{ at, kind: "crashed", code: "disk", text: "x" }, { at, kind: "started" }] });
  await c.oeLoad();
  let html = c.oeHTML("no answer");
  assert.match(html, /The disk is full\..*data-oe-start.*no space left on device\na\nb.*What happened.*Docker ended and was started again · .*The disk is full/s);
  c.data = { ...c.data, status: { state: "failed", problem: { code: "config", text: "x" } } };
  await c.oeLoad();
  assert.match(c.oeHTML("e"), /data-dk-tab="settings"/);
  c.data = { ...c.data, status: { state: "failed", problem: { code: "something-new", text: "x" } } };
  await c.oeLoad();
  assert.match(c.oeHTML("e"), /Docker stopped unexpectedly/);
  c.data = { ...c.data, status: { state: "stopped" } };
  await c.oeLoad();
  assert.match(c.oeHTML("e"), /data-oe="stopped"/);
  await click(c, "oeStart");
  assert.deepEqual(c.asked, ["Start Docker", "start"]);
  c.data = { ...c.data, status: { state: "starting", problem: { code: "wsl-stopped", text: "x" } } };
  await c.oeLoad();
  assert.match(c.oeHTML("e"), /being brought back.*WSL was shut down/s);
});

test("while Docker is away it is asked again, not all the time", async () => {
  const c = page({ ...base, offer: true });
  await c.oeLoad();
  c.oeHTML("e");
  const first = c.timer;
  assert.ok(first.ms > 1000, String(first.ms));
  c.oeHTML("e");
  assert.equal(c.timer, first, "one at a time");
});

test("every reason of the engine has its sentence", () => {
  const c = page(base), go = ["diagnose.go", "install.go", "disk.go", "check.go"].map((f) => readFileSync(require.resolve(`../../../internal/ownengine/${f}`), "utf8")).join("\n");
  const codes = [...go.matchAll(/^\t(?!Kind|Step)[A-Z]\w+ +(?:= )?= "([a-z-]+)"/gm)].map((m) => m[1]).filter((x) => !(x in c.OE_STEPS) || x === "wsl");
  assert.ok(codes.length > 12, codes.join());
  for (const code of codes) assert.ok(c.OE_WHY[code], code);
});

test("it is removed only after the question", async () => {
  const c = page({ ...base, installed: true, status: { state: "running" } });
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /data-oe-remove/);
  c.yes = false;
  await click(c, "oeRemove");
  await settle();
  assert.deepEqual(c.asked, []);
  c.yes = true;
  await click(c, "oeRemove");
  await settle();
  assert.deepEqual(c.asked, ["remove"]);
});

test("the card in the settings is read again when it is old, and drawn again only for something new", async () => {
  const c = page({ ...base, installed: true, events: [] });
  let drawn = 0;
  c.dk.tab = "settings"; c.paintSettings = () => { drawn++; };
  c.$ = (s) => (s === "#dk-inner" ? { contains: () => false } : null);
  await c.oeLoad();
  assert.equal(drawn, 1);
  c.timer = null;
  c.oeSettingsHTML();
  assert.equal(c.timer, null, "it has just been read");
  c.OE.at = 0;
  c.oeSettingsHTML();
  assert.ok(c.timer, "it is old");
  c.data = { ...c.data };
  await c.oeLoad();
  assert.equal(drawn, 1, "nothing new: what is being typed there stays");
  c.data = { ...c.data, events: [{ at: "2026-12-27T10:00:00Z", kind: "lost", code: "wsl-stopped" }] };
  await c.oeLoad();
  assert.equal(drawn, 2);
});

test("the settings tell how Docker reaches the network, and why it does not", async () => {
  const seen = { ok: true, ms: 12 }, no = { ok: false, ms: 6000, error: "i/o <timeout>" };
  const network = { way: "auto", byWindows: true, why: "vpn", vpn: ["Some VPN <1>"], roots: ["CN=Company"], newRoots: true };
  const c = page({ ...base, installed: true, status: { state: "running" }, network });
  await c.oeLoad();
  let html = c.oeSettingsHTML();
  assert.match(html, /data-oe-way="windows">A VPN is on.*Some VPN &lt;1>/s);
  assert.match(html, /Certificates taken from Windows: 1.*CN=Company/s);
  assert.match(html, /data-oe-restart/);
  assert.match(html, /value="auto" selected/);
  await c.listeners.change({ target: { id: "oe-ways", value: "windows", blur() {} } });
  c.listeners.input({ target: { id: "oe-host", value: "registry.company.example" } });
  c.found = { at: "2026-12-27T10:00:00Z", host: "registry.company.example", code: "certificate", names: seen, web: { ...seen, issuer: "CN=Company" }, engine: { direct: no, names: seen, web: no }, overlaps: ["172.17.0.0/16 = 172.16.0.0/12"] };
  await click(c, "oeCheck");
  await click(c, "oeRestart");
  assert.deepEqual(c.asked, ["way windows", "check registry.company.example", "Restart Docker", "restart"]);
  html = c.oeSettingsHTML();
  assert.match(html, /data-oe-check-code="certificate".*does not trust the certificate/s);
  assert.match(html, /certificate by CN=Company/);
  assert.match(html, /i\/o &lt;timeout>/);
  assert.match(html, /172\.17\.0\.0\/16 = 172\.16\.0\.0\/12/);
  assert.match(html, /value="registry\.company\.example"/);
  c.timer = null;
  c.dk.tab = "settings";
  await c.oeLoad();
  assert.ok(c.timer, "the way is looked at again for as long as it is shown");
  c.OE.timer = 0;
  c.data = { ...c.data, network: { way: "direct", byWindows: false } };
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /data-oe-way="direct">Docker uses its own way/);
  c.data = { ...c.data, network: undefined };
  await c.oeLoad();
  assert.doesNotMatch(c.oeSettingsHTML(), /data-oe="network"/, "it does not run");
});

test("every way and every fault the helper names has its sentence", () => {
  const c = page(base), go = readFileSync(require.resolve("../../../internal/ownengine/way.go"), "utf8");
  const of = (from) => { const at = go.indexOf(from); return [...go.slice(at, go.indexOf(")\n", at)).matchAll(/= "([a-z-]+)"/g)].map((m) => m[1]); };
  for (const x of of("NetworkOffline ")) assert.ok(c.OE_NET[x], x);
  for (const x of of("forProxy ")) assert.ok(c.OE_BY[x], x);
  assert.equal(of("NetworkOffline ").length, 5);
  assert.equal(of("forProxy ").length, 3);
});

// The button just pressed has the focus, and a card somebody is in is not drawn again.
test("a check of the network shows at once that it runs, in place of the one before", async () => {
  const old = { code: "", host: "registry-1.docker.io", at: "2026-12-27T12:00:00Z" };
  const c = page({ ...base, installed: true, network: { way: "auto", check: old } });
  await c.oeLoad();
  c.dk.tab = "settings";
  c.$ = (s) => (s === "#dk-inner" ? { contains: (e) => !!e } : null);
  c.document.activeElement = { blur: () => { c.document.activeElement = null; } };
  const shown = [];
  c.paintSettings = () => shown.push(c.oeSettingsHTML());
  let found;
  c.found = new Promise((r) => { found = r; });
  const done = click(c, "oeCheck");
  assert.match(shown.at(-1) || "", /Checking…/);
  assert.doesNotMatch(shown.at(-1), /data-oe-check-code/);
  found({ ...old, code: "offline", host: "x.example" });
  await done;
  assert.match(shown.at(-1), /data-oe-check-code="offline"/);
});

test("a newer Docker is offered, and put in only after the question", async () => {
  const c = page({ ...base, version: "28.5.2", installed: true, status: { state: "running" }, versions: { now: "28.5.2", to: "29.10.2", major: true } });
  await c.oeLoad();
  assert.match(c.oeNewHTML(), /Docker 29\.10\.2 is ready/);
  const html = c.oeSettingsHTML();
  assert.match(html, /data-oe-version="offer".*release-notes\/29\/.*data-oe-update/s);
  assert.doesNotMatch(html, /data-oe-back/);
  c.yes = false;
  await click(c, "oeUpdate");
  assert.match(c.question, /Update Docker to 29\.10\.2\?.*data is copied first/s);
  assert.deepEqual(c.asked, []);
  c.yes = true;
  // The question gives the focus back to the button; the steps are drawn all the same.
  const button = { blur: () => { c.document.activeElement = null; } };
  let drawn = 0;
  c.document.activeElement = button;
  c.dk.tab = "settings"; c.paintSettings = () => { drawn++; }; c.$ = (s) => (s === "#dk-inner" ? { contains: (x) => x === button } : null);
  await click(c, "oeUpdate");
  assert.deepEqual(c.asked, ["update"]);
  assert.ok(drawn > 0, "the steps are not drawn");
});

test("an update shows its steps in the settings while Docker runs, and everywhere once it is stopped", async () => {
  const c = page({ ...base, installed: true, busy: true, status: { state: "running" }, versions: { now: "28.5.2", to: "29.10.2" } });
  await c.oeLoad();
  c.listeners["engine:setup"]({ kind: "update", to: "29.10.2", steps: [{ id: "place", state: "done" }, { id: "keep", state: "doing", done: 3, total: 8 }] });
  assert.equal(c.oeHTML(""), "", "the containers stay on the screen");
  for (const html of [c.oeHTML("no answer"), c.oeSettingsHTML()]) assert.match(html, /being updated to 29\.10\.2.*beside the old one.*Copy Docker's data.*3\/8/s);
  c.state.view = "services";
  assert.match(c.oeBannerHTML(), /Docker is being updated/);
});

test("a version that did not work is told with why, and is not offered on the Docker screen again", async () => {
  const versions = { now: "29.10.2", to: "29.11.0", back: "29.10.1", refused: { version: "29.11.0", problem: { code: "crash", text: "no such <device>" } } };
  const c = page({ ...base, installed: true, status: { state: "running" }, versions });
  await c.oeLoad();
  assert.equal(c.oeNewHTML(), "");
  assert.match(c.oeSettingsHTML(), /29\.11\.0 did not work here, so 29\.10\.2 is back.*no such &lt;device>.*Try 29\.11\.0 again.*Go back to 29\.10\.1/s);
  c.yes = true;
  await click(c, "oeBack");
  assert.match(c.question, /Go back to Docker 29\.10\.1/);
  assert.deepEqual(c.asked, ["back"]);
  // The person went back: it is offered as before.
  c.data = { ...c.data, versions: { ...versions, refused: { version: "29.11.0" } } };
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /data-oe-version="offer"/);
  // Not even begun.
  c.data = { ...c.data, setup: { kind: "update", to: "29.11.0", steps: [], problem: { code: "disk", text: "1 GB" } } };
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /was not begun, nothing was changed.*The disk is full/s);
  c.data = { ...c.data, versions: { now: "29.11.0", back: "29.10.2" }, setup: { kind: "back", steps: [], problem: { code: "crash", text: "it stayed" } } };
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /data-oe-version="stayed".*it stayed.*data-oe-back/s);
});

test("an update that was cut short is finished without a question", async () => {
  const c = page({ ...base, installed: true, status: { state: "stopped" }, versions: { now: "28.5.2", to: "29.10.2", unfinished: true } });
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /data-oe="unfinished".*data-oe-update/s);
  await click(c, "oeUpdate");
  assert.equal(c.question, undefined);
  assert.deepEqual(c.asked, ["update"]);
});

test("every step of an update has its words", () => {
  const c = page(base), go = readFileSync(require.resolve("../../../internal/ownengine/update.go"), "utf8");
  for (const [, id] of go.matchAll(/^\tStep\w+ += "([a-z]+)"/gm)) assert.ok(c.OE_CHANGE[id], id);
});

const own = { ...base, installed: true, status: { state: "running", pid: 1 }, versions: { now: "29.10.2" } };

test("a backup is made only after the question, and shows its steps", async () => {
  const c = page(own);
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /data-oe="backup".*data-oe-save >.*data-oe-load >/s);
  await click(c, "oeSave");
  assert.deepEqual(c.asked, []);
  assert.match(c.question, /Docker stops.*passwords/s);
  c.yes = true;
  c.chosen = "";
  await click(c, "oeSave");
  assert.equal(c.OE.setup, null, "no file was chosen");
  c.data = { ...own, busy: true };
  await c.oeLoad();
  c.listeners["engine:setup"]({ kind: "backup", to: "D:\\x", steps: [{ id: "computer", state: "done" }, { id: "copy", state: "doing", done: 2, total: 9 }] });
  assert.match(c.oeSettingsHTML(), /being backed up.*Copy everything to the file.*2\/9/s);
  assert.doesNotMatch(c.oeSettingsHTML(), /being updated/);
  assert.match(c.oeHTML("no answer"), /being backed up/, "Docker is stopped meanwhile");
  c.state.view = "services";
  assert.match(c.oeBannerHTML(), /Docker is being backed up/);
});

test("a restore says what is in the file and what goes, and a file that is none asks nothing", async () => {
  const c = page(own);
  await c.oeLoad();
  c.wrong = "not a backup";
  await click(c, "oeLoad");
  assert.equal(c.question, undefined);
  assert.equal(c.asked.at(-1)[0], "toast");
  c.wrong = null;
  c.file = { path: "" };
  await click(c, "oeLoad");
  assert.equal(c.question, undefined, "none was chosen");
  c.file = { path: "D:\\b.tar.zst", made: "2026-12-30T10:00:00Z", docker: "29.10.2", containers: 3, images: 4, volumes: 5, data: 77 };
  await click(c, "oeLoad");
  assert.match(c.question, /Docker 29\.10\.2: 3 containers, 4 images, 5 volumes, 77 B.*is deleted/s);
  assert.ok(!c.asked.some((a) => String(a).startsWith("restore")), "not after Cancel");
  c.yes = true;
  await click(c, "oeLoad");
  assert.equal(c.asked.at(-1), "restore D:\\b.tar.zst");
});

test("why a backup or a restore did not work, and what did not start after it", async () => {
  const c = page({ ...own, setup: { kind: "backup", steps: [], problem: { code: "backup-large", text: "<4 GB>" } } });
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /The backup was not made\..*FAT32.*Docker runs as before.*&lt;4 GB>/s);
  assert.doesNotMatch(c.oeSettingsHTML(), /version was not changed|data-oe-version/);
  c.data = { ...own, setup: { kind: "restore", steps: [], problem: { code: "crash", text: "tar said no" } } };
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /was not restored.*still there.*tar said no/s);
  assert.doesNotMatch(c.oeSettingsHTML(), /stopped unexpectedly/);
  c.data = { ...own, setup: { kind: "restore", steps: [], notes: ["the container <web> does not start"] } };
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /data-oe-notes.*&lt;web>/s);
  c.data = own;
  await click(c, "oeRead");
  assert.equal(c.asked.at(-1), "read");
  assert.doesNotMatch(c.oeSettingsHTML(), /data-oe-notes/);
  c.data = { ...own, status: { state: "stopped" }, versions: { now: "29.10.2", unfinished: true, job: "restore" } };
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /data-oe="unfinished".*Restoring the backup was cut short.*data-oe-update/s);
  assert.match(c.oeSettingsHTML(), /data-oe-save disabled/, "there is nothing to read while it does not run");
});

test("every step and code of a backup has its words", () => {
  const c = page(base), go = readFileSync(require.resolve("../../../internal/ownengine/backup.go"), "utf8");
  const all = { ...c.OE_JOBS.backup.steps, ...c.OE_JOBS.restore.steps };
  for (const [, id] of go.matchAll(/^\tStep\w+ += "([a-z]+)"/gm)) assert.ok(all[id], id);
  for (const [, id] of go.matchAll(/^\t\w+ += "(backup[a-z-]*)" +\/\//gm)) assert.ok(c.OE_WHY[id], id);
});

test("how the last change went does not stand before what is so now", async () => {
  const setup = { kind: "back", steps: [], problem: { code: "crash", text: "it stayed" } };
  const c = page({ ...base, offer: true, setup });
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /data-oe="offer"/, "it was removed since");
  c.data = { ...base, installed: true, status: { state: "stopped" }, versions: { now: "29.10.2" }, setup };
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /data-oe="stopped"/);
  c.data = { ...c.data, versions: { now: "29.10.2", unfinished: true } };
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /data-oe="unfinished".*it stayed/s);
});

test("a Mac without Docker is told what to install, and a closed Docker Desktop is started", async () => {
  const c = page({ ...base, mac: "none" });
  await c.oeLoad();
  assert.equal(c.oeHTML(""), "", "Docker answers");
  const html = c.oeHTML("dial unix <sock>");
  assert.match(html, /data-oe="mac".*No Docker runs on this Mac.*docs\.docker\.com.*orbstack\.dev.*colima/s);
  assert.match(html, /<details class="oe-said" ><summary>What it said<\/summary><pre class="selectable">dial unix &lt;sock>/, "the raw words are folded");
  assert.doesNotMatch(html, /data-oe-start|data-oe-setup/);
  assert.equal(c.oeTells(), true);
  c.state.view = "home";
  assert.match(c.oeBannerHTML(), /No Docker runs on this Mac.*data-view="docker"/);

  c.data = { ...base, mac: "stopped" };
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /Docker Desktop is not running.*data-oe-start/s);
  await click(c, "oeStart");
  assert.ok(c.asked.includes("start"));
  c.remote = true;
  assert.equal(c.oeHTML("no answer"), "", "another computer's Docker");
});

test("a Docker that is out and not in this Rıhtım yet is told in the settings, with no button to update", async () => {
  const c = page({ ...base, installed: true, status: { state: "running" }, versions: { now: "29.10.2", out: "29.11.0" } });
  await c.oeLoad();
  const html = c.oeSettingsHTML();
  assert.match(html, /data-oe-out>Docker 29\.11\.0 is out.*with a newer version of Rıhtım.*release-notes\/29\/.*rihtim\/releases/s);
  assert.doesNotMatch(html, /data-oe-update/);
  assert.equal(c.oeNewHTML(), "", "nothing can be done about it there");
  c.data = { ...c.data, versions: { now: "29.10.2" } };
  await c.oeLoad();
  assert.doesNotMatch(c.oeSettingsHTML(), /data-oe-out/);
});

test("a disk without room is told of on the Docker screen, with what follows from it", async () => {
  const running = { ...base, installed: true, versions: { now: "29.10.2" } };
  let c = page({ ...running, status: { state: "running", full: true } });
  await c.oeLoad();
  assert.match(c.oeNewHTML(), /data-oe-full.*almost full.*no space left on device/s);
  c = page({ ...running, status: { state: "running" } });
  await c.oeLoad();
  assert.equal(c.oeNewHTML(), "");
  // One that WSL has to be ended for, which others use.
  c = page({ ...running, status: { state: "failed", problem: { code: "wsl-held", text: "it is in use: Ubuntu" } } });
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /WSL has to be closed once.*data-oe-start.*Ubuntu/s);
});

test("one that was closed for want of use is asleep, not broken, and opens by a button too", async () => {
  const c = page({ ...base, installed: true, status: { state: "asleep", pid: 7, napAfter: 15 }, events: [{ at: 1, kind: "asleep" }] });
  await c.oeLoad();
  const html = c.oeHTML("Rıhtım's Docker engine is asleep");
  assert.match(html, /data-oe="asleep".*Docker is asleep.*opens by itself.*data-oe-start/s);
  assert.doesNotMatch(html, /does not run|is stopped/);
  assert.match(c.oeSettingsHTML(), /Closed, as nobody used it/);
  assert.ok(c.oeAsleep("Error response from daemon: Rıhtım's Docker engine is asleep"));
  assert.ok(c.oeAsleep("Rıhtım'ın Docker motoru uykuda"));
  assert.ok(!c.oeAsleep("Rıhtım's Docker engine is stopped") && !c.oeAsleep(""));
});

test("when it closes is chosen in the settings", async () => {
  const c = page({ ...base, installed: true, status: { state: "running", pid: 7, napAfter: 60 } });
  await c.oeLoad();
  const options = () => [...c.oeSettingsHTML().matchAll(/<option value="(\d+)" (selected)?>/g)].map((m) => m[1] + (m[2] ? "*" : "")).join(" ");
  assert.equal(options(), "15 60* 0");
  c.data = { ...c.data, status: { state: "running", pid: 7, napAfter: 0 } };
  await c.oeLoad();
  assert.equal(options(), "15 60 0*");
  c.data = { ...c.data, status: { state: "running", pid: 7, napAfter: 5 } };
  await c.oeLoad();
  assert.equal(options(), "5* 15 60 0", "one that was set by hand");
  c.data = { ...c.data, status: { state: "stopped", pid: 0 } };
  await c.oeLoad();
  assert.equal(options(), "", "no helper answers");
  await c.listeners.change({ target: { id: "oe-nap", value: "60", blur() {} } });
  assert.ok(c.asked.includes("nap 60"));
});

const file = { name: "rihtim-docker-engine-29.10.2-windows-amd64.zip", url: "https://github.com/chtcngz/rihtim/releases/tag/v1.2.3" };

test("without internet it is set up from a file, whose name and page are told", async () => {
  const c = page({ ...base, offer: true, package: file });
  await c.oeLoad();
  assert.match(c.oeHTML("no answer"), /data-oe-file.*rihtim-docker-engine-29\.10\.2-windows-amd64\.zip.*data-open="https:\/\/github\.com\/chtcngz\/rihtim\/releases\/tag\/v1\.2\.3"/s);
  c.file = "";
  await click(c, "oeFile");
  assert.deepEqual(c.asked, ["setup from"]);
  assert.match(c.oeHTML("no answer"), /data-oe="offer"/, "none was chosen");
  c.listeners["engine:setup"]({ steps: [{ id: "computer", state: "done" }, { id: "package", state: "doing", done: 5, total: 9 }] });
  assert.match(c.oeHTML("no answer"), /data-oe-step="package".*Read the file.*nothing is downloaded.*5 B \/ 9 B/s);
});

test("a file that is of no use, and a computer without internet, lead to the file", async () => {
  const c = page({ ...base, offer: true, package: file });
  await c.oeLoad();
  const said = (code) => { c.OE.data.busy = false; c.listeners["engine:setup"]({ steps: [{ id: "package", state: "failed" }], problem: { code, text: "x" } }); return c.oeHTML("no answer"); };
  for (const code of ["package", "package-version"]) assert.match(said(code), /btn primary" data-oe-file.*data-oe-setup>Download it instead.*data-oe-package/s);
  assert.match(said("network"), /data-oe-setup>Try again.*data-oe-file.*data-oe-package/s);
  assert.doesNotMatch(said("restart"), /data-oe-file/);
  assert.match(said("blocked"), /data-oe-setup="anyway".*data-oe-file="anyway"/s);
  await c.listeners.click({ target: { closest: () => ({ dataset: { oeFile: "anyway" } }) } });
  assert.deepEqual(c.asked, ["setup from anyway"]);
});

test("an update comes from a file as well, after the same question", async () => {
  const c = page({ ...base, installed: true, package: file, versions: { now: "29.10.1", to: "29.10.2" }, status: { state: "running" } });
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), /data-oe-update .*data-oe-update-file.*rihtim-docker-engine/s);
  await click(c, "oeUpdateFile");
  assert.deepEqual(c.asked, [], "the question was answered with no");
  c.yes = true;
  c.file = "3";
  await click(c, "oeUpdateFile");
  assert.deepEqual(c.asked, ["update from"]);
});

test("beside Docker Desktop a setup without internet leads to the file too", async () => {
  const c = page({ ...base, desktop: true, package: file });
  await c.oeLoad();
  c.listeners["engine:setup"]({ steps: [{ id: "download", state: "failed" }], problem: { code: "network", text: "x" } });
  assert.match(c.oeSetupHTML(c.data), /data-oe-file/);
  c.file = "1";
  await click(c, "oeFile");
  assert.deepEqual(c.asked, ["setup from"]);
});

test("beside Docker Desktop it tells nothing of itself until Rıhtım is switched to it", async () => {
  const c = page({ ...base, installed: true, desktop: true, used: false });
  await c.oeLoad();
  assert.equal(c.oeTells(), false);
  assert.equal(c.oeHTML("no answer"), "");
  c.data = { ...c.data, used: true };
  await c.oeLoad();
  assert.equal(c.oeTells(), true);
});

test("a setup beside Docker Desktop that failed is tried again beside it", async () => {
  const c = page({ ...base, desktop: true });
  await c.oeLoad();
  await click(c, "oeSetup");
  await c.listeners.click({ target: { closest: () => ({ dataset: { oeSetup: "anyway" } }) } });
  assert.deepEqual(c.asked, ["beside", "beside anyway"]);
});

const onC = { ...base, installed: true, status: { state: "running" }, disk: { folder: "C:\\Rihtim\\engine\\disk", file: 80e9, used: 20e9, free: 5e9 } };

test("the disk's card tells what it takes and what Windows could have back", async () => {
  const c = page(onC);
  await c.oeLoad();
  const card = () => c.oeSettingsHTML();
  assert.match(card(), new RegExp(`data-oe="disk".*<b>${80e9} B</b> on C:, where ${5e9} B is free.*about ${60e9} B can be given back`, "s"));
  c.data = { ...onC, disk: { ...onC.disk, used: 79.9e9 } };
  await c.oeLoad();
  assert.match(card(), /nearly all of that.*data-ed-compact disabled/s);
  c.data = { ...onC, disk: { ...onC.disk, used: 0 } };
  await c.oeLoad();
  assert.doesNotMatch(card(), /can be given back|nearly all|data-ed-compact disabled/, "nobody knows how much");
  c.data = { ...onC, disk: undefined };
  await c.oeLoad();
  assert.doesNotMatch(card(), /data-oe="disk"/);
});

test("room is given back only after the question, and it is told how much", async () => {
  const c = page(onC);
  await c.oeLoad();
  c.yes = false;
  await click(c, "edCompact");
  assert.deepEqual(c.asked, []);
  assert.match(c.question, /every container.*All of WSL is closed/s);
  c.yes = true;
  await click(c, "edCompact");
  assert.deepEqual(c.asked, ["compact"]);
  c.data = { ...onC, busy: true };
  await c.oeLoad();
  const steps = [{ id: "close", state: "done" }, { id: "compact", state: "doing", done: 3, total: 9 }];
  c.listeners["engine:setup"]({ kind: "compact", steps });
  assert.match(c.oeSettingsHTML(), /Unused room is being given back.*3\/9/s);
  assert.equal((c.oeSettingsHTML().match(/data-oe-step="compact"/g) || []).length, 1, "the steps are there once");
  assert.match(c.oeHTML("no answer"), /data-oe-step="compact"/, "Docker is stopped meanwhile");
  steps[1].state = "done";
  c.listeners["engine:setup"]({ kind: "compact", steps, freed: 6e9 });
  c.data = onC;
  await c.oeLoad();
  assert.match(c.oeSettingsHTML(), new RegExp(`Windows got ${6e9} B back`));
});

test("it is moved to the drive that is chosen; the one with the most room comes first", async () => {
  const c = page(onC);
  await c.oeLoad();
  c.drives = [{ root: "C:\\", free: 5e9, here: true }];
  await click(c, "edMove");
  assert.match(c.oeSettingsHTML(), /data-ed-none/);
  c.ED.drives = null;
  c.drives.push({ root: "D:\\", free: 1e9 }, { root: "E:\\", free: 9e9 });
  await click(c, "edMove");
  assert.match(c.oeSettingsHTML(), /value="D:\\" .*value="E:\\" selected/s);
  assert.doesNotMatch(c.oeSettingsHTML(), /value="C:/);
  c.yes = true;
  await click(c, "edGo");
  assert.deepEqual(c.asked, ["move E:\\"]);
  assert.match(c.question, /always connected/);
});

test("work on the disk that failed tells why in its own card, and a full disk has the way out at hand", async () => {
  const c = page({ ...onC, setup: { kind: "move", to: "D:\\", steps: [], problem: { code: "wsl-others", text: "running in WSL: Ubuntu" } } });
  await c.oeLoad();
  const html = c.oeSettingsHTML();
  assert.match(html, /data-ed-why="wsl-others".*was not moved.*close them, then try again.*running in WSL: Ubuntu/s);
  assert.doesNotMatch(html, /version was not changed|backup was not/i);
  const full = page({ ...onC, status: { state: "failed", problem: { code: "disk", text: "x" } } });
  await full.oeLoad();
  assert.match(full.oeHTML("no answer"), /data-oe="failed".*data-ed-move/s);
});
