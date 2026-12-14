// The Restart dialog of a service, or of the whole stack: a plain restart, or, ticked, one that
// deletes the volumes first so it starts afresh. Deleting asks for the service's (the project's)
// name typed in, as deleting a protected branch does: one click is not enough to lose the data.
// Before that, it lists the volumes deleting would delete and those it keeps (another service's
// too, or external); with none to delete, deleting is not offered.
//
// Keyboard: Enter presses the focused button, so Enter on Cancel cancels. Elsewhere in the dialog
// Enter runs the default action, the button that is focused when the dialog opens. With the
// volumes ticked, Enter restarts only from the name field, once the name is typed in full.

// plan: null while the volumes are read, then {delete: [names], kept: [{name, why}]}, or {error}.
const RS = { target: null, wipe: false, typed: "", busy: false, plan: null, seq: 0 };

function openRestartModal(target) {
  const ws = state.workspace || {};
  RS.target = target.stack
    ? { stack: true, word: ws.project || "", label: ws.project || "the stack" }
    : { name: target.name, word: target.name, label: target.label || target.name };
  RS.wipe = false; RS.typed = ""; RS.busy = false; RS.plan = null;
  paintRestartModal();
  loadRestartPlan();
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
  const focused = document.activeElement;
  paintRestartModal(focused && focused.id === "rs-wipe" ? "wipe" : "go");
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
  if (!p) return `<p class="dim small rs-plan"><span class="spinner"></span> Reading ${t.stack ? "the stack's" : "its"} volumes…</p>`;
  const kept = p.kept || [];
  const del = p.delete || [];
  if (p.error) {
    return RS.wipe ? `<div class="note rs-danger">
        <b>All data will be deleted.</b> The volumes could not be listed (${esc(p.error)}).
        ${t.stack ? "Every volume of the stack is deleted for good" : `The volumes ${what} mounts are deleted for good`}, and it starts afresh.
        ${t.stack ? "One declared external is kept." : "A volume another service also mounts is kept, and so is one declared external."}
        This cannot be undone.
      </div>` : "";
  }
  if (!del.length) {
    return `<p class="dim small rs-plan">${t.stack ? "The stack has" : `${what} has`} no volume ${t.stack ? "" : "of its own "}to delete, so there is no data to delete.</p>
      ${kept.length ? `<div class="small rs-plan">Kept, as on any restart:${keptList(kept)}</div>` : ""}`;
  }
  if (!RS.wipe) return "";
  return `<div class="note rs-danger">
      <b>${del.length === 1 ? "This volume is" : `These ${del.length} volumes are`} deleted for good:</b>
      ${volumeList(del, "gone")}
      ${kept.length ? `<span class="rs-kept-head">Kept:</span>${keptList(kept)}` : ""}
      ${t.stack ? "The stack starts" : `${what} starts`} afresh, as on its first start. This cannot be undone.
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
  const what = t.stack ? "the stack" : `<b>${esc(t.label)}</b>`;
  el.innerHTML = `<div class="modal rs-modal">
    <h2>Restart ${t.stack ? "the stack" : esc(t.label)}</h2>
    <p class="dim small">${t.stack
      ? "Every container of the stack is removed and every service that is on starts again."
      : `${what} restarts; its other services are not touched.`}</p>
    <label class="check rs-wipe ${canWipe() ? "" : "disabled"}"><input type="checkbox" id="rs-wipe" ${RS.wipe ? "checked" : ""} ${canWipe() ? "" : "disabled"}>
      Also delete ${t.stack ? "the stack's data" : "its data"}${RS.plan && (RS.plan.delete || []).length
        ? ` (${RS.plan.delete.length} volume${RS.plan.delete.length === 1 ? "" : "s"})` : ""}</label>
    ${planNote(t, what)}
    ${RS.wipe ? `<div class="rs-type"><span class="small">To confirm, type <b class="mono selectable">${esc(t.word)}</b> below:</span>
        <input type="text" id="rs-typed" class="mono" value="${esc(RS.typed)}" spellcheck="false" autocomplete="off"></div>` : ""}
    <div class="row" style="gap:8px;margin-top:14px"><button class="btn" data-rs="cancel">Cancel</button><span class="spacer" style="flex:1"></span>
      <button class="btn ${RS.wipe ? "danger-solid" : "primary"}" data-rs="go" ${RS.busy || !restartConfirmed() ? "disabled" : ""}>${RS.wipe ? "Delete data and restart" : "↻ Restart"}</button></div>
  </div>`;
  const input = $("#rs-typed");
  if (input) { input.focus(); input.setSelectionRange(input.value.length, input.value.length); }
  else if (focus === "wipe") $("#rs-wipe").focus();
  else $('#rs-modal [data-rs="go"]').focus();
}

async function runRestart() {
  const t = RS.target;
  if (!t || !restartConfirmed()) return;
  const wipe = RS.wipe && canWipe();
  closeRestartModal();
  if (t.stack) return task("RestartStack", wipe);
  return task(wipe ? "ResetService" : "Restart", t.name);
}

document.addEventListener("click", (ev) => {
  if (!RS.target) return;
  const el = ev.target;
  if (el.id === "rs-modal") return closeRestartModal();
  const b = el.closest("[data-rs]");
  if (!b) return;
  if (b.dataset.rs === "cancel") return closeRestartModal();
  if (b.dataset.rs === "go") return runRestart();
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
