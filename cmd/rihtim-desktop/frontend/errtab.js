// The Errors tab of a service and the box over its log that says why it does not work. What an error is
// and what is sent of it is in errors.js, the AI panel in ai.js.

// Lines read back for the tab, once, and how often a log that runs is looked through again.
const ET_LINES = 4000, ET_EVERY = 1000;

const ET = {
  service: "", level: "error",
  open: null,       // Set of the opened errors' keys; null: none was painted yet, the first one opens
  long: new Set(),  // the ones whose whole trace is shown
  lists: { service: "", error: [], warn: [] },
  timer: 0, more: null,
  why: new Map(),   // service → {key, at, why}: what Rıhtım found out by itself
};

// The service's lines as the Logs tab has them, the ones that wait while it is paused too.
function etLines() {
  const l = state.logs, held = l.held || [];
  // Kept from the last visit (kept.js): they may be of a container that is gone.
  if (l.stale) return [];
  return held.length ? liveLines(l).concat(held) : liveLines(l);
}

const etShown = () => state.view === "service" && (state.tab === "errors" || state.tab === "logs") && state.logs.service === state.selected;

// etWhy is the finding on a service that does not work, or null.
function etWhy(name) {
  const w = ET.why.get(name);
  return w && w.why && !w.why.working ? w.why : null;
}

function etRead(name) {
  const why = etWhy(name), at = why && !why.origin ? why.at || "" : "", lines = etLines();
  ET.lists = { service: name, error: erList(lines, "error", at), warn: erList(lines, "warn", at) };
}

// etLog: the log has other lines now.
function etLog() {
  if (ET.timer || state.hidden || !etShown()) return;
  ET.timer = setTimeout(() => { ET.timer = 0; etPaint(); }, ET_EVERY);
}

function etPaint() {
  if (state.hidden || !etShown()) return;
  etRead(state.selected);
  const tabs = $("#main .tabs"), s = svc(state.selected);
  if (tabs && s) {
    const html = tabButtons(serviceTabs(s));
    if (tabs.etHTML !== html) morphHTML(tabs, tabs.etHTML = html);
  }
  if (state.tab === "errors") etPaintList();
}

// etBadge is the number of errors on the tab, once its service's log was read.
function etBadge(s) {
  const n = ET.lists.service === s.name ? ET.lists.error.length : 0;
  return n ? ` <span class="er-n">${n}</span>` : "";
}

// --- the tab

function renderErrors(body, s) {
  if (ET.service !== s.name) Object.assign(ET, { service: s.name, level: "error", open: null, long: new Set(), more: null });
  body.innerHTML = `<div id="log-note"></div><div class="er-bar" id="er-bar"></div><div class="er-list" id="er-list"></div>`;
  paintLogNote(s);
  if (state.hidden) return;
  const l = state.logs;
  if (l.service !== s.name) startLogs(s.name);
  else logsPending(l);
  etPaint();
  etMore();
}

// Reads older lines, once: the last thousand are often a few minutes.
async function etMore() {
  const l = state.logs, stream = l.stream;
  if (ET.more === stream) return;
  if (!l.settled || l.stale) return void setTimeout(() => { if (state.tab === "errors" && l.stream === stream && !l.error && etShown()) etMore(); }, 300);
  ET.more = stream;
  if (l.older === "more" && !l.away && l.lines.length < ET_LINES) await loadOlder(ET_LINES);
  etPaint();
}

const etWhen = (at) => (at ? new Date(at).toLocaleTimeString(LANG === "tr" ? "tr-TR" : "en-GB") : "");
const etFind = (key) => ET.lists[ET.level].find((e) => e.key === key);

function etPaintList() {
  const bar = $("#er-bar"), box = $("#er-list");
  if (!bar || !box) return;
  // Text being selected would lose its selection.
  const sel = getSelection();
  if (sel && !sel.isCollapsed && box.contains(sel.anchorNode)) return;
  const list = ET.lists[ET.level], l = state.logs;
  if (!ET.open && list.length) ET.open = new Set([list[0].key]);
  morphHTML(bar, etBarHTML(list));
  const wait = !l.settled || l.stale || l.older === "loading";
  // The log is looked through once for all the open ones.
  const lines = etLines(), blocks = list.some((e) => ET.open.has(e.key)) ? erBlocks(lines, ET.level) : [];
  morphHTML(box, list.map((e) => etRowHTML(e, lines, blocks)).join("") + etEndHTML(list, wait, l));
}

function etBarHTML(list) {
  const { error, warn } = ET.lists, total = list.reduce((n, e) => n + e.count, 0);
  const kind = (level, name, n) => `<button class="${ET.level === level ? "on" : ""}" data-er-level="${level}" aria-pressed="${ET.level === level}">${name}${n ? ` <span class="er-n ${level === "warn" ? "wn" : ""}">${n}</span>` : ""}</button>`;
  const said = ET.level === "warn" ? __("<b>{0} different warnings</b>, {1} times in all", list.length, total.toLocaleString()) : __("<b>{0} different errors</b>, {1} times in all", list.length, total.toLocaleString());
  return `<div class="seg" role="group" aria-label="${__("What is listed")}">${kind("error", __("Errors"), error.length)}${kind("warn", __("Warnings"), warn.length)}</div>
    ${list.length ? `<span class="er-sum">${said}</span>` : ""}<span class="spacer"></span>
    ${list.length > 1 ? `<button class="btn small-btn" data-er="open">${__("Open all")}</button><button class="btn small-btn" data-er="close">${__("Close all")}</button>` : ""}`;
}

// etEndHTML says how much of the log the list is from, and that there is nothing in it.
function etEndHTML(list, wait, l) {
  if (!list.length && wait) return `<div class="empty">${__("Reading the log…")}</div>`;
  if (l.error && !l.lines.length) return `<div class="empty">${esc(l.error)}</div>`;
  const n = etLines().filter((line) => !line.note).length;
  const of = l.older === "start" ? __("The whole log was looked through.") : __("The last {0} lines of the log were looked through.", n.toLocaleString());
  if (!list.length) return `<div class="empty">${ET.level === "warn" ? __("No warnings.") : __("No errors.")}<div class="small dim">${of}</div></div>`;
  return `<div class="er-end">${of}</div>`;
}

const ET_ARROW = `<svg class="ic er-arrow" viewBox="0 0 16 16"><path d="M6 3.5 10.5 8 6 12.5" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`;

function etRowHTML(e, lines, blocks) {
  const on = !!ET.open && ET.open.has(e.key), key = esc(e.key), title = e.title.slice(0, 400);
  return `<div class="er ${on ? "on" : ""} ${ET.level === "warn" ? "warns" : ""}">
    <div class="er-t"><button class="er-go" data-er-key="${key}" aria-expanded="${on}" title="${esc(e.more ? `${title}\n${e.more.slice(0, 400)}` : title)}">${ET_ARROW}
      <span class="er-m">${e.cause ? `<span class="er-tag">${__("Cause of the crash")}</span>` : ""}<code>${esc(title)}${e.more ? `<small>${esc(e.more.slice(0, 400))}</small>` : ""}</code></span>
      <span class="er-c">${__("{0} times", e.count.toLocaleString())}</span><span class="er-w">${esc(ago(e.last))}</span></button>
      ${aiButton(`data-er-ask="${key}"`)}</div>
    ${on ? etOpenHTML(e, lines, key, blocks) : ""}</div>`;
}

function etOpenHTML(e, lines, key, blocks) {
  const a = erAround(lines, e.block, ET.level, blocks), long = ET.long.has(e.key), rows = [];
  // The errors above and below it are one with it: the whole of them is counted as its lines.
  const own = a.block[1] - a.block[0] + 1, all = long || own <= ER_SHOWN + 2;
  for (let i = a.from; i <= a.to; i++) {
    const line = lines[i], inside = i >= a.block[0] && i <= a.block[1];
    if (inside && !all && i >= a.block[0] + ER_SHOWN) {
      rows.push(`<div class="more"><button class="link" data-er-long="${key}">${__("{0} more lines", a.block[1] - i + 1)}</button></div>`);
      i = a.block[1];
      continue;
    }
    const text = line.note ? erMark(line) && __("— the container started again —") : line.text;
    if (!text || !text.trim()) continue;
    const cls = !inside ? "" : line.level !== ET.level ? "o" : erHead(line) || i === a.block[0] ? "e" : "f";
    rows.push(`<div class="${cls}">${esc(text.length > ER_CHARS ? text.slice(0, ER_CHARS) + "…" : text)}</div>`);
  }
  const when = e.first && e.count > 1 ? __("First {0}, last {1}", etWhen(e.first), etWhen(e.last)) : etWhen(e.last);
  return `<div class="er-d">${rows.join("")}</div>
    <div class="er-b"><span>${esc(when)}</span><span class="spacer"></span><button class="btn small-btn ghost" data-er-copy="${key}">${__("Copy")}</button><button class="btn small-btn ghost" data-er-log="${key}">${__("Show in the log")}</button></div>`;
}

// The question about an error of the list.
function etQuestion(e, name, level) {
  const sent = erSend(etLines(), e.block, level);
  const title = (e.more ? `${e.title} (${e.more})` : e.title).slice(0, 500);
  return { service: name, kind: level === "warn" ? "warning" : "error", title, count: e.count, first: e.first, last: e.last, before: sent.before, lines: sent.error, after: sent.after, sent: sent.count };
}

// Opens the Logs tab at a line of it.
async function etToLog(line) {
  const l = state.logs;
  if (state.tab !== "logs") { state.tab = "logs"; render(); }
  if (l.filter || l.level) return goToLine(l, line);
  leavePart(l);
  if (l.held && l.held.includes(line)) setPaused(l, false);
  setSearch(l, "", "", line);
}

// --- why it does not work

// A service that fails: stopped with an error, started again and again, or running and not healthy.
function etFails(s) {
  if (!s || s.where === "host" || (typeof serviceStarting === "function" && serviceStarting(s))) return false;
  const c = s.container, d = dockerContainerOf(s);
  return ["down", "restarting"].includes(s.where) || !!(c && c.state === "running" && c.health === "unhealthy") || !!(d && d.crashLoop);
}

// etLookWhy asks for the finding when the container failed anew. Until the answer comes the last one stands.
async function etLookWhy(s) {
  if (!etFails(s)) return void ET.why.delete(s.name);
  // One that runs again may have come through: looked at once more after a while.
  const c = dockerContainerOf(s) || {}, key = [(s.container || {}).id, c.restartCount || 0, c.crashLoop && s.where === "docker" ? Math.floor(Date.now() / 30000) : ""].join();
  const was = ET.why.get(s.name);
  if (was && (was.key === key || was.busy || Date.now() - was.at < 5000)) return;
  const now = { key, at: Date.now(), busy: true, why: was ? was.why : null };
  ET.why.set(s.name, now);
  try { now.why = await api().ServiceWhy(s.name); } catch { /* the log says what there is */ }
  now.busy = false;
  if (ET.why.get(s.name) !== now || state.view !== "service" || state.selected !== s.name) return;
  paintLogNote(svc(s.name));
  etPaint();
}

// etWhyHTML is the box: what was found, or that nothing was, with the last lines there are.
function etWhyHTML(s, loop, stop) {
  const w = etWhy(s.name);
  if (!w) return "";
  const other = w.origin && w.origin !== s.name ? svc(w.origin) : null;
  const title = w.cause ? `${w.certain ? "" : `${__("Probably:")} `}${esc(w.cause)}` : __("Rıhtım did not recognise why it does not work.");
  const lines = w.cause ? "" : (w.lines || []).slice(-4).map((l) => `<code class="ln">${esc(l.slice(0, 300))}</code>`).join("");
  const advice = (w.advice || []).map((a) => esc(a)).join(" ");
  const show = other ? `<button class="btn small-btn" data-er-service="${esc(other.name)}">${__("Open {0}", esc(other.label))}</button>` : w.at ? `<button class="btn small-btn" data-er="cause">${__("Show the error")}</button>` : "";
  return `<div class="ai-why" id="log-why">${ET_WARN}<div class="ai-why-t"><b>${title}</b>${lines}${advice ? `<p>${advice}</p>` : ""}${loop ? `<p>${loop}</p>` : ""}</div>
    <div class="ai-row">${stop}${show}${aiButton('data-er="ask-why"')}</div></div>`;
}

const ET_WARN = `<svg class="ic" viewBox="0 0 16 16"><path d="M8 2.2 14.5 13.5h-13zM8 6.5v3.2M8 11.7v.1" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>`;

const etCause = () => ["error", "warn"].map((level) => [level, ET.lists[level].find((e) => e.cause)]).find(([, e]) => e);

function etShowCause(name) {
  const why = etWhy(name), found = etCause();
  if (found) {
    if (ET.service !== name) Object.assign(ET, { service: name, long: new Set(), more: null });
    ET.level = found[0];
    ET.open = new Set([found[1].key]);
    state.tab = "errors";
    render();
    return $("#er-list .er.on")?.scrollIntoView({ block: "nearest" });
  }
  const line = why && etLines().find((x) => x.at === why.at);
  if (line) etToLog(line);
  else toast(__("This line is no longer in the log"), "", "error");
}

// What is asked of a service that does not work: the error it failed with, else its last lines.
function etWhyQuestion(name) {
  const found = etCause();
  if (found) return etQuestion(found[1], name, found[0]);
  const last = etLines().filter((l) => !l.note && l.text.trim()).slice(-40);
  return { service: name, kind: "why", title: "", lines: erShorten(last, 40), sent: last.length };
}

document.addEventListener("click", async (ev) => {
  const btn = ev.target.closest && ev.target.closest("button");
  if (!btn) return;
  const d = { ...btn.dataset }, name = state.selected;
  if (d.erLevel) {
    Object.assign(ET, { level: d.erLevel, open: null });
    etPaintList();
  } else if (d.erKey !== undefined) {
    ET.open ||= new Set();
    if (!ET.open.delete(d.erKey)) ET.open.add(d.erKey);
    getSelection()?.removeAllRanges();
    etPaintList();
  } else if (d.erLong !== undefined) {
    ET.long.add(d.erLong);
    etPaintList();
  } else if (d.erAsk !== undefined) {
    const e = etFind(d.erAsk);
    if (e) aiAsk(etQuestion(e, name, ET.level));
  } else if (d.erCopy !== undefined) {
    const e = etFind(d.erCopy), lines = etLines();
    if (!e) return;
    const a = erAround(lines, e.block, ET.level);
    await api().CopyText(lines.slice(a.from, a.to + 1).filter((l) => !l.note).map((l) => l.text).join("\n") + "\n");
    toast(__("Copied"));
  } else if (d.erLog !== undefined) {
    const e = etFind(d.erLog);
    if (e) etToLog(etLines()[e.block.from]);
  } else if (d.erService) {
    if (!await canLeave(false)) return;
    resetService();
    Object.assign(state, { selected: d.erService, view: "service", tab: "errors" });
    render();
  } else if (d.er === "open" || d.er === "close") {
    ET.open = new Set(d.er === "open" ? ET.lists[ET.level].map((e) => e.key) : []);
    etPaintList();
  } else if (d.er === "cause") etShowCause(name);
  else if (d.er === "ask-why") { etRead(name); aiAsk(etWhyQuestion(name)); }
});
