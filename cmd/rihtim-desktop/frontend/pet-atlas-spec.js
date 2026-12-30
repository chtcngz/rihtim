// The mascot's sheet of frames as its manifest tells it (internal/pet/assets/*/sprites.json, v4; v3 is read too):
// every frame's place on the sheet, where its feet, tail and head are, which frames make an animation. Pure: no page,
// no clock. The first of the mascot's files (pet-atlas-spec → pet-physics → pet-motion → pet-fsm → pet-atlas →
// pet-render → pet-world → pet-loop → pet.js); each uses only those before it.
"use strict";

(() => {
const num = (v, d) => (typeof v === "number" && Number.isFinite(v) ? v : d);
const ratio = (v, d) => Math.min(1, Math.max(0, num(v, d)));
const pair = (v, d) => (Array.isArray(v) && v.length >= 2 ? [ratio(v[0], d[0]), ratio(v[1], d[1])] : d && [...d]);
const quad = (v, d) => (Array.isArray(v) && v.length >= 4 ? v.slice(0, 4).map((x, i) => ratio(x, d[i])) : [...d]);

// Frames a sheet may lack, and the one shown instead
const FALLBACK = {
  land_squash_0: "crouch_0", land_recover_0: "stand_0", curl_0: "idle_sit_0", curl_1: "sleep_0", peek_0: "crouch_0",
  peek_1: "peek_0", reach_up_0: "dismiss_wave_0", reach_up_1: "reach_up_0", yawn_1: "yawn_0", stretch_1: "stretch_0",
  blink_0: "idle_sit_0", look_up_0: "curious_watch_0",
};
// Frames whose tail is drawn in them: no tail of its own is drawn over these
const BAKED = ["sleep_0", "sleep_1", "dragged_0", "alert_error_0", "celebrate_0", "curl_0", "curl_1"];
const NEEDED = ["idle_sit_0", "stand_0", "turn_0", "turn_1", "crouch_0", "leap_up_0", "leap_down_0", "dragged_0"];

function frameOf(f) {
  const tail = f.tail === "baked" || f.tail === "procedural" ? f.tail : BAKED.includes(f.id) || !f.tail_root ? "baked" : "procedural";
  const footSpan = pair(f.foot_span_x_ratio, [0.3, 0.7]);
  return {
    id: String(f.id), row: Math.max(0, Math.floor(num(f.row, 0))), col: Math.max(0, Math.floor(num(f.col, 0))),
    ground: f.ground_aligned !== false, foot: pair(f.foot, footSpan), footSpan, anchor: pair(f.anchor, [0.5, 1]),
    crop: quad(f.crop, [0, 0, 1, 1]), head: Array.isArray(f.head) ? quad(f.head, [0, 0, 0, 0]) : null,
    headless: f.headless === true, tail, tailRoot: tail === "procedural" ? pair(f.tail_root, [0.25, 0.6]) : null,
    contact: Array.isArray(f.contact) ? f.contact.filter((c) => typeof c === "number").map((c) => ratio(c, 0.5)) : [],
    groundOffset: Math.max(0, num(f.ground_offset, 0)),
  };
}

// walkPositions: where, of the cell, the body is drawn at each frame of the walk, so that a paw on the ground stays
// where it is from one frame to the next. The sheet's cat walks on the spot: its planted paw goes back in the cell by
// as much as the body has to go on.
function walkPositions(frames, ids, stride) {
  const n = ids.length, step = stride / n, adv = [];
  for (let k = 0; k < n; k++) {
    const a = frames.get(ids[k]).contact, b = frames.get(ids[(k + 1) % n]).contact;
    let best = null;
    for (const p of a) for (const q of b) { const d = p - q; if (d > -0.004 && d < step * 3 && (best === null || Math.abs(d - step) < Math.abs(best - step))) best = d; }
    adv.push(best ?? step);
  }
  const total = adv.reduce((s, v) => s + v, 0) || stride, pos = [0];
  for (let k = 1; k < n; k++) pos.push(pos[k - 1] + adv[k - 1] * stride / total);
  return pos;
}

// validate: what is wrong with a manifest, as texts; nothing when it is right
function validate(s) {
  const out = [];
  if (!s || typeof s !== "object") return ["no manifest"];
  if (!Array.isArray(s.frames) || !s.frames.length) return ["no frames"];
  const ids = new Set(s.frames.map((f) => f.id));
  const has = (id) => ids.has(id) || (FALLBACK[id] && has(FALLBACK[id]));
  for (const id of NEEDED) if (!ids.has(id)) out.push(`frame ${id} is missing`);
  for (const [name, a] of Object.entries(s.animations || {})) for (const id of a.frames || []) if (!has(id)) out.push(`${name}: no frame ${id}`);
  if (!s.animations?.walk?.frames?.length) out.push("no walk");
  for (const f of s.frames) {
    if (f.tail !== undefined && f.tail !== "baked" && f.tail !== "procedural") out.push(`${f.id}: tail ${f.tail}`);
    for (const k of ["foot", "anchor", "tail_root", "crop", "foot_span_x_ratio"]) if (Array.isArray(f[k]) && f[k].some((v) => typeof v !== "number" || v < 0 || v > 1)) out.push(`${f.id}: ${k} out of 0..1`);
    if (f.ground_aligned !== false && num(f.ground_offset, 0) > 3) out.push(`${f.id}: ground_offset ${f.ground_offset}`);
  }
  if (s.frames.some((f) => f.headless) && !s.heads?.length) out.push("no heads");
  for (const id of s.animations?.walk?.frames || []) { const f = s.frames.find((q) => q.id === id); if (f && s.version?.startsWith?.("4") && !(f.contact || []).length) out.push(`${id}: no contact`); }
  return out;
}

// parse: the manifest made ready to use; missing values get their defaults, a manifest without frames throws
function parse(s) {
  if (!s || !Array.isArray(s.frames) || !s.frames.length) throw new Error("pet: a manifest without frames");
  const frames = new Map(s.frames.map((f) => [String(f.id), frameOf(f)]));
  const a = s.atlas || {}, cell = Math.max(1, num(a.cell, 192)), hb = s.hitbox || {}, t = s.tail || {};
  const anims = {};
  for (const [name, v] of Object.entries(s.animations || {})) {
    const list = (v.frames || []).map((id) => resolve(frames, id)).filter(Boolean);
    if (list.length) anims[name] = { frames: list, fps: Math.max(0.1, num(v.fps, 4)), loop: !!v.loop, duration: Math.max(0, num(v.duration_ms, list.length / Math.max(0.1, num(v.fps, 4)) * 1000)) / 1000 };
  }
  for (const id of NEEDED) if (!frames.has(id)) frames.set(id, { ...frames.values().next().value, id });
  const walk = anims.walk ? anims.walk.frames : [...frames.keys()].filter((k) => /^walk_\d+$/.test(k));
  const stride = ratio(s.animations?.walk?.stride_ratio, 0.4733);
  const strip = Array.isArray(t.strip) ? t.strip.map((v) => num(v, 0)) : [num(t.x, 0), num(t.y, 0), num(t.width, 0), num(t.height, 0)];
  const spec = {
    version: String(s.version || "3"), id: String(s.mascot_id || ""), cell, columns: Math.max(1, num(a.columns, 8)), rows: Math.max(1, num(a.rows, 8)),
    frames, anims, walk: walk.length ? walk : ["stand_0"], stride,
    hitbox: { w: ratio(hb.w, ratio(hb.body_width_ratio, 0.62)), h: ratio(hb.h, ratio(hb.body_height_ratio, 0.66)), scruff: pair(hb.scruff, [0.5, 1 - ratio(hb.scruff_grab_offset_y_ratio, 0.22)]), footHalf: ratio(hb.foot_half_width_ratio, 0.28) },
    body: { length: ratio(s.body?.length_ratio, 0.5), height: ratio(s.body?.height_ratio, 0.8) },
    tail: { strip, length: ratio(t.length_ratio, 0.46), thickness: ratio(t.thickness_ratio, 0.11), joints: Math.min(6, Math.max(3, Math.round(num(t.joints, 5)))) },
    headBob: { enabled: s.head_counter_bob ? s.head_counter_bob.enabled !== false : true, px: num(s.head_counter_bob?.px, 1) },
  };
  // the heads its walking body wears, from looking ahead to looking at the user, and the one with its eyes shut
  spec.heads = (Array.isArray(s.heads) ? s.heads : []).map((h) => ({ row: Math.max(0, Math.floor(num(h.row, 0))), col: Math.max(0, Math.floor(num(h.col, 0))), crop: quad(h.crop, [0, 0, 1, 1]) }));
  spec.headShut = spec.heads[s.heads_shut] ? s.heads_shut : -1; spec.looks = spec.headShut < 0 ? spec.heads.length : spec.headShut;
  spec.walkPos = walkPositions(frames, spec.walk, stride);
  spec.union = unionCrop(spec);
  return spec;
}
function resolve(frames, id) { for (let i = 0; i < 4 && id; i++) { if (frames.has(id)) return id; id = FALLBACK[id]; } return null; }
// frame: the frame of that name, or the one shown instead
const frame = (spec, id) => spec.frames.get(resolve(spec.frames, id) || "idle_sit_0");
// unionCrop: the box every frame is drawn within, of the cell
function unionCrop(spec) {
  const u = [1, 1, 0, 0];
  for (const f of [...spec.frames.values(), ...(spec.heads || [])]) { u[0] = Math.min(u[0], f.crop[0]); u[1] = Math.min(u[1], f.crop[1]); u[2] = Math.max(u[2], f.crop[2]); u[3] = Math.max(u[3], f.crop[3]); }
  return u;
}
// footHalf: half the width its feet take on the ground in that frame, px; the same whichever way it looks
const footHalf = (f, size) => Math.max(0.5 - f.foot[0], f.foot[1] - 0.5, 0.04) * size;

self.PetSpec = { parse, validate, frame, resolve, unionCrop, footHalf, walkPositions, FALLBACK, BAKED };
})();
