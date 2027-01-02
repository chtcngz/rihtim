// The Errors tab: the errors (or the warnings) of a service's log, the same one once, with how often it
// came. It reads the lines the Logs tab has (state.logs), so both always tell the same.

// Lines around an error, shown with it and sent with it.
const ER_AROUND = 5;
// Lines of an opened error shown before "more lines".
const ER_SHOWN = 12;
// The most lines sent of one error, of the errors right above and below it, and of a line's characters.
const ER_SEND = 250, ER_NEAR = 40, ER_CHARS = 2000;

const ER_FRAME = /^\s+(?:at |\.{3} \d+ (?:more|common frames)|File ")|^\s*(?:goroutine \d+|\S+\.go:\d+)/;
const ER_CAUSE = /^\s*(?:Caused by: |Suppressed: |Wrapped by: )/;
const ER_TRACE = /^\s*Traceback \(most recent call last\):/;

// erHead: the line is a record of its own with a level, not the rest of the one above it. PostgreSQL's
// DETAIL and HINT look like one and are its rest.
function erHead(line) {
  if (line.note) return true;
  const level = line.parts.find(([cls]) => cls === "level");
  if (level) return !!(LOG_LEVELS[level[1].toUpperCase()] || JSON_LEVEL_NUMBERS[level[1]]);
  return line.parts.some(([cls]) => cls === "time") || line.text.startsWith("{");
}

// erBlocks finds the errors in lines (level "error", or "warn"): each with its first and last line's
// place (from, to), stack trace included. What another thread wrote into the middle of a trace stays
// between (it is in from…to), and the trace goes on after it.
function erBlocks(lines, level = "error") {
  const out = [];
  let open = null, over = null; // over: ended by another record, its trace may still go on
  let bare = true; // no note and no record so far
  const begin = (i, how) => out.push(open = { from: i, to: i, own: [i], how, python: ER_TRACE.test(lines[i].text) });
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.note) { open = over = null; bare = false; continue; }
    if (!line.text.trim()) { if (open && line.level === level) open.gap = i; continue; }
    const frame = ER_FRAME.test(line.text) || ER_CAUSE.test(line.text), head = erHead(line);
    if (head) bare = false;
    if (!head && frame && !open && over && i - over.to <= ER_AROUND) {
      open = over;
    } else if (!head && frame && !open && !over && level === "error" && !out.length && !line.level && bare) {
      begin(i, "cut"); // the log begins inside a trace
      continue;
    } else if (head || (!open && line.level === level)) {
      if (open) { over = open; open = null; }
      if (line.level === level) { begin(i, head ? "head" : "bare"); over = null; }
      continue;
    } else if (open && !ER_CAUSE.test(line.text) && EXCEPTION.test(line.text) && !/^\s/.test(line.text) && open.frames && !open.python) {
      begin(i, "bare"); // another one, printed right after the first one's trace
      continue;
    } else if (!open || (line.level !== level && !(frame && open.own.length))) {
      if (open) { over = open; open = null; }
      continue;
    }
    if (ER_TRACE.test(line.text)) open.python = true;
    else if (open.python && !/^\s/.test(line.text)) open.python = false;
    if (frame) open.frames = true;
    open.to = i;
    open.own.push(i);
  }
  return out;
}

const erText = (line) => {
  const msg = line.parts.filter(([cls]) => cls === "msg").map(([, text]) => text).join(" ").trim();
  return (msg || line.text).trim().replace(/^[\]:\-–\s]+/, "");
};

// erSay is what an error says: its first line without the time and the level, and the exception that
// came with it.
function erSay(lines, b) {
  const own = b.own.map((i) => lines[i]);
  if (b.how === "cut") {
    const cause = own.find((l) => ER_CAUSE.test(l.text));
    return { title: (cause || own[0]).text.trim(), more: "" };
  }
  if (ER_TRACE.test(own[0].text) || ER_TRACE.test(erText(own[0]))) {
    const last = own.slice(1).find((l) => !/^\s/.test(l.text) && !ER_TRACE.test(l.text));
    if (last) return { title: last.text.trim(), more: "" };
  }
  const title = erText(own[0]) || own[0].text.trim();
  const ex = own.slice(1).find((l) => EXCEPTION.test(l.text) && !ER_CAUSE.test(l.text));
  return { title, more: ex && !title.includes(ex.text.trim()) ? ex.text.trim() : "" };
}

// erKey: two errors are the same one when they differ only in numbers, ids and addresses.
function erKey(say) {
  return `${say.title}\n${say.more}`.slice(0, 2000)
    .replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi, "#")
    .replace(/\b(?=[0-9a-f]*\d)(?=[0-9a-f]*[a-f])[0-9a-f]{6,}\b/gi, "#")
    .replace(/@[0-9a-f]{5,}\b/gi, "@#")
    .replace(/\d+(?:[.,:]\d+)*/g, "#");
}

// erList is the tab's list: the same error once, the newest of it opened with; the newest first, and the
// one that shows why the service does not work (at: its line's stamp) above all.
function erList(lines, level, at = "") {
  const by = new Map();
  for (const b of erBlocks(lines, level)) {
    const say = erSay(lines, b), key = erKey(say);
    const own = b.own.map((i) => lines[i].at).filter(Boolean);
    let e = by.get(key);
    if (!e) by.set(key, e = { key, count: 0, first: own[0] || "", cause: false });
    Object.assign(e, say, { count: e.count + 1, last: own[0] || e.last || "", block: b, order: b.from });
    if (at && own.includes(at)) Object.assign(e, { cause: true, causeBlock: b });
  }
  // The one of the cause opens on that very line's, which may not be the newest.
  return [...by.values()].map((e) => (e.causeBlock ? { ...e, block: e.causeBlock } : e)).sort((a, b) => b.cause - a.cause || b.order - a.order);
}

// erAround gives the places of an error's lines and of the ones around it: the errors right above and
// below it (nothing between them) are one with it, and the five lines are counted from their ends. all:
// the erBlocks of lines, found once by who asks for many errors.
function erAround(lines, b, level, all = erBlocks(lines, level)) {
  const at = all.findIndex((x) => x.from === b.from);
  const blank = (from, to) => { for (let i = from; i < to; i++) if (lines[i].note || lines[i].text.trim()) return false; return true; };
  let first = at, last = at;
  while (first > 0 && blank(all[first - 1].to + 1, all[first].from)) first--;
  while (last >= 0 && last < all.length - 1 && blank(all[last].to + 1, all[last + 1].from)) last++;
  const near = at < 0 ? [b] : all.slice(first, last + 1);
  let from = near[0].from, to = near[near.length - 1].to;
  const block = [from, to];
  for (let n = 0; n < ER_AROUND && from > 0;) if (!lines[--from].note) n++;
  for (let n = 0; n < ER_AROUND && to < lines.length - 1;) if (!lines[++to].note) n++;
  return { from, to, block, near, at: at < 0 ? 0 : at - first };
}

// erShorten leaves lines of a long trace out, most of all of its frames: what each exception says stays,
// with the first frames under it, down to the last "Caused by". Said is how many are not there.
function erShorten(lines, most) {
  if (lines.length <= most) return lines.map(erPlain);
  const texts = lines.map((l) => l.text);
  const keep = new Array(texts.length).fill(false);
  let left = most, run = 0;
  const say = texts.map((t) => !ER_FRAME.test(t));
  const says = say.filter(Boolean).length;
  // How many frames each exception may keep, at least two; its words come first, the last ones' too.
  const frames = Math.max(2, Math.floor((most - Math.min(says, most / 2)) / Math.max(1, texts.filter((t) => ER_CAUSE.test(t)).length + 1)));
  const take = (i) => { if (left > 0 && !keep[i]) { keep[i] = true; left--; } };
  take(0);
  for (let i = texts.length - 1; i >= 0; i--) if (ER_CAUSE.test(texts[i])) { take(i); take(i + 1 < texts.length ? i + 1 : i); }
  for (let i = 0; i < texts.length; i++) {
    run = say[i] ? 0 : run + 1;
    if (say[i] ? true : run <= frames) take(i);
  }
  const out = [];
  for (let i = 0; i < texts.length;) {
    if (keep[i]) { out.push(erPlain(lines[i++])); continue; }
    let n = 0;
    while (i < texts.length && !keep[i]) { n++; i++; }
    out.push(`[… ${n} more lines of this left out …]`);
  }
  return out;
}

// A line as it is sent: one of thousands of characters (a whole answer logged) with its start and end.
function erCut(line) {
  const t = line.text, more = line.more || 0;
  const end = more ? `[… ${more} more characters left out …]` : "";
  if (t.length <= ER_CHARS) return t + end;
  const tail = more ? 0 : 400, cut = t.length - ER_CHARS + tail;
  // Not between the halves of a letter outside the plain ones.
  const whole = (s) => s.replace(/^[\uDC00-\uDFFF]|[\uD800-\uDBFF]$/g, "");
  return more ? `${whole(t.slice(0, ER_CHARS))}[… ${more + t.length - ER_CHARS} more characters left out …]`
    : `${whole(t.slice(0, ER_CHARS - tail))}[… ${cut - tail} more characters left out …]${whole(t.slice(-tail))}`;
}

const erMark = (line) => (line.note === "again" ? `--- the container ${line.code ? `stopped with exit code ${line.code} and ` : ""}started again ---`
  : line.note === "skipped" ? `--- ${line.skipped} lines left out ---` : "");
const erPlain = (line) => (line.note ? erMark(line) : `${line.at ? `${line.at.replace(/(\.\d{3})\d*Z$/, "$1Z")} ` : ""}${erCut(line)}`);

// erSend is what goes to the AI of an error: the lines before it, its own, the ones after. count: the log
// lines among them, for "N lines were sent".
function erSend(lines, b, level) {
  const a = erAround(lines, b, level), shown = (from, to) => lines.slice(from, to + 1).filter((l) => (l.note ? erMark(l) : l.text.trim()));
  const part = (from, to) => shown(from, to).map(erPlain);
  const own = a.near.map((x, i) => erShorten(shown(x.from, i < a.near.length - 1 ? a.near[i + 1].from - 1 : x.to), i === a.at ? ER_SEND : ER_NEAR));
  // Of a storm of errors, the ones nearest to it.
  let first = a.at, last = a.at, room = ER_SEND - 50;
  for (let grew = true; grew;) {
    grew = false;
    if (last < own.length - 1 && room >= own[last + 1].length) { room -= own[++last].length; grew = true; }
    if (first > 0 && room >= own[first - 1].length) { room -= own[--first].length; grew = true; }
  }
  const error = own.slice(first, last + 1).flat();
  if (first > 0) error.unshift(`[… ${first} more errors right before these left out …]`);
  if (last < own.length - 1) error.push(`[… ${own.length - 1 - last} more errors right after these left out …]`);
  const before = part(a.from, a.block[0] - 1), after = part(a.block[1] + 1, a.to);
  const count = [...before, ...error, ...after].filter((t) => !/^\[… |^--- /.test(t)).length;
  return { before, error, after, count };
}
