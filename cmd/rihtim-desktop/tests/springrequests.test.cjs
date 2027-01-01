// Run with node --test cmd/rihtim-desktop/tests/springrequests.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/springrequests.js"), "utf8");
const DOC = { openapi: "3.1.0", paths: {} };
const ready = (more) => ({ state: "ready", where: "container", source: "demo/shop", base: "http://shop:8080", document: JSON.stringify(DOC), login: {}, ...more });

// page is the window with one Spring service; answers: what the app gives; datacc: how its page answers.
function page(answers = {}, datacc = () => ({})) {
  const calls = [], toasts = [], sent = [], panels = [];
  const element = () => {
    const on = {};
    return { on, open: false, innerHTML: "", style: {}, setAttribute() {}, addEventListener: (k, f) => { on[k] = f; }, querySelector: () => null, querySelectorAll: () => [], remove() {},
      showModal() { this.open = true; }, close() { this.open = false; on.close(); } };
  };
  const context = vm.createContext({
    __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
    esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    state: { workspace: { root: "/w", project: "demo" }, view: "service", selected: "shop" },
    svc: (name) => (name === "shop" ? { name, label: "Shop" } : undefined), springTab: () => true, refreshService() {}, URL, Date, Promise,
    EXP_KINDS: { http: { icon: "" } }, XP: { sessions: {} }, PN: { places: {} }, panelKey: (v, n) => `${v}:${n}`, panelsAt: () => panels, panelScreen: () => "service:shop",
    panelGo: (id) => calls.push(`go ${id}`), toast: (...a) => toasts.push(a[0]), task: async (...a) => { calls.push(a.join(" ")); return true; },
    closeExplorer: (id) => { calls.push(`close ${id}`); delete context.XP.sessions[id]; panels.length = 0; },
    showSession: (s) => { context.XP.sessions[s.id] = { phase: "ready", ...s }; panels.push({ id: s.id, type: "http", phase: "ready" }); },
    panelKeyFrames: () => Object.keys(context.XP.sessions).map((id) => ({ dataset: { xpFrame: id }, src: "http://127.0.0.1:1/", contentWindow: { postMessage(msg) {
      sent.push({ ...msg, panel: id });
      const answer = datacc(msg);
      if (answer) context.rqAnswered({ id: msg.id, ...answer });
    } } })),
    setTimeout: (fn, ms) => setTimeout(fn, Math.min(ms, 2)), clearTimeout,
    document: { addEventListener() {}, createElement: element, body: { append() {} } },
    api: () => new Proxy({}, { get: (_, fn) => async (...args) => { calls.push([fn, ...args].join(" ")); const a = answers[fn]; return typeof a === "function" ? a(...args) : a; } }),
  });
  vm.runInContext(src + "\nObject.assign(this, { RQ, springRequests, requestsButton, rqAnswered, rqRefresh, rqSend, rqHTML, rqFoot, rqClick, requestsTaskDone });", context);
  // press is a click on a button of the question.
  const press = (what) => context.rqClick({ preventDefault() {}, target: { closest: (q) => (q === "[data-rq-do]" ? { dataset: { rqDo: what } } : null) } });
  return Object.assign(context, { calls, toasts, sent, panels, press });
}
const until = async (ok) => { for (let i = 0; i < 400 && !ok(); i++) await new Promise((r) => setTimeout(r, 2)); assert.ok(ok()); };

test("a running Spring service has the button, until its requests are open", () => {
  const p = page();
  assert.match(p.requestsButton({ name: "shop", container: { state: "running" } }), /data-rq-open="shop"/);
  assert.match(p.requestsButton({ name: "shop", where: "host" }), /data-rq-open/);
  assert.equal(p.requestsButton({ name: "shop", container: { state: "exited" } }), "");
  p.panels.push({ id: "s1", type: "http" });
  assert.equal(p.requestsButton({ name: "shop", container: { state: "running" } }), "");
  p.springTab = () => false;
  assert.equal(p.requestsButton({ name: "x", container: { state: "running" } }), "");
});

test("the requests are given to datacc with the login, until it answers", async () => {
  let asked = 0;
  const p = page({ SpringRequests: ready({ login: { token: "t" } }), OpenHTTP: { id: "s1" } }, () => (++asked < 3 ? null : {}));
  await p.springRequests("shop");
  assert.deepEqual(p.calls, ["SpringRequests /w shop false", "OpenHTTP /w shop"]);
  assert.equal(p.sent.length, 3);
  assert.equal(new Set(p.sent.map((m) => m.id)).size, 1);
  const { id, panel, ...message } = p.sent[0];
  assert.deepEqual(JSON.parse(JSON.stringify(message)), { type: "http-open", source: "demo/shop", name: "Shop", base: "http://shop:8080", document: DOC, login: { token: "t" } });
  assert.deepEqual(JSON.parse(JSON.stringify(p.PN.places.s1)), { view: "service", name: "shop", label: "Shop" });
  assert.deepEqual(p.toasts, []);
});

test("an open panel is used again, unless the service runs elsewhere now", async () => {
  let where = "container", n = 0;
  const p = page({ SpringRequests: () => ready({ where }), OpenHTTP: () => ({ id: `s${++n}` }) });
  await p.springRequests("shop");
  await p.springRequests("shop");
  assert.deepEqual(p.sent.map((m) => m.panel), ["s1", "s1"]);
  where = "ide";
  await p.springRequests("shop");
  assert.ok(p.calls.includes("close s1"));
  assert.equal(p.sent.at(-1).panel, "s2");
});

test("what datacc refuses, and an older one that never answers, are told", async () => {
  for (const [error, text] of [["document", /could not be given/], ["off", /could not be given/]]) {
    const p = page({ SpringRequests: ready(), OpenHTTP: { id: "s1" } }, () => ({ error }));
    await p.springRequests("shop");
    assert.match(p.toasts.join(), text);
  }
  const p = page({}, () => null);
  p.showSession({ id: "s1" });
  assert.equal(await p.rqSend("s1", {}, 2, 10), "old");
  p.XP.sessions.s1.phase = "error";
  assert.equal(await p.rqSend("s1", {}, 2, 10), "gone");
});

test("datacc's update reads the same service again, with the list it was made of", async () => {
  const p = page({ SpringRequests: ready({ listed: true }), OpenHTTP: { id: "s1" } });
  await p.springRequests("shop", { list: true });
  assert.deepEqual(p.toasts, ["Only the addresses are there"]);
  await p.rqRefresh({ source: "demo/shop" }, { id: "s1" });
  assert.equal(p.calls.filter((c) => c === "SpringRequests /w shop true").length, 2);
  assert.equal(p.sent.length, 2);
  // After the window was loaded again only the collection knows its service.
  p.RQ.at = {};
  await p.rqRefresh({ source: "demo/shop" }, { id: "s1" });
  assert.equal(p.sent.length, 3);
  p.rqRefresh({ source: "other/shop" }, { id: "s1" });
  assert.equal(p.sent.length, 3);
  assert.equal(p.toasts.at(-1), "The requests were not updated");
});

test("a closed Swagger is opened only once it was agreed to, and read when the service is up", async () => {
  let n = 0;
  const views = [{ state: "closed", where: "container" }, { state: "", where: "" }, { state: "starting", where: "container" }, ready(), ready()];
  const p = page({ SpringRequests: () => views[n++], OpenHTTP: { id: "s1" } });
  await p.springRequests("shop");
  assert.deepEqual(p.calls, ["SpringRequests /w shop false"]);
  assert.match(p.RQ.dialog.el.innerHTML, /Swagger is closed in this service[^]*data-rq-do="open"/);
  await p.press("open");
  assert.equal(p.calls.at(-1), "SpringDocsOpen /w shop true");
  assert.match(p.RQ.dialog.el.innerHTML, /Waiting for Shop to start/);
  p.requestsTaskDone({ service: "other" });
  assert.equal(n, 1);
  p.requestsTaskDone({ service: "shop" });
  await until(() => p.sent.length > 0);
  assert.equal(p.RQ.dialog, null);
});

test("a question that was closed opens nothing later, and a failed restart says why", async () => {
  let n = 0;
  const p = page({ SpringRequests: () => (n++ ? ready() : { state: "missing", where: "container", canAdd: true }), OpenHTTP: { id: "s1" } });
  await p.springRequests("shop");
  await p.press("add");
  assert.equal(p.calls.at(-1), "SpringDocsAdd /w shop true");
  p.requestsTaskDone({ service: "shop", error: "it went <back>" });
  assert.match(p.RQ.dialog.el.innerHTML, /It did not work[^]*it went &lt;back&gt;/);
  await p.press("close");
  p.requestsTaskDone({ service: "shop" });
  assert.equal(p.sent.length, 0);
  assert.equal(n, 1);
});

test("a login is given to the app alone", async () => {
  let n = 0;
  const p = page({ SpringRequests: () => (n++ ? ready() : { state: "login", where: "container" }), OpenHTTP: { id: "s1" }, SpringDocsLogin: null });
  await p.springRequests("shop");
  const el = p.RQ.dialog.el, fields = { user: "u", password: "p" };
  assert.match(el.innerHTML, /asks for a login[^]*name="password"/);
  el.querySelector = (q) => { const name = /name="(\w+)"/.exec(q); return name ? { value: fields[name[1]] || "" } : { focus() {} }; };
  let got;
  const api = p.api;
  p.api = () => new Proxy({}, { get: (_, fn) => (...a) => { if (fn === "SpringDocsLogin") got = a[2]; return api()[fn](...a); } });
  await p.press("login");
  assert.deepEqual({ ...got }, { user: "u", password: "p" });
  assert.equal(p.sent.length, 1);
});

test("each thing in the way has its question", () => {
  const { rqHTML } = page();
  const ask = (view, more) => rqHTML({ view, ...more }, "Sh<op");
  const cases = [
    [{ state: "closed", where: "container" }, /Open it in this workspace alone/, ["close", "open"]],
    [{ state: "closed", where: "container", opened: true }, /keeps it closed/, ["close", "undo", "look"]],
    [{ state: "closed", where: "container", added: true }, /does not show its requests/, ["close", "undo", "look"]],
    [{ state: "closed", where: "ide", values: { A: "true" } }, /A=true/, ["close", "look"]],
    [{ state: "missing", where: "ide", values: { A: "true" }, canList: true }, /springdoc-openapi/, ["close", "list", "look"]],
    [{ state: "missing", where: "container", canAdd: true }, /can add springdoc/, ["close", "add"]],
    [{ state: "missing", where: "container", canAdd: true, canList: true }, /addresses alone/, ["close", "list", "add"]],
    [{ state: "missing", where: "container", canOpen: true }, /Its Actuator can give/, ["close", "openlist"]],
    [{ state: "missing", where: "container" }, /springdoc-openapi/, ["close", "look"]],
    [{ state: "login", where: "container", refused: true }, /refused this login/, ["close", "login"]],
    [{ state: "failed", where: "container", reason: "500: <x>" }, /500: &lt;x&gt;/, ["close", "look"]],
    [{ state: "starting", where: "container" }, /still starting/, ["close", "look"]],
    [{ state: "", where: "" }, /not running/, ["close", "look"]],
  ];
  for (const [view, text, buttons] of cases) {
    const html = ask(view);
    assert.match(html, text, JSON.stringify(view));
    assert.deepEqual([...html.matchAll(/data-rq-do="(\w+)"/g)].map((m) => m[1]), buttons, JSON.stringify(view));
    assert.ok(!html.includes("<op"), "a name is text");
  }
  assert.match(ask({ state: "login", where: "container" }, { token: true }), /name="token"/);
});

test("what was opened or added can be taken back on the Spring tab", () => {
  const { rqFoot } = page();
  assert.equal(rqFoot({ view: {} }), "");
  assert.equal(rqFoot({ view: null }), "");
  assert.match(rqFoot({ view: { docsOpened: true } }), /data-rq-undo="open"/);
  assert.match(rqFoot({ view: { docsAdded: true } }), /data-rq-undo="add"/);
});
