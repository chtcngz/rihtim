// Windows: node scripts/perf/studio-ui.mjs from the repository root with Go on PATH.
// Not a load test: works Traefik Studio's management window as a person does, in the real desktop
// app (WebView2, Wails) on a real workspace. Close Rıhtım first. Removes what it makes.
import { execFileSync, spawn } from "node:child_process";
import { createServer } from "node:net";
import { mkdtempSync, readFileSync, writeFileSync, rmSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

const tmp = mkdtempSync(join(tmpdir(), "rihtim-studio-ui-"));
const exe = join(tmp, "studio-ui.exe"), cli = join(tmp, "rihtim.exe");
const project = "studio-ui-" + Date.now();
const go = (...args) => execFileSync("go", args, {windowsHide: true, timeout: 180000, stdio: "inherit"});
const freePort = () => new Promise(done => {
  const s = createServer().listen(0, "127.0.0.1", () => { const {port} = s.address(); s.close(() => done(port)); });
});
let app;

// Runs in the window.
const driver = async () => {
  const bench = window.go.main.StudioBench;
  let step = "start", confirms = 0;
  const failures = [];
  window.addEventListener("error", e => failures.push(String(e.message)));
  window.addEventListener("unhandledrejection", e => failures.push(String(e.reason)));
  // Says yes to the app's own questions.
  setInterval(() => {
    const yes = document.querySelector("#studio-tools [data-cf=yes]");
    if (yes) { confirms++; yes.click(); }
  }, 100);
  const wait = async (what, fn, seconds = 30) => {
    for (let i = 0; i < seconds * 5; i++) {
      if (await fn()) return;
      await new Promise(done => setTimeout(done, 200));
    }
    throw Error("timeout: " + what + " · " + document.querySelector("#studio-tools .studio-message")?.textContent);
  };
  const check = (ok, what) => { if (!ok) throw Error(what); };
  const $t = s => document.querySelector("#studio-tools " + s);
  const field = (rule, name) => $t(`[data-rule="${rule}"] [name=${name}]`);
  const set = (rule, values) => {
    for (const [name, value] of Object.entries(values)) {
      const input = field(rule, name);
      if (typeof value === "boolean") input.checked = value;
      else input.value = value;
      for (const type of ["input", "change"]) input.dispatchEvent(new Event(type, {bubbles: true}));
    }
  };
  // Opens the tab until it shows it, each time once it has loaded: opening it again drops the answer on its way.
  const shows = async (tab, there, raw) => {
    const start = Date.now();
    while (Date.now() - start < 60000) {
      $t(`[data-tab=${tab}]`).click();
      await wait(tab + " to load", () => $t("section").textContent !== __("Loading…"), 60);
      if (there()) return;
      await new Promise(done => setTimeout(done, 1000));
    }
    throw Error(tab + " without it; the backend says " + JSON.stringify(await raw()).slice(0, 400));
  };
  const message = () => $t(".studio-message");
  const apply = async (expected = __("Applied and verified")) => {
    message().textContent = "";
    $t("[data-apply]").click();
    await wait("apply", () => message().textContent && message().textContent !== __("Applying…") && !$t("section").inert, 90);
    check(message().textContent.includes(expected), "expected " + expected + ", got " + message().textContent);
  };
  try {
    await wait("workspace", () => state.workspace?.project === benchProject, 90);
    const scope = {Root: state.workspace.root, Project: benchProject, Context: (await api().ActiveDockerContext()).id};
    const answers = (path, status, text = "") => wait(path + " " + status, async () => {
      const r = await api().StudioSend(scope, {Method: "GET", Path: path});
      return r.Status === status && r.Body.includes(text);
    });
    state.view = "service"; state.selected = state.services.find(s => s.gateway).name; render();
    await wait("open button", () => document.querySelector("[data-studio-open]"));
    document.querySelector("[data-studio-open]").click();
    const panel = document.querySelector("#traffic-studio");
    await wait("first read", () => panel.querySelector("[data-status]").textContent.includes("·"));
    panel.querySelector("[data-tools]").click();
    await wait("routes", () => $t("[data-add]"));

    step = "a route with an invalid name is refused and stays in the form";
    $t("[data-access]").checked = true;
    $t("[data-add]").click();
    set(0, {Name: "Not Valid", Path: "/ui"});
    await apply("Not Valid");
    check(message().classList.contains("bad-text") && field(0, "Path").value === "/ui", "the draft is lost");
    check(!confirms, "asked to apply an invalid route");

    step = "apply a plain route";
    set(0, {Name: "ui"});
    await apply();
    await answers("/ui/a", 200, "api");

    step = "add a mock";
    $t("[data-add]").click();
    set(1, {Name: "fake", Path: "/fake", Mode: "chaos"});
    check(field(1, "Status").value === "503", "a chaos route's error is " + field(1, "Status").value);
    set(1, {Mode: "mock", Status: 201, Seconds: 600, Body: '{"fake":true}'});
    check(field(1, "Target").closest("label").hidden && !field(1, "Body").closest("label").hidden, "fields of the mode");
    await apply();
    await answers("/fake/a", 201, "fake");

    step = "a timed route says when it ends, and starts again without a change";
    const revision = (await api().StudioManagement(scope)).Store.Revision;
    check($t('[data-rule="1"] .tag.warnt'), "no end shown");
    check(!$t('[data-rule="0"] .tag.warnt'), "an end for a route without one");
    check(!$t("[data-apply]").disabled, "the timers cannot be restarted");
    await apply();
    check((await api().StudioManagement(scope)).Store.Revision > revision, "not applied again");

    step = "the switch in a route's title turns it off, without opening it";
    const open = $t('[data-rule="1"]').open;
    field(1, "Disabled").click();
    check($t('[data-rule="1"]').open === open, "the switch opened or closed the route");
    await apply();
    await answers("/fake/off", 404);
    field(1, "Disabled").click();
    await apply();
    await answers("/fake/on", 201, "fake");

    step = "the end shown is the end of the mock";
    set(1, {Seconds: 20});
    await apply();
    const tag = () => $t('[data-rule="1"] [data-title]').textContent;
    const ends = (await api().StudioManagement(scope)).Store.Revision + 20000;
    const status = async () => (await api().StudioSend(scope, {Method: "GET", Path: "/fake/end"})).Status;
    if (Date.now() < ends - 3000) check(await status() === 201 && !tag().includes(__("time is over")), "over too early");
    await wait("the end", () => tag().includes(__("time is over")), 40);
    check(Math.abs(Date.now() - ends) < 3000, "the end is shown " + (Date.now() - ends) + " ms off");
    check(await status() !== 201, "the mock answers after its end");
    // The switch takes the route away; nothing else serves this path.
    await answers("/fake/end", 404);
    set(1, {Seconds: 600});
    await apply();
    await answers("/fake/again", 201, "fake");

    step = "a broken change is taken back";
    set(0, {Chain: "missing@file"});
    await apply("missing@file");
    check(message().classList.contains("bad-text") && field(0, "Chain").value === "missing@file", "the draft is lost");
    await answers("/ui/b", 200, "api");
    await answers("/fake/b", 201, "fake");

    step = "go back in history";
    $t("[data-tab=history]").click();
    await wait("history", () => $t("[data-restore]"));
    $t('[data-restore="5"]').click();
    await wait("draft", () => $t("[data-add]"));
    check(!field(1, "Name") && field(0, "Name").value === "ui", "not the revision before");
    await apply();
    await answers("/fake/c", 404);

    step = "inspect and trace";
    $t("[data-trace]").checked = true;
    set(0, {Mode: "inspect", Seconds: 600});
    await apply();
    await answers("/ui/inspected", 200, "api");
    await shows("captures", () => $t("section").textContent.includes("/ui/inspected"), () => api().StudioCaptures(scope, false));
    $t("[data-edit]").click();
    await wait("request from a capture", () => $t("[data-send]"));
    $t("[data-send]").click();
    await wait("answer", () => $t("[data-output]").textContent.includes("HTTP 200"));
    await shows("traces", () => $t(".studio-span"), () => api().StudioSpans(scope, ""));
    $t("[data-tab=health]").click();
    await wait("diagnostics", () => $t("section").textContent.includes("studio-ui@file"));

    step = "remove everything";
    $t("[data-tab=routes]").click();
    await wait("routes", () => $t("[data-remove]"));
    $t("[data-remove]").click();
    $t("[data-trace]").checked = false;
    await apply();
    await answers("/ui/gone", 404);

    step = "the traffic is in the list";
    $t("[data-close]").click();
    await wait("list", () => panel.querySelector(".studio-list").textContent.includes("/ui/gone"));
    panel.querySelector("[data-close]").click();
    await wait("the windows to close", () => !document.querySelector("#studio-tools, #traffic-studio"), 5);
    check(!failures.length, "script errors: " + failures.join("; "));
    await bench.Report("done " + confirms);
  } catch (e) { await bench.Report("error at '" + step + "': " + e + (failures.length ? " · " + failures.join("; ") : "")); }
};

try {
  const source = join(process.cwd(), "cmd/rihtim-desktop/main.go");
  const js = "const benchProject=" + JSON.stringify(project) + ";(" + driver.toString() + ")()";
  const main = readFileSync(source, "utf8")
    .replace("import (", 'import (\n "context"\n "os"\n "github.com/wailsapp/wails/v2/pkg/runtime"\n')
    .replace("[]any{app}", "[]any{app, &StudioBench{}}")
    .replace("rihtim-desktop-7a3d91c2", project)
    .replace("OnStartup:", "OnDomReady: func(ctx context.Context){runtime.WindowExecJS(ctx," + JSON.stringify(js) + ")},\n OnStartup:");
  writeFileSync(join(tmp, "main.go"), main + '\ntype StudioBench struct{}\n' +
    'func (*StudioBench) Report(s string) error { return os.WriteFile("report",[]byte(s),0600) }\n');
  writeFileSync(join(tmp, "overlay.json"), JSON.stringify({Replace: {[source]: join(tmp, "main.go")}}));
  go("build", "-overlay", join(tmp, "overlay.json"), "-tags", "desktop,production", "-ldflags", "-H windowsgui", "-o", exe, "./cmd/rihtim-desktop");
  go("build", "-o", cli, "./cmd/rihtim");
  writeFileSync(join(tmp, "rihtim.yaml"), `project: ${project}
gateway: {port: ${await freePort()}, dashboard_port: ${await freePort()}}
services:
  api:
    image: node:22-bookworm-slim
    port: 3000
    compose:
      command: ["node","-e","require('http').createServer((q,s)=>{s.setHeader('content-type','application/json');s.end(JSON.stringify('api '+q.url))}).listen(3000)"]
`);
  const env = {...process.env, RIHTIM_HOME: tmp, APPDATA: join(tmp, "profile")};
  execFileSync(cli, ["-C", tmp, "up"], {env, windowsHide: true, timeout: 120000, stdio: "pipe"});
  app = spawn(exe, [], {cwd: tmp, windowsHide: true, env, stdio: ["ignore", "ignore", "inherit"]});
  const report = join(tmp, "report");
  for (let i = 0; !existsSync(report); i++) {
    if (app.exitCode != null) throw Error("the app exited: " + app.exitCode);
    if (i > 600) throw Error("no report from the window");
    await sleep(500);
  }
  await sleep(200);
  const text = readFileSync(report, "utf8");
  if (!text.startsWith("done")) throw Error(text);
  console.log("Studio's window verified: refused and broken changes, apply, mock, history, inspect, trace, removal, traffic list.");
} finally {
  if (app?.pid && app.exitCode === null) { app.kill(); await sleep(1500); }
  try { execFileSync("docker", ["compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1"], {windowsHide: true, stdio: "pipe"}); }
  catch (e) { console.error(String(e.stderr || e)); process.exitCode = 1; }
  rmSync(tmp, {recursive: true, force: true, maxRetries: 8, retryDelay: 300});
}
