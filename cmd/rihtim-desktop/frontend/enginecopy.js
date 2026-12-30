// From Docker Desktop to Rıhtım's own engine (enginecopy.go): a card in Docker's settings on a computer that
// has Docker Desktop. The engine is set up beside it, images and volumes are copied, Rıhtım is switched over
// to try it. Docker Desktop loses nothing, and goes only when the person removes it.
// Uses app.js's, settings.js's and ownengine.js's helpers.
"use strict";

const EC = {
  plan: null,        // EngineCopyPlan()
  error: "",
  open: false,
  images: new Set(), // the chosen ones, by first name
  volumes: new Set(),
  progress: null,    // the copying that runs, or the last one
  asked: false,      // for the copying of before this page was loaded
};

/** Docker Desktop is here, and the window shows this computer's Docker. */
const ecBeside = () => !!(OE.data && OE.data.desktop) && !dsIsRemote();

function ecCardHTML() {
  if (!OE.data) { oeWant(); return ""; }
  const d = OE.data;
  if (!ecBeside()) return "";
  if (Date.now() - OE.at > 2 * OE_EVERY) oeWant();
  if (!EC.asked) {
    EC.asked = true;
    api().EngineCopyState().then((p) => { if (p && !EC.progress) { EC.progress = p; oePaint(); } }).catch(() => {});
  }
  const off = ds.task || oeBusy() ? "disabled" : "";
  if (oeBusy() || (OE.setup && OE.setup.problem && !oeChanges() && !d.installed)) return oeSetupHTML(d);
  if (!d.installed) return `<div class="card oe" data-ec="offer"><h2>${__("Do without Docker Desktop <span class=\"hint\">optional</span>")}</h2>
    <p>${__("Rıhtım works with Docker Desktop as it is. If you would rather not have it, Rıhtım has a Docker engine of its own: it is set up beside Docker Desktop, and your images and volumes are copied over.")}</p>
    <ul class="oe-facts"><li>${__("Nothing is taken from Docker Desktop. You can try the engine and stay with Docker Desktop.")}</li>
      <li>${__("About 80 MB is downloaded; what you copy takes its room on the disk a second time.")}</li>
      <li>${__("If WSL has to be updated, Docker Desktop and your other Linux distributions close for a moment.")}</li></ul>
    <div class="row"><button class="btn" data-ec-setup ${off}>${d.begun ? __("Go on with the setup") : __("Set up beside Docker Desktop")}</button></div></div>`;
  return `<div class="card oe" data-ec="move"><h2>${__("From Docker Desktop to Rıhtım's engine <span class=\"hint\">Docker {0}</span>", esc(d.version))}</h2>
    <ol class="ec-steps">
      <li><b>${__("Copy")}</b><div class="small dim">${__("Images and the data in volumes. Containers are made again when you start a workspace on the engine.")}</div>
        ${ecProgressHTML()}<div class="row"><button class="btn" data-ec-open ${off}>${__("Choose what to copy…")}</button></div></li>
      <li><b>${__("Try it")}</b><div class="small dim">${d.used ? __("Rıhtım uses its own engine now. Terminals and IDEs outside Rıhtım still use Docker Desktop.") : __("Only Rıhtım changes over, and you can go back at any time. Stop your containers in Docker Desktop first: two engines cannot open the same port.")}</div>
        <div class="row"><button class="btn" data-ec-use="${d.used ? "" : "1"}" ${off}>${d.used ? __("Go back to Docker Desktop") : __("Use it in Rıhtım")}</button></div></li>
      <li><b>${__("Remove Docker Desktop")}</b><div class="small dim">${__("When everything works, and only if you want to: in Windows' settings, under Apps. That deletes what Docker Desktop has. A few minutes later every program finds Rıhtım's engine; keep Rıhtım open meanwhile, it brings the docker command back.")}</div></li>
    </ol>
    ${d.used ? "" : `<div class="row"><button class="btn danger" data-oe-remove ${off}>${__("Remove from this computer…")}</button></div>`}</div>`;
}

function ecProgressHTML() {
  const p = EC.progress;
  if (!p || !(p.items || []).length) return "";
  const n = p.items.filter((i) => i.state === "done").length, now = p.items.find((i) => i.state === "doing"), bad = p.items.filter((i) => i.state === "failed");
  const head = !p.over ? __("{0} of {1} copied", n, p.items.length) : n === p.items.length ? __("Everything you chose was copied: {0}.", n) : __("{0} of {1} copied. Copy again what is missing.", n, p.items.length);
  return `<div class="ec-progress" data-ec-progress="${p.over ? "over" : "runs"}"><div>${head}${p.over ? "" : ` <button class="link small" data-view="activity">${__("Activity")}</button>`}</div>
    ${now && !p.over ? `<div class="mono small ec-now">${esc(now.name)}</div><div class="oe-load">${meter(p.done || 0, p.total || 1)}<span class="small dim">${bytes(p.done || 0)}</span></div>` : ""}
    ${!p.over && (p.stopped || []).length ? `<div class="small dim">${__("Stopped in Docker Desktop meanwhile, and started again afterwards: {0}", esc(p.stopped.join(", ")))}</div>` : ""}
    ${bad.length ? `<ul class="ec-bad">${bad.map((i) => `<li><span class="mono">${esc(i.name)}</span>: ${esc(i.error)}</li>`).join("")}</ul>` : ""}</div>`;
}

// --- what to copy ---

const EC_SKIP = {
  driver: __("a plugin of Docker keeps its data"),
  removes: __("{0} is removed when it stops: stop it yourself first"),
};

function ecChoose(plan) {
  EC.images = new Set(plan.images.filter((i) => !i.target).map((i) => i.names[0]));
  EC.volumes = new Set(plan.volumes.filter((v) => !v.target && !v.skip).map((v) => v.name));
}

/** The chosen ones: their number, about how much room they take, what stops for them, what they replace. */
function ecSum() {
  const p = EC.plan, images = p.images.filter((i) => EC.images.has(i.names[0])), volumes = p.volumes.filter((v) => EC.volumes.has(v.name));
  const size = (l) => l.reduce((n, x) => n + x.size, 0);
  return {
    n: images.length + volumes.length,
    size: Math.min(size(images), p.layers || Infinity) + size(volumes),
    stops: [...new Set(volumes.flatMap((v) => v.running || []))],
    replaces: volumes.filter((v) => v.target).map((v) => v.name),
  };
}

function ecRowHTML(kind, name, x) {
  const same = x.target === "same", skip = x.skip ? EC_SKIP[x.skip].replace("{0}", (x.running || []).join(", ")) : "";
  const say = skip || (same ? __("already there") : x.target ? (kind === "volume" ? __("the engine has one of this name: it would be replaced") : __("the engine has another one of this name")) : x.outside ? __("its data is outside Docker and stays where it is") : (x.running || []).length ? __("in use by {0}", x.running.join(", ")) : "");
  const on = kind === "image" ? EC.images.has(name) : EC.volumes.has(name);
  return `<label class="ec-row ${same || skip ? "off" : ""}"><input type="checkbox" data-ec-pick="${kind}" value="${esc(name)}" ${on ? "checked" : ""} ${same || skip ? "disabled" : ""}>
    <span class="ec-name"><span class="mono">${esc(name)}</span>${say ? `<span class="small ${x.target === "other" ? "ec-warn" : "dim"}">${esc(say)}</span>` : ""}</span><span class="small dim nowrap">${bytes(x.size)}</span></label>`;
}

function ecListHTML(kind, title, rows) {
  const free = rows.filter((r) => !r.x.skip && r.x.target !== "same"), set = kind === "image" ? EC.images : EC.volumes;
  return `<div class="ec-list"><label class="ec-head"><input type="checkbox" data-ec-all="${kind}" ${free.length && free.every((r) => set.has(r.name)) ? "checked" : ""} ${free.length ? "" : "disabled"}><b>${title}</b><span class="dim small">${rows.length}</span></label>
    ${rows.map((r) => ecRowHTML(kind, r.name, r.x)).join("") || `<div class="small dim ec-none">${__("none")}</div>`}</div>`;
}

function ecDialogHTML() {
  const p = EC.plan;
  const foot = (go) => `<div class="row"><button class="btn" data-ec-close>${__("Cancel")}</button><span class="spacer" style="flex:1"></span>${go}</div>`;
  if (!p) return `<div class="modal ec-modal" role="dialog" aria-modal="true"><h2>${__("Copy from Docker Desktop")}</h2>
    ${EC.error ? `<div class="note error selectable">${esc(EC.error)}</div>` : loadingNote(__("Looking at both engines. With much data this takes a while."))}${foot("")}</div>`;
  const s = ecSum(), little = p.free && p.free < s.size + 2 * 2 ** 30;
  return `<div class="modal ec-modal" role="dialog" aria-modal="true"><h2>${__("Copy from Docker Desktop")}</h2>
    <div class="ec-lists">${ecListHTML("volume", __("Volumes"), p.volumes.map((x) => ({ name: x.name, x })))}
      ${ecListHTML("image", __("Images"), p.images.map((x) => ({ name: x.names[0], x })))}</div>
    <div class="small ec-notes">
      ${s.stops.length ? `<p data-ec-stops>${__("Stopped in Docker Desktop while volumes are copied, and started again afterwards: <b>{0}</b>", esc(s.stops.join(", ")))}</p>` : ""}
      ${p.unnamed.length ? `<p class="dim">${__("Not copied: volumes without a name, which only their container finds. They are of {0}.", esc(p.unnamed.join(", ")))}</p>` : ""}
      ${p.handmade.length ? `<p class="dim">${__("Containers started by hand have to be made again on the engine: {0}", esc(p.handmade.join(", ")))}</p>` : ""}
      <p class="${little ? "ec-warn" : "dim"}" data-ec-room>${p.free ? __("About {0} is chosen, {1} is free on the disk.", bytes(s.size), bytes(p.free)) : __("About {0} is chosen.", bytes(s.size))}</p></div>
    ${foot(`<button class="btn primary" data-ec-go ${s.n && !little ? "" : "disabled"}>${__("Copy")}</button>`)}</div>`;
}

function ecPaintDialog() {
  let back = document.getElementById("ec-back");
  if (!EC.open) { if (back) back.remove(); return; }
  if (!back) {
    back = document.createElement("div");
    back.id = "ec-back";
    back.className = "modal-back";
    document.body.appendChild(back);
  }
  const top = back.querySelector(".ec-lists")?.scrollTop || 0, was = document.activeElement?.dataset || {};
  back.innerHTML = ecDialogHTML();
  const lists = back.querySelector(".ec-lists");
  if (lists) lists.scrollTop = top;
  const again = [...back.querySelectorAll("input")].find((i) => (was.ecPick && i.dataset.ecPick === was.ecPick && i.value === EC.last) || (was.ecAll && i.dataset.ecAll === was.ecAll));
  (again || back.querySelector("[data-ec-close]")).focus();
}

async function ecOpen() {
  Object.assign(EC, { open: true, plan: null, error: "" });
  ecPaintDialog();
  const mine = EC.turn = {}; // a dialog closed and opened again asks anew
  try {
    const plan = await api().EngineCopyPlan();
    if (EC.turn !== mine) return;
    ecChoose(plan);
    EC.plan = plan;
  } catch (e) { if (EC.turn === mine) EC.error = String(e); }
  if (EC.open) ecPaintDialog();
}

function ecClose() { EC.open = false; EC.turn = null; ecPaintDialog(); }

async function ecGo() {
  const s = ecSum(), wish = { images: [...EC.images], volumes: [...EC.volumes] };
  if (!s.n) return;
  if (s.replaces.length && !(await askConfirm(__("Replace volumes on Rıhtım's engine?"), __("What the engine has in them is deleted, and Docker Desktop's data takes its place: {0}", s.replaces.join(", ")), { ok: __("Replace"), danger: true }))) return;
  ecClose();
  try { await api().CopyToOwnEngine(wish); } catch (e) { toast(__("Could not start"), String(e), "error"); }
}

async function ecUse(on) {
  try {
    await api().UseOwnEngine(on);
    await ctxLoad();
  } catch (e) { toast(__("Not changed"), String(e), "error"); }
  document.activeElement?.blur?.();
  await oeLoad();
  if (typeof dsLoad === "function" && dk.tab === "settings") dsLoad();
}

async function ecSetUp() {
  if (oeBusy()) return;
  OE.asked = true;
  OE.setup = null;
  document.activeElement?.blur?.();
  oePaint();
  try { await api().SetUpOwnEngineBeside(); } catch (e) { toast(__("Could not start"), String(e), "error"); }
  OE.asked = false;
  return oeLoad();
}

document.addEventListener("click", (ev) => {
  if (ev.target.id === "ec-back") return ecClose();
  const el = ev.target.closest("[data-ec-setup],[data-ec-open],[data-ec-use],[data-ec-close],[data-ec-go]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.ecSetup !== undefined) return ecSetUp();
  if (d.ecOpen !== undefined) return ecOpen();
  if (d.ecUse !== undefined) return ecUse(!!d.ecUse);
  if (d.ecClose !== undefined) return ecClose();
  return ecGo();
});
document.addEventListener("change", (ev) => {
  const { ecPick: kind, ecAll: all } = ev.target.dataset || {};
  if (!kind && !all) return;
  const set = (kind || all) === "image" ? EC.images : EC.volumes;
  if (kind) { EC.last = ev.target.value; ev.target.checked ? set.add(ev.target.value) : set.delete(ev.target.value); }
  else for (const x of all === "image" ? EC.plan.images : EC.plan.volumes) if (!x.skip && x.target !== "same") ev.target.checked ? set.add(all === "image" ? x.names[0] : x.name) : set.delete(all === "image" ? x.names[0] : x.name);
  ecPaintDialog();
});
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || !EC.open || document.querySelector(".cf-back")) return;
  ev.stopPropagation();
  ecClose();
}, true);

if (window.runtime) window.runtime.EventsOn("engine:copy", (p) => { EC.progress = p; oePaint(); });
