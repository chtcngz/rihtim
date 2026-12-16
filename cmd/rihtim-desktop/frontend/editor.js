// The code editor of the app: a textarea over its highlighted copy, with line numbers, colored the
// way IntelliJ's dark theme colors YAML, properties, env files, shell, JSON, SQL, XML and config
// files. The textarea keeps the editing (caret, selection, undo); the copy under it only shows.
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

// codeEditor is the editor's markup; the textarea keeps the id given (the app's handlers go by it).
// check: the file's name, for its syntax check (yml, json, .env...); by default the language's. env:
// an env file whatever its name. entry: { service, id } when the text is one entry of a service's
// file: it is checked in that file, whose anchors (<<: *infra-env) it may use.
function codeEditor({ id = "", text = "", lang = "plain", readonly = false, check = "", env = false, entry = null }) {
  const n = lineCount(text);
  env = env || lang === "env";
  const name = readonly ? "" : check || ED_CHECK[lang] || (env ? ".env" : "");
  const ent = !readonly && entry ? `data-check-service="${edEsc(entry.service)}" data-check-entry="${edEsc(entry.id)}"` : "";
  return `<div class="code-editor" data-lang="${lang}" ${name ? `data-check="${edEsc(name)}" data-check-env="${env ? 1 : ""}"` : ""} ${ent} style="--digits:${String(n).length}">
    <div class="gutter"><div class="gutter-inner">${gutterText(n)}</div></div>
    <div class="code-area">
      <div class="curline"></div>
      <div class="errline"></div>
      <pre class="hl" aria-hidden="true"><code>${highlight(text, lang)}</code></pre>
      <textarea ${id ? `id="${id}"` : ""} class="code-input" spellcheck="false" wrap="off" autocomplete="off" autocapitalize="off" ${readonly ? "readonly" : ""}>${edEsc(text)}</textarea>
      <button class="code-problem" hidden title="Go to the line"></button>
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
    refreshHighlight(ed.querySelector("pre.hl code"), ta.value, ed.dataset.lang);
    const n = lineCount(ta.value);
    const g = ed.querySelector(".gutter-inner");
    if (g.dataset.n !== String(n)) {
      g.dataset.n = n;
      g.textContent = gutterText(n);
      ed.style.setProperty("--digits", String(n).length);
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
}

// codeErrLine puts the mark of the line the check found wrong where that line is now.
function codeErrLine(ed, ta) {
  const mark = ed.querySelector(".errline");
  if (!mark) return;
  const line = parseInt(ed.dataset.errLine, 10);
  mark.style.display = line > 0 ? "block" : "none";
  if (line > 0) mark.style.transform = `translateY(${ED_PAD + (line - 1) * edLine() - ta.scrollTop}px)`;
}

// codeCaret marks the caret's line.
function codeCaret(ta) {
  const ed = ta.closest(".code-editor");
  if (!ed) return;
  const line = lineCount(ta.value.slice(0, ta.selectionStart)) - 1;
  ed.querySelector(".curline").style.transform = `translateY(${ED_PAD + line * edLine() - ta.scrollTop}px)`;
}

// codeEnter keeps the line's indentation on Enter (and indents after a YAML key that opens a block).
function codeEnter(ta, ev) {
  const start = ta.selectionStart;
  const lineStart = ta.value.lastIndexOf("\n", start - 1) + 1;
  const line = ta.value.slice(lineStart, start);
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
  let at = 0;
  for (let i = 1; i < line && at >= 0; i++) at = ta.value.indexOf("\n", at) + 1 || -1;
  if (at < 0) return;
  ta.focus();
  ta.setSelectionRange(at, at);
  ta.scrollTop = Math.max(0, (line - 1) * edLine() - ta.clientHeight / 3);
  codeSync(ta);
});
document.addEventListener("scroll", (ev) => {
  if (ev.target.classList && ev.target.classList.contains("code-input")) codeSync(ev.target);
}, true);
document.addEventListener("selectionchange", () => {
  const a = document.activeElement;
  if (a && a.classList && a.classList.contains("code-input")) codeCaret(a);
});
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
  const sel = ta.value.slice(ta.selectionStart, ta.selectionEnd);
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
  const r = bar.querySelector(".code-find-rq").value, before = ta.value, n = f.hits.length;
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
  ta.value = text;
  ta.setSelectionRange(at, at);
  ta.scrollTop = top;
  ta.scrollLeft = left;
  ta.dispatchEvent(new Event("input", { bubbles: true }));
}

// edUndoKey: Ctrl+Z right after a replace-all takes it back, Ctrl+Y (Ctrl+Shift+Z) puts it in again.
// Any other edit since leaves the keys to the browser.
function edUndoKey(ta, ev) {
  const k = ev.key.toLowerCase(), redo = k === "y" || (k === "z" && ev.shiftKey);
  if (!redo && k === "z" && ta._edUndo && ta.value === ta._edUndo.after) {
    const u = ta._edUndo;
    ta._edUndo = null;
    ta._edRedo = u;
    edSetText(ta, u.before, u.at);
    return true;
  }
  if (redo && ta._edRedo && ta.value === ta._edRedo.before) {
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
  const q = bar.querySelector(".code-find-q").value;
  const matchCase = bar.querySelector(".code-find-case").getAttribute("aria-pressed") === "true";
  edFindLast = q;
  const hits = [];
  if (q) {
    const text = matchCase ? ta.value : ta.value.toLowerCase();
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
  const text = ta.value, lh = edLine(), cw = edCharWidth(ed);
  const line = lineCount(text.slice(0, s)) - 1;
  const lineStart = text.lastIndexOf("\n", s - 1) + 1;
  const y = line * lh, x = edCol(text, lineStart, s) * cw;
  if (y < ta.scrollTop || y + lh > ta.scrollTop + ta.clientHeight - ED_PAD * 2) ta.scrollTop = Math.max(0, y - ta.clientHeight / 3);
  if (x < ta.scrollLeft || x + 40 > ta.scrollLeft + ta.clientWidth - 30) ta.scrollLeft = Math.max(0, x - ta.clientWidth / 3);
  codeSync(ta);
}

// edFindPaint draws a mark under each match (the current one brighter).
function edFindPaint(ed, ta) {
  const f = ed._find, layer = ed.querySelector(".findmarks");
  if (!f || !layer) return;
  const text = ta.value, lh = edLine(), cw = edCharWidth(ed), len = f.q.length;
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
