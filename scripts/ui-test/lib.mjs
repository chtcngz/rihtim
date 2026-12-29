// The driver: starts a test build of Rıhtım with settings, workspaces and a compose project of its own
// under one root folder, and works its page over the debugging port. No mouse or keyboard of the user.
import { spawn, spawnSync, execFileSync, execFile } from "node:child_process"; import { createRequire } from "node:module";
import { setTimeout as sleep } from "node:timers/promises"; import * as fs from "node:fs"; import path from "node:path"; import os from "node:os";
import { fileURLToPath } from "node:url"; import { inspect, places } from "./layout.mjs";
const linux = process.platform === "win32" ? null : await import("./linux.mjs");
const HERE = path.dirname(fileURLToPath(import.meta.url));

export function driver(o = {}) {
  const S = { modules: o.modules || HERE, root: path.resolve(o.root || path.join(os.tmpdir(), "rihtim-ui-test")), name: o.name || "rihtim-ui-test", port: o.port || 9333, exe: o.exe, errs: [], sleep, fs, path };
  const { chromium } = createRequire(path.join(o.modules || HERE, "x.js"))("playwright-core"), at = (...a) => path.join(S.root, ...a); S.chromium = chromium; S.opt = { dataccDir: o["datacc-dir"], cli: o.cli };
  Object.assign(S, { at, out: at("out"), shots: at("out", "shots"), project: at("project"), ws: at("ws", S.name) });

  // ---- waiting and checking
  S.slow = process.platform === "darwin" ? 4 : 1; // GitHub's Macs, with Docker in a virtual machine
  S.until = async (what, fn, s = 20) => { s *= S.slow; let l; for (const e = Date.now() + s * 1000; Date.now() < e; await sleep(200)) { try { l = await fn(); if (l) return l; } catch (x) { l = x; } } throw Error(`${what}: not in ${s} s · ${String(l?.message ?? JSON.stringify(l)).slice(0, 200)}`); };
  S.must = (c, m) => { if (!c) throw Error(String(m ?? "not so").slice(0, 1500)); return c; };
  S.same = (a, b, m = "") => S.must(a === b, `${m} want ${JSON.stringify(b)}, got ${JSON.stringify(a)}`);

  // ---- docker and the trial's data
  // The gateway's address, as the workspace's rihtim.yaml has it.
  S.gw = () => "http://localhost:" + (fs.readFileSync(path.join(S.ws, "rihtim.yaml"), "utf8").match(/^gateway:[\s\S]*?\n\s+port: (\d+)/m)?.[1] || 18080);
  S.env = () => ({ ...process.env, APPDATA: at("appdata"), ...(linux && { XDG_CONFIG_HOME: at("appdata") }), RIHTIM_WORKSPACES: at("ws") });
  S.docker = (...a) => { const r = spawnSync("docker", a, { encoding: "utf8", windowsHide: true }); return ((r.stdout || "") + (r.stderr || "")).trim(); };
  S.ctn = (s) => `${S.name}-${s}-1`;
  S.exec = (s, ...a) => S.docker("exec", S.ctn(s), ...a);
  S.psql = (q, db = "shop") => { const r = spawnSync("docker", ["exec", "-i", S.ctn("db"), "psql", "-U", "demo", "-d", db, "-v", "ON_ERROR_STOP=1", "-qtA"], { input: q, encoding: "utf8", windowsHide: true }); return ((r.stdout || "") + (r.stderr || "")).trim(); };
  S.redis = (...a) => S.docker("exec", S.ctn("redis"), "redis-cli", "-a", "demo", "--no-auth-warning", ...a);

  // The Spring Boot services' image: only their own tests need it. Its first build takes a minute or two.
  S.spring = () => { const n = S.name + "-spring"; if (S.docker("images", "-q", n)) return; const out = S.docker("build", "-t", n, at("project/spring")); S.must(S.docker("images", "-q", n), "the Spring image: " + out.slice(-600)); };

  // The web pages with faults in them: only their own tests need these images, which npm fills.
  S.pages = () => { for (const n of ["magaza", "yonetim", "eski"]) { const i = `${S.name}-${n}`; if (S.docker("images", "-q", i)) continue; const out = S.docker("build", "-t", i, at("project", n === "eski" ? "yonetim" : n)); S.must(S.docker("images", "-q", i), `the image of ${n}: ` + out.slice(-600)); } };
  /** A page of the developer's, in a browser of its own beside Rıhtım. */
  S.visit = async (url) => { S.edge ??= await S.launch(); const p = await S.edge.newPage(); await p.goto(url); return p; };

  // ---- the trial itself
  S.setup = async () => {
    for (const d of ["appdata/rihtim", "ws/" + S.name, "out/shots"]) fs.mkdirSync(at(d), { recursive: true });
    if (!fs.existsSync(at("project"))) {
      fs.cpSync(path.join(HERE, "project"), at("project"), { recursive: true });
      const c = at("project", "docker-compose.yml"); fs.writeFileSync(c, fs.readFileSync(c, "utf8").replaceAll("__NAME__", S.name));
    }
    const y = at("ws", S.name, "rihtim.yaml");
    if (!fs.existsSync(y)) fs.writeFileSync(y, `project: ${S.name}\ncompose:\n  dir: ${S.project.replaceAll("\\", "/")}\n  files:\n    - docker-compose.yml\ngateway:\n  port: 18080\n  dashboard_port: 18090\nservices:\n  web: {route: /, port: 80}\n  api: {route: /api, port: 8080, strip_prefix: true, local_port: 18099, switch: true}\n  magaza: {route: /magaza, port: 80, strip_prefix: true}\n  yonetim: {route: /yonetim, port: 80, strip_prefix: false}\n  eski: {route: /eski, port: 80, strip_prefix: false}\n  rapor: {route: /rapor, port: 8080}\n`);
    const real = path.join(process.env.APPDATA || "", "rihtim", "contexts.json"), cx = at("appdata/rihtim/contexts.json"); // the user's engines, read only
    if (!fs.existsSync(cx) && fs.existsSync(real)) fs.copyFileSync(real, cx);
    // Docker Desktop's settings are found next to the app's: with an engine of its own the trial has the real ones.
    const dd = path.join(process.env.APPDATA || "", "Docker"); if (o["own-engine"] && process.env.APPDATA && fs.existsSync(dd) && !fs.existsSync(at("appdata/Docker"))) fs.symlinkSync(dd, at("appdata/Docker"), "junction");
    const st = at("appdata/rihtim/settings.json"); if (!fs.existsSync(st)) fs.writeFileSync(st, JSON.stringify({ workspace: S.ws, notifications: false, language: "en", pet: { enabled: false } })); // the mascot walks over the page and takes clicks: its own test switches it on
    if (!S.docker("images", "-q", S.name + "-api")) S.docker("build", "-t", S.name + "-api", at("project/api"));
  };
  S.cleanup = async () => {
    await S.quit();
    for (const id of S.docker("ps", "-aq", "--filter", "label=com.docker.compose.project=" + S.name).split(/\s+/).filter(Boolean)) S.docker("rm", "-f", id);
    for (const k of ["volume", "network"]) for (const n of S.docker(k, "ls", "--filter", "label=com.docker.compose.project=" + S.name, "--format", "{{.Name}}").split(/\s+/).filter(Boolean)) S.docker(k, "rm", n);
    S.docker("rm", "-f", S.name + "-dk"); S.docker("volume", "rm", S.name + "-dk"); S.docker("rmi", ...["api", "spring", "magaza", "yonetim", "eski"].map((n) => `${S.name}-${n}`));
    fs.rmSync(at("appdata/Docker"), { force: true }); // the link alone: what it leads to is Docker Desktop's own
    if (path.basename(S.root) === "rihtim-ui-test") fs.rmSync(S.root, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 });
  };
  S.start = async () => {
    const log = fs.openSync(at("out/app.log"), "a");
    S.app = linux ? await linux.start(S, log) : spawn(S.exe, [], { detached: true, cwd: S.root, stdio: ["ignore", log, log], env: { ...process.env, APPDATA: at("appdata"), RIHTIM_WORKSPACES: at("ws"), RIHTIM_TEST_PORT: String(S.port) } });
    fs.closeSync(log); S.app.unref(); S.pid = S.app.pid; fs.writeFileSync(at("out/app.pid"), String(S.pid)); await S.attach();
  };
  S.attach = async () => {
    S.pid ??= Number(fs.readFileSync(at("out/app.pid"), "utf8"));
    S.browser = await S.until("the app's page", () => chromium.connectOverCDP("http://127.0.0.1:" + S.port, { timeout: 25000 }).catch((e) => { if (process.platform === "darwin" && /Timeout/.test(e.message)) S.openPage?.(); throw e; }), 40) // on a slow Mac the first Chromium at times never answers;
    S.p = await S.until("the page", () => S.browser.contexts()[0]?.pages().find((x) => (linux ? /^http:/ : /wails/).test(x.url())));
    S.p.setDefaultTimeout(6000 * S.slow); S.f = null;
    if (process.platform === "darwin") { // the same keys as a Mac has them
      const press = S.p.keyboard.press.bind(S.p.keyboard), own = { "Control+End": "Meta+ArrowDown", "Control+Home": "Meta+ArrowUp" };
      S.p.keyboard.press = (k, o) => press(own[k] ?? k.replace(/^Control\+(?=([a-z]|Enter)$)/, "Meta+"), o);
    }
    S.p.on("pageerror", (e) => S.errs.push("page error: " + e.message));
    await linux?.attach(S);
    // A run that was cut while no workspace was open leaves the app that way.
    await S.until("the workspace", async () => { if (await S.p.evaluate(() => state.workspace && !state.workspace.root)) await S.workspace(S.ws); return S.p.evaluate(() => state.services?.length > 0 || !!state.workspace?.dockerError); }, 40); // without Docker its services are not known
  };
  S.alive = () => { try { process.kill(S.pid, 0); return true; } catch { return false; } };
  S.quit = async () => { await S.browser?.close().catch(() => 0); S.page?.kill(); if (S.pid && S.alive()) { process.kill(S.pid); await S.until("quit", () => !S.alive(), 10).catch(() => 0); await S.until("the port is free", () => fetch(`http://127.0.0.1:${S.port}/json/version`).then(() => false, () => true), 15).catch(() => 0); } S.browser = S.p = S.f = S.pid = null; };
  S.crash = () => { const t = fs.readFileSync(at("out/app.log"), "utf8"), i = Math.max(t.lastIndexOf("[WebView2 Error]"), t.lastIndexOf("panic:")); return i < 0 ? "" : t.slice(i).split("\n").filter((l) => /Error|panic|\d: /.test(l)).slice(0, 4).map((l) => l.replace(/^\S+ \S+ /, "")).join(" < "); };
  S.windows = (what, file) => linux ? linux.windows(S, what, file) : new Promise((r) => execFile("powershell", ["-NoProfile", "-ExecutionPolicy", "Bypass", "-File", path.join(HERE, "windows/windows.ps1"), "-own", String(S.pid), "-do", what, ...(file ? ["-path", Buffer.from(file).toString("base64")] : [])], { windowsHide: true }, (e, a, b) => r((a + b).trim() + (e ? " exit " + e.code : ""))));

  // ---- looking
  S.shot = async (n) => { const f = path.join(S.shots, n + ".png"); await S.p.screenshot({ path: f, timeout: 15000, scale: "css" }); return f; };
  S.launch = () => chromium.launch(linux ? { executablePath: process.env.CHROMIUM } : { channel: "msedge", headless: true });
  S.sheet = async (name, list) => { list = list.filter((n) => fs.existsSync(path.join(S.shots, n + ".png"))); S.edge ??= await S.launch(); const g = await S.edge.newPage({ viewport: { width: 1900, height: 1230 } }); await g.setContent(`<body style="margin:0;background:#555;display:grid;grid-template-columns:1fr 1fr;gap:6px">${list.map((n) => `<div style="color:#fff;font:14px sans-serif">${n}<img src="data:image/png;base64,${fs.readFileSync(path.join(S.shots, n + ".png")).toString("base64")}" style="width:100%;display:block"></div>`).join("")}</body>`); const f = path.join(S.shots, "_" + name + ".png"); await g.screenshot({ path: f, fullPage: true }); await g.close(); return f; };
  // the size lasts as long as this session does, so it is kept open
  S.size = async (w, h) => { if (S.sizer?.of !== S.p) S.sizer = Object.assign(await S.p.context().newCDPSession(S.p), { of: S.p }); if (w) await S.sizer.send("Emulation.setDeviceMetricsOverride", { width: w, height: h, deviceScaleFactor: 0, mobile: false }); else await S.sizer.send("Emulation.clearDeviceMetricsOverride"); await sleep(600); if (w) S.same(await S.p.evaluate(() => innerWidth), w, "the window's width"); };
  S.txt = async (s = "#main") => (await S.p.locator(s).first().innerText()).replace(/\n+/g, " | ");
  S.toasts = () => S.p.evaluate(() => [...document.querySelectorAll("#toasts > *")].map((t) => t.innerText.replace(/\n+/g, " / ")));
  S.modal = () => S.p.evaluate(() => [...document.querySelectorAll(".modal-back")].some((m) => m.offsetParent || m.getClientRects().length));

  S.SIZES = [["narrow", 1000, 680], ["default", 1320, 840], ["wide", 1920, 1080]];
  S.inspect = (ignore = [], where = S.p) => where.evaluate(inspect, ignore);
  S.places = (sels, where = S.p) => where.evaluate(places, sels);
  /** Every size of the window: go() brings the screen up, then the page (and the frame) is judged. */
  S.layout = async (label, go, { frame = false, ignore = [] } = {}) => { const bad = []; try { for (const [n, w, h] of S.SIZES) { await S.size(w, h); await go?.(n); await sleep(300); const found = [...await S.inspect(ignore), ...(frame ? await S.inspect(ignore, S.f) : [])]; await S.shot(`layout-${label}-${n}`); for (const x of found) bad.push(`${n}: ${x}`); } } finally { await S.size(); } S.must(!bad.length, bad.length + " · " + bad.join(" ;; ")); };

  /** Closes what is open over the page: Escape, and Cancel or Close for a dialog Escape leaves. */
  // A question hidden in Traefik Studio's dialog (H14) would hold the keyboard: it is answered no, and the Studio closed.
  S.clear = async () => { await S.p.evaluate(() => { document.querySelector('[data-cf="no"]')?.click(); document.querySelector('#traffic-studio')?.close?.(); document.querySelectorAll('dialog:modal').forEach((d) => d.close()); if (state.wsMenuOpen) toggleWsMenu(false); }).catch(() => 0); for (let i = 0; i < 4 && await S.modal(); i++) { await S.p.keyboard.press("Escape"); await sleep(250); const b = S.p.locator(".modal-back button:visible").filter({ hasText: /^\s*(Cancel|Close|Vazgeç|Kapat|İptal)\s*$/ }); if (await b.count()) await b.last().click({ timeout: 1000 }).catch(() => 0); await sleep(250); } };

  // ---- Rıhtım
  S.open = async (n) => { await S.p.locator(`#services [data-select="${n}"]`).first().click(); await S.until(n + " is open", () => S.p.evaluate((n) => state.selected === n, n), 5); await sleep(300); };
  /** Opens a workspace by its folder; what runs in the one that is left goes on. */
  S.workspace = async (root) => { const at = () => S.p.evaluate(() => (state.workspace?.root || "").replaceAll("\\", "/").toLowerCase()), want = root.replaceAll("\\", "/").toLowerCase(); if (await at() === want) return; await S.clear(); await S.p.evaluate((r) => void openWorkspace(r), root); await S.until("the workspace is open", async () => { const b = S.p.locator('[data-sw="leave"]:visible'); if (await b.count()) await b.click(); return await at() === want; }, 25); await sleep(700); };
  /** A tab of a row, by its attribute; where the window has no room for it, from the row's "N more" menu. */
  S.rowTab = async (attr) => { let t = S.p.locator(`#main [${attr}]`).first(); await t.waitFor({ state: "attached" });
    for (let i = 0; ; i++) try { // an open panel lies over the page, with the tabs in its own bar; it can open meanwhile
      const bar = S.p.locator(`#explorer:visible .xp-bar [${attr}]`); t = await bar.count() ? bar.first() : S.p.locator(`#main [${attr}]`).first();
      if (!await t.evaluate((e) => e.classList.contains("tab-out"))) return await t.click({ timeout: 2000 });
      if (!await S.p.locator(`.tab-menu [${attr}]`).count()) await t.locator("xpath=..").locator("[data-tab-more]").click({ timeout: 2000 }); return await S.p.locator(`.tab-menu [${attr}]`).click({ timeout: 2000 });
    } catch (e) { if (i === 3) throw e; } };
  S.tab = async (k) => { await S.rowTab(`data-tab="${k}"`); await sleep(500); };
  S.nav = async (v) => { await S.p.locator(`aside [data-view="${v}"]`).first().click(); await sleep(900); };
  S.where = (n) => S.p.evaluate((n) => state.services.find((s) => s.name === n)?.where, n);
  S.idle = async (s = 60) => { await sleep(600); return S.until("the tasks end", () => S.p.evaluate(async () => !(await api().Tasks()).some((t) => t.running)), s); };
  S.click = (t, box = "#main") => S.p.locator(`${box} button:has-text("${t}")`).first().click();
  S.menu = async (t) => { await S.p.locator("#main .split-btn button").last().click(); await sleep(300); await S.click(t); await sleep(800); };

  // ---- datacc
  S.frame = async () => (await S.p.waitForSelector("#explorer iframe:not(.hidden)", { timeout: 40000 })).contentFrame();
  // The button comes with Docker's list of containers, which a slow machine takes longer than a click's wait for.
  S.datacc = async (service = "db") => {
    if (S.f && !S.f.isDetached() && S.dcOf === service && await S.p.locator("#explorer iframe:not(.hidden)").isVisible().catch(() => false)) return S.f;
    if (!await S.p.locator('#explorer iframe:not(.hidden)[title*="-' + service + '-"]').isVisible().catch(() => false)) { await S.open(service); await sleep(300); }
    if (!await S.p.locator('#explorer iframe:not(.hidden)[title*="-' + service + '-"]').isVisible().catch(() => false)) await S.p.locator("#main [data-xp-open], #main button:has-text('datacc'), #main [role=tab]:has-text('datacc')").first().click({ timeout: 40000 });
    S.f = await S.frame(); await S.f.waitForSelector(".tool-rail", { timeout: 40000 }); S.dcOf = service; await sleep(600); return S.f;
  };
  S.ft = async () => (await S.f.locator("body").innerText()).replace(/\n+/g, " | ");
  S.table = async (n) => { await S.datacc(); await S.f.locator('.tool-rail [title="PostgreSQL"], .tool-rail [aria-label="PostgreSQL"]').first().click(); await sleep(200); const t = S.f.locator(".tab-item").filter({ hasText: new RegExp("^" + n + "$") }); if (await t.count()) await t.first().click(); else await S.f.getByText(n, { exact: true }).first().dblclick(); await S.f.locator('tr[data-row="e0"]').first().waitFor({ timeout: 8000 }).catch(() => 0); await sleep(500); };
  S.cell = (r, c) => S.f.locator(`tr[data-row="e${r}"] td[data-col="${c}"]`);
  S.sel = async (r1, c1, r2, c2) => { await S.cell(r1, c1).click(); if (r2 !== undefined) await S.cell(r2, c2).click({ modifiers: ["Shift"] }); await sleep(150); };
  S.format = async (n) => { await S.f.locator('button[title^="Ctrl+C copies"]').click(); await sleep(200); await S.f.locator(".format-item").getByText(n, { exact: true }).first().click(); await sleep(200); };
  S.save = async () => { await S.f.locator('button[title^="Submit changes"]').first().click(); await sleep(600); const b = S.f.locator("[role=dialog] button, .modal button").filter({ hasText: /Execute|Submit|Apply|Run|Commit/ }); if (await b.count()) await b.last().click(); await sleep(1000); };
  S.revert = () => S.f.locator('button[title^="Revert pending"]').click({ timeout: 1500 }).catch(() => 0);
  S.sql = async (q, run = true) => { await S.datacc(); await S.f.locator('.tool-rail [title="PostgreSQL"], .tool-rail [aria-label="PostgreSQL"]').first().click(); if (!await S.f.locator(".cm-content:visible").count()) await S.f.locator("[title='New SQL Console']").last().click(); const e = S.f.locator(".cm-content:visible").last(); await e.waitFor(); await e.click(); await S.p.keyboard.press("Control+a"); await S.p.keyboard.insertText(q); await S.p.keyboard.press("Escape"); if (run) { await S.p.keyboard.press("Control+Enter"); await sleep(900); } };
  S.dialog = () => S.f.locator(".modal-card:visible, [role=dialog]:visible, .import-dialog:visible").last();
  S.importFrom = async (table) => { await S.datacc(); await S.f.getByText(table, { exact: true }).first().click({ button: "right" }); await sleep(250); await S.f.getByText("Import from File…", { exact: true }).click(); };
  S.exportTo = async (kind, scope, file) => { const F = at("out", file); fs.rmSync(F, { force: true }); if (!await S.f.locator(".export-menu").count()) await S.f.locator('button[title^="Export to a file"]').click(); const s = S.f.locator(".export-menu select").first(); await s.selectOption({ label: (await s.locator("option").allInnerTexts()).find((x) => kind.test(x)) }); await S.f.locator(".export-menu").getByText(scope, { exact: true }).click(); await S.f.locator(".export-menu button").filter({ hasText: "Save File" }).click(); const d = await S.windows("choose", F); await S.until("the file is written: " + d, () => fs.existsSync(F) && fs.statSync(F).size, 12); return F; };

  // ---- the clipboard: what the user has in it is kept and put back
  S.clipHold = async () => { const flag = at("out/clip.flag"); fs.rmSync(flag, { force: true }); spawn("powershell", ["-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-File", path.join(HERE, "windows/clipboard.ps1"), flag], { windowsHide: true, stdio: "ignore" }); await S.until("the clipboard is kept", () => fs.existsSync(flag) && fs.readFileSync(flag).length > 2); if (/closed/.test(fs.readFileSync(flag, "utf8"))) { fs.rmSync(flag, { force: true }); throw Error("Clipboard operation: closed"); } S.held = true; };
  S.locked = () => { try { return /LogonUI/i.test(execFileSync("tasklist", ["/fi", "imagename eq LogonUI.exe", "/nh"], { encoding: "utf8", windowsHide: true })); } catch { return false; } };
  S.clipBack = async () => { if (S.held) { fs.rmSync(at("out/clip.flag"), { force: true }); await sleep(1200); S.held = false; } };
  S.clip = () => execFileSync("powershell", ["-NoProfile", "-STA", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8;Get-Clipboard -Raw"], { encoding: "utf8", windowsHide: true }).replace(/\r\n$/, "");
  S.setClip = (t) => execFileSync("powershell", ["-NoProfile", "-STA", "-Command", "Set-Clipboard -Value ([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:KT)))"], { env: { ...process.env, KT: Buffer.from(t).toString("base64") }, windowsHide: true });
  S.copy = async () => { await S.p.keyboard.press("Control+c"); await sleep(600); return S.clip(); };
  S.paste = async (t, r, c, r2, c2) => { S.setClip(t); await S.sel(r, c, r2, c2); await S.p.keyboard.press("Control+v"); await sleep(700); };

  S.close = async () => { await S.clipBack(); await S.edge?.close(); await S.browser?.close().catch(() => 0); };
  return S;
}
