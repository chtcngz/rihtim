// The keymap: every keyboard shortcut of the app, by action, in categories, as IntelliJ's Keymap.
// Settings › Keymap (prefs.js) shows it and lets each be changed; the changes are kept in the browser
// storage ("rihtim.keymap": an action's id -> its keys, for those that differ from the default).
//
// A key is written as its modifiers then its key: "Ctrl+Shift+F", "Alt+Shift+ArrowUp", "Ctrl+Num +",
// or a modifier pressed twice: "Shift Shift". A key's name is the character it types on the keyboard's
// layout (so Ctrl+- is the "-" key on a Turkish keyboard too); a letter is A-Z (by its place on the
// keyboard when the layout types another letter); a key that types no character is named as the
// browser names it (Enter, Tab, Home, F3, ArrowUp…); the keypad's keys are "Num …".
//
// The handlers ask the keymap, not the keys:
//   if (kmIs(ev, "nav.findInFiles")) …        does this key run the action?
//   const act = kmFind(ev, "editor.")         which action of these (by the start of their ids) does it run?
//
// An action is in a scope: "editor" (the focus is in a code editor), "global", or another view's.
// Two actions of one scope on one key conflict; an editor's key over a global one only hides it in
// an editor (as Ctrl − / + fold there and change the text size elsewhere).
"use strict";

const KM_MAC = /Mac|iPhone|iPad/.test((typeof navigator !== "undefined" && (navigator.platform || navigator.userAgent)) || "");
const KM_DOUBLE_MS = 350; // a modifier pressed twice within this is "Shift Shift"

const KM_CATS = [
  ["editing", __("Editor: Editing"), __("In a code editor")],
  ["caret", __("Editor: Caret and Selection"), __("In a code editor")],
  ["find", __("Editor: Find and Go To"), __("In a code editor")],
  ["fold", __("Editor: Folding"), __("In a code editor")],
  ["nav", __("Search and Navigation"), __("Anywhere in the app")],
  ["files", __("Files and Views"), __("Where the view has it")],
  ["view", __("View"), __("Anywhere in the app")],
];

// [id, category, scope, name, default keys, default keys on a Mac (left out: the same, ⌘ for Ctrl)]
// "Mod" is Ctrl, or ⌘ on a Mac.
const KM_DEFS = [
  ["editor.undo", "editing", "editor", __("Undo"), ["Mod+Z"]],
  ["editor.redo", "editing", "editor", __("Redo"), ["Mod+Shift+Z"]],
  ["editor.duplicate", "editing", "editor", __("Duplicate line or selection"), ["Mod+D"]],
  ["editor.deleteLine", "editing", "editor", __("Delete line"), ["Ctrl+Y"], ["Meta+Backspace"]],
  ["editor.toggleCase", "editing", "editor", __("Toggle case"), ["Mod+Shift+U"]],
  ["editor.lineComment", "editing", "editor", __("Comment with line comment"), ["Mod+/", "Mod+Num /"]],
  ["editor.blockComment", "editing", "editor", __("Comment with block comment"), ["Ctrl+Shift+/", "Ctrl+Shift+Num /"], ["Meta+Alt+/", "Meta+Alt+Num /"]],
  ["editor.lineUp", "editing", "editor", __("Move line up"), ["Alt+Shift+ArrowUp"]],
  ["editor.lineDown", "editing", "editor", __("Move line down"), ["Alt+Shift+ArrowDown"]],
  ["editor.stmtUp", "editing", "editor", __("Move statement up"), ["Mod+Shift+ArrowUp"]],
  ["editor.stmtDown", "editing", "editor", __("Move statement down"), ["Mod+Shift+ArrowDown"]],
  ["editor.join", "editing", "editor", __("Join lines"), ["Ctrl+Shift+J"]],
  ["editor.newLineBelow", "editing", "editor", __("Start new line"), ["Shift+Enter"]],
  ["editor.newLineAbove", "editing", "editor", __("Start new line before current"), ["Ctrl+Alt+Enter"], ["Meta+Alt+Enter"]],
  ["editor.indent", "editing", "editor", __("Indent selection"), ["Tab"]],
  ["editor.unindent", "editing", "editor", __("Unindent line or selection"), ["Shift+Tab"]],
  ["editor.extend", "caret", "editor", __("Extend selection"), ["Ctrl+W"], ["Alt+ArrowUp"]],
  ["editor.shrink", "caret", "editor", __("Shrink selection"), ["Ctrl+Shift+W"], ["Alt+ArrowDown"]],
  ["editor.home", "caret", "editor", __("Move caret to line start"), ["Home"]],
  ["editor.homeSelect", "caret", "editor", __("Move caret to line start with selection"), ["Shift+Home"]],
  ["editor.bracket", "caret", "editor", __("Move caret to matching bracket"), ["Ctrl+Shift+M"], ["Ctrl+M"]],
  ["editor.columnMode", "caret", "editor", __("Column selection mode"), ["Alt+Shift+Insert"], ["Meta+Shift+8"]],
  ["editor.nextOccurrence", "caret", "editor", __("Add selection for next occurrence"), ["Alt+J"], ["Ctrl+G"]],
  ["editor.prevOccurrence", "caret", "editor", __("Unselect occurrence"), ["Alt+Shift+J"], ["Ctrl+Shift+G"]],
  ["editor.allOccurrences", "caret", "editor", __("Select all occurrences"), ["Ctrl+Alt+Shift+J"], ["Ctrl+Meta+G"]],
  ["editor.caretsAtEnds", "caret", "editor", __("Add carets to ends of selected lines"), ["Alt+Shift+G"]],
  ["editor.caretAbove", "caret", "editor", __("Clone caret above"), []],
  ["editor.caretBelow", "caret", "editor", __("Clone caret below"), []],
  ["editor.scrollUp", "caret", "editor", __("Scroll up"), ["Ctrl+ArrowUp"], []],
  ["editor.scrollDown", "caret", "editor", __("Scroll down"), ["Ctrl+ArrowDown"], []],
  ["editor.find", "find", "editor", __("Find"), ["Mod+F"]],
  ["editor.replace", "find", "editor", __("Replace"), ["Mod+R"]],
  ["editor.findNext", "find", "editor", __("Find next"), ["F3"], ["F3", "Meta+G"]],
  ["editor.findPrev", "find", "editor", __("Find previous"), ["Shift+F3"], ["Shift+F3", "Meta+Shift+G"]],
  ["editor.gotoLine", "find", "editor", __("Go to line:column"), ["Ctrl+G"], ["Meta+L"]],
  ["editor.fold", "fold", "editor", __("Collapse"), ["Mod+-", "Mod+Num -"]],
  ["editor.unfold", "fold", "editor", __("Expand"), ["Mod+=", "Mod++", "Mod+Num +"]],
  ["editor.foldAll", "fold", "editor", __("Collapse all"), ["Mod+Shift+-", "Mod+Shift+_", "Mod+Shift+Num -"]],
  ["editor.unfoldAll", "fold", "editor", __("Expand all"), ["Mod+Shift+=", "Mod+Shift++", "Mod+Shift+Num +"]],
  ["nav.searchEverywhere", "nav", "global", __("Search Everywhere"), ["Shift Shift"]],
  ["nav.findInFiles", "nav", "global", __("Find in files"), ["Mod+Shift+F"]],
  ["nav.replaceInFiles", "nav", "global", __("Replace in files"), ["Mod+Shift+R"]],
  ["nav.gotoFile", "nav", "global", __("Go to file"), ["Mod+N"]],
  ["nav.recentFiles", "nav", "global", __("Recent files"), ["Mod+E"]],
  ["nav.services", "nav", "global", __("Go to service"), ["Mod+K"]],
  ["nav.workspaces", "nav", "global", __("Switch workspace"), ["Mod+Shift+W"]],
  ["files.save", "files", "view", __("Save"), ["Mod+S"]],
  ["files.filter", "files", "view", __("Find in the logs, filter the files"), ["Mod+F"]],
  ["files.editPath", "files", "view", __("Type a container path"), ["Mod+L"]],
  ["files.up", "files", "view", __("Go to the parent folder"), ["Alt+ArrowUp"]],
  ["view.bigger", "view", "global", __("Increase text size"), ["Mod+=", "Mod++", "Mod+Shift++", "Mod+Num +"]],
  ["view.smaller", "view", "global", __("Decrease text size"), ["Mod+-", "Mod+Num -"]],
  ["view.reset", "view", "global", __("Reset text size (and an editor's zoom)"), ["Mod+0", "Mod+Num 0"]],
  ["view.settings", "view", "global", __("Settings"), ["Mod+Alt+S"]],
  ["view.terminal", "view", "global", __("Workspace terminal"), ["Mod+T"]],
];

// Shown in the keymap, not changed there: a mouse key, and keys every dialog has.
const KM_FIXED = [
  ["caret", __("Select a column"), "Alt+" + __("Drag")],
  ["caret", __("Select one more column"), "Ctrl+Alt+Shift+" + __("Drag")],
  ["caret", __("Add or remove a caret"), "Alt+Shift+" + __("Click")],
  ["caret", __("Clone caret above or below (hold the second press)"), KM_MAC ? "⌥ ⌥ ↑ / ↓" : "Ctrl Ctrl ↑ / ↓"],
  ["caret", __("Back to one caret"), "Escape"],
  ["fold", __("Zoom the editor's text"), "Ctrl+Wheel"],
  ["view", __("Close a popup or dialog"), "Escape"],
];

const kmMod = (k) => k.replace(/\bMod\+/, KM_MAC ? "Meta+" : "Ctrl+");
const KM = {
  actions: KM_DEFS.map(([id, cat, scope, name, keys, mac]) => ({
    id, cat, scope, name, defaults: (KM_MAC && mac ? mac : keys).map(kmMod),
  })),
  user: {},       // id -> keys, where changed
  recorder: null, // while the keymap records a key: the function that gets each keydown
  tap: { key: "", at: 0, clean: false, double: "" },
};
const kmById = new Map(KM.actions.map((a) => [a.id, a]));

function kmLoad() {
  KM.user = Object.assign({}, typeof RIHTIM_SAVED === "object" ? RIHTIM_SAVED.keymap : null);
  for (const id of Object.keys(KM.user)) if (!kmById.has(id) || !Array.isArray(KM.user[id])) delete KM.user[id];
}
function kmSave() {
  const app = typeof window !== "undefined" && window.go && window.go.main && window.go.main.App;
  if (app && app.SetKeymap) app.SetKeymap(KM.user).catch(() => {});
  if (typeof document !== "undefined" && document.dispatchEvent) document.dispatchEvent(new Event("keymap:change"));
}
kmLoad();

// kmKeys: an action's keys now.
function kmKeys(id) {
  const a = kmById.get(id);
  if (!a) return [];
  return KM.user[id] || a.defaults;
}
const kmChanged = (id) => !!KM.user[id];

function kmSet(id, keys) {
  const a = kmById.get(id);
  if (!a) return;
  const uniq = [...new Set(keys.filter(Boolean))];
  if (uniq.length === a.defaults.length && uniq.every((k, i) => k === a.defaults[i])) delete KM.user[id];
  else KM.user[id] = uniq;
  kmSave();
}
function kmReset(id) { delete KM.user[id]; kmSave(); }
function kmResetAll() { KM.user = {}; kmSave(); }

// --- a key's name -------------------------------------------------------------------------------------------

const KM_MODS = ["Control", "Alt", "Shift", "Meta", "AltGraph"];
const KM_US = {
  Slash: "/", Minus: "-", Equal: "=", Period: ".", Comma: ",", Semicolon: ";", Quote: "'", BracketLeft: "[",
  BracketRight: "]", Backslash: "\\", Backquote: "`", IntlBackslash: "<",
};
const KM_KEYNAME = { " ": "Space", Spacebar: "Space", Esc: "Escape", Up: "ArrowUp", Down: "ArrowDown", Left: "ArrowLeft", Right: "ArrowRight", Del: "Delete" };

function kmPrefix(ev) {
  return (ev.ctrlKey ? "Ctrl+" : "") + (ev.altKey ? "Alt+" : "") + (ev.shiftKey ? "Shift+" : "") + (ev.metaKey ? "Meta+" : "");
}

// kmNames: the names a key press goes by: the first by the layout, the second by the key's place on a
// US keyboard (Ctrl+/ is the same key on every layout, as IntelliJ has it).
function kmNames(ev) {
  if (!ev || !ev.key || KM_MODS.includes(ev.key)) return [];
  const code = ev.code || "", k = ev.key, pre = kmPrefix(ev);
  let name, alt = "";
  if (code.startsWith("Numpad") && k.length === 1) name = "Num " + k;
  else if (k.length === 1) {
    const l = k.toLowerCase();
    if (/^[a-z]$/.test(l)) name = l.toUpperCase();
    else if (code.startsWith("Key")) name = code.slice(3);           // ı, ş… or a letter Alt changed: by its place
    else if (/^[0-9]$/.test(k)) name = k;
    else if (code.startsWith("Digit") && (ev.ctrlKey || ev.metaKey || ev.altKey) && !ev.shiftKey) name = code.slice(5);
    else name = k === " " ? "Space" : k;
    if (KM_US[code] && KM_US[code] !== name) alt = KM_US[code];
    if (code.startsWith("Digit") && code.slice(5) !== name) alt = code.slice(5);
  } else name = KM_KEYNAME[k] || k;
  return alt ? [pre + name, pre + alt] : [pre + name];
}

// The modifiers pressed twice ("Shift Shift"): kept as the keys come, before any handler asks.
const KM_TAPNAME = { Shift: "Shift", Control: "Ctrl", Alt: "Alt", Meta: "Meta" };
function kmTapKey(ev) {
  const t = KM.tap, now = ev.timeStamp || Date.now();
  const name = KM_TAPNAME[ev.key];
  const alone = name && !ev.repeat && (ev.key === "Shift" ? !ev.ctrlKey && !ev.altKey && !ev.metaKey
    : ev.key === "Control" ? !ev.shiftKey && !ev.altKey && !ev.metaKey
    : ev.key === "Alt" ? !ev.shiftKey && !ev.ctrlKey && !ev.metaKey : !ev.shiftKey && !ev.ctrlKey && !ev.altKey);
  if (!alone) { t.key = ""; t.double = ""; return; }
  t.double = t.key === name && t.clean && now - t.at < KM_DOUBLE_MS ? `${name} ${name}` : "";
  t.key = t.double ? "" : name;
  t.at = now;
  t.clean = true;
}

// kmEventKeys: the names of a key press, a modifier pressed twice included.
const kmSeen = new WeakMap();
function kmEventKeys(ev) {
  let n = kmSeen.get(ev);
  if (!n) {
    n = kmNames(ev);
    if (KM.tap.double && KM_TAPNAME[ev.key]) n = [KM.tap.double];
    kmSeen.set(ev, n);
  }
  return n;
}

const kmHas = (id, name) => kmKeys(id).includes(name);

// kmIs: whether a key press runs the action. A key matches by its layout's name first; by its place
// only when no action of the same scope has the layout's name.
function kmIs(ev, id) {
  const [first, second] = kmEventKeys(ev);
  if (!first) return false;
  if (kmHas(id, first)) return true;
  if (!second || !kmHas(id, second)) return false;
  const a = kmById.get(id);
  return !KM.actions.some((b) => b.scope === a.scope && kmHas(b.id, first));
}

// kmFind: the first action, of those whose ids start with prefix, the key runs ("" : none).
function kmFind(ev, prefix) {
  const [first, second] = kmEventKeys(ev);
  if (!first) return "";
  const of = KM.actions.filter((a) => a.id.startsWith(prefix));
  const a = of.find((x) => kmHas(x.id, first)) || (second && of.find((x) => kmHas(x.id, second)));
  return a ? a.id : "";
}

// kmConflicts: the other actions on a key. same: in the same scope (the key runs only one of them);
// else an editor's action hides a global one in an editor.
function kmConflicts(key, id) {
  const a = kmById.get(id);
  return KM.actions.filter((b) => b.id !== id && kmHas(b.id, key)).map((b) => ({
    id: b.id, name: b.name, cat: b.cat, same: !a || b.scope === a.scope,
  }));
}

// kmLabel: a key as the user reads it (⌘⌥⇧ on a Mac).
const KM_PRETTY = {
  ArrowUp: "↑", ArrowDown: "↓", ArrowLeft: "←", ArrowRight: "→", Backspace: "Backspace", Delete: "Delete",
  Escape: "Esc", PageUp: "Page Up", PageDown: "Page Down",
};
// kmSplit: a key's modifiers and its key ("Ctrl+Num +" -> [["Ctrl"], "Num +"]).
function kmSplit(key) {
  const mods = [];
  let rest = key;
  for (let m; (m = /^(Ctrl|Alt|Shift|Meta)\+(?=.)/.exec(rest));) { mods.push(m[1]); rest = rest.slice(m[0].length); }
  return [mods, rest];
}
function kmLabel(key) {
  if (!key) return "";
  const mac = { Ctrl: "⌃", Alt: "⌥", Shift: "⇧", Meta: "⌘" };
  if (/^\w+ \w+$/.test(key) && !key.startsWith("Num ")) return key.split(" ").map((m) => (KM_MAC ? mac[m] || m : m)).join(" ");
  const [mods, k] = kmSplit(key);
  const main = KM_PRETTY[k] || k;
  if (KM_MAC) return mods.map((m) => mac[m]).join("") + main;
  return [...mods.map((m) => (m === "Meta" ? "Win" : m)), main].join("+");
}

// kmShort: an action's first key, for a button's title or a hint ("" : none).
const kmShort = (id) => kmLabel(kmKeys(id)[0] || "");

if (typeof window !== "undefined" && window.addEventListener) {
  // A screen covering the window (a workspace being created or deleted) sees every key before any
  // other listener does, the shortcuts registered on window included: window.rihtimKeyLock, set
  // while it is up, stops what it will not let through.
  for (const type of ["keydown", "keyup", "keypress"]) {
    window.addEventListener(type, (ev) => { if (typeof window.rihtimKeyLock === "function") window.rihtimKeyLock(ev); }, true);
  }
  // First of every keydown listener (this file is the first script): the double taps, and the
  // keymap's own recording, which no other key handler sees.
  window.addEventListener("keydown", (ev) => {
    kmTapKey(ev);
    if (KM.recorder) {
      ev.preventDefault();
      ev.stopImmediatePropagation();
      KM.recorder(ev);
    }
  }, true);
  window.addEventListener("keyup", (ev) => {
    if (KM.recorder) { ev.preventDefault(); ev.stopImmediatePropagation(); }
  }, true);
  // A click between the two Shifts is not "Shift Shift".
  window.addEventListener("mousedown", () => { KM.tap.clean = false; }, true);
}
