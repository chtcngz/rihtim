// What scripts/shots.mjs needs to know of Rıhtım: the screen tests' sample project (scripts/ui-test/project),
// how the app starts on Linux without a window of its own, and its screens.
import { execFileSync, spawn } from "node:child_process";
import { existsSync, openSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), ".."), HOME = "/tmp/rihtim-shots", PID = HOME + ".pid", NAME = "rihtim-shots";
const url = "http://127.0.0.1:34117";
export const first = "api";
export const screens = "<service>[:<tab>] (api, db, redis, kafka, nats, web …; tabs logs, env …), or nav:<view> (config, activity, performance, docker, tools, settings …) with nav:docker:<tab>";
export const harmless = /reading 'nodes'/; // wails' own development page

const sh = (cmd, args, o = {}) => execFileSync(cmd, args, { cwd: root, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], maxBuffer: 1 << 27, ...o });
const until = async (what, fn, s = 60) => { for (const end = Date.now() + s * 1000; Date.now() < end; await new Promise((r) => setTimeout(r, 300))) { try { if (await fn()) return; } catch { /* not yet */ } } throw Error(`${what}: not in ${s} s`); };

async function sample() {
  const { driver } = await import("./ui-test/lib.mjs");
  return driver({ root: HOME, name: NAME });
}
export async function up() {
  if (!existsSync(path.join(root, "scripts/ui-test/node_modules"))) sh("npm", ["install", "--no-audit", "--no-fund"], { cwd: path.join(root, "scripts/ui-test") });
  sh("bash", ["-c", "go run ./tools/relayimage && go run ./tools/engineagent && go run ./tools/dataccimage && go build -tags dev,webkit2_41 -o /tmp/rihtim-shots-app ./cmd/rihtim-desktop"]);
  const S = await sample();
  await S.setup();
  sh("docker", ["compose", "-p", NAME, "up", "-d"], { cwd: S.project });
  stop();
  if (!process.env.DISPLAY) { spawn("Xvfb", [":97"], { detached: true, stdio: "ignore" }).unref(); await until("Xvfb", () => existsSync("/tmp/.X11-unix/X97"), 10); }
  const log = openSync(HOME + ".log", "w"), env = { ...S.env(), DISPLAY: process.env.DISPLAY || ":97" };
  const p = spawn("/tmp/rihtim-shots-app", ["-devserver", url.slice(7), "-assetdir", path.join(root, "cmd/rihtim-desktop/frontend")], { cwd: HOME, env, detached: true, stdio: ["ignore", log, log] });
  p.unref(); writeFileSync(PID, String(p.pid));
  await until(`Rıhtım (${HOME}.log)`, () => fetch(url).then((r) => r.ok), 30);
  return url;
}
function stop() { try { process.kill(Number(readFileSync(PID, "utf8"))); } catch { /* it does not run */ } rmSync(PID, { force: true }); }
export async function down() { stop(); await (await sample()).cleanup(); rmSync(HOME, { recursive: true, force: true }); }

export async function load(page, { theme, lang }) {
  // The settings file's choices, for this page only.
  await page.route("**/saved-settings.js", async (r) => { const a = await r.fetch(); await r.fulfill({ response: a, body: `${await a.text()}\nObject.assign(RIHTIM_SAVED, ${JSON.stringify({ theme, language: lang })});` }); });
  await page.goto(url).catch(() => { throw Error("Rıhtım does not answer: node scripts/shots.mjs up"); });
  await page.locator("#services [data-select]").first().waitFor({ timeout: 40000 });
}
export async function go(page, screen) {
  const [kind, view, tab] = screen.split(":");
  if (kind !== "nav") {
    await page.locator(`#services [data-select="${kind}"]`).first().click();
    if (view) await page.locator(`#main [data-tab="${view}"]`).first().click();
  } else {
    await page.locator(`aside [data-view="${view}"]`).first().click();
    if (tab) await page.locator(`#main [data-dk-tab="${tab}"]`).first().click();
  }
  await page.waitForTimeout(1500); // logs and numbers come from Docker
}
