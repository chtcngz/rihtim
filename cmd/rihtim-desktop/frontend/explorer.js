// Service explorers (explorer.go, internal/explorer): a PostgreSQL's or a Redis' WhoDB, a Kafka's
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

// The backend's status lines (internal/explorer setPhase), in the UI's language.
function expText(t) {
  if (!t) return "";
  let m;
  if ((m = /^Starting (.+)…$/.exec(t))) return __("Starting {0}…", m[1]);
  if ((m = /^Waiting for (.+) to answer…$/.exec(t))) return __("Waiting for {0} to answer…", m[1]);
  if ((m = /^No image archive found, pulling (.+)…$/.exec(t))) return __("No image archive found, pulling {0}…", m[1]);
  if ((m = /^Loading (.+) from (.+)…$/.exec(t))) return __("Loading {0} from {1}…", m[1], m[2]);
  return __(t);
}

const expKind = (type) => EXP_KINDS[type] || { label: type, icon: IC.external };

// The button a container's row shows where the backend found an explorer for it (explorerType).
function explorerButton(c, cls = "icon-btn") {
  if (!c || !c.explorerType || c.state !== "running") return "";
  const k = expKind(c.explorerType);
  const tool = c.explorerType === "kafka" ? "Redpanda Console" : "WhoDB";
  return `<button class="${cls} xp-open" data-xp-open="${esc(c.id)}" title="${esc(__("Open UI: {0} in {1}, inside Rıhtım", k.label, tool))}">${k.icon}${cls === "btn" ? __("Open UI") : ""}</button>`;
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
  wait.innerHTML = s.phase === "error"
    ? `<div class="xp-msg err"><h3>${esc(expText(s.text) || __("The UI could not be opened"))}</h3><pre class="xp-err">${esc(s.error || "")}</pre>
        <div class="row"><button class="btn primary" data-xp-retry="${esc(s.targetId)}">${IC.restart}${__("Try again")}</button><button class="btn" data-xp-close="${esc(s.id)}">${__("Close")}</button></div></div>`
    : `<div class="xp-msg"><span class="spinner"></span><h3>${esc(expText(s.text) || __("Preparing the UI…"))}</h3>
        <div class="dim small">${esc(__("{0} for {1}. The first time, its image is loaded from the archive next to Rıhtım: it can take a minute.", s.tool, s.target))}</div></div>`;
}

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-xp-open],[data-xp-tab],[data-xp-close],[data-xp-hide],[data-xp-reload],[data-xp-retry]");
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
  if (d.xpRetry) { const s = XP.order.map((id) => XP.sessions[id]).find((t) => t.targetId === d.xpRetry); if (s) closeExplorer(s.id); return openExplorer(d.xpRetry); }
  if (d.xpTab) { XP.active = d.xpTab; return paintExplorer(); }
  if (d.xpHide !== undefined) return showExplorer(false);
  if (d.xpReload !== undefined) {
    const f = document.querySelector(`#explorer iframe[data-xp-frame="${CSS.escape(XP.active)}"]`);
    if (f) { const s = XP.sessions[XP.active]; f.src = s.url; }
  }
}, true);

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && XP.shown && !document.querySelector(".modal-back, .modal")) showExplorer(false);
});

if (window.runtime) {
  window.runtime.EventsOn("explorer:status", onExplorerStatus);
  // A page loaded again: the sessions still open are the backend's; their tools are closed, the
  // panel's state being gone with the page.
  api().ExplorerSessions().then((list) => { for (const s of list || []) api().CloseExplorer(s.id).catch(() => {}); }).catch(() => {});
}
