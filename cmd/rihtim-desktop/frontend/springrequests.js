// The requests of a Spring service in datacc's API client (springrequests.go): its OpenAPI document becomes a
// collection there. A service that keeps its document closed, guards it or has none is asked about first, in
// one dialog. Nothing is sent to the service by itself, and no login is written down.
"use strict";

// busy: the services being read; at: the collections given (source -> service and how it was read); panel: what
// each open API client was opened for; dialog: the question on screen; asked: the http-open not answered yet.
const RQ = { busy: new Set(), at: {}, panel: {}, dialog: null, asked: "", n: 0 };

const RQ_MAVEN = `<dependency>
  <groupId>org.springdoc</groupId>
  <artifactId>springdoc-openapi-starter-webmvc-api</artifactId>
</dependency>`;

// The open API client of a service's page.
const rqPanel = (name) => panelsAt(panelKey("service", name)).find((p) => p.type === "http");

function requestsButton(s) {
  if (typeof springTab !== "function" || !springTab(s) || rqPanel(s.name)) return "";
  const running = s.where === "host" || (s.container && s.container.state === "running");
  if (!running) return "";
  const wait = RQ.busy.has(s.name);
  return `<button class="btn xp-open tool-datacc" data-rq-open="${esc(s.name)}" ${wait ? "disabled" : ""} title="${esc(__("Its requests, from its Swagger, as a collection in datacc's API client"))}">${wait ? `<span class="spinner"></span>` : EXP_KINDS.http.icon}${wait ? __("Reading its requests…") : __("Try requests")}</button>`;
}

const rqRepaint = (name) => { if (state.view === "service" && state.selected === name) refreshService(); };

// springRequests reads the service's requests and opens them in datacc, or asks what it needs. to: the open API
// client that asked for them; list: its Actuator's list of paths will do.
async function springRequests(name, { to = "", list = false } = {}) {
  if (RQ.busy.has(name)) return;
  const root = state.workspace.root, from = panelScreen();
  RQ.busy.add(name);
  rqRepaint(name);
  let v, error = "";
  try { v = await api().SpringRequests(root, name, list); } catch (e) { error = String(e); }
  RQ.busy.delete(name);
  rqRepaint(name);
  if (!state.workspace || state.workspace.root !== root) return;
  if (error) return rqAsk({ name, to, list, view: { state: "error", reason: error } });
  if (v.state !== "ready") return rqAsk({ name, to, list, view: v });
  rqClose();
  RQ.at[v.source] = { root, name, list: v.listed };
  return rqGive(name, v, to, from);
}

// rqGive opens the API client, where it is not open yet, and gives it the requests.
async function rqGive(name, v, to, from) {
  let id = XP.sessions[to] ? to : "";
  if (!id) {
    const open = rqPanel(name);
    // Between the container and the IDE the network changes too; one that did not open is tried again.
    if (open && (RQ.panel[open.id] !== v.where || open.phase === "error")) closeExplorer(open.id);
    else if (open) { id = open.id; panelGo(id); }
  }
  if (!id) {
    let s;
    try { s = await api().OpenHTTP(state.workspace.root, name); } catch (e) { return toast(__("Could not open the UI"), String(e), "error"); }
    id = s.id;
    RQ.panel[id] = v.where;
    // A service in the IDE may have no container to know its page by.
    PN.places[id] = { view: "service", name, label: (svc(name) || { label: name }).label };
    showSession(s, from);
  }
  const label = (svc(name) || { label: name }).label, login = v.login || {};
  const end = await rqSend(id, { source: v.source, name: label, base: v.base, document: JSON.parse(v.document), login });
  if (end === "old") return toast(__("The requests could not be given to datacc"), __("This datacc does not take them yet. Update it under Tools → Service UI Images."), "error");
  if (end === "document") return toast(__("The requests could not be given to datacc"), __("datacc could not read the service's OpenAPI document."), "error");
  if (end === "off") return toast(__("The requests could not be given to datacc"), __("Its API client is turned off."), "error");
  if (end === "" && v.listed) toast(__("Only the addresses are there"), __("They come from its Actuator: write the bodies and query parameters yourself."));
}

// rqSend sends them until datacc's page is up and answers: "" taken, "document" or "off" its refusal, "old" it
// never answered, "gone" the panel was closed or asks for something itself.
async function rqSend(panel, service, pause = 400, patience = 25000) {
  const id = `${Date.now().toString(36)}-${++RQ.n}`;
  RQ.asked = id;
  for (let waited = 0; waited < patience;) {
    const s = XP.sessions[panel];
    if (!s || ["error", "login", "closed"].includes(s.phase)) return "gone";
    const frame = panelKeyFrames().find((f) => f.dataset.xpFrame === panel);
    if (frame && frame.contentWindow) {
      frame.contentWindow.postMessage({ type: "http-open", id, ...service }, new URL(frame.src).origin);
      waited += pause;
    }
    await new Promise((done) => setTimeout(done, pause));
    if (RQ.asked !== id) return RQ.answer && RQ.answer.id === id ? RQ.answer.error : "gone"; // or others were asked for
  }
  return "old";
}

function rqAnswered(msg) {
  if (msg.id !== RQ.asked) return;
  RQ.asked = "";
  RQ.answer = { id: msg.id, error: typeof msg.error === "string" ? msg.error : "" };
}

// "Update from the service" in datacc: read again. A collection says its service by its source, project/service.
function rqRefresh(msg, session) {
  const source = String(msg.source || ""), at = RQ.at[source], root = state.workspace && state.workspace.root;
  const name = at ? at.name : source.slice(source.lastIndexOf("/") + 1);
  const here = at ? at.root === root : root && source === `${state.workspace.project}/${name}`;
  if (!here || !svc(name)) return toast(__("The requests were not updated"), __("Their service is not in the workspace that is open now."), "error");
  return springRequests(name, { to: session.id, list: !!(at && at.list) });
}

// --- the question ------------------------------------------------------------------------------------

const rqCode = (text) => `<div class="sp-code"><pre class="selectable">${esc(text)}</pre><button type="button" class="btn small" data-rq-copy="${esc(text)}">${__("Copy")}</button></div>`;

// rqQuestion: { title, body, acts: [[what, label, main]] } for what keeps the requests from being read.
function rqQuestion(d, label) {
  const v = d.view, name = esc(label);
  const again = ["look", __("Look again")];
  const list = v.canList ? [["list", __("Only the addresses")]] : [];
  const listNote = v.canList ? `<p>${__("Without it, its Actuator gives the addresses alone: no bodies, no query parameters.")}</p>` : "";
  if (d.wait) return { title: __("Requests of {0}", name), body: `<p class="rq-wait"><span class="spinner"></span> ${__("Waiting for {0} to start…", name)}</p><p>${__("The requests open by themselves when it is ready. You can close this: the restart goes on.")}</p>`, acts: [] };
  if (v.state === "error" || v.state === "task") return { title: v.state === "task" ? __("It did not work") : __("The service could not be read"), body: `<p class="selectable rq-why">${esc(v.reason)}</p>`, acts: [again] };
  if (!v.where) return { title: __("The service is not running"), body: `<p>${__("Its requests can be read while it runs.")}</p>`, acts: [again] };
  if (v.state === "login") return { title: __("{0} asks for a login", name), login: true, body: `<p>${v.refused ? `<b class="bad">${__("The service refused this login.")}</b> ` : ""}${__("Its security guards its Swagger. The login is also given to the collection, so its requests are let in. It is kept only while Rıhtım is open, and written nowhere.")}</p>`, acts: [["login", __("Sign in"), true]] };
  if (v.state === "failed") return { title: __("The service could not make its Swagger"), body: `<p>${__("It has one, but answers with an error. Its log tells why.")}</p><p class="selectable rq-why mono">${esc(v.reason)}</p>`, acts: [...list, again] };
  if (v.where === "ide" && v.state !== "starting") {
    const line = Object.entries(v.values || {}).map(([k, x]) => `${k}=${x}`).join("\n");
    return v.state === "closed"
      ? { title: __("Swagger is closed in this service"), body: `<p>${__("It runs in your IDE, so Rıhtım cannot start it again. Add this to the environment in your IDE's run configuration and start it again:")}</p>${rqCode(line)}${listNote}`, acts: [...list, [...again, true]] }
      : { title: __("No Swagger was found"), body: `<p>${__("The service runs in your IDE. If its project has springdoc, turn it on in your IDE's run configuration:")}</p>${rqCode(line)}<p>${__("If it has none, add it to the project:")}</p>${rqCode(RQ_MAVEN)}${listNote}`, acts: [...list, [...again, true]] };
  }
  if (v.state === "closed") {
    if (v.opened || v.added) return { title: __("Its Swagger stays closed"), body: `<p>${v.added ? __("Rıhtım added springdoc, but the service does not show its requests.") : __("Rıhtım opened it, but the service's own code keeps it closed, for example with a profile.")}</p>`, acts: [["undo", v.added ? __("Take springdoc away") : __("Undo what Rıhtım opened")], ...list, again] };
    return { title: __("Swagger is closed in this service"), body: `<p>${__("Open it in this workspace alone, and restart {0}?", name)}</p><ul><li>${__("The container is made again once, with a few variables added. Your files do not change.")}</li><li>${__("Who reaches the service can see its Swagger meanwhile. You can close it again on the Spring tab.")}</li></ul>`, acts: [["open", __("Open and restart"), true]] };
  }
  if (v.state === "starting") return { title: __("The service is still starting"), body: `<p>${__("Its requests can be read once it is up.")}</p>`, acts: [[...again, true]] };
  if (v.canAdd) return { title: __("This service has no Swagger"), body: `<p>${__("Rıhtım can add springdoc, the library that makes it, to the container and restart {0}:", name)}</p><ul><li>${__("It is taken from this computer's Maven folder, else from Maven Central.")}</li><li>${__("Neither your project nor its image changes. If the service does not start with it, it goes back to how it was.")}</li><li>${__("You can take it away again on the Spring tab. With a new image you add it again.")}</li></ul>${listNote}`, acts: [...list, ["add", __("Add and restart"), true]] };
  if (v.canOpen) return { title: __("This service has no Swagger"), body: `<p>${__("Rıhtım cannot add one to the way it starts. Its Actuator can give the addresses alone, without bodies and query parameters. For that it is opened to Rıhtım, and {0} starts again once.", name)}</p>`, acts: [["openlist", __("Open and restart"), true]] };
  return { title: __("This service has no Swagger"), body: `<p>${__("Rıhtım cannot add one to the way it starts. Add springdoc to the project, then build the service again:")}</p>${rqCode(RQ_MAVEN)}`, acts: [again] };
}

function rqHTML(d, label) {
  const q = rqQuestion(d, label);
  const login = q.login ? `<div class="kc-seg rq-how" role="radiogroup" aria-label="${__("Sign-in")}"><label><input type="radio" name="how" value="user" ${d.token ? "" : "checked"}><span>${__("User name and password")}</span></label><label><input type="radio" name="how" value="token" ${d.token ? "checked" : ""}><span>${__("Token")}</span></label></div>
    ${d.token ? `<input class="mono" type="password" name="token" placeholder="${__("Token, as after Bearer")}" aria-label="${__("Token")}" autocomplete="off" spellcheck="false">` : `<div class="kc-pair"><input type="text" name="user" placeholder="${__("User name")}" aria-label="${__("User name")}" autocomplete="off" spellcheck="false"><input type="password" name="password" placeholder="${__("Password")}" aria-label="${__("Password")}" autocomplete="off"></div>`}` : "";
  return `<form method="dialog" autocomplete="off"><header><h2 id="rq-title">${q.title}</h2></header><div class="rq-body">${q.body}${login}</div>
    <footer><button type="button" class="btn" data-rq-do="close">${d.wait ? __("Close") : __("Cancel")}</button><span class="spacer"></span>${q.acts.map(([what, text, main]) => `<button ${main ? "" : `type="button"`} class="btn ${main ? "primary" : ""}" data-rq-do="${what}">${text}</button>`).join("")}</footer></form>`;
}

function rqAsk(d) {
  let el = RQ.dialog && RQ.dialog.el;
  if (!el) {
    el = document.createElement("dialog");
    el.className = "xp-kafka-settings rq-dialog";
    el.setAttribute("aria-labelledby", "rq-title");
    el.addEventListener("close", () => { if (RQ.dialog && RQ.dialog.el === el) { clearTimeout(RQ.dialog.timer); RQ.dialog = null; } el.remove(); });
    el.addEventListener("click", rqClick);
    el.addEventListener("change", (ev) => { if (ev.target.name === "how") { RQ.dialog.token = ev.target.value === "token"; rqPaint(); } });
    el.addEventListener("submit", (ev) => ev.preventDefault());
    document.body.append(el);
  } else clearTimeout(RQ.dialog.timer);
  RQ.dialog = { token: RQ.dialog && RQ.dialog.name === d.name ? RQ.dialog.token : false, ...d, el, timer: 0 };
  rqPaint();
  if (!el.open) el.showModal();
}

function rqPaint() {
  const d = RQ.dialog, s = svc(d.name);
  d.el.innerHTML = rqHTML(d, s ? s.label : d.name);
  const first = d.el.querySelector("input:not([type=radio]), .btn.primary");
  if (first && d.el.open) first.focus();
}

function rqClose() { if (RQ.dialog) RQ.dialog.el.close(); }

async function rqClick(ev) {
  const copy = ev.target.closest("[data-rq-copy]");
  if (copy) {
    await api().CopyText(copy.dataset.rqCopy);
    return toast(__("Copied"));
  }
  const what = ev.target.closest("[data-rq-do]")?.dataset.rqDo, d = RQ.dialog;
  if (!what || !d) return;
  ev.preventDefault();
  const root = state.workspace.root, { name, to, list } = d;
  if (what === "close") return rqClose();
  if (what === "look") return rqAgain(d, { list });
  if (what === "list") return rqAgain(d, { list: true });
  if (what === "login") {
    const of = (n) => (d.el.querySelector(`[name="${n}"]`) || { value: "" }).value;
    const login = d.token ? { token: of("token").trim().replace(/^Bearer\s+/i, "") } : { user: of("user"), password: of("password") };
    if (!login.token && !login.user) return d.el.querySelector("input:not([type=radio])").focus();
    await api().SpringDocsLogin(root, name, login).catch(() => {});
    return rqAgain(d, { list });
  }
  const undo = what === "undo";
  const done = what === "open" ? await task("SpringDocsOpen", root, name, true)
    : what === "add" ? await task("SpringDocsAdd", root, name, true)
      : what === "openlist" ? await task("SpringOpen", root, name, true)
        : undo && await task(d.view.added ? "SpringDocsAdd" : "SpringDocsOpen", root, name, false);
  if (!done || undo) return rqClose();
  rqAsk({ name, to, list: what === "openlist" || list, view: d.view, wait: Date.now() + 240000 });
}

// The dialog stays up, its buttons off, while the service is read again.
function rqAgain(d, how) {
  for (const b of d.el.querySelectorAll("footer .btn")) if (b.dataset.rqDo !== "close") b.disabled = true;
  return springRequests(d.name, { to: d.to, ...how });
}

// The restart asked for in the dialog is over: the service is read once it is up.
function requestsTaskDone(t) {
  const d = RQ.dialog;
  if (!d || !d.wait || t.service !== d.name && t.service !== "*") return;
  if (t.error) return rqAsk({ ...d, wait: 0, view: { state: "task", where: d.view.where, reason: String(t.error) } });
  rqWait();
}

async function rqWait() {
  const d = RQ.dialog, root = state.workspace && state.workspace.root;
  if (!d || !d.wait) return;
  let v = null;
  try { v = await api().SpringRequests(root, d.name, d.list); } catch { v = null; }
  if (RQ.dialog !== d) return; // closed, or about something else now
  const still = !v || !v.where || v.state === "starting";
  if (still && Date.now() < d.wait) { d.timer = setTimeout(rqWait, 2000); return; }
  if (!v || v.state !== "ready") return rqAsk({ name: d.name, to: d.to, list: d.list, view: v || { state: "error", reason: __("The service could not be read") } });
  return springRequests(d.name, { to: d.to, list: d.list });
}

// What Rıhtım opened or added for the requests, at the foot of the Spring tab.
function rqFoot(a) {
  const v = a.view;
  if (!v || !v.docsOpened && !v.docsAdded) return "";
  return `<div class="sp-foot"><span class="spacer"></span><span class="dim">${v.docsAdded ? __("Rıhtım added springdoc to the container.") : __("Rıhtım opened the service's Swagger.")}</span> <button class="link" data-rq-undo="${v.docsAdded ? "add" : "open"}" title="${__("The container is made again without them")}">${v.docsAdded ? __("Take it away") : __("Close again")}</button></div>`;
}

document.addEventListener("click", (ev) => {
  const open = ev.target.closest("[data-rq-open]");
  if (open) return void springRequests(open.dataset.rqOpen);
  const undo = ev.target.closest("[data-rq-undo]");
  if (undo) return void spRestart(state.selected, undo.dataset.rqUndo === "add" ? "SpringDocsAdd" : "SpringDocsOpen", false);
});
