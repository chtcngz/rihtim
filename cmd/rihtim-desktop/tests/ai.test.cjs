// Run with node --test cmd/rihtim-desktop/tests/ai.test.cjs
// The Errors tab's list, the box that says why a service fails, and the talk with the AI.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8").replace(/\r\n/g, "\n");
const app = read("app.js");
const parser = app.slice(app.indexOf("const LOG_TIME"), app.indexOf("\n}\n", app.indexOf("function parseLines(")) + 3);
const plain = (x) => JSON.parse(JSON.stringify(x));

// The two files with no page: what they ask of the Go side is kept in x.asked.
function world({ texts = [], container = {}, ready = true, docker = {}, where = "down" } = {}) {
  const asked = [], stopped = [], handlers = {};
  const x = vm.createContext({
    asked, stopped, handlers, setTimeout: () => 0, clearTimeout() {}, Date,
    __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]), LANG: "en", ago: () => "just now",
    esc: (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
    document: { addEventListener: (type, fn) => (handlers[type] ||= []).push(fn) }, $: () => null, getSelection: () => null, toast() {}, IC: {},
    localStorage: { getItem: () => null, setItem: (k, v) => { x.kept = v; }, removeItem: () => { x.kept = ""; } },
    state: { view: "service", tab: "errors", selected: "api", logs: { service: "api", stream: 1, held: [], older: "start", settled: true } },
    dockerContainerOf: () => docker, paintLogNote() {}, liveLines: (l) => l.lines,
    api: () => ({ AskAI: async (id, model, q) => { asked.push({ id, model, q: plain(q) }); return x.answer ? x.answer() : { text: "sent text", hidden: 2 }; }, StopLogs: (id) => stopped.push(id), ServiceWhy: async () => x.why, AIReady: async () => true, AIModels: async () => x.models, AIGoes: async () => x.goes, AIPreview: async (id) => { x.previewed = id; return { text: "all <of> it", hidden: 1 }; } }),
  });
  x.service = { name: "api", label: "Api", where, container: { id: "c1", state: "exited", ...container } };
  x.svc = (name) => ({ api: x.service, db: { name: "db", label: "Database" } }[name]);
  vm.runInContext(parser + read("errors.js") + read("errtab.js") + read("ai.js")
    + "\nObject.assign(this, { parseLines, ET, AI, etRead, etRowHTML, etLines, etWhyHTML, etLookWhy, etFails, etWhyQuestion, etQuestion, etBadge, aiAsk, aiSend, aiEvent, aiEnd, aiStop, aiHTML, aiTurnHTML, aiSentText, aiRefHTML, aiAskLines, aiReset, aiChoose, aiMenuHTML, aiLoadModels, AI_NAME, aiSetFirst, aiSetLang, aiLook, aiLookWhere, aiGoesText, aiButton, aiAgreeHTML });\naiAgree = (seen) => { this.seen = seen; return this.agree(); };", x);
  x.AI.ready = ready;
  x.lines = (list) => { x.state.logs.lines = x.parseLines(list.map((t, i) => `2026-12-30T10:00:${String(i % 60).padStart(2, "0")}.000000000Z ${t}`), ""); };
  x.lines(texts);
  return x;
}
const chat = (x) => x.AI.chats.get("api");
const LOG = ["INFO one", "INFO two", "ERROR pool is empty", "java.lang.XException: no", "\tat a.B.c(B.java:1)", "WARN slow", "INFO three", "ERROR <img src=x onerror=alert(1)>"];

test("a question holds the error, what is around it, and nothing the Go side does not know", async () => {
  const x = world({ texts: LOG });
  x.etRead("api");
  const e = x.ET.lists.error.find((one) => /pool/.test(one.title));
  await x.aiAsk(x.etQuestion(e, "api", "error"));
  const [{ q }] = x.asked, bare = (l) => l.map((t) => t.replace(/^\S+ /, ""));
  assert.deepEqual([q.service, q.kind, q.title, q.count], ["api", "error", "pool is empty (java.lang.XException: no)", 1]);
  assert.deepEqual([bare(q.before), bare(q.lines), bare(q.after)], [["INFO one", "INFO two"], ["ERROR pool is empty", "java.lang.XException: no", "\tat a.B.c(B.java:1)"], ["WARN slow", "INFO three", "ERROR <img src=x onerror=alert(1)>"]]);
  assert.deepEqual([q.talk, q.now, "sent" in q], [[], "", false]);
  assert.equal(x.aiSentText(chat(x)), "8 lines were sent, 2 secrets hidden");
});

test("the next question goes with the talk so far; a failed answer is no part of it", async () => {
  const x = world({ texts: LOG });
  await x.aiAskLines(x.etLines().slice(0, 2));
  const first = chat(x).turns[0].id;
  x.aiEvent({ id: first, text: "half" });
  x.aiEnd({ id: first, text: "whole", model: "qwen" });
  await x.aiSend(chat(x), "and now?");
  assert.deepEqual([x.asked[1].q.kind, x.asked[1].q.now, x.asked[1].q.talk], ["lines", "and now?", [{ asked: "", answered: "whole" }]]);
  x.aiEnd({ id: x.asked[1].id, error: "API Error: 401" });
  assert.match(x.aiTurnHTML(chat(x).turns.at(-1), true), /401[\s\S]*data-ai="again"/);
  await x.aiSend(chat(x), "and now?");
  assert.deepEqual([x.asked[2].q.talk, chat(x).turns.length, chat(x).model], [[{ asked: "", answered: "whole" }], 2, "qwen"]);
});

test("what it said before it looked something up is not the answer; a new question or another workspace stops it", async () => {
  const x = world({ texts: LOG });
  await x.aiAskLines(x.etLines());
  const { id } = chat(x).turns[0];
  x.aiEvent({ id, text: "Let me look." });
  x.aiEvent({ id, tool: "service_settings", about: "db" });
  x.aiEvent({ id, text: "It is the port." });
  assert.deepEqual([chat(x).turns[0].text, plain(chat(x).turns[0].looks)], ["It is the port.", ["Looked at the settings of Database"]]);
  await x.aiAskLines(x.etLines());
  assert.deepEqual(x.stopped, [id]);
  x.aiEnd({ id, text: "too late" });
  assert.equal(chat(x).turns.length, 1);
  assert.equal(chat(x).turns[0].text, "");
  x.aiReset();
  assert.deepEqual([x.stopped.length, x.AI.chats.size], [2, 0]);
});

test("one stopped before the Go side had begun is stopped there too, and not started is told", async () => {
  const x = world({ texts: LOG });
  let go;
  x.answer = () => new Promise((done) => { go = done; });
  const asking = x.aiAsk({ service: "api", kind: "why", title: "", lines: ["x"], sent: 1 });
  x.aiStop(chat(x));
  go({ text: "t", hidden: 0 });
  await asking;
  await new Promise(setImmediate);
  assert.equal(x.stopped.length, 2);
  x.answer = async () => { throw "the Claude CLI is not installed on this computer"; };
  await x.aiSend(chat(x), "");
  assert.match(x.aiTurnHTML(chat(x).turns.at(-1), true), /not installed/);
});

test("an answer is shown as Markdown, and nothing in it becomes a tag", () => {
  const { aiHTML } = world();
  const html = aiHTML("## Why\nThe **port** is `<b>5433</b>`.\n\n1. Open *it*:\n\n```diff\n- A=<1>\n+ A=2\n```\n\n2. Start it.\n- one\n  more\n\n<script>alert(1)</script> [x](javascript:alert(1))");
  assert.equal(html, '<h4>Why</h4><p>The <b>port</b> is <code>&lt;b&gt;5433&lt;/b&gt;</code>.</p><ol><li>Open *it*:</li></ol>'
    + '<div class="ai-code"><span class="d">- A=&lt;1&gt;</span>\n<span class="a">+ A=2</span></div><ol start="2"><li>Start it.</li></ol><ul><li>one<br>more</li></ul>'
    + "<p>&lt;script&gt;alert(1)&lt;/script&gt; [x](javascript:alert(1))</p>");
  assert.match(aiHTML("```\nhalf"), /<div class="ai-code">half<\/div>/);
});

test("the list: closed and opened, with the button only where there is a CLI, and no tag of the log's", () => {
  for (const ready of [true, false]) {
    const x = world({ texts: LOG, ready });
    x.etRead("api");
    const [bad, pool] = x.ET.lists.error;
    x.ET.open = new Set([pool.key]);
    const html = x.etRowHTML(bad, x.etLines()) + x.etRowHTML(pool, x.etLines());
    assert.doesNotMatch(html, /<img/);
    assert.equal(/Ask the AI/.test(html), ready);
    assert.match(html, /aria-expanded="false"[\s\S]*aria-expanded="true"[\s\S]*class="e">ERROR pool is empty<[\s\S]*class="f">[\s\S]*Show in the log/);
    assert.match(x.etBadge(x.service), />2</);
  }
});

test("a long trace is opened short, and whole when asked", () => {
  const x = world({ texts: ["INFO a", "ERROR big", ...Array.from({ length: 40 }, (_, i) => `\tat a.B.c${i}(B.java:${i})`), "INFO z"] });
  x.etRead("api");
  const [e] = x.ET.lists.error, count = () => (x.etRowHTML(e, x.etLines()).match(/class="[ef]"/g) || []).length;
  x.ET.open = new Set([e.key]);
  assert.match(x.etRowHTML(e, x.etLines()), /29 more lines/);
  assert.equal(count(), 12);
  x.ET.long.add(e.key);
  assert.equal(count(), 41);
});

test("lines kept from a container that is gone are not listed", () => {
  const x = world({ texts: LOG });
  x.state.logs.stale = true;
  x.etRead("api");
  assert.equal(x.ET.lists.error.length, 0);
});

test("the box over the log: the cause with the way to its error, another service's, and one not known", async () => {
  const x = world({ texts: LOG });
  const box = async (why) => { x.ET.why.clear(); x.why = { lines: [], advice: [], ...why }; await x.etLookWhy(x.service); return x.etWhyHTML(x.service, "", ""); };
  const at = x.etLines()[2].at;
  assert.match(await box({ cause: "the <pool>", certain: false, at, advice: ["Do it."] }), /Probably: the &lt;pool&gt;[\s\S]*Do it\.[\s\S]*data-er="cause"[\s\S]*data-er="ask-why"/);
  x.etRead("api");
  assert.equal(x.ET.lists.error[0].cause, true, "the cause is not on top");
  assert.deepEqual([x.etWhyQuestion("api").kind, x.etWhyQuestion("api").title], ["error", "pool is empty (java.lang.XException: no)"]);
  assert.match(await box({ cause: "db is down", certain: true, origin: "db", at }), /<b>db is down<\/b>[\s\S]*data-er-service="db">Open Database/);
  const none = await box({ cause: "", lines: ["last <words>"] });
  assert.match(none, /did not recognise[\s\S]*last &lt;words&gt;/);
  assert.doesNotMatch(none, /data-er="cause"/);
  x.etRead("api");
  assert.deepEqual([x.etWhyQuestion("api").kind, x.etWhyQuestion("api").lines.length], ["why", LOG.length]);
  assert.equal(await box({ working: true, cause: "api works." }), "");
});

test("why is asked of a service that fails, once for each failure", async () => {
  for (const [w, fails] of [[{ where: "down" }, true], [{ where: "restarting" }, true], [{ where: "docker", container: { state: "running", health: "unhealthy" } }, true], [{ where: "docker", docker: { crashLoop: true } }, true],
    [{ where: "docker", container: { state: "running" } }, false], [{ where: "stopped" }, false], [{ where: "host", docker: { crashLoop: true } }, false]]) assert.equal(world(w).etFails(world(w).service), fails, JSON.stringify(w));
  const x = world();
  let asks = 0;
  x.api = () => ({ ServiceWhy: async () => { asks++; return { cause: "a", lines: [], advice: [] }; } });
  await x.etLookWhy(x.service);
  await x.etLookWhy(x.service);
  assert.equal(asks, 1);
  x.service.where = "docker";
  await x.etLookWhy(x.service);
  assert.equal(x.etWhyHTML(x.service, "", ""), "", "it works again and the box stays");
});

test("the model chosen here goes with the question, and the same can be asked of another one", async () => {
  const x = world({ texts: LOG });
  await x.aiAskLines(x.etLines());
  assert.equal(x.asked[0].model, "", "without a choice the CLI decides");
  x.aiEnd({ id: x.asked[0].id, text: "a", model: "qwen" });
  x.aiChoose("glm");
  assert.equal(x.kept, "glm");
  assert.match(x.aiTurnHTML(chat(x).turns[0], true), /data-ai="again">Ask glm the same/);
  const { asked } = chat(x).turns.pop(); // as the button does
  await x.aiSend(chat(x), asked);
  assert.deepEqual([x.asked[1].model, x.asked[1].q.talk], ["glm", []]);
  x.aiEnd({ id: x.asked[1].id, text: "b", model: "glm" });
  assert.doesNotMatch(x.aiTurnHTML(chat(x).turns[0], true), /again/);
  x.aiChoose("");
  assert.equal(x.kept, "");
});

test("the menu: the CLI's default on top, what is typed filters, one not on the list is kept, and an error is told", async () => {
  const x = world();
  const names = (html) => [...html.matchAll(/data-ai-model="([^"]*)" aria-pressed="(\w+)"/g)].map((m) => m[1] + (m[2] === "true" ? "*" : ""));
  const m = { server: "llm.local:8080", names: ["a1", "b<2>", "c3", "d4", "e5", "f6", "own"], default: "own" }, menu = { query: "", busy: false };
  assert.deepEqual(names(x.aiMenuHTML(menu, m)), ["*", "a1", "b&lt;2&gt;", "c3", "d4", "e5", "f6"]);
  assert.match(x.aiMenuHTML(menu, m), /7 models on llm\.local:8080[\s\S]*ai-model-find/);
  assert.deepEqual(names(x.aiMenuHTML({ query: "C" }, m)), ["c3"]);
  assert.match(x.aiMenuHTML({ query: "zz" }, m), /No model by that name/);
  x.aiChoose("typed");
  assert.deepEqual(names(x.aiMenuHTML(menu, m)).slice(0, 2), ["", "typed*"]);
  assert.match(x.aiMenuHTML(menu, { names: [], error: "refused <key>" }), /refused &lt;key&gt;[\s\S]*data-ai="type"/);
  x.AI.menu = { query: "" };
  x.models = m;
  await x.aiLoadModels();
  x.models = { names: [], error: "gone" };
  await x.aiLoadModels();
  assert.deepEqual([x.AI.models.names.length, x.AI.models.error], [7, "gone"], "the list of before is lost");
  for (const [name, ok] of [["openai/gpt-oss:120b", true], ["x[1m]", true], ["a b", false], ["-p", false], ['a"', false]]) assert.equal(x.AI_NAME.test(name), ok, name);
});

test("shown before it is sent: nothing goes out until it is agreed to", async () => {
  const x = world({ texts: LOG });
  x.aiSetFirst(true);
  assert.equal(x.kept, "1");
  x.agree = async () => { assert.equal(x.asked.length, 0); return false; };
  await x.aiAskLines(x.state.logs.lines.slice(0, 1));
  const [t] = chat(x).turns;
  assert.deepEqual([x.asked.length, t.over, t.unsent, plain(x.seen)], [0, true, true, { text: "all <of> it", hidden: 1 }]);
  assert.match(x.aiTurnHTML(t, true), /Nothing was sent\..*Try again/);
  x.agree = async () => true;
  await x.aiSend(chat(x), "");
  assert.deepEqual([x.asked.length, x.asked[0].id], [1, x.previewed]);
  // Closed while it was looked at.
  x.agree = async () => { x.aiStop(chat(x)); return true; };
  await x.aiSend(chat(x), "more");
  assert.equal(x.asked.length, 1);
  assert.match(x.aiAgreeHTML({ text: "<b>x</b>", hidden: 2 }), /2 secrets hidden[^]*&lt;b&gt;x[^]*Don't send/);
});

test("the answer's language goes with each question, and is kept", async () => {
  const x = world({ texts: LOG }), lines = x.state.logs.lines.slice(0, 1);
  await x.aiAskLines(lines);
  x.aiSetLang("en");
  assert.equal(x.kept, "en");
  await x.aiAskLines(lines);
  x.aiSetLang("");
  assert.equal(x.kept, "");
  await x.aiAskLines(lines);
  assert.deepEqual(x.asked.map((a) => a.q.lang), ["", "en", ""]);
});

test("where a question goes is said on the button, and before it is sent", async () => {
  const x = world({ ready: false });
  x.goes = { to: "anthropic", name: "", by: "account" };
  await x.aiLook();
  assert.match(x.aiButton(""), /title="[^"]*Anthropic, with the Claude account signed in on this computer/);
  for (const [goes, want] of [[{ to: "server", name: "llm.<b>" }, /go to llm\.&lt;b&gt;, the server/], [{ to: "anthropic", by: "key" }, /Anthropic, with the key/], [{ to: "anthropic", by: "" }, /go to Anthropic\.$/], [{ to: "provider", name: "Amazon Bedrock" }, /Amazon Bedrock/], [{ to: "" }, /^$/]]) {
    x.goes = goes;
    await x.aiLookWhere();
    assert.match(x.aiGoesText(), want);
  }
  x.goes = { to: "server", name: "llm.example" };
  await x.aiLookWhere();
  assert.match(x.aiAgreeHTML({ text: "t", hidden: 0 }), /go to llm\.example/);
  x.lines(LOG);
  x.goes = { to: "anthropic", by: "account" }; // changed since: it is looked at again with each question
  await x.aiAskLines(x.state.logs.lines.slice(0, 1));
  await new Promise((r) => setTimeout(r, 5));
  assert.match(x.aiGoesText(), /Anthropic/);
});

test("with every error open, the list goes through the log once at each paint", () => {
  const kinds = ["pool", "queue", "mail", "stock", "cart"];
  const x = world({ texts: kinds.flatMap((k) => [`ERROR ${k} failed`, "java.lang.XException: no", "\tat a.B.c(B.java:1)", "INFO one"]) });
  const box = {};
  Object.assign(x, { $: (s) => (s === "#er-bar" ? {} : s === "#er-list" ? box : null), morphHTML: (el, html) => { el.html = html; } });
  x.etRead("api");
  x.ET.open = new Set(x.ET.lists.error.map((e) => e.key));
  const blocks = x.erBlocks;
  let looked = 0;
  x.erBlocks = (...a) => { looked++; return blocks(...a); };
  x.etPaintList();
  assert.equal(looked, 1);
  assert.equal(box.html.match(/class="er-d"/g).length, kinds.length);
  for (const k of kinds) assert.match(box.html, new RegExp(`<div class="e">ERROR ${k} failed</div><div class="f">java`));
});
