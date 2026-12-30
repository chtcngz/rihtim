// Run with node --test cmd/rihtim-desktop/tests/pet-stress.test.cjs
// The mascot pushed hard: a mouse at the walls and under the title bar, a window made tiny and resized twenty times
// over while it walks and flies, a mouse swept over it, dropped far out of the window, the page hidden in the middle
// of a walk, thousands of random events, datacc opened and closed again and again, the mascot changed back and forth.
// At every step it stays inside, on a surface or in the air, in a known state. The clock is the test's own.
const { test, assert, MASCOTS, settings, PLAYFUL, seeded, C, W, H, TOP, WORLD, FLOOR, mind, headOK, petOn, glue, ev } = require("./pet-harness.cjs");

// inside: its body in the window, its head under the title bar, its place a number
function inside(m, what = "") {
  assert.ok(Number.isFinite(m.p.x) && Number.isFinite(m.p.y) && Number.isFinite(m.p.drawX), `${what} ${m.state.name}: NaN`);
  if (!m.here || m.state.data.off) return;
  assert.ok(m.p.x >= m.b.minX - 0.01 && m.p.x <= m.b.maxX + 0.01, `${what} ${m.state.name}:${m.state.phase} past a wall at ${m.p.x} (${m.b.minX}–${m.b.maxX})`);
  assert.ok(m.p.y <= m.b.maxY + 0.01, `${what} ${m.state.name} under the floor at ${m.p.y}`);
  assert.ok(m.p.y - m.b.h >= m.world.safe.top - 0.01, `${what} ${m.state.name}:${m.state.phase} head over the title bar at ${m.p.y - m.b.h}`);
}
// grounded: not in the air, its feet on a surface there is
function grounded(m, what = "") {
  assert.ok(!m.air && !m.held, `${what} still in the air: ${m.state.name}:${m.state.phase}`);
  const s = m.surface(); assert.ok(s, `${what} ${m.state.name} on no surface`);
  assert.equal(m.p.y, s.y, `${what} not on its surface`);
}
const world = (w, h, more = []) => ({ safe: { top: TOP, left: 0, right: w, bottom: h }, mode: "app", surfaces: [{ id: "floor", x0: 0, x1: w, y: h, kind: "floor" }, ...more] });

// rising: the mouse beside it, then up over 3 s to (mx, TOP + 2), shaking a little
const rising = (w, m, mx, hh, size) => { const k = Math.min(1, Math.max(0, (w.t - 1) / 3)); m.moved(mx + Math.sin(w.t * 7) * 3, (hh - size * 1.6) * (1 - k) + (TOP + 2) * k, w.t); };

test("a mouse at either wall, up to the title bar: it leaps straight up or reaches, never into a wall or over the bar", () => {
  for (const size of [48, 96]) for (const mascot of [0, 1]) for (const hh of [400, 800]) for (const [mx, x0] of [[2, 60], [W - 2, W - 60], [620, 600]]) {
    const w = mind({ mascot, prefs: settings(["size_px", size]), world: world(W, hh) }), m = w.on("floor", x0), seen = new Set();
    w.run(14, () => { rising(w, m, mx, hh, size); seen.add(m.state.name); inside(m, `${size}px in ${hh} at ${mx}`); });
    assert.ok(seen.has("pounce"), `${size}px in ${hh} at ${mx}: ${[...seen]}`);
  }
});

test("a mouse higher than it can leap: it sits and reaches up with a paw; as high as it leaps, its head stays under the bar", () => {
  for (const hh of [600, 900]) {
    const w = mind({ prefs: settings(["size_px", 96]), world: world(W, hh) }), m = w.on("floor", 600), seen = new Set();
    let highest = Infinity;
    w.run(14, () => { rising(w, m, 620, hh, 96); seen.add(m.state.name); if (m.air) highest = Math.min(highest, m.p.y - m.b.h); inside(m, `${hh}`); });
    assert.ok(seen.has("reach"), [...seen].join());
    assert.ok(highest >= TOP - 0.01, `its head went to ${highest}`);
  }
  const P = C.PetPhysics, b = P.bounds({ top: TOP, left: 0, right: W, bottom: 900 }, 96, { hw: 0.33, h: 0.95 });
  assert.equal(P.solveArc({ x0: 600, y0: 900, x1: 620, y1: TOP + 10, arc: 80, b }), null, "the head cannot be under a target that high");
  const a = P.solveArc({ x0: 600, y0: 900, x1: 640, y1: 900, arc: 5000, b });
  assert.ok(a.apexY >= b.minY + 2 - 1e-6, "asked for a leap through the roof: its top is the safe room's");
});

test("a jump with no height left (the window flattened under it) goes along the line, never under the floor", () => {
  const P = C.PetPhysics, b = P.bounds({ top: TOP, left: 0, right: 1100, bottom: 210 }, 48, { hw: 0.31, h: 0.8 });
  for (const [y0, y1, arc] of [[210, 210, 0], [210, 210, 40], [b.minY, b.minY, 10], [200, 210, 0]]) {
    const a = P.solveArc({ x0: 70, y0, x1: 180, y1, arc, b });
    for (let t = 0; t <= a.T + 1e-9; t += a.T / 50 || 1) { const p = P.arcAt(a, t); assert.ok(p.y <= Math.max(y0, y1) + 1e-6 && p.y >= b.minY - 1e-6, `${y0}→${y1} arc ${arc}: at ${t} y ${p.y}`); if (!a.T) break; }
  }
  // the arc worked out anew from the floor itself, in a window gone as low as its feet
  const was = P.solveArc({ x0: 34, y0: 832, x1: 180, y1: 832, arc: 400, b: P.bounds({ top: TOP, left: 0, right: 406, bottom: 832 }, 48) });
  const re = P.rearc(was, 0.25, b, { x: 180, y: 210 });
  for (let t = 0; t <= re.T + 1e-9; t += re.T / 50) assert.ok(P.arcAt(re, t).y <= 210 + 1e-6, `under the floor at ${t}`);
  const fallback = P.rearc({ ...was, apexY: 900 }, 0.25, P.bounds({ top: TOP, left: 0, right: 406, bottom: 60 }, 48), null);
  for (let t = 0; t <= fallback.T + 1e-9; t += fallback.T / 20 || 1) { assert.ok(P.arcAt(fallback, t).y <= 60 + 1e-6); if (!fallback.T) break; }
});

test("a tiny window resized twenty times and more while it walks and flies: inside at every step, then on the ground", () => {
  const sizes = [[180, 140], [120, 100], [1200, 800], [300, 200], [180, 140], [640, 480], [120, 100], [900, 300], [200, 160], [1200, 800]];
  for (const size of [32, 48, 96]) for (const start of ["walk", "pounce", "fall", "drag", "sit"]) {
    const w = mind({ prefs: settings(["size_px", size], ...PLAYFUL) }), m = w.on("a", 500), r = seeded(size + start.length);
    if (start === "walk") m.transition({ name: "walk", to: m.p.x + 150, intent: "wander" }, true);
    if (start === "pounce") m.transition({ name: "pounce", x1: m.p.x + 60, arc: 120 }, true);
    if (start === "fall") m.transition({ name: "fall", vx: 200 }, true);
    if (start === "drag") m.grab(500, 500);
    for (let i = 0; i < 25; i++) {
      const [ww, hh] = sizes[i % sizes.length], ledge = r() < 0.5 && ww > 200 ? [{ id: "a", x0: ww * 0.2, x1: ww * 0.7, y: hh * 0.7, kind: "ledge" }] : [];
      m.setWorld(world(ww, hh, ledge));
      if (start === "drag") m.dragTo(r() * ww * 2 - ww / 2, r() * hh * 2 - hh / 2, w.t * 1000);
      inside(m, `${size}px ${start} → ${ww}×${hh}`);
      w.run(0.03 + r() * 0.1, () => { inside(m, `${size}px ${start} in ${ww}×${hh}`); });
      if (!m.here && C.PetPhysics.roomy(m.world.safe, size)) assert.ok(m.come(1), `${size}px does not come into a ${ww}×${hh} window it fits in`);
    }
    if (m.held) m.drop(w.t * 1000);
    m.setWorld(world(180, 140));
    if (!m.here) m.come(1);
    w.run(4, () => inside(m, `${size}px ${start} settling`));
    if (m.here && !m.state.data.off && m.state.name !== "walk") grounded(m, `${size}px ${start}`);
  }
});

test("too small for it, it goes, and does not come into a window it cannot stand in", () => {
  const w = mind({ prefs: settings(["size_px", 96]) }), m = w.on("floor", 500);
  m.setWorld(world(120, 100));
  assert.equal(m.here, false);
  assert.equal(m.come(1), false);
  w.run(2); assert.equal(m.state.name, "away");
});

test("a mouse swept over it again and again startles it once in six seconds, and it does not flicker between states", () => {
  for (const mascot of [0, 1]) {
    const w = mind({ mascot, world: FLOOR }), m = w.on("floor", 600), starts = [];
    let changes = 0, was = m.state.name;
    w.run(20, () => {
      const x = 600 + Math.sin(w.t * 14) * 160; m.moved(x, H - 30, w.t);
      if (m.state.name === "startled" && was !== "startled") starts.push(w.t);
      if (m.state.name !== was) changes++;
      was = m.state.name; inside(m);
    });
    assert.ok(starts.length >= 2 && starts.length <= 4, `startled ${starts.length} times in 20 s`);
    for (let i = 1; i < starts.length; i++) assert.ok(starts[i] - starts[i - 1] >= 6 - 1e-6, `startled again after ${starts[i] - starts[i - 1]} s`);
    assert.ok(changes < 60, `${changes} changes of state in 20 s`);
  }
});

test("carried far out of the window on any side and let go there: it falls inside and lands on what is under it", () => {
  for (const [x, y] of [[-200, -100], [W + 300, H + 200], [-200, H + 200], [W + 300, -100], [W / 2, -500]]) for (const at of ["floor", "a", "b"]) {
    const w = mind(), m = w.on(at), r = seeded(x + y);
    m.grab(m.p.x, m.p.y - 20);
    for (let i = 0; i <= 30; i++) { m.dragTo(m.p.x + (x - m.p.x) * i / 30 + r() * 4, m.p.y - 20 + (y - m.p.y) * i / 30, w.t * 1000); w.run(1 / 60); inside(m, "carried"); }
    m.drop(w.t * 1000);
    assert.ok(w.run(5, () => { inside(m, "dropped"); return m.state.name !== "fall"; }), `dropped at ${x},${y}: still falling`);
    w.run(1); grounded(m, `dropped at ${x},${y}`);
  }
});

test("a press that ends out of sight (the pointer's capture lost, or no button down any more) lets it go", () => {
  const w = glue();
  w.ctx.petApply();
  const box = w.ctx.PET.pet.box;
  w.ctx.petDown(ev(50, 50)); w.ctx.petMove(ev(-200, -100));
  assert.deepEqual(w.did, ["grab"]);
  box.on.lostpointercapture(); assert.deepEqual(w.did, ["grab", "drop"], "the capture lost");
  assert.equal(w.ctx.PET.press, null);
  box.on.lostpointercapture(); assert.equal(w.did.length, 2, "dropped once");
  w.ctx.petDown(ev(50, 50)); w.ctx.petMove(ev(W + 300, H + 200)); w.ctx.petMove(ev(W + 310, H + 210, { buttons: 0 }));
  assert.deepEqual(w.did, ["grab", "drop", "grab", "drop"], "no button any more");
  w.ctx.petUp(); assert.equal(w.did.length, 4, "the late pointerup drops nothing");
});

test("hidden in the middle of a walk or a leap: no timer, nothing drawn, its clock still; seen again it goes on inside", async () => {
  for (const kind of ["walk", "pounce", "sleep"]) {
    const { t, p, doc } = petOn({ prefs: [["movement.follow_mouse_enabled", false]] });
    await new Promise((r) => setImmediate(r));
    p.come(); t.go(3);
    const m = p.mind;
    if (kind === "walk") m.transition({ name: "walk", to: m.p.x + 400, intent: "wander" }, true);
    if (kind === "pounce") m.transition({ name: "pounce", x1: m.p.x + 60, arc: 80 }, true);
    if (kind === "sleep") { m.setActive(false); p.loop.poke(); t.go(10); assert.equal(m.state.name, "sleep"); }
    t.go(0.7);
    const draws = p.render.draws, now = p.loop.now, wakes = p.loop.wakeups;
    doc.hidden = true; doc.fire("visibilitychange");
    for (let i = 0; i < 6; i++) { t.go(10); assert.equal(t.pending(), 0, `${kind}: a timer while hidden`); }
    assert.equal(p.render.draws, draws, `${kind}: drawn while hidden`); assert.equal(p.loop.wakeups, wakes); assert.equal(p.loop.now, now);
    doc.hidden = false; doc.fire("visibilitychange"); t.go(0.05);
    assert.ok(t.pending() <= 1);
    for (let i = 0; i < 300; i++) { t.go(1 / 60); inside(m, kind); assert.ok(t.pending() <= 1); }
    if (kind !== "sleep") assert.ok(p.render.draws > draws, `${kind}: not drawn again once seen`);
  }
});

test("fuzz, long: 60 000 random events on three seeds; every state ends by its watchdog, the order of priority holds", () => {
  const { PRIO, WATCHDOG, allowed } = C.PetFSM;
  for (const seed of [21, 22, 23]) {
    const r = seeded(seed), w = mind({ seed, prefs: settings(...PLAYFUL, ["size_px", [32, 48, 96][seed % 3]]) }), m = w.m;
    m.come(1);
    let since = 0, name = m.state.name, refused = 0;
    for (let i = 0; i < 20000; i++) {
      const k = Math.floor(r() * 16), before = { name: m.state.name, phase: m.state.phase, data: m.state.data };
      if (k === 0) m.moved(r() * W, TOP + r() * (H - TOP), w.t); else if (k === 1) m.called(r() * W, r() * H);
      else if (k === 2) m.request(["cheer", "alarm", "pet"][Math.floor(r() * 3)]); else if (k === 3 && r() < 0.3) m.grab(r() * W, r() * H);
      else if (k === 4) m.dragTo(r() * W * 1.6 - 300, r() * H * 1.6 - 300, w.t * 1000); else if (k === 5) m.drop(w.t * 1000);
      else if (k === 6) m.setActive(r() < 0.7); else if (k === 7 && !m.here) m.come(); else if (k === 8 && r() < 0.02) m.leave();
      else if (k === 9 && r() < 0.1) m.setWorld(world(200 + r() * 1000, 160 + r() * 700, r() < 0.5 ? [{ id: "a", x0: 100, x1: 500, y: 150, kind: "ledge" }] : []));
      else if (k === 10) { // asked from outside, any state: it goes only where the order of priority lets it
        const names = Object.keys(PRIO).filter((n) => n !== "drag"), want = names[Math.floor(r() * names.length)], ok = m.here && m.transition({ name: want, to: m.p.x + 40, intent: "wander", x1: m.p.x, arc: 30 });
        if (ok) assert.ok(allowed(before, { name: want }), `${before.name}:${before.phase} → ${want} let in`); else refused++;
      }
      w.t += r() * 0.25; m.tick(w.t);
      if (m.state.name !== name || m.state.since > since + 1e-9) {
        if (m.state.name !== name) assert.ok(w.t - since <= WATCHDOG[name] + 0.35, `${name} lasted ${w.t - since} s`);
        name = m.state.name; since = m.state.since;
      }
      assert.ok(m.state.name in PRIO, m.state.name);
      assert.ok(m.nextDeadline() > m.now - 1e-9 && m.nextDeadline() < Infinity || !m.here || m.fps() === 0 || m.state.until === Infinity);
      inside(m, `seed ${seed} #${i}`);
    }
    assert.ok(refused > 100, "the order of priority never said no");
    // left alone afterwards, it comes to rest on a surface
    if (m.held) m.drop(w.t * 1000);
    m.setActive(true); m.setWorld(structuredClone(WORLD)); if (!m.here) m.come(1);
    for (let i = 0; i < 40 * 60; i++) { w.t += 1 / 60; m.tick(w.t); inside(m, `seed ${seed} after`); }
    if (m.here && !m.state.data.off && !m.air) grounded(m, `seed ${seed} after`);
  }
});

test("a mouse hovering over it, to and fro by less than half its size: it neither turns round nor walks off", () => {
  for (const mascot of [0, 1]) for (const size of [48, 96]) {
    const w = mind({ mascot, prefs: settings(["size_px", size]), world: FLOOR }), m = w.on("floor", 600);
    let turns = 0, was = m.state.name;
    w.run(10, () => { m.moved(600 + Math.sin(w.t * 6) * size * 0.4, H - size * 0.4, w.t); if (m.state.name === "turn" && was !== "turn") turns++; was = m.state.name; });
    assert.ok(turns <= 1, `${MASCOTS[mascot].id} ${size}px turned ${turns} times`);
    assert.ok(Math.abs(m.p.x - 600) < size, `walked off to ${m.p.x}`);
  }
});

test("datacc opened and closed ten times: it never runs away, lands on the floor or the panel's bar, its bridge follows", async () => {
  const frame = { left: 260, top: 88, right: W, bottom: H, width: W - 260, height: H - 88 };
  const { t, p, xp, doc } = petOn({ explorer: false, frames: [frame], prefs: [["movement.follow_mouse_enabled", false]] });
  await new Promise((r) => setImmediate(r));
  p.come(); t.go(4);
  const m = p.mind, ons = () => t.posted.filter(([x]) => x.type === "rihtim-pet-on").length, offs = () => t.posted.filter(([x]) => x.type === "rihtim-pet-off").length;
  for (let i = 0; i < 10; i++) {
    xp.classList.remove("hidden"); p.world.dirty(0); t.go(3);
    assert.equal(p.world.snapshot().mode, "datacc"); assert.ok(m.here, `run away at the ${i + 1}. opening`);
    for (let k = 0; k < 60; k++) { t.go(1 / 20); inside(m, "datacc"); }
    if (!m.air && m.state.name !== "walk") assert.ok(["floor"].includes(m.p.surfaceId) || m.surface()?.y === 88, `on ${m.p.surfaceId}`);
    assert.equal(p.world.bridgeOn, true);
    xp.classList.add("hidden"); p.world.dirty(0); t.go(3);
    assert.equal(p.world.snapshot().mode, "app"); assert.ok(m.here); assert.equal(p.world.bridgeOn, false);
  }
  assert.equal(ons(), 10); assert.equal(offs(), 10);
  xp.classList.remove("hidden"); p.world.dirty(0); t.go(3); assert.equal(p.world.bridgeOn, true);
  doc.hidden = true; doc.fire("visibilitychange"); assert.equal(p.world.bridgeOn, false, "the frame still told while hidden");
  doc.hidden = false; doc.fire("visibilitychange"); t.go(0.2); assert.equal(p.world.bridgeOn, true);
});

test("the mascot changed back and forth twenty times: one sheet in memory, the old one closed, a late sheet let go", async () => {
  const { t, p } = petOn(); await new Promise((r) => setImmediate(r));
  for (let i = 0; i < 20; i++) {
    const k = (i + 1) % 2;
    p.set(settings(["selected_mascot", MASCOTS[k].id]), MASCOTS[k]); await new Promise((r) => setImmediate(r));
    assert.equal(p.atlas.mascot, MASCOTS[k].id); assert.equal(t.closed, i + 1, `${i + 1}. change: ${t.closed} closed`);
  }
  // two changes before the first sheet is made: the one no longer wanted is closed as it comes
  p.set(settings(["selected_mascot", MASCOTS[1].id]), MASCOTS[1]); p.set(settings(["selected_mascot", MASCOTS[0].id]), MASCOTS[0]);
  await new Promise((r) => setImmediate(r));
  assert.equal(p.atlas.mascot, MASCOTS[0].id); assert.equal(t.closed, 22);
  p.end(); assert.equal(p.atlas.bitmap, null); assert.equal(t.closed, 23, "ended, its sheet is let go");
  assert.equal(t.pending(), 0, "ended, a timer is left");
});

test("hidden for an hour, then datacc opened or the window left: it sees it as soon as ever, its clock and the window's one", async () => {
  const frame = { left: 260, top: 88, right: W, bottom: H, width: W - 260, height: H - 88 };
  const { t, p, xp, doc, win } = petOn({ explorer: false, frames: [frame], prefs: [["movement.follow_mouse_enabled", false]] });
  await new Promise((r) => setImmediate(r));
  p.come(); t.go(4);
  doc.hidden = true; doc.fire("visibilitychange"); t.go(3600);
  doc.hidden = false; doc.fire("visibilitychange"); t.go(1);
  xp.classList.remove("hidden"); p.world.dirty(0); t.go(0.6);
  assert.equal(p.world.snapshot().mode, "datacc", "datacc opened after the hour not seen in 0.6 s");
  assert.equal(p.world.bridgeOn, true);
  // the window left: 300 ms to see whether datacc's frame took the focus, then 2.5 s, and it curls up
  t.focus = false; win.fire("blur"); t.go(4);
  assert.ok(["curl", "sleep"].includes(p.mind.state.name), `${p.mind.state.name} 4 s after the window was left`);
});
