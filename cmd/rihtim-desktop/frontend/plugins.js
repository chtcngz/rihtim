// Extensions: the catalog's services every workspace can use (AKHQ, RedisInsight…). They run in a
// project of their own (rihtim-common) and follow the open workspace: AKHQ connects to its Kafka,
// RedisInsight to its Redis, found in its compose project or given here for it, and to the ones added
// by hand, which no workspace change touches.

const EXT = {
  list: null,       // [Status] (plugins.Status)
  pending: new Set(), // actions waiting for the backend to acknowledge them
  open: {},         // id -> the settings are open
  ws: {},           // id -> draft of the workspace's Kafka given by hand
  manual: {},       // id -> draft of the brokers added by hand
  port: {},         // id -> draft of the port
  health: {},       // id -> { name -> Health } as AKHQ (RedisInsight) last answered; absent: not asked yet
  probing: {},      // id -> a probe is under way
  probeTries: {},   // id -> probes in a row while the extension is still starting
  portErr: {},      // id -> why the port was refused
  portCheck: {},    // id -> {port, free, why, suggest}: the typed port, checked as it is typed
};

const extPortTimers = {};
const extProbeTimers = {};
let extLoadVersion = 0;

function resetExtensionWorkspace() {
  $("#studio-tools")?.close();
  $("#traffic-studio")?.close();
  extLoadVersion++;
  EXT.list = null;
  EXT.ws = {};
  EXT.health = {};
  for (const timer of Object.values(extProbeTimers)) clearTimeout(timer);
}

// The port is checked a moment after typing stops: free (green), or taken and why (red), with a
// free port near it to take.
function extCheckPort(id, value) {
  clearTimeout(extPortTimers[id]);
  delete EXT.portCheck[id];
  extPaintPortCheck(id);
  const x = extFind(id);
  const p = Number(value);
  if (!x || p === x.port || !validExtensionPort(value)) return;
  extPortTimers[id] = setTimeout(async () => {
    let r;
    try { r = await api().CheckExtensionPort(id, p); } catch (e) { return; }
    if (String(EXT.port[id]) !== String(value)) return; // typed on since
    EXT.portCheck[id] = r;
    extPaintPortCheck(id);
  }, 300);
}

function extPortCheckHTML(id) {
  const c = EXT.portCheck[id];
  const value = EXT.port[id];
  if (value !== undefined && !validExtensionPort(value)) return `<span class="small bad-text">${__("Enter a whole number from 1 to 65535.")}</span>`;
  if (!c || c.port !== Number(value)) return "";
  if (c.free) return `<span class="small" style="color:var(--green)">${__("● {0} is free", c.port)}</span>`;
  const why = (c.why || "taken").replace(/: choose another one$/, "");
  return `<span class="small" style="color:var(--red)">● ${esc(why.replace(/^./, (ch) => ch.toUpperCase()))}</span>
    ${c.suggest ? `<button class="btn" data-ext="port-suggest" data-id="${esc(id)}" data-port="${c.suggest}" title="${__("A free port near it")}">${__("Use {0}", c.suggest)}</button>` : ""}`;
}

function validExtensionPort(value) {
  return /^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= 65535;
}

function extCanMove(x, value) {
  const c = EXT.portCheck[x.id];
  return validExtensionPort(value) && Number(value) !== x.port && !(c && c.port === Number(value) && !c.free);
}

function extPaintPortCheck(id) {
  const n = document.querySelector(`[data-extportcheck="${id}"]`);
  if (n) n.innerHTML = extPortCheckHTML(id);
  const b = document.querySelector(`[data-ext="port"][data-id="${id}"]`);
  const x = extFind(id);
  if (b && x) b.disabled = extensionBusy(id) || !extCanMove(x, EXT.port[id]);
}

const EXT_STATE = {
  running: ["on", "running"],
  created: ["", "starting"],
  stopped: ["", "stopped"],
  failed: ["bad", __("did not start")],
  waiting: ["warnt", "waiting"],
  absent: ["", __("not installed")],
};
const EXT_KIND = {
  auto: ["host", __("found in the workspace"), __("Found in the open workspace's compose project; follows the workspace")],
  workspace: ["warnt", __("given for this workspace"), __("Given by hand for the open workspace; the other workspaces are not affected")],
  manual: ["", __("added by hand"), __("Always connected, whichever workspace is open")],
};
const PROTOCOLS = ["PLAINTEXT", "SSL", "SASL_PLAINTEXT", "SASL_SSL"];
const MECHANISMS = ["PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"];

// What an extension connects to, in its words.
function extNeed(x) {
  const redis = (x.needs || []).includes("redis");
  if (redis) return { key: "redis", name: "Redis", one: __("server"), ones: __("servers"), addr: __("Address"), ph: "redis:6379", manualPh: "redis.example:6379", local: "localhost:6379" };
  if ((x.needs || []).includes("kafka")) return { key: "kafka", name: "Kafka", one: __("broker"), ones: __("brokers"), addr: __("Bootstrap servers"), ph: "kafka:29092", manualPh: "broker.example:9092", local: "localhost:9092" };
  return null;
}

async function loadExtensions() {
  const version = ++extLoadVersion;
  let list;
  try { list = (await api().Extensions()) || []; }
  catch (e) {
    if (version !== extLoadVersion) return;
    toast(__("Could not read the extensions"), String(e), "error");
    list = EXT.list || [];
  }
  if (version !== extLoadVersion) return;
  EXT.list = list;
  for (const x of EXT.list) {
    if (extProbes(x)) { EXT.probeTries[x.id] = 0; extProbe(x.id); }
    else { delete EXT.health[x.id]; }
  }
}

// extProbes: the extension is asked whether it reaches what it connects to: AKHQ its Kafka,
// RedisInsight its Redis.
function extProbes(x) {
  return x.installed && x.state === "running" && !!extNeed(x) && (x.connections || []).length > 0;
}

// What a reached connection holds, in the extension's words: "3 topics" (Kafka), "7 keys" (Redis).
function extHealthCount(x, n) {
  const w = extNeed(x).key === "redis" ? "key" : "topic";
  return `${n} ${w}${n === 1 ? "" : "s"}`;
}
function extHealthN(x, h) { return extNeed(x).key === "redis" ? h.keys || 0 : h.topics || 0; }

// extProbe asks the extension whether it reaches each connection. While it is still starting it is
// asked again a few seconds later, for up to about two minutes.
async function extProbe(id) {
  clearTimeout(extProbeTimers[id]);
  const version = extLoadVersion;
  if (EXT.probing[id] === version) return;
  EXT.probing[id] = version;
  let list = [];
  try { list = (await api().ExtensionHealth(id)) || []; } catch (e) { list = []; }
  if (version !== extLoadVersion) return;
  delete EXT.probing[id];
  const by = {};
  list.forEach((h) => { by[h.name] = h; });
  EXT.health[id] = by;
  if (state.view === "extensions") paintExtensions();
  if (list.some((h) => h.starting) && (EXT.probeTries[id] = (EXT.probeTries[id] || 0) + 1) < 40) {
    extProbeTimers[id] = setTimeout(() => {
      if (version === extLoadVersion && extFind(id)?.state === "running" && state.view === "extensions") extProbe(id);
    }, 3000);
  }
}

// extHealthTag: "connected · 3 topics" ("· 7 keys"), "cannot reach Kafka" ("Redis") or "checking…"
// for a connection.
function extHealthTag(x, c) {
  if (!extProbes(x)) return "";
  const nd = extNeed(x);
  const h = (EXT.health[x.id] || {})[c.name];
  if (!h) return `<span class="tag" title="Asking ${esc(x.name)} whether it reaches this ${nd.name}">${__("checking…")}</span>`;
  const okTitle = nd.key === "redis" ? __("RedisInsight reaches this Redis; keys on the whole server, every database counted") : __("AKHQ lists this Kafka's topics (internal topics left out)");
  if (h.ok) return `<span class="tag on" title="${esc(okTitle)}">${__("● connected · {0}", extHealthCount(x, extHealthN(x, h)))}</span>`;
  if (h.starting) return `<span class="tag" title="${esc(h.error || "")}">${__("{0} is starting…", esc(x.name))}</span>`;
  return `<span class="tag bad" title="${esc(h.error || "")}">${__("✕ cannot reach {0}", nd.name)}</span>`;
}

// extHealthSummary is one line for the card's top: every connection reached, or the first that is not.
function extHealthSummary(x) {
  const conns = x.connections || [];
  const by = EXT.health[x.id];
  if (!extProbes(x) || !by) return "";
  const hs = conns.map((c) => by[c.name]).filter(Boolean);
  if (!hs.length || hs.some((h) => h.starting)) return "";
  const bad = hs.filter((h) => !h.ok);
  if (!bad.length) {
    const n = hs.reduce((a, h) => a + extHealthN(x, h), 0);
    return `<span class="tag on" title="${esc(x.name)} reaches every connection">${__("connected · {0}", extHealthCount(x, n))}</span>`;
  }
  return `<span class="tag bad" title="${esc(bad.map((h) => h.name + ": " + (h.error || "")).join("\n"))}">${bad.length === hs.length ? __("not connected") : `${__("{0} of {1} not connected", bad.length, hs.length)}`}</span>`;
}

// Problems the extension gave for the connections it cannot reach, under the card.
function extHealthProblems(x) {
  const by = EXT.health[x.id];
  if (!extProbes(x) || !by) return "";
  const bad = (x.connections || []).map((c) => by[c.name]).filter((h) => h && !h.ok && !h.starting);
  return bad.map((h) => `<div class="note warn small">${__("⚠ {0} cannot reach <span class=\"mono\">{1}</span>: {2}", esc(x.name), esc(h.name), esc(h.error || __("no answer")))}</div>`).join("");
}

// The running Redis and Kafka containers the built-in browsers open, the workspace's first.
async function loadServiceCandidates() {
  const get = async (kind) => { try { return (await api().ServiceCandidates(kind)) || []; } catch (e) { return []; } };
  const [redis, kafka] = await Promise.all([get("redis"), get("kafka")]);
  EXT.services = { redis, kafka };
  if (state.view === "extensions" && EXT.list) paintExtensions();
}

// A built-in browser's card: a button for each container it can open, and one for an address.
function serviceCard(kind, name, text, connect) {
  const list = (EXT.services || {})[kind] || [];
  const open = (c, i) => `<button class="btn ${i === 0 && c.workspace ? "primary" : ""}" ${kind === "redis"
    ? `data-redis-view="${esc(c.id)}" data-redis-engine="${esc(c.engine)}"` : `data-xp-open="${esc(c.id)}" data-xp-native="1"`}
    title="${esc(c.workspace ? __("In the open workspace") : __("Another running container"))}">${__("Open {0}", esc(c.name))}</button>`;
  const few = list.slice(0, 6), more = list.slice(6);
  return `<div class="ext-card installed" data-ext-service="${kind}">
          <div class="ext-top"><span class="ext-name">${name}</span><span class="tag">${__("Built in")}</span></div>
          <div class="dim">${text}</div>
          ${list.length ? `<div class="row ext-acts">${few.map(open).join("")}</div>` : `<div class="small dim">${EXT.services ? __("No running container of it was found.") : __("Looking for running containers…")}</div>`}
          ${more.length ? `<details><summary>${__("{0} more", more.length)}</summary><div class="row ext-acts">${more.map((c) => open(c, 1)).join("")}</div></details>` : ""}
          <div class="row ext-acts"><button class="btn" ${connect}>${__("Connect by address…")}</button></div>
        </div>`;
}

async function renderExtensions(main) {
  loadServiceCandidates();
  if (!EXT.list) {
    main.innerHTML = `<div class="head"><div class="title-row"><h1>${__("Extensions")}</h1></div></div><div class="scroll">${loadingNote()}</div>`;
    await loadExtensions();
    if (state.view !== "extensions") return;
  }
  paintExtensions(main);
}

function paintExtensions(main = $("#main")) {
  if (state.view !== "extensions" || !main) return;
  // Health checks can finish while a connection is being edited.
  const fields = ".ext-card input, .ext-card select";
  const active = document.activeElement;
  const index = [...main.querySelectorAll(fields)].indexOf(active);
  const keep = main.querySelector(".scroll");
  const top = keep ? keep.scrollTop : 0;
  main.innerHTML = `<div class="head plain"><div class="title-row"><h1>${__("Extensions")}</h1>
      <span class="full-name">${__("Built-in tools and shared services for your workspaces.")}</span>
      <span class="spacer"></span>
      <button class="btn icon" data-ext="refresh" title="${__("Read their state again")}">${IC.restart}</button></div></div>
    <div class="scroll">
      <div class="ext-grid">
        <section class="ext-card">
          <div class="ext-top"><span class="ext-name">NATS Studio</span><span class="note">Core · JetStream · KV · Object Store</span></div>
          <p class="note">${__("Inspect and manage NATS directly from Rıhtım.")}</p>
          <div><button class="btn" data-view="nats">${__("Open NATS Studio")}</button></div>
        </section>
        <div class="ext-card installed">
          <div class="ext-top"><span class="ext-name">Traefik Studio</span><span class="tag">${__("Built in")}</span></div>
          <div class="dim">${__("Inspect gateway traffic in the current Traefik workspace.")}</div>
          <div class="row ext-acts"><button class="btn primary" id="open-studio" ${state.workspace?.gatewayKind === "traefik" ? "" : "disabled"}>${__("Open")}</button></div>
        </div>
        ${serviceCard("redis", "Redis", __("Browse and change the keys of a Redis. Its login is found in the workspace; you are asked only when it is not there."), "data-redis-connect")}
        ${serviceCard("kafka", "Rıhtım Kafka", __("Topics, messages and consumer groups of a Kafka. Its login is found in the workspace; you are asked only when it is not there."), "data-xp-external")}
        ${(EXT.list || []).map(extCard).join("")}</div>
    </div>`;
  main.querySelector("#open-studio").onclick = openTrafficStudio;
  const sc = main.querySelector(".scroll");
  if (sc) sc.scrollTop = top;
  if (index >= 0) {
    const next = main.querySelectorAll(fields)[index];
    if (next && next.type === active.type && JSON.stringify(next.dataset) === JSON.stringify(active.dataset)) {
      next.focus({ preventScroll: true });
      if (active.selectionStart != null) next.setSelectionRange(active.selectionStart, active.selectionEnd);
    }
  }
  for (const x of EXT.list || []) {
    if (extensionBusy(x.id)) {
      main.querySelectorAll(`.ext-card [data-id="${CSS.escape(x.id)}"]`).forEach(el => { el.disabled = true; });
    }
  }
}

function extensionBusy(id) {
  return EXT.pending.has(id) || (state.tasks || []).some(t => t.running && (t.service === "ext:" + id || t.service === "extensions" || t.service === "*"));
}

function extCard(x) {
  let [cls, label] = EXT_STATE[x.state] || ["", x.state];
  const nd = extNeed(x);
  if (x.state === "waiting" && nd) label = __("waiting for {0}", nd.name);
  const busy = extensionBusy(x.id);
  const conns = x.connections || [];
  const acts = !x.installed
    ? `<button class="btn primary" data-ext="install" data-id="${esc(x.id)}" ${busy ? "disabled" : ""}>${IC.download}${__("Install")}</button>`
    : `${x.state === "running" ? `<button class="btn primary" data-ext="open" data-url="${esc(x.url)}" title="${esc(x.url)}">${__("Open")} ${IC.external}</button>` : ""}
       <button class="btn ${EXT.open[x.id] ? "on" : ""}" data-ext="settings" data-id="${esc(x.id)}">${__("Settings")}</button>
       ${x.state === "stopped" || x.state === "failed"
          ? `<button class="btn" data-ext="start" data-id="${esc(x.id)}" ${busy ? "disabled" : ""}>${IC.play}${__("Start")}</button>`
          : `<button class="btn" data-ext="stop" data-id="${esc(x.id)}" ${busy || x.state === "waiting" ? "disabled" : ""} title="${__("Stop it and keep it stopped, whatever the workspace")}">${IC.stop}${__("Stop")}</button>`}
       <button class="btn danger" data-ext="uninstall" data-id="${esc(x.id)}" ${busy ? "disabled" : ""}>${IC.trash}${__("Uninstall")}</button>`;
  return `<div class="ext-card ${x.installed ? "installed" : ""}">
    <div class="ext-top"><span class="ext-name">${esc(x.name)}</span><span class="tag">${esc(x.version)}</span>
      <span class="spacer"></span>${busy ? `<span class="tag">${__("working…")}</span>` : ""}${busy ? "" : extHealthSummary(x)}<span class="tag ${cls}">${x.state === "running" ? "● " : ""}${esc(label)}</span></div>
    <div class="dim">${esc(x.description)}</div>
    ${x.installed ? extConnections(x, conns) : extNeeds(x)}
    ${busy && typeof pullProgressHTML === "function" ? pullProgressHTML("extension " + x.name) : ""}
    ${x.pullFailed && x.image && !busy && typeof pullErrorHTML === "function" ? pullErrorHTML(x.image, "extension " + x.name, `data-ext="start" data-id="${esc(x.id)}"`)
      : x.problem ? `<div class="note ${x.state === "failed" ? "error" : "warn"} small">⚠ ${esc(x.problem)}</div>` : ""}
    ${busy ? "" : extHealthProblems(x)}
    ${x.installed && x.state === "waiting" && x.workspace && !EXT.open[x.id] ? extWorkspaceForm(x, true) : ""}
    <div class="row ext-acts">${acts}${x.installed && x.state === "running" ? `<span class="mono dim selectable">${esc(x.url)}</span>` : ""}</div>
    ${x.installed && EXT.open[x.id] ? extSettings(x) : ""}
  </div>`;
}

function extNeeds(x) {
  const nd = extNeed(x);
  if (!nd) return "";
  const found = x.found || [];
  if (!x.workspace) return `<div class="small dim">${__("Connects to the open workspace's {0}.", nd.name)}</div>`;
  return found.length
    ? `<div class="small">${__("Will connect to <b>{0}</b>'s {1}: {2} <span class=\"dim\">(on {3})</span>", esc(x.workspace), nd.name, found.map((f) => `<span class="mono">${esc(f.bootstrap)}</span>`).join(", "), esc(found[0].network))}</div>`
    : `<div class="small dim">${__("No {0} was found in <b>{1}</b>: after installing, give its address or add a {2} by hand.", nd.name, esc(x.workspace), nd.one)}</div>`;
}

function extConnections(x, conns) {
  if (!conns.length) return "";
  return `<div class="ext-conns"><div class="small dim">${__("Connected to")}</div>${conns.map((c) => {
    const [kcls, klabel, ktitle] = EXT_KIND[c.kind] || ["", c.kind, ""];
    const net = !c.network ? "" : c.networkMissing
      ? `<span class="tag warnt" title="The network ${esc(c.network)} is made when the workspace starts; ${esc(x.name)} joins it then">${__("waits for the workspace to start")}</span>`
      : c.attached ? `<span class="dim small" title="${esc(x.name)} is on this network">${__("on {0}", esc(c.network))}</span>` : `<span class="tag warnt">${__("joins {0}", esc(c.network))}</span>`;
    return `<div class="ext-conn"><span class="mono">${esc(c.name)}</span><span class="mono dim selectable">${esc(c.bootstrap)}</span>
      ${c.service ? `<span class="dim small">${__("service {0}", esc(c.service))}</span>` : ""}
      <span class="tag ${kcls}" title="${esc(ktitle)}">${esc(klabel)}</span>${net}${extHealthTag(x, c)}
      ${c.found ? `<span class="dim small">${__("found:")} <span class="mono">${esc(c.found)}</span></span>` : ""}</div>`;
  }).join("")}</div>`;
}

// extWsBase is the workspace form as it opens: the address given for it, else the one found.
function extWsBase(x) {
  const f0 = (x.found || [])[0];
  return Object.assign({ bootstrap: "", network: "", protocol: "PLAINTEXT", mechanism: "PLAIN", username: "", password: "", schemaRegistry: "", tls: false, db: 0 },
    x.workspaceKafka || {}, x.workspaceKafka ? {} : { network: f0 ? f0.network : (x.networks || [])[0] || "", bootstrap: f0 ? f0.bootstrap : "", password: f0 && f0.password ? f0.password : "" });
}

// extKey: two forms with the same key would save the same connection.
function extKey(d, x) {
  return JSON.stringify(connOf(d, x));
}

// The form can be saved when it has an address and differs from what is in use: the address given
// for the workspace, else the one found (saving that again would change nothing).
function extWsCanSave(x, d) {
  if (!d || !(d.bootstrap || "").trim()) return false;
  return extKey(d, x) !== extKey(extWsBase(x), x);
}

// The ones added by hand can be saved when the list differs from the one kept.
function extManualCanSave(x) {
  if (!EXT.manual[x.id]) return false;
  const draft = EXT.manual[x.id].filter((c) => (c.bootstrap || "").trim()).map((c) => extKey(c, x));
  return JSON.stringify(draft) !== JSON.stringify((x.manual || []).map((c) => extKey(c, x)));
}

function extSaveButtons(id) {
  const x = extFind(id);
  if (!x) return;
  const d = EXT.ws[id];
  document.querySelectorAll(`[data-ext="ws-save"][data-id="${id}"]`).forEach((b) => { b.disabled = !extWsCanSave(x, d); });
  document.querySelectorAll(`[data-ext="ws-manual"][data-id="${id}"]`).forEach((b) => { b.disabled = !(d && d.bootstrap.trim()); });
  document.querySelectorAll(`[data-ext="m-save"][data-id="${id}"]`).forEach((b) => { b.disabled = !extManualCanSave(x); });
}

// The workspace's Kafka (Redis) given by hand: where none was found, or to correct the one found.
function extWorkspaceForm(x, inline) {
  const nd = extNeed(x);
  const d = EXT.ws[x.id] || extWsBase(x);
  const nets = Array.from(new Set([...(x.networks || []), d.network].filter(Boolean)));
  const how = nd.key === "redis"
    ? `${__("A container reaches Redis by its service's name (<span class=\"mono\">redis:6379</span>), not by <span class=\"mono\">localhost</span>.")}`
    : `${__("A container reaches the broker by its container listener (<span class=\"mono\">kafka:29092</span>), not by <span class=\"mono\">localhost</span>.")}`;
  return `<div class="ext-form ${inline ? "inline" : ""}">
    ${inline ? `<div class="small"><b>${esc(x.workspace)}</b>'s ${nd.name}</div>` : ""}
    <label class="field"><span>${nd.addr}</span><input type="text" class="mono" data-extws="bootstrap" data-id="${esc(x.id)}" value="${esc(d.bootstrap)}" placeholder="${nd.ph}" spellcheck="false"></label>
    <label class="field"><span>${__("Docker network")}</span><select data-extws="network" data-id="${esc(x.id)}">
      <option value="">${__("none (reached by its address)")}</option>${nets.map((n) => `<option ${n === d.network ? "selected" : ""}>${esc(n)}</option>`).join("")}</select></label>
    ${extAuth(x, d, `data-extws`)}
    <div class="row"><button class="btn primary" data-ext="ws-save" data-id="${esc(x.id)}" ${extWsCanSave(x, d) ? "" : "disabled"} title="${__("Nothing to save until the address or its settings change")}">${__("Save for this workspace")}</button>
      ${inline ? `<button class="btn" data-ext="ws-manual" data-id="${esc(x.id)}" ${d.bootstrap.trim() ? "" : "disabled"} title="${__("Keep it for every workspace instead")}">${__("Add as a {0} for every workspace", nd.one)}</button>` : ""}
      ${x.workspaceKafka ? `<button class="btn" data-ext="ws-clear" data-id="${esc(x.id)}" title="${__("Forget the address given here; the {0} found in the workspace is used", nd.name)}">${__("Use the one found")}</button>` : ""}</div>
    <div class="small dim">${__("Kept for the workspace <b>{0}</b> alone. {1}", esc(x.workspace), how)}</div>
  </div>`;
}

// The settings of a connection besides its address: Kafka's security, Redis's user and database.
function extAuth(x, d, attr, i) {
  if (extNeed(x).key !== "redis") return extSecurity(d, attr, x.id, i);
  const idx = i === undefined ? "" : ` data-i="${i}"`;
  const id = esc(x.id);
  return `<label class="field"><span>${__("User")}</span><input type="text" ${attr}="username" data-id="${id}"${idx} value="${esc(d.username || "")}" placeholder="${__("default")}" spellcheck="false"></label>
    <label class="field"><span>${__("Password")}</span><input type="password" ${attr}="password" data-id="${id}"${idx} value="${esc(d.password || "")}" placeholder="${__("none")}"></label>
    <label class="field"><span>${__("Database")}</span><input type="number" min="0" max="15" ${attr}="db" data-id="${id}"${idx} value="${esc(String(d.db || 0))}" style="width:80px"></label>
    <label class="field"><span>${__("TLS")}</span><label class="row small"><input type="checkbox" ${attr}="tls" data-id="${id}"${idx} ${d.tls ? "checked" : ""}> ${__("connect over TLS")}</label></label>`;
}

function extSecurity(d, attr, id, i) {
  const idx = i === undefined ? "" : ` data-i="${i}"`;
  const sasl = (d.protocol || "").startsWith("SASL");
  return `<label class="field"><span>${__("Security")}</span><select ${attr}="protocol" data-id="${esc(id)}"${idx}>${PROTOCOLS.map((p) => `<option ${p === (d.protocol || "PLAINTEXT") ? "selected" : ""}>${p}</option>`).join("")}</select></label>
    ${sasl ? `<label class="field"><span>${__("SASL mechanism")}</span><select ${attr}="mechanism" data-id="${esc(id)}"${idx}>${MECHANISMS.map((p) => `<option ${p === (d.mechanism || "PLAIN") ? "selected" : ""}>${p}</option>`).join("")}</select></label>
      <label class="field"><span>${__("User")}</span><input type="text" ${attr}="username" data-id="${esc(id)}"${idx} value="${esc(d.username || "")}" spellcheck="false"></label>
      <label class="field"><span>${__("Password")}</span><input type="password" ${attr}="password" data-id="${esc(id)}"${idx} value="${esc(d.password || "")}"></label>` : ""}
    <label class="field"><span>${__("Schema registry")}</span><input type="text" class="mono" ${attr}="schemaRegistry" data-id="${esc(id)}"${idx} value="${esc(d.schemaRegistry || "")}" placeholder="optional: http://schema-registry:8081" spellcheck="false"></label>`;
}

function extManualDraft(x) {
  return EXT.manual[x.id] || (EXT.manual[x.id] = (x.manual || []).map((c) => Object.assign({}, c)));
}

function extSettings(x) {
  const nd = extNeed(x);
  const manual = EXT.manual[x.id] || x.manual || [];
  const port = EXT.port[x.id] !== undefined ? EXT.port[x.id] : String(x.port);
  return `<div class="ext-settings">
    <h2>${__("Workspace connection")} <span class="hint">${x.workspace ? `${__("follows the open workspace, now {0}", esc(x.workspace))}` : __("no workspace is open")}</span></h2>
    ${!x.workspace ? "" : (x.found || []).length
      ? `<div class="small">${__("Found in <b>{0}</b>:", esc(x.workspace))} ${(x.found).map((f) => `<span class="mono">${esc(f.bootstrap)}</span> <span class="dim">${__("({0} on {1})", esc(f.services.join(", ")), esc(f.network))}</span>`).join("; ")}</div>`
      : `<div class="small dim">${__("No {0} was found in <b>{1}</b>'s compose project.", nd.name, esc(x.workspace))}</div>`}
    ${x.workspace ? extWorkspaceForm(x, false) : ""}

    <h2>${__("{0} added by hand <span class=\"hint\">always connected; opening another workspace does not change them</span>", nd.ones[0].toUpperCase() + nd.ones.slice(1))}</h2>
    ${manual.map((c, i) => `<div class="ext-form manual">
      <label class="field"><span>${__("Name")}</span><input type="text" class="mono" data-extm="name" data-id="${esc(x.id)}" data-i="${i}" value="${esc(c.name || "")}" spellcheck="false"></label>
      <label class="field"><span>${nd.addr}</span><input type="text" class="mono" data-extm="bootstrap" data-id="${esc(x.id)}" data-i="${i}" value="${esc(c.bootstrap || "")}" placeholder="${nd.manualPh}" spellcheck="false"></label>
      ${extAuth(x, c, "data-extm", i)}
      <div class="row"><span class="spacer" style="flex:1"></span><button class="btn danger" data-ext="m-remove" data-id="${esc(x.id)}" data-i="${i}">${__("Remove")}</button></div>
    </div>`).join("")}
    <div class="row"><button class="btn" data-ext="m-add" data-id="${esc(x.id)}">${__("＋ Add a {0}", nd.one)}</button>
      <button class="btn primary" data-ext="m-save" data-id="${esc(x.id)}" ${extManualCanSave(x) ? "" : "disabled"} title="${__("Nothing to save until one is added, changed or removed")}">${__("Save the {0}", nd.ones)}</button>
      <span class="small dim">${__("<span class=\"mono\">localhost</span> is this machine: {0} reaches it as <span class=\"mono\">host.docker.internal</span>.", esc(x.name))}</span></div>
    ${nd.key === "redis" ? `<div class="small dim">${__("Databases added in RedisInsight's own window are kept too; the ones Rıhtım sets up are rewritten when the workspace changes.")}</div>` : ""}

    <h2>${__("Advanced")}</h2>
    <label class="field"><span>${__("Port on this machine")}</span><div class="row"><input type="number" min="1" max="65535" data-extport data-id="${esc(x.id)}" value="${esc(port)}" style="width:110px">
      <button class="btn" data-ext="port" data-id="${esc(x.id)}" ${extCanMove(x, port) ? "" : "disabled"}>${__("Change")}</button>
      <span class="small dim">${__("127.0.0.1 only")}</span><span data-extportcheck="${esc(x.id)}" class="row" style="gap:6px">${extPortCheckHTML(x.id)}</span></div></label>
    ${EXT.portErr[x.id] ? `<div class="note warn small" data-extporterr="${esc(x.id)}">⚠ ${esc(EXT.portErr[x.id])}</div>` : ""}
    ${x.config ? `<div class="small dim" style="margin:6px 0">${esc(x.configFile || "")}${__(", as Rıhtım writes it")}</div><pre class="ext-conf selectable">${esc(x.config)}</pre>` : ""}
  </div>`;
}

function extFind(id) { return (EXT.list || []).find((x) => x.id === id); }

async function extRefresh() {
  loadServiceCandidates();
  await loadExtensions();
  paintExtensions();
}

// connOf is a connection as it is saved, from a form's draft. x is the extension: Redis keeps its
// user and password whatever the protocol, which is Kafka's alone.
function connOf(d, x) {
  const redis = !!x && (extNeed(x) || {}).key === "redis";
  const sasl = !redis && (d.protocol || "").startsWith("SASL");
  return {
    name: (d.name || "").trim(), bootstrap: (d.bootstrap || "").trim(), network: d.network || "",
    protocol: redis ? "" : d.protocol || "PLAINTEXT", mechanism: sasl ? (d.mechanism || "PLAIN") : "",
    username: redis || sasl ? (d.username || "").trim() : "", password: redis || sasl ? d.password || "" : "",
    schemaRegistry: redis ? "" : (d.schemaRegistry || "").trim(),
    tls: redis && !!d.tls, db: redis ? Math.max(0, parseInt(d.db, 10) || 0) : 0,
  };
}

async function extCall(fn, id, ...args) {
  if (extensionBusy(id)) return;
  EXT.pending.add(id);
  try {
    paintExtensions();
    await api()[fn](id, ...args);
    // task:start can repaint the old list before the call returns. Only reset
    // drafts once the backend accepted them, immediately before reloading.
    if (fn === "SetExtensionManual") delete EXT.manual[id];
    if (fn === "SetExtensionWorkspaceKafka") delete EXT.ws[id];
  } catch (e) {
    toast(__("Could not do it"), String(e), "error");
  } finally {
    EXT.pending.delete(id);
  }
  await extRefresh();
}

document.addEventListener("click", async (ev) => {
  const b = ev.target.closest("[data-ext]");
  if (!b || b.disabled || state.view !== "extensions") return;
  const id = b.dataset.id;
  if (id && extensionBusy(id)) return;
  const x = extFind(id);
  switch (b.dataset.ext) {
    case "refresh": return extRefresh();
    case "install":
      if (id === "redisinsight" && !(await askConfirm(__("Install RedisInsight?"),
        __("Installing RedisInsight automatically accepts its terms and conditions. Continue only if you agree to those terms."),
        { ok: __("Accept and install") }))) return;
      return extCall("InstallExtension", id);
    case "open": return api().OpenURL(b.dataset.url);
    case "settings": EXT.open[id] = !EXT.open[id]; return paintExtensions();
    case "start": return extCall("SetExtensionRunning", id, true);
    case "stop": return extCall("SetExtensionRunning", id, false);
    case "uninstall":
      if (!(await askConfirm(__("Uninstall {0}?", x ? x.name : id), __("Its container and its settings (the connections added by hand, the addresses given for workspaces) are removed.")))) return;
      delete EXT.manual[id]; delete EXT.ws[id]; EXT.open[id] = false;
      return extCall("UninstallExtension", id);
    case "ws-save": {
      const c = connOf(EXT.ws[id] || extWsBase(x), x);
      if (!c.bootstrap || (x && !extWsCanSave(x, EXT.ws[id]))) return;
      return extCall("SetExtensionWorkspaceKafka", id, c);
    }
    case "ws-clear": return extCall("SetExtensionWorkspaceKafka", id, null);
    case "ws-manual": {
      const c = connOf(EXT.ws[id] || extWsBase(x), x);
      if (!c.bootstrap) return;
      c.name = c.name || (x && x.workspace ? x.workspace : extNeed(x).key);
      c.network = "";
      const list = (x ? x.manual || [] : []).map((m) => connOf(m, x)).concat([c]);
      delete EXT.ws[id];
      return extCall("SetExtensionManual", id, list);
    }
    case "m-add": extManualDraft(x).push({ name: "", bootstrap: "", protocol: "PLAINTEXT", tls: false, db: 0 }); return paintExtensions();
    case "m-remove": extManualDraft(x).splice(Number(b.dataset.i), 1); return paintExtensions();
    case "m-save": {
      if (x && !extManualCanSave(x)) return;
      const list = extManualDraft(x).map((m) => connOf(m, x)).filter((c) => c.bootstrap);
      return extCall("SetExtensionManual", id, list);
    }
    case "port-suggest": {
      EXT.port[id] = b.dataset.port;
      delete EXT.portErr[id];
      EXT.portCheck[id] = { port: Number(b.dataset.port), free: true };
      return paintExtensions();
    }
    case "port": {
      // A port held is refused before anything changes: say so beside it, and keep the draft.
      if (!x || !extCanMove(x, EXT.port[id])) return;
      const p = Number(EXT.port[id]);
      try {
        await api().SetExtensionPort(id, p);
        delete EXT.port[id]; delete EXT.portErr[id]; delete EXT.portCheck[id];
      } catch (e) {
        EXT.portErr[id] = String(e).replace(/^Error:\s*/, "").replace(/^./, (c) => c.toUpperCase()) + ".";
      }
      return extRefresh();
    }
  }
});

function extInput(ev) {
  const el = ev.target;
  if (state.view !== "extensions") return;
  const id = el.dataset.id;
  if (el.dataset.extws) {
    const d = EXT.ws[id] ||= extWsBase(extFind(id));
    d[el.dataset.extws] = el.type === "checkbox" ? el.checked : el.value;
    if (el.tagName === "SELECT" && el.dataset.extws === "protocol") return paintExtensions();
    extSaveButtons(id);
  } else if (el.dataset.extm) {
    const list = extManualDraft(extFind(id));
    if (!list[Number(el.dataset.i)]) return;
    list[Number(el.dataset.i)][el.dataset.extm] = el.type === "checkbox" ? el.checked : el.value;
    if (el.tagName === "SELECT" && el.dataset.extm === "protocol") return paintExtensions();
    extSaveButtons(id);
  } else if (el.dataset.extport !== undefined) {
    EXT.port[id] = el.value;
    if (EXT.portErr[id]) {
      delete EXT.portErr[id];
      const n = document.querySelector(`[data-extporterr="${id}"]`);
      if (n) n.remove();
    }
    extCheckPort(id, el.value);
  }
}
document.addEventListener("input", extInput);
document.addEventListener("change", (ev) => { if (ev.target.tagName === "SELECT") extInput(ev); });

// The extensions follow the workspace: read them again when a task ends, or another workspace opens.
window.addEventListener("DOMContentLoaded", () => {
  if (!window.runtime) return;
  const again = () => { if (state.view === "extensions") extRefresh(); else EXT.list = null; };
  on("task:done", again);
});
