// Run with node --test cmd/rihtim-desktop/tests/snapshots.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const { I18N_TR } = require("../frontend/i18n-tr.js");
const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8");

// The window's side with an api() that notes the calls and a developer who answers the questions.
function screen({ answers = [], api = {}, workspace = {} } = {}) {
  const calls = [], asked = [], toasts = [], heard = {};
  const ctx = vm.createContext({
    state: { view: "tools", tasks: [], workspace: { root: "/w", project: "shop", ...workspace } }, LANG: "tr", confirmOpen: null,
    document: { querySelector: () => null },
    on: (name, fn) => { heard[name] = fn; },
    __: (s, ...a) => (I18N_TR[s] || s).replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
    esc: (s) => String(s ?? "").replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll('"', "&quot;"),
    bytes: (n) => n + " B", toast: (...a) => toasts.push(a), renderWorkspaceSwitcher: () => {},
    labError: (e) => String((e && e.message) || e),
    askConfirm: async (title, text, opts) => { asked.push({ title, text, opts }); return answers.shift(); },
    openWorkspace: (root) => calls.push(["open", root]),
    api: () => new Proxy({}, { get: (_, name) => async (...args) => { calls.push([name, ...args]); return api[name] ? api[name](...args) : undefined; } }),
  });
  vm.runInContext(read("snapshots.js") + "\nObject.assign(this, { SNAP, SNAP_TITLES });", ctx);
  return { ctx, calls, asked, toasts, heard, plain: () => JSON.parse(JSON.stringify(calls)) };
}
const shot = (more) => ({ ID: "a1", Created: "2026-12-23T10:00:00Z", Note: "<b>note</b>", Project: "shop", Data: true, Packed: 5,
  Files: { "rihtim.yaml": "x", ".env": "y" }, Volumes: [{ Name: "shop_pg", Tree: { Bytes: 7 } }, { Name: "shop_x", Tree: { Bytes: 3 } }], Outside: null, ...more });
const view = (more) => ({ List: [shot()], Task: "", Title: "", Interrupted: null, Variant: false, Made: "", ...more });

test("the list tells what a snapshot holds, and what it does not", () => {
  const { ctx } = screen();
  const html = ctx.snapHTML(view({ List: [shot({ Outside: [{ Service: "db", Type: "bind", Source: "/src<i>", Path: "/src" }] }), shot({ ID: "b2", Note: "", Safety: true, Data: false, Volumes: null }), { ID: "c3", Broken: true }] }));
  assert.match(html, /&lt;b>note&lt;\/b>/);
  assert.match(html, /2 birim, 10 B/);
  assert.match(html, /\/src&lt;i> \(db\)/);
  assert.match(html, /geri yükleme öncesi/);
  assert.match(html, /yalnızca ayarlar/);
  const broken = html.slice(html.indexOf('data-snap="c3"'));
  assert.match(broken, /data-snap-do="delete"/);
  assert.doesNotMatch(broken, /data-snap-do="restore"/);
  assert.doesNotMatch(html, /<b>note|<i>|undefined|NaN/);
  assert.match(ctx.snapHTML(view({ List: null })), /Henüz anlık kayıt yok/);
  assert.doesNotMatch(ctx.snapHTML(view({ Variant: true })), /data-snap-take/);
});

test("nothing else can be started while one runs or a restore is left halfway", () => {
  const { ctx } = screen();
  ctx.state.tasks = [{ id: "t1", title: "Restore a snapshot", label: "Anlık kaydı geri yükle" }];
  const running = ctx.snapHTML(view({ Task: "t1", Title: "Restore a snapshot" }));
  assert.match(running, /Anlık kaydı geri yükle/);
  assert.match(running, /data-snap-cancel/);
  assert.match(running, /data-snap-do="restore" disabled/);
  assert.doesNotMatch(running, /data-snap-take/);
  // A recovery has no cancel: stopping it would only leave things halfway again.
  assert.doesNotMatch(ctx.snapHTML(view({ Task: "t2", Title: "Bring back the data from before the restore" })), /data-snap-cancel/);
  const cut = ctx.snapHTML(view({ Interrupted: "2026-12-23T10:00:00Z" }));
  assert.match(cut, /data-snap-recover/);
  assert.match(cut, /data-snap-take disabled/);
  assert.match(cut, /data-snap-do="delete" disabled/);
});

test("the progress names the step, and stays within its total", () => {
  const { ctx } = screen();
  const half = ctx.snapProgress({ Phase: "unpack", Volume: "shop_pg", Done: 5, Total: 10 });
  assert.match(half, /shop_pg açılıyor/);
  assert.match(half, /width:50%/);
  assert.match(ctx.snapProgress({ Phase: "archive", Volume: "v", Done: 30, Total: 10 }), /width:100%/);
  assert.doesNotMatch(ctx.snapProgress({ Phase: "swap", Volume: "v", Done: 0, Total: 0 }), /NaN|progressbar/);
  assert.match(ctx.snapProgress({ Phase: "files", Volume: "" }), /Ayar dosyaları/);
  assert.match(ctx.snapProgress(null), /spinner/);
});

test("the restore dialog lists all that is replaced and asks for the project's name", () => {
  const { ctx } = screen();
  const html = ctx.snapRestoreHTML(shot());
  for (const s of ["rihtim.yaml", ".env", "shop_pg", "shop_x", "&lt;b>note"]) assert.ok(html.includes(s), s);
  assert.match(html, /data-snap-go disabled/);
  assert.match(html, /güvenlik kaydı/);
  assert.match(ctx.snapRestoreHTML(shot({ Data: false, Volumes: [] })), /veri olduğu gibi kalır/);
});

test("an interrupted restore is asked about once, and brought back on yes", async () => {
  const s = screen({ answers: [false, true], workspace: { interrupted: true } });
  await s.ctx.snapAsk();
  await s.ctx.snapAsk();
  assert.equal(s.asked.length, 1);
  assert.deepEqual(s.plain(), []);
  s.ctx.SNAP.asked.clear(); // opened again
  await s.ctx.snapAsk();
  assert.deepEqual(s.plain(), [["RecoverRestore", "/w", false]]);
  const none = screen();
  await none.ctx.snapAsk();
  assert.equal(none.asked.length, 0);
});

test("on another Docker engine the recovery goes on only when told to", async () => {
  const api = { RecoverRestore: (_, any) => { if (!any) throw "other-engine"; } };
  const no = screen({ api, answers: [false] });
  await no.ctx.snapRecover("/w");
  assert.deepEqual(no.plain(), [["RecoverRestore", "/w", false]]);
  const yes = screen({ api, answers: [true] });
  await yes.ctx.snapRecover("/w");
  assert.deepEqual(yes.plain().at(-1), ["RecoverRestore", "/w", true]);
  await assert.rejects(screen({ api: { RecoverRestore: () => { throw Error("no Docker"); } } }).ctx.snapRecover("/w"), /no Docker/);
});

test("closing under a restore says why, and quits only on yes", async () => {
  const s = screen({ answers: [false, true, true] });
  s.ctx.snapListen();
  await s.heard["snapshot:quit"]({ restore: true, recover: false });
  assert.match(s.asked[0].text, /veri yarıda kalır/);
  assert.deepEqual(s.plain(), []);
  await s.heard["snapshot:quit"]({ restore: true, recover: false });
  assert.deepEqual(s.plain(), [["StopSnapshotAndQuit"]]);
  await s.heard["snapshot:quit"]({ restore: false, recover: true });
  assert.equal(s.asked[2].opts.danger, false);
  assert.match(s.asked[2].opts.ok, /Bitince kapat/);
});

test("the question about closing goes with the operation it is about", async () => {
  const s = screen();
  let answer;
  s.ctx.askConfirm = () => new Promise((r) => { answer = r; s.ctx.confirmOpen = { done: r }; });
  const asking = s.ctx.snapQuit({ restore: true });
  await s.ctx.snapTaskDone({ id: "t1", title: "Restore a snapshot" });
  await asking;
  assert.ok(answer);
  assert.deepEqual(s.plain(), []);
});

test("a restore that failed is asked about again, and a copy is offered to be opened", async () => {
  const s = screen({ answers: [true], api: { Snapshots: () => ({ Made: "/new" }) } });
  s.ctx.SNAP.asked.add("/w");
  await s.ctx.snapTaskDone({ id: "t0", title: "Start db", error: "x" });
  assert.equal(s.ctx.SNAP.asked.size, 1);
  await s.ctx.snapTaskDone({ id: "t1", title: "Restore a snapshot", error: "x" });
  assert.equal(s.ctx.SNAP.asked.size, 0);
  await s.ctx.snapTaskDone({ id: "t2", title: "Open a snapshot as a new workspace" });
  assert.deepEqual(s.plain().at(-1), ["open", "/new"]);
});

test("the titles are the Go side's", () => {
  const go = readFileSync(require.resolve("../snapshots.go"), "utf8");
  for (const title of screen().ctx.SNAP_TITLES) assert.ok(go.includes(JSON.stringify(title)), title);
});

const backup = (more) => ({ ID: "20261224-100000.000-db", Created: "2026-12-24T10:00:00Z", Service: "db<i>", Container: "shop-db-1", Kind: "postgres",
  Files: [{ Name: "1-a.dump", Database: "a<b>", Bytes: 4 }, { Name: "2-b.dump", Database: "b", Bytes: 6 }], Restore: ['docker cp "/x" c:/tmp/1', "docker exec <c>"], ...more });

test("a running database has a backup of its own, told apart from a snapshot", () => {
  const { ctx } = screen();
  const none = ctx.snapHTML(view());
  assert.match(none, /çalışan bir PostgreSQL ya da Redis yok/);
  assert.doesNotMatch(none, /data-snap-backup|Veritabanı yedekleri/);
  const dbs = [{ ID: "c1", Name: "shop-db-1", Service: "db", Kind: "postgres" }, { ID: "c2", Name: "shop-r-1", Service: "r", Kind: "redis" }, { ID: "c3", Name: "shop-r-2", Service: "r", Kind: "redis" }];
  ctx.SNAP.db = "c2";
  const html = ctx.snapHTML(view({ Databases: dbs, Backups: [backup(), { ID: "broken", Broken: true }] }));
  assert.match(html, /hiçbir servisi durdurmadan/);
  assert.match(html, /value="c1" >db · PostgreSQL/);
  assert.match(html, /value="c2" selected>r \(shop-r-1\) · Redis/);
  assert.match(html, /Veritabanları: a&lt;b>, b · diskte 10 B|Veritabanları: a&lt;b>, b · 10 B/);
  const broken = html.slice(html.indexOf('data-backup="broken"'));
  assert.match(broken, /data-backup-do="delete"/);
  assert.doesNotMatch(broken, /data-backup-do="how"/);
  assert.doesNotMatch(html, /db<i>|a<b>|undefined|NaN/);
  assert.match(ctx.snapHTML(view({ Databases: dbs, Interrupted: "2026-12-23T10:00:00Z" })), /data-snap-backup disabled/);
  const running = ctx.snapHTML(view({ Databases: dbs, Backups: [backup()], Task: "t1", Title: "Back up a running database" }));
  assert.match(running, /Servisler çalışmaya devam eder/);
  assert.match(running, /data-backup-do="delete" disabled/);
  assert.doesNotMatch(running, /data-snap-backup/);
  assert.match(ctx.snapProgress({ Phase: "dump", Volume: "db / a", Done: 5, Total: 0 }), /db \/ a yedekleniyor[^]*5 B/);
});

test("how a backup is loaded is told with commands to copy", async () => {
  const { ctx } = screen();
  let form, copied;
  ctx.dkForm = (f) => { form = f; };
  ctx.navigator = { clipboard: { writeText: async (s) => { copied = s; } } };
  ctx.snapHow(backup());
  assert.match(form.fields[0].html, /docker exec &lt;c>/);
  assert.match(form.intro, /_restored/);
  await form.submit();
  assert.equal(copied, 'docker cp "/x" c:/tmp/1\ndocker exec <c>');
  ctx.snapHow(backup({ Kind: "redis" }));
  assert.match(form.intro, /ikinci bir Redis/);
});

test("closing under a backup says that the services keep running", async () => {
  const s = screen({ answers: [true] });
  await s.ctx.snapQuit({ backup: true });
  assert.match(s.asked[0].text, /yedek yarım kalır[^]*çalışmaya devam eder/);
  assert.deepEqual(s.plain(), [["StopSnapshotAndQuit"]]);
});

test("the backup button backs the chosen database up, and shows no task id", async () => {
  const { ctx, plain } = screen({ api: { Snapshots: () => view(), BackUpDatabase: () => "t6" } });
  const parts = { "[data-snap-db]": { value: "c2" }, "[data-snap-backup]": {} };
  const panel = { querySelector: (q) => parts[q] || null };
  let shown;
  await ctx.snapView({ panel, root: "/w", live: () => true, run: async (fn) => { shown = await fn(); } });
  await parts["[data-snap-backup]"].onclick();
  assert.deepEqual(plain().at(-1), ["BackUpDatabase", "/w", "c2"]);
  assert.equal(shown, undefined);
});

test("the snapshots stay within reach when the settings do not read", () => {
  const lab = read("lab.js");
  const draw = lab.slice(lab.indexOf("async function renderLab"));
  assert.ok(draw.indexOf('tab === "snap"') < draw.indexOf("if (failed)"));
  assert.ok(read("index.html").includes('src="snapshots.js"'));
});
