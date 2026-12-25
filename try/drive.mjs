// Temporary: works the real desktop window as a person does. node try/drive.mjs <out-dir> [scenario,…]
// The app is built with one extra binding (Bench) through which this script runs code in the page.
import { execFileSync, execSync, spawn, spawnSync } from "node:child_process";
import { createServer } from "node:http";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync, existsSync, rmSync, readdirSync } from "node:fs";
import { tmpdir, platform } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

const [outArg = "try-out", which = "cancel,port,studio,kafka,cert,imgterm,nats,screens"] = process.argv.slice(2);
const out = resolve(outArg), os = platform(), win = os === "win32", mac = os === "darwin";
mkdirSync(out, { recursive: true });
const base = mkdtempSync(join(tmpdir(), "rihtim-try-"));
const ext = win ? ".exe" : "";
const bundle = process.env.DRIVE_APP ? join(base, "Try.app", "Contents") : "";
const exe = bundle ? join(bundle, "MacOS", "rihtim-desktop") : join(base, "app" + ext);
const results = [];
const log = (...a) => { const l = a.join(" "); console.log(l); results.push(l); writeFileSync(join(out, "results.txt"), results.join("\n")); };
const docker = (...a) => spawnSync("docker", a, { encoding: "utf8", windowsHide: true });

function build() {
  const source = resolve("cmd/rihtim-desktop/main.go");
  const main = readFileSync(source, "utf8").replace(/\r\n/g, "\n")
    .replace("import (", 'import (\n "context"\n "os"\n "path/filepath"\n "sync/atomic"\n "time"\n "github.com/wailsapp/wails/v2/pkg/runtime"\n')
    .replace("[]any{app}", "[]any{app, &Bench{}}")
    .replace("rihtim-desktop-7a3d91c2", "rihtim-try-" + process.pid)
    .replace("OnStartup:", `OnDomReady: func(ctx context.Context){benchCtx=ctx;runtime.WindowExecJS(ctx, ${JSON.stringify(`(async()=>{
      window.__errors=[];window.__msgs=[];
      addEventListener("error",e=>__errors.push(String(e.message)));
      addEventListener("unhandledrejection",e=>__errors.push("rejection: "+String(e.reason)));
      addEventListener("message",e=>{try{__msgs.push(JSON.stringify(e.data).slice(0,300))}catch{}});
      const b=window.go.main.Bench;
      const me=await b.Page();for(;;){const [id,code]=await b.Next(me);if(!id)continue;let r;
        try{r=JSON.stringify({ok:await (0,eval)("(async()=>{"+code+"})()")})}catch(e){r=JSON.stringify({err:String(e&&e.stack||e)})}
        await b.Report(id,r)}
    })()`)})},\n OnStartup:`) + `
var benchCtx context.Context
type Bench struct{}
func (*Bench) Dialog(kind, pattern string) (string, error) { var f []runtime.FileFilter; if pattern != "" { f = []runtime.FileFilter{{DisplayName: "x", Pattern: pattern}} }
  s, o := runtime.SaveDialogOptions{DefaultFilename: "dene.tar.gz", Filters: f}, runtime.OpenDialogOptions{Filters: f}
  switch kind { case "raw save": return runtime.SaveFileDialog(benchCtx, s); case "raw open": return runtime.OpenFileDialog(benchCtx, o); case "app save": return saveFileDialog(benchCtx, s) }
  return openFileDialog(benchCtx, o) }
func (*Bench) Vitals() map[string]int64 { var m goruntime.MemStats; goruntime.ReadMemStats(&m); return map[string]int64{"goroutines": int64(goruntime.NumGoroutine()), "heapMB": int64(m.HeapAlloc >> 20), "sysMB": int64(m.Sys >> 20)} }
var benchPage atomic.Int64
func (*Bench) Page() int64 { return benchPage.Add(1) }
func (*Bench) Next(page int64) []string { dir := os.Getenv("BENCH_DIR")
  for i := 0; i < 100 && page == benchPage.Load(); i++ { files, _ := filepath.Glob(filepath.Join(dir, "*.js"))
    if len(files) > 0 { b, err := os.ReadFile(files[0]); if err == nil && os.Remove(files[0]) == nil { return []string{filepath.Base(files[0]), string(b)} } }
    time.Sleep(50 * time.Millisecond) }
  return []string{"", ""} }
func (*Bench) Report(id, s string) error { p := filepath.Join(os.Getenv("BENCH_DIR"), id+".json"); if err := os.WriteFile(p+".tmp", []byte(s), 0600); err != nil { return err }; return os.Rename(p+".tmp", p) }
`;
  writeFileSync(join(base, "main.go"), main);
  const stall = resolve("internal/stack/stall.go"), text = readFileSync(stall, "utf8"), short = text.replace("quiet: 5 * time.Minute", "quiet: 45 * time.Second");
  if (short === text) throw Error("the limit was not shortened");
  writeFileSync(join(base, "stall.go"), short);
  writeFileSync(join(base, "overlay.json"), JSON.stringify({ Replace: { [source]: join(base, "main.go"), [stall]: join(base, "stall.go") } }));
  const tags = "desktop,production" + (os === "linux" ? ",webkit2_41" : "");
  execFileSync("go", ["build", "-overlay", join(base, "overlay.json"), "-tags", tags, ...(win ? ["-ldflags", "-H windowsgui"] : []), "-o", exe, "./cmd/rihtim-desktop"],
    { stdio: "inherit", env: { ...process.env, ...(mac ? { CGO_LDFLAGS: "-framework UniformTypeIdentifiers" } : {}) } });
  execFileSync("go", ["build", "-o", cliExe, "./cmd/rihtim"], { stdio: "inherit" });
  if (bundle) { writeFileSync(join(bundle, "Info.plist"), readFileSync("cmd/rihtim-desktop/icons/Info.plist", "utf8").replace(/VERSION/g, "0.0.1")); execFileSync("codesign", ["--force", "--sign", "-", join(base, "Try.app")]); }
}

let app, bench, seq = 0;
async function ev(code, timeout = 60) {
  const id = String(++seq).padStart(5, "0") + ".js";
  writeFileSync(join(bench, id + ".new"), code);
  const { renameSync } = await import("node:fs"); renameSync(join(bench, id + ".new"), join(bench, id));
  const answer = join(bench, id + ".json");
  for (let i = 0; !existsSync(answer); i++) {
    if (app.exitCode !== null) throw Error("the app exited: " + app.exitCode);
    if (i > timeout * 20) throw Error("no answer from the window to: " + code.slice(0, 80));
    await sleep(50);
  }
  const r = JSON.parse(readFileSync(answer, "utf8"));
  if (r.err) throw Error(r.err);
  return r.ok;
}
async function until(what, fn, seconds = 60) {
  let last;
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(300)) { try { last = await fn(); if (last) return last; } catch (e) { last = e; if (app?.exitCode != null) break; } }
  throw Error("timeout: " + what + " · last " + (last?.message ?? JSON.stringify(last)));
}
function shot(name) {
  const f = join(out, name + ".png");
  try {
    if (win) execFileSync("powershell", ["-NoProfile", "-Command", `Add-Type -A System.Windows.Forms,System.Drawing;$b=[Windows.Forms.SystemInformation]::VirtualScreen;$m=New-Object Drawing.Bitmap $b.Width,$b.Height;[Drawing.Graphics]::FromImage($m).CopyFromScreen($b.Location,[Drawing.Point]::Empty,$b.Size);$m.Save('${f}')`]);
    else if (mac) execFileSync("screencapture", ["-x", f]);
    else execFileSync("import", ["-window", "root", f]);
  } catch (e) { log("   (no screenshot: " + String(e.message).split("\n")[0] + ")"); }
}
const cliExe = join(base, "rihtim" + ext);
let lastProfile = "";
async function open(root, keep = false, ready = "state.workspace && state.workspace.project") {
  bench = mkdtempSync(join(base, "bench-"));
  const profile = keep ? lastProfile : mkdtempSync(join(base, "profile-")); lastProfile = profile;
  // A profile of its own: the person's settings and list of workspaces are not touched.
  const env = { ...process.env, RIHTIM_HOME: root, BENCH_DIR: bench, RIHTIM_WORKSPACES: join(base, "ws") };
  // On GitHub's machine it is thrown away, and Docker Desktop's settings are looked for in APPDATA.
  if (mac && process.env.CI && !keep) rmSync(join(process.env.HOME, "Library/Application Support/rihtim"), { recursive: true, force: true });
  if (win && process.env.CI) keep || rmSync(join(process.env.APPDATA, "rihtim"), { recursive: true, force: true });
  else if (win) env.APPDATA = profile;
  else if (mac && process.env.DRIVE_HOME !== "real") { env.HOME = profile; env.DOCKER_CONFIG = join(process.env.HOME, ".docker"); mkdirSync(join(profile, "Library", "Application Support"), { recursive: true }); }
  else env.XDG_CONFIG_HOME = profile;
  app = spawn(exe, [], { cwd: root, env, stdio: ["ignore", "ignore", "inherit"] });
  await until("the workspace in the window", () => ev(`return typeof state!=="undefined" && (${ready})`), 90);
}
async function close() { if (app && app.exitCode === null) { app.kill(); await sleep(1500); } app = null; }
const click = (sel) => ev(`const e=document.querySelector(${JSON.stringify(sel)}); if(!e) throw Error("not on the screen: ${sel.replace(/["\\]/g, "'")}"); e.click(); return true`);
const tasks = () => ev(`return (await api().Tasks()).map(t=>({id:t.id,title:t.title,running:t.running,error:t.error}))`);
const get = async (url) => { try { const r = await fetch(url, { signal: AbortSignal.timeout(3000), headers: { connection: "close" } }); return r.status + " " + (await r.text()).slice(0, 80); } catch (e) { return "no: " + (e.cause?.code || e.name); } };
const idle = () => until("the task to end", async () => !(await tasks()).some((t) => t.running), 400);
const upAll = async () => { const n = (await tasks()).length; await ev(`const b=[...document.querySelectorAll('[data-action="up"]')].find(b=>!b.disabled&&b.offsetParent);if(b)b.click();else await api().Up();return 1`); await until("the start to begin", async () => (await tasks()).length > n, 60); await idle(); };
const listen = (port, text) => new Promise((ok, no) => { const s = createServer((q, r) => { r.setHeader("connection", "close"); r.end(text); }); s.on("error", no); s.listen(port, "0.0.0.0", () => ok({ stop: () => { s.closeAllConnections(); return new Promise((d) => s.close(d)); } })); });
// On Windows port 80 is held as IIS and others hold it: by HTTP.sys, the System process (PID 4).
async function hold80() {
  if (!win) return listen(80, "somebody else");
  const p = spawn("powershell", ["-NoProfile", "-Command", "$l=New-Object Net.HttpListener;$l.Prefixes.Add('http://+:80/');$l.Start();'held';Start-Sleep 900"], { stdio: ["ignore", "pipe", "inherit"] });
  await new Promise((ok, no) => { p.stdout.once("data", ok); p.once("exit", () => no(Error("HTTP.sys did not take port 80"))); });
  log("   netstat: " + execSync("netstat -ano -p TCP").toString().split("\n").find((l) => /:80\s/.test(l) && /LISTEN/.test(l))?.trim());
  return { stop: async () => { p.kill(); if (process.env.CI) { log("   held by IIS too: " + spawnSync("powershell", ["-NoProfile", "-Command", "Get-Service W3SVC,WAS | % { \"$($_.Name)=$($_.Status)\" }; Stop-Service W3SVC,WAS -Force"], { encoding: "utf8" }).stdout.trim().split(/\s+/).join(" ")); } await sleep(1500); } };
}
// The docker programs whose command line names this text.
function programs(text, max = 150) {
  const all = win
    ? execFileSync("powershell", ["-NoProfile", "-Command", "Get-CimInstance Win32_Process | ? {$_.Name -like 'docker*'} | % { \"$($_.ProcessId) $($_.ParentProcessId) $($_.Name) $($_.CommandLine)\" }"], { encoding: "utf8" })
    : execFileSync("ps", ["-axo", "pid,ppid,args"], { encoding: "utf8" });
  return all.split("\n").map((l) => l.trim()).filter((l) => l.includes(text) && /docker/.test(l) && !/powershell|dockerd|containerd|docker-proxy/.test(l)).map((l) => l.slice(0, max));
}

// Picks a folder in the system's own dialog, with the keyboard.
async function pickFolder(dir, name, file = "") {
  await sleep(2500); shot(name + "-dialog");
  if (file && (!mac || name.includes("open"))) dir = join(dir, file);
  if (win) {
    const keys = dir.replace(/[+^%~(){}[\]]/g, "{$&}");
    execFileSync("powershell", ["-NoProfile", "-Command", `$s=New-Object -ComObject WScript.Shell;$s.SendKeys('${keys}');Start-Sleep -m 700;$s.SendKeys('{ENTER}')${file ? "" : ";Start-Sleep -m 1200;$s.SendKeys('{ENTER}')" /* the first one opens the folder, the second picks it */}`]);
  } else if (mac) {
    if (file && !name.includes("open") && !name.includes("cert")) osa('tell application "System Events" to keystroke "a" using command down', "delay 0.3", `tell application "System Events" to keystroke "${file}"`, "delay 0.5");
    execFileSync("osascript", ["-e", `tell application "System Events" to keystroke "g" using {command down, shift down}`, "-e", "delay 1", "-e", `tell application "System Events" to keystroke "${dir}"`, "-e", "delay 1", "-e", `tell application "System Events" to key code 36`, "-e", "delay 1", "-e", `tell application "System Events" to key code 36`]);
  } else { execSync(`${file ? "xdotool key ctrl+a; " : ""}xdotool type '${dir[0]}'; sleep 0.6; xdotool type --delay 30 '${dir.slice(1)}'; sleep 1; xdotool key Return`); }
  await sleep(1500); shot(name + "-picked");
}
const api = `["node","-e","require('http').createServer((q,s)=>s.end('api')).listen(3000)"]`;
// A click of the mouse, in a frame this script cannot reach into.
function mouse(x, y) {
  if (win) execFileSync("powershell", ["-NoProfile", "-Command", `Add-Type -MemberDefinition '[DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);[DllImport("user32.dll")] public static extern void mouse_event(int f,int x,int y,int d,int e);' -Name M -Namespace W;[W.M]::SetCursorPos(${x},${y});Start-Sleep -m 200;[W.M]::mouse_event(2,0,0,0,0);[W.M]::mouse_event(4,0,0,0,0)`]);
  else if (mac) execFileSync("osascript", ["-e", `tell application "System Events" to set frontmost of (first process whose unix id is ${app.pid}) to true`]);
  if (mac) {
    const pos = execFileSync("osascript", ["-e", `tell application "System Events" to get position of window 1 of (first process whose unix id is ${app.pid})`], { encoding: "utf8" }).split(",").map(Number);
    x += pos[0]; y += pos[1]; log("   the window is at " + pos + ", the click at " + [x, y]);
    execFileSync("osascript", ["-l", "JavaScript", "-e", `ObjC.import("CoreGraphics");for(const t of [5,1,2]){$.CGEventPost(0,$.CGEventCreateMouseEvent(null,t,{x:${x},y:${y}},0));delay(0.2)}`]);
  }
  else if (!win) execSync(`xdotool mousemove ${x} ${y} click 1`);
}
const osa = (...l) => execFileSync("osascript", l.flatMap((x) => ["-e", x]), { encoding: "utf8" }).trim();
const roots = {};
function workspaces() {
  const id = Date.now().toString(36);
  roots.slow = { dir: join(base, "slow"), project: "try-slow-" + id }; roots.demo = { dir: join(base, "demo"), project: "try-demo-" + id };
  mkdirSync(roots.slow.dir); mkdirSync(roots.demo.dir);
  writeFileSync(join(roots.slow.dir, "Dockerfile"), "FROM node:22-bookworm-slim\nRUN echo building-" + id + " && sleep 200\n");
  writeFileSync(join(roots.slow.dir, "docker-compose.yml"), "services:\n  slow:\n    build: .\n");
  writeFileSync(join(roots.slow.dir, "rihtim.yaml"), `project: ${roots.slow.project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
  writeFileSync(join(roots.demo.dir, "docker-compose.yml"), `services:
  api:
    image: node:22-bookworm-slim
    command: ${api}
  kafka:
    image: apache/kafka:3.9.1
    environment:
      KAFKA_NODE_ID: 1
      KAFKA_PROCESS_ROLES: broker,controller
      KAFKA_CONTROLLER_QUORUM_VOTERS: 1@localhost:9093
      KAFKA_LISTENERS: PLAINTEXT://:9092,CONTROLLER://:9093
      KAFKA_ADVERTISED_LISTENERS: PLAINTEXT://kafka:9092
      KAFKA_LISTENER_SECURITY_PROTOCOL_MAP: CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT
      KAFKA_CONTROLLER_LISTENER_NAMES: CONTROLLER
      KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR: 1
`);
  writeFileSync(join(roots.demo.dir, "rihtim.yaml"), `project: ${roots.demo.project}
compose: {files: [docker-compose.yml]}
gateway: {port: 80, dashboard_port: 18099}
switch: {grace: 2, stop_timeout: 1}
services:
  api: {port: 3000, local_port: 13000, route: /api, switch: true}
`);
  // PR 120: db never gets healthy, so api is waited for without end.
  roots.hang = { dir: join(base, "hang"), project: "try-hang-" + id }; mkdirSync(roots.hang.dir);
  writeFileSync(join(roots.hang.dir, "docker-compose.yml"), `services:
  db:
    image: redis:7-alpine
    command: ["sleep", "3600"]
    healthcheck: {test: ["CMD", "false"], interval: 2s, retries: 9999}
  api:
    image: redis:7-alpine
    command: ["sleep", "3600"]
    depends_on: {db: {condition: service_healthy}}
`);
  writeFileSync(join(roots.hang.dir, "rihtim.yaml"), `project: ${roots.hang.project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
  // PR 119: api serves an OpenAPI document and keeps a connection to db; loop ends again and again.
  roots.lab = { dir: join(base, "lab"), project: "try-lab-" + id }; mkdirSync(roots.lab.dir);
  writeFileSync(join(roots.lab.dir, "api.js"), `const http=require("http"),net=require("net");
const c=()=>{const s=net.connect(5432,"db");s.on("error",()=>{});s.on("close",()=>setTimeout(c,500))};c();
const doc={openapi:"3.0.0",info:{title:"t",version:"1"},paths:{"/siparis":{get:{summary:"Siparişler",parameters:[{name:"sehir",in:"query",schema:{type:"string"}}],responses:{200:{description:"ok"}}},post:{summary:"Yeni sipariş",requestBody:{content:{"application/json":{schema:{type:"object"}}}},responses:{201:{description:"ok"}}}},"/siparis/{id}":{get:{summary:"Bir sipariş",responses:{404:{description:"yok"}}}}}};
http.createServer((q,r)=>{let b="";q.on("data",d=>b+=d);q.on("end",()=>{const u=new URL(q.url,"http://x"),j=(s,o)=>{r.writeHead(s,{"content-type":"application/json"});r.end(JSON.stringify(o))};
if(u.pathname==="/openapi.json")return j(200,doc);if(u.pathname==="/siparis")return q.method==="POST"?j(201,{alinan:JSON.parse(b),token:q.headers.authorization||""}):j(200,{sehir:u.searchParams.get("sehir"),no:12345678901234567890n.toString()});j(404,{hata:"yok"})})}).listen(3000);
`);
  writeFileSync(join(roots.lab.dir, "docker-compose.yml"), `services:
  api:
    image: node:22-bookworm-slim
    command: ["node", "/api.js"]
    ports: ["127.0.0.1:18081:3000"]
    volumes: ["./api.js:/api.js:ro"]
    environment: {DB_HOST: db, DB_PORT: "5432", DB_PASSWORD: cok-gizli-sifre}
    depends_on: [db]
  web:
    image: redis:7-alpine
    command: ["sleep", "3600"]
    environment: {API_URL: "http://api:3000", DB_PASSWORD: baska-gizli-sifre}
  db:
    image: node:22-bookworm-slim
    command: ["node", "-e", "require('net').createServer(s=>s.on('error',()=>{})).listen(5432)"]
  loop:
    image: redis:7-alpine
    command: ["sh", "-c", "sleep 1; exit 1"]
    restart: always
    environment: {API_URL: "http://api:3000"}
`);
  writeFileSync(join(roots.lab.dir, "rihtim.yaml"), `project: ${roots.lab.project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
  // Services whose own settings hold no login: it is in a file or with a client. "bad": the clients' are wrong.
  roots.logins = { dir: join(base, "logins"), project: "try-logins-" + id }; mkdirSync(roots.logins.dir);
  const jaas = "org.apache.kafka.common.security.scram.ScramLoginModule required", broker = (n) => `  ${n}:
    image: apache/kafka:3.9.1
    environment:
      KAFKA_NODE_ID: 1
      KAFKA_PROCESS_ROLES: broker,controller
      KAFKA_LISTENERS: APP://0.0.0.0:29092,LOCAL://localhost:9092,CONTROLLER://localhost:9093
      KAFKA_ADVERTISED_LISTENERS: APP://${n}:29092,LOCAL://localhost:9092
      KAFKA_LISTENER_SECURITY_PROTOCOL_MAP: APP:SASL_PLAINTEXT,LOCAL:PLAINTEXT,CONTROLLER:PLAINTEXT
      KAFKA_INTER_BROKER_LISTENER_NAME: LOCAL
      KAFKA_CONTROLLER_LISTENER_NAMES: CONTROLLER
      KAFKA_SASL_ENABLED_MECHANISMS: SCRAM-SHA-512
      KAFKA_LISTENER_NAME_APP_SCRAM___SHA___512_SASL_JAAS_CONFIG: "${jaas};"
      KAFKA_CONTROLLER_QUORUM_VOTERS: 1@localhost:9093
      KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR: 1
`, client = (n, to, user, password) => `  ${n}:
    image: redis:7-alpine
    command: ["sleep", "3600"]
    environment:
      KAFKA_BOOTSTRAP_SERVERS: ${to}:29092
      KAFKA_SASL_MECHANISM: SCRAM-SHA-512
      KAFKA_SASL_JAAS_CONFIG: '${jaas} username="${user}" password="${password}";'
`, nats = (n, port) => `  ${n}:
    image: nats:2.12-alpine
    ports: ["127.0.0.1:${port}:4222"]
    entrypoint: ["sh", "-c", "echo 'authorization { users = [ {user: app, password: $$NPW} ] }' > /etc/n.conf; exec nats-server -js -c /etc/n.conf"]
    environment: {NPW: n4ts}
`;
  writeFileSync(join(roots.logins.dir, "docker-compose.yml"), "services:\n" + broker("kafka") + client("orders", "kafka", "app", "right") + broker("kafkabad") + client("olda", "kafkabad", "app", "old") + client("oldb", "kafkabad", "gone", "x") + nats("nats", 14333) + `  redis:
    image: redis:7-alpine
    command: ["sh", "-c", 'echo "requirepass r3dis" > /etc/r.conf; exec redis-server /etc/r.conf']
  db:
    image: postgres:16-alpine
    entrypoint: ["sh", "-c", "echo p0stgres > /run/pg; exec docker-entrypoint.sh postgres"]
    environment: {POSTGRES_USER: shop, POSTGRES_PASSWORD_FILE: /run/pg}
`);
  writeFileSync(join(roots.logins.dir, "rihtim.yaml"), `project: ${roots.logins.project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
}
const running = (svc) => docker("ps", "-q", "--filter", `label=com.docker.compose.project=${roots.demo.project}`, "--filter", `label=com.docker.compose.service=${svc}`).stdout.trim() !== "";
const toasts = () => ev(`return [...document.querySelectorAll("#toasts .toast")].map(t=>t.className+" | "+t.innerText.replace(/\\n+/g," · "))`);

const links = async () => { await click('[data-select="api"]'); await sleep(800); return ev(`return [...new Set(document.querySelector("#main").innerHTML.match(/https?:\\/\\/localhost[^"<\\s]*/g)||[])].join(" ")`); };
const closeDialogs = () => ev(`document.querySelector("#studio-tools [data-close]")?.click();document.querySelector("#traffic-studio [data-close]")?.click();document.querySelector("[data-mk-cancel]")?.click();return 1`);
const must = (ok, what) => { if (!ok) throw Error(what); };
const fetchImage = (r) => { if (docker("image", "inspect", r).status) { const m = "mirror.gcr.io/library/" + r; if (docker("pull", "-q", r).status) { docker("pull", "-q", m); docker("tag", m, r); docker("rmi", m); } } };
// A compose project that Rıhtım did not start, in a folder with a space and Turkish letters.
async function loose() {
  if (roots.loose) return roots.loose;
  const project = "try-free-" + Date.now().toString(36), dir = join(base, "Boş çalışma"); mkdirSync(dir);
  for (const i of ["redis:7-alpine", "postgres:16-alpine"]) fetchImage(i);
  writeFileSync(join(dir, "docker-compose.yml"), `name: ${project}
services:
  db: {image: "redis:7-alpine", volumes: ["veri:/data"]}
  pg: {image: "postgres:16-alpine", environment: {POSTGRES_PASSWORD: deneme}}
  kutu:
    image: redis:7-alpine
    init: true
    command: ["sh", "-c", "while true; do echo satir-ığüşöç; sleep 1; done"]
    environment: {RENK: mavi}
volumes: {veri: {}}
`);
  roots.loose = { dir, project, id: (svc) => docker("ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project=" + project, "--filter", "label=com.docker.compose.service=" + svc).stdout.trim() };
  const up = spawnSync("docker", ["compose", "up", "-d"], { cwd: dir, encoding: "utf8", windowsHide: true }); if (up.status) throw Error(up.stderr);
  return roots.loose;
}
// Rıhtım with no workspace: started in an empty folder, with none known.
async function openBare(_, keep = false) { await close(); const dir = join(base, "bos"); mkdirSync(dir, { recursive: true }); await open(dir, keep, `state.workspace && !state.workspace.root && (dk.containers||[]).length`); }
// --- helpers of the deep chaos scenarios: what is wrong is noted and the scenario goes on.
const bad = [];
const secs = (t) => ((Date.now() - t) / 1000).toFixed(1) + " s";
const check = (ok, what) => { if (!ok) { bad.push(what); log("   !! " + what); } return ok; };
const xrandom = (s) => () => { s = (s + 0x6d2b79f5) | 0; let t = Math.imul(s ^ (s >>> 15), 1 | s); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296; };
async function xws(name, dir = join(base, "Kaos " + name)) {
  const project = `try-x${name}-` + Date.now().toString(36), port = 18200 + Math.floor(Math.random() * 500); mkdirSync(dir, { recursive: true }); roots["x" + name] = { dir, project };
  writeFileSync(join(dir, "docker-compose.yml"), `services:
  pg:
    image: postgres:16-alpine
    environment: {POSTGRES_PASSWORD: x}
    volumes: ["pg:/var/lib/postgresql/data"]
    healthcheck: {test: ["CMD-SHELL", "pg_isready -U postgres -h 127.0.0.1"], interval: 2s, retries: 30}
  red:
    image: redis:7-alpine
    volumes: ["data:/data"]
  api:
    image: node:22-bookworm-slim
    command: ${api}
    init: true
    depends_on: {pg: {condition: service_healthy}}
  chat:
    image: redis:7-alpine
    init: true
    command: ["sh", "-c", "i=0; while :; do i=$$((i+1)); echo satir-$$i; sleep 0.3; done"]
volumes: {pg: {}, data: {}}
`);
  writeFileSync(join(dir, "rihtim.yaml"), `project: ${project}\ncompose: {files: [docker-compose.yml]}\ngateway: {port: ${port}, dashboard_port: ${port + 600}}\nservices:\n  api: {port: 3000, route: /api}\n`);
  const id = (s) => docker("ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project=" + project, "--filter", "label=com.docker.compose.service=" + s).stdout.trim().split(/\s+/)[0];
  const up = () => docker("ps", "--filter", "label=com.docker.compose.project=" + project, "--filter", "status=running", "--format", '{{.Label "com.docker.compose.service"}}').stdout.trim().split(/\s+/).filter((s) => ["pg", "red", "api", "chat"].includes(s)).sort().join("+");
  return { dir, project, port, id, up, all: "api+chat+pg+red" };
}
// In the page: every toast, and the longest time it stood still.
const xwatch = () => ev(`if(window.__toasts)return 1;window.__toasts=[];window.__gap=0;let l=performance.now();setInterval(()=>{const n=performance.now();if(n-l-100>__gap)__gap=n-l-100;l=n},100);new MutationObserver(ms=>{for(const m of ms)for(const n of m.addedNodes)if(n.nodeType===1)__toasts.push(n.className+" | "+n.innerText.replace(/\\n+/g," · ").slice(0,220))}).observe(document.querySelector("#toasts"),{childList:true});return 1`);
const xclear = () => ev(`__toasts.length=0;__errors.length=0;__gap=0;document.querySelectorAll("#toasts .toast").forEach(t=>t.remove());return 1`);
const xvitals = () => ev(`return await window.go.main.Bench.Vitals()`);
const xstate = async (when) => { const s = await ev(`return {errors:__errors.splice(0),gap:Math.round(__gap),toasts:__toasts.length,errorToasts:__toasts.filter(t=>/error/.test(t)).length}`).catch((e) => ({ errors: ["driver: " + e.message] })); log(`   window ${when}: standstill ${s.gap} ms, ${s.toasts} toasts (${s.errorToasts} errors), script errors ${JSON.stringify(s.errors)}`); check(!s.errors.length, `${when}: script errors: ${s.errors.slice(0, 3).join(" | ")}`); check(!(s.gap > 3000), `${when}: the window stood still ${s.gap} ms`); await ev("__gap=0;return 1").catch(() => {}); };
// Every screen and Docker tab opened; the ones left with a spinner or "undefined" are told.
async function xscreens(name) {
  const odd = [];
  for (const v of ["docker", "extensions", "tools", "activity", "config", "workspaces", "settings"]) {
    await ev(`document.querySelector("[data-view=${v}]")?.click();return 1`); await sleep(500);
    const tabs = v === "docker" ? await ev(`return [...document.querySelectorAll(".tabs [data-dk-tab]")].map(e=>e.dataset.dkTab)`) : [""];
    for (const t of tabs) { if (t) await ev(`document.querySelector(".tabs [data-dk-tab=${t}]")?.click();return 1`); await sleep(name ? 1800 : 500); const s = await ev(`const m=document.querySelector("#main");return {t:m.innerText.replace(/\\s+/g," ").slice(0,90),n:m.innerText.length,bad:/undefined|\\[object|NaN/.test(m.innerText)&&m.innerText.match(/.{0,40}(undefined|\\[object|NaN).{0,40}/)?.[0]}`); if (s.bad || !s.n) odd.push(`${v}/${t}: ${s.bad || "empty"}`); if (name && ["containers", "overview", ""].includes(t)) shot(`${name}-${v}-${t}`); }
  }
  check(!odd.length, "screens: " + odd.join(" | ")); await ev(`document.querySelector('#services [data-select]')?.click();return 1`);
}
// What the window says of each service is what Docker says.
async function xagree(w) {
  let diff; const look = async () => { const s = await ev("return state.services.map(s=>[s.name,s.where,s.container?.state||''])"); diff = []; for (const [n, where, st] of s) { if (!["pg", "red", "api", "chat"].includes(n)) continue; const id = w.id(n), real = id ? docker("inspect", "-f", "{{.State.Status}}", id).stdout.trim() : ""; if (real !== st) diff.push(`${n}: shown ${where}/${st || "none"}, is ${real || "none"}`); } return !diff.length; };
  await until("the window to agree with Docker", look, 25).then(() => log("   the window agrees with Docker"), () => check(false, "the window does not show what is: " + diff.join("; ")));
}
function xgateway(w) { const sid = (s) => docker("ps", "-aq", "--filter", "label=com.docker.compose.project=" + w.project, "--filter", "label=com.docker.compose.service=" + s).stdout.trim(); const gw = sid("gateway"), l = docker("logs", "--tail", "15", gw), at = (id) => docker("inspect", "-f", "{{.State.Status}} {{.State.StartedAt}} {{json .NetworkSettings.Ports}} {{range $k,$v := .NetworkSettings.Networks}}{{$k}}={{$v.IPAddress}} {{end}}", id).stdout.trim();
  log("   gateway: " + at(gw) + "\n   api: " + at(sid("api")) + "\n   its log: " + (l.stdout + l.stderr).trim().split("\n").join("\n      ")); log("   from inside the gateway, api: " + JSON.stringify(docker("exec", gw, "wget", "-T", "4", "-qO-", "http://api:3000/api").stdout) + ", itself: " + JSON.stringify(docker("exec", gw, "sh", "-c", `for p in 80 ${w.port}; do wget -T 4 -qO- http://127.0.0.1:$p/api; done`))); if (win) log("   netstat: " + execSync("netstat -ano -p TCP").toString().split("\n").filter((x) => x.includes(":" + w.port)).map((x) => x.trim()).join(" | ")); }
const engineUp = () => spawnSync("docker", ["version", "--format", "{{.Server.Version}}"], { encoding: "utf8", windowsHide: true, timeout: 8000 }).status === 0;
function engineKill(how) {
  if (!win) { spawnSync("pkill", ["-9", "-x", "dockerd"]); spawnSync("pkill", ["-9", "-x", "containerd"]); return; }
  if (how === "wsl") return void spawnSync("wsl", ["-t", "docker-desktop"], { timeout: 60000 });
  spawnSync("powershell", ["-NoProfile", "-Command", "Get-Process 'Docker Desktop','com.docker.*' -ErrorAction SilentlyContinue | Stop-Process -Force; wsl --shutdown"], { timeout: 90000 });
}
function engineStart() {
  if (!win) { execSync("rm -f /var/run/docker.pid; setsid dockerd >>/tmp/dockerd.log 2>&1 </dev/null &", { shell: "/bin/bash" }); return; }
  spawnSync("powershell", ["-NoProfile", "-Command", `if(-not (docker version --format '{{.Server.Version}}' 2>$null)){Get-Process 'Docker Desktop','com.docker.*' -ErrorAction SilentlyContinue | Stop-Process -Force; Start-Sleep 2; Start-Process "$env:ProgramFiles\\Docker\\Docker\\Docker Desktop.exe"}`], { timeout: 60000 });
}
function engineFreeze(on) {
  if (!win) { spawnSync("pkill", [on ? "-STOP" : "-CONT", "-x", "dockerd"]); return; }
  const r = spawnSync("powershell", ["-NoProfile", "-Command", `Add-Type -MemberDefinition '[DllImport("ntdll.dll")] public static extern int NtSuspendProcess(IntPtr h);[DllImport("ntdll.dll")] public static extern int NtResumeProcess(IntPtr h);' -Name N -Namespace W; Get-Process 'com.docker.backend' | % { "$($_.Id) " + [W.N]::${on ? "NtSuspendProcess" : "NtResumeProcess"}($_.Handle) }`], { encoding: "utf8" }); log("   " + (on ? "suspended " : "resumed ") + r.stdout.trim().replace(/\s+/g, " ") + r.stderr.slice(0, 200));
}
const scenarios = {
  // --- deep chaos ---------------------------------------------------------------------------------------
  // Docker killed at once (not asked to quit), under a running workspace, an open panel, a start, a backup; and absent when the app opens.
  async xengine() {
    const w = await xws("engine"); await close(); await open(w.dir); await xwatch(); await upAll(); await until("all to run", () => w.up() === w.all, 120);
    await click('[data-select="pg"]'); await sleep(500); await click('[data-tab="logs"]').catch(() => {});
    const red = docker("ps", "-q", "--no-trunc", "--filter", "name=" + w.project + "-red").stdout.trim();
    await ev(`xpOpen?0:0;return 1`).catch(() => {}); const panel = await ev(`return await api().OpenExplorer("${red}").then(s=>s.id,e=>"error: "+e)`, 200); log("   datacc on red: " + panel);
    for (const how of win ? ["kill", "wsl"] : ["kill"]) {
      await xclear(); const t0 = Date.now(); engineKill(how); log(`   Docker killed (${how})`);
      const banner = await until("the banner", () => ev(`const b=document.querySelector("#banner");return !b.classList.contains("hidden")&&b.innerText`), 60).catch((e) => e.message); log(`   told after ${secs(t0)}: ${banner}`); check(!/^timeout/.test(banner), "no banner tells that Docker is gone"); shot("xengine-" + how + "-1-gone");
      for (const act of ["Up()", 'Restart("red")', "DockerContainers()", "DockerObjects()", 'BackupVolumeNow("' + w.project + '_data",' + JSON.stringify(join(base, "yok")) + ",true)", 'LocalRun("red")', "Traefik()", 'DockerInspect("container","' + red + '")', "Status()", 'OpenExplorer("' + red + '")']) {
        const t1 = Date.now(); const r = await ev(`return await Promise.race([api().${act}.then(v=>"ok "+JSON.stringify(v).slice(0,90),e=>"error "+e),new Promise(r=>setTimeout(()=>r("NO ANSWER"),45000))])`, 60).catch((e) => "driver: " + e.message);
        log(`     ${act.slice(0, 40)}: ${secs(t1)} ${String(r).replace(/\s+/g, " ").slice(0, 220)}`); check(!/NO ANSWER|driver:/.test(r), act + " never answers without Docker"); }
      await until("the tasks to end", async () => !(await tasks()).some((t) => t.running), 90).catch((e) => check(false, "a task hangs without Docker: " + e.message));
      log("     tasks: " + (await tasks()).slice(0, 3).map((t) => t.title + ": " + String(t.error).slice(0, 200)).join(" | "));
      await xscreens("xengine-" + how); await xstate("without Docker");
      const t2 = Date.now(); let started = await ev(`return await api().DockerEngine("start",false).catch(e=>"error "+e)`); log("   Start Docker from the app: " + started); if (/error/.test(started) || !win) engineStart();
      const ok = await until("Docker to answer", engineUp, 240).catch((e) => e.message); log(`   Docker answers after ${secs(t2)}`); check(ok === true, "Docker did not come back: " + ok); if (ok !== true) { engineStart(); await until("Docker", engineUp, 240); }
      await until("the banner to go", () => ev(`return document.querySelector("#banner").classList.contains("hidden")`), 60).catch(() => check(false, "the banner stays although Docker answers"));
      await until("all to run again", () => w.up() === w.all, 150).then(() => log(`   everything runs again ${secs(t2)} after`), () => check(false, "not started again: runs " + w.up())); await idle(); await sleep(5000);
      await xagree(w); log("   panel sessions now: " + await ev(`return JSON.stringify(await api().ExplorerSessions())`)); await click('[data-select="chat"]'); await sleep(500); await click('[data-tab="logs"]').catch(() => {});
      const lines = () => ev(`return state.logs.lines?state.logs.lines.length:document.querySelector("#log")?.innerText.length||0`); const a = await lines(); await sleep(4000); const b = await lines(); check(b > a, `chat's log does not go on (${a} → ${b})`);
      log("   toasts: " + JSON.stringify(await ev("return __toasts.splice(0)")).slice(0, 1500)); shot("xengine-" + how + "-2-back"); await xstate("with Docker again");
    }
  },
  // Docker dies under a start, a backup and a restore.
  async xmid() {
    const w = await xws("mid"); await close(); await open(w.dir); await xwatch(); await upAll(); const dir = join(base, "yedekler"); mkdirSync(dir);
    docker("exec", w.id("red"), "sh", "-c", "dd if=/dev/urandom of=/data/b bs=1M count=600 2>/dev/null; echo asil > /data/f; sync");
    const vol = w.project + "_data", files = () => readdirSync(dir, { recursive: true }).map(String).join(", ") || "none";
    const call = (n, c) => ev(`window.__r_${n}=null;api().${c}.then(v=>window.__r_${n}="ok "+JSON.stringify(v),e=>window.__r_${n}="error "+e);return 1`), got = (n) => ev(`return window.__r_${n}`);
    await call("good", `BackupVolumeNow("${vol}",${JSON.stringify(dir)},false)`); const good = await until("a backup", () => got("good"), 200); log("   " + good.slice(0, 200)); const file = JSON.parse(good.slice(3)).location;
    const back = async () => { engineStart(); await until("Docker", engineUp, 240); await until("all to run", () => w.up() === w.all, 150).catch(async () => { check(false, "after Docker came back only these run: " + w.up()); await upAll(); }); await idle(); };
    // backup, its containers stopped for it
    await call("b", `BackupVolumeNow("${vol}",${JSON.stringify(dir)},true)`); await sleep(2500); log("   during a backup: " + files()); let t0 = Date.now(); engineKill("kill");
    let r = await until("the backup to end", () => got("b"), 120).catch((e) => "NO END " + e.message); log(`   Docker killed in it: ${secs(t0)} ${r.slice(0, 300)}; files: ${files()}`); check(/^error/.test(r), "the cut backup is not told as failed"); check(readdirSync(dir).filter((f) => f.endsWith(".gz")).length === 1, "a cut backup looks like a good one: " + files());
    await back(); await sleep(3000); check(w.up() === w.all, "after a cut backup these run: " + w.up());
    // restore, with a safety backup
    docker("exec", w.id("red"), "sh", "-c", "echo yeni > /data/f; rm /data/b; sync"); await call("s", `RestoreVolume("${vol}",${JSON.stringify(file)},true)`); await until("the restore to write", () => /restore/.test(docker("ps", "-a", "--format", "{{.Names}} {{.Command}} {{.Labels}}", "--no-trunc").stdout) || got("s"), 60).catch(() => {}); await sleep(1200); t0 = Date.now(); engineKill("kill");
    r = await until("the restore to end", () => got("s"), 120).catch((e) => "NO END " + e.message); log(`   Docker killed in a restore: ${secs(t0)} ${r.slice(0, 400)}`); check(/^(error|ok)/.test(r), "the cut restore never ends");
    engineStart(); await until("Docker", engineUp, 240); await sleep(8000); const seen = () => docker("run", "--rm", "-v", vol + ":/d", "redis:7-alpine", "sh", "-c", "ls -A /d | tr '\\n' ' '; cat /d/f").stdout.trim(); const now = seen(); log("   the volume after it: " + now); check(/^b? ?.*(asil|yeni)$/.test(now.replace(/\n/g, " ")), "the volume is half restored and nothing else is said: " + now);
    log("   containers: " + docker("ps", "-a", "--format", "{{.Names}} {{.Status}}", "--filter", "label=com.docker.compose.project=" + w.project).stdout.trim().replace(/\n/g, " | ")); await upAll(); check(w.up() === w.all, "Start all does not bring all: " + w.up());
    // a start with a build
    writeFileSync(join(w.dir, "Dockerfile"), "FROM redis:7-alpine\nRUN echo " + w.project + "; sleep 40\n"); writeFileSync(join(w.dir, "docker-compose.yml"), readFileSync(join(w.dir, "docker-compose.yml"), "utf8").replace("  chat:\n    image: redis:7-alpine", "  chat:\n    build: .")); await sleep(2500);
    await ev("await api().Up();return 1"); await sleep(9000); t0 = Date.now(); engineKill("kill"); await until("the start to end", async () => !(await tasks()).some((t) => t.running), 120).then(() => {}, () => check(false, "a start hangs after Docker died under its build")); const t = (await tasks())[0]; log(`   Docker killed under a build: over in ${secs(t0)}: ${t.title}: ${String(t.error).slice(0, 300)}`); check(t.error, "it is told as done");
    log("   docker programs left: " + (programs(w.project).join(" | ") || "none")); check(!programs(w.project).length, "docker programs are left"); await xstate("after it");
    // the app opened without Docker
    await close(); t0 = Date.now(); await open(w.dir, true).then(() => log(`   opened without Docker in ${secs(t0)}`), (e) => check(false, "does not open without Docker: " + e.message)); await xwatch(); await sleep(4000); shot("xmid-opened-without"); await xscreens("xmid-without");
    engineStart(); await until("Docker", engineUp, 240); await until("the services", () => ev(`return state.services.length>=4&&document.querySelector("#banner").classList.contains("hidden")`), 60).catch((e) => check(false, "the window does not notice that Docker came: " + e.message)); await sleep(3000); shot("xmid-docker-came"); await upAll(); await until("all", () => w.up() === w.all, 120).catch(() => check(false, "runs: " + w.up())); await xstate("at the end");
  },
  // Docker does not die but freezes: it takes connections and never answers.
  async xfreeze() {
    const w = await xws("freeze"); await close(); await open(w.dir); await xwatch(); await upAll(); await xclear();
    const before = await xvitals(); log("   before: " + JSON.stringify(before)); let t0 = Date.now(); engineFreeze(true); log("   Docker is frozen");
    try {
      const banner = await until("the banner", () => ev(`const b=document.querySelector("#banner");return !b.classList.contains("hidden")&&b.innerText`), 90).catch((e) => e.message); log(`   told after ${secs(t0)}: ${banner}`); check(!/^timeout/.test(banner), "nothing tells that Docker does not answer");
      await xscreens("xfreeze"); await ev(`api().Up().catch(()=>{});return 1`); await sleep(15000); const c0 = Date.now(); await ev(`for(const t of (await api().Tasks()).filter(t=>t.running))await api().CancelTask(t.id);return 1`); await until("the cancel", async () => !(await tasks()).some((t) => t.running), 40).then(() => log(`   a start under it is cancelled in ${secs(c0)}`), () => check(false, "a start cannot be cancelled while Docker is frozen")); await sleep(20000);
      log("   while frozen for " + secs(t0) + ": " + JSON.stringify(await xvitals())); await xstate("frozen");
    } finally { engineFreeze(false); }
    t0 = Date.now(); await until("the banner to go", () => ev(`return document.querySelector("#banner").classList.contains("hidden")`), 90).then(() => log(`   noticed ${secs(t0)} after it thawed`), () => check(false, "the banner stays")); await sleep(15000); await idle(); await xagree(w); const after = await xvitals(); log("   after: " + JSON.stringify(after)); check(after.goroutines < before.goroutines + 60, `goroutines are left: ${before.goroutines} → ${after.goroutines}`); log("   toasts: " + JSON.stringify(await ev("return __toasts.splice(0)")).slice(0, 1200)); shot("xfreeze-after");
  },
  // Containers killed, removed, paused, cut from the network at random while the app works on them too.
  async xcontainers() {
    const w = await xws("cont"); await close(); await open(w.dir); await xwatch(); await upAll(); const rnd = xrandom(20261225), pick = (a) => a[Math.floor(rnd() * a.length)], did = {}; const svcs = ["pg", "red", "api", "chat"], before = await xvitals();
    for (const end = Date.now() + 240000; Date.now() < end;) {
      const s = pick(svcs), id = w.id(s), a = pick(["kill", "rm", "pause", "stop", "net", "restart", "app-restart", "app-stop", "app-start", "app-recreate", "app-up", "view", "gateway"]); did[a] = (did[a] || 0) + 1;
      if (a.startsWith("app-")) await ev(`const m={"app-restart":"Restart","app-stop":"Stop","app-start":"Start","app-recreate":"Recreate"}["${a}"];await (m?api()[m]("${s}"):api().Up()).catch(e=>(window.__refused=(window.__refused||[])).push(String(e)));return 1`);
      else if (a === "view") { await ev(`document.querySelector('[data-select="${s}"]')?.click();return 1`); await sleep(200); await ev(`const t=[...document.querySelectorAll("#main [data-tab]")];t[Math.floor(${rnd()}*t.length)]?.click();return 1`); }
      else if (a === "gateway") { const g = docker("ps", "-aq", "--filter", "label=com.docker.compose.project=" + w.project, "--filter", "label=com.docker.compose.service=gateway").stdout.trim(); if (g) docker("rm", "-f", g); }
      else if (id) docker(...{ kill: ["kill", id], rm: ["rm", "-f", id], pause: ["pause", id], stop: ["stop", "-t", "0", id], restart: ["restart", "-t", "0", id], net: ["network", "disconnect", "-f", w.project + "_default", id] }[a]);
      await sleep(rnd() * 900);
    }
    log("   done: " + JSON.stringify(did)); await until("the tasks to end", async () => !(await tasks()).some((t) => t.running), 420).catch(() => check(false, "a task never ends: " + JSON.stringify(ids)));
    const errs = await ev(`const m={};for(const t of await api().Tasks())if(t.error){const k=t.title+": "+t.error.replace(/[0-9a-f]{12,}/g,"…").slice(0,230);m[k]=(m[k]||0)+1}return m`); for (const [k, n] of Object.entries(errs)) log(`     ${n}× ${k.replace(/\n/g, " / ")}`); log("     refused: " + JSON.stringify(await ev(`const m={};for(const e of window.__refused||[])m[e]=(m[e]||0)+1;return m`)));
    await sleep(6000); await xagree(w); shot("xcontainers-1-after");
    // A person now presses Start all, once.
    const n = (await tasks()).length; await ev("await api().Up();return 1"); await sleep(1000); await idle(); const t = (await tasks())[0]; log("   Start all after it: " + (t.error || "done") + "; runs " + w.up()); await sleep(5000); check(!t.error && w.up() === w.all, "one Start all does not repair it: " + (t.error || w.up()));
    const red = docker("exec", w.id("api"), "node", "-e", `require("net").connect(6379,"red").on("connect",()=>{console.log("joined");process.exit()}).on("error",e=>{console.log(e.code);process.exit()})`).stdout.trim(); log("   api reaches red: " + red); check(red === "joined", "the services do not reach each other: " + red); const gt = Date.now(); let g = await get(`http://127.0.0.1:${w.port}/api`); if (g !== "200 api") await xgateway(w); await until("the gateway", async () => (g = await get(`http://127.0.0.1:${w.port}/api`)) === "200 api", 40).catch(() => {}); log(`   through the gateway: ${g} after ${secs(gt)}`); check(g === "200 api", "the gateway: " + g);
    await xagree(w); const after = await xvitals(); log("   " + JSON.stringify(before) + " → " + JSON.stringify(after)); await xstate("after it"); shot("xcontainers-2-repaired");
  },
  // The app is ended by force at random moments of its work, and opened again.
  async xappkill() {
    const w = await xws("kill"); await close(); await open(w.dir); await upAll(); const rnd = xrandom(7), ops = ["Up()", "Down()", "RestartStack(false,false,'')", 'Recreate("api")', "Up()", 'Reset()', "Up()", 'Restart("pg")', "Down()", "Up()"];
    for (const [i, op] of ops.entries()) {
      await ev(`api().${op}.catch(()=>{});return 1`); const at = Math.round(200 + rnd() * 5000); await sleep(at); const did = (await tasks().catch(() => [])).slice(0, 1).map((t) => t.title + (t.running ? " (running)" : " (over)")).join(); const p = app; p.kill("SIGKILL"); await until("the app to go", () => p.exitCode !== null || p.signalCode !== null, 15);
      await sleep(4000); let left = programs(w.project); if (left.length) { const o = Date.now(); await until("docker programs to end", () => !programs(w.project).length, 45).then(() => log("   docker compose went on alone for " + secs(o))).catch(() => {}); left = programs(w.project); } log(`   ${i + 1}. ${op} killed after ${at} ms: ${did}; docker programs left: ${left.length}; runs ${w.up() || "none"}`); check(!left.length, "docker programs go on without the app: " + left.join(" | "));
      const t0 = Date.now(); await open(w.dir, true).catch((e) => check(false, "does not open again: " + e.message)); const err = await ev("return JSON.stringify({error:state.workspace.error,docker:state.workspace.dockerError})"); if (!/"error":"","docker":""/.test(err)) check(false, "opened with " + err);
    }
    await xwatch(); await upAll(); let t = (await tasks())[0]; check(!t.error && w.up() === w.all, "Start all after it: " + (t.error || w.up())); await sleep(3000); await xagree(w); log("   containers: " + docker("ps", "-a", "--format", "{{.Names}} {{.Status}}").stdout.trim().replace(/\n/g, " | "));
    // Its settings half written, as a power cut leaves them.
    const cfg = win ? join(process.env.APPDATA, "rihtim") : join(lastProfile, "rihtim"); await close(); const files = readdirSync(cfg, { recursive: true }).map(String).filter((f) => /\.json$/.test(f)); log("   settings files: " + files.join(", "));
    for (const [what, make] of [["cut in half", (b) => b.subarray(0, Math.floor(b.length / 2))], ["empty", () => Buffer.alloc(0)], ["zeros", (b) => Buffer.alloc(b.length)], ["another shape", () => Buffer.from("[1,2]")]]) { const keep = files.map((f) => [join(cfg, f), readFileSync(join(cfg, f))]); for (const [f, b] of keep) writeFileSync(f, make(b)); await open(w.dir, true).then(() => log("   settings " + what + ": opens"), (e) => check(false, "settings " + what + ": does not open: " + e.message)); await xwatch(); await sleep(2500); await xscreens(""); await xstate("settings " + what); await close(); for (const [f, b] of keep) { mkdirSync(join(f, ".."), { recursive: true }); writeFileSync(f, b); } }
  },
  // The workspace's files broken, locked, emptied, removed under the open app.
  async xfiles() {
    const w = await xws("files"); await close(); await open(w.dir); await xwatch(); await upAll(); const yaml = join(w.dir, "rihtim.yaml"), comp = join(w.dir, "docker-compose.yml"), Y = readFileSync(yaml), C = readFileSync(comp), ids = () => ["pg", "red", "api", "chat"].map(w.id).join(); const was = ids(), n0 = (await tasks()).length;
    const cases = [["yaml broken", yaml, "project: [\n  :::"], ["yaml empty", yaml, ""], ["yaml binary", yaml, Buffer.from(Array.from({ length: 5000 }, (_, i) => (i * 7) % 256))], ["yaml UTF-16", yaml, Buffer.from("\ufeff" + Y.toString(), "utf16le")], ["yaml with a BOM and CRLF", yaml, "\ufeff" + Y.toString().replace(/\n/g, "\r\n")], ["compose broken", comp, "services:\n  a: {image: [}"], ["compose empty", comp, ""], ["compose with a BOM and CRLF", comp, "\ufeff" + C.toString().replace(/\n/g, "\r\n")], ["compose 8 MB", comp, C.toString() + "# x".repeat(2800000) + "\n"], ["compose without services", comp, "services: {}\n"], ["compose with a loop", comp, "services: &a\n  x: *a\n"]];
    for (const [what, f, b] of cases) { await xclear(); writeFileSync(f, b); await sleep(5000); const s = await ev(`const r=async(p)=>Promise.race([p.then(v=>"ok "+(Array.isArray(v)?v.length:""),e=>"error "+e),new Promise(r=>setTimeout(()=>r("NO ANSWER"),30000))]);return {status:await r(api().Status()),up:await r(api().ReadConfig()),banner:document.querySelector("#banner").innerText,ws:(await api().Workspace()).error}`, 90).catch((e) => ({ driver: e.message })); log(`   ${what}: ${JSON.stringify(s).slice(0, 520)}`); check(!s.driver && !/NO ANSWER/.test(JSON.stringify(s)), what + ": the app does not answer"); await xscreens(""); if (/broken|empty$/.test(what)) shot("xfiles-" + what.replace(/\W/g, "-")); await xstate(what); writeFileSync(yaml, Y); writeFileSync(comp, C); await until("the services again", () => ev(`return (await api().Status()).length>=4&&!(await api().Workspace()).error`), 40).catch((e) => check(false, what + ": does not recover: " + e.message)); check(ids() === was, what + ": containers were touched"); }
    for (const f of [".rihtim/state.json", ".rihtim/config-hashes.json", ".rihtim/generated/override.yaml"]) for (const [how, b] of [["empty", ""], ["zeros", Buffer.alloc(200)]]) { const p = join(w.dir, f); if (!existsSync(p)) { log("   no " + f); continue; } const keep = readFileSync(p); writeFileSync(p, b); await sleep(3000); const r = await ev(`return {status:await api().Status().then(v=>"ok "+v.length,e=>"error "+e),up:await api().Up().then(()=>"begun",e=>"error "+e)}`, 60); await sleep(800); await idle(); const t = (await tasks())[0]; log(`   ${f} ${how}: ${JSON.stringify(r)}; Start all: ${t.error || "done"}`); check(!t.error && /^ok/.test(r.status), `${f} ${how}: ${t.error || r.status}`); if (t.error) writeFileSync(p, keep); }
    log("   tasks begun by themselves: " + JSON.stringify((await tasks()).slice(0, (await tasks()).length - n0)));
    // Held by another program (an antivirus, an editor), then read-only.
    const save = () => ev(`let c;try{c=await api().ReadConfig()}catch(e){return "not even read: "+e}return await api().SaveConfig(c.rihtim+"\\n# not\\n",c.env||"",state.workspace.root).then(()=>"saved",e=>"error "+e)`);
    if (win) { const p = spawn("powershell", ["-NoProfile", "-Command", `$f=[IO.File]::Open('${yaml}','Open','ReadWrite','None');'held';Start-Sleep 25`], { stdio: ["ignore", "pipe", "inherit"] }); await new Promise((r) => p.stdout.once("data", r)); await sleep(4000); log("   rihtim.yaml held by a program: status " + await ev(`return api().Status().then(v=>v.length+"",e=>"error "+e)`)); shot("xfiles-held"); log("   saving it: " + await save()); await xstate("held"); p.kill(); await sleep(2500); }
    if (win) execFileSync("attrib", ["+R", yaml]); else execFileSync("chmod", ["444", yaml]); log("   read-only, saving it: " + await save()); if (win) execFileSync("attrib", ["-R", yaml]); else execFileSync("chmod", ["644", yaml]); check(readFileSync(yaml).length >= Y.length, "rihtim.yaml lost content"); log("   then: " + await save()); writeFileSync(yaml, Y);
    // The folder is gone.
    await sleep(2500); const { renameSync } = await import("node:fs"); await close(); await open(w.dir, true); await xwatch(); const away = w.dir + "-away"; let moved = true; try { renameSync(w.dir, away); } catch (e) { moved = false; log("   the open workspace's folder cannot be renamed: " + e.code); }
    if (moved) { await sleep(7000); log("   its folder gone: " + JSON.stringify(await ev(`return {ws:(await api().Workspace()).error,status:await api().Status().then(v=>v.length,e=>"error "+e),banner:document.querySelector("#banner").innerText}`)).slice(0, 400)); shot("xfiles-gone"); await xscreens(""); await ev(`return await api().Up().then(()=>1,e=>"error "+e)`); await sleep(3000); await idle(); log("   Start all then: " + JSON.stringify((await tasks())[0])); check(!existsSync(w.dir), "the app made the folder again: " + (existsSync(w.dir) && readdirSync(w.dir, { recursive: true }))); await xstate("folder gone"); rmSync(w.dir, { recursive: true, force: true }); renameSync(away, w.dir); await until("the services again", () => ev(`return (await api().Status()).length>=4&&!(await api().Workspace()).error`), 40).catch((e) => check(false, "does not come back: " + e.message)); await sleep(2500); await xagree(w); }
  },
  // Many containers, logs without end, crash loops.
  async xload() {
    const N = Number(process.env.TRY_MANY || 60), dir = join(base, "load"), project = "try-load-" + Date.now().toString(36); mkdirSync(dir); roots.load = { dir, project };
    let y = "services:\n"; for (let i = 0; i < N; i++) y += `  s${i}: {image: "redis:7-alpine", command: ["sleep", "9999"], init: true}\n`; for (let i = 0; i < 6; i++) y += `  crash${i}: {image: "redis:7-alpine", restart: always, command: ["sh", "-c", "echo öldü; exit 3"]}\n`;
    y += `  flood: {image: "redis:7-alpine", init: true, command: ["sh", "-c", "yes 'satır ğüşöç 0123456789 0123456789 0123456789 0123456789 ERROR bir hata'"], logging: {options: {max-size: 20m, max-file: "2"}}}\n  long: {image: "redis:7-alpine", init: true, command: ["sh", "-c", "while :; do head -c 3000000 /dev/zero | tr '\\\\0' x; echo; sleep 2; done"], logging: {options: {max-size: 20m, max-file: "2"}}}\n`;
    writeFileSync(join(dir, "docker-compose.yml"), y); writeFileSync(join(dir, "rihtim.yaml"), `project: ${project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
    await close(); await open(dir); await xwatch(); const t0 = Date.now(); await ev("await api().Up();return 1"); await sleep(1500); await until("the start", async () => !(await tasks()).some((t) => t.running), 500); const t = (await tasks())[0]; log(`   ${N + 8} services started in ${secs(t0)}: ${t.error.slice(0, 300) || "done"}`); await sleep(5000); shot("xload-1");
    const seen = []; const gap = async (what, ms) => { await ev("__gap=0;return 1"); await sleep(ms); const g = await ev("return __gap"), v = await xvitals(); log(`   ${what}: longest standstill of the window ${Math.round(g)} ms; ${JSON.stringify(v)}`); seen.push(v); check(g < 1500, `${what}: the window stands still ${Math.round(g)} ms`); return v; };
    await gap("at rest", 10000); for (const s of ["flood", "long", "crash0"]) { await click(`[data-select="${s}"]`); await sleep(400); await click('[data-tab="logs"]').catch(() => {}); await gap("log of " + s, 20000); shot("xload-log-" + s); }
    await click("[data-view=docker]"); for (const t of await ev(`return [...document.querySelectorAll(".tabs [data-dk-tab]")].map(e=>e.dataset.dkTab)`)) { await click(`.tabs [data-dk-tab=${t}]`); await gap("Docker > " + t, 5000); }
    await click(".tabs [data-dk-tab=containers]"); await ev("__gap=0;return 1"); for (let i = 0; i < 30; i++) { await click(`[data-select="s${i}"]`); await sleep(60); } log("   30 services clicked through quickly: standstill " + Math.round(await ev("return __gap")) + " ms"); await click('[data-select="flood"]'); await sleep(300); await click('[data-tab="logs"]').catch(() => {}); await gap("the flood for 60 s", 60000); await xstate("under load");
    await click('[data-select="s1"]'); await gap("calm again", 15000); const t1 = Date.now(); await ev("await api().Down();return 1"); await sleep(1000); await idle(); log(`   stopped in ${secs(t1)}: ${(await tasks())[0].error || "done"}`); check(!docker("ps", "-aq", "--filter", "label=com.docker.compose.project=" + project).stdout.trim(), "containers are left"); log("   toasts: " + (await ev("return __toasts.length")) + " " + JSON.stringify(await ev("return __toasts.slice(0,6)")).slice(0, 700)); await gap("after it", 8000);
  },
  // Every button pressed at random, dialogs answered, for minutes.
  async xmonkey() {
    const w = await xws("monkey" + (process.env.TRY_SEED || "")); await close(); await open(w.dir); await xwatch(); await upAll(); const before = await xvitals(); const seed = Number(process.env.TRY_SEED || 1); log("   seed " + seed);
    const inject = () => ev(`let s=${seed};const rnd=()=>{s|=0;s=s+0x6D2B79F5|0;let t=Math.imul(s^s>>>15,1|s);t=t+Math.imul(t^t>>>7,61|t)^t;return((t^t>>>14)>>>0)/4294967296};const A=window.go.main.App;for(const k of Object.keys(A))if(/^(Choose|Save(Text|Image)|Export|Import|Load|DockerSave|DockerLoad|DockerUpload|DockerDownload|NATSSave|OpenURL|Reveal|OpenExternal|MoveDocker|ApplyDocker|SetDockerShares|DockerEngine|DockerLogout|SwitchDocker|Quit|DockerPrune|RunAutoPrune|DockerRemoveImage)/.test(k)){const n=k;try{A[n]=async()=>{throw "monkey: "+n}}catch(e){}}
      window.__clicks={};window.__trail=[];window.__stop=false;(async()=>{while(!__stop){const all=[...document.querySelectorAll("button,[data-select],[data-view],a[href='#'],input[type=checkbox],select,[data-tab],textarea,input[type=text],input[type=search],input:not([type]),[role=button]")].filter(e=>e.offsetParent!==null&&!e.disabled&&!e.closest(".tb-win-btn"));
      const e=all[Math.floor(rnd()*all.length)];if(e){const n=(e.id?"#"+e.id:"")+" "+Object.entries(e.dataset).slice(0,2).map(([k,v])=>k+"="+String(v).slice(0,20)).join(",")+" «"+(e.innerText||e.value||"").trim().slice(0,24)+"»";__trail.push(n);if(__trail.length>4000)__trail.shift();const k=Object.keys(e.dataset)[0]||e.id;__clicks[k]=(__clicks[k]||0)+1;
      try{if(e.tagName==="SELECT"){e.selectedIndex=Math.floor(rnd()*e.options.length);e.dispatchEvent(new Event("change",{bubbles:true}))}else if(/TEXTAREA/.test(e.tagName)||e.tagName==="INPUT"&&e.type!=="checkbox"){e.focus();e.value=["","ğüşiöç'\\"<b>","../../x","99999999999","a".repeat(3000),"-1","${w.project}"][Math.floor(rnd()*7)];for(const t of ["input","change"])e.dispatchEvent(new Event(t,{bubbles:true}));if(rnd()<.3)e.dispatchEvent(new KeyboardEvent("keydown",{key:"Enter",bubbles:true}))}else e.click?.()}catch(x){__errors.push("click: "+x)}
      if(rnd()<.05)document.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true}))}await new Promise(r=>setTimeout(r,40+rnd()*160))}})();return 1`);
    await inject();
    let reloads = 0; const errs = {}; let last = 0; for (const end = Date.now() + Number(process.env.TRY_MONKEY || 420) * 1000; Date.now() < end;) { await sleep(5000); if (await ev("return !window.__clicks", 20).catch(async (e) => { log("   asked again: " + e.message); return ev("return !window.__clicks", 60); })) { await until("the page again", () => ev(`return typeof state!=="undefined"&&!!state.workspace`)); await xwatch(); await inject(); reloads++; continue; } const e = await ev("if(!window.__clicks)return null;return {errors:__errors.splice(0),trail:__trail.slice(-6),n:Object.values(__clicks).reduce((a,b)=>a+b,0)}", 40).catch(() => null); if (!e) continue; for (const x of e.errors) if (!errs[x]) { errs[x] = 1; if (!/monkey:|main\.Bench/.test(x)) { log("   script error: " + x.slice(0, 300) + "\n      after " + e.trail.join(" > ")); shot("xmonkey-error-" + ++last); } } else errs[x]++; }
    await ev("window.__stop=true;window.__clicks??={};return 1"); log("   page loaded again " + reloads + " times; since then " + await ev("return Object.values(__clicks).reduce((a,b)=>a+b,0)+\" presses on \"+Object.keys(__clicks).length+\" kinds of controls\"")); shot("xmonkey-end"); const real = Object.keys(errs).filter((e) => !/monkey:|main\.Bench/.test(e)); check(!real.length, real.length + " kinds of script errors"); log("   standstill " + Math.round(await ev("return __gap")) + " ms; " + JSON.stringify(before) + " → " + JSON.stringify(await xvitals()));
    const te = await ev(`const m={};for(const t of await api().Tasks())if(t.error)m[t.title+": "+t.error.slice(0,160)]=1;return Object.keys(m)`); log("   failed tasks: " + te.join(" | ").replace(/\n/g, " / ").slice(0, 2500));
  },
  async xmonkey2() { process.env.TRY_SEED = "20"; await scenarios.xmonkey(); },
  async xmonkey3() { process.env.TRY_SEED = "300"; await scenarios.xmonkey(); },
  // A drive that fills up: backups and saved files must fail cleanly and lose nothing.
  async xdisk() {
    const letter = "R:"; let small;
    if (win) { const vhd = join(base, "small.vhdx"), s = join(base, "dp.txt"); writeFileSync(s, `create vdisk file="${vhd}" maximum=80 type=expandable\r\nselect vdisk file="${vhd}"\r\nattach vdisk\r\ncreate partition primary\r\nformat fs=ntfs quick\r\nassign letter=R\r\n`); log("   " + execFileSync("diskpart", ["/s", s], { encoding: "utf8" }).trim().split("\n").pop()); small = letter + "\\"; }
    else { small = join(base, "small"); mkdirSync(small); execFileSync("mount", ["-t", "tmpfs", "-o", "size=60m", "tmpfs", small]); }
    try {
      const w = await xws("disk", join(small, "is")); await close(); await open(w.dir); await xwatch(); await upAll(); docker("exec", w.id("red"), "sh", "-c", "dd if=/dev/urandom of=/data/b bs=1M count=200 2>/dev/null"); const dir = join(small, "yedek"); mkdirSync(dir);
      const r = await ev(`return await api().BackupVolumeNow("${w.project}_data",${JSON.stringify(dir)},true).then(v=>"ok "+JSON.stringify(v),e=>"error "+e)`, 200); const left = readdirSync(dir); log(`   a backup onto a full drive: ${r.slice(0, 300)}; left there: ${left.join(", ") || "nothing"}`); check(/^error/.test(r), "told as good"); check(!left.length, "a cut backup is left: " + left); await sleep(3000); check(w.up() === w.all, "services stay stopped after the failed backup: " + w.up());
      // Filled to the last byte.
      const fill = join(small, "fill"); const { openSync, writeSync, closeSync } = await import("node:fs"); const fd = openSync(fill, "w"); try { for (let n = 1 << 20; n >= 1;) { try { writeSync(fd, Buffer.alloc(n, 1)); } catch { n = n >> 1; } } } catch {} closeSync(fd);
      const yaml = join(w.dir, "rihtim.yaml"), Y = readFileSync(yaml, "utf8"), envp = join(w.dir, ".env"); const big = "# " + "x".repeat(200000);
      const s = await ev(`const c=await api().ReadConfig();return await api().SaveConfig(c.rihtim+"\\n"+${JSON.stringify(big)}+"\\n",c.env||"",state.workspace.root).then(()=>"saved",e=>"error "+e)`); const now = readFileSync(yaml, "utf8"); log(`   saving rihtim.yaml on the full drive: ${s}; it had ${Y.length} characters, has ${now.length}`); check(/^error/.test(s) ? now === Y : now.length > 200000, "rihtim.yaml is damaged by a failed save"); const c = join(w.dir, "docker-compose.yml"), C = readFileSync(c, "utf8");
      const f = await ev(`return await api().SaveFile(${JSON.stringify(c)},${JSON.stringify(C + "\n" + big + "\n")},state.workspace.root).then(()=>"saved",e=>"error "+e)`); log("   saving the compose file: " + f); check(/^error/.test(f) ? readFileSync(c, "utf8") === C : true, "docker-compose.yml is damaged by a failed save"); log("   files there: " + readdirSync(w.dir, { recursive: true }).join(", "));
      await ev("await api().Recreate('api').catch(()=>{});return 1"); await sleep(1000); await idle(); log("   Recreate on a full drive: " + JSON.stringify((await tasks())[0])); await xscreens(""); shot("xdisk-full"); await xstate("full"); rmSync(fill); await sleep(1000); await ev("await api().Up();return 1"); await sleep(1000); await idle(); check(!(await tasks())[0].error && w.up() === w.all, "does not start once there is room: " + (await tasks())[0].error);
    } finally { await close(); if (win) { writeFileSync(join(base, "dp2.txt"), `select vdisk file="${join(base, "small.vhdx")}"\r\ndetach vdisk\r\n`); spawnSync("diskpart", ["/s", join(base, "dp2.txt")]); } else spawnSync("umount", ["-l", small]); }
  },
  // PR 138: Docker over tcp://localhost, as Docker Desktop's "Expose daemon" gives it; the connection cut under the panel.
  async xtcp() {
    const p = await loose(), { connect, createServer: tcp } = await import("node:net"); const socks = new Set(); let cut = false; const srv = tcp((c) => { if (cut) return c.destroy(); const s = connect(win ? "\\\\.\\pipe\\docker_engine" : "/var/run/docker.sock"); for (const x of [c, s]) { socks.add(x); x.on("error", () => {}); x.on("close", () => { socks.delete(x); c.destroy(); s.destroy(); }); } c.pipe(s); s.pipe(c); }); await new Promise((r) => srv.listen(12375, "127.0.0.1", r));
    try {
      await openBare(p.dir); await xwatch(); for (const host of ["tcp://localhost:12375", "tcp://127.0.0.1:12375"]) {
        const c = await ev(`const l=await api().DockerContexts();window.__first??=(await api().ActiveDockerContext()).id;const c=await api().SaveDockerContext({name:"tcp ${host.slice(6)}",type:"tcp",host:"${host}",environment:"local"});await api().SwitchDockerContext(c.id);return c`).catch((e) => ({ error: e.message })); log("   " + host + ": " + JSON.stringify(c).slice(0, 250)); await sleep(5000);
        for (const svc of ["db", "pg"]) { const r = await ev(`return await api().OpenExplorer("${p.id(svc)}").then(s=>"ok "+JSON.stringify(s),e=>"error "+e)`, 240); log(`     datacc on ${svc}: ${r.slice(0, 260)}`); check(/^ok/.test(r), `datacc does not open over ${host}: ${r}`); if (/^ok/.test(r)) { const s = await until("the panel", () => ev(`const s=(await api().ExplorerSessions()).find(s=>s.id===${JSON.stringify(JSON.parse(r.slice(3)).id)});return s&&["ready","login","error"].includes(s.phase)&&s`), 120).catch((e) => ({ phase: e.message })); log("     " + s.phase + " " + (s.error || "")); check(s.phase === "ready", `datacc over ${host}: ${s.phase} ${s.error}`); if (s.url) { const g = await until("its page", async () => { const x = await get(s.url); return /^200/.test(x) && x; }, 60).catch((e) => e.message); log("     its page: " + g.replace(/\s+/g, " ").slice(0, 80)); } await ev(`await api().CloseExplorer(${JSON.stringify(JSON.parse(r.slice(3)).id)});return 1`); } }
      }
      cut = true; for (const s of socks) s.destroy(); const b = await until("the banner or an error", () => ev(`return api().DockerContainers().then(()=>"",e=>String(e))`), 40).catch((e) => e.message); log("   the connection cut: " + b); await sleep(4000); shot("xtcp-cut"); cut = false; await until("the containers again", () => ev(`return api().DockerContainers().then(l=>l.length,()=>0)`), 40).then((n) => log("   back: " + n + " containers"), (e) => check(false, e.message)); await ev("await api().SwitchDockerContext(__first);return 1"); await xstate("at the end");
    } finally { for (const s of socks) s.destroy(); srv.close(); }
  },
  // --- v0.42.0 -----------------------------------------------------------------------------------------
  // No workspace is open: a project of plain docker compose and a docker run, found, used and adopted.
  async free() {
    const p = await loose(); await openBare(p.dir);
    const side = await until("the containers in the sidebar", () => ev(`const t=document.querySelector("#services").innerText;return t.includes(${JSON.stringify(p.project)})&&t`), 90);
    log("   sidebar: " + side.split("\n").filter(Boolean).join(" | ").slice(0, 300)); await sleep(4000); shot("free-1-start");
    const page = async (svc) => { await click(`[data-en-open^="${p.id(svc).slice(0, 12)}"]`); await until("the page of " + svc, () => ev(`return state.view==="container"&&document.querySelector("#en-head h1")?.innerText`)); };
    await page("kutu"); await until("its log", () => ev(`return /satir-ığüşöç/.test(document.querySelector("#en-body").innerText)`), 30); shot("free-2-log");
    for (const t of ["overview", "env", "mounts", "ports", "labels"]) { await click(`[data-en-tab=${t}]`); await until(t, () => ev(`return document.querySelector("#en-body").innerText.trim().length>20&&!document.querySelector("#en-body .spinner")`), 20); shot("free-3-" + t); }
    await click("[data-en-tab=terminal]"); await until("the terminal", () => ev(`const s=T.sessions.at(-1);return s&&s.id&&s.status!=="ended"`)); await sleep(1500);
    await ev(`await api().TerminalInput(T.sessions.at(-1).id,"echo cevap-$((6*7))\\r");return 1`);
    await until("the terminal's answer", () => ev(`const b=T.sessions.at(-1).term.buffer.active;let t="";for(let i=0;i<b.length;i++)t+=(b.getLine(i)?.translateToString(true)||"")+"\\n";return /^cevap-42/m.test(t)`), 20); shot("free-4-terminal");
    const state = (svc) => docker("inspect", "-f", "{{.State.Status}}", p.id(svc)).stdout.trim();
    for (const [act, want] of [["stop", "exited"], ["start", "running"]]) { await until(act, () => click(`.en-row [data-dk-act=${act}][data-id^="${p.id("kutu").slice(0, 12)}"]`), 30); await until("it to be " + want, () => state("kutu") === want, 40); log(`   ${act} from the sidebar: ${state("kutu")}`); }
    await click(`[data-en-project="${p.project}"]`); await until("the project's page", () => ev(`return document.querySelectorAll("#en-list tr").length>=3`), 20); shot("free-5-project");
    const folder = await ev(`return enSource(${JSON.stringify(p.project)})`); log("   its folder: " + JSON.stringify(folder));
    await click(`#en-head [data-en-adopt="${p.project}"]`); await until("the import screen's plan", () => ev(`const b=document.querySelector("[data-imp-apply]");return b&&!b.disabled&&state.imp.plan`), 60); await sleep(1000); shot("free-6-adopt");
    const before = p.id("db"); docker("exec", before, "redis-cli", "set", "kayit", "duruyor"); docker("exec", before, "redis-cli", "save");
    await click("[data-imp-apply]"); await until("the workspace to open", () => ev(`return state.workspace&&state.workspace.root&&state.workspace.project`), 90);
    must(existsSync(join(p.dir, "rihtim.yaml")), "no rihtim.yaml in its folder"); must(p.id("db") === before, "its containers were touched by the adoption");
    log("   adopted; the containers are the same"); await sleep(3000); shot("free-7-workspace");
    await upAll(); const t = (await tasks()).sort((a, b) => b.id - a.id)[0]; must(!(await tasks()).some((x) => x.error), "start: " + JSON.stringify(t));
    must(docker("exec", p.id("db"), "redis-cli", "get", "kayit").stdout.trim() === "duruyor", "the data is gone"); log("   started as a workspace, the data is there"); shot("free-8-started");
  },
  async account() {
    const p = await loose(); await openBare(p.dir); const reg = "try-registry"; docker("rm", "-f", reg);
    const auth = join(base, "auth"); mkdirSync(auth); writeFileSync(join(auth, "htpasswd"), "deneme:$2y$05$j2uKiYHNcLJnRQ6wbzSISe46P3yBVuq0xX2n/zcVN1htaunJb3xy.\n");
    fetchImage("registry:2"); const run = docker("run", "-d", "--name", reg, "-p", "127.0.0.1:5055:5000", "-v", auth + ":/auth", "-e", "REGISTRY_AUTH=htpasswd", "-e", "REGISTRY_AUTH_HTPASSWD_REALM=x", "-e", "REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd", "registry:2"); must(!run.status, run.stderr);
    try {
      const host = "localhost:5055"; await until("the registry", async () => /^401/.test(await get(`http://${host}/v2/`)), 40);
      const name = () => ev(`const b=document.querySelector("[data-sr-account]");return b.innerText.trim().replace(/\\s+/g," ")+" ("+b.title.replace(/\\n/g,", ")+")"`);
      await click("[data-view=docker]"); await until("the account button", () => ev(`const b=document.querySelector("[data-sr-account]");return b&&!b.disabled`), 40); log("   the button: " + await name()); shot("account-1");
      const form = async (password) => { await ev(`document.querySelector("#mk-f-password").value=${JSON.stringify(password)};document.querySelector("#mk-f-user").value="deneme";const s=document.querySelector("#mk-f-server");if(s)s.value="${host}";return 1`); await click("#mk-ok"); };
      await click("[data-sr-account]"); await sleep(400); shot("account-2-menu"); await click("#mk-menu [data-sr-add]"); await until("the form", () => ev(`return !!document.querySelector("#mk-f-password")`));
      await form("yanlis"); const no = await until("the wrong password to be refused", () => ev(`const n=document.querySelector("#mk-error");return n&&!n.classList.contains("hidden")&&n.innerText`), 60); log("   wrong password: " + no); shot("account-3-wrong");
      await form("deneme-parola"); await until("the form to close", () => ev(`return !document.querySelector("#mk-modal")`), 60);
      await until("the name on the button", async () => /deneme/.test(await name()), 30); log("   signed in: " + await name()); shot("account-4-in");
      docker("tag", "redis:7-alpine", host + "/deneme:1"); const push = () => docker("push", host + "/deneme:1"); let r = push(); must(!r.status, "docker does not have the login: " + r.stderr);
      await click("[data-sr-account]"); await sleep(400); shot("account-5-menu-in"); await click(`#mk-menu [data-sr-logout="${host}"]`); await until("the question", () => click(".cf-modal [data-cf=yes]"), 10);
      await until("the name to go", async () => !/deneme/.test(await name()), 40); log("   signed out: " + await name()); r = push(); must(r.status !== 0, "docker still has the login"); log("   docker push then: " + (r.stderr || r.stdout).trim().split("\n").pop()); shot("account-6-out");
    } finally { docker("logout", "localhost:5055"); docker("rm", "-f", "-v", reg); docker("rmi", "localhost:5055/deneme:1"); }
  },
  // PR 134: a panel stays open behind another container's page, as it was left.
  async panels() {
    const p = await loose(); await openBare(p.dir); const sid = (svc) => p.id(svc).slice(0, 12);
    const page = async (svc) => { await until("the row of " + svc, () => click(`.en-row [data-en-open^="${sid(svc)}"]`), 60); await until("the page of " + svc, () => ev(`return state.view==="container"&&EN.sel.id.startsWith("${sid(svc)}")`)); };
    const shown = () => ev(`const s=panelShown();const f=[...document.querySelectorAll("#explorer iframe")].filter(f=>f.offsetParent!==null);return {panel:s?s.target:"",visible:f.length,frames:document.querySelectorAll("#explorer iframe").length,open:panelList().length}`);
    const want = async (what, w) => { const s = await until(what, async () => { const s = await shown(); return Object.entries(w).every(([k, v]) => k === "panel" ? s.panel.includes(v) && !!s.panel === !!v : s[k] === v) && s; }, 40); log(`   ${what}: ${JSON.stringify(s)}`); };
    const start = async (svc) => { await page(svc); await until("Open datacc on " + svc, () => click(`#en-head [data-xp-open^="${sid(svc)}"]`), 40); await until("the panel of " + svc, () => ev(`const s=Object.values(XP.sessions).find(s=>s.targetId.startsWith("${sid(svc)}"));if(s?.phase==="error")throw Error(s.error);return s?.phase==="ready"`), 120); };
    await start("db"); await want("datacc on db", { panel: "db", visible: 1, open: 1 }); await sleep(4000); shot("panels-1-db");
    // A reload would lose what was typed there: every load is counted.
    await ev(`window.__loads=0;document.querySelector("#explorer iframe").addEventListener("load",()=>__loads++);return 1`);
    await page("kutu"); await want("another container's page is in front", { panel: "", visible: 0, frames: 1, open: 1 }); await until("its log", () => ev(`return /satir-/.test(document.querySelector("#en-body").innerText)`), 30); await sleep(800); shot("panels-2-behind");
    const marks = () => ev(`return {bar:document.querySelector("#panels").innerText.trim(),side:[...document.querySelectorAll("#services .en-row")].filter(r=>r.querySelector("[data-panel-go]")).map(r=>r.innerText.trim().split("\\n")[0])}`);
    log("   marked: " + JSON.stringify(await marks())); must((await marks()).side.join() === "db", "the mark in the sidebar");
    await page("db"); await want("back on db", { panel: "db", visible: 1 }); must(await ev("return __loads") === 0, "the panel was loaded again");
    await start("pg"); await want("a second one", { panel: "pg", visible: 1, frames: 2, open: 2 }); await sleep(4000); await click("[data-view=docker]"); await want("Docker's screen", { panel: "", visible: 0, open: 2 });
    await click("#panels [data-panels]"); await sleep(500); shot("panels-3-list"); await ev(`const b=[...document.querySelectorAll("#panels [data-panel-go]")].find(b=>b.innerText.includes("db"));if(!b)throw Error("db is not in the list");b.click();return 1`);
    await want("db from the list", { panel: "db", visible: 1 }); must(await ev("return __loads") === 0, "the panel was loaded again");
    const helpers = () => docker("ps", "-q", "--filter", "label=com.rihtim.explorer.target=" + p.id("db")).stdout.trim(); must(helpers(), "no helper runs");
    await click("#explorer .xp-bar [data-panel-close], #explorer .xp-bar [data-xp-close], #en-tabs [data-panel-close]"); await want("db closed, pg goes on", { panel: "", visible: 0, frames: 1, open: 1 }); await until("db's helper to go", () => !helpers(), 30); shot("panels-4-closed");
  },
  // Only the images made here are ticked: the others on the machine stay.
  async clean() {
    const p = await loose(), tag = "try-clean-" + Date.now().toString(36), dir = join(base, "clean"); mkdirSync(dir);
    const make = (n) => { writeFileSync(join(dir, "Dockerfile"), `FROM redis:7-alpine\nRUN head -c 30000000 /dev/urandom > /f && echo ${tag}${n}\n`); const b = docker("build", "-q", "-t", `${tag}:${n}`, dir); must(!b.status, b.stderr); };
    make("a"); make("b"); make("c"); const used = docker("run", "-d", "--name", tag, `${tag}:c`, "sleep", "3600"); must(!used.status, used.stderr);
    try {
      await openBare(p.dir); await click("[data-view=docker]"); await click(".tabs [data-dk-tab=overview]");
      await until("the clean-up button of images", () => ev(`const b=document.querySelector('[data-dk-prune="images-all"]');b?.scrollIntoView({block:"center"});return !!b`), 90); await sleep(500); shot("clean-1-disk");
      await click('[data-dk-prune="images-all"]'); const rows = await until("the list", () => ev(`const r=[...document.querySelectorAll("[data-pv-pick]")].map(i=>({name:i.parentElement.innerText.replace(/\\s+/g," ").trim(),on:i.checked}));return r.length&&r`), 60);
      const mine = rows.filter((r) => r.name.includes(tag)); log(`   ${rows.length} unused listed, ticked by themselves: ${rows.filter((r) => r.on).length}; mine: ${mine.map((r) => r.name).join(", ")}`); must(mine.length === 2 && !mine.some((r) => r.on || r.name.includes(tag + ":c")), "wrong list");
      for (const n of ["a", "b"]) await ev(`const i=[...document.querySelectorAll("[data-pv-pick]")].find(i=>i.parentElement.innerText.includes("${tag}:${n}"));i.click();return 1`);
      await ev(`for(const i of [...document.querySelectorAll("[data-pv-pick]:checked")])if(!i.parentElement.innerText.includes("${tag}"))i.click();return 1`); shot("clean-2-picked");
      docker("run", "-d", "--name", tag + "-late", `${tag}:b`, "sleep", "3600"); // taken into use after the list was read
      await click("[data-pv=go]"); const said = await until("what became of them", async () => (await toasts()).find((t) => /stayed|kaldı/.test(t)), 120); log("   " + said); shot("clean-3-done");
      const has = (n) => docker("image", "inspect", `${tag}:${n}`).status === 0; must(!has("a") && has("b") && has("c"), `left: a ${has("a")}, b ${has("b")}, c ${has("c")}`);
    } finally { docker("rm", "-f", tag, tag + "-late"); for (const n of ["a", "b", "c"]) docker("rmi", "-f", `${tag}:${n}`); }
  },
  // datacc from inside the app: no image, none to be pulled; then another version, which stays.
  async datacc() {
    const p = await loose(), images = () => docker("images", "getccapps/datacc", "--format", "{{.Tag}}").stdout.trim().split("\n").filter(Boolean);
    const forget = () => { for (const h of docker("ps", "-aq", "--filter", "ancestor=getccapps/datacc").stdout.trim().split("\n").filter(Boolean)) docker("rm", "-f", h); const ids = docker("images", "-q", "getccapps/datacc").stdout.trim().split(/\s+/).filter(Boolean); if (ids.length) docker("rmi", "-f", ...new Set(ids)); must(!images().length, "an image stayed: " + images()); };
    const embedded = JSON.parse(readFileSync("internal/explorer/dataccimage/datacc.json", "utf8")).version;
    // What Docker did with images meanwhile: a pull would show here.
    const watch = () => { const ev = spawn("docker", ["events", "--filter", "type=image", "--format", "{{.Action}}"], { windowsHide: true }); let t = ""; ev.stdout.on("data", (d) => (t += d)); return () => { ev.kill(); return t.trim().split(/\s+/).join(" "); }; };
    const go = async (svc, want, n) => {
      await click("[data-view=docker]"); await click(".tabs [data-dk-tab=containers]"); await until("its button: " + svc, () => click(`[data-xp-open^="${p.id(svc).slice(0, 12)}"]`), 60);
      const t0 = Date.now(), s = await until("the panel of " + svc, () => ev(`const s=XP.sessions[XP.active];return s&&["ready","login","error"].includes(s.phase)&&{phase:s.phase,error:s.error}`), 240), took = ((Date.now() - t0) / 1000).toFixed(1); must(s.phase === "ready", s.phase + " " + s.error);
      const helper = docker("ps", "-q", "--filter", "label=com.rihtim.explorer.target=" + p.id(svc)).stdout.trim().split(/\s+/)[0], v = docker("inspect", "-f", '{{index .Config.Labels "org.opencontainers.image.version"}}', helper).stdout.trim();
      log(`   ${svc}: datacc ${v} ready in ${took} s`); await sleep(6000); shot(`datacc-${n}-${svc}`); must(v === want, `version ${v}, not ${want}`); await ev(`const x=typeof panelClose==="function"?panelClose:closeExplorer;Object.keys(XP.sessions).forEach((i)=>x(i));return 1`); await sleep(1500);
    };
    forget(); await openBare(p.dir); let done = watch();
    await go("db", embedded, 1); await go("pg", embedded, 2); const did = done(); log("   Docker's image events: " + did); must(!/pull/.test(did), "it was pulled");
    const screen = async () => { await ev(`TL.tool="images";state.view="tools";render();xpLoadImages();return 1`); await until("the image's row", () => ev(`return !XI.versions&&(document.querySelector("[data-xp-versions]")?.click(),0)||!!document.querySelector(".xp-version")`), 60); };
    await screen(); await sleep(1000); shot("datacc-3-versions"); log("   versions listed: " + await ev(`return [...document.querySelectorAll(".xp-version")].map(r=>r.innerText.replace(/\\s+/g," ")).join(" | ")`));
    const other = "0.13.0"; await click(`[data-xp-use="${other}"]`); await until("the version to change", () => ev(`return XI.list?.[0]?.version==="${other}"&&!Object.keys(XI.busy).length`), 240); shot("datacc-4-chosen");
    await go("db", other, 5); await close(); forget(); await openBare(p.dir, true); done = watch(); await go("db", other, 6); const again = done(); log("   after its image was removed and the app started again: " + again); must(!/pull/.test(again), "it was pulled");
    await screen(); await click("[data-xp-pull]"); await until("the update", () => ev(`return XI.list?.[0]?.version!=="${other}"&&!Object.keys(XI.busy).length&&XI.list[0].version`), 300); const now = await ev("return XI.list[0].version"); log("   updated to " + now); await go("db", now, 7);
  },
  async live() {
    const dir = join(base, "live"), project = "try-live-" + Date.now().toString(36); roots.live = { dir, project }; mkdirSync(dir);
    writeFileSync(join(dir, "Dockerfile"), "FROM redis:7-alpine AS b\nRUN sleep 4; echo a" + project + "\nFROM redis:7-alpine\nCOPY --from=b /etc/passwd /p\nRUN sleep 3; echo b" + project + "\nCMD [\"sleep\",\"3600\"]\n");
    const yml = (exit) => writeFileSync(join(dir, "docker-compose.yml"), `services:
  db:
    image: redis:7-alpine
    healthcheck: {test: ["CMD", "redis-cli", "ping"], interval: 5s, retries: 9}
  mig:
    image: redis:7-alpine
    command: ["sh", "-c", "echo tablo eksik; sleep 2; exit ${exit}"]
    depends_on: {db: {condition: service_healthy}}
  api:
    build: .
    container_name: ${project}_api
    depends_on: {mig: {condition: service_completed_successfully}}
  web:
    image: nginx:1.27.3-alpine
`);
    yml(4); const narrow = Number(process.env.TRY_WIDTH || 0);
    writeFileSync(join(dir, "rihtim.yaml"), `project: ${project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
    await close(); docker("rmi", "-f", "nginx:1.27.3-alpine");
    await open(dir);
    await ev(`localStorage.setItem("rihtim.lang","tr");setTimeout(()=>location.reload(),50);return 1`); await sleep(12000);
    await until("the window again", () => ev(`return typeof state!=="undefined" && state.workspace && state.workspace.project`), 60);
    if (narrow) { await ev(`${mac ? "" : "window.runtime.WindowUnmaximise();"}window.runtime.WindowSetSize(${narrow},700);return 1`); await sleep(1500); log("   the page is " + await ev(`return innerWidth+" x "+innerHeight+", device pixels "+devicePixelRatio`)); }
    // Nothing wider than its place: of the page, the list, its rows and cells (a cut name or state shows its dots).
    const wide = () => ev(`const o=[];const c=e=>{if(e&&e.scrollWidth>e.clientWidth+1)o.push((e.className||e.tagName)+" "+e.scrollWidth+">"+e.clientWidth)};c(document.documentElement);document.querySelectorAll(".lt,.lt-sc,.lt-ph,.lt-row,.lt-now").forEach(c);const s=document.querySelector(".lt-sc");for(const r of document.querySelectorAll(".lt-row")){const b=r.getBoundingClientRect(),v=[...r.children].filter(x=>getComputedStyle(x).display!=="none").map(x=>x.getBoundingClientRect());for(let i=0;i<v.length;i++){if(v[i].right>b.right+1)o.push("cell out of its row");if(i&&v[i].left<v[i-1].right-1)o.push("cells on each other")}const st=r.querySelector(".s");if(st&&st.clientWidth<60)o.push("state only "+st.clientWidth+" px")}return [...new Set(o)].join("; ")`);
    const seen = () => ev(`return [...document.querySelectorAll(".lt-now,.lt-ph>button,.lt-row,.lt-rows .lt-err,.jobbar-line")].map(e=>e.innerText.replace(/\\s+/g," ").trim()).join(" | ")`);
    const watch = async (name) => { await ev(`document.querySelectorAll("#toasts .toast.error").forEach(t=>{if(performance.now()-(t.__at||0)>0&&${name !== "fail"})t.remove()});return 1`); const was = new Set(); let n = 0; await until("the task to run", async () => (await tasks()).some((t) => t.running), 20).catch(() => {}); const end = Date.now() + 200000;
      for (;;) { const on = (await tasks()).some((t) => t.running), text = await seen(), key = await ev(`return document.querySelector(".lt-now .big")?.innerText`);
        if (!was.has(key)) { was.add(key); log("   " + text); shot(`live-${name}-${n++}`); }
        if (!on || Date.now() > end) break; await sleep(200); }
      const over = await wide(); if (over) throw Error("too wide: " + over); await sleep(2800); const n2 = (await toasts()).filter((t) => /error|mig stopped/.test(t)).length; if (n2 !== (name === "fail" ? 1 : 0)) throw Error(n2 + " error toasts: " + JSON.stringify(await toasts())); log("   nothing too wide; error toasts: " + n2); await sleep(1200); log("   END " + await seen()); log("   toasts: " + JSON.stringify(await toasts())); shot(`live-${name}-end`); };
    await click('[data-action="up"]'); await sleep(300); await watch("fail");
    if (!/mig başlayamadı/.test(await seen()) || !/tablo eksik/.test(await seen())) throw Error("the failure is not told");
    yml(0); await sleep(1500);
    await click('#main [data-action="up"]'); await sleep(300); await watch("ok");
    if (!/Yığın çalışıyor/.test(await seen())) throw Error("the end is not told");
    await click("[data-live-raw]"); await sleep(400); shot("live-raw");
    await click('[data-action="down"]'); await sleep(700); await ev(`document.querySelector("[data-cf=yes]")?.click();return 1`); await sleep(300); await watch("stop");
  },
  async cancel() {
    await open(roots.slow.dir);
    await click('[data-action="up"]');
    const seen = await until("compose and its build to run", () => { const p = programs(roots.slow.project).concat(programs("buildx")); return p.length >= 2 && /sleep|building/.test(docker("ps").stdout + "building") && p; }, 60);
    await until("the build step", () => ev(`return (await api().TaskOutput((await api().Tasks())[0].id)).includes("building-")`), 120);
    log("   running before the cancel:\n      " + [...new Set(programs(roots.slow.project).concat(programs("buildx")))].join("\n      "));
    shot("cancel-1-running");
    const t0 = Date.now();
    await until("the Cancel button", () => click("#jobbar [data-cancel]"), 10);
    await until("the task to end", async () => !(await tasks()).some((t) => t.running), 30);
    log(`   the task ended ${Date.now() - t0} ms after the click: ${JSON.stringify((await tasks())[0])}`);
    await sleep(1500);
    const left = [...new Set(programs(roots.slow.project).concat(programs("buildx")))];
    shot("cancel-2-after");
    if (left.length) throw Error("still running:\n" + left.join("\n"));
    log("   no docker program of it is left");
    await click('[data-action="up"]');
    await until("a second start after the cancel", async () => (await tasks()).filter((t) => t.running).length === 1, 10);
    await click("#jobbar [data-cancel]").catch(() => sleep(1500).then(() => click("#jobbar [data-cancel]")));
    await until("the second to end", async () => !(await tasks()).some((t) => t.running), 30);
  },
  async port() {
    const holder = await hold80();
    try {
      await open(roots.demo.dir);
      const clashes = await ev(`return await api().CheckStart()`);
      log("   CheckStart: " + JSON.stringify(clashes));
      await click('[data-action="up"]');
      const t = await until("the toast", async () => (await toasts()).find((x) => x.includes("8080")), 20);
      log("   toast: " + t);
      shot("port-1-toast");
      if (await ev(`return !!document.querySelector(".sw-ports")`)) throw Error("it asked instead of only telling");
      await idle();
      const last = (await tasks())[0]; if (last.error) throw Error(last.error);
      await until("the api on 8080", async () => (await get("http://127.0.0.1:8080/api")) === "200 api", 60);
      log("   http://127.0.0.1:8080/api answers; the window's links: " + await links());
      shot("port-2-on-8080");
    } finally { await holder.stop(); }
    const t80 = Date.now();
    await until("port 80 to be free", async () => { const s = await listen(80, "x").catch(() => null); if (s) await s.stop(); return s; }, 60);
    log(`   the program is gone; port 80 can be taken after ${((Date.now() - t80) / 1000).toFixed(1)} s`);
    if (win) log("   netstat: " + (execSync("netstat -ano -p TCP").toString().split("\n").filter((l) => /:80\s/.test(l)).map((l) => l.trim()).join(" | ") || "nothing on 80"));
    log("   'Start all' while everything runs: " + JSON.stringify(await ev(`const b=document.querySelector('[data-action="up"]');return {text:b.innerText.trim(),disabled:b.disabled}`)));
    await click('[data-action="down"]'); await sleep(700); await ev(`document.querySelector("[data-cf=yes]")?.click();return 1`); await sleep(700); await idle();
    await click('[data-action="up"]:not(:disabled)'); await sleep(1000); await idle();
    await until("the api back on 80", async () => (await get("http://127.0.0.1:80/api")) === "200 api", 60);
    log("   80 free, started again: it answers on 80, and on 8080: " + await get("http://127.0.0.1:8080/api") + "; links: " + await links());
    shot("port-3-back-on-80");
  },
  async studio() {
    if (!app) await open(roots.demo.dir);
    if (!running("api")) { await click('[data-action="up"]'); await sleep(1000); await idle(); }
    const at = (await get("http://127.0.0.1:80/api")) === "200 api" ? 80 : 8080;
    const gw = async (p) => get(`http://127.0.0.1:${at}` + p);
    await click("[data-view=extensions]");
    await until("Studio's button", () => click("#open-studio:not(:disabled)"));
    await until("its window", () => click("#traffic-studio [data-tools]"));
    await until("the routes", () => click("#studio-tools [data-add]"));
    await ev(`const set=(n,v)=>{const i=document.querySelector('#studio-tools [data-rule="0"] [name='+n+']');i.value=v;for(const t of ["input","change"])i.dispatchEvent(new Event(t,{bubbles:true}))};set("Name","ui");set("Path","/ui");return true`);
    await click("#studio-tools [data-apply]");
    await until("the route applied", async () => { await ev(`document.querySelector("#studio-tools [data-cf=yes]")?.click();return 1`); return (await gw("/ui")) === "200 api"; }, 90);
    log("   Studio's message: " + await ev(`return document.querySelector("#studio-tools .studio-message").textContent`) + "; /ui → api's container");
    shot("studio-1-applied");
    const ide = await listen(13000, "IDE");
    let t0 = Date.now();
    await until("the container to stop for the IDE", () => !running("api"), 60);
    log(`   IDE opens 13000: the container stops in ${((Date.now() - t0) / 1000).toFixed(1)} s`);
    await until("Studio's route and the service's own to the IDE", async () => (await gw("/ui")) === "200 IDE" && (await gw("/api")) === "200 IDE", 30);
    log("   /ui and /api → IDE");
    for (const end = Date.now() + 8000; Date.now() < end; await sleep(400)) if (running("api")) throw Error("the container runs beside the IDE");
    shot("studio-2-ide");
    await ide.stop(); t0 = Date.now();
    await until("the container to come back", () => running("api"), 150);
    log(`   IDE closes: the container is back in ${((Date.now() - t0) / 1000).toFixed(1)} s`);
    await until("the routes to the container", async () => (await gw("/ui")) === "200 api" && (await gw("/api")) === "200 api", 30);
    shot("studio-3-back");
    await ev(`document.querySelector("#studio-tools [data-close]")?.click();document.querySelector("#traffic-studio [data-close]")?.click();return 1`);
  },
  async kafka(given = "") {
    if (!app) await open(roots.demo.dir);
    if (!running("kafka")) { await click('[data-action="up"]'); await sleep(1000); await idle(); }
    const name = given || docker("ps", "--format", "{{.Names}}", "--filter", `label=com.docker.compose.project=${roots.demo.project}`, "--filter", "label=com.docker.compose.service=kafka").stdout.trim();
    const sh = (c) => docker("exec", name, "bash", "-c", c);
    await until("the broker", () => sh("/opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 --create --if-not-exists --topic siparisler").status === 0, mac ? 300 : 60);
    sh(`for i in $(seq 1 25); do echo "k$i:{\\"siparis\\":$i,\\"sehir\\":\\"İzmir\\"}"; done | /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server localhost:9092 --topic siparisler --property parse.key=true --property key.separator=:`);
    await click("[data-view=docker]");
    await until("the containers", () => click(".tabs [data-dk-tab=containers]"));
    await until("its button in the container list", () => click(`[data-xp-open^="${docker("inspect", "-f", "{{.Id}}", name).stdout.trim().slice(0, 12)}"][data-xp-kafka]`), 30);
    const t0 = Date.now();
    const s = await until("Rıhtım Kafka", async () => { const s = await ev(`const s=XP.sessions[XP.active];return s&&{phase:s.phase,error:s.error,text:s.text,url:s.url}`); if (s?.error) throw Error(s.error); return s?.phase === "ready" && s; }, 90);
    log(`   ready in ${((Date.now() - t0) / 1000).toFixed(1)} s`);
    const msg = await until("the page in the frame to speak", () => ev(`return __msgs.splice(0).find(m=>m.includes("kafka-load"))`), 30);
    log("   the page in the frame runs and read the cluster: " + msg);
    await sleep(3000); shot("kafka-1-open");
    const frame = await ev(`const f=document.querySelector("#explorer iframe").getBoundingClientRect();return {w:Math.round(f.width),h:Math.round(f.height)}`);
    log("   frame " + JSON.stringify(frame));
    try {
      const at = await ev(`const f=document.querySelector("#explorer iframe").getBoundingClientRect();return {x:Math.round(${mac?0:"window.screenX"}+f.left+45),y:Math.round(${mac?0:"window.screenY+(outerHeight-innerHeight)"}+f.top+103)}`);
      mouse(at.x, at.y); await sleep(4000); shot("kafka-2-messages" + (given && "-default")); log("   clicked the topic at " + JSON.stringify(at) + ": see the screenshot");
    } catch (e) { log("   (no mouse: " + String(e.message).split("\n")[0] + ")"); }
    await ev(`const x=typeof panelClose==="function"?panelClose:closeExplorer;Object.keys(XP.sessions).forEach((i)=>x(i));return 1`); await sleep(2500);
    log("   its helper after closing: " + (docker("ps", "-q", "--filter", "label=rihtim.helper=explorer").stdout.trim() || "gone"));
  },
  async cert() {
    if (!app) await open(roots.demo.dir);
    const dir = join(base, "sertifikalar"); mkdirSync(dir, { recursive: true });
    await click("[data-view=tools]");
    await until("the generator", () => ev(`document.querySelector("[data-tl-tool]")?.click();return !!document.querySelector('[data-tl="new-root"]')`));
    await click('[data-tl="new-root"]');
    await ev(`const f=document.querySelector("#mk-modal form");const i=f.querySelector("input");i.value="Deneme Kök CA";i.dispatchEvent(new Event("input",{bubbles:true}));f.querySelector("#mk-ok").click();return 1`);
    await until("the root", () => ev(`return !!document.querySelector('[data-tl="save-root"]') && !document.querySelector("#mk-modal")`), 60);
    shot("cert-1-made");
    await click('[data-tl="save-root"]');
    await pickFolder(dir, "cert-2");
    const saved = await until("the saved files", () => { const f = readdirSync(dir); return f.length === 2 && f; }, 15);
    log("   saved through the system's dialog: " + saved.join(", ") + "; the screen: " + await ev(`return TL.newRoot.saved.cert`));
    shot("cert-3-saved");
    await ev(`const i=document.querySelector('[data-tl-f="cn"]');i.value="api.local";i.dispatchEvent(new Event("input",{bubbles:true}));document.querySelector('[data-tl="generate"]').click();return 1`);
    const cert = await until("a certificate signed by it", () => ev(`return TL.result&&TL.result.cert`), 60);
    const { X509Certificate, createPrivateKey } = await import("node:crypto");
    const root = new X509Certificate(readFileSync(join(dir, saved.find((f) => f.endsWith(".crt"))))), leaf = new X509Certificate(cert);
    const key = createPrivateKey(readFileSync(join(dir, saved.find((f) => f.endsWith(".key")))));
    if (!root.ca || !root.checkPrivateKey(key) || !leaf.verify(root.publicKey) || !leaf.checkIssued(root)) throw Error("the pair does not fit");
    log("   the saved root is a CA, its key fits, and it signed: " + leaf.subject.replace(/\n/g, ", "));
  },
  // A broker with no setting at all: it advertises localhost.
  async kafkadefault() {
    if (!app) await open(roots.demo.dir);
    docker("rm", "-f", "try-kafka-default"); const r = docker("run", "-d", "--name", "try-kafka-default", "apache/kafka:3.9.1"); if (r.status) throw Error(r.stderr);
    try { await scenarios.kafka("try-kafka-default"); } finally { docker("rm", "-f", "try-kafka-default"); }
  },
  // NATS Studio: connects, backs a stream up to a file and brings it back, through the system's dialogs.
  async nats() {
    if (!app) await open(roots.demo.dir);
    const dir = join(base, "yedek"), name = "try-nats"; mkdirSync(dir, { recursive: true });
    docker("rm", "-f", name); const run = docker("run", "-d", "--name", name, "-p", "127.0.0.1:14222:4222", "nats:2.11-alpine", "-js"); if (run.status) throw Error(run.stderr);
    const cli = (...a) => docker("run", "--rm", "--network", "container:" + name, "natsio/nats-box:latest", "nats", ...a);
    try {
      await until("the server", () => cli("stream", "add", "SIPARIS", "--subjects=siparis.>", "--defaults").status === 0, 30);
      cli("pub", "siparis.yeni", "siparis {{Count}} İzmir", "--count=20");
      const op = async (id, fields) => {
        await until("the operation " + id, () => ev(`for(const t of document.querySelectorAll("[data-ns-tab]")){t.click();const b=document.querySelector('[data-ns-op="${id}"]');if(b){b.click();return true}}`));
        await ev(`const f=document.querySelector(".ns-op form");for(const [k,v] of Object.entries(${JSON.stringify(fields)}))if(f.elements.namedItem(k))f.elements.namedItem(k).value=v;f.requestSubmit();return 1`);
      };
      const said = () => ev(`return document.querySelector(".ns-feedback")?.innerText.replace(/\\s+/g," ").slice(0,300)||""`);
      const confirm = () => ev(`const p=document.querySelector("[data-ns-plan]");if(!p)return false;const i=p.querySelector("input");i.value=p.querySelector("code").textContent;i.dispatchEvent(new Event("input",{bubbles:true}));p.requestSubmit();return true`);
      await click("[data-view=extensions]"); await until("NATS Studio's button", () => click("[data-view=nats]"));
      await until("its form", () => ev(`const f=document.querySelector(".ns-connect");if(!f)return false;f.elements.port.value="14222";f.elements.port.dispatchEvent(new Event("input",{bubbles:true}));f.elements.write.checked=true;f.requestSubmit();return true`));
      await until("the stream in the list", async () => (await ev(`return document.querySelector(".ns-content").innerText`)).includes("SIPARIS"), 30);
      log("   connected, SIPARIS is listed"); shot("nats-1-connected");
      await op("snapshot", { stream: "SIPARIS" });
      await pickFolder(dir, "nats-2-save", "stream.rnats");
      const file = await until("the backup file", () => readdirSync(dir).find((f) => f.endsWith(".rnats")), 20);
      await sleep(1500); log("   backed up to " + file + " (" + readFileSync(join(dir, file)).length + " B): " + await said()); shot("nats-3-saved");
      if (cli("stream", "rm", "SIPARIS", "-f").status) throw Error("the stream could not be removed for the test");
      await op("restore", { stream: "SIPARIS" });
      await pickFolder(dir, "nats-4-open", file);
      const back = await until("the stream to be back", async () => { await confirm(); const i = cli("stream", "info", "SIPARIS", "-j"); return i.status === 0 && JSON.parse(i.stdout).state.messages; }, 40);
      log(`   restored: ${back} messages, the last: ` + cli("stream", "get", "SIPARIS", "20").stdout.trim().split("\n").at(-1) + " · " + await said()); shot("nats-5-restored");
      if (back !== 20) throw Error("20 messages were backed up");
    } catch (e) { log("   the page says: " + await ev(`return (document.querySelector(".ns-feedback")||document.querySelector(".ns-content"))?.innerText.slice(0,400)`)); throw e; } finally { docker("rm", "-f", name); }
  },
  // A terminal in an image whose program is not started: from its menu, from the Run form, and cancelled.
  async imgterm() {
    if (!app) await open(roots.demo.dir);
    const pull = (r) => { if (docker("image", "inspect", r).status) { const m = "mirror.gcr.io/library/" + r; if (docker("pull", "-q", r).status) { docker("pull", "-q", m); const g = docker("tag", m, r); if (g.status) log("   no " + r + ": " + g.stderr); docker("rmi", m); } } };
    pull("alpine:3.20"); pull("hello-world:latest");
    const debugs = () => docker("ps", "-a", "--filter", "label=com.rihtim.debug", "--format", "{{.Names}} {{.Status}}").stdout.trim();
    let last = 0;
    const typed = async (what) => {
      last = await until("the terminal of " + what, () => ev(`const s=T.sessions.at(-1);return s&&s.key>${last}&&s.id&&s.status!=="ended"&&s.key`), 60);
      await sleep(1200);
      await ev(`await api().TerminalInput(T.sessions.at(-1).id,"echo cevap-$((6*7)); ls / | head -3\\r");return 1`);
      const text = await until("its answer", () => ev(`const b=T.sessions.at(-1).term.buffer.active;let t="";for(let i=0;i<b.length;i++)t+=(b.getLine(i)?.translateToString(true)||"")+"\\n";return /^cevap-42/m.test(t)&&t.trim()`), 20);
      log("   " + what + ":\n      " + text.split("\n").filter(Boolean).slice(0, 8).join("\n      "));
    };
    const images = async () => { await click("[data-view=docker]"); await until("the images", () => click(".tabs [data-dk-tab=images]")); };
    for (const ref of ["alpine:3.20", "hello-world:latest"]) {
      await images();
      await until("the menu of " + ref, () => click(`[data-mk-image-menu="${ref}"]`), 40);
      await click(`#mk-menu [data-mk-debug="${ref}"]`);
      await typed(ref + " from the ⋯ menu"); shot("imgterm-" + ref.replace(/\W/g, "-"));
    }
    const form = async (ref) => { await images(); await until("Run…", () => click("[data-mk-run]"), 30); await until("the form", () => ev(`return !!document.querySelector("#mk-f-debug")`));
      await ev(`document.querySelector("#mk-f-image").value=${JSON.stringify(ref)};document.querySelector("#mk-f-ports").value="";document.querySelector("#mk-f-debug").checked=true;return 1`); shot("imgterm-form");
      await click("#mk-ok"); };
    await form("alpine:3.20"); await typed("alpine:3.20 from the Run form");
    for (const n of debugs().split("\n").filter(Boolean)) docker("rm", "-f", n.split(" ")[0]);
    // Cancelled during the pull, then as late as this script can: when its container is there.
    for (const [ref, when] of [["mirror.gcr.io/library/python:3.12", "pull"], ["mirror.gcr.io/library/busybox:1.35", "start"]]) {
      docker("rmi", "-f", ref); await form(ref);
      const id = await until("its task", () => ev(`return (await api().Tasks()).find(t=>t.running)?.id`), 15).catch(() => null);
      if (!id) { log("   " + ref + ": over before it could be cancelled"); continue; }
      if (when === "pull") await sleep(2500);
      else await ev(`for(let i=0;i<600;i++){const l=await api().TaskOutput("${id}");if(/Status: |Downloaded|Digest/.test(l)||!(await api().Tasks()).find(t=>t.id==="${id}").running)break;await new Promise(r=>setTimeout(r,10))} await new Promise(r=>setTimeout(r,120)); return 1`);
      await ev(`await api().CancelTask("${id}");return 1`);
      await until("the task to end", async () => !(await tasks()).find((t) => t.id === id).running, 30);
      await sleep(1500);
      const t = (await tasks()).find((t) => t.id === id), left = debugs();
      log(`   ${ref} cancelled at the ${when}: "${t.error}"; containers left: ${left || "none"}`);
      if (t.error && left) throw Error("a container is left behind: " + left);
      for (const n of left.split("\n").filter(Boolean)) docker("rm", "-f", n.split(" ")[0]);
    }
  },
  // Docker Desktop only, on a machine that is thrown away: moves the disk image of the whole engine.
  async disk() {
    if (!process.env.CI) throw Error("not on a person's computer");
    if (!app) await open(roots.demo.dir);
    if (!running("api")) { await click('[data-action="up"]'); await sleep(1000); await idle(); }
    docker("run", "--rm", "-v", "try-keep:/d", "node:22-bookworm-slim", "sh", "-c", "echo kept > /d/f");
    const before = docker("ps", "--format", "{{.Names}}").stdout.trim().split("\n").sort();
    const target = process.env.TRY_DISK; mkdirSync(target, { recursive: true });
    await click("[data-view=docker]"); await until("Docker's settings", () => click(".tabs [data-dk-tab=settings]"));
    await until("the Move button", () => ev(`return !!document.querySelector("[data-ds-move]")`), 40);
    log("   now: " + JSON.stringify(await ev("return await api().DockerStorage()")));
    await until("the Move button in view", () => ev(`const b=document.querySelector("[data-ds-move]");if(b)b.scrollIntoView();return !!b`)); shot("disk-1-settings");
    await until("the click on Move", () => click("[data-ds-move]")); await pickFolder(target, "disk-2");
    await until("the question", () => ev(`return document.querySelector("[data-cf=yes]")&&document.querySelector("[data-cf=yes]").closest(".modal, div").innerText`), 20).then((t) => log("   it asks: " + t.replace(/\n+/g, " ")));
    shot("disk-3-question"); await click("[data-cf=yes]");
    const t0 = Date.now(); await sleep(3000);
    await until("the move to end", async () => !(await tasks()).some((t) => t.running), 900);
    const t = (await tasks())[0];
    log(`   ${t.title}: ${t.error || "done"} in ${Math.round((Date.now() - t0) / 1000)} s\n   ` + (await ev(`return api().TaskOutput(${JSON.stringify(t.id)})`)).replace(/\n/g, "\n   "));
    if (t.error) throw Error(t.error);
    log("   after: " + JSON.stringify(await ev("return await api().DockerStorage()")));
    const kept = docker("run", "--rm", "-v", "try-keep:/d", "node:22-bookworm-slim", "cat", "/d/f"); log("   the volume's file: " + (kept.stdout + kept.stderr).trim());
    if (kept.stdout.trim() !== "kept") throw Error("the volume's data is gone");
    const after = docker("ps", "--format", "{{.Names}}").stdout.trim().split("\n").sort();
    if (before.join() !== after.join()) throw Error("running before: " + before + "; after: " + after);
    log("   the same containers run: " + after.join(", ")); shot("disk-4-after");
  },
  // PR 114: Kafka, Redis, PostgreSQL and NATS open with the login found in the workspace; wrong ones end quickly.
  async logins() {
    await close(); await open(roots.logins.dir);
    await upAll();
    const id = (svc) => docker("ps", "-q", "--no-trunc", "--filter", `label=com.docker.compose.project=${roots.logins.project}`, "--filter", `label=com.docker.compose.service=${svc}`).stdout.trim();
    const inside = (svc, ...c) => docker("exec", id(svc), ...c);
    for (const k of ["kafka", "kafkabad"]) await until("the user of " + k, () => inside(k, "/opt/kafka/bin/kafka-configs.sh", "--bootstrap-server", "localhost:9092", "--alter", "--add-config", "SCRAM-SHA-512=[password=right]", "--entity-type", "users", "--entity-name", "app").status === 0, 300);
    inside("kafka", "/opt/kafka/bin/kafka-topics.sh", "--bootstrap-server", "localhost:9092", "--create", "--topic", "siparisler");
    inside("redis", "redis-cli", "-a", "r3dis", "set", "siparis:1", "İzmir");
    await until("the database", () => inside("db", "psql", "-U", "shop", "-c", "create table if not exists siparis(id int)").status === 0, 90);
    const refused = (k) => { const l = docker("logs", id(k)); return ((l.stdout + l.stderr).match(/Failed authentication/g) || []).length; };
    const go = async (svc, want) => {
      await click("[data-view=docker]"); await until("the containers", () => click(".tabs [data-dk-tab=containers]"));
      await until("its button: " + svc, () => click(`[data-xp-open^="${id(svc).slice(0, 12)}"]`), 30);
      const t0 = Date.now();
      const s = await until("the panel of " + svc, async () => { const s = await ev(`const s=XP.sessions[XP.active];return s&&{phase:s.phase,error:s.error,text:s.text,url:s.url}`); return ["ready", "login", "error"].includes(s?.phase) && s; }, 240);
      const took = ((Date.now() - t0) / 1000).toFixed(1); await sleep(6000); shot("logins-" + svc);
      const helper = docker("ps", "-q", "--filter", "label=com.rihtim.explorer.target=" + id(svc)).stdout.trim().split(/\s+/)[0];
      const env = helper ? docker("inspect", "-f", '{{join .Config.Env "\\n"}}', helper).stdout : "";
      log(`   ${svc}: ${s.phase} in ${took} s${s.error ? " " + s.error : ""}${s.phase === "login" ? " (" + s.text + ")" : ""}; the tool was given: ` + (env.split("\n").filter((l) => /PASSWORD=|USER/.test(l)).map((l) => l.slice(0, 60)).join(" ") || "-"));
      await ev(`const x=typeof panelClose==="function"?panelClose:closeExplorer;Object.keys(XP.sessions).forEach((i)=>x(i));return 1`); await sleep(1500);
      if (s.phase !== want) throw Error(`${svc}: ${s.phase}, not ${want}`);
      return Number(took);
    };
    await go("redis", "ready"); await go("db", "ready"); // the first one fetches datacc's image
    await go("kafka", "ready"); log("   kafka refused: " + refused("kafka"));
    const first = await go("kafkabad", "login"), tries = refused("kafkabad"), second = await go("kafkabad", "login");
    log(`   kafkabad: ${tries} wrong logins sent in ${first} s; opened again: ${refused("kafkabad") - tries} more, ${second} s`);
    // The name conflict on Windows was a race: a Kafka of its own each time, so that both wrong logins are tried again.
    for (let i = 0; i < 4; i++) { const old = id("kafkabad"); docker("compose", "-p", roots.logins.project, "rm", "-sf", "kafkabad"); const up = docker("compose", "-p", roots.logins.project, "-f", join(roots.logins.dir, "docker-compose.yml"), "up", "-d", "--no-deps", "kafkabad"); if (up.status) throw Error(up.stderr);
      await until("kafkabad again", () => id("kafkabad") && id("kafkabad") !== old && inside("kafkabad", "/opt/kafka/bin/kafka-topics.sh", "--bootstrap-server", "localhost:9092", "--list").status === 0, 120); await go("kafkabad", "login"); log("      new container " + (i + 1) + ": " + refused("kafkabad") + " wrong logins sent"); }
    if (tries > 3 || refused("kafkabad") !== tries) throw Error("too many wrong logins");
    await click("[data-view=extensions]"); await until("NATS Studio's button", () => click("[data-view=nats]"));
    const chosen = await until("the workspace's server to be chosen", () => ev(`const f=document.querySelector(".ns-connect");return f.elements.login.value==="found"&&f.elements.host.value+":"+f.elements.port.value`), 20);
    shot("logins-nats-form"); const t0 = Date.now();
    await ev(`document.querySelector(".ns-connect").requestSubmit();return 1`);
    await until("NATS to be connected", () => ev(`return document.querySelector("#nats-studio,.ns-connected")&&!document.querySelector(".ns-connect:not([hidden])")&&/All streams|streams/.test(document.querySelector(".ns-content").innerText)`), 30);
    log(`   nats: ${chosen} chosen, connected in ${((Date.now() - t0) / 1000).toFixed(1)} s`); await sleep(1000); shot("logins-nats");
  },
  // PR 120: a start that hangs is ended with Stop, with Cancel, and by itself.
  // macOS: which file dialogs open. "raw": as Wails does it, "app": through the app's own fix.
  async dialogs() {
    const bad = [];
    for (const [kind, pattern] of [["raw save", ""], ["raw save", "*.zip"], ["raw save", "*.tar.gz;*.tgz"], ["raw open", "*.tar.gz;*.tgz"], ["raw open", "*"], ["app save", "*.tar.gz;*.tgz"], ["app save", "*.tar.zst;*.tzst"], ["app open", "*.tar;*.tar.gz;*.tgz;*.tar.zst;*.tzst;*.zst"], ["app open", "*"]]) {
      if (!app || app.exitCode !== null) { app = null; await open(roots.demo.dir); await sleep(1500); }
      const name = (kind + " " + (pattern || "no filter")).replace(/[^a-z]+/g, "-");
      await ev(`window.__d="open";window.go.main.Bench.Dialog(${JSON.stringify(kind)},${JSON.stringify(pattern)}).then(p=>window.__d="closed: "+p,e=>window.__d="error: "+e);return 1`).catch(() => {});
      await sleep(5000); shot("dialog-" + name); let end = "";
      try { osa(`tell application "System Events" to set frontmost of (first process whose unix id is ${app.pid}) to true`, "delay 0.5", 'tell application "System Events" to key code 53'); await sleep(1500); end = await ev("return window.__d", 10); } catch (e) { end = "NO: " + e.message.split("\n")[0]; }
      log(`   ${kind} [${pattern || "no filter"}]: ` + (app.exitCode === null ? end : "the app crashed, exit " + app.exitCode)); if (kind.startsWith("app") && !end.startsWith("closed")) bad.push(name);
      if (app.exitCode === null && !end.startsWith("closed")) await close(); }
    if (bad.length) throw Error("not opened: " + bad.join());
  },
  // v0.41.1: what a person starts tells its end once.
  async once() {
    if (!app) await open(roots.hang.dir);
    const file = join(base, "dosya"); writeFileSync(file, "x"); const vol = "try-once-" + Date.now().toString(36); docker("volume", "create", vol);
    const run = async (name, folder, title) => {
      const id = await ev(`return (await api().SaveBackupJob({name:${JSON.stringify(name)},enabled:false,volumes:[${JSON.stringify(vol)}],schedule:"daily",retention:2,destination:{type:"local",localDir:${JSON.stringify(folder)}}})).id`);
      await ev(`document.querySelectorAll("#toasts .toast").forEach(t=>t.remove());await openBackupModal("");return 1`); await until("the job", () => ev(`return !!document.querySelector('[data-bk-run="${id}"]')`), 15); await click(`[data-bk-run="${id}"]`);
      const t = await until("its end", async () => { const l = (await toasts()).filter((x) => title.test(x)); return l.length && l; }, 90); await sleep(1500); const l = (await toasts()).filter((x) => title.test(x)); shot("once-" + name); log(`   ${name}: ` + JSON.stringify(l)); if (l.length !== 1) throw Error(l.length + " toasts");
      await click("[data-bk-close]"); };
    try { await run("bozuk", join(file, "olmaz"), /Backup failed|Yedekleme başarısız/); await run("calisan", join(base, "yedek"), /Backup finished|Yedekleme bitti/); } finally { docker("volume", "rm", vol); }
  },
  async hang() {
    await close(); await open(roots.hang.dir);
    const list = () => docker("ps", "-a", "--filter", "label=com.docker.compose.project=" + roots.hang.project, "--format", "{{.Label \"com.docker.compose.service\"}} {{.State}}").stdout.trim().split("\n").filter(Boolean).sort().join(", ");
    const text = () => ev(`const t=(await api().Tasks()).filter(t=>t.title.startsWith("Start"))[0];return api().TaskOutput(t.id)`);
    const left = () => programs(roots.hang.project, 2000).map((l) => l.replace(/^(\d+) \d+ .*?(\S+\.ya?ml"?) (?!.*\.ya?ml)(.*)$/, "$1 … $3"));
    // A program of the start that lives on is the bug of 0.37.1; a short question to Docker is not.
    const gone = async (s) => { const t0 = Date.now(), all = new Set(); for (;;) { const l = left(); l.forEach((x) => all.add(x)); if (!l.length) break; if (Date.now() - t0 > s * 1000) throw Error("still runs: " + l); await sleep(200); }
      log(`      docker programs gone after ${((Date.now() - t0) / 1000).toFixed(1)} s` + (all.size ? "; seen: " + [...all].join(" | ") : "")); };
    const begin = async () => { await until("Start to be offered", () => ev(`const b=document.querySelector('[data-action="up"]');if(b.disabled)return false;b.click();return true`), 30);
      await until("compose to wait for db", async () => /db-1\s+(Waiting|Started)/.test(await text()) && /db running/.test(list()), 90); };
    const startTask = async () => (await tasks()).find((t) => t.title.startsWith("Start"));
    await begin();
    const stop = await until("Stop to be usable", () => ev(`const b=document.querySelector('[data-action="down"]');return !b.disabled&&(b.title||"yes")`), 10);
    log("   while it hangs Stop is on: " + stop + "; containers: " + list());
    const why = await until("what it waits for to be said", async () => (await text()).split("\n").find((l) => /Still waiting/.test(l)), 40);
    log("   " + why); shot("hang-1-waiting");
    let t0 = Date.now(); await click('[data-action="down"]');
    await until("the stack to stop", async () => !(await tasks()).some((t) => t.running) && (await tasks()).some((t) => t.title.startsWith("Stop")), 60);
    log(`   Stop: over in ${((Date.now() - t0) / 1000).toFixed(1)} s; tasks: ` + JSON.stringify((await tasks()).map((t) => t.title + ": " + (t.error || "done"))) + "; containers: " + (list() || "none") + "; toasts: " + JSON.stringify(await toasts()));
    shot("hang-2-stopped"); await gone(6); if (/running/.test(list())) throw Error("something still runs: " + list());

    await begin(); await click('[data-select="db"]');
    await until("Cancel the start on the service's page", () => ev(`return !!document.querySelector("#main [data-cancel]")`), 15); shot("hang-3-service");
    t0 = Date.now(); await click("#main [data-cancel]");
    await until("the start to end", async () => !(await tasks()).some((t) => t.running), 60);
    log(`   Cancel on the page of db: over in ${((Date.now() - t0) / 1000).toFixed(1)} s, ` + (await startTask()).error + ""); await gone(6);
    await until("the screen to know", () => ev(`return !document.querySelector("#main [data-cancel]")`), 15);

    await begin(); t0 = Date.now();
    await until("it to end by itself", async () => !(await tasks()).some((t) => t.running), 150);
    const err = (await startTask()).error;
    log(`   by itself after ${Math.round((Date.now() - t0) / 1000)} s (the limit is 45 s here, 5 minutes in the app): ` + err.replace(/\n/g, " / ") + "\n   containers: " + list()); shot("hang-4-by-itself"); await gone(6);
    if (!/db/.test(err) || !/db running/.test(list())) throw Error("not as it should be");
  },
  // PR 119: the map, the environments and the API explorer.
  async lab() {
    await close(); await open(roots.lab.dir);
    await upAll(); await sleep(4000);
    await click("[data-view=tools]"); await until("Workspace Tools", () => click('[data-tl-tool="lab"]'));
    const map = await until("the map", () => ev(`const n=[...document.querySelectorAll(".lab-canvas g[data-node]")];return n.length&&{nodes:n.map(g=>g.dataset.node+"="+g.dataset.where),lines:[...document.querySelectorAll(".lab-canvas path[marker-end] title")].map(t=>t.textContent)}`), 20);
    log("   map: " + JSON.stringify(map));
    const svc = (name) => ev(`const s=document.querySelector("[data-svc]");s.value=[...s.options].find(o=>o.textContent.startsWith(${JSON.stringify(name)})).value;s.dispatchEvent(new Event("change"));return 1`);
    const said = (what, s = 25) => until(what, () => ev(`const m=document.querySelector(".lab-message");return !m.hidden&&!m.querySelector(".spinner")&&m.textContent.trim()&&{text:m.textContent,error:m.classList.contains("error")}`), s);
    await svc("api"); await sleep(2500); await click("[data-observe]"); const seen = await said("the connections");
    log("   connections of api: " + seen.text + " " + (await ev(`return [...document.querySelectorAll(".lab-near li")].map(l=>l.innerText.replace(/\\s+/g," ")).join(" | ")`))); shot("lab-1-map");
    if (seen.error || !/db/.test(seen.text + await ev(`return document.querySelector(".lab-near").innerText`)) || !/TCP · 5432/.test(await ev(`return document.querySelector(".lab-near").innerText`))) throw Error("db was not seen");
    await click('[data-labtab="env"]');
    const mode = async (value, other = "") => { await ev(`const m=document.querySelector("[data-mode]");const o=[...m.options].find(o=>o.value===${JSON.stringify(value)}&&o.dataset.other===${JSON.stringify(other)});o.selected=true;m.dispatchEvent(new Event("change"));return 1`); await sleep(400);
      await until("the comparison", () => ev(`return !document.querySelector("section[role=tabpanel]").inert`), 20);
      return ev(`const m=document.querySelector(".lab-message");return (m.hidden?"":m.textContent+" ")+document.querySelector("[data-count]").textContent+": "+[...document.querySelectorAll(".lab-env tbody tr")].map(r=>[...r.cells].map(c=>c.innerText.replace(/\\s+/g," ")).join(",")).join(" | ")`); };
    log("   with the container: " + await mode("container")); shot("lab-2-container");
    log("   with web: " + await mode("service", "web")); shot("lab-3-service");
    log("   with the IDE: " + await mode("ide")); log("   with a report it does not write: " + await mode("report"));
    if (await ev(`return /gizli-sifre/.test(document.documentElement.innerHTML)`)) throw Error("a value is on the screen");
    await click('[data-labtab="api"]'); await click("[data-discover]"); const doc = await said("the endpoints"); if (doc.error) throw Error(doc.text);
    log("   " + doc.text + ": " + await ev(`return [...document.querySelectorAll(".lab-op")].map(b=>b.innerText.replace(/\\s+/g," ")).join(" | ")`));
    const send = async (i, fill) => {
      await ev(`document.querySelectorAll(".lab-op")[${i}].click();${fill};document.querySelector("[data-send]").click();return 1`); await sleep(600);
      const asked = await ev(`const b=document.querySelector('[data-cf="yes"]');if(!b)return false;const t=b.closest(".modal")?.innerText;b.click();return t||"asked"`);
      const r = await until("the answer", () => ev(`const r=document.querySelector("[data-response]");return !r.hidden&&r.innerText.replace(/\\s+/g," ")`), 20); log("   " + (asked ? "asked [" + asked.replace(/\s+/g, " ") + "] " : "not asked ") + "→ " + r); return r;
    };
    const ops = await ev(`return [...document.querySelectorAll(".lab-op")].map(b=>b.innerText.replace(/\\s+/g," "))`), at = (re) => ops.findIndex((o) => re.test(o));
    if (!/200.*İzmir/.test(await send(at(/^GET \/siparis /), `document.querySelector("[data-params] input").value="İzmir"`))) throw Error("GET"); shot("lab-4-get");
    if (!/201.*Çiğdem/.test(await send(at(/^POST/), `document.querySelector("[data-body]").value='{"ad":"Çiğdem"}'`))) throw Error("POST"); shot("lab-5-post");
  },
  // PR 121: a slow and a cut connection, by hand, from the IDE and inside a container; then the app is killed in the middle.
  async chaos() {
    await close(); await open(roots.lab.dir);
    await upAll(); await sleep(3000);
    const cid = (svc) => docker("ps", "-q", "--filter", "label=com.docker.compose.project=" + roots.lab.project, "--filter", "label=com.docker.compose.service=" + svc).stdout.trim();
    const state = () => docker("inspect", "-f", "{{.Name}} {{.Id}} {{.State.StartedAt}}", cid("api"), cid("web"), cid("db")).stdout, was = state();
    const all = () => docker("ps", "-aq").stdout.trim().split(/\s+/).length;
    const helpers = () => docker("ps", "-aq", "--filter", "label=rihtim.helper").stdout.trim().split(/\s+/).filter(Boolean);
    await click("[data-view=tools]"); await until("Workspace Tools", () => click('[data-tl-tool="lab"]')); await until("Chaos Test", () => click('[data-labtab="chaos"]'));
    await ev(`const s=document.querySelector("[data-svc]");s.value=[...s.options].find(o=>o.textContent==="api").value;s.dispatchEvent(new Event("change"));return 1`);
    const http = async (address) => { const t0 = Date.now(); try { const r = await fetch(`http://${address}/siparis`, { signal: AbortSignal.timeout(6000), headers: { connection: "close" } }); return { ok: r.status === 200, ms: Date.now() - t0 }; } catch (e) { return { ok: false, ms: Date.now() - t0, why: e.cause?.code || e.name }; } };
    const inWeb = async (address) => { const t0 = Date.now(), r = docker("exec", cid("web"), "timeout", "6", "wget", "-qO-", `http://${address}/siparis`); return { ok: r.status === 0 && /sehir/.test(r.stdout), ms: Date.now() - t0, why: r.stderr.trim().slice(0, 80) }; };
    const start = async (client, { cut = false, delay = 0, seconds }) => {
      await ev(`const q=s=>document.querySelector(s);const c=q("[data-client]");if(!c.disabled){c.value=${JSON.stringify(client)};if(c.value!==${JSON.stringify(client)})throw Error("no such client: "+[...c.options].map(o=>o.value))}
        q(${JSON.stringify(cut ? "[data-cut]" : "[data-slow]")}).checked=true;if(${!cut})q("[data-delay]").value=${delay};q("[data-seconds]").value=${seconds};q("section[role=tabpanel]").dispatchEvent(new Event("input"));const b=q("[data-start]");if(b.disabled)throw Error("start is off: "+q("[data-why]").textContent);b.click();return 1`);
      return until("the test to run", () => ev(`const m=document.querySelector(".lab-message");if(m.classList.contains("error")&&!m.hidden)return "error: "+m.textContent;return document.querySelector("[data-stop]")&&document.querySelector(".lab-session dd .mono").textContent`), 40).then((a) => { if (a.startsWith("error")) throw Error(a); return a; }); };
    const over = (s) => until("the test to end by itself", () => ev(`return !!document.querySelector("[data-close]")`), s);
    const shut = async () => { await click("[data-close]"); await until("the address to close", () => ev(`return !document.querySelector(".lab-session")`), 20); };
    const say = (what, r) => { log(`   ${what}: ${r.ok ? "answers" : "no answer (" + r.why + ")"} in ${r.ms} ms`); return r; };
    const must = (ok, what) => { if (!ok) throw Error(what); };
    const round = async (name, client, ask, longest) => {
      const count = all(); let a = await start(client, { delay: 1500, seconds: 12 }); log(`   ${name}: the address is ${a}`);
      let r = say("slowed by 1500 ms", await ask(a)); must(r.ok && r.ms >= 1450 && r.ms < 5000 + longest, "not slowed"); shot("chaos-" + name + "-1-slow");
      r = say("the service itself meanwhile", await http("127.0.0.1:18081")); must(r.ok && r.ms < 1000, "the service is touched");
      await over(25); r = say("once it is over, the same address", await ask(a)); must(r.ok && r.ms < longest, "not given back");
      must(await start(client, { cut: true, seconds: 60 }) === a, "another address"); r = say("cut", await ask(a)); must(!r.ok, "not cut"); shot("chaos-" + name + "-2-cut");
      r = say("the service itself meanwhile", await http("127.0.0.1:18081")); must(r.ok, "the service is touched");
      await click("[data-stop]"); await over(10); r = say("stopped by hand", await ask(a)); must(r.ok && r.ms < longest, "not given back");
      await shut(); r = say("address closed", await ask(a)); must(!r.ok, "still open"); await until("its helper to go", () => all() === count, 20); };
    await round("by-hand", "", http, 1000);
    const envs = () => { const d = join(roots.lab.dir, ".rihtim", "chaos"); return existsSync(d) ? readdirSync(d) : []; };
    const a = await start("ide:web", { delay: 300, seconds: 30 }), file = join(roots.lab.dir, ".rihtim", "chaos", "web.env"), line = readFileSync(file, "utf8").split(/\r?\n/).find((l) => l.startsWith("API_URL"));
    log("   for web in the IDE: " + line); must(line.includes(a), "not led to " + a); const r = say("through it", await http(a)); must(r.ok, "no answer"); shot("chaos-ide");
    await click("[data-stop]"); await over(10); await shut(); log("   its env file after closing: " + (envs().join() || "gone")); must(!envs().length, "the env file stays");
    { const d = await inWeb("api:3000"); log(`   docker exec alone: ${d.ms} ms`); await round("container", "docker:web", inWeb, Math.max(1500, d.ms * 2 + 1500)); }
    const count = all(), b = await start("docker:web", { cut: true, seconds: 120 }); must(!say("cut in web's container", await inWeb(b)).ok, "not cut"); log("   the app is killed now; containers more than before: " + (all() - count) + ", helpers: " + helpers().length);
    app.kill("SIGKILL"); const t0 = Date.now(); await until("the relay to go with the app", () => all() === count, 40); log(`   the relay was gone ${((Date.now() - t0) / 1000).toFixed(1)} s after`);
    must(state() === was, "a container was changed:\n" + was + state()); log("   api, web and db are the same containers, never restarted"); await sleep(500); app = null;
  },
  // PR 123: snapshots of a workspace with PostgreSQL and a volume of files, and restores cut in the middle.
  async snap() {
    const project = "try-snap-" + Date.now().toString(36), dir = join(base, "Sipariş işi"), MB = Number(process.env.TRY_MB || 1500); roots.snap = { dir, project }; mkdirSync(dir);
    writeFileSync(join(dir, "docker-compose.yml"), `services:
  db:
    image: postgres:16-alpine
    environment: {POSTGRES_PASSWORD: x}
    volumes: ["db:/var/lib/postgresql/data"]
    stop_grace_period: 20s
  depo:
    image: redis:7-alpine
    command: ["sh", "-c", "trap 'exit 0' TERM; echo \${SELAM}; while :; do sleep 1; done"]
    volumes: ["depo:/depo"]
volumes: {db: {}, depo: {}}
`);
    writeFileSync(join(dir, "rihtim.yaml"), `project: ${project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
    const envFile = join(dir, ".env"), first = "# İlk hali\r\nSELAM=merhaba\r\n"; writeFileSync(envFile, first);
    const must = (ok, what) => { if (!ok) throw Error(what); }, secs = (t) => ((Date.now() - t) / 1000).toFixed(1) + " s";
    const cid = (svc) => docker("ps", "-aq", "--filter", "label=com.docker.compose.project=" + project, "--filter", "label=com.docker.compose.service=" + svc).stdout.trim();
    const running = () => docker("ps", "--filter", "label=com.docker.compose.project=" + project, "--format", '{{.Label "com.docker.compose.service"}}').stdout.trim().split(/\s+/).filter((x) => x && x !== "switch").sort().join("+") || "none";
    const helpers = () => docker("ps", "-aq", "--filter", "label=rihtim.snapshot").stdout.trim().split(/\s+/).filter(Boolean).length;
    const sql = (q) => { const r = docker("exec", cid("db"), "psql", "-h", "127.0.0.1", "-U", "postgres", "-Atc", q); if (r.status) throw Error("psql: " + r.stderr.trim()); return r.stdout.trim(); };
    const box = (cmd) => { const r = docker("exec", cid("depo"), "sh", "-c", cmd); if (r.status) throw Error("depo: " + r.stderr.slice(0, 300)); return r.stdout.trim(); };
    // Names, contents, owners, modes and times, read without the app; the rows; the settings file's bytes.
    const print = (vol) => { const r = docker("run", "--rm", "-v", `${project}_${vol}:/v:ro`, "alpine:3.22", "sh", "-c", "cd /v && { find . -type f -print0 | sort -z | xargs -0 sha256sum; find . -print0 | sort -z | xargs -0 stat -c '%n %u:%g %a %F'; find . -type f -print0 | sort -z | xargs -0 stat -c '%n %Y'; find . -type l | sort | xargs -r readlink; } | sha256sum"); if (r.status) throw Error("print: " + r.stderr); return r.stdout.slice(0, 16); };
    const names = () => docker("run", "--rm", "-v", `${project}_depo:/v:ro`, "-v", `${project}_db:/w:ro`, "alpine:3.22", "ls", "-A", "/v", "/w").stdout;
    const stopped = () => docker("ps", "-q", "--filter", "label=com.docker.compose.project=" + project).stdout.trim() === "";
    const env = () => readFileSync(envFile, "utf8");
    const store = () => { const d = win ? join(process.env.APPDATA, "rihtim", "snapshots") : mac ? join(process.env.HOME, "Library/Application Support/rihtim/snapshots") : join(lastProfile, "rihtim", "snapshots"); return existsSync(d) ? readdirSync(d).map((x) => join(d, x)) : []; };
    const journal = () => store().some((d) => existsSync(join(d, "restore.json")));
    const screen = async () => { await click("[data-view=tools]"); await until("Workspace Tools", () => click('[data-tl-tool="lab"]')); await until("Snapshots", () => click('[data-labtab="snap"]')); await until("the list", () => ev(`return !!document.querySelector("[data-snap-note]")||!!document.querySelector(".snap-running")`)); };
    const work = () => ev(`const r=(await api().Tasks()).filter(t=>t.running);return r.length?r[0].title:""`);
    const ended = async (what, s = 600) => { await until(what + " to end", async () => !(await work()), s); const t = (await ev(`return (await api().Tasks()).map(t=>({id:t.id,title:t.title,error:t.error,started:t.started})).sort((a,b)=>Number(b.id.slice(1))-Number(a.id.slice(1)))[0]`)); return t; };
    const good = async (what, s) => { const t0 = Date.now(), t = await ended(what, s); must(!t.error, what + ": " + t.error); return t; };
    const up = async () => { await ev(`await api().Up();return 1`).catch(async () => { await click('[data-action="up"]'); }); await sleep(1500); await good("the start"); await until("PostgreSQL", () => sql("select 1") === "1", 60); };
    const down = async () => { docker("stop", "-t", "20", ...docker("ps", "-q", "--filter", "label=com.docker.compose.project=" + project).stdout.trim().split(/\s+/)); await until("the services to stop", stopped, 40); };
    const dialog = () => ev(`const d=document.querySelector(".cf-modal");return d?d.innerText.replace(/\\n+/g," · "):""`);
    const answer = (v) => click(`[data-cf=${v}]`);
    const row = (note) => `[...document.querySelectorAll("[data-snap]")].find(r=>r.innerText.includes(${JSON.stringify(note)}))`;
    const take = async (note) => { await screen(); await ev(`const n=document.querySelector("[data-snap-note]");n.value=${JSON.stringify(note)};n.dispatchEvent(new Event("input"));document.querySelector("[data-snap-take]").click();return 1`); await until("the snapshot to begin", work, 20); };
    const restore = async (note) => { await screen(); await until("its row", () => ev(`return !!(${row(note)})`)); await ev(`${row(note)}.querySelector('[data-snap-do=restore]').click();return 1`);
      must(await ev(`return document.querySelector("[data-snap-go]").disabled`), "restore is on before the name is typed");
      await ev(`const t=document.querySelector("[data-snap-typed]");t.value=${JSON.stringify(project)};t.dispatchEvent(new Event("input"));return 1`); return () => click("[data-snap-go]"); };
    const step = () => ev(`return SNAP.step?{phase:SNAP.step.Phase,volume:SNAP.step.Volume,done:SNAP.step.Done,total:SNAP.step.Total}:null`);
    const at = (what, ok) => new Promise((yes, no) => { const end = Date.now() + 400000; (async () => { for (;;) { const s = await step(); if (s && ok(s)) return yes(s); if (!(await work()) || Date.now() > end) return no(Error("it never was at " + what + ", last " + JSON.stringify(s))); } })().catch(no); });
    const closeWindow = (what = "close") => { if (win) log("   " + (what === "close" ? "close asked of: " : "the window: ") + execFileSync("powershell", ["-NoProfile", "-Command", `Add-Type 'using System;using System.Text;using System.Runtime.InteropServices;public class W{public delegate bool F(IntPtr h,IntPtr l);[DllImport("user32.dll")]public static extern bool EnumWindows(F f,IntPtr l);[DllImport("user32.dll")]public static extern uint GetWindowThreadProcessId(IntPtr h,out uint p);[DllImport("user32.dll")]public static extern int GetClassName(IntPtr h,StringBuilder s,int n);[DllImport("user32.dll")]public static extern bool IsWindowVisible(IntPtr h);[DllImport("user32.dll")]public static extern bool PostMessage(IntPtr h,uint m,IntPtr w,IntPtr l);}'
$n=0;[void][W]::EnumWindows({param($h,$l) $p=[uint32]0;[void][W]::GetWindowThreadProcessId($h,[ref]$p);if($p -eq ${app.pid}){$c=New-Object Text.StringBuilder 200;[void][W]::GetClassName($h,$c,200);if($c.ToString() -eq 'wailsWindow'){"$c visible=" + [W]::IsWindowVisible($h);if('${what}' -eq 'close'){[void][W]::PostMessage($h,16,0,0)}}};$true},[IntPtr]::Zero)`], { encoding: "utf8" }).trim()); else if (mac) { if (what === "close") osa(`tell application "System Events" to tell (first process whose unix id is ${app.pid}) to click (first button of window 1 whose subrole is "AXCloseButton")`); } else execSync(`wmctrl -i -c $(wmctrl -lp | awk '$3==${app.pid}{print $1;exit}')`); };
    const reopen = async () => { const t0 = Date.now(); await open(dir, true); return t0; };
    const kill = async () => { app.kill("SIGKILL"); await until("the app to go", () => app.exitCode !== null || app.signalCode !== null, 15).catch(() => {}); };

    await close(); await open(dir); await up();
    sql("create table siparis as select g as no, md5(g::text) as ad from generate_series(1,200000) g");
    box(`cd /depo && dd if=/dev/urandom of=büyük.bin bs=1M count=${MB} 2>/dev/null; mkdir küçük && for i in $(seq 1 3000); do echo $i > küçük/$i.txt; done; echo eski > not.txt; chmod 600 not.txt; chown 1234:55 not.txt; ln -s not.txt bağ; mkdir boş`);
    log(`   PostgreSQL with ${sql("select count(*) from siparis")} rows, and ${box("du -sm /depo | cut -f1")} MB of files in ${JSON.stringify(dir)}`);

    // Taking one: the services stop and come back.
    let t0 = Date.now(); await take("göç öncesi"); const other = await ev(`try{await api().Up();return "started"}catch(e){return String(e.message||e)}`);
    await at("saving the files", (s) => s.phase === "archive" && s.volume.endsWith("depo") && s.done > 0); shot("snap-1-taking"); must(running() === "none", "a service runs while its data is saved: " + running());
    await good("the snapshot"); log(`   taken in ${secs(t0)}; meanwhile a start is refused: ${other}; running again: ${running()}`); must(other !== "started", "a start began meanwhile"); must(running() === "db+depo", "the services are not back");
    await until("PostgreSQL", () => sql("select count(*) from siparis") === "200000", 60); await sleep(800); shot("snap-2-taken"); const A = print("depo");

    // The change it is to undo.
    const second = "# Sonraki hali ğüş\r\nSELAM=yeni\r\n";
    const change = () => { sql("delete from siparis where no>7; create table yeni as select 1 as a"); box("cd /depo && rm -r küçük && echo yeni > not.txt && echo x > fazla.txt"); writeFileSync(envFile, second); };
    change(); const B = print("depo"); must(A !== B, "nothing changed");
    const go = await restore("göç öncesi"); await sleep(500); shot("snap-3-dialog"); t0 = Date.now(); await go(); await at("unpacking", (s) => s.phase === "unpack" && s.done > 1e6); shot("snap-4-restoring");
    await good("the restore"); log(`   restored in ${secs(t0)}; running after it: ${running()}`); must(running() === "none", "something runs after the restore");
    must(print("depo") === A, "the files are not those of the snapshot"); must(env() === first, ".env is not the snapshot's: " + JSON.stringify(env())); must(!/rihtim-restore/.test(names()), "leftovers in a volume:\n" + names()); must(!journal() && !helpers(), "a journal or a helper is left");
    await sleep(800); shot("snap-5-restored"); await up(); log("   PostgreSQL after it: " + sql("select count(*) from siparis") + " rows, table yeni: " + (sql("select to_regclass('yeni')") || "gone")); must(sql("select count(*) from siparis") === "200000" && !sql("select to_regclass('yeni')"), "the database is not the snapshot's");
    log("   every file's content, owner, mode, time and link is as in the snapshot, and .env byte for byte");

    // The app is killed in the middle; the earlier data comes back.
    change(); await down(); const C = print("depo"), Cdb = print("db");
    const killed = async (name, ok) => {
      await (await restore("göç öncesi"))(); const s = await at(name, ok); await kill(); log(`   killed at ${s.phase} of ${s.volume.replace(project + "_", "")}, ${Math.round(100 * s.done / (s.total || 1))} %; journal: ${journal()}, helpers left: ${helpers()}`); must(journal(), "it had ended already");
      const seen = names().includes(".rihtim-restore");
      await reopen(); const q = await until("the question about it", dialog, 30); shot("snap-" + name + "-asked"); log("   the app, opened again, asks: " + q); must(/did not end|yarıda|sona ermedi/i.test(q), "another dialog"); await answer("no"); await sleep(500);
      const refused = await ev(`try{await api().Up()}catch(e){return "at once: "+String(e.message||e)}return ""`) || "by the task: " + (await ended("the start")).error; log("   a start is refused " + refused); must(!/undefined|null|: $/.test(refused) && running() === "none", "the stack started: " + running());
      const cli = spawnSync(cliExe, ["up"], { cwd: dir, encoding: "utf8", env: { ...process.env, ...(win ? {} : { XDG_CONFIG_HOME: lastProfile }) } }); log("   rihtim up: exit " + cli.status + ", " + (cli.stderr + cli.stdout).trim().split("\n").pop()); must(cli.status !== 0 && running() === "none", "the command line started it");
      await screen(); await sleep(500); shot("snap-" + name + "-screen"); t0 = Date.now(); await click("[data-snap-recover]"); await until("the recovery to begin", async () => (await work()) || !journal(), 20); await good("the recovery");
      log(`   the earlier data is back in ${secs(t0)} (unfinished data was in a volume: ${seen})`); must(print("depo") === C && print("db") === Cdb, "the data is not as before the restore"); must(env() === second, ".env is not as before the restore"); must(!journal() && !helpers() && !names().includes(".rihtim-restore"), "leftovers");
    };
    await killed("unpacking", (s) => s.phase === "unpack" && s.volume.endsWith("depo") && s.done > s.total * 0.2);
    await killed("exchanging", (s) => s.phase === "swap");
    await up(); must(sql("select count(*) from siparis") === "7", "rows: " + sql("select count(*) from siparis")); log("   PostgreSQL starts on it, with its 7 rows; every byte of both volumes and .env as before, twice");

    // The window closed while it runs. With the icon in the tray on, it only hides.
    const beforeClose = print("depo");
    await (await restore("göç öncesi"))(); await at("unpacking", (s) => s.phase === "unpack" && s.done > 1e6);
    if (win) { closeWindow(); await sleep(1500); const w = await work(); log("   closed with “Keep running when the window closes” on: the app " + (app.exitCode === null ? "runs on" : "ended") + ", " + (w || "no task") + "; dialog: " + ((await dialog()) || "none")); shot("snap-close-tray"); must(app.exitCode === null && w, "the app ended under the restore"); }
    await ev(`await api().SetKeepInTray(false);return 1`); closeWindow(); let q = await until("why it does not close", dialog, 15); await sleep(500); shot("snap-close-why"); log("   closed with it off: " + q); if (win) closeWindow("look"); must(app.exitCode === null, "the app ended");
    await answer("no"); await sleep(1000); must(await work() === "Restore a snapshot", "keeping it open stopped the restore");
    closeWindow(); await until("the question again", dialog, 15); t0 = Date.now(); await answer("yes"); await until("the app to end", () => app.exitCode !== null, 120); log(`   “Keep open” goes on with the restore; “Cancel it and close” ends the app after ${secs(t0)}, exit ${app.exitCode}; running again: ${running()}`);
    must(!journal() && !helpers() && !names().includes(".rihtim-restore"), "leftovers"); must(print("depo") === beforeClose && env() === second, "the data is not as before"); must(running() === "db+depo", "the services that ran are not back"); await until("PostgreSQL", () => sql("select count(*) from siparis") === "7", 60);
    await reopen(); await sleep(3000); must(!(await dialog()), "it asks about a restore that was undone"); log("   opened again: nothing to ask, data as before the restore");

    // As a second workspace.
    await screen(); await ev(`${row("göç öncesi")}.querySelector('[data-snap-do=copy]').click();return 1`); await sleep(500); shot("snap-copy-dialog"); const copy = project + "-copy"; roots.snapCopy = { dir: "", project: copy };
    await ev(`const m=[...document.querySelectorAll(".modal")].pop();[...m.querySelectorAll("button")].find(b=>/^(Create|Oluştur)$/.test(b.textContent.trim())).click();return 1`); await until("the copy to begin", work, 20); await good("the copy"); const made = await until("the question to open it", dialog, 20); log("   as a new workspace: " + made); shot("snap-copy-made");
    const p = docker("run", "--rm", "-v", copy + "_depo:/v:ro", "alpine:3.22", "sh", "-c", "cat /v/not.txt; ls /v/küçük | wc -l").stdout.trim().split(/\s+/).join(" "); log("   its files: " + p); must(p === "eski 3000", "not the snapshot's files"); await answer("no"); must(print("depo") === beforeClose, "the first workspace was touched");
    docker("volume", "rm", "-f", copy + "_depo", copy + "_db");
  },
  // PR 125: a running PostgreSQL and Redis backed up without a stop, cancelled, cut by a crash, and loaded with the commands shown.
  async dbbackup() {
    const project = "try-dby-" + Date.now().toString(36), dir = join(base, "Yedek işi"); roots.dby = { dir, project }; mkdirSync(dir);
    writeFileSync(join(dir, "docker-compose.yml"), `services:
  db:
    image: postgres:16-alpine
    environment: {POSTGRES_USER: shop, POSTGRES_PASSWORD: x, POSTGRES_DB: shop}
  redis:
    image: redis:7-alpine
    command: ["redis-server", "--requirepass", "g1zli"]
  api:
    image: redis:7-alpine
    command: ["sleep", "3600"]
`);
    writeFileSync(join(dir, "rihtim.yaml"), `project: ${project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
    const must = (ok, what) => { if (!ok) throw Error(what); };
    const cid = (svc) => docker("ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project=" + project, "--filter", "label=com.docker.compose.service=" + svc).stdout.trim();
    const sql = (q, d = "shop") => { const r = docker("exec", cid("db"), "psql", "-h", "127.0.0.1", "-U", "shop", "-d", d, "-Atc", q); if (r.status) throw Error("psql: " + r.stderr.trim()); return r.stdout.trim(); };
    const red = (...a) => docker("exec", "-e", "REDISCLI_AUTH=g1zli", cid("redis"), "redis-cli", ...a).stdout.trim();
    const started = () => ["db", "redis", "api"].map((s) => docker("inspect", "-f", "{{.State.StartedAt}}", cid(s)).stdout.trim()).join(" ");
    const dumps = () => docker("exec", cid("db"), "sh", "-c", "cat /proc/[0-9]*/comm 2>/dev/null | grep -c pg_dump").stdout.trim();
    const crashes = () => { const l = docker("logs", cid("db")); return (l.stdout + l.stderr).split("\n").filter((x) => /terminated by signal|not properly shut down|terminating any other/.test(x)); };
    const store = () => { const d = win ? join(process.env.APPDATA, "rihtim", "snapshots") : mac ? join(process.env.HOME, "Library/Application Support/rihtim/snapshots") : join(lastProfile, "rihtim", "snapshots"); return existsSync(d) ? readdirSync(d, { recursive: true }).map(String) : []; };
    const last = () => ev(`return (await api().Tasks()).map(t=>({id:t.id,title:t.title,error:t.error,running:t.running})).sort((a,b)=>Number(b.id.slice(1))-Number(a.id.slice(1)))[0]`);
    const screen = async () => { await click("[data-view=tools]"); await until("Workspace Tools", () => click('[data-tl-tool="lab"]')); await until("Snapshots", () => click('[data-labtab="snap"]')); await until("the databases", () => ev(`return !!document.querySelector("[data-snap-db]")`)); };
    const back = async (svc) => { await screen(); await ev(`const s=document.querySelector("[data-snap-db]"),o=[...s.options].find(o=>o.textContent.startsWith(${JSON.stringify(svc + " ")}));if(!o)throw Error("not offered: "+s.innerText);s.value=o.value;s.dispatchEvent(new Event("change"));document.querySelector("[data-snap-backup]").click();return 1`); await until("the backup to begin", async () => (await last())?.running, 20); };
    const rows = () => ev(`return [...document.querySelectorAll("[data-backup]")].map(r=>r.innerText.replace(/\\n+/g," · "))`);
    const done = async () => { await until("the backup to end", async () => !(await last()).running, 200); const t = await last(); await sleep(800); return t; };
    const how = async (svc) => { await screen(); await ev(`const r=[...document.querySelectorAll("[data-backup]")].find(r=>r.innerText.startsWith(${JSON.stringify(svc)}));r.querySelector("[data-backup-do=how]").click();return 1`); await sleep(500); shot("dbbackup-commands-" + svc); const c = await ev(`return document.querySelector(".snap-commands").textContent`); await click("[data-mk-cancel]"); return c.split("\n"); };
    const shell = (line, ps) => { const r = !win ? spawnSync("sh", ["-c", line], { encoding: "utf8" }) : ps ? spawnSync("powershell", ["-NoProfile", "-Command", line], { encoding: "utf8" }) : spawnSync(line, { shell: "cmd.exe", encoding: "utf8" }); must(!r.status, "the command failed: " + line + " · " + r.stderr); };
    const lock = async () => { const p = spawn("docker", ["exec", cid("db"), "psql", "-U", "shop", "-c", "begin; lock table siparis; select pg_sleep(25)"], { stdio: "ignore", windowsHide: true }); await until("the lock", () => sql("select count(*) from pg_locks where relation='siparis'::regclass and mode='AccessExclusiveLock' and granted") === "1", 20); return p; };
    const unlock = () => sql("select count(pg_terminate_backend(pid)) from pg_stat_activity where query like 'begin; lock%'");

    await close(); await open(dir); await upAll(); await until("PostgreSQL", () => sql("select 1") === "1", 60);
    sql("create table siparis as select g as no, md5(g::text) as ad from generate_series(1,2000000) g"); sql('create database "İkinci db"'); sql("create table t as select 'ğüş' as v", "İkinci db"); red("set", "anahtar", "değer");
    const was = started();

    await back("db"); await sleep(900); shot("dbbackup-1-running"); let t = await done(); must(!t.error, "PostgreSQL: " + t.error);
    await back("redis"); t = await done(); must(!t.error, "Redis: " + t.error);
    await until("both in the list", async () => (await rows()).length === 2, 30); const list = await rows(); log("   " + list.join("\n   ")); must(list.length === 2 && list.some((r) => r.includes("İkinci db")), "not both are listed"); await ev(`document.querySelector("[data-snap-db]").scrollIntoView({block:"center"});return 1`); await sleep(300); shot("dbbackup-2-list");
    must(started() === was, "a service was restarted"); must(!crashes().length, "PostgreSQL recovered: " + crashes()[0]); log("   no service was restarted, no crash in PostgreSQL's log");

    // Cancelled while the dump waits.
    await lock(); await back("db"); await until("pg_dump", () => dumps() === "1", 20); await until("Cancel", () => click("[data-snap-cancel]")); t = await done(); await until("pg_dump to end", () => dumps() === "0", 15); unlock(); must(t.error === "cancelled", "not cancelled: " + t.error);
    must((await rows()).length === 2 && !store().some((f) => f.includes(".pending")), "the cancelled one left something"); log("   cancelled: no pg_dump in the container, nothing on disk");

    // The app is killed under a backup: nothing keeps a transaction open.
    await lock(); await back("db"); await until("pg_dump", () => dumps() === "1", 20); app.kill("SIGKILL"); await sleep(1500); await until("pg_dump to end after the crash", () => dumps() === "0", 15); unlock(); must(!crashes().length, "PostgreSQL recovered: " + crashes()[0]);
    await open(dir, true); await screen(); must((await rows()).length === 2, "not two after the crash"); log("   the app killed: pg_dump ended by itself, and both backups are there");
    await back("redis"); t = await done(); must(!t.error && !store().some((f) => f.includes(".pending")), "the next one does not tidy up: " + t.error);

    // Loaded with the commands on the screen: PostgreSQL's in cmd, Redis' in PowerShell.
    sql("truncate siparis"); red("set", "anahtar", "sonraki");
    for (const c of await how("db")) { log("   > " + c); shell(c, false); }
    for (const c of await how("redis")) { log("   > " + c); shell(c, true); }
    must(sql("select count(*) from siparis", "shop_restored") === "2000000", "the rows are not back"); const dbs = sql("select string_agg(datname, ', ' order by datname) from pg_database where datname like '%restored'"); log("   databases: " + dbs); must(sql("select count(*) from siparis") === "0", "the data in use was written over");
    const second = docker("ps", "--format", "{{.Names}}", "--filter", "name=" + project + "-redis").stdout.trim().split(/\s+/).find((n) => n.endsWith("-restored")); must(second, "no second Redis"); await sleep(1500);
    must(docker("exec", second, "redis-cli", "get", "anahtar").stdout.trim() === "değer" && red("get", "anahtar") === "sonraki", "Redis is not as it was"); docker("rm", "-fv", second); must(started() === was, "a service was restarted"); must(!crashes().length, "PostgreSQL recovered"); log("   loaded beside the data in use, which stayed as it was");
  },
  // PR 124: how often Docker restarted a container, on the service's page and in Docker > Containers.
  async badge() {
    const project = "try-badge-" + Date.now().toString(36), dir = join(base, "badge"); roots.badge = { dir, project }; mkdirSync(dir);
    writeFileSync(join(dir, "docker-compose.yml"), `services:
  duser:
    image: redis:7-alpine
    command: ["sh", "-c", "echo x >> /n; [ $$(wc -l < /n) -gt 2 ] && exec sleep 3600; sleep 2; exit 1"]
    restart: on-failure
  saglam:
    image: redis:7-alpine
    command: ["sleep", "3600"]
    restart: always
`);
    writeFileSync(join(dir, "rihtim.yaml"), `project: ${project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
    const must = (ok, what) => { if (!ok) throw Error(what); };
    const cid = (svc) => docker("ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project=" + project, "--filter", "label=com.docker.compose.service=" + svc).stdout.trim();
    const count = (svc) => docker("inspect", "-f", "{{.RestartCount}} {{.State.Status}}", cid(svc)).stdout.trim();
    await close(); await open(dir); await upAll(); await until("two restarts", () => count("duser") === "2 running", 60);
    const page = async (svc) => { await click(`[data-select="${svc}"]`); await sleep(400); return ev(`const b=document.querySelector("#main .restarts");return b?b.textContent+" | "+b.title:""`); };
    const list = async () => { await click("[data-view=docker]"); await until("the tabs", () => click(".tabs [data-dk-tab=containers]")); await sleep(1200); return ev(`return Object.fromEntries(${JSON.stringify([cid("duser"), cid("saglam")])}.map((id,i)=>{const a=document.querySelector('[data-id="'+id+'"]'),r=a&&a.closest("tr");if(!r)throw Error("no row for "+id);const b=r.querySelector(".restarts");return [["duser","saglam"][i],b?b.textContent:""]}))`); };
    const p = await until("the badge on the service's page", () => page("duser"), 40); log("   service page: " + p); must(p.startsWith("↻ 2"), "not ↻ 2"); shot("badge-1-service"); const q = await page("saglam"); must(!q, "the steady one has a badge: " + q);
    const l = await list(); log("   Containers: " + JSON.stringify(l)); must(l.duser === "↻ 2" && !l.saglam, "not as Docker counts"); shot("badge-2-containers");
    await page("duser"); await click('#main [data-op="restart"]'); await sleep(1500); await idle(); await until("Docker's count at 0", () => count("duser") === "0 running", 30); await until("the badge to go", async () => !(await page("duser")), 40);
    const m = await list(); must(!m.duser, "still in the list"); log("   after a restart by hand: no badge on either"); shot("badge-3-by-hand");
  },
  // PR 100: a workspace's images in one archive, saved and loaded through the system's file dialogs.
  async bundle() {
    const id = Date.now().toString(36), project = "try-paket-" + id, dir = join(base, "paket"), built = project + "-api:1", file = "paket.tar.gz"; roots.bundle = { dir, project }; mkdirSync(dir);
    writeFileSync(join(dir, "Dockerfile"), `FROM redis:7-alpine\nRUN echo ${id} > /kimlik\nCMD ["sleep","3600"]\n`);
    const compose = (other, more = "") => writeFileSync(join(dir, "docker-compose.yml"), `services:\n  api:\n    build: .\n    image: ${built}\n  kutu:\n    image: ${other}\n    command: ["sleep", "3600"]\n${more}`);
    compose("busybox:1.37");
    writeFileSync(join(dir, "rihtim.yaml"), `project: ${project}\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n`);
    const must = (ok, what) => { if (!ok) throw Error(what); }, has = (i) => docker("image", "inspect", "-f", "{{.Id}}", i).stdout.trim();
    const last = async () => { const t = await ev(`return (await api().Tasks()).map(t=>({id:t.id,title:t.title,error:t.error})).sort((a,b)=>Number(b.id.slice(1))-Number(a.id.slice(1)))[0]`); return { ...t, out: await ev(`return api().TaskOutput(${JSON.stringify(t.id)})`) }; };
    const gone = () => { const c = docker("ps", "-aq", "--filter", "label=com.docker.compose.project=" + project).stdout.trim().split(/\s+/).filter(Boolean); if (c.length) docker("rm", "-f", ...c); };
    const menu = async (what, as = "") => { const item = `[data-action="${what}"]` + (as && `[data-compression=${as}]`); const n = (await tasks()).length; await click("[data-view=config]"); await sleep(1200); if (!(await ev(`const b=document.querySelector('[data-action="${what}"]');return !!(b&&b.offsetParent)`))) await ev(`const b=[...document.querySelectorAll("#main button")].find(b=>/^(Export|Dışa aktar)/.test(b.textContent.trim()));if(!b)throw Error("no Export button");b.click();return 1`);
      await sleep(400); shot("bundle-menu"); await click(item); return async () => { await until("the task to begin", async () => (await tasks()).length > n, 30); await idle(); return last(); }; };
    const show = (t) => log("   " + t.title + (t.error ? " · error: " + t.error : "") + "\n      " + t.out.trim().replace(/\n/g, "\n      "));
    await close(); await open(dir); await upAll(); gone();
    const ids = { [built]: has(built), "busybox:1.37": has("busybox:1.37") }; must(ids[built] && ids["busybox:1.37"], "the images are not there to begin with");
    compose("busybox:1.37", `  yok:\n    image: rihtim-try/olmayan:1\n    command: ["sleep", "3600"]\n`); await sleep(1500);

    let end = await menu("export-images", "gzip"); await pickFolder(dir, "bundle-1-save", file); let t = await end(); show(t);
    must(!t.error && t.out.includes("Saved " + built) && t.out.includes("Saved busybox:1.37"), "not saved"); must(/Left out.*rihtim-try\/olmayan:1/.test(t.out), "the absent image is not named"); const path = join(dir, file); must(existsSync(path), "no file"); const size = readFileSync(path).length; shot("bundle-1-saved");

    // Over the same file: the system's dialog asks first.
    writeFileSync(path, "eski dosya"); end = await menu("export-images", "gzip"); await pickFolder(dir, "bundle-2-again", file);
    if (win) execFileSync("powershell", ["-NoProfile", "-Command", "$s=New-Object -ComObject WScript.Shell;$s.SendKeys('%y')"]); else if (mac) mouse(719, 520); else if (!mac && (await tasks()).length < 3) execSync("xdotool key alt+r"); await sleep(500); shot("bundle-2-replace");
    t = await end(); must(!t.error, "over the same file: " + t.error); const again = readFileSync(path).length; log(`   saved over the same file: ${size} bytes, then ${again}; in the folder: ${readdirSync(dir).join(", ")}`); must(again > size / 2 && !readdirSync(dir).some((f) => /part|tmp/.test(f)), "not replaced");

    // zstd, on Windows under the name the dialog itself offers.
    const zst = project + "-images.tar.zst", magic = (f) => readFileSync(join(dir, f)).subarray(0, 4).toString("hex");
    end = await menu("export-images", "zstd"); if (win) { await sleep(2500); shot("bundle-z-dialog"); execFileSync("powershell", ["-NoProfile", "-Command", "$s=New-Object -ComObject WScript.Shell;$s.SendKeys('{ENTER}')"]); } else await pickFolder(dir, "bundle-z", zst);
    t = await end(); show(t); must(!t.error, t.error); const docs = join(process.env.USERPROFILE || "", "Documents", zst); if (win && existsSync(docs)) { writeFileSync(join(dir, zst), readFileSync(docs)); rmSync(docs); } must(existsSync(join(dir, zst)), "not under that name: " + readdirSync(dir).join(", ")); log(`   gzip: ${size} bytes, starts with ${magic(file)}; zstd: ${readFileSync(join(dir, zst)).length} bytes, starts with ${magic(zst)}`); must(magic(zst) === "28b52ffd" && magic(file).startsWith("1f8b"), "another format");

    // Away with both, and back from the file.
    docker("rmi", "-f", built, "busybox:1.37"); must(!has(built) && !has("busybox:1.37"), "still there");
    end = await menu("import-images"); await pickFolder(dir, "bundle-3-open", file); t = await end(); show(t);
    must(has(built) === ids[built] && has("busybox:1.37") === ids["busybox:1.37"], "not the same images back"); must(/rihtim-try\/olmayan:1/.test(t.error), "the image it lacks is not named: " + t.error); log("   both images are back, the same ids"); await sleep(600); shot("bundle-3-loaded");
    writeFileSync(join(dir, "zstd-ama.tar.gz"), readFileSync(join(dir, zst)));
    for (const f of [zst, "zstd-ama.tar.gz"]) { docker("rmi", "-f", built, "busybox:1.37"); must(!has(built) && !has("busybox:1.37"), "still there"); end = await menu("import-images"); await pickFolder(dir, "bundle-open-" + (f === zst ? "zst" : "zst-named-gz"), f); t = await end(); must(has(built) === ids[built] && has("busybox:1.37") === ids["busybox:1.37"], f + ": not back: " + t.error + t.out); log("   " + f + " (" + magic(f) + "): both images are back, the same ids"); }

    // A plain docker save archive, with the image under another registry's name; then the workspace starts from it.
    const other = "nexus.example.com:8082/busybox:1.37", helper = "docker:27-cli"; docker("tag", "busybox:1.37", other); const r = docker("save", "-o", join(dir, "duz.tar"), built, other, helper); must(!r.status, r.stderr);
    docker("rmi", "-f", built, other, "busybox:1.37"); compose("busybox:1.37"); await sleep(1500);
    end = await menu("import-images"); await pickFolder(dir, "bundle-4-open", "duz.tar"); t = await end(); show(t); must(!t.error && has("busybox:1.37") === ids["busybox:1.37"], "not named as the workspace asks");
    await upAll(); t = await last(); const up = docker("ps", "--filter", "label=com.docker.compose.project=" + project, "--format", '{{.Label "com.docker.compose.service"}} {{.Image}}').stdout.trim().split("\n").sort().join(", "); log("   the workspace starts on them: " + (t.error || up)); must(!t.error && up.includes("kutu busybox:1.37") && up.includes("api"), "it did not start"); shot("bundle-5-started");
    gone(); docker("rmi", "-f", built, other);
  },
  async narrow() {
    if (!app) await open(roots.demo.dir); await xwatch(); await upAll();
    await ev(`window.runtime.WindowUnmaximise();window.runtime.WindowSetSize(1000,700);return 1`); await sleep(1500); log("   the page is " + await ev("return innerWidth"));
    for (const l of ["en", "tr"]) { await ev(`localStorage.setItem("rihtim.lang","${l}");setTimeout(()=>location.reload(),50);return 1`); await sleep(9000); await until("the window again", () => ev(`return typeof state!=="undefined"&&state.workspace&&state.workspace.project`));
      await click("[data-view=docker]"); await sleep(500); await click(".tabs [data-dk-tab=containers]"); await sleep(3000); log(`   ${l}: ` + await ev(`const t=document.querySelector("table.dk-table");return JSON.stringify({table:t.offsetWidth,room:t.parentElement.clientWidth,heads:[...t.rows[0].cells].map(e=>e.offsetWidth),acts:[...new Set([...t.querySelectorAll('td.acts')].map(e=>{const r=document.createRange();r.selectNodeContents(e);return Math.round(r.getBoundingClientRect().width)+(e.colSpan>1?'g':'')+' '+e.previousElementSibling.innerText.slice(0,40)}))],bars:[...document.querySelectorAll('#dk-toolbar,#dk-toolbar>*')].map(e=>(e.id||e.className)+' '+e.scrollWidth+'>'+e.clientWidth+' @'+Math.round(e.getBoundingClientRect().right)),images:[...document.querySelectorAll("td.ct-image")].map(e=>e.offsetWidth+" "+e.innerText.slice(0,30))})`)); shot("narrow-containers-" + l); }
  },
  async screens() {
    if (!app) await open(roots.demo.dir);
    await click("[data-view=docker]");
    const tabs = await until("the Docker tabs", () => ev(`return [...document.querySelectorAll(".tabs [data-dk-tab]")].map(e=>e.dataset.dkTab)`));
    for (const t of tabs) { await click(`.tabs [data-dk-tab=${t}]`); await sleep(1500); shot("docker-" + t); }
    log("   opened: " + tabs.join(", "));
  },
};

let failed = 0;
try {
  build(); workspaces();
  for (const name of which.split(",")) {
    if (name === "port" || name === "cancel") await close();
    log("== " + name);
    try { if (app) await closeDialogs(); await scenarios[name](); if (bad.length) throw Error(bad.length + " found: " + bad.splice(0).join(" ;; ")); log("PASS " + name); }
    catch (e) {
      failed++; bad.length = 0; log("FAIL " + name + ": " + e.message); shot("FAIL-" + name);
      try { log("   toasts: " + JSON.stringify(await toasts()) + "\n   tasks: " + JSON.stringify(await tasks())); log("   output: " + (await ev(`return api().TaskOutput((await api().Tasks())[0].id)`)).slice(-1500)); } catch {}
      for (const s of ["switch", "gateway"]) { const id = docker("ps", "-aq", "--filter", `label=com.docker.compose.project=${roots.demo.project}`, "--filter", "label=com.docker.compose.service=" + s).stdout.trim(); if (id) { const l = docker("logs", "--tail", "12", id); log(`   ${s}: ` + (l.stdout + l.stderr)); } }
    }
    try { log("   script errors in the window: " + JSON.stringify(await ev("return __errors.splice(0)"))); } catch {}
  }
} catch (e) { failed++; log("ERROR " + (e.stack || e)); } finally {
  await close();
  for (const r of Object.values(roots)) docker("compose", "-p", r.project, "down", "-v", "--remove-orphans", "-t", "1");
  try { rmSync(base, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 }); } catch {}
}
process.exit(failed ? 1 : 0);
