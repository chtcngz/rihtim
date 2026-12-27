// Put at the start of a page by Rıhtım (internal/pageprobe) while its Frontend tab collects errors:
// it tells the page's errors and the requests that failed, and changes nothing of what the page does.
(() => {
  const to = document.currentScript && document.currentScript.dataset.to;
  if (!to || window.__rihtim) return;
  Object.defineProperty(window, "__rihtim", { value: true });
  const beacon = navigator.sendBeacon.bind(navigator), now = performance.now.bind(performance);
  // Findings about speed are not errors: they are told by the same way, with kinds of their own.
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
        old.times = Math.max(old.times || 0, r.times || 0);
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

  // Requests that come again: a GET asked twice at once, or five that differ in a value alone, are told
  // once no more came for a second, or after five.
  const bursts = new Map(), files = new Map();
  const again = (method, url, stack) => {
    try {
      if (String(method || "GET").toUpperCase() !== "GET") return;
      const full = String(new URL(url, document.baseURI)), key = address(full).replace(/[0-9a-f]{8}-[0-9a-f-]{27}|[0-9a-f]{16,}|\d+/gi, "#");
      const b = bursts.get(key) || { times: 0, urls: new Set(), url: address(full), stack, start: now() };
      const end = () => {
        bursts.delete(key);
        if (b.times >= (b.urls.size === 1 ? 2 : 5)) tell({ kind: "repeat", method: "GET", url: b.url, times: b.times, distinct: b.urls.size, stack: b.stack });
      };
      b.times++;
      b.urls.add(full);
      bursts.set(key, b);
      clearTimeout(b.timer);
      b.timer = setTimeout(end, Math.min(1000, Math.max(0, b.start + 5000 - now())));
    } catch { /* the page goes on */ }
  };
  // A slow one waits a moment for what the browser measured of it.
  const answered = (method, url, start, stack) => {
    const ms = Math.round(now() - start);
    if (ms < 500) return;
    setTimeout(() => {
      let f;
      try { f = files.get(String(new URL(url, document.baseURI))); } catch { /* no address */ }
      const measured = f && f.requestStart ? f : null; // another server tells its times only if it wants to
      tell({ kind: "slow", method: String(method || "GET").toUpperCase(), url: address(url), ms, stack, size: measured ? measured.encodedBodySize : 0, wait: measured ? Math.round(measured.responseStart - measured.requestStart) : 0,
        text: measured ? (measured.serverTiming || []).filter((t) => t.duration >= 1).slice(0, 5).map((t) => `${t.name} ${Math.round(t.duration)} ms`).join(", ") : "" });
    }, 200);
  };
  const watch = (type, each) => {
    try { new PerformanceObserver((l) => l.getEntries().forEach(each)).observe({ type, buffered: true }); } catch { /* not in this browser */ }
  };
  watch("resource", (e) => {
    if (files.size > 500) files.clear();
    files.set(e.name, e);
  });

  // A picture with at least four times the pixels it is shown with, once it had time to be laid out.
  // The window never hears of an element's load, the document does.
  const pictures = new Set();
  document.addEventListener("load", (ev) => {
    const el = ev.target;
    if (!el || el.tagName !== "IMG") return;
    setTimeout(() => {
      const url = el.currentSrc || el.src, dots = window.devicePixelRatio || 1, w = el.clientWidth, h = el.clientHeight, f = files.get(url), size = f ? f.encodedBodySize : 0;
      if (!w || !h || pictures.has(url) || /\.svg($|\?)|^data:/i.test(url) || el.naturalWidth * el.naturalHeight < 4 * w * h * dots * dots) return;
      if (size ? size < 100e3 : el.naturalWidth * el.naturalHeight < 1e6) return;
      pictures.add(url);
      tell({ kind: "image", url: address(url), size, natural: `${el.naturalWidth}×${el.naturalHeight}`, shown: `${w}×${h}` });
    }, 500);
  }, true);

  // While the page does not react, a profiler (Chromium's, allowed by a header) tells where it was.
  let profiler;
  const profile = () => {
    try {
      profiler = window.Profiler && new window.Profiler({ sampleInterval: 10, maxBufferSize: 6000 });
      if (profiler) profiler.addEventListener("samplebufferfull", profile);
    } catch { profiler = null; }
  };
  profile();
  // The path most samples went through, the innermost function first, written as an error's stack.
  const heaviest = (t, start, end) => {
    const kids = new Map(), add = (parent, id) => {
      const m = kids.get(parent) || kids.set(parent, new Map()).get(parent);
      m.set(id, (m.get(id) || 0) + 1);
    };
    let all = 0;
    for (const s of t.samples) {
      if (s.stackId === undefined || s.timestamp < start || s.timestamp > end) continue;
      all++;
      for (let id = s.stackId; id !== undefined; id = t.stacks[id].parentId) add(t.stacks[id].parentId, id);
    }
    const path = [];
    for (let at; kids.has(at);) {
      const [id, n] = [...kids.get(at)].reduce((a, b) => (b[1] > a[1] ? b : a));
      if (n < all * 0.4) break;
      const f = t.frames[t.stacks[id].frameId], file = t.resources[f.resourceId];
      if (file && f.line) path.unshift(`    at ${f.name || "anonymous"} (${file}:${f.line}:${f.column})`);
      at = id;
    }
    return path.join("\n");
  };
  watch("longtask", async (e) => {
    if (e.duration < 200) return;
    let stack = "";
    const p = profiler;
    if (p) {
      profile();
      try { stack = heaviest(await p.stop(), e.startTime, e.startTime + e.duration); } catch { /* without a place */ }
    }
    tell({ kind: "freeze", ms: Math.round(e.duration), stack });
  });

  // A request that is not answered yet is told of at once: who answers it can be asked what it does
  // meanwhile. At most three times for one, and not for many at once.
  let asked = -1000;
  const pending = (method, url) => {
    const start = now();
    let timer, times = 0;
    const ask = () => {
      try {
        if (new URL(url, document.baseURI).origin === location.origin && now() - asked >= 300) {
          asked = now();
          beacon(to, JSON.stringify({ origin: location.origin, page: location.pathname, reports: [{ kind: "wait", method: String(method || "GET").toUpperCase(), url: address(url), ms: Math.round(now() - start) }] }));
        }
        if (++times < 3) timer = setTimeout(ask, times * 900);
      } catch { /* the page goes on */ }
    };
    timer = setTimeout(ask, 350);
    return () => clearTimeout(timer);
  };

  // What opening the page took, once it is quiet: to put beside the build before.
  let shown = 0, frozen = 0;
  watch("largest-contentful-paint", (e) => { shown = e.startTime; });
  watch("longtask", (e) => { frozen += e.duration - 50; });
  addEventListener("load", () => setTimeout(() => {
    if (document.hidden || !shown) return; // not looked at: its times say nothing
    const page = performance.getEntriesByType("navigation")[0], list = performance.getEntriesByType("resource").filter((e) => !e.name.includes("/__rihtim/"));
    tell({ kind: "visit", visit: { shown: Math.round(shown), load: Math.round(page ? page.loadEventEnd : 0), requests: list.length, size: list.reduce((n, e) => n + e.encodedBodySize, page ? page.encodedBodySize : 0), frozen: Math.round(frozen) } });
  }, 2500));

  const get = window.fetch;
  if (get) window.fetch = function (input, init) {
    const start = now(), stack = new Error().stack;
    const url = input instanceof Request ? input.url : input, method = (init && init.method) || (input instanceof Request ? input.method : "GET");
    again(method, url, stack);
    const done = pending(method, url), answer = get.apply(this, arguments);
    // On the side: the page has the very promise it would have had.
    answer.then((r) => { done(); answered(method, url, start, stack); if (r.status >= 400) failed(method, url, r.status, start, stack); }, (e) => { done(); if (!e || e.name !== "AbortError") failed(method, url, 0, start, stack); });
    return answer;
  };
  const X = XMLHttpRequest.prototype, open = X.open, send = X.send, sent = new WeakMap();
  X.open = function (method, url) {
    sent.set(this, { method, url });
    return open.apply(this, arguments);
  };
  X.send = function () {
    const r = sent.get(this);
    if (r) {
      const start = now(), stack = new Error().stack;
      again(r.method, r.url, stack);
      const done = pending(r.method, r.url);
      this.addEventListener("loadend", done, { once: true });
      this.addEventListener("load", () => { answered(r.method, r.url, start, stack); if (this.status >= 400) failed(r.method, r.url, this.status, start, stack); }, { once: true });
      for (const what of ["error", "timeout"]) this.addEventListener(what, () => failed(r.method, r.url, 0, start, stack), { once: true });
    }
    return send.apply(this, arguments);
  };

  addEventListener("pagehide", flush);
  tell({ kind: "page" });
})();
