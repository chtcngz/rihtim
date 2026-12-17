// Appearance: the theme (dark, light or the system's) and the text size, this machine's choice. The
// script is in <head>: they are applied before the page is painted, with no flash of the other theme.
// The sidebar's ◐ button opens the menu; Ctrl + / − / 0 change the text size (not in a terminal,
// which has its own; in a code editor Ctrl + / − fold).
"use strict";

// The text sizes, px: each with its editors' [font, line height] (whole pixels: the caret's line is
// placed by the line height, editor.js).
const LOOK_SIZES = { 12: [11, 18], 13: [12, 19], 14: [13, 20], 15: [14, 22], 16: [15, 23] };
const LOOK_DEFAULT = 13;

const look = (() => {
  const d = { theme: "dark", size: LOOK_DEFAULT };
  try { return Object.assign(d, JSON.parse(localStorage.getItem("rihtim.look") || "{}")); } catch (e) { return d; }
})();
const lookSystem = window.matchMedia ? window.matchMedia("(prefers-color-scheme: light)") : null;

function lookIsDark() {
  return look.theme !== "light" && !(look.theme === "system" && lookSystem && lookSystem.matches);
}

// The editors' line height now, px.
function lookEdLine() {
  return (LOOK_SIZES[look.size] || LOOK_SIZES[LOOK_DEFAULT])[1];
}

function lookApply() {
  if (!LOOK_SIZES[look.size]) look.size = LOOK_DEFAULT;
  const root = document.documentElement;
  const [edFont, edLine] = LOOK_SIZES[look.size];
  root.dataset.theme = lookIsDark() ? "dark" : "light";
  root.style.setProperty("--fs", String(look.size / LOOK_DEFAULT));
  root.style.setProperty("--ed-font", edFont + "px");
  root.style.setProperty("--ed-line", edLine + "px");
  // The window behind the page: seen while it loads and as it is resized.
  if (window.runtime && window.runtime.WindowSetBackgroundColour) {
    const c = lookIsDark() ? [15, 17, 21] : [245, 246, 248];
    window.runtime.WindowSetBackgroundColour(c[0], c[1], c[2], 255);
  }
  if (typeof termRetheme === "function") termRetheme();
  document.dispatchEvent(new CustomEvent("look:change"));
}
lookApply();
if (lookSystem && lookSystem.addEventListener) lookSystem.addEventListener("change", () => { if (look.theme === "system") lookApply(); });

function lookSet(change) {
  Object.assign(look, change);
  look.size = Math.max(12, Math.min(16, look.size));
  try { localStorage.setItem("rihtim.look", JSON.stringify(look)); } catch (e) { /* kept for this run only */ }
  lookApply();
  lookTellWindow();
  paintLookMenu();
}

// The window's own parts (Windows' title bar) follow the theme: the Go side keeps it for the next start.
function lookTellWindow() {
  if (window.go && window.go.main && window.go.main.App && window.go.main.App.SetAppearance) {
    window.go.main.App.SetAppearance(look.theme).catch(() => {});
  }
}

// --- the menu -----------------------------------------------------------------------------------------

function lookMenuHTML() {
  const seg = (attr, opts, on) => `<div class="seg">${opts.map(([v, t, tip]) => `<button class="${on === v ? "on" : ""}" ${attr}="${v}"${tip ? ` title="${tip}"` : ""}>${t}</button>`).join("")}</div>`;
  return `<div class="look-row"><span>Theme</span>${seg("data-look-theme", [["dark", "Dark"], ["light", "Light"], ["system", "System", "As the computer's: light by day, dark by night if it changes"]], look.theme)}</div>
    <div class="look-row"><span>Text size</span><div class="seg">
      <button data-look-size="-1" ${look.size <= 12 ? "disabled" : ""} title="Smaller (Ctrl −)">A−</button>
      <button data-look-size="0" class="${look.size === LOOK_DEFAULT ? "on" : ""}" title="The default (Ctrl 0)">${look.size}px</button>
      <button data-look-size="1" ${look.size >= 16 ? "disabled" : ""} title="Larger (Ctrl +)">A+</button></div></div>
    <div class="look-hint">Ctrl + / − / 0 change the text size anywhere; a terminal's has its own.</div>`;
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
  const t = ev.target.closest("[data-look-theme],[data-look-size]");
  if (t && !t.disabled) {
    if (t.dataset.lookTheme) return lookSet({ theme: t.dataset.lookTheme });
    const step = Number(t.dataset.lookSize);
    return lookSet({ size: step === 0 ? LOOK_DEFAULT : look.size + step });
  }
  if (m && !m.classList.contains("hidden") && !ev.target.closest("#look-menu")) toggleLookMenu(false);
});

window.addEventListener("keydown", (ev) => {
  const m = document.getElementById("look-menu");
  if (ev.key === "Escape" && m && !m.classList.contains("hidden")) { ev.stopPropagation(); return toggleLookMenu(false); }
  if (!(ev.ctrlKey || ev.metaKey) || ev.altKey || ev.shiftKey && ev.key !== "+") return;
  if (ev.target && ev.target.closest && ev.target.closest(".xterm")) return;
  const step = ev.key === "=" || ev.key === "+" ? 1 : ev.key === "-" ? -1 : ev.key === "0" ? 0 : null;
  if (step === null) return;
  // In a code editor Ctrl − / + fold and unfold (editor.js), as in IntelliJ.
  if (step !== 0 && ev.target.closest(".code-editor textarea.code-input")) return;
  ev.preventDefault();
  lookSet({ size: step === 0 ? LOOK_DEFAULT : look.size + step });
}, true);
