// Terminals in containers (the Docker view's Terminal tab): xterm.js over a TTY the Go side opens
// with the engine's API (terminal.go). Sessions live on while other screens are open; each keeps
// its xterm and its element, put back in place when the tab is shown again.
"use strict";

// Soft colors on a dark gray, not black: easy on the eyes for hours, every ANSI color still apart.
const TERM_THEME = {
  background: "#1c242f", foreground: "#c8ccd4", cursor: "#a3d65c", cursorAccent: "#1c242f",
  selectionBackground: "rgba(163, 214, 92, .24)", selectionInactiveBackground: "rgba(163, 214, 92, .13)",
  black: "#303947", red: "#e07b83", green: "#8fc49b", yellow: "#d9bf7f", blue: "#82a9e2", magenta: "#b99bd6", cyan: "#7cbfc4", white: "#c8ccd4",
  brightBlack: "#707b8c", brightRed: "#ec949b", brightGreen: "#a6d3b0", brightYellow: "#e5cf98", brightBlue: "#9dbdf0", brightMagenta: "#cbb2e2", brightCyan: "#98d0d4", brightWhite: "#e4e7ec",
};
// The light theme's: dark ink on near-white; "white" is a gray there, or it would not show.
const TERM_THEME_LIGHT = {
  background: "#ffffff", foreground: "#2b313b", cursor: "#1a8a4a", cursorAccent: "#ffffff",
  selectionBackground: "rgba(26, 138, 74, .20)", selectionInactiveBackground: "rgba(26, 138, 74, .10)",
  black: "#2b313b", red: "#c4314b", green: "#1d7a3e", yellow: "#8a6100", blue: "#2160c4", magenta: "#8a3fb5", cyan: "#13707c", white: "#8a919c",
  brightBlack: "#6e7581", brightRed: "#d6455e", brightGreen: "#26914c", brightYellow: "#a07400", brightBlue: "#3274db", brightMagenta: "#9c52c7", brightCyan: "#1a8592", brightWhite: "#a3a9b3",
};
const termClassicTheme = () => (document.documentElement.dataset.theme === "light" ? TERM_THEME_LIGHT : lookTerm(TERM_THEME));
const termTheme = () => (typeof htThemeColors === "function" ? htThemeColors() : termClassicTheme());

// The theme changed (appearance.js or hostterm.js): the open terminals take its colors, cursor and spacing.
function termRetheme() {
  if (typeof T === "undefined") return;
  const spec = typeof htThemeSpec === "function" ? htThemeSpec() : null;
  const th = termTheme();
  for (const s of T.sessions) {
    s.term.options.theme = th;
    s.term.options.lineHeight = spec ? spec.lineHeight : 1.22;
    s.term.options.cursorStyle = spec ? spec.cursorStyle : "bar";
    s.term.options.minimumContrastRatio = spec ? spec.minimumContrastRatio : 1;
    s.term.options.drawBoldTextInBrightColors = spec ? spec.drawBoldTextInBrightColors : false;
  }
  fitActive();
}

const termPrefs = (() => {
  const d = { font: 13, shell: "auto", user: "", copyOnSelect: true, colors: true };
  try { return Object.assign(d, JSON.parse(localStorage.getItem("rihtim.term") || "{}")); } catch (e) { return d; }
})();
function saveTermPrefs() { try { localStorage.setItem("rihtim.term", JSON.stringify(termPrefs)); } catch (e) { /* a nicety */ } }

// picker: the New terminal menu {open, filter, index}
const T = { sessions: [], active: null, seq: 0, observer: null, picker: { open: false, filter: "", index: 0 } };

const activeSession = () => T.sessions.find((s) => s.key === T.active);

// Opens a shell in a container and shows it in the Docker view's Terminal tab.
async function openTerminal(container, name, note = "") {
  const s = newSession(container, name, null);
  if (note) s.term.write(note);
  T.active = s.key;
  dk.tab = "terminal";
  state.view = "docker";
  render();
  await connect(s);
}

// What is typed goes one call after the other: calls made at once run side by side on the Go side, and fast
// typing came out with its letters in another order. What is typed during a call goes with the next one.
async function typeInto(s, data, write) {
  if (!s.id) return;
  if (s.typing?.id === s.id) { s.typing.text += data; return; }
  const mine = s.typing = { id: s.id, text: data };
  while (mine.text && s.id === mine.id) {
    const text = mine.text;
    mine.text = "";
    try { await write(mine.id, text); } catch { /* it has ended, and says so itself */ }
  }
  if (s.typing === mine) s.typing = null;
}

// A session, not connected yet. service: the workspace service whose tab it belongs to, if any.
function newSession(container, name, service) {
  const s = { key: ++T.seq, container, name, service, id: null, status: "connecting", code: null, shell: termPrefs.shell, user: termPrefs.user };
  s.el = document.createElement("div");
  s.el.className = "term-host";
  const spec = typeof htThemeSpec === "function" ? htThemeSpec() : null;
  s.term = new Terminal({
    theme: termTheme(), fontFamily: '"JetBrains Mono", "Cascadia Code", "Fira Code", "Cascadia Mono", Consolas, "SF Mono", Menlo, monospace',
    fontSize: termPrefs.font, lineHeight: spec ? spec.lineHeight : 1.22, letterSpacing: 0, cursorBlink: true,
    cursorStyle: spec ? spec.cursorStyle : "bar", cursorWidth: 2,
    scrollback: 10000, smoothScrollDuration: 80, drawBoldTextInBrightColors: spec ? spec.drawBoldTextInBrightColors : false,
    minimumContrastRatio: spec ? spec.minimumContrastRatio : 1,
    allowProposedApi: false, rightClickSelectsWord: false,
  });
  s.fit = new FitAddon.FitAddon();
  s.term.loadAddon(s.fit);
  s.term.loadAddon(new WebLinksAddon.WebLinksAddon((ev, uri) => api().OpenURL(uri)));
  s.term.attachCustomKeyEventHandler((ev) => termKeys(s, ev));
  s.term.onData((data) => {
    if (s.status === "ended") { if (data === "\r") connect(s); return; }
    typeInto(s, data, (id, text) => api().TerminalInput(id, text));
  });
  s.term.onResize(({ cols, rows }) => { if (s.id) api().TerminalResize(s.id, cols, rows).catch(() => {}); });
  s.term.onSelectionChange(() => {
    if (!termPrefs.copyOnSelect) return;
    const text = s.term.getSelection();
    if (text) window.runtime.ClipboardSetText(text);
  });
  // A right click pastes the clipboard, as in Windows Terminal (a selection is copied as it is made).
  // Caught before xterm, which would otherwise select a word or open its own menu.
  s.el.addEventListener("mousedown", (ev) => { if (ev.button === 2) { ev.preventDefault(); ev.stopPropagation(); } }, true);
  s.el.addEventListener("contextmenu", (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    s.term.clearSelection();
    paste(s);
    s.term.focus();
  }, true);
  T.sessions.push(s);
  return s;
}

// Puts a session's terminal in a stage, opening the xterm the first time, and follows its size.
function mountSession(s, stage) {
  if (s.el.parentNode !== stage) { stage.innerHTML = ""; stage.appendChild(s.el); }
  if (!s.term.element) s.term.open(s.el);
  requestAnimationFrame(() => { fitActive(); if (!T.picker.open) s.term.focus(); });
  if (!T.observer) T.observer = new ResizeObserver(() => fitActive());
  T.observer.disconnect();
  T.observer.observe(stage);
}

// A workspace service's Terminal tab: its own shell, kept while the app runs; a new container (the
// service was recreated) gets a new shell.
function renderServiceTerminal(body, svc) {
  body.innerHTML = `<div class="term-wrap"><div class="term-bar" id="term-bar"></div><div class="term-stage" id="term-stage"></div></div>`;
  const id = svc.container && svc.container.id;
  let s = T.sessions.find((x) => x.service === svc.name);
  if (s && id && s.container !== id) {
    s.container = id;
    T.active = s.key;
    s.term.reset();
    connect(s);
  }
  const fresh = !s;
  if (fresh) s = newSession(id, svc.label || svc.name, svc.name);
  T.active = s.key;
  paintTermChrome();
  mountSession(s, $("#term-stage"));
  if (fresh) connect(s);
}

async function connect(s) {
  if (s.id) api().TerminalClose(s.id);
  s.id = null;
  s.status = "connecting";
  paintTermChrome();
  // The size the shell starts with: the stage's, once it is laid out.
  await new Promise((r) => requestAnimationFrame(r));
  fitActive();
  try {
    // A debug session's shell is in a helper beside the container (dkinside.js).
    const tool = s.debug ? await debugTool(s) : "";
    if (s.debug && !tool) return; // closed meanwhile
    s.id = await api()[s.debug ? "DebugTerminalOpen" : "TerminalOpen"](tool || s.container, { shell: s.shell, user: s.user, plain: !termPrefs.colors, cols: s.term.cols, rows: s.term.rows });
    s.status = "open";
    if (T.active === s.key) s.term.focus();
  } catch (e) {
    s.status = "ended";
    s.term.write(`${__("\r\n\u001b[38;2;224;123;131m✗ {0}\u001b[0m\r\n\u001b[2mPress Enter to try again.\u001b[0m\r\n", String(e).replace(/\n/g, "\r\n"))}`);
  }
  paintTermChrome();
}

function closeTerminal(key) {
  const i = T.sessions.findIndex((s) => s.key === key);
  if (i < 0) return;
  const s = T.sessions[i];
  if (s.id) api().TerminalClose(s.id);
  if (s.debug) closeDebugTool(s);
  s.term.dispose();
  s.el.remove();
  T.sessions.splice(i, 1);
  if (T.active === key) T.active = (T.sessions[i] || T.sessions[i - 1] || {}).key || null;
  if (state.view === "service") { state.tab = "logs"; return render(); }
  renderTerminalTab();
}

async function paste(s) {
  let text = "";
  try { text = await window.runtime.ClipboardGetText(); } catch (e) { /* tried below */ }
  if (!text && navigator.clipboard) { try { text = await navigator.clipboard.readText(); } catch (e) { /* nothing to paste */ } }
  if (text) s.term.paste(text);
}

// Ctrl+Shift+C/V copy and paste (Ctrl+C stays the shell's interrupt), Ctrl+= / Ctrl+- / Ctrl+0 size
// the font, Ctrl+Shift+T opens another shell in the same container, Ctrl+Tab goes to the next.
function termKeys(s, ev) {
  if (ev.type !== "keydown") return true;
  const mod = ev.ctrlKey || ev.metaKey;
  if (mod && ev.shiftKey && ev.code === "KeyC") { const t = s.term.getSelection(); if (t) window.runtime.ClipboardSetText(t); return false; }
  if (mod && ev.shiftKey && ev.code === "KeyV") { paste(s); return false; }
  if (mod && ev.shiftKey && ev.code === "KeyT") { s.debug ? openDebug(s.debug, s.name.split(" · ")[0]) : openTerminal(s.container, s.name); return false; }
  if (mod && ev.code === "Tab") { cycleTerm(ev.shiftKey ? -1 : 1); return false; }
  if (mod && (ev.key === "=" || ev.key === "+")) { setFont(termPrefs.font + 1); return false; }
  if (mod && ev.key === "-") { setFont(termPrefs.font - 1); return false; }
  if (mod && ev.key === "0") { setFont(13); return false; }
  return true;
}

function cycleTerm(step) {
  if (T.sessions.length < 2) return;
  const i = T.sessions.findIndex((s) => s.key === T.active);
  T.active = T.sessions[(i + step + T.sessions.length) % T.sessions.length].key;
  renderTerminalTab();
}

function setFont(size) {
  termPrefs.font = Math.max(9, Math.min(24, size));
  saveTermPrefs();
  for (const s of T.sessions) s.term.options.fontSize = termPrefs.font;
  fitActive();
  paintTermChrome();
}

function fitActive() {
  const s = activeSession();
  if (!s || !s.el.isConnected || !s.el.offsetWidth) return;
  try { s.fit.fit(); } catch (e) { /* not laid out yet */ }
}

// --- the tab ------------------------------------------------------------------------------------------

function terminalBodyHTML() {
  return `<div class="term-wrap">
    <div class="term-tabs"><div class="term-tab-list" id="term-tabs"></div><div class="term-new" id="term-picker"></div></div>
    <div class="term-bar" id="term-bar"></div>
    <div class="term-stage" id="term-stage"></div>
  </div>`;
}

function renderTerminalTab() {
  if (state.view !== "docker" || dk.tab !== "terminal") return;
  const stage = $("#term-stage");
  if (!stage) return;
  paintTermChrome();
  stage.innerHTML = "";
  const s = activeSession();
  if (!s) {
    stage.innerHTML = terminalEmptyHTML();
    return;
  }
  mountSession(s, stage);
}

function runningContainers() {
  return (dk.containers || []).filter((c) => c.state === "running");
}

function terminalEmptyHTML() {
  const cs = runningContainers();
  return `<div class="term-empty">
    <div class="term-empty-icon">${__("&gt;_")}</div>
    <h2>${__("Open a shell in a container")}</h2>
    <p class="dim">${__("bash when the image has it, else sh. Ctrl+Shift+C / V copy and paste, a right click pastes, Ctrl + / − sizes the text.")}</p>
    ${cs.length ? `<div class="term-picks">${cs.map((c) => `<button class="term-pick" data-term-open="${esc(c.id)}" data-name="${esc(c.service || c.name)}">
        <span class="dot docker"></span><span class="n">${esc(c.service || c.name)}</span><span class="p">${esc(c.project || c.image)}</span></button>`).join("")}</div>`
      : (dk.containers ? `<div class="note">${__("No container is running.")}</div>` : loadingNote(__("Loading the containers…")))}
  </div>`;
}

function paintTermChrome() {
  const tabs = $("#term-tabs"), bar = $("#term-bar");
  if (!bar) return;
  const dot = (s) => s.status === "open" ? "docker" : s.status === "connecting" ? "starting" : "stopped";
  if (tabs) {
    tabs.innerHTML = T.sessions.map((s) => `<div class="term-tab ${s.key === T.active ? "on" : ""}" data-term-tab="${s.key}" title="${esc(s.name)}">
      <span class="dot ${dot(s)}"></span><span class="n">${esc(s.name)}</span>
      <button class="term-x" data-term-close="${s.key}" title="${__("Close (the shell ends)")}">×</button></div>`).join("");
    paintPicker();
  }
  const s = activeSession();
  if (!s) { bar.innerHTML = ""; bar.classList.add("hidden"); return; }
  bar.classList.remove("hidden");
  bar.innerHTML = `
    <span class="term-status ${dot(s)}">${s.status === "open" ? __("Connected") : s.status === "connecting" ? __("Connecting…") : __("Ended")}</span>
    <span class="dim small mono">${esc(shortId(s.container))}</span>
    <span class="spacer"></span>
    <label class="small dim">${__("Shell")} <select id="term-shell">${["auto", "bash", "zsh", "ash", "sh"].map((x) => `<option ${s.shell === x ? "selected" : ""}>${x}</option>`).join("")}</select></label>
    <label class="small dim">${__("User")} <input type="text" id="term-user" placeholder="${__("default")}" value="${esc(s.user)}" spellcheck="false"></label>
    <button class="btn" data-term-reconnect title="${__("Start the shell again with these")}">${__("↻ Reconnect")}</button>
    <span class="sep"></span>
    <button class="icon-btn" data-term-font="-1" title="${__("Smaller (Ctrl −)")}">A−</button>
    <span class="small dim mono" style="min-width:22px;text-align:center">${termPrefs.font}</span>
    <button class="icon-btn" data-term-font="1" title="${__("Larger (Ctrl +)")}">A+</button>
    <button class="icon-btn" data-term-clear title="${__("Clear the screen and scrollback")}">⌫</button>
    <label class="check small" title="${__("A colored prompt: user, directory and the command. Applies to new shells.")}"><input type="checkbox" id="term-colors" ${termPrefs.colors ? "checked" : ""}> ${__("colors")}</label>
    <label class="check small" title="${__("Selected text is copied at once")}"><input type="checkbox" id="term-cos" ${termPrefs.copyOnSelect ? "checked" : ""}> ${__("copy on select")}</label>`;
}

// --- the New terminal menu: searchable, by keyboard too ---------------------------------------------

function pickerItems() {
  const f = T.picker.filter.trim().toLowerCase();
  return runningContainers().filter((c) => !f || [c.service, c.name, c.project, c.image].some((x) => String(x || "").toLowerCase().includes(f)));
}

function pickerListHTML() {
  const items = pickerItems();
  T.picker.index = Math.max(0, Math.min(T.picker.index, items.length - 1));
  if (!items.length) return `<div class="none">${runningContainers().length ? __("No running container matches.") : __("No container is running.")}</div>`;
  return items.map((c, i) => `<button class="item term-item ${i === T.picker.index ? "active" : ""}" data-term-open="${esc(c.id)}" data-name="${esc(c.service || c.name)}">
      <span class="dot docker"></span><span class="n">${esc(c.service || c.name)}</span><span class="p">${esc(c.project || c.image)}</span></button>`).join("");
}

function paintPicker() {
  const host = $("#term-picker");
  if (!host) return;
  if (T.picker.open && $("#term-search")) { $("#term-list").innerHTML = pickerListHTML(); return; }
  host.innerHTML = `<button class="term-new-btn ${T.picker.open ? "on" : ""}" data-term-picker title="${__("Open a shell in a running container")}">${__("＋ New terminal")}</button>
    ${T.picker.open ? `<div class="menu term-menu">
      <input type="search" id="term-search" placeholder="${__("Search containers…")}" value="${esc(T.picker.filter)}" spellcheck="false" autocomplete="off">
      <div class="term-list" id="term-list">${pickerListHTML()}</div></div>` : ""}`;
  if (T.picker.open) $("#term-search").focus();
}

function setPicker(open) {
  T.picker = { open, filter: "", index: 0 };
  paintPicker();
  if (!open) { const s = activeSession(); if (s) s.term.focus(); }
}

document.addEventListener("mousedown", (ev) => {
  if (T.picker.open && !ev.target.closest("#term-picker")) setPicker(false);
});

document.addEventListener("input", (ev) => {
  if (ev.target.id !== "term-search") return;
  T.picker.filter = ev.target.value;
  T.picker.index = 0;
  $("#term-list").innerHTML = pickerListHTML();
});

document.addEventListener("keydown", (ev) => {
  if (ev.target.id !== "term-search") return;
  const items = pickerItems();
  if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
    ev.preventDefault();
    T.picker.index = (T.picker.index + (ev.key === "ArrowDown" ? 1 : -1) + items.length) % Math.max(1, items.length);
    $("#term-list").innerHTML = pickerListHTML();
    const a = $("#term-list .active");
    if (a) a.scrollIntoView({ block: "nearest" });
  } else if (ev.key === "Enter") {
    ev.preventDefault();
    const c = items[T.picker.index];
    if (c) { setPicker(false); openTerminal(c.id, c.service || c.name); }
  } else if (ev.key === "Escape") {
    ev.stopPropagation();
    setPicker(false);
  }
});

document.addEventListener("click", (ev) => {
  if (ev.target.closest("[data-term-picker]")) return setPicker(!T.picker.open);
  const el = ev.target.closest("[data-term-open],[data-term-tab],[data-term-close],[data-term-reconnect],[data-term-font],[data-term-clear]");
  if (!el) return;
  const d = { ...el.dataset };
  if (d.termClose) { ev.stopPropagation(); return closeTerminal(Number(d.termClose)); }
  if (d.termOpen) { if (T.picker.open) T.picker = { open: false, filter: "", index: 0 }; return openTerminal(d.termOpen, d.name); }
  if (d.termTab) { T.active = Number(d.termTab); return renderTerminalTab(); }
  const s = activeSession();
  if (!s) return;
  if (d.termReconnect !== undefined) { s.term.reset(); return connect(s); }
  if (d.termFont) return setFont(termPrefs.font + Number(d.termFont));
  if (d.termClear !== undefined) { s.term.clear(); s.term.focus(); }
});

document.addEventListener("change", (ev) => {
  const id = ev.target.id;
  const s = activeSession();
  if (id === "term-colors") { termPrefs.colors = ev.target.checked; saveTermPrefs(); return toast(__("Applies to new shells"), __("Reconnect to see it here")); }
  if (id === "term-cos") { termPrefs.copyOnSelect = ev.target.checked; return saveTermPrefs(); }
  if (!s) return;
  if (id === "term-shell") { s.shell = termPrefs.shell = ev.target.value; saveTermPrefs(); }
  if (id === "term-user") { s.user = termPrefs.user = ev.target.value.trim(); saveTermPrefs(); }
});

window.addEventListener("DOMContentLoaded", () => {
  window.runtime.EventsOn("term:data", ({ id, data }) => {
    const s = T.sessions.find((x) => x.id === id);
    if (!s) return;
    const bin = atob(data);
    const buf = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) buf[i] = bin.charCodeAt(i);
    s.term.write(buf);
  });
  window.runtime.EventsOn("term:exit", ({ id, code, error }) => {
    const s = T.sessions.find((x) => x.id === id);
    if (!s) return;
    s.id = null;
    s.status = "ended";
    if (s.debug) closeDebugTool(s);
    const why = error ? `${__("connection lost: {0}", error)}` : code >= 0 ? `${__("exited with {0}", code)}` : __("ended");
    s.term.write(`${__("\r\n\u001b[2m── {0} · Enter to start it again ──\u001b[0m\r\n", why)}`);
    paintTermChrome();
  });
  window.addEventListener("resize", fitActive);
});
