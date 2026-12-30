// What the mascot does: stands and walks on the tops of things, jumps between them, follows the mouse, stretches,
// jumps up at it, licks its paw, gets tired and sleeps, is carried and dropped. It draws itself from its sheet of frames (internal/pet/assets) and
// knows nothing of Rıhtım: pet.js tells it what happens there. Everything is in CSS pixels; its place (x, y) is the
// middle of its feet. It walks past things, but stands only where nothing to read or press is behind it.
"use strict";

(() => {
const rnd = (a, b) => a + Math.random() * (b - a), pick = (a) => a[Math.floor(Math.random() * a.length)];
const clamp = (v, a, b) => Math.min(max(v, a), b), { abs, max } = Math;
const ease = (t) => (1 - Math.cos(Math.PI * clamp(t, 0, 1))) / 2, mix = (a, b, t) => a + (b - a) * t;
const PAD = .3, TOP = .06; // the picture's own room beside and over the mascot, for its tail, of its height
const REACH = 9; // how far over it the mouse still calls it up, of its height
const STILL = ["idle", "sleep", "curious_watch"]; // pictures nothing moves in but its breath

// petFits: the surfaces wide enough to stand on, with room for it under the window's top
function petFits(edges, size, min, W, H, wide = 1.15) {
  const least = max(min, size * wide) - .01;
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

// ---- the tail ----
// It is drawn apart from the pictures, from one of itself pulled straight, bent anew each time. How it lies with a
// picture: the direction at five places from the root to the tip, degrees, looking right (0 right, 90 down, 180 left)
const LIES = {
  up: [190, 235, 278, 265, 225], low: [174, 172, 178, 190, 220], walk: [222, 262, 272, 271, 264], round: [262, 268, 270, 274, 282],
  crouch: [165, 175, 183, 192, 215], leap: [150, 162, 178, 192, 208], down: [230, 245, 255, 250, 230],
};
// How it swings: seconds of half a swing, how far its tip turns, swings in a row, seconds of rest after them, and by
// how many seconds the tip is behind the root
const SWINGS = {
  calm: { half: [.9, 1.7], far: [16, 36], row: [2, 5], rest: [3, 9], lag: .5 }, walk: { half: [.4, .6], far: [16, 28], row: [9, 9], rest: [0, 0], lag: .3 },
  watch: { half: [.35, .65], far: [24, 44], row: [3, 7], rest: [.2, 1.2], lag: .22 }, crouch: { half: [.11, .19], far: [12, 26], row: [4, 9], rest: [.05, .3], lag: .12 },
  air: { half: [.3, .5], far: [4, 10], row: [1, 1], rest: [1, 1], lag: .2 },
};
class Tail {
  constructor() { this.t = 0; this.keys = [{ t: -9, v: 0 }, { t: 0, v: 0 }]; this.flicks = []; this.left = 0; this.side = 1; this.mood = "calm"; this.at = null; }
  // The swing goes from one end to the next, each at another time and place: no two are alike. Every part of the tail
  // does what the root did, later and more: that makes the wave
  swing(t) { const k = this.keys; for (let i = k.length - 1; i > 0; i--) if (t >= k[i - 1].t) return mix(k[i - 1].v, k[i].v, ease((t - k[i - 1].t) / max(.001, k[i].t - k[i - 1].t))); return k[0].v; }
  flick(t) { let v = 0; for (const f of this.flicks) if (t > f.t && t < f.t + f.d) v += f.v * Math.sin(Math.PI * (t - f.t) / f.d); return v; }
  tick(dt, lies, mood) {
    this.t += dt; const m = SWINGS[mood], want = LIES[lies];
    if (mood !== this.mood) { this.mood = mood; const v = this.swing(this.t); this.keys = this.keys.filter((k) => k.t < this.t); this.keys.push({ t: this.t, v }); this.left = 0; if (mood === "calm") this.keys.push({ t: this.t + .8, v: 0 }); }
    const other = this.at && (abs(this.at[0]) > 90) !== (abs(want[0]) > 90); // the root is at its other end now: another picture
    if (!this.at || other) this.at = [...want]; else for (let i = 0; i < 5; i++) { const d = want[i] - this.at[i]; this.at[i] = abs(d) < .3 ? want[i] : this.at[i] + d * Math.min(1, dt * (9 - i)); }
    this.settled = this.at.every((a, i) => a === want[i]);
    while (this.keys.at(-1).t <= this.t) {
      const last = this.keys.at(-1);
      if (this.left > 0) { this.left--; this.side = -this.side; this.keys.push({ t: last.t + rnd(...m.half), v: this.left ? this.side * rnd(...m.far) : this.side * rnd(0, 4) }); continue; }
      const rest = rnd(...m.rest); this.left = Math.round(rnd(...m.row)); if (rest > 0) this.keys.push({ t: last.t + rest, v: last.v });
      if (rest > 2.5) for (let n = pick([0, 1, 1, 2]), at = last.t + rnd(1, rest * .5); n > 0; n--, at += rnd(.3, .5)) this.flicks.push({ t: at, d: rnd(.2, .34), v: pick([-1, 1]) * rnd(24, 46) });
    }
    while (this.keys.length > 2 && this.keys[1].t < this.t - 1) this.keys.shift();
    this.flicks = this.flicks.filter((f) => f.t + f.d > this.t);
  }
  still() { const t = this.t, lag = SWINGS[this.mood].lag; return this.settled && !this.flicks.some((f) => t > f.t - .06) && this.keys.every((k, i) => !i || k.t < t - lag || k.v === this.keys[i - 1].v); }
  // turn: its direction at s, 0 the root and 1 the tip, in radians
  turn(s) { const i = Math.min(3, Math.floor(s * 4)), lag = SWINGS[this.mood].lag; return (mix(this.at[i], this.at[i + 1], s * 4 - i) + this.swing(this.t - s * lag) * (.15 + .85 * s ** 1.3) + this.flick(this.t) * s ** 4) * Math.PI / 180; }
}

class Pet {
  // edges(): [{x0, x1, y, el}], the tops of what it may stand on, null while it should stay where it is; edge(el):
  // where that one is now, null when it is gone. free(x0, y0, x1, y1): is there nothing to read or press in that
  // box? mascot: an entry of RIHTIM_PETS
  constructor({ edges, edge, free = () => true, prefs, mascot, base = "pet/" }) {
    this.edgesOf = edges; this.edgeOf = edge; this.freeOf = free; this.base = base;
    const div = (cls, on) => { const e = document.createElement("div"); e.className = cls; on.append(e); return e; };
    this.el = div("pet", document.body); this.el.setAttribute("aria-hidden", "true");
    this.pic = document.createElement("canvas"); this.pic.className = "pet-pic"; this.el.append(this.pic); this.g = this.pic.getContext("2d"); this.tail = new Tail(); this.box = div("pet-hit", this.el);
    this.here = false; this.x = this.y = 0; this.dir = 1; this.tilt = 0; this.anim = "idle"; this.at = 0; this.rate = 1; this.run = null; this.runs = []; this.perches = [];
    this.mouse = { x: -1e4, y: -1e4, at: -1e9, speed: 0 }; this.tired = 0; this.nextJump = 6; this.nextLick = rnd(12, 30); this.sits = "low"; this.noFollow = 0; this.loop = this.loop.bind(this);
    this.set(prefs, mascot);
  }
  // set: other settings, or another mascot, on the same place
  set(prefs, mascot) {
    const p = this.prefs = prefs, was = this.size; this.size = p.size_px; this.mascot = mascot; const s = mascot.sprites;
    this.frames = new Map(s.frames.map((f) => [f.id, f])); this.feet = petFeet(s);
    if (this.nextStretch === undefined || this.stretchOf !== p.behaviors.stretch_interval_max_sec) { this.stretchOf = p.behaviors.stretch_interval_max_sec; this.nextStretch = this.between("behaviors", "stretch_interval"); }
    this.nextJump = Math.min(this.nextJump, p.movement.jump_interval_max_sec);
    const k = s.hitbox; this.draw(mascot, s); this.pic.style.opacity = p.opacity;
    this.el.style.width = this.el.style.height = this.size + "px"; this.shown = null;
    Object.assign(this.box.style, { left: (1 - k.body_width_ratio) * 50 + "%", width: k.body_width_ratio * 100 + "%", height: k.body_height_ratio * 100 + "%" });
    if (!this.here) return;
    if (was !== this.size && !this.air && !this.held && !this.leaving) { this.scan(); if (!this.has(this.run) && !this.adopt()) this.fall(); else if (!this.coming()) { this.x = this.hold(this.x); this.think(this.live()); } }
    this.paint(); this.wake();
  }
  // draw: its sheet, made as large as it is shown once and not at every picture
  draw(mascot, s) {
    const px = Math.round(this.size * (self.devicePixelRatio || 1)), of = mascot.id + px; if (of === this.drawn) return; this.drawn = of; this.px = px;
    this.pic.width = Math.round(px * (1 + 2 * PAD)); this.pic.height = Math.round(px * (1 + TOP));
    Object.assign(this.pic.style, { width: (1 + 2 * PAD) * 100 + "%", height: (1 + TOP) * 100 + "%", left: -PAD * 100 + "%", top: -TOP * 100 + "%" });
    const img = new Image(), canvas = (w, h) => { const c = document.createElement("canvas"); c.width = w; c.height = h; return c; };
    img.onload = () => {
      if (this.drawn !== of) return; const { cell, columns, rows } = s.atlas, t = s.tail, sheet = canvas(columns * px, rows * px), strip = canvas(Math.round(t.length_ratio * px), Math.round(t.thickness_ratio * px));
      const g = sheet.getContext("2d"), h = strip.getContext("2d"); g.imageSmoothingQuality = h.imageSmoothingQuality = "high";
      for (const f of s.frames) g.drawImage(img, f.col * cell, f.row * cell, cell, cell, f.col * px, f.row * px, px, px);
      h.drawImage(img, t.x, t.y, t.width, t.height, 0, 0, strip.width, strip.height); this.sheet = sheet; this.strip = strip; this.shown = null; if (this.here) this.paint();
    };
    img.src = this.base + mascot.atlas;
  }
  // The tail first, behind the rest: slices of the straight one, each turned a little more
  picture(f) {
    const g = this.g, px = this.px, x0 = PAD * px, y0 = TOP * px; if (!this.sheet) return; g.setTransform(1, 0, 0, 1, 0, 0); g.clearRect(0, 0, this.pic.width, this.pic.height);
    if (f.tail_root) {
      const L = this.strip.width, H = this.strip.height, n = max(12, Math.round(L / 3)), w = L / n, floor = f.ground_aligned ? y0 + px - H * .42 : 1e6; let x = x0 + f.tail_root[0] * px, y = Math.min(floor, y0 + f.tail_root[1] * px);
      for (let i = 0; i < n; i++) { let a = this.tail.turn((i + .5) / n), sin = Math.sin(a); if (y + sin * w > floor) { sin = (floor - y) / w; a = Math.cos(a) < 0 ? Math.PI - Math.asin(sin) : Math.asin(sin); } const cos = Math.cos(a), more = i < n - 1 ? 1.2 : 0; g.setTransform(cos, sin, -sin, cos, x, y); g.drawImage(this.strip, i * w, 0, Math.min(L - i * w, w + more), H, 0, -H / 2, Math.min(L - i * w, w + more), H); x += cos * w; y += sin * w; }
      g.setTransform(1, 0, 0, 1, 0, 0);
    }
    g.drawImage(this.sheet, f.col * px, f.row * px, px, px, Math.round(x0), Math.round(y0), px, px);
  }
  // wag: how the tail lies and swings with what it does now
  wag(dt) {
    const a = this.anim, up = this.walking || /^(walk|rise|sit|turn_|stretch)/.test(a), front = this.frame().id === "turn_1"; if (!this.frame().tail_root) return;
    this.tail.tick(dt, front ? "round" : up ? "walk" : a === "curious_watch" ? "up" : a === "jump_air" ? "leap" : a === "fall" ? "down" : /prepare|land/.test(a) ? "crouch" : this.sits, this.air ? "air" : up ? "walk" : a === "pounce_prepare" ? "crouch" : this.following || a === "curious_watch" ? "watch" : "calm");
  }
  end() { this.gone(); this.el.remove(); }
  between(group, name) { const g = this.prefs[group]; return rnd(g[name + "_min_sec"], g[name + "_max_sec"]); }

  // ---- the ground ----
  scan() {
    const e = this.edgesOf(); if (!e) return; const floor = { x0: 0, x1: innerWidth, y: innerHeight, el: null }, old = this.run;
    const all = this.fits([...e, floor]), now = old && all.find((r) => r.el === old.el); if (now) { Object.assign(old, now); all[all.indexOf(now)] = old; }
    this.runs = all.filter((r) => !r.narrow); this.perches = all.filter((r) => r.narrow);
  }
  // fits: the grounds among these. On a narrow one, a small button, it only sits: it goes there after the mouse and not by itself
  fits(edges) { const least = this.prefs.ground_physics.min_surface_width_px, all = petFits(edges, this.size, least, innerWidth, innerHeight, .6); for (const r of all) r.narrow = r.x1 - r.x0 < max(least, this.size * 1.15) - .01; return all; }
  has(run) { return this.runs.includes(run) || this.perches.includes(run); }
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
    if (now) now = this.fits([now])[0];
    if (now) { const by = now.x0 - old.x0; Object.assign(old, now); this.y = old.y; if (!this.coming()) this.x = this.hold(this.x + (abs(by) > .5 ? by : 0)); return; }
    this.scan(); if (!this.adopt()) this.fall();
  }
  under(x, y) { // the first surface under a point, the window's floor at worst
    let b = null; for (const r of this.runs) if (r.y >= y - 1 && x >= r.x0 && x <= r.x1 && (!b || r.y < b.y)) b = r;
    return b || this.runs.find((r) => r.el === null);
  }
  // leap: where to take off from a and where to land on b; wx: where it would like to be then. any: in front of something
  // too, when nothing else is there. null: farther than far
  leap(a, b, wx, far = this.prefs.movement.max_jump_distance_px, any = false) {
    if (a === b || abs(a.y - b.y) > far || b.x0 - a.x1 > far || a.x0 - b.x1 > far) return null; const end = (r, s) => this.hold(s * 1e6, r), [a0, a1, b0, b1] = [end(a, -1), end(a, 1), end(b, -1), end(b, 1)];
    let best = null; const lands = Array.from({ length: 9 }, (_, j) => this.clear(b0 + (b1 - b0) * j / 8, b));
    const at = clamp(this.x, a0, a1), steep = abs(b.y - a.y) > this.size * 1.5; // straight up only to what is well over it
    for (let i = 0; i <= 9; i++) for (let j = 0; j <= 8; j++) if (lands[j] || any) {
      const xa = i > 8 ? at : a0 + (a1 - a0) * i / 8, xb = b0 + (b1 - b0) * j / 8, d = Math.hypot(xb - xa, b.y - a.y); if (d > far - 2 || !steep && abs(xb - xa) < this.size * .5) continue;
      const c = abs(xa - this.x) * .6 + abs(d - this.prefs.movement.max_jump_distance_px * .4) * .5 + (wx === undefined ? rnd(0, far * .5) : abs(xb - wx)) + (lands[j] ? 0 : this.size * 1.5); if (!best || c < best.c) best = { xa, xb, c };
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
  think(g) { this.mind = g; this.wait = null; this.following = this.walking = this.busy = this.frozen = this.aside = this.hurry = false; this.rate = 1; this.lift = 0; }
  asleep() { return this.anim === "sleep"; }
  // do: one doing now, then its own life again; false when it cannot
  do(name) {
    if (!this.here || this.leaving || this.entering || this.held || this.air || this.asleep() && !["alarm", "follow", "spring", "settle"].includes(name)) return false; const me = this; this.resting = false;
    this.think((function* () { yield* me[name](); yield* me.live(); })()); this.wake(); return true;
  }
  play(name, rate = 1) { if (this.anim !== name) { this.anim = name; this.at = 0; } this.rate = rate; }

  // ---- one frame ----
  loop(now) {
    this.raf = this.nap = 0; if (!this.here) return; const dt = Math.min(.4, (now - this.last) / 1000); this.last = now;
    this.tick(dt); if (!this.here) return; this.paint(); if (this.frozen) return;
    // Pictures only as often as they are needed: a walk 24 times a second, the tail 15 or 20 times, and sitting still only a look at its ground
    if (this.air || this.held || this.hurry) this.raf = requestAnimationFrame(this.loop);
    else this.nap = setTimeout(() => this.loop(performance.now()), this.walking || this.anim === "pounce_prepare" ? 40 : this.asleep() ? 300 : !this.frame().tail_root || this.tail.still() ? 200 : this.tail.mood === "calm" ? 66 : 50);
  }
  tick(dt) {
    const p = this.prefs; for (let left = dt; left > 0; left -= .02) this.step(Math.min(left, .02));
    if (!this.here) return; this.wag(dt); this.nextJump -= dt; this.nextStretch -= dt; this.nextLick -= dt; this.noFollow -= dt;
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
    if (this.behind > (this.following ? 4 : .5) && !this.busy && !this.resting && !this.coming() && !this.aside) this.do("settle");
  }
  step(dt) {
    this.at += dt * this.rate; if (this.air) this.fly(dt); if (this.held) this.swing(dt);
    if (this.mind && (!this.wait || this.wait(dt))) { const s = this.mind.next(); this.wait = s.value || null; if (s.done && this.here) this.think(this.live()); }
    if (this.after && !this.air && !this.entering) { const f = this.after; this.after = null; f(); }
  }
  frame() { const a = this.mascot.sprites.animations[this.anim], i = Math.floor(this.at * a.fps + (this.anim === "walk" ? .5 : 0)); return this.frames.get(a.frames[a.loop || this.anim === "celebrate" ? i % a.frames.length : Math.min(i, a.frames.length - 1)]); }
  paint() {
    const f = this.frame(), s = this.size, d = self.devicePixelRatio || 1, x = Math.round((this.x - s / 2) * d) / d, y = Math.round((this.y - s - (this.lift || 0)) * d) / d, still = STILL.includes(this.anim);
    // its breath, in steps and not as an animation of the page's: that would have the whole window drawn 60 times a second for as long as it sits there
    const breath = still && !this.calmPage ? Math.round((1 - Math.cos(this.at / 3.6 * 2 * Math.PI)) * 3) / 6 : 0;
    const tail = f.tail_root && this.tail.at ? this.tail.turn(.25).toFixed(2) + this.tail.turn(1).toFixed(2) : "", drawn = f.id + tail; if (drawn !== this.painted || !this.shown) { this.painted = drawn; if (this.tail.at || !f.tail_root) this.picture(f); }
    const look = `${x},${y},${this.dir},${this.tilt.toFixed(1)},${still},${breath}`; if (look === this.shown) return; this.shown = look; this.el.style.transform = `translate(${x}px,${y}px)`;
    this.pic.style.transform = `rotate(${this.tilt.toFixed(1)}deg) scale(${this.dir}, ${1 + breath * .03})`; this.pic.classList.toggle("still", still); this.onPaint?.(this.x + this.dir * s * .3, y);
  }

  // ---- in the air ----
  jumpTo(x1, to, high, g = 1000) { // up in an arc, as high as high, and down on to
    const y0 = this.y, y1 = to.y, d = Math.hypot(x1 - this.x, y1 - y0), top = high ?? Math.min(y0, y1) - Math.min(this.prefs.movement.jump_arc_height_px, 12 + d * .28), vy = -Math.sqrt(2 * g * (y0 - top)), T = -vy / g + Math.sqrt(2 * (y1 - top) / g);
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
    this.x = a.x0 + (a.x1 - a.x0) * a.t / a.T; this.y = a.y0 + a.vy * a.t + a.g * a.t * a.t / 2; this.play(a.vy + a.g * a.t < 0 ? "jump_air" : "fall");
  }
  *landed() { this.play("land"); yield this.secs(this.mascot.sprites.animations.land.duration_ms / 1000); this.play("idle"); }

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
    if (this.far() < (this.asleep() ? s * .6 : max(160, s * 3.5))) this.do("follow");
  }
  // there: the ground the mouse is at, well over its own (side -1) or well under it (1), and the leap there; null when
  // there is none it can reach. After the mouse it leaps as far as it follows it, and in front of things too: they
  // still get the mouse, and it does not stay there
  there(side) {
    const m = this.mouse, s = this.size; let best = null; if (!this.prefs.movement.jump_enabled) return null;
    const at = (q) => m.y > q.y ? m.y - q.y : max(0, q.y - s * .6 - m.y), can = [...this.runs, ...this.perches].filter((q) => q !== this.run && (q.y - this.y) * side >= s * .5 && at(q) <= s * .9 && m.x >= q.x0 - s * .5 && m.x <= q.x1 + s * .5);
    for (const q of can.sort((a, b) => at(a) - at(b))) {
      const off = at(q); if (best && off >= best.c) break; // the nearest first: looking for a place to land costs the most
      const l = this.leap(this.run, q, m.y < q.y && m.y > q.y - s * 1.2 && !q.narrow ? m.x - Math.sign(m.x - this.x || this.dir) * s * .85 : m.x, max(this.prefs.movement.max_jump_distance_px, s * REACH), true); if (!l) continue;
      const c = off + abs(l.xb - m.x); if (c < s * 3 && (!best || c < best.c)) best = { xa: l.xa, xb: l.xb, c, q };
    }
    return best;
  }
  *upTo(l, speed, until) { yield* this.walk(l.xa, { speed, until }); if (abs(this.x - l.xa) < 2 && this.has(l.q)) yield* this.jump(l.xb, l.q); }
  // below: to a place from where it can leap up at the mouse
  *below(speed, until) {
    const m = this.mouse, s = this.size, at = () => this.spot(m.x, this.run, s * 1.5) ?? this.hold(m.x), near = () => abs(m.x - this.x) < s * 1.5;
    if (!near()) yield* this.walk(at, { speed, until: () => until?.() || abs(m.x - this.x) < s });
  }
  // called: clicked somewhere around it. Over it: there it leaps, on the ground that is there or up at the mouse. Beside
  // or under it: it comes
  called(x, y) {
    const s = this.size, up = this.y - y, p = this.prefs.movement; if (!this.here || !p.follow_mouse_enabled || this.resting || this.held || this.coming()) return false;
    if (this.air) { this.after = () => this.called(x, y); return true; } if (this.busy) return false; // it comes once it has landed
    const m = this.mouse; m.x = x; m.y = y; m.at = performance.now(); m.speed = 0;
    if (up > s * .5 && up < s * .85 && abs(x - this.x) < s * 4.5) { this.scan(); if (this.there(-1)) return this.do("spring"); } // on a low step
    if (up < s * .85 || !p.jump_enabled) { if (this.far() < s * .6 || this.far() > s * 4.5 || this.following) return false; this.noFollow = 0; return this.do("follow"); }
    if (up > s * REACH || abs(x - this.x) > s * 4.5) return false; if (up > s * 4.5) { this.scan(); if (!this.there(-1)) return false; } // so far up only to stand there
    return this.do("spring");
  }
  *spring() {
    const v = this.prefs.movement.walk_speed_px_per_sec * 3.5; this.scan(); this.following = true; const l = this.there(-1);
    if (l) yield* this.upTo(l, v); else { yield* this.below(v); yield* this.pounce(); }
    this.following = false; this.noFollow = 0; this.play("idle"); yield this.secs(rnd(.6, 1.2));
  }
  // follow: after the mouse until it hurries away or lies still. It stops beside it, not under it: what the mouse
  // is over is the mouse's. Held over it, it jumps on what is there, or else up at the mouse as at a toy on a string
  *follow() {
    this.following = true; const m = this.mouse, s = this.size, v = this.prefs.movement.walk_speed_px_per_sec;
    const lost = () => { const age = performance.now() - m.at; return this.far() > max(320, s * (m.y < this.y - s ? REACH : 6.5)) || age < 150 && m.speed > 1.7 && this.far() > s * 1.5 || age > 7000; };
    const over = () => m.y < this.y - s * .85, under = () => m.y > this.y + s * .4, near = (d) => abs(m.x - this.x) < s * d, jumps = this.prefs.movement.jump_enabled;
    // where it goes on its own ground: under the mouse it looks down from there, else beside it
    const beside = () => { const d = m.x - this.x; return this.spot(under() ? m.x : abs(d) < s * .85 ? this.x : m.x - Math.sign(d) * s * .85, this.run, s * 3); };
    let tries = 0;
    while (!lost()) {
      this.scan();
      if (jumps && over()) {
        const l = this.there(-1); if (l) { yield* this.upTo(l, v * 2.4, lost); yield this.secs(.1); continue; }
        yield* this.below(v * 2.4, () => lost() || !over()); if (lost()) break; if (!over()) continue;
        if (!near(.4)) yield* this.turn(m.x - this.x); this.play("curious_watch"); yield this.secs(tries ? rnd(.5, 1.6) : rnd(.15, .3)); if (!over() || lost() || this.there(-1)) continue;
        yield* this.pounce(); if (++tries > rnd(4, 7)) { this.following = false; this.noFollow = rnd(5, 8); if (this.prefs.behaviors.stretch_enabled) { yield* this.sit(rnd(.6, 1.2)); yield* this.lick(); } return; } continue;
      }
      // Down only well under it, farther than it would jump up again from there
      if (jumps && m.y > this.y + s * 1.1) { const l = this.there(1); if (l) { yield* this.upTo(l, v * 2.2, () => lost() || over()); yield this.secs(.1); continue; } }
      // A step or two is not worth getting up for: once up it goes all the way, whatever the mouse does meanwhile
      const x = beside(); if (x === null) break; if (abs(x - this.x) > s * .5) { const by = () => beside() ?? this.x; yield* this.walk(by, { speed: () => v * clamp(1 + abs(by() - this.x) / s * .6, 1.2, 3), until: () => lost() || jumps && over() }); yield this.secs(.3); continue; }
      if (!near(.3)) yield* this.turn(m.x - this.x); this.play(this.far() < s * 2 && !under() ? "curious_watch" : "idle"); yield this.secs(.25);
    }
    this.following = false; this.noFollow = 2.5; this.play("idle"); yield this.secs(rnd(.8, 1.6));
  }

  // ---- small doings; each is a script that hands back what it waits for ----
  secs(s) { return (dt) => (s -= dt) <= 0; }
  // turn: round, by way of the pictures between one side and the other; it never just looks the other way
  *turn(d) {
    const to = d > 0 ? 1 : -1, a = this.mascot.sprites.animations; if (!d || to === this.dir) return; const still = !this.walking; this.walking = true;
    this.play("turn_out"); yield this.secs(a.turn_out.duration_ms / 1000); this.dir = to; this.play("turn_in"); yield this.secs(a.turn_in.duration_ms / 1000); if (still) { this.walking = false; this.play("idle"); }
  }
  *show(name, s = this.mascot.sprites.animations[name].duration_ms / 1000) { this.play(name); yield this.secs(s); this.play("idle"); }
  *walk(x, { speed, until, off } = {}) {
    const at = typeof x === "function" ? x : () => x, base = this.prefs.movement.walk_speed_px_per_sec, k = this.size / 48, v = typeof speed === "function" ? speed : () => speed || base;
    const a = this.mascot.sprites.animations, g = a.walk, left = () => (off ? at() : this.hold(at())) - this.x; if (abs(at() - this.x) < 2) return;
    const sat = this.anim === "idle", end = () => abs(left()) < .01 || !!until?.(); this.walking = true; if (sat && (left() > 0) === (this.dir > 0)) { this.play("rise"); yield this.secs(a.rise.duration_ms / 1000); }
    // The pictures go on with the way it makes, not with the clock: a paw on the ground stays where it is. Hurrying it takes longer steps too
    for (let done = false; !done;) {
      yield* this.turn(left()); let now = 0;
      yield (dt) => {
        const far = left(); if (abs(far) > 3 && (far > 0) !== (this.dir > 0)) return true; // the other way now
        now += (Math.min(v(), off ? 1e6 : 9 + abs(far) * 4 / k) - now) * Math.min(1, dt * 8); const by = now * k * dt;
        this.hurry = now * k > 130; this.play("walk", 0); this.at += Math.min(by, abs(far)) / (g.stride_ratio * this.size * max(1, now / base) ** .6) * g.frames.length / g.fps;
        this.x += abs(far) <= by ? far : Math.sign(far) * by; return done = end();
      };
      if (end()) done = true;
    }
    this.hurry = false; if (sat && !until && !off) { this.play("sit"); yield this.secs(a.sit.duration_ms / 1000); } this.walking = false; this.play("idle");
  }
  *jump(x1, to) {
    yield* this.turn(x1 - this.x); yield this.secs(.1); this.play("jump_prepare"); yield this.secs(.18); this.jumpTo(x1, to); this.nextJump = this.between("movement", "jump_interval"); yield () => !this.air; yield* this.landed();
  }
  // pounce: down on its paws, its behind wiggling, and up at the mouse; it comes down where nothing is behind it
  *pounce() {
    const m = this.mouse, s = this.size; this.busy = true; if (!(abs(m.x - this.x) < s * .15)) yield* this.turn(m.x - this.x); this.play("pounce_prepare"); yield this.secs(this.mascot.sprites.animations.pounce_prepare.duration_ms / 1000);
    const high = max(this.y - max(150, s * 2.4), s * .9, Math.min(this.y - s * .35, m.y + s * .8)), top = clamp(m.x - this.dir * s * .36, this.x - s * 1.6, this.x + s * 1.6); // its paws at the mouse, at the top of the arc
    this.jumpTo(this.spot(2 * top - this.x, this.run, s * 3) ?? this.hold(2 * top - this.x), this.run, high, 1700); yield () => !this.air; this.busy = false; yield* this.landed();
  }
  *entrance(left) { const r = this.run, s = this.size, to = left ? rnd(s * 1.2, s * 3) : innerWidth - rnd(s * 1.2, s * 3), x = this.spot(to) ?? this.hold(to); yield* this.walk(x, { off: true, speed: this.prefs.movement.walk_speed_px_per_sec * 1.4 }); this.entering = false; if (this.run === r) this.x = this.hold(this.x); yield* this.settle(); yield* this.sit(rnd(2, 4)); }
  *sit(s) { this.play("idle"); if (Math.random() < .4) this.sits = pick(["low", "low", "up"]); yield this.secs(s); }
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
    this.aside = false; if (!this.clear(this.x) && performance.now() - this.mouse.at < 8000 && this.far() < this.size * REACH) { this.play("idle"); this.behind = -4; yield this.secs(3); return; } // played with it does not run off
    if (!this.clear(this.x)) { this.after = () => this.leave(false); yield () => false; }
  }
  *stretch() { this.nextStretch = this.between("behaviors", "stretch_interval"); yield* this.show("stretch"); }
  *lick() { this.nextLick = rnd(35, 90); yield* this.show("lick"); }
  *yawn() { yield* this.show("yawn"); }
  *sleep() { if (this.prefs.behaviors.yawn_before_sleep) yield* this.yawn(); this.play("sleep"); yield this.secs(this.between("behaviors", "sleep_duration")); this.tired = 0; yield* this.stretch(); if (this.prefs.behaviors.stretch_enabled && Math.random() < .6) { yield this.secs(.6); yield* this.lick(); } }
  *pet() { yield* this.show("curious_watch", 1.4); }
  *alarm() { this.busy = true; yield* this.show("alert_error"); this.busy = false; yield* this.sit(2); }
  *cheer() {
    let t = 0; const a = this.mascot.sprites.animations.celebrate, n = a.frames.length, end = a.duration_ms / 1000; this.play("celebrate");
    yield (dt) => { t += dt; const k = (t * a.fps + 1) % n / 2; this.lift = this.frame().ground_aligned ? 0 : Math.sin(clamp(k, 0, 1) * Math.PI) * this.size * .15; return t >= end; };
    this.lift = 0; yield* this.sit(2);
  }
  // Something is being built or pulled: it sits and looks there
  *curious() { let at; while ((at = this.work?.())) { yield* this.turn(at.x - this.x); this.play("curious_watch"); let t = .3; yield (dt) => (t -= dt) <= 0 || !this.work?.(); } this.play("idle"); }
  *stroll() { const d = pick([-1, 1]) * rnd(60, 240), x = this.spot(this.x + d) ?? this.x; yield* this.walk(abs(x - this.x) < 20 ? this.spot(this.x - d) ?? this.x : x); } // at the end it turns
  *hop() { this.scan(); const l = this.runs.filter((q) => this.leap(this.run, q)); if (!l.length) return yield* this.stroll(); const to = pick(l), p = this.leap(this.run, to); yield* this.walk(p.xa); if (this.runs.includes(to) && abs(this.x - p.xa) < 2) yield* this.jump(p.xb, to); }
  // At the end of its ground it mostly turns or sits, sometimes jumps on
  *live() {
    for (;;) {
      const p = this.prefs, m = p.movement, b = p.behaviors; yield* this.settle(); yield* this.sit(rnd(m.min_idle_sec, m.max_idle_sec));
      if (this.work?.()) { yield* this.curious(); continue; }
      if (this.run.narrow) { yield* this.hop(); continue; }
      if (b.fatigue_enabled && this.tired > b.sleep_after_active_sec) { yield* this.sleep(); continue; }
      if (b.stretch_enabled && this.nextStretch <= 0) { yield* this.stretch(); continue; }
      if (b.stretch_enabled && this.nextLick <= 0) { yield* this.lick(); continue; }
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
