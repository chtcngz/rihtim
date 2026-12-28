// Run with node --test cmd/rihtim-desktop/tests/frontend.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/frontend.js"), "utf8");
function page(app = {}) {
  const calls = [], timers = [];
  let click;
  const box = { innerHTML: "" };
  const context = vm.createContext({
    __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
    bytes: (n) => `${n} B`,
    esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    state: { workspace: { root: "/w" }, view: "service", selected: "shop", tab: "frontend" },
    LANG: "en", IC: { external: "" }, setTimeout: (fn, ms) => { timers.push(ms); return 1; }, clearTimeout() {}, toast: (t) => calls.push(`toast ${t}`),
    document: { hidden: false, addEventListener: (_, fn) => { click = fn; } }, $: () => box, morphHTML: (el, html) => { el.innerHTML = html; }, loadingNote: () => "loading",
    refreshService: () => calls.push("refresh"),
    api: () => new Proxy({}, { get: (_, fn) => async (...args) => { calls.push([fn, ...args].join(" ")); return app[fn] ? app[fn](...args) : null; } }),
  });
  vm.runInContext(src + "\nObject.assign(this, { FE, frontendTab, feOf, feHTML, feAdvice, FE_CHECKS, feCompare, feForAI, feHint, feText, feLook });", context);
  return { ...context, calls, timers, box, press: (dataset) => click({ target: { closest: () => ({ dataset }) } }) };
}
const settle = () => new Promise((r) => setImmediate(r));
const service = (id = "c1") => ({ name: "shop", where: "docker", container: { id, state: "running" } });
const problem = (more) => ({ id: 1, kind: "code", text: "TypeError: x", method: "", url: "", status: 0, ms: 0, count: 1, first: "2026-01-01T10:00:00Z", last: "2026-01-01T10:00:05Z", page: "/shop/", places: [], stack: "", ...more });
const place = (file, line, own = true) => ({ file, line, code: `code of ${line}`, own });
const app = { page: true, framework: "Vue", why: "", url: "http://localhost/shop/" };
const shown = (view, more) => ({ app, view: view && { on: true, pages: 1, noMap: false, problems: [], ...view }, error: "", starting: false, ...more });

test("only a service with a page has the tab; asked again when its container changes", async () => {
  const p = page({ FrontendApp: async () => app });
  p.state.tab = "logs";
  assert.equal(p.frontendTab({ name: "gateway", generated: true }), false);
  assert.equal(p.frontendTab(service()), false);
  await settle();
  assert.equal(p.frontendTab(service()), true);
  assert.deepEqual(p.calls, ["FrontendApp /w shop", "refresh"]);
  assert.equal(p.frontendTab(service("c2")), true);
  await settle();
  assert.deepEqual(p.calls.slice(2, 4), ["FrontendRebuilt /w shop", "FrontendApp /w shop"]); // its scripts may be others
  p.state.workspace.root = "/other";
  assert.equal(p.frontendTab(service("c2")), false);
});

test("before it is turned on, or why it cannot be", () => {
  const { feHTML } = page();
  assert.equal(feHTML(shown(null)), "loading");
  const off = feHTML(shown({ on: false }));
  assert.match(off, /aria-checked="false" data-fe="start"/);
  assert.match(off, /See what goes wrong in the page/);
  assert.doesNotMatch(off, /data-open/);
  for (const [why, words] of Object.entries({ stopped: /not running/, ide: /runs in your IDE/, gateway: /not Traefik/, route: /none of its routes/, "<new>": /&lt;new&gt;/ })) {
    const html = feHTML(shown({ on: false }, { app: { ...app, why } }));
    assert.match(html, words);
    assert.doesNotMatch(html, /switch/);
  }
  // What was found stays readable when the service stops.
  assert.match(feHTML(shown({ problems: [problem()] }, { app: { ...app, why: "stopped" } })), /TypeError: x/);
});

test("waiting for the page, no error yet, an error of Rıhtım's own", () => {
  const { feHTML } = page();
  assert.match(feHTML(shown({ pages: 0 })), /Waiting for the page.*reload it/);
  assert.match(feHTML(shown({})), /No error so far/);
  assert.match(feHTML(shown({}, { error: "<b>" })), /note error">&lt;b&gt;/);
  assert.match(feHTML(shown({}, { starting: true })), /disabled.*Ending…/);
  assert.match(feHTML(shown({ noMap: true })), /--sourcemap/);
});

test("a problem: once with its count, its lines, and nothing of the page taken as HTML", () => {
  const { feHTML, FE } = page();
  const list = [problem({ count: 5, text: "<img src=x onerror=1>", places: [place("src/a.js", 6), place("src/App.vue", 9), place("src/<c>.js", 1)] }), problem({ id: 2, kind: "http", method: "GET", url: "/api/orders/1", status: 404, ms: 12 }),
    problem({ id: 3, kind: "http", method: "GET", url: "/api/x", status: 500 }), problem({ id: 4, kind: "load", text: "img", url: "/logo.png" })];
  let html = feHTML(shown({ problems: list }));
  assert.match(html, /4 problems <small>came 8 times/);
  assert.match(html, /<b>5 times<\/b>/);
  assert.match(html, /src\/a\.js:6.*src\/App\.vue:9/s);
  assert.doesNotMatch(html, /<img|<c>|c&gt;\.js/); // the third line waits for "More"
  assert.match(html, /fe-kind mild">404/);
  assert.match(html, /fe-kind ">500/);
  assert.match(html, /Did not load.*\/logo\.png/s);
  assert.equal(html.match(/data-fe-more/g).length, 1);
  FE.open[1] = true;
  html = feHTML(shown({ problems: list }));
  assert.match(html, /src\/&lt;c&gt;\.js:1/);
  assert.match(html, />Less</);
});

test("what a request without an answer tells", () => {
  const { feHint } = page(), hint = (url, status = 0) => feHint(problem({ kind: "http", url, status }));
  for (const u of ["http://localhost:8080/api", "http://127.0.0.1/api", "https://localhost"]) assert.match(hint(u), /past the gateway/, u);
  assert.match(hint("https://localhost.example/api"), /CORS/);
  assert.match(hint("/api"), /No answer came/);
  assert.equal(hint("http://localhost:8080/api", 500), "");
});

test("the text to copy", () => {
  const { feText } = page();
  const text = feText(problem({ kind: "http", method: "GET", url: "/api/x", status: 500, count: 3, places: [place("src/a.js", 6)] }));
  assert.match(text, /^500: GET \/api\/x\n3 times, last at .*, on \/shop\/\n {4}src\/a\.js:6 {2}code of 6$/);
});

test("it is read again only while it collects and is looked at", async () => {
  const p = page({ FrontendSeen: async () => ({ on: true, pages: 1, problems: [problem()] }) });
  p.feOf("shop").app = app;
  await p.feLook("shop");
  assert.deepEqual(p.timers, [1500]);
  assert.match(p.box.innerHTML, /TypeError: x/);
  p.state.tab = "logs";
  await p.feLook("shop");
  assert.equal(p.timers.length, 1);
});

test("turned on, cleared and copied", async () => {
  let broken = false;
  const view = { on: true, pages: 1, problems: [problem()] };
  const p = page({ FrontendCollect: async (_r, _n, on) => ({ ...view, on }), FrontendClear: async () => ({ ...view, problems: [] }), FrontendHide: async (t) => { if (broken) throw new Error("no stand-ins"); return `hidden ${t}`; } });
  p.feOf("shop").app = app;
  await p.press({ fe: "start" });
  assert.equal(p.calls[0], "FrontendCollect /w shop true");
  assert.equal(p.feOf("shop").starting, false);
  await p.press({ feCopy: "1" });
  assert.match(p.calls[1], /^FrontendHide Code error: TypeError: x/);
  assert.match(p.calls[2], /^CopyText hidden Code error: TypeError: x/);
  broken = true; // nothing is copied as it is
  await p.press({ feCopy: "1" });
  assert.match(p.calls.at(-1), /^toast Could not do that/);
  assert.equal(p.calls.filter((c) => c.startsWith("CopyText")).length, 1);
  await p.press({ feMore: "1" });
  assert.equal(p.FE.open[1], true);
  await p.press({ fe: "clear" });
  assert.match(p.box.innerHTML, /No error so far/);
  await p.press({ fe: "stop" });
  assert.equal(p.calls.at(-1), "FrontendCollect /w shop false");
});

const speed = (kind, more) => problem({ kind, text: "", times: 0, distinct: 0, wait: 0, size: 0, natural: "", shown: "", ...more });

test("errors and speed have a list each, with their counts", async () => {
  const view = { on: true, pages: 1, problems: [problem(), speed("repeat", { id: 2, method: "GET", url: "/stock/1.json", times: 8, distinct: 8 }), speed("freeze", { id: 3, ms: 900, places: [place("src/sum.js", 5)] })] };
  const p = page();
  Object.assign(p.feOf("shop"), { app, view });
  let html = p.feHTML(shown(view));
  assert.match(html, /Errors <span class="fe-n">1<.*Performance <span class="fe-n">2</);
  assert.match(html, /TypeError: x/);
  assert.doesNotMatch(html, /stock/);
  await p.press({ fePane: "speed" });
  html = p.box.innerHTML;
  assert.match(html, /2 findings/);
  assert.match(html, /8×.*GET \/stock\/1\.json.*Asked 8 times/s);
  assert.match(html, /The page froze.*900 ms.*src\/sum\.js:5.*Web Worker/s);
  assert.doesNotMatch(html, /TypeError/);
  assert.match(p.feHTML(shown({ problems: [problem()] })), /Nothing slow so far/);
});

test("what can be done about something slow", () => {
  const { feAdvice, feText } = page(), of = (kind, more) => feAdvice(speed(kind, more));
  assert.match(of("repeat", { times: 2, distinct: 1 }), /very same request, 2 times/);
  assert.match(of("slow", { ms: 1200, wait: 1000, text: "db 950 ms" }), /server took 1000 ms.*Performance tab.*says: db 950 ms\./);
  assert.match(of("slow", { ms: 3000, wait: 100, size: 9e6 }), /The answer is 9000000 B/);
  assert.match(of("slow", { ms: 3000, wait: 100, size: 90 }), /only 100 ms/);
  assert.equal(of("slow", { ms: 3000 }), "The answer took 3000 ms.");
  assert.match(of("image", { natural: "2400×1600", shown: "120×80", size: 5 }), /2400×1600 pixels, shown with 120×80 \(5 B\)/);
  assert.match(of("freeze", { ms: 300, places: [place("react-dom.js", 1, false)] }), /inside a library/);
  assert.equal(of("freeze", { ms: 300 }), "The page did not react for 300 ms.");
  assert.match(feText(speed("slow", { method: "GET", url: "/api/x", ms: 1200, wait: 1000 })), /^Slow request, 1200 ms: GET \/api\/x\n.*\nThe server took 1000 ms/);
});

const check = (kind, ok, more) => ({ kind, ok, names: [], places: [], size: 0, small: 0, nginx: false, ...more });

test("checks are made when their pane is opened, and again on demand", async () => {
  let n = 0;
  const p = page({ FrontendCheck: async () => ({ dev: false, scripts: 2, root: "/", list: [check("cache", ++n > 1, { names: ["/shop/a.js"] }), check("stale", true), check("later", false)] }) });
  Object.assign(p.feOf("shop"), { app, view: { on: false, pages: 0, problems: [] } });
  await p.press({ fePane: "checks" });
  await settle();
  assert.match(p.box.innerHTML, /1 findings.*2 scripts read.*data-check="cache".*\/shop\/a\.js.*fe-good.*A new version is seen/s);
  assert.doesNotMatch(p.box.innerHTML, /later|See what goes wrong/);
  await p.press({ fe: "check" });
  await settle();
  assert.match(p.box.innerHTML, /Nothing to change/);
  assert.equal(n, 2);
});

test("a check that fails says so and does not go round in circles", async () => {
  let n = 0;
  const p = page({ FrontendCheck: async () => { n++; throw "the page answers <500>"; } });
  Object.assign(p.feOf("shop"), { app, view: { on: false, problems: [] } });
  await p.press({ fePane: "checks" });
  await settle();
  assert.match(p.box.innerHTML, /note error">the page answers &lt;500&gt;/);
  assert.equal(n, 1);
});

test("checks: a dev server has none, another gateway still has them, the settings only for nginx", () => {
  const { feHTML, FE, FE_CHECKS } = page(), view = { on: false, problems: [] };
  FE.pane = "checks";
  const of = (c, a = app) => feHTML({ app: a, view, error: "", checks: { dev: false, scripts: 1, root: "/shop/", list: [], ...c } });
  assert.match(of({ dev: true }), /A development server/);
  FE.pane = "errors";
  assert.match(of({}, { ...app, why: "gateway" }), /not Traefik.*Nothing to change/s);
  assert.doesNotMatch(of({}, { ...app, why: "ide" }), /Nothing to change/);
  FE.pane = "checks";
  assert.match(of({ list: [check("deep", false, { names: ["/shop/x"], nginx: true })] }), /location \/shop\/ \{ try_files \$uri \/shop\/index\.html; \}/);
  assert.doesNotMatch(of({ list: [check("deep", false, { names: ["/shop/x"] })] }), /try_files/);
  for (const [kind, k] of Object.entries(FE_CHECKS)) for (const s of [k.good(), k.bad(), k.text(check(kind, false, { names: ["a"] }))]) assert.doesNotMatch(s, /undefined|\{\d\}/);
});

test("a slow request leads to the service that answers it and to its query", () => {
  const { feHTML, FE, feText } = page();
  FE.pane = "speed";
  const p = speed("slow", { method: "GET", url: "/api/orders", ms: 1600, wait: 1500, service: "api", behind: { db: "db", query: "select <x> from orders where id = ?", ms: 900, lock: false, by: "" } });
  const html = feHTML(shown({ problems: [p] }));
  assert.match(html, /Answered by <button class="link" data-pm-service="api".*ran this query on db, for 900 ms.*select &lt;x&gt; from orders/s);
  assert.match(feText(p), /Answered by api\nMeanwhile it ran.*\n {4}select <x>/);
  p.behind = { ...p.behind, lock: true, by: "jobs" };
  assert.match(feHTML(shown({ problems: [p] })), /waited for 900 ms: another transaction \(jobs\)/);
});

test("a failed request leads to the log; one the page's own server answered says why", () => {
  const { feHTML } = page(), of = (more) => feHTML(shown({ problems: [problem({ kind: "http", method: "GET", url: "/api/x", status: 404, ...more })] }));
  assert.match(of({ service: "api" }), /data-fe-log="api"/);
  assert.match(of({ service: "shop" }), /no route of the gateway leads this address/);
  assert.doesNotMatch(of({ service: "shop", status: 500 }), /no route of the gateway|data-fe-log/);
  assert.doesNotMatch(of({ service: "" }), /Answered by/);
});

test("a slow request shows how much of its time was the server's", () => {
  const { feHTML, FE } = page(), of = (more) => feHTML(shown({ problems: [speed("slow", { method: "GET", url: "/api/x", ms: 1600, ...more })] }));
  FE.pane = "speed";
  assert.match(of({ wait: 1200 }), /width:75\.0%.*Server 1200 ms · network and browser 400 ms/s);
  assert.doesNotMatch(of({ wait: 0 }), /fe-split/, "not known");
  assert.match(of({ wait: 0 }), /fe-kind mild">Slow request<.*fe-measure">1600 ms/s);
});

test("two builds side by side: only a real difference is told", () => {
  const { feCompare } = page(), now = { shown: 500, load: 900, requests: 12, size: 90000, frozen: 0 };
  assert.equal(feCompare({ visits: [] }), "");
  assert.match(feCompare({ visits: [{ page: "/<x>/", count: 1, now, before: null }] }), /\/&lt;x&gt;\/.*Build the service again/s);
  const html = feCompare({ visits: [{ page: "/", count: 3, now, before: { shown: 1500, load: 930, requests: 4, size: 90100, frozen: 0 } }] });
  assert.match(html, /class="better">500 ms <small>was 1500 ms/);
  assert.match(html, /class="">900 ms</);
  assert.match(html, /class="worse">12 <small>was 4</);
  assert.match(html, /class="">90000 B</);
});

test("the text for an AI has the open list, without what is over", () => {
  const { feForAI, FE } = page(), a = { app, checks: null, view: { problems: [problem(), problem({ id: 2, text: "gone", old: true }), speed("freeze", { ms: 300 })] } };
  FE.pane = "errors";
  assert.match(feForAI(a), /\(Vue\).*stand-ins.*1\. Code error: TypeError: x/s);
  assert.doesNotMatch(feForAI(a), /gone|froze/);
  FE.pane = "speed";
  assert.match(feForAI(a), /1\. The page froze, 300 ms\n/);
});

test("what the scripts are made of", () => {
  const { feHTML, FE } = page(), of = (parts) => feHTML({ app, view: { on: false, problems: [] }, error: "", checks: { dev: false, scripts: 1, root: "/", list: [], parts } });
  FE.pane = "checks";
  const html = of([{ name: "vue", size: 750 }, { name: "", size: 200 }, { name: "?", size: 50 }]);
  assert.match(html, /1000 B, before compression.*vue.*max="750" value="750".*75%.*Your own code.*20%.*The rest.*5%/s);
  assert.doesNotMatch(of([]), /made of/);
});
