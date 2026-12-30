// The mascot's sheet in memory: loaded once, made as large as it is drawn (its size × the screen's pixels) once and
// not at every frame, and only the shown mascot's: the other's is let go. Made anew when the screen's pixel ratio
// changes (another monitor) or its size does.
"use strict";

(() => {
class PetAtlas {
  // win: the window (devicePixelRatio, matchMedia, createImageBitmap, Image); onReady: the new sheet can be drawn
  constructor({ win = self, base = "pet/", onReady } = {}) {
    this.win = win; this.base = base; this.onReady = onReady; this.bitmap = null; this.scale = 1; this.dpr = 1; this.key = ""; this.bytes = 0; this.mq = null;
  }
  // load: the sheet of that mascot for that size; the one drawn so far stays until the new one is ready
  load(mascot, spec, size) {
    const dpr = this.win.devicePixelRatio || 1, scale = Math.min(1, size * dpr / spec.cell), key = `${mascot.id}@${scale.toFixed(4)}`;
    this.watchDpr(dpr);
    if (key === this.key) return;
    this.key = key; this.wantDpr = dpr;
    const img = new this.win.Image(), src = this.base + mascot.atlas;
    const done = (bitmap) => {
      if (this.key !== key) { bitmap?.close?.(); return; }
      const old = this.bitmap; this.bitmap = bitmap; this.scale = scale; this.dpr = dpr; this.spec = spec; this.mascot = mascot.id;
      this.bytes = bitmap ? Math.round(spec.columns * spec.cell * scale) * Math.round(spec.rows * spec.cell * scale) * 4 : 0;
      if (old && old !== bitmap) old.close?.();
      this.onReady?.();
    };
    img.onload = () => {
      const w = Math.max(1, Math.round(spec.columns * spec.cell * scale)), h = Math.max(1, Math.round(spec.rows * spec.cell * scale));
      if (typeof this.win.createImageBitmap === "function") this.win.createImageBitmap(img, scale < 1 ? { resizeWidth: w, resizeHeight: h, resizeQuality: "high" } : {}).then(done, () => done(this.canvas(img, w, h)));
      else done(this.canvas(img, w, h));
    };
    img.onerror = () => { if (this.key === key) this.key = ""; };
    img.src = src;
  }
  // canvas: the same, where createImageBitmap is not there
  canvas(img, w, h) {
    const c = this.win.document.createElement("canvas"); c.width = w; c.height = h;
    const g = c.getContext("2d"); g.imageSmoothingQuality = "high"; g.drawImage(img, 0, 0, w, h); return c;
  }
  // watchDpr: one listener for the present ratio, put anew at every change
  watchDpr(dpr) {
    if (!this.win.matchMedia || this.mqDpr === dpr) return;
    this.mq?.removeEventListener?.("change", this.mqOn);
    this.mqDpr = dpr; this.mq = this.win.matchMedia(`(resolution: ${dpr}dppx)`);
    this.mqOn = () => { const idle = this.win.requestIdleCallback || ((f) => f()); idle(() => this.onDpr?.(), { timeout: 500 }); };
    this.mq.addEventListener?.("change", this.mqOn);
  }
  close() { this.mq?.removeEventListener?.("change", this.mqOn); this.mq = null; this.mqDpr = 0; this.bitmap?.close?.(); this.bitmap = null; this.key = ""; this.bytes = 0; }
}
self.PetAtlas = PetAtlas;
})();
