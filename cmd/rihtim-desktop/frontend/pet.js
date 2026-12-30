// The mascot that walks on Rıhtım's window (pet-brain.js), tied to it: which edges it may walk on, when it comes
// and goes, picking it up with the mouse, what it does when a service crashes or starts, its card in App Settings.
// Which mascots there are and the settings' defaults come from internal/pet as RIHTIM_PETS. Switched off it costs
// nothing: no listener, no timer, no element.
"use strict";

const petDefaults = () => structuredClone(RIHTIM_PETS.settings);
const PET = {
  prefs: (typeof RIHTIM_SAVED === "object" && RIHTIM_SAVED.pet) || { ...petDefaults(), enabled: !matchMedia("(prefers-reduced-motion: reduce)").matches },
  pet: null, off: null, timer: 0, lastUse: 0, press: null, clicked: null, told: -1e9, alert: null, dot: null,
};
const petMascot = () => RIHTIM_PETS.mascots.find((m) => m.id === PET.prefs.selected_mascot) || RIHTIM_PETS.mascots[0];
// Its heights, px
const petSizes = () => [[32, __("Small")], [48, __("Normal")], [72, __("Large")], [96, __("Largest")]];
// Rest and jumps of each temper, as the settings have them
const PET_CALM = { subtle: [5, 16, 14, 35], normal: [3, 8, 8, 20], playful: [1, 3, 3, 9] };

// The tops of these are its ground: boxes, rows and buttons that are really seen; of the tabs the whole row, as far as there are tabs.
const PET_GROUND = "[data-pet-surface], #services .svc, .sidebar-footer .nav-item.selected, .search-wrap, #health:not(.hidden) > *, #main .btn, #main .tabs, #main .body, #main select, #main .seg, #main .note, #main .pf-card, #main .card, #main .tile, #main table, #main tbody tr, #main .code-editor, #main .ext-card, #main .pf-row, #main .pm-tiles, #main .pm-watch, #main .alarm-strip, #main .al-row, #main .ql-item, #main .log-search-box, #main .ctx-btn, #main .path-pill, #main input:not([type=checkbox], [type=radio], [type=range]), #main textarea, #main .output, #main .editor, .sidebar-footer, .sidebar-footer .nav-sec.spaced, .sidebar-footer .foot-row, #jobbar:not(.hidden), .toast";

// Of these only a line over them is seen, and not over every one
const PET_LINED = ".pf-row, .al-row, .pm-tiles, .nav-sec, .foot-row, .sidebar-footer";

const petCovered = () => !!document.querySelector(".modal-back, .busy-lock, dialog[open]");
// petEdge: the top of e, null where it is not seen: scrolled away, covered or gone; undefined while a dialog is
// over the page: the mascot stays where it is then
function petEdge(e) {
  if (petCovered()) return undefined;
  const r = e.getBoundingClientRect();
  if (r.width < 24 || r.height < 6 || r.top < 40 || r.top > innerHeight) return null;
  if (e.matches(PET_LINED) && !parseFloat(getComputedStyle(e).borderTopWidth)) return null;
  const at = document.elementsFromPoint(Math.min(innerWidth - 1, Math.max(0, r.left + r.width / 2)), r.top + 3).find((x) => !x.closest(".pet, .pet-dot"));
  return at && (e === at || e.contains(at)) ? { ...petSpan(e, r), y: r.top, el: e } : null;
}
// petSpan: from where to where there is something to stand on
function petSpan(e, r) {
  const tabs = e.classList.contains("tabs") ? [...e.children].map((c) => c.getBoundingClientRect()).filter((q) => q.width > 0 && q.height > 0) : [];
  return tabs.length ? { x0: Math.max(r.left, tabs[0].left), x1: Math.min(r.right, tabs.at(-1).right) } : { x0: r.left, x1: r.right };
}
// petFree: is there nothing to read or press in this box? Looked at every 12 px, which no line of text is lower than.
function petFree(x0, y0, x1, y1) {
  if (petCovered()) return true; // a dialog is over the page: it stays where it is
  const seen = new Set(), nx = Math.ceil((x1 - x0) / 12), ny = Math.ceil((y1 - y0) / 12);
  for (let i = 0; i <= nx; i++) for (let j = 0; j <= ny; j++) {
    const x = Math.min(innerWidth - 1, Math.max(0, x0 + (x1 - x0) * i / nx)), y = y0 + (y1 - y0) * j / ny;
    const e = document.elementsFromPoint(x, y).find((q) => !q.closest(".pet, .pet-dot"));
    if (!e || seen.has(e)) continue;
    seen.add(e);
    if (e.closest("button, a, input, select, textarea, label, summary, svg, img, canvas, video, iframe, [role=button], [contenteditable=true]") || getComputedStyle(e).cursor === "pointer") return false;
    for (const t of e.childNodes) {
      if (t.nodeType !== 3 || !t.data.trim()) continue;
      if (t.data.length > 4000) return false;
      const r = document.createRange();
      r.selectNodeContents(t);
      for (const q of r.getClientRects()) if (q.right > x0 && q.left < x1 && q.bottom > y0 && q.top < y1) return false;
    }
  }
  return true;
}
function petEdges() {
  if (petCovered()) return null;
  const out = [];
  for (const e of document.querySelectorAll(PET_GROUND)) {
    const at = petEdge(e);
    if (at) out.push(at);
    if (out.length > 160) break;
  }
  return out;
}

// petNews: what changed for the services between two readings of their status: one that ended by itself or got
// unhealthy ("bad", first), or one that runs now ("good")
function petNews(before, after) {
  if (!before) return null;
  const was = new Map(before.map((s) => [s.name, s])), up = (c) => !!c && c.state === "running" && (!c.health || c.health === "healthy");
  let good = null;
  for (const s of after) {
    const o = was.get(s.name), a = o && o.container, b = s.container;
    if (!o || !b) continue;
    const ended = b.state === "restarting" || b.state === "exited" && ![0, 130, 137, 143].includes(b.exitCode || 0);
    if (!s.stopped && (ended && a && a.state === "running" || b.health === "unhealthy" && (!a || a.health !== "unhealthy"))) return { kind: "bad", service: s.name, label: s.label || s.name };
    if (up(b) && !up(a)) good ||= { kind: "good", service: s.name, label: s.label || s.name };
  }
  return good;
}

function petStatus(before, after) {
  const p = PET.prefs.reactions, news = PET.pet && p.enabled ? petNews(before, after) : null;
  if (!news) return;
  const bad = news.kind === "bad";
  if (!bad && PET.alert && PET.alert.service === news.service) petAlert(null);
  if (!(bad ? p.on_container_error : p.on_container_healthy_or_started)) return;
  const now = performance.now();
  if (now - PET.told < p.reaction_cooldown_sec * 1000 && !(bad && PET.glad)) return; // many at once are one piece of news; a crash after a start is told
  if (PET.pet.do(bad ? "alarm" : "cheer")) { PET.told = now; PET.glad = !bad; if (bad) petAlert(news); }
}

// The red dot beside its head: which service it is about, a click opens its log
function petAlert(news) {
  PET.alert = news;
  if (PET.dot) { PET.dot.remove(); PET.dot = null; }
  if (!news) return;
  const b = PET.dot = document.createElement("button");
  b.className = "pet-dot";
  b.title = __("{0} has a problem: open its log", news.label);
  b.setAttribute("aria-label", b.title);
  b.addEventListener("click", petOpenLog);
  document.body.append(b);
}
function petOpenLog() {
  const a = PET.alert;
  if (!a) return;
  petAlert(null);
  state.tab = "logs";
  const row = document.querySelector(`#services [data-select="${CSS.escape(a.service)}"]`);
  if (row) row.click();
}

// --- the mouse ---------------------------------------------------------------------------------------------
// Only its own body takes the mouse; everything around it goes to the page. Pulled over 4 px it is carried.

function petDown(ev) {
  petUsed();
  if (ev.button !== 0) return;
  ev.preventDefault(); // no text is marked under it, and what had the keyboard keeps it
  PET.press = { x: ev.clientX, y: ev.clientY, held: false };
}
function petMove(ev) {
  PET.lastUse = performance.now();
  const c = PET.pet, p = PET.press;
  if (p && !ev.buttons) return petUp(); // let go outside the window
  if (p && !p.held && PET.prefs.interaction.drag_and_drop_enabled && Math.hypot(ev.clientX - p.x, ev.clientY - p.y) > 4) { p.held = true; c.grab(ev.clientX, ev.clientY); document.body.classList.add("pet-held"); }
  if (p && p.held) return c.drag(ev.clientX, ev.clientY);
  c.moved(ev.clientX, ev.clientY);
}
function petUp() {
  petUsed();
  const c = PET.pet, p = PET.press;
  PET.press = null;
  if (!p) return;
  if (p.held) { document.body.classList.remove("pet-held"); return c.drop(); }
  const now = performance.now(), i = PET.prefs.interaction;
  if (i.double_click_to_hide && PET.clicked && now - PET.clicked < 350) { PET.clicked = null; petAlert(null); return c.leave(); }
  PET.clicked = now;
  setTimeout(() => { if (PET.clicked !== now || !PET.pet) return; PET.clicked = null; if (PET.alert && i.click_on_alert_opens_logs) petOpenLog(); else PET.pet.do("pet"); }, 360);
}
// The wheel over it is the page's: for a moment it is not there for the mouse
function petWheel() { const box = PET.pet.box; box.style.pointerEvents = "none"; setTimeout(() => { box.style.pointerEvents = ""; }, 400); }

// --- here and away -----------------------------------------------------------------------------------------

const petUsed = () => { PET.lastUse = performance.now(); };
// A click over it calls it up there; what was clicked gets its click as ever
const petCall = (ev) => { petUsed(); if (ev.button === 0 && PET.pet.here && !ev.target?.closest?.(".pet, .pet-dot")) PET.pet.called(ev.clientX, ev.clientY); };
const petLook = () => { if (PET.pet.here) { PET.pet.lookIn = 0; PET.pet.wake(); } }; // scrolled or another size: where is its ground now?
const petScroll = () => { petUsed(); petLook(); };
const petBlur = () => setTimeout(() => { if (PET.pet && !document.hasFocus()) { if (PET.press) petUp(); PET.pet.rest(); } }, 0); // datacc's frame has the focus: still this window
const petFocus = () => { petUsed(); if (PET.pet) PET.pet.back(); };

// petWait: away, it comes once nothing was done for a while; looks once a second only then
function petWait() {
  clearInterval(PET.timer);
  PET.timer = 0;
  if (PET.dot) petAlert(null);
  const i = PET.prefs.interaction;
  if (!PET.pet || PET.pet.here || !i.reappear_on_idle_enabled) return;
  PET.timer = setInterval(() => {
    if (!document.hasFocus() || document.hidden || petCovered() || performance.now() - PET.lastUse < PET.prefs.interaction.reappear_after_idle_sec * 1000 || !PET.pet.room()) return;
    petCome();
  }, 1000);
}
function petCome() {
  clearInterval(PET.timer);
  PET.timer = 0;
  PET.pet.come();
}

// petApply puts the settings on the mascot: makes it, changes it, or takes it away whole
function petApply() {
  if (!PET.prefs.enabled) {
    clearInterval(PET.timer);
    PET.timer = 0;
    if (!PET.pet) return;
    for (const [name, fn] of PET.off) window.removeEventListener(name, fn, true);
    const c = PET.pet;
    c.onGone = null;
    petAlert(null);
    document.body.classList.remove("pet-held");
    PET.pet = PET.off = PET.press = PET.clicked = null;
    return c.end();
  }
  if (PET.pet) { PET.pet.set(PET.prefs, petMascot()); return PET.pet.here ? undefined : petWait(); }
  const c = PET.pet = new Pet({ edges: petEdges, edge: petEdge, free: petFree, prefs: PET.prefs, mascot: petMascot() });
  c.onGone = () => { petUsed(); petWait(); }; // the quiet seconds count from when it is out
  c.work = () => {
    const p = PET.prefs.reactions;
    if (!p.enabled || !p.on_image_pull_or_build || !state.tasks.some((t) => t.running)) return null;
    const r = document.getElementById("jobbar").getBoundingClientRect();
    return { x: r.width ? r.left + 200 : innerWidth / 2 };
  };
  c.onPaint = (x, y) => { if (PET.dot) PET.dot.style.transform = `translate(${Math.round(x)}px,${Math.round(y + c.size * .1)}px)`; };
  c.calmPage = matchMedia("(prefers-reduced-motion: reduce)").matches;
  c.box.addEventListener("pointerdown", petDown);
  c.box.addEventListener("wheel", petWheel, { passive: true });
  PET.lastUse = performance.now();
  PET.off = [["pointerdown", petCall], ["pointermove", petMove], ["pointerup", petUp], ["keydown", petUsed], ["scroll", petScroll], ["wheel", petUsed], ["resize", petLook], ["blur", petBlur], ["focus", petFocus]];
  for (const [name, fn] of PET.off) window.addEventListener(name, fn, { capture: true, passive: true });
  if (PET.prefs.interaction.reappear_on_idle_enabled) petWait(); else c.come();
}
document.addEventListener("DOMContentLoaded", petApply);

// --- its card in App Settings › Appearance ------------------------------------------------------------------

let petKeeping = 0;
// petSet changes one setting ("movement.jump_enabled") or, with none named, takes them all
function petSet(path, value) {
  if (!path) PET.prefs = value;
  else { const at = path.split("."), key = at.pop(); at.reduce((o, k) => o[k], PET.prefs)[key] = value; }
  if (path === "calmness") { const m = PET.prefs.movement; [m.min_idle_sec, m.max_idle_sec, m.jump_interval_min_sec, m.jump_interval_max_sec] = PET_CALM[value]; }
  petApply();
  clearTimeout(petKeeping);
  petKeeping = setTimeout(() => { if (window.go && window.go.main.App.SetPet) window.go.main.App.SetPet(PET.prefs).catch(() => {}); }, 300);
}
const petGet = (path) => path.split(".").reduce((o, k) => o[k], PET.prefs);

function petCardHTML() {
  const p = PET.prefs, off = p.enabled ? "" : "disabled", tr = LANG === "tr", size = petSizes().map(([v]) => v).sort((a, b) => Math.abs(a - p.size_px) - Math.abs(b - p.size_px))[0];
  const row = (title, text, control) => `<div class="pf-row"><div class="pf-row-info"><b>${title}</b><span>${text}</span></div>${control}</div>`;
  const check = (path) => `<label class="check"><input type="checkbox" data-pet-check="${path}" ${petGet(path) ? "checked" : ""} ${path === "enabled" ? "" : off}> ${__("Enabled")}</label>`;
  const number = (path, min, max, of) => `<input type="number" data-pet-number="${path}" min="${min}" max="${max}" value="${petGet(path)}" ${off || (petGet(of) ? "" : "disabled")}>`;
  const range = (group, name, min, max, of) => `<label class="pet-num">${number(`${group}.${name}_min_sec`, min, max, of)} – ${number(`${group}.${name}_max_sec`, min, max, of)} ${__("s")}</label>`;
  const card = (m) => {
    const text = !tr && m.en && m.en.description ? m.en : m, on = m.id === petMascot().id;
    return `<button class="pet-card ${on ? "on" : ""}" data-pet-mascot="${esc(m.id)}" aria-pressed="${on}" ${off}><img src="pet/${esc(m.thumbnail)}" alt="" width="64" height="64"><span><b>${esc(m.display_name)}</b><i>${esc(text.subtitle)}</i><small>${esc(text.description)}</small></span></button>`;
  };
  return `<div class="pf-card" id="pet-card">
    <h2>${__("Mascot")}</h2>
    ${row(__("A mascot on the window"), __("It walks on buttons, rows and cards. Pull it to carry it, double-click it to send it away."), check("enabled"))}
    <div class="pet-cards">${RIHTIM_PETS.mascots.map(card).join("")}</div>
    ${row(__("Size"), __("Its height on the screen"), `<div class="seg">${petSizes().map(([v, t]) => `<button class="${v === size ? "on" : ""}" data-pet-size="${v}" ${off}>${t}</button>`).join("")}</div>`)}
    ${row(__("Temper"), __("How long it rests between walks and jumps"), `<div class="seg">${[["subtle", __("Calm")], ["normal", __("Normal")], ["playful", __("Playful")]].map(([v, t]) => `<button class="${p.calmness === v ? "on" : ""}" data-pet-calm="${v}" ${off}>${t}</button>`).join("")}</div>`)}
    ${row(__("Walks around"), __("Along what it stands on"), check("movement.wander_enabled"))}
    ${row(__("Jumps"), __("From one button or card to another, this often"), `<div class="row">${range("movement", "jump_interval", 1, 3600, "movement.jump_enabled")}${check("movement.jump_enabled")}</div>`)}
    ${row(__("Follows the mouse"), __("When the mouse comes near; it gives up when the mouse hurries away"), check("movement.follow_mouse_enabled"))}
    ${row(__("Gets tired and sleeps"), __("After walking for a while, for this long"), `<div class="row">${range("behaviors", "sleep_duration", 5, 3600, "behaviors.fatigue_enabled")}${check("behaviors.fatigue_enabled")}</div>`)}
    ${row(__("Stretches and licks its paw"), __("Now and then, while it rests"), check("behaviors.stretch_enabled"))}
    ${row(__("Minds the containers"), __("Startled when one crashes, glad when one starts, watches builds and downloads"), check("reactions.enabled"))}
    ${row(__("Double-click sends it away"), __("It waves and walks out of the window"), check("interaction.double_click_to_hide"))}
    ${row(__("Comes back by itself"), __("Once you have done nothing in the window for this long"), `<div class="row"><label class="pet-num">${number("interaction.reappear_after_idle_sec", 3, 3600, "interaction.reappear_on_idle_enabled")} ${__("s")}</label>${check("interaction.reappear_on_idle_enabled")}</div>`)}
    <div class="row"><button class="btn" data-pet-do="come" ${off}>${__("Call it now")}</button><button class="btn" data-pet-do="leave" ${off}>${__("Hide it")}</button><button class="btn" data-pet-do="reset">${__("Back to the defaults")}</button></div>
  </div>`;
}

document.addEventListener("click", (ev) => {
  const t = ev.target.closest && ev.target.closest("[data-pet-mascot], [data-pet-size], [data-pet-calm], [data-pet-do]");
  if (!t || t.disabled) return;
  const d = { ...t.dataset };
  if (d.petDo === "come") { if (PET.pet) petCome(); return; }
  if (d.petDo === "leave") { if (PET.pet) PET.pet.leave(); return; }
  if (d.petDo === "reset") petSet("", petDefaults()); else if (d.petMascot) petSet("selected_mascot", d.petMascot); else if (d.petSize) petSet("size_px", Number(d.petSize)); else petSet("calmness", d.petCalm);
  paintPrefs();
});
document.addEventListener("change", (ev) => {
  const t = ev.target, d = { ...t.dataset };
  if (d.petCheck) { petSet(d.petCheck, t.checked); return paintPrefs(); }
  if (!d.petNumber) return;
  const n = Math.min(Number(t.max), Math.max(Number(t.min), Math.round(Number(t.value)) || Number(t.min)));
  petSet(d.petNumber, n);
  const other = d.petNumber.replace(/_(min|max)_sec$/, (_, e) => e === "min" ? "_max_sec" : "_min_sec"); // the shortest is not over the longest
  if (other !== d.petNumber && (other.endsWith("_max_sec") ? petGet(other) < n : petGet(other) > n)) petSet(other, n);
  paintPrefs();
});
