// Variants ("New workspace" in the app): workspaces made from a base workspace, with their own
// project, profiles and image versions; and the question before starting a stack whose ports other
// containers hold (a base and its variants publish the same ones).
"use strict";

const VR = { draft: null, name: "", folder: "", autoFolder: true, profiles: new Set(), images: {}, error: "", busy: false };

async function openVariantModal() {
  let d;
  try { d = await api().VariantDraft(); } catch (e) { return toast(__("Cannot make a workspace"), String(e), "error"); }
  Object.assign(VR, { draft: d, name: d.name, folder: d.folder, autoFolder: true, error: "", busy: false, images: {} });
  VR.profiles = new Set((d.profiles || []).filter((p) => p.on).map((p) => p.name));
  if (!VR.profiles.size && (d.profiles || []).length) VR.profiles.add(d.profiles[0].name);
  paintVariantModal();
  const n = $("#vr-name");
  if (n) { n.focus(); n.select(); }
}

function closeVariantModal() {
  VR.draft = null;
  const el = $("#vr-modal");
  if (el) el.remove();
}

// A service is in the variant when it has no profiles or one of them is on.
function inVariant(img) {
  return !(img.profiles || []).length || img.profiles.some((p) => VR.profiles.has(p));
}

function paintVariantModal() {
  const d = VR.draft;
  if (!d) return;
  let el = $("#vr-modal");
  if (!el) {
    el = document.createElement("div");
    el.id = "vr-modal";
    el.className = "modal-back";
    document.body.appendChild(el);
  }
  const profiles = d.profiles || [];
  el.innerHTML = `<div class="modal vr-modal">
    <h2>${__("New workspace from {0}", esc(d.baseProject))}</h2>
    <p class="dim small vr-intro">${__("The same services, files and gateway as <b>{0}</b>, read from it each time: a change there is here too.", esc(d.baseProject))}
      ${__("Its own containers and volumes (its own data), its own profiles and environment, and the image versions you give below.")}</p>
    <div class="field"><span>${__("Name")}</span><input type="text" id="vr-name" value="${esc(VR.name)}" spellcheck="false" placeholder="${esc(d.baseProject)}${__("-pg17")}"></div>
    <div class="field"><span></span><span class="small dim">${__("The compose project: its containers are {0}-postgres-1 and so on.", esc(VR.name || "…"))}</span></div>
    <div class="field"><span>${__("Folder")}</span><div class="row"><input type="text" id="vr-folder" value="${esc(VR.folder)}" spellcheck="false" style="flex:1"><button class="btn" data-vr="folder">${__("Choose…")}</button></div></div>
    ${profiles.length ? `<div class="field" style="align-items:start"><span>${__("Profiles")}</span><div class="vr-chips">
      ${profiles.map((p) => `<button class="chip ${VR.profiles.has(p.name) ? "on" : ""}" data-vr-profile="${esc(p.name)}" title="${esc((p.services || []).join(", "))}">${VR.profiles.has(p.name) ? "✓ " : ""}${esc(p.name)}</button>`).join("")}
      <span class="small dim">${__("at least one; its services are in the workspace, none started")}</span></div></div>` : ""}
    <h3 class="vr-h">${__("Image versions <span class=\"dim small\" style=\"font-weight:400\">· left empty: the base's</span>")}</h3>
    <div class="vr-images">
      <table class="grid"><tr><th>${__("Service")}</th><th>${esc(d.baseProject)}</th><th>${__("This workspace")}</th></tr>
      ${(d.images || []).map((i) => `<tr class="${inVariant(i) ? "" : "off"}" title="${inVariant(i) ? "" : __("Not in the workspace with these profiles")}">
        <td>${esc(i.service)}${(i.profiles || []).length ? ` <span class="dim small">${esc(i.profiles.join(", "))}</span>` : ""}</td>
        <td class="mono small dim">${esc(i.image)}</td>
        <td><input type="text" class="mono" data-vr-image="${esc(i.service)}" value="${esc(VR.images[i.service] || "")}" placeholder="${esc(i.image)}" spellcheck="false"></td></tr>`).join("")}
      </table>
    </div>
    <div class="note small vr-ports">${__("It publishes the same ports as {0}: the two cannot run at once. Starting either one shows what holds its ports and offers to stop it.", esc(d.baseProject))}</div>
    ${VR.error ? `<div class="note error">${esc(VR.error)}</div>` : ""}
    <div class="row" style="gap:8px;margin-top:14px"><button class="btn" data-vr="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn primary" data-vr="create" ${VR.busy ? "disabled" : ""}>${VR.busy ? __("Creating…") : __("Create and open")}</button></div>
  </div>`;
}

async function createVariant() {
  const d = VR.draft;
  VR.busy = true; VR.error = ""; paintVariantModal();
  let root;
  try {
    root = await api().CreateVariant({ base: d.base, name: VR.name, folder: VR.folder, profiles: [...VR.profiles], images: VR.images });
  } catch (e) {
    VR.busy = false; VR.error = String(e); return paintVariantModal();
  }
  closeVariantModal();
  try { state.workspaces = (await api().Workspaces()) || []; } catch (e) { /* listed on the next look */ }
  toast(`${__("{0} is made", VR.name)}`, __("Made from {0}", d.baseProject));
  return openWorkspace(root);
}

document.addEventListener("click", async (ev) => {
  if (!VR.draft) return;
  const t = ev.target;
  if (t.id === "vr-modal") return closeVariantModal();
  const p = t.closest("[data-vr-profile]");
  if (p) {
    const name = p.dataset.vrProfile;
    if (VR.profiles.has(name)) {
      if (VR.profiles.size === 1) return toast(__("One profile stays on"), __("Turn another one on first."));
      VR.profiles.delete(name);
    } else VR.profiles.add(name);
    return paintVariantModal();
  }
  const b = t.closest("[data-vr]");
  if (!b) return;
  if (b.dataset.vr === "cancel") return closeVariantModal();
  if (b.dataset.vr === "create") return createVariant();
  if (b.dataset.vr === "folder") {
    const dir = await api().ChooseFolder("The workspace's folder: an empty one, or a new one");
    if (dir) { VR.folder = dir; VR.autoFolder = false; paintVariantModal(); }
  }
});

document.addEventListener("input", (ev) => {
  if (!VR.draft) return;
  const t = ev.target;
  if (t.id === "vr-name") {
    VR.name = t.value;
    // The folder follows the name while it is the suggested one.
    if (VR.autoFolder && t.value.trim()) {
      const draft = VR.draft;
      suggestedFolder(t.value.trim()).then((dir) => {
        if (!dir || VR.draft !== draft || !VR.autoFolder) return;
        VR.folder = dir;
        const f = $("#vr-folder");
        if (f) f.value = dir;
      });
    }
    const hint = t.closest(".field").nextElementSibling.querySelector(".small");
    if (hint) hint.textContent = `${__("The compose project: its containers are {0}-postgres-1 and so on.", t.value || "…")}`;
  }
  if (t.id === "vr-folder") { VR.folder = t.value; VR.autoFolder = false; }
  if (t.dataset.vrImage) VR.images[t.dataset.vrImage] = t.value;
});

document.addEventListener("keydown", (ev) => {
  if (!VR.draft) return;
  if (ev.key === "Escape") { ev.stopPropagation(); closeVariantModal(); }
}, true);

// --- starting: ports held by other containers ---------------------------------------------------------

async function startAll() {
  let clashes = [];
  try { clashes = (await api().CheckStart()) || []; } catch (e) { /* started as before */ }
  // A program holds only the gateway's port: the gateway starts on another one, which is told, not asked.
  if (clashes.length && clashes.every((c) => !c.containerId && c.instead)) {
    toast(__("Port {0} is in use", clashes[0].port), (clashes[0].server ? __("A program on the server holds it. The gateway starts on port {0} instead.", clashes[0].instead) : __("A program on this computer holds it. The gateway starts on port {0} instead.", clashes[0].instead)), "warn");
    return stackTask("Up");
  }
  if (!clashes.length) return stackTask("Up");
  const choice = await askPortClash(clashes);
  if (choice === "stop") return stackTask("UpStopping", [...new Set(clashes.map((c) => c.containerId).filter(Boolean))]);
  if (choice === "anyway") return stackTask("Up");
}

function askPortClash(clashes) {
  return new Promise((resolve) => {
    const el = document.createElement("div");
    el.className = "modal-back";
    const ids = [...new Set(clashes.map((c) => c.containerId).filter(Boolean))];
    const projects = [...new Set(clashes.map((c) => c.project).filter(Boolean))];
    const programs = clashes.find((c) => !c.containerId);
    const holders = [...projects, ...(programs ? [programs.server ? __("a program on the server {0}", programs.server) : __("a program on this computer")] : [])];
    const me = esc((state.workspace && state.workspace.project) || __("This workspace"));
    el.innerHTML = `<div class="modal sw-modal">
      <h2>${__("Ports in use")}</h2>
      <div class="sw-block warn">
        <div class="sw-title"><span class="hi-icon">!</span><b>${__("{0} port{1} held", clashes.length, clashes.length > 1 ? "s" : "")}</b>
          <span class="dim">${__("· by {0}", holders.length ? holders.map(esc).join(", ") : __("other containers"))}</span></div>
        <p>${__("{0} publishes these ports; something else holds them. Its services that need them, and those that depend on them, cannot start until they are free. The others start.", me)}</p>
        ${gatewayMoves(clashes)}
        <table class="grid sw-ports"><tr><th>${__("Port")}</th><th>${__("{0} needs it for", me)}</th><th>${__("Held by")}</th></tr>
          ${clashes.map((c) => `<tr><td class="mono">${c.port}</td><td>${esc(c.service)}</td><td>${heldBy(c)}</td></tr>`).join("")}
        </table>
        ${programs ? `<p class="small">${__("A program holds a port: stop it, or give the service another port (the gateway's: <span class=\"mono\">gateway.port</span> in rihtim.yaml).")}</p>` : ""}
      </div>
      <div class="row sw-actions"><button class="btn" data-pc="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
        <button class="btn${ids.length ? "" : " primary"}" data-pc="anyway" title="${__("The services whose ports are free start; those that need a held one, and those that depend on them, do not")}">${__("Start the others")}</button>
        ${ids.length ? `<button class="btn primary" data-pc="stop">${__("Stop {0} and start", ids.length === 1 ? __("the container") : `${__("those {0} containers", ids.length)}`)}</button>` : ""}</div>
    </div>`;
    document.body.appendChild(el);
    const done = (v) => { el.remove(); document.removeEventListener("keydown", onKey, true); resolve(v); };
    const onKey = (ev) => { if (ev.key === "Escape") { ev.stopPropagation(); done(null); } };
    document.addEventListener("keydown", onKey, true);
    el.addEventListener("click", (ev) => {
      if (ev.target === el) return done(null);
      const b = ev.target.closest("[data-pc]");
      if (b) done(b.dataset.pc === "cancel" ? null : b.dataset.pc);
    });
    el.querySelector(ids.length ? '[data-pc="stop"]' : '[data-pc="anyway"]').focus();
  });
}
