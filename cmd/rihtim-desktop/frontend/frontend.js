// The Frontend tab: what goes wrong and what is slow in a service's web page while it is open in the
// browser, each thing once, with the line of the source it comes from (internal/browser, internal/pageprobe).

// apps: by service, what is known of it: { key, app, view, error, starting }.
const FE = { root: "", apps: {}, timer: 0, open: {}, pane: "errors" };

function feOf(name) {
  const root = (state.workspace && state.workspace.root) || "";
  if (FE.root !== root) Object.assign(FE, { root, apps: {}, open: {} });
  return FE.apps[name] || (FE.apps[name] = { key: null, app: null, view: null, error: "", starting: false });
}

const feKey = (s) => [s.where, s.container && s.container.id, s.container && s.container.state].join(" ");

// frontendTab tells whether the service has the tab; as springTab.
function frontendTab(s) {
  if (!s || s.generated || !state.workspace) return false;
  const a = feOf(s.name), key = feKey(s);
  if (a.key !== key) {
    const other = a.key !== null;
    a.key = key;
    feAsk(s.name, a, other);
  }
  return !!(a.app && a.app.page);
}

async function feAsk(name, a, other) {
  const root = FE.root, key = a.key;
  let app;
  try {
    if (other) await api().FrontendRebuilt(root, name);
    app = await api().FrontendApp(root, name);
  } catch { app = null; }
  if (FE.root !== root || a.key !== key) return;
  if (app) a.app = app;
  if (state.view !== "service" || state.selected !== name) return;
  refreshService();
  if (state.tab === "frontend") feLook(name);
}

const feShown = (name) => state.view === "service" && state.selected === name && state.tab === "frontend";

async function feLook(name, fn = "FrontendSeen", ...args) {
  const a = feOf(name), root = FE.root;
  try {
    const v = await api()[fn](root, name, ...args);
    if (FE.root !== root) return;
    a.view = v;
    a.error = "";
  } catch (e) {
    if (FE.root !== root) return;
    a.error = String(e);
  }
  fePaint(name);
}

// While it collects and is looked at, it is read again.
function feLater(name) {
  clearTimeout(FE.timer);
  const a = feOf(name);
  if (feShown(name) && a.view && a.view.on && !a.starting) FE.timer = setTimeout(() => document.hidden ? feLater(name) : feShown(name) && feLook(name), 1500);
}

function renderFrontend(body, s) {
  body.innerHTML = `<div class="sp fe scroll"></div>`;
  fePaint(s.name);
  feLook(s.name);
}

function fePaint(name) {
  if (!feShown(name)) return;
  const box = $("#tab-body .fe");
  if (box) morphHTML(box, feHTML(feOf(name)));
  feLater(name);
}

const feTime = (t) => new Date(t).toLocaleTimeString(LANG === "tr" ? "tr-TR" : "en-GB");

// feHint is what an address tells by itself.
function feHint(p) {
  if (p.kind === "http" && !p.status) {
    const host = /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/|$)/.test(p.url);
    if (host) return __("The page calls this address by itself, past the gateway. Nothing answers there, or it does not allow this page.");
    if (/^https?:/.test(p.url)) return __("No answer: the server cannot be reached, or it does not allow this page (CORS).");
    return __("No answer came.");
  }
  return "";
}

const FE_SPEED = ["repeat", "slow", "image", "freeze"];
const feSpeed = (p) => FE_SPEED.includes(p.kind);

// feAdvice is what can be done about something slow.
function feAdvice(p) {
  if (p.kind === "repeat") return p.distinct > 1 ? __("Asked {0} times in a few seconds, for {1} addresses that differ in a value alone. One request that takes all the values would do.", p.times, p.distinct)
    : __("The very same request, {0} times in a few seconds. Ask once and share the answer.", p.times);
  if (p.kind === "image") return __("{0} pixels, shown with {1}{2}. A smaller copy, or srcset, would load faster.", p.natural, p.shown, p.size ? ` (${bytes(p.size)})` : "");
  if (p.kind === "freeze") return p.places.some((x) => x.own) ? __("The page did not react for {0} ms. This function was at work most of that time: do less at once, or move it to a Web Worker.", p.ms)
    : p.places.length ? __("The page did not react for {0} ms, most of it inside a library: often too much is drawn at once.", p.ms) : __("The page did not react for {0} ms.", p.ms);
  const server = p.text ? " " + __("The server says: {0}.", p.text) : "";
  if (!p.wait) return __("The answer took {0} ms.", p.ms) + server;
  return (p.wait * 2 >= p.ms ? __("The server took {0} ms of it. If it asks a database, its service's Performance tab shows the queries.", p.wait)
    : p.size > 500e3 ? __("The answer is {0}: loading it took longer than the server did ({1} ms).", bytes(p.size), p.wait) : __("The server took only {0} ms of it: the request waited in the browser, or the answer came slowly.", p.wait)) + server;
}

const feTitle = (p) => p.kind === "code" ? p.text : p.kind === "freeze" ? __("The page froze") : p.method ? `${p.method} ${p.url}` : p.url;
const feKind = (p) => p.kind === "repeat" ? `${p.times}×` : p.kind === "slow" || p.kind === "freeze" ? `${p.ms} ms` : p.kind === "image" ? __("Big picture") : p.kind === "code" ? __("Code error") : p.kind === "load" ? __("Did not load") : p.status ? String(p.status) : __("No answer");
// 4xx is often how a service says no; the rest is a fault.
const feMild = (p) => feSpeed(p) || p.kind === "http" && p.status >= 400 && p.status < 500;

// feText is a problem to paste elsewhere.
const feText = (p) => [`${feKind(p)}: ${feTitle(p)}`, __("{0} times, last at {1}, on {2}", p.count, feTime(p.last), p.page), feSpeed(p) ? feAdvice(p) : "", ...p.places.map((x) => `    ${x.file}:${x.line}${x.code ? `  ${x.code}` : ""}`), p.stack].filter(Boolean).join("\n");

function feProblem(p) {
  const open = !!FE.open[p.id], places = open ? p.places : p.places.slice(0, 2), hint = feSpeed(p) ? feAdvice(p) : feHint(p);
  const more = p.places.length > 2 || p.stack;
  return `<div class="fe-problem" data-id="${p.id}">
    <div class="fe-top"><span class="fe-kind ${feMild(p) ? "mild" : ""}">${esc(feKind(p))}</span><b class="mono selectable" title="${esc(feTitle(p))}">${esc(feTitle(p))}</b><span class="fe-count" title="${esc(__("First at {0}", feTime(p.first)))}">${p.count > 1 ? `<b>${__("{0} times", p.count)}</b> · ` : ""}${esc(feTime(p.last))}</span></div>
    ${places.map((x) => `<div class="fe-place ${x.own ? "" : "dim"}"><span class="mono selectable">${esc(x.file)}:${x.line}</span>${x.code ? `<code class="selectable" title="${esc(x.code)}">${esc(x.code)}</code>` : ""}</div>`).join("")}
    ${open && p.stack ? `<pre class="fe-stack selectable">${esc(p.stack)}</pre>` : ""}
    ${hint ? `<p>${esc(hint)}</p>` : ""}
    <div class="fe-foot"><span class="dim">${esc(__("On {0}", p.page || "/"))}${p.ms && !feSpeed(p) ? ` · ${p.ms} ms` : ""}</span><span class="spacer"></span>${more ? `<button class="link" data-fe-more="${p.id}">${open ? __("Less") : __("More")}</button>` : ""}<button class="link" data-fe-copy="${p.id}">${__("Copy")}</button></div>
  </div>`;
}

const feWhy = (why) => ({
  stopped: __("The service is not running. Its page's errors can be collected while it runs."),
  ide: __("The service runs in your IDE. Its dev server shows the errors in the page and in its own output; Rıhtım collects them for the copy in Docker."),
  gateway: __("The errors are collected at the gateway, and this workspace's is not Traefik."),
  route: __("The errors are collected at the gateway, and none of its routes leads to this service."),
})[why] || why;

function feHTML(a) {
  const v = a.view;
  if (!a.app || (!v && !a.error)) return loadingNote();
  const error = a.error ? `<div class="note error">${esc(a.error)}</div>` : "";
  const on = !!(v && v.on), why = a.app.why;
  if (!on && why) return `${error}<div class="note">${esc(feWhy(why))}</div>`;
  const page = a.app.url ? `<button class="link mono" data-open="${esc(a.app.url)}">${esc(a.app.url)}</button>` : "";
  const bar = `<div class="fe-bar"><button class="sp-topic" role="switch" aria-checked="${on}" data-fe="${on ? "stop" : "start"}" ${a.starting ? "disabled" : ""}><span class="sp-sw ${on ? "on" : ""}"></span><span><b>${__("Watch the page in the browser")}</b><small>${a.starting ? (on ? __("Ending…") : __("Starting…")) : on ? __("Open the page at its usual address") : __("Neither the project nor its image changes")}</small></span></button>${on ? page : ""}<span class="spacer"></span><span class="sp-meta">${esc(a.app.framework)}</span></div>`;
  if (!on) {
    return `${error}${bar}<div class="sp-empty"><h2>${__("See what goes wrong in the page")}</h2><p>${__("An error in the browser never reaches the service's log. While this is on, Rıhtım lists here what goes wrong in the page and what makes it slow:")}</p>
      <ul><li>${__("Errors and failed requests, each once, with how often it came and the line of your own source.")}</li>
      <li>${__("Requests that come again or take long, pictures far too large, and what the page froze on.")}</li>
      <li>${__("The gateway leads the page through a small helper meanwhile, which adds a script to it.")}</li>
      <li>${__("Nothing is stored, and it ends with Rıhtım.")}</li></ul></div>`;
  }
  let nav = "";
  if (v.problems.length || v.pages) {
    const slow = v.problems.filter(feSpeed).length, n = (x) => (x ? ` <span class="fe-n">${x}</span>` : "");
    nav = `<div class="sp-nav">${[["errors", __("Errors"), v.problems.length - slow], ["speed", __("Performance"), slow]].map(([id, name, x]) => `<button data-fe-pane="${id}" ${FE.pane === id ? 'class="on" aria-current="page"' : ""}>${name}${n(x)}</button>`).join("")}<span class="spacer"></span>${v.problems.length ? `<button class="btn small ghost" data-fe="clear">${__("Clear")}</button>` : ""}</div>`;
  }
  const speed = FE.pane === "speed", list = v.problems.filter((p) => feSpeed(p) === speed), times = list.reduce((n, p) => n + p.count, 0);
  const map = v.noMap ? `<div class="note">${__("The page's scripts have no source map, so the lines are those of the built file. Build with one to see your own: <span class=\"mono\">vite build --sourcemap</span>, or <span class=\"mono\">sourcemap: true</span> in its build settings.")}</div>` : "";
  if (!list.length) return `${error}${bar}${nav}${map}<div class="fe-none">${v.pages ? `<b>${speed ? __("Nothing slow so far") : __("No error so far")}</b><p>${__("The page is open and watched. Use it as you always do.")}</p>` : `<b>${__("Waiting for the page")}</b><p>${__("Open it, or reload it where it is open already. A page that also works offline may need a second reload.")}</p>`}</div>`;
  return `${error}${bar}${nav}${map}<div class="sp-find first"><h3>${speed ? __("{0} findings", list.length) : __("{0} problems", list.length)} <small>${times > list.length ? __("came {0} times", times) : ""}</small></h3></div>${list.map(feProblem).join("")}`;
}

async function feCollect(name, on) {
  const a = feOf(name);
  a.starting = true;
  fePaint(name);
  await feLook(name, "FrontendCollect", on);
  a.starting = false;
  fePaint(name);
}

document.addEventListener("click", async (ev) => {
  const btn = ev.target.closest(".fe button");
  if (!btn) return;
  const d = { ...btn.dataset }, name = state.selected, a = feOf(name);
  if (d.fe === "start" || d.fe === "stop") await feCollect(name, d.fe === "start");
  else if (d.fe === "clear") await feLook(name, "FrontendClear");
  else if (d.fePane) {
    FE.pane = d.fePane;
    fePaint(name);
  } else if (d.feMore) {
    FE.open[d.feMore] = !FE.open[d.feMore];
    fePaint(name);
  } else if (d.feCopy) {
    const p = a.view.problems.find((x) => String(x.id) === d.feCopy);
    if (!p) return;
    await api().CopyText(feText(p));
    toast(__("Copied"));
  }
});
