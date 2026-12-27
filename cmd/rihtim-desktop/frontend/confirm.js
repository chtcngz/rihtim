// A yes/no question in the app's own dialog, in place of the operating system's message box (which
// on Windows looked out of place, and could open behind the window).
//
//   if (!(await askConfirm("Remove the volume?", "Its data is removed for good."))) return;
//
// opts.ok names the button that says yes (opts.no the other), opts.danger paints it red. Left out, both follow the
// title's first word: "Remove …?" gets a red Remove button, "Turn X on?" a Yes button.
//
// opts.also is a third button, for a way out that is neither: {value, label}. It is the main one then (blue,
// focused), and pressing it gives its value instead of true.
//
// Layout, as every dialog of the app: Cancel on the left, the action on the right (red when it
// deletes or stops something).
//
// Keyboard: Enter presses the focused button, Escape and Tab do what they do in a dialog. A
// dangerous question opens with Cancel focused, so Enter alone deletes nothing. While it is open,
// keys and clicks stop at the dialog: the dialog under it (a container's, say) stays open.

const CONFIRM_VERBS = {
  remove: true, delete: true, uninstall: true, clear: true, discard: true, stop: true, reset: true,
  leave: true, overwrite: true, replace: true,
};

let confirmOpen = null;

function askConfirm(title, message, opts = {}) {
  if (confirmOpen) confirmOpen.done(false);
  const first = String(title).split(/\s+/)[0].toLowerCase();
  const known = Object.prototype.hasOwnProperty.call(CONFIRM_VERBS, first);
  const ok = opts.ok || (known ? first[0].toUpperCase() + first.slice(1) : __("Yes"));
  const danger = opts.danger !== undefined ? opts.danger : known && CONFIRM_VERBS[first];
  const body = String(message || "").split(/\n{2,}/).map((p) => `<p>${esc(p).replace(/\n/g, "<br>")}</p>`).join("");

  return new Promise((resolve) => {
    const back = document.createElement("div");
    back.className = "modal-back cf-back";
    back.innerHTML = `<div class="modal cf-modal" role="alertdialog" aria-modal="true" aria-labelledby="cf-title">
      <h2 id="cf-title">${esc(title)}</h2>
      <div class="confirm-message selectable">${body}</div>
      <div class="row cf-actions"><button class="btn" data-cf="no">${esc(opts.no || __("Cancel"))}</button>
        <span class="spacer" style="flex:1"></span>
        <button class="btn ${danger ? (opts.also ? "danger" : "danger-solid") : "primary"}" data-cf="yes">${esc(ok)}</button>
        ${opts.also ? `<button class="btn primary" data-cf="also">${esc(opts.also.label)}</button>` : ""}</div>
    </div>`;
    const before = document.activeElement;
    const answer = (b) => (b.dataset.cf === "also" ? opts.also.value : b.dataset.cf === "yes");
    const buttons = () => [...back.querySelectorAll("button")];

    const done = (v) => {
      if (confirmOpen !== state) return;
      confirmOpen = null;
      window.removeEventListener("keydown", onKey, true);
      back.remove();
      if (before && before.isConnected && typeof before.focus === "function") before.focus();
      resolve(v);
    };
    const state = { done };

    const onKey = (ev) => {
      // Everything stops here: no shortcut and no dialog underneath sees a key while it is open.
      ev.stopImmediatePropagation();
      if (ev.key === "Escape") { ev.preventDefault(); return done(false); }
      if (ev.key === "Tab") {
        ev.preventDefault();
        const bs = buttons();
        const i = bs.indexOf(document.activeElement);
        bs[(i + (ev.shiftKey ? bs.length - 1 : 1) + bs.length) % bs.length].focus();
        return;
      }
      if (ev.key === "Enter" || ev.key === " ") {
        ev.preventDefault();
        const b = back.contains(document.activeElement) && document.activeElement.closest("[data-cf]");
        return done(b ? answer(b) : false);
      }
      if (ev.key === "ArrowLeft" || ev.key === "ArrowRight") {
        ev.preventDefault();
        const bs = buttons();
        const i = Math.max(0, bs.indexOf(document.activeElement));
        bs[Math.min(bs.length - 1, Math.max(0, i + (ev.key === "ArrowLeft" ? -1 : 1)))].focus();
      }
    };

    for (const type of ["click", "mousedown", "mouseup", "contextmenu"]) {
      back.addEventListener(type, (ev) => {
        ev.stopPropagation();
        if (type !== "click") return;
        if (ev.target === back) return done(false);
        const b = ev.target.closest("[data-cf]");
        if (b) done(answer(b));
      });
    }

    confirmOpen = state;
    // An open <dialog> is above the whole page: the question goes into it, or it would be under it.
    // One that is not seen is a panel left open behind another screen (panels.js).
    const host = [...document.querySelectorAll("dialog[open]")].filter((d) => d.getClientRects().length).pop();
    (host || document.body).appendChild(back);
    // Gone with its dialog, the question is a no: it must not keep the keyboard.
    if (host) host.addEventListener("close", () => done(false), { once: true });
    window.addEventListener("keydown", onKey, true);
    back.querySelector(opts.also ? '[data-cf="also"]' : danger ? '[data-cf="no"]' : '[data-cf="yes"]').focus();
  });
}
