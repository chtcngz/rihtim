// App Settings › AI: the Claude CLI of this computer, whether its server answers, and its settings file
// (settings.json), as fields or as it is written. The Go side (internal/askai/settings.go) reads and writes
// that file: keys come covered unless they are asked for, and a draft goes back with the covers in it.
"use strict";

const AS = {
  cli: null,      // {path, version}
  base: null,     // the file as it was read (askai.Settings)
  now: null,      // the draft: the same, changed
  edits: {},      // fields changed and not yet in the draft: url, key, model
  json: false, show: false, typing: false, busy: "", error: "", stale: false,
  names: [],      // the models the server listed last
  trial: null,    // what the server said last: {names, server, error}
};

const asPaint = () => { if (state.view === "settings" && PF.tab === "ai") paintPrefs(); };
const asDirty = () => !!AS.now && (AS.now.text !== AS.base.text || Object.entries(AS.edits).some(([k, v]) => v !== AS.now[k]));
const asValid = () => {
  if (!AS.json) return !AS.now.error;
  try { const v = JSON.parse(AS.now.text); return !!v && typeof v === "object" && !Array.isArray(v); } catch { return false; }
};

// asOpen reads the file again unless something in the draft is not saved.
async function asOpen() {
  if (AS.busy) return;
  if (AS.base && asDirty()) return;
  await asRead();
}

async function asRead() {
  AS.busy = "read";
  const shown = JSON.stringify([AS.cli, AS.now, AS.error, AI.goes]);
  Object.assign(AS, { edits: {}, error: "", stale: false, typing: false });
  try {
    const [cli, file] = await Promise.all([api().AIVersion(), api().AISettings(AS.show), aiLookWhere()]);
    AS.cli = cli;
    AS.base = file;
    AS.now = { ...file };
    if (file.error) AS.json = true; // its fields cannot be told
  } catch (e) {
    AS.error = String((e && e.message) || e);
  }
  AS.busy = "";
  // Read again with nothing new, the boxes stay as they are, with the caret in one of them.
  if (JSON.stringify([AS.cli, AS.now, AS.error, AI.goes]) !== shown) asPaint();
}

// asDraft puts the fields into the draft, and reads its fields anew; false when it cannot be.
async function asDraft(show = AS.show) {
  try {
    const now = await api().AIEditSettings(AS.now.text, AS.base.stamp, AS.edits, show);
    if (show !== AS.show) AS.base = await api().AISettings(show);
    AS.show = show;
    AS.now = now;
    AS.edits = {};
    AS.error = "";
    return true;
  } catch (e) {
    await asFailed(e);
    return false;
  }
}

// asFailed: with the file changed by another program only reading it again helps.
async function asFailed(e) {
  AS.error = String((e && e.message) || e);
  try { AS.stale = (await api().AISettings(false)).stamp !== AS.base.stamp; } catch { AS.stale = true; }
}

// asDo runs one step at a time, with the buttons off meanwhile.
async function asDo(what, step) {
  if (AS.busy || !AS.now) return;
  AS.busy = what;
  asPaint();
  try { await step(); } catch (e) { await asFailed(e); }
  AS.busy = "";
  asPaint();
}

const asTry = () => asDo("try", async () => {
  AS.trial = null;
  if (!await asDraft()) return;
  AS.trial = await api().AITryServer(AS.now.text, AS.base.stamp);
  if (!AS.trial.error) AS.names = AS.trial.names;
});

const asSave = () => asDo("save", async () => {
  if (!asDirty() || !await asDraft()) return;
  const backup = await api().AISaveSettings(AS.now.text, AS.base.stamp);
  toast(__("Settings of the Claude CLI saved"), backup ? __("The old file is kept beside it as {0}.", backup) : "");
  AI.models = null; // maybe of another server now
  await aiLookWhere();
  AS.base = await api().AISettings(AS.show);
  Object.assign(AS, { now: { ...AS.base }, typing: false });
});

const asView = (json) => asDo("view", async () => {
  if (json === AS.json || !await asDraft()) return;
  if (!json && AS.now.error) return void (AS.error = AS.now.error);
  AS.json = json;
});

function asCancel() {
  Object.assign(AS, { now: { ...AS.base }, edits: {}, error: "", typing: false });
  if (AS.stale || AS.base.error) return asRead();
  asPaint();
}

// asChanged counts the lines that differ, of what is between the first and the last difference.
function asChanged(before, after) {
  const a = before.split("\n"), b = after.split("\n");
  while (a.length && b.length && a[0] === b[0]) { a.shift(); b.shift(); }
  while (a.length && b.length && a.at(-1) === b.at(-1)) { a.pop(); b.pop(); }
  if (a.length * b.length > 1e6) return Math.max(a.length, b.length);
  let row = new Array(b.length + 1).fill(0);
  for (const line of a) {
    const next = [0];
    b.forEach((other, i) => next.push(line === other ? row[i] + 1 : Math.max(row[i + 1], next[i])));
    row = next;
  }
  return Math.max(a.length, b.length) - row.at(-1);
}

// --- the screen

function asStatus() {
  if (AS.busy === "try") return `<span class="as-st"><span class="spinner"></span>${__("Asking the server…")}</span>`;
  const t = AS.trial;
  if (!t || t.error) return "";
  return `<span class="as-st ok">${AI_ICONS.check}${t.server ? __("Connected to the server, {0} models", t.names.length) : __("No server of its own is set, Anthropic's is used")}</span>`;
}

// What stands under the file: whether it can be saved, and the buttons for it.
function asFoot() {
  const dirty = asDirty(), valid = asValid(), n = AS.json && dirty ? asChanged(AS.base.text, AS.now.text) : 0;
  const json = !AS.json ? "" : `<div class="ai-row as-line"><span class="as-st ${valid ? "ok" : "bad"}">${valid ? `${AI_ICONS.check}${n ? (n === 1 ? __("Valid JSON, 1 line changed") : __("Valid JSON, {0} lines changed", n)) : __("Valid JSON")}` : __("Not valid JSON, it cannot be saved")}</span>
    <button class="btn small-btn ghost" data-as="show">${IC.eye}${AS.show ? __("Hide the keys") : __("Show the keys")}</button></div>`;
  return `${json}${AS.error ? `<div class="note error">${esc(AS.error)}${AS.stale ? ` <button class="link" data-as="read">${__("Read the file again")}</button>` : ""}</div>` : ""}
    <div class="pf-row"><div class="pf-row-info"><span>${AS.now.new ? __("There is no such file yet, saving makes it.") : __("The old file is backed up before it is saved. Settings Rıhtım does not know are left alone.")}</span></div>
    <div class="row"><button class="btn ghost" data-as="cancel" ${dirty && !AS.busy ? "" : "disabled"}>${__("Cancel")}</button><button class="btn primary" data-as="save" ${dirty && valid && !AS.busy ? "" : "disabled"}>${__("Save")}</button></div></div>`;
}

function asFields() {
  const now = AS.now, value = (k) => esc(AS.edits[k] ?? now[k]), fixed = (k) => (now.managed || []).includes(k);
  const row = (k, title, note, input) => `<div class="pf-row"><div class="pf-row-info"><b>${title}</b><span>${fixed(k) ? __("Set by your company, what is written here does not count") : note}</span></div><div class="as-inp">${input}</div></div>`;
  const text = (k, title, more = "") => `<input type="text" data-as-field="${k}" value="${value(k)}" aria-label="${title}" spellcheck="false" autocomplete="off" ${fixed(k) ? "disabled" : ""} ${more}>`;
  const model = AS.edits.model ?? now.model, names = [...(AS.names.length ? AS.names : (AI.models && AI.models.names) || [])];
  if (model && !names.includes(model)) names.unshift(model);
  const listed = names.length > (model ? 1 : 0) && !AS.typing;
  const models = listed ? `<select data-as-field="model" aria-label="${__("Default model")}" ${fixed("model") ? "disabled" : ""}><option value="">${__("The CLI picks one")}</option>${names.map((n) => `<option ${n === model ? "selected" : ""}>${esc(n)}</option>`).join("")}<option value=" type">${__("Write the model's name…")}</option></select>`
    : text("model", __("Default model"), `placeholder="${__("The CLI picks one")}"`);
  return row("url", __("Server address"), "ANTHROPIC_BASE_URL", text("url", __("Server address"), `placeholder="${"https://"}"`))
    + row("key", __("Key"), now.helper && !now.key ? __("A command gives it (apiKeyHelper)") : esc(now.keyName), `${text("key", __("Key"))}<button class="btn" data-as="show" ${now.key || AS.edits.key ? "" : "disabled"}>${IC.eye}${AS.show ? __("Hide") : __("Show")}</button>`)
    + row("model", __("Default model"), __("The model the Claude CLI takes in a terminal too"), `${models}<button class="btn" data-as="try" ${AS.busy ? "disabled" : ""} title="${__("Read the models from the server")}">${AI_ICONS.again}${__("Refresh")}</button>`);
}

function pfAI() {
  if (!AS.now) return `<div class="scroll"><div class="pf-cards"><div class="pf-card">${AS.error ? `<div class="note error">${esc(AS.error)}</div><div class="ai-row"><button class="btn" data-as="read">${__("Try again")}</button></div>` : `<span class="as-st"><span class="spinner"></span>${__("Reading the settings…")}</span>`}</div></div></div>`;
  const cli = AS.cli || {}, managed = (AS.now.managed || []).length;
  const top = `<div class="pf-card"><h2>${__("Claude CLI")}</h2><div class="pf-row"><div class="pf-row-info"><b>${cli.path ? (cli.version ? __("Version {0}", esc(cli.version)) : __("Installed")) : __("Not installed on this computer")}</b>
    <span>${cli.path ? __("Errors are explained by the Claude CLI on this computer. Rıhtım needs no login of its own.") : __("Rıhtım explains errors with it. Once it is installed, “Ask the AI” appears beside the errors.")}</span></div>${cli.path ? `${asStatus()}<button class="btn" data-as="try" ${AS.busy ? "disabled" : ""}>${__("Try the connection")}</button>` : ""}</div>
    ${AS.trial && AS.trial.error ? `<div class="note error">${esc(AS.trial.error)}</div>` : ""}
    ${cli.path && aiGoesText() ? `<div class="note ${AI.goes.to === "anthropic" ? "warn" : ""}" id="as-goes">${aiGoesText()}${AI.goes.to === "anthropic" && !AS.now.url ? ` ${__("No server address is set. To ask your company's own server, write its address below.")}` : ""}</div>` : ""}</div>`;
  if (!cli.path && AS.now.new) return `<div class="scroll"><div class="pf-cards">${top}</div></div>`;
  const seg = (json, text) => `<button class="${AS.json === json ? "on" : ""}" data-as-json="${json ? 1 : ""}" aria-pressed="${AS.json === json}">${text}</button>`;
  return `<div class="scroll"><div class="pf-cards">${top}
    <div class="pf-card"><div class="ai-row as-head"><h2>${__("Connection")}</h2><code>${esc(AS.now.path)}</code><div class="seg">${seg(false, __("Fields"))}${seg(true, "JSON")}</div></div>
      <div class="note">${__("{0} in a terminal uses this file too, a change counts there as well.", "<code>claude</code>")}${managed ? ` ${__("Your company has settings of its own on this computer (managed-settings.json), they win over this file.")}` : ""}</div>
      ${AS.json ? `<div class="as-json">${codeEditor({ id: "as-json", text: AS.now.text, lang: "json" })}</div>` : asFields()}
      <div id="as-foot" class="as-foot">${asFoot()}</div></div>
    ${cli.path ? `<div class="pf-card"><h2>${__("Answers")}</h2><div class="pf-row"><div class="pf-row-info"><b>${__("Language of the answers")}</b><span>${__("Counts from the next question on. Names, settings and log lines stay as they are.")}</span></div><select id="as-lang" style="min-width:190px" aria-label="${__("Language of the answers")}">${[["", __("Same as the interface")], ...I18N_LANGS].map(([v, name]) => `<option value="${v}" ${AI.lang === v ? "selected" : ""}>${name}</option>`).join("")}</select></div></div>
    <div class="pf-card"><h2>${__("Privacy")}</h2><div class="pf-row"><div class="pf-row-info"><b>${__("Show before sending")}</b><span>${__("You see every word of a question and agree to it before it goes out. Passwords are hidden either way.")}</span></div><label class="check"><input type="checkbox" id="as-first" ${AI.first ? "checked" : ""}> ${__("Enabled")}</label></div></div>` : ""}
  </div></div>`;
}

// What is typed stays in its box: only what stands under it is painted.
const asPaintFoot = () => { const el = document.getElementById("as-foot"); if (el) morphHTML(el, asFoot()); };

function asInput(t) {
  if (t.id === "as-json") { AS.now.text = t.value; AS.error = AS.stale ? AS.error : ""; return asPaintFoot(); }
  const k = t.dataset && t.dataset.asField;
  if (!k) return;
  if (t.tagName === "SELECT" && t.value === " type") { AS.typing = true; asPaint(); return document.querySelector("[data-as-field=model]")?.focus(); }
  AS.edits[k] = t.value.trim();
  if (AS.edits[k] === AS.now[k]) delete AS.edits[k];
  if (!AS.stale) AS.error = "";
  asPaintFoot();
}

document.addEventListener("input", (ev) => asInput(ev.target));
document.addEventListener("change", (ev) => { if (ev.target.id === "as-first") aiSetFirst(ev.target.checked); if (ev.target.id === "as-lang") aiSetLang(ev.target.value); });
// A covered key is replaced as a whole.
document.addEventListener("focusin", (ev) => { if (ev.target.dataset && ev.target.dataset.asField === "key" && ev.target.value.includes("•")) ev.target.select(); });
document.addEventListener("click", (ev) => {
  // Keys do not stay shown for the next time the tab is opened.
  if (AS.show && !AS.busy && !(state.view === "settings" && PF.tab === "ai") && !asDirty()) Object.assign(AS, { show: false, base: null, now: null });
  const b = ev.target.closest && ev.target.closest("[data-as], [data-as-json]");
  if (!b || b.disabled) return;
  if (b.dataset.asJson !== undefined) return asView(!!b.dataset.asJson);
  const step = { try: asTry, save: asSave, cancel: asCancel, read: asRead, show: () => asDo("show", () => asDraft(!AS.show)) }[b.dataset.as];
  if (step) step();
});
document.addEventListener("keydown", (ev) => {
  if (state.view !== "settings" || PF.tab !== "ai" || !AS.now || !kmIs(ev, "files.save")) return;
  ev.preventDefault();
  if (asDirty() && asValid()) asSave();
});
