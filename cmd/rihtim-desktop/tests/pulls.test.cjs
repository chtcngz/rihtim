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
  IC: { upload: "" },
});
vm.runInContext(part + "\nthis.h = { PULLS, pullTrack, pullProgressHTML, pullSaveCommand, pullErrorHTML };", context);
const { PULLS, pullTrack, pullProgressHTML, pullSaveCommand, pullErrorHTML } = context.h;

const R = "extension AKHQ";
const st = (o) => Object.assign({ image: "tchiotludo/akhq:0.29.2", reason: R, attempt: 1, of: 2 }, o);

test("a pull is kept by why it is pulled, and each place that failed", () => {
  assert.equal(pullTrack(st({ phase: "pulling", reason: "" })), false);
  assert.equal(pullTrack(st({ phase: "pulling", registry: "nexus:8082" })), true);
  pullTrack(st({ phase: "error", registry: "nexus:8082", error: "manifest unknown" }));
  pullTrack(st({ phase: "pulling", attempt: 2, registry: "docker.io" }));
  pullTrack(st({ phase: "error", attempt: 2, registry: "docker.io", error: "rate limit" }));
  assert.equal(JSON.stringify(PULLS.tried[R]), JSON.stringify([
    { registry: "nexus:8082", error: "manifest unknown" }, { registry: "docker.io", error: "rate limit" }]));
  // Pulled again from the first place: the failures before are forgotten.
  pullTrack(st({ phase: "pulling", registry: "nexus:8082" }));
  assert.equal(PULLS.tried[R].length, 0);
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
  PULLS.tried[R] = [{ registry: "nexus:8082", error: "manifest <unknown>" }];
  const html = pullErrorHTML("tchiotludo/akhq:0.29.2", R, 'data-ext="start" data-id="akhq"');
  assert.match(html, /Could not pull <span class="mono">tchiotludo\/akhq:0\.29\.2<\/span>/);
  assert.match(html, /nexus:8082<\/span>: manifest &lt;unknown>/);
  assert.match(html, /data-pull-load="tchiotludo\/akhq:0\.29\.2"/);
  assert.match(html, /data-ext="start" data-id="akhq"/);
  assert.match(html, /data-dk-tab="settings"/);
  assert.match(html, /data-pull-copy="docker pull/);
  assert.doesNotMatch(pullErrorHTML("alpine:3.22", "none", ""), /Try again/);
});
