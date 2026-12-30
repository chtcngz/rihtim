// Run with node --test cmd/rihtim-desktop/tests/logsql.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8");
const app = read("app.js"), explorer = read("explorer.js");
const context = vm.createContext({ document: { addEventListener() {} }, __: (s) => s, jsonLogLine: () => null });
vm.runInContext(app.slice(app.indexOf("const LOG_TIME"), app.indexOf("// Adds lines of a source")) + read("logsql.js") + "\nObject.assign(this, { parseLines, logSQL, lqRecord });", context);
const { parseLines, logSQL, lqRecord } = context;
const plain = (x) => x && JSON.parse(JSON.stringify(x));
const spring = (logger, msg) => `2026-12-30T20:16:26.210Z  INFO 1 --- [nio-8080-exec-1] ${logger.padEnd(40)} : ${msg}`;
// As Docker gives them: its own time before each.
const at = (text, i) => plain(lqRecord(parseLines(text.split("\n").map((l) => `2026-12-30T20:16:26.210000000Z ${l}`), ""), i));

test("p6spy's own format: the query with its values, from any of its lines", () => {
  const log = [spring("com.example.Shop", "hello"),
    spring("p6spy", "#1798661786210 | took 0ms | statement | connection 2| url jdbc:postgresql://db:5432/shop"),
    "select name", "  from customer", " where id = ? and name <> ?", "select name", "  from customer", " where id = 7 and name <> 'what?';",
    spring("com.example.Shop", "bye")].join("\n");
  assert.equal(at(log, 0), null);
  for (let i = 1; i < 8; i++) assert.deepEqual(at(log, i), { sql: "select name\n  from customer\n where id = 7 and name <> 'what?'", url: "jdbc:postgresql://db:5432/shop", open: false, reads: true, from: 1, to: 8 });
  assert.equal(at(log, 8), null);
});

test("values of several lines, and a query without values", () => {
  const log = spring("p6spy", "#1 | took 3ms | statement | connection 2| url jdbc:postgresql://db/a") + "\ninsert into note(id, text) values (?, ?)\ninsert into note(id, text) values (1, 'a\nb\n\nc');";
  assert.equal(at(log, 2).sql, "insert into note(id, text) values (1, 'a\nb\n\nc')");
  assert.equal(at(log, 2).reads, false);
  assert.equal(at(spring("p6spy", "#1 | took 3ms | statement | connection 2| url jdbc:postgresql://db/a") + "\nselect 1\nselect 1;", 0).sql, "select 1");
});

test("one line: p6spy's, and a format of the project's own with the caller in it", () => {
  assert.equal(at(spring("p6spy", "1798661786210|0|statement|connection 2|url jdbc:postgresql://db/a|select ? || 'x|y'|select 5 || 'x|y'"), 0).sql, "select 5 || 'x|y'");
  const own = at(spring("p6spy", "12ms | statement | connection 0 | at OrderRepository.find(OrderRepository.java:33) | select o.id from orders o where o.id = 7"), 0);
  assert.deepEqual([own.sql, own.url, own.reads, own.open], ["select o.id from orders o where o.id = 7", "", true, false]);
  assert.equal(at(spring("p6spy", "0ms | commit | connection 0 | at OrderRepository.find(OrderRepository.java:33)"), 0), null);
  assert.equal(at(spring("p6spy", "120ms | warn | connection 0 | update orders set paid = true where id = 7"), 0).reads, false);
});

test("Hibernate's and JdbcTemplate's lack the values", () => {
  const h = at(spring("org.hibernate.SQL", "select o1_0.id from orders o1_0 where o1_0.id=?"), 0);
  assert.deepEqual([h.sql, h.open, h.reads], ["select o1_0.id from orders o1_0 where o1_0.id=?", true, true]);
  const j = at(spring("o.s.jdbc.core.JdbcTemplate", "Executing prepared SQL statement [select a[1] from t where id = ?]"), 0);
  assert.deepEqual([j.sql, j.open], ["select a[1] from t where id = ?", true]);
});

const other = (logger, msg) => spring(logger, msg).replace("exec-1", "exec-2");
const bind = (i, type, value) => spring("org.hibernate.orm.jdbc.bind", `binding parameter (${i}:${type}) <- [${value}]`);

test("the values logged after a query take the places of its question marks", () => {
  const head = spring("org.hibernate.SQL", "select f.id from f where f.id=? and f.ad<>? and f.t>? and f.o=? and f.g<? and f.x='?'");
  const log = [head, bind(1, "BIGINT", "7"), other("org.hibernate.SQL", "select 1 where 1=?"), bind(2, "VARCHAR", "it's [a]?"), bind(3, "NUMERIC", "1.50"), bind(4, "BOOLEAN", "true"), bind(5, "DATE", "2027-01-02"), spring("com.example.Shop", "bye")].join("\n");
  const got = at(log, 0);
  assert.deepEqual([got.sql, got.open, got.reads, got.to], ["select f.id from f where f.id=7 and f.ad<>'it''s [a]?' and f.t>1.50 and f.o=true and f.g<'2027-01-02' and f.x='?'", false, true, 1]);
  assert.equal(at(log, 2).open, true, "another thread's values are not its");
  const old = [spring("org.hibernate.SQL", "select ?"), spring("o.h.type.descriptor.sql.BasicBinder", "binding parameter [1] as [VARCHAR] - [x]")].join("\n");
  assert.equal(at(old, 0).sql, "select 'x'");
  const jdbc = [spring("o.s.jdbc.core.JdbcTemplate", "Executing prepared SQL statement [select ? + ?]"), ...["7", "null"].map((v, i) => spring("o.s.jdbc.core.StatementCreatorUtils", `Setting SQL statement parameter value: column index ${i + 1}, parameter value [${v}], value class [java.lang.Integer], SQL type unknown`))].join("\n");
  assert.equal(at(jdbc, 0).sql, "select 7 + null");
});

test("a value that is missing or cannot be written leaves the question marks", () => {
  const head = spring("org.hibernate.SQL", "select 1 from f where a=? and b=?");
  for (const rows of [[bind(1, "BIGINT", "7")], [bind(1, "BIGINT", "7"), bind(2, "BIGINT", "7; drop table f")], [bind(1, "BIGINT", "7"), bind(2, "VARBINARY", "[B@1")], [bind(2, "BIGINT", "7"), spring("a.B", "x"), bind(1, "BIGINT", "7")]]) {
    const got = at([head, ...rows].join("\n"), 0);
    assert.deepEqual([got.sql, got.open], ["select 1 from f where a=? and b=?", true]);
  }
});

test("Hibernate's show-sql", () => {
  const log = [spring("com.example.Shop", "hello"), "Hibernate: select a from b where c=?", "Hibernate: insert into b(a) values (1)"].join("\n");
  assert.deepEqual([at(log, 1).sql, at(log, 1).open, at(log, 2).sql], ["select a from b where c=?", true, "insert into b(a) values (1)"]);
  assert.equal(at(log, 0), null);
});

test("a JSON line", () => {
  const line = JSON.stringify({ "@timestamp": "2026-12-30T20:16:26Z", level: "INFO", logger_name: "p6spy", message: "#1 | took 3ms | statement | connection 2| url jdbc:postgresql://db/a\nselect ?\nselect 7;" });
  assert.equal(at(line, 0).sql, "select 7");
});

test("only what reads runs by itself, and a sentence is no query", () => {
  const reads = (sql) => logSQL("p6spy", sql).reads;
  for (const sql of ["select 1", "with x as (select 1) select * from x", "SELECT * FROM a FOR UPDATE", "select 'delete from a'"]) assert.equal(reads(sql), true, sql);
  for (const sql of ["update a set b = 1", "delete from a", "insert into a values (1)", "with x as (delete from a returning *) select * from x", "select * into b from a"]) assert.equal(reads(sql), false, sql);
  for (const msg of ["Select an option from the menu", "select a server", "order 7: update from the store", "Started in 3 s", "found: select 1 from a"]) assert.equal(logSQL("com.example.Shop", msg), null, msg);
  assert.equal(logSQL("com.example.SqlLog", "select a from b").sql, "select a from b");
});

test("a query is sent until datacc takes it; an older one never does", async () => {
  const sent = [], sessions = { p: { id: "s", phase: "preparing" } };
  const frame = { dataset: { xpFrame: "s" }, src: "http://127.0.0.1:5000/x", contentWindow: { postMessage: (m, o) => sent.push([m, o]) } };
  const ctx = vm.createContext({ URL, setTimeout, panelOf: () => sessions.p, panelKeyFrames: () => (sessions.p.phase === "ready" ? [frame] : []) });
  vm.runInContext(explorer.slice(explorer.indexOf("const xpSQL"), explorer.indexOf("const xpCluster")) + "\nObject.assign(this, { xpSQL, xpSendSQL });", ctx);
  const q = { sql: "select 1", database: "shop", run: true };
  const taken = ctx.xpSendSQL("c", q, 2, 1000);
  setTimeout(() => { sessions.p.phase = "ready"; }, 10);
  setTimeout(() => { ctx.xpSQL.asked = ""; }, 40);
  assert.equal(await taken, "taken");
  assert.ok(sent.length > 1);
  assert.deepEqual(plain(sent[0]), [{ type: "sql-open", id: sent[0][0].id, ...q }, "http://127.0.0.1:5000"]);
  assert.equal(new Set(sent.map(([m]) => m.id)).size, 1);
  assert.equal(await ctx.xpSendSQL("c", q, 2, 10), "old");
  sessions.p.phase = "error";
  assert.equal(await ctx.xpSendSQL("c", q, 2, 10), "gone");
});
