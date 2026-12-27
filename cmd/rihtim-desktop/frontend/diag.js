// diag.js: what goes wrong in the page, written to Rıhtım's log (diag.go: WindowLog). It is loaded
// before the page's other scripts, so that a fault in any of them is caught. No text a person typed is taken: of a click
// only the button's own mark, of a call only its name, how long it took and its error.
"use strict";

const DIAG = { rows: [], timer: 0, sent: 0, since: 0, left: 0, wrapped: null, over: null, told: "" };
const DIAG_PER_MINUTE = 120;
const DIAG_SLOW = 10000;
// Calls that wait for the person, and the log's own.
const DIAG_WAITS = /^(Choose|Export|Save|Pick|Open|Import|Backup|WindowLog|MakeReport)/;

function diagLog(level, text, more = {}) {
  const now = Date.now();
  if (now - DIAG.since > 60000) {
    if (DIAG.left) DIAG.rows.push({ level: "warn", text: "the page had more to say than it may", detail: String(DIAG.left) });
    DIAG.since = now; DIAG.sent = 0; DIAG.left = 0;
  }
  if (++DIAG.sent > DIAG_PER_MINUTE) { DIAG.left++; return; }
  DIAG.rows.push({ level, text, name: String(more.name || "").slice(0, 200), detail: String(more.detail || "").slice(0, 6000), ms: Math.round(more.ms || 0) });
  if (!DIAG.timer) DIAG.timer = setTimeout(diagSend, 300);
}

function diagSend() {
  DIAG.timer = 0;
  const app = window.go && window.go.main && window.go.main.App;
  if (!app || !app.WindowLog) { DIAG.timer = setTimeout(diagSend, 1000); return; } // not there yet
  const rows = DIAG.rows.splice(0, 100);
  if (rows.length) Promise.resolve(app.WindowLog(rows)).catch(() => {});
  if (DIAG.rows.length) DIAG.timer = setTimeout(diagSend, 300);
}

// diagCalls gives the app's calls, each watched: one that fails or takes long is written by its name.
function diagCalls(app) {
  if (DIAG.over === app) return DIAG.wrapped;
  const made = {};
  DIAG.over = app;
  DIAG.wrapped = new Proxy(app, {
    get(of, name) {
      const fn = of[name];
      if (typeof fn !== "function" || name === "WindowLog") return fn;
      if (made[name] && made[name].of === fn) return made[name];
      made[name] = (...args) => {
        const began = performance.now();
        const out = fn.apply(of, args);
        if (out && typeof out.then === "function") {
          out.then(() => {
            const ms = performance.now() - began;
            if (ms > DIAG_SLOW && !DIAG_WAITS.test(name)) diagLog("info", "slow call", { name, ms });
          }, (e) => {
            DIAG.told = String(e);
            diagLog("warn", "call failed", { name, ms: performance.now() - began, detail: e });
          });
        }
        return out;
      };
      made[name].of = fn;
      return made[name];
    },
  });
  return DIAG.wrapped;
}

// diagMark is a button's own mark, such as data-view=docker: a value that is no plain word (a service,
// a path) is left out.
function diagMark(el) {
  const at = el.closest && el.closest("button, a, [data-view], [data-tab], summary, input, select");
  if (!at) return "";
  const data = Object.entries(at.dataset || {}).slice(0, 4).map(([k, v]) => (/^[a-z-]{1,16}$/.test(v) ? `${k}:${v}` : k));
  return [at.tagName.toLowerCase(), at.id ? "#" + at.id : "", ...data].filter(Boolean).join(" ");
}

window.addEventListener("error", (ev) => {
  if (ev.target && ev.target !== window && ev.target.tagName) return diagLog("error", "a file of the page did not load", { detail: ev.target.src || ev.target.href || ev.target.tagName });
  const e = ev.error;
  diagLog("error", "the page broke", { detail: (e && e.stack) || `${ev.message} ${ev.filename || ""}:${ev.lineno || 0}:${ev.colno || 0}` });
}, true);
window.addEventListener("unhandledrejection", (ev) => {
  const r = ev.reason;
  if (r === undefined || String(r) === DIAG.told) return; // the call's failure is written already
  diagLog("error", "the page broke, waiting", { detail: (r && r.stack) || r });
});
window.addEventListener("click", (ev) => {
  const what = diagMark(ev.target);
  if (what) diagLog("info", "click", { name: what });
}, true);
diagLog("info", "the page opens", { detail: navigator.userAgent });
