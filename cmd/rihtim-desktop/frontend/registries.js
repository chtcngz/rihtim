// Docker → Settings → Registries: where images are pulled from (internal/pull). The logins are
// docker login's; the rules send a registry's images (Docker Hub's, ghcr.io's…) to others, tried in
// order; strict mode keeps a pull from going to the image's own registry when none of them has it.
"use strict";

// view: PullSettings (settings, logins, path); edit: the rules and strict mode being edited; plan:
// "Try an image"'s answer.
const RG = { view: null, error: "", edit: null, plan: null, saving: false };

// "a, b c" as ["a", "b", "c"].
function rgSplit(text) {
  return String(text || "").split(/[\s,]+/).map((s) => s.trim()).filter(Boolean);
}

// The settings as compared and sent: rules with a trimmed source and their targets.
function rgClean(s) {
  return {
    strict: !!(s && s.strict),
    rules: ((s && s.rules) || []).map((r) => ({ source: String(r.source || "").trim(), targets: (r.targets || []).slice() })),
  };
}

function rgDirty() {
  return !!RG.view && !!RG.edit && JSON.stringify(rgClean(RG.edit)) !== JSON.stringify(rgClean(RG.view.settings));
}

// Where docker login keeps a login, as the developer reads it.
function rgViaText(via) {
  const [kind, name] = String(via || "").split(":");
  if (kind === "credHelpers") return __("credential helper {0}", name || "");
  if (kind === "credsStore") return __("credential store {0}", name || "");
  return "config.json";
}

// "Try an image"'s answer as lines: what is pulled, from where, in order.
function rgPlanLines(plan) {
  if (!plan) return [];
  const lines = (plan.candidates || []).map((c, i) => ({
    n: i + 1,
    ref: c.ref,
    from: (c.registry === "docker.io" ? "Docker Hub" : c.registry) + (c.loggedIn ? " " + __("(logged in)") : ""),
    own: !!c.own,
  }));
  return lines;
}

async function rgLoad() {
  try {
    RG.view = await api().PullSettings();
    if (!RG.edit || !rgDirty()) RG.edit = rgClean(RG.view.settings);
    RG.error = "";
  } catch (e) {
    RG.error = String(e);
  }
}

async function rgSave() {
  RG.saving = true;
  try {
    RG.view = await api().SetPullSettings(rgClean(RG.edit));
    RG.edit = rgClean(RG.view.settings);
    RG.plan = null;
    toast(__("Registry settings saved"), RG.view.path || "");
  } catch (e) {
    toast(__("Not changed"), String(e), "error");
  } finally {
    RG.saving = false;
    paintSettings();
  }
}

async function rgTry() {
  const el = document.getElementById("rg-try");
  const image = el ? el.value.trim() : "";
  if (!image) return;
  try {
    RG.plan = await api().PullPlan(image);
  } catch (e) {
    RG.plan = null;
    toast(__("Could not tell"), String(e), "error");
  }
  paintSettings();
}

function registriesHTML() {
  if (RG.error) return `<div class="card"><h2>${__("Registries")}</h2><div class="note error small">${esc(RG.error)}</div></div>`;
  if (!RG.view || !RG.edit) return "";
  const logins = RG.view.logins || [];
  const rules = RG.edit.rules;
  const dirty = rgDirty();
  const lines = rgPlanLines(RG.plan);
  return `<div class="card" id="rg-card"><h2>${__("Registries <span class=\"hint\">where images are pulled from: tools today, every pull later</span>")}</h2>
    <div class="ds-field"><b class="small">${__("Logged in with docker login")}</b>
      ${logins.length ? `<table class="grid small">${logins.map((l) => `<tr><td class="mono">${esc(l.registry)}</td><td class="dim">${esc(rgViaText(l.via))}</td></tr>`).join("")}</table>`
        : `<div class="dim small">${__("None. Docker Hub's images come from Docker Hub. Log in with <span class=\"mono\">docker login nexus.example.com</span>.")}</div>`}</div>
    <div class="ds-field"><b class="small">${__("Rules")}</b>
      <div class="dim small">${__("Without a rule, Docker Hub's images are pulled through the registries logged in to, in order. A rule names its own targets.")}</div>
      <datalist id="rg-sources"><option value="docker.io"><option value="ghcr.io"><option value="quay.io"><option value="*"></datalist>
      ${rules.length ? `<table class="grid small rg-rules"><tr><th>${__("Images of")}</th><th>${__("Pulled from, in order")}</th><th></th></tr>
        ${rules.map((r, i) => `<tr><td><input type="text" class="mono" list="rg-sources" data-rg-src="${i}" value="${esc(r.source)}" placeholder="docker.io" spellcheck="false"></td>
          <td><input type="text" class="mono" style="width:100%" data-rg-tgt="${i}" value="${esc(r.targets.join(", "))}" placeholder="nexus.example.com:8082/dockerhub" spellcheck="false"></td>
          <td><button class="btn small-btn danger" data-rg-del="${i}" title="${__("Remove the rule")}">${IC.trash}</button></td></tr>`).join("")}</table>` : ""}
      <button class="btn small-btn" data-rg-add>${__("＋ Add a rule")}</button></div>
    <div class="ds-field"><label class="check"><input type="checkbox" id="rg-strict" ${RG.edit.strict ? "checked" : ""}> ${__("Strict mode: never fall back to the image's own registry (Docker Hub)")}</label>
      <div class="dim small">${__("Off: an image none of the targets has comes from Docker Hub, and the pull says so. On: the pull fails instead.")}</div></div>
    <div class="row"><button class="btn primary" data-rg-save ${dirty && !RG.saving ? "" : "disabled"}>${__("Save")}</button>
      <button class="btn" data-rg-discard ${dirty ? "" : "disabled"}>${__("Discard")}</button>
      <span class="spacer" style="flex:1"></span>
      <input type="text" id="rg-try" class="mono" placeholder="postgres:16" spellcheck="false" value="${esc(RG.plan ? RG.plan.image : "")}">
      <button class="btn" data-rg-try title="${__("Where a pull of it would go, without pulling it (saved settings)")}">${__("Try an image")}</button></div>
    ${lines.length ? `<ol class="small rg-plan">${lines.map((l) => `<li><span class="mono">${esc(l.ref)}</span> <span class="dim">· ${esc(l.from)}${l.own ? " · " + esc(__("its own registry")) : ""}</span></li>`).join("")}</ol>
      ${RG.plan.strict && !lines[lines.length - 1].own ? `<div class="dim small">${__("Strict mode: Docker Hub is not tried.")}</div>` : ""}` : ""}
    <div class="small dim ds-help" style="margin-left:0">${__("Kept on this computer in <span class=\"mono\">{0}</span>. The logins stay with docker login: Rıhtım keeps none.", esc(RG.view.path || "registries.json"))}</div></div>`;
}

// Typing does not paint again (the caret stays); only the buttons follow.
function rgButtons() {
  const dirty = rgDirty();
  const save = document.querySelector("[data-rg-save]"), discard = document.querySelector("[data-rg-discard]");
  if (save) save.disabled = !dirty || RG.saving;
  if (discard) discard.disabled = !dirty;
}

document.addEventListener("input", (ev) => {
  const d = ev.target.dataset || {};
  if (!RG.edit) return;
  if (d.rgSrc !== undefined) { RG.edit.rules[+d.rgSrc].source = ev.target.value; rgButtons(); }
  if (d.rgTgt !== undefined) { RG.edit.rules[+d.rgTgt].targets = rgSplit(ev.target.value); rgButtons(); }
});

document.addEventListener("change", (ev) => {
  if (ev.target.id === "rg-strict" && RG.edit) { RG.edit.strict = ev.target.checked; rgButtons(); }
});

document.addEventListener("keydown", (ev) => {
  if (ev.target.id === "rg-try" && ev.key === "Enter") { ev.preventDefault(); rgTry(); }
});

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-rg-add],[data-rg-del],[data-rg-save],[data-rg-discard],[data-rg-try]");
  if (!el || el.disabled || !RG.edit) return;
  const d = { ...el.dataset };
  if (d.rgAdd !== undefined) { RG.edit.rules.push({ source: RG.edit.rules.some((r) => r.source === "docker.io") ? "" : "docker.io", targets: [] }); return paintSettings(); }
  if (d.rgDel !== undefined) { RG.edit.rules.splice(+d.rgDel, 1); return paintSettings(); }
  if (d.rgDiscard !== undefined) { RG.edit = rgClean(RG.view.settings); return paintSettings(); }
  if (d.rgSave !== undefined) return rgSave();
  if (d.rgTry !== undefined) return rgTry();
});
