// diagreport.js: the problem report (diag.go: MakeReport): one file with Rıhtım's log and the state of
// Docker and the workspace, for whoever looks for a fault. It is offered on every error, in App Settings,
// and after a crash.
"use strict";

function diagCardHTML() {
  return `<div class="pf-card">
      <h2>${__("Something went wrong?")}</h2>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Problem report")}</b><span>${__("One file with Rıhtım's errors and the state of Docker. Passwords, addresses and every name that is not a technical word are replaced by stand-ins; the workspace's files are not in it. The log takes 30 MB at most; the oldest part goes first.")}</span></div>
        <div class="row">
          <button class="btn" data-diag="logs">${__("See the logs")}</button>
          <button class="btn" data-diag="folder">${IC.folder}${__("Log folder")}</button>
          <button class="btn primary" data-diag="report">${__("Make a report…")}</button>
        </div>
      </div>
    </div>`;
}

// diagOnToast puts the way to the report on an error's notice.
function diagOnToast(el, title, body) {
  if (typeof diagLog === "function" && String(body) !== DIAG.told) diagLog("warn", "shown to the person", { detail: `${title}: ${body}` });
  const b = document.createElement("button");
  b.className = "link small";
  b.dataset.diag = "report";
  b.textContent = __("Problem report…");
  el.appendChild(b);
}

function diagDialogHTML(info) {
  return `<div class="modal dg-modal" role="dialog" aria-modal="true" aria-labelledby="dg-title">
    <h2 id="dg-title">${__("Problem report")}</h2>
    ${info.crashed ? `<div class="note warn">${__("Rıhtım ended unexpectedly the last time. Why is in the report.")}</div>` : ""}
    <p class="small dim">${__("The file has Rıhtım's errors with what led to them, and the state of this computer and Docker. Names of services, tables, folders and the like are hidden, the workspace's files are not in it. It stays on this computer until you share it.")}</p>
    <label class="field"><span>${__("What were you doing? (optional)")}</span>
      <textarea id="dg-note" rows="3" spellcheck="false" placeholder="${__("I pressed Start all, one service stayed red…")}"></textarea></label>
    <label class="field"><span>${__("Leave out these words too, such as your company's or a customer's name")}</span>
      <input type="text" id="dg-words" spellcheck="false" autocomplete="off" value="${esc((info.words || []).join(", "))}" placeholder="${__("separated by commas")}"></label>
    <label class="check"><input type="checkbox" id="dg-logs"> <span>${__("Add the last 40 log lines of the containers that failed. They are your own programs' words: names in them are hidden, look through them all the same before you share the file.")}</span></label>
    <div class="dg-out" id="dg-out"></div>
    <div class="row dg-actions"><button class="btn" data-dg="close">${__("Close")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn primary" data-dg="make">${__("Make the report")}</button></div>
  </div>`;
}

function diagDoneHTML(f) {
  return `<div class="note info"><b>${__("The report is ready ({0} KB)", f.kb)}</b>
    <div class="mono small selectable dg-path">${esc(f.path)}</div>
    <div class="small">${__("Drag the file into the chat with Claude, or send it to whoever helps you.")}</div>
    <div class="row dg-links"><button class="btn small-btn" data-dg="show">${IC.folder}${__("Show in folder")}</button>
      <button class="btn small-btn" data-dg="copy">${IC.copy}${__("Copy the path")}</button>
      ${f.names ? `<button class="link small" data-dg="names" title="${esc(f.names)}">${__("What the stand-ins stand for (for you only)")}</button>` : ""}</div></div>`;
}

const diagWords = (s) => String(s).split(/[,\n]/).map((w) => w.trim()).filter(Boolean);

async function openDiagReport() {
  if (document.querySelector(".dg-back")) return;
  let info = { words: [] };
  try { info = await api().ReportInfo(); } catch (e) { /* the dialog opens without */ }
  const back = document.createElement("div");
  back.className = "modal-back dg-back";
  back.innerHTML = diagDialogHTML(info);
  document.body.appendChild(back);
  const q = (s) => back.querySelector(s);
  let made = null, busy = false;
  const close = () => { window.removeEventListener("keydown", onKey, true); back.remove(); };
  const onKey = (ev) => { if (ev.key === "Escape") { ev.preventDefault(); ev.stopImmediatePropagation(); close(); } };
  window.addEventListener("keydown", onKey, true);
  back.addEventListener("click", async (ev) => {
    if (ev.target === back && !busy) return close();
    const b = ev.target.closest("[data-dg]");
    if (!b) return;
    switch (b.dataset.dg) {
      case "close": return close();
      case "show": return api().RevealPath(made.path);
      case "names": return api().RevealPath(made.names);
      case "copy": return navigator.clipboard.writeText(made.path).then(() => toast(__("Copied"), made.path), () => {});
    }
    if (busy) return;
    busy = b.disabled = true;
    q("#dg-out").innerHTML = `<div class="note info">${__("Looking at the computer, Docker and the workspace… up to 20 seconds.")}</div>`;
    try {
      made = await api().MakeReport(q("#dg-note").value, diagWords(q("#dg-words").value), q("#dg-logs").checked);
      q("#dg-out").innerHTML = diagDoneHTML(made);
    } catch (e) {
      q("#dg-out").innerHTML = `<div class="note error">${esc(String(e))}</div>`;
    }
    busy = b.disabled = false;
  });
  q("#dg-note").focus();
}

document.addEventListener("click", (ev) => {
  const b = ev.target.closest && ev.target.closest("[data-diag]");
  if (!b) return;
  if (b.dataset.diag === "report") return openDiagReport();
  if (b.dataset.diag === "logs") { state.view = "activity"; state.activityTab = "app"; return render(); }
  if (b.dataset.diag === "folder") api().ReportInfo().then((i) => api().RevealPath(i.logDir));
});

// After a crash the report is offered once, by itself.
window.addEventListener("DOMContentLoaded", async () => {
  try {
    const info = await api().ReportInfo();
    if (info.crashed && !sessionStorage.getItem("diag.crash")) {
      sessionStorage.setItem("diag.crash", "1");
      toast(__("Rıhtım ended unexpectedly the last time"), __("Why is in the log. With a problem report it can be found."), "error");
    }
  } catch (e) { /* an app without it */ }
});
