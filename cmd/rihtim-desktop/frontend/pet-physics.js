// Where the mascot may be and how it flies: the window's safe room, the surfaces it stands on, arcs whose top keeps
// its head under the title bar, falling, being dropped, a new size of the window.
// Pure: no page, no clock. CSS px from the viewport's top left; its place (x, y) is the middle of its feet.
"use strict";

(() => {
const clamp = (v, a, b) => Math.min(Math.max(v, a), b);
// A leap takes the longer the farther it goes: half a second across the whole window looked as if it were just there
const G_MIN = 800, G_MAX = 2600, T_MIN = 0.35, T_MAX = 1.1, V_MAX = 1100;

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
  T = clamp(T ?? T_MIN + dist / 700, T_MIN, T_MAX);
  // no height to rise or fall (a flat window under a jump): along the line, never under it
  let g = root > 0 ? 2 * root * root / (T * T) : 0;
  if (root > 0 && (g < G_MIN || g > G_MAX)) { g = clamp(g, G_MIN, G_MAX); T = Math.sqrt(2 / g) * root; }
  // up as high as that, but no faster than the eye follows
  const most = 1200 * 1200 / (2 * Math.max(h0, h1, 1)); if (g > most) { g = most; T = Math.sqrt(2 / g) * root; }
  // hardly any height, but far to go: it floats there rather than shoots
  if (root > 0 && Math.abs(x1 - x0) > T * 900) { T = Math.abs(x1 - x0) / 900; g = 2 * root * root / (T * T); }
  const vy = -Math.sqrt(2 * g * h0);
  return { x0, y0, x1, y1, vx: (x1 - x0) / T, vy, g, T, apexY };
}
// archOf: how high its leap goes over the higher end: by how far it goes at least. Far and flat it flew like an arrow
const archOf = (dx, arc = 0) => Math.max(arc, Math.abs(dx) * 0.3);
// arcAt: where it is t seconds into the arc
function arcAt(a, t) {
  if (t >= a.T) return { x: a.x1, y: a.y1, vy: a.vy + a.g * a.T, done: true };
  return { x: a.x0 + a.vx * t, y: a.y0 + a.vy * t + 0.5 * a.g * t * t, vy: a.vy + a.g * t, done: false };
}
// rearc: the same jump, the window or its target changed while it flies: from where it is now, in the time left
function rearc(a, t, b, target) {
  const at = arcAt(a, t), x = clamp(at.x, b.minX, b.maxX), y = Math.min(at.y, b.maxY), to = target || { x: a.x1, y: a.y1 };
  const left = Math.max(0.15, a.T - t, Math.hypot(to.x - x, to.y - y) / 900); // farther off than it was: longer, not faster
  const y1 = clamp(to.y, b.minY, b.maxY), x1 = clamp(to.x, b.minX, b.maxX);
  // on with the speed it has, so that one coming down never goes up again in the air; what it lands on may be a
  // little higher now, it is there then all the same (place() moves what is seen of it softly)
  const end = at.vy >= 0 ? Math.max(y1, y) : y1, room = at.vy * at.vy + 2 * a.g * (end - y);
  if (y >= b.minY && room >= 0 && (at.vy >= 0 || y - at.vy * at.vy / (2 * a.g) >= b.minY)) {
    const T = Math.max((-at.vy + Math.sqrt(room)) / a.g, 1 / 60);
    if (at.vy >= 0 || Math.abs(x1 - x) <= T * 900) return { x0: x, y0: y, x1: x + clamp(x1 - x, -T * 900, T * 900), y1: end, vx: clamp((x1 - x) / T, -900, 900), vy: at.vy, g: a.g, T, apexY: at.vy < 0 ? y - at.vy * at.vy / (2 * a.g) : y };
  }
  const apex = Math.max(b.minY + 2, Math.min(y, y1, a.apexY));
  return solveArc({ x0: x, y0: Math.max(y, b.minY), x1, y1, arc: Math.min(y, y1) - apex, b, T: left }) || { x0: x, y0: y, x1: x, y1: b.maxY, vx: 0, vy: 0, g: G_MIN, T: Math.sqrt(2 * Math.max(0, b.maxY - y) / G_MIN), apexY: y };
}

// fallStep: one step of a fall, or of a drop with the hand's speed: straight down, x only with its own speed, which
// a wall takes away (no bounce, no slide). Lands on the first usable surface it goes through.
function fallStep(f, dt, surfaces, b, footHalf = 0) {
  const x = clamp(f.x + f.vx * dt, b.minX, b.maxX), vx = x === b.minX || x === b.maxX ? 0 : f.vx;
  const vy = Math.min(V_MAX, f.vy + f.g * dt), y = f.y + (f.vy + vy) / 2 * dt;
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
  // gone from under its feet, to the side by more than a step or up or down by more than its height: it falls, never put
  // where that is now
  const step = b.size * 0.35, under = p.x >= s.x0 - step && p.x <= s.x1 + step && (Math.abs(s.y - p.y) <= b.size || s.kind === "floor" && s.y < p.y);
  if (!under) return { x: clamp(p.x, b.minX, b.maxX), y: Math.min(p.y, b.maxY), action: "fall" };
  const x = clampX(p.x, s, b, footHalf);
  return { x: x ?? p.x, y: s.y, action: "ground", surface: s };
}

self.PetPhysics = { clamp, bounds, roomy, clampX, usable, surfaceBelow, wallDist, solveArc, archOf, arcAt, rearc, fallStep, clampDrag, release, reclamp, G_MIN, G_MAX, T_MIN, T_MAX, V_MAX };
})();
