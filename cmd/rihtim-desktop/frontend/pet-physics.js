// Where the mascot may be and how it flies: the window's safe room, the surfaces it stands on, arcs whose top keeps
// its head under the title bar, falling, being dropped, a new size of the window, a start at a mouse that rushes by.
// Pure: no page, no clock. CSS px from the viewport's top left; its place (x, y) is the middle of its feet.
"use strict";

(() => {
const clamp = (v, a, b) => Math.min(Math.max(v, a), b);
const G_MIN = 800, G_MAX = 4000, T_MIN = 0.35, T_MAX = 0.55;

// bounds: from where to where its feet may be, for a frame that high and that wide (of its size).
// minY keeps its head under safe.top.
function bounds(safe, size, ext = {}) {
  const hw = (ext.hw ?? 0.31) * size, h = (ext.h ?? 0.8) * size;
  let minX = safe.left + hw, maxX = safe.right - hw, minY = safe.top + h, maxY = safe.bottom;
  if (minX > maxX) minX = maxX = (safe.left + safe.right) / 2;
  if (minY > maxY) minY = maxY;
  return { minX, maxX, minY, maxY, hw, h, size, safe };
}
// roomy: is the window large enough for it at all?
const roomy = (safe, size) => safe.right - safe.left >= 1.2 * size && safe.bottom - safe.top >= 1.4 * size;

// NARROW: of its size, the shortest thing it can stand on
const NARROW = 0.3;
// clampX: x on a surface, its feet within the surface and its body within the window; null where it does not fit,
// never a place forced into the middle
function clampX(x, surface, b, footHalf = 0) {
  const half = (surface.x1 - surface.x0) / 2;
  if (half < footHalf && half >= b.size * NARROW / 2) footHalf = half * 0.9; // a short word: its paws close together
  const lo = Math.max(b.minX, surface.x0 + footHalf), hi = Math.min(b.maxX, surface.x1 - footHalf);
  return lo > hi + 1e-9 ? null : clamp(x, lo, hi);
}
// usable: can it stand on that surface at all?
const usable = (s, b, footHalf = 0) => !!s && s.y >= b.minY - 1e-9 && s.y <= b.maxY + 1e-9 && clampX(s.x0, s, b, footHalf) !== null;
// surfaceBelow: the first surface under a point, the floor at worst
function surfaceBelow(surfaces, x, y, b, footHalf = 0) {
  let best = null;
  for (const s of surfaces) if (s.y >= y - 1 && x >= s.x0 && x <= s.x1 && usable(s, b, footHalf) && (!best || s.y < best.y)) best = s;
  return best || surfaces.find((s) => s.kind === "floor") || null;
}
const wallDist = (x, dir, b) => (dir > 0 ? b.maxX - x : x - b.minX);

// solveArc: a jump from (x0, y0) to (x1, y1) as high as arc over the higher end. The top of the arc is chosen first,
// under the safe room's top: whatever g and T come out, the head is never over it. null: the target is too high to
// stand there (its head would be over the top).
function solveArc({ x0, y0, x1, y1, arc = 40, b, wallMargin = 0, T }) {
  if (y1 < b.minY - 1e-9) return null;
  const lo = b.minX + wallMargin, hi = b.maxX - wallMargin;
  x1 = lo > hi ? (b.minX + b.maxX) / 2 : clamp(x1, lo, hi);
  let apexY = Math.min(y0, y1) - Math.max(0, arc);
  apexY = Math.min(Math.min(y0, y1), Math.max(apexY, b.minY + 2));
  const h0 = Math.max(0, y0 - apexY), h1 = Math.max(0, y1 - apexY), root = Math.sqrt(h0) + Math.sqrt(h1);
  const dist = Math.hypot(x1 - x0, y1 - y0);
  T = clamp(T ?? T_MIN + dist / 1200, T_MIN, T_MAX);
  // no height to rise or fall (a flat window under a jump): along the line, never under it
  let g = root > 0 ? 2 * root * root / (T * T) : 0;
  if (root > 0 && (g < G_MIN || g > G_MAX)) { g = clamp(g, G_MIN, G_MAX); T = Math.sqrt(2 / g) * root; }
  const vy = -Math.sqrt(2 * g * h0);
  return { x0, y0, x1, y1, vx: (x1 - x0) / T, vy, g, T, apexY };
}
// arcAt: where it is t seconds into the arc
function arcAt(a, t) {
  if (t >= a.T) return { x: a.x1, y: a.y1, vy: a.vy + a.g * a.T, done: true };
  return { x: a.x0 + a.vx * t, y: a.y0 + a.vy * t + 0.5 * a.g * t * t, vy: a.vy + a.g * t, done: false };
}
// rearc: the same jump, the window or its target changed while it flies: from where it is now, in the time left
function rearc(a, t, b, target) {
  const at = arcAt(a, t), x = clamp(at.x, b.minX, b.maxX), y = Math.min(at.y, b.maxY), left = Math.max(0.15, a.T - t);
  const to = target || { x: a.x1, y: a.y1 };
  const y1 = clamp(to.y, b.minY, b.maxY), x1 = clamp(to.x, b.minX, b.maxX);
  const apex = Math.max(b.minY + 2, Math.min(y, y1, a.apexY));
  return solveArc({ x0: x, y0: Math.max(y, b.minY), x1, y1, arc: Math.min(y, y1) - apex, b, T: left }) || { x0: x, y0: y, x1: x, y1: b.maxY, vx: 0, vy: 0, g: G_MIN, T: Math.sqrt(2 * Math.max(0, b.maxY - y) / G_MIN), apexY: y };
}

// fallStep: one step of a fall, or of a drop with the hand's speed: straight down, x only with its own speed, which
// a wall takes away (no bounce, no slide). Lands on the first usable surface it goes through.
function fallStep(f, dt, surfaces, b, footHalf = 0) {
  const x = clamp(f.x + f.vx * dt, b.minX, b.maxX), vx = x === b.minX || x === b.maxX ? 0 : f.vx;
  const vy = f.vy + f.g * dt, y = f.y + (f.vy + vy) / 2 * dt;
  let land = null;
  for (const s of surfaces) if (s.y >= f.y - 0.5 && s.y <= y && x >= s.x0 && x <= s.x1 && usable(s, b, footHalf) && (!land || s.y < land.y)) land = s;
  if (!land && y >= b.maxY) land = surfaces.find((s) => s.kind === "floor") || { id: "floor", x0: b.safe.left, x1: b.safe.right, y: b.maxY, kind: "floor" };
  if (land) return { x: clampX(x, land, b, footHalf) ?? x, y: land.y, vx: 0, vy: 0, g: f.g, landed: land };
  return { x, y, vx, vy, g: f.g, landed: null };
}
// clampDrag: carried, its whole body stays in the window
function clampDrag(x, y, b) { return { x: clamp(x, b.minX, b.maxX), y: clamp(y, b.minY, b.maxY) }; }
// release: the speed it leaves the hand with, from the hand's last 80 ms, at most 300 px/s to the side
function release(samples, now) {
  const recent = samples.filter((s) => now - s.t <= 80);
  if (recent.length < 2) return { vx: 0, vy: 0 };
  const a = recent[0], z = recent.at(-1), dt = Math.max(0.008, (z.t - a.t) / 1000);
  return { vx: clamp((z.x - a.x) / dt, -300, 300), vy: clamp((z.y - a.y) / dt, -600, 900) };
}

// reclamp: the window or its surfaces changed: where it is now. On the ground it stays on its surface (moved with it)
// or falls; in the air the rest of the arc is worked out anew; carried, only its body is kept in the window.
function reclamp(p, b, surfaces, footHalf = 0) {
  if (p.held) { const c = clampDrag(p.x, p.y, b); return { x: c.x, y: c.y, action: "held" }; }
  if (p.air) return { x: clamp(p.x, b.minX, b.maxX), y: Math.min(p.y, b.maxY), action: "air" };
  const s = surfaces.find((q) => q.id === p.surfaceId);
  if (!s || !usable(s, b, footHalf)) return { x: clamp(p.x, b.minX, b.maxX), y: Math.min(p.y, b.maxY), action: "fall" };
  const x = clampX(p.x, s, b, footHalf);
  return { x: x ?? p.x, y: s.y, action: "ground", surface: s };
}

// startle: a mouse that rushes by close to it startles it, once in a while: two fast samples in a row, near its body,
// not more often than cooldown, never in the air, carried or asleep
function startle({ cooldownMs = 6000, speed = 1.6, near = 1.2 } = {}) {
  let last = null, hits = 0, lastAt = -1e12;
  return {
    get last() { return lastAt; },
    sample(x, y, t, pet) {
      if (!last) { last = { x, y, t }; return false; }
      if (t - last.t < 16) return false;
      const v = Math.hypot(x - last.x, y - last.y) / (t - last.t); last = { x, y, t };
      const close = Math.hypot(x - pet.x, y - (pet.y - pet.size / 2)) < near * pet.size;
      hits = v > speed && close ? hits + 1 : 0;
      if (hits >= 2 && t - lastAt > cooldownMs && pet.prio <= 3 && !pet.asleep && !pet.air) { lastAt = t; hits = 0; return true; }
      return false;
    },
  };
}

self.PetPhysics = { clamp, bounds, roomy, clampX, usable, surfaceBelow, wallDist, solveArc, arcAt, rearc, fallStep, clampDrag, release, reclamp, startle, G_MIN, G_MAX, T_MIN, T_MAX };
})();
