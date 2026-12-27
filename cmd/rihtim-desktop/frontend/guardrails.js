// Production Guardrails (Auto-Prune + Crash Alert Webhook) and Scheduled Volume Backups UI.
// Uses app.js helpers ($, esc, api, toast) and docker.js helpers (bytes, dk).
"use strict";

const GR = {
  cfg: null,
  edit: null,    // the form with changes that are not saved: every repaint draws it, so none is lost
  error: "",
  pruning: false,
  testing: false,
  saving: false,
  get dirty() { return this.edit !== null; },
};

const BK = {
  jobs: [],
  open: false,
  editing: null, // null or BackupJob form object
  running: {},   // jobId -> {started, volume, index, total}
  volQuery: "",
  showAnon: false,
  saving: false,
  error: "",
  live: null,    // the "back up now" dialog of a volume that running containers use: {volume, users}
};

// The running containers that mount a volume: copying a volume they write to (a database above all)
// can catch it half-written, and the archive may not restore.
function bkRunningUsers(volume) {
  return ((typeof dk !== "undefined" && dk.containers) || []).filter((c) => c.state === "running" && (c.mounts || []).includes(volume));
}

const BK_LIVE_HELP = __("The volume is copied while its containers keep running. A database writing at that moment can leave a copy that will not restore cleanly.");

async function grLoad() {
  try {
    GR.cfg = await api().GuardrailsConfig();
    GR.error = "";
  } catch (e) {
    GR.error = String(e);
  }
  if (state.view === "docker" && dk.tab === "settings" && typeof paintSettings === "function") {
    paintSettings();
  }
}

function grUpdateSavebar() {
  const bar = $("#gr-savebar");
  if (!bar) return;
  bar.classList.toggle("dirty", GR.dirty);
  const lbl = bar.querySelector(".gr-dirty-label");
  if (lbl) lbl.textContent = GR.dirty ? __("Unsaved guardrail changes") : __("Guardrails are up to date");
  const save = bar.querySelector("[data-gr-save]");
  if (save) save.disabled = GR.saving || !GR.dirty;
  const disc = bar.querySelector("[data-gr-discard]");
  if (disc) disc.disabled = GR.saving || !GR.dirty;
}

// Saves the form as it is now. What is typed while the save is on its way stays unsaved.
async function grSave() {
  const sent = GR.edit;
  GR.cfg = await api().SaveGuardrailsConfig(sent || GR.cfg);
  if (GR.edit === sent) GR.edit = null;
}

function grFormConfig() {
  const c = GR.cfg ? JSON.parse(JSON.stringify(GR.cfg)) : {
    logRotationCheck: true,
    recommendedMaxSize: "10m",
    recommendedMaxFile: "3",
    autoPrune: { enabled: false, thresholdGb: 10, intervalMinutes: 30, pruneDanglingImages: true, pruneBuildCache: true, dryRun: false },
    crashAlert: { enabled: false, webhookUrl: "", format: "generic", groups: ["core"], services: [], notifyAll: false, cooldownSeconds: 60 },
  };
  const chk = (id, fb) => { const el = document.getElementById(id); return el ? el.checked : fb; };
  const val = (id, fb) => { const el = document.getElementById(id); return el ? el.value : fb; };
  const num = (id, fb) => { const n = Number(val(id, fb)); return Number.isFinite(n) && n > 0 ? n : fb; };
  const csv = (id, fb) => {
    const el = document.getElementById(id);
    if (!el) return fb || [];
    return el.value.split(",").map((x) => x.trim()).filter(Boolean);
  };

  c.autoPrune.enabled = chk("gr-ap-on", c.autoPrune.enabled);
  c.autoPrune.thresholdGb = num("gr-ap-gb", c.autoPrune.thresholdGb || 10);
  c.autoPrune.intervalMinutes = num("gr-ap-min", c.autoPrune.intervalMinutes || 30);
  c.autoPrune.pruneDanglingImages = chk("gr-ap-img", c.autoPrune.pruneDanglingImages);
  c.autoPrune.pruneBuildCache = chk("gr-ap-bc", c.autoPrune.pruneBuildCache);
  c.autoPrune.dryRun = chk("gr-ap-dry", c.autoPrune.dryRun);

  c.crashAlert.enabled = chk("gr-ca-on", c.crashAlert.enabled);
  c.crashAlert.webhookUrl = val("gr-ca-url", c.crashAlert.webhookUrl).trim();
  c.crashAlert.format = val("gr-ca-fmt", c.crashAlert.format || "generic");
  c.crashAlert.groups = csv("gr-ca-groups", c.crashAlert.groups);
  c.crashAlert.services = csv("gr-ca-services", c.crashAlert.services);
  c.crashAlert.notifyAll = chk("gr-ca-all", c.crashAlert.notifyAll);
  c.crashAlert.cooldownSeconds = num("gr-ca-cool", c.crashAlert.cooldownSeconds || 60);
  return c;
}

function guardrailsHTML() {
  if (!GR.cfg) return (GR.error ? `<div class="note">${esc(GR.error)}</div>` : loadingNote(__("Loading production guardrails…")));
  const form = GR.edit || GR.cfg;
  const ap = form.autoPrune || {};
  const ca = form.crashAlert || {};
  const ran = GR.cfg.autoPrune || {};
  const sent = GR.cfg.crashAlert || {};
  return `<div class="ds-cols gr-cols">
    <div class="card">
      <h2>${__("Auto-Prune <span class=\"hint\">automatic dangling image &amp; build cache cleanup</span>")}</h2>
      <div class="ds-field"><label class="check ds-check"><input type="checkbox" id="gr-ap-on" ${ap.enabled ? "checked" : ""}> <span>${__("Enable scheduled auto-prune")}</span></label></div>
      <div class="ds-field"><label class="ds-row"><span>${__("Threshold")}</span><input type="number" min="1" step="1" class="ds-num" id="gr-ap-gb" value="${esc(ap.thresholdGb ?? 10)}"><span class="dim small">${__("GB reclaimable")}</span></label></div>
      <div class="ds-field"><label class="ds-row"><span>${__("Check every")}</span><input type="number" min="5" step="5" class="ds-num" id="gr-ap-min" value="${esc(ap.intervalMinutes ?? 30)}"><span class="dim small">${__("minutes")}</span></label></div>
      <div class="ds-field"><label class="check"><input type="checkbox" id="gr-ap-img" ${ap.pruneDanglingImages !== false ? "checked" : ""}> <span>${__("Prune dangling images")}</span></label></div>
      <div class="ds-field"><label class="check"><input type="checkbox" id="gr-ap-bc" ${ap.pruneBuildCache !== false ? "checked" : ""}> <span>${__("Prune build cache")}</span></label></div>
      <div class="ds-field"><label class="check"><input type="checkbox" id="gr-ap-dry" ${ap.dryRun ? "checked" : ""}> <span>${__("Dry run only (log without deleting)")}</span></label></div>
      ${ago(ran.lastRun) ? `<div class="small dim ds-help" style="margin-left:0;margin-top:8px">${__("Last check: {0}", esc(ago(ran.lastRun)))}${ran.lastFreedBytes ? ` ${__("· freed")} <b>${bytes(ran.lastFreedBytes)}</b>` : ""}${ran.lastError ? ` · <span class="bad-text">${esc(ran.lastError)}</span>` : ""}</div>` : ""}
      <div class="row" style="margin-top:12px">
        <button class="btn" data-gr-prune-now ${GR.pruning ? "disabled" : ""}>${GR.pruning ? `<span class="spinner"></span>${__("Checking…")}` : `${IC.play}${__("Run prune check now")}`}</button>
      </div>
    </div>

    <div class="card">
      <h2>${__("Crash Alert Webhook <span class=\"hint\">Docker /events listener (die, OOM, unhealthy)</span>")}</h2>
      <div class="ds-field"><label class="check ds-check"><input type="checkbox" id="gr-ca-on" ${ca.enabled ? "checked" : ""}> <span>${__("Send webhook on unexpected container crash")}</span></label></div>
      <div class="ds-field"><label class="ds-row"><span>${__("Webhook URL")}</span><input type="text" class="ds-text" id="gr-ca-url" value="${esc(ca.webhookUrl || "")}" placeholder="https://hooks.slack.com/services/..." spellcheck="false"></label></div>
      <div class="ds-field"><label class="ds-row"><span>${__("Payload format")}</span>
        <select id="gr-ca-fmt">
          <option value="generic" ${ca.format === "generic" ? "selected" : ""}>${__("Generic JSON")}</option>
          <option value="slack" ${ca.format === "slack" ? "selected" : ""}>${__("Slack")}</option>
          <option value="discord" ${ca.format === "discord" ? "selected" : ""}>${__("Discord")}</option>
        </select></label></div>
      <div class="ds-field"><label class="ds-row"><span>${__("Critical groups")}</span><input type="text" class="ds-text" id="gr-ca-groups" value="${esc((ca.groups || []).join(", "))}" placeholder="${__("core, infra")}" spellcheck="false"></label></div>
      <div class="ds-field"><label class="ds-row"><span>${__("Services")}</span><input type="text" class="ds-text" id="gr-ca-services" value="${esc((ca.services || []).join(", "))}" placeholder="${__("postgres, kafka")}" spellcheck="false"></label></div>
      <div class="ds-field"><label class="check"><input type="checkbox" id="gr-ca-all" ${ca.notifyAll ? "checked" : ""}> <span>${__("Alert on all containers (ignore group/service filter)")}</span></label></div>
      <div class="ds-field"><label class="ds-row"><span>${__("Cooldown")}</span><input type="number" min="5" step="5" class="ds-num" id="gr-ca-cool" value="${esc(ca.cooldownSeconds ?? 60)}"><span class="dim small">${__("seconds per container")}</span></label></div>
      ${ago(sent.lastSent) ? `<div class="small dim ds-help" style="margin-left:0;margin-top:8px">${__("Last alert: {0}", esc(ago(sent.lastSent)))}${sent.lastError ? ` · <span class="bad-text">${esc(sent.lastError)}</span>` : __(" · delivered")}</div>` : ""}
      <div class="row" style="margin-top:12px">
        <button class="btn" data-gr-test-wh ${GR.testing ? "disabled" : ""}>${GR.testing ? `<span class="spinner"></span>${__("Sending…")}` : __("Send test webhook")}</button>
      </div>
    </div>
  </div>
  <div class="gr-savebar ${GR.dirty ? "dirty" : ""}" id="gr-savebar">
    <span class="gr-dirty-label">${GR.dirty ? __("Unsaved guardrail changes") : __("Guardrails are up to date")}</span>
    <span class="spacer"></span>
    <button class="btn" data-gr-discard ${GR.saving || !GR.dirty ? "disabled" : ""}>${__("Discard")}</button>
    <button class="btn primary" data-gr-save ${GR.saving || !GR.dirty ? "disabled" : ""}>${GR.saving ? `<span class="spinner"></span>${__("Saving…")}` : __("Save Guardrails")}</button>
  </div>`;
}

// --- Scheduled Volume Backups ---------------------------------------------------------------------

async function openBackupModal(preselectVolume) {
  BK.open = true;
  BK.error = "";
  BK.editing = preselectVolume ? newBackupJob(preselectVolume) : null;
  paintBackupModal();
  try {
    BK.jobs = (await api().BackupJobs()) || [];
  } catch (e) {
    BK.error = String(e);
  }
  paintBackupModal();
}

const BK_DAYS = [["mon", __("Monday")], ["tue", __("Tuesday")], ["wed", __("Wednesday")], ["thu", __("Thursday")], ["fri", __("Friday")], ["sat", __("Saturday")], ["sun", __("Sunday")]];
function bkDayLabel(d) { const f = BK_DAYS.find(([v]) => v === d); return f ? f[1] : d; }

function newBackupJob(vol) {
  return {
    id: "",
    name: vol ? `${__("{0} backup", vol)}` : "",
    enabled: true,
    volumes: vol ? [vol] : [],
    schedule: "daily",
    scheduleTime: "03:00",
    retention: 7,
    stopContainers: false,
    destination: {
      type: "local",
      localDir: "",
      s3Endpoint: "",
      s3Region: "us-east-1",
      s3Bucket: "",
      s3Prefix: "",
      s3AccessKey: "",
      s3SecretKey: "",
      s3PathStyle: true,
    },
  };
}

function paintBackupModal() {
  let host = $("#bk-modal");
  if (!BK.open) { if (host) host.remove(); return; }
  if (!host) {
    host = document.createElement("div");
    host.id = "bk-modal";
    host.className = "modal-back";
    document.body.appendChild(host);
  }

  const vols = (dk.objects && dk.objects.volumes) || [];
  const e = BK.editing;
  const dest = e ? (e.destination || {}) : {};

  host.innerHTML = `<div class="modal bk-modal">
    <div class="row"><h2 style="margin:0">${e ? (e.id ? `${__("Edit backup · {0}", esc(e.name))}` : __("New scheduled backup")) : __("Scheduled volume backups")}</h2>
      <span class="spacer" style="flex:1"></span>
      ${!e ? `<button class="btn primary small-btn" data-bk-new>${__("＋ New schedule")}</button>` : ""}
      <button class="btn" data-bk-close>${__("Close")}</button>
    </div>
    ${BK.error ? `<div class="note error" style="margin:10px 0 0">${esc(BK.error)}</div>` : ""}
    ${e ? `<div class="bk-form">
      <label class="field"><span>${__("Job name")}</span><input type="text" id="bk-name" value="${esc(e.name)}" placeholder="${__("Nightly DB backup")}"></label>
      <label class="check" style="margin-left:150px"><input type="checkbox" id="bk-enabled" ${e.enabled ? "checked" : ""}> ${__("Enabled")}</label>
      <div class="field" style="align-items:start"><span>${__("Volumes")}</span>
        ${vols.length ? bkVolumePicker(vols, e) : `<div class="bk-vols"><input type="text" id="bk-vols-csv" value="${esc((e.volumes || []).join(", "))}" placeholder="${__("pgdata, redis_data")}"></div>`}
      </div>
      <div class="field"><span>${__("Schedule")}</span>
        <div class="bk-inline">
          <select id="bk-sched">
            <option value="hourly" ${e.schedule === "hourly" ? "selected" : ""}>${__("Hourly")}</option>
            <option value="daily" ${e.schedule === "daily" ? "selected" : ""}>${__("Daily")}</option>
            <option value="weekly" ${e.schedule === "weekly" ? "selected" : ""}>${__("Weekly")}</option>
            <option value="every:6h" ${e.schedule === "every:6h" ? "selected" : ""}>${__("Every 6 hours")}</option>
            <option value="every:12h" ${e.schedule === "every:12h" ? "selected" : ""}>${__("Every 12 hours")}</option>
          </select>
          ${e.schedule === "weekly" ? `<select id="bk-day" title="${__("Day of the week")}">${BK_DAYS.map(([v, l]) => `<option value="${v}" ${(e.scheduleDay || "mon") === v ? "selected" : ""}>${l}</option>`).join("")}</select>` : ""}
          ${e.schedule === "daily" || e.schedule === "weekly" ? `<span class="dim small">${__("at")}</span><input type="time" id="bk-time" required value="${esc(bkValidTime(e.scheduleTime) ? bkPadTime(e.scheduleTime) : "03:00")}" title="${__("Time of day (24-hour)")}">` : ""}
          <span class="dim small">${__("Keep")}</span>
          <input type="number" id="bk-ret" min="1" style="width:66px" value="${esc(e.retention || 7)}">
          <span class="dim small">${__("backups")}</span>
        </div>
      </div>
      ${(() => {
        const users = [...new Set((e.volumes || []).flatMap((v) => bkRunningUsers(v).map((c) => c.service || c.name)))];
        return `<div class="field" style="align-items:start"><span>${__("Running containers")}</span><div>
          <label class="check"><input type="checkbox" id="bk-stop" ${e.stopContainers ? "checked" : ""}> ${__("Stop the containers using these volumes during the backup, then start them again")}</label>
          ${e.stopContainers ? `<div class="small dim ds-help" style="margin:6px 0 0">${__("A consistent copy: the services are down for the seconds the copy takes.")}</div>`
            : `<div class="note warn bk-live-warn" style="margin:8px 0 0"><b>${__("⚠ Live copy.")}</b> ${BK_LIVE_HELP}
              ${users.length ? `<br>${__("Running now on the selected volumes: <b>{0}</b>.", users.map(esc).join(", "))}` : ""}
              ${__("For databases, tick the box above, or back up with the database's own tool (pg_dump, mysqldump…).")}</div>`}
        </div></div>`;
      })()}
      <label class="field"><span>${__("Destination")}</span>
        <select id="bk-dest-type">
          <option value="local" ${dest.type !== "s3" ? "selected" : ""}>${__("Local directory (.tar.gz)")}</option>
          <option value="s3" ${dest.type === "s3" ? "selected" : ""}>${__("S3-compatible storage (S3 / MinIO / R2)")}</option>
        </select>
      </label>
      ${dest.type === "s3" ? `
        <label class="field"><span>${__("Endpoint")}</span><input type="text" id="bk-s3-ep" class="mono" value="${esc(dest.s3Endpoint || "")}" placeholder="https://s3.eu-central-1.amazonaws.com, http://localhost:9000"></label>
        <label class="field"><span>${__("Region")}</span><input type="text" id="bk-s3-reg" value="${esc(dest.s3Region || "us-east-1")}"></label>
        <label class="field"><span>${__("Bucket")}</span><input type="text" id="bk-s3-bkt" class="mono" value="${esc(dest.s3Bucket || "")}" placeholder="my-backups"></label>
        <label class="field"><span>${__("Key prefix")}</span><input type="text" id="bk-s3-pfx" class="mono" value="${esc(dest.s3Prefix || "")}" placeholder="rihtim/prod"></label>
        <label class="field"><span>${__("Access key")}</span><input type="text" id="bk-s3-ak" class="mono" value="${esc(dest.s3AccessKey || "")}"></label>
        <label class="field"><span>${__("Secret key")}</span><input type="password" id="bk-s3-sk" class="mono" value="${esc(dest.s3SecretKey || "")}"></label>
        <label class="check" style="margin-left:150px"><input type="checkbox" id="bk-s3-path" ${dest.s3PathStyle ? "checked" : ""}> ${__("Use path-style URL (recommended for MinIO)")}</label>
      ` : `
        <div class="field"><span>${__("Folder")}</span>
          <div class="bk-folder-row">
            <input type="text" id="bk-local-dir" class="mono" value="${esc(dest.localDir || "")}" placeholder="${__("Default app backup folder")}">
            <button class="btn" type="button" data-bk-browse>${__("Browse…")}</button>
          </div>
        </div>
      `}
      <div class="row sw-actions">
        <button class="btn" data-bk-edit-cancel>${__("Back")}</button>
        <span class="spacer" style="flex:1"></span>
        <button class="btn primary" data-bk-save ${BK.saving ? "disabled" : ""}>${BK.saving ? __("Saving…") : __("Save schedule")}</button>
      </div>
    </div>` : `<div class="bk-list">${BK.jobs.length ? `<table class="grid">
      <tr><th>${__("Job")}</th><th>${__("Volumes")}</th><th>${__("Schedule")}</th><th>${__("Target")}</th><th>${__("Last run")}</th><th>${__("Next run")}</th><th></th></tr>
      ${BK.jobs.map((j) => `<tr>
        <td><b>${esc(j.name)}</b> ${j.enabled ? `<span class="tag on">${__("on")}</span>` : `<span class="tag">${__("off")}</span>`}
          ${j.stopContainers ? `<span class="tag" title="${__("Its containers are stopped for the copy and started again")}">${__("stops containers")}</span>` : `<span class="tag warn-text" title="${esc(BK_LIVE_HELP)}">${__("⚠ live copy")}</span>`}</td>
        <td class="mono small">${esc((j.volumes || []).join(", "))}</td>
        <td class="small">${esc(j.schedule)}${j.scheduleDay ? ` · ${esc(bkDayLabel(j.scheduleDay))}` : ""}${j.scheduleTime ? ` @ ${esc(j.scheduleTime)}` : ""}</td>
        <td class="mono small">${j.destination && j.destination.type === "s3" ? `s3://${esc(j.destination.s3Bucket)}` : esc((j.destination && j.destination.localDir) || "default")}</td>
        ${BK.running[j.id] ? `<td class="small bk-progress" data-bk-progress="${esc(j.id)}">${bkProgressHTML(j.id)}</td>`
          : `<td class="small ${j.lastStatus === "error" ? "bad-text" : "dim"}" title="${esc(j.lastError || "")}">${ago(j.lastRun) ? `${esc(ago(j.lastRun))} · ${esc(j.lastStatus || "ok")}` : "never"}${bkLastFolder(j)}</td>`}
        <td class="small dim" title="${esc(j.nextRun ? new Date(j.nextRun).toLocaleString() : "")}">${bkNextRun(j)}</td>
        <td class="acts" style="white-space:nowrap;text-align:right"><span class="ct-acts">
          <button class="btn small-btn" data-bk-run="${esc(j.id)}" ${BK.running[j.id] ? "disabled" : ""}>${BK.running[j.id] ? `<span class="spinner"></span> ${__("Running…")}` : `${IC.play}${__("Run")}`}</button>
          <button class="icon-btn" data-bk-restore="${esc((j.volumes || []).join(","))}" title="${__("Restore from a backup…")}">${IC.restore}</button>
          <button class="icon-btn" data-bk-edit="${esc(j.id)}" title="${__("Edit")}">${IC.edit}</button>
          <button class="icon-btn danger" data-bk-del="${esc(j.id)}" data-name="${esc(j.name)}" title="${__("Delete")}">${IC.trash}</button>
        </span></td>
      </tr>`).join("")}</table>` : `<div class="note" style="margin-top:12px">${__("No scheduled volume backups yet. Click <b>＋ New schedule</b> to automate local or S3 tar.gz backups.")}</div>`}</div>`}
  </div>`;
  bkFilterVolumes();
  if (Object.keys(BK.running).length) bkStartTicker();
}

function bkValidTime(t) {
  return /^([01]?\d|2[0-3]):[0-5]\d$/.test(String(t || "").trim());
}

function bkPadTime(t) {
  const [h, m] = String(t).trim().split(":");
  return `${h.padStart(2, "0")}:${m}`;
}

// Volume picker: a search box, anonymous (hash-named) volumes hidden unless asked for or already
// selected, and selected volumes listed first.
function bkVolumePicker(vols, e) {
  const sel = new Set(e.volumes || []);
  const anonCount = vols.filter((v) => v.anonymous && !sel.has(v.name)).length;
  const sorted = [...vols].sort((a, b) => (sel.has(b.name) - sel.has(a.name)) || (a.anonymous - b.anonymous) || a.name.localeCompare(b.name));
  return `<div class="bk-vol-picker">
    <div class="bk-vol-tools">
      <input type="search" id="bk-vol-q" placeholder="${__("Search {0} volumes…", vols.length)}" value="${esc(BK.volQuery)}" autocomplete="off">
      ${anonCount ? `<label class="check small"><input type="checkbox" id="bk-vol-anon" ${BK.showAnon ? "checked" : ""}> ${__("Show {0} anonymous", anonCount)}</label>` : ""}
      <span class="dim small" id="bk-vol-count"></span>
    </div>
    <div class="bk-vols">${sorted.map((v) => `<label class="bk-vol-row${v.anonymous ? " anon" : ""}" data-name="${esc(v.name.toLowerCase())} ${esc((v.project || "").toLowerCase())}">
        <input type="checkbox" class="bk-vol-chk" value="${esc(v.name)}" ${sel.has(v.name) ? "checked" : ""}>
        <span class="bk-vol-name mono" title="${esc(v.name)}">${v.anonymous ? `${esc(v.name.slice(0, 12))}… <span class="tag">${__("anonymous")}</span>` : esc(v.name)}</span>
        ${v.project ? `<span class="tag">${esc(v.project)}</span>` : ""}
        <span class="mono small dim">${bytes(v.size)}</span>
      </label>`).join("")}
      <div class="dim small bk-vol-empty" hidden>${__("No volume matches.")}</div>
    </div>
  </div>`;
}

// Shows or hides picker rows without repainting, so typing keeps focus and ticked boxes.
function bkFilterVolumes() {
  const q = BK.volQuery.trim().toLowerCase();
  let shown = 0, total = 0;
  document.querySelectorAll("#bk-modal .bk-vol-row").forEach((row) => {
    total++;
    const checked = row.querySelector(".bk-vol-chk").checked;
    const anonOk = BK.showAnon || !row.classList.contains("anon") || checked;
    const show = anonOk && (!q || row.dataset.name.includes(q));
    row.hidden = !show;
    if (show) shown++;
  });
  const empty = document.querySelector("#bk-modal .bk-vol-empty");
  if (empty) empty.hidden = shown > 0;
  const cnt = document.getElementById("bk-vol-count");
  if (cnt) {
    const n = document.querySelectorAll("#bk-modal .bk-vol-chk:checked").length;
    cnt.textContent = `${__("{0} selected", n)}${shown < total ? ` ${__("· {0} of {1} shown", shown, total)}` : ""}`;
  }
}

function bkProgressHTML(id) {
  const r = BK.running[id];
  if (!r) return "";
  const secs = Math.floor((Date.now() - r.started) / 1000);
  const elapsed = `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`;
  const step = r.total ? `${r.index}/${r.total}${r.volume ? ` · <span class="mono">${esc(r.volume)}</span>` : ""}` : "starting";
  const pct = r.total ? Math.round(((r.index - 1) / r.total) * 100) : 0;
  return `<div class="bk-prog-line"><span class="spinner"></span> ${step} <span class="dim">${elapsed}</span></div>
    <div class="bk-prog-bar"><div style="width:${pct}%"></div></div>`;
}

let bkTicker = null;
function bkTick() {
  const ids = Object.keys(BK.running);
  if (!ids.length || !BK.open) { clearInterval(bkTicker); bkTicker = null; return; }
  ids.forEach((id) => {
    const cell = document.querySelector(`#bk-modal [data-bk-progress="${CSS.escape(id)}"]`);
    if (cell) cell.innerHTML = bkProgressHTML(id);
  });
}
function bkStartTicker() {
  if (!bkTicker) bkTicker = setInterval(bkTick, 1000);
}

if (window.runtime && window.runtime.EventsOn) {
  window.runtime.EventsOn("backup:progress", (p) => {
    if (!p || !p.jobId) return;
    if (p.done) {
      // A manual run clears its own state when the call returns; a scheduled run ends here.
      if (BK.running[p.jobId] && BK.running[p.jobId].scheduled) {
        delete BK.running[p.jobId];
        api().BackupJobs().then((jobs) => { BK.jobs = jobs || []; if (!BK.editing) paintBackupModal(); }).catch(() => {});
      }
      return;
    }
    const cur = BK.running[p.jobId];
    const fresh = !cur;
    BK.running[p.jobId] = { started: cur ? cur.started : Date.now(), scheduled: cur ? cur.scheduled : true, volume: p.volume, index: p.index, total: p.total };
    if (BK.open && !BK.editing) {
      if (fresh) paintBackupModal(); else bkTick();
      bkStartTicker();
    }
  });
}

// When the job runs next, as "in 3 h"; "off" for a job turned off.
function bkNextRun(j) {
  if (!j.enabled) return __("off");
  const t = Date.parse(j.nextRun || "");
  if (!t) return "—";
  const s = (t - Date.now()) / 1000;
  if (s < 60) return __("now");
  if (s < 3600) return `${__("in {0} min", Math.round(s / 60))}`;
  if (s < 86400) return `${__("in {0} h", Math.floor(s / 3600))}${Math.round((s % 3600) / 60) ? ` ${__("{0} min", Math.round((s % 3600) / 60))}` : ""}`;
  const d = new Date(t);
  return `${d.toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "short" })} ${d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}`;
}

// A "show in folder" link to the last run's archives, when they are on this computer.
function bkLastFolder(j) {
  const f = (j.lastFiles || []).find((a) => a.location && !a.location.startsWith("s3://"));
  return f ? `<br><button class="link small" style="white-space:nowrap" data-bk-reveal="${esc(f.location)}" title="${esc(f.location)}">${IC.folder} ${__("Show in folder")}</button>` : "";
}

function readBackupForm() {
  if (!BK.editing) return null;
  const e = BK.editing;
  const val = (id) => { const el = document.getElementById(id); return el ? el.value.trim() : ""; };
  const chk = (id) => { const el = document.getElementById(id); return !!(el && el.checked); };
  e.name = val("bk-name");
  e.enabled = chk("bk-enabled");
  const chks = [...document.querySelectorAll(".bk-vol-chk:checked")].map((x) => x.value);
  if (chks.length || document.querySelector(".bk-vol-chk")) {
    e.volumes = chks;
  } else {
    e.volumes = val("bk-vols-csv").split(",").map((x) => x.trim()).filter(Boolean);
  }
  e.schedule = val("bk-sched") || "daily";
  e.scheduleTime = document.getElementById("bk-time") ? val("bk-time") : "";
  e.scheduleDay = e.schedule === "weekly" ? (val("bk-day") || "mon") : "";
  e.retention = Math.max(1, Number(val("bk-ret")) || 7);
  e.stopContainers = chk("bk-stop");
  const dtype = val("bk-dest-type") || "local";
  e.destination = e.destination || {};
  e.destination.type = dtype;
  if (dtype === "s3") {
    e.destination.s3Endpoint = val("bk-s3-ep");
    e.destination.s3Region = val("bk-s3-reg") || "us-east-1";
    e.destination.s3Bucket = val("bk-s3-bkt");
    e.destination.s3Prefix = val("bk-s3-pfx");
    e.destination.s3AccessKey = val("bk-s3-ak");
    e.destination.s3SecretKey = val("bk-s3-sk");
    e.destination.s3PathStyle = chk("bk-s3-path");
  } else {
    e.destination.localDir = val("bk-local-dir");
  }
  return e;
}

document.addEventListener("input", (ev) => {
  if (ev.target.id === "bk-vol-q") { BK.volQuery = ev.target.value; bkFilterVolumes(); return; }
  if (ev.target.id && ev.target.id.startsWith("gr-")) { GR.edit = grFormConfig(); grUpdateSavebar(); }
});

document.addEventListener("change", (ev) => {
  if (ev.target.id && ev.target.id.startsWith("gr-")) { GR.edit = grFormConfig(); grUpdateSavebar(); return; }
  if (ev.target.id === "bk-vol-anon") { BK.showAnon = ev.target.checked; bkFilterVolumes(); return; }
  if ((ev.target.id === "bk-dest-type" || ev.target.id === "bk-sched" || ev.target.id === "bk-stop" || ev.target.classList.contains("bk-vol-chk")) && BK.editing) {
    readBackupForm();
    // Ticking a volume repaints the form (for the warning): keep the lists where they were scrolled.
    const keep = [".bk-vols", ".bk-form"].map((sel) => [sel, ($(sel) || {}).scrollTop || 0]);
    paintBackupModal();
    keep.forEach(([sel, top]) => { const el = $(sel); if (el) el.scrollTop = top; });
  }
});

document.addEventListener("click", async (ev) => {
  if (ev.target.id === "bk-modal") { BK.open = false; BK.editing = null; return paintBackupModal(); }
  const el = ev.target.closest("[data-gr-save],[data-gr-discard],[data-gr-prune-now],[data-gr-test-wh],[data-bk-open],[data-bk-close],[data-bk-new],[data-bk-edit],[data-bk-edit-cancel],[data-bk-save],[data-bk-run],[data-bk-del],[data-bk-now],[data-bk-browse]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };

  if (d.grDiscard !== undefined) {
    GR.edit = null;
    paintSettings();
    return;
  }
  if (d.grSave !== undefined) {
    GR.saving = true;
    paintSettings();
    try {
      await grSave();
      toast(__("Guardrails saved"));
    } catch (e) {
      toast(__("Could not save guardrails"), String(e), "error");
    }
    GR.saving = false;
    paintSettings();
    return;
  }
  if (d.grPruneNow !== undefined) {
    GR.pruning = true;
    paintSettings();
    try {
      await grSave();
      const res = await api().RunAutoPruneNow(false);
      await grLoad();
      toast(res.triggered ? __("Auto-prune complete") : __("Auto-prune check"), res.detail);
      if (typeof dkLoadDf === "function") dkLoadDf(true);
    } catch (e) {
      toast(__("Auto-prune failed"), String(e), "error");
    }
    GR.pruning = false;
    paintSettings();
    return;
  }
  if (d.grTestWh !== undefined) {
    GR.testing = true;
    paintSettings();
    try {
      await api().TestCrashWebhook((GR.edit || GR.cfg).crashAlert);
      toast(__("Webhook delivered"), __("Test crash payload accepted"));
    } catch (e) {
      toast(__("Webhook test failed"), String(e), "error");
    }
    GR.testing = false;
    paintSettings();
    return;
  }

  if (d.bkOpen !== undefined) return openBackupModal("");
  if (d.bkClose !== undefined) { BK.open = false; BK.editing = null; return paintBackupModal(); }
  if (d.bkNew !== undefined) { BK.editing = newBackupJob(""); BK.error = ""; return paintBackupModal(); }
  if (d.bkBrowse !== undefined && BK.editing) {
    readBackupForm();
    try {
      const dir = await api().ChooseFolder("Select backup folder");
      if (dir) {
        BK.editing.destination.localDir = dir;
        paintBackupModal();
      }
    } catch (e) { /* cancelled */ }
    return;
  }
  if (d.bkEditCancel !== undefined) { BK.editing = null; BK.error = ""; return paintBackupModal(); }
  if (d.bkEdit) {
    const job = BK.jobs.find((x) => x.id === d.bkEdit);
    if (job) { BK.editing = JSON.parse(JSON.stringify(job)); BK.error = ""; paintBackupModal(); }
    return;
  }
  if (d.bkSave !== undefined) {
    const job = readBackupForm();
    if (document.getElementById("bk-time") && !bkValidTime(job.scheduleTime)) {
      BK.error = __("Enter a valid time of day (HH:MM, 00:00 to 23:59).");
      paintBackupModal();
      const t = document.getElementById("bk-time");
      if (t) t.focus();
      return;
    }
    BK.saving = true;
    BK.error = "";
    paintBackupModal();
    try {
      await api().SaveBackupJob(job);
      BK.jobs = (await api().BackupJobs()) || [];
      BK.editing = null;
      toast(__("Backup schedule saved"), job.name);
    } catch (e) {
      BK.error = String(e);
    }
    BK.saving = false;
    paintBackupModal();
    return;
  }
  if (d.bkRun) {
    const job = BK.jobs.find((x) => x.id === d.bkRun);
    BK.running[d.bkRun] = { started: Date.now(), scheduled: false, volume: "", index: 0, total: job ? (job.volumes || []).length : 0 };
    paintBackupModal();
    bkStartTicker();
    try {
      const arts = await api().RunBackupJobNow(d.bkRun);
      BK.jobs = (await api().BackupJobs()) || [];
      const local = (arts || []).find((a) => a.location && !a.location.startsWith("s3://"));
      toastWithFolder(__("Backup finished"), `${__("{0} volume(s) archived", (arts || []).length)}`, local ? local.location : "");
    } catch (e) {
      BK.jobs = (await api().BackupJobs()) || [];
      toast(__("Backup failed"), String(e), "error");
    }
    delete BK.running[d.bkRun];
    paintBackupModal();
    return;
  }
  if (d.bkDel) {
    if (!(await askConfirm(__("Delete backup schedule?"), `${__("Remove \"{0}\"? Existing backup files are kept.", d.name)}`))) return;
    try {
      await api().DeleteBackupJob(d.bkDel);
      BK.jobs = (await api().BackupJobs()) || [];
      toast(__("Backup schedule deleted"), d.name);
    } catch (e) {
      toast(__("Could not delete"), String(e), "error");
    }
    paintBackupModal();
    return;
  }
  if (d.bkNow) {
    const users = bkRunningUsers(d.bkNow);
    if (users.length) { BK.live = { volume: d.bkNow, users }; return paintBackupLive(); }
    return backupVolumeNow(d.bkNow, false);
  }
});

// The "back up now" dialog of a volume running containers use: stop them for the copy, or copy it live.
function paintBackupLive() {
  let el = $("#bk-live");
  if (!BK.live) { if (el) el.remove(); return; }
  if (!el) {
    el = document.createElement("div");
    el.id = "bk-live";
    el.className = "modal-back";
    document.body.appendChild(el);
  }
  const { volume, users } = BK.live;
  el.innerHTML = `<div class="modal rs-modal">
    <h2>${__("Back up {0}", esc(volume))}</h2>
    <div class="note warn" style="line-height:1.5"><b>${users.length === 1 ? __("⚠ A running container uses this volume:") : __("⚠ {0} running containers use this volume:", users.length)}</b>
      ${users.map((c) => `<b>${esc(c.service || c.name)}</b>`).join(", ")}.<br>${BK_LIVE_HELP}</div>
    <p class="dim small">${users.length === 1 ? __("Stopping it for the copy gives a consistent backup; it is started again right after, even if the copy fails.") : __("Stopping them for the copy gives a consistent backup; they are started again right after, even if the copy fails.")}</p>
    <div class="row" style="gap:8px;margin-top:14px"><button class="btn" data-bk-live="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <button class="btn" data-bk-live="live" title="${esc(BK_LIVE_HELP)}">${__("Back up live")}</button>
      <button class="btn primary" data-bk-live="stop">${__("Stop, back up, start again")}</button></div>
  </div>`;
}

document.addEventListener("click", (ev) => {
  if (ev.target.id === "bk-live") { BK.live = null; return paintBackupLive(); }
  const el = ev.target.closest("[data-bk-live]");
  if (!el || !BK.live) return;
  const { volume } = BK.live;
  const choice = el.dataset.bkLive;
  BK.live = null;
  paintBackupLive();
  if (choice !== "cancel") backupVolumeNow(volume, choice === "stop");
});

async function backupVolumeNow(volume, stop) {
  toast(__("Backing up {0}…", volume), stop ? __("Stopping its containers for the copy") : __("Writing tar.gz archive"));
  try {
    const art = await api().BackupVolumeNow(volume, "", stop);
    if (art && art.location) {
      toastWithFolder(__("Volume backed up"), `${art.location} (${bytes(art.size)})${stop ? __(" · containers started again") : ""}`, art.location);
    }
  } catch (e) {
    toast(__("Volume backup failed"), String(e), "error");
  }
}

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && BK.live) {
    BK.live = null;
    paintBackupLive();
    return;
  }
  if (ev.key === "Escape" && BK.open) {
    BK.open = false;
    BK.editing = null;
    paintBackupModal();
  }
});
