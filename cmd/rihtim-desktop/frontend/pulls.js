// Pulls of images through the pull service (internal/pull), wherever they come from: an extension,
// a backup's helper… pull:progress events, by why they are pulled. The progress line and the card
// of a pull that failed are the same everywhere (the Tools screen has its own: explorer.js).
"use strict";

// byReason: reason -> the last status of its pull; tried: reason -> each place that failed, in order.
const PULLS = { byReason: {}, tried: {} };

// Keeps a pull's status; true where the screen should be painted again (not every byte is).
function pullTrack(st) {
  if (!st || !st.reason) return false;
  const before = PULLS.byReason[st.reason];
  if (st.phase === "pulling" && st.attempt === 1 && (!before || before.phase !== "pulling" || before.image !== st.image)) PULLS.tried[st.reason] = [];
  if (st.phase === "error") (PULLS.tried[st.reason] = PULLS.tried[st.reason] || []).push({ registry: st.registry, error: st.error || "" });
  PULLS.byReason[st.reason] = st;
  return true;
}

// The pull of reason as it goes: a line and a bar ("" where none runs).
function pullProgressHTML(reason) {
  const p = PULLS.byReason[reason];
  if (!p || p.phase !== "pulling") return "";
  const pct = typeof xpPullPercent === "function" ? xpPullPercent(p) : null;
  const line = typeof xpPullLine === "function" ? xpPullLine(p) : p.text;
  const of = p.of > 1 ? ` · ${__("{0} of {1}", p.attempt, p.of)}` : "";
  return `<div class="bk-progress"><div class="bk-prog-line small dim"><span class="mono">${esc(p.image)}</span> · ${esc(line)}${esc(of)}</div>${pct !== null ? `<div class="bk-prog-bar"><div style="width:${pct}%"></div></div>` : ""}</div>`;
}

// docker save's command for the image, to run on a computer that can pull it.
function pullSaveCommand(image) {
  const file = String(image).replace(/^.*\//, "").replace(/[:@]/g, "-") + ".tar.gz";
  return `docker pull ${image} && docker save ${image} | gzip > ${file}`;
}

// The card of an image that could not be pulled: what each place said, and the ways out (a file,
// again, the registry settings). retry: the attributes of the button that tries again.
function pullErrorHTML(image, reason, retry) {
  const tried = PULLS.tried[reason] || [];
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
  const el = ev.target.closest("[data-pull-load],[data-pull-copy]");
  if (!el) return;
  if (el.dataset.pullLoad) return pullLoadFile(el.dataset.pullLoad);
  if (el.dataset.pullCopy) {
    navigator.clipboard.writeText(el.dataset.pullCopy).then(() => toast(__("Copied"), el.dataset.pullCopy)).catch(() => {});
  }
});

if (window.runtime) {
  window.runtime.EventsOn("pull:progress", (st) => {
    if (pullTrack(st) && state.view === "extensions" && typeof paintExtensions === "function") paintExtensions();
  });
}
