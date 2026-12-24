// Restore a volume from a backup: pick one of its archives (or any .tar.gz), see what is replaced and
// which containers stop for it, and type the volume's name to confirm, as deleting data asks.
// Uses app.js helpers ($, esc, api, toast), docker.js (bytes, dk) and guardrails.js (bkRunningUsers).
"use strict";

// {volumes, volume, archives (null while loading), source, safety, typed, busy, error}
let BR = null;

async function openRestoreModal(volumes, volume) {
  volumes = (volumes || []).filter(Boolean);
  if (!volumes.length) return;
  BR = { volumes, volume: volume || volumes[0], archives: null, source: "", safety: true, typed: "", busy: false, error: "" };
  paintRestoreModal("cancel");
  await brLoadArchives();
}

async function brLoadArchives() {
  if (!BR) return;
  const vol = BR.volume;
  BR.archives = null;
  try {
    const list = (await api().BackupArchives(vol)) || [];
    if (!BR || BR.volume !== vol) return;
    BR.archives = list;
    if (!BR.source && list.length) BR.source = list[0].location;
  } catch (e) {
    if (!BR) return;
    BR.archives = [];
    BR.error = String(e);
  }
  paintRestoreModal();
}

function closeRestoreModal() {
  BR = null;
  const el = $("#br-modal");
  if (el) el.remove();
}

function restoreConfirmed() {
  return !!(BR && BR.source && !BR.busy && BR.typed.trim() === BR.volume);
}

function brWhen(iso) {
  const t = Date.parse(iso);
  return t ? new Date(t).toLocaleString() : "";
}

// focus: "cancel" (the default: this replaces data), "typed", or "" to leave it where it is.
function paintRestoreModal(focus = "") {
  if (!BR) return;
  let el = $("#br-modal");
  if (!el) {
    el = document.createElement("div");
    el.id = "br-modal";
    el.className = "modal-back";
    document.body.appendChild(el);
  }
  const active = document.activeElement;
  const keepTyped = active && active.id === "br-typed";
  const users = typeof bkRunningUsers === "function" ? bkRunningUsers(BR.volume) : [];
  const arts = BR.archives;
  const listed = arts && arts.some((a) => a.location === BR.source);

  el.innerHTML = `<div class="modal rs-modal br-modal">
    <h2>${__("Restore {0} from a backup", esc(BR.volume))}</h2>
    ${BR.volumes.length > 1 ? `<label class="field"><span>${__("Volume")}</span><select id="br-volume">
      ${BR.volumes.map((v) => `<option value="${esc(v)}" ${v === BR.volume ? "selected" : ""}>${esc(v)}</option>`).join("")}</select></label>` : ""}
    <div class="small" style="margin:10px 0 6px"><b>${__("Backup to restore")}</b></div>
    <div class="br-list">
      ${arts === null ? `<div class="dim small">${__("Looking for backups…")}</div>`
        : arts.length ? arts.map((a) => `<label class="radio br-item"><input type="radio" name="br-src" value="${esc(a.location)}" ${a.location === BR.source ? "checked" : ""}>
            <span>${esc(brWhen(a.createdAt))} <span class="dim">· ${bytes(a.size)}</span>${a.location.includes("before-restore") ? ` <span class="tag" title="${__("Saved just before an earlier restore")}">${__("before restore")}</span>` : ""}
              <div class="sub mono dim small" style="margin:2px 0 0">${esc(a.location)}</div></span></label>`).join("")
        : `<div class="dim small">${__("No backups of this volume in the backup folder or its schedules' folders.")}</div>`}
      ${BR.source && !listed ? `<label class="radio br-item"><input type="radio" name="br-src" value="${esc(BR.source)}" checked>
          <span class="mono small">${esc(BR.source)}</span></label>` : ""}
    </div>
    <div class="row" style="margin:6px 0 10px"><button class="btn small-btn" data-br-choose>${__("Choose another file…")}</button>
      <span class="dim small">${__("A backup on S3 can be downloaded and chosen here.")}</span></div>
    <div class="note rs-danger">
      ${__("<b>Everything in {0} is replaced.</b> The data it holds now is deleted and the backup's put in its place.", esc(BR.volume))}
      ${users.length ? `<br>${users.length === 1
        ? __("The running container using it ({0}) is stopped for the restore and started again after it.", users.map((c) => `<b>${esc(c.service || c.name)}</b>`).join(", "))
        : __("The {0} running containers using it ({1}) are stopped for the restore and started again after it.", users.length, users.map((c) => `<b>${esc(c.service || c.name)}</b>`).join(", "))}` : ""}
    </div>
    <label class="check" style="margin:10px 0"><input type="checkbox" id="br-safety" ${BR.safety ? "checked" : ""}>
      ${__("First save the current data as a backup (so this restore can be undone)")}</label>
    <div class="rs-type"><span class="small">${__("To confirm, type <b class=\"mono selectable\">{0}</b> below:", esc(BR.volume))}</span>
      <input type="text" id="br-typed" class="mono" value="${esc(BR.typed)}" spellcheck="false" autocomplete="off"></div>
    ${BR.error ? `<div class="note bad-text" style="margin-top:10px">${esc(BR.error)}</div>` : ""}
    <div class="row" style="gap:8px;margin-top:14px"><button class="btn" data-br="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn danger-solid" data-br="go" ${restoreConfirmed() ? "" : "disabled"}>${BR.busy ? __("Restoring…") : __("Replace data and restore")}</button></div>
  </div>`;

  const input = $("#br-typed");
  if (focus === "typed" || keepTyped) { input.focus(); input.setSelectionRange(input.value.length, input.value.length); }
  else if (focus === "cancel") $('#br-modal [data-br="cancel"]').focus();
}

async function runRestore() {
  if (!restoreConfirmed()) return;
  const { volume, source, safety } = BR;
  BR.busy = true;
  BR.error = "";
  paintRestoreModal();
  toast(__("Restoring {0}…", volume), safety ? __("Saving the current data first") : __("Replacing its data"));
  try {
    const res = await api().RestoreVolume(volume, source, safety);
    closeRestoreModal();
    const restarted = (res && res.restarted) || [];
    toastWithFolder(__("Volume restored"), `${__("{0} now holds the backup of {1}", volume, source.split(/[\\/]/).pop())}${restarted.length ? ` ${__("· {0} container(s) started again", restarted.length)}` : ""}`,
      res && res.safetyBackup ? res.safetyBackup.location : "", __("Show the earlier data"));
    if (typeof dkLoadDf === "function") dkLoadDf(true);
  } catch (e) {
    if (!BR) return toast(__("Restore failed"), String(e), "error");
    BR.busy = false;
    BR.error = String(e);
    paintRestoreModal();
  }
}

// A toast with a "show in folder" link to path (none when path is ""). It stays a little longer than
// a plain one, to give time to click.
function toastWithFolder(title, body, path, label = __("Show in folder")) {
  const el = document.createElement("div");
  el.className = "toast";
  el.innerHTML = `<div class="tt">${esc(title)}</div>${body ? `<div class="tb">${esc(body)}</div>` : ""}
    ${path ? `<div class="tb"><button class="link small" data-bk-reveal="${esc(path)}">${IC.folder} ${esc(label)}</button></div>` : ""}`;
  $("#toasts").appendChild(el);
  setTimeout(() => el.remove(), path ? 12000 : 5000);
}

document.addEventListener("click", async (ev) => {
  const reveal = ev.target.closest("[data-bk-reveal]");
  if (reveal) { api().RevealPath(reveal.dataset.bkReveal); return; }
  const open = ev.target.closest("[data-bk-restore]");
  if (open) {
    const vols = open.dataset.bkRestore.split(",").map((v) => v.trim());
    return openRestoreModal(vols, vols[0]);
  }
  if (!BR) return;
  if (ev.target.id === "br-modal") return BR.busy ? undefined : closeRestoreModal();
  if (ev.target.closest("[data-br-choose]")) {
    try {
      const path = await api().ChooseBackupArchive(BR.volume);
      if (path && BR) { BR.source = path; BR.error = ""; paintRestoreModal(); }
    } catch (e) { /* cancelled */ }
    return;
  }
  const btn = ev.target.closest("[data-br]");
  if (!btn || btn.disabled) return;
  if (btn.dataset.br === "cancel") return BR.busy ? undefined : closeRestoreModal();
  if (btn.dataset.br === "go") return runRestore();
});

document.addEventListener("change", (ev) => {
  if (!BR) return;
  if (ev.target.name === "br-src") { BR.source = ev.target.value; BR.error = ""; return paintRestoreModal(); }
  if (ev.target.id === "br-safety") { BR.safety = ev.target.checked; return; }
  if (ev.target.id === "br-volume") {
    BR.volume = ev.target.value; BR.source = ""; BR.typed = ""; BR.error = "";
    paintRestoreModal();
    brLoadArchives();
  }
});

document.addEventListener("input", (ev) => {
  if (!BR || ev.target.id !== "br-typed") return;
  BR.typed = ev.target.value;
  const go = $('#br-modal [data-br="go"]');
  if (go) go.disabled = !restoreConfirmed();
});

document.addEventListener("keydown", (ev) => {
  if (!BR) return;
  if (ev.key === "Escape") { ev.stopPropagation(); if (!BR.busy) closeRestoreModal(); return; }
  // Enter restores only from the name field, once the name is typed in full.
  if (ev.key === "Enter" && ev.target.id === "br-typed") { ev.preventDefault(); runRestore(); }
}, true);
