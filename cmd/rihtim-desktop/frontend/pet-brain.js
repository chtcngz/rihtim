// What the mascot does: stands and walks on the tops of things, jumps between them, follows the mouse, stretches,
// gets tired and sleeps, is carried and dropped. It draws itself from its sheet of frames (internal/pet/assets) and
// knows nothing of Rıhtım: pet.js tells it what happens there. Everything is in CSS pixels; its place (x, y) is the
// middle of its feet. It walks past things, but stands only where nothing to read or press is behind it.
"use strict";

(() => {
const rnd = (a, b) => a + Math.random() * (b - a), pick = (a) => a[Math.floor(Math.random() * a.length)];
const clamp = (v, a, b) => Math.min(max(v, a), b), { abs, max } = Math;
const STILL = ["idle", "sleep", "curious_watch"]; // pictures nothing moves in but its breath

// petFits: the surfaces wide enough to stand on, with room for it under the window's top
function petFits(edges, size, min, W, H) {
  const least = max(min, size * 1.15) - .01;
  return edges.filter((e) => e.x1 - e.x0 >= least && e.x1 > 0 && e.x0 < W && e.y >= size && e.y <= H);
}
// petFeet: which part of the picture the feet are on, whatever frame it shows and whichever way it looks, so that a
// change of frame never moves it
function petFeet(sprites) {
  const on = sprites.frames.filter((f) => f.ground_aligned).map((f) => f.foot_span_x_ratio);
  const side = max(...on.map(([a, b]) => max(.5 - a, b - .5)));
  return [.5 - side, .5 + side];
}
// petClamp: x, moved so that the feet are on the surface with the margin left to its ends
function petClamp(x, surface, size, feet, margin) {
  const lo = surface.x0 + (.5 - feet[0]) * size + margin, hi = surface.x1 - (feet[1] - .5) * size - margin;
  return lo > hi ? (surface.x0 + surface.x1) / 2 : clamp(x, lo, hi);
}

class Pet {
  // edges(): [{x0, x1, y, el}], the tops of what it may stand on, null while it should stay where it is; edge(el):
  // where that one is now, null when it is gone. free(x0, y0, x1, y1): is there nothing to read or press in that
  // box? mascot: an entry of RIHTIM_PETS
  constructor({ edges, edge, free = () => true, prefs, mascot, base = "pet/" }) {
    this.edgesOf = edges; this.edgeOf = edge; this.freeOf = free; this.base = base;
    const div = (cls, on) => { const e = document.createElement("div"); e.className = cls; on.append(e); return e; };
    this.el = div("pet", document.body); this.el.setAttribute("aria-hidden", "true");
    this.pic = div("pet-pic", this.el); this.box = div("pet-hit", this.el);
    this.here = false; this.x = this.y = 0; this.dir = 1; this.tilt = 0; this.anim = "idle"; this.at = 0; this.rate = 1; this.run = null; this.runs = [];
    this.mouse = { x: -1e4, y: -1e4, at: -1e9, speed: 0 }; this.tired = 0; this.nextJump = 6; this.noFollow = 0; this.loop = this.loop.bind(this);
    this.set(prefs, mascot);
  }
  // set: other settings, or another mascot, on the same place
  set(prefs, mascot) {
    const p = this.prefs = prefs, was = this.size; this.size = p.size_px; this.mascot = mascot; const s = mascot.sprites;
    this.frames = new Map(s.frames.map((f) => [f.id, f])); this.feet = petFeet(s);
    if (this.nextStretch === undefined || this.stretchOf !== p.behaviors.stretch_interval_max_sec) { this.stretchOf = p.behaviors.stretch_interval_max_sec; this.nextStretch = this.between("behaviors", "stretch_interval"); }
    this.nextJump = Math.min(this.nextJump, p.movement.jump_interval_max_sec);
    const sheet = this.size * (self.devicePixelRatio || 1) > 64 ? mascot.atlas_hd : mascot.atlas_compact, k = s.hitbox;
    this.rows = s.atlas.rows; Object.assign(this.pic.style, { backgroundImage: `url("${this.base}${sheet}")`, backgroundSize: `400% ${this.rows * 100}%`, opacity: p.opacity });
    this.el.style.width = this.el.style.height = this.size + "px"; this.shown = null;
    Object.assign(this.box.style, { left: (1 - k.body_width_ratio) * 50 + "%", width: k.body_width_ratio * 100 + "%", height: k.body_height_ratio * 100 + "%" });
    if (!this.here) return;
    if (was !== this.size && !this.air && !this.held && !this.leaving) { this.scan(); if (!this.runs.includes(this.run) && !this.adopt()) this.fall(); else if (!this.coming()) { this.x = this.hold(this.x); this.think(this.live()); } }
    this.paint(); this.wake();
  }
  end() { this.gone(); this.el.remove(); }
  between(group, name) { const g = this.prefs[group]; return rnd(g[name + "_min_sec"], g[name + "_max_sec"]); }

  // ---- the ground ----
  scan() {
    const e = this.edgesOf(); if (!e) return; const floor = { x0: 0, x1: innerWidth, y: innerHeight, el: null }, old = this.run;
    this.runs = petFits([...e, floor], this.size, this.prefs.ground_physics.min_surface_width_px, innerWidth, innerHeight);
    if (!old) return; const now = this.runs.find((r) => r.el === old.el); if (now) { Object.assign(old, now); this.runs[this.runs.indexOf(now)] = old; }
  }
  hold(x, run = this.run) { return petClamp(x, run, this.size, this.feet, this.prefs.ground_physics.surface_edge_margin_px); }
  // clear: would it stand in front of nothing at x on a run? Asked again at the same place only after a moment
  clear(x, run = this.run) {
    const k = this.mascot.sprites.hitbox, s = this.size, now = performance.now(), key = Math.round(x) + "," + Math.round(run.y);
    if (!this.known || now - this.knownAt > 250 || now < this.knownAt) { this.known = new Map(); this.knownAt = now; }
    if (!this.known.has(key)) this.known.set(key, this.freeOf(x - s * k.body_width_ratio / 2, run.y - s * k.body_height_ratio, x + s * k.body_width_ratio / 2, run.y - 2));
    return this.known.get(key);
  }
  // spot: the place nearest to x on a run where it stands in front of nothing, null when there is none within far
  spot(x, run = this.run, far = Infinity) {
    const at = this.hold(x, run); if (this.clear(at, run)) return at;
    const lo = this.hold(-1e6, run), hi = this.hold(1e6, run), by = this.size / 4, first = Math.round(at / by) * by;
    for (let d = 0; d <= far && (first - d >= lo || first + d <= hi); d += by) for (const q of d ? [first - d, first + d] : [first]) if (q >= lo && q <= hi && this.clear(q, run)) return q;
    return null;
  }
  room() { this.scan(); return this.runs.some((r) => this.spot(this.side > 0 ? innerWidth : 0, r) !== null); }
  coming() { return this.leaving || this.entering; } // over the window's side: its feet may be off the ground's end
  // adopt: its ground was drawn anew: what is in the same place now is its ground
  adopt() { const r = this.runs.filter((q) => abs(q.y - this.run.y) < 8 && this.x > q.x0 && this.x < q.x1).sort((a, b) => abs(a.y - this.run.y) - abs(b.y - this.run.y))[0]; if (r) { this.run = r; this.y = r.y; } return !!r; }
  look() { // did what it stands on move (it moves along) or go away (it falls)?
    const old = this.run; let now = old.el === null ? { x0: 0, x1: innerWidth, y: innerHeight, el: null } : this.edgeOf(old.el);
    if (now === undefined) return; // a dialog is open
    if (now && !petFits([now], this.size, this.prefs.ground_physics.min_surface_width_px, innerWidth, innerHeight).length) now = null;
    if (now) { const by = now.x0 - old.x0; Object.assign(old, now); this.y = old.y; if (!this.coming()) this.x = this.hold(this.x + (abs(by) > .5 ? by : 0)); return; }
    this.scan(); if (!this.adopt()) this.fall();
  }
  under(x, y) { // the first surface under a point, the window's floor at worst
    let b = null; for (const r of this.runs) if (r.y >= y - 1 && x >= r.x0 && x <= r.x1 && (!b || r.y < b.y)) b = r;
    return b || this.runs.find((r) => r.el === null);
  }
  // leap: where to take off from a and where to land on b; wx: where it would like to be then. null: too far
  leap(a, b, wx) {
    const far = this.prefs.movement.max_jump_distance_px; if (a === b || abs(a.y - b.y) > far || b.x0 - a.x1 > far || a.x0 - b.x1 > far) return null; const end = (r, s) => this.hold(s * 1e6, r), [a0, a1, b0, b1] = [end(a, -1), end(a, 1), end(b, -1), end(b, 1)];
    let best = null; const lands = Array.from({ length: 9 }, (_, j) => this.clear(b0 + (b1 - b0) * j / 8, b));
    for (let i = 0; i <= 8; i++) for (let j = 0; j <= 8; j++) if (lands[j]) {
      const xa = a0 + (a1 - a0) * i / 8, xb = b0 + (b1 - b0) * j / 8, d = Math.hypot(xb - xa, b.y - a.y); if (d > far - 2 || abs(xb - xa) < this.size * .5) continue;
      const c = abs(xa - this.x) * .6 + abs(d - far * .4) * .5 + (wx === undefined ? rnd(0, far * .5) : abs(xb - wx)); if (!best || c < best.c) best = { xa, xb, c };
    }
    return best;
  }

  // ---- coming, going ----
  come() {
    if (this.here) return; this.scan(); if (!this.runs.length) return;
    const left = this.side ? this.side < 0 : Math.random() < .5, sides = this.runs.filter((r) => left ? r.x0 < 8 : r.x1 > innerWidth - 8), good = sides.filter((r) => this.spot(left ? 0 : innerWidth, r) !== null), at = good.length ? good : sides;
    this.here = this.entering = true; this.leaving = false; this.air = this.held = null; this.run = pick(at.length ? at : this.runs.filter((r) => r.el === null)); this.y = this.run.y; this.x = left ? -this.size * .6 : innerWidth + this.size * .6; this.dir = left ? 1 : -1;
    this.el.style.display = "block"; this.resting = false; this.think(this.entrance(left)); this.wake();
  }
  gone() { this.here = this.leaving = this.entering = false; this.mind = this.air = this.held = null; this.el.style.display = "none"; this.stop(); this.onGone?.(); }
  stop() { cancelAnimationFrame(this.raf); clearTimeout(this.nap); this.raf = this.nap = 0; }
  wake() { if (!this.here) return; if (this.nap) this.stop(); if (this.raf) return; this.last = performance.now(); this.raf = requestAnimationFrame(this.loop); }
  // The window is behind others: it falls asleep where it is, and nothing runs until back()
  rest() {
    if (!this.here || this.leaving || this.held || this.resting) return; if (this.air || this.entering) { this.after = () => this.rest(); return; }
    const me = this; this.resting = true; this.think((function* () { me.play("idle"); yield me.secs(1.5); me.play("sleep"); yield me.secs(1); me.frozen = true; yield () => false; })()); this.wake();
  }
  back() { this.after = null; if (!this.here) return; if (this.resting) { this.resting = false; this.think(this.live()); } this.wake(); }
  think(g) { this.mind = g; this.wait = null; this.following = this.walking = this.busy = this.frozen = this.aside = false; this.rate = 1; this.lift = 0; }
  asleep() { return this.anim === "sleep"; }
  // do: one doing now, then its own life again; false when it cannot
  do(name) {
    if (!this.here || this.leaving || this.entering || this.held || this.air || this.asleep() && !["alarm", "follow", "settle"].includes(name)) return false; const me = this; this.resting = false;
    this.think((function* () { yield* me[name](); yield* me.live(); })()); this.wake(); return true;
  }
  play(name, rate = 1) { if (this.anim !== name) { this.anim = name; this.at = 0; } this.rate = rate; }

  // ---- one frame ----
  loop(now) {
    this.raf = this.nap = 0; if (!this.here) return; const dt = Math.min(.2, (now - this.last) / 1000); this.last = now;
    this.tick(dt); if (!this.here) return; this.paint(); if (this.frozen) return;
    if (this.air || this.held || this.walking) this.raf = requestAnimationFrame(this.loop);
    else this.nap = setTimeout(() => this.loop(performance.now()), 90); // still: a look at its ground ten times a second
  }
  tick(dt) {
    const p = this.prefs; for (let left = dt; left > 0; left -= .02) this.step(Math.min(left, .02));
    if (!this.here) return; this.nextJump -= dt; this.nextStretch -= dt; this.noFollow -= dt;
    if (this.air || this.walking) this.tired += dt; else if (this.asleep() && !this.resting) this.tired = 0;
    if (!this.air && !this.held && (this.lookIn = (this.lookIn || 0) - dt) < 0) { this.lookIn = .15; this.look(); this.cover(.15); if (this.anim === "idle" && !this.following && !this.aside && this.work?.()) this.do("curious"); }
    if (this.air || this.held) this.over(!!this.air);
    if (p.movement.follow_mouse_enabled) this.watch();
  }
  // over: the mouse goes through it to what is behind
  over(yes) { if (yes !== this.through) { this.through = yes; this.box.classList.toggle("through", yes); } }
  // cover: something to read or press is behind it now: the mouse gets that, and if it does not walk on it goes aside
  cover(dt) {
    const c = !this.clear(this.x); this.over(c); this.behind = c && !this.walking ? (this.behind || 0) + dt : 0;
    if (this.behind > .5 && !this.busy && !this.resting && !this.coming() && !this.aside) this.do("settle");
  }
  step(dt) {
    this.at += dt * this.rate; if (this.air) this.fly(dt); if (this.held) this.swing(dt);
    if (this.mind && (!this.wait || this.wait(dt))) { const s = this.mind.next(); this.wait = s.value || null; if (s.done && this.here) this.think(this.live()); }
    if (this.after && !this.air && !this.entering) { const f = this.after; this.after = null; f(); }
  }
  frame() { const a = this.mascot.sprites.animations[this.anim], i = Math.floor(this.at * a.fps); return this.frames.get(a.frames[a.loop || this.anim === "celebrate" ? i % a.frames.length : Math.min(i, a.frames.length - 1)]); }
  paint() {
    const f = this.frame(), s = this.size, x = Math.round(this.x - s / 2), y = Math.round(this.y - s - (this.lift || 0)), still = STILL.includes(this.anim);
    // its breath, in steps and not as an animation of the page's: that would have the whole window drawn 60 times a second for as long as it sits there
    const breath = still && !this.calmPage ? Math.round((1 - Math.cos(this.at / 3.6 * 2 * Math.PI)) * 3) / 6 : 0;
    const look = `${x},${y},${f.id},${this.dir},${this.tilt.toFixed(1)},${still},${breath}`; if (look === this.shown) return; this.shown = look;
    this.el.style.transform = `translate(${x}px,${y}px)`; this.pic.style.backgroundPosition = `${f.col / 3 * 100}% ${f.row / (this.rows - 1) * 100}%`;
    this.pic.style.transform = `rotate(${this.tilt.toFixed(1)}deg) scale(${this.dir}, ${1 + breath * .03})`; this.pic.classList.toggle("still", still); this.onPaint?.(this.x + this.dir * s * .3, y);
  }

  // ---- in the air ----
  jumpTo(x1, to) { // up in an arc and down on to
    const g = 1000, y0 = this.y, y1 = to.y, d = Math.hypot(x1 - this.x, y1 - y0), top = Math.min(y0, y1) - Math.min(this.prefs.movement.jump_arc_height_px, 12 + d * .28), vy = -Math.sqrt(2 * g * (y0 - top)), T = -vy / g + Math.sqrt(2 * (y1 - top) / g);
    this.air = { t: 0, T, x0: this.x, y0, x1, vy, g, to }; this.play("jump_air");
  }
  fall() { // straight down on what is under it, then lands
    const me = this; if (this.leaving) this.after = () => this.leave(false); this.leaving = this.entering = false;
    const g = this.prefs.interaction.gravity_px_per_sec2, to = this.under(this.x, this.y); this.play("fall");
    this.air = { t: 0, T: Math.sqrt(2 * max(1, to.y - this.y) / g), x0: this.x, y0: this.y, x1: this.hold(this.x, to), vy: 0, g, to };
    this.think((function* () { yield () => !me.air; yield* me.landed(); yield* me.settle(); yield* me.sit(rnd(2, 4)); })());
  }
  fly(dt) {
    const a = this.air; a.t += dt; if (a.t >= a.T) { this.x = a.x1; this.y = a.to.y; this.run = a.to; this.air = null; this.lookIn = 0; return; }
    this.x = a.x0 + (a.x1 - a.x0) * a.t / a.T; this.y = a.y0 + a.vy * a.t + a.g * a.t * a.t / 2;
  }
  *landed() { this.play("land"); yield this.secs(.22); this.play("idle"); }

  // ---- the hand ----
  grab(x, y) { this.resting = false; this.air = null; this.leaving = this.entering = false; this.think((function* () { yield () => false; })()); this.held = { x, y, px: x, v: 0 }; this.play("dragged"); this.swing(0); this.wake(); }
  drag(x, y) { if (this.held) { this.held.x = x; this.held.y = y; } }
  swing(dt) { // hung by the scruff, swinging behind the hand
    const h = this.held, k = this.mascot.sprites.hitbox.scruff_grab_offset_y_ratio; if (dt) { h.v += ((h.x - h.px) / dt - h.v) * Math.min(1, dt * 7); h.px = h.x; }
    this.tilt = clamp(h.v / 60, -6, 6); this.x = clamp(h.x, this.size / 2, innerWidth - this.size / 2); this.y = clamp(h.y + this.size * (1 - k), this.size, innerHeight);
  }
  drop() { if (!this.held) return; this.held = null; this.tilt = 0; this.run = null; this.scan(); this.fall(); }

  // ---- the mouse ----
  moved(x, y) { const m = this.mouse, t = performance.now(), dt = max(8, t - m.at); m.speed = dt > 200 ? 0 : m.speed * .7 + Math.hypot(x - m.x, y - m.y) / dt * .3; m.x = x; m.y = y; m.at = t; }
  far() { const m = this.mouse; return Math.hypot(m.x - this.x, m.y - this.y + this.size / 2); }
  watch() {
    const m = this.mouse, s = this.size; if (this.following || this.busy || this.air || this.held || this.coming() || this.resting || this.noFollow > 0 || performance.now() - m.at > 250 || m.speed > 1) return;
    if (this.far() < (this.asleep() ? s * .6 : max(120, s * 2.5))) this.do("follow");
  }
  // follow: after the mouse until it hurries away or lies still. It stops beside it, not under it: what the mouse
  // is over is the mouse's
  *follow() {
    this.following = true; const m = this.mouse, s = this.size, v = this.prefs.movement.walk_speed_px_per_sec;
    const lost = () => { const age = performance.now() - m.at; return this.far() > max(320, s * 6.5) || age < 150 && m.speed > 1.7 && this.far() > s * 1.5 || age > 7000; };
    const beside = (run) => { const d = m.x - this.x; return this.spot(abs(m.y - run.y + s / 2) > s ? m.x : abs(d) < s * .85 ? this.x : m.x - Math.sign(d) * s * .85, run, s * 3); };
    while (!lost()) {
      let to = null; if (this.prefs.movement.jump_enabled) { const off = (run) => { const x = beside(run); return x === null ? 1e6 : Math.hypot(x - m.x, run.y - s / 2 - m.y); }; let best = off(this.run) - s * .8; for (const q of this.runs) { const o = off(q); if (o < best && this.leap(this.run, q, m.x)) { best = o; to = q; } } }
      if (to) { const l = this.leap(this.run, to, m.x); yield* this.walk(l.xa, { speed: v * 2.2, until: lost }); if (lost()) break; if (abs(this.x - l.xa) < 2) yield* this.jump(l.xb, to); continue; }
      const x = beside(this.run); if (x === null) break; const by = () => beside(this.run) ?? this.x; // nowhere to stand near the mouse
      if (abs(x - this.x) > s * .25) { yield* this.walk(by, { speed: () => v * clamp(1 + abs(by() - this.x) / s * .6, 1.2, 3), until: () => lost() || abs(m.y - this.y + s / 2) > s * 1.6 }); if (abs(by() - this.x) > s * .25 && !lost()) { yield this.secs(.05); } else this.scan(); continue; }
      this.face(m.x - this.x); this.play(this.far() < s * 2 ? "curious_watch" : "idle"); this.scan(); yield this.secs(.2);
    }
    this.following = false; this.noFollow = 2.5; this.play("idle"); yield this.secs(rnd(.8, 1.6));
  }

  // ---- small doings; each is a script that hands back what it waits for ----
  secs(s) { return (dt) => (s -= dt) <= 0; }
  face(d) { if (d) this.dir = d > 0 ? 1 : -1; }
  *show(name, s = this.mascot.sprites.animations[name].duration_ms / 1000) { this.play(name); yield this.secs(s); this.play("idle"); }
  *walk(x, { speed, until, off } = {}) {
    const at = typeof x === "function" ? x : () => x, base = this.prefs.movement.walk_speed_px_per_sec, k = this.size / 48, v = typeof speed === "function" ? speed : () => speed || base;
    if (abs(at() - this.x) < 2) return; const sat = this.anim === "idle" && !this.following && !off; if (sat) { this.play("stand"); yield this.secs(.12); } this.walking = true;
    // The pictures go on with the way it makes, not with the clock: a paw on the ground stays where it is. Hurrying it takes longer steps too
    const g = this.mascot.sprites.animations.walk; let now = 0;
    yield (dt) => {
      const left = (off ? at() : this.hold(at())) - this.x; now += (Math.min(v(), off ? 1e6 : 9 + abs(left) * 4 / k) - now) * Math.min(1, dt * 8); const by = now * k * dt;
      this.face(left); this.play("walk", 0); this.at += Math.min(by, abs(left)) / (g.stride_ratio * this.size * max(1, now / base) ** .6) * g.frames.length / g.fps;
      if (abs(left) <= by) { this.x += left; return true; } this.x += Math.sign(left) * by; return !!until?.();
    };
    this.walking = false; if (sat && !until) { this.play("stand"); yield this.secs(.12); } this.play("idle");
  }
  *jump(x1, to) {
    this.face(x1 - this.x); yield this.secs(.15); this.play("jump_prepare"); yield this.secs(.18); this.jumpTo(x1, to); this.nextJump = this.between("movement", "jump_interval"); yield () => !this.air; yield* this.landed();
  }
  *entrance(left) { const r = this.run, s = this.size, to = left ? rnd(s * 1.2, s * 3) : innerWidth - rnd(s * 1.2, s * 3), x = this.spot(to) ?? this.hold(to); yield* this.walk(x, { off: true, speed: this.prefs.movement.walk_speed_px_per_sec * 1.4 }); this.entering = false; if (this.run === r) this.x = this.hold(this.x); yield* this.settle(); yield* this.sit(rnd(2, 4)); }
  *sit(s) { this.play("idle"); yield this.secs(s); }
  // settle: it does not stay in front of something: to the nearest place on its ground with nothing behind it, or to
  // another ground, or out of the window when there is no such place
  *settle() {
    if (this.clear(this.x)) return; this.aside = true; const v = { speed: this.prefs.movement.walk_speed_px_per_sec * 1.8 };
    for (let i = 0; i < 4 && !this.clear(this.x); i++) {
      const x = this.spot(this.x); if (x !== null) { yield* this.walk(x, v); continue; }
      this.scan(); let to = null; for (const q of this.runs) { const l = this.leap(this.run, q); if (l && (!to || l.c < to.c)) to = { ...l, q }; }
      const floor = this.runs.find((r) => r.el === null); if (!to && this.run !== floor) { const at = this.spot(this.x, floor); if (at !== null) to = { xa: this.x, xb: at, q: floor }; }
      if (!to) break; yield* this.walk(to.xa, v); if (this.runs.includes(to.q)) yield* this.jump(to.xb, to.q);
    }
    this.aside = false; if (!this.clear(this.x)) { this.after = () => this.leave(false); yield () => false; }
  }
  *stretch() { this.nextStretch = this.between("behaviors", "stretch_interval"); yield* this.show("stretch"); }
  *yawn() { yield* this.show("yawn"); }
  *sleep() { if (this.prefs.behaviors.yawn_before_sleep) yield* this.yawn(); this.play("sleep"); yield this.secs(this.between("behaviors", "sleep_duration")); this.tired = 0; yield* this.stretch(); }
  *pet() { yield* this.show("curious_watch", 1.4); }
  *alarm() { this.busy = true; yield* this.show("alert_error"); this.busy = false; yield* this.sit(2); }
  *cheer() {
    let t = 0; const a = this.mascot.sprites.animations.celebrate, n = a.frames.length, end = a.duration_ms / 1000; this.play("celebrate");
    yield (dt) => { t += dt; const k = (t * a.fps + 1) % n / 2; this.lift = this.frame().ground_aligned ? 0 : Math.sin(clamp(k, 0, 1) * Math.PI) * this.size * .15; return t >= end; };
    this.lift = 0; yield* this.sit(2);
  }
  // Something is being built or pulled: it sits and looks there
  *curious() { this.play("curious_watch"); yield (dt) => { const at = this.work?.(); if (at) this.face(at.x - this.x); return !at; }; }
  *stroll() { const d = pick([-1, 1]) * rnd(60, 240), x = this.spot(this.x + d) ?? this.x; yield* this.walk(abs(x - this.x) < 20 ? this.spot(this.x - d) ?? this.x : x); } // at the end it turns
  *hop() { this.scan(); const l = this.runs.filter((q) => this.leap(this.run, q)); if (!l.length) return yield* this.stroll(); const to = pick(l), p = this.leap(this.run, to); yield* this.walk(p.xa); if (this.runs.includes(to) && abs(this.x - p.xa) < 2) yield* this.jump(p.xb, to); }
  // At the end of its ground it mostly turns or sits, sometimes jumps on
  *live() {
    for (;;) {
      const p = this.prefs, m = p.movement, b = p.behaviors; yield* this.settle(); yield* this.sit(rnd(m.min_idle_sec, m.max_idle_sec));
      if (this.work?.()) { yield* this.curious(); continue; }
      if (b.fatigue_enabled && this.tired > b.sleep_after_active_sec) { yield* this.sleep(); continue; }
      if (b.stretch_enabled && this.nextStretch <= 0) { yield* this.stretch(); continue; }
      if (b.fatigue_enabled && Math.random() < .08) { yield* this.yawn(); continue; }
      const jump = m.jump_enabled && this.nextJump <= 0;
      if (m.wander_enabled) { if (jump && Math.random() < .5) { yield* this.hop(); continue; } yield* this.stroll(); const end = abs(this.hold(-1e6) - this.x) < 3 || abs(this.hold(1e6) - this.x) < 3; if (jump && end && Math.random() < .35) yield* this.hop(); } else if (jump) yield* this.hop();
    }
  }
  // Sent away: a wave of the paw, then out by the nearest side of the window
  leave(wave = true) {
    if (!this.here || this.leaving) return; if (this.held) this.drop(); this.resting = false; this.wake(); if (this.air || this.entering) { this.after = () => this.leave(wave); return; }
    const me = this, fast = { speed: this.prefs.movement.walk_speed_px_per_sec * 3.6, off: true };
    this.think((function* () {
      if (wave) yield* me.show("dismiss_wave"); const d = me.side = me.x < innerWidth / 2 ? -1 : 1, out = d < 0 ? -me.size : innerWidth + me.size, touches = () => d < 0 ? me.run.x0 < 8 : me.run.x1 > innerWidth - 8;
      if (!touches()) { yield* me.walk(me.hold(d * 1e6), fast); const floor = me.runs.find((r) => r.el === null); if (!touches() && floor) yield* me.jump(me.hold(me.x + d * me.size * 1.5, floor), floor); }
      yield* me.walk(out, fast); me.gone();
    })()); this.leaving = true;
  }
}
Object.assign(self, { Pet, petFits, petFeet, petClamp });
})();
