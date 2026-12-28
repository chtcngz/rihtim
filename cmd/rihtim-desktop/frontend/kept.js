// kept.js: what the tabs of a service showed when it was left. Coming back, they show it at once and
// read it again behind it, instead of an empty screen that says it is loading.
"use strict";

const KEPT = { env: new Map(), files: new Map(), yaml: new Map(), switch: new Map(), logs: new Map() };
const KEPT_MOST = 30;        // services kept of each kind
const KEPT_LOG_LINES = 400;  // of a service's log: more than a screen

function keptPut(kind, name, value) {
  const m = KEPT[kind];
  m.delete(name);
  m.set(name, value);
  if (m.size > KEPT_MOST) m.delete(m.keys().next().value);
}

function keptTake(kind, name) {
  const v = KEPT[kind].get(name);
  KEPT[kind].delete(name);
  return v;
}

// Another workspace, or a changed configuration (logs: false): nothing of it holds any more.
function keptDrop(logs = true) {
  for (const [kind, m] of Object.entries(KEPT)) if (logs || kind !== "logs") m.clear();
}

// The service is left. What was typed and not saved is not kept: it was given up (canLeave).
function keptLeave() {
  const e = state.env, f = state.files, y = state.yaml;
  if (e.service && !Object.keys(e.edits || {}).length) keptPut("env", e.service, e);
  if (f.service && f.data && f.content != null && !f.saving && !fileDirty()) keptPut("files", f.service, Object.assign(f, { msg: "" }));
  if (y.service && y.data && !y.saving && !anyYamlDirty()) keptPut("yaml", y.service, Object.assign(y, { msg: "" }));
  if (SW.service && SW.data && !SW.saving && !SW.stale && !swDirty()) keptPut("switch", SW.service, { data: SW.data, file: SW.file });
}

const keptSame = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const keptShown = (name, tab) => state.view === "service" && state.selected === name && state.tab === tab;

// Each reads again what was shown from before, and paints it only when it is another one and nothing
// was typed meanwhile. A failure leaves it to the next visit: what shows was right a moment ago.
async function keptEnvAgain(name) {
  const e = state.env, epoch = workspaceEpoch;
  let now;
  try { now = await Promise.all([api().DockerEnv(name), api().HostEnv(name)]); } catch { return; }
  if (state.env !== e || epoch !== workspaceEpoch || Object.keys(e.edits).length) return;
  const [docker, host] = [now[0] || [], now[1]];
  if (keptSame([e.docker, e.host], [docker, host])) return;
  state.env = { service: name, docker, edits: {}, host };
  if (keptShown(name, "env")) renderTab();
}

async function keptFilesAgain(name) {
  const f = state.files;
  let data;
  try { data = await api().ServiceFiles(name); } catch { return; }
  if (state.files !== f || !f.data || keptSame(f.data, data)) return;
  f.data = data;
  f.small = allFiles(data).length <= 60;
  if (!keptShown(name, "files")) return;
  // The open file is gone: the tab picks another one.
  if (!fileDirty() && f.path && !allFiles(data).some((x) => x.path === f.path)) { f.data = null; return renderTab(); }
  paintTree();
}

async function keptYamlAgain(name) {
  const y = state.yaml, fresh = { service: name, view: y.view };
  try { await loadYaml(fresh); } catch { return; }
  if (state.yaml !== y || y.saving || anyYamlDirty()) return;
  if (!keptSame(y.data, fresh.data)) {
    Object.assign(y, { data: fresh.data, drafts: fresh.drafts, view: y.view in fresh.drafts || y.view === "resolved" ? y.view : fresh.view });
    if (keptShown(name, "yaml")) paintYaml();
  }
  yamlResolve(y);
}

async function keptSwitchAgain(name) {
  const d = SW.data, epoch = workspaceEpoch;
  let now;
  try { now = await api().LocalRun(name); } catch { return; }
  if (epoch !== workspaceEpoch || SW.service !== name || SW.data !== d || SW.saving || swDirty() || keptSame(d, now)) return;
  Object.assign(SW, { data: now, draft: swFromData(now) });
  if (keptShown(name, "switch")) paintSwitch();
}

// The configuration, shown as it was read last.
async function keptConfigAgain() {
  const c = state.config, epoch = workspaceEpoch;
  let now;
  try { now = await api().ReadConfig(); } catch { now = null; }
  if (state.config !== c || epoch !== workspaceEpoch || anyConfigDirty()) return;
  if (now && keptSame(c.read, now)) return;
  state.config = null; // read, or its error told, by the screen itself
  if (state.view === "config") render();
}

// --- the log

// The log's last lines, before another service's (or the same one's anew) takes its place.
function keptLogLeave(l) {
  if (!l.of || l.away || l.search || l.stale || l.older === "cleared" || l.paused || !(l.lines.length || l.loaded)) return;
  keptPut("logs", l.of, l.lines.slice(-KEPT_LOG_LINES));
}

// The first lines of the new read are here (or it ended): the ones from before go.
function keptLogOver(l) {
  if (!l.stale) return false;
  Object.assign(l, { stale: false, lines: [], view: [], next: {}, cx: null });
  return true;
}
