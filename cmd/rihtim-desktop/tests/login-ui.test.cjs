// Run with node --test cmd/rihtim-desktop/tests/login-ui.test.cjs
// The built-in browsers in a real page: a login found by the backend is used without a question, and
// asked for only where none works; the Extensions cards; a new root certificate; an image opened to
// look into it.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const { pathToFileURL } = require("node:url");
const { spawnSync } = require("node:child_process");

const browser = process.env.NATS_BROWSER || [
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "/usr/bin/microsoft-edge", "/usr/bin/google-chrome", "/usr/bin/chromium",
].find(fs.existsSync) || "";
const load = name => fs.readFileSync(path.join(__dirname, "../frontend", name), "utf8");

test("Redis has no place of its own in the sidebar", () => {
  assert.doesNotMatch(load("index.html"), /data-redis-connect/);
});

test("logins, cards, root certificate and debug run in the browser", {skip: !fs.existsSync(browser)}, t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "rihtim-login-"));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true, maxRetries: 5}));
  const fixture = path.join(dir, "page.html");
  const scripts = ["i18n.js", "redis.js", "redis-tools.js", "nats.js", "nats-workspace.js", "plugins.js", "tools.js", "dkmake.js"];
  fs.writeFileSync(fixture, `<!DOCTYPE html><meta charset="utf-8"><style>${load("style.css")}${load("redis.css")}</style><main id="main"></main><script>
    window.runtime = {EventsOn: (name, f) => { (window.heard ||= {})[name] = f; }};
    const state = {view:"extensions", workspace:{root:"/w"}, tasks:[]}, $ = q => document.querySelector(q);
    const esc = x => String(x ?? "").replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/"/g,"&quot;"), loadingNote = () => "Loading";
    const IC = new Proxy({}, {get: () => ""}), T = {sessions: []}, dk = {}, calls = [], toasts = [];
    const on = () => {}, toast = (a, b) => toasts.push(a + " " + b), askConfirm = async () => true, openTrafficStudio = () => {};
    const dkPoll = () => {}, dkLoadObjects = () => {}, openTerminal = async (...a) => calls.push(["terminal", ...a]);
    const redisPage = {kind:"", ttl:"", size:0, next:"0", items:[]};
    const bridge = {
      Extensions: async () => [],
      ServiceCandidates: async kind => kind === "redis" ? [{id:"r1",name:"shop-redis",engine:"local",workspace:true},{id:"r2",name:"<b>x",engine:"local"}] : [],
      OpenRedisContainer: async (...a) => { calls.push(["open", ...a]); if (a[1] === "r2") throw "Redis asks for a login."; return {token:"t",engine:"Local",container:"r1",project:"p",service:"s"}; },
      OpenRedisLogin: async (...a) => { calls.push(["login", ...a]); if (a[5] !== "good") throw "Redis asks for a login."; return {token:"t",engine:"Local",container:"r2",project:"p",service:"s"}; },
      RedisRead: async () => redisPage, CloseRedisView: async () => {},
      NATSCandidates: async () => [{name:"other",port:4300,id:"n0"},{name:"shop / nats",port:4222,id:"n1",workspace:true}],
      NATSOpen: async p => { calls.push(["nats", p]); throw Error("auth"); },
      NATSOpenFound: async (id, p) => { calls.push(["found", id, p]); throw Error("auth"); },
      NATSClose: async () => {},
      IssueRootCertificate: async r => { calls.push(["root", r]); return {cert:"-----BEGIN CERTIFICATE-----R", key:"-----BEGIN RSA PRIVATE KEY-----K"}; },
      RootSubject: async () => ({cn:"Dev", isCA:true, notAfter:"2036-01-01T00:00:00Z"}),
      ChooseCertFolder: async () => "/certs", CertFilesExist: async () => [], SaveCertificate: async (d, n, c, k) => { calls.push(["save", d, n, c, k]); return {cert:d+"/"+n+".crt", key:d+"/"+n+".key"}; },
      DockerRun: async s => { calls.push(["run", s]); return s.image === "far:1" ? {task:"t9"} : {id:"c9"}; },
      DockerImageDefaults: async () => ({entrypoint:["/app"], command:["serve\\u001b[2J"]}),
    };
    const api = () => bridge;
    </script>${scripts.map(s => `<script>${load(s)}</script>`).join("")}<script>
    async function check() {
      const wait = () => new Promise(r => setTimeout(r, 20));
      const expect = (ok, label) => { if (!ok) throw Error(label + " " + JSON.stringify(calls.at(-1) || "")); };
      window.dispatchEvent(new Event("DOMContentLoaded"));

      // Extensions: a card for Redis like the others, its containers one click away.
      await renderExtensions($("#main")); await wait();
      const card = $('[data-ext-service="redis"]');
      expect(card && card.querySelectorAll("[data-redis-view]").length === 2 && !card.querySelector("b"), "redis card");
      expect(/No running container/.test($('[data-ext-service="kafka"]').textContent) && $('[data-ext-service="kafka"] [data-xp-external]'), "kafka card");
      card.querySelector("[data-redis-view]").click(); await wait();
      expect(calls.at(-1).join() === "open,local,r1" && !$(".rv-login") && !$(".rv form button").disabled, "opened without a question");
      closeRedisView();

      // Only where none works is a login asked for, and a wrong one asked for again.
      card.querySelectorAll("[data-redis-view]")[1].click(); await wait();
      const f = $(".rv-login");
      expect(f && f.offsetHeight > 0, "login asked");
      f.elements.password.value = "bad"; f.requestSubmit(); await wait();
      expect($(".rv-login output").textContent === "The Redis refused this login.", "refused");
      f.elements.username.value = "app"; f.elements.password.value = "good"; f.requestSubmit(); await wait();
      expect(calls.at(-1).join() === "login,,r2,,local,app,good" && !$(".rv-login") && !$(".rv form button").disabled, "signed in");
      closeRedisView();

      // NATS: the workspace's server is chosen, its login is Go's to find, then the user's to type.
      state.view = "nats";
      renderNATS($("#main")); await wait();
      const n = $(".ns-connect");
      expect(n.elements.port.value === "4222" && n.elements.login.value === "found", "workspace server chosen");
      n.requestSubmit(); await wait();
      expect(calls.at(-1)[0] === "found" && calls.at(-1)[1] === "n1" && !calls.at(-1)[2].user, "found login used");
      expect(n.elements.login.value === "user" && n.elements.user.offsetParent && /Enter it here/.test($(".ns-content").textContent), "typed after");
      n.elements.user.value = "u"; n.elements.password.value = "p"; n.requestSubmit(); await wait();
      expect(calls.at(-1)[0] === "nats" && calls.at(-1)[1].user === "u", "typed login used");
      $('[data-ns-end="d1"]').click();
      n.elements.host.value = "127.0.0.2"; n.elements.host.dispatchEvent(new Event("input"));
      expect(n.elements.login.value === "" && n.elements.login.querySelector('[value="found"]').disabled, "another address has no found login");

      // A root of one's own is used at once, and said to be unsaved until it is saved.
      state.view = "tools";
      renderTools($("#main"));
      $('[data-tl="new-root"]').click();
      const m = $("#mk-modal form");
      m.requestSubmit(); await wait();
      expect(!$("#mk-error").classList.contains("hidden"), "root without a name");
      m.elements.cn.value = "Dev Root"; m.requestSubmit(); await wait();
      expect(calls.at(-1)[0] === "root" && calls.at(-1)[1].keyBits === 4096 && calls.at(-1)[1].days === 3650 && !$("#mk-modal"), "root made");
      expect($('[data-tl-ca="cert"]').value.endsWith("R") && $('[data-tl-ca="key"]').value.endsWith("K") && $('[data-tl="save-root"]'), "root used");
      $('[data-tl="save-root"]').click(); await wait();
      expect(calls.at(-1).slice(1,3).join() === "/certs,Dev_Root" && !$('[data-tl="save-root"]') && /Dev_Root\\.crt/.test($("#main").textContent), "root saved");

      // An image to look into: at once where it is here, after its pull where it is not.
      const click = async image => { const b = document.createElement("button"); b.dataset.mkDebug = image; document.body.append(b); b.click(); await wait(); };
      await click("reg.example:5000/team/app:1");
      const run = calls.find(c => c[0] === "run")[1], term = calls.at(-1);
      expect(run.debug === true && /^debug-app-[0-9a-f]+$/.test(run.name), "waits");
      expect(term[0] === "terminal" && term[1] === "c9" && term[3].includes("/app serve [2J") , "terminal says the program");
      const before = calls.length;
      await click("far:1");
      expect(calls.length === before + 1, "waits for its pull");
      heard["task:done"]({id:"t9", title:"Run far:1"}); await wait();
      expect(calls.at(-1)[0] === "terminal" && /^debug-far-/.test(calls.at(-1)[1]), "terminal after the pull");
      document.body.textContent = "LOGIN_OK";
    }
    check().catch(e => document.body.textContent = "LOGIN_ERROR " + e.stack);
    </script>`);
  const res = spawnSync(browser, ["--headless","--no-first-run","--disable-background-networking","--disable-extensions","--user-data-dir="+path.join(dir,"profile"),"--virtual-time-budget=8000","--dump-dom",pathToFileURL(fixture).href],
    {windowsHide: true, encoding: "utf8", timeout: 30000, maxBuffer: 4 << 20});
  assert.equal(res.status, 0, res.error?.message || res.stderr.slice(-500));
  assert.ok(res.stdout.includes("<body>LOGIN_OK</body>"), res.stdout.slice(-900));
});
