// devenv desktop: plain JavaScript over the Go side (window.go.main.App) and its events
// (window.runtime). No framework, no build step: the folder is embedded as it is.
"use strict";

const api = () => window.go.main.App;
const on = (name, fn) => window.runtime.EventsOn(name, fn);

// Lines kept of a followed log, and of one the developer reads back or searches in.
const MAX_LOG_LINES = 5000;
const MAX_OLDER_LINES = 20000;
const WHERE = {
  docker: "Docker",
  host: "Your machine",
  pinned: "Pinned, not running",
  stopped: "Stopped",
  down: "Down",
  missing: "Not started",
  off: "Off",
};

const state = {
  workspace: null,
  services: [],
  stats: {},
  view: "welcome",        // service | activity | config | welcome
  selected: null,         // service name
  tab: "logs",            // logs | env | build
  tasks: [],              // newest first
  taskOutput: {},         // id -> text (live)
  selectedTask: null,
  unseenTasks: 0,
  // older: more | loading | start (of the log) | limit | failed | cleared; stream counts the logs opened
  logs: { id: null, service: null, stream: 0, settled: false, lines: [], rest: "", older: "more", filter: "", follow: true, wrap: false, errorsOnly: false, ended: false },
  branches: {},           // service -> [branches]
  branchMenu: { service: null, filter: "", active: -1, loading: false }, // service: whose menu is open
  env: { service: null, docker: [], edits: {}, host: null },
  config: null,           // {devenv, env, example}
  configTab: "devenv",
  configDraft: null,
};

// --- helpers -------------------------------------------------------------------------------------

const $ = (sel, root = document) => root.querySelector(sel);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const svc = (name) => state.services.find((s) => s.name === name);
const busy = (name) => state.tasks.some((t) => t.running && (t.service === name || t.service === "*"));

function ago(iso) {
  const t = Date.parse(iso);
  if (!t) return "";
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return `${Math.floor(s / 86400)} d ago`;
}

function displayWhere(s) {
  if (s.where === "docker" && s.container && s.container.health === "starting") return "starting";
  if (s.where === "docker" && s.container && s.container.state === "restarting") return "starting";
  return s.where;
}

function toast(title, body = "", kind = "") {
  const el = document.createElement("div");
  el.className = `toast ${kind}`;
  el.innerHTML = `<div class="tt">${esc(title)}</div>${body ? `<div class="tb">${esc(body)}</div>` : ""}`;
  $("#toasts").appendChild(el);
  setTimeout(() => el.remove(), kind === "error" ? 9000 : 5000);
}

async function call(fn, ...args) {
  try {
    return await api()[fn](...args);
  } catch (e) {
    toast("Could not do that", String(e), "error");
    throw e;
  }
}

// Starts an operation; its progress shows in Activity and the service's Build tab.
async function task(fn, ...args) {
  try {
    await api()[fn](...args);
  } catch (e) {
    toast("Could not start", String(e), "error");
  }
}

// --- rendering: sidebar ----------------------------------------------------------------------------

function renderSidebar() {
  const ws = state.workspace;
  $("#gateway-link").textContent = ws && ws.gatewayUrl ? ws.gatewayUrl.replace("http://", "").replace(":80/", "/") : "";
  $("#workspace").textContent = ws && ws.root ? ws.root : "Choose a workspace…";
  const groups = [];
  for (const s of state.services) {
    let g = groups.find((x) => x.name === s.group);
    if (!g) groups.push((g = { name: s.group, items: [] }));
    g.items.push(s);
  }
  $("#services").innerHTML = groups.map((g) => `
    <div class="group-title">${esc(g.name)}</div>
    ${g.items.map((s) => {
      const st = state.stats[s.name];
      const w = displayWhere(s);
      const meta = busy(s.name) ? `<span class="spin">●●●</span>`
        : w === "host" ? `:${s.localPort}`
        : st ? `${esc(st.cpu)} · ${esc(st.memory)}` : "";
      return `<button class="svc ${s.enabled ? "" : "off"} ${state.view === "service" && state.selected === s.name ? "selected" : ""}" data-select="${esc(s.name)}" title="${esc(s.name)} — ${esc(WHERE[s.where] || s.where)}">
        <span class="dot ${w}"></span><span class="name">${esc(s.label)}</span><span class="meta">${meta}</span>
      </button>`;
    }).join("")}`).join("");
  const running = state.tasks.filter((t) => t.running).length;
  const badge = $("#activity-badge");
  badge.textContent = running ? `${running} running` : state.unseenTasks;
  badge.classList.toggle("hidden", !running && !state.unseenTasks);
  document.querySelectorAll(".nav-item").forEach((b) => b.classList.toggle("selected", b.dataset.view === state.view));
  document.querySelectorAll("[data-action=up],[data-action=down],[data-action=update-all]").forEach((b) => (b.disabled = !ws || !!ws.error || busy("*")));
}

// --- rendering: main -----------------------------------------------------------------------------

function render() {
  renderSidebar();
  const main = $("#main");
  if (state.view === "welcome") return renderWelcome(main);
  if (state.view === "activity") return renderActivity(main);
  if (state.view === "config") return renderConfig(main);
  if (state.view === "service") return renderService(main);
}

// Leaves the welcome screen for the services once the workspace is known to load and has some; tells
// whether it did. The two become known in either order: the first status event can come while
// Workspace() is still asking Docker.
function leaveWelcome() {
  const ws = state.workspace;
  if (state.view !== "welcome" || !ws || ws.error || !state.services.length) return false;
  state.view = "service";
  if (!svc(state.selected)) state.selected = (state.services.find((s) => !s.generated && s.switch) || state.services[0]).name;
  return true;
}

function renderWelcome(main) {
  const ws = state.workspace || {};
  if (!ws.error) {
    main.innerHTML = `<div class="welcome"><h1>${ws.dockerError ? "Waiting for Docker" : "Loading the services…"}</h1></div>`;
    return;
  }
  const problem = ws.root ? `<div class="note error">${esc(ws.error)}</div>` : "";
  main.innerHTML = `<div class="welcome">
    <h1>${ws.root ? "The workspace does not load" : "Choose the workspace"}</h1>
    <p>The workspace is the dev-env folder: the one with <b>devenv.yaml</b>. devenv remembers it.</p>
    ${problem}
    <div class="row" style="justify-content:center;margin-top:18px">
      <button class="btn primary" data-action="choose-workspace">Choose folder…</button>
      ${ws.root ? `<button class="btn" data-view="config">Open the configuration</button>` : ""}
    </div></div>`;
}

function serviceHeader(s) {
  const w = displayWhere(s);
  const img = s.built
    ? (s.image.exists ? `Image <b>${esc(s.image.ref)}</b> @ <b class="selectable">${esc(s.image.revision)}</b>, built ${esc(ago(s.image.created))}` : `<b>Not built yet</b>`)
    : s.generated ? "" : `Image <b class="selectable">${esc(s.imageName)}</b>`;
  const stale = s.built && s.image.exists && s.desiredRef && s.image.ref !== s.desiredRef
    ? `<span style="color:var(--amber)">Builds from <b>${esc(s.desiredRef)}</b> on the next update</span>` : "";
  const st = state.stats[s.name];
  const container = s.container ? `Container <b>${esc(s.container.status)}</b>` : `No container`;
  const isBusy = busy(s.name);
  const running = s.container && (s.container.state === "running" || s.container.state === "restarting");
  const a = [];
  if (!s.generated) {
    if (!s.enabled) {
      a.push(`<button class="btn primary" data-op="enable" ${isBusy ? "disabled" : ""}>Turn on</button>`);
    } else {
      if (running) a.push(`<button class="btn" data-op="stop" ${isBusy ? "disabled" : ""}>■ Stop</button>`);
      else a.push(`<button class="btn primary" data-op="start" ${isBusy || s.where === "host" || s.pinned ? "disabled" : ""}>▶ Start</button>`);
      a.push(`<button class="btn" data-op="restart" ${isBusy || s.where === "host" || s.pinned ? "disabled" : ""}>↻ Restart</button>`);
      a.push(`<button class="btn" data-op="update" ${isBusy ? "disabled" : ""} title="${s.built ? "Rebuild from " + esc(s.desiredRef) + "'s latest commit and restart" : "Pull the image again and restart"}">⟳ Update</button>`);
      if (s.switch) {
        a.push(`<span class="sep"></span>`);
        a.push(`<button class="btn ${s.pinned ? "on" : ""}" data-op="pin" ${isBusy ? "disabled" : ""} title="Keep the container stopped even while your process is not up: for debugging its startup">${s.pinned ? "✓ Kept on my machine" : "Keep on my machine"}</button>`);
      }
      a.push(`<span class="sep"></span><button class="btn danger" data-op="disable" ${isBusy ? "disabled" : ""} title="Take it out of the stack: its container is removed">Turn off</button>`);
    }
  }
  return `<div class="head">
    <div class="title-row">
      <h1>${esc(s.label)}</h1>${s.label !== s.name ? `<span class="full-name">${esc(s.name)}</span>` : ""}
      <span class="pill ${w}"><span class="dot ${w}"></span>${esc(w === "starting" ? "Starting" : WHERE[s.where] || s.where)}</span>
      <span class="spacer"></span>
      ${s.url ? `<button class="link" data-open="${esc(s.url)}">${esc(s.url)} ↗</button>` : ""}
    </div>
    <div class="facts">
      ${s.where === "host" ? `<span>Your process on port <b>${s.localPort}</b>${s.switch ? "; its container is stopped" : ""}</span>` : ""}
      ${s.generated ? "" : `<span>${container}</span>`}
      ${img ? `<span>${img}</span>` : ""}
      ${stale}
      ${st ? `<span>CPU <b>${esc(st.cpu)}</b> · Memory <b>${esc(st.memory)}</b></span>` : ""}
      ${s.envOverrides ? `<span style="color:var(--amber)">${s.envOverrides} variable${s.envOverrides > 1 ? "s" : ""} changed</span>` : ""}
    </div>
    <div class="actions">${a.join("")}</div>
  </div>`;
}

function renderService(main) {
  const s = svc(state.selected);
  if (!s) { state.view = "welcome"; return render(); }
  const tabs = [["logs", "Logs"]];
  if (!s.generated) tabs.push(["env", "Environment"], ["build", s.built ? "Build" : "Image"]);
  if (!tabs.some((t) => t[0] === state.tab)) state.tab = "logs";
  main.innerHTML = `${serviceHeader(s)}
    <div class="tabs">${tabs.map(([k, l]) => `<button class="tab ${state.tab === k ? "active" : ""}" data-tab="${k}">${l}</button>`).join("")}</div>
    <div class="body" id="tab-body"></div>`;
  renderTab();
}

// Re-renders the header only: the tab below keeps its input and scroll.
function refreshService() {
  const s = svc(state.selected);
  if (!s || state.view !== "service") return;
  const head = $("#main .head");
  if (!head) return render();
  const tmp = document.createElement("div");
  tmp.innerHTML = serviceHeader(s);
  head.replaceWith(tmp.firstElementChild);
  if (state.tab === "build") {
    refreshBuild(s);
    renderBuildOutput();
  }
  const note = $("#log-note");
  if (note && note.innerHTML !== logNote(s)) note.innerHTML = logNote(s);
}

function renderTab() {
  const body = $("#tab-body");
  if (!body) return;
  const s = svc(state.selected);
  if (state.tab === "logs") renderLogs(body, s);
  else if (state.tab === "env") renderEnv(body, s);
  else if (state.tab === "build") renderBuild(body, s);
}

// --- logs ------------------------------------------------------------------------------------------

function renderLogs(body, s) {
  const l = state.logs;
  body.innerHTML = `
    <div class="toolbar">
      <input type="search" id="log-filter" placeholder="Filter (Ctrl+F)" value="${esc(l.filter)}">
      <label class="check"><input type="checkbox" id="log-errors" ${l.errorsOnly ? "checked" : ""}> Errors and warnings</label>
      <span class="spacer"></span>
      <label class="check"><input type="checkbox" id="log-follow" ${l.follow ? "checked" : ""}> Follow</label>
      <label class="check"><input type="checkbox" id="log-wrap" ${l.wrap ? "checked" : ""}> Wrap</label>
      <button class="btn" data-log="clear">Clear</button>
      <button class="btn" data-log="save">Save…</button>
    </div>
    <div id="log-note">${logNote(s)}</div>
    <div class="log ${l.wrap ? "wrap" : ""}" id="log"></div>`;
  if (l.service !== s.name) startLogs(s.name);
  else paintLog();
}

function logNote(s) {
  return s.where === "host" && s.switch
    ? `<div class="note info" style="margin:12px 24px 0">${esc(s.label)} runs on your machine: its output is in your IDE. Below is its container's last log.</div>`
    : "";
}

async function startLogs(name) {
  const l = state.logs;
  if (l.id) api().StopLogs(l.id);
  const stream = l.stream + 1;
  Object.assign(l, { id: null, service: name, stream, settled: false, lines: [], rest: "", older: "more", ended: false });
  paintLog();
  try {
    l.id = await api().StartLogs(name, 1000);
    // The first lines come in batches: until they are there, the view is not short of older ones.
    setTimeout(() => {
      if (l.stream !== stream) return;
      l.settled = true;
      fillLog();
    }, 500);
  } catch (e) {
    addLines([`(${e})`]);
    paintLog();
  }
}

// The heads of the log lines the stack's images write, each as parts that cover the whole line. The
// level part decides the line's color; the others are colored as IntelliJ's console does.
const LOG_TIME = String.raw`\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z| UTC|[+-]\d\d:?\d\d)?`;
const LOG_FORMATS = [
  // Spring Boot: 2026-12-10T16:56:30.926Z  INFO 1 --- [app] [thread] logger : message
  [String.raw`(${LOG_TIME})( +)([A-Z]+)( \d+)( --- )((?:\[[^\]]*\] ?)+)(\S+)( *: ?)(.*)`,
    ["time", "", "level", "pid", "dim", "thread", "logger", "dim", "msg"]],
  // Kafka: [2026-12-10 16:56:12,345] INFO message (logger)
  [String.raw`(\[${LOG_TIME}\])( )([A-Z]+)( )(.*?)( \([\w.$-]+\))?`, ["time", "", "level", "", "msg", "logger"]],
  // PostgreSQL: 2026-12-10 16:56:10.367 UTC [49] LOG:  message; its first start prints dots before it
  [String.raw`(.*?)(${LOG_TIME})( \[\d+\] )([A-Z]+\d?)(:\s+)(.*)`, ["msg", "time", "pid", "level", "dim", "msg"]],
  // NATS: [1] 2026/12/10 16:56:09.139834 [INF] message; nginx the same without the pid
  [String.raw`(\[\d+\] )?(${LOG_TIME})( \[)(TRC|DBG|INF|WRN|ERR|FTL|debug|info|notice|warn|error|crit|alert|emerg)(\] ?)(.*)`, ["pid", "time", "dim", "level", "dim", "msg"]],
  // Redis: 1:M 10 Dec 2026 16:56:09.330 * message
  [String.raw`(\d+:[A-Z] )(\d+ \w{3} \d{4} [\d:.]+)( )([.*#-])( )(.*)`, ["pid", "time", "", "level", "", "msg"]],
  // Caddy: {"level":"info","ts":1796921769.4,"msg":"message",...}
  [String.raw`(\{"level":")(\w+)(",.*?"msg":")((?:[^"\\]|\\.)*)(".*)`, ["dim", "level", "dim", "msg", "dim"]],
  // Anything else that starts with a time: its level if it names one, none otherwise.
  [String.raw`(\[?${LOG_TIME}\]?)(.{0,80}?\b)(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|SEVERE|CRITICAL|FATAL)(\b.*)`, ["time", "", "level", "msg"]],
  [String.raw`(${LOG_TIME})( .*)`, ["time", "msg"]],
  // initdb: warning: message; a tool's own output, so the lines after it are not its rest
  [String.raw`([\w./-]+: )(warning|error|fatal)(: .*)`, ["", "level", "msg"], "alone"],
].map(([re, parts, alone]) => ({ re: new RegExp(`^${re}$`, "s"), parts, alone }));

const LOG_LEVELS = Object.fromEntries(Object.entries({
  trace: "TRACE TRC",
  debug: "DEBUG DBG DEBUG1 DEBUG2 DEBUG3 DEBUG4 DEBUG5 . -",
  info: "INFO INF LOG NOTICE *",
  warn: "WARN WARNING WRN #",
  error: "ERROR ERR SEVERE CRIT CRITICAL ALERT EMERG FATAL FTL PANIC",
}).flatMap(([level, names]) => names.split(" ").map((name) => [name, level])));

const EXCEPTION = /^\s*(?:Exception in thread |Caused by: |Suppressed: |panic: |(?:[\w$]+\.)+[\w$]*(?:Exception|Error)\b)/;

// A line as it is shown: its level and its parts ([class, text]). before is the level the lines above
// leave it (their next): a line without a head of its own (a stack trace, the rest of a message)
// belongs to them.
function parseLine(text, before) {
  for (const { re, parts, alone } of LOG_FORMATS) {
    const m = re.exec(text);
    if (!m) continue;
    const at = parts.indexOf("level");
    // PostgreSQL's DETAIL, HINT and STATEMENT lines are no levels: they explain the line above.
    const level = at < 0 ? "" : LOG_LEVELS[m[at + 1].toUpperCase()] || before;
    return { text, level, next: alone ? "" : level, parts: parts.map((cls, i) => [cls, m[i + 1] || ""]) };
  }
  // An exception nobody logged (printStackTrace) is an error whatever was above it.
  const level = before !== "warn" && EXCEPTION.test(text) ? "error" : before;
  const frame = /^(\s+at .*\()([^()]*)(\).*)$/.exec(text);
  return { text, level, next: level, parts: frame ? [["frame", frame[1]], ["source", frame[2]], ["frame", frame[3]]] : [["msg", text]] };
}

// Lines as they come from Docker: its timestamp (at), by which older lines are asked for, then the text.
function parseLines(raws, before) {
  return raws.map((raw) => {
    // compose clears the line (ESC[K) even with --no-color.
    const clean = raw.replace(/\x1b\[[0-9;]*[A-Za-z]/g, "").replace(/\r/g, "");
    const stamp = /^(\d{4}-\d\d-\d\dT[\d:.]+Z)(?: |$)/.exec(clean);
    const line = parseLine(stamp ? clean.slice(stamp[0].length) : clean, before);
    line.at = stamp ? stamp[1] : "";
    before = line.next;
    return line;
  });
}

function addLines(raws) {
  const l = state.logs;
  const added = parseLines(raws, l.lines.length ? l.lines[l.lines.length - 1].next : "");
  l.lines.push(...added);
  return added;
}

function lineVisible(line) {
  const l = state.logs;
  if (l.errorsOnly && line.level !== "error" && line.level !== "warn") return false;
  return !l.filter || line.text.toLowerCase().includes(l.filter.toLowerCase());
}

function lineHTML(line) {
  const filter = state.logs.filter;
  const hits = filter
    ? [...line.text.matchAll(new RegExp(filter.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi"))].map((m) => [m.index, m.index + m[0].length])
    : [];
  let start = 0;
  const html = line.parts.map(([cls, text]) => {
    // A match can run over several parts: each marks its share of it.
    let out = "", at = 0;
    for (const [from, to] of hits) {
      const a = Math.max(from - start, at), b = Math.min(to - start, text.length);
      if (a >= b) continue;
      out += `${esc(text.slice(at, a))}<mark>${esc(text.slice(a, b))}</mark>`;
      at = b;
    }
    out += esc(text.slice(at));
    start += text.length;
    return cls && text ? `<span class="l-${cls}">${out}</span>` : out;
  }).join("");
  return `<div class="line ${line.level}">${html || " "}</div>`;
}

function paintLog() {
  const el = $("#log");
  if (!el) return;
  const l = state.logs;
  const visible = l.lines.filter(lineVisible);
  el.innerHTML = `<div class="marker" id="log-older"></div>` + (visible.length
    ? visible.map(lineHTML).join("") + (l.ended ? `<div class="marker">— the log ended: the container stopped. It reconnects when it runs again. —</div>` : "")
    : `<div class="empty">${l.lines.length ? "No line matches." : l.ended ? "No log: the container is not running." : "Waiting for the log…"}</div>`);
  paintOlder();
  if (l.follow) el.scrollTop = el.scrollHeight;
  fillLog();
}

function appendLog(text) {
  const l = state.logs;
  // The text comes in batches that can end inside a line: its start waits for the rest.
  const raws = (l.rest + text).split("\n");
  l.rest = raws.pop();
  const lines = addLines(raws);
  const el = $("#log");
  if (el && el.querySelector(".empty")) paintLog();
  else if (el) el.insertAdjacentHTML("beforeend", lines.filter(lineVisible).map(lineHTML).join(""));
  const max = l.follow && !l.filter && !l.errorsOnly ? MAX_LOG_LINES : MAX_OLDER_LINES;
  // In bulk: dropping lines one by one would lay the log out again for each.
  if (l.lines.length > max + 1000) {
    dropOldest(l.lines.length - max);
    if (l.older !== "cleared") l.older = max === MAX_LOG_LINES ? "more" : "limit";
    paintOlder();
  }
  if (el && l.follow) el.scrollTop = el.scrollHeight;
}

// Drops the first lines; the ones in view stay where they are.
function dropOldest(count) {
  const gone = state.logs.lines.splice(0, count).filter(lineVisible).length;
  const el = $("#log");
  if (!el || !gone) return;
  const rows = el.querySelectorAll(".line"), height = el.scrollHeight;
  for (let i = 0; i < gone; i++) rows[i].remove();
  el.scrollTop -= height - el.scrollHeight;
}

// --- older log lines: they come as the log is scrolled up

function paintOlder() {
  const el = $("#log-older"), l = state.logs;
  if (!el) return;
  el.innerHTML = !l.lines.length ? "" : {
    more: `<button class="link" data-log="older">Load older lines</button>`,
    loading: "Loading older lines…",
    failed: `Could not load older lines. <button class="link" data-log="older">Try again</button>`,
    start: "— the log starts here —",
    limit: `— the last ${MAX_OLDER_LINES} lines; devenv logs has the older ones —`,
    cleared: "",
  }[l.older];
}

// Loads older lines while the top of the log is in view: it was scrolled to, or the lines (the ones
// that match, in a search) do not fill the view.
function fillLog() {
  const el = $("#log");
  if (el && el.scrollTop < 300 && state.logs.older === "more") loadOlder();
}

async function loadOlder() {
  const l = state.logs, stream = l.stream;
  const oldest = () => (l.lines.find((line) => line.at) || {}).at;
  const before = oldest();
  if (!l.settled || !before || l.older === "loading") return;
  l.older = "loading";
  paintOlder();
  let page;
  try {
    // A search can need many pages to fill the view, and reading one reads all that is after it.
    page = await api().OlderLogs(l.service, before, l.lines.length, l.filter || l.errorsOnly ? 5000 : 1000);
  } catch (e) {
    if (l.stream !== stream || l.older !== "loading") return;
    l.older = "failed";
    paintOlder();
    return toast("Could not load older lines", String(e), "error");
  }
  // Not the lines before the oldest one anymore: another log, or this one cleared or cut meanwhile.
  if (l.stream !== stream || l.older !== "loading" || oldest() !== before) return;
  prependLog(page.lines || []);
  l.older = page.start ? "start" : l.lines.length >= MAX_OLDER_LINES ? "limit" : "more";
  paintOlder();
  fillLog();
}

function prependLog(raws) {
  const l = state.logs, el = $("#log");
  const added = parseLines(raws, "");
  let before = added.length ? added[added.length - 1].next : "";
  // The log so far may begin inside an entry (a stack trace): its lines get the level of their head.
  const changed = [];
  for (const line of l.lines) {
    const now = { ...parseLine(line.text, before), at: line.at };
    if (now.level === line.level && now.next === line.next) break;
    changed.push(now);
    before = now.next;
  }
  const gone = l.lines.splice(0, changed.length).filter(lineVisible).length;
  added.push(...changed);
  l.lines = added.concat(l.lines);
  const shown = added.filter(lineVisible);
  if (!el || (!shown.length && !gone)) return;
  if (el.querySelector(".empty")) return paintLog();
  const top = el.scrollTop, height = el.scrollHeight;
  const rows = el.querySelectorAll(".line");
  for (let i = 0; i < gone; i++) rows[i].remove();
  $("#log-older").insertAdjacentHTML("afterend", shown.map(lineHTML).join(""));
  el.scrollTop = l.follow ? el.scrollHeight : top + el.scrollHeight - height;
}

// --- environment ------------------------------------------------------------------------------------

async function loadEnv(name) {
  const [docker, host] = await Promise.all([api().DockerEnv(name), api().HostEnv(name)]);
  state.env = { service: name, docker: docker || [], edits: {}, host };
}

async function renderEnv(body, s) {
  if (state.env.service !== s.name) {
    body.innerHTML = `<div class="scroll"><div class="note">Loading…</div></div>`;
    try { await loadEnv(s.name); } catch (e) { body.innerHTML = `<div class="scroll"><div class="note error">${esc(e)}</div></div>`; return; }
    if (state.selected !== s.name || state.tab !== "env") return;
  }
  const e = state.env;
  const dirty = Object.keys(e.edits).length > 0;
  const host = e.host || { vars: [] };
  body.innerHTML = `<div class="scroll">
    <h2>In Docker <span class="hint">The container's environment. A change recreates the container; devenv.yaml stays as it is.</span></h2>
    <table class="env">${e.docker.map((v) => {
      const edited = v.key in e.edits;
      const value = edited ? e.edits[v.key] : v.value;
      return `<tr class="${v.overridden ? "overridden" : ""}">
        <td class="key">${esc(v.key)}</td>
        <td class="val"><input type="text" data-env="${esc(v.key)}" value="${esc(value ?? "")}" class="${edited ? "changed" : ""}" spellcheck="false"></td>
        <td class="state">${v.overridden ? `changed <button class="link small" data-env-reset="${esc(v.key)}" title="Back to devenv.yaml's: ${esc(v.base)}">reset</button>` : v.inBase ? "devenv.yaml" : ""}</td>
      </tr>`;
    }).join("")}
      <tr><td class="key"><input type="text" id="env-new-key" placeholder="NEW_VARIABLE" style="width:100%;height:28px;font-family:var(--mono);font-size:12px" spellcheck="false"></td>
      <td class="val"><input type="text" id="env-new-value" placeholder="value" spellcheck="false"></td>
      <td class="state"><button class="btn small" data-env-add>Add</button></td></tr>
    </table>
    <div class="row" style="margin-top:12px">
      <button class="btn primary" data-env-apply ${dirty && !busy(s.name) ? "" : "disabled"}>Apply${s.where === "docker" ? " and recreate" : ""}</button>
      <button class="btn" data-env-discard ${dirty ? "" : "disabled"}>Discard</button>
    </div>

    <h2>On your machine <span class="hint">Run ${esc(s.label)} from your IDE with these${host.localPort ? `, on port ${host.localPort}` : ""}; the gateway${host.route ? ` sends ${esc(host.route)} to it` : " prefers it"} and the switch stops its container.</span></h2>
    ${host.vars && host.vars.length ? `
      <div class="row" style="margin-bottom:10px">
        <button class="btn" data-copy="dotenv">Copy as .env</button>
        <button class="btn" data-copy="intellij" title="Paste into IntelliJ's run configuration: Environment variables">Copy for IntelliJ</button>
        <button class="btn" data-save-env>Save as…</button>
        <span class="small" style="color:var(--faint)">Also in <span class="selectable">${esc(host.file)}</span> (EnvFile, VS Code)</span>
      </div>
      <pre class="block">${esc(host.dotenv)}</pre>` : `<div class="note">devenv.yaml gives ${esc(s.name)} no host_env.</div>`}
  </div>`;
}

// --- build -----------------------------------------------------------------------------------------

function lastTaskOf(name) {
  return state.tasks.find((t) => t.service === name && /^(Update|Build|Start|Turn on)/.test(t.title));
}

function buildCards(s) {
  return `<div class="card"><div class="small" style="color:var(--muted)">Image built from</div>
        <div class="big">${s.image.exists ? `${esc(s.image.ref)} <span style="color:var(--faint)">@</span> <span class="selectable">${esc(s.image.revision)}</span>` : "not built yet"}</div>
        <div class="small" style="color:var(--faint);margin-top:4px">${s.image.exists ? "built " + esc(ago(s.image.created)) : ""}</div></div>
      <div class="card"><div class="small" style="color:var(--muted)">Builds from</div>
        <div class="big">${esc(s.desiredRef)}</div>
        <div class="small" style="color:var(--faint);margin-top:4px">repository ${esc(s.repo)}; its latest commit on every update</div></div>`;
}

// Brings an open Build tab up to the service's status: its image and ref change under it.
function refreshBuild(s) {
  const cards = $("#build-cards");
  if (!cards) return;
  const tmp = document.createElement("div");
  tmp.innerHTML = buildCards(s);
  if (cards.innerHTML !== tmp.innerHTML) cards.innerHTML = tmp.innerHTML;
  // The box follows the ref, unless something else was put in it.
  const box = $("#ref-input");
  if (box.value === cards.dataset.ref) box.value = s.desiredRef;
  cards.dataset.ref = s.desiredRef;
}

function renderBuild(body, s) {
  const t = lastTaskOf(s.name);
  if (!s.built) {
    body.innerHTML = `<div class="scroll">
      <div class="card"><div class="small" style="color:var(--muted)">Pulled image</div><div class="big selectable">${esc(s.imageName)}</div>
      <div class="small" style="color:var(--faint);margin-top:6px">Its tag is in devenv.yaml or .env (Configuration). Update pulls it again and restarts the service.</div></div>
      <h2>Last update</h2><pre class="output" id="build-output"></pre></div>`;
    return renderBuildOutput();
  }
  // Drawn again while open (a task started or ended): what is in the box stays.
  const box = body.querySelector("#ref-input");
  const ref = box ? box.value : s.desiredRef;
  body.innerHTML = `<div class="scroll">
    <div class="grid2" id="build-cards" data-ref="${esc(s.desiredRef)}">${buildCards(s)}</div>
    <h2>Build from another ref <span class="hint">A branch, tag or commit of origin; "." for your checkout's working tree, uncommitted changes included.</span></h2>
    <div class="row">
      <div class="combo">
        <input type="text" class="ref-input" id="ref-input" value="${esc(ref)}" spellcheck="false" autocomplete="off" placeholder="main">
        <div class="menu hidden" id="branch-menu"></div>
      </div>
      <button class="btn" data-branches title="origin's branches, as they are now"></button>
      <button class="btn primary" data-build-update ${busy(s.name) ? "disabled" : ""}>Update from it</button>
      <button class="btn" data-ref-save title="Keep it as the ref; the next update builds it">Save only</button>
      <button class="link small" data-ref-reset>back to devenv.yaml's</button>
    </div>
    <h2>${t ? esc(t.title) : "Build output"} <span class="hint">${t ? (t.running ? "running…" : t.error ? "failed" : "finished " + esc(ago(t.ended))) : ""}</span></h2>
    <pre class="output" id="build-output"></pre>
  </div>`;
  paintBranches();
  renderBuildOutput();
}

// The branch menu under the ref box. Not a <datalist>: that one offers only what matches the box's
// text, which is the current ref to begin with, so it hid every other branch.
function matchingBranches() {
  const filter = state.branchMenu.filter.trim().toLowerCase();
  return (state.branches[state.selected] || []).filter((b) => b.toLowerCase().includes(filter));
}

function paintBranches() {
  const menu = $("#branch-menu"), button = $("[data-branches]");
  if (!menu || !button) return;
  const m = state.branchMenu;
  const all = state.branches[state.selected];
  button.textContent = m.loading ? "Loading…" : all ? `${all.length} branches ▾` : "Load branches";
  button.disabled = m.loading;
  const open = m.service === state.selected;
  menu.classList.toggle("hidden", !open);
  if (!open) return;
  const shown = matchingBranches();
  menu.innerHTML = shown.map((b, i) => `<button class="item ${i === m.active ? "active" : ""}" data-branch="${esc(b)}" tabindex="-1">${esc(b)}</button>`).join("")
    || `<div class="none">${all ? "No branch matches; a tag or a commit works too." : "Loading the branches…"}</div>`;
  const active = menu.querySelector(".active");
  if (active) active.scrollIntoView({ block: "nearest" });
}

// Opens the menu with the branches that match filter: all of them unless the developer types.
function openBranches(filter = "") {
  Object.assign(state.branchMenu, { service: state.selected, filter, active: -1 });
  paintBranches();
}

function closeBranches() {
  if (state.branchMenu.service === null) return;
  state.branchMenu.service = null;
  paintBranches();
}

function pickBranch(branch) {
  $("#ref-input").value = branch;
  closeBranches();
}

// Opens the menu at once with the branches already known, and brings origin's current ones.
async function loadBranches(name) {
  state.branchMenu.loading = true;
  openBranches();
  // What is typed next replaces the current ref and filters the menu.
  $("#ref-input").focus();
  $("#ref-input").select();
  try {
    state.branches[name] = (await api().Branches(name)) || [];
  } catch (e) {
    toast("Could not list the branches", String(e), "error");
    if (!state.branches[name]) state.branchMenu.service = null;
  }
  state.branchMenu.loading = false;
  paintBranches();
}

function renderBuildOutput() {
  const el = $("#build-output");
  if (!el) return;
  const t = lastTaskOf(state.selected);
  const text = t ? (state.taskOutput[t.id] || "") + (t.error ? `\n✗ ${t.error}\n` : "") : "Nothing built in this session yet.";
  const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 30;
  el.textContent = text;
  if (atEnd) el.scrollTop = el.scrollHeight;
}

// --- activity --------------------------------------------------------------------------------------

function renderActivity(main) {
  state.unseenTasks = 0;
  renderSidebar();
  if (!state.selectedTask && state.tasks.length) state.selectedTask = state.tasks[0].id;
  const t = state.tasks.find((x) => x.id === state.selectedTask);
  main.innerHTML = `<div class="head"><div class="title-row"><h1>Activity</h1><span class="full-name">What this window did, the latest first</span></div><div style="height:14px"></div></div>
    <div class="split" style="border-top:1px solid var(--border)">
      <div class="task-list">${state.tasks.length ? state.tasks.map((x) => `
        <button class="task ${x.id === state.selectedTask ? "selected" : ""}" data-task="${x.id}">
          <div class="t"><span class="${x.running ? "run" : x.error ? "fail" : "ok"}">${x.running ? "●" : x.error ? "✗" : "✓"}</span>${esc(x.title)}</div>
          <div class="when">${esc(ago(x.started))}${x.error ? " · " + esc(x.error.split("\n")[0]) : ""}</div>
        </button>`).join("") : `<div class="note" style="margin:8px">Nothing yet.</div>`}</div>
      <div class="task-output">${t ? `
        <div class="row"><b>${esc(t.title)}</b><span class="spacer" style="flex:1"></span>
        ${t.running ? `<button class="btn danger" data-cancel="${t.id}">Cancel</button>` : ""}</div>
        <pre class="output" id="task-output"></pre>` : ""}</div>
    </div>`;
  if (t) paintTaskOutput(t);
}

function paintTaskOutput(t) {
  const el = $("#task-output");
  if (!el || !t) return;
  const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 30;
  el.textContent = (state.taskOutput[t.id] || "") + (t.error ? `\n✗ ${t.error}\n` : t.running ? "" : "\n✓ done\n");
  if (atEnd) el.scrollTop = el.scrollHeight;
}

// --- configuration -----------------------------------------------------------------------------------

async function renderConfig(main) {
  if (!state.config) {
    main.innerHTML = `<div class="scroll"><div class="note">Loading…</div></div>`;
    try {
      state.config = await api().ReadConfig();
      state.configDraft = { devenv: state.config.devenv, env: state.config.env };
    } catch (e) {
      main.innerHTML = `<div class="scroll"><div class="note error">${esc(e)}</div></div>`;
      return;
    }
  }
  const d = state.configDraft;
  const dirty = d.devenv !== state.config.devenv || d.env !== state.config.env;
  const ws = state.workspace || {};
  main.innerHTML = `<div class="head">
      <div class="title-row"><h1>Configuration</h1><span class="full-name selectable">${esc(state.config.root)}</span><span class="spacer"></span>
        <label class="check"><input type="checkbox" id="notif" ${ws.notifications ? "checked" : ""}> Notifications</label>
        <button class="btn" data-action="choose-workspace">Change workspace…</button>
        <button class="btn danger" data-action="reset" title="Stop the stack and delete its volumes: the database is installed afresh on the next start">Delete data…</button></div>
      <div class="facts"><span>Services, builds, routes and environments: <b>devenv.yaml</b> (committed, shared)</span><span>Your values and keys: <b>.env</b> (yours, not committed)</span>${ws.developer ? `<span>DEVELOPER = <b>${esc(ws.developer)}</b></span>` : ""}</div>
    </div>
    <div class="tabs">
      <button class="tab ${state.configTab === "devenv" ? "active" : ""}" data-config-tab="devenv">devenv.yaml</button>
      <button class="tab ${state.configTab === "env" ? "active" : ""}" data-config-tab="env">.env</button>
      <button class="tab ${state.configTab === "example" ? "active" : ""}" data-config-tab="example">.env.example</button>
    </div>
    <div class="editor">
      <div id="config-msg"></div>
      <textarea id="config-text" spellcheck="false" ${state.configTab === "example" ? "readonly" : ""}>${esc(state.configTab === "example" ? state.config.example : d[state.configTab])}</textarea>
      <div class="row">
        <button class="btn primary" data-config="save" ${dirty ? "" : "disabled"}>Save (Ctrl+S)</button>
        <button class="btn" data-config="check">Check</button>
        <button class="btn" data-config="revert" ${dirty ? "" : "disabled"}>Revert</button>
        <span class="small" style="color:var(--faint)">Saved changes apply on the next start, update or restart; running containers are not touched.</span>
      </div>
    </div>`;
}

async function configAction(kind) {
  const d = state.configDraft;
  const msg = $("#config-msg");
  try {
    if (kind === "check") {
      await api().CheckConfig(d.devenv, d.env);
      msg.innerHTML = `<div class="note info">devenv.yaml and .env are valid.</div>`;
    } else if (kind === "save") {
      await api().SaveConfig(d.devenv, d.env);
      state.config.devenv = d.devenv;
      state.config.env = d.env;
      await refreshWorkspace();
      render();
      toast("Configuration saved", "It applies on the next start, update or restart.");
    } else if (kind === "revert") {
      state.configDraft = { devenv: state.config.devenv, env: state.config.env };
      render();
    }
  } catch (e) {
    msg.innerHTML = `<div class="note error">${esc(e)}</div>`;
  }
}

// --- events from Go ------------------------------------------------------------------------------------

function onStatus(services) {
  const before = JSON.stringify(state.services);
  state.services = services || [];
  if (leaveWelcome()) return render();
  if (JSON.stringify(state.services) === before) return;
  renderSidebar();
  if (state.view === "service") refreshService();
}

function onTaskStart(t) {
  state.tasks.unshift(t);
  state.taskOutput[t.id] = "";
  if (state.view !== "activity") state.unseenTasks++;
  rerenderForTasks();
}

function onTaskOutput({ id, text }) {
  state.taskOutput[id] = (state.taskOutput[id] || "") + text;
  if (state.view === "activity" && state.selectedTask === id) paintTaskOutput(state.tasks.find((t) => t.id === id));
  if (state.view === "service" && state.tab === "build") renderBuildOutput();
}

function onTaskDone(t) {
  const i = state.tasks.findIndex((x) => x.id === t.id);
  if (i >= 0) state.tasks[i] = t;
  if (t.error && t.error !== "cancelled") toast(`${t.title} failed`, t.error.split("\n")[0], "error");
  if (t.service === state.env.service || t.service === "*") state.env.service = null;
  rerenderForTasks();
}

function rerenderForTasks() {
  renderSidebar();
  if (state.view === "activity") renderActivity($("#main"));
  else if (state.view === "service") {
    refreshService();
    if (state.tab === "build") renderTab();
    if (state.tab === "env" && !state.env.service) renderTab();
  }
}

// --- user input ----------------------------------------------------------------------------------------

document.addEventListener("mousedown", (ev) => {
  if (!ev.target.closest(".combo, [data-branches]")) closeBranches();
});

document.addEventListener("click", async (ev) => {
  if (ev.target.id === "ref-input" && state.branches[state.selected]) return openBranches();
  const el = ev.target.closest("button, [data-open], #workspace");
  if (!el) return;
  const d = el.dataset;
  const name = state.selected;

  if (el.id === "workspace") return chooseWorkspace();
  if (el.id === "gateway-link" && state.workspace) return api().OpenURL(state.workspace.gatewayUrl);
  if (d.open) return api().OpenURL(d.open);
  if (d.select) {
    state.view = "service";
    if (state.selected !== d.select) {
      state.selected = d.select;
      state.env.service = null;
    }
    return render();
  }
  if (d.view) {
    state.view = d.view;
    if (d.view === "config") state.config = null;
    return render();
  }
  if (d.tab) { state.tab = d.tab; return render(); }
  if (d.task) { state.selectedTask = d.task; return renderActivity($("#main")); }
  if (d.cancel) return api().CancelTask(d.cancel);
  if (d.configTab) {
    state.configTab = d.configTab;
    return render();
  }
  if (d.config) return configAction(d.config);

  switch (d.action) {
    case "up": return task("Up");
    case "down": return task("Down");
    case "update-all": return task("UpdateAll");
    case "choose-workspace": return chooseWorkspace();
    case "reset":
      if (await api().Confirm("Delete the stack's data?", "The stack stops and its database and other volumes are deleted. The next start installs them afresh (after a schema change, say).")) return task("Reset");
      return;
  }

  const s = svc(name);
  switch (d.op) {
    case "start": return task("Start", name);
    case "stop": return task("Stop", name);
    case "restart": return task("Restart", name);
    case "update": state.tab = s && s.built ? "build" : state.tab; render(); return task("Update", name, "");
    case "pin": return task("Pin", name, !s.pinned);
    case "enable": return task("Enable", name, true);
    case "disable":
      if (await api().Confirm(`Turn ${s.label} off?`, "Its container is removed; turn it on again any time.")) return task("Enable", name, false);
      return;
  }

  if (d.log === "clear") { Object.assign(state.logs, { lines: [], older: "cleared" }); return paintLog(); }
  if (d.log === "older") return loadOlder();
  if (d.log === "save") return call("SaveText", `${name}.log`, state.logs.lines.map((line) => line.text).join("\n") + "\n");

  if (d.copy) {
    await call("CopyText", d.copy === "intellij" ? state.env.host.intellij : state.env.host.dotenv);
    return toast("Copied", d.copy === "intellij" ? "Paste it into the run configuration's Environment variables." : "As KEY=value lines.");
  }
  if ("saveEnv" in d) return call("SaveText", `${name}.env`, state.env.host.dotenv + "\n");
  if ("envReset" in d) {
    state.env.service = null;
    return task("SetEnv", name, { [d.envReset]: null });
  }
  if ("envAdd" in d) {
    const k = $("#env-new-key").value.trim();
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(k)) return toast("Not a variable name", k || "(empty)", "error");
    state.env.edits[k] = $("#env-new-value").value;
    state.env.docker.push({ key: k, value: "", base: "", inBase: false, overridden: false });
    return renderTab();
  }
  if ("envApply" in d) {
    const edits = state.env.edits;
    state.env.service = null;
    return task("SetEnv", name, edits);
  }
  if ("envDiscard" in d) { state.env.edits = {}; state.env.service = null; return renderTab(); }

  if ("branches" in d) return state.branchMenu.service === name ? closeBranches() : loadBranches(name);
  if (d.branch) return pickBranch(d.branch);
  if ("buildUpdate" in d) return task("Update", name, $("#ref-input").value.trim());
  if ("refSave" in d) {
    await call("SetRef", name, $("#ref-input").value.trim());
    return toast("Saved", `${s.label} builds from ${$("#ref-input").value.trim() || "devenv.yaml's ref"} on the next update.`);
  }
  if ("refReset" in d) {
    // Whatever is in the box goes; it follows the ref from here on (refreshBuild).
    $("#ref-input").value = $("#build-cards").dataset.ref;
    await call("SetRef", name, "");
    return toast("Back to devenv.yaml's ref", "It applies on the next update.");
  }
});

document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (t.id === "log-filter") {
    state.logs.filter = t.value;
    return paintLog();
  }
  if (t.id === "ref-input" && state.branches[state.selected]) return openBranches(t.value);
  if (t.dataset.env !== undefined) {
    const v = state.env.docker.find((x) => x.key === t.dataset.env);
    if (v && t.value === v.value) delete state.env.edits[v.key];
    else state.env.edits[t.dataset.env] = t.value;
    t.classList.toggle("changed", t.dataset.env in state.env.edits);
    const dirty = Object.keys(state.env.edits).length > 0;
    $("[data-env-apply]").disabled = !dirty;
    $("[data-env-discard]").disabled = !dirty;
    return;
  }
  if (t.id === "config-text" && state.configTab !== "example") {
    state.configDraft[state.configTab] = t.value;
    const dirty = state.configDraft.devenv !== state.config.devenv || state.configDraft.env !== state.config.env;
    $("[data-config=save]").disabled = !dirty;
    $("[data-config=revert]").disabled = !dirty;
  }
});

document.addEventListener("change", (ev) => {
  const t = ev.target;
  const l = state.logs;
  if (t.id === "log-follow") { l.follow = t.checked; if (l.follow) paintLog(); }
  if (t.id === "log-wrap") { l.wrap = t.checked; $("#log").classList.toggle("wrap", l.wrap); }
  if (t.id === "log-errors") { l.errorsOnly = t.checked; paintLog(); }
  if (t.id === "notif") { api().SetNotifications(t.checked); state.workspace.notifications = t.checked; }
});

document.addEventListener("keydown", (ev) => {
  const mod = ev.ctrlKey || ev.metaKey;
  if (mod && ev.key === "f" && $("#log-filter")) { ev.preventDefault(); $("#log-filter").focus(); }
  if (mod && ev.key === "s" && state.view === "config") { ev.preventDefault(); configAction("save"); }
  if (ev.target.id === "ref-input" && state.branchMenu.service === state.selected) {
    const m = state.branchMenu, shown = matchingBranches();
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      ev.preventDefault();
      m.active = Math.max(0, Math.min(shown.length - 1, m.active + (ev.key === "ArrowDown" ? 1 : -1)));
      paintBranches();
    }
    if (ev.key === "Enter" && shown[m.active]) pickBranch(shown[m.active]);
    if (ev.key === "Escape" || ev.key === "Tab") closeBranches();
  }
  // Tab indents in the editor instead of leaving it.
  if (ev.key === "Tab" && ev.target.id === "config-text" && !ev.target.readOnly) {
    ev.preventDefault();
    const t = ev.target;
    const s = t.selectionStart;
    t.setRangeText("  ", s, t.selectionEnd, "end");
    t.dispatchEvent(new Event("input", { bubbles: true }));
  }
});

// A scrolled-up log stops following; scrolled to the end, it follows again.
document.addEventListener("scroll", (ev) => {
  if (ev.target.id !== "log") return;
  const el = ev.target;
  const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 8;
  if (atEnd !== state.logs.follow) {
    state.logs.follow = atEnd;
    const box = $("#log-follow");
    if (box) box.checked = atEnd;
  }
  fillLog();
}, true);

// --- startup -------------------------------------------------------------------------------------------

async function chooseWorkspace() {
  try {
    state.workspace = await api().ChooseWorkspace();
  } catch (e) {
    toast("Not a workspace", String(e), "error");
  }
  state.config = null;
  state.view = state.workspace && !state.workspace.error ? "service" : "welcome";
  state.services = [];
  render();
}

async function refreshWorkspace() {
  state.workspace = await api().Workspace();
  const banner = $("#banner");
  banner.textContent = state.workspace.dockerError || "";
  banner.classList.toggle("hidden", !state.workspace.dockerError);
}

async function boot() {
  on("status", onStatus);
  on("status:error", (e) => {
    $("#banner").textContent = e;
    $("#banner").classList.remove("hidden");
  });
  on("task:start", onTaskStart);
  on("task:output", onTaskOutput);
  on("task:done", onTaskDone);
  on("logs:output", ({ id, text }) => { if (id === state.logs.id) appendLog(text); });
  on("logs:end", ({ id }) => {
    if (id !== state.logs.id) return;
    if (state.logs.rest) appendLog("\n");
    state.logs.ended = true;
    state.logs.id = null;
    paintLog();
    // Reconnects once the container runs again.
    const name = state.logs.service;
    const retry = setInterval(() => {
      const s = svc(name);
      if (state.logs.service !== name) return clearInterval(retry);
      if (s && s.container && s.container.state === "running") {
        clearInterval(retry);
        state.logs.service = null;
        if (state.view === "service" && state.selected === name && state.tab === "logs") renderTab();
      }
    }, 2000);
  });
  on("notice", ({ title, body }) => toast(title, body));

  await refreshWorkspace();
  state.tasks = (await api().Tasks()) || [];
  if (state.workspace.error) {
    state.view = state.workspace.root ? "welcome" : "welcome";
  }
  leaveWelcome();
  render();
  try { onStatus(await api().Status()); } catch (e) { /* the banner says why */ }
  setInterval(async () => {
    if (!state.workspace || state.workspace.error) return;
    try {
      state.stats = (await api().Stats()) || {};
      renderSidebar();
      if (state.view === "service") refreshService();
    } catch (e) { /* stats are a nicety */ }
  }, 5000);
  setInterval(async () => {
    if (!state.workspace || !state.workspace.dockerError) return;
    await refreshWorkspace();
  }, 5000);
}

window.addEventListener("DOMContentLoaded", boot);
