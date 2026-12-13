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

function highlight(text, lang) {
  if (text.length > ED_MAX_COLORED) return edEsc(text);
  const line = LANGS[lang] || LANGS.plain;
  // A file written on Windows ends its lines with \r\n: the rules see the line without the \r (in
  // JavaScript `.` and `$` stop before it, so no key of a CRLF file was colored).
  const color = (l) => (l.endsWith("\r") ? line(l.slice(0, -1)) : line(l));
  // A last empty line still takes its height under the textarea.
  return text.split("\n").map(color).join("\n") + (text.endsWith("\n") ? " " : "");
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
// an env file whatever its name.
function codeEditor({ id = "", text = "", lang = "plain", readonly = false, check = "", env = false }) {
  const n = lineCount(text);
  env = env || lang === "env";
  const name = readonly ? "" : check || ED_CHECK[lang] || (env ? ".env" : "");
  return `<div class="code-editor" data-lang="${lang}" ${name ? `data-check="${edEsc(name)}" data-check-env="${env ? 1 : ""}"` : ""} style="--digits:${String(n).length}">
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
      await app.CheckText(ed.dataset.check, ta.value, !!ed.dataset.checkEnv);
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

// codeRefresh colors the text again after an edit (once per frame).
function codeRefresh(ta) {
  if (pending.has(ta)) return;
  pending.add(ta);
  requestAnimationFrame(() => {
    pending.delete(ta);
    const ed = ta.closest(".code-editor");
    if (!ed) return;
    ed.querySelector("pre.hl code").innerHTML = highlight(ta.value, ed.dataset.lang);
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
