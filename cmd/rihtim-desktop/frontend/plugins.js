// Extensions: the catalog's services every workspace can use (AKHQ…). They run in a project of their
// own (rihtim-common) and follow the open workspace: AKHQ connects to its Kafka, found in its compose
// project or given here for it, and to the brokers added by hand, which no workspace change touches.

const EXT = {
  list: null,       // [Status] (plugins.Status)
  loading: false,
  open: {},         // id -> the settings are open
  ws: {},           // id -> draft of the workspace's Kafka given by hand
  manual: {},       // id -> draft of the brokers added by hand
  port: {},         // id -> draft of the port
  health: {},       // id -> { name -> Health } as AKHQ last answered; absent: not asked yet
  probing: {},      // id -> a probe is under way
  probeTries: {},   // id -> probes in a row while AKHQ is still starting
};

const EXT_STATE = {
  running: ["on", "running"],
  created: ["", "starting"],
  stopped: ["", "stopped"],
  waiting: ["warnt", "waiting for Kafka"],
  absent: ["", "not installed"],
};
const EXT_KIND = {
  auto: ["host", "found in the workspace", "Found in the open workspace's compose project; follows the workspace"],
  workspace: ["warnt", "given for this workspace", "Given by hand for the open workspace; the other workspaces are not affected"],
  manual: ["", "added by hand", "Always connected, whichever workspace is open"],
};
const PROTOCOLS = ["PLAINTEXT", "SSL", "SASL_PLAINTEXT", "SASL_SSL"];
const MECHANISMS = ["PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"];

async function loadExtensions() {
  EXT.loading = true;
  try { EXT.list = (await api().Extensions()) || []; } catch (e) { EXT.list = []; toast("Could not read the extensions", String(e), "error"); }
  EXT.loading = false;
  for (const x of EXT.list) {
    if (x.installed && x.state === "running" && (x.connections || []).length) { EXT.probeTries[x.id] = 0; extProbe(x.id); }
    else { delete EXT.health[x.id]; }
  }
}

// extProbe asks AKHQ whether it reaches each connection's Kafka. While AKHQ is still starting it is
// asked again a few seconds later, for up to about two minutes.
async function extProbe(id) {
  if (EXT.probing[id]) return;
  EXT.probing[id] = true;
  let list = [];
  try { list = (await api().ExtensionHealth(id)) || []; } catch (e) { list = []; }
  EXT.probing[id] = false;
  const by = {};
  list.forEach((h) => { by[h.name] = h; });
  EXT.health[id] = by;
  if (state.view === "extensions") paintExtensions();
  if (list.some((h) => h.starting) && (EXT.probeTries[id] = (EXT.probeTries[id] || 0) + 1) < 40) {
    setTimeout(() => { const x = extFind(id); if (x && x.state === "running" && state.view === "extensions") extProbe(id); }, 3000);
  }
}

// extHealthTag: "connected · 3 topics", "cannot reach Kafka" or "checking…" for a connection.
function extHealthTag(x, c) {
  if (x.state !== "running") return "";
  const h = (EXT.health[x.id] || {})[c.name];
  if (!h) return `<span class="tag" title="Asking AKHQ whether it reaches this Kafka">checking…</span>`;
  if (h.ok) return `<span class="tag on" title="AKHQ lists this Kafka's topics (internal topics left out)">● connected · ${h.topics} topic${h.topics === 1 ? "" : "s"}</span>`;
  if (h.starting) return `<span class="tag" title="${esc(h.error || "")}">AKHQ is starting…</span>`;
  return `<span class="tag bad" title="${esc(h.error || "")}">✕ cannot reach Kafka</span>`;
}

// extHealthSummary is one line for the card's top: every connection reached, or the first that is not.
function extHealthSummary(x) {
  const conns = x.connections || [];
  const by = EXT.health[x.id];
  if (x.state !== "running" || !conns.length || !by) return "";
  const hs = conns.map((c) => by[c.name]).filter(Boolean);
  if (!hs.length || hs.some((h) => h.starting)) return "";
  const bad = hs.filter((h) => !h.ok);
  if (!bad.length) {
    const n = hs.reduce((a, h) => a + h.topics, 0);
    return `<span class="tag on" title="AKHQ reaches every connection">connected · ${n} topic${n === 1 ? "" : "s"}</span>`;
  }
  return `<span class="tag bad" title="${esc(bad.map((h) => h.name + ": " + (h.error || "")).join("\n"))}">${bad.length === hs.length ? "not connected" : `${bad.length} of ${hs.length} not connected`}</span>`;
}

// Problems AKHQ gave for the connections it cannot reach, under the card.
function extHealthProblems(x) {
  const by = EXT.health[x.id];
  if (x.state !== "running" || !by) return "";
  const bad = (x.connections || []).map((c) => by[c.name]).filter((h) => h && !h.ok && !h.starting);
  return bad.map((h) => `<div class="note warn small">⚠ AKHQ cannot reach <span class="mono">${esc(h.name)}</span>: ${esc(h.error || "no answer")}</div>`).join("");
}

async function renderExtensions(main) {
  if (!EXT.list) {
    main.innerHTML = `<div class="head"><div class="title-row"><h1>Extensions</h1></div></div><div class="scroll"><div class="dim">Loading…</div></div>`;
    await loadExtensions();
    if (state.view !== "extensions") return;
  }
  paintExtensions(main);
}

function paintExtensions(main = $("#main")) {
  if (state.view !== "extensions" || !main) return;
  const keep = main.querySelector(".scroll");
  const top = keep ? keep.scrollTop : 0;
  main.innerHTML = `<div class="head"><div class="title-row"><h1>Extensions</h1>
      <span class="full-name">Shared services every workspace can use. They keep running when you switch workspaces.</span>
      <span class="spacer"></span>
      <button class="btn" data-ext="refresh" title="Read their state again">↻</button></div><div style="height:14px"></div></div>
    <div class="scroll" style="border-top:1px solid var(--border)">
      <div class="ext-grid">${(EXT.list || []).map(extCard).join("")}</div>
    </div>`;
  const sc = main.querySelector(".scroll");
  if (sc) sc.scrollTop = top;
}

function extCard(x) {
  const [cls, label] = EXT_STATE[x.state] || ["", x.state];
  const busy = (state.tasks || []).some((t) => t.running && (t.service === "ext:" + x.id || t.service === "extensions"));
  const conns = x.connections || [];
  const acts = !x.installed
    ? `<button class="btn primary" data-ext="install" data-id="${esc(x.id)}" ${busy ? "disabled" : ""}>Install</button>`
    : `${x.state === "running" ? `<button class="btn primary" data-ext="open" data-url="${esc(x.url)}" title="${esc(x.url)}">Open</button>` : ""}
       <button class="btn ${EXT.open[x.id] ? "on" : ""}" data-ext="settings" data-id="${esc(x.id)}">Settings</button>
       ${x.state === "stopped"
          ? `<button class="btn" data-ext="start" data-id="${esc(x.id)}" ${busy ? "disabled" : ""}>▶ Start</button>`
          : `<button class="btn" data-ext="stop" data-id="${esc(x.id)}" ${busy || x.state === "waiting" ? "disabled" : ""} title="Stop it and keep it stopped, whatever the workspace">■ Stop</button>`}
       <button class="btn danger" data-ext="uninstall" data-id="${esc(x.id)}" ${busy ? "disabled" : ""}>Uninstall</button>`;
  return `<div class="ext-card ${x.installed ? "installed" : ""}">
    <div class="ext-top"><span class="ext-name">${esc(x.name)}</span><span class="tag">${esc(x.version)}</span>
      <span class="spacer"></span>${busy ? `<span class="tag">working…</span>` : ""}${busy ? "" : extHealthSummary(x)}<span class="tag ${cls}">${x.state === "running" ? "● " : ""}${esc(label)}</span></div>
    <div class="dim">${esc(x.description)}</div>
    ${x.installed ? extConnections(x, conns) : extNeeds(x)}
    ${x.problem ? `<div class="note warn small">⚠ ${esc(x.problem)}</div>` : ""}
    ${busy ? "" : extHealthProblems(x)}
    ${x.installed && x.state === "waiting" && x.workspace && !EXT.open[x.id] ? extWorkspaceForm(x, true) : ""}
    <div class="row ext-acts">${acts}${x.installed && x.state === "running" ? `<span class="mono dim selectable">${esc(x.url)}</span>` : ""}</div>
    ${x.installed && EXT.open[x.id] ? extSettings(x) : ""}
  </div>`;
}

function extNeeds(x) {
  if (!(x.needs || []).includes("kafka")) return "";
  const found = x.found || [];
  if (!x.workspace) return `<div class="small dim">Connects to the open workspace's Kafka.</div>`;
  return found.length
    ? `<div class="small">Will connect to <b>${esc(x.workspace)}</b>'s Kafka: <span class="mono">${esc(found[0].bootstrap)}</span> <span class="dim">(on ${esc(found[0].network)})</span></div>`
    : `<div class="small dim">No Kafka was found in <b>${esc(x.workspace)}</b>: after installing, give its address or add a broker by hand.</div>`;
}

function extConnections(x, conns) {
  if (!conns.length) return "";
  return `<div class="ext-conns"><div class="small dim">Connected to</div>${conns.map((c) => {
    const [kcls, klabel, ktitle] = EXT_KIND[c.kind] || ["", c.kind, ""];
    const net = !c.network ? "" : c.networkMissing
      ? `<span class="tag warnt" title="The network ${esc(c.network)} is made when the workspace starts; AKHQ joins it then">waits for the workspace to start</span>`
      : c.attached ? `<span class="dim small" title="AKHQ is on this network">on ${esc(c.network)}</span>` : `<span class="tag warnt">joins ${esc(c.network)}</span>`;
    return `<div class="ext-conn"><span class="mono">${esc(c.name)}</span><span class="mono dim selectable">${esc(c.bootstrap)}</span>
      <span class="tag ${kcls}" title="${esc(ktitle)}">${esc(klabel)}</span>${net}${extHealthTag(x, c)}
      ${c.found ? `<span class="dim small">found: <span class="mono">${esc(c.found)}</span></span>` : ""}</div>`;
  }).join("")}</div>`;
}

// extWsBase is the workspace form as it opens: the address given for it, else the one found.
function extWsBase(x) {
  return Object.assign({ bootstrap: "", network: "", protocol: "PLAINTEXT", mechanism: "PLAIN", username: "", password: "", schemaRegistry: "" },
    x.workspaceKafka || {}, x.workspaceKafka ? {} : { network: (x.networks || [])[0] || "", bootstrap: (x.found || [])[0] ? x.found[0].bootstrap : "" });
}

// The form can be saved when it has an address and differs from what is in use. With nothing given
// by hand, the Kafka found is in use: saving the same address would change nothing.
function extWsCanSave(x, d) {
  if (!d || !(d.bootstrap || "").trim()) return false;
  const now = connOf(d), was = connOf(extWsBase(x));
  if (!x.workspaceKafka) {
    const f = (x.found || [])[0];
    if (!f) return true;
    return !(now.bootstrap === f.bootstrap && (!now.network || now.network === f.network) && now.protocol === (f.protocol || "PLAINTEXT") && !now.schemaRegistry);
  }
  return JSON.stringify(now) !== JSON.stringify(was);
}

// The brokers added by hand can be saved when the list differs from the one kept.
function extManualCanSave(x) {
  const draft = (EXT.manual[x.id] || []).map(connOf).filter((c) => c.bootstrap);
  return JSON.stringify(draft) !== JSON.stringify((x.manual || []).map(connOf));
}

function extSaveButtons(id) {
  const x = extFind(id);
  if (!x) return;
  const d = EXT.ws[id];
  document.querySelectorAll(`[data-ext="ws-save"][data-id="${id}"]`).forEach((b) => { b.disabled = !extWsCanSave(x, d); });
  document.querySelectorAll(`[data-ext="ws-manual"][data-id="${id}"]`).forEach((b) => { b.disabled = !(d && d.bootstrap.trim()); });
  document.querySelectorAll(`[data-ext="m-save"][data-id="${id}"]`).forEach((b) => { b.disabled = !extManualCanSave(x); });
}

// The workspace's Kafka given by hand: where none was found, or to correct the one found.
function extWorkspaceForm(x, inline) {
  const d = EXT.ws[x.id] || (EXT.ws[x.id] = extWsBase(x));
  const nets = Array.from(new Set([...(x.networks || []), d.network].filter(Boolean)));
  return `<div class="ext-form ${inline ? "inline" : ""}">
    ${inline ? `<div class="small"><b>${esc(x.workspace)}</b>'s Kafka</div>` : ""}
    <label class="field"><span>Bootstrap servers</span><input type="text" class="mono" data-extws="bootstrap" data-id="${esc(x.id)}" value="${esc(d.bootstrap)}" placeholder="kafka:29092" spellcheck="false"></label>
    <label class="field"><span>Docker network</span><select data-extws="network" data-id="${esc(x.id)}">
      <option value="">none (reached by its address)</option>${nets.map((n) => `<option ${n === d.network ? "selected" : ""}>${esc(n)}</option>`).join("")}</select></label>
    ${extSecurity(d, `data-extws`, x.id)}
    <div class="row"><button class="btn primary" data-ext="ws-save" data-id="${esc(x.id)}" ${extWsCanSave(x, d) ? "" : "disabled"} title="Nothing to save until the address or its settings change">Save for this workspace</button>
      ${inline ? `<button class="btn" data-ext="ws-manual" data-id="${esc(x.id)}" ${d.bootstrap.trim() ? "" : "disabled"} title="Keep it for every workspace instead">Add as a broker for every workspace</button>` : ""}
      ${x.workspaceKafka ? `<button class="btn" data-ext="ws-clear" data-id="${esc(x.id)}" title="Forget the address given here; the Kafka found in the workspace is used">Use the one found</button>` : ""}</div>
    <div class="small dim">Kept for the workspace <b>${esc(x.workspace)}</b> alone. A container reaches the broker by its container listener (<span class="mono">kafka:29092</span>), not by <span class="mono">localhost</span>.</div>
  </div>`;
}

function extSecurity(d, attr, id, i) {
  const idx = i === undefined ? "" : ` data-i="${i}"`;
  const sasl = (d.protocol || "").startsWith("SASL");
  return `<label class="field"><span>Security</span><select ${attr}="protocol" data-id="${esc(id)}"${idx}>${PROTOCOLS.map((p) => `<option ${p === (d.protocol || "PLAINTEXT") ? "selected" : ""}>${p}</option>`).join("")}</select></label>
    ${sasl ? `<label class="field"><span>SASL mechanism</span><select ${attr}="mechanism" data-id="${esc(id)}"${idx}>${MECHANISMS.map((p) => `<option ${p === (d.mechanism || "PLAIN") ? "selected" : ""}>${p}</option>`).join("")}</select></label>
      <label class="field"><span>User</span><input type="text" ${attr}="username" data-id="${esc(id)}"${idx} value="${esc(d.username || "")}" spellcheck="false"></label>
      <label class="field"><span>Password</span><input type="password" ${attr}="password" data-id="${esc(id)}"${idx} value="${esc(d.password || "")}"></label>` : ""}
    <label class="field"><span>Schema registry</span><input type="text" class="mono" ${attr}="schemaRegistry" data-id="${esc(id)}"${idx} value="${esc(d.schemaRegistry || "")}" placeholder="optional: http://schema-registry:8081" spellcheck="false"></label>`;
}

function extManualDraft(x) {
  return EXT.manual[x.id] || (EXT.manual[x.id] = (x.manual || []).map((c) => Object.assign({}, c)));
}

function extSettings(x) {
  const manual = extManualDraft(x);
  const port = EXT.port[x.id] !== undefined ? EXT.port[x.id] : String(x.port);
  return `<div class="ext-settings">
    <h2>Workspace connection <span class="hint">${x.workspace ? `follows the open workspace, now ${esc(x.workspace)}` : "no workspace is open"}</span></h2>
    ${!x.workspace ? "" : (x.found || []).length
      ? `<div class="small">Found in <b>${esc(x.workspace)}</b>: ${(x.found).map((f) => `<span class="mono">${esc(f.bootstrap)}</span> <span class="dim">(${esc(f.services.join(", "))} on ${esc(f.network)})</span>`).join("; ")}</div>`
      : `<div class="small dim">No Kafka was found in <b>${esc(x.workspace)}</b>'s compose project.</div>`}
    ${x.workspace ? extWorkspaceForm(x, false) : ""}

    <h2>Brokers added by hand <span class="hint">always connected; opening another workspace does not change them</span></h2>
    ${manual.map((c, i) => `<div class="ext-form manual">
      <label class="field"><span>Name</span><input type="text" class="mono" data-extm="name" data-id="${esc(x.id)}" data-i="${i}" value="${esc(c.name || "")}" spellcheck="false"></label>
      <label class="field"><span>Bootstrap servers</span><input type="text" class="mono" data-extm="bootstrap" data-id="${esc(x.id)}" data-i="${i}" value="${esc(c.bootstrap || "")}" placeholder="broker.example:9092" spellcheck="false"></label>
      ${extSecurity(c, "data-extm", x.id, i)}
      <div class="row"><span class="spacer" style="flex:1"></span><button class="btn danger" data-ext="m-remove" data-id="${esc(x.id)}" data-i="${i}">Remove</button></div>
    </div>`).join("")}
    <div class="row"><button class="btn" data-ext="m-add" data-id="${esc(x.id)}">＋ Add a broker</button>
      <button class="btn primary" data-ext="m-save" data-id="${esc(x.id)}" ${extManualCanSave(x) ? "" : "disabled"} title="Nothing to save until a broker is added, changed or removed">Save the brokers</button>
      <span class="small dim"><span class="mono">localhost</span> is this machine: AKHQ reaches it as <span class="mono">host.docker.internal</span>.</span></div>

    <h2>Advanced</h2>
    <label class="field"><span>Port on this machine</span><div class="row"><input type="number" min="1" max="65535" data-extport data-id="${esc(x.id)}" value="${esc(port)}" style="width:110px">
      <button class="btn" data-ext="port" data-id="${esc(x.id)}" ${String(port) === String(x.port) ? "disabled" : ""}>Change</button>
      <span class="small dim">127.0.0.1 only</span></div></label>
    ${x.config ? `<div class="small dim" style="margin:6px 0">application.yml, as Rıhtım writes it</div><pre class="ext-conf selectable">${esc(x.config)}</pre>` : ""}
  </div>`;
}

function extFind(id) { return (EXT.list || []).find((x) => x.id === id); }

async function extRefresh() {
  await loadExtensions();
  paintExtensions();
}

function connOf(d) {
  return {
    name: (d.name || "").trim(), bootstrap: (d.bootstrap || "").trim(), network: d.network || "",
    protocol: d.protocol || "PLAINTEXT", mechanism: (d.protocol || "").startsWith("SASL") ? (d.mechanism || "PLAIN") : "",
    username: (d.protocol || "").startsWith("SASL") ? d.username || "" : "", password: (d.protocol || "").startsWith("SASL") ? d.password || "" : "",
    schemaRegistry: (d.schemaRegistry || "").trim(),
  };
}

async function extCall(fn, ...args) {
  try { await api()[fn](...args); } catch (e) { toast("Could not do it", String(e), "error"); }
  await extRefresh();
}

document.addEventListener("click", async (ev) => {
  const b = ev.target.closest("[data-ext]");
  if (!b || state.view !== "extensions") return;
  const id = b.dataset.id;
  const x = extFind(id);
  switch (b.dataset.ext) {
    case "refresh": return extRefresh();
    case "install": return extCall("InstallExtension", id);
    case "open": return api().OpenURL(b.dataset.url);
    case "settings": EXT.open[id] = !EXT.open[id]; return paintExtensions();
    case "start": return extCall("SetExtensionRunning", id, true);
    case "stop": return extCall("SetExtensionRunning", id, false);
    case "uninstall":
      if (!(await api().Confirm("Uninstall " + (x ? x.name : id) + "?", "Its container and its settings (the brokers added by hand, the addresses given for workspaces) are removed."))) return;
      delete EXT.manual[id]; delete EXT.ws[id]; EXT.open[id] = false;
      return extCall("UninstallExtension", id);
    case "ws-save": {
      const c = connOf(EXT.ws[id] || {});
      if (!c.bootstrap || (x && !extWsCanSave(x, EXT.ws[id]))) return;
      delete EXT.ws[id];
      return extCall("SetExtensionWorkspaceKafka", id, c);
    }
    case "ws-clear": delete EXT.ws[id]; return extCall("SetExtensionWorkspaceKafka", id, null);
    case "ws-manual": {
      const c = connOf(EXT.ws[id] || {});
      if (!c.bootstrap) return;
      c.name = c.name || (x && x.workspace ? x.workspace : "kafka");
      c.network = "";
      const list = (x ? x.manual || [] : []).map(connOf).concat([c]);
      delete EXT.ws[id]; delete EXT.manual[id];
      return extCall("SetExtensionManual", id, list);
    }
    case "m-add": extManualDraft(x).push({ name: "", bootstrap: "", protocol: "PLAINTEXT" }); return paintExtensions();
    case "m-remove": extManualDraft(x).splice(Number(b.dataset.i), 1); return paintExtensions();
    case "m-save": {
      if (x && !extManualCanSave(x)) return;
      const list = extManualDraft(x).map(connOf).filter((c) => c.bootstrap);
      delete EXT.manual[id];
      return extCall("SetExtensionManual", id, list);
    }
    case "port": {
      const p = Number(EXT.port[id]);
      delete EXT.port[id];
      return extCall("SetExtensionPort", id, p);
    }
  }
});

function extInput(ev) {
  const el = ev.target;
  if (state.view !== "extensions") return;
  const id = el.dataset.id;
  if (el.dataset.extws) {
    const d = EXT.ws[id];
    if (!d) return;
    d[el.dataset.extws] = el.value;
    if (el.tagName === "SELECT" && el.dataset.extws === "protocol") return paintExtensions();
    extSaveButtons(id);
  } else if (el.dataset.extm) {
    const list = EXT.manual[id];
    if (!list || !list[Number(el.dataset.i)]) return;
    list[Number(el.dataset.i)][el.dataset.extm] = el.value;
    if (el.tagName === "SELECT" && el.dataset.extm === "protocol") return paintExtensions();
    extSaveButtons(id);
  } else if (el.dataset.extport !== undefined) {
    EXT.port[id] = el.value;
    const b = document.querySelector(`[data-ext="port"][data-id="${id}"]`);
    const x = extFind(id);
    if (b && x) b.disabled = String(el.value) === String(x.port) || !(Number(el.value) > 0);
  }
}
document.addEventListener("input", extInput);
document.addEventListener("change", (ev) => { if (ev.target.tagName === "SELECT") extInput(ev); });

// The extensions follow the workspace: read them again when a task ends, or another workspace opens.
window.addEventListener("DOMContentLoaded", () => {
  if (!window.runtime) return;
  const again = () => { if (state.view === "extensions") extRefresh(); else EXT.list = null; };
  on("task:done", again);
  on("task:start", () => { if (state.view === "extensions") paintExtensions(); });
});
