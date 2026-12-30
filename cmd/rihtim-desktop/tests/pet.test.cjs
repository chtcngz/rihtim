// Run with node --test cmd/rihtim-desktop/tests/pet.test.cjs
// The mascot on the window, part by part (pet-atlas-spec → pet-physics → pet-motion → pet-fsm → pet-atlas →
// pet-render → pet-world → pet-loop → pet.js): its feet stay on what they stand on and its head under the title
// bar, a paw on the ground stays where it is, it never stays in a state for ever, it sleeps and costs nothing then,
// it keeps to datacc's panel, and pet.js keeps its settings and its news. The clock is the test's own.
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
const ALL = [...PURE, "pet-atlas.js", "pet-render.js", "pet-world.js", "pet-loop.js"];

// seeded chance, so that a failure is the same at every run
function seeded(seed = 1) { let s = seed >>> 0; return () => { s = (s * 1664525 + 1013904223) >>> 0; return s / 4294967296; }; }
function load(files = PURE, more = {}) {
  const ctx = vm.createContext({ console, Math, structuredClone, URL, ...more });
  ctx.self = ctx;
  for (const f of files) vm.runInContext(read(f), ctx, { filename: f });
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

// ---- pet-atlas-spec ----
test("both manifests are whole: every frame an animation names is there, tails are baked or procedural", () => {
  for (const m of MASCOTS) assert.deepEqual([...C.PetSpec.validate(m.sprites)], [], m.id);
  for (const s of SPECS) {
    assert.equal(s.walk.length, 32);
    for (const id of ["sleep_0", "dragged_0", "celebrate_0", "curl_1"]) assert.equal(s.frames.get(id).tail, "baked", id);
    assert.equal(s.frames.get("walk_3").tail, "procedural");
    for (let k = 1; k < 32; k++) assert.ok(s.walkPos[k] > s.walkPos[k - 1], "the body goes on at every frame of the walk");
    assert.ok(Math.abs(s.stride / s.body.length - 0.95) < 0.05, `a stride is its body's length: ${s.stride / s.body.length}`);
  }
  const broken = structuredClone(MASCOTS[0].sprites); broken.frames = broken.frames.filter((f) => f.id !== "crouch_0"); broken.frames[0].tail = "wavy";
  const errs = [...C.PetSpec.validate(broken)];
  assert.ok(errs.some((e) => /crouch_0/.test(e)) && errs.some((e) => /tail wavy/.test(e)), errs.join());
  assert.throws(() => C.PetSpec.parse({ frames: [] }));
});

test("a v3 manifest is read too, and a frame a sheet lacks is shown by the one standing in for it", () => {
  const v3 = structuredClone(MASCOTS[0].sprites); v3.version = "3.0.0";
  v3.frames = v3.frames.filter((f) => !["land_squash_0", "peek_0", "peek_1", "blink_0"].includes(f.id)).map(({ foot, tail, head, contact, anchor, crop, ...f }) => f);
  delete v3.hitbox.w; delete v3.body;
  const s = C.PetSpec.parse(v3);
  assert.equal(C.PetSpec.frame(s, "land_squash_0").id, "crouch_0");
  assert.equal(C.PetSpec.frame(s, "peek_1").id, "crouch_0");
  assert.equal(s.anims.land.frames[0], "crouch_0");
  assert.equal(s.frames.get("sleep_0").tail, "baked");
  assert.ok(s.hitbox.w > 0.5 && s.body.length > 0);
});

// ---- pet-physics ----
test("a jump's arc never takes its head over the title bar nor its body past a wall, and lands where it aims", () => {
  const P = C.PetPhysics, r = seeded(3);
  for (let i = 0; i < 3000; i++) {
    const size = [32, 48, 72, 96][i % 4], safe = { top: 30 + r() * 60, left: 0, right: 300 + r() * 1200, bottom: 0 };
    safe.bottom = safe.top + size * 1.5 + r() * 700;
    const b = P.bounds(safe, size, { hw: 0.33, h: 0.95 }), y0 = b.minY + r() * (b.maxY - b.minY), x0 = b.minX + r() * (b.maxX - b.minX);
    const y1 = b.minY + r() * (b.maxY - b.minY), x1 = -200 + r() * (safe.right + 400);
    const a = P.solveArc({ x0, y0, x1, y1, arc: r() * 400, b, wallMargin: size * 0.25 });
    assert.ok(a, "reachable");
    assert.ok(a.apexY >= b.minY + 2 - 1e-6 || a.apexY >= Math.min(y0, y1) - 1e-6);
    for (let t = 0; t <= a.T + 1e-9; t += a.T / 40) { const p = P.arcAt(a, t); assert.ok(p.y >= b.minY - 1e-6, `head over the top at ${t}: ${p.y} < ${b.minY}`); assert.ok(p.x >= b.minX - 1e-6 && p.x <= b.maxX + 1e-6, "past a wall"); }
    const end = P.arcAt(a, a.T); assert.ok(Math.abs(end.x - a.x1) < 0.5 && Math.abs(end.y - y1) < 0.5);
    if (a.g > P.G_MIN && a.g < P.G_MAX) assert.ok(a.T >= 0.35 - 1e-9 && a.T <= 0.55 + 1e-9, `T ${a.T}`);
    // and under the arc's math, the end it was asked for (the old jump went 42 px over the top)
    const p = P.arcAt(a, a.T / 2 * (a.vy < 0 ? 1 : 0)); assert.ok(p.y >= b.minY - 1e-6);
  }
  const b = P.bounds({ top: 40, left: 0, right: 800, bottom: 600 }, 96, { hw: 0.33, h: 0.95 });
  assert.equal(P.solveArc({ x0: 400, y0: 600, x1: 400, y1: 60, arc: 50, b }), null, "a target the head cannot be under is no target");
});

test("on a narrow surface it walks to both ends; one narrower than its feet is no ground, it is never put in its middle", () => {
  const P = C.PetPhysics, b = P.bounds({ top: 0, left: 0, right: 1000, bottom: 800 }, 48), s = { x0: 400, x1: 460, y: 500 };
  assert.equal(P.clampX(0, s, b, 6), 406); assert.equal(P.clampX(1e6, s, b, 6), 454);
  assert.equal(P.clampX(430, { x0: 400, x1: 408, y: 500 }, b, 6), null);
  assert.equal(P.clampX(-50, { x0: -100, x1: 2000, y: 500 }, b, 6), b.minX, "the window's wall");
});

test("dropped, it falls straight down (no slide), a wall takes its speed away, and it lands on the first surface under it", () => {
  const P = C.PetPhysics, b = P.bounds(WORLD.safe, 48), S = WORLD.surfaces;
  let f = { x: 650, y: 100, vx: 0, vy: 0, g: 1450 }, n = 0;
  while (!f.landed && n++ < 400) { const x = f.x; f = P.fallStep(f, 1 / 60, S, b); assert.equal(f.x, x); }
  assert.equal(f.landed.id, "b");
  f = { x: 1150, y: 100, vx: 300, vy: 0, g: 1450 };
  while (!f.landed) { f = P.fallStep(f, 1 / 60, S, b); if (!f.landed && f.x === b.maxX) assert.equal(f.vx, 0); }
  assert.equal(f.landed.id, "floor"); assert.ok(f.x <= b.maxX);
  const v = P.release([{ x: 0, y: 0, t: 0 }, { x: 100, y: 0, t: 50 }, { x: 900, y: 0, t: 60 }], 60);
  assert.equal(v.vx, 300, "at most 300 px/s to the side");
});

test("a mouse rushing by startles it once: not at one fast sample, not twice in six seconds, never in the air", () => {
  const s = C.PetPhysics.startle(), pet = { x: 500, y: 500, size: 48, prio: 1, asleep: false, air: false };
  let t = 0; const go = (x) => s.sample(x, 480, (t += 20), pet);
  go(400); assert.equal(go(450), false, "one fast sample");
  assert.equal(go(500), true);
  go(400); go(450); assert.equal(go(500), false, "within six seconds");
  t += 7000; go(400); go(450);
  assert.equal(s.sample(500, 480, (t += 20), { ...pet, air: true }), false, "in the air");
});

// ---- pet-motion ----
test("walking, a planted paw stays within 2 device px whatever the speed, size and screen; the frame comes from the way made", () => {
  const M = C.PetMotion;
  for (const [i, spec] of SPECS.entries()) for (const size of [32, 48, 96]) for (const dpr of [1, 1.25, 1.5, 2]) for (const v of [0.5, 1, 3]) for (const dir of [1, -1]) {
    const stride = M.strideOf(spec, size); let worst = 0, last = null, frames = 0;
    for (let s = 0; s < stride * 2; s += stride / 32 / 3 * v) {
      const w = M.walkPose(spec, size, s, dir, 100), f = spec.frames.get(w.id), drawX = Math.round(w.drawX * dpr) / dpr;
      const paws = f.contact.map((c) => ({ c, x: drawX + dir * (c - 0.5) * size })), step = spec.stride / 32;
      if (last && last.k !== w.k) {
        frames++;
        // a paw down in both frames (the manifest's contact went back by about a step: it did not lift) is at the same place
        const held = paws.flatMap((p) => last.paws.filter((q) => q.c - p.c > -0.004 && q.c - p.c < step * 3).map((q) => Math.abs(p.x - q.x)));
        if (held.length) worst = Math.max(worst, Math.min(...held) * dpr);
      }
      last = { k: w.k, paws };
    }
    assert.ok(frames > 30, "every frame of the stride is shown");
    assert.ok(worst <= 2, `${MASCOTS[i].id} ${size} px, dpr ${dpr}, ${v}×: a paw slid ${worst} device px`);
  }
});

test("a stride takes 0.75–0.95 s, its body bobs 1–3 px with its feet on the line, its head a frame late against it", () => {
  const M = C.PetMotion, spec = SPECS[0];
  for (const size of [48, 96]) {
    const peak = Math.max(...Array.from({ length: 64 }, (_, i) => M.bob(i / 64, size)));
    assert.ok(peak >= 1 && peak <= 3, `${peak} px`);
    assert.ok(Math.abs(M.bob(0, size)) < 1e-9);
  }
  const best = (f) => { let at = 0, v = -1e9; for (let i = 0; i < 64; i++) if (f(i / 64) > v) { v = f(i / 64); at = i; } return at; };
  const lag = best((p) => M.headBob(p, spec)) - best((p) => M.bob(p, 96));
  assert.ok(lag >= 1 && lag <= 4, `the head is ${lag}/64 late`);
  const r = seeded(5);
  for (let i = 0; i < 200; i++) { const c = M.between(r, M.R.cycle); assert.ok(c >= 0.75 && c <= 0.95); assert.ok(M.walkSpeed(spec, 96, c) > 40 && M.walkSpeed(spec, 96, c) < 65); }
});

test("it turns round by the frames between, never at once: side, three quarters, front, three quarters mirrored, side mirrored", () => {
  const M = C.PetMotion, seen = [];
  for (let t = 0; t < M.turnTime(); t += 0.01) { const f = M.turnAt(t); const k = f.id + (f.flipped ? "~" : ""); if (seen.at(-1) !== k) seen.push(k); }
  assert.deepEqual(seen, ["stand_0", "turn_0", "turn_1", "turn_0~", "stand_0~"]);
});

test("following, a mouse jittering over it never makes it turn to and fro", () => {
  const M = C.PetMotion, f = {}; let turns = 0, walks = 0, dir = 1;
  for (let t = 0; t < 10; t += 1 / 60) { const d = M.follow(f, 500 + Math.sin(t * 9) * 48 * 0.4, 500, dir, 48, t); if (d.turn) { turns++; dir = -dir; } if (d.walk) walks++; }
  assert.equal(turns + walks, 0);
  const g = {}; let started = false;
  for (let t = 0; t < 2; t += 1 / 60) started ||= M.follow(g, 600, 500, 1, 48, t).walk;
  assert.ok(started, "a mouse well beside it is followed");
});

test("its tail at rest is wholly still for 4–12 s, then swings slowly; walking it swings once a stride, the tip late", () => {
  const M = C.PetMotion, r = seeded(9), f = SPECS[0].frames.get("idle_sit_0");
  for (let n = 0; n < 50; n++) {
    const tail = new M.Tail(r); tail.set("rest", 0);
    const first = JSON.stringify(M.tailAngles(tail, f, 0, 0, 5)); let t = 0;
    while (JSON.stringify(M.tailAngles(tail, f, t, 0, 5)) === first && t < 20) t += 0.05;
    assert.ok(t >= 4 - 0.05 && t <= 12.05, `still for ${t} s`);
    assert.ok(tail.stillUntil(0) >= 4);
  }
  const tail = new M.Tail(r); tail.set("gait", 0); tail.cycle = 0.85;
  const at = (p) => M.tailAngles(tail, SPECS[0].frames.get("walk_3"), 0, p, 5);
  const root = (p) => at(p)[0], tip = (p) => at(p)[4], peak = (g) => { let b = 0, v = -1e9; for (let i = 0; i < 100; i++) if (g(i / 100) > v) { v = g(i / 100); b = i; } return b; };
  const late = (peak(tip) - peak(root) + 100) % 100 / 100 * 0.85;
  assert.ok(late >= 0.17 && late <= 0.26, `the tip is ${late} s behind the root`);
  assert.equal(M.tailAngles(tail, SPECS[0].frames.get("sleep_0"), 0, 0, 5), null, "a baked tail is not drawn again");
});

test("washing and pouncing take the times they should, at every chance", () => {
  const M = C.PetMotion;
  for (let seed = 1; seed <= 1000; seed++) {
    const r = seeded(seed), g = M.groom(r), p = M.pounce(r);
    assert.ok(g.licks >= 3 && g.licks <= 6 && g.rubs >= 2 && g.rubs <= 4 && g.rate >= 2 && g.rate <= 2.8);
    const rub = g.frames.filter((f) => f.id === "rub_0")[0].d * 4; assert.ok(rub >= 0.45 && rub <= 0.65);
    const pause = g.frames.find((f, i) => f.id === "lick_0" && i > 0).d; assert.ok(pause >= 0.2 && pause <= 0.4);
    assert.ok(p.focus >= 0.25 && p.focus <= 0.45 && p.crouch >= 0.2 && p.crouch <= 0.3 && p.wiggles >= 2 && p.wiggles <= 4 && p.hz >= 5 && p.hz <= 7);
    assert.ok(p.air >= 0.35 && p.air <= 0.55 && p.land >= 0.1 && p.land <= 0.15 && p.settle >= 0.2 && p.settle <= 0.35);
  }
});

// ---- pet-fsm ----
test("priorities: carried beats all, nothing breaks into the air but the hand, it sleeps only by curling up first", () => {
  const ok = (a, phase, b) => C.PetFSM.allowed({ name: a, phase }, { name: b });
  const cases = [
    ["sit", "", "drag", true], ["walk", "go", "startled", true], ["pounce", "air", "startled", false], ["pounce", "focus", "startled", true],
    ["fall", "air", "drag", true], ["fall", "air", "walk", false], ["groom", "", "pounce", false], ["sit", "", "pounce", true],
    ["sit", "", "sleep", false], ["sleep", "", "pounce", false], ["sleep", "", "alarm", true], ["sleep", "", "celebrate", false],
    ["groom", "", "walk", false], ["groom", "", "celebrate", true], ["celebrate", "", "wave", true], ["walk", "go", "sit", true],
    ["drag", "", "startled", false], ["startled", "", "pounce", false], ["walk", "go", "peek", true], ["wave", "", "pounce", false],
  ];
  for (const [a, phase, b, want] of cases) assert.equal(ok(a, phase, b), want, `${a}:${phase} → ${b}`);
});

test("no state lasts past its watchdog: one held up comes back to sitting, or falls when it was in the air", () => {
  for (const name of ["startled", "groom", "celebrate", "walk", "pounce", "peek", "turn", "leap", "drag"]) {
    const w = mind(), m = w.on("floor", 500);
    m.transition({ name, to: m.p.x + 300, intent: "wander", x1: m.p.x, arc: 40, px: 500, py: 700 }, true);
    if (name === "pounce" || name === "leap") m.state.phase = "air", m.state.data.arc = C.PetPhysics.solveArc({ x0: 500, y0: H, x1: 520, y1: H, arc: 30, b: m.b });
    m[name] = () => {}; // held up: it never moves on by itself
    w.run(Math.min(C.PetFSM.WATCHDOG[name], 130) + 0.2);
    assert.notEqual(m.state.name, name, `${name} is held up`);
    assert.equal(m.state.name, name === "pounce" || name === "leap" ? "fall" : m.state.name);
    assert.equal(m.trips, 1, name);
  }
});

test("for ten minutes its feet are on a surface and its head under the title bar, with both mascots and every temper", () => {
  for (const mascot of [0, 1]) for (const prefs of [settings(), settings(...PLAYFUL), settings(...PLAYFUL, ["size_px", 96])]) {
    const w = mind({ mascot, prefs }), m = w.m, seen = new Set();
    m.come(1);
    w.run(600, () => {
      seen.add(m.state.name);
      assert.ok(Number.isFinite(m.p.x) && Number.isFinite(m.p.y));
      if (m.state.data.off) return;
      assert.ok(headOK(m), `${m.state.name}: head at ${m.p.y - m.b.h}`);
      assert.ok(m.p.x >= m.b.minX - 0.01 && m.p.x <= m.b.maxX + 0.01, `${m.state.name} past a wall at ${m.p.x}`);
      if (m.air || m.held) return;
      const s = m.surface(); assert.ok(s, `${m.state.name}:${m.state.phase} on no surface`);
      assert.equal(m.p.y, s.y, `${m.state.name}: not on its surface`);
      assert.ok(m.p.x >= s.x0 - 0.01 && m.p.x <= s.x1 + 0.01);
    });
    for (const a of ["sit", "walk"]) assert.ok(seen.has(a), `never ${a}`);
    if (prefs.movement.max_idle_sec === 2) assert.ok(seen.has("leap"), [...seen].join());
    assert.equal(m.trips, 0, "a watchdog had to step in");
  }
});

test("held over it, the mouse is pounced at; its paws come near, its head never over the title bar", () => {
  for (const size of [48, 96]) for (const off of [0, 60, -80]) {
    const w = mind({ prefs: settings(["size_px", size]), world: FLOOR }), m = w.on("floor", 600), mx = 600 + off, my = H - size * 2.2;
    let pounces = 0, best = 1e9, was = "";
    w.run(10, () => {
      m.moved(mx + Math.sin(w.t * 5) * 4, my, w.t);
      if (m.state.name === "pounce" && was !== "pounce") pounces++; was = m.state.name;
      if (m.air) best = Math.min(best, Math.hypot(m.p.x + m.p.dir * size * 0.3 - mx, m.p.y - size * 0.8 - my));
      assert.ok(headOK(m));
    });
    assert.ok(pounces >= 2, `${size} px ${off}: ${pounces} pounces`);
    assert.ok(best < size * 0.8, `${size} px ${off}: its paws ${best} px from the mouse`);
  }
  const top = mind({ prefs: settings(["size_px", 96]), world: FLOOR }), t = top.on("floor", 600);
  top.run(10, () => { t.moved(610, TOP + 4, top.t); assert.ok(headOK(t), `the mouse under the title bar: head at ${t.p.y - t.b.h}`); });
});

test("a mouse at the window's wall: it jumps straight up, not into the wall", () => {
  const w = mind({ prefs: settings(["size_px", 96]), world: FLOOR }), m = w.on("floor", 1150);
  w.run(8, () => { m.moved(W - 2, H - 96 * 2, w.t); assert.ok(m.p.x <= m.b.maxX + 0.01); });
});

test("carried out of the window and let go there, it lands inside, on the first surface under it", () => {
  const w = mind(), m = w.on("floor", 500);
  m.grab(500, 700);
  for (let i = 0; i < 40; i++) { m.dragTo(500 + i * 40, 650 - i * 20, w.t * 1000); w.run(1 / 60); assert.ok(m.p.x <= m.b.maxX && m.p.y - m.b.h >= TOP - 0.01, "carried past the window's side"); }
  assert.equal(m.state.name, "drag");
  m.drop(w.t * 1000);
  assert.ok(w.run(4, () => m.state.name === "sit"), m.state.name);
  assert.ok(m.p.x <= m.b.maxX && m.surface());
});

test("datacc opens over the page: its surface goes away, it falls and lands, and stays", () => {
  const w = mind(), m = w.on("a", 500);
  m.setWorld({ ...structuredClone(WORLD), mode: "datacc", surfaces: [WORLD.surfaces[0], { id: "xpbar", x0: 260, x1: W, y: 96, kind: "ledge" }] });
  assert.equal(m.state.name, "fall");
  assert.ok(w.run(3, () => m.state.name === "sit"));
  assert.equal(m.p.surfaceId, "floor"); assert.ok(m.here);
});

test("the window made smaller under it: on the ground at once, in the air on a new arc, never outside", () => {
  const w = mind({ prefs: settings(["size_px", 96]) }), m = w.on("b", 1000);
  const small = { ...structuredClone(WORLD), safe: { ...WORLD.safe, right: 700, bottom: 650 }, surfaces: [{ id: "floor", x0: 0, x1: 700, y: 650, kind: "floor" }, ...WORLD.surfaces.slice(1, 4)] };
  m.setWorld(small);
  assert.ok(m.p.x <= m.b.maxX);
  w.run(4, () => { assert.ok(m.p.x <= m.b.maxX + 0.01 && m.p.y <= 650 + 0.01 && headOK(m)); });
  m.transition({ name: "pounce", x1: m.p.x - 50, arc: 200 }, true);
  w.run(0.5 + 0.9, () => m.air);
  assert.ok(m.air);
  m.setWorld({ ...small, safe: { ...small.safe, right: 500 }, surfaces: [{ id: "floor", x0: 0, x1: 500, y: 650, kind: "floor" }] });
  w.run(3, () => { assert.ok(m.p.x <= m.b.maxX + 0.01 && headOK(m)); });
  assert.ok(!m.air && m.surface());
});

test("good news while it flies waits for it to land; asleep it wakes for a crash, not for good news", () => {
  const w = mind(), m = w.on("floor", 500);
  m.transition({ name: "pounce", x1: 560, arc: 80 }, true); w.run(3, () => m.air);
  assert.ok(m.air); assert.equal(m.request("cheer"), true);
  assert.ok(w.run(3, () => m.state.name === "celebrate"), "the news was lost");
  const s = mind(), n = s.on("floor", 500); n.transition({ name: "sleep" }, true);
  assert.equal(n.request("cheer"), false);
  assert.equal(n.request("alarm"), true); assert.equal(n.state.name, "alarm");
});

test("the window not the user's: after 2.5 s it curls up and sleeps, and nothing wakes it until the window is back", () => {
  const w = mind(), m = w.on("floor", 500), seen = [];
  m.setActive(false);
  w.run(2.4); assert.equal(m.state.name, "sit");
  w.run(10, () => { if (seen.at(-1) !== m.state.name) seen.push(m.state.name); });
  assert.deepEqual(seen, ["sit", "curl", "sleep"]);
  assert.equal(m.fps(), 0); assert.equal(m.nextDeadline() - m.now > 1, true, "breathing only");
  m.setActive(true); w.run(0.1);
  assert.notEqual(m.state.name, "sleep");
});

test("sent away it waves and walks out of the window, from the floor and from a surface that does not reach the side", () => {
  for (const id of ["floor", "a", "b"]) {
    const w = mind(), m = w.on(id), seen = new Set(); let gone = 0;
    m.onGone = () => gone++;
    m.leave();
    w.run(40, () => { seen.add(m.state.name); return !m.here; });
    assert.equal(gone, 1, `still here from ${id}: ${m.state.name}`);
    assert.ok(seen.has("wave"));
    assert.ok(m.come(-1)); assert.ok(m.p.x < 0, "it comes in from a side");
    assert.ok(w.run(30, () => !m.state.data.off));
  }
});

test("tired it yawns, curls up, sleeps for as long as set, and stretches as it wakes", () => {
  const w = mind({ prefs: settings(["behaviors.sleep_duration_min_sec", 25], ["behaviors.sleep_duration_max_sec", 25], ["behaviors.yawn_before_sleep", true]) }), m = w.on("floor", 500), seen = [];
  m.tired = 1e4; m.nextIdleAt = 0; m.nextStretchAt = 1e9; m.nextLickAt = 1e9; let slept = 0;
  w.run(60, () => { if (m.asleep) slept += 1 / 60; if (seen.at(-1) !== m.state.name) seen.push(m.state.name); return m.state.name === "stretch"; });
  assert.deepEqual(seen, ["yawn", "curl", "sleep", "stretch"]);
  assert.ok(Math.abs(slept - 25) < 0.5, `slept ${slept} s`);
});

test("now and then it washes, licking and rubbing its face; not when that is switched off; a build is watched", () => {
  const w = mind(), m = w.on("floor", 500), ids = new Set();
  w.run(400, () => { if (m.state.name === "groom") ids.add(m.p.frameId); });
  for (const id of ["lick_1", "lick_2", "lick_3", "rub_0", "rub_2"]) assert.ok(ids.has(id), `no ${id}`);
  const off = mind({ prefs: settings(["behaviors.stretch_enabled", false]) }), o = off.on("floor");
  off.run(300, () => { assert.ok(!["groom", "stretch"].includes(o.state.name)); });
  const b = mind(), c = b.on("floor", 600); c.work = () => ({ x: 100 });
  b.run(2); assert.equal(c.state.name, "watch"); assert.equal(c.p.dir, -1);
});

test("switched off, it neither walks nor jumps nor follows by itself", () => {
  const w = mind({ prefs: settings(...PLAYFUL, ["movement.wander_enabled", false], ["movement.jump_enabled", false], ["movement.follow_mouse_enabled", false]) }), m = w.on("floor", 500), x = m.p.x;
  w.run(120, () => { m.moved(560, H - 30, w.t); assert.ok(!m.air); });
  assert.equal(m.p.x, x);
});

test("a click beside it calls it over; over it, up on the surface there", () => {
  const w = mind(), m = w.on("floor", 300);
  assert.ok(m.called(500, H - 10)); assert.ok(w.run(8, () => m.state.name === "sit" && Math.abs(m.p.x - 500) < 48));
  const u = mind(), n = u.on("c", 300);
  assert.ok(n.called(500, 590));
  assert.ok(u.run(6, () => !n.air && n.p.surfaceId === "a"), `on ${n.p.surfaceId}`);
  assert.equal(mind({ prefs: settings(["movement.follow_mouse_enabled", false]) }).on("floor").called(700, 700), false);
});

test("fuzz: whatever comes in any order, it is in a known state, in the window, and on time", () => {
  const r = seeded(11), w = mind({ prefs: settings(...PLAYFUL) }), m = w.m, names = new Set(Object.keys(C.PetFSM.PRIO));
  m.come(1);
  for (let i = 0; i < 20000; i++) {
    const k = Math.floor(r() * 14);
    if (k === 0) m.moved(r() * W, TOP + r() * (H - TOP), w.t); else if (k === 1) m.called(r() * W, r() * H);
    else if (k === 2) m.request(["cheer", "alarm", "pet"][Math.floor(r() * 3)]); else if (k === 3) m.grab(r() * W, r() * H);
    else if (k === 4) m.dragTo(r() * W * 1.2 - 100, r() * H * 1.2 - 100, w.t * 1000); else if (k === 5) m.drop(w.t * 1000);
    else if (k === 6) m.setActive(r() < 0.7); else if (k === 7 && !m.here) m.come(); else if (k === 8 && r() < 0.05) m.leave();
    w.t += r() * 0.2; m.tick(w.t);
    assert.ok(names.has(m.state.name), m.state.name);
    assert.ok(m.nextDeadline() > m.now - 1e-9);
    if (m.here && !m.state.data.off) { assert.ok(m.p.x >= m.b.minX - 0.01 && m.p.x <= m.b.maxX + 0.01 && headOK(m), `${m.state.name} at ${m.p.x},${m.p.y}`); }
  }
});

// ---- pet-loop, pet-render, pet-world: a page of the test's own ----
function page({ w = W, h = H, explorer = false, frames = [] } = {}) {
  const t = { real: 0, rafs: new Map(), timeouts: new Map(), n: 0, styles: [], reads: 0, listeners: {}, posted: [] };
  const list = (o) => { const l = {}; o.addEventListener = (n, f) => { (l[n] ||= new Set()).add(f); }; o.removeEventListener = (n, f) => l[n]?.delete(f); o.fire = (n, e = {}) => { for (const f of [...(l[n] || [])]) f(e); }; o.l = l; return o; };
  const ctx2d = () => ({ calls: [], setTransform() {}, clearRect() { this.calls = []; }, drawImage(...a) { this.calls.push(a); }, save() {}, restore() {}, translate() {}, rotate() {} });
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
    requestAnimationFrame: (f) => { t.rafs.set(++t.n, f); return t.n; }, cancelAnimationFrame: (i) => t.rafs.delete(i),
    setTimeout: (f, ms) => { t.timeouts.set(++t.n, { f, at: t.real + ms }); return t.n; }, clearTimeout: (i) => t.timeouts.delete(i),
    Image: class { set src(v) { t.src = v; this.onload(); } }, createImageBitmap: async () => ({ close() { t.closed = (t.closed || 0) + 1; } }) });
  const ctx = load(ALL, { performance: win.performance, document: doc });
  Object.assign(ctx, { innerWidth: w, innerHeight: h });
  // time: frames 60 a second, timeouts when they are due; the clock jumps over the quiet
  t.go = (s) => {
    const end = t.real + s * 1000;
    while (t.real < end) {
      const next = Math.min(t.rafs.size ? t.real + 1000 / 60 : Infinity, ...[...t.timeouts.values()].map((q) => q.at));
      if (!Number.isFinite(next) || next > end) { t.real = end; break; }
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

test("one timer at most: walking it asks for frames, sitting still for one timeout, hidden for nothing, and its clock stops", async () => {
  for (let seed = 1; seed <= 30; seed++) await oneTimer(seed);
});
async function oneTimer(seed) {
  const { t, p, doc } = petOn({ seed, prefs: [["movement.follow_mouse_enabled", false]] });
  await new Promise((r) => setImmediate(r));
  p.come(); t.go(0.2); assert.ok(t.pending() <= 1);
  assert.equal(p.mind.state.name, "walk");
  let frames = 0; for (let i = 0; i < 60; i++) { if (t.rafs.size) frames++; assert.ok(t.pending() <= 1, "two timers"); t.go(1 / 60); }
  assert.ok(frames > 50, "walking without frames");
  const m = p.mind; m.transition({ name: "sit" }, true); m.nextIdleAt = Infinity; m.tail.set("walk", 0); m.tail.set("rest", m.now); t.go(0.1);
  assert.equal(t.rafs.size, 0, "frames asked for while it sits still"); assert.equal(t.timeouts.size, 1);
  const was = p.loop.now; doc.hidden = true; doc.fire("visibilitychange"); t.go(30);
  assert.equal(t.pending(), 0, "a timer while hidden"); assert.equal(p.loop.now, was, "the clock went on while hidden");
  doc.hidden = false; doc.fire("visibilitychange"); t.go(0.1); assert.ok(t.pending() === 1 && p.loop.now - was < 0.2);
  m.setActive(false); p.loop.poke(); t.go(10); assert.equal(m.state.name, "sleep"); assert.equal(t.rafs.size, 0);
}

test("drawn on one canvas: a few drawImage calls, nothing again for the same pose, only the transform is written", async () => {
  const { t, p } = petOn({ prefs: [["movement.follow_mouse_enabled", false]] });
  await new Promise((r) => setImmediate(r));
  p.come(); t.go(3);
  const g = p.render.g, m = p.mind; m.transition({ name: "walk", to: m.p.x + 300, intent: "wander" }, true); t.go(0.5);
  assert.ok(g.calls.length >= 2 && g.calls.length <= 8, `${g.calls.length} drawImage`);
  p.render.drawn = ""; const draws = p.render.draws; p.render.draw(m.p, null, 1); p.render.draw(m.p, null, 1);
  assert.equal(p.render.draws - draws, 1, "the same pose drawn twice");
  t.styles.length = 0; t.go(1); assert.ok(t.styles.length > 0 && t.styles.every((s) => /^translate3d\(/.test(s)), t.styles.slice(0, 3).join());
  assert.equal(p.el.style.width, p.render.W + "px");
});

test("no page layout is read while it moves: only pet-world's measure() reads it, and it is never asked point by point", async () => {
  for (const f of ["pet-render.js", "pet-loop.js", "pet-motion.js", "pet-fsm.js", "pet-physics.js", "pet-atlas-spec.js"]) assert.doesNotMatch(read(f), /getBoundingClientRect|offset(Width|Height|Left|Top)|client(Width|Height)|getComputedStyle|elementsFromPoint/, f);
  const w = read("pet-world.js"), body = w.slice(w.indexOf("  measure(now"), w.indexOf("  snapshot()"));
  assert.equal((w.match(/getBoundingClientRect/g) || []).length, (body.match(/getBoundingClientRect/g) || []).length);
  assert.doesNotMatch(read("pet-world.js") + read("pet.js"), /elementsFromPoint|getComputedStyle/);
  const { t, p } = petOn(); await new Promise((r) => setImmediate(r));
  p.come(); t.go(1); const reads = t.reads; t.go(20);
  assert.equal(t.reads, reads, "the layout read with nothing changed");
});

test("datacc: the frame's mouse comes in the window's coordinates, a stranger is not heard, a click into it keeps the window awake", async () => {
  const { t, p, win, iframes } = petOn({ explorer: true, frames: [{ left: 260, top: 88, right: W, bottom: H, width: W - 260, height: H - 88 }] });
  await new Promise((r) => setImmediate(r));
  const world = p.world, got = []; world.onInput = (i) => got.push(i);
  world.measure(); p.come(); t.go(0.1);
  assert.equal(world.snapshot().mode, "datacc");
  assert.ok(world.snapshot().surfaces.some((s) => s.y === 88), "the panel's bar is a surface");
  assert.ok(t.posted.some(([m]) => m.type === "rihtim-pet-on"), "the frame was not asked");
  const from = iframes[0].contentWindow, ORIGIN = "http://127.0.0.1:5000";
  assert.equal(world.message({ data: { type: "rihtim-pet", ev: "move", x: 10, y: 20 }, source: from, origin: ORIGIN }), true);
  assert.deepEqual(got.map((g) => ({ ...g })), [{ kind: "move", x: 270, y: 108 }]);
  assert.equal(world.message({ data: { type: "rihtim-pet", ev: "move", x: 1, y: 1 }, source: {}, origin: ORIGIN }), true); assert.equal(got.length, 1, "a stranger");
  assert.equal(world.message({ data: { type: "rihtim-pet", ev: "move", x: 1, y: 1 }, source: from, origin: "http://evil" }), true); assert.equal(got.length, 1);
  assert.equal(world.message({ data: { type: "rihtim-key" }, source: from, origin: ORIGIN }), false, "the keys' message is not the mascot's");
  // top.blur, then the frame's focus: the window is still the user's
  t.focus = false; win.fire("blur"); world.message({ data: { type: "rihtim-pet", ev: "focus" }, source: from, origin: ORIGIN }); t.go(5);
  assert.equal(world.active, true); assert.notEqual(p.mind.state.name, "curl");
  world.message({ data: { type: "rihtim-pet", ev: "blur" }, source: from, origin: ORIGIN }); t.go(4);
  assert.equal(world.active, false); assert.ok(["curl", "sleep"].includes(p.mind.state.name), p.mind.state.name);
});

test("the sheet is made as large as it is drawn, once, and only the shown mascot's is kept", async () => {
  const { t, p } = petOn(); await new Promise((r) => setImmediate(r));
  assert.ok(p.atlas.bitmap); assert.equal(p.atlas.scale, 48 / 192);
  p.set(settings(["selected_mascot", "kaptan_capa"]), MASCOTS[1]); await new Promise((r) => setImmediate(r));
  assert.equal(t.src, "pet/assets/kaptan_capa/atlas.webp"); assert.equal(t.closed, 1, "the other's sheet is kept");
  const key = p.atlas.key; p.set(settings(["selected_mascot", "kaptan_capa"]), MASCOTS[1]); assert.equal(p.atlas.key, key);
});

// ---- pet.js ----
function glue(saved) {
  const did = [], listeners = [];
  const win = { addEventListener: (n) => listeners.push(n), removeEventListener: (n) => listeners.splice(listeners.indexOf(n), 1) };
  const w = { t: 1e5, timers: new Map(), n: 0, handlers: {}, kept: [], soon: null };
  const el = () => ({ dataset: {}, style: {}, remove() {}, setAttribute() {}, addEventListener() {} });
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

test("it comes after ten quiet seconds, goes on a double click, and comes back after ten more; one timer, none while it is here", () => {
  const w = glue();
  w.ctx.petApply();
  assert.ok(w.timers.size <= 1);
  w.secs(7); w.ctx.petMove(ev(5, 5, { buttons: 0 }));
  w.secs(9);
  assert.deepEqual(w.did, [], "the mouse moved nine seconds ago");
  w.secs(2);
  assert.deepEqual(w.did, ["come"]);
  assert.equal(w.timers.size, 0, "no timer while it is here");
  for (let i = 0; i < 2; i++) { w.ctx.petDown(ev(50, 50)); w.ctx.petUp(); w.t += 120; }
  assert.deepEqual(w.did, ["come", "leave"]);
  w.secs(9); assert.equal(w.did.length, 2);
  w.secs(2); assert.deepEqual(w.did, ["come", "leave", "come"]);
  w.t += 30000; w.ctx.PET.pet.leave();
  w.secs(9); assert.equal(w.did.at(-1), "leave");
  w.secs(2); assert.equal(w.did.at(-1), "come");
  w.ctx.petBridged({ kind: "move", x: 1, y: 1 }); assert.equal(w.ctx.PET.lastUse, w.t, "the mouse in datacc counts as use");
});

test("a single click pets it once no double click came; told not to, a double click leaves it there and it does not come back", () => {
  const w = glue(settings(["interaction.reappear_on_idle_enabled", false], ["interaction.double_click_to_hide", false]));
  w.ctx.petApply();
  assert.deepEqual(w.did, ["come"]);
  for (let i = 0; i < 2; i++) { w.ctx.petDown(ev(50, 50)); w.ctx.petUp(); w.t += 120; }
  w.secs(1);
  assert.deepEqual(w.did, ["come", "pet"]);
  w.ctx.PET.pet.leave(); w.secs(60);
  assert.deepEqual(w.did, ["come", "pet", "leave"]);
});

test("switched off nothing of it runs", () => {
  const w = glue(settings(["enabled", false]));
  w.ctx.petApply();
  assert.equal(w.listeners.length + w.timers.size, 0);
  w.ctx.PET.prefs.enabled = true; w.ctx.petApply();
  assert.ok(w.listeners.length > 0 && w.timers.size === 1);
  w.ctx.PET.prefs.enabled = false; w.ctx.petApply();
  assert.equal(w.listeners.length + w.timers.size, 0);
  assert.deepEqual(w.did, ["end"]);
});

test("only a pull of more than four pixels lifts it; let go anywhere, even with no button up seen, it is dropped", () => {
  const w = glue();
  w.ctx.petApply();
  w.ctx.petDown(ev(50, 50)); w.ctx.petMove(ev(53, 50)); assert.deepEqual(w.did, []);
  w.ctx.petMove(ev(60, 50)); w.ctx.petUp();
  assert.deepEqual(w.did, ["grab", "drop"]);
  w.ctx.petDown(ev(50, 50)); w.ctx.petMove(ev(60, 50)); w.ctx.petMove(ev(70, 50, { buttons: 0 }));
  assert.deepEqual(w.did, ["grab", "drop", "grab", "drop"], "let go outside the window");
});

test("the settings card: every mascot of the registry, a choice is there at once and is kept", () => {
  const w = glue();
  w.ctx.petApply();
  const html = w.ctx.petCardHTML(), on = (dataset, more) => ({ target: { dataset, closest() { return this; }, ...more } });
  for (const m of MASCOTS) assert.ok(html.includes(`data-pet-mascot="${m.id}"`) && html.includes(m.thumbnail) && html.includes(m.description));
  w.handlers.click(on({ petMascot: "kaptan_capa" }));
  assert.deepEqual(w.did, ["set kaptan_capa"]);
  assert.equal(w.kept.at(-1).selected_mascot, "kaptan_capa");
  w.handlers.click(on({ petCalm: "playful" }));
  assert.equal(w.kept.at(-1).movement.jump_interval_max_sec, 9);
  w.handlers.change(on({ petCheck: "movement.jump_enabled" }, { checked: false }));
  assert.equal(w.kept.at(-1).movement.jump_enabled, false);
  w.handlers.change(on({ petNumber: "behaviors.sleep_duration_min_sec" }, { value: "90", min: "5", max: "3600" }));
  assert.deepEqual([w.kept.at(-1).behaviors.sleep_duration_min_sec, w.kept.at(-1).behaviors.sleep_duration_max_sec], [90, 90]);
  w.handlers.change(on({ petNumber: "interaction.reappear_after_idle_sec" }, { value: "", min: "3", max: "3600" }));
  assert.equal(w.kept.at(-1).interaction.reappear_after_idle_sec, 3);
  w.handlers.click(on({ petDo: "reset" }));
  assert.deepEqual(w.kept.at(-1), settings());
});

test("a click on the page calls the mascot and stays the page's", () => {
  const w = glue();
  w.ctx.petApply(); w.secs(11); const calls = []; w.ctx.PET.pet.called = (x, y) => calls.push([x, y]);
  let kept = true; const click = ev(70, 60, { target: { closest: () => null }, preventDefault() { kept = false; }, stopPropagation() { kept = false; } });
  const down = w.ctx.PET.off.find(([n]) => n === "pointerdown")[1]; down(click); down({ ...click, button: 2 }); down({ ...click, target: { closest: () => ({}) } });
  assert.deepEqual(calls, [[70, 60]]); assert.ok(kept);
});

test("a crash is told from a stop, a start from what ran before", () => {
  const { petNews } = glue().ctx;
  const s = (name, state, more = {}, own = {}) => ({ name, container: state && { state, exitCode: 0, health: "", ...more }, ...own });
  const cases = [
    ["first reading", null, [s("a", "running")], null],
    ["crash", [s("a", "running")], [s("a", "exited", { exitCode: 1 })], "bad"],
    ["restarting", [s("a", "running")], [s("a", "restarting", { exitCode: 1 })], "bad"],
    ["stopped by the user", [s("a", "running")], [s("a", "exited", { exitCode: 1 }, { stopped: true })], null],
    ["ended well", [s("a", "running")], [s("a", "exited")], null],
    ["docker stop", [s("a", "running")], [s("a", "exited", { exitCode: 143 })], null],
    ["unhealthy", [s("a", "running", { health: "healthy" })], [s("a", "running", { health: "unhealthy" })], "bad"],
    ["still unhealthy", [s("a", "running", { health: "unhealthy" })], [s("a", "running", { health: "unhealthy" })], null],
    ["started", [s("a", "exited")], [s("a", "running")], "good"],
    ["not healthy yet", [s("a", "exited")], [s("a", "running", { health: "starting" })], null],
    ["healthy", [s("a", "running", { health: "starting" })], [s("a", "running", { health: "healthy" })], "good"],
    ["the crash is first", [s("a", "exited"), s("b", "running")], [s("a", "running"), s("b", "exited", { exitCode: 1 })], "bad"],
  ];
  for (const [name, before, after, want] of cases) assert.equal(petNews(before, after)?.kind ?? null, want, name);
});

test("many crashes at once startle it once; a crash right after a start is told; the dot is the last told one's", () => {
  const w = glue();
  w.ctx.petApply();
  const run = (n) => ({ name: n, label: n, container: { state: "running" } }), dead = (n) => ({ name: n, label: n, container: { state: "exited", exitCode: 1 } });
  w.ctx.petStatus([run("a"), run("b")], [dead("a"), run("b")]);
  w.ctx.petStatus([dead("a"), run("b")], [dead("a"), dead("b")]);
  assert.deepEqual(w.did, ["alarm"]);
  assert.equal(w.ctx.PET.alert.service, "a");
  w.t += 9000;
  w.ctx.petStatus([dead("a")], [run("a")]);
  assert.deepEqual(w.did, ["alarm", "cheer"]);
  assert.equal(w.ctx.PET.alert, null);
  w.t += 1000;
  w.ctx.petStatus([run("a")], [dead("a")]);
  assert.deepEqual(w.did, ["alarm", "cheer", "alarm"]);
  w.ctx.PET.prefs.reactions.enabled = false; w.t += 9000;
  w.ctx.petStatus([run("b")], [dead("b")]);
  assert.equal(w.did.length, 3);
});

test("the page loads the mascot's files in order, and the old one is gone", () => {
  const html = read("index.html"), at = (f) => html.indexOf(`<script src="${f}"></script>`);
  const order = ["pet/mascots.js", ...ALL, "pet.js"].map(at);
  assert.ok(order.every((i, k) => i > 0 && (!k || i > order[k - 1])), order.join());
  assert.equal(at("pet-brain.js"), -1);
  const css = read("style.css"), rule = css.slice(css.indexOf(".pet {"), css.indexOf("}", css.indexOf(".pet {")));
  assert.match(rule, /z-index: 28/); assert.match(rule, /contain: strict/); assert.match(rule, /will-change: transform/);
  const pets = css.split("\n").filter((l) => /^\.pet(-pic|-hit)?[ .{]/.test(l)).join("\n");
  assert.doesNotMatch(pets, /filter|box-shadow|opacity/);
  const x = read("explorer.js"); assert.ok(x.indexOf("petBridgeMessage(event)") > 0 && x.indexOf("petBridgeMessage(event)") < x.indexOf("if (panelKeyMessage(event)) return;"));
});
