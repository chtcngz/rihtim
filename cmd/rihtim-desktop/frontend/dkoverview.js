// The Docker Overview's alarm strip, its Quick Links and the clean-up preview (docker.js draws the rest).
//
// Alarms come in kinds, each saying what happened and offering what fits: logs, a restart (a start for
// one that is down) and Ignore. An ignored alarm stays hidden until its container leaves that kind
// (it recovers, or is removed) and comes back if it falls into it again.
//
// Clean-up buttons open a preview first: what Docker would remove now, with sizes, before anything goes.
"use strict";

// --- alarms --------------------------------------------------------------------------------------------

const AL_KEY = "rihtim.dk.ignoredAlarms";
const AL_KINDS = {
  crash: { label: __("Crashing"), cls: "bad", hint: __("Docker restarts them again and again"), act: "restart", actLabel: __("↻ Restart") },
  gaveup: { label: __("Gave up"), cls: "bad", hint: __("Exited with an error, and Docker no longer restarts them"), act: "start", actLabel: __("▶ Start") },
  unhealthy: { label: __("Unhealthy"), cls: "warn", hint: __("Running, but their health check fails"), act: "restart", actLabel: __("↻ Restart") },
  closed: { label: __("Stopped when Docker closed"), cls: "info", hint: __("Exit 255: they were running when Docker or Docker Desktop stopped, and nothing started them again"), act: "start", actLabel: __("▶ Start") },
};
const AL_ORDER = ["crash", "gaveup", "unhealthy", "closed"];

const al = { ignored: alLoadIgnored(), showIgnored: false, qlCollapsed: false, qlShowStopped: false };

function alLoadIgnored() {
  try { return new Set(JSON.parse(localStorage.getItem(AL_KEY) || "[]")); } catch (e) { return new Set(); }
}
function alSaveIgnored() {
  try { localStorage.setItem(AL_KEY, JSON.stringify([...al.ignored])); } catch (e) { /* for this run only */ }
}

function exitCodeOf(status) {
  const m = /Exited \((-?\d+)\)/.exec(status || "");
  return m ? Number(m[1]) : null;
}

// alarmItems sorts every alarm into one kind, the most pressing first: a container shows once.
// {kind, key, id, name, service, project, status, restartCount, exitCode, oom}
function alarmItems() {
  const h = dk.health || {};
  const byId = {};
  for (const c of dk.containers || []) byId[c.id] = c;
  const oom = new Set((h.oomKilled || []).map((a) => a.id));
  const out = [], seen = new Set();
  const add = (kind, a) => {
    if (seen.has(a.id)) return;
    seen.add(a.id);
    const c = byId[a.id];
    const exit = a.exitCode || exitCodeOf(a.status) || (c ? exitCodeOf(c.status) : null);
    out.push({ kind, key: `${kind}:${a.id}`, id: a.id, name: a.name, service: a.service, project: a.project,
      status: a.status, restartCount: a.restartCount || 0, exitCode: exit, oom: oom.has(a.id) });
  };
  const down = (a) => {
    const c = byId[a.id];
    return c ? !["running", "restarting", "paused"].includes(c.state) : /^Exited/.test(a.status || "");
  };
  // Restarting now is a crash loop; one that is down after its restarts gave up.
  for (const a of h.crashLoop || []) add(down(a) ? "gaveup" : "crash", a);
  for (const a of h.failed || []) add("gaveup", a);
  for (const a of h.oomKilled || []) add(down(a) ? "gaveup" : "crash", a);
  for (const a of h.unhealthy || []) add("unhealthy", a);
  for (const c of dk.containers || []) {
    if (c.state === "exited" && exitCodeOf(c.status) === 255) add("closed", c);
  }
  // An ignored alarm whose container left its kind is forgotten: it alarms again next time.
  if (dk.health && dk.containers) {
    const keys = new Set(out.map((a) => a.key));
    let changed = false;
    for (const k of al.ignored) if (!keys.has(k)) { al.ignored.delete(k); changed = true; }
    if (changed) alSaveIgnored();
  }
  return out;
}

// The pills on the Containers tile: one per kind, ignored alarms left out.
function alarmChipsHTML() {
  const n = {};
  for (const a of alarmItems()) if (!al.ignored.has(a.key)) n[a.kind] = (n[a.kind] || 0) + 1;
  return AL_ORDER.filter((k) => n[k]).map((k) =>
    `<span class="tile-pill ${AL_KINDS[k].cls}">${n[k]} ${AL_KINDS[k].label.toLowerCase()}</span>`).join("");
}

function alarmRowHTML(a, ignored) {
  const k = AL_KINDS[a.kind];
  const detail = a.kind === "crash" ? (a.restartCount ? `${__("restarted {0}×", a.restartCount)}` : __("restarting"))
    : a.kind === "gaveup" ? `${__("exit {0}", a.exitCode ?? "?")}${a.restartCount ? ` ${__("after {0} restart", a.restartCount)}${a.restartCount > 1 ? "s" : ""}` : ""}`
    : a.kind === "unhealthy" ? __("health check failing")
    : __("exit 255");
  const busy = dk.busy[a.id];
  return `<div class="al-row${ignored ? " ignored" : ""}">
    <button class="link al-name" data-dk-goto="${esc(a.name)}" title="${__("{0} · show in Containers", esc(a.name))}">${esc(a.service || a.name)}</button>
    ${a.project ? `<span class="tag">${esc(a.project)}</span>` : ""}
    ${a.oom ? `<span class="al-oom" title="${__("The kernel killed it: it ran out of memory")}">${__("OOM")}</span>` : ""}
    <span class="small dim al-detail" title="${esc(a.status || "")}">${esc(detail)}</span>
    <span class="spacer"></span>
    ${busy ? `<span class="spin">●</span>` : `<span class="al-acts">
      <button class="btn small-btn" data-dk-logs="${esc(a.id)}" data-name="${esc(a.name)}">${IC.logs}${__("Logs")}</button>
      <button class="btn small-btn" data-dk-act="${k.act}" data-id="${esc(a.id)}">${k.act === "start" ? IC.play : IC.restart}${k.act === "start" ? __("Start") : __("Restart")}</button>
      ${ignored ? `<button class="btn small-btn" data-al-unignore="${esc(a.key)}" title="${__("Alarm about it again")}">${__("Unignore")}</button>`
        : `<button class="btn small-btn" data-al-ignore="${esc(a.key)}" title="${__("Hide it until it recovers or happens again")}">${__("Ignore")}</button>`}
    </span>`}
  </div>`;
}

function alarmStripHTML() {
  const items = alarmItems();
  if (!items.length) return "";
  const live = items.filter((a) => !al.ignored.has(a.key));
  const hidden = items.length - live.length;
  const shown = al.showIgnored ? items : live;
  const toggle = hidden ? `<button class="link small" data-al-show>${al.showIgnored ? __("Hide ignored") : `${__("{0} ignored · show", hidden)}`}</button>` : "";
  if (!shown.length) return `<div class="alarm-strip quiet"><span class="dim small">${__("No alarms")}</span><span class="spacer"></span>${toggle}</div>`;
  const worst = live.some((a) => AL_KINDS[a.kind].cls === "bad") ? "bad" : live.some((a) => AL_KINDS[a.kind].cls === "warn") ? "warn" : "info";
  const groups = AL_ORDER.map((kind) => {
    const rows = shown.filter((a) => a.kind === kind);
    if (!rows.length) return "";
    const k = AL_KINDS[kind];
    const liveRows = rows.filter((a) => !al.ignored.has(a.key));
    const many = liveRows.length > 1;
    const toStart = liveRows.filter((a) => k.act === "start" && !dk.busy[a.id]).map((a) => a.id);
    return `<div class="al-group ${k.cls}">
      <div class="al-ghead">
        <span class="al-tag">${esc(k.label)} · ${rows.length}</span>
        <span class="small dim">${esc(k.hint)}</span>
        <span class="spacer"></span>
        ${many && toStart.length > 1 ? `<button class="link small" data-dk-group="start" data-ids="${esc(toStart.join(","))}">${__("Start all")}</button>` : ""}
        ${many ? `<button class="link small" data-al-ignore="${esc(liveRows.map((a) => a.key).join(" "))}">${__("Ignore all")}</button>` : ""}
      </div>
      ${rows.map((a) => alarmRowHTML(a, al.ignored.has(a.key))).join("")}
    </div>`;
  }).join("");
  return `<div class="alarm-strip ${worst}">
    <div class="al-head"><span class="hi-icon">!</span><b>${live.length === 1 ? __("{0} container alarm", 1) : __("{0} container alarms", live.length)}</b><span class="spacer"></span>${toggle}</div>
    ${groups}
  </div>`;
}

// --- Quick Links -----------------------------------------------------------------------------------------

// The links of each compose project together; active links shown by default, stopped ones toggled on demand.
function quickLinksHTML() {
  const links = dk.quickLinks || [];
  if (!links.length) return "";
  const upTotal = links.filter((l) => l.running).length;
  const stoppedTotal = links.length - upTotal;
  const visible = al.qlShowStopped ? links : links.filter((l) => l.running);
  const groups = new Map();
  for (const l of visible) {
    const p = l.project || "";
    if (!groups.has(p)) groups.set(p, []);
    groups.get(p).push(l);
  }
  const list = [...groups.entries()].map(([project, ls]) => ({
    project, links: ls.slice().sort((a, b) => (b.running - a.running)), up: ls.filter((l) => l.running).length,
  })).sort((a, b) => (!a.project - !b.project) || (!a.up - !b.up) || a.project.localeCompare(b.project));
  const kind = (l) => `<span class="ql-kind ${esc(l.kind)}">${{ dashboard: __("UI"), route: __("ROUTE"), domain: __("NAME") }[l.kind] || __("PORT")}</span>`;
  const item = (l) => l.running
    ? `<button class="ql-item" data-open="${esc(l.url)}" title="${__("Open {0} in browser", esc(l.url))}">
        ${kind(l)}<span class="ql-label">${esc(l.label)}</span>
        ${l.detail ? `<span class="ql-detail mono">${esc(l.detail)}</span>` : ""}<span class="ql-arrow">↗</span></button>`
    : `<span class="ql-item stopped" title="${esc(l.url)}: not running, start it to open this">
        ${kind(l)}<span class="ql-label">${esc(l.label)}</span>
        ${l.detail ? `<span class="ql-detail mono">${esc(l.detail)}</span>` : ""}</span>`;
  return `<div class="card quick-links">
    <div class="ql-head-row ${al.qlCollapsed ? "collapsed" : ""}">
      <button class="ql-toggle" data-ql-collapse aria-expanded="${!al.qlCollapsed}">
        <span>${al.qlCollapsed ? "▸" : "▾"}</span>${__("Active Quick Links")}
      </button>
      ${upTotal ? `<span class="tag on">${__("{0} running", upTotal)}</span>` : `<span class="tag">${__("none running")}</span>`}
      <span class="spacer" style="flex:1"></span>
      ${stoppedTotal ? `<button class="link small" data-ql-stopped>${al.qlShowStopped ? __("Hide stopped") : `${__("Show {0} stopped", stoppedTotal)}`}</button>` : ""}
    </div>
    ${al.qlCollapsed ? "" : (list.length ? list.map((g) => `<div class="ql-group${g.up ? "" : " down"}">
      <div class="ql-ghead"><b>${g.project ? esc(g.project) : __("Other")}</b>
        <span class="small dim">${g.up === g.links.length ? (g.up === 1 ? __("{0} link", 1) : __("{0} links", g.up)) : g.up ? `${__("{0} of {1} up", g.up, g.links.length)}` : __("stopped")}</span></div>
      <div class="ql-list">${g.links.map(item).join("")}</div>
    </div>`).join("") : `<div class="small dim">${__("No active links right now.")}${stoppedTotal ? ` ${__("Click <b>Show {0} stopped</b> to inspect stopped routes and ports.", stoppedTotal)}` : ""}</div>`)}
  </div>`;
}

// --- clean-up preview ----------------------------------------------------------------------------------

// picked: the IDs ticked, where the developer chooses what goes (images-all).
const PV = { resolve: null, what: "", title: "", text: "", failed: "", picked: new Set() };
const pvPicks = (what) => what === "images-all";

function pvUsersOf(net) {
  return (dk.containers || []).filter((c) => (c.networks || []).includes(net.name));
}

function pvStopped() {
  return (dk.containers || []).filter((c) => !["running", "paused", "restarting"].includes(c.state));
}

// unusedImages: the images no container uses, once each: those left without any name, and the rest. One
// pulled by digest has no tag, yet it is not a leftover: it was asked for by that name.
function unusedImages() {
  const byId = new Map();
  for (const im of dk.objects.images) {
    if (im.containers > 0) continue;
    const names = im.dangling ? (im.digests || []).map((d) => d.replace(/(@sha256:.{12}).*/, "$1…")) : im.tags || [imageName(im)];
    const row = byId.get(im.id);
    if (row) row.names.push(...names); // docker's CLI has a row for each name
    else byId.set(im.id, { id: im.id, names, sub: imageAge(im), size: im.unique });
  }
  const rows = [...byId.values()].map((r) => ({ ...r, name: r.names.join(", ") || `<none> ${shortId(r.id)}` }));
  return { nameless: rows.filter((r) => !r.names.length), named: rows.filter((r) => r.names.length) };
}

// pruneLeaves: what counts as freeable and this clean-up does not touch, so the two figures add up.
function pruneLeaves(what) {
  if (what !== "system" || !dk.df) return "";
  const free = (type) => (dk.df.find((u) => u.type === type) || {}).reclaimable || 0;
  const dangling = dk.objects ? dk.objects.images.filter((im) => im.dangling && !im.containers).reduce((a, im) => a + im.unique, 0) : 0;
  const images = Math.max(0, free("Images") - dangling), volumes = free("Local Volumes");
  const left = [images && __("other unused images ({0})", bytes(images)), volumes && __("unused volumes ({0})", bytes(volumes))].filter(Boolean);
  return left.length ? __("Not removed here: {0}. They have their own button in the Disk use table.", left.join(", ")) : "";
}

// pruneSections: what Docker would remove now, by kind. null while a list is still loading.
function pruneSections(what) {
  const need = { containers: false, images: ["images", "images-all", "system"].includes(what), volumes: what === "volumes", networks: ["networks", "system"].includes(what) };
  if ((need.images || need.volumes) && !dk.objects) return null;
  if (need.networks && !dk.networks) return null;
  const out = [];
  const sec = (title, items, note) => out.push({ title, items, note, total: items.reduce((a, i) => a + (i.size || 0), 0) });
  const stoppedRows = () => pvStopped().map((c) => ({ name: c.service || c.name, sub: `${c.name}${c.project ? " · " + c.project : ""} · ${c.status}`, size: c.sizeRw || 0 }));
  const imgRow = (im) => ({ name: im.dangling ? `<none> ${shortId(im.id)}` : imageName(im), sub: imageAge(im), size: im.unique });
  const cache = (dk.df || []).find((u) => u.type === "Build Cache");
  const cacheRow = () => cache && cache.reclaimable > 0 ? [{ name: __("Build cache"), sub: cache.count === 1 ? __("{0} entry", 1) : __("{0} entries", cache.count), size: cache.reclaimable }] : [];
  const stoppedIds = new Set(pvStopped().map((c) => c.id));
  const netRows = (alsoStopped) => (dk.networks || []).filter((n) => {
    if (n.builtin) return false;
    const users = pvUsersOf(n);
    return alsoStopped ? users.every((c) => stoppedIds.has(c.id)) : !users.length;
  }).map((n) => ({ name: n.name, sub: `${n.driver}${n.project ? " · " + n.project : ""}` }));
  switch (what) {
    case "containers": sec(__("Stopped containers"), stoppedRows()); break;
    case "images": sec(__("Dangling images"), dk.objects.images.filter((im) => im.dangling && !im.containers).map(imgRow)); break;
    case "images-all": {
      const { nameless, named } = unusedImages();
      sec(__("Dangling images"), nameless);
      sec(__("Images no container uses"), named, __("Without internet they may not come back."));
      break;
    }
    case "volumes": sec(__("Volumes no container uses"), dk.objects.volumes.filter((v) => !v.links).map((v) => ({
      name: v.anonymous ? `${shortId(v.name)}${__("… (anonymous)")}` : v.name, sub: v.project || v.driver, size: v.size })), __("Their data is lost for good.")); break;
    case "networks": sec(__("Networks no container uses"), netRows(false)); break;
    case "build-cache": sec(__("Build cache"), cacheRow()); break;
    case "system":
      sec(__("Stopped containers"), stoppedRows());
      sec(__("Networks no running container uses"), netRows(true));
      sec(__("Dangling images"), dk.objects.images.filter((im) => im.dangling && !im.containers).map(imgRow));
      sec(__("Build cache"), cacheRow());
      break;
  }
  return out;
}

function paintPrunePreview() {
  if (!PV.resolve) return;
  let el = $("#pv-modal");
  if (!el) {
    el = document.createElement("div");
    el.id = "pv-modal";
    el.className = "modal-back";
    document.body.appendChild(el);
  }
  const secs = PV.failed ? [] : PV.loading ? null : pruneSections(PV.what);
  const pick = pvPicks(PV.what);
  const there = secs ? secs.reduce((a, s) => a + s.items.length, 0) : 0;
  const goes = secs ? secs.flatMap((s) => s.items).filter((i) => !pick || PV.picked.has(i.id)) : [];
  const count = goes.length, total = goes.reduce((a, i) => a + (i.size || 0), 0);
  const leaves = secs && !PV.failed ? pruneLeaves(PV.what) : "";
  const body = PV.failed ? `<div class="note warn">${__("Could not list what would be removed: {0}", esc(PV.failed))}</div>`
    : !secs ? `<div class="note">${__("Listing what would be removed…")}</div>`
    : !there ? `<div class="note">${__("Nothing to remove right now.")}</div>`
    : secs.map((s, n) => !s.items.length ? "" : `<div class="pv-sec">
        <div class="pv-head">${pick ? `<label class="check"><input type="checkbox" data-pv-all="${n}" ${s.items.every((i) => PV.picked.has(i.id)) ? "checked" : ""}><b>${esc(s.title)}</b></label>` : `<b>${esc(s.title)}</b>`}<span class="dim small">${s.items.length}${s.total ? ` · ${bytes(s.total)}` : ""}</span>
          ${s.note ? `<span class="warn-text small">${esc(s.note)}</span>` : ""}</div>
        <div class="pv-list">${s.items.slice(0, pick ? undefined : 300).map((i) => `<${pick ? "label" : "div"} class="pv-row${pick ? " pick" : ""}">
          ${pick ? `<input type="checkbox" data-pv-pick="${esc(i.id)}" ${PV.picked.has(i.id) ? "checked" : ""}>` : ""}<span class="mono selectable">${esc(i.name)}</span><span class="small dim pv-sub">${esc(i.sub || "")}</span>
          <span class="mono small">${i.size ? bytes(i.size) : ""}</span></${pick ? "label" : "div"}>`).join("")}
          ${!pick && s.items.length > 300 ? `<div class="dim small">${__("+{0} more", s.items.length - 300)}</div>` : ""}</div>
      </div>`).join("");
  const at = document.activeElement && el.contains(document.activeElement) ? document.activeElement.dataset : {};
  const hadFocus = at.pvPick ? `[data-pv-pick="${at.pvPick}"]` : at.pvAll ? `[data-pv-all="${at.pvAll}"]` : `[data-pv="${at.pv || "cancel"}"]`;
  const scrolled = [...el.querySelectorAll(".pv-list")].map((l) => l.scrollTop);
  el.innerHTML = `<div class="modal pv-modal">
    <h2>${esc(PV.title)}</h2>
    <p class="dim small">${esc(PV.text)}</p>
    ${body}
    ${pick && there ? `<p class="dim small" style="margin:10px 0 0">${__("Only the ticked images go. Layers they share are not in the sizes, so more can be freed; those of images built here can stay in the build cache until it is cleared.")}</p>` : ""}
    ${leaves ? `<p class="dim small" style="margin:10px 0 0">${esc(leaves)}</p>` : ""}
    ${count && !pick ? `<p class="dim small" style="margin:10px 0 0">${__("Docker decides when it runs: a container that stops or starts in the meantime changes the list.")}</p>` : ""}
    <div class="row" style="gap:8px;margin-top:14px"><button class="btn" data-pv="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn danger-solid" data-pv="go" ${(PV.failed && !pick) || (secs && count) ? "" : "disabled"}>${PV.failed && !pick ? __("Clean up anyway") : secs && count ? `${count === 1 ? __("Remove 1 item") : __("Remove {0} items", count)}${total ? ` ${__("· free {0}", bytes(total))}` : ""}` : __("Remove")}</button></div>
  </div>`;
  // Cancel has the focus: Enter alone deletes nothing.
  [...el.querySelectorAll(".pv-list")].forEach((l, i) => { l.scrollTop = scrolled[i] || 0; });
  const f = el.querySelector(hadFocus);
  if (f && !f.disabled) f.focus(); else el.querySelector('[data-pv="cancel"]').focus();
}

function closePrunePreview(ok) {
  const r = PV.resolve;
  PV.resolve = null;
  const el = $("#pv-modal");
  if (el) el.remove();
  if (r) r(ok && pvPicks(PV.what) ? [...PV.picked] : ok);
}

// pvTick ticks an image, or all of a section's, or takes the ticks back.
function pvTick(d, on) {
  const ids = d.pvPick ? [d.pvPick] : pruneSections(PV.what)[+d.pvAll].items.map((i) => i.id);
  for (const id of ids) { if (on) PV.picked.add(id); else PV.picked.delete(id); }
  paintPrunePreview();
}

// pruneLists reads what a clean-up is about to remove again: a list from minutes ago would show one
// thing and remove another. Resolves to why it could not, or "".
async function pruneLists(what) {
  const has = (...kinds) => kinds.includes(what);
  try {
    await Promise.all([
      (async () => { dk.containers = (await api().DockerContainers()) || []; })(),
      has("images", "images-all", "volumes", "system") && (async () => {
        if (dk.objectsLoading) await dk.objectsLoad; // it began before the click
        await dkLoadObjects();
        if (dk.objectsError) throw dk.objectsError;
      })(),
      has("networks", "system") && (async () => { dk.networks = (await api().DockerNetworks()) || []; })(),
      has("build-cache", "system") && (async () => { dk.df = (await api().DockerDiskUsage()) || []; })(),
    ]);
  } catch (e) { return String(e) || __("Docker did not answer"); }
  return pruneSections(what) ? "" : __("Docker did not answer");
}

// confirmPrune shows what a clean-up removes and resolves to true when the developer goes ahead, or to
// the IDs ticked where they choose (pvPicks). Only leftovers without a name come ticked.
function confirmPrune(what, title, text) {
  if (PV.resolve) closePrunePreview(false);
  return new Promise((resolve) => {
    Object.assign(PV, { resolve, what, title, text, failed: "", loading: true, picked: new Set() });
    paintPrunePreview();
    pruneLists(what).then((failed) => {
      if (PV.resolve !== resolve) return; // closed in the meantime
      PV.failed = failed;
      PV.loading = false;
      if (!failed && pvPicks(what)) PV.picked = new Set(unusedImages().nameless.map((i) => i.id));
      paintPrunePreview();
    });
  });
}

// --- input -----------------------------------------------------------------------------------------------

document.addEventListener("click", (ev) => {
  if (PV.resolve) {
    if (ev.target.id === "pv-modal") return closePrunePreview(false);
    const b = ev.target.closest("[data-pv]");
    if (b && !b.disabled) return closePrunePreview(b.dataset.pv === "go");
    return;
  }
  const el = ev.target.closest("[data-al-ignore],[data-al-unignore],[data-al-show],[data-ql-collapse],[data-ql-stopped]");
  if (!el) return;
  const d = { ...el.dataset };
  if (d.alIgnore) { for (const k of d.alIgnore.split(" ")) al.ignored.add(k); alSaveIgnored(); }
  else if (d.alUnignore) { al.ignored.delete(d.alUnignore); alSaveIgnored(); }
  else if (d.alShow !== undefined) al.showIgnored = !al.showIgnored;
  else if (d.qlCollapse !== undefined) al.qlCollapsed = !al.qlCollapsed;
  else if (d.qlStopped !== undefined) { al.qlShowStopped = !al.qlShowStopped; al.qlCollapsed = false; }
  paintDocker();
});

document.addEventListener("change", (ev) => {
  const d = ev.target.dataset || {};
  if (PV.resolve && (d.pvPick || d.pvAll)) pvTick(d, ev.target.checked);
});

document.addEventListener("keydown", (ev) => {
  if (!PV.resolve || ev.key !== "Escape") return;
  ev.stopPropagation();
  closePrunePreview(false);
}, true);
