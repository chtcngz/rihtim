// Pulls of images through the pull service (internal/pull), wherever they come from: an extension,
// a backup's helper… pull:progress events, by why they are pulled. The progress line and the card
// of a pull that failed are the same everywhere (the Tools screen has its own: explorer.js).
"use strict";

// byReason: reason and image -> the last status of its pull (pullKey); tried: the same -> each place
// that failed, in order;
// open: the Pulls panel is shown.
const PULLS = { byReason: {}, tried: {}, open: false };
const PULLS_KEEP = 5 * 60 * 1000; // ms a finished pull stays in the panel

// A pull is known by why and what: a workspace pulls several images.
function pullKey(reason, image) {
  return reason + "\n" + image;
}

// Keeps a pull's status; true where the screen should be painted again (not every byte is).
function pullTrack(st) {
  if (!st || !st.reason) return false;
  const key = pullKey(st.reason, st.image);
  const before = PULLS.byReason[key];
  if (st.phase === "pulling" && st.attempt === 1 && (!before || before.phase !== "pulling")) PULLS.tried[key] = [];
  if (st.phase === "error") (PULLS.tried[key] = PULLS.tried[key] || []).push({ registry: st.registry, error: st.error || "" });
  PULLS.byReason[key] = Object.assign({}, st, { at: Date.now() });
  return true;
}

// Why a pull runs, as the backend says it ("workspace shop"), in the interface's language.
function pullReasonText(reason) {
  const [kind, ...rest] = String(reason || "").split(" ");
  const what = rest.join(" ");
  switch (kind) {
    case "workspace": return __("Workspace {0}", what);
    case "extension": return __("Extension {0}", what);
    case "pull": return __("Pulled again: {0}", what);
    case "tool": return __("Service UI");
    case "backups": return __("Backups");
    case "log": return __("Log sizes");
  }
  return String(reason || "");
}

// The pulls the panel lists: running ones, then those that ended a short while ago, latest first.
function pullsListed(now = Date.now()) {
  return Object.values(PULLS.byReason)
    .filter((p) => p.phase === "pulling" || now - p.at < PULLS_KEEP)
    .sort((a, b) => (a.phase === "pulling") - (b.phase === "pulling") || a.at - b.at)
    .reverse();
}

// The running pulls together: how many, and how far where they said their sizes (null: not yet).
function pullsTotal() {
  const running = Object.values(PULLS.byReason).filter((p) => p.phase === "pulling");
  let cur = 0, tot = 0;
  for (const p of running) if (p.total > 0) { cur += p.current; tot += p.total; }
  return { count: running.length, pct: tot > 0 ? Math.min(100, Math.round((cur / tot) * 100)) : null, current: cur, total: tot };
}

// The job bar's part: how far the pulls are, and the panel's button ("" where none runs).
function jobbarPullsHTML() {
  const t = pullsTotal();
  if (!t.count) return "";
  const what = t.count === 1 ? __("Pulling an image") : __("Pulling {0} images", t.count);
  return `<button class="btn small-btn jobbar-pulls" data-pulls-open title="${esc(__("Where each image comes from, and how far"))}">${IC.download}${esc(what)}${t.pct !== null ? ` · ${t.pct}%` : ""}</button>`;
}

// One pull in the panel: why, what from where, how far; or how it ended.
function pullRowHTML(p) {
  const name = (r) => (typeof xpRegistryName === "function" ? xpRegistryName(r) : r);
  const pct = p.phase === "pulling" && typeof xpPullPercent === "function" ? xpPullPercent(p) : null;
  const state = p.phase === "done" ? `<span class="tag on">${__("pulled")}</span>`
    : p.phase === "error" ? `<span class="tag bad">${__("failed")}</span>` : `<span class="spinner"></span>`;
  const sizes = p.phase === "pulling" && p.total > 0 ? ` · ${(p.current / 1048576).toFixed(1)} / ${(p.total / 1048576).toFixed(1)} MB` : "";
  const layers = p.phase === "pulling" && p.layers > 0 ? ` · ${__("{0}/{1} layers", p.done, p.layers)}` : "";
  const tried = p.phase === "error" ? (PULLS.tried[pullKey(p.reason, p.image)] || []).map((t) => `<div class="small warn">${esc(name(t.registry))}: ${esc(t.error)}</div>`).join("") : "";
  return `<div class="pull-row"><div class="row">${state}<b class="small">${esc(pullReasonText(p.reason))}</b><span class="spacer" style="flex:1"></span>
      <span class="small dim">${esc(name(p.registry))}${p.loggedIn ? " " + esc(__("(logged in)")) : ""}${p.of > 1 ? ` · ${esc(__("{0} of {1}", p.attempt, p.of))}` : ""}</span></div>
    <div class="mono small">${esc(p.image)}${p.source && p.source !== p.image ? ` <span class="dim">← ${esc(p.source)}</span>` : ""}<span class="dim">${esc(layers)}${esc(sizes)}</span></div>
    ${pct !== null ? `<div class="bk-prog-bar"><div style="width:${pct}%"></div></div>` : ""}${tried}</div>`;
}

function pullsPanelHTML() {
  const list = pullsListed();
  const t = pullsTotal();
  const head = t.count ? __("{0} running", t.count) + (t.total > 0 ? ` · ${(t.current / 1048576).toFixed(1)} / ${(t.total / 1048576).toFixed(1)} MB` : "") : __("None running");
  return `<div class="pulls-head row"><b>${__("Pulls")}</b><span class="small dim">${esc(head)}</span><span class="spacer" style="flex:1"></span>
      <button class="link small" data-dk-tab="settings">${__("Registry settings")}</button><button class="btn icon small-btn" data-pulls-open title="${__("Close")}">✕</button></div>
    ${list.length ? list.map(pullRowHTML).join("") : `<div class="dim small">${__("No image pulled in the last minutes.")}</div>`}`;
}

function paintPulls() {
  let el = document.getElementById("pulls-panel");
  if (!PULLS.open) { if (el) el.remove(); return; }
  if (!el) {
    el = document.createElement("div");
    el.id = "pulls-panel";
    el.className = "pulls-panel";
    document.body.appendChild(el);
  }
  el.innerHTML = pullsPanelHTML();
}

// The pull of reason as it goes: a line and a bar ("" where none runs).
function pullProgressHTML(reason) {
  const p = Object.values(PULLS.byReason).find((x) => x.reason === reason && x.phase === "pulling");
  if (!p) return "";
  const pct = typeof xpPullPercent === "function" ? xpPullPercent(p) : null;
  const line = typeof xpPullLine === "function" ? xpPullLine(p) : p.text;
  const of = p.of > 1 ? ` · ${__("{0} of {1}", p.attempt, p.of)}` : "";
  return `<div class="bk-progress"><div class="bk-prog-line small dim"><span class="mono">${esc(p.image)}</span> · ${esc(line)}${esc(of)}</div>${pct !== null ? `<div class="bk-prog-bar"><div style="width:${pct}%"></div></div>` : ""}</div>`;
}

// The Configuration screen's Export menu items for the offline bundle: every image the workspace
// runs into one archive, and back on a computer that cannot pull them.
function bundleMenuHTML() {
  return `<button class="pop-item" data-action="export-images" data-compression="gzip">
      <span class="pt">${IC.download}${__("Export images (gzip)…")}</span>
      <span class="ps">${__("Every image the workspace runs in one .tar.gz, for a computer that cannot pull them. Every Docker opens it")}</span>
    </button>
    <button class="pop-item" data-action="export-images" data-compression="zstd">
      <span class="pt">${IC.download}${__("Export images (zstd)…")}</span>
      <span class="ps">${__("The same in one .tar.zst: often smaller and quicker to open. Without Rıhtım, docker load needs Docker 23.0 or later")}</span>
    </button>
    <button class="pop-item" data-action="import-images">
      <span class="pt">${IC.upload}${__("Import images…")}</span>
      <span class="ps">${__("Load such an archive here: its images are named as the workspace asks for them. How it is compressed is recognised")}</span>
    </button>`;
}

// docker save's command for the image, to run on a computer that can pull it.
function pullSaveCommand(image) {
  const file = String(image).replace(/^.*\//, "").replace(/[:@]/g, "-") + ".tar.gz";
  return `docker pull ${image} && docker save ${image} | gzip > ${file}`;
}

// The card of an image that could not be pulled: what each place said, and the ways out (a file,
// again, the registry settings). retry: the attributes of the button that tries again.
function pullErrorHTML(image, reason, retry) {
  const tried = PULLS.tried[pullKey(reason, image)] || [];
  const name = (r) => (typeof xpRegistryName === "function" ? xpRegistryName(r) : r);
  return `<div class="note error small pull-error"><b>${__("Could not pull {0}", `<span class="mono">${esc(image)}</span>`)}</b>
    ${tried.length ? `<ul>${tried.map((t) => `<li><span class="mono">${esc(name(t.registry))}</span>: ${esc(t.error)}</li>`).join("")}</ul>` : ""}
    <div class="row">
      <button class="btn small-btn primary" data-pull-load="${esc(image)}">${IC.upload}${__("Load from file…")}</button>
      ${retry ? `<button class="btn small-btn" ${retry}>${__("Try again")}</button>` : ""}
      <button class="btn small-btn" data-dk-tab="settings">${__("Registry settings")}</button>
      <button class="btn small-btn" data-pull-copy="${esc(pullSaveCommand(image))}" title="${esc(__("Run it on a computer that can pull it, then load the file here"))}">${__("Copy docker save command")}</button>
    </div></div>`;
}

async function pullLoadFile(image) {
  try {
    const ref = await api().LoadImageArchive(image);
    if (!ref) return; // no file chosen
    toast(__("Image loaded"), ref);
    if (state.view === "extensions" && typeof extRefresh === "function") extRefresh();
  } catch (e) {
    toast(__("Could not load the image"), String(e), "error");
  }
}

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-pull-load],[data-pull-copy],[data-pulls-open]");
  if (!el) return;
  if (el.dataset.pullsOpen !== undefined) { PULLS.open = !PULLS.open; return paintPulls(); }
  if (el.dataset.pullLoad) return pullLoadFile(el.dataset.pullLoad);
  if (el.dataset.pullCopy) {
    navigator.clipboard.writeText(el.dataset.pullCopy).then(() => toast(__("Copied"), el.dataset.pullCopy)).catch(() => {});
  }
});

if (window.runtime) {
  window.runtime.EventsOn("pull:progress", (st) => {
    if (!pullTrack(st)) return;
    if (state.view === "extensions" && typeof paintExtensions === "function") paintExtensions();
    if (typeof jobbarOutput === "function") jobbarOutput();
    paintPulls();
  });
}
