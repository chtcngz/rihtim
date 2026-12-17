// The code editor of the app: a textarea under its highlighted copy, with line numbers, indent guides
// and folding, colored the way IntelliJ's New UI theme colors YAML, properties, env files, shell, JSON,
// SQL, XML and config files. The textarea keeps the editing (caret, selection, undo); the copy over it
// only shows (it takes no clicks), so the selection is drawn under the text.
"use strict";

// px: the line height of the editor's CSS (--ed-line), as the text size has it (appearance.js)
const edLine = () => (typeof lookEdLine === "function" ? lookEdLine() : 19);
const ED_PAD = 8;             // px: its top padding
const ED_MAX_COLORED = 300000; // characters: a longer text shows plain

const edEsc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const tok = (cls, s) => (s ? `<span class="t-${cls}">${edEsc(s)}</span>` : "");

// scan colors the parts of s its rules match; rules: [[regex source without groups, class], ...].
function scan(s, rules, flags = "g") {
  const re = new RegExp(rules.map(([r]) => `(${r})`).join("|"), flags);
  let out = "", last = 0, m;
  while ((m = re.exec(s))) {
    if (m[0] === "") { re.lastIndex++; continue; }
    let k = 1;
    while (m[k] === undefined) k++;
    out += edEsc(s.slice(last, m.index)) + tok(rules[k - 1][1], m[0]);
    last = m.index + m[0].length;
  }
  return out + edEsc(s.slice(last));
}

const R = {
  dq: `"(?:[^"\\\\]|\\\\.)*"`,
  sq: `'(?:[^']|'')*'`,
  hashComment: `(?:^|\\s)#.*$`,
  num: `-?\\b\\d+(?:\\.\\d+)?(?:[eE][+-]?\\d+)?\\b`,
  var: `\\$\\{[^}]*\\}`,
};

const yamlValue = (s) => scan(s, [[R.hashComment, "comment"], [R.dq, "str"], [R.sq, "str"], [`[&*][A-Za-z0-9_-]+`, "anchor"], [`^\\s*[|>][+-]?\\s*$`, "punct"]]);

const LANGS = {
  yaml(line) {
    if (/^\s*#/.test(line)) return tok("comment", line);
    if (/^(---|\.\.\.)\s*$/.test(line)) return tok("punct", line);
    const m = line.match(/^(\s*)((?:-\s+)*)("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|<<|[^\s#'"-][^#]*?|-[^\s#][^#]*?)(\s*:)(?=\s|$)(.*)$/);
    if (m) return edEsc(m[1]) + tok("punct", m[2]) + tok("key", m[3]) + edEsc(m[4]) + yamlValue(m[5]);
    const d = line.match(/^(\s*)(-)(\s.*|)$/);
    if (d) return edEsc(d[1]) + tok("punct", d[2]) + yamlValue(d[3]);
    return yamlValue(line);
  },
  properties(line) {
    if (/^\s*[#!]/.test(line)) return tok("comment", line);
    const m = line.match(/^(\s*)((?:\\.|[^=:\s\\])+)(\s*[=:]\s*|\s+)(.*)$/);
    if (m) return edEsc(m[1]) + tok("key", m[2]) + edEsc(m[3]) + `<span class="t-str">${scan(m[4], [[R.var, "var"]])}</span>`;
    return edEsc(line);
  },
  env(line) {
    if (/^\s*#/.test(line)) return tok("comment", line);
    const m = line.match(/^(\s*)(export\s+)?([A-Za-z_][A-Za-z0-9_.-]*)(\s*=)(.*)$/);
    if (m) return edEsc(m[1]) + tok("kw", m[2]) + tok("key", m[3]) + edEsc(m[4]) + `<span class="t-str">${scan(m[5], [[R.hashComment, "comment"], [R.var, "var"]])}</span>`;
    return edEsc(line);
  },
  sh(line) {
    return scan(line, [[R.hashComment, "comment"], [R.dq, "str"], [`'[^']*'`, "str"],
      [`\\$\\{[^}]*\\}|\\$[A-Za-z_][A-Za-z0-9_]*|\\$[0-9@#?*!$-]`, "var"],
      [`\\b(?:if|then|else|elif|fi|for|while|until|do|done|case|esac|in|function|return|exit|set|export|local|readonly|shift|source|trap|echo|cd|exec)\\b`, "kw"]]);
  },
  json(line) {
    return scan(line, [[`"(?:[^"\\\\]|\\\\.)*"(?=\\s*:)`, "jkey"], [R.dq, "str"], [R.num, "num"], [`\\b(?:true|false|null)\\b`, "kw"]]);
  },
  sql(line) {
    return scan(line, [[`--.*$`, "comment"], [R.sq, "str"], [R.num, "num"],
      [`\\b(?:select|from|where|and|or|not|null|insert|into|values|update|set|delete|create|alter|drop|table|index|view|schema|database|extension|if|exists|primary|key|foreign|references|unique|default|grant|on|to|all|privileges|user|role|with|password|owner|as|join|left|right|inner|outer|group|by|order|limit|begin|commit|returns|function|language|trigger|sequence|cascade|constraint|check|varchar|text|integer|int|bigint|boolean|timestamp|uuid|serial|true|false)\\b`, "kw"]], "gi");
  },
  xml(line) {
    return scan(line, [[`<!--.*?-->`, "comment"], [`<\\/?[A-Za-z_][\\w:.-]*|\\/?>|<\\?xml|\\?>`, "tag"], [R.dq, "str"], [R.sq, "str"], [`\\b[\\w:.-]+(?==)`, "attr"]]);
  },
  conf(line) {
    return scan(line, [[`(?:^|\\s)(?:#|//|;).*$`, "comment"], [`^\\s*\\[[^\\]]+\\]`, "key"], [`^\\s*[A-Za-z_][\\w.-]*(?=\\s*[:=])`, "key"],
      [R.dq, "str"], [R.sq, "str"], [R.var, "var"], [R.num, "num"], [`\\b(?:true|false|on|off|yes|no)\\b`, "kw"]]);
  },
  plain: edEsc,
};

// langOf: the language of a file by its name.
function langOf(name) {
  const n = String(name || "").toLowerCase().split(/[\\/]/).pop();
  const ext = n.includes(".") ? n.slice(n.lastIndexOf(".") + 1) : "";
  if (n.startsWith(".env") || ext === "env") return "env";
  if (n === "dockerfile" || n.endsWith(".dockerfile")) return "sh";
  return {
    yml: "yaml", yaml: "yaml", properties: "properties", sh: "sh", bash: "sh", json: "json", sql: "sql",
    xml: "xml", jrxml: "xml", html: "xml", xsd: "xml", conf: "conf", cfg: "conf", ini: "conf", toml: "conf",
    cnf: "conf", hcl: "conf",
  }[ext] || "plain";
}

function highlight(text, lang, final = true) {
  if (text.length > ED_MAX_COLORED) return edEsc(text);
  const line = LANGS[lang] || LANGS.plain;
  // A file written on Windows ends its lines with \r\n: the rules see the line without the \r (in
  // JavaScript `.` and `$` stop before it, so no key of a CRLF file was colored).
  const color = (l) => (l.endsWith("\r") ? line(l.slice(0, -1)) : line(l));
  // A last empty line still takes its height under the textarea.
  return text.split("\n").map(color).join("\n") + (final && text.endsWith("\n") ? " " : "");
}

// The languages the editor checks as they are typed (the same check a save does), by the name the
// check goes by; a text of another language is not checked.
const ED_CHECK = { yaml: "file.yml", json: "file.json", env: ".env" };

function lineCount(text) {
  let n = 1;
  for (let i = text.indexOf("\n"); i >= 0; i = text.indexOf("\n", i + 1)) n++;
  return n;
}

function gutterText(n) {
  let out = "";
  for (let i = 1; i <= n; i++) out += i + "\n";
  return out;
}

// gutterFor: the numbers of the lines shown, those of the whole text (a folded block's counted on).
function gutterFor(n, folds) {
  if (!folds || !folds.length) return gutterText(n);
  let out = "", real = 0, k = 0;
  for (let i = 0; i < n; i++) {
    out += ++real + "\n";
    if (k < folds.length && folds[k].h === i) real += foldLines(folds[k++]);
  }
  return out;
}

// --- indent guides and folding ---------------------------------------------------------------------------
// As in IntelliJ: a thin line down each indentation level, and a chevron in the gutter by each line that
// opens a block (one indented deeper under it) that folds it away, leaving "…" after it. A folded block
// is taken out of the textarea (so the caret, the selection and the scroll go over what is shown), and
// kept beside it: the textarea's value still gives the whole text, folds put back, so what the screens
// read and save is never the folded one. Its lines are counted on in the gutter's numbers.

const TA_VALUE = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value");
const shown = (ta) => TA_VALUE.get.call(ta);       // the text the textarea shows (folds left out)
const foldMem = new Map(); // an editor's key -> { shown, folds }: its folds, kept as the screen is painted again
const foldPainted = new Map(); // a painted editor's token -> the folds it was painted with
let foldSeq = 0;

// A fold: h, the line (of the shown text) it hangs from; body, the lines taken out after it ("\n..." each).
const foldLines = (f) => (f.n !== undefined ? f.n : (f.n = lineCount(f.body) - 1));

// foldState: the textarea's folds; a textarea just painted takes those kept for its editor, when it
// shows the text they were kept with.
function foldState(ta) {
  let st = ta._fold;
  if (st) return st;
  st = ta._fold = { folds: [], shown: "", full: null, floor: null, lines: null, linesFor: null };
  const ed = ta.closest(".code-editor"), mem = ed && foldPainted.get(ed.dataset.foldInit);
  if (mem && mem.shown === shown(ta)) {
    st.folds = mem.folds.map((f) => ({ h: f.h, body: f.body }));
    st.shown = mem.shown;
  }
  return st;
}

function foldRemember(ta, st) {
  const ed = ta.closest(".code-editor"), key = ed && ed.dataset.foldKey;
  if (!key) return;
  if (st.folds.length) foldMem.set(key, { shown: st.shown, folds: st.folds });
  else foldMem.delete(key);
}

// foldExpand: the whole text, the folds (by line) put back in text.
function foldExpand(text, folds) {
  let out = "", at = 0, line = 0, pos = 0;
  for (const f of folds) {
    while (line < f.h) {
      const nl = text.indexOf("\n", pos);
      if (nl < 0) break;
      pos = nl + 1;
      line++;
    }
    let end = text.indexOf("\n", pos);
    if (end < 0) end = text.length;
    out += text.slice(at, end) + f.body;
    at = end;
  }
  return out + text.slice(at);
}

// foldEnds: for each fold, where its line ends in text (where its lines go back in).
function foldEnds(text, folds) {
  const out = [];
  let line = 0, pos = 0;
  for (const f of folds) {
    while (line < f.h) {
      const nl = text.indexOf("\n", pos);
      if (nl < 0) break;
      pos = nl + 1;
      line++;
    }
    const end = text.indexOf("\n", pos);
    out.push(end < 0 ? text.length : end);
  }
  return out;
}

// The textarea's value: the whole text, wherever the screens read it (a save, a draft, the check).
Object.defineProperty(HTMLTextAreaElement.prototype, "value", {
  configurable: true,
  enumerable: TA_VALUE.enumerable,
  get() {
    if (!this.classList.contains("code-input")) return TA_VALUE.get.call(this);
    const st = foldState(this);
    if (!st.folds.length) return TA_VALUE.get.call(this);
    foldSync(this, st);
    if (st.full === null) st.full = foldExpand(st.shown, st.folds);
    return st.full;
  },
  set(v) {
    // A text put in from outside is shown whole.
    if (this._fold && this._fold.folds.length) {
      this._fold.folds = [];
      this._fold.full = null;
      foldRemember(this, this._fold);
    }
    TA_VALUE.set.call(this, v);
  },
});

// foldReset puts text in, shown whole, the caret at its start: the editor's own replace-all.
function foldReset(ta, text) {
  ta.value = text;
  foldState(ta).shown = text;
}

// foldSync follows an edit of the shown text with the folds: one after the edit moves down or up with
// its line. Text typed at the end of a folded line goes before what is folded; a new line, after it.
function foldSync(ta, st) {
  const N = shown(ta), O = st.shown;
  if (N === O) return;
  st.full = null;
  if (!st.folds.length) { st.shown = N; return; }
  const min = Math.min(O.length, N.length);
  let p = 0, s = 0;
  while (p < min && O.charCodeAt(p) === N.charCodeAt(p)) p++;
  while (s < min - p && O.charCodeAt(O.length - 1 - s) === N.charCodeAt(N.length - 1 - s)) s++;
  const oldEnd = O.length - s, newEnd = N.length - s, d = N.length - O.length;
  const ends = foldEnds(O, st.folds);
  let lost = "";
  const moved = [];
  st.folds.forEach((f, k) => {
    const B = ends[k];
    if (B < p) moved.push({ at: B, body: f.body });
    else if (B === p && oldEnd === p) moved.push({ at: N.slice(p, newEnd).includes("\n") ? B : B + d, body: f.body });
    else if (B >= oldEnd) moved.push({ at: B + d, body: f.body });
    else lost += f.body; // the end of its line was edited away (an edit made by a script, not typed: foldGuard)
  });
  let text = N;
  if (lost) {
    // What it hid goes back in the text, where its line ended, unfolded.
    text = N.slice(0, p) + lost + N.slice(p);
    for (const m of moved) if (m.at >= p) m.at += lost.length;
    const a = ta.selectionStart, b = ta.selectionEnd, top = ta.scrollTop, left = ta.scrollLeft;
    TA_VALUE.set.call(ta, text);
    ta.setSelectionRange(a < p ? a : a + lost.length, b < p ? b : b + lost.length);
    ta.scrollTop = top;
    ta.scrollLeft = left;
    st.floor = text;
  }
  const NN = text;
  moved.sort((a, b) => a.at - b.at);
  const folds = [];
  let line = 0, pos = 0;
  for (const m of moved) {
    for (let i = NN.indexOf("\n", pos); i >= 0 && i < m.at; i = NN.indexOf("\n", i + 1)) { line++; pos = i + 1; }
    const last = folds[folds.length - 1];
    if (last && last.h === line) { last.body += m.body; last.n = undefined; }
    else folds.push({ h: line, body: m.body });
  }
  st.folds = folds;
  st.shown = NN;
  st.full = null;
  foldRemember(ta, st);
  if (lost) codeRefresh(ta);
}

// foldView: the shown text and its lines (kept while the text is the same).
function foldView(ta) {
  const st = foldState(ta);
  foldSync(ta, st);
  st.shown = shown(ta);
  if (st.linesFor !== st.shown) { st.lines = st.shown.split("\n"); st.linesFor = st.shown; }
  return st;
}

// indentCols: the columns a line's indentation takes (a tab to its stop of 4); -1 for a blank line.
function indentCols(line) {
  let c = 0;
  for (let i = 0; i < line.length; i++) {
    const ch = line.charCodeAt(i);
    if (ch === 32) c++;
    else if (ch === 9) c += 4 - (c % 4);
    else return ch === 13 ? -1 : c;
  }
  return -1;
}

// foldable: the line opens a block (the next line not blank is indented deeper).
function foldable(lines, i) {
  const base = indentCols(lines[i]);
  if (base < 0) return false;
  for (let j = i + 1; j < lines.length; j++) {
    const c = indentCols(lines[j]);
    if (c >= 0) return c > base;
  }
  return false;
}

// foldEnd: the last line of the block line i opens (its blank lines at the end left out), -1 if none.
function foldEnd(lines, i) {
  const base = indentCols(lines[i]);
  if (base < 0) return -1;
  let last = -1;
  for (let j = i + 1; j < lines.length; j++) {
    const c = indentCols(lines[j]);
    if (c < 0) continue;
    if (c <= base) break;
    last = j;
  }
  return last;
}

// foldOuter: the line of the block the line i is in (itself when it opens one), -1 if none.
function foldOuter(lines, i) {
  if (foldable(lines, i)) return i;
  let c = indentCols(lines[i]);
  for (let j = i - 1; j >= 0; j--) {
    const cj = indentCols(lines[j]);
    if (cj < 0) continue;
    if (c < 0) { c = cj; if (foldable(lines, j)) return j; continue; }
    if (cj < c) return j;
  }
  return -1;
}

// foldApply shows the text, folded as folds says; map moves an offset of the text shown before to the
// text shown now (the selection, so). The textarea's own undo does not go back past it (foldFloor).
function foldApply(ta, st, next, folds, map) {
  const a = map(ta.selectionStart), b = map(ta.selectionEnd), dir = ta.selectionDirection;
  const top = ta.scrollTop, left = ta.scrollLeft;
  st.folds = folds;
  st.shown = next;
  st.full = null;
  st.floor = next;
  TA_VALUE.set.call(ta, next);
  ta.setSelectionRange(a, b, dir);
  ta.scrollTop = top;
  ta.scrollLeft = left;
  foldRemember(ta, st);
  codeRefresh(ta);
}

// foldAt folds the block line i opens.
function foldAt(ta, i) {
  const st = foldView(ta), lines = st.lines, text = st.shown;
  if (st.folds.some((f) => f.h === i)) return false;
  const end = foldEnd(lines, i);
  if (end < 0) return false;
  const inner = new Map(st.folds.map((f) => [f.h, f]));
  let body = "", gone = 0, B = 0;
  for (let k = 0; k <= i; k++) B += lines[k].length + (k < i ? 1 : 0);
  for (let k = i + 1; k <= end; k++) {
    body += "\n" + lines[k] + (inner.has(k) ? inner.get(k).body : "");
    gone += lines[k].length + 1;
  }
  const folds = [];
  for (const f of st.folds) {
    if (f.h < i) folds.push(f);
    else if (f.h > end) folds.push({ h: f.h - (end - i), body: f.body });
  }
  folds.push({ h: i, body });
  folds.sort((x, y) => x.h - y.h);
  foldApply(ta, st, text.slice(0, B) + text.slice(B + gone), folds, (o) => (o <= B ? o : o >= B + gone ? o - gone : B));
  return true;
}

// unfoldAt shows again what the fold on line h hides.
function unfoldAt(ta, h) {
  const st = foldView(ta), f = st.folds.find((x) => x.h === h);
  if (!f) return false;
  const text = st.shown, B = foldEnds(text, [f])[0], n = foldLines(f);
  const folds = st.folds.filter((x) => x !== f).map((x) => (x.h > h ? { h: x.h + n, body: x.body } : x));
  foldApply(ta, st, text.slice(0, B) + f.body + text.slice(B), folds, (o) => (o <= B ? o : o + f.body.length));
  return true;
}

// unfoldAll shows the whole text.
function unfoldAll(ta) {
  const st = foldView(ta);
  if (!st.folds.length) return false;
  const ends = foldEnds(st.shown, st.folds), folds = st.folds;
  foldApply(ta, st, foldExpand(st.shown, folds), [], (o) => {
    let add = 0;
    for (let k = 0; k < folds.length && ends[k] < o; k++) add += folds[k].body.length;
    return o + add;
  });
  return true;
}

// foldAll folds every outermost block.
function foldAll(ta) {
  const caret = foldRealLine(ta);
  unfoldAll(ta);
  const st = foldView(ta), lines = st.lines, keep = [], folds = [];
  for (let i = 0; i < lines.length; i++) {
    keep.push(lines[i]);
    const end = foldable(lines, i) ? foldEnd(lines, i) : -1;
    if (end < 0) continue;
    folds.push({ h: keep.length - 1, body: "\n" + lines.slice(i + 1, end + 1).join("\n") });
    i = end;
  }
  if (!folds.length) return;
  const next = keep.join("\n");
  st.folds = folds; // for the caret's line, below
  const line = foldShownLine(st, caret);
  let at = 0;
  for (let k = 0; k < line; k++) at += keep[k].length + 1;
  foldApply(ta, st, next, folds, () => at);
}

// foldShownLine: the line shown for a line of the whole text (a folded one: the line it hangs from).
function foldShownLine(st, real) {
  let hidden = 0;
  for (const f of st.folds) {
    const head = f.h + hidden, n = foldLines(f);
    if (real <= head) break;
    if (real <= head + n) return f.h;
    hidden += n;
  }
  return real - hidden;
}

// foldRealOf: the line of the whole text a shown line is.
function foldRealOf(st, line) {
  let r = line;
  for (const f of st.folds) { if (f.h >= line) break; r += foldLines(f); }
  return r;
}

// foldRealLine: the caret's line in the whole text.
function foldRealLine(ta) {
  const st = foldState(ta);
  return foldRealOf(st, lineCount(shown(ta).slice(0, ta.selectionStart)) - 1);
}

// foldReveal unfolds the fold hiding a line of the whole text; the line shown for it.
function foldReveal(ta, real) {
  const st = foldView(ta);
  const line = foldShownLine(st, real);
  const f = st.folds.find((x) => x.h === line);
  if (f && foldRealOf(st, line) !== real) { unfoldAt(ta, line); return foldShownLine(foldView(ta), real); }
  return line;
}

// foldGuard: an edit over a folded line's end (deleting it, a selection over it) takes what is folded
// with it, as in IntelliJ: the fold opens first, so that the edit goes over the text, not past it.
function foldGuard(ta, a, b) {
  const st = ta._fold;
  if (!st || !st.folds.length || a >= b) return;
  foldSync(ta, st);
  const ends = foldEnds(st.shown, st.folds);
  const hit = st.folds.filter((f, k) => a <= ends[k] && ends[k] < b).map((f) => f.h);
  for (let k = hit.length - 1; k >= 0; k--) unfoldAt(ta, hit[k]);
}

// foldFloor: the textarea's undo would go back past a fold (to text that does not have what it took
// out), so at the text the last fold left, it stops.
const foldFloor = (ta) => !!(ta._fold && ta._fold.floor !== null && ta._fold.floor === shown(ta));

document.addEventListener("beforeinput", (ev) => {
  const ta = ev.target;
  if (!ta.classList || !ta.classList.contains("code-input")) return;
  const t = ev.inputType || "";
  if (t === "historyUndo" || t === "historyRedo") { if (foldFloor(ta)) ev.preventDefault(); return; }
  const st = ta._fold;
  if (!st || !st.folds.length) return;
  let a = ta.selectionStart, b = ta.selectionEnd;
  if (a === b && t.startsWith("delete")) {
    const v = shown(ta);
    if (t === "deleteContentBackward") a--;
    else if (t === "deleteContentForward") b++;
    else { a = v.lastIndexOf("\n", a - 1); const e = v.indexOf("\n", b); b = e < 0 ? v.length : e + 1; }
  }
  foldGuard(ta, Math.max(0, a), b);
}, true);

// foldToggle folds line i's block, or unfolds it.
function foldToggle(ta, i) {
  if (!unfoldAt(ta, i)) foldAt(ta, i);
  ta.focus({ preventScroll: true });
}

// codeMarks draws, for the lines in view, the gutter's chevrons and the "…" after each folded line.
function codeMarks(ta) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  const col = ed.querySelector(".fold-col"), ph = ed.querySelector(".foldph");
  if (!col || !ph) return;
  if (TA_VALUE.get.call(ta).length > ED_MAX_COLORED && !(ta._fold && ta._fold.folds.length)) { col.innerHTML = ""; ph.innerHTML = ""; return; }
  const st = foldView(ta), lines = st.lines, lh = edLine();
  const first = Math.max(0, Math.floor((ta.scrollTop - ED_PAD) / lh));
  const last = Math.min(lines.length - 1, first + Math.ceil(ta.clientHeight / lh) + 1);
  const folded = new Set(st.folds.map((f) => f.h));
  let marks = "", dots = "", cw = 0;
  for (let i = first; i <= last; i++) {
    const top = ED_PAD + i * lh - ta.scrollTop;
    if (folded.has(i)) {
      marks += `<div class="fm folded" data-line="${i}" style="top:${top}px" title="Expand (Ctrl+=)"></div>`;
      cw = cw || edCharWidth(ed);
      const x = 12 + edCol(lines[i], 0, lines[i].length) * cw + cw - ta.scrollLeft;
      dots += `<div data-line="${i}" style="top:${top}px;left:${x}px" title="Expand">…</div>`;
    } else if (foldable(lines, i)) {
      marks += `<div class="fm" data-line="${i}" style="top:${top}px" title="Collapse (Ctrl+−)"></div>`;
    }
  }
  col.innerHTML = marks;
  ph.innerHTML = dots;
  codeGuides(ed, ta, lines, first, last);
}

// codeGuides draws the indent guides of the lines in view: down each indentation level, a thin line
// (through blank lines too, to the depth of the lines around them). Only what is in view is drawn, a
// few lines over the text, so a long file costs no more than a short one.
function codeGuides(ed, ta, lines, first, last) {
  const layer = ed.querySelector(".guides");
  if (!layer) return;
  const unit = Number(ed.dataset.unit) || 0;
  if (!unit || first > last) { layer.innerHTML = ""; return; }
  const near = (i, dir) => {
    for (let j = i, n = 0; j >= 0 && j < lines.length && n < 500; j += dir, n++) {
      const c = indentCols(lines[j]);
      if (c >= 0) return c;
    }
    return 0;
  };
  const levels = [];
  let above = first > 0 ? near(first - 1, -1) : 0;
  for (let i = first; i <= last; i++) {
    let c = indentCols(lines[i]);
    if (c < 0) c = Math.min(above, near(i + 1, 1));
    else above = c;
    levels.push(Math.floor(c / unit));
  }
  const lh = edLine(), cw = edCharWidth(ed), top0 = ED_PAD + first * lh - ta.scrollTop;
  let html = "";
  const max = Math.max(0, ...levels);
  for (let k = 0; k < max; k++) {
    const x = 12 + k * unit * cw - ta.scrollLeft;
    if (x < 0) continue;
    for (let i = 0; i < levels.length; i++) {
      if (levels[i] <= k) continue;
      let j = i;
      while (j + 1 < levels.length && levels[j + 1] > k) j++;
      html += `<div style="left:${Math.round(x)}px;top:${top0 + i * lh}px;height:${(j - i + 1) * lh}px"></div>`;
      i = j;
    }
  }
  layer.innerHTML = html;
}

document.addEventListener("mousedown", (ev) => {
  const m = ev.target.closest && ev.target.closest(".code-editor .fm, .code-editor .foldph > div");
  if (!m) return;
  ev.preventDefault();
  const ta = m.closest(".code-editor").querySelector("textarea.code-input");
  if (ta) foldToggle(ta, Number(m.dataset.line));
});

// foldKey: Ctrl+− folds the block the caret is in, Ctrl+= (Ctrl++) unfolds it; with Shift, every block.
function foldKey(ta, ev) {
  if (!(ev.ctrlKey || ev.metaKey) || ev.altKey) return false;
  const c = ev.code, k = ev.key;
  const minus = k === "-" || k === "_" || c === "NumpadSubtract";
  const plus = k === "=" || k === "+" || c === "NumpadAdd";
  if (!minus && !plus) return false;
  if (ev.shiftKey) {
    if (minus) foldAll(ta); else unfoldAll(ta);
    return true;
  }
  const st = foldView(ta), line = lineCount(st.shown.slice(0, ta.selectionStart)) - 1;
  if (plus) {
    if (!unfoldAt(ta, line)) {
      // the fold the caret's line is under is shown: its own line
      const o = foldOuter(st.lines, line);
      if (o >= 0) unfoldAt(ta, o);
    }
    return true;
  }
  const o = foldOuter(st.lines, line);
  if (o >= 0) foldAt(ta, o);
  return true;
}

// indentUnit: the columns one level of a text's indentation takes (its smallest indentation).
function indentUnit(text, lang) {
  let unit = 0, at = 0;
  for (let n = 0; n < 2000 && at < text.length; n++) {
    let e = text.indexOf("\n", at);
    if (e < 0) e = text.length;
    const c = indentCols(text.slice(at, Math.min(e, at + 64)));
    if (c > 0 && (!unit || c < unit)) unit = c;
    at = e + 1;
  }
  if (unit < 2 || unit > 8) unit = lang === "yaml" || lang === "json" ? 2 : 4;
  return unit;
}


// codeEditor is the editor's markup; the textarea keeps the id given (the app's handlers go by it).
// check: the file's name, for its syntax check (yml, json, .env...); by default the language's. env:
// an env file whatever its name. entry: { service, id } when the text is one entry of a service's
// file: it is checked in that file, whose anchors (<<: *infra-env) it may use.
function codeEditor({ id = "", text = "", lang = "plain", readonly = false, check = "", env = false, entry = null }) {
  // The folds it had when last painted, if its text is the same.
  const key = id ? "id:" + id : "ed:" + ++foldSeq;
  const mem = id ? foldMem.get(key) : null;
  let view = text, folds = [];
  let init = "";
  if (mem && foldExpand(mem.shown, mem.folds) === text) {
    ({ shown: view, folds } = mem);
    init = String(++foldSeq);
    foldPainted.set(init, { shown: view, folds });
    if (foldPainted.size > 64) foldPainted.delete(foldPainted.keys().next().value);
  } else foldMem.delete(key);
  const n = lineCount(view), unit = indentUnit(text, lang);
  env = env || lang === "env";
  const name = readonly ? "" : check || ED_CHECK[lang] || (env ? ".env" : "");
  const ent = !readonly && entry ? `data-check-service="${edEsc(entry.service)}" data-check-entry="${edEsc(entry.id)}"` : "";
  return `<div class="code-editor" data-lang="${lang}" data-unit="${unit}" data-fold-key="${edEsc(key)}" ${init ? `data-fold-init="${init}"` : ""} ${name ? `data-check="${edEsc(name)}" data-check-env="${env ? 1 : ""}"` : ""} ${ent} style="--digits:${String(lineCount(text)).length}">
    <div class="gutter"><div class="gutter-inner">${gutterFor(n, folds)}</div><div class="curnum"></div><div class="fold-col"></div></div>
    <div class="code-area">
      <div class="curline"></div>
      <div class="errline"></div>
      <div class="guides"></div>
      <pre class="hl" aria-hidden="true"><code>${highlight(view, lang)}</code></pre>
      <textarea ${id ? `id="${id}"` : ""} class="code-input" spellcheck="false" wrap="off" autocomplete="off" autocapitalize="off" ${readonly ? "readonly" : ""}>\n${edEsc(view)}</textarea>
      <div class="foldph"></div>
      <button class="code-problem" hidden title="Go to the line"></button>
      <button class="code-zoom" tabindex="-1" title="Reset the editor's font to the default (Ctrl+0)"></button>
    </div></div>`;
}

// --- the syntax check, as it is typed --------------------------------------------------------------------

const checkTimers = new WeakMap();
const checkSeq = new WeakMap();

// codeCheck checks the editor's text (a moment after the last key) and shows what is wrong: the line,
// marked, and the message at the bottom.
function codeCheck(ta, delay = 350) {
  const ed = ta.closest(".code-editor");
  if (!ed || !ed.dataset.check) return;
  clearTimeout(checkTimers.get(ta));
  checkTimers.set(ta, setTimeout(async () => {
    const app = window.go && window.go.main && window.go.main.App;
    if (!app || !app.CheckText || !ta.isConnected) return;
    const seq = (checkSeq.get(ta) || 0) + 1;
    checkSeq.set(ta, seq);
    let problem = "";
    try {
      if (ed.dataset.checkEntry && app.CheckServiceYAMLText) await app.CheckServiceYAMLText(ed.dataset.checkService, ed.dataset.checkEntry, ta.value);
      else await app.CheckText(ed.dataset.check, ta.value, !!ed.dataset.checkEnv);
    } catch (e) {
      problem = String(e && e.message ? e.message : e);
    }
    if (checkSeq.get(ta) !== seq || !ta.isConnected) return; // a newer check is on its way
    codeProblem(ed, ta, problem);
  }, delay));
}

// codeProblem shows what the check found ("" : nothing wrong).
function codeProblem(ed, ta, problem) {
  // "file.yml: yaml: line 3: mapping values...": the line, and the message without the file's name.
  const msg = problem.replace(/^[^:\n]*\.(?:ya?ml|json|env)[^:\n]*:\s*/i, "").replace(/^\.env[^:\n]*:\s*/i, "").replace(/^yaml:\s*/, "");
  const m = msg.match(/\bline (\d+)\b/);
  ed.dataset.errLine = problem && m ? m[1] : "";
  ed.classList.toggle("has-problem", !!problem);
  const b = ed.querySelector(".code-problem");
  if (b) {
    b.hidden = !problem;
    b.textContent = problem ? "⚠ " + msg : "";
    b.title = problem ? (m ? `${problem}\nClick: go to line ${m[1]}` : problem) : "";
  }
  codeErrLine(ed, ta);
}

const pending = new WeakSet();

// Tokenization is line-local. Keep unchanged spans so typing in a long file
// doesn't rebuild thousands of tokens or change the textarea's layout.
const coloredBlocks = new WeakMap();
function refreshHighlight(code, text, lang) {
  if (text.length < 4096 || text.length > ED_MAX_COLORED) {
    coloredBlocks.delete(code);
    code.innerHTML = highlight(text, lang);
    return;
  }
  const old = coloredBlocks.get(code);
  if (!old) code.replaceChildren();
  const blocks = [];
  let start = 0;
  while (start < text.length) {
    let end = start;
    for (let i = 0; i < 128; i++) {
      const newline = text.indexOf("\n", end);
      end = newline < 0 ? text.length : newline + 1;
      if (end === text.length) break;
    }
    const block = text.slice(start, end);
    const index = blocks.length;
    const final = end === text.length;
    if (!old || old.lang !== lang || old.blocks[index] !== block || final !== (index === old.blocks.length - 1)) {
      const span = code.children[index] || code.appendChild(document.createElement("span"));
      span.innerHTML = highlight(block, lang, final);
    }
    blocks.push(block);
    start = end;
  }
  while (code.children.length > blocks.length) code.lastElementChild.remove();
  coloredBlocks.set(code, { lang, blocks });
}

// codeRefresh colors the text again after an edit (once per frame).
function codeRefresh(ta) {
  if (pending.has(ta)) return;
  pending.add(ta);
  requestAnimationFrame(() => {
    pending.delete(ta);
    const ed = ta.closest(".code-editor");
    if (!ed) return;
    const st = foldView(ta), text = st.shown;
    refreshHighlight(ed.querySelector("pre.hl code"), text, ed.dataset.lang);
    const n = lineCount(text);
    const g = ed.querySelector(".gutter-inner");
    const sig = n + "/" + st.folds.map((f) => f.h + ":" + foldLines(f)).join(",");
    if (g.dataset.n !== sig) {
      g.dataset.n = sig;
      g.textContent = gutterFor(n, st.folds);
      ed.style.setProperty("--digits", String(st.folds.reduce((t, f) => t + foldLines(f), n)).length);
    }
    codeSync(ta);
    codeCaret(ta);
  });
}

// codeSync moves the colored copy and the line numbers with the textarea's scroll.
function codeSync(ta) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  ed.querySelector("pre.hl code").style.transform = `translate(${-ta.scrollLeft}px, ${-ta.scrollTop}px)`;
  ed.querySelector(".gutter-inner").style.transform = `translateY(${-ta.scrollTop}px)`;
  codeErrLine(ed, ta);
  codeCaret(ta);
  codeMarks(ta);
}

// codeErrLine puts the mark of the line the check found wrong where that line is now.
function codeErrLine(ed, ta) {
  const mark = ed.querySelector(".errline");
  if (!mark) return;
  const line = parseInt(ed.dataset.errLine, 10);
  mark.style.display = line > 0 ? "block" : "none";
  if (line > 0) mark.style.transform = `translateY(${ED_PAD + foldShownLine(foldState(ta), line - 1) * edLine() - ta.scrollTop}px)`;
}

// codeCaret marks the caret's line.
function codeCaret(ta) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  const line = lineCount(shown(ta).slice(0, ta.selectionStart)) - 1;
  const y = `translateY(${ED_PAD + line * edLine() - ta.scrollTop}px)`;
  ed.querySelector(".curline").style.transform = y;
  // the caret line's number, brighter
  const num = ed.querySelector(".curnum");
  if (num) {
    num.style.transform = y;
    num.textContent = foldRealOf(foldState(ta), line) + 1;
  }
}

// codeEnter keeps the line's indentation on Enter (and indents after a YAML key that opens a block).
function codeEnter(ta, ev) {
  const start = ta.selectionStart;
  const lineStart = shown(ta).lastIndexOf("\n", start - 1) + 1;
  const line = shown(ta).slice(lineStart, start);
  let indent = line.match(/^\s*/)[0];
  const lang = ta.closest(".code-editor").dataset.lang;
  if (lang === "yaml" && /:\s*$/.test(line) && !/^\s*#/.test(line)) indent += "  ";
  if (lang === "json" && /[{[]\s*$/.test(line)) indent += "  ";
  ev.preventDefault();
  ta.setRangeText("\n" + indent, start, ta.selectionEnd, "end");
  ta.dispatchEvent(new Event("input", { bubbles: true }));
}

document.addEventListener("input", (ev) => {
  if (ev.target.classList && ev.target.classList.contains("code-input")) {
    codeRefresh(ev.target);
    codeCheck(ev.target);
  }
}, true);

// An editor put on the page is checked at once: a file opened shows what is wrong in it.
new MutationObserver(() => {
  const fresh = document.querySelectorAll(".code-editor:not([data-marked])");
  if (fresh.length) {
    fresh.forEach((ed) => (ed.dataset.marked = "1"));
    requestAnimationFrame(() => fresh.forEach((ed) => {
      const ta = ed.querySelector("textarea.code-input");
      if (ta && ta.isConnected) codeMarks(ta);
    }));
  }
  document.querySelectorAll(".code-editor[data-check]:not([data-checked])").forEach((ed) => {
    ed.dataset.checked = "1";
    const ta = ed.querySelector("textarea.code-input");
    if (ta) codeCheck(ta, 0);
  });
}).observe(document.documentElement, { childList: true, subtree: true });

// The message goes to the line it names.
document.addEventListener("click", (ev) => {
  const b = ev.target.closest && ev.target.closest(".code-problem");
  if (!b) return;
  const ed = b.closest(".code-editor"), ta = ed && ed.querySelector("textarea.code-input");
  const line = parseInt(ed && ed.dataset.errLine, 10);
  if (!ta || !(line > 0)) return;
  const to = foldReveal(ta, line - 1);
  let at = 0;
  for (let i = 0; i < to && at >= 0; i++) at = shown(ta).indexOf("\n", at) + 1 || -1;
  if (at < 0) return;
  ta.focus();
  ta.setSelectionRange(at, at);
  ta.scrollTop = Math.max(0, to * edLine() - ta.clientHeight / 3);
  codeSync(ta);
});
document.addEventListener("scroll", (ev) => {
  if (ev.target.classList && ev.target.classList.contains("code-input")) codeSync(ev.target);
}, true);
document.addEventListener("selectionchange", () => {
  const a = document.activeElement;
  if (a && a.classList && a.classList.contains("code-input")) codeCaret(a);
});
// Keys that put text over the selection (Enter, Tab) open the folds in it first.
window.addEventListener("keydown", (ev) => {
  const t = ev.target;
  if (!t.classList || !t.classList.contains("code-input")) return;
  if ((ev.key === "Enter" || ev.key === "Tab") && !t.readOnly) foldGuard(t, t.selectionStart, t.selectionEnd);
  if (foldKey(t, ev)) { ev.preventDefault(); ev.stopImmediatePropagation(); return; }
  // Ctrl+Z at the text the last fold left would go back past it (foldFloor).
  const k = ev.key.toLowerCase();
  if ((ev.ctrlKey || ev.metaKey) && !ev.altKey && (k === "z" || k === "y") && foldFloor(t) && !t._edUndo && !t._edRedo) ev.preventDefault();
}, true);

document.addEventListener("keydown", (ev) => {
  const t = ev.target;
  if (ev.key === "Enter" && !ev.ctrlKey && !ev.metaKey && !ev.altKey && t.classList && t.classList.contains("code-input") && !t.readOnly) codeEnter(t, ev);
}, true);

// --- find in the text (Ctrl+F) ------------------------------------------------------------------------
// The app runs without the browser's own find bar, so each editor has its own: Ctrl+F in the editor
// opens it over the text, Enter / Shift+Enter (and F3 / Shift+F3) go to the next / previous match,
// Escape closes it and leaves the match selected. Every match is marked under the text. Ctrl+R (as in
// IntelliJ) opens it with a second line to replace: Enter there replaces the match and goes to the next,
// Ctrl+Alt+Enter replaces them all. A replace is one step of the text's undo (Ctrl+Z).

const ED_FIND_MAX = 5000; // matches marked: more are counted, not drawn
const ED_REPLACE_TYPED = 100; // lines: a replace-all over more goes in at once (the browser types line by line)
let edFindLast = "";      // the last search, for the next editor opened

function edFindBar(ed) { return ed.querySelector(".code-find"); }

// edFindOpen shows the editor's find bar, with the selected text (one line) or the last search in it.
// replace: with its replace line (not in a read-only editor); Ctrl+F on an open one hides that line.
function edFindOpen(ed, replace = false) {
  const ta = ed.querySelector("textarea.code-input");
  if (!ta) return;
  let bar = edFindBar(ed);
  if (!bar) {
    bar = document.createElement("div");
    bar.className = "code-find";
    bar.innerHTML = `<div class="code-find-f"><input class="code-find-q" type="text" placeholder="Find" spellcheck="false" autocomplete="off" autocapitalize="off">
      <span class="code-find-n"></span>
      <button type="button" class="code-find-case" data-find="case" title="Match case" aria-pressed="false">Aa</button>
      <button type="button" data-find="prev" title="Previous match (Shift+Enter)">↑</button>
      <button type="button" data-find="next" title="Next match (Enter)">↓</button>
      <button type="button" data-find="close" title="Close (Escape)">✕</button></div>
      <div class="code-find-r">
        <input class="code-find-rq" type="text" placeholder="Replace" spellcheck="false" autocomplete="off" autocapitalize="off">
        <button type="button" data-find="replace" title="Replace this match and go to the next (Enter)">Replace</button>
        <button type="button" data-find="all" title="Replace every match (Ctrl+Alt+Enter)">Replace all</button>
      </div>`;
    ed.querySelector(".code-area").appendChild(bar);
    const marks = document.createElement("div");
    marks.className = "findmarks";
    ed.querySelector(".code-area").insertBefore(marks, ed.querySelector("pre.hl"));
  }
  bar.classList.toggle("replacing", replace && !ta.readOnly);
  const q = bar.querySelector(".code-find-q");
  const sel = shown(ta).slice(ta.selectionStart, ta.selectionEnd);
  if (sel && !sel.includes("\n")) q.value = sel;
  else if (!q.value) q.value = edFindLast;
  q.focus();
  q.select();
  edFindRun(ed, ta.selectionStart, true);
}

// edEdit puts str in place of the text from s to e as if typed, so that Ctrl+Z takes it back; the
// focus goes back where it was.
function edEdit(ta, s, e, str) {
  const back = document.activeElement, top = ta.scrollTop, left = ta.scrollLeft;
  ta.focus({ preventScroll: true });
  ta.setSelectionRange(s, e);
  let ok = false;
  try { ok = str ? document.execCommand("insertText", false, str) : s === e || document.execCommand("delete"); } catch (_) { ok = false; }
  if (!ok) {
    ta.setRangeText(str, s, e, "end");
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  }
  ta.scrollTop = top;
  ta.scrollLeft = left;
  if (back && back !== ta && back.isConnected) back.focus({ preventScroll: true });
}

// edReplace replaces the current match and goes to the next one.
function edReplace(ed) {
  const f = ed._find, bar = edFindBar(ed), ta = ed.querySelector("textarea.code-input");
  if (!f || !bar || !ta || ta.readOnly) return;
  if (f.cur < 0) return edFindRun(ed, 0, true);
  const s = f.hits[f.cur], r = bar.querySelector(".code-find-rq").value;
  edEdit(ta, s, s + f.q.length, r);
  edFindRun(ed, s + r.length, true);
}

// edReplaceAll replaces every match, as one edit. Over many lines the browser would put the text in
// line by line, seconds on a big file, so then it goes in at once and its undo is the editor's own
// (edUndoKey): one step back, the edits before it are no longer undone.
function edReplaceAll(ed) {
  const f = ed._find, bar = edFindBar(ed), ta = ed.querySelector("textarea.code-input");
  if (!f || !bar || !ta || ta.readOnly || !f.hits.length) return;
  const r = bar.querySelector(".code-find-rq").value, before = shown(ta), n = f.hits.length;
  let out = "", last = 0;
  for (const h of f.hits) { out += before.slice(last, h) + r; last = h + f.q.length; }
  out += before.slice(last);
  const first = f.hits[0], end = f.hits[n - 1] + f.q.length;
  const lines = lineCount(before.slice(first, end));
  if (lines <= ED_REPLACE_TYPED) {
    // Short: typed in like any edit, so that Ctrl+Z goes on back through the earlier ones too.
    edEdit(ta, first, end, out.slice(first, out.length - (before.length - end)));
    ta.setSelectionRange(first, first);
  } else {
    edSetText(ta, out, first);
    ta._edUndo = { before, after: out, at: first };
    ta._edRedo = null;
  }
  edFindRun(ed, first, false);
  bar.querySelector(".code-find-n").textContent = `${n} replaced`;
  bar.classList.remove("none");
}

// edSetText puts the whole text in, the caret at at, the scroll where it was.
function edSetText(ta, text, at) {
  const top = ta.scrollTop, left = ta.scrollLeft;
  foldReset(ta, text);
  ta.setSelectionRange(at, at);
  ta.scrollTop = top;
  ta.scrollLeft = left;
  ta.dispatchEvent(new Event("input", { bubbles: true }));
}

// edUndoKey: Ctrl+Z right after a replace-all takes it back, Ctrl+Y (Ctrl+Shift+Z) puts it in again.
// Any other edit since leaves the keys to the browser.
function edUndoKey(ta, ev) {
  const k = ev.key.toLowerCase(), redo = k === "y" || (k === "z" && ev.shiftKey);
  if (!redo && k === "z" && ta._edUndo && shown(ta) === ta._edUndo.after) {
    const u = ta._edUndo;
    ta._edUndo = null;
    ta._edRedo = u;
    edSetText(ta, u.before, u.at);
    return true;
  }
  if (redo && ta._edRedo && shown(ta) === ta._edRedo.before) {
    const u = ta._edRedo;
    ta._edRedo = null;
    ta._edUndo = u;
    edSetText(ta, u.after, u.at);
    return true;
  }
  return false;
}

// edFindClose takes the bar and the marks away; the caret goes back to the text, on the match.
function edFindClose(ed) {
  const bar = edFindBar(ed);
  if (!bar) return;
  bar.remove();
  const marks = ed.querySelector(".findmarks");
  if (marks) marks.remove();
  ed._find = null;
  const ta = ed.querySelector("textarea.code-input");
  if (ta) { ta.focus(); codeCaret(ta); }
}

// edFindRun looks for the bar's text again; the current match is the first one at or after from.
// select: the match is selected and scrolled to (not while the text itself is being typed in).
function edFindRun(ed, from, select) {
  const bar = edFindBar(ed), ta = ed.querySelector("textarea.code-input");
  if (!bar || !ta) return;
  if (ta._fold && ta._fold.folds.length) {
    // what is folded is looked in too: the folds open
    const at = ta.selectionStart;
    unfoldAll(ta);
    if (from === at) from = ta.selectionStart;
  }
  const q = bar.querySelector(".code-find-q").value;
  const matchCase = bar.querySelector(".code-find-case").getAttribute("aria-pressed") === "true";
  edFindLast = q;
  const hits = [];
  if (q) {
    const text = matchCase ? shown(ta) : shown(ta).toLowerCase();
    const needle = matchCase ? q : q.toLowerCase();
    for (let at = text.indexOf(needle); at >= 0; at = text.indexOf(needle, at + needle.length)) hits.push(at);
  }
  let cur = hits.findIndex((h) => h >= from);
  if (cur < 0) cur = hits.length ? 0 : -1;
  ed._find = { q, hits, cur };
  edFindShow(ed, ta, select);
}

// edFindGo moves to the next (dir 1) or previous (dir -1) match, round the end.
function edFindGo(ed, dir) {
  const f = ed._find, ta = ed.querySelector("textarea.code-input");
  if (!f || !ta) return;
  if (!f.hits.length) return edFindRun(ed, 0, true);
  f.cur = (f.cur + dir + f.hits.length) % f.hits.length;
  edFindShow(ed, ta, true);
}

// edFindShow writes the count, selects the current match and marks them all.
function edFindShow(ed, ta, select) {
  const f = ed._find, bar = edFindBar(ed);
  if (!f || !bar) return;
  const n = bar.querySelector(".code-find-n");
  n.textContent = !f.q ? "" : f.hits.length ? `${f.cur + 1}/${f.hits.length}` : "No results";
  bar.classList.toggle("none", !!f.q && !f.hits.length);
  if (select && f.cur >= 0) {
    const s = f.hits[f.cur];
    ta.setSelectionRange(s, s + f.q.length);
    edFindScroll(ed, ta, s);
  }
  edFindPaint(ed, ta);
}

// edCharWidth: px, one character of the editor's font.
function edCharWidth(ed) {
  const code = ed.querySelector("pre.hl code");
  const c = edCharWidth.ctx || (edCharWidth.ctx = document.createElement("canvas").getContext("2d"));
  const st = getComputedStyle(code);
  c.font = `${st.fontStyle} ${st.fontWeight} ${st.fontSize} ${st.fontFamily}`;
  return c.measureText("0".repeat(100)).width / 100 || 7;
}

// edCol: the column the text up to at shows at, its tabs counted to their stops (tab-size 4).
function edCol(text, lineStart, at) {
  let col = 0;
  for (let i = lineStart; i < at; i++) col = text[i] === "\t" ? col + 4 - (col % 4) : col + 1;
  return col;
}

// edFindScroll brings the match at s into the textarea's view.
function edFindScroll(ed, ta, s) {
  const text = shown(ta), lh = edLine(), cw = edCharWidth(ed);
  const line = lineCount(text.slice(0, s)) - 1;
  const lineStart = text.lastIndexOf("\n", s - 1) + 1;
  const y = line * lh, x = edCol(text, lineStart, s) * cw;
  if (y < ta.scrollTop || y + lh > ta.scrollTop + ta.clientHeight - ED_PAD * 2) ta.scrollTop = Math.max(0, y - ta.clientHeight / 3);
  if (x < ta.scrollLeft || x + 40 > ta.scrollLeft + ta.clientWidth - 30) ta.scrollLeft = Math.max(0, x - ta.clientWidth / 3);
  codeSync(ta);
}

// edGoto selects len characters at a line (from 1) and column of the whole text, the fold over it
// opened, and scrolls it into view: a search's match opened in the editor.
function edGoto(ta, line, col = 0, len = 0) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  const to = foldReveal(ta, Math.max(0, line - 1));
  const text = shown(ta);
  let at = 0;
  for (let i = 0; i < to; i++) {
    const nl = text.indexOf("\n", at);
    if (nl < 0) break;
    at = nl + 1;
  }
  let end = text.indexOf("\n", at);
  if (end < 0) end = text.length;
  const s = Math.min(at + col, end), e = Math.min(s + len, end);
  ta.focus();
  ta.setSelectionRange(s, e);
  // The line a third down the view, as IntelliJ opens a match.
  ta.scrollTop = Math.max(0, to * edLine() - ta.clientHeight / 3);
  edFindScroll(ed, ta, s);
}

// edFindPaint draws a mark under each match (the current one brighter).
function edFindPaint(ed, ta) {
  const f = ed._find, layer = ed.querySelector(".findmarks");
  if (!f || !layer) return;
  const text = shown(ta), lh = edLine(), cw = edCharWidth(ed), len = f.q.length;
  let html = "", line = 0, lineStart = 0, scanned = 0;
  for (let k = 0; k < f.hits.length && k < ED_FIND_MAX; k++) {
    const s = f.hits[k];
    for (let i = text.indexOf("\n", scanned); i >= 0 && i < s; i = text.indexOf("\n", i + 1)) { line++; lineStart = i + 1; }
    scanned = s;
    const c0 = edCol(text, lineStart, s), c1 = edCol(text, lineStart, s + len);
    html += `<div class="${k === f.cur ? "cur" : ""}" style="top:${ED_PAD + line * lh}px;left:${12 + c0 * cw}px;width:${Math.max(2, (c1 - c0) * cw)}px"></div>`;
  }
  layer.innerHTML = html;
  layer.style.transform = `translate(${-ta.scrollLeft}px, ${-ta.scrollTop}px)`;
}

// The marks move with the text's scroll; an edit looks again (without moving the selection).
document.addEventListener("scroll", (ev) => {
  const t = ev.target;
  if (!t.classList || !t.classList.contains("code-input")) return;
  const layer = t.closest(".code-editor") && t.closest(".code-editor").querySelector(".findmarks");
  if (layer) layer.style.transform = `translate(${-t.scrollLeft}px, ${-t.scrollTop}px)`;
}, true);

document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (!t.classList) return;
  if (t.classList.contains("code-find-rq")) return ev.stopPropagation();
  if (t.classList.contains("code-find-q")) {
    ev.stopPropagation(); // the screens' own input handlers go by ids this field does not have
    const ed = t.closest(".code-editor"), ta = ed.querySelector("textarea.code-input");
    const f = ed._find, back = f && f.cur >= 0 ? f.hits[f.cur] : ta.selectionStart;
    return edFindRun(ed, back, true);
  }
  if (t.classList.contains("code-input")) {
    const ed = t.closest(".code-editor");
    if (ed && edFindBar(ed)) edFindRun(ed, t.selectionStart, false);
  }
}, true);

document.addEventListener("mousedown", (ev) => {
  // The buttons leave the focus where it is (in the find field or the text).
  if (ev.target.closest && ev.target.closest(".code-find button")) ev.preventDefault();
});

document.addEventListener("click", (ev) => {
  const b = ev.target.closest && ev.target.closest(".code-find [data-find]");
  if (!b) return;
  const ed = b.closest(".code-editor");
  const a = b.dataset.find;
  if (a === "close") return edFindClose(ed);
  if (a === "replace") return edReplace(ed);
  if (a === "all") return edReplaceAll(ed);
  if (a === "case") {
    b.setAttribute("aria-pressed", b.getAttribute("aria-pressed") === "true" ? "false" : "true");
    const f = ed._find;
    return edFindRun(ed, f && f.cur >= 0 ? f.hits[f.cur] : 0, true);
  }
  edFindGo(ed, a === "next" ? 1 : -1);
});

// edFindTarget: the editor Ctrl+F is for. The one the focus is in; else, when the screen has a single
// editor and nothing else to find in (a log's filter, the file browser's list), that one.
function edFindTarget(t) {
  const ed = t && t.closest && t.closest(".code-editor");
  if (ed) return ed;
  if (t && t.matches && t.matches("input, textarea, select, [contenteditable], .xterm *")) return null;
  if (document.getElementById("dk-log-filter") || document.getElementById("log-filter") || document.getElementById("cf-filter")) return null;
  const eds = [...document.querySelectorAll(".code-editor")].filter((e) => e.offsetParent !== null);
  return eds.length === 1 ? eds[0] : null;
}

// Before the screens' own keys (the file browser's Ctrl+F goes to its list's filter, Escape closes a
// dialog): in an editor these are the find bar's.
window.addEventListener("keydown", (ev) => {
  const mod = ev.ctrlKey || ev.metaKey, t = ev.target;
  const take = (fn) => { ev.preventDefault(); ev.stopImmediatePropagation(); fn(); };
  if (mod && !ev.altKey && !ev.shiftKey && (ev.key === "f" || ev.key === "F")) {
    const ed = edFindTarget(t);
    if (ed) return take(() => edFindOpen(ed));
    return;
  }
  if (mod && !ev.altKey && !ev.shiftKey && (ev.key === "r" || ev.key === "R")) {
    const ed = edFindTarget(t);
    if (ed) return take(() => edFindOpen(ed, true));
    return;
  }
  if (mod && !ev.altKey && (ev.key === "z" || ev.key === "Z" || ev.key === "y" || ev.key === "Y") && t.classList && t.classList.contains("code-input") && !t.readOnly) {
    if (edUndoKey(t, ev)) { ev.preventDefault(); ev.stopImmediatePropagation(); }
    return;
  }
  const ed = t && t.closest && t.closest(".code-editor");
  const bar = ed && edFindBar(ed);
  if (!bar) return;
  if (ev.key === "F3") return take(() => edFindGo(ed, ev.shiftKey ? -1 : 1));
  const inFind = t.classList.contains("code-find-q"), inReplace = t.classList.contains("code-find-rq");
  if (!inFind && !inReplace) return;
  if (ev.key === "Escape") return take(() => edFindClose(ed));
  // Tab goes between the two fields, over the buttons.
  if (ev.key === "Tab" && bar.classList.contains("replacing") && (inFind ? !ev.shiftKey : ev.shiftKey)) {
    return take(() => { const o = bar.querySelector(inFind ? ".code-find-rq" : ".code-find-q"); o.focus(); o.select(); });
  }
  if (ev.key !== "Enter") return;
  if (inReplace && mod && ev.altKey) return take(() => edReplaceAll(ed));
  if (inReplace && !ev.shiftKey && !mod) return take(() => edReplace(ed));
  return take(() => edFindGo(ed, ev.shiftKey ? -1 : 1));
}, true);

// --- zoom: Ctrl + mouse wheel, as in a browser ------------------------------------------------------------

// The editors' font is the same in all of them (appearance.js keeps it); a wheel's notches come as
// pixels on some machines, so they are added up to a step.
let edZoomAcc = 0;
document.addEventListener("wheel", (ev) => {
  if (!(ev.ctrlKey || ev.metaKey) || ev.altKey || typeof lookEdZoom !== "function") return;
  const ed = ev.target.closest && ev.target.closest(".code-editor");
  if (!ed) return;
  ev.preventDefault(); // not the page's own zoom
  const d = ev.deltaMode === 1 ? ev.deltaY * 40 : ev.deltaMode === 2 ? ev.deltaY * 400 : ev.deltaY;
  if (Math.sign(d) !== Math.sign(edZoomAcc)) edZoomAcc = 0;
  edZoomAcc += d;
  if (Math.abs(edZoomAcc) < 50) return;
  const step = edZoomAcc < 0 ? 1 : -1;
  edZoomAcc = 0;
  lookEdZoom(step);
}, { passive: false });

document.addEventListener("click", (ev) => {
  const b = ev.target.closest && ev.target.closest(".code-editor .code-zoom");
  if (!b || typeof lookEdZoom !== "function") return;
  ev.preventDefault();
  lookEdZoom(0);
  const ta = b.closest(".code-editor").querySelector("textarea.code-input");
  if (ta) ta.focus({ preventScroll: true });
});

// After the font changes (the zoom, or the app's text size) each editor draws its marks, guides and
// find marks again at the new size; on a zoom it keeps the line at its top (taken just before).
const edZoomFrom = new Map();
document.addEventListener("edzoom:before", () => {
  edZoomFrom.clear();
  const lh = edLine();
  for (const ta of document.querySelectorAll(".code-editor textarea.code-input")) {
    if (ta.offsetParent !== null) edZoomFrom.set(ta, [ta.scrollTop / lh, ta.scrollLeft / lh]);
  }
});
function edRelayout() {
  const lh = edLine();
  for (const ta of document.querySelectorAll(".code-editor textarea.code-input")) {
    if (ta.offsetParent === null) continue;
    const from = edZoomFrom.get(ta);
    if (from) {
      ta.scrollTop = Math.round(from[0] * lh);
      ta.scrollLeft = Math.round(from[1] * lh);
    }
    codeSync(ta);
    const ed = ta.closest(".code-editor");
    if (ed._find) edFindPaint(ed, ta);
  }
  edZoomFrom.clear();
}
document.addEventListener("edzoom:change", edRelayout);
document.addEventListener("look:change", edRelayout);
