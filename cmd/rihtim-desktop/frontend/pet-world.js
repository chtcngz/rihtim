// What the mascot knows of the window: the safe room under the title bar, the surfaces it may stand on (kept, and
// measured again only when the layout changes: never asked point by point), the world it is in (the app, or a
// datacc panel over it), whether the window is the user's now (a click into datacc's frame keeps it so), and the
// mouse over datacc's frame, which the script the proxy puts there (internal/explorer/panelpet.js) tells.
// Only measure() reads the layout.
"use strict";

(() => {
// Their tops are surfaces: in the app, and in both worlds
const SURFACES_APP = "[data-pet-surface], #main .card, #main .pf-card, #main .tile, #main .ext-card, #main .tabs, #main .page-head";
const SURFACES_BOTH = ".sidebar-footer, .sidebar-footer .nav-sec.spaced, #jobbar:not(.hidden), .toast";
// What it should not sit in front of, as long as it sits: it lets the mouse through to them
const PRESSABLE = "#explorer:not(.hidden) .xp-bar :is(button, .tab, a, select, input)";
const MOST = 40, FRAMES = "#explorer iframe[data-xp-frame]";
const MEASURE_EVERY = 0.5; // s: twice a second at most

class PetWorld {
  constructor({ doc = document, win = window, clock = () => performance.now() / 1000, onChange, onInput, onActive } = {}) {
    Object.assign(this, { doc, win, clock, onChange, onInput, onActive });
    this.ids = new WeakMap(); this.next = 1; this.rects = new Map(); this.frameFocus = new Map();
    this.snap = null; this.dirtyAt = 0; this.lastMeasure = -1e9; this.measures = 0; this.blurAt = null; this.bridgeOn = false; this.msgs = 0; this.lastEv = "";
    this.isActive = true; this.off = [];
  }
  start() {
    const w = this.win, d = this.doc, dirty = () => this.dirty(), on = (t, n, f, o) => { t.addEventListener(n, f, o); this.off.push(() => t.removeEventListener(n, f, o)); };
    on(w, "resize", () => { this.light(); this.dirty(0); }, { passive: true });
    on(w, "scroll", () => this.dirty(0.15), { capture: true, passive: true });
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
    return t.length ? Math.min(...t) : Infinity;
  }
  // update: at a tick; true when the world changed
  update(now = this.clock()) {
    if (this.blurAt !== null && now >= this.blurAt) { this.blurAt = null; this.judge(); }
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
  // measure: the only place the layout is read, at most twice a second and only after it changed
  measure(now = this.clock()) {
    const d = this.doc, W = this.win.innerWidth, H = this.win.innerHeight; this.dirtyAt = 0; this.lastMeasure = now; this.measures++;
    const top = d.getElementById("titlebar")?.getBoundingClientRect().bottom || 0;
    const x = d.getElementById("explorer"), mode = x && !x.classList.contains("hidden") ? "datacc" : "app";
    const covered = !!d.querySelector(".modal-back, .busy-lock, dialog[open]");
    const safe = { top, left: 0, right: W, bottom: H }, surfaces = [{ id: "floor", x0: 0, x1: W, y: H, kind: "floor" }];
    let reads = 0;
    const view = (sel) => { const e = d.querySelector(sel); return e ? (reads++, e.getBoundingClientRect()) : null; };
    const main = mode === "app" ? view("#main") : null, side = view(".sidebar");
    const add = (e, clip, kind = "ledge", y) => {
      if (reads >= MOST) return; reads++;
      const r = e.getBoundingClientRect(); let x0 = r.left, x1 = r.right; const at = y ?? r.top;
      if (r.width < 24 || r.height < 4 || at < top + 4 || at > H - 2) return;
      if (clip) { if (at < clip.top || at > clip.bottom) return; x0 = Math.max(x0, clip.left); x1 = Math.min(x1, clip.right); }
      if (x1 - x0 < 24) return;
      let id = this.ids.get(e); if (!id) { id = "s" + this.next++; this.ids.set(e, id); }
      surfaces.push({ id: y === undefined ? id : id + "b", x0, x1, y: at, kind });
    };
    if (!covered) {
      for (const e of d.querySelectorAll(SURFACES_BOTH)) add(e, e.closest?.(".sidebar") ? side : null);
      if (mode === "app") for (const e of d.querySelectorAll(SURFACES_APP)) add(e, main);
      else { const bar = d.querySelector("#explorer .xp-bar"); if (bar) { reads++; const r = bar.getBoundingClientRect(); add(bar, null, "ledge", r.bottom); } }
    }
    // datacc's frames, where its mouse is told from; and what it should not sit in front of
    this.rects.clear(); const content = [];
    for (const f of d.querySelectorAll(FRAMES)) { if (reads >= MOST + 6) break; reads++; const r = f.getBoundingClientRect(); if (r.width && r.height) { const q = { left: r.left, top: r.top, right: r.right, bottom: r.bottom }; this.rects.set(f, q); if (mode === "datacc") content.push(q); } }
    if (mode === "datacc") for (const e of d.querySelectorAll(PRESSABLE)) { if (reads >= MOST + 16) break; reads++; const r = e.getBoundingClientRect(); content.push({ left: r.left, top: r.top, right: r.right, bottom: r.bottom }); }
    const was = this.snap;
    this.snap = { safe, surfaces, mode, covered, content, version: (was?.version || 0) + 1, reads };
    if (!was || was.mode !== mode) this.onMode?.(mode);
    return this.snap;
  }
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
    const r = this.rects.get(f); if (!r) { this.dirty(0); return true; }
    if (m.ev === "leave") { this.onInput?.({ kind: "leave" }); return true; }
    const x = Number(m.x), y = Number(m.y); if (!Number.isFinite(x) || !Number.isFinite(y)) return true;
    this.onInput?.({ kind: m.ev === "down" ? "down" : "move", x: r.left + x, y: r.top + y });
    return true;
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
Object.assign(self, { PetWorld, petBridgeMessage });
})();
