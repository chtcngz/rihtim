const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const source = readFileSync(require.resolve("../frontend/nats.js"), "utf8");
function studio(read) {
  const c = vm.createContext({
    esc: s => String(s).replaceAll("<", "&lt;"), __: (s, ...a) => s.replace(/\{(\d)\}/g, (m, i) => a[i]),
    api: () => ({ NATSInventory: read }), state: { view: "nats" }, loadingNote: () => "...",
  });
  vm.runInContext(source, c);
  return c;
}

test("NATS pages keep one inventory and expose every stream exactly once", () => {
  const c=studio();
  const report={status:"ok", streams:Array.from({length:101},(_,i)=>({name:"s"+i}))};
  const names=[];
  for(const start of [0,50,100]){
    const page=c.natsReport(report,0,{address:"host"},start);
    assert.match(page,/data-ns-count="101"/);
    assert.ok((page.match(/<tr>/g)||[]).length<=51);
    names.push(...Array.from(page.matchAll(/data-ns-stream="([^"]+)"/g),m=>m[1]));
  }
  assert.deepEqual(names,report.streams.map(s=>s.name));
});

test("NATS never coerces sequences or trusts server markup", () => {
  const html = studio().natsReport({ status: "ok", name: "<img>", streams: [
    { name: "<script>", messages: "1", first: "9007199254740993", last: "18446744073709551615" },
  ] }, 4222);
  // Digits are grouped by markup. The text a reader sees or copies is exact.
  assert.match(html.replace(/<\/?span[^>]*>/g, ""), />9007199254740993</);
  assert.match(html.replace(/<\/?span[^>]*>/g, ""), />18446744073709551615</);
  assert.doesNotMatch(html, /<img>|<script>/);
});

test("NATS distinguishes an empty list from a failed or partial read", () => {
  const c = studio();
  assert.match(c.natsReport({ status: "ok", streams: [] }, 4222), /No streams/);
  for (const status of ["timeout", "incomplete", "denied", "invalid", "unavailable"]) {
    const html = c.natsReport({ status, streams: [{name: "stale"}] }, 4222);
    assert.doesNotMatch(html, /No streams|stale/);
    assert.match(html, /alert/);
  }
});

test("NATS reads on demand, blocks duplicate submits and ignores detached forms", async () => {
  let resolve, calls = 0;
  const c = studio(port => { calls++; assert.equal(port, 4222); return new Promise(fn => { resolve = fn; }); });
  const input = { valueAsNumber: 4222 }, button = {}, output = {};
  const form = { isConnected: true, querySelector: k => k === "input" ? input : button };
  c.renderNATS({ querySelector: k => ({ ".ns-quick form": form, ".ns-quick .nats-result": output })[k] });
  assert.equal(calls, 0);
  const event = { preventDefault() {} };
  const pending = form.onsubmit(event);
  await form.onsubmit(event);
  assert.equal(calls, 1);
  form.isConnected = false;
  resolve({ status: "ok", streams: [] });
  await pending;
  assert.equal(output.innerHTML, "...");
});

// The panel and the Go allowlist are written separately. An operation or an
// error code known to only one of them would be unreachable or misreported.
const go = name => readFileSync(require.resolve("../../../internal/natsstudio/" + name), "utf8");
const workspace = readFileSync(require.resolve("../frontend/nats-workspace.js"), "utf8");

test("NATS write operations match the Go allowlist and are marked as writes", () => {
  const c = studio();
  vm.runInContext(workspace, c);
  const ops = Array.from(c.nsCatalog()).flatMap(([, list]) => Array.from(list));
  const block = go("write.go").match(/var writes = map\[string\]bool\{([^}]*)\}/)[1];
  const allowed = Array.from(block.matchAll(/"(\w+)": true/g), m => m[1]);
  assert.ok(allowed.length > 20);
  assert.deepEqual(ops.filter(o => o[3]).map(o => o[0]).sort(), allowed.sort());
});

test("NATS error codes from Go have their own message", () => {
  const c = studio();
  const unknown = c.natsProblem("no such code");
  const codes = new Set();
  for (const file of ["session.go", "write.go", "guard.go", "read.go", "archive.go", "studio.go"]) {
    for (const m of go(file).matchAll(/errors\.New\("([a-z-]+)"\)/g)) codes.add(m[1]);
  }
  assert.ok(codes.has("backup-required") && codes.has("unsafe-peer") && codes.has("uncertain"));
  codes.delete("connection"); // the default message is about connecting
  for (const code of codes) assert.notEqual(c.natsProblem(code), unknown, code);
});

test("NATS warns about single replicas before retiring a peer", () => {
  assert.match(workspace, /action==="removePeer"\) note=__\("[^"]*single replica[^"]*lost/);
});

test("NATS errors read the same whether the bridge wraps them or not", () => {
  const c = studio();
  for (const code of ["timeout", "backup-required", "missing"]) {
    assert.equal(c.natsProblem(new Error(code)), c.natsProblem(code));
    assert.notEqual(c.natsProblem(new Error(code)), c.natsProblem("connection"));
  }
});

test("NATS groups digits and names durations without changing the value", () => {
  const c = studio();
  const text = (html) => html.replace(/<[^>]*>/g, "");
  for (const v of ["0", "999", "1000", "104120", "18446744073709551615"]) assert.equal(text(c.nsNum(v)), v);
  assert.equal(c.nsNum("104120"), '104<span class="ns-3">120</span>');
  assert.equal(c.nsNum("<b>"), "&lt;b>");
  assert.equal(c.nsDuration("604800000000000"), "7 d");
  assert.equal(c.nsDuration("5400000000000"), "1 h 30 min");
  // Never rounded: a remainder is always told.
  assert.equal(c.nsDuration("1000000001"), "1 s 1 ns");
  assert.equal(c.nsDuration("9223372036854775807"), "106751 d 23 h 47 min 16 s 854775807 ns");
  assert.equal(c.nsDuration("-1"), "-1");
});

test("NATS keeps exact values next to rounded sizes and local times", () => {
  const c = studio();
  assert.equal(c.nsBytes("93284012"), "89.0 MiB");
  assert.equal(c.nsBytes("18446744073709551615"), "16.0 EiB");
  const html = c.natsReport({ status: "ok", streams: [{ name: "s", messages: "1", bytes: "93284012" }] }, 0, {});
  assert.match(html, /title="93284012 B"/);
  assert.match(c.nsTime("2026-12-22T16:02:11.4821733Z"), /title="UTC 2026-12-22T16:02:11\.4821733Z"/);
  assert.equal(c.nsTime("<x>"), "&lt;x>");
});
