// The workspace's files as one project, with IntelliJ IDEA's keys (Cmd on macOS):
//   Shift Shift     search everywhere: services, files, actions and text, a tab for each
//   Ctrl+K          a service, with its state, image, address and load at a glance
//   Ctrl+N          a file by its name ("name:12" goes to line 12)
//   Ctrl+E          the files worked on last (at most 20), the one before the open file first
//   Ctrl+Shift+F    find a text in every file: the matches as they are typed, a preview of the one
//                   picked; Alt+C case, Alt+W whole words, Alt+X regex (as in IntelliJ)
//   Ctrl+Shift+R    the same with a line to replace: in the picked match's file, or in them all
// Enter opens the file at the match, in its service's Files tab (rihtim.yaml and .env in the
// configuration). The files are those the app opens: rihtim.yaml, .env and every file of a service, a
// mounted folder's whole tree (node_modules, .git and other tools' folders left out). The search runs
// in the app (Go), side by side, a newer one stopping the one before: typing never waits for it.
// Uses app.js's state, render, loadFile, canLeave... and editor.js's edGoto, highlight, langOf.
"use strict";

const GT_MAC = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent || "");
const GT_KEY = GT_MAC ? { mod: "⌘", shift: "⇧", alt: "⌥" } : { mod: "Ctrl+", shift: "Shift+", alt: "Alt+" };
const GT_RECENT_MAX = 20;
const GT_LIST_MAX = 200; // Ctrl+N rows shown

// The search's last query and options: the next Ctrl+Shift+F starts with them, as in IntelliJ.
const gtFind = { text: "", with: "", case: false, word: false, regex: false, mask: "", service: "" };
let gt = null; // the open popup: { kind: files | recent | find, ... }

// --- the files worked on last (Ctrl+E) ------------------------------------------------------------------

const gtRecentKey = () => "rihtim.recent:" + ((state.workspace && state.workspace.root) || "");

function gtRecent() {
  try { return JSON.parse(localStorage.getItem(gtRecentKey()) || "[]").filter((x) => x && (x.path || x.config)); } catch (e) { return []; }
}

const gtSame = (a, b) => (a.config && b.config ? a.config === b.config : !!a.path && a.path === b.path && !a.config && !b.config);

// recentTouch puts a file on top of the recent files: opened, or saved (edited: true). entry: { path,
// rel, service } for a service's file, { config: rihtim | env | file:<path>, rel } for one of the
// configuration's.
function recentTouch(entry) {
  if (!entry || !(entry.path || entry.config) || !state.workspace || !state.workspace.root) return;
  const before = gtRecent(), old = before.find((x) => gtSame(x, entry));
  const list = before.filter((x) => !gtSame(x, entry));
  // edited: saved from the app once at least (Ctrl+E's "edited only").
  list.unshift({ path: entry.path || "", rel: entry.rel || entry.path || "", service: entry.service || "", config: entry.config || "", edited: !!(entry.edited || (old && old.edited)) });
  try { localStorage.setItem(gtRecentKey(), JSON.stringify(list.slice(0, GT_RECENT_MAX))); } catch (e) { /* a nicety */ }
}

// gtCurrent: the file the screen shows.
function gtCurrent() {
  if (state.view === "service" && state.tab === "files" && state.files && state.files.path) return { path: state.files.path };
  if (state.view === "config" && state.configTab && state.configTab !== "example") return { config: state.configTab };
  return null;
}

// --- opening a file at a line ---------------------------------------------------------------------------

// gtWait: the textarea id once the screen shows the file (ok), or null after a few seconds.
function gtWait(id, ok) {
  return new Promise((resolve) => {
    let n = 0;
    const tick = () => {
      const ta = document.getElementById(id);
      if (ta && ok(ta)) return resolve(ta);
      if (++n > 200) return resolve(null);
      setTimeout(tick, 20);
    };
    tick();
  });
}

// gtList puts a file of a mounted folder past the 300 its tree lists in the tree, to open it.
function gtList(f, file) {
  if (!f.data || allFiles(f.data).some((x) => x.path === file.path)) return;
  const m = (f.data.mounts || []).find((m) => m.kind === "dir" && file.rel.startsWith(m.rel.replace(/\/$/, "") + "/"));
  if (!m) return;
  m.files.push({ path: file.path, rel: file.rel, name: file.rel.slice(m.rel.replace(/\/$/, "").length + 1), size: file.size || 0, text: file.text !== false, missing: false, generated: false, outside: false });
}

// gtOpen opens a file (a WorkspaceFile, or a recent file) and selects pos ({ line from 1, col, len }).
// A file at a line: a compose file's line belongs to the service whose entry holds it, which it opens at.
function gtAt(file, line) {
  const blocks = file.blocks || [];
  let owner = "";
  for (const b of blocks) if (b.line <= line) owner = b.service;
  return owner && owner !== file.service && svc(owner) ? { ...file, service: owner } : file;
}

async function gtOpen(file, pos) {
  gtClose();
  if (file.config) {
    state.view = "config";
    if (state.configTab !== file.config || !state.config) {
      state.configTab = file.config;
      if (!anyConfigDirty()) state.config = null;
    }
    render();
    const ta = await gtWait("config-text", () => state.view === "config" && state.config && state.configTab === file.config);
    if (ta && pos) edGoto(ta, pos.line, pos.col, pos.len);
    else if (ta) ta.focus();
    return;
  }
  if (!file.service || !svc(file.service)) return toast(__("Not found"), `${__("{0} is no longer a file of a service.", file.rel || file.path)}`, "error");
  if (state.selected !== file.service) {
    if (!(await canLeave(false))) return;
    resetService();
    state.selected = file.service;
  }
  const f = state.files;
  if (f.service === file.service && f.data) {
    if (f.path !== file.path) {
      if (!await canLeaveFile()) return;
      gtList(f, file);
      await loadFile(file.path);
    }
  } else {
    state.files = { root: state.workspace.root, service: file.service, data: null, path: file.path, want: file, content: null, draft: null, error: "", msg: "", open: {} };
  }
  state.view = "service";
  state.tab = "files";
  render();
  const ta = await gtWait("file-text", (ta) => state.files.path === file.path && state.files.draft !== null && ta.value === state.files.draft);
  if (ta && pos) edGoto(ta, pos.line, pos.col, pos.len);
  else if (ta) ta.focus();
}

// --- the popup ------------------------------------------------------------------------------------------

function gtClose() {
  if (!gt) return;
  if (gt.kind === "find" && gt.result && gt.result.matches.length) gtRemember();
  const back = gt.back, before = gt.before;
  gt = null;
  back.remove();
  if (before && before.isConnected && typeof before.focus === "function") before.focus();
}

function gtShell(kind, html) {
  const before = gt ? gt.before : document.activeElement;
  if (gt) gt.back.remove();
  const back = document.createElement("div");
  back.className = "modal-back gt-back";
  back.innerHTML = `<div class="gt-pop gt-${kind}" role="dialog" aria-modal="true">${html}
    ${["l", "r", "b", "lb", "rb"].map((e) => `<div class="gt-rs gt-rs-${e}" data-gt-rs="${e}"></div>`).join("")}</div>`;
  back.addEventListener("mousedown", (ev) => {
    if (ev.target === back) return gtClose();
    const h = ev.target.closest("[data-gt-rs]");
    if (h) return gtResize(ev, h.dataset.gtRs);
    if (ev.button === 0 && ev.target.closest(".gt-head") && !ev.target.closest("button, input, select, label")) gtDrag(ev);
  });
  back.addEventListener("dblclick", (ev) => {
    if (!ev.target.closest(".gt-head") || ev.target.closest("button, input, select, label")) return;
    gtSaveSize(kind, { x: 0, y: 0 });
    back.firstElementChild.style.transform = "";
  });
  document.body.appendChild(back);
  gt = { kind, key: kind, back, before, sel: 0, rows: [] };
  gtSize(back.firstElementChild, kind);
  return gt;
}

// --- the popups' size: dragged by an edge or a corner, as IntelliJ's; each kind keeps its own --------------

const GT_SIZE_KEY = "rihtim.popupSize";
const gtSizes = () => { try { return JSON.parse(localStorage.getItem(GT_SIZE_KEY) || "{}"); } catch (e) { return {}; } };

// gtSize gives a popup the size it was last left at, within the window.
function gtSize(pop, kind) {
  const z = gtSizes()[kind];
  if (!z) return;
  if (z.w) {
    pop.style.width = Math.min(z.w, window.innerWidth - 40) + "px";
    pop.style.height = Math.min(z.h, window.innerHeight - pop.getBoundingClientRect().top - 20) + "px";
    pop.style.maxHeight = "none";
  }
  if (z.x || z.y) {
    // Where it was moved to, its title kept in the window.
    const r = pop.getBoundingClientRect();
    const x = Math.max(-r.left - r.width + 120, Math.min(window.innerWidth - r.left - 120, z.x || 0));
    const y = Math.max(-r.top, Math.min(window.innerHeight - r.top - 40, z.y || 0));
    pop.style.transform = `translate(${x}px, ${y}px)`;
  }
}

// gtResize follows the mouse from an edge (l, r, b) or a corner (lb, rb) of the open popup. The popup
// stays centered: a side edge moves the other with it, so the edge stays under the mouse.
function gtResize(ev, edge) {
  ev.preventDefault();
  const pop = gt.back.firstElementChild, kind = gt.kind;
  const r0 = pop.getBoundingClientRect(), x0 = ev.clientX, y0 = ev.clientY;
  document.body.classList.add("gt-resizing", edge === "b" ? "gt-rs-v" : edge.length === 1 ? "gt-rs-h" : "gt-rs-d");
  const move = (e) => {
    let w = r0.width, h = r0.height;
    if (edge.includes("r")) w = r0.width + 2 * (e.clientX - x0);
    if (edge.includes("l")) w = r0.width - 2 * (e.clientX - x0);
    if (edge.includes("b")) h = r0.height + (e.clientY - y0);
    w = Math.max(380, Math.min(window.innerWidth - 20, w));
    h = Math.max(180, Math.min(window.innerHeight - r0.top - 10, h));
    pop.style.width = w + "px";
    pop.style.maxHeight = "none";
    if (edge !== "l" && edge !== "r") pop.style.height = h + "px";
  };
  const up = () => {
    window.removeEventListener("mousemove", move, true);
    window.removeEventListener("mouseup", up, true);
    document.body.classList.remove("gt-resizing", "gt-rs-v", "gt-rs-h", "gt-rs-d");
    const r = pop.getBoundingClientRect();
    gtSaveSize(kind, { w: Math.round(r.width), h: Math.round(r.height) });
    if (gt && gt.kind === "find") gtPreview();
  };
  window.addEventListener("mousemove", move, true);
  window.addEventListener("mouseup", up, true);
}

const gtDir = (rel) => (rel.includes("/") ? rel.slice(0, rel.lastIndexOf("/")) : "");
const gtWhere = (x) => (x.config ? __("configuration") : x.service ? (svc(x.service) || {}).label || x.service : "");

function gtSelect(i, scroll = true) {
  if (!gt || !gt.rows.length) return;
  gt.sel = Math.max(0, Math.min(gt.rows.length - 1, i));
  gt.back.querySelectorAll(".gt-row.sel").forEach((r) => r.classList.remove("sel"));
  const row = gt.back.querySelector(`.gt-row[data-i="${gt.sel}"]`);
  if (row) {
    row.classList.add("sel");
    if (scroll) row.scrollIntoView({ block: "nearest" });
  }
  if (gt.kind === "find") gtPreview();
}

// gtMove: the keys every list takes; true when the key was the list's.
function gtMove(ev) {
  const page = Math.max(1, Math.floor((gt.back.querySelector(".gt-list")?.clientHeight || 300) / 26) - 1);
  const to = { ArrowDown: gt.sel + 1, ArrowUp: gt.sel - 1, PageDown: gt.sel + page, PageUp: gt.sel - page }[ev.key];
  if (to === undefined || !gt.rows.length) return false;
  ev.preventDefault();
  gtSelect(gt.rows.length && (ev.key === "ArrowDown" || ev.key === "ArrowUp") ? (to + gt.rows.length) % gt.rows.length : to);
  return true;
}

// The match's letters, in bold.
function gtMark(text, hits) {
  if (!hits || !hits.length) return esc(text);
  const set = new Set(hits);
  let out = "";
  for (let i = 0; i < text.length; i++) out += set.has(i) ? `<b>${esc(text[i])}</b>` : esc(text[i]);
  return out;
}

// --- Ctrl+N: a file by its name ---------------------------------------------------------------------------

// gtScore: how well q matches a file (lower is better), and the letters it matched in its name or
// path; null when it does not. IntelliJ's way: the letters in order, at the name's start, after a
// separator or in a row better; a q with / goes by the path.
function gtScore(q, x) {
  const name = baseName(x.rel), byPath = q.includes("/");
  const hay = byPath ? x.rel : name, h = hay.toLowerCase();
  if (h === q) return { s: 0, hits: [...q].map((c, i) => i) };
  const at = h.indexOf(q);
  if (at >= 0) return { s: (at === 0 ? 1 : 3) + h.length / 1000, hits: [...q].map((c, i) => at + i) };
  const hits = [];
  let i = 0, gaps = 0, starts = 0;
  for (const c of q) {
    const j = h.indexOf(c, i);
    if (j < 0) return null;
    if (j > i) gaps++;
    if (j === 0 || /[-_./ ]/.test(hay[j - 1]) || (hay[j] !== h[j] && hay[j - 1] === h[j - 1])) starts++;
    hits.push(j);
    i = j + 1;
  }
  return { s: 5 + gaps - starts * 0.5 + h.length / 1000, hits };
}

async function gtFiles() {
  const g = gtShell("files", `<div class="gt-head"><span class="gt-title">${__("Files")}</span><span class="gt-sub">${kmShort("nav.gotoFile")}</span></div>
    <input type="text" class="gt-q" placeholder="${__("File name (name:line goes to the line)")}" spellcheck="false" autocomplete="off">
    <div class="gt-list">${loadingNote(__("Reading the files…"))}</div>`);
  const q = g.back.querySelector(".gt-q");
  q.focus();
  try {
    g.files = await api().WorkspaceFiles();
  } catch (e) {
    if (gt === g) g.back.querySelector(".gt-list").innerHTML = `<div class="note error">${esc(e)}</div>`;
    return;
  }
  if (gt !== g) return;
  q.addEventListener("input", () => gtFilesPaint());
  gtFilesPaint();
}

function gtFilesPaint() {
  const g = gt, list = g.back.querySelector(".gt-list");
  const raw = g.back.querySelector(".gt-q").value.trim();
  const m = raw.match(/^(.*?)(?::(\d+))?$/);
  const q = m[1].toLowerCase().replace(/\\/g, "/");
  g.line = m[2] ? parseInt(m[2], 10) : 0;
  let rows;
  if (!q) rows = g.files.map((x) => ({ x, hits: [], phits: [] }));
  else {
    rows = [];
    for (const x of g.files) {
      const r = gtScore(q, x);
      if (r) rows.push({ x, s: r.s, hits: q.includes("/") ? [] : r.hits, phits: q.includes("/") ? r.hits : [] });
    }
    rows.sort((a, b) => a.s - b.s || a.x.rel.length - b.x.rel.length || a.x.rel.localeCompare(b.x.rel));
  }
  const more = rows.length - GT_LIST_MAX;
  g.rows = rows.slice(0, GT_LIST_MAX);
  g.sel = 0;
  list.innerHTML = g.rows.length
    ? g.rows.map((r, i) => {
      const name = baseName(r.x.rel), dir = gtDir(r.x.rel), off = dir ? dir.length + 1 : 0;
      const dirHTML = r.phits.length ? gtMark(dir, r.phits.filter((k) => k < dir.length)) : esc(dir);
      const nameHTML = r.phits.length ? gtMark(name, r.phits.filter((k) => k >= off).map((k) => k - off)) : gtMark(name, r.hits);
      return `<div class="gt-row ${i === 0 ? "sel" : ""}" data-i="${i}">${fileIcon(name)}<span class="gt-name">${nameHTML}</span>
        <span class="gt-dir">${dirHTML}</span><span class="gt-where">${esc(gtWhere(r.x))}</span></div>`;
    }).join("") + (more > 0 ? `<div class="gt-more">${__("… {0} more: type more of the name", more)}</div>` : "")
    : `<div class="gt-empty">${g.files.length ? __("Nothing found") : __("The workspace has no files the app opens")}</div>`;
}

// --- Ctrl+K: a service -------------------------------------------------------------------------------------

function gtServices() {
  if (typeof enOn === "function" && enOn()) return enJump();
  const g = gtShell("services", `<div class="gt-head"><span class="gt-title">${__("Services")}</span><span class="gt-sub">${kmShort("nav.services")}</span></div>
    <input type="text" class="gt-q" placeholder="${__("Service name, image or profile")}" spellcheck="false" autocomplete="off">
    <div class="gt-list"></div>`);
  const q = g.back.querySelector(".gt-q");
  q.addEventListener("input", () => gtServicesPaint());
  gtServicesPaint(true);
  q.focus();
}

// gtFacts: a service's small facts, for its row: image, where it answers, its load.
function gtFacts(s) {
  const out = [];
  if (s.built) out.push(s.image && s.image.exists ? `${s.image.ref || s.desiredRef || ""}${s.image.revision ? " @ " + s.image.revision.slice(0, 7) : ""}` : `${__("not built")}${s.desiredRef ? " · " + s.desiredRef : ""}`);
  else if (s.imageName) out.push(s.imageName);
  if (s.where === "host" && s.localPort) out.push(`${__("your process :")}${s.localPort}`);
  else if (s.url) out.push(s.url.replace(/^https?:\/\//, "").replace(/\/$/, ""));
  const st = state.stats && state.stats[s.name];
  if (st && st.cpu) out.push(`${__("CPU {0} · {1}", st.cpu, st.memory)}`);
  if (s.envOverrides) out.push(`${__("{0} variable{1} changed", s.envOverrides, s.envOverrides > 1 ? "s" : "")}`);
  return out;
}

function gtServicesPaint(first = false) {
  const g = gt, list = g.back.querySelector(".gt-list");
  const q = g.back.querySelector(".gt-q").value.trim().toLowerCase();
  const all = state.services || [];
  let rows = all.map((s, i) => ({ s, i, hits: [], r: { s: 0 } }));
  if (q) {
    rows = rows.map((row) => {
      const s = row.s;
      const r = gtScore(q, { rel: s.label }) || (s.name !== s.label && gtScore(q, { rel: s.name }));
      if (r) return { ...row, r, hits: gtScore(q, { rel: s.label }) ? r.hits : [] };
      // The image, a profile, the address: found too, after the names.
      const more = [s.imageName, s.image && s.image.ref, s.url, ...(s.profiles || [])].filter(Boolean).join(" ").toLowerCase();
      return more.includes(q) ? { ...row, r: { s: 50 } } : null;
    }).filter(Boolean).sort((a, b) => a.r.s - b.r.s || a.i - b.i);
  }
  g.rows = rows;
  g.sel = Math.max(0, first ? rows.findIndex((r) => r.s.name === state.selected) : 0);
  list.innerHTML = rows.length
    ? rows.map(({ s, hits }, i) => {
      const w = displayWhere(s), hidden = typeof profileHidden === "function" && profileHidden(s);
      const status = w === "starting" ? __("Starting") : WHERE[s.where] || s.where;
      const facts = gtFacts(s);
      return `<div class="gt-row gt-svc ${i === g.sel ? "sel" : ""} ${s.name === state.selected ? "cur" : ""}" data-i="${i}">
        <span class="dot ${w}"></span>
        <span class="gt-svc-main"><span class="gt-svc-top"><span class="gt-name">${gtMark(s.label, hits)}</span>${s.label !== s.name ? `<span class="gt-dir">${esc(s.name)}</span>` : ""}</span>
          ${facts.length ? `<span class="gt-svc-facts">${facts.map(esc).join(" · ")}</span>` : ""}</span>
        <span class="gt-svc-side"><span class="gt-svc-st ${w}">${esc(status)}</span>
          ${(s.profiles || []).map((p) => `<span class="tag ${hidden ? "" : "on"}">${esc(p)}</span>`).join("")}</span></div>`;
    }).join("")
    : `<div class="gt-empty">${all.length ? __("No matching service") : __("The workspace has no services yet")}</div>`;
  const sel = list.querySelector(".gt-row.sel");
  if (sel) sel.scrollIntoView({ block: "nearest" });
}

// --- Ctrl+E: the files worked on last --------------------------------------------------------------------

function gtRecentOpen() {
  const g = gtShell("recent", `<div class="gt-head"><span class="gt-title">${__("Recent Files")}</span><span class="gt-sub">${__("{0} · the last {1}", kmShort("nav.recentFiles"), GT_RECENT_MAX)}</span><span class="spacer"></span>
      <label class="check gt-sub" title="${__("Only the files saved from the app ({0} again)", kmShort("nav.recentFiles"))}"><input type="checkbox" class="gt-edited"> ${__("Show edited only")}</label></div>
    <input type="text" class="gt-q" placeholder="${__("Type to filter")}" spellcheck="false" autocomplete="off">
    <div class="gt-list"></div>`);
  const q = g.back.querySelector(".gt-q");
  g.all = gtRecent();
  q.addEventListener("input", () => gtRecentPaint());
  g.back.querySelector(".gt-edited").addEventListener("change", () => { gtRecentPaint(); q.focus(); });
  gtRecentPaint(true);
  q.focus();
}

// gtEditedOnly: Ctrl+E on the open popup shows the edited files only, or all again.
function gtEditedOnly() {
  const box = gt.back.querySelector(".gt-edited");
  box.checked = !box.checked;
  gtRecentPaint();
}

function gtRecentPaint(first = false) {
  const g = gt, list = g.back.querySelector(".gt-list");
  const q = g.back.querySelector(".gt-q").value.trim().toLowerCase();
  const cur = gtCurrent();
  const edited = g.back.querySelector(".gt-edited").checked;
  g.rows = g.all.filter((x) => !edited || x.edited).map((x) => ({ x, r: q ? gtScore(q, { rel: x.rel || x.config }) : { hits: [] } })).filter((r) => r.r);
  // As in IntelliJ, the file before the open one is picked: Ctrl+E, Enter goes back to it.
  g.sel = first && !q && g.rows.length > 1 && cur && gtSame(g.rows[0].x, cur) ? 1 : 0;
  list.innerHTML = g.rows.length
    ? g.rows.map((r, i) => {
      const rel = r.x.rel || r.x.config, name = baseName(rel);
      const open = cur && gtSame(r.x, cur);
      return `<div class="gt-row ${i === g.sel ? "sel" : ""}" data-i="${i}">${fileIcon(name)}<span class="gt-name">${q && !rel.includes("/") ? gtMark(name, r.r.hits) : esc(name)}</span>
        <span class="gt-dir">${esc(gtDir(rel))}</span><span class="gt-where">${open ? __("open · ") : ""}${esc(gtWhere(r.x))}</span></div>`;
    }).join("")
    : `<div class="gt-empty">${edited && !q ? __("No file saved from the app yet") : g.all.length ? __("Nothing found") : __("No file opened yet in this workspace")}</div>`;
}

// --- Ctrl+Shift+F / Ctrl+Shift+R: find and replace in files ------------------------------------------------
// As IntelliJ's: the scope (every file, the configuration, one service) and a file mask narrow the
// search; an editor's unsaved text is searched in place of its file's. A match is left out of the list
// with Delete (or its ×), and Replace changes the picked match only, Replace in file the file's listed
// ones, Replace All every one listed. Alt+↑ / Alt+↓ (or the ⌕ icon) go through the last searches.

const GT_HISTORY_KEY = "rihtim.findHistory";
const GT_HISTORY_MAX = 20;
const gtHistory = () => { try { return JSON.parse(localStorage.getItem(GT_HISTORY_KEY) || "[]"); } catch (e) { return []; } };

// gtRemember puts the search on top of the history.
function gtRemember() {
  const t = gtFind.text;
  if (!t) return;
  const list = [t, ...gtHistory().filter((x) => x !== t)].slice(0, GT_HISTORY_MAX);
  try { localStorage.setItem(GT_HISTORY_KEY, JSON.stringify(list)); } catch (e) { /* a nicety */ }
}

// gtDrafts: the texts the editors hold unsaved, by path (the search reads them in place of the files').
function gtDrafts(files) {
  const out = {};
  const f = state.files;
  if (f && f.path && f.draft != null && f.draft !== f.content) out[f.path] = f.draft;
  const c = state.config, d = state.configDraft;
  if (c && d && files) {
    for (const [k, v] of Object.entries(d)) {
      if (v === c[k]) continue;
      const x = k === "rihtim" || k === "env" ? files.find((x) => x.config === k)
        : k.startsWith("file:") ? files.find((x) => x.rel === k.slice(5).replace(/^\.\//, "")) : null;
      if (x) out[x.path] = v;
    }
  }
  return out;
}

const gtQuery = (drafts) => ({ text: gtFind.text, case: gtFind.case, word: gtFind.word, regex: gtFind.regex, mask: gtFind.mask, service: gtFind.service, drafts: drafts || {} });

function gtFindOpen(replace) {
  // The editor's selection (one line) is what to find, as in IntelliJ.
  const a = document.activeElement;
  if (a && a.classList && a.classList.contains("code-input") && a.selectionEnd > a.selectionStart) {
    const s = shown(a).slice(a.selectionStart, a.selectionEnd);
    if (!s.includes("\n") && s.length < 300) gtFind.text = s;
  }
  if (gtFind.service && gtFind.service !== "@config" && !svc(gtFind.service)) gtFind.service = "";
  const tog = (k, label, title, key) => `<button class="gt-tog ${gtFind[k] ? "on" : ""}" data-gt-tog="${k}" title="${title} (${GT_KEY.alt}${key})">${label}</button>`;
  const scopes = [["", __("All files")], ["@config", __("Configuration")], ...(state.services || []).map((s) => [s.name, s.label])];
  const g = gtShell("find", `<div class="gt-head"><span class="gt-title">${replace ? __("Replace in Files") : __("Find in Files")}</span><span class="gt-sub gt-count"></span><span class="spacer"></span>
      <span class="gt-sub">${__("{0} find · {1} replace", kmShort("nav.findInFiles"), kmShort("nav.replaceInFiles"))}</span></div>
    <div class="gt-frow">
      <label>${__("In")} <select class="gt-scope">${scopes.map(([v, l]) => `<option value="${esc(v)}" ${v === gtFind.service ? "selected" : ""}>${esc(l)}</option>`).join("")}</select></label>
      <label>${__("File mask")} <input type="text" class="gt-mask" placeholder="${__("*.yml, !*.env")}" spellcheck="false" autocomplete="off"></label>
    </div>
    <div class="gt-qrow"><button class="gt-ico gt-hist-btn" data-gt-history title="${__("The last searches ({0}↑ / {1}↓)", GT_KEY.alt, GT_KEY.alt)}">⌕▾</button><input type="text" class="gt-q" placeholder="${__("Text to find")}" spellcheck="false" autocomplete="off">
      ${tog("case", "Cc", __("Match case"), "C")}${tog("word", "W", __("Words"), "W")}${tog("regex", ".*", __("Regex"), "X")}</div>
    ${replace ? `<div class="gt-qrow"><span class="gt-ico">⇄</span><input type="text" class="gt-rq" placeholder="${__("Replace with (Enter: the picked match)")}" spellcheck="false" autocomplete="off">
      <button class="btn" data-gt-replace="one" title="${__("The picked match only, then the next (Enter)")}">${__("Replace")}</button>
      <button class="btn" data-gt-replace="file" title="${__("The matches listed in the picked match's file")}">${__("Replace in file")}</button>
      <button class="btn primary" data-gt-replace="all" title="${__("Every match listed ({0}{1}Enter)", GT_KEY.mod, GT_KEY.alt)}">${__("Replace All")}</button></div>` : ""}
    <div class="gt-list" tabindex="-1"></div>
    <div class="gt-preview"></div>`);
  g.replace = replace;
  g.key = replace ? "replace" : "find";
  g.seq = 0;
  g.hist = -1;
  g.texts = new Map();
  g.excluded = new Set();
  const q = g.back.querySelector(".gt-q"), mask = g.back.querySelector(".gt-mask");
  q.value = gtFind.text;
  mask.value = gtFind.mask;
  if (replace) g.back.querySelector(".gt-rq").value = gtFind.with;
  q.addEventListener("input", () => { gtFind.text = q.value; g.hist = -1; gtFindRun(); });
  mask.addEventListener("input", () => { gtFind.mask = mask.value; gtFindRun(); });
  g.back.querySelector(".gt-scope").addEventListener("change", (ev) => { gtFind.service = ev.target.value; gtFindRun(0); });
  if (replace) g.back.querySelector(".gt-rq").addEventListener("input", (ev) => { gtFind.with = ev.target.value; });
  q.focus();
  q.select();
  gtFindRun(0);
}

// The match a row is, as a key (the left-out ones are kept by it while the search runs again).
const gtMatchKey = (m) => `${m.path}\n${m.line}\n${m.col}`;

function gtFindRun(delay = 120, keepSel = false) {
  const g = gt;
  clearTimeout(g.timer);
  const seq = ++g.seq;
  const count = g.back.querySelector(".gt-count"), list = g.back.querySelector(".gt-list");
  if (!gtFind.text) {
    g.rows = [];
    g.result = null;
    count.textContent = "";
    list.innerHTML = `<div class="gt-empty">${__("Type to find in rihtim.yaml, .env and every file of the services")}</div>`;
    g.back.querySelector(".gt-preview").innerHTML = "";
    return;
  }
  count.innerHTML = `<span class="spinner"></span>`;
  g.timer = setTimeout(async () => {
    if (!g.files) {
      try { g.files = await api().WorkspaceFiles(); } catch (e) { g.files = []; }
      if (gt !== g || g.seq !== seq) return;
    }
    const drafts = gtDrafts(g.files);
    let r;
    try {
      r = await api().FindInFiles(gtQuery(drafts));
    } catch (e) {
      if (gt !== g || g.seq !== seq) return; // a newer search stopped this one
      g.rows = [];
      g.result = null;
      count.textContent = "";
      list.innerHTML = `<div class="gt-empty error">${esc(e)}</div>`;
      g.back.querySelector(".gt-preview").innerHTML = "";
      return;
    }
    if (gt !== g || g.seq !== seq) return;
    g.byPath = new Map(g.files.map((x) => [x.path, x]));
    g.drafts = drafts;
    g.result = r;
    g.texts = new Map(Object.entries(drafts));
    gtFindPaint(keepSel ? g.sel : 0);
  }, delay);
}

function gtFindPaint(sel = 0) {
  const g = gt, r = g.result;
  g.rows = r.matches.filter((m) => !g.excluded.has(gtMatchKey(m))).map((m) => ({ m, x: gtAt(g.byPath.get(m.path) || { path: m.path, rel: m.path }, m.line) }));
  const n = g.rows.length, out = r.matches.length - n;
  const files = new Set(g.rows.map((row) => row.m.path)).size;
  g.back.querySelector(".gt-count").textContent = n || out
    ? `${r.truncated ? __("over {0} matches in {1}+ files", n, files) : __("{0} match{1} in {2} file{3}", n, n === 1 ? "" : "es", files, files === 1 ? "" : "s")}${out ? ` ${__("· {0} left out", out)}` : ""}`
    : (r.searched === 1 ? __("no match in {0} file", 1) : __("no match in {0} files", r.searched));
  g.sel = Math.max(0, Math.min(sel, n - 1));
  const list = g.back.querySelector(".gt-list");
  list.innerHTML = n
    ? g.rows.map(({ m, x }, i) => {
      const p = m.preview;
      const line = `${esc(p.slice(0, m.pstart))}<mark>${esc(p.slice(m.pstart, m.pstart + m.plen))}</mark>${esc(p.slice(m.pstart + m.plen))}`;
      const unsaved = g.drafts && m.path in g.drafts;
      return `<div class="gt-row ${i === g.sel ? "sel" : ""}" data-i="${i}"><span class="gt-line">${line}</span>
        <span class="gt-file" title="${esc(x.rel)}${unsaved ? __(" · unsaved changes searched") : ""}">${unsaved ? "● " : ""}${esc(baseName(x.rel))} <span class="gt-ln">${m.line}</span></span>
        <button class="gt-x" data-gt-exclude="${i}" title="${__("Leave it out of the list (Delete)")}">×</button></div>`;
    }).join("") + (r.truncated ? `<div class="gt-more">${__("The first {0} matches: make the search narrower to see the rest", r.matches.length)}</div>` : "")
    : `<div class="gt-empty">${out ? __("Every match is left out") : __("Nothing found")}</div>`;
  const row = list.querySelector(".gt-row.sel");
  if (row && sel) row.scrollIntoView({ block: "nearest" });
  gtPreview();
}

// gtExclude leaves the picked match out of the list (and out of a replace).
function gtExclude(i = gt.sel) {
  const g = gt, row = g.rows[i];
  if (!row) return;
  g.excluded.add(gtMatchKey(row.m));
  gtFindPaint(i);
}

// gtPreview shows the picked match in its file: the lines around it, colored as in the editor.
async function gtPreview() {
  const g = gt, row = g.rows[g.sel], box = g.back.querySelector(".gt-preview");
  if (!box) return;
  if (!row) { box.innerHTML = ""; return; }
  const { m, x } = row;
  let text = g.texts.get(m.path);
  if (text === undefined) {
    try { text = await api().SearchPreview(m.path); } catch (e) { text = null; }
    if (gt !== g) return;
    g.texts.set(m.path, text);
    if (g.rows[g.sel] !== row) return;
  }
  const lang = langOf(x.rel);
  const lines = text === null ? [] : text.split("\n");
  const from = Math.max(0, m.line - 1 - 40), to = Math.min(lines.length, m.line - 1 + 40);
  let html = "";
  for (let i = from; i < to; i++) {
    const l = lines[i].replace(/\r$/, "");
    const body = i === m.line - 1
      ? `${highlight(l.slice(0, m.col), lang, false)}<mark>${esc(l.slice(m.col, m.col + m.len))}</mark>${highlight(l.slice(m.col + m.len), lang, false)}`
      : highlight(l, lang, false);
    html += `<div class="gt-pl ${i === m.line - 1 ? "hit" : ""}"><span class="gt-pn">${i + 1}</span><span class="gt-pt">${body || " "}</span></div>`;
  }
  const unsaved = g.drafts && m.path in g.drafts;
  box.innerHTML = `<div class="gt-ph">${fileIcon(baseName(x.rel))}<span class="mono">${esc(x.rel)}</span>${unsaved ? `<span class="tag">${__("unsaved")}</span>` : ""}<span class="spacer"></span><span class="dim small">${esc(gtWhere(x))}${x.readOnly ? __(" · read-only") : ""}</span></div>
    <div class="gt-pcode">${html || `<div class="gt-empty">${__("Cannot be read")}</div>`}</div>`;
  const code = box.querySelector(".gt-pcode"), hit = code.querySelector(".gt-pl.hit");
  if (hit) code.scrollTop = Math.max(0, hit.offsetTop - code.clientHeight / 3);
}

// gtReplace replaces the matches listed: one (the picked), file (the picked one's file) or all.
async function gtReplace(scope) {
  const g = gt;
  if (!g || !g.result || !g.rows.length) return;
  const row = g.rows[g.sel];
  const rows = scope === "one" ? [row] : scope === "file" ? g.rows.filter((r) => r.m.path === row.m.path) : g.rows;
  const kept = rows.filter((r) => !r.x.readOnly);
  if (!kept.length) return toast(__("Read-only"), __("Rıhtım does not write generated files or files out of the workspace."), "error");
  if (serviceDirty() || anyConfigDirty()) {
    return toast(__("Unsaved changes"), __("Save or revert the open editor's changes first: the replace writes the files on disk."), "error");
  }
  const byPath = new Map();
  for (const r of kept) {
    if (!byPath.has(r.m.path)) byPath.set(r.m.path, []);
    byPath.get(r.m.path).push({ line: r.m.line, col: r.m.col });
  }
  const targets = [...byPath].map(([path, at]) => ({ path, at }));
  if (scope !== "one") {
    const skipped = new Set(rows.filter((r) => r.x.readOnly).map((r) => r.m.path)).size;
    const what = `${__("{0} match{1} in {2} file", kept.length, kept.length > 1 ? "es" : "", targets.length)}${targets.length > 1 ? "s" : ""}`;
    const note = [
      `${__("\"{0}\" becomes \"{1}\".", gtFind.text, gtFind.with)}`,
      skipped ? (skipped > 1 ? __("{0} read-only files are left out.", skipped) : __("1 read-only file is left out.")) : "",
      g.excluded.size ? __("The matches you left out of the list stay as they are.") : "",
      scope === "all" && g.result.truncated ? __("Only the matches listed are changed: the search found more than it lists.") : "",
      __("A file whose new text no longer reads as YAML, JSON or env is left as it was."),
    ].filter(Boolean).join("\n\n");
    g.back.style.visibility = "hidden";
    const ok = await askConfirm(`${__("Replace {0}?", what)}`, note, { ok: __("Replace"), danger: false });
    if (gt !== g) return;
    g.back.style.visibility = "";
    g.back.querySelector(".gt-rq").focus();
    if (!ok) return;
  }
  gtRemember();
  let r;
  try {
    r = await api().ReplaceInFiles(gtQuery(), gtFind.with, targets, state.workspace.root);
  } catch (e) {
    return toast(__("Not replaced"), String(e), "error");
  }
  if (r.files && scope !== "one") toast(__("Replaced"), `${__("{0} match{1} in {2} file{3}.", r.replaced, r.replaced === 1 ? "" : "es", r.files, r.files === 1 ? "" : "s")}`);
  if (r.errors.length) toast(r.files ? __("Some files were left as they were") : __("Nothing replaced"), r.errors.join("\n"), "error");
  // What the screen shows of the files, read again.
  state.config = null;
  state.yaml = { service: null };
  const f = state.files;
  if (f && f.path && f.data && f.service) await loadFile(f.path);
  if (gt !== g) return;
  render();
  // One replaced: the next match is picked, where this one was.
  gtFindRun(0, scope === "one");
}

// gtHistoryStep goes through the last searches: dir 1 older, -1 newer.
function gtHistoryStep(dir) {
  const g = gt, list = gtHistory();
  if (!list.length) return;
  g.hist = Math.max(-1, Math.min(list.length - 1, g.hist + dir));
  const q = g.back.querySelector(".gt-q");
  q.value = gtFind.text = g.hist < 0 ? "" : list[g.hist];
  gtFindRun(0);
}

// gtHistoryMenu shows the last searches under the ⌕ icon.
function gtHistoryMenu() {
  const g = gt, old = g.back.querySelector(".gt-hist");
  if (old) return old.remove();
  const list = gtHistory();
  const row = g.back.querySelector(".gt-hist-btn").closest(".gt-qrow");
  const menu = document.createElement("div");
  menu.className = "gt-hist";
  menu.innerHTML = list.length ? list.map((t, i) => `<button class="gt-hist-item" data-gt-hist="${i}">${esc(t)}</button>`).join("") : `<div class="gt-empty">${__("No search yet")}</div>`;
  row.appendChild(menu);
}

function gtFindKey(ev) {
  const g = gt;
  if (ev.altKey && !ev.ctrlKey && !ev.metaKey) {
    const k = { KeyC: "case", KeyW: "word", KeyX: "regex" }[ev.code];
    if (k) { ev.preventDefault(); return gtToggle(k); }
    if ((ev.key === "ArrowUp" || ev.key === "ArrowDown") && ev.target.classList.contains("gt-q")) {
      ev.preventDefault();
      return gtHistoryStep(ev.key === "ArrowUp" ? 1 : -1);
    }
    if (ev.key === "Delete") { ev.preventDefault(); return gtExclude(); }
  }
  // In the list (a row clicked): Delete leaves the match out.
  if ((ev.key === "Delete" || ev.key === "Backspace") && ev.target.classList.contains("gt-list")) { ev.preventDefault(); return gtExclude(); }
  if (ev.key === "Tab" && g.replace && (ev.target.classList.contains("gt-q") || ev.target.classList.contains("gt-rq"))) {
    ev.preventDefault();
    const o = g.back.querySelector(ev.target.classList.contains("gt-q") ? ".gt-rq" : ".gt-q");
    o.focus();
    o.select();
    return;
  }
  if (ev.key === "Enter" && ev.target.classList.contains("gt-rq") && (ev.ctrlKey || ev.metaKey) && ev.altKey) { ev.preventDefault(); return gtReplace("all"); }
  if (ev.key === "Enter" && ev.target.classList.contains("gt-rq")) { ev.preventDefault(); return gtReplace("one"); }
  if (ev.target.tagName === "SELECT") return;
  if (gtMove(ev)) return;
  if (ev.key === "Enter") { ev.preventDefault(); return gtPick(); }
}

function gtToggle(k) {
  gtFind[k] = !gtFind[k];
  const b = gt.back.querySelector(`[data-gt-tog="${k}"]`);
  if (b) b.classList.toggle("on", gtFind[k]);
  gtFindRun(0);
}

// --- Shift Shift: search everywhere -------------------------------------------------------------------------
// As IntelliJ's Search Everywhere: one box over the services, the files, the app's actions and the
// files' text, with a tab for each and All for the first few of each but the text. Tab / Shift+Tab go
// from tab to tab; the tab last used opens next time.

const GT_TABS = [["all", __("All")], ["services", __("Services")], ["files", __("Files")], ["actions", __("Actions")], ["text", __("Text")]];
const gtEvery = { tab: "all", q: "" };

// gtActions: what the app does, by name: its screens, the stack's buttons, the popups, the open
// service's tabs. ws: only with a workspace open.
function gtActions() {
  const click = (sel) => () => { const el = document.querySelector(sel); if (el && !el.disabled) el.click(); };
  const out = [
    { ws: true, label: __("Start all"), hint: __("every service that is on"), run: click('[data-action="up"]') },
    { ws: true, label: __("Update all"), hint: __("rebuild and pull, then restart"), run: click('[data-action="update-all"]') },
    { ws: true, label: __("Restart the stack…"), hint: __("optionally deleting its data"), run: click('[data-action="restart-stack"]') },
    { ws: true, label: __("Stop the stack"), hint: __("keeping its data"), run: click('[data-action="down"]') },
    { label: __("Docker"), hint: __("screen: containers, images, volumes, disk"), run: click('[data-view="docker"]') },
    { label: __("Extensions"), hint: "screen", run: click('[data-view="extensions"]') },
    ...(state.workspace?.gatewayKind === "traefik" ? [{ ws: true, label: "Traefik Studio", hint: __("The gateway's requests, and extra routes on it"), run: () => openTrafficStudio() }] : []),
    { label: __("Tools"), hint: __("screen: certificate generator"), run: () => { state.view = "tools"; render(); } },
    { label: __("Certificate Generator"), hint: __("Tools: a certificate and key signed by your root CA"), run: () => { if (typeof TL === "object") TL.tool = "cert"; state.view = "tools"; render(); } },
    { ws: true, label: __("Workspace Tools"), hint: __("Tools: dependency map, environments, API explorer, chaos test, snapshots"), run: () => { if (typeof TL === "object") TL.tool = "lab"; state.view = "tools"; render(); } },
    { label: __("Activity"), hint: __("screen: tasks and audit log"), run: click('[data-view="activity"]') },
    { label: __("App Logs"), hint: __("Activity: what Rıhtım itself did, its warnings and errors"), run: () => { state.view = "activity"; state.activityTab = "app"; render(); } },
    { ws: true, label: __("Performance"), hint: __("screen: CPU, memory, database connections and queries of the services"), run: click('[data-view="performance"]') },
    { label: __("Workspace Terminal"), hint: `${__("local shell in active workspace")}${kmShort("view.terminal") ? " · " + kmShort("view.terminal") : ""}`, run: () => { if (typeof toggleHostTerminal === "function") toggleHostTerminal(); } },
    { label: __("Open External Terminal"), hint: __("launch system terminal window in active workspace"), run: () => { if (typeof htOpenExternal === "function") htOpenExternal(); } },
    { ws: true, label: __("Configuration"), hint: __("screen: rihtim.yaml and .env"), run: click('[data-view="config"]') },
    { label: __("Workspaces"), hint: __("screen: manage and import workspaces"), run: () => { state.view = "workspaces"; render(); } },
    { label: __("Switch workspace"), hint: kmShort("nav.workspaces"), run: () => { if (typeof toggleWsMenu === "function") toggleWsMenu(true); } },
    { label: __("App Settings"), hint: `${__("General, Appearance, Keymap")}${kmShort("view.settings") ? " · " + kmShort("view.settings") : ""}`, run: () => { state.view = "settings"; render(); } },
    { label: __("Appearance (Theme & Text Size)"), hint: __("App Settings › Appearance"), run: () => { if (typeof PF === "object") PF.tab = "appearance"; state.view = "settings"; render(); } },
    { label: __("Keymap"), hint: __("App Settings › Keymap: change the shortcuts"), run: () => { if (typeof PF === "object") PF.tab = "keymap"; state.view = "settings"; render(); } },
    { ws: true, label: __("Switch to Docker"), hint: __("All containers, without a workspace"), run: () => openDockerView() },
    { ws: true, label: __("Find in Files"), hint: kmShort("nav.findInFiles"), run: () => gtFindOpen(false) },
    { ws: true, label: __("Replace in Files"), hint: kmShort("nav.replaceInFiles"), run: () => gtFindOpen(true) },
    { ws: true, label: __("Go to File"), hint: kmShort("nav.gotoFile"), run: () => gtFiles() },
    { ws: true, label: __("Recent Files"), hint: kmShort("nav.recentFiles"), run: () => gtRecentOpen() },
    { ws: true, label: __("Go to Service"), hint: kmShort("nav.services"), run: () => gtServices() },
  ];
  const s = svc(state.selected);
  if (s) {
    for (const [tab, name, off] of serviceTabs(s)) {
      if (off) continue;
      out.push({ label: `${s.label}: ${name}`, hint: __("the open service's tab"), run: () => { state.view = "service"; state.tab = tab; render(); } });
    }
  }
  return out;
}

function gtAllOpen() {
  const tabs = GT_TABS.map(([k, l]) => `<button class="gt-tab ${k === gtEvery.tab ? "on" : ""}" data-gt-tab="${k}">${l}</button>`).join("");
  const g = gtShell("all", `<div class="gt-head gt-tabs">${tabs}<span class="spacer"></span><span class="gt-sub">${__("{0} · Tab: next tab", kmShort("nav.searchEverywhere"))}</span></div>
    <input type="text" class="gt-q" placeholder="${__("Services, files, actions and text")}" spellcheck="false" autocomplete="off">
    <div class="gt-list"></div>`);
  g.seq = 0;
  g.text = new Map(); // query -> its text matches
  const q = g.back.querySelector(".gt-q");
  q.value = gtEvery.q;
  q.addEventListener("input", () => { gtEvery.q = q.value; gtAllPaint(); });
  q.focus();
  q.select();
  api().WorkspaceFiles().then((files) => { if (gt === g) { g.files = files; gtAllPaint(); } }, () => { if (gt === g) g.files = []; });
  gtAllPaint();
}

function gtAllTab(tab) {
  gtEvery.tab = tab;
  gt.back.querySelectorAll(".gt-tab").forEach((b) => b.classList.toggle("on", b.dataset.gtTab === tab));
  gtAllPaint();
  gt.back.querySelector(".gt-q").focus();
}

// gtRank: the items q matches, best first (all of them, in their order, for an empty q).
function gtRank(items, q, text) {
  if (!q) return items.map((it) => ({ it, hits: [] }));
  const out = [];
  items.forEach((it, i) => {
    const r = gtScore(q, { rel: text(it) });
    if (r) out.push({ it, hits: r.hits, s: r.s, i });
  });
  return out.sort((a, b) => a.s - b.s || a.i - b.i);
}

function gtAllPaint() {
  const g = gt, tab = gtEvery.tab, list = g.back.querySelector(".gt-list");
  const raw = gtEvery.q.trim(), q = raw.toLowerCase();
  const n = tab === "all" ? 6 : GT_LIST_MAX;
  const groups = [];
  if (tab === "all" || tab === "services") {
    const items = gtRank(state.services || [], q, (s) => s.label + (s.name !== s.label ? " " + s.name : ""));
    groups.push([__("Services"), items.slice(0, n).map(({ it, hits }) => ({ type: "service", s: it, hits })), items.length]);
  }
  if (tab === "all" || tab === "files") {
    const files = g.files || [];
    const items = q ? files.map((x) => ({ x, r: gtScore(q.replace(/\\/g, "/"), x) })).filter((y) => y.r).sort((a, b) => a.r.s - b.r.s || a.x.rel.length - b.x.rel.length)
      : (tab === "files" ? files : []).map((x) => ({ x, r: { hits: [] } }));
    groups.push([__("Files"), items.slice(0, n).map(({ x, r }) => ({ type: "file", x, hits: q.includes("/") ? [] : r.hits })), items.length, !g.files]);
  }
  if (tab === "all" || tab === "actions") {
    const items = gtRank(gtActions(), q, (a) => a.label);
    groups.push([__("Actions"), items.slice(0, tab === "all" && !q ? 0 : n).map(({ it, hits }) => ({ type: "action", a: it, hits })), items.length]);
  }
  if (tab === "text") {
    const hit = g.text.get(raw);
    if (raw.length >= 2 && !hit) gtAllText(raw);
    groups.push([__("Text"), hit && hit.matches ? hit.matches.slice(0, n).map((m) => ({ type: "text", m, x: gtAt((g.byPath && g.byPath.get(m.path)) || { path: m.path, rel: m.path }, m.line) })) : [], hit && hit.matches ? hit.matches.length : 0, raw.length >= 2 && !hit, hit && hit.error]);
  }
  g.rows = [];
  let html = "";
  for (const [name, rows, total, loading, error] of groups) {
    if (tab === "all" && !rows.length) continue;
    if (tab === "all") html += `<div class="gt-group">${name}${total > rows.length ? `<button class="gt-group-more" data-gt-tab="${name.toLowerCase()}">${__("{0} more →", total - rows.length)}</button>` : ""}</div>`;
    for (const row of rows) {
      const i = g.rows.push(row) - 1;
      html += gtAllRow(row, i);
    }
    if (tab !== "all") {
      if (error) html += `<div class="gt-empty error">${esc(error)}</div>`;
      else if (loading) html += `<div class="gt-empty">${loadingNote(__("Searching…"))}</div>`;
      else if (!rows.length) html += `<div class="gt-empty">${name === "Text" && raw.length < 2 ? __("Type two letters or more to find them in the files") : __("Nothing found")}</div>`;
      else if (total > rows.length) html += `<div class="gt-more">${__("… {0} more: type more of the name", total - rows.length)}</div>`;
    }
  }
  if (tab === "all" && !g.rows.length) html = `<div class="gt-empty">${q ? __("Nothing found: the Text tab finds it in the files") : __("Type a service, a file or an action")}</div>`;
  g.sel = 0;
  list.innerHTML = html;
  const first = list.querySelector(".gt-row");
  if (first) first.classList.add("sel");
}

function gtAllRow(row, i) {
  if (row.type === "service") {
    const s = row.s, w = displayWhere(s);
    return `<div class="gt-row" data-i="${i}"><span class="dot ${w}"></span><span class="gt-name">${gtMark(s.label, row.hits)}</span>
      <span class="gt-dir">${esc(gtFacts(s).join(" · "))}</span><span class="gt-where">${esc(w === "starting" ? __("Starting") : WHERE[s.where] || s.where)}</span></div>`;
  }
  if (row.type === "file") {
    const name = baseName(row.x.rel);
    return `<div class="gt-row" data-i="${i}">${fileIcon(name)}<span class="gt-name">${gtMark(name, row.hits)}</span><span class="gt-dir">${esc(gtDir(row.x.rel))}</span><span class="gt-where">${esc(gtWhere(row.x))}</span></div>`;
  }
  if (row.type === "action") {
    return `<div class="gt-row" data-i="${i}"><span class="gt-ico">▸</span><span class="gt-name">${gtMark(row.a.label, row.hits)}</span><span class="gt-dir"></span><span class="gt-where">${esc(row.a.hint || "")}</span></div>`;
  }
  const m = row.m, p = m.preview;
  return `<div class="gt-row" data-i="${i}"><span class="gt-line">${esc(p.slice(0, m.pstart))}<mark>${esc(p.slice(m.pstart, m.pstart + m.plen))}</mark>${esc(p.slice(m.pstart + m.plen))}</span>
    <span class="gt-file" title="${esc(row.x.rel)}">${esc(baseName(row.x.rel))} <span class="gt-ln">${m.line}</span></span></div>`;
}

// gtAllText finds the text in the files for the Text tab (a moment after the last key).
function gtAllText(raw) {
  const g = gt;
  clearTimeout(g.timer);
  const seq = ++g.seq;
  g.timer = setTimeout(async () => {
    if (!g.files) {
      try { g.files = await api().WorkspaceFiles(); } catch (e) { g.files = []; }
    }
    let hit;
    try {
      hit = await api().FindInFiles({ text: raw, case: false, word: false, regex: false, mask: "", service: "", drafts: gtDrafts(g.files) });
    } catch (e) {
      if (gt !== g || g.seq !== seq) return;
      hit = { error: String(e) };
    }
    if (gt !== g || g.seq !== seq) return;
    g.byPath = new Map(g.files.map((x) => [x.path, x]));
    g.text.set(raw, hit);
    if (gtEvery.tab === "text" && gtEvery.q.trim() === raw) gtAllPaint();
  }, 150);
}

function gtAllKey(ev) {
  if (ev.key === "Tab") {
    ev.preventDefault();
    const i = GT_TABS.findIndex(([k]) => k === gtEvery.tab);
    return gtAllTab(GT_TABS[(i + (ev.shiftKey ? GT_TABS.length - 1 : 1)) % GT_TABS.length][0]);
  }
  if (gtMove(ev)) return;
  if (ev.key === "Enter") { ev.preventDefault(); gtPick(); }
}

// --- moving a popup: by its title, as IntelliJ's; it opens where it was left (a double click centers it) ---

function gtDrag(ev) {
  ev.preventDefault();
  const pop = gt.back.firstElementChild, kind = gt.kind;
  const at = gtSizes()[kind] || {};
  const x0 = ev.clientX - (at.x || 0), y0 = ev.clientY - (at.y || 0);
  const r = pop.getBoundingClientRect(), left0 = r.left - (at.x || 0), top0 = r.top - (at.y || 0);
  let x = at.x || 0, y = at.y || 0;
  document.body.classList.add("gt-resizing", "gt-moving");
  const move = (e) => {
    // Its title stays in the window.
    x = Math.max(-left0 - r.width + 120, Math.min(window.innerWidth - left0 - 120, e.clientX - x0));
    y = Math.max(-top0, Math.min(window.innerHeight - top0 - 40, e.clientY - y0));
    pop.style.transform = `translate(${x}px, ${y}px)`;
  };
  const up = () => {
    window.removeEventListener("mousemove", move, true);
    window.removeEventListener("mouseup", up, true);
    document.body.classList.remove("gt-resizing", "gt-moving");
    gtSaveSize(kind, { x: Math.round(x), y: Math.round(y) });
  };
  window.addEventListener("mousemove", move, true);
  window.addEventListener("mouseup", up, true);
}

function gtSaveSize(kind, patch) {
  const all = gtSizes();
  all[kind] = { ...(all[kind] || {}), ...patch };
  try { localStorage.setItem(GT_SIZE_KEY, JSON.stringify(all)); } catch (e) { /* a nicety */ }
}

// gtPick opens what is picked.
function gtPick() {
  const g = gt;
  const row = g && g.rows[g.sel];
  if (!row) return;
  if (row.run) { gtClose(); return row.run(); }
  if (g.kind === "find") { gtRemember(); return gtOpen(row.x, { line: row.m.line, col: row.m.col, len: row.m.len }); }
  if (g.kind === "all") {
    if (row.type === "service") return gtService(row.s.name);
    if (row.type === "file") return gtOpen(row.x, null);
    if (row.type === "text") return gtOpen(row.x, { line: row.m.line, col: row.m.col, len: row.m.len });
    gtClose();
    return row.a.run();
  }
  if (g.kind === "files") return gtOpen(g.line ? gtAt(row.x, g.line) : row.x, g.line ? { line: g.line, col: 0, len: 0 } : null);
  if (g.kind === "services") return gtService(row.s.name);
  return gtOpen(row.x, null);
}

async function gtService(name) {
  gtClose();
  if (state.selected !== name) {
    if (!(await canLeave(false))) return;
    resetService();
    state.selected = name;
  }
  state.view = "service";
  render();
}

// --- keys and clicks ------------------------------------------------------------------------------------

const gtUsable = () => state.workspace && state.workspace.root && !state.workspace.error;

window.addEventListener("keydown", (ev) => {
  // The keys are the keymap's (keymap.js, Settings › Keymap). Shift twice: Search Everywhere.
  const kinds = { "nav.searchEverywhere": "all", "nav.findInFiles": "find", "nav.replaceInFiles": "replace", "nav.gotoFile": "files", "nav.recentFiles": "recent", "nav.services": "services" };
  const id = Object.keys(kinds).find((k) => kmIs(ev, k));
  const kind = id && kinds[id];
  const none = typeof enOn === "function" && enOn();
  if (kind === "all") {
    if (!(gt && gt.kind === "all") && !document.querySelector(".modal-back:not(.gt-back)") && (gtUsable() || none)) none ? enJump() : gtAllOpen();
    return;
  }
  if (kind) {
    // Another dialog open (a question, a container's files): its keys. A terminal keeps its keys
    // without Shift (Ctrl+E, Ctrl+N, Ctrl+K…).
    const other = document.querySelector(".modal-back:not(.gt-back)");
    const term = !GT_MAC && !ev.shiftKey && ev.target && ev.target.closest && ev.target.closest(".xterm");
    if (!other && !term) {
      ev.preventDefault();
      ev.stopImmediatePropagation();
      if (!gtUsable() && !(none && kind === "services")) return toast(__("No workspace"), __("Open a workspace first: the search goes through its files."));
      if (gt && gt.key === kind) return kind === "recent" ? gtEditedOnly() : undefined; // as in IntelliJ: the key again keeps it open (Ctrl+E: edited only)
      if (kind === "files") return gtFiles();
      if (kind === "services") return gtServices();
      if (kind === "recent") return gtRecentOpen();
      return gtFindOpen(kind === "replace");
    }
  }
  if (!gt) return;
  // Escape closes it wherever the focus went (a click on its list, its preview), unless a question is
  // open over it (the replace's).
  if (ev.key === "Escape" && !document.querySelector(".modal-back:not(.gt-back)")) {
    ev.preventDefault();
    ev.stopImmediatePropagation();
    return gtClose();
  }
  if (!gt.back.contains(ev.target)) return;
  ev.stopImmediatePropagation();
  if (gt.kind === "find") return gtFindKey(ev);
  if (gt.kind === "all") return gtAllKey(ev);
  if (gtMove(ev)) return;
  if (ev.key === "Enter") { ev.preventDefault(); gtPick(); }
}, true);

document.addEventListener("click", (ev) => {
  if (!gt || !gt.back.contains(ev.target)) return;
  ev.stopPropagation();
  const tog = ev.target.closest("[data-gt-tog]");
  if (tog) { gtToggle(tog.dataset.gtTog); gt.back.querySelector(".gt-q").focus(); return; }
  const rep = ev.target.closest("[data-gt-replace]");
  if (rep) return gtReplace(rep.dataset.gtReplace);
  const tab = ev.target.closest("[data-gt-tab]");
  if (tab) return gtAllTab(tab.dataset.gtTab);
  const ex = ev.target.closest("[data-gt-exclude]");
  if (ex) return gtExclude(Number(ex.dataset.gtExclude));
  if (ev.target.closest("[data-gt-history]")) return gtHistoryMenu();
  const h = ev.target.closest("[data-gt-hist]");
  if (h) {
    const q = gt.back.querySelector(".gt-q");
    q.value = gtFind.text = gtHistory()[Number(h.dataset.gtHist)] || "";
    gt.back.querySelector(".gt-hist")?.remove();
    q.focus();
    return gtFindRun(0);
  }
  gt.back.querySelector(".gt-hist")?.remove();
  const row = ev.target.closest(".gt-row");
  if (!row) return;
  const i = Number(row.dataset.i);
  // In the find popup a click picks (the list takes Delete then), a second opens.
  if (gt.kind === "find" && gt.sel !== i) { gtSelect(i, false); gt.back.querySelector(".gt-list").focus({ preventScroll: true }); return; }
  gt.sel = i;
  gtPick();
}, true);
