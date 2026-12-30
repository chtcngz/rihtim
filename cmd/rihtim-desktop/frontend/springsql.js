// The Spring tab's SQL pane: p6spy turned on in the container, and the classes whose queries are left out
// of the log by a setting of the project's own. Both are settings kept for the service (SpringSave), so
// they are gathered and the service starts again once. It needs no Actuator (App.SpringSQL).
"use strict";

const SQ_ON = "decorator.datasource.enabled";
// Spring Cloud gives changed settings to the connection pool too, which p6spy is wrapped around by then: that
// fails, and with it every change while the service runs. This keeps both out of it (measured: starter
// 1.12.1 with Spring Cloud 4.3.0).
const SQ_SAFE = "spring.cloud.refresh.never-refreshable";
const SQ_SAFE_VALUE = "com.zaxxer.hikari.HikariDataSource,com.github.gavlyukovskiy.boot.jdbc.decorator.DecoratedDataSource";
const SQ_KEPT = "rihtim.spring.sqlclasses.v1"; // by workspace: the name of the project's setting

const sqKept = () => { try { return JSON.parse(localStorage.getItem(SQ_KEPT) || "{}") || {}; } catch { return {}; } };
function sqKeep(root, key) {
  try { localStorage.setItem(SQ_KEPT, JSON.stringify({ ...sqKept(), [root]: key })); } catch { /* only for this run then */ }
}

const sqBase = (key) => key.replace(/\[\d+\]$/, "");
// Spring takes excludedClassPrefixes and excluded-class-prefixes for the same.
const sqIs = (x, key) => sqBase(x).replace(/[-_]/g, "").toLowerCase() === key.replace(/[-_]/g, "").toLowerCase();
const sqNames = (a) => [...new Set([...Object.keys((a.sql && a.sql.saved) || {}), ...((a.set && a.set.list) || []).map((x) => x.key), ...Object.keys((a.sql && a.sql.project) || {})].map(sqBase))];

// sqFind is the setting for what was typed: its name, or what stands before it (myapp.p6spy).
function sqFind(a, typed) {
  const names = sqNames(a), whole = names.find((n) => sqIs(n, typed));
  if (whole) return [whole];
  const plain = (n) => n.replace(/[-_]/g, "").toLowerCase(), under = names.filter((n) => plain(n).startsWith(plain(typed) + ".")), likely = under.filter(sqLikely);
  return likely.length ? likely : under;
}
// A setting that names classes whose queries are not logged, as far as its name tells. p6spy's and the
// starter's own exclude other things.
const sqLikely = (key) => /p6spy|sql/i.test(key) && /exclu|ignor|skip|hari[cç]/i.test(key) && !/^(decorator|spring|management|logging)\./.test(key);

// sqKey is the setting in use: the one written here, the one kept for the service, else one found in it.
function sqKey(a, root) {
  const ui = a.sqlUI || {};
  if (ui.key) return ui.key;
  return sqKept()[root] || sqNames(a).find(sqLikely) || "";
}

// sqListOf reads a list setting out of rows [key, value]: name with commas, which outranks the
// project's own name[0], name[1]….
function sqListOf(rows, key) {
  const all = rows.filter(([k]) => sqIs(k, key)), one = all.filter(([k]) => sqBase(k) === k), at = (k) => parseInt(k.slice(sqBase(k).length + 1), 10);
  const mine = one.length ? one : all.sort(([x], [y]) => at(x) - at(y));
  return mine.length ? mine.flatMap(([, v]) => String(v).split(",")).map((v) => v.trim()).filter(Boolean) : null;
}

// sqNow is how the service runs: p6spy on or not (null: not known), the prefixes left out, and how many of
// the project's own are hidden by Spring.
function sqNow(a, key) {
  const d = a.sql, ready = a.view && a.view.state === "ready";
  const topic = ready && a.view.topics.find((t) => t.id === "sql" && t.tool === "p6spy");
  // One that writes through the log has a logger once it is on.
  const on = d.on === "true" || !!topic ? true : d.on === "false" ? false : ready ? false : null;
  const settings = ((a.set && a.set.list) || []).filter((x) => key && sqIs(x.key, key));
  const saved = key ? sqListOf(Object.entries(d.saved), key) : null;
  const live = ((a.set && a.set.changes) || []).find((c) => c.key === key);
  // Where the Actuator tells no values, the project's own files do.
  const files = key ? sqListOf(Object.entries(d.project || {}), key) : null;
  const masked = settings.filter((x) => x.masked).length, hidden = live || saved || files ? 0 : masked;
  const told = a.set && a.set.open && !masked ? sqListOf(settings.map((x) => [x.key, x.value]), key) || [] : files;
  return { on, topic, saved: !!saved, hidden, files, found: settings.length > 0 || !!files, off: (live && sqListOf([[key, live.value]], key)) || saved || told || sqListOf(settings.filter((x) => !x.masked).map((x) => [x.key, x.value]), key) || [] };
}

const sqCovers = (off, name) => off.some((p) => name.startsWith(p));

// sqSwitch turns names (a class, or a package's classes with its prefix) on or off in the list.
function sqSwitch(off, classes, names, on, prefix = "") {
  if (!on) {
    const add = prefix ? [prefix] : names.filter((n) => !sqCovers(off, n));
    return [...off.filter((p) => !add.some((x) => p.startsWith(x))), ...add];
  }
  const cover = off.filter((p) => names.some((n) => n.startsWith(p)));
  // What else those prefixes left out stays so, by its own name; a class whose name another one's starts
  // with cannot be left out without it.
  const others = classes.filter((c) => sqCovers(cover, c) && !names.some((n) => n.startsWith(c)));
  return [...off.filter((p) => !cover.includes(p)), ...others];
}

const sqPackage = (name) => name.includes(".") ? name.slice(0, name.lastIndexOf(".")) : "";
function sqPackages(classes) {
  const out = new Map();
  for (const c of classes) out.set(sqPackage(c), [...(out.get(sqPackage(c)) || []), c]);
  return [...out].sort(([x], [y]) => x.localeCompare(y)).map(([name, list]) => ({ name, list }));
}

// Without p6spy the libraries' own logs have the queries, their values in lines of their own.
function sqLoggers(d) {
  const out = {};
  if (d.hibernate) Object.assign(out, { "org.hibernate.SQL": "DEBUG", [parseInt(d.hibernate, 10) < 6 ? "org.hibernate.type.descriptor.sql.BasicBinder" : "org.hibernate.orm.jdbc.bind"]: "TRACE" });
  if (d.jdbc) Object.assign(out, { "org.springframework.jdbc.core": "DEBUG", "org.springframework.jdbc.core.StatementCreatorUtils": "TRACE" });
  return Object.fromEntries(Object.entries(out).map(([name, level]) => [`logging.level.${name}`, level]));
}

// sqLogNow: these logs are on, off, or not known (null).
function sqLogNow(a) {
  const keys = Object.entries(sqLoggers(a.sql)), topic = a.view && a.view.state === "ready" && a.view.topics.find((t) => t.id === "sql");
  if (topic) return !!topic.on;
  return keys.every(([k, v]) => a.sql.saved[k] === v) ? true : null;
}

function sqLogValues(a) {
  const d = a.sqlUI.draft || {}, all = sqLoggers(a.sql), out = {};
  if (d.on === undefined || d.on === !!sqLogNow(a)) return out;
  for (const [k, v] of Object.entries(all)) {
    if (d.on) out[k] = v;
    else if (a.sql.saved[k] === v) out[k] = null;
  }
  // On by the project itself.
  if (!d.on && !Object.keys(out).length) for (const k of Object.keys(all)) out[k] = "INFO";
  return out;
}

const sqSame = (x, y) => x.length === y.length && x.every((v) => y.includes(v));

// sqValues is what to save for the draft; empty: nothing changed.
function sqValues(a, key) {
  if (!a.sql.p6spy) return sqLogValues(a);
  const now = sqNow(a, key), d = a.sqlUI.draft || {}, out = {};
  // What was turned on from here goes back to what the project says, and the other way round.
  if (d.on !== undefined && d.on !== !!now.on) out[SQ_ON] = SQ_ON in a.sql.saved && a.sql.saved[SQ_ON] !== String(d.on) ? null : String(d.on);
  if (SQ_ON in out && a.sql.cloud) {
    if (out[SQ_ON] !== "true") { if (a.sql.saved[SQ_SAFE] === SQ_SAFE_VALUE) out[SQ_SAFE] = null; } else if (!(SQ_SAFE in a.sql.saved) && !((a.set && a.set.list) || []).some((x) => sqBase(x.key) === SQ_SAFE)) out[SQ_SAFE] = SQ_SAFE_VALUE;
  }
  if (d.off && key && (d.own || !sqSame(d.off, now.off))) {
    for (const k of Object.keys(a.sql.saved)) if (sqIs(k, key)) out[k] = null;
    // The project's own list again, as its files have it.
    if (!d.own) out[key] = d.off.join(",");
  }
  return out;
}

async function sqLoad(name) {
  const a = spOf(name), root = SP.root, key = a.key;
  if (a.sqling) return;
  a.sqling = true;
  let data = null, error = "";
  try { data = await api().SpringSQL(root, name); } catch (e) { error = String(e); }
  a.sqling = false;
  if (SP.root !== root) return;
  if (a.key === key) {
    Object.assign(a, { sql: data, sqlError: error });
    if (a.sqlUI) a.sqlUI.draft = null;
  }
  spPaint(name);
}

const sqToggle = (attrs, on, label, mixed = false) => `<button class="sq-sw" role="switch" aria-checked="${mixed ? "mixed" : on}" aria-label="${esc(label)}" ${attrs}><i class="sp-sw ${on ? "on" : ""} ${mixed ? "some" : ""}"></i></button>`;

function sqKeyForm(a, key) {
  return `<p class="dim">${__("p6spy itself cannot leave out a class, but your project may have a setting for it. Write its name, or its beginning, as in application.yml:")}</p>
    <form class="sq-key" id="sq-key"><input type="text" id="sq-key-name" class="mono" value="${esc(a.sqlUI.typed ?? key)}" placeholder="myapp.p6spy" aria-label="${__("Name of the setting")}" autocomplete="off" spellcheck="false"><button class="btn small primary">${__("Use it")}</button>${key ? `<button type="button" class="btn small ghost" data-sq="keep-key">${__("Cancel")}</button>` : ""}</form>`;
}

// sqFrom tells where the list comes from, and gives the project's own back.
function sqFrom(a, key, now) {
  const own = now.files, draft = a.sqlUI.draft || {};
  if (now.saved && !draft.own) return `<p class="dim">${__("Your list takes the place of the project's own.")} <button class="link" data-sq="own">${own ? __("Use the project's own again ({0} off)", own.length) : __("Use the project's own again")}</button></p>`;
  return own && !now.saved ? `<p class="dim">${__("{0} already left out in the project's own files. What you change here is kept on this computer.", own.length)}</p>` : "";
}

function sqClasses(a, key, now, off) {
  const ui = a.sqlUI, all = a.sql.classes, q = (ui.query || "").trim(), low = q.toLowerCase();
  const packages = sqPackages(q ? all.filter((c) => c.toLowerCase().includes(low)) : all), rows = [];
  const own = packages.length ? packages.map((p) => p.name).reduce((x, y) => { while (x && !spUnder(y, x)) x = sqPackage(x); return x; }) : "";
  let left = SP_ROWS, more = 0;
  for (const p of packages) {
    const out = p.list.filter((c) => sqCovers(off, c)).length, open = q ? true : ui.open[p.name] ?? packages.length < 5;
    rows.push(`<div class="sp-row sq"><button class="sq-pkg mono" data-sq-open="${esc(p.name)}" aria-expanded="${open}" title="${esc(p.name)}">${esc(own && p.name !== own ? "…" + p.name.slice(own.length) : p.name || __("no package"))}</button><span class="dim">${out && out < p.list.length ? __("{0} of {1} off", out, p.list.length) : p.list.length === 1 ? __("1 class") : __("{0} classes", p.list.length)}</span>${sqToggle(`data-sq-pkg="${esc(p.name)}" data-on="${out ? "1" : ""}"`, !out, __("Queries of {0}", p.name), out > 0 && out < p.list.length)}</div>`);
    if (!open) continue;
    for (const c of p.list) {
      if (left-- <= 0) { more++; continue; }
      const on = !sqCovers(off, c);
      rows.push(`<div class="sp-row sq"><span class="mono in" title="${esc(c)}">${esc(c.slice(p.name ? p.name.length + 1 : 0))}</span><span></span>${sqToggle(`data-sq-class="${esc(c)}" data-on="${on ? "" : "1"}"`, on, __("Queries of {0}", c))}</div>`);
    }
  }
  // Written by hand: a library's class, or one the program does not have.
  const extra = off.filter((p) => !all.some((c) => c.startsWith(p)));
  const add = /^[\w$]+(\.[\w$]+)+\.?$/.test(q) && !all.some((c) => c.startsWith(q)) && !off.includes(q);
  return `<div class="sp-find"><h3>${__("Classes whose queries are logged")}</h3><span class="spacer"></span><input type="search" id="sq-query" value="${esc(ui.query || "")}" placeholder="${esc(__("Find a class ({0})", all.length))}"></div>
    <p class="dim">${__("Setting:")} <span class="mono">${esc(key)}</span> <button class="link" data-sq="key">${__("Change")}</button></p>
    ${now.hidden ? `<div class="note sp-note">${__("The project's own list has {0} entries, whose values Spring hides. What you save here takes their place.", now.hidden)} <button class="link" data-sp-pane="settings">${__("Show them on the Settings tab first")}</button></div>` : a.set && a.set.open && !now.found && !now.saved ? `<p class="dim">${__("The service does not have this setting now. If nothing changes after you save, check its name.")}</p>` : ""}
    ${sqFrom(a, key, now)}
    ${extra.map((p) => `<div class="sp-row sq"><span class="mono" title="${esc(p)}">${esc(p)}</span><span class="dim">${__("not in the program itself")}</span><button class="btn small" data-sq-drop="${esc(p)}">${__("Remove")}</button></div>`).join("")}
    ${add ? `<div class="sp-row sq"><span class="mono">${esc(q)}</span><span class="dim">${__("not in the program itself")}</span><button class="btn small" data-sq-add="${esc(q)}">${__("Leave it out")}</button></div>` : ""}
    ${rows.join("") || (add ? "" : `<p class="dim">${__("No class with this name.")}</p>`)}
    ${more ? `<p class="dim">${__("{0} more: write more of the name", more)}</p>` : ""}`;
}

const sqSaveBar = (a, off, live = false) => `<div class="sp-changed sq-save"><span>${__("Your changes are not in use yet.")}</span><span class="spacer"></span><button class="btn small ghost" data-sq="drop">${__("Discard")}</button>${live ? `<button class="btn small primary" data-sq="now">${__("Apply now")}</button>` : ""}<button class="btn small ${live ? "" : "primary"}" data-sq="save" ${off || (a.sql.canSave ? "" : "disabled")}>${__("Save and restart")}</button></div>`;
const sqNoSave = (d) => (d.canSave ? "" : `<div class="note">${__("The service has its own SPRING_APPLICATION_JSON, so nothing can be saved here.")}</div>`);

// The pane of a service without p6spy.
function sqLogsPane(a, off) {
  const d = a.sql, tools = [d.hibernate && `Hibernate ${d.hibernate}`, d.jdbc && "JdbcTemplate"].filter(Boolean).join(", ");
  const levels = `<button class="link" data-sp-pane="levels">${__("Log levels")}</button>`;
  if (!tools) return `<div class="note">${__("Neither p6spy, Hibernate nor Spring JDBC is in this service. If another library runs its queries, look for its logger here:")} ${levels}</div>`;
  const now = sqLogNow(a), on = (a.sqlUI.draft || {}).on ?? now;
  const about = on === null ? __("whether it is on is not known: the project decides") : on ? __("each query, its values in the lines after it") : __("off in this container");
  return `${Object.keys(sqLogValues(a)).length ? sqSaveBar(a, off) : ""}
  ${sqNoSave(d)}
  <div class="sp-top"><button class="sp-topic" role="switch" aria-checked="${!!on}" data-sq="on" ${d.canSave ? "" : "disabled"}><i class="sp-sw ${on ? "on" : ""}"></i><span><b>${__("SQL logs")}</b><small>${esc(about)} · ${esc(tools)}</small></span></button></div>
  <p class="dim">${__("Kept on this computer for this service, your files do not change. With the mouse on a query in Logs, you can run it in datacc.")}</p>
  <p class="dim">${__("p6spy is not in this service, so its libraries' own logs are used. They do not tell which class asked, so single classes cannot be left out.")}</p>
  <p class="dim">${__("For a short look without a restart:")} ${levels}</p>`;
}

function springSQLPane(a) {
  a.sqlUI = a.sqlUI || { open: {}, query: "", draft: null };
  const d = a.sql, ui = a.sqlUI, off = busy(state.selected) ? "disabled" : "";
  if (!d) return a.sqlError ? `<div class="note error">${esc(a.sqlError)}</div><div>${spAgain()}</div>` : loadingNote(__("Reading the service's classes…"));
  if (!d.p6spy) return sqLogsPane(a, off);
  const key = sqKey(a, SP.root), now = sqNow(a, key), draft = ui.draft || {};
  const on = draft.on ?? now.on, list = draft.off || now.off, values = Object.keys(sqValues(a, key)), changed = values.length > 0;
  // Spring Cloud gives the running service its new list, if that is allowed (the Settings tab).
  const live = a.set && a.set.live && !values.includes(SQ_ON) && !draft.own;
  const about = on === null ? __("whether it is on is not known: the project decides") : on ? __("each query, with its values") : __("off in this container");
  return `${changed ? sqSaveBar(a, off, live) : ""}
  ${sqNoSave(d)}
  ${d.starter ? `<div class="sp-top"><button class="sp-topic" role="switch" aria-checked="${!!on}" data-sq="on" ${d.canSave ? "" : "disabled"}><i class="sp-sw ${on ? "on" : ""}"></i><span><b>${__("SQL logs")}</b><small>${esc(about)} · p6spy ${esc(d.p6spy)}</small></span></button></div>
  <p class="dim">${__("Kept on this computer for this service, your files do not change. With the mouse on a query in Logs, you can run it in datacc.")}</p>`
    : `<div class="note">${__("p6spy {0} is in this service without its Spring Boot starter: the project itself turns it on and off.", esc(d.p6spy))}</div>`}
  ${now.on && now.topic && !now.topic.on ? `<div class="note">${__("p6spy is on, but the level of its logger keeps it silent.")} <button class="link" data-sp-topic="sql" data-on="1">${__("Let it write")}</button></div>` : ""}
  ${key && !ui.asking ? sqClasses(a, key, now, list) : `<div class="sp-find"><h3>${__("Classes whose queries are logged")}</h3></div>${sqKeyForm(a, key)}`}`;
}

document.addEventListener("click", async (ev) => {
  const btn = ev.target.closest(".sp button");
  if (!btn || btn.disabled) return;
  const name = state.selected, a = spOf(name), ui = a.sqlUI, d = { ...btn.dataset };
  if (!ui || !a.sql || !Object.keys(d).some((k) => /^sq/.test(k))) return;
  const key = sqKey(a, SP.root), now = sqNow(a, key), off = (ui.draft && ui.draft.off) || now.off;
  const list = (next) => { ui.draft = { ...ui.draft, off: next, own: false }; };
  if (d.sq === "on") ui.draft = { ...ui.draft, on: !((ui.draft && ui.draft.on) ?? (a.sql.p6spy ? now.on : sqLogNow(a))) };
  else if (d.sq === "drop") ui.draft = null;
  else if (d.sq === "own") ui.draft = { ...ui.draft, off: now.files || [], own: true };
  else if (d.sq === "key") ui.asking = true;
  else if (d.sq === "keep-key") Object.assign(ui, { asking: false, typed: undefined });
  else if (d.sq === "save") {
    const values = sqValues(a, key), root = SP.root;
    if (key && key in values) sqKeep(root, key);
    if (await task("SpringSave", root, name, values) && a.view && a.view.state === "ready") a.wait = Date.now() + 180000;
  } else if (d.sq === "now") {
    sqKeep(SP.root, key);
    if (await spSettings(name, "SpringSetting", key, off.join(","), false)) ui.draft = null;
  } else if (d.sqOpen !== undefined) ui.open[d.sqOpen] = btn.getAttribute("aria-expanded") !== "true";
  else if (d.sqClass) list(sqSwitch(off, a.sql.classes, [d.sqClass], d.on === "1"));
  else if (d.sqPkg !== undefined) list(sqSwitch(off, a.sql.classes, a.sql.classes.filter((c) => sqPackage(c) === d.sqPkg), d.on === "1", d.sqPkg && d.sqPkg + "."));
  else if (d.sqDrop) list(off.filter((p) => p !== d.sqDrop));
  else if (d.sqAdd) { list([...off, d.sqAdd]); ui.query = ""; }
  spPaint(name);
});

document.addEventListener("input", (ev) => {
  const ui = spOf(state.selected).sqlUI;
  if (!ui) return;
  if (ev.target.id === "sq-key-name") ui.typed = ev.target.value;
  if (ev.target.id !== "sq-query") return;
  ui.query = ev.target.value;
  spPaint(state.selected);
});

document.addEventListener("submit", (ev) => {
  if (ev.target.id !== "sq-key") return;
  ev.preventDefault();
  const a = spOf(state.selected), typed = sqBase((a.sqlUI.typed ?? $("#sq-key-name").value).trim().replace(/[:.]$/, "")), found = sqFind(a, typed);
  if (found.length > 1) return toast(__("Several settings start so: write the whole name"), found.slice(0, 5).join(", "), "error");
  const key = found[0] || typed;
  if (!/^[A-Za-z][\w-]*(\.[\w-]+)+$/.test(key)) return toast(__("Write the whole name of the setting"), "myapp.p6spy.excluded-class-prefixes", "error");
  Object.assign(a.sqlUI, { key, asking: false, typed: undefined, draft: a.sqlUI.draft && { on: a.sqlUI.draft.on } });
  sqKeep(SP.root, key);
  spPaint(state.selected);
});
