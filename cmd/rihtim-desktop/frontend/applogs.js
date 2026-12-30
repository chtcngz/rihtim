// applogs.js: Rıhtım's own log, Activity › App Logs (ownlog.go). An entry is a row: when, how bad, which
// part of the app, what, and its values. The files have stand-ins in the place of names; the screen puts
// the real ones back where this run knows them, a copy keeps the stand-ins.
"use strict";

const OL = { program: "", part: "", level: "", text: "", names: true, limit: 0, data: null, seen: "", error: "", follow: true, open: new Set(), timer: 0, asked: 0 };
const OL_STEP = 500, OL_MOST = 2000, OL_EVERY = 2000;
const OL_PROGRAMS = [["rihtim", __("Window")], ["engine-helper", __("Docker engine helper")], ["command", __("Command line")]];
const OL_LEVELS = [["", __("All"), "all"], ["warn", __("Warnings and errors"), "warns"], ["error", __("Errors"), "errors"]];
const OL_LONG = 70; // characters of a value that gets a line of its own
const OL_FOLD = 4;  // lines of a long value that show before it is opened

const olShown = () => state.view === "activity" && state.activityTab === "app" && !!document.getElementById("ol-log");
const olKey = (r) => `${r.at} ${r.part} ${r.text}`;
const olLevel = (r) => ({ ERROR: "error", WARN: "warn", DEBUG: "debug" })[r.level] || "info";
// A part has the same color each time (style.css: .src0…).
const olColor = (part) => [...part].reduce((n, c) => (n * 31 + c.charCodeAt(0)) >>> 0, 7) % 8;

// --- a row ------------------------------------------------------------------------------------------------

// The stand-ins there are names for, as one pattern; the longer one first.
const olFinders = new WeakMap();
function olFinder(names) {
  let re = olFinders.get(names);
  if (!re) olFinders.set(names, re = new RegExp(Object.keys(names).filter((k) => /^[a-z-]+-[0-9a-f]{5}$/.test(k)).sort((a, b) => b.length - a.length).join("|") || "(?!)", "g"));
  return re;
}

// olText is a text of the log for the page: real names in the stand-ins' places, and what was searched marked.
function olText(text, names) {
  const parts = [];
  let at = 0;
  if (names) for (const m of text.matchAll(olFinder(names))) {
    parts.push([text.slice(at, m.index)], [names[m[0]], m[0]]);
    at = m.index + m[0].length;
  }
  parts.push([text.slice(at)]);
  const find = OL.text.trim().toLowerCase(), whole = parts.map((p) => p[0]).join(""), low = whole.toLowerCase(), hits = [];
  // A letter that is longer in small ones (İ) would move the marks: then there are none.
  if (find && low.length === whole.length) for (let i = low.indexOf(find); i >= 0; i = low.indexOf(find, i + find.length)) hits.push([i, i + find.length]);
  let start = 0;
  return parts.map(([s, standIn]) => {
    let out = "", from = 0;
    for (const [a, b] of hits) {
      const x = Math.max(a - start, from), y = Math.min(b - start, s.length);
      if (x >= y) continue;
      out += `${esc(s.slice(from, x))}<mark>${esc(s.slice(x, y))}</mark>`;
      from = y;
    }
    out += esc(s.slice(from));
    start += s.length;
    return standIn ? `<span class="ol-name" title="${__("In the file: {0}", esc(standIn))}">${out}</span>` : out;
  }).join("");
}

function olMs(v) {
  const n = Number(v);
  if (!Number.isFinite(n)) return v;
  return n < 1000 ? `${n} ms` : n < 60000 ? `${(n / 1000).toFixed(1)} s` : __("{0} min {1} s", Math.floor(n / 60000), Math.round(n % 60000 / 1000));
}

// A value of many lines: the start of it, of a program's output the end, where the reason is.
function olBlockHTML(r, v, i, names) {
  const lines = v.text.split("\n"), key = `${olKey(r)} ${i}`;
  const find = OL.text.trim().toLowerCase();
  const more = lines.length - OL_FOLD, open = OL.open.has(key) || more <= 1;
  const shown = open ? lines : v.key === "output" ? lines.slice(-OL_FOLD) : lines.slice(0, OL_FOLD);
  // What was searched for lies in the part that does not show.
  const inside = !open && find && lines.some((l) => !shown.includes(l) && (l.toLowerCase().includes(find) || (names && olPlain(l, names).toLowerCase().includes(find))));
  const list = inside ? lines : shown;
  const fold = more > 1 && !inside ? `<button class="ol-fold" data-ol-open="${esc(key)}" aria-expanded="${open}">${open ? __("Show less") : v.key === "output" ? __("{0} more lines before", more) : __("{0} more lines", more)}</button>` : "";
  const text = `<div class="ol-lines">${list.map((l) => `<div>${/^\s+(at |\/|[\w$./-]+\.go:)/.test(l) ? `<span class="l-frame">${olText(l, names)}</span>` : olText(l, names) || " "}</div>`).join("")}</div>`;
  return `<div class="ol-block"><span class="ol-key">${esc(v.key)}</span>${v.key === "output" ? fold + text : text + fold}</div>`;
}

const olPlain = (text, names) => text.replace(olFinder(names), (m) => names[m]);

function olRowHTML(r, names) {
  const level = olLevel(r), values = r.values || [];
  const again = values.find((v) => v.key === "again" || v.key === "missed");
  const click = r.part === "window" && r.text === "click";
  const start = r.part === "app" && r.text === "started";
  let inline = "", below = "";
  values.forEach((v, i) => {
    if (v === again) return;
    if (v.block) below += olBlockHTML(r, v, i, names);
    else if (["err", "why", "said"].includes(v.key)) below += `<div class="ol-err">${olText(v.text, names)}</div>`;
    else if (v.text.length > OL_LONG) below += `<div class="ol-long"><span class="ol-key">${esc(v.key)}</span> ${olText(v.text, names)}</div>`;
    else if (v.text) inline += ` <span class="ol-kv"><span class="ol-key">${esc(v.key)}</span> ${v.key === "ms" ? esc(olMs(v.text)) : olText(v.text, names)}</span>`;
  });
  const d = new Date(r.at), p = (n, w = 2) => String(n).padStart(w, "0");
  const program = OL.program || r.program === "rihtim" ? "" : `<span class="tag ol-program">${esc((OL_PROGRAMS.find(([k]) => k === r.program) || [0, r.program])[1])}</span>`;
  return `<div class="ol-row ${level}${click ? " ol-click" : ""}${start ? " ol-start" : ""}">
    <span class="ol-time" title="${esc(d.toLocaleString(LANG))}">${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}<i>.${p(d.getMilliseconds(), 3)}</i></span>
    <span class="ol-level">${esc(r.level)}</span>
    <span class="ol-part src${olColor(r.part)}" title="${esc(r.part)}">${esc(r.part)}</span>
    <div class="ol-body">${program}<span class="ol-msg">${olText(r.text, names)}</span>${again ? ` <span class="ol-again" title="${__("The same line came {0} more times and is written once", esc(again.text))}">+${esc(again.text)}</span>` : ""}${inline}${below}</div>
    <button class="icon-btn ol-copy" data-ol="copy-row" title="${__("Copy this entry; names stay stand-ins")}" aria-label="${__("Copy this entry; names stay stand-ins")}">${IC.copy}</button>
  </div>`;
}

function olDay(at) {
  const d = new Date(at), today = new Date(), before = new Date(today);
  before.setDate(today.getDate() - 1);
  const day = d.toLocaleDateString(LANG, { weekday: "long", day: "numeric", month: "long", year: "numeric" });
  return d.toDateString() === today.toDateString() ? `${__("Today")} · ${day}` : d.toDateString() === before.toDateString() ? `${__("Yesterday")} · ${day}` : day;
}

// Rows of the log, a day's name before its first. prev: the row that stands before them.
function olRowsHTML(rows, prev) {
  const names = OL.names ? OL.data.names : null;
  return rows.map((r) => {
    const day = !prev || new Date(prev.at).toDateString() !== new Date(r.at).toDateString() ? `<div class="ol-day"><span>${esc(olDay(r.at))}</span></div>` : "";
    prev = r;
    return day + olRowHTML(r, names);
  }).join("");
}

// As the file has it: what is copied may be shared.
function olCopyText(r) {
  const values = (r.values || []).map((v) => (v.block ? `\n    ${v.key}:\n    | ${v.text.replace(/\n/g, "\n    | ")}` : ` ${v.key}=${/[\s"=]|^$/.test(v.text) ? `"${v.text}"` : v.text}`)).join("");
  return `${r.at} ${r.level.padEnd(5)} ${r.part}: ${r.text}${values}`;
}

// --- the screen -------------------------------------------------------------------------------------------

function olHTML() {
  return `<div class="toolbar ol-bar">
      <div class="log-search-box"><input type="search" id="ol-text" placeholder="${__("{0} (Ctrl+F)", __("Search the log"))}" value="${esc(OL.text)}" autocomplete="off" spellcheck="false"></div>
      <div class="stack-chips" id="ol-levels" role="group" aria-label="${__("Level")}"></div>
      <select id="ol-from" title="${__("Which of Rıhtım's programs wrote it, or which part of the app it is about")}"></select>
      <span class="spacer"></span>
      <label class="check" title="${__("The files have stand-ins in the place of names. Here you see the real ones where Rıhtım knows them; passwords never.")}"><input type="checkbox" id="ol-names" ${OL.names ? "checked" : ""}> ${__("Real names")}</label>
      <span class="sep"></span>
      <button class="icon-btn" data-ol="copy" title="${__("Copy the entries shown; names stay stand-ins")}" aria-label="${__("Copy the entries shown; names stay stand-ins")}">${IC.copy}</button>
      <button class="icon-btn" data-diag="folder" title="${__("Log folder")}" aria-label="${__("Log folder")}">${IC.folder}</button>
      <button class="btn small-btn" data-diag="report">${__("Problem report…")}</button>
    </div>
    <div class="log-host"><div class="log ol" id="ol-log" tabindex="0" aria-label="${__("App Logs")}"></div>
      <button class="log-jump hidden" id="ol-jump" data-ol="end">${__("↓ Newest")}</button></div>`;
}

function olStart() {
  OL.limit = OL_STEP;
  OL.follow = true;
  const el = document.getElementById("ol-log");
  let top = 0;
  el.addEventListener("scroll", () => {
    // Only a scroll up leaves the end; the box getting lower does not.
    if (el.scrollTop + el.clientHeight >= el.scrollHeight - 30) OL.follow = true;
    else if (el.scrollTop < top) OL.follow = false;
    top = el.scrollTop;
    document.getElementById("ol-jump").classList.toggle("hidden", OL.follow);
  }, { passive: true });
  // The bar above takes another line, the window gets narrower: the end stays in sight.
  new ResizeObserver(() => { if (OL.follow) el.scrollTop = el.scrollHeight; }).observe(el);
  // What it showed the last time, until it is read again.
  if (OL.data) olPaint(); else el.innerHTML = loadingNote(__("Reading the log…"));
  olLoad();
}

const olAsk = () => ({ program: OL.program, part: OL.part, level: OL.level, text: OL.text, names: OL.names, limit: OL.limit, seen: OL.seen });
// The answer to another question is no answer to be told "the same" of.
function olAgain(keepPlace) { OL.seen = ""; if (!keepPlace) OL.follow = true; return olLoad(!keepPlace); }

async function olLoad(anew = false) {
  clearTimeout(OL.timer);
  const mine = ++OL.asked;
  let got = null;
  try { got = await api().OwnLog(olAsk()); OL.error = ""; } catch (e) { OL.error = String(e); }
  if (mine !== OL.asked || !olShown()) return;
  if (got && !got.same) {
    const old = OL.data;
    OL.seen = got.seen;
    OL.data = got;
    if (anew || !olAppend(old)) olPaint();
    olPaintBar();
  } else if (OL.error && !OL.data) document.getElementById("ol-log").innerHTML = `<div class="empty">${esc(OL.error)}</div>`;
  OL.timer = setTimeout(olTick, OL_EVERY);
}

function olTick() {
  if (!olShown()) return;
  if (state.hidden) { OL.timer = setTimeout(olTick, OL_EVERY); return; }
  olLoad();
}

// New entries go to the end of what shows: a text that is being marked, and the place, stay.
function olAppend(old) {
  const el = document.getElementById("ol-log"), rows = OL.data.rows;
  if (!old || !old.rows.length || !rows.length || !el.querySelector(".ol-row")) return false;
  if (Object.keys(old.names).length !== Object.keys(OL.data.names).length && OL.names) return false;
  const last = olKey(old.rows[old.rows.length - 1]), at = rows.findLastIndex((r) => olKey(r) === last);
  if (at < 0) return false;
  const fresh = rows.slice(at + 1), room = OL.limit + OL_STEP;
  // Those above stay on the page for a while, so that nothing moves.
  const all = old.rows.concat(fresh);
  if (all.length > room && OL.follow) return false;
  OL.data.rows = all;
  el.insertAdjacentHTML("beforeend", olRowsHTML(fresh, old.rows[old.rows.length - 1]));
  if (OL.follow) el.scrollTop = el.scrollHeight;
  return true;
}

function olLevelCount() { return OL.level === "error" ? OL.data.errors : OL.level === "warn" ? OL.data.warns : OL.data.all; }

function olEmptyHTML() {
  if (OL.data.empty) return `<div class="empty">${__("Nothing in the log yet.")}</div>`;
  const filtered = OL.text || OL.part || OL.program;
  if (OL.level && !filtered) return `<div class="empty ol-good">${OL.level === "error" ? __("✓ No error in the log") : __("✓ No warning and no error in the log")}</div>`;
  return `<div class="empty">${__("No entry matches.")} <button class="link" data-ol="reset">${__("Show everything")}</button></div>`;
}

function olPaint() {
  const el = document.getElementById("ol-log"), rows = OL.data.rows;
  const fromEnd = el.scrollHeight - el.scrollTop, left = olLevelCount() - rows.length;
  const older = left <= 0 || !rows.length ? "" : OL.limit >= OL_MOST
    ? `<div class="marker">${__("{0} older entries are not shown. Search, or open the log folder.", left.toLocaleString(LANG))}</div>`
    : `<div class="marker"><button class="btn small-btn" data-ol="older">${__("Show older entries ({0} more)", left.toLocaleString(LANG))}</button></div>`;
  el.innerHTML = rows.length ? older + olRowsHTML(rows, null) : olEmptyHTML();
  el.scrollTop = OL.follow ? el.scrollHeight : Math.max(0, el.scrollHeight - fromEnd);
}

function olPaintBar() {
  const d = OL.data;
  document.getElementById("ol-levels").innerHTML = OL_LEVELS.map(([k, t, n]) => `<button class="chip ol-${k || "all"} ${OL.level === k ? "on" : ""}" data-ol-level="${k}" aria-pressed="${OL.level === k}">${t}<span class="chip-count">${d[n].toLocaleString(LANG)}</span></button>`).join("");
  const sel = document.getElementById("ol-from");
  if (sel === document.activeElement && sel.options.length) return; // its list may be open
  const parts = [...d.parts].sort((a, b) => a.name.localeCompare(b.name));
  if (OL.part && !parts.some((p) => p.name === OL.part)) parts.push({ name: OL.part, count: 0 });
  const option = (v, t, on) => `<option value="${esc(v)}" ${on ? "selected" : ""}>${esc(t)}</option>`;
  sel.innerHTML = option("", __("The whole app"), !OL.program && !OL.part)
    + `<optgroup label="${__("Program")}">${OL_PROGRAMS.map(([k, t]) => option("program:" + k, t, OL.program === k)).join("")}</optgroup>`
    + `<optgroup label="${__("Part of the app")}">${parts.map((p) => option("part:" + p.name, `${p.name} (${p.count.toLocaleString(LANG)})`, OL.part === p.name)).join("")}</optgroup>`;
}

function olCopy(text) {
  navigator.clipboard.writeText(text).then(() => toast(__("Copied"), __("Names in it are stand-ins, as in the log's files.")), () => {});
}

document.addEventListener("click", (ev) => {
  const b = ev.target.closest && ev.target.closest("[data-ol], [data-ol-level], [data-ol-open]");
  if (!b || !olShown()) return;
  const el = document.getElementById("ol-log");
  if (b.dataset.olLevel !== undefined) { OL.level = b.dataset.olLevel; OL.limit = OL_STEP; return olAgain(); }
  if (b.dataset.olOpen !== undefined) {
    const k = b.dataset.olOpen, row = b.closest(".ol-row"), i = [...el.querySelectorAll(".ol-row")].indexOf(row);
    if (OL.open.has(k)) OL.open.delete(k); else OL.open.add(k);
    row.outerHTML = olRowHTML(OL.data.rows[i], OL.names ? OL.data.names : null);
    el.querySelectorAll(".ol-row")[i].querySelector(`[data-ol-open="${CSS.escape(k)}"]`)?.focus({ preventScroll: true });
    return;
  }
  switch (b.dataset.ol) {
    case "copy": return olCopy(OL.data ? OL.data.rows.map(olCopyText).join("\n") : "");
    case "copy-row": return olCopy(olCopyText(OL.data.rows[[...el.querySelectorAll(".ol-row")].indexOf(b.closest(".ol-row"))]));
    case "end": el.scrollTop = el.scrollHeight; return;
    case "older": OL.limit = Math.min(OL_MOST, OL.data.rows.length + OL_STEP); OL.follow = false; OL.seen = ""; return olLoad(true);
    case "reset":
      Object.assign(OL, { program: "", part: "", level: "", text: "", limit: OL_STEP });
      document.getElementById("ol-text").value = "";
      return olAgain();
  }
});

let olTyping = 0;
document.addEventListener("input", (ev) => {
  if (ev.target.id !== "ol-text") return;
  OL.text = ev.target.value;
  OL.limit = OL_STEP;
  clearTimeout(olTyping);
  olTyping = setTimeout(olAgain, 200);
});
document.addEventListener("change", (ev) => {
  const t = ev.target;
  if (t.id === "ol-from") {
    const [kind, name] = t.value.split(/:(.*)/s);
    Object.assign(OL, { program: "", part: "" }, kind && { [kind]: name });
  }
  else if (t.id === "ol-names") { OL.names = t.checked; return olAgain(true); }
  else return;
  OL.limit = OL_STEP;
  t.blur();
  olAgain();
});
document.addEventListener("keydown", (ev) => {
  if (!olShown() || !kmIs(ev, "files.filter")) return;
  const find = document.getElementById("ol-text");
  ev.preventDefault();
  find.focus();
  find.select();
});
