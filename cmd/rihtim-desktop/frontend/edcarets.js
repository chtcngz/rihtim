// Column selection and several carets in the code editors, with IntelliJ's keys and mouse:
//
//   Alt+drag, middle button drag   select a column (a rectangle of the text)
//   Ctrl+Alt+Shift+drag            one more column
//   Alt+Shift+Insert (⌘⇧8)         column selection mode: dragging and Shift+arrows select a column
//   Alt+Shift+click                a caret more, or one less
//   Ctrl Ctrl (held) + ↑↓ (⌥⌥)     a caret on the line above / below
//   Alt+J / Alt+Shift+J (⌃G ⌃⇧G)   select the next same text too / leave the last one out
//   Ctrl+Alt+Shift+J (⌃⌘G)         select all the same texts
//   Alt+Shift+G                    a caret at the end of each selected line
//   Ctrl+Shift+M (⌃M)              to the matching bracket
//   Escape                         back to one caret
//
// A textarea has one selection: it is the last of the carets (the one that is scrolled to). While
// there are more, ta._mc keeps them all and they are drawn here; what is typed or done by a key then
// goes to each, as one edit and one step of the undo. Anything else that moves the textarea's
// selection or changes its text (a click, a search) leaves its one caret: mcGet sees that by itself.
"use strict";

const MC = { hold: false, dir: 0, clip: null, drag: null };

// A caret is { a, h }: where its selection started and where the caret is (the same: nothing selected);
// g is the column it keeps to while it goes up and down.
const mcFrom = (s) => Math.min(s.a, s.h);
const mcTo = (s) => Math.max(s.a, s.h);
const mcAt = (o) => ({ a: o, h: o });

// mcNormal: carets that met are one; the last one stays the last.
function mcNormal(sels) {
  const l = sels.map((s, i) => ({ ...s, i })).sort((x, y) => mcFrom(x) - mcFrom(y) || mcTo(x) - mcTo(y));
  const out = [];
  for (const s of l) {
    const p = out[out.length - 1];
    if (!p || mcFrom(s) > mcTo(p) || (mcFrom(s) === mcTo(p) && s.a !== s.h && p.a !== p.h)) { out.push(s); continue; }
    const lo = mcFrom(p), hi = Math.max(mcTo(p), mcTo(s));
    const lead = p.a === p.h ? s : s.a === s.h ? p : p.i > s.i ? p : s;
    const back = lead.h < lead.a;
    out[out.length - 1] = { a: back ? hi : lo, h: back ? lo : hi, g: lead.g, i: Math.max(p.i, s.i) };
  }
  return out.sort((x, y) => x.i - y.i).map(({ i, ...s }) => s);
}

// mcGet: the carets when there are several, else null.
function mcGet(ta) {
  const m = ta._mc;
  if (!m) return null;
  const s = m.sels[m.sels.length - 1];
  if (ta.selectionStart === mcFrom(s) && ta.selectionEnd === mcTo(s) && shown(ta) === m.text) return m.sels;
  ta._mc = null;
  return null;
}

const mcOne = (ta) => (ta.selectionDirection === "backward" ? { a: ta.selectionEnd, h: ta.selectionStart } : { a: ta.selectionStart, h: ta.selectionEnd });
const mcSels = (ta) => mcGet(ta) || [mcOne(ta)];
const mcSnap = (ta) => { const l = mcGet(ta); return l ? l.map((s) => ({ ...s })) : null; }; // for the undo

function mcPut(ta, sels) {
  const l = mcNormal(sels), s = l[l.length - 1];
  ta.setSelectionRange(mcFrom(s), mcTo(s), s.h < s.a ? "backward" : "forward");
  ta._mc = l.length > 1 ? { sels: l, text: shown(ta) } : null;
}

// mcSet shows these carets, and scrolls to the last.
function mcSet(ta, sels, scroll = true) {
  mcPut(ta, sels);
  if (typeof edHistSel === "function") edHistSel(ta);
  const ed = ta.closest(".code-editor");
  if (ed && scroll) edFindScroll(ed, ta, mcOne(ta).h);
  mcPaint(ta);
}

function mcDrop(ta) {
  if (!ta._mc) return;
  ta._mc = null;
  mcPaint(ta);
}

// --- lines and columns ---------------------------------------------------------------------------------------

// mcStarts: where each line of the shown text starts (kept while the text is the same).
function mcStarts(ta) {
  const v = shown(ta);
  if (!ta._mcLines || ta._mcLines.v !== v) {
    const at = [0];
    for (let i = v.indexOf("\n"); i >= 0; i = v.indexOf("\n", i + 1)) at.push(i + 1);
    ta._mcLines = { v, at };
  }
  return ta._mcLines.at;
}

function mcLineOf(starts, o) {
  let lo = 0, hi = starts.length - 1;
  while (lo < hi) {
    const m = (lo + hi + 1) >> 1;
    if (starts[m] <= o) lo = m; else hi = m - 1;
  }
  return lo;
}

// mcOffset: the place in the line starting at ls that shows at a column (its end, when it is shorter).
function mcOffset(v, ls, col) {
  const e = edLE(v, ls);
  let i = ls, c = 0;
  while (i < e && c < col) {
    const w = v[i] === "\t" ? 4 - (c % 4) : 1;
    if (w > 1 && col - c < w / 2) break;
    c += w;
    i++;
  }
  if (i > ls && i < e && /[\uDC00-\uDFFF]/.test(v[i])) i++; // not inside a pair
  return i;
}

// mcRect: the carets of a column, from line al, column ac to line hl, column hc. As IntelliJ: a line too
// short for it is left out, unless nothing is selected in any (then each line has its caret).
function mcRect(v, starts, { al, ac, hl, hc }) {
  const out = [], step = hl < al ? -1 : 1;
  for (let l = al; ; l += step) {
    out.push({ a: mcOffset(v, starts[l], ac), h: mcOffset(v, starts[l], hc) });
    if (l === hl) break;
  }
  const some = out.filter((s) => s.a !== s.h);
  return some.length ? some : out;
}

// --- moving ----------------------------------------------------------------------------------------------------

const mcKind = (c) => (c === "\n" ? 0 : /\s/.test(c) ? 1 : /[\p{L}\p{N}_]/u.test(c) ? 2 : 3);

function mcWord(v, o, dir) {
  if (dir < 0) {
    if (o > 0 && v[o - 1] === "\n") return o - 1;
    while (o > 0 && mcKind(v[o - 1]) === 1) o--;
    const k = o > 0 ? mcKind(v[o - 1]) : 0;
    while (k && o > 0 && mcKind(v[o - 1]) === k) o--;
    return o;
  }
  if (v[o] === "\n") return o + 1;
  const k = o < v.length ? mcKind(v[o]) : 0;
  while (k > 1 && o < v.length && mcKind(v[o]) === k) o++;
  while (o < v.length && mcKind(v[o]) === 1) o++;
  return o;
}

function mcChar(v, o, dir) {
  const to = Math.max(0, Math.min(v.length, o + dir));
  return to > 0 && to < v.length && /[\uDC00-\uDFFF]/.test(v[to]) && /[\uD800-\uDBFF]/.test(v[to - 1]) ? to + dir : to;
}

// mcMove: where a caret goes (how: left, right, up, down, wordLeft, wordRight, home, end).
function mcMove(v, s, how, select) {
  const back = how === "left", ls = edLS(v, s.h);
  let h = s.h, g;
  if (back || how === "right") {
    h = !select && s.a !== s.h ? (back ? mcFrom(s) : mcTo(s)) : mcChar(v, h, back ? -1 : 1);
  } else if (how === "wordLeft" || how === "wordRight") h = mcWord(v, h, how === "wordLeft" ? -1 : 1);
  else if (how === "end") h = edLE(v, h);
  else if (how === "home") {
    const first = ls + edIndentOf(v.slice(ls, edLE(v, h))).length;
    h = h === first ? ls : first;
  } else {
    g = s.g ?? edCol(v, ls, h);
    if (how === "up") { if (ls > 0) h = mcOffset(v, edLS(v, ls - 1), g); }
    else if (edLE(v, h) < v.length) h = mcOffset(v, edLE(v, h) + 1, g);
  }
  return { a: select ? s.a : h, h, g };
}

// --- editing at each caret ----------------------------------------------------------------------------------

// mcApply: a text with edits ({ s, e, str }: in order, none over another) in it. map gives the new place
// of an old one: after what was put in there (before it, for an edit with stay).
function mcApply(v, edits) {
  const shift = [0];
  let out = "", at = 0;
  edits.forEach((x, k) => {
    out += v.slice(at, x.s) + x.str;
    at = x.e;
    shift.push(shift[k] + x.str.length - (x.e - x.s));
  });
  const map = (o) => {
    let lo = 0, hi = edits.length;
    while (lo < hi) {
      const m = (lo + hi) >> 1;
      if (edits[m].e > o || (edits[m].e === o && edits[m].stay)) hi = m; else lo = m + 1;
    }
    const x = edits[lo];
    return x && o >= x.s ? x.s + shift[lo] + (x.stay ? 0 : Math.min(o - x.s, x.str.length)) : o + shift[lo];
  };
  return { text: out + v.slice(at), map };
}

// mcUnfold opens every fold, the carets staying where they are in the text.
function mcUnfold(ta) {
  const st = foldView(ta), sels = mcGet(ta);
  if (!st.folds.length) return;
  if (!sels) return void unfoldAll(ta);
  const ends = foldEnds(st.shown, st.folds), size = st.folds.map((f) => f.body.length);
  const map = (o) => o + size.reduce((t, n, k) => t + (ends[k] < o ? n : 0), 0);
  const next = sels.map((s) => ({ a: map(s.a), h: map(s.h) }));
  unfoldAll(ta);
  mcPut(ta, next);
}

// mcEdit does one edit of the text at all the carets: make gives, for the text and its carets, the edits
// and the carets after them.
function mcEdit(ta, make, inputType = "", data = null) {
  if (ta.readOnly) return;
  const h = edHist(ta);
  edHistSel(ta);
  h.pre = edState(ta);
  mcUnfold(ta);
  const v = shown(ta), sels = mcSels(ta);
  const { edits: all, place } = make(v, sels);
  const edits = all.filter((x) => x.e > x.s || x.str);
  if (!edits.length) { h.pre = null; return; }
  const { text, map } = mcApply(v, edits);
  const next = place ? place(map, text) : sels.map((s) => mcAt(map(mcTo(s))));
  const top = ta.scrollTop, left = ta.scrollLeft, s = edits[0].s, tail = v.length - edits[edits.length - 1].e;
  ta.setRangeText(text.slice(s, text.length - tail), s, v.length - tail);
  mcPut(ta, next);
  ta.scrollTop = top;
  ta.scrollLeft = left;
  ta.dispatchEvent(new InputEvent("input", { bubbles: true, inputType, data }));
  const ed = ta.closest(".code-editor");
  if (ed) edFindScroll(ed, ta, mcOne(ta).h);
  mcPaint(ta);
}

const mcSorted = (sels) => [...sels].sort((x, y) => mcFrom(x) - mcFrom(y));

// mcType puts a text in at each caret (in place of what it has selected); strs: a text for each, in the
// order of the text.
function mcType(ta, strs, inputType, data) {
  mcEdit(ta, (v, sels) => ({
    edits: mcSorted(sels).map((s, i) => ({ s: mcFrom(s), e: mcTo(s), str: typeof strs === "function" ? strs(v, s) : strs[i % strs.length] })),
  }), inputType, data);
}

// mcErase deletes what each caret has selected, or else from it to where to() says.
function mcErase(ta, to, inputType) {
  mcEdit(ta, (v, sels) => {
    const edits = [];
    for (const s of mcSorted(sels.map((s) => (s.a === s.h ? { a: s.h, h: to(v, s.h) } : s)))) {
      const p = edits[edits.length - 1];
      if (p && mcFrom(s) < p.e) p.e = Math.max(p.e, mcTo(s));
      else edits.push({ s: mcFrom(s), e: mcTo(s), str: "" });
    }
    return { edits };
  }, inputType);
}

// mcBlocks: the lines the carets are on, lines after each other together: [{ s, e, sel }], sel the first
// caret there.
function mcBlocks(v, sels) {
  const out = [];
  for (const x of mcSorted(sels)) {
    const f = mcFrom(x);
    let t = mcTo(x);
    if (t > f && v[t - 1] === "\n") t--;
    const s = edLS(v, f), e = edLE(v, t), p = out[out.length - 1];
    if (p && s <= p.e + 1) p.e = Math.max(p.e, e);
    else out.push({ s, e, sel: x });
  }
  return out;
}

// mcEachLine: each of those lines by itself: [{ s, e, line }].
function mcEachLine(v, sels) {
  return mcBlocks(v, sels).flatMap((b) => {
    let s = b.s;
    return v.slice(b.s, b.e).split("\n").map((line) => { const r = { s, e: s + line.length, line }; s = r.e + 1; return r; });
  });
}

const mcKeep = (sels) => (map) => sels.map((s) => ({ a: map(s.a), h: map(s.h) }));

// What the editing keys (edkeys.js) do at several carets. The keys not here leave one caret first.
const MC_EDITS = {
  duplicate: (ta) => (v, sels) => {
    if (sels.some((s) => s.a !== s.h)) {
      return {
        edits: mcSorted(sels).map((s) => ({ s: mcTo(s), e: mcTo(s), str: v.slice(mcFrom(s), mcTo(s)) })),
        place: (map) => sels.map((s) => { const e = map(mcTo(s)), b = e - (mcTo(s) - mcFrom(s)); return s.h < s.a ? { a: e, h: b } : { a: b, h: e }; }),
      };
    }
    return {
      edits: mcEachLine(v, sels).map((l) => ({ s: l.e, e: l.e, str: "\n" + l.line })),
      place: (map) => sels.map((s) => { const e = edLE(v, s.h); return mcAt(map(s.h) + (s.h < e ? e - edLS(v, s.h) + 1 : 0)); }),
    };
  },
  deleteLine: () => (v, sels) => {
    const blocks = mcBlocks(v, sels);
    const edits = blocks.map((b) => (b.e < v.length ? { s: b.s, e: b.e + 1, str: "" } : { s: Math.max(0, b.s - 1), e: b.e, str: "" }));
    // the line before is going too: its line break goes once
    edits.forEach((x, k) => { if (k && x.s < edits[k - 1].e) x.s = edits[k - 1].e; });
    return {
      edits,
      place: (map, text) => blocks.map((b, k) => {
        const ls = edLS(text, map(edits[k].s));
        return mcAt(Math.min(ls + b.sel.h - edLS(v, b.sel.h), edLE(text, ls)));
      }),
    };
  },
  toggleCase: () => (v, sels) => {
    const edits = [];
    for (const s of mcSorted(sels)) {
      const [b, e] = s.a === s.h ? edWordAt(v, s.h) : [mcFrom(s), mcTo(s)], t = v.slice(b, e), up = t.toUpperCase();
      if (!edits.length || b >= edits[edits.length - 1].e) edits.push({ s: b, e, str: t === up ? t.toLowerCase() : up });
    }
    return { edits, place: mcKeep(sels) };
  },
  lineComment: (ta) => (v, sels) => {
    const [pre, bo, bc] = ED_COMMENT[edLang(ta)] || ED_COMMENT.plain, lines = mcEachLine(v, sels).filter((l) => l.line.trim());
    const open = pre || bo, body = (l) => l.line.trim();
    const off = lines.every((l) => body(l).startsWith(open) && (pre || (body(l).endsWith(bc) && body(l).length >= bo.length + bc.length)));
    const edits = lines.flatMap((l) => {
      const b = l.s + edIndentOf(l.line).length, e = l.s + l.line.trimEnd().length;
      if (pre) return [off ? { s: b, e: b + pre.length, str: "" } : { s: l.s, e: l.s, str: pre }];
      if (!off) return [{ s: b, e: b, str: bo + " " }, { s: e, e, str: " " + bc, stay: true }];
      const s1 = b + bo.length, e1 = e - bc.length, sp = e1 - s1 > 1 && v[s1] === " " && v[e1 - 1] === " " ? 1 : 0;
      return [{ s: b, e: s1 + sp, str: "" }, { s: e1 - sp, e, str: "" }];
    });
    return { edits, place: mcKeep(sels) };
  },
  indent: (ta) => (v, sels) => {
    const unit = edUnit(ta);
    if (sels.some((s) => v.slice(mcFrom(s), mcTo(s)).includes("\n"))) {
      return { edits: mcEachLine(v, sels).filter((l) => l.line.trim()).map((l) => ({ s: l.s, e: l.s, str: " ".repeat(unit) })), place: mcKeep(sels) };
    }
    return { edits: mcSorted(sels).map((s) => ({ s: mcFrom(s), e: mcTo(s), str: " ".repeat(unit - (edCol(v, edLS(v, mcFrom(s)), mcFrom(s)) % unit)) })) };
  },
  unindent: (ta) => (v, sels) => ({
    edits: mcEachLine(v, sels).map((l) => {
      const ind = edIndentOf(l.line), unit = edUnit(ta);
      let cut = 0, c = 0;
      while (cut < ind.length && c < unit) { c += ind[cut] === "\t" ? unit : 1; cut++; }
      return { s: l.s, e: l.s + cut, str: "" };
    }),
    place: mcKeep(sels),
  }),
  newLineBelow: (ta) => (v, sels) => {
    const at = mcSorted(sels).map((s) => edLE(v, s.h)).filter((e, i, l) => l.indexOf(e) === i);
    return { edits: at.map((e) => ({ s: e, e, str: "\n" + edNextIndent(ta, v.slice(edLS(v, e), e)) })), place: (map) => at.map((e) => mcAt(map(e))) };
  },
  newLineAbove: () => (v, sels) => {
    const at = mcSorted(sels).map((s) => edLS(v, s.h)).filter((s, i, l) => l.indexOf(s) === i);
    return { edits: at.map((s) => ({ s, e: s, str: edIndentOf(v.slice(s, edLE(v, s))) + "\n" })), place: (map) => at.map((s) => mcAt(map(s) - 1)) };
  },
  lineUp: () => (v, sels) => {
    const blocks = mcBlocks(v, sels);
    if (blocks[0].s === 0) return { edits: [] };
    return {
      edits: blocks.flatMap((b) => { const p = edLS(v, b.s - 1); return [{ s: p, e: b.s, str: "" }, { s: b.e, e: b.e, str: "\n" + v.slice(p, b.s - 1), stay: true }]; }),
      place: mcKeep(sels),
    };
  },
  lineDown: () => (v, sels) => {
    const blocks = mcBlocks(v, sels);
    if (blocks[blocks.length - 1].e >= v.length) return { edits: [] };
    return {
      edits: blocks.flatMap((b) => { const e = edLE(v, b.e + 1); return [{ s: b.s, e: b.s, str: v.slice(b.e + 1, e) + "\n" }, { s: b.e, e, str: "", stay: true }]; }),
      place: mcKeep(sels),
    };
  },
};
MC_EDITS.stmtUp = MC_EDITS.lineUp;
MC_EDITS.stmtDown = MC_EDITS.lineDown;

// mcAct runs one of edkeys.js's actions at several carets; false: it has only one caret's way.
function mcAct(ta, sels, act) {
  if (MC_EDITS[act]) { mcEdit(ta, MC_EDITS[act](ta)); return true; }
  const v = shown(ta), key = (l) => JSON.stringify(l.map((s) => [s.a, s.h]));
  if (act === "home" || act === "homeSelect") mcSet(ta, sels.map((s) => mcMove(v, s, "home", act === "homeSelect")));
  else if (act === "extend") {
    const was = ta._mcExt && ta._mcExt.v === v && ta._mcExt.top === key(sels) ? ta._mcExt.stack : [];
    mcSet(ta, sels.map((s) => { const r = edRanges(v, mcFrom(s), mcTo(s))[0]; return r ? { a: r[0], h: r[1] } : s; }));
    ta._mcExt = { v, stack: [...was, sels], top: key(mcSels(ta)) };
  } else if (act === "shrink") {
    const x = ta._mcExt;
    if (x && x.v === v && x.top === key(sels) && x.stack.length) { const back = x.stack.pop(); mcSet(ta, back); x.top = key(back); }
  } else return ["undo", "redo", "scrollUp", "scrollDown"].includes(act) ? null : false;
  return true;
}

// --- adding carets ------------------------------------------------------------------------------------------------

// mcClone: a caret more on the line above or below; the other way takes the last one back.
function mcClone(ta, dir) {
  const v = shown(ta), sels = mcSels(ta), last = sels[sels.length - 1];
  if (sels.length > 1 && MC.dir === -dir && ta._mcClone === ta._mc) mcSet(ta, sels.slice(0, -1));
  else {
    const s = { ...last, g: last.g ?? edCol(v, edLS(v, last.h), last.h) }, n = mcMove(v, s, dir < 0 ? "up" : "down", false);
    if (n.h === s.h) return;
    if (s.a !== s.h && edLS(v, s.a) === edLS(v, s.h)) n.a = mcOffset(v, edLS(v, n.h), edCol(v, edLS(v, s.a), s.a));
    MC.dir = dir;
    mcSet(ta, [...sels, n]);
  }
  ta._mcClone = ta._mc;
}

// mcFind: where q is in v, from i on (whole: as a word of its own); -1 when it is not.
function mcFind(v, q, i, whole) {
  for (let at = v.indexOf(q, i); at >= 0; at = v.indexOf(q, at + 1)) {
    if (!whole) return at;
    const [s, e] = edWordAt(v, at);
    if (s === at && e === at + q.length) return at;
  }
  return -1;
}

// mcSame: the same text as the last selection is selected too: the next one after it (round the end), or
// all. With nothing selected, first the word at the caret; then only whole words are looked for.
function mcSame(ta, all) {
  mcUnfold(ta);
  const v = shown(ta);
  let sels = mcSels(ta);
  if (sels.some((s) => s.a === s.h)) {
    const words = sels.map((s) => (s.a === s.h ? edWordAt(v, s.h) : [mcFrom(s), mcTo(s)])).filter(([s, e]) => s < e).map(([a, h]) => ({ a, h }));
    if (!words.length) return;
    sels = words;
    const w = words[words.length - 1];
    ta._mcWord = v.slice(w.a, w.h);
    if (!all) return mcSet(ta, sels);
  }
  const last = sels[sels.length - 1], q = v.slice(mcFrom(last), mcTo(last)), whole = ta._mcWord === q;
  if (!whole) ta._mcWord = null;
  const taken = (at) => sels.some((s) => mcFrom(s) < at + q.length && mcTo(s) > at);
  if (all) {
    const more = [];
    for (let at = mcFind(v, q, 0, whole); at >= 0; at = mcFind(v, q, at + q.length, whole)) if (at !== mcFrom(last)) more.push({ a: at, h: at + q.length });
    return mcSet(ta, [...more, last], false);
  }
  for (const [from, to] of [[mcTo(last), v.length], [0, mcTo(last)]]) {
    for (let at = mcFind(v, q, from, whole); at >= 0 && at < to; at = mcFind(v, q, at + q.length, whole)) {
      if (!taken(at)) return mcSet(ta, [...sels, { a: at, h: at + q.length }]);
    }
  }
}

function mcLineEnds(ta) {
  const v = shown(ta);
  mcSet(ta, mcEachLine(v, mcSels(ta)).map((l) => mcAt(l.e)));
}

// mcBracket: the bracket matching the one at o, or else the one that closes (or opens) the block around
// it; -1: none. A text in double quotes is passed over.
function mcBracket(v, o) {
  const open = [], pairs = [], re = /"(?:[^"\\\n]|\\.)*"|[()[\]{}]/g;
  for (let m; (m = re.exec(v));) {
    if (m[0].length > 1) continue;
    if ("([{".includes(m[0])) { open.push(m); continue; }
    const p = open.pop();
    if (p) pairs.push([p.index, m.index]);
  }
  for (const at of [o, o - 1]) for (const [s, e] of pairs) if (at === s || at === e) return at === s ? e : s;
  const around = pairs.filter(([s, e]) => s < o && e >= o).sort((x, y) => (x[1] - x[0]) - (y[1] - y[0]))[0];
  return around ? around[1] : -1;
}

// --- column selection mode --------------------------------------------------------------------------------------------

function mcColumn(ta, on = !ta._mcCol) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  ta._mcCol = on;
  ed.classList.toggle("column-mode", on);
  let b = ed.querySelector(".code-column");
  if (!on) { if (b) b.remove(); return; }
  if (b) return;
  b = document.createElement("button");
  b.type = "button";
  b.tabIndex = -1;
  b.className = "code-column";
  b.textContent = __("Column");
  b.title = __("Column selection mode is on. Click to turn it off.");
  ed.querySelector(".code-area").appendChild(b);
}

document.addEventListener("click", (ev) => {
  const b = ev.target.closest && ev.target.closest(".code-column");
  if (!b) return;
  const ta = b.closest(".code-editor").querySelector("textarea.code-input");
  mcColumn(ta, false);
  ta.focus({ preventScroll: true });
});

// mcRectNow: the column selected now, as it was drawn; else the one the textarea's selection makes.
function mcRectNow(ta) {
  const r = ta._mcRect, one = mcOne(ta), v = shown(ta);
  if (r && r.v === v && r.a === one.a && r.h === one.h && r.n === mcSels(ta).length) return r;
  const st = mcStarts(ta), al = mcLineOf(st, one.a), hl = mcLineOf(st, one.h);
  return { al, ac: edCol(v, st[al], one.a), hl, hc: edCol(v, st[hl], one.h) };
}

function mcRectSet(ta, r, base = [], scroll = true) {
  const v = shown(ta);
  mcSet(ta, [...base, ...mcRect(v, mcStarts(ta), r)], scroll);
  const one = mcOne(ta);
  ta._mcRect = { al: r.al, ac: r.ac, hl: r.hl, hc: r.hc, v, a: one.a, h: one.h, n: mcSels(ta).length };
}

function mcRectKey(ta, key) {
  const v = shown(ta), st = mcStarts(ta), r = { ...mcRectNow(ta) };
  if (key === "ArrowUp") r.hl = Math.max(0, r.hl - 1);
  else if (key === "ArrowDown") r.hl = Math.min(st.length - 1, r.hl + 1);
  else {
    // no further than the longest of its lines
    let max = 0;
    for (let l = Math.min(r.al, r.hl); l <= Math.max(r.al, r.hl); l++) max = Math.max(max, edCol(v, st[l], edLE(v, st[l])));
    r.hc = Math.max(0, Math.min(max, Math.min(r.hc, max) + (key === "ArrowLeft" ? -1 : 1)));
  }
  mcRectSet(ta, r);
}

// --- the mouse --------------------------------------------------------------------------------------------------------------

function mcPoint(ta, ev) {
  const box = ta.getBoundingClientRect(), st = mcStarts(ta);
  const line = Math.floor((ev.clientY - box.top + ta.scrollTop - ED_PAD) / edLine());
  const col = Math.round((ev.clientX - box.left + ta.scrollLeft - 12) / edCharWidth(ta.closest(".code-editor")));
  return { line: Math.max(0, Math.min(st.length - 1, line)), col: Math.max(0, col) };
}

function mcDragTo(ev) {
  const d = MC.drag, p = mcPoint(d.ta, ev);
  if (d.add) {
    const h = mcOffset(shown(d.ta), mcStarts(d.ta)[p.line], p.col);
    return mcSet(d.ta, [...d.base, { a: d.at, h }], false);
  }
  mcRectSet(d.ta, { al: d.line, ac: d.col, hl: p.line, hc: p.col }, d.base, false);
}

function mcDragEnd() {
  if (!MC.drag) return;
  clearInterval(MC.drag.timer);
  MC.drag = null;
}

window.addEventListener("mousedown", (ev) => {
  const ta = ev.target;
  if (!isCode(ta)) return;
  const mid = ev.button === 1, more = ev.altKey && ev.shiftKey;
  if (!mid && ev.button !== 0) return;
  const box = ta.getBoundingClientRect();
  if (ev.clientX > box.left + ta.clientWidth || ev.clientY > box.top + ta.clientHeight) return; // a scroll bar
  if (!mid && !ev.altKey && (!ta._mcCol || ev.shiftKey || ev.ctrlKey || ev.metaKey || ev.detail > 1)) return mcDrop(ta);
  ev.preventDefault();
  ta.focus({ preventScroll: true });
  const p = mcPoint(ta, ev), at = mcOffset(shown(ta), mcStarts(ta)[p.line], p.col);
  mcDragEnd();
  if (more && !ev.ctrlKey && !ev.metaKey && !mid) {
    // a caret more here; on one there already, that one goes
    const sels = mcSels(ta), rest = sels.filter((s) => !(at >= mcFrom(s) && at <= mcTo(s)));
    if (rest.length < sels.length) return rest.length ? mcSet(ta, rest, false) : undefined;
    MC.drag = { ta, base: sels, add: true, at };
  } else MC.drag = { ta, base: more ? mcSels(ta) : [], line: p.line, col: p.col };
  const d = MC.drag;
  d.last = ev;
  mcDragTo(ev);
  // held outside the text, it scrolls on
  d.timer = setInterval(() => {
    const b = ta.getBoundingClientRect(), e = d.last, over = (x, lo, hi) => (x < lo ? -1 : x > hi ? 1 : 0);
    const dy = over(e.clientY, b.top, b.bottom), dx = over(e.clientX, b.left, b.right);
    if (!ta.isConnected) return mcDragEnd();
    if (!dy && !dx) return;
    ta.scrollTop += dy * edLine();
    ta.scrollLeft += dx * 24;
    mcDragTo(e);
  }, 50);
}, true);

window.addEventListener("mousemove", (ev) => {
  const d = MC.drag;
  if (!d) return;
  if (!ev.buttons) return mcDragEnd(); // let go outside the window
  ev.preventDefault();
  d.last = ev;
  mcDragTo(ev);
}, true);
window.addEventListener("mouseup", mcDragEnd, true);

// --- the keys ------------------------------------------------------------------------------------------------------------------

const MC_ACTS = {
  columnMode: (ta) => mcColumn(ta),
  caretAbove: (ta) => mcClone(ta, -1),
  caretBelow: (ta) => mcClone(ta, 1),
  nextOccurrence: (ta) => mcSame(ta, false),
  prevOccurrence: (ta) => { const l = mcGet(ta); if (l) mcSet(ta, l.slice(0, -1)); },
  allOccurrences: (ta) => mcSame(ta, true),
  caretsAtEnds: (ta) => mcLineEnds(ta),
  bracket: (ta) => { const v = shown(ta); mcSet(ta, mcSels(ta).map((s) => { const o = mcBracket(v, s.h); return o < 0 ? s : mcAt(o); })); },
};

// mcArrow: how an arrow, Home or End moves the carets ("" : no such key).
function mcArrow(ev) {
  const word = KM_MAC ? ev.altKey : ev.ctrlKey, line = KM_MAC && ev.metaKey;
  const k = { ArrowLeft: "left", ArrowRight: "right", ArrowUp: "up", ArrowDown: "down", Home: "home", End: "end" }[ev.key];
  if (!k || (ev.altKey && !KM_MAC) || (ev.metaKey && !KM_MAC) || (ev.ctrlKey && KM_MAC)) return "";
  if (k === "left" || k === "right") return line ? (k === "left" ? "home" : "end") : word ? (k === "left" ? "wordLeft" : "wordRight") : k;
  return word || line ? "" : k;
}

window.addEventListener("keydown", (ev) => {
  const ta = ev.target;
  if (ev.key === (KM_MAC ? "Alt" : "Control")) {
    if (KM.tap.double) MC.hold = true;
    return;
  }
  if (ev.isComposing || !isCode(ta)) return;
  const take = (fn) => { ev.preventDefault(); ev.stopImmediatePropagation(); fn(); };
  const up = ev.key === "ArrowUp";
  if (MC.hold && !ev.shiftKey && (up || ev.key === "ArrowDown")) return take(() => mcClone(ta, up ? -1 : 1));
  for (const act of Object.keys(MC_ACTS)) if (kmIs(ev, "editor." + act)) return take(() => MC_ACTS[act](ta));
  const plain = !ev.ctrlKey && !ev.altKey && !ev.metaKey;
  if (ta._mcCol && ev.shiftKey && plain && /^Arrow/.test(ev.key)) return take(() => mcRectKey(ta, ev.key));
  const sels = mcGet(ta);
  if (!sels) return;
  if (ev.key === "Escape") return take(() => mcDrop(ta));
  const act = edKey(ev);
  if (act) {
    if (ta.readOnly && !ED_READONLY_OK.has(act)) return;
    const done = mcAct(ta, sels, act);
    if (done === false) mcDrop(ta);
    if (done) take(() => {});
    return;
  }
  const how = mcArrow(ev);
  if (how) return take(() => { const v = shown(ta); mcSet(ta, sels.map((s) => mcMove(v, s, how, ev.shiftKey))); });
  if (ev.key === "Enter" && plain && !ta.readOnly) {
    take(() => mcType(ta, (v, s) => "\n" + edNextIndent(ta, v.slice(edLS(v, mcFrom(s)), mcFrom(s))), "insertLineBreak"));
  }
}, true);
window.addEventListener("keyup", (ev) => { if (ev.key === "Control" || ev.key === "Alt") MC.hold = false; }, true);
window.addEventListener("blur", () => { MC.hold = false; mcDragEnd(); });

window.addEventListener("beforeinput", (ev) => {
  const ta = ev.target, t = ev.inputType || "";
  if (!isCode(ta) || !mcGet(ta) || !ev.cancelable) return;
  const erase = {
    deleteContentBackward: (v, o) => mcChar(v, o, -1), deleteContentForward: (v, o) => mcChar(v, o, 1),
    deleteWordBackward: (v, o) => mcWord(v, o, -1), deleteWordForward: (v, o) => mcWord(v, o, 1),
    deleteSoftLineBackward: (v, o) => edLS(v, o), deleteHardLineBackward: (v, o) => edLS(v, o),
    deleteSoftLineForward: (v, o) => edLE(v, o), deleteHardLineForward: (v, o) => edLE(v, o),
  }[t];
  if (!erase && (t !== "insertText" || ev.data === null)) return; // anything else goes to the one caret
  ev.preventDefault();
  ev.stopImmediatePropagation();
  if (erase) mcErase(ta, erase, t);
  else mcType(ta, [ev.data], t, ev.data);
}, true);

// --- copy, cut, paste -------------------------------------------------------------------------------------------------------

function mcCopy(ev, cut) {
  const ta = ev.target;
  if (!isCode(ta) || !ev.clipboardData || (cut && ta.readOnly)) return;
  const sels = mcGet(ta);
  if (!sels) return;
  const v = shown(ta), some = sels.some((s) => s.a !== s.h);
  const parts = some ? mcSorted(sels).map((s) => v.slice(mcFrom(s), mcTo(s))) : mcEachLine(v, sels).map((l) => l.line);
  const text = parts.join("\n") + (some ? "" : "\n");
  ev.preventDefault();
  ev.stopImmediatePropagation();
  ev.clipboardData.setData("text/plain", text);
  MC.clip = { text, parts };
  if (cut && some) mcErase(ta, (_, o) => o, "deleteByCut");
  else if (cut) mcEdit(ta, MC_EDITS.deleteLine(ta));
}
window.addEventListener("copy", (ev) => mcCopy(ev, false), true);
window.addEventListener("cut", (ev) => mcCopy(ev, true), true);

// mcPasteColumn puts texts under each other, from the caret's line down at its column.
function mcPasteColumn(ta, parts) {
  mcEdit(ta, (v, [s]) => {
    const ls = edLS(v, mcFrom(s)), col = edCol(v, ls, mcFrom(s)), edits = [];
    let at = ls;
    parts.forEach((p, k) => {
      if (at < 0) { // past the last line
        edits.push({ s: v.length, e: v.length, str: "\n" + " ".repeat(col) + p });
        return;
      }
      const o = k ? mcOffset(v, at, col) : mcFrom(s), e = edLE(v, at);
      edits.push({ s: o, e: k ? o : mcTo(s), str: " ".repeat(Math.max(0, p ? col - edCol(v, at, o) : 0)) + p });
      at = e < v.length ? e + 1 : -1;
    });
    const last = edits[edits.length - 1];
    return { edits, place: (map) => [mcAt(map(last.e))] };
  }, "insertFromPaste");
}

// A copied column, or as many lines as there are carets: each gets its own; else each gets it all.
window.addEventListener("paste", (ev) => {
  const ta = ev.target;
  if (!isCode(ta) || ta.readOnly || !ev.clipboardData) return;
  const sels = mcGet(ta), one = mcOne(ta);
  const text = ev.clipboardData.getData("text/plain").replace(/\r\n?/g, "\n");
  const parts = MC.clip && MC.clip.text === text ? MC.clip.parts : text.replace(/\n$/, "").split("\n");
  if (!text || (!sels && !(ta._mcCol && parts.length > 1 && !shown(ta).slice(mcFrom(one), mcTo(one)).includes("\n")))) return;
  ev.preventDefault();
  ev.stopImmediatePropagation();
  if (!sels) mcPasteColumn(ta, parts);
  else mcType(ta, parts.length === sels.length ? parts : [text], "insertFromPaste");
}, true);

// --- drawing --------------------------------------------------------------------------------------------------------------------

// mcPaint draws the selections and carets of the lines in view (the textarea's own are hidden meanwhile).
function mcPaint(ta) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  const sels = mcGet(ta);
  let layer = ed.querySelector(".carets");
  ed.classList.toggle("multi", !!sels);
  if (!sels) { if (layer) layer.remove(); return; }
  if (!layer) {
    layer = document.createElement("div");
    layer.className = "carets";
    ed.querySelector(".code-area").insertBefore(layer, ed.querySelector("pre.hl"));
  }
  const v = shown(ta), st = mcStarts(ta), lh = edLine(), cw = edCharWidth(ed);
  const first = Math.max(0, Math.floor((ta.scrollTop - ED_PAD) / lh)), last = Math.min(st.length - 1, first + Math.ceil(ta.clientHeight / lh) + 1);
  const x = (l, o) => 12 + edCol(v, st[l], o) * cw - ta.scrollLeft, y = (l) => ED_PAD + l * lh - ta.scrollTop;
  let html = "";
  for (const s of sels) {
    const f = mcFrom(s), t = mcTo(s), l0 = mcLineOf(st, f), l1 = mcLineOf(st, t);
    if (l1 < first || l0 > last) continue;
    if (f < t) {
      for (let l = Math.max(l0, first); l <= Math.min(l1, last); l++) {
        const a = x(l, l === l0 ? f : st[l]), b = x(l, l === l1 ? t : edLE(v, st[l])) + (l < l1 ? cw / 2 : 0);
        html += `<div class="sel" style="top:${y(l)}px;left:${a}px;width:${b - a}px"></div>`;
      }
    }
    const hl = s.h === f ? l0 : l1;
    if (hl >= first && hl <= last) html += `<div class="caret" style="top:${y(hl)}px;left:${x(hl, s.h)}px"></div>`;
  }
  layer.innerHTML = html;
}

document.addEventListener("selectionchange", () => {
  const ta = document.activeElement;
  if (isCode(ta) && ta._mc && !mcGet(ta)) mcPaint(ta);
});
