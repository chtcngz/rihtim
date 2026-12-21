#!/usr/bin/env node
// compare.mjs: compares a perf run against a baseline run and writes a Markdown report.
//
//   node scripts/perf/compare.mjs <baseline-dir> <current-dir> <report.md> [--fail-on-regression]
//
// Each dir holds results.json (the harness) and, if the UI bench ran, ui-results.json (ui-cdp.mjs).
// A missing baseline is fine: the report then lists the current numbers only.
//
// What is compared, all of it read from the JSON without a fixed list of names:
//   - latency distributions (objects with P50/P95 or p50/p95): P50 and P95, lower is better
//   - single numbers whose name ends in Ms or MB, goroutine counts, engine requests and dials of a
//     scenario: lower is better
//   - rps, linesPerSec, fps: higher is better
// A change counts as a regression only when it is worse by more than THRESHOLD and by more than the
// noise floor of its unit, so a 1 ms wobble on a 3 ms call does not show up as +33 %.
//
// Correctness checks (a non-zero mismatch or skipped-line count, shells left running, stillWrong) are
// listed on their own: those are bugs, not noise.
//
// Exit code: 0, or 2 with --fail-on-regression when a regression or a correctness failure is found.
import { readFileSync, writeFileSync, existsSync } from "node:fs";
import { join } from "node:path";

const THRESHOLD = Number(process.env.PERF_THRESHOLD ?? 0.2); // 20 %
const FLOOR = { ms: 5, mb: 2, goroutines: 5, count: 10, rate: 0 };

const args = process.argv.slice(2);
const failOnRegression = args.includes("--fail-on-regression");
const [baseDir, curDir, reportPath] = args.filter((a) => !a.startsWith("--"));
if (!curDir || !reportPath) {
  console.error("usage: compare.mjs <baseline-dir> <current-dir> <report.md> [--fail-on-regression]");
  process.exit(1);
}

const load = (dir, file) => {
  const p = dir && join(dir, file);
  if (!p || !existsSync(p)) return null;
  try { return JSON.parse(readFileSync(p, "utf8")); } catch { return null; }
};

// flatten returns Map<path, {value, better, unit}>.
function flatten(obj, prefix, out = new Map()) {
  if (obj === null || typeof obj !== "object" || Array.isArray(obj)) return out;
  const p50 = obj.P50 ?? obj.p50, p95 = obj.P95 ?? obj.p95;
  if (typeof p95 === "number") {
    const unit = /MB/i.test(prefix) ? "mb" : "ms";
    if (typeof p50 === "number") out.set(`${prefix} · P50`, { value: p50, better: "lower", unit });
    out.set(`${prefix} · P95`, { value: p95, better: "lower", unit });
    return out;
  }
  for (const [k, v] of Object.entries(obj)) {
    const path = prefix ? `${prefix} / ${k}` : k;
    if (k === "byEndpoint" || k === "samples" || k === "proc" && prefix.startsWith("ui")) continue;
    if (v && typeof v === "object") { flatten(v, path, out); continue; }
    if (typeof v !== "number") continue;
    let m = null;
    if (/(Ms|MS|ms)$/.test(k) && k !== "t") m = { better: "lower", unit: "ms" };
    else if (/MB$/.test(k)) m = { better: "lower", unit: "mb" };
    else if (k === "goroutines") m = { better: "lower", unit: "goroutines" };
    else if ((k === "requests" || k === "dials") && !/byEndpoint/.test(path)) m = { better: "lower", unit: "count" };
    else if (k === "rps" || k === "linesPerSec" || k === "fps") m = { better: "higher", unit: "rate" };
    if (m) out.set(path, { value: v, ...m });
  }
  return out;
}

function correctness(res) {
  const fails = [];
  const walk = (o, path) => {
    if (!o || typeof o !== "object") return;
    for (const [k, v] of Object.entries(o)) {
      const p = path ? `${path} / ${k}` : k;
      if ((k === "snapshotVsEngineMismatches" || k === "skippedLines" || /^skipped(Merged|Single)$/.test(k)) && v > 0)
        fails.push(`${p} = ${v}`);
      else if (k === "stillWrong" && v !== null && !(Array.isArray(v) && v.length === 0))
        fails.push(`${p} = ${JSON.stringify(v).slice(0, 200)}`);
      else if (k === "shellProcsInContainerAfter" && v > (o.shellProcsInContainerBefore ?? 0))
        fails.push(`${p} = ${v} (before: ${o.shellProcsInContainerBefore ?? 0})`);
      else if (v && typeof v === "object") walk(v, p);
    }
  };
  walk(res, "");
  return fails;
}

const fmt = (v, unit) => {
  if (v === undefined) return "–";
  const n = Math.abs(v) >= 100 ? v.toFixed(0) : Math.abs(v) >= 10 ? v.toFixed(1) : v.toFixed(2);
  return unit === "ms" ? `${n} ms` : unit === "mb" ? `${n} MB` : n;
};

const base = new Map([
  ...flatten(load(baseDir, "results.json"), ""),
  ...flatten(load(baseDir, "ui-results.json"), "ui"),
]);
const curRes = load(curDir, "results.json");
const curUi = load(curDir, "ui-results.json");
if (!curRes) { console.error(`compare: no results.json in ${curDir}`); process.exit(1); }
const cur = new Map([...flatten(curRes, ""), ...flatten(curUi, "ui")]);

const rows = [];
for (const [path, c] of cur) {
  const b = base.get(path);
  if (!b) { rows.push({ path, c, status: "new" }); continue; }
  const diff = c.value - b.value;
  const rel = b.value === 0 ? (diff === 0 ? 0 : Infinity) : diff / Math.abs(b.value);
  const worse = c.better === "lower" ? diff : -diff;
  const relWorse = c.better === "lower" ? rel : -rel;
  const floor = FLOOR[c.unit] ?? 0;
  let status = "same";
  if (worse > floor && relWorse > THRESHOLD) status = "worse";
  else if (-worse > floor && -relWorse > THRESHOLD) status = "better";
  rows.push({ path, b, c, rel, status });
}

const worse = rows.filter((r) => r.status === "worse").sort((x, y) => y.rel - x.rel);
const better = rows.filter((r) => r.status === "better").sort((x, y) => x.rel - y.rel);
const fails = correctness(curRes);
const hasBase = base.size > 0;

const pct = (r) => (r.rel === Infinity ? "+∞" : `${r.rel > 0 ? "+" : ""}${(r.rel * 100).toFixed(0)} %`);
const table = (list) =>
  ["| Ölçüm | Baseline | Bu koşu | Fark |", "| --- | ---: | ---: | ---: |",
    ...list.map((r) => `| ${r.path.replace(/\|/g, "\\|")} | ${fmt(r.b?.value, r.c.unit)} | ${fmt(r.c.value, r.c.unit)} | ${pct(r)} |`)].join("\n");

const headline = (name) => rows.find((r) => r.path === name);
const keyNames = [
  "soak / passDurationMs · P95",
  "startup / firstSnapshotMs",
  "startup / passDurationMs · P95",
  "api / stats all running, 8 workers (one pass) · P95",
  "soak / end / goroutines",
  "soak / end / rssMB",
  "ui / startup / containerRows100Ms",
  "ui / search / inputToFrameMs · P95",
];

let md = "<!-- rihtim-perf-report -->\n## Rıhtım yük testi\n\n";
md += !hasBase ? "_Karşılaştırılacak baseline bulunamadı; yalnızca bu koşunun sayıları var._\n\n"
  : worse.length === 0 && fails.length === 0 ? `✅ Baseline'a göre gerileme yok (eşik %${THRESHOLD * 100}).\n\n`
  : `⚠️ ${worse.length} ölçümde gerileme${fails.length ? `, ${fails.length} doğruluk hatası` : ""} (eşik %${THRESHOLD * 100}).\n\n`;

md += "### Öne çıkan ölçümler\n\n| Ölçüm | Baseline | Bu koşu | Fark |\n| --- | ---: | ---: | ---: |\n";
for (const n of keyNames) {
  const r = headline(n);
  if (r) md += `| ${n} | ${fmt(r.b?.value, r.c.unit)} | ${fmt(r.c.value, r.c.unit)} | ${r.b ? pct(r) : "–"} |\n`;
}
md += "\n";
if (fails.length) md += "### ❌ Doğruluk hataları\n\n" + fails.map((f) => `- \`${f}\``).join("\n") + "\n\n";
if (worse.length) md += `### 🔺 Gerilemeler (${worse.length})\n\n${table(worse.slice(0, 40))}\n\n`;
if (better.length)
  md += `<details><summary>🔻 İyileşmeler (${better.length})</summary>\n\n${table(better.slice(0, 60))}\n\n</details>\n\n`;
md += `<details><summary>Tüm ölçümler (${rows.length})</summary>\n\n${table(rows)}\n\n</details>\n`;

writeFileSync(reportPath, md);
console.log(`compare: ${rows.length} metrics, ${worse.length} worse, ${better.length} better, ${fails.length} correctness failures`);
if (failOnRegression && (worse.length || fails.length)) process.exit(2);
