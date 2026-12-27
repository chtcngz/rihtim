// What the Frontend tab's script costs the page it is put in (internal/pageprobe/probe.js): requests one
// after another, and a calculation, without it, with it, and with that of another commit.
//
//	node scripts/perf/pageprobe/page.mjs [origin/main]
//
// Needs Playwright and its Chromium (scripts/ui-test has it: npm ci there, and NODE_PATH to its node_modules).
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)("playwright");
const file = "internal/pageprobe/probe.js", other = process.argv[2];
const scripts = { without: "", with: readFileSync(new URL("../../../" + file, import.meta.url), "utf8") };
if (other) scripts[other] = execFileSync("git", ["show", `${other}:${file}`], { encoding: "utf8" });

const server = createServer((req, res) => {
  const which = decodeURIComponent(req.url.slice(1));
  if (which in scripts) {
    res.writeHead(200, { "Content-Type": "text/html", "Document-Policy": which === "with" ? "js-profiling" : "" });
    res.end(`<!doctype html><script data-to="/told">${scripts[which]}</script><p>page</p>`);
  } else {
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end("{}");
  }
}).listen(0, "127.0.0.1");
await new Promise((r) => server.once("listening", r));

const browser = await chromium.launch(), all = {};
const middle = (l) => l.sort((a, b) => a - b)[l.length >> 1];
for (let round = 0; round < 7; round++) {
  for (const which of Object.keys(scripts)) {
    const page = await browser.newPage();
    await page.goto(`http://127.0.0.1:${server.address().port}/${encodeURIComponent(which)}`);
    const got = await page.evaluate(async () => {
      let start = performance.now();
      for (let i = 0; i < 1000; i++) await fetch("/api/order/" + i);
      const request = (performance.now() - start) / 1000;
      await new Promise((r) => setTimeout(r, 300));
      const words = Array.from({ length: 300000 }, (_, i) => "w" + ((i * 7919) % 100003));
      start = performance.now();
      const seen = new Map();
      for (let n = 0; n < 6; n++) for (const w of words) seen.set(w + n, (seen.get(w + n) || 0) + 1);
      return { request, work: performance.now() - start };
    });
    (all[which] ||= []).push(got);
    await page.close();
  }
}
for (const [which, l] of Object.entries(all)) console.log(`${which.padEnd(12)} a request ${middle(l.map((x) => x.request)).toFixed(3)} ms, a calculation ${middle(l.map((x) => x.work)).toFixed(0)} ms`);
await browser.close();
server.close();
