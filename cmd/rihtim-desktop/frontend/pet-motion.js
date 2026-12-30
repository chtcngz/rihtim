// How the mascot moves: its walk (the frame from the way it made, a paw on the ground stays where it is), its body's
// bob and its head against it, turning round by the frames between, its tail (joints on a curve, still for seconds
// at rest), and the timings of washing and of a pounce. Pure: no page, no clock; time and chance come in.
"use strict";

(() => {
const TAU = Math.PI * 2;
const between = (rand, [a, b]) => a + rand() * (b - a);
const count = (rand, [a, b]) => a + Math.floor(rand() * (b - a + 1));

// The ranges every timing is picked from, seconds unless named otherwise
const R = {
  cycle: [0.68, 0.84], hurry: 0.62, turnFrame: 0.09, turnWait: 0.35, turnRest: 1.2, look: 0.95, stare: [2.6, 4.6], read: [3.8, 6.5], bend: 0.75, line: 1.5, tailLag: [0.18, 0.25], tailRest: [4, 12], tailSway: [2.5, 4.5],
  tailTwitch: [0.18, 0.3], tailWatch: [0.7, 1.3], lickRate: [2.0, 2.8], licks: [3, 6], lickPause: [0.2, 0.4], rubs: [2, 4],
  rub: [0.45, 0.65], focus: [0.25, 0.45], crouch: [0.2, 0.3], wiggles: [2, 4], wiggleHz: [5, 7], air: [0.35, 0.55],
  land: [0.1, 0.15], settle: [0.2, 0.35], blink: [3, 7], curl: [1.2, 1.8], peek: [1.2, 2.5],
};

// ---- the walk ----
// strideOf: one whole stride, px: about its body's length
const strideOf = (spec, size) => spec.stride * size;
// walkSpeed: px/s for a stride of cycle seconds
const walkSpeed = (spec, size, cycle) => strideOf(spec, size) / cycle;
// trot: how much faster it goes the farther it has to, and slower as it comes near; no step in its speed anywhere
const trot = (left, size, most = 1) => Math.min(most, 0.3 + Math.max(0, left) / (size * 1.1));
// walkPose: the frame for s px walked. It comes from the way made, not from the clock: the frame whose planted paw is
// nearest to where it was put down. The body itself goes on evenly, at every frame of the screen; drawn only where a
// frame of the walk begins it moved in steps, which looked like lag.
function walkPose(spec, size, s) {
  const stride = strideOf(spec, size), n = spec.walk.length, at = s / stride - Math.floor(s / stride), pos = spec.walkPos;
  let k = 0, best = Math.abs(stride - at * stride);
  for (let i = 0; i < n; i++) { const off = Math.abs(pos[i] * size - at * stride); if (off < best) { best = off; k = i; } }
  return { id: spec.walk[k], k, phase: k / n, off: best };
}
// bob: the body's rise in the walk, px (2 a stride: one with each pair of feet); the feet stay on the line
const bobPx = (size) => Math.min(3, Math.max(1, size / 36));
const bob = (phase, size) => bobPx(size) * (0.5 - 0.5 * Math.cos(TAU * 2 * phase));
// headBob: the head against the body's bob (down as the body goes up), a frame or two late, px
const headBob = (phase, spec, n = spec.walk.length) => (spec.headBob.enabled ? spec.headBob.px * (0.5 - 0.5 * Math.cos(TAU * 2 * (phase - 1.5 / n))) : 0);

// ---- turning round: side, three quarters, front, three quarters the other way, side the other way ----
const TURN = [["stand_0", false], ["turn_0", false], ["turn_1", false], ["turn_0", true], ["stand_0", true]];
// turnAt: the frame t seconds into a turn, and whether it looks the new way already
function turnAt(t) { const i = Math.min(TURN.length - 1, Math.floor(t / R.turnFrame)); return { id: TURN[i][0], flipped: TURN[i][1], done: t >= TURN.length * R.turnFrame }; }
const turnTime = () => TURN.length * R.turnFrame;

// ---- follow: when to start, stop and turn, with room enough between that it never turns to and fro ----
// goal: where it would stop, on what it stands on. There already, or beside the mouse, it stays: asked to walk to
// where it is, it got up and sat down again four times a second.
function follow(f, mx, x, dir, size, now, hold = (v) => v) {
  const dx = mx - x, ad = Math.abs(dx), to = hold(mx - Math.sign(dx || dir) * 0.85 * size), gap = Math.abs(to - x);
  if (f.walking) f.walking = ad > 0.95 * size && gap > 2; else f.walking = ad > 1.5 * size && gap > 0.5 * size;
  const behind = dx * dir < 0 && ad > 0.75 * size;
  f.behindSince = behind ? f.behindSince ?? now : null;
  const turn = !f.walking && behind && now - f.behindSince >= R.turnWait && now - (f.turnedAt ?? -1e9) >= R.turnRest;
  if (turn) f.turnedAt = now;
  return { walk: f.walking, to, turn, watch: ad < 0.4 * size };
}

// ---- its head, after the mouse ----
// Gaze: where its head is turned to, x and y of −1…1 (y up), and how fast. It goes there like a head on a neck: it
// starts and stops softly and is never faster than GAZE_MAX a second, however fast the mouse goes.
const GAZE_MAX = 2.4, GAZE_PULL = 8, STILL = 0.004;
class Gaze {
  constructor() { this.x = this.y = this.vx = this.vy = 0; this.tx = this.ty = 0; this.pose = 0; }
  aim(x, y) { this.tx = Math.max(-1, Math.min(1, x)); this.ty = Math.max(-1, Math.min(1, y)); }
  step(dt) {
    for (let left = Math.min(dt, 0.1); left > 1e-6; left -= 0.01) {
      const h = Math.min(0.01, left);
      this.vx += (GAZE_PULL * GAZE_PULL * (this.tx - this.x) - 2 * GAZE_PULL * this.vx) * h; this.vy += (GAZE_PULL * GAZE_PULL * (this.ty - this.y) - 2 * GAZE_PULL * this.vy) * h;
      const v = Math.hypot(this.vx, this.vy); if (v > GAZE_MAX) { this.vx *= GAZE_MAX / v; this.vy *= GAZE_MAX / v; }
      this.x += this.vx * h; this.y += this.vy * h;
    }
    if (!this.moving) { this.x = this.tx; this.y = this.ty; this.vx = this.vy = 0; }
  }
  get moving() { return Math.abs(this.tx - this.x) + Math.abs(this.ty - this.y) > STILL || Math.hypot(this.vx, this.vy) > STILL * 5; }
  // frame: ahead, a little up and to its side, or up; each kept a little longer than it is taken, so none flickers
  frame(dir) {
    const x = this.x * dir, y = this.y, p = this.pose;
    this.pose = y > (p === 2 ? 0.4 : 0.58) ? 2 : x > (p >= 1 ? 0.18 : 0.34) || y > (p >= 1 ? 0.12 : 0.24) ? 1 : 0;
    return ["idle_sit_0", "curious_watch_0", "look_up_0"][this.pose];
  }
}

// ---- the tail ----
// How it lies with a frame, root to tip, radians, looking right (0 right, π/2 down, π left)
const LIES = {
  low: [174, 172, 178, 190, 220], up: [190, 235, 278, 265, 225], walk: [222, 262, 272, 271, 264], round: [262, 268, 270, 274, 282],
  crouch: [165, 175, 183, 192, 215], leap: [150, 162, 178, 192, 208], down: [230, 245, 255, 250, 230],
};
const lieOf = (id) => (/^walk|^read|^stand|^stretch|^land_recover/.test(id) ? "walk" : id === "turn_1" ? "round" : /^turn|^curious|^peek|^reach/.test(id) ? "up" : /^crouch|^land_squash/.test(id) ? "crouch" : id === "leap_up_0" ? "leap" : id === "leap_down_0" ? "down" : "low");
const deg = (a) => a * Math.PI / 180;
// Tail: its mode (gait, rest, watch, alert) and what it does at a time. At rest it is wholly still for 4–12 s:
// sample() then gives the same key, and nothing is drawn.
class Tail {
  constructor(rand) { this.rand = rand; this.mode = null; this.until = 0; this.seq = null; }
  set(mode, now) {
    if (mode === this.mode) return;
    this.mode = mode; this.since = now; this.seq = null;
    if (mode === "rest") this.rest(now);
    if (mode === "watch") { this.period = between(this.rand, R.tailWatch); this.amp = deg(14); }
    if (mode === "gait") this.lag = between(this.rand, R.tailLag);
  }
  rest(now) { // still, then one slow swing, sometimes a flick of its tip
    const still = between(this.rand, R.tailRest), sway = between(this.rand, R.tailSway), flick = this.rand() < 0.25 ? between(this.rand, R.tailTwitch) : 0;
    this.seq = { still: now + still, sway, flick, end: now + still + sway + flick, amp: deg(10 + this.rand() * 12), side: this.rand() < 0.5 ? -1 : 1 };
  }
  // offsets: how far each joint turns from how it lies, radians; null while it is still
  offsets(now, phase, n) {
    const out = new Array(n).fill(0);
    if (this.mode === "gait") { const d = TAU * this.lag / Math.max(0.3, this.cycle || 0.85) / Math.max(1, n - 1); for (let i = 0; i < n; i++) out[i] = deg(12) * (0.3 + 0.7 * i / (n - 1)) * Math.sin(TAU * phase - i * d); return out; }
    if (this.mode === "watch") { const d = 0.35; for (let i = 0; i < n; i++) out[i] = this.amp * (0.25 + 0.75 * i / (n - 1)) * Math.sin(TAU * (now - this.since) / this.period - i * d); return out; }
    if (this.mode === "alert") { const k = Math.min(1, (now - this.since) / 0.25); for (let i = 0; i < n; i++) out[i] = -deg(30) * k * (1 - i / n) + (i >= n - 2 ? deg(8) * Math.sin(TAU * (now - this.since) * 4) : 0); return out; }
    if (this.mode !== "rest" || !this.seq) return null;
    if (now >= this.seq.end) this.rest(now);
    const q = this.seq;
    if (now < q.still) return null;
    const t = now - q.still;
    if (t < q.sway) { const k = Math.sin(Math.PI * t / q.sway); for (let i = 0; i < n; i++) out[i] = q.side * q.amp * k * (0.2 + 0.8 * i / (n - 1)) * Math.sin(Math.PI * Math.max(0, t / q.sway - i * 0.06)); return out; }
    const u = (t - q.sway) / Math.max(0.01, q.flick); for (let i = n - 2; i < n; i++) out[i] = q.side * deg(28) * Math.sin(Math.PI * Math.min(1, u)); return out;
  }
  // stillUntil: until when nothing of it moves; 0 while it moves
  stillUntil(now) { return this.mode === "rest" && this.seq && now < this.seq.still ? this.seq.still : this.mode === "rest" && this.seq && now >= this.seq.end ? now : 0; }
}
// tailAngles: the joints' directions for a frame, radians, looking right; null for a frame with its tail drawn in it
function tailAngles(tail, frame, now, phase, joints) {
  if (frame.tail !== "procedural") return null;
  const base = LIES[lieOf(frame.id)], off = tail.offsets(now, phase, joints), out = [];
  for (let i = 0; i < joints; i++) { const s = i / (joints - 1) * 4, j = Math.min(3, Math.floor(s)); out.push(deg(base[j] + (base[j + 1] - base[j]) * (s - j)) + (off ? off[i] : 0)); }
  return out;
}

// ---- timelines: [{id, d}] frames and how long each is shown ----
// groom: licks at 2–2.8 a second, 3–6 of them, a pause, then 2–4 rubs of its cheek
function groom(rand) {
  const rate = between(rand, R.lickRate), licks = count(rand, R.licks), rubs = count(rand, R.rubs), out = [{ id: "lick_0", d: 0.3 }];
  for (let i = 0; i < licks; i++) for (const id of ["lick_1", "lick_2", "lick_3"]) out.push({ id, d: 1 / (3 * rate) });
  out.push({ id: "lick_0", d: between(rand, R.lickPause) });
  for (let i = 0; i < rubs; i++) { const d = between(rand, R.rub) / 4; for (const id of ["rub_0", "rub_1", "rub_2", "rub_1"]) out.push({ id, d }); }
  out.push({ id: "lick_0", d: 0.3 });
  return { frames: out, licks, rubs, rate };
}
// pounce: still, down, its behind wiggling, the leap (its time comes from the arc), the landing, getting up
function pounce(rand) {
  const hz = between(rand, R.wiggleHz);
  return { focus: between(rand, R.focus), crouch: between(rand, R.crouch), wiggles: count(rand, R.wiggles), hz, air: between(rand, R.air), land: between(rand, R.land), settle: between(rand, R.settle) };
}
// anim: frames of the manifest's animation as a timeline of that many seconds
function anim(spec, name, total) {
  const a = spec.anims[name]; if (!a) return [{ id: "idle_sit_0", d: total || 0.5 }];
  const d = (total || a.duration || a.frames.length / a.fps) / a.frames.length;
  return a.frames.map((id) => ({ id, d }));
}
// at: the frame t seconds into a timeline; done after its end
function at(line, t) {
  let s = 0;
  for (let i = 0; i < line.length; i++) { s += line[i].d; if (t < s) return { id: line[i].id, i, done: false, next: s }; }
  return { id: line.at(-1).id, i: line.length - 1, done: true, next: s };
}
const length = (line) => line.reduce((s, f) => s + f.d, 0);

self.PetMotion = { R, between, count, strideOf, walkSpeed, trot, walkPose, bob, bobPx, headBob, TURN, turnAt, turnTime, follow, Gaze, GAZE_MAX, Tail, LIES, lieOf, tailAngles, groom, pounce, anim, at, length };
})();
