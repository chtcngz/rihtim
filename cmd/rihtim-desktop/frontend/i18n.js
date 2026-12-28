// The interface language: English (the text as written in the code) or Turkish (i18n-tr.js).
// __("English text", a, b…) gives the text in the chosen language, {0}, {1}… replaced by a, b….
// The language is picked in App Settings › General and applies on the next load of the page; until
// then the first run follows the system's language. Names (Docker, Kafka, WSL…) are not translated.
"use strict";

const I18N_LANGS = [["en", "English"], ["tr", "Türkçe"]];

function i18nLang() {
  const v = typeof RIHTIM_SAVED === "object" ? RIHTIM_SAVED.language : ""; // the settings file's (saved.go)
  if (v === "en" || v === "tr") return v;
  const nav = typeof navigator !== "undefined" ? (navigator.languages && navigator.languages[0]) || navigator.language || "" : "";
  return /^tr\b/i.test(nav) ? "tr" : "en";
}

const LANG = i18nLang();

// On a Mac the keys named in a text are written as its keyboard has them: "Save (Ctrl+S)" is "Save (⌘S)".
const I18N_MAC = /Mac|iPhone|iPad/.test((typeof navigator !== "undefined" && (navigator.platform || navigator.userAgent)) || "");
const i18nKeys = (s) => (I18N_MAC ? s.replace(/\bCtrl(?:\+((?:(?:Alt|Shift)\+)*)(?=\S)|(?= [+−0]))/g, (_, more = "") => i18nMods(more) + "⌘").replace(/\b(?:(?:Alt|Shift)\+)+(?=\S)/g, i18nMods) : s);
const i18nMods = (m) => (m.includes("Alt") ? "⌥" : "") + (m.includes("Shift") ? "⇧" : "");

function __(s, ...args) {
  const tr = LANG === "tr" && typeof I18N_TR !== "undefined" ? I18N_TR : null;
  let r = tr && Object.prototype.hasOwnProperty.call(tr, s) ? tr[s] : s;
  r = i18nKeys(r);
  if (args.length) r = r.replace(/\{(\d+)\}/g, (m, i) => (i < args.length ? String(args[i] ?? "") : m));
  return r;
}

// i18nSetLang has the backend keep the choice (for the tray's menu and the system notifications too)
// and loads the page again in it.
function i18nSetLang(lang) {
  i18nTellBackend(lang).then(i18nPageLeaves).finally(() => location.reload());
}

// The logs this page follows end with it (PageLeaves, app.go).
function i18nPageLeaves() {
  return i18nAsk((b) => b.PageLeaves && b.PageLeaves());
}

function i18nTellBackend(lang) {
  return i18nAsk((b) => b.SetLanguage && b.SetLanguage(lang));
}

// A backend that is missing or fails does not keep the page from going on.
function i18nAsk(ask) {
  try {
    const b = window.go && window.go.main && window.go.main.App;
    if (b) return Promise.resolve(ask(b)).catch(() => {});
  } catch (e) { /* the backend keeps its own */ }
  return Promise.resolve();
}

// i18nStatic translates the page's fixed markup (index.html): its text and its titles, placeholders
// and labels, where each is a whole text of the dictionary.
function i18nStatic(root) {
  if ((LANG === "en" && !I18N_MAC) || !root) return;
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

if (typeof module !== "undefined") module.exports = { __, LANG, i18nLang, i18nKeys };
if (typeof globalThis !== "undefined") globalThis.__ = __;
