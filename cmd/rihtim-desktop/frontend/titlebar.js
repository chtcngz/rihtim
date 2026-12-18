// titlebar.js — the window's own title bar, as in IntelliJ IDEA. On Windows and Linux the window has
// no system frame (main.go: Frameless), so this row carries the workspace switcher (left), the stack's
// run widget (right) and the minimize / maximize / close buttons. On macOS the system keeps its traffic
// lights at the row's left (TitleBarHidden) and the row hides its own buttons.
// Dragging the bare row moves the window (wails reads --wails-draggable, style.css).
(function () {
  const rt = () => window.runtime || {};
  const root = document.documentElement;

  // A first guess from the browser, so macOS shows no Windows buttons while the runtime answers.
  if (/Mac/i.test(navigator.platform || navigator.userAgent)) root.dataset.os = "darwin";
  if (rt().Environment) rt().Environment().then((e) => { if (e && e.platform) root.dataset.os = e.platform; }).catch(() => {});

  async function syncMax() {
    if (!rt().WindowIsMaximised) return;
    try {
      const max = await rt().WindowIsMaximised();
      root.classList.toggle("win-max", !!max);
      const b = document.getElementById("tb-max");
      if (b) { b.title = max ? __("Restore") : __("Maximize"); b.setAttribute("aria-label", b.title); }
    } catch (e) { /* not in the app */ }
  }

  function toggleMax() {
    if (rt().WindowToggleMaximise) rt().WindowToggleMaximise();
    setTimeout(syncMax, 120);
  }

  document.addEventListener("click", (ev) => {
    const b = ev.target.closest(".tb-win-btn");
    if (!b) return;
    if (b.id === "tb-min" && rt().WindowMinimise) rt().WindowMinimise();
    if (b.id === "tb-max") toggleMax();
    // Quit goes through OnBeforeClose: with the tray on, the window only hides (tray.go).
    if (b.id === "tb-close" && rt().Quit) rt().Quit();
  });

  // A double click on the bare row maximizes or restores, as on a system title bar.
  document.addEventListener("dblclick", (ev) => {
    const bar = ev.target.closest("#titlebar");
    if (!bar || root.dataset.os === "darwin") return;
    if (ev.target.closest(".tb-nodrag, button")) return;
    toggleMax();
  });

  window.addEventListener("resize", () => { clearTimeout(syncMax.t); syncMax.t = setTimeout(syncMax, 80); });
  syncMax();
})();
