// Looking inside, in the Docker screens: a container's processes and changed files, an image's layers,
// a volume's files, and a shell with tools beside a container whose image has none. Uses docker.js's
// dialog (dk.modal) and terminal.js; its own buttons carry data-in-*.
"use strict";

// openInside shows a dialog (dk.modal.kind "inside") whose body is html(await load()).
async function openInside(title, load, html, tools) {
  const m = dk.modal = { kind: "inside", title, load, html, tools, data: null, error: "", loading: true };
  if (dk.detail) dk.detail = null;
  paintModalDk();
  return loadInside(m);
}

async function loadInside(m) {
  m.loading = true;
  try { m.data = await m.load(); m.error = ""; } catch (e) { m.error = String(e); }
  m.loading = false;
  if (dk.modal === m) paintModalDk();
}

function paintInsideModal(host) {
  const m = dk.modal;
  const scroll = host.querySelector(".dt-scroll"), top = scroll ? scroll.scrollTop : 0;
  host.innerHTML = `<div class="modal dk-modal dk-detail dk-inside">
    <div class="row"><h2 style="margin:0">${esc(m.title)}</h2><span class="spacer" style="flex:1"></span>
      <button class="btn" data-in-again ${m.loading ? "disabled" : ""}>${IC.restart}${__("Refresh")}</button>
      <button class="btn" data-dk-close>${__("Close")}</button></div>
    ${m.error ? `<div class="note error">${esc(m.error)}</div>` : ""}
    <div class="dt-scroll">${m.data ? m.html(m.data) : m.loading ? loadingNote() : ""}</div></div>`;
  const now = host.querySelector(".dt-scroll");
  if (now) now.scrollTop = top;
}

function topHTML(d) {
  if (!d.rows.length) return `<div class="note">${__("No process.")}</div>`;
  const last = d.titles.length - 1;
  return `<table class="grid dt-table"><tr>${d.titles.map((t) => `<th>${esc(t)}</th>`).join("")}</tr>
    ${d.rows.map((r) => `<tr>${r.map((v, i) => `<td class="mono small selectable ${i === last ? "dt-val" : ""}">${esc(v)}</td>`).join("")}</tr>`).join("")}</table>`;
}

const CHANGE_KINDS = { added: ["on", __("added")], changed: ["warnt", __("changed")], deleted: ["bad", __("deleted")] };

function changesHTML(d) {
  if (!d.list.length) return `<div class="note">${__("Nothing differs from its image. What is in its volumes is not counted.")}</div>`;
  return `<p class="small dim">${__("What differs from its image, and is lost when the container is removed. What is in its volumes is not counted.")}${d.total > d.list.length ? ` ${__("The first {0} of {1}.", d.list.length, d.total)}` : ""}</p>
    <table class="grid dt-table">${d.list.map((c) => {
      const [cls, text] = CHANGE_KINDS[c.kind] || ["", c.kind];
      return `<tr><td style="width:90px"><span class="tag ${cls}">${text}</span></td><td class="mono small selectable dt-val">${esc(c.path)}</td></tr>`;
    }).join("")}</table>`;
}

function layersHTML(list) {
  const total = list.reduce((a, l) => a + l.size, 0), max = Math.max(1, ...list.map((l) => l.size));
  return `<p class="small dim">${__("{0} steps, {1} in all; the newest first.", list.length, bytes(total))}</p>
    <table class="grid dt-table"><tr><th style="width:22%">${__("Size")}</th><th>${__("Step")}</th><th>${__("Created")}</th></tr>
    ${list.map((l) => `<tr class="${l.empty ? "stopped-row" : ""}"><td>${l.empty ? `<span class="dim small" title="${__("It adds no file: a setting")}">–</span>` : `<div class="row" style="flex-wrap:nowrap">${meter(l.size, max)}<span class="mono small" style="white-space:nowrap">${bytes(l.size)}</span></div>`}</td>
      <td class="mono small selectable dt-val">${esc(l.createdBy || l.comment)}${(l.tags || []).map((t) => ` <span class="tag">${esc(t)}</span>`).join("")}</td>
      <td class="small dim" style="white-space:nowrap">${l.created > 0 ? esc(ago(new Date(l.created * 1000).toISOString())) : ""}</td></tr>`).join("")}</table>`;
}

// A volume's files, through a helper container that mounts it: the file browser's tool, ended as the
// dialog closes (closeFilesTool).
async function openVolume(name) {
  toast(__("Opening {0}", name));
  let id;
  try { id = await api().DockerOpenVolume(name); } catch (e) { return toast(__("Could not open the volume"), String(e), "error"); }
  openFiles(id, name);
  dk.files.tool = id;
}

function closeFilesTool() {
  const f = dk.files;
  if (!f || !f.tool) return;
  api().DockerCloseTool(f.tool).catch(() => {});
  f.tool = "";
}

// A shell beside the container: a terminal session whose container is a helper, made anew each time it
// connects, as it ends with the container it looks into.
async function openDebug(id, name) {
  const s = newSession(id, `${name} · ${__("debug")}`, null);
  s.debug = id;
  T.active = s.key;
  if (dk.modal) closeModalDk();
  dk.tab = "terminal";
  state.view = "docker";
  render();
  await connect(s);
}

// debugTool makes a session's helper; null when the session was closed meanwhile.
async function debugTool(s) {
  closeDebugTool(s);
  const tool = await api().DockerDebug(s.debug);
  if (!T.sessions.includes(s)) { api().DockerCloseTool(tool).catch(() => {}); return null; }
  s.tool = tool;
  return tool;
}

function closeDebugTool(s) {
  if (!s.tool) return;
  api().DockerCloseTool(s.tool).catch(() => {});
  s.tool = "";
}

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-in-top],[data-in-changes],[data-in-debug],[data-in-layers],[data-in-volume],[data-in-again]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.inTop) return openInside(__("Processes of {0}", d.name), () => api().DockerTop(d.inTop), topHTML);
  if (d.inChanges) return openInside(__("Changed files of {0}", d.name), () => api().DockerChanges(d.inChanges), changesHTML);
  if (d.inLayers) return openInside(__("Layers of {0}", d.inLayers.startsWith("sha256:") ? shortId(d.inLayers) : d.inLayers), () => api().DockerImageHistory(d.inLayers), layersHTML);
  if (d.inDebug) return openDebug(d.inDebug, d.name);
  if (d.inVolume) return openVolume(d.inVolume);
  if (d.inAgain !== undefined && dk.modal && dk.modal.kind === "inside") { const m = dk.modal; const p = loadInside(m); paintModalDk(); return p; }
});
