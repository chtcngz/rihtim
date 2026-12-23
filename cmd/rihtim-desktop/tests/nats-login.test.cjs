// Run with node --test cmd/rihtim-desktop/tests/nats-login.test.cjs
// NATS Studio signs in with the login the backend finds in the workspace, and asks only where none works.
// Needs a Chromium browser (NATS_BROWSER), like nats-ui.test.cjs.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const { spawnSync } = require("node:child_process");

const browser = process.env.NATS_BROWSER || [
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "/usr/bin/microsoft-edge", "/usr/bin/google-chrome", "/usr/bin/chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
].find(fs.existsSync) || "";
const load = name => fs.readFileSync(path.join(__dirname, "../frontend", name), "utf8");

test("NATS Studio uses the login found in the workspace", {skip: !fs.existsSync(browser)}, t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "rihtim-nats-login-"));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true, maxRetries: 20, retryDelay: 100}));
  const fixture = path.join(dir, "page.html");
  fs.writeFileSync(fixture, `<!DOCTYPE html><meta charset="utf-8"><style>${load("style.css")}</style><main id="main"></main><script>
    const state = {view:"nats"}, $ = q => document.querySelector(q), __ = x => x, esc = x => String(x).replaceAll("<","&lt;"), loadingNote = () => "Loading";
    const calls = [];
    let list = [{name:"other",port:4300,id:"n0"},{name:"shop / nats",port:4222,id:"n1",workspace:true}], answer = "auth", late = null;
    const bridge = {
      NATSCandidates: () => late ? new Promise(r => late = () => r(list)) : Promise.resolve(list),
      NATSOpen: async p => { calls.push(["typed", p]); throw Error("auth"); },
      NATSOpenFound: async (id, p) => { calls.push(["found", id, p]); if (answer) throw Error(answer); return {id:"1", address:"127.0.0.1:4222", account:"A"}; },
      NATSRun: async () => ({text:"{}"}), NATSClose: async () => {},
    };
    const api = () => bridge;
    ${load("nats.js")}
    ${load("nats-workspace.js")}
    </script><script>
    async function check() {
      const wait = () => new Promise(r => setTimeout(r, 10));
      const expect = (ok, label) => { if (!ok) throw Error(label + " " + JSON.stringify(calls.at(-1) || "")); };
      const open = async () => { renderNATS($("#main"), true); await wait(); return $(".ns-connect"); };
      const input = (f, name, value) => { f.elements[name].value = value; f.elements[name].dispatchEvent(new Event("input", {bubbles: true})); };

      // The workspace's own server is chosen, without taking the focus. Go finds the login.
      let f = await open();
      expect(f.elements.port.value === "4222" && f.elements.login.value === "found" && !f.contains(document.activeElement), "workspace server chosen");
      expect($('[data-ns-end="d1"]').classList.contains("on") && !f.elements.user.offsetParent, "shown as chosen");
      f.requestSubmit(); await wait();
      expect(calls.at(-1)[0] === "found" && calls.at(-1)[1] === "n1" && !calls.at(-1)[2].user && !calls.at(-1)[2].write, "found login used");
      expect(f.elements.login.value === "user" && f.elements.user === document.activeElement && /Enter it here/.test($(".ns-content").textContent), "asked where none works");
      f.elements.user.value = "u"; f.elements.password.value = "p"; f.requestSubmit(); await wait();
      expect(calls.at(-1)[0] === "typed" && calls.at(-1)[1].user === "u", "typed login used");

      // Another problem is told as it is.
      answer = "connection";
      f = await open(); f.requestSubmit(); await wait();
      expect(f.elements.login.value === "found" && !/Enter it here/.test($(".ns-content").textContent), "another problem");

      // Another address, or port, has no login found.
      for (const [name, value] of [["host", "127.0.0.2"], ["port", "4300"]]) {
        f = await open(); input(f, name, value);
        expect(f.elements.login.value === "" && f.elements.login.querySelector('[value="found"]').disabled, "found login for another " + name);
      }

      // Nothing the developer began is changed by an answer that comes late.
      late = true;
      f = await open(); input(f, "domain", "hub"); late(); await wait();
      expect(f.elements.domain.value === "hub" && f.elements.login.value === "" && $('[data-ns-end="d1"]'), "typed form changed");
      late = null;

      // Two in the workspace, or none: the developer chooses.
      list = list.map(c => ({...c, workspace: true}));
      f = await open();
      expect(f.elements.login.value === "" && !$(".ns-end .on"), "guessed between two");

      list = [list[1]]; answer = "";
      f = await open(); f.requestSubmit(); await wait();
      expect($(".ns-top"), "connected");
      document.body.textContent = "LOGIN_OK";
    }
    check().catch(e => document.body.textContent = "LOGIN_ERROR " + e.stack);
    </script>`);
  const res = spawnSync(browser, ["--headless", "--no-first-run", "--disable-background-networking", "--disable-extensions", "--user-data-dir=" + path.join(dir, "profile"), "--virtual-time-budget=8000", "--dump-dom", pathToFileURL(fixture).href],
    {windowsHide: true, encoding: "utf8", timeout: 30000, maxBuffer: 4 << 20});
  assert.equal(res.status, 0, res.error?.message || res.stderr.slice(-500));
  assert.ok(res.stdout.includes("<body>LOGIN_OK</body>"), res.stdout.slice(-900));
});
