// Tests of compare.mjs: node --test scripts/perf/compare.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync, readFileSync, mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const script = join(dirname(fileURLToPath(import.meta.url)), "compare.mjs");

function run(base, cur, { ui, fail } = {}) {
  const root = mkdtempSync(join(tmpdir(), "rihtim-compare-"));
  const b = join(root, "base"), c = join(root, "cur");
  mkdirSync(b); mkdirSync(c);
  if (base) writeFileSync(join(b, "results.json"), JSON.stringify(base));
  writeFileSync(join(c, "results.json"), JSON.stringify(cur));
  if (ui) writeFileSync(join(c, "ui-results.json"), JSON.stringify(ui));
  const report = join(root, "report.md");
  const args = [script, base ? b : "", c, report, ...(fail ? ["--fail-on-regression"] : [])];
  const p = spawnSync(process.execPath, args, { encoding: "utf8" });
  return { code: p.status, out: p.stdout + p.stderr, md: p.status === 1 ? "" : readFileSync(report, "utf8") };
}

const lat = (p50, p95) => ({ N: 10, P50: p50, P95: p95 });

test("a large slowdown is a regression and fails with --fail-on-regression", () => {
  const r = run({ api: { info: lat(10, 20) } }, { api: { info: lat(30, 60) } }, { fail: true });
  assert.equal(r.code, 2);
  assert.match(r.md, /Gerilemeler \(2\)/);
  assert.match(r.md, /api \/ info · P95 \| 20\.0 ms \| 60\.0 ms \| \+200 %/);
});

test("a change under the noise floor is not a regression", () => {
  // +100 % but only 2 ms: below the 5 ms floor.
  const r = run({ api: { info: lat(2, 2) } }, { api: { info: lat(4, 4) } }, { fail: true });
  assert.equal(r.code, 0);
  assert.match(r.md, /gerileme yok/);
});

test("a faster run is listed as an improvement", () => {
  const r = run({ soak: { passDurationMs: lat(15000, 15000) } }, { soak: { passDurationMs: lat(300, 400) } });
  assert.equal(r.code, 0);
  assert.match(r.md, /İyileşmeler \(2\)/);
  assert.match(r.md, /soak \/ passDurationMs · P95 \| 15000 ms \| 400 ms \| -97 %/);
});

test("higher is better for rates", () => {
  const r = run({ proxy: { conc16: { rps: 10000 } } }, { proxy: { conc16: { rps: 5000 } } }, { fail: true });
  assert.equal(r.code, 2);
  assert.match(r.md, /proxy \/ conc16 \/ rps/);
});

test("correctness failures are reported and fail the run", () => {
  const cur = { bulk: { restart: { snapshotVsEngineMismatches: 1 } }, cancel: { shellProcsInContainerBefore: 0, shellProcsInContainerAfter: 3 } };
  const r = run(cur, cur, { fail: true });
  assert.equal(r.code, 2);
  assert.match(r.md, /Doğruluk hataları/);
  assert.match(r.md, /snapshotVsEngineMismatches = 1/);
  assert.match(r.md, /shellProcsInContainerAfter = 3 \(before: 0\)/);
});

test("endpoint counts are not compared, scenario totals are", () => {
  const base = { api: { requests: { requests: 100, byEndpoint: { "GET /info": 10 } } } };
  const cur = { api: { requests: { requests: 100, byEndpoint: { "GET /info": 90 } } } };
  const r = run(base, cur, { fail: true });
  assert.equal(r.code, 0);
  assert.doesNotMatch(r.md, /GET \/info/);
  assert.match(r.md, /api \/ requests \/ requests/);
});

test("without a baseline only the current numbers are listed", () => {
  const r = run(null, { api: { info: lat(10, 20) } }, { ui: { search: { inputToFrameMs: { p50: 20, p95: 70 } } }, fail: true });
  assert.equal(r.code, 0);
  assert.match(r.md, /baseline bulunamadı/);
  assert.match(r.md, /ui \/ search \/ inputToFrameMs · P95/);
});

test("a missing results.json is an error", () => {
  const root = mkdtempSync(join(tmpdir(), "rihtim-compare-"));
  const p = spawnSync(process.execPath, [script, "", root, join(root, "r.md")], { encoding: "utf8" });
  assert.equal(p.status, 1);
});
