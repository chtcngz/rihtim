// Tools › Workspace Tools › Snapshots: the workspace's settings with the data of its volumes, saved,
// put back, or opened as a new workspace; and backups of a running database, which stop nothing. The Go side is snapshots.go. Also here: the question about a
// restore that was interrupted, asked as the workspace opens, and why the window does not close while
// one of these runs.
"use strict";

// What is written in the form, the step the running operation is at, and the workspaces whose
// interrupted restore was asked about already.
const SNAP = { note: "", data: true, step: null, asked: new Set(), repaint: null, quit: false, db: "" };

// Task titles, as the Go side names them.
const SNAP_COPY = "Open a snapshot as a new workspace", SNAP_RECOVER = "Bring back the data from before the restore", SNAP_BACKUP = "Back up a running database";
const SNAP_TITLES = ["Take a snapshot", "Restore a snapshot", SNAP_COPY, SNAP_RECOVER, SNAP_BACKUP];

const snapWhen = (iso) => new Date(iso).toLocaleString(LANG === "tr" ? "tr-TR" : "en-GB", { dateStyle: "medium", timeStyle: "short" });
// The task's title as the Go side translates it.
const snapLabel = (v) => (state.tasks.find((t) => t.id === v.Task) || {}).label || v.Title;
const snapVolumes = (s) => s.Volumes || [];
const snapName = (s) => s.Note || snapWhen(s.Created);

function snapStep(s) {
  const v = s.Volume;
  const text = {
    dump: () => __("Backing up {0}", v),
    archive: () => __("Saving {0}", v), check: () => __("Checking the archive of {0}", v),
    unpack: () => __("Unpacking {0}, beside the data in use", v), verify: () => __("Reading {0} back", v),
    swap: () => __("Putting {0} in place", v), undo: () => __("Bringing back {0}", v),
  }[s.Phase];
  return text ? text() : __("Putting the settings files in place");
}

// The bar of the running operation. Its total can be unknown, or grow past what was measured before.
function snapProgress(step) {
  if (!step) return `<span class="spinner"></span> ${__("Working…")}`;
  const part = step.Total > 0 ? Math.min(100, Math.round(100 * step.Done / step.Total)) : 0;
  return `<div class="lab-row"><span class="spinner"></span><span>${esc(snapStep(step))}</span>
      <small>${step.Total > 0 ? `${bytes(Math.min(step.Done, step.Total))} / ${bytes(step.Total)}` : step.Done > 0 ? bytes(step.Done) : ""}</small></div>
    ${step.Total > 0 ? `<div class="imp-bar" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${part}"><span style="width:${part}%"></span></div>` : ""}`;
}

// What a snapshot does not hold: folders of this machine, volumes of others.
function snapOutside(list) {
  if (!(list || []).length) return "";
  const seen = new Set(list.map((o) => (o.Source || o.Path) + (o.Service ? ` (${o.Service})` : "")));
  return `<details><summary>${__("Not in it: {0} places outside the workspace's own volumes", seen.size)}</summary>
    <ul class="snap-list mono small">${[...seen].map((s) => `<li>${esc(s)}</li>`).join("")}</ul></details>`;
}

function snapRow(s, off) {
  if (s.Broken) {
    return `<li class="snap" data-snap="${esc(s.ID)}"><div class="snap-text"><b>${__("Damaged snapshot")}</b> <small class="mono">${esc(s.ID)}</small>
      <div class="warn-text">${__("Its description cannot be read. It cannot be restored.")}</div></div>
      <button class="btn small-btn danger" data-snap-do="delete" ${off}>${__("Delete")}</button></li>`;
  }
  const vols = snapVolumes(s), size = vols.reduce((n, v) => n + v.Tree.Bytes, 0);
  const what = [__("{0} settings files", Object.keys(s.Files || {}).length)];
  if (s.Data) what.push(__("{0} volumes, {1}", vols.length, bytes(size)));
  if (s.Packed) what.push(__("{0} on disk", bytes(s.Packed)));
  return `<li class="snap" data-snap="${esc(s.ID)}"><div class="snap-text"><b>${esc(snapName(s))}</b>
      ${s.Safety ? `<span class="tag" title="${__("Taken by a restore, just before it replaced this")}">${__("before a restore")}</span>` : ""}
      ${s.Data ? "" : `<span class="tag">${__("settings only")}</span>`}
      <div><small>${s.Note ? esc(snapWhen(s.Created)) + " · " : ""}${what.join(" · ")}</small></div>${snapOutside(s.Outside)}</div>
    <div class="lab-row snap-do"><button class="btn small-btn" data-snap-do="restore" ${off}>${__("Restore…")}</button>
      <button class="btn small-btn" data-snap-do="copy" ${off}>${__("Open as a new workspace…")}</button>
      <button class="btn small-btn" data-snap-do="show">${__("Show in folder")}</button>
      <button class="btn small-btn danger" data-snap-do="delete" ${off}>${__("Delete")}</button></div></li>`;
}

const SNAP_KINDS = { postgres: "PostgreSQL", redis: "Redis" };

function snapBackupForm(v, off) {
  const list = v.Databases || [];
  return `<div class="card"><h2>${__("Back up a running database")}</h2>
      <p>${__("Saves what a PostgreSQL or a Redis holds to files of its own, <b>without stopping any service</b>. Settings and other volumes are not in it, and Rıhtım does not put it back by itself: use a snapshot for that. The whole database is read, so a busy one may slow down meanwhile. The files are not encrypted.")}</p>
      ${list.length ? `<div class="lab-row"><label class="lab-pick">${__("Database")} <select data-snap-db>${list.map((d) =>
        `<option value="${esc(d.ID)}" ${d.ID === SNAP.db ? "selected" : ""}>${esc(d.Service || d.Name)}${list.some((o) => o !== d && o.Service === d.Service) ? ` (${esc(d.Name)})` : ""} · ${SNAP_KINDS[d.Kind]}</option>`).join("")}</select></label>
        <button class="btn primary" data-snap-backup ${off}>${__("Back up")}</button></div>` : `<p class="muted">${__("No PostgreSQL or Redis of this workspace is running.")}</p>`}</div>`;
}

function snapBackupRow(b, off) {
  if (b.Broken) {
    return `<li class="snap" data-backup="${esc(b.ID)}"><div class="snap-text"><b>${__("Damaged backup")}</b> <small class="mono">${esc(b.ID)}</small>
      <div class="warn-text">${__("Its description cannot be read, or a file of it is missing.")}</div></div>
      <button class="btn small-btn danger" data-backup-do="delete" ${off}>${__("Delete")}</button></li>`;
  }
  const what = [snapWhen(b.Created)];
  if (b.Kind === "postgres") what.push(__("Databases: {0}", b.Files.map((f) => f.Database).join(", ")));
  what.push(__("{0} on disk", bytes(b.Files.reduce((n, f) => n + f.Bytes, 0))));
  return `<li class="snap" data-backup="${esc(b.ID)}"><div class="snap-text"><b>${esc(b.Service || b.Container)}</b> <span class="tag">${SNAP_KINDS[b.Kind] || esc(b.Kind)}</span>
      <div><small>${esc(what.join(" · "))}</small></div></div>
    <div class="lab-row snap-do"><button class="btn small-btn" data-backup-do="how">${__("How to load it…")}</button>
      <button class="btn small-btn" data-backup-do="show">${__("Show in folder")}</button>
      <button class="btn small-btn danger" data-backup-do="delete" ${off}>${__("Delete")}</button></div></li>`;
}

function snapHTML(v) {
  if (v.Variant) return `<div class="note">${__("Snapshots of a variant are not supported. Open its base workspace.")}</div>`;
  const off = v.Task || v.Interrupted ? "disabled" : "";
  const running = v.Task ? `<div class="card snap-running"><h2>${esc(snapLabel(v))}</h2><div data-snap-step>${snapProgress(SNAP.step)}</div>
      ${v.Title === SNAP_RECOVER ? "" : `<div class="lab-row" style="margin:12px 0 0"><button class="btn" data-snap-cancel>${__("Cancel")}</button>
        <small>${v.Title === "Restore a snapshot" ? __("Cancelled, everything goes back to how it was.") : v.Title === SNAP_BACKUP ? __("The services keep running.") : ""}</small></div>`}</div>` : "";
  const interrupted = v.Interrupted && !v.Task ? `<div class="note error snap-cut" role="alert"><p>${__("The restore started on {0} did not end. The stack is not started until the data from before it is back.", esc(snapWhen(v.Interrupted)))}</p>
      <button class="btn primary" data-snap-recover>${__("Bring the earlier data back")}</button></div>` : "";
  const form = `<div class="card"><h2>${__("Take a snapshot of the workspace")}</h2>
      <p>${__("Saves rihtim.yaml, .env and the compose files with the data of the workspace's Docker volumes, on this computer. It is not encrypted. Your source code and folders of this machine are not in it.")}</p>
      <div class="lab-row"><input type="text" class="snap-note" data-snap-note maxlength="200" value="${esc(SNAP.note)}" placeholder="${__("Note, such as: before the migration")}" aria-label="${__("Note")}">
        <button class="btn primary" data-snap-take ${off}>${__("Take snapshot")}</button></div>
      <label class="check"><input type="checkbox" data-snap-data ${SNAP.data ? "checked" : ""}> ${__("With the data of the volumes: running services are stopped for it and started again")}</label></div>`;
  const list = v.List || [], backups = v.Backups || [];
  return `${interrupted}${running}${v.Task ? "" : form}
    <h2>${__("Snapshots")}</h2>${list.length ? `<ul class="snap-rows">${list.map((s) => snapRow(s, off)).join("")}</ul>` : `<p>${__("No snapshot yet.")}</p>`}
    ${v.Task ? "" : snapBackupForm(v, off)}
    ${backups.length ? `<h2>${__("Database backups")}</h2><ul class="snap-rows">${backups.map((b) => snapBackupRow(b, off)).join("")}</ul>` : ""}`;
}

async function snapView({ panel, run, live, root }) {
  const load = async () => {
    const v = await api().Snapshots(root);
    if (!live()) return;
    panel.innerHTML = snapHTML(v);
    const at = (q, type, fn) => { const el = panel.querySelector(q); if (el) el[type] = fn; };
    at("[data-snap-note]", "oninput", (e) => { SNAP.note = e.target.value; });
    at("[data-snap-data]", "onchange", (e) => { SNAP.data = e.target.checked; });
    // The list is painted again as the task begins (snapTaskStart) and as it ends.
    at("[data-snap-take]", "onclick", () => run(async () => { await api().TakeSnapshot(root, SNAP.note, SNAP.data); SNAP.note = ""; }));
    at("[data-snap-db]", "onchange", (e) => { SNAP.db = e.target.value; });
    at("[data-snap-backup]", "onclick", () => run(async () => { await api().BackUpDatabase(root, panel.querySelector("[data-snap-db]").value); }));
    at("[data-snap-cancel]", "onclick", (e) => { e.target.disabled = true; api().CancelTask(v.Task); });
    at("[data-snap-recover]", "onclick", () => run(() => snapRecover(root)));
    panel.onclick = (e) => {
      const db = e.target.closest("[data-backup-do]");
      if (db) {
        const id = db.closest("[data-backup]").dataset.backup, b = v.Backups.find((x) => x.ID === id);
        ({
          how: () => snapHow(b),
          show: () => run(() => api().ShowDatabaseBackup(root, id)),
          delete: async () => {
            if (!(await askConfirm(__("Delete the database backup?"), __("{0}\n\nThis cannot be undone.", b.Broken ? id : `${b.Service || b.Container} · ${snapWhen(b.Created)}`), { ok: __("Delete"), danger: true }))) return;
            run(async () => { await api().DeleteDatabaseBackup(root, id); await load(); });
          },
        })[db.dataset.backupDo]();
        return;
      }
      const b = e.target.closest("[data-snap-do]"), row = b && b.closest("[data-snap]");
      const s = row && v.List.find((x) => x.ID === row.dataset.snap);
      if (!s) return;
      ({
        restore: () => snapRestore(root, s),
        copy: () => snapCopy(root, s),
        show: () => run(() => api().ShowSnapshot(root, s.ID)),
        delete: async () => {
          if (!(await askConfirm(__("Delete the snapshot?"), __("{0}\n\nThis cannot be undone.", s.Broken ? s.ID : snapName(s)), { ok: __("Delete"), danger: true }))) return;
          run(async () => { await api().DeleteSnapshot(root, s.ID); await load(); });
        },
      })[b.dataset.snapDo]();
    };
  };
  SNAP.repaint = () => { if (live()) load().catch(() => { /* the next one tells */ }); };
  panel.innerHTML = `<p class="muted"><span class="spinner"></span> ${__("Loading…")}</p>`;
  await run(async () => {
    try { await load(); } catch (e) { if (live()) panel.innerHTML = ""; throw e; }
  });
}

// --- the dialogs ---------------------------------------------------------------------------------

function snapRestoreHTML(s) {
  const vols = snapVolumes(s), item = (t) => `<li>${esc(t)}</li>`;
  return `<div class="modal rs-modal" role="dialog" aria-modal="true" aria-labelledby="snap-title">
    <h2 id="snap-title">${__("Restore the snapshot {0}", esc(snapName(s)))}</h2>
    <div class="note rs-danger">${__("<b>What is there now is replaced:</b>")}
      <ul class="rs-vols">${Object.keys(s.Files || {}).sort().map(item).join("")}${vols.map((v) => item(v.Name + " · " + bytes(v.Tree.Bytes))).join("")}</ul></div>
    <ul class="snap-list small">
      ${s.Data ? `<li>${__("The services are stopped, and stay stopped after it: start them when you are ready.")}</li>` : `<li>${__("The snapshot has no volumes: the data stays as it is.")}</li>`}
      <li>${__("First what is there now is saved as a safety snapshot, so that this can be undone.")}</li>
      ${s.Data ? `<li>${__("The new data is unpacked and checked beside the one in use. If it is interrupted, the earlier data can be brought back.")}</li>` : ""}
      ${(s.Outside || []).length ? `<li>${__("Folders of this machine and volumes of others are not in it, and stay as they are.")}</li>` : ""}
    </ul>
    <div class="rs-type"><span class="small">${__("To confirm, type <b class=\"mono selectable\">{0}</b> below:", esc(s.Project))}</span>
      <input type="text" class="mono" data-snap-typed aria-label="${__("The project's name")}" spellcheck="false" autocomplete="off"></div>
    <div class="note bad-text" data-snap-error role="alert" style="margin-top:10px" hidden></div>
    <div class="row" style="gap:8px;margin-top:14px"><button class="btn" data-snap-no>${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn danger-solid" data-snap-go disabled>${__("Replace and restore")}</button></div></div>`;
}

function snapRestore(root, s) {
  const back = document.createElement("div"), before = document.activeElement;
  back.className = "modal-back";
  back.innerHTML = snapRestoreHTML(s);
  document.body.appendChild(back);
  const find = (q) => back.querySelector(q), typed = find("[data-snap-typed]"), go = find("[data-snap-go]"), error = find("[data-snap-error]");
  let busy = false;
  const ready = () => !busy && typed.value.trim() === s.Project;
  const close = () => {
    window.removeEventListener("keydown", key, true);
    back.remove();
    if (before && before.isConnected) before.focus();
  };
  const start = async () => {
    if (!ready()) return;
    busy = true;
    go.disabled = true;
    try {
      await api().RestoreSnapshot(root, s.ID, typed.value.trim());
      close();
    } catch (e) {
      error.textContent = labError(e);
      error.hidden = false;
      busy = false;
      go.disabled = !ready();
    }
  };
  // No shortcut of the window works under it.
  const key = (e) => {
    if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); if (!busy) close(); return; }
    if (e.key === "Enter" && e.target === typed) { e.preventDefault(); e.stopPropagation(); start(); return; }
    if (e.key === "Tab") {
      e.preventDefault();
      const all = [typed, find("[data-snap-no]"), go].filter((x) => !x.disabled), i = all.indexOf(document.activeElement);
      all[(i + (e.shiftKey ? all.length - 1 : 1) + all.length) % all.length].focus();
    }
  };
  window.addEventListener("keydown", key, true);
  typed.oninput = () => { go.disabled = !ready(); };
  go.onclick = start;
  find("[data-snap-no]").onclick = () => { if (!busy) close(); };
  find("[data-snap-no]").focus();
}

// The commands that load a database's backup beside the data in use.
function snapHow(b) {
  const commands = b.Restore.join("\n");
  dkForm({
    title: __("Load the backup of {0}", b.Service || b.Container), ok: __("Copy the commands"), wide: true,
    intro: b.Kind === "redis"
      ? __("Run these in a terminal. They start a second Redis with the backup in it, with no password and no port on this computer; the one in use is not touched. An image other than the official one may keep its data in another folder than /data.")
      : __("Run these in a terminal while the database runs. Each backup goes into a new database whose name ends in _restored; those in use are not touched. Look at it, then use it or rename it. Roles are not in the backup: on another server, make them first."),
    fields: [{ kind: "html", key: "how", html: `<pre class="snap-commands mono selectable">${esc(commands)}</pre>` }],
    submit: async () => { await navigator.clipboard.writeText(commands); toast(__("Copied"), ""); },
  });
}

function snapCopy(root, s) {
  dkForm({
    title: __("Open the snapshot as a new workspace"), ok: __("Create"),
    intro: __("Makes a new workspace with volumes of its own from the snapshot; this one is not touched. Folders it mounts from this machine are not copied. Both use the same ports: stop one before you start the other."),
    fields: [{ key: "name", label: __("Project name"), value: s.Project + "-copy" }],
    submit: async (v) => { await api().CopySnapshot(root, s.ID, v.name); },
  });
}

// Starts the recovery; on another engine than the restore's only once the user says so.
async function snapRecover(root) {
  try { await api().RecoverRestore(root, false); }
  catch (e) {
    if (labError(e) !== "other-engine") throw e;
    if (!(await askConfirm(__("Go on with this Docker?"), __("The restore was interrupted on another Docker engine than the one in use now. If you only switched to another one, switch back first.\n\nIf Docker was installed anew, go on: the volumes are made again from the safety snapshot."), { ok: __("Go on here"), danger: true }))) return;
    await api().RecoverRestore(root, true);
  }
}

// Asks about an interrupted restore, once each time the workspace is opened.
async function snapAsk() {
  const w = state.workspace, root = w && w.root;
  if (!root || !w.interrupted || SNAP.asked.has(root)) return;
  SNAP.asked.add(root);
  const yes = await askConfirm(__("A restore did not end"), __("Restoring a snapshot to {0} was interrupted. No data is lost: what was there before the restore can be brought back.\n\nThe stack is not started until then.", w.project || w.name || root),
    { ok: __("Bring the earlier data back"), no: __("Later"), danger: false });
  if (!yes || !state.workspace || state.workspace.root !== root) return;
  try { await snapRecover(root); } catch (e) { toast(__("The earlier data could not be brought back"), labError(e), "error"); }
}

// The window was asked to close while one of these runs.
async function snapQuit({ restore, recover, backup }) {
  const why = recover ? __("The data from before the restore is being brought back. Closing now would leave it halfway.")
    : restore ? __("A snapshot is being restored. Closing now would leave the data halfway.")
      : backup ? __("A database is being backed up. Closing now would leave the backup unfinished.")
      : __("A snapshot is being taken. Closing now would leave it unfinished, and the services stopped.");
  const then = recover ? __("Rıhtım can close by itself once it ends.")
    : restore ? __("You can cancel it: the earlier data is put back first, then Rıhtım closes.")
      : backup ? __("You can cancel it: what was saved so far is deleted, and the services keep running.") : __("You can cancel it: the services are started again first, then Rıhtım closes.");
  SNAP.quit = true;
  const yes = await askConfirm(__("Rıhtım cannot close yet"), why + "\n\n" + then, { ok: recover ? __("Close when it ends") : __("Cancel it and close"), no: __("Keep Rıhtım open"), danger: !recover });
  if (!SNAP.quit) return; // it ended meanwhile
  SNAP.quit = false;
  if (yes) await api().StopSnapshotAndQuit();
}

// --- what the window hears -----------------------------------------------------------------------

function snapListen() {
  on("snapshot:quit", snapQuit);
  on("snapshot:progress", (step) => {
    SNAP.step = step;
    const box = document.querySelector("[data-snap-step]");
    if (box) box.innerHTML = snapProgress(step);
  });
}

function snapTaskStart(t) {
  if (!SNAP_TITLES.includes(t.title)) return;
  SNAP.step = null;
  if (SNAP.repaint) SNAP.repaint();
}

async function snapTaskDone(t) {
  if (!SNAP_TITLES.includes(t.title)) return;
  SNAP.step = null;
  if (SNAP.repaint) SNAP.repaint();
  if (SNAP.quit) { SNAP.quit = false; if (confirmOpen) confirmOpen.done(false); }
  const root = state.workspace && state.workspace.root;
  // One that failed halfway is asked about anew.
  if (t.error) { SNAP.asked.delete(root); return; }
  if (t.title !== SNAP_COPY) return;
  const { Made } = await api().Snapshots(root).catch(() => ({}));
  if (!Made) return;
  api().Workspaces().then((list) => { state.workspaces = list || []; renderWorkspaceSwitcher(); }).catch(() => {});
  if (await askConfirm(__("Open the new workspace?"), __("It was made from the snapshot: {0}", Made), { ok: __("Open"), danger: false })) openWorkspace(Made);
}
