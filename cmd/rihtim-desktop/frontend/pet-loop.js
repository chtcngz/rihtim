// The mascot's one timer, and the mascot as pet.js sees it (Pet). At most one handle waits at a time: a frame
// (requestAnimationFrame: every frame of the screen while it moves) or a timeout until the next thing it
// does; none at all while the page is hidden, and its clock stops then. With window.__rihtimPetDebug set,
// window.__rihtimPet.stats() tells what it does.
"use strict";

(() => {
// paced: walking and turning, a step every few frames of the screen; in the air (60) every frame
const paced = (fps) => fps >= 20 && fps < 50;
// LEAD: ms before a step is due that its frame is asked for, and taken: the frame then is the one nearest to it
const LEAD = 8;
class PetLoop {
  // step(now s) → { fps, at }: frames a second wanted (0: none) and when at the latest to run again (s, Infinity: never)
  constructor({ step, win = self, doc = win.document, clock = () => win.performance.now() }) {
    Object.assign(this, { step, win, doc, clock });
    this.sim = 0; this.real = null; this.pending = null; this.running = false; this.lastStep = -1e9; this.due = -1e9; this.want = { fps: 0, at: Infinity };
    this.wakeups = 0; this.frames = []; this.onVisible = null;
    this.vis = () => { if (this.doc.hidden) { this.cancel(); this.onHidden?.(); } else { this.real = this.clock(); this.onVisible?.(); this.poke(); } };
  }
  get now() { return this.sim / 1000; }
  // live: its clock as it is this moment, between two runs too (what the window keeps its times by)
  live() { return (this.sim + (this.running && !this.doc.hidden && this.real !== null ? Math.max(0, this.clock() - this.real) : 0)) / 1000; }
  start() { if (this.running) return; this.running = true; this.real = this.clock(); this.doc.addEventListener("visibilitychange", this.vis); this.poke(); }
  stop() { this.running = false; this.cancel(); this.doc.removeEventListener("visibilitychange", this.vis); }
  cancel() { const p = this.pending; if (!p) return; if (p.kind === "raf") this.win.cancelAnimationFrame(p.id); else this.win.clearTimeout(p.id); this.pending = null; }
  // poke: something happened (the mouse, a setting, the window): run soon, whatever waited
  poke() {
    if (!this.running || this.doc.hidden) return;
    if (this.pending?.kind === "raf") return;
    this.cancel(); this.pending = { kind: "raf", id: this.win.requestAnimationFrame(() => this.run(true)) };
  }
  // advance: the clock goes on only while the page is seen (PetMind moves by at most 100 ms a step)
  advance() { const r = this.clock(); this.sim += Math.max(0, r - (this.real ?? r)); this.real = r; }
  run(frame) {
    this.pending = null;
    if (!this.running || this.doc.hidden) return;
    const r = this.clock(), fps = this.want.fps;
    // 24 frames a second out of the screen's 60: a frame come before the step is due is passed by
    if (frame && paced(fps) && r < this.due - LEAD - 1 && this.sim / 1000 < this.want.at) { this.advance(); this.schedule(); return; }
    this.advance(); this.lastStep = r; this.wakeups++;
    if (this.win.__rihtimPetDebug) { this.frames.push(r); while (this.frames.length && this.frames[0] < r - 1000) this.frames.shift(); }
    this.want = this.step(this.now) || { fps: 0, at: Infinity };
    // the next step 1/fps after this one was due (so 24 a second come as 3, 2, 3, 2 … frames of 60), or after now when late
    if (paced(this.want.fps)) { const iv = 1000 / this.want.fps; this.due = this.due + iv > r ? this.due + iv : r + iv; }
    this.schedule();
  }
  schedule() {
    if (!this.running || this.doc.hidden) return;
    const { fps, at } = this.want, now = this.now;
    if (fps >= 20) {
      // paced: a timeout until a frame before the step, then that frame; no frame asked for only to be passed by
      const until = Math.min(paced(fps) ? this.due - this.clock() - LEAD : 0, Number.isFinite(at) ? (at - now) * 1000 - LEAD : Infinity);
      if (until > 1) { this.pending = { kind: "timeout", id: this.win.setTimeout(() => { this.pending = { kind: "raf", id: this.win.requestAnimationFrame(() => this.run(true)) }; }, Math.floor(until)) }; return; }
      this.pending = { kind: "raf", id: this.win.requestAnimationFrame(() => this.run(true)) }; return;
    }
    let wait = fps > 0 ? 1000 / fps : Infinity;
    if (Number.isFinite(at)) wait = Math.min(wait, Math.max(0, (at - now) * 1000));
    if (!Number.isFinite(wait)) return; // nothing to wait for: only a poke wakes it
    this.pending = { kind: "timeout", id: this.win.setTimeout(() => this.run(false), Math.ceil(wait)) };
  }
  get pendingTimers() { return this.pending ? 1 : 0; }
}

// Pet: the mascot as pet.js uses it. Its parts: the sheet (PetAtlas), the canvas (PetRender), the window
// (PetWorld), what it does (PetMind), and the timer (PetLoop).
class Pet {
  constructor({ prefs, mascot, doc = document, win = self, base = "pet/", world, rand = Math.random }) {
    this.rand = rand;
    this.doc = doc; this.win = win; this.walkFps = 60; this.clicks = null; this.throughUntil = 0; this.through = null; this.wasHere = false;
    this.atlas = new PetAtlas({ win, base, onReady: () => { this.render.drawn = ""; this.loop.poke(); } });
    this.atlas.onDpr = () => this.set(this.prefs, this.mascot);
    this.render = new PetRender({ doc, atlas: this.atlas }); this.el = this.render.el; this.box = this.render.hit;
    this.world = world || new PetWorld({ doc, win, onChange: () => this.loop.poke(), onActive: (on) => { this.mind.setActive(on); this.loop.poke(); this.onActive?.(on); }, onInput: (i) => this.onBridge?.(i) });
    this.world.onMode = () => this.bridge();
    this.loop = new PetLoop({ step: (now) => this.step(now), win, doc });
    this.world.clock = () => this.loop.live(); // the window's times (a measure due, a blur to judge) on the mascot's clock, which stops while hidden
    this.loop.onVisible = () => { this.world.dirty(0); this.bridge(); };
    this.loop.onHidden = () => this.bridge();
    this.set(prefs, mascot, true);
    this.world.start(); this.loop.start();
    this.mind.setWorld(this.world.snapshot());
    win.__rihtimPet = { stats: () => this.stats(), debug: (o) => { if (o && typeof o === "object") { if (o.walkFps) this.walkFps = o.walkFps; win.__rihtimPetDebug = true; } else win.__rihtimPetDebug = !!o; return this.stats(); } };
  }
  // set: other settings, or another mascot, on the same place
  set(prefs, mascot, first = false) {
    this.prefs = prefs; this.mascot = mascot;
    if (this.specOf !== mascot) { this.spec = PetSpec.parse(mascot.sprites); this.specOf = mascot; }
    this.size = prefs.size_px;
    if (!this.mind) {
      this.mind = new PetFSM.PetMind({ spec: this.spec, prefs, now: 0, rand: this.rand });
      this.mind.onGone = () => { this.paint(); this.bridge(); this.onGone?.(); };
      this.mind.onHeld = (on) => this.doc.body.classList.toggle("pet-held", on);
      this.mind.work = () => this.work?.();
    } else this.mind.setup(this.spec, prefs);
    const dpr = this.win.devicePixelRatio || 1;
    this.render.layout(this.spec, this.size, dpr);
    this.atlas.load(mascot, this.spec, this.size);
    if (!first) { this.mind.setWorld(this.world.snapshot()); this.loop.poke(); }
  }
  get here() { return this.mind.here; }
  get air() { return this.mind.air; }
  get held() { return this.mind.held; }
  active() { return this.world.active; }
  room() { const s = this.world.snapshot(); return PetPhysics.roomy(s.safe, this.size) && !s.covered; }
  come() { this.mind.now = this.loop.now; this.mind.setWorld(this.world.snapshot()); const ok = this.mind.come(); this.bridge(); this.loop.poke(); return ok; }
  leave() { this.mind.leave(); this.loop.poke(); }
  do(kind) { const ok = this.mind.request(kind); this.loop.poke(); return ok; }
  called(x, y) { const ok = this.mind.called(x, y); this.loop.poke(); return ok; }
  moved(x, y) { this.mind.moved(x, y, this.loop.now); if (this.mind.fps() === 0) this.loop.poke(); }
  // yieldTo: pressed in datacc beside it while it sits there: it makes room, and does not come straight back to the mouse
  yieldTo(x, y) {
    const m = this.mind, p = m.p, s = this.size;
    if (!m.here || m.prio > 1 || Math.hypot(x - p.x, y - (p.y - s / 2)) > 1.5 * s || !this.world.over(p.x - s / 2, p.y - s, p.x + s / 2, p.y)) return false;
    const to = m.hold(p.x + (x < p.x ? 2 : -2) * s);
    const ok = m.transition({ name: "walk", to, intent: "yield", hurry: true }); if (ok) { m.following = null; m.noFollowUntil = m.quietUntil = m.now + 8; } this.loop.poke(); return ok;
  }
  grab(x, y) { this.mind.grab(x, y); this.loop.poke(); }
  drag(x, y) { this.mind.dragTo(x, y, this.loop.now * 1000); }
  drop() { this.mind.drop(this.loop.now * 1000); this.loop.poke(); }
  // soon: one thing to do ms from now, on the mascot's own clock (a single click, once it is no double click)
  soon(ms, fn) { this.clicks = fn ? { at: this.loop.now + ms / 1000, fn } : null; this.loop.poke(); }
  // passWheel: the wheel over it is the page's: for a moment the mouse goes through it
  passWheel() { this.throughUntil = this.loop.now + 0.4; this.paint(); this.loop.poke(); }
  // bridge: datacc's frames tell their mouse while it is there for it
  bridge() { this.world.setBridge(this.world.snapshot().mode === "datacc" && !this.doc.hidden && (this.here || !!this.waiting)); }
  end() { this.loop.stop(); this.world.stop(); this.atlas.close(); this.render.remove(); this.doc.body.classList.remove("pet-held"); }

  step(now) {
    const m = this.mind, w = this.world;
    if (now >= (this.lookAt ?? 0)) { this.lookAt = now + 1; if (m.here && !m.air && w.gone?.(m.p.surfaceId)) w.dirty(0); }
    if (w.update(now)) m.setWorld(w.snapshot());
    else if (w.snap && w.snap.version !== this.seen) m.setWorld(w.snap);
    this.seen = w.snap?.version;
    m.tick(now);
    if (this.clicks && now >= this.clicks.at) { const f = this.clicks.fn; this.clicks = null; f(); }
    this.paint();
    if (this.wasHere !== m.here) { this.wasHere = m.here; this.bridge(); }
    const at = Math.min(m.nextDeadline(), w.dueAt(), m.here && !m.resting && m.surface()?.kind === "ledge" ? this.lookAt : Infinity, this.clicks ? this.clicks.at : Infinity, this.throughUntil > now ? this.throughUntil : Infinity);
    return { fps: m.fps(this.walkFps), at };
  }
  paint() {
    const m = this.mind, p = m.p, r = this.render, now = this.loop.now;
    r.show(m.here);
    if (!m.here) return;
    const f = m.frame(), tail = PetMotion.tailAngles(m.tail, f, now, p.phase, this.spec.tail.joints);
    p.go = m.state.name === "walk" && m.state.phase === "go";
    r.draw(p, tail, this.prefs.opacity ?? 1);
    // the mouse goes through it in the air, carried, over datacc or a button while it sits, and after a wheel
    const s = this.size, n = m.state.name, still = m.prio >= 0 && m.prio <= 2;
    const through = m.air || now < this.throughUntil || (still && this.world.over(p.x - s * 0.3, p.y - s * 0.7, p.x + s * 0.3, p.y - 2));
    if (through !== this.through) { this.through = through; this.box.classList.toggle("through", through); }
  }
  stats() {
    const m = this.mind, w = this.world, l = this.loop, s = w.snap;
    return {
      state: m.state.name, phase: m.state.phase, prio: m.prio, fps: l.frames.length, walkFps: this.walkFps, lastDrawMs: this.render.lastDrawMs, draws: this.render.draws,
      wakeups: l.wakeups, activeTimers: l.pendingTimers, pendingTimers: l.pendingTimers, watchdogTrips: m.trips, bounds: { ...m.b, safe: undefined }, safe: s?.safe,
      pos: { x: m.p.x, y: m.p.y, dir: m.p.dir }, surface: m.p.surfaceId, surfaces: s?.surfaces, mode: s?.mode, active: w.active,
      hasFocus: this.doc.hasFocus?.(), frameFocus: w.frameFocused(), measures: w.measures,
      bridgeStats: { on: w.bridgeOn, frames: w.rects.size, msgs: w.msgs, lastEv: w.lastEv }, atlas: { mascot: this.atlas.mascot, scale: this.atlas.scale, dpr: this.atlas.dpr, bytes: this.atlas.bytes },
    };
  }
}
Object.assign(self, { PetLoop, Pet });
})();
