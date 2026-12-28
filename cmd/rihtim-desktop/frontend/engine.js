// Rıhtım without a workspace: Docker's own containers take the services' place. The sidebar lists them
// by compose project, a container and a project have a page of their own (logs, terminal, environment…
// without a dialog), Ctrl+K and Shift Shift find them and what can be done to them, and a project that
// runs already becomes a workspace where it is.
// Uses app.js's, docker.js's, terminal.js's and goto.js's helpers; its own buttons carry data-en-*.
"use strict";

const EN = {
  sel: null,      // the container's page: {id, name}. Recreated, the container has another id and the same name.
  project: "",    // the project's page
  tabs: {},       // container name, or "project:<name>" -> its open tab
  detail: null,   // the container's inspect: {id, tab, inspect, loading, error, reveal, state} (docker.js)
  log: null,      // the log on the page (a log view, app.js)
  look: {},       // how the last log was looked at: kept for the next one
  body: "",       // what the page's body shows, to paint it again only when that changes
};

// No workspace is open. One that does not load is another matter: it says why.
const enOn = () => !!state.workspace && !state.workspace.root;
const enShown = () => state.view === "container" || state.view === "project";

const enLabel = (c) => c.service || c.name;
const enOf = (project) => (dk.containers || []).filter((c) => c.project === project);

// The container of the page: the one it was opened for, or the one that took its name since.
function enContainer() {
  const s = EN.sel, all = dk.containers || [];
  return s ? all.find((c) => c.id === s.id) || all.find((c) => c.name === s.name) : undefined;
}

// What the title bar says beside "Docker" with no workspace open.
function enSummary() {
  if (typeof oeAsleep === "function" && oeAsleep(dk.error)) return __("Docker is asleep");
  if (dk.error) return __("Docker does not answer");
  if (!dk.containers) return __("loading…");
  const should = dk.containers.filter((c) => containerState(c).cls !== "done").length;
  return should ? __("{0}/{1} containers running", dk.containers.filter((c) => c.state === "running").length, should) : __("no containers");
}

// The first read of the containers: the collector's next pass is seconds away.
function enFirst() {
  if (!enOn()) return;
  api().DockerSnapshot().then(applyDockerSnapshot).catch((e) => { dk.error = String(e); paintDocker(); });
  if (!dk.dom) dkLoadDomains().then(() => paintDocker());
}

// Before each screen is painted: with no workspace Docker's containers are the first screen, and the
// log of a page that was left is no longer followed.
function enEnter() {
  if (enOn() && (state.view === "welcome" || state.view === "config" || state.view === "service")) {
    state.view = "docker";
    dk.tab = "containers";
  }
  if (!enShown()) { enStopLog(); EN.detail = null; }
}

// --- the sidebar -----------------------------------------------------------------------------------------

// A container's state as the sidebar's marks have it (statusIconHTML).
function enMark(c) {
  const st = containerState(c);
  if (c.state === "paused") return "paused";
  if (c.health === "starting" || /\(health: starting\)/.test(c.status || "")) return "starting";
  if (st.cls === "warn" || c.state === "restarting") return "restarting";
  return { run: "docker", fail: "down", done: "done" }[st.cls] || (c.state === "created" ? "missing" : "stopped");
}

const enMatches = (c, q) => !q || [c.service, c.name, c.project, c.image, ...(c.networks || [])].some((x) => String(x || "").toLowerCase().includes(q));

function enSidebarHTML(query) {
  if (typeof oeAsleep === "function" && oeAsleep(dk.error) && !(dk.containers || []).length) return `<div class="note">${__("Docker is asleep")}</div>`;
  if (dk.error && !(dk.containers || []).length) return `<div class="note">${typeof oeTells === "function" && oeTells() ? __("Docker does not answer") : __("Docker does not answer: {0}", esc(dk.error))}</div>`;
  if (!dk.containers) return servicesSkeleton();
  if (!dk.containers.length) return `<div class="note">${__("Containers show here as soon as there are any.")}</div>`;
  const groups = projectGroups(dk.containers.filter((c) => enMatches(c, query)));
  if (!groups.length) return `<div class="note">${__("No matching container.")}</div>`;
  const folded = foldedGroups();
  return groups.map((g) => {
    const items = g.items.slice().sort((a, b) => enLabel(a).localeCompare(enLabel(b)));
    const live = items.some((c) => c.state === "running" || c.state === "paused" || c.state === "restarting");
    // A project with nothing running starts folded: old ones do not push the running ones away.
    const key = (live ? "" : "open:") + "engine:" + g.key;
    const closed = !query && folded.includes(key) === live;
    const run = items.filter((c) => c.state === "running").length;
    const name = g.key || __("Standalone containers");
    const page = state.view === "project" && EN.project === g.key && g.key;
    const chevron = `<span class="chev-g ${closed ? "" : "open"}">▸</span>`;
    const ids = esc(items.map((c) => c.id).join(","));
    return `<div class="group-head en-group ${page ? "selected" : ""}">
        <button class="group-title group-toggle ${g.key ? "en-fold" : ""}" data-group-toggle="${esc(key)}" title="${__("{0} its containers", closed ? __("Show") : __("Hide"))}" aria-label="${__("{0} its containers", closed ? __("Show") : __("Hide"))}">${chevron}${g.key ? "" : `<span class="gname">${esc(name)}</span>`}</button>
        ${g.key ? `<button class="group-title en-project" data-en-project="${esc(g.key)}" title="${esc(g.key)}${__(": its containers and their logs together")}"><span class="gname">${esc(name)}</span></button>` : ""}
        <span class="gcount">${run}/${items.length}</span>
        ${g.key ? `<button class="icon-btn en-act" data-dk-group="${run ? "stop" : "start"}" data-ids="${ids}" title="${run ? __("Stop them all") : __("Start them all")}">${run ? IC.stop : IC.play}</button>` : ""}
      </div>${closed ? "" : items.map(enRowHTML).join("")}`;
  }).join("");
}

function enRowHTML(c) {
  const s = dk.stats[c.id], st = containerState(c), on = c.state === "running";
  const sel = state.view === "container" && EN.sel && (EN.sel.id === c.id || EN.sel.name === c.name);
  const meta = dk.busy[c.id] ? `<span class="spinner"></span>` : s && on ? esc(compactMem(bytes(s.memory).replace(" ", ""))) : "";
  const tip = [c.name, st.label, c.image, s && on ? __("CPU {0} · {1}", pct(s.cpu), bytes(s.memory)) : "", (c.networks || []).join(", ")].filter(Boolean).join(" · ");
  const act = c.state === "paused" ? "unpause" : on ? "stop" : "start";
  const what = { unpause: __("Resume"), stop: __("Stop"), start: __("Start") }[act];
  return `<div class="en-row"><button class="svc ${sel ? "selected" : ""}" data-en-open="${esc(c.id)}" title="${esc(tip)}">
      ${statusIconHTML(enMark(c))}<span class="name">${esc(enLabel(c))}</span><span class="meta">${meta}</span>${panelMarks("container", c.name)}</button>
    <button class="icon-btn en-act" data-dk-act="${act}" data-id="${esc(c.id)}" ${dk.busy[c.id] ? "disabled" : ""} title="${what}" aria-label="${what}: ${esc(enLabel(c))}">${act === "stop" ? IC.stop : IC.play}</button></div>`;
}

// --- the pages -------------------------------------------------------------------------------------------

const EN_TABS = [["logs", __("Logs")], ["terminal", __("Terminal")], ["overview", __("Overview")], ["env", __("Env")], ["mounts", __("Mounts")], ["ports", __("Ports & networks")], ["labels", __("Labels")]];
const EN_PROJECT_TABS = [["containers", __("Containers")], ["logs", __("Logs together")]];

const enKey = () => (state.view === "project" ? "project:" + EN.project : (EN.sel || {}).name);
const enTab = () => EN.tabs[enKey()] || (state.view === "project" ? "containers" : "logs");

function enOpen(id, tab) {
  const c = (dk.containers || []).find((x) => x.id === id);
  if (!c) return;
  if (dk.modal) closeModalDk();
  EN.sel = { id: c.id, name: c.name };
  if (tab) EN.tabs[c.name] = tab;
  state.view = "container";
  render();
}

function enOpenProject(project, tab) {
  if (dk.modal) closeModalDk();
  EN.project = project;
  if (tab) EN.tabs["project:" + project] = tab;
  state.view = "project";
  render();
}

function renderEngine(main) {
  main.innerHTML = `<div class="head" id="en-head"></div><div class="tabs" id="en-tabs"></div><div class="body dk-detail en-body" id="en-body"></div>`;
  EN.body = "";
  if (state.view === "project") { enStopLog(EN.project); EN.detail = null; }
  enPaintPage();
}

// Called with every change of Docker's containers (docker.js: paintDocker).
function enPaint() {
  if (state.hidden) return;
  if (enOn()) {
    morphHTML($("#services"), enSidebarHTML($("#service-search").value.trim().toLowerCase()));
    if (!state.wsMenuOpen) renderWorkspaceSwitcher();
    paintPanels();
  }
  if (enShown() && $("#en-head")) enPaintPage();
}

function enPaintPage() {
  if (state.view === "project") return enPaintProject();
  const c = enContainer();
  if (c && c.id !== EN.sel.id) EN.sel = { id: c.id, name: c.name };
  const id = (EN.sel || {}).id;
  if (!EN.detail || EN.detail.id !== id) {
    EN.detail = { id, tab: "", inspect: null, loading: false, error: "", reveal: false, state: "" };
    if (c) loadDetail(EN.detail);
  } else if (c && EN.detail.inspect && !EN.detail.loading && c.state !== EN.detail.state) loadDetail(EN.detail);
  const d = EN.detail;
  d.tab = enTab();
  morphHTML($("#en-head"), c ? enHeadHTML(c) : enGoneHTML((EN.sel || {}).name));
  const counts = detailCounts(d);
  morphHTML($("#en-tabs"), !c ? "" : EN_TABS.map(([k, t]) => enTabHTML(k, t, panelShown() ? "" : d.tab, counts[k])).join("") + panelTabs());
  enPaintContainer(c, d);
}

const enTabHTML = (k, text, open, count) => `<button class="tab ${k === open ? "active" : ""}" data-en-tab="${k}">${text}${count ? `<span class="tab-count"> ${count}</span>` : ""}</button>`;

const enGoneHTML = (name) => `<div class="title-row"><h1>${esc(name || "")}</h1></div>
  <div class="note en-gone">${dk.containers ? __("It is no longer there: it was removed. When it is made again under this name, it shows here by itself.") : __("Loading…")}</div>`;

function enHeadHTML(c) {
  const st = containerState(c), on = c.state === "running", s = dk.stats[c.id], b = dk.busy[c.id];
  const id = esc(c.id), off = b ? "disabled" : "";
  const links = `${domainLink(c)}${portLinks(c)}`;
  return `<div class="title-row"><h1>${esc(enLabel(c))}</h1>${c.service ? `<span class="full-name">${esc(c.name)}</span>` : ""}
      <span class="st-badge ${st.cls}">${esc(st.label)}</span>${restartBadge(c)}<span class="spacer"></span>${links ? `<span class="en-links">${links}</span>` : ""}</div>
    <div class="facts"><span>${esc(statusText(c.status))}</span>
      <span>${__("Image")} <button class="link mono" data-dk-image="${esc(c.image)}" title="${__("Show it in Images")}">${esc(c.image)}</button></span>
      ${s && on ? `<span>${__("CPU {0} · {1}", `<b>${pct(s.cpu)}</b>`, `<b>${bytes(s.memory)}</b>`)}</span>` : ""}
      ${c.project ? `<span>${__("Project")} <button class="link" data-en-project="${esc(c.project)}">${esc(c.project)}</button></span>` : ""}
      ${(c.networks || []).length ? `<span>${__("Network")} ${enNetworksHTML([c])}</span>` : ""}</div>
    <div class="actions">
      ${on ? `<button class="btn" data-dk-act="stop" data-id="${id}" ${off}>${IC.stop}${__("Stop")}</button>`
        : `<button class="btn primary" data-dk-act="${c.state === "paused" ? "unpause" : "start"}" data-id="${id}" ${off}>${IC.play}${c.state === "paused" ? __("Resume") : __("Start")}</button>`}
      ${panelOf(c.id) ? "" : explorerButton(c, "btn")}
      <button class="btn" data-dk-act="restart" data-id="${id}" ${on && !b ? "" : "disabled"}>${IC.restart}${__("Restart")}</button>
      <button class="btn" data-dk-files="${id}" data-name="${esc(enLabel(c))}">${IC.folder}${__("Files")}</button>
      <button class="btn icon" data-dk-more="${id}" aria-haspopup="menu" title="${__("More actions: restart, pause, files, processes, debug, networks, remove")}">${IC.more}</button>
      ${b ? `<span class="spinner"></span>` : ""}</div>`;
}

// The body is painted again only when what it shows changes: a log goes on, a shell, a scroll and a
// selection stay.
function enPaintContainer(c, d) {
  const body = $("#en-body"), on = !!c && c.state === "running";
  const sig = JSON.stringify([d.id, d.tab, !!c, d.tab === "logs" ? "" : [on, d.loading && !d.inspect, d.error, d.reveal, d.tab === "terminal" ? "" : [d.state, (d.inspect || {}).State, ((d.inspect || {}).NetworkSettings || {}).Networks, c && dk.updates[c.image], dk.updatesChecking,
    d.tab === "overview" && c && dk.stats[c.id] ? [Math.round(dk.stats[c.id].cpu), Math.round(dk.stats[c.id].memory / 1e6)] : ""]]]);
  if (EN.body === sig) return;
  EN.body = sig;
  if (!c) { enStopLog(); body.innerHTML = ""; return; }
  if (d.tab === "logs") return enPaintLog(body, { id: c.id, name: c.name });
  enStopLog();
  if (d.tab === "terminal") {
    if (on) return renderServiceTerminal(body, { name: "container:" + c.name, label: enLabel(c), container: { id: c.id } });
    body.innerHTML = `<div class="en-empty"><h2>${__("It does not run")}</h2><p class="dim">${__("A terminal opens in a running container.")}</p>
      <div class="row"><button class="btn primary" data-dk-act="${c.state === "paused" ? "unpause" : "start"}" data-id="${esc(c.id)}">${IC.play}${__("Start")}</button></div></div>`;
    return;
  }
  const top = (body.querySelector(".dt-scroll") || {}).scrollTop || 0;
  body.innerHTML = `<div class="en-pad">${detailTabHTML(d, c)}</div>`;
  const scroll = body.querySelector(".dt-scroll");
  if (scroll) scroll.scrollTop = top;
}

function enPaintProject() {
  const items = enOf(EN.project).sort((a, b) => enLabel(a).localeCompare(enLabel(b))), tab = enTab();
  const run = items.filter((c) => c.state === "running").length, ids = esc(items.map((c) => c.id).join(","));
  const sum = (k) => items.reduce((a, c) => a + ((dk.stats[c.id] || {})[k] || 0), 0);
  const folder = enSource(EN.project).folder, b = dk.busy["project:" + EN.project];
  morphHTML($("#en-head"), !items.length ? enGoneHTML(EN.project) : `<div class="title-row"><h1>${esc(EN.project)}</h1>${grpStates(items)}</div>
    <div class="facts">${run ? `<span>${__("CPU {0} · {1}", `<b>${pct(sum("cpu"))}</b>`, `<b>${bytes(sum("memory"))}</b>`)}</span>` : ""}
      <span>${__("Network")} ${enNetworksHTML(items)}</span>
      ${folder ? `<span>${__("Folder")} <b class="mono selectable">${esc(folder)}</b></span>` : ""}</div>
    <div class="actions">
      ${run < items.length ? `<button class="btn ${run ? "" : "primary"}" data-dk-group="start" data-ids="${ids}">${IC.play}${__("Start all")}</button>` : ""}
      ${run ? `<button class="btn" data-dk-group="stop" data-ids="${ids}">${IC.stop}${__("Stop all")}</button>` : ""}
      <button class="btn" data-dk-group="restart" data-ids="${ids}">${IC.restart}${__("Restart")}</button>
      ${enAdoptButton(EN.project, "btn")}<span class="spacer"></span>
      ${b ? `<span class="spinner"></span>` : `<button class="btn danger" data-dk-prm="${esc(EN.project)}" data-count="${items.length}" title="${__("As compose down: named volumes and images are kept.")}">${IC.trash}${__("Remove…")}</button>`}</div>`);
  morphHTML($("#en-tabs"), items.length ? EN_PROJECT_TABS.map(([k, t]) => enTabHTML(k, t, tab, k === "containers" ? items.length : 0)).join("") : "");
  const body = $("#en-body");
  if (tab === "logs" && items.length) {
    if (EN.body === "logs") return;
    EN.body = "logs";
    return enPaintLog(body, { project: EN.project });
  }
  enStopLog();
  if (EN.body !== "containers") { EN.body = "containers"; body.innerHTML = `<div class="scroll dk-scroll"><div id="en-list"></div></div>`; }
  dkLoadImageMeta();
  morphHTML($("#en-list"), !items.length ? "" : `<table class="grid dk-table">
    <tr><th style="width:14px"></th><th>${__("Name")}</th><th class="ct-image">${__("Image")}</th><th>${__("Ports")}</th><th>${__("CPU")}</th><th>${__("Memory")}</th><th>${__("Status")}</th><th></th></tr>${items.map(containerRow).join("")}</table>`);
}

// --- the page's log ----------------------------------------------------------------------------------------

function enPaintLog(body, target, tail) {
  const same = EN.log && EN.log.target.id === target.id && EN.log.target.project === target.project;
  if (!same || tail) enStartLog(target, tail);
  const l = EN.log;
  const sizes = `<div class="seg" title="${__("The last lines it opens with")}">${[1000, 5000, 20000].map((n) => `<button class="${l.tail === n ? "on" : ""}" data-dk-tail="${n}">${n}</button>`).join("")}</div>`;
  body.innerHTML = `<div class="en-logbar">${l.multi ? `<div class="log-sources" id="en-log-sources"></div>` : ""}<span class="spacer"></span>${sizes}</div>${logToolbar(l)}${logBoxHTML(l)}`;
  if (l.multi) setDkSources(l, l.sources);
  paintLog(l);
}

function enStartLog(target, tail) {
  const before = EN.log, again = before && before.target.id === target.id && before.target.project === target.project;
  enStopLog();
  const look = EN.look;
  const l = EN.log = {
    box: "en-log", target, multi: !!target.project, saveAs: target.project || target.name,
    id: `en${++dk.logSeq}-${Date.now()}`, tail: tail || look.tail || 1000,
    lines: [], view: [], next: {}, older: "", loaded: false, error: "", sources: [], colors: {}, hidden: again ? before.hidden : {},
    filter: again ? before.filter : "", regex: !!look.regex, context: look.context || 0, level: look.level || "", time: look.time !== false, wrap: !!look.wrap, follow: true,
  };
  api().DockerFollowLogs(l.id, target.id || "", target.project || "", l.tail);
}

function enStopLog() {
  const l = EN.log;
  if (!l) return;
  EN.look = { tail: l.tail, regex: l.regex, context: l.context, level: l.level, time: l.time, wrap: l.wrap };
  if (l.id) api().StopLogs(l.id);
  stopSearch(l);
  EN.log = null;
}

function enTail(n) {
  if (EN.log) enPaintLog($("#en-body"), EN.log.target, n);
}

// --- networks ------------------------------------------------------------------------------------------------

// The networks of containers, each a filter of the Containers screen.
function enNetworksHTML(items) {
  const names = [...new Set(items.flatMap((c) => c.networks || []))].sort((a, b) => a.localeCompare(b));
  const all = names.slice(0, 3).map((n) => `<button class="en-net ${dk.net === n ? "on" : ""}" data-en-net="${esc(n)}" title="${dk.net === n ? __("Every network again") : __("Show only the containers on {0}", esc(n))}">${esc(n)}</button>`);
  return `<span class="en-nets">${all.join("")}${names.length > 3 ? `<span class="dim small" title="${esc(names.slice(3).join(", "))}">+${names.length - 3}</span>` : ""}</span>`;
}

// --- a running project becomes a workspace -----------------------------------------------------------------------

// Where a compose project was started from, as compose writes it on its containers: its folder and its
// compose files. Nothing for one made from another computer, or from a file that was piped in.
function enSource(project) {
  const c = enOf(project).find((x) => (x.labels || {})["com.docker.compose.project.config_files"]);
  const none = { folder: "", files: [] };
  if (!c || !dk.local) return none;
  const files = c.labels["com.docker.compose.project.config_files"].split(",").map((f) => f.trim());
  const folder = c.labels["com.docker.compose.project.working_dir"] || "";
  return !folder || files.some((f) => !/^([A-Za-z]:)?[\\/]/.test(f)) ? none : { folder, files };
}

const enPath = (p) => String(p || "").replace(/\\/g, "/").replace(/\/+$/, "");
const enSamePath = (a, b) => enPath(a) === enPath(b) || (/^[A-Za-z]:/.test(a) && enPath(a).toLowerCase() === enPath(b).toLowerCase());

// The file as the import names it: relative to the project's folder; "" for one outside it.
function enRelative(file, folder) {
  const f = enPath(file), d = enPath(folder) + "/", win = /^[A-Za-z]:/.test(d);
  return (win ? f.toLowerCase().startsWith(d.toLowerCase()) : f.startsWith(d)) ? f.slice(d.length) : "";
}

function enAdoptButton(project, cls) {
  const { folder } = enSource(project);
  const at = (w) => enSamePath(w.root, folder) || (!!w.dir && enSamePath(w.dir, folder));
  if (!folder || (state.workspace && at(state.workspace))) return "";
  const known = (state.workspaces || []).find((w) => !w.missing && at(w));
  const full = cls === "btn";
  return known
    ? `<button class="${cls}" data-ws-open="${esc(known.root)}" title="${__("It is a workspace already: open it")}">${IC.anchor}${full ? __("Open the workspace") : ""}</button>`
    : `<button class="${cls}" data-en-adopt="${esc(project)}" title="${__("Make it a workspace: gateway, IDE switching, snapshots. It keeps running as it is; Restart puts it behind the gateway, with its data.")}">${IC.anchor}${full ? __("Make it a workspace…") : ""}</button>`;
}

async function enAdopt(project) {
  const { folder, files } = enSource(project);
  if (!folder) return;
  newImport();
  state.view = "import";
  render();
  const imp = state.imp;
  if (folder.startsWith("/") && document.documentElement.dataset.os === "windows") {
    imp.error = __("{0} was started inside WSL, from {1}. Choose that folder below: in Windows it is under wsl.localhost.", project, folder);
    return render();
  }
  if (await isWorkspaceFolder(folder)) return openWorkspace(folder);
  if (imp !== state.imp) return;
  await inspectImport(folder, false, { project, files: files.map((f) => enRelative(f, folder)).filter(Boolean) });
}

// --- Ctrl+K and Shift Shift: a container, a project, or what to do ------------------------------------------------

async function enDo(action, id) {
  dk.busy[id] = true;
  paintDocker();
  await dkAction("DockerContainerAction", action, id);
  delete dk.busy[id];
  return dkPoll();
}

// What can be found: containers, projects, and, once something is typed, what can be done.
function enJumpItems(typed) {
  const list = (dk.containers || []).slice().sort((a, b) => (b.state === "running") - (a.state === "running") || enLabel(a).localeCompare(enLabel(b)));
  const items = list.map((c) => ({
    kind: "container", label: enLabel(c), dot: enMark(c), sub: [c.project, c.image].filter(Boolean).join(" · "), side: containerState(c).label,
    more: [c.name, c.project, c.image, ...(c.networks || []), ...(c.ports || []).map((p) => p.public || "")].join(" ").toLowerCase(), run: () => enOpen(c.id),
  }));
  for (const g of projectGroups(list)) {
    if (g.key) items.push({ kind: "project", label: g.key, dot: g.items.some((c) => c.state === "running") ? "docker" : "stopped", sub: g.items.map(enLabel).join(", "), side: __("project"), more: "", run: () => enOpenProject(g.key) });
  }
  if (!typed) return items;
  const add = (label, side, run) => items.push({ kind: "action", label, sub: "", side, more: "", run });
  for (const c of list) {
    const on = c.state === "running", n = enLabel(c);
    add(`${n}: ${__("Logs")}`, c.project, () => enOpen(c.id, "logs"));
    if (on) add(`${n}: ${__("Terminal")}`, c.project, () => enOpen(c.id, "terminal"));
    if (on && c.explorerType) add(`${n}: ${__("Open {0}", "datacc")}`, c.project, () => openTool(c.id, c.explorerType));
    if (on) add(`${n}: ${__("Restart")}`, c.project, () => enDo("restart", c.id));
    add(`${n}: ${on ? __("Stop") : __("Start")}`, c.project, () => enDo(on ? "stop" : c.state === "paused" ? "unpause" : "start", c.id));
  }
  for (const g of projectGroups(list)) if (g.key) add(`${g.key}: ${__("Logs together")}`, __("project"), () => enOpenProject(g.key, "logs"));
  for (const [k, t] of DK_TABS) add(`Docker: ${t}`, __("screen"), () => { dk.tab = k; state.view = "docker"; render(); });
  for (const a of gtActions()) if (!a.ws) add(a.label, a.hint, a.run);
  return items;
}

// The items typed matches, containers and projects before what can be done. Every word has to be there.
function enRank(items, typed) {
  const q = typed.trim().toLowerCase();
  if (!q) return items.map((it) => ({ ...it, hits: [] }));
  const out = [];
  items.forEach((it, i) => {
    const label = it.label.toLowerCase(), words = q.split(/\s+/);
    const at = label.indexOf(q);
    const s = at >= 0 ? (at === 0 ? 0 : 2) : words.every((w) => label.includes(w)) ? 3 : words.every((w) => (label + " " + it.more).includes(w)) ? 5 : -1;
    if (s >= 0) out.push({ ...it, s: s + (it.kind === "action" ? 10 : 0), i, hits: at >= 0 ? [...q].map((c, n) => at + n) : [] });
  });
  return out.sort((a, b) => a.s - b.s || a.i - b.i);
}

function enJump() {
  const key = kmShort("nav.services");
  const g = gtShell("services", `<div class="gt-head"><span class="gt-title">${__("Containers and actions")}</span><span class="gt-sub">${key}</span></div>
    <input type="text" class="gt-q" placeholder="${__("Name, image, port or network; or what to do: db terminal, api restart")}" spellcheck="false" autocomplete="off">
    <div class="gt-list"></div>`);
  const q = g.back.querySelector(".gt-q");
  const paint = () => {
    g.rows = enRank(enJumpItems(q.value.trim()), q.value).slice(0, 80);
    g.sel = 0;
    g.back.querySelector(".gt-list").innerHTML = g.rows.map((r, i) => `<div class="gt-row gt-svc ${i ? "" : "sel"}" data-i="${i}">
        ${r.dot ? `<span class="dot ${r.dot}"></span>` : `<span class="gt-ico">▸</span>`}
        <span class="gt-svc-main"><span class="gt-svc-top"><span class="gt-name">${gtMark(r.label, r.hits)}</span></span>${r.sub ? `<span class="gt-svc-facts">${esc(r.sub)}</span>` : ""}</span>
        <span class="gt-svc-side"><span class="gt-svc-st">${esc(r.side || "")}</span></span></div>`).join("")
      || `<div class="gt-empty">${__("Nothing found")}</div>`;
  };
  q.addEventListener("input", paint);
  paint();
  q.focus();
}

// --- input -----------------------------------------------------------------------------------------------------

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-en-open],[data-en-project],[data-en-tab],[data-en-net],[data-en-adopt]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.enOpen) return enOpen(d.enOpen);
  if (d.enProject) return enOpenProject(d.enProject);
  if (d.enTab) { EN.tabs[enKey()] = d.enTab; return enPaintPage(); }
  if (d.enAdopt) return enAdopt(d.enAdopt);
  if (d.enNet) {
    dk.net = dk.net === d.enNet ? "" : d.enNet;
    dk.tab = "containers";
    state.view = "docker";
    return render();
  }
});

// A right click on a container in the sidebar: its menu.
document.addEventListener("contextmenu", (ev) => {
  const el = ev.target.closest && ev.target.closest("[data-en-open]");
  const c = el && (dk.containers || []).find((x) => x.id === el.dataset.enOpen);
  if (!c) return;
  ev.preventDefault();
  dkMenu(el, containerMenuHTML(c), { x: ev.clientX, y: ev.clientY });
});
