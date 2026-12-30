// The Switch tab: how a service runs on the developer's machine. Its fields are the service's entry of
// rihtim.yaml (local_port, switch, host_env) with what was set here over it: saving keeps that in
// Rıhtım's own settings and writes no file of the workspace. A change of rihtim.yaml (the YAML tab,
// Configuration, an editor) shows here; a running stack takes either.

const SW = { service: null, data: null, file: "", draft: null, stale: false, error: "", saving: false,
  // What is shown of it: the filter and search of the variables, the secret values opened, the rows of a
  // shared address opened to be written by hand (by row), the steps.
  filter: "all", query: "", shown: new Set(), open: new Set(), steps: null };

function swFromData(d) {
  return {
    localPort: d.localPort ? String(d.localPort) : "",
    switch: !!d.switch,
    // host_env, as rows: the container's variables (empty: its value is used), then the others.
    env: (d.env || []).map((e) => ({ key: e.key, value: e.inHost ? e.host : "", inDocker: e.inDocker, docker: e.docker, suggest: e.suggest })),
  };
}

function swInput() {
  const d = SW.draft;
  return {
    // Without a port there is nothing to switch.
    switch: d.switch && swPort() > 0,
    localPort: parseInt(d.localPort, 10) || 0,
    env: d.env.filter((e) => e.key.trim() && (e.value !== "" || !e.inDocker)).map((e) => ({ key: e.key.trim(), value: e.value })),
    stamp: SW.data.stamp,
  };
}

function swDirty() {
  return !!SW.data && JSON.stringify(swInput()) !== JSON.stringify({ ...swInputOf(swFromData(SW.data)), stamp: SW.data.stamp });
}

function swInputOf(draft) {
  const keep = SW.draft;
  SW.draft = draft;
  const out = swInput();
  SW.draft = keep;
  return out;
}

async function loadSwitch(name) {
  const epoch = workspaceEpoch;
  const d = await api().LocalRun(name);
  // Writes the .env file too, which the steps name.
  const file = await api().HostEnv(name).then((h) => h.file, () => "");
  if (epoch !== workspaceEpoch || state.selected !== name) return;
  if (SW.service !== name) Object.assign(SW, { filter: "all", query: "", steps: null });
  Object.assign(SW, { service: name, data: d, file, draft: swFromData(d), stale: false, error: "", shown: new Set(), open: new Set() });
}

// The port the service has now: the one given, else the default.
function swPort() {
  return parseInt(SW.draft.localPort, 10) || (SW.draft.localPort === "" ? SW.data.defaultPort : 0) || 0;
}

// Why the port given will not do, "" if it will.
function swPortProblem() {
  const d = SW.data, raw = SW.draft.localPort.trim();
  if (raw === "") return "";
  const p = parseInt(raw, 10);
  if (!(p > 0 && p < 65536) || String(p) !== raw) return __("Not a port.");
  if (d.taken[p]) return `${__("{0} has it as its local port.", d.taken[p])}`;
  if (d.published[p] && d.published[p] !== d.service) return `${__("{0} publishes it: Docker holds it on this machine.", d.published[p])}`;
  if (d.published[p] === d.service) return `${__("{0} publishes it itself: its container holds it, your process could not take it.", d.service)}`;
  return "";
}

// What a row of the environment is on this machine: "own" (Docker has no such variable), "mine" (another
// value than it would have), "auto" (Rıhtım gives it one), "same" (its container's).
function swKind(e) {
  if (!e.inDocker) return "own";
  const auto = SW.data.auto && e.suggest;
  if (e.value !== "" && e.value !== (auto ? e.suggest : e.docker)) return "mine";
  return auto ? "auto" : "same";
}

const SW_SECRET = /pass|pwd|secret|token|credential|private|api_?key|(^|_)key(_|$)/i;

// A value not to be read over a shoulder: hidden until asked for. An address is none, unless it has a login in it.
function swSecret(e) {
  return SW_SECRET.test(e.key) && !/^https?:\/\/[^@]*$/.test(e.value || e.docker || "");
}

const SW_ADDRESS = /^(https?:\/\/[^\/?#\s@,]+)([^\s,]*)$/;

// The addresses that begin more than one of the container's values (https://firma.com of
// https://firma.com/api/user), the most used first: rows, those variables, each with what follows the
// address (rest); now, what this machine has in its place ("": the same); linked, whether the row has it
// too, or a value of its own, which a change of the address leaves alone.
function swBases(env) {
  const by = new Map();
  env.forEach((e, i) => {
    const m = e.inDocker && !e.suggest && SW_ADDRESS.exec(e.docker || "");
    if (!m) return;
    if (!by.has(m[1])) by.set(m[1], []);
    by.get(m[1]).push({ i, e, rest: m[2] });
  });
  return [...by].filter(([, rows]) => rows.length > 1).sort((a, b) => b[1].length - a[1].length).map(([base, rows]) => {
    const used = new Map();
    for (const { e, rest } of rows) {
      const v = e.value === e.docker ? "" : e.value;
      const at = v === "" ? "" : v.endsWith(rest) ? v.slice(0, v.length - rest.length) : null;
      if (at !== null && (at === "" || SW_ADDRESS.test(at))) used.set(at, (used.get(at) || 0) + 1);
    }
    const now = [...used].sort((a, b) => b[1] - a[1])[0]?.[0] || "";
    for (const r of rows) r.linked = now === "" ? r.e.value === "" || r.e.value === r.e.docker : r.e.value === now + r.rest;
    return { base, now, rows };
  });
}

// swSetBase gives the variables of a shared address another one; those with a value of their own keep it.
function swSetBase(env, base, to) {
  const b = swBases(env).find((x) => x.base === base);
  if (!b) return;
  to = to.trim().replace(/\/+$/, "");
  if (to && !/^https?:\/\//.test(to)) to = "http://" + to;
  if (to === base) to = "";
  for (const r of b.rows) if (r.linked) r.e.value = to && to + r.rest;
}

// swBackToFile puts what rihtim.yaml says into the draft.
function swBackToFile(file) {
  const said = new Map((file.env || []).map((e) => [e.key, e.value]));
  const env = (SW.data.env || []).filter((e) => e.inDocker).map((e) => ({ key: e.key, value: said.get(e.key) ?? "", inDocker: true, docker: e.docker, suggest: e.suggest }));
  const there = new Set(env.map((e) => e.key));
  for (const [key, value] of said) if (!there.has(key)) env.push({ key, value, inDocker: false, docker: "" });
  SW.draft = { localPort: file.localPort ? String(file.localPort) : "", switch: !!file.switch, env };
}

// How many things of the draft are not saved yet.
function swChanges() {
  const old = swInputOf(swFromData(SW.data)), now = swInput();
  const a = new Map(old.env.map((e) => [e.key, e.value])), b = new Map(now.env.map((e) => [e.key, e.value]));
  const keys = [...new Set([...a.keys(), ...b.keys()])].filter((k) => a.get(k) !== b.get(k));
  // A row added and not named yet.
  const unnamed = SW.draft.env.filter((e) => !e.inDocker && !e.key.trim()).length;
  return keys.length + unnamed + (old.switch !== now.switch) + (old.localPort !== now.localPort);
}

// What rihtim cannot set by itself and the draft has not settled.
function swNeeds(listening) {
  const given = new Set(SW.draft.env.filter((e) => e.value !== "").map((e) => e.key.trim()));
  // A process that listens on the port has it right.
  return (SW.data.needs || []).filter((n) => n.key ? !given.has(n.key) : !listening);
}

function swNeedText(n) {
  const key = `<code>${esc(n.key)}</code>`;
  switch (n.kind) {
    case "port": return __("Make it listen on port <b>{0}</b>: that is not its container's port. Spring Boot: <code>SERVER_PORT={0}</code>, Vite: <code>--port {0}</code>.", esc(n.value));
    case "host": return __("{0} names {1} without its port, and here it answers on <b>{2}</b>: give your program that port too.", key, esc(n.service), esc(n.address));
    case "closed": return __("{0} names {1}, which this machine does not reach (host_port: 0). Enter an address it can use.", key, esc(n.service));
    case "kafka": return __("{0}: {1} sends its clients on to <code>{2}</code>, a name only containers know, so your process will not connect. Give the broker a listener that advertises localhost.", key, esc(n.service), esc(n.address));
  }
  return key;
}

function swNeedsHTML(s) {
  const needs = swNeeds(s.listening);
  if (!needs.length) return "";
  return `<div class="note warn sw-needs"><b>${__("You have to enter or check these yourself:")}</b><ul>${needs.map((n) => `<li>${swNeedText(n)}</li>`).join("")}</ul></div>`;
}

// What to do to run the service on this machine, in order.
function swSteps(port) {
  const f = SW.draft, d = SW.data;
  return `<ol class="sw-steps">
      <li>${f.switch
        ? __("The switch is on: its container stops by itself while your process runs, and comes back when it ends.")
        : `${__("Turn the switch on, so that its container stops meanwhile. With it off both run, and share a Kafka consumer's or a scheduled job's work.")} <button class="btn small-btn" data-sw="on">${__("Turn on")}</button>`}</li>
      <li>${f.env.length
        ? `${__("Press <b>IntelliJ</b> above and paste into the run configuration's <b>Environment variables</b>. Every variable is copied, not only those that differ.")}
          ${SW.file ? __("VS Code and EnvFile read them from <span class=\"mono selectable\">{0}</span>.", esc(SW.file)) : ""}`
        : __("It needs no environment variables.")}</li>
      <li>${__("Start it, or debug it, on port <b>{0}</b>. A breakpoint may wait as long as you like.", port)}
        ${d.host ? `<div class="sw-host">${__("A Vite dev server refuses a name it does not know (\"Blocked request\"). Put this in vite.config: {0}", `<code class="selectable">server: { host: true, allowedHosts: ["${esc(d.host)}"] }</code>`)}</div>` : ""}</li>
    </ol>`;
}

// The buttons that copy an environment of n variables, on the Switch and the Environment tab: attr is
// their data attribute; with changes not saved yet, unsaved: they are saved first.
function envCopyHTML(n, attr, { unsaved = false, off = "" } = {}) {
  const no = off ? `disabled title="${off}"` : "";
  return `<span class="env-copy">${IC.copy}<span class="env-copy-clean ${unsaved ? "hidden" : ""}">${__("Copy all variables ({0}):", `<b>${n}</b>`)}</span><span class="env-copy-dirty ${unsaved ? "" : "hidden"}">${__("Save, then copy all ({0}):", `<b>${n}</b>`)}</span>
      <button class="btn" ${attr}="intellij" ${no || `title="${__("Paste into IntelliJ's run configuration: Environment variables")}"`}>IntelliJ</button>
      <button class="btn" ${attr}="dotenv" ${no || `title="${__("As KEY=value lines.")}"`}>.env</button></span>`;
}

// copyEnv copies the environment read from the backend, and says how much of it.
async function copyEnv(host, how) {
  await api().CopyText(how === "intellij" ? host.intellij : host.dotenv);
  toast(__("Variables copied: {0}", (host.vars || []).length), how === "intellij" ? __("Paste it into the run configuration's Environment variables.") : __("As KEY=value lines."));
}

// A process that listens on localhost only: Docker, and so the gateway, does not get to it.
function swUnreached(s) {
  if (!s.unreachable) return "";
  return `<div class="note warn">${__("Something listens on port <b>{0}</b> of this computer, but Docker cannot reach it, so the container goes on running. It listens on localhost only: make it listen on every address (0.0.0.0).", s.localPort)}
    <div style="margin:6px 0">${__("Vite: <code>npm run dev -- --host</code>. Node.js: <code>listen({0}, \"0.0.0.0\")</code>. Spring Boot: take out <code>server.address</code>.", s.localPort)}</div>
    ${__("If it already does, a firewall on this computer is in between.")}</div>`;
}

async function renderSwitch(body, s) {
  const kept = SW.service !== s.name && keptTake("switch", s.name);
  if (kept) {
    Object.assign(SW, { service: s.name, data: kept.data, file: kept.file, draft: swFromData(kept.data), stale: false, error: "", shown: new Set(), open: new Set(), filter: "all", query: "", steps: null });
    keptSwitchAgain(s.name);
  }
  if (SW.service !== s.name) {
    body.innerHTML = `<div class="scroll">${loadingNote(__("Loading…"))}</div>`;
    try { await loadSwitch(s.name); } catch (e) { body.innerHTML = `<div class="scroll"><div class="note error">${esc(e)}</div></div>`; return; }
    if (!body.isConnected || state.selected !== s.name || state.tab !== "switch") return;
  }
  body.innerHTML = `<div class="scroll" id="sw">${switchHTML(s)}</div>`;
}

function paintSwitch() {
  const el = $("#sw"), s = svc(state.selected);
  if (!el || !s) return;
  // The field written in stays the one written in.
  const at = el.contains(document.activeElement) ? document.activeElement : null;
  const attr = at && (at.id ? "id" : ["data-sw-env", "data-sw-key", "data-sw-base"].find((a) => at.hasAttribute(a)));
  const key = attr && at.getAttribute(attr), caret = attr && at.type !== "checkbox" ? at.selectionStart : null;
  el.innerHTML = switchHTML(s);
  if (!attr) return;
  const now = el.querySelector(`[${attr}="${CSS.escape(key)}"]`);
  if (!now) return;
  now.focus({ preventScroll: true });
  if (caret !== null) now.setSelectionRange(caret, caret);
}

// After a field is left: once the mouse is up and the focus has moved, else the button being pressed
// would be another one by then and its click lost.
let swMouseDown = false, swPaintWaits = false;
function paintSwitchSoon() {
  if (swMouseDown) swPaintWaits = true;
  else setTimeout(paintSwitch);
}
document.addEventListener("pointerdown", () => { swMouseDown = true; }, true);
for (const up of ["pointerup", "pointercancel"]) document.addEventListener(up, () => {
  swMouseDown = false;
  if (swPaintWaits) { swPaintWaits = false; setTimeout(paintSwitch); }
}, true);

// The line that says what happens now, or what to do first.
function swWhere(s, port, problem) {
  const d = SW.data, f = SW.draft;
  if (problem) return `<div class="note warn">${__("Port {0} will not do: {1}", esc(f.localPort), esc(problem))}</div>`;
  if (s.unreachable) return "";
  const line = (text, cls = "") => `<div class="sw-now ${cls}"><span class="sw-dot"></span><span>${text}</span></div>`;
  if (s.where === "host") return line(__("Running on your machine, on port <b>{0}</b>: {1}.", s.localPort, d.route
    ? (d.switch ? __("the gateway sends <b>{0}</b> to it and its container is stopped", esc(d.route)) : __("the gateway sends <b>{0}</b> to it; its container runs too", esc(d.route)))
    : (d.switch ? __("the gateway prefers it and its container is stopped") : __("the gateway prefers it; its container runs too"))), "on");
  if (!port) return `<div class="note warn">${__("{0} has no port on your machine yet: {1}.", esc(s.label), esc(d.noDefault || __("give the port your process listens on")))} ${__("A UI's dev server: Vite 5173, Angular 4200, Next.js 3000.")}</div>`;
  const steps = SW.steps ?? !!d.host;
  return line(`${__("Start {0} from your IDE on port <b>{1}</b>: within 2 seconds {2}. Stop it, and it goes back to the container.", esc(s.label), port, d.route
    ? (f.switch ? __("the gateway sends <b>{0}</b> to it and its container stops", esc(d.route)) : __("the gateway sends <b>{0}</b> to it", esc(d.route)))
    : (f.switch ? __("the gateway prefers it and its container stops") : __("the gateway prefers it")))} <button class="link small" data-sw="steps">${steps ? __("Hide the steps") : __("Show the steps")}</button>`)
    + (steps ? swSteps(port) : "");
}

function swBasesHTML(bases) {
  if (!bases.length) return "";
  return `<h2>${__("Shared addresses <span class=\"hint\">Change it once: every variable that begins with it changes too.</span>")}</h2>
    ${bases.map((b) => {
      const n = b.rows.filter((r) => r.linked).length;
      return `<div class="sw-base"><span class="from ${b.now ? "old" : ""}" title="${__("In Docker")}">${esc(b.base)}</span><span class="dim">→</span>
        <input type="text" data-sw-base="${esc(b.base)}" value="${esc(b.now)}" spellcheck="false" aria-label="${__("On your machine")}" placeholder="${__("same as in Docker; e.g. {0}", "http://localhost:8080")}">
        ${b.now ? `<button class="icon-btn" data-sw-base-reset="${esc(b.base)}" title="${__("Back to the address in Docker")}">${IC.restore}</button>` : ""}
        <span class="small dim" ${n < b.rows.length ? `title="${__("The others have a value of their own, which stays.")}"` : ""}>${n < b.rows.length ? __("{0} of {1} variables", n, b.rows.length) : __("{0} variables", n)}</span></div>`;
    }).join("")}`;
}

function swRowMatches(e) {
  const q = SW.query.trim().toLowerCase();
  if (SW.filter !== "all" && swKind(e) !== SW.filter) return false;
  return !q || (swSecret(e) ? e.key : `${e.key} ${e.docker || ""} ${e.value} ${SW.data.auto && e.suggest || ""}`).toLowerCase().includes(q);
}

function swRowHTML(e, i, link) {
  const d = SW.data, kind = swKind(e), secret = swSecret(e), hide = secret && !SW.shown.has(i);
  const rest = link && link.rest;
  const docker = !e.inDocker ? `<span class="dim">${__("not in Docker")}</span>` : rest ? `<span class="dim">…</span>${esc(rest)}` : hide && e.docker ? "••••••••" : esc(e.docker);
  // The shared address gives it its value: opened with a click, to write another.
  const shared = rest && link.now && !SW.open.has(i);
  const empty = kind === "auto" || d.auto && e.suggest ? e.suggest : e.inDocker ? __("same as in Docker") : __("value");
  const value = shared
    ? `<button class="sw-shared" data-sw-open="${i}" title="${esc(e.value)}"><span class="dim">…</span>${esc(rest)} <i>${__("shared address")}</i></button>`
    : `<input type="text" data-sw-env="${i}" value="${esc(e.value)}" class="${hide && e.value ? "sw-masked" : ""}" spellcheck="false" placeholder="${esc(empty)}" title="${hide ? "" : esc(e.value || (d.auto && e.suggest) || "")}">`;
  const suggest = !d.auto && e.inDocker && e.suggest && e.value !== e.suggest;
  return `<tr class="k-${kind}" data-sw-row="${i}" ${swRowMatches(e) ? "" : "hidden"}>
      <td class="key" title="${esc(e.key)}">${e.inDocker ? esc(e.key) : `<input type="text" data-sw-key="${i}" value="${esc(e.key)}" spellcheck="false" placeholder="${__("NAME")}">`}${kind === "auto" ? `<span class="sw-tag" title="${__("set by Rıhtım")}">Rıhtım</span>` : ""}</td>
      <td class="docker" title="${hide ? "" : esc(e.docker || "")}">${docker}</td>
      <td class="val">${value}${suggest ? `<button class="link small" data-sw-suggest="${i}" title="${__("Another service, on localhost and the port your machine reaches it on")}">${esc(e.suggest)}</button>` : ""}</td>
      <td class="acts">${secret && (e.value || e.docker) ? `<button class="icon-btn" data-sw-show="${i}" title="${hide ? __("Show the value") : __("Hide the value")}">${hide ? SW_EYE : SW_EYE_OFF}</button>` : ""}${!e.inDocker
        ? `<button class="icon-btn danger" data-sw-remove="${i}" title="${__("Take it out")}">${IC.trash}</button>`
        : kind === "mine" && !shared ? `<button class="icon-btn" data-sw-reset="${i}" title="${d.auto && e.suggest ? __("Back to the value Rıhtım sets") : __("Back to the value in Docker")}">${IC.restore}</button>` : ""}</td>
    </tr>`;
}

const SW_EYE = `<svg class="ic" viewBox="0 0 16 16"><path d="M1.8 8S4 3.8 8 3.8 14.2 8 14.2 8 12 12.2 8 12.2 1.8 8 1.8 8z" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/><circle cx="8" cy="8" r="1.8" fill="none" stroke="currentColor" stroke-width="1.4"/></svg>`;
const SW_EYE_OFF = SW_EYE.replace("</svg>", `<path d="M3 13L13 3" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/></svg>`);

function swEnvHTML(bases) {
  const env = SW.draft.env, d = SW.data;
  const link = new Map(bases.flatMap((b) => b.rows.filter((r) => r.linked).map((r) => [r.i, { now: b.now, rest: r.rest }])));
  const count = { all: env.length, mine: 0, auto: 0, own: 0, same: 0 };
  for (const e of env) count[swKind(e)]++;
  if (!count[SW.filter]) SW.filter = "all";
  const chip = (id, text) => id === "all" || count[id] ? `<button class="chip ${SW.filter === id ? "on" : ""}" data-sw-filter="${id}">${text} <span class="chip-count">${count[id]}</span></button>` : "";
  const suggestions = d.auto ? 0 : env.filter((e) => e.inDocker && e.suggest && e.value !== e.suggest).length;
  return `<h2>${__("Environment variables <span class=\"hint\">Left empty, a variable has its value in Docker.</span>")}</h2>
    ${env.length ? `<div class="sw-tools"><input type="search" id="sw-q" value="${esc(SW.query)}" placeholder="${__("Search a variable or a value")}" spellcheck="false">
      ${chip("all", __("All"))}${chip("mine", __("Changed by you"))}${chip("auto", __("Set by Rıhtım"))}${chip("own", __("Only on your machine"))}
      ${suggestions ? `<button class="btn small-btn" data-sw="suggest-all">${__("Use localhost for the {0} that name another service", suggestions)}</button>` : ""}</div>
    <table class="env sw-env">
      <tr><th>${__("Variable")}</th><th>${__("In Docker")}</th><th>${__("On your machine")}</th><th></th></tr>
      ${env.map((e, i) => swRowHTML(e, i, link.get(i))).join("")}
      <tr id="sw-none" ${env.some(swRowMatches) ? "hidden" : ""}><td colspan="4" class="dim">${__("No variable matches.")}</td></tr>
    </table>` : `<div class="small dim">${__("It needs no environment variables.")}</div>`}
    <button class="link small sw-add" data-sw="add">${__("＋ a variable only your machine has")}</button>`;
}

function switchHTML(s) {
  const d = SW.data, f = SW.draft;
  const port = swPort(), problem = swPortProblem(), dirty = swDirty(), changes = swChanges(), bases = swBases(f.env);
  const reach = (d.reach || []).map((r) => `<tr>
      <td class="key">${esc(r.service)}:${r.port}</td>
      <td>${r.hostPort ? `<b>localhost:${r.hostPort}</b>` : `<span class="warn-text">${__("not reachable")}</span>`}</td>
      <td class="small dim">${!r.hostPort ? `${__("host_port: 0 on {0} keeps it in Docker", esc(r.service))}`
        : r.published ? __("published by the compose file")
        : __("published on 127.0.0.1 by Rıhtım")}</td>
      <td class="small dim" title="${esc(r.keys.join(", "))}">${esc(r.keys.join(", "))}</td>
    </tr>`).join("");
  const portHint = d.defaultPort ? __("Empty: {0}, its port in the container.", d.defaultPort) : d.noDefault || "";
  const switchHint = f.switch
    ? __("Its container stops once your process is up, and starts again 20 seconds after it stops. For a Kafka consumer, scheduled jobs, an outbox relay: two copies would share the work.")
    : __("Off: its container keeps running beside your process; the gateway prefers yours. Other services calling it by its container name still reach the container.");
  return `
    <div class="sw-bar">
      <label class="sw-toggle" title="${esc(switchHint)}"><input type="checkbox" id="sw-switch" ${f.switch ? "checked" : ""} ${port ? "" : "disabled"}><i></i>${__("Stop its container while it runs on my machine")}</label>
      <label class="sw-portbox" title="${esc(portHint)}">${__("Port")} <input type="text" inputmode="numeric" id="sw-port" class="sw-port ${problem ? "bad" : ""}" value="${esc(f.localPort)}" placeholder="${d.defaultPort || __("none")}" spellcheck="false"></label>
      <span class="spacer"></span>
      ${f.env.length ? envCopyHTML(f.env.length, "data-sw-copy", { unsaved: dirty, off: problem ? __("The port has to be put right first") : SW.saving ? __("Saving…") : "" }) : ""}
    </div>
    ${SW.stale ? `<div class="note warn">${__("rihtim.yaml changed meanwhile (the YAML tab, Configuration or an editor).")} <button class="link" data-sw="reload">${__("Load it")}</button> ${__("(your changes here go) or save over it.")}</div>` : ""}
    ${d.file ? `<div class="small dim sw-own">${__("Set here, in Rıhtım's own settings; rihtim.yaml is not changed.")} <button class="link small" data-sw="file">${__("Back to what rihtim.yaml says")}</button></div>` : ""}
    ${swUnreached(s)}
    ${swWhere(s, port, problem)}
    ${swNeedsHTML(s)}
    ${swBasesHTML(bases)}
    ${swEnvHTML(bases)}
    ${reach ? `<h2>${__("Services it calls <span class=\"hint\">Your machine cannot resolve container names: it reaches them on localhost, on these ports.</span>")}</h2>
    <table class="env sw-reach">
      <tr><th>${__("In Docker")}</th><th>${__("From your machine")}</th><th></th><th>${__("Named in")}</th></tr>
      ${reach}
    </table>` : ""}
    ${SW.error ? `<div class="note error" style="margin-top:14px">${esc(SW.error)}</div>` : ""}
    <div class="sw-save ${dirty || changes ? "" : "hidden"}"><span class="sw-dot"></span><b>${__("Not saved yet: {0}", `<span id="sw-changes">${changes}</span>`)}</b>
      <span class="small dim">${__("It is kept in Rıhtım's own settings, the project's files stay as they are; a running stack takes it at once.")}</span>
      <button class="btn" data-sw="discard">${__("Discard")}</button>
      <button class="btn primary" data-sw="save" ${dirty && !problem && !SW.saving ? "" : "disabled"}>${__("Save")}</button></div>`;
}

// Whether the draft was saved. quiet: what comes after it tells of it.
async function swSave(quiet) {
  const draft = SW.draft;
  let saved = false;
  SW.saving = true;
  SW.error = "";
  paintSwitch();
  try {
    await api().SaveLocalRun(SW.service, swInput(), state.workspace.root);
    if (SW.draft !== draft) return false;
    await loadSwitch(SW.service);
    if (!Object.keys(state.env.edits).length) state.env.service = null;
    if (!quiet) toast(__("Saved"), __("{0}: the switch and the gateway take it now.", SW.service));
    saved = true;
  } catch (e) {
    SW.error = String(e);
    if (/changed meanwhile/.test(SW.error)) SW.stale = true;
  }
  SW.saving = false;
  paintSwitch();
  return saved;
}

document.addEventListener("click", async (ev) => {
  if (!$("#sw")) return;
  const b = ev.target.closest("#sw button");
  if (!b) return;
  const d = { ...b.dataset }, f = SW.draft;
  if (d.swSuggest !== undefined) { const e = f.env[+d.swSuggest]; e.value = e.suggest; return paintSwitch(); }
  if (d.swReset !== undefined) { f.env[+d.swReset].value = ""; SW.open.delete(+d.swReset); return paintSwitch(); }
  if (d.swRemove !== undefined) {
    // The rows after it move up by one.
    f.env.splice(+d.swRemove, 1);
    SW.shown = new Set(); SW.open = new Set();
    return paintSwitch();
  }
  if (d.swShow !== undefined) { SW.shown.has(+d.swShow) ? SW.shown.delete(+d.swShow) : SW.shown.add(+d.swShow); return paintSwitch(); }
  if (d.swOpen !== undefined) { SW.open.add(+d.swOpen); paintSwitch(); return $(`[data-sw-env="${+d.swOpen}"]`)?.focus(); }
  if (d.swFilter) { SW.filter = d.swFilter; return paintSwitch(); }
  if (d.swBaseReset !== undefined) { swSetBase(f.env, d.swBaseReset, ""); return paintSwitch(); }
  if (d.swCopy) {
    const name = SW.service;
    if (swDirty() && !await swSave(true)) return;
    try { await copyEnv(await api().HostEnv(name), d.swCopy); } catch (e) { toast(__("Could not copy"), String(e), "error"); }
    return;
  }
  switch (d.sw) {
    case "save": return swSave();
    case "on": f.switch = true; return swSave();
    case "steps": SW.steps = !(SW.steps ?? !!SW.data.host); return paintSwitch();
    case "file": swBackToFile(SW.data.file); return swSave();
    case "discard": SW.draft = swFromData(SW.data); SW.error = ""; SW.open = new Set(); return paintSwitch();
    case "reload": await loadSwitch(SW.service); return paintSwitch();
    case "add": SW.filter = "all"; SW.query = ""; f.env.push({ key: "", value: "", inDocker: false, docker: "" }); paintSwitch(); return $(`[data-sw-key="${f.env.length - 1}"]`)?.focus();
    case "suggest-all": for (const e of f.env) if (e.inDocker && e.suggest) e.value = e.suggest; return paintSwitch();
  }
});

// Typing changes the draft and what tells that it is not saved; the rest is drawn again on leaving the field.
document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (!SW.draft || !t.closest("#sw")) return;
  if (t.id === "sw-q") {
    SW.query = t.value;
    let any = false;
    SW.draft.env.forEach((e, i) => { const row = $(`[data-sw-row="${i}"]`), on = swRowMatches(e); any = any || on; if (row) row.hidden = !on; });
    $("#sw-none").hidden = any;
    return;
  }
  if (t.id === "sw-port") SW.draft.localPort = t.value.trim();
  else if (t.id === "sw-switch") SW.draft.switch = t.checked;
  else if (t.dataset.swEnv !== undefined) SW.draft.env[+t.dataset.swEnv].value = t.value;
  else if (t.dataset.swKey !== undefined) SW.draft.env[+t.dataset.swKey].key = t.value;
  else return;
  const dirty = swDirty(), problem = swPortProblem(), changes = swChanges();
  $("#sw .sw-save").classList.toggle("hidden", !dirty && !changes);
  $("#sw-changes").textContent = changes;
  $('#sw [data-sw="save"]').disabled = !dirty || !!problem || SW.saving;
  $("#sw .env-copy-clean")?.classList.toggle("hidden", dirty);
  $("#sw .env-copy-dirty")?.classList.toggle("hidden", !dirty);
});

document.addEventListener("change", (ev) => {
  const t = ev.target;
  if (!SW.draft || !t.closest("#sw") || t.id === "sw-q") return;
  if (t.dataset.swBase !== undefined) swSetBase(SW.draft.env, t.dataset.swBase, t.value);
  paintSwitchSoon();
});

// rihtim.yaml changed on disk: shown at once, unless there are changes here, which it does not
// overwrite.
async function switchConfigChanged(stamp) {
  if (!SW.data || stamp === SW.data.stamp) return;
  if (swDirty()) { SW.stale = true; return paintSwitch(); }
  if (state.view === "service" && state.tab === "switch" && state.selected === SW.service) {
    try { await loadSwitch(SW.service); } catch (e) { return; }
    paintSwitch();
  } else {
    SW.service = null;
  }
}
