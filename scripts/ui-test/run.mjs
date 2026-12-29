// node run.mjs --exe <test build> [what to run] [--keep] [--root <folder>]
//   (nothing)                      every category
//   --category docker,redis        these, and the core
//   --changed <file,file>|-        what those changed files touch (- reads them from stdin)
//   --git <base>..<head> --repo-dir <folder>   the same from a repo's history
//   --repo rihtim|datacc           which map the changed files belong to (rihtim)
//   --only <text>                  scenarios whose name has this text
//   --own-engine                   also those that clean up the whole engine: never on a computer somebody works on
//   --list                         say what would run, and why, without running it
// Exit 0 when all pass but for known faults, 1 when a new one fails.
import { driver } from "./lib.mjs"; import { impact, map } from "./impact.mjs";
import path from "node:path"; import * as fs from "node:fs"; import { execFileSync } from "node:child_process"; import { parseArgs } from "node:util";
const { values: a } = parseArgs({ options: Object.fromEntries(["exe", "category", "changed", "git", "repo-dir", "repo", "only", "root", "name", "modules", "port", "datacc-dir", "cli"].map((k) => [k, { type: "string" }]).concat(["keep", "list", "own-engine"].map((k) => [k, { type: "boolean" }]))) });

let cats = Object.keys(map.categories), why = null;
if (a.category) cats = [...new Set([...map.core, ...a.category.split(",")])];
if (a.changed || a.git) {
  const files = a.git ? execFileSync("git", ["-C", a["repo-dir"] || ".", "diff", "--name-only", a.git.replace(/^(.+?)\.\.(?!\.)/, "$1...")], { encoding: "utf8" }) : a.changed === "-" ? fs.readFileSync(0, "utf8") : a.changed.replaceAll(",", "\n");
  const i = impact(a.repo || "rihtim", files.split("\n")); cats = i.categories; why = i.why;
  if (i.unknown.length) console.log("not in the map, so everything runs: " + i.unknown.join(", "));
}
for (const c of cats) if (!map.categories[c]) { console.error(`no category "${c}": ${Object.keys(map.categories).join(", ")}`); process.exit(2); }
const list = [], empty = [];
for (const c of cats) { const u = new URL(`./scenarios/${c}.mjs`, import.meta.url); if (!fs.existsSync(u)) { empty.push(c); continue; } for (const s of (await import(u)).default) if (!a.only || s.name.toLowerCase().includes(a.only.toLowerCase())) list.push({ ...s, category: c }); }
if (why) for (const c of cats) console.log(`${c}: ${why[c].slice(0, 4).join(", ")}${why[c].length > 4 ? ` +${why[c].length - 4}` : ""}`);
if (empty.length) console.log("no scenarios yet: " + empty.join(", "));
if (a.list) { for (const s of list) console.log(`${s.category} · ${s.name}${s.known ? `  [known fault: ${s.known}]` : ""}`); process.exit(0); }
for (const k of ["exe", "cli", "datacc-dir", "root", "modules"]) if (a[k]) a[k] = path.resolve(a[k]);
if (!a.exe && !a.root) { console.error("--exe: a test build (node build.mjs <source> <out.exe>)"); process.exit(2); }

const S = driver({ ...a, port: Number(a.port) || 9333 }), res = [], t0 = Date.now();
await S.setup();
const up = async () => { S.browser = null; if (S.pid && !S.alive()) S.pid = null; const on = await fetch(`http://127.0.0.1:${S.port}/json/version`).then(() => 1, () => 0); await (on ? S.attach() : S.start()); };
await up();
for (const s of list) {
  const t = Date.now(); let ok = true, note = "";
  if (s.wholeEngine && !a["own-engine"]) { res.push({ category: s.category, name: s.name, ok: false, skip: true, note: `${s.wholeEngine === true ? "cleans up the whole engine" : s.wholeEngine}: only with --own-engine`, ms: 0 }); console.log(`SKIP  ${s.category} · ${s.name}\n      only with --own-engine`); continue; }
  const not = await s.unless?.(S); if (not) { res.push({ category: s.category, name: s.name, ok: false, skip: true, note: not, ms: 0 }); console.log(`SKIP  ${s.category} · ${s.name}\n      ${not}`); continue; }
  // A category whose screen this version does not have yet says so, instead of failing.
  if (map.needs?.[s.category] && S.alive() && !await S.p.locator(map.needs[s.category]).count()) { res.push({ category: s.category, name: s.name, ok: false, skip: true, note: "this version has no such screen", ms: 0 }); console.log(`SKIP  ${s.category} · ${s.name}  — this version has no such screen`); continue; }
  S.errs.length = 0;
  try {
    if (!S.pid || !S.alive()) await up();
    await S.clear(); const r = await Promise.race([s.run(S), new Promise((_, no) => setTimeout(() => no(Error("over " + (s.limit || 60) * S.slow + " s")), (s.limit || 60) * S.slow * 1000).unref())]);
    if (typeof r === "string") note = r; if (S.errs.length) throw Error(S.errs[0]);
    if (!s.quits && !S.alive()) throw Error("Rıhtım closed by itself");
  } catch (e) { ok = false; note = String(e.message).replace(/\s+/g, " ").slice(0, 1200); if (!S.alive()) note = "Rıhtım closed by itself · " + S.crash(); else { for (let i = 0; i < 3 && /#32770/.test(await S.windows("list")); i++) await S.windows("cancel"); await S.shot("FAIL-" + (s.category + "-" + s.name).replace(/[^\w]+/g, "-").slice(0, 80)).catch(() => 0); await S.clear().catch(() => 0); } }
  try { await s.after?.(S); } catch { /* the next scenario checks its own ground */ }
  // Windows gives no clipboard and minimises nothing while the screen is locked: that says nothing of the app.
  const skip = !ok && /Clipboard operation|did not minimise/.test(note) && S.locked(); if (skip) note = "the screen is locked";
  res.push({ category: s.category, name: s.name, ok, skip, known: s.known, note, ms: Date.now() - t });
  console.log(`${ok ? "PASS" : skip ? "SKIP" : "FAIL"}  ${s.category} · ${s.name} (${((Date.now() - t) / 1000).toFixed(1)}s)${ok ? (s.known ? (s.sometimes ? "  — a fault seen now and then" : "  — the known fault is gone: take its mark off") : "") : `${s.known ? `  [known fault: ${s.known}]` : ""}\n      ${note}`}`);
}
fs.writeFileSync(S.at("out/results.json"), JSON.stringify(res, null, 1));
const skipped = res.filter((r) => r.skip), bad = res.filter((r) => !r.ok && !r.skip), known = bad.filter((r) => r.known);
const h = (x) => String(x).replace(/[&<>"]/g, (c) => `&#${c.charCodeAt()};`), fresh = bad.length - known.length;
fs.writeFileSync(S.at("out/report.html"), `<!doctype html><html lang="tr"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Rıhtım testleri</title><style>:root{color-scheme:light dark}body{font:15px/1.5 system-ui;max-width:1000px;margin:24px auto;padding:0 16px}li{margin:4px 0}small{opacity:.7}.n{color:light-dark(#b00020,#ff8a8a)}.k{color:light-dark(#8a5a00,#ffc766)}.g{color:light-dark(#0a7a2f,#7ddc97)}pre{white-space:pre-wrap;margin:2px 0;font-size:12px}</style><h1>${fresh ? `<span class="n">${fresh} yeni hata</span>` : '<span class="g">Yeni hata yok</span>'}</h1><p>${res.length - bad.length - skipped.length} test geçti, ${known.length} test bilinen bir hatadan kaldı${skipped.length ? `, ${skipped.length} test atlandı` : ""}. Süre: ${Math.round((Date.now() - t0) / 60000)} dk. ${new Date().toLocaleString("tr-TR")}</p>` + [["Yeni hatalar", "n", bad.filter((r) => !r.known)], ["Bilinen hatalar", "k", known], ["Atlananlar", "k", skipped], ["Geçenler", "g", res.filter((r) => r.ok)]].filter((x) => x[2].length).map(([b, c, l]) => `<h2 class="${c}">${b} (${l.length})</h2>` + [...new Set(l.map((r) => r.category))].map((k) => `<h3>${k}</h3><ul>` + l.filter((r) => r.category === k).map((r) => `<li>${h(r.name)} <small>${(r.ms / 1000).toFixed(1)} sn</small>${r.known ? `<br><small>${h(r.ok ? "bilinen hata artık yok, işareti kaldırılabilir" : r.known)}</small>` : ""}${r.ok || !r.note ? "" : `<pre>${h(r.note)}</pre>`}</li>`).join("") + "</ul>").join("")).join("") + "</html>");
console.log(`\n${res.length - bad.length - skipped.length} passed, ${bad.length} failed (${known.length} known), ${skipped.length} skipped in ${Math.round((Date.now() - t0) / 1000)} s`);
await S.close(); if (!a.keep) await S.cleanup();
process.exit(fresh ? 1 : 0) // a known fault alone does not fail the run;
