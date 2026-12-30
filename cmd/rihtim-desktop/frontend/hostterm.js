// Workspace Host Terminal (Ctrl+T): full-page right-side view running real local OS shells
// (PowerShell 7, Windows PowerShell, cmd, Git Bash, WSL, zsh, bash, fish…) in the active workspace
// directory over ConPTY/PTY (hostterm.go). Supports both embedded full-page view with 7 curated
// dark/light terminal themes and launching the system's external terminal window.
"use strict";

// Curated popular terminal themes (each dark + light aware, synced with both Workspace and Container terminals).
const HT_THEMES = [
  {
    id: "warp",
    name: "Warp",
    badge: "✦ Warp",
    lineHeight: 1.42,
    cursorStyle: "bar",
    minimumContrastRatio: 4.5,
    drawBoldTextInBrightColors: true,
    accentDark: "linear-gradient(90deg, rgba(97, 210, 255, .7) 0%, rgba(199, 146, 255, .55) 48%, rgba(78, 225, 160, .55) 100%)",
    accentLight: "linear-gradient(90deg, rgba(0, 120, 212, .6) 0%, rgba(135, 56, 207, .45) 50%, rgba(15, 135, 85, .5) 100%)",
    barDark: "#141822", lineDark: "#212736",
    barLight: "#eef2fa", lineLight: "#dce3f0",
    dark: {
      background: "#10131a", foreground: "#e5eaf2", cursor: "#61d2ff", cursorAccent: "#10131a",
      selectionBackground: "rgba(97, 210, 255, .24)", selectionInactiveBackground: "rgba(97, 210, 255, .12)",
      black: "#1b202c", red: "#ff6b7a", green: "#4ee1a0", yellow: "#ffd166", blue: "#64a8ff", magenta: "#c792ff", cyan: "#56e1f2", white: "#dce3ee",
      brightBlack: "#637089", brightRed: "#ff8a96", brightGreen: "#7af0bc", brightYellow: "#ffe08f", brightBlue: "#8cc0ff", brightMagenta: "#dab5ff", brightCyan: "#82edfa", brightWhite: "#f6f9ff",
    },
    light: {
      background: "#f8faff", foreground: "#1c2433", cursor: "#0078d4", cursorAccent: "#f8faff",
      selectionBackground: "rgba(0, 120, 212, .18)", selectionInactiveBackground: "rgba(0, 120, 212, .09)",
      black: "#1c2433", red: "#d62f4b", green: "#0f8755", yellow: "#a66a00", blue: "#1d63dc", magenta: "#8738cf", cyan: "#087f96", white: "#727f94",
      brightBlack: "#5f6b80", brightRed: "#e84661", brightGreen: "#17a368", brightYellow: "#c27d00", brightBlue: "#3478f0", brightMagenta: "#9c52e0", brightCyan: "#0d96b0", brightWhite: "#95a1b5",
    },
  },
  {
    id: "mobaxterm",
    name: "MobaXterm",
    badge: "MobaXterm",
    lineHeight: 1.24,
    cursorStyle: "block",
    minimumContrastRatio: 4.5,
    drawBoldTextInBrightColors: true,
    accentDark: "linear-gradient(90deg, rgba(46, 230, 107, .75) 0%, rgba(74, 232, 255, .6) 55%, rgba(92, 156, 255, .55) 100%)",
    accentLight: "linear-gradient(90deg, rgba(16, 138, 62, .65) 0%, rgba(0, 128, 168, .5) 60%, rgba(28, 92, 200, .5) 100%)",
    barDark: "#12161c", lineDark: "#222934",
    barLight: "#f1f4f9", lineLight: "#d8dee9",
    dark: {
      background: "#0c0e12", foreground: "#e6edf5", cursor: "#f0f4f8", cursorAccent: "#0c0e12",
      selectionBackground: "rgba(92, 156, 255, .32)", selectionInactiveBackground: "rgba(92, 156, 255, .16)",
      black: "#181c24", red: "#ff5c6c", green: "#2ee66b", yellow: "#ffe45e", blue: "#5c9cff", magenta: "#ee6eff", cyan: "#4ae8ff", white: "#dce3ec",
      brightBlack: "#6d788a", brightRed: "#ff808d", brightGreen: "#66ff99", brightYellow: "#fff08a", brightBlue: "#82b4ff", brightMagenta: "#f59bff", brightCyan: "#82f2ff", brightWhite: "#ffffff",
    },
    light: {
      background: "#ffffff", foreground: "#181c24", cursor: "#181c24", cursorAccent: "#ffffff",
      selectionBackground: "rgba(28, 92, 200, .20)", selectionInactiveBackground: "rgba(28, 92, 200, .10)",
      black: "#181c24", red: "#cc1f36", green: "#0e803a", yellow: "#996500", blue: "#1a5fd4", magenta: "#9e25b8", cyan: "#007c91", white: "#6c7687",
      brightBlack: "#596375", brightRed: "#e0344b", brightGreen: "#169948", brightYellow: "#b37800", brightBlue: "#2d74eb", brightMagenta: "#b536cf", brightCyan: "#0093ab", brightWhite: "#9099a8",
    },
  },
  {
    id: "catppuccin",
    name: "Catppuccin",
    badge: "Catppuccin",
    lineHeight: 1.36,
    cursorStyle: "bar",
    minimumContrastRatio: 4.5,
    drawBoldTextInBrightColors: true,
    accentDark: "linear-gradient(90deg, rgba(203, 166, 247, .75) 0%, rgba(137, 180, 250, .6) 50%, rgba(148, 226, 213, .6) 100%)",
    accentLight: "linear-gradient(90deg, rgba(136, 57, 239, .55) 0%, rgba(30, 102, 245, .5) 50%, rgba(23, 146, 153, .5) 100%)",
    barDark: "#181825", lineDark: "#313244",
    barLight: "#e6e9ef", lineLight: "#ccd0da",
    dark: {
      background: "#1e1e2e", foreground: "#cdd6f4", cursor: "#f5e0dc", cursorAccent: "#1e1e2e",
      selectionBackground: "rgba(137, 180, 250, .26)", selectionInactiveBackground: "rgba(137, 180, 250, .13)",
      black: "#45475a", red: "#f38ba8", green: "#a6e3a1", yellow: "#f9e2af", blue: "#89b4fa", magenta: "#f5c2e7", cyan: "#94e2d5", white: "#bac2de",
      brightBlack: "#6c7086", brightRed: "#f38ba8", brightGreen: "#a6e3a1", brightYellow: "#f9e2af", brightBlue: "#89b4fa", brightMagenta: "#cba6f7", brightCyan: "#94e2d5", brightWhite: "#cdd6f4",
    },
    light: {
      background: "#eff1f5", foreground: "#4c4f69", cursor: "#dc8a78", cursorAccent: "#eff1f5",
      selectionBackground: "rgba(30, 102, 245, .18)", selectionInactiveBackground: "rgba(30, 102, 245, .09)",
      black: "#5c5f77", red: "#d20f39", green: "#40a02b", yellow: "#df8e1d", blue: "#1e66f5", magenta: "#8839ef", cyan: "#179299", white: "#8c8fa1",
      brightBlack: "#6c6f85", brightRed: "#e64553", brightGreen: "#40a02b", brightYellow: "#fe640b", brightBlue: "#1e66f5", brightMagenta: "#ea76cb", brightCyan: "#04a5e5", brightWhite: "#9ca0b0",
    },
  },
  {
    id: "tokyonight",
    name: "Tokyo Night",
    badge: "Tokyo Night",
    lineHeight: 1.36,
    cursorStyle: "bar",
    minimumContrastRatio: 4.5,
    drawBoldTextInBrightColors: true,
    accentDark: "linear-gradient(90deg, rgba(122, 162, 247, .75) 0%, rgba(187, 154, 247, .6) 55%, rgba(125, 207, 255, .6) 100%)",
    accentLight: "linear-gradient(90deg, rgba(46, 125, 233, .6) 0%, rgba(152, 84, 241, .5) 55%, rgba(0, 113, 151, .5) 100%)",
    barDark: "#16161e", lineDark: "#292e42",
    barLight: "#d5d6db", lineLight: "#c4c6ce",
    dark: {
      background: "#1a1b26", foreground: "#c0caf5", cursor: "#7aa2f7", cursorAccent: "#1a1b26",
      selectionBackground: "rgba(122, 162, 247, .26)", selectionInactiveBackground: "rgba(122, 162, 247, .13)",
      black: "#15161e", red: "#f7768e", green: "#9ece6a", yellow: "#e0af68", blue: "#7aa2f7", magenta: "#bb9af7", cyan: "#7dcfff", white: "#a9b1d6",
      brightBlack: "#565f89", brightRed: "#ff899d", brightGreen: "#b9f27c", brightYellow: "#ffc777", brightBlue: "#8db0ff", brightMagenta: "#c7a9ff", brightCyan: "#a4daff", brightWhite: "#c0caf5",
    },
    light: {
      background: "#e1e2e7", foreground: "#343b58", cursor: "#2e7de9", cursorAccent: "#e1e2e7",
      selectionBackground: "rgba(46, 125, 233, .20)", selectionInactiveBackground: "rgba(46, 125, 233, .10)",
      black: "#343b58", red: "#d22449", green: "#486e2e", yellow: "#8c6c3e", blue: "#2e7de9", magenta: "#7847bd", cyan: "#007197", white: "#6172b0",
      brightBlack: "#565f89", brightRed: "#f52a65", brightGreen: "#587539", brightYellow: "#b15c00", brightBlue: "#3760bf", brightMagenta: "#9854f1", brightCyan: "#007197", brightWhite: "#8990b3",
    },
  },
  {
    id: "dracula",
    name: "Dracula",
    badge: "Dracula",
    lineHeight: 1.34,
    cursorStyle: "bar",
    minimumContrastRatio: 4.5,
    drawBoldTextInBrightColors: true,
    accentDark: "linear-gradient(90deg, rgba(189, 147, 249, .75) 0%, rgba(255, 121, 198, .6) 50%, rgba(80, 250, 123, .55) 100%)",
    accentLight: "linear-gradient(90deg, rgba(100, 74, 201, .6) 0%, rgba(163, 20, 77, .5) 55%, rgba(20, 113, 10, .5) 100%)",
    barDark: "#21222c", lineDark: "#383b4c",
    barLight: "#efefe8", lineLight: "#dcdcd2",
    dark: {
      background: "#282a36", foreground: "#f8f8f2", cursor: "#ff79c6", cursorAccent: "#282a36",
      selectionBackground: "rgba(189, 147, 249, .28)", selectionInactiveBackground: "rgba(189, 147, 249, .14)",
      black: "#21222c", red: "#ff5555", green: "#50fa7b", yellow: "#f1fa8c", blue: "#bd93f9", magenta: "#ff79c6", cyan: "#8be9fd", white: "#f8f8f2",
      brightBlack: "#6272a4", brightRed: "#ff6e6e", brightGreen: "#69ff94", brightYellow: "#ffffa5", brightBlue: "#d6acff", brightMagenta: "#ff92df", brightCyan: "#a4ffff", brightWhite: "#ffffff",
    },
    light: {
      background: "#f8f8f2", foreground: "#282a36", cursor: "#644ac9", cursorAccent: "#f8f8f2",
      selectionBackground: "rgba(100, 74, 201, .18)", selectionInactiveBackground: "rgba(100, 74, 201, .09)",
      black: "#282a36", red: "#cb3a2a", green: "#14710a", yellow: "#846e15", blue: "#644ac9", magenta: "#a3144d", cyan: "#036a96", white: "#6c6f82",
      brightBlack: "#5c637a", brightRed: "#df4838", brightGreen: "#1d8c12", brightYellow: "#a38313", brightBlue: "#7c61e0", brightMagenta: "#c21d5f", brightCyan: "#0582b8", brightWhite: "#8c90a3",
    },
  },
  {
    id: "onedark",
    name: "One Dark",
    badge: "One Dark",
    lineHeight: 1.32,
    cursorStyle: "bar",
    minimumContrastRatio: 4.5,
    drawBoldTextInBrightColors: true,
    accentDark: "linear-gradient(90deg, rgba(97, 175, 239, .75) 0%, rgba(198, 120, 221, .55) 55%, rgba(152, 195, 121, .55) 100%)",
    accentLight: "linear-gradient(90deg, rgba(64, 120, 242, .6) 0%, rgba(166, 38, 164, .45) 55%, rgba(80, 161, 79, .5) 100%)",
    barDark: "#1c1f24", lineDark: "#2e3440",
    barLight: "#f0f0f1", lineLight: "#dbdbde",
    dark: {
      background: "#21252b", foreground: "#abb2bf", cursor: "#528bff", cursorAccent: "#21252b",
      selectionBackground: "rgba(97, 175, 239, .26)", selectionInactiveBackground: "rgba(97, 175, 239, .13)",
      black: "#282c34", red: "#e06c75", green: "#98c379", yellow: "#e5c07b", blue: "#61afef", magenta: "#c678dd", cyan: "#56b6c2", white: "#dcdfe4",
      brightBlack: "#5c6370", brightRed: "#ea7f88", brightGreen: "#aad28c", brightYellow: "#f0cc8c", brightBlue: "#78bdf5", brightMagenta: "#d48ee8", brightCyan: "#6fc8d3", brightWhite: "#f2f4f8",
    },
    light: {
      background: "#fafafa", foreground: "#383a42", cursor: "#526eff", cursorAccent: "#fafafa",
      selectionBackground: "rgba(64, 120, 242, .18)", selectionInactiveBackground: "rgba(64, 120, 242, .09)",
      black: "#383a42", red: "#e45649", green: "#50a14f", yellow: "#c18401", blue: "#4078f2", magenta: "#a626a4", cyan: "#0184bc", white: "#7c808c",
      brightBlack: "#696c77", brightRed: "#f0685b", brightGreen: "#5fb55e", brightYellow: "#d49408", brightBlue: "#548aff", brightMagenta: "#ba36b8", brightCyan: "#0897d4", brightWhite: "#9ea2ad",
    },
  },
  {
    id: "rihtim",
    name: "Rıhtım Classic",
    badge: "Rıhtım",
    lineHeight: 1.22,
    cursorStyle: "bar",
    minimumContrastRatio: 1,
    drawBoldTextInBrightColors: false,
    accentDark: "none",
    accentLight: "none",
    barDark: "#222b38", lineDark: "#2b3645",
    barLight: "#ffffff", lineLight: "#e3e8ef",
    dark: {
      background: "#1c242f", foreground: "#c8ccd4", cursor: "#a3d65c", cursorAccent: "#1c242f",
      selectionBackground: "rgba(163, 214, 92, .24)", selectionInactiveBackground: "rgba(163, 214, 92, .13)",
      black: "#303947", red: "#e07b83", green: "#8fc49b", yellow: "#d9bf7f", blue: "#82a9e2", magenta: "#b99bd6", cyan: "#7cbfc4", white: "#c8ccd4",
      brightBlack: "#707b8c", brightRed: "#ec949b", brightGreen: "#a6d3b0", brightYellow: "#e5cf98", brightBlue: "#9dbdf0", brightMagenta: "#cbb2e2", brightCyan: "#98d0d4", brightWhite: "#e4e7ec",
    },
    light: {
      background: "#ffffff", foreground: "#2b313b", cursor: "#1a8a4a", cursorAccent: "#ffffff",
      selectionBackground: "rgba(26, 138, 74, .20)", selectionInactiveBackground: "rgba(26, 138, 74, .10)",
      black: "#2b313b", red: "#c4314b", green: "#1d7a3e", yellow: "#8a6100", blue: "#2160c4", magenta: "#8a3fb5", cyan: "#13707c", white: "#8a919c",
      brightBlack: "#6e7581", brightRed: "#d6455e", brightGreen: "#26914c", brightYellow: "#a07400", brightBlue: "#3274db", brightMagenta: "#9c52c7", brightCyan: "#1a8592", brightWhite: "#a3a9b3",
    },
  },
];

const HT_FONT_FAMILY = '"JetBrains Mono", "Cascadia Code", "Fira Code", "Cascadia Mono", Consolas, "SF Mono", Menlo, monospace';

const htPrefs = (() => {
  const d = { shell: "auto", style: "warp", font: 13 };
  let p = d;
  try { p = Object.assign(d, JSON.parse(localStorage.getItem("rihtim.hostTerm") || "{}")); } catch (e) { /* defaults */ }
  // Ctrl+T always opens the terminal inside Rıhtım; the old "external" open mode is dropped. The
  // system's own terminal window is still one click away (↗ in the terminal's header, or Search Everywhere).
  delete p.mode;
  return p;
})();

function saveHtPrefs() {
  try { localStorage.setItem("rihtim.hostTerm", JSON.stringify(htPrefs)); } catch (e) { /* keep for this run */ }
}

const HT = {
  open: false,
  prevView: "service",
  menuOpen: false,
  themeMenuOpen: false,
  shells: [],
  shellsLoaded: false,
  sessions: [],
  active: null,
  seq: 0,
  observer: null,
  lastWorkspace: "",
};

function htThemeSpec(id) {
  const target = id || htPrefs.style || "warp";
  return HT_THEMES.find((t) => t.id === target) || HT_THEMES[0];
}

function htIsLight() {
  return document.documentElement.dataset.theme === "light";
}

function htThemeColors(id) {
  const spec = htThemeSpec(id);
  if (htIsLight()) return spec.light;
  return spec.id === "rihtim" ? lookTerm(spec.dark) : spec.dark; // Rıhtım's own follows its colors
}

function htThemeSwatchHTML(id) {
  const c = htThemeColors(id);
  return `<span class="ht-swatches" aria-hidden="true"><i style="background:${c.background};box-shadow:inset 0 0 0 1px rgba(128,128,128,.35)"></i><i style="background:${c.cyan}"></i><i style="background:${c.green}"></i><i style="background:${c.magenta}"></i></span>`;
}

function htWorkspaceDir() {
  return (typeof state === "object" && state.workspace && (state.workspace.dir || state.workspace.root)) || "";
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
    if (HT.open) {
      htPaintHeader();
      if (!HT.sessions.length) htRenderPage();
    }
    if (typeof state === "object" && state.view === "settings" && typeof PF === "object" && PF.tab === "general" && typeof paintPrefs === "function") {
      paintPrefs();
    }
  } catch (e) { /* keep empty list */ }
  return HT.shells;
}

function htApplyVisuals() {
  const spec = htThemeSpec();
  const light = htIsLight();
  const colors = light ? spec.light : spec.dark;
  const root = document.documentElement;
  root.dataset.termStyle = spec.id;
  root.style.setProperty("--term-bg", colors.background);
  root.style.setProperty("--term-line", light ? spec.lineLight : spec.lineDark);
  root.style.setProperty("--ht-bg", colors.background);
  root.style.setProperty("--ht-bar", light ? spec.barLight : spec.barDark);
  root.style.setProperty("--ht-line", light ? spec.lineLight : spec.lineDark);
  root.style.setProperty("--ht-accent", light ? spec.accentLight : spec.accentDark);

  for (const s of HT.sessions) {
    s.term.options.theme = colors;
    s.term.options.lineHeight = spec.lineHeight;
    s.term.options.cursorStyle = spec.cursorStyle;
    s.term.options.fontSize = htPrefs.font;
    s.term.options.minimumContrastRatio = spec.minimumContrastRatio;
    s.term.options.drawBoldTextInBrightColors = spec.drawBoldTextInBrightColors;
  }
  if (typeof termRetheme === "function") termRetheme();
  htFitActive();
}

function htSetPref(patch) {
  Object.assign(htPrefs, patch);
  htPrefs.font = Math.max(10, Math.min(22, Number(htPrefs.font) || 13));
  if (!HT_THEMES.some((t) => t.id === htPrefs.style)) htPrefs.style = "warp";
  saveHtPrefs();
  htApplyVisuals();
  htSyncSidebar();
  if (HT.open) htPaintHeader();
  if (typeof state === "object" && state.view === "settings" && typeof PF === "object" && PF.tab === "general" && typeof paintPrefs === "function") {
    paintPrefs();
  }
}

function htSyncSidebar() {
  const btn = document.getElementById("hostterm-link");
  const kbd = document.getElementById("hostterm-kbd");
  const dot = document.getElementById("hostterm-dot");
  if (!btn) return;
  const sk = typeof kmShort === "function" ? kmShort("view.terminal") : i18nKeys("Ctrl+T");
  const running = HT.sessions.filter((s) => s.status === "open" || s.status === "connecting").length;
  const active = typeof state === "object" && state.view === "terminal";
  btn.classList.toggle("selected", active);
  btn.title = `${__("Workspace terminal")}${sk ? ` (${sk})` : ""}${running ? ` ${__("· {0} active", running)}` : ""}`;
  if (kbd) kbd.textContent = sk || i18nKeys("Ctrl+T");
  if (dot) {
    dot.classList.toggle("hidden", running === 0);
    dot.title = running === 1 ? __("{0} active terminal session", 1) : __("{0} active terminal sessions", running);
  }
}

function htWorkspaceChanged() {
  const cur = htWorkspaceDir();
  if (cur === HT.lastWorkspace) return;
  HT.lastWorkspace = cur;
  if (HT.open) {
    htPaintHeader();
    if (!HT.sessions.length) htRenderPage();
  }
}

// --- session lifecycle -------------------------------------------------------------------------------

function htCreateSession(dir, shell) {
  const chosenDir = dir || htWorkspaceDir();
  const chosenShell = shell || htPrefs.shell || "auto";
  const matched = HT.shells.find((x) => x.id === chosenShell);
  const spec = htThemeSpec();
  const s = {
    key: ++HT.seq,
    id: null,
    dir: chosenDir,
    shell: chosenShell,
    shellId: matched ? matched.id : chosenShell,
    shellName: matched ? matched.name : (chosenShell === "auto" ? __("Terminal") : chosenShell),
    status: "connecting",
    code: null,
  };
  s.el = document.createElement("div");
  s.el.className = "ht-host";
  s.term = new Terminal({
    theme: htThemeColors(),
    fontFamily: HT_FONT_FAMILY,
    fontSize: htPrefs.font,
    lineHeight: spec.lineHeight,
    letterSpacing: 0,
    cursorBlink: true,
    cursorStyle: spec.cursorStyle,
    cursorWidth: 2,
    scrollback: 10000,
    smoothScrollDuration: 80,
    drawBoldTextInBrightColors: spec.drawBoldTextInBrightColors,
    minimumContrastRatio: spec.minimumContrastRatio,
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
    typeInto(s, data, (id, text) => api().HostTerminalInput(id, text));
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
  htRenderPage();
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
      rows: s.term.rows || 28,
    });
    s.id = info.id;
    s.shellId = info.shellId || s.shellId;
    s.shellName = info.shellName || s.shellName;
    if (info.dir) s.dir = info.dir;
    s.status = "open";
    if (HT.open && HT.active === s.key) s.term.focus();
  } catch (e) {
    s.status = "ended";
    s.term.write(`${__("\r\n\u001b[38;2;255;107;122m✗ {0}\u001b[0m\r\n\u001b[2mPress Enter to try again.\u001b[0m\r\n", String(e).replace(/\n/g, "\r\n"))}`);
  }
  htPaintHeader();
  htSyncSidebar();
}

async function htNewTab(dir, shell) {
  if (!HT.shellsLoaded) await htLoadShells();
  const s = htCreateSession(dir || htWorkspaceDir(), shell || htPrefs.shell || "auto");
  HT.active = s.key;
  HT.menuOpen = false;
  HT.themeMenuOpen = false;
  if (typeof state === "object" && state.view !== "terminal") {
    if (state.view) HT.prevView = state.view;
    state.view = "terminal";
    if (typeof render === "function") render();
  } else {
    htRenderPage();
  }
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
  if (HT.open) htRenderPage();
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
    if (typeof toast === "function") toast(__("Could not open external terminal"), String(e), "error");
  }
}

// --- full-page view switching & render ---------------------------------------------------------------

function htSyncView(isOpen) {
  HT.open = !!isOpen;
  const view = document.getElementById("hostterm");
  if (!view) return;
  view.classList.toggle("hidden", !HT.open);
  if (!HT.open) {
    HT.menuOpen = false;
    HT.themeMenuOpen = false;
    return;
  }
  htRenderPage();
}

function openHostTerminalPage() {
  if (typeof state === "object" && state.view !== "terminal") {
    if (state.view) HT.prevView = state.view;
    state.wsMenuOpen = false;
    state.svcMenuOpen = false;
    state.cfgExportOpen = false;
    state.view = "terminal";
    if (typeof render === "function") render();
  }
  if (!HT.sessions.length) {
    htNewTab(htWorkspaceDir(), htPrefs.shell);
    return;
  }
  const s = htActiveSession();
  if (s) requestAnimationFrame(() => { htFitActive(); s.term.focus(); });
}

function toggleHostTerminal() {
  if (typeof state === "object" && state.view === "terminal") {
    const fallback = state.services && state.services.length ? "service" : "welcome";
    state.view = HT.prevView && HT.prevView !== "terminal" ? HT.prevView : fallback;
    if (typeof render === "function") render();
    return;
  }
  openHostTerminalPage();
}

function htEnsureScaffold() {
  const view = document.getElementById("hostterm");
  if (!view) return null;
  if (!view.querySelector(".ht-header")) {
    view.innerHTML = `<div class="ht-header" id="ht-header"></div>
      <div class="ht-stage" id="ht-stage"></div>`;
  }
  return view;
}

function htEmptyHTML() {
  const curWs = htWorkspaceDir();
  const shells = HT.shells;
  return `<div class="ht-empty">
    <div class="term-empty-icon">${__("&gt;_")}</div>
    <h2>${__("Workspace Terminal")}</h2>
    <p class="dim">${curWs ? `${__("Open a local shell in")} <span class="mono selectable">${esc(curWs)}</span>` : __("Open a local shell on this computer.")} ${__("· Press <kbd class=\"km-key\">{0}</kbd> anytime to toggle back.", esc(typeof kmShort === "function" ? kmShort("view.terminal") || "Ctrl+T" : "Ctrl+T"))}</p>
    <div class="ht-empty-picks">
      ${shells.length
        ? shells.map((sh) => `<button class="btn ${htPrefs.shell === sh.id || (htPrefs.shell === "auto" && sh === shells[0]) ? "primary" : ""}" data-ht-shell="${esc(sh.id)}">${esc(sh.name)}</button>`).join("")
        : `<button class="btn primary" data-ht-new>${__("New terminal")}</button>`}
      <button class="btn" data-ht-ext>${__("External terminal ↗")}</button>
    </div>
  </div>`;
}

function htRenderPage() {
  if (!HT.open) return;
  const view = htEnsureScaffold();
  if (!view) return;
  htApplyVisuals();
  htPaintHeader();
  const stage = document.getElementById("ht-stage");
  if (!stage) return;
  const s = htActiveSession();
  if (!s) {
    stage.innerHTML = htEmptyHTML();
    return;
  }
  if (s.el.parentNode !== stage) {
    stage.innerHTML = "";
    stage.appendChild(s.el);
  }
  if (!s.term.element) s.term.open(s.el);
  requestAnimationFrame(() => {
    htFitActive();
    if (!HT.menuOpen && !HT.themeMenuOpen) s.term.focus();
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
    <button class="ht-x" data-ht-close="${x.key}" title="${__("Close tab (terminates shell)")}">×</button>
  </div>`).join("");

  const needWsBtn = curWs && s && s.dir && !htSameDir(s.dir, curWs);
  const shells = HT.shells;
  const shellItems = shells.map((sh) => `<button class="ht-menu-item" data-ht-shell="${esc(sh.id)}">
    <span>${esc(sh.name)}</span>
    <span class="dim">${htPrefs.shell === sh.id ? "default" : ""}</span>
  </button>`).join("");

  const activeDir = (s && s.dir) || curWs;
  const curTheme = htThemeSpec();
  const themeItems = HT_THEMES.map((t) => `<button class="ht-menu-item ${t.id === curTheme.id ? "on" : ""}" data-ht-pick-theme="${esc(t.id)}">
    <span class="ht-theme-opt">${htThemeSwatchHTML(t.id)}<span>${esc(t.name)}</span></span>
    <span class="dim">${t.id === curTheme.id ? "✓" : t.cursorStyle === "block" ? "block" : ""}</span>
  </button>`).join("");

  header.innerHTML = `<div class="ht-tabs">${tabsHTML}</div>
    <div class="ht-new-group" id="ht-new-group">
      <button class="ht-btn split-l" data-ht-new title="${__("New terminal tab in active workspace (Ctrl+Shift+T)")}">＋</button>
      <button class="ht-btn split-r ${HT.menuOpen ? "active" : ""}" data-ht-menu title="${__("Choose shell for new tab")}">▾</button>
      ${HT.menuOpen ? `<div class="ht-shell-menu">
        <div class="ht-menu-head">${__("New tab in {0}", esc(htDirName(curWs)))}</div>
        ${shellItems || `<div class="ht-menu-item"><span class="dim">${__("Detecting shells…")}</span></div>`}
        <div class="ht-menu-sep"></div>
        <button class="ht-menu-item" data-ht-ext><span>${__("Open in external terminal")}</span><span class="dim">↗</span></button>
      </div>` : ""}
    </div>
    ${needWsBtn ? `<button class="ht-btn ws-new" data-ht-new-ws title="${__("Open a new tab in {0}", esc(curWs))}">＋ ${esc(htDirName(curWs))}</button>` : ""}
    <span class="ht-spacer"></span>
    <div class="ht-controls">
      ${activeDir ? `<button class="ht-cwd" data-reveal="${esc(activeDir)}" title="${__("Reveal workspace folder: {0}", esc(activeDir))}">${typeof IC === "object" && IC.folder ? IC.folder : ""}<span>${esc(htDirName(activeDir))}</span></button>` : ""}
      <div class="ht-theme-wrap" id="ht-theme-wrap">
        <button class="ht-style-pill ${HT.themeMenuOpen ? "open" : ""}" data-ht-theme-menu title="${__("Terminal color theme &amp; cursor style")}">${htThemeSwatchHTML(curTheme.id)}<span>${esc(curTheme.badge)}</span><span class="ht-chev">▾</span></button>
        ${HT.themeMenuOpen ? `<div class="ht-shell-menu right">
          <div class="ht-menu-head">${__("Terminal theme")}</div>
          ${themeItems}
        </div>` : ""}
      </div>
      <span class="ht-sep"></span>
      <button class="ht-btn icon" data-ht-font="-1" title="${__("Smaller font (Ctrl −)")}">A−</button>
      <span class="ht-font-val mono dim" title="${__("Terminal font size")}">${htPrefs.font}</span>
      <button class="ht-btn icon" data-ht-font="1" title="${__("Larger font (Ctrl +)")}">A+</button>
      <button class="ht-btn icon" data-ht-clear title="${__("Clear terminal output")}">⌫</button>
      <button class="ht-btn icon" data-ht-ext title="${__("Open this folder in external system terminal")}">↗</button>
    </div>`;
}

// --- events ------------------------------------------------------------------------------------------

document.addEventListener("mousedown", (ev) => {
  let dirty = false;
  if (HT.menuOpen && !ev.target.closest("#ht-new-group")) { HT.menuOpen = false; dirty = true; }
  if (HT.themeMenuOpen && !ev.target.closest("#ht-theme-wrap")) { HT.themeMenuOpen = false; dirty = true; }
  if (dirty) htPaintHeader();
});

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-hostterm-toggle],[data-ht-tab],[data-ht-close],[data-ht-new],[data-ht-new-ws],[data-ht-menu],[data-ht-shell],[data-ht-ext],[data-ht-theme-menu],[data-ht-pick-theme],[data-ht-font],[data-ht-clear]");
  if (!el) return;
  const d = { ...el.dataset };
  if (d.hosttermToggle !== undefined) return openHostTerminalPage();
  if (d.htClose) { ev.stopPropagation(); return htCloseTab(Number(d.htClose)); }
  if (d.htTab) { HT.active = Number(d.htTab); return htRenderPage(); }
  if (d.htNew !== undefined || d.htNewWs !== undefined) return htNewTab(htWorkspaceDir(), htPrefs.shell);
  if (d.htMenu !== undefined) {
    HT.menuOpen = !HT.menuOpen;
    HT.themeMenuOpen = false;
    if (HT.menuOpen && !HT.shellsLoaded) htLoadShells();
    return htPaintHeader();
  }
  if (d.htThemeMenu !== undefined) {
    HT.themeMenuOpen = !HT.themeMenuOpen;
    HT.menuOpen = false;
    return htPaintHeader();
  }
  if (d.htPickTheme) {
    HT.themeMenuOpen = false;
    htSetPref({ style: d.htPickTheme });
    const s = htActiveSession();
    if (s) s.term.focus();
    return;
  }
  if (d.htShell) {
    HT.menuOpen = false;
    return htNewTab(htWorkspaceDir(), d.htShell);
  }
  if (d.htExt !== undefined) {
    HT.menuOpen = false;
    HT.themeMenuOpen = false;
    htPaintHeader();
    const s = htActiveSession();
    return htOpenExternal((s && s.dir) || htWorkspaceDir(), (s && s.shellId) || htPrefs.shell);
  }
  if (d.htFont) return htSetPref({ font: htPrefs.font + Number(d.htFont) });
  if (d.htClear !== undefined) {
    const s = htActiveSession();
    if (s) { s.term.clear(); s.term.focus(); }
  }
});

// Global Ctrl+T shortcut (capture phase so it works from anywhere outside modals and container xterms).
window.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && (HT.menuOpen || HT.themeMenuOpen)) {
    ev.preventDefault();
    ev.stopPropagation();
    HT.menuOpen = false;
    HT.themeMenuOpen = false;
    htPaintHeader();
    return;
  }
  if (typeof kmIs !== "function" || !kmIs(ev, "view.terminal")) return;
  if (document.querySelector(".modal-back")) return;
  // Let container terminals keep raw Ctrl+T when focused inside a container shell; our own terminal toggles via htKeys / capture.
  if (ev.target && ev.target.closest && ev.target.closest(".term-stage .xterm")) return;
  ev.preventDefault();
  ev.stopImmediatePropagation();
  toggleHostTerminal();
}, true);

document.addEventListener("look:change", () => {
  htApplyVisuals();
  if (HT.open) htPaintHeader();
});

document.addEventListener("keymap:change", () => {
  htSyncSidebar();
  if (HT.open) {
    htPaintHeader();
    if (!HT.sessions.length) htRenderPage();
  }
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
      const why = error ? `${__("error: {0}", error)}` : code >= 0 ? `${__("exited with code {0}", code)}` : __("session ended");
      s.term.write(`${__("\r\n\u001b[2m── {0} · Press Enter to start again ──\u001b[0m\r\n", why)}`);
      htPaintHeader();
      htSyncSidebar();
    });
  }
  window.addEventListener("resize", () => {
    if (HT.open) htFitActive();
  });
});
