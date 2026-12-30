// What the mascot does: one state at a time, changed only by transition(), by priority: carried > in the air
// (pounce, leap, fall) > waving and glad or startled by a crash > washing, yawning, stretching, curling up,
// peeking, reaching > turning and walking > sitting and watching > sleeping. Every state has a longest time
// (its watchdog): none can stay for ever. No timer of its own: tick(now) moves it on, nextDeadline() says when it
// next has to. Pure: the world (safe room, surfaces, focus), time and chance come in.
"use strict";

(() => {
const P = self.PetPhysics, M = self.PetMotion, S = self.PetSpec;
const { clamp } = P, { abs, max, min, hypot, sign } = Math;

const PRIO = { drag: 7, pounce: 5, leap: 5, fall: 5, wave: 4, celebrate: 4, alarm: 4, groom: 3, yawn: 3, stretch: 3, curl: 3, peek: 3, reach: 3, pet: 3, turn: 2, walk: 2, sit: 1, watch: 1, sleep: 0, away: -1 };
const WATCHDOG = { drag: 120, pounce: 3, leap: 3, fall: 3, wave: 4, celebrate: 4, alarm: 4, groom: 12, yawn: 12, stretch: 12, curl: 12, peek: 12, reach: 12, pet: 12, turn: 30, walk: 30, sit: Infinity, watch: Infinity, sleep: Infinity, away: Infinity };
const AIR = new Set(["air", "launch"]);
const FACES = new Set(["leap", "pounce", "reach"]);
const NEAR = 6;  // how far beside it
const TIP = 1.9;  // how far over its feet, of its size, a mouse is still one to stretch up to with a paw; over that it leaps
// Its tempers: how far it goes at a time, how often it runs, naps and leaps on when what it stands on is short; how
// long a mouse that lies still keeps it, s; how much activity makes it tired, of the settings'
const TEMPER = {
  subtle: { far: [60, 200], run: 0, nap: 0.35, roam: 0, bored: 12, tires: 0.35 },
  normal: { far: [100, 380], run: 0.2, nap: 0.06, roam: 0.3, bored: 7, tires: 1 },
  playful: { far: [260, 1000], run: 0.6, nap: 0, roam: 0.75, bored: 3, tires: 4 },
};
const REACH = 9; // how far over it, of its size, a click still calls it up

// allowed: may it go from state a to next, asked from outside (internal moves on, as a state ends, always may)
function allowed(a, next) {
  const n = next.name, pa = PRIO[a.name], pn = PRIO[n];
  if (pn === undefined || a.name === "drag" || a.name === "away") return false;
  if (a.name === "fall" || AIR.has(a.phase) || a.data?.off) return n === "drag"; // in the air, or over the window's side
  if (n === "drag" || n === "fall") return true;
  if ((n === "pounce" || n === "leap") && pa > 2) return false; // only from walking, sitting, watching
  if (a.name === "sleep") return n === "alarm" || n === "wave" || n === "walk" || n === "sit";
  if (n === "sleep") return false; // only by curling up first
  if (pn > pa) return true;
  if (pn === pa) return pn === 4 || pn === 2 || pn === 1;
  return pa <= 2 && pn >= 1;
}

class PetMind {
  constructor({ spec, prefs, rand = Math.random, now = 0 }) {
    this.rand = rand; this.now = now; this.trips = 0; this.epoch = 0; this.queue = null; this.resting = false; this.active = true; this.inactiveAt = null;
    this.mouse = { x: -1e4, y: -1e4, t: -1e9, speed: 0 }; this.following = null; this.noFollowUntil = this.quietUntil = 0; this.tired = 0; this.leaving = false;
    this.p = { x: 0, y: 0, dir: 1, surfaceId: null, frameId: "idle_sit_0", flip: false, tilt: 0, bob: 0, head: 0, drawX: 0, lift: 0, slip: 0, side: 0, look: 0, turned: 0, bent: 0, nod: 0, shut: false, phase: 0, sway: 0, fromId: null, mix: 1 };
    this.state = { name: "away", phase: "", since: now, until: Infinity, epoch: 0, data: {} };
    this.world = { safe: { top: 0, left: 0, right: 1200, bottom: 800 }, surfaces: [{ id: "floor", x0: 0, x1: 1200, y: 800, kind: "floor" }], mode: "app" };
    this.gaze = new M.Gaze(); this.tail = new M.Tail(rand);
    this.setup(spec, prefs);
  }
  setup(spec, prefs) {
    const calm = this.prefs?.calmness; this.temper = TEMPER[prefs.calmness] || TEMPER.normal;
    this.spec = spec; this.prefs = prefs; this.size = prefs.size_px;
    const u = spec.union; this.ext = { hw: spec.hitbox.w / 2, h: 1 - u[1] };
    this.b = P.bounds(this.world.safe, this.size, this.ext);
    const now = this.now, m = prefs.movement, bh = prefs.behaviors;
    this.nextIdleAt = min(this.nextIdleAt ?? Infinity, now + this.between(m.min_idle_sec, m.max_idle_sec));
    if (calm && calm !== prefs.calmness && prefs.calmness === "playful" && this.asleep && !this.resting) this.transition({ name: "sit" }, true);
    this.nextJumpAt = min(this.nextJumpAt ?? Infinity, now + m.jump_interval_max_sec);
    this.nextStretchAt ??= now + this.between(bh.stretch_interval_min_sec, bh.stretch_interval_max_sec);
    this.nextLickAt ??= now + M.between(this.rand, [12, 30]);
    if (this.state.name !== "away") this.setWorld(this.world);
  }
  between(a, b) { return a + this.rand() * max(0, b - a); }
  get prio() { return PRIO[this.state.name]; }
  get here() { return this.state.name !== "away"; }
  get asleep() { return this.state.name === "sleep"; }
  get air() { return AIR.has(this.state.phase); }
  get turning() { return this.state.name === "turn" || this.state.phase === "turn"; }
  get held() { return this.state.name === "drag"; }
  frame(id = this.p.frameId) { return S.frame(this.spec, id); }
  // footHalf: one width for all it does, so that it is not moved at an edge when its frame changes
  footHalf(id = "crouch_0") { return S.footHalf(this.frame(id), this.size); }
  surface(id = this.p.surfaceId) { return this.world.surfaces.find((s) => s.id === id) || null; }
  floor() { return this.world.surfaces.find((s) => s.kind === "floor") || { id: "floor", x0: this.world.safe.left, x1: this.world.safe.right, y: this.world.safe.bottom, kind: "floor" }; }
  // place: put there at once, but seen to get there: what is left of the way is made up for softly
  place(x, y) { const p = this.p; p.side += p.drawX - x; p.slip += y - p.y; p.x = p.drawX = x; p.y = y; }
  hold(x, s = this.surface()) { return s ? P.clampX(x, s, this.b, this.footHalf()) ?? clamp(x, this.b.minX, this.b.maxX) : x; }

  // ---- the one way a state changes ----
  transition(next, internal = false) {
    const a = this.state;
    if (!internal && !allowed(a, next)) return false;
    if (this.p.flip) { this.p.flip = false; this.p.dir = -this.p.dir; this.turnedAt = this.now; } // called away in the middle of a turn: it looks the way it did last
    // it turns round before it leaps or reaches the other way, never from one frame to the next
    const aim = (next.mx ?? next.x1 ?? this.p.x) - this.p.x, face = !FACES.has(next.name) || next.turned ? 0 : next.face || (abs(aim) > 2 ? sign(aim) : 0);
    if (face && face !== this.p.dir) next = { name: "turn", then: { ...next, turned: true } };
    if (a.name === "drag" && next.name !== "drag") this.onHeld?.(false);
    const name = next.name, data = { ...next };
    this.from = a.phase === "stop" ? "sit" : a.name; const steps = a.name === "walk" && a.phase === "go" ? a.data : null;
    delete data.name;
    this.state = { name, phase: data.phase || "", since: this.now, until: this.now + (data.watchdog ?? WATCHDOG[name]), epoch: ++this.epoch, data };
    this.enter(this.state);
    // sent somewhere else as it walks: it goes on from the step it is in, not from the first one again
    if (steps && name === "walk") Object.assign(this.state.data, { s: steps.s, v: steps.v, stood: steps.stood, behind: steps.behind });
    this.emit?.("state", this.state);
    return true;
  }
  enter(s) {
    const d = s.data, now = this.now, p = this.p;
    p.tilt = 0; p.lift = 0; p.flip = false; p.sway = 0; p.mix = 1; p.shut = false;
    // called away as it looked at the user: that picture of it fades out, its head is not ahead from one frame to the next
    if (s.name !== "walk") this.fade();
    if (s.name !== "walk") p.drawX = p.x;
    if (/^(sit|watch)$/.test(s.name) && !/^(sit|watch|reach|pet)$/.test(this.from)) this.gaze = new M.Gaze(); // up from something else, its head begins in the middle
    switch (s.name) {
      case "sit": d.blinkAt = now + M.between(this.rand, M.R.blink); this.show(this.gaze.frame(p.dir)); break;
      case "watch": this.show(this.gaze.frame(p.dir)); break;
      case "walk": {
        d.cycle = d.hurry ? M.R.hurry : M.between(this.rand, M.R.cycle); d.s = 0; this.tail.cycle = d.cycle;
        const from = this.from; s.phase = d.rise === false || !/^(sit|watch|sleep|pet)$/.test(from) ? "go" : "rise"; d.t = 0;
        break;
      }
      case "turn": d.t = 0; break;
      case "leap": d.t = 0; s.phase = "prep"; break;
      case "pounce": Object.assign(d, M.pounce(this.rand)); d.t = 0; s.phase = "focus"; this.show("crouch_0"); break;
      case "fall": d.y0 = p.y; d.dropped = this.from === "drag"; d.vx ??= 0; d.vy ??= 0; d.g = this.prefs.interaction.gravity_px_per_sec2 || 1450; s.phase = "air"; p.surfaceId = null; this.show("leap_down_0"); break;
      case "drag": d.samples = [{ x: d.px, y: d.py, t: now * 1000 }]; d.v = 0; this.onHeld?.(true); this.show("dragged_0"); this.toHand(d.px, d.py, 0); break;
      case "groom": d.line = M.groom(this.rand).frames; d.t = 0; break;
      case "yawn": d.line = M.anim(this.spec, "yawn"); d.t = 0; break;
      case "stretch": d.line = M.anim(this.spec, "stretch"); d.t = 0; break;
      case "reach": d.line = [...M.anim(this.spec, "reach"), ...M.anim(this.spec, "reach")]; d.t = 0; break;
      case "curl": { const T = M.between(this.rand, M.R.curl); d.line = [{ id: "curl_0", d: T * 0.45 }, { id: "curl_1", d: T * 0.55 }]; d.t = 0; break; }
      case "peek": d.t = 0; d.T = M.between(this.rand, M.R.peek); break;
      case "pet": d.line = [{ id: "blink_0", d: 1.1 }, { id: "idle_sit_0", d: 0.25 }, { id: "blink_0", d: 0.4 }]; d.t = 0; break;
      case "wave": d.line = M.anim(this.spec, "dismiss_wave", 0.75); d.t = 0; break;
      case "celebrate": d.line = M.anim(this.spec, "celebrate", 2); d.t = 0; break;
      case "alarm": d.line = M.anim(this.spec, "alert_error", 3.2); d.t = 0; break;
      case "sleep": d.breathAt = now + M.between(this.rand, [2, 4]); d.wakeAt = this.resting ? Infinity : now + this.between(this.prefs.behaviors.sleep_duration_min_sec, this.prefs.behaviors.sleep_duration_max_sec); this.show("sleep_0"); this.tired = 0; break;
      case "away": this.show("idle_sit_0"); break;
    }
  }
  // fade: its head is not ahead, and what it does next has one of its own
  fade() { const p = this.p; if (!p.turned && !p.bent) return; Object.assign(p, { fromLook: p.look, fromNod: p.nod, fromId: p.frameId, mix: 0, turned: 0, look: 0, bent: 0, nod: 0 }); this.stare = this.book = null; }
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
    if (!this.queue || this.turning) return;
    if (this.now > this.queue.until) { this.queue = null; return; }
    if (this.transition(this.queue.want)) this.queue = null;
  }
  setActive(on) { if (on) { this.active = true; this.inactiveAt = null; this.back(); } else if (this.active) { this.active = false; this.inactiveAt = this.now; } }
  back() { if (!this.resting) return; this.resting = false; if (this.asleep) this.transition({ name: "sit" }, true); }

  // come: in from a side of the window, on the floor or on a surface that reaches that side
  come(side) {
    if (this.here) return false;
    const w = this.world, b = this.b; if (!P.roomy(w.safe, this.size)) return false;
    const left = side ? side < 0 : this.rand() < 0.5, fh = this.footHalf();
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
  }
  far() { const m = this.mouse; return hypot(m.x - this.p.x, m.y - this.p.y + this.size / 2); }
  // called: a click around it. Over it: it leaps on what is there, or up at the click. Beside it: it comes.
  called(x, y) {
    const s = this.size, mv = this.prefs.movement, p = this.p, up = p.y - y;
    if (!this.here || !mv.follow_mouse_enabled || this.resting || this.held || this.leaving) return false;
    if (this.now < this.quietUntil) return false; // it has just made room for what is clicked there
    if (this.prio >= 3 && !this.asleep && !this.air) return false;
    // the mouse is there now, however fast it came; one decides where to go, follow(), so that click after click
    // changes where it is going and never begins it anew
    const m = this.mouse, start = (more) => { this.noFollowUntil = 0; this.calledAt = this.now; this.following = Object.assign(this.following || { tries: 0, f: {} }, more); return true; };
    m.x = x; m.y = y; m.t = this.now; m.speed = 0;
    if (this.air || this.turning) return abs(x - p.x) <= s * NEAR && start();
    if (this.following && this.state.name === "walk" && /^(follow|hop|below)$/.test(this.state.data.intent)) return start();
    if (this.now - (this.satAt ?? -1e9) < 0.7 && abs(x - p.x) <= s * NEAR && up <= s * REACH) return start(); // only just sat down: from follow(), a moment later
    const at = mv.jump_enabled && abs(x - p.x) <= s * NEAR && abs(up) <= s * REACH ? this.ground(x, y) : null;
    if (at && at.id !== p.surfaceId && this.now - (this.turnedAt ?? -1e9) < 0.6) return start(); // only just turned: from follow(), a moment later
    if (at && at.id !== p.surfaceId && this.routeTo(at, x)) return start({ goal: at.id });
    if (up < s * 0.85 || !mv.jump_enabled) {
      if (abs(x - p.x) < s * 0.6 || abs(x - p.x) > s * NEAR) return false;
      start();
      // as near as it gets: it stays sitting and looks there; getting up only to sit down again looked like its head going to and fro
      if (abs(this.beside() - p.x) < s * 0.5) return true;
      this.following.f.walking = true; return this.transition({ name: "walk", to: () => this.beside(), intent: "follow" });
    }
    if (up > s * 4.5 || abs(x - p.x) > s * NEAR) return false;
    start();
    // only just turned, or down from a leap at the last click: it goes on from there by itself
    if (this.now - (this.turnedAt ?? -1e9) < M.R.turnRest || this.now - (this.leaptAt ?? -1e9) < 3.2) return true;
    this.leaptAt = this.now; return this.pounceAt(x, y);
  }
  // beside: where it stops next to the mouse
  beside() { const m = this.mouse, p = this.p; return this.hold(m.x - sign(m.x - p.x || p.dir) * 0.85 * this.size); }
  // ground: what it would stand on to be at the mouse: the surface whose cat would have its head there, the one it is
  // on kept while that is near enough; else the first one under the mouse. It depends on the mouse and the window, not
  // on where it is, so a mouse that rests gives one place to be, never two in turn.
  ground(mx, my) {
    const s = this.size, fh = this.footHalf(); let best = null, under = null;
    for (const q of this.world.surfaces) {
      if (!P.usable(q, this.b, fh) || mx < q.x0 - s * 0.5 || mx > q.x1 + s * 0.5) continue;
      const off = abs(q.y - s * 0.45 - my), here = q.id === this.p.surfaceId;
      if (here && off <= s * 0.9) return q;
      if (off <= s * 1.2 && (!best || off < best.off)) best = { q, off };
      if (q.y > my && (!under || q.y < under.y)) under = q;
    }
    return best ? best.q : under;
  }
  // reaches: can it leap from a to b? Up and to the side by its longest jump, down from farther
  reaches(a, b) {
    const far = max(this.prefs.movement.max_jump_distance_px, this.size * 2), up = a.y - b.y;
    const gap = max(b.x0 - a.x1, a.x0 - b.x1, 0);
    // no farther than a cat leaps, and with room over it for the arch that takes
    return a.id !== b.id && up <= far && -up <= far * 1.5 && gap <= min(far, this.size * 3.5) && (gap < this.size || min(a.y, b.y) - this.b.minY >= P.archOf(gap, 0) * 0.6);
  }
  // routeTo: on its way to that surface, by the fewest leaps over others; false when there is no way
  routeTo(goal, mx) {
    const here = this.surface(), fh = this.footHalf(); if (!here || !this.prefs.movement.jump_enabled || goal.id === here.id) return false;
    const all = this.world.surfaces.filter((q) => P.usable(q, this.b, fh)), from = new Map([[here.id, null]]);
    for (let next = [here]; next.length && !from.has(goal.id);) { const on = next; next = []; for (const a of on) for (const q of all) if (!from.has(q.id) && this.reaches(a, q)) { from.set(q.id, a); next.push(q); } }
    if (!from.has(goal.id)) return false;
    let q = goal; while (from.get(q.id).id !== here.id) q = from.get(q.id);
    const x = P.clampX(q === goal ? mx : clamp(this.p.x, q.x0, q.x1), q, this.b, fh);
    return x !== null && this.hopTo(q, x);
  }
  // hopTo: walk to where it takes off from, then leap on to that surface
  hopTo(q, x1) {
    const s = this.size, p = this.p, here = this.surface(); if (!here || !this.prefs.movement.jump_enabled) return false;
    // from where it is when that is near enough: no steps back first, only to come forward again
    const near = s * (abs(q.y - p.y) > s * 1.5 ? 1.2 : 2.5), xa = this.hold(clamp(p.x, x1 - near, x1 + near), here);
    // it lands on the near part of it and walks on from there, rather than fly to the far end
    if (abs(x1 - xa) > near) x1 = P.clampX(xa + sign(x1 - xa) * near, q, this.b, this.footHalf()) ?? x1;
    const leap = { name: "leap", to: q.id, x1, y1: q.y };
    if (abs(xa - p.x) < 2) return this.transition(leap);
    return this.transition({ name: "walk", to: xa, intent: "hop", hurry: true, then: leap });
  }
  // pounceAt: crouch, wiggle, and up at (mx, my): the top of the arc is its paws at the mouse, under the title bar
  pounceAt(mx, my) {
    if (!this.prefs.movement.jump_enabled) return false;
    const p = this.p, s = this.size, b = this.b, maxUp = max(this.prefs.movement.max_jump_distance_px, s * 2);
    const top = my + s * 0.8; // its feet when its paws are at the mouse
    if (top < b.minY && p.y - my > 1.5 * maxUp) return this.transition({ name: "reach", mx: abs(mx - p.x) < s * 0.6 ? p.x : mx, my });
    const over = abs(mx - p.x) < s * 0.6, dir = over ? p.dir : sign(mx - p.x); // about over it: straight up, it does not turn round for that
    // never backwards, nor past the mouse, to turn round for it again: with the mouse almost over it, straight up
    const on = over || P.wallDist(p.x, dir, b) < s * 0.5 ? 0 : clamp((mx - p.x) * dir - s * 0.2, 0, s * 2.2), x1 = this.hold(p.x + dir * on);
    return this.transition({ name: "pounce", x1, arc: max(s * 0.3, p.y - max(top, b.minY + 2)), face: dir });
  }

  // ---- the world ----
  // setWorld: the safe room and the surfaces, measured anew (pet-world). Where it is is worked out again at once.
  setWorld(w) {
    this.world = w; this.b = P.bounds(w.safe, this.size, this.ext);
    if (!this.here) return;
    if (!P.roomy(w.safe, this.size)) { this.gone(); return; }
    const p = this.p, st = this.state, fh = this.footHalf();
    if (!this.air && !this.held && !this.surface()) {
      // drawn anew by the page at the same place (its tabs, at a change of the page): the same thing still
      const q = w.surfaces.find((o) => abs(o.y - p.y) <= 3 && p.x >= o.x0 && p.x <= o.x1 && P.usable(o, this.b, fh));
      if (q) p.surfaceId = q.id;
      else if (st.data.off) { if (p.x > w.safe.left && p.x < w.safe.right) return this.transition({ name: "fall" }, true); const f = this.floor(); p.surfaceId = f.id; p.y = f.y; }
    }
    if (st.data.off) { const q = this.surface(); if (q) this.place(p.x, q.y); return; } // coming in or going out over the side
    const r = P.reclamp({ ...p, held: this.held, air: this.air }, this.b, w.surfaces, fh);
    // what it stands on moved a little (the page scrolled): it goes there softly, not at once
    if (r.action === "ground" || r.action === "fall") this.place(r.x, r.y); else { p.x = r.x; p.y = r.y; p.drawX = p.x; }
    if (r.action === "fall") return this.transition({ name: "fall" }, true);
    if (r.action === "air" && st.data.arc && st.phase === "air") {
      // coming down on something that is far over it now, or gone: past it, not up to it again
      const at = P.arcAt(st.data.arc, st.data.t), q = this.surface(st.data.to); if (at.vy > 0 && (!q || q.y < at.y - this.size * 0.4)) return this.transition({ name: "fall", vx: clamp(st.data.arc.vx, -300, 300), vy: at.vy, g: st.data.arc.g }, true); st.data.arc = P.rearc(st.data.arc, st.data.t, this.b, this.surfaceTarget(st)); st.data.t = 0; }
    if (r.action === "ground" && st.name === "walk" && typeof st.data.to === "number") st.data.to = this.hold(st.data.to);
  }
  surfaceTarget(st) { const q = this.surface(st.data.to); return q ? { x: this.hold(st.data.arc.x1, q), y: q.y } : { x: st.data.arc.x1, y: this.surface()?.y ?? st.data.arc.y1 }; }

  // ---- time ----
  // tick: up to now, in steps of 100 ms at most (after a long wait, at most its last 10 s)
  tick(now) {
    if (now - this.now > 10) this.now = now - 10;
    let n = 0;
    do {
      // on the move it goes on from where it was seen last: after a frame that came late (the page was busy) it does
      // not make up for the time, it would be somewhere else at once
      if (this.moving && now - this.now > 0.03) this.now = now - 0.03;
      this.step(Math.min(now, this.now + 0.1));
    } while (this.now < now - 1e-9 && ++n < 200);
  }
  get moving() { return this.here && (!!this.p.slip || !!this.p.side || this.air || this.turning || this.state.name === "walk"); }
  step(now) {
    const dt = clamp(now - this.now, 0, 0.1); this.now = now;
    if (!this.here) return;
    const st = this.state;
    if (now > st.until) { this.trips++; if (this.leaving && st.data.off) { this.gone(); return; } this.transition(this.air ? { name: "fall" } : { name: "sit" }, true); }
    if (this.air || this.state.name === "walk") this.tired += dt;
    this.deliver();
    if (!this.active && this.inactiveAt !== null && now - this.inactiveAt >= 2.5 && this.prio <= 2 && this.prio >= 1 && !this.resting && !this.state.data.off) { this.resting = true; this.transition({ name: "curl" }, true); }
    this.think(now);
    const s = this.state;
    this[s.name]?.(s.data, dt, now);
    // softly to where it is: slip up and down, side to the side; never more than a walk's step a frame
    const p = this.p, soft = (v) => (this.held || abs(v) < 0.4 ? 0 : v - clamp(v * (1 - Math.exp(-dt * 12)), -600 * dt, 600 * dt));
    if (p.slip) p.slip = soft(p.slip); if (p.side) p.side = soft(p.side);
    if (p.mix < 1) p.mix = min(1, p.mix + dt / 0.16);
    this.tailMode();
  }
  // think: the mouse, the jobs, its own life, while it sits or walks
  think(now) {
    const st = this.state, mv = this.prefs.movement, p = this.p;
    if (this.prio > 2 || this.prio < 1 || this.resting || this.leaving || st.data.off || st.name === "turn" && st.data.then?.turned) return;
    if (this.following) return this.follow(now);
    const m = this.mouse, s = this.size;
    if (mv.follow_mouse_enabled && now >= this.noFollowUntil && now - m.t < 0.25 && m.speed <= 1 && this.far() < max(240, s * 4.5) && st.data.intent !== "hop" && st.data.intent !== "yield") { this.following = { tries: 0, f: {} }; return this.follow(now); }
    const work = this.work?.();
    if (work) { if (st.name === "sit") { const d = sign(work.x - p.x); if (d && d !== p.dir && abs(work.x - p.x) > s) this.transition({ name: "turn", then: { name: "watch", work: true } }); else this.transition({ name: "watch", work: true }); } return; }
    if (st.name === "watch" && st.data.work) this.transition({ name: "sit" });
    if (st.name === "sit" && now >= this.nextIdleAt && now - (this.satAt ?? -1e9) >= 0.9) this.choose(now);
  }
  follow(now) {
    const f = this.following, m = this.mouse, s = this.size, p = this.p, st = this.state, mv = this.prefs.movement;
    const age = now - m.t, far = this.far();
    const lost = far > max(400, s * (m.y < p.y - s ? REACH : 7)) || (age < 0.15 && m.speed > 1.7 && far > s * 1.5 && now - (this.calledAt ?? -1e9) > 1.5) || age > this.temper.bored;
    if (lost || !mv.follow_mouse_enabled) { this.following = null; this.noFollowUntil = now + 2.5; this.nextIdleAt = max(this.nextIdleAt, now + 1.5); if (st.name === "walk" && st.phase === "go" && /^(follow|below)$/.test(st.data.intent)) this.arrive(st.data); else if (st.name === "watch") this.transition({ name: "sit" }); return; }
    if (st.name === "walk" && (st.data.intent === "hop" || st.phase === "stop")) return;
    if (st.name === "turn") return;
    if (now - (this.satAt ?? -1e9) < 0.7 && /^(sit|watch)$/.test(st.name)) { this.lookOn(now, true); return; } // only just sat down: not up again at once
    // over its head: it stays where it is, looks up, stretches up to it, and leaps when it is too high for that
    const up = p.y - m.y, over = up > s * 0.85 && abs(m.x - p.x) < s * 1.5;
    if (!over || st.name === "walk") f.over = f.nextUp = null;
    else if (up < s * TIP || !mv.jump_enabled || now - (f.over ??= now) < 0.9) {
      // to the side the mouse is on first, once it has been there a while; then up
      const dx = m.x - p.x, away = sign(dx) === -p.dir && abs(dx) > s * 0.3; f.away = away ? f.away ?? now : null;
      if (away && now - f.away >= 0.6 && now - (this.turnedAt ?? -1e9) >= M.R.turnRest) { f.away = null; f.nextUp = now + 0.8; this.transition({ name: "turn", then: { name: "watch" } }); return; }
      this.lookOn(now, true);
      if (!away && up < s * TIP && now >= (f.nextUp ??= now + 0.5) && this.gaze.y > 0.4) { f.nextUp = now + 4 + this.rand() * 3; this.transition({ name: "reach" }); }
      return;
    }
    if (mv.jump_enabled) {
      // the surface to be on, once the mouse has been at it for a moment
      const q = this.ground(m.x, m.y), id = q ? q.id : null;
      if (id !== f.next) { f.next = id; f.nextAt = now; }
      if (now - f.nextAt >= 0.2 && id !== f.goal) { f.goal = id; f.noWay = false; }
      if (q && f.goal === id && id !== p.surfaceId && !f.noWay && now - (this.turnedAt ?? -1e9) >= 0.6) { if (this.routeTo(q, m.x)) return; f.noWay = true; }
    }
    if (mv.jump_enabled && m.y < p.y - s * 0.85) {
      const gap = abs(this.hold(m.x) - p.x);
      if (abs(m.x - p.x) > s * 1.5 && gap > s * 0.4) { if (!(st.name === "walk" && st.data.intent === "below")) this.transition({ name: "walk", to: () => this.hold(m.x), intent: "below", until: () => abs(m.x - p.x) < s }); return; }
      if (st.name === "walk") return;
      if (abs(m.x - p.x) > s * 1.5) { this.lookOn(now); return; } // it cannot come nearer
      if (now < (f.pounceAt ??= now + 1.2 + this.rand())) // it looks up at it first
        { this.lookOn(now); return; }
      if (abs(m.x - p.x) >= s * 0.5 && sign(m.x - p.x) !== p.dir && abs(m.x - p.x) >= s * 0.6 && now - (this.turnedAt ?? -1e9) < M.R.turnRest) { this.lookOn(now); return; } // it has only just turned
      if (++f.tries > (f.most ??= 2 + Math.floor(this.rand() * 3))) { this.following = null; this.noFollowUntil = now + 5 + this.rand() * 3; if (this.prefs.behaviors.stretch_enabled) this.transition({ name: "groom" }); return; }
      f.pounceAt = now + 2.6 + this.rand() * 1.8; // the leap itself takes about two of them
      this.pounceAt(m.x, m.y); return;
    }
    const d = M.follow(f.f, m.x, p.x, p.dir, s, now, (x) => this.hold(x));
    if (d.walk) { if (!(st.name === "walk" && st.data.intent === "follow")) this.transition({ name: "walk", to: () => this.beside(), intent: "follow", rise: true }); return; }
    if (st.name === "walk" && st.data.intent === "follow") { if (st.phase !== "turn") this.arrive(st.data); return; }
    if (st.name === "walk") return;
    if (d.turn) { this.transition({ name: "turn", then: { name: far < s * 2 ? "watch" : "sit" } }); return; }
    const want = far < s * 2 && m.y < p.y + s * 0.4 ? "watch" : "sit";
    if (st.name !== want) this.transition({ name: want });
  }
  // lookOn: sits and watches the mouse it cannot get to; turned to it only when that is really to its other side
  lookOn(now, still = false) {
    if (!still && this.aside(now)) this.transition({ name: "turn", then: { name: "watch" } });
    else if (this.state.name !== "watch") this.transition({ name: "watch" });
  }
  // choose: what next, once it has sat long enough
  choose(now) {
    const pr = this.prefs, mv = pr.movement, bh = pr.behaviors, r = this.rand;
    this.nextIdleAt = now + this.between(mv.min_idle_sec, mv.max_idle_sec);
    if (bh.fatigue_enabled && (this.tired > bh.sleep_after_active_sec * this.temper.tires || r() < this.temper.nap)) { if (bh.yawn_before_sleep) return this.transition({ name: "yawn", then: { name: "curl" } }); return this.transition({ name: "curl" }); }
    if (bh.stretch_enabled && now >= this.nextStretchAt) { this.nextStretchAt = now + this.between(bh.stretch_interval_min_sec, bh.stretch_interval_max_sec); return this.transition({ name: "stretch" }); }
    if (bh.stretch_enabled && now >= this.nextLickAt) { this.nextLickAt = now + M.between(r, [35, 90]); return this.transition({ name: "groom" }); }
    if (bh.fatigue_enabled && r() < 0.06 && this.temper.nap) return this.transition({ name: "yawn" });
    const jump = mv.jump_enabled && now >= this.nextJumpAt, on = this.surface(), T = this.temper;
    // what it stands on is too short to go anywhere: on to something else
    if (mv.jump_enabled && mv.wander_enabled && on && on.x1 - on.x0 < this.size * 5 && r() < T.roam && this.hop()) return true;
    if (jump && (!mv.wander_enabled || r() < 0.5) && this.hop()) return true;
    if (mv.wander_enabled) return this.stroll();
    return false;
  }
  hop() {
    const p = this.p, far = this.prefs.movement.max_jump_distance_px, fh = this.footHalf(), here = this.surface();
    if (!here) return false;
    const can = this.world.surfaces.filter((q) => q.id !== p.surfaceId && P.usable(q, this.b, fh) && this.reaches(here, q) && (here.y - q.y >= this.size * 0.3 || q.y - here.y >= this.size * (q.soft ? 2.5 : 0.8)) && abs(q.y - p.y) <= far);
    if (!can.length) return false;
    const q = can[Math.floor(this.rand() * can.length)], x1 = P.clampX(clamp(p.x, q.x0, q.x1) + (this.rand() - 0.5) * this.size * 2, q, this.b, fh);
    if (x1 === null) return false;
    this.nextJumpAt = this.now + this.between(this.prefs.movement.jump_interval_min_sec, this.prefs.movement.jump_interval_max_sec);
    return this.hopTo(q, x1);
  }
  stroll() {
    const p = this.p, T = this.temper, d = (this.rand() < 0.5 ? -1 : 1) * this.between(...T.far);
    let x = this.hold(p.x + d); if (abs(x - p.x) < 20) x = this.hold(p.x - d);
    if (abs(x - p.x) < 2) return false;
    return this.transition({ name: "walk", to: x, intent: "wander", hurry: this.rand() < T.run });
  }

  // ---- the states, one step each ----
  sit(d, dt, now) {
    this.look(dt, !d.blink);
    if (d.blink) { if (now >= d.blink) { d.blink = 0; this.show(this.gaze.frame(this.p.dir)); d.blinkAt = now + M.between(this.rand, M.R.blink); } }
    else if (now >= d.blinkAt) { d.blinkAt = now + M.between(this.rand, M.R.blink); if (this.p.frameId === "idle_sit_0" && this.p.mix >= 1 && this.spec.frames.has("blink_0")) { this.show("blink_0"); d.blink = now + 0.15; } }
  }
  // look: its head goes after the mouse (or the work it watches), softly; to the front again once that has been still a while
  look(dt, show = true) {
    const p = this.p, g = this.gaze, s = this.size, at = this.lookingAt();
    if (at) { const dx = at.x - p.x, up = p.y - s * 0.65 - at.y, far = max(s * 1.4, hypot(dx, up)); g.aim(dx / far, up / far); } else g.aim(0, 0);
    g.step(dt); p.sway = g.x * p.dir * s * 0.035;
    if (!show) return;
    const was = p.frameId, id = g.frame(p.dir); this.show(id);
    if (p.frameId !== was) { p.fromId = was; p.fromLook = p.fromNod = 0; p.mix = 0; }
  }
  lookingAt() {
    if (this.state.data.work) { const w = this.work?.(); return w ? { x: w.x, y: this.p.y - this.size } : null; }
    const m = this.mouse;
    return this.prefs.movement.follow_mouse_enabled && !this.resting && this.now - m.t < 6 && this.far() < this.size * 9 ? m : null;
  }
  // aside: is the mouse to its back, beside it rather than over it, and has it been so for a moment? Then it turns round
  aside(now) {
    const at = this.lookingAt(), p = this.p, dx = at ? at.x - p.x : 0, up = at ? p.y - this.size * 0.5 - at.y : 0;
    const behind = !!at && sign(dx) === -p.dir && abs(dx) > this.size * 0.9 && abs(dx) > abs(up) * 0.6;
    if (!behind) { this.asideSince = null; return false; }
    this.asideSince ??= now;
    return now - this.asideSince >= M.R.turnWait * 1.5 && now - (this.turnedAt ?? -1e9) >= M.R.turnRest;
  }
  watch(d, dt, now) { this.look(dt); if (!this.following && this.aside(now)) this.transition({ name: "turn", then: { name: "watch", work: d.work } }); }
  turn(d, dt) {
    d.t += dt; const f = M.turnAt(d.t); this.show(f.id); this.p.flip = f.flipped;
    if (f.done) { this.p.dir = -this.p.dir; this.p.flip = false; this.turnedAt = this.now; this.transition(d.then || { name: "sit" }, true); }
  }
  walk(d, dt) {
    const p = this.p, s = this.size, want = typeof d.to === "function" ? d.to() : d.to, to = d.off ? want : clamp(want, this.b.minX, this.b.maxX), left = to - p.x;
    d.t += dt;
    if (this.state.phase === "rise") { const line = M.anim(this.spec, "rise"); const f = M.at(line, d.t); this.show(f.id); if (!f.done) return; this.state.phase = "go"; d.t = 0; }
    if (this.state.phase === "stop") { const f = M.at(M.anim(this.spec, "sit"), d.t); this.show(f.id); if (f.done) { this.satAt = this.now; this.transition(d.then || { name: "sit" }, true); } return; }
    if (this.state.phase === "turn") { const f = M.turnAt(d.t); this.show(f.id); p.flip = f.flipped; p.drawX = p.x; if (!f.done) return; p.dir = -p.dir; p.flip = false; d.s = 0; d.behind = d.stood = null; this.turnedAt = this.now; this.state.phase = "go"; d.t = 0; }
    const done = abs(left) < 1 || (d.until && d.until());
    if (done && !this.ahead(dt)) { p.bob = p.head = d.v = 0; return; }
    if (done) return this.arrive(d);
    const chasing = typeof d.to === "function";
    if (sign(left) !== p.dir) {
      // the other way: standing first, and only once that is still so a moment later (a mouse going to and fro)
      d.behind ??= this.now;
      const again = this.now - (this.turnedAt ?? -1e9) < M.R.turnRest;
      if (abs(left) > 3 && !p.turned && !again && (!chasing || this.now - d.behind >= M.R.turnWait)) { this.state.phase = "turn"; d.t = 0; } else if (abs(left) <= 3) return this.arrive(d);
      // after the mouse it slows down first: from a step to standing in one frame and back again looked like a paw trembling
      if (chasing && d.v > 1 && !p.bent) { d.v = max(0, d.v - M.walkSpeed(this.spec, s, d.cycle) * 6 * dt); this.brake(d, dt); return; }
      p.bob = p.head = 0; p.drawX = p.x; d.v = 0; d.stood ??= this.now; if (this.ahead(dt)) this.show("stand_0"); return;
    }
    d.behind = null;
    if (this.read(d, dt, abs(left))) return;
    if (d.stood && this.now - d.stood < 0.3) return; // it stood still: a moment before it goes on
    d.stood = null;
    // its speed goes up and down by degrees, whatever its target does
    const full = M.walkSpeed(this.spec, s, d.cycle), wish = full * (d.off ? 1 : M.trot(abs(left), s, d.hurry || chasing ? 2.2 : 1));
    d.v = (d.v ??= full * 0.3) + clamp(wish - d.v, -full * 6 * dt, full * 3 * dt);
    const by = min(abs(left), d.v * dt); p.x += p.dir * by; d.s += by;
    // off its surface: at the end of one that is not the window's side it peeks over
    const w = M.walkPose(this.spec, s, d.s); this.show(w.id); p.drawX = p.x; p.phase = w.phase;
    p.bob = M.bob(w.phase, s); p.head = M.headBob(w.phase, this.spec); this.glance(d, dt, abs(left));
    if (!d.off) { const q = this.surface(); if (q && (p.x < q.x0 - 0.5 || p.x > q.x1 + 0.5)) this.transition({ name: "fall" }, true); }
  }
  // glance: on a walk of its own it turns its head to the user now and then, looks at them a good while, shutting its
  // eyes once, and turns it back; only where there is way enough left to look ahead again before it stops. Whatever
  // comes between, the head goes back the way it came: turned is how far it is, and it changes only by degrees
  glance(d, dt, left) {
    const p = this.p, R = M.R, own = !d.hurry && !d.off && typeof d.to !== "function" && !!this.spec.looks;
    if (own) {
      this.nextGlance = (this.nextGlance ?? M.between(this.rand, [1, 3])) - dt;
      if (!this.stare && !p.turned && this.nextGlance <= 0 && left >= d.v * (R.look * 2 + R.stare[0])) this.stare = { t: 0, stay: min(left / max(1, d.v) - R.look * 2, M.between(this.rand, R.stare)) };
    }
    const k = this.stare; if (k && (!own || (k.t += dt) >= R.look + k.stay)) { this.stare = null; this.nextGlance = M.between(this.rand, [4, 9]); }
    this.turnHead(this.stare ? dt : -dt);
    const eyes = k ? k.t - R.look - k.stay * 0.45 : 0; p.shut = !!this.stare && p.turned === 1 && eyes > 0 && eyes < 0.22;
  }
  turnHead(by) { const p = this.p, u = p.turned = clamp(p.turned + by / M.R.look, 0, 1); p.look = u * u * (3 - 2 * u); }
  // ahead: is its head ahead again? What it does next has a head of its own, so it waits for that where it stands
  ahead(dt) { const p = this.p; this.stare = null; p.shut = false; this.book = null; if (!p.turned && !p.bent) return true;
    if (p.turned) this.turnHead(-dt * 1.6); if (p.bent) this.bend(-dt * 1.6); return !p.turned && !p.bent; }
  // read: on a line of the page it stops now and then, bends its head to what is written there and goes along the
  // lines with it; then its head up, and on it walks
  read(d, dt, left) {
    const p = this.p, R = M.R, on = this.surface(), own = d.intent === "wander" && !d.hurry && !d.off && !!on && on.kind !== "floor" && this.spec.frames.has("read_0");
    if (own && !this.book && !this.stare && !p.turned && !p.bent) {
      this.nextRead = (this.nextRead ?? M.between(this.rand, [3, 9])) - dt;
      if (this.nextRead <= 0 && left > this.size * 0.6) this.book = { t: 0, T: M.between(this.rand, R.read) };
    }
    const k = this.book; if (k && !own) this.book = null;
    if (!this.book && !p.bent) return false;
    if (d.v > 1) { this.brake(d, dt); return true; }
    d.v = 0; p.bob = p.head = 0; p.drawX = p.x; this.change("read_0");
    if (this.book && (k.t += dt) >= k.T) this.book = null;
    if (!this.book) this.nextRead = M.between(this.rand, [12, 28]);
    this.bend(this.book ? dt : -dt);
    if (!p.bent) { this.change(M.walkPose(this.spec, this.size, d.s).id); return false; }
    return true;
  }
  // bend: its head down by degrees; down there it goes slowly along a line and sooner back to the next one
  bend(by) {
    const p = this.p, t = this.lineT = (p.bent ? this.lineT : 0) + abs(by), u = p.bent = clamp(p.bent + by / M.R.bend, 0, 1), down = u * u * (3 - 2 * u), v = (t / M.R.line) % 1, along = v < 0.75 ? v / 0.75 : 1 - (v - 0.75) / 0.25;
    p.nod = down * (0.88 + 0.12 * (0.5 + 0.5 * Math.cos(Math.PI * along)));
  }
  // change: another picture of the same stance, the one fading into the other
  change(id) { const p = this.p; if (p.frameId === id) return; p.fromId = p.frameId; p.fromLook = p.look; p.fromNod = p.nod; p.mix = 0; this.show(id); }
  // brake: from walking to standing in a few steps
  brake(d, dt) {
    const p = this.p, s = this.size; d.v = max(0, d.v - M.walkSpeed(this.spec, s, d.cycle) * 6 * dt); const x = this.hold(p.x + p.dir * d.v * dt); d.s += abs(x - p.x); p.x = p.drawX = x;
    const w = M.walkPose(this.spec, s, d.s); this.show(w.id); p.phase = w.phase; p.bob = M.bob(w.phase, s);
  }
  arrive(d) {
    const p = this.p; p.bob = 0; p.head = 0; this.fade();
    if (d.intent === "leave" && d.off) { this.gone(); return; }
    if (d.intent === "enter") { d.off = false; this.state.data.off = false; this.setWorld(this.world); if (this.state.data !== d) return; } // what it came in on may be gone: it falls
    if (!d.off) p.x = this.hold(p.x); p.drawX = p.x;
    const q = this.surface(), fh = this.footHalf(), edge = q && q.kind !== "floor" && (abs(p.x - (P.clampX(-1e6, q, this.b, fh) ?? p.x)) < 1 || abs(p.x - (P.clampX(1e6, q, this.b, fh) ?? p.x)) < 1);
    if (d.intent === "wander" && edge && this.rand() < 0.6 && this.prefs.movement.wander_enabled) return this.transition({ name: "peek" }, true);
    if (d.then) return this.transition(d.then, true);
    this.state.phase = "stop"; d.t = 0;
  }
  leap(d, dt) {
    const p = this.p, s = this.state;
    d.t += dt;
    if (s.phase === "prep") {
      this.show("crouch_0");
      if (d.t < 0.18) return;
      const q = this.surface(d.to);
      if (!q) return this.transition({ name: "sit" }, true);
      d.arc = P.solveArc({ x0: p.x, y0: p.y, x1: this.hold(d.x1, q), y1: q.y, arc: P.archOf(d.x1 - p.x, min(this.prefs.movement.jump_arc_height_px, 12 + hypot(d.x1 - p.x, q.y - p.y) * 0.28)), b: this.b, wallMargin: 0 });
      if (!d.arc) return this.transition({ name: "sit" }, true);
      s.phase = "air"; d.t = 0; p.surfaceId = null;
    }
    if (s.phase === "air") return this.fly(d, d.to);
    this.landing(d);
  }
  fly(d, to) {
    const p = this.p, a = P.arcAt(d.arc, d.t);
    p.x = a.x; p.y = a.y; p.drawX = p.x; this.show(a.vy < 0 ? "leap_up_0" : "leap_down_0");
    if (a.done) { const q = this.surface(to) || P.surfaceBelow(this.world.surfaces, p.x, p.y - 1, this.b) || this.floor(); if (q.y - p.y > 3) return this.transition({ name: "fall" }, true); p.surfaceId = q.id; this.place(this.hold(p.x, q), q.y); this.state.phase = "land"; d.t = 0; d.land = M.between(this.rand, M.R.land); d.settle = M.between(this.rand, M.R.settle); }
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
    if (s.phase === "focus") { this.show("crouch_0"); if (d.t >= d.focus) { s.phase = "crouch"; d.t = 0; } return; }
    if (s.phase === "crouch") { this.show(d.t < d.crouch / 2 ? "crouch_0" : "crouch_1"); if (d.t >= d.crouch) { s.phase = "wiggle"; d.t = 0; } return; }
    if (s.phase === "wiggle") {
      const n = Math.floor(d.t * d.hz * 2); this.show(n % 2 ? "crouch_2" : "crouch_1");
      if (d.t < d.wiggles / d.hz) return;
      d.arc = P.solveArc({ x0: p.x, y0: p.y, x1: d.x1, y1: p.y, arc: P.archOf(d.x1 - p.x, d.arc), b: this.b, T: d.air });
      if (!d.arc) return this.transition({ name: "sit" }, true);
      d.to = p.surfaceId; s.phase = "air"; d.t = 0;
    }
    if (s.phase === "air") return this.fly(d, d.to);
    this.landing(d);
  }
  fall(d, dt) {
    const p = this.p, s = this.state;
    if (s.phase === "air") {
      const r = P.fallStep({ x: p.x, y: p.y, vx: d.vx, vy: d.vy, g: d.g }, dt, this.world.surfaces.filter((q) => this.stops(q, d)), this.b, this.footHalf());
      if (r.landed) { p.x = p.drawX = clamp(p.x + d.vx * dt, this.b.minX, this.b.maxX); p.y = r.y; this.place(r.x, r.y); } else { p.x = r.x; p.y = r.y; p.drawX = p.x; } d.vx = r.vx; d.vy = r.vy;
      if (r.landed) { p.surfaceId = r.landed.id; s.phase = "land"; d.t = 0; d.land = M.between(this.rand, M.R.land); d.settle = M.between(this.rand, M.R.settle); }
      return;
    }
    d.t += dt; this.landing(d);
  }
  // stops: does that surface end its fall? A button or a panel always; a line or a text only a good way under where it
  // fell from, not the first it falls past. Let go by the hand, a line right under it too
  stops(q, d) { const down = q.y - d.y0, s = this.size; return q.kind === "floor" || !q.soft || down >= s * 2.5 || d.dropped && down <= s * 0.4; }
  drag(d, dt) { this.toHand(d.px, d.py, dt); this.show("dragged_0"); }
  timeline(d, dt, then = { name: "sit" }) {
    d.t += dt; const f = M.at(d.line, d.t); this.show(f.id);
    if (f.done) this.transition(d.then || then, true);
    return f;
  }
  groom(d, dt) { this.timeline(d, dt); }
  yawn(d, dt) { this.timeline(d, dt); }
  stretch(d, dt) { this.timeline(d, dt); }
  // reach: no longer to where the mouse was, once that is on its other side
  reach(d, dt) { const dx = this.mouse.x - this.p.x; if (this.following && sign(dx) === -this.p.dir && abs(dx) > this.size * 0.5) { this.transition({ name: "watch" }, true); return; } this.timeline(d, dt); }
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
    if (now >= d.wakeAt) this.transition({ name: this.prefs.behaviors.stretch_enabled ? "stretch" : "sit" }, true);
  }
  away() {}

  // ---- for the loop ----
  // tailMode: how its tail moves now
  tailMode() {
    const n = this.state.name, t = this.tail, now = this.now;
    t.set(n === "walk" || n === "turn" ? "gait" : n === "peek" && this.p.frameId === "peek_1" ? "alert" : n === "watch" || n === "pounce" || this.following ? "watch" : "rest", now);
  }
  // fps: how many frames a second it needs now; 0 while only a deadline is waited for
  fps(walkFps = 60) {
    const s = this.state, n = s.name;
    if (!this.here || this.resting && n === "sleep") return 0;
    if (n === "drag" || this.air || n === "celebrate" || n === "fall" || n === "leap" && s.phase !== "prep") return 60;
    if (this.p.slip || this.p.side) return 60;
    if (n === "walk" || n === "turn" || n === "pounce" || n === "leap") return walkFps;
    const f = this.frame();
    if ((n === "sit" || n === "watch") && (this.gaze.moving || this.p.mix < 1)) return 60;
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
    if (this.following) { t.push(this.mouse.t + this.temper.bored + 0.01); const f = this.following; if (f.over) t.push(f.over + 0.91); if (f.nextUp) t.push(f.nextUp + 0.01); if (f.pounceAt) t.push(f.pounceAt + 0.01); }
    if (s.name === "sit" || s.name === "watch") { if (now - this.mouse.t < 6) t.push(this.mouse.t + 6.01); if (this.asideSince) t.push(this.asideSince + M.R.turnWait * 1.5, (this.turnedAt ?? 0) + M.R.turnRest); }
    if (!this.active && this.inactiveAt !== null && !this.resting) t.push(this.inactiveAt + 2.5);
    return max(now + 0.01, min(...t.filter((v) => typeof v === "number" && !Number.isNaN(v))));
  }
}

self.PetFSM = { PetMind, allowed, PRIO, WATCHDOG, TEMPER };
})();
