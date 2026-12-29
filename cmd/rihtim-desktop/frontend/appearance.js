// Appearance: the theme (dark, light or the system's) and the text size, this machine's choice. The
// script is in <head>: they are applied before the page is painted, with no flash of the other theme.
// The sidebar's ◐ button opens the menu; Ctrl + / − / 0 change the text size (not in a terminal,
// which has its own; in a code editor Ctrl + / − fold). The code editors and the logs have sizes of their
// own over it (Settings › Appearance; Ctrl + mouse wheel in an editor too, with a badge that takes it back).
"use strict";

// The text sizes, px: each with its editors' [font, line height] (whole pixels: the caret's line is
// placed by the line height, editor.js).
const LOOK_SIZES = { 12: [12, 19], 13: [13, 21], 14: [14, 23], 15: [15, 24], 16: [16, 26] };
const LOOK_DEFAULT = 13;

// The editors' own zoom (Ctrl + mouse wheel in an editor, as in a browser): px over the text size's
// editor font, within ED_ZOOM_MIN..ED_ZOOM_MAX px of font.
const ED_ZOOM_MIN = 8, ED_ZOOM_MAX = 32;
// The logs' own size: px over the text size, within these px of font; a line is 1.6 times it.
const LOG_MIN = 9, LOG_MAX = 24;

// The dark theme's colors (palettes.css; "" is style.css's own): name, and its editor's, accent and text
// colors for the picture on its button. The Go side has the same names (saved.go).
const LOOK_PALETTES = [
  ["", "Rıhtım", "#1c242f", "#a3d65c", "#cfd8e2"],
  ["iskele", "İskele", "#26211d", "#5ec4ba", "#d6cfc7"],
  ["yosun", "Yosun", "#202823", "#8ea8f5", "#ccd6cf"],
  ["aksam-sisi", "Akşam Sisi", "#24202e", "#5ccfe6", "#d3cede"],
  ["derin-su", "Derin Su", "#1d2930", "#eb8ea4", "#cbd8dd"],
  ["dalgakiran", "Dalgakıran", "#252527", "#6fa8ff", "#d4d4d2"],
];

const look = (() => {
  const kept = typeof RIHTIM_SAVED === "object" ? RIHTIM_SAVED : {}; // the settings file's (saved.go)
  return { theme: kept.theme || "dark", palette: kept.palette || "", size: kept.textSize || LOOK_DEFAULT, edZoom: kept.editorZoom || 0, logZoom: kept.logZoom || 0 };
})();
const lookSystem = window.matchMedia ? window.matchMedia("(prefers-color-scheme: light)") : null;

function lookIsDark() {
  return look.theme !== "light" && !(look.theme === "system" && lookSystem && lookSystem.matches);
}

// lookEdMetrics: the editors' [font, line height] now, px, their zoom in: the line keeps the text
// size's proportion, in whole pixels (the caret's line is placed by it).
function lookEdMetrics() {
  const [font, line] = LOOK_SIZES[look.size] || LOOK_SIZES[LOOK_DEFAULT];
  const z = Math.max(ED_ZOOM_MIN, Math.min(ED_ZOOM_MAX, font + (Number(look.edZoom) || 0)));
  return z === font ? [font, line] : [z, Math.round((z * line) / font)];
}

// The editors' line height now, px.
function lookEdLine() {
  return lookEdMetrics()[1];
}

// The logs' font now, px.
function lookLogSize() {
  return Math.max(LOG_MIN, Math.min(LOG_MAX, look.size + (Number(look.logZoom) || 0)));
}

function lookLogApply() {
  const root = document.documentElement, font = lookLogSize();
  root.style.setProperty("--log-font", font + "px");
  root.style.setProperty("--log-line", Math.round(font * 1.6) + "px");
}

// lookLogZoom changes the logs' size by step px (0: back to the default), kept as the editors' zoom is.
function lookLogZoom(step) {
  const to = step === 0 ? look.size : Math.max(LOG_MIN, Math.min(LOG_MAX, lookLogSize() + step));
  if (to === lookLogSize()) return;
  look.logZoom = to - look.size;
  lookKeepSize();
  lookLogApply();
}

// lookEdZoomApply puts the editors' zoom on the page: their font, and the reset badge's label (shown
// while it is not the default).
function lookEdZoomApply() {
  const root = document.documentElement;
  const base = (LOOK_SIZES[look.size] || LOOK_SIZES[LOOK_DEFAULT])[0];
  const [edFont, edLine] = lookEdMetrics();
  root.style.setProperty("--ed-font", edFont + "px");
  root.style.setProperty("--ed-line", edLine + "px");
  if (edFont === base) {
    delete root.dataset.edZoomed;
    root.style.removeProperty("--ed-zoom-label");
  } else {
    root.dataset.edZoomed = edFont > base ? "in" : "out";
    root.style.setProperty("--ed-zoom-label", `"${Math.round((edFont / base) * 100)}%"`);
  }
}

// lookEdZoom changes the editors' zoom by step px of font (0: back to the default); it is kept for the
// next start. false when it is already at that end.
function lookEdZoom(step) {
  const base = (LOOK_SIZES[look.size] || LOOK_SIZES[LOOK_DEFAULT])[0];
  const cur = lookEdMetrics()[0];
  const to = step === 0 ? base : Math.max(ED_ZOOM_MIN, Math.min(ED_ZOOM_MAX, cur + step));
  if (to === cur) return false;
  document.dispatchEvent(new CustomEvent("edzoom:before"));
  look.edZoom = to - base;
  lookKeepSize();
  lookEdZoomApply();
  document.dispatchEvent(new CustomEvent("edzoom:change")); // the editors, and datacc's (explorer.js)
  return true;
}

// lookTerm: Rıhtım's own dark terminal colors on the chosen palette's surface.
function lookTerm(colors) {
  const p = LOOK_PALETTES.find(([id]) => id && id === look.palette);
  if (!p) return colors;
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(p[3].slice(i, i + 2), 16));
  return { ...colors, background: p[2], cursorAccent: p[2], foreground: p[4], cursor: p[3], selectionBackground: `rgba(${r}, ${g}, ${b}, .24)`, selectionInactiveBackground: `rgba(${r}, ${g}, ${b}, .13)` };
}

function lookApply() {
  if (!LOOK_SIZES[look.size]) look.size = LOOK_DEFAULT;
  const root = document.documentElement;
  root.dataset.theme = lookIsDark() ? "dark" : "light";
  root.dataset.palette = LOOK_PALETTES.some(([id]) => id === look.palette) ? look.palette : "";
  root.style.setProperty("--fs", String(look.size / LOOK_DEFAULT));
  lookEdZoomApply();
  lookLogApply();
  // The window behind the page: seen while it loads and as it is resized.
  if (window.runtime && window.runtime.WindowSetBackgroundColour) {
    const c = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(getComputedStyle(root).getPropertyValue("--bg").trim());
    if (c) window.runtime.WindowSetBackgroundColour(...c.slice(1).map((x) => parseInt(x, 16)), 255);
  }
  if (typeof termRetheme === "function") termRetheme();
  document.dispatchEvent(new CustomEvent("look:change"));
}
lookApply();
if (lookSystem && lookSystem.addEventListener) lookSystem.addEventListener("change", () => { if (look.theme === "system") lookApply(); });

function lookSet(change) {
  Object.assign(look, change);
  look.size = Math.max(12, Math.min(16, look.size));
  lookKeepSize();
  lookApply();
  lookTellWindow();
  paintLookMenu();
}

// lookKeepSize has the Go side keep the text size and the editors' zoom for the next start. One call at a
// time, then the latest: the wheel changes the zoom faster than calls end, and they may end out of order.
let lookKeeping = false, lookKeepAgain = false;
function lookKeepSize() {
  const app = window.go && window.go.main && window.go.main.App;
  if (!app || !app.SetTextSize) return;
  if (lookKeeping) { lookKeepAgain = true; return; }
  lookKeeping = true;
  app.SetTextSize(look.size, Number(look.edZoom) || 0, Number(look.logZoom) || 0).catch(() => {}).finally(() => {
    lookKeeping = false;
    if (lookKeepAgain) { lookKeepAgain = false; lookKeepSize(); }
  });
}

// The window's own parts (Windows' title bar) follow the theme: the Go side keeps it for the next start.
function lookTellWindow() {
  if (window.go && window.go.main && window.go.main.App && window.go.main.App.SetAppearance) {
    window.go.main.App.SetAppearance(look.theme).catch(() => {});
    if (window.go.main.App.SetPalette) window.go.main.App.SetPalette(look.palette).catch(() => {});
  }
}

// --- the menu -----------------------------------------------------------------------------------------

function lookMenuHTML() {
  const seg = (attr, opts, on) => `<div class="seg">${opts.map(([v, t, tip]) => `<button class="${on === v ? "on" : ""}" ${attr}="${v}"${tip ? ` title="${tip}"` : ""}>${t}</button>`).join("")}</div>`;
  return `<div class="look-row"><span>${__("Theme")}</span>${seg("data-look-theme", [["dark", __("Dark")], ["light", __("Light")], ["system", __("System"), __("As the computer's: light by day, dark by night if it changes")]], look.theme)}</div>
    <div class="look-row"><span>${__("Text size")}</span><div class="seg">
      <button data-look-size="-1" ${look.size <= 12 ? "disabled" : ""} title="${__("Smaller (Ctrl −)")}">A−</button>
      <button data-look-size="0" class="${look.size === LOOK_DEFAULT ? "on" : ""}" title="${__("The default (Ctrl 0)")}">${look.size}px</button>
      <button data-look-size="1" ${look.size >= 16 ? "disabled" : ""} title="${__("Larger (Ctrl +)")}">A+</button></div></div>
    <div class="look-hint">${__("Ctrl + / − / 0 change the text size anywhere; a terminal's has its own.")}</div>`;
}

// lookPalettesHTML: a button for each of the dark theme's colors. A click on one also leaves the light theme.
function lookPalettesHTML() {
  return `<div class="pal-list">${LOOK_PALETTES.map(([id, name, back, accent, text]) => `<button class="pal${look.palette === id && lookIsDark() ? " on" : ""}" data-look-palette="${id}" aria-pressed="${look.palette === id && lookIsDark()}">
    <svg viewBox="0 0 64 36" aria-hidden="true"><rect width="64" height="36" rx="5" fill="${back}"/><path d="M8 10h14" stroke="${accent}" stroke-width="3" stroke-linecap="round"/><path d="M8 18h40M8 26h28" stroke="${text}" stroke-width="2" stroke-linecap="round" opacity=".75"/></svg><span>${name}</span></button>`).join("")}</div>`;
}

function paintLookMenu() {
  const m = document.getElementById("look-menu");
  if (m && !m.classList.contains("hidden")) m.innerHTML = lookMenuHTML();
  const b = document.getElementById("look-btn");
  if (b) b.classList.toggle("open", !!m && !m.classList.contains("hidden"));
}

function toggleLookMenu(open) {
  const m = document.getElementById("look-menu");
  if (!m) return;
  m.classList.toggle("hidden", !open);
  paintLookMenu();
}

window.addEventListener("DOMContentLoaded", () => {
  lookApply(); // the Wails runtime is there now: the window's background too
  lookTellWindow();
});

document.addEventListener("click", (ev) => {
  const m = document.getElementById("look-menu");
  if (ev.target.closest("#look-btn")) return toggleLookMenu(m && m.classList.contains("hidden"));
  const t = ev.target.closest("[data-look-theme],[data-look-size],[data-look-palette],[data-look-code],[data-look-log]");
  if (t && !t.disabled) {
    if (t.dataset.lookPalette !== undefined) return lookSet({ palette: t.dataset.lookPalette, ...(lookIsDark() ? {} : { theme: "dark" }) });
    if (t.dataset.lookTheme) return lookSet({ theme: t.dataset.lookTheme });
    if (t.dataset.lookCode || t.dataset.lookLog) {
      if (t.dataset.lookCode) lookEdZoom(Number(t.dataset.lookCode));
      else lookLogZoom(Number(t.dataset.lookLog));
      return typeof paintPrefs === "function" && t.closest(".pf-cards") ? paintPrefs() : undefined;
    }
    const step = Number(t.dataset.lookSize);
    return lookSet({ size: step === 0 ? LOOK_DEFAULT : look.size + step });
  }
  if (m && !m.classList.contains("hidden") && !ev.target.closest("#look-menu")) toggleLookMenu(false);
});

window.addEventListener("keydown", (ev) => {
  const m = document.getElementById("look-menu");
  if (ev.key === "Escape" && m && !m.classList.contains("hidden")) { ev.stopPropagation(); return toggleLookMenu(false); }
  if (ev.target && ev.target.closest && ev.target.closest(".xterm")) return;
  // The keys are the keymap's (keymap.js, Settings › Keymap).
  const step = kmIs(ev, "view.bigger") ? 1 : kmIs(ev, "view.smaller") ? -1 : kmIs(ev, "view.reset") ? 0 : null;
  if (step === null) return;
  // In a code editor an editor's key goes first: Ctrl − / + fold and unfold there (editor.js), as in IntelliJ.
  if (step !== 0 && ev.target.closest(".code-editor textarea.code-input") && kmFind(ev, "editor.")) return;
  ev.preventDefault();
  // In a zoomed code editor (Ctrl + wheel), Ctrl 0 takes the zoom back first, as a browser does.
  if (step === 0 && ev.target.closest(".code-editor") && document.documentElement.dataset.edZoomed) return lookEdZoom(0);
  lookSet({ size: step === 0 ? LOOK_DEFAULT : look.size + step });
}, true);
