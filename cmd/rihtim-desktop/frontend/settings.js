// The Docker screen's Settings tab: what Docker Desktop has in its own settings window, the engine's
// daemon.json and what WSL is given, and stopping and starting Docker. Changes are collected here and
// made in one go, since Docker stops for them (internal/desktop). Its controls carry data-ds-*.
"use strict";

const ds = {
  data: null, error: "",
  // What was changed and not yet applied: setting -> value; distribution -> on; WSL's values; daemon.json.
  edit: { settings: {}, distros: {}, wsl: {}, daemon: null },
  failed: "",               // why the last change did not go through
  task: "",                 // the running task's title: nothing else starts meanwhile
};
const DS_TASKS = ["Change Docker's settings", "Start Docker", "Stop Docker", "Restart Docker"];
const DS_WSL = [
  ["processors", "Processors", (d) => `all ${d.threads}`, ""],
  ["memory", "Memory", (d) => `half of ${Math.round(d.memoryMB / 1024)} GB`, "such as 8GB · "],
  ["swap", "Swap", () => "a quarter of it", "such as 2GB, 0: none · "],
];

const dsFields = () => ((ds.data && ds.data.groups) || []).flatMap((g) => g.fields);
const dsField = (key) => dsFields().find((f) => f.key === key);
const dsValue = (f) => (f.key in ds.edit.settings ? ds.edit.settings[f.key] : f.value);
const dsRunning = () => (dk.containers || []).filter((c) => c.state === "running").length;
const dsEngine = () => (ds.data && ds.data.kind === "engine" ? "Docker Engine" : "Docker Desktop");

async function dsLoad() {
  try { ds.data = await api().DockerSettings(); ds.error = ""; dsPrune(); } catch (e) { ds.error = String(e); }
  if (state.view === "docker" && dk.tab === "settings") paintSettings();
}

// dsPrune drops the changes that are in the files already (made, but Docker did not come back in time).
function dsPrune() {
  const d = ds.data, e = ds.edit;
  for (const f of dsFields()) if (f.key in e.settings && e.settings[f.key] === f.value) delete e.settings[f.key];
  for (const x of d.distros || []) if (e.distros[x.name] === x.on) delete e.distros[x.name];
  for (const k of Object.keys(e.wsl)) if (d.wsl && e.wsl[k] === d.wsl[k]) delete e.wsl[k];
  if (e.daemon !== null && e.daemon.trim() === d.daemon.trim()) e.daemon = null;
}

// dsChanges lists what is changed, each as {label, from, to}.
function dsChanges() {
  const d = ds.data;
  if (!d) return [];
  const show = (f, v) => f.kind === "bool" ? ((f.invert ? !v : v) ? "on" : "off")
    : f.kind === "choice" ? (f.options.find((o) => o.value === v) || { label: v }).label
      : v === "" || v === null ? "empty" : `${v}${f.unit ? " " + f.unit.split(" ")[0] : ""}`;
  return [
    ...dsFields().filter((f) => f.key in ds.edit.settings).map((f) => ({ label: f.label, from: show(f, f.value), to: show(f, ds.edit.settings[f.key]) })),
    ...(d.distros || []).filter((x) => x.name in ds.edit.distros).map((x) => ({ label: `Docker in ${x.name}`, from: x.on ? "on" : "off", to: ds.edit.distros[x.name] ? "on" : "off" })),
    ...DS_WSL.filter(([k]) => k in ds.edit.wsl).map(([k, label]) => ({ label: `WSL: ${label}`, from: d.wsl[k] || "default", to: ds.edit.wsl[k] || "default" })),
    ...(ds.edit.daemon !== null ? [{ label: "daemon.json", from: "", to: "edited" }] : []),
  ];
}

function dsReset() { ds.edit = { settings: {}, distros: {}, wsl: {}, daemon: null }; }

// --- the view ----------------------------------------------------------------------------------------

function settingsToolbarHTML() {
  const d = ds.data;
  if (!d || d.kind === "none") return "";
  const n = dsChanges().length, busy = ds.task ? "disabled" : "";
  return `<span class="dot ${d.running ? "docker" : ""}"></span><span>${dsEngine()} ${ds.task ? `<span class="dim">· ${esc(ds.task)}… <button class="link" data-view="activity">Activity</button></span>` : d.running ? "runs" : "is stopped"}</span>
    ${d.running ? `<button class="btn" data-ds-engine="restart" ${busy}>↻ Restart</button><button class="btn danger" data-ds-engine="stop" ${busy}>■ Stop</button>`
      : `<button class="btn primary" data-ds-engine="start" ${busy}>▶ Start</button>`}
    <span class="spacer"></span>
    ${n ? `<span class="dim small">${n} change${n > 1 ? "s" : ""}</span><button class="btn" data-ds-discard ${busy}>Discard</button>` : ""}
    <button class="btn primary" data-ds-apply ${n && !ds.task ? "" : "disabled"} title="${d.running ? "Docker stops for it and starts again: you are asked first" : "Docker is stopped: used when it starts"}">${d.running ? "Apply and restart…" : "Save"}</button>`;
}

function dsFieldHTML(f) {
  const v = dsValue(f), edited = f.key in ds.edit.settings;
  const proxy = /^OverrideProxy/.test(f.key) && dsValue(dsField("ProxyHTTPMode")) !== "manual";
  const tags = `${edited ? `<span class="tag on">changed</span>` : !f.set ? `<span class="tag" title="Not in Docker's settings file: what Docker uses by itself">default</span>` : ""}`;
  const help = f.help ? `<div class="small dim ds-help">${esc(f.help)}</div>` : "";
  if (f.kind === "bool") {
    return `<div class="ds-field"><label class="check ds-check"><input type="checkbox" data-ds-set="${f.key}" ${(f.invert ? !v : v) ? "checked" : ""}> <span>${esc(f.label)}</span></label> ${tags}${help}
      ${f.warn && v ? `<div class="note warn small ds-warn">${esc(f.warn)}</div>` : ""}</div>`;
  }
  const input = f.kind === "choice"
    ? `<select data-ds-set="${f.key}">${f.options.map((o) => `<option value="${esc(o.value)}" ${o.value === v ? "selected" : ""}>${esc(o.label)}</option>`).join("")}</select>`
    : `<input type="text" class="${f.kind === "int" ? "ds-num" : "ds-text"}" data-ds-set="${f.key}" value="${esc(v ?? "")}" spellcheck="false" ${f.kind === "int" ? `inputmode="numeric"` : ""} ${proxy ? "disabled" : ""}>`;
  return `<div class="ds-field"><label class="ds-row ${proxy ? "off" : ""}"><span>${esc(f.label)}</span>${input}${f.unit ? `<span class="dim small">${esc(f.unit)}</span>` : ""}</label> ${tags}${help}</div>`;
}

function dsWSLHTML(d) {
  const others = (d.distros || []).filter((x) => x.running).map((x) => x.name);
  return `<div class="card"><h2>CPU and memory <span class="hint">of WSL 2, where Docker runs</span></h2>
    ${DS_WSL.map(([k, label, byDefault, how]) => {
      const edited = k in ds.edit.wsl, v = edited ? ds.edit.wsl[k] : d.wsl[k];
      return `<div class="ds-field"><label class="ds-row"><span>${label}</span><input type="text" class="ds-num" data-ds-wsl="${k}" value="${esc(v)}" placeholder="default" spellcheck="false"><span class="dim small">${how}empty: ${esc(byDefault(d))}</span></label>${edited ? ` <span class="tag on">changed</span>` : ""}</div>`;
    }).join("")}
    <div class="small dim ds-help">Kept in <span class="mono">${esc(d.paths.wsl)}</span>. A change here stops all of WSL${others.length ? `: <b>${esc(others.join(", "))}</b> too` : ""}.</div></div>`;
}

function dsDistrosHTML(d) {
  return `<div class="card"><h2>WSL integration <span class="hint">the docker command in these distributions</span></h2>
    ${(d.distros || []).length ? d.distros.map((x) => {
      const edited = x.name in ds.edit.distros, on = edited ? ds.edit.distros[x.name] : x.on;
      return `<div class="ds-field"><label class="check ds-check"><input type="checkbox" data-ds-distro="${esc(x.name)}" ${on ? "checked" : ""}> <span>${esc(x.name)}</span></label>
        ${x.default ? `<span class="tag">WSL's default</span>` : ""} ${edited ? `<span class="tag on">changed</span>` : ""}</div>`;
    }).join("") : `<div class="dim small">No WSL 2 distribution other than Docker's own.</div>`}</div>`;
}

function settingsHTML() {
  const d = ds.data;
  if (!d) return ds.error ? `<div class="note error">${esc(ds.error)}</div>` : `<div class="note">Reading Docker's settings…</div>`;
  if (d.kind === "none") return `<div class="note">Neither Docker Desktop nor Docker Engine was found on this computer.</div>`;
  const group = (g) => `<div class="card"><h2>${esc(g.name)}${g.note ? ` <span class="hint">${esc(g.note)}</span>` : ""}</h2>${g.fields.map(dsFieldHTML).join("")}</div>`;
  const groups = Object.fromEntries((d.groups || []).map((g) => [g.name, group(g)]));
  const daemon = ds.edit.daemon !== null ? ds.edit.daemon : d.daemon;
  return `${ds.error ? `<div class="note error">${esc(ds.error)}</div>` : ""}
    ${ds.failed ? `<div class="note error">${esc(ds.failed)}</div>` : ""}
    ${d.kind === "desktop" ? `<div class="ds-cols"><div>${groups.General}${groups["Docker's notifications"]}</div>
      <div>${d.wslEngine ? dsWSLHTML(d) : ""}${groups.Resources}${groups.Network}${d.wslEngine ? dsDistrosHTML(d) : ""}${groups.Kubernetes}</div></div>` : ""}
    <div class="card"><h2>Docker Engine <span class="hint">daemon.json: log rotation, registry mirrors, DNS, address pools, build cache limits…</span></h2>
      <div class="ds-daemon">${codeEditor({ id: "ds-daemon", text: daemon, lang: "json", readonly: !d.daemonWritable })}</div>
      <div class="small dim ds-help"><span class="mono">${esc(d.paths.daemon)}</span>${d.daemonWritable ? " · an option the engine does not know keeps it from starting: the file from before is kept" : " · only an administrator can write it; edit it with sudo, then Restart"}</div></div>
    ${d.kind === "desktop" ? `<div class="note small">Before a change, the files are copied to <button class="link" data-reveal="${esc(d.paths.backups)}">${esc(d.paths.backups)}</button>.
      Still in Docker Desktop's own window only: signing in, moving the disk image, builders, installing extensions and updates, and the factory reset.</div>` : ""}`;
}

function paintSettings() {
  const inner = $("#dk-inner");
  if (!inner || dk.tab !== "settings") return;
  // The control in use keeps the focus.
  const a = document.activeElement, sel = a && a.dataset ? ["dsSet", "dsWsl", "dsDistro"].map((k) => a.dataset[k] && [k, a.dataset[k]]).find(Boolean) : null;
  inner.innerHTML = settingsHTML();
  inner.inert = !!ds.task;
  if (sel) {
    const again = [...inner.querySelectorAll("input, select")].find((x) => x.dataset[sel[0]] === sel[1]);
    if (again) again.focus();
  }
  renderToolbar();
}

// --- changing ------------------------------------------------------------------------------------------

function dsEdit(kind, key, value, original) {
  if (value === original) delete ds.edit[kind][key]; else ds.edit[kind][key] = value;
}

document.addEventListener("input", (ev) => {
  const t = ev.target;
  if (t.id === "ds-daemon") {
    ds.edit.daemon = t.value === ds.data.daemon ? null : t.value;
    return renderToolbar();
  }
  if (t.type !== "text") return;
  if (t.dataset.dsWsl) dsEdit("wsl", t.dataset.dsWsl, t.value.trim(), ds.data.wsl[t.dataset.dsWsl]);
  else if (t.dataset.dsSet) {
    const f = dsField(t.dataset.dsSet), v = t.value.trim();
    // What is not a number goes as it is: Docker's side says what is wrong with it.
    dsEdit("settings", f.key, f.kind === "int" && /^\d+$/.test(v) ? Number(v) : v, f.value);
  } else return;
  renderToolbar();
});

document.addEventListener("change", (ev) => {
  const t = ev.target;
  if (t.dataset.dsDistro) dsEdit("distros", t.dataset.dsDistro, t.checked, ds.data.distros.find((x) => x.name === t.dataset.dsDistro).on);
  else if (t.dataset.dsSet && t.type !== "text") {
    const f = dsField(t.dataset.dsSet);
    dsEdit("settings", f.key, f.kind === "bool" ? (f.invert ? !t.checked : t.checked) : t.value, f.value);
  } else return;
  paintSettings();
});

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-ds-engine],[data-ds-discard],[data-ds-apply]");
  if (!el || el.disabled) return;
  if (el.dataset.dsDiscard !== undefined) { dsReset(); ds.failed = ""; return paintSettings(); }
  if (el.dataset.dsApply !== undefined) return dsApply();
  const action = el.dataset.dsEngine;
  if (action === "stop") {
    const n = dsRunning();
    if (!(await api().Confirm("Stop Docker?", `${n ? `The ${n} running containers stop with it` : "No container runs"}. Nothing is deleted.`))) return;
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
    settings: e.settings, distros: e.distros, daemon: e.daemon,
    wsl: Object.keys(e.wsl).length ? { ...ds.data.wsl, ...e.wsl } : null, startAgain: false,
  };
  try { await api().CheckDockerSettings(change); } catch (err) { return toast("Not changed", String(err), "error"); }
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
  try { await start(); } catch (e) { ds.task = ""; paintSettings(); toast("Could not start", String(e), "error"); }
}

// dsAsk says what a restart stops, and what it is for. Resolves to {again}, or null to leave Docker alone.
function dsAsk(changes) {
  return new Promise((resolve) => {
    const n = dsRunning();
    const others = Object.keys(ds.edit.wsl).length && changes.length ? ds.data.distros.filter((x) => x.running).map((x) => x.name) : [];
    const el = document.createElement("div");
    el.className = "modal-back";
    el.innerHTML = `<div class="modal sw-modal">
      <h2>${changes.length ? "Apply and restart Docker?" : "Restart Docker?"}</h2>
      ${changes.length ? `<div class="sw-block ds-changes"><table class="grid">${changes.map((c) => `<tr><td>${esc(c.label)}</td><td class="mono small">${c.from ? `<span class="dim">${esc(c.from)} →</span> ` : ""}<b>${esc(c.to)}</b></td></tr>`).join("")}</table></div>` : ""}
      <div class="sw-block warn"><div class="sw-title"><span class="hi-icon">!</span><b>${n ? `${n} running container${n > 1 ? "s" : ""} stop${n > 1 ? "" : "s"}` : "Docker is away for a minute"}</b></div>
        <p>${dsEngine()} quits and starts again; it usually takes a minute or two. No container, image or volume is deleted.</p>
        ${others.length ? `<p>WSL stops too: save what is open in <b>${esc(others.join(", "))}</b>.</p>` : ""}
        ${n ? `<label class="check"><input type="checkbox" id="ds-again" checked> Start ${n > 1 ? `those ${n} containers` : "it"} again afterwards</label>` : ""}</div>
      <div class="row sw-actions"><button class="btn" data-ds-ask="cancel">Cancel</button><span class="spacer" style="flex:1"></span>
        <button class="btn primary" data-ds-ask="go">${changes.length ? "Apply and restart" : "Restart"}</button></div>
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
