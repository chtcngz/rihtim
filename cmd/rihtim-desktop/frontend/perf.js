// The Performance screen and a service's Performance tab: what each service uses, whose database
// connections are open, which operation takes long and who waits for whom (internal/perf). It is read
// while it is looked at, and nothing of it is kept.

// view: the last answer; top: by server and service, the queries that took the most time.
const PM = { root: "", tab: "services", sub: "now", server: "", view: null, error: "", values: false, top: {}, reading: false, took: 0, timer: 0, op: null, dialog: null, sort: "", order: [], past: {} };

const PM_EVERY = 2000;
// Beside the page of a service only its connections are shown, so it is asked for less often.
const PM_ASIDE = 10000, PM_TOP = 10000;

const pmScreen = () => state.view === "performance";
const pmOnTab = () => state.view === "service" && state.tab === "perf";
const pmAside = () => state.view === "service" && !pmOnTab();
const pmLooked = () => pmScreen() || pmOnTab();

function pmRoot() {
  const root = (state.workspace && !state.workspace.error && state.workspace.root) || "";
  if (PM.root !== root) Object.assign(PM, { root, server: "", view: null, error: "", values: false, top: {}, order: [], past: {} });
  return root;
}

// The last CPU and memory shares of each service, kept only while the app is open: the lines in its tab.
const PM_PAST = 30;
function pmSample(stats) {
  if (!pmRoot()) return;
  for (const name of Object.keys(PM.past)) if (!stats[name]) delete PM.past[name];
  for (const [name, st] of Object.entries(stats)) {
    const past = PM.past[name] || (PM.past[name] = { cpu: [], memory: [] });
    past.cpu = [...past.cpu, parseFloat(st.cpu) || 0].slice(-PM_PAST);
    past.memory = [...past.memory, pmBytes(st.memory)].slice(-PM_PAST);
  }
}

// --- reading -----------------------------------------------------------------------------------------

// The pause after a read: at least ten times what it took, so a slow server is asked less.
function pmPause() {
  const every = pmLooked() ? PM_EVERY : PM.view && !PM.view.servers.length ? 6 * PM_ASIDE : PM_ASIDE;
  return Math.min(60000, Math.max(every, 10 * PM.took));
}

// pmWatch reads again and again while something of it is on the screen.
function pmWatch(now) {
  clearTimeout(PM.timer);
  if (!pmRoot() || !(pmLooked() || pmAside())) return;
  PM.timer = setTimeout(() => state.hidden || document.hidden ? pmWatch() : pmRead(), now ? 0 : pmPause());
}

async function pmRead() {
  const root = pmRoot(), values = PM.values, start = Date.now();
  if (!root || PM.reading) return;
  PM.reading = true;
  let view = null, error = "";
  try { view = await api().PerfRead(root, values); } catch (e) { error = String(e).replace(/^Error: /, ""); }
  PM.reading = false;
  if (PM.root === root && PM.values === values) {
    PM.took = Date.now() - start;
    PM.error = error;
    if (view) PM.view = view;
    pmPaint();
  }
  pmWatch(PM.root !== root || PM.values !== values);
}

const pmTopKey = (server, service) => server + "\n" + service;

// pmAsk reads the queries that took the most time, where they are looked at and are not new.
async function pmAsk(server, service, again) {
  const key = pmTopKey(server, service), root = PM.root;
  const t = PM.top[key] || (PM.top[key] = { data: null, error: "", at: 0, asking: false });
  if (t.asking || (!again && Date.now() - t.at < Math.max(PM_TOP, 10 * (t.took || 0)))) return;
  t.asking = true;
  const start = Date.now();
  try { [t.data, t.error] = [await api().PerfTop(root, server, service), ""]; } catch (e) { t.error = String(e); }
  t.asking = false;
  t.at = Date.now();
  t.took = t.at - start;
  if (PM.root === root) pmPaint();
}

// Called as the screens change: what was shown with its values is not kept.
function pmLeave() {
  if (pmLooked()) return;
  if (PM.values) Object.assign(PM, { values: false, view: null });
  if (PM.dialog) PM.dialog.close();
}

function renderPerf(main) {
  if (!pmRoot()) { state.view = "welcome"; return render(); }
  main.innerHTML = `<div class="head"><div class="title-row"><h1>${__("Performance")}</h1><span class="full-name">${__("What the open workspace's services use, and what they wait for")}</span></div></div>
    <div class="tabs">${pmTabs()}</div><div class="body"><div class="scroll"><div class="pm" id="pm"></div></div></div>`;
  pmPaint();
  pmWatch(true);
}

function renderPerfTab(body) {
  body.innerHTML = `<div class="scroll"><div class="pm" id="pm"></div></div>`;
  pmPaint();
  pmWatch(true);
}

const pmTabs = () => [["services", __("Services")], ["connections", __("Connections")], ["queries", __("Queries")]].map(([k, l]) =>
  `<button class="tab ${PM.tab === k ? "active" : ""}" data-pm-tab="${k}">${l}</button>`).join("");

function pmPaint() {
  const box = $("#pm");
  if (box && pmScreen()) {
    morphHTML($("#main .tabs"), pmTabs());
    morphHTML(box, pmHTML());
    const s = pmServer();
    if (PM.tab === "queries" && PM.sub === "top" && s && !s.error) pmAsk(s.id, "");
  } else if (box && pmOnTab()) {
    const s = svc(state.selected);
    if (s) {
      morphHTML(box, pmServiceHTML(s));
      for (const x of pmUses(s.name)) pmAsk(x.server.id, s.name);
    }
  }
  if (state.view === "service") refreshService();
  pmDialogPaint();
}

// A task on a server ended: its statistics are on or off now.
function pmTaskDone(t) {
  if (!/^Query statistics (on|off): /.test(t.title || "")) return;
  PM.top = {};
  if (pmLooked()) pmWatch(true);
}

// --- what is said ------------------------------------------------------------------------------------

const pmNum = (n, digits = 0) => Number(n).toLocaleString(LANG === "tr" ? "tr-TR" : "en-GB", { maximumFractionDigits: digits });

// pmTime writes milliseconds; whole: with the seconds of a minute and the minutes of an hour.
function pmTime(ms, whole) {
  if (ms < 0.95) return __("{0} ms", pmNum(ms, 2));
  if (ms < 1000) return __("{0} ms", pmNum(ms, ms < 10 ? 1 : 0));
  const s = Math.floor(ms / 1000), m = Math.floor(s / 60), h = Math.floor(m / 60);
  if (s < 60) return __("{0} s", pmNum(ms / 1000, s < 10 ? 1 : 0));
  if (m < 60) return whole ? __("{0} min {1} s", m, s % 60) : __("{0} min", m);
  return __("{0} h {1} min", h, m % 60);
}

const pmPercent = (text) => { const n = parseFloat(text); return !isFinite(n) ? text : LANG === "tr" ? `%${pmNum(n, 1)}` : `${pmNum(n, 1)}%`; };
const pmMemory = (text) => String(text).replace(/^([\d.]+)([KMG])iB$/, (_, n, u) => `${pmNum(n, n < 10 ? 1 : 0)} ${u}B`);
const pmBytes = (text) => { const m = /^([\d.]+)([KMGT]?)i?B$/.exec(text || ""); return m ? m[1] * 1024 ** " KMGT".indexOf(m[2] || " ") : 0; };
const pmList = (names) => names.length < 2 ? names.join("") : __("{0} and {1}", names.slice(0, -1).join(", "), names[names.length - 1]);
const pmLabel = (name) => { const s = name && svc(name); return s ? s.label : name || __("This computer"); };

// A query on one line; the "?" stand for the values that are not shown.
function pmQuery(q, line = true) {
  const text = esc(line ? q.replace(/\s+/g, " ") : q);
  return PM.values ? text : text.replace(/\?/g, "<s>?</s>");
}

const PM_STATES = { running: __("Running"), waiting: __("Waiting"), open: __("In a transaction"), left: __("Left open") };
const pmBad = (op) => op.state === "waiting" || op.state === "left";

function pmWho(g, server) {
  const s = g.kind === "service" && svc(g.name);
  const dot = `<span class="dot ${g.ide || g.kind === "host" ? "host" : s ? displayWhere(s) : "docker"}"></span>`;
  const more = g.via ? __("through {0}", g.via)
    : g.kind === "pool" ? (g.uses || []).length ? pmList(g.uses.map(pmLabel)) : __("connection pool")
    : g.kind === "host" ? (g.uses || []).map(pmLabel).join(", ")
    : g.kind === "tool" && g.name === server.service ? __("from inside its container")
    : g.kind === "other" ? __("another project") : "";
  return `<span class="pm-n">${dot}${s ? `<button class="link pm-name" data-pm-service="${esc(g.name)}">${esc(s.label)}</button>` : `<span>${esc(pmLabel(g.name))}</span>`}${g.ide ? `<span class="pm-ide">IDE</span>` : ""}${more ? ` <span class="f">${esc(more)}</span>` : ""}</span>`;
}

const pmServers = () => (PM.view ? PM.view.servers : []);
const pmServer = () => pmServers().find((s) => s.id === PM.server) || pmServers().find((s) => !s.error) || pmServers()[0] || null;
const pmOp = (server, pid) => server.ops.find((o) => o.pid === pid);

// The servers a service has connections to, with its own part in each.
function pmUses(name) {
  return pmServers().map((server) => ({ server, group: server.groups.filter((g) => g.kind === "service" && g.name === name).reduce((sum, g) => !sum ? { ...g } : {
    ...sum, total: sum.total + g.total, active: sum.active + g.active, idle: sum.idle + g.idle, tx: sum.tx + g.tx, left: sum.left + g.left,
    longest: ((pmOp(server, g.longest) || {}).ms || 0) > ((pmOp(server, sum.longest) || {}).ms || 0) ? g.longest : sum.longest }, null) })).filter((x) => x.group);
}

const pmCount = (name) => pmUses(name).reduce((n, x) => n + x.group.total, 0);

// The service's longest operation over its servers.
function pmLongest(name) {
  let best = null;
  for (const { server, group } of pmUses(name)) {
    const op = pmOp(server, group.longest);
    if (op && (!best || op.ms > best.op.ms)) best = { server, op };
  }
  return best;
}

function pmOpHTML(x, solo) {
  if (!x) return `<span class="f">${solo ? __("Nothing runs now.") : "–"}</span>`;
  const { server, op } = x, waits = solo && op.state === "left" ? pmWaiters(server, op) : [];
  const note = waits.length ? __("left open, {0} waits", pmList([...new Set(waits.map((w) => pmLabel(w.who)))])) : op.state === "left" ? __("left open") : op.state === "waiting" ? __("waits") : "";
  return `<button class="pm-op" data-pm-op="${op.pid}" data-pm-server="${esc(server.id)}" title="${__("Show the operation")}"><b class="${pmBad(op) ? "w" : ""}">${pmTime(op.ms)}</b>${note ? `<i class="pm-badge">${esc(note)}</i>` : ""}<code>${pmQuery(op.query)}</code>${PM_GO}</button>`;
}

const pmWaiters = (server, op) => server.ops.filter((o) => o.by.includes(op.pid));

// The one thing to look at, over every server: who blocks comes first, then full, then left open.
function pmAlert() {
  for (const kind of ["blocked", "full", "left"]) for (const server of pmServers()) if (server.alert && server.alert.kind === kind) return { server, ...server.alert };
  return null;
}

const PM_GO = `<svg class="pm-go" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 3.5L10.5 8 6 12.5" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
const PM_WARN = `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2.5l6 11H2z" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/><path d="M8 7v3M8 11.8v.2" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`;
const PM_OK = `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8.5l3 3 6-7" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`;

// The line keeps its place and its height, whatever it says.
function pmWatchLine() {
  const line = (cls, icon, text, button = "") => `<div class="pm-watch ${cls}" role="status">${icon}<span>${text}</span>${button}</div>`;
  if (PM.error) return line("warn", PM_WARN, esc(PM.error));
  if (!PM.view) return line("", `<span class="spinner"></span>`, __("Reading…"));
  const broken = pmServers().find((s) => s.error), a = pmAlert();
  if (a) {
    const who = `<b>${esc(pmLabel(a.who))}</b>`, other = `<b>${esc(pmLabel(a.other))}</b>`, time = pmTime(a.ms);
    const text = a.kind === "full" ? __("<b>The connections are running out:</b> {0} / {1}. {2} opened the most, {3} of them idle.", a.server.total, a.server.max, who, a.count)
      : a.kind === "left" ? __("{0} has kept a transaction open for {1}.", who, time)
      : a.state === "running" || a.state === "waiting" ? __("{0} has been at one operation for {1}, {2} waits for it.", who, time, other)
      : __("{0} has kept a transaction open for {1}, {2} waits for it.", who, time, other);
    return line("warn", PM_WARN, text, a.kind === "full" ? PM.tab === "connections" ? "" : `<button class="btn small-btn" data-pm-tab="connections" data-pm-pick="${esc(a.server.id)}">${__("Show")}</button>`
      : `<button class="btn small-btn" data-pm-op="${a.pid}" data-pm-server="${esc(a.server.id)}">${__("Show")}</button>`);
  }
  if (broken) return line("warn", PM_WARN, `<b>${esc(pmLabel(broken.service))}</b>: ${esc(broken.error)}`);
  return line("ok", PM_OK, __("Nothing needs attention."));
}

// --- the screen --------------------------------------------------------------------------------------

const pmHead = (cls, cells) => `<div class="pm-row h ${cls}">${cells.map((c) => `<span class="${c[1] || ""}">${c[0]}</span>`).join("")}</div>`;
const pmCell = (text, cls = "") => `<span class="r ${text === "–" ? "f" : cls}">${text}</span>`;
const pmTwo = (long, short) => `<span class="lo">${long}</span><span class="sh">${short}</span>`;

function pmHTML() {
  return pmWatchLine() + (PM.tab === "connections" ? pmConnectionsHTML() : PM.tab === "queries" ? pmQueriesHTML() : pmServicesHTML());
}

function pmRequests(name) {
  const v = PM.view, r = v && v.traffic === "on" ? v.requests[name] : null;
  return r && { rate: r.perMinute < 1 ? __("under 1") : pmNum(r.perMinute), mean: pmTime(r.meanMs) };
}

// What the bars under CPU and memory are held against: a quiet computer has no full bars.
// A shorter line than 4 pixels looks like a fault of the drawing.
const PM_SEEN = 0.06, PM_CPU = 25, PM_MEMORY = 256 * 1024 ** 2;
const PM_SORTS = {
  cpu: (name) => parseFloat((state.stats[name] || {}).cpu) || 0,
  memory: (name) => pmBytes((state.stats[name] || {}).memory),
  connections: (name) => pmCount(name),
  longest: (name) => (pmLongest(name) || { op: { ms: 0 } }).op.ms,
  requests: (name) => ((PM.view && PM.view.requests[name]) || { perMinute: 0 }).perMinute,
  mean: (name) => ((PM.view && PM.view.requests[name]) || { meanMs: 0 }).meanMs,
};

// pmSorted has the largest first. The rows keep their places while the mouse is over them.
function pmSorted(list) {
  const by = PM_SORTS[PM.sort], at = (s) => { const i = PM.order.indexOf(s.name); return i < 0 ? PM.order.length : i; };
  if (!by) return list;
  if (PM.order.length && $("#pm .pm-row.c1[data-pm-row]:hover")) return [...list].sort((a, b) => at(a) - at(b));
  const value = new Map(list.map((s) => [s, by(s.name)]));
  const sorted = [...list].sort((a, b) => value.get(b) - value.get(a));
  PM.order = sorted.map((s) => s.name);
  return sorted;
}

const pmSortHead = (key, text) => `<button class="pm-sort ${PM.sort === key ? "on" : ""}" data-pm-sort="${key}" aria-pressed="${PM.sort === key}" title="${PM.sort === key ? __("Back to the usual order") : __("Largest first")}">${text}</button>`;

function pmUsage(text, share, none) {
  return `<span class="r pm-use ${none ? "f" : ""}" style="--p:${none || share < PM_SEEN ? 0 : Math.min(100, 100 * share).toFixed(1)}%">${text}</span>`;
}

function pmServicesHTML() {
  const services = state.services.filter((s) => s.where !== "off" && s.enabled !== false && (s.gateway || !s.generated)), most = Math.max(1, ...services.map((s) => pmCount(s.name)));
  const cpu = Math.max(PM_CPU, ...services.map((s) => PM_SORTS.cpu(s.name))), memory = Math.max(PM_MEMORY, ...services.map((s) => PM_SORTS.memory(s.name)));
  const a = PM.view && !PM.error ? pmAlert() : null, told = a ? [a.who, a.other] : [];
  const rows = pmSorted(services).map((s) => {
    const st = state.stats[s.name], n = pmCount(s.name), r = pmRequests(s.name);
    return `<div class="pm-row c1 ${told.includes(s.name) ? "told" : ""}" data-pm-row="${esc(s.name)}"><span class="pm-n"><span class="dot ${displayWhere(s)}"></span><button class="link pm-name" data-pm-service="${esc(s.name)}" title="${esc(s.name)}">${esc(s.label)}</button>${s.where === "host" ? `<span class="pm-ide">IDE</span>` : ""}</span>
      ${st ? pmUsage(esc(pmPercent(st.cpu)), PM_SORTS.cpu(s.name) / cpu, PM_SORTS.cpu(s.name) < 0.05) : pmCell("–")}${st ? pmUsage(esc(pmMemory(st.memory)), PM_SORTS.memory(s.name) / memory) : pmCell("–")}
      ${pmCell(n ? `${n}<span class="pm-mini"><i style="width:${(100 * n) / most}%"></i></span>` : "–")}
      ${pmOpHTML(pmLongest(s.name))}
      ${r ? `<button class="link r" data-pm-studio title="${__("Open {0}", "Traefik Studio")}">${r.rate}</button>${pmCell(r.mean)}` : pmCell("–") + pmCell("–")}</div>`;
  }).join("");
  const off = PM.view && PM.view.traffic === "off";
  return pmHead("c1", [[__("Service")], [pmSortHead("cpu", "CPU"), "r"], [pmSortHead("memory", __("Memory")), "r"], [pmSortHead("connections", pmTwo(__("Database connections"), __("Conn."))), "r"], [pmSortHead("longest", __("Longest operation"))], [pmSortHead("requests", pmTwo(__("Requests / min"), __("Req/min"))), "r"], [pmSortHead("mean", pmTwo(__("Average time"), __("Avg."))), "r"]])
    + rows + `<div class="pm-foot"><span>${__("Read every 2 seconds while this screen is open. Nothing is stored.")}${off ? " " + __("Requests are counted where Traefik Studio logs them.") : ""}</span>${off ? `<button class="link" data-pm-studio>${__("Open {0}", "Traefik Studio")}</button>` : ""}</div>`;
}

const pmNone = () => !PM.view ? "" : `<div class="pm-empty"><h2>${__("No PostgreSQL runs in this workspace")}</h2><p>${__("The connections and queries of a PostgreSQL service are shown here while it runs in Docker.")}</p></div>`;

function pmTopBar(server, seg = "") {
  return `<div class="pm-top"><select id="pm-server" aria-label="${__("Database server")}">${pmServers().map((s) => `<option value="${esc(s.id)}" ${s.id === server.id ? "selected" : ""}>${esc(pmLabel(s.service))}${s.version ? ` · PostgreSQL ${esc(s.version)}` : ""}</option>`).join("")}</select>${seg}<span class="sp"></span>
    <button class="btn small-btn ghost" data-pm-datacc="${esc(server.id)}">${__("Open in {0}", "datacc")}</button></div>`;
}

const pmBroken = (server) => `<div class="note error">${esc(server.error)}</div>`;
const pmLimited = (server) => server.limited ? `<div class="pm-foot"><span>${__("The login found for this server sees only its own connections, so the others are not here.")}</span></div>` : "";

// A service's connections by what they do, in the order of the columns beside.
const PM_PARTS = [["run", __("Running"), (g) => g.active], ["idle", __("Idle"), (g) => g.idle], ["open", __("Open transactions"), (g) => g.tx - g.left], ["left", __("Left open"), (g) => g.left]];
const pmPieces = (g, most) => PM_PARTS.map(([cls, name, of]) => of(g) > 0 ? `<i class="${cls}" style="width:${(100 * of(g)) / most}%" title="${name}: ${of(g)}"></i>` : "").join("");
const pmParts = (g, most) => `<span class="pm-parts" aria-hidden="true">${pmPieces(g, most)}</span>`;

function pmConnectionsHTML() {
  const server = pmServer();
  if (!server) return pmNone();
  if (server.error) return pmTopBar(server) + pmBroken(server);
  const n = (v, bad) => pmCell(v ? pmNum(v) : "–", bad ? "w" : "");
  const most = Math.max(1, ...server.groups.map((g) => g.total)), sum = { active: 0, idle: 0, tx: 0, left: 0 };
  for (const g of server.groups) for (const k in sum) sum[k] += g[k];
  return pmTopBar(server) + `<div class="pm-sum"><b class="${server.total * 100 >= server.max * 80 ? "w" : ""}">${server.total}</b><span class="d">${__("/ {0} connections open", server.max)}</span><span class="pm-keys">${PM_PARTS.map(([cls, name]) => `<span class="pm-key ${cls}">${name}</span>`).join("")}</span></div>
    <div class="pm-bar">${pmPieces(sum, server.max)}</div>`
    + pmHead("c2", [[__("Service")], [""], [__("Total"), "r"], [__("Running"), "r"], [__("Idle"), "r"], [pmTwo(__("Open transactions"), __("Open tx.")), "r"], [pmTwo(__("Longest operation"), __("Longest")), "r"]])
    + server.groups.map((g) => {
      const op = pmOp(server, g.longest);
      return `<div class="pm-row c2">${pmWho(g, server)}${pmParts(g, most)}${n(g.total)}${n(g.active)}${n(g.idle)}${n(g.tx, g.left)}${op ? `<button class="link r ${pmBad(op) ? "w" : ""}" data-pm-op="${op.pid}" data-pm-server="${esc(server.id)}">${pmTime(op.ms)}</button>` : pmCell("–")}</div>`;
    }).join("") + (server.groups.length ? "" : `<div class="pm-row"><span class="f">${__("No connection is open.")}</span></div>`) + pmLimited(server);
}

function pmValuesFoot() {
  return `<span class="f">${PM.values ? __("The values in the queries are shown.") : __("The values in the queries are hidden.")}</span> <button class="link" data-pm-values>${PM.values ? __("Hide the values") : __("Show the values")}</button>`;
}

function pmQueriesHTML() {
  const server = pmServer();
  if (!server) return pmNone();
  const seg = `<div class="seg"><button data-pm-sub="now" class="${PM.sub === "now" ? "on" : ""}" aria-pressed="${PM.sub === "now"}">${__("Running now")}</button><button data-pm-sub="top" class="${PM.sub === "top" ? "on" : ""}" aria-pressed="${PM.sub === "top"}">${__("Most time spent")}</button></div>`;
  const bar = pmTopBar(server, seg);
  if (server.error) return bar + pmBroken(server);
  if (PM.sub === "top") return bar + pmTopHTML(server);
  const rows = pmTree(server).map(([op, deep]) => {
    const by = op.by.map((pid) => pmOp(server, pid)).filter(Boolean);
    const note = op.state === "waiting" ? by.length ? __("waits for {0}", pmList([...new Set(by.map((o) => pmLabel(o.who)))])) : __("waits for a lock") : op.state === "left" ? __("transaction left open") : op.state === "open" ? __("in a transaction") : "";
    return `<button class="pm-row c3" data-pm-op="${op.pid}" data-pm-server="${esc(server.id)}"><span>${esc(pmLabel(op.who))}</span>${pmCell(pmTime(op.ms), pmBad(op) ? "w" : "")}<code>${deep ? `<span class="pm-tree">↳</span>` : ""}${pmQuery(op.query)}</code><span class="d">${note && pmBad(op) ? `<i class="pm-badge">${esc(note)}</i>` : esc(note)}</span>${PM_GO}</button>`;
  }).join("");
  return bar + pmHead("c3", [[__("Service")], [__("Duration"), "r"], [__("Query")], [""], [""]]) + (rows || `<div class="pm-row"><span class="f">${__("Nothing runs now.")}</span></div>`) + `<div class="pm-foot">${pmValuesFoot()}</div>` + pmLimited(server);
}

// The operations with each that waits under the one it waits for.
function pmTree(server) {
  const out = [], seen = new Set(), add = (op, deep) => {
    if (seen.has(op.pid)) return;
    seen.add(op.pid);
    out.push([op, deep]);
    for (const w of pmWaiters(server, op)) add(w, true);
  };
  for (const op of server.ops) if (!op.by.some((pid) => pmOp(server, pid))) add(op, false);
  for (const op of server.ops) add(op, false); // those that wait for each other
  return out;
}

const pmSince = (iso) => {
  const t = new Date(iso);
  return isNaN(t) ? "" : t.toLocaleString(LANG === "tr" ? "tr-TR" : "en-GB", t.toDateString() === new Date().toDateString() ? { hour: "2-digit", minute: "2-digit" } : { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
};

function pmTopRows(rows, whose) {
  const cls = whose ? "c4" : "c5", all = rows.reduce((n, r) => n + r.total, 0) || 1;
  const share = (r) => `<span class="r pm-share" title="${__("{0} of the time of the queries listed here", pmPercent(String((100 * r.total) / all)))}"><span class="pm-mini"><i style="width:${(100 * r.total) / all}%"></i></span>${pmTime(r.total, true)}</span>`;
  return pmHead(cls, [[__("Query")], ...(whose ? [[__("Service")]] : []), [__("Times run"), "r"], [__("Average"), "r"], [__("Total time"), "r"]])
    + (rows.map((r) => `<button class="pm-row ${cls}" data-pm-text="${esc(r.query)}" title="${__("Show the query")}"><code>${esc(r.query.replace(/\s+/g, " "))}</code>${whose ? r.service ? `<span>${esc(pmLabel(r.service))}</span>` : `<span class="f">${__("not known")}</span>` : ""}${pmCell(pmNum(r.calls))}${pmCell(pmTime(r.mean))}${share(r)}</button>`).join("")
      || `<div class="pm-row"><span class="f">${__("No query was counted yet.")}</span></div>`);
}

function pmTopHTML(server) {
  const t = PM.top[pmTopKey(server.id, "")] || {}, d = t.data;
  if (!d) return t.error ? `<div class="note error">${esc(t.error)}</div>` : loadingNote();
  if (d.statistics !== "on") return pmOffHTML(server, d);
  const since = pmSince(d.since);
  return pmTopRows(d.rows, true) + `<div class="pm-foot"><span>${since ? __("Since {0}", since) + " · " : ""}${__("the {0} queries that took the most time", 50)}</span> <button class="link" data-pm-reset="${esc(server.id)}">${__("Start again")}</button>${d.canTurnOff ? ` <button class="link" data-pm-stats="off" data-pm-server="${esc(server.id)}" ${busy(server.service) ? "disabled" : ""}>${__("Turn the statistics off")}</button>` : ""}</div>`;
}

const pmClients = (server) => server.groups.filter((g) => g.kind !== "tool").length;

function pmOffHTML(server, d) {
  const name = `<b>${esc(pmLabel(server.service))}</b>`, n = pmClients(server), ready = d.statistics === "ready", working = busy(server.service);
  const points = ready ? [__("It is loaded already, so {0} does not restart.", name), __("An extension is added to the database. Your tables and project files do not change.")]
    : [n ? __("{0} restarts once. The connections of {1} connected services end then.", name, n) : __("{0} restarts once.", name), __("A setting and an extension are added to the database. Your tables and project files do not change."), __("Turning it off restarts it once too.")];
  return `<div class="pm-empty"><h2>${__("The query statistics are off")}</h2><p>${__("PostgreSQL can count how often each query runs and how long it takes, with its own extension pg_stat_statements.")}</p>
    ${d.refused ? `<p class="w">${esc(d.refused)}</p>` : `<ul>${points.map((p) => `<li>${p}</li>`).join("")}</ul>
    <p><button class="btn primary" data-pm-stats="on" data-pm-server="${esc(server.id)}" ${working ? "disabled" : ""}>${working ? `<span class="spinner"></span>` : ""}${ready ? __("Turn on") : __("Turn on and restart the database")}</button></p>`}</div>`;
}

// --- a service's tab ---------------------------------------------------------------------------------

// The count beside CPU and memory in the page's head.
function pmFact(s) {
  const n = pmRoot() && !s.generated ? pmCount(s.name) : 0;
  return n ? `<span>${__("Database connections")} <button class="link" data-tab="perf"><b>${n}</b></button></span>` : "";
}

// pmLine draws the last readings from right to left, against the same measure as the bars of the table.
function pmLine(values, least) {
  if (values.length < 2) return "";
  const top = Math.max(least, ...values), x = (i) => (63 - ((values.length - 1 - i) * 62) / (PM_PAST - 1)).toFixed(1), y = (v) => (22 - (20 * v) / top).toFixed(1);
  return `<svg class="pm-line" viewBox="0 0 64 24" role="img" aria-label="${__("The last {0} readings", values.length)}"><title>${__("The last {0} readings", values.length)}</title><polyline points="${values.map((v, i) => `${x(i)},${y(v)}`).join(" ")}"/></svg>`;
}

function pmServiceHTML(s) {
  const tile = (name, value, small = "", line = "") => `<div><span>${name}</span><b>${value}${line}</b><small>${small}</small></div>`, past = PM.past[s.name];
  const st = state.stats[s.name], uses = pmUses(s.name), sum = (k) => uses.reduce((n, x) => n + x.group[k], 0), r = pmRequests(s.name), v = PM.view, own = pmServers().find((x) => x.service === s.name);
  const parts = [[sum("active"), __("{0} running", sum("active"))], [sum("idle"), __("{0} idle", sum("idle"))], [sum("tx") - sum("left"), __("{0} in a transaction", sum("tx") - sum("left"))], [sum("left"), `<span class="w">${__("{0} left open", sum("left"))}</span>`]].filter((x) => x[0]).map((x) => x[1]).join(" · ");
  const studio = `<button class="link" data-pm-studio>Traefik Studio</button>`;
  const connections = own && !own.error ? tile(__("Database connections"), own.total, `${__("of {0} open", own.max)} · <button class="link" data-pm-go="connections" data-pm-pick="${esc(own.id)}">${__("Whose")}</button>`)
    : tile(__("Database connections"), uses.length ? sum("total") : "–", parts || (v ? __("none open to a PostgreSQL here") : ""));
  return pmWatchError() + `<div class="pm-tiles">${tile("CPU", st ? esc(pmPercent(st.cpu)) : "–", "", st && past ? pmLine(past.cpu, PM_CPU) : "")}${tile(__("Memory"), st ? esc(pmMemory(st.memory)) : "–", "", st && past ? pmLine(past.memory, PM_MEMORY) : "")}${connections}
    ${tile(__("Requests / min"), r ? r.rate : "–", r ? `${__("{0} on average", r.mean)} · ${studio}` : !v || !v.traffic ? "" : v.traffic === "off" ? `${__("not logged")} · ${studio}` : __("none in the last minute"))}</div>`
    + (own ? `<div class="pm-foot"><button class="link" data-pm-go="queries" data-pm-pick="${esc(own.id)}">${__("The queries of every service on it")}</button></div>` : uses.length ? `<h3>${__("Running now")}</h3><div class="pm-solo">${pmOpHTML(pmLongest(s.name), true)}</div>` + uses.map((x) => pmOwnTop(s, x.server, uses.length > 1)).join("") : "");
}

const pmWatchError = () => PM.error ? `<div class="note error">${esc(PM.error)}</div>` : "";

function pmOwnTop(s, server, many) {
  const t = PM.top[pmTopKey(server.id, s.name)] || {}, d = t.data, since = d && d.statistics === "on" && d.split.exact ? pmSince(d.since) : "";
  const head = `<h3>${__("Queries that took the most time")}${many ? ` <small>${esc(pmLabel(server.service))}</small>` : ""}${since ? ` <small>${__("since {0}", since)}</small>` : ""}</h3>`;
  const box = (title, text, button) => `${head}<div class="pm-none"><b>${title}</b><p>${text}</p><button class="btn small-btn" data-pm-go="top" data-pm-pick="${esc(server.id)}">${button}</button></div>`;
  if (!d) return head + (t.error ? `<div class="note error">${esc(t.error)}</div>` : loadingNote());
  if (d.statistics !== "on") return box(__("The query statistics are off"), __("PostgreSQL counts the queries once they are turned on."), __("How to turn them on"));
  const label = esc(pmLabel(s.name)), sp = d.split;
  if (!sp.exact) {
    const others = pmList(sp.with.map((n) => n ? pmLabel(n) : __("a program on this computer")));
    return box(__("They cannot be told apart for this service"), (others ? __("{0} connects to the database as the same user as {1}.", label, esc(others)) + " " : "")
      + __("PostgreSQL keeps the sums by user, not by service. Give the service a user or a database of its own, and only its queries are listed here."), __("Open the shared list"));
  }
  return head + pmTopRows(d.rows, false) + `<div class="pm-foot"><span>${sp.by === "database" ? __("{0} has a database of its own. The list is only its queries.", label) : __("{0} connects as a user of its own. The list is only its queries.", label)}${sp.also.length ? " " + __("What was asked with the same user through {0} is counted too.", esc(pmList(sp.also.map(pmLabel)))) : ""}</span></div>`;
}

// --- one operation -----------------------------------------------------------------------------------

function pmOpen(server, pid) {
  const op = pmOp(server, pid);
  if (!op) return;
  PM.op = { server: server.id, pid, last: op, name: server.service };
  pmDialog();
}

function pmDialog() {
  if (PM.dialog) return pmDialogPaint();
  const dialog = document.createElement("dialog");
  dialog.className = "json-dialog pm pm-dlg";
  dialog.setAttribute("role", "dialog");
  dialog.onclick = (ev) => { if (ev.target === dialog || ev.target.closest("[data-pm-close]")) dialog.close(); };
  dialog.onkeydown = (ev) => { ev.stopPropagation(); if (ev.key === "Escape") { ev.preventDefault(); dialog.close(); } };
  dialog.onclose = () => { dialog.remove(); Object.assign(PM, { dialog: null, op: null }); };
  PM.dialog = dialog;
  document.body.append(dialog);
  pmDialogPaint();
  dialog.showModal();
}

function pmDialogPaint() {
  if (PM.dialog && PM.op) morphHTML(PM.dialog, PM.op.text !== undefined ? pmTextHTML(PM.op.text) : pmDetailHTML());
}

const pmDialogHead = (title, small) => `<div class="pm-dh"><h2>${esc(title)}${small ? ` <small>${small}</small>` : ""}</h2><button class="btn small-btn ghost" data-pm-close>${__("Close")}</button></div>`;

// A query of the statistics, whole: they are kept without values.
const pmTextHTML = (text) => pmDialogHead(__("Query")) + `<pre class="pm-sql selectable"><code>${esc(text)}</code></pre><div class="pm-foot"><span>${__("PostgreSQL counts a query without its values: $1 stands for one.")}</span><span class="sp"></span><button class="btn small-btn" data-pm-copy>${__("Copy the query")}</button></div>`;

function pmDetailHTML() {
  const at = PM.op, server = pmServers().find((s) => s.id === at.server), now = server && pmOp(server, at.pid);
  if (now) at.last = now;
  const op = at.last, left = op.state === "left" || op.state === "open";
  const by = (now && op.by.map((pid) => pmOp(server, pid)).filter(Boolean)) || [], waiters = now ? pmWaiters(server, op) : [];
  const box = (o, text) => `<div class="${o.pid === op.pid ? "me" : ""}"><b>${esc(pmLabel(o.who))}</b><small>${text}</small></div>`;
  const chain = [...by.slice(0, 1).map((o) => box(o, `${o.state === "left" || o.state === "open" ? __("keeps its transaction open") : PM_STATES[o.state]} · ${pmTime(o.ms, true)}`)),
    box(op, `${PM_STATES[op.state]} · ${pmTime(op.ms, true)}`),
    ...waiters.slice(0, 1).map((o) => box(o, `${__("waits for it")} · ${pmTime(o.queryMs, true)}${waiters.length > 1 ? " · " + __("and {0} more", waiters.length - 1) : ""}`))];
  return pmDialogHead(pmLabel(op.who), __("operation"))
    + `<div class="pm-facts"><div><span>${__("State")}</span><b class="${now && pmBad(op) ? "w" : ""}">${now ? PM_STATES[op.state] : __("It has ended")}</b></div><div><span>${__("Duration")}</span><b>${pmTime(op.ms, true)}</b></div><div><span>${__("Database")}</span><b>${esc(op.db)}</b></div><div><span>${__("Connected from")}</span><b>${esc([op.addr || __("inside its container"), op.app].filter(Boolean).join(" · "))}</b></div></div>`
    + (chain.length > 1 ? `<h3>${__("Who waits for whom")}</h3><div class="pm-chain">${chain.join(`<span>→</span>`)}</div>` : "")
    + `<h3>${left ? __("The last query it ran") : __("Query")}</h3><pre class="pm-sql selectable"><code>${pmQuery(op.query, false)}</code></pre>`
    + `<p class="d">${left ? __("The query has ended, its transaction is still open. PostgreSQL tells only the last query; an earlier one may have taken the lock.") : op.state === "waiting" ? __("It goes on by itself once the lock is let go.") : ""}${op.cut ? " " + __("PostgreSQL keeps only the start of a query this long (track_activity_query_size).") : ""}</p>`
    + `<div class="pm-foot">${pmValuesFoot()}<span class="sp"></span><button class="btn small-btn ghost" data-pm-datacc="${esc(at.server)}">${__("Open in {0}", "datacc")}</button><button class="btn small-btn" data-pm-copy>${__("Copy the query")}</button></div>`;
}

// --- clicks ------------------------------------------------------------------------------------------

async function pmStatistics(id, on) {
  const server = pmServers().find((s) => s.id === id), n = server ? pmClients(server) : 0;
  if (!server) return;
  if (!on && !(await askConfirm(__("Turn the query statistics off?"), n ? __("{0} restarts once. The connections of {1} connected services end then.", pmLabel(server.service), n) : __("{0} restarts once.", pmLabel(server.service)), { ok: __("Turn off") }))) return;
  try { await api().PerfStatistics(PM.root, id, on); } catch (e) { toast(__("Could not change it"), String(e), "error"); }
  pmPaint();
}

async function pmReset(id) {
  if (!(await askConfirm(__("Start the counting again?"), __("The sums so far are cleared for everyone who uses this database."), { ok: __("Start again") }))) return;
  try { await api().PerfReset(PM.root, id); } catch (e) { return toast(__("Could not change it"), String(e), "error"); }
  pmAsk(id, "", true);
}

async function pmService(name) {
  if (!await canLeave(false)) return;
  if (state.selected !== name) { resetService(); state.selected = name; }
  Object.assign(state, { view: "service", tab: "perf" });
  render();
}

if (typeof document !== "undefined") {
  document.addEventListener("click", (ev) => {
    const el = ev.target.closest("button");
    if (!el || el.disabled) return;
    const d = { ...el.dataset };
    if (d.pmPick) PM.server = d.pmPick;
    if (d.pmTab) { PM.tab = d.pmTab; return pmPaint(); }
    if (d.pmSort) { Object.assign(PM, { sort: PM.sort === d.pmSort ? "" : d.pmSort, order: [] }); return pmPaint(); }
    if (d.pmSub) { PM.sub = d.pmSub; return pmPaint(); }
    if (d.pmGo) {
      Object.assign(PM, d.pmGo === "top" ? { tab: "queries", sub: "top" } : { tab: d.pmGo });
      state.view = "performance";
      return render();
    }
    if (d.pmService) return pmService(d.pmService);
    if (d.pmOp) { const s = pmServers().find((x) => x.id === d.pmServer); return s && pmOpen(s, Number(d.pmOp)); }
    if (d.pmText) { PM.op = { text: d.pmText }; return pmDialog(); }
    if (d.pmStats) return pmStatistics(d.pmServer, d.pmStats === "on");
    if (d.pmReset) return pmReset(d.pmReset);
    if (d.pmDatacc) { if (PM.dialog) PM.dialog.close(); return openExplorer(d.pmDatacc); }
    if ("pmStudio" in d) return openTrafficStudio();
    if ("pmValues" in d) { PM.values = !PM.values; el.disabled = true; return pmWatch(true); }
    if ("pmCopy" in d) return api().CopyText(PM.op.text !== undefined ? PM.op.text : PM.op.last.query);
  });
  document.addEventListener("change", (ev) => { if (ev.target.id === "pm-server") { PM.server = ev.target.value; pmPaint(); } });
}
