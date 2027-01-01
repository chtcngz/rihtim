// The Spring tab: how a Spring Boot service does and its log levels, read and changed through its
// Actuator while it runs (internal/spring). A click on a class name in its logs changes that one's level there.

// apps: by service, what is known of it: { key, app, view, error, loading, query, wait, over, set, threads }.
const SP = { root: "", apps: {}, pop: null, timer: 0, pane: "overview", tick: 0 };

const SP_PANES = { overview: __("Overview"), levels: __("Log levels"), sql: "SQL", settings: __("Settings"), threads: __("Threads") };

const SP_LEVELS = ["ERROR", "WARN", "INFO", "DEBUG", "TRACE"];
// Rows of a search shown at once: a service has a thousand loggers or more.
const SP_ROWS = 150;

// Levels Spring Boot gives by itself (its logback defaults): not shown among the developer's.
const SP_DEFAULTS = new Set(["org.apache.catalina.startup.DigesterFactory", "org.apache.catalina.util.LifecycleBase", "org.apache.coyote.http11.Http11NioProtocol",
  "org.apache.sshd.common.util.SecurityUtils", "org.apache.tomcat.util.net.NioSelectorPool", "org.eclipse.jetty.util.component.AbstractLifeCycle",
  "org.hibernate.validator.internal.util.Version", "org.springframework.boot.actuate.endpoint.jmx"]);

const SP_TOPICS = {
  sql: [__("SQL queries"), __("each query it runs")],
  values: [__("SQL values"), __("the values the queries run with")],
  web: [__("Web requests"), __("which code answers which request")],
  kafka: ["Kafka", __("consumer and producer details")],
};

function spOf(name) {
  const root = (state.workspace && state.workspace.root) || "";
  if (SP.root !== root) Object.assign(SP, { root, apps: {} });
  return SP.apps[name] || (SP.apps[name] = { key: null, app: null, view: null, error: "", loading: false, query: "" });
}

const spKey = (s) => [s.where, s.container && s.container.id, s.container && s.container.state].join(" ");

// springTab tells whether the service has the tab. What it runs is asked again when that changes; the
// tab stays meanwhile.
function springTab(s) {
  if (!s || s.generated || !state.workspace) return false;
  const a = spOf(s.name), key = spKey(s);
  if (a.key !== key) {
    a.key = key;
    spAsk(s.name, a, true);
  }
  return !!(a.app && a.app.spring);
}

async function spAsk(name, a, again) {
  const root = SP.root, key = a.key;
  let app;
  try { app = await api().SpringApp(root, name); } catch { app = null; }
  if (SP.root !== root || a.key !== key) return;
  if (app) a.app = app;
  a.view = a.over = a.set = a.threads = a.sql = null;
  a.sqlError = "";
  a.edit = null;
  a.revealed = {};
  if (state.view !== "service" || state.selected !== name) return;
  refreshService();
  if (state.tab === "spring") renderTab();
  else spMarkLog(name);
  // A script may start its java only a while later.
  if (again && app && !app.spring && a.key.includes("running")) setTimeout(() => { if (SP.root === root && a.key === key) spAsk(name, a, false); }, 15000);
}

async function spLook(name) {
  const a = spOf(name), root = SP.root, key = a.key;
  if (a.loading) return;
  a.loading = true;
  a.error = "";
  let v = null, error = "";
  try { v = await api().SpringLook(root, name); } catch (e) { error = String(e); }
  a.loading = false;
  if (SP.root !== root) return;
  // Its container was made again meanwhile: the answer is the old one's.
  if (a.key !== key) return spLook(name);
  a.error = error;
  if (v) {
    a.view = v;
    if (v.spring) a.app = { spring: v.spring, version: v.version, main: v.main, where: v.where };
    if (v.state === "ready") a.wait = 0;
  }
  spPaint(name);
}

// The endpoints were just opened, and the service is not up with them yet.
const spWaiting = (a) => a.wait > Date.now() && !(a.view && a.view.state === "ready");

function spPaint(name) {
  if (state.view === "service" && state.selected === name && state.tab === "spring") {
    const box = $("#tab-body .sp");
    if (box) morphHTML(box, spHTML(svc(name), spOf(name)));
    spLater(name);
    spTick(name);
    const a = spOf(name);
    if (SP.pane === "settings" && a.view && a.view.state === "ready" && !a.set && !a.setError) spSettings(name);
    if (SP.pane === "sql" && a.view && a.view.where === "container") {
      if (!a.sql && !a.sqlError) sqLoad(name);
      // Its settings tell what the project says of it.
      if (a.view.state === "ready" && !a.set && !a.setError) spSettings(name);
    }
    if (SP.pane === "threads" && a.view && a.view.state === "ready" && !a.threads && !a.threadsError) spThreads(name);
  }
  if (SP.pop && SP.pop.name === name) spPopPaint();
}

// While the service starts, it is asked again.
function spLater(name) {
  clearTimeout(SP.timer);
  const a = spOf(name);
  if (!a.error && (spWaiting(a) || (a.view && a.view.state === "starting"))) {
    SP.timer = setTimeout(() => { if (state.view === "service" && state.selected === name && state.tab === "spring") spLook(name); }, 3000);
  }
}

const spSeen = (name) => state.view === "service" && state.selected === name && state.tab === "spring" && SP.pane === "overview";

// The overview is read again while it is looked at, with ten times the pause it took, up to 15 s.
function spTick(name) {
  const a = spOf(name);
  if (!spSeen(name) || a.reading || !a.view || a.view.state !== "ready") return;
  clearTimeout(SP.tick);
  if (!a.over && !a.overError) return void spOverview(name);
  SP.tick = setTimeout(() => document.hidden ? spTick(name) : spSeen(name) && spOverview(name), Math.min(15000, Math.max(5000, 10 * (a.took || 0))));
}

async function spOverview(name) {
  const a = spOf(name), root = SP.root, key = a.key, start = Date.now();
  if (a.reading) return;
  a.reading = true;
  let over = null, error = "";
  try { over = await api().SpringOverview(root, name); } catch (e) { error = String(e); }
  a.reading = false;
  if (SP.root !== root) return;
  if (a.key === key) {
    a.took = Date.now() - start;
    // One that started again is looked for first.
    if (error && !a.overError) {
      a.overError = error;
      return spLook(name);
    }
    Object.assign(a, { over: over || a.over, overError: error });
  }
  spPaint(name);
}

async function spSettings(name, fn = "SpringSettings", ...args) {
  const a = spOf(name), root = SP.root, key = a.key;
  if (a.setting) return false;
  a.setting = true;
  let set = null, error = "";
  try { set = await api()[fn](root, name, ...args); } catch (e) { error = String(e); }
  a.setting = false;
  if (SP.root !== root) return false;
  if (a.key === key) {
    if (set) Object.assign(a, { set, setError: "", revealed: {} });
    else if (fn === "SpringSettings") a.setError = error;
    else toast(__("Could not change it"), error, "error");
  }
  spPaint(name);
  return !!set;
}

async function spThreads(name) {
  const a = spOf(name), root = SP.root, key = a.key;
  if (a.counting) return;
  a.counting = true;
  let threads = null, error = "";
  try { threads = await api().SpringThreads(root, name); } catch (e) { error = String(e); }
  a.counting = false;
  if (SP.root !== root) return;
  if (a.key === key) Object.assign(a, { threads: threads || a.threads, threadsError: error, threadsAt: new Date() });
  spPaint(name);
}

function renderSpring(body, s) {
  const a = spOf(s.name);
  body.innerHTML = `<div class="sp scroll"></div>`;
  spPaint(s.name);
  if (a.app) spLook(s.name);
}

function springTaskDone(t) {
  if (!t.service || state.view !== "service" || state.tab !== "spring") return;
  if (t.service !== state.selected && t.service !== "*") return;
  const a = spOf(state.selected);
  if (t.error) a.wait = 0;
  spLook(state.selected);
}

// --- the loggers -------------------------------------------------------------------------------------

// The package of the developer's own code: the main class's.
function spOwn(a) {
  let main = a.app && a.app.main;
  if (!main && a.view) main = (a.view.loggers.find((l) => /Application$/.test(l.name) && !/^(org\.springframework|org\.apache)\./.test(l.name)) || {}).name;
  return main && main.includes(".") ? main.slice(0, main.lastIndexOf(".")) : "";
}

const spUnder = (name, pkg) => !!pkg && (name === pkg || name.startsWith(pkg + "."));

// The rows without a search: the whole app, the developer's packages and classes, what has a level of
// its own, and the largest libraries.
function spShown(loggers, own, query) {
  const q = query.trim().toLowerCase();
  if (q) return loggers.filter((l) => l.name.toLowerCase().includes(q));
  const libs = ["org.springframework", "org.hibernate", "org.apache.kafka", "org.apache.catalina", "com.zaxxer.hikari"];
  const pick = (l) => l.name === "ROOT" || spUnder(l.name, own);
  return [...loggers.filter(pick), ...loggers.filter((l) => !pick(l) && ((l.configured && !SP_DEFAULTS.has(l.name)) || libs.includes(l.name)))];
}

function spLevels(name, level, changed) {
  const list = SP_LEVELS.includes(level) ? SP_LEVELS : [level, ...SP_LEVELS];
  return `<span class="sp-lv" role="group" aria-label="${esc(__("Level of {0}", name))}">${list.map((l) =>
    `<button data-sp-level="${l}" data-sp-name="${esc(name)}" aria-pressed="${l === level}" class="${l === level ? (changed ? "on set" : "on") : ""}">${l}</button>`).join("")}</span>`;
}

function spTopicName(id) { return (SP_TOPICS[id] || [id])[0]; }

// spKeep is the button that keeps settings for the service.
const spKeep = (values) => `<button class="btn small ghost" data-sp-keep="${esc(JSON.stringify(values))}" title="${__("Kept for the service, which starts again with it")}">${__("Make permanent")}</button>`;
const spLevelKey = (logger) => `logging.level.${logger === "ROOT" ? "root" : logger}`;

function spChanges(a) {
  const v = a.view, keep = (list) => a.app.where === "container" ? spKeep(Object.fromEntries(list.map((c) => [spLevelKey(c.name), c.level]))) : "";
  const rows = [], topics = new Set();
  for (const c of v.changes) {
    if (c.under) continue; // with its package
    if (!c.topic) {
      const along = v.changes.filter((x) => x.under === c.name);
      rows.push(`<div class="sp-changed"><span class="mono">${esc(c.name)}</span><span class="sp-tag">${esc(__("{0}, it was {1}", c.level, c.from))}</span>${along.length ? `<span class="dim" title="${esc(along.map((x) => `${x.name}: ${x.from}`).join("\n"))}">${__("with {0} under it that had a level of their own", along.length)}</span>` : ""}<span class="spacer"></span>${keep([c, ...along])}<button class="btn small" data-sp-undo="${esc(c.name)}">${__("Undo")}</button></div>`);
    } else if (!topics.has(c.topic)) {
      topics.add(c.topic);
      const t = v.topics.find((x) => x.id === c.topic);
      rows.push(`<div class="sp-changed"><span>${esc(spTopicName(c.topic))}</span><span class="sp-tag">${t && t.on ? __("on") : __("off")}</span><span class="spacer"></span>${keep(v.changes.filter((x) => x.topic === c.topic))}<button class="btn small" data-sp-topic="${esc(c.topic)}" data-on="${t && t.on ? "" : "1"}">${__("Undo")}</button></div>`);
    }
  }
  return rows.length ? `<h3>${__("Changed by you")} <small>${__("lasts until the service starts again")}</small></h3>${rows.join("")}` : "";
}

function spLevelsPane(a) {
  const v = a.view, own = spOwn(a);
  // Those that follow a changed package are shown as changed with it.
  const names = v.changes.map((c) => c.name);
  const changed = (l) => names.includes(l.name) || (!l.configured && names.some((n) => l.name.startsWith(n + ".")));
  const all = spShown(v.loggers, own, a.query), shown = all.slice(0, SP_ROWS);
  const rows = shown.map((l) => {
    const child = !a.query.trim() && own && l.name.startsWith(own + ".");
    const about = l.name === "ROOT" ? __("the whole app") : l.name === own ? __("your code") : "";
    return `<div class="sp-row"><span class="mono ${child ? "in" : ""}" title="${esc(l.name)}">${esc(child ? l.name.slice(own.length + 1) : l.name)}</span><span class="dim">${about}</span>${spLevels(l.name, l.level, changed(l))}</div>`;
  });
  return `<div class="sp-top">${v.topics.map((t) => {
    const [name, what] = SP_TOPICS[t.id] || [t.id, ""];
    return `<button class="sp-topic" role="switch" aria-checked="${t.on}" data-sp-topic="${esc(t.id)}" data-on="${t.on ? "" : "1"}"><i class="sp-sw ${t.on ? "on" : ""}"></i><span><b>${esc(name)}</b><small>${esc(what)}${t.id === "sql" && t.tool ? ` · ${esc(t.tool)}` : ""}</small></span></button>`;
  }).join("")}</div>
  ${spChanges(a)}
  <div class="sp-find"><h3>${__("Packages and classes")}</h3><span class="spacer"></span><input type="search" id="sp-query" value="${esc(a.query)}" placeholder="${esc(__("Find a package or class ({0})", v.loggers.length))}"></div>
  ${rows.join("") || `<p class="dim">${__("Nothing with this name. A class appears here once it wrote or was asked to write a log line.")}</p>`}
  ${all.length > shown.length ? `<p class="dim">${__("{0} more: write more of the name", all.length - shown.length)}</p>` : ""}
  ${spFoot(a)}`;
}

// What Rıhtım did to read all this, and the way back.
function spFoot(a) {
  const v = a.view;
  return `<div class="sp-foot"><span class="spacer"></span>${v.added ? `<span class="dim">${__("Rıhtım added Actuator to the container.")}</span> <button class="link" data-sp="take" title="${__("The container is made again without them")}">${__("Take it away")}</button>` : v.opened && a.app.where === "container" ? `<span class="dim">${__("Rıhtım opened these to itself.")}</span> <button class="link" data-sp="shut" title="${__("The container is made again without them")}">${__("Close again")}</button>` : ""}</div>`;
}

// --- how it does -------------------------------------------------------------------------------------

const spLocale = () => LANG === "tr" ? "tr-TR" : "en-GB";
const spNum = (n, digits = 0) => Number(n).toLocaleString(spLocale(), { maximumFractionDigits: digits });
const spBytes = (n) => bytes(n).replace(".", LANG === "tr" ? "," : ".");

// spTime writes seconds: 0.0142 is "14 ms".
function spTime(s) {
  if (s < 0.001) return __("under 1 ms");
  return s < 1 ? __("{0} ms", spNum(s * 1000)) : s < 120 ? __("{0} s", spNum(s, s < 10 ? 1 : 0)) : __("{0} min", spNum(s / 60));
}

function spWhen(iso, now = new Date()) {
  // Spring gives 03:00 as 02:59:59.9998.
  const t = new Date(Math.round(new Date(iso) / 1000) * 1000), day = (d) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const near = Math.abs(t - now) < 120000;
  const clock = t.toLocaleTimeString(spLocale(), { hour: "2-digit", minute: "2-digit", ...(near && { second: "2-digit" }) });
  const days = Math.round((day(t) - day(now)) / 86400000);
  if (!days) return clock;
  return `${days === 1 ? __("tomorrow") : days === -1 ? __("yesterday") : t.toLocaleDateString(spLocale(), { day: "numeric", month: "short" })} ${clock}`;
}

const SP_HEALTH = { UP: __("Healthy"), DOWN: __("Not healthy"), OUT_OF_SERVICE: __("Out of service"), UNKNOWN: __("Unknown") };
const SP_CHECKS = { db: __("database"), diskSpace: __("disk") };
// Checks that say nothing of what the service needs.
const SP_QUIET = new Set(["ping", "livenessState", "readinessState", "ssl", "refreshScope"]);
const spCheck = (name) => SP_CHECKS[name] || name;

function spFacts(o) {
  const facts = [], meter = (n, max) => `<div class="sp-meter ${n >= max * 0.9 ? "high" : ""}"><i style="width:${Math.max(0, Math.min(100, (100 * n) / max)).toFixed(1)}%"></i></div>`;
  const add = (title, value, more) => facts.push(`<div><span>${title}</span><b>${value}</b>${more}</div>`);
  if (o.health || o.slow) {
    const bad = o.checks.filter((c) => c.status !== "UP" && c.status !== "UNKNOWN"), fine = o.checks.filter((c) => !bad.includes(c) && !SP_QUIET.has(c.name)).map((c) => spCheck(c.name));
    const about = o.slow ? __("One of its checks does not come to an end") : bad.length ? __("{0}: a problem", bad.map((c) => spCheck(c.name)).join(", "))
      : fine.length > 4 ? __("{0} checks: no problem", fine.length) : fine.length ? __("{0}: no problem", fine.join(", ")) : "";
    add(__("Health"), `<em class="${o.health === "UP" ? "ok" : o.health === "UNKNOWN" ? "" : "bad"}">${esc(o.slow ? __("No answer") : SP_HEALTH[o.health] || o.health)}</em>`, `<small>${esc(about)}</small>`);
  }
  if (o.heap != null) add(__("Memory (heap)"), `${spBytes(o.heap)}${o.heapMax ? ` <small>/ ${spBytes(o.heapMax)}</small>` : ""}`, o.heapMax ? meter(o.heap, o.heapMax) : "");
  if (o.pool > 0) add(__("Database connections"), `${spNum(o.connections)} <small>${__("/ {0} in use", spNum(o.pool))}</small>`, meter(o.connections, o.pool) + (o.waiting > 0 ? `<small class="bad">${__("{0} waiting for one", spNum(o.waiting))}</small>` : ""));
  if (o.threads != null) add(__("Threads"), spNum(o.threads), o.blocked == null ? "" : `<small>${o.blocked > 0 ? __("{0} waiting for a lock", spNum(o.blocked)) : __("none waits for a lock")}</small>`);
  return facts.length ? `<div class="sp-facts">${facts.join("")}</div>` : "";
}

// The class and method of a job, without its package.
const spJob = (name) => /[/@]/.test(name) ? name : name.split(/[.$]/).filter(Boolean).slice(-2).join(".");
const spEvery = (j) => j.cron ? (/^0 \d+ \d+ \* \* [*?]$/.test(j.cron) ? __("every day") : j.cron) : j.every ? __("every {0}", spTime(j.every / 1000)) : "";

function spOverviewPane(a) {
  const o = a.over;
  if (!o) return a.overError ? `<div class="note error">${esc(a.overError)}</div><div>${spAgain()}</div>` : loadingNote(__("Reading how the service does…"));
  const failing = o.checks.filter((c) => c.error && c.status !== "UP");
  const requests = o.requests.map((r) => `<div class="sp-row req"><span class="mono" title="${esc(r.uri)}">${esc(r.method)} ${esc(r.uri)}</span><span>${spNum(r.count)}</span><span>${spTime(r.mean)}</span><span>${r.max ? spTime(r.max) : "–"}</span><span class="${r.errors ? "warn" : "dim"}">${spNum(r.errors)}</span></div>`).join("");
  const jobs = o.jobs.map((j) => {
    const last = !j.last ? __("not run yet") : `${spWhen(j.last)} · ${j.status === "ERROR" ? __("failed") : j.status === "STARTED" ? __("running") : __("succeeded")}`;
    return `<div class="sp-row job"><span class="mono" title="${esc(j.name)}">${esc(spJob(j.name))}</span><span class="dim" title="${esc(j.cron)}">${esc(spEvery(j))}</span><span class="${j.status === "ERROR" ? "bad" : "dim"}" title="${esc(j.error)}">${esc(last)}</span><span class="dim">${j.next ? esc(spWhen(j.next)) : ""}</span></div>`;
  }).join("");
  return `${a.overError ? `<div class="note error">${esc(a.overError)}</div>` : ""}${spFacts(o)}
  ${failing.map((c) => `<div class="note error"><b>${esc(spCheck(c.name))}</b> ${esc(c.error)}</div>`).join("")}
  ${o.metrics ? "" : `<div class="note">${__("The service does not show its measurements (memory, requests, connections).")} ${a.app.where === "container" && !a.view.opened ? `<button class="link" data-sp="open">${__("Open them and restart the service")}</button>` : __("Add <span class=\"mono\">metrics</span> to its <span class=\"mono\">management.endpoints.web.exposure.include</span> setting.")}</div>`}
  ${requests ? `<h3>${__("Requests")} <small>${__("since it started")}</small></h3><div class="sp-row req head"><span>${__("Address")}</span><span>${__("Requests")}</span><span>${__("Average")}</span><span title="${__("Of the last few minutes")}">${__("Slowest lately")}</span><span>${__("Errors")}</span></div>${requests}` : o.metrics ? `<h3>${__("Requests")}</h3><p class="dim">${__("None yet. They appear here once the service answers one.")}</p>` : ""}
  ${o.more ? `<p class="dim">${__("{0} more addresses are not shown", o.more)}</p>` : ""}
  ${jobs ? `<h3>${__("Scheduled jobs")}</h3><div class="sp-row job head"><span>${__("Job")}</span><span>${__("When")}</span><span>${__("Last run")}</span><span>${__("Next run")}</span></div>${jobs}` : ""}
  ${spFoot(a)}`;
}

// --- its settings ------------------------------------------------------------------------------------

const SP_KEY = /^[A-Za-z][\w.\-[\]$]*\.[\w.\-[\]$]*[\w\]]$/;

function spFrom(s, saved) {
  if (s.from === "json" && saved.has(s.key)) return __("saved in Rıhtım");
  if (s.from === "config") return spOf(state.selected).setAll === "config" ? s.name : __("{0} (config server)", s.name);
  return { live: __("given while it runs"), json: "SPRING_APPLICATION_JSON", command: __("the command line"), system: __("Java"), other: "Spring" }[s.from] || s.name;
}

const spTag = (live) => `<span class="sp-tag ${live ? "" : "re"}">${live ? __("At once") : __("With a restart")}</span>`;

function spSetting(a, x, saved) {
  const set = a.set, live = set.live && x.live, edit = a.edit && a.edit.key === x.key ? a.edit : null;
  const open = x.key in a.revealed, value = open ? a.revealed[x.key] : x.value;
  // What outranks the variables outranks what is saved here too.
  const save = set.canSave && !x.above, can = !x.fixed && (live || save);
  if (edit) {
    return `<form class="sp-row set edit" id="sp-edit"><span class="mono" title="${esc(x.key)}">${esc(x.key)}</span>
      <input type="text" id="sp-value" class="mono" value="${esc(edit.value)}" placeholder="${__("New value")}" aria-label="${esc(__("Value of {0}", x.key))}" autocomplete="off" spellcheck="false">
      <span class="acts">${live ? `<button class="btn small primary" name="now">${__("Apply now")}</button>` : ""}${save ? `<button class="btn small ${live ? "" : "primary"}" name="save">${__("Save and restart")}</button>` : ""}<button type="button" class="btn small ghost" data-sp="cancel">${__("Cancel")}</button></span></form>`;
  }
  const text = x.masked ? `<i class="faint">${__("hidden")}</i>` : x.secret && !open ? "••••••••" : value === "" ? `<i class="faint">${__("empty")}</i>` : esc(value);
  const g = x.from !== "config" && x.given;
  const lost = g ? `<small class="sp-lost">${__("the config server ({0}) gave", esc(g.name))} <span class="mono">${g.masked ? __("hidden") : g.secret ? "••••••••" : g.value === "" ? __("empty") : esc(g.value)}</span></small>` : "";
  return `<div class="sp-row set"><span class="mono" title="${esc(x.key)}">${esc(x.key)}</span>
    <span class="sp-val">${can ? `<button class="mono" data-sp-edit="${esc(x.key)}" title="${esc(x.secret && !open ? __("Change") : value || __("Change"))}">${text}</button>` : `<span class="mono" title="${esc(x.secret && !open ? "" : value)}">${text}</span>`}${x.secret && !open ? ` <button class="link" data-sp-reveal="${esc(x.key)}">${__("Show")}</button>` : ""}${lost}</span>
    <span class="dim" title="${esc(x.name)}">${esc(spFrom(x, saved))}</span>${set.live ? `<span>${x.fixed ? "" : spTag(live)}</span>` : ""}</div>`;
}

// Where the service takes settings from as it starts, and whether any came.
function spConfig(set) {
  const c = set.config;
  if (!c || !c.uses) return "";
  const at = c.at.length ? ` <span class="mono">${esc(c.at.join(", "))}</span>` : "";
  const link = set.server ? ` <button class="link" data-select="${esc(set.server)}">${esc(set.server)}</button>` : "";
  if (!c.given) return `<div class="note sp-note">${__("The service is set to use a config server, but nothing came from it.")}${at}${link}<small>${__("It did not answer when the service started, or has no file for this service's name and profile. Look for \"config server\" in the service's log.")}</small></div>`;
  return `<div class="sp-config"><b>${__("Config server")}</b>${at}${link}<span class="dim">${__("{0} settings came from it", c.given)}${c.lost ? ` · ${__("{0} of them overridden", c.lost)}` : ""}</span></div>`;
}

function spSettingsPane(a) {
  const set = a.set, inIDE = a.app.where === "ide", off = busy(state.selected) ? "disabled" : "";
  if (!set) return a.setError ? `<div class="note error">${esc(a.setError)}</div><div>${spAgain()}</div>` : loadingNote(__("Reading the settings…"));
  if (!set.open) return `<div class="note">${__("The service does not list its settings.")} ${!inIDE && !a.view.opened ? `<button class="link" data-sp="open" ${off}>${__("Open them and restart the service")}</button>` : __("Add <span class=\"mono\">env</span> to its <span class=\"mono\">management.endpoints.web.exposure.include</span> setting.")}</div>${spFoot(a)}`;
  const saved = new Set(set.saved.map((s) => s.key)), q = (a.setQuery || "").trim(), low = q.toLowerCase();
  // One made again may have none of a config server.
  const given = set.config && set.config.given, from = a.setAll === "config" && !given ? "" : a.setAll || "";
  const all = set.list.filter((x) => (from === "config" ? x.given : from || q ? true : x.own) && (!q || x.key.toLowerCase().includes(low) || (!x.secret && x.value.toLowerCase().includes(low))));
  const shown = all.slice(0, SP_ROWS);
  if (SP_KEY.test(q) && !set.list.some((x) => x.key === q)) shown.unshift({ key: q, value: "", name: __("not set in the service"), from: "new", live: !/^(spring|logging|management|server|eureka|encrypt|java|sun|jdk)\./i.test(q) });
  const notes = [];
  if (!set.shown) notes.push(`${__("The service hides the values of its settings.")} ${set.canAllow ? `<button class="link" data-sp-allow="values" data-on="1" ${off}>${__("Show them and restart the service")}</button><small>${__("Meanwhile the workspace's other containers could read them too, passwords included. Nobody outside can.")}</small>`
    : inIDE ? __("To see them, add <span class=\"mono\">MANAGEMENT_ENDPOINT_ENV_SHOW_VALUES=always</span> to the environment in your IDE's run configuration.")
      : __("They cannot be opened safely: its Actuator is on the port the service itself is reached at.")}`);
  if (set.cloud && !set.live && set.canAllow) notes.push(`${__("The service has Spring Cloud: your own settings can change while it runs.")} <button class="link" data-sp-allow="live" data-on="1" ${off}>${__("Allow it and restart the service")}</button><small>${__("Meanwhile the workspace's other containers could change its settings too, and with an older Spring Cloud take the service over. Allow it only where you trust them.")}</small>`);
  const changes = set.changes.map((c) => `<div class="sp-changed"><span class="mono">${esc(c.key)}</span><span class="sp-tag">${c.secret ? __("changed") : esc(c.undo ? __("{0}, it was {1}", c.value || __("empty"), c.was || __("empty")) : c.value)}</span><span class="spacer"></span>${set.canSave && !c.secret ? spKeep({ [c.key]: c.value }) : ""}${c.undo ? `<button class="btn small" data-sp-back="${esc(c.key)}">${__("Undo")}</button>` : ""}</div>`).join("");
  const kept = set.saved.map((s) => `<div class="sp-changed"><span class="mono">${esc(s.key)}</span><span class="dim mono">${s.secret ? "••••••••" : esc(s.value)}</span><span class="spacer"></span><button class="btn small" data-sp-drop="${esc(s.key)}" ${off} title="${__("The service starts again without it")}">${__("Remove")}</button></div>`).join("");
  return `${spConfig(set)}${notes.map((n) => `<div class="note sp-note">${n}</div>`).join("")}
  <div class="sp-find first"><input type="search" id="sp-set-query" value="${esc(a.setQuery || "")}" placeholder="${__("Find a setting, or write a new one's name")}"><div class="seg"><button data-sp-all="" class="${from ? "" : "on"}">${__("The application's own")}</button>${given ? `<button data-sp-all="config" class="${from === "config" ? "on" : ""}">${__("From the config server")}</button>` : ""}<button data-sp-all="1" class="${from && from !== "config" ? "on" : ""}">${__("All")}</button></div></div>
  ${changes ? `<h3>${__("Changed by you")} <small>${__("lasts until the service starts again")}</small></h3>${changes}<p class="dim">${__("What reads its setting only as it starts (most @Value fields, records, pool sizes) takes it with a restart.")}</p>` : ""}
  ${kept ? `<h3>${__("Saved for this service")} <small>${__("on this computer, your files do not change")}</small></h3>${kept}` : ""}
  <div class="sp-sets ${set.live ? "live" : ""}"><div class="sp-row set head"><span>${__("Setting")}</span><span>${__("Value")}</span><span>${__("Comes from")}</span>${set.live ? `<span>${__("When changed")}</span>` : ""}</div>
  ${shown.map((x) => spSetting(a, x, saved)).join("") || `<p class="dim">${__("No setting with this name.")}</p>`}</div>
  ${all.length > SP_ROWS ? `<p class="dim">${__("{0} more: write more of the name", all.length - SP_ROWS)}</p>` : ""}
  ${inIDE ? `<p class="dim">${__("It runs in your IDE: lasting changes belong in the project or in the run configuration.")}</p>` : !set.canSave ? `<p class="dim">${__("The service has its own SPRING_APPLICATION_JSON, so nothing can be saved here.")}</p>` : ""}
  ${set.canAllow && (set.shown || set.live) ? `<div class="sp-foot"><span class="spacer"></span>${set.shown ? `<button class="link" data-sp-allow="values" data-on="" ${off}>${__("Hide the values again")}</button>` : ""}${set.live ? `<button class="link" data-sp-allow="live" data-on="" ${off}>${__("No longer change while it runs")}</button>` : ""}</div>` : ""}
  ${spFoot(a)}`;
}

// --- its threads -------------------------------------------------------------------------------------

const SP_STATES = { blocked: __("waits for a lock"), running: __("working"), sleeping: __("sleeping"), network: __("waits for the network"), waiting: __("idle") };

// The threads of a pool have one name and a number each.
const spPool = (name) => name.replace(/[-#_ ]*\d+(?:-C-\d+)?$/, "") || name;
const spFrame = (frame) => frame.replace(/^(?:[\w.]+\/)?(?:[a-z_]\w*\.)*/, "");

function spGroups(list, own) {
  const groups = new Map();
  for (const t of list) {
    const name = spPool(t.name), g = groups.get(name) || { name, list: [] };
    g.list.push(t);
    groups.set(name, g);
  }
  const rank = (t) => t.state === "blocked" ? 0 : spOwnFrame(t, own) ? 1 : t.state === "running" ? 2 : 3;
  for (const g of groups.values()) g.list.sort((x, y) => rank(x) - rank(y));
  const of = (g) => rank(g.list[0]);
  return [...groups.values()].sort((x, y) => of(x) - of(y) || y.list.length - x.list.length || x.name.localeCompare(y.name));
}

const spOwnFrame = (t, own) => own && t.stack.find((f) => f.startsWith(own + ".") && !/\$\$/.test(f));

function spThread(a, t, own) {
  const open = a.openThreads && a.openThreads[t.id], mine = spOwnFrame(t, own);
  const what = t.owner ? __("{0} holds the lock", t.owner) : mine ? spFrame(mine) : t.stack.length ? spFrame(t.stack.find((f) => !/^(java|jdk|sun)\./.test(f)) || t.stack[0]) : "";
  return `<button class="sp-row thread" data-sp-thread="${t.id}" aria-expanded="${!!open}"><span class="mono">${esc(t.name)}</span><span class="${t.state === "blocked" ? "bad" : t.state === "running" ? "ok" : "dim"}">${SP_STATES[t.state] || esc(t.state)}</span><span class="mono ${mine || t.owner ? "" : "dim"}" title="${esc(what)}">${esc(what)}</span></button>
    ${open ? `<pre class="sp-stack selectable">${t.stack.map((f) => own && f.startsWith(own + ".") ? `<b>${esc(f)}</b>` : esc(f)).join("\n") || __("no Java calls")}</pre>` : ""}`;
}

const spDump = (list) => list.map((t) => `"${t.name}" #${t.id} ${t.state}${t.owner ? ` (${t.lock} <- "${t.owner}")` : ""}\n${t.stack.map((f) => `    at ${f}`).join("\n")}`).join("\n\n");

function spThreadsPane(a) {
  const v = a.threads, own = spOwn(a);
  if (!v) return a.threadsError ? `<div class="note error">${esc(a.threadsError)}</div><div>${spAgain()}</div>` : loadingNote(__("Reading the threads…"));
  if (!v.open) return `<div class="note">${__("The service does not show its threads.")} ${a.app.where === "container" && !a.view.opened ? `<button class="link" data-sp="open">${__("Open them and restart the service")}</button>` : __("Add <span class=\"mono\">threaddump</span> to its <span class=\"mono\">management.endpoints.web.exposure.include</span> setting.")}</div>${spFoot(a)}`;
  const count = (list) => Object.entries(SP_STATES).map(([id, name]) => [list.filter((t) => t.state === id).length, name]).filter(([n]) => n).map(([n, name]) => `${n} ${name}`).join(" · ");
  const groups = spGroups(v.list, own).map((g) => {
    if (g.list.length === 1) return spThread(a, g.list[0], own);
    const open = a.openPools && a.openPools[g.name], stuck = g.list.some((t) => t.state === "blocked");
    return `<button class="sp-row thread pool" data-sp-pool="${esc(g.name)}" aria-expanded="${!!open}"><span class="mono">${esc(g.name)} <small>× ${g.list.length}</small></span><span class="${stuck ? "bad" : "dim"} wide">${esc(count(g.list))}</span></button>${open ? `<div class="sp-in">${g.list.map((t) => spThread(a, t, own)).join("")}</div>` : ""}`;
  });
  return `${a.threadsError ? `<div class="note error">${esc(a.threadsError)}</div>` : ""}
  ${v.dead.map((ring) => `<div class="note error"><b>${__("Deadlock")}</b> ${esc(ring.join(" → "))} → ${esc(ring[0])}<br>${__("Each waits for a lock the next one holds. None of them goes on until the service starts again.")}</div>`).join("")}
  <div class="sp-find first"><span><b>${__("{0} threads", v.list.length)}</b> <span class="dim">${esc(count(v.list))}</span></span><span class="spacer"></span><span class="sp-meta">${a.threadsAt ? __("as of {0}", a.threadsAt.toLocaleTimeString(spLocale())) : ""}</span><button class="btn small ghost" data-sp="dump">${__("Copy all")}</button><button class="btn small" data-sp="threads">${__("Read again")}</button></div>
  <div class="sp-row thread head"><span>${__("Thread")}</span><span>${__("State")}</span><span>${__("Where it is")}</span></div>
  ${groups.join("")}
  <p class="dim">${__("What stays at the same place in several readings is slow or stuck there. A click shows its calls, the newest first.")}</p>
  ${spFoot(a)}`;
}

// The SQL pane reads the container's files: not of a service in the IDE, and also without an Actuator.
const spPane = (a) => SP.pane === "sql" && a.app.where !== "container" ? "overview" : SP.pane;
const spNav = (a, about) => `<div class="sp-nav">${Object.entries(SP_PANES).filter(([id]) => id !== "sql" || a.app.where === "container").map(([id, name]) => `<button data-sp-pane="${id}" ${id === spPane(a) ? 'class="on" aria-current="page"' : ""}>${name}</button>`).join("")}<span class="spacer"></span><span class="sp-meta">${esc([a.view.serves && __("Config server"), about].filter(Boolean).join(" · "))}</span></div>`;

function spReady(a) {
  const o = a.over || {}, java = /^(1\.)?(\d+)/.exec(o.java || "");
  const about = [a.app.version && `Spring Boot ${a.app.version}`, java && `Java ${java[2]}`, o.started > 0 && __("started in {0}", spTime(o.started))].filter(Boolean).join(" · ");
  return `${spNav(a, about)}
  ${{ levels: spLevelsPane, sql: (x) => springSQLPane(x), settings: spSettingsPane, threads: spThreadsPane }[spPane(a)]?.(a) ?? spOverviewPane(a)}`;
}

// --- what keeps it from being read -------------------------------------------------------------------

const SP_MAVEN = `<dependency>
  <groupId>org.springframework.boot</groupId>
  <artifactId>spring-boot-starter-actuator</artifactId>
</dependency>`;
const SP_GRADLE = `implementation("org.springframework.boot:spring-boot-starter-actuator")`;

const spCode = (text) => `<div class="sp-code"><pre class="selectable">${esc(text)}</pre><button class="btn small" data-sp-copy="${esc(text)}">${__("Copy")}</button></div>`;
const spAgain = () => `<button class="btn" data-sp="look">${__("Look again")}</button>`;
const spEmpty = (title, body) => `<div class="sp-empty"><h2>${title}</h2>${body}</div>`;

function spClosed(s, a) {
  const v = a.view;
  if (a.app.where === "ide") {
    const line = Object.entries(v.values || {}).map(([k, x]) => `${k}=${x}`).join("\n");
    return spEmpty(__("Its Actuator is not open yet"), `<p>${__("The service has Actuator, but shows only its health. Add this to the environment in your IDE's run configuration and start it again:")}</p>${spCode(line)}<div class="acts">${spAgain()}</div>`);
  }
  if (v.opened) return spEmpty(__("Its log levels stay closed"), `<p>${__("Rıhtım opened them, but the service's own settings turn them off. Look for <span class=\"mono\">management.endpoint.loggers</span> in its application.yml.")}</p><div class="acts">${spAgain()}<button class="btn" data-sp="shut">${__("Undo what Rıhtım opened")}</button></div>`);
  return spEmpty(__("Its Actuator is not open yet"), `<p>${__("The service has Actuator, but shows only its health. Rıhtım can open the rest to itself:")}</p>
    <ul><li>${__("The container is made again once, with a few variables added. Your files do not change.")}</li>
    <li>${__("No port is published and no route leads there. Passwords in the settings stay hidden.")}</li>
    <li>${__("The variables show on the Environment tab, and you can close it again from here.")}</li></ul>
    <div class="acts"><button class="btn primary" data-sp="open" ${busy(s.name) ? "disabled" : ""}>${__("Open and restart {0}", esc(s.name))}</button></div>`);
}

function spLoginForm() {
  return spEmpty(__("It asks for a login"), `<p>${__("The service's own security guards its Actuator. The login is kept only while Rıhtım is open, and written nowhere.")}</p>
    <form class="sp-login" id="sp-login"><input type="text" name="user" placeholder="${__("User name")}" autocomplete="off" spellcheck="false"><input type="password" name="password" placeholder="${__("Password")}" autocomplete="off"><button class="btn primary">${__("Sign in")}</button></form>`);
}

function spMissing(s, a) {
  const v = a.view;
  if (v.added) return spEmpty(__("The added Actuator does not answer"), `<p>${__("The container was made with it, but no Actuator answers. Its log may tell why.")}</p><div class="acts">${spAgain()}<button class="btn" data-sp="take" ${busy(s.name) ? "disabled" : ""}>${__("Take it away")}</button></div>`);
  if (v.canAdd) return spEmpty(__("This service has no Actuator"), `<p>${__("Spring Boot tells its state and changes its log levels through its Actuator library. Rıhtım can add it to the container, without a change in your project:")}</p>
    <ul><li>${__("The library of the same Spring Boot version is taken from this computer's Maven folder, else from Maven Central.")}</li>
    <li>${__("The container is made again once, and starts with it. If it does not start, it goes back to how it was.")}</li>
    <li>${__("No port is published and no route leads there. With a new image you add it again.")}</li></ul>
    <div class="acts"><button class="btn primary" data-sp="add" ${busy(s.name) ? "disabled" : ""}>${__("Add and restart {0}", esc(s.name))}</button></div>
    <details><summary>${__("Add it to the project instead")}</summary><h3>${"Maven"}</h3>${spCode(SP_MAVEN)}<h3>${"Gradle"}</h3>${spCode(SP_GRADLE)}</details>`);
  return spEmpty(__("No Actuator found"), `<p>${__("Spring Boot tells its state and changes its log levels through its Actuator library, and this service does not seem to have it. Add it to the project, then build the service again:")}</p>
    <h3>${"Maven"}</h3>${spCode(SP_MAVEN)}<h3>${"Gradle"}</h3>${spCode(SP_GRADLE)}<div class="acts">${spAgain()}</div>`);
}

function spHTML(s, a) {
  return spBody(s, a) + (typeof rqFoot === "function" ? rqFoot(a) : "");
}

function spBody(s, a) {
  if (!s || !a.app) return loadingNote();
  const v = a.view;
  if (a.error) return `<div class="note error">${esc(a.error)}</div><div>${spAgain()}</div>`;
  if (!v) return loadingNote(__("Reading the service…"));
  if (v.state === "ready") return spReady(a);
  if (v.where === "container" && ["closed", "login", "missing"].includes(v.state) && !spWaiting(a)) return `${spNav(a, a.app.version ? `Spring Boot ${a.app.version}` : "")}${SP.pane === "sql" ? springSQLPane(a) : spShut(s, a)}`;
  if (spWaiting(a)) return loadingNote(__("Waiting for the service to start…"));
  if (!v.where) return spEmpty(__("The service is not running"), `<p>${__("Its state and log levels can be read while it runs.")}</p>${v.added ? `<div class="acts"><button class="btn" data-sp="take" ${busy(s.name) ? "disabled" : ""}>${__("Take the added Actuator away")}</button></div>` : ""}`);
  if (v.state === "starting") return loadingNote(__("Waiting for the service to start…"));
  return spShut(s, a);
}

// Why its Actuator cannot be read, and what to do.
const spShut = (s, a) => a.view.state === "closed" ? spClosed(s, a) : a.view.state === "login" ? spLoginForm() : spMissing(s, a);

// --- changing ----------------------------------------------------------------------------------------

async function spChange(name, fn, ...args) {
  const root = SP.root, a = spOf(name);
  try {
    const v = await api()[fn](root, name, ...args);
    if (SP.root === root && a.view) Object.assign(a.view, v);
  } catch (e) {
    toast(__("Could not change it"), String(e), "error");
  }
  if (SP.root === root) spPaint(name);
}

async function spOpen(name, open, fn = "SpringOpen") {
  const a = spOf(name);
  if (await task(fn, SP.root, name, open) && open) {
    a.wait = Date.now() + 180000;
    spPaint(name);
  }
}

// spRestart does what makes the service's container again.
async function spRestart(name, fn, ...args) {
  const a = spOf(name);
  if (!await task(fn, SP.root, name, ...args)) return;
  Object.assign(a, { wait: Date.now() + 180000, edit: null });
  spPaint(name);
}

// --- from a log line ---------------------------------------------------------------------------------

// spNames are the loggers a log line's name may be. Spring Boot shortens a long one from its start
// (o.a.k.c.c.i.ConsumerCoordinator), and cuts off what still does not fit in 40 characters.
function spNames(text, loggers) {
  if (loggers.some((l) => l.name === text)) return [text];
  const want = text.split(".").reverse(), cut = text.length >= 39;
  return loggers.map((l) => l.name).filter((name) => {
    const have = name.split(".").reverse();
    if (have.length < want.length || (have.length > want.length && !cut && want.length > 1)) return false;
    return want.every((w, i) => w === have[i] || (i > 0 && w.length === 1 && have[i].startsWith(w)) || (cut && i === want.length - 1 && have[i].endsWith(w)));
  });
}

// The class names of the log can be clicked where the service is a Spring one.
function spMarkLog(name) {
  const box = $("#log");
  if (box) box.classList.toggle("sp-log", springTab(svc(name)));
}

function spPopOpen(name, text, at) {
  spPopClose();
  const el = document.createElement("div");
  el.className = "sp-pop";
  el.setAttribute("role", "dialog");
  document.body.append(el);
  SP.pop = { name, text, el, at, pkg: false, choice: "" };
  const a = spOf(name);
  spPopPaint();
  if (!a.view || a.view.state !== "ready") spLook(name);
}

function spPopClose() {
  if (SP.pop) SP.pop.el.remove();
  SP.pop = null;
}

function spPopHTML(p, a) {
  const head = `<b>${__("Log level")}</b>`, v = a.view;
  if (a.error) return `${head}<p>${esc(a.error)}</p>`;
  if (!v) return `${head}<p><span class="spinner"></span> ${__("Reading the log levels…")}</p>`;
  if (v.state !== "ready") return `${head}<p>${__("The service's log levels are not open to Rıhtım yet.")}</p><button class="btn small" data-sp="tab">${__("See why on the Spring tab")}</button>`;
  const names = spNames(p.text, v.loggers);
  if (!names.length) return `${head}<div class="mono">${esc(p.text)}</div><p>${__("The service does not list this name. Find its package on the Spring tab.")}</p><button class="btn small" data-sp="tab">${__("Open the Spring tab")}</button>`;
  const name = names.includes(p.choice) ? p.choice : names[0];
  const pkg = name.includes(".") ? name.slice(0, name.lastIndexOf(".")) : "";
  const of = p.pkg && pkg && v.loggers.some((l) => l.name === pkg) ? pkg : name;
  const l = v.loggers.find((x) => x.name === of), c = v.changes.find((x) => x.name === of);
  return `${head}${names.length > 1 ? `<select data-sp-choice>${names.slice(0, 30).map((n) => `<option ${n === name ? "selected" : ""}>${esc(n)}</option>`).join("")}</select>` : `<div class="mono l-logger">${esc(name)}</div>`}
    ${spLevels(of, l.level, !!c)}
    ${pkg && v.loggers.some((x) => x.name === pkg) ? `<label><input type="checkbox" data-sp-pkg ${p.pkg ? "checked" : ""}> ${__("The whole package:")} <span class="mono">${esc(pkg)}</span></label>` : ""}
    <p>${c ? `${esc(__("It was {0}.", c.from))} <button class="link" data-sp-undo="${esc(of)}">${__("Undo")}</button>` : __("Takes effect at once, the service does not restart.")}</p>`;
}

function spPopPaint() {
  const p = SP.pop;
  morphHTML(p.el, spPopHTML(p, spOf(p.name)));
  const w = p.el.offsetWidth, h = p.el.offsetHeight;
  p.el.style.left = `${Math.max(8, Math.min(p.at.left, innerWidth - w - 8))}px`;
  p.el.style.top = `${p.at.top - h - 6 > 8 ? p.at.top - h - 6 : Math.max(8, Math.min(p.at.bottom + 6, innerHeight - h - 8))}px`;
}

document.addEventListener("click", async (ev) => {
  const inPop = ev.target.closest(".sp-pop");
  if (SP.pop && !inPop) spPopClose();
  const logger = !inPop && ev.target.closest("#log.sp-log .l-logger");
  if (logger) {
    // Selecting text is no click.
    if (String(getSelection())) return;
    return spPopOpen(state.selected, logger.textContent.trim().replace(/^\((.*)\)$/, "$1"), logger.getBoundingClientRect());
  }
  if (!inPop && !ev.target.closest(".sp")) return;
  const name = inPop ? SP.pop.name : state.selected;
  const btn = ev.target.closest("button");
  if (!btn) return;
  const d = { ...btn.dataset }, a = spOf(name);
  if (d.spLevel) {
    if (btn.getAttribute("aria-pressed") !== "true") await spChange(name, "SpringLevel", d.spName, d.spLevel);
  } else if (d.spUndo) await spChange(name, "SpringLevel", d.spUndo, "");
  else if (d.spTopic) await spChange(name, "SpringTopic", d.spTopic, d.on === "1");
  else if (d.spCopy) {
    await api().CopyText(d.spCopy);
    toast(__("Copied"));
  } else if (d.spKeep) await spRestart(name, "SpringSave", JSON.parse(d.spKeep));
  else if (d.spDrop) await spRestart(name, "SpringSave", { [d.spDrop]: null });
  else if (d.spAllow) await spRestart(name, "SpringAllow", d.spAllow, d.on === "1");
  else if (d.spBack) await spSettings(name, "SpringSetting", d.spBack, "", true);
  else if (d.spReveal) {
    const key = a.key;
    try {
      const value = await api().SpringSecret(SP.root, name, d.spReveal);
      if (a.key === key) a.revealed[d.spReveal] = value;
    } catch (e) { toast(__("Could not read it"), String(e), "error"); }
    spPaint(name);
  } else if (d.spEdit) {
    const x = a.set.list.find((s) => s.key === d.spEdit) || { value: "" };
    a.edit = { key: d.spEdit, value: d.spEdit in a.revealed ? a.revealed[d.spEdit] : x.value };
    spPaint(name);
    $("#sp-value")?.focus();
  } else if (d.spThread || d.spPool) {
    const list = d.spThread ? "openThreads" : "openPools", id = d.spThread || d.spPool;
    a[list] = { ...a[list], [id]: !(a[list] && a[list][id]) };
    spPaint(name);
  } else if (d.sp === "threads") await spThreads(name);
  else if (d.sp === "dump") {
    await api().CopyText(spDump(a.threads.list));
    toast(__("Copied"));
  } else if (d.sp === "cancel") {
    a.edit = null;
    spPaint(name);
  } else if (d.spAll !== undefined) {
    a.setAll = d.spAll;
    spPaint(name);
  } else if (d.spPane) {
    SP.pane = d.spPane;
    spPaint(name);
  } else if (d.sp === "look") {
    Object.assign(a, { view: null, error: "", over: null, overError: "", set: null, setError: "", threads: null, threadsError: "", sql: null, sqlError: "" });
    spLook(name);
    spPaint(name);
  } else if (d.sp === "add" || d.sp === "take") await spOpen(name, d.sp === "add", "SpringAdd");
  else if (d.sp === "open" || d.sp === "shut") await spOpen(name, d.sp === "open");
  else if (d.sp === "tab") {
    spPopClose();
    SP.pane = "levels";
    $('#main .tabs [data-tab="spring"]')?.click();
  }
});

document.addEventListener("input", (ev) => {
  const a = spOf(state.selected);
  if (ev.target.id === "sp-value" && a.edit) a.edit.value = ev.target.value;
  if (ev.target.id === "sp-set-query") {
    a.setQuery = ev.target.value;
    spPaint(state.selected);
  }
  if (ev.target.id !== "sp-query") return;
  spOf(state.selected).query = ev.target.value;
  spPaint(state.selected);
});

document.addEventListener("change", (ev) => {
  if (!SP.pop || !ev.target.closest(".sp-pop")) return;
  if (ev.target.matches("[data-sp-pkg]")) SP.pop.pkg = ev.target.checked;
  if (ev.target.matches("[data-sp-choice]")) SP.pop.choice = ev.target.value;
  spPopPaint();
});

document.addEventListener("submit", async (ev) => {
  if (ev.target.id === "sp-edit") {
    ev.preventDefault();
    const name = state.selected, a = spOf(name), { key, value } = a.edit;
    if (ev.submitter && ev.submitter.name === "save") return spRestart(name, "SpringSave", { [key]: value });
    if (await spSettings(name, "SpringSetting", key, value, false)) {
      a.edit = null;
      spPaint(name);
    }
    return;
  }
  if (ev.target.id !== "sp-login") return;
  ev.preventDefault();
  const name = state.selected, a = spOf(name), f = ev.target.elements;
  try {
    await api().SpringLogin(SP.root, name, f.user.value, f.password.value);
  } catch (e) {
    return toast(__("Could not change it"), String(e), "error");
  }
  a.view = null;
  spPaint(name);
  await spLook(name);
  if (a.view && a.view.state === "login") toast(__("The service refused this login"), "", "error");
});

// Before the window's own Escape, which closes what is under it.
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || !SP.pop) return;
  ev.stopImmediatePropagation();
  spPopClose();
}, true);
