// A container's files (the Docker screen's 📁 button): a folder's entries on the left, the file
// opened on the right, to read, edit and save in place. A stopped container's files are read from its
// archive. Uses docker.js's dk and dialog (dk.modal.kind "files") and app.js's and editor.js's helpers.
"use strict";

function openFiles(id, name) {
  if (dk.files && dk.files.tool) closeFilesTool();
  const f = dk.files = {
    id, name, info: null, dir: "", entries: [], loading: true, error: "", noShell: false, partial: false,
    filter: "", sort: "name", desc: false, editing: false, creating: "", sel: "",
    file: null, asked: "", reading: false, draft: null, msg: "", seq: 0,
  };
  dk.modal = { kind: "files" };
  paintModalDk();
  api().DockerContainerFS(id).then((info) => info, () => null).then((info) => {
    if (dk.files !== f) return;
    f.info = info || { name, running: true, workDir: "", mounts: [] };
    paintCfState();
    cfGo(f.info.workDir || "/");
  });
}

const cfJoin = (dir, name) => (dir === "/" ? "" : dir) + "/" + name;
const cfParent = (p) => p.replace(/\/[^/]*$/, "") || "/";
const cfDirty = () => !!(dk.files && dk.files.file && dk.files.draft !== null && dk.files.draft !== dk.files.file.content);

// cfGo opens folder dir; select: the entry to mark in it. A folder that cannot be opened leaves the
// one shown as it was.
async function cfGo(dir, select = "") {
  const f = dk.files;
  const seq = ++f.seq;
  f.loading = true;
  f.editing = false;
  f.creating = "";
  paintCfBar();
  paintCfList();
  try {
    const d = await api().DockerListDir(f.id, dir);
    if (dk.files !== f || f.seq !== seq) return;
    if (d.path !== f.dir) {
      f.filter = "";
      const input = $("#cf-filter");
      if (input) input.value = "";
    }
    Object.assign(f, { dir: d.path, entries: d.entries || [], noShell: d.noShell, partial: d.partial, error: "", sel: select });
  } catch (e) {
    if (dk.files !== f || f.seq !== seq) return;
    if (f.dir) toast(`${__("Cannot open {0}", dir)}`, String(e), "error");
    else f.error = String(e);
  }
  f.loading = false;
  // Its parts only: what is typed in the filter, or in the file opened, keeps its focus.
  paintCfBar();
  paintCfList();
  if (!f.asked) paintCfPane();
}

// Whether the file open in the container may be left: nothing unsaved, saved now, or given up.
async function cfCanLeave() {
  if (!cfDirty()) return true;
  const answer = await askUnsaved(`${__("{0} was changed and not saved.", dk.files.file.path)}`);
  if (answer !== "save") return answer;
  await cfSave();
  return !cfDirty() || notSaved();
}

// cfOpen shows file p (asked: the entry's own path, a link's for one) on the right.
async function cfOpen(p, sel) {
  const f = dk.files;
  if (!await cfCanLeave()) return;
  f.sel = sel || "";
  f.asked = p;
  f.file = null;
  f.draft = null;
  f.msg = "";
  f.reading = true;
  paintCfRows();
  paintCfPane();
  try {
    const file = await api().DockerReadFile(f.id, p);
    if (dk.files !== f || f.asked !== p) return;
    f.file = file;
    f.draft = file.text ? file.content : null;
  } catch (e) {
    if (dk.files !== f || f.asked !== p) return;
    f.msg = `<div class="note error">${esc(e)}</div>`;
  }
  f.reading = false;
  paintCfPane();
}

// The mount a path is in, if any: the deepest one.
function cfMount(p) {
  const ms = (dk.files.info && dk.files.info.mounts) || [];
  return ms.filter((m) => p === m.path || p.startsWith(m.path === "/" ? "/" : m.path + "/")).sort((a, b) => b.path.length - a.path.length)[0];
}

function cfMountTag(m) {
  const what = m.kind === "volume" ? `volume ${m.source}` : m.kind === "bind" ? `bind ${m.source}` : m.kind;
  return `<span class="tag cf-mount" title="${esc(`${m.path}: ${what}${m.rw ? "" : " (read-only)"}`)}">${esc(m.kind === "volume" ? m.source : m.kind)}${m.rw ? "" : __(" · ro")}</span>`;
}

// Where a file lives, and so how long a change to it lasts.
function cfWhere(p) {
  const m = cfMount(p);
  if (!m) return __("In the container's own layer: kept while the container lives, lost when it is recreated (a new image, a changed compose file).");
  if (!m.rw) return `${__("In {0}, mounted read-only: it cannot be changed from here.", m.kind === "volume" ? `volume ${m.source}` : m.source)}`;
  if (m.kind === "volume") return `${__("In volume {0}: kept when the container is recreated.", m.source)}`;
  if (m.kind === "bind") return `${__("Mounted from {0} on the engine's computer: the same file there.", m.source)}`;
  if (m.kind === "tmpfs") return __("In memory (tmpfs): lost when the container stops.");
  return `${__("In a {0} mount.", m.kind)}`;
}

// Why nothing can be removed: a stopped container's files, or one without a shell.
function cfNoRemove() {
  const f = dk.files;
  return f.info && !f.info.running ? __("Removing needs the container running") : __("The container has no shell to remove it with");
}

function cfTime(sec) {
  if (!sec) return "";
  const d = new Date(sec * 1000), p = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function cfIcon(e) {
  if (e.kind === "dir" || e.linkDir) return `<span class="cf-ic ${e.kind === "link" ? "lnk" : ""}">${SVG_FOLDER}</span>`;
  if (e.kind === "other") return `<span class="cf-ic"><span class="fi txt">◇</span></span>`;
  return `<span class="cf-ic ${e.kind === "link" ? "lnk" : ""}">${fileIcon(e.name)}</span>`;
}

function cfShown() {
  const f = dk.files;
  const q = f.filter.trim().toLowerCase();
  const list = q ? f.entries.filter((e) => e.name.toLowerCase().includes(q)) : f.entries.slice();
  const dirFirst = (e) => (e.kind === "dir" || e.linkDir ? 0 : 1);
  const by = {
    name: (a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }),
    size: (a, b) => a.size - b.size,
    mtime: (a, b) => a.mtime - b.mtime,
  }[f.sort];
  return list.sort((a, b) => dirFirst(a) - dirFirst(b) || (f.desc ? -by(a, b) : by(a, b)) || a.name.localeCompare(b.name));
}

// --- painting -------------------------------------------------------------------------------------------

function paintFilesModal(host) {
  const f = dk.files;
  if (!host || !f) return;
  host.innerHTML = `<div class="modal dk-modal dk-files">
    <div class="row"><h2 style="margin:0">${__("Files · {0}", esc(f.name))}</h2><span id="cf-state"></span>
      <span class="spacer" style="flex:1"></span>
      <button class="btn" data-dk-close>${__("Close")}</button></div>
    <div class="cf-bar" id="cf-bar"></div>
    <div class="cf-body">
      <div class="cf-side">
        <div class="cf-tools">
          <input id="cf-filter" type="search" placeholder="${__("Filter this folder")}" value="${esc(f.filter)}" spellcheck="false">
          <button class="icon-btn" data-cf-new="file" title="${__("New file")}">${IC.plus}</button>
          <button class="icon-btn" data-cf-new="dir" title="${__("New folder")}">${IC.folder}</button>
          <button class="btn" data-cf-upload title="${__("Put files of this computer in this folder")}">${IC.upload}${__("Upload…")}</button>
        </div>
        <div class="cf-list" id="cf-list"></div>
      </div>
      <div class="cf-pane" id="cf-pane"></div>
    </div>
  </div>`;
  paintCfState();
  paintCfBar();
  paintCfList();
  paintCfPane();
}

function paintCfState() {
  const el = $("#cf-state"), f = dk.files;
  if (el && f) el.innerHTML = f.info && !f.info.running ? `<span class="tag" title="${__("Its files are read from the engine's archive of it")}">${__("not running")}</span>` : "";
}

// The folder's path: each part opens; a click beside them (or Ctrl+L) types one.
function paintCfBar() {
  const el = $("#cf-bar"), f = dk.files;
  if (!el || !f) return;
  const parts = f.dir.split("/").filter(Boolean);
  const m = f.dir && cfMount(f.dir);
  el.innerHTML = `<button class="icon-btn" data-cf-go="${esc(cfParent(f.dir))}" title="${__("Up (Alt+↑)")}" ${f.dir && f.dir !== "/" ? "" : "disabled"}>↑</button>
    <button class="icon-btn" data-cf-reload title="${__("Read the folder again")}">${IC.restart}</button>
    ${f.editing ? `<input id="cf-path" class="mono" value="${esc(f.dir)}" spellcheck="false" autocomplete="off">`
      : `<div class="cf-crumbs" data-cf-edit title="${__("Click to type a path (Ctrl+L)")}">
        <button class="crumb" data-cf-go="/">/</button>${parts.map((p, i) => `<button class="crumb" data-cf-go="${esc("/" + parts.slice(0, i + 1).join("/"))}">${esc(p)}</button>`).join(`<span class="sep">/</span>`)}
      </div>`}
    ${m ? cfMountTag(m) : ""}
    ${f.loading ? `<span class="spin">●</span>` : ""}`;
  const input = $("#cf-path");
  if (input) { input.focus(); input.select(); }
}

function paintCfList() {
  const el = $("#cf-list"), f = dk.files;
  if (!el || !f) return;
  const arrow = (k) => (f.sort === k ? (f.desc ? " ▾" : " ▴") : "");
  el.innerHTML = `<div class="cf-head">
      <button data-cf-sort="name">${__("Name")}${arrow("name")}</button><span></span>
      <button data-cf-sort="size" class="r">${__("Size")}${arrow("size")}</button>
      <button data-cf-sort="mtime">${__("Modified")}${arrow("mtime")}</button><span>${__("Mode")}</span></div>
    <div class="cf-rows" id="cf-rows"></div>`;
  paintCfRows();
}

function paintCfRows() {
  const el = $("#cf-rows"), f = dk.files;
  if (!el || !f) return;
  if (f.error) { el.innerHTML = `<div class="note error">${esc(f.error)}</div>`; return; }
  if (!f.dir) { el.innerHTML = `${loadingNote(__("Reading…"))}`; return; }
  const shown = cfShown();
  const notes = [];
  if (f.noShell) notes.push(f.info && !f.info.running
    ? __("Listed from the engine's archive: the container does not run. Files can be read, saved and downloaded; removing one needs it running.")
    : __("Listed from the engine's archive: the container has no shell. Files can be read, saved and downloaded, not removed."));
  if (f.partial) notes.push(__("A very big folder: only its first entries are shown."));
  const newRow = f.creating ? `<div class="cf-row new">${cfIcon({ kind: f.creating, name: "" })}
      <input id="cf-new" placeholder="${f.creating === "dir" ? __("Name of the new folder") : __("Name of the new file")}" spellcheck="false" autocomplete="off">
      <span class="hint">${__("Enter · Esc")}</span></div>` : "";
  const rows = shown.map((e) => {
    const p = cfJoin(f.dir, e.name);
    const m = (f.info && f.info.mounts || []).find((x) => x.path === p);
    const canRm = !f.noShell;
    const noRm = cfNoRemove();
    return `<div class="cf-row k-${e.kind} ${f.sel === e.name ? "selected" : ""}" data-cf-entry="${esc(e.name)}">
      ${cfIcon(e)}<span class="n">${esc(e.name)}${e.link ? `<span class="hint"> → ${esc(e.link)}</span>` : ""}${m ? " " + cfMountTag(m) : ""}</span>
      <span class="cf-acts">
        <button class="icon-btn" data-cf-down="${esc(p)}" title="${e.kind === "dir" || e.linkDir ? __("Download as a .tar…") : __("Download…")}">${IC.download}</button>
        <button class="icon-btn danger" data-cf-rm="${esc(p)}" ${canRm ? `title="${__("Remove")}"` : `disabled title="${noRm}"`}>${IC.trash}</button>
      </span>
      <span class="sz">${e.kind === "file" ? bytes(e.size) : ""}</span>
      <span class="mt">${cfTime(e.mtime)}</span>
      <span class="md">${esc(e.mode)}</span></div>`;
  }).join("");
  el.innerHTML = `${notes.map((n) => `<div class="note info small">${n}</div>`).join("")}${newRow}
    ${f.dir !== "/" ? `<div class="cf-row up" data-cf-go="${esc(cfParent(f.dir))}"><span class="cf-ic">↑</span><span class="n">..</span></div>` : ""}
    ${rows || (f.filter ? `<div class="note">${__("Nothing here matches “{0}”.", esc(f.filter))}</div>` : `<div class="note">${__("An empty folder.")}</div>`)}`;
  const input = $("#cf-new");
  if (input) input.focus();
}

function paintCfPane() {
  const el = $("#cf-pane"), f = dk.files;
  if (!el || !f) return;
  if (!f.asked) {
    const dirs = f.entries.filter((e) => e.kind === "dir" || e.linkDir).length, files = f.entries.length - dirs;
    el.innerHTML = `<div class="note">${__("Pick a file to see it here; a folder opens with a click.")}${f.dir ? ` <span class="dim">${esc(f.dir)}${__(": {0} folder{1}, {2} file{3}.", dirs, dirs === 1 ? "" : "s", files, files === 1 ? "" : "s")}</span>` : ""}</div>`;
    return;
  }
  const file = f.file;
  const real = file ? file.path : f.asked;
  const head = `<div class="row file-head">
      ${fileIcon(baseName(f.asked))}<b class="mono selectable">${esc(f.asked)}</b>
      ${file && real !== f.asked ? `<span class="dim small">→ <span class="mono selectable">${esc(real)}</span></span>` : ""}
      ${file ? `<span class="dim small mono">${bytes(file.size)} · ${esc(file.mode)}</span>` : ""}
      <span class="spacer"></span>
      <button class="btn" data-cf-down="${esc(real)}" ${file ? "" : "disabled"}>${IC.download}${__("Download…")}</button>
      <button class="btn danger" data-cf-rm="${esc(real)}" ${file && !f.noShell ? "" : `disabled title="${cfNoRemove()}"`}>${IC.trash}Delete</button>
    </div>`;
  if (f.reading) { el.innerHTML = `${head}${loadingNote(__("Reading…"))}`; return; }
  if (!file) { el.innerHTML = `${head}${f.msg}`; return; }
  if (file.tooBig) { el.innerHTML = `${head}<div class="note">${bytes(file.size)}${__(": too big to show here. <b>Download…</b> saves it on this computer.")}</div>`; return; }
  if (!file.text) { el.innerHTML = `${head}<div class="note">${__("A binary file ({0}): not shown here. <b>Download…</b> saves it on this computer.", bytes(file.size))}</div>`; return; }
  const m = cfMount(real);
  const ro = !!(m && !m.rw);
  const dirty = cfDirty();
  el.innerHTML = `${head}${f.msg}
    ${codeEditor({ id: "cf-text", text: f.draft, lang: langOf(baseName(real)), readonly: ro })}
    <div class="row">
      ${ro ? "" : `<button class="btn primary" data-cf-save ${dirty ? "" : "disabled"}>${__("Save (Ctrl+S)")}</button>
      <button class="btn" data-cf-revert ${dirty ? "" : "disabled"}>${__("Revert")}</button>`}
      <span class="small dim">${esc(cfWhere(real))}</span>
    </div>`;
}

// --- doing -------------------------------------------------------------------------------------------

async function cfSave() {
  const f = dk.files;
  if (!f || !f.file || !cfDirty()) return;
  const text = f.draft;
  try {
    await api().DockerWriteFile(f.id, f.file.path, text);
    f.file.content = text;
    f.file.size = new TextEncoder().encode(text).length;
    f.msg = "";
    toast(__("Saved"), f.file.path);
  } catch (e) {
    f.msg = `<div class="note error">${esc(e)}</div>`;
  }
  const ta = $("#cf-text");
  const pos = ta ? [ta.selectionStart, ta.scrollTop, ta.scrollLeft] : null;
  paintCfPane();
  const again = $("#cf-text");
  if (again && pos) {
    again.focus();
    again.setSelectionRange(pos[0], pos[0]);
    again.scrollTop = pos[1];
    again.scrollLeft = pos[2];
    codeSync(again);
  }
  // Its size and time in the list.
  if (cfParent(f.file.path) === f.dir) cfGo(f.dir, f.sel);
}

async function cfCreate(name) {
  const f = dk.files, kind = f.creating;
  name = name.trim();
  if (!name || name === "." || name === ".." || name.includes("/")) return toast(__("Not a name for it"), __("A name without /: it is made in this folder."), "error");
  const p = cfJoin(f.dir, name);
  try {
    await api().DockerNewFile(f.id, p, kind === "dir");
  } catch (e) { return toast(`${__("Could not make {0}", name)}`, String(e), "error"); }
  f.creating = "";
  await cfGo(f.dir, name);
  if (kind !== "file") return;
  // A new file is for writing in.
  await cfOpen(p, name);
  const ta = $("#cf-text");
  if (ta) ta.focus();
}

async function cfRemove(p) {
  const f = dk.files;
  const e = f.entries.find((x) => cfJoin(f.dir, x.name) === p);
  const dir = e ? e.kind === "dir" : false;
  if (!(await askConfirm(__("Remove it from the container?"), `${p}${__("{0} removed for good.", dir ? __(" and all in it are") : " is")}`))) return;
  try {
    await api().DockerRemovePath(f.id, p);
  } catch (err) { return toast(`${__("Could not remove {0}", p)}`, String(err), "error"); }
  toast(__("Removed"), p);
  const open = f.file ? f.file.path : f.asked;
  if (open && (open === p || open.startsWith(p + "/") || f.asked === p)) {
    f.file = null; f.asked = ""; f.draft = null; f.msg = "";
  }
  cfGo(f.dir);
}

async function cfDownload(p) {
  try {
    const to = await api().DockerDownload(dk.files.id, p);
    if (to) toast(__("Saved"), to);
  } catch (e) { toast(`${__("Could not download {0}", p)}`, String(e), "error"); }
}

async function cfUpload() {
  const f = dk.files;
  try {
    const names = await api().DockerUpload(f.id, f.dir);
    if (!names || !names.length) return;
    toast(`${__("Put {0} in {1}", names.length === 1 ? names[0] : `${__("{0} files", names.length)}`, f.dir)}`);
    cfGo(f.dir, names[0]);
  } catch (e) {
    toast(__("Could not upload"), String(e), "error");
    cfGo(f.dir);
  }
}

// cfEscape: Escape in the browser's inputs. It says whether it took it (otherwise it closes).
function cfEscape(ev) {
  const f = dk.files;
  if (!f) return false;
  const id = ev.target.id;
  if (id === "cf-path") { f.editing = false; paintCfBar(); return true; }
  if (id === "cf-new") { f.creating = ""; paintCfRows(); return true; }
  // WebKit's search field may have emptied itself before this: Escape in it always leaves it, and the
  // next one closes.
  if (id === "cf-filter") {
    ev.target.value = "";
    f.filter = "";
    ev.target.blur();
    paintCfRows();
    return true;
  }
  return false;
}

document.addEventListener("click", async (ev) => {
  const f = dk.files;
  if (!f || !dk.modal || dk.modal.kind !== "files") return;
  const el = ev.target.closest("[data-cf-go],[data-cf-reload],[data-cf-edit],[data-cf-entry],[data-cf-sort],[data-cf-new],[data-cf-upload],[data-cf-down],[data-cf-rm],[data-cf-save],[data-cf-revert]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.cfGo) return cfGo(d.cfGo);
  if (d.cfReload !== undefined) return cfGo(f.dir || "/", f.sel);
  if (d.cfEdit !== undefined) {
    if (ev.target !== el) return;
    f.editing = true;
    return paintCfBar();
  }
  if (d.cfDown) return cfDownload(d.cfDown);
  if (d.cfRm) return cfRemove(d.cfRm);
  if (d.cfEntry) {
    const e = f.entries.find((x) => x.name === d.cfEntry);
    if (!e) return;
    const p = cfJoin(f.dir, e.name);
    if (e.kind === "dir" || e.linkDir) return cfGo(p);
    if (e.kind === "other") { f.sel = e.name; paintCfRows(); return toast(__("Nothing to show"), `${__("{0} is a device, a socket or a pipe.", p)}`); }
    return cfOpen(p, e.name);
  }
  if (d.cfSort) {
    if (f.sort === d.cfSort) f.desc = !f.desc;
    else { f.sort = d.cfSort; f.desc = d.cfSort !== "name"; }
    return paintCfList();
  }
  if (d.cfNew) { f.creating = d.cfNew; return paintCfRows(); }
  if (d.cfUpload !== undefined) return cfUpload();
  if (d.cfSave !== undefined) return cfSave();
  if (d.cfRevert !== undefined) { f.draft = f.file.content; f.msg = ""; return paintCfPane(); }
});

document.addEventListener("input", (ev) => {
  const f = dk.files;
  if (!f) return;
  if (ev.target.id === "cf-filter") { f.filter = ev.target.value; return paintCfRows(); }
  if (ev.target.id === "cf-text") {
    f.draft = ev.target.value;
    const dirty = cfDirty();
    document.querySelectorAll("[data-cf-save],[data-cf-revert]").forEach((b) => (b.disabled = !dirty));
  }
});

// The browser's keys, before the screen under it sees them (its own Ctrl+S, Ctrl+F...). Escape that
// is not for an input goes on to docker.js: it closes the dialog.
window.addEventListener("keydown", (ev) => {
  const f = dk.files;
  if (!f || !dk.modal || dk.modal.kind !== "files") return;
  const t = ev.target;
  const take = (fn) => { ev.preventDefault(); ev.stopPropagation(); fn(); };
  if (ev.key === "Escape" && cfEscape(ev)) return take(() => {});
  if (ev.key === "Enter" && t.id === "cf-path") return take(() => cfGo(t.value.trim() || "/"));
  if (ev.key === "Enter" && t.id === "cf-new") return take(() => cfCreate(t.value));
  // The keys are the keymap's (Settings › Keymap).
  if (kmIs(ev, "files.save")) return take(cfSave);
  if (kmIs(ev, "files.filter")) return take(() => { const i = $("#cf-filter"); i.focus(); i.select(); });
  if (kmIs(ev, "files.editPath")) return take(() => { f.editing = true; paintCfBar(); });
  if (kmIs(ev, "files.up") && f.dir && f.dir !== "/") return take(() => cfGo(cfParent(f.dir)));
  if (ev.key === "Tab" && t.id === "cf-text" && !t.readOnly) {
    take(() => {});
    t.setRangeText("  ", t.selectionStart, t.selectionEnd, "end");
    t.dispatchEvent(new Event("input", { bubbles: true }));
  }
}, true);

// While a path is typed, a click on the bar's buttons leaves the focus in it (it would put the parts
// back, under the click).
document.addEventListener("mousedown", (ev) => {
  if (ev.target.closest && ev.target.closest("#cf-bar button") && $("#cf-path")) ev.preventDefault();
});

// The path typed and left: the parts again.
document.addEventListener("focusout", (ev) => {
  const f = dk.files;
  if (f && ev.target.id === "cf-path" && f.editing) setTimeout(() => { if (dk.files === f && f.editing && document.activeElement !== $("#cf-path")) { f.editing = false; paintCfBar(); } }, 0);
});
