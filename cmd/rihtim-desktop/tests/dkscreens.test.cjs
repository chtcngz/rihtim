// Run with node --test cmd/rihtim-desktop/tests/dkscreens.test.cjs
// The Docker screens' own scripts: dkmake.js, dkinside.js, dksearch.js, dkbuilds.js, and what of
// docker.js, terminal.js, settings.js and app.js leads to them.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");
const fnOf = (src, name) => {
  let from = src.indexOf(`function ${name}(`);
  assert.ok(from >= 0, name);
  if (src.slice(from - 6, from) === "async ") from -= 6;
  return src.slice(from, src.indexOf("\n}\n", from) + 3);
};
// Values made in the vm have its own prototypes.
const plain = (v) => JSON.parse(JSON.stringify(v));

function screens(api = {}) {
  const listeners = {}, calls = [], toasts = [], store = {}, elements = {};
  const add = (name, cb) => (listeners[name] = listeners[name] || []).push(cb);
  const recorded = new Proxy(api, {
    get: (o, name) => async (...args) => { calls.push([name, ...args]); return o[name] ? o[name](...args) : undefined; },
  });
  const ctx = vm.createContext({
    window: { addEventListener: add, innerWidth: 1000, innerHeight: 800, runtime: { EventsOn: (n, cb) => add(`event:${n}`, cb) } },
    document: { addEventListener: add, removeEventListener() {} },
    localStorage: { getItem: (k) => store[k] ?? null, setItem: (k, v) => { store[k] = String(v); } },
    state: { view: "docker", tasks: [] },
    dk: { tab: "containers", containers: [], networks: [], filters: {}, show: {}, objects: {} },
    T: { sessions: [], active: "" },
    api: () => recorded, $: (sel) => elements[sel] || null,
    toast: (...a) => toasts.push(a), esc: (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
    IC: {}, ago: (x) => `ago(${x})`, bytes: (n) => `${n} B`, meter: (v, m) => `[${v}/${m}]`, shortId: (s) => s.replace("sha256:", "").slice(0, 12),
    loadingNote: () => "loading", setTimeout, clearTimeout,
    askConfirm: async () => true, render() {}, paintModalDk() {}, closeModalDk() {}, dkLoadObjects() {}, dkLoadNetworks: async () => {}, dkPoll: async () => {},
    dkFilter: () => "", task: (...a) => calls.push(["task", ...a]), morphHTML: (el, html) => { el.innerHTML = html; },
    dkAction: async (name, ...a) => { calls.push([name, ...a]); return true; },
  });
  for (const f of ["i18n.js", "dkmake.js", "dkinside.js", "dksearch.js", "dkbuilds.js"]) vm.runInContext(read(f), ctx);
  vm.runInContext("this.SR = SR; this.BD = BD; this.srClean = srClean;", ctx);
  // A click on a button that has these data- values: each script's listener looks for its own.
  const click = (dataset) => Promise.all(listeners.click.map((cb) => cb({ target: { closest(sel) {
    const has = Object.keys(dataset).some((k) => sel.split(",").includes(`[data-${k.replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`)}]`));
    return has ? { dataset } : null;
  } } })));
  return { ctx, listeners, calls, toasts, store, elements, click };
}

const container = (o) => ({ id: "c1", name: "web-1", service: "web", state: "running", networks: ["app"], ports: [], ...o });

// --- the ⋯ menu ------------------------------------------------------------------------------------------

test("a container row's ⋯ button opens its menu", async () => {
  const { ctx, click } = screens();
  ctx.dk.containers = [container()];
  const opened = [];
  ctx.dkMenu = (button, html) => opened.push(html);
  await click({ dkMore: "c1" });
  assert.equal(opened.length, 1);
  for (const what of ['data-dk-act="restart"', 'data-dk-act="pause"', 'data-dk-act="kill"', 'data-dk-act="remove"', "data-dk-files", "data-dk-inspect", "data-in-top", "data-in-changes", "data-in-debug", "data-mk-connect-from"]) {
    assert.ok(opened[0].includes(what), what);
  }
});

test("what a stopped container cannot do is off in its menu, a paused one resumes", () => {
  const { ctx } = screens();
  const off = (html, what) => new RegExp(`${what}[^>]*disabled`).test(html);
  const stopped = ctx.containerMenuHTML(container({ state: "exited" }));
  for (const what of ['data-dk-act="pause"', 'data-dk-act="kill"', "data-in-top", "data-in-debug"]) assert.ok(off(stopped, what), what);
  assert.ok(!off(stopped, "data-in-changes") && !off(stopped, 'data-dk-act="remove"'));
  const paused = ctx.containerMenuHTML(container({ state: "paused" }));
  assert.ok(paused.includes('data-dk-act="unpause"') && !off(paused, 'data-dk-act="kill"'));
});

test("every data-dk-, data-mk-, data-in-, data-sr-, data-bd- button is listened for", () => {
  const files = ["docker.js", "dkmake.js", "dkinside.js", "dksearch.js", "dkbuilds.js", "settings.js", "cfiles.js", "app.js", "dkoverview.js"];
  const all = files.map(read).join("\n");
  const camel = (a) => a.replace(/-([a-z])/g, (m, c) => c.toUpperCase());
  for (const f of ["docker.js", "dkmake.js", "dkinside.js", "dksearch.js", "dkbuilds.js"]) {
    for (const [, attr] of read(f).matchAll(/<(?:button|input)[^<]*? data-((?:dk|mk|in|sr|bd)-[a-z-]+)/g)) {
      assert.ok(all.includes(`[data-${attr}]`) || all.includes(`dataset.${camel(attr)}`), `${f}: data-${attr} has no handler`);
    }
  }
});

// --- running a container, networks, names -------------------------------------------------------------------

test("a form's values: lines, numbers, checks; a password as it is typed", () => {
  const { ctx } = screens();
  const fields = [{ key: "name" }, { key: "ports", kind: "area" }, { key: "cpus", kind: "number" }, { key: "tty", kind: "check" }, { key: "pw", kind: "password" }, { key: "x", kind: "html" }];
  const form = { elements: { name: { value: " web " }, ports: { value: "8080:80\r\n\n 5432 \n" }, cpus: { value: "0.5" }, tty: { checked: true }, pw: { value: " s " } } };
  assert.deepEqual(plain(ctx.dkFormValues(form, fields)), { name: "web", ports: ["8080:80", "5432"], cpus: 0.5, tty: true, pw: " s " });
});

test("the run form offers the image's ports, not those another container has", async () => {
  const { ctx, calls } = screens({
    DockerImageDefaults: () => ({ ports: ["80/tcp", "443/tcp", "53/udp"], volumes: ["/data"], env: [], command: ["nginx"], entrypoint: [], user: "", workDir: "" }),
    DockerRun: () => ({ id: "x", task: "", warnings: null }),
  });
  ctx.dk.containers = [container({ ports: [{ public: 80, private: 80 }] })];
  ctx.dk.networks = [{ name: "app" }, { name: "bridge" }, { name: "host" }, { name: "none" }];
  let form;
  ctx.dkForm = (f) => { form = f; };
  await ctx.openRun("nginx:1.27");
  const field = (k) => form.fields.find((f) => f.key === k);
  assert.deepEqual(plain(field("ports").value), ["80", "443:443", "53:53/udp"]);
  assert.deepEqual(plain(field("network").options.map((o) => o[0])), ["", "app", "host", "none"]);
  await form.submit({ image: "nginx:1.27", name: "web" });
  assert.deepEqual(plain(calls.at(-1)), ["DockerRun", { image: "nginx:1.27", name: "web" }]);
  assert.equal(ctx.dk.tab, "containers");
});

test("an image that is not here gets the form too, and its pull is told", async () => {
  const { ctx, toasts } = screens({ DockerImageDefaults: () => { throw new Error("no such image"); }, DockerRun: () => ({ id: "", task: "t1" }) });
  let form;
  ctx.dkForm = (f) => { form = f; };
  await ctx.openRun("redis:7");
  assert.match(form.intro, /pulled first/);
  await form.submit({ image: "redis:7" });
  assert.equal(toasts[0][0], "Pulling redis:7");
});

test("connecting offers only what is not connected, and splits the aliases", async () => {
  const { ctx, calls, toasts } = screens();
  ctx.dk.containers = [container(), container({ id: "c2", name: "db-1", networks: ["other"] })];
  ctx.dk.networks = [{ name: "app" }, { name: "other" }, { name: "host" }];
  let form;
  ctx.dkForm = (f) => { form = f; };
  await ctx.openConnect({ network: "app" });
  assert.deepEqual(plain(form.fields[0].options), [["c2", "db-1"]]);
  await form.submit({ container: "c2", aliases: "db, , database " });
  assert.deepEqual(plain(calls.at(-1)), ["DockerConnectNetwork", "app", "c2", ["db", "database"]]);
  await ctx.openConnect({ container: "c1", name: "web-1" });
  assert.deepEqual(plain(form.fields[0].options), [["other", "other"]]);
  ctx.dk.containers = [container()];
  toasts.length = 0;
  await ctx.openConnect({ network: "app" });
  assert.equal(toasts.length, 1, "nothing left to connect is said");
});

test("disconnecting asks first", async () => {
  const { ctx, calls, click } = screens();
  ctx.askConfirm = async () => false;
  await click({ mkDisconnect: "app", id: "c1", name: "web-1" });
  assert.deepEqual(calls, []);
  ctx.askConfirm = async () => true;
  await click({ mkDisconnect: "app", id: "c1", name: "web-1" });
  assert.deepEqual(calls[0], ["DockerDisconnectNetwork", "app", "c1"]);
});

test("an image's name at another registry", () => {
  const { ctx } = screens();
  for (const [host, ref, want] of [
    ["nexus:8082", "team/app:1.0", "nexus:8082/team/app:1.0"],
    ["nexus:8082", "ghcr.io/team/app:1.0", "nexus:8082/team/app:1.0"],
    ["nexus:8082", "app", "nexus:8082/app"],
    ["docker.io", "nexus:8082/team/app:1.0", "team/app:1.0"],
    ["nexus:8082", "localhost/app:2", "nexus:8082/app:2"],
  ]) assert.equal(ctx.refAt(host, ref), want);
});

test("a push under another name names the image first", async () => {
  const { ctx, calls } = screens({ DockerRegistries: () => [{ host: "nexus:8082", user: "ali" }] });
  let form;
  ctx.dkForm = (f) => { form = f; };
  await ctx.openPush("app:1");
  assert.ok(form.fields[1].html.includes('data-mk-at="nexus:8082/app:1"'));
  calls.length = 0;
  await form.submit({ ref: "nexus:8082/app:1" });
  assert.deepEqual(calls, [["DockerTagImage", "app:1", "nexus:8082/app:1"], ["DockerPush", "nexus:8082/app:1"]]);
  calls.length = 0;
  await form.submit({ ref: "app:1" });
  assert.deepEqual(calls, [["DockerPush", "app:1"]]);
});

test("loaded images and a container run after its pull are read again", () => {
  const { ctx, listeners } = screens();
  let read = 0;
  ctx.dkLoadObjects = () => read++;
  for (const cb of listeners.DOMContentLoaded) cb();
  for (const cb of listeners["event:task:done"]) { cb({ title: "Load app.tar" }); cb({ title: "Run nginx" }); cb({ title: "Update api" }); }
  assert.equal(read, 2);
});

// --- looking inside --------------------------------------------------------------------------------------------

test("a volume's helper container is closed once, with its file browser", async () => {
  const { ctx, calls } = screens({ DockerOpenVolume: () => "helper" });
  ctx.openFiles = (id) => { ctx.dk.files = { id }; };
  await ctx.openVolume("data");
  assert.equal(ctx.dk.files.tool, "helper");
  ctx.stopDkLog = () => {};
  ctx.dk.modal = { kind: "files" };
  vm.runInContext(fnOf(read("docker.js"), "closeModalDk"), ctx);
  ctx.closeModalDk();
  await Promise.resolve();
  assert.deepEqual(calls.filter((c) => c[0] === "DockerCloseTool"), [["DockerCloseTool", "helper"]]);
  assert.equal(ctx.dk.files, null);
});

test("a debug session closed while its helper starts leaves no helper", async () => {
  let ready;
  const { ctx, calls } = screens({ DockerDebug: () => new Promise((r) => { ready = r; }) });
  const s = { debug: "c1" };
  ctx.T.sessions.push(s);
  const opening = ctx.debugTool(s);
  await new Promise((r) => setImmediate(r));
  ctx.T.sessions.length = 0;
  ready("helper");
  assert.equal(await opening, null);
  assert.deepEqual(calls.at(-1), ["DockerCloseTool", "helper"]);
});

test("a debug session opens its shell in the helper, a plain one in the container", async () => {
  const { ctx, calls } = screens({ DockerDebug: () => "helper" });
  Object.assign(ctx, { paintTermChrome() {}, termPrefs: {}, requestAnimationFrame: (cb) => cb(), fitActive() {} });
  vm.runInContext(fnOf(read("terminal.js"), "connect"), ctx);
  const term = { cols: 80, rows: 24, write() {}, writeln() {}, focus() {}, reset() {} };
  for (const s of [{ container: "c1", debug: "c1", term, key: "a" }, { container: "c2", term, key: "b" }]) {
    ctx.T.sessions.push(s);
    await ctx.connect(s);
  }
  const opens = calls.filter((c) => /TerminalOpen$/.test(c[0])).map((c) => c.slice(0, 2));
  assert.deepEqual(opens, [["DebugTerminalOpen", "helper"], ["TerminalOpen", "c2"]]);
});

test("processes, changes and layers as tables; markup in them is text", () => {
  const { ctx } = screens();
  assert.ok(ctx.topHTML({ titles: ["PID", "CMD"], rows: [["1", "<b>x"]] }).includes("&lt;b>x"));
  const ch = ctx.changesHTML({ total: 9, list: [{ path: "/a", kind: "added" }, { path: "/b", kind: "deleted" }] });
  assert.ok(ch.includes("The first 2 of 9.") && ch.includes("added") && ch.includes("deleted"));
  assert.match(ctx.changesHTML({ total: 0, list: [] }), /Nothing differs/);
  const layers = ctx.layersHTML([{ size: 30, createdBy: "RUN x", created: 100, tags: ["a:1"] }, { size: 0, empty: true, createdBy: "ENV y", created: 0 }]);
  assert.ok(layers.includes("2 steps, 30 B in all") && layers.includes("[30/30]") && layers.includes("It adds no file"));
});

// --- the search -------------------------------------------------------------------------------------------------

test("registries: Docker Hub always, those signed in to, those added", () => {
  const { ctx } = screens();
  const list = plain(ctx.srMerge([{ host: "nexus:8082", user: "ali" }], ["http://nexus:8082", "http://plain:5000", "harbor.example.com"]));
  assert.deepEqual(list.map((r) => [r.host, r.signedIn, r.address]), [
    ["docker.io", false, undefined], ["nexus:8082", true, "http://nexus:8082"], ["plain:5000", false, "http://plain:5000"], ["harbor.example.com", false, "harbor.example.com"]]);
  assert.equal(ctx.srMerge([{ host: "docker.io", user: "u", hub: true }], [])[0].user, "u");
  assert.equal(ctx.srClean(" https://Nexus.Example.com:8082/ "), "nexus.example.com:8082");
});

test("each registry is asked, signed in to or not; one that fails does not hide the others", async () => {
  const { ctx, calls } = screens({
    DockerSearch(reg) { if (reg === "down:1") throw new Error("no answer"); return { registry: reg, images: [{ ref: `${reg}/app`, name: "app" }], more: false }; },
  });
  ctx.SR.regs = ctx.srMerge([{ host: "nexus:8082", user: "ali" }], ["http://plain:5000", "down:1", "off:1"]);
  ctx.SR.off["off:1"] = true;
  await ctx.srSearch(" app ");
  assert.deepEqual(calls.map((c) => c.slice(1)), [["docker.io", "app"], ["nexus:8082", "app"], ["http://plain:5000", "app"], ["down:1", "app"]]);
  const html = ctx.srResultsHTML();
  assert.ok(html.includes("nexus:8082/app") && html.includes("no answer"));
  calls.length = 0;
  await ctx.srSearch("");
  assert.ok(!calls.some((c) => c[1] === "docker.io"), "all of Docker Hub is not listed");
});

test("the official image comes first, the others keep their order", async () => {
  const { ctx } = screens({ DockerSearch: () => ({ images: [{ name: "x/redis" }, { name: "a/redis" }, { name: "redis", official: true }] }) });
  ctx.SR.regs = [{ host: "docker.io", hub: true }];
  await ctx.srSearch("redis");
  assert.deepEqual(plain(ctx.SR.results["docker.io"].found.images.map((i) => i.name)), ["redis", "x/redis", "a/redis"]);
});

test("a long list is cut until all of it is asked for", async () => {
  const { ctx, click } = screens({ DockerSearch: () => ({ images: Array.from({ length: 20 }, (_, i) => ({ ref: `r:1/a${i}`, name: `a${i}` })) }) });
  ctx.SR.regs = [{ host: "r:1", address: "r:1" }];
  await ctx.srSearch("a");
  const rows = () => ctx.srResultsHTML().split("data-sr-pull").length - 1;
  assert.equal(rows(), 8);
  await click({ srAll: "r:1" });
  assert.equal(rows(), 20);
});

test("an older search's late answer is not shown", async () => {
  const answers = [];
  const { ctx } = screens({ DockerSearch: () => new Promise((r) => answers.push(r)) });
  ctx.SR.regs = [{ host: "r:1", address: "r:1" }];
  const a = ctx.srSearch("one"), b = ctx.srSearch("two");
  answers[1]({ images: [{ ref: "r:1/two", name: "two" }] });
  await b;
  answers[0]({ images: [{ ref: "r:1/one", name: "one" }] });
  await a;
  assert.equal(ctx.SR.results["r:1"].found.images[0].name, "two");
});

test("a registry that does not list tells a visitor to sign in", () => {
  const { ctx } = screens();
  ctx.SR.regs = [{ host: "r:1" }];
  ctx.SR.asked = "x";
  ctx.SR.results = { "r:1": { found: { images: [], noList: true, signedIn: false } } };
  assert.match(ctx.srResultsHTML(), /to a visitor: sign in/);
  ctx.SR.results["r:1"].found.signedIn = true;
  assert.match(ctx.srResultsHTML(), /type an image's whole name/);
});

test("Nexus's own address says where its images are, not that there are none", () => {
  const { ctx } = screens();
  ctx.SR.regs = [{ host: "nexus:8081" }];
  ctx.SR.asked = "app";
  ctx.SR.results = { "nexus:8081": { found: { images: [], elsewhere: ["docker-hosted"] } } };
  const html = ctx.srResultsHTML();
  assert.match(html, /<b>docker-hosted<\/b>.*connector/);
  assert.ok(!html.includes("No image matches."));
});

test("the tag pulled: the picked one, latest, or the newest there is", async () => {
  const tags = { "r/a": ["1", "latest"], "r/b": ["2.0", "1.0"], "r/c": [] };
  const { ctx } = screens({ DockerTags: (ref) => { if (!tags[ref]) throw new Error("x"); return { tags: tags[ref].map((name) => ({ name })) }; } });
  assert.equal(await ctx.srRef("r/a"), "r/a:latest");
  assert.equal(await ctx.srRef("r/b"), "r/b:2.0");
  assert.equal(await ctx.srRef("r/c"), "r/c:latest");
  assert.equal(await ctx.srRef("r/none"), "r/none:latest");
  ctx.SR.tags["r/a"].pick = "1";
  assert.equal(await ctx.srRef("r/a"), "r/a:1");
});

test("a registry added without a login is remembered; with one it is signed in to, and no password is kept", async () => {
  const { ctx, calls, store } = screens({ DockerRegistries: () => [] });
  let form;
  ctx.dkForm = (f) => { form = f; };
  ctx.openLogin("");
  await form.submit({ server: "http://Plain:5000/", user: "", password: "" });
  assert.ok(!calls.some((c) => c[0] === "DockerLogin"));
  await form.submit({ server: "nexus:8082", user: "ali", password: "secret" });
  assert.deepEqual(calls.filter((c) => c[0] === "DockerLogin"), [["DockerLogin", "nexus:8082", "ali", "secret"]]);
  assert.deepEqual(JSON.parse(store["rihtim.registries"]), ["http://plain:5000", "nexus:8082"]);
  assert.ok(!JSON.stringify(store).includes("secret"));
  await assert.rejects(async () => form.submit({ server: " ", user: "", password: "" }).catch((e) => { throw new Error(e); }), /address/);
});

test("signing out keeps the registry on the list", async () => {
  const { click, calls, store } = screens({ DockerRegistries: () => [] });
  await click({ srLogout: "nexus:8082" });
  assert.deepEqual(calls[0], ["DockerLogout", "nexus:8082"]);
  assert.deepEqual(JSON.parse(store["rihtim.registries"]), ["nexus:8082"]);
});

// --- the account in the screen's head ----------------------------------------------------------------------------

test("the head shows who docker is signed in as, on every tab", async () => {
  const { ctx, elements } = screens({ DockerRegistries: () => [{ host: "docker.io", user: "seyd", hub: true }, { host: "nexus:8082", user: "ali" }] });
  const slot = elements["#dk-account"] = { innerHTML: "" };
  ctx.dk.tab = "images";
  ctx.accountLoad();
  assert.ok(slot.innerHTML.includes("disabled"), "nothing is offered before it is known");
  await ctx.srLoad();
  assert.match(slot.innerHTML, /data-sr-account[^>]*>.*seyd.*\+1/s);
});

test("the account button: another registry's user without a Docker Hub one, Sign in with none", () => {
  const { ctx } = screens();
  const label = (signed) => { ctx.SR.regs = ctx.srMerge(signed, []); return ctx.accountHTML(); };
  assert.match(label([{ host: "nexus:8082", user: "ali" }]), /ali/);
  assert.match(label([{ host: "tok.corp", user: "" }]), /tok\.corp/);
  assert.match(label([]), /Sign in/);
  assert.ok(label([{ host: "x", user: "<b>" }]).includes("&lt;b>"));
});

test("the account menu signs out, changes the account and signs in", async () => {
  const { ctx, click } = screens({ DockerRegistries: () => [{ host: "docker.io", user: "seyd", hub: true }] });
  let html = "";
  ctx.dkMenu = (_, h) => { html = h; };
  ctx.SR.regs = ctx.srMerge([{ host: "docker.io", user: "seyd", hub: true }], ["nexus:8082"]);
  await click({ srAccount: "" });
  assert.ok(html.includes("seyd") && html.includes('data-sr-logout="docker.io"') && html.includes('data-sr-login="docker.io"'));
  assert.ok(html.includes('data-sr-login="nexus:8082"') && !html.includes('data-sr-logout="nexus:8082"') && html.includes("data-sr-add"));
});

test("signing out names Docker Hub, says so when done, and not when docker refused", async () => {
  const { ctx, toasts, calls, click } = screens({ DockerRegistries: () => [] });
  let asked = "";
  ctx.askConfirm = async (t) => { asked = t; return true; };
  await click({ srLogout: "docker.io" });
  assert.equal(asked, "Sign out of Docker Hub?");
  assert.deepEqual(plain(toasts), [["Signed out", "Docker Hub"]]);
  ctx.dkAction = async () => false;
  await click({ srLogout: "docker.io" });
  assert.equal(toasts.length, 1);
  ctx.askConfirm = async () => false;
  const n = calls.length;
  await click({ srLogout: "docker.io" });
  assert.equal(calls.length, n);
});

test("the logins are read again only when they are old", async () => {
  const { ctx, calls } = screens({ DockerRegistries: () => [] });
  const reads = () => calls.filter((c) => c[0] === "DockerRegistries").length;
  await ctx.accountLoad();
  await ctx.accountLoad();
  assert.equal(reads(), 1);
  ctx.SR.at = 0;
  await ctx.accountLoad();
  assert.equal(reads(), 2);
});

// --- builds -------------------------------------------------------------------------------------------------------

test("how long a build took", () => {
  const { ctx } = screens();
  assert.deepEqual([0, 420, 39700, 125000, 119900].map((n) => ctx.took(n)), ["", "0.4 s", "40 s", "2 min 5 s", "2 min 0 s"]);
});

test("builds and builders; the engine's own cannot be removed", () => {
  const { ctx } = screens();
  ctx.BD.builds = [{ id: "b1", name: "app", builder: "default", status: "completed", started: "s", millis: 2000, steps: 4, cached: 3 }, { id: "b2", name: "", builder: "default", status: "error", started: "s", millis: 0, steps: 0, cached: 0 }];
  ctx.BD.builders = [{ name: "default", driver: "docker", builtin: true, current: true, status: "running" }, { name: "multi", driver: "docker-container", status: "stopped" }];
  const html = ctx.buildsHTML();
  assert.ok(html.includes("75% of their steps from the cache") && html.includes("Failed") && html.includes("3 of 4"));
  assert.ok(!/data-bd-act="(rm|stop|start|use)" data-name="default"/.test(html));
  assert.ok(/data-bd-act="rm" data-name="multi"/.test(html) && /data-bd-act="start" data-name="multi"/.test(html));
});

test("removing a builder and clearing its cache ask first; using one does not", async () => {
  const { ctx, calls, click } = screens();
  let asked = 0;
  ctx.askConfirm = async () => { asked++; return false; };
  await click({ bdAct: "rm", name: "multi" });
  await click({ bdAct: "prune", name: "multi" });
  assert.equal(asked, 2);
  assert.deepEqual(calls, []);
  await click({ bdAct: "use", name: "multi" });
  assert.deepEqual(calls, [["task", "DockerBuilderAction", "use", "multi"]]);
});

test("a build's steps and log", () => {
  const { ctx } = screens();
  const html = ctx.buildHTML({ steps: [{ name: "RUN a", millis: 1500 }, { name: "COPY b", cached: true }, { name: "RUN c", error: "exit 1" }], log: "<log>", cut: true, error: "it failed", platforms: ["linux/amd64"] });
  assert.ok(html.includes("1.5 s") && html.includes("from the cache") && html.includes("exit 1") && html.includes("&lt;log>") && html.includes("Only its end") && html.includes("it failed"));
});

// --- compose watch, the disk image --------------------------------------------------------------------------------------

test("the Watch button: only where a service can be watched, a stop while it runs", () => {
  const { ctx, elements } = screens();
  const app = read("app.js");
  vm.runInContext(app.slice(app.indexOf("const watchTask"), app.indexOf("\n", app.indexOf("const watchTask")) + 1) + fnOf(app, "paintWatch"), ctx);
  let hidden;
  const b = elements["[data-action=watch]"] = { classList: { toggle: (c, on) => { hidden = on; } } };
  ctx.paintWatch(false);
  assert.equal(hidden, true);
  ctx.state.watchable = ["api"];
  ctx.paintWatch(true);
  assert.deepEqual([hidden, b.disabled], [false, true]);
  assert.match(b.title, /api/);
  ctx.state.tasks = [{ id: "t", running: true, service: "compose watch" }];
  ctx.paintWatch(true);
  assert.deepEqual([hidden, b.disabled], [false, false]);
  assert.match(b.innerHTML, /Stop watching/);
});

function storage(api, data = {}) {
  const s = screens(api), settings = read("settings.js");
  Object.assign(s.ctx, { ds: { data: { kind: "desktop", running: true, ...data }, storage: null }, dsIsRemote: () => false, dsRunning: () => 2, dsRun: (title, start) => { s.calls.push(["run", title]); return start(); } });
  vm.runInContext(["dsLoadStorage", "dsStorageHTML", "dsMoveDisk", "dsSetShares"].map((n) => fnOf(settings, n)).join(""), s.ctx);
  return s;
}

test("the disk image card is Docker Desktop's; its shares only where there is a list", async () => {
  const { ctx } = storage({ DockerStorage: () => ({ folder: "C:\\d", size: 5, shares: [], sharesAll: true }) });
  assert.equal(ctx.dsStorageHTML({ kind: "engine" }), "");
  await ctx.dsLoadStorage();
  const html = ctx.dsStorageHTML(ctx.ds.data);
  assert.ok(html.includes("data-ds-move") && !html.includes("data-ds-share"));
  ctx.ds.storage = { folder: "", size: 0, shares: ["C:\\src"], sharesAll: false };
  assert.ok(ctx.dsStorageHTML(ctx.ds.data).includes('data-ds-unshare="C:\\src"'));
});

test("the disk image is moved after a check and a question, not otherwise", async () => {
  const { ctx, calls, toasts } = storage({ ChooseFolder: () => "D:\\docker", CheckDockerDisk: () => "D:\\docker\\DockerDesktopWSL" });
  ctx.ds.storage = { folder: "C:\\d", size: 5, shares: [] };
  ctx.askConfirm = async () => false;
  await ctx.dsMoveDisk();
  assert.ok(!calls.some((c) => c[0] === "MoveDockerDisk"));
  let text = "";
  ctx.askConfirm = async (t, body) => { text = body; return true; };
  await ctx.dsMoveDisk();
  assert.ok(text.includes("D:\\docker\\DockerDesktopWSL") && text.includes("2 running containers"));
  assert.deepEqual(calls.at(-1), ["MoveDockerDisk", "D:\\docker", true]);

  const bad = storage({ ChooseFolder: () => "D:\\full", CheckDockerDisk: () => { throw new Error("not enough room"); } });
  bad.ctx.ds.storage = { folder: "C:\\d", size: 5, shares: [] };
  await bad.ctx.dsMoveDisk();
  assert.ok(!bad.calls.some((c) => c[0] === "MoveDockerDisk") && /room/.test(bad.toasts[0][1]));
  assert.equal(toasts.length, 0);
});

test("the settings are painted without waiting for the disk image's folder", async () => {
  let answer;
  const { ctx } = storage({ DockerSettings: () => ({ kind: "desktop", running: true }), DockerStorage: () => new Promise((r) => { answer = r; }) });
  let paints = 0;
  Object.assign(ctx, { dsPrune() {}, paintSettings: () => paints++ });
  ctx.dk.tab = "settings";
  vm.runInContext(fnOf(read("settings.js"), "dsLoad"), ctx);
  const loading = ctx.dsLoad();
  await new Promise((r) => setTimeout(r, 20));
  assert.equal(paints, 1);
  answer({ folder: "C:\\d", size: 1, shares: [], sharesAll: true });
  await loading;
  assert.equal(paints, 2);
  assert.equal(ctx.ds.storage.folder, "C:\\d");
});

test("a new search reads the tags anew: one pushed or a login since then shows", async () => {
  let tags = [{ name: "1.0" }];
  const { ctx, click } = screens({ DockerSearch: () => ({ images: [] }), DockerTags: () => ({ tags }) });
  ctx.SR.regs = [{ host: "nexus:8082" }];
  await click({ srTags: "nexus:8082/app" });
  tags = [{ name: "2.0" }, { name: "1.0" }];
  await ctx.srSearch("app");
  assert.equal(await ctx.srRef("nexus:8082/app"), "nexus:8082/app:2.0");
});

test("a task that ends while the builds are read has them read once more", async () => {
  let builders = [{ name: "default" }], answer;
  const { ctx } = screens({ DockerBuilders: () => { const now = builders; return new Promise((r) => { answer = () => r(now); }); }, DockerBuilds: () => [] });
  ctx.dk.tab = "builds";
  const first = ctx.bdLoad();
  await new Promise((r) => setTimeout(r, 5));
  builders = [{ name: "default" }, { name: "multi" }];
  ctx.bdLoad();
  answer();
  await new Promise((r) => setTimeout(r, 5));
  answer();
  await first;
  assert.equal(ctx.BD.builders.length, 2);
});

test("the settings do not keep the guardrails and the registries waiting for the engine's own", async () => {
  let answer;
  const { ctx } = storage({ DockerSettings: () => new Promise((r) => { answer = r; }) });
  const got = [];
  Object.assign(ctx, { dsPrune() {}, paintSettings() {}, grLoad: async () => got.push("guardrails"), rgLoad: async () => got.push("registries") });
  ctx.dk.tab = "settings";
  vm.runInContext(fnOf(read("settings.js"), "dsLoad"), ctx);
  const loading = ctx.dsLoad();
  await new Promise((r) => setTimeout(r, 5));
  assert.deepEqual(got, ["guardrails", "registries"]);
  answer({ kind: "wsl", running: true });
  await loading;
  assert.equal(ctx.ds.data.kind, "wsl");
});

test("the settings of the engine before a switch are not shown as the new one's", async () => {
  let answer;
  const { ctx } = storage({ DockerSettings: () => new Promise((r) => { answer = r; }) });
  Object.assign(ctx, { dsPrune() {}, paintSettings() {} });
  Object.assign(ctx.dk, { tab: "settings", engine: 1 });
  vm.runInContext(fnOf(read("settings.js"), "dsLoad"), ctx);
  const loading = ctx.dsLoad();
  await new Promise((r) => setTimeout(r, 5));
  ctx.dk.engine = 2;
  ctx.ds.data = null;
  answer({ kind: "desktop" });
  await loading;
  assert.equal(ctx.ds.data, null);
});

test("another engine: the builds of the one before go, also those still being read", async () => {
  const answers = [];
  const { ctx } = screens({ DockerBuilders: () => [], DockerBuilds: () => new Promise((r) => answers.push(r)) });
  ctx.dk.tab = "builds";
  ctx.BD.builds = [{ id: "seen before" }];
  const reading = ctx.bdLoad();
  await new Promise((r) => setTimeout(r, 5));
  ctx.dk.engine = (ctx.dk.engine || 0) + 1;
  ctx.bdForget();
  assert.equal(ctx.BD.builds, null);
  answers.shift()([{ id: "old engine" }]);
  await new Promise((r) => setTimeout(r, 5));
  assert.equal(ctx.BD.builds, null);
  answers.shift()([{ id: "new engine" }]);
  await reading;
  assert.deepEqual(plain(ctx.BD.builds), [{ id: "new engine" }]);
  assert.match(fnOf(read("contexts.js"), "switchContext"), /bdForget\(\)[\s\S]*ds\.data = null/);
});

test("the builds are read ahead once the engine has answered, and only once", async () => {
  const { ctx, calls } = screens({ DockerBuilders: () => [], DockerBuilds: () => [] });
  const reads = () => calls.filter((c) => c[0] === "DockerBuilds").length;
  ctx.BD.builds = null;
  ctx.dk.info = null;
  ctx.bdAhead();
  assert.equal(reads(), 0);
  ctx.dk.info = { os: "Ubuntu" };
  ctx.bdAhead();
  ctx.bdAhead();
  await new Promise((r) => setTimeout(r, 5));
  ctx.bdAhead();
  assert.equal(reads(), 1);
  assert.match(fnOf(read("docker.js"), "renderDocker"), /dkLoadInfo\(\)\.then\([^\n]*bdAhead\(\)[^\n]*\n\s*else bdAhead\(\)/);
});

// --- a terminal in any image ----------------------------------------------------------------------------

test("an image's terminal: its container waits, and what the image would have run is told", async () => {
  const { ctx, calls, click } = screens({
    DockerRun: () => ({ id: "c9" }),
    DockerImageDefaults: () => ({ entrypoint: ["/app"], command: ["serve\u001b[2J"] }),
  });
  assert.ok(ctx.imageMenuHTML("reg.example.com:5000/team/app:1.0", false, "i1", "app").includes('data-mk-debug="reg.example.com:5000/team/app:1.0"'));
  const opened = [];
  ctx.openTerminal = async (...a) => opened.push(a);
  await click({ mkDebug: "reg.example.com:5000/team/app:1.0" });
  const spec = calls.find(([n]) => n === "DockerRun")[1];
  assert.ok(spec.debug && /^debug-app-[0-9a-f]+$/.test(spec.name), spec.name);
  assert.deepEqual(opened[0].slice(0, 2), ["c9", spec.name]);
  // The image's control characters are not the terminal's.
  assert.ok(opened[0][2].includes("/app serve [2J") && !opened[0][2].includes("\u001b[2J"));
});

test("an image that is pulled first: its terminal opens after the pull, not after one that failed", async () => {
  let n = 0;
  const { ctx, listeners, toasts } = screens({ DockerRun: () => ({ task: `t${++n}` }), DockerImageDefaults: () => { throw new Error("gone"); } });
  listeners.DOMContentLoaded.forEach((cb) => cb());
  const opened = [];
  ctx.openTerminal = async (...a) => opened.push(a);
  await ctx.runDebug({ image: "redis:7", name: "look" });
  await ctx.runDebug({ image: "redis:8", name: "look2" });
  assert.equal(opened.length, 0);
  assert.equal(toasts.length, 2);
  const done = async (t) => { listeners["event:task:done"].forEach((cb) => cb(t)); await new Promise((r) => setTimeout(r, 5)); };
  await done({ id: "t2", title: "Run redis:8", error: "cancelled" });
  assert.equal(opened.length, 0);
  ctx.dk.containers = [container({ id: "c7", name: "look" })];
  await done({ id: "t1", title: "Run redis:7" });
  await done({ id: "t1", title: "Run redis:7" });
  assert.deepEqual(opened.map((a) => a.slice(0, 2)), [["c7", "look"]]);
});

test("a terminal that does not open is said", async () => {
  const { toasts, click } = screens({ DockerRun: () => { throw new Error("no space left"); } });
  await click({ mkDebug: "redis:7" });
  assert.ok(String(toasts[0][1]).includes("no space left") && toasts[0][2] === "error");
});

test("a row's menu stays when something beside it scrolls, and closes when its own list does", () => {
  const on = {}, body = { parentNode: null }, list = { parentNode: body }, button = { parentNode: list, contains: () => false, getBoundingClientRect: () => ({ left: 0, right: 90, top: 10, bottom: 30 }) };
  let menu = null;
  const ctx = vm.createContext({
    window: { innerWidth: 1000, innerHeight: 700 }, $: () => menu,
    document: { body: { appendChild: (e) => { menu = e; } }, addEventListener: (n, f) => { on[n] = f; }, removeEventListener: (n) => { delete on[n]; },
      createElement: () => ({ style: {}, setAttribute() {}, contains: () => false, remove() { menu = null; }, getBoundingClientRect: () => ({ width: 100, height: 200 }) }) },
  });
  vm.runInContext(fnOf(read("dkmake.js"), "dkMenu"), ctx);
  ctx.dkMenu(button, "x");
  on.scroll({ target: { id: "dk-filter" } }); // the long text of a filter that lost the caret
  assert.ok(menu, "the filter's own scroll closed it");
  button.parentNode = null; // the list was painted anew under the open menu
  on.scroll({ target: list });
  assert.equal(menu, null);
});

// The settings' head for each kind of engine, and the notes about two Dockers.
function engineHead() {
  const s = screens({ DockerNotes: () => [{ kind: "desktop-too" }, { kind: "new-kind" }] }), settings = read("settings.js");
  Object.assign(s.ctx, { ds: { task: "", edit: { wsl: {}, daemon: null }, data: null }, dsIsRemote: () => false, dsChanges: () => [] });
  const line = (name) => settings.split("\n").find((l) => l.startsWith(`const ${name} =`)).replace("const ", "var ");
  vm.runInContext([line("dsControls"), line("dsEngineLabel"), ...["dkLoadNotes", "dockerNotesHTML", "settingsToolbarHTML"].map((n) => fnOf(settings, n))].join("\n"), s.ctx);
  return s.ctx;
}

test("Stop names the engine Rıhtım is connected to, and is not there for one it cannot stop", () => {
  const ctx = engineHead();
  ctx.ds.data = { kind: "wsl", distro: "Ubuntu", running: true };
  assert.match(ctx.settingsToolbarHTML(), /Docker in Ubuntu[\s\S]*data-ds-engine="stop"/);
  ctx.ds.data = { kind: "rancher", running: true };
  assert.match(ctx.settingsToolbarHTML(), /Rancher Desktop[\s\S]*data-ds-engine="stop"/);
  ctx.ds.data.running = false;
  assert.match(ctx.settingsToolbarHTML(), /Rancher Desktop[\s\S]*data-ds-engine="start"/);
  for (const d of [{ kind: "other", host: "tcp://build:2375", running: true }, { kind: "wsl", distroError: "in none", host: "tcp://build:2375", running: true }]) {
    ctx.ds.data = d;
    const html = ctx.settingsToolbarHTML();
    assert.ok(html.includes("tcp://build:2375") && !html.includes("data-ds-engine") && !html.includes("data-ds-apply"), html);
  }
});

test("a second Docker is told of with the engine's own name", async () => {
  const ctx = engineHead();
  assert.equal(ctx.dockerNotesHTML(), "");
  await ctx.dkLoadNotes();
  ctx.dk.info = { os: "Ubuntu <24>" };
  const html = ctx.dockerNotesHTML();
  assert.ok(html.includes("Ubuntu &lt;24") && html.match(/data-dk-note/g).length === 1, html);
  ctx.dsIsRemote = () => true;
  assert.equal(ctx.dockerNotesHTML(), "");
});

test("Docker that the person stopped or that starts is not an error at the top; one that takes long is told", async () => {
  const s = screens({ DockerEngine: () => "t" }), app = read("app.js"), settings = read("settings.js");
  const banner = { dataset: {}, classList: { toggle() {} }, innerHTML: "" }, timers = [];
  Object.assign(s.elements, { "#banner": banner });
  Object.assign(s.ctx, { paintSettings() {}, setTimeout: (f) => timers.push(f), clearTimeout() {}, dsReset() {}, dsLoad() {}, dkLoadNotes: async () => {}, paintDocker() {}, CTX: {} });
  vm.runInContext(fnOf(app, "setBanner") + settings + "\nthis.ds = ds; paintSettings = () => {}; dsLoad = () => {}; dkLoadNotes = async () => {};", s.ctx);
  s.listeners.DOMContentLoaded.forEach((f) => f());
  const done = (title, error = "") => s.listeners["event:task:done"].forEach((f) => f({ title, error })), shown = (text) => { s.ctx.setBanner(text, "docker"); return !!banner.dataset.kind; };
  assert.ok(shown("Docker does not answer"));
  await s.ctx.dsRun("Stop Docker", async () => {});
  assert.ok(!banner.dataset.kind && !shown("Docker does not answer"), "while it stops");
  done("Stop Docker");
  assert.ok(!shown("Docker does not answer"), "after it stopped");
  s.ctx.setBanner("docker compose is too old", "compose");
  assert.equal(banner.dataset.kind, "compose");
  await s.ctx.dsRun("Start Docker", async () => {});
  timers.pop()();
  assert.ok(s.ctx.ds.slow);
  done("Start Docker", "failed");
  assert.ok(!s.ctx.ds.slow && shown("Docker does not answer"), "it did not start");
});

test("the settings follow the log rotation, but not under somebody's hands", () => {
  const s = screens();
  let typing = false, painted = 0;
  s.elements["#dk-inner"] = { contains: () => typing };
  Object.assign(s.ctx, { paintSettings: () => painted++ });
  vm.runInContext(fnOf(read("docker.js"), "dkSetLogRotation"), s.ctx);
  s.ctx.dk.tab = "settings";
  s.ctx.dkSetLogRotation({ configured: false, warning: "missing" });
  s.ctx.dkSetLogRotation({ configured: false, warning: "missing" });
  assert.equal(painted, 1);
  typing = true;
  s.ctx.dkSetLogRotation({ configured: true });
  assert.ok(painted === 1 && s.ctx.dk.logRotation.configured);
  typing = false;
  s.ctx.dk.tab = "images";
  s.ctx.dkSetLogRotation({ configured: false, warning: "missing" });
  assert.equal(painted, 1);
});
