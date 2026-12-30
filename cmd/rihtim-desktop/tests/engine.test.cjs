// Run with node --test cmd/rihtim-desktop/tests/engine.test.cjs
// Rıhtım without a workspace: Docker's containers in the sidebar, their page, the search, and a running
// project made a workspace (engine.js, with the scripts it is loaded beside).
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");
const plain = (v) => JSON.parse(JSON.stringify(v));

function screen({ api = {}, containers = [], workspace = { root: "", error: "no workspace is open" }, workspaces = [], os = "linux", store = {} } = {}) {
  const calls = [], elements = {}, listeners = {};
  const recorded = new Proxy(api, { get: (o, name) => async (...a) => { calls.push([name, ...a]); return o[name] ? o[name](...a) : undefined; } });
  const add = (name, cb) => (listeners[name] = listeners[name] || []).push(cb);
  const ctx = vm.createContext({
    window: { addEventListener() {}, go: { main: { App: recorded } }, runtime: { EventsOn() {} }, getSelection: () => "", innerWidth: 1000, innerHeight: 800 },
    document: { addEventListener: add, removeEventListener() {}, querySelector: (s) => elements[s] || null, querySelectorAll: () => [], documentElement: { dataset: { os } }, body: {} },
    localStorage: { getItem: (k) => store[k] ?? null, setItem: (k, v) => { store[k] = String(v); } },
    navigator: { platform: "Linux", userAgent: "" }, setTimeout, clearTimeout, setInterval() {}, clearInterval() {}, requestAnimationFrame() {}, ResizeObserver: class {}, console,
  });
  for (const f of ["i18n-tr.js", "i18n.js", "keymap.js", "app.js", "docker.js", "logsearch.js", "dkmake.js", "contexts.js", "server.js", "terminal.js", "explorer.js", "panels.js", "engine.js", "goto.js"]) vm.runInContext(read(f), ctx, { filename: f });
  ctx.given = { containers, workspace, workspaces };
  vm.runInContext("Object.assign(state, { workspace: given.workspace, workspaces: given.workspaces }); dk.containers = given.containers; this.state = state; this.dk = dk; this.EN = EN;", ctx);
  // The screens themselves are painted in the real app; here only where they lead is looked at.
  vm.runInContext("render = () => enEnter(); paintDocker = () => {}; dkPoll = async () => {};", ctx);
  return { ctx, calls, elements, listeners, store, run: (code) => vm.runInContext(code, ctx) };
}

const box = (over) => ({ id: "id-" + over.name, image: "nginx:alpine", state: "running", status: "Up 5 minutes", project: "", service: "", networks: [], ports: [], labels: {}, ...over });
const shop = (service, over) => box({ name: `shop-${service}-1`, service, project: "shop", networks: ["shop_default"], ...over });
const composed = (folder, files) => ({ labels: { "com.docker.compose.project.working_dir": folder, "com.docker.compose.project.config_files": files } });

test("without a workspace the first screen is Docker's containers; a workspace that fails still says why", () => {
  const { ctx, run } = screen();
  run("enEnter()");
  assert.deepEqual([ctx.state.view, ctx.dk.tab], ["docker", "containers"]);
  const broken = screen({ workspace: { root: "/w", error: "rihtim.yaml: line 3" } });
  broken.run("enEnter()");
  assert.equal(broken.ctx.state.view, "welcome");
  assert.equal(screen({ workspace: null }).run("enOn()"), false); // not read yet
});

test("the sidebar lists the containers by compose project, the standalone ones last", () => {
  const { run } = screen({ containers: [box({ name: "alone" }), shop("web"), shop("db"), box({ name: "blog-web-1", service: "web", project: "blog" })] });
  const html = run('enSidebarHTML("")');
  const at = ['data-en-project="blog"', 'data-en-project="shop"', 'data-en-open="id-shop-db-1"', 'data-en-open="id-shop-web-1"', "Standalone containers", 'data-en-open="id-alone"'].map((x) => html.indexOf(x));
  assert.ok(at.every((x) => x >= 0), at.join());
  assert.deepEqual(at, [...at].sort((a, b) => a - b));
});

test("a project with nothing running starts folded, and unfolds when it is asked to or searched in", () => {
  const old = shop("web", { state: "exited", status: "Exited (0) 3 days ago" });
  const s = screen({ containers: [old] });
  assert.ok(!s.run('enSidebarHTML("")').includes("data-en-open"));
  assert.ok(s.run('enSidebarHTML("web")').includes("data-en-open"));
  s.store["rihtim.folded."] = JSON.stringify(["open:engine:shop"]);
  assert.ok(s.run('enSidebarHTML("")').includes("data-en-open"));
  const live = screen({ containers: [shop("web")], store: { "rihtim.folded.": JSON.stringify(["engine:shop"]) } });
  assert.ok(!live.run('enSidebarHTML("")').includes("data-en-open"));
});

test("the filter finds by name, image and network, and says when nothing matches", () => {
  const { run } = screen({ containers: [shop("db", { image: "postgres:16" }), box({ name: "alone", networks: ["bridge"] })] });
  assert.ok(run('enSidebarHTML("postgres")').includes("shop-db-1") && !run('enSidebarHTML("postgres")').includes("alone"));
  assert.ok(run('enSidebarHTML("bridge")').includes("alone"));
  assert.match(run('enSidebarHTML("zzz")'), /No matching container/);
});

test("names from Docker are escaped", () => {
  const bad = '"><img src=x onerror=1>';
  const { run } = screen({ containers: [shop("db", { service: bad, project: bad, networks: [bad] })] });
  assert.ok(!run('enSidebarHTML("")').includes("<img"));
  assert.ok(!run("enHeadHTML(dk.containers[0])").includes("<img"));
});

test("Docker that does not answer is not told as an engine without containers", () => {
  const { ctx, run } = screen();
  assert.equal(run("enSummary()"), "no containers");
  ctx.dk.error = "connection refused";
  assert.equal(run("enSummary()"), "Docker does not answer");
  assert.match(run('enSidebarHTML("")'), /connection refused/);
});

test("the count leaves out jobs that did their work", () => {
  const { run } = screen({ containers: [shop("web"), shop("db", { state: "exited", status: "Exited (1) 1 minute ago" }), shop("migrate", { state: "exited", status: "Exited (0) 1 minute ago" })] });
  assert.equal(run("enSummary()"), "1/2 containers running");
});

test("a container's page follows it when it is made again under its name", () => {
  const { ctx, run } = screen({ containers: [shop("web")] });
  run('enOpen("id-shop-web-1", "terminal")');
  assert.deepEqual([ctx.state.view, run("enTab()")], ["container", "terminal"]);
  ctx.dk.containers = [shop("web", { id: "another" }), shop("db")];
  assert.equal(run("enContainer().id"), "another");
  ctx.dk.containers = [shop("db")];
  assert.equal(run("enContainer()"), undefined);
});

test("the page's log and a dialog's log get their own lines; leaving the page ends its log", () => {
  const { ctx, calls, run } = screen({ containers: [shop("web")] });
  run('state.view = "container"; enStartLog({ id: "a", name: "a" }); dk.log = { ...EN.log, box: "dk-log", id: "dialog", lines: [] };');
  const id = ctx.EN.log.id;
  run(`onDkLogBatch({ id: "${id}", lines: [{ src: "a", line: "2026-01-01T00:00:00Z page" }] }); onDkLogBatch({ id: "dialog", lines: [{ src: "a", line: "2026-01-01T00:00:00Z dialog" }] });`);
  assert.deepEqual([plain(ctx.EN.log.lines).map((l) => l.text), plain(ctx.dk.log.lines).map((l) => l.text)], [["page"], ["dialog"]]);
  run('state.view = "docker"; enEnter()');
  assert.equal(ctx.EN.log, null);
  assert.deepEqual(calls.filter((c) => c[0] === "StopLogs"), [["StopLogs", id]]);
});

test("Containers shows one network's containers only", () => {
  const { ctx, run } = screen({ containers: [shop("web"), box({ name: "alone", networks: ["bridge"] })] });
  run("dkLoadImageMeta = () => {}; dkFilter = () => ''");
  assert.ok(run("containersHTML()").includes('data-dk-detail="id-alone"'));
  ctx.dk.net = "shop_default";
  const html = run("containersHTML()");
  assert.ok(html.includes('data-dk-detail="id-shop-web-1"') && !html.includes('data-dk-detail="id-alone"'));
  assert.match(run("netSelectHTML()"), /value="shop_default" selected/);
});

test("the search finds containers first, then what can be done to them", () => {
  const { run } = screen({ containers: [shop("web", { ports: [{ public: 18080, private: 80, protocol: "tcp" }] }), shop("db", { explorerType: "postgres" })] });
  const found = (q) => plain(run(`enRank(enJumpItems(${JSON.stringify(q)}), ${JSON.stringify(q)})`)).map((x) => x.label);
  assert.deepEqual(found(""), ["db", "web", "shop"]);
  assert.equal(found("db")[0], "db");
  assert.equal(found("db term")[0], "db: Terminal");
  assert.equal(found("db datacc")[0], "db: Open datacc");
  assert.equal(found("18080")[0], "web");
  assert.ok(!found("a").some((l) => ["Configuration", "Find in Files", "Update all"].includes(l))); // a workspace's
  assert.deepEqual(found("qqqq"), []);
});

test("a stopped container offers its start, not its terminal", () => {
  const { run } = screen({ containers: [shop("db", { state: "exited", status: "Exited (1) 1 minute ago" })] });
  const labels = plain(run('enJumpItems("db")')).map((x) => x.label);
  assert.ok(labels.includes("db: Start") && !labels.includes("db: Terminal") && !labels.includes("db: Stop"));
});

test("where a project was started from: its folder and files, nothing where they are not on this computer", () => {
  const of = (c, local = true, host = "localhost") => { const s = screen({ containers: [shop("web", c)] }); Object.assign(s.ctx.dk, { local, hostAddress: host }); return plain(s.run('enSource("shop")')); };
  assert.deepEqual(of(composed("/p/shop", "/p/shop/a.yml,/p/shop/sub/b.yml")), { folder: "/p/shop", files: ["/p/shop/a.yml", "/p/shop/sub/b.yml"] });
  const none = { folder: "", files: [] };
  assert.deepEqual(of({}), none);
  assert.deepEqual(of(composed("/p/shop", "-")), none);            // piped in
  assert.deepEqual(of(composed("/p/shop", "/p/shop/a.yml"), false, "10.0.0.5"), none); // another computer's engine
  assert.equal(of(composed("/p/shop", "/p/shop/a.yml"), true, "127.0.0.1").folder, "/p/shop"); // an engine in WSL
});

test("compose files are named relative to the project, in Windows whatever the case", () => {
  const { run } = screen();
  assert.equal(run('enRelative("/p/shop/sub/b.yml", "/p/shop")'), "sub/b.yml");
  assert.equal(run('enRelative("/p/shop2/b.yml", "/p/shop")'), "");
  assert.equal(run(String.raw`enRelative("C:\\Work\\Shop\\sub\\b.yml", "c:\\work\\shop")`), "sub/b.yml");
  assert.equal(run('enSamePath("/p/Shop", "/p/shop")'), false);
  assert.equal(run(String.raw`enSamePath("C:\\Work\\Shop\\", "c:/work/shop")`), true);
});

const detected = { path: "/p/shop", target: "/home/me/shop", zip: false, detection: { projectDir: "/p/shop", name: "folder-name", candidates: [{ path: "docker-compose.yml", selected: true }] } };

test("a running project is opened from its own folder, under its own name, with the files it runs with", async () => {
  const { ctx, run } = screen({ containers: [shop("web", composed("/p/shop", "/p/shop/docker-compose.yml,/p/shop/dev.yml"))],
    api: { InspectImport: () => structuredClone(detected), CheckSwitch: () => { throw new Error("no rihtim.yaml"); } } });
  run("replan = () => {}");
  await run('enAdopt("shop")');
  const imp = plain(ctx.state.imp);
  assert.deepEqual([ctx.state.view, imp.mode, imp.opts.name, imp.opts.source, imp.opts.files], ["import", "link", "shop", "/p/shop", ["docker-compose.yml", "dev.yml"]]);
});

const ready = (over) => ({ ...detected, up: { name: "myshop", files: ["docker-compose.yml", "docker-compose.override.yml"], ...over } });
const openReady = async (source, api = {}) => {
  const s = screen({ api: { ChooseImportSource: () => "/p/shop", InspectImport: () => structuredClone(source), CheckSwitch: (dir) => { if (dir === "/p/shop") throw new Error("no rihtim.yaml"); return { same: true }; },
    WorkspaceFolder: (n) => "/home/me/" + n, WorkspacesHome: () => ({ dir: "/home/me" }), ...api } });
  s.run("this.planned = 0; replan = () => { this.planned++; }");
  await s.run("openProject()");
  return s;
};

test("a ready project is opened as docker compose runs it, and the screen says what happens to it", async () => {
  const s = await openReady(ready({ running: { project: "myshop", files: [], services: ["db", "web"] } }));
  const imp = plain(s.ctx.state.imp);
  assert.deepEqual([s.ctx.state.view, imp.mode, imp.opts.name, imp.opts.files, imp.opts.target], ["import", "link", "myshop", ["docker-compose.yml", "docker-compose.override.yml"], "/home/me/myshop"]);
  assert.equal(s.ctx.planned, 1);
  const note = s.run("linkNote(state.imp.source)");
  assert.match(note, /Nothing is copied, and Rıhtım adds no file/);
  assert.match(note, /Running now \(2\): db, web/);
  assert.match((await openReady(ready())).run("linkNote(state.imp.source)"), /No container of it runs now/);
});

test("the choice is told to the backend: linked, not copied and not in place", async () => {
  const s = await openReady(ready(), { ApplyImport: () => { throw new Error("stop here"); } });
  s.run("canLeave = async () => true; openImportProgress = (o) => { this.shown = o; return { fail() {}, finish() {}, closed: Promise.resolve() }; }; state.imp.plan = { target: '/home/me/myshop' };");
  await s.run("applyImport()");
  const [, o] = s.calls.find((c) => c[0] === "ApplyImport");
  assert.deepEqual([o.link, o.inPlace, o.source, o.target, s.ctx.shown.mode], [true, false, "/p/shop", "/home/me/myshop", "link"]);
});

test("a project that is open as a workspace already opens as that one", async () => {
  const s = await openReady({ ...ready(), linked: "/home/me/first" });
  assert.deepEqual(s.calls.filter((c) => c[0] === "CheckSwitch").at(-1), ["CheckSwitch", "/home/me/first"]);
  assert.equal(s.ctx.planned, 0);
});

test("a project started inside WSL is explained in Windows, not looked for", async () => {
  const { ctx, calls, run } = screen({ os: "windows", containers: [shop("web", composed("/home/me/shop", "/home/me/shop/compose.yaml"))] });
  await run('enAdopt("shop")');
  assert.match(ctx.state.imp.error, /inside WSL, from \/home\/me\/shop/);
  assert.ok(!calls.some((c) => c[0] === "InspectImport"));
});

test("a project that is a workspace already offers to open it; the open one offers nothing", () => {
  const containers = [shop("web", composed("/p/shop", "/p/shop/compose.yaml"))];
  assert.match(screen({ containers }).run('enAdoptButton("shop", "btn")'), /data-en-adopt="shop"/);
  assert.match(screen({ containers, workspaces: [{ root: "/p/shop", name: "shop" }] }).run('enAdoptButton("shop", "btn")'), /data-ws-open="\/p\/shop"/);
  assert.equal(screen({ containers, workspace: { root: "/p/shop", error: "" } }).run('enAdoptButton("shop", "btn")'), "");
  // Linked to the folder: Rıhtım's own files are elsewhere.
  assert.match(screen({ containers, workspaces: [{ root: "/home/me/shop", dir: "/p/shop", name: "shop" }] }).run('enAdoptButton("shop", "btn")'), /data-ws-open="\/home\/me\/shop"/);
  assert.equal(screen({ containers, workspace: { root: "/home/me/shop", dir: "/p/shop", error: "" } }).run('enAdoptButton("shop", "btn")'), "");
});

test("every data-en- button is listened for", () => {
  const src = read("engine.js"), all = src + read("docker.js");
  const listened = src.slice(src.indexOf('document.addEventListener("click"'));
  for (const [, name] of all.matchAll(/[\s`]data-en-([a-z]+)=/g)) assert.ok(listened.includes(`[data-en-${name}]`), name);
});

const open = { root: "/p/shop", project: "shop", error: "" };
const none = { root: "", error: "no workspace is open" };

test("the workspace menu offers Docker, and marks it when it is what is shown", () => {
  const menu = (workspace) => {
    const s = screen({ workspace, workspaces: [{ root: "/p/shop", name: "shop" }] });
    s.elements["#ws-switcher"] = {};
    s.run("state.wsMenuOpen = true; renderWorkspaceSwitcher()");
    return s.elements["#ws-switcher"].innerHTML;
  };
  const inShop = menu(open), inDocker = menu(none);
  assert.match(inShop, /ws-menu-item "\s+data-docker-view/);
  assert.ok(!inShop.includes("data-ws-open")); // the open one closes the menu
  assert.match(inDocker, /ws-menu-item current"\s+data-docker-view/);
  assert.match(inDocker, /ws-switch-name">Docker</);
  assert.match(inDocker, /data-ws-open="\/p\/shop"/);
});

test("Docker leaves the open workspace for its containers; asked again it only shows them", async () => {
  const { ctx, calls, run } = screen({ workspace: open, api: { CloseWorkspace: () => none, Workspace: () => none, DockerSnapshot: () => ({ containers: [] }) } });
  run("canLeave = async () => true; enterWorkspace = (w) => { state.workspace = w; }; setBanner = () => {}; loadWatchable = () => {}; applyDockerSnapshot = () => {}; dkLoadDomains = async () => {};");
  await run("openDockerView()");
  assert.deepEqual([ctx.state.workspace.root, ctx.state.view, ctx.dk.tab], ["", "docker", "containers"]);
  ctx.state.view = "activity";
  await run("openDockerView()");
  assert.equal(ctx.state.view, "docker");
  assert.equal(calls.filter((c) => c[0] === "CloseWorkspace").length, 1);
});

test("unsaved edits that are kept keep the workspace open", async () => {
  const { ctx, calls, run } = screen({ workspace: open });
  run("canLeave = async () => false; renderWorkspaceSwitcher = () => {}; state.view = 'config'");
  await run("openDockerView()");
  assert.deepEqual([ctx.state.workspace.root, ctx.state.view], ["/p/shop", "config"]);
  assert.ok(!calls.some((c) => c[0] === "CloseWorkspace"));
});
