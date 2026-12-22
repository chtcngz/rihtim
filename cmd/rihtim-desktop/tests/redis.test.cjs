const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const { readFileSync } = require("node:fs");

const ui = vm.createContext({
  TextDecoder, TextEncoder, atob, document: { addEventListener() {} },
  __: s => s, esc: s => String(s).replaceAll("<", "&lt;"),
});
vm.runInContext(readFileSync(require.resolve("../frontend/redis.js"), "utf8"), ui);
vm.runInContext(readFileSync(require.resolve("../frontend/redis-tools.js"), "utf8"), ui);
test("Redis console preserves spaces and empty arguments",()=>{
  assert.deepEqual(Array.from(ui.redisArgs('HGET "my key" ""')), ["HGET","my key",""]);
  assert.throws(()=>ui.redisArgs('GET "open'));
  assert.ok(!ui.redisTable([["<script>"]]).includes("<script>"));
});
const b64 = s => Buffer.from(s).toString("base64");

test("Redis JSON view preserves repeated keys, spelling and numeric precision", () => {
  const text = JSON.stringify({s:'" } [ , : \\ '}).slice(0,-1) + ',"a":9007199254740993,"a":1.00e3}';
  const view = ui.redisPretty(text);
  assert.match(view, /"a": 9007199254740993,\n  "a": 1.00e3/);
  assert.deepEqual(JSON.parse(view),JSON.parse(text));
  assert.equal(ui.redisPretty('{"partial":'),null);
});

test("Redis edits use byte limits and reject lossy conversions", () => {
  assert.equal(ui.redisInputValid("ş",1),false);
  assert.equal(ui.redisInputValid("ş",2),true);
  assert.equal(ui.redisInputValid("\ud800",16),false);
  assert.equal(ui.redisInputValid("\ufeff9007199254740993\n",64),true);
});

test("Redis preview keeps BOM, large numbers, whitespace and invalid bytes", () => {
  const s = '\ufeff{"n":9007199254740993}  \n';
  assert.equal(ui.redisDisplay(b64(s)), s);
  assert.equal(ui.redisDisplay("/w=="), "Base64 · /w==");
  assert.equal(ui.redisDisplay("AA=="), "Base64 · AA==");
  assert.equal(ui.redisDisplay(b64(s), true), b64(s));
});

test("Redis distinguishes expiry, missing and empty, and escapes HTML", () => {
  const p = { kind:"string", size:0, ttl:"-1", items:[""] };
  assert.match(ui.redisDetail(p), /No expiry.*Empty/);
  assert.match(ui.redisDetail({kind:"none"}), /no longer exists/);
  const h = ui.redisDetail({...p, ttl:"0", size:99999, items:[b64("<script>")]});
  assert.match(h, /TTL 0 ms/);
  assert.match(h, /64 KiB/);
  assert.ok(!h.includes("<script>"));
});

test("Redis preserves duplicates and field order", () => {
  const p = {kind:"list",ttl:"4",size:2,items:["YQ==","YQ=="]};
  assert.equal(ui.redisDetail(p).match(/>a</g).length, 2);
  assert.match(ui.redisDetail({...p,kind:"hash",items:["YQ==","Yg=="]}), />a<.*>b</);
});

test("Redis expiry is readable and never overstated", () => {
  const fill = (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]);
  const old = ui.__;
  ui.__ = fill;
  try {
    const cases = {
      "0": "0 ms", "999": "999 ms", "1000": "1 s", "59999": "59 s", "60000": "1 min",
      "5400000": "1 h 30 min", "86399000": "23 h 59 min", "86400000": "1 d", "93784000": "1 d 2 h",
      "9007199254740991": "104249991 d 8 h",
    };
    for (const [ms, want] of Object.entries(cases)) assert.equal(ui.redisDuration(ms), want, ms);
    for (const bad of ["", "-1", "1.5", "1h", "0x10"]) assert.equal(ui.redisDuration(bad), "", bad);
    // The exact value stays visible next to the rounded one.
    assert.match(ui.redisDetail({kind:"set",size:0,ttl:"5400000",items:[]}).replace(/<[^>]*>/g, ""), /TTL 1 h 30 min \(5400000 ms\)/);
  } finally { ui.__ = old; }
});

test("Redis failures never look like a saved change", () => {
  const unknown = "Write outcome unknown. Check the key before retrying.";
  assert.equal(ui.redisNoticeKind(unknown), "warn");
  assert.equal(ui.redisNoticeKind("Redis changed. Refresh before trying again."), "warn");
  assert.equal(ui.redisNoticeKind("Error: Redis changed. Refresh before trying again."), "warn");
  assert.equal(ui.redisNoticeKind("anything else"), "error");
  const el = { dataset:{}, setAttribute(k, v) { this[k] = v; } };
  ui.redisNotice(el, "saved", "ok");
  assert.deepEqual([el.textContent, el.dataset.kind, el.role], ["saved", "ok", "status"]);
  ui.redisNotice(el, unknown, "warn");
  assert.deepEqual([el.textContent, el.dataset.kind, el.role], [unknown, "warn", "alert"]);
});

test("Redis tables mark headings and align numbers", () => {
  const html = ui.redisTable([["a<", 1200]], ["Key", "bytes"]);
  assert.match(html, /<thead><tr><th>Key<\/th><th class="num">bytes<\/th><\/tr><\/thead>/);
  assert.match(html, /<td>a&lt;<\/td><td class="num">1200<\/td>/);
  assert.ok(!ui.redisTable([["a"]]).includes("thead"));
  // An empty report says so instead of looking unfinished.
  assert.match(ui.redisTable([], ["ID", "Time"]), /<td class="rv-empty" colspan="2">No records<\/td>/);
});

test("Redis shows random bytes exactly or as Base64, never altered", () => {
  let seed = 20261222;
  const next = n => (seed = (seed * 1103515245 + 12345) % 2147483648) % n;
  for (let i = 0; i < 20000; i++) {
    const bytes = Buffer.from(Array.from({length: next(24)}, () => next(4) ? 32 + next(95) : next(256)));
    const shown = ui.redisDisplay(bytes.toString("base64"));
    if (shown.startsWith("Base64 · ")) assert.equal(shown.slice(9), bytes.toString("base64"));
    else assert.ok(Buffer.from(shown).equals(bytes), bytes.toString("hex"));
  }
});

test("Redis keys that differ never look the same", () => {
  const keys = ["user:1", "user:1 ", "user:1\u200b", "user:1\u202e", "user:1\u00a0", "user:1\u3000", "user:1\\u200b", "\u015f", "s\u0327", "user:1\ufeff", "user:1\u2028"];
  const shown = keys.map(k => ui.redisQuote(k));
  assert.equal(new Set(shown).size, keys.length);
  for (const s of shown) assert.ok(!/[\u00a0\u200b-\u202f\u3000\ufeff\u0327]/.test(s), s);
  assert.equal(ui.redisQuote("kullanıcı:şöför"), '"kullanıcı:şöför"');
});

test("Redis marks spaces and invisible characters in values", () => {
  const p = v => ui.redisDetail({kind:"list", ttl:"-1", size:1, items:[b64(v)]});
  for (const v of ["a ", " a", "a\n", "a\u200bb"]) assert.match(p(v), /data-hidden="/, JSON.stringify(v));
  for (const v of ["a", "a b", "a\nb", ""]) assert.ok(!p(v).includes("data-hidden"), JSON.stringify(v));
});

test("Redis writes a typed entry as new, and only a row edit replaces", () => {
  for (const kind of ["hash", "zset", "set"]) {
    assert.equal(ui.redisEntryAction("put", kind, false), "add");
    assert.equal(ui.redisEntryAction("put", kind, true), "put");
  }
  for (const kind of ["list", "stream"]) assert.equal(ui.redisEntryAction("put", kind, false), "put");
  assert.equal(ui.redisEntryAction("remove", "hash", false), "remove");
});
