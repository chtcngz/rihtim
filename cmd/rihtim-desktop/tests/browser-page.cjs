// Runs a page of a test's own in a real Chromium browser (NATS_BROWSER, else an installed one).
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const http = require("node:http");
const { spawn } = require("node:child_process");

// Chrome before Edge on Linux: on GitHub's runners Edge took from 10 seconds to over a minute to open
// a page, and its network service was restarted meanwhile.
const browser = process.env.NATS_BROWSER || [
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/microsoft-edge", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
].find(fs.existsSync) || "";

// runPage opens the page and returns what it posts to "/", or what went wrong.
async function runPage(t, page) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "rihtim-page-"));
  // The browser's helper processes write to the profile for a moment after it ended.
  t.after(async () => {
    for (let i = 0; i < 50; i++) {
      try { return fs.rmSync(dir, {recursive: true, force: true}); } catch { await new Promise(done => setTimeout(done, 100)); }
    }
  });
  // The page sends its result here and the browser is ended then. Chrome's --dump-dom with a virtual
  // clock hung now and then on GitHub's runners.
  let answer;
  const result = new Promise(resolve => answer = resolve);
  const server = http.createServer((req, res) => {
    if (req.method !== "POST") return res.setHeader("Content-Type", "text/html").end(req.url === "/" ? page : "");
    let body = "";
    req.on("data", x => body += x).on("end", () => { res.end(); answer(body); });
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  // Ubuntu 24.04 (GitHub's runners) and root have no Chrome sandbox. The page is this test's own.
  const sandbox = process.platform === "linux" ? ["--no-sandbox"] : [];
  const child = spawn(browser, [...sandbox, "--headless", "--no-first-run", "--disable-background-networking", "--disable-component-update", "--disable-extensions",
    "--user-data-dir=" + path.join(dir, "profile"), `http://127.0.0.1:${server.address().port}/`], {windowsHide: true, stdio: ["ignore", "ignore", "pipe"]});
  let log = "";
  child.stderr.on("data", x => log += x);
  const gone = new Promise(resolve => child.on("exit", resolve).on("error", e => { log += e; resolve(); }));
  const limit = setTimeout(() => answer("no answer from the page " + log.slice(-1500)), 60000);
  gone.then(() => answer("the browser ended " + log.slice(-1500)));
  try {
    return await result;
  } finally {
    clearTimeout(limit);
    child.kill();
    await gone;
    server.closeAllConnections();
    server.close();
  }
}

module.exports = { hasBrowser: fs.existsSync(browser), runPage };
