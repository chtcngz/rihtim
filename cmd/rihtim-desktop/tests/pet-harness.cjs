// The mascot's tests' own world: its files run in a vm, seeded chance, a mind on surfaces of the test's own, and a page
// (pet-loop, pet-render, pet-world) whose frames, timeouts and layout reads the test counts. Used by pet.test.cjs and
// pet-stress.test.cjs; not a test of its own.
"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const read = (f) => readFileSync(path.join(__dirname, "../frontend", f), "utf8");
const pet = path.join(__dirname, "../../../internal/pet");
const json = (f) => JSON.parse(readFileSync(path.join(pet, f), "utf8"));
const MASCOTS = json("assets/mascots.json").mascots.map((m) => ({ ...m, sprites: json(m.sprites_manifest) }));
const SETTINGS = json("testdata/pet_config.example.json");
SETTINGS.size_px = 48;
Object.assign(SETTINGS.movement, { wander_enabled: true, follow_mouse_enabled: true });
const settings = (...changes) => { const s = structuredClone(SETTINGS); for (const [p, v] of changes) { const at = p.split("."), k = at.pop(); at.reduce((o, n) => o[n], s)[k] = v; } return s; };
const PLAYFUL = [["movement.min_idle_sec", 1], ["movement.max_idle_sec", 2], ["movement.jump_interval_min_sec", 1], ["movement.jump_interval_max_sec", 3]];
const PURE = ["pet-atlas-spec.js", "pet-physics.js", "pet-motion.js", "pet-fsm.js"];
const ALL = [...PURE, "pet-atlas.js", "pet-render.js", "stand.js", "pet-world.js", "pet-loop.js"];

// seeded chance, so that a failure is the same at every run
function seeded(seed = 1) { let s = seed >>> 0; return () => { s = (s * 1664525 + 1013904223) >>> 0; return s / 4294967296; }; }
function load(files = PURE, more = {}) {
  const ctx = vm.createContext({ console, Math, structuredClone, URL, ...more });
  ctx.self = ctx;
  for (const f of files) vm.runInContext(f === "stand.js" ? readFileSync(path.join(pet, f), "utf8") : read(f), ctx, { filename: f });
  return ctx;
}
const C = load();
const SPECS = MASCOTS.map((m) => C.PetSpec.parse(m.sprites));

const W = 1200, H = 800, TOP = 40;
const WORLD = { safe: { top: TOP, left: 0, right: W, bottom: H }, mode: "app", surfaces: [["floor", 0, W, H, "floor"], ["a", 300, 700, 600], ["b", 600, 1100, 470], ["c", 100, 420, 700], ["d", 0, 260, 330]].map(([id, x0, x1, y, kind = "ledge"]) => ({ id, x0, x1, y, kind })) };
const FLOOR = { ...WORLD, surfaces: [WORLD.surfaces[0]] };
function mind({ mascot = 0, prefs = settings(), world = WORLD, seed = 7 } = {}) {
  const m = new C.PetFSM.PetMind({ spec: SPECS[mascot], prefs, rand: seeded(seed) });
  m.setWorld(structuredClone(world));
  const w = { m, t: 0 };
  w.run = (s, each) => { for (let i = 0; i < s * 60; i++) { w.t += 1 / 60; m.tick(w.t); if (each && each()) return true; } return false; };
  // standing on a surface, sitting
  w.on = (id, x) => { m.come(1); const s = m.surface(id) || m.floor(); m.p.surfaceId = s.id; m.p.y = s.y; m.p.x = m.hold(x ?? (s.x0 + s.x1) / 2, s); m.transition({ name: "sit" }, true); return m; };
  return w;
}
const headOK = (m) => m.p.y - m.b.h >= TOP - 0.01;

// ---- a page of the test's own ----
function page({ w = W, h = H, explorer = false, frames = [] } = {}) {
  const t = { real: 0, rafs: new Map(), timeouts: new Map(), n: 0, styles: [], reads: 0, listeners: {}, posted: [] };
  const list = (o) => { const l = {}; o.addEventListener = (n, f) => { (l[n] ||= new Set()).add(f); }; o.removeEventListener = (n, f) => l[n]?.delete(f); o.fire = (n, e = {}) => { for (const f of [...(l[n] || [])]) f(e); }; o.l = l; return o; };
  const ctx2d = () => ({ calls: [], setTransform() {}, transform() {}, clearRect() { this.calls = []; }, drawImage(...a) { this.calls.push(a); }, save() {}, restore() {}, translate() {}, rotate() {} });
  const el = (tag) => list({ tag, className: "", children: [], style: new Proxy({}, { set(o, k, v) { o[k] = v; if (k === "transform") t.styles.push(v); else if (o.__painting) t.styles.push(k); return true; } }), classList: { set: new Set(), toggle(n, y) { y ? this.set.add(n) : this.set.delete(n); }, add(n) { this.set.add(n); }, remove(n) { this.set.delete(n); }, contains(n) { return this.set.has(n); } },
    setAttribute() {}, append(c) { this.children.push(c); }, remove() { this.removed = true; }, getContext() { return (this.g ||= ctx2d()); }, getBoundingClientRect() { t.reads++; return this.rect || { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; }, closest: () => null, matches: () => false });
  const body = el("body"), titlebar = el("header"); titlebar.rect = { left: 0, top: 0, right: w, bottom: TOP, width: w, height: TOP };
  const xp = el("div"); if (!explorer) xp.classList.add("hidden");
  const bar = el("div"); bar.rect = { left: 260, right: w, top: TOP, bottom: TOP + 48, width: w - 260, height: 48 };
  const iframes = frames.map((f) => Object.assign(el("iframe"), { src: "http://127.0.0.1:5000/x/", contentWindow: { postMessage: (m, o) => t.posted.push([m, o]) }, rect: f }));
  const doc = list({ hidden: false, body, documentElement: el("html"), activeElement: body, hasFocus: () => t.focus ?? true, createElement: el,
    getElementById: (id) => ({ titlebar, explorer: xp }[id] || null), querySelector: (s) => (s === "#explorer .xp-bar" ? (explorer ? bar : null) : null),
    querySelectorAll: (s) => (s.includes("iframe[data-xp-frame]") ? iframes : []) });
  const win = list({ innerWidth: w, innerHeight: h, devicePixelRatio: 1, document: doc, performance: { now: () => t.real },
    requestAnimationFrame: (f) => { t.rafAsked = (t.rafAsked || 0) + 1; t.rafs.set(++t.n, f); return t.n; }, cancelAnimationFrame: (i) => t.rafs.delete(i),
    setTimeout: (f, ms) => { t.timeouts.set(++t.n, { f, at: t.real + ms }); return t.n; }, clearTimeout: (i) => t.timeouts.delete(i),
    Image: class { set src(v) { t.src = v; this.onload(); } }, createImageBitmap: async () => ({ close() { t.closed = (t.closed || 0) + 1; } }) });
  const ctx = load(ALL, { performance: win.performance, document: doc });
  Object.assign(ctx, { innerWidth: w, innerHeight: h });
  // time: frames 60 a second on the screen's beat (a frame asked for comes at the next one), timeouts when they
  // are due; the clock jumps over the quiet
  const VSYNC = 1000 / 60;
  t.go = (s) => {
    const end = t.real + s * 1000;
    while (t.real < end) {
      const next = Math.min(t.rafs.size ? (Math.floor(t.real / VSYNC + 1e-9) + 1) * VSYNC : Infinity, ...[...t.timeouts.values()].map((q) => q.at));
      if (!Number.isFinite(next) || next > end + 1e-6) { t.real = end; break; }
      t.real = Math.max(t.real, next);
      if (t.rafs.size && next === t.real && t.rafs.size) { const r = [...t.rafs]; t.rafs.clear(); for (const [, f] of r) f(t.real); }
      for (const [id, q] of [...t.timeouts]) if (q.at <= t.real) { t.timeouts.delete(id); q.f(); }
    }
  };
  t.pending = () => t.rafs.size + t.timeouts.size;
  return { t, ctx, doc, win, xp, iframes };
}
function petOn(o = {}) {
  const pg = page(o), world = new pg.ctx.PetWorld({ doc: pg.doc, win: pg.win, clock: () => pg.t.real / 1000 });
  const prefs = settings(...(o.prefs || []));
  const p = new pg.ctx.Pet({ prefs, mascot: MASCOTS[0], doc: pg.doc, win: pg.win, world, rand: seeded(o.seed ?? 5) });
  world.onChange = () => p.loop.poke(); world.onActive = (on) => { p.mind.setActive(on); p.loop.poke(); };
  return { ...pg, p };
}



// ---- pet.js with a Pet of the test's own: what it was told to do, its timers, its listeners ----
function glue(saved) {
  const did = [], listeners = [];
  const win = { addEventListener: (n) => listeners.push(n), removeEventListener: (n) => listeners.splice(listeners.indexOf(n), 1) };
  const w = { t: 1e5, timers: new Map(), n: 0, handlers: {}, kept: [], soon: null };
  const el = () => ({ dataset: {}, style: {}, remove() {}, setAttribute() {}, addEventListener(n, f) { (this.on ||= {})[n] = f; } });
  win.go = { main: { App: { SetPet: async (p) => { w.kept.push(structuredClone(p)); } } } };
  const ctx = vm.createContext({ console, structuredClone, RIHTIM_PETS: { settings: settings(), mascots: MASCOTS }, RIHTIM_SAVED: { pet: saved }, matchMedia: () => ({ matches: false }), performance: { now: () => w.t }, __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), esc: String, LANG: "tr", paintPrefs() {},
    window: win, state: { tasks: [] }, innerWidth: W, setTimeout: (f, ms) => { if (ms === 300) { f(); return 0; } w.timers.set(++w.n, { f, at: w.t + ms }); return w.n; }, clearTimeout: (i) => w.timers.delete(i),
    document: { hidden: false, hasFocus: () => true, querySelector: () => null, getElementById: el, addEventListener: (n, f) => { w.handlers[n] = f; }, removeEventListener() {}, createElement: el, body: { append() {}, classList: { add() {}, remove() {}, toggle() {} } } },
    Pet: class { constructor(o) { this.box = el(); this.mascot = o.mascot; this.here = false; } set(p, m) { this.mascot = m; did.push("set " + m.id); } room() { return true; } active() { return true; } come() { this.here = true; did.push("come"); } leave() { this.here = false; did.push("leave"); this.onGone(); } end() { did.push("end"); } moved() {} grab() { did.push("grab"); } drag() {} drop() { did.push("drop"); } do(n) { did.push(n); return true; } soon(ms, f) { w.soon = f ? { at: w.t + ms, f } : null; } passWheel() {} yieldTo() {} } });
  vm.runInContext(read("pet.js") + "\nObject.assign(this, { PET, petApply, petDown, petMove, petUp, petNews, petStatus, petCardHTML, petBridged });", ctx);
  w.secs = (s) => { for (let i = 0; i < s * 4; i++) { w.t += 250; for (const [id, q] of [...w.timers]) if (q.at <= w.t) { w.timers.delete(id); q.f(); } if (w.soon && w.soon.at <= w.t) { const f = w.soon.f; w.soon = null; f(); } } };
  return Object.assign(w, { ctx, did, listeners });
}
const ev = (x, y, more) => ({ button: 0, buttons: 1, clientX: x, clientY: y, preventDefault() {}, target: { setPointerCapture() {} }, ...more });

module.exports = { test, assert, read, vm, MASCOTS, SETTINGS, settings, PLAYFUL, PURE, ALL, seeded, load, C, SPECS, W, H, TOP, WORLD, FLOOR, mind, headOK, page, petOn, glue, ev };
