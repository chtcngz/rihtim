// What the mascot does: one state at a time, changed only by transition(), by priority: carried > startled > in the
// air (pounce, leap, fall) > waving and glad or startled by a crash > washing, yawning, stretching, curling up,
// peeking, reaching > turning and walking > sitting and watching > sleeping. Every state has a longest time
// (its watchdog): none can stay for ever. No timer of its own: tick(now) moves it on, nextDeadline() says when it
// next has to. Pure: the world (safe room, surfaces, focus), time and chance come in.
"use strict";

(() => {
const P = self.PetPhysics, M = self.PetMotion, S = self.PetSpec;
const { clamp } = P, { abs, max, min, hypot, sign } = Math;

const PRIO = { drag: 7, startled: 6, pounce: 5, leap: 5, fall: 5, wave: 4, celebrate: 4, alarm: 4, groom: 3, yawn: 3, stretch: 3, curl: 3, peek: 3, reach: 3, pet: 3, turn: 2, walk: 2, sit: 1, watch: 1, sleep: 0, away: -1 };
const WATCHDOG = { drag: 120, startled: 1.2, pounce: 3, leap: 3, fall: 3, wave: 4, celebrate: 4, alarm: 4, groom: 12, yawn: 12, stretch: 12, curl: 12, peek: 12, reach: 12, pet: 12, turn: 30, walk: 30, sit: Infinity, watch: Infinity, sleep: Infinity, away: Infinity };
const AIR = new Set(["air", "launch"]);
const REACH = 9; // how far over it, of its size, a click still calls it up

// allowed: may it go from state a to next, asked from outside (internal moves on, as a state ends, always may)
function allowed(a, next) {
  const n = next.name, pa = PRIO[a.name], pn = PRIO[n];
  if (pn === undefined || a.name === "drag" || a.name === "away") return false;
  if (a.name === "fall" || AIR.has(a.phase) || a.data?.off) return n === "drag"; // in the air, or over the window's side
  if (n === "drag" || n === "fall") return true;
  if ((n === "pounce" || n === "leap") && pa > 2) return false; // only from walking, sitting, watching
  if (a.name === "sleep") return n === "startled" || n === "alarm" || n === "wave" || n === "walk" || n === "sit";
  if (n === "sleep") return false; // only by curling up first
  if (pn > pa) return true;
  if (pn === pa) return pn === 4 || pn === 2 || pn === 1;
  return pa <= 2 && pn >= 1;
}

class PetMind {
  constructor({ spec, prefs, rand = Math.random, now = 0 }) {
    this.rand = rand; this.now = now; this.trips = 0; this.epoch = 0; this.queue = null; this.resting = false; this.active = true; this.inactiveAt = null;
    this.mouse = { x: -1e4, y: -1e4, t: -1e9, speed: 0 }; this.following = null; this.noFollowUntil = 0; this.tired = 0; this.leaving = false;
    this.p = { x: 0, y: 0, dir: 1, surfaceId: null, frameId: "idle_sit_0", flip: false, tilt: 0, bob: 0, head: 0, drawX: 0, lift: 0, phase: 0 };
    this.state = { name: "away", phase: "", since: now, until: Infinity, epoch: 0, data: {} };
    this.world = { safe: { top: 0, left: 0, right: 1200, bottom: 800 }, surfaces: [{ id: "floor", x0: 0, x1: 1200, y: 800, kind: "floor" }], mode: "app" };
    this.tail = new M.Tail(rand); this.startle = P.startle();
    this.setup(spec, prefs);
  }
  setup(spec, prefs) {
    this.spec = spec; this.prefs = prefs; this.size = prefs.size_px;
    const u = spec.union; this.ext = { hw: spec.hitbox.w / 2, h: 1 - u[1] };
    this.b = P.bounds(this.world.safe, this.size, this.ext);
    const now = this.now, m = prefs.movement, bh = prefs.behaviors;
    this.nextIdleAt ??= now + this.between(m.min_idle_sec, m.max_idle_sec);
    this.nextJumpAt = min(this.nextJumpAt ?? Infinity, now + m.jump_interval_max_sec);
    this.nextStretchAt ??= now + this.between(bh.stretch_interval_min_sec, bh.stretch_interval_max_sec);
    this.nextLickAt ??= now + M.between(this.rand, [12, 30]);
    if (this.state.name !== "away") this.setWorld(this.world);
  }
  between(a, b) { return a + this.rand() * max(0, b - a); }
  get prio() { return PRIO[this.state.name]; }
  get here() { return this.state.name !== "away"; }
  get asleep() { return this.state.name === "sleep"; }
  get air() { return this.state.name === "fall" || AIR.has(this.state.phase); }
  get held() { return this.state.name === "drag"; }
  frame(id = this.p.frameId) { return S.frame(this.spec, id); }
  footHalf(id) { return S.footHalf(this.frame(id), this.size); }
  surface(id = this.p.surfaceId) { return this.world.surfaces.find((s) => s.id === id) || null; }
  floor() { return this.world.surfaces.find((s) => s.kind === "floor") || { id: "floor", x0: this.world.safe.left, x1: this.world.safe.right, y: this.world.safe.bottom, kind: "floor" }; }
  hold(x, s = this.surface()) { return s ? P.clampX(x, s, this.b, this.footHalf()) ?? clamp(x, this.b.minX, this.b.maxX) : x; }

  // ---- the one way a state changes ----
  transition(next, internal = false) {
    const a = this.state;
    if (!internal && !allowed(a, next)) return false;
    if (a.name === "drag" && next.name !== "drag") this.onHeld?.(false);
    const name = next.name, data = { ...next };
    this.from = a.name;
    delete data.name;
    this.state = { name, phase: data.phase || "", since: this.now, until: this.now + (data.watchdog ?? WATCHDOG[name]), epoch: ++this.epoch, data };
    this.enter(this.state);
    this.emit?.("state", this.state);
    return true;
  }
  enter(s) {
    const d = s.data, now = this.now, p = this.p;
    p.tilt = 0; p.lift = 0; p.flip = false;
    if (s.name !== "walk") p.drawX = p.x;
    switch (s.name) {
      case "sit": d.blinkAt = now + M.between(this.rand, M.R.blink); this.show("idle_sit_0"); break;
      case "watch": this.show("curious_watch_0"); break;
      case "walk": {
        d.cycle = d.hurry ? M.R.hurry : M.between(this.rand, M.R.cycle); d.s = 0; d.x0 = p.x; this.tail.cycle = d.cycle;
        const from = this.from; s.phase = d.rise === false || !/^(sit|watch|sleep|pet)$/.test(from) ? "go" : "rise"; d.t = 0;
        break;
      }
      case "turn": d.t = 0; break;
      case "leap": d.t = 0; s.phase = "prep"; break;
      case "pounce": Object.assign(d, M.pounce(this.rand)); d.t = 0; s.phase = "focus"; this.show("crouch_0"); break;
      case "fall": d.vx ??= 0; d.vy ??= 0; d.g = this.prefs.interaction.gravity_px_per_sec2 || 1450; s.phase = "air"; p.surfaceId = null; this.show("leap_down_0"); break;
      case "drag": d.samples = [{ x: d.px, y: d.py, t: now * 1000 }]; d.v = 0; this.onHeld?.(true); this.show("dragged_0"); this.toHand(d.px, d.py, 0); break;
      case "startled": { d.t = 0; this.show("alert_error_0"); const back = -p.dir * (6 + this.rand() * 4), s0 = this.surface(); const x1 = this.hold(p.x + back, s0); d.arc = P.solveArc({ x0: p.x, y0: p.y, x1, y1: p.y, arc: this.size * 0.12, b: this.b, T: 0.2 }); s.phase = d.arc ? "hop" : "look"; break; }
      case "groom": d.line = M.groom(this.rand).frames; d.t = 0; break;
      case "yawn": d.line = M.anim(this.spec, "yawn"); d.t = 0; break;
      case "stretch": d.line = M.anim(this.spec, "stretch"); d.t = 0; break;
      case "reach": d.line = [...M.anim(this.spec, "reach"), ...M.anim(this.spec, "reach")]; d.t = 0; break;
      case "curl": { const T = M.between(this.rand, M.R.curl); d.line = [{ id: "curl_0", d: T * 0.45 }, { id: "curl_1", d: T * 0.55 }]; d.t = 0; break; }
      case "peek": d.t = 0; d.T = M.between(this.rand, M.R.peek); break;
      case "pet": d.line = [{ id: "curious_watch_0", d: 1.2 }, { id: "blink_0", d: 0.15 }, { id: "curious_watch_0", d: 0.2 }]; d.t = 0; break;
      case "wave": d.line = M.anim(this.spec, "dismiss_wave", 0.75); d.t = 0; break;
      case "celebrate": d.line = M.anim(this.spec, "celebrate", 2); d.t = 0; break;
      case "alarm": d.line = M.anim(this.spec, "alert_error", 3.2); d.t = 0; break;
      case "sleep": d.breathAt = now + M.between(this.rand, [2, 4]); d.wakeAt = this.resting ? Infinity : now + this.between(this.prefs.behaviors.sleep_duration_min_sec, this.prefs.behaviors.sleep_duration_max_sec); this.show("sleep_0"); this.tired = 0; break;
      case "away": this.show("idle_sit_0"); break;
    }
  }
  show(id) { this.p.frameId = S.resolve(this.spec.frames, id) || "idle_sit_0"; }

  // ---- asked from outside ----
  // request: what Rıhtım or the mouse asks; false when the state now does not let it. Good and bad news wait (3 s)
  // for a state that lets them, the newer in place of the older.
  request(kind, a = {}) {
    if (!this.here || this.leaving) return false;
    const want = { cheer: { name: "celebrate" }, alarm: { name: "alarm" }, pet: { name: "pet" } }[kind] || { name: kind, ...a };
    if (this.transition(want)) { if (kind === "alarm") this.tired = 0; return true; }
    if ((kind === "cheer" || kind === "alarm") && !(kind === "cheer" && this.asleep) && (this.air || this.held || this.prio >= 3)) { this.queue = { want, until: this.now + 3 }; return true; }
    return false;
  }
  deliver() {
    if (!this.queue) return;
    if (this.now > this.queue.until) { this.queue = null; return; }
    if (this.transition(this.queue.want)) this.queue = null;
  }
  setActive(on) { if (on) { this.active = true; this.inactiveAt = null; this.back(); } else if (this.active) { this.active = false; this.inactiveAt = this.now; } }
  back() { if (!this.resting) return; this.resting = false; if (this.asleep) this.transition({ name: "sit" }, true); }

  // come: in from a side of the window, on the floor or on a surface that reaches that side
  come(side) {
    if (this.here) return false;
    const w = this.world, b = this.b; if (!P.roomy(w.safe, this.size)) return false;
    const left = side ? side < 0 : this.rand() < 0.5, fh = this.footHalf("walk_0");
    const touches = w.surfaces.filter((s) => P.usable(s, b, fh) && (left ? s.x0 <= w.safe.left + 8 : s.x1 >= w.safe.right - 8));
    const s = touches.length ? touches[Math.floor(this.rand() * touches.length)] : this.floor();
    const p = this.p; p.surfaceId = s.id; p.y = s.y; p.x = left ? w.safe.left - this.size * 0.6 : w.safe.right + this.size * 0.6; p.dir = left ? 1 : -1; p.drawX = p.x;
    const to = left ? w.safe.left + this.size * (1.2 + this.rand() * 1.8) : w.safe.right - this.size * (1.2 + this.rand() * 1.8);
    this.leaving = false; this.resting = false; this.tired = 0;
    this.state = { name: "sit", since: this.now, until: Infinity, epoch: ++this.epoch, data: {}, phase: "" };
    this.transition({ name: "walk", to: P.clampX(to, s, b, fh) ?? to, off: true, intent: "enter", rise: false }, true);
    this.nextIdleAt = this.now + this.between(2, 4);
    return true;
  }
  // leave: a wave of its paw, then out by the nearest side
  leave(wave = true) {
    if (!this.here || this.leaving) return false;
    if (this.held) this.drop(this.now);
    this.leaving = true;
    if (this.air) return true; // on with it once it has landed
    if (wave && !this.state.data.off && this.transition({ name: "wave" }, true)) return true; // coming in over the side: straight back out
    this.out(); return true;
  }
  out() {
    const w = this.world, p = this.p, d = p.x < (w.safe.left + w.safe.right) / 2 ? -1 : 1, s = this.surface() || this.floor();
    const reaches = d < 0 ? s.x0 <= w.safe.left + 8 : s.x1 >= w.safe.right - 8;
    if (reaches) return this.transition({ name: "walk", to: d < 0 ? w.safe.left - this.size : w.safe.right + this.size, off: true, intent: "leave", hurry: true }, true);
    // to the end of its surface, and down from there on to the floor
    const end = this.hold(d * 1e6), f = this.floor(), x1 = P.clampX(end + d * this.size * 1.2, f, this.b, this.footHalf()) ?? end;
    this.transition({ name: "walk", to: end, intent: "leave", hurry: true, then: { name: "leap", to: f.id, x1, y1: f.y } }, true);
  }
  gone() { this.state = { name: "away", phase: "", since: this.now, until: Infinity, epoch: ++this.epoch, data: {} }; this.leaving = false; this.following = null; this.queue = null; this.onGone?.(); }

  // ---- the hand ----
  grab(x, y) { if (!this.here) return false; this.resting = false; return this.transition({ name: "drag", px: x, py: y }, true); }
  dragTo(x, y, tMs = this.now * 1000) { const d = this.state.data; if (!this.held) return; d.px = x; d.py = y; d.samples.push({ x, y, t: tMs }); if (d.samples.length > 12) d.samples.shift(); }
  toHand(x, y, dt) {
    const d = this.state.data, p = this.p, k = this.spec.hitbox.scruff[1];
    if (dt > 0) { const v = (x - (d.lastX ?? x)) / dt; d.v += (v - d.v) * min(1, dt * 7); }
    d.lastX = x; p.tilt = clamp(d.v / 60, -6, 6);
    const at = P.clampDrag(x, y + this.size * (1 - k), this.b); p.x = at.x; p.y = at.y; p.drawX = p.x;
  }
  // drop: let go, inside the window or out of it: it falls from where it is, with the hand's speed to the side
  drop(tMs = this.now * 1000) {
    if (!this.held) return false;
    const v = P.release(this.state.data.samples, tMs);
    return this.transition({ name: "fall", vx: v.vx, vy: max(0, v.vy) }, true);
  }

  // ---- the mouse ----
  moved(x, y, t = this.now) {
    const m = this.mouse, dt = max(0.008, t - m.t);
    m.speed = dt > 0.2 ? 0 : m.speed * 0.7 + hypot(x - m.x, y - m.y) / (dt * 1000) * 0.3; m.x = x; m.y = y; m.t = t;
    if (this.here && this.startle.sample(x, y, t * 1000, { x: this.p.x, y: this.p.y, size: this.size, prio: this.prio, asleep: this.asleep, air: this.air })) this.transition({ name: "startled" });
  }
  far() { const m = this.mouse; return hypot(m.x - this.p.x, m.y - this.p.y + this.size / 2); }
  // called: a click around it. Over it: it leaps on what is there, or up at the click. Beside it: it comes.
  called(x, y) {
    const s = this.size, mv = this.prefs.movement, p = this.p, up = p.y - y;
    if (!this.here || !mv.follow_mouse_enabled || this.resting || this.held || this.leaving) return false;
    if (this.air) { this.queue = { want: { name: "walk", to: this.hold(x), intent: "called" }, until: this.now + 3 }; return true; }
    if (this.prio >= 3 && !this.asleep) return false;
    const m = this.mouse; m.x = x; m.y = y; m.t = this.now; m.speed = 0;
    if (up < s * 0.5 || !mv.jump_enabled) { if (abs(x - p.x) < s * 0.6 || abs(x - p.x) > s * 4.5) return false; this.noFollowUntil = 0; this.following = { tries: 0, f: {} }; return this.transition({ name: "walk", to: this.hold(x - sign(x - p.x) * s * 0.85), intent: "follow" }); }
    if (up > s * REACH || abs(x - p.x) > s * 4.5) return false;
    const l = this.ledgeAt(x, y);
    if (l) return this.hopTo(l.s, l.x);
    if (up > s * 4.5) return false;
    this.following = { tries: 0, f: {} };
    return this.pounceAt(x, y);
  }
  // ledgeAt: a surface the mouse is at, over or under its own, it can reach; and where it would land there
  ledgeAt(mx, my, side = -1) {
    const s = this.size, p = this.p, fh = this.footHalf("crouch_0"), far = max(this.prefs.movement.max_jump_distance_px, s * 2);
    let best = null;
    for (const q of this.world.surfaces) {
      if (q.id === p.surfaceId || (q.y - p.y) * side < s * 0.5 || !P.usable(q, this.b, fh)) continue;
      const off = my > q.y ? my - q.y : max(0, q.y - s * 0.6 - my);
      if (off > s * 0.9 || mx < q.x0 - s * 0.5 || mx > q.x1 + s * 0.5) continue;
      const x = P.clampX(mx, q, this.b, fh); if (x === null || hypot(x - p.x, q.y - p.y) > far + s * 2) continue;
      if (!best || off < best.off) best = { s: q, x, off };
    }
    return best;
  }
  // hopTo: walk to where it takes off from, then leap on to that surface
  hopTo(q, x1) {
    const s = this.size, p = this.p, here = this.surface(); if (!here || !this.prefs.movement.jump_enabled) return false;
    const steep = abs(q.y - p.y) > s * 1.5, want = steep ? x1 : x1 - sign(x1 - p.x || p.dir) * s * 0.8;
    const xa = this.hold(clamp(want, x1 - s * 2.5, x1 + s * 2.5), here);
    const leap = { name: "leap", to: q.id, x1, y1: q.y };
    if (abs(xa - p.x) < 2) return this.transition(leap);
    return this.transition({ name: "walk", to: xa, intent: "hop", hurry: true, then: leap });
  }
  // pounceAt: crouch, wiggle, and up at (mx, my): the top of the arc is its paws at the mouse, under the title bar
  pounceAt(mx, my) {
    if (!this.prefs.movement.jump_enabled) return false;
    const p = this.p, s = this.size, b = this.b, maxUp = max(this.prefs.movement.max_jump_distance_px, s * 2);
    const top = my + s * 0.8; // its feet when its paws are at the mouse
    if (top < b.minY && p.y - my > 1.5 * maxUp) return this.transition({ name: "reach", mx, my });
    const dir = mx === p.x ? p.dir : sign(mx - p.x);
    let mid = clamp(mx - dir * s * 0.36, p.x - s * 1.6, p.x + s * 1.6);
    if (P.wallDist(p.x, dir, b) < s * 0.5) mid = p.x; // no leap at the wall: straight up
    const x1 = this.hold(2 * mid - p.x);
    return this.transition({ name: "pounce", x1, arc: max(s * 0.3, p.y - max(top, b.minY + 2)), face: dir });
  }

  // ---- the world ----
  // setWorld: the safe room and the surfaces, measured anew (pet-world). Where it is is worked out again at once.
  setWorld(w) {
    this.world = w; this.b = P.bounds(w.safe, this.size, this.ext);
    if (!this.here) return;
    if (!P.roomy(w.safe, this.size)) { this.gone(); return; }
    const p = this.p, st = this.state, fh = this.footHalf();
    if (st.data.off) return; // coming in or going out over the side
    const r = P.reclamp({ ...p, held: this.held, air: this.air }, this.b, w.surfaces, fh);
    p.x = r.x; p.y = r.y; p.drawX = st.name === "walk" ? p.drawX : p.x;
    if (r.action === "fall") return this.transition({ name: "fall" }, true);
    if (r.action === "air" && st.data.arc) { st.data.arc = P.rearc(st.data.arc, st.data.t, this.b, this.surfaceTarget(st)); st.data.t = 0; }
    if (r.action === "ground" && st.name === "walk" && typeof st.data.to === "number") st.data.to = this.hold(st.data.to);
  }
  surfaceTarget(st) { const q = this.surface(st.data.to); return q ? { x: this.hold(st.data.arc.x1, q), y: q.y } : { x: st.data.arc.x1, y: this.surface()?.y ?? st.data.arc.y1 }; }

  // ---- time ----
  // tick: up to now, in steps of 100 ms at most (after a long wait, at most its last 10 s)
  tick(now) {
    if (now - this.now > 10) this.now = now - 10;
    let n = 0;
    do this.step(Math.min(now, this.now + 0.1)); while (this.now < now - 1e-9 && ++n < 200);
  }
  step(now) {
    const dt = clamp(now - this.now, 0, 0.1); this.now = now;
    if (!this.here) return;
    const st = this.state;
    if (now > st.until) { this.trips++; this.transition(this.air ? { name: "fall" } : { name: "sit" }, true); }
    if (this.air || this.state.name === "walk") this.tired += dt;
    this.deliver();
    if (!this.active && this.inactiveAt !== null && now - this.inactiveAt >= 2.5 && this.prio <= 2 && this.prio >= 1 && !this.resting && !this.state.data.off) { this.resting = true; this.transition({ name: "curl" }, true); }
    this.think(now);
    const s = this.state;
    this[s.name]?.(s.data, dt, now);
    this.tailMode();
  }
  // think: the mouse, the jobs, its own life, while it sits or walks
  think(now) {
    const st = this.state, mv = this.prefs.movement, p = this.p;
    if (this.prio > 2 || this.prio < 1 || this.resting || this.leaving || st.data.off) return;
    if (this.following) return this.follow(now);
    const m = this.mouse, s = this.size;
    if (mv.follow_mouse_enabled && now >= this.noFollowUntil && now - m.t < 0.25 && m.speed <= 1 && this.far() < max(160, s * 3.5) && st.data.intent !== "hop") { this.following = { tries: 0, f: {} }; return this.follow(now); }
    const work = this.work?.();
    if (work) { if (st.name === "sit") { const d = sign(work.x - p.x); if (d && d !== p.dir) this.transition({ name: "turn", then: { name: "watch", work: true } }); else this.transition({ name: "watch", work: true }); } return; }
    if (st.name === "watch" && st.data.work) this.transition({ name: "sit" });
    if (st.name === "sit" && now >= this.nextIdleAt) this.choose(now);
  }
  follow(now) {
    const f = this.following, m = this.mouse, s = this.size, p = this.p, st = this.state, mv = this.prefs.movement;
    const age = now - m.t, far = this.far();
    const lost = far > max(320, s * (m.y < p.y - s ? REACH : 6.5)) || (age < 0.15 && m.speed > 1.7 && far > s * 1.5) || age > 7;
    if (lost || !mv.follow_mouse_enabled) { this.following = null; this.noFollowUntil = now + 2.5; if (st.name === "walk" && st.data.intent === "follow") this.transition({ name: "sit" }); else if (st.name === "watch") this.transition({ name: "sit" }); return; }
    if (st.name === "walk" && st.data.intent === "hop") return;
    if (mv.jump_enabled && m.y < p.y - s * 0.85) {
      const l = this.ledgeAt(m.x, m.y);
      if (l) { this.hopTo(l.s, l.x); return; }
      if (abs(m.x - p.x) > s * 1.5) { if (!(st.name === "walk" && st.data.intent === "below")) this.transition({ name: "walk", to: () => this.hold(m.x), intent: "below", until: () => abs(m.x - p.x) < s }); return; }
      if (st.name === "walk") return;
      if (now < (f.pounceAt ?? 0)) { if (st.name !== "watch") this.transition({ name: "watch" }); return; }
      if (++f.tries > (f.most ??= 4 + Math.floor(this.rand() * 4))) { this.following = null; this.noFollowUntil = now + 5 + this.rand() * 3; if (this.prefs.behaviors.stretch_enabled) this.transition({ name: "groom" }); return; }
      f.pounceAt = now + 0.5 + this.rand() * 1.1;
      this.pounceAt(m.x, m.y); return;
    }
    const d = M.follow(f.f, m.x, p.x, p.dir, s, now);
    if (d.walk) { if (!(st.name === "walk" && st.data.intent === "follow")) this.transition({ name: "walk", to: () => this.hold(m.x - sign(m.x - p.x || p.dir) * 0.85 * s), intent: "follow", rise: true }); return; }
    if (st.name === "walk" && st.data.intent === "follow") { this.transition({ name: "sit" }); return; }
    if (d.turn && st.name !== "turn") { this.transition({ name: "turn", then: { name: far < s * 2 ? "watch" : "sit" } }); return; }
    const want = far < s * 2 && m.y < p.y + s * 0.4 ? "watch" : "sit";
    if (st.name !== want && st.name !== "turn") this.transition({ name: want });
  }
  // choose: what next, once it has sat long enough
  choose(now) {
    const pr = this.prefs, mv = pr.movement, bh = pr.behaviors, r = this.rand;
    this.nextIdleAt = now + this.between(mv.min_idle_sec, mv.max_idle_sec);
    if (bh.fatigue_enabled && this.tired > bh.sleep_after_active_sec) { if (bh.yawn_before_sleep) return this.transition({ name: "yawn", then: { name: "curl" } }); return this.transition({ name: "curl" }); }
    if (bh.stretch_enabled && now >= this.nextStretchAt) { this.nextStretchAt = now + this.between(bh.stretch_interval_min_sec, bh.stretch_interval_max_sec); return this.transition({ name: "stretch" }); }
    if (bh.stretch_enabled && now >= this.nextLickAt) { this.nextLickAt = now + M.between(r, [35, 90]); return this.transition({ name: "groom" }); }
    if (bh.fatigue_enabled && r() < 0.08) return this.transition({ name: "yawn" });
    const jump = mv.jump_enabled && now >= this.nextJumpAt;
    if (jump && (!mv.wander_enabled || r() < 0.5) && this.hop()) return true;
    if (mv.wander_enabled) return this.stroll();
    return false;
  }
  hop() {
    const p = this.p, far = this.prefs.movement.max_jump_distance_px, fh = this.footHalf("crouch_0"), here = this.surface();
    if (!here) return false;
    const can = this.world.surfaces.filter((q) => q.id !== p.surfaceId && P.usable(q, this.b, fh) && abs(q.y - p.y) <= far && q.x0 - here.x1 <= far && here.x0 - q.x1 <= far && abs(q.y - p.y) > 4);
    if (!can.length) return false;
    const q = can[Math.floor(this.rand() * can.length)], x1 = P.clampX(clamp(p.x, q.x0, q.x1) + (this.rand() - 0.5) * this.size * 2, q, this.b, fh);
    if (x1 === null) return false;
    this.nextJumpAt = this.now + this.between(this.prefs.movement.jump_interval_min_sec, this.prefs.movement.jump_interval_max_sec);
    return this.hopTo(q, x1);
  }
  stroll() {
    const p = this.p, d = (this.rand() < 0.5 ? -1 : 1) * (60 + this.rand() * 180);
    let x = this.hold(p.x + d); if (abs(x - p.x) < 20) x = this.hold(p.x - d);
    if (abs(x - p.x) < 2) return false;
    return this.transition({ name: "walk", to: x, intent: "wander" });
  }

  // ---- the states, one step each ----
  sit(d, dt, now) {
    if (d.blink) { if (now >= d.blink) { d.blink = 0; this.show("idle_sit_0"); d.blinkAt = now + M.between(this.rand, M.R.blink); } }
    else if (now >= d.blinkAt && this.spec.frames.has("blink_0")) { this.show("blink_0"); d.blink = now + 0.15; }
  }
  watch(d) { const m = this.mouse, p = this.p, x = d.work ? this.work?.()?.x : m.x; this.show("curious_watch_0"); if (x !== undefined && abs(x - p.x) > this.size * 0.75 && sign(x - p.x) !== p.dir && !this.following) this.transition({ name: "turn", then: { name: "watch", work: d.work } }); }
  turn(d, dt) {
    d.t += dt; const f = M.turnAt(d.t); this.show(f.id); this.p.flip = f.flipped;
    if (f.done) { this.p.dir = -this.p.dir; this.p.flip = false; this.transition(d.then || { name: "sit" }, true); }
  }
  walk(d, dt) {
    const p = this.p, s = this.size, want = typeof d.to === "function" ? d.to() : d.to, to = d.off ? want : clamp(want, this.b.minX, this.b.maxX), left = to - p.x;
    d.t += dt;
    if (this.state.phase === "rise") { const line = M.anim(this.spec, "rise"); const f = M.at(line, d.t); this.show(f.id); if (!f.done) return; this.state.phase = "go"; d.t = 0; }
    if (this.state.phase === "stop") { const f = M.at(M.anim(this.spec, "sit"), d.t); this.show(f.id); if (f.done) this.transition(d.then || { name: "sit" }, true); return; }
    if (this.state.phase === "turn") { const f = M.turnAt(d.t); this.show(f.id); p.flip = f.flipped; p.drawX = p.x; if (!f.done) return; p.dir = -p.dir; p.flip = false; d.x0 = p.x; d.s = 0; this.state.phase = "go"; d.t = 0; }
    const done = abs(left) < 1 || (d.until && d.until());
    if (!done && sign(left) !== p.dir && abs(left) > 3) { this.state.phase = "turn"; d.t = 0; return; }
    if (done) return this.arrive(d);
    const v = M.walkSpeed(this.spec, s, d.cycle) * (d.off ? 1 : min(1, 0.25 + abs(left) / (s * 0.5)));
    const by = min(abs(left), v * dt); p.x += p.dir * by; d.s += by;
    // off its surface: at the end of one that is not the window's side it peeks over
    const w = M.walkPose(this.spec, s, d.s, p.dir, d.x0); this.show(w.id); p.drawX = w.drawX; p.phase = w.phase;
    p.bob = M.bob(w.phase, s); p.head = M.headBob(w.phase, this.spec);
    if (!d.off) { const q = this.surface(); if (q && (p.x < q.x0 - 0.5 || p.x > q.x1 + 0.5)) this.transition({ name: "fall" }, true); }
  }
  arrive(d) {
    const p = this.p; p.bob = 0; p.head = 0;
    if (d.intent === "leave" && d.off) { this.gone(); return; }
    if (d.intent === "enter") { d.off = false; this.state.data.off = false; this.setWorld(this.world); }
    p.x = d.off ? p.x : this.hold(clamp(p.drawX, min(p.x, d.x0), max(p.x, d.x0))); p.drawX = p.x;
    const q = this.surface(), fh = this.footHalf(), edge = q && q.kind !== "floor" && (abs(p.x - (P.clampX(-1e6, q, this.b, fh) ?? p.x)) < 1 || abs(p.x - (P.clampX(1e6, q, this.b, fh) ?? p.x)) < 1);
    if (d.intent === "wander" && edge && this.rand() < 0.6 && this.prefs.movement.wander_enabled) return this.transition({ name: "peek" }, true);
    if (d.then) return this.transition(d.then, true);
    if (d.intent === "follow" || d.intent === "below" || d.intent === "called") return this.transition({ name: "sit" }, true);
    this.state.phase = "stop"; d.t = 0;
  }
  leap(d, dt) {
    const p = this.p, s = this.state;
    d.t += dt;
    if (s.phase === "prep") {
      this.show("crouch_0");
      if (d.x1 !== p.x && sign(d.x1 - p.x) !== p.dir && abs(d.x1 - p.x) > 2) { p.dir = sign(d.x1 - p.x); }
      if (d.t < 0.18) return;
      const q = this.surface(d.to);
      if (!q) return this.transition({ name: "sit" }, true);
      d.arc = P.solveArc({ x0: p.x, y0: p.y, x1: this.hold(d.x1, q), y1: q.y, arc: min(this.prefs.movement.jump_arc_height_px, 12 + hypot(d.x1 - p.x, q.y - p.y) * 0.28), b: this.b, wallMargin: 0 });
      if (!d.arc) return this.transition({ name: "sit" }, true);
      s.phase = "air"; d.t = 0; p.surfaceId = null;
    }
    if (s.phase === "air") return this.fly(d, d.to);
    this.landing(d);
  }
  fly(d, to) {
    const p = this.p, a = P.arcAt(d.arc, d.t);
    p.x = a.x; p.y = a.y; p.drawX = p.x; this.show(a.vy < 0 ? "leap_up_0" : "leap_down_0");
    if (a.done) { const q = this.surface(to) || P.surfaceBelow(this.world.surfaces, p.x, p.y - 1, this.b) || this.floor(); p.surfaceId = q.id; p.y = q.y; p.x = this.hold(p.x, q); p.drawX = p.x; this.state.phase = "land"; d.t = 0; d.land = M.between(this.rand, M.R.land); d.settle = M.between(this.rand, M.R.settle); }
  }
  landing(d) {
    const s = this.state;
    if (s.phase === "land") { this.show("land_squash_0"); if (d.t >= d.land) { s.phase = "settle"; d.t = 0; } return; }
    if (s.phase === "settle") { this.show(d.t < d.settle * 0.6 ? "land_recover_0" : "stand_0"); if (d.t >= d.settle) this.landed(); }
  }
  landed() {
    if (this.leaving) return this.out();
    const q = this.queue; if (q && q.want.intent === "called") { this.queue = null; this.transition(q.want, true); return; }
    this.transition({ name: "sit" }, true);
  }
  pounce(d, dt) {
    const p = this.p, s = this.state;
    d.t += dt;
    if (d.face && d.face !== p.dir && s.phase === "focus" && d.t < 0.01) p.dir = d.face;
    if (s.phase === "focus") { this.show("crouch_0"); if (d.t >= d.focus) { s.phase = "crouch"; d.t = 0; } return; }
    if (s.phase === "crouch") { this.show(d.t < d.crouch / 2 ? "crouch_0" : "crouch_1"); if (d.t >= d.crouch) { s.phase = "wiggle"; d.t = 0; } return; }
    if (s.phase === "wiggle") {
      const n = Math.floor(d.t * d.hz * 2); this.show(n % 2 ? "crouch_2" : "crouch_1");
      if (d.t < d.wiggles / d.hz) return;
      d.arc = P.solveArc({ x0: p.x, y0: p.y, x1: d.x1, y1: p.y, arc: d.arc, b: this.b, T: d.air });
      if (!d.arc) return this.transition({ name: "sit" }, true);
      d.to = p.surfaceId; s.phase = "air"; d.t = 0;
    }
    if (s.phase === "air") return this.fly(d, d.to);
    this.landing(d);
  }
  fall(d, dt) {
    const p = this.p, s = this.state;
    if (s.phase === "air") {
      const r = P.fallStep({ x: p.x, y: p.y, vx: d.vx, vy: d.vy, g: d.g }, dt, this.world.surfaces, this.b, this.footHalf("land_squash_0"));
      p.x = r.x; p.y = r.y; p.drawX = p.x; d.vx = r.vx; d.vy = r.vy;
      if (r.landed) { p.surfaceId = r.landed.id; s.phase = "land"; d.t = 0; d.land = M.between(this.rand, M.R.land); d.settle = M.between(this.rand, M.R.settle); }
      return;
    }
    d.t += dt; this.landing(d);
  }
  drag(d, dt) { this.toHand(d.px, d.py, dt); this.show("dragged_0"); }
  startled(d, dt) {
    const p = this.p; d.t += dt; this.show("alert_error_0");
    if (this.state.phase === "hop" && d.arc) { const a = P.arcAt(d.arc, d.t); p.x = a.x; p.y = a.y; p.drawX = p.x; if (a.done) { p.y = d.arc.y1; this.state.phase = "look"; } }
    if (d.t >= 0.6 && this.state.phase === "look") this.transition({ name: "watch" }, true);
  }
  timeline(d, dt, then = { name: "sit" }) {
    d.t += dt; const f = M.at(d.line, d.t); this.show(f.id);
    if (f.done) this.transition(d.then || then, true);
    return f;
  }
  groom(d, dt) { this.timeline(d, dt); }
  yawn(d, dt) { this.timeline(d, dt); }
  stretch(d, dt) { this.timeline(d, dt); }
  reach(d, dt) { const m = this.mouse; if (d.mx !== undefined && abs(m.x - this.p.x) > this.size * 0.4 && sign(m.x - this.p.x) !== this.p.dir && d.t === 0) this.p.dir = -this.p.dir; this.timeline(d, dt); }
  curl(d, dt) { this.timeline(d, dt, { name: "sleep" }); }
  pet(d, dt) { this.timeline(d, dt); }
  alarm(d, dt) { this.timeline(d, dt); }
  wave(d, dt) { const f = M.at(d.line, d.t + dt); if (f.done && this.leaving) { this.out(); return; } this.timeline(d, dt); }
  celebrate(d, dt) { const f = this.timeline(d, dt); if (this.state.name === "celebrate") this.p.lift = /^celebrate/.test(f.id) ? Math.sin(Math.PI * clamp((d.t - (f.next - d.line[f.i].d)) / d.line[f.i].d, 0, 1)) * this.size * 0.12 : 0; }
  peek(d, dt) {
    d.t += dt; const near = this.far() < this.size * 1.5 && this.now - this.mouse.t < 2;
    this.show(near ? "peek_1" : "peek_0");
    if (d.t >= d.T) this.transition({ name: "walk", to: this.hold(this.p.x - this.p.dir * this.size * (1 + this.rand() * 2)), intent: "wander-back", rise: false }, true);
  }
  sleep(d, dt, now) {
    if (now >= d.breathAt) { this.show(this.p.frameId === "sleep_0" ? "sleep_1" : "sleep_0"); d.breathAt = now + M.between(this.rand, [2, 4]); }
    if (now >= d.wakeAt) this.transition({ name: "stretch" }, true);
  }
  away() {}

  // ---- for the loop ----
  // tailMode: how its tail moves now
  tailMode() {
    const n = this.state.name, t = this.tail, now = this.now;
    t.set(n === "walk" || n === "turn" ? "gait" : n === "startled" || n === "peek" && this.p.frameId === "peek_1" ? "alert" : n === "watch" || n === "pounce" || this.following ? "watch" : "rest", now);
  }
  // fps: how many frames a second it needs now; 0 while only a deadline is waited for
  fps(walkFps = 24) {
    const s = this.state, n = s.name;
    if (!this.here || this.resting && n === "sleep") return 0;
    if (n === "drag" || this.air || n === "startled" || n === "celebrate" || n === "fall" || n === "leap" && s.phase !== "prep") return 60;
    if (n === "walk" || n === "turn" || n === "pounce" || n === "leap") return walkFps;
    const f = this.frame();
    if ((n === "sit" || n === "watch" || n === "peek") && f.tail === "procedural" && !this.tail.stillUntil(this.now)) return 14;
    return 0;
  }
  // nextDeadline: when, at the latest, tick() has to run again
  nextDeadline() {
    const s = this.state, d = s.data, now = this.now, t = [s.until];
    if (!this.here) return Infinity;
    if (d.line) t.push(now + max(0.01, M.at(d.line, d.t).next - d.t));
    if (s.name === "sit") { t.push(d.blink || d.blinkAt, this.nextIdleAt); const u = this.tail.stillUntil(now); if (u) t.push(u); }
    if (s.name === "sleep") t.push(d.breathAt, d.wakeAt);
    if (s.name === "peek") t.push(s.since + d.T);
    if (this.queue) t.push(this.queue.until);
    if (this.following) t.push(this.mouse.t + 7.01);
    if (!this.active && this.inactiveAt !== null && !this.resting) t.push(this.inactiveAt + 2.5);
    return max(now + 0.01, min(...t.filter((v) => typeof v === "number" && !Number.isNaN(v))));
  }
}

self.PetFSM = { PetMind, allowed, PRIO, WATCHDOG };
})();
