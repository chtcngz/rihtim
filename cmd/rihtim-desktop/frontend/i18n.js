// The interface language: English (the text as written in the code) or Turkish (i18n-tr.js).
// __("English text", a, b…) gives the text in the chosen language, {0}, {1}… replaced by a, b….
// The language is picked in App Settings › General and applies on the next load of the page; until
// then the first run follows the system's language. Names (Docker, Kafka, WSL…) are not translated.
"use strict";

const I18N_KEY = "rihtim.lang";
const I18N_LANGS = [["en", "English"], ["tr", "Türkçe"]];

function i18nLang() {
  try {
    const v = localStorage.getItem(I18N_KEY);
    if (v === "en" || v === "tr") return v;
  } catch (e) { /* no storage: the system's language */ }
  const nav = typeof navigator !== "undefined" ? (navigator.languages && navigator.languages[0]) || navigator.language || "" : "";
  return /^tr\b/i.test(nav) ? "tr" : "en";
}

const LANG = i18nLang();

function __(s, ...args) {
  const tr = LANG === "tr" && typeof I18N_TR !== "undefined" ? I18N_TR : null;
  let r = tr && Object.prototype.hasOwnProperty.call(tr, s) ? tr[s] : s;
  if (args.length) r = r.replace(/\{(\d+)\}/g, (m, i) => (i < args.length ? String(args[i] ?? "") : m));
  return r;
}

// i18nSetLang keeps the choice and loads the page again in it; the backend is told too, for the
// tray's menu and the system notifications.
function i18nSetLang(lang) {
  try { localStorage.setItem(I18N_KEY, lang); } catch (e) { /* this run only */ }
  i18nTellBackend(lang).finally(() => location.reload());
}

function i18nTellBackend(lang) {
  try {
    const b = window.go && window.go.main && window.go.main.App;
    if (b && b.SetLanguage) return Promise.resolve(b.SetLanguage(lang)).catch(() => {});
  } catch (e) { /* the backend keeps its own */ }
  return Promise.resolve();
}

// i18nStatic translates the page's fixed markup (index.html): its text and its titles, placeholders
// and labels, where each is a whole text of the dictionary.
function i18nStatic(root) {
  if (LANG === "en" || !root) return;
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = walk.nextNode(); n; n = walk.nextNode()) {
    const s = n.nodeValue.trim();
    if (s && /[A-Za-z]/.test(s)) {
      const t = __(s);
      if (t !== s) n.nodeValue = n.nodeValue.replace(s, t);
    }
  }
  for (const el of root.querySelectorAll("[title],[placeholder],[aria-label]")) {
    for (const a of ["title", "placeholder", "aria-label"]) {
      const v = el.getAttribute(a);
      if (v) el.setAttribute(a, __(v));
    }
  }
}

if (typeof document !== "undefined" && document.documentElement) document.documentElement.lang = LANG;
if (typeof window !== "undefined" && window.addEventListener) window.addEventListener("DOMContentLoaded", () => i18nTellBackend(LANG));

if (typeof module !== "undefined") module.exports = { __, LANG, i18nLang };
if (typeof globalThis !== "undefined") globalThis.__ = __;
