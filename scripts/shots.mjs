// Pictures of the real app with sample data: node scripts/shots.mjs up, then
//   node scripts/shots.mjs [screen...] [--theme dark,light] [--size wide,narrow | 1200x800] [--lang en]
//                          [--out DIR] [--scale 2] [--single] [--steps FILE.mjs]
//   node scripts/shots.mjs down          takes away what "up" made
// All pictures of a run are put on one sheet (less to look at); --single leaves them apart. --steps: its
// default export (page) => … runs before each picture. In a script of your own: const {page, close} = await open({screen}).
// The same file is in chtcngz/rihtim and chtcngz/datacc: change both. shots-app.mjs beside it knows the app.
import { createRequire } from "node:module";
import { mkdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import * as app from "./shots-app.mjs";

export const SIZES = { wide: [1440, 900], narrow: [1000, 680] };

/** The options and every picture they ask for. */
export function plan(args, screens = [app.first]) {
  const o = { theme: "dark", size: "wide", lang: "en", scale: "1", out: "/tmp/shots", single: false, steps: "" }, names = [];
  for (let i = 0; i < args.length; i++) {
    const k = args[i].replace(/^--/, "");
    if (k === args[i]) names.push(k);
    else if (!(k in o)) throw Error("no such option: " + args[i]);
    else if (k === "single") o.single = true;
    else if (args[i + 1] === undefined) throw Error(args[i] + " needs a value");
    else o[k] = args[++i];
  }
  const size = (s) => { const at = SIZES[s] || s.split("x").map(Number); if (at.length !== 2 || !at.every((n) => n > 0)) throw Error("no such size: " + s); return at; };
  const list = [];
  for (const screen of names.length ? names : screens)
    for (const lang of o.lang.split(",")) for (const theme of o.theme.split(",")) for (const s of o.size.split(","))
      list.push({ screen, lang, theme, size: size(s), name: [screen.replace(/[^\w-]+/g, "-"), theme, s, ...(o.lang.includes(",") ? [lang] : [])].join("_") });
  return { ...o, list };
}

function playwright() {
  const here = path.dirname(fileURLToPath(import.meta.url));
  for (const from of [here, path.join(here, "ui-test")]) for (const name of ["playwright", "playwright-core"])
    try { return createRequire(path.join(from, "x.js"))(name); } catch { /* the next place */ }
  throw Error("Playwright is not here: npm install -g playwright, or npm install in scripts/ui-test");
}

let browser;
/** The app's page on one of its screens, to work further on. */
export async function open({ screen = app.first, theme = "dark", lang = "en", size = SIZES.wide, scale = 1 } = {}) {
  browser ??= await playwright().chromium.launch(process.env.CHROMIUM ? { executablePath: process.env.CHROMIUM } : {});
  const context = await browser.newContext({ viewport: { width: size[0], height: size[1] }, deviceScaleFactor: +scale });
  const page = await context.newPage(), errors = [];
  page.setDefaultTimeout(15000);
  page.on("pageerror", (e) => { if (!app.harmless?.test(e.message)) errors.push(e.message.split("\n")[0]); });
  await app.load(page, { theme, lang });
  await app.go(page, screen);
  await page.waitForTimeout(700); // what fades in
  return { page, errors, close: () => browser.close() };
}

async function sheet(shots, file) {
  const page = await browser.newPage({ viewport: { width: shots.length > 1 ? 1900 : 1440, height: 900 } });
  await page.setContent(`<body style="margin:0;background:#666;display:grid;grid-template-columns:${shots.length > 1 ? "1fr 1fr" : "1fr"};gap:6px;font:15px sans-serif;color:#fff">` +
    shots.map((s) => `<div>${s.name}<img style="width:100%;display:block" src="data:image/png;base64,${s.png.toString("base64")}"></div>`).join(""));
  await page.screenshot({ path: file, fullPage: true });
}

async function main(args) {
  if (args[0] === "up") return console.log(`up: ${await app.up(args.slice(1))}\nscreens: ${app.screens}`);
  if (args[0] === "down") return app.down();
  const o = plan(args), steps = o.steps && (await import(pathToFileURL(path.resolve(o.steps)).href)).default;
  mkdirSync(o.out, { recursive: true });
  const shots = [];
  for (const s of o.list) {
    try {
      const { page, errors } = await open({ ...s, scale: o.scale });
      if (steps) { await steps(page); await page.waitForTimeout(400); }
      const png = await page.screenshot(o.single ? { path: path.join(o.out, s.name + ".png") } : {});
      const wider = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      shots.push({ name: s.name, png });
      console.log(`ok   ${s.name}` + (wider > 1 ? `, page ${wider} px too wide` : "") + (errors.length ? `, page errors: ${[...new Set(errors)].slice(0, 3).join(" | ")}` : ""));
      await page.context().close();
    } catch (e) { process.exitCode = 1; console.log(`FAIL ${s.name}: ${e.message.split("\n").slice(0, 2).join(" ").slice(0, 300)}`); }
  }
  if (shots.length && !o.single) await sheet(shots, path.join(o.out, "sheet.png"));
  if (shots.length) console.log(o.single ? o.out : path.join(o.out, "sheet.png"));
  await browser?.close();
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href)
  await main(process.argv.slice(2)).catch((e) => { console.error(e.message); process.exitCode = 1; return browser?.close(); });
