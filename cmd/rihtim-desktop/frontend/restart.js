// The Restart dialog of a service, or of the whole stack, and a service's Recreate dialog (its
// container removed and created afresh, picking up a changed mounted file or variable that a
// restart does not; ticked, its volumes are deleted too, as a restart's are): a plain restart, or, ticked, one that
// deletes the volumes first so it starts afresh. Deleting asks for the service's (the project's)
// name typed in, as deleting a protected branch does: one click is not enough to lose the data.
// Before that, it lists the volumes deleting would delete and those it keeps (another service's
// too, or external); with none to delete, deleting is not offered.
//
// With data to delete, "Back up first" (on by default) archives each volume it deletes to the backup
// folder before anything is deleted, its containers stopped for the copy; if a backup fails, the
// reset stops there and nothing is deleted.
//
// Keyboard: Enter presses the focused button, so Enter on Cancel cancels. Elsewhere in the dialog
// Enter runs the default action, the button that is focused when the dialog opens. With the
// volumes ticked, Enter restarts only from the name field, once the name is typed in full.

// plan: null while the volumes are read, then {delete: [names], kept: [{name, why}]}, or {error}.
// backup: "back up first" is ticked; dir: the folder it writes to ("" until read, kept between opens).
const RS = { target: null, wipe: false, typed: "", busy: false, plan: null, seq: 0, backup: true, dir: "" };

function openRestartModal(target) {
  const ws = state.workspace || {};
  RS.target = target.stack
    ? { stack: true, word: ws.project || "", label: ws.project || __("the stack") }
    : { name: target.name, word: target.name, label: target.label || target.name, recreate: !!target.recreate };
  RS.wipe = false; RS.typed = ""; RS.busy = false; RS.plan = null; RS.backup = true;
  paintRestartModal();
  loadRestartPlan();
  if (!RS.dir) {
    api().BackupFolder().then((d) => { RS.dir = d || ""; if (RS.target) paintRestartModal(currentFocus()); }).catch(() => {});
  }
}

async function loadRestartPlan() {
  const seq = ++RS.seq;
  const t = RS.target;
  let plan;
  try {
    plan = await api().RestartPlan(t.stack ? "" : t.name);
  } catch (e) {
    plan = { error: String(e) };
  }
  if (seq !== RS.seq || RS.target !== t) return;
  RS.plan = plan;
  paintRestartModal(currentFocus());
}

// currentFocus: what to focus again after a repaint, as paintRestartModal names it.
function currentFocus() {
  const f = document.activeElement;
  if (f && f.id === "rs-wipe") return "wipe";
  if (f && f.id === "rs-backup") return "backup";
  return "go";
}

// toBackUp: the volumes "back up first" archives; none while they could not be listed.
function toBackUp() {
  const p = RS.plan;
  return p && !p.error ? (p.delete || []) : [];
}

function backingUp() {
  return RS.wipe && RS.backup && toBackUp().length > 0;
}

// backupBlock: under the volumes, the "back up first" choice and where it writes.
function backupBlock(t) {
  if (!RS.wipe || !RS.plan) return "";
  if (RS.plan.error) {
    return `<p class="small dim rs-backup-off">${__("They cannot be backed up first while they cannot be listed: back them up on the Docker screen's Volumes tab.")}</p>`;
  }
  const n = toBackUp().length;
  if (!n) return "";
  return `<div class="rs-backup-box">
      <label class="check rs-backup"><input type="checkbox" id="rs-backup" ${RS.backup ? "checked" : ""}>
        ${n === 1 ? __("Back up the volume first") : __("Back up the {0} volumes first", n)}</label>
      ${RS.backup ? `<div class="small dim rs-backup-dir">${__("To")} <span class="mono selectable">${esc(RS.dir || __("the backup folder"))}</span>
          <button class="link small" data-rs="dir">${__("change…")}</button><br>
          ${t.stack ? __("Containers that use them stop for the copy. If a backup fails, nothing is deleted.") : __("Its container stops for the copy. If a backup fails, nothing is deleted.")}</div>` : ""}
    </div>`;
}

// canWipe: there is a volume to delete, or the volumes could not be read (the reset then says
// what it deleted).
function canWipe() {
  const p = RS.plan;
  return !!p && (!!p.error || (p.delete || []).length > 0);
}

function volumeList(names, cls) {
  return `<ul class="rs-vols ${cls}">${names.map((n) => `<li class="mono selectable">${esc(n)}</li>`).join("")}</ul>`;
}

function keptList(kept) {
  return `<ul class="rs-vols kept">${kept.map((k) => `<li><span class="mono selectable">${esc(k.name)}</span> <span class="dim">(${esc(k.why)})</span></li>`).join("")}</ul>`;
}

// planNote: under the checkbox, what deleting the data does.
function planNote(t, what) {
  const p = RS.plan;
  if (!p) return `<p class="dim small rs-plan"><span class="spinner"></span> ${t.stack ? __("Reading the stack's volumes…") : __("Reading its volumes…")}</p>`;
  const kept = p.kept || [];
  const del = p.delete || [];
  if (p.error) {
    return RS.wipe ? `<div class="note rs-danger">
        ${__("<b>All data will be deleted.</b> The volumes could not be listed ({0}).", esc(p.error))}
        ${t.stack ? __("Every volume of the stack is deleted for good, and it starts afresh.") : __("The volumes {0} mounts are deleted for good, and it starts afresh.", what)}
        ${t.stack ? __("One declared external is kept.") : __("A volume another service also mounts is kept, and so is one declared external.")}
        ${__("This cannot be undone.")}
      </div>` : "";
  }
  if (!del.length) {
    return `<p class="dim small rs-plan">${t.stack ? __("The stack has no volume to delete, so there is no data to delete.") : __("{0} has no volume of its own to delete, so there is no data to delete.", what)}</p>
      ${kept.length ? `<div class="small rs-plan">${__("Kept, as on any restart:")}${keptList(kept)}</div>` : ""}`;
  }
  if (!RS.wipe) return "";
  return `<div class="note rs-danger">
      <b>${del.length === 1 ? __("This volume is deleted for good:") : __("These {0} volumes are deleted for good:", del.length)}</b>
      ${volumeList(del, "gone")}
      ${kept.length ? `<span class="rs-kept-head">${__("Kept:")}</span>${keptList(kept)}` : ""}
      ${t.stack ? __("The stack starts afresh, as on its first start. This cannot be undone.") : __("{0} starts afresh, as on its first start. This cannot be undone.", what)}
    </div>`;
}

function closeRestartModal() {
  RS.target = null;
  RS.seq++;
  const el = $("#rs-modal");
  if (el) el.remove();
}

function restartConfirmed() {
  return !RS.wipe || (RS.target.word !== "" && RS.typed.trim() === RS.target.word);
}

// focus: what to focus once painted: "go" (the default action), "wipe" (the checkbox) or "typed".
function paintRestartModal(focus = "go") {
  const t = RS.target;
  if (!t) return;
  let el = $("#rs-modal");
  if (!el) {
    el = document.createElement("div");
    el.id = "rs-modal";
    el.className = "modal-back";
    document.body.appendChild(el);
  }
  const what = t.stack ? __("the stack") : `<b>${esc(t.label)}</b>`;
  el.innerHTML = `<div class="modal rs-modal">
    <h2>${t.stack ? (t.recreate ? __("Recreate the stack") : __("Restart the stack")) : (t.recreate ? __("Recreate {0}", esc(t.label)) : __("Restart {0}", esc(t.label)))}</h2>
    <p class="dim small">${t.stack
      ? __("Every container of the stack is removed and every service that is on starts again.")
      : t.recreate
        ? `${__("{0}'s container is removed and created afresh from its current configuration: a changed mounted file (a realm or config it imports on start), variable or compose setting is picked up. Its volumes are kept unless ticked below; the other services are not touched.", what)}`
        : `${__("{0} restarts; its other services are not touched.", what)}`}</p>
    <label class="check rs-wipe ${canWipe() ? "" : "disabled"}"><input type="checkbox" id="rs-wipe" ${RS.wipe ? "checked" : ""} ${canWipe() ? "" : "disabled"}>
      ${t.stack ? __("Also delete the stack's data") : __("Also delete its data")}${RS.plan && (RS.plan.delete || []).length
        ? ` ${__("({0} volume{1})", RS.plan.delete.length, RS.plan.delete.length === 1 ? "" : "s")}` : ""}</label>
    ${planNote(t, what)}
    ${backupBlock(t)}
    ${RS.wipe ? `<div class="rs-type"><span class="small">${__("To confirm, type <b class=\"mono selectable\">{0}</b> below:", esc(t.word))}</span>
        <input type="text" id="rs-typed" class="mono" value="${esc(RS.typed)}" spellcheck="false" autocomplete="off"></div>` : ""}
    <div class="row" style="gap:8px;margin-top:14px"><button class="btn" data-rs="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn ${RS.wipe ? "danger-solid" : "primary"}" data-rs="go" ${RS.busy || !restartConfirmed() ? "disabled" : ""}>${goLabel(t)}</button></div>
  </div>`;
  const input = $("#rs-typed");
  if (focus === "backup" && $("#rs-backup")) $("#rs-backup").focus();
  else if (input) { input.focus(); input.setSelectionRange(input.value.length, input.value.length); }
  else if (focus === "wipe") $("#rs-wipe").focus();
  else $('#rs-modal [data-rs="go"]').focus();
}

function goLabel(t) {
  if (backingUp()) return t.recreate ? __("Back up, delete data and recreate") : __("Back up, delete data and restart");
  if (RS.wipe) return t.recreate ? __("Delete data and recreate") : __("Delete data and restart");
  return t.recreate ? __("⟲ Recreate") : __("↻ Restart");
}

async function runRestart() {
  const t = RS.target;
  if (!t || !restartConfirmed()) return;
  const wipe = RS.wipe && canWipe();
  const backup = wipe && backingUp();
  const dir = RS.dir;
  closeRestartModal();
  if (t.stack) return stackTask("RestartStack", wipe, backup, dir);
  if (wipe) return task("ResetService", t.name, backup, dir);
  return task(t.recreate ? "Recreate" : "Restart", t.name);
}

async function chooseRestartBackupDir() {
  let d = "";
  try { d = await api().ChooseBackupFolder(RS.dir); } catch (e) { return toast(__("Could not choose a folder"), String(e), "error"); }
  if (d && RS.target) { RS.dir = d; paintRestartModal("backup"); }
}

document.addEventListener("click", (ev) => {
  if (!RS.target) return;
  const el = ev.target;
  if (el.id === "rs-modal") return closeRestartModal();
  const b = el.closest("[data-rs]");
  if (!b) return;
  if (b.dataset.rs === "cancel") return closeRestartModal();
  if (b.dataset.rs === "go") return runRestart();
  if (b.dataset.rs === "dir") return chooseRestartBackupDir();
});

document.addEventListener("change", (ev) => {
  if (!RS.target || ev.target.id !== "rs-backup") return;
  RS.backup = ev.target.checked;
  paintRestartModal("backup");
});

document.addEventListener("change", (ev) => {
  if (!RS.target || ev.target.id !== "rs-wipe") return;
  RS.wipe = ev.target.checked;
  RS.typed = "";
  paintRestartModal("wipe");
});

document.addEventListener("input", (ev) => {
  if (!RS.target || ev.target.id !== "rs-typed") return;
  RS.typed = ev.target.value;
  const go = $('#rs-modal [data-rs="go"]');
  if (go) go.disabled = RS.busy || !restartConfirmed();
});

document.addEventListener("keydown", (ev) => {
  if (!RS.target) return;
  if (ev.key === "Escape") { ev.preventDefault(); return closeRestartModal(); }
  if (ev.key !== "Enter") return;
  const el = ev.target;
  const modal = $("#rs-modal");
  // A button handles Enter itself, as a click: Cancel cancels, Restart restarts.
  if (el instanceof HTMLButtonElement && modal && modal.contains(el)) return;
  ev.preventDefault();
  if (RS.wipe && (!el || el.id !== "rs-typed")) return;
  if (restartConfirmed()) runRestart();
});
