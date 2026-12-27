// Disk warnings on every screen: a drive of this computer running out of space (the system drive,
// the one Docker Desktop's disk image is on, and the one a Linux engine keeps its data on), and
// Docker holding much it could free. The thresholds are the user's; a warning can be hidden until it
// gets worse; the dot beside the Docker menu always tells how things stand.
"use strict";

const HL = { data: null, loading: false, editing: null };

const HL_DEFAULTS = { driveWarnPct: 15, driveWarnGB: 20, driveBadPct: 7, driveBadGB: 8, dockerWarnGB: 10, dockerBadGB: 30 };
const HL_KEY = "rihtim.health";
const HL_DISMISSED = "rihtim.health.dismissed";
const RANK = { ok: 0, warn: 1, bad: 2 };

function hlThresholds() {
  try { return { ...HL_DEFAULTS, ...JSON.parse(localStorage.getItem(HL_KEY) || "{}") }; } catch (e) { return { ...HL_DEFAULTS }; }
}

function hlDismissed() {
  try { return JSON.parse(localStorage.getItem(HL_DISMISSED) || "{}"); } catch (e) { return {}; }
}

// The level of a drive by the user's thresholds; 0 turns a check off.
function driveLevel(d) {
  const t = hlThresholds();
  const freePct = d.total ? d.free / d.total * 100 : 100;
  const gb = d.free / 1e9;
  const under = (pct, g) => (pct > 0 && freePct < pct) || (g > 0 && gb < g);
  if (under(t.driveBadPct, t.driveBadGB)) return "bad";
  if (under(t.driveWarnPct, t.driveWarnGB)) return "warn";
  return "";
}

async function loadHealth() {
  if (HL.loading) return;
  HL.loading = true;
  try { HL.data = await api().DiskHealth(); } catch (e) { /* a nicety: no warning */ }
  HL.loading = false;
  paintHealth();
}

// Every warning that holds now, hidden or not.
function healthWarnings() {
  const h = HL.data;
  if (!h) return [];
  const t = hlThresholds();
  const out = [];
  const dockerMounts = (h.docker || []).map((x) => x.mount);
  for (const d of h.disks || []) {
    if (!d.system && !d.dockerData && !dockerMounts.includes(d.mount)) continue;
    const lvl = driveLevel(d);
    if (!lvl) continue;
    const img = (h.docker || []).filter((x) => x.mount === d.mount).reduce((a, x) => a + x.size, 0);
    out.push({
      id: `drive:${d.mount}`, level: lvl, go: "computer",
      title: `${__("{0} is {1}% full", d.mount, Math.round(d.usage))}`,
      body: `${__("{0} free of {1}", bytes(d.free), bytes(d.total))}${img ? ` ${__("· Docker's disk image {0}", bytes(img))}` : ""}${d.dockerData ? ` ${__("· Docker's data ({0})", d.dockerRoot)}` : ""}`,
    });
  }
  const usage = h.dockerUsage || [];
  const total = usage.reduce((a, u) => a + u.size, 0);
  const free = usage.reduce((a, u) => a + u.reclaimable, 0);
  const gb = free / 1e9;
  const lvl = t.dockerBadGB > 0 && gb >= t.dockerBadGB ? "bad" : t.dockerWarnGB > 0 && gb >= t.dockerWarnGB ? "warn" : "";
  if (lvl) {
    out.push({
      id: "docker:free", level: lvl, go: "overview",
      title: `${__("Docker can free {0}", bytes(free))}`,
      body: `${__("of {0}: unused images, stopped containers, build cache", bytes(total))}`,
    });
  }
  return out;
}

// A hidden warning stays hidden until it gets worse; once it clears, the next one shows again.
function visibleWarnings(all) {
  const dismissed = hlDismissed();
  const kept = {};
  for (const w of all) if (dismissed[w.id]) kept[w.id] = dismissed[w.id];
  localStorage.setItem(HL_DISMISSED, JSON.stringify(kept));
  return all.filter((w) => !kept[w.id] || RANK[w.level] > RANK[kept[w.id]]);
}

function paintHealth() {
  const all = healthWarnings();
  const list = visibleWarnings(all);
  const el = document.getElementById("health");
  if (el) {
    el.classList.toggle("hidden", !list.length);
    el.innerHTML = list.map((w) => `<div class="health-item ${w.level}">
        <button class="hi-main" data-health="${w.go}" title="${esc(w.title)}: ${esc(w.body)}
${__("Open {0}", w.go === "computer" ? __("This computer") : __("Docker's overview"))}">
          <span class="hi-icon">${w.level === "bad" ? "!" : "◔"}</span>
          <span class="hi-text"><b>${esc(w.title)}</b><span>${esc(w.body)}</span></span>
        </button>
        <span class="hi-actions">
          <button class="hi-btn" data-health-dismiss="${esc(w.id)}" data-level="${w.level}" title="${__("Hide until it gets worse")}">×</button>
          <button class="hi-btn" data-health-settings title="${__("Warning thresholds")}">⚙</button>
        </span>
      </div>`).join("");
  }
  paintHealthDot(all);
}

// The dot beside the Docker menu: green when all is well, amber or red by the worst warning, hidden
// ones included.
function paintHealthDot(all) {
  const dot = document.getElementById("health-dot");
  if (!dot) return;
  if (!HL.data) { dot.className = "health-dot hidden"; return; }
  const worst = all.reduce((a, w) => (RANK[w.level] > RANK[a] ? w.level : a), "ok");
  dot.className = `health-dot ${worst}`;
  dot.textContent = worst === "ok" ? "✓" : "!";
  dot.title = worst === "ok"
    ? __("All good: the drives have room and Docker holds little it could free")
    : all.map((w) => `${w.level === "bad" ? __("Error") : __("Warning")}: ${w.title}`).join("\n");
}

// --- thresholds --------------------------------------------------------------------------------------

const HL_FIELDS = [
  [__("Drives"), __("The system drive and the ones Docker keeps its data on."), [
    ["warn", __("Warn when free space is under"), [["driveWarnPct", "%"], ["driveWarnGB", "GB"]]],
    ["bad", __("Error when free space is under"), [["driveBadPct", "%"], ["driveBadGB", "GB"]]],
  ]],
  [__("Docker"), __("What unused images, stopped containers, volumes and build cache take."), [
    ["warn", __("Warn when it can free more than"), [["dockerWarnGB", "GB"]]],
    ["bad", __("Error when it can free more than"), [["dockerBadGB", "GB"]]],
  ]],
];

function openHealthSettings() {
  HL.editing = hlThresholds();
  paintHealthSettings();
  const first = document.querySelector("[data-hl-field]");
  if (first) first.focus();
}

function paintHealthSettings() {
  let host = document.getElementById("hl-modal");
  if (!HL.editing) { if (host) host.remove(); return; }
  if (!host) {
    host = document.createElement("div");
    host.id = "hl-modal";
    host.className = "modal-back";
    document.body.appendChild(host);
  }
  const v = HL.editing;
  host.innerHTML = `<div class="modal hl-modal">
    <h2>${__("Disk warnings")}</h2>
    ${HL_FIELDS.map(([title, hint, rows]) => `<div class="hl-group"><div class="hl-head"><b>${title}</b><span class="dim small">${hint}</span></div>
      ${rows.map(([lvl, label, inputs]) => `<div class="hl-row"><span class="hl-level ${lvl}">${lvl === "bad" ? __("Error") : __("Warning")}</span><span>${label}</span>
        ${inputs.map(([k, unit], i) => `${i ? `<span class="dim">${__("or")}</span>` : ""}<label class="hl-input"><input type="number" min="0" step="1" data-hl-field="${k}" value="${v[k]}"><span class="dim">${unit}</span></label>`).join("")}
      </div>`).join("")}</div>`).join("")}
    <p class="dim small" style="margin:4px 0 14px">${__("0 turns a check off. A hidden warning shows again when it gets worse.")}</p>
    <div class="row"><button class="btn" data-hl-reset>${__("Defaults")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn" data-hl-cancel>${__("Cancel")}</button><button class="btn primary" data-hl-save>${__("Save")}</button></div>
  </div>`;
}

function saveHealthSettings() {
  for (const input of document.querySelectorAll("[data-hl-field]")) {
    const n = Number(input.value);
    HL.editing[input.dataset.hlField] = input.value !== "" && Number.isFinite(n) && n >= 0 ? n : HL_DEFAULTS[input.dataset.hlField];
  }
  localStorage.setItem(HL_KEY, JSON.stringify(HL.editing));
  HL.editing = null;
  paintHealthSettings();
  paintHealth();
  if (typeof paintDocker === "function") paintDocker();
  if (typeof paintPrefs === "function" && state.view === "settings") paintPrefs();
  toast(__("Warning thresholds saved"));
}

// --- input ---------------------------------------------------------------------------------------------

document.addEventListener("click", (ev) => {
  const t = ev.target;
  const dismiss = t.closest("[data-health-dismiss]");
  if (dismiss) {
    const d = hlDismissed();
    d[dismiss.dataset.healthDismiss] = dismiss.dataset.level;
    localStorage.setItem(HL_DISMISSED, JSON.stringify(d));
    return paintHealth();
  }
  if (t.closest("[data-health-settings]")) return openHealthSettings();
  if (t.closest("[data-hl-save]")) return saveHealthSettings();
  if (t.closest("[data-hl-cancel]") || t.id === "hl-modal") { HL.editing = null; return paintHealthSettings(); }
  if (t.closest("[data-hl-reset]")) { HL.editing = { ...HL_DEFAULTS }; return paintHealthSettings(); }
  const el = t.closest("[data-health]");
  if (!el) return;
  dk.tab = el.dataset.health;
  state.view = "docker";
  render();
});

document.addEventListener("keydown", (ev) => {
  if (!HL.editing) return;
  if (ev.key === "Escape") { HL.editing = null; paintHealthSettings(); }
  if (ev.key === "Enter" && ev.target.closest && ev.target.closest("#hl-modal")) saveHealthSettings();
});

window.addEventListener("DOMContentLoaded", () => {
  setTimeout(loadHealth, 1500);
  setInterval(loadHealth, 120000);
});
