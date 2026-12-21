// ui-cdp.mjs: measures the real desktop app's window (WebView2 on Windows) over the Chrome DevTools
// Protocol, against the workspace scripts/perf-setup.sh builds. Test tooling only: it starts the app
// with WebView2's remote debugging port on, instruments the page from outside (wrapping paintDocker,
// observing long tasks) and changes no file of the app.
//
//   node scripts/perf/ui-cdp.mjs <path-to-rihtim-desktop.exe> <out-dir> [logSeconds]
//   node scripts/perf/ui-cdp.mjs --bench <path-to-msedge-or-chrome> <out-dir> [logSeconds]
//
// --bench: Wails gives WebView2 its own browser arguments, so the app's debugging port cannot be
// turned on from outside. Then the same frontend files are served to a Chromium browser (the engine
// WebView2 is), with ui-stub.js standing in for the Go side and replaying the data the harness's
// capture scenario took from the real engine (<out-dir>/capture-*).
//
// Node 22+ (global WebSocket, fetch). Results go to <out-dir>/ui-results.json.
import { spawn, execFileSync } from "node:child_process";
import { writeFileSync, mkdirSync, readFileSync, existsSync } from "node:fs";
import { join, dirname, extname, resolve } from "node:path";
import { createServer } from "node:http";
import { fileURLToPath } from "node:url";
import { tmpdir } from "node:os";

const argv = process.argv.slice(2);
const BENCH = argv[0] === "--bench";
if (BENCH) argv.shift();
const [exe, outDir = "perf-out", logSecArg = "180"] = argv;
const LOG_SEC = Number(logSecArg);
const PORT = 9333;
mkdirSync(outDir, { recursive: true });
const results = {};
const save = () => writeFileSync(join(outDir, "ui-results.json"), JSON.stringify(results, null, 2));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const q = (arr, p) => { const s = [...arr].sort((a, b) => a - b); return s.length ? +s[Math.min(s.length - 1, Math.floor(p * s.length))].toFixed(2) : null; };
const dist = (arr) => ({ n: arr.length, p50: q(arr, 0.5), p95: q(arr, 0.95), p99: q(arr, 0.99), max: arr.length ? +Math.max(...arr).toFixed(2) : null });

// --- the app and the protocol ---------------------------------------------------------------------------
const t0 = Date.now();
let app;
if (BENCH) {
  const here = dirname(fileURLToPath(import.meta.url));
  const front = resolve(here, "../../cmd/rihtim-desktop/frontend");
  const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".json": "application/json", ".txt": "text/plain", ".svg": "image/svg+xml", ".png": "image/png" };
  const srv = createServer((req, res) => {
    const u = decodeURIComponent(new URL(req.url, "http://x").pathname);
    let file;
    if (u === "/__stub.js") file = join(here, "ui-stub.js");
    else if (u.startsWith("/__data/")) file = join(resolve(outDir), u.slice(8).replace(/[\\/]/g, ""));
    else file = join(front, u === "/" ? "index.html" : u);
    if (!existsSync(file)) { res.writeHead(404); return res.end(); }
    let body = readFileSync(file);
    if (u === "/" || u === "/index.html") body = String(body).replace("<head>", '<head><script src="/__stub.js"></script>');
    res.writeHead(200, { "Content-Type": types[extname(file)] || "application/octet-stream" });
    res.end(body);
  });
  await new Promise((r) => srv.listen(0, "127.0.0.1", r));
  const url = `http://127.0.0.1:${srv.address().port}/index.html`;
  app = spawn(exe, ["--headless=new", `--remote-debugging-port=${PORT}`, `--user-data-dir=${join(tmpdir(), "rihtim-perf-edge")}`, "--window-size=1320,840", "--no-first-run", "--disable-extensions", url], { stdio: "ignore" });
} else {
  app = spawn(exe, [], { env: { ...process.env, WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-port=${PORT}` }, stdio: "ignore", detached: false });
}
console.log("app pid", app.pid);

function procStats() {
  // The app's own process and its WebView2 processes (children of children: by parent chain).
  try {
    const ps = `$all = Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,Name,WorkingSetSize;
$ids = @(${app.pid}); do { $n = $ids.Count; $ids = @($ids + ($all | Where-Object { $ids -contains $_.ParentProcessId } | ForEach-Object ProcessId)) | Select-Object -Unique } while ($ids.Count -ne $n);
$p = Get-Process -Id $ids -ErrorAction SilentlyContinue;
$app = $p | Where-Object Id -eq ${app.pid};
"{0}|{1}|{2}|{3}" -f $app.WorkingSet64, $app.TotalProcessorTime.TotalSeconds, (($p | Measure-Object WorkingSet64 -Sum).Sum), 0; ($p | ForEach-Object { $_.TotalProcessorTime.TotalSeconds } | Measure-Object -Sum).Sum`;
    const out = execFileSync("powershell", ["-NoProfile", "-Command", ps], { encoding: "utf8" }).trim().split(/\r?\n/);
    const [ws, cpu, totalWs] = out[0].split("|");
    return { goRssMB: +(ws / 1e6).toFixed(1), goCpuSec: +(+cpu).toFixed(2), allRssMB: +(totalWs / 1e6).toFixed(1), allCpuSec: +(+out[1]).toFixed(2), at: Date.now() };
  } catch (e) { return { error: String(e) }; }
}

let target;
for (let i = 0; i < 120 && !target; i++) {
  try {
    const list = await (await fetch(`http://127.0.0.1:${PORT}/json`)).json();
    target = list.find((t) => t.type === "page");
  } catch { /* not up yet */ }
  if (!target) await sleep(250);
}
if (!target) { console.error("no WebView2 page on the debugging port"); app.kill(); process.exit(1); }
const tCdp = Date.now() - t0;
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((r) => ws.addEventListener("open", r, { once: true }));
let seq = 0;
const pending = new Map();
const events = [];
ws.addEventListener("message", (m) => {
  const msg = JSON.parse(m.data);
  if (msg.id && pending.has(msg.id)) { const { res, rej } = pending.get(msg.id); pending.delete(msg.id); msg.error ? rej(new Error(msg.error.message)) : res(msg.result); }
  else if (msg.method) events.push(msg);
});
const send = (method, params = {}) => new Promise((res, rej) => { const id = ++seq; pending.set(id, { res, rej }); ws.send(JSON.stringify({ id, method, params })); });
const evalJS0 = async (expr) => {
  const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
  return r.result.value;
};
const evalJS = evalJS0;
await send("Runtime.enable");
await send("Performance.enable");
const heap = async () => {
  const m = (await send("Performance.getMetrics")).metrics;
  const g = (n) => m.find((x) => x.name === n)?.value;
  return { jsHeapUsedMB: +(g("JSHeapUsedSize") / 1e6).toFixed(1), jsHeapTotalMB: +(g("JSHeapTotalSize") / 1e6).toFixed(1), nodes: g("Nodes"), listeners: g("JSEventListeners"), layoutCount: g("LayoutCount"), recalcStyleCount: g("RecalcStyleCount") };
};
const gc = () => send("HeapProfiler.collectGarbage");
await send("HeapProfiler.enable");

// Wait for the page's own code.
for (let i = 0; i < 200; i++) { if (await evalJS("typeof paintDocker === 'function' && !!window.go").catch(() => false)) break; await sleep(100); }
const tReady = Date.now() - t0;

// Instrumentation: paintDocker's time, long tasks, frames, input-to-frame latency, errors.
await evalJS(`(() => {
  window.__perf = { paints: [], longtasks: [], frames: 0, inputLag: [], errors: [] };
  const orig = paintDocker;
  paintDocker = function (...a) { const t = performance.now(); try { return orig.apply(this, a); } finally { __perf.paints.push({ t, d: performance.now() - t, tab: dk.tab, push: !!a[0] }); } };
  new PerformanceObserver((l) => { for (const e of l.getEntries()) __perf.longtasks.push({ t: e.startTime, d: e.duration }); }).observe({ entryTypes: ["longtask"] });
  const tick = () => { __perf.frames++; requestAnimationFrame(tick); }; requestAnimationFrame(tick);
  document.addEventListener("input", (e) => { const t0 = e.timeStamp; requestAnimationFrame(() => setTimeout(() => __perf.inputLag.push(performance.now() - t0), 0)); }, true);
  window.addEventListener("error", (e) => __perf.errors.push(String(e.message)));
  window.addEventListener("unhandledrejection", (e) => __perf.errors.push("rejection: " + String(e.reason)));
  return true;
})()`);
const take = (k) => evalJS(`(() => { const v = __perf.${k}; __perf.${k} = Array.isArray(v) ? [] : 0; return v; })()`);
const fps = async (sec) => { await take("frames"); await sleep(sec * 1000); return +((await take("frames")) / sec).toFixed(1); };

// --- 1. start and the container list ---------------------------------------------------------------------
await evalJS(`document.querySelector('.nav-item[data-view=docker]').click(); true`);
await sleep(300);
await evalJS(`document.querySelector('[data-dk-tab=containers]').click(); true`);
let tRows = null;
for (let i = 0; i < 600; i++) {
  const n = await evalJS(`document.querySelectorAll('#dk-inner tbody tr:not(.grp)').length`).catch(() => 0);
  if (n >= 100) { tRows = Date.now() - t0; break; }
  await sleep(100);
}
const rowsNow = await evalJS(`document.querySelectorAll('#dk-inner tbody tr').length`);
results.startup = { cdpUpMs: tCdp, pageReadyMs: tReady, containerRows100Ms: tRows, rows: rowsNow, proc: procStats() };
console.log(results.startup); save();

// Steady state on the container list: 60 s of pushes.
await take("paints"); await take("longtasks");
const pStart = procStats();
await sleep(60000);
const pEnd = procStats();
let paints = await take("paints"), lts = await take("longtasks");
results.containersTabIdle60s = {
  paints: paints.length, paintMs: dist(paints.map((p) => p.d)), longTasks: lts.length, longTaskMs: dist(lts.map((x) => x.d)),
  fps: await fps(5), heap: await heap(), goCpuPct: +(((pEnd.goCpuSec - pStart.goCpuSec) / 60) * 100).toFixed(1), allCpuPct: +(((pEnd.allCpuSec - pStart.allCpuSec) / 60) * 100).toFixed(1), proc: pEnd,
};
console.log(results.containersTabIdle60s); save();

// --- search: typed a key at a time ------------------------------------------------------------------------
await evalJS(`document.querySelector('#dk-filter').focus(); true`);
await take("inputLag"); await take("paints");
for (const word of ["rihtim-perf-s3-web", "noisy", "crash"]) {
  for (const ch of word) { await send("Input.insertText", { text: ch }); await sleep(60); }
  await sleep(300);
  for (let i = 0; i < word.length; i++) { await send("Input.dispatchKeyEvent", { type: "keyDown", key: "Backspace", code: "Backspace", windowsVirtualKeyCode: 8 }); await send("Input.dispatchKeyEvent", { type: "keyUp", key: "Backspace", code: "Backspace", windowsVirtualKeyCode: 8 }); await sleep(60); }
  await sleep(300);
}
const lag = await take("inputLag");
paints = await take("paints");
results.search = { keystrokes: lag.length, inputToFrameMs: dist(lag), paintsDuringTyping: paints.length, paintMs: dist(paints.map((p) => p.d)) };
console.log(results.search); save();

// --- 2. a heavy log, LOG_SEC seconds ------------------------------------------------------------------------
const logger = await evalJS(`(dk.containers.find((c) => c.name === 'rihtim-perf-noisy-logger1-1') || {}).id`);
await gc();
const heapBefore = await heap();
await take("longtasks"); await take("errors");
await evalJS(`openLogs({ id: ${JSON.stringify(logger)}, name: 'rihtim-perf-noisy-logger1-1' }); true`);
const logSamples = [];
const lp0 = procStats();
for (let s = 0; s < LOG_SEC; s += 15) {
  await sleep(15000);
  const f = await fps(2);
  logSamples.push({ t: s + 15, fps: f, ...(await heap()), lines: await evalJS(`dk.log ? dk.log.lines.length : -1`), rows: await evalJS(`document.querySelectorAll('#dk-log-rows > *').length`) });
  console.log("log", logSamples.at(-1));
}
const lp1 = procStats();
// Scroll up and down through it with the wheel while it streams.
await evalJS(`(() => { const r = document.querySelector('#dk-log').getBoundingClientRect(); window.__logPt = [r.x + r.width / 2, r.y + r.height / 2]; return true; })()`);
const [lx, ly] = await evalJS(`__logPt`);
await take("frames");
const streamLong = await take("longtasks");
const st = Date.now();
for (let i = 0; i < 40; i++) { await send("Input.dispatchMouseEvent", { type: "mouseWheel", x: lx, y: ly, deltaX: 0, deltaY: i < 20 ? -400 : 400 }); await sleep(50); }
const scrollSec = (Date.now() - st) / 1000;
const scrollFps = +((await take("frames")) / scrollSec).toFixed(1);
const scrollLong = await take("longtasks");
results.logStream = {
  seconds: LOG_SEC, heapBefore, samples: logSamples, goCpuPct: +(((lp1.goCpuSec - lp0.goCpuSec) / LOG_SEC) * 100).toFixed(1), allCpuPct: +(((lp1.allCpuSec - lp0.allCpuSec) / LOG_SEC) * 100).toFixed(1),
  scroll: { fps: scrollFps, longTasks: scrollLong.length, longTaskMs: dist(scrollLong.map((x) => x.d)) }, errors: await take("errors"), proc: lp1,
};
results.logStream.longTasksWhileStreaming = { n: streamLong.length, ms: dist(streamLong.map((x) => x.d)) };
console.log(results.logStream.scroll); save();

// Close and open again, 10 times: does the heap come back?
for (let i = 0; i < 10; i++) {
  await evalJS(`closeModalDk(); true`); await sleep(300);
  await evalJS(`openLogs({ id: ${JSON.stringify(logger)}, name: 'rihtim-perf-noisy-logger1-1' }); true`); await sleep(1500);
}
await evalJS(`closeModalDk(); true`);
await sleep(2000); await gc(); await sleep(500);
results.logReopen10 = { heapAfterCloseGC: await heap(), heapBefore };
console.log(results.logReopen10); save();

// Merged logs of the noisy project (6 loggers ~1,900 lines/s, 6 crash loops), 60 s.
await take("longtasks");
await evalJS(`openLogs({ project: 'rihtim-perf-noisy', name: 'rihtim-perf-noisy' }); true`);
const mergedSamples = [];
for (let s = 0; s < 60; s += 15) { await sleep(15000); mergedSamples.push({ t: s + 15, fps: await fps(2), ...(await heap()), lines: await evalJS(`dk.log ? dk.log.lines.length : -1`) }); console.log("merged", mergedSamples.at(-1)); }
const mlt = await take("longtasks");
results.mergedLogs = { samples: mergedSamples, longTasks: mlt.length, longTaskMs: dist(mlt.map((x) => x.d)), skippedNotes: await evalJS(`dk.log.lines.filter((l) => l.note === 'skipped').length`) };
await evalJS(`closeModalDk(); true`);
save();

// --- 3. quick switching between the tabs -------------------------------------------------------------------
await take("paints"); await take("errors"); await take("longtasks");
const tabs = ["containers", "images", "volumes", "networks", "terminal", "overview", "computer"];
const switchMs = [];
for (let round = 0; round < 5; round++) {
  for (const t of tabs) {
    const d = await evalJS(`(() => { const t = performance.now(); document.querySelector('[data-dk-tab=${t}]').click(); return performance.now() - t; })()`);
    switchMs.push(d);
    await sleep(120);
  }
}
// Images and volumes, with their data loaded: one paint each.
await evalJS(`document.querySelector('[data-dk-tab=images]').click(); true`); await sleep(4000);
const imgPaint = await evalJS(`(() => { const t = performance.now(); paintDocker(); return performance.now() - t; })()`);
await evalJS(`document.querySelector('[data-dk-tab=volumes]').click(); true`); await sleep(1500);
const volPaint = await evalJS(`(() => { const t = performance.now(); paintDocker(); return performance.now() - t; })()`);
await evalJS(`document.querySelector('[data-dk-tab=networks]').click(); true`); await sleep(1500);
const netPaint = await evalJS(`(() => { const t = performance.now(); paintDocker(); return performance.now() - t; })()`);
const counts = await evalJS(`({ images: dk.objects ? dk.objects.images.length : null, volumes: dk.objects ? dk.objects.volumes.length : null, networks: dk.networks ? dk.networks.length : null })`);
const swl = await take("longtasks");
results.tabSwitch = { clicks: switchMs.length, clickToPaintedMs: dist(switchMs), longTasks: swl.length, longTaskMs: dist(swl.map((x) => x.d)), errors: await take("errors"), paintImagesMs: imgPaint, paintVolumesMs: volPaint, paintNetworksMs: netPaint, counts };
console.log(results.tabSwitch); save();

// The console's errors and exceptions during the whole run.
results.consoleErrors = events.filter((e) => e.method === "Runtime.exceptionThrown" || (e.method === "Runtime.consoleAPICalled" && e.params.type === "error"))
  .slice(0, 30).map((e) => e.method === "Runtime.exceptionThrown" ? e.params.exceptionDetails.exception?.description || e.params.exceptionDetails.text : e.params.args.map((a) => a.value ?? a.description).join(" "));
results.finalNoGC = await heap();
await gc(); await sleep(500);
results.final = { heap: await heap(), proc: procStats(), totalSec: (Date.now() - t0) / 1000 };
save();
console.log("done", results.final);
ws.close();
app.kill();
process.exit(0);
