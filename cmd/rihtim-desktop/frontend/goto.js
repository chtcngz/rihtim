// The workspace's files as one project, with IntelliJ IDEA's keys (Cmd on macOS):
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
const gtFind = { text: "", with: "", case: false, word: false, regex: false };
let gt = null; // the open popup: { kind: files | recent | find, ... }

// --- the files worked on last (Ctrl+E) ------------------------------------------------------------------

const gtRecentKey = () => "rihtim.recent:" + ((state.workspace && state.workspace.root) || "");

function gtRecent() {
  try { return JSON.parse(localStorage.getItem(gtRecentKey()) || "[]").filter((x) => x && (x.path || x.config)); } catch (e) { return []; }
}

const gtSame = (a, b) => (a.config && b.config ? a.config === b.config : !!a.path && a.path === b.path && !a.config && !b.config);

// recentTouch puts a file on top of the recent files: opened, or saved. entry: { path, rel, service }
// for a service's file, { config: rihtim | env | file:<path>, rel } for one of the configuration's.
function recentTouch(entry) {
  if (!entry || !(entry.path || entry.config) || !state.workspace || !state.workspace.root) return;
  const list = gtRecent().filter((x) => !gtSame(x, entry));
  list.unshift({ path: entry.path || "", rel: entry.rel || entry.path || "", service: entry.service || "", config: entry.config || "" });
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
  if (!file.service || !svc(file.service)) return toast("Not found", `${file.rel || file.path} is no longer a file of a service.`, "error");
  if (state.selected !== file.service) {
    if (!(await canLeave(false))) return;
    resetService();
    state.selected = file.service;
  }
  const f = state.files;
  if (f.service === file.service && f.data) {
    if (f.path !== file.path) {
      if (fileDirty() && !(await askConfirm("Leave it unsaved?", "Your changes to this file are lost."))) return;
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
    if (h) gtResize(ev, h.dataset.gtRs);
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
  pop.style.width = Math.min(z.w, window.innerWidth - 40) + "px";
  pop.style.height = Math.min(z.h, window.innerHeight - pop.getBoundingClientRect().top - 20) + "px";
  pop.style.maxHeight = "none";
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
    const r = pop.getBoundingClientRect(), all = gtSizes();
    all[kind] = { w: Math.round(r.width), h: Math.round(r.height) };
    try { localStorage.setItem(GT_SIZE_KEY, JSON.stringify(all)); } catch (e) { /* a nicety */ }
    if (gt && gt.kind === "find") gtPreview();
  };
  window.addEventListener("mousemove", move, true);
  window.addEventListener("mouseup", up, true);
}

const gtDir = (rel) => (rel.includes("/") ? rel.slice(0, rel.lastIndexOf("/")) : "");
const gtWhere = (x) => (x.config ? "configuration" : x.service ? (svc(x.service) || {}).label || x.service : "");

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
  const g = gtShell("files", `<div class="gt-head"><span class="gt-title">Files</span><span class="gt-sub">${GT_KEY.mod}N</span></div>
    <input type="text" class="gt-q" placeholder="File name (name:line goes to the line)" spellcheck="false" autocomplete="off">
    <div class="gt-list">${loadingNote("Reading the files…")}</div>`);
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
    }).join("") + (more > 0 ? `<div class="gt-more">… ${more} more: type more of the name</div>` : "")
    : `<div class="gt-empty">${g.files.length ? "Nothing found" : "The workspace has no files the app opens"}</div>`;
}

// --- Ctrl+K: a service -------------------------------------------------------------------------------------

function gtServices() {
  const g = gtShell("services", `<div class="gt-head"><span class="gt-title">Services</span><span class="gt-sub">${GT_KEY.mod}K</span></div>
    <input type="text" class="gt-q" placeholder="Service name, image or profile" spellcheck="false" autocomplete="off">
    <div class="gt-list"></div>`);
  const q = g.back.querySelector(".gt-q");
  q.addEventListener("input", () => gtServicesPaint());
  gtServicesPaint(true);
  q.focus();
}

// gtFacts: a service's small facts, for its row: image, where it answers, its load.
function gtFacts(s) {
  const out = [];
  if (s.built) out.push(s.image && s.image.exists ? `${s.image.ref || s.desiredRef || ""}${s.image.revision ? " @ " + s.image.revision.slice(0, 7) : ""}` : `not built${s.desiredRef ? " · " + s.desiredRef : ""}`);
  else if (s.imageName) out.push(s.imageName);
  if (s.where === "host" && s.localPort) out.push(`your process :${s.localPort}`);
  else if (s.url) out.push(s.url.replace(/^https?:\/\//, "").replace(/\/$/, ""));
  const st = state.stats && state.stats[s.name];
  if (st && st.cpu) out.push(`CPU ${st.cpu} · ${st.memory}`);
  if (s.envOverrides) out.push(`${s.envOverrides} variable${s.envOverrides > 1 ? "s" : ""} changed`);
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
      const status = w === "starting" ? "Starting" : WHERE[s.where] || s.where;
      const facts = gtFacts(s);
      return `<div class="gt-row gt-svc ${i === g.sel ? "sel" : ""} ${s.name === state.selected ? "cur" : ""}" data-i="${i}">
        <span class="dot ${w}"></span>
        <span class="gt-svc-main"><span class="gt-svc-top"><span class="gt-name">${gtMark(s.label, hits)}</span>${s.label !== s.name ? `<span class="gt-dir">${esc(s.name)}</span>` : ""}</span>
          ${facts.length ? `<span class="gt-svc-facts">${facts.map(esc).join(" · ")}</span>` : ""}</span>
        <span class="gt-svc-side"><span class="gt-svc-st ${w}">${esc(status)}</span>
          ${(s.profiles || []).map((p) => `<span class="tag ${hidden ? "" : "on"}">${esc(p)}</span>`).join("")}</span></div>`;
    }).join("")
    : `<div class="gt-empty">${all.length ? "No matching service" : "The workspace has no services yet"}</div>`;
  const sel = list.querySelector(".gt-row.sel");
  if (sel) sel.scrollIntoView({ block: "nearest" });
}

// --- Ctrl+E: the files worked on last --------------------------------------------------------------------

function gtRecentOpen() {
  const g = gtShell("recent", `<div class="gt-head"><span class="gt-title">Recent Files</span><span class="gt-sub">${GT_KEY.mod}E · the last ${GT_RECENT_MAX}</span></div>
    <input type="text" class="gt-q" placeholder="Type to filter" spellcheck="false" autocomplete="off">
    <div class="gt-list"></div>`);
  const q = g.back.querySelector(".gt-q");
  g.all = gtRecent();
  q.addEventListener("input", () => gtRecentPaint());
  gtRecentPaint(true);
  q.focus();
}

function gtRecentPaint(first = false) {
  const g = gt, list = g.back.querySelector(".gt-list");
  const q = g.back.querySelector(".gt-q").value.trim().toLowerCase();
  const cur = gtCurrent();
  g.rows = g.all.map((x) => ({ x, r: q ? gtScore(q, { rel: x.rel || x.config }) : { hits: [] } })).filter((r) => r.r);
  // As in IntelliJ, the file before the open one is picked: Ctrl+E, Enter goes back to it.
  g.sel = first && !q && g.rows.length > 1 && cur && gtSame(g.rows[0].x, cur) ? 1 : 0;
  list.innerHTML = g.rows.length
    ? g.rows.map((r, i) => {
      const rel = r.x.rel || r.x.config, name = baseName(rel);
      const open = cur && gtSame(r.x, cur);
      return `<div class="gt-row ${i === g.sel ? "sel" : ""}" data-i="${i}">${fileIcon(name)}<span class="gt-name">${q && !rel.includes("/") ? gtMark(name, r.r.hits) : esc(name)}</span>
        <span class="gt-dir">${esc(gtDir(rel))}</span><span class="gt-where">${open ? "open · " : ""}${esc(gtWhere(r.x))}</span></div>`;
    }).join("")
    : `<div class="gt-empty">${g.all.length ? "Nothing found" : "No file opened yet in this workspace"}</div>`;
}

// --- Ctrl+Shift+F / Ctrl+Shift+R: find and replace in files ------------------------------------------------

function gtFindOpen(replace) {
  // The editor's selection (one line) is what to find, as in IntelliJ.
  const a = document.activeElement;
  if (a && a.classList && a.classList.contains("code-input") && a.selectionEnd > a.selectionStart) {
    const s = shown(a).slice(a.selectionStart, a.selectionEnd);
    if (!s.includes("\n") && s.length < 300) gtFind.text = s;
  }
  const tog = (k, label, title, key) => `<button class="gt-tog ${gtFind[k] ? "on" : ""}" data-gt-tog="${k}" title="${title} (${GT_KEY.alt}${key})">${label}</button>`;
  const g = gtShell("find", `<div class="gt-head"><span class="gt-title">${replace ? "Replace in Files" : "Find in Files"}</span><span class="gt-sub gt-count"></span><span class="spacer"></span>
      <span class="gt-sub">${GT_KEY.mod}${GT_KEY.shift}F find · ${GT_KEY.mod}${GT_KEY.shift}R replace</span></div>
    <div class="gt-qrow"><span class="gt-ico">⌕</span><input type="text" class="gt-q" placeholder="Text to find" spellcheck="false" autocomplete="off">
      ${tog("case", "Cc", "Match case", "C")}${tog("word", "W", "Words", "W")}${tog("regex", ".*", "Regex", "X")}</div>
    ${replace ? `<div class="gt-qrow"><span class="gt-ico">⇄</span><input type="text" class="gt-rq" placeholder="Replace with" spellcheck="false" autocomplete="off">
      <button class="btn" data-gt-replace="file" title="Every match in the picked match's file">Replace in file</button>
      <button class="btn primary" data-gt-replace="all">Replace All</button></div>` : ""}
    <div class="gt-list"></div>
    <div class="gt-preview"></div>`);
  g.replace = replace;
  g.key = replace ? "replace" : "find";
  g.seq = 0;
  g.texts = new Map();
  const q = g.back.querySelector(".gt-q");
  q.value = gtFind.text;
  if (replace) g.back.querySelector(".gt-rq").value = gtFind.with;
  q.addEventListener("input", () => { gtFind.text = q.value; gtFindRun(); });
  if (replace) g.back.querySelector(".gt-rq").addEventListener("input", (ev) => { gtFind.with = ev.target.value; });
  q.focus();
  q.select();
  gtFindRun(0);
}

function gtFindRun(delay = 120) {
  const g = gt;
  clearTimeout(g.timer);
  const seq = ++g.seq;
  const count = g.back.querySelector(".gt-count"), list = g.back.querySelector(".gt-list");
  if (!gtFind.text) {
    g.rows = [];
    g.result = null;
    count.textContent = "";
    list.innerHTML = `<div class="gt-empty">Type to find in rihtim.yaml, .env and every file of the services</div>`;
    g.back.querySelector(".gt-preview").innerHTML = "";
    return;
  }
  count.innerHTML = `<span class="spinner"></span>`;
  g.timer = setTimeout(async () => {
    let r;
    try {
      r = await api().FindInFiles({ text: gtFind.text, case: gtFind.case, word: gtFind.word, regex: gtFind.regex });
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
    if (!g.files) {
      try { g.files = await api().WorkspaceFiles(); } catch (e) { g.files = []; }
      if (gt !== g || g.seq !== seq) return;
    }
    g.byPath = new Map(g.files.map((x) => [x.path, x]));
    g.result = r;
    g.texts.clear();
    gtFindPaint();
  }, delay);
}

function gtFindPaint() {
  const g = gt, r = g.result;
  const n = r.matches.length;
  g.back.querySelector(".gt-count").textContent = n
    ? `${r.truncated ? "over " : ""}${n} match${n > 1 ? "es" : ""} in ${r.files}${r.truncated ? "+" : ""} file${r.files > 1 ? "s" : ""}`
    : `no match in ${r.searched} file${r.searched === 1 ? "" : "s"}`;
  g.rows = r.matches.map((m) => ({ m, x: g.byPath.get(m.path) || { path: m.path, rel: m.path } }));
  g.sel = 0;
  const list = g.back.querySelector(".gt-list");
  list.innerHTML = n
    ? g.rows.map(({ m, x }, i) => {
      const p = m.preview;
      const line = `${esc(p.slice(0, m.pstart))}<mark>${esc(p.slice(m.pstart, m.pstart + m.plen))}</mark>${esc(p.slice(m.pstart + m.plen))}`;
      return `<div class="gt-row ${i === 0 ? "sel" : ""}" data-i="${i}"><span class="gt-line">${line}</span>
        <span class="gt-file" title="${esc(x.rel)}">${esc(baseName(x.rel))} <span class="gt-ln">${m.line}</span></span></div>`;
    }).join("") + (r.truncated ? `<div class="gt-more">The first ${n} matches: make the search narrower to see the rest</div>` : "")
    : `<div class="gt-empty">Nothing found</div>`;
  gtPreview();
}

// gtPreview shows the picked match in its file: the lines around it, colored as in the editor.
async function gtPreview() {
  const g = gt, row = g.rows[g.sel], box = g.back.querySelector(".gt-preview");
  if (!row) { box.innerHTML = ""; return; }
  const { m, x } = row;
  let text = g.texts.get(m.path);
  if (text === undefined) {
    box.dataset.for = m.path;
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
  box.innerHTML = `<div class="gt-ph">${fileIcon(baseName(x.rel))}<span class="mono">${esc(x.rel)}</span><span class="spacer"></span><span class="dim small">${esc(gtWhere(x))}${x.readOnly ? " · read-only" : ""}</span></div>
    <div class="gt-pcode">${html || `<div class="gt-empty">Cannot be read</div>`}</div>`;
  const code = box.querySelector(".gt-pcode"), hit = code.querySelector(".gt-pl.hit");
  if (hit) code.scrollTop = Math.max(0, hit.offsetTop - code.clientHeight / 3);
}

async function gtReplace(scope) {
  const g = gt;
  if (!g || !g.result || !g.rows.length) return;
  const row = g.rows[g.sel];
  const files = scope === "file" ? [row.x] : [...new Map(g.rows.map((r) => [r.x.path, r.x])).values()];
  const paths = files.filter((x) => !x.readOnly).map((x) => x.path);
  const skipped = files.length - paths.length;
  const matches = g.rows.filter((r) => paths.includes(r.x.path)).length;
  if (!paths.length) return toast("Read-only", "Rıhtım does not write generated files or files out of the workspace.", "error");
  if (serviceDirty() || anyConfigDirty()) {
    return toast("Unsaved changes", "Save or revert the open editor's changes first: the replace writes the files on disk.", "error");
  }
  const what = `${matches}${scope === "all" && g.result.truncated ? "+" : ""} match${matches > 1 ? "es" : ""} in ${paths.length} file${paths.length > 1 ? "s" : ""}`;
  const note = [
    `"${gtFind.text}" becomes "${gtFind.with}".`,
    skipped ? `${skipped} read-only file${skipped > 1 ? "s are" : " is"} left out.` : "",
    scope === "all" && g.result.truncated ? "Only the files listed are changed: the search found more than it lists." : "",
    "A file whose new text no longer reads as YAML, JSON or env is left as it was.",
  ].filter(Boolean).join("\n\n");
  g.back.style.visibility = "hidden";
  const ok = await askConfirm(`Replace ${what}?`, note, { ok: "Replace", danger: false });
  if (gt !== g) return;
  g.back.style.visibility = "";
  g.back.querySelector(".gt-rq").focus();
  if (!ok) return;
  let r;
  try {
    r = await api().ReplaceInFiles({ text: gtFind.text, case: gtFind.case, word: gtFind.word, regex: gtFind.regex }, gtFind.with, paths, state.workspace.root);
  } catch (e) {
    return toast("Not replaced", String(e), "error");
  }
  if (r.files) toast("Replaced", `${r.replaced} match${r.replaced === 1 ? "" : "es"} in ${r.files} file${r.files === 1 ? "" : "s"}.`);
  if (r.errors.length) toast(r.files ? "Some files were left as they were" : "Nothing replaced", r.errors.join("\n"), "error");
  // What the screen shows of the files, read again.
  state.config = null;
  state.yaml = { service: null };
  const f = state.files;
  if (f && f.path && f.data && f.service) {
    await loadFile(f.path);
  }
  if (gt === g) render();
  if (gt === g) gtFindRun(0);
}

function gtFindKey(ev) {
  const g = gt;
  if (ev.altKey && !ev.ctrlKey && !ev.metaKey) {
    const k = { KeyC: "case", KeyW: "word", KeyX: "regex" }[ev.code];
    if (k) { ev.preventDefault(); return gtToggle(k); }
  }
  if (ev.key === "Tab" && g.replace) {
    ev.preventDefault();
    const o = g.back.querySelector(ev.target.classList.contains("gt-q") ? ".gt-rq" : ".gt-q");
    o.focus();
    o.select();
    return;
  }
  if (ev.key === "Enter" && ev.target.classList.contains("gt-rq") && (ev.ctrlKey || ev.metaKey) && ev.altKey) { ev.preventDefault(); return gtReplace("all"); }
  if (ev.key === "Enter" && ev.target.classList.contains("gt-rq")) { ev.preventDefault(); return gtReplace("file"); }
  if (gtMove(ev)) return;
  if (ev.key === "Enter") { ev.preventDefault(); return gtPick(); }
}

function gtToggle(k) {
  gtFind[k] = !gtFind[k];
  const b = gt.back.querySelector(`[data-gt-tog="${k}"]`);
  if (b) b.classList.toggle("on", gtFind[k]);
  gtFindRun(0);
}

// gtPick opens what is picked.
function gtPick() {
  const g = gt;
  const row = g && g.rows[g.sel];
  if (!row) return;
  if (g.kind === "find") return gtOpen(row.x, { line: row.m.line, col: row.m.col, len: row.m.len });
  if (g.kind === "files") return gtOpen(row.x, g.line ? { line: g.line, col: 0, len: 0 } : null);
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
  const mod = GT_MAC ? ev.metaKey && !ev.ctrlKey : ev.ctrlKey && !ev.metaKey;
  if (mod && !ev.altKey) {
    const kind = ev.shiftKey ? { KeyF: "find", KeyR: "replace" }[ev.code] : { KeyN: "files", KeyE: "recent", KeyK: "services" }[ev.code];
    // Another dialog open (a question, a container's files): its keys. A terminal keeps Ctrl+E, Ctrl+N and Ctrl+K.
    const other = document.querySelector(".modal-back:not(.gt-back)");
    const term = !GT_MAC && !ev.shiftKey && ev.target && ev.target.closest && ev.target.closest(".xterm");
    if (kind && !other && !term) {
      ev.preventDefault();
      ev.stopImmediatePropagation();
      if (!gtUsable()) return toast("No workspace", "Open a workspace first: the search goes through its files.");
      if (gt && gt.key === kind) return; // as in IntelliJ, the key again keeps it open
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
  const row = ev.target.closest(".gt-row");
  if (!row) return;
  const i = Number(row.dataset.i);
  if (gt.kind === "find" && gt.sel !== i) { gtSelect(i, false); return; }
  gt.sel = i;
  gtPick();
}, true);
