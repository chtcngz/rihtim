// Judges a screen's layout from the page itself, no picture is looked at:
//   covered   text or a control that something else lies over (sticky table heads are allowed to)
//   offscreen a control that is outside the window or its box, with nothing to scroll to it
//   cut       a control whose words do not fit it and do not end in an ellipsis
//   raw       undefined, NaN, [object Object], {0} in the text
// Runs inside the page (or a frame): inspect(ignore) with selectors that may cover on purpose.
export function inspect(ignore = []) {
  const out = [], W = innerWidth, H = innerHeight, name = (e) => { const c = String(e.className?.baseVal ?? e.className ?? "").trim().split(/\s+/).slice(0, 2).join("."); const t = (e.innerText || e.title || e.getAttribute?.("aria-label") || e.placeholder || "").trim().replace(/\s+/g, " ").slice(0, 32); return e.tagName.toLowerCase() + (c ? "." + c : "") + (t ? ` "${t}"` : ""); };
  const skip = [".no-such-thing", ...ignore].join(",");
  // what is left of an element after every box around it cuts it; scroll: whether one of them scrolls
  const seen = (e) => { let r = e.getBoundingClientRect(), b = { l: Math.max(0, r.left), t: Math.max(0, r.top), r: Math.min(W, r.right), b: Math.min(H, r.bottom) }, scroll = false; for (let q = e.parentElement; q && q !== document.documentElement; q = q.parentElement) { const s = getComputedStyle(q); if (s.position === "fixed") break; if (/auto|scroll/.test(s.overflowX + s.overflowY)) scroll = true; if (s.overflowX !== "visible" || s.overflowY !== "visible") { const c = q.getBoundingClientRect(); b = { l: Math.max(b.l, c.left), t: Math.max(b.t, c.top), r: Math.min(b.r, c.right), b: Math.min(b.b, c.bottom) }; } } return { r, b, scroll, w: b.r - b.l, h: b.b - b.t }; };
  const modal = [...document.querySelectorAll(".modal-back,.modal-overlay,[role=dialog],dialog:modal")].filter((m) => m.getClientRects().length && getComputedStyle(m).visibility !== "hidden").pop();
  const root = modal || document.body, controls = "button,input,select,textarea,a[href],[role=button],[role=tab]", done = new Set();
  for (const e of root.querySelectorAll("*")) {
    if (!e.getClientRects().length || (e.closest("details:not([open])") && !e.closest("summary")) || e.closest(".xterm,.cm-editor,svg svg," + skip)) continue;
    const s = getComputedStyle(e); if (s.visibility === "hidden" || +s.opacity === 0 || s.pointerEvents === "none") continue;
    const isC = e.matches(controls), text = [...e.childNodes].some((n) => n.nodeType === 3 && n.data.trim()); if (!isC && !text) continue;
    const { r, b, scroll, w, h } = seen(e); if (r.width < 2 || r.height < 2) continue;
    if (w < 3 || h < 3) { if (isC && !e.disabled && (!scroll || e.closest("[class*=toolbar],[role=toolbar]"))) out.push("offscreen: " + name(e)); continue; }
    if (isC && !scroll && (r.right > W + 2 || r.left < -2 || r.bottom > H + 2)) out.push("offscreen: " + name(e));
    if (e.matches("button") && text && e.scrollWidth > e.clientWidth + 3 && s.overflowX !== "visible" && s.textOverflow !== "ellipsis") out.push("cut: " + name(e));
    let box = b; if (text && !isC) { const g = document.createRange(); g.selectNodeContents(e); const t = [...g.getClientRects()].find((q) => q.width > 2 && q.height > 2) || g.getBoundingClientRect(); box = { l: Math.max(b.l, t.left), t: Math.max(b.t, t.top), r: Math.min(b.r, t.right), b: Math.min(b.b, t.bottom) }; if (box.r - box.l < 12 || box.b - box.t < 3) continue; }
    if (isC && !text) box = { l: box.l + (parseFloat(s.paddingLeft) || 0), t: box.t, r: box.r - (parseFloat(s.paddingRight) || 0), b: box.b }; // an input's own icons sit in its padding
    const pts = [[.5, .5], [.04, .5], [.96, .5]].map(([x, y]) => [x === .5 ? box.l + (box.r - box.l) / 2 : x < .5 ? box.l + Math.max((box.r - box.l) * x, Math.min(4, (box.r - box.l) / 3)) : box.r - Math.max((box.r - box.l) * (1 - x), Math.min(4, (box.r - box.l) / 3)), box.t + (box.b - box.t) * y]);
    for (const [x, y] of pts) {
      const top = document.elementFromPoint(x, y); if (!top || top === e || e.contains(top) || top.contains(e)) continue;
      const st = top.closest("thead,th,td"); if (st && (st.tagName === "THEAD" || getComputedStyle(st).position === "sticky" || st.closest("thead"))) continue;
      if (top.parentElement === e.parentElement && s.display === "inline" && getComputedStyle(top).display === "inline") continue; // words of one line
      if (top.closest(".toasts")) continue; // gone by itself in seconds
      if (top.closest(skip) || top.closest("label")?.contains(e)) continue;
      // the thing that covers: the highest box over e that does not hold e
      let c = top; while (c.parentElement && !c.parentElement.contains(e)) c = c.parentElement;
      const cr = c.getBoundingClientRect(); if (cr.width * cr.height > W * H * .4) continue; // a layer over the whole screen, not a control in the way
      const k = "covered: " + name(e) + " by " + name(c), by = name(c).split('"')[0]; if (!done.has(by)) { done.add(by); out.push(k); } break;
    }
  }
  if (document.documentElement.scrollWidth > W + 2) out.push(`the page is ${document.documentElement.scrollWidth} wide in a ${W} window`);
  for (const m of root.innerText.match(/\bundefined\b|\bNaN\b|\[object Object\]|\{\d\}/g) || []) out.push("raw: " + m);
  return [...new Set(out)];
}
/** Where the first visible element of each selector is, for comparing screens with different data. */
export const places = (sels) => Object.fromEntries(sels.map((s) => { const e = [...document.querySelectorAll(s)].find((x) => x.getClientRects().length); if (!e) return [s, null]; const b = e.getBoundingClientRect(); return [s, [Math.round(b.x), Math.round(b.y)]]; }));
