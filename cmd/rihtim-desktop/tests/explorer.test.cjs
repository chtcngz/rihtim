// Run with node --test cmd/rihtim-desktop/tests/explorer.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

// The Tools screen's pull and update helpers of explorer.js, on their own.
const src = readFileSync(require.resolve("../frontend/explorer.js"), "utf8");
const part = src.slice(src.indexOf("function xpRegistryName"), src.indexOf("async function xpLoadImages"));
const context = vm.createContext({
  __: (s, ...a) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
  esc: (s) => String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
});
vm.runInContext(part + "\nthis.h = { xpRegistryName, xpPlanText, xpPullPercent, xpPullLine, xpUpdateBadge, xpVersionLine, xpVersionsHTML };", context);
const { xpRegistryName, xpPlanText, xpPullPercent, xpPullLine, xpUpdateBadge, xpVersionLine, xpVersionsHTML } = context.h;

test("docker.io is said as Docker Hub", () => {
  assert.equal(xpRegistryName("docker.io"), "Docker Hub");
  assert.equal(xpRegistryName(""), "Docker Hub");
  assert.equal(xpRegistryName("nexus.corp:8082"), "nexus.corp:8082");
});

test("a pull's line says where from, its layers and its megabytes", () => {
  const p = { phase: "pulling", registry: "nexus.corp:8082", loggedIn: true, layers: 4, done: 1, current: 1048576, total: 4194304 };
  assert.equal(xpPullLine(p), "Pulling from nexus.corp:8082 (logged in) · 1/4 layers · 1.0 MB / 4.0 MB");
  assert.equal(xpPullPercent(p), 25);
  assert.equal(xpPullLine({ phase: "pulling", registry: "docker.io" }), "Pulling from Docker Hub");
  assert.equal(xpPullPercent({ phase: "pulling", layers: 2, done: 1, total: 0 }), 50);
  assert.equal(xpPullPercent({ phase: "pulling" }), null);
  assert.equal(xpPullLine({ phase: "done", registry: "harbor.corp" }), "Pulled from harbor.corp");
  assert.equal(xpPullLine({ phase: "error", registry: "harbor.corp", error: "manifest unknown" }), "Could not pull from harbor.corp: manifest unknown");
  assert.equal(xpPullPercent({ phase: "done", total: 1, current: 1 }), null);
});

test("the update badge follows what the registry said", () => {
  assert.equal(xpUpdateBadge(undefined), "");
  assert.match(xpUpdateBadge({ newer: true, remote: "sha256:b" }), /class="st-badge warn".*Update available/);
  assert.match(xpUpdateBadge({ local: "sha256:a" }), /class="st-badge run".*Up to date/);
  assert.match(xpUpdateBadge({ unknown: true, registry: "docker.io" }), /Version unknown/);
  assert.match(xpUpdateBadge({ unknown: true, registry: "docker.io" }), /compared with Docker Hub's/);
  const off = xpUpdateBadge({ error: 'dial tcp: <no> "host"', registry: "nexus.corp" });
  assert.match(off, /Could not check nexus.corp/);
  assert.ok(!off.includes("<no>"), "the error is escaped");
});

test("the Tools screen says where a pull goes and why", () => {
  assert.equal(xpPlanText(null), null);
  const logins = xpPlanText({ logins: true, candidates: [
    { registry: "nexus.corp:8082", loggedIn: true }, { registry: "docker.io", own: true }] });
  assert.deepEqual([...logins.order], ["nexus.corp:8082 (logged in)", "Docker Hub"]);
  assert.equal(logins.why, "The registries logged in with docker login, in order.");
  assert.equal(logins.strict, "");
  const rule = xpPlanText({ rule: "docker.io", strict: true, candidates: [{ registry: "harbor.corp/hub" }] });
  assert.equal(rule.why, "By the rule for Docker Hub.");
  assert.equal(rule.strict, "Strict mode: Docker Hub is not tried.");
  assert.equal(xpPlanText({ rule: "*", candidates: [] }).why, "By the rule for any registry.");
  assert.match(xpPlanText({ candidates: [{ registry: "docker.io", own: true }] }).why, /No registry logged in/);
});

test("the card says which version of datacc opens, and why it stays", () => {
  assert.equal(xpVersionLine({ version: "0.14.0", embedded: "0.14.0" }), "Version 0.14.0 opens. It comes inside Rıhtım: no internet needed.");
  const chosen = xpVersionLine({ version: "0.12.0", embedded: "0.14.0", kept: "0.12.0", chosen: true });
  assert.match(chosen, /0\.12\.0 opens: you chose it, and it stays until you update/);
  assert.match(chosen, /A copy of 0\.12\.0 is kept/);
});

test("the version list: the newest is an update, an older one a choice, an unsupported one neither", () => {
  assert.equal(xpVersionsHTML(null, "i"), "");
  const html = xpVersionsHTML({ versions: [
    { version: "0.15.0", newest: true }, { version: "0.14.0", current: true, embedded: true },
    { version: "0.12.0", postgresFirst: true }, { version: "0.4.0", unsupported: true, postgresFirst: true }] }, "getccapps/datacc:latest", false);
  const row = (v) => html.split('<div class="row xp-version">').find((r) => r.includes(`>${v}<`));
  assert.match(row("0.15.0"), /data-xp-pull="getccapps\/datacc:latest">Update</);
  assert.match(row("0.14.0"), /In use.*Inside Rıhtım/);
  assert.doesNotMatch(row("0.14.0"), /<button/);
  assert.match(row("0.12.0"), /PostgreSQL's screen first.*data-xp-use="0\.12\.0"/);
  assert.match(row("0.4.0"), /Does not work with this Rıhtım/);
  assert.doesNotMatch(row("0.4.0"), /<button/);
  assert.match(xpVersionsHTML({ versions: [{ version: "0.12.0" }] }, "i", true), /disabled/);
});

test("offline, the version list says why it is short", () => {
  const html = xpVersionsHTML({ versions: [], error: 'no "host" <x>' }, "i", false);
  assert.match(html, /only those on this computer are listed/);
  assert.ok(!html.includes("<x>"));
});
