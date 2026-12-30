// Put by Rıhtım's proxy (panelkeys.go, served with panelkeys.js) into the page of a tool shown in a panel. The
// panel is an iframe of another origin, so Rıhtım's window does not see the mouse or the focus in it: this tells
// them to the mascot (frontend/pet-world.js), and only while the window asks for it ("rihtim-pet-on"). Only numbers
// go: where the mouse is, and where texts and lines are that it can stand on; never what they say.
//
// The mouse at most 16 times a second and only while it moves (no move, no message); a press, the mouse leaving,
// the focus and the page hidden at once. Where it can stand: looked at once a second and after a click, told when it changed. Off ("rihtim-pet-off", or never asked): no listener but the one for messages, not one message.
(function () {
  "use strict";
  if (window.parent === window) return;

  var on = false, hz = 16, last = null, timer = 0, rects = typeof Map === "function" ? new Map() : null, ro = null;
  var STANDS = 400, looking = 0, toldStands = "", ids = typeof WeakMap === "function" ? new WeakMap() : null, nextId = 1, kids = [];

  // stands: [id, x0, x1, y, firm] of every text, line and box that is seen (internal/pet/stand.js), not one another is over
  function stands() {
    var out = [], W = window.innerWidth, H = window.innerHeight, all = self.__rihtimStand(document.body, { left: 0, top: 0, right: W, bottom: H - 4 }, { most: STANDS, bare: true });
    for (var i = 0; i < all.length; i++) {
      var q = all[i], hit = document.elementFromPoint((q.x0 + q.x1) / 2, Math.min(H - 1, q.y + (q.part === 1 ? -2 : 3)));
      if (!hit || !(q.e === hit || q.e.contains(hit) || hit.contains(q.e))) continue;
      var id = ids.get(q.e); if (!id) { id = nextId++; ids.set(q.e, id); }
      out.push([id * 100 + Math.min(99, q.part), Math.round(q.x0), Math.round(q.x1), Math.round(q.y), q.firm ? 1 : 0]);
    }
    for (var k = kids.length - 1; k >= 0; k--) {
      var at = rectOf(kids[k].page);
      if (!at) { kids.splice(k, 1); continue; }
      for (var j = 0; j < kids[k].list.length && out.length < STANDS; j++) { var q = kids[k].list[j]; out.push([kids[k].n + q[0], q[1] + at.left, q[2] + at.left, q[3] + at.top, q[4]]); }
    }
    return out;
  }
  function look() {
    clearTimeout(looking); looking = 0;
    if (!on || !ids || !self.__rihtimStand) return;
    if (!document.hidden) { var list = stands(), now = JSON.stringify(list); if (now !== toldStands) { toldStands = now; send({ ev: "surfaces", list: list }); } }
    looking = setTimeout(look, 1000);
  }
  function soon() { clearTimeout(looking); looking = setTimeout(look, 150); }
  function kid(page, list) {
    if (!Array.isArray(list)) return;
    var ok = list.slice(0, STANDS).filter(function (q) { return Array.isArray(q) && q.length === 5 && q.every(function (v) { return typeof v === "number" && isFinite(v); }); });
    for (var i = 0; i < kids.length; i++) if (kids[i].page === page) { kids[i].list = ok; return soon(); }
    kids.push({ page: page, list: ok, n: 1e9 * (kids.length + 1) }); soon();
  }

  function send(m) { m.type = "rihtim-pet"; window.parent.postMessage(m, "*"); }
  function flush() { timer = 0; if (!on || !last) return; var m = last; last = null; send({ ev: "move", x: m.x, y: m.y, t: m.t }); }
  function move(ev) { last = { x: ev.clientX, y: ev.clientY, t: ev.timeStamp || 0 }; if (!timer) timer = setTimeout(flush, 1000 / hz); }
  function down(ev) { send({ ev: "down", x: ev.clientX, y: ev.clientY, button: ev.button }); soon(); }
  function leave() { send({ ev: "leave" }); }
  function focus() { send({ ev: "focus" }); }
  function blur() { send({ ev: "blur" }); }
  function vis() { send({ ev: "vis", hidden: !!document.hidden }); }
  function moved() { if (rects) rects.clear(); if (on) soon(); }

  var LISTEN = [[window, "pointermove", move, { capture: true, passive: true }], [window, "pointerdown", down, { capture: true, passive: true }],
    [document, "pointerleave", leave, { passive: true }], [window, "focus", focus, false], [window, "blur", blur, false], [document, "visibilitychange", vis, false],
    [window, "scroll", moved, { capture: true, passive: true }]];
  function listen(yes) {
    for (var i = 0; i < LISTEN.length; i++) {
      var l = LISTEN[i];
      if (yes) l[0].addEventListener(l[1], l[2], l[3]); else l[0].removeEventListener(l[1], l[2], l[3]);
    }
    if (!yes) { clearTimeout(looking); looking = 0; toldStands = ""; clearTimeout(timer); timer = 0; last = null; if (ro) { ro.disconnect(); ro = null; } if (rects) rects.clear(); }
  }
  function set(yes, rate) {
    if (typeof rate === "number" && rate > 0) hz = Math.min(16, Math.max(1, rate));
    if (yes === on) return;
    on = yes; listen(yes);
    if (yes) soon();
    if (yes && document.hasFocus && document.hasFocus()) focus();
    for (var i = 0; i < window.length; i++) tell(window[i]);
  }

  // A page inside the tool's own (datacc's Kafka and NATS screens) has this script too: it is told here whether to
  // speak, and what it tells goes on from here, moved by where its frame is in this page.
  function tell(page) { page.postMessage(on ? { type: "rihtim-pet-on", hz: hz } : { type: "rihtim-pet-off" }, location.origin); }
  function inside(page) {
    for (var i = 0; i < window.length; i++) if (window[i] === page) return true;
    return false;
  }
  // rectOf: where the frame of that page is, kept until it is resized or the page scrolls
  function rectOf(page) {
    var frames = document.querySelectorAll("iframe");
    for (var i = 0; i < frames.length; i++) {
      var f = frames[i];
      if (f.contentWindow !== page) continue;
      var r = rects && rects.get(f);
      if (!r) {
        var b = f.getBoundingClientRect(); r = { left: b.left, top: b.top };
        if (rects) rects.set(f, r);
        if (!ro && typeof ResizeObserver === "function") ro = new ResizeObserver(moved);
        if (ro) ro.observe(f);
      }
      return r;
    }
    return null;
  }

  window.addEventListener("message", function (ev) {
    var msg = ev.data;
    if (!msg || typeof msg.type !== "string") return;
    if (ev.source === window.parent) {
      if (msg.type === "rihtim-pet-on") set(true, msg.hz);
      else if (msg.type === "rihtim-pet-off") set(false);
    } else if (ev.origin === location.origin && inside(ev.source)) {
      if (msg.type === "rihtim-pet-ask") tell(ev.source);
      if (msg.type !== "rihtim-pet" || !on) return;
      if (msg.ev === "surfaces") return kid(ev.source, msg.list);
      var out = { ev: String(msg.ev) };
      if (typeof msg.x === "number" && typeof msg.y === "number") {
        var r = rectOf(ev.source);
        if (!r) return;
        out.x = msg.x + r.left; out.y = msg.y + r.top;
      }
      if (msg.button !== undefined) out.button = msg.button;
      if (msg.hidden !== undefined) out.hidden = !!msg.hidden;
      send(out);
    }
  });
  window.parent.postMessage({ type: "rihtim-pet-ask" }, "*");
})();
