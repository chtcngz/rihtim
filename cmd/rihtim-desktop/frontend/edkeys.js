// The editor's own undo and IntelliJ's editing keys (its default keymap; ⌘ for Ctrl on a Mac).
//
// The undo is the editor's, not the browser's: the browser's forgets what a script put in (Enter's
// indentation, a replace, a fold) and goes back past it. Each edit keeps the text before it, with its
// folds and selection; typing in a row (letters, or deleting) is one step, as in IntelliJ.
//
//   Ctrl+Z / Ctrl+Shift+Z        undo / redo
//   Ctrl+D                       duplicate the line (or the selection)
//   Ctrl+Y (⌘⌫)                  delete the line
//   Ctrl+Shift+U                 toggle case (the selection, or the word at the caret)
//   Ctrl+/ , Ctrl+Shift+/ (⌘⌥/)  line comment / block comment
//   Alt+Shift+↑↓                 move the line up / down
//   Ctrl+Shift+↑↓                move the statement (a key with its block) up / down
//   Ctrl+W / Ctrl+Shift+W (⌥↑ ⌥↓) extend / shrink the selection
//   Ctrl+G (⌘L)                  go to line[:column]
//   Ctrl+Shift+J                 join lines
//   Shift+Enter, Ctrl+Alt+Enter  start a new line below / above
//   Tab, Shift+Tab               indent / unindent (the selected lines)
//   Home                         to the line's first character, then to its start
//   Ctrl+↑↓                      scroll a line, the caret staying
//   Ctrl+C / Ctrl+X, nothing selected: copy / cut the line (pasted again above the caret's line)
"use strict";

const ED_MAC = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent || "");
const ED_UNDO_MAX = 1000;          // steps kept
const ED_UNDO_CHARS = 40_000_000;  // characters kept over all the steps (the oldest go first)
const ED_MERGE_MS = 2000;          // typing within this of the last key is the same step
const edHistKeep = new Map();      // an editor's key -> its undo, kept as the screen is painted again

const isCode = (t) => !!(t && t.classList && t.classList.contains("code-input"));

// --- the undo ---------------------------------------------------------------------------------------------

// edState: the text shown, its folds, the whole text and the selection.
function edState(ta) {
  const st = foldState(ta);
  foldSync(ta, st);
  const v = shown(ta);
  return {
    shown: v, folds: st.folds.map((f) => ({ h: f.h, body: f.body })), full: st.folds.length ? ta.value : v,
    a: ta.selectionStart, b: ta.selectionEnd, dir: ta.selectionDirection,
  };
}

// edHist: the textarea's undo; a textarea painted again takes the one its editor had, when the text is
// the same.
function edHist(ta) {
  if (ta._hist) return ta._hist;
  const ed = ta.closest(".code-editor"), key = ed && ed.dataset.foldKey;
  const cur = edState(ta);
  let h = key && key.startsWith("id:") ? edHistKeep.get(key) : null;
  if (h && h.cur.full === cur.full) h.cur = cur;
  else h = { undo: [], redo: [], cur, kind: "", t: 0, caret: -1, chars: 0 };
  if (key && key.startsWith("id:")) {
    edHistKeep.delete(key);
    edHistKeep.set(key, h);
    if (edHistKeep.size > 32) edHistKeep.delete(edHistKeep.keys().next().value);
  }
  ta._hist = h;
  return h;
}

// edHistSel keeps the caret with the step: undone, the text comes back with the selection it had.
function edHistSel(ta) {
  const h = ta._hist;
  if (!h || h.restoring) return;
  const v = shown(ta);
  if (v.length === h.cur.shown.length && v === h.cur.shown) {
    h.cur.a = ta.selectionStart;
    h.cur.b = ta.selectionEnd;
    h.cur.dir = ta.selectionDirection;
  }
}

// edHistFold: the folds changed, not the text: the step goes on with them.
function edHistFold(ta) {
  const h = ta._hist;
  if (!h || h.restoring) return;
  const now = edState(ta);
  if (now.full === h.cur.full) h.cur = now;
  else edHistPush(h, now, "");
}

function edHistPush(h, now, kind, prev = h.cur) {
  h.undo.push(prev);
  h.chars += prev.full.length;
  while (h.undo.length > ED_UNDO_MAX || (h.chars > ED_UNDO_CHARS && h.undo.length > 1)) h.chars -= h.undo.shift().full.length;
  h.redo = [];
  h.cur = now;
  h.kind = kind;
}

// An edit: a new step, or the last one goes on (letters typed in a row, deleting in a row).
function edHistInput(ta, ev) {
  const h = edHist(ta);
  if (h.restoring) return;
  // a key's edit goes back to the folds before the key (it opened those it edits)
  const pre = h.pre && h.pre.full === h.cur.full ? h.pre : null;
  h.pre = null;
  const now = edState(ta), prev = pre || h.cur;
  if (now.full === prev.full) { h.cur = now; return; }
  const kind = ev.inputType || "";
  const data = ev.data || "";
  const space = kind === "insertText" && /^\s+$/.test(data);
  const merge = kind === h.kind && (kind === "insertText" || kind === "deleteContentBackward" || kind === "deleteContentForward")
    && Date.now() - h.t < ED_MERGE_MS && prev.a === prev.b && prev.a === h.caret && !(space && !h.space);
  if (merge) h.cur = now;
  else edHistPush(h, now, kind, prev);
  h.t = Date.now();
  h.caret = now.a;
  h.space = space;
}

// edRestore shows a state again: its text, folds and selection.
function edRestore(ta, s) {
  const h = edHist(ta), st = foldState(ta);
  h.restoring = true;
  try {
    st.folds = s.folds.map((f) => ({ h: f.h, body: f.body }));
    st.shown = s.shown;
    st.full = null;
    TA_VALUE.set.call(ta, s.shown);
    ta.setSelectionRange(s.a, s.b, s.dir || "none");
    foldRemember(ta, st);
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  } finally {
    h.restoring = false;
  }
  h.cur = { ...s, folds: s.folds.map((f) => ({ h: f.h, body: f.body })) };
  h.kind = "";
  const ed = ta.closest(".code-editor");
  if (ed) edFindScroll(ed, ta, s.dir === "backward" ? s.a : s.b);
}

// edUndo takes the last step back (redo: puts the last one undone in again).
function edUndo(ta, redo) {
  if (ta.readOnly) return;
  const h = edHist(ta), now = edState(ta);
  if (now.full !== h.cur.full) edHistPush(h, now, ""); // changed with no input event
  else h.cur = now;
  const from = redo ? h.redo : h.undo, to = redo ? h.undo : h.redo;
  const s = from.pop();
  if (!s) return;
  if (redo) h.chars += h.cur.full.length; else h.chars -= s.full.length; // chars: the undo list's
  to.push(h.cur);
  edRestore(ta, s);
}

window.addEventListener("input", (ev) => { if (isCode(ev.target)) edHistInput(ev.target, ev); }, true);
window.addEventListener("focusin", (ev) => { if (isCode(ev.target)) edHist(ev.target); }, true);
document.addEventListener("selectionchange", () => {
  const a = document.activeElement;
  if (isCode(a)) edHistSel(a);
});
// The browser's own undo (a menu's Undo) is the editor's.
window.addEventListener("beforeinput", (ev) => {
  const ta = ev.target;
  if (!isCode(ta)) return;
  const t = ev.inputType || "";
  if (t === "historyUndo" || t === "historyRedo") {
    ev.preventDefault();
    ev.stopImmediatePropagation();
    edUndo(ta, t === "historyRedo");
    return;
  }
  edHist(ta);
  edHistSel(ta);
}, true);

// --- text helpers -------------------------------------------------------------------------------------------

const edLS = (v, i) => v.lastIndexOf("\n", i - 1) + 1;                          // where i's line starts
const edLE = (v, i) => { const e = v.indexOf("\n", i); return e < 0 ? v.length : e; }; // where it ends
const edIndentOf = (line) => line.match(/^[ \t]*/)[0];

// edLines: the lines the selection is on, [start of the first, end of the last).
function edLines(ta) {
  const v = shown(ta), a = ta.selectionStart;
  let b = ta.selectionEnd;
  if (b > a && v[b - 1] === "\n") b--; // a selection up to a line's start leaves that line out
  return { v, s: edLS(v, a), e: edLE(v, b) };
}

// edSpan: the selected lines with what is folded under them, the folds opened (as IntelliJ, an edit
// of a folded line takes its fold with it).
function edSpan(ta) {
  const r = edLines(ta), st = foldView(ta);
  const first = lineCount(r.v.slice(0, r.s)) - 1, last = lineCount(r.v.slice(0, r.e)) - 1;
  let extra = 0;
  for (const f of st.folds) if (f.h >= first && f.h <= last) extra += foldLines(f);
  if (!extra) return r;
  foldGuard(ta, r.s, r.e + 1);
  const v = shown(ta), s = edLS(v, ta.selectionStart);
  let e = s;
  for (let k = 0, n = last - first + extra; k <= n; k++) e = edLE(v, k ? e + 1 : e);
  return { v, s, e };
}

// edPut puts str in place of the shown text from s to e and selects a..b: one step of the undo.
function edPut(ta, s, e, str, a, b = a, dir = "none") {
  const top = ta.scrollTop, left = ta.scrollLeft;
  edHist(ta);
  edHistSel(ta);
  ta.setRangeText(str, s, e);
  ta.setSelectionRange(a, b, dir);
  ta.scrollTop = top;
  ta.scrollLeft = left;
  ta.dispatchEvent(new Event("input", { bubbles: true }));
  const ed = ta.closest(".code-editor");
  if (ed) edFindScroll(ed, ta, dir === "backward" ? a : b);
}

const edLang = (ta) => (ta.closest(".code-editor") || {}).dataset?.lang || "plain";
const edUnit = (ta) => Number((ta.closest(".code-editor") || {}).dataset?.unit) || 2;

// --- the keys' edits ------------------------------------------------------------------------------------------

// Ctrl+D: the line again below it (the caret going with it), or the selection again after it.
function edDuplicate(ta) {
  const a = ta.selectionStart, b = ta.selectionEnd;
  if (a !== b) {
    const v = shown(ta), sel = v.slice(a, b);
    return edPut(ta, b, b, sel, b, b + sel.length);
  }
  const { v, s, e } = edSpan(ta), c = ta.selectionStart, line = v.slice(s, e);
  edPut(ta, e, e, "\n" + line, c + line.length + 1);
}

// Ctrl+Y: the lines the selection is on go; the caret stays in its column.
function edDeleteLine(ta) {
  const { v, s, e } = edSpan(ta), col = ta.selectionStart - s;
  let from = s, to = e + 1;
  if (e >= v.length) { to = v.length; from = Math.max(0, s - 1); }
  const rest = v.slice(0, from) + v.slice(to);
  const ls = from === s ? s : edLS(rest, from);
  edPut(ta, from, to, "", Math.min(ls + col, edLE(rest, ls)));
}

// edWordAt: the word around i (letters, digits, _).
function edWordAt(v, i) {
  const w = /[\p{L}\p{N}_]/u;
  let s = i, e = i;
  while (s > 0 && w.test(v[s - 1])) s--;
  while (e < v.length && w.test(v[e])) e++;
  return [s, e];
}

// Ctrl+Shift+U: upper case, or lower case when it is upper case already (as IntelliJ toggles).
function edToggleCase(ta) {
  const c = ta.selectionStart, empty = c === ta.selectionEnd, dir = ta.selectionDirection, v = shown(ta);
  let [a, b] = empty ? edWordAt(v, c) : [c, ta.selectionEnd];
  if (a === b) return;
  const sel = v.slice(a, b), up = sel.toUpperCase();
  const out = sel === up ? sel.toLowerCase() : up;
  if (out === sel) return;
  if (empty) edPut(ta, a, b, out, Math.min(c, a + out.length));
  else edPut(ta, a, b, out, a, a + out.length, dir);
}

// The comment of each language: a line's, and a block's ("" : none).
const ED_COMMENT = {
  yaml: ["#"], env: ["#"], sh: ["#"], properties: ["#"], conf: ["#"], plain: ["#"],
  sql: ["--", "/*", "*/"], json: ["//", "/*", "*/"], xml: ["", "<!--", "-->"],
};

// Ctrl+/: comments the lines out (at their first column, as IntelliJ), or in again when all are; one line
// done, the caret goes to the next.
function edLineComment(ta) {
  const [pre, bo, bc] = ED_COMMENT[edLang(ta)] || ED_COMMENT.plain;
  if (!pre) return edLinesBlock(ta, bo, bc);
  const { v, s, e } = edSpan(ta), a = ta.selectionStart, b = ta.selectionEnd;
  const lines = v.slice(s, e).split("\n");
  const off = lines.filter((l) => l.trim()).every((l) => l.trimStart().startsWith(pre)) && lines.some((l) => l.trim());
  let da = 0, db = 0, pos = s;
  const out = lines.map((l) => {
    let r = l;
    if (off) {
      const i = l.indexOf(pre);
      if (l.trim()) {
        r = l.slice(0, i) + l.slice(i + pre.length);
        if (pos + i < a) da -= Math.min(pre.length, a - pos - i);
        if (pos + i < b) db -= Math.min(pre.length, b - pos - i);
      }
    } else if (l.trim() || lines.length === 1) {
      r = pre + l;
      if (pos <= a) da += pre.length;
      if (pos <= b) db += pre.length;
    }
    pos += l.length + 1;
    return r;
  });
  const text = out.join("\n");
  if (a === b && lines.length === 1) {
    // to the next line, in the same column
    const rest = v.slice(0, s) + text + v.slice(e);
    const col = a - s + da, ne = s + text.length;
    if (ne < rest.length) {
      const ns = ne + 1, nl = edLE(rest, ns) - ns;
      return edPut(ta, s, e, text, ns + Math.min(col, nl));
    }
    return edPut(ta, s, e, text, a + da);
  }
  edPut(ta, s, e, text, a + da, b + db, ta.selectionDirection);
}

// edLinesBlock wraps the lines in a block comment (XML's line comment), or takes it off.
function edLinesBlock(ta, bo, bc) {
  const { v, s, e } = edSpan(ta), line = v.slice(s, e), ind = edIndentOf(line), body = line.slice(ind.length);
  const t = body.trimEnd();
  if (t.startsWith(bo) && t.endsWith(bc) && t.length >= bo.length + bc.length) {
    let inner = t.slice(bo.length, t.length - bc.length);
    if (inner.startsWith(" ") && inner.endsWith(" ") && inner.length > 1) inner = inner.slice(1, -1);
    const out = ind + inner;
    return edPut(ta, s, e, out, s + ind.length, s + out.length);
  }
  const out = ind + bo + " " + body + " " + bc;
  edPut(ta, s, e, out, ta.selectionStart === ta.selectionEnd ? s + out.length : s + ind.length, s + out.length);
}

// Ctrl+Shift+/: the selection in a block comment, or out of the one it is in; nothing selected, the line.
function edBlockComment(ta) {
  const [, bo, bc] = ED_COMMENT[edLang(ta)] || ED_COMMENT.plain;
  if (!bo) return edLineComment(ta);
  const a = ta.selectionStart, b = ta.selectionEnd, v = shown(ta);
  if (a === b) return edLinesBlock(ta, bo, bc);
  const sel = v.slice(a, b);
  if (sel.startsWith(bo) && sel.endsWith(bc) && sel.length >= bo.length + bc.length) {
    const inner = sel.slice(bo.length, sel.length - bc.length);
    return edPut(ta, a, b, inner, a, a + inner.length);
  }
  if (v.slice(a - bo.length, a) === bo && v.slice(b, b + bc.length) === bc) {
    return edPut(ta, a - bo.length, b + bc.length, sel, a - bo.length, b - bo.length);
  }
  foldGuard(ta, a, b);
  const s2 = ta.selectionStart, e2 = ta.selectionEnd, inner = shown(ta).slice(s2, e2);
  edPut(ta, s2, e2, bo + inner + bc, s2, s2 + bo.length + inner.length + bc.length);
}

// Alt+Shift+↑↓: the selected lines go over the line above, or under the one below (a folded line with
// its fold).
function edMoveLines(ta, down) {
  let { v, s, e } = edSpan(ta);
  const len = e - s, a0 = ta.selectionStart - s, b0 = ta.selectionEnd - s, dir = ta.selectionDirection;
  if (!down) {
    if (s === 0) return;
    const ps = edLS(v, s - 1);
    if (unfoldAt(ta, lineCount(v.slice(0, ps)) - 1)) { v = shown(ta); s = edLS(v, ta.selectionStart); e = s + len; }
    const prev = v.slice(ps, s - 1), d = prev.length + 1;
    return edPut(ta, ps, e, v.slice(s, e) + "\n" + prev, s + a0 - d, s + b0 - d, dir);
  }
  if (e >= v.length) return;
  const nl = lineCount(v.slice(0, e + 1)) - 1, f = foldView(ta).folds.find((x) => x.h === nl), n = f ? foldLines(f) : 0;
  if (f) { unfoldAt(ta, nl); v = shown(ta); }
  let ne = e + 1;
  for (let k = 0; k <= n; k++) ne = edLE(v, k ? ne + 1 : ne);
  const next = v.slice(e + 1, ne), d = next.length + 1;
  edPut(ta, s, ne, next + "\n" + v.slice(s, e), s + a0 + d, s + b0 + d, dir);
}

// Ctrl+Shift+↑↓: the selected lines with the blocks they open go over the block above at their level,
// or under the one below (as IntelliJ moves a YAML key with its value); else as Alt+Shift+↑↓.
function edMoveStatement(ta, down) {
  if (foldView(ta).folds.length) unfoldAll(ta);
  const { v, s } = edLines(ta), lines = v.split("\n");
  const first = lineCount(v.slice(0, s)) - 1, last = lineCount(v.slice(0, edLines(ta).e)) - 1;
  const base = indentCols(lines[first]);
  if (base < 0) return edMoveLines(ta, down);
  let end = last;
  for (let k = first; k <= last; k++) if (foldable(lines, k)) end = Math.max(end, foldEnd(lines, k));
  const at = (i) => { let o = 0; for (let k = 0; k < i; k++) o += lines[k].length + 1; return o; };
  const a = ta.selectionStart, b = ta.selectionEnd, dir = ta.selectionDirection;
  const block = lines.slice(first, end + 1).join("\n"), bs = at(first), be = bs + block.length;
  if (!down) {
    let j = first - 1;
    while (j >= 0 && (indentCols(lines[j]) < 0 || indentCols(lines[j]) > base)) j--;
    if (j < 0 || indentCols(lines[j]) !== base) return edMoveLines(ta, false);
    const ns = at(j), prev = v.slice(ns, bs - 1), d = prev.length + 1;
    return edPut(ta, ns, be, block + "\n" + prev, a - d, b - d, dir);
  }
  let j = end + 1;
  while (j < lines.length && indentCols(lines[j]) < 0) j++;
  if (j >= lines.length || indentCols(lines[j]) !== base || be >= v.length) return edMoveLines(ta, true);
  const ne = foldable(lines, j) ? foldEnd(lines, j) : j;
  const nxtEnd = at(ne) + lines[ne].length, next = v.slice(be + 1, nxtEnd), d = next.length + 1;
  edPut(ta, bs, nxtEnd, next + "\n" + block, a + d, b + d, dir);
}

// Ctrl+Shift+J: the next line (or the selected lines) joined to this one, its indentation a space.
function edJoin(ta) {
  const span = () => {
    const { v, s, e } = edLines(ta);
    return { v, s, e: edLE(v, s) !== e ? e : e >= v.length ? -1 : edLE(v, e + 1) };
  };
  let r = span();
  if (r.e < 0) return;
  foldGuard(ta, r.s, r.e + 1);
  r = span();
  if (r.e < 0) return;
  const lines = r.v.slice(r.s, r.e).split("\n");
  let out = lines[0].replace(/[ \t]+$/, ""), at = out.length;
  for (let k = 1; k < lines.length; k++) {
    const t = lines[k].trim();
    at = out.length;
    if (t) out += (out && !/\s$/.test(out) ? " " : "") + t;
  }
  edPut(ta, r.s, r.e, out, r.s + at);
}

// Shift+Enter: a new line after this one, indented as it (Ctrl+Alt+Enter: before it).
function edNewLine(ta, above) {
  const v = shown(ta), a = ta.selectionStart, s = edLS(v, a), e = edLE(v, a), line = v.slice(s, e);
  let ind = edIndentOf(line);
  const lang = edLang(ta);
  if (above) return edPut(ta, s, s, ind + "\n", s + ind.length);
  if (lang === "yaml" && /:\s*$/.test(line) && !/^\s*#/.test(line)) ind += " ".repeat(edUnit(ta));
  if (lang === "json" && /[{[]\s*$/.test(line)) ind += " ".repeat(edUnit(ta));
  edPut(ta, e, e, "\n" + ind, e + 1 + ind.length);
}

// Tab: spaces to the next stop, or the selected lines a level in; Shift+Tab: a level out.
function edIndent(ta, out) {
  const unit = edUnit(ta), a = ta.selectionStart, b = ta.selectionEnd;
  const v0 = shown(ta);
  if (!out && (a === b || (v0.slice(a, b).indexOf("\n") < 0 && !(a === edLS(v0, a) && b === edLE(v0, b))))) {
    const col = edCol(v0, edLS(v0, a), a), n = unit - (col % unit);
    return edPut(ta, a, b, " ".repeat(n), a + n);
  }
  const { v, s, e } = edSpan(ta), A = ta.selectionStart, B = ta.selectionEnd, dir = ta.selectionDirection;
  const lines = v.slice(s, e).split("\n");
  let da = 0, db = 0, pos = s;
  const res = lines.map((l) => {
    let r = l, d = 0;
    if (out) {
      const ind = edIndentOf(l);
      let cut = 0, c = 0;
      while (cut < ind.length && c < unit) { c += ind[cut] === "\t" ? unit : 1; cut++; }
      r = l.slice(cut);
      d = -cut;
      if (pos < A) da -= Math.min(cut, A - pos);
      if (pos < B) db -= Math.min(cut, B - pos);
    } else if (l.trim()) {
      r = " ".repeat(unit) + l;
      d = unit;
      if (pos <= A) da += d;
      if (pos <= B) db += d;
    }
    pos += l.length + 1;
    return r;
  });
  const text = res.join("\n");
  if (text === v.slice(s, e)) return;
  const sel = A === B ? [A + da, A + da] : [Math.max(s, A + da), B + db];
  edPut(ta, s, e, text, sel[0], sel[1], dir);
}

// Home: to the line's first character, or (there already) to its start; Shift: selecting.
function edHome(ta, select) {
  const v = shown(ta), a = ta.selectionStart, b = ta.selectionEnd, back = ta.selectionDirection === "backward";
  const focus = back ? a : b, anchor = back ? b : a;
  const s = edLS(v, focus), first = s + edIndentOf(v.slice(s, edLE(v, focus))).length;
  const to = focus === first ? s : first;
  if (!select) ta.setSelectionRange(to, to);
  else if (to < anchor) ta.setSelectionRange(to, anchor, "backward");
  else ta.setSelectionRange(anchor, to, "forward");
  const ed = ta.closest(".code-editor");
  if (ed) { ta.scrollLeft = to === s ? 0 : ta.scrollLeft; edFindScroll(ed, ta, to); }
}

// --- extend selection (Ctrl+W) ------------------------------------------------------------------------------

// edRanges: the ranges around a..b, smallest first: the word, a quoted string, the line's text, the
// line, the indented blocks it is in, the whole text.
function edRanges(v, a, b) {
  const out = [];
  const add = (s, e) => { if (s <= a && e >= b && e - s > b - a) out.push([s, e]); };
  const [ws, we] = edWordAt(v, a);
  if (ws < we) add(ws, we);
  const ls = edLS(v, a), le = edLE(v, a), line = v.slice(ls, le);
  // a key: value's value, and quoted strings on the line
  for (const q of ['"', "'", "`"]) {
    let i = line.indexOf(q);
    while (i >= 0) {
      const j = line.indexOf(q, i + 1);
      if (j < 0) break;
      add(ls + i + 1, ls + j);
      add(ls + i, ls + j + 1);
      i = line.indexOf(q, j + 1);
    }
  }
  const kv = line.match(/^(\s*(?:-\s+)?[^\s:#][^:#]*?:\s+)(.*?)\s*$/);
  if (kv && kv[2]) add(ls + kv[1].length, ls + kv[1].length + kv[2].length);
  const ind = edIndentOf(line).length, te = ls + line.trimEnd().length;
  if (te > ls + ind) add(ls + ind, te);
  // lines: from the first line of a..b to its last, then the blocks they are in
  const s = ls, e = edLE(v, b);
  add(s, e);
  const lines = v.split("\n"), starts = [0];
  for (let i = 0; i < lines.length - 1; i++) starts.push(starts[i] + lines[i].length + 1);
  // the blocks the lines are in: each line above with less indentation that opens one down to them
  const first = lineCount(v.slice(0, s)) - 1, last = lineCount(v.slice(0, e)) - 1;
  let min = Infinity;
  for (let h = first; h >= 0; h--) {
    const c = indentCols(lines[h]);
    if (c < 0 || (h !== first && c >= min)) continue;
    min = c;
    if (!foldable(lines, h)) continue;
    const end = foldEnd(lines, h);
    if (end >= last) add(starts[h], starts[end] + lines[end].length);
    if (c === 0) break;
  }
  add(0, v.length);
  out.sort((x, y) => (x[1] - x[0]) - (y[1] - y[0]));
  return out;
}

function edExtend(ta) {
  const a = ta.selectionStart, b = ta.selectionEnd, v = shown(ta);
  const r = edRanges(v, a, b)[0];
  if (!r) return;
  const stack = ta._ext && ta._ext.top === `${a}:${b}:${v.length}` ? ta._ext.stack : [];
  stack.push([a, b]);
  ta.setSelectionRange(r[0], r[1]);
  ta._ext = { stack, top: `${r[0]}:${r[1]}:${v.length}` };
  const ed = ta.closest(".code-editor");
  if (ed) edFindScroll(ed, ta, r[0]);
}

function edShrink(ta) {
  const a = ta.selectionStart, b = ta.selectionEnd, v = shown(ta);
  if (!ta._ext || ta._ext.top !== `${a}:${b}:${v.length}` || !ta._ext.stack.length) return;
  const [s, e] = ta._ext.stack.pop();
  ta.setSelectionRange(s, e);
  ta._ext.top = `${s}:${e}:${v.length}`;
}

// --- go to line (Ctrl+G) -------------------------------------------------------------------------------------

function edGotoOpen(ta) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  let bar = ed.querySelector(".code-goto");
  if (!bar) {
    bar = document.createElement("div");
    bar.className = "code-goto";
    bar.innerHTML = `<label>Go to line[:column]</label><input class="code-goto-q" type="text" spellcheck="false" autocomplete="off" autocapitalize="off">`;
    ed.querySelector(".code-area").appendChild(bar);
  }
  const q = bar.querySelector("input");
  const v = shown(ta), line = foldRealLine(ta) + 1, col = ta.selectionStart - edLS(v, ta.selectionStart) + 1;
  q.value = `${line}:${col}`;
  q.focus();
  q.select();
}

function edGotoClose(ed, go) {
  const bar = ed.querySelector(".code-goto"), ta = ed.querySelector("textarea.code-input");
  if (!bar) return;
  const m = bar.querySelector("input").value.trim().match(/^(\d+)?\s*(?:[:,]\s*(\d+))?$/);
  bar.remove();
  if (!ta) return;
  if (go && m && (m[1] || m[2])) {
    const lines = lineCount(ta.value);
    const line = Math.max(1, Math.min(lines, Number(m[1] || foldRealLine(ta) + 1)));
    edGoto(ta, line, Math.max(0, Number(m[2] || 1) - 1));
  } else ta.focus({ preventScroll: true });
}

// --- copy / cut / paste the line (nothing selected) ----------------------------------------------------------

let edLineCopied = null; // the line Ctrl+C / Ctrl+X took: pasted, it goes in above the caret's line

function edCopyLine(ta, ev, cut) {
  if (ta.selectionStart !== ta.selectionEnd || !ev.clipboardData) return;
  if (cut && ta.readOnly) return;
  const { v, s, e } = cut ? edSpan(ta) : edLines(ta), text = v.slice(s, e) + "\n";
  ev.preventDefault();
  ev.clipboardData.setData("text/plain", text);
  edLineCopied = text;
  if (cut) edDeleteLine(ta);
}

document.addEventListener("copy", (ev) => { if (isCode(ev.target)) edCopyLine(ev.target, ev, false); }, true);
document.addEventListener("cut", (ev) => { if (isCode(ev.target)) edCopyLine(ev.target, ev, true); }, true);
document.addEventListener("paste", (ev) => {
  const ta = ev.target;
  if (!isCode(ta) || ta.readOnly || !ev.clipboardData || edLineCopied === null) return;
  const text = ev.clipboardData.getData("text/plain").replace(/\r\n/g, "\n");
  if (text !== edLineCopied || ta.selectionStart !== ta.selectionEnd) return;
  ev.preventDefault();
  const v = shown(ta), a = ta.selectionStart, s = edLS(v, a);
  edPut(ta, s, s, text, a + text.length);
}, true);

// --- the keys -------------------------------------------------------------------------------------------------

// edLetter: the letter a key types (by the layout; else by its place on the keyboard).
function edLetter(ev) {
  const k = ev.key && ev.key.length === 1 ? ev.key.toLowerCase() : "";
  if (/^[a-z]$/.test(k)) return k;
  return ev.code && ev.code.startsWith("Key") ? ev.code.slice(3).toLowerCase() : k;
}

// edKey: what a key does in an editor ("" : nothing of these).
function edKey(ev) {
  const mod = ED_MAC ? ev.metaKey && !ev.ctrlKey : ev.ctrlKey && !ev.metaKey;
  const none = !ev.ctrlKey && !ev.metaKey && !ev.altKey;
  const L = edLetter(ev), k = ev.key, sh = ev.shiftKey, alt = ev.altKey;
  const slash = ev.code === "Slash" || ev.code === "NumpadDivide";
  if (mod && !alt && L === "z") return sh ? "redo" : "undo";
  if (mod && !alt && !sh && L === "d") return "duplicate";
  if (!ED_MAC && mod && !alt && !sh && L === "y") return "deleteLine";
  if (ED_MAC && mod && !alt && !sh && k === "Backspace") return "deleteLine";
  if (mod && !alt && sh && L === "u") return "toggleCase";
  if (mod && (slash || k === "/")) {
    if (ED_MAC ? alt : sh && slash) return "blockComment";
    return alt ? "" : "lineComment";
  }
  if (alt && sh && !ev.ctrlKey && !ev.metaKey && (k === "ArrowUp" || k === "ArrowDown")) return k === "ArrowUp" ? "lineUp" : "lineDown";
  if (mod && sh && !alt && (k === "ArrowUp" || k === "ArrowDown")) return k === "ArrowUp" ? "stmtUp" : "stmtDown";
  if (ED_MAC ? alt && !sh && !ev.metaKey && !ev.ctrlKey && (k === "ArrowUp" || k === "ArrowDown") : mod && !alt && L === "w") {
    return (ED_MAC ? k === "ArrowUp" : !sh) ? "extend" : "shrink";
  }
  if (mod && !alt && !sh && L === (ED_MAC ? "l" : "g")) return "gotoLine";
  if ((ED_MAC ? ev.ctrlKey && !ev.metaKey : mod) && sh && !alt && L === "j") return "join";
  if (k === "Enter" && sh && !ev.ctrlKey && !ev.metaKey && !alt) return "newLineBelow";
  if (k === "Enter" && !sh && (ED_MAC ? ev.metaKey && alt : ev.ctrlKey && alt)) return "newLineAbove";
  if (k === "Tab" && none) return sh ? "unindent" : "indent";
  if (k === "Home" && none) return sh ? "homeSelect" : "home";
  if (!ED_MAC && mod && !alt && !sh && (k === "ArrowUp" || k === "ArrowDown")) return k === "ArrowUp" ? "scrollUp" : "scrollDown";
  return "";
}

const ED_READONLY_OK = new Set(["extend", "shrink", "gotoLine", "home", "homeSelect", "scrollUp", "scrollDown"]);

window.addEventListener("keydown", (ev) => {
  const t = ev.target;
  if (ev.isComposing) return;
  // the go-to-line field
  if (t && t.classList && t.classList.contains("code-goto-q")) {
    const ed = t.closest(".code-editor");
    if (ev.key === "Enter" || ev.key === "Escape") {
      ev.preventDefault();
      ev.stopImmediatePropagation();
      edGotoClose(ed, ev.key === "Enter");
    }
    return;
  }
  if (!isCode(t)) return;
  const act = edKey(ev);
  if (!act) return;
  if (t.readOnly && !ED_READONLY_OK.has(act)) return;
  ev.preventDefault();
  ev.stopImmediatePropagation();
  const h = edHist(t);
  edHistSel(t);
  h.pre = act === "undo" || act === "redo" ? null : edState(t);
  try { edDo(t, act); } finally { h.pre = null; }
}, true);

function edDo(t, act) {
  switch (act) {
    case "undo": return edUndo(t, false);
    case "redo": return edUndo(t, true);
    case "duplicate": return edDuplicate(t);
    case "deleteLine": return edDeleteLine(t);
    case "toggleCase": return edToggleCase(t);
    case "lineComment": return edLineComment(t);
    case "blockComment": return edBlockComment(t);
    case "lineUp": return edMoveLines(t, false);
    case "lineDown": return edMoveLines(t, true);
    case "extend": return edExtend(t);
    case "shrink": return edShrink(t);
    case "gotoLine": return edGotoOpen(t);
    case "join": return edJoin(t);
    case "newLineBelow": return edNewLine(t, false);
    case "newLineAbove": return edNewLine(t, true);
    case "indent": return edIndent(t, false);
    case "unindent": return edIndent(t, true);
    case "home": return edHome(t, false);
    case "homeSelect": return edHome(t, true);
    case "scrollUp": case "scrollDown":
      t.scrollTop += (act === "scrollUp" ? -1 : 1) * edLine();
      return codeSync(t);
    case "stmtUp": return edMoveStatement(t, false);
    case "stmtDown": return edMoveStatement(t, true);
  }
}

// The go-to-line field closes when the focus leaves it.
document.addEventListener("focusout", (ev) => {
  const t = ev.target;
  if (t && t.classList && t.classList.contains("code-goto-q")) {
    const bar = t.closest(".code-goto");
    setTimeout(() => { if (bar.isConnected && !bar.contains(document.activeElement)) bar.remove(); }, 0);
  }
}, true);
