// Settings: the app's own settings, a tab each. Keymap: every shortcut by category, as in IntelliJ's
// Settings › Keymap: a key is changed by pressing it (recorded from the keyboard, Shift twice for
// "Shift Shift"), a key another action has is shown before it is kept, and each action (or all of
// them) goes back to its default. The keys and their matching are keymap.js's.
"use strict";

const PF = {
  tab: "general", // general | appearance | keymap | ai
  q: "",          // the search in the actions' names
  byKey: "",      // the key the list is filtered by ("Find by shortcut")
  folded: new Set(),
  rec: null,      // the open key dialog: { id, index (-1: a new key), key, waiting }
  finding: false, // recording the key to filter by
};

const PF_TABS = [["general", __("General")], ["appearance", __("Appearance")], ["keymap", __("Keymap")], ["ai", __("AI")]];

function renderPrefs(main) {
  main.innerHTML = `<div class="head"><div class="title-row"><h1>${__("App Settings")}</h1><span class="full-name">${__("Desktop preferences, appearance and keyboard shortcuts kept on this computer")}</span></div></div>
    <div class="tabs">${PF_TABS.map(([k, l]) => `<button class="tab ${PF.tab === k ? "active" : ""}" data-pf-tab="${k}">${l}</button>`).join("")}</div>
    <div class="body" id="pf-body"></div>`;
  paintPrefs();
  if (PF.tab === "general" && !state.home && typeof loadHome === "function") {
    loadHome().then(() => { if (state.view === "settings" && PF.tab === "general") paintPrefs(); });
  }
  if (PF.tab === "general" && typeof htLoadShells === "function") {
    htLoadShells();
  }
  if (PF.tab === "ai") asOpen();
}

function paintPrefs() {
  const body = document.getElementById("pf-body");
  if (!body || state.view !== "settings") return;
  const focus = document.activeElement && document.activeElement.id === "pf-q";
  const sc = body.querySelector(".scroll"), top = sc ? sc.scrollTop : 0;
  body.innerHTML = PF.tab === "general" ? pfGeneral() : PF.tab === "appearance" ? pfAppearance() : PF.tab === "ai" ? pfAI() : pfKeymap();
  const s = body.querySelector(".scroll");
  if (s) s.scrollTop = top;
  if (focus) { const q = document.getElementById("pf-q"); if (q) { q.focus(); q.setSelectionRange(q.value.length, q.value.length); } }
}

function pfGeneral() {
  const ws = state.workspace || {};
  const home = state.home;
  const th = typeof hlThresholds === "function" ? hlThresholds() : null;
  const htShell = typeof htPrefs === "object" ? htPrefs.shell : "auto";
  const htStyle = typeof htPrefs === "object" ? htPrefs.style : "warp";
  const htThemes = typeof HT_THEMES !== "undefined" ? HT_THEMES : [];
  const shells = typeof htShells === "function" ? htShells() : [];
  const termKey = typeof kmShort === "function" ? kmShort("view.terminal") : i18nKeys("Ctrl+T");
  return `<div class="scroll"><div class="pf-cards">
    <div class="pf-card">
      <h2>${__("Language")}</h2>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Interface language")}</b><span>${__("The language of menus, messages and the tray. Names (Docker, Kafka, WSL…) stay as they are. Rıhtım reloads in the new language.")}</span></div>
        <select id="pf-lang" style="min-width:190px">
          ${I18N_LANGS.map(([v, name]) => `<option value="${v}" ${LANG === v ? "selected" : ""}>${name}</option>`).join("")}
        </select>
      </div>
    </div>
    <div class="pf-card">
      <h2>${__("Desktop &amp; Tray")}</h2>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Desktop notifications")}</b><span>${__("Notify when a container crashes unexpectedly or a background task finishes")}</span></div>
        <label class="check"><input type="checkbox" id="notif" ${ws.notifications ? "checked" : ""}> ${__("Enabled")}</label>
      </div>
      ${ws.tray || state.trayReady ? `<div class="pf-row">
        <div class="pf-row-info"><b>${__("Keep running in system tray")}</b><span>${__("Closing the window hides Rıhtım in the tray so crash watchers, auto-prune and backups keep running. Quit Rıhtım is in the tray menu.")}</span></div>
        <label class="check"><input type="checkbox" id="keep-tray" ${ws.keepInTray ? "checked" : ""}> ${__("Keep in tray")}</label>
      </div>` : ""}
    </div>
    <div class="pf-card">
      <h2>${__("Workspace Terminal")} ${termKey ? `<span class="dim small mono" style="font-weight:400;margin-left:6px">${esc(termKey)}</span>` : ""}</h2>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Default shell")}</b><span>${__("Shell started when you open a workspace terminal. You can pick any installed shell anytime from the terminal's + ▾ menu.")}</span></div>
        <select id="ht-pref-shell" style="min-width:190px">
          <option value="auto" ${htShell === "auto" ? "selected" : ""}>${__("Auto")}${shells.length ? ` (${esc(shells[0].name)})` : ""}</option>
          ${shells.map((sh) => `<option value="${esc(sh.id)}" ${htShell === sh.id ? "selected" : ""}>${esc(sh.name)}</option>`).join("")}
        </select>
      </div>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Terminal theme")}</b><span>${__("Color palette, cursor style and line spacing for both workspace and container terminals. Adapts automatically to Dark and Light mode.")}</span></div>
        <div class="pf-theme-pick">
          ${typeof htThemeSwatchHTML === "function" ? htThemeSwatchHTML(htStyle) : ""}
          <select id="ht-pref-style" style="min-width:190px">
            ${htThemes.map((t) => `<option value="${esc(t.id)}" ${htStyle === t.id ? "selected" : ""}>${esc(t.name)}${t.cursorStyle === "block" ? __(" (block cursor)") : ""}</option>`).join("")}
          </select>
        </div>
      </div>
    </div>
    <div class="pf-card">
      <h2>${__("Workspaces Folder")}</h2>
      <div class="pf-row">
        <div class="pf-row-info">
          <b>${__("Default location for imported projects and unpacked bundles")}</b>
          <span class="mono selectable">${home ? esc(home.dir) : __("Loading…")} ${home && home.isDefault ? `<span class="tag">${__("default")}</span>` : ""}</span>
        </div>
        <div class="row">
          ${home ? `<button class="btn" data-reveal="${esc(home.dir)}">${IC.folder}${__("Folder")}</button>` : ""}
          <button class="btn" data-home="choose">${__("Change…")}</button>
          ${home && !home.isDefault ? `<button class="btn" data-home="reset" title="${esc(home.default)}">${__("Default")}</button>` : ""}
        </div>
      </div>
      ${home && home.synced ? `<div class="note warn small" style="margin:0">${__("This folder is cloud-synced (OneDrive/Dropbox). Keep mounted files <i>Always keep on this device</i> or choose a local folder outside sync.")}</div>` : ""}
    </div>
    ${typeof diagCardHTML === "function" ? diagCardHTML() : ""}
    <div class="pf-card">
      <h2>${__("Disk &amp; Cleanup Warnings")}</h2>
      <div class="pf-row">
        <div class="pf-row-info">
          <b>${__("Sidebar health notices")}</b>
          <span>${th ? `${__("Warn when a drive has under {0}% / {1} GB free, or Docker can reclaim over {2} GB.", th.driveWarnPct, th.driveWarnGB, th.dockerWarnGB)}` : __("Configure when low disk space and reclaimable Docker storage show alerts.")}</span>
        </div>
        <button class="btn" data-health-settings>${__("Configure thresholds…")}</button>
      </div>
    </div>
  </div></div>`;
}

function pfAppearance() {
  const curTheme = typeof look === "object" ? look.theme : "dark";
  const curSize = typeof look === "object" ? look.size : 13;
  const defSize = typeof LOOK_DEFAULT === "number" ? LOOK_DEFAULT : 13;
  const step = (attr, px, min, max, isDefault) => `<div class="seg">
          <button ${attr}="-1" ${px <= min ? "disabled" : ""} title="${__("Smaller")}">A−</button>
          <button ${attr}="0" class="${isDefault ? "on" : ""}" title="${__("Reset to default")}">${px}px</button>
          <button ${attr}="1" ${px >= max ? "disabled" : ""} title="${__("Larger")}">A+</button>
        </div>`;
  return `<div class="scroll"><div class="pf-cards">
    <div class="pf-card">
      <h2>${__("Theme")}</h2>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Color mode")}</b><span>${__("Updates syntax highlighting, logs, container terminals and the window title bar together. You can also toggle quickly from ◐ at the bottom of the sidebar.")}</span></div>
        <div class="seg">
          <button class="${curTheme === "dark" ? "on" : ""}" data-look-theme="dark">${__("Dark")}</button>
          <button class="${curTheme === "light" ? "on" : ""}" data-look-theme="light">${__("Light")}</button>
          <button class="${curTheme === "system" ? "on" : ""}" data-look-theme="system">${__("System")}</button>
        </div>
      </div>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Dark theme colors")}</b><span>${__("datacc takes them too. The light theme has colors of its own.")}</span></div>
        ${typeof lookPalettesHTML === "function" ? lookPalettesHTML() : ""}
      </div>
    </div>
    <div class="pf-card">
      <h2>${__("Typography &amp; Scale")}</h2>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Interface text size")}</b><span>${__("The whole window, datacc's screens too (12–16 px). The code editors and logs follow it. Shortcuts: Ctrl + / − / 0.")}</span></div>
        ${step("data-look-size", curSize, 12, 16, curSize === defSize)}
      </div>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Code editor text size")}</b><span>${__("Rıhtım's editors and datacc's SQL console. Ctrl + mouse wheel in an editor changes it too.")}</span></div>
        ${step("data-look-code", lookEdMetrics()[0], ED_ZOOM_MIN, ED_ZOOM_MAX, !look.edZoom)}
      </div>
      <div class="pf-row">
        <div class="pf-row-info"><b>${__("Log text size")}</b><span>${__("The logs of services, containers and tasks.")}</span></div>
        ${step("data-look-log", lookLogSize(), LOG_MIN, LOG_MAX, !look.logZoom)}
      </div>
    </div>
    ${typeof petCardHTML === "function" ? petCardHTML() : ""}
  </div></div>`;
}

// pfMatches: whether an action is shown, for the search and the key filtered by.
function pfMatches(a) {
  const q = PF.q.trim().toLowerCase();
  if (q && !a.name.toLowerCase().includes(q) && !kmKeys(a.id).some((k) => kmLabel(k).toLowerCase().includes(q))) return false;
  return !PF.byKey || kmKeys(a.id).includes(PF.byKey);
}

function pfKeymap() {
  const changed = KM.actions.filter((a) => kmChanged(a.id)).length;
  const filtering = !!(PF.q.trim() || PF.byKey);
  const cats = KM_CATS.map(([cat, name, where]) => {
    const acts = KM.actions.filter((a) => a.cat === cat && pfMatches(a));
    const fixed = filtering ? [] : KM_FIXED.filter((f) => f[0] === cat);
    if (!acts.length && !fixed.length) return "";
    const open = filtering || !PF.folded.has(cat);
    const mod = acts.filter((a) => kmChanged(a.id)).length;
    return `<div class="km-cat">
      <button class="km-cat-head" data-pf-fold="${cat}" aria-expanded="${open}"><span class="km-arrow">${open ? "▾" : "▸"}</span>${esc(name)}
        <span class="km-where">${esc(where)} · ${acts.length}${mod ? ` · <span class="km-mod">${__("{0} changed", mod)}</span>` : ""}</span></button>
      ${open ? `<div class="km-rows">${acts.map(pfRow).join("")}${fixed.map(pfFixedRow).join("")}</div>` : ""}
    </div>`;
  }).join("");
  return `<div class="toolbar km-bar">
      <input type="search" id="pf-q" placeholder="${__("Search actions or keys")}" value="${esc(PF.q)}" autocomplete="off" spellcheck="false">
      ${PF.finding ? `<span class="km-finding">${__("Press the shortcut…")} <button class="btn small-btn" data-pf-find="cancel">${__("Cancel")}</button></span>`
        : PF.byKey ? `<span class="km-filter">${__("Shortcut:")} <kbd class="km-key">${esc(kmLabel(PF.byKey))}</kbd><button class="link" data-pf-find="clear" title="${__("Show every action")}">✕</button></span>`
        : `<button class="btn small-btn" data-pf-find="start" title="${__("Press a shortcut to see the actions it runs")}">${__("⌨ Find by shortcut")}</button>`}
      <span class="spacer"></span>
      <span class="km-count">${changed ? `${__("{0} changed", changed)}` : __("The defaults (IntelliJ IDEA's)")}</span>
      <button class="btn small-btn" data-pf-reset-all ${changed ? "" : "disabled"} title="${__("Every action's keys back to the default")}">${__("Reset all")}</button>
    </div>
    <div class="scroll km-list">${cats || `<div class="note">${__("No action matches{0}.", PF.byKey ? ` ${esc(kmLabel(PF.byKey))}` : "")}</div>`}
      <p class="km-help">${__("Click a key to change it, + to add one more; the key is recorded as you press it. An action keeps several keys; ✕ removes one, ↺ takes the action back to its default.")}</p>
    </div>`;
}

function pfRow(a) {
  const keys = kmKeys(a.id);
  const chips = keys.map((k, i) => {
    const clash = kmConflicts(k, a.id).filter((c) => c.same);
    const title = clash.length ? `${__("Also {0}: one of them runs", clash.map((c) => c.name).join(", "))}` : __("Change the key");
    return `<span class="km-key ${clash.length ? "clash" : ""}"><button class="km-key-b" data-pf-edit="${a.id}" data-pf-i="${i}" title="${esc(title)}">${clash.length ? "⚠ " : ""}${esc(kmLabel(k))}</button><button class="km-x" data-pf-del="${a.id}" data-pf-i="${i}" title="${__("Remove this key")}">✕</button></span>`;
  }).join("");
  return `<div class="km-row ${kmChanged(a.id) ? "changed" : ""}">
    <span class="km-name" title="${kmChanged(a.id) ? __("Changed from the default: {0}", esc(a.defaults.map(kmLabel).join(", ") || __("none"))) : ""}">${esc(a.name)}</span>
    <span class="km-keys">${chips || `<span class="km-none">${__("None")}</span>`}<button class="km-add" data-pf-edit="${a.id}" data-pf-i="-1" title="${__("Add a key")}">+</button></span>
    <span class="km-acts">${kmChanged(a.id) ? `<button class="link" data-pf-reset="${a.id}" title="${__("Back to {0}", esc(a.defaults.map(kmLabel).join(", ") || "none"))}">${__("↺ Reset")}</button>` : ""}</span>
  </div>`;
}

function pfFixedRow([, name, key]) {
  return `<div class="km-row fixed"><span class="km-name">${esc(name)}</span>
    <span class="km-keys"><span class="km-key"><span class="km-key-b">${esc(key === "Ctrl+Wheel" && KM_MAC ? "⌘ Wheel" : kmLabel(key) || key)}</span></span></span>
    <span class="km-acts"><span class="km-fixed" title="${__("Not a key of the keymap")}">${__("fixed")}</span></span></div>`;
}

// --- the key dialog -----------------------------------------------------------------------------------

function pfEdit(id, index) {
  const a = kmById.get(id);
  if (!a) return;
  PF.rec = { id, index, key: "", waiting: "" };
  const back = document.createElement("div");
  back.className = "modal-back km-back";
  back.innerHTML = `<div class="modal km-modal" role="dialog" aria-modal="true" aria-labelledby="km-title">
    <h2 id="km-title">${__("Keyboard Shortcut")}</h2>
    <div class="km-for">${esc(a.name)} <span class="km-where">${esc((KM_CATS.find((c) => c[0] === a.cat) || [])[1] || "")}</span></div>
    <div class="km-rec" tabindex="-1"></div>
    <div class="km-msg"></div>
    <div class="row cf-actions"><button class="btn" data-km-dlg="cancel">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <span class="km-ok"></span></div>
  </div>`;
  document.body.appendChild(back);
  PF.rec.back = back;
  KM.recorder = pfRecord;
  pfPaintRec();
  back.querySelector(".km-rec").focus();
}

// pfRecord: a key pressed while the dialog is open. Escape cancels; every other key is the shortcut.
function pfRecord(ev) {
  const r = PF.rec;
  if (!r) return;
  if (ev.key === "Escape" && !ev.ctrlKey && !ev.altKey && !ev.shiftKey && !ev.metaKey) return pfClose();
  if (KM.tap.double && KM_TAPNAME[ev.key]) { r.key = KM.tap.double; r.waiting = ""; return pfPaintRec(); }
  const n = kmNames(ev);
  if (!n.length) { r.waiting = kmPrefix(ev); return pfPaintRec(); } // a modifier: the rest is coming
  r.key = n[0];
  r.waiting = "";
  pfPaintRec();
}

// pfBad: why a key cannot be a shortcut ("" : it can): one that types, without Ctrl, Alt or ⌘.
function pfBad(key) {
  if (!key || / /.test(key) && !key.startsWith("Num ")) return "";
  const [mods, k] = kmSplit(key);
  const typing = k.length === 1 || k.startsWith("Num ") || k === "Space";
  if (typing && !mods.some((m) => m !== "Shift")) return `${__("A key that types needs Ctrl, Alt{0} with it: alone it would no longer type.", KM_MAC ? __(" or ⌘") : "")}`;
  return "";
}

function pfPaintRec() {
  const r = PF.rec;
  if (!r) return;
  const b = r.back, a = kmById.get(r.id);
  const shown = r.key ? kmLabel(r.key) : r.waiting ? kmLabel(r.waiting + "…") : "";
  b.querySelector(".km-rec").innerHTML = shown ? `<kbd class="km-key big">${esc(shown)}</kbd>` : `<span class="km-ph">${__("Press the keys…")}</span>`;
  const bad = pfBad(r.key);
  const clash = r.key && !bad ? kmConflicts(r.key, r.id) : [];
  const same = clash.filter((c) => c.same), other = clash.filter((c) => !c.same);
  const cat = (c) => (KM_CATS.find((x) => x[0] === c.cat) || [])[1] || "";
  const was = r.index >= 0 ? kmKeys(r.id)[r.index] : "";
  let msg = "";
  if (bad) msg = `<div class="km-warn">${esc(bad)}</div>`;
  else if (r.key && kmKeys(r.id).includes(r.key) && r.key !== was) msg = `<div class="km-info">${__("{0} has this key already.", esc(a.name))}</div>`;
  else if (same.length) msg = `<div class="km-warn">${__("⚠ Already assigned to {0}. One key runs one of them.", same.map((c) => `<b>${esc(c.name)}</b> <span class="km-where">${esc(cat(c))}</span>`).join(", "))}</div>`;
  if (!bad && other.length) msg += `<div class="km-info">${other.map((c) => `<b>${esc(c.name)}</b>`).join(", ")} ${__("{0} it too, {1}.", other.length > 1 ? __("have") : __("has"), a.scope === "editor" ? __("outside a code editor: in one this action runs") : __("in a code editor: there that runs"))}</div>`;
  if (!r.key) msg = `<div class="km-hint">${__("Press the shortcut, with its modifiers: Ctrl+Shift+F, Alt+Enter, F3… Shift twice is Shift Shift. Esc cancels.")}</div>`;
  b.querySelector(".km-msg").innerHTML = msg;
  const ok = !r.key || bad ? `<button class="btn primary" disabled>${__("OK")}</button>`
    : same.length ? `<button class="btn" data-km-dlg="leave" title="${__("Both keep the key")}">${__("Leave")}</button><button class="btn primary" data-km-dlg="remove" title="${__("Take the key from {0}", esc(same.map((c) => c.name).join(", ")))}">${__("Remove from the others")}</button>`
    : `<button class="btn primary" data-km-dlg="ok">${__("OK")}</button>`;
  b.querySelector(".km-ok").innerHTML = ok;
}

function pfClose() {
  if (PF.rec && PF.rec.back) PF.rec.back.remove();
  PF.rec = null;
  KM.recorder = null;
}

function pfApply(removeOthers) {
  const r = PF.rec;
  if (!r || !r.key) return;
  if (removeOthers) for (const c of kmConflicts(r.key, r.id).filter((x) => x.same)) kmSet(c.id, kmKeys(c.id).filter((k) => k !== r.key));
  const keys = [...kmKeys(r.id)];
  if (r.index >= 0) keys[r.index] = r.key; else keys.push(r.key);
  kmSet(r.id, keys);
  const a = kmById.get(r.id);
  pfClose();
  paintPrefs();
  toast(__("Shortcut changed"), `${a.name}: ${kmKeys(r.id).map(kmLabel).join(", ") || __("no key")}`);
}

// --- Find by shortcut -------------------------------------------------------------------------------------

function pfFindKey(ev) {
  if (ev.key === "Escape" && !ev.ctrlKey && !ev.altKey && !ev.shiftKey && !ev.metaKey) { PF.finding = false; KM.recorder = null; return paintPrefs(); }
  const key = KM.tap.double && KM_TAPNAME[ev.key] ? KM.tap.double : kmNames(ev)[0];
  if (!key) return;
  PF.finding = false;
  KM.recorder = null;
  // the key as an action has it: by the layout's name, else by its place
  const n = KM.tap.double && KM_TAPNAME[ev.key] ? [key] : kmNames(ev);
  PF.byKey = n.find((k) => KM.actions.some((a) => kmKeys(a.id).includes(k))) || key;
  paintPrefs();
}

// --- the events -------------------------------------------------------------------------------------------

document.addEventListener("click", (ev) => {
  const t = ev.target.closest && ev.target.closest("button");
  if (!t) return;
  const d = { ...t.dataset };
  if (d.kmDlg) {
    ev.stopPropagation();
    if (d.kmDlg === "cancel") return pfClose();
    return pfApply(d.kmDlg === "remove");
  }
  if (state.view !== "settings") return;
  if (d.pfTab) { PF.tab = d.pfTab; return renderPrefs(document.getElementById("main")); }
  if (d.pfFold) {
    if (PF.folded.has(d.pfFold)) PF.folded.delete(d.pfFold); else PF.folded.add(d.pfFold);
    return paintPrefs();
  }
  if (d.pfEdit) return pfEdit(d.pfEdit, Number(d.pfI));
  if (d.pfDel) {
    kmSet(d.pfDel, kmKeys(d.pfDel).filter((_, i) => i !== Number(d.pfI)));
    return paintPrefs();
  }
  if (d.pfReset) { kmReset(d.pfReset); return paintPrefs(); }
  if (d.pfResetAll !== undefined) {
    return askConfirm(__("Reset every shortcut?"), __("Every action gets its default keys (IntelliJ IDEA's) again.")).then((yes) => {
      if (yes) { kmResetAll(); paintPrefs(); }
    });
  }
  if (d.pfFind === "start") { PF.finding = true; PF.byKey = ""; KM.recorder = pfFindKey; return paintPrefs(); }
  if (d.pfFind === "cancel") { PF.finding = false; KM.recorder = null; return paintPrefs(); }
  if (d.pfFind === "clear") { PF.byKey = ""; return paintPrefs(); }
});

// A click outside the key dialog closes it, as Cancel.
document.addEventListener("mousedown", (ev) => {
  if (PF.rec && ev.target === PF.rec.back) pfClose();
});

document.addEventListener("input", (ev) => {
  if (ev.target.id === "pf-q") { PF.q = ev.target.value; paintPrefs(); }
});

document.addEventListener("change", (ev) => {
  if (ev.target.id === "ht-pref-shell" && typeof htSetPref === "function") {
    htSetPref({ shell: ev.target.value });
  }
  if (ev.target.id === "ht-pref-style" && typeof htSetPref === "function") {
    htSetPref({ style: ev.target.value });
  }
});

// Leaving the page stops a "Find by shortcut" that waits for its key.
document.addEventListener("click", () => {
  if (PF.finding && state.view !== "settings") { PF.finding = false; KM.recorder = null; }
}, true);

// The Settings key (Ctrl+Alt+S, as in IntelliJ).
window.addEventListener("keydown", (ev) => {
  if (!kmIs(ev, "view.settings") || document.querySelector(".modal-back")) return;
  ev.preventDefault();
  ev.stopImmediatePropagation();
  state.view = "settings";
  render();
}, true);

// The keys a button's title names change with the keymap; appearance changes sync the Appearance tab.
document.addEventListener("keymap:change", () => { if (typeof renderSidebar === "function" && state.workspace !== undefined) renderSidebar(); });
document.addEventListener("look:change", () => { if (typeof state !== "undefined" && state.view === "settings" && (PF.tab === "appearance" || PF.tab === "general")) paintPrefs(); });
