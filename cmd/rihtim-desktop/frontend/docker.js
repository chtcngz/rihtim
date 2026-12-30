// The Docker screens: the whole engine, beyond the workspace — an overview with live CPU, memory and
// disk use, and the containers, images, volumes and networks with what can be done to them.
// Uses app.js's helpers ($, esc, api, state, toast, render); its own buttons carry data-dk-*.
"use strict";

const HISTORY = 60; // samples kept for the sparklines (one every 3 s: the last 3 minutes)

const dk = {
  tab: "overview",          // DK_TABS
  info: null, infoError: "",
  df: null, dfAt: 0,
  containers: null, error: "",
  stats: {},                // container id -> stat
  statsAt: 0,
  objects: null, objectsLoading: false, objectsError: "",
  engine: 0,                // counts the switches of engine: an answer of the one before is not shown
  networks: null,
  history: { cpu: [], mem: [] },
  health: null,             // {unhealthy, crashLoop, failed, oomKilled, totalAlerts}
  topDisk: [],              // [{id, name, project, size, writableSize, logSize, rootFsSize}]
  security: [],             // [{severity, category, containerId, containerName, project, detail, port}]
  logRotation: null,        // {configured, driver, maxSize, maxFile, unboundedContainers, warning}
  secOpen: false,
  busiestStack: "",         // "" = all, "__standalone__" = no project, else project name
  quickLinks: null,
  hostAddress: "localhost",
  brought: [], // a server's ports that answer on localhost here
  local: true,              // the engine is this computer's, its WSL included
  host: null, hostError: "", hostHistory: { cpu: [], mem: [], rx: [], tx: [] }, hostPolling: false,
  filters: {},              // tab -> its filter text: each tab keeps its own
  show: { containers: "all", images: "all", volumes: "all" },
  net: "",                  // Containers: only those on this network ("": all)
  collapsed: {},            // compose project -> true
  busy: {},                 // id -> true while an action runs
  polling: false,
  modal: null,              // {kind, id, name, text, loading}; kind logs: dk.log's dialog
  log: null,                // the log in the dialog (a log view, app.js): a container's or a project's
  logSeq: 0,
  files: null,              // the files of a container in the dialog (cfiles.js)
  domains: [],              // [{host, id, name, project, service, port, target, https, direct}]: the running containers' names
  domainsDirect: false,     // a port that is not published gets a name too
  dom: null,                // the local domains' proxy: {on, port, listening, error}
  imageMeta: {},            // image ref -> {id, created, repoDigests, error}: the containers' images
  imageMetaLoading: false,
  updates: {},              // image ref -> {newer, built, local, remote, checked, error}: the registries' answers
  updatesChecking: false,
  detail: null,             // the container in the detail dialog: {id, tab, inspect, loading, error, reveal}
};

// --- formatting ------------------------------------------------------------------------------------

function bytes(n) {
  if (!n) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1000 && i < u.length - 1) { n /= 1000; i++; }
  return `${n >= 100 || i === 0 ? Math.round(n) : n.toFixed(1)} ${u[i]}`;
}
const pct = (x) => `${x >= 10 ? Math.round(x) : x.toFixed(1)}%`;
const shortId = (id) => String(id || "").replace(/^sha256:/, "").slice(0, 12);
const imageName = (im) => im.dangling ? "<none>" : `${im.repository}:${im.tag}`;

function sparkline(values, max, cls) {
  if (values.length < 2) return `<svg class="spark ${cls}" viewBox="0 0 120 36" preserveAspectRatio="none"></svg>`;
  const top = Math.max(max || 0, ...values, 1e-9);
  const step = 120 / (HISTORY - 1);
  const x0 = 120 - (values.length - 1) * step;
  const pts = values.map((v, i) => `${(x0 + i * step).toFixed(1)},${(34 - (v / top) * 32).toFixed(1)}`);
  return `<svg class="spark ${cls}" viewBox="0 0 120 36" preserveAspectRatio="none">
    <polygon points="${x0.toFixed(1)},36 ${pts.join(" ")} 120,36" class="area"/>
    <polyline points="${pts.join(" ")}" class="line"/></svg>`;
}

function meter(value, max, cls = "") {
  const w = max > 0 ? Math.min(100, (value / max) * 100) : 0;
  return `<div class="meter ${cls}"><span style="width:${w.toFixed(1)}%"></span></div>`;
}

// --- loading ------------------------------------------------------------------------------------------

async function dkLoadInfo() {
  try { dk.info = await api().DockerInfo(); dk.infoError = ""; } catch (e) { dk.infoError = String(e); }
}

async function dkLoadDf(force) {
  if (!force && dk.df && Date.now() - dk.dfAt < 30000) return;
  dk.dfAt = Date.now();
  const engine = dk.engine;
  try { const df = await api().DockerDiskUsage(); if (engine === dk.engine) dk.df = df || []; } catch (e) { /* the overview says Docker is down */ }
}

function dkLoadObjects() {
  if (!dk.objectsLoading) dk.objectsLoad = dkReadObjects();
  return dk.objectsLoad;
}

async function dkReadObjects() {
  dk.objectsLoading = true;
  paintDocker();
  const engine = dk.engine;
  let got = null, failed = "";
  try { got = await api().DockerObjects(); } catch (e) { failed = String(e); }
  if (engine !== dk.engine) return;
  if (!failed) dk.objects = got;
  dk.objectsError = failed;
  dk.objectsLoading = false;
  paintDocker();
}

async function dkLoadNetworks() {
  const engine = dk.engine;
  try { const got = await api().DockerNetworks(); if (engine === dk.engine) dk.networks = got || []; } catch (e) { if (engine === dk.engine) dk.error = String(e); }
  paintDocker();
}

async function dkLoadDomains() {
  try { dk.dom = await api().DomainsState(); } catch (e) { dk.dom = null; }
}

// The link to a container's name: through the proxy, on its port.
function domainURL(host) {
  const p = dk.dom ? dk.dom.port : 80;
  return `http://${host}${p === 80 ? "" : ":" + p}/`;
}

async function dkLoadQuickLinks() {
  try { dk.quickLinks = (await api().DockerQuickLinks()) || []; } catch (e) { dk.quickLinks = []; }
  if (state.view === "docker" && dk.tab === "overview") paintDocker();
}

// The settings are not painted with every pass, as somebody may be typing there: only when what they
// say of the log rotation is no longer so.
function dkSetLogRotation(rot) {
  const said = (r) => (r ? `${r.configured} ${r.warning || ""}` : ""), was = said(dk.logRotation);
  dk.logRotation = rot;
  const inner = $("#dk-inner");
  if (said(rot) !== was && dk.tab === "settings" && inner && !inner.contains(document.activeElement)) paintSettings();
}

// A Docker too busy to answer in time still has its containers; its failed pass brings an empty list.
const dkTimedOut = (e) => /deadline exceeded|timed? ?out/i.test(e || "");

function applyDockerSnapshot(snap) {
  if (!snap) return;
  if (dkTimedOut(snap.error) && !(snap.containers || []).length) snap = { ...snap, containers: null, stats: null };
  // Hidden in the tray the collector skips stats; keep the last ones rather than blanking them.
  if (snap.statsPaused) snap = { ...snap, stats: null, historyCpu: null, historyMem: null };
  if (snap.info) { dk.info = snap.info; dk.infoError = ""; }
  if (snap.error) dk.error = snap.error;
  else if (snap.containers) dk.error = "";
  if (snap.containers) dk.containers = snap.containers;
  if (snap.stats) {
    const m = {};
    for (const s of snap.stats) m[s.id] = s;
    dk.stats = m;
  }
  if (snap.diskUsage && snap.diskUsage.length) {
    dk.df = snap.diskUsage;
    dk.dfAt = Date.now();
  }
  if (snap.historyCpu) dk.history.cpu = snap.historyCpu.slice();
  if (snap.historyMem) dk.history.mem = snap.historyMem.slice();
  if (snap.health) dk.health = snap.health;
  if (snap.topDisk) dk.topDisk = snap.topDisk;
  if (snap.security) dk.security = snap.security;
  if (snap.logRotation) dkSetLogRotation(snap.logRotation);
  if (snap.hostAddress) dk.hostAddress = snap.hostAddress;
  dk.brought = snap.brought || [];
  if (snap.local !== undefined) dk.local = snap.local;
  if (snap.domains) { dk.domains = snap.domains; dk.domainsDirect = !!snap.domainsDirect; }
  if (typeof paintContextSwitcher === "function") paintContextSwitcher();
  if (snap.containers) headerFollowsDocker();
  paintDocker(true);
}

// A service's page takes its datacc button and its restart count from this list, which can come after
// the page was painted.
let headerFrom = "";
function headerFollowsDocker() {
  const s = state.view === "service" && svc(state.selected);
  if (!s) return;
  const c = dockerContainerOf(s), now = JSON.stringify([s.name, c && [c.id, c.state, c.explorerType, c.restartCount]]);
  if (now === headerFrom) return;
  headerFrom = now;
  refreshService();
}

async function dkPoll() {
  if ((state.view !== "docker" && !(typeof enShown === "function" && enShown())) || dk.polling) return;
  dk.polling = true;
  try {
    const snap = await api().DockerSnapshot();
    applyDockerSnapshot(snap);
    if (dk.tab === "overview") await dkLoadQuickLinks();
    if (dk.tab === "computer") await dkLoadHost();
  } catch (e) {
    dk.error = String(e);
  }
  dk.polling = false;
  paintDocker();
}

setInterval(() => {
  if (state.view !== "docker" || state.hidden) return;
  if (dk.tab === "computer") dkLoadHost().then(paintDocker);
  else if (dk.tab === "overview") dkLoadQuickLinks();
}, 4000);

// --- the view ----------------------------------------------------------------------------------------

const DK_TABS = [["overview", __("Overview")], ["computer", __("This computer")], ["containers", __("Containers")], ["images", __("Images")], ["volumes", __("Volumes")], ["networks", __("Networks")], ["search", __("Search")], ["builds", __("Builds")], ["terminal", __("Terminal")], ["settings", __("Settings")]];

function renderDocker(main) {
  main.innerHTML = `<div class="head">
      <div class="title-row"><h1>${__("Docker Engine")}</h1>
        <div class="ctx-slot" id="dk-sub">${typeof contextSwitcherHTML === "function" ? contextSwitcherHTML() : (dk.info ? `${__("{0} · Engine {1}", esc(dk.info.os), esc(dk.info.version))}` : __("The whole engine, every project"))}</div>
        <span class="spacer"></span>
        <div class="ctx-slot" id="dk-account"></div>
        <button class="btn" data-dk-refresh title="${__("Read everything again")}">${IC.restart}${__("Refresh")}</button>
      </div>
    </div>
    <div class="tabs">${DK_TABS.map(([k, t]) => `<button class="tab ${dk.tab === k ? "active" : ""}" data-dk-tab="${k}">${t}<span class="tab-count" id="dk-count-${k}"></span></button>`).join("")}</div>
    <div id="dk-toolbar"></div>
    <div class="body">${dk.tab === "terminal" ? terminalBodyHTML() : `<div class="scroll dk-scroll" id="dk-body"><div id="dk-inner"></div></div>`}</div>`;
  renderToolbar();
  if (dk.tab === "terminal") renderTerminalTab();
  if (dk.tab === "settings") { paintSettings(); dsLoad(); }
  if (dk.tab === "search") paintSearch();
  accountLoad();
  if (dk.tab === "builds") { paintBuilds(); bdLoad(); }
  paintDocker();
  if (typeof ctxLoad === "function") ctxLoad();
  if (!dk.notes) dkLoadNotes().then(() => paintDocker());
  if (!dk.dom) dkLoadDomains().then(() => paintDocker());
  if (!dk.info) dkLoadInfo().then(() => { if (typeof paintContextSwitcher === "function") paintContextSwitcher(); paintDocker(); bdAhead(); });
  else bdAhead();
  if (dk.tab === "overview") { dkLoadDf(true).then(paintDocker); dkLoadQuickLinks(); }
  if ((dk.tab === "images" || dk.tab === "volumes") && !dk.objects) dkLoadObjects();
  if (dk.tab === "networks" && !dk.networks) dkLoadNetworks();
  if (dk.tab === "computer" && !dk.host) dkLoadHost().then(paintDocker);
  dkPoll();
}

function renderToolbar() {
  const bar = $("#dk-toolbar");
  if (!bar) return;
  const search = `<input type="search" id="dk-filter" placeholder="${__("Filter…")}" value="${esc(dkFilter())}">`;
  const seg = (kind, opts) => `<div class="seg">${opts.map(([k, t]) => `<button class="${dk.show[kind] === k ? "on" : ""}" data-dk-show="${kind}:${k}">${t}</button>`).join("")}</div>`;
  let html = "";
  if (dk.tab === "containers") {
    html = `${search}${seg("containers", [["all", __("All")], ["running", __("Running")], ["paused", __("Paused")], ["stopped", __("Stopped")]])}${netSelectHTML()}<span class="spacer"></span>
      <span class="dim small" id="dk-summary"></span>
      <button class="btn icon" data-dk-updates ${dk.updatesChecking ? "disabled" : ""} aria-label="${__("Check for updates")}" title="${dk.updatesChecking ? __("Checking…") : `${__("Check for updates")}: ${__("Ask the registries whether the containers' image tags have newer images. Nothing is pulled.")}`}">${dk.updatesChecking ? `<span class="spinner"></span>` : IC.update}</button>
      <button class="btn" data-mk-run="">${IC.plus}${__("Run…")}</button>
      <button class="btn icon" data-mk-tools="containers" aria-haspopup="menu" title="${__("Remove the stopped ones")}" aria-label="${__("Remove the stopped ones")}">${IC.more}</button>`;
  } else if (dk.tab === "images") {
    html = `${search}${seg("images", [["all", __("All")], ["used", __("In use")], ["unused", __("Unused")], ["dangling", __("Dangling")]])}<span class="spacer"></span>
      <span class="dim small" id="dk-summary"></span>
      <button class="btn" data-dk-tab="search" title="${__("Search Docker Hub and other registries")}">${IC.search}${__("Search…")}</button>
      <button class="btn icon" data-mk-tools="images" aria-haspopup="menu" title="${__("Load from a file, remove the unused ones")}" aria-label="${__("Load from a file, remove the unused ones")}">${IC.more}</button>`;
  } else if (dk.tab === "volumes") {
    html = `${search}${seg("volumes", [["all", __("All")], ["used", __("In use")], ["unused", __("Unused")], ["anonymous", __("Anonymous")]])}<span class="spacer"></span>
      <span class="dim small" id="dk-summary"></span>
      <button class="btn" data-mk-volume>${IC.plus}${__("New volume…")}</button>
      <button class="btn icon" data-mk-tools="volumes" aria-haspopup="menu" title="${__("Backup schedules, remove the unused ones")}" aria-label="${__("Backup schedules, remove the unused ones")}">${IC.more}</button>`;
  } else if (dk.tab === "networks") {
    html = `${search}<span class="spacer"></span><span class="dim small" id="dk-summary"></span>
      <button class="btn" data-mk-network>${IC.plus}${__("New network…")}</button>
      <button class="btn icon" data-mk-tools="networks" aria-haspopup="menu" title="${__("Remove the unused ones")}" aria-label="${__("Remove the unused ones")}">${IC.more}</button>`;
  } else if (dk.tab === "builds") {
    html = `${search}<span class="spacer"></span><button class="btn" data-bd-new>${IC.plus}${__("New builder…")}</button>
      <button class="btn icon" data-mk-tools="builds" aria-haspopup="menu" title="${__("Clear the build cache")}" aria-label="${__("Clear the build cache")}">${IC.more}</button>`;
  } else if (dk.tab === "settings") {
    html = settingsToolbarHTML();
  }
  bar.className = html ? "toolbar" : "";
  bar.innerHTML = html;
}

function paintDocker(fromPush = false) {
  if (typeof enPaint === "function") enPaint();
  if (state.view !== "docker") return;
  const inner = $("#dk-inner");
  const counts = {
    // A one-shot job that finished (exited 0) is not one that should run: left out of the count.
    containers: dk.containers ? `${dk.containers.filter((c) => c.state === "running").length}/${dk.containers.filter((c) => containerState(c).cls !== "done").length}` : "",
    images: dk.objects ? dk.objects.images.length : "",
    volumes: dk.objects ? dk.objects.volumes.length : "",
    networks: dk.networks ? dk.networks.length : "",
    terminal: T.sessions.length || "",
  };
  for (const [k, v] of Object.entries(counts)) { const el = $(`#dk-count-${k}`); if (el) el.textContent = v === "" ? "" : ` ${v}`; }
  if (dk.tab === "terminal") {
    // Repainted only when the running containers change: an open menu would close.
    const sig = runningContainers().map((c) => c.id).join();
    if (sig !== dk.termSig) {
      dk.termSig = sig;
      paintTermChrome();
      if (!activeSession()) renderTerminalTab();
    }
    return;
  }
  // Painted by themselves, when their data changes: forms, and what the engine's state says nothing of.
  if (!inner || dk.tab === "settings" || dk.tab === "search") return;
  if (dk.tab === "builds") return fromPush ? undefined : paintBuilds();
  if (fromPush && dk.tab === "overview" && inner.querySelector(".busiest-table tbody tr:hover")) {
    dk.pendingRepaint = true;
    return;
  }
  // A dialog covers the tab: a push leaves the tab as it is until the dialog closes (closeModalDk),
  // rather than building and comparing the whole table every few seconds under a log that streams.
  if (fromPush && dk.modal) {
    dk.pendingRepaint = true;
    if (dk.modal.kind === "detail") paintModalDk();
    return;
  }
  dk.pendingRepaint = false;
  const html = {
    overview: overviewHTML, computer: computerHTML, containers: containersHTML, images: imagesHTML, volumes: volumesHTML, networks: networksHTML,
  }[dk.tab]();
  // Only what changed is touched: a selection in the table, a hovered row and the scroll stay. The
  // dialogs for logs, inspect and files are not painted here: they paint themselves when their own
  // data changes, so a push every few seconds does not move their scroll, their focus or the text
  // being typed in them. A container's details show its live state and stats; that dialog repaints
  // only when what it shows changed (its signature).
  // The same HTML as last time (nothing shown changed): no walk of the whole tree to find that out.
  if (inner._painted !== html) {
    morphHTML(inner, html);
    inner._painted = html;
  }
  if (dk.modal && dk.modal.kind === "detail") paintModalDk();
}

// morphHTML makes el's children those of html, keeping every node that is already the same: a node
// whose tag differs is replaced, the others get their attributes and text set and are walked down.
function morphHTML(el, html) {
  const next = document.createElement(el.tagName);
  next.innerHTML = html;
  morphChildren(el, next);
}

function morphChildren(cur, next) {
  const want = Array.from(next.childNodes);
  for (let i = 0; i < want.length; i++) {
    const n = want[i], c = cur.childNodes[i];
    if (!c) { cur.appendChild(n); continue; }
    if (c.nodeType !== n.nodeType || c.nodeName !== n.nodeName) { cur.replaceChild(n, c); continue; }
    if (n.nodeType === Node.ELEMENT_NODE) {
      morphAttrs(c, n);
      morphChildren(c, n);
    } else if (c.nodeValue !== n.nodeValue) c.nodeValue = n.nodeValue;
  }
  while (cur.childNodes.length > want.length) cur.removeChild(cur.lastChild);
}

function morphAttrs(c, n) {
  for (const a of Array.from(c.attributes)) if (!n.hasAttribute(a.name)) c.removeAttribute(a.name);
  for (const a of Array.from(n.attributes)) if (c.getAttribute(a.name) !== a.value) c.setAttribute(a.name, a.value);
}

// --- this computer --------------------------------------------------------------------------------------

async function dkLoadHost() {
  if (dk.hostPolling) return;
  dk.hostPolling = true;
  try {
    const h = await api().HostSnapshot(true);
    dk.host = h; dk.hostError = "";
    const hh = dk.hostHistory;
    hh.cpu.push(h.cpu); hh.mem.push(h.memUsed); hh.rx.push(h.netRx); hh.tx.push(h.netTx);
    for (const k of Object.keys(hh)) if (hh[k].length > HISTORY) hh[k].shift();
  } catch (e) { dk.hostError = String(e); }
  dk.hostPolling = false;
}

function uptime(sec) {
  const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  return d ? `${d} d ${h} h` : h ? `${__("{0} h {1} min", h, m)}` : `${__("{0} min", m)}`;
}

const rate = (b) => `${bytes(b)}/s`;

function computerHTML() {
  const h = dk.host;
  if (!h) return dk.hostError ? `<div class="note error">${esc(dk.hostError)}</div>` : `<div class="note">${__("Measuring this computer…")}</div>`;
  const hh = dk.hostHistory;
  const memPct = h.memTotal ? h.memUsed / h.memTotal * 100 : 0;
  const tiles = `<div class="tiles">
    <div class="tile"><div class="tl">${__("CPU")}</div><div class="tv">${pct(h.cpu)}</div>
      <div class="ts" title="${esc(h.info.cpuModel)}">${__("{0} cores · {1} threads", h.info.cores, h.info.threads)}</div>${sparkline(hh.cpu, 100, "cpu")}</div>
    <div class="tile"><div class="tl">${__("Memory")}</div><div class="tv">${bytes(h.memUsed)}</div>
      <div class="ts">${__("of {0} · {1}", bytes(h.memTotal), pct(memPct))}${h.swapTotal ? ` ${__("· swap {0}", bytes(h.swapUsed))}` : ""}</div>
      ${meter(h.memUsed, h.memTotal, memPct > 85 ? "hot" : "")}${sparkline(hh.mem, h.memTotal, "mem")}</div>
    <div class="tile"><div class="tl">${__("Network")}</div><div class="tv small-tv">↓ ${rate(h.netRx)}</div>
      <div class="ts">↑ ${rate(h.netTx)}</div>${sparkline(hh.rx, 0, "net")}</div>
    <div class="tile"><div class="tl">${__("Up for")}</div><div class="tv small-tv">${uptime(h.info.uptime)}</div>
      <div class="ts">${esc(h.info.name)}</div><div class="ts">${esc(h.info.platform)}</div></div>
  </div>`;

  const cores = `<div class="card"><h2>${__("Cores")} <span class="hint">${esc(h.info.cpuModel)}</span></h2>
    <div class="cores">${(h.perCore || []).map((c, i) => `<div class="core" title="${__("Thread {0}: {1}", i, pct(c))}"><span style="height:${Math.max(2, c).toFixed(0)}%" class="${c > 85 ? "hot" : ""}"></span></div>`).join("")}</div></div>`;

  const disks = `<div class="card"><h2>${__("Drives")} <button class="btn card-btn" data-health-settings title="${__("When drives and Docker warn")}">${__("⚙ Warnings")}</button></h2>
    ${(h.disks || []).map((d) => {
      const lvl = driveLevel(d);
      const images = (h.docker || []).filter((x) => x.mount === d.mount);
      return `<div class="drive ${lvl}">
        <div class="row" style="flex-wrap:nowrap"><b class="mono">${esc(d.mount)}</b><span class="dim small">${esc(d.fs)}${d.system ? __(" · system") : ""}${d.dockerData ? ` ${__("· Docker's data:")} <span class="mono">${esc(d.dockerRoot)}</span>` : ""}</span>
          <span class="spacer" style="flex:1"></span><span class="small"><b>${bytes(d.free)}</b> <span class="dim">${__("free of {0}", bytes(d.total))}</span></span></div>
        <div class="drive-bar"><span style="width:${d.usage.toFixed(1)}%"></span>${(() => {
          // Docker's images, drawn inside the used part, at its end.
          const w = Math.min(d.usage, images.reduce((a, x) => a + x.size, 0) / d.total * 100);
          return w > 0 ? `<i style="left:${(d.usage - w).toFixed(2)}%;width:${Math.max(w, 0.6).toFixed(2)}%" title="Docker's disk images: ${bytes(images.reduce((a, x) => a + x.size, 0))}"></i>` : "";
        })()}</div>
        ${images.length ? `<div class="small dim"><span class="swatch-docker"></span>${__("Docker Desktop's disk image{0}: <b>{1}</b> — it grows as images and volumes do, and does not shrink by itself.", images.length > 1 ? "s" : "", bytes(images.reduce((a, x) => a + x.size, 0)))}</div>` : ""}
      </div>`;
    }).join("")}</div>`;

  const maxMem = Math.max(1, ...(h.processes || []).map((p) => p.memory));
  const procs = `<div class="card"><h2>${__("Using the most memory <span class=\"hint\">CPU since the last look</span>")}</h2>
    <table class="grid"><tr><th>${__("Process")}</th><th>${__("PID")}</th><th style="width:40%">${__("Memory")}</th><th>${__("CPU")}</th></tr>
    ${(h.processes || []).map((p) => `<tr><td>${esc(p.name)}</td><td class="mono dim">${p.pid}</td>
      <td><div class="row" style="flex-wrap:nowrap">${meter(p.memory, maxMem)}<span class="mono">${bytes(p.memory)}</span></div></td>
      <td class="mono ${p.cpu > 50 ? "warn-text" : ""}">${pct(p.cpu)}</td></tr>`).join("")}</table></div>`;

  return `${tiles}<div class="dk-grid">${disks}${cores}</div>${procs}`;
}

function down() {
  const e = dk.error || dk.infoError;
  const own = typeof oeHTML === "function" ? oeHTML(e) : "";
  if (own) return own;
  return e ? `<div class="note error">${__("Docker does not answer: {0}", esc(e))}</div>` : "";
}

// --- overview ---------------------------------------------------------------------------------------

// The alarm strip (alarmStripHTML) and Quick Links (quickLinksHTML) are in dkoverview.js.

function overviewHTML() {
  const off = down();
  if (off.includes("data-oe=")) return off; // no Docker: no empty tiles below it
  const info = dk.info;
  const stats = Object.values(dk.stats);
  const cpus = info ? info.cpus : 0;
  const cpuNow = dk.history.cpu.length ? dk.history.cpu[dk.history.cpu.length - 1] : 0;
  const memNow = stats.reduce((a, s) => a + s.memory, 0);
  const memTotal = info ? info.memory : 0;
  const cs = dk.containers || [];
  const running = cs.filter((c) => c.state === "running").length;
  const paused = cs.filter((c) => c.state === "paused").length;
  const df = dk.df || [];
  const diskTotal = df.reduce((a, u) => a + u.size, 0);
  const reclaim = df.reduce((a, u) => a + u.reclaimable, 0);
  const netRx = stats.reduce((a, s) => a + s.netRx, 0), netTx = stats.reduce((a, s) => a + s.netTx, 0);

  const alertChips = alarmChipsHTML();

  const tiles = `<div class="tiles">
    <div class="tile"><div class="tl">${__("CPU")}</div><div class="tv">${pct(cpuNow)}</div>
      <div class="ts">${__("of {0} cores · {1} of one core", cpus || "?", pct(cpuNow * (cpus || 1)))}</div>${sparkline(dk.history.cpu, 10, "cpu")}</div>
    <div class="tile"><div class="tl">${__("Memory")}</div><div class="tv">${bytes(memNow)}</div>
      <div class="ts">${__("of {0} given to Docker", bytes(memTotal))}</div>${meter(memNow, memTotal, memNow / (memTotal || 1) > .85 ? "hot" : "")}${sparkline(dk.history.mem, memTotal, "mem")}</div>
    <div class="tile"><div class="tl">${__("Containers")}</div><div class="tv">${running}<span class="tu"> ${__("running")}</span></div>
      <div class="ts">${__("{0} in all · {1} stopped", cs.length, cs.length - running - paused)}${paused ? ` ${__("· {0} paused", paused)}` : ""}</div>
      <div class="ts">${__("Network ↓ {0} ↑ {1}", bytes(netRx), bytes(netTx))}</div>
      ${alertChips ? `<div class="tile-alerts">${alertChips}</div>` : (running ? `<div class="tile-alerts"><span class="tile-pill ok">${__("Healthy")}</span></div>` : "")}</div>
    <div class="tile"><div class="tl">${__("Disk")}</div><div class="tv">${dk.df ? bytes(diskTotal) : "…"}</div>
      <div class="ts">${dk.df ? `${__("{0} can be freed", bytes(reclaim))}` : __("Measuring…")}</div>
      ${dk.df ? meter(diskTotal - reclaim, diskTotal, "disk") : ""}
      <button class="link small" data-dk-prune="system" ${dk.df ? "" : "disabled"} title="${__("Stopped containers, unused networks, dangling images and the build cache")}">${__("Clean up…")}</button></div>
  </div>`;

  const kinds = { Images: ["images", __("Remove unused…"), "images-all"], Containers: ["containers", __("Remove stopped"), "containers"], "Local Volumes": ["volumes", __("Remove unused"), "volumes"], "Build Cache": [null, __("Clear"), "build-cache"] };
  const maxSize = Math.max(1, ...df.map((u) => u.size));
  const topDisk = dk.topDisk || [];
  const topDiskMax = Math.max(1, ...topDisk.map((d) => d.size || d.rootFsSize || 1));
  const topConsumersHTML = topDisk.length ? `<div class="top-consumers">
    <div class="tc-head"><span>${__("Top container / log consumers")}</span><span class="dim small">${__("Writable layer + logs")}</span></div>
    ${topDisk.map((d) => {
      const shown = d.size || d.rootFsSize || 0;
      return `<div class="tc-row">
        <button class="link tc-name" data-dk-logs="${esc(d.id)}" data-name="${esc(d.name)}" title="${__("Open container logs")}">${esc(d.name)}</button>
        ${d.project ? `<span class="tag">${esc(d.project)}</span>` : `<span></span>`}
        <div class="tc-bar">${meter(shown, topDiskMax, d.logSize > 50e6 ? "hot" : "")}</div>
        <span class="mono small dim" title="Writable: ${bytes(d.writableSize)} · Log: ${bytes(d.logSize)}">${__("RW {0} · Log {1}", bytes(d.writableSize), bytes(d.logSize))}</span>
        <b class="mono small">${bytes(shown)}</b>
      </div>`;
    }).join("")}
  </div>` : "";

  const disk = `<div class="card"><h2>${__("Disk use <span class=\"hint\">docker system df · {0} in {1}</span>", dk.info ? esc(dk.info.driver) : "", dk.info ? esc(dk.info.rootDir) : "")}<button class="btn card-btn" data-health-settings title="${__("When drives and Docker warn")}">${__("⚙ Warnings")}</button></h2>
    ${dk.df ? `<table class="grid dk-disk">
      <tr><th>${__("What")}</th><th>${__("Count")}</th><th>${__("In use")}</th><th style="width:32%">${__("Size")}</th><th>${__("Freeable")}</th><th></th></tr>
      ${df.map((u) => {
        const [tab, label, prune] = kinds[u.type] || [];
        return `<tr><td>${tab ? `<button class="link" data-dk-tab="${tab}">${esc(__(u.type))}</button>` : esc(__(u.type))}</td>
          <td>${u.count}</td><td>${u.active}</td>
          <td><div class="row" style="flex-wrap:nowrap"><div class="stack-bar"><span class="used" style="width:${((u.size - u.reclaimable) / maxSize * 100).toFixed(1)}%"></span><span class="free" style="width:${(u.reclaimable / maxSize * 100).toFixed(1)}%"></span></div><b>${bytes(u.size)}</b></div></td>
          <td class="${u.reclaimable > 1e9 ? "warn-text" : "dim"}">${bytes(u.reclaimable)}</td>
          <td style="text-align:right">${prune && u.reclaimable > 0 ? `<button class="btn small-btn danger" data-dk-prune="${prune}" title="${label}">${tab ? __("Remove…") : label}</button>` : ""}</td></tr>`;
      }).join("")}</table>
      <div class="legend"><span><i class="used"></i>${__("in use")}</span><span><i class="free"></i>${__("can be freed")}</span></div>
      ${topConsumersHTML}` : `<div class="note">${__("Measuring…")}</div>`}</div>`;

  const rot = dk.logRotation;
  const rotWarn = rot && !rot.configured ? `<div class="note warn small" style="margin:10px 0 0">
    <b>${__("Log rotation missing:")}</b> ${esc(rot.warning)}
    <button class="link small" data-dk-tab="settings" style="margin-left:6px">${__("Configure in Settings →")}</button>
  </div>` : "";
  const sec = dk.security || [];
  const secHigh = sec.filter((f) => f.severity === "high").length;
  const secWarn = sec.filter((f) => f.severity === "warn").length;
  const secHTML = sec.length ? `<div class="sec-findings">
    <button class="sec-toggle" data-dk-sec-toggle>
      <span class="hi-icon ${secHigh ? "bad" : ""}">!</span>
      <span>${__("Security audit:")} ${secHigh ? `<b class="bad-text">${__("{0} high", secHigh)}</b>` : ""}${secHigh && secWarn ? " · " : ""}${secWarn ? `<b class="warn-text">${__("{0} warn", secWarn)}</b>` : ""}</span>
      <span class="spacer"></span>
      <span class="dim small">${dk.secOpen ? __("Hide ▾") : __("Details ▸")}</span>
    </button>
    ${dk.secOpen ? `<div class="sec-list">${sec.slice(0, 12).map((f) => `<div class="sec-row">
      <span class="sec-sev ${esc(f.severity)}">${esc(f.severity)}</span>
      <button class="link small" data-dk-inspect="container" data-id="${esc(f.containerId)}" data-name="${esc(f.containerName)}">${esc(f.containerName)}</button>
      <span class="small dim">${esc(f.detail)}</span>
    </div>`).join("")}${sec.length > 12 ? `<div class="dim small" style="padding-top:4px">${__("+{0} more…", sec.length - 12)}</div>` : ""}</div>` : ""}
  </div>` : "";

  const engine = info ? `<div class="card"><h2>${__("Engine")}</h2><dl class="kv">
      <dt>${__("Version")}</dt><dd>${esc(info.version)}</dd>
      <dt>${__("System")}</dt><dd>${esc(info.os)} (${esc(info.osType)}/${esc(info.arch)})</dd>
      <dt>${__("Kernel")}</dt><dd class="mono">${esc(info.kernel)}</dd>
      <dt>${__("CPUs")}</dt><dd>${info.cpus}</dd>
      <dt>${__("Memory")}</dt><dd>${bytes(info.memory)}</dd>
      <dt>${__("Images")}</dt><dd>${info.images}</dd>
      <dt>${__("Storage")}</dt><dd>${esc(info.driver)}</dd>
      <dt>${__("Host name")}</dt><dd>${esc(info.name)}</dd>
    </dl>${(info.warnings || []).length ? `<div class="note warn small" style="margin:10px 0 0">${info.warnings.map(esc).join("<br>")}</div>` : ""}${rotWarn}${secHTML}</div>` : `<div class="card"><h2>${__("Engine")}</h2><div class="note">${__("Asking Docker…")}</div></div>`;

  const byName = {};
  for (const c of cs) byName[c.id] = c;
  const stackProjects = [...new Set(cs.filter((c) => c.state === "running" && c.project).map((c) => c.project))].sort();
  const hasStandalone = cs.some((c) => c.state === "running" && !c.project);
  if (dk.busiestStack && dk.busiestStack !== "__standalone__" && !stackProjects.includes(dk.busiestStack)) {
    dk.busiestStack = "";
  }
  const filteredStats = stats.filter((s) => {
    if (!dk.busiestStack) return true;
    const c = byName[s.id];
    const proj = (c && c.project) || "";
    return dk.busiestStack === "__standalone__" ? !proj : proj === dk.busiestStack;
  });
  const top = filteredStats.slice().sort((a, b) => (b.cpu - a.cpu) || (b.memory - a.memory)).slice(0, 8);
  const maxMem = Math.max(1, ...top.map((s) => s.memory));
  const stackChips = (stackProjects.length || (hasStandalone && stackProjects.length))
    ? `<div class="stack-chips">
        <button class="chip ${dk.busiestStack === "" ? "on" : ""}" data-dk-bstack="">${__("All")}</button>
        ${stackProjects.map((p) => `<button class="chip ${dk.busiestStack === p ? "on" : ""}" data-dk-bstack="${esc(p)}">${esc(p)}</button>`).join("")}
        ${hasStandalone ? `<button class="chip ${dk.busiestStack === "__standalone__" ? "on" : ""}" data-dk-bstack="__standalone__">${__("Standalone")}</button>` : ""}
      </div>` : "";
  const busiest = `<div class="card busiest-card">
    <div class="busiest-head">
      <h2 style="margin:0">${__("Busiest containers <span class=\"hint\">by CPU, live</span>")}</h2>
      ${stackChips}
    </div>
    ${top.length ? `<table class="grid busiest-table"><thead><tr><th>${__("Container")}</th><th>${__("CPU")}</th><th style="width:26%">${__("Memory")}</th><th>${__("Network ↓/↑")}</th><th>${__("Disk r/w")}</th><th>${__("PIDs")}</th><th style="width:94px"></th></tr></thead><tbody>
      ${top.map((s) => {
        const c = byName[s.id];
        const b = dk.busy[s.id];
        const disp = (c && c.service) || s.name;
        return `<tr><td><button class="link" data-dk-goto="${esc(s.name)}">${esc(s.name)}</button>${c && c.project ? ` <span class="tag">${esc(c.project)}</span>` : ""}</td>
          <td class="mono ${s.cpu > 80 ? "warn-text" : ""}">${pct(s.cpu)}</td>
          <td><div class="row" style="flex-wrap:nowrap">${meter(s.memory, maxMem)}<span class="mono">${bytes(s.memory)}</span></div></td>
          <td class="mono dim">${bytes(s.netRx)} / ${bytes(s.netTx)}</td>
          <td class="mono dim">${bytes(s.blockRead)} / ${bytes(s.blockWrite)}</td>
          <td class="mono dim">${s.pids}</td>
          <td class="acts">${b ? `<span class="spin">●</span>` : `<span class="row-acts">
            <button class="icon-btn" data-dk-logs="${esc(s.id)}" data-name="${esc(s.name)}" title="${__("Logs")}">${IC.logs}</button>
            <button class="icon-btn term-btn" data-term-open="${esc(s.id)}" data-name="${esc(disp)}" title="${__("Terminal (exec)")}">${IC.terminal}</button>
            <button class="icon-btn" data-dk-act="restart" data-id="${esc(s.id)}" title="${__("Restart")}">${IC.restart}</button>
          </span>`}</td></tr>`;
      }).join("")}</tbody></table>` : `<div class="note">${dk.containers ? (dk.busiestStack ? __("No running container in this stack.") : __("No container is running.")) : __("Measuring…")}</div>`}</div>`;

  return `${off}${dockerNotesHTML()}${alarmStripHTML()}${tiles}${quickLinksHTML()}<div class="dk-grid">${disk}${engine}</div>${busiest}`;
}

// --- containers --------------------------------------------------------------------------------------

// The filter of the tab on screen: each tab has its own, so a container's name typed on Containers
// does not empty Volumes.
function dkFilter() { return dk.filters[dk.tab] || ""; }

function matches(...fields) {
  const f = dkFilter().trim().toLowerCase();
  return !f || fields.some((x) => String(x || "").toLowerCase().includes(f));
}

// Where a published port answers: a server's own address, or here when Rıhtım brought it.
const portHost = (port) => dk.brought.includes(Number(port)) ? "localhost" : dk.hostAddress || "localhost";

// A running container's published ports open in the browser; a stopped one's are only shown, since
// nothing answers on them.
function portLinks(c) {
  const on = c.state === "running";
  return (c.ports || []).filter((p) => p.public).map((p) => p.protocol === "tcp" && on
    ? `<button class="link mono small" data-open="http://${esc(portHost(p.public))}:${p.public}" title="Open http://${esc(portHost(p.public))}:${p.public} (${p.private} in the container)">${p.public}↗</button>`
    : `<span class="mono small dim"${on ? "" : ` title="Not running: nothing answers on ${p.public}"`}>${p.public}/${esc(p.protocol)}</span>`).join(" ");
}

// A running container's name under .localhost, when the proxy listens: its first one (a label's,
// its compose service's, its own); the others in the tooltip.
function domainLink(c) {
  if (!dk.dom || !dk.dom.listening || c.state !== "running") return "";
  const names = dk.domains.filter((d) => d.id === c.id);
  if (!names.length) return "";
  const d = names[0];
  const how = d.direct ? `${__("its address {0}", d.target)}` : `${d.target}`;
  const tip = `${names.map((x) => domainURL(x.host)).join("\n")}${__("\n→ port {0} of the container, through {1}", d.port, how)}`;
  return `<div class="dom"><button class="link small mono dom-link" data-open="${esc(domainURL(d.host))}" title="${esc(tip)}">${esc(d.host)}↗</button></div>`;
}

// A project's header: how many are running, stopped and failed, each in its colour.
// A one-shot job that completed (exited 0) counts as neither running nor stopped: it did its work.
function grpStates(items) {
  const n = { run: 0, warn: 0, fail: 0, stop: 0, done: 0 };
  for (const c of items) n[containerState(c).cls]++;
  const run = items.filter((c) => c.state === "running").length;
  const should = items.length - n.done;
  const all = run === should;
  const paused = items.filter((c) => c.state === "paused").length;
  const stopped = items.length - run - n.fail - n.done - paused;
  return (should ? `<span class="st-badge ${all ? "run" : run ? "warn" : "stop"}">${__("{0}/{1} running", run, should)}</span>` : "")
    + (paused ? `<span class="st-badge warn">${__("{0} paused", paused)}</span>` : "")
    + (n.done ? `<span class="st-badge done" title="${__("One-shot jobs that ran and exited with 0")}">${__("{0} completed", n.done)}</span>` : "")
    + (n.fail ? `<span class="st-badge fail">${__("{0} failed", n.fail)}</span>` : "")
    + (stopped > 0 && run ? `<span class="st-badge stop">${__("{0} stopped", stopped)}</span>` : "");
}

// The containers by compose project, by name; those of none last.
function projectGroups(list) {
  const groups = [];
  for (const c of list) {
    const key = c.project || "";
    let g = groups.find((x) => x.key === key);
    if (!g) groups.push((g = { key, items: [] }));
    g.items.push(c);
  }
  return groups.sort((a, b) => (a.key === "") - (b.key === "") || a.key.localeCompare(b.key));
}

// The networks containers are on, to see only one's.
const usedNetworks = () => [...new Set((dk.containers || []).flatMap((c) => c.networks || []))].sort((a, b) => a.localeCompare(b));
function netSelectHTML() {
  const names = usedNetworks();
  if (dk.net && !names.includes(dk.net)) names.push(dk.net);
  return `<select id="dk-net" title="${__("Only the containers on a network")}"><option value="">${__("Every network")}</option>${names.map((n) => `<option value="${esc(n)}" ${n === dk.net ? "selected" : ""}>${esc(n)}</option>`).join("")}</select>`;
}
function paintNetSelect() {
  const el = $("#dk-net");
  if (!el || el === document.activeElement) return;
  const html = netSelectHTML();
  if (el._painted === html) return;
  el.outerHTML = html;
  $("#dk-net")._painted = html;
}

// Nothing in the engine yet: what can be begun from here.
function noContainersHTML() {
  return `<div class="en-empty"><h2>${__("No containers yet")}</h2>
    <p class="dim">${__("What you start with docker or docker compose shows here by itself. You can also start something from here.")}</p>
    <div class="row"><button class="btn primary" data-mk-run="">${IC.plus}${__("Run…")}</button>
      <button class="btn" data-dk-tab="search">${IC.search}${__("Search images")}</button>
      <button class="btn" data-action="new-workspace">${IC.folder}${__("Open a compose project…")}</button></div></div>`;
}

function containersHTML() {
  if (!dk.containers) return down() || `${loadingNote(__("Loading…"))}`;
  dkLoadImageMeta();
  paintNetSelect();
  if (!dk.containers.length) return down() || noContainersHTML();
  const show = dk.show.containers;
  const list = dk.containers.filter((c) => (show === "all" || (show === "stopped" ? c.state !== "running" && c.state !== "paused" : c.state === show))
    && (!dk.net || (c.networks || []).includes(dk.net))
    && matches(c.name, c.image, c.project, c.service, c.id, ...(c.networks || [])));
  const groups = projectGroups(list);
  // In a project the running ones first, so the stopped ones read as one block below them.
  for (const g of groups) g.items.sort((a, b) => (b.state === "running") - (a.state === "running"));
  const sum = $("#dk-summary");
  if (sum) {
    const n = (cls) => list.filter((c) => containerState(c).cls === cls).length;
    const nRun = list.filter((c) => c.state === "running").length, nFail = n("fail"), nDone = n("done");
    sum.innerHTML = `<span class="st-count run">${__("● {0} running", nRun)}</span>`
      + `<span class="st-count stop">${__("● {0} stopped", list.length - nRun - nFail - nDone)}</span>`
      + (nDone ? `<span class="st-count done">${__("● {0} completed", nDone)}</span>` : "")
      + (nFail ? `<span class="st-count fail">${__("● {0} failed", nFail)}</span>` : "");
  }
  if (!list.length) return `${down()}<div class="note">${__("No container{0}.", dkFilter() ? " matches" : "")}</div>`;
  const rows = groups.map((g) => {
    const run = g.items.filter((c) => c.state === "running").length;
    const cpu = g.items.reduce((a, c) => a + (dk.stats[c.id] ? dk.stats[c.id].cpu : 0), 0);
    const mem = g.items.reduce((a, c) => a + (dk.stats[c.id] ? dk.stats[c.id].memory : 0), 0);
    const closed = dk.collapsed[g.key];
    const ids = g.items.map((c) => c.id).join(",");
    const all = g.key ? dk.containers.filter((c) => c.project === g.key).length : 0;
    return `<tr class="grp"><td colspan="7">
        <button class="link grp-toggle" data-dk-collapse="${esc(g.key)}">${closed ? "▸" : "▾"} <b>${g.key ? esc(g.key) : __("Standalone containers")}</b></button>
        ${grpStates(g.items)}<span class="dim small">${run ? `${__("CPU {0} · {1}", pct(cpu), bytes(mem))}` : ""}</span>${typeof enNetworksHTML === "function" ? enNetworksHTML(g.items) : ""}
      </td><td class="acts">${dk.busy["project:" + g.key] ? `<span class="spin">●</span>` : `<span class="ct-acts">
        ${g.key ? `<button class="icon-btn" data-dk-plogs="${esc(g.key)}" title="${__("Their logs together, live")}">${IC.logs}</button>` : ""}
        ${run < g.items.length ? `<button class="icon-btn" data-dk-group="start" data-ids="${esc(ids)}" title="${__("Start them all")}">${IC.play}</button>` : ""}
        ${run ? `<button class="icon-btn" data-dk-group="stop" data-ids="${esc(ids)}" title="${__("Stop them all")}">${IC.stop}</button>` : ""}
        ${g.key ? `<button class="icon-btn" data-dk-group="restart" data-ids="${esc(ids)}" title="${__("Restart them all")}${run < g.items.length ? __(", the stopped ones too") : ""}">${IC.restart}</button>
          ${typeof enAdoptButton === "function" ? enAdoptButton(g.key, "icon-btn") : ""}<span class="act-sep"></span>
          <button class="icon-btn danger" data-dk-prm="${esc(g.key)}" data-count="${all}" title="${__("Remove the project, as compose down: its {0} container{1} and its networks. Named volumes and images are kept.", all, all === 1 ? "" : "s")}">${IC.trash}</button>` : ""}</span>`}
      </td></tr>
      ${closed ? "" : g.items.map(containerRow).join("")}`;
  }).join("");
  return `${down()}<table class="grid dk-table">
    <tr><th style="width:14px"></th><th>${__("Name")}</th><th class="ct-image">${__("Image")}</th><th>${__("Ports")}</th><th>${__("CPU")}</th><th>${__("Memory")}</th><th>${__("Status")}</th><th></th></tr>${rows}</table>`;
}

// What a container is doing, in one word, and how it is drawn: run (green), warn (amber), fail (red),
// done (a job that exited 0, green outline), stop (gray).
function containerState(c) {
  const exit = /Exited \((-?\d+)\)/.exec(c.status || "");
  if (c.state === "running") return /\(unhealthy\)/.test(c.status) ? { cls: "warn", label: __("Unhealthy") }
    : /\(health: starting\)/.test(c.status) ? { cls: "warn", label: __("Starting") } : { cls: "run", label: __("Running") };
  if (c.state === "restarting") return { cls: "fail", label: __("Restarting") };
  if (c.state === "paused") return { cls: "warn", label: __("Paused") };
  if (c.state === "dead") return { cls: "fail", label: __("Dead") };
  if (c.state === "created") return { cls: "stop", label: __("Created") };
  // Ended with 0: a job did its work; a server was stopped, whatever its last word.
  if (exit && exit[1] === "0") return isServer(c) ? { cls: "stop", label: __("Stopped") } : { cls: "done", label: __("Completed") };
  // 255 is what Docker gives the containers it stopped when Docker Desktop or the engine restarted:
  // they did not fail, they were stopped with it.
  if (exit && exit[1] === "255") return { cls: "stop", label: __("Stopped"), tip: __("Exited with 255: stopped when Docker restarted") };
  if (exit && exit[1] !== "0") return { cls: "fail", label: `${__("Failed · {0}", exit[1])}` };
  return { cls: "stop", label: __("Stopped") };
}

// The workspace tells its own services apart by their compose file (internal/stack: serves), Docker the rest.
function isServer(c) {
  const s = typeof state !== "undefined" && (state.services || []).find((x) => x.container && x.container.id && c.id && c.id.startsWith(x.container.id));
  return s ? s.where !== "done" : !!c.serves;
}

// How often Docker started a container again after it ended on its own; nothing where it never did.
function restartBadge(c) {
  const n = (c && c.restartCount) || 0;
  return n > 0 ? `<span class="tag warnt restarts" title="${__("Docker restarted it {0}× after it stopped on its own. Restarting it by hand sets the count back to 0.", n)}">↻ ${n}</span>` : "";
}

function containerRow(c) {
  const on = c.state === "running";
  const s = on || c.state === "paused" ? dk.stats[c.id] : null;
  const b = dk.busy[c.id];
  const st = containerState(c);
  const dot = { run: "docker", warn: "pinned", fail: "down", stop: "stopped", done: "done" }[st.cls];
  return `<tr class="st-${st.cls}${on ? "" : " stopped-row"} ct-row" data-dk-detail="${esc(c.id)}" title="${__("Click for its details: logs, env, mounts, ports")}">
    <td><span class="dot ${c.state === "restarting" ? "starting" : dot}"></span></td>
    <td><div class="cname">${esc(c.service || c.name)}</div>${c.service ? `<div class="sub mono">${esc(c.name)}</div>` : ""}</td>
    <td class="mono small ct-image"><button class="link mono small clip img-link" data-dk-image="${esc(c.image)}" title="${esc(c.image)}${__(": show it in Images")}">${esc(c.image)}</button>${imageFacts(c)}</td>
    <td>${domainLink(c)}${portLinks(c)}</td>
    <td class="mono small">${s ? pct(s.cpu) : ""}</td>
    <td class="mono small">${s ? bytes(s.memory) : ""}</td>
    <td class="small"><span class="st-badge ${st.cls}"${st.tip ? ` title="${esc(st.tip)}"` : ""}>${esc(st.label)}</span>${restartBadge(c)}<div class="sub dim" title="${esc(statusText(c.status))}">${esc(statusText(c.status))}</div></td>
    <td class="acts">${b ? `<span class="spin">●</span>` : `<span class="ct-acts">
      ${on ? `<button class="icon-btn" data-dk-act="stop" data-id="${c.id}" title="${__("Stop")}">${IC.stop}</button>`
        : c.state === "paused" ? `<button class="icon-btn" data-dk-act="unpause" data-id="${c.id}" title="${__("Resume")}">${IC.play}</button>`
        : `<button class="icon-btn" data-dk-act="start" data-id="${c.id}" title="${__("Start")}">${IC.play}</button>`}
      ${explorerButton(c)}
      <button class="icon-btn" data-dk-logs="${c.id}" data-name="${esc(c.name)}" title="${__("Logs")}">${IC.logs}</button>
      ${on ? `<button class="icon-btn term-btn" data-term-open="${c.id}" data-name="${esc(c.service || c.name)}" title="${__("Open a terminal in it")}">${IC.terminal}</button>`
        : `<button class="icon-btn fo-btn" data-dk-files="${c.id}" data-name="${esc(c.service || c.name)}" title="${__("Browse files (archive)")}">${IC.folder}</button>`}
      <span class="act-sep"></span>
      <button class="icon-btn" data-dk-more="${esc(c.id)}" aria-haspopup="menu" title="${__("More actions: restart, pause, files, processes, debug, networks, remove")}">${IC.more}</button></span>`}
    </td></tr>`;
}

// --- the containers' images: their age, and whether their tag has a newer image -------------------------

async function dkLoadImageMeta(force) {
  if (dk.imageMetaLoading || !dk.containers) return;
  const refs = [...new Set(dk.containers.map((c) => c.image).filter(Boolean))].filter((r) => force || !dk.imageMeta[r] || dk.imageMeta[r].retryAt <= Date.now());
  if (!refs.length) return;
  dk.imageMetaLoading = true;
  const cache = dk.imageMeta;
  try { Object.assign(cache, (await api().DockerImageMeta(refs)) || {}); } catch (e) { /* retry on a later refresh */ }
  // A repaint requests missing metadata again. Back off on both partial and failed responses.
  for (const ref of refs) {
    if (!cache[ref] || cache[ref].retryAt) cache[ref] = { retryAt: Date.now() + 15000 };
  }
  dk.imageMetaLoading = false;
  paintDocker();
}

async function dkCheckUpdates(refs, force) {
  if (dk.updatesChecking) return;
  refs = [...new Set(refs || (dk.containers || []).map((c) => c.image).filter(Boolean))];
  if (!refs.length) return;
  dk.updatesChecking = true;
  renderToolbar(); paintDocker();
  try {
    Object.assign(dk.updates, (await api().DockerCheckImageUpdates(refs, !!force)) || {});
    const res = refs.map((r) => dk.updates[r]).filter(Boolean);
    const newer = res.filter((u) => u.newer).length, failed = res.filter((u) => u.error).length;
    if (refs.length > 1) toast(newer ? `${__("{0} image{1} a newer version", newer, newer === 1 ? " has" : __("s have"))}` : __("Every image is up to date"),
      `${__("{0} checked{1}. Pull an image in Images, then recreate its containers.", refs.length, failed ? `${__(", {0} could not be (no access to their registry)", failed)}` : "")}`);
  } catch (e) { toast(__("Could not check for updates"), String(e), "error"); }
  dk.updatesChecking = false;
  renderToolbar(); paintDocker();
}

// How old a time is, roughly: 5 d, 3 mo, 2 y.
function age(iso) {
  const t = Date.parse(iso);
  if (!t) return "";
  const d = Math.max(0, (Date.now() - t) / 86400e3);
  if (d < 1) return __("today");
  if (d < 45) return `${__("{0} d", Math.floor(d))}`;
  if (d < 365) return `${__("{0} mo", Math.floor(d / 30))}`;
  return `${__("{0} y", (d / 365).toFixed(d < 3650 ? 1 : 0).replace(/\.0$/, ""))}`;
}

// An image's age: the engine gives the time, the docker command only its own words for it.
function imageAge(im) {
  return age(im.created) || im.since || "";
}

// Docker's words for a container's state ("Up 34 minutes (healthy)") in the interface's language;
// what is not known is left as it is.
function statusText(status) {
  const s = String(status || "");
  const m = /^(?:(Up)|(Exited|Restarting) \((-?\d+)\)) (Less than a second|About a minute|About an hour|\d+ (?:second|minute|hour|day|week|month|year)s?)( ago)?(?: \((healthy|unhealthy|health: starting|Paused)\))?$/.exec(s);
  if (!m) return s;
  const n = (/^\d+/.exec(m[4]) || [])[0], span = m[4].replace(/^\d+/, "{0}");
  // "Up" with its span as one text: how a language says "for 34 minutes" goes by the unit.
  const text = m[1] ? __(`Up ${span}`, n) : m[2] === "Exited" ? __("Exited ({1}) {0} ago", __(span, n), m[3]) : __("Restarting ({1}) {0} ago", __(span, n), m[3]);
  return m[6] ? `${text} ${__(`(${m[6]})`)}` : text;
}

// What the Containers screen tells of a container's image: its age, and whether a newer one is
// pulled (recreate to use it) or in the registry (pull it).
function imageFacts(c, long) {
  const m = dk.imageMeta[c.image], u = dk.updates[c.image];
  const out = [];
  if (m && m.created) {
    const days = (Date.now() - Date.parse(m.created)) / 86400e3;
    out.push(`<span class="${days > 365 ? "warn-text" : ""}" title="${__("Built {0}", esc(new Date(m.created).toLocaleString()))}">${days < 1 ? __("built today") : __("built {0} ago", age(m.created))}</span>`);
  }
  if (m && m.id && c.imageId && m.id !== c.imageId) {
    out.push(`<span class="tag warnt" title="${esc(c.image)} was pulled or built again since this container was made: it still runs the old image (${shortId(c.imageId)}). Recreate it (docker compose up) to run ${shortId(m.id)}.">${__("newer image here · recreate")}</span>`);
  }
  if (u && u.newer) {
    out.push(`<button class="tag host tag-btn" data-dk-pull="${esc(c.image)}" title="${__("The registry has another image under {0} ({1}) than the one here ({2}). Click to pull it; containers keep the old one until they are recreated.", esc(c.image), esc(shortId(u.remote)), esc(shortId(u.local)))}">${__("update available · pull")}</button>`);
  } else if (u && u.error && long) {
    out.push(`<span class="dim" title="${esc(u.error)}">${__("could not ask its registry")}</span>`);
  } else if (u && u.built && long) {
    out.push(`<span class="dim">${__("built here: no registry to compare with")}</span>`);
  } else if (u && !u.error && !u.built && u.remote) {
    out.push(`<span class="ok-text" title="Checked ${esc(ago(u.checked))}">${__("✓ latest")}</span>`);
  }
  if (!out.length) return "";
  return long ? out.join(" · ") : `<div class="sub img-facts">${out.join(" ")}</div>`;
}

// --- a container's details, in a dialog: what it runs, its logs, env, mounts, ports ----------------------

const DT_TABS = [["overview", __("Overview")], ["logs", __("Logs")], ["env", __("Env")], ["mounts", __("Mounts")], ["ports", __("Ports & networks")], ["labels", __("Labels")]];

function openDetail(id, tab) {
  stopDkLog();
  dk.log = null;
  dk.detail = { id, tab: tab || "overview", inspect: null, loading: false, error: "", reveal: false, state: "" };
  dk.modal = { kind: "detail" };
  loadDetail();
  if (dk.detail.tab === "logs") startDetailLogs();
  paintModalDk();
}

// The details on screen: the dialog's, else the container's page's (engine.js).
const shownDetail = () => dk.detail || (typeof EN === "object" && enShown() ? EN.detail : null);

async function loadDetail(d = shownDetail()) {
  if (!d || d.loading) return;
  const live = () => dk.detail === d || (typeof EN === "object" && EN.detail === d);
  const paint = () => (dk.detail === d ? paintModalDk() : enPaint());
  const c = (dk.containers || []).find((x) => x.id === d.id);
  d.loading = true;
  d.state = c ? c.state : "";
  try {
    let j = JSON.parse(await api().DockerInspect("container", d.id));
    if (Array.isArray(j)) j = j[0];
    if (live()) { d.inspect = j; d.error = ""; }
  } catch (e) { if (live()) d.error = String(e); }
  d.loading = false;
  if (c && !(c.image in dk.imageMeta)) dkLoadImageMeta();
  if (live()) paint();
}

function startDetailLogs() {
  const d = dk.detail;
  const c = (dk.containers || []).find((x) => x.id === d.id);
  stopDkLog();
  const prev = dk.log || {};
  const l = dk.log = {
    box: "dk-log", target: { id: d.id, name: c ? c.name : d.id }, multi: false, saveAs: c ? c.name : d.id,
    id: `dk${++dk.logSeq}-${Date.now()}`, tail: 500,
    lines: [], view: [], next: {}, older: "", loaded: false, error: "", sources: [], colors: {}, hidden: {},
    filter: "", regex: !!prev.regex, context: prev.context || 0, level: prev.level || "", time: prev.time !== false, wrap: !!prev.wrap, follow: true,
  };
  api().DockerFollowLogs(l.id, d.id, "", l.tail);
}

const SECRET_KEY = /pass|secret|token|api[_-]?key|private|credential|auth/i;

// How many of each a container has, for its tabs' counts.
function detailCounts(d) {
  const j = d.inspect || {}, cfg = j.Config || {}, ns = j.NetworkSettings || {};
  const n = (x) => Object.keys(x || {}).length;
  return { env: n(cfg.Env), mounts: n(j.Mounts), ports: n(ns.Ports), labels: n(cfg.Labels) };
}

// What a tab of a container's details shows, but its logs: in the dialog, and on the container's page (engine.js).
function detailTabHTML(d, c) {
  const j = d.inspect || {};
  const cfg = j.Config || {}, hc = j.HostConfig || {}, ns = j.NetworkSettings || {}, stt = j.State || {};
  const env = (cfg.Env || []).map((e) => { const i = e.indexOf("="); return i < 0 ? [e, ""] : [e.slice(0, i), e.slice(i + 1)]; });
  const mounts = j.Mounts || [];
  const labels = Object.entries(cfg.Labels || {}).sort((a, b) => a[0].localeCompare(b[0]));
  const ports = Object.entries(ns.Ports || {});
  const nets = Object.entries(ns.Networks || {});
  const on = c && c.state === "running";
  const image = c ? c.image : cfg.Image;
  let body;
  if (!d.inspect) {
    body = `${d.error ? `<div class="note error">${esc(d.error)}</div>` : loadingNote()}`;
  } else if (d.tab === "overview") {
    const s = c && dk.stats[c.id];
    const cmd = (x) => Array.isArray(x) ? x.join(" ") : (x || "");
    const rp = hc.RestartPolicy || {};
    const when = (iso) => iso && !/^0001-/.test(iso) ? `${esc(new Date(iso).toLocaleString())} <span class="dim">(${esc(ago(iso))})</span>` : `<span class="dim">${__("never")}</span>`;
    const pub = ports.flatMap(([k, v]) => (v || []).map((p) => ({ k, p })));
    body = `<div class="dt-scroll"><dl class="kv dt-kv">
      <dt>${__("Image")}</dt><dd><button class="link mono" data-dk-image="${esc(image)}" title="${__("Show it in Images")}">${esc(image)}</button>
        <div class="small dt-img">${c ? imageFacts(c, true) : ""}
          ${c ? `${imageFacts(c, true) ? " · " : ""}<button class="link small" data-dk-check="${esc(image)}" ${dk.updatesChecking ? "disabled" : ""}>${dk.updatesChecking ? __("checking…") : dk.updates[image] ? __("check again") : __("check for a newer version")}</button>` : ""}</div></dd>
      <dt>${__("Image ID")}</dt><dd class="mono small dim">${esc(shortId(j.Image))}</dd>
      ${s ? `<dt>${__("Now")}</dt><dd class="mono small">${__("CPU {0} · {1}{2} · {3} processes", pct(s.cpu), bytes(s.memory), s.memLimit ? ` ${__("of {0}", bytes(s.memLimit))}` : "", s.pids)}</dd>` : ""}
      <dt>${__("Command")}</dt><dd class="mono small">${esc(cmd(cfg.Entrypoint))} ${esc(cmd(cfg.Cmd))}</dd>
      ${cfg.WorkingDir ? `<dt>${__("Working dir")}</dt><dd class="mono small">${esc(cfg.WorkingDir)}</dd>` : ""}
      ${cfg.User ? `<dt>${__("User")}</dt><dd class="mono small">${esc(cfg.User)}</dd>` : ""}
      <dt>${__("Created")}</dt><dd class="small">${when(j.Created)}</dd>
      <dt>${__("Started")}</dt><dd class="small">${when(stt.StartedAt)}</dd>
      ${!on && stt.FinishedAt && !/^0001-/.test(stt.FinishedAt) ? `<dt>${__("Stopped")}</dt><dd class="small">${__("{0} · exit code", when(stt.FinishedAt))} <b class="${stt.ExitCode ? "bad-text" : ""}">${stt.ExitCode}</b>${stt.OOMKilled ? ` · <b class="bad-text">${__("killed: out of memory")}</b>` : ""}</dd>` : ""}
      ${stt.Health ? `<dt>${__("Health")}</dt><dd class="small">${esc(stt.Health.Status)}${stt.Health.FailingStreak ? ` ${__("· failed {0}× in a row", stt.Health.FailingStreak)}` : ""}</dd>` : ""}
      <dt>${__("Restarts")}</dt><dd class="small">${__("policy <b>{0}</b>{1} · restarted {2}×", esc(rp.Name || "no"), rp.MaximumRetryCount ? ` ${__("(at most {0})", rp.MaximumRetryCount)}` : "", j.RestartCount || 0)}</dd>
      <dt>${__("Ports")}</dt><dd class="small">${pub.length ? pub.map(({ k, p }) => portHTML(k, p)).join(" ") : `<span class="dim">${__("none published")}</span>`}</dd>
      <dt>${__("Mounts")}</dt><dd class="small">${mounts.length ? mounts.map((m) => `<span class="mono">${esc(m.Destination)}</span>`).join(", ") : `<span class="dim">${__("none")}</span>`}</dd>
      <dt>${__("Networks")}</dt><dd class="small">${nets.map(([n, v]) => `<span class="mono">${esc(n)}</span>${v.IPAddress ? ` <span class="dim mono">${esc(v.IPAddress)}</span>` : ""}`).join(", ") || `<span class="dim">${__("none")}</span>`}</dd>
    </dl></div>`;
  } else if (d.tab === "env") {
    const hidden = env.filter(([k]) => SECRET_KEY.test(k)).length;
    body = `<div class="row small">${hidden ? `<span class="dim">${__("{0} value{1} secret and {2} hidden.", hidden, hidden === 1 ? " looks" : __("s look"), hidden === 1 ? __("is") : __("are"))}</span>
        <button class="link small" data-dk-reveal>${d.reveal ? __("Hide them") : __("Show them")}</button>` : ""}
        <span class="spacer" style="flex:1"></span><button class="btn small-btn" data-dk-copy-env>${hidden && !d.reveal ? __("Copy masked .env") : __("Copy as .env")}</button></div>
      <div class="dt-scroll"><table class="grid dt-table"><tr><th>${__("Variable")}</th><th>${__("Value")}</th></tr>
      ${env.map(([k, v]) => `<tr><td class="mono small selectable">${esc(k)}</td><td class="mono small selectable dt-val">${SECRET_KEY.test(k) && !d.reveal ? `<span class="dim">••••••••</span>` : esc(v) || `<span class="dim">${__("(empty)")}</span>`}</td></tr>`).join("")}
      </table></div>`;
  } else if (d.tab === "mounts") {
    body = `<div class="dt-scroll">${mounts.length ? `<table class="grid dt-table"><tr><th>${__("Type")}</th><th>${__("In the container")}</th><th>${__("From")}</th><th>${__("Mode")}</th></tr>
      ${mounts.map((m) => `<tr><td class="small"><span class="tag">${esc(m.Type)}</span></td>
        <td class="mono small selectable">${esc(m.Destination)}</td>
        <td class="mono small selectable dt-val">${m.Type === "volume" && m.Name ? `<button class="link mono small" data-dk-vol="${esc(m.Name)}" title="${__("Show it in Volumes")}">${esc(m.Name)}</button><div class="sub dim">${esc(m.Source)}</div>` : esc(m.Source)}</td>
        <td class="small">${m.RW ? "read-write" : `<span class="tag warnt">${__("read-only")}</span>`}</td></tr>`).join("")}</table>` : `<div class="note">${__("No mounts: its files live only in the container.")}</div>`}</div>`;
  } else if (d.tab === "ports") {
    body = `<div class="dt-scroll"><h3 class="dt-h">${__("Ports")}</h3>${ports.length ? `<table class="grid dt-table"><tr><th>${__("In the container")}</th><th>${__("On this computer")}</th></tr>
      ${ports.map(([k, v]) => `<tr><td class="mono small">${esc(k)}</td><td class="small">${(v || []).length ? v.map((p) => portHTML(k, p)).join(" ") : `<span class="dim">${__("not published: reachable only from its networks")}</span>`}</td></tr>`).join("")}</table>` : `<div class="note">${__("It exposes no port.")}</div>`}
      <h3 class="dt-h">${__("Networks")}</h3>${nets.length ? `<table class="grid dt-table"><tr><th>${__("Network")}</th><th>${__("Address")}</th><th>${__("Names on it")}</th><th></th></tr>
      ${nets.map(([n, v]) => `<tr><td class="mono small">${esc(n)}</td><td class="mono small selectable">${esc(v.IPAddress || "")}${v.Gateway ? `<div class="sub dim">${__("gateway {0}", esc(v.Gateway))}</div>` : ""}</td>
        <td class="mono small selectable">${esc([...new Set([...(v.Aliases || []), ...(v.DNSNames || [])])].join(", "))}</td>
        <td class="acts">${c && n !== "host" && n !== "none" ? `<button class="btn small-btn" data-mk-disconnect="${esc(n)}" data-id="${esc(c.id)}" data-name="${esc(c.name)}">${__("Disconnect…")}</button>` : ""}</td></tr>`).join("")}</table>` : `<div class="note">${__("On no network.")}</div>`}
      ${c ? `<div class="row" style="margin-top:10px"><button class="btn small-btn" data-mk-connect-from="${esc(c.id)}" data-name="${esc(c.name)}">${IC.plus}${__("Connect to a network…")}</button></div>` : ""}</div>`;
  } else {
    body = `<div class="dt-scroll">${labels.length ? `<table class="grid dt-table"><tr><th>${__("Label")}</th><th>${__("Value")}</th></tr>
      ${labels.map(([k, v]) => `<tr><td class="mono small selectable">${esc(k)}</td><td class="mono small selectable dt-val">${esc(v)}</td></tr>`).join("")}</table>` : `<div class="note">${__("No labels.")}</div>`}</div>`;
  }
  return body;
}

function paintDetailModal(host) {
  const d = dk.detail;
  const c = (dk.containers || []).find((x) => x.id === d.id);
  // The container changed (restarted, stopped): read it again.
  if (c && d.inspect && !d.loading && c.state !== d.state) loadDetail();
  const j = d.inspect || {};
  const cfg = j.Config || {};
  const counts = detailCounts(d);
  // Repainted only when what it shows changes: the logs, a scroll, a selection would be lost.
  const sig = JSON.stringify([d.tab, d.loading, d.error, d.reveal, !!d.inspect, c && c.state, c && c.explorerType, c && containerState(c).label, c && dk.busy[c.id], c && dk.updates[c.image], c && dk.imageMeta[c.image] && dk.imageMeta[c.image].id, d.tab === "overview" && c && dk.stats[c.id] ? Math.round(dk.stats[c.id].cpu) + ":" + Math.round(dk.stats[c.id].memory / 1e6) : ""]);
  if (host.querySelector(".dk-detail") && host.dataset.sig === sig) return;
  host.dataset.sig = sig;
  if (!c && !d.inspect) {
    host.innerHTML = `<div class="modal dk-modal dk-detail"><div class="row"><h2 style="margin:0">${__("Container")}</h2><span class="spacer" style="flex:1"></span><button class="btn" data-dk-close>${__("Close")}</button></div>
      ${d.loading ? loadingNote() : `<div class="note">${d.error ? esc(d.error) : __("This container no longer exists.")}</div>`}</div>`;
    return;
  }
  const name = c ? (c.service || c.name) : String(j.Name || "").replace(/^\//, "");
  const st = c ? containerState(c) : { cls: "stop", label: __("Removed") };
  const on = c && c.state === "running";
  const image = c ? c.image : cfg.Image;
  const b = c && dk.busy[c.id];
  const head = `<div class="row dt-head">
      <span class="dot ${{ run: "docker", warn: "pinned", fail: "down", stop: "stopped", done: "done" }[st.cls]}"></span>
      <div style="min-width:0"><h2 style="margin:0">${esc(name)}</h2>${c && c.service ? `<div class="dim small mono selectable">${esc(c.name)}${c.project ? ` · ${esc(c.project)}` : ""}</div>` : ""}</div>
      <span class="st-badge ${st.cls}">${esc(st.label)}</span>
      <span class="spacer" style="flex:1"></span>
      ${!c ? "" : b ? `<span class="spin">●</span>` : `
        ${on ? `<button class="btn" data-dk-act="stop" data-id="${esc(c.id)}">${IC.stop}${__("Stop")}</button>` : `<button class="btn primary" data-dk-act="${c.state === "paused" ? "unpause" : "start"}" data-id="${esc(c.id)}">${IC.play}${c.state === "paused" ? __("Resume") : __("Start")}</button>`}
        <button class="btn" data-dk-act="restart" data-id="${esc(c.id)}" ${on ? "" : "disabled"}>${IC.restart}${__("Restart")}</button>
        ${explorerButton(c, "btn")}
        <button class="btn" data-dk-files="${esc(c.id)}" data-name="${esc(name)}">${IC.folder}${__("Files")}</button>
        <button class="btn" data-dk-inspect="container" data-id="${esc(c.id)}" data-name="${esc(c.name)}" title="${__("docker inspect's full JSON")}">${IC.json}${__("JSON")}</button>`}
      <button class="btn" data-dk-close>${__("Close")}</button></div>
    <div class="tabs dt-tabs">${DT_TABS.map(([k, t]) => `<button class="tab ${d.tab === k ? "active" : ""}" data-dk-dtab="${k}">${t}${counts[k] ? `<span class="tab-count"> ${counts[k]}</span>` : ""}</button>`).join("")}</div>`;
  const body = d.tab === "logs"
    ? `<div class="dk-logbox">${logToolbar(dk.log)}${logBoxHTML(dk.log)}</div>`
    : detailTabHTML(d, c);
  host.innerHTML = `<div class="modal dk-modal dk-detail">${head}${body}</div>`;
  if (typeof watchTabs === "function") watchTabs(host);
  if (d.tab === "logs") paintLog(dk.log);
}

// A published port: a link to it when it is TCP.
function portHTML(key, p) {
  const host = !p.HostIp || p.HostIp === "0.0.0.0" || p.HostIp === "::" || dk.brought.includes(Number(p.HostPort)) ? portHost(p.HostPort) : p.HostIp;
  const url = `http://${host.includes(":") ? `[${host}]` : host}:${p.HostPort}`;
  return /\/tcp$/.test(key)
    ? `<button class="link mono small" data-open="${esc(url)}" title="${__("Open {0}", esc(url))}">${esc(p.HostIp && p.HostIp !== "0.0.0.0" ? `${p.HostIp}:` : "")}${esc(p.HostPort)}↗</button>`
    : `<span class="mono small">${esc(p.HostPort)}/${esc(key.split("/")[1] || "")}</span>`;
}

// --- images -------------------------------------------------------------------------------------------

function objectsState() {
  if (dk.objectsError) return `<div class="note error">${esc(dk.objectsError)}</div>`;
  if (!dk.objects) return `<div class="note">${__("Measuring images and volumes… (docker system df -v can take a few seconds)")}</div>`;
  return "";
}

// imageRows: an image with several names is a row for each, as docker lists it: each can be removed.
function imageRows(images) {
  return images.flatMap((im) => (im.tags || []).length < 2 ? [im] : im.tags.map((t) => {
    const i = t.lastIndexOf(":");
    return { ...im, repository: t.slice(0, i), tag: t.slice(i + 1), others: im.tags.filter((o) => o !== t) };
  }));
}

function imagesHTML() {
  const wait = objectsState();
  if (wait) return wait;
  const show = dk.show.images;
  const list = imageRows(dk.objects.images).filter((im) => (show === "all" || (show === "used" ? im.containers > 0 : show === "unused" ? im.containers === 0 : im.dangling))
    && matches(imageName(im), im.repository, im.tag, im.id));
  const each = [...new Map(list.map((im) => [im.id, im])).values()]; // one with two names is there once
  const total = each.reduce((a, im) => a + im.size, 0);
  const unique = each.reduce((a, im) => a + im.unique, 0);
  const sum = $("#dk-summary");
  if (sum) sum.textContent = `${__("{0} images · {1} ({2} of their own)", each.length, bytes(total), bytes(unique))}${dk.objectsLoading ? __(" · refreshing…") : ""}`;
  const max = Math.max(1, ...list.map((im) => im.size));
  if (!list.length) return `<div class="note">${__("No image{0}.", dkFilter() || show !== "all" ? " matches" : "")}</div>`;
  return `<table class="grid dk-table">
    <tr><th class="im-name">${__("Image")}</th><th>${__("ID")}</th><th style="width:20%">${__("Size")}</th><th>${__("Own")}</th><th>${__("Created")}</th><th>${__("Used by")}</th><th class="acts-h">${__("Actions")}</th></tr>
    ${list.map((im) => {
      const ref = im.dangling ? im.id : imageName(im);
      const users = (dk.containers || []).filter((c) => c.image === ref || (im.tag === "latest" && c.image === im.repository));
      return `<tr class="${im.containers ? "" : "stopped-row"}">
        <td class="im-name"><div class="cname mono" data-pop-trunc="${esc(im.dangling ? `<none> · ${im.id}` : imageName(im))}">${im.dangling ? `<span class="dim">${__("&lt;none&gt;")}</span>` : `${esc(im.repository)}<span class="dim">:${esc(im.tag)}</span>`}</div></td>
        <td class="mono small dim selectable">${shortId(im.id)}</td>
        <td><div class="row" style="flex-wrap:nowrap">${meter(im.size, max)}<span class="mono small" style="white-space:nowrap">${bytes(im.size)}</span></div></td>
        <td class="mono small dim" title="${__("Not shared with other images: what removing it frees")}">${bytes(im.unique)}</td>
        <td class="small dim" title="${esc(im.created)}">${esc(imageAge(im))}</td>
        <td class="small">${im.containers ? `<span class="tag on" title="${esc(users.map((c) => c.name).join(", "))}">${im.containers > 1 ? __("{0} containers", im.containers) : __("{0} container", im.containers)}</span>` : im.dangling ? `<span class="tag warnt">${__("dangling")}</span>` : `<span class="tag">${__("unused")}</span>`}</td>
        <td class="acts"><span class="ct-acts">
          <button class="icon-btn" data-mk-run="${esc(ref)}" title="${__("Run a container from it")}">${IC.play}</button>
          ${im.dangling ? "" : `<button class="icon-btn" data-dk-pull="${esc(ref)}" title="${__("Pull it again: the latest image of this tag. Containers keep the old one until they are recreated.")}">${IC.download}</button>`}
          <span class="act-sep"></span>
          <button class="icon-btn danger" data-dk-rmi="${esc(ref)}" data-used="${im.containers}" data-others="${esc((im.others || []).join(", "))}" title="${im.others ? __("Remove this name: the image stays as {0}", esc(im.others.join(", "))) : im.containers ? __("Remove: containers made of it keep running but cannot be recreated without it") : __("Remove: frees {0}; it is pulled or built again when needed.", bytes(im.unique))}">${IC.trash}</button>
          <button class="icon-btn" data-mk-image-menu="${esc(ref)}" data-dangling="${im.dangling ? 1 : 0}" data-id="${esc(im.id)}" data-name="${esc(imageName(im))}" aria-haspopup="menu" title="${__("More actions: layers, another name, push, save, inspect")}">${IC.more}</button>
        </span></td></tr>`;
    }).join("")}</table>`;
}

// --- volumes ------------------------------------------------------------------------------------------

function volumeUsers(name) {
  return (dk.containers || []).filter((c) => (c.mounts || []).includes(name));
}

function volumesHTML() {
  const wait = objectsState();
  if (wait) return wait;
  const show = dk.show.volumes;
  const list = dk.objects.volumes.filter((v) => (show === "all" || (show === "used" ? v.links > 0 : show === "unused" ? v.links === 0 : v.anonymous))
    && matches(v.name, v.project, ...volumeUsers(v.name).map((c) => c.name)));
  const total = list.reduce((a, v) => a + v.size, 0);
  const sum = $("#dk-summary");
  if (sum) sum.textContent = `${__("{0} volumes · {1}", list.length, bytes(total))}${dk.objectsLoading ? __(" · refreshing…") : ""}`;
  const max = Math.max(1, ...list.map((v) => v.size));
  if (!list.length) return `<div class="note">${__("No volume{0}.", dkFilter() || show !== "all" ? " matches" : "")}</div>`;
  // Nearly always local: a column only where it tells something.
  const drivers = list.some((v) => v.driver !== "local");
  return `<table class="grid dk-table">
    <tr><th class="vol-name">${__("Volume")}</th><th>${__("Project")}</th><th>${__("Size")}</th><th>${__("Used by")}</th>${drivers ? `<th>${__("Driver")}</th>` : ""}<th></th></tr>
    ${list.map((v) => {
      const users = volumeUsers(v.name);
      return `<tr class="${v.links ? "" : "stopped-row"}">
        <td class="vol-name"><div class="cname mono selectable" title="${esc(v.name)}">${v.anonymous ? `<span class="dim">${shortId(v.name)}…</span> <span class="tag">${__("anonymous")}</span>` : esc(v.name)}</div>
          <div class="sub mono">${esc(v.mountpoint)}</div></td>
        <td class="small">${v.project ? `<span class="tag proj" title="${esc(v.project)}">${esc(v.project)}</span>` : ""}</td>
        <td><div class="row" style="flex-wrap:nowrap">${meter(v.size, max)}<span class="mono small">${bytes(v.size)}</span></div></td>
        <td class="small">${users.length ? users.map((c) => `<button class="link small" data-dk-goto="${esc(c.name)}">${esc(c.service || c.name)}</button>`).join(", ") : v.links ? `${__("{0} container(s)", v.links)}` : `<span class="tag">${__("unused")}</span>`}</td>
        ${drivers ? `<td class="small dim">${esc(v.driver)}</td>` : ""}
        <td class="acts"><span class="ct-acts">
          <button class="icon-btn" data-in-volume="${esc(v.name)}" title="${__("Browse its files")}">${IC.folder}</button>
          <button class="icon-btn" data-bk-now="${esc(v.name)}" title="${__("Back up now (.tar.gz)")}">${IC.download}</button>
          <span class="act-sep"></span>
          <button class="icon-btn danger" data-dk-rmv="${esc(v.name)}" ${v.links ? `disabled title="${__("In use: remove its containers first")}"` : `title="${__("Remove: its data is lost")}"`}>${IC.trash}</button>
          <button class="icon-btn" data-mk-volume-menu="${esc(v.name)}" aria-haspopup="menu" title="${__("More actions: restore, inspect")}">${IC.more}</button>
        </span></td></tr>`;
    }).join("")}</table>`;
}

// --- networks -----------------------------------------------------------------------------------------

function networksHTML() {
  if (!dk.networks) return down() || `${loadingNote(__("Loading…"))}`;
  const list = dk.networks.filter((n) => matches(n.name, n.project, n.driver));
  const sum = $("#dk-summary");
  if (sum) sum.textContent = `${__("{0} networks", list.length)}`;
  if (!list.length) return `${down()}<div class="note">${dkFilter() ? __("No network matches.") : __("No networks.")}</div>`;
  return `<table class="grid dk-table">
    <tr><th>${__("Network")}</th><th>${__("Driver")}</th><th>${__("Scope")}</th><th>${__("Project")}</th><th>${__("Containers")}</th><th></th></tr>
    ${list.map((n) => {
      const users = (dk.containers || []).filter((c) => (c.networks || []).includes(n.name));
      return `<tr class="${users.length || n.builtin ? "" : "stopped-row"}">
        <td><div class="cname mono">${esc(n.name)}</div><div class="sub mono">${shortId(n.id)}${n.internal ? __(" · internal") : ""}</div></td>
        <td class="small">${esc(n.driver)}</td>
        <td class="small dim">${esc(n.scope)}</td>
        <td class="small">${n.project ? `<span class="tag proj" title="${esc(n.project)}">${esc(n.project)}</span>` : n.builtin ? `<span class="tag">${__("docker")}</span>` : ""}</td>
        <td class="small net-users">${users.length ? users.map((c) => `<button class="link small" data-dk-goto="${esc(c.name)}">${esc(c.service || c.name)}</button>`).join(", ") : `<span class="dim">${__("none")}</span>`}</td>
        <td class="acts"><span class="ct-acts">
          <button class="icon-btn danger" data-dk-rmn="${esc(n.id)}" data-name="${esc(n.name)}" ${n.builtin || users.length ? `disabled title="${n.builtin ? __("Docker's own") : __("In use")}"` : `title="${__("Remove")}"`}>${IC.trash}</button>
          <button class="icon-btn" data-mk-network-menu="${esc(n.id)}" aria-haspopup="menu" title="${__("More actions: connect or disconnect a container, inspect")}">${IC.more}</button>
        </span></td></tr>`;
    }).join("")}</table>`;
}

// --- logs and inspect, in a dialog --------------------------------------------------------------------

// The live log of a container ({id, name}) or of a compose project's containers together ({project}),
// from its last tail lines. Opened again (another tail), it keeps how it was looked at.
function openLogs(target, tail) {
  const prev = dk.log || {};
  const same = prev.target && prev.target.id === target.id && prev.target.project === target.project;
  stopDkLog();
  const l = dk.log = {
    box: "dk-log", target, multi: !!target.project, saveAs: target.project || target.name,
    id: `dk${++dk.logSeq}-${Date.now()}`, tail: tail || prev.tail || 1000,
    lines: [], view: [], next: {}, older: "", loaded: false, error: "",
    sources: [], colors: {}, hidden: same ? prev.hidden : {},
    filter: same ? prev.filter : "", regex: !!prev.regex, context: prev.context || 0, level: prev.level || "", time: prev.time !== false, wrap: !!prev.wrap, follow: true,
  };
  dk.modal = { kind: "logs" };
  paintModalDk();
  api().DockerFollowLogs(l.id, target.id || "", target.project || "", l.tail);
}

// The logs of containers followed now: the dialog's, and the page's (engine.js). The one on screen on
// top is the dialog's while it is open.
const dkLogs = () => [dk.log, typeof EN === "object" && EN.log].filter(Boolean);
const topLog = () => (dk.modal ? dk.log : (typeof EN === "object" && EN.log) || dk.log);

function stopDkLog() {
  const l = dk.log;
  if (l && l.id) api().StopLogs(l.id);
  if (l) { stopSearch(l); l.id = null; }
}

function closeModalDk() {
  stopDkLog();
  if (dk.files && dk.files.tool) closeFilesTool();
  dk.modal = null;
  dk.files = null;
  dk.detail = null;
  paintModalDk();
  if (dk.pendingRepaint) paintDocker();
}

// Closing the dialog by hand asks first when a file in it was changed and not saved.
async function askCloseModalDk() {
  if (dk.modal && dk.modal.kind === "files" && !await cfCanLeave()) return;
  closeModalDk();
}

// A batch of the log: its lines ({src, line} or a note {src, note, error}), its containers when they
// changed.
function onDkLogBatch({ id, lines, sources }) {
  const l = dkLogs().find((x) => x.id === id);
  if (!l) return;
  if (sources) setDkSources(l, sources);
  const added = [];
  const batch = lines || [];
  for (let i = 0; i < batch.length;) {
    const b = batch[i];
    if (b.note) {
      const note = { note: b.note, src: b.src, error: b.error || "", skipped: b.skipped || 0, text: "", level: "" };
      liveLines(l).push(note);
      added.push(note);
      i++;
      continue;
    }
    let j = i;
    while (j < batch.length && !batch[j].note && batch[j].src === b.src) j++;
    added.push(...addLines(l, batch.slice(i, j).map((x) => x.line), b.src));
    i = j;
  }
  if (!l.loaded) {
    // Fewer lines than asked for: the logs start with them.
    l.loaded = true;
    l.older = added.filter((x) => !x.note).length >= l.tail ? "tail" : "start";
    paintLog(l);
    return;
  }
  showAdded(l, added);
}

function onDkLogEnd({ id, error }) {
  const l = dkLogs().find((x) => x.id === id);
  if (!l) return;
  l.id = null;
  if (!l.lines.length) {
    l.error = error;
    return paintLog(l);
  }
  const note = { note: "error", src: "", error, text: "", level: "" };
  liveLines(l).push(note);
  showAdded(l, [note]);
}

function setDkSources(l, sources) {
  l.sources = sources;
  for (const s of sources) if (!(s.name in l.colors)) l.colors[s.name] = Object.keys(l.colors).length;
  paintDkSources(l);
  const el = $(`#${l.box}`);
  if (el) el.style.setProperty("--src-w", `${Math.min(24, Math.max(4, ...Object.keys(l.colors).map((n) => n.length)))}ch`);
}

// A project's containers, each the color of its lines: one hides or shows them, a double click shows
// only them.
function paintDkSources(l) {
  const el = $(`#${l.box}-sources`);
  if (!el || !l.multi) return;
  const names = Object.keys(l.colors);
  el.innerHTML = names.length ? names.map((n) => {
    const now = l.sources.filter((s) => s.name === n);
    const is = !now.length ? "removed" : now.some((s) => s.running) ? "running" : "stopped";
    return `<button class="chip src-chip src${l.colors[n] % 8} ${l.hidden[n] ? "" : "on"}" data-dk-src="${esc(n)}" title="${esc(n)}${__(": {0}. Click to hide or show its lines; double-click to see only them.", is)}">
      <span class="dot mini ${is === "running" ? "docker" : is === "stopped" ? "stopped" : "missing"}"></span>${esc(n)}</button>`;
  }).join("") : `<span class="dim small">${__("No container in this project.")}</span>`;
}

function paintLogModal(host) {
  const l = dk.log, t = l.target;
  host.innerHTML = `<div class="modal dk-modal dk-logs">
    <div class="row"><h2 style="margin:0">${__("Logs · {0}", esc(t.project || t.name))}${l.multi ? ` <span class="hint">${__("its containers together")}</span>` : ""}</h2>
      <span class="spacer" style="flex:1"></span>
      <div class="seg" title="${__("The last lines it opens with")}${l.multi ? __(", of all of them") : ""}">${[1000, 5000, 20000].map((n) => `<button class="${l.tail === n ? "on" : ""}" data-dk-tail="${n}">${n}</button>`).join("")}</div>
      <button class="btn" data-dk-copy title="${__("Copy the lines shown")}">${__("Copy")}</button>
      <button class="btn" data-dk-close>${__("Close")}</button></div>
    ${l.multi ? `<div class="log-sources" id="dk-log-sources"></div>` : ""}
    <div class="dk-logbox">${logToolbar(l)}${logBoxHTML(l)}</div>
  </div>`;
  setDkSources(l, l.sources);
  paintLog(l);
}

async function openText(kind, id, name) {
  dk.modal = { kind, id, name, text: "", loading: true };
  paintModalDk();
  try {
    dk.modal.text = await api().DockerInspect(kind, id);
  } catch (e) { dk.modal.text = String(e); }
  if (!dk.modal || dk.modal.id !== id) return;
  dk.modal.loading = false;
  paintModalDk();
}

function paintModalDk() {
  let host = $("#dk-modal");
  const m = dk.modal;
  if (!m) { if (host) host.remove(); return; }
  if (!host) {
    host = document.createElement("div");
    host.id = "dk-modal";
    host.className = "modal-back";
    document.body.appendChild(host);
  }
  if (m.kind !== "detail") delete host.dataset.sig;
  if (m.kind === "logs") return paintLogModal(host);
  if (m.kind === "files") return paintFilesModal(host);
  if (m.kind === "inside") return paintInsideModal(host);
  if (m.kind === "detail") return paintDetailModal(host);
  delete host.dataset.sig;
  host.innerHTML = `<div class="modal dk-modal">
    <div class="row"><h2 style="margin:0">${esc(`${m.kind} · ${m.name}`)}</h2><span class="spacer" style="flex:1"></span>
      <button class="btn" data-dk-copy>${__("Copy")}</button>
      <button class="btn" data-dk-close>${__("Close")}</button></div>
    <pre class="dk-text" id="dk-text">${m.loading ? __("Loading…") : highlight(m.text || "", "yaml")}</pre>
  </div>`;
  // JSON has its own copy button.
  if (!m.loading && JsonView.upgrade($("#dk-text"))) host.querySelector("[data-dk-copy]").remove();
}

// --- input ---------------------------------------------------------------------------------------------

async function dkAction(fn, ...args) {
  try { await api()[fn](...args); return true; } catch (e) { toast(__("Docker refused it"), String(e), "error"); return false; }
}

// removeProject removes a compose project as docker compose down does.
async function removeProject(project, count) {
  if (!(await askConfirm(`${__("Remove {0}?", project)}`, `${__("Its {0} container{1} stopped and removed, with their anonymous volumes, and its networks. Named volumes and images are kept: docker compose up makes it again.", count, count === 1 ? " is" : __("s are"))}`))) return;
  const key = "project:" + project;
  dk.busy[key] = true;
  paintDocker();
  try {
    const res = await api().DockerRemoveProject(project);
    const n = (res.containers || []).length, nets = (res.networks || []).length;
    toast(`${__("{0} removed", project)}`, `${n === 1 ? __("{0} container", 1) : __("{0} containers", n)}${nets ? (nets === 1 ? __(", {0} network", 1) : __(", {0} networks", nets)) : ""}`);
  } catch (e) {
    toast(`${__("Could not remove all of {0}", project)}`, String(e), "error");
  }
  delete dk.busy[key];
  delete dk.collapsed[project];
  dk.df = null;
  if (dk.networks) dkLoadNetworks();
  return dkPoll();
}

// imagesRemoved tells what became of the images picked: how many went, and which stayed and why.
function imagesRemoved(res) {
  const kept = res.kept || [];
  const done = (res.removed === 1 ? __("1 image removed, {0} freed", bytes(res.freed)) : __("{0} images removed, {1} freed", res.removed, bytes(res.freed)))
    + (res.inCache > 0 ? ` · ${__("{0} is still in the build cache: clear it to free that too", bytes(res.inCache))}` : "");
  if (!kept.length) return toast(__("Done"), done);
  const why = kept.slice(0, 3).map((k) => `${k.name}: ${k.inUse ? __("a container uses it now") : k.reason}`).join(" · ");
  toast(kept.length === 1 ? __("1 image stayed") : __("{0} images stayed", kept.length), `${done} · ${why}${kept.length > 3 ? ` · ${__("+{0} more", kept.length - 3)}` : ""}`, "error");
}

async function prune(what) {
  const text = {
    containers: [__("Remove stopped containers?"), __("Every container that is not running is removed, with its anonymous volumes' links.")],
    images: [__("Remove dangling images?"), __("Untagged images left behind by builds and pulls are removed.")],
    "images-all": [__("Remove unused images?"), __("Images no container uses, running or stopped. Tick what goes: it is pulled or built again when needed.")],
    volumes: [__("Remove every unused volume?"), __("Volumes no container uses are removed, named ones too: their data is lost for good.")],
    networks: [__("Remove unused networks?"), __("Networks no container uses are removed.")],
    "build-cache": [__("Clear the build cache?"), __("The next builds start from scratch and take longer.")],
    system: [__("Clean up Docker?"), __("Removes stopped containers, unused networks, dangling images and the build cache. Volumes and images in use are kept.")],
  }[what];
  const go = await confirmPrune(what, text[0], text[1]);
  if (!go) return;
  toast(__("Cleaning up…"), text[0].replace("?", ""));
  try {
    if (Array.isArray(go)) imagesRemoved(await api().DockerRemoveImages(go));
    else {
      const out = await api().DockerPrune(what);
      const freed = (out.match(/Total reclaimed space:\s*(.+)/) || [])[1];
      toast(__("Done"), freed ? `${__("Freed {0}", freed.trim())}` : __("Nothing to remove"));
    }
  } catch (e) { toast(__("Clean-up failed"), String(e), "error"); }
  dk.df = null;
  loadHealth();
  await Promise.all([dkLoadDf(true), what === "networks" ? dkLoadNetworks() : null]);
  if (dk.objects || dk.tab === "images" || dk.tab === "volumes") dkLoadObjects();
  dkPoll();
  paintDocker();
}

document.addEventListener("click", async (ev) => {
  if (ev.target.id === "dk-modal") return askCloseModalDk();
  const el = ev.target.closest("[data-dk-tab],[data-dk-refresh],[data-dk-show],[data-dk-act],[data-dk-group],[data-dk-prm],[data-dk-logs],[data-dk-plogs],[data-dk-files],[data-dk-src],[data-dk-inspect],[data-dk-rmi],[data-dk-rmv],[data-dk-rmn],[data-dk-pull],[data-dk-prune],[data-dk-collapse],[data-dk-goto],[data-dk-close],[data-dk-copy],[data-dk-tail],[data-dk-sec-toggle],[data-dk-bstack],[data-dk-detail],[data-dk-dtab],[data-dk-image],[data-dk-vol],[data-dk-updates],[data-dk-check],[data-dk-reveal],[data-dk-copy-env]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.dkDetail) {
    // A row opens its details, unless a button, a link or a selection in it was meant.
    if (ev.target.closest("button,a,input,select,label") || String(window.getSelection() || "")) return;
    return typeof enOn === "function" && enOn() ? enOpen(d.dkDetail) : openDetail(d.dkDetail);
  }
  if (d.dkDtab) {
    const dt = dk.detail;
    if (!dt || dt.tab === d.dkDtab) return;
    if (dt.tab === "logs") stopDkLog();
    dt.tab = d.dkDtab;
    if (dt.tab === "logs") startDetailLogs();
    return paintModalDk();
  }
  if (d.dkImage) {
    if (dk.modal) closeModalDk();
    dk.tab = "images"; dk.filters.images = d.dkImage; dk.show.images = "all";
    if (state.view !== "docker") state.view = "docker";
    return render();
  }
  if (d.dkVol) {
    if (dk.modal) closeModalDk();
    state.view = "docker";
    dk.tab = "volumes"; dk.filters.volumes = d.dkVol; dk.show.volumes = "all";
    return render();
  }
  if (d.dkUpdates !== undefined) return dkCheckUpdates(null, true);
  if (d.dkCheck) return dkCheckUpdates([d.dkCheck], true);
  if (d.dkReveal !== undefined) { const dt = shownDetail(); dt.reveal = !dt.reveal; return dk.detail ? paintModalDk() : enPaint(); }
  if (d.dkCopyEnv !== undefined) {
    const dt = shownDetail();
    const env = ((dt && dt.inspect && dt.inspect.Config) || {}).Env || [];
    const values = dt.reveal ? env : env.map(line => {
      const i = line.indexOf("=");
      return i >= 0 && SECRET_KEY.test(line.slice(0, i)) ? line.slice(0, i + 1) + "********" : line;
    });
    await api().CopyText(values.join("\n") + "\n");
    return toast(__("Copied"), `${__("{0} variables", env.length)}`);
  }
  if (d.dkSecToggle !== undefined) { dk.secOpen = !dk.secOpen; return paintDocker(); }
  if (d.dkBstack !== undefined) { dk.busiestStack = d.dkBstack; return paintDocker(); }
  if (d.dkTab) {
    dk.tab = d.dkTab;
    if (state.view !== "docker") state.view = "docker";
    return render();
  }
  if (d.dkRefresh !== undefined) {
    dk.info = null; dk.df = null; dk.objects = null; dk.networks = null; dk.quickLinks = null; dk.imageMeta = {}; SR.at = 0;
    api().RefreshDockerSnapshot().catch(() => {});
    return render();
  }
  if (d.dkShow) {
    const [kind, v] = d.dkShow.split(":");
    dk.show[kind] = v;
    renderToolbar();
    return paintDocker();
  }
  if (d.dkCollapse !== undefined) { dk.collapsed[d.dkCollapse] = !dk.collapsed[d.dkCollapse]; return paintDocker(); }
  if (d.dkGoto) {
    dk.tab = "containers"; dk.filters.containers = d.dkGoto; dk.show.containers = "all";
    return render();
  }
  if (d.dkAct) {
    if (d.dkAct === "remove" && !(await askConfirm(__("Remove the container?"), `${__("{0} is removed, with its anonymous volumes. Named volumes are kept.", d.name)}`))) return;
    dk.busy[d.id] = true; paintDocker();
    await dkAction("DockerContainerAction", d.dkAct, d.id);
    delete dk.busy[d.id];
    // A restart keeps it running: its details are read again by hand.
    const dt = shownDetail();
    if (dt && dt.id === d.id && dt.inspect) loadDetail(dt);
    return dkPoll();
  }
  if (d.dkGroup) {
    const ids = d.ids.split(",").filter((id) => {
      const c = dk.containers.find((x) => x.id === id);
      return c && (d.dkGroup === "restart" || (d.dkGroup === "stop" ? c.state === "running" : c.state !== "running"));
    });
    for (const id of ids) dk.busy[id] = true;
    paintDocker();
    await Promise.all(ids.map((id) => dkAction("DockerContainerAction", d.dkGroup, id).then(() => delete dk.busy[id])));
    return dkPoll();
  }
  if (d.dkPrm) return removeProject(d.dkPrm, Number(d.count));
  if (d.dkLogs) return openLogs({ id: d.dkLogs, name: d.name });
  if (d.dkPlogs) return openLogs({ project: d.dkPlogs });
  if (d.dkFiles) return openFiles(d.dkFiles, d.name);
  if (d.dkSrc !== undefined) {
    const l = topLog();
    l.hidden[d.dkSrc] = !l.hidden[d.dkSrc];
    paintDkSources(l);
    return paintLog(l);
  }
  if (d.dkInspect) return openText(d.dkInspect, d.id, d.name);
  if (d.dkTail) return dk.modal ? openLogs(dk.log.target, Number(d.dkTail)) : enTail(Number(d.dkTail));
  if (d.dkClose !== undefined) return askCloseModalDk();
  if (d.dkCopy !== undefined) {
    const l = dk.log;
    await api().CopyText(dk.modal.kind === "logs" ? logText(l, l.view) : dk.modal.text);
    return toast(__("Copied"));
  }
  if (d.dkRmi) {
    const used = Number(d.used) > 0;
    if (d.others) {
      if (!(await askConfirm(__("Remove the name?"), __("{0} is one of the image's names: only it goes, the image stays as {1}.", d.dkRmi, d.others)))) return;
      if (await dkAction("DockerRemoveImage", d.dkRmi, false)) { toast(__("Name removed"), d.dkRmi); dk.df = null; dkLoadObjects(); }
      return;
    }
    if (!(await askConfirm(__("Remove the image?"), `${d.dkRmi}${used ? __(" is used by containers; they keep running, but cannot be recreated without it.") : __(" is removed; it is pulled or built again when needed.")}`))) return;
    if (await dkAction("DockerRemoveImage", d.dkRmi, used)) { toast(__("Image removed"), d.dkRmi); dk.df = null; dkLoadObjects(); }
    return;
  }
  if (d.dkRmv) {
    if (!(await askConfirm(__("Remove the volume?"), `${__("{0} and all of its data are removed for good.", d.dkRmv)}`))) return;
    if (await dkAction("DockerRemoveVolume", d.dkRmv)) { toast(__("Volume removed"), d.dkRmv); dk.df = null; dkLoadObjects(); }
    return;
  }
  if (d.dkRmn) {
    if (!(await askConfirm(__("Remove the network?"), `${__("{0} will be removed from this Docker engine.", d.name || d.dkRmn)}`))) return;
    if (await dkAction("DockerRemoveNetwork", d.dkRmn)) { toast(__("Network removed"), d.name); dkLoadNetworks(); }
    return;
  }
  if (d.dkPull) {
    try { await api().DockerPull(d.dkPull); toast(__("Pulling {0}", d.dkPull), __("Activity shows its progress.")); } catch (e) { toast(__("Pull failed"), String(e), "error"); }
    return;
  }
  if (d.dkPrune) return prune(d.dkPrune);
});

// Typing in the filter repaints once the typing pauses (80 ms), not on every key: a fast typist's
// keys each built and compared a table of every container.
document.addEventListener("change", (ev) => {
  if (ev.target.id !== "dk-net") return;
  dk.net = ev.target.value;
  paintDocker();
});

let dkFilterTimer = 0;
document.addEventListener("input", (ev) => {
  if (ev.target.id !== "dk-filter") return;
  dk.filters[dk.tab] = ev.target.value;
  clearTimeout(dkFilterTimer);
  dkFilterTimer = setTimeout(() => paintDocker(), 80);
});

document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || !dk.modal) return;
  // Escape in the filter empties it and leaves it (WebKit's search field may have emptied itself
  // already); the next one closes the dialog.
  if (ev.target.id === "dk-log-filter") {
    ev.target.value = "";
    ev.target.blur();
    dk.log.filter = "";
    paintFilter(dk.log);
    return paintLog(dk.log);
  }
  askCloseModalDk();
});

// A double click on a container's chip: its lines alone, or all of them again when they were.
document.addEventListener("dblclick", (ev) => {
  const chip = ev.target.closest && ev.target.closest("[data-dk-src]");
  const l = topLog();
  if (!chip || !l) return;
  const name = chip.dataset.dkSrc, names = Object.keys(l.colors);
  const alone = names.every((n) => !l.hidden[n] === (n === name));
  l.hidden = alone ? {} : Object.fromEntries(names.filter((n) => n !== name).map((n) => [n, true]));
  paintDkSources(l);
  paintLog(l);
});

// A pull that ends changes the images; live collector snapshots push Overview updates.
window.addEventListener("DOMContentLoaded", () => {
  window.runtime.EventsOn("docker:snapshot", applyDockerSnapshot);
  window.runtime.EventsOn("dklogs:batch", onDkLogBatch);
  window.runtime.EventsOn("dklogs:end", onDkLogEnd);
  window.runtime.EventsOn("task:done", (t) => {
    if (!t || !/^Pull /.test(t.title)) return;
    const ref = t.title.slice(5);
    delete dk.updates[ref];
    if (ref in dk.imageMeta) { delete dk.imageMeta[ref]; dkLoadImageMeta(); }
    if (dk.objects) dkLoadObjects();
  });
  document.addEventListener("mouseout", (ev) => {
    if (dk.pendingRepaint && ev.target.closest && ev.target.closest(".busiest-table")) {
      setTimeout(() => {
        if (dk.pendingRepaint && !$("#dk-inner .busiest-table tbody tr:hover")) paintDocker();
      }, 40);
    }
  });
});

// --- popovers -----------------------------------------------------------------------------------------
// [data-pop] shows its text on hover; [data-pop-trunc] only when the element's text is cut off.

const dkPop = (() => {
  let el = null, owner = null;
  const hide = () => { if (el) el.remove(); el = null; owner = null; };
  const show = (target, text, prose) => {
    hide();
    owner = target;
    el = document.createElement("div");
    el.className = prose ? "popover prose" : "popover";
    el.textContent = text;
    document.body.appendChild(el);
    const r = target.getBoundingClientRect(), p = el.getBoundingClientRect();
    let top = r.bottom + 6;
    if (top + p.height > window.innerHeight - 8) top = r.top - p.height - 6;
    const left = Math.max(8, Math.min(r.left, window.innerWidth - p.width - 8));
    el.style.top = `${top}px`;
    el.style.left = `${left}px`;
  };
  document.addEventListener("mouseover", (ev) => {
    const t = ev.target.closest && ev.target.closest("[data-pop],[data-pop-trunc]");
    if (t === owner) return;
    if (!t) return hide();
    if (t.dataset.pop) return show(t, t.dataset.pop, true);
    if (t.scrollWidth > t.clientWidth + 1) return show(t, t.dataset.popTrunc);
    hide();
  });
  document.addEventListener("mousedown", hide, true);
  document.addEventListener("scroll", hide, true);
  return { hide };
})();
