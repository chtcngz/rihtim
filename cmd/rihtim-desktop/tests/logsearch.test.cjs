// The search of a log past its loaded lines, and the way to a line found and back, in a real browser
// over a log of 30,000 lines that a stand-in for the Go side reads.
// Run with node --test cmd/rihtim-desktop/tests/logsearch.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const read = (name) => readFileSync(require.resolve("../frontend/" + name), "utf8").replace(/\r\n/g, "\n");
const app = read("app.js");
const slice = (a, b) => { const i = app.indexOf(a), j = app.indexOf(b, i); assert.ok(i >= 0 && j > i, a); return app.slice(i, j); };
const code = [
  "const MAX_LOG_LINES = 5000, MAX_OLDER_LINES = 20000, IC = {};", read("kept.js"),
  slice("const $ = (", "\n\n"),
  slice("// --- logs ---", "function renderLogs("),
  slice("// The heads of the log lines", "// Keep a bounded raw tail off screen"),
  slice("// --- pause, the lines", "// Lines a second over which"), slice("// Lines a second over which", "// The notice over the log"),
  slice("function appendLog(", "\nfunction prependLog("), slice("function prependLog(", "\n}\n") + "\n}\n",
  slice("// A scrolled-up log stops following", "// The filter box says"), slice("// The filter box says", "// Sidebar drag"),
].join("\n");

const page = (script) => `<!doctype html><meta charset="utf-8"><style>${read("style.css")}</style><body style="display:block"><div id="host" style="width:900px;height:500px;display:flex;flex-direction:column"></div>
<script>
const __ = (s, ...a) => s.replace(/\\{(\\d)\\}/g, (_, i) => a[i]), toasts = [], calls = [];
const toast = (...a) => toasts.push(a.join(" "));
// Line 1 sets a value, one line in 1000 is an order that failed, with its stack trace.
const stamp = (n) => new Date(Date.UTC(2026, 11, 27) + n).toISOString().replace("Z", "000000Z");
const text = (n) => n === 1 ? "payment.timeout=4711ms" : n % 1000 === 0 ? "ERROR order " + n + " failed" : n % 1000 === 1 ? "    at Shop.pay(Shop.java:" + n + ")" : "INFO order " + n + " handled";
const LOG = []; const write = (k) => { const from = LOG.length; for (let i = 0; i < k; i++) LOG.push(stamp(LOG.length + 1) + " " + text(LOG.length + 1)); return LOG.slice(from); };
write(30000);
const at = (raw) => raw.split(" ")[0];
const go = {
  delay: 0, gone: false, stopped: [],
  StopLogs(id) { go.stopped.push(id); },
  async OlderLogs(name, before, newer, count) { const i = LOG.findIndex((x) => at(x) === before); return { lines: LOG.slice(Math.max(0, i - count), i), start: i <= count }; },
  async SearchLog(id, service, container, q) {
    calls.push(["search", service || container, q.text, q.tail]);
    if (go.delay) await sleep(go.delay);
    if (go.fail) throw go.fail;
    const from = q.tail ? Math.max(0, LOG.length - q.tail) : 0, lines = [], re = q.regex ? new RegExp(q.text, "i") : null;
    let last = -1, n = 0;
    const end = LOG.findIndex((x) => at(x) === q.before);
    for (let i = from; i < end; i++) {
      const t = LOG[i].slice(LOG[i].indexOf(" ") + 1);
      if (!(re ? re.test(t) : t.toLowerCase().includes(q.text.toLowerCase()))) continue;
      const a = Math.max(from, last + 1, i - q.above), b = Math.min(end - 1, i + q.below);
      if (lines.length && a > last + 1) lines.push("");
      for (let k = a; k <= b; k++) lines.push(LOG[k]);
      last = Math.max(last, b);
    }
    return { lines, omitted: 0, omittedAt: 0, read: end - from, start: from === 0 };
  },
  async LogAround(service, container, stamped, before, after) {
    calls.push(["around", stamped && LOG.findIndex((x) => at(x) === stamped) + 1, before, after]);
    if (go.gone) return { lines: LOG.slice(-5), start: true, end: true };
    const i = stamped ? LOG.findIndex((x) => at(x) >= stamped) : 0, a = Math.max(0, i - before), b = Math.min(LOG.length, i + after);
    return { lines: LOG.slice(a, b), start: a === 0, end: b === LOG.length && b - i < after };
  },
};
const api = () => go;
const jsonLogLine = () => false, jsonLogParts = () => [];
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));
const frames = async () => { for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame); };
const until = async (what, f) => { for (let i = 0; i < 300; i++) { if (f()) return; await sleep(20); } throw new Error("never: " + what + " " + JSON.stringify(calls) + toasts + document.querySelector("#log-found")?.innerText); };
</script><script>${code}</script><script>${read("logsearch.js").replace("const SEARCH_TAIL = 100000", "const SEARCH_TAIL = 10000")}</script>
<script>
const state = { logs: { box: "log", service: "shop", stream: 1, settled: true, loaded: true, lines: [], view: [], next: {}, rest: "", older: "more", filter: "", regex: false, context: 0, level: "", follow: true, wrap: false, time: false } };
const l = state.logs, el = () => document.querySelector("#log");
const type = (value) => { document.querySelector("#log-filter").value = l.filter = value; newSearch(l); paintFilter(l); paintLog(l); };
const bar = () => document.querySelector("#log-found").innerText.replace(/\\s+/g, " ").trim();
const seen = () => l.view.filter((x) => !x.note).map((x) => x.text);
const row = (t) => [...document.querySelectorAll("#log .line")].find((x) => x.innerText.trim() === t);
// Where a row is in the view: 0 its top, 1 its bottom.
const place = (t) => { const r = row(t); if (!r) return null; const a = r.getBoundingClientRect(), b = el().getBoundingClientRect(); return (a.top + a.height / 2 - b.top) / b.height; };
const middle = (t) => Math.abs(place(t) - 0.5) < 0.05;
const press = (t) => { const r = row(t), rows = r.parentElement; if (!r.querySelector(".l-go")) throw new Error("no button on " + t); return goToLine(l, rows.lines[[...rows.children].indexOf(r)]); };
(async () => {
  document.querySelector("#host").innerHTML = logToolbar(l) + logBoxHTML(l);
  appendLog(LOG.slice(-1000).join("\\n") + "\\n");
  await frames();
  ${script}
})().then((x) => fetch("/", { method: "POST", body: JSON.stringify(x) }), (e) => fetch("/", { method: "POST", body: JSON.stringify("" + (e.stack || e)) }));
</script>`;

const run = (name, script, want) => test(name, { skip: !hasBrowser && "no browser" }, async (t) => assert.deepEqual(JSON.parse(await runPage(t, page(script))), want));

run("a value set in the first line is found by the search of the whole log, shown in its place, and the search comes back", `
  const got = {};
  type("PAYMENT.timeout");
  got.first = bar();
  await until("the last lines searched", () => /Only the last/.test(bar()));
  got.partly = [bar(), seen().length, document.querySelector("#log .empty").innerText, calls.map((c) => c[3])];
  await searchLog(l, true);
  got.whole = [bar(), seen(), document.querySelector("#log-count").innerText];
  await press("payment.timeout=4711ms");
  await frames();
  got.there = [bar(), l.filter, document.querySelector("#log-filter").value, !!row("INFO order 2 handled"), row("payment.timeout=4711ms").classList.contains("found"), l.follow];
  // Lines that come meanwhile wait at the end.
  appendLog(write(5).join("\\n") + "\\n");
  await frames();
  got.waiting = [document.querySelector("#log-jump").innerText.trim(), seen().includes("INFO order 30005 handled")];
  const searched = calls.length;
  backToSearch(l);
  await frames();
  got.back = [l.filter, document.querySelector("#log-filter").value, seen(), bar(), calls.length - searched];
  return got;`, {
  first: "Searching the last 10,000 lines…",
  partly: ["Only the last 10,000 lines are searched. Search the whole log", 0, "No line matches.", [10000]],
  whole: ["The whole log is searched.", ["payment.timeout=4711ms"], "1 / 30,000"],
  there: ["← Back to the results An older part of the log. Go to its end", "", "", true, true, false],
  waiting: ["↓ 5 new lines · jump to the end", false],
  back: ["PAYMENT.timeout", "PAYMENT.timeout", ["payment.timeout=4711ms"], "The whole log is searched.", 0],
});

run("a line found stands in the middle of the view, loaded or not, wrapped or not", `
  const got = [];
  for (const wrap of [false, true]) {
    l.wrap = wrap; el().classList.toggle("wrap", wrap);
    type("failed");
    await until("searched", () => l.search && l.search.state === "done");
    got.push(seen().length);
    for (const n of [29000, 25000]) {
      if (!row("ERROR order " + n + " failed")) { l.follow = false; showLine(l, l.view.find((x) => x.text === "ERROR order " + n + " failed")); await frames(); }
      await press("ERROR order " + n + " failed");
      await frames(); await sleep(50);
      got.push([n, middle("ERROR order " + n + " failed"), !!row("INFO order " + (n - 1) + " handled"), !!l.away]);
      backToSearch(l); await frames();
      got.push(place("ERROR order " + n + " failed") !== null);
    }
  }
  return got;`, [10, [29000, true, true, false], true, [25000, true, true, true], true, 10, [29000, true, true, false], true, [25000, true, true, true], true]);

run("a jump to the last line stays there as lines come, until the end is scrolled to", `
  type("order 30000");
  await until("searched", () => l.search && l.search.state === "done");
  await press("ERROR order 30000 failed");
  await sleep(50);
  const got = [l.follow];
  appendLog(write(200).join("\\n") + "\\n"); await frames();
  got.push(!!row("ERROR order 30000 failed"), l.follow);
  el().scrollTop = el().scrollHeight; await sleep(50); await frames();
  got.push(l.follow);
  return got;`, [false, true, false, true]);

run("from the start of the log one scrolls down to its live end, no line twice or missing", `
  await goToStart(l); await frames();
  const got = [seen()[0], el().scrollTop === 0 && place("payment.timeout=4711ms") < 0.2, bar(), l.lines.length];
  let turns = 0;
  while (l.away && turns++ < 60) { el().scrollTop = el().scrollHeight; await sleep(30); await frames(); }
  await sleep(50);
  const numbers = l.lines.map((x) => x.at);
  got.push(l.away === null, bar(), l.lines.at(-1).text, numbers.every((x, i) => !i || x > numbers[i - 1]), LOG.length - LOG.findIndex((x) => at(x) === numbers[0]) === numbers.length, l.lines.length <= 26000);
  return got;`, ["payment.timeout=4711ms", true, "An older part of the log. Go to its end", 2000, true, "", "ERROR order 30000 failed", true, true, true]);

run("up from a part of the log, its lines come before it and the view stays", `
  type("order 15000 failed");
  await until("searched", () => l.search && l.search.state === "done");
  await searchLog(l, true);
  await press("ERROR order 15000 failed"); await frames();
  const from = l.lines[0].at;
  el().scrollTop = 250; await sleep(100); await frames();
  const numbers = l.lines.map((x) => x.at);
  const got = [numbers[0] < from, numbers.every((x, i) => !i || x > numbers[i - 1]), numbers.length, el().scrollTop > 1000];
  jumpToEnd(l); await frames();
  got.push(l.away, l.follow, seen().at(-1), !!row("ERROR order 30000 failed"));
  return got;`, [true, true, 7000, true, null, true, "ERROR order 30000 failed", true]);

run("the lines around a match, the level of an old stack trace, and lines dropped from the loaded ones", `
  l.context = 1; type("order 25000");
  await until("searched", () => l.search && l.search.state === "done");
  const got = [seen()];
  l.context = 0; l.level = "error"; type("Shop.java:25001");
  await until("searched", () => l.search && l.search.state === "done");
  got.push(seen());
  l.level = ""; type("failed");
  await until("searched", () => l.search && l.search.state === "done");
  const before = seen().length;
  for (let i = 0; i < 25; i++) appendLog(write(1000).join("\\n") + "\\n");
  await frames();
  got.push(seen().length - before, new Set(seen()).size === seen().length, l.lines.length < 22000);
  makeView(l); got.push(seen().length - before);
  return got;`, [["INFO order 24999 handled", "ERROR order 25000 failed", "    at Shop.pay(Shop.java:25001)"], ["    at Shop.pay(Shop.java:25001)"], 25, true, true, 25]);

run("a search is stopped when the text changes; one that fails can be tried again; a line that is gone is told", `
  const got = [];
  go.delay = 200;
  type("fail"); await until("asked", () => calls.length === 1);
  const id = l.search.id;
  type("failed"); got.push(go.stopped.includes(id));
  await until("searched", () => l.search && l.search.state === "done");
  got.push(calls.map((c) => c[2]), seen().length);
  const deep = searchLog(l, true); paintLogCount(l); got.push(bar() + " " + document.querySelector("#log-count").innerText);
  onSearchProgress({ id: l.search.id, read: 50000 }); got.push(bar());
  endDeepSearch(l); await deep; got.push(bar(), seen().length);
  go.delay = 0; go.fail = "no engine"; await searchLog(l, true); got.push(bar());
  delete go.fail; await searchLog(l, true); got.push(bar(), seen().length);
  go.gone = true; l.follow = false; showLine(l, l.view[0]); await frames();
  await press("ERROR order 1000 failed"); got.push(toasts, l.filter);
  type("([");  got.push(l.search && l.search.state);
  return got;`, [true, ["fail", "failed"], 10, "Searching the whole log… Stop 10 / 10,000", "Searching the whole log… 50,000 lines so far Stop",
  "Only the last 10,000 lines are searched. Search the whole log", 10, "The older lines could not be searched: no engine Try again",
  "The whole log is searched.", 30, ["This line is no longer in the log  error"], "failed", "running"]);

run("typing stays smooth while a match in every line is shown", `
  let slowest = 0;
  for (const t of ["o", "or", "ord", "orde", "order"]) { const a = performance.now(); type(t); await frames(); slowest = Math.max(slowest, performance.now() - a); }
  await until("searched", () => l.search && l.search.state === "done");
  return [slowest < 500, seen().length > 9000, document.querySelectorAll("#log .line").length < 200, calls.length];`, [true, true, true, 1]);

// The rows are painted in a frame, and the event of their scroll comes with the next one.
const follow = (change) => `
  const painted = () => new Promise(requestAnimationFrame), left = () => el().scrollHeight - el().scrollTop - el().clientHeight;
  const notice = (on) => { const r = document.querySelector("#log-rate"); r.textContent = "Too fast to read"; r.classList.toggle("hidden", !on); };
  paintLog(l); await frames();
  appendLog(write(300).join("\\n") + "\\n"); await painted();
  ${change}
  await frames(); await sleep(50); await frames();
  return [l.follow, left() <= 1, document.querySelector("#log-follow").classList.contains("on"), !!row(LOG.at(-1).slice(LOG.at(-1).indexOf(" ") + 1))];`;

run("the notice that the log is too fast does not end following", follow("notice(true);"), [true, true, true, true]);
run("a lower window does not end following", follow(`document.querySelector("#host").style.height = "350px";`), [true, true, true, true]);
run("the end stays in view when the box gets lower while no line comes", follow(`await frames(); document.querySelector("#host").style.height = "350px";`), [true, true, true, true]);
run("the notice that goes does not end following", follow("notice(true); await frames(); appendLog(write(300).join('\\n') + '\\n'); await painted(); notice(false);"), [true, true, true, true]);
run("a scroll up ends following, a small one too, and lines that come do not move the view", follow(`
  await frames(); el().scrollTop -= 5; await frames();
  const at = el().scrollTop, followed = l.follow;
  appendLog(write(300).join("\\n") + "\\n"); await frames();
  if (followed || l.follow || el().scrollTop !== at) throw new Error("moved " + [followed, l.follow, el().scrollTop - at]);`), [false, false, false, false]);
run("the end scrolled to follows again", follow(`
  await frames(); el().scrollTop -= 400; await frames();
  if (l.follow) throw new Error("still follows");
  el().scrollTop = el().scrollHeight; await frames();
  appendLog(write(300).join("\\n") + "\\n");`), [true, true, true, true]);
