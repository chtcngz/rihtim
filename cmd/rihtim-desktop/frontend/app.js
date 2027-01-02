// Rıhtım desktop: plain JavaScript over the Go side (window.go.main.App) and its events
// (window.runtime). No framework, no build step: the folder is embedded as it is.
"use strict";

const api = () => (typeof diagCalls === "function" ? diagCalls(window.go.main.App) : window.go.main.App);
const on = (name, fn) => window.runtime.EventsOn(name, fn);

// Lines kept of a followed log, and of one the developer reads back or searches in.
const MAX_LOG_LINES = 5000;
const MAX_OLDER_LINES = 20000;

// A click on a modal's backdrop closes it, but only when the press started on that backdrop too:
// a text selection dragged from an input out onto the backdrop also ends in a click there, and
// must not throw away what was typed. Capture on window runs before every modal's own handler.
let pressedOn = null;
window.addEventListener("mousedown", (ev) => { pressedOn = ev.target; }, true);
window.addEventListener("click", (ev) => {
  const t = ev.target;
  if (t && t.classList && t.classList.contains("modal-back") && pressedOn !== t) ev.stopImmediatePropagation();
}, true);
const WHERE = {
  docker: "Docker",
  host: __("Your machine"),
  pinned: __("Pinned, not running"),
  paused: __("Paused"),
  stopped: __("Stopped"),
  down: __("Down"),
  restarting: __("Restarting (crash loop)"),
  done: __("Completed"),
  missing: __("Not started"),
  off: __("Off"),
};

const state = {
  workspace: null,
  services: [],
  statusLoaded: false,    // the workspace's services were read once: until then the sidebar shows placeholders
  // What running containers do not see yet ({drift: {service: {files, config}}}), and the services
  // that import Keycloak realms ({realm: {service: true}}): the facts event.
  facts: { drift: {}, realm: {} },
  stats: {},
  hidden: false,          // the window is hidden in the tray: no stats are read meanwhile
  trayReady: false,       // the tray's icon is there (its event; the workspace's read says so too)
  view: "welcome",        // service | activity | config | welcome | workspaces | import | docker (docker.js) | extensions (plugins.js) | tools (tools.js) | container | project (engine.js)
  workspaces: [],         // the workspaces this machine knows
  imp: null,              // the import being set up: {source, opts, plan, error, planning}
  selected: null,         // service name
  // The open tab (logs | terminal | env | build | files | yaml | traefik) is each service's own:
  // Logs at first, then the one left open there.
  tabs: {},
  get tab() { return this.tabs[this.selected] || "logs"; },
  set tab(v) { this.tabs[this.selected] = v; },
  tasks: [],              // newest first
  taskOutput: {},         // id -> text (live)
  selectedTask: null,
  unseenTasks: 0,
  activityTab: "tasks",   // tasks | audit | app (applogs.js)
  audit: [],
  auditFilter: { action: "", search: "" },
  auditLoaded: false,
  // The service's log (a log view: see logs below). older: more | loading | start (of the log) | limit |
  // failed | cleared; stream counts the logs opened; next: the level a source's lines go on with.
  logs: { box: "log", id: null, service: null, stream: 0, settled: false, lines: [], view: [], next: {}, rest: "", older: "more", filter: "", regex: false, context: 0, level: "", follow: true, wrap: false, time: false, ended: false },
  branches: {},           // service -> [branches]
  branchMenu: { service: null, filter: "", active: -1, loading: false }, // service: whose menu is open
  env: { service: null, docker: [], edits: {}, host: null },
  files: { service: null },  // the service's files: {service, data, path, content, draft, error, msg, open}
  newFile: null,             // the new-file dialog: {kind, dir, name, path, target, ro, error}
  yaml: { service: null },   // the service's part of rihtim.yaml: {service, data, draft, error, msg, view}
  traefik: { data: null, error: "", loading: false },
  profiles: [],           // the compose profiles: [{name, on, services}]
  trace: { url: "", data: null, loading: false }, // a request followed through its route (Traefik tab)
  config: null,           // {rihtim, env, example}
  configTab: "rihtim",
  configDraft: null,
  wsMenuOpen: false,      // sidebar workspace switcher dropdown
  svcMenuOpen: false,     // service header Restart split menu
  cfgExportOpen: false,   // configuration header Export menu
};

// Shared crisp 14px stroke SVG icons (used across sidebar, service header, Docker tables, logs, modals).
const IC = {
  docker: `<svg class="ic" viewBox="0 0 16 16"><rect x="2" y="2.5" width="5" height="4.5" rx="1" fill="none" stroke="currentColor" stroke-width="1.4"/><rect x="9" y="2.5" width="5" height="4.5" rx="1" fill="none" stroke="currentColor" stroke-width="1.4"/><rect x="2" y="9" width="12" height="4.5" rx="1" fill="none" stroke="currentColor" stroke-width="1.4"/></svg>`,
  user: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 8.2a2.7 2.7 0 1 0 0-5.4 2.7 2.7 0 0 0 0 5.4zM2.9 13.4c.5-2.3 2.5-3.5 5.1-3.5s4.6 1.2 5.1 3.5" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/></svg>`,
  signout: `<svg class="ic" viewBox="0 0 16 16"><path d="M6.5 3H3.6v10h2.9M7 8h6M10.6 5.4L13.2 8l-2.6 2.6" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  play: `<svg class="ic" viewBox="0 0 16 16"><path d="M4.5 3l8.5 5-8.5 5z" fill="currentColor"/></svg>`,
  stop: `<svg class="ic ic-stop" viewBox="0 0 16 16"><rect x="3.5" y="3.5" width="9" height="9" rx="1.6" fill="currentColor"/></svg>`,
  pause: `<svg class="ic" viewBox="0 0 16 16"><rect x="3.5" y="3" width="3.2" height="10" rx="1" fill="currentColor"/><rect x="9.3" y="3" width="3.2" height="10" rx="1" fill="currentColor"/></svg>`,
  restart: `<svg class="ic" viewBox="0 0 16 16"><path d="M13 8a5 5 0 1 1-1.5-3.5M13 2.5v3h-3" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  update: `<svg class="ic" viewBox="0 0 16 16"><path d="M13 8a5 5 0 0 1-8.5 3.5M3 8a5 5 0 0 1 8.5-3.5M11.5 2v2.5H9M4.5 14v-2.5H7" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  recreate: `<svg class="ic" viewBox="0 0 16 16"><path d="M2.5 5.5L8 2.5l5.5 3v5L8 13.5l-5.5-3zM8 8.5v5M2.5 5.5L8 8.5l5.5-3" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>`,
  logs: `<svg class="ic" viewBox="0 0 16 16"><path d="M2.5 4h11M2.5 8h8M2.5 12h11" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>`,
  terminal: `<svg class="ic" viewBox="0 0 16 16"><path d="M2.5 4.5L6.5 8l-4 3.5M8 11.5h5.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  folder: `<svg class="ic" viewBox="0 0 16 16"><path d="M1.8 4.2A1.4 1.4 0 0 1 3.2 2.8h3l1.5 1.5h5.1a1.4 1.4 0 0 1 1.4 1.4v6.5a1.4 1.4 0 0 1-1.4 1.4H3.2a1.4 1.4 0 0 1-1.4-1.4z" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>`,
  file: `<svg class="ic" viewBox="0 0 16 16"><path d="M4 2.2h5.2L12.8 5.8v8H4zM9 2.2v3.8h3.8" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>`,
  json: `<svg class="ic" viewBox="0 0 16 16"><path d="M5.5 3.2C4 3.2 4 4.8 4 6.2S3 8 2.5 8c.5 0 1.5 0 1.5 1.8s0 3 1.5 3M10.5 3.2C12 3.2 12 4.8 12 6.2S13 8 13.5 8c-.5 0-1.5 0-1.5 1.8s0 3-1.5 3" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round"/></svg>`,
  trash: `<svg class="ic" viewBox="0 0 16 16"><path d="M3 4.5h10M6 4.5V3h4v1.5M4.8 4.5l.6 8.6h5.2l.6-8.6" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  more: `<svg class="ic" viewBox="0 0 16 16"><circle cx="3.5" cy="8" r="1.25" fill="currentColor"/><circle cx="8" cy="8" r="1.25" fill="currentColor"/><circle cx="12.5" cy="8" r="1.25" fill="currentColor"/></svg>`,
  copy: `<svg class="ic" viewBox="0 0 16 16"><rect x="5" y="5" width="8" height="8.5" rx="1.4" fill="none" stroke="currentColor" stroke-width="1.45"/><path d="M3 10.8V3.6A1.4 1.4 0 0 1 4.4 2.2h6.8" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round"/></svg>`,
  download: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 2.5v7.8M4.8 7.4L8 10.6l3.2-3.2M3 13.2h10" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  upload: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 10.5V2.7M4.8 5.6L8 2.4l3.2 3.2M3 13.2h10" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  restore: `<svg class="ic" viewBox="0 0 16 16"><path d="M3 8a5 5 0 1 0 1.5-3.5M3 2.5v3h3" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  edit: `<svg class="ic" viewBox="0 0 16 16"><path d="M10.8 2.8l2.4 2.4L5.6 12.8 2.8 13.2l.4-2.8z" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>`,
  plus: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 3v10M3 8h10" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>`,
  switchIde: `<svg class="ic" viewBox="0 0 16 16"><rect x="2.2" y="3" width="11.6" height="7.6" rx="1.4" fill="none" stroke="currentColor" stroke-width="1.45"/><path d="M1.5 13h13" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`,
  external: `<svg class="ic-sm" viewBox="0 0 16 16"><path d="M6.5 3.5H3.5v9h9v-3M9.5 2.5h4v4M13.3 2.7L7.5 8.5" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  anchor: `<svg class="ic" viewBox="0 0 16 16"><circle cx="8" cy="4" r="1.6" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M8 5.6v7.6M5 8h6M3.2 10a4.8 4.8 0 0 0 9.6 0" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/></svg>`,
  clock: `<svg class="ic" viewBox="0 0 16 16"><circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="1.45"/><path d="M8 5v3.2l2.2 1.4" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  eye: `<svg class="ic" viewBox="0 0 16 16"><path d="M1.6 8S4 3.8 8 3.8 14.4 8 14.4 8 12 12.2 8 12.2 1.6 8 1.6 8z" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/><circle cx="8" cy="8" r="1.9" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  link: `<svg class="ic" viewBox="0 0 16 16"><path d="M6.6 9.4a2.7 2.7 0 0 0 3.9 0l2.1-2.1a2.75 2.75 0 0 0-3.9-3.9l-.9.9M9.4 6.6a2.7 2.7 0 0 0-3.9 0L3.4 8.7a2.75 2.75 0 0 0 3.9 3.9l.9-.9" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  unlink: `<svg class="ic" viewBox="0 0 16 16"><path d="M9 4.1l.6-.6a2.75 2.75 0 0 1 3.9 3.9l-1.4 1.4M7 11.9l-.6.6a2.75 2.75 0 0 1-3.9-3.9l1.4-1.4M3 3l10 10" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  diff: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 2.6v6M5 5.6h6M5 12.8h6" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  cpu: `<svg class="ic" viewBox="0 0 16 16"><rect x="4.2" y="4.2" width="7.6" height="7.6" rx="1.2" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/><path d="M6.4 1.8v2.4M9.6 1.8v2.4M6.4 11.8v2.4M9.6 11.8v2.4M1.8 6.4h2.4M1.8 9.6h2.4M11.8 6.4h2.4M11.8 9.6h2.4" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  layers: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 2.4l6 3-6 3-6-3zM2 8.3l6 3 6-3M2 11l6 3 6-3" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  tag: `<svg class="ic" viewBox="0 0 16 16"><path d="M2.4 2.6h5l6.2 6.2-4.8 4.8-6.4-6.4z" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/><circle cx="5.3" cy="5.5" r=".9" fill="currentColor"/></svg>`,
  search: `<svg class="ic" viewBox="0 0 16 16"><circle cx="7" cy="7" r="4.2" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/><path d="M10.2 10.2l3.3 3.3" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  power: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 2.4v5.2M5 4.2a4.8 4.8 0 1 0 6 0" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`,
};

// Shape + color accessible status indicator for sidebar rows and legend.
function statusIconHTML(w) {
  const inner = w === "host" ? `<svg width="9" height="9" viewBox="0 0 16 16"><rect x="2" y="3" width="12" height="8" rx="1.3" fill="none" stroke="currentColor" stroke-width="2"/><path d="M1 13h14" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>`
    : (w === "down" || w === "restarting") ? "!"
    : (w === "paused" || w === "pinned") ? "‖"
    : w === "done" ? "✓" : "";
  return `<span class="st-ic ${w}">${inner}</span>`;
}

// Compact memory format for sidebar rows (full CPU + Mem stays in the row tooltip).
function compactMem(mem) {
  if (!mem) return "";
  return String(mem).replace(/\s*(MiB|MB)$/i, "M").replace(/\s*(GiB|GB)$/i, "G").replace(/\s*(KiB|KB)$/i, "K").replace(/\.0([KMG])$/, "$1");
}

// The folder the Configuration screen shows: the project's own, where the workspace is linked to it.
const cfgDir = () => (state.workspace && state.workspace.dir) || state.config.root;

function shortPath(p) {
  if (!p) return "";
  const parts = String(p).replace(/[\\/]+$/, "").split(/[\\/]/);
  return parts.length > 3 ? "…/" + parts.slice(-3).join("/") : parts.join("/");
}

// --- helpers -------------------------------------------------------------------------------------

const $ = (sel, root = document) => root.querySelector(sel);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const svc = (name) => state.services.find((s) => s.name === name);
// A part still loading: a spinner with what it waits for.
const loadingNote = (text = __("Loading…")) => `<div class="note loading-note"><span class="spinner"></span>${esc(text)}</div>`;
// The sidebar's services until they are read: placeholder rows where they will come (as index.html has them).
const SKEL_WIDTHS = [62, 48, 70, 55, 40, 66];
const servicesSkeleton = () => `<div class="skel-list" aria-label="${__("Loading the services")}"><div class="skel skel-title"></div>${
  SKEL_WIDTHS.map((w) => `<div class="skel-row"><span class="skel skel-dot"></span><span class="skel skel-line" style="width:${w}%"></span></div>`).join("")}</div>`;
// The gateway's service: the project's Traefik service, or Rıhtım's own.
const gatewayName = () => (state.services.find((s) => s.gateway) || { name: "gateway" }).name;
const busy = (name) => state.tasks.some((t) => t.running && (t.service === name || t.service === "*"));

// What is being started in the open workspace: Stop ends it first instead of waiting for it (the
// backend's yields). name: of that service, "*": anything.
const startsUnderWay = (name = "*") => state.tasks.filter((t) => t.running && t.starts && t.root === ((state.workspace || {}).root || "")
  && (name === "*" || t.service === name));
// Stop is refused: a task holds the service (the stack) that Stop does not end.
const stopBlocked = (name) => {
  const ends = startsUnderWay(name);
  return state.tasks.some((t) => t.running && (t.service === name || t.service === "*") && !ends.includes(t));
};

// Scopes busy spinners to the services an active task actually touches, leaving already-running
// services calm during "Start the stack" and unaffected operations.
function serviceBusy(s) {
  if (!s) return false;
  for (const t of state.tasks) {
    if (!t.running) continue;
    if (t.service === s.name) return true;
    if (t.service !== "*") continue;
    if (t.title === "Start the stack") {
      if (s.enabled && !["docker", "host", "pinned", "done", "paused"].includes(baseWhere(s))) return true;
    } else if (t.title === "Stop the stack") {
      if (s.container && (s.container.state === "running" || s.container.state === "restarting" || s.container.state === "paused")) return true;
    } else if (t.title === "Update the built services") {
      if (s.enabled && s.built) return true;
    } else if (t.title.startsWith("Turn on the profile ") || t.title.startsWith("Turn off the profile ")) {
      const pName = t.title.replace(/^Turn (on|off) the profile /, "");
      if ((s.profiles || []).includes(pName)) return true;
    } else {
      return true;
    }
  }
  return false;
}

function ago(iso) {
  const t = Date.parse(iso);
  // Go's zero time ("0001-01-01T00:00:00Z") parses to a large negative number: treat it as unset.
  if (!t || t < 0) return "";
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 60) return __("just now");
  if (s < 3600) return `${__("{0} min ago", Math.floor(s / 60))}`;
  if (s < 86400) return `${__("{0} h ago", Math.floor(s / 3600))}`;
  return `${__("{0} d ago", Math.floor(s / 86400))}`;
}

function baseWhere(s) {
  if (s.where === "docker" && s.container && s.container.health === "starting") return "starting";
  return s.where;
}

// Where a service is, as shown: while a task starts it (the stack's start, its own), one not running
// yet is starting, not red: red is for a container that failed on its own.
function displayWhere(s) {
  const w = baseWhere(s);
  if ((w === "down" || w === "restarting" || w === "missing" || w === "stopped") && s.enabled && serviceStarting(s)) return "starting";
  return w;
}

function serviceStarting(s) {
  return state.tasks.some((t) => t.running && (t.service === s.name || t.service === "*")
    && /^(Start|Restart|Reset|Update|Apply|Turn on)/.test(t.title)) && serviceBusy(s);
}

function toast(title, body = "", kind = "") {
  const el = document.createElement("div");
  el.className = `toast ${kind}`;
  el.innerHTML = `<div class="tt">${esc(title)}</div>${body ? `<div class="tb">${esc(body)}</div>` : ""}`;
  if (kind === "error" && typeof diagOnToast === "function") diagOnToast(el, title, body);
  $("#toasts").appendChild(el);
  setTimeout(() => el.remove(), kind ? 9000 : 5000);
}

async function call(fn, ...args) {
  try {
    return await api()[fn](...args);
  } catch (e) {
    toast(__("Could not do that"), String(e), "error");
    throw e;
  }
}

// Starts an operation; its progress shows in Activity and the service's Build tab.
async function task(fn, ...args) {
  try {
    await api()[fn](...args);
    return true;
  } catch (e) {
    toast(__("Could not start"), String(e), "error");
    return false;
  }
}

// Starts an operation on the whole stack (Start all, Update, Restart, Stop) and opens it in Activity:
// its output is what the developer watches next.
async function stackTask(fn, ...args) {
  let id;
  try {
    id = await api()[fn](...args);
  } catch (e) {
    return toast(__("Could not start"), String(e), "error");
  }
  if (!id) return;
  state.view = "activity";
  state.activityTab = "tasks";
  state.selectedTask = id;
  render();
}

// --- rendering: sidebar ----------------------------------------------------------------------------

// A service of compose profiles that are all off is not in the stack (as with docker compose): not
// listed until one of them is on. One turned on by hand stays.
function profileHidden(s) {
  return !!s && !s.enabled && (s.profiles || []).length > 0
    && !s.profiles.some((p) => state.profiles.some((x) => x.name === p && x.on));
}

// The service to show when the selected one is gone or left the list.
function firstVisible() {
  const shown = state.services.filter((s) => !profileHidden(s));
  const s = shown.find((x) => !x.generated && x.switch) || shown[0] || state.services[0];
  return s ? s.name : null;
}

function renderWorkspaceSwitcher() {
  const host = $("#ws-switcher");
  if (!host) return;
  const ws = state.workspace || {};
  const enabled = state.services.filter((s) => s.enabled && !s.idle && !profileHidden(s));
  const up = enabled.filter((s) => ["docker", "host", "done"].includes(displayWhere(s))).length;
  const anyFail = enabled.some((s) => ["down", "restarting"].includes(displayWhere(s)));
  const dotCls = ws.error ? "down" : anyFail ? "down" : up > 0 ? "docker" : enabled.length ? "stopped" : "missing";
  const name = ws.project || (ws.root ? baseName(ws.root) : __("Docker"));
  const subParts = [];
  if (ws.baseProject) subParts.push(`${__("from {0}", ws.baseProject)}`);
  if (ws.serverName) subParts.push(__("on {0}", ws.serverName));
  if (ws.error) subParts.push(__("cannot load"));
  else if (!state.statusLoaded && ws.root) subParts.push(__("loading…"));
  else if (enabled.length) subParts.push(__("{0}/{1} running", up, enabled.length));
  else if (ws.root) subParts.push(__("no services"));
  else subParts.push(__("click to create or open"));
  // No workspace is not a fault: Docker's containers are there without one.
  const none = typeof enOn === "function" && enOn();
  if (none) subParts.splice(0, subParts.length, enSummary());
  const curRoot = (ws.root || "").toLowerCase();
  const wsKey = kmShort("nav.workspaces");
  const list = state.workspaces || [];
  host.innerHTML = `<button class="ws-switch-btn ${state.wsMenuOpen ? "open" : ""}" data-ws-menu title="${none ? __("Docker's own view: no workspace is open") : __("Active workspace: {0}", esc(ws.dir || ws.root || "none"))}${wsKey ? ` (${wsKey})` : ""}">
      <span class="dot ${none ? "missing" : dotCls}"></span>
      <span class="ws-switch-info">
        <span class="ws-switch-name">${esc(name)}</span>
        <span class="ws-switch-sub">${esc(subParts.join(" · "))}</span>
      </span>
      <span class="ws-switch-chev">▾</span>
    </button>
    ${state.wsMenuOpen ? `<div class="ws-switch-menu" role="menu">
      <button class="ws-menu-item ${none ? "current" : ""}" data-docker-view>
        <span class="ws-menu-ic">${IC.docker}</span>
        <span class="ws-menu-body">
          <span class="ws-menu-top"><b>${__("Docker")}</b>${none ? `<span class="tag on" style="margin-left:auto">${__("open")}</span>` : ""}</span>
          <span class="ws-menu-note">${__("All containers, without a workspace")}</span>
        </span>
      </button>
      <div class="ws-menu-sep"></div>
      <div class="ws-menu-head">${__("Workspaces")}</div>
      ${list.length ? list.map((w) => {
        const isCur = w.root.toLowerCase() === curRoot;
        return `<button class="ws-menu-item ${isCur ? "current" : ""} ${w.missing ? "missing" : ""}" ${isCur || w.missing ? "" : `data-ws-open="${esc(w.root)}"`} ${isCur ? 'data-ws-close-menu' : ""} ${w.missing ? "disabled" : ""}>
          <span class="dot ${isCur ? dotCls : w.missing ? "off" : "missing"}"></span>
          <span class="ws-menu-body">
            <span class="ws-menu-top"><b>${esc(w.name)}</b>${w.base ? `<span class="tag">${__("from {0}", esc(w.base))}</span>` : ""}${isCur ? `<span class="tag on" style="margin-left:auto">${__("open")}</span>` : ""}${w.missing ? `<span class="tag">${__("missing")}</span>` : ""}</span>
            <span class="ws-menu-path">${esc(shortPath(w.dir || w.root))}</span>
          </span>
        </button>`;
      }).join("") : `<div class="small dim" style="padding:6px 8px">${__("No workspaces saved yet.")}</div>`}
      <div class="ws-menu-sep"></div>
      <button class="ws-menu-act accent" data-action="open-project">${IC.anchor}${__("Open a ready project…")}</button>
      <button class="ws-menu-act accent" data-action="new-workspace">${IC.plus}${__("New workspace…")}</button>
      <button class="ws-menu-act" data-view="workspaces">${IC.folder}${__("Manage workspaces…")}</button>
    </div>` : ""}`;
}

async function toggleWsMenu(open) {
  state.wsMenuOpen = open !== undefined ? open : !state.wsMenuOpen;
  renderWorkspaceSwitcher();
  if (state.wsMenuOpen) {
    try {
      state.workspaces = (await api().Workspaces()) || [];
      if (state.wsMenuOpen) renderWorkspaceSwitcher();
    } catch (e) { /* keep cached list */ }
  }
}

function renderSidebar() {
  const ws = state.workspace;
  const setLink = $("#settings-link");
  if (setLink) {
    setLink.classList.toggle("selected", state.view === "settings");
    setLink.title = `${__("App settings: General, Appearance and Keymap")}${kmShort("view.settings") ? ` (${kmShort("view.settings")})` : ""}`;
  }
  const tbSet = $("#tb-settings");
  if (tbSet) {
    tbSet.classList.toggle("selected", state.view === "settings");
    tbSet.title = `${__("App settings")}${kmShort("view.settings") ? ` (${kmShort("view.settings")})` : ""}`;
  }
  const evKbd = $("#everywhere-kbd");
  if (evKbd) {
    const sk = kmShort("nav.searchEverywhere");
    evKbd.title = `${__("Search Everywhere: services, files, actions and text")}${sk ? ` (${sk})` : ""}`;
  }
  const svcKbd = $("#service-jump-kbd");
  if (svcKbd) {
    const sk = kmShort("nav.services");
    svcKbd.textContent = sk || i18nKeys("Ctrl+K");
    svcKbd.title = `${__("Jump to a service")}${sk ? ` (${sk})` : ""}`;
  }
  renderWorkspaceSwitcher();
  if (typeof htWorkspaceChanged === "function") htWorkspaceChanged();
  const v = ws && ws.version ? ws.version : "";
  // A release is vX.Y.Z; a build of another branch carries its commit, a local one "dev".
  $("#app-version").textContent = !v ? "" : v === "dev" ? __("Rıhtım · dev build")
    : /^[0-9a-f]{40}$/.test(v) ? `${__("Rıhtım · build {0}", v.slice(0, 7))}` : `Rıhtım ${v}`;
  const none = typeof enOn === "function" && enOn();
  $("#app").classList.toggle("no-ws", none);
  const box = $("#service-search");
  box.placeholder = none ? __("Filter containers…") : __("Filter services…");
  if (none && svcKbd) svcKbd.title = svcKbd.title.replace(__("Jump to a service"), __("Jump to a container"));
  const byProfile = groupByProfile();
  const query = $("#service-search").value.trim().toLowerCase();
  let groups = byProfile ? profileGroups() : fileGroups();
  if (query) groups = groups.map(g => ({
    ...g, items: g.items.filter(s => (s.label + " " + s.name).toLowerCase().includes(query)),
  })).filter(g => g.items.length);
  const hiddenSvcs = state.services.filter(profileHidden);
  const hidden = hiddenSvcs.length;
  const activeProfileTask = state.tasks.find((t) => t.running && (t.title.startsWith("Turn on the profile ") || t.title.startsWith("Turn off the profile ")));
  const activeProfileName = activeProfileTask ? activeProfileTask.title.replace(/^Turn (on|off) the profile /, "") : "";
  const profileStatus = activeProfileTask ? `<div class="profiles-status"><span class="spinner"></span><span>${__("{0} {1} services…", activeProfileTask.title.startsWith("Turn off") ? __("Removing") : __("Adding"), esc(activeProfileName))}</span></div>` : "";
  // With profiles, the list can be grouped by them (each header turns its profile on or off) or by
  // the compose files; the choice is kept in the browser storage.
  const groupBy = state.profiles.length ? `<div class="group-by" role="group" title="${__("How the services are grouped")}">
      <span>${__("Group by")}</span>
      <button class="gb ${byProfile ? "on" : ""}" data-group-by="profile" title="${__("One group per compose profile; services in no profile first")}">${__("Profile")}</button>
      <button class="gb ${byProfile ? "" : "on"}" data-group-by="file" title="${__("One group per compose file")}">${__("File")}</button>
    </div>` : "";
  const profiles = !state.profiles.length ? "" : byProfile ? profileStatus : `<div class="group-title">${__("Profiles")}</div>
    <div class="profiles">${state.profiles.map((p) => {
      const runningThis = activeProfileName === p.name;
      return `<button class="chip ${p.on ? "on" : ""}" data-profile="${esc(p.name)}" ${busy("*") ? "disabled" : ""}
      title="${p.on ? __("On: click to turn it off, stopping and removing its services") : __("Off: click to add its services; Start all starts them")} — ${esc(p.services.join(", "))}">${runningThis ? `<span class="spinner"></span> ` : (p.on ? "✓ " : "")}${esc(p.name)}<span class="chip-count">${p.services.length}</span></button>`;
    }).join("")}</div>
    ${profileStatus}
    ${hidden ? `<div class="profiles-note" title="${esc(hiddenSvcs.map((s) => s.label).join(", "))}">${__("{0} hidden in off profiles ({1}{2})", hidden, esc(hiddenSvcs.slice(0, 3).map((s) => s.label).join(", ")), hidden > 3 ? ", …" : "")}</div>` : ""}`;
  const folded = foldedGroups();
  const migrate = ws && ws.migratable ? `<button class="migrate-note" data-action="migrate" title="${__("Its rihtim.yaml defines the services itself, translated from the compose files once. Imported again in place, docker compose reads the project as it is.")}">${__("Older workspace: let docker compose read the project →")}</button>` : "";
  const empty = query && !groups.length ? `<div class="note">${__("No matching services.")}</div>` : "";
  const list = $("#services");
  const loading = !state.statusLoaded && !!ws && !ws.error && !state.services.length;
  list.setAttribute("aria-busy", loading ? "true" : "false");
  if (none) morphHTML(list, enSidebarHTML(query));
  else if (loading) morphHTML(list, migrate + servicesSkeleton());
  else morphHTML(list, migrate + groupBy + profiles + groups.map((g) => {
    const p = g.profile;
    // An off profile starts folded and opens only when the developer unfolds it (kept as "open:<key>");
    // its services are not in the stack, so unfolded it names them instead of listing them.
    const off = !!p && !p.on;
    const foldKey = off ? "open:" + g.key : g.key;
    const closed = off ? !query && !folded.includes(foldKey) : !query && folded.includes(g.key);
    const up = g.items.filter((s) => ["docker", "host", "done"].includes(displayWhere(s))).length;
    const count = off ? `${__("{0} off", p.services.length)}` : `${up}/${g.items.length}`;
    const toggle = `<button class="group-title group-toggle ${off ? "profile-off" : ""}" data-group-toggle="${esc(foldKey)}" title="${__("{0} its services", closed ? __("Show") : __("Hide"))}${g.note ? ` — ${esc(g.note)}` : ""}">
      <span class="chev-g ${closed ? "" : "open"}">▸</span><span class="gname">${esc(g.name)}</span>
      <span class="gdots">${closed ? g.items.map((s) => `<span class="dot mini ${displayWhere(s)}"></span>`).join("") : ""}</span><span class="gcount">${count}</span>
    </button>`;
    const header = !p ? toggle : `<div class="group-head">${toggle}
      <button class="pswitch ${p.on ? "on" : ""}" data-profile="${esc(p.name)}" ${busy("*") ? "disabled" : ""}
        title="${p.on ? __("On: click to turn it off, stopping and removing its services") : __("Off: click to add its services; Start all starts them")} — ${esc(p.services.join(", "))}">${activeProfileName === p.name ? `<span class="spinner"></span>` : `<span class="knob"></span>`}</button>
    </div>`;
    return `
    ${header}
    ${!closed && off && !g.items.length ? `<div class="group-off-note">${__("Off: {0}. Turn it on to add them to the stack.", esc(p.services.join(", ") || __("no services")))}</div>` : ""}
    ${closed ? "" : g.items.map((s) => {
      const st = statsOf(s);
      const w = displayWhere(s);
      const isSvcBusy = serviceBusy(s);
      const meta = isSvcBusy ? `<span class="spinner"></span>`
        : w === "host" ? `<span style="color:var(--blue)">:${s.localPort}</span>`
        : st ? esc(compactMem(st.memory)) : "";
      const also = byProfile && p ? (s.profiles || []).filter((x) => x !== p.name) : [];
      const statTip = st ? ` ${__("· CPU {0}, Mem {1}", st.cpu, st.memory)}` : "";
      return `<button class="svc ${s.enabled ? "" : "off"} ${state.view === "service" && state.selected === s.name ? "selected" : ""}" data-select="${esc(s.name)}" title="${esc(s.name)} — ${esc(WHERE[s.where] || s.where)}${esc(statTip)}${also.length ? ` ${__("· also in {0}", esc(also.join(", ")))}` : ""}">
        ${statusIconHTML(w)}<span class="name">${esc(s.label)}</span><span class="meta">${driftOf(s) ? `<span class="drift-pill" title="${esc(driftTitle(s))}">↻</span>` : ""}${meta}</span>${typeof panelMarks === "function" ? panelMarks("service", s.name) : ""}
      </button>`;
    }).join("")}`;
  }).join("") + (state.services.length ? dotLegend() : "") + empty);
  const running = state.tasks.filter((t) => t.running).length;
  const badge = $("#activity-badge");
  badge.textContent = running ? `${__("{0} running", running)}` : state.unseenTasks;
  badge.classList.toggle("hidden", !running && !state.unseenTasks);
  document.querySelectorAll(".nav-item").forEach((b) => b.classList.toggle("selected", b.dataset.view === state.view));
  if (typeof htSyncSidebar === "function") htSyncSidebar();
  const blocked = !ws || !!ws.error || busy("*");
  // Everything that is on answers (in Docker, or on the developer's machine): nothing to start.
  const allUp = nothingToStart(state.services);
  const idle = allUp && state.services.some((s) => s.idle);
  const anyRunning = state.services.some((s) => s.container && (s.container.state === "running" || s.container.state === "restarting" || s.container.state === "paused"));
  const up = $("[data-action=up]"), upd = $("[data-action=update-all]"), down = $("[data-action=down]");
  const startingStack = state.tasks.some((t) => t.running && t.title === "Start the stack");
  const updatingStack = state.tasks.some((t) => t.running && t.title === "Update the built services");
  const stoppingStack = state.tasks.some((t) => t.running && t.title === "Stop the stack");
  up.disabled = blocked || allUp;
  up.innerHTML = startingStack ? `<span class="spinner"></span>${__("Starting…")}` : allUp ? `${__("✓ All running")}` : `${IC.play}${__("Start all")}`;
  up.title = idle ? __("Your services are all running, as docker compose started them. Restart makes them again behind Rıhtım's gateway") : allUp ? __("All enabled services are already running") : __("Start every service that is on; builds images it lacks");
  upd.disabled = blocked;
  upd.innerHTML = updatingStack ? `<span class="spinner"></span>${__("Updating…")}` : `${IC.update}${__("Update")}`;
  paintWatch(blocked);
  const restart = $("[data-action=restart-stack]");
  if (restart) restart.disabled = blocked || !state.services.some((s) => s.enabled);
  // A start that hangs is ended with Stop, also before anything runs.
  const starting = startsUnderWay().length > 0;
  down.disabled = !ws || !!ws.error || stopBlocked("*") || !(anyRunning || starting);
  down.innerHTML = stoppingStack ? `<span class="spinner"></span>` : IC.stop;
  down.title = starting ? __("End the start and stop the stack, keeping its data") : anyRunning ? __("Stop the stack, keeping its data") : __("Nothing runs");
  if (typeof paintPanels === "function") paintPanels();
}

// nothingToStart: everything that is on answers. The gateway and the switch of a project started
// without Rıhtım are not missing (s.idle).
function nothingToStart(services) {
  return services.length > 0 && services.every((s) => !s.enabled || s.idle || ["docker", "host", "pinned", "done", "paused"].includes(s.where));
}

// The running docker compose watch, if any.
const watchTask = () => state.tasks.find((t) => t.running && t.service === "compose watch");

// The Watch button: there while a service has develop.watch in its compose file, or one is watched.
function paintWatch(blocked) {
  const b = $("[data-action=watch]");
  if (!b) return;
  const names = state.watchable || [], on = watchTask();
  b.classList.toggle("hidden", !names.length && !on);
  b.disabled = !on && blocked;
  b.innerHTML = on ? `${IC.stop}${__("Stop watching")}` : `${IC.eye}${__("Watch")}`;
  b.title = on ? __("The source files are followed; Activity shows what is synced and rebuilt")
    : __("docker compose watch: start {0} and carry the changes of their source files into the containers", names.join(", "));
}

async function loadWatchable() {
  const epoch = workspaceEpoch;
  let names = [];
  try { names = (await api().Watchable()) || []; } catch (e) { /* no workspace, or one that does not load: said elsewhere */ }
  if (epoch !== workspaceEpoch || names.join() === (state.watchable || []).join()) return;
  state.watchable = names;
  renderSidebar();
}

// What the sidebar's dot colors mean, under the services: folded to one line, opened on a click
// (kept open in the browser storage). Each service's dot also says it on hover.
const DOT_LEGEND = [
  ["docker", __("Running in Docker")],
  ["host", __("Running on your machine instead of in Docker")],
  ["starting", __("Starting, or its health check has not passed yet")],
  ["restarting", __("Crashing and restarting again and again")],
  ["down", __("Failed: its container stopped with an error")],
  ["pinned", __("Pinned to your machine, not running there")],
  ["done", __("Completed: a one-off job that finished")],
  ["paused", __("Paused in Docker; resume to continue")],
  ["stopped", __("Stopped")],
  ["missing", __("Not started yet")],
  ["off", __("Turned off: not in the stack")],
];

function legendOpen() {
  try { return localStorage.getItem("rihtim.legend") === "1"; } catch (e) { return false; }
}

function dotLegend() {
  const open = legendOpen();
  // Only the states this build shows: "restarting" comes with crash-loop detection.
  const rows = DOT_LEGEND.filter(([cls]) => cls === "starting" || Object.prototype.hasOwnProperty.call(WHERE, cls));
  return `<div class="dot-legend">
    <button class="legend-toggle" data-legend-toggle title="${__("{0} what the indicators mean", open ? __("Hide") : __("Show"))}">
      <span class="chev-g ${open ? "open" : ""}">▸</span>${__("Status legend")}</button>
    ${open ? `<ul>${rows.map(([cls, text]) => `<li>${statusIconHTML(cls)}<span>${esc(text)}</span></li>`).join("")}</ul>` : ""}
  </div>`;
}

function toggleLegend() {
  try { localStorage.setItem("rihtim.legend", legendOpen() ? "0" : "1"); } catch (e) { /* stays as it is */ }
  renderSidebar();
}

// The sidebar's groups by compose file (the services' group), in the order the services come.
function fileGroups() {
  const groups = [];
  for (const s of state.services) {
    if (profileHidden(s)) continue;
    let g = groups.find((x) => x.name === s.group);
    if (!g) groups.push((g = { key: s.group, name: s.group, items: [] }));
    g.items.push(s);
  }
  return groups;
}

// The sidebar's groups by compose profile: the services in no profile first (always in the stack),
// then one group per profile, the off ones last. A service in two profiles is listed under both.
function profileGroups() {
  const shown = state.services.filter((s) => !profileHidden(s));
  const groups = [];
  const none = shown.filter((s) => !(s.profiles || []).length);
  if (none.length) groups.push({ key: "profile:", name: __("No profile"), note: __("always in the stack"), items: none });
  // The profiles that are on first, the off ones at the bottom (each keeps its order otherwise).
  const ordered = [...state.profiles.filter((p) => p.on), ...state.profiles.filter((p) => !p.on)];
  for (const p of ordered) {
    groups.push({ key: "profile:" + p.name, name: p.name, profile: p, items: shown.filter((s) => (s.profiles || []).includes(p.name)) });
  }
  return groups;
}

// Grouped by profile unless the developer chose the files; only when the workspace has profiles.
function groupByProfile() {
  if (!state.profiles.length) return false;
  try { return localStorage.getItem("rihtim.groupBy") !== "file"; } catch (e) { return true; }
}
function setGroupBy(by) {
  try { localStorage.setItem("rihtim.groupBy", by); } catch (e) { /* only for this session then */ }
  renderSidebar();
}

// The sidebar's groups the developer folded, per workspace; kept in the browser storage.
function foldedKey() { return "rihtim.folded." + ((state.workspace && state.workspace.root) || ""); }
function foldedGroups() {
  try { return JSON.parse(localStorage.getItem(foldedKey()) || "[]"); } catch (e) { return []; }
}
function toggleGroup(name) {
  const f = foldedGroups();
  const i = f.indexOf(name);
  if (i >= 0) f.splice(i, 1); else f.push(name);
  try { localStorage.setItem(foldedKey(), JSON.stringify(f)); } catch (e) { /* only for this session then */ }
  renderSidebar();
}

// --- rendering: main -----------------------------------------------------------------------------

function render() {
  if (typeof enEnter === "function") enEnter();
  if (typeof pmLeave === "function") pmLeave();
  // Its panel was closed meanwhile.
  if (state.view === "panel" && !panelShown()) state.view = PN.back || "docker";
  renderSidebar();
  const main = $("#main");
  const isHostTerm = state.view === "terminal";
  main.classList.toggle("hidden", isHostTerm);
  if (typeof htSyncView === "function") htSyncView(isHostTerm);
  if (isHostTerm) return;
  if (state.view === "welcome") return renderWelcome(main);
  if (state.view === "activity") return renderActivity(main);
  if (state.view === "performance") return renderPerf(main);
  if (state.view === "config") return renderConfig(main);
  if (state.view === "service") return renderService(main);
  if (state.view === "workspaces") return renderWorkspaces(main);
  if (state.view === "import") return renderImport(main);
  if (state.view === "container" || state.view === "project") return renderEngine(main);
  if (state.view === "docker") return renderDocker(main);
  if (state.view === "extensions") return renderExtensions(main);
  if (state.view === "panel") main.innerHTML = "";
  if (state.view === "settings") return renderPrefs(main);
  if (state.view === "tools") return renderTools(main);
}

// Leaves the welcome screen for the services once the workspace is known to load and has some; tells
// whether it did. The two become known in either order: the first status event can come while
// Workspace() is still asking Docker.
function leaveWelcome() {
  const ws = state.workspace;
  if (state.view !== "welcome" || !ws || ws.error || !state.services.length) return false;
  state.view = "service";
  if (!svc(state.selected)) state.selected = firstVisible();
  return true;
}

const LINK_TIP = __("A docker compose project you already have, running or not: it is opened from its own folder, and nothing is copied or added there");

function renderWelcome(main) {
  const ws = state.workspace || {};
  if (!ws.error) {
    main.innerHTML = `<div class="welcome loading-main"><div class="loading-label"><span class="spinner"></span>${ws.dockerError ? __("Waiting for Docker…") : __("Loading the services…")}</div></div>`;
    return;
  }
  const problem = ws.root ? `<div class="note error" style="text-align:left">${esc(ws.error)}</div>` : "";
  main.innerHTML = `<div class="welcome">
    <h1>${ws.root ? __("The workspace does not load") : __("Welcome to Rıhtım")}</h1>
    <p>${__("Open a folder with <b>rihtim.yaml</b> or create a workspace from a Docker Compose project.")}
    ${__("Rıhtım reads the services and lets you manage them here.")}</p>
    ${problem}
    <div class="row" style="justify-content:center;margin-top:18px">
      <button class="btn primary" data-action="open-project" title="${LINK_TIP}">${__("Open a ready project…")}</button>
      <button class="btn" data-action="new-workspace">${__("＋ New workspace…")}</button>
      <button class="btn" data-view="workspaces">${__("Workspaces")}</button>
      <button class="btn" data-view="docker" title="${__("Containers, images, volumes, disk and CPU of the whole engine")}">${__("Docker")}</button>
      ${ws.root ? `<button class="btn" data-view="config">${__("Open the configuration")}</button>` : ""}
    </div></div>`;
}

// A service's container as the Docker screens know it (the collector's last pass), or undefined.
// What the service's container uses now: a stopped one uses nothing, whatever it did when last asked.
function statsOf(s) {
  return s.container && ["running", "restarting", "paused"].includes(s.container.state) ? state.stats[s.name] : undefined;
}

function dockerContainerOf(s) {
  const id = s.container && s.container.id;
  return id && typeof dk !== "undefined" ? (dk.containers || []).find((c) => c.id.startsWith(id)) : undefined;
}

function serviceHeader(s) {
  const w = displayWhere(s);
  const img = s.built
    ? (s.image.exists ? `${__("Image <b>{0}</b> @ <b class=\"selectable\">{1}</b>, built {2}", esc(s.image.ref), esc(s.image.revision), esc(ago(s.image.created)))}` : `<b>${__("Not built yet")}</b>`)
    : s.generated ? "" : `${__("Image")} <b class="selectable">${esc(s.imageName)}</b>`;
  const stale = s.built && s.image.exists && s.desiredRef && s.image.ref !== s.desiredRef
    ? `<span style="color:var(--amber)">${__("Builds from <b>{0}</b> on the next update", esc(s.desiredRef))}</span>` : "";
  const st = statsOf(s);
  const restarts = typeof restartBadge === "function" ? restartBadge(dockerContainerOf(s)) : "";
  const container = s.container ? `${__("Container")} <b>${esc(statusText(s.container.status))}</b>${restarts ? ` ${restarts}` : ""}` : `${__("No container")}`;
  const isBusy = busy(s.name);
  const running = s.container && (s.container.state === "running" || s.container.state === "restarting");
  const a = [];
  // While the stack's start holds the service's buttons: a way out of it here too.
  const held = startsUnderWay().find((t) => t.service === s.name || t.service === "*");
  if (held) a.push(`<button class="btn danger" data-cancel="${esc(held.id)}" title="${esc(held.label || held.title)}">${IC.stop}${__("Cancel the start")}</button>`);
  if (s.where === "paused" && s.container?.id) {
    a.push(`<button class="btn primary" data-dk-act="unpause" data-id="${esc(s.container.id)}" ${isBusy ? "disabled" : ""}>${IC.play}${__("Resume")}</button>`);
  } else if (!s.generated) {
    if (!s.enabled) {
      a.push(`<button class="btn primary" data-op="enable" ${isBusy ? "disabled" : ""}>${IC.power}${__("Turn on")}</button>`);
      for (const p of s.profiles || []) a.push(`<button class="btn" data-profile="${esc(p)}" ${busy("*") ? "disabled" : ""} title="${__("Every service of the profile")}">${__("Turn on profile {0}", esc(p))}</button>`);
    } else {
      const noContainerOps = isBusy || s.where === "host" || s.pinned;
      if (running) a.push(`<button class="btn" data-op="stop" ${stopBlocked(s.name) ? "disabled" : ""}>${IC.stop}${__("Stop")}</button>`);
      // Its UI in datacc, where it is a PostgreSQL, a Redis, a Kafka or a NATS (explorer.js).
      if (running && typeof explorerButton === "function") {
        const dc = dockerContainerOf(s);
        if (dc && !panelOf(dc.id)) a.push(explorerButton(dc, "btn"));
      }
      if (typeof requestsButton === "function") a.push(requestsButton(s));
      if (!running) a.push(`<button class="btn primary" data-op="start" ${noContainerOps ? "disabled" : ""} ${s.where === "done" ? `title="${__("It ran and exited with 0: run it once more")}"` : ""}>${IC.play}${s.where === "done" ? __("Run again") : __("Start")}</button>`);
      if (typeof studioButton === "function") a.push(studioButton(s));
      // Lifecycle split button: primary click runs quick Restart; caret reveals Recreate, Update, Reset data, Replace realms
      a.push(`<div class="split-btn">
        <button class="btn" data-op="restart" ${noContainerOps ? "disabled" : ""} title="${__("Quick restart keeping its container and data")}">${IC.restart}${__("Restart")}</button>
        <button class="btn split-caret" data-svc-menu ${isBusy ? "disabled" : ""} aria-haspopup="menu" aria-expanded="${!!state.svcMenuOpen}" title="${__("More lifecycle actions: reset data, recreate, update")}">▾</button>
        ${state.svcMenuOpen ? `<div class="pop-menu" role="menu">
          <button class="pop-item" data-op="restart-dialog" ${noContainerOps ? "disabled" : ""}>
            <span class="pt">${IC.restart}${__("Restart &amp; reset data…")}</span>
            <span class="ps">${__("Restart container; optionally wipe its volumes")}</span>
          </button>
          <button class="pop-item" data-op="recreate-dialog" ${noContainerOps ? "disabled" : ""}>
            <span class="pt">${IC.recreate}${__("Recreate container…")}</span>
            <span class="ps">${__("Pick up changed mounts, env or compose config")}</span>
          </button>
          <button class="pop-item" data-op="update" ${isBusy ? "disabled" : ""}>
            <span class="pt">${IC.update}${s.built ? `${__("Rebuild from {0}", esc(s.desiredRef))}` : s.builtFrom ? __("Rebuild the image &amp; restart") : __("Pull latest image &amp; restart")}</span>
            <span class="ps">${s.built ? __("Build from latest commit and restart") : s.builtFrom ? __("Build its folder as it is and restart container") : __("Pull tag again and restart container")}</span>
          </button>
          ${state.facts.realm[s.name] ? `<div class="pop-sep"></div><button class="pop-item" data-op="replace-realm" ${noContainerOps ? "disabled" : ""}>
            <span class="pt">${IC.upload}${__("Replace Keycloak realms…")}</span>
            <span class="ps">${__("Re-import realm JSON files; database is kept")}</span>
          </button>` : ""}
        </div>` : ""}
      </div>`);
      if (s.switch) {
        a.push(`<span class="sep"></span>`);
        const ideState = s.pinned ? __("Pinned") : s.where === "host" ? `${__("Active :")}${s.localPort}` : `${__("Auto")}${s.localPort ? ` :${s.localPort}` : ""}`;
        a.push(`<button class="btn ${s.pinned || s.where === "host" ? "on" : ""}" data-op="pin" ${isBusy ? "disabled" : ""} title="${s.pinned ? __("Container stays stopped for local IDE debugging — click to hand back to auto switching") : __("Pin container stopped even while your IDE process is not running (for startup debugging)")}">${IC.switchIde}${__("IDE Mode: {0}", esc(ideState))}</button>`);
      }
      a.push(`<span class="spacer"></span><button class="btn danger" data-op="disable" ${isBusy ? "disabled" : ""} title="${__("Take it out of the stack: its container is removed")}">${IC.power}${__("Turn off")}</button>`);
    }
  } else if (typeof studioButton === "function") a.push(studioButton(s));
  return `<div class="head">
    <div class="title-row">
      <h1>${esc(s.label)}</h1>${s.label !== s.name ? `<span class="full-name">${esc(s.name)}</span>` : ""}
      <span class="pill ${w}"><span class="dot ${w}"></span>${esc(w === "starting" ? __("Starting") : WHERE[s.where] || s.where)}</span>
      <span class="spacer"></span>
      ${s.url ? `<button class="link mono small" data-open="${esc(s.url)}">${esc(s.url)} ${IC.external}</button>${s.ownRouters ? "" : `<button class="btn small-btn ghost" data-trace-url="${esc(s.url)}" title="${__("Follow a request through the route and its middlewares: the path the service gets")}">${__("Trace route")}</button>`}` : ""}
      ${s.gateway && state.workspace && state.workspace.dashboardUrl ? `<button class="link" data-open="${esc(state.workspace.dashboardUrl)}">${__("Traefik dashboard")} ${IC.external}</button>` : ""}
    </div>
    <div class="facts">
      ${s.where === "host" ? `<span>${__("Your process on port")} <b>${s.localPort}</b>${s.switch ? __("; its container is stopped") : ""}</span>` : ""}
      ${s.generated ? "" : `<span>${container}</span>`}
      ${img ? `<span>${img}</span>` : ""}
      ${stale}
      ${driftBadge(s)}
      ${st ? `<span>${__("CPU <b>{0}</b> · Memory", esc(pmPercent(st.cpu)))} <b>${esc(pmMemory(st.memory))}</b></span>` : ""}
      ${typeof pmFact === "function" ? pmFact(s) : ""}
      ${(s.profiles || []).length ? `<span>${__("Profiles")} ${s.profiles.map((p) => `<span class="tag ${state.profiles.some((x) => x.name === p && x.on) ? "on" : ""}">${esc(p)}</span>`).join("")}</span>` : ""}
      ${s.envOverrides ? `<span style="color:var(--amber)">${__("{0} variable{1} changed", s.envOverrides, s.envOverrides > 1 ? "s" : "")}</span>` : ""}
    </div>
    <div class="actions">${a.join("")}</div>
  </div>`;
}

function renderService(main) {
  const s = svc(state.selected);
  if (!s) { state.view = "welcome"; return render(); }
  const tabs = serviceTabs(s);
  if (!tabs.some((t) => t[0] === state.tab && !t[2])) state.tab = tabs[0][0];
  main.innerHTML = `${serviceHeader(s)}
    <div class="tabs">${tabButtons(tabs)}</div>
    <div class="ai-wrap"><div class="body" id="tab-body"></div><aside class="ai-p hidden" id="ai-side"></aside></div>`;
  renderTab();
  if (typeof aiPaint === "function") {
    aiPaint(true);
    aiLook();
    etLookWhy(s);
  }
  if (state.tab !== "perf" && typeof pmWatch === "function") pmWatch(!PM.view);
}

// [key, name, why it cannot be opened now (else nothing)]
function serviceTabs(s) {
  const tabs = [["logs", __("Logs")]];
  if (!s.generated) tabs.push(["env", __("Environment")], ["switch", __("Switch")], ["build", s.built ? __("Build") : __("Image")], ["files", __("Files")], ["yaml", "YAML"]);
  else if (s.gateway) {
    if (state.workspace && state.workspace.gatewayKind === "traefik") tabs.unshift(["traefik", "Traefik"]);
    tabs.push(["files", __("Files")], ["yaml", "YAML"]);
  } else tabs.push(["yaml", "YAML"]);
  // Without a running container the Terminal keeps its place, faded, so the tabs after it do not move.
  const on = s.container && s.container.id && (s.container.state === "running" || state.tab === "terminal");
  const li = tabs.findIndex(([k]) => k === "logs");
  tabs.splice(li + 1, 0, on ? ["terminal", __("Terminal")] : ["terminal", __("Terminal"), __("Its container is not running")]);
  if (typeof springTab === "function" && springTab(s)) tabs.splice(li + 1, 0, ["spring", "Spring"]);
  if (typeof frontendTab === "function" && frontendTab(s)) tabs.splice(li + 1, 0, ["frontend", __("Frontend")]);
  if (typeof pmFact === "function" && !s.generated) tabs.splice(li + 1, 0, ["perf", __("Performance")]);
  if (typeof etBadge === "function") tabs.splice(li + 1, 0, ["errors", __("Errors") + etBadge(s)]);
  return tabs;
}

function tabButtons(tabs) {
  const own = typeof panelShown !== "function" || !panelShown();
  return tabs.map(([k, l, off]) => `<button class="tab ${own && state.tab === k ? "active" : ""}" data-tab="${k}" ${off ? `disabled title="${off}"` : ""}>${l}</button>`).join("") + (typeof panelTabs === "function" ? panelTabs() : "");
}

// Re-renders the header only: the tab below keeps its input and scroll.
// driftOf: what the service's running container does not see yet, or null.
function driftOf(s) {
  const d = s && !s.generated && state.facts.drift[s.name];
  return d && (d.config || (d.files || []).length) ? d : null;
}

function driftTitle(s) {
  const d = driftOf(s);
  if (!d) return "";
  const files = d.files || [];
  return [
    d.config ? __("Its compose configuration changed since the container was created: recreate it.") : "",
    files.length ? `${__("Changed since it started:\n")}${files.join("\n")}` : "",
  ].filter(Boolean).join("\n\n");
}

// driftAction: what the badge does. A changed realm file of a Keycloak service: replace the realms
// (a restart skips a realm that exists); a changed configuration: recreate; a changed file: restart.
function driftAction(s) {
  const d = driftOf(s);
  if (!d) return null;
  if (state.facts.realm[s.name] && (d.files || []).some((f) => /\.json$/i.test(f))) return { op: "replace-realm", label: __("Realm file changed · replace realms") };
  if (d.config) return { op: "recreate-dialog", label: __("Configuration changed · recreate") };
  return { op: "restart", label: `${d.files.length === 1 ? __("A mounted file") : `${__("{0} mounted files", d.files.length)}`} ${__("changed · restart")}` };
}

function driftBadge(s) {
  const a = driftAction(s);
  if (!a || s.where === "host") return "";
  return `<button class="tag warnt tag-btn" data-op="${a.op}" ${busy(s.name) ? "disabled" : ""} title="${esc(driftTitle(s))}">● ${esc(a.label)}</button>`;
}

function onFacts(f) {
  const next = { drift: (f && f.drift) || {}, realm: (f && f.realm) || {} };
  if (JSON.stringify(next) === JSON.stringify(state.facts)) return;
  state.facts = next;
  renderSidebar();
  if (state.view === "service") refreshService();
}

function refreshService() {
  const s = svc(state.selected);
  if (!s || state.view !== "service") return;
  const head = $("#main .head");
  if (!head) return render();
  const tmp = document.createElement("div");
  tmp.innerHTML = serviceHeader(s);
  morphChildren(head, tmp.firstElementChild);
  const tabs = $("#main .tabs");
  if (tabs) morphHTML(tabs, tabButtons(serviceTabs(s)));
  if (state.tab === "build") {
    refreshBuild(s);
    renderBuildOutput();
  }
  if (typeof etLookWhy === "function") etLookWhy(s);
  paintLogNote(s);
}

function renderTab() {
  const body = $("#tab-body");
  if (!body) return;
  const s = svc(state.selected);
  if (state.tab === "logs") renderLogs(body, s);
  else if (state.tab === "errors") renderErrors(body, s);
  else if (state.tab === "env") renderEnv(body, s);
  else if (state.tab === "switch") renderSwitch(body, s);
  else if (state.tab === "build") renderBuild(body, s);
  else if (state.tab === "files") renderFiles(body, s);
  else if (state.tab === "yaml") renderYaml(body, s);
  else if (state.tab === "traefik") renderTraefik(body, s);
  else if (state.tab === "terminal") renderServiceTerminal(body, s);
  else if (state.tab === "spring") renderSpring(body, s);
  else if (state.tab === "frontend") renderFrontend(body, s);
  else if (state.tab === "perf") renderPerfTab(body);
}

// --- logs ------------------------------------------------------------------------------------------
// A log view: state.logs (a service's, on its Logs tab) or dk.log (a container's or a compose
// project's, on the Docker screen). Its elements' ids start with its box: #log, #log-filter, …
// A line is {text, level, next, parts, at (Docker's time), src (its container, in a project's log)},
// or a note about its container: {note: started | stopped | error, src, error}, or that lines came
// too fast to show: {note: skipped, skipped (their count)}.

// The levels a view can be cut to; a line without one counts as info.
const LEVEL_RANK = { trace: 0, debug: 1, "": 2, info: 2, warn: 3, error: 4 };
const LEVEL_CHOICES = [["", __("All levels")], ["info", __("Info and above")], ["warn", __("Warnings and errors")], ["error", __("Errors")]];

function logViews() {
  return [state.logs, typeof dk === "object" && dk.log, typeof EN === "object" && EN.log].filter(Boolean);
}

// The view an element belongs to, by its id (or a button's data-box).
function logOf(id) {
  return id ? logViews().find((l) => id === l.box || id.startsWith(l.box + "-")) : null;
}

function logMatchCountText(l) {
  let total = l.lines.filter((line) => !line.note).length;
  if (!total) return "";
  if (l.filter || l.level) {
    let shown = l.view.filter((line) => !line.note && !line.ctx).length;
    // While the whole log is searched, the lines found before that are shown.
    const s = l.search && l.search.state !== "done" ? l.search.prev : l.search;
    if (s && s.state === "done") {
      total += s.older;
      shown += s.omitted || 0;
    }
    return `${shown.toLocaleString()} / ${total.toLocaleString()}`;
  }
  return `${total.toLocaleString()}`;
}

function paintLogCount(l) {
  const el = $(`#${l.box}-count`);
  if (el) el.textContent = logMatchCountText(l);
  const ctx = $(`#${l.box}-context`);
  if (ctx) ctx.classList.toggle("inactive", !l.filter);
}

function logToolbar(l) {
  const b = l.box;
  const bad = filterError(l);
  return `<div class="toolbar">
      <div class="log-search-box ${bad ? "invalid" : ""}" id="${b}-search-box" title="${esc(bad)}">
        <input type="search" id="${b}-filter" placeholder="${__("{0} (Ctrl+F)", l.regex ? __("Regex filter") : __("Filter logs"))}" value="${esc(l.filter)}" class="${bad ? "invalid" : ""}" title="${esc(bad)}">
        <span class="log-match-count" id="${b}-count">${esc(logMatchCountText(l))}</span>
        <button class="gt-tog ${l.regex ? "on" : ""}" id="${b}-regex" data-log-toggle="regex" data-box="${b}" aria-pressed="${!!l.regex}" title="${__("Regular expression (JavaScript, case-insensitive)")}">.*</button>
      </div>
      <select id="${b}-level" title="${__("Show lines by log level")}">${LEVEL_CHOICES.map(([v, t]) => `<option value="${v}" ${l.level === v ? "selected" : ""}>${t}</option>`).join("")}</select>
      <select id="${b}-context" class="log-ctx-select ${l.filter ? "" : "inactive"}" title="${__("Lines shown around each line that matches the filter")}">${LOG_CONTEXTS.map((n) => `<option value="${n}" ${l.context === n ? "selected" : ""}>${n ? `${__("±{0} lines", n)}` : __("Matches only")}</option>`).join("")}</select>
      <span class="spacer"></span>
      <div class="seg" role="group" aria-label="${__("Log display options")}">
        <button class="${l.time ? "on" : ""}" id="${b}-time" data-log-toggle="time" data-box="${b}" aria-pressed="${!!l.time}" title="${__("Show Docker timestamps in your local time")}">${__("Time")}</button>
        <button class="${l.wrap ? "on" : ""}" id="${b}-wrap" data-log-toggle="wrap" data-box="${b}" aria-pressed="${!!l.wrap}" title="${__("Wrap long lines")}">${__("Wrap")}</button>
        <button data-log="start" data-box="${b}" title="${__("Go to the start of the log")}" aria-label="${__("Go to the start of the log")}">⤒</button>
        <button class="${l.follow ? "on" : ""}" id="${b}-follow" data-log-toggle="follow" data-box="${b}" aria-pressed="${!!l.follow}" title="${__("Auto-scroll to newest lines")}">${__("Follow")}</button>
      </div>
      <button class="btn small-btn ${l.paused ? "primary" : ""}" data-log="pause" data-box="${b}" id="${b}-pause">${pauseLabel(l)}</button>
      <span class="sep"></span>
      <button class="icon-btn" data-log="copy" data-box="${b}" title="${__("Copy visible log lines")}">${IC.copy}</button>
      <button class="icon-btn" data-log="save" data-box="${b}" title="${__("Save log to file…")}">${IC.download}</button>
      <button class="icon-btn" data-log="clear" data-box="${b}" title="${__("Clear log view")}">${IC.trash}</button>
    </div>`;
}

// The log itself, with the notice that it comes too fast (paintRate), the way back to a search
// (paintFound) and the button to its end (paintJump).
function logBoxHTML(l) {
  return `<div class="log-host">
      <div class="log-rate hidden" id="${l.box}-rate"></div>
      <div class="log-found hidden" id="${l.box}-found"></div>
      <div class="log ${l.wrap ? "wrap" : ""}" id="${l.box}"></div>
      <button class="log-jump hidden" id="${l.box}-jump" data-log="jump" data-box="${l.box}"></button>
    </div>`;
}

function renderLogs(body, s) {
  const l = state.logs;
  body.innerHTML = `${logToolbar(l)}
    <div id="log-note">${logNote(s)}</div>
    ${logBoxHTML(l)}`;
  if (typeof spMarkLog === "function") spMarkLog(s.name);
  if (state.hidden) return;
  if (l.service !== s.name) startLogs(s.name);
  else {
    logsPending(l);
    paintLog(l);
    if (l.savedTop != null) {
      $("#log").scrollTop = l.savedTop;
      l.savedTop = null;
    }
  }
}

function paintLogNote(s) {
  const note = $("#log-note");
  if (note && s) morphHTML(note, logNote(s));
}

// logsPending takes in what came while the log was not shown.
function logsPending(l) {
  if (!l.pending) return;
  const text = l.pending.join("");
  l.pending = null;
  l.pendingSize = 0;
  appendLog(text + (l.ended && !text.endsWith("\n") ? "\n" : ""));
}

function logNote(s) {
  if (s.where === "host" && s.switch) return `<div class="note info" style="margin:12px 24px 0">${__("{0} runs on your machine: its output is in your IDE. Below is its container's last log.", esc(s.label))}</div>`;
  // From the third time on: until then its state changes back and forth, and the note would too.
  const c = dockerContainerOf(s), loops = c && c.crashLoop && c.restartCount >= 3;
  const loop = loops ? __("It stops with an error and Docker starts it again: {0} times so far.", c.restartCount) : "";
  const stop = loops ? `<button class="btn small-btn" data-op="stop" ${stopBlocked(s.name) ? "disabled" : ""}>${IC.stop}${__("Stop it")}</button>` : "";
  return (typeof etWhyHTML === "function" && etWhyHTML(s, loop, stop))
    || (loop ? `<div class="note warn row" style="margin:12px 24px"><span style="flex:1">${loop}</span>${stop}</div>` : "");
}

async function startLogs(name) {
  const l = state.logs;
  if (l.id) api().StopLogs(l.id);
  keptLogLeave(l);
  if (l.search) api().StopLogs(l.search.id);
  l.error = "";
  const stream = l.stream + 1;
  // Named here: a stopped container's log is over before StartLogs answers.
  const id = `log-${Date.now().toString(36)}-${stream}`;
  Object.assign(l, { id, over: null, service: name, stream, pending: null, pendingSize: 0, savedTop: null, settled: false, loaded: false, lines: [], view: [], next: {}, rest: "", older: "more", ended: false, paused: false, held: [], heldOut: 0, unseen: 0, ticks: [], found: null, back: null, jumpTop: null, old: [], search: null, away: null, going: null, of: name });
  // The lines from before show until the new ones are read.
  const kept = keptTake("logs", name);
  l.stale = !!kept;
  if (kept) Object.assign(l, { lines: kept, loaded: !kept.length }); // one that was empty is most likely still
  paintLog(l);
  try {
    await api().StartLogs(id, name, 1000);
    if (l.stream !== stream) return api().StopLogs(id);
    // The first lines come in batches: until they are there, the view is not short of older ones.
    // By then the log's last lines are there too: a log still empty has nothing in it yet (Traefik,
    // say, writes nothing while all is well), and no longer waits for it.
    setTimeout(() => {
      if (l.stream !== stream) return;
      l.settled = true;
      l.loaded = true;
      if (l.stale && !l.lines.length) keptLogOver(l);
      else if (l.stale) setTimeout(() => { if (l.stream === stream && keptLogOver(l)) paintLog(l); }, 3000); // a new container with nothing to say yet
      if (!l.lines.length) paintLog(l);
      else fillLog(l);
    }, 500);
  } catch (e) {
    if (l.stream !== stream) return;
    keptLogOver(l);
    l.id = null;
    l.error = String(e);
    paintLog(l);
  }
}

// The log ended: its container stopped. It goes on once that runs again.
function logEnded(id, error) {
  const l = state.logs;
  if (id !== l.id) return;
  if (l.rest && !l.pending) receiveLog("\n");
  if (!l.pending) keptLogOver(l);
  Object.assign(l, { error: error || "", ended: true, id: null, over: id });
  paintLogEnd(l);
  const { service: name, stream } = l;
  let asking = false;
  const retry = setInterval(async () => {
    if (l.service !== name || l.stream !== stream || l.over !== id || !l.ended) return clearInterval(retry);
    const s = svc(name);
    // One that fails at once is hardly ever seen running, only restarting.
    if (asking || !s || !s.container || !["running", "restarting"].includes(s.container.state)) return;
    asking = true;
    await logsGoOn();
    asking = false;
  }, 2000);
}

// logsGoOn follows the ended log on from its last line. The lines, the pause and the place read stay as
// they are; only another container's log takes their place, and not under somebody who reads up in them.
async function logsGoOn() {
  const l = state.logs, { service: name, stream, over } = l;
  // Named here: its first lines can come before the answer.
  const id = `log-${Date.now().toString(36)}-${stream}-on`;
  l.id = id;
  let how = "wait";
  try { how = await api().GoOnLogs(id, over, name, !!l.lines.length && (l.paused || !l.follow)); } catch { /* asked again */ }
  // Another log meanwhile, or this one is over again already.
  if (l.stream !== stream || l.id !== id) return how === "on" && l.over !== id ? api().StopLogs(id) : undefined;
  if (how === "on") {
    l.ended = false;
    return paintLogEnd(l);
  }
  l.id = null;
  if (how === "new") logsAgain();
}

// logsAgain reads the ended log again: now where it is in view, else when it is opened.
function logsAgain() {
  const name = state.logs.service;
  state.logs.service = null;
  if (state.view === "service" && state.selected === name && (state.tab === "logs" || state.tab === "errors")) renderTab();
}

// A service that fails as soon as it is started is never seen running: once the task that may have
// started it is over, its ended log is asked for again.
async function logsTaskDone(t) {
  const l = state.logs;
  if (l.ended && !l.id && l.service && (t.service === "*" || t.service === l.service)) await logsGoOn();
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
  // Anything else that starts with a time: its level if it names one, none otherwise (Traefik and
  // zerolog write the short names: 2026-12-10T16:56:09Z WRN message).
  [String.raw`(\[?${LOG_TIME}\]?)(.{0,80}?\b)(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|SEVERE|CRITICAL|FATAL|TRC|DBG|INF|WRN|ERR|FTL)(\b.*)`, ["time", "", "level", "msg"]],
  [String.raw`(${LOG_TIME})( .*)`, ["time", "msg"]],
  // Only the time of day (logback's own default): 16:56:09.123 [main] ERROR logger -- message
  [String.raw`(\[?\d\d:\d\d:\d\d(?:[.,]\d+)?\]?)( .{0,80}?\b| )(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|SEVERE|CRITICAL|FATAL|TRC|DBG|INF|WRN|ERR|FTL)(\b.*)`, ["time", "", "level", "msg"]],
  // No time at all: ERROR message, WARN: message, [error] message
  [String.raw`( {0,2}\[?)(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|SEVERE|CRITICAL|FATAL)(\]?:?(?: .*)?)`, ["", "level", "msg"]],
  [String.raw`(\[)(trace|debug|info|warn|warning|error|critical|fatal)(\]:?(?: .*)?)`, ["", "level", "msg"]],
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

const EXCEPTION = /^\s*(?:Exception in thread |Caused by: |Suppressed: |panic: |fatal error: |Traceback \(most recent call last\):|Uncaught |Unhandled |(?:[\w$]+\.)+[\w$]*(?:Exception|Error)\b|[A-Z]?\w*(?:Exception|Error)(?: \[\w+\])?: )/;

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
  const json = jsonLine(text);
  if (json) return json;
  // An exception nobody logged (printStackTrace) is an error whatever was above it.
  const level = before !== "warn" && EXCEPTION.test(text) ? "error" : before;
  const frame = /^(\s+at .*\()([^()]*)(\).*)$/.exec(text);
  return { text, level, next: level, parts: frame ? [["frame", frame[1]], ["source", frame[2]], ["frame", frame[3]]] : [["msg", text]] };
}

// Pino and bunyan write their levels as numbers.
const JSON_LEVEL_NUMBERS = { 10: "trace", 20: "debug", 30: "info", 40: "warn", 50: "error", 60: "error" };
const JSON_LEVEL = /"(?:level|lvl|severity|levelname|log\.level|@l)"\s*:\s*(?:"([A-Za-z]+)"|(\d+))/i;
const JSON_MSG = /"(?:msg|message|@m|@mt)"\s*:\s*"((?:[^"\\]|\\.)*)"/i;

// A structured log line (logback's or zap's JSON, pino, logrus, Serilog's compact JSON): a record of
// its own, never the rest of the line above, whether or not it names a level. Its level and message
// stand out; the rest is dimmed.
function jsonLine(text) {
  const t = text.trim();
  if (!t.startsWith("{") || !t.endsWith("}")) return null;
  try { if (typeof JSON.parse(t) !== "object") return null; } catch { return null; }
  const lv = JSON_LEVEL.exec(text);
  const level = !lv ? "" : lv[1] ? LOG_LEVELS[lv[1].toUpperCase()] || "" : JSON_LEVEL_NUMBERS[lv[2]] || "";
  const marks = [];
  if (lv) {
    const value = lv[1] || lv[2];
    const at = lv.index + lv[0].lastIndexOf(value);
    marks.push([at, at + value.length, "level"]);
  }
  const msg = JSON_MSG.exec(text);
  if (msg && msg[1]) {
    const at = msg.index + msg[0].length - 1 - msg[1].length;
    if (!marks.some(([a, b]) => at < b && a < at + msg[1].length)) marks.push([at, at + msg[1].length, "msg"]);
  }
  marks.sort((a, b) => a[0] - b[0]);
  const parts = [];
  let from = 0;
  for (const [a, b, cls] of marks) {
    parts.push(["dim", text.slice(from, a)], [cls, text.slice(a, b)]);
    from = b;
  }
  parts.push(["dim", text.slice(from)]);
  return { text, level, next: level, parts: parts.filter(([, s]) => s) };
}

// The most characters of a line that are kept and shown: one row of some million (a file or a whole
// answer logged in one line) holds the window up for minutes. line.more: how many were left out.
const MAX_LINE = 20000;

function cutLine(line) {
  line.more = line.text.length - MAX_LINE;
  line.text = line.text.slice(0, MAX_LINE);
  let room = MAX_LINE;
  line.parts = line.parts.map(([cls, text]) => {
    const kept = text.slice(0, room);
    room -= kept.length;
    return [cls, kept];
  }).filter(([, text]) => text);
}

// Lines as they come from Docker: its timestamp (at), by which older lines are asked for, then the text.
// Between two runs of the container the backend puts a line of its own (stack.StartMark), with the exit
// code of the one before: a note, and what comes after it is no rest of an error above it.
function parseLines(raws, before) {
  return raws.map((raw) => {
    if (raw.startsWith("\x1erihtim:started")) {
      before = "";
      return { note: "again", code: raw.slice(16).trim(), text: "", level: "", next: "", at: "", parts: [] };
    }
    // compose clears the line (ESC[K) even with --no-color.
    const clean = raw.replace(/\x1b\[[0-9;]*[A-Za-z]/g, "").replace(/\r/g, "");
    const stamp = /^(\d{4}-\d\d-\d\dT[\d:.]+Z)(?: |$)/.exec(clean);
    const line = parseLine(stamp ? clean.slice(stamp[0].length) : clean, before);
    line.at = stamp ? stamp[1] : "";
    before = line.next;
    if (line.text.length > MAX_LINE) cutLine(line);
    return line;
  });
}

// Adds lines of a source ("" in a service's log) to the end of l and returns them. A source's lines
// go on from its own last one: a stack trace is not another container's.
function addLines(l, raws, src = "") {
  const added = parseLines(raws, l.next[src] || "");
  if (added.length) l.next[src] = added[added.length - 1].next;
  for (const line of added) line.src = src;
  liveLines(l).push(...added);
  return added;
}

// The context choices: the lines around each match.
const LOG_CONTEXTS = [0, 1, 2, 3, 5, 10];

// A line shown when no filter is typed: its container's are shown, it is at the level chosen.
function lineBase(l, line) {
  if (l.hidden && l.hidden[line.src]) return false;
  // Among the lines a search found, a restart in between says nothing.
  if (line.note) return line.note !== "again" || !l.filter;
  return !l.level || (LEVEL_RANK[line.level] ?? 2) >= LEVEL_RANK[l.level];
}

function lineMatches(l, line) {
  const f = filterOf(l);
  if (!f || line.note) return true;
  if (f.bad) return false;
  return f.test ? f.test.test(line.text) : line.text.toLowerCase().includes(f.lower);
}

function lineVisible(l, line) {
  return lineBase(l, line) && lineMatches(l, line);
}

// The filter lowered, and the pattern that marks it: made once for each filter, not for each line.
// As a regex that does not compile, it matches nothing and says why (bad).
function filterOf(l) {
  if (!l.filter) return null;
  if (!l.filterOf || l.filterOf.text !== l.filter || l.filterOf.regex !== !!l.regex) {
    const f = { text: l.filter, regex: !!l.regex, lower: l.filter.toLowerCase() };
    if (!l.regex) f.re = new RegExp(l.filter.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi");
    else {
      try {
        f.re = new RegExp(l.filter, "gi");
        f.test = new RegExp(l.filter, "i");
      } catch (e) {
        f.bad = String(e.message || e).replace(/^Invalid regular expression: (\/.*\/\w*: )?/, "");
      }
    }
    l.filterOf = f;
  }
  return l.filterOf;
}

function filterError(l) {
  const f = filterOf(l);
  return f && f.bad ? `${__("Not a valid regex: {0}", f.bad)}` : "";
}

// Lines around the matches are shown when a filter is typed and a context chosen.
const contextOf = (l) => (l.filter && !filterError(l) ? l.context || 0 : 0);

// Puts the lines just after the view (in order) in it: the visible ones; with a context, also the N
// lines before and after each match (lines that are not matches have ctx set), and a gap row where
// lines are left out between them. l.cx carries on from the last call: the lines that would come
// before a match, how many after the last one are still shown, whether one was left out.
function viewAdd(l, lines) {
  const n = contextOf(l), v = l.view;
  if (!n) {
    for (const line of lines) if (!line.cut && lineVisible(l, line)) { line.ctx = false; v.push(line); }
    return;
  }
  const cx = l.cx || (l.cx = { before: [], after: 0, gap: false });
  for (const line of lines) {
    if (line.cut) { Object.assign(cx, { before: [], after: 0, gap: true }); continue; }
    if (!lineBase(l, line)) continue;
    if (line.note) { v.push(line); continue; }
    if (lineMatches(l, line)) {
      if (cx.gap && v.length) v.push({ note: "gap", text: "", level: "", src: "" });
      for (const b of cx.before) { b.ctx = true; v.push(b); }
      line.ctx = false;
      v.push(line);
      Object.assign(cx, { before: [], after: n, gap: false });
    } else if (cx.after > 0) {
      line.ctx = true;
      v.push(line);
      cx.after--;
    } else {
      cx.before.push(line);
      if (cx.before.length > n) { cx.before.shift(); cx.gap = true; }
    }
  }
}

// The view of all the lines, again.
function makeView(l) {
  l.view = [];
  l.cx = null;
  // The ones the search found before them (logsearch.js).
  if (l.old && l.old.length) viewAdd(l, [...l.old, { cut: true }]);
  viewAdd(l, l.lines);
}

// Docker's time of a line, in the developer's: 14:03:07.215.
function clock(at) {
  const d = new Date(at.replace(/(\.\d{3})\d*/, "$1"));
  if (isNaN(d)) return "";
  const p = (n, w = 2) => String(n).padStart(w, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}

function lineHTML(l, line) {
  const src = l.multi ? `<span class="l-src src${(l.colors[line.src] || 0) % 8}">${esc(line.src)}</span>` : "";
  if (line.note) return noteHTML(l, line, src);
  const f = filterOf(l);
  const hits = f ? [...line.text.matchAll(f.re)].map((m) => [m.index, m.index + m[0].length]) : [];
  let start = 0;
  const json = !line.more && jsonLogLine(line.text);
  const html = (json ? jsonLogParts(line) : line.parts).map(([cls, text]) => {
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
  const time = l.time ? `<span class="l-at">${line.at ? clock(line.at) : ""}</span>` : "";
  // In a search, each line has the way to its place in the whole log.
  const go = l.filter || l.level ? `<button class="l-go" tabindex="-1" data-log="goto" data-box="${l.box}" title="${__("Go to this line in the whole log")}" aria-label="${__("Go to this line in the whole log")}"></button>` : "";
  return `<div class="line ${line.level}${line.ctx ? " ctx" : ""}${line === l.found ? " found" : ""}">${go}${json ? `<button class="l-json" tabindex="-1" title="${__("Open as JSON")}" aria-label="${__("Open as JSON")}"></button>` : ""}${time}${src}${html || " "}${line.more ? `<span class="l-dim"> ${__("… {0} more characters left out", line.more.toLocaleString())}</span>` : ""}</div>`;
}

// A note is a line too: lines are dropped and added by their count.
function noteHTML(l, line, src) {
  if (line.note === "gap") return `<div class="line l-note n-gap">${l.time ? `<span class="l-at"></span>` : ""}···</div>`;
  const text = line.note === "again" ? (line.code ? __("the container stopped with exit code {0} and started again", line.code) : __("the container started again"))
    : line.note === "started" ? (l.multi ? __("started") : __("the container started"))
    : line.note === "stopped" ? (l.multi ? __("stopped: its lines go on here when it runs again") : __("the container stopped: its lines go on here when it runs again"))
    : line.note === "skipped" ? (l.multi ? __("{0} lines left out: the logs write faster than they can be shown", line.skipped) : __("{0} lines left out: the log writes faster than they can be shown", line.skipped))
    : line.note === "between" ? __("{0} more lines match between these", line.skipped.toLocaleString())
    : line.src ? `${__("its log cannot be read: {0}", line.error)}` : line.error;
  const time = l.time ? `<span class="l-at"></span>` : "";
  return `<div class="line l-note n-${line.note}">${time}${src}— ${esc(text)} —</div>`;
}

// The empty view's text.
function emptyLog(l) {
  if (l.error) return esc(l.error);
  if (filterError(l)) return esc(filterError(l));
  if (l.lines.length && l.search && l.search.state === "running") return __("Searching…");
  if (l.lines.length) return __("No line matches.");
  if (l.ended) return __("No log: the container is not running.");
  return l.loaded ? __("Nothing in the log yet.") : __("Waiting for the log…");
}

// The view: its lines that are shown (l.view) as rows. A log keeps up to thousands of them, and as
// many rows would be laid out again at each change: the page has the rows in view, and pads above
// and below as high as the rest (paintRows).
function paintLog(l = state.logs, to = null) {
  const el = $("#" + l.box);
  if (!el) return;
  logSizes.observe(el);
  makeView(l);
  paintFound(l);
  el.innerHTML = `<div class="marker" id="${l.box}-older"></div>` + (l.view.length
    ? `<div id="${l.box}-above"></div><div id="${l.box}-rows"></div><div id="${l.box}-below"></div>` + `<div id="${l.box}-end">${logEndHTML(l)}</div>`
    : `<div class="empty">${emptyLog(l)}</div>`);
  paintOlder(l);
  paintRows(l);
  paintJump(l);
  paintLogCount(l);
  if (to) showLine(l, to);
  fillLog(l);
}

// The box gets lower or higher (the window, a notice over it): the end stays in view, and the rows fill it.
const logSizes = new ResizeObserver((all) => {
  for (const { target } of all) {
    const l = target.isConnected && logOf(target.id);
    if (l) scheduleRows(l);
  }
});

const logEndHTML = (l) => l.error ? `<div class="marker">${esc(l.error)}</div>`
  : l.ended && !l.away ? `<div class="marker">${__("— the log ended: the container stopped. It reconnects when it runs again. —")}</div>` : "";

// The words under the last line changed: the lines above stay where they are read.
function paintLogEnd(l) {
  const end = $(`#${l.box}-end`);
  if (!end) return paintLog(l);
  end.innerHTML = logEndHTML(l);
  if (l.follow && !l.paused) scheduleRows(l);
}

// Rows past the view on each side, in pixels: a scroll shows them before the next frame does.
const LOG_OVERSCAN = 600;

// A row's height: a line's; a wrapped one's as it was when last shown at this width (l.hk).
function rowHeight(l, line) {
  return l.wrap && line.hk === l.hk ? line.h : l.rowH;
}

// Paints the rows at the next frame: the lines of many batches, or a scroll, at once.
function scheduleRows(l) {
  if (l.frame) return;
  l.frame = requestAnimationFrame(() => {
    l.frame = 0;
    paintRows(l);
  });
}

// Makes the rows those of lines. The ones already there that stay as they are are kept: a scroll shows
// a few new lines, and a JSON line, with its colors, is slow to lay out.
function putRows(rows, lines, html) {
  const now = lines.map(html), old = rows.lines || [], was = rows.html || [];
  let from = Math.max(0, old.indexOf(lines[0]));
  const lead = Math.max(0, lines.indexOf(old[from]));
  let kept = 0;
  while (lead + kept < now.length && from + kept < was.length && now[lead + kept] === was[from + kept]) kept++;
  if (!kept) rows.innerHTML = now.join("");
  else {
    while (rows.children.length > from + kept) rows.lastElementChild.remove();
    while (from--) rows.firstElementChild.remove();
    rows.insertAdjacentHTML("afterbegin", now.slice(0, lead).join(""));
    rows.insertAdjacentHTML("beforeend", now.slice(lead + kept).join(""));
  }
  rows.lines = lines;
  rows.html = now;
}

// Puts the rows in view in the page, the view scrolled by shift first (lines added or dropped above
// it). A following view shows its last rows.
function paintRows(l, shift = 0) {
  const el = $("#" + l.box), rows = $(`#${l.box}-rows`);
  if (!el || !rows) return;
  const above = $(`#${l.box}-above`), below = $(`#${l.box}-below`);
  const font = parseFloat(getComputedStyle(el).fontSize) || 12;
  // Not wrapped, the rows are all as high (style.css): the one measured; wrapped, a line's at first.
  if (l.wrap || !l.rowH) l.rowH = font * 1.6;
  l.hk = l.wrap ? `${el.clientWidth} ${font} ${l.time} ${el.style.getPropertyValue("--src-w")}` : "";
  const v = l.view, n = v.length, top = above.offsetTop;
  const scroll = Math.max(0, el.scrollTop + shift);
  let start, end, anchor = -1, anchorY = 0;
  if (l.follow) {
    end = n;
    start = n;
    for (let y = 0; start > 0 && y < el.clientHeight + LOG_OVERSCAN;) y += rowHeight(l, v[--start]);
  } else {
    // The first row in view keeps its place when the ones above it turn out higher (wrapped).
    let y = 0;
    start = 0;
    while (start < n && y + rowHeight(l, v[start]) <= scroll - top - LOG_OVERSCAN) y += rowHeight(l, v[start++]);
    end = start;
    while (end < n && y < scroll - top + el.clientHeight + LOG_OVERSCAN) {
      const h = rowHeight(l, v[end]);
      if (anchor < 0 && y + h > scroll - top) { anchor = end; anchorY = y; }
      y += h;
      end++;
    }
  }
  let up = 0, down = 0;
  for (let i = 0; i < start; i++) up += rowHeight(l, v[i]);
  for (let i = end; i < n; i++) down += rowHeight(l, v[i]);
  above.style.height = `${up}px`;
  below.style.height = `${down}px`;
  putRows(rows, v.slice(start, end), (line) => lineHTML(l, line));
  const kids = rows.children;
  if (!l.wrap) {
    const h = kids.length ? kids[0].getBoundingClientRect().height : 0;
    if (h && Math.abs(h - l.rowH) > 0.01) {
      l.rowH = h;
      return paintRows(l, shift);
    }
  } else {
    for (let i = 0; i < kids.length; i++) {
      v[start + i].h = kids[i].getBoundingClientRect().height;
      v[start + i].hk = l.hk;
    }
  }
  if (l.follow) {
    el.scrollTop = el.scrollHeight;
    l.top = el.scrollTop;
    return;
  }
  let at = scroll;
  if (anchor >= 0) {
    let y = up;
    for (let i = start; i < anchor; i++) y += rowHeight(l, v[i]);
    at += y - anchorY;
  }
  if (Math.abs(el.scrollTop - at) >= 1) el.scrollTop = at;
  l.top = el.scrollTop;
  if (l.jumpTop != null) l.jumpTop = el.scrollTop;
}

// Keep a bounded raw tail off screen. Defer parsing, filtering and painting until the tab returns.
function receiveLog(text) {
  const l = state.logs;
  // The Errors tab reads the same lines.
  if (!state.hidden && state.view === "service" && (state.tab === "logs" || state.tab === "errors") && state.selected === l.service) return appendLog(text);
  const limit = 1024 * 1024;
  (l.pending ||= []).push(text);
  l.pendingSize = (l.pendingSize || 0) + text.length;
  if (l.pendingSize > limit || l.pending.length >= 1024) {
    const raw = l.pending.join("");
    if (raw.length > limit) {
      const cut = raw.indexOf("\n", raw.length - limit / 2);
      l.rest = __("— earlier background output omitted —\n");
      l.pending = [cut < 0 ? raw.slice(-limit / 2) : raw.slice(cut + 1)];
    } else l.pending = [raw];
    l.pendingSize = l.pending[0].length;
  }
}

function appendLog(text) {
  const l = state.logs;
  // The text comes in batches that can end inside a line: its start waits for the rest.
  const raws = (l.rest + text).split("\n");
  l.rest = raws.pop();
  if (raws.length > MAX_OLDER_LINES) {
    raws.splice(0, raws.length - MAX_OLDER_LINES + 1, __("— earlier output omitted —"));
  }
  if (!raws.length) return;
  const first = keptLogOver(l);
  showAdded(l, addLines(l, raws));
  if (first) paintLog(l);
  if (typeof etLog === "function") etLog();
}

// Shows the lines just added to the end of l, and keeps it to its size.
function showAdded(l, lines) {
  countRate(l, lines);
  // Paused, the lines wait: the view stays as it is.
  if (l.paused) {
    liveLines(l).length -= lines.length;
    (l.held || (l.held = [])).push(...lines);
    if (l.held.length > MAX_OLDER_LINES) {
      l.heldOut = (l.heldOut || 0) + l.held.length - MAX_OLDER_LINES;
      l.held.splice(0, l.held.length - MAX_OLDER_LINES);
    }
    return paintPause(l);
  }
  // An older part of the log is shown: they wait at its end.
  if (l.away) {
    const live = l.away.lines, most = Math.max(l.tail || 0, MAX_OLDER_LINES);
    if (live.length > most + 1000) {
      live.splice(0, live.length - most);
      if (l.away.older !== "cleared") l.away.older = l.tail ? "dropped" : "limit";
    }
    l.unseen = (l.unseen || 0) + lines.filter((line) => !line.note).length;
    return paintJump(l);
  }
  const was = l.view.length;
  viewAdd(l, lines);
  if (!l.follow) {
    l.unseen = (l.unseen || 0) + l.view.slice(was).filter((line) => !line.note).length;
    paintJump(l);
  }
  // A log read back from further (a Docker log's first lines) keeps them all.
  const max = Math.max(l.tail || 0, l.follow && !l.filter && !l.level ? MAX_LOG_LINES : MAX_OLDER_LINES);
  // In bulk: a few lines at a time would move the rows for each.
  if (l.lines.length > max + 1000) {
    dropOldest(l, l.lines.length - max);
    if (l.older !== "cleared") l.older = l.tail ? "dropped" : max === MAX_LOG_LINES ? "more" : "limit";
    paintOlder(l);
    if (wantsSearch(l)) searchLog(l, false);
  }
  const el = $("#" + l.box);
  if (!el) return;
  const empty = el.querySelector(".empty");
  if (empty && l.view.length) paintLog(l);
  else if (empty) empty.innerHTML = emptyLog(l);
  else scheduleRows(l);
  paintLogCount(l);
}

// Drops the first lines; the ones in view stay where they are.
function dropOldest(l, count) {
  let lines = l.lines.splice(0, count);
  // In a search the ones that match stay, with those found before them, as long as they are not too many.
  if (l.search && !l.away) {
    const shown = new Set(l.view), kept = [];
    for (const line of lines) {
      if (shown.has(line)) kept.push(line);
      else if (kept.length && !kept[kept.length - 1].cut) kept.push({ cut: true });
    }
    l.search.older += lines.length;
    if (l.old.length + kept.length <= MAX_OLDER_LINES) return void l.old.push(...kept);
    lines = l.old.concat(lines);
    Object.assign(l.search, { older: 0, start: false, omitted: 0 });
    l.old = [];
  }
  const out = new Set(lines);
  // The view's first rows that are gone: the lines dropped, and a gap before the first one kept.
  let gone = 0;
  while (gone < l.view.length && (out.has(l.view[gone]) || l.view[gone].note === "gap")) gone++;
  if (l.cx) l.cx.before = l.cx.before.filter((line) => !out.has(line));
  if (!gone) return;
  const dropped = l.view.splice(0, gone);
  if (!l.view.length) return paintLog(l);
  if (!l.follow) paintRows(l, -dropped.reduce((h, line) => h + rowHeight(l, line), 0));
}

// The lines as text: of the view to save, or the ones shown to copy.
function logText(l, lines) {
  return lines.filter((line) => !line.note)
    .map((line) => (l.time && line.at ? line.at + " " : "") + (l.multi ? `${line.src} | ` : "") + line.text).join("\n") + "\n";
}

// --- older log lines: they come as a service's log is scrolled up

function paintOlder(l) {
  const el = $(`#${l.box}-older`);
  if (!el) return;
  // In a search, the bar over the log says how far it looked (paintFound).
  el.innerHTML = !l.lines.length || (l.filter && canSearch(l) && l.older !== "start") ? "" : {
    more: `<button class="link" data-log="older" data-box="${l.box}">${__("Load older lines")}</button>`,
    loading: __("Loading older lines…"),
    failed: `${__("Could not load older lines.")} <button class="link" data-log="older" data-box="${l.box}">${__("Try again")}</button>`,
    start: __("— the log starts here —"),
    limit: `${__("— the last {0} lines —", MAX_OLDER_LINES.toLocaleString())} <button class="link" data-log="start" data-box="${l.box}">${__("Go to the start of the log")}</button>`,
    // A Docker log: the last lines it was opened with, or what is kept of it since.
    tail: `${__("— the last {0} lines{1}: read back further with the numbers above —", l.tail, l.multi ? __(" of them all") : "")}`,
    dropped: `${__("— older lines are left out as new ones come —")}`,
  }[l.older] || "";
}

// Loads older lines while the top of the log is in view: it was scrolled to, or the lines (the ones
// that match, in a search) do not fill the view.
function fillLog(l) {
  const el = $("#" + l.box);
  if (!el) return;
  if (wantsSearch(l)) return void searchLog(l, false);
  if (l.filter && canSearch(l)) return;
  if (el.scrollTop < 300 && l.older === "more") return void olderLines(l);
  if (l.away && !l.away.failed && el.scrollHeight - el.scrollTop - el.clientHeight < 300) morePart(l, false);
}

// The live lines of a service go back by its stack, others by their container.
const olderLines = (l) => (l === state.logs && !l.away ? loadOlder() : morePart(l, true));

async function loadOlder(most = 1000) {
  const l = state.logs, stream = l.stream;
  const oldest = () => (l.lines.find((line) => line.at) || {}).at;
  const before = oldest();
  if (!l.settled || l.stale || !before || l.older === "loading") return;
  l.older = "loading";
  paintOlder(l);
  let page;
  try {
    // A search can need many pages to fill the view, and reading one reads all that is after it.
    page = await api().OlderLogs(l.service, before, l.lines.length, l.filter || l.level ? 5000 : most);
  } catch (e) {
    if (l.stream !== stream || l.older !== "loading") return;
    l.older = "failed";
    paintOlder(l);
    fillLog(l);
    return toast(__("Could not load older lines"), String(e), "error");
  }
  // Not the lines before the oldest one anymore: another log, or this one cleared or cut meanwhile.
  if (l.stream !== stream || l.older !== "loading" || oldest() !== before) return;
  prependLog(page.lines || []);
  l.older = page.start ? "start" : l.lines.length >= MAX_OLDER_LINES ? "limit" : "more";
  paintOlder(l);
  fillLog(l);
}

function prependLog(raws, l = state.logs) {
  const added = parseLines(raws, "");
  let before = added.length ? added[added.length - 1].next : "";
  // The log so far may begin inside an entry (a stack trace): its lines get the level of their head.
  const changed = [];
  for (const line of l.lines) {
    if (line.more || line.note) break; // cut: what it was read as whole holds
    const now = { ...parseLine(line.text, before), at: line.at, src: line.src };
    if (now.level === line.level && now.next === line.next) break;
    if (line === l.found) l.found = now;
    changed.push(now);
    before = now.next;
  }
  const old = l.view, replaced = new Set(l.lines.splice(0, changed.length));
  added.push(...changed);
  for (const line of added) line.src = line.src || "";
  l.lines = added.concat(l.lines);
  // The view again; the first row that was there before stays where it is.
  makeView(l);
  const keep = old.find((line) => !line.note && !replaced.has(line));
  const at = keep ? l.view.indexOf(keep) : -1, was = keep ? old.indexOf(keep) : -1;
  const el = $("#" + l.box);
  if (!el) return;
  if (el.querySelector(".empty") || at < 0) return paintLog(l);
  const height = (lines) => lines.reduce((h, line) => h + rowHeight(l, line), 0);
  paintRows(l, height(l.view.slice(0, at)) - height(old.slice(0, was)));
}

// --- pause, the lines that came meanwhile, and how fast they come

function pauseLabel(l) {
  if (!l.paused) return `<span title="${__("Stop the view while incoming lines wait")}">${IC.pause}${__("Pause")}</span>`;
  const n = (l.held || []).filter((line) => !line.note).length + (l.heldOut || 0);
  return `${IC.play}${__("Resume")}${n ? ` ${__("· {0} new", n.toLocaleString())}` : ""}`;
}

function paintPause(l) {
  const b = $(`#${l.box}-pause`);
  if (!b) return;
  const html = pauseLabel(l);
  if (b.innerHTML !== html) b.innerHTML = html;
  b.classList.toggle("primary", !!l.paused);
}

function setPaused(l, paused) {
  if (!!l.paused === paused) return;
  l.paused = paused;
  if (!paused) {
    const held = l.held || [];
    if (l.heldOut) held.unshift({ note: "skipped", skipped: l.heldOut, src: "", error: "", text: "", level: "" });
    l.held = [];
    l.heldOut = 0;
    liveLines(l).push(...held);
    // The lines that came do not count again as coming now.
    const ticks = l.ticks;
    showAdded(l, held);
    l.ticks = ticks;
  }
  paintPause(l);
}

// The button to the end, over a view that does not follow: how many lines came since.
function paintJump(l) {
  const b = $(`#${l.box}-jump`);
  if (!b) return;
  if (l.follow) l.unseen = 0;
  const n = l.unseen || 0;
  b.classList.toggle("hidden", l.follow || !n);
  if (n) b.textContent = `${__("↓ {0} new line{1} · jump to the end", n.toLocaleString(), n === 1 ? "" : "s")}`;
}

function syncLogToggleBtn(id, on) {
  const b = $(`#${id}`);
  if (!b) return;
  b.classList.toggle("on", !!on);
  b.setAttribute("aria-pressed", String(!!on));
}

function jumpToEnd(l) {
  l.follow = true;
  l.jumpTop = null;
  if (l.away) {
    leavePart(l);
    paintLog(l);
  }
  syncLogToggleBtn(`${l.box}-follow`, true);
  paintJump(l);
  paintRows(l);
}

// Lines a second over which the view says the log is too fast to read.
const LOG_FAST = 300;

// The lines that came (and the ones left out) by when, over the last seconds.
function countRate(l, lines) {
  let n = 0, out = 0;
  for (const line of lines) {
    if (line.note === "skipped") out += line.skipped || 0;
    else if (!line.note) n++;
  }
  (l.ticks || (l.ticks = [])).push([Date.now(), n, out]);
}

// The notice over the log when its lines come too fast to read, or some are left out to keep up.
function paintRate(l) {
  const el = $(`#${l.box}-rate`);
  const now = Date.now(), span = 3000;
  l.ticks = (l.ticks || []).filter(([t]) => t > now - span);
  if (!el) return;
  const n = l.ticks.reduce((a, [, x]) => a + x, 0), out = l.ticks.reduce((a, [, , x]) => a + x, 0);
  const rate = Math.round(n / (span / 1000));
  const fast = rate >= LOG_FAST || out > 0;
  const html = !fast ? "" : `<span>${__("Too fast to read: about {0} lines a second{1}.", rate.toLocaleString(), out ? `${__(", and {0} more were left out in the last {1} s (only a sample is shown)", out.toLocaleString(), span / 1000)}` : "")}</span>
    ${l.paused ? "" : `<button class="link" data-log="pause" data-box="${l.box}">${__("Pause")}</button><span class="dim">${__("or filter it.")}</span>`}`;
  if (el.classList.contains("hidden") === fast || el.innerHTML !== html) {
    el.innerHTML = html;
    el.classList.toggle("hidden", !fast);
    scheduleRows(l);
  }
}

setInterval(() => logViews().forEach(paintRate), 1000);

// --- environment ------------------------------------------------------------------------------------

async function loadEnv(name) {
  const env = state.env;
  const [docker, host] = await Promise.all([api().DockerEnv(name), api().HostEnv(name)]);
  if (env !== state.env || state.selected !== name) return;
  state.env = { service: name, docker: docker || [], edits: {}, host };
}

async function renderEnv(body, s) {
  const kept = state.env.service !== s.name && keptTake("env", s.name);
  if (kept) { state.env = kept; keptEnvAgain(s.name); }
  if (state.env.service !== s.name) {
    body.innerHTML = `<div class="scroll">${loadingNote(__("Loading…"))}</div>`;
    try { await loadEnv(s.name); } catch (e) { body.innerHTML = `<div class="scroll"><div class="note error">${esc(e)}</div></div>`; return; }
    if (state.selected !== s.name || state.tab !== "env") return;
  }
  const e = state.env;
  const dirty = Object.keys(e.edits).length > 0;
  const host = e.host || { vars: [] };
  body.innerHTML = `<div class="scroll">
    <h2>${__("In Docker <span class=\"hint\">The container's environment. A change recreates the container; the project's files stay as they are.</span>")}</h2>
    <table class="env">${e.docker.map((v) => {
      const edited = v.key in e.edits;
      const value = edited ? e.edits[v.key] : v.value;
      return `<tr class="${v.overridden ? "overridden" : ""}">
        <td class="key">${esc(v.key)}</td>
        <td class="val"><input type="text" data-env="${esc(v.key)}" value="${esc(value ?? "")}" class="${edited ? "changed" : ""}" spellcheck="false"></td>
        <td class="state">${v.overridden ? `${__("changed")} <button class="link small" data-env-reset="${esc(v.key)}" title="${__("Back to its value from {0}: {1}", esc(v.source || "rihtim.yaml"), esc(v.base))}">${__("reset")}</button>` : v.inBase ? `<span title="${__("Where the value comes from")}">${esc(v.source || "rihtim.yaml")}</span>` : ""}</td>
      </tr>`;
    }).join("")}
      <tr><td class="key"><input type="text" id="env-new-key" placeholder="NEW_VARIABLE" style="width:100%;height:28px;font-family:var(--mono);font-size:calc(12px * var(--fs))" spellcheck="false"></td>
      <td class="val"><input type="text" id="env-new-value" placeholder="${__("value")}" spellcheck="false"></td>
      <td class="state"><button class="btn small" data-env-add>${__("Add")}</button></td></tr>
    </table>
    <div class="row" style="margin-top:12px">
      <button class="btn primary" data-env-apply ${dirty && !busy(s.name) ? "" : "disabled"}>${__("Apply")}${s.where === "docker" ? __(" and recreate") : ""}</button>
      <button class="btn" data-env-discard ${dirty ? "" : "disabled"}>${__("Discard")}</button>
    </div>

    <h2>${__("On your machine <span class=\"hint\">Run {0} from your IDE with these{1}; the gateway{2} and the switch stops its container.</span>", esc(s.label), host.localPort ? `${__(", on port {0}", host.localPort)}` : "", host.route ? ` ${__("sends {0} to it", esc(host.route))}` : __(" prefers it"))}</h2>
    ${host.vars && host.vars.length ? `
      <div class="row" style="margin-bottom:10px">
        ${envCopyHTML(host.vars.length, "data-copy")}
        <button class="btn" data-save-env>${__("Save as…")}</button>
        <span class="small" style="color:var(--faint)">${__("Also in <span class=\"selectable\">{0}</span> (EnvFile, VS Code)", esc(host.file))}</span>
      </div>
      <pre class="block">${esc(host.dotenv)}</pre>` : `<div class="note">${__("rihtim.yaml gives {0} no host_env.", esc(s.name))}</div>`}
    <div class="small dim" style="margin-top:8px">${__("The port, the switch and what differs on your machine:")} <button class="link small" data-tab="switch">${__("the Switch tab")}</button>.</div>
  </div>`;
}

// --- build -----------------------------------------------------------------------------------------

function lastTaskOf(name) {
  return state.tasks.find((t) => t.service === name && /^(Update|Build|Start|Turn on)/.test(t.title));
}

function buildCards(s) {
  return `<div class="card"><div class="small" style="color:var(--muted)">${__("Image built from")}</div>
        <div class="big">${s.image.exists ? `${esc(s.image.ref)} <span style="color:var(--faint)">@</span> <span class="selectable">${esc(s.image.revision)}</span>` : __("not built yet")}</div>
        <div class="small" style="color:var(--faint);margin-top:4px">${s.image.exists ? "built " + esc(ago(s.image.created)) : ""}</div></div>
      <div class="card"><div class="small" style="color:var(--muted)">${__("Builds from")}</div>
        <div class="big">${esc(s.desiredRef)}</div>
        <div class="small" style="color:var(--faint);margin-top:4px">${__("repository {0}; its latest commit on every update", esc(s.repo))}</div></div>`;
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
      ${s.builtFrom ? `<div class="card"><div class="small" style="color:var(--muted)">${__("Image built from")}</div><div class="big selectable">${esc(s.builtFrom)}</div>
      <div class="small" style="color:var(--faint);margin-top:6px">${__("Built on this computer as <b>{0}</b>, from the folder as it is. Update builds it again and restarts the service.", esc(s.imageName))}</div></div>`
      : `<div class="card"><div class="small" style="color:var(--muted)">${__("Pulled image")}</div><div class="big selectable">${esc(s.imageName)}</div>
      <div class="small" style="color:var(--faint);margin-top:6px">${__("Its tag is in its compose file or .env. Update pulls it again and restarts the service.")}</div></div>`}
      <h2>${__("Last update")}</h2><pre class="output" id="build-output"></pre></div>`;
    return renderBuildOutput();
  }
  // Drawn again while open (a task started or ended): what is in the box stays.
  const box = body.querySelector("#ref-input");
  const ref = box ? box.value : s.desiredRef;
  body.innerHTML = `<div class="scroll">
    <div class="grid2" id="build-cards" data-ref="${esc(s.desiredRef)}">${buildCards(s)}</div>
    <h2>${__("Build from another ref <span class=\"hint\">A branch, tag or commit of origin; \".\" for your checkout's working tree, uncommitted changes included.</span>")}</h2>
    <div class="row">
      <div class="combo">
        <input type="text" class="ref-input" id="ref-input" value="${esc(ref)}" spellcheck="false" autocomplete="off" placeholder="main">
        <div class="menu hidden" id="branch-menu"></div>
      </div>
      <button class="btn" data-branches title="${__("origin's branches, as they are now")}"></button>
      <button class="btn primary" data-build-update ${busy(s.name) ? "disabled" : ""}>${__("Update from it")}</button>
      <button class="btn" data-ref-save title="${__("Keep it as the ref; the next update builds it")}">${__("Save only")}</button>
      <button class="link small" data-ref-reset>${__("back to rihtim.yaml's")}</button>
    </div>
    <h2>${t ? esc(t.label || t.title) : __("Build output")} <span class="hint">${t ? (t.running ? __("running…") : t.error ? __("failed") : __("finished {0}", esc(ago(t.ended)))) : ""}</span></h2>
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
  button.textContent = m.loading ? __("Loading…") : all ? `${__("{0} branches ▾", all.length)}` : __("Load branches");
  button.disabled = m.loading;
  const open = m.service === state.selected;
  menu.classList.toggle("hidden", !open);
  if (!open) return;
  const shown = matchingBranches();
  menu.innerHTML = shown.map((b, i) => `<button class="item ${i === m.active ? "active" : ""}" data-branch="${esc(b)}" tabindex="-1">${esc(b)}</button>`).join("")
    || `<div class="none">${all ? __("No branch matches; a tag or a commit works too.") : __("Loading the branches…")}</div>`;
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
    toast(__("Could not list the branches"), String(e), "error");
    if (!state.branches[name]) state.branchMenu.service = null;
  }
  state.branchMenu.loading = false;
  paintBranches();
}

function renderBuildOutput() {
  const el = $("#build-output");
  if (!el) return;
  const t = lastTaskOf(state.selected);
  const text = t ? taskTail(t.id) + (t.error ? `\n✗ ${t.error}\n` : "") : __("Nothing built in this session yet.");
  const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 30;
  if (el.textContent === text) return;
  el.textContent = text;
  if (atEnd) el.scrollTop = el.scrollHeight;
}

// --- activity --------------------------------------------------------------------------------------

const AUDIT_CATS = [["", __("All")], ["stack", __("Stack")], ["container", __("Containers")], ["prune", __("Prune")], ["backup", __("Backups")], ["context", __("Contexts")], ["alerts", __("Alerts")]];

async function loadAudit() {
  try {
    state.audit = (await api().AuditLog(200, state.auditFilter.action, state.auditFilter.search)) || [];
    state.auditLoaded = true;
  } catch (e) { /* ignore */ }
  const body = $("#audit-body");
  if (body && state.view === "activity" && state.activityTab === "audit") {
    body.innerHTML = auditTableHTML();
  }
}

function formatAuditTime(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso || "";
  return d.toLocaleString();
}

function formatAuditDur(ms) {
  if (!ms || ms <= 0) return "";
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

function auditTableHTML() {
  const rows = state.audit || [];
  if (!state.auditLoaded) return `${loadingNote(__("Loading audit log…"))}`;
  if (!rows.length) return `<div class="note">${__("No recorded actions match the current filter.")}</div>`;
  return `<table class="grid audit-table">
    <tr><th>${__("Time")}</th><th>${__("Environment")}</th><th>${__("Action")}</th><th>${__("Target")}</th><th>${__("Status")}</th><th>${__("Duration")}</th><th>${__("Detail")}</th></tr>
    ${rows.map((e) => `<tr>
      <td class="mono small dim" title="${esc(e.timestamp)}">${esc(formatAuditTime(e.timestamp))}</td>
      <td class="small">${e.contextName ? `<span class="tag">${esc(e.contextName)}</span>` : ""}</td>
      <td><span class="tag">${esc(e.action)}</span></td>
      <td class="mono small">${esc(e.target || "—")}</td>
      <td class="small ${e.status === "error" ? "bad-text" : "ok-text"}">${e.status === "error" ? __("✗ error") : __("✓ ok")}</td>
      <td class="mono small dim">${esc(formatAuditDur(e.durationMs))}</td>
      <td class="small dim selectable">${esc(e.detail || "")}</td>
    </tr>`).join("")}
  </table>`;
}

const actTasksLabel = () => `${__("Live Tasks")}${state.tasks.length ? ` <span class="tab-count">${state.tasks.length}</span>` : ""}`;

function renderActivity(main) {
  state.unseenTasks = 0;
  renderSidebar();
  const isAudit = state.activityTab === "audit", isApp = state.activityTab === "app";
  if (isApp && olShown()) { // it paints itself; a task began or ended
    const tab = main.querySelector("[data-act-tab=tasks]"), html = actTasksLabel();
    if (tab.innerHTML !== html) tab.innerHTML = html;
    return;
  }
  if (!isAudit && !state.selectedTask && state.tasks.length) state.selectedTask = state.tasks[0].id;
  const t = state.tasks.find((x) => x.id === state.selectedTask);
  // The task shown stays in place, with where it is scrolled to, when tasks start or end.
  const shown = !isAudit && !isApp && t && main.querySelector("#live-task");
  if (shown && shown.dataset.task === t.id) {
    main.querySelector("[data-act-tab=tasks] .tab-count").textContent = state.tasks.length;
    return livePaint();
  }
  main.innerHTML = `<div class="head"><div class="title-row"><h1>${__("Activity")}</h1><span class="full-name">${isApp ? __("What Rıhtım itself did, and what went wrong in it. The containers' logs are on their own pages.") : isAudit ? __("Persistent action history across environments") : __("Running tasks and the latest 50 completed tasks")}</span></div></div>
    <div class="tabs">
      <button class="tab ${!isAudit && !isApp ? "active" : ""}" data-act-tab="tasks">${actTasksLabel()}</button>
      <button class="tab ${isAudit ? "active" : ""}" data-act-tab="audit">${__("Audit Log")}</button>
      <button class="tab ${isApp ? "active" : ""}" data-act-tab="app">${__("App Logs")}</button>
    </div>
    ${isApp ? olHTML() : isAudit ? `<div class="toolbar audit-bar">
      <input type="search" id="audit-search" placeholder="${__("Search actions, targets, details…")}" value="${esc(state.auditFilter.search)}">
      <div class="stack-chips">${AUDIT_CATS.map(([k, lbl]) => `<button class="chip ${state.auditFilter.action === k ? "on" : ""}" data-audit-cat="${k}">${lbl}</button>`).join("")}</div>
      <span class="spacer"></span>
      <button class="btn danger small-btn" data-audit-clear title="${__("Clear persistent audit history")}">${__("Clear")}</button>
    </div>
    <div class="scroll" id="audit-body">${auditTableHTML()}</div>` : `
    ${liveTab(t)}`}`;
  if (isApp) olStart();
  else if (isAudit) loadAudit();
  else if (t) { livePaint(); liveLoad(t); }
}

function paintTaskOutput(t) {
  const el = $("#task-output");
  if (!el || !t) return;
  const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 30;
  el.textContent = taskTail(t.id) + (t.error ? `\n✗ ${t.error}\n` : t.running ? "" : __("\n✓ done\n"));
  if (atEnd) el.scrollTop = el.scrollHeight;
}

// --- configuration -----------------------------------------------------------------------------------

// rihtim.yaml changed on disk (the Switch tab, the YAML tab, Configuration, an editor): what shows it is
// read again, unless it has changes of its own, which are not overwritten.
async function onConfigChanged(stamp) {
  keptDrop(false);
  await switchConfigChanged(stamp);
  if (!Object.keys(state.env.edits || {}).length) {
    state.env.service = null;
    if (state.view === "service" && state.tab === "env") renderTab();
  }
  if (state.yaml.service && !anyYamlDirty()) {
    state.yaml = { service: null };
    if (state.view === "service" && state.tab === "yaml") renderTab();
  }
  if (state.config && !anyConfigDirty()) {
    state.config = null;
    if (state.view === "config") render();
  }
}

async function renderConfig(main) {
  if (!state.config) {
    main.innerHTML = `<div class="scroll">${loadingNote(__("Loading…"))}</div>`;
    try {
      const epoch = workspaceEpoch;
      const config = await api().ReadConfig();
      if (epoch !== workspaceEpoch || state.config || state.view !== "config") return;
      state.config = { ...config, read: config };
      state.configDraft = { rihtim: state.config.rihtim, env: state.config.env };
      for (const f of state.config.envFiles || []) {
        state.config["file:" + f.path] = f.content;
        state.configDraft["file:" + f.path] = f.content;
      }
      // .env.example is there only in a workspace unpacked from a bundle (export zip) that had one.
      if (!(state.configTab in state.configDraft) && !(state.configTab === "example" && state.config.example)) state.configTab = "rihtim";
    } catch (e) {
      main.innerHTML = `<div class="scroll"><div class="note error">${esc(e)}</div></div>`;
      return;
    }
  }
  const d = state.configDraft;
  const dirty = configDirty();
  const file = state.configTab.startsWith("file:") ? (state.config.envFiles || []).find((f) => "file:" + f.path === state.configTab) : null;
  const ws = state.workspace || {};
  main.innerHTML = `<div class="head">
      <div class="title-row"><h1>${__("Configuration")}</h1>
        <button class="path-pill" data-reveal="${esc(cfgDir())}" title="${__("Open folder: {0}", esc(cfgDir()))}">${IC.folder}<span>${esc(shortPath(cfgDir()))}</span>${IC.external}</button>
        <span class="spacer"></span>
        <div class="pop-wrap">
          <button class="btn" data-cfg-export aria-haspopup="menu" aria-expanded="${!!state.cfgExportOpen}">${IC.download}${__("Export ▾")}</button>
          <div class="pop-menu right ${state.cfgExportOpen ? "" : "hidden"}" id="cfg-export-menu" role="menu">
            <button class="pop-item" data-action="export-zip">
              <span class="pt">${IC.download}${__("Export .zip bundle…")}</span>
              <span class="ps">${__("The project's files without passwords, keys or anything of Rıhtım's: you see what is taken out before you save")}</span>
            </button>
            <button class="pop-item" data-action="export-compose">
              <span class="pt">${IC.file}${__("Export standalone Compose…")}</span>
              <span class="ps">${__("The project's own files as they are, nothing of Rıhtım's. Your .env and passwords are in it")}</span>
            </button>
            ${bundleMenuHTML()}
          </div>
        </div>
        <button class="btn danger" data-action="reset" title="${__("Stop the stack and delete its volumes: the database is installed afresh on the next start")}">${IC.trash}${__("Delete data…")}</button></div>
      <div class="facts">${(ws.composeFiles || []).length
        ? `<span>${__("Services:")} <b>${esc(ws.composeFiles.join(", "))}</b> ${__("(docker compose reads them as they are; each service's Files and YAML tabs edit them)")}</span><span>${__("Rıhtım's settings:")} <b>${esc(state.config.file || "rihtim.yaml")}</b> ${__("(shared)")}</span>`
        : `<span>${__("Services, builds, routes and environments: <b>{0}</b> (shared)", esc(state.config.file || "rihtim.yaml"))}</span>`}<span>${__("Your values and keys: <b>.env</b> (yours)")}</span>${ws.gatewayKind ? `<span>${__("Gateway:")} <b>${esc(ws.gatewayKind)}</b></span>` : ""}${ws.developer ? `<span>${__("DEVELOPER =")} <b>${esc(ws.developer)}</b></span>` : ""}</div>
    </div>
    <div class="tabs">
      <button class="tab ${state.configTab === "rihtim" ? "active" : ""}" data-config-tab="rihtim">${esc(state.config.file || "rihtim.yaml")}</button>
      <button class="tab ${state.configTab === "env" ? "active" : ""}" data-config-tab="env">.env</button>
      ${state.config.example ? `<button class="tab ${state.configTab === "example" ? "active" : ""}" data-config-tab="example" title="${__("From an exported bundle: .env without its passwords and keys; read-only")}">.env.example</button>` : ""}
      ${(state.config.envFiles || []).map((f) => `<button class="tab ${state.configTab === "file:" + f.path ? "active" : ""}" data-config-tab="file:${esc(f.path)}" title="${__("Read by {0}", esc(f.services.join(", ")))}">${esc(f.path.replace(/^\.\//, ""))}</button>`).join("")}
    </div>
    <div class="editor">
      ${unfilledNote(state.config.unfilled)}
      <div id="config-msg">${file ? `<div class="note info">${__("An env file of <b>{0}</b>: KEY=value lines, read into the container's environment (the service's environment: goes over it). Saved, it applies on the next start or restart.", esc(file.services.join(", ")))}</div>` : ""}</div>
      ${codeEditor({ id: "config-text", text: state.configTab === "example" ? state.config.example : d[state.configTab], lang: state.configTab === "rihtim" ? "yaml" : "env", readonly: state.configTab === "example" })}
      <div class="row">
        <button class="btn primary" data-config="save" ${dirty ? "" : "disabled"}>${__("Save (Ctrl+S)")}</button>
        <button class="btn" data-config="check">${__("Check")}</button>
        <button class="btn" data-config="revert" ${dirty ? "" : "disabled"}>${__("Revert")}</button>
        <span class="small" style="color:var(--faint)">${__("Saved changes apply on the next start, update or restart; running containers are not touched.")}</span>
      </div>
    </div>`;
  if (state.configTab !== "example" && typeof recentTouch === "function") {
    const tab = state.configTab;
    recentTouch({ config: tab, rel: tab === "rihtim" ? state.config.file || "rihtim.yaml" : tab === "env" ? ".env" : tab.slice(5).replace(/^\.\//, "") });
  }
}

// Unsaved changes in the tab shown: rihtim.yaml and .env are saved together, an env file alone.
let workspaceEpoch = 0;

function anyConfigDirty() {
  return state.config && Object.entries(state.configDraft).some(([k, v]) => v !== state.config[k]);
}

function anyYamlDirty() {
  const y = state.yaml;
  return y.data && (y.data.sections || []).some(sec => y.drafts[sec.id] !== sec.text);
}

function fileDirty() {
  return state.files.draft != null && state.files.draft !== state.files.content;
}

function serviceDirty() {
  return fileDirty() || anyYamlDirty() || Object.keys(state.env.edits || {}).length || swDirty();
}

// Whether what shows may be left: with nothing unsaved, once it is saved, or once its loss is accepted.
async function canLeave(workspace) {
  if (!serviceDirty() && !(workspace && anyConfigDirty())) return true;
  const answer = await askUnsaved(__("What you typed here is not saved. Save it before you go on, or discard it."));
  return answer === "save" ? saveEdits(workspace) : answer;
}

// The same for the open file alone, before another one takes its place.
async function canLeaveFile() {
  if (!fileDirty()) return true;
  const answer = await askUnsaved(__("Your changes to this file are not saved."));
  if (answer !== "save") return answer;
  await fileOp("save");
  return !fileDirty() || notSaved();
}

function askUnsaved(message) {
  return askConfirm(__("Save your changes?"), message, { ok: __("Discard"), danger: true, also: { value: "save", label: __("Save") } });
}

function notSaved() {
  toast(__("Not saved"), __("What kept it from being saved is told where it is edited."), "error");
  return false;
}

// Saves everything typed and not saved: the open file, the YAML entries, the environment, the switch, and
// with a workspace to leave its configuration. False when something could not be.
async function saveEdits(workspace) {
  if (fileDirty()) await fileOp("save");
  const y = state.yaml;
  for (const id of y.data ? (y.data.sections || []).map((x) => x.id) : []) {
    const sec = y.data.sections.find((x) => x.id === id);
    if (state.yaml !== y || !sec || y.drafts[id] === sec.text) continue;
    y.view = id;
    await yamlAction("save");
  }
  if (Object.keys(state.env.edits || {}).length && await task("SetEnv", state.env.service, state.env.edits)) state.env = { service: null, docker: [], edits: {}, host: null };
  if (swDirty() && !swPortProblem()) await swSave();
  if (workspace && anyConfigDirty()) {
    const shown = state.configTab, d = state.configDraft, c = state.config;
    for (const tab of Object.keys(d)) {
      if (state.configDraft !== d || d[tab] === c[tab]) continue;
      state.configTab = tab;
      await configAction("save");
    }
    if (state.configDraft !== d || !anyConfigDirty()) state.configTab = shown;
  }
  return !serviceDirty() && !(workspace && anyConfigDirty()) || notSaved();
}

function resetService() {
  keptLeave();
  state.env = { service: null, docker: [], edits: {}, host: null };
  state.files = { service: null };
  state.yaml = { service: null };
  state.newFile = null;
  Object.assign(SW, { service: null, data: null, draft: null, stale: false, error: "", saving: false });
}

function enterWorkspace(workspace) {
  if (typeof resetPanels === "function") resetPanels();
  workspaceEpoch++;
  if (typeof gtClose === "function") gtClose();
  if (typeof resetExtensionWorkspace === "function") resetExtensionWorkspace();
  $("#service-search").value = "";
  resetService();
  if (typeof aiReset === "function") aiReset();
  keptDrop();
  const l = state.logs;
  if (l.id) api().StopLogs(l.id);
  Object.assign(l, { stream: l.stream + 1, id: null, service: null, of: null, stale: false, pending: null, pendingSize: 0, savedTop: null, lines: [], view: [], held: [], rest: "", error: "" });
  Object.assign(state, {
    workspace, imp: null, config: null, configDraft: null, configTab: "rihtim", services: [], statusLoaded: false, selected: null,
    tabs: {}, branches: {}, branchMenu: { service: null, filter: "", active: -1, loading: false },
    stats: {}, profiles: [], facts: { drift: {}, realm: {} }, view: "welcome",
    traefik: { data: null, error: "", loading: false }, trace: { url: "", data: null, loading: false },
    wsMenuOpen: false, svcMenuOpen: false, cfgExportOpen: false,
  });
  render();
  if (typeof SNAP === "object") { SNAP.asked.clear(); snapAsk(); }
}

function configDirty() {
  const d = state.configDraft, c = state.config;
  if (!c || state.configTab === "example") return false; // to be read again: nothing typed was in it
  if (state.configTab.startsWith("file:")) return d[state.configTab] !== c[state.configTab];
  return d.rihtim !== c.rihtim || d.env !== c.env;
}

// A save that waits on docker compose (it reads the project with the new file) takes seconds: its
// button says so at once, and takes no second click meanwhile.
function showSaving(sel) {
  const b = $(sel);
  if (!b) return;
  b.disabled = true;
  b.textContent = __("Saving…");
}

// The button back as it was, where no repaint put a new one in its place.
function doneSaving(sel, dirty) {
  const b = $(sel);
  if (!b || b.textContent !== __("Saving…")) return;
  b.textContent = __("Save (Ctrl+S)");
  b.disabled = !dirty;
}

let configSaving = false;

// overSaveOk asks before a save goes over what another program wrote to the file after the editor read
// it. was: what the editor read, now: what the file holds.
async function overSaveOk(name, was, now, draft) {
  if (now === was || now === draft) return true;
  return askConfirm(__("{0} changed outside Rıhtım", name), __("Another program saved it after it was opened here. Saving replaces its version with yours."), { ok: __("Save mine") });
}
const keptNote = (name) => `<div class="note error">${__("Not saved: {0} changed outside Rıhtım. Revert shows the file as it is now.", esc(name))}</div>`;

async function configAction(kind) {
  // As they were at the click: a change of the file on disk (this save's too) has them read again.
  const d = state.configDraft, c = state.config;
  if (!c || !d || (kind === "save" && (!configDirty() || configSaving))) return;
  const msg = $("#config-msg") || document.createElement("div"); // saved from another screen, on leaving
  const tab = state.configTab;
  if (kind === "save") {
    configSaving = true;
    showSaving("[data-config=save]");
  }
  try {
    if (kind === "check" && (tab.startsWith("file:") || tab === "example")) {
      const path = tab === "example" ? ".env.example" : tab.slice(5);
      const content = tab === "example" ? c.example : d[tab];
      await api().CheckText(path, content, true);
      if (tab === "example" || d[tab] === content) msg.innerHTML = `<div class="note info">${__("{0} is valid.", esc(path))}</div>`;
      return;
    }
    if (tab.startsWith("file:")) {
      if (kind === "save") {
        const content = d[tab];
        const now = ((await api().ReadConfig()).envFiles || []).find((f) => f.path === tab.slice(5));
        if (now && !(await overSaveOk(tab.slice(5), c[tab], now.content, content))) {
          c[tab] = now.content;
          msg.innerHTML = keptNote(tab.slice(5));
          return;
        }
        if (state.configDraft !== d) return;
        await api().SaveEnvFile(tab.slice(5), content, c.root);
        if (state.configDraft !== d) return;
        c[tab] = content;
        if (typeof recentTouch === "function") recentTouch({ config: tab, rel: tab.slice(5).replace(/^\.\//, ""), edited: true });
        toast(__("Saved"), `${tab.slice(5)}${__(": applies on the next start or restart of its services.")}`);
      } else {
        d[tab] = c[tab];
      }
      return render();
    }
    if (kind === "check") {
      const aside = await api().CheckConfig(d.rihtim, d.env);
      msg.innerHTML = (aside || []).length ? `<div class="note warn">${__("It loads, but a part of it does nothing:")}<br>${aside.map(esc).join("<br>")}</div>`
        : `<div class="note info">${__("rihtim.yaml and .env are valid.")}</div>`;
    } else if (kind === "save") {
      const { rihtim, env } = d;
      const now = await api().ReadConfig(), names = { rihtim: c.file || "rihtim.yaml", env: ".env" };
      for (const k of ["rihtim", "env"]) {
        if (await overSaveOk(names[k], c[k], now[k], d[k])) continue;
        c[k] = now[k];
        msg.innerHTML = keptNote(names[k]);
        return;
      }
      if (state.configDraft !== d) return;
      await api().SaveConfig(rihtim, env, c.root);
      if (state.configDraft !== d) return;
      Object.assign(c, { rihtim, env });
      if (typeof recentTouch === "function") recentTouch({ config: tab, rel: tab === "rihtim" ? c.file || "rihtim.yaml" : ".env", edited: true });
      // Saved: said now, not once the workspace is read again.
      toast(__("Configuration saved"), __("It applies on the next start, update or restart."));
      configSaving = false;
      render();
      await refreshWorkspace();
      if (state.configDraft === d) render();
    } else if (kind === "revert") {
      Object.assign(d, { rihtim: c.rihtim, env: c.env });
      render();
    }
  } catch (e) {
    msg.innerHTML = `<div class="note error">${esc(e)}</div>`;
  } finally {
    if (kind === "save") {
      configSaving = false;
      doneSaving("[data-config=save]", configDirty());
    }
  }
}

// --- files: what a service reads from the workspace, as a project tree ------------------------------------

const KB = (n) => n < 1024 ? `${n} B` : n < 1048576 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1048576).toFixed(1)} MB`;
const SVG_CHEV = `<svg class="chev" viewBox="0 0 16 16"><path d="M6 4l4 4-4 4" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
const SVG_FOLDER = `<svg class="fo" viewBox="0 0 16 16"><path d="M1.5 4A1.5 1.5 0 0 1 3 2.5h3.1l1.6 1.6H13A1.5 1.5 0 0 1 14.5 5.6v6.9A1.5 1.5 0 0 1 13 14H3a1.5 1.5 0 0 1-1.5-1.5z" fill="none" stroke="currentColor" stroke-width="1.1"/></svg>`;

function allFiles(data) {
  return (data && data.mounts || []).flatMap((m) => m.files.map((f) => ({ ...f, mount: m })));
}

const baseName = (p) => String(p).split(/[\\/]/).pop();
const isAbsPath = (p) => /^([A-Za-z]:[\\/]|\/)/.test(p);

function fileIcon(name) {
  const n = name.toLowerCase(), ext = n.includes(".") ? n.slice(n.lastIndexOf(".") + 1) : "";
  if (n.startsWith(".env") || ext === "env") return `<span class="fi env">.e</span>`;
  const icons = {
    yml: ["yml", "Y"], yaml: ["yml", "Y"], properties: ["prop", "≡"], sh: ["sh", "›_"], bash: ["sh", "›_"],
    zip: ["zip", "▤"], jar: ["zip", "▤"], gz: ["zip", "▤"], tar: ["zip", "▤"], tgz: ["zip", "▤"],
    sql: ["sql", "◫"], json: ["json", "{}"], xml: ["xml", "‹›"], jrxml: ["xml", "‹›"], html: ["xml", "‹›"],
    conf: ["conf", "⚙"], cfg: ["conf", "⚙"], ini: ["conf", "⚙"], toml: ["conf", "⚙"],
    pem: ["cert", "✓"], crt: ["cert", "✓"], cer: ["cert", "✓"], key: ["cert", "⚿"], jks: ["cert", "⚿"], p12: ["cert", "⚿"],
    png: ["img", "▣"], jpg: ["img", "▣"], jpeg: ["img", "▣"], svg: ["img", "▣"], pbf: ["img", "▣"], mbtiles: ["img", "▣"],
  };
  const [cls, glyph] = icons[ext] || ["txt", "≣"];
  return `<span class="fi ${cls}">${glyph}</span>`;
}

// treeOf puts the service's files in the workspace's folders; a mounted folder carries its mount.
function treeOf(data) {
  const root = { name: "", path: "", dirs: {}, files: [] };
  const dirAt = (rel) => {
    if (isAbsPath(rel)) {
      const key = "outside:" + rel;
      return root.dirs[key] || (root.dirs[key] = { name: rel, path: key, dirs: {}, files: [], outside: true });
    }
    let n = root, p = "";
    for (const part of rel.split("/").filter(Boolean)) {
      p = p ? `${p}/${part}` : part;
      n = n.dirs[part] || (n.dirs[part] = { name: part, path: p, dirs: {}, files: [] });
    }
    return n;
  };
  const parentOf = (rel) => {
    const i = Math.max(rel.lastIndexOf("/"), isAbsPath(rel) ? rel.lastIndexOf("\\") : -1);
    return i < 0 ? "" : rel.slice(0, i);
  };
  for (const m of data.mounts || []) {
    if (m.kind === "dir") {
      const node = dirAt(m.rel);
      node.mount = m;
      node.more = m.more;
    }
    for (const f of m.files) dirAt(parentOf(f.rel)).files.push({ ...f, mount: m });
  }
  return root;
}

function treeOpen(f, d, depth) {
  if (d.path in f.open) return f.open[d.path];
  // Small trees open whole; a big one shows its first levels and the way to the open file.
  if (f.small) return true;
  const sel = allFiles(f.data).find((x) => x.path === f.path);
  return depth < 2 || (sel && (sel.rel === d.path || sel.rel.startsWith(d.path + "/")));
}

function fileTag(x) {
  const m = x.mount;
  if (x.missing) return `<span class="tag bad">${__("missing")}</span>`;
  if (x.outside) return `${__("outside · read-only")}`;
  if (m.kind === "env") return `${__("env file")}`;
  if (m.kind === "compose") return `${__("compose file")}`;
  if (m.kind === "extends") return `${__("extends {0}", esc(m.base))}`;
  if (m.kind === "static") return `${__("static config")}${m.target ? ` → ${esc(m.target)}` : ""}`;
  if (m.kind === "generated") return `${__("generated")}`;
  if (m.kind === "file") return `→ ${esc(m.target)}${m.readOnly ? __(" · ro") : ""}`;
  return "";
}

function treeHTML(f, node, depth) {
  const byName = (a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
  let html = "";
  for (const d of Object.values(node.dirs).sort(byName)) {
    const open = treeOpen(f, d, depth);
    html += `<button class="tn dir ${d.mount ? "mounted" : ""}" style="--d:${depth}" data-dir="${esc(d.path)}" title="${esc(d.path)}">
      <span class="chev-box ${open ? "open" : ""}">${SVG_CHEV}</span>${SVG_FOLDER}<span class="n">${esc(d.name)}</span>
      ${d.mount ? `<span class="hint">→ ${esc(d.mount.target)}${d.mount.readOnly ? __(" · ro") : ""}</span>` : ""}
      ${d.outside ? "" : `<span class="add" data-new-in="${esc(d.path)}" title="New file in ${esc(d.path)}">+</span>`}
    </button>`;
    if (open) {
      html += treeHTML(f, d, depth + 1);
      if (d.more) html += `<div class="tn more" style="--d:${depth + 1}">${__("… {0}{1} more files", d.more, d.more > 10000 ? "+" : "")}</div>`;
    }
  }
  for (const x of node.files.sort((a, b) => byName({ name: baseName(a.rel) }, { name: baseName(b.rel) }))) {
    html += `<button class="tn file ${x.path === f.path ? "selected" : ""} ${x.text ? "" : "bin"} ${x.missing ? "missing" : ""}" style="--d:${depth}" data-file="${esc(x.path)}" title="${esc(x.rel)}${x.missing ? "" : " · " + KB(x.size)}">
      <span class="chev-box"></span>${fileIcon(baseName(x.rel))}<span class="n">${esc(baseName(x.rel))}</span><span class="hint">${fileTag(x)}</span></button>`;
  }
  return html;
}

async function renderFiles(body, s) {
  let f = state.files;
  const kept = f.service !== s.name && keptTake("files", s.name);
  if (kept) { f = state.files = kept; keptFilesAgain(s.name); }
  if (f.service !== s.name || !f.data) {
    if (f.service !== s.name) f = state.files = { root: state.workspace.root, service: s.name, data: null, path: null, content: null, draft: null, error: "", msg: "", open: {} };
    body.innerHTML = `<div class="scroll">${loadingNote(__("Reading the files…"))}</div>`;
    try {
      f.data = await api().ServiceFiles(s.name);
      f.small = allFiles(f.data).length <= 60;
      f.error = "";
    } catch (e) {
      f.error = String(e);
    }
    if (state.files !== f || state.selected !== s.name || state.tab !== "files") return;
    // A file opened by name or from a search (goto.js): one past the 300 a folder lists goes in the tree.
    if (f.want && f.data) { gtList(f, f.want); f.want = null; }
    if (f.data && (!f.path || !allFiles(f.data).some((x) => x.path === f.path))) {
      const first = allFiles(f.data).find((x) => x.text && !x.generated && x.mount.kind !== "env") || allFiles(f.data).find((x) => x.text) || allFiles(f.data)[0];
      if (first) await loadFile(first.path);
      if (state.files !== f || state.selected !== s.name || state.tab !== "files") return;
    } else if (f.data && f.path && f.content === null) {
      await loadFile(f.path);
      if (state.files !== f || state.selected !== s.name || state.tab !== "files") return;
    }
  }
  paintFiles();
  freshFile();
}

async function loadFile(path) {
  const f = state.files;
  const file = allFiles(f.data).find((x) => x.path === path);
  f.path = path;
  f.content = f.draft = null;
  f.msg = "";
  if (file && !file.missing && typeof recentTouch === "function") recentTouch({ path, rel: file.rel, service: f.service });
  if (file && file.text && !file.missing) {
    try {
      const content = await api().ReadFile(path);
      if (f.path === path && state.files === f) f.content = f.draft = content;
    } catch (e) {
      f.msg = `<div class="note error">${esc(e)}</div>`;
    }
  }
}

function paintFiles() {
  const body = $("#tab-body");
  const f = state.files;
  const s = svc(state.selected);
  if (!body || !s) return;
  if (f.error) { body.innerHTML = `<div class="scroll"><div class="note error">${esc(f.error)}</div></div>`; return; }
  if (!f.data) return; // being read again: who reads them paints them
  const file = allFiles(f.data).find((x) => x.path === f.path);
  body.innerHTML = `<div class="files"><div class="list" id="file-tree">${treePane(s)}</div><div class="pane" id="file-pane">${filePane(s, file)}</div></div>`;
}

function treePane(s) {
  const f = state.files;
  const ws = state.workspace || {};
  const volumes = f.data.volumes || [];
  const empty = !(f.data.mounts || []).length;
  return `<div class="tree-bar"><span>${__("Project")}</span><span class="spacer"></span>
      <button class="icon-btn" data-new-in="" title="${__("New file")}">＋</button>
      <button class="icon-btn" data-files-reload title="${__("Read the files again")}">↻</button>
      <button class="icon-btn" data-files-collapse title="${__("Collapse all")}">⊟</button></div>
    <div class="tn root">${SVG_FOLDER}<b>${esc(ws.project || "workspace")}</b><span class="hint selectable">${esc(ws.dir || ws.root || "")}</span></div>
    ${empty ? `<div class="tn more" style="--d:1">${__("{0} reads no file of the workspace yet. ＋ makes one: mounted into its container, or an env file.", esc(s.label))}</div>` : treeHTML(f, treeOf(f.data), 1)}
    ${volumes.length ? `<div class="tree-sep">${__("Docker volumes")}</div>${volumes.map((v) => `<div class="tn vol" style="--d:1"><span class="chev-box"></span><span class="fi vol">◍</span><span class="n">${esc(v.split(": ")[0])}</span><span class="hint">→ ${esc(v.split(": ")[1] || "")}</span></div>`).join("")}` : ""}`;
}

// paintTree redraws the tree only: the editor beside it keeps its caret and scroll.
function paintTree() {
  const el = $("#file-tree");
  const s = svc(state.selected);
  if (!el || !s) return paintFiles();
  const top = el.scrollTop;
  el.innerHTML = treePane(s);
  el.scrollTop = top;
}

function filePane(s, file) {
  const f = state.files;
  if (!file) return `<div class="note">${__("Pick a file, or make one with ＋.")}</div>`;
  const m = file.mount;
  const inContainer = m.target ? (m.kind === "dir" ? `${m.target.replace(/\/$/, "")}/${file.name}` : m.target) : "";
  const dirty = f.draft !== null && f.draft !== f.content;
  const head = `<div class="row file-head">
      ${fileIcon(baseName(file.rel))}<b class="mono selectable">${esc(file.rel)}</b>
      ${inContainer ? `<span class="dim small">${__("in the container")} <span class="mono selectable">${esc(inContainer)}</span></span>` : ""}
      <span class="spacer"></span>
      <button class="btn" data-reveal="${esc(file.missing ? "" : file.path)}" ${file.missing ? "disabled" : ""}>${__("Show in folder")}</button>
      ${file.generated || file.outside ? "" : `<button class="btn" data-replace="${esc(file.path)}" ${file.missing ? "disabled" : ""} title="${__("Copy another file over this one")}">${__("Replace…")}</button>`}
    </div>`;
  if (file.missing) return `${head}<div class="note error">${__("{0} does not exist: docker would mount an empty folder in its place. Create it, or fix the path in the YAML tab.", esc(m.source))}</div>`;
  if (!file.text) return `${head}<div class="note">${__("A binary file ({0}): not edited here. <b>Replace…</b> puts another file in its place; the container sees the new one at once.", KB(file.size))}</div>`;
  if (f.content === null) return `${head}${f.msg || `${loadingNote(__("Reading…"))}`}`;
  return `${head}
    ${f.msg || ""}
    ${file.generated ? `<div class="note info">${__("Rıhtım writes this from the project and rihtim.yaml: read-only here.")}</div>` : ""}
    ${file.outside ? `<div class="note info">${__("Out of the workspace (<span class=\"mono selectable\">{0}</span>): Rıhtım does not change files outside it, read-only here.", esc(file.path))}
      ${__("To edit it, copy it into the workspace and point the mount there (YAML tab).")}</div>` : ""}
    ${codeEditor({ id: "file-text", text: f.draft, lang: m.kind === "env" && langOf(file.rel) === "plain" ? "env" : langOf(file.rel), readonly: file.generated || file.outside,
      check: /\.(ya?ml|json)$/i.test(file.rel) || m.kind === "env" || langOf(file.rel) === "env" ? baseName(file.rel) : "", env: m.kind === "env" })}
    ${file.generated || file.outside ? "" : `<div class="row">
      <button class="btn primary" data-file-op="save" ${dirty ? "" : "disabled"}>${__("Save (Ctrl+S)")}</button>
      <button class="btn" data-file-op="revert" ${dirty ? "" : "disabled"}>${__("Revert")}</button>
      <span class="small dim">${fileHint(s, m)}</span>
    </div>`}`;
}

function fileHint(s, m) {
  if (m.kind === "compose") return __("The compose file the service is written in: saved once docker compose reads the project with it; the services take it on their next start or restart.");
  if (s.gateway) {
    if (m.kind === "static") return __("Static configuration: applies once the gateway is recreated (Traefik tab, Apply).");
    return __("Dynamic configuration (middlewares, routers, TLS): Traefik reloads it by itself. Certificates and other mounts: Apply in the Traefik tab.");
  }
  if (m.kind === "env") return __("Read into the container's environment on its next start or restart.");
  if (m.kind === "extends") return `${__("The base ({0}) of every service that extends it: they take the change on their next restart.", m.base)}`;
  return __("Saved in place: the container sees it at once; a program that reads it only at startup takes it on a restart.");
}

function restartButton(s) {
  return !s.generated && s.enabled && (s.where === "docker" || s.where === "restarting") ? ` <button class="btn" data-op="restart">${__("↻ Restart {0}", esc(s.label))}</button>` : "";
}

async function fileOp(kind) {
  const f = state.files;
  const s = svc(state.selected);
  const file = allFiles(f.data).find((x) => x.path === f.path);
  if (!file || !s) return;
  if (kind === "revert") { f.draft = f.content; f.msg = ""; return paintFiles(); }
  if (f.saving) return;
  try {
    const { path, draft } = f;
    if (f.root !== state.workspace.root || !fileDirty()) return;
    f.saving = true;
    showSaving("[data-file-op=save]");
    const now = await api().ReadFile(path).catch(() => f.content); // deleted: the save makes it again, or tells
    if (!(await overSaveOk(baseName(file.rel), f.content, now, draft))) {
      f.content = now;
      f.msg = keptNote(baseName(file.rel));
      return;
    }
    if (state.files !== f || f.path !== path) return;
    await api().SaveFile(path, draft, f.root);
    if (state.files !== f || f.path !== path) return;
    f.content = draft;
    if (typeof recentTouch === "function") recentTouch({ path, rel: file.rel, service: f.service, edited: true });
    const apply = s.gateway && file.mount.kind !== "dir" ? ` <button class="btn" data-traefik="apply">${__("Apply: recreate the gateway")}</button>` : "";
    f.msg = `<div class="note info row">${__("Saved {0}.", esc(baseName(file.rel)))}${restartButton(s)}${apply}</div>`;
  } catch (e) {
    f.msg = `<div class="note error">${esc(e)}</div>`;
  } finally {
    f.saving = false;
    if (state.files === f) repaintFile(true);
  }
}

// freshFile reads the open file again where nothing was typed in it: another program may have saved it.
async function freshFile() {
  const f = state.files, path = f.path;
  if (state.view !== "service" || state.tab !== "files" || !f.data || !path || f.content == null || f.saving || fileDirty()) return;
  const now = await api().ReadFile(path).catch(() => f.content);
  if (state.files !== f || f.path !== path || f.saving || fileDirty() || now === f.content) return;
  f.content = f.draft = now;
  f.msg = "";
  if (state.view === "service" && state.tab === "files") repaintFile();
}
window.addEventListener("focus", freshFile);

// repaintFile paints the editor again with the caret and the scroll where they were; focus: it gets the keyboard.
function repaintFile(focus) {
  const ta = $("#file-text");
  focus ||= document.activeElement === ta;
  const pos = ta ? [ta.selectionStart, ta.scrollTop, ta.scrollLeft] : null;
  paintFiles();
  const again = $("#file-text");
  if (again && pos) {
    if (focus) again.focus();
    again.setSelectionRange(pos[0], pos[0]);
    again.scrollTop = pos[1];
    again.scrollLeft = pos[2];
    codeSync(again);
  }
}

// --- a new file --------------------------------------------------------------------------------------------

function newFileDialog(folder) {
  const f = state.files, s = svc(state.selected);
  if (!f.data || !s) return;
  const dirs = (f.data.mounts || []).filter((m) => m.kind === "dir" && !m.missing);
  const inMount = dirs.find((m) => folder && (folder === m.rel || folder.startsWith(m.rel + "/")));
  const nf = { kind: "mount", dir: dirs[0] ? dirs[0].source : "", name: "", path: "", target: "/", targetTouched: false, ro: false, error: "", busy: false };
  if (inMount) {
    nf.kind = "dir";
    nf.dir = inMount.source;
    nf.name = folder === inMount.rel ? "" : folder.slice(inMount.rel.length + 1) + "/";
  } else if (!folder && dirs.length) {
    nf.kind = "dir";
  } else {
    nf.path = (folder || `imports/${s.name}`) + "/";
  }
  state.newFile = nf;
  paintModal();
  const first = $(nf.kind === "dir" ? "#nf-name" : "#nf-path");
  if (first) { first.focus(); first.setSelectionRange(first.value.length, first.value.length); }
}

function nfTarget() {
  const nf = state.newFile;
  const dir = (state.files.data.mounts || []).find((m) => m.source === nf.dir);
  return dir ? `${dir.target.replace(/\/$/, "")}/${nf.name || "…"}` : "";
}

function paintModal() {
  const nf = state.newFile;
  let el = $("#modal");
  if (!nf) { if (el) el.remove(); return; }
  const s = svc(state.selected);
  const dirs = (state.files.data.mounts || []).filter((m) => m.kind === "dir" && !m.missing);
  if (!el) {
    el = document.createElement("div");
    el.id = "modal";
    el.className = "modal-back";
    document.body.appendChild(el);
  }
  el.innerHTML = `<div class="modal">
    <h2>${__("New file for {0}", esc(s.label))}</h2>
    <label class="radio ${dirs.length ? "" : "disabled"}"><input type="radio" name="nf-kind" value="dir" ${nf.kind === "dir" ? "checked" : ""} ${dirs.length ? "" : "disabled"}> ${__("In a folder mounted into the container")} ${dirs.length ? "" : `<span class="dim small">${__("({0} mounts no folder)", esc(s.label))}</span>`}</label>
    ${nf.kind === "dir" ? `<div class="sub">
      <div class="field"><span>${__("Folder")}</span><select id="nf-dir">${dirs.map((m) => `<option value="${esc(m.source)}" ${m.source === nf.dir ? "selected" : ""}>${esc(m.source)}  →  ${esc(m.target)}</option>`).join("")}</select></div>
      <div class="field"><span>${__("Name")}</span><input type="text" id="nf-name" value="${esc(nf.name)}" placeholder="02-more.sql" spellcheck="false"></div>
      <div class="small dim">${__("In the container at once:")} <span class="mono" id="nf-preview">${esc(nfTarget())}</span></div></div>` : ""}
    <label class="radio"><input type="radio" name="nf-kind" value="mount" ${nf.kind === "mount" ? "checked" : ""}> ${__("A new file mounted into the container")}</label>
    ${nf.kind === "mount" ? `<div class="sub">
      <div class="field"><span>${__("In the workspace")}</span><input type="text" id="nf-path" value="${esc(nf.path)}" placeholder="imports/${esc(s.name)}/app.properties" spellcheck="false"></div>
      <div class="field"><span>${__("In the container")}</span><input type="text" id="nf-target" value="${esc(nf.target)}" spellcheck="false"></div>
      <label class="check"><input type="checkbox" id="nf-ro" ${nf.ro ? "checked" : ""}> ${__("read-only in the container")}</label>
      <div class="small dim">${__("Added to {0}'s volumes in {1}; mounted on its next start or restart.", esc(s.label), (state.workspace && (state.workspace.composeFiles || []).length) ? __("its compose file") : "rihtim.yaml")}</div></div>` : ""}
    ${s.generated ? "" : `<label class="radio"><input type="radio" name="nf-kind" value="env" ${nf.kind === "env" ? "checked" : ""}> ${__("A new env file")}</label>
    ${nf.kind === "env" ? `<div class="sub">
      <div class="field"><span>${__("In the workspace")}</span><input type="text" id="nf-path" value="${esc(nf.path || `envs/${s.name}.env`)}" spellcheck="false"></div>
      <div class="small dim">${__("Added to {0}'s env_files; read on its next start or restart.", esc(s.label))}</div></div>` : ""}`}
    ${nf.error ? `<div class="note error">${esc(nf.error)}</div>` : ""}
    <div class="row" style="justify-content:flex-end;margin-top:14px">
      <button class="btn" data-nf="cancel">${__("Cancel")}</button>
      <button class="btn primary" data-nf="create" ${nf.busy ? "disabled" : ""}>${__("Create")}</button>
    </div></div>`;
}

function nfInput(t) {
  const nf = state.newFile;
  if (!nf) return false;
  if (t.name === "nf-kind") {
    nf.kind = t.value;
    if (nf.kind === "env" && !nf.path.match(/env/)) nf.path = `envs/${state.selected}.env`;
    if (nf.kind === "mount" && (!nf.path || nf.path.match(/^envs\//))) nf.path = `imports/${state.selected}/`;
    nf.error = "";
    paintModal();
    const first = $(nf.kind === "dir" ? "#nf-name" : "#nf-path");
    if (first) first.focus();
    return true;
  }
  if (t.id === "nf-dir") { nf.dir = t.value; $("#nf-preview").textContent = nfTarget(); return true; }
  if (t.id === "nf-name") { nf.name = t.value; $("#nf-preview").textContent = nfTarget(); return true; }
  if (t.id === "nf-path") {
    nf.path = t.value;
    if (nf.kind === "mount" && !nf.targetTouched) {
      nf.target = "/" + baseName(t.value);
      $("#nf-target").value = nf.target;
    }
    return true;
  }
  if (t.id === "nf-target") { nf.target = t.value; nf.targetTouched = true; return true; }
  if (t.id === "nf-ro") { nf.ro = t.checked; return true; }
  return false;
}

async function nfCreate() {
  const nf = state.newFile, s = svc(state.selected), f = state.files;
  if (!nf || !s) return;
  nf.busy = true;
  nf.error = "";
  paintModal();
  try {
    const path = await api().CreateFile(s.name, {
      kind: nf.kind, dir: nf.dir, path: nf.kind === "dir" ? nf.name : (nf.kind === "env" && !nf.path ? `envs/${s.name}.env` : nf.path),
      target: nf.target, readOnly: nf.ro,
    });
    state.newFile = null;
    paintModal();
    f.data = await api().ServiceFiles(s.name);
    f.small = allFiles(f.data).length <= 60;
    const made = allFiles(f.data).find((x) => x.path === path);
    if (made) {
      // The way to it opens.
      const parts = made.rel.split("/");
      for (let i = 1; i < parts.length; i++) f.open[parts.slice(0, i).join("/")] = true;
    }
    await loadFile(path);
    if (nf.kind !== "dir") {
      if (!anyYamlDirty()) state.yaml = { service: null };
      if (!anyConfigDirty()) state.config = null;
      f.msg = `<div class="note info row">${__("Made it, and added it to {0}'s volumes.", esc(s.label))}${restartButton(s)}</div>`;
    } else {
      f.msg = `<div class="note info">${__("Made it: the container sees it already.")}</div>`;
    }
    paintFiles();
    const ta = $("#file-text");
    if (ta) ta.focus();
  } catch (e) {
    nf.busy = false;
    nf.error = String(e);
    paintModal();
  }
}

// --- the service's own YAML -------------------------------------------------------------------------------

async function renderYaml(body, s) {
  let y = state.yaml;
  const kept = y.service !== s.name && keptTake("yaml", s.name);
  if (kept) { y = state.yaml = kept; keptYamlAgain(s.name); }
  if (y.service !== s.name || !y.data) {
    if (y.service !== s.name) y = state.yaml = { root: state.workspace.root, service: s.name, data: null, drafts: {}, error: "", msg: "", view: "" };
    body.innerHTML = `<div class="scroll">${loadingNote(__("Reading its configuration…"))}</div>`;
    try {
      await loadYaml(y);
    } catch (e) {
      y.error = String(e);
    }
    if (state.yaml !== y || state.selected !== s.name || state.tab !== "yaml") return;
    if (y.data) yamlResolve(y);
  }
  paintYaml();
}

// yamlResolve asks docker compose what it makes of the service, which takes it a second or more: the
// entries do not wait for it.
async function yamlResolve(y) {
  let text = "";
  try { text = await api().ServiceCompose(y.service); } catch { /* as before the first start: the view says so */ }
  if (state.yaml !== y || y.compose === text) return;
  y.compose = text;
  if (y.view === "resolved" && state.view === "service" && state.tab === "yaml" && state.selected === y.service) paintYaml();
}

// loadYaml reads the service's entries afresh: drafts become what the files hold.
async function loadYaml(y) {
  y.data = await api().ServiceYAML(y.service);
  y.drafts = {};
  for (const sec of y.data.sections || []) y.drafts[sec.id] = sec.text;
  if (!y.view || (y.view !== "resolved" && !y.drafts.hasOwnProperty(y.view))) y.view = (y.data.sections || [])[0] ? y.data.sections[0].id : "resolved";
  y.error = "";
}

const yamlSection = (y) => ((y.data && y.data.sections) || []).find((x) => x.id === y.view);

function yamlDirty(y) {
  const sec = yamlSection(y);
  return !!sec && y.drafts[sec.id] !== sec.text;
}

function yamlHint(sec) {
  if (sec.missing) return `${__("Not in {0} yet: the defaults apply. Saved, the entry is added.", esc(sec.file))}`;
  if (sec.id === "compose") return `${__("The service as the project's compose file has it; the rest of {0} stays as it is.", esc(sec.file))}`;
  return __("What only Rıhtım reads (route, group, build from a branch…); the rest of the file stays as it is.");
}

function paintYaml() {
  const body = $("#tab-body");
  const y = state.yaml;
  const s = svc(state.selected);
  if (!body || !s) return;
  if (y.error && !y.data) { body.innerHTML = `<div class="scroll"><div class="note error">${esc(y.error)}</div></div>`; return; }
  const d = y.data;
  const sec = yamlSection(y);
  const dirty = yamlDirty(y);
  const tabs = (d.sections || []).map((x) => `<button class="${y.view === x.id ? "on" : ""}" data-yaml-view="${esc(x.id)}" title="${esc(x.file)} › ${esc(x.path)}">${esc(baseName(x.file))} › ${esc(x.path)}${y.drafts[x.id] !== x.text ? " •" : ""}</button>`).join("");
  body.innerHTML = `<div class="toolbar">
      <div class="seg">
        ${tabs}
        <button class="${y.view === "resolved" ? "on" : ""}" data-yaml-view="resolved">${__("docker compose gets")}</button>
      </div>
      <span class="spacer"></span>
      <span class="small dim">${sec ? yamlHint(sec)
        : __("The service with Rıhtım's override merged over it: variables and env files read, paths absolute. Read-only.")}</span>
    </div>
    <div class="editor">
      <div id="yaml-msg">${y.msg || ""}</div>
      ${sec
        ? `${codeEditor({ id: "yaml-text", text: y.drafts[sec.id], lang: "yaml", entry: { service: s.name, id: sec.id } })}
          <div class="row">
            <button class="btn primary" data-yaml="save" ${dirty ? "" : "disabled"}>${__("Save (Ctrl+S)")}</button>
            <button class="btn" data-yaml="check">${__("Check")}</button>
            <button class="btn" data-yaml="revert" ${dirty ? "" : "disabled"}>${__("Revert")}</button>
            <span class="small dim">${s.gateway ? __("Applies once the gateway is recreated (Traefik tab, Apply).") : __("Applies on the next start or restart; the running container is not touched.")}</span>
          </div>`
        : y.compose === undefined ? loadingNote(__("Loading…"))
        : codeEditor({ text: y.compose || __("# Not generated yet: start the stack once.\n"), lang: "yaml", readonly: true })}
    </div>`;
}

async function yamlAction(kind) {
  const y = state.yaml;
  const s = svc(state.selected);
  const sec = yamlSection(y);
  if (!s || !sec || s.name !== y.service || y.root !== state.workspace.root) return;
  if (kind === "save" && (!yamlDirty(y) || y.saving)) return;
  try {
    if (kind === "revert") {
      y.drafts[sec.id] = sec.text;
      y.msg = "";
    } else if (kind === "check") {
      await api().CheckServiceYAML(s.name, sec.id, y.drafts[sec.id]);
      y.msg = `<div class="note info">${__("Valid: the workspace loads with it.")}</div>`;
    } else if (kind === "save") {
      y.saving = true;
      showSaving("[data-yaml=save]");
      const saved = y.drafts[sec.id];
      const now = ((await api().ServiceYAML(s.name)).sections || []).find((x) => x.id === sec.id);
      if (now && !(await overSaveOk(sec.file, sec.text, now.text, saved))) {
        sec.text = now.text;
        y.msg = keptNote(sec.file);
        if (state.yaml === y && state.tab === "yaml") paintYaml();
        return;
      }
      if (state.yaml !== y) return;
      await api().SaveServiceYAML(s.name, sec.id, saved, y.root);
      if (state.yaml !== y) return;
      // Saved: said now; the entries and what docker compose gets for them are read again after.
      const restart = !s.generated && s.enabled && (s.where === "docker" || s.where === "restarting") ? ` <button class="btn" data-op="restart">${__("↻ Restart {0}", esc(s.label))}</button>` : "";
      const apply = s.gateway ? ` <button class="btn" data-traefik="apply">${__("Apply: recreate the gateway")}</button>` : "";
      y.msg = `<div class="note info row">${__("Saved to {0}.", esc(sec.file))}${restart}${apply}</div>`;
      sec.text = saved;
      if (state.tab === "yaml") paintYaml();
      const fresh = { service: y.service, view: y.view };
      await loadYaml(fresh);
      if (state.yaml !== y) return;
      for (const old of y.data.sections) {
        const id = old.id;
        if (id in fresh.drafts && y.drafts[id] !== (id === sec.id ? saved : old.text)) fresh.drafts[id] = y.drafts[id];
      }
      y.data = fresh.data;
      y.drafts = fresh.drafts;
      yamlResolve(y);
      if (!anyConfigDirty()) state.config = null;
      if (!fileDirty()) state.files = { service: null };
      await refreshWorkspace();
    }
  } catch (e) {
    y.msg = `<div class="note error">${esc(e)}</div>`;
  } finally {
    if (kind === "save") y.saving = false;
  }
  if (state.yaml === y && state.tab === "yaml") paintYaml();
}

// --- Traefik ------------------------------------------------------------------------------------------

async function renderTraefik(body, s) {
  const t = state.traefik;
  body.innerHTML = `<div class="scroll" id="traefik-body">${traefikHTML(s)}</div>`;
  if (t.loading) return;
  t.loading = true;
  try {
    t.data = await api().Traefik();
    t.error = "";
  } catch (e) {
    t.error = String(e);
  }
  t.loading = false;
  const el = $("#traefik-body");
  if (el && state.tab === "traefik") el.innerHTML = traefikHTML(s);
}

function traefikHTML(s) {
  const t = state.traefik, ws = state.workspace || {}, info = t.data;
  const routeInfo = (name) => (info && info.routes || []).find((r) => r.service === name);
  const routes = state.services.filter((x) => x.route);
  const target = (x) => x.routeTo ? `<span class="tag" title="${__("Several services have this route; the gateway sends it to the first that is on")}">${__("goes to {0}", esc(x.routeTo))}</span>`
    : x.where === "host" ? `<span class="tag host">${__("your machine :")}${x.localPort}</span>`
    : x.where === "docker" ? `<span class="tag on">${__("container")}</span>` : `<span class="tag">${esc(WHERE[x.where] || x.where)}</span>`;
  const routers = info && info.routers || [];
  const mws = info && info.middlewares || [];
  const certs = info && info.certificates || [];
  // Who uses a middleware: the running Traefik's word, else the routes and chains of the files.
  const users = (m) => {
    if ((m.usedBy || []).length) return m.usedBy;
    const out = [];
    for (const r of info.routes || []) if ((r.middlewares || []).includes(m.name)) out.push(`${__("route {0}", r.route)}`);
    for (const c of mws) {
      if (c.type.toLowerCase() !== "chain") continue;
      const prov = c.name.includes("@") ? c.name.slice(c.name.lastIndexOf("@")) : "";
      const members = ((c.config || {}).middlewares || []).map((n) => String(n).includes("@") ? String(n) : n + prov);
      if (members.includes(m.name)) out.push(c.name);
    }
    return out;
  };
  return `
    <div class="row" style="margin-bottom:14px">
      <button class="btn primary" data-traefik="apply" ${busy(s.name) ? "disabled" : ""} title="${__("Write traefik.yml afresh and start a new gateway container")}">${__("Apply: recreate the gateway")}</button>
      <button class="btn" data-traefik="reload">${__("Reload")}</button>
      ${ws.dashboardUrl ? `<button class="btn" data-open="${esc(ws.dashboardUrl)}">${__("Dashboard ↗")}</button>` : ""}
      <span class="spacer"></span>
      ${info && info.version ? `<span class="dim">${__("Traefik {0}", esc(info.version))}</span>` : ""}
    </div>
    <h2>${__("Try a URL <span class=\"hint\">What a request goes through, and the path the service gets: in its container, or in your IDE</span>")}</h2>
    <div class="row"><input type="text" id="trace-url" value="${esc(state.trace.url)}" placeholder="${__("{0}, or just {1}", "https://localhost/api/train/actuator/health", "/api/train/actuator/health")}" spellcheck="false" style="flex:1">
      <button class="btn" data-traefik="trace" ${state.trace.loading ? "disabled" : ""}>${__("Trace")}</button></div>
    <div id="trace-result">${traceHTML(state.trace.data)}</div>
    ${info && (info.warnings || []).length ? `<div class="note warn" style="margin-top:14px">${info.warnings.map(esc).join("<br>")}</div>` : ""}
    <h2>${__("Routes of Rıhtım <span class=\"hint\">Your machine first: a service listening on its local port gets the requests</span>")}</h2>
    ${routes.length ? `<table class="grid"><tr><th>${__("Prefix")}</th><th>${__("Service")}</th><th>${__("Entry points")}</th><th>${__("Middlewares")}</th><th>${__("Goes to")}</th><th></th></tr>
      ${routes.map((x) => {
        const r = routeInfo(x.name) || {};
        const chain = [...(r.strip ? [`${__("strip {0}", r.route)}`] : []), ...(r.middlewares || [])];
        return `<tr><td class="mono">${esc(x.route)}</td><td><button class="link" data-select="${esc(x.name)}">${esc(x.label)}</button></td>
        <td>${(r.entryPoints || []).map((e) => `<span class="tag">${esc(e)}</span>`).join("")}${r.tls ? `<span class="tag on">${__("TLS")}</span>` : ""}</td>
        <td class="mono small">${esc(chain.join(" → "))}</td>
        <td>${target(x)}${x.localPort ? ` <span class="small dim">${__("IDE port {0}", x.localPort)}</span>` : ""}</td>
        <td>${x.url ? `<button class="link" data-open="${esc(x.url)}">${esc(x.url)} ↗</button>${x.ownRouters ? "" : ` <button class="link small" data-trace-url="${esc(x.url)}">${__("trace")}</button>`}` : ""}</td></tr>`;
      }).join("")}</table>`
      : `<div class="note">${__("No service has a route. Give one <span class=\"mono\">route: /api</span> and <span class=\"mono\">port</span> in its YAML tab.")}</div>`}
    ${mws.length ? `<h2>${__("Middlewares <span class=\"hint\">What each does to a request; from the project's dynamic files{0}</span>", info.api ? __(" and the running Traefik") : "")}</h2>
      <table class="grid"><tr><th>${__("Middleware")}</th><th>${__("What it does")}</th><th>${__("Used by")}</th><th>${__("From")}</th></tr>
        ${mws.map((m) => `<tr class="${m.status && m.status !== "enabled" ? "off" : ""}">
          <td class="mono">${esc(m.name)}${m.status && m.status !== "enabled" ? ` <span class="tag bad">${esc(m.status)}</span>` : ""}
            <div class="small dim">${esc(m.type)}</div>${(m.error || []).length ? `<div class="small" style="color:var(--red)">${esc(m.error.join("; "))}</div>` : ""}</td>
          <td class="mono small">${esc(m.does)}</td>
          <td class="small">${users(m).map(esc).join("<br>") || `<span class="dim">${__("nothing")}</span>`}</td>
          <td class="small dim mono">${esc(m.source)}</td></tr>`).join("")}</table>` : ""}
    ${certs.length ? `<h2>${__("Certificates")}</h2><div class="certs">${certs.map((c) => `<div class="cert ${c.error ? "bad" : c.daysLeft < 0 ? "bad" : c.daysLeft < 30 ? "warn" : ""}">
        <div><b class="mono">${esc(c.rel || c.file)}</b>${c.default ? ` <span class="tag">${__("default")}</span>` : ""}${c.selfSigned ? ` <span class="tag">${__("self-signed")}</span>` : ""}</div>
        ${c.error ? `<div class="small" style="color:var(--red)">${esc(c.error)}</div>` : `
        <div class="small">${__("For")} <span class="mono">${esc((c.names || []).join(", ") || "?")}</span></div>
        <div class="small dim">${__("Issued by {0} ·", esc(c.issuer || "?"))} ${c.daysLeft < 0 ? `<b style="color:var(--red)">${__("expired {0} days ago", -c.daysLeft)}</b>` : `${__("valid until {0} ({1} days)", esc(c.notAfter.slice(0, 10)), c.daysLeft)}`}</div>`}
      </div>`).join("")}</div>` : ""}
    <h2>${__("Where Traefik is configured")}</h2>
    <table class="grid where">
      <tr><td>${__("<b>Static</b>: entry points, providers, certificates resolvers, log, API")}</td>
        <td>${__("The project's <span class=\"mono\">traefik.yml</span> (Files tab) and <span class=\"mono\">gateway.static</span> (YAML tab), merged into <span class=\"mono\">.rihtim/generated/traefik/traefik.yml</span>")}</td>
        <td><button class="btn" data-tab="files">${__("Files")}</button> <button class="btn" data-tab="yaml">YAML</button><div class="small dim">${__("Apply to take it")}</div></td></tr>
      <tr><td>${__("<b>Dynamic files</b>: middlewares, routers, services, TLS")}</td>
        <td>${__("The project's dynamic configuration files (<span class=\"mono\">middleware.yml</span>...)")}</td>
        <td><button class="btn" data-tab="files">${__("Files")}</button><div class="small dim">${__("Traefik reloads them")}</div></td></tr>
      <tr><td>${__("<b>Labels</b>: a service's own routers (<span class=\"mono\">traefik.tcp.routers.kafka...</span>)")}</td>
        <td>${__("Each service's YAML tab, under <span class=\"mono\">compose: labels:</span>")}</td>
        <td><div class="small dim">${__("On the service's restart")}</div></td></tr>
      <tr><td>${__("<b>Routes of Rıhtım</b>: a path prefix to a service, or to your IDE")}</td>
        <td>${__("A service's <span class=\"mono\">route</span>, <span class=\"mono\">port</span>, <span class=\"mono\">local_port</span>, <span class=\"mono\">router</span> (entry points, TLS, middlewares) in its YAML tab")}</td>
        <td><div class="small dim">${__("At once")}</div></td></tr>
      <tr><td>${__("<b>Ports, mounts, certificates</b> of the gateway container")}</td>
        <td>${__("<span class=\"mono\">gateway.port</span>, <span class=\"mono\">gateway.compose</span> (ports, volumes) in the YAML tab")}</td>
        <td><button class="btn" data-tab="yaml">YAML</button><div class="small dim">${__("Apply to take it")}</div></td></tr>
    </table>
    <h2>${__("Routers in Traefik")} ${t.loading ? `<span class="hint">${__("asking Traefik…")}</span>` : ""}</h2>
    ${t.error ? `<div class="note error">${esc(t.error)}</div>`
      : !info ? "" : !info.api ? `<div class="note">${__("Traefik's API is off. Give the gateway a <span class=\"mono\">dashboard_port</span> (YAML tab) to see every router here: labels, files and Rıhtım's.")}</div>`
      : info.error ? `<div class="note warn">${esc(info.error)}</div>`
      : `<table class="grid"><tr><th></th><th>${__("Router")}</th><th>${__("Rule")}</th><th>${__("Entry points")}</th><th>${__("Service")}</th><th>${__("Middlewares")}</th><th>${__("From")}</th></tr>
        ${routers.map((r) => `<tr class="${r.status === "enabled" ? "" : "off"}"><td><span class="tag">${esc(r.protocol)}</span></td>
          <td class="mono">${esc(r.name)}${r.status !== "enabled" ? ` <span class="tag bad">${esc(r.status)}</span>` : ""}${(r.error || []).length ? `<div class="small" style="color:var(--red)">${esc(r.error.join("; "))}</div>` : ""}</td>
          <td class="mono">${esc(r.rule)}</td><td>${esc((r.entryPoints || []).join(", "))}${r.tls ? ` <span class="tag on">${__("TLS")}</span>` : ""}</td><td class="mono">${esc(r.service)}</td>
          <td class="mono small">${esc((r.middlewares || []).join(", "))}</td><td class="dim">${esc(r.provider)}</td></tr>`).join("")}</table>
        <h2>${__("Entry points")}</h2>
        <div class="row">${(info.entryPoints || []).map((e) => `<span class="tag">${esc(e.name)} <span class="mono">${esc(e.address)}</span></span>`).join("")}</div>`}`;
}

// traceHTML shows a request followed through its route: each step and the path after it.
function traceHTML(t) {
  if (state.trace.loading) return `<div class="note">${__("Following it…")}</div>`;
  if (!t) return "";
  if (t.error) return `<div class="note warn">${esc(t.error)}</div>`;
  const mark = { changed: "→", same: "·", stop: "✗", note: "!" };
  const target = svc(t.service);
  const live = target && target.where === "host" ? "local" : "container";
  return `<table class="grid trace"><tr><th></th><th>${__("Step")}</th><th>${__("What it does")}</th><th>${__("Path after it")}</th></tr>
      ${t.steps.map((x) => `<tr class="${x.effect}"><td class="mk">${mark[x.effect] || ""}</td><td class="mono">${esc(x.what)}</td>
        <td class="small">${esc(x.does)}${x.note ? `<div class="${x.effect === "stop" ? "" : "dim"}">${esc(x.note)}</div>` : ""}</td>
        <td class="mono">${esc(x.path)}</td></tr>`).join("")}
    </table>
    ${t.ended ? `<div class="note warn">${__("The request ends before <b>{0}</b>.", esc(t.service))}</div>`
      : `<div class="note info"><b>${esc(t.service)}</b> ${__("gets")} <b class="mono selectable">${esc(t.path)}</b>
        <div class="small ${live === "container" ? "" : "dim"}">${__("in its container:")} <span class="mono selectable">${esc(t.container)}</span>${live === "container" ? __(" ← now") : ""}</div>
        ${t.local ? `<div class="small ${live === "local" ? "" : "dim"}">${__("in your IDE:")} <span class="mono selectable">${esc(t.local)}</span>${live === "local" ? __(" ← now") : ""}</div>` : ""}</div>`}`;
}

async function traceURL(url) {
  const tr = state.trace;
  if (url !== undefined) tr.url = url;
  if (!tr.url.trim()) return;
  if ($("#trace-url") && $("#trace-url").value !== tr.url) $("#trace-url").value = tr.url;
  tr.loading = true;
  const el = $("#trace-result");
  if (el) el.innerHTML = traceHTML(null);
  try { tr.data = await api().Trace(tr.url); } catch (e) { tr.data = { error: String(e) }; }
  tr.loading = false;
  const box = $("#trace-result");
  if (box) box.innerHTML = traceHTML(tr.data);
}

async function traefikAction(kind) {
  if (kind === "apply") {
    if (!await task("RecreateGateway")) return;
    toast(__("Recreating the gateway"), __("Its configuration is written afresh; routes answer again in a few seconds."));
    setTimeout(() => { if (state.tab === "traefik") renderTab(); }, 4000);
    return;
  }
  if (kind === "reload") return renderTab();
  if (kind === "trace") return traceURL($("#trace-url") ? $("#trace-url").value : undefined);
}

// --- workspaces ------------------------------------------------------------------------------------

async function renderWorkspaces(main) {
  try { state.workspaces = (await api().Workspaces()) || []; } catch (e) { state.workspaces = []; }
  await loadHome();
  if (state.view !== "workspaces") return;
  const cur = (state.workspace && state.workspace.root || "").toLowerCase();
  main.innerHTML = `<div class="head plain"><div class="title-row"><h1>${__("Workspaces")}</h1>
      <span class="full-name ws-about">${__("Every compose project you work on, each with its own gateway, state and env files")}</span>
      <button class="btn primary" data-action="open-project" title="${LINK_TIP}">${IC.anchor}${__("Open a ready project…")}</button>
      <button class="btn" data-action="new-workspace" title="${__("From a project folder, a compose file, a bundle or the open workspace; a folder that is a workspace already opens")}">${IC.plus}${__("New workspace…")}</button></div></div>
    <div class="scroll">
      ${state.home ? `<div class="ws-home">
        <div><b>${__("Workspaces folder")}</b> <span class="dim">${__("· an import copies the project here, a bundle is unpacked here")}</span></div>
        <div class="row"><span class="mono selectable">${esc(state.home.dir)}</span>${state.home.isDefault ? `<span class="tag">${__("default")}</span>` : ""}
          <span class="spacer"></span>
          <button class="btn" data-reveal="${esc(state.home.dir)}">${__("Folder")}</button>
          <button class="btn" data-home="choose">${__("Change…")}</button>
          ${state.home.isDefault ? "" : `<button class="btn" data-home="reset" title="${esc(state.home.default)}">${__("Default")}</button>`}</div>
        ${state.home.synced ? `<div class="note warn small">${__("This folder is synced by OneDrive (or the like). Containers mount files from the workspaces: keep them on this device")}
          ${__("(right click → <i>Always keep on this device</i>) or pick a folder outside the sync, so a file is not locked or offloaded while a container uses it.")}</div>` : ""}
      </div>` : ""}
      <div class="ws-list ws-docker"><div class="ws ${enOn() ? "current" : ""}">
          <div class="n">${__("Docker")} ${enOn() ? `<span class="tag on">${__("open")}</span>` : ""}</div>
          <div class="acts">${enOn() ? "" : `<button class="btn primary" data-docker-view>${__("Open")}</button>`}</div>
          <div class="p">${__("All containers, without a workspace")}</div>
        </div></div>
      ${state.workspaces.length ? `<div class="ws-list">${state.workspaces.map((w) => `
        <div class="ws ${w.root.toLowerCase() === cur ? "current" : ""} ${w.missing ? "missing" : ""}">
          <div class="n">${esc(w.name)} ${w.base ? `<span class="tag" title="Made from ${esc(w.base)}: its services, files and gateway">${__("from {0}", esc(w.base))}</span>` : ""}${w.dir ? `<span class="tag" title="${__("The project is used from its own folder; Rıhtım's files are in {0}", esc(w.root))}">${__("in its own folder")}</span>` : ""}${w.root.toLowerCase() === cur ? `<span class="tag on">${__("open")}</span>` : ""}${w.missing ? `<span class="tag">${__("folder missing")}</span>` : ""}</div>
          <div class="acts">
            ${w.missing || w.root.toLowerCase() === cur ? "" : `<button class="btn primary" data-ws-open="${esc(w.root)}">${__("Open")}</button>`}
            <button class="btn" data-reveal="${esc(w.dir || w.root)}" ${w.missing ? "disabled" : ""}>${IC.folder}${__("Folder")}</button>
            <button class="btn ghost" data-ws-remove="${esc(w.root)}" title="${__("Take it off this list; the folder stays")}">${__("Remove")}</button>
            <button class="btn danger" data-ws-delete="${esc(w.root)}" title="${__("Delete it and all it left: its folder, containers, volumes, built images and backup jobs")}">${IC.trash}${__("Delete…")}</button>
          </div>
          <div class="p selectable">${esc(w.dir || w.root)}</div>
        </div>`).join("")}</div>` : `<div class="note">${__("No workspaces yet. <b>New workspace</b> makes the first one from a docker compose project.")}</div>`}
      <h2 style="margin-top:26px">${__("How it works")}</h2>
      <div class="note">
        ${__("<b>Open a ready project</b> is for a compose project you already have, started with <code>docker compose up -d</code> or not. Its files stay in their folder and are not copied, nothing of Rıhtım's is added there, and its running containers go on. What you edit in Rıhtım is saved to the files in that folder; Rıhtım's own files are kept in the workspaces folder.<br><br>")}
        ${__("<b>New workspace</b> reads a project's compose files (anchors, <code>include</code>, <code>extends</code>, every <code>-f</code> file), its env files and mounts,")}
        ${__("and its Traefik (entry points, static configuration, dynamic files, labels). It copies the project into a new folder of the workspaces folder")}
        ${__("and writes a small <b>rihtim.yaml</b> there that names the compose files: docker compose reads them as they are, and runs them with Rıhtım's override on top")}
        ${__("(the gateway's routes, the switch, the services you turn off). What you edit in Rıhtım changes the copy, never the original. (Or, if you choose, rihtim.yaml goes next to the compose file.)")}
        ${__("A Traefik router on a plain <code>PathPrefix</code> becomes a route that can go to your IDE instead of the container.<br><br>")}
        ${__("<b>Export bundle</b> zips the workspace without its passwords and keys for another machine; <b>Export compose</b> writes it as a plain docker compose project, passwords included.")}
      </div>
    </div>`;
}

// lockScreen covers the window while a long operation runs that nothing may interrupt (a workspace
// being deleted): no click or key reaches the app under it. Its line follows the backend's
// wsdelete:step events. It returns the function that takes it away.
function lockScreen(title, line) {
  const back = document.createElement("div");
  back.className = "busy-lock";
  back.setAttribute("role", "alertdialog");
  back.setAttribute("aria-modal", "true");
  back.setAttribute("aria-busy", "true");
  back.innerHTML = `<div class="busy-box"><div class="busy-title"><span class="spinner"></span>${esc(title)}…</div>
    <div class="busy-line small dim">${esc(line || "")}</div>
    <div class="busy-note small dim">${__("Please wait: this can take a minute. Do not close Rıhtım.")}</div></div>`;
  const stop = (ev) => { ev.preventDefault(); ev.stopImmediatePropagation(); };
  const events = ["keydown", "keyup", "keypress", "mousedown", "click", "dblclick", "contextmenu", "wheel"];
  events.forEach((t) => window.addEventListener(t, stop, { capture: true, passive: false }));
  // Keys go through keymap.js's first listener, before the shortcuts registered on window.
  window.rihtimKeyLock = stop;
  const off = window.runtime && window.runtime.EventsOn
    ? window.runtime.EventsOn("wsdelete:step", (text) => { const l = back.querySelector(".busy-line"); if (l) l.textContent = text; })
    : null;
  if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
  document.body.appendChild(back);
  return () => {
    events.forEach((t) => window.removeEventListener(t, stop, { capture: true }));
    if (window.rihtimKeyLock === stop) window.rihtimKeyLock = null;
    if (typeof off === "function") off();
    back.remove();
  };
}

// deleteWorkspace deletes a workspace and all it left, once the developer has seen what goes.
async function deleteWorkspace(root) {
  let plan;
  try { plan = await api().PlanDeleteWorkspace(root); } catch (e) { return toast(__("Cannot delete it"), String(e), "error"); }
  if ((plan.variants || []).length) {
    return toast(__("Delete its variants first"), plan.variants.join("\n"), "error");
  }
  const first = [];
  if (plan.open) first.push(`${__("{0} is the open workspace: it is closed first, and its running tasks are stopped.", plan.name)}`);
  const running = plan.running || [];
  if (running.length) first.push(`${__("Its {0} running service{1} stopped first: {2}.", running.length, running.length === 1 ? " is" : __("s are"), running.join(", "))}`);
  const lines = [];
  if (plan.wholeFolder) lines.push(`${__("• The folder {0}, with all in it", plan.root)}`);
  else if ((plan.files || []).length) lines.push(`${__("• Rıhtım's files in {0} ({1}); the project's own files are kept", plan.root, plan.files.map(baseName).join(", "))}`);
  if (plan.dir) first.push(__("The project's own folder, {0}, is kept: no file in it is deleted.", plan.dir));
  if (plan.project && !plan.sharedWith) {
    lines.push(`${__("• The compose project {0}: its containers, networks, volumes (their data) and the images built for it", plan.project)}`);
    lines.push(__("• Its backup jobs (backup files already made are kept)"));
  }
  if (plan.serverCopy) lines.push(__("• The copy of its files on the server {0} ({1}), with what the containers wrote there", plan.serverName, plan.serverCopy));
  if (plan.snapshots) lines.push(__("• Its {0} snapshots, with the data in them", plan.snapshots));
  if (plan.databaseBackups) lines.push(__("• Its {0} database backups", plan.databaseBackups));
  lines.push(__("• Its place in the workspaces list"));
  let msg = (first.length ? first.join("\n") + __("\n\nThen deleted:\n") : "") + lines.join("\n");
  if (plan.sharedWith) msg += `${__("\n\nIts containers and volumes are kept: {0} runs the same compose project.", plan.sharedWith)}`;
  msg += __("\n\nThis cannot be undone.");
  if (!(await askConfirm(`${__("Delete {0}?", plan.name)}`, msg))) return;
  const unlock = lockScreen(`${__("Deleting {0}", plan.name)}`, __("Starting…"));
  let res;
  try { res = await api().DeleteWorkspace(root); } catch (e) {
    unlock();
    toast(__("Could not delete it"), String(e), "error");
    // It was closed before what failed.
    if (plan.open) { try { enterWorkspace(await api().Workspace()); } catch (e2) { /* the banner says why */ } state.view = "workspaces"; }
    return render();
  }
  unlock();
  const n = (a) => (a || []).length;
  const gone = [];
  if (n(res.stopped)) gone.push(`${__("stopped {0} services", n(res.stopped))}`);
  gone.push(`${__("{0} containers", n(res.containers))}`, `${__("{0} volumes", n(res.volumes))}`, `${__("{0} images", n(res.images))}`);
  if (n(res.backupJobs)) gone.push(`${__("{0} backup jobs", n(res.backupJobs))}`);
  if (n(res.warnings)) toast(`${__("{0} is deleted, with warnings", plan.name)}`, res.warnings.join("\n"), "error");
  else toast(`${__("{0} is deleted", plan.name)}`, (res.closed ? __("Closed it, ") : "") + gone.join(", "));
  if (res.closed) {
    enterWorkspace(res.workspace);
    state.view = "workspaces";
  }
  return render();
}

// --- new workspace --------------------------------------------------------------------------------

function homeLine(home) {
  const h = state.home || { dir: home || "" };
  return `${__("New workspaces go to")} <span class="mono selectable">${esc(h.dir || home || "")}</span>
    <button class="link" data-home="choose">${__("change")}</button>${h.synced ? ` <span class="tag warnt" title="${__("OneDrive, Dropbox…: the sync can lock or offload files a container has mounted")}">${__("cloud-synced")}</span>` : ""}`;
}

async function loadHome() {
  try { state.home = await api().WorkspacesHome(); } catch (e) { /* older build */ }
  await loadServers();
}

function newImport() {
  state.imp = { source: null, opts: { source: "", files: [], off: [], target: "", name: "", overwrite: false, inPlace: false, keepVolumes: true }, mode: "copy", plan: null, error: "", planning: false, applying: false };
}

// openProject: the choice of a project's folder comes at once; the screen under it says what will be
// and will not be done to it.
function openProject() {
  state.wsMenuOpen = false;
  newImport();
  state.view = "import";
  render();
  return pickImportSource("link");
}

async function pickImportSource(kind) {
  let path;
  try { path = await api().ChooseImportSource(kind); } catch (e) { return toast(__("Could not open the dialog"), String(e), "error"); }
  if (!path) return;
  if ((kind === "folder" || kind === "link") && await isWorkspaceFolder(path)) return openWorkspace(path);
  // rihtim.yaml itself picked: its workspace.
  const own = path.match(/^(.*)[\\/](rihtim|devenv)\.yaml$/i);
  if (own) return openWorkspace(own[1]);
  await inspectImport(path, false, null, kind === "link");
  if (kind === "link") return;
  const name = $("#imp-name");
  if (name) { name.focus(); name.select(); }
}

// A folder opens as it is when rihtim.yaml is in it, or in a folder above it and this one is not a
// compose project of its own.
async function isWorkspaceFolder(dir) {
  let chk;
  try { chk = await api().CheckSwitch(dir); } catch (e) { return false; /* no rihtim.yaml here or above */ }
  const norm = (p) => (p || "").replace(/[\\/]+$/, "").toLowerCase();
  if (norm(chk.target) === norm(dir)) return true;
  try {
    const src = await api().InspectImport(dir);
    return !((src.detection && src.detection.candidates) || []).length;
  } catch (e) { return true; /* not a project */ }
}

// startMigrate imports the open (older) workspace again in place.
async function startMigrate() {
  const ws = state.workspace;
  if (!ws || !ws.root) return;
  newImport();
  state.view = "import";
  render();
  await inspectImport(ws.root, true);
}

// linkMode: the project is opened where it is, as the docker compose project a plain up runs there: under
// the same name, so that its containers are the workspace's.
function linkMode(imp) {
  const up = imp.source.up, o = imp.opts;
  imp.mode = "link";
  if (!up) return;
  o.name = up.name;
  o.files = [...(up.files || [])];
}

// adopt: a compose project that runs already ({project, files}): opened where it is, under its own
// name, so that its containers stay as they are. link: the same for a folder picked by hand.
async function inspectImport(path, migrate, adopt, link) {
  const imp = state.imp;
  imp.error = "";
  imp.plan = null;
  try {
    const source = await api().InspectImport(path);
    await loadHome();
    if (state.imp !== imp) return;
    imp.source = source;
  } catch (e) {
    imp.source = null;
    imp.error = String(e);
    return render();
  }
  const src = imp.source, o = imp.opts;
  // Opened where it is before: that workspace, not a second one.
  if ((link || adopt) && src.linked) return openWorkspace(src.linked);
  o.source = src.path;
  o.target = src.target;
  // The folder follows the name until another one is chosen.
  imp.autoTarget = true;
  o.name = "";
  o.values = {};
  if (!src.zip) {
    const d = src.detection;
    o.name = d.name;
    o.files = d.candidates.filter((c) => c.selected).map((c) => c.path);
    o.off = [];
    imp.mode = "copy";
    imp.migrate = !!(migrate && d.previous);
    if (imp.migrate) {
      // The older workspace's name and services off are kept (the plan gives them).
      imp.mode = "inplace";
      o.overwrite = true;
      o.name = d.previous.project || d.name;
      o.off = null;
    }
    if (link || adopt) linkMode(imp);
    if (adopt && !(src.up && src.up.running)) {
      o.name = adopt.project;
      if (adopt.files.length) o.files = adopt.files;
    }
  }
  render();
  if (imp.mode === "link") return followName(imp, true);
  if (!src.zip) replan();
}

// The folder a new workspace named name gets by default: a free one of the workspaces folder with
// the workspace's own name.
let folderAsked = 0;
async function suggestedFolder(name) {
  const n = ++folderAsked;
  let dir = "";
  try { dir = await api().WorkspaceFolder(name); } catch (e) { /* older build */ }
  return n === folderAsked ? dir : null;
}

// followName: the import's folder is named after the workspace while it is the suggested one.
async function followName(imp, plan) {
  if (!imp.autoTarget || !imp.source || imp.mode === "inplace") return plan ? replan() : undefined;
  const name = (imp.opts.name || "").trim();
  const dir = name ? await suggestedFolder(name) : imp.source.target;
  if (imp !== state.imp) return;
  if (!dir || !imp.autoTarget) return plan ? replan() : undefined;
  imp.opts.target = dir;
  const f = $("#imp-target");
  if (f) f.value = dir;
  replan();
}

let replanTimer = null;
function replan() {
  clearTimeout(replanTimer);
  const imp = state.imp;
  if (!imp || !imp.source || imp.source.zip || imp.applying) return;
  const revision = imp.revision = (imp.revision || 0) + 1;
  imp.planning = true;
  imp.error = "";
  paintImportPreview();
  replanTimer = setTimeout(async () => {
    if (imp !== state.imp) return;
    try {
      const plan = await api().PlanImport({ ...imp.opts, inPlace: imp.mode === "inplace", link: imp.mode === "link" });
      if (imp !== state.imp || imp.revision !== revision) return;
      imp.plan = plan;
      if (imp.opts.off === null) imp.opts.off = imp.plan.options.off || [];
      imp.error = "";
    } catch (e) {
      if (imp !== state.imp || imp.revision !== revision) return;
      imp.plan = null;
      imp.error = String(e);
    }
    imp.planning = false;
    paintImportPreview();
  }, 250);
}

// linkNote: what opening a project where it is does and does not do, before it is done.
function linkNote(src) {
  const run = src.up && src.up.running;
  const n = run ? run.services.length : 0;
  return `${src.linked ? `<div class="note warn">${__("This folder is open as a workspace already.")} <button class="link" data-imp-open="${esc(src.linked)}">${__("Open it")}</button></div>` : ""}
    <div class="note info imp-link"><b>${__("What happens to your project")}</b><ul>
      <li>${__("<b>Your files stay where they are.</b> Nothing is copied, and Rıhtım adds no file of its own to the folder.")}</li>
      <li>${__("<b>Edits are saved there.</b> When you change a compose file, .env or another file of the project in Rıhtım, the file in this folder changes.")}</li>
      <li>${n ? __("<b>What runs goes on.</b> Running now ({0}): {1}. Opening the project does not stop or restart them.", n, esc(run.services.join(", ")))
        : __("<b>No container of it runs now.</b> Opening the project starts nothing; Start all does.")}</li>
      <li>${n ? __("<b>Start all</b> starts only what does not run. <b>Restart</b> makes the containers again, with Rıhtım's gateway in front of them. The data in the volumes stays.")
        : __("<b>Start all</b> makes the containers again, with Rıhtım's gateway in front of them. The data in the volumes stays.")}</li>
    </ul></div>`;
}

function renderImport(main) {
  if (!state.imp) newImport();
  const imp = state.imp, src = imp.source, o = imp.opts;
  const ws = state.workspace;
  const base = ws && ws.root && !ws.error ? ws.baseProject || ws.project : "";
  let body;
  if (!src) {
    body = `<div class="choices">
        <button class="choice first" data-imp-pick="link"><b>${IC.anchor} ${__("Open a ready project")}</b><span>${__("A docker compose project you already have, started with docker compose up -d or not. Show its folder: Rıhtım works on the files there. Nothing is copied, nothing is added to the folder, and running containers go on.")}</span></button>
        <button class="choice" data-imp-pick="folder"><b>${IC.folder} ${__("A copy of a folder")}</b><span>${__("A project with docker-compose.yml (and ymls/, envs/, imports/…): every compose file in it is found. A folder with rihtim.yaml is a workspace already: it opens.")}</span></button>
        <button class="choice" data-imp-pick="file"><b>${IC.file} ${__("A compose file or a bundle")}</b><span>${__("One docker-compose.yml, or a .zip exported by Rıhtım on another machine.")}</span></button>
        ${base ? `<button class="choice" data-action="new-variant"><b>${IC.anchor} ${__("From {0}", esc(base))}</b><span>${__("The same services, files and gateway as the open workspace, with other profiles, other image versions and its own data.")}</span></button>` : ""}
      </div>${imp.error ? `<div class="note error">${esc(imp.error)}</div>` : ""}`;
  } else if (src.zip) {
    body = `<div class="field"><span>${__("Bundle")}</span><span class="mono selectable">${esc(src.path)}</span></div>
      <div class="field"><span>${__("Unpack into")}</span><div class="row"><input type="text" id="imp-target" value="${esc(o.target)}" style="flex:1"><button class="btn" data-imp-target>${__("Choose…")}</button></div></div>
      <div class="field"><span></span><span class="small dim">${homeLine(src.home)}</span></div>
      <div class="field"><span>${__("Project name")}</span><input type="text" id="imp-name" value="${esc(o.name)}" placeholder="${__("the bundle's own (give another to run it next to the original)")}"></div>
      ${runsOnHTML(imp)}
      ${bundleNeedsHTML(src, o.values || {})}
      ${imp.error ? `<div class="note error">${esc(imp.error)}</div>` : ""}
      <div class="row" style="margin-top:16px"><button class="btn primary" data-imp-apply ${imp.applying ? "disabled" : ""}>${imp.applying ? __("Unpacking…") : __("Unpack and open")}</button><button class="btn" data-imp-reset>${__("Back")}</button></div>`;
  } else {
    const d = src.detection;
    body = `<div class="field"><span>${__("Project")}</span><span class="mono selectable">${esc(d.projectDir)}</span></div>
      ${imp.migrate && imp.mode === "inplace" ? `<div class="note info">${__("An older workspace: its rihtim.yaml defines the services itself, translated from the compose files once.")}
        ${__("Imported again in place, rihtim.yaml only names the compose files, and docker compose reads the project as it is. Kept: the project name, the services off,")}
        ${__("the checkouts builds come from. What only the old rihtim.yaml said (env, volumes, routes it added) is not: it stays in <b>rihtim.yaml.bak</b>.")}</div>` : ""}
      ${d.workspace && !imp.migrate && imp.mode === "inplace" ? `<div class="note warn">${__("This folder is already a workspace (rihtim.yaml).")} <button class="link" data-imp-open="${esc(d.projectDir)}">${__("Open it")}</button>${__(", or import again to replace its rihtim.yaml:")}
        <label class="check" style="margin-left:8px"><input type="checkbox" id="imp-overwrite" ${o.overwrite ? "checked" : ""}> ${__("replace")}</label></div>` : ""}
      ${d.workspace && imp.mode === "copy" ? `<div class="note info">${__("This folder is already a workspace (rihtim.yaml):")} <button class="link" data-imp-open="${esc(d.projectDir)}">${__("open it")}</button>${__(", or copy the project into a new one below (its rihtim.yaml is not carried over).")}</div>` : ""}
      ${imp.mode === "link" ? linkNote(src) : ""}
      <h2>${__("Compose files <span class=\"hint\">What docker compose reads, as its -f: the project stays as it is, Rıhtım only adds its override on top.</span>")}</h2>
      <table class="grid"><tr><th>${__("File")}</th><th>${__("Services")}</th><th style="width:70px">-f</th></tr>
        ${d.candidates.map((c) => {
          const through = c.included && !c.main && d.candidates.some((m) => m.main && o.files.includes(m.path));
          return `<tr class="${through ? "off" : ""}"><td class="mono">${esc(c.path)} ${c.main ? `<span class="tag">${__("main")}</span>` : ""}${through ? `<span class="tag" title="${__("The main file includes it, or a service of it extends one of its")}">${__("read through the main file")}</span>` : ""}</td>
          <td class="dim">${esc((c.services || []).join(", "))}</td>
          <td>${through ? "" : `<input type="checkbox" data-imp-file="${esc(c.path)}" ${o.files.includes(c.path) ? "checked" : ""}>`}</td></tr>`;
        }).join("")}
        ${o.files.filter((f) => !d.candidates.some((c) => c.path === f)).map((f) => `<tr><td class="mono">${esc(f)}</td><td></td><td><input type="checkbox" data-imp-file="${esc(f)}" checked></td></tr>`).join("")}
      </table>
      <h2>${__("Workspace")}</h2>
      <div class="field"><span>${__("Project name")}</span><input type="text" id="imp-name" value="${esc(o.name)}" spellcheck="false" placeholder="${esc(d.name)}"></div>
      ${imp.mode === "link" ? `<div class="field"><span></span><span class="small dim">${__("The name docker compose runs the project under. Keep it, so that its containers and data are recognised; with another name a second copy of the containers is started.")}</span></div>`
        : `<div class="field"><span></span><span class="small dim">${__("The compose project: its containers are named after it ({0}-postgres-1…). Give another to run the same project twice.", esc(o.name || d.name))}</span></div>`}
      ${runsOnHTML(imp)}
      <div class="field" style="align-items:start"><span>${__("Files")}</span><div>
        <label class="radio"><input type="radio" name="imp-mode" value="link" ${imp.mode === "link" ? "checked" : ""}> <span>${__("<b>From its own folder</b>: nothing is copied or added there; every edit in Rıhtım changes the project's own files")}</span></label>
        ${imp.mode === "link" ? `<div class="small dim" style="margin:4px 0 2px 22px">${__("Rıhtım's own files (rihtim.yaml, .rihtim) go to:")}</div>
          <div class="row" style="margin:0 0 8px 22px"><input type="text" id="imp-target" value="${esc(o.target)}" style="flex:1" spellcheck="false"><button class="btn" data-imp-target>${__("Choose…")}</button></div>` : ""}
        <label class="radio"><input type="radio" name="imp-mode" value="copy" ${imp.mode === "copy" ? "checked" : ""}> <span>${__("<b>A new workspace</b>: the project is copied into it, the original is not touched")}</span></label>
        ${imp.mode === "copy" ? `<div class="row" style="margin-left:22px"><input type="text" id="imp-target" value="${esc(o.target)}" style="flex:1" spellcheck="false"><button class="btn" data-imp-target>${__("Choose…")}</button></div>
          <div class="small dim" style="margin:4px 0 8px 22px">${homeLine(src.home)}</div>` : ""}
        <label class="radio"><input type="radio" name="imp-mode" value="inplace" ${imp.mode === "inplace" ? "checked" : ""}> <span>${__("<b>This folder itself</b>: rihtim.yaml next to the compose file; every edit in Rıhtım changes the project's own files")}</span></label>
      </div></div>
      <div id="imp-preview"></div>
      <div class="row" style="margin-top:16px">
        <button class="btn primary" data-imp-apply ${imp.applying ? "disabled" : ""}>${imp.applying ? __("Creating…") : imp.mode === "link" ? __("Open the project") : __("Create the workspace")}</button>
        <button class="btn" data-imp-reset>${__("Back")}</button>
      </div>`;
  }
  // Painted again (a file ticked, Create pressed, its error): the page stays where it was scrolled.
  const prev = main.querySelector("#imp-scroll");
  const top = prev && imp.scrolledFor === src ? prev.scrollTop : 0;
  imp.scrolledFor = src;
  main.innerHTML = `<div class="head plain"><div class="title-row"><h1>${imp.mode === "link" && src ? __("Open a ready project") : __("New workspace")}</h1>
      <span class="full-name">${src ? __("A docker compose project becomes a Rıhtım workspace") : __("What is it made from?")}</span></div></div>
    <div class="scroll" id="imp-scroll">${body}</div>`;
  paintImportPreview();
  $("#imp-scroll").scrollTop = top;
}

function paintImportPreview() {
  const el = $("#imp-preview");
  const imp = state.imp;
  const create = $("[data-imp-apply]");
  if (create && imp) create.disabled = imp.applying || imp.planning || (!imp.source.zip && !imp.plan);
  if (!el || !imp) return;
  const p = imp.plan;
  el.setAttribute("aria-busy", String(imp.planning));
  if (imp.error) {
    el.innerHTML = `<h2>${__("Preview")}</h2><div class="note error">${esc(imp.error)}</div>
      <div class="small dim">${__("Pick the compose files the project runs with (docker compose -f …) above: docker compose has to read them as they are.")}</div>`;
    return;
  }
  if (!p) { el.innerHTML = `<h2>${__("Preview")}</h2><div class="note">${imp.planning ? __("Reading the project…") : ""}</div>`; return; }
  el.innerHTML = `<h2>${__("Preview")} ${imp.planning ? `<span class="hint">${__("updating…")}</span>` : ""}</h2>
    <div class="note info"><b>${__("Gateway:")}</b> ${esc(p.gateway)}<br><b>${__("Workspace:")}</b> <span class="selectable">${esc(p.target)}</span>
      ${p.link ? `<br><b>${__("Project files:")}</b> <span class="selectable">${esc(p.projectDir)}</span> <span class="dim">${__("· used from there, not copied")}</span>`
        : p.inPlace ? `<br><span class="dim">${__("In place: rihtim.yaml is written into the project, and every edit in Rıhtım changes the project's own files.")}</span>`
        : `<br>${__("<b>Copied:</b> {0} files, {1}: {2}", p.copyFiles, KB(p.copySize), esc((p.copies || []).join(", ")))}${(p.skipped || []).length ? `<span class="dim"> ${__("· left out: {0}", esc(p.skipped.join(", ")))}</span>` : ""}
           <br><span class="dim">${__("The original project is not touched: edits go to the copy. Build folders and repositories are read where they are.")}</span>`}</div>
    <table class="grid imp-svcs"><tr><th style="width:44px" title="${__("In the stack: Start all starts it. Off: turned on later in the app")}">${__("On")}</th><th>${__("Service")}</th><th>${__("Group")}</th><th>${__("From")}</th><th>${__("Gateway")}</th><th>${__("Env files")}</th><th>${__("Notes")}</th></tr>
      ${(p.services || []).map((s) => `<tr class="${s.enabled ? "" : "off"}">
        <td class="pick"><input type="checkbox" data-imp-svc="${esc(s.name)}" ${(imp.opts.off || []).includes(s.name) ? "" : "checked"}></td>
        <td class="pick"><b>${esc(s.name)}</b> ${(s.profiles || []).map((x) => `<span class="tag" title="${__("A profile: in the stack while it is on")}">${esc(x)}</span>`).join("")}<div class="small dim mono">${esc(s.file || "")}</div></td>
        <td class="dim">${esc(s.group)}</td>
        <td class="mono">${esc(s.build ? "build: " + s.build : s.image)}</td>
        <td>${s.route ? `<span class="tag route">${esc(s.route)} → :${s.port}</span>${s.localPort ? `<div class="small dim">${__("IDE port {0}", s.localPort)}</div>` : ""}` : ""}</td>
        <td class="mono dim">${esc((s.envFiles || []).join("\n"))}</td>
        <td class="dim small">${esc((s.notes || []).join("; "))}</td></tr>`).join("")}
    </table>
    ${(p.warnings || []).length ? `<div class="note warn" style="margin-top:12px">${p.warnings.map(esc).join("<br>")}</div>` : ""}
    ${(p.volumes || []).length ? `<div class="note info" style="margin-top:12px">
      ${__("Existing Docker volumes will be kept: <span class=\"mono\">{0}</span>.", esc(p.volumes.join(", ")))}</div>` : ""}
    <details class="yaml"><summary>${__("rihtim.yaml to be written (the compose files are not changed)")}</summary><pre class="block code-block">${highlight(p.yaml || "", "yaml")}</pre></details>`;
}

async function applyImport() {
  const imp = state.imp;
  if (!imp || !imp.source || imp.applying || imp.planning || (!imp.source.zip && !imp.plan)) return;
  if (!await canLeave(true) || imp !== state.imp || imp.planning || imp.applying) return;
  const o = { ...imp.opts };
  o.inPlace = !!(imp.source && !imp.source.zip && imp.mode === "inplace");
  o.link = !!(imp.source && !imp.source.zip && imp.mode === "link");
  imp.applying = true;
  imp.error = "";
  const btn = $("[data-imp-apply]");
  if (btn) {
    // Only the button changes: painting the page again would lose where it was scrolled.
    btn.disabled = true;
    btn.textContent = imp.source && imp.source.zip ? __("Unpacking…") : __("Creating…");
  }
  // The window is covered until it is made: each step, the copy's progress, the log, what failed.
  const prog = openImportProgress({
    name: o.name || (imp.plan && imp.plan.name) || "",
    target: o.inPlace ? (imp.plan && imp.plan.target) || o.source : o.target,
    mode: imp.source.zip ? "zip" : o.link ? "link" : o.inPlace ? "inplace" : "copy",
  });
  try {
    const ws = await api().ApplyImport(o);
    if (ws.error) throw new Error(ws.error);
    prog.finish();
    enterWorkspace(ws);
    const run = o.link && imp.plan && imp.plan.running || [];
    toast(__("Workspace ready"), run.length ? __("{0}: its {1} running services are taken over as they are.", state.workspace.project, run.length)
      : `${state.workspace.project}${__(": Start all to run it.")}`);

    await refreshWorkspace();
    api().Workspaces().then((list) => { state.workspaces = list || []; renderWorkspaceSwitcher(); }).catch(() => {});
    render();
  } catch (e) {
    prog.fail(e);
    imp.applying = false;
    imp.error = String(e);
    if (imp === state.imp) render();
    await prog.closed;
    // The error is shown above the files; it is brought into view, not the top of the page.
    const note = $("#imp-scroll .note.error");
    if (note) note.scrollIntoView({ block: "nearest" });
  }
}

// Switching workspaces: when the one open now still runs, or running containers hold ports the next
// one publishes, the user is told and chooses: stop them and switch, switch and leave them, or stay.
async function openWorkspace(root) {
  let chk = null;
  try { chk = await api().CheckSwitch(root); } catch (e) { return toast(__("Not a workspace"), String(e), "error"); }
  if (chk.same) { state.view = "welcome"; return render(); }
  let choice = { stopCurrent: false, stop: [] };
  if (chk.currentRunning > 0 || (chk.clashes || []).length) {
    choice = await askSwitch(chk);
    if (!choice) return;
  }
  try {
    if (!await canLeave(true)) return;
    enterWorkspace(await api().SwitchWorkspace(chk.target, choice.stopCurrent, choice.stop));
  } catch (e) {
    return toast(__("Could not open it"), String(e), "error");
  }
  if (choice.stopCurrent || choice.stop.length) toast(`${__("Stopping {0}", choice.stopCurrent ? chk.currentProject : __("the containers"))}`, __("Their containers are kept: they start again as they were"), "");

  await refreshWorkspace();
  render();
}

// Docker's own view (engine.js): every container of the engine, with no workspace open. The one left
// keeps running, so nothing is asked but what unsaved edits ask.
async function openDockerView() {
  state.wsMenuOpen = false;
  if (!enOn()) {
    try {
      if (!await canLeave(true)) return renderWorkspaceSwitcher();
      enterWorkspace(await api().CloseWorkspace());
    } catch (e) {
      renderWorkspaceSwitcher();
      return toast(__("Could not open it"), String(e), "error");
    }
    await refreshWorkspace();
    enFirst();
  }
  state.view = "docker";
  dk.tab = "containers";
  render();
}

// The switch's question. Resolves to {stopCurrent, stop: [container ids]}, or null to stay.
// Who holds a port: a container (with its project), or a program on this computer.
function heldBy(c) {
  if (c.server) return __("a program on the server {0}", esc(c.server));
  if (!c.containerId) return `${__("a program on this computer")}${c.reason ? ` <span class="dim small">· ${esc(c.reason)}</span>` : ""}`;
  return `<span class="mono">${esc(c.container)}</span>${c.project ? ` <span class="chip">${esc(c.project)}</span>` : ""}`;
}

// The gateway does not wait for its port: what the dialogs say of the one it takes instead.
function gatewayMoves(clashes) {
  const c = clashes.find((x) => x.instead);
  return c ? `<p>${__("The gateway starts all the same: on port {0} while {1} is held.", c.instead, c.port)}</p>` : "";
}

function askSwitch(chk) {
  return new Promise((resolve) => {
    const el = document.createElement("div");
    el.id = "sw-modal";
    el.className = "modal-back";
    const clashes = chk.clashes || [];
    // Containers of other projects holding the ports; the current one's go with it when it stops.
    const others = [...new Map(clashes.filter((c) => c.containerId && c.project !== chk.currentProject).map((c) => [c.containerId, c])).values()];
    const running = chk.currentRunning > 0;
    const target = esc(chk.targetProject || chk.target);
    const current = esc(chk.currentProject);
    el.innerHTML = `<div class="modal sw-modal">
      <h2>${__("Switch to {0}?", target)}</h2>
      ${running ? `<div class="sw-block">
        <div class="sw-title"><span class="dot docker"></span><b>${current}</b> ${__("is running <span class=\"dim\">· {0} of {1} containers up</span>", chk.currentRunning, chk.currentTotal)}</div>
        <p>${__("Switching does not stop it: it keeps running in Docker, with its ports, memory and CPU, while Rıhtım shows {0}. Stop it if you will not use it now; its containers are kept and start again as they were.", target)}</p>
      </div>` : ""}
      ${clashes.length ? `<div class="sw-block warn">
        <div class="sw-title"><span class="hi-icon">!</span><b>${__("Port clash")}</b> <span class="dim">${__("· {0} port", clashes.length)}${clashes.length > 1 ? "s" : ""}</span></div>
        <p>${__("{0} publishes ports that are held{1}. Its services that need them, and those that depend on them, will not start until they are free.", target, clashes.some((c) => c.server) ? __(" (a program on the server: stop it there, or give the service another port)") : clashes.some((c) => !c.containerId) ? __(" (a program on this computer: stop it, or give the service another port)") : "")}</p>
        ${gatewayMoves(clashes)}
        <table class="grid sw-ports"><tr><th>${__("Port")}</th><th>${__("{0} needs it for", target)}</th><th>${__("Held by")}</th></tr>
          ${clashes.map((c) => `<tr><td class="mono">${c.port}</td><td>${esc(c.service)}</td><td>${heldBy(c)}</td></tr>`).join("")}
        </table>
        ${others.length ? `<label class="check"><input type="checkbox" id="sw-others" checked> ${__("Also stop the {0} of other projects holding them", others.length === 1 ? `${__("container")}` : `${__("{0} containers", others.length)}`)}</label>` : ""}
      </div>` : ""}
      ${chk.error ? `<p class="dim small">${__("Could not read everything: {0}", esc(chk.error))}</p>` : ""}
      <div class="row sw-actions"><button class="btn" data-sw="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
        <button class="btn" data-sw="leave">${running ? __("Switch, leave it running") : __("Switch, leave them running")}</button>
        <button class="btn primary" data-sw="stop">${running ? `${__("Stop {0} and switch", current)}` : __("Stop them and switch")}</button></div>
    </div>`;
    document.body.appendChild(el);
    const done = (v) => { el.remove(); document.removeEventListener("keydown", onKey, true); resolve(v); };
    const onKey = (ev) => { if (ev.key === "Escape") { ev.stopPropagation(); done(null); } };
    document.addEventListener("keydown", onKey, true);
    el.addEventListener("click", (ev) => {
      if (ev.target === el) return done(null);
      const b = ev.target.closest("[data-sw]");
      if (!b) return;
      if (b.dataset.sw === "cancel") return done(null);
      if (b.dataset.sw === "leave") return done({ stopCurrent: false, stop: [] });
      const alsoOthers = !others.length || ($("#sw-others") && $("#sw-others").checked);
      done({ stopCurrent: running, stop: alsoOthers ? others.map((c) => c.containerId) : [] });
    });
    el.querySelector('[data-sw="stop"]').focus();
  });
}

// --- events from Go ------------------------------------------------------------------------------------

async function loadProfiles() {
  if (!state.services.some((s) => (s.profiles || []).length)) { state.profiles = []; return; }
  const epoch = workspaceEpoch;
  let profiles;
  try { profiles = await api().Profiles(); } catch (e) { profiles = []; }
  if (epoch === workspaceEpoch) state.profiles = profiles || [];
}

async function onStatus(services, root) {
  if (root && root !== state.workspace?.root) return;
  // The state was read: Docker answers.
  if ($("#banner").dataset.kind === "docker") setBanner("");
  if (typeof petStatus === "function") petStatus(state.statusLoaded ? state.services : null, services || []);
  const before = JSON.stringify(state.services), profilesBefore = JSON.stringify(state.profiles);
  state.services = services || [];
  state.statusLoaded = true;
  liveStatus();
  // Profiles are asked each time: turning one on or off may change no service's status (a service in
  // two profiles stays), and the chips must follow all the same.
  await loadProfiles();
  if (root && root !== state.workspace?.root) return;
  if (leaveWelcome()) return render();
  if (JSON.stringify(state.services) === before && JSON.stringify(state.profiles) === profilesBefore) return;
  if (state.view === "service" && profileHidden(svc(state.selected)) && !serviceDirty()) {
    resetService();
    state.selected = firstVisible();
    return render();
  }
  renderSidebar();
  if (state.view === "service") refreshService();
}

function onTaskStart(t) {
  state.tasks.unshift(t);
  state.taskOutput[t.id] = "";
  if (state.view !== "activity") state.unseenTasks++;
  if (state.view === "extensions") paintExtensions();
  if (typeof snapTaskStart === "function") snapTaskStart(t);
  rerenderForTasks();
}

// Bound layout work as well as memory. The backend keeps a longer copy for export.
const LIVE_OUTPUT = 32 * 1024;
function taskTail(id) {
  const value = state.taskOutput[id] || "";
  return value.length > LIVE_OUTPUT ? __("… Earlier output omitted. Save output in Activity for more.\n") + value.slice(-LIVE_OUTPUT) : value;
}

function onTaskOutput({ id, text }) {
  state.taskOutput[id] = ((state.taskOutput[id] || "") + text).slice(-LIVE_OUTPUT - 1);
  liveOutput(id, text);
  if (state.hidden) return;
  if (state.view === "service" && state.tab === "build" && lastTaskOf(state.selected)?.id === id) renderBuildOutput();
  if (typeof jobbarOutput === "function") jobbarOutput();
}

function onTaskDone(t) {
  const i = state.tasks.findIndex((x) => x.id === t.id);
  if (i >= 0) state.tasks[i] = t;
  liveDone(t);
  // Match the backend history limit, keeping running tasks regardless of age.
  let completed = 0;
  state.tasks = state.tasks.filter(job => {
    if (job.running || ++completed <= 50) return true;
    delete state.taskOutput[job.id];
    liveForget(job.id);
    if (state.selectedTask === job.id) state.selectedTask = null;
    return false;
  });
  if (t.error && t.error !== "cancelled") toast(__("{0} failed", t.label || t.title), liveWhy(t), "error");
  if (!Object.keys(state.env.edits).length && (t.service === state.env.service || t.service === "*")) state.env.service = null;
  logsTaskDone(t);
  if (typeof snapTaskDone === "function") snapTaskDone(t);
  if (typeof springTaskDone === "function") springTaskDone(t);
  if (typeof requestsTaskDone === "function") requestsTaskDone(t);
  if (typeof pmTaskDone === "function") pmTaskDone(t);
  rerenderForTasks();
  // A start can move the gateway to another port: its links follow.
  if (t.service) refreshWorkspace().then(rerenderForTasks).catch(() => {});
}

function rerenderForTasks() {
  renderSidebar();
  if (typeof paintJobbar === "function") paintJobbar();
  if (state.view === "activity") renderActivity($("#main"));
  else if (state.view === "service") {
    refreshService();
    if (state.tab === "build") renderTab();
    if (state.tab === "env" && !state.env.service) renderTab();
  }
}

// --- user input ----------------------------------------------------------------------------------------

function paintCfgExport() {
  const m = $("#cfg-export-menu");
  if (m) m.classList.toggle("hidden", !state.cfgExportOpen);
  const b = $("[data-cfg-export]");
  if (b) b.setAttribute("aria-expanded", String(!!state.cfgExportOpen));
}

document.addEventListener("mousedown", (ev) => {
  if (!ev.target.closest(".combo, [data-branches]")) closeBranches();
  if (state.wsMenuOpen && !ev.target.closest("#ws-switcher")) { state.wsMenuOpen = false; renderWorkspaceSwitcher(); }
  if (state.svcMenuOpen && !ev.target.closest(".split-btn")) { state.svcMenuOpen = false; if (state.view === "service") refreshService(); }
  if (state.cfgExportOpen && !ev.target.closest(".pop-wrap")) { state.cfgExportOpen = false; paintCfgExport(); }
});

document.addEventListener("click", async (ev) => {
  if (ev.target.id === "ref-input" && state.branches[state.selected]) return openBranches();
  const add = ev.target.closest("[data-new-in]");
  if (add) { ev.stopPropagation(); return newFileDialog(add.dataset.newIn); }
  if (ev.target.id === "modal") { state.newFile = null; return paintModal(); }
  const el = ev.target.closest("button, [data-open]");
  if (!el) return;
  const d = { ...el.dataset };
  const name = state.selected;

  if ("wsMenu" in d) return toggleWsMenu();
  if ("wsCloseMenu" in d) { state.wsMenuOpen = false; return renderWorkspaceSwitcher(); }
  if ("svcMenu" in d) { state.svcMenuOpen = !state.svcMenuOpen; return refreshService(); }
  if ("cfgExport" in d) { state.cfgExportOpen = !state.cfgExportOpen; return paintCfgExport(); }
  if ("everywhere" in d) {
    if (typeof enOn === "function" && enOn()) return enJump();
    if (typeof gtAllOpen === "function" && typeof gtUsable === "function" && gtUsable()) return gtAllOpen();
    return $("#service-search")?.focus();
  }
  if ("jumpServices" in d) {
    if (typeof enOn === "function" && enOn()) return enJump();
    if (typeof gtServices === "function" && typeof gtUsable === "function" && gtUsable()) return gtServices();
    const box = $("#service-search");
    if (box) { box.focus(); box.select(); }
    return;
  }
  if (d.logToggle) {
    const l = logOf(d.box) || state.logs;
    const what = d.logToggle;
    l[what] = !l[what];
    syncLogToggleBtn(`${l.box}-${what}`, l[what]);
    if (what === "follow") { if (l.follow) leavePart(l); paintJump(l); if (l.follow) paintLog(l); }
    else if (what === "regex") { if (l.filter) newSearch(l); paintFilter(l); paintLog(l); }
    else if (what === "wrap") { $("#" + l.box)?.classList.toggle("wrap", l.wrap); paintRows(l); }
    else if (what === "time") { paintLog(l); }
    return;
  }

  if (d.open) return api().OpenURL(d.open);
  if (d.select) {
    state.wsMenuOpen = false;
    state.svcMenuOpen = false;
    if (state.selected !== d.select) {
      if (!await canLeave(false)) return;
      resetService();
      state.selected = d.select;
    }
    state.view = "service";
    return render();
  }
  if (d.view) {
    state.wsMenuOpen = false;
    state.svcMenuOpen = false;
    state.cfgExportOpen = false;
    state.view = d.view;
    if (d.view === "config" && state.config && !anyConfigDirty()) keptConfigAgain();
    return render();
  }
  if (d.tab) {
    if (d.tab === "files" && state.files.service === state.selected && state.files.draft === state.files.content) state.files.data = null;
    state.tab = d.tab;
    return render();
  }
  if (d.jobbarOpen) {
    state.view = "activity";
    state.activityTab = "tasks";
    state.selectedTask = d.jobbarOpen;
    return render();
  }
  if (d.saveOutput) {
    const output = await api().TaskOutput(d.saveOutput);
    return call("SaveText", "task.log", output);
  }
  if (d.task) { state.selectedTask = d.task; return renderActivity($("#main")); }
  if (d.actTab) { state.activityTab = d.actTab; return renderActivity($("#main")); }
  if (d.auditCat !== undefined) { state.auditFilter.action = d.auditCat; return renderActivity($("#main")); }
  if (d.auditClear !== undefined) {
    if (await askConfirm(__("Clear audit log?"), __("Remove all recorded action history from disk?"))) {
      await api().ClearAuditLog();
      state.audit = [];
      toast(__("Audit log cleared"));
      return renderActivity($("#main"));
    }
    return;
  }
  if (d.cancel) return api().CancelTask(d.cancel);
  if (d.configTab) {
    state.configTab = d.configTab;
    return render();
  }
  if (d.config) return configAction(d.config);
  if (d.file) {
    if (!await canLeaveFile()) return;
    await loadFile(d.file);
    const top = $("#file-tree") ? $("#file-tree").scrollTop : 0;
    paintFiles();
    if ($("#file-tree")) $("#file-tree").scrollTop = top;
    return;
  }
  if (d.fileOp) return fileOp(d.fileOp);
  if (d.dir !== undefined && el.classList.contains("tn")) {
    const f = state.files, depth = Number(el.style.getPropertyValue("--d")) || 1;
    const node = { path: d.dir };
    f.open[d.dir] = !treeOpen(f, node, depth);
    return paintTree();
  }
  if ("filesReload" in d) { state.files.data = null; return renderTab(); }
  if ("filesCollapse" in d) {
    const f = state.files;
    f.small = false;
    f.open = {};
    for (const x of allFiles(f.data)) {
      const parts = x.rel.split("/");
      for (let i = 1; i < parts.length; i++) f.open[parts.slice(0, i).join("/")] = false;
    }
    return paintTree();
  }
  if (d.nf === "cancel") { state.newFile = null; return paintModal(); }
  if (d.nf === "create") return nfCreate();
  if (d.replace) {
    try {
      if (await api().ReplaceFile(d.replace)) {
        toast(__("Replaced"), d.replace);
        state.files.data = null;
        state.files.path = d.replace;
        return renderTab();
      }
    } catch (e) { toast(__("Could not replace it"), String(e), "error"); }
    return;
  }
  if (d.yaml) return yamlAction(d.yaml);
  if (d.yamlView) { state.yaml.view = d.yamlView; return paintYaml(); }
  if (d.traefik) return traefikAction(d.traefik);
  if (d.traceUrl) {
    state.trace = { url: d.traceUrl, data: null, loading: false };
    const gw = gatewayName();
    if (!(state.view === "service" && state.selected === gw && state.tab === "traefik")) {
      if (gw !== state.selected) {
        if (!await canLeave(false)) return;
        resetService();
      }
      state.view = "service"; state.selected = gw; state.tab = "traefik";
      render();
    }
    return traceURL();
  }
  if ("dockerView" in d) return openDockerView();
  if (d.wsOpen) { state.wsMenuOpen = false; return openWorkspace(d.wsOpen); }
  if (d.groupToggle !== undefined) return toggleGroup(d.groupToggle);
  if (d.groupBy) return setGroupBy(d.groupBy);
  if (d.legendToggle !== undefined) return toggleLegend();
  if (d.profile) {
    const p = state.profiles.find((x) => x.name === d.profile);
    const on = !(p && p.on);
    if (p) {
      p.on = on;
      const otherOn = state.profiles.filter((x) => x.on && x.name !== d.profile);
      if (on) {
        toast(`${__("Profile \"{0}\" enabled", d.profile)}`, `${__("Added to stack: {0} — click Start all or Start to run.", p.services.join(", ") || __("none"))}`);
      } else {
        const removed = [], kept = [];
        for (const name of p.services || []) {
          if (otherOn.some((o) => (o.services || []).includes(name))) kept.push(name);
          else removed.push(name);
        }
        const parts = [];
        if (removed.length) parts.push(`${__("Stopping & removing: {0}", removed.join(", "))}`);
        if (kept.length) parts.push(`${__("Kept on by active profile ({0}): {1}", otherOn.map((o) => o.name).join(", "), kept.join(", "))}`);
        toast(`${__("Profile \"{0}\" turned off", d.profile)}`, parts.join(" · ") || __("No services affected"));
      }
      renderSidebar();
    }
    return task("SetProfile", d.profile, on);
  }
  if (d.home) {
    try { state.home = await api().ChooseWorkspacesHome(d.home === "reset"); } catch (e) { return toast(__("Could not change it"), String(e), "error"); }
    const imp = state.imp;
    if (imp && imp.source && imp.source.home !== state.home.dir) {
      // A target still under the old folder follows to the new one.
      if (imp.opts.target && imp.source.home && imp.opts.target.toLowerCase().startsWith(imp.source.home.toLowerCase())) {
        imp.source = await api().InspectImport(imp.source.path);
        imp.opts.target = imp.source.target;
        imp.autoTarget = true;
        if (imp.opts.name) await followName(imp);
        replan();
      }
    }
    return render();
  }
  if (d.wsRemove) {
    if (await askConfirm(__("Remove it from the list?"), d.wsRemove + __("\n\nThe folder and its containers are left as they are."))) {
      await call("RemoveWorkspace", d.wsRemove);
      return render();
    }
    return;
  }
  if (d.wsDelete) return deleteWorkspace(d.wsDelete);
  if (d.reveal) return api().RevealPath(d.reveal);
  if (d.impPick) return pickImportSource(d.impPick);
  if (d.impOpen) { state.imp = null; return openWorkspace(d.impOpen); }
  if ("impReset" in d) { newImport(); return render(); }
  if ("impApply" in d) return applyImport();
  if ("impServer" in d) return addServerForWorkspace(state.imp);
  if ("impTarget" in d) {
    const dir = await api().ChooseFolder(state.imp.source && state.imp.source.zip ? __("Where to unpack the bundle") : __("The workspace folder"));
    if (dir) {
      state.imp.opts.target = dir;
      state.imp.autoTarget = false;
      render();
      replan();
    }
    return;
  }

  switch (d.action) {
    case "up": return startAll();
    case "new-variant": return openVariantModal();
    case "down": return stackTask("Down");
    case "update-all": return stackTask("UpdateAll");
    case "open-project": return openProject();
    case "new-workspace": state.wsMenuOpen = false; newImport(); state.view = "import"; return render();
    case "migrate": return startMigrate();
    case "export-zip": {
      state.cfgExportOpen = false;
      paintCfgExport();
      return exportZip();
    }
    case "export-compose": {
      state.cfgExportOpen = false;
      paintCfgExport();
      try {
        const out = await api().ExportCompose();
        if (out.dir) toast(__("Compose project written"), `${out.dir} — ${out.command}`);
      } catch (e) { toast(__("Export failed"), String(e), "error"); }
      return;
    }
    case "export-images":
    case "import-images":
      state.cfgExportOpen = false;
      paintCfgExport();
      return d.action === "export-images" ? stackTask("ExportWorkspaceImages", d.compression) : stackTask("ImportWorkspaceImages");
    case "restart-stack": return openRestartModal({ stack: true });
    case "watch": { const on = watchTask(); return on ? api().CancelTask(on.id) : stackTask("Watch"); }
    case "reset":
      if (await askConfirm(__("Delete the stack's data?"), __("The stack stops and its database and other volumes are deleted. The next start installs them afresh (after a schema change, say)."))) return task(__("Reset"));
      return;
  }

  const s = svc(name);
  if (d.op && state.svcMenuOpen) { state.svcMenuOpen = false; refreshService(); }
  switch (d.op) {
    case "start": return task("Start", name);
    case "stop": return task("Stop", name);
    case "restart": return task("Restart", name);
    case "recreate": return task("Recreate", name);
    case "recreate-dialog": return openRestartModal({ name, label: s.label, recreate: true });
    case "replace-realm":
      if (await askConfirm(`${__("Replace the realms of {0}?", s.label)}`,
        `${__("{0} stops, and each realm file of its import folder is imported again: a realm that exists is deleted and created afresh from its file. Whatever is not in the file (users added by hand, sessions, changes made in the admin console) is gone. The database and its other realms are kept.\n\nThen {1} starts in a new container.", s.label, s.label)}`,
        { ok: __("Replace realms") })) return task("ReplaceRealm", name);
      return;
    case "update": state.tab = s && s.built ? "build" : state.tab; render(); return task("Update", name, "");
    case "restart-dialog": return openRestartModal({ name, label: s.label });
    case "pin": return task("Pin", name, !s.pinned);
    case "enable": return task("Enable", name, true);
    case "disable":
      if (await askConfirm(`${__("Turn {0} off?", s.label)}`, __("Its container is removed; turn it on again any time."), { ok: __("Turn off"), danger: true })) return task("Enable", name, false);
      return;
  }

  if (d.log) {
    const l = logOf(d.box) || state.logs;
    if (d.log === "clear") { newSearch(l); Object.assign(l, { lines: [], view: [], older: "cleared", held: [], heldOut: 0, unseen: 0 }); paintPause(l); return paintLog(l); }
    if (d.log === "pause") return setPaused(l, !l.paused);
    if (d.log === "jump") return jumpToEnd(l);
    if (d.log === "older") return olderLines(l);
    if (d.log === "start") return goToStart(l);
    if (d.log === "search" || d.log === "deep") return searchLog(l, d.log === "deep");
    if (d.log === "endsearch") return endDeepSearch(l);
    if (d.log === "goto") {
      const row = el.closest(".line"), rows = row.parentElement;
      return goToLine(l, rows.lines[[...rows.children].indexOf(row)]);
    }
    if (d.log === "back") return backToSearch(l);
    if (d.log === "copy") {
      await call("CopyText", logText(l, l.view));
      return toast(__("Copied"), `${__("{0} visible log lines", l.view.filter((x) => !x.note).length.toLocaleString())}`);
    }
    if (d.log === "save") return call("SaveText", `${l.saveAs || name}.log`, logText(l, l.lines));
  }

  if (d.copy) {
    return copyEnv(state.env.host, d.copy).catch((e) => toast(__("Could not copy"), String(e), "error"));
  }
  if ("saveEnv" in d) return call("SaveText", `${name}.env`, state.env.host.dotenv + "\n");
  if ("envReset" in d) {
    state.env.service = null;
    return task("SetEnv", name, { [d.envReset]: null });
  }
  if ("envAdd" in d) {
    const k = $("#env-new-key").value.trim();
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(k)) return toast(__("Not a variable name"), k || "(empty)", "error");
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
    return toast(__("Saved"), `${__("{0} builds from {1} on the next update.", s.label, $("#ref-input").value.trim() || __("rihtim.yaml's ref"))}`);
  }
  if ("refReset" in d) {
    // Whatever is in the box goes; it follows the ref from here on (refreshBuild).
    $("#ref-input").value = $("#build-cards").dataset.ref;
    await call("SetRef", name, "");
    return toast(__("Back to rihtim.yaml's ref"), __("It applies on the next update."));
  }
});

document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (t.id === "trace-url") { state.trace.url = t.value; return; }
  if (t.id === "audit-search") { state.auditFilter.search = t.value; return loadAudit(); }
  const l = logOf(t.id);
  if (l && t.id === `${l.box}-filter`) {
    l.filter = t.value;
    newSearch(l);
    paintFilter(l);
    return paintLog(l);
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
  if (nfInput(t)) return;
  if (t.id === "file-text") {
    state.files.draft = t.value;
    const dirty = state.files.draft !== state.files.content;
    document.querySelectorAll("[data-file-op]").forEach((b) => (b.disabled = !dirty || !!state.files.saving));
    return;
  }
  if (t.id === "yaml-text") {
    const sec = yamlSection(state.yaml);
    if (!sec) return;
    state.yaml.drafts[sec.id] = t.value;
    const dirty = yamlDirty(state.yaml);
    document.querySelectorAll("[data-yaml=save],[data-yaml=revert]").forEach((b) => (b.disabled = !dirty || (b.dataset.yaml === "save" && state.yaml.saving)));
    return;
  }
  if (t.id === "imp-name" && state.imp) { state.imp.opts.name = t.value; followName(state.imp); return replan(); }
  if (t.dataset && t.dataset.impNeed && state.imp) { (state.imp.opts.values = state.imp.opts.values || {})[t.dataset.impNeed] = t.value; return; }
  if (t.id === "imp-target" && state.imp) { state.imp.opts.target = t.value; state.imp.autoTarget = false; return replan(); }
  if (t.id === "config-text" && state.configTab !== "example") {
    state.configDraft[state.configTab] = t.value;
    $("#config-msg").replaceChildren();
    const dirty = configDirty();
    $("[data-config=save]").disabled = !dirty || configSaving;
    $("[data-config=revert]").disabled = !dirty;
  }
});

document.addEventListener("change", (ev) => {
  const t = ev.target;
  const l = logOf(t.id);
  if (l) {
    const what = t.id.slice(l.box.length + 1);
    if (what === "follow") { l.follow = t.checked; paintJump(l); if (l.follow) paintLog(l); }
    if (what === "regex") { l.regex = t.checked; newSearch(l); paintFilter(l); paintLog(l); }
    if (what === "context") { l.context = Number(t.value); if (l.filter) newSearch(l); paintLog(l); }
    if (what === "wrap") { l.wrap = t.checked; $("#" + l.box).classList.toggle("wrap", l.wrap); paintRows(l); }
    if (what === "time") { l.time = t.checked; paintLog(l); }
    if (what === "level") { l.level = t.value; newSearch(l); paintLog(l); }
  }
  if (state.imp && t.dataset.impFile !== undefined) {
    const o = state.imp.opts, f = t.dataset.impFile;
    o.files = t.checked ? [...o.files, f] : o.files.filter((x) => x !== f);
    render();
    return replan();
  }
  if (state.imp && t.dataset.impSvc !== undefined) {
    const o = state.imp.opts, n = t.dataset.impSvc;
    const off = o.off || [];
    o.off = t.checked ? off.filter((x) => x !== n) : [...off, n];
    return replan();
  }
  if (t.name === "imp-mode" && state.imp) {
    state.imp.mode = t.value;
    if (t.value === "copy" && !state.imp.opts.target) state.imp.opts.target = state.imp.source.target;
    if (t.value === "link") linkMode(state.imp);
    if (t.value !== "inplace") followName(state.imp);
    render();
    return replan();
  }
  if (t.name === "imp-engine" && state.imp) { state.imp.opts.engine = t.value; return render(); }
  if (t.id === "imp-overwrite" && state.imp) { state.imp.opts.overwrite = t.checked; return replan(); }
  if (t.id === "pf-lang" && t.value !== LANG) return i18nSetLang(t.value);
  if (t.id === "notif") { api().SetNotifications(t.checked); state.workspace.notifications = t.checked; }
  if (t.id === "keep-tray") { api().SetKeepInTray(t.checked); state.workspace.keepInTray = t.checked; }
});

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") {
    if (state.wsMenuOpen) { ev.preventDefault(); state.wsMenuOpen = false; renderWorkspaceSwitcher(); return; } // not also the panel behind it
    if (state.svcMenuOpen) { state.svcMenuOpen = false; if (state.view === "service") refreshService(); return; }
    if (state.cfgExportOpen) { state.cfgExportOpen = false; paintCfgExport(); return; }
  }
  if (kmIs(ev, "nav.workspaces") && !ev.target.closest(".code-editor, .xterm") && !document.querySelector(".modal-back")) {
    ev.preventDefault();
    toggleWsMenu();
    return;
  }
  // Ctrl+K opens the services' popup (goto.js); here only when another dialog is open over the screen.
  if (kmIs(ev, "nav.services") && !ev.target.closest(".code-editor, .xterm") && !document.querySelector(".modal-back")) {
    ev.preventDefault();
    $("#service-search").focus();
    $("#service-search").select();
    return;
  }
  if (ev.target.id === "service-search") {
    if (ev.key === "Escape") { ev.target.value = ""; renderSidebar(); }
    if (ev.key === "Enter") $("#services [data-select], #services [data-en-open]")?.click();
    return;
  }
  if (state.newFile) {
    if (ev.key === "Escape") { state.newFile = null; paintModal(); }
    if (ev.key === "Enter" && ev.target.tagName === "INPUT") { ev.preventDefault(); nfCreate(); }
    return;
  }
  if (ev.key === "Enter" && ev.target.id === "trace-url") { ev.preventDefault(); return traceURL(ev.target.value); }
  const find = $("#dk-log-filter") || $("#en-log-filter") || $("#log-filter");
  if (kmIs(ev, "files.filter") && find) { ev.preventDefault(); find.focus(); find.select(); }
  const save = kmIs(ev, "files.save");
  if (save && state.view === "config") { ev.preventDefault(); configAction("save"); }
  if (save && state.view === "service" && state.tab === "files" && $("#file-text") && !$("#file-text").readOnly) { ev.preventDefault(); fileOp("save"); }
  if (save && state.view === "service" && state.tab === "yaml" && $("#yaml-text")) { ev.preventDefault(); yamlAction("save"); }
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
  if (ev.key === "Tab" && ["config-text", "file-text", "yaml-text", "as-json"].includes(ev.target.id) && !ev.target.readOnly) {
    ev.preventDefault();
    const t = ev.target;
    const s = t.selectionStart;
    t.setRangeText("  ", s, t.selectionEnd, "end");
    t.dispatchEvent(new Event("input", { bubbles: true }));
  }
});

// A scrolled-up log stops following; scrolled to the end, it follows again. Only a scroll up leaves the
// end: the event of the last lines' own scroll comes a frame later, and the box may be lower by then (the
// notice that the log is too fast, the window), with its end out of view though nobody scrolled.
document.addEventListener("scroll", (ev) => {
  const l = logOf(ev.target.id);
  if (!l || ev.target.id !== l.box) return;
  const el = ev.target;
  // The scroll to a line found (showLine) does not follow, even at the log's end; the next one may.
  const jumped = l.jumpTop != null && Math.abs(l.jumpTop - el.scrollTop) < 1;
  if (!jumped) l.jumpTop = null;
  const top = el.scrollTop, left = el.scrollHeight - top - el.clientHeight, up = top < l.top;
  l.top = top;
  const atEnd = !jumped && !l.away && (up ? left <= 1 : l.follow || left <= 8);
  if (atEnd !== l.follow) {
    l.follow = atEnd;
    syncLogToggleBtn(`${l.box}-follow`, atEnd);
    paintJump(l);
  }
  scheduleRows(l);
  fillLog(l);
}, true);

// The filter box says when its regex does not compile.
function paintFilter(l) {
  const box = $(`#${l.box}-filter`);
  if (!box) return;
  const bad = filterError(l);
  box.classList.toggle("invalid", !!bad);
  box.title = bad;
  box.placeholder = `${__("{0} (Ctrl+F)", l.regex ? __("Regex filter") : __("Filter logs"))}`;
  const wrap = $(`#${l.box}-search-box`);
  if (wrap) { wrap.classList.toggle("invalid", !!bad); wrap.title = bad; }
  paintLogCount(l);
}

// Sidebar drag-to-resize (220px..360px), remembered across runs; double-click resets to 268px.
function initSidebarResizer() {
  const handle = $("#sidebar-resizer");
  const root = document.documentElement;
  const saved = Number(localStorage.getItem("rihtim.sidebarWidth") || 0);
  if (saved >= 220 && saved <= 360) root.style.setProperty("--sidebar-w", saved + "px");
  if (!handle) return;
  handle.addEventListener("dblclick", () => {
    root.style.removeProperty("--sidebar-w");
    try { localStorage.removeItem("rihtim.sidebarWidth"); } catch (e) {}
  });
  handle.addEventListener("mousedown", (ev) => {
    ev.preventDefault();
    document.body.classList.add("sb-resizing");
    const move = (e) => {
      const w = Math.max(220, Math.min(360, Math.round(e.clientX)));
      root.style.setProperty("--sidebar-w", w + "px");
    };
    const up = () => {
      window.removeEventListener("mousemove", move, true);
      window.removeEventListener("mouseup", up, true);
      document.body.classList.remove("sb-resizing");
      const cur = parseInt(getComputedStyle(root).getPropertyValue("--sidebar-w"), 10);
      if (cur >= 220 && cur <= 360) try { localStorage.setItem("rihtim.sidebarWidth", String(cur)); } catch (e) {}
    };
    window.addEventListener("mousemove", move, true);
    window.addEventListener("mouseup", up, true);
  });
}

// The rows in view of a log depend on its size.
window.addEventListener("resize", () => logViews().forEach(scheduleRows));

// --- startup -------------------------------------------------------------------------------------------

async function refreshWorkspace() {
  const epoch = workspaceEpoch;
  const workspace = await api().Workspace();
  if (epoch !== workspaceEpoch) return;
  state.workspace = workspace;
  const err = state.workspace.dockerError || "";
  if (!err && typeof ds !== "undefined") ds.stopped = false; // it answers: the next time it is news
  // An old docker compose is not over when Docker answers; Docker not answering is.
  setBanner(err, /^docker compose/i.test(err) ? "compose" : "docker");
  loadWatchable();
  if (typeof snapAsk === "function") snapAsk();
}

document.addEventListener("click", (ev) => { if (ev.target.closest("#banner .banner-close")) setBanner(""); });

// The banner at the top: why Docker cannot be used. kind "docker" (it does not answer) goes by itself
// once a status read succeeds; × closes any.
function setBanner(text, kind) {
  if (kind === "docker" && typeof dsExpected === "function" && dsExpected()) text = "";
  const own = kind === "docker" && text && typeof oeBannerHTML === "function" ? oeBannerHTML() : null; // ownengine.js
  if (own === "") text = "";
  const banner = $("#banner");
  banner.dataset.kind = text ? kind : "";
  banner.innerHTML = text ? `<span class="banner-text">${own || esc(text)}</span><button class="banner-close" title="${__("Close")}" aria-label="${__("Close")}">×</button>` : "";
  banner.classList.toggle("hidden", !text);
}

async function boot() {
  on("status", onStatus);
  on("facts", onFacts);
  on("status:error", (e) => setBanner(e, "docker"));
  on("config:changed", onConfigChanged);
  // Docker answers again: what the banner said is over.
  on("server:trouble", (text) => { if (text) toast(__("The workspace on the server"), text, "error"); });
  on("status:ok", () => refreshWorkspace().catch(() => setBanner("")));
  on("task:start", onTaskStart);
  on("task:output", onTaskOutput);
  on("task:done", onTaskDone);
  if (typeof snapListen === "function") snapListen();
  on("logs:output", ({ id, text }) => { if (id === state.logs.id || id === state.logs.over) receiveLog(text); }); // its end can come first (Wails' development server)
  on("logs:search", onSearchProgress);
  if (typeof aiEvent === "function") { on("ai:event", aiEvent); on("ai:end", aiEnd); }
  on("logs:end", ({ id, error }) => logEnded(id, error));
  on("notice", ({ title, body }) => toast(title, body));
  // The tray: its Start all when ports are held (the question is the window's), its checkbox, the
  // window hidden in it and back.
  on("tray:start", () => startAll());
  // The icon can come after the workspace was read: the flag outlives a workspace read without it.
  on("tray:ready", () => {
    state.trayReady = true;
    if (state.view === "settings" && typeof paintPrefs === "function") paintPrefs();
  });
  on("tray:keep", (keep) => {
    if (state.workspace) state.workspace.keepInTray = keep;
    const box = $("#keep-tray");
    if (box) box.checked = keep;
  });
  on("window:hidden", () => {
    state.hidden = true;
    const l = state.logs;
    if (l.paused || !l.follow) {
      l.savedTop = $("#log")?.scrollTop;
      return;
    }
    if (l.id) api().StopLogs(l.id);
    l.pending = null;
    l.pendingSize = 0;
    l.stream++;
    l.service = l.id = null;
  });
  on("window:shown", () => {
    if (!state.hidden) return;
    state.hidden = false;
    if (state.view === "service" && (state.tab === "logs" || state.tab === "errors")) renderTab();
    livePaint();
    if (typeof paintJobbar === "function") paintJobbar();
    refreshStats();
  });
  on("audit:entry", () => {
    if (state.view === "activity" && state.activityTab === "audit") loadAudit();
  });

  initSidebarResizer();
  $("#service-search").addEventListener("input", renderSidebar);
  // The first reads side by side: the services' status (the longest, docker ps and the images) does
  // not wait for the workspace, nor the window for it: the shell shows, the services fill in.
  const status = api().Status();
  status.catch(() => { /* the banner says why */ });
  const tasks = api().Tasks();
  api().Workspaces().then((list) => { state.workspaces = list || []; renderWorkspaceSwitcher(); }).catch(() => {});
  await refreshWorkspace();
  state.tasks = (await tasks) || [];
  if (state.workspace.error) {
    state.view = state.workspace.root ? "welcome" : "welcome";
  }
  leaveWelcome();
  render();
  if (typeof enFirst === "function") enFirst();
  try { onStatus(await status); } catch (e) { /* the banner says why */ }
  // The collector samples the containers; each of its passes brings the services' share.
  on("docker:snapshot", (snap) => { if (snap && !snap.statsPaused) refreshStats(); });
  setInterval(async () => {
    if (!state.workspace || !state.workspace.dockerError) return;
    await refreshWorkspace();
  }, 5000);
}

// The services' CPU and memory, from the collector's last pass (no docker stats of its own).
async function refreshStats() {
  if (state.hidden || !state.workspace || state.workspace.error) return;
  try {
    const epoch = workspaceEpoch;
    const stats = await api().Stats();
    if (epoch !== workspaceEpoch) return;
    state.stats = stats || {};
    if (typeof pmSample === "function") pmSample(state.stats);
    renderSidebar();
    if (typeof pmLooked === "function" && pmLooked()) pmPaint();
    else if (state.view === "service") refreshService();
  } catch (e) { /* stats are a nicety */ }
}

window.addEventListener("DOMContentLoaded", boot);
