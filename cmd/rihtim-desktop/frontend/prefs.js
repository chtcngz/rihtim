// Settings: the app's own settings, a tab each. Keymap: every shortcut by category, as in IntelliJ's
// Settings › Keymap: a key is changed by pressing it (recorded from the keyboard, Shift twice for
// "Shift Shift"), a key another action has is shown before it is kept, and each action (or all of
// them) goes back to its default. The keys and their matching are keymap.js's.
"use strict";

const PF = {
  tab: "keymap",
  q: "",          // the search in the actions' names
  byKey: "",      // the key the list is filtered by ("Find by shortcut")
  folded: new Set(),
  rec: null,      // the open key dialog: { id, index (-1: a new key), key, waiting }
  finding: false, // recording the key to filter by
};

function renderPrefs(main) {
  main.innerHTML = `<div class="head"><div class="title-row"><h1>Settings</h1><span class="full-name">The app's own settings, kept on this computer</span></div><div style="height:14px"></div></div>
    <div class="tabs"><button class="tab ${PF.tab === "keymap" ? "active" : ""}" data-pf-tab="keymap">Keymap</button></div>
    <div class="body" id="pf-body"></div>`;
  paintPrefs();
}

function paintPrefs() {
  const body = document.getElementById("pf-body");
  if (!body || state.view !== "settings") return;
  const focus = document.activeElement && document.activeElement.id === "pf-q";
  const sc = body.querySelector(".scroll"), top = sc ? sc.scrollTop : 0;
  body.innerHTML = pfKeymap();
  const s = body.querySelector(".scroll");
  if (s) s.scrollTop = top;
  if (focus) { const q = document.getElementById("pf-q"); q.focus(); q.setSelectionRange(q.value.length, q.value.length); }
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
        <span class="km-where">${esc(where)} · ${acts.length}${mod ? ` · <span class="km-mod">${mod} changed</span>` : ""}</span></button>
      ${open ? `<div class="km-rows">${acts.map(pfRow).join("")}${fixed.map(pfFixedRow).join("")}</div>` : ""}
    </div>`;
  }).join("");
  return `<div class="toolbar km-bar">
      <input type="search" id="pf-q" placeholder="Search actions or keys" value="${esc(PF.q)}" autocomplete="off" spellcheck="false">
      ${PF.finding ? `<span class="km-finding">Press the shortcut… <button class="btn small-btn" data-pf-find="cancel">Cancel</button></span>`
        : PF.byKey ? `<span class="km-filter">Shortcut: <kbd class="km-key">${esc(kmLabel(PF.byKey))}</kbd><button class="link" data-pf-find="clear" title="Show every action">✕</button></span>`
        : `<button class="btn small-btn" data-pf-find="start" title="Press a shortcut to see the actions it runs">⌨ Find by shortcut</button>`}
      <span class="spacer"></span>
      <span class="km-count">${changed ? `${changed} changed` : "The defaults (IntelliJ IDEA's)"}</span>
      <button class="btn small-btn" data-pf-reset-all ${changed ? "" : "disabled"} title="Every action's keys back to the default">Reset all</button>
    </div>
    <div class="scroll km-list">${cats || `<div class="note">No action matches${PF.byKey ? ` ${esc(kmLabel(PF.byKey))}` : ""}.</div>`}
      <p class="km-help">Click a key to change it, + to add one more; the key is recorded as you press it. An action keeps several keys; ✕ removes one, ↺ takes the action back to its default.</p>
    </div>`;
}

function pfRow(a) {
  const keys = kmKeys(a.id);
  const chips = keys.map((k, i) => {
    const clash = kmConflicts(k, a.id).filter((c) => c.same);
    const title = clash.length ? `Also ${clash.map((c) => c.name).join(", ")}: one of them runs` : "Change the key";
    return `<span class="km-key ${clash.length ? "clash" : ""}"><button class="km-key-b" data-pf-edit="${a.id}" data-pf-i="${i}" title="${esc(title)}">${clash.length ? "⚠ " : ""}${esc(kmLabel(k))}</button><button class="km-x" data-pf-del="${a.id}" data-pf-i="${i}" title="Remove this key">✕</button></span>`;
  }).join("");
  return `<div class="km-row ${kmChanged(a.id) ? "changed" : ""}">
    <span class="km-name" title="${kmChanged(a.id) ? "Changed from the default: " + esc(a.defaults.map(kmLabel).join(", ") || "none") : ""}">${esc(a.name)}</span>
    <span class="km-keys">${chips || `<span class="km-none">None</span>`}<button class="km-add" data-pf-edit="${a.id}" data-pf-i="-1" title="Add a key">+</button></span>
    <span class="km-acts">${kmChanged(a.id) ? `<button class="link" data-pf-reset="${a.id}" title="Back to ${esc(a.defaults.map(kmLabel).join(", ") || "none")}">↺ Reset</button>` : ""}</span>
  </div>`;
}

function pfFixedRow([, name, key]) {
  return `<div class="km-row fixed"><span class="km-name">${esc(name)}</span>
    <span class="km-keys"><span class="km-key"><span class="km-key-b">${esc(key === "Ctrl+Wheel" && KM_MAC ? "⌘ Wheel" : kmLabel(key) || key)}</span></span></span>
    <span class="km-acts"><span class="km-fixed" title="Not a key of the keymap">fixed</span></span></div>`;
}

// --- the key dialog -----------------------------------------------------------------------------------

function pfEdit(id, index) {
  const a = kmById.get(id);
  if (!a) return;
  PF.rec = { id, index, key: "", waiting: "" };
  const back = document.createElement("div");
  back.className = "modal-back km-back";
  back.innerHTML = `<div class="modal km-modal" role="dialog" aria-modal="true" aria-labelledby="km-title">
    <h2 id="km-title">Keyboard Shortcut</h2>
    <div class="km-for">${esc(a.name)} <span class="km-where">${esc((KM_CATS.find((c) => c[0] === a.cat) || [])[1] || "")}</span></div>
    <div class="km-rec" tabindex="-1"></div>
    <div class="km-msg"></div>
    <div class="row cf-actions"><button class="btn" data-km-dlg="cancel">Cancel</button><span class="spacer" style="flex:1"></span>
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
  if (typing && !mods.some((m) => m !== "Shift")) return `A key that types needs Ctrl, Alt${KM_MAC ? " or ⌘" : ""} with it: alone it would no longer type.`;
  return "";
}

function pfPaintRec() {
  const r = PF.rec;
  if (!r) return;
  const b = r.back, a = kmById.get(r.id);
  const shown = r.key ? kmLabel(r.key) : r.waiting ? kmLabel(r.waiting + "…") : "";
  b.querySelector(".km-rec").innerHTML = shown ? `<kbd class="km-key big">${esc(shown)}</kbd>` : `<span class="km-ph">Press the keys…</span>`;
  const bad = pfBad(r.key);
  const clash = r.key && !bad ? kmConflicts(r.key, r.id) : [];
  const same = clash.filter((c) => c.same), other = clash.filter((c) => !c.same);
  const cat = (c) => (KM_CATS.find((x) => x[0] === c.cat) || [])[1] || "";
  const was = r.index >= 0 ? kmKeys(r.id)[r.index] : "";
  let msg = "";
  if (bad) msg = `<div class="km-warn">${esc(bad)}</div>`;
  else if (r.key && kmKeys(r.id).includes(r.key) && r.key !== was) msg = `<div class="km-info">${esc(a.name)} has this key already.</div>`;
  else if (same.length) msg = `<div class="km-warn">⚠ Already assigned to ${same.map((c) => `<b>${esc(c.name)}</b> <span class="km-where">${esc(cat(c))}</span>`).join(", ")}. One key runs one of them.</div>`;
  if (!bad && other.length) msg += `<div class="km-info">${other.map((c) => `<b>${esc(c.name)}</b>`).join(", ")} ${other.length > 1 ? "have" : "has"} it too, ${a.scope === "editor" ? "outside a code editor: in one this action runs" : "in a code editor: there that runs"}.</div>`;
  if (!r.key) msg = `<div class="km-hint">Press the shortcut, with its modifiers: Ctrl+Shift+F, Alt+Enter, F3… Shift twice is Shift Shift. Esc cancels.</div>`;
  b.querySelector(".km-msg").innerHTML = msg;
  const ok = !r.key || bad ? `<button class="btn primary" disabled>OK</button>`
    : same.length ? `<button class="btn" data-km-dlg="leave" title="Both keep the key">Leave</button><button class="btn primary" data-km-dlg="remove" title="Take the key from ${esc(same.map((c) => c.name).join(", "))}">Remove from the others</button>`
    : `<button class="btn primary" data-km-dlg="ok">OK</button>`;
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
  toast("Shortcut changed", `${a.name}: ${kmKeys(r.id).map(kmLabel).join(", ") || "no key"}`);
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
  const d = t.dataset;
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
    return askConfirm("Reset every shortcut?", "Every action gets its default keys (IntelliJ IDEA's) again.").then((yes) => {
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

// The keys a button's title names change with the keymap.
document.addEventListener("keymap:change", () => { if (typeof renderSidebar === "function" && state.workspace !== undefined) renderSidebar(); });
