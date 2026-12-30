// Run with node --test cmd/rihtim-desktop/tests/pet.test.cjs
// The mascot on the window, part by part (pet-atlas-spec → pet-physics → pet-motion → pet-fsm → pet-atlas →
// pet-render → pet-world → pet-loop → pet.js): its feet stay on what they stand on and its head under the title
// bar, a paw on the ground stays where it is, it never stays in a state for ever, it sleeps and costs nothing then,
// it keeps to datacc's panel, and pet.js keeps its settings and its news. The clock is the test's own.
const { test, assert, read, vm, MASCOTS, settings, PLAYFUL, ALL, seeded, C, SPECS, W, H, TOP, WORLD, FLOOR, mind, headOK, load, petOn, glue, ev } = require("./pet-harness.cjs");

// ---- pet-atlas-spec ----
test("both manifests are whole: every frame an animation names is there, tails are baked or procedural", () => {
  for (const m of MASCOTS) assert.deepEqual([...C.PetSpec.validate(m.sprites)], [], m.id);
  for (const s of SPECS) {
    assert.equal(s.walk.length, 32);
    for (const id of ["sleep_0", "dragged_0", "celebrate_0", "curl_1"]) assert.equal(s.frames.get(id).tail, "baked", id);
    assert.equal(s.frames.get("walk_3").tail, "procedural");
    for (let k = 1; k < 32; k++) assert.ok(s.walkPos[k] > s.walkPos[k - 1], "the body goes on at every frame of the walk");
    assert.ok(Math.abs(s.stride / s.body.length - 0.85) < 0.1, `a stride is about its body's length: ${s.stride / s.body.length}`);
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
    if (a.g > P.G_MIN && a.g < P.G_MAX) assert.ok(a.T >= 0.35 - 1e-9 && a.T <= Math.max(2, Math.abs(a.x1 - a.x0) / 900) + 1e-9, `T ${a.T}`);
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
  const word = { x0: 400, x1: 420, y: 500 }, x = P.clampX(0, word, b, 13); assert.ok(x > 400 && x < 420, "a short word: its paws close together");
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

// ---- pet-motion ----
test("walking, its body goes on evenly and a planted paw stays within a step's width; the frame comes from the way made", () => {
  const M = C.PetMotion;
  for (const [i, spec] of SPECS.entries()) for (const size of [32, 48, 96]) {
    const stride = M.strideOf(spec, size), seen = new Set(); let worst = 0;
    for (let s = 0; s < stride * 2; s += stride / 300) { const w = M.walkPose(spec, size, s); seen.add(w.k); worst = Math.max(worst, w.off); assert.equal(w.phase, w.k / 32); }
    assert.equal(seen.size, 32, "every frame of the stride is shown");
    assert.ok(worst <= size * 0.01, `${MASCOTS[i].id} ${size} px: a paw is ${worst} px from where it was put down`);
  }
  const w = mind({ world: FLOOR }), m = w.on("floor", 300); let last = null, longest = 0;
  m.transition({ name: "walk", to: 500, intent: "wander" });
  w.run(9, () => { if (m.state.name !== "walk") return true; if (m.state.phase === "go") { assert.equal(m.p.drawX, m.p.x); if (last !== null) longest = Math.max(longest, Math.abs(m.p.x - last)); last = m.p.x; } });
  assert.ok(Math.abs(m.p.x - 500) < 1.5 && longest < 1, `${longest} px in one frame`);
});

test("a stride takes 0.68–0.84 s, its body bobs 1–3 px with its feet on the line, its head a frame late against it", () => {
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
  for (let i = 0; i < 200; i++) { const c = M.between(r, M.R.cycle); assert.ok(c >= 0.68 && c <= 0.84); assert.ok(M.walkSpeed(spec, 96, c) > 40 && M.walkSpeed(spec, 96, c) < 65); }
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
    ["sit", "", "drag", true], ["walk", "go", "alarm", true], ["pounce", "air", "alarm", false], ["pounce", "focus", "alarm", false],
    ["fall", "air", "drag", true], ["fall", "air", "walk", false], ["groom", "", "pounce", false], ["sit", "", "pounce", true],
    ["sit", "", "sleep", false], ["sleep", "", "pounce", false], ["sleep", "", "alarm", true], ["sleep", "", "celebrate", false],
    ["groom", "", "walk", false], ["groom", "", "celebrate", true], ["celebrate", "", "wave", true], ["walk", "go", "sit", true],
    ["drag", "", "alarm", false], ["alarm", "", "pounce", false], ["walk", "go", "peek", true], ["wave", "", "pounce", false],
  ];
  for (const [a, phase, b, want] of cases) assert.equal(ok(a, phase, b), want, `${a}:${phase} → ${b}`);
});

test("no state lasts past its watchdog: one held up comes back to sitting, or falls when it was in the air", () => {
  for (const name of ["groom", "celebrate", "walk", "pounce", "peek", "turn", "leap", "drag"]) {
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

test("one timer at most: walking it asks for frames, sitting still for one timeout, hidden for nothing, and its clock stops", async () => {
  for (let seed = 1; seed <= 30; seed++) await oneTimer(seed);
});
async function oneTimer(seed) {
  const { t, p, doc } = petOn({ seed, prefs: [["movement.follow_mouse_enabled", false]] });
  await new Promise((r) => setImmediate(r));
  p.come(); t.go(0.2); assert.ok(t.pending() <= 1);
  assert.equal(p.mind.state.name, "walk");
  const w0 = p.loop.wakeups; let waiting = 0;
  for (let i = 0; i < 60; i++) { if (t.pending() === 1) waiting++; assert.ok(t.pending() <= 1, "two timers"); t.go(1 / 60); }
  assert.ok(waiting === 60 && (p.mind.state.name !== "walk" || p.loop.wakeups - w0 >= 20), `walking without steps: ${p.loop.wakeups - w0} a second, ${waiting}/60 waiting`);
  const m = p.mind; m.transition({ name: "sit" }, true); m.nextIdleAt = Infinity; m.tail.set("walk", 0); m.tail.set("rest", m.now); t.go(0.1);
  assert.equal(t.rafs.size, 0, "frames asked for while it sits still"); assert.equal(t.timeouts.size, 1);
  const was = p.loop.now; doc.hidden = true; doc.fire("visibilitychange"); t.go(30);
  assert.equal(t.pending(), 0, "a timer while hidden"); assert.equal(p.loop.now, was, "the clock went on while hidden");
  doc.hidden = false; doc.fire("visibilitychange"); t.go(0.1); assert.ok(t.pending() === 1 && p.loop.now - was < 0.2);
  m.setActive(false); p.loop.poke(); t.go(10); assert.equal(m.state.name, "sleep"); assert.equal(t.rafs.size, 0);
}

test("walking it is moved at every frame of the screen, by even steps; the canvas is drawn only when its frame changes", async () => {
  const { t, p } = petOn({ prefs: [["movement.follow_mouse_enabled", false], ["movement.wander_enabled", false]] });
  await new Promise((r) => setImmediate(r));
  p.come(); t.go(3);
  const m = p.mind, fl = m.floor(); m.p.surfaceId = fl.id; m.p.y = fl.y; m.p.x = m.b.minX + 20;
  assert.ok(m.transition({ name: "walk", to: m.b.maxX - 20, intent: "wander" }, true)); p.loop.poke(); t.go(1.5);
  const w0 = p.loop.wakeups, d0 = p.render.draws, xs = []; for (let i = 0; i < 120; i++) { t.go(1 / 60); xs.push(m.p.drawX); }
  assert.equal(m.state.name, "walk", "it stopped walking");
  assert.ok(p.loop.wakeups - w0 >= 118, `${p.loop.wakeups - w0} steps in 120 frames`);
  const steps = xs.slice(1).map((x, i) => Math.abs(x - xs[i])), most = Math.max(...steps), least = Math.min(...steps);
  assert.ok(least > 0 && most < least * 1.5, `steps of ${least} to ${most} px`);
  assert.ok(p.render.draws - d0 <= 90, `${p.render.draws - d0} drawings in two seconds`);
});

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
  assert.equal((w.match(/getBoundingClientRect/g) || []).length, (body.match(/getBoundingClientRect/g) || []).length); // gone() looks at one element, once a second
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
  assert.equal(w.kept.at(-1).movement.jump_interval_max_sec, 8);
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
  w.ctx.petStatus([run("c")], [dead("c")]);
  assert.deepEqual(w.did, ["alarm", "cheer", "alarm"]);
  w.ctx.PET.prefs.reactions.enabled = false; w.t += 9000;
  w.ctx.petStatus([run("b")], [dead("b")]);
  assert.equal(w.did.length, 3);
});

test("the page loads the mascot's files in order, and the old one is gone", () => {
  const html = read("index.html"), at = (f) => html.indexOf(`<script src="${f}"></script>`);
  const order = ["pet/mascots.js", ...ALL.map((f) => f === "stand.js" ? "pet/stand.js" : f), "pet.js"].map(at);
  assert.ok(order.every((i, k) => i > 0 && (!k || i > order[k - 1])), order.join());
  assert.equal(at("pet-brain.js"), -1);
  const css = read("style.css"), rule = css.slice(css.indexOf(".pet {"), css.indexOf("}", css.indexOf(".pet {")));
  assert.match(rule, /z-index: 28/); assert.match(rule, /contain: strict/); assert.match(rule, /will-change: transform/);
  const pets = css.split("\n").filter((l) => /^\.pet(-pic|-hit)?[ .{]/.test(l)).join("\n");
  assert.doesNotMatch(pets, /filter|box-shadow|opacity/);
  const x = read("explorer.js"); assert.ok(x.indexOf("petBridgeMessage(event)") > 0 && x.indexOf("petBridgeMessage(event)") < x.indexOf("if (panelKeyMessage(event)) return;"));
});

// ---- what looked wrong on a real window ----
const H_ = require("./pet-harness.cjs"), C2 = load(ALL, { document: {} }).PetWorld;
const looks = (m) => m.p.dir * (m.p.flip ? -1 : 1);
const states = (w, m, secs, each) => { const out = []; let was = ""; w.run(secs, () => { each?.(); const k = m.state.name + ":" + m.state.phase; if (k !== was) out.push(was = k); }); return out; };

test("a mouse at rest beside it, at a wall or trembling: it comes, sits down, and does not get up again and again", () => {
  for (const [x, shake] of [[760, 0], [760, 3], [W - 1, 0]]) for (const size of [48, 96]) {
    const w = mind({ prefs: settings(["size_px", size]), world: FLOOR }), m = w.on("floor", x - size * 3); m.nextIdleAt = Infinity;
    const seen = states(w, m, 11, () => m.moved(x + shake * Math.sin(w.t * 9), H - size * 0.4, w.t));
    assert.ok(seen.filter((s) => s === "walk:rise").length <= 1, `mouse at ${x}, ${size} px: ${seen.join(" ")}`);
    assert.ok(Math.abs(m.p.x - x) < size * 1.1, `it stayed at ${m.p.x}`);
  }
});

test("it never looks the other way from one frame to the next, nor leaps backwards", () => {
  for (const seed of [1, 2, 3, 4]) {
    const w = mind({ seed, prefs: settings(...PLAYFUL, ["size_px", 96]) }), m = w.on("floor", 600), r = seeded(seed + 40);
    let at = looks(m), frame = m.p.frameId, x = m.p.x, mx = 600, my = 700, air = false, turns = [], log = [];
    w.run(240, () => {
      if (r() < 0.02) { mx = r() * W; my = TOP + r() * (H - TOP); if (r() < 0.3) m.called(mx, my); }
      m.moved(mx, my, w.t); m.tick(w.t);
      const now = looks(m);
      if (now !== at) { assert.equal(frame, "turn_1", `${m.state.name}:${m.state.phase} turned from ${frame}`); turns.push(w.t); log.push(m.state.name + m.state.phase + JSON.stringify(m.state.data)); }
      if (m.air && air && m.state.name !== "fall") assert.ok((m.p.x - x) * now >= -0.2, `${m.state.name}:${m.state.phase} went from ${x} to ${m.p.x} (${JSON.stringify(m.state.data.arc)}) backwards`);
      at = now; frame = m.p.frameId; x = m.p.x; air = m.air;
    });
    assert.ok(turns.length > 3, "it never turned");
    const quick = turns.filter((t, i) => i && t - turns[i - 1] < 0.6).length; if (quick) turns.forEach((t, i) => t - turns[i - 1] < 0.6 && console.log(t, log[i - 1], log[i]));
    assert.equal(quick, 0, `${quick} of ${turns.length} turns right after another`);
  }
});

test("it gets across the line between the list and the page, up by several leaps, and down again to the mouse", () => {
  const world = { ...WORLD, surfaces: [["floor", 0, W, H, "floor"], ["list", 0, 259, 530], ["row", 292, 1160, 620], ["cards", 292, 1160, 420], ["tabs", 292, 1000, 210]].map(([id, x0, x1, y, kind = "ledge"]) => ({ id, x0, x1, y, kind })) };
  for (const size of [48, 96]) {
    const w = mind({ prefs: settings(["size_px", size]), world }), m = w.on("list", 180); m.nextIdleAt = Infinity;
    const go = (x, y, id) => { m.called(x, y); w.run(14, () => { m.moved(x, y, w.t); return m.p.surfaceId === id && m.state.name === "watch"; }); assert.equal(m.p.surfaceId, id, `${size} px, mouse at ${x}, ${y}`); };
    go(400, 420 - size * 0.45, "cards"); go(500, 210 - size * 0.45, "tabs"); go(450, 620 - size * 0.45, "row"); go(150, 530 - size * 0.45, "list");
  }
});

test("a click near it on another surface calls it there; a click on what it sits in front of makes it give way", async () => {
  const w = mind({ prefs: settings(["size_px", 48], ["movement.follow_mouse_enabled", true]) }), m = w.on("floor", 500); m.nextIdleAt = Infinity;
  assert.ok(m.called(520, 590)); w.run(6); assert.equal(m.p.surfaceId, "a");
  assert.ok(m.called(560, 790)); w.run(6); assert.equal(m.p.surfaceId, "floor", "down again");
});

test("the walk stands as high as the mascot does: its legs do not fold, its back does not sink", () => {
  for (const m of MASCOTS) {
    const f = new Map(m.sprites.frames.map((q) => [q.id, q])), stand = f.get("stand_0"), walk = m.sprites.animations.walk.frames.map((id) => f.get(id));
    const mean = (g) => walk.reduce((s, q) => s + g(q), 0) / walk.length;
    assert.ok(mean((q) => q.tail_root[1]) - stand.tail_root[1] < 0.015, `${m.id}: the back ${mean((q) => q.tail_root[1])} against ${stand.tail_root[1]}`);
    assert.ok(m.sprites.heads[0].crop[1] - stand.crop[1] < 0.015, `${m.id}: the head`);
  }
});

test("things side by side at one height are one surface; what another list tells is one only where it is a number", async () => {
  const pg = H_.page({ explorer: true, frames: [{ left: 0, top: 88, right: W, bottom: H, width: W, height: H - 88 }] }), PW = pg.ctx.PetWorld;
  const j = PW.joined([{ id: "a", x0: 0, x1: 50, y: 100 }, { id: "b", x0: 60, x1: 120, y: 102 }, { id: "c", x0: 200, x1: 260, y: 100 }, { id: "d", x0: 0, x1: 50, y: 130 }]);
  assert.deepEqual(JSON.parse(JSON.stringify(j.map((q) => [q.id, q.x0, q.x1, q.y]))), [["a", 0, 120, 100], ["c", 200, 260, 100], ["d", 0, 50, 130]]);
  const world = new PW({ doc: pg.doc, win: pg.win, clock: () => pg.t.real / 1000 }), f = pg.iframes[0];
  world.measure(0);
  const say = (list) => world.message({ source: f.contentWindow, origin: "http://127.0.0.1:5000", data: { type: "rihtim-pet", ev: "surfaces", list } });
  assert.ok(say([[1, 100, 400, 30, 1], [3, "x", 400, 50, 0], [5, 0, 1e5, 200, 0], [7, 0, 10, 300, 0], [9, 0, 100, 5000, 0], "no"]));
  world.measure(1);
  assert.deepEqual(JSON.parse(JSON.stringify(world.snap.surfaces.filter((q) => q.id[0] === "x").map((q) => [q.x0, q.x1, q.y]))), [[100, 400, 118], [0, W, 288]]);
  assert.ok(say("no")); world.measure(2); assert.equal(world.snap.surfaces.filter((q) => q.id[0] === "x").length, 0);
});

test("falling it goes past the lines of a text and of a list; leaping up it stops at the first one", () => {
  const lines = Array.from({ length: 24 }, (_, i) => ({ id: "l" + i, x0: 300, x1: 900, y: 200 + i * 20, kind: "ledge", soft: true }));
  const world = { ...WORLD, surfaces: C2.joined([{ ...WORLD.surfaces[0] }, ...lines, { id: "card", x0: 300, x1: 900, y: 150, kind: "ledge" }]) };
  const w = mind({ prefs: settings(["size_px", 48]), world }), m = w.on("card", 600); m.nextIdleAt = Infinity;
  const gone = (o) => ({ ...o, surfaces: o.surfaces.filter((q) => q.id !== "card") });
  m.setWorld(gone(world)); assert.equal(m.state.name, "fall"); w.run(3, () => m.state.name !== "fall");
  assert.ok(m.p.y - 150 >= 48 * 2.5, `it fell ${m.p.y - 150} px only`);
  const button = { ...world, surfaces: [...world.surfaces, { id: "button", x0: 500, x1: 700, y: 171, kind: "ledge", soft: false }] }, w2 = mind({ prefs: settings(["size_px", 48]), world: button }), m2 = w2.on("card", 600);
  m2.setWorld(gone(button)); w2.run(3, () => !m2.air); assert.equal(m2.p.surfaceId, "button", "a button stops it, however near");
  const from = m.p.y; m.mouse = { x: 0, y: 0, t: -1e9, speed: 0 };
  assert.ok(m.reaches(m.surface(), m.surface("l1"))); assert.ok(m.routeTo(m.surface("l1"), 600)); w.run(4, () => m.state.name === "sit" || m.state.name === "watch");
  assert.equal(m.p.surfaceId, "l1", `from ${from}`);
});

test("the mouse over it, higher than it reaches: it looks up and stays turned as it is, though the mouse trembles", () => {
  for (const size of [48, 96]) {
    const w = mind({ prefs: settings(["size_px", size], ["movement.jump_enabled", false]), world: FLOOR }), m = w.on("floor", 600); m.nextIdleAt = Infinity;
    let turns = 0, up = 0, n = 0;
    w.run(12, () => { m.moved(600 + Math.sin(w.t * 5) * size * 0.8, H - size * 3, w.t); if (m.state.name === "turn") turns++; if (w.t > 3) { n++; if (m.p.frameId === "look_up_0") up++; } });
    assert.equal(turns, 0, `${size} px: it turned to and fro`); assert.ok(up > n * 0.9, `${size} px: it looked up ${up} of ${n} frames`);
  }
  // with leaping on it does no more than leap: no turning there either
  const w = mind({ prefs: settings(["size_px", 48]), world: FLOOR }), m = w.on("floor", 600); let turns = 0; m.nextIdleAt = Infinity;
  w.run(12, () => { m.moved(600 + Math.sin(w.t * 5) * 20, H - 150, w.t); if (m.state.name === "turn") turns++; }); assert.equal(turns, 0);
});

test("its head goes after the mouse softly: however fast the mouse, never at once, and never flickering between two frames", () => {
  const M = C.PetMotion;
  for (const jump of [0.01, 0.2, 1]) {
    const g = new M.Gaze(); let x = 0, v = 0, fast = 0, sharp = 0;
    for (let t = 0; t < 6; t += 1 / 60) { const s = Math.floor(t / jump) % 2 ? 1 : -1; g.aim(s, -s); const was = g.x; g.step(1 / 60); const now = (g.x - was) * 60; fast = Math.max(fast, Math.abs(now)); sharp = Math.max(sharp, Math.abs(now - v)); v = now; }
    assert.ok(fast <= M.GAZE_MAX + 1e-6, `${fast} a second`); assert.ok(sharp < M.GAZE_MAX, "it started or stopped at once");
  }
  const w = mind({ prefs: settings(["size_px", 96]), world: FLOOR }), m = w.on("floor", 600); m.nextIdleAt = Infinity; m.following = null;
  const seen = []; let was = "", sway = 0, most = 0;
  w.run(8, () => { m.moved(600 + 90 * Math.sign(Math.sin(w.t * 20)), H - 90, w.t); if (m.state.name !== "sit" && m.state.name !== "watch") { sway = 0; return; } if (m.p.frameId !== was) seen.push([w.t, was = m.p.frameId]); most = Math.max(most, Math.abs(m.p.sway * m.p.dir - sway)); sway = m.p.sway * m.p.dir; });
  assert.ok(most < 0.3, `its head went ${most} px in one frame: ${JSON.stringify(seen.slice(0, 5))}`);
  for (let i = 2; i < seen.length; i++) assert.ok(seen[i][0] - seen[i - 1][0] > 0.1, `${seen[i - 1][1]} for ${seen[i][0] - seen[i - 1][0]} s`);
});

test("a page that scrolls a little under it carries it softly", () => {
  const w = mind({ prefs: settings(["size_px", 48]) }), m = w.on("a", 500), s = structuredClone(WORLD); m.nextIdleAt = Infinity; s.surfaces[1].y -= 40;
  const drawn = () => m.p.y - m.p.lift - m.p.slip; let was = drawn(), most = 0;
  m.setWorld(s); w.run(1, () => { most = Math.max(most, Math.abs(drawn() - was)); was = drawn(); });
  assert.equal(m.p.y, s.surfaces[1].y); assert.ok(most < 14, `${most} px at once`); assert.ok(Math.abs(drawn() - m.p.y) < 0.5);
});

test("the page draws its tabs anew at the same place: it stays; what it comes in on goes away: it falls at once, never stands in the air", () => {
  const w = mind({ prefs: settings(["size_px", 48]) }), m = w.on("a", 500), again = structuredClone(WORLD); m.nextIdleAt = Infinity; again.surfaces[1].id = "a2";
  m.setWorld(again); assert.equal(m.state.name, "sit"); assert.equal(m.p.surfaceId, "a2");
  for (const x of [-20, 30, 90]) {
    const v = mind({ prefs: settings(["size_px", 48]) }), n = v.m; n.come(-1); n.p.surfaceId = "d"; n.p.y = 330; n.p.x = x;
    n.setWorld(structuredClone(FLOOR)); let hung = 0, y = n.p.y;
    v.run(6, () => { if (n.p.y < H && n.p.y === y) hung++; y = n.p.y; });
    assert.ok(hung <= 2, `from ${x}: ${hung} frames in the air without falling`); assert.equal(n.p.y, H);
  }
});

test("on a page it can stand on every text, line and box that is seen; a button and a panel are firm, a text and a row are not", () => {
  const HTML = "http://www.w3.org/1999/xhtml", none = "rgba(0, 0, 0, 0)";
  const el = (tag, [left, top, width, height], css = {}, ...inside) => {
    const kids = inside.filter((q) => typeof q === "object"), nodes = inside.map((q) => (typeof q === "string" ? { nodeType: 3, nodeValue: q, at: [left + 4, top + 4, q.length * 7, 16] } : q));
    const e = { nodeType: 1, tagName: tag, className: "", namespaceURI: HTML, css, children: kids, nodes, scrollHeight: css.scroll || height, clientHeight: height, getBoundingClientRect: () => ({ left, top, width, height, right: left + width, bottom: top + height }) };
    nodes.forEach((n, i) => { n.nextSibling = nodes[i + 1] || null; }); e.firstChild = nodes[0] || null; return e;
  };
  const side = (s, w) => ({ [`border${s}Width`]: w + "px", [`border${s}Style`]: "solid", [`border${s}Color`]: "rgb(9, 9, 9)" });
  const rows = Array.from({ length: 300 }, (_, i) => el("DIV", [300, 300 - 2000 + i * 20, 600, 20], {}, "a line of the log " + i));
  const button = el("BUTTON", [300, 200, 90, 30], {}, "Run"), panel = el("DIV", [300, 60, 600, 120], { ...side("Top", 1), ...side("Left", 1) }), row = el("TR", [300, 240, 600, 30], side("Bottom", 1)), hidden = el("DIV", [300, 100, 0, 0], {}, "nothing");
  const body = el("BODY", [0, 0, 1000, 700], {}, button, panel, row, hidden, el("DIV", [300, 300, 600, 300], { scroll: 6000 }, ...rows), el("SCRIPT", [0, 0, 10, 10], {}, "x = 1"));
  let looked = 0; const range = () => { let n; return { selectNodeContents: (q) => { n = q; }, getClientRects: () => { looked++; const [left, top, width, height] = n.at; return [{ left, top, width, height, right: left + width, bottom: top + height }]; } }; };
  body.ownerDocument = { createRange: range, defaultView: { getComputedStyle: (e) => ({ backgroundColor: none, display: "block", borderTopLeftRadius: "0px", ...e.css }) } };
  const all = load(["stand.js"]).__rihtimStand(body, { left: 0, top: 0, right: 1000, bottom: 700 }, { bare: true }), of = (e) => [...all].filter((q) => q.e === e);
  assert.deepEqual(of(button).map((q) => [q.part, q.firm, q.y]).map(String), ["0,true,200", `2,false,${204 + 16 * 0.14}`], "a button and its text");
  assert.equal(of(panel)[0].firm, true); assert.deepEqual(of(row).map((q) => [q.part, q.firm, q.y]).map(String), ["0,false,240", "1,false,270"]);
  assert.equal(of(hidden).length, 0);
  const lines = [...all].filter((q) => rows.includes(q.e)); assert.ok(lines.length >= 14 && lines.length <= 16, `${lines.length} lines of the log`);
  assert.ok(lines.every((q) => q.y >= 300 && q.y <= 600 && !q.firm)); assert.ok(looked < 60, `${looked} texts looked at for ${lines.length} seen`);
});

test("one frame of its head fades into the next as two whole pictures, never strip by strip", async () => {
  const { p } = petOn({ prefs: [["movement.follow_mouse_enabled", false]] }); await new Promise((r) => setImmediate(r));
  const g = p.render.g, pose = { ...p.mind.p, frameId: "look_up_0", fromId: "curious_watch_0", mix: 0.4, sway: 2 };
  p.render.drawn = ""; p.render.draw(pose, null, 1);
  assert.equal(g.calls.length, 2, `${g.calls.length} pictures`); assert.ok(g.calls.every((c) => c[0] === p.render.half));
});

test("the head leaning to where it looks is one picture, not strips whose edges show on its face", async () => {
  const { p } = petOn({ prefs: [["movement.follow_mouse_enabled", false]] }); await new Promise((r) => setImmediate(r));
  const g = p.render.g, shears = []; g.transform = (...a) => shears.push(a);
  for (const sway of [-2.5, 0, 2.5]) { shears.length = 0; p.render.drawn = ""; p.render.draw({ ...p.mind.p, frameId: "idle_sit_0", mix: 1, sway }, null, 1); assert.equal(g.calls.length, sway ? 2 : 1, `sway ${sway}: ${g.calls.length} pictures`); assert.equal(shears.length, sway ? 1 : 0); }
});

test("the mouse over its head: it stays where it is, looks up, stretches to a near one, leaps straight up for a higher one", () => {
  for (const size of [48, 72, 96]) for (const off of [-1, 0, 1]) for (const seed of [2, 9]) {
    const near = mind({ prefs: settings(["size_px", size]), world: FLOOR, seed }), m = near.on("floor", 600), seen = new Set(); let turns = 0, was = "";
    near.run(12, () => { m.moved(600 + off * size * 0.5 + Math.sin(near.t * 6) * size * 0.3, H - size * 1.4, near.t); seen.add(m.state.name); if (m.state.name === "turn" && was !== "turn") turns++; was = m.state.name; assert.equal(m.p.x, 600, `${size} px: it walked, ${m.state.name}`); });
    assert.ok(turns <= 1, `${turns} turns`); assert.ok(seen.has("reach") && !seen.has("pounce"), [...seen].join());
    const high = mind({ prefs: settings(["size_px", size]), world: FLOOR, seed }), n = high.on("floor", 600); let leaps = false;
    high.run(8, () => { n.moved(600 + off * size * 0.3, H - size * 2.6, high.t); leaps ||= n.air; assert.equal(n.p.x, 600); });
    assert.ok(leaps, `${size} px: it did not leap`);
  }
});

test("it is never somewhere else at once: a page drawn anew, scrolled or hanging moves what is seen of it by steps", () => {
  for (const size of [48, 96]) for (const calm of ["subtle", "playful"]) for (let seed = 1; seed <= 4; seed++) {
    const r = seeded(seed * 77), page = () => ({ ...FLOOR, surfaces: [FLOOR.surfaces[0], ...Array.from({ length: 30 }, (_, i) => { const x0 = r() * 1000; return { id: "q" + i, x0, x1: x0 + 40 + r() * r() * 600, y: 150 + Math.round(r() * 600), kind: "ledge", soft: r() < 0.7 }; })] });
    let world = page(), px = null, py = 0; const w = mind({ prefs: settings(["size_px", size], ["calmness", calm], ...PLAYFUL), world, seed }), m = w.m; m.come(1);
    for (let i = 0; i < 60 * 90; i++) {
      const late = r() < 0.002; w.t += late ? 0.3 + r() * 1.5 : 1 / 60;
      if (r() < 0.004) m.setWorld(world = page()); else if (r() < 0.01) { const d = (r() - 0.5) * 200; m.setWorld(world = { ...world, surfaces: world.surfaces.map((q) => (q.id === "floor" ? q : { ...q, y: q.y + d })) }); }
      if (r() < 0.05) m.moved(r() * W, 60 + r() * 740, w.t); if (r() < 0.003) m.called(r() * W, 60 + r() * 740);
      m.tick(w.t); const p = m.p, x = p.drawX + p.side, y = p.y - p.lift - p.slip;
      if (px !== null && m.here) assert.ok(Math.hypot(x - px, y - py) < (late ? 48 : 28), `${size} px, seed ${seed}: ${Math.hypot(x - px, y - py)} px in one frame, ${m.state.name}`);
      px = m.here ? x : null; py = y; if (!m.here) m.come();
    }
  }
});

test("a leap across the window takes its time, and from beside its mark it leaps at once, without steps back first", () => {
  const P = C.PetPhysics, b = P.bounds(WORLD.safe, 72), a = P.solveArc({ x0: 100, y0: 790, x1: 380, y1: 520, arc: 46, b }); assert.ok(a.T > 0.7, `${a.T} s`);
  const w = mind({ prefs: settings(["size_px", 72]) }), m = w.on("a", 500); m.nextIdleAt = Infinity; m.p.dir = -1;
  const x = m.p.x; assert.ok(m.hopTo(m.surface("c"), x - 100)); assert.equal(m.state.name, "leap");
});

test("tempers: playful it goes about most of the time and far, calm it sits and naps", () => {
  const share = {};
  for (const [calm, idle, jump] of [["subtle", [12, 30], [40, 90]], ["normal", [4, 9], [10, 24]], ["playful", [0.5, 2], [3, 8]]]) {
    let gone = 0, busy = 0, asleep = 0, n = 0;
    for (const seed of [1, 2, 3]) {
      const w = mind({ seed, prefs: settings(["size_px", 72], ["calmness", calm], ["movement.min_idle_sec", idle[0]], ["movement.max_idle_sec", idle[1]], ["movement.jump_interval_min_sec", jump[0]], ["movement.jump_interval_max_sec", jump[1]]) }), m = w.on("floor", 600); let x = m.p.x;
      w.run(300, () => { gone += Math.abs(m.p.x - x); x = m.p.x; n++; if (["walk", "leap", "turn"].includes(m.state.name)) busy++; if (m.asleep) asleep++; });
    }
    share[calm] = { gone, busy: busy / n, asleep: asleep / n };
  }
  const { subtle, normal, playful } = share, say = JSON.stringify(share);
  assert.ok(playful.gone > normal.gone * 1.5 && normal.gone > subtle.gone * 1.5, say); assert.ok(playful.busy > 0.5 && subtle.busy < 0.25, say); assert.ok(subtle.asleep > 0.15 && playful.asleep < 0.05, say);
});

test("a click on its body: it closes its eyes, its head stays; one it made room for in datacc is not gone back to", () => {
  const w = mind({ world: FLOOR }), m = w.on("floor", 600); m.nextIdleAt = Infinity; w.run(0.5); m.request("pet");
  w.run(2.5, () => assert.ok(["idle_sit_0", "blink_0"].includes(m.p.frameId), m.p.frameId));
  const { p } = petOn({ explorer: true, frames: [{ left: 0, top: 88, right: W, bottom: H, width: W, height: H - 88 }] }); p.come();
  const n = p.mind; n.transition({ name: "sit" }, true); n.state.data.off = false; n.p.x = 600; n.p.surfaceId = "floor"; n.p.y = H;
  assert.equal(p.yieldTo(560, H - 20), true); assert.equal(n.following, null); assert.ok(n.noFollowUntil > n.now + 5);
});

test("a service that crashes over and over startles it once; settings of the older tempers get the new times", () => {
  const w = glue(); w.ctx.petApply(); const run = [{ name: "a", container: { state: "running" } }], dead = [{ name: "a", container: { state: "exited", exitCode: 1 } }], C1 = () => w.did.filter((d) => d === "alarm").length;
  w.ctx.petStatus(run, dead); const once = C1(); w.ctx.PET.told = -1e9; w.ctx.petStatus(run, dead); assert.equal(C1(), once); assert.equal(once, 1);
  const m = w.ctx.PET.prefs.movement; Object.assign(w.ctx.PET.prefs, { calmness: "playful" }); Object.assign(m, { min_idle_sec: 1, max_idle_sec: 3, jump_interval_min_sec: 3, jump_interval_max_sec: 9 }); w.ctx.petApply();
  assert.deepEqual([m.min_idle_sec, m.max_idle_sec, m.jump_interval_min_sec, m.jump_interval_max_sec], [0.5, 2, 3, 8]);
  Object.assign(m, { jump_interval_min_sec: 5, jump_interval_max_sec: 60 }); w.ctx.petApply(); assert.equal(m.jump_interval_max_sec, 60, "set by hand");
});

test("clicked beside again and again, from any side, near what it cannot leave: it stays sitting, it does not get up and down", () => {
  const short = { ...WORLD, surfaces: [WORLD.surfaces[0], { id: "text", x0: 560, x1: 640, y: 500, kind: "ledge", soft: true }] };
  for (const size of [48, 96]) for (const world of [short, FLOOR]) for (const dx of [-3, -2, -1.2, -0.8, 0.8, 1.2, 2, 3]) for (const dy of [0.1, 0.3]) for (const dir of [1, -1]) {
    const w = mind({ prefs: settings(["size_px", size], ["movement.jump_enabled", world === FLOOR]), world }), m = w.on(world === FLOOR ? "floor" : "text", 600); m.nextIdleAt = Infinity; m.p.dir = dir; w.run(0.5);
    const x = m.p.x + dx * size, y = m.p.y - dy * size; let ups = 0, turns = 0, was = m.state.name, next = 0;
    w.run(8, () => { if (w.t >= next) { next = w.t + 0.35; m.moved(x, y, w.t); m.called(x, y); } const n = m.state.name; if (n !== was) { if (n === "walk") ups++; if (n === "turn") turns++; } was = n; });
    assert.ok(ups <= 1 && turns <= 1, `${size} px, clicked at ${dx}, ${dy}, looking ${dir}: up ${ups} times, ${turns} turns`);
  }
});

test("it stretches to the side the mouse is on: at its back it turns round first, once", () => {
  for (const size of [48, 96]) for (const side of [-1, 1]) for (const dir of [-1, 1]) {
    const w = mind({ prefs: settings(["size_px", size]), world: FLOOR }), m = w.on("floor", 600); m.nextIdleAt = Infinity; m.p.dir = dir; let reached = 0, turns = 0, was = "";
    w.run(14, () => { m.moved(600 + side * size * 0.9 + Math.sin(w.t * 6) * 3, H - size * 1.4, w.t); if (m.state.name === "reach") { reached++; assert.equal(m.p.dir, side, `${size} px: it stretches away from the mouse`); } if (m.state.name === "turn" && was !== "turn") turns++; was = m.state.name; });
    assert.ok(reached > 60, `${reached} frames`); assert.equal(turns, side === dir ? 0 : 1);
  }
});

test("on a walk of its own it looks at the user now and then: softly there and back, ahead again before it stops", () => {
  for (const mascot of [0, 1]) {
    const w = mind({ mascot, prefs: settings(["size_px", 96], ["movement.follow_mouse_enabled", false]), world: FLOOR }), m = w.on("floor", 100); m.nextIdleAt = Infinity;
    let looks = 0, step = 0, shut = 0, was = 0;
    for (let i = 0; i < 6; i++) {
      m.transition({ name: "walk", to: m.p.x < 600 ? 1100 : 100, intent: "wander" }, true);
      w.run(60, () => { const v = m.p.look; step = Math.max(step, Math.abs(v - was)); if (v > 0.99 && was <= 0.99) looks++; if (m.p.shut) shut++; was = v; if (m.state.name !== "walk") { assert.equal(v, 0); return true; } if (m.state.phase === "stop") assert.equal(v, 0, "it stops with its head turned"); });
    }
    assert.ok(looks >= 6, `${looks} looks, ${step}, at ${m.p.x} ${w.t} ${m.state.name}`); assert.ok(shut > 0); assert.ok(step < 0.04, `its head turned ${step} in one frame`);
    m.transition({ name: "walk", to: m.p.x < 600 ? 1100 : 100, hurry: true, intent: "wander" }, true); w.run(20, () => { assert.equal(m.p.look, 0, "it runs looking ahead"); return m.state.name !== "walk"; });
    const spec = SPECS[mascot]; assert.equal(spec.looks, 21); assert.equal(spec.headShut, 21); assert.ok(spec.walk.every((id) => spec.frames.get(id).headless));
  }
});

test("its walking body wears the head for how far it is turned", async () => {
  const { p } = petOn({ prefs: [["movement.follow_mouse_enabled", false]] }); await new Promise((r) => setImmediate(r));
  const g = p.render.g, k = p.atlas.scale * p.spec.cell, at = (more) => { p.render.drawn = ""; p.render.draw({ ...p.mind.p, frameId: "walk_3", mix: 1, ...more }, null, 1); return [g.calls.length, Math.round(g.calls.at(-1)[1] / k - 0.5), Math.round(g.calls.at(-1)[2] / k - 0.5)]; };
  const cell = (i) => { const h = p.spec.heads[i]; return [2, h.col, h.row]; };
  assert.deepEqual(at({ look: 0 }).slice(0, 1), [2]); assert.deepEqual(at({ look: 0 }), cell(0)); assert.deepEqual(at({ look: 0.5 }), cell(10)); assert.deepEqual(at({ look: 1 }), cell(20)); assert.deepEqual(at({ look: 1, shut: true }), cell(21));
});

// clicked every so often for 4 s, at one place or all around it, whatever it was doing: what its legs do meanwhile
const DOING = { sit: null, walk: { name: "walk", to: 1100, intent: "wander" }, sleep: { name: "curl" }, reach: { name: "reach" }, groom: { name: "groom" }, stretch: { name: "stretch" }, yawn: { name: "yawn" }, pet: { name: "pet" }, leap: { name: "pounce", x1: 660, arc: 60, face: 1 }, turn: { name: "turn", then: { name: "watch" } } };
function clicked({ doing, every, spread, a, r, world, seed = 5 }) {
  const S = 96, w = mind({ prefs: settings(["size_px", S]), world, seed }), m = w.on("floor", 600), rnd = seeded(seed + 11); m.nextIdleAt = Infinity; m.p.dir = 1; w.run(0.3);
  if (DOING[doing]) m.transition({ ...DOING[doing] }, true); w.run(doing === "sleep" ? 3 : 0.9);
  const cx = m.p.x + Math.cos(a) * r * S, cy = m.p.y - S / 2 - Math.sin(a) * r * S, keep = (v, lo, hi) => Math.min(hi, Math.max(lo, v));
  const o = { ups: 0, quick: 0, restarts: 0, buzz: 0, turns: 0, snaps: 0 }; let phase = "", next = w.t, end = w.t + 4, was = m.state.name, satAt = -9, steps = null, dir = m.p.dir, seen = [], frame = "";
  w.run(6, () => {
    if (w.t >= next && w.t < end) { next += every; const x = keep(cx + (rnd() - 0.5) * 2 * spread * S, 5, W - 5), y = keep(cy + (rnd() - 0.5) * spread * S, TOP + 2, H - 2); m.moved(x, y, w.t); m.called(x, y); }
    const n = m.state.name, p = m.p; if (n === "walk" && was !== n) { o.ups++; if (w.t - satAt < 0.5) o.quick++; } if (n !== was && was === "walk") { satAt = w.t; if (/^(sit|watch)$/.test(n) && phase !== "stop") o.snaps++; } was = n; phase = m.state.phase;
    const s = n === "walk" && m.state.phase === "go" ? m.state.data.s : null; if (s !== null && steps !== null && s < steps - 1e-6) o.restarts++; steps = s;
    if (n !== "walk" || m.state.phase !== "go") seen = []; else if (p.frameId !== frame) { frame = p.frameId; seen.push([w.t, frame]); const k = seen.length; if (k > 2 && seen[k - 3][1] === frame && w.t - seen[k - 2][0] < 0.13 && /^(walk_|stand_0)/.test(frame)) o.buzz++; }
    if (p.dir !== dir) { dir = p.dir; o.turns++; }
  });
  return o;
}
test("clicked at one place again and again, whatever it does: it goes there once, its step never begins anew, no paw goes to and fro", () => {
  for (const world of [FLOOR, WORLD]) for (const doing of Object.keys(DOING)) for (const every of [0.12, 0.3, 9]) for (const a of [0, 0.5, 1, 1.6, 2.1, 2.6, Math.PI, -0.4, -2.8]) for (const r of [0.7, 1.5, 3, 5]) {
    const o = clicked({ doing, every, spread: 0, a, r, world }), what = `${doing}, every ${every} s, ${a} ${r}: ${JSON.stringify(o)}`;
    assert.equal(o.restarts, 0, what); assert.equal(o.buzz, 0, what); assert.equal(o.quick, 0, what); assert.equal(o.snaps, 0, what); assert.ok(o.ups <= 2 && o.turns <= 2, what);
  }
});

test("clicked all around it, fast: it does not begin its step anew, nor get up again as soon as it sat down", () => {
  for (const world of [FLOOR, WORLD]) for (const doing of Object.keys(DOING)) for (const every of [0.15, 0.3]) for (const seed of [5, 6, 7]) for (const a of [0, 1, 2.1, Math.PI]) {
    const o = clicked({ doing, every, spread: 3, a, r: 1.5, world, seed }), what = `${doing}, every ${every} s, seed ${seed}, ${a}: ${JSON.stringify(o)}`;
    assert.equal(o.restarts, 0, what); assert.equal(o.quick, 0, what); assert.equal(o.snaps, 0, what); assert.ok(o.buzz <= 1, what); assert.ok(o.turns <= 4, what);
  }
});

test("it has made room for what is clicked in datacc: the next clicks there do not call it back at once", () => {
  const w = mind({ prefs: settings(["size_px", 96]), world: FLOOR }), m = w.on("floor", 600); m.nextIdleAt = Infinity;
  m.transition({ name: "walk", to: 800, intent: "yield", hurry: true }); m.following = null; m.noFollowUntil = m.quietUntil = m.now + 8;
  w.run(5, () => { m.called(560, 760); }); assert.ok(m.p.x > 790, `back at ${m.p.x}`);
  w.run(4); assert.ok(m.called(560, 760), "it never comes again");
});

test("the mouse gone, it sits a moment before it goes for a walk of its own", () => {
  const w = mind({ prefs: settings(...PLAYFUL, ["size_px", 96]), world: FLOOR }), m = w.on("floor", 600);
  w.run(4, () => { m.moved(690, H - 40, w.t); }); m.nextIdleAt = 0; m.moved(100, 100, w.t);
  w.run(1.3, () => { assert.notEqual(m.state.name, "walk", `off after ${w.t - 4} s`); });
});

test("it looks at the user a good while, and its head never jumps, whatever calls it away meanwhile", () => {
  const w = mind({ prefs: settings(["size_px", 96]), world: FLOOR }), m = w.on("floor", 100); m.nextIdleAt = Infinity;
  m.nextGlance = 0; m.transition({ name: "walk", to: 1100, intent: "wander" }, true); let full = 0; w.run(12, () => { if (m.p.look > 0.99) full++; return m.state.name !== "walk"; }); assert.ok(full > 2.5 * 60, `${full} frames`);
  for (const [what, call] of Object.entries({ click: (q) => q.called(q.p.x + 400, H - 40), back: (q) => q.called(q.p.x - 300, H - 40), mouse: (q, t) => q.moved(q.p.x - 150, H - 40, t), pet: (q) => q.request("pet"), alarm: (q) => q.request("alarm"), leap: (q) => q.called(q.p.x, H - 250) })) for (const after of [0.5, 1, 2]) {
    const v = mind({ prefs: settings(["size_px", 96]), world: FLOOR }), n = v.on("floor", 500); n.nextIdleAt = Infinity; n.transition({ name: "walk", to: 1100, intent: "wander" }, true); n.nextGlance = 0;
    v.run(5, () => n.p.look > 0); v.run(after); const was = n.p.look; assert.ok(was > 0.2, `${what}: ${was}`); let last = was, first = true;
    v.run(4, () => { if (first) { call(n, v.t); first = false; n.tick(v.t); } const q = n.p; if (q.mix < 1 && /^(walk|read)_/.test(q.fromId)) last = 0; else { assert.ok(Math.abs(q.look - last) < 0.07, `${what} after ${after}: ${last} to ${q.look} in ${n.state.name}:${n.state.phase}`); last = q.look; } });
  }
});

test("on a line of the page it stops now and then and bends down to read; not on the floor, and up again softly when called", () => {
  const text = { ...WORLD, surfaces: [WORLD.surfaces[0], { id: "t", x0: 50, x1: 1150, y: 500, kind: "ledge", soft: true }] };
  const run = (on) => { const w = mind({ prefs: settings(["size_px", 96], ["movement.follow_mouse_enabled", false]), world: text }), m = w.on(on, 100); m.nextIdleAt = Infinity; let read = 0, step = 0, was = 0, x = 0, moved = 0;
    for (let i = 0; i < 5; i++) { m.transition({ name: "walk", to: m.p.x < 600 ? 1050 : 150, intent: "wander" }, true); w.run(60, () => { const p = m.p; step = Math.max(step, Math.abs(p.nod - was)); if (p.nod > 0.85) { read++; moved = Math.max(moved, Math.abs(p.x - x)); assert.equal(p.frameId, "read_0"); assert.equal(p.look, 0); } was = p.nod; x = p.x; return m.state.name !== "walk"; }); }
    return { read, step, moved, m, w }; };
  const t = run("t"); assert.ok(t.read > 6 * 60, `${t.read} frames`); assert.ok(t.step < 0.06, `${t.step}`); assert.equal(t.moved, 0, "it reads standing"); assert.equal(run("floor").read, 0);
  const { w, m } = t; m.prefs.movement.follow_mouse_enabled = true; m.transition({ name: "walk", to: m.p.x < 600 ? 1050 : 150, intent: "wander" }, true); m.nextRead = 0; m.book = null; w.run(20, () => m.p.nod > 0.85); assert.ok(m.p.nod > 0.85); let was = m.p.nod;
  m.called(m.p.x + 300 * m.p.dir, 460); w.run(2, () => { assert.ok(was - m.p.nod < 0.09, `${was} to ${m.p.nod}`); was = m.p.nod; }); assert.equal(m.p.nod, 0);
});

test("a leap goes in an arch as high as it is far, never flat like an arrow; it lands near and walks on", () => {
  const P = C.PetPhysics;
  for (const size of [48, 72, 96]) for (const [gap, drop] of [[60, 0], [150, 10], [260, -20], [200, 40]]) {
    const world = { ...WORLD, surfaces: [WORLD.surfaces[0], { id: "l", x0: 60, x1: 400, y: 500, kind: "ledge" }, { id: "r", x0: 400 + gap, x1: 1190, y: 500 + drop, kind: "ledge" }] };
    const w = mind({ prefs: settings(["size_px", size]), world }), m = w.on("l", 300); m.nextIdleAt = Infinity; const far = gap <= size * 3.5;
    assert.equal(m.reaches(m.surface("l"), m.surface("r")), far, `${size} px over ${gap}`); if (!far) continue;
    m.hopTo(m.surface("r"), 1100); let arc = null; w.run(20, () => { arc = m.state.data.arc || arc; return arc; }); const dx = Math.abs(arc.x1 - arc.x0), up = Math.min(arc.y0, arc.y1) - arc.apexY;
    assert.ok(up >= dx * 0.29, `${size} px over ${gap}: ${up} high, ${dx} far`); assert.ok(dx <= Math.max(size * 2.5, gap + size * 1.2) + 2, `${dx} far`); assert.ok(Math.abs(arc.vx) < 700, `${arc.vx} px/s`);
  }
  for (const dx of [80, 200]) { const w = mind({ prefs: settings(["size_px", 96]), world: FLOOR }), m = w.on("floor", 300); m.transition({ name: "pounce", x1: 300 + dx, arc: 20, face: 1 }, true); let arc = null; w.run(6, () => { arc = m.state.data.arc || arc; return arc && typeof arc === "object"; }); assert.ok(arc.y0 - arc.apexY >= dx * 0.29); }
  assert.equal(P.archOf(-100, 10), 30);
});

test("its head is as large whatever it does", () => {
  for (const { id, sprites } of MASCOTS) {
    const f = new Map(sprites.frames.map((q) => [q.id, q])), wide = (k) => f.get(k).head[2] / f.get("stand_0").head[2];
    for (const k of ["idle_sit_0", "blink_0", "turn_0", "turn_1", "lick_0", "lick_2", "rub_0", "curious_watch_0", "yawn_0", "yawn_1", "dismiss_wave_0", "crouch_0"]) assert.ok(wide(k) > 0.9 && wide(k) < 1.25, `${id} ${k}: ${wide(k)} of the head it walks with`);
    const tall = sprites.heads.slice(0, sprites.heads_shut).map((h) => h.crop[3] - h.crop[1]); assert.ok(Math.max(...tall) / Math.min(...tall) < 1.12, `${id}: turning its head ${Math.min(...tall)} to ${Math.max(...tall)}`);
  }
});

test("coming down it never goes up again in the air, though the page is measured anew or moves meanwhile", () => {
  let leaps = 0;
  for (let seed = 1; seed <= 24; seed++) {
    const r = seeded(seed), w = mind({ prefs: settings(...PLAYFUL, ["size_px", [48, 72, 96][seed % 3]]), seed }), m = w.on("floor", 600); let world = structuredClone(WORLD), y = m.p.y, down = false, air = false;
    w.run(60, () => {
      if (r() < 0.05) m.setWorld(structuredClone(world));
      if (r() < 0.01) { world = structuredClone(world); for (const s of world.surfaces) if (s.id !== "floor") s.y += (r() - 0.5) * 12; m.setWorld(world); }
      if (r() < 0.02) m.called(r() * W, 100 + r() * 690);
      const dy = m.p.y - y; y = m.p.y; if (m.air && !air) { down = false; leaps++; } air = m.air;
      if (air) { if (dy > 1) down = true; assert.ok(!down || dy > -1, `seed ${seed}: up ${-dy} px again in ${m.state.name}`); }
    });
  }
  assert.ok(leaps > 60, `${leaps} leaps`);
});
