// What the mascot knows of the window: the safe room under the title bar, the surfaces it may stand on (kept, and
// measured again only when the layout changes: never asked point by point), the world it is in (the app, or a
// datacc panel over it), whether the window is the user's now (a click into datacc's frame keeps it so), and the
// mouse over datacc's frame, which the script the proxy puts there (internal/explorer/panelpet.js) tells.
// Only measure() reads the layout.
"use strict";

(() => {
// It stands on every text, line and box of the page (internal/pet/stand.js); not in the title bar, on itself, or on
// what datacc's panel lies over. A window over the page: on that window's top
const SKIP_APP = "#titlebar, .pet, .modal-back, .busy-lock, #explorer", SKIP_DATACC = "#titlebar, .pet, .modal-back, .busy-lock, #main", DIALOGS = ".modal-back > .modal, dialog[open]";
// What it should not sit in front of, as long as it sits: it lets the mouse through to them
const PRESSABLE = "#explorer:not(.hidden) .xp-bar :is(button, .tab, a, select, input)", PRESSABLE_APP = "#main .tabs .tab";
const FRAMES = "#explorer iframe[data-xp-frame]";
const MEASURE_EVERY = 0.25; // s: four times a second at most
const LATER = 0.6; // s after a click: what it brought on the page has come by then

// joined: surfaces beside each other at one height (tabs, buttons, cards in a row) made one, so that it walks from one
// to the next; and one that lies along a longer one left out
function joined(list) {
  const out = [];
  for (const q of [...list].sort((a, b) => a.y - b.y || a.x0 - b.x0)) {
    const by = out.find((o) => { const dy = o.y - q.y, gap = Math.max(q.x0 - o.x1, o.x0 - q.x1); return dy * dy < 10 && gap < 15; });
    if (by) { by.x0 = Math.min(by.x0, q.x0); by.x1 = Math.max(by.x1, q.x1); by.soft &&= q.soft; } else out.push({ ...q });
  }
  return out;
}

class PetWorld {
  constructor({ doc = document, win = window, clock = () => performance.now() / 1000, onChange, onInput, onActive } = {}) {
    Object.assign(this, { doc, win, clock, onChange, onInput, onActive });
    this.ids = new WeakMap(); this.next = 1; this.rects = new Map(); this.frameFocus = new Map();
    this.snap = null; this.dirtyAt = 0; this.lastMeasure = -1e9; this.measures = 0; this.blurAt = null; this.laterAt = null; this.told = new Map(); this.at = new Map(); this.bridgeOn = false; this.msgs = 0; this.lastEv = "";
    this.isActive = true; this.off = [];
  }
  start() {
    const w = this.win, d = this.doc, dirty = () => this.dirty(), on = (t, n, f, o) => { t.addEventListener(n, f, o); this.off.push(() => t.removeEventListener(n, f, o)); };
    on(w, "resize", () => { this.light(); this.dirty(0); }, { passive: true });
    on(w, "scroll", () => this.dirty(0.15), { capture: true, passive: true });
    on(w, "click", () => { this.dirty(0.05); this.laterAt = this.clock() + LATER; }, { capture: true, passive: true });
    on(w, "blur", () => { this.blurAt = this.clock() + 0.3; this.onChange?.(); });
    on(w, "focus", () => { this.blurAt = null; this.judge(); });
    on(d, "visibilitychange", () => this.judge());
    if (w.ResizeObserver) { this.ro = new w.ResizeObserver(dirty); for (const e of [d.documentElement, d.getElementById("main"), d.querySelector(".sidebar"), d.getElementById("jobbar")]) if (e) this.ro.observe(e); }
    if (w.MutationObserver) {
      this.mo = new w.MutationObserver(() => { this.watchExplorer(); this.dirty(); });
      for (const e of [d.body, d.getElementById("main"), d.querySelector(".workspace-col")]) if (e) this.mo.observe(e, { childList: true });
      this.watchExplorer();
    }
    this.dirty(0);
    PetWorld.current = this;
  }
  stop() { for (const f of this.off) f(); this.off = []; this.ro?.disconnect(); this.mo?.disconnect(); this.xmo?.disconnect(); this.xmo = null; this.setBridge(false); if (PetWorld.current === this) PetWorld.current = null; }
  // watchExplorer: the panel's host comes once; its class says whether it is shown
  watchExplorer() {
    const x = this.doc.getElementById("explorer");
    if (!x || x === this.explorer || !this.win.MutationObserver) return;
    this.explorer = x; this.xmo?.disconnect();
    this.xmo = new this.win.MutationObserver(() => this.dirty(0)); this.xmo.observe(x, { attributes: true, attributeFilter: ["class"], childList: true });
    this.ro?.observe(x);
  }
  dirty(wait = 0.05) { const at = this.clock() + wait; this.dirtyAt = this.dirtyAt ? Math.min(this.dirtyAt, at) : at; this.onChange?.(); }
  // dueAt: when the world wants to be looked at again (a measure that waits, a blur to judge)
  dueAt() {
    const t = [];
    if (this.dirtyAt) t.push(Math.max(this.dirtyAt, this.lastMeasure + MEASURE_EVERY));
    if (this.blurAt !== null) t.push(this.blurAt);
    if (this.laterAt !== null) t.push(this.laterAt);
    return t.length ? Math.min(...t) : Infinity;
  }
  // update: at a tick; true when the world changed
  update(now = this.clock()) {
    if (this.blurAt !== null && now >= this.blurAt) { this.blurAt = null; this.judge(); }
    if (this.laterAt !== null && now >= this.laterAt) { this.laterAt = null; this.dirty(0); }
    if (!this.dirtyAt || now < this.dirtyAt || now - this.lastMeasure < MEASURE_EVERY) return false;
    this.measure(now); return true;
  }
  // light: the window's own size at once, without reading the page
  light() {
    if (!this.snap) return;
    const W = this.win.innerWidth, H = this.win.innerHeight, s = this.snap;
    s.safe = { ...s.safe, right: W, bottom: H };
    s.surfaces = s.surfaces.map((q) => (q.kind === "floor" ? { ...q, x1: W, y: H } : q)).filter((q) => q.y <= H && q.x0 < W);
    s.version++; this.onChange?.(true);
  }
  // measure: the only place the layout is read, at most four times a second and only after it changed
  measure(now = this.clock()) {
    const d = this.doc, W = this.win.innerWidth, H = this.win.innerHeight; this.dirtyAt = 0; this.lastMeasure = now; this.measures++;
    const top = d.getElementById("titlebar")?.getBoundingClientRect().bottom || 0;
    const x = d.getElementById("explorer"), mode = x && !x.classList.contains("hidden") ? "datacc" : "app";
    const covered = !!d.querySelector(".modal-back, .busy-lock, dialog[open]");
    const safe = { top, left: 0, right: W, bottom: H }, surfaces = [{ id: "floor", x0: 0, x1: W, y: H, kind: "floor" }];
    this.at.clear();
    const put = (e, part, x0, x1, y, at, firm) => { // soft: a text or a line, no button nor panel: it falls past the first of them
      if (y < top + 4 || y > H - 2) return;
      let id = this.ids.get(e); if (!id) { id = this.next++; this.ids.set(e, id); }
      id = "s" + id + "." + part; this.at.set(id, { e, at, y }); surfaces.push({ id, x0, x1, y, kind: "ledge", soft: !firm });
    };
    if (covered) for (const e of d.querySelectorAll(DIALOGS)) { const r = e.getBoundingClientRect(); put(e, 0, r.left, r.right, r.top, 0, true); }
    else for (const q of self.__rihtimStand?.(d.body, { left: 0, top: top + 4, right: W, bottom: H - 2 }, { bare: true, skip: (e) => e.matches(mode === "datacc" ? SKIP_DATACC : SKIP_APP) }) || []) put(q.e, q.part, q.x0, q.x1, q.y, q.at, q.firm);
    if (mode === "datacc") { const e = d.querySelector("#explorer .xp-bar"), r = e?.getBoundingClientRect(); if (r) put(e, 1, r.left, r.right, r.bottom, r.bottom - r.top, true); }
    // datacc's frames, where its mouse is told from; and what it should not sit in front of
    this.rects.clear(); const content = [];
    for (const f of d.querySelectorAll(FRAMES)) { const r = f.getBoundingClientRect(); if (r.width && r.height) { const q = { left: r.left, top: r.top, right: r.right, bottom: r.bottom }; this.rects.set(f, q); if (mode === "datacc" && !covered) { content.push(q); this.inFrame(f, q, surfaces, top, H); } } }
    for (const e of [...d.querySelectorAll(mode === "datacc" ? PRESSABLE : PRESSABLE_APP)].slice(0, 24)) { const r = e.getBoundingClientRect(); content.push({ left: r.left, top: r.top, right: r.right, bottom: r.bottom }); }
    const was = this.snap;
    this.snap = { safe, surfaces: joined(surfaces), mode, covered, content, version: (was?.version || 0) + 1 };
    if (!was || was.mode !== mode) this.onMode?.(mode);
    return this.snap;
  }
  // inFrame: what datacc told it has to stand on (panelpet.js), put where its frame is
  inFrame(f, at, surfaces, top, H) {
    const t = this.told.get(f); if (!t) return;
    for (const [id, x0, x1, y, firm] of t.list) {
      const a = Math.max(at.left, at.left + x0), b = Math.min(at.right, at.left + x1), h = at.top + y;
      if (b - a >= 24 && h >= Math.max(at.top, top + 4) && h <= Math.min(at.bottom, H - 2)) surfaces.push({ id: "x" + t.n + "." + id, x0: a, x1: b, y: h, kind: "ledge", soft: !firm });
    }
  }
  // gone: is what it stands on not where it was? One look at one element, once a second while it is on something
  gone(id) { const q = this.at.get(id); if (!q) return false; const r = this.rectOf(q.e); return !q.e.isConnected || !r.width || Math.abs(r.top + q.at - q.y) > 2; }
  rectOf(e) { return e.getBoundingClientRect(); }
  snapshot() { return this.snap || this.measure(); }
  // over: is anything it should not sit in front of under that box?
  over(x0, y0, x1, y1) { const s = this.snap; return !!s && (s.covered || s.content.some((r) => r.right > x0 && r.left < x1 && r.bottom > y0 && r.top < y1)); }

  // ---- whose the window is ----
  frameFocused() { for (const v of this.frameFocus.values()) if (v) return true; return false; }
  computeActive() {
    const d = this.doc, a = d.activeElement;
    return !d.hidden && (d.hasFocus() || this.frameFocused() || !!(a && a.matches && a.matches(FRAMES)));
  }
  // judge: the window is the user's or not; a blur waits 300 ms (top.blur, then the frame's focus)
  judge() { const on = this.computeActive(); if (on !== this.isActive) { this.isActive = on; this.onActive?.(on); } }
  get active() { return this.isActive; }

  // ---- datacc's frame ----
  frameOf(event) { for (const f of this.doc.querySelectorAll(FRAMES)) { try { if (f.contentWindow === event.source && event.origin === new URL(f.src).origin) return f; } catch { /* no address yet */ } } return null; }
  // message: true when it was the bridge's (explorer.js asks before its own)
  message(event) {
    const m = event.data, type = m && m.type;
    if (type !== "rihtim-pet" && type !== "rihtim-pet-ask") return false;
    const f = this.frameOf(event); if (!f) return true;
    if (type === "rihtim-pet-ask") { this.tell(f, this.bridgeOn); return true; }
    this.msgs++; this.lastEv = String(m.ev);
    if (m.ev === "focus" || m.ev === "blur") { this.frameFocus.set(f, m.ev === "focus"); if (m.ev === "focus") this.blurAt = null; this.judge(); return true; }
    if (m.ev === "vis") return true;
    if (m.ev === "surfaces") { this.surfacesOf(f, m.list); return true; }
    const r = this.rects.get(f); if (!r) { this.dirty(0); return true; }
    if (m.ev === "leave") { this.onInput?.({ kind: "leave" }); return true; }
    const x = Number(m.x), y = Number(m.y); if (!Number.isFinite(x) || !Number.isFinite(y)) return true;
    this.onInput?.({ kind: m.ev === "down" ? "down" : "move", x: r.left + x, y: r.top + y });
    return true;
  }
  // surfacesOf: [id, x0, x1, y, firm (0, 1)] of each, in the frame's own px; what is no number, and more than 400, is left out
  surfacesOf(f, list) {
    const ok = (Array.isArray(list) ? list : []).slice(0, 400).filter((q) => Array.isArray(q) && q.length === 5 && q.every(Number.isFinite));
    this.told.set(f, { n: this.told.get(f)?.n ?? this.next++, list: ok });
    for (const k of this.told.keys()) if (k.isConnected === false) this.told.delete(k);
    this.dirty(0);
  }
  tell(f, on) { try { f.contentWindow?.postMessage(on ? { type: "rihtim-pet-on", hz: 16 } : { type: "rihtim-pet-off" }, new URL(f.src).origin); } catch { /* not loaded */ } }
  // setBridge: datacc's frames tell its mouse only while the mascot is there for it
  setBridge(on) { if (on === this.bridgeOn) return; this.bridgeOn = on; for (const f of this.doc.querySelectorAll(FRAMES)) this.tell(f, on); }
}

// petBridgeMessage: for explorer.js's one message listener; a frame asking while there is no mascot is told "off"
function petBridgeMessage(event) {
  if (PetWorld.current) return PetWorld.current.message(event);
  const type = event?.data?.type;
  if (type !== "rihtim-pet" && type !== "rihtim-pet-ask") return false;
  if (type === "rihtim-pet-ask" && typeof document === "object") { const w = new PetWorld({ doc: document, win: self }), f = w.frameOf(event); if (f) w.tell(f, false); }
  return true;
}
PetWorld.current = null;
PetWorld.joined = joined;
Object.assign(self, { PetWorld, petBridgeMessage });
})();
