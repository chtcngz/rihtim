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
};

const DS_TASKS = ["Change Docker's settings", "Start Docker", "Stop Docker", "Restart Docker"];
const DS_WSL = [
  ["processors", __("Processors"), (d) => `${__("all {0}", d.threads)}`, ""],
  ["memory", __("Memory"), (d) => `${__("half of {0} GB", Math.round(d.memoryMB / 1024))}`, __("such as 8GB · ")],
  ["swap", __("Swap"), () => __("a quarter of it"), __("such as 2GB, 0: none · ")],
];

const dsRunning = () => (dk.containers || []).filter((c) => c.state === "running").length;
const dsIsRemote = () => typeof CTX !== "undefined" && CTX.active && CTX.active.type && CTX.active.type !== "local";
const dsEngineLabel = (d) => (!d ? __("Docker Engine") : d.kind === "desktop" ? __("Docker Desktop") : d.kind === "wsl" ? __("WSL 2 Engine") : __("Docker Engine"));

async function dsLoad() {
  if (typeof dkLoadDomains === "function") await dkLoadDomains();
  try {
    ds.data = await api().DockerSettings();
    ds.error = "";
    dsPrune();
  } catch (e) {
    ds.error = String(e);
  }
  if (typeof grLoad === "function") await grLoad();
  if (typeof rgLoad === "function") await rgLoad();
  if (state.view === "docker" && dk.tab === "settings") paintSettings();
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
  if (remote) {
    return `<div class="note info">${__("Connected to remote environment <b>{0}</b> (<span class=\"mono\">{1}</span>). Local <code>daemon.json</code> and <code>.wslconfig</code> controls are hidden for remote engines; Production Guardrails below monitor and protect the active engine.", esc(CTX.active.name), esc(CTX.active.host))}</div>${domainsHTML()}${rg}${gr}`;
  }
  if (!d) return ds.error ? `<div class="note error">${esc(ds.error)}</div>` : `${loadingNote(__("Reading engine configuration…"))}`;

  const daemon = ds.edit.daemon !== null ? ds.edit.daemon : (d.daemon || "");
  const rot = dk.logRotation;
  const rotTag = rot ? (rot.configured ? `<span class="tag on">${__("log rotation ok")}</span>` : `<span class="tag warnt">${__("log rotation missing")}</span>`) : "";

  return `${ds.error ? `<div class="note error">${esc(ds.error)}</div>` : ""}
    ${ds.failed ? `<div class="note error">${esc(ds.failed)}</div>` : ""}
    ${d.paths && d.paths.daemon ? `<div class="card"><h2>${__("Docker Engine <span class=\"hint\">daemon.json · log rotation, registry mirrors, DNS, address pools</span> {0}", rotTag)}</h2>
      ${rot && !rot.configured ? `<div class="note warn small" style="margin-bottom:10px;display:flex;align-items:center;gap:10px">
        <span>${esc(rot.warning)}</span>
        <span style="flex:1"></span>
        ${d.daemonWritable ? `<button class="btn small-btn" data-ds-add-logrot>${__("＋ Add log rotation defaults (10m × 3)")}</button>` : ""}
      </div>` : ""}
      <div class="ds-daemon">${codeEditor({ id: "ds-daemon", text: daemon, lang: "json", readonly: !d.daemonWritable })}</div>
      <div class="small dim ds-help"><span class="mono">${esc(d.paths.daemon)}</span>${d.daemonWritable ? __(" · validated JSON; previous file is backed up before applying") : __(" · administrator permission required; edit with sudo and restart Docker")}${d.paths.backups ? ` · <button class="link small" data-reveal="${esc(d.paths.backups)}">${__("backups")}</button>` : ""}</div></div>` : ""}
    ${d.wsl ? dsWSLHTML(d) : ""}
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
  const el = ev.target.closest("[data-ds-engine],[data-ds-discard],[data-ds-apply],[data-ds-add-logrot],[data-dom-apply]");
  if (!el || el.disabled) return;
  if (el.dataset.domApply !== undefined) return domApply();
  if (el.dataset.dsAddLogrot !== undefined) return applyLogRotationDefaults();
  if (el.dataset.dsDiscard !== undefined) { dsReset(); ds.failed = ""; return paintSettings(); }
  if (el.dataset.dsApply !== undefined) return dsApply();
  const action = el.dataset.dsEngine;
  if (action === "stop") {
    const n = dsRunning();
    if (!(await askConfirm(`${__("Stop {0}?", dsEngineLabel(ds.data))}`, `${n ? `${__("{0} running container(s) will stop", n)}` : __("No container is running")}${__(". Nothing is deleted.")}`))) return;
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
    ds.failed = t.error && t.error !== "cancelled" ? t.error : "";
    if (!t.error && t.title === DS_TASKS[0]) dsReset();
    dk.info = null; dk.df = null; dk.objects = null; dk.networks = null;
    dsLoad();
    dkPoll();
  });
});
