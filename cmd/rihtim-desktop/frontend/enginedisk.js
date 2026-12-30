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

const ED_STEPS = {
  computer: [__("Look at this computer"), __("Whether other Linux distributions run in WSL, and free disk space")],
  trim: [__("Find the empty room"), __("Docker still runs")],
  close: [__("Stop Docker and WSL"), __("Windows gets at the disk only while nobody uses it")],
  compact: [__("Give the room back"), __("Windows takes the empty parts out of the disk")],
  move: [__("Move the disk"), __("It stays where it was until all of it is on the other drive")],
  again: [__("Start your containers"), __("Those that ran before")],
};
OE_JOBS.compact = {
  disk: true, steps: ED_STEPS, busy: __("Unused room is being given back to Windows"), failed: __("The room was not given back."), kept: __("Your containers, images and volumes are as they were."),
  cut: __("Giving room back to Windows was cut short"), finish: __("Docker has to be started again, with the containers that ran."),
};
OE_JOBS.move = {
  disk: true, steps: ED_STEPS, busy: __("Docker's disk is being moved"), failed: __("Docker's disk was not moved."), kept: OE_JOBS.compact.kept,
  cut: __("Moving Docker's disk was cut short"), finish: __("Rıhtım starts Docker again with the disk where it is now. Nothing in it was lost."),
};
Object.assign(OE_WHY, {
  "wsl-others": [__("Other Linux distributions run in WSL, and they would be closed with it."), __("They are named below. Save your work in them and close them, then try again."), "start"],
  drive: [__("Docker's disk is not where it was."), __("If the drive it is on was taken off or is locked, connect or unlock it, then start Docker again."), "start"],
  "move-room": [__("There is too little room on that drive."), __("Make room there, or choose another drive."), "start"],
});
Object.assign(OE_EVENTS, { compact: __("Unused room was given back to Windows"), move: __("The disk was moved to another drive") });

const edJob = () => { const j = oeJob(); return j && j.disk ? j : null; };
const edDrive = (folder) => (/^[A-Za-z]:/.test(folder) ? folder.slice(0, 2).toUpperCase() : folder);

/** About how much Windows would get back; null where it is not known how much Docker uses. */
function edSpare(k) {
  return k.used ? Math.max(0, k.file - k.used) : null;
}

function edLastHTML() {
  const job = !oeBusy() && edJob(), p = job && OE.setup.problem, notes = (job && OE.setup.notes) || [];
  if (p) {
    const why = p.code !== "crash" && OE_WHY[p.code] ? OE_WHY[p.code].slice(0, 2).join(" ") : "";
    return `<div class="oe-why" data-ed-why="${esc(p.code)}"><b>${job.failed}</b> ${why} ${OE.data.versions?.unfinished ? "" : job.kept}</div>
      <details class="oe-said" ${OE.open ? "open" : ""}><summary>${__("What it said")}</summary><pre class="selectable">${esc([p.text, ...(p.rows || [])].join("\n"))}</pre></details>`;
  }
  const freed = ED.freed === null || oeBusy() ? "" : `<p data-ed-freed>✓ ${ED.freed >= 1e6 ? __("Windows got {0} back.", bytes(ED.freed)) : __("There was nothing to give back.")}</p>`;
  return freed + (notes.length ? `<div class="oe-why" data-ed-notes><b>${__("It is done, but these containers did not start:")}</b><pre class="selectable">${esc(notes.join("\n"))}</pre><button class="btn small" data-oe-read>${__("Got it")}</button></div>` : "");
}

function edDrivesHTML(off) {
  if (!ED.drives) return "";
  const others = ED.drives.filter((d) => !d.here);
  if (!others.length) return `<p class="small dim" data-ed-none>${__("This computer has no other built-in drive Docker's disk could go to.")}</p>`;
  return `<div class="row" data-ed-drives><label class="oe-net">${__("Move to")} <select id="ed-to">${others.map((d) => `<option value="${esc(d.root)}" ${d.root === ED.to ? "selected" : ""}>${__("{0} ({1} free)", esc(d.root), bytes(d.free))}</option>`).join("")}</select></label>
    <button class="btn primary" data-ed-go ${off}>${__("Move…")}</button><button class="btn" data-ed-close>${__("Cancel")}</button></div>`;
}

/** The disk's card. It also stands where a full disk keeps Docker from running: it is a way out of that. */
function edHTML() {
  const k = OE.data && OE.data.disk;
  if (oeBusy() && edJob()) return oeSetupHTML(OE.data);
  if (!k) return "";
  const off = ds.task || oeBusy() ? "disabled" : "", spare = edSpare(k), worth = spare === null || spare >= ED_WORTH;
  const says = spare === null ? "" : worth ? __("Docker uses {0} of that; about {1} can be given back to Windows.", bytes(k.used), bytes(spare)) : __("Docker uses nearly all of that.");
  return `<div class="card oe" data-oe="disk"><h2>${__("Docker's disk")}</h2>
    <p>${__("It takes {0} on {1}, where {2} is free.", `<b>${bytes(k.file)}</b>`, esc(edDrive(k.folder)), bytes(k.free))} ${says}</p>
    ${edLastHTML()}
    <div class="row"><button class="btn" data-ed-compact ${worth ? off : "disabled"}>${__("Give the room back…")}</button>${ED.drives ? "" : `<button class="btn" data-ed-move ${off}>${__("Move to another drive…")}</button>`}</div>
    ${edDrivesHTML(off)}
    <p class="small dim">${__("What is deleted in Docker makes room for Docker, not for Windows, until it is given back here.")}<br><span class="selectable">${esc(k.folder)}</span></p></div>`;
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
  if (OE_JOBS[s.kind]?.disk) ED.freed = !s.problem && s.steps.length && s.steps.every((x) => x.state === "done") ? s.freed || 0 : null;
});
