// What of a page the mascot can stand on: every text and every line that is seen on it, and the top of every box.
// One file for the two places it is needed: Rıhtım's own window (frontend/pet-world.js) and the page of a tool shown
// in a panel (internal/explorer/panelpet.js, which only sends the numbers on). It reads the layout, so it is called
// when the page changed, not while the mascot moves.
//
// __rihtimStand(root, clip, opt) → [{ e, part, firm, x0, x1, y, at }]: the element, which part of it (0 its upper line, 1 its lower,
// 2… its lines of text), from where to where, and how far under the element's own top; firm: the top
// of a button, a field or a panel, no line or text. opt.skip(e): not this one nor
// what is in it. Looks at opt.visits elements at most (4000), what is out of sight counted only once with all in it.
(function () {
  "use strict";
  var BOX = /^(HR|TR|IMG|CANVAS|INPUT|SELECT|TEXTAREA|BUTTON|VIDEO)$/, FIRM = /^(INPUT|SELECT|TEXTAREA|BUTTON|IMG|CANVAS|VIDEO)$/, NOT = /^(SCRIPT|STYLE|TEMPLATE|NOSCRIPT|OPTION|IFRAME)$/;
  var NARROW = 16; // px: less than this is a dot, not a line
  var kinds = typeof WeakMap === "function" ? new WeakMap() : null;

  // linesOf: is its upper edge to be seen (1), its lower (2), is it a button or a panel (4)? Kept with the class it had
  function linesOf(e, view) {
    var was = kinds && kinds.get(e), cls = e.className;
    if (was && was.cls === cls) return was.v;
    var c = view.getComputedStyle(e), none = "rgba(0, 0, 0, 0)", bare = "transparent", v = 0;
    var filled = c.backgroundColor !== none && c.backgroundColor !== bare;
    var line = function (side) { return parseFloat(c["border" + side + "Width"]) > 0 && c["border" + side + "Style"] !== "none" && c["border" + side + "Color"] !== none && c["border" + side + "Color"] !== bare; };
    if (filled || BOX.test(e.tagName) || line("Top")) v |= 1;
    if (line("Bottom")) v |= 2;
    if (FIRM.test(e.tagName) || (line("Top") && line("Left")) || (filled && parseFloat(c.borderTopLeftRadius) > 0)) v |= 4;
    if (kinds) kinds.set(e, { cls: cls, v: v });
    return v;
  }

  function stand(root, clip, opt) {
    if (!root || !root.ownerDocument) return [];
    opt = opt || {};
    var out = [], left = opt.visits || 4000, most = opt.most || 600, doc = root.ownerDocument, view = doc.defaultView, range = doc.createRange();
    function put(e, part, x0, x1, y, top, c, firm) {
      x0 = Math.max(x0, c.left); x1 = Math.min(x1, c.right);
      if (x1 - x0 >= NARROW && y >= c.top && y <= c.bottom && out.length < most) out.push({ e: e, part: part, firm: !!firm, x0: x0, x1: x1, y: y, at: y - top });
    }
    // where a long list comes into sight: the first child that reaches into it, each at or under the one before
    function first(kids, c) {
      if (kids.length < 40) return 0;
      var top = kids[0].getBoundingClientRect(), end = kids[kids.length - 1].getBoundingClientRect();
      if (!top.height || !end.height || end.top < top.bottom - 1) return 0; // no list from top to bottom
      var a = 0, b = kids.length;
      while (a < b) { var m = (a + b) >> 1; left--; if (kids[m].getBoundingClientRect().bottom < c.top) a = m + 1; else b = m; }
      return Math.max(0, a - 1);
    }
    function walk(e, c) {
      if (left-- <= 0 || out.length >= most || NOT.test(e.tagName) || (opt.skip && opt.skip(e))) return;
      var r = e.getBoundingClientRect();
      if (!(r.width && r.height)) { if (!e.children.length || view.getComputedStyle(e).display !== "contents") return; }
      else {
        if (r.bottom < c.top || r.top > c.bottom || r.right < c.left || r.left > c.right) return;
        var v = e === root && opt.bare ? 0 : linesOf(e, view);
        if (v & 1) put(e, 0, r.left, r.right, r.top, r.top, c, v & 4 && r.height >= 16);
        if (v & 2 || (v & 1 && r.top < c.top + 90 && r.height < 70 && r.width > 200)) put(e, 1, r.left, r.right, r.bottom, r.top, c);
        if (e.scrollHeight > e.clientHeight + 1 && e.clientHeight > 0) c = { left: Math.max(c.left, r.left), top: Math.max(c.top, r.top), right: Math.min(c.right, r.right), bottom: Math.min(c.bottom, r.bottom) };
      }
      if (e.namespaceURI && e.namespaceURI !== "http://www.w3.org/1999/xhtml") return;
      var part = 2;
      for (var n = e.firstChild, k = 0; n && k < 12; n = n.nextSibling, k++) {
        if (n.nodeType !== 3 || !/\S/.test(n.nodeValue)) continue;
        range.selectNodeContents(n);
        var rs = range.getClientRects();
        for (var i = 0; i < rs.length && i < 8; i++) put(e, part++, rs[i].left, rs[i].right, rs[i].top + rs[i].height * 0.14, r.top, c); // the letters begin a little under their line
      }
      var kids = e.children;
      for (var j = first(kids, c), below = 0; j < kids.length && below < 6; j++) {
        walk(kids[j], c);
        if (kids.length >= 40 && j % 4 === 0) below = kids[j].getBoundingClientRect().top > c.bottom ? below + 1 : 0; // the rest of a long list is under it
      }
    }
    walk(root, clip);
    return out;
  }
  self.__rihtimStand = stand;
})();
