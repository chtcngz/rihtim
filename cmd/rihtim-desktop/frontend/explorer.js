// Service explorers (explorer.go, internal/explorer): datacc for a PostgreSQL, a Redis, a Kafka, a NATS or a
// Spring service's requests (springrequests.js),
// run beside the service and shown in a panel over the screen, in an iframe of the loopback proxy. The iframe is put there only once the tool answers (explorer:status ready);
// closing the panel stops and removes the tool's container. Which one shows, and where the open ones are
// listed: panels.js.
"use strict";

const EXP_KINDS = {
  postgres: { label: "PostgreSQL", icon: `<svg class="ic" viewBox="0 0 16 16"><ellipse cx="8" cy="4" rx="5" ry="1.9" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M3 4v8c0 1 2.2 1.9 5 1.9s5-.9 5-1.9V4M3 8c0 1 2.2 1.9 5 1.9S13 9 13 8" fill="none" stroke="currentColor" stroke-width="1.4"/></svg>` },
  redis: { label: "Redis", icon: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 2.2l5.8 2.6L8 7.4 2.2 4.8zM2.2 8L8 10.6 13.8 8M2.2 11.2L8 13.8l5.8-2.6" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>` },
  kafka: { label: "Kafka", icon: `<svg class="ic" viewBox="0 0 16 16"><circle cx="8" cy="8" r="1.8" fill="none" stroke="currentColor" stroke-width="1.4"/><circle cx="8" cy="2.8" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><circle cx="8" cy="13.2" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><circle cx="12.6" cy="5.4" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><circle cx="12.6" cy="10.6" r="1.3" fill="none" stroke="currentColor" stroke-width="1.3"/><path d="M8 4.1v2.1M8 9.8v2.1M9.6 7.1l1.9-1.1M9.6 8.9l1.9 1.1" stroke="currentColor" stroke-width="1.3"/></svg>` },
  nats: { label: "NATS", icon: `<svg class="ic" viewBox="0 0 16 16"><path d="M2.5 2.5h11v8.5H9.6L7 13.6V11H2.5z" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/><path d="M5.3 8.8V4.9l5.4 3.9V4.9" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/></svg>` },
  http: { label: "HTTP", icon: `<svg class="ic" viewBox="0 0 16 16"><path d="M2 5.2h11M10.2 2.4L13 5.2 10.2 8M14 10.8H3M5.8 8L3 10.8l2.8 2.8" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>` },
};

// sessions: id -> {id, type, tool, target, targetId, phase, text, url, error}; order: as they were opened;
// active: the last one seen.
const XP = { sessions: {}, order: [], active: null, shown: false };

// The backend's status lines (internal/explorer), in the UI's language.
function expText(t) {
  if (!t) return "";
  const pats = [
    [/^Starting (.+)…$/, "Starting {0}…"],
    [/^Waiting for (.+) to answer…$/, "Waiting for {0} to answer…"],
    [/^Signing in to (.+)…$/, "Signing in to {0}…"],
    [/^Connecting to (.+)…$/, "Connecting to {0}…"],
    [/^Not signed in automatically: (.+)$/s, "Not signed in automatically: {0}"],
    [/^No image archive found, pulling (.+)…$/, "No image archive found, pulling {0}…"],
    [/^Loading (.+) from (.+)…$/, "Loading {0} from {1}…"],
    [/^The broker asks for a SASL login \((.+)\) and its settings hold none\.$/, "The broker asks for a SASL login ({0}) and its settings hold none."],
    [/^The broker refused the login: (.+)$/s, "The broker refused the login: {0}"],
  ];
  for (const [re, key] of pats) {
    const m = re.exec(t);
    if (m) return __(key, ...m.slice(1));
  }
  return __(t);
}

const expKind = (type) => EXP_KINDS[type] || { label: type, icon: IC.external };

// The button a container's row shows where the backend found an explorer for it (explorerType). A
// Kafka's details also offer its connection settings (TLS, a login, a Schema Registry, changes).
function explorerButton(c, cls = "icon-btn") {
  if (!c || !c.explorerType || c.state !== "running") return "";
  const k = expKind(c.explorerType), kafka = c.explorerType === "kafka";
  const settings = kafka && cls === "btn" ? `<button class="btn" data-xp-settings="${esc(c.id)}">${__("Connection settings")}</button>` : "";
  return `<button class="${cls} xp-open tool-${panelTool(c.explorerType)}" data-xp-open="${esc(c.id)}" ${kafka ? 'data-xp-kafka="1" ' : ""}title="${esc(__("Open {0} in {1}, inside Rıhtım, already connected", k.label, "datacc"))}">${k.icon}${cls === "btn" ? __("Open {0}", "datacc") : ""}</button>` + settings;
}

const openTool = (id, type) => openExplorer(id, type === "kafka");

const isKafka = (s) => s.type === "kafka";

// datacc's page follows the text size as a browser zooms a page: Chromium (Windows) gives a frame's CSS zoom
// to the page in it, clicks and nested frames included. WebKit does not; there only its Kafka and NATS
// screens follow, by the ratio in the address (fs).
const PANEL_ZOOMS = /Chrome\//.test(navigator.userAgent);
const panelScale = () => parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--fs")) || 1;
const panelZoom = () => (PANEL_ZOOMS ? panelScale() : 1);

// The window's theme for a datacc's page: the name of its colors, and those its Kafka and NATS need alone.
function panelLook() {
  const root = document.documentElement, css = getComputedStyle(root);
  const look = new URLSearchParams({ theme: root.dataset.theme || "dark" });
  if (root.dataset.palette) look.set("palette", root.dataset.palette);
  for (const key of ["bg", "panel", "border", "text", "muted", "accent"]) look.set(key, css.getPropertyValue("--" + key).trim());
  // Its SQL editors' text as Rıhtım's own editors have it: px in the page, before the zoom of its frame.
  look.set("code", String(+((parseFloat(css.getPropertyValue("--ed-font")) || 13) / panelZoom()).toFixed(3)));
  return look;
}

// Another theme or size was chosen: the pages that are open take it as they are, with what is typed in them.
function panelLooks() {
  for (const frame of panelKeyFrames()) {
    frame.style.zoom = panelZoom();
    frame.contentWindow?.postMessage({ type: "look", look: String(panelLook()) }, new URL(frame.src).origin);
  }
}
document.addEventListener("look:change", panelLooks);
document.addEventListener("edzoom:change", panelLooks);

// The address of a datacc's page: with the window's language, colors and text size for its Kafka and NATS,
// and where the files it saves go (internal/explorer/proxy.go).
function panelAddress(url) {
  const look = panelLook(), theme = look.get("theme");
  const params = new URLSearchParams({ lang: LANG, ...Object.fromEntries(look) });
  params.set("fs", PANEL_ZOOMS ? "1" : String(panelScale()));
  params.set("save", "./__rihtim/save");
  params.set("engines", "host"); // a click on another kind of service there is Rıhtım's (engine-open)
  const to = new URL(url);
  to.searchParams.set("theme", theme);
  to.hash = params;
  return String(to);
}

// What datacc's page asks of Rıhtım (its SPEC, 5.12). It keeps nothing itself, and the proxy has a fresh
// port at every start: its filters, addresses and requests stay here. None of them holds a login.
const XP_KEEP = { nats: "rihtim.nats.endpoints.v1", http: "rihtim.http.v1" };
const xpKept = (key) => { try { return JSON.parse(localStorage.getItem(key) || "null"); } catch { return null; } };
function xpKeep(key, value, max) {
  const data = JSON.stringify(value);
  if (!data || data.length > max) return false;
  try { localStorage.setItem(key, data); } catch { return false; }
  return true;
}
// Saved NATS addresses: these fields alone, whatever else is sent.
function natsEndpoints(list) {
  return (Array.isArray(list) ? list : []).filter((e) => e && typeof e.host === "string" && e.host.length <= 256).slice(0, 32)
    .map((e) => ({ host: e.host, port: Number(e.port) || 4222, domain: String(e.domain || "").slice(0, 256), tls: !!e.tls, first: !!e.first }));
}
let xpHttpFull = false;
const XP_ASKED = {
  // A click on another kind of service in datacc: that service's own page and panel, so that a page never
  // shows another service's data. datacc shows it itself (engine-stay) where it is none of the workspace's.
  "engine-open": async (msg, s, say) => {
    const at = panelShown()?.id;
    const ids = Object.hasOwn(EXP_KINDS, msg.engine) ? await api().ExplorerSiblings(s.id, msg.engine, String(msg.host || "")).catch(() => []) || [] : [];
    if (!ids.length) return say({ type: "engine-stay", engine: msg.engine });
    if (at !== s.id || panelShown()?.id !== at) return; // gone elsewhere meanwhile
    // Of several, one that is open already.
    return openTool(ids.find((id) => panelOf(id)) || ids[0], msg.engine);
  },
  "sql-opened": (msg) => { if (msg.id === xpSQL.asked) xpSQL.asked = ""; },
  "http-opened": (msg) => rqAnswered(msg),
  "http-refresh": (msg, s) => rqRefresh(msg, s),
  "kafka-load": (msg, s, say) => xpCluster(msg) && say({ type: "kafka-settings", cluster: msg.cluster, prefs: xpKept(xpCluster(msg)) }),
  "kafka-save": (msg) => { if (xpCluster(msg)) xpKeep(xpCluster(msg), msg.prefs, 65536); },
  "nats-endpoints-load": (msg, s, say) => say({ type: "nats-endpoints", list: natsEndpoints(xpKept(XP_KEEP.nats)) }),
  "nats-endpoints-save": (msg) => { xpKeep(XP_KEEP.nats, natsEndpoints(msg.list), 65536); },
  "nats-done": (msg) => api().NATSDone(String(msg.op), String(msg.status)).catch(() => {}),
  "nats-creds-load": async (msg, s, say) => {
    const files = await api().NATSCredsFiles(s.id).catch(() => []) || [];
    say({ type: "nats-creds", files: files.map((f) => ({ id: `${f.container || ""}:${f.path}`, name: f.name, user: f.user, system: f.system, expired: f.expired })) });
  },
  "nats-creds-read": async (msg, s, say) => say({ type: "nats-creds-text", id: msg.id, text: await api().NATSCredsText(s.id, String(msg.id)).catch(() => "") }),
  // Asked before anything is saved: an answer comes also where there is nothing.
  "http-load": (msg, s, say) => say({ type: "http-store", store: xpKept(XP_KEEP.http) }),
  "http-save": (msg, s) => {
    if (!msg.store || typeof msg.store !== "object" || JSON.stringify(msg.store) === localStorage.getItem(XP_KEEP.http)) return;
    if (!xpKeep(XP_KEEP.http, msg.store, 4 << 20)) {
      if (!xpHttpFull) toast(__("The API client's requests could not be kept"), __("There are too many to keep in Rıhtım. Export them before you close the panel."), "error");
      xpHttpFull = true;
      return;
    }
    xpHttpFull = false;
    // The other open panels show the same requests.
    for (const frame of panelKeyFrames()) if (frame.dataset.xpFrame !== s.id) frame.contentWindow?.postMessage({ type: "http-store", store: msg.store }, new URL(frame.src).origin);
  },
};
// xpSendSQL gives an SQL text to a container's datacc, once its page is up: sent again until it answers. An
// older datacc never does ("old"); "gone": the panel was closed, or has a fault or a question to show.
const xpSQL = { asked: "", n: 0 };
async function xpSendSQL(container, { sql, database, run }, pause = 400, patience = 25000) {
  const id = `${Date.now().toString(36)}-${++xpSQL.n}`;
  xpSQL.asked = id;
  for (let waited = 0; waited < patience;) {
    const s = panelOf(container);
    if (!s || ["error", "login", "closed"].includes(s.phase)) return "gone";
    const frame = panelKeyFrames().find((f) => f.dataset.xpFrame === s.id);
    if (frame && frame.contentWindow) {
      frame.contentWindow.postMessage({ type: "sql-open", id, sql, database, run }, new URL(frame.src).origin);
      waited += pause;
    }
    await new Promise((done) => setTimeout(done, pause));
    if (xpSQL.asked !== id) return "taken"; // or another one was asked for meanwhile
  }
  return "old";
}

const xpCluster = (msg) => (typeof msg.cluster === "string" && msg.cluster && msg.cluster.length <= 256 ? "rihtim.kafka.ui." + msg.cluster : "");
window.addEventListener("message", (event) => {
  // the mouse and the focus in a panel, for the mascot (pet-world.js; internal/explorer/panelpet.js)
  if (typeof petBridgeMessage === "function" && petBridgeMessage(event)) return;
  if (panelKeyMessage(event)) return;
  const type = event.data?.type;
  if (typeof type !== "string" || !Object.hasOwn(XP_ASKED, type)) return;
  const frame = panelKeyFrames().find((f) => f.contentWindow === event.source && event.origin === new URL(f.src).origin);
  const s = frame && XP.sessions[frame.dataset.xpFrame];
  if (s) XP_ASKED[type](event.data, s, (answer) => event.source.postMessage(answer, event.origin));
});

// A NATS at an address: one that is no container of this Docker.
async function openNATSAddress() {
  let s;
  try { s = await api().OpenNATS(); } catch (e) { return toast(__("Could not open the UI"), String(e), "error"); }
  return showSession(s);
}

const pendingOpen = new Set(); // the containers whose panel was asked for and has not come yet
// Saved connections hold addresses only, never certificates or logins.
function kafkaProfiles(raw) {
  try {
    const saved = JSON.parse(raw || "[]");
    return (Array.isArray(saved) ? saved : [saved]).filter((p) => p && typeof p === "object");
  } catch { return []; }
}
function rememberKafka(profiles, login) {
  const entry = {bootstrap:login.bootstrap || "", network:login.network || "", registry:login.registry || "", tlsPort:login.tlsPort || "", tls:!!login.ca};
  const same = (p) => Object.keys(entry).every((k) => (p[k] || "") === (entry[k] || ""));
  return [entry, ...profiles.filter((p) => !same(p))].slice(0, 20);
}
function kafkaAddressOK(registry, bootstrap) {
  return (!registry || /^https?:\/\//i.test(registry) && !/[@?#]/.test(registry)) && !/[@?#/]/.test(bootstrap || "");
}
// What is wrong with a broker list, as the message to show ("" is fine). The
// agent refuses the same; here it is said beside the field, before anything runs.
function kafkaBrokersProblem(text) {
  for (const raw of String(text || "").split(",")) {
    const address = raw.trim();
    if (/[@?#/\\\s]/.test(address)) return __("Enter host:port only, without a scheme or a login.");
    const m = /^(\[[^\]]+\]|[^:]+):(\d{1,5})$/.exec(address);
    if (!m || Number(m[2]) < 1 || Number(m[2]) > 65535) return __("Each address needs a host and a port, such as broker.example.org:9093.");
    if (/^(localhost|127\.0\.0\.1|\[::1\])$/i.test(m[1])) return __("In a container, localhost is the container itself. For this computer use host.docker.internal.");
  }
  return "";
}
function kafkaPemProblem(text, kind) {
  if (!String(text || "").trim()) return "";
  if (kind === "key" && /ENCRYPTED/.test(text)) return __("A key with a passphrase cannot be used. Paste it without one.");
  const wanted = kind === "key" ? /-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+-----END/ : /-----BEGIN CERTIFICATE-----[\s\S]+-----END CERTIFICATE-----/;
  return wanted.test(text) ? "" : kind === "key" ? __("This is not a private key in PEM format.") : __("This is not a certificate in PEM format.");
}
// What was typed for a connection, kept in memory only: a mistake in one field must
// not cost the others, trying again must go to the same broker, and an open session's
// settings can be changed. It is dropped once its session is closed or given up.
const kafkaDrafts = new Map();
function kafkaDraftKey(targetId) { return !targetId || targetId.startsWith("external-") ? "" : targetId; }
function kafkaDraft(targetId) {
  const key = kafkaDraftKey(targetId);
  // The list's id of a container can be the short form of the session's.
  for (const [k, login] of kafkaDrafts) if (k === key || k && key && (k.startsWith(key) || key.startsWith(k))) return login;
  return null;
}
function dropKafkaDraft(targetId) {
  const draft = kafkaDraft(targetId);
  for (const [k, login] of kafkaDrafts) if (login === draft) kafkaDrafts.delete(k);
}
function kafkaSecurity(login) {
  return login?.cert || login?.key ? "mtls" : login?.ca || login?.tls ? "tls" : "";
}

function configureKafka(containerID) {
  const dialog = document.createElement("dialog");
  dialog.className = "xp-kafka-settings";
  dialog.setAttribute("aria-labelledby", "kc-title");
  const choice = (name, label, options) => `<div class="field"><span id="kc-${name}">${label}</span><div class="kc-seg" role="radiogroup" aria-labelledby="kc-${name}">${options.map(([value, text], i) =>
    `<label><input type="radio" name="${name}" value="${value}" ${i ? "" : "checked"}><span>${text}</span></label>`).join("")}</div></div>`;
  const input = (name, label, attrs = "") => `<label class="field"><span>${label}</span><input name="${name}" spellcheck="false" autocomplete="off" ${attrs}></label>`;
  const login = (user, pass, required) => `<div class="field"><span>${__("Login")}</span><div class="kc-pair"><input name="${user}" placeholder="${__("Username")}" aria-label="${__("Username")}" spellcheck="false" autocomplete="off" ${required}><input name="${pass}" type="password" placeholder="${__("Password")}" aria-label="${__("Password")}" autocomplete="new-password"></div></div>`;
  const pem = (name, label, required = true) => `<div class="field kc-pem"><span>${label}<button class="link" type="button" data-kc-file="${name}">${__("Read from file…")}</button></span><textarea name="${name}" aria-label="${label}" rows="3" ${required ? "required" : ""} spellcheck="false" placeholder="-----BEGIN ${name === "key" ? "PRIVATE KEY" : "CERTIFICATE"}-----"></textarea></div>`;
  // The container's own settings are a source of their own; an address typed by hand has none.
  const unset = containerID ? __("From the container") : __("None");
  dialog.innerHTML = `<form method="dialog" autocomplete="off">
    <header><h2 id="kc-title">${__("Kafka connection")}</h2><p>${containerID ? __("What you leave as it is comes from the container's settings.") : __("Use addresses that containers can reach, the brokers' advertised ones included.")}</p></header>
    <div class="kc-body">
    <fieldset name="saved"><div class="field"><span>${__("Saved connection")}</span><div class="kc-inline"><select name="profiles" aria-label="${__("Saved connection")}"></select><button class="btn" type="button" name="forget">${__("Forget")}</button></div></div></fieldset>
    <fieldset>
      ${containerID ? "" : input("bootstrap", __("Brokers"), 'required placeholder="broker.example.org:9093"') + input("network", __("Docker network"), 'placeholder="bridge"')}
      ${choice("security", __("Encryption"), [["", containerID ? __("From the container") : __("Plaintext")], ["tls", "TLS"], ["mtls", "mTLS"]])}
      ${containerID ? "" : `<p class="kc-hint warn-text" data-kc-when="security:">${__("Messages and passwords travel unencrypted.")}</p>`}
      <fieldset data-kc-when="security:tls,mtls">${containerID ? input("tlsPort", __("TLS port"), 'type="number" min="1" max="65535" required placeholder="9093"') : ""}${pem("ca", __("CA certificate"))}</fieldset>
      <fieldset data-kc-when="security:mtls">${pem("cert", __("Client certificate"))}${pem("key", __("Private key"))}</fieldset>
    </fieldset>
    <fieldset>
      ${choice("mechanism", __("Sign-in"), [["", unset], ["PLAIN", "PLAIN"], ["SCRAM-SHA-256", "SCRAM-256"], ["SCRAM-SHA-512", "SCRAM-512"]])}
      <fieldset data-kc-when="mechanism:PLAIN,SCRAM-SHA-256,SCRAM-SHA-512">${login("username", "password", "required")}</fieldset>
    </fieldset>
    <fieldset>
      ${input("registry", "Schema Registry", `type="url" placeholder="${__("Optional, for example {0}", "http://schema-registry:8081")}"`)}
      <fieldset data-kc-when="registry:*">${login("registryUser", "registryPassword", "")}</fieldset>
      <fieldset data-kc-when="registry:https">${pem("registryCa", __("CA certificate"), false)}<p class="kc-hint">${__("Only for a registry whose certificate is from your own CA.")}</p></fieldset>
    </fieldset>
    <fieldset>
      <label class="kc-check"><input type="checkbox" name="manage"><span>${__("Allow changes in this session")}<small>${__("Create and delete topics, send messages, reset offsets. Off, Kafka is only read.")}</small></span></label>
      <label class="kc-check"><input type="checkbox" name="saveProfile"><span>${__("Remember the addresses")}<small>${__("Passwords and certificates are never saved.")}</small></span></label>
    </fieldset>
    </div>
    <footer><p data-kc-secret>${__("Whoever manages this Docker can read the passwords and keys while the session is open.")}</p><button class="btn primary" value="connect">${__("Connect")}</button><button class="btn" value="cancel" formnovalidate>${__("Cancel")}</button></footer></form>`;
  const profileKey = "rihtim.kafka.profile." + (containerID || "external");
  const form = dialog.querySelector("form");
  const profiles = kafkaProfiles(localStorage.getItem(profileKey));
  const fields = form.elements;
  const ADDRESSES = ["registry","bootstrap","tlsPort","network"], SECRETS = ["ca","registryCa","cert","key","username","password","registryUser","registryPassword"];
  // Only the fields the choices call for are shown, and only those are sent:
  // a disabled fieldset is no part of the form's data.
  function sync() {
    for (const el of dialog.querySelectorAll("[data-kc-when]")) {
      const [name, values] = el.dataset.kcWhen.split(":"), value = fields[name].value.trim();
      const on = values === "*" ? value !== "" : values === "https" ? /^https:/i.test(value) : values.split(",").includes(value);
      el.hidden = !on;
      if (el.tagName === "FIELDSET") el.disabled = !on;
    }
    // A listener typed here has no login of the container's.
    if (containerID) dialog.querySelector('[name="mechanism"][value=""]').nextElementSibling.textContent = fields.security.value ? __("None") : unset;
    const data = new FormData(form);
    dialog.querySelector("[data-kc-secret]").hidden = !["password","key","registryPassword"].some((k) => data.get(k));
    fields.bootstrap?.setCustomValidity(fields.bootstrap.value.trim() ? kafkaBrokersProblem(fields.bootstrap.value) : "");
    fields.registry.setCustomValidity(kafkaAddressOK(fields.registry.value.trim(), "") ? "" : __("Enter an http or https address without a login."));
    for (const k of ["ca","registryCa","cert","key"]) fields[k].setCustomValidity(kafkaPemProblem(fields[k].value, k));
  }
  function fill(values) {
    for (const key of [...ADDRESSES, ...SECRETS]) if (fields[key]) fields[key].value = values?.[key] || "";
    fields.security.value = kafkaSecurity(values);
    fields.mechanism.value = values?.username ? values.mechanism : "";
    fields.manage.checked = !!values?.manage;
    sync();
  }
  function loadAddress() {
    const profile = profiles[fields.profiles.value];
    fill(profile);
    fields.saveProfile.checked = !!profile;
    fields.forget.disabled = !profile;
  }
  function renderProfiles() {
    fields.profiles.replaceChildren(...profiles.map((p,i)=>new Option([p.bootstrap,p.network,p.tlsPort && "TLS " + p.tlsPort,p.registry].filter(Boolean).join(", ") || __("No address"),i)), new Option(__("New connection"),""));
    fields.profiles.value = profiles.length ? "0" : "";
    fields.saved.hidden = !profiles.length;
    loadAddress();
  }
  renderProfiles();
  const draft = kafkaDraft(containerID);
  if (draft) fill(draft);
  fields.profiles.onchange=loadAddress;
  fields.forget.onclick=()=>{
    profiles.splice(Number(fields.profiles.value),1);
    localStorage.setItem(profileKey,JSON.stringify(profiles));
    renderProfiles();
  };
  form.oninput = form.onchange = sync;
  form.onclick = (e) => {
    const name = e.target.closest("[data-kc-file]")?.dataset.kcFile;
    if (!name) return;
    const pick = document.createElement("input");
    pick.type = "file";
    pick.accept = ".pem,.crt,.cer,.key,.txt";
    pick.onchange = async () => {
      const file = pick.files[0];
      if (!file) return;
      fields[name].value = file.size > 262144 ? __("This file is too large for a certificate.") : await file.text();
      sync();
      fields[name].reportValidity();
    };
    pick.click();
  };
  document.body.append(dialog);
  dialog.onclose = () => {
    const login = Object.fromEntries(new FormData(form));
    dialog.remove();
    if (dialog.returnValue !== "connect") {
      const open = XP.order.some((id) => isKafka(XP.sessions[id]) && kafkaDraft(XP.sessions[id].targetId) === draft);
      if (!open) dropKafkaDraft(containerID);
      return;
    }
    login.manage = login.manage === "on";
    for (const key of ADDRESSES) if (login[key]) login[key] = login[key].trim();
    try {
      if (login.saveProfile) localStorage.setItem(profileKey, JSON.stringify(rememberKafka(profiles, login)));
    } catch {}
    delete login.saveProfile;delete login.profiles;delete login.security;
    kafkaDrafts.set(kafkaDraftKey(containerID), login);
    openExplorer(containerID, true, login);
  };
  dialog.showModal();
  if (!draft) (fields.bootstrap && !fields.bootstrap.value ? fields.bootstrap : dialog.querySelector('[name="security"]:checked')).focus();
}

// kafka: it is a Kafka, opened with the connection settings in login (null: the container's own).
async function openExplorer(containerID, kafka = false, login = null) {
  if (pendingOpen.has(containerID)) return;
  // A tool already open on that service, its container made again since or not: show it again.
  const open = containerID && panelOf(containerID);
  if (open && !login && open.phase !== "error") { return panelGo(open.id); }
  if (open) closeExplorer(open.id);
  const from = panelScreen();
  let s;
  try {
    pendingOpen.add(containerID);
    s = kafka ? await api().OpenKafka(containerID, login || {}) : await api().OpenExplorer(containerID);
  } catch (e) {
    toast(__("Could not open the UI"), String(e), "error");
    return;
  } finally {
    pendingOpen.delete(containerID);
  }
  return showSession(s, from);
}

// from: the screen it was asked for on. Left meanwhile, the panel opens behind the one that is seen now.
function showSession(s, from = panelScreen()) {
  // Its status may have come first.
  XP.sessions[s.id] = Object.assign(s, XP.sessions[s.id] || {});
  if (!XP.order.includes(s.id)) XP.order.push(s.id);
  return from === panelScreen() ? panelGo(s.id) : panelBehind(s.id);
}

function closeExplorer(id, remove = true) {
  const s = XP.sessions[id];
  if (!s) return;
  delete XP.sessions[id];
  XP.order = XP.order.filter((x) => x !== id);
  const frame = document.querySelector(`#explorer iframe[data-xp-frame="${CSS.escape(id)}"]`);
  if (frame) frame.remove();
  if (remove) api().CloseExplorer(id).catch(() => {});
  if (XP.active === id) XP.active = null;
  panelForget(id);
}

function onExplorerStatus(s) {
  if (s.phase === "closed") {
    // Closed by the app (another workspace opened), not to be opened again at once.
    if (XP.sessions[s.id] && isKafka(XP.sessions[s.id])) dropKafkaDraft(XP.sessions[s.id].targetId);
    return closeExplorer(s.id, false);
  }
  const cur = XP.sessions[s.id];
  if (!cur && !XP.order.includes(s.id)) {
    // Not one of ours yet (OpenExplorer has not answered): kept, its tab added when it does.
    XP.sessions[s.id] = s;
    return;
  }
  XP.sessions[s.id] = Object.assign(cur || {}, s);
  panelsChanged();
}

function explorerHost() {
  let host = document.getElementById("explorer");
  if (!host) {
    host = document.createElement("section");
    host.id = "explorer";
    host.className = "xp hidden";
    host.setAttribute("aria-label", __("Service UI"));
    host.innerHTML = `<div class="xp-bar"></div><div class="xp-body"><div class="xp-wait"></div></div>`;
    document.querySelector(".workspace-col").appendChild(host);
  }
  return host;
}

// --- Rıhtım's shortcuts in a panel --------------------------------------------------------------------------
// A key pressed in a panel's iframe is not heard here. The script the proxy puts into the tool's page
// (internal/explorer/panelkeys.js) hands over the keys asked for, once the tool itself has not used them.

// The keys that work anywhere in the app. Shift twice stays datacc's own search on PostgreSQL.
// On the others datacc marks it as used where it searches with it (0.16.0 and later); an older one leaves it.
function panelKeys(type) {
  const keys = KM.actions.filter((a) => a.scope === "global").flatMap((a) => kmKeys(a.id));
  return [...new Set(keys)].filter((k) => !(type === "postgres" && k === "Shift Shift"));
}

function panelKeyFrames() {
  return [...document.querySelectorAll("#explorer iframe[data-xp-frame]")];
}

function panelKeysSend(frame) {
  const s = XP.sessions[frame.dataset.xpFrame];
  if (s && frame.contentWindow) frame.contentWindow.postMessage({ type: "rihtim-keys", keys: panelKeys(s.type) }, new URL(frame.src).origin);
}

// panelKeyMessage: whether the message was the script's.
function panelKeyMessage(event) {
  const msg = event.data;
  if (!msg || (msg.type !== "rihtim-key" && msg.type !== "rihtim-keys-ask")) return false;
  const frame = panelKeyFrames().find((f) => f.contentWindow === event.source && event.origin === new URL(f.src).origin);
  const s = frame && XP.sessions[frame.dataset.xpFrame];
  if (!s) return true;
  if (msg.type === "rihtim-keys-ask") { panelKeysSend(frame); return true; }
  // Only the panel in front, and only a key it was asked for.
  if (document.activeElement !== frame || !panelKeys(s.type).includes(msg.name)) return true;
  const ev = new KeyboardEvent("keydown", {
    key: String(msg.key), code: String(msg.code), bubbles: true, cancelable: true,
    ctrlKey: !!msg.ctrlKey, altKey: !!msg.altKey, shiftKey: !!msg.shiftKey, metaKey: !!msg.metaKey,
  });
  kmSeen.set(ev, [msg.name]);
  frame.dispatchEvent(ev);
  // What it opened without taking the focus (the workspace menu, Settings) gets the next keys; the
  // text size leaves the focus where the user types.
  const size = ["view.bigger", "view.smaller", "view.reset"].some((id) => kmHas(id, msg.name));
  if (!size && document.activeElement === frame) frame.blur();
  return true;
}
document.addEventListener("keymap:change", () => panelKeyFrames().forEach(panelKeysSend));

// The panel to see (panels.js: panelShown), over the screen; the others stay behind it as they are.
function paintExplorer() {
  const host = explorerHost(), shown = panelShown();
  const s = shown && XP.sessions[shown.id];
  host.classList.toggle("hidden", !shown);
  XP.shown = !!shown;
  if (s) XP.active = s.id;
  if (shown) {
    morphHTML(host.querySelector(".xp-bar"), panelBar(shown));
    if (typeof watchTabs === "function") watchTabs(host);
  }
  const body = host.querySelector(".xp-body");
  // The iframes of the sessions that are ready stay in place (hidden when another tab is shown), so
  // a tool keeps its state between tabs.
  for (const id of XP.order) {
    const t = XP.sessions[id];
    let frame = body.querySelector(`iframe[data-xp-frame="${CSS.escape(id)}"]`);
    if (t.phase === "ready" && t.url && !frame) {
      frame = document.createElement("iframe");
      frame.dataset.xpFrame = id;
      frame.className = "xp-frame";
      frame.title = `${t.tool}: ${t.target}`;
      frame.referrerPolicy = "no-referrer";
      frame.style.zoom = panelZoom();
      frame.src = panelAddress(t.url);
      body.appendChild(frame);
    }
    if (!frame) continue;
    const behind = !s || id !== s.id;
    frame.classList.toggle("hidden", behind);
    if (behind && document.activeElement === frame) frame.blur(); // the next keys are not for it
  }
  for (const [id, el] of Object.entries(PN.panes)) el.classList.toggle("hidden", !shown || id !== shown.id);
  const wait = body.querySelector(".xp-wait");
  if (!s || s.phase === "ready") {
    wait.classList.add("hidden");
    return;
  }
  wait.classList.remove("hidden");
  if (s.phase === "login") {
    // The form stays as it is while it is shown: what is typed in it is kept.
    if (wait.dataset.loginFor === s.id) return;
    wait.dataset.loginFor = s.id;
    const mechs = (s.mechanisms && s.mechanisms.length ? s.mechanisms : ["PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"]);
    wait.innerHTML = `<form class="xp-msg xp-login" data-xp-login="${esc(s.id)}" autocomplete="off">
        <h3>${esc(__("Sign in to {0}", s.target))}</h3>
        <div class="dim small">${esc(expText(s.text) || __("A login is needed."))}</div>
        <label>${__("Mechanism")}<select name="mechanism">${mechs.map((m) => `<option>${esc(m)}</option>`).join("")}</select></label>
        <label>${__("Username")}<input name="username" required spellcheck="false"></label>
        <label>${__("Password")}<input name="password" type="password"></label>
        <div class="row"><button class="btn primary" type="submit">${__("Connect")}</button><button class="btn" type="button" data-xp-close="${esc(s.id)}">${__("Close")}</button></div>
        <div class="dim small">${__("Used for this session only; nothing is saved.")}</div></form>`;
    const u = wait.querySelector('input[name="username"]');
    if (u) u.focus();
    return;
  }
  delete wait.dataset.loginFor;
  wait.innerHTML = s.phase === "error"
    ? `<div class="xp-msg err"><h3>${esc(expText(s.text) || __("The UI could not be opened"))}</h3><pre class="xp-err">${esc(s.error || "")}</pre>
        <div class="row">${/was not found next to Rıhtım/.test(s.error || "") && s.image ? `<button class="btn primary" data-xp-loadfile="${esc(s.image)}" data-xp-then="${esc(s.targetId)}">${IC.upload}${__("Load image from file…")}</button>` : ""}<button class="btn ${/was not found next to Rıhtım/.test(s.error || "") ? "" : "primary"}" data-xp-retry="${esc(s.targetId)}">${IC.restart}${__("Try again")}</button>${isKafka(s) ? `<button class="btn" data-xp-settings="${esc(s.targetId)}">${__("Connection settings")}</button>` : ""}<button class="btn" data-xp-close="${esc(s.id)}">${__("Close")}</button></div></div>`
    : `<div class="xp-msg"><span class="spinner"></span><h3>${esc(expText(s.text) || __("Preparing the UI…"))}</h3>
        <div class="dim small">${esc(__("{0} for {1}. The first time, its image is loaded from the archive next to Rıhtım: it can take a minute.", s.tool, s.target))}</div></div>`;
}

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-studio-open],[data-xp-external],[data-xp-external-nats],[data-xp-settings],[data-xp-open],[data-xp-close],[data-xp-reload],[data-xp-retry],[data-xp-loadfile],[data-xp-pull],[data-xp-rmi],[data-xp-imgs-refresh],[data-xp-check],[data-xp-versions],[data-xp-use]");
  if (!el) return;
  const d = { ...el.dataset };
  ev.preventDefault();
  ev.stopPropagation();
  if (d.studioOpen !== undefined) return openTrafficStudio();
  if (d.xpExternal !== undefined) return configureKafka("");
  if (d.xpExternalNats !== undefined) return openNATSAddress();
  if (d.xpOpen) {
    // From the container's dialog: the panel takes its place.
    if (el.closest(".modal") && typeof closeModalDk === "function") closeModalDk();
    return openExplorer(d.xpOpen, !!d.xpKafka);
  }
  if (d.xpSettings !== undefined) {
    if (el.closest(".modal") && typeof closeModalDk === "function") closeModalDk();
    const failed = XP.order.map((id) => XP.sessions[id]).find((t) => t.targetId === d.xpSettings && t.phase === "error");
    if (failed) closeExplorer(failed.id);
    return configureKafka(kafkaDraftKey(d.xpSettings));
  }
  if (d.xpClose) return panelClose(d.xpClose);
  if (d.xpLoadfile) return xpImageOp("load", d.xpLoadfile, d.xpThen);
  if (d.xpPull) return xpImageOp("pull", d.xpPull);
  if (d.xpRmi) return xpImageOp("remove", d.xpRmi);
  if (d.xpVersions !== undefined) return xpToggleVersions();
  if (d.xpUse) return xpImageOp("use", d.xpImage, "", d.xpUse);
  if (d.xpImgsRefresh !== undefined) return xpLoadImages();
  if (d.xpCheck !== undefined) return xpCheckUpdates();
  if (d.xpRetry) {
    return xpReopen(XP.order.map((id) => XP.sessions[id]).find((t) => t.targetId === d.xpRetry), d.xpRetry);
  }
  if (d.xpReload !== undefined) return xpReload(XP.active);
}, true);

// Opens a service's panel anew, in the place of its session s: with what was typed for its connection.
function xpReopen(s, target) {
  const kafka = !!s && isKafka(s), typed = kafka ? kafkaDraft(s.targetId) : null;
  if (s) closeExplorer(s.id);
  if (s && s.type === "nats" && target.startsWith("external-")) return openNATSAddress();
  if (kafka && target.startsWith("external-") && !typed) return configureKafka("");
  return openExplorer(kafka ? kafkaDraftKey(target) : target, kafka, typed);
}

// Loads a panel's page again. Its tool may be gone (its container removed, Docker started again): the
// address leads nowhere then, and the panel is opened anew.
async function xpReload(id) {
  const s = XP.sessions[id];
  if (!s || s.reloading) return;
  s.reloading = true;
  const alive = await api().ExplorerAlive(id).catch(() => true);
  delete s.reloading;
  if (XP.sessions[id] !== s) return; // closed meanwhile
  if (!alive) return xpReopen(s, panelContainer(panelList().find((p) => p.id === id)) || s.targetId);
  const f = document.querySelector(`#explorer iframe[data-xp-frame="${CSS.escape(id)}"]`);
  if (f) { f.remove(); paintExplorer(); } // the same address again would only be a jump inside the page
}

// The login the panel asked for (a Kafka's): the session is opened again with it.
document.addEventListener("submit", async (ev) => {
  const form = ev.target.closest("[data-xp-login]");
  if (!form) return;
  ev.preventDefault();
  const old = XP.sessions[form.dataset.xpLogin];
  if (!old) return;
  const f = new FormData(form);
  const login = { mechanism: String(f.get("mechanism") || ""), username: String(f.get("username") || ""), password: String(f.get("password") || "") };
  let s;
  try {
    // The new login goes to the same broker, with the certificates typed for it.
    Object.assign(login, { ...kafkaDraft(old.targetId), ...login });
    kafkaDrafts.set(kafkaDraftKey(old.targetId), login);
    s = await api().OpenKafka(kafkaDraftKey(old.targetId), login);
  } catch (e) {
    toast(__("Could not open the UI"), String(e), "error");
    return;
  }
  closeExplorer(old.id);
  XP.sessions[s.id] = Object.assign(s, XP.sessions[s.id] || {});
  if (!XP.order.includes(s.id)) XP.order.push(s.id);
  return panelGo(s.id);
});

// --- the tools' images (Tools → Service UI Images) ---------------------------------------------------

// busy: image -> "pull" | "load" | "remove"; pull: image -> its last explorer:pull status; updates:
// image -> what the registry said (CheckExplorerImageUpdates); plan: where a pull goes now
// (ExplorerPullPlan, by Docker → Settings → Registries).
// versions: datacc's, to choose from (DataccVersions; null: the list is closed).
const XI = { list: null, error: "", busy: {}, pull: {}, updates: {}, checking: false, plan: null, versions: null };

// Where a pull goes, said as the developer reads it: "docker.io" is Docker Hub.
function xpRegistryName(r) {
  return !r || r === "docker.io" ? "Docker Hub" : r;
}

// Where a pull goes, in order, and why: a rule, the registries logged in to, or none (Docker Hub).
function xpPlanText(plan) {
  if (!plan) return null;
  const order = (plan.candidates || []).map((c) => xpRegistryName(c.registry) + (c.loggedIn ? " " + __("(logged in)") : ""));
  const why = plan.rule ? __("By the rule for {0}.", plan.rule === "*" ? __("any registry") : xpRegistryName(plan.rule))
    : plan.logins ? __("The registries logged in with docker login, in order.")
    : __("No registry logged in with docker login: images come from Docker Hub.");
  const strict = plan.strict ? __("Strict mode: Docker Hub is not tried.") : "";
  return { order, why, strict };
}

// A pull's progress as a percent (null: the registry said no sizes yet).
function xpPullPercent(p) {
  if (!p || p.phase !== "pulling") return null;
  if (p.total > 0) return Math.max(0, Math.min(100, Math.round((p.current / p.total) * 100)));
  if (p.layers > 0) return Math.round((p.done / p.layers) * 100);
  return null;
}

function xpMB(n) {
  return (n / 1048576).toFixed(1) + " MB";
}

// A pull's status in a line: from where, how many layers, how many bytes.
function xpPullLine(p) {
  if (!p) return "";
  const from = xpRegistryName(p.registry) + (p.loggedIn ? " " + __("(logged in)") : "");
  if (p.phase === "error") return __("Could not pull from {0}: {1}", from, p.error || "");
  if (p.phase === "done") return __("Pulled from {0}", from);
  const parts = [__("Pulling from {0}", from)];
  if (p.layers > 0) parts.push(__("{0}/{1} layers", p.done, p.layers));
  if (p.total > 0) parts.push(`${xpMB(p.current)} / ${xpMB(p.total)}`);
  return parts.join(" · ");
}

// What the registry said of an installed image, as a badge (and its tooltip).
function xpUpdateBadge(u) {
  if (!u) return "";
  const where = xpRegistryName(u.registry);
  if (u.error) return `<span class="st-badge" title="${esc(u.error)}">${esc(__("Could not check {0}", where))}</span>`;
  if (u.newer) return `<span class="st-badge warn" title="${esc(u.remote || "")}">${esc(__("Update available"))}</span>`;
  if (u.unknown) return `<span class="st-badge" title="${esc(__("Loaded from a file: its version cannot be compared with {0}'s", where))}">${esc(__("Version unknown"))}</span>`;
  return `<span class="st-badge run" title="${esc(u.local || "")}">${esc(__("Up to date"))}</span>`;
}

// Where datacc comes from, and which version opens.
function xpVersionLine(t) {
  if (t.version && t.version === t.embedded && !t.chosen) return __("Version {0} opens. It comes inside Rıhtım: no internet needed.", t.version);
  const parts = [];
  if (t.version) parts.push(t.chosen ? __("Version {0} opens: you chose it, and it stays until you update.", t.version) : __("Version {0} opens.", t.version));
  if (t.embedded) parts.push(__("Version {0} comes inside Rıhtım: it opens without internet too.", t.embedded));
  if (t.kept && t.kept !== t.embedded) parts.push(__("A copy of {0} is kept in Rıhtım's folder.", t.kept));
  return parts.join(" ");
}

// The list of versions. The newest is an update: choosing it goes on updating later.
function xpVersionsHTML(v, image, busy) {
  if (!v) return "";
  if (v.loading) return `<div class="note"><span class="spinner"></span> ${__("Reading the versions…")}</div>`;
  const rows = (v.versions || []).map((x) => {
    const marks = [x.current && __("In use"), x.newest && __("Newest"), x.embedded && __("Inside Rıhtım"), x.kept && __("Kept")].filter(Boolean)
      .map((m) => `<span class="st-badge">${esc(m)}</span>`).join("");
    const note = x.unsupported ? __("Does not work with this Rıhtım") : x.postgresFirst ? __("Opens with PostgreSQL's screen first, a Redis too") : "";
    const button = x.current || x.unsupported ? ""
      : `<button class="btn small-btn" ${busy ? "disabled" : ""} ${x.newest ? `data-xp-pull="${esc(image)}"` : `data-xp-use="${esc(x.version)}" data-xp-image="${esc(image)}"`}>${x.newest ? __("Update") : __("Use")}</button>`;
    return `<div class="row xp-version"><span class="mono">${esc(x.version)}</span>${marks}<span class="dim small">${esc(note)}</span><span class="spacer" style="flex:1"></span>${button}</div>`;
  }).join("");
  const offline = v.error ? `<div class="dim small" title="${esc(v.error)}">${__("The published versions could not be read: only those on this computer are listed. Another one can be loaded from a file.")}</div>` : "";
  return `<div class="xp-versions">${rows}${offline}</div>`;
}

async function xpLoadVersions() {
  let v;
  try {
    v = await api().DataccVersions();
  } catch (e) {
    v = { versions: [], error: String(e) };
  }
  if (!XI.versions) return; // closed meanwhile
  XI.versions = v;
  if (typeof paintTools === "function") paintTools();
}

function xpToggleVersions() {
  XI.versions = XI.versions ? null : { loading: true };
  if (typeof paintTools === "function") paintTools();
  if (XI.versions) xpLoadVersions();
}

async function xpLoadImages() {
  try {
    const [list, plan] = await Promise.all([api().ExplorerImages(), api().ExplorerPullPlan().catch(() => null)]);
    XI.list = list;
    XI.plan = plan;
    XI.error = "";
  } catch (e) {
    XI.error = String(e);
  }
  if (typeof paintTools === "function") paintTools();
}

// Asks the registry whether the installed images have newer versions (offline: each says so).
async function xpCheckUpdates() {
  if (XI.checking) return;
  XI.checking = true;
  if (typeof paintTools === "function") paintTools();
  try {
    XI.updates = {};
    for (const u of (await api().CheckExplorerImageUpdates()) || []) XI.updates[u.image] = u;
  } catch (e) {
    toast(__("Could not check for updates"), String(e), "error");
  } finally {
    XI.checking = false;
    if (typeof paintTools === "function") paintTools();
  }
}

// op: pull, use (the version given), load (from a file the developer chooses), remove. then: a container whose UI is opened
// again once the image is there (from the panel's error).
async function xpImageOp(op, image, then, version) {
  XI.busy[image] = op;
  delete XI.pull[image];
  if (typeof paintTools === "function") paintTools();
  try {
    if (op === "pull") {
      await api().PullExplorerImage(image);
      toast(__("Image downloaded"), (XI.pull[image] && XI.pull[image].source) || image);
    } else if (op === "use") {
      await api().UseDataccVersion(version);
      toast(__("datacc {0} opens from now on", version), __("The panels open now keep the version they opened with."));
    } else if (op === "remove") await api().RemoveExplorerImage(image);
    else {
      const ref = await api().LoadExplorerImageFile(image);
      if (!ref) return; // no file chosen
      toast(__("Image loaded"), ref);
    }
    delete XI.updates[image];
    if (then) {
      const old = XP.order.map((id) => XP.sessions[id]).find((t) => t.targetId === then);
      if (old) closeExplorer(old.id);
      openExplorer(then);
    }
  } catch (e) {
    toast(op === "use" ? __("Could not change the version") : op === "pull" ? __("Could not download the image") : op === "remove" ? __("Could not remove the image") : __("Could not load the image"), String(e), "error");
  } finally {
    delete XI.busy[image];
    if (XI.versions) xpLoadVersions();
    xpLoadImages();
  }
}

// datacc updated itself, or a new version is out and was not installed: the card says so where it is open.
function onDataccNews(news) {
  XI.updates = {}; // what the registry said before
  if (state.view !== "tools") return;
  if (!news.installed) return xpCheckUpdates();
  if (XI.versions) xpLoadVersions();
  xpLoadImages();
}

function xpSourcesHTML() {
  const t = xpPlanText(XI.plan);
  if (!t) return "";
  return `<div class="card xp-img"><div class="row"><h2 style="margin:0">${__("Where images are pulled from")}</h2><span class="spacer" style="flex:1"></span>
      <button class="link small" data-dk-tab="settings">${__("Registry settings →")}</button></div>
    <div class="small">${__("Pulls go to: {0}", t.order.map((r) => `<span class="mono">${esc(r)}</span>`).join(" → "))}</div>
    <div class="dim small">${esc(t.why)}${t.strict ? " " + esc(t.strict) : ""}</div></div>`;
}

function xpImagesHTML() {
  const kinds = (list) => list.map((t) => expKind(t).label).join(", ");
  const rows = (XI.list || []).map((t) => {
    const b = XI.busy[t.image];
    const u = XI.updates[t.image];
    const p = XI.pull[t.image];
    const status = t.installed
      ? `<span class="st-badge run">${__("Installed")}</span><span class="dim small mono">${bytes(t.size)}${t.ref !== t.image ? ` · ${esc(t.ref)}` : ""}</span>${xpUpdateBadge(u)}`
      : `<span class="st-badge stop">${__("Not installed")}</span>`;
    const archive = t.embedded || t.kept ? `<div class="dim small">${esc(xpVersionLine(t))}</div>`
      : t.archive ? `<div class="dim small">${__("Archive next to Rıhtım: {0} (loaded from it when first needed)", `<span class="mono selectable">${esc(t.archive)}</span>`)}</div>`
      : `<div class="dim small">${__("No archive at {0} next to Rıhtım: it is downloaded when first needed, if this computer is online.", `<span class="mono">${esc(t.expected)}</span>`)}</div>`;
    const pct = xpPullPercent(p);
    const progress = p && (b === "pull" || b === "use" || p.phase === "error")
      ? `<div class="bk-progress"><div class="bk-prog-line small ${p.phase === "error" ? "warn" : "dim"}">${esc(xpPullLine(p))}</div>${pct !== null ? `<div class="bk-prog-bar"><div style="width:${pct}%"></div></div>` : ""}</div>` : "";
    const pullLabel = u && u.newer ? __("Update") : __("Download");
    return `<div class="card xp-img"><div class="row"><h2 style="margin:0">${esc(t.tool)}</h2><span class="dim small">${esc(__("for {0}", kinds(t.for)))}</span><span class="spacer" style="flex:1"></span>${status}</div>
      <div class="mono small">${esc(t.image)}</div>${archive}${progress}
      <div class="row">${b ? `<span class="spinner"></span><span class="dim">${b === "pull" || b === "use" ? __("Downloading…") : b === "load" ? __("Loading…") : __("Removing…")}</span>` : `
        <button class="btn${u && u.newer ? " primary" : ""}" data-xp-pull="${esc(t.image)}" title="${esc(__("docker pull {0}: needs internet", t.image))}">${IC.download}${pullLabel}</button>
        <button class="btn" data-xp-loadfile="${esc(t.image)}" title="${__("Load docker save's archive (.tar, .tar.gz or .tar.zst) of it, offline")}">${IC.upload}${__("Load from file…")}</button>
        <button class="btn" data-xp-versions aria-expanded="${!!XI.versions}">${__("Choose a version…")}</button>
        ${t.installed ? `<button class="btn danger" data-xp-rmi="${esc(t.image)}" title="${__("Remove it from Docker; it is loaded again when next needed")}">${IC.trash}${__("Remove")}</button>` : ""}`}</div>${xpVersionsHTML(XI.versions, t.image, !!b)}</div>`;
  }).join("");
  return `<div class="scroll"><div class="xp-imgs">
    <div class="card xp-img"><div class="row"><h2 style="margin:0">${__("A Kafka or a NATS elsewhere")}</h2></div>
      <div class="dim small">${__("One in your containers opens from its own page, already connected. One elsewhere opens by its address.")}</div>
      <div class="row"><button class="btn" data-xp-external>${__("Connect to a Kafka by its address…")}</button><button class="btn" data-xp-external-nats>${__("Connect to a NATS by its address…")}</button></div></div>
    <p class="dim">${__("The image of datacc, which Rıhtım opens a PostgreSQL, a Redis, a Kafka or a NATS with (Open UI). It comes inside Rıhtım and updates itself when a new version is out; a version you choose stays until you update. On a computer without internet, load a newer one from a file.")} <button class="link" data-xp-imgs-refresh>${__("Refresh")}</button> · <button class="link" data-xp-check ${XI.checking ? "disabled" : ""}>${XI.checking ? __("Checking…") : __("Check for updates")}</button></p>
    ${xpSourcesHTML()}
    ${XI.error ? `<div class="note">${esc(XI.error)}</div>` : XI.list ? rows : `<div class="note"><span class="spinner"></span> ${__("Reading…")}</div>`}
  </div></div>`;
}

if (window.runtime) {
  window.runtime.EventsOn("explorer:status", onExplorerStatus);
  window.runtime.EventsOn("explorer:savefailed", (e) => toast(__("The file could not be saved"), String(e), "error"));
  window.runtime.EventsOn("explorer:newversion", onDataccNews);
  // A pull of a tool's image: where from, how far (Tools → Service UI Images).
  window.runtime.EventsOn("explorer:pull", (p) => {
    XI.pull[p.image] = p;
    if (state.view === "tools" && typeof paintTools === "function") paintTools();
  });
  // A page loaded again: the sessions still open are the backend's; their tools are closed, the
  // panel's state being gone with the page.
  api().ExplorerSessions().then((list) => { for (const s of list || []) api().CloseExplorer(s.id).catch(() => {}); }).catch(() => {});
}
