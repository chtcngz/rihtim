// Panels left open: datacc and Rıhtım Kafka (explorer.js), NATS Studio (nats.js), Traefik Studio
// (studio.js). A panel is a tab of its service's page: another service's page comes in front of it, and it
// goes on behind, as it was left, until its × is pressed. The service carries the tool's mark in the
// sidebar, and the title bar counts the open panels and lists them, also those of no service here (a
// Kafka reached by its address) and those whose service is folded away.
"use strict";

const PANEL_TOOLS = {
  postgres: { tool: "datacc", icon: () => EXP_KINDS.postgres.icon },
  redis: { tool: "datacc", icon: () => EXP_KINDS.redis.icon },
  kafka: { tool: "kafka", icon: () => EXP_KINDS.kafka.icon },
  nats: { tool: "nats", icon: () => `<svg class="ic" viewBox="0 0 16 16"><path d="M2.5 2.5h11v8.5H9.6L7 13.6V11H2.5z" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/><path d="M5.3 8.8V4.9l5.4 3.9V4.9" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>` },
  traefik: { tool: "traefik", icon: () => `<svg class="ic" viewBox="0 0 16 16"><path d="M4.8 7.3l6.4-3M4.8 8.7l6.4 3" stroke="currentColor" stroke-width="1.4"/><circle cx="3.2" cy="8" r="1.6" fill="none" stroke="currentColor" stroke-width="1.4"/><circle cx="12.8" cy="3.6" r="1.6" fill="none" stroke="currentColor" stroke-width="1.4"/><circle cx="12.8" cy="12.4" r="1.6" fill="none" stroke="currentColor" stroke-width="1.4"/></svg>` },
};
const PANELS_ICON = `<svg class="ic" viewBox="0 0 16 16"><rect x="2" y="5" width="9" height="8.5" rx="1.8" fill="none" stroke="currentColor" stroke-width="1.5"/><path d="M5.2 2.5h6.5a2 2 0 0 1 2 2v6" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`;

const PN = {
  panes: {},     // the studios' own elements: nats, traefik (a datacc or a Kafka has an iframe, explorer.js)
  front: {},     // a page -> the panel that is its open tab; none: one of the page's own tabs
  places: {},    // panel -> the page it was last seen on, kept while its container is made again
  free: null,    // the panel of the "panel" screen: one that belongs to no page
  back: "",      // the screen that one was opened from
  menu: false,
};

const panelTool = (type) => (PANEL_TOOLS[type] || { tool: "datacc" }).tool;
const panelIcon = (type) => (PANEL_TOOLS[type] ? PANEL_TOOLS[type].icon() : IC.external);
const panelSameId = (a, b) => !!a && !!b && (a.startsWith(b) || b.startsWith(a));

// Every open panel, in the order the menu lists them.
function panelList() {
  const list = XP.order.map((id) => XP.sessions[id]).filter(Boolean).map((s) => ({ id: s.id, type: s.type, tool: s.tool, phase: s.phase, target: s.target, container: s.targetId }));
  const conn = typeof nsActive === "object" && nsActive && nsActive.conn;
  // A NATS Studio that is not connected is only a form: it counts while it is looked at, or where it was
  // opened for a server that could not be connected to.
  if (PN.panes.nats && (conn || nsActive?.busy || nsActive?.target || panelOnFree("nats"))) list.push({ id: "nats", type: "nats", tool: "NATS Studio", phase: "ready", target: conn ? conn.address : "", container: nsActive?.target || "" });
  if (PN.panes.traefik) list.push({ id: "traefik", type: "traefik", tool: "Traefik Studio", phase: "ready", target: "Traefik", gateway: true });
  return list;
}
const panelOnFree = (id) => state.view === "panel" && PN.free === id;
const panelOf = (container) => panelList().find((p) => panelSameId(p.container, container));

// The page a panel belongs to: its service's, or without a workspace its container's. null: none.
function panelPlace(p) {
  const known = PN.places[p.id];
  let place = null;
  if (typeof enOn === "function" && enOn()) {
    const all = dk.containers || [];
    const c = all.find((x) => panelSameId(x.id, p.container)) || (known && all.find((x) => x.name === known.name));
    if (c) place = { view: "container", name: c.name, id: c.id, label: enLabel(c) };
  } else {
    const s = state.services.find((x) => (p.gateway ? x.gateway : panelSameId(x.container && x.container.id, p.container)))
      || (known && known.view === "service" && p.container && state.services.find((x) => x.name === known.name));
    if (s) place = { view: "service", name: s.name, label: s.label };
  }
  if (place) PN.places[p.id] = place;
  return place;
}
const panelKey = (view, name) => view + ":" + name;
const panelsAt = (key) => panelList().filter((p) => { const at = panelPlace(p); return at && panelKey(at.view, at.name) === key; });
const panelName = (p) => (panelPlace(p) || {}).label || p.target || p.tool;

// The page that is open now, "" for a screen that has no panels.
function panelPage() {
  if (state.view === "service") return panelKey("service", state.selected);
  if (state.view === "container" && EN.sel) return panelKey("container", EN.sel.name);
  return "";
}

// The panel to see now, if any.
function panelShown() {
  if (state.view === "panel") return panelList().find((p) => p.id === PN.free);
  const page = panelPage(), id = page && PN.front[page];
  return id ? panelsAt(page).find((p) => p.id === id) : undefined;
}

// Goes to a panel: to its page, with its tab open.
async function panelGo(id) {
  PN.menu = false;
  const p = panelList().find((x) => x.id === id) || (id === "nats" && PN.panes.nats && { id, type: "nats", container: "" });
  if (!p) return;
  const place = panelPlace(p);
  if (place && place.view === "service") {
    if (state.selected !== place.name) {
      if (!await canLeave(false)) return;
      resetService();
      state.selected = place.name;
    }
  } else if (place) EN.sel = { id: place.id, name: place.name };
  else {
    if (state.view !== "panel") PN.back = state.view === "nats" ? "extensions" : state.view;
    PN.free = id;
  }
  if (place) PN.front[panelKey(place.view, place.name)] = id;
  state.view = place ? place.view : "panel";
  render();
}

// Leaves the panel that is shown, still open: to its page's own tabs, or to the screen it was opened from.
function panelLeave() {
  if (state.view === "panel") {
    PN.free = null;
    state.view = PN.back && PN.back !== "panel" ? PN.back : "docker";
    return render();
  }
  delete PN.front[panelPage()];
  panelsChanged();
}

function panelClose(id) {
  if (id === "traefik") return PN.panes.traefik?.close(); // its onclose does the rest
  if (id === "nats") return closePane("nats");
  const s = XP.sessions[id];
  if (s && isKafka(s)) dropKafkaDraft(s.targetId);
  closeExplorer(id);
}

// What is left of a closed panel.
function panelForget(id) {
  delete PN.places[id];
  for (const k of Object.keys(PN.front)) if (PN.front[k] === id) delete PN.front[k];
  if (panelOnFree(id)) return panelLeave();
  panelsChanged();
}

// A studio's element takes its place in the panel area, and stays there until the studio is closed.
function openPane(id, el) {
  PN.panes[id] = el;
  el.classList.add("xp-pane");
  explorerHost().querySelector(".xp-body").appendChild(el);
}
function closePane(id) {
  const el = PN.panes[id];
  if (!el) return;
  if (id === "nats") natsLeave();
  delete PN.panes[id];
  el.remove();
  panelForget(id);
}

// Opens NATS Studio connected: to the server in the container, without one to the server that is meant.
function openNATS(id = "") {
  const go = id ? { id } : true, conn = nsActive?.conn;
  if (!PN.panes.nats) {
    const el = document.createElement("div");
    el.className = "ns-pane";
    openPane("nats", el);
    renderNATS(el, false, go);
  } else if (id ? !((conn || nsActive?.busy) && panelSameId(nsActive.target, id)) : !conn && !nsActive?.busy && !panelOnFree("nats")) renderNATS(PN.panes.nats, true, go);
  return panelGo("nats");
}
// NATS Studio connected or disconnected: the server it is on, so its page, is another one.
function natsMoved() {
  if (!PN.panes.nats) return;
  const seen = panelShown(), before = PN.places.nats, there = before && PN.front[panelKey(before.view, before.name)] === "nats";
  if (!nsActive?.conn) {
    delete PN.places.nats;
    if (there) delete PN.front[panelKey(before.view, before.name)];
    if (there && before && panelPage() === panelKey(before.view, before.name)) return panelGo("nats");
  } else if (seen && seen.id === "nats") return panelGo("nats");
  panelsChanged();
}
// The window went to the tray, which keeps no connection, and came back: the server it was on is connected
// to again where that takes no typing. Changes have to be allowed again.
let natsBack = "";
function natsHide() {
  natsBack = (nsActive?.conn && nsActive.found && nsActive.target) || "";
  natsReset();
}
function natsShow() {
  const id = natsBack;
  natsBack = "";
  if (id && PN.panes.nats && !nsActive?.conn && !nsActive?.busy) renderNATS(PN.panes.nats, true, { id });
}
// The connection is not kept: the window went to the tray, or another engine was chosen.
function natsReset() {
  if (PN.panes.nats) renderNATS(PN.panes.nats, true);
}

// Another workspace: its panels are closed by the app (explorer.js) and by their own screens.
function resetPanels() {
  natsBack = "";
  PN.menu = false;
  if (PN.panes.nats) { natsLeave(); PN.panes.nats.remove(); delete PN.panes.nats; }
  PN.front = {};
  PN.places = {};
  PN.free = null;
}

// --- where they show -----------------------------------------------------------------------------------------

const PANEL_PHASE = { ready: "", error: "fail", login: "ask" };
const panelState = (p) => (p.phase in PANEL_PHASE ? PANEL_PHASE[p.phase] : "wait");
function panelTip(p) {
  const what = { fail: __("could not be opened"), ask: __("asks for a login"), wait: __("is being opened") }[panelState(p)];
  return `${p.tool}: ${what || __("open")}`;
}

// The mark beside a service in the sidebar.
function panelMarks(view, name) {
  const key = panelKey(view, name), shown = panelShown();
  return panelsAt(key).map((p) => `<span class="pn tool-${panelTool(p.type)} ${shown && shown.id === p.id ? "on" : ""} ${panelState(p)}" data-panel-go="${esc(p.id)}" title="${esc(panelTip(p))}">${panelIcon(p.type)}</span>`).join("");
}

// The tabs panels add to their page's own.
function panelTabs(key = panelPage()) {
  const shown = panelShown();
  return panelsAt(key).map((p) => `<button class="tab pn-tab tool-${panelTool(p.type)} ${shown && shown.id === p.id ? "active" : ""} ${panelState(p)}" data-panel-go="${esc(p.id)}" title="${esc(panelTip(p))}">${panelIcon(p.type)}<span>${esc(p.tool)}</span><span class="pn-x" data-panel-close="${esc(p.id)}" title="${__("Close the panel")}">×</span></button>`).join("");
}

// The one row over a panel: its page's name and tabs, so the panel keeps the height.
function panelBar(p) {
  const s = XP.sessions[p.id], place = panelPlace(p), free = state.view === "panel";
  let head = `<span class="pn big tool-${panelTool(p.type)}">${panelIcon(p.type)}</span><h1>${esc(p.tool)}</h1>${p.target ? `<span class="dim mono xp-target">${esc(p.target)}</span>` : ""}`;
  if (!free && place.view === "service") {
    const service = svc(place.name), w = displayWhere(service);
    head = `<h1>${esc(place.label)}</h1><span class="pill ${w}"><span class="dot ${w}"></span>${esc(w === "starting" ? __("Starting") : WHERE[service.where] || service.where)}</span><div class="tabs">${tabButtons(serviceTabs(service))}</div>`;
  } else if (!free) {
    const c = enContainer(), st = c && containerState(c);
    head = `<h1>${esc(place.label)}</h1>${c ? `<span class="st-badge ${st.cls}">${esc(st.label)}</span>` : ""}<div class="tabs">${EN_TABS.map(([k, t]) => enTabHTML(k, t, "")).join("")}${panelTabs()}</div>`;
  }
  const ready = s && s.phase === "ready";
  return `${head}<span class="spacer"></span>
    ${ready && isKafka(s) ? `<button class="btn" data-xp-settings="${esc(s.targetId)}">${__("Connection settings")}</button>` : ""}
    ${ready ? `<button class="icon-btn" data-xp-reload title="${__("Reload the UI")}" aria-label="${__("Reload the UI")}">${IC.restart}</button>` : ""}
    ${free ? `<button class="btn" data-panel-close="${esc(p.id)}">${__("Close")}</button>` : ""}`;
}

function panelsButton(list) {
  if (!list.length) return "";
  const open = PN.menu, shown = panelShown();
  return `<button class="btn pn-count" data-panels aria-haspopup="menu" aria-expanded="${open}" title="${__("Panels that are open, also behind other screens")}">${PANELS_ICON}<b>${list.length}</b><span>${list.length === 1 ? __("panel open") : __("panels open")}</span></button>
    ${open ? `<div class="pop-menu pn-menu" role="menu"><div class="ws-menu-head">${__("Open panels")}</div>
      ${list.map((p) => `<div class="pn-row ${shown && shown.id === p.id ? "on" : ""}"><button class="pn-go" role="menuitem" data-panel-go="${esc(p.id)}" title="${esc(panelTip(p))}"><span class="pn big tool-${panelTool(p.type)} ${panelState(p)}">${panelIcon(p.type)}</span><span class="pn-what"><b>${esc(panelName(p))}</b><small>${esc(p.tool)}</small></span></button>
        <button class="icon-btn" data-panel-close="${esc(p.id)}" title="${__("Close the panel")}" aria-label="${esc(`${__("Close the panel")}: ${panelName(p)}`)}">×</button></div>`).join("")}
      <div class="pn-foot"><span>${__("Closing a panel does not touch the service or its data.")}</span>${list.length > 1 ? `<button class="btn small-btn" data-panel-close-all>${__("Close all")}</button>` : ""}</div></div>` : ""}`;
}

// Called with every paint of the sidebar.
function paintPanels() {
  const box = $("#panels");
  if (box) {
    const list = panelList();
    if (!list.length) PN.menu = false;
    morphHTML(box, panelsButton(list));
  }
  paintExplorer();
}

// A panel came, went or changed: the marks, the page's tabs, the count and the panel itself.
function panelsChanged() {
  renderSidebar();
  if (state.view === "service") refreshService();
  else if (state.view === "container" && $("#en-head")) enPaintPage();
}

// First of the listeners: a mark is inside its service's button.
document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-panels],[data-panel-go],[data-panel-close],[data-panel-close-all]");
  if (!el) {
    if (PN.menu && !ev.target.closest(".pn-menu")) { PN.menu = false; paintPanels(); }
    // One of the page's own tabs, from the row over the panel: the panel goes behind it.
    if (ev.target.closest("#explorer .xp-bar [data-tab], #explorer .xp-bar [data-en-tab]")) panelLeave();
    return;
  }
  ev.preventDefault();
  ev.stopPropagation();
  const d = el.dataset;
  if (d.panels !== undefined) { PN.menu = !PN.menu; return paintPanels(); }
  if (d.panelClose) return panelClose(d.panelClose);
  if (d.panelCloseAll !== undefined) { for (const p of panelList()) panelClose(p.id); return; }
  return panelGo(d.panelGo);
}, true);

document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || ev.defaultPrevented) return;
  if (PN.menu) { PN.menu = false; return paintPanels(); }
  // Not from NATS Studio: its forms are typed in, and Escape is a habit there.
  const p = panelShown();
  if (p && p.type !== "nats" && !document.querySelector(".modal-back, .modal, dialog:modal")) panelLeave();
});
// A click inside a panel's iframe is not heard here: the window loses the focus to it.
window.addEventListener("blur", () => { if (PN.menu) { PN.menu = false; paintPanels(); } });
