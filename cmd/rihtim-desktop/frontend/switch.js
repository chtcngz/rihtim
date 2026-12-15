// The Switch tab: how a service runs on the developer's machine. Its fields are the service's entry of
// rihtim.yaml (local_port, switch, host_env): saving writes them there, and a change of rihtim.yaml
// made anywhere else (the YAML tab, Configuration, an editor) shows here; a running stack takes either.

const SW = { service: null, data: null, draft: null, stale: false, error: "", saving: false };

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
  if (epoch !== workspaceEpoch || state.selected !== name) return;
  Object.assign(SW, { service: name, data: d, draft: swFromData(d), stale: false, error: "" });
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
  if (!(p > 0 && p < 65536) || String(p) !== raw) return "Not a port.";
  if (d.taken[p]) return `${d.taken[p]} has it as its local port.`;
  if (d.published[p] && d.published[p] !== d.service) return `${d.published[p]} publishes it: Docker holds it on this machine.`;
  if (d.published[p] === d.service) return `${d.service} publishes it itself: its container holds it, your process could not take it.`;
  return "";
}

async function renderSwitch(body, s) {
  if (SW.service !== s.name) {
    body.innerHTML = `<div class="scroll"><div class="note">Loading…</div></div>`;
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
    ? `<div class="note warn">Port ${esc(f.localPort)} will not do: ${esc(problem)}</div>`
    : s.where === "host"
    ? `<div class="note info">Running on your machine, on port <b>${s.localPort}</b>: the gateway${d.route ? ` sends <b>${esc(d.route)}</b> to it` : " prefers it"}${d.switch ? " and its container is stopped" : "; its container runs too"}.</div>`
    : port
      ? `<div class="note">Start ${esc(s.label)} from your IDE on port <b>${port}</b>: within 2 seconds the gateway${d.route ? ` sends <b>${esc(d.route)}</b> to it` : " prefers it"}${f.switch ? " and its container stops" : ""}. Stop it, and it goes back to the container.</div>`
      : `<div class="note warn">${esc(s.label)} has no port on your machine yet: ${esc(d.noDefault || "give the port your process listens on")}.</div>`;
  const rows = f.env.map((e, i) => {
    const suggest = e.inDocker && e.suggest && e.value !== e.suggest;
    return `<tr>
      <td class="key">${e.inDocker ? esc(e.key) : `<input type="text" data-sw-key="${i}" value="${esc(e.key)}" spellcheck="false" placeholder="NAME">`}</td>
      <td class="docker" title="${esc(e.docker || "")}">${e.inDocker ? esc(e.docker) : `<span class="dim">not in Docker</span>`}</td>
      <td class="val"><input type="text" data-sw-env="${i}" value="${esc(e.value)}" class="${e.value !== "" ? "changed" : ""}" spellcheck="false" placeholder="${e.inDocker ? "same as in Docker" : "value"}"></td>
      <td class="state">${suggest ? `<button class="link small" data-sw-suggest="${i}" title="Another service, on localhost and the port your machine reaches it on">${esc(e.suggest)}</button>` : ""}${!e.inDocker ? `<button class="link small" data-sw-remove="${i}" title="Take it out">remove</button>` : ""}</td>
    </tr>`;
  }).join("");
  const suggestions = f.env.filter((e) => e.inDocker && e.suggest && e.value !== e.suggest).length;
  const reach = (d.reach || []).map((r) => `<tr>
      <td class="key">${esc(r.service)}:${r.port}</td>
      <td>${r.hostPort ? `<b>localhost:${r.hostPort}</b>` : `<span class="warn-text">not reachable</span>`}</td>
      <td class="small dim">${!r.hostPort ? `host_port: 0 on ${esc(r.service)} keeps it in Docker`
        : r.published ? "published by the compose file"
        : "published on 127.0.0.1 by Rıhtım"}</td>
      <td class="small dim" title="${esc(r.keys.join(", "))}">${esc(r.keys.join(", "))}</td>
    </tr>`).join("");
  return `
    ${SW.stale ? `<div class="note warn">rihtim.yaml changed meanwhile (the YAML tab, Configuration or an editor). <button class="link" data-sw="reload">Load it</button> (your changes here go) or save over it.</div>` : ""}
    ${where}
    <h2>Port on your machine <span class="hint">local_port: where your process listens when you run ${esc(s.label)} from your IDE; the switch looks for it every 2 seconds.</span></h2>
    <div class="row">
      <input type="text" inputmode="numeric" id="sw-port" class="sw-port" value="${esc(f.localPort)}" placeholder="${d.defaultPort || "none"}" spellcheck="false">
      <span class="small ${problem ? "warn-text" : "dim"}">${problem ? esc(problem) : f.localPort === ""
        ? (d.defaultPort ? `Empty: ${d.defaultPort}, its port in the container.` : esc(d.noDefault))
        : d.defaultPort ? `Its port in the container is ${d.defaultPort}; empty goes back to it.` : ""}</span>
    </div>
    <h2>Switch <span class="hint">switch: what happens to its container meanwhile.</span></h2>
    <label class="check"><input type="checkbox" id="sw-switch" ${f.switch ? "checked" : ""} ${port ? "" : "disabled"}> Stop its container while it runs on my machine</label>
    <div class="small dim" style="margin:6px 0 0 24px">${f.switch
      ? "Its container stops once your process is up, and starts again 20 seconds after it stops. For a Kafka consumer, scheduled jobs, an outbox relay: two copies would share the work."
      : "Off: its container keeps running beside your process; the gateway prefers yours. Other services calling it by its container name still reach the container."}</div>
    ${reach ? `<h2>Services it calls <span class="hint">Your machine cannot resolve container names: it reaches them on localhost, on these ports. The values below suggest them.</span></h2>
    <table class="env sw-env sw-reach">
      <tr><th>In Docker</th><th>From your machine</th><th></th><th>Named in</th></tr>
      ${reach}
    </table>` : ""}
    <h2>Environment on your machine <span class="hint">host_env: what differs from its container's; empty is the container's value. Copy for IntelliJ gives all of it.</span></h2>
    ${suggestions ? `<div class="row" style="margin-bottom:8px"><button class="btn" data-sw="suggest-all">Use localhost for the ${suggestions} that name another service</button></div>` : ""}
    <table class="env sw-env">
      <tr><th>Variable</th><th>In Docker</th><th>On your machine</th><th></th></tr>
      ${rows}
      <tr><td colspan="4"><button class="link small" data-sw="add">＋ a variable only your machine has</button></td></tr>
    </table>
    <div class="row" style="margin-top:14px">
      <button class="btn primary" data-sw="save" ${dirty && !problem && !SW.saving ? "" : "disabled"}>Save to ${esc(state.workspace && state.workspace.file || "rihtim.yaml")}</button>
      <button class="btn" data-sw="discard" ${dirty ? "" : "disabled"}>Discard</button>
      <span class="small dim">Written into services.${esc(d.service)}; a running stack takes it at once.</span>
    </div>
    ${SW.error ? `<div class="note error" style="margin-top:10px">${esc(SW.error)}</div>` : ""}
    <div class="row" style="margin-top:14px">
      <button class="btn" data-sw-copy="intellij" title="Paste into IntelliJ's run configuration: Environment variables">Copy for IntelliJ</button>
      <button class="btn" data-sw-copy="dotenv">Copy as .env</button>
      <span class="small dim">Its whole environment on your machine, as saved.</span>
    </div>`;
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
    toast("Saved to rihtim.yaml", `services.${SW.service}: the switch and the gateway take it now.`);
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
  const d = b.dataset, f = SW.draft;
  if (d.swSuggest !== undefined) { const e = f.env[+d.swSuggest]; e.value = e.suggest; return paintSwitch(); }
  if (d.swRemove !== undefined) { f.env.splice(+d.swRemove, 1); return paintSwitch(); }
  if (d.swCopy) {
    try {
      const host = await api().HostEnv(SW.service);
      await api().CopyText(d.swCopy === "intellij" ? host.intellij : host.dotenv);
      toast("Copied", d.swCopy === "intellij" ? "Paste it into the run configuration's Environment variables." : "As KEY=value lines.");
    } catch (e) { toast("Could not copy", String(e), "error"); }
    return;
  }
  switch (d.sw) {
    case "save": return swSave();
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
