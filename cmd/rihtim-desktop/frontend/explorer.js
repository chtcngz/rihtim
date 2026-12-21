// Service explorers (explorer.go, internal/explorer): a PostgreSQL's or a Redis' datacc, a Kafka's
// Redpanda Console, run beside the service and shown in a panel over the screen, in an iframe of
// the loopback proxy. The iframe is put there only once the tool answers (explorer:status ready);
// closing a tab stops and removes the tool's container. Sessions are tabs of the one panel.
"use strict";

const EXP_KINDS = {
  postgres: { label: "PostgreSQL", icon: `<svg class="ic" viewBox="0 0 16 16"><ellipse cx="8" cy="4" rx="5" ry="1.9" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M3 4v8c0 1 2.2 1.9 5 1.9s5-.9 5-1.9V4M3 8c0 1 2.2 1.9 5 1.9S13 9 13 8" fill="none" stroke="currentColor" stroke-width="1.4"/></svg>` },
  redis: { label: "Redis", icon: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 2.2l5.8 2.6L8 7.4 2.2 4.8zM2.2 8L8 10.6 13.8 8M2.2 11.2L8 13.8l5.8-2.6" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>` },
  kafka: { label: "Kafka", icon: `<svg class="ic" viewBox="0 0 16 16"><circle cx="8" cy="8" r="1.8" fill="none" stroke="currentColor" stroke-width="1.4"/><circle cx="8" cy="2.8" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><circle cx="8" cy="13.2" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><circle cx="12.6" cy="5.4" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><circle cx="12.6" cy="10.6" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><path d="M8 4.1v2.1M8 9.8v2.1M9.6 7.1l1.9-1.1M9.6 8.9l1.9 1.1" stroke="currentColor" stroke-width="1.3"/></svg>` },
};

// sessions: id -> {id, type, tool, target, targetId, phase, text, url, error}; order: their tabs.
const XP = { sessions: {}, order: [], active: null, shown: false };

// The backend's status lines (internal/explorer), in the UI's language.
function expText(t) {
  if (!t) return "";
  const pats = [
    [/^Starting (.+)…$/, "Starting {0}…"],
    [/^Waiting for (.+) to answer…$/, "Waiting for {0} to answer…"],
    [/^Signing in to (.+)…$/, "Signing in to {0}…"],
    [/^Connecting to (.+)…$/, "Connecting to {0}…"],
    [/^Not signed in automatically: (.+)$/s, "Not signed in automatically: {0}"],
    [/^No image archive found, pulling (.+)…$/, "No image archive found, pulling {0}…"],
    [/^Loading (.+) from (.+)…$/, "Loading {0} from {1}…"],
    [/^The broker asks for a SASL login \((.+)\) and its settings hold none\.$/, "The broker asks for a SASL login ({0}) and its settings hold none."],
    [/^The broker refused the login: (.+)$/s, "The broker refused the login: {0}"],
  ];
  for (const [re, key] of pats) {
    const m = re.exec(t);
    if (m) return __(key, ...m.slice(1));
  }
  return __(t);
}

const expKind = (type) => EXP_KINDS[type] || { label: type, icon: IC.external };

// The button a container's row shows where the backend found an explorer for it (explorerType).
function explorerButton(c, cls = "icon-btn") {
  if (!c || !c.explorerType || c.state !== "running") return "";
  const k = expKind(c.explorerType);
  const tool = c.explorerType === "kafka" ? "Redpanda Console" : "datacc";
  return `<button class="${cls} xp-open" data-xp-open="${esc(c.id)}" title="${esc(__("Open {0} in {1}, inside Rıhtım, already connected", k.label, tool))}">${k.icon}${cls === "btn" ? __("Open {0}", tool) : ""}</button>`;
}

async function openExplorer(containerID) {
  // A tool already open on that container: show it again.
  const open = XP.order.map((id) => XP.sessions[id]).find((s) => s.targetId === containerID || s.targetId.startsWith(containerID));
  if (open && open.phase !== "error") { XP.active = open.id; showExplorer(true); return; }
  if (open) closeExplorer(open.id);
  let s;
  try {
    s = await api().OpenExplorer(containerID);
  } catch (e) {
    toast(__("Could not open the UI"), String(e), "error");
    return;
  }
  // Its status may have come first.
  XP.sessions[s.id] = Object.assign(s, XP.sessions[s.id] || {});
  if (!XP.order.includes(s.id)) XP.order.push(s.id);
  XP.active = s.id;
  showExplorer(true);
}

function closeExplorer(id) {
  const s = XP.sessions[id];
  if (!s) return;
  delete XP.sessions[id];
  XP.order = XP.order.filter((x) => x !== id);
  const frame = document.querySelector(`#explorer iframe[data-xp-frame="${CSS.escape(id)}"]`);
  if (frame) frame.remove();
  api().CloseExplorer(id).catch(() => {});
  if (XP.active === id) XP.active = XP.order[XP.order.length - 1] || null;
  if (!XP.order.length) XP.shown = false;
  paintExplorer();
}

function showExplorer(on) {
  XP.shown = on && XP.order.length > 0;
  paintExplorer();
}

function onExplorerStatus(s) {
  if (s.phase === "closed") return;
  const cur = XP.sessions[s.id];
  if (!cur && !XP.order.includes(s.id)) {
    // Not one of ours yet (OpenExplorer has not answered): kept, its tab added when it does.
    XP.sessions[s.id] = s;
    return;
  }
  XP.sessions[s.id] = Object.assign(cur || {}, s);
  paintExplorer();
}

function explorerHost() {
  let host = document.getElementById("explorer");
  if (!host) {
    host = document.createElement("section");
    host.id = "explorer";
    host.className = "xp hidden";
    host.setAttribute("aria-label", __("Service UI"));
    host.innerHTML = `<div class="xp-bar"></div><div class="xp-body"><div class="xp-wait"></div></div>`;
    document.querySelector(".workspace-col").appendChild(host);
  }
  return host;
}

function paintExplorer() {
  const host = explorerHost();
  host.classList.toggle("hidden", !XP.shown);
  if (!XP.shown) return;
  const s = XP.sessions[XP.active];
  const tabs = XP.order.map((id) => {
    const t = XP.sessions[id];
    const k = expKind(t.type);
    const dot = t.phase === "ready" ? "run" : t.phase === "error" ? "fail" : "warn";
    return `<div class="xp-tab ${id === XP.active ? "active" : ""}" data-xp-tab="${esc(id)}" title="${esc(t.tool)} · ${esc(t.target)}">
      <span class="xp-dot ${dot}"></span>${k.icon}<span class="xp-tab-name">${esc(t.target)}</span>
      <button class="xp-x" data-xp-close="${esc(id)}" title="${__("Close: stops and removes the tool's container")}" aria-label="${__("Close")}">×</button></div>`;
  }).join("");
  host.querySelector(".xp-bar").innerHTML = `<div class="xp-tabs">${tabs}</div>
    ${s ? `<div class="xp-meta"><span class="st-badge run">${esc(expKind(s.type).label)}</span><span class="xp-target mono" title="${__("The service's container")}">${esc(s.target)}</span><span class="dim small">${esc(__("via {0}", s.tool))}</span></div>` : ""}
    <span class="spacer" style="flex:1"></span>
    ${s && s.phase === "ready" ? `<button class="icon-btn" data-xp-reload title="${__("Reload the UI")}">${IC.restart}</button>` : ""}
    <button class="btn" data-xp-hide title="${__("Back to Rıhtım; the UI stays open (Esc)")}">${__("Hide")}</button>
    ${s ? `<button class="btn danger" data-xp-close="${esc(s.id)}" title="${__("Stop and remove the tool's container")}">${__("Close")}</button>` : ""}`;
  const body = host.querySelector(".xp-body");
  // The iframes of the sessions that are ready stay in place (hidden when another tab is shown), so
  // a tool keeps its state between tabs.
  for (const id of XP.order) {
    const t = XP.sessions[id];
    let frame = body.querySelector(`iframe[data-xp-frame="${CSS.escape(id)}"]`);
    if (t.phase === "ready" && t.url && !frame) {
      frame = document.createElement("iframe");
      frame.dataset.xpFrame = id;
      frame.className = "xp-frame";
      frame.title = `${t.tool}: ${t.target}`;
      frame.referrerPolicy = "no-referrer";
      frame.src = t.url;
      body.appendChild(frame);
    }
    if (frame) frame.classList.toggle("hidden", id !== XP.active);
  }
  const wait = body.querySelector(".xp-wait");
  if (!s || s.phase === "ready") {
    wait.classList.add("hidden");
    return;
  }
  wait.classList.remove("hidden");
  if (s.phase === "login") {
    // The form stays as it is while it is shown: what is typed in it is kept.
    if (wait.dataset.loginFor === s.id) return;
    wait.dataset.loginFor = s.id;
    const mechs = (s.mechanisms && s.mechanisms.length ? s.mechanisms : ["PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"]);
    wait.innerHTML = `<form class="xp-msg xp-login" data-xp-login="${esc(s.id)}" autocomplete="off">
        <h3>${esc(__("Sign in to {0}", s.target))}</h3>
        <div class="dim small">${esc(expText(s.text) || __("A login is needed."))}</div>
        <label>${__("Mechanism")}<select name="mechanism">${mechs.map((m) => `<option>${esc(m)}</option>`).join("")}</select></label>
        <label>${__("Username")}<input name="username" required spellcheck="false"></label>
        <label>${__("Password")}<input name="password" type="password"></label>
        <div class="row"><button class="btn primary" type="submit">${__("Connect")}</button><button class="btn" type="button" data-xp-close="${esc(s.id)}">${__("Close")}</button></div>
        <div class="dim small">${__("Used for this session only; nothing is saved.")}</div></form>`;
    const u = wait.querySelector('input[name="username"]');
    if (u) u.focus();
    return;
  }
  delete wait.dataset.loginFor;
  wait.innerHTML = s.phase === "error"
    ? `<div class="xp-msg err"><h3>${esc(expText(s.text) || __("The UI could not be opened"))}</h3><pre class="xp-err">${esc(s.error || "")}</pre>
        <div class="row">${/was not found next to Rıhtım/.test(s.error || "") && s.image ? `<button class="btn primary" data-xp-loadfile="${esc(s.image)}" data-xp-then="${esc(s.targetId)}">${IC.upload}${__("Load image from file…")}</button>` : ""}<button class="btn ${/was not found next to Rıhtım/.test(s.error || "") ? "" : "primary"}" data-xp-retry="${esc(s.targetId)}">${IC.restart}${__("Try again")}</button><button class="btn" data-xp-close="${esc(s.id)}">${__("Close")}</button></div></div>`
    : `<div class="xp-msg"><span class="spinner"></span><h3>${esc(expText(s.text) || __("Preparing the UI…"))}</h3>
        <div class="dim small">${esc(__("{0} for {1}. The first time, its image is loaded from the archive next to Rıhtım: it can take a minute.", s.tool, s.target))}</div></div>`;
}

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-xp-open],[data-xp-tab],[data-xp-close],[data-xp-hide],[data-xp-reload],[data-xp-retry],[data-xp-loadfile],[data-xp-pull],[data-xp-rmi],[data-xp-imgs-refresh],[data-xp-check],[data-xp-reg-save]");
  if (!el) return;
  const d = el.dataset;
  ev.preventDefault();
  ev.stopPropagation();
  if (d.xpOpen) {
    // From the container's dialog: the panel takes its place.
    if (el.closest(".modal") && typeof closeModalDk === "function") closeModalDk();
    return openExplorer(d.xpOpen);
  }
  if (d.xpClose) return closeExplorer(d.xpClose);
  if (d.xpLoadfile) return xpImageOp("load", d.xpLoadfile, d.xpThen);
  if (d.xpPull) return xpImageOp("pull", d.xpPull);
  if (d.xpRmi) return xpImageOp("remove", d.xpRmi);
  if (d.xpImgsRefresh !== undefined) return xpLoadImages();
  if (d.xpCheck !== undefined) return xpCheckUpdates();
  if (d.xpRegSave !== undefined) { const i = document.getElementById("xp-registry"); return xpSetRegistry(i ? i.value.trim() : ""); }
  if (d.xpRetry) { const s = XP.order.map((id) => XP.sessions[id]).find((t) => t.targetId === d.xpRetry); if (s) closeExplorer(s.id); return openExplorer(d.xpRetry); }
  if (d.xpTab) { XP.active = d.xpTab; return paintExplorer(); }
  if (d.xpHide !== undefined) return showExplorer(false);
  if (d.xpReload !== undefined) {
    const f = document.querySelector(`#explorer iframe[data-xp-frame="${CSS.escape(XP.active)}"]`);
    if (f) { const s = XP.sessions[XP.active]; f.src = s.url; }
  }
}, true);

// The login the panel asked for: the session is opened again with it.
document.addEventListener("submit", async (ev) => {
  const form = ev.target.closest("[data-xp-login]");
  if (!form) return;
  ev.preventDefault();
  const old = XP.sessions[form.dataset.xpLogin];
  if (!old) return;
  const f = new FormData(form);
  const login = { mechanism: String(f.get("mechanism") || ""), username: String(f.get("username") || ""), password: String(f.get("password") || "") };
  let s;
  try {
    s = await api().OpenExplorerWithLogin(old.targetId, login);
  } catch (e) {
    toast(__("Could not open the UI"), String(e), "error");
    return;
  }
  closeExplorer(old.id);
  XP.sessions[s.id] = Object.assign(s, XP.sessions[s.id] || {});
  if (!XP.order.includes(s.id)) XP.order.push(s.id);
  XP.active = s.id;
  showExplorer(true);
});

// --- the tools' images (Tools → Service UI Images) ---------------------------------------------------

// busy: image -> "pull" | "load" | "remove"; pull: image -> its last explorer:pull status; updates:
// image -> what the registry said (CheckExplorerImageUpdates); sources: where pulls go.
const XI = { list: null, error: "", busy: {}, pull: {}, updates: {}, checking: false, sources: null };
const XI_REGISTRY = "rihtim.explorer.registry";

// The registry chosen on this screen is the backend's from the start (a pull may come before the
// screen is opened).
function xpRegistry() {
  try { return localStorage.getItem(XI_REGISTRY) || ""; } catch (e) { return ""; }
}

// Where a pull goes, said as the developer reads it: "docker.io" is Docker Hub.
function xpRegistryName(r) {
  return !r || r === "docker.io" ? "Docker Hub" : r;
}

// A pull's progress as a percent (null: the registry said no sizes yet).
function xpPullPercent(p) {
  if (!p || p.phase !== "pulling") return null;
  if (p.total > 0) return Math.max(0, Math.min(100, Math.round((p.current / p.total) * 100)));
  if (p.layers > 0) return Math.round((p.done / p.layers) * 100);
  return null;
}

function xpMB(n) {
  return (n / 1048576).toFixed(1) + " MB";
}

// A pull's status in a line: from where, how many layers, how many bytes.
function xpPullLine(p) {
  if (!p) return "";
  const from = xpRegistryName(p.registry) + (p.loggedIn ? " " + __("(logged in)") : "");
  if (p.phase === "error") return __("Could not pull from {0}: {1}", from, p.error || "");
  if (p.phase === "done") return __("Pulled from {0}", from);
  const parts = [__("Pulling from {0}", from)];
  if (p.layers > 0) parts.push(__("{0}/{1} layers", p.done, p.layers));
  if (p.total > 0) parts.push(`${xpMB(p.current)} / ${xpMB(p.total)}`);
  return parts.join(" · ");
}

// What the registry said of an installed image, as a badge (and its tooltip).
function xpUpdateBadge(u) {
  if (!u) return "";
  const where = xpRegistryName(u.registry);
  if (u.error) return `<span class="st-badge" title="${esc(u.error)}">${esc(__("Could not check {0}", where))}</span>`;
  if (u.newer) return `<span class="st-badge warn" title="${esc(u.remote || "")}">${esc(__("Update available"))}</span>`;
  if (u.unknown) return `<span class="st-badge" title="${esc(__("Loaded from a file: its version cannot be compared with {0}'s", where))}">${esc(__("Version unknown"))}</span>`;
  return `<span class="st-badge run" title="${esc(u.local || "")}">${esc(__("Up to date"))}</span>`;
}

async function xpLoadImages() {
  try {
    const [list, sources] = await Promise.all([api().ExplorerImages(), api().ExplorerPullSources().catch(() => null)]);
    XI.list = list;
    XI.sources = sources;
    XI.error = "";
  } catch (e) {
    XI.error = String(e);
  }
  if (typeof paintTools === "function") paintTools();
}

// Asks the registry whether the installed images have newer versions (offline: each says so).
async function xpCheckUpdates() {
  if (XI.checking) return;
  XI.checking = true;
  if (typeof paintTools === "function") paintTools();
  try {
    XI.updates = {};
    for (const u of (await api().CheckExplorerImageUpdates()) || []) XI.updates[u.image] = u;
  } catch (e) {
    toast(__("Could not check for updates"), String(e), "error");
  } finally {
    XI.checking = false;
    if (typeof paintTools === "function") paintTools();
  }
}

async function xpSetRegistry(value) {
  try { localStorage.setItem(XI_REGISTRY, value); } catch (e) { /* private mode */ }
  try {
    XI.sources = await api().SetExplorerRegistry(value);
  } catch (e) {
    toast(__("Could not set the registry"), String(e), "error");
  }
  XI.updates = {};
  if (typeof paintTools === "function") paintTools();
}

// op: pull, load (from a file the developer chooses), remove. then: a container whose UI is opened
// again once the image is there (from the panel's error).
async function xpImageOp(op, image, then) {
  XI.busy[image] = op;
  delete XI.pull[image];
  if (typeof paintTools === "function") paintTools();
  try {
    if (op === "pull") {
      await api().PullExplorerImage(image);
      toast(__("Image downloaded"), (XI.pull[image] && XI.pull[image].source) || image);
    } else if (op === "remove") await api().RemoveExplorerImage(image);
    else {
      const ref = await api().LoadExplorerImageFile(image);
      if (!ref) return; // no file chosen
      toast(__("Image loaded"), ref);
    }
    delete XI.updates[image];
    if (then) {
      const old = XP.order.map((id) => XP.sessions[id]).find((t) => t.targetId === then);
      if (old) closeExplorer(old.id);
      openExplorer(then);
    }
  } catch (e) {
    toast(op === "pull" ? __("Could not download the image") : op === "remove" ? __("Could not remove the image") : __("Could not load the image"), String(e), "error");
  } finally {
    delete XI.busy[image];
    xpLoadImages();
  }
}

function xpSourcesHTML() {
  const s = XI.sources;
  if (!s) return "";
  const from = (s.from || []).map((r) => `<span class="mono">${esc(xpRegistryName(r))}</span>`).join(", ");
  const logged = (s.loggedIn || []).length
    ? __("Logged in with docker login: {0}", (s.loggedIn || []).map((r) => `<span class="mono">${esc(r)}</span>`).join(", "))
    : __("No registry logged in with docker login: images come from Docker Hub.");
  return `<div class="card xp-img"><div class="row"><h2 style="margin:0">${__("Where images are pulled from")}</h2></div>
    <div class="small">${__("Pulls go to: {0}", from)}</div>
    <div class="dim small">${logged}</div>
    <div class="row"><input id="xp-registry" class="mono" style="flex:1" placeholder="${esc(__("Registry (and path) to pull through, e.g. nexus.example.com:8082 · empty: the ones logged in"))}" value="${esc(s.chosen || "")}">
      <button class="btn" data-xp-reg-save>${__("Save")}</button></div></div>`;
}

function xpImagesHTML() {
  const kinds = (list) => list.map((t) => expKind(t).label).join(", ");
  const rows = (XI.list || []).map((t) => {
    const b = XI.busy[t.image];
    const u = XI.updates[t.image];
    const p = XI.pull[t.image];
    const status = t.installed
      ? `<span class="st-badge run">${__("Installed")}</span><span class="dim small mono">${bytes(t.size)}${t.ref !== t.image ? ` · ${esc(t.ref)}` : ""}</span>${xpUpdateBadge(u)}`
      : `<span class="st-badge stop">${__("Not installed")}</span>`;
    const archive = t.archive ? `<div class="dim small">${__("Archive next to Rıhtım: {0} (loaded from it when first needed)", `<span class="mono selectable">${esc(t.archive)}</span>`)}</div>`
      : `<div class="dim small">${__("No archive at {0} next to Rıhtım: it is downloaded when first needed, if this computer is online.", `<span class="mono">${esc(t.expected)}</span>`)}</div>`;
    const pct = xpPullPercent(p);
    const progress = p && (b === "pull" || p.phase === "error")
      ? `<div class="bk-progress"><div class="bk-prog-line small ${p.phase === "error" ? "warn" : "dim"}">${esc(xpPullLine(p))}</div>${pct !== null ? `<div class="bk-prog-bar"><div style="width:${pct}%"></div></div>` : ""}</div>` : "";
    const pullLabel = u && u.newer ? __("Update") : __("Download");
    return `<div class="card xp-img"><div class="row"><h2 style="margin:0">${esc(t.tool)}</h2><span class="dim small">${esc(__("for {0}", kinds(t.for)))}</span><span class="spacer" style="flex:1"></span>${status}</div>
      <div class="mono small">${esc(t.image)}</div>${archive}${progress}
      <div class="row">${b ? `<span class="spinner"></span><span class="dim">${b === "pull" ? __("Downloading…") : b === "load" ? __("Loading…") : __("Removing…")}</span>` : `
        <button class="btn${u && u.newer ? " primary" : ""}" data-xp-pull="${esc(t.image)}" title="${esc(__("docker pull {0}: needs internet", t.image))}">${IC.download}${pullLabel}</button>
        <button class="btn" data-xp-loadfile="${esc(t.image)}" title="${__("Load docker save's archive (.tar.gz or .tar) of it, offline")}">${IC.upload}${__("Load from file…")}</button>
        ${t.installed ? `<button class="btn danger" data-xp-rmi="${esc(t.image)}" title="${__("Remove it from Docker; it is loaded again when next needed")}">${IC.trash}${__("Remove")}</button>` : ""}`}</div></div>`;
  }).join("");
  return `<div class="scroll"><div class="xp-imgs">
    <p class="dim">${__("The images of the tools Rıhtım opens a PostgreSQL, a Redis or a Kafka with (Open UI). Prepare them here ahead of time: download them, or load them from a file on a computer without internet.")} <button class="link" data-xp-imgs-refresh>${__("Refresh")}</button> · <button class="link" data-xp-check ${XI.checking ? "disabled" : ""}>${XI.checking ? __("Checking…") : __("Check for updates")}</button></p>
    ${xpSourcesHTML()}
    ${XI.error ? `<div class="note">${esc(XI.error)}</div>` : XI.list ? rows : `<div class="note"><span class="spinner"></span> ${__("Reading…")}</div>`}
  </div></div>`;
}

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && XP.shown && !document.querySelector(".modal-back, .modal")) showExplorer(false);
});

if (window.runtime) {
  window.runtime.EventsOn("explorer:status", onExplorerStatus);
  // A pull of a tool's image: where from, how far (Tools → Service UI Images).
  window.runtime.EventsOn("explorer:pull", (p) => {
    XI.pull[p.image] = p;
    if (state.view === "tools" && typeof paintTools === "function") paintTools();
  });
  if (xpRegistry()) api().SetExplorerRegistry(xpRegistry()).catch(() => {});
  // A page loaded again: the sessions still open are the backend's; their tools are closed, the
  // panel's state being gone with the page.
  api().ExplorerSessions().then((list) => { for (const s of list || []) api().CloseExplorer(s.id).catch(() => {}); }).catch(() => {});
}
