// Run with node --test cmd/rihtim-desktop/tests/applogs.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8");
const source = read("applogs.js");
const esc = (s) => String(s).replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
const fill = (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]);

function load() {
  const context = vm.createContext({ __: fill, esc, LANG: "en", IC: {}, document: { addEventListener() {} }, state: {} });
  vm.runInContext(source + "\nObject.assign(this, { OL, olText, olRowHTML, olCopyText, olMs, olRowsHTML });", context);
  return context;
}
const row = (more) => ({ at: "2026-12-29T10:00:00.123Z", level: "INFO", part: "docker", program: "rihtim", text: "done", values: [], ...more });
const names = { "service-3f9a1": "orders<b>" };

test("a stand-in shows the real name it is known by, and nothing of a text is markup", () => {
  const p = load();
  assert.equal(p.olText("<i> service-3f9a1", names), `&#60;i&#62; <span class="ol-name" title="In the file: service-3f9a1">orders&#60;b&#62;</span>`);
  assert.equal(p.olText("service-3f9a1 secret-abcde", null), "service-3f9a1 secret-abcde");
  assert.equal(p.olText("secret-abcde constructor-12345", names), "secret-abcde constructor-12345");
  assert.match(p.olText("ip-private-12345.7", { "ip-private-12345": "10.0.0" }), />10\.0\.0<\/span>\.7$/);
});

test("what is searched is marked, also where it begins in a name", () => {
  const p = load();
  p.OL.text = "ORDERS";
  assert.match(p.olText("no service-3f9a1", names), /<mark>orders<\/mark>&#60;b/);
  p.OL.text = "a.c";
  assert.equal(p.olText("abc a.c", null), "abc <mark>a.c</mark>");
});

test("a copy keeps the stand-ins, as the file has them", () => {
  const p = load();
  const text = p.olCopyText(row({ level: "WARN", values: [{ key: "service", text: "service-3f9a1" }, { key: "err", text: "exit status 1" }, { key: "output", text: "a\nb", block: true }] }));
  assert.equal(text, "2026-12-29T10:00:00.123Z WARN  docker: done service=service-3f9a1 err=\"exit status 1\"\n    output:\n    | a\n    | b");
});

test("a long text is folded: of an output the end shows, of a stack its start; a search opens it", () => {
  const p = load(), text = Array.from({ length: 9 }, (_, i) => `line${i}`).join("\n");
  const of = (key) => p.olRowHTML(row({ values: [{ key, text, block: true }] }), null);
  assert.match(of("output"), /5 more lines before/);
  assert.match(of("output"), /line8/);
  assert.doesNotMatch(of("output"), /line0/);
  assert.match(of("err"), /line0/);
  assert.doesNotMatch(of("err"), /line8/);
  p.OL.text = "line7";
  assert.match(of("err"), /<mark>line7<\/mark>/);
});

test("a repeated line tells how often, a duration is readable, each day begins with its name", () => {
  const p = load();
  assert.match(p.olRowHTML(row({ values: [{ key: "again", text: "14" }] }), null), /class="ol-again"[^>]*>\+14</);
  assert.deepEqual([p.olMs("80"), p.olMs("8421"), p.olMs("125000"), p.olMs("x")], ["80 ms", "8.4 s", "2 min 5 s", "x"]);
  p.OL.data = { names: {} };
  const html = p.olRowsHTML([row({}), row({}), row({ at: "2026-12-31T10:00:00Z" })], null);
  assert.equal(html.match(/class="ol-day"/g).length, 2);
});

test("new entries go to the end without a repaint, and the place read stays", { skip: !hasBrowser && "no browser" }, async (t) => {
  const page = `<!doctype html><meta charset="utf-8"><style>${read("style.css")}</style><body><div id="main" style="height:500px;display:flex;flex-direction:column;overflow:hidden"></div>
<script>const LANG="en", IC={copy:"",folder:""}, state={view:"activity",activityTab:"app"}, esc=(s)=>String(s).replace(/</g,"&lt;").replace(/"/g,"&quot;"), kmIs=()=>false, toast=()=>{}, loadingNote=(s)=>s;
const __=(s,...a)=>s.replace(/\\{(\\d)\\}/g,(_,i)=>a[i]);
let n=60; const make=(i)=>({at:new Date(1798538400000+i*1000).toISOString(),level:i%9?"INFO":"ERROR",part:"docker",program:"rihtim",text:"entry "+i,values:[]});
const api=()=>({OwnLog:async(q)=>{const rows=Array.from({length:n},(_,i)=>make(i)).filter((r)=>r.text.includes(q.text)&&(q.level!=="error"||r.level==="ERROR"));const seen=String(rows.length);
  return seen===q.seen?{same:true,seen}:{seen,rows,names:{},all:n,warns:7,errors:7,parts:[{name:"docker",count:n}],empty:false};}});</script>
<script>${source}</script>
<script>(async()=>{ const wait=(ms)=>new Promise(r=>setTimeout(r,ms)), got={}; main.innerHTML=olHTML(); olStart(); await wait(100);
  const el=document.getElementById("ol-log"), end=()=>el.scrollHeight-el.scrollTop-el.clientHeight<2, count=()=>el.querySelectorAll(".ol-row").length;
  got.first=[count(),end()]; const node=el.querySelector(".ol-row");
  n=61; await olLoad(); got.added=[count(),end(),node.isConnected];
  el.scrollTop=200; await wait(100); n=62; await olLoad(); got.reading=[count(),el.scrollTop,!document.getElementById("ol-jump").classList.contains("hidden")];
  document.querySelector("[data-ol-level=error]").click(); await wait(100); got.errors=[count(),end()];
  const text=document.getElementById("ol-text"); text.value="nothing"; text.dispatchEvent(new Event("input",{bubbles:true})); await wait(400); got.none=el.innerText.includes("No entry matches");
  el.querySelector("[data-ol=reset]").click(); await wait(100); got.reset=[count(),text.value];
  fetch("/",{method:"POST",body:JSON.stringify(got)}); })();</script>`;
  assert.deepEqual(JSON.parse(await runPage(t, page)), { first: [60, true], added: [61, true, true], reading: [62, 200, true], errors: [7, true], none: true, reset: [62, ""] });
});
