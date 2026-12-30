// A query in a service's log runs in datacc: with the mouse on it, a button shows at its first line. On an
// error of the database, it leads to the query that failed. All of it is worked out for the line under the
// mouse only: nothing is done for the lines that come, so the log is as fast as without it.
// The PostgreSQL it ran on is found by the address in the log or the service's settings (LogSQLTargets).
"use strict";

// picks: the PostgreSQL chosen for a service whose log does not tell, until its containers change.
const LQ = { row: null, found: null, over: null, picks: {}, mouse: null, timer: 0 };

// What a query starts with, at the start of a message or after what stands before it. Written in one
// case, as programs write it: "Select an option" is no query.
const LQ_COMMENT = String.raw`(?:\/\*[^*]*\*\/\s*)?`;
const LQ_START = new RegExp(String.raw`(?:^|[\n|:\]})])\s*(${LQ_COMMENT}(?:(?:select|SELECT)\s|(?:with|WITH)\s+\S+\s*(?:\([^)]*\)\s*)?(?:as|AS)\s|(?:insert|INSERT)\s+(?:into|INTO)\s|(?:update|UPDATE)\s+\S+\s+(?:\S+\s+){0,2}?(?:set|SET)\s|(?:delete|DELETE)\s+(?:from|FROM)\s|(?:merge|MERGE)\s+(?:into|INTO)\s)[\s\S]*)$`);
const LQ_URL = /\bjdbc:(?:\w+:)?\w+:\/\/[^\s|]+/;

// p6spy writes a query twice: as it was prepared, then with its values. The second is the one to run.
// parts are the lines (or the pieces between "|") both are in.
function lqEffective(parts, glue) {
  const n = parts.length;
  const cuts = Array.from({ length: n - 1 }, (_, i) => i + 1).sort((a, b) => Math.abs(a - n / 2) - Math.abs(b - n / 2));
  const clean = (list) => list.join(glue).trim().replace(/;\s*$/, "");
  for (const cut of cuts) {
    const prepared = clean(parts.slice(0, cut)).split("?"), full = clean(parts.slice(cut));
    if (!prepared[0] || !full.startsWith(prepared[0])) continue;
    let at = prepared[0].length;
    const fits = prepared.slice(1).every((piece) => {
      const next = full.indexOf(piece, at);
      at = next + piece.length;
      return next >= 0;
    });
    if (fits && full.endsWith(prepared[prepared.length - 1]) && (prepared.length > 1 || full === prepared[0])) return full;
  }
  return "";
}

const lqNoTexts = (sql) => sql.replace(/'(?:[^']|'')*'|"[^"]*"|--[^\n]*|\/\*[\s\S]*?\*\//g, "''");

// logSQL is the query in a log record's message: { sql, url, reads (it only reads), open (values are missing) }.
function logSQL(logger, text) {
  if (text.length > 200000) return null;
  const url = (LQ_URL.exec(text) || [""])[0];
  const make = (sql) => {
    const code = lqNoTexts(sql = sql.trim().replace(/;\s*$/, ""));
    return sql && { sql, url, open: /\?(?![|&?])/.test(code), reads: /^[\s('']*(select|with|values|table|show)\b/i.test(code) && !/\b(insert\s+into|update\s+\S+(\s+\S+){0,2}\s+set|delete\s+from|merge\s+into|into)\b/i.test(code) };
  };
  // Hibernate's show-sql, which goes past the log.
  if (text.startsWith("Hibernate: ")) return LQ_START.test(text) ? make(text.slice(11)) : null;
  const many = /^[^\n]*\btook \d+\s*ms\b[^\n]*\n([\s\S]+)$/.exec(text);
  const one = /^\d+\|\d+\|\w+\|connection \d+\|(?:url [^|]*\|)?([\s\S]+)$/.exec(text);
  if (many || one) {
    const full = many ? lqEffective(many[1].split("\n"), "\n") : lqEffective(one[1].split("|"), "|");
    if (full) return make(full);
  }
  const jdbc = /^Executing (?:prepared )?SQL (?:statement|query|update|batch update)[^[]*\[([\s\S]*)\]\s*$/.exec(text);
  if (jdbc) return make(jdbc[1]);
  const p6 = many || one || /(^|\.)(p6spy|SQL|SLF4JQueryLoggingListener)$/.test(logger);
  const m = LQ_START.exec(text);
  if (!m || (!p6 && text.slice(0, m.index + m[0].length - m[1].length).trim())) return null;
  // A sentence may start so too; the query of a program that logs elsewhere names a table.
  if (!p6 && !/\b(from|into|set)\b/i.test(m[1])) return null;
  // Its own format may write it twice too.
  return make(lqEffective(m[1].split("\n"), "\n") || m[1]);
}

// A line that starts a record; the others are the rest of the one above.
const lqHead = (line) => !!line.note || line.text.startsWith("Hibernate: ") || line.text.trimStart().startsWith("{") || line.parts.some(([cls, text]) => ["time", "level", "logger"].includes(cls) && text);

// lqRecord is the query in the record the line at i belongs to, with the record's place in lines.
function lqRecord(lines, i) {
  let from = i, to = i + 1;
  while (from > 0 && i - from < 500 && !lqHead(lines[from])) from--;
  while (to < lines.length && to - from < 1000 && !lqHead(lines[to])) to++;
  const list = lines.slice(from, to), head = list[0];
  if (list.some((l) => l.note || l.more)) return null;
  const of = (cls) => head.parts.filter(([c]) => c === cls).map(([, text]) => text).join("");
  let logger = of("logger").trim().replace(/^\((.*)\)$/, "$1"), text = lqHead(head) ? of("msg") : head.text;
  if (head.text.trimStart().startsWith("{")) {
    try {
      const json = JSON.parse(head.text);
      logger = String(json.logger_name || json.logger || json["log.logger"] || "");
      text = String(json.message || json.msg || "");
    } catch { return null; }
  }
  const found = logSQL(logger, [text, ...list.slice(1).map((l) => l.text)].join("\n").trim());
  return found && { ...found, ...(found.open ? lqFill(found.sql, lqValues(lines, to, lqThread(head))) : null), from, to };
}

// What a Spring log line has between its time and its logger: the thread, which tells whose values follow.
// Spring Boot may write the application's name before it and a trace after it, which differs from
// query to query.
function lqThread(line) {
  if (line.text.startsWith("{")) {
    const json = /"(?:thread_name|thread|process\.thread\.name)"\s*:\s*"([^"]+)"/.exec(line.text);
    return json ? json[1] : "";
  }
  const at = line.text.slice(0, 400), boot = / --- ((?:\[[^\]]*\] ?)+)/.exec(at);
  if (!boot) return (/\[([^\]\s][^\]]*-\d+|main)\]/.exec(at) || ["", ""])[1];
  return (boot[1].match(/[^[\]]+/g) || []).map((x) => x.trim()).filter((x) => x && !/^[0-9a-f]{16,32}([-,]|$)/.test(x)).pop() || "";
}

// Hibernate 6 and later, Hibernate 5, and JdbcTemplate (StatementCreatorUtils).
const LQ_VALUES = [
  [/binding parameter \((\d+):(\w+)\) <- \[([\s\S]*)\]\s*$/, (m) => [m[1], m[2], m[3]]],
  [/binding parameter \[(\d+)\] as \[(\w+)\] - \[([\s\S]*)\]\s*$/, (m) => [m[1], m[2], m[3]]],
  [/Setting SQL statement parameter value: column index (\d+), parameter value \[([\s\S]*)\], value class \[([^\]]*)\], SQL type/, (m) => [m[1], m[3], m[2]]],
];

// lqValues are the values logged after a query in its own thread, by their place.
function lqValues(lines, i, thread) {
  const out = [];
  if (!thread) return out;
  for (const end = Math.min(lines.length, i + 1000); i < end; i++) {
    if (!lqHead(lines[i]) || lqThread(lines[i]) !== thread) continue;
    let text = lines[i].text;
    for (let j = i + 1; j < end && !lqHead(lines[j]); j++) text += `\n${lines[j].text}`;
    const found = LQ_VALUES.map(([re, of]) => { const m = re.exec(text); return m && of(m); }).find(Boolean);
    // The next batch of values, or anything else of this thread, is not this query's.
    if (!found || out[found[0]]) break;
    out[found[0]] = found.slice(1);
  }
  return out;
}

// lqFill puts the values in the places of the question marks, or changes nothing when one is missing or
// cannot be written as SQL.
function lqFill(sql, values) {
  let n = 0, whole = true;
  const full = sql.replace(/'(?:[^']|'')*'|"[^"]*"|--[^\n]*|\/\*[\s\S]*?\*\/|\?/g, (piece) => {
    if (piece !== "?") return piece;
    const [type, value] = values[++n] || [];
    const text = type === undefined ? null : lqLiteral(type, value);
    whole = whole && text !== null;
    return text;
  });
  return whole && n && values.length === n + 1 ? { sql: full, open: false } : null;
}

function lqLiteral(type, value) {
  if (value === "null" || value === "<null>") return "null";
  if (/binary|blob|array|bytea|^\[|other|struct/i.test(type)) return null;
  if (/^(tinyint|smallint|integer|bigint|float|real|double|decimal|numeric|java\.lang\.(Byte|Short|Integer|Long|Float|Double)|java\.math\.Big\w+)$/i.test(type)) return /^-?\d+(\.\d+)?(E[+-]?\d+)?$/i.test(value) ? value : null;
  if (/^(boolean|bit|java\.lang\.Boolean)$/i.test(type)) return /^(true|false)$/.test(value) ? value : null;
  return `'${value.replace(/'/g, "''")}'`;
}

const LQ_ERROR = /\bSQLState\b|\bSQL\w*Exception\b|\bPSQLException\b|\bSqlExceptionHelper\b|\bDataIntegrityViolationException\b|\bBatchUpdateException\b|\bbad SQL grammar\b/;
// How far back the query of an error is looked for: a thread is used again by the next request.
const LQ_BACK = 3000, LQ_BACK_MS = 60000;

// What the database's message names must be in the query: relation "x", column "x"… A constraint's name
// tells nothing.
const lqNamed = (text) => [...text.matchAll(/\b(?:relation|table|column|function) "?([\w.]+)"?(?= does not exist| of relation| violates|\(| already)|\bof relation "([\w.]+)"|\bcolumn "([\w.]+)"/g)].map((m) => (m[1] || m[2] || m[3]).split(".").pop().toLowerCase());
const lqFlat = (sql) => sql.replace(/\s+/g, " ").trim().toLowerCase();

// lqError is what is known of the query behind the error at i: { error, from, to, sql, at }, null when the
// record at i is no error of a database. at is the query's line, -1 when only the error itself has it; no
// sql: it cannot be told.
function lqError(lines, i) {
  let from = i, to = i + 1;
  while (from > 0 && i - from < 500 && !lqHead(lines[from])) from--;
  while (to < lines.length && to - from < 1000 && !lqHead(lines[to])) to++;
  const head = lines[from];
  if (head.note || !lqHead(head) || !/^(error|warn|fatal)$/i.test(head.level || "")) return null;
  const text = lines.slice(from, to).map((l) => l.text).join("\n");
  if (!LQ_ERROR.test(text)) return null;
  // Spring and Hibernate may name it themselves, without its values.
  const said = /\[((?:select|insert|update|delete|with|merge)\s[^\n]*?)\](?=;|\s*$|\s\[|\n|\sviolates)/im.exec(text);
  const told = said ? lqFlat(said[1]).split("?")[0] : "", named = lqNamed(text);
  const thread = lqThread(head), at = Date.parse(head.at), error = { error: true, from, to, sql: "", at: -1 };
  for (let j = from - 1, seen = 0; thread && j >= 0 && from - j <= LQ_BACK && seen < 5; j--) {
    if (!lqHead(lines[j])) continue;
    if (at - Date.parse(lines[j].at) > LQ_BACK_MS) break;
    if (lines[j].note === "started") break;
    if (lines[j].note || lqThread(lines[j]) !== thread) continue;
    const q = lqRecord(lines, j);
    if (!q) continue;
    seen++;
    const sql = lqFlat(q.sql);
    if (told ? sql.startsWith(told) : named.every((n) => sql.includes(n))) return { ...error, sql: q.sql, open: q.open, url: q.url, at: j };
  }
  return said ? { ...error, sql: said[1], open: said[1].includes("?"), url: "" } : error;
}

function lqButton() {
  let b = document.getElementById("log-sql");
  if (!b) {
    b = document.createElement("div");
    b.id = "log-sql";
    b.className = "log-sql hidden";
  }
  return b;
}

function lqHide() {
  LQ.row = LQ.found = null;
  lqButton().classList.add("hidden");
}

function lqShow(row) {
  const l = state.logs, rows = row.parentElement, line = rows.lines && rows.lines[[...rows.children].indexOf(row)];
  const all = line && (l.old && l.old.includes(line) ? l.old : l.lines), at = line ? all.indexOf(line) : -1;
  const found = at >= 0 ? lqRecord(all, at) || lqError(all, at) : null;
  if (!found || !found.sql) return lqHide();
  Object.assign(LQ, { row, found: { ...found, line: found.error && all[found.at], service: l.service, root: state.workspace.root } });
  // At the first of its lines that is in view.
  const log = $("#log"), top = log.getBoundingClientRect().top;
  let first = row;
  for (let r = row; r && all.indexOf(rows.lines[[...rows.children].indexOf(r)]) >= found.from && r.getBoundingClientRect().top >= top; r = r.previousElementSibling) first = r;
  const b = lqButton(), run = found.reads && !found.open && !found.error;
  b.innerHTML = `${found.error && found.at >= 0 ? `<button data-lq="show">${__("Show its SQL")}</button>` : ""}<button data-lq="open">${EXP_KINDS.postgres.icon}${run ? __("Run in datacc") : __("Open in datacc")}</button>`;
  b.lastElementChild.title = found.error ? `${__("The query that failed. It is only written into a console.")}\n${found.sql.slice(0, 600)}` : found.open ? __("The log does not have the values of this query: fill in the question marks there") : run ? found.sql.slice(0, 600) : __("It changes data, so it is only written into a console. You run it there.");
  if (b.parentElement !== log.parentElement) log.parentElement.append(b);
  b.style.top = `${Math.max(0, first.getBoundingClientRect().top - log.parentElement.getBoundingClientRect().top)}px`;
  b.style.right = `${log.offsetWidth - log.clientWidth + 10}px`;
  b.classList.remove("hidden");
}

document.addEventListener("mouseover", (ev) => {
  if (ev.target.closest("#log-sql")) return;
  // Not while text is being selected.
  lqAt(ev.buttons ? null : ev.target.closest("#log .line"));
});
function lqAt(row) {
  if (row === LQ.row && row) return;
  if (!row || !state.workspace) { if (LQ.found) lqHide(); return; }
  lqShow(row);
}
document.addEventListener("mousemove", (ev) => { LQ.mouse = ev.buttons || !ev.target.closest("#log") ? null : [ev.clientX, ev.clientY]; }, { passive: true });
// The button lies over the log: the wheel on it scrolls the log.
document.addEventListener("wheel", (ev) => {
  if (!ev.target.closest("#log-sql")) return;
  LQ.mouse = [ev.clientX, ev.clientY];
  lqHide();
  $("#log").scrollTop += ev.deltaY;
}, { passive: true });
document.addEventListener("scroll", (ev) => {
  // A log that goes on under the button leaves it: the query it is for is known.
  if (ev.target.id !== "log" || (!LQ.found && !LQ.mouse) || lqButton().matches(":hover")) return;
  if (LQ.found) lqHide();
  if (!LQ.mouse) return;
  // The mouse is on another line now, without having moved.
  clearTimeout(LQ.timer);
  LQ.timer = setTimeout(() => {
    const at = LQ.mouse && document.elementFromPoint(...LQ.mouse);
    if (at && !at.closest("#log-sql")) lqAt(at.closest("#log .line"));
  }, 120);
}, true);

document.addEventListener("click", (ev) => {
  if (LQ.over && !ev.target.closest(".sp-pop")) lqClose();
  const pick = ev.target.closest("[data-lq-pick]");
  if (pick) {
    const { found, list } = LQ.over;
    lqClose();
    LQ.picks[`${found.root}\n${found.service}`] = list[Number(pick.dataset.lqPick)].id;
    return lqOpen(found, list[Number(pick.dataset.lqPick)]);
  }
  const b = ev.target.closest("#log-sql button"), found = LQ.found;
  if (!b || !found) return;
  if (b.dataset.lq === "open") return lqRun(found, b.getBoundingClientRect());
  // The log stops there: it would go on under the eyes.
  lqHide();
  goToLine(state.logs, found.line);
});
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || !LQ.over) return;
  ev.stopImmediatePropagation();
  lqClose();
}, true);

function lqClose() {
  LQ.over.el.remove();
  LQ.over = null;
}

async function lqRun(found, at) {
  lqHide();
  let list;
  try { list = await api().LogSQLTargets(found.root, found.service, found.url); } catch (e) { return toast(__("Could not open the query"), String(e), "error"); }
  if (!state.workspace || state.workspace.root !== found.root) return;
  const known = list.length === 1 ? list[0] : list.find((t) => t.id === LQ.picks[`${found.root}\n${found.service}`]);
  if (known) return lqOpen(found, known);
  // The log does not tell which: the developer does.
  const el = document.createElement("div");
  el.className = "sp-pop";
  el.setAttribute("role", "dialog");
  el.innerHTML = `<b>${__("Which PostgreSQL?")}</b><p>${__("The log does not say where this query ran.")}</p><div class="lq-list">${list.map((t, i) => `<button class="btn" data-lq-pick="${i}">${esc(t.name)}</button>`).join("")}</div>`;
  document.body.append(el);
  el.style.left = `${Math.max(8, Math.min(at.left, innerWidth - el.offsetWidth - 8))}px`;
  el.style.top = `${Math.max(8, Math.min(at.bottom + 6, innerHeight - el.offsetHeight - 8))}px`;
  if (LQ.over) lqClose();
  LQ.over = { el, found, list };
}

async function lqOpen(found, target) {
  await openExplorer(target.id);
  const answer = await xpSendSQL(target.id, { sql: found.sql, database: target.database, run: !!found.reads && !found.open && !found.error });
  if (answer !== "old") return;
  await api().CopyText(found.sql);
  toast(__("The query was copied"), __("The datacc in use cannot take a query from the log yet. Paste it into a console there, or update datacc under Tools → Service UI Images."));
}
