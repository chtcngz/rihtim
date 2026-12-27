// Run with node --test cmd/rihtim-desktop/tests/livetask.test.cjs
// The outputs are docker compose's and BuildKit's own (docker compose 5.8, BUILDKIT_PROGRESS=plain).
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const file = (name) => readFileSync(require.resolve("../frontend/" + name), "utf8").replace(/\r\n/g, "\n");

function load() {
  const context = vm.createContext({
    window: {}, document: { addEventListener() {} }, LANG: "en",
    __: (s, ...a) => s.replace(/\{(\d+)\}/g, (m, i) => String(a[i])),
    esc: (s) => String(s ?? "").replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`),
    state: { services: [{ name: "db", label: "db" }], workspace: { gatewayUrl: "http://localhost:81/" } },
    svc: (n) => context.state.services.find((s) => s.name === n), IC: { external: "" }, baseName: (p) => String(p).split(/[\\/]/).pop(),
  });
  vm.runInContext(file("livetask.js") + "\nObject.assign(this, { liveNew, livePlan, liveFeed, livePull, liveView, liveHTML, liveWhere, liveWhy, LIVE });", context);
  return context;
}
const L = load();
const plain = (x) => JSON.parse(JSON.stringify(x));

const need = (name, until) => ({ name, until });
const plan = {
  project: "shop", images: null, builds: null, services: [
    { name: "db", container: "", needs: [], skip: "" },
    { name: "mig", container: "", needs: [need("db", "healthy")], skip: "" },
    { name: "api", container: "my_api", needs: [need("mig", "done")], skip: "" },
    { name: "web", container: "", needs: [], skip: "" },
  ],
};
const START = { id: "t1", title: "Start the stack", running: true, error: "" };
const view = (m, t, o) => L.liveView(m, { ...START, ...t }, { now: 0, usual: {}, opening: new Set(), label: (n) => n, ...o });
const phase = (v, id) => v.phases.find((p) => p.id === id);
const rows = (v, id = "services") => Object.fromEntries(phase(v, id).rows.map((r) => [r.name, [r.tone, r.text]]));
const steps = (...l) => l.map((x) => ` Container ${x} \n`).join("");

function started(now = 1000) {
  const m = L.liveNew("Start the stack");
  L.livePlan(m, plan);
  L.liveFeed(m, " Network shop_default Created \n" + steps("shop-db-1 Creating", "shop-db-1 Created", "shop-mig-1 Created", "my_api Created", "shop-web-1 Created",
    "shop-db-1 Starting", "shop-web-1 Starting", "shop-web-1 Started", "shop-db-1 Started", "shop-db-1 Waiting"), now);
  return m;
}

test("a start says what it waits for and what comes after it", () => {
  const v = view(started(), {}, { now: 9000 });
  assert.equal(v.big, "Waiting for db to be ready");
  assert.equal(v.sub, "Services that start after it: mig, api.");
  assert.equal(v.pct, 25);
  assert.equal(v.line, "Services 1 / 4: Waiting for db to be ready");
  assert.deepEqual(rows(v), {
    db: ["act", "started, getting ready"], mig: ["wait", "starts after db"], api: ["wait", "starts after mig"], web: ["ok", "runs"],
  });
  assert.equal(phase(v, "services").rows[0].ms, 8000);
});

test("lines cut in the middle, colors and Windows line ends are read the same", () => {
  const m = L.liveNew(""), whole = "\x1b[32m Container shop-db-1  Starting\x1b[0m\r\n Container shop-db-1  Healthy\r\n";
  L.livePlan(m, plan);
  for (const c of whole) L.liveFeed(m, c, 5);
  assert.equal(m.rows.get("db").k, "Healthy");
  assert.equal(m.lines, 2);
});

test("containers are told apart: a set name, a replaced container, a name inside another", () => {
  const m = L.liveNew("");
  L.liveFeed(m, steps("shop-api-1 Started", "1a2b_shop-order-api-1 Started", "other Started"), 1, ["api", "order-api"]);
  assert.deepEqual([...m.rows.keys()], ["api", "order-api", "other"]);
  const p = L.liveNew("");
  L.livePlan(p, plan);
  L.liveFeed(p, steps("my_api Started"), 1);
  assert.equal(p.rows.get("api").k, "Started");
});

test("a service that takes too long is pointed out, by how long it usually takes", () => {
  const m = started(1);
  assert.equal(view(m, {}, { now: 59000 }).tone, "");
  const v = view(m, {}, { now: 61000 });
  assert.equal(v.tone, "slow");
  assert.equal(v.big, "db is not ready after 1m 01s");
  assert.equal(v.logsOf, "db");
  assert.match(v.sub, /Services waiting for it: mig, api\./);
  // One known to be slow is given its time.
  assert.equal(view(m, {}, { now: 61000, usual: { db: 40000 } }).tone, "");
  assert.match(view(m, {}, { now: 125000, usual: { db: 40000 } }).sub, /^It usually takes 40s\./);
});

test("a service that ran already does not teach how long it takes", () => {
  const m = L.liveNew("");
  L.livePlan(m, plan);
  L.liveFeed(m, steps("shop-db-1 Running", "shop-db-1 Waiting"), 1000);
  L.liveFeed(m, steps("shop-db-1 Healthy"), 1500);
  assert.equal(m.rows.get("db").k, "Healthy");
  assert.deepEqual(plain(m.ready), {});
});

test("a finished start: what runs, what finished its job, what still opens", () => {
  const m = started(1000);
  L.liveFeed(m, steps("shop-db-1 Healthy", "shop-mig-1 Starting", "shop-mig-1 Started", "shop-mig-1 Waiting", "shop-mig-1 Exited", "my_api Starting", "my_api Started"), 4000);
  const v = view(m, { running: false }, { opening: new Set(["web"]), gateway: "http://localhost/" });
  assert.deepEqual([v.tone, v.big, v.sub], ["ok", "The stack is up", "2 services run. Finished their job: mig. Still getting ready: web."]);
  assert.deepEqual(plain(v.acts), ["open"]);
  assert.equal(phase(v, "services").count, "4 started");
  assert.equal(m.ready.db, 3000);
});

test("a job that fails: which one, and what did not start because of it", () => {
  const m = started(1000);
  L.liveFeed(m, steps("shop-db-1 Healthy", "shop-mig-1 Starting", "shop-mig-1 Started", "shop-mig-1 Waiting",
    `shop-mig-1 Error service "mig" didn't complete successfully: exit 4`, `my_api not started: condition "service_completed_successfully" of service "mig" not met`), 4000);
  const failed = { ...START, running: false, error: "docker compose up -d: exit status 1" };
  L.LIVE.models.t1 = m;
  assert.equal(L.liveWhy(failed), "mig did not start");
  assert.equal(L.liveWhy({ ...failed, id: "t9", error: "no network\nmore" }), "no network");
  const v = view(m, failed);
  assert.equal(v.big, "mig did not start");
  assert.equal(v.sub, "Not started because of it: api. 2 services go on running.");
  assert.equal(v.error, `service "mig" didn't complete successfully: exit 4`);
  assert.deepEqual(plain(v.acts), ["retry", "logs", "stop"]);
  assert.deepEqual(rows(v), { db: ["ok", "ready"], mig: ["bad", "its job failed"], api: ["off", "not started"], web: ["ok", "runs"] });
});

test("a job that fails with docker compose 2, whose line has no Error in it", () => {
  const m = started(1000);
  L.liveFeed(m, steps("shop-db-1 Healthy", "shop-mig-1 Starting", "shop-mig-1 Started", "shop-mig-1 Waiting", `shop-mig-1  service "mig" didn't complete successfully: exit 4`), 4000);
  const v = view(m, { ...START, running: false, error: "docker compose up -d: exit status 1" });
  assert.equal(v.big, "mig did not start");
  assert.match(v.sub, /^Not started because of it: api\./);
  assert.equal(v.error, `service "mig" didn't complete successfully: exit 4`);
  assert.deepEqual(rows(v).mig, ["bad", "its job failed"]);
});

test("a start ended by the time limit blames the container it waited for", () => {
  const error = "Waited 5 min and stopped: shop-db-1 (its healthcheck does not pass yet)\nLook at its log.";
  const v = view(started(), { running: false, error });
  assert.equal(v.logsOf, "db");
  assert.equal(v.error, error);
  assert.deepEqual(rows(v).db, ["bad", "did not get ready"]);
});

test("a cancelled start is no failure", () => {
  const v = view(started(), { running: false, error: "cancelled" });
  assert.deepEqual([v.tone, v.big, v.error, plain(v.acts)], ["off", "Cancelled", "", []]);
  assert.equal(rows(v).mig[1], "not started");
});

test("images: how far each is, the ones in line, another registry", () => {
  const m = L.liveNew("");
  L.livePlan(m, { ...plan, images: ["redis:7", "kafka:3", "nginx:1"] });
  const st = (image, phase, current = 0, total = 0, error = "") => ({ image, phase, current, total, error });
  assert.equal(L.livePull(m, st("other:1", "pulling"), 1), false);
  L.livePull(m, st("redis:7", "pulling", 5 << 20, 10 << 20), 1000);
  L.livePull(m, st("redis:7", "done"), 2000);
  L.livePull(m, st("kafka:3", "error", 0, 0, "denied"), 2500);
  assert.equal(rows(view(m), "images")["kafka:3"][1], "trying another registry");
  L.livePull(m, st("kafka:3", "pulling", 160 << 20, 192 << 20), 3000);
  const v = view(m, {}, { now: 4000 });
  assert.equal(v.big, "Downloading kafka:3");
  assert.equal(v.sub, "Image 2 of 3. 160 / 192 MB. 4 services start after the images.");
  assert.equal(v.pct, 61);
  assert.deepEqual(rows(v, "images"), { "redis:7": ["ok", "downloaded, 10 MB"], "kafka:3": ["act", "downloading, 160 / 192 MB"], "nginx:1": ["wait", "in line"] });
  assert.equal(phase(v, "services").k, "wait");
  L.livePull(m, st("kafka:3", "error", 0, 0, "denied"), 5000);
  const e = view(m, { running: false, error: "could not pull kafka:3: denied" });
  assert.equal(e.big, "Could not download kafka:3");
  // Docker stopped: no image looks like it is here, and that is not a download that failed.
  for (const error of ["Docker does not answer: start Docker Desktop", "Docker yanıt vermiyor: Docker Desktop'ı başlatın"]) assert.equal(view(m, { running: false, error }).big, "Docker does not answer");
  assert.equal(rows(e)["db"][1], "not started");
});

const BUILD = `#1 [internal] load local bake definitions
#1 DONE 0.0s
#2 [api internal] load build definition from Dockerfile
#2 DONE 0.0s
#8 [web base 2/2] RUN sleep 1; echo b
#9 [api base 1/2] FROM docker.io/library/busybox:1.37.0@sha256:5b0d
#8 1.172 b
#8 DONE 1.2s
`;

test("builds side by side, each at its own step, and one that ends", () => {
  const m = L.liveNew("");
  L.livePlan(m, { ...plan, builds: ["api", "web"] });
  L.liveFeed(m, BUILD, 1000);
  let v = view(m, {}, { now: 2000 });
  assert.equal(v.big, "Building api, web");
  assert.deepEqual(rows(v, "builds"), { api: ["act", "step 1 / 2: FROM docker.io/library/busybox:1.37.0"], web: ["act", "step 2 / 2: RUN sleep 1; echo b"] });
  L.liveFeed(m, "#14 [web] exporting to image\n#14 exporting layers done\n#14 DONE 0.1s\n", 3000);
  v = view(m, {}, { now: 4000 });
  assert.deepEqual(rows(v, "builds").web, ["ok", "built"]);
  L.liveFeed(m, " Image shop-api Built \n Image shop-web Built \n", 5000);
  assert.equal(phase(view(m), "builds").count, "2 built");
});

test("a build that fails shows the end of its step", () => {
  const m = L.liveNew("");
  L.livePlan(m, { builds: ["bad"] });
  L.liveFeed(m, `#5 [1/2] FROM docker.io/library/busybox:1.37.0\n#5 CACHED\n\n#6 [2/2] RUN make\n#6 0.126 no rule\n#6 ERROR: process "/bin/sh -c make" did not complete successfully: exit code: 3\n`, 10);
  const v = view(m, { title: "Build bad", running: false, error: "docker compose build bad: exit status 1" });
  assert.equal(v.big, "Could not build bad");
  assert.equal(phase(v, "builds").rows[0].excerpt, "no rule");
  assert.deepEqual(plain(v.acts), []);
});

test("a stop counts what is removed; a restart starts from nothing again", () => {
  const m = L.liveNew("Stop the stack"), stop = { title: "Stop the stack" };
  L.liveFeed(m, steps("shop-db-1 Stopping", "shop-web-1 Stopping", "shop-db-1 Stopped", "shop-web-1 Stopped", "shop-web-1 Removing", "shop-web-1 Removed"), 1, ["db", "web"]);
  const v = view(m, stop);
  assert.equal(v.big, "Stopping the services");
  assert.equal(phase(v, "services").count, "1 / 2 stopped");
  L.livePlan(m, plan);
  assert.deepEqual(rows(view(m)).db, ["wait", "in line"]);
});

test("a service on the developer's machine is not waited for", () => {
  const m = L.liveNew("");
  L.livePlan(m, { ...plan, services: plan.services.map((s) => (s.name === "web" ? { ...s, skip: "local" } : s)) });
  L.liveFeed(m, steps("shop-db-1 Started"), 1);
  const v = view(m);
  assert.deepEqual(rows(v).web, ["off", "on your machine"]);
  assert.equal(phase(v, "services").of, 3);
});

test("an operation that tells no steps shows its output, and nothing it says is markup", () => {
  const m = L.liveNew("Backup");
  L.liveFeed(m, "<img src=x>\n", 1);
  const t = { id: "t2", title: "<b>x</b>", running: false, error: "<i>no</i>", started: "2026-01-01T00:00:00Z", ended: "2026-01-01T00:00:09Z" };
  const html = L.liveHTML(t, view(m, t), m);
  assert.match(html, /data-live-raw="1"/);
  assert.match(html, /class="el">9s</);
  assert.doesNotMatch(html, /<b>x|<i>no|<img/);
});

test("a long output is read once, not again with each piece", () => {
  const m = L.liveNew("");
  L.livePlan(m, { ...plan, builds: ["api", "web"] });
  const begin = process.hrtime.bigint();
  for (let i = 0; i < 2000; i++) L.liveFeed(m, `#8 ${i}.1 a line of a build's output, long enough\n`.repeat(50), i);
  assert.equal(m.lines, 100000);
  assert.ok(Number(process.hrtime.bigint() - begin) / 1e6 < 3000);
});

// The states of a start, one after the other: the head and the card may not move with what they say.
function story() {
  const m = L.liveNew("Start the stack"), at = (t, o) => [{ ...START, started: "2026-01-01T00:00:00Z", ...t }, o];
  const long = "registry.example.com/platform/team/identity/keycloak:26.8.3", end = { running: false, ended: "2026-01-01T00:01:00Z" };
  const out = [], add = (name, [t, o]) => { const v = view(m, t, o); out.push({ name, v, html: L.liveHTML(t, v, m) }); };
  add("nothing known yet", at());
  L.livePlan(m, { ...plan, images: [long] });
  add("planned", at());
  L.livePull(m, { image: long, phase: "pulling", current: 5e6, total: 9e7, error: "" }, 10);
  add("download", at());
  L.livePull(m, { image: long, phase: "done", current: 0, total: 0, error: "" }, 20);
  L.liveFeed(m, steps("shop-db-1 Starting", "shop-db-1 Started", "shop-db-1 Waiting"), 1000);
  add("waiting", at({}, { now: 9000 }));
  add("slow", at({}, { now: 125000, usual: { db: 20000 } }));
  add("cancelled", at({ ...end, error: "cancelled" }));
  add("failed", at({ ...end, error: "Waited 5 min and stopped: shop-db-1 (its healthcheck does not pass yet)\nLook at its log." }));
  add("failed, no row to blame", at({ ...end, error: "no network\nmore" }));
  add("up", at(end));
  return out;
}

test("the head and the card have the same parts in every state, so nothing under them moves", () => {
  for (const { name, html } of story()) {
    const card = html.slice(html.indexOf('<div class="lt-now'), html.indexOf('<div class="sub"'));
    assert.deepEqual([...card.matchAll(/class="(lt-now|l1|big|pct|lt-bar)\b/g)].map((x) => x[1]), ["lt-now", "l1", "big", "pct", "lt-bar"], name);
    // After the sub's own end the card is over: no button and no error in it.
    assert.match(html, /<div class="sub" title="[^"]*">[^<]*<\/div><\/div>/, name);
    assert.doesNotMatch(card, /<button|<pre/, name);
  }
  const css = file("style.css"), rule = (s) => css.slice(css.indexOf("\n" + s + " {")).split("}")[0];
  assert.match(rule(".lt-head"), /height:/);
  assert.match(rule(".lt-now .big"), /white-space:nowrap/);
  assert.match(rule(".lt-now .sub"), /height:3em/);
  assert.match(rule(".lt-sc"), /scrollbar-gutter:stable/);
});

test("a long image's sentence keeps its verb; an error is under the row that failed, or under the phases", () => {
  const s = Object.fromEntries(story().map((x) => [x.name, x]));
  assert.equal(s.download.v.big, "Downloading keycloak:26.8.3");
  assert.equal(phase(s.download.v, "images").rows[0].name, "registry.example.com/platform/team/identity/keycloak:26.8.3");
  assert.match(s.failed.html, /class="lt-row bad">[^]*?<\/div><pre class="lt-err">Waited 5 min/);
  assert.equal(s.failed.html.match(/<pre/g).length, 1);
  assert.match(s.failed.html, /class="sub"[^>]*>[^<]*Waited 5 min and stopped/);
  assert.match(s["failed, no row to blame"].html, /<\/section>\s*<pre class="lt-err">no network/);
  L.LIVE.open["t1:services"] = false; // folded: the error is not hidden with it
  assert.match(story().find((x) => x.name === "failed").html, /<\/section>\s*<pre class="lt-err">Waited 5 min/);
  delete L.LIVE.open["t1:services"];
  assert.deepEqual([s.up.v.frac, s["nothing known yet"].v.frac], [1, null]);
});

test("a watch that goes on says it watches, not that it is still starting", () => {
  const m = L.liveNew("Watch the source files");
  L.livePlan(m, plan);
  L.liveFeed(m, steps("shop-db-1 Running", "shop-web-1 Running"), 1000);
  const t = { title: "Watch the source files" };
  assert.notEqual(view(m, t).pct, null);
  L.liveFeed(m, " ⦿ Watch enabled\n", 2000);
  const v = view(m, t, { now: 3000 });
  assert.equal(v.big, "Watching the source files");
  assert.deepEqual([v.pct, v.line, v.tone, v.frac], [null, "", "ok", 1]);
  assert.equal(view(m, { ...t, running: false }).big, "Done");
  for (const line of ["Watch enabled\n", "⦿ Watch enabled\n"]) {
    const n = L.liveNew("");
    L.liveFeed(n, line, 0);
    assert.ok(n.watching, line);
  }
});

test("a task says which workspace it is of, one of the engine none", () => {
  const m = started(), t = { ...START, started: new Date().toISOString(), root: "C:\\work\\shop\\" };
  assert.match(L.liveHTML(t, view(m), m), /class="lt-where" title="[^"]*">shop</);
  assert.equal(L.liveWhere(t).replace(/<[^>]*>/g, ""), "Workspace: shop");
  assert.equal(L.liveWhere({ ...t, root: "/home/a/other" }).replace(/<[^>]*>/g, ""), "Workspace: other");
  assert.equal(L.liveWhere({ ...t, root: "" }), "");
  assert.doesNotMatch(L.liveHTML({ ...t, root: "" }, view(m), m), /lt-where/);
});
