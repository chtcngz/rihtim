// Run with node --test cmd/rihtim-desktop/tests/errors.test.cjs
// The Errors tab: which lines are one error, which errors are the same, and what goes to the AI of one.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8").replace(/\r\n/g, "\n");
const app = read("app.js");
const parser = app.slice(app.indexOf("const LOG_TIME"), app.indexOf("\n}\n", app.indexOf("function parseLines(")) + 3);
const context = vm.createContext({});
vm.runInContext(parser + read("errors.js") + "\nObject.assign(this, { parseLines, erBlocks, erList, erAround, erSend, erShorten, erSay, erCut });", context);
const plain = (x) => JSON.parse(JSON.stringify(x));

const stamp = (i) => `2026-12-30T20:41:${String(Math.floor(i / 10) % 60).padStart(2, "0")}.${i % 10}00000000Z`;
// Lines as Docker gives them, each with its stamp; a restart mark has none.
const log = (texts, from = 0) => context.parseLines(texts.map((t, i) => (t.startsWith("\x1e") ? t : `${stamp(from + i)} ${t}`)), "");
const list = (texts, level = "error", at) => plain(context.erList(log(texts), level, at)).map((e) => ({ ...e, title: e.title }));
const titles = (texts, level) => list(texts, level).map((e) => `${e.count}x ${e.title}`);
const send = (texts, pick = 0, level = "error") => {
  const lines = log(texts), e = context.erList(lines, level)[pick];
  const strip = (part) => plain(part).map((t) => t.replace(/^2026-12-30T20:41:\S+ /, ""));
  const s = context.erSend(lines, e.block, level);
  return { before: strip(s.before), error: strip(s.error), after: strip(s.after), count: s.count };
};
const spring = (level, msg, thread = "main") => `2026-12-30T10:00:00.000Z ${level.padStart(5)} 1 --- [app] [${thread}] c.e.Shop : ${msg}`;
const frames = (n, at = "a.b.C") => Array.from({ length: n }, (_, i) => `\tat ${at}.m${i}(C.java:${i + 1})`);
const info = (n, what = "info") => Array.from({ length: n }, (_, i) => spring("INFO", `${what} ${i + 1}`));

test("an error has its stack trace, and five lines around it counted from its ends", () => {
  const trace = [spring("ERROR", "it failed"), "java.lang.IllegalStateException: no database", ...frames(30), "Caused by: java.net.ConnectException: refused", ...frames(5), "\t... 25 more"];
  const got = send([...info(9, "above"), ...trace, ...info(9, "below")]);
  assert.deepEqual(got.error, trace);
  assert.deepEqual(got.before.map((l) => l.slice(-7)), ["above 5", "above 6", "above 7", "above 8", "above 9"]);
  assert.deepEqual(got.after.map((l) => l.slice(-7)), ["below 1", "below 2", "below 3", "below 4", "below 5"]);
  assert.equal(got.count, trace.length + 10);
});

test("an error at the very start or end of the log, and one that is all of it", () => {
  const e = spring("ERROR", "boom");
  assert.deepEqual([send([e, ...info(7)]).before.length, send([e, ...info(7)]).after.length], [0, 5]);
  assert.deepEqual([send([...info(3), e]).before.length, send([...info(3), e]).after.length], [3, 0]);
  assert.deepEqual(send([e]), { before: [], error: [e], after: [], count: 1 });
  assert.deepEqual(list([]), []);
});

test("errors right below each other are listed apart and sent together", () => {
  const texts = [...info(6, "above"), spring("ERROR", "db refused"), spring("ERROR", "cannot start, going down"), ...info(6, "below")];
  assert.deepEqual(titles(texts), ["1x cannot start, going down", "1x db refused"]);
  for (const pick of [0, 1]) {
    const got = send(texts, pick);
    assert.deepEqual(got.error, texts.slice(6, 8));
    assert.deepEqual([got.before.length, got.after.length], [5, 5]);
  }
  // Something in between: two errors on their own, each among the other's lines around it.
  const apart = [spring("ERROR", "one"), spring("INFO", "x"), spring("ERROR", "two")];
  assert.deepEqual(send(apart, 0).error, [apart[2]]);
  assert.deepEqual(send(apart, 0).before, apart.slice(0, 2));
});

test("the same error is one row whatever its numbers, ids and addresses are", () => {
  assert.deepEqual(titles([
    spring("ERROR", "order 48213 failed after 30 ms for 7f3e9a1c-1111-4222-8333-123456789abc at 172.20.0.4:5433"),
    spring("INFO", "x"),
    spring("ERROR", "order 9 failed after 1250 ms for 00000000-1111-4222-8333-123456789abc at 172.20.0.9:5433"),
    spring("ERROR", "order was refused"),
  ]), ["1x order was refused", "2x order 9 failed after 1250 ms for 00000000-1111-4222-8333-123456789abc at 172.20.0.9:5433"]);
  // The same words with another exception under them are another error.
  assert.equal(list([spring("ERROR", "request failed"), "java.io.IOException: disk", ...frames(2), spring("INFO", "x"), spring("ERROR", "request failed"), "java.lang.NullPointerException: name", ...frames(2)]).length, 2);
});

test("the newest comes first, its newest time opened, the cause above all", () => {
  const texts = [spring("ERROR", "cause"), spring("INFO", "x"), spring("ERROR", "cause"), spring("INFO", "x"), spring("ERROR", "later")];
  const [cause, later] = list(texts, "error", stamp(0));
  assert.deepEqual([cause.title, cause.cause, cause.count, cause.block.from], ["cause", true, 2, 0]);
  assert.deepEqual([cause.first, cause.last], [stamp(0), stamp(2)]);
  assert.deepEqual([later.title, later.cause], ["later", false]);
  // Named by a line inside the trace.
  const deep = [spring("ERROR", "a"), "java.lang.X.FooException: y", ...frames(3), "Caused by: java.net.ConnectException: refused", spring("INFO", "x"), spring("ERROR", "b")];
  assert.equal(list(deep, "error", stamp(5))[0].title, "a");
});

test("warnings are a list of their own", () => {
  const texts = [spring("WARN", "pool is nearly full 18/20"), spring("ERROR", "boom"), spring("WARN", "pool is nearly full 19/20"), "java.lang.X.FooException: with its trace", ...frames(2)];
  assert.deepEqual(titles(texts, "warn"), ["1x pool is nearly full 19/20", "1x pool is nearly full 18/20"]);
  assert.deepEqual(titles(texts), ["1x boom"]);
  assert.equal(send(texts, 0, "warn").error.length, 4);
});

test("a trace that another thread wrote into goes on after its line", () => {
  const texts = [...info(2), spring("ERROR", "it failed", "a"), "java.lang.IllegalStateException: no database", ...frames(3), spring("INFO", "another thread", "b"), ...frames(3, "d.e.F"), "Caused by: java.net.ConnectException: refused", ...frames(2), spring("INFO", "on")];
  assert.deepEqual(titles(texts), ["1x it failed"]);
  const got = send(texts);
  assert.equal(got.error.length, 12);
  assert.equal(got.error.at(-1), frames(2).at(-1));
  assert.match(got.error[5], /another thread/);
});

test("exceptions printed with no log line, one after the other", () => {
  const texts = ["java.lang.IllegalStateException: one", ...frames(3), "java.lang.IllegalArgumentException: two", ...frames(3), "Caused by: java.io.IOException: disk", ...frames(1)];
  assert.deepEqual(titles(texts), ["1x java.lang.IllegalArgumentException: two", "1x java.lang.IllegalStateException: one"]);
});

test("a log that begins inside a trace", () => {
  const texts = [...frames(4), "Caused by: java.net.ConnectException: refused", ...frames(2), spring("INFO", "x")];
  assert.deepEqual(titles(texts), ["1x Caused by: java.net.ConnectException: refused"]);
  assert.equal(send(texts).error.length, 7);
});

test("a trace cut in the middle, by the end of the log and by a restart", () => {
  const half = [spring("ERROR", "it failed"), "java.lang.IllegalStateException: no database", ...frames(3)];
  assert.equal(send([...info(1), ...half]).error.length, 5);
  const got = send([...half, "\x1erihtim:started 137", ...frames(2), spring("INFO", "starting")]);
  assert.equal(got.error.length, 5, "the next run's lines are not of it");
  assert.equal(got.after[0], "--- the container stopped with exit code 137 and started again ---");
  assert.equal(got.count, 5 + 3);
});

test("logs of other kinds", () => {
  const cases = {
    "JSON": [['{"level":"info","msg":"a"}', '{"level":"error","msg":"no route","stack":"Error: x\\n at y"}', '{"level":50,"msg":"pino"}', '{"event":"none"}'], ["1x pino", "1x no route"]],
    "no level at all": [["starting", "TypeError: x is not a function", "    at run (/app/a.js:3:9)", "    at main (/app/a.js:9:1)"], ["1x TypeError: x is not a function"]],
    "Node's own": [["node:events:497", "      throw er;", "Error: connect ECONNREFUSED ::1:5432", "    at TCPConnectWrap.afterConnect (node:net:1611:16)"], ["1x Error: connect ECONNREFUSED ::1:5432"]],
    "Python": [["INFO start", "Traceback (most recent call last):", '  File "/app/a.py", line 3, in <module>', "    main()", "ValueError: bad port", "INFO next"], ["1x ValueError: bad port"]],
    "Go": [["panic: runtime error: index out of range [3]", "", "goroutine 1 [running]:", "main.main()", "\t/app/main.go:9 +0x1d", "exit status 2"], ["1x panic: runtime error: index out of range [3]"]],
    "PostgreSQL": [["2026-12-30 10:00:00.000 UTC [49] ERROR:  relation \"x\" does not exist at character 15", "2026-12-30 10:00:00.000 UTC [49] STATEMENT:  select * from x", "2026-12-30 10:00:01.000 UTC [49] LOG:  fine"], ['1x relation "x" does not exist at character 15']],
    "Turkish, and colours": [["\x1b[31mERROR\x1b[0m sipariş 12 işlenemedi: şğüöçıİ 🚢", "INFO sonra"], ["1x sipariş 12 işlenemedi: şğüöçıİ 🚢"]],
    "nothing wrong": [["INFO 0 errors found", "hello", "ERRORS found so far: 0"], []],
  };
  for (const [name, [texts, want]] of Object.entries(cases)) assert.deepEqual(titles(texts), want, name);
  assert.equal(send(cases.PostgreSQL[0]).error.length, 2, "the statement goes along");
  assert.equal(send(cases.Python[0]).error.length, 4);
  assert.equal(send(cases.Go[0]).error.at(-1), "exit status 2");
  assert.equal(send(cases["Turkish, and colours"][0]).error[0], "ERROR sipariş 12 işlenemedi: şğüöçıİ 🚢");
});

test("of a very long trace every cause stays, the last one too, and what is left out is said", () => {
  const trace = [spring("ERROR", "Servlet.service() threw"), "jakarta.servlet.ServletException: outer"];
  trace.push(...frames(400));
  for (let i = 1; i <= 12; i++) trace.push(`Caused by: com.example.Level${i}Exception: cause ${i}`, ...frames(120, `l${i}.K`), `\t... ${i} more`);
  const got = send([...info(6), ...trace, ...info(6)]);
  assert.ok(trace.length > 1800);
  const said = got.error.filter((l) => /left out/.test(l));
  assert.ok(got.error.length - said.length <= 250, String(got.error.length));
  assert.equal(got.error[0], trace[0]);
  assert.equal(got.error[1], trace[1]);
  for (let i = 1; i <= 12; i++) {
    const at = got.error.indexOf(`Caused by: com.example.Level${i}Exception: cause ${i}`);
    assert.ok(at > 0, `cause ${i}`);
    assert.equal(got.error[at + 1], `\tat l${i}.K.m0(C.java:1)`, `where cause ${i} comes from`);
  }
  // Nothing is lost silently: the lines there and the ones said to be left out are all of them.
  assert.equal(got.error.length - said.length + said.reduce((n, l) => n + Number(/… (\d+) more/.exec(l)[1]), 0), trace.length);
  assert.deepEqual([got.before.length, got.after.length], [5, 5]);
  assert.equal(got.count, got.error.length - said.length + 10);
});

test("a cause nested a hundred deep, and one whose message is thousands of lines", () => {
  const deep = [spring("ERROR", "it failed"), "a.b.OuterException: x"];
  for (let i = 1; i <= 100; i++) deep.push(`Caused by: a.b.E${i}Exception: ${i}`, ...frames(20));
  let got = send(deep).error;
  for (const i of [1, 50, 99, 100]) assert.ok(got.includes(`Caused by: a.b.E${i}Exception: ${i}`), String(i));
  const wordy = [spring("ERROR", "query failed"), "a.b.SqlException: bad", ...Array.from({ length: 3000 }, (_, i) => `  , column_${i}`), "Caused by: a.b.RealException: this one", ...frames(3)];
  got = send(wordy).error;
  assert.ok(got.length < 260 && got.includes("Caused by: a.b.RealException: this one"));
});

test("a storm of errors sends the one asked about and the nearest ones", () => {
  const texts = Array.from({ length: 3000 }, (_, i) => spring("ERROR", `${"abcdefgh"[i % 8]}: attempt ${i}`));
  const got = send([...info(6), ...texts, ...info(6)]);
  assert.equal(list(texts).length, 8);
  assert.ok(got.error.includes(texts[2999]), "the one asked about");
  assert.match(got.error[0], /… \d+ more errors right before these left out …/);
  assert.ok(got.error.length <= 260);
  assert.deepEqual([got.before.length, got.after.length], [5, 5]);
});

test("a line of many thousand characters goes with its start and its end", () => {
  const texts = [spring("ERROR", `body ${"ş".repeat(6000)} END`)];
  const [line] = send(texts).error;
  assert.ok(line.length < 2100 && /^2026.* body ş/.test(line) && line.endsWith("ş END"), line.length + line.slice(-80));
  assert.equal(Number(/… (\d+) more char/.exec(line)[1]), texts[0].length - 2000);
  // Of one longer than what the window keeps, how much there was is known.
  const huge = "ERROR " + "x".repeat(50000), [cut] = send([huge]).error;
  assert.equal(Number(/… (\d+) more char/.exec(cut)[1]), huge.length - 2000);
  // No half of a letter at a cut.
  assert.doesNotMatch(send(["ERROR a" + "🚢".repeat(3000)]).error[0], /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/);
});

test("the lines' times go along, to the millisecond", () => {
  const lines = log(["INFO a", "ERROR b"]);
  const e = context.erList(lines, "error")[0];
  assert.deepEqual(plain(context.erSend(lines, e.block, "error").error), ["2026-12-30T20:41:00.100Z ERROR b"]);
});

test("a long log is gone through at once", () => {
  const texts = [];
  for (let i = 0; i < 400; i++) texts.push(...info(20), spring("ERROR", `kind ${"abc"[i % 3]}`), "a.b.XException: y", ...frames(30));
  const lines = log(texts), began = Date.now();
  const e = context.erList(lines, "error");
  context.erSend(lines, e[0].block, "error");
  assert.equal(e.length, 3);
  assert.ok(Date.now() - began < 1500, `${Date.now() - began} ms for ${lines.length} lines`);
});

test("traces in a log without records are found with one look at each line", () => {
  const lines = log(Array.from({ length: 3000 }, (_, i) => (i % 2 ? "\tat a.B.c(B.java:1)" : `${i % 4 ? "" : "2026-12-30 10:00:00 "}starting ${i}`)));
  const head = context.erHead;
  let looks = 0;
  context.erHead = (line) => { looks++; return head(line); };
  try { context.erBlocks(lines, "error"); } finally { context.erHead = head; }
  assert.ok(looks <= lines.length, `${looks} looks at ${lines.length} lines`);
});
