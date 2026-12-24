// Run with node --test cmd/rihtim-desktop/tests/pulls.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

// pulls.js' helpers, on their own (the progress line comes from explorer.js where it is loaded).
const src = readFileSync(require.resolve("../frontend/pulls.js"), "utf8");
const part = src.slice(src.indexOf("const PULLS"), src.indexOf("async function pullLoadFile"));
const context = vm.createContext({
  __: (s, ...a) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  esc: (s) => String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
  IC: { upload: "", download: "" },
});
vm.runInContext(part + "\nthis.h = { PULLS, pullTrack, pullProgressHTML, pullSaveCommand, pullErrorHTML };\nthis.h3 = { bundleMenuHTML };\nthis.h2 = { pullReasonText, pullsListed, pullsTotal, jobbarPullsHTML, pullsPanelHTML };", context);
const { PULLS, pullTrack, pullProgressHTML, pullSaveCommand, pullErrorHTML } = context.h;

const R = "extension AKHQ";
const st = (o) => Object.assign({ image: "tchiotludo/akhq:0.29.2", reason: R, attempt: 1, of: 2 }, o);

test("a pull is kept by why it is pulled, and each place that failed", () => {
  assert.equal(pullTrack(st({ phase: "pulling", reason: "" })), false);
  assert.equal(pullTrack(st({ phase: "pulling", registry: "nexus:8082" })), true);
  pullTrack(st({ phase: "error", registry: "nexus:8082", error: "manifest unknown" }));
  pullTrack(st({ phase: "pulling", attempt: 2, registry: "docker.io" }));
  pullTrack(st({ phase: "error", attempt: 2, registry: "docker.io", error: "rate limit" }));
  const K = "extension AKHQ\ntchiotludo/akhq:0.29.2";
  assert.equal(JSON.stringify(PULLS.tried[K]), JSON.stringify([
    { registry: "nexus:8082", error: "manifest unknown" }, { registry: "docker.io", error: "rate limit" }]));
  // Pulled again from the first place: the failures before are forgotten.
  pullTrack(st({ phase: "pulling", registry: "nexus:8082" }));
  assert.equal(PULLS.tried[K].length, 0);
});

test("the progress shows while the pull runs only", () => {
  pullTrack(st({ phase: "pulling", registry: "nexus:8082", text: "Pulling…" }));
  const html = pullProgressHTML(R);
  assert.match(html, /tchiotludo\/akhq:0\.29\.2/);
  assert.match(html, /1 of 2/);
  pullTrack(st({ phase: "done", registry: "nexus:8082" }));
  assert.equal(pullProgressHTML(R), "");
  assert.equal(pullProgressHTML("nothing"), "");
});

test("docker save's command makes a file named after the image", () => {
  assert.equal(pullSaveCommand("tchiotludo/akhq:0.29.2"), "docker pull tchiotludo/akhq:0.29.2 && docker save tchiotludo/akhq:0.29.2 | gzip > akhq-0.29.2.tar.gz");
  assert.equal(pullSaveCommand("alpine:3.22"), "docker pull alpine:3.22 && docker save alpine:3.22 | gzip > alpine-3.22.tar.gz");
});

test("the failure card lists what each place said and offers the ways out", () => {
  PULLS.tried["extension AKHQ\ntchiotludo/akhq:0.29.2"] = [{ registry: "nexus:8082", error: "manifest <unknown>" }];
  const html = pullErrorHTML("tchiotludo/akhq:0.29.2", R, 'data-ext="start" data-id="akhq"');
  assert.match(html, /Could not pull <span class="mono">tchiotludo\/akhq:0\.29\.2<\/span>/);
  assert.match(html, /nexus:8082<\/span>: manifest &lt;unknown>/);
  assert.match(html, /data-pull-load="tchiotludo\/akhq:0\.29\.2"/);
  assert.match(html, /data-ext="start" data-id="akhq"/);
  assert.match(html, /data-dk-tab="settings"/);
  assert.match(html, /data-pull-copy="docker pull/);
  assert.doesNotMatch(pullErrorHTML("alpine:3.22", "none", ""), /Try again/);
});

test("the job bar sums the running pulls and the panel lists them, running first", () => {
  for (const k of Object.keys(PULLS.byReason)) delete PULLS.byReason[k];
  assert.equal(context.h2.jobbarPullsHTML(), "");
  pullTrack({ image: "postgres:16", reason: "workspace shop", phase: "pulling", attempt: 1, of: 1, current: 1048576, total: 4194304 });
  pullTrack({ image: "redis:7", reason: "workspace shop", phase: "pulling", attempt: 1, of: 1, current: 1048576, total: 4194304 });
  pullTrack({ image: "alpine:3.22", reason: "backups", phase: "done", attempt: 1, of: 1 });
  const t = context.h2.pullsTotal();
  assert.equal(t.count, 2);
  assert.equal(t.pct, 25);
  assert.match(context.h2.jobbarPullsHTML(), /Pulling 2 images · 25%/);
  const listed = context.h2.pullsListed().map((p) => p.reason);
  assert.equal(listed[2], "backups");
  assert.equal(context.h2.pullsListed(Date.now() + 10 * 60 * 1000).length, 2); // the finished one is gone later
  const html = context.h2.pullsPanelHTML();
  assert.match(html, /2 running · 2\.0 \/ 8\.0 MB/);
  assert.match(html, /postgres:16/);
  assert.match(html, /pulled/);
});

test("why a pull runs is said in the interface's words", () => {
  const r = context.h2.pullReasonText;
  assert.equal(r("workspace shop"), "Workspace shop");
  assert.equal(r("extension AKHQ"), "Extension AKHQ");
  assert.equal(r("pull redis:7"), "Pulled again: redis:7");
  assert.equal(r("log sizes"), "Log sizes");
  assert.equal(r("tool"), "Service UI");
  assert.equal(r("something else"), "something else");
});

test("the Export menu offers the offline bundle both ways", () => {
  const html = context.h3.bundleMenuHTML();
  assert.match(html, /data-action="export-images" data-compression="gzip"/);
  assert.match(html, /data-action="export-images" data-compression="zstd"/);
  assert.match(html, /data-action="import-images"/);
  assert.match(html, /Export images \(gzip\)…[^]*Export images \(zstd\)…/);
  assert.match(html, /Import images…/);
});
