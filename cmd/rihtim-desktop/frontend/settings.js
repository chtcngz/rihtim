// Docker Settings & Production Guardrails: engine daemon.json (with one-click log rotation),
// WSL 2 resource limits (.wslconfig), local engine start/stop/restart, and Production Guardrails
// (Auto-Prune & Crash Alert Webhook). Docker Desktop-specific settings have been removed.
"use strict";

const ds = {
  data: null,
  error: "",
  edit: { wsl: {}, daemon: null },
  failed: "",
  task: "",
  slow: false,    // the engine is starting for longer than it should
  stopped: false, // the person stopped it here
};

// What the banner would say of Docker is what the person asked for.
const dsExpected = () => !!ds.task || ds.stopped;
const DS_SLOW = 90e3;

const DS_TASKS = ["Change Docker's settings", "Start Docker", "Stop Docker", "Restart Docker", "Move Docker's disk image", "Change Docker's shared folders"];
const DS_STARTS = ["Change Docker's settings", "Start Docker", "Restart Docker"];
const DS_WSL = [
  ["processors", __("Processors"), (d) => `${__("all {0}", d.threads)}`, ""],
  ["memory", __("Memory"), (d) => `${__("half of {0} GB", Math.round(d.memoryMB / 1024))}`, __("such as 8GB · ")],
  ["swap", __("Swap"), () => __("a quarter of it"), __("such as 2GB, 0: none · ")],
];

const dsRunning = () => (dk.containers || []).filter((c) => c.state === "running").length;
// Rıhtım's own engine is this computer's, also where Docker Desktop has the usual address (enginecopy.js).
const dsIsRemote = () => typeof CTX !== "undefined" && CTX.active && CTX.active.type && CTX.active.type !== "local" && !/\/pipe\/rihtim_engine$/i.test(CTX.active.host || "");
const dsEngineLabel = (d) => (!d ? __("Docker Engine") : d.kind === "desktop" ? __("Docker Desktop") : d.kind === "rancher" ? "Rancher Desktop" : d.kind === "own" ? __("Rıhtım's Docker engine") : d.kind === "wsl" ? (d.distro ? __("Docker in {0}", d.distro) : __("WSL 2 Engine")) : __("Docker Engine"));

// Rıhtım stops and starts Docker Desktop and the engines of this computer, not one something else runs.
const dsControls = (d) => !!d && d.kind !== "none" && d.kind !== "other" && !d.distroError;

// Where two Dockers of this computer can be taken for each other (engine.go).
async function dkLoadNotes() {
  try { dk.notes = (await api().DockerNotes()) || []; } catch (e) { dk.notes = []; }
}

function dockerNotesHTML() {
  if (dsIsRemote()) return "";
  const os = (dk.info && dk.info.os) || __("another engine");
  const text = {
    "desktop-too": __("Docker Desktop runs as well, but Rıhtım is connected to another engine: <b>{0}</b>. The containers here, and Stop, are that one's.", esc(os)),
    "cli-elsewhere": __("The <span class=\"mono\">docker</span> command speaks to another engine than Rıhtım: what you start in a terminal is not listed here. <span class=\"mono\">docker context ls</span> shows which one it uses."),
  };
  return (typeof oeNewHTML === "function" ? oeNewHTML() : "") + (dk.notes || []).filter((n) => text[n.kind]).map((n) => `<div class="note warn small" data-dk-note="${esc(n.kind)}" style="margin-bottom:10px">${text[n.kind]}</div>`).join("");
}

async function dsLoad() {
  // Rıhtım's own files are read at once: they do not wait for the engine's settings, which take longer.
  const rest = Promise.all([
    typeof dkLoadDomains === "function" && dkLoadDomains(),
    typeof grLoad === "function" && grLoad(),
    typeof rgLoad === "function" && rgLoad(),
  ]);
  const engine = dk.engine;
  try {
    const data = await api().DockerSettings();
    if (engine === dk.engine) { ds.data = data; ds.error = ""; dsPrune(); }
  } catch (e) {
    if (engine === dk.engine) ds.error = String(e);
  }
  await rest;
  const paint = () => { if (state.view === "docker" && dk.tab === "settings") paintSettings(); };
  // Docker's backend may take its time to tell of the disk image: the rest does not wait for it.
  const storage = dsLoadStorage();
  paint();
  await storage;
  paint();
}

function dsPrune() {
  const d = ds.data, e = ds.edit;
  if (!d) return;
  for (const k of Object.keys(e.wsl)) {
    if (d.wsl && e.wsl[k] === d.wsl[k]) delete e.wsl[k];
  }
  if (e.daemon !== null && e.daemon.trim() === (d.daemon || "").trim()) e.daemon = null;
}

function dsChanges() {
  const d = ds.data;
  if (!d) return [];
  return [
    ...DS_WSL.filter(([k]) => k in ds.edit.wsl).map(([k, label]) => ({
      label: `${__("WSL 2: {0}", label)}`,
      from: (d.wsl && d.wsl[k]) || "default",
      to: ds.edit.wsl[k] || "default",
    })),
    ...(ds.edit.daemon !== null ? [{ label: "daemon.json", from: "", to: __("edited") }] : []),
  ];
}

function dsReset() {
  ds.edit = { wsl: {}, daemon: null };
}

function settingsToolbarHTML() {
  const d = ds.data;
  const remote = dsIsRemote();
  if (remote) {
    return `<span class="ctx-badge ${envBadgeClass(CTX.active.environment)}">${envBadgeLabel(CTX.active.environment)}</span>
      <span>${__("Active environment:")} <b>${esc(CTX.active.name)}</b> <span class="mono small dim">(${esc(CTX.active.host)})</span></span>
      <span class="spacer"></span>
      <span class="dim small">${__("Engine daemon.json &amp; WSL apply to the local host; Guardrails apply to the active engine.")}</span>`;
  }
  if (!d || d.kind === "none") return "";
  if (!dsControls(d)) return `<span class="dot ${d.running ? "docker" : ""}"></span><span>${__("Docker at {0}", `<span class="mono small">${esc(d.host)}</span>`)}</span>
    <span class="spacer"></span><span class="dim small">${__("Rıhtım cannot start or stop this engine")}</span>`;
  const n = dsChanges().length, busy = ds.task ? "disabled" : "";
  return `<span class="dot ${d.running ? "docker" : ""}"></span>
    <span>${dsEngineLabel(d)} ${ds.task ? `<span class="dim">· ${esc(__(ds.task))}… <button class="link" data-view="activity">${__("Activity")}</button></span>` : d.running ? __("runs") : __("is stopped")}</span>
    ${d.running
      ? `<button class="btn" data-ds-engine="restart" ${busy}>${IC.restart}${__("Restart")}</button><button class="btn danger" data-ds-engine="stop" ${busy}>${IC.stop}${__("Stop")}</button>`
      : `<button class="btn primary" data-ds-engine="start" ${busy}>${IC.play}${__("Start")}</button>`}
    <span class="spacer"></span>
    ${n ? `<span class="dim small">${__("{0} change", n)}${n > 1 ? "s" : ""}</span><button class="btn" data-ds-discard ${busy}>${__("Discard")}</button>` : ""}
    <button class="btn primary" data-ds-apply ${n && !ds.task ? "" : "disabled"} title="${d.running ? __("Restarts engine to apply daemon.json / WSL changes") : __("Saved for next start")}">${d.running ? __("Apply and restart…") : __("Save")}</button>`;
}

function dsWSLHTML(d) {
  const others = (d.distros || []).filter((x) => x.running).map((x) => x.name);
  return `<div class="card"><h2>${__("WSL 2 Resources <span class=\"hint\">CPU, memory and swap in .wslconfig</span>")}</h2>
    ${DS_WSL.map(([k, label, byDefault, how]) => {
      const edited = k in ds.edit.wsl;
      const v = edited ? ds.edit.wsl[k] : (d.wsl[k] || "");
      return `<div class="ds-field"><label class="ds-row"><span>${label}</span><input type="text" class="ds-num" data-ds-wsl="${k}" value="${esc(v)}" placeholder="${__("default")}" spellcheck="false"><span class="dim small">${how}${__("empty: {0}", esc(byDefault(d)))}</span></label>${edited ? ` <span class="tag on">${__("changed")}</span>` : ""}</div>`;
    }).join("")}
    <div class="small dim ds-help" style="margin-left:0">${__("Kept in <span class=\"mono\">{0}</span>. Saving shuts down WSL{1} so the limits take effect.", esc(d.paths.wsl), others.length ? ` ${__("(including <b>{0}</b>)", esc(others.join(", ")))}` : "")}</div></div>`;
}

// Docker Desktop's disk image and the folders it shares, which its own backend tells and changes.
async function dsLoadStorage() {
  ds.storage = null; ds.storageError = "";
  if (!ds.data || ds.data.kind !== "desktop" || !ds.data.running || dsIsRemote()) return;
  try { ds.storage = await api().DockerStorage(); } catch (e) { ds.storageError = String(e); }
}

function dsStorageHTML(d) {
  if (d.kind !== "desktop") return "";
  const s = ds.storage, busy = ds.task ? "disabled" : "";
  const body = ds.storageError ? `<div class="note error">${esc(ds.storageError)}</div>`
    : !d.running ? `<div class="dim small">${__("Start Docker to see them.")}</div>`
      : !s ? loadingNote()
        : `${s.folder ? `<div class="ds-field"><div class="ds-row"><span>${__("Disk image")}</span><span class="mono small selectable">${esc(s.folder)}</span><span class="dim small">${bytes(s.size)}</span>
            <button class="btn small-btn" data-ds-move ${busy}>${__("Move…")}</button></div></div>` : ""}
          ${s.sharesAll ? `<div class="ds-field"><div class="ds-row"><span>${__("Shared folders")}</span><span class="dim small">${__("With WSL 2 containers can mount every folder of this computer: there is no list to keep.")}</span></div></div>`
            : `<div class="ds-field"><span>${__("Shared folders")}</span> <span class="dim small">${__("containers can mount these, and what is in them")}</span>
              ${s.shares.map((p) => `<div class="ds-row ds-share"><span class="mono small selectable">${esc(p)}</span><button class="icon-btn danger" data-ds-unshare="${esc(p)}" title="${__("Stop sharing it")}" ${busy}>${IC.trash}</button></div>`).join("") || `<div class="dim small">${__("none")}</div>`}
              <button class="btn small-btn" data-ds-share ${busy}>${IC.plus}${__("Share a folder…")}</button></div>`}`;
  return `<div class="card"><h2>${__("Disk image and shared folders")} <span class="hint">Docker Desktop</span></h2>${body}</div>`;
}

async function dsMoveDisk() {
  const dir = await api().ChooseFolder(__("The folder Docker's disk image goes to"));
  if (!dir) return;
  let target;
  try { target = await api().CheckDockerDisk(dir); } catch (e) { return toast(__("Not moved"), String(e), "error"); }
  const n = dsRunning();
  if (!(await askConfirm(__("Move Docker's disk image?"), `${__("Docker stops, moves {0} to {1} and starts again: every image, container and volume is in it. A big one takes minutes; do not turn the computer off meanwhile.", bytes(ds.storage.size), target)}

${n ? __("{0} running containers stop, and are started again afterwards. Back up what you cannot lose first.", n) : __("Back up what you cannot lose first.")}`, { ok: __("Move"), danger: true }))) return;
  return dsRun("Move Docker's disk image", () => api().MoveDockerDisk(dir, true));
}

async function dsSetShares(list) {
  if (!(await askConfirm(__("Change the shared folders?"), __("Docker may restart for it; the containers that run are started again."), { ok: __("Change"), danger: false }))) return;
  return dsRun("Change Docker's shared folders", () => api().SetDockerShares(list, true));
}

// Local domains: the proxy giving each running container a name under .localhost (domains.go).
function domainsHTML() {
  const s = dk.dom;
  if (!s) return "";
  const n = new Set((dk.domains || []).map((d) => d.id)).size;
  const state = !s.on ? `<span class="tag">${__("off")}</span>`
    : s.listening ? `<span class="tag on">127.0.0.1:${s.port}</span>` : `<span class="tag warnt">${__("not listening")}</span>`;
  return `<div class="card" id="dom-card"><h2>${__("Local domains <span class=\"hint\">a name under .localhost for each running container</span> {0}", state)}</h2>
    ${s.error ? `<div class="note error small" style="margin-bottom:10px">${esc(s.error)}</div>` : ""}
    <div class="ds-field"><label class="check"><input type="checkbox" id="dom-on" ${s.on ? "checked" : ""}> ${__("Give running containers a name")}</label></div>
    <div class="ds-field"><label class="ds-row"><span>${__("Port")}</span><input type="text" class="ds-num" id="dom-port" value="${s.port}" spellcheck="false" ${s.on ? "" : "disabled"}><span class="dim small">${__("of this computer's loopback · 80 makes the links shortest, if no workspace gateway uses it")}</span></label>
      <button class="btn small-btn" data-dom-apply ${s.on ? "" : "disabled"}>${__("Apply")}</button></div>
    <div class="small dim ds-help" style="margin-left:0">
      ${__("<span class=\"mono\">service.project.localhost</span> and <span class=\"mono\">container.localhost</span> lead to the container's HTTP port: the port it publishes{0}.", dk.domainsDirect ? __(", or its own address when it publishes none") : __(" (the engine runs in a VM or elsewhere: a container gets a name once it publishes a port)"))}
      ${__("Browsers send every name under .localhost to this computer by themselves. The label <span class=\"mono\">rihtim.domain=shop</span> adds shop.localhost, <span class=\"mono\">rihtim.domain.port=8080</span> picks the port.")}
      ${s.listening ? `<button class="link small" data-open="http://localhost:${s.port}/">${__("Every name ({0} container{1}) ↗", n, n === 1 ? "" : "s")}</button>` : ""}</div></div>`;
}

async function domSet(on, port) {
  try {
    dk.dom = await api().SetDomains(on, port);
    if (dk.dom.error) toast(__("Local domains"), dk.dom.error, "error");
    else toast(on ? `${__("Local domains on port {0}", dk.dom.port)}` : __("Local domains off"), on ? `Such as http://name.localhost${dk.dom.port === 80 ? "" : ":" + dk.dom.port}/` : "");
  } catch (e) {
    toast(__("Not changed"), String(e), "error");
  }
  paintSettings();
}

function domApply() {
  const el = $("#dom-port");
  const port = Number((el && el.value.trim()) || 0);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return toast(__("Not changed"), __("A port is a number from 1 to 65535."), "error");
  return domSet(true, port);
}

document.addEventListener("change", (ev) => {
  if (ev.target.id === "dom-on") domSet(ev.target.checked, dk.dom ? dk.dom.port : 0);
});
document.addEventListener("keydown", (ev) => {
  if (ev.target.id === "dom-port" && ev.key === "Enter") { ev.preventDefault(); domApply(); }
});

function settingsHTML() {
  const d = ds.data;
  const remote = dsIsRemote();
  const gr = typeof guardrailsHTML === "function" ? guardrailsHTML() : "";
  const rg = typeof registriesHTML === "function" ? registriesHTML() : "";
  if (remote && dk.local) {
    // This computer's own engine, reached by an address (WSL's, a port): not another computer.
    return `<div class="note info">${__("Connected to this computer's engine by its address, as <b>{0}</b> (<span class=\"mono\">{1}</span>). <code>daemon.json</code> and <code>.wslconfig</code> are edited where that engine runs; Production Guardrails below watch over it.", esc(CTX.active.name), esc(CTX.active.host))}</div>${domainsHTML()}${rg}${gr}`;
  }
  if (remote) {
    return `<div class="note info">${__("Connected to remote environment <b>{0}</b> (<span class=\"mono\">{1}</span>). Local <code>daemon.json</code> and <code>.wslconfig</code> controls are hidden for remote engines; Production Guardrails below monitor and protect the active engine.", esc(CTX.active.name), esc(CTX.active.host))}</div>${domainsHTML()}${rg}${gr}`;
  }
  if (!d) return ds.error ? `<div class="note error">${esc(ds.error)}</div>` : `${loadingNote(__("Reading engine configuration…"))}`;

  const daemon = ds.edit.daemon !== null ? ds.edit.daemon : (d.daemon || "");
  const rot = dk.logRotation;
  const rotTag = rot ? (rot.configured ? `<span class="tag on">${__("log rotation ok")}</span>` : `<span class="tag warnt">${__("log rotation missing")}</span>`) : "";

  const own = typeof oeHTML === "function" ? oeHTML(dk.error || dk.infoError) : "";
  return `${own}${dockerNotesHTML()}${ds.slow && d.kind === "desktop" ? `<div class="note warn small" data-ds-slow style="margin-bottom:10px">${__("Docker Desktop does not answer yet. If its own window shows an error, press <b>Quit</b> there, cancel this task on Activity and start it again. <b>Reset to factory defaults</b> there deletes every image, container and volume.")}</div>` : ""}${ds.error ? `<div class="note error">${esc(ds.error)}</div>` : ""}
    ${d.distroError && !own ? `<div class="note error">${esc(d.distroError)}</div>` : ""}
    ${ds.failed ? `<div class="note error">${esc(ds.failed)}</div>` : ""}
    ${d.paths && d.paths.daemon ? `<div class="card"><h2>${__("Docker Engine <span class=\"hint\">daemon.json · log rotation, registry mirrors, DNS, address pools</span> {0}", rotTag)}</h2>
      ${rot && !rot.configured ? `<div class="note warn small" style="margin-bottom:10px;display:flex;align-items:center;gap:10px">
        <span>${esc(rot.warning)}</span>
        <span style="flex:1"></span>
        ${d.daemonWritable ? `<button class="btn small-btn" data-ds-add-logrot>${__("＋ Add log rotation defaults (10m × 3)")}</button>` : ""}
      </div>` : ""}
      <div class="ds-daemon">${codeEditor({ id: "ds-daemon", text: daemon, lang: "json", readonly: !d.daemonWritable })}</div>
      <div class="small dim ds-help"><span class="mono">${d.distro ? `${esc(d.distro)}: ` : ""}${esc(d.paths.daemon)}</span>${d.daemonWritable ? __(" · validated JSON; previous file is backed up before applying") : __(" · administrator permission required; edit with sudo and restart Docker")}${d.paths.backups ? ` · <button class="link small" data-reveal="${esc(d.paths.backups)}">${__("backups")}</button>` : ""}</div></div>` : ""}
    ${d.wsl ? dsWSLHTML(d) : ""}
    ${dsStorageHTML(d)}
    ${d.kind === "own" && typeof oeSettingsHTML === "function" ? oeSettingsHTML() : ""}
    ${typeof ecCardHTML === "function" ? ecCardHTML() : ""}
    ${domainsHTML()}
    ${rg}
    ${gr}`;
}

function paintSettings() {
  const inner = $("#dk-inner");
  if (!inner || dk.tab !== "settings") return;
  const a = document.activeElement;
  const focusId = a && a.id ? a.id : "";
  const wslKey = a && a.dataset ? a.dataset.dsWsl : "";
  inner.innerHTML = settingsHTML();
  inner._painted = null; // paintDocker's last HTML is no longer what the tab shows
  inner.inert = !!ds.task;
  if (focusId && document.getElementById(focusId)) document.getElementById(focusId).focus();
  else if (wslKey) {
    const again = inner.querySelector(`[data-ds-wsl="${wslKey}"]`);
    if (again) again.focus();
  }
  renderToolbar();
}

function dsEdit(kind, key, value, original) {
  if (value === original) delete ds.edit[kind][key];
  else ds.edit[kind][key] = value;
}

function applyLogRotationDefaults() {
  const d = ds.data || {};
  const raw = ds.edit.daemon !== null ? ds.edit.daemon : (d.daemon || "");
  let obj = {};
  if (raw.trim()) {
    try {
      obj = JSON.parse(raw);
    } catch (e) {
      return toast(__("Invalid daemon.json"), __("Fix JSON syntax before inserting log rotation defaults."), "error");
    }
  }
  if (!obj || typeof obj !== "object" || Array.isArray(obj)) obj = {};
  if (!obj["log-driver"]) obj["log-driver"] = "json-file";
  obj["log-opts"] = Object.assign({}, obj["log-opts"] || {}, { "max-size": "10m", "max-file": "3" });
  ds.edit.daemon = JSON.stringify(obj, null, 2) + "\n";
  paintSettings();
  toast(__("Log rotation defaults added"), __("Review daemon.json and click Apply / Save."));
}

document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (t.id === "ds-daemon") {
    ds.edit.daemon = t.value === (ds.data && ds.data.daemon) ? null : t.value;
    return renderToolbar();
  }
  if (t.type === "text" && t.dataset.dsWsl) {
    dsEdit("wsl", t.dataset.dsWsl, t.value.trim(), (ds.data && ds.data.wsl && ds.data.wsl[t.dataset.dsWsl]) || "");
    renderToolbar();
  }
});

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-ds-engine],[data-ds-discard],[data-ds-apply],[data-ds-add-logrot],[data-dom-apply],[data-ds-move],[data-ds-share],[data-ds-unshare]");
  if (!el || el.disabled) return;
  if (el.dataset.dsMove !== undefined) return dsMoveDisk();
  if (el.dataset.dsUnshare) return dsSetShares(ds.storage.shares.filter((p) => p !== el.dataset.dsUnshare));
  if (el.dataset.dsShare !== undefined) {
    const dir = await api().ChooseFolder(__("A folder containers can mount"));
    return dir ? dsSetShares([...ds.storage.shares, dir]) : undefined;
  }
  if (el.dataset.domApply !== undefined) return domApply();
  if (el.dataset.dsAddLogrot !== undefined) return applyLogRotationDefaults();
  if (el.dataset.dsDiscard !== undefined) { dsReset(); ds.failed = ""; return paintSettings(); }
  if (el.dataset.dsApply !== undefined) return dsApply();
  const action = el.dataset.dsEngine;
  if (action === "stop") {
    const n = dsRunning();
    if (!(await askConfirm(`${__("Stop {0}?", dsEngineLabel(ds.data))}`, `${n ? `${__("{0} running container(s) will stop", n)}` : __("No container is running")}${__(". Nothing is deleted.")}${ds.data.kind === "wsl" ? ` ${__("Only this engine stops: WSL, and Docker Desktop if it runs, stay as they are.")}` : ""}`))) return;
  }
  let again = false;
  if (action === "restart") {
    const r = await dsAsk([]);
    if (!r) return;
    again = r.again;
  }
  return dsRun({ start: "Start Docker", stop: "Stop Docker", restart: "Restart Docker" }[action], () => api().DockerEngine(action, again));
});

async function dsApply() {
  const e = ds.edit;
  const change = {
    settings: {},
    distros: {},
    daemon: e.daemon,
    wsl: Object.keys(e.wsl).length ? { ...ds.data.wsl, ...e.wsl } : null,
    startAgain: false,
  };
  try { await api().CheckDockerSettings(change); } catch (err) { return toast(__("Not changed"), String(err), "error"); }
  if (ds.data.running) {
    const r = await dsAsk(dsChanges());
    if (!r) return;
    change.startAgain = r.again;
  }
  return dsRun(DS_TASKS[0], () => api().ApplyDockerSettings(change));
}

async function dsRun(title, start) {
  ds.failed = "";
  ds.task = title;
  clearTimeout(ds.timer);
  if (DS_STARTS.includes(title)) ds.timer = setTimeout(() => { ds.slow = !!ds.task; paintSettings(); }, DS_SLOW);
  if ($("#banner")?.dataset.kind === "docker") setBanner("");
  paintSettings();
  try { await start(); } catch (e) { ds.task = ""; paintSettings(); toast(__("Could not start"), String(e), "error"); }
}

function dsAsk(changes) {
  return new Promise((resolve) => {
    const n = dsRunning();
    const others = Object.keys(ds.edit.wsl).length && changes.length ? (ds.data.distros || []).filter((x) => x.running).map((x) => x.name) : [];
    const el = document.createElement("div");
    el.className = "modal-back";
    el.innerHTML = `<div class="modal sw-modal">
      <h2>${changes.length ? `${__("Apply changes and restart {0}?", dsEngineLabel(ds.data))}` : `${__("Restart {0}?", dsEngineLabel(ds.data))}`}</h2>
      ${changes.length ? `<div class="sw-block ds-changes"><table class="grid">${changes.map((c) => `<tr><td>${esc(c.label)}</td><td class="mono small">${c.from ? `<span class="dim">${esc(c.from)} →</span> ` : ""}<b>${esc(c.to)}</b></td></tr>`).join("")}</table></div>` : ""}
      <div class="sw-block warn"><div class="sw-title"><span class="hi-icon">!</span><b>${n ? `${__("{0} running container{1} will stop", n, n > 1 ? "s" : "")}` : `${__("{0} restarts", dsEngineLabel(ds.data))}`}</b></div>
        <p>${__("{0} stops briefly and starts again with the updated configuration. No container, image or volume is deleted.", dsEngineLabel(ds.data))}</p>
        ${others.length ? `<p>${__("WSL stops too: save open work in <b>{0}</b>.", esc(others.join(", ")))}</p>` : ""}
        ${n ? `<label class="check"><input type="checkbox" id="ds-again" checked> ${__("Start {0} again afterwards", n > 1 ? `${__("those {0} containers", n)}` : __("it"))}</label>` : ""}</div>
      <div class="row sw-actions"><button class="btn" data-ds-ask="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
        <button class="btn primary" data-ds-ask="go">${changes.length ? __("Apply and restart") : __("Restart")}</button></div>
    </div>`;
    document.body.appendChild(el);
    const done = (v) => { el.remove(); document.removeEventListener("keydown", onKey, true); resolve(v); };
    const onKey = (ev) => { if (ev.key === "Escape") { ev.stopPropagation(); done(null); } };
    document.addEventListener("keydown", onKey, true);
    el.addEventListener("click", (ev) => {
      if (ev.target === el) return done(null);
      const b = ev.target.closest("[data-ds-ask]");
      if (!b) return;
      const again = el.querySelector("#ds-again");
      done(b.dataset.dsAsk === "go" ? { again: !!again && again.checked } : null);
    });
    el.querySelector('[data-ds-ask="cancel"]').focus();
  });
}

window.addEventListener("DOMContentLoaded", () => {
  window.runtime.EventsOn("task:done", (t) => {
    if (!t || !DS_TASKS.includes(t.title)) return;
    ds.task = "";
    ds.slow = false;
    clearTimeout(ds.timer);
    if (DS_STARTS.includes(t.title) || t.title === "Stop Docker") ds.stopped = t.title === "Stop Docker" && !t.error;
    ds.failed = t.error && t.error !== "cancelled" ? t.error : "";
    if (!t.error && t.title === DS_TASKS[0]) dsReset();
    dk.info = null; dk.df = null; dk.objects = null; dk.networks = null;
    dsLoad();
    dkLoadNotes().then(() => paintDocker());
    dkPoll();
  });
});
