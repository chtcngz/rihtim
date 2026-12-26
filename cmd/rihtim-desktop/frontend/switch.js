// The Switch tab: how a service runs on the developer's machine. Its fields are the service's entry of
// rihtim.yaml (local_port, switch, host_env): saving writes them there, and a change of rihtim.yaml
// made anywhere else (the YAML tab, Configuration, an editor) shows here; a running stack takes either.

const SW = { service: null, data: null, file: "", draft: null, stale: false, error: "", saving: false };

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
  Object.assign(SW, { service: name, data: d, file, draft: swFromData(d), stale: false, error: "" });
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

// The environment the service has on this machine, by the draft: what differs from its container's.
function swDiffers() {
  return SW.draft.env.map((e) => ({ key: e.key.trim(), value: e.value !== "" ? e.value : (SW.data.auto && e.suggest) || "", docker: e.inDocker ? e.docker : null }))
    .filter((e) => e.key && e.value !== "" && e.value !== e.docker);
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
function swSteps(s, port) {
  const f = SW.draft, differs = swDiffers();
  const list = differs.map((e) => `<tr><td class="key">${esc(e.key)}</td><td class="mono selectable">${esc(e.value)}</td></tr>`).join("");
  return `<h2>${__("How to run it on your machine")}</h2>
    <ol class="sw-steps">
      <li>${f.switch
        ? __("The switch is on: its container stops by itself while your process runs, and comes back when it ends.")
        : `${__("Turn the switch on, so that its container stops meanwhile. With it off both run, and share a Kafka consumer's or a scheduled job's work.")} <button class="btn small-btn" data-sw="on">${__("Turn on")}</button>`}</li>
      <li>${SW.data.env && SW.data.env.length
        ? `${__("Give your run configuration its environment.")} ${differs.length ? __("These differ from its container's:") : __("It is the same as its container's.")}
          ${list ? `<table class="env sw-diff">${list}</table>` : ""}
          ${swCopyButtons()}`
        : __("It needs no environment variables.")}</li>
      <li>${__("Start it, or debug it, on port <b>{0}</b>. A breakpoint may wait as long as you like.", port)}</li>
    </ol>`;
}

function swCopyButtons() {
  const off = swDirty() ? `disabled title="${__("Save the changes below first")}"` : "";
  return `<div class="row sw-copy">
      <button class="btn" data-sw-copy="intellij" ${off || `title="${__("Paste into IntelliJ's run configuration: Environment variables")}"`}>${__("Copy for IntelliJ")}</button>
      <button class="btn" data-sw-copy="dotenv" ${off}>${__("Copy as .env")}</button>
      ${SW.file ? `<span class="small dim">${__("Also in <span class=\"selectable\">{0}</span> (EnvFile, VS Code)", esc(SW.file))}</span>` : ""}
    </div>`;
}

// A process that listens on localhost only: Docker, and so the gateway, does not get to it.
function swUnreached(s) {
  if (!s.unreachable) return "";
  return `<div class="note warn">${__("Something listens on port <b>{0}</b> of this computer, but Docker cannot reach it, so the container goes on running. It listens on localhost only: make it listen on every address (0.0.0.0).", s.localPort)}
    <div style="margin:6px 0">${__("Vite: <code>npm run dev -- --host</code>. Node.js: <code>listen({0}, \"0.0.0.0\")</code>. Spring Boot: take out <code>server.address</code>.", s.localPort)}</div>
    ${__("If it already does, a firewall on this computer is in between.")}</div>`;
}

async function renderSwitch(body, s) {
  if (SW.service !== s.name) {
    body.innerHTML = `<div class="scroll">${loadingNote(__("Loading…"))}</div>`;
    try { await loadSwitch(s.name); } catch (e) { body.innerHTML = `<div class="scroll"><div class="note error">${esc(e)}</div></div>`; return; }
    if (!body.isConnected || state.selected !== s.name || state.tab !== "switch") return;
  }
  body.innerHTML = `<div class="scroll" id="sw">${switchHTML(s)}</div>`;
}

function paintSwitch() {
  const el = $("#sw"), s = svc(state.selected);
  if (el && s) el.innerHTML = switchHTML(s);
}

function switchHTML(s) {
  const d = SW.data, f = SW.draft;
  const port = swPort(), problem = swPortProblem(), dirty = swDirty();
  const where = problem
    ? `<div class="note warn">${__("Port {0} will not do: {1}", esc(f.localPort), esc(problem))}</div>`
    : s.where === "host"
    ? `<div class="note info">${__("Running on your machine, on port <b>{0}</b>: {1}.", s.localPort, d.route
      ? (d.switch ? __("the gateway sends <b>{0}</b> to it and its container is stopped", esc(d.route)) : __("the gateway sends <b>{0}</b> to it; its container runs too", esc(d.route)))
      : (d.switch ? __("the gateway prefers it and its container is stopped") : __("the gateway prefers it; its container runs too")))}</div>`
    : port
      ? `<div class="note">${__("Start {0} from your IDE on port <b>{1}</b>: within 2 seconds {2}. Stop it, and it goes back to the container.", esc(s.label), port, d.route
        ? (f.switch ? __("the gateway sends <b>{0}</b> to it and its container stops", esc(d.route)) : __("the gateway sends <b>{0}</b> to it", esc(d.route)))
        : (f.switch ? __("the gateway prefers it and its container stops") : __("the gateway prefers it")))}</div>`
      : `<div class="note warn">${__("{0} has no port on your machine yet: {1}.", esc(s.label), esc(d.noDefault || __("give the port your process listens on")))}</div>`;
  const rows = f.env.map((e, i) => {
    const suggest = !d.auto && e.inDocker && e.suggest && e.value !== e.suggest;
    const empty = d.auto && e.suggest ? e.suggest : e.inDocker ? __("same as in Docker") : __("value");
    return `<tr>
      <td class="key">${e.inDocker ? esc(e.key) : `<input type="text" data-sw-key="${i}" value="${esc(e.key)}" spellcheck="false" placeholder="${__("NAME")}">`}</td>
      <td class="docker" title="${esc(e.docker || "")}">${e.inDocker ? esc(e.docker) : `<span class="dim">${__("not in Docker")}</span>`}</td>
      <td class="val"><input type="text" data-sw-env="${i}" value="${esc(e.value)}" class="${e.value !== "" ? "changed" : ""}" spellcheck="false" placeholder="${esc(empty)}"></td>
      <td class="state">${d.auto && e.suggest && e.value === "" ? `<span class="small dim">${__("set by Rıhtım")}</span>` : ""}${suggest ? `<button class="link small" data-sw-suggest="${i}" title="${__("Another service, on localhost and the port your machine reaches it on")}">${esc(e.suggest)}</button>` : ""}${!e.inDocker ? `<button class="link small" data-sw-remove="${i}" title="${__("Take it out")}">${__("remove")}</button>` : ""}</td>
    </tr>`;
  }).join("");
  const suggestions = d.auto ? 0 : f.env.filter((e) => e.inDocker && e.suggest && e.value !== e.suggest).length;
  const reach = (d.reach || []).map((r) => `<tr>
      <td class="key">${esc(r.service)}:${r.port}</td>
      <td>${r.hostPort ? `<b>localhost:${r.hostPort}</b>` : `<span class="warn-text">${__("not reachable")}</span>`}</td>
      <td class="small dim">${!r.hostPort ? `${__("host_port: 0 on {0} keeps it in Docker", esc(r.service))}`
        : r.published ? __("published by the compose file")
        : __("published on 127.0.0.1 by Rıhtım")}</td>
      <td class="small dim" title="${esc(r.keys.join(", "))}">${esc(r.keys.join(", "))}</td>
    </tr>`).join("");
  return `
    ${SW.stale ? `<div class="note warn">${__("rihtim.yaml changed meanwhile (the YAML tab, Configuration or an editor).")} <button class="link" data-sw="reload">${__("Load it")}</button> ${__("(your changes here go) or save over it.")}</div>` : ""}
    ${swUnreached(s)}
    ${s.unreachable ? "" : where}
    ${swNeedsHTML(s)}
    ${port && !problem && s.where !== "host" ? swSteps(s, port) : ""}
    <h2>${__("Port on your machine <span class=\"hint\">local_port: where your process listens when you run {0} from your IDE; the switch looks for it every 2 seconds.</span>", esc(s.label))}</h2>
    <div class="row">
      <input type="text" inputmode="numeric" id="sw-port" class="sw-port" value="${esc(f.localPort)}" placeholder="${d.defaultPort || __("none")}" spellcheck="false">
      <span class="small ${problem ? "warn-text" : "dim"}">${problem ? esc(problem) : f.localPort === ""
        ? (d.defaultPort ? `${__("Empty: {0}, its port in the container.", d.defaultPort)}` : esc(d.noDefault))
        : d.defaultPort ? `${__("Its port in the container is {0}; empty goes back to it.", d.defaultPort)}` : ""}</span>
    </div>
    ${port ? "" : `<div class="small dim" style="margin-top:6px">${__("A UI's dev server: Vite 5173, Angular 4200, Next.js 3000.")}</div>`}
    <h2>${__("Switch <span class=\"hint\">switch: what happens to its container meanwhile.</span>")}</h2>
    <label class="check"><input type="checkbox" id="sw-switch" ${f.switch ? "checked" : ""} ${port ? "" : "disabled"}> ${__("Stop its container while it runs on my machine")}</label>
    <div class="small dim" style="margin:6px 0 0 24px">${f.switch
      ? __("Its container stops once your process is up, and starts again 20 seconds after it stops. For a Kafka consumer, scheduled jobs, an outbox relay: two copies would share the work.")
      : __("Off: its container keeps running beside your process; the gateway prefers yours. Other services calling it by its container name still reach the container.")}</div>
    ${reach ? `<h2>${__("Services it calls <span class=\"hint\">Your machine cannot resolve container names: it reaches them on localhost, on these ports.</span>")}</h2>
    <table class="env sw-env sw-reach">
      <tr><th>${__("In Docker")}</th><th>${__("From your machine")}</th><th></th><th>${__("Named in")}</th></tr>
      ${reach}
    </table>` : ""}
    <h2>${__("Environment on your machine <span class=\"hint\">host_env: what differs from its container's; empty is the container's value. Copy for IntelliJ gives all of it.</span>")}</h2>
    ${suggestions ? `<div class="row" style="margin-bottom:8px"><button class="btn" data-sw="suggest-all">${__("Use localhost for the {0} that name another service", suggestions)}</button></div>` : ""}
    <table class="env sw-env">
      <tr><th>${__("Variable")}</th><th>${__("In Docker")}</th><th>${__("On your machine")}</th><th></th></tr>
      ${rows}
      <tr><td colspan="4"><button class="link small" data-sw="add">${__("＋ a variable only your machine has")}</button></td></tr>
    </table>
    <div class="row" style="margin-top:14px">
      <button class="btn primary" data-sw="save" ${dirty && !problem && !SW.saving ? "" : "disabled"}>${__("Save to {0}", esc(state.workspace && state.workspace.file || "rihtim.yaml"))}</button>
      <button class="btn" data-sw="discard" ${dirty ? "" : "disabled"}>${__("Discard")}</button>
      <span class="small dim">${__("Written into services.{0}; a running stack takes it at once.", esc(d.service))}</span>
    </div>
    ${SW.error ? `<div class="note error" style="margin-top:10px">${esc(SW.error)}</div>` : ""}
    ${port && !problem && s.where !== "host" ? "" : swCopyButtons()}`;
}

async function swSave() {
  const draft = SW.draft;
  SW.saving = true;
  SW.error = "";
  paintSwitch();
  try {
    await api().SaveLocalRun(SW.service, swInput(), state.workspace.root);
    if (SW.draft !== draft) return;
    await loadSwitch(SW.service);
    if (!Object.keys(state.env.edits).length) state.env.service = null;
    toast(__("Saved to rihtim.yaml"), `${__("services.{0}: the switch and the gateway take it now.", SW.service)}`);
  } catch (e) {
    SW.error = String(e);
    if (/changed meanwhile/.test(SW.error)) SW.stale = true;
  }
  SW.saving = false;
  paintSwitch();
}

document.addEventListener("click", async (ev) => {
  if (!$("#sw")) return;
  const b = ev.target.closest("[data-sw], [data-sw-suggest], [data-sw-remove], [data-sw-copy]");
  if (!b) return;
  const d = { ...b.dataset }, f = SW.draft;
  if (d.swSuggest !== undefined) { const e = f.env[+d.swSuggest]; e.value = e.suggest; return paintSwitch(); }
  if (d.swRemove !== undefined) { f.env.splice(+d.swRemove, 1); return paintSwitch(); }
  if (d.swCopy) {
    try {
      const host = await api().HostEnv(SW.service);
      await api().CopyText(d.swCopy === "intellij" ? host.intellij : host.dotenv);
      toast(__("Copied"), d.swCopy === "intellij" ? __("Paste it into the run configuration's Environment variables.") : __("As KEY=value lines."));
    } catch (e) { toast(__("Could not copy"), String(e), "error"); }
    return;
  }
  switch (d.sw) {
    case "save": return swSave();
    case "on": f.switch = true; return swSave();
    case "discard": SW.draft = swFromData(SW.data); SW.error = ""; return paintSwitch();
    case "reload": await loadSwitch(SW.service); return paintSwitch();
    case "add": f.env.push({ key: "", value: "", inDocker: false, docker: "" }); paintSwitch(); return $(`[data-sw-key="${f.env.length - 1}"]`)?.focus();
    case "suggest-all": for (const e of f.env) if (e.inDocker && e.suggest) e.value = e.suggest; return paintSwitch();
  }
});

// Typing changes the draft; the parts that follow it are drawn again on change (leaving the field).
document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (!SW.draft || !t.closest("#sw")) return;
  if (t.id === "sw-port") SW.draft.localPort = t.value.trim();
  else if (t.id === "sw-switch") SW.draft.switch = t.checked;
  else if (t.dataset.swEnv !== undefined) { SW.draft.env[+t.dataset.swEnv].value = t.value; t.classList.toggle("changed", t.value !== ""); }
  else if (t.dataset.swKey !== undefined) SW.draft.env[+t.dataset.swKey].key = t.value;
  else return;
  const save = $('[data-sw="save"]'), discard = $('[data-sw="discard"]');
  const dirty = swDirty(), problem = SW.data ? swPortProblem() : "";
  if (save) save.disabled = !dirty || !!problem || SW.saving;
  if (discard) discard.disabled = !dirty;
});

document.addEventListener("change", (ev) => {
  const t = ev.target;
  if (!SW.draft || !t.closest("#sw")) return;
  if (t.id === "sw-port" || t.id === "sw-switch") paintSwitch();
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
