// Workspace Host Terminal (Ctrl+T): real local OS shells (PowerShell 7, Windows PowerShell, cmd,
// Git Bash, WSL, zsh, bash, fish…) running in the active workspace directory over ConPTY/PTY
// (hostterm.go). Supports both an embedded Warp-styled bottom drawer and launching the system's
// external terminal window. Sessions persist while the drawer is hidden.
"use strict";

// Warp-inspired high-contrast palettes (dark + light): vivid yet comfortable ANSI colors, luminous
// sky-cyan bar cursor, and clean navy-slate / crisp paper backgrounds.
const HT_WARP_DARK = {
  background: "#10131a", foreground: "#e5eaf2", cursor: "#61d2ff", cursorAccent: "#10131a",
  selectionBackground: "rgba(97, 210, 255, .24)", selectionInactiveBackground: "rgba(97, 210, 255, .12)",
  black: "#1b202c", red: "#ff6b7a", green: "#4ee1a0", yellow: "#ffd166", blue: "#64a8ff", magenta: "#c792ff", cyan: "#56e1f2", white: "#dce3ee",
  brightBlack: "#637089", brightRed: "#ff8a96", brightGreen: "#7af0bc", brightYellow: "#ffe08f", brightBlue: "#8cc0ff", brightMagenta: "#dab5ff", brightCyan: "#82edfa", brightWhite: "#f6f9ff",
};
const HT_WARP_LIGHT = {
  background: "#f8faff", foreground: "#1c2433", cursor: "#0078d4", cursorAccent: "#f8faff",
  selectionBackground: "rgba(0, 120, 212, .18)", selectionInactiveBackground: "rgba(0, 120, 212, .09)",
  black: "#1c2433", red: "#d62f4b", green: "#0f8755", yellow: "#a66a00", blue: "#1d63dc", magenta: "#8738cf", cyan: "#087f96", white: "#727f94",
  brightBlack: "#5f6b80", brightRed: "#e84661", brightGreen: "#17a368", brightYellow: "#c27d00", brightBlue: "#3478f0", brightMagenta: "#9c52e0", brightCyan: "#0d96b0", brightWhite: "#95a1b5",
};

const HT_FONT_FAMILY = '"JetBrains Mono", "Cascadia Code", "Fira Code", "Cascadia Mono", Consolas, "SF Mono", Menlo, monospace';
const HT_DEFAULT_HEIGHT = 290;

const htPrefs = (() => {
  const d = { mode: "embedded", shell: "auto", style: "warp", font: 13, height: HT_DEFAULT_HEIGHT };
  try { return Object.assign(d, JSON.parse(localStorage.getItem("rihtim.hostTerm") || "{}")); } catch (e) { return d; }
})();

function saveHtPrefs() {
  try { localStorage.setItem("rihtim.hostTerm", JSON.stringify(htPrefs)); } catch (e) { /* keep for this run */ }
}

const HT = {
  open: false,
  maximized: false,
  menuOpen: false,
  shells: [],
  shellsLoaded: false,
  sessions: [],
  active: null,
  seq: 0,
  observer: null,
  lastFocus: null,
  lastWorkspace: "",
};

function htTheme() {
  if (htPrefs.style === "rihtim" && typeof termClassicTheme === "function") return termClassicTheme();
  return document.documentElement.dataset.theme === "light" ? HT_WARP_LIGHT : HT_WARP_DARK;
}

function htLineHeight() {
  return htPrefs.style === "warp" ? 1.42 : 1.24;
}

function htWorkspaceDir() {
  return (typeof state === "object" && state.workspace && state.workspace.root) || "";
}

function htDirName(dir) {
  if (!dir) return "~";
  const clean = dir.replace(/[\\/]+$/, "");
  const i = Math.max(clean.lastIndexOf("/"), clean.lastIndexOf("\\"));
  return i >= 0 ? clean.slice(i + 1) || clean : clean;
}

function htSameDir(a, b) {
  if (!a || !b) return false;
  return a.replace(/[\\/]+$/, "").toLowerCase() === b.replace(/[\\/]+$/, "").toLowerCase();
}

function htActiveSession() {
  return HT.sessions.find((s) => s.key === HT.active) || null;
}

function htShells() {
  return HT.shells;
}

async function htLoadShells() {
  if (HT.shellsLoaded) return HT.shells;
  try {
    const list = await api().HostShells();
    HT.shells = Array.isArray(list) ? list : [];
    HT.shellsLoaded = true;
    // If saved shell is no longer installed on this machine, fall back to auto.
    if (htPrefs.shell !== "auto" && !HT.shells.some((sh) => sh.id === htPrefs.shell)) {
      htPrefs.shell = "auto";
      saveHtPrefs();
    }
    if (HT.open) htPaintHeader();
    if (typeof state === "object" && state.view === "settings" && typeof PF === "object" && PF.tab === "general" && typeof paintPrefs === "function") {
      paintPrefs();
    }
  } catch (e) { /* keep empty list */ }
  return HT.shells;
}

function htApplyVisuals() {
  document.documentElement.dataset.termStyle = htPrefs.style === "rihtim" ? "rihtim" : "warp";
  const drawer = document.getElementById("hostterm");
  if (drawer) {
    drawer.classList.toggle("warp", htPrefs.style !== "rihtim");
    drawer.classList.toggle("rihtim", htPrefs.style === "rihtim");
  }
  const theme = htTheme();
  const lh = htLineHeight();
  const mcr = htPrefs.style === "warp" ? 4.5 : 1;
  const boldBright = htPrefs.style !== "rihtim";
  for (const s of HT.sessions) {
    s.term.options.theme = theme;
    s.term.options.lineHeight = lh;
    s.term.options.fontSize = htPrefs.font;
    s.term.options.minimumContrastRatio = mcr;
    s.term.options.drawBoldTextInBrightColors = boldBright;
  }
  if (typeof termRetheme === "function") termRetheme();
  htFitActive();
}

function htSetPref(patch) {
  Object.assign(htPrefs, patch);
  htPrefs.font = Math.max(10, Math.min(22, Number(htPrefs.font) || 13));
  saveHtPrefs();
  htApplyVisuals();
  htSyncSidebar();
  if (HT.open) htPaintHeader();
  if (typeof state === "object" && state.view === "settings" && typeof PF === "object" && PF.tab === "general" && typeof paintPrefs === "function") {
    paintPrefs();
  }
}

function htClampHeight(h) {
  const col = document.querySelector(".workspace-col");
  const maxH = col ? Math.max(180, col.clientHeight - 72) : Math.max(220, window.innerHeight - 120);
  return Math.max(150, Math.min(maxH, Math.round(h)));
}

function htApplyHeight() {
  const drawer = document.getElementById("hostterm");
  if (!drawer) return;
  drawer.classList.toggle("maximized", HT.maximized);
  if (!HT.maximized) {
    drawer.style.height = htClampHeight(htPrefs.height || HT_DEFAULT_HEIGHT) + "px";
  }
}

function htSyncSidebar() {
  const btn = document.getElementById("hostterm-link");
  const kbd = document.getElementById("hostterm-kbd");
  const dot = document.getElementById("hostterm-dot");
  if (!btn) return;
  const sk = typeof kmShort === "function" ? kmShort("view.terminal") : "Ctrl+T";
  const running = HT.sessions.filter((s) => s.status === "open" || s.status === "connecting").length;
  btn.classList.toggle("selected", HT.open);
  const modeNote = htPrefs.mode === "external" ? "Open external system terminal in workspace" : "Toggle embedded workspace terminal";
  btn.title = `${modeNote}${sk ? ` (${sk})` : ""}${running ? ` · ${running} active` : ""}`;
  if (kbd) kbd.textContent = sk || "Ctrl+T";
  if (dot) {
    dot.classList.toggle("hidden", running === 0);
    dot.title = `${running} active terminal session${running === 1 ? "" : "s"}`;
  }
}

function htWorkspaceChanged() {
  const cur = htWorkspaceDir();
  if (cur === HT.lastWorkspace) return;
  HT.lastWorkspace = cur;
  if (HT.open) htPaintHeader();
}

// --- session lifecycle -------------------------------------------------------------------------------

function htCreateSession(dir, shell) {
  const chosenDir = dir || htWorkspaceDir();
  const chosenShell = shell || htPrefs.shell || "auto";
  const matched = HT.shells.find((x) => x.id === chosenShell);
  const s = {
    key: ++HT.seq,
    id: null,
    dir: chosenDir,
    shell: chosenShell,
    shellId: matched ? matched.id : chosenShell,
    shellName: matched ? matched.name : (chosenShell === "auto" ? "Terminal" : chosenShell),
    status: "connecting",
    code: null,
  };
  s.el = document.createElement("div");
  s.el.className = "ht-host";
  s.term = new Terminal({
    theme: htTheme(),
    fontFamily: HT_FONT_FAMILY,
    fontSize: htPrefs.font,
    lineHeight: htLineHeight(),
    letterSpacing: 0,
    cursorBlink: true,
    cursorStyle: "bar",
    cursorWidth: 2,
    scrollback: 10000,
    smoothScrollDuration: 80,
    drawBoldTextInBrightColors: true,
    minimumContrastRatio: htPrefs.style === "warp" ? 4.5 : 1,
    allowProposedApi: false,
    rightClickSelectsWord: false,
  });
  s.fit = new FitAddon.FitAddon();
  s.term.loadAddon(s.fit);
  s.term.loadAddon(new WebLinksAddon.WebLinksAddon((ev, uri) => api().OpenURL(uri)));
  s.term.attachCustomKeyEventHandler((ev) => htKeys(s, ev));
  s.term.onData((data) => {
    if (s.status === "ended") {
      if (data === "\r") htConnect(s);
      return;
    }
    if (s.id) api().HostTerminalInput(s.id, data).catch(() => {});
  });
  s.term.onResize(({ cols, rows }) => {
    if (s.id) api().HostTerminalResize(s.id, cols, rows).catch(() => {});
  });
  s.term.onSelectionChange(() => {
    if (typeof termPrefs === "object" && !termPrefs.copyOnSelect) return;
    const text = s.term.getSelection();
    if (text && window.runtime && window.runtime.ClipboardSetText) {
      window.runtime.ClipboardSetText(text);
    }
  });
  // Right-click pastes clipboard (consistent with container terminal and Windows Terminal).
  s.el.addEventListener("mousedown", (ev) => { if (ev.button === 2) { ev.preventDefault(); ev.stopPropagation(); } }, true);
  s.el.addEventListener("contextmenu", (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    s.term.clearSelection();
    htPaste(s);
    s.term.focus();
  }, true);
  HT.sessions.push(s);
  return s;
}

async function htPaste(s) {
  let text = "";
  try { text = await window.runtime.ClipboardGetText(); } catch (e) { /* fallback below */ }
  if (!text && navigator.clipboard) { try { text = await navigator.clipboard.readText(); } catch (e) { /* empty */ } }
  if (text) s.term.paste(text);
}

function htKeys(s, ev) {
  if (ev.type !== "keydown") return true;
  if (typeof kmIs === "function" && kmIs(ev, "view.terminal")) {
    ev.preventDefault();
    ev.stopPropagation();
    toggleHostTerminal();
    return false;
  }
  const mod = ev.ctrlKey || ev.metaKey;
  if (mod && ev.shiftKey && ev.code === "KeyC") {
    const t = s.term.getSelection();
    if (t && window.runtime && window.runtime.ClipboardSetText) window.runtime.ClipboardSetText(t);
    return false;
  }
  if (mod && ev.shiftKey && ev.code === "KeyV") { htPaste(s); return false; }
  if (mod && ev.shiftKey && ev.code === "KeyT") { ev.preventDefault(); htNewTab(htWorkspaceDir(), s.shell); return false; }
  if (mod && ev.code === "Tab") { ev.preventDefault(); htCycleTab(ev.shiftKey ? -1 : 1); return false; }
  if (mod && (ev.key === "=" || ev.key === "+")) { ev.preventDefault(); htSetPref({ font: htPrefs.font + 1 }); return false; }
  if (mod && ev.key === "-") { ev.preventDefault(); htSetPref({ font: htPrefs.font - 1 }); return false; }
  if (mod && ev.key === "0") { ev.preventDefault(); htSetPref({ font: 13 }); return false; }
  return true;
}

function htCycleTab(step) {
  if (HT.sessions.length < 2) return;
  const i = HT.sessions.findIndex((s) => s.key === HT.active);
  HT.active = HT.sessions[(i + step + HT.sessions.length) % HT.sessions.length].key;
  htRenderDrawer();
}

async function htConnect(s) {
  if (s.id) api().HostTerminalClose(s.id);
  s.id = null;
  s.status = "connecting";
  htPaintHeader();
  htSyncSidebar();
  await new Promise((r) => requestAnimationFrame(r));
  htFitActive();
  try {
    const info = await api().HostTerminalOpen({
      dir: s.dir || htWorkspaceDir(),
      shell: s.shell || htPrefs.shell || "auto",
      cols: s.term.cols || 100,
      rows: s.term.rows || 24,
    });
    s.id = info.id;
    s.shellId = info.shellId || s.shellId;
    s.shellName = info.shellName || s.shellName;
    if (info.dir) s.dir = info.dir;
    s.status = "open";
    if (HT.open && HT.active === s.key) s.term.focus();
  } catch (e) {
    s.status = "ended";
    s.term.write(`\r\n\x1b[38;2;255;107;122m✗ ${String(e).replace(/\n/g, "\r\n")}\x1b[0m\r\n\x1b[2mPress Enter to try again.\x1b[0m\r\n`);
  }
  htPaintHeader();
  htSyncSidebar();
}

async function htNewTab(dir, shell) {
  if (!HT.shellsLoaded) await htLoadShells();
  const s = htCreateSession(dir || htWorkspaceDir(), shell || htPrefs.shell || "auto");
  HT.active = s.key;
  HT.menuOpen = false;
  if (!HT.open) {
    HT.open = true;
    htShowDrawerDOM();
  }
  htRenderDrawer();
  await htConnect(s);
}

function htCloseTab(key) {
  const i = HT.sessions.findIndex((s) => s.key === key);
  if (i < 0) return;
  const s = HT.sessions[i];
  if (s.id) api().HostTerminalClose(s.id);
  s.term.dispose();
  s.el.remove();
  HT.sessions.splice(i, 1);
  if (HT.active === key) {
    HT.active = (HT.sessions[i] || HT.sessions[i - 1] || {}).key || null;
  }
  htSyncSidebar();
  if (!HT.sessions.length) {
    htHideDrawer();
    return;
  }
  htRenderDrawer();
}

function htFitActive() {
  const s = htActiveSession();
  if (!HT.open || !s || !s.el.isConnected || !s.el.offsetWidth) return;
  try { s.fit.fit(); } catch (e) { /* layout not ready */ }
}

async function htOpenExternal(dir, shell) {
  try {
    await api().OpenExternalTerminal(dir || htWorkspaceDir(), shell || htPrefs.shell || "auto");
  } catch (e) {
    if (typeof toast === "function") toast("Could not open external terminal", String(e), "error");
  }
}

// --- drawer show / hide / render ---------------------------------------------------------------------

function htShowDrawerDOM() {
  const drawer = document.getElementById("hostterm");
  if (!drawer) return;
  drawer.classList.remove("hidden");
  htApplyVisuals();
  htApplyHeight();
  htSyncSidebar();
}

function htHideDrawer() {
  HT.open = false;
  HT.menuOpen = false;
  const drawer = document.getElementById("hostterm");
  if (drawer) drawer.classList.add("hidden");
  htSyncSidebar();
  if (HT.lastFocus && HT.lastFocus.isConnected && typeof HT.lastFocus.focus === "function") {
    HT.lastFocus.focus();
  }
  HT.lastFocus = null;
}

function openHostTerminalDrawer() {
  if (!HT.open) {
    HT.lastFocus = document.activeElement;
    HT.open = true;
    htShowDrawerDOM();
  }
  if (!HT.sessions.length) {
    htNewTab(htWorkspaceDir(), htPrefs.shell);
    return;
  }
  htRenderDrawer();
  const s = htActiveSession();
  if (s) requestAnimationFrame(() => { htFitActive(); s.term.focus(); });
}

function toggleHostTerminal(forceEmbedded) {
  if (!forceEmbedded && htPrefs.mode === "external") {
    htOpenExternal(htWorkspaceDir(), htPrefs.shell);
    return;
  }
  if (HT.open) htHideDrawer();
  else openHostTerminalDrawer();
}

function htEnsureScaffold() {
  const drawer = document.getElementById("hostterm");
  if (!drawer) return null;
  if (!drawer.querySelector(".ht-header")) {
    drawer.innerHTML = `<div class="ht-resizer" id="ht-resizer" title="Drag to resize terminal (double-click to reset)"></div>
      <div class="ht-header" id="ht-header"></div>
      <div class="ht-stage" id="ht-stage"></div>`;
    htBindResizer();
  }
  return drawer;
}

function htRenderDrawer() {
  if (!HT.open) return;
  const drawer = htEnsureScaffold();
  if (!drawer) return;
  htApplyVisuals();
  htApplyHeight();
  htPaintHeader();
  const stage = document.getElementById("ht-stage");
  if (!stage) return;
  const s = htActiveSession();
  if (!s) {
    stage.innerHTML = `<div class="ht-empty">
      <div>No active terminal tab.</div>
      <div class="row">
        <button class="btn primary" data-ht-new>New terminal</button>
        <button class="btn" data-ht-ext>Open external terminal ↗</button>
      </div>
    </div>`;
    return;
  }
  if (s.el.parentNode !== stage) {
    stage.innerHTML = "";
    stage.appendChild(s.el);
  }
  if (!s.term.element) s.term.open(s.el);
  requestAnimationFrame(() => {
    htFitActive();
    if (!HT.menuOpen) s.term.focus();
  });
  if (!HT.observer) HT.observer = new ResizeObserver(() => htFitActive());
  HT.observer.disconnect();
  HT.observer.observe(stage);
}

function htPaintHeader() {
  const header = document.getElementById("ht-header");
  if (!header) return;
  const s = htActiveSession();
  const curWs = htWorkspaceDir();
  const dotCls = (x) => (x.status === "open" ? "docker" : x.status === "connecting" ? "starting" : "stopped");
  const showDirInTab = HT.sessions.length > 1 && new Set(HT.sessions.map((x) => (x.dir || "").toLowerCase())).size > 1;
  const tabsHTML = HT.sessions.map((x) => `<div class="ht-tab ${x.key === HT.active ? "on" : ""}" data-ht-tab="${x.key}" title="${esc(x.shellName)} — ${esc(x.dir || "~")}">
    <span class="dot ${dotCls(x)}"></span>
    <span class="n">${esc(x.shellName)}</span>
    ${showDirInTab ? `<span class="ht-sub">${esc(htDirName(x.dir))}</span>` : ""}
    <button class="ht-x" data-ht-close="${x.key}" title="Close tab (terminates shell)">×</button>
  </div>`).join("");

  const needWsBtn = curWs && s && s.dir && !htSameDir(s.dir, curWs);
  const shells = HT.shells;
  const shellItems = shells.map((sh) => `<button class="ht-menu-item" data-ht-shell="${esc(sh.id)}">
    <span>${esc(sh.name)}</span>
    <span class="dim">${htPrefs.shell === sh.id ? "default" : ""}</span>
  </button>`).join("");

  const activeDir = (s && s.dir) || curWs;
  const styleIsWarp = htPrefs.style !== "rihtim";

  header.innerHTML = `<div class="ht-tabs">${tabsHTML}</div>
    <div class="ht-new-group" id="ht-new-group">
      <button class="ht-btn split-l" data-ht-new title="New terminal tab in active workspace (Ctrl+Shift+T)">＋</button>
      <button class="ht-btn split-r ${HT.menuOpen ? "active" : ""}" data-ht-menu title="Choose shell for new tab">▾</button>
      ${HT.menuOpen ? `<div class="ht-shell-menu">
        <div class="ht-menu-head">New tab in ${esc(htDirName(curWs))}</div>
        ${shellItems || `<div class="ht-menu-item"><span class="dim">Detecting shells…</span></div>`}
        <div class="ht-menu-sep"></div>
        <button class="ht-menu-item" data-ht-ext><span>Open in external terminal</span><span class="dim">↗</span></button>
      </div>` : ""}
    </div>
    ${needWsBtn ? `<button class="ht-btn ws-new" data-ht-new-ws title="Open a new tab in ${esc(curWs)}">＋ ${esc(htDirName(curWs))}</button>` : ""}
    <span class="ht-spacer"></span>
    <div class="ht-controls">
      ${activeDir ? `<button class="ht-cwd" data-reveal="${esc(activeDir)}" title="Reveal workspace folder: ${esc(activeDir)}">${typeof IC === "object" && IC.folder ? IC.folder : ""}<span>${esc(htDirName(activeDir))}</span></button>` : ""}
      <button class="ht-style-pill ${styleIsWarp ? "warp" : ""}" data-ht-style title="Switch terminal color palette &amp; typography (Warp / Rıhtım)">${styleIsWarp ? "✦ Warp" : "Rıhtım"}</button>
      <span class="ht-sep"></span>
      <button class="ht-btn icon" data-ht-font="-1" title="Smaller font (Ctrl −)">A−</button>
      <button class="ht-btn icon" data-ht-font="1" title="Larger font (Ctrl +)">A+</button>
      <button class="ht-btn icon" data-ht-clear title="Clear terminal output">⌫</button>
      <button class="ht-btn icon" data-ht-ext title="Open this folder in external system terminal">↗</button>
      <button class="ht-btn icon ${HT.maximized ? "active" : ""}" data-ht-max title="${HT.maximized ? "Restore terminal height" : "Maximize terminal"}">${HT.maximized ? "⤡" : "⤢"}</button>
      <button class="ht-btn icon" data-ht-hide title="Hide terminal drawer (sessions keep running · ${esc(typeof kmShort === "function" ? kmShort("view.terminal") : "Ctrl+T")})">×</button>
    </div>`;
}

// --- drag resizer ------------------------------------------------------------------------------------

function htBindResizer() {
  const handle = document.getElementById("ht-resizer");
  if (!handle) return;
  handle.addEventListener("dblclick", () => {
    HT.maximized = false;
    htPrefs.height = HT_DEFAULT_HEIGHT;
    saveHtPrefs();
    htApplyHeight();
    htPaintHeader();
    htFitActive();
  });
  handle.addEventListener("mousedown", (ev) => {
    if (ev.button !== 0) return;
    ev.preventDefault();
    const drawer = document.getElementById("hostterm");
    if (!drawer) return;
    const startY = ev.clientY;
    const startH = drawer.getBoundingClientRect().height;
    HT.maximized = false;
    drawer.classList.remove("maximized");
    document.body.classList.add("ht-resizing");
    const onMove = (e) => {
      const nextH = htClampHeight(startH + (startY - e.clientY));
      drawer.style.height = nextH + "px";
      htPrefs.height = nextH;
      htFitActive();
    };
    const onUp = () => {
      window.removeEventListener("mousemove", onMove, true);
      window.removeEventListener("mouseup", onUp, true);
      document.body.classList.remove("ht-resizing");
      saveHtPrefs();
      htPaintHeader();
      htFitActive();
    };
    window.addEventListener("mousemove", onMove, true);
    window.addEventListener("mouseup", onUp, true);
  });
}

// --- events ------------------------------------------------------------------------------------------

document.addEventListener("mousedown", (ev) => {
  if (HT.menuOpen && !ev.target.closest("#ht-new-group")) {
    HT.menuOpen = false;
    htPaintHeader();
  }
});

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-hostterm-toggle],[data-ht-tab],[data-ht-close],[data-ht-new],[data-ht-new-ws],[data-ht-menu],[data-ht-shell],[data-ht-ext],[data-ht-style],[data-ht-font],[data-ht-clear],[data-ht-max],[data-ht-hide]");
  if (!el) return;
  const d = el.dataset;
  if (d.hosttermToggle !== undefined) return toggleHostTerminal();
  if (d.htClose) { ev.stopPropagation(); return htCloseTab(Number(d.htClose)); }
  if (d.htTab) { HT.active = Number(d.htTab); return htRenderDrawer(); }
  if (d.htNew !== undefined || d.htNewWs !== undefined) return htNewTab(htWorkspaceDir(), htPrefs.shell);
  if (d.htMenu !== undefined) {
    HT.menuOpen = !HT.menuOpen;
    if (HT.menuOpen && !HT.shellsLoaded) htLoadShells();
    return htPaintHeader();
  }
  if (d.htShell) {
    HT.menuOpen = false;
    return htNewTab(htWorkspaceDir(), d.htShell);
  }
  if (d.htExt !== undefined) {
    HT.menuOpen = false;
    htPaintHeader();
    const s = htActiveSession();
    return htOpenExternal((s && s.dir) || htWorkspaceDir(), (s && s.shellId) || htPrefs.shell);
  }
  if (d.htStyle !== undefined) {
    return htSetPref({ style: htPrefs.style === "warp" ? "rihtim" : "warp" });
  }
  if (d.htFont) return htSetPref({ font: htPrefs.font + Number(d.htFont) });
  if (d.htClear !== undefined) {
    const s = htActiveSession();
    if (s) { s.term.clear(); s.term.focus(); }
    return;
  }
  if (d.htMax !== undefined) {
    HT.maximized = !HT.maximized;
    htApplyHeight();
    htPaintHeader();
    requestAnimationFrame(htFitActive);
    return;
  }
  if (d.htHide !== undefined) return htHideDrawer();
});

// Global Ctrl+T shortcut (capture phase so it works from anywhere outside modals and container xterms).
window.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && HT.menuOpen) {
    ev.preventDefault();
    ev.stopPropagation();
    HT.menuOpen = false;
    htPaintHeader();
    return;
  }
  if (typeof kmIs !== "function" || !kmIs(ev, "view.terminal")) return;
  if (document.querySelector(".modal-back")) return;
  // Let container terminals keep raw Ctrl+T when focused inside a container shell; our own drawer handles Ctrl+T via htKeys.
  if (ev.target && ev.target.closest && ev.target.closest(".term-stage .xterm")) return;
  ev.preventDefault();
  ev.stopImmediatePropagation();
  toggleHostTerminal();
}, true);

document.addEventListener("look:change", () => {
  htApplyVisuals();
});

document.addEventListener("keymap:change", () => {
  htSyncSidebar();
  if (HT.open) htPaintHeader();
});

window.addEventListener("DOMContentLoaded", () => {
  htApplyVisuals();
  htSyncSidebar();
  htLoadShells();
  if (window.runtime && window.runtime.EventsOn) {
    window.runtime.EventsOn("hostterm:data", ({ id, data }) => {
      const s = HT.sessions.find((x) => x.id === id);
      if (!s) return;
      const bin = atob(data);
      const buf = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) buf[i] = bin.charCodeAt(i);
      s.term.write(buf);
    });
    window.runtime.EventsOn("hostterm:exit", ({ id, code, error }) => {
      const s = HT.sessions.find((x) => x.id === id);
      if (!s) return;
      s.id = null;
      s.status = "ended";
      s.code = code;
      const why = error ? `error: ${error}` : code >= 0 ? `exited with code ${code}` : "session ended";
      s.term.write(`\r\n\x1b[2m── ${why} · Press Enter to start again ──\x1b[0m\r\n`);
      htPaintHeader();
      htSyncSidebar();
    });
  }
  window.addEventListener("resize", () => {
    if (HT.open) {
      htApplyHeight();
      htFitActive();
    }
  });
});
