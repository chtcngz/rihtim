// The search of a log view (app.js, "logs") past the lines it has loaded, and the way from a line it
// found to its place in the log.
//
// The view holds the log's last lines (l.lines). With a text in the filter, the Go side looks through
// the older ones and gives only those that match (l.old, over l.lines in the view): the last
// SEARCH_TAIL lines by itself once the typing pauses, the whole log when asked, since Docker reads it
// from its start. l.search says how far: {id, deep, state: running | done | failed, older (lines
// looked through before l.lines), start (the log starts with them), omitted, error, prev}.
//
// A line farther back than l.lines is shown in a part of the log of its own: l.lines are its lines
// then, and the live ones wait, and go on, in l.away ({lines, older, end, busy}).

// The lines looked through while typing: Docker gives them in under a second, 2 million take some 10.
const SEARCH_TAIL = 100000;
// The lines read above and below a line that is shown in its place, and at a scroll past them.
const PART_LINES = 1000, PART_MORE = 5000;
// Lines read above a match when a level is chosen: a stack trace has the level of the line it belongs to.
const LEVEL_LINES = 20;

let searches = 0;

// A log of one container; a project's logs together are searched in the loaded lines only.
const canSearch = (l) => (l.target ? !l.multi : !!l.service && !l.stale);
const sourceOf = (l) => (l.target ? ["", l.target.id] : [l.service, ""]);
const oldestAt = (lines) => (lines.find((line) => line.at) || {}).at;
const newestAt = (lines) => (lines.findLast((line) => line.at) || {}).at;
// The same line, read again.
const sameLine = (lines, line) => (!line ? null : lines.includes(line) ? line : lines.find((x) => x.at && x.at === line.at && x.text === line.text) || null);
const liveLines = (l) => (l.away ? l.away.lines : l.lines);

// --- the search

const wantsSearch = (l) => !!(canSearch(l) && l.loaded && l.filter && !filterError(l) && !l.search && !l.away
  && !["start", "cleared", "loading"].includes(l.older) && oldestAt(l.lines));

function stopSearch(l) {
  if (l.search && l.search.state === "running") api().StopLogs(l.search.id);
  l.search = null;
}

// What is looked for changed by hand: what was found, and a search that waits, are over.
function newSearch(l) {
  stopSearch(l);
  leavePart(l);
  Object.assign(l, { old: [], back: null, found: null, going: null });
}

async function searchLog(l, deep) {
  const prev = l.search && l.search.state !== "running" ? l.search : null;
  stopSearch(l);
  const s = l.search = { id: `find-${++searches}-${Date.now()}`, deep, state: "running", older: 0, prev };
  paintFound(l);
  if (!deep) await new Promise((done) => setTimeout(done, 350));
  if (l.search !== s) return;
  const before = oldestAt(l.lines), around = contextOf(l);
  let got;
  try {
    got = await api().SearchLog(s.id, ...sourceOf(l), {
      text: l.filter, regex: !!l.regex, before, tail: deep ? 0 : SEARCH_TAIL,
      above: l.level ? Math.max(around, LEVEL_LINES) : around, below: around,
    });
  } catch (e) {
    if (l.search !== s) return;
    Object.assign(s, { state: "failed", error: String(e) });
    return paintFound(l);
  }
  if (l.search !== s || !logViews().includes(l)) return;
  // Lines may have gone from the loaded ones to the old ones since (dropOldest).
  const since = (l.old || []).filter((line) => line.at && line.at >= before);
  Object.assign(s, { state: "done", older: s.older + got.read, start: got.start, omitted: got.omitted });
  const was = l.view;
  l.old = foundLines(got, before);
  if (since.length) l.old.push({ cut: true }, ...since);
  makeView(l);
  l.found = sameLine(l.view, l.found);
  keepPlace(l, was);
  paintFound(l);
  paintLogCount(l);
}

// The lines the Go side found, as lines of the view: {cut} where some of the log are left out.
function foundLines(got, before) {
  const out = [];
  let group = [];
  const flush = () => {
    for (const line of parseLines(group, "")) if (line.at < before) out.push(Object.assign(line, { src: "" }));
    group = [];
  };
  (got.lines || []).forEach((raw, i) => {
    if (got.omitted && i === got.omittedAt) {
      flush();
      out.push({ note: "between", skipped: got.omitted, text: "", level: "", src: "" });
    }
    if (raw) return group.push(raw);
    flush();
    out.push({ cut: true });
  });
  flush();
  return out;
}

// Stops the search of the whole log: what was found before it stays.
function endDeepSearch(l) {
  const prev = l.search && l.search.prev;
  stopSearch(l);
  l.search = prev;
  paintFound(l);
}

// Paints the view made again, the first row in view that is still there where it was.
function keepPlace(l, was) {
  const el = $("#" + l.box);
  if (!el) return;
  if (el.querySelector(".empty") || !l.view.length) return paintLog(l);
  if (l.follow) return paintRows(l);
  const above = $(`#${l.box}-above`), at = new Map(l.view.map((line, i) => [line, i]));
  const byText = new Map(l.view.map((line, i) => [line.at + line.text, i]));
  let y = above.offsetTop, shift = 0;
  for (const line of was) {
    const h = rowHeight(l, line);
    if (y + h > el.scrollTop && !line.note) {
      const i = at.get(line) ?? byText.get(line.at + line.text);
      if (i !== undefined) {
        shift = above.offsetTop - y;
        for (let k = 0; k < i; k++) shift += rowHeight(l, l.view[k]);
        break;
      }
    }
    y += h;
  }
  paintRows(l, shift);
}

// Lines go on coming: 100,003 says no more than 100,000.
const rounded = (n) => (n < 10000 ? n : Math.round(n / 1000) * 1000);

// The bar over the log: how far the search has looked, and the ways from a place in the log.
function foundBar(l) {
  const n = (x) => x.toLocaleString();
  const button = (what, text) => `<button class="btn small-btn" data-log="${what}" data-box="${l.box}">${text}</button>`;
  const back = l.back ? button("back", __("← Back to the results")) : "";
  if (l.away) return `${back}<span>${__("An older part of the log.")}</span>${button("jump", __("Go to its end"))}`;
  if (back) return `${back}<span>${__("The log around the line you chose.")}</span>`;
  if (!l.filter || filterError(l) || !l.lines.length || l.older === "cleared") return "";
  if (!canSearch(l)) return `<span>${__("Only the loaded lines are searched ({0}).", n(l.lines.length))}</span>`;
  const s = l.search;
  if (l.older === "start") return `<span>${__("The whole log is searched.")}</span>`;
  if (!s || (s.state === "running" && !s.deep)) return `<span>${__("Searching the last {0} lines…", n(SEARCH_TAIL))}</span>`;
  if (s.state === "running") return `<span>${deepText(s)}</span>${button("endsearch", __("Stop"))}`;
  if (s.state === "failed") return `<span>${__("The older lines could not be searched: {0}", esc(s.error))}</span>${button(s.deep ? "deep" : "search", __("Try again"))}`;
  if (s.start) return `<span>${__("The whole log is searched.")}</span>`;
  return `<span>${__("Only the last {0} lines are searched.", n(rounded(s.older + l.lines.length)))}</span>${button("deep", __("Search the whole log"))}`;
}

const deepText = (s) => (s.read ? __("Searching the whole log… {0} lines so far", s.read.toLocaleString()) : __("Searching the whole log…"));

function paintFound(l) {
  const el = $(`#${l.box}-found`);
  if (!el) return;
  const html = foundBar(l);
  el.classList.toggle("hidden", !html);
  if (l.foundHTML !== html || !el.innerHTML) el.innerHTML = l.foundHTML = html;
}

// Its text alone: the button beside it may be under a press.
function onSearchProgress({ id, read }) {
  const l = logViews().find((x) => x.search && x.search.id === id && x.search.state === "running");
  if (!l || !l.search.deep) return;
  l.search.read = read;
  const text = $(`#${l.box}-found span`);
  if (text) text.textContent = deepText(l.search);
}

// --- from a line found to its place in the log, and back

// Shows the log around line, without the filter and the level. They wait in l.back.
async function goToLine(l, line) {
  let to = line, part = null;
  if (!l.lines.includes(line)) {
    part = await readPart(l, line.at, PART_LINES, PART_LINES);
    if (!part || !(l.old || []).includes(line)) return;
    to = sameLine(part.lines, line);
    if (!to) return toast(__("This line is no longer in the log"), "", "error");
  }
  leaveResults(l, line);
  if (part) showPart(l, part);
  setSearch(l, "", "", sameLine(l.lines, to));
}

// The log from its first line.
async function goToStart(l) {
  const el = $("#" + l.box);
  if (!el) return;
  let part = null;
  if (canSearch(l) && (l.away || l.older !== "start") && l.lines.length) {
    part = await readPart(l, "", 0, 2 * PART_LINES);
    if (!part || !part.lines.length) return;
  }
  if (l.filter || l.level) leaveResults(l, null);
  if (part) showPart(l, part);
  setSearch(l, "", "", null);
  el.scrollTop = 0;
  paintRows(l);
  l.jumpTop = 0;
}

function leaveResults(l, line) {
  const s = l.search;
  l.back = { filter: l.filter, level: l.level, line, from: oldestAt(l.lines), old: l.old || [], search: s && s.state === "running" ? s.prev : s };
  stopSearch(l);
  l.old = [];
}

// The search again, at the line it was left from.
function backToSearch(l) {
  const b = l.back;
  if (!b) return;
  l.back = null;
  leavePart(l);
  const from = oldestAt(l.lines);
  Object.assign(l, { old: b.old.filter((line) => !line.at || !from || line.at < from), search: b.search });
  setSearch(l, b.filter, b.level, b.line);
  // Loaded lines were dropped meanwhile: the ones that match are not among those found.
  if (b.search && from > b.from) searchLog(l, b.search.deep);
}

function setSearch(l, filter, level, line) {
  Object.assign(l, { filter, level, follow: false });
  const box = $(`#${l.box}-filter`), lv = $(`#${l.box}-level`);
  if (box) box.value = filter;
  if (lv) lv.value = level;
  makeView(l);
  l.found = sameLine(l.view, line);
  paintFilter(l);
  syncLogToggleBtn(`${l.box}-follow`, false);
  paintLog(l, l.found);
}

// Scrolls line to the middle of the view. Twice: a wrapped row's height is known once it was shown.
// The view stays there as new lines come, also where that is the log's end (l.jumpTop, see the
// scroll handler).
function showLine(l, line) {
  const el = $("#" + l.box), above = $(`#${l.box}-above`), at = l.view.indexOf(line);
  if (!el || !above || at < 0) return;
  for (let i = 0; i < 2; i++) {
    let y = above.offsetTop - (el.clientHeight - rowHeight(l, line)) / 2;
    for (let k = 0; k < at; k++) y += rowHeight(l, l.view[k]);
    paintRows(l, y - el.scrollTop);
  }
  l.jumpTop = el.scrollTop;
}

// --- a part of the log away from its end

// Reads a part, its lines parsed; null when it fails, or something else was asked for meanwhile.
async function readPart(l, at, before, after) {
  const going = l.going = {}, source = sourceOf(l).join();
  let part;
  try {
    part = await api().LogAround(...sourceOf(l), at, before, after);
  } catch (e) {
    if (l.going === going) toast(__("Could not read the log"), String(e), "error");
    return null;
  }
  if (l.going !== going || sourceOf(l).join() !== source || !logViews().includes(l)) return null;
  const lines = parseLines(part.lines || [], "");
  for (const line of lines) line.src = "";
  return { ...part, lines };
}

function showPart(l, part) {
  if (!l.away) l.away = { lines: l.lines, older: l.older === "loading" ? "more" : l.older };
  Object.assign(l.away, { end: part.end, busy: false, failed: false });
  l.lines = part.lines;
  l.older = part.start ? "start" : "more";
  joinLive(l);
}

// The part reaches the live lines: it is the log's end again.
function joinLive(l) {
  const from = oldestAt(l.away.lines), last = newestAt(l.lines);
  if (from ? !(last >= from) : !l.away.end) return;
  l.lines = (from ? l.lines.filter((line) => line.at < from) : l.lines).concat(l.away.lines);
  l.away = null;
}

function leavePart(l) {
  l.going = null;
  if (!l.away) return;
  Object.assign(l, { lines: l.away.lines, older: l.away.older, away: null });
}

// More of the log above the lines (up), or below a part of it.
async function morePart(l, up) {
  const a = l.away, at = up ? oldestAt(l.lines) : newestAt(l.lines);
  if (!at || l.older === "loading" || (a && a.busy)) return;
  if (a) Object.assign(a, { busy: true, failed: false });
  if (up) l.older = "loading";
  paintOlder(l);
  const still = () => l.away === a && (up ? oldestAt(l.lines) : newestAt(l.lines)) === at && logViews().includes(l);
  let part;
  try {
    part = await api().LogAround(...sourceOf(l), at, up ? PART_MORE : 0, up ? 0 : PART_MORE);
  } catch (e) {
    if (!still()) return;
    if (a) Object.assign(a, { busy: false, failed: !up });
    if (up) l.older = "failed";
    paintOlder(l);
    return toast(up ? __("Could not load older lines") : __("Could not read the log"), String(e), "error");
  }
  if (!still()) return;
  if (a) a.busy = false;
  if (up) {
    // A part keeps to its size at its other end.
    if (a && l.lines.length > MAX_OLDER_LINES) l.lines.length = MAX_OLDER_LINES;
    prependLog(part.lines || [], l);
    l.older = part.start ? "start" : !a && l.lines.length >= MAX_OLDER_LINES ? "limit" : "more";
  } else {
    const was = l.view, last = l.lines[l.lines.length - 1];
    const more = parseLines(part.lines || [], last ? last.next : "").filter((line) => line.at > at);
    for (const line of more) line.src = "";
    l.lines.push(...more);
    a.end = part.end;
    joinLive(l);
    makeView(l);
    keepPlace(l, was);
    if (l.away && l.lines.length > MAX_OLDER_LINES + PART_MORE) {
      dropOldest(l, l.lines.length - MAX_OLDER_LINES);
      l.older = "more";
    }
    paintFound(l);
    paintLogCount(l);
  }
  paintOlder(l);
  // An engine that gives nothing new would be asked again and again.
  if (up ? (part.lines || []).length : !a || l.away !== a || newestAt(l.lines) !== at) fillLog(l);
}
