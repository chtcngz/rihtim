// Run with node --test cmd/rihtim-desktop/tests/pet.test.cjs
// The mascot on the window: its feet stay on what they stand on, it follows the mouse, sleeps, is carried, sent
// away and comes back, and knows a crash from a stop. The clock is the test's own; nothing is drawn.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const read = (f) => readFileSync(path.join(__dirname, "../frontend", f), "utf8");
// The registry and the settings as internal/pet serves them
const pet = path.join(__dirname, "../../../internal/pet");
const json = (f) => JSON.parse(readFileSync(path.join(pet, f), "utf8"));
const MASCOTS = json("assets/mascots.json").mascots.map((m) => ({ ...m, sprites: json(m.sprites_manifest) }));
const SETTINGS = json("testdata/pet_config.example.json");
SETTINGS.size_px = 48; // the example has the largest; the surfaces below are made for this one
Object.assign(SETTINGS.movement, { wander_enabled: true, follow_mouse_enabled: true }); // later than the example
const settings = (...changes) => { const s = structuredClone(SETTINGS); for (const [p, v] of changes) { const at = p.split("."), k = at.pop(); at.reduce((o, n) => o[n], s)[k] = v; } return s; };
const PLAYFUL = [["movement.min_idle_sec", 1], ["movement.max_idle_sec", 2], ["movement.jump_interval_min_sec", 1], ["movement.jump_interval_max_sec", 3]];

const W = 1200, H = 800;
const SCREEN = [["a", 300, 560, 200], ["b", 570, 700, 201], ["c", 300, 1200, 330], ["d", 0, 260, 480], ["small", 720, 750, 260], ["e", 500, 900, 560]].map(([el, x0, x1, y]) => ({ el, x0, x1, y }));

function element() { return { style: {}, classList: { toggle(name, yes) { this[name] = yes; }, add() {}, remove() {} }, setAttribute() {}, append() {}, addEventListener() {}, remove() { this.removed = true; }, getContext() { return this.g ||= { did: [], setTransform(...a) { this.at = a; }, clearRect() { this.did = []; }, drawImage(...a) { this.did.push({ at: this.at, a }); } }; } }; }
function world({ edges = SCREEN, prefs = settings(), mascot = MASCOTS[0], things = [] } = {}) {
  const w = { t: 1000, edges, things }; // things: what is to be read or pressed, as [x0, y0, x1, y1]
  const ctx = vm.createContext({ console, Math, innerWidth: W, innerHeight: H, performance: { now: () => w.t }, requestAnimationFrame: () => 1, cancelAnimationFrame() {}, setTimeout: () => 1, clearTimeout() {}, document: { createElement: element, body: element() } });
  ctx.self = ctx;
  ctx.Image = class { set src(v) { w.src = v; this.onload(); } };
  vm.runInContext(read("pet-brain.js"), ctx);
  w.ctx = ctx;
  const c = w.pet = new ctx.Pet({ edges: () => w.edges && w.edges.map((e) => ({ ...e })), edge: (el) => w.edges ? { ...w.edges.find((e) => e.el === el) || { none: 1 } } : undefined, prefs, mascot,
    free: (x0, y0, x1, y1) => !w.things.some((r) => r[2] > x0 && r[0] < x1 && r[3] > y0 && r[1] < y1) });
  const edge = c.edgeOf;
  c.edgeOf = (el) => { const e = edge(el); return e && e.none ? null : e; };
  w.run = (s, each) => { for (let i = 0; i < s * 60 && c.here; i++) { w.t += 1000 / 60; c.tick(1 / 60); if (!c.here) return false; c.paint(); if (each && each()) return true; } return false; };
  // standing in the middle of one surface, with nothing to do; live: with its own life
  w.on = (el, live) => { c.come(); c.entering = false; c.scan(); c.run = c.runs.find((r) => r.el === el); c.x = c.hold((c.run.x0 + c.run.x1) / 2); c.y = c.run.y; c.play("idle"); c.think(live ? c.live() : (function* () { yield () => false; })()); return c; };
  return w;
}
// its feet, as the frame shown has them
function feet(c) { const [a, b] = c.frame().foot_span_x_ratio, [l, r] = c.dir > 0 ? [a, b] : [1 - b, 1 - a]; return [c.x + (l - .5) * c.size, c.x + (r - .5) * c.size]; }

test("petClamp keeps the feet of every frame of every mascot on the surface, whichever way it looks", () => {
  const { ctx } = world();
  for (const m of MASCOTS) for (const size of [32, 48, 72, 96]) {
    const span = ctx.petFeet(m.sprites), width = Math.max(56, size * 1.15), surface = { x0: 100, x1: 100 + width, y: 300 };
    assert.equal(ctx.petFits([surface, { ...surface, x1: surface.x1 - 1 }], size, 56, W, H).length, 1, "narrower is no ground");
    for (let x = 0; x < 400; x += 3) {
      const at = ctx.petClamp(x, surface, size, span, 6);
      for (const f of m.sprites.frames.filter((f) => f.ground_aligned)) for (const [a, b] of [f.foot_span_x_ratio, [1 - f.foot_span_x_ratio[1], 1 - f.foot_span_x_ratio[0]]]) {
        assert.ok(at + (a - .5) * size >= surface.x0 + 5.99 && at + (b - .5) * size <= surface.x1 - 5.99, `${m.id} ${f.id} at ${size} px stands over the end`);
      }
    }
  }
});

test("for ten minutes its feet are on the ground, never beside it, with both mascots", () => {
  for (const mascot of MASCOTS) for (const prefs of [settings(), settings(...PLAYFUL), settings(...PLAYFUL, ["size_px", 96])]) {
    const w = world({ mascot, prefs }), c = w.pet, seen = new Set(), on = new Set();
    c.come();
    w.run(600, () => {
      seen.add(c.anim);
      assert.ok(Number.isFinite(c.x) && Number.isFinite(c.y));
      if (c.air || c.coming()) return;
      on.add(c.run.el);
      assert.equal(c.y, c.run.y, `${c.anim}: not on its ground`);
      const [a, b] = feet(c);
      assert.ok(a >= c.run.x0 + 5.9 && b <= c.run.x1 - 5.9, `${mascot.id} ${c.anim}: feet ${a}..${b} on ${c.run.x0}..${c.run.x1}`);
      assert.notEqual(c.run.el, "small");
    });
    for (const a of ["idle", "walk", "stretch"]) assert.ok(seen.has(a), `never ${a}`);
    if (prefs.movement.max_idle_sec === 2) assert.ok(seen.has("jump_prepare") && seen.has("jump_air") && seen.has("land") && on.size > 1, [...seen].join());
  }
});

test("a jump is an arc not farther than the settings allow, and lands on the other surface", () => {
  const w = world({ prefs: settings(...PLAYFUL) }), c = w.on("c", true);
  let from = null, jumps = 0, top = 0;
  w.run(400, () => {
    if (c.air && !from) { from = [c.air.x0, c.air.y0]; const d = Math.hypot(c.air.x1 - from[0], c.air.to.y - from[1]); jumps++; top = c.y; assert.ok(d <= 280.01, `jumped ${d} px`); }
    if (c.air) top = Math.min(top, c.y);
    if (!c.air && from) { assert.ok(top < Math.min(from[1], c.y) - 8, "no arc"); from = null; }
  });
  assert.ok(jumps > 5, `${jumps} jumps`);
});

test("walking, a paw on the ground stays where it is, whatever the size and the speed set, and it rises and sits down", () => {
  for (const mascot of MASCOTS) for (const [size, speed] of [[32, 30], [48, 38], [96, 60]]) {
    const w = world({ mascot, prefs: settings(["size_px", size], ["movement.walk_speed_px_per_sec", speed], ["movement.follow_mouse_enabled", false]) }), c = w.on("c"), n = mascot.sprites.animations.walk.frames.length, stride = mascot.sprites.animations.walk.stride_ratio * size, seen = [], shown = new Set();
    c.dir = 1; c.think((function* () { yield* c.walk(c.x + size * 3); yield () => false; })());
    let x = c.x, far = 0, turns = 0, last = 0;
    w.run(20, () => {
      if (seen.at(-1) !== c.anim) seen.push(c.anim);
      if (c.anim !== "walk") return;
      const i = c.mascot.sprites.animations.walk.frames.indexOf(c.frame().id); shown.add(i);
      turns += (i - last + n) % n; last = i; far += c.x - x; x = c.x;
      assert.ok(Math.abs(far / stride * n - turns) < 1.6, `${size} px: ${turns} pictures in ${far} px`);
    });
    assert.equal(shown.size, n, "every picture of the stride is shown");
    assert.deepEqual(seen, ["rise", "walk", "sit", "idle"]);
  }
});

test("it never looks the other way at once: it goes round, by three pictures at least", () => {
  for (const mascot of MASCOTS) {
    const w = world({ mascot, prefs: settings(...PLAYFUL, ["size_px", 96]) }), c = w.pet, since = []; let dir = 0, turns = 0;
    c.come(); dir = c.dir;
    w.run(500, () => {
      if (w.t % 9000 < 4000) c.moved(600 + 400 * Math.sin(w.t / 1500), 300 + 150 * Math.sin(w.t / 2300));
      if (c.dir !== dir) { turns++; assert.equal(since.at(-1), "turn_1", `${since.slice(-3)}: it was not seen from the front`); assert.equal(since.at(-2), "turn_0"); assert.equal(c.frame().id, "turn_0"); }
      dir = c.dir; if (since.at(-1) !== c.frame().id) since.push(c.frame().id);
    });
    assert.ok(turns > 10, `${turns} turns`);
  }
});

test("walking, its tail stands up and swings from side to side", () => {
  const w = world({ prefs: settings(["size_px", 96], ["movement.follow_mouse_enabled", false]) }), c = w.on("c"), tips = [];
  c.think((function* () { for (;;) { yield* c.walk(c.hold(1e6)); yield* c.walk(c.hold(-1e6)); } })()); w.run(2);
  w.run(20, () => { if (c.anim !== "walk") return; const s = slices(c); assert.ok(s[0].y - s.at(-1).y > c.strip.width * .75, "it hangs"); tips.push(s.at(-1).x - s[0].x); });
  assert.ok(Math.max(...tips) - Math.min(...tips) > c.strip.width * .25, `its tip moves ${Math.max(...tips) - Math.min(...tips)} px`);
});

// Where the tail's slices are, from the root to the tip, in the picture's pixels
const slices = (c) => c.pic.g.did.filter((d) => d.a[0] === c.strip).map((d) => ({ x: d.at[4], y: d.at[5], turn: Math.atan2(d.at[1], d.at[0]) }));

test("held over it, the mouse is jumped at: on the ground it never moves without walking, and its paws come near the mouse", () => {
  for (const mascot of MASCOTS) for (const size of [48, 96]) for (const off of [0, 60, -80]) {
    const w = world({ mascot, prefs: settings(["size_px", size]), edges: [["c", 100, 1100, 600]].map(([el, x0, x1, y]) => ({ el, x0, x1, y })) }), c = w.on("c", true);
    const mx = c.x + off, my = 600 - size * 2.2; let x = c.x, air = 0, walked = false, jumps = 0, best = 1e9;
    w.run(9, () => {
      c.moved(mx + Math.sin(w.t / 400) * 6, my);
      if (!c.air && !air && c.anim !== "walk" && !walked) assert.ok(Math.abs(c.x - x) < .01, `it slides, ${c.anim}, by ${c.x - x}`);
      if (c.air && !air) jumps++;
      if (c.air) best = Math.min(best, Math.hypot(c.x + c.dir * size * .4 - mx, c.y - size * .85 - my));
      air = c.air; x = c.x; walked = c.anim === "walk";
    });
    assert.ok(jumps >= 2, `${size} px, ${off}: ${jumps} jumps in 9 s`);
    assert.ok(best < size * .55, `${size} px, ${off}: its paws were ${best} px from the mouse`);
  }
  const tame = world({ prefs: settings(["movement.jump_enabled", false]) }), t = tame.on("c", true);
  tame.run(6, () => { t.moved(t.x, 330 - 110); assert.ok(!t.air, "told not to jump"); });
});

// a busy screen: rows with a text on each, tabs above, and only a part of them with nothing over it
const BUSY = { edges: [{ el: "tabs", x0: 240, x1: 900, y: 170 }, ...Array.from({ length: 9 }, (_, i) => ({ el: "row" + i, x0: 240, x1: 1100, y: 300 + i * 40 })), { el: "c", x0: 240, x1: 1100, y: 700 }], things: [[240, 60, 600, 160], ...Array.from({ length: 9 }, (_, i) => [240, 304 + i * 40, 1100, 330 + i * 40])] };

test("the mouse goes up while it follows: up it goes on what is there, on a row full of text for a moment, on the tabs to stay", () => {
  for (const size of [48, 96]) {
    const prefs = settings(["size_px", size]), w = world({ ...BUSY, prefs }), c = w.on("c"); c.x = 750;
    const play = (y, s, until) => w.run(s, () => { c.moved(750 + Math.sin(w.t / 400) * 6, y); return until(); });
    assert.ok(play(700 - size * 1.4, 5, () => !c.air && /^row/.test(c.run.el)), `${size} px: on ${c.run.el}, ${c.anim}`);
    assert.ok(play(c.y - 10, 12, () => c.clear(c.x) && !c.air), `${size} px: it stays in front of the text`);
    const t = world({ ...BUSY, prefs, edges: BUSY.edges.map((e) => e.el === "c" ? { ...e, y: 170 + size * 4.5 } : e), things: [[240, 60, 600, 160]] }), d = t.on("c"); d.x = 750; d.moved(760, d.y - 30); t.run(.3);
    assert.ok(d.following);
    assert.ok(t.run(12, () => { d.moved(750 + Math.sin(t.t / 400) * 6, 165); return !d.air && d.run.el === "tabs"; }), `${size} px: not on the tabs, ${d.anim} on ${d.run.el}`);
  }
});

test("wherever the mouse rests it settles: no getting up and sitting down again, no hopping to and fro", () => {
  const edges = [["tabs", 240, 900, 170], ["card", 300, 1100, 330], ["button", 950, 1020, 420], ["low", 300, 1100, 560]].map(([el, x0, x1, y]) => ({ el, x0, x1, y })), prefs = settings(["size_px", 96]);
  for (const el of ["tabs", "card", "low"]) for (const things of [[], [[240, 60, 600, 150], [300, 340, 900, 480], [300, 570, 800, 700]]]) for (let mx = 250; mx < 1150; mx += 90) for (const dy of [-30, 20, 60, 110, 200, 350]) {
    const w = world({ prefs, edges, things }), c = w.on(el, true), y = c.y + dy; let steps = 0, turns = 0, leaps = 0, dir = c.dir, was = "", air = null;
    w.run(10, () => { c.moved(mx + 4 * Math.sin(w.t / 300), y); if (c.anim === "rise" && was !== "rise") steps++; was = c.anim; if (c.dir !== dir) { turns++; dir = c.dir; } if (c.air && !air && c.air.to !== c.run) leaps++; air = c.air; });
    assert.ok(steps <= 4 && turns <= 5 && leaps <= 3, `${el}, mouse at ${mx}, ${dy}: got up ${steps} times, turned ${turns}, leapt ${leaps}`);
  }
});

test("on a small button it only sits, and only when the mouse calls it there", () => {
  const edges = [{ el: "button", x0: 600, x1: 664, y: 500 }, { el: "c", x0: 100, x1: 1100, y: 700 }], prefs = settings(["size_px", 96], ...PLAYFUL), alone = world({ edges, prefs }), a = alone.on("c", true);
  alone.run(120, () => { assert.notEqual(a.run.el, "button"); });
  const w = world({ edges, prefs }), c = w.on("c"); c.x = 520; assert.ok(c.called(632, 498)); assert.ok(w.run(5, () => !c.air && c.run.el === "button"), "not on the button"); assert.equal(c.x, 632); c.think(c.live());
  w.run(20, () => { if (c.run.el === "button" && !c.air) assert.ok(!["walk", "stretch", "sleep"].includes(c.anim), c.anim); }); assert.notEqual(c.run.el, "button", "it stays there for ever");
});

test("a click over it calls it: on the ground there, or up at the click; asleep and tired of jumping too, not when told not to", () => {
  const prefs = settings(["size_px", 96]), w = world({ edges: [{ el: "c", x0: 100, x1: 1100, y: 700 }], prefs }), c = w.on("c", true); let best = 1e9;
  c.noFollow = 10; w.run(1); assert.ok(c.called(c.x + 120, 480));
  assert.ok(w.run(2, () => c.air), "it does not jump"); const x = c.mouse.x;
  w.run(1, () => { best = Math.min(best, Math.hypot(c.x + c.dir * 96 * .4 - x, c.y - 96 * .85 - 480)); return !c.air; }); assert.ok(best < 60, `${best} px from the click`);
  w.run(2); c.think(c.sleep()); w.run(3); assert.ok(c.asleep()); assert.ok(c.called(c.x - 30, 560)); assert.ok(w.run(3, () => c.air), "asleep it does not hear");
  w.run(4); assert.equal(c.called(c.x, 690), false, "on it, not over it"); assert.equal(c.called(c.x + 600, 500), false, "too far away"); assert.equal(c.called(c.x, 120), false, "far up, and nothing to stand on there");
  const t = world({ ...BUSY, things: [[240, 60, 600, 160]], prefs }), d = t.on("row6", true); d.x = 700; t.run(.5); assert.ok(d.called(720, 172)); assert.ok(t.run(4, () => !d.air && d.run.el === "tabs"), `on ${d.run.el}`);
  assert.equal(world({ prefs: settings(["movement.follow_mouse_enabled", false]) }).on("c").called(700, 250), false);
  const n = world({ prefs: settings(["movement.jump_enabled", false]) }), e = n.on("c", true); e.called(e.x + 60, 250); n.run(4, () => { assert.ok(!e.air); });
});

test("after some jumps in vain it has had enough, and licks its paw", () => {
  const w = world({ edges: [{ el: "c", x0: 100, x1: 1100, y: 600 }] }), c = w.on("c", true), seen = [];
  assert.ok(w.run(60, () => { c.moved(c.x + Math.sin(w.t / 400) * 6, 500); if (seen.at(-1) !== c.anim) seen.push(c.anim); return c.anim === "lick"; }), seen.join());
  assert.ok(seen.filter((a) => a === "jump_air").length < 12);
});

test("now and then it licks its paw and wipes its face, not when that is switched off", () => {
  const w = world(), c = w.on("c", true), ids = new Set(); let n = 0, was = "";
  w.run(400, () => { if (c.anim === "lick") { ids.add(c.frame().id); if (was !== "lick") n++; } was = c.anim; });
  assert.ok(n >= 2 && n < 12, `${n} times in 400 s`);
  for (const id of ["lick_0", "lick_1", "lick_2", "lick_3", "rub_0", "rub_2"]) assert.ok(ids.has(id), `no ${id}`);
  const off = world({ prefs: settings(["behaviors.stretch_enabled", false]) }), o = off.on("c", true);
  off.run(300, () => { assert.notEqual(o.anim, "lick"); });
});

test("sitting it is the same cat in every picture: its behind stays where it was when it looks up, yawns, waves or washes", () => {
  for (const m of MASCOTS) {
    const at = (id) => m.sprites.frames.find((f) => f.id === id), sits = ["idle_sit_0", "curious_watch_0", "yawn_0", "dismiss_wave_0", "lick_0", "lick_2", "rub_1"].map(at), [x, y] = sits[0].tail_root;
    assert.ok(x < .4, "its behind is where it is as it walks");
    for (const f of sits) { assert.ok(Math.abs(f.tail_root[0] - x) < .05 && Math.abs(f.tail_root[1] - y) < .05, `${m.id} ${f.id}: ${f.tail_root}`); for (const i of [0, 1]) assert.ok(Math.abs(f.foot_span_x_ratio[i] - sits[0].foot_span_x_ratio[i]) < .1, `${m.id} ${f.id}: ${f.foot_span_x_ratio}`); }
  }
});

test("the tail is one piece and swings from its root to its tip, no two swings alike, with rests between", () => {
  for (const mascot of MASCOTS) {
    const w = world({ mascot, prefs: settings(["size_px", 96], ["movement.follow_mouse_enabled", false]) }), c = w.on("c"), root = [], tip = [];
    let still = 0;
    c.think((function* () { yield* c.sit(1e6); })()); c.sits = "up"; w.run(3);
    w.run(120, () => {
      const s = slices(c), step = c.strip.width / s.length;
      for (let i = 1; i < s.length; i++) { assert.ok(Math.abs(Math.hypot(s[i].x - s[i - 1].x, s[i].y - s[i - 1].y) - step) < .01, "a hole in it"); const bend = Math.atan2(Math.sin(s[i].turn - s[i - 1].turn), Math.cos(s[i].turn - s[i - 1].turn)); assert.ok(Math.abs(bend) < .5, `a kink of ${bend}`); }
      assert.ok(s.every((q) => q.y <= c.pic.height), "it goes under the ground");
      root.push((s[0].turn + 7) % (2 * Math.PI)); tip.push((s.at(-1).turn + 7) % (2 * Math.PI)); if (c.tail.still()) still++;
    });
    const span = (a) => Math.max(...a) - Math.min(...a), ends = tip.filter((v, i) => i > 1 && (v - tip[i - 1]) * (tip[i - 1] - tip[i - 2]) < 0).map((v) => v.toFixed(2));
    assert.ok(span(tip) > .6 && span(root) < span(tip) / 2, `root ${span(root)}, tip ${span(tip)}`);
    assert.ok(new Set(ends).size > ends.length * .6, "always the same swing");
    assert.ok(still / 7200 > .25 && still / 7200 < .9, `still for ${still / 72} % of the time`);
  }
});

test("pictures are asked for only as often as something moves", () => {
  const w = world(), c = w.on("c"), asks = [];
  w.ctx.setTimeout = (f, ms) => { asks.push(ms); return 1; };
  const next = () => { c.raf = c.nap = 0; asks.length = 0; c.last = w.t; w.t += 16; c.loop(w.t); return c.raf ? "every frame" : asks.at(-1); };
  c.tail.still = () => true; assert.ok(next() >= 200, "sitting still");
  c.tail.still = () => false; assert.ok(next() >= 40 && next() <= 80, "its tail swings");
  c.think(c.walk(c.x + 300)); w.run(1); assert.equal(c.anim, "walk"); assert.ok(next() >= 40, "walking");
  c.jumpTo(c.x + 60, c.run); assert.equal(next(), "every frame");
});

test("sitting it breathes in a few steps a second, and not at all behind another window", () => {
  const w = world(), c = w.on("c"), drawn = new Set();
  w.run(3.6, () => { drawn.add(c.pic.style.transform); });
  assert.ok(drawn.size > 3 && drawn.size < 9, `${drawn.size} pictures of a breath`);
  c.rest(); w.run(5);
  assert.ok(c.frozen);
});

test("switched off, it neither walks nor jumps by itself", () => {
  const w = world({ prefs: settings(...PLAYFUL, ["movement.wander_enabled", false], ["movement.jump_enabled", false]) }), c = w.on("c", true), x = c.x;
  w.run(120);
  assert.equal(c.x, x);
  const near = world({ prefs: settings(...PLAYFUL, ["movement.jump_enabled", false]) });
  near.on("c", true);
  near.run(200, () => { assert.ok(!near.pet.air); });
});

test("it follows the mouse that comes near, stops beside it, and gives up when it hurries away", () => {
  const w = world(), c = w.on("c"), at = (x, y) => c.moved(x, y);
  let mx = c.x + 330;
  at(mx, 306); w.run(1);
  assert.ok(!c.following, "the mouse is far");
  while (mx > c.x + 100) { mx -= 3; at(mx, 306); w.run(1 / 60); }
  assert.ok(c.following, "the mouse is near");
  const from = c.x;
  for (let i = 0; i < 260; i++) { mx = Math.min(1100, mx + .9); at(mx, 306); w.run(1 / 60); }
  assert.ok(c.x > from + 100, `it went ${c.x - from} px after the mouse`);
  w.run(2);
  assert.ok(Math.abs(c.x - mx) < 80 && Math.abs(c.x - mx) > 48 * .36, `beside the mouse, not under it: ${c.x - mx}`);
  assert.ok(c.following);
  for (let i = 0; i < 6; i++) { mx -= 80; at(mx, 200 - i * 20); w.run(1 / 60); }
  w.run(.3);
  assert.ok(!c.following, "the mouse hurried away");
});

test("it jumps to the surface the mouse is over, and does not follow when that is switched off", () => {
  const w = world(), c = w.on("c");
  c.x = 520;
  c.moved(520, 260); w.run(.2);
  assert.ok(c.following);
  assert.ok(w.run(14, () => { c.moved(440 + Math.sin(w.t / 300) * 4, 176); return c.run.y === 200 && !c.air; }), "it did not come up");
  const off = world({ prefs: settings(["movement.follow_mouse_enabled", false]) });
  off.on("c");
  off.run(5, () => { off.pet.moved(off.pet.x + 40, 300); assert.ok(!off.pet.following); });
});

// texts and buttons over parts of every surface
const THINGS = [[300, 150, 480, 195], [560, 170, 700, 190], [300, 290, 800, 320], [900, 300, 1000, 325], [0, 440, 130, 470], [500, 500, 700, 550], [0, 760, 700, 780]];
const behind = (w) => { const c = w.pet, k = c.mascot.sprites.hitbox, x0 = c.x - c.size * k.body_width_ratio / 2, x1 = c.x + c.size * k.body_width_ratio / 2; return w.things.some((r) => r[2] > x0 && r[0] < x1 && r[3] > c.y - c.size * k.body_height_ratio && r[1] < c.y - 2); };

test("it rests only where nothing to read or press is behind it, and passing something it leaves it the mouse", () => {
  for (const mascot of MASCOTS) {
    const w = world({ mascot, prefs: settings(...PLAYFUL), things: THINGS }), c = w.pet, on = new Set();
    let still = 0, passed = 0;
    c.side = 1; // from the right: the left has one surface nothing can be reached from
    c.come();
    w.run(600, () => {
      if (c.air || c.walking || c.coming()) { still = 0; if (!c.air && behind(w)) passed++; return; }
      still = behind(w) ? still + 1 / 60 : 0;
      if (!still) on.add(c.run.el);
      assert.ok(still < 1.2, `${c.anim} on ${c.run.el} at ${c.x}: in front of something for ${still} s`);
      if (still > .4) assert.ok(c.box.classList.through, "it takes the mouse from what is behind it");
    });
    assert.ok(c.here && passed > 0 && on.size > 1, `passed ${passed}, rested on ${[...on].join()}`);
  }
});

test("something appears behind it, asleep too: it goes aside; with no free place anywhere it leaves and does not come", () => {
  const w = world(), c = w.on("c");
  c.think(c.sleep()); w.run(3);
  assert.ok(c.asleep());
  assert.ok(!c.box.classList.through);
  w.things = [[c.x - 60, 300, c.x + 60, 320]];
  assert.ok(w.run(6, () => !c.walking && !behind(w)), "it stayed in front");
  assert.equal(c.run.el, "c");
  w.run(.5);
  assert.ok(!c.box.classList.through, "it can be taken again");
  w.things = [[0, 0, W, H]];
  w.run(30);
  assert.ok(!c.here, "it is still there");
  assert.equal(c.room(), false);
  w.things = []; w.t += 1000;
  assert.equal(c.room(), true);
});

test("dropped in front of a text it lands and goes aside; it does not follow the mouse to where it would cover something", () => {
  const w = world({ things: THINGS }), c = w.on("c");
  c.grab(600, 240); w.run(.2); c.drag(600, 240); c.drop();
  w.run(8, () => !c.air && !c.walking && !behind(w) && c.anim === "idle");
  assert.ok(!behind(w) && !c.air, `at ${c.x} on ${c.run.el}`);
  const n = world({ things: THINGS }), m = n.on("c");
  m.x = 850;
  n.run(8, () => { m.moved(700 + Math.sin(n.t / 300) * 4, 306); assert.ok(m.walking || m.air || !behind(n), `in front of a text at ${m.x}`); });
});

test("tired it yawns, sleeps, and stretches as it wakes", () => {
  const w = world({ prefs: settings(["behaviors.sleep_duration_min_sec", 25], ["behaviors.sleep_duration_max_sec", 25]) }), c = w.on("c", true), seen = [];
  c.tired = 181; c.nextStretch = 999;
  let slept = 0;
  w.run(120, () => { if (c.asleep()) slept += 1 / 60; if (seen.at(-1) !== c.anim) seen.push(c.anim); return seen.includes("stretch"); });
  assert.deepEqual(seen, ["idle", "yawn", "sleep", "stretch"]);
  assert.ok(Math.abs(slept - 25) < .5, `slept ${slept} s`);
  assert.ok(c.tired < 1);
});

test("asleep it wakes for a crash and in the hand, not for good news", () => {
  const w = world(), c = w.on("c");
  const sleep = () => { c.think(c.sleep()); w.run(3); assert.ok(c.asleep()); };
  sleep();
  assert.equal(c.do("cheer"), false);
  assert.ok(c.do("alarm")); w.run(.1);
  assert.equal(c.anim, "alert_error");
  w.run(3.3);
  assert.equal(c.anim, "idle");
  sleep();
  c.grab(c.x, c.y - 30); w.run(.1);
  assert.equal(c.anim, "dragged");
});

test("carried it hangs by the scruff and leans at most six degrees; dropped it falls on the first surface under it", () => {
  const w = world(), c = w.on("e"), x = c.x, y = c.y - 30;
  let lean = 0;
  c.grab(x, y);
  for (let i = 0; i < 60; i++) { c.drag(x - i * 20, y); w.run(1 / 60, () => { lean = Math.max(lean, Math.abs(c.tilt)); }); }
  for (let i = 0; i <= 60; i++) { c.drag(x + (695 - x) * i / 60, y + (110 - y) * i / 60); w.run(1 / 60, () => { lean = Math.max(lean, Math.abs(c.tilt)); assert.equal(c.anim, "dragged"); }); }
  assert.ok(lean > .5 && lean <= 6, `leaned ${lean}`);
  assert.ok(Math.abs(c.x - 695) < 1 && c.y - c.size < 110 && c.y > 110, "the hand is on its scruff");
  c.drop();
  assert.equal(c.anim, "fall");
  const seen = new Set();
  assert.ok(w.run(3, () => { seen.add(c.anim); return !c.air && c.anim === "idle"; }), "it never landed");
  assert.ok(seen.has("land"));
  assert.equal(c.run.el, "b");
  const [a, b] = feet(c);
  assert.ok(a >= 576 && b <= 694, `${a}..${b}`);
});

test("when its ground scrolls it goes along, when that goes away it falls and lands", () => {
  const w = world(), c = w.on("a");
  w.edges = SCREEN.map((e) => e.el === "a" ? { ...e, y: 120 } : e);
  w.run(.2);
  assert.equal(c.y, 120);
  assert.ok(!c.air);
  w.edges = SCREEN.filter((e) => e.el !== "a");
  const seen = new Set();
  w.run(1, () => { seen.add(c.anim); });
  assert.ok(seen.has("fall") && seen.has("land"));
  assert.equal(c.run.el, "c");
  w.edges = SCREEN.map((e) => e.el === "c" ? { ...e, el: "c, drawn anew" } : e);
  w.run(.2);
  assert.ok(!c.air && c.run.el === "c, drawn anew", "the same place drawn anew is no fall");
  w.edges = null; // a dialog is open: it stays
  w.run(2);
  assert.equal(c.y, 330);
});

test("sent away it waves, leaves the window from every surface, and comes back from that side", () => {
  for (const el of ["a", "b", "c", "d", "e", null]) {
    const w = world(), c = w.on(el);
    let gone = 0, waved = false;
    c.onGone = () => gone++;
    const side = c.x < W / 2 ? -1 : 1;
    c.leave();
    w.run(30, () => { waved ||= c.anim === "dismiss_wave"; });
    assert.equal(gone, 1, `still here from ${el}`);
    assert.ok(waved && !c.here);
    c.come();
    assert.ok(side < 0 ? c.x < 0 : c.x > W, "it comes from the other side");
    assert.ok(w.run(20, () => !c.entering));
  }
});

test("sent away it goes even when its ground does first", () => {
  const w = world(), c = w.on("e");
  c.leave(); w.run(.3);
  w.edges = SCREEN.filter((e) => e.el !== "e");
  w.run(40);
  assert.ok(!c.here);
});

test("another mascot and another size are there at once, on the same place", () => {
  const w = world(), c = w.on("c"), x = c.x;
  assert.equal(w.src, "pet/assets/felix/atlas.webp");
  c.set(settings(["selected_mascot", "kaptan_capa"]), MASCOTS[1]);
  assert.equal(w.src, "pet/assets/kaptan_capa/atlas.webp");
  assert.deepEqual([c.x, c.y, c.run.el, c.here], [x, 330, "c", true]);
  for (const size of [32, 96, 48]) { c.set(settings(["size_px", size]), MASCOTS[1]); w.run(1); assert.deepEqual([c.y, c.run.el], [330, "c"]); }
  c.set(settings(["size_px", 80]), MASCOTS[1]);
  assert.equal(c.sheet.width, 80 * MASCOTS[1].sprites.atlas.columns, "its sheet is as large as it is shown");
});

test("a build is watched for as long as it runs", () => {
  const w = world(), c = w.on("c", true);
  let work = { x: 0 };
  c.work = () => work;
  w.run(1);
  assert.equal(c.anim, "curious_watch");
  assert.equal(c.dir, -1);
  w.run(30);
  assert.equal(c.anim, "curious_watch");
  work = null; w.run(.1);
  assert.equal(c.anim, "idle");
});

test("behind another window it falls asleep and nothing runs; in front it goes on", () => {
  const w = world(), c = w.on("c", true);
  c.rest(); w.run(3);
  assert.ok(c.asleep() && c.frozen);
  c.raf = c.nap = 0; c.last = w.t; c.loop(w.t + 16);
  assert.equal(c.raf + c.nap, 0, "a picture is still asked for");
  c.back(); w.run(.1);
  assert.ok(!c.frozen && c.anim === "idle");
});

// ---- pet.js ----
function glue(saved) {
  const did = [], listeners = [];
  const win = { addEventListener: (n) => listeners.push(n), removeEventListener: (n) => listeners.splice(listeners.indexOf(n), 1) };
  const w = { t: 1e5, timers: new Map(), n: 0, handlers: {}, kept: [] };
  const el = () => ({ dataset: {}, style: {}, remove() {}, setAttribute() {}, addEventListener() {} });
  win.go = { main: { App: { SetPet: async (p) => { w.kept.push(structuredClone(p)); } } } };
  const ctx = vm.createContext({ console, structuredClone, RIHTIM_PETS: { settings: settings(), mascots: MASCOTS }, RIHTIM_SAVED: { pet: saved }, matchMedia: () => ({ matches: false }), performance: { now: () => w.t }, __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), esc: String, LANG: "tr", paintPrefs() {},
    window: win, state: { tasks: [] }, setInterval: (f) => { w.timers.set(++w.n, f); return w.n; }, clearInterval: (i) => w.timers.delete(i), setTimeout: (f, ms) => { if (ms === 300) f(); return 0; }, clearTimeout() {},
    document: { hidden: false, hasFocus: () => true, querySelector: () => null, getElementById: el, addEventListener: (n, f) => { w.handlers[n] = f; }, createElement: el, body: { append() {}, classList: { add() {}, remove() {} } } },
    Pet: class { constructor(o) { this.box = el(); this.set(o.prefs, o.mascot, true); this.here = false; } set(p, m, first) { this.mascot = m; if (!first) did.push("set " + m.id); } room() { return true; } come() { this.here = true; did.push("come"); } leave() { this.here = false; did.push("leave"); this.onGone(); } end() { did.push("end"); } moved() {} grab() { did.push("grab"); } drag() {} drop() { did.push("drop"); } do(n) { did.push(n); return true; } } });
  vm.runInContext(read("pet.js") + "\nObject.assign(this, { PET, petApply, petDown, petMove, petUp, petNews, petStatus, petCardHTML });", ctx);
  w.secs = (s) => { for (let i = 0; i < s; i++) { w.t += 1000; for (const f of [...w.timers.values()]) f(); } };
  return Object.assign(w, { ctx, did, listeners });
}
const ev = (x, y, more) => ({ button: 0, buttons: 1, clientX: x, clientY: y, preventDefault() {}, ...more });

test("it comes after ten quiet seconds, goes on a double click, and comes back after ten more", () => {
  const w = glue();
  w.ctx.petApply();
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
  w.t += 30000; w.ctx.PET.pet.leave(); // it needed long to walk out: the ten seconds are from then
  w.secs(9); assert.equal(w.did.at(-1), "leave");
  w.secs(2); assert.equal(w.did.at(-1), "come");
});

test("told not to, it does not come back, and a double click leaves it there", () => {
  const w = glue(settings(["interaction.reappear_on_idle_enabled", false], ["interaction.double_click_to_hide", false]));
  w.ctx.petApply();
  assert.deepEqual(w.did, ["come"]);
  for (let i = 0; i < 2; i++) { w.ctx.petDown(ev(50, 50)); w.ctx.petUp(); w.t += 120; }
  assert.deepEqual(w.did, ["come"]);
  w.ctx.PET.pet.leave(); w.secs(60);
  assert.deepEqual(w.did, ["come", "leave"]);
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

test("only a pull of more than four pixels lifts it", () => {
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

test("the tabs are one ground, from the first to the last; a click on the page calls the mascot and stays the page's", () => {
  const w = glue(), box = (left, right) => ({ getBoundingClientRect: () => ({ left, right, width: right - left, height: 30 }) }), row = { classList: { contains: (c) => c === "tabs" }, children: [box(20, 90), box(92, 300), box(0, 0)] }, r = { left: 10, right: 900 };
  assert.deepEqual({ ...w.ctx.petSpan(row, r) }, { x0: 20, x1: 300 });
  assert.deepEqual({ ...w.ctx.petSpan({ classList: { contains: () => false } }, r) }, { x0: 10, x1: 900 });
  const line = (matches, borderTopWidth) => { const e = { matches: () => matches, classList: { contains: () => false }, contains: () => false, getBoundingClientRect: () => ({ left: 10, right: 210, top: 100, width: 200, height: 40 }), closest: () => null }; Object.assign(w.ctx, { innerWidth: 1000, innerHeight: 700, getComputedStyle: () => ({ borderTopWidth }) }); w.ctx.document.elementsFromPoint = () => [e]; return w.ctx.petEdge(e); };
  assert.equal(line(true, "0px"), null, "nothing is seen there to stand on"); assert.equal(line(true, "1px").y, 100); assert.equal(line(false, "0px").y, 100);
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
