// Put at the start of a page by Rıhtım (internal/pageprobe) while its Frontend tab collects errors:
// it tells the page's errors and the requests that failed, and changes nothing of what the page does.
(() => {
  const to = document.currentScript && document.currentScript.dataset.to;
  if (!to || window.__rihtim) return;
  Object.defineProperty(window, "__rihtim", { value: true });
  const beacon = navigator.sendBeacon.bind(navigator), now = performance.now.bind(performance);
  // What waits to be told, each thing once with how often it came: an error in a loop is one report.
  const waiting = new Map(), seen = new WeakSet();
  let timer = 0;
  const flush = () => {
    clearTimeout(timer);
    timer = 0;
    const list = [...waiting.values()];
    waiting.clear();
    // A beacon holds 64 KB at most.
    for (let i = 0; i < list.length; i += 8) beacon(to, JSON.stringify({ origin: location.origin, page: location.pathname, reports: list.slice(i, i + 8) }));
  };
  const cut = (s, n) => String(s).slice(0, n);
  const tell = (r) => {
    try {
      r.text = cut(r.text || "", 1000);
      r.stack = cut(r.stack || "", 4000);
      const key = [r.kind, r.text, r.stack, r.method, r.url, r.status].join("\n"), old = waiting.get(key);
      if (old) {
        old.count++;
        old.ms = Math.max(old.ms || 0, r.ms || 0);
      } else if (waiting.size < 64) waiting.set(key, { ...r, count: 1 });
      if (!timer) timer = setTimeout(flush, 400);
    } catch { /* the page goes on */ }
  };
  const words = (v) => {
    if (typeof v === "string") return v;
    try { return v instanceof Error ? `${v.name}: ${v.message}` : typeof v === "object" ? JSON.stringify(v) : String(v); } catch { return Object.prototype.toString.call(v); }
  };
  const error = (kind, e, text, stack) => {
    if (e && typeof e === "object") {
      if (seen.has(e)) return;
      seen.add(e);
    }
    tell({ kind, text: text || words(e), stack: (e && e.stack) || stack });
  };
  // Without its values: they may be tokens.
  const address = (url) => {
    try {
      const u = new URL(url, document.baseURI);
      return cut(/^https?:$/.test(u.protocol) ? u.origin + u.pathname + (u.search ? "?…" : "") : u.protocol, 1000);
    } catch { return cut(url, 1000); }
  };

  addEventListener("error", (ev) => {
    const el = ev.target;
    if (el && el !== window && el.tagName) {
      const url = el.currentSrc || el.src || el.href;
      if (url) tell({ kind: "load", text: el.tagName.toLowerCase(), url: address(url) });
    } else error("error", ev.error, ev.error ? "" : ev.message, `${ev.filename}:${ev.lineno}:${ev.colno}`);
  }, true);
  addEventListener("unhandledrejection", (ev) => error("promise", ev.reason));
  // Frameworks catch an error of the page and write it here.
  const write = console.error;
  console.error = function (...args) {
    try {
      const e = args.find((a) => a instanceof Error);
      error("console", e, e ? "" : args.map(words).join(" "), e ? "" : new Error().stack);
    } catch { /* the page goes on */ }
    return write.apply(this, args);
  };

  const failed = (method, url, status, start, stack) => tell({ kind: "http", method: String(method || "GET").toUpperCase(), url: address(url), status, ms: Math.round(now() - start), stack });
  const get = window.fetch;
  if (get) window.fetch = function (input, init) {
    const start = now(), stack = new Error().stack;
    const url = input instanceof Request ? input.url : input, method = (init && init.method) || (input instanceof Request ? input.method : "GET");
    const answer = get.apply(this, arguments);
    // On the side: the page has the very promise it would have had.
    answer.then((r) => { if (r.status >= 400) failed(method, url, r.status, start, stack); }, (e) => { if (!e || e.name !== "AbortError") failed(method, url, 0, start, stack); });
    return answer;
  };
  const X = XMLHttpRequest.prototype, open = X.open, send = X.send, asked = new WeakMap();
  X.open = function (method, url) {
    asked.set(this, { method, url });
    return open.apply(this, arguments);
  };
  X.send = function () {
    const r = asked.get(this);
    if (r) {
      const start = now(), stack = new Error().stack;
      this.addEventListener("load", () => { if (this.status >= 400) failed(r.method, r.url, this.status, start, stack); }, { once: true });
      for (const what of ["error", "timeout"]) this.addEventListener(what, () => failed(r.method, r.url, 0, start, stack), { once: true });
    }
    return send.apply(this, arguments);
  };

  addEventListener("pagehide", flush);
  tell({ kind: "page" });
})();
