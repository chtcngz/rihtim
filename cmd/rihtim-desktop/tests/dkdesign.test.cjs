// Run with node --test cmd/rihtim-desktop/tests/dkdesign.test.cjs
// How the Docker screens are laid out: one place for each kind of button, columns that tell
// something, scales that can be compared, one language.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");
const src = read("docker.js");
const fnOf = (name) => { const i = src.indexOf(`function ${name}(`); assert.ok(i >= 0, name); return src.slice(i, src.indexOf("\n}\n", i) + 3); };

function screen(lang, dk = {}) {
  const bar = {};
  const ctx = vm.createContext({
    RIHTIM_SAVED: { language: lang }, window: { addEventListener() {}, runtime: { EventsOn() {} } }, document: { addEventListener() {} },
    IC: new Proxy({}, { get: (o, k) => `<i ${String(k)}>` }), $: (s) => (s === "#dk-toolbar" ? bar : null),
    esc: (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
    meter: (v, m) => `[${v}/${m}]`, bytes: (n) => `${n} B`, shortId: (s) => s.slice(0, 12), ago: (x) => `ago(${x})`,
    dkFilter: () => "", matches: () => true, objectsState: () => "", down: () => "", loadingNote: () => "", settingsToolbarHTML: () => "",
    volumeUsers: () => [], imageName: (im) => `${im.repository}:${im.tag}`,
    dk: { tab: "images", show: { containers: "all", images: "all", volumes: "all" }, containers: [], networks: [], objects: { images: [], volumes: [] }, ...dk },
  });
  for (const f of ["i18n-tr.js", "i18n.js", "dkmake.js"]) vm.runInContext(read(f), ctx);
  vm.runInContext("var usedNetworks = () => [];", ctx);
  for (const f of ["netSelectHTML", "renderToolbar", "imageRows", "imagesHTML", "volumesHTML", "networksHTML", "age", "imageAge", "statusText"]) vm.runInContext(fnOf(f), ctx);
  return { ctx, bar };
}

test("every toolbar: at most one button that makes something, what is seldom or removes behind ⋯", () => {
  for (const tab of ["containers", "images", "volumes", "networks", "builds"]) {
    const { ctx, bar } = screen("en", { tab });
    ctx.renderToolbar();
    assert.ok(!bar.innerHTML.includes("data-dk-prune"), `${tab}: a button that removes many is out in the open`);
    assert.ok(bar.innerHTML.trimEnd().endsWith("</button>") && bar.innerHTML.lastIndexOf("data-mk-tools") > bar.innerHTML.lastIndexOf('class="btn"'), `${tab}: ⋯ is last`);
    assert.equal(bar.innerHTML.split('class="btn"').length - 1, 1, tab);
    assert.match(ctx.toolsMenuHTML(tab), /class="pop-item[^"]*danger"[^>]*data-dk-prune/, tab);
  }
});

const image = { id: "sha256:0123456789abcdef", repository: "web", tag: "1", created: new Date(Date.now() - 3 * 86400e3).toISOString(), since: "", size: 10, unique: 5, containers: 2 };

test("an image tells its age however it was read", () => {
  const { ctx } = screen("en", { objects: { images: [image], volumes: [] } });
  assert.match(ctx.imagesHTML(), />3 d</);
  assert.equal(ctx.imageAge({ created: "", since: "2 days ago" }), "2 days ago");
});

test("a volume's driver takes a column only where one is not local", () => {
  const v = (driver) => ({ name: "data", driver, mountpoint: "/m", size: 1, links: 0 });
  assert.ok(!screen("en", { objects: { images: [], volumes: [v("local")] } }).ctx.volumesHTML().includes("Driver"));
  assert.ok(screen("en", { objects: { images: [], volumes: [v("local"), v("nfs")] } }).ctx.volumesHTML().includes("Driver"));
});

test("⋯ is the last button of every row, and remove is beside it", () => {
  const { ctx } = screen("en", { objects: { images: [image], volumes: [{ name: "data", driver: "local", size: 1, links: 0 }] }, networks: [{ id: "n1234567890123", name: "app", driver: "bridge", scope: "local" }] });
  for (const html of [ctx.imagesHTML(), ctx.volumesHTML(), ctx.networksHTML()]) {
    const icons = html.split("</tr>").at(-2).match(/<i \w+>/g);
    assert.deepEqual(icons.slice(-2), ["<i trash>", "<i more>"]);
  }
});

test("a pencil only edits: what connects, compares or watches has a sign of its own", () => {
  const { ctx } = screen("en");
  const html = ctx.containerMenuHTML({ id: "c", name: "web", state: "running" }) + ctx.networkMenuHTML({ id: "n", name: "app" });
  assert.ok(!html.includes("<i edit>"));
  assert.ok(/<i eye>|IC\.eye/.test(read("app.js").slice(read("app.js").indexOf("function paintWatch"))));
});

test("docker's own words for a container's state are said in the interface's language", () => {
  const en = screen("en").ctx, tr = screen("tr").ctx;
  for (const s of ["Up 34 minutes (healthy)", "Up About an hour", "Exited (0) 2 hours ago", "Up Less than a second (health: starting)", "Created", "Restarting (1) 5 seconds ago"]) assert.equal(en.statusText(s), s);
  assert.equal(tr.statusText("Up 34 minutes (healthy)"), "34 dakikadır açık (sağlıklı)");
  assert.equal(tr.statusText("Up About an hour"), "yaklaşık bir saattir açık");
  assert.equal(tr.statusText("Exited (0) 2 hours ago"), "2 saat önce çıktı (0)");
  assert.equal(tr.statusText("Up 3 days (Paused)"), "3 gündür açık (duraklatıldı)");
  assert.equal(tr.statusText("Something new"), "Something new");
});

test("counts follow the language: no English plural in Turkish", () => {
  const { ctx } = screen("tr", { objects: { images: [image], volumes: [] } });
  assert.match(ctx.imagesHTML(), /2 konteyner</);
});

test("no network says so, and a filter that hides them says that", () => {
  const { ctx } = screen("en", { networks: [] });
  assert.match(ctx.networksHTML(), /No networks\./);
  vm.runInContext("dkFilter = () => 'x'", ctx);
  assert.match(ctx.networksHTML(), /No network matches\./);
  assert.ok(!ctx.networksHTML().includes("<table"));
});

test("Settings: this computer's engine reached by its address is not a remote environment", () => {
  const settings = read("settings.js"), fn = (n) => settings.slice(settings.indexOf(`function ${n}(`), settings.indexOf("\n}\n", settings.indexOf(`function ${n}(`)) + 3);
  const html = (local) => {
    const ctx = vm.createContext({ __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), esc: String, ds: { data: null, edit: {} }, dk: { local }, dsIsRemote: () => true, domainsHTML: () => "[names]",
      registriesHTML: () => "[registries]", guardrailsHTML: () => "[guardrails]", CTX: { active: { name: "WSL", host: "tcp://127.0.0.1:2375", environment: "dev" } }, envBadgeClass: () => "", envBadgeLabel: () => "", IC: {} });
    vm.runInContext(fn("settingsHTML") + fn("settingsToolbarHTML"), ctx);
    assert.match(ctx.settingsToolbarHTML(), /WSL/); // the toolbar is drawn for both
    return ctx.settingsHTML();
  };
  assert.match(html(true), /this computer's engine by its address/);
  assert.ok(!/remote environment/.test(html(true)));
  assert.match(html(true), /\[names\]\[registries\]\[guardrails\]/);
  assert.match(html(false), /remote environment <b>WSL/);
});
