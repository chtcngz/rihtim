// The mascot on one canvas: its body and its tail, mirrored and leant within the canvas. The canvas is as large as
// the mascot and its tail can be, fixed for a size; it is moved only by a translate3d of its box. Nothing is drawn
// while nothing changed, and nothing of the page's layout is read here.
"use strict";

(() => {
const NECK = [0.641, 0.448], NOD = 0.8; // where its head turns when it bends down, of its cell, and how far
class PetRender {
  constructor({ doc = document, atlas }) {
    this.doc = doc; this.atlas = atlas;
    const div = (cls, on) => { const e = doc.createElement("div"); e.className = cls; on.append(e); return e; };
    this.el = div("pet", doc.body); this.el.setAttribute("aria-hidden", "true");
    this.pic = doc.createElement("canvas"); this.pic.className = "pet-pic"; this.el.append(this.pic);
    this.g = this.pic.getContext("2d"); this.hit = div("pet-hit", this.el);
    this.drawn = ""; this.placed = ""; this.shown = false; this.draws = 0; this.lastDrawMs = 0;
  }
  // layout: the canvas's box for that size and screen: half its width L and the room over its feet T, under them B
  layout(spec, size, dpr) {
    const u = spec.union, t = spec.tail; let back = 0, up = 1 - u[1];
    for (const f of spec.frames.values()) if (f.tailRoot) { back = Math.max(back, 0.5 - (f.tailRoot[0] - t.length * 0.9)); up = Math.max(up, 1 - (f.tailRoot[1] - t.length * 0.9)); }
    const L = Math.ceil(Math.max(0.5 - u[0], u[2] - 0.5, back) * size + 3), T = Math.ceil(Math.min(1.3, up + 0.12) * size + 2), B = Math.ceil(0.14 * size + 2);
    Object.assign(this, { spec, size, dpr, L, T, B, W: 2 * L, H: T + B });
    this.pic.width = Math.round(this.W * dpr); this.pic.height = Math.round(this.H * dpr);
    Object.assign(this.pic.style, { width: this.W + "px", height: this.H + "px" });
    Object.assign(this.el.style, { width: this.W + "px", height: this.H + "px" });
    const hw = spec.hitbox.w * size, hh = spec.hitbox.h * size;
    Object.assign(this.hit.style, { left: Math.round(L - hw / 2) + "px", top: Math.round(T - hh) + "px", width: Math.round(hw) + "px", height: Math.round(hh) + "px" });
    this.drawn = ""; this.placed = "";
  }
  show(on) { if (on === this.shown) return; this.shown = on; this.el.style.display = on ? "block" : "none"; if (!on) this.placed = ""; }
  // draw: pose {frameId, drawX, y, dir, flip, tilt, bob, head, lift, sway, fromId, mix}, tail: the joints' angles or null. true when drawn.
  draw(pose, tail, opacity = 1) {
    // walking it is put between two pixels too: by whole ones it would go by jerks
    const d = this.dpr, look = pose.dir * (pose.flip ? -1 : 1), at = pose.drawX + (pose.side || 0) - this.L, X = pose.go ? Math.round(at * d * 8) / d / 8 : Math.round(at * d) / d, Y = Math.round((pose.y - pose.lift - (pose.slip || 0) - this.T) * d) / d;
    const place = X + "," + Y;
    if (place !== this.placed) { this.placed = place; this.el.style.transform = `translate3d(${X}px,${Y}px,0)`; }
    const bm = this.atlas.bitmap; if (!bm) return false;
    const key = `${pose.frameId}|${look}|${pose.tilt.toFixed(1)}|${pose.bob.toFixed(2)}|${(pose.head || 0).toFixed(2)}|${(pose.sway || 0).toFixed(1)}|${Math.round((pose.look || 0) * (this.spec.looks - 1))}${pose.shut ? "s" : ""}|${(pose.nod || 0).toFixed(3)}|${pose.mix < 1 ? pose.fromId + pose.mix.toFixed(2) : ""}|${tail ? tail.map((a) => a.toFixed(3)).join(",") : ""}|${this.atlas.key}|${opacity}`;
    if (key === this.drawn) return false;
    this.drawn = key;
    const t0 = self.performance?.now?.() ?? 0;
    this.paint(pose, tail, look, opacity);
    this.draws++; this.lastDrawMs = (self.performance?.now?.() ?? 0) - t0;
    return true;
  }
  paint(pose, tail, look, opacity) {
    const g = this.g, d = this.dpr, s = this.size, sp = this.spec, f = PetSpec.frame(sp, pose.frameId);
    g.setTransform(1, 0, 0, 1, 0, 0); g.clearRect(0, 0, this.pic.width, this.pic.height);
    g.globalAlpha = opacity; g.imageSmoothingQuality = "high";
    // the foot point is the origin; mirrored, leant and its body bobbing about it, its feet where they are
    const lean = pose.tilt * Math.PI / 180, cos = Math.cos(lean), sin = Math.sin(lean), sy = 1 + pose.bob / Math.max(8, sp.body.height * s);
    const at = [d * look * cos, d * look * sin, -d * sin * sy, d * cos * sy, d * this.L, d * this.T];
    g.setTransform(...at);
    if (tail && f.tailRoot) this.tail(f, tail);
    // its head turning: one frame fades into the next
    if (pose.mix < 1 && pose.fromId) {
      // each whole on a canvas of its own first: head and body lie over one another a little, and half to be seen that would show
      const one = (frame, alpha, as = pose) => {
        const c = this.half ||= this.doc.createElement("canvas"), h = c.getContext("2d");
        if (c.width !== this.pic.width || c.height !== this.pic.height) { c.width = this.pic.width; c.height = this.pic.height; }
        h.setTransform(1, 0, 0, 1, 0, 0); h.clearRect(0, 0, c.width, c.height); h.imageSmoothingQuality = "high"; h.setTransform(...at);
        this.body(frame, as, h); g.setTransform(1, 0, 0, 1, 0, 0); g.globalAlpha = opacity * alpha; g.drawImage(c, 0, 0);
      };
      one(PetSpec.frame(sp, pose.fromId), 1 - pose.mix, { ...pose, look: pose.fromLook, nod: pose.fromNod, shut: false }); g.globalCompositeOperation = "lighter"; one(f, pose.mix); g.globalCompositeOperation = "source-over";
    } else this.body(f, pose);
    g.globalAlpha = 1;
  }
  body(f, pose, g = this.g) {
    this.figure(f, pose, g); if (f.headless) this.head(pose, g);
  }
  // head: the one its walking body wears now: ahead, turned to the user, or between
  head(pose, g) {
    const sp = this.spec, h = sp.heads[pose.shut && sp.headShut >= 0 ? sp.headShut : Math.round((pose.look || 0) * (sp.looks - 1))]; if (!h) return;
    const s = this.size, k = sp.cell * this.atlas.scale, [c0, c1, c2, c3] = h.crop, nod = pose.nod || 0;
    // bent down: turned about its neck, and a little lower
    if (nod) { const [x, y] = [(NECK[0] - 0.5) * s, (NECK[1] - 1) * s]; g.save(); g.translate(x + nod * 0.012 * s, y + nod * 0.038 * s); g.rotate(nod * NOD); g.translate(-x, -y); }
    g.drawImage(this.atlas.bitmap, (h.col + c0) * k, (h.row + c1) * k, (c2 - c0) * k, (c3 - c1) * k, (c0 - 0.5) * s, (c1 - 1) * s + (pose.head || 0), (c2 - c0) * s, (c3 - c1) * s);
    if (nod) g.restore();
  }
  figure(f, pose, g) {
    const s = this.size, bm = this.atlas.bitmap, k = this.spec.cell * this.atlas.scale;
    const [c0, c1, c2, c3] = f.crop, sx = (f.col + c0) * k, w = (c2 - c0), headEnd = f.head && (pose.head || pose.sway) ? Math.min(c3, f.head[1] + f.head[3]) : c1;
    // the body under the head, then the head (a little over it, so no line shows when it lags)
    if (headEnd > c1) {
      g.drawImage(bm, sx, (f.row + headEnd) * k, w * k, (c3 - headEnd) * k, (c0 - 0.5) * s, (headEnd - 1) * s, w * s, (c3 - headEnd) * s);
      const over = 2 / s;
      // the head leans to where it looks, from the neck up, as one picture: cut into strips their edges showed on its face
      const lean = -(pose.sway || 0) * 1.2 / ((headEnd - c1) * s), neck = (headEnd - 1) * s;
      if (lean) { g.save(); g.transform(1, 0, lean, 1, -lean * neck, 0); }
      g.drawImage(bm, sx, (f.row + c1) * k, w * k, (headEnd - c1 + over) * k, (c0 - 0.5) * s, (c1 - 1) * s + (pose.head || 0), w * s, (headEnd - c1 + over) * s);
      if (lean) g.restore();
    } else g.drawImage(bm, sx, (f.row + c1) * k, w * k, (c3 - c1) * k, (c0 - 0.5) * s, (c1 - 1) * s, w * s, (c3 - c1) * s);
  }
  // tail: the strip laid along a curve through its joints, in a few pieces, thinner to the tip; never under the ground
  tail(f, angles) {
    const g = this.g, s = this.size, t = this.spec.tail, bm = this.atlas.bitmap, k = this.atlas.scale;
    const n = angles.length, seg = t.length * s / n, thick = t.thickness * s, floor = f.ground ? -thick * 0.42 : Infinity;
    const pts = [[(f.tailRoot[0] - 0.5) * s, (f.tailRoot[1] - 1) * s]];
    for (let i = 0; i < n; i++) { const [x, y] = pts[i]; pts.push([x + Math.cos(angles[i]) * seg, Math.min(floor, y + Math.sin(angles[i]) * seg)]); }
    const curve = PetRender.curve(pts, Math.min(6, n + 1)), [sx, sy, sw, sh] = t.strip, m = curve.length - 1;
    for (let i = 0; i < m; i++) {
      const [x0, y0] = curve[i], [x1, y1] = curve[i + 1], len = Math.hypot(x1 - x0, y1 - y0), a = Math.atan2(y1 - y0, x1 - x0), u = i / m, h = thick * (1 - 0.45 * u);
      const piece = sw / m, more = i < m - 1 ? piece * 0.15 : 0;
      g.save(); g.translate(x0, y0); g.rotate(a);
      g.drawImage(bm, (sx + i * piece) * k, sy * k, (piece + more) * k, sh * k, 0, -h / 2, len * (1 + (more ? 0.15 : 0)), h);
      g.restore();
    }
  }
  // curve: n+1 points along the smooth curve (quadratic pieces between the joints' middles) through pts
  static curve(pts, n) {
    const segs = [];
    for (let i = 1; i < pts.length - 1; i++) {
      const a = i === 1 ? pts[0] : mid(pts[i - 1], pts[i]), c = pts[i], b = i === pts.length - 2 ? pts[i + 1] : mid(pts[i], pts[i + 1]);
      segs.push([a, c, b]);
    }
    if (!segs.length) return pts;
    const out = [];
    for (let j = 0; j <= n; j++) {
      const v = j / n * segs.length, i = Math.min(segs.length - 1, Math.floor(v)), t = v - i, [a, c, b] = segs[i];
      out.push([(1 - t) ** 2 * a[0] + 2 * (1 - t) * t * c[0] + t * t * b[0], (1 - t) ** 2 * a[1] + 2 * (1 - t) * t * c[1] + t * t * b[1]]);
    }
    return out;
  }
  remove() { this.el.remove(); }
}
const mid = (a, b) => [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2];
self.PetRender = PetRender;
})();
