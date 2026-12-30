// The disk of Rıhtım's own Docker engine (internal/ownengine/disk.go): how much it takes on Windows, the
// room Docker does not use anymore given back, and the whole of it taken to another drive. A part of
// ownengine.js's card in the settings, and of its card on a full disk; uses its helpers.
"use strict";

const ED = {
  drives: null, // those it can go to, once they were asked for
  to: "",       // the one chosen
  freed: null,  // what Windows got back last, in bytes
};
// Less than this is not worth stopping Docker for.
const ED_WORTH = 1e9;
const ED_KINDS = { compact: 1, move: 1 };

const edKind = () => !!(OE.setup && ED_KINDS[OE.setup.kind]);
const edDrive = (folder) => (/^[A-Za-z]:/.test(folder) ? folder.slice(0, 2).toUpperCase() : folder);

/** About how much Windows would get back; null where it is not known how much Docker uses. */
function edSpare(k) {
  return k.used ? Math.max(0, k.file - k.used) : null;
}

function edTitle(setup, failed) {
  if (setup.kind === "move") return failed ? __("Docker's disk was not moved") : __("Docker's disk is being moved to {0}", esc(setup.to));
  return failed ? __("No room was given back") : __("Docker's disk is being made smaller");
}

function edProblemHTML() {
  const p = !oeBusy() && edKind() && OE.setup.problem;
  if (!p) return "";
  const known = OE_WHY[p.code] && p.code !== "crash" ? `${oeWhy(p)[0]} ${oeWhy(p)[1]}` : __("Your containers, images and volumes are as they were.");
  return `<p class="oe-why" data-ed-why="${esc(p.code)}"><b>${edTitle(OE.setup, true)}.</b> ${known}</p>
    <details class="oe-said" ${OE.open ? "open" : ""}><summary>${__("What it said")}</summary><pre class="selectable">${esc([p.text, ...(p.rows || [])].filter(Boolean).join("\n"))}</pre></details>`;
}

function edDrivesHTML(off) {
  if (!ED.drives) return "";
  const others = ED.drives.filter((d) => !d.here);
  if (!others.length) return `<p class="small dim" data-ed-none>${__("This computer has no other built-in drive Docker's disk could go to.")}</p>`;
  return `<div class="row" data-ed-drives><label class="oe-net">${__("Move to")} <select id="ed-to">${others.map((d) => `<option value="${esc(d.root)}" ${d.root === ED.to ? "selected" : ""}>${__("{0} ({1} free)", esc(d.root), bytes(d.free))}</option>`).join("")}</select></label>
    <button class="btn primary" data-ed-go ${off}>${__("Move…")}</button><button class="btn" data-ed-close>${__("Cancel")}</button></div>`;
}

function edHTML() {
  const k = OE.data && OE.data.disk;
  if (!k || (oeBusy() && oeChanges())) return "";
  const off = ds.task || oeBusy() ? "disabled" : "", spare = edSpare(k), worth = spare === null || spare >= ED_WORTH;
  const says = spare === null ? "" : worth ? __("Docker uses {0} of that; about {1} can be given back to Windows.", bytes(k.used), bytes(spare)) : __("Docker uses nearly all of that.");
  return `<div class="oe-events" data-ed="card"><h3>${__("Disk")}</h3>
    <p>${__("Docker's disk takes {0} on {1}, where {2} is free.", `<b>${bytes(k.file)}</b>`, esc(edDrive(k.folder)), bytes(k.free))} ${says}</p>
    ${ED.freed !== null && !oeBusy() ? `<p data-ed-freed>✓ ${ED.freed >= 1e6 ? __("Windows got {0} back.", bytes(ED.freed)) : __("There was nothing to give back.")}</p>` : ""}
    ${edProblemHTML()}
    <div class="row"><button class="btn" data-ed-compact ${worth ? off : "disabled"}>${__("Give the room back…")}</button>${ED.drives ? "" : `<button class="btn" data-ed-move ${off}>${__("Move to another drive…")}</button>`}</div>
    ${edDrivesHTML(off)}
    <p class="small dim">${__("What is deleted in Docker makes room for Docker, not for Windows, until it is given back here.")} <span class="selectable" title="${__("Where it is")}">${esc(k.folder)}</span></p></div>`;
}

const edStops = () => __("Docker stops, and with it every container. Those that run now are started again afterwards. Images, containers and volumes stay.");
const edWSL = () => __("All of WSL is closed for it. If another Linux distribution runs, nothing is begun and Rıhtım names it.");

async function edRun(kind, to) {
  if (oeBusy()) return;
  const k = OE.data.disk;
  if (!(await askConfirm(kind === "move" ? __("Move Docker's disk to {0}?", to) : __("Give the unused room back to Windows?"),
    `${edStops()}\n\n${kind === "move" ? __("Up to {0} is copied, which takes some minutes. Choose a drive that is always connected: without it Docker does not start.", bytes(k.used || k.file)) : __("It takes from a few seconds to a few minutes.")} ${edWSL()}`,
    { ok: kind === "move" ? __("Move") : __("Give back") }))) return;
  OE.asked = true;
  OE.setup = { kind, to, steps: [] };
  ED.freed = ED.drives = null;
  document.activeElement?.blur?.(); // a card with the focus in it is not drawn again
  oePaint();
  try { await (kind === "move" ? api().MoveOwnEngine(to) : api().CompactOwnEngine()); } catch (e) { toast(__("Could not start"), String(e), "error"); }
  OE.asked = false;
  return oeLoad();
}

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-ed-compact],[data-ed-move],[data-ed-go],[data-ed-close]");
  if (!el || el.disabled) return;
  if (el.dataset.edCompact !== undefined) return edRun("compact", "");
  if (el.dataset.edGo !== undefined) return edRun("move", ED.to);
  if (el.dataset.edClose !== undefined) ED.drives = null;
  else {
    try { ED.drives = (await api().OwnEngineDrives()) || []; } catch (e) { return toast(__("The drives could not be read"), String(e), "error"); }
    ED.to = (ED.drives.filter((d) => !d.here).sort((a, b) => b.free - a.free)[0] || {}).root || "";
  }
  document.activeElement?.blur?.();
  oePaint();
});
document.addEventListener("change", (ev) => { if (ev.target.id === "ed-to") ED.to = ev.target.value; });

if (window.runtime) window.runtime.EventsOn("engine:setup", (s) => {
  if (ED_KINDS[s.kind]) ED.freed = !s.problem && s.steps.length && s.steps.every((x) => x.state === "done") ? s.freed || 0 : null;
});
