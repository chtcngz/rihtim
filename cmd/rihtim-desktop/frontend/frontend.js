// The Frontend tab: what goes wrong and what is slow in a service's web page while it is open in the
// browser, each thing once, with the line of the source it comes from (internal/browser, internal/pageprobe).

// apps: by service, what is known of it: { key, app, view, error, starting, checks, checking, checkError }.
const FE = { root: "", apps: {}, timer: 0, open: {}, pane: "errors" };

function feOf(name) {
  const root = (state.workspace && state.workspace.root) || "";
  if (FE.root !== root) Object.assign(FE, { root, apps: {}, open: {} });
  return FE.apps[name] || (FE.apps[name] = { key: null, app: null, view: null, error: "", starting: false, checks: null, checking: false, checkError: "" });
}

const feKey = (s) => [s.where, s.container && s.container.id, s.container && s.container.state].join(" ");

// frontendTab tells whether the service has the tab; as springTab.
function frontendTab(s) {
  if (!s || s.generated || !state.workspace) return false;
  const a = feOf(s.name), key = feKey(s);
  if (a.key !== key) {
    const other = a.key !== null;
    a.key = key;
    a.checks = null; // another container may have another build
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
  const a = feOf(name);
  if (box) morphHTML(box, feHTML(a));
  if (box && a.app && a.view && fePane(a) === "checks" && !a.checks && !a.checking && !a.checkError) feCheck(name);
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
  return (p.wait * 2 >= p.ms ? (p.behind ? __("The server took {0} ms of it.", p.wait) : __("The server took {0} ms of it. If it asks a database, its service's Performance tab shows the queries.", p.wait))
    : p.size > 500e3 ? __("The answer is {0}: loading it took longer than the server did ({1} ms).", bytes(p.size), p.wait) : __("The server took only {0} ms of it: the request waited in the browser, or the answer came slowly.", p.wait)) + server;
}

// feBehind is what the service did meanwhile, in words.
const feBehind = (b) => !b ? "" : b.lock ? __("Meanwhile its query on {0} waited for {1} ms: another transaction ({2}) had what it needed.", b.db, b.ms, b.by || "?") : __("Meanwhile it ran this query on {0}, for {1} ms by then.", b.db, b.ms);

// feChain leads from a request to the service that answers it, and to its query.
function feChain(p) {
  if (!p.service) return "";
  const own = p.service === state.selected;
  if (own) return p.status === 404 ? `<p>${esc(__("The page's own server answered this: no route of the gateway leads this address to another service."))}</p>` : "";
  const slow = p.kind === "slow" || p.kind === "repeat";
  return `<p class="fe-chain">${__("Answered by")} <button class="link" ${slow ? "data-pm-service" : "data-fe-log"}="${esc(p.service)}" title="${esc(slow ? __("Its Performance tab") : __("Its log"))}">${esc(p.service)}</button>${p.behind ? `. ${esc(feBehind(p.behind))}` : ""}</p>${p.behind ? `<pre class="fe-stack selectable">${esc(p.behind.query)}</pre>` : ""}`;
}

const feTitle = (p) => p.kind === "code" ? p.text : p.kind === "freeze" ? "" : p.method ? `${p.method} ${p.url}` : p.url;
const FE_KINDS = { repeat: __("Repeated request"), slow: __("Slow request"), image: __("Big picture"), freeze: __("The page froze"), code: __("Code error"), load: __("Did not load") };
const feKind = (p) => FE_KINDS[p.kind] || (p.status ? String(p.status) : __("No answer"));
// feMeasure is how bad something slow is, in one number.
const feMeasure = (p) => p.kind === "repeat" ? `${p.times}×` : p.kind === "slow" || p.kind === "freeze" ? `${p.ms} ms` : p.kind === "image" && p.size ? bytes(p.size) : "";
// 4xx is often how a service says no; the rest is a fault.
const feMild = (p) => feSpeed(p) || p.kind === "http" && p.status >= 400 && p.status < 500;

// feText is a problem to paste elsewhere.
const feText = (p) => [[[feKind(p), feMeasure(p)].filter(Boolean).join(", "), feTitle(p)].filter(Boolean).join(": "), p.count > 1 ? __("{0} times, last at {1}, on {2}", p.count, feTime(p.last), p.page) : __("At {0}, on {1}", feTime(p.last), p.page), feSpeed(p) ? feAdvice(p) : "", ...p.places.map((x) => `    ${x.file}:${x.line}${x.code ? `  ${x.code}` : ""}`), p.stack, p.service ? __("Answered by") + ` ${p.service}` : "", p.behind ? `${feBehind(p.behind)}\n    ${p.behind.query}` : ""].filter(Boolean).join("\n");

const fePlace = (x) => `<div class="fe-place ${x.own ? "" : "dim"}"><span class="mono selectable">${esc(x.file)}:${x.line}</span>${x.code ? `<code class="selectable" title="${esc(x.code)}">${esc(x.code)}</code>` : ""}</div>`;

function feProblem(p) {
  const open = !!FE.open[p.id], places = open ? p.places : p.places.slice(0, 2), hint = feSpeed(p) ? feAdvice(p) : feHint(p);
  const more = p.places.length > 2 || p.stack;
  // Where the split and the query tell it already, the same is not said a third time.
  const split = feSplit(p), said = split && p.behind && !p.text && p.wait * 2 >= p.ms, title = feTitle(p), measure = feMeasure(p), page = __("On {0}", p.page || "/");
  return `<div class="fe-problem ${p.old ? "old" : ""}" data-id="${p.id}">
    <div class="fe-top"><span class="fe-kind ${feMild(p) ? "mild" : ""}">${esc(feKind(p))}</span>${measure ? `<b class="fe-measure">${esc(measure)}</b>` : ""}<b class="fe-title mono selectable" title="${esc(title)}">${esc(title)}</b>
      <span class="fe-count" title="${esc(__("First at {0}", feTime(p.first)))}">${p.count > 1 ? `<b>${__("{0} times", p.count)}</b> · ` : ""}${p.ms && !feSpeed(p) ? `${p.ms} ms · ` : ""}<span class="fe-page" title="${esc(page)}">${esc(page)}</span> · ${esc(feTime(p.last))}</span>
      ${more ? `<button class="link" data-fe-more="${p.id}">${open ? __("Less") : __("More")}</button>` : ""}<button class="link" data-fe-copy="${p.id}">${__("Copy")}</button></div>
    ${p.old ? `<p><b>${__("Not since the new build")}</b></p>` : ""}${places.map(fePlace).join("")}
    ${open && p.stack ? `<pre class="fe-stack selectable">${esc(p.stack)}</pre>` : ""}
    ${split}${hint && !said ? `<p>${esc(hint)}</p>` : ""}${feChain(p)}
  </div>`;
}

// feSplit is where a slow request's time went: until its answer began, and after.
function feSplit(p) {
  if (p.kind !== "slow" || !p.wait || p.wait > p.ms) return "";
  return `<div class="fe-split"><span class="fe-share" aria-hidden="true"><i style="width:${(100 * p.wait / p.ms).toFixed(1)}%"></i></span>${__("Server {0} ms · network and browser {1} ms", p.wait, p.ms - p.wait)}</div>`;
}

const feWhy = (why) => ({
  stopped: __("The service is not running. Its page's errors can be collected while it runs."),
  ide: __("The service runs in your IDE. Its dev server shows the errors in the page and in its own output; Rıhtım collects them for the copy in Docker."),
  gateway: __("The errors are collected at the gateway, and this workspace's is not Traefik."),
  route: __("The errors are collected at the gateway, and none of its routes leads to this service."),
})[why] || why;

// What can be looked at: checks need no more than a page that answers.
const fePanes = (a) => !a.app.why ? ["errors", "speed", "checks"] : a.app.why === "gateway" || a.app.why === "route" ? ["checks"] : [];
const fePane = (a) => { const l = fePanes(a); return l.includes(FE.pane) ? FE.pane : l[0]; };

function feNav(a) {
  const v = a.view, slow = v.problems ? v.problems.filter(feSpeed).length : 0, all = v.problems ? v.problems.length : 0, pane = fePane(a);
  const names = { errors: [__("Errors"), all - slow], speed: [__("Performance"), slow], checks: [__("Checks"), a.checks ? a.checks.list.filter((x) => !x.ok).length : 0] };
  const button = pane === "checks" ? `<button class="btn small ghost" data-fe="check" ${a.checking ? "disabled" : ""}>${__("Check again")}</button>` : all ? `<button class="btn small ghost" data-fe="clear">${__("Clear")}</button>` : "";
  const ai = pane === "checks" ? a.checks && a.checks.list.some((x) => !x.ok) : all > 0;
  return `<div class="sp-nav">${fePanes(a).map((id) => `<button data-fe-pane="${id}" ${pane === id ? 'class="on" aria-current="page"' : ""}>${names[id][0]}${names[id][1] ? ` <span class="fe-n">${names[id][1]}</span>` : ""}</button>`).join("")}<span class="spacer"></span>${ai ? `<button class="btn small ghost" data-fe="ai">${__("Text for an AI…")}</button>` : ""}${button}</div>`;
}

const FE_CHECKS = {
  env: { good: () => __("The page was built with the container's variables"), bad: () => __("The page does not know these variables"),
    text: (x) => __("{0} is set on the container, but its value is in none of the page's scripts. Such a variable is read while the page is built: give it as a build argument (ARG in the Dockerfile, build.args in the compose file) and build again.", x.names.join(", ")) },
  address: { good: () => __("No address of this computer in the scripts"), bad: () => __("An address of this computer is in the scripts"),
    text: (x) => __("{0}: it works only on the computer the service runs on. Use a path such as /api, which the gateway leads on, or a variable given at build time.", x.names.join(", ")) },
  deep: { good: () => __("An address inside the page opens by itself"), bad: () => __("Reloading an address inside the page gives “not found”"),
    text: (x) => __("The page changes its address without asking the server, and the server does not know {0}. It should answer with index.html there.", x.names[0]), nginx: (root) => `location ${root} { try_files $uri ${root}index.html; }` },
  compress: { good: () => __("The scripts are sent compressed"), bad: () => __("The scripts are sent uncompressed"),
    text: (x) => __("They are {0}, and would be about {1} with gzip.", bytes(x.size), bytes(x.small)), nginx: () => "gzip on;\ngzip_types text/css application/javascript text/javascript application/json image/svg+xml;" },
  cache: { good: () => __("Files that never change are kept by the browser"), bad: () => __("Files that never change are asked for again"),
    text: (x) => __("The name of {0} changes with every build, so the browser could keep it for a year. The server does not say so (Cache-Control).", x.names[0]), nginx: () => 'location ~ "[-.][\\w-]{8,20}\\.(js|css)$" { add_header Cache-Control "public, max-age=31536000, immutable"; }' },
  stale: { good: () => __("A new version is seen at once"), bad: () => __("A new version may not be seen"),
    text: () => __("The server tells the browser to keep the page itself, so it goes on with the old scripts after an update. The page should have Cache-Control: no-cache."), nginx: () => 'add_header Cache-Control "no-cache";' },
};

// feParts is what the scripts are made of, by package.
function feParts(parts) {
  if (!parts || !parts.length) return "";
  const all = parts.reduce((n, x) => n + x.size, 0), most = Math.max(...parts.map((x) => x.size));
  const name = (x) => x.name === "" ? `<b>${__("Your own code")}</b>` : x.name === "?" ? `<span class="dim">${__("The rest")}</span>` : `<span class="mono">${esc(x.name)}</span>`;
  return `<div class="sp-find"><h3>${__("What the scripts are made of")} <small>${__("{0}, before compression", bytes(all))}</small></h3></div><table class="fe-parts">${parts.map((x) => `<tr><td>${name(x)}</td><td><meter min="0" max="${most}" value="${x.size}"></meter></td><td>${bytes(x.size)}</td><td>${Math.round(x.size / all * 100)}%</td></tr>`).join("")}</table>`;
}

function feChecks(a) {
  const c = a.checks;
  if (a.checkError) return `<div class="note error">${esc(a.checkError)}</div>`;
  if (!c) return loadingNote();
  if (c.dev) return `<div class="fe-none"><b>${__("A development server")}</b><p>${__("It serves the sources as they are. The checks are about a page that was built.")}</p></div>`;
  const known = c.list.filter((x) => FE_CHECKS[x.kind]), bad = known.filter((x) => !x.ok), good = known.filter((x) => x.ok);
  return `<div class="sp-find first"><h3>${bad.length ? __("{0} findings", bad.length) : __("Nothing to change")} <small>${__("{0} scripts read", c.scripts)}</small></h3></div>${bad.map((x) => {
    const k = FE_CHECKS[x.kind], fix = x.nginx && k.nginx ? k.nginx(c.root) : "";
    return `<div class="fe-problem" data-check="${x.kind}"><div class="fe-top"><b>${k.bad()}</b></div>${x.places.map(fePlace).join("")}<p class="selectable">${esc(k.text(x))}</p>${fix ? `<p>${__("In nginx's server block:")}</p><pre class="fe-stack selectable">${esc(fix)}</pre>` : ""}</div>`;
  }).join("")}${good.length ? `<ul class="fe-good">${good.map((x) => `<li>${FE_CHECKS[x.kind].good()}</li>`).join("")}</ul>` : ""}${feParts(c.parts)}`;
}

// feCompare is what opening the pages takes, beside the build before.
function feCompare(v) {
  if (!v.visits || !v.visits.length) return "";
  const cols = [["shown", __("Seen after"), (x) => `${x} ms`, 100], ["load", __("Loaded after"), (x) => `${x} ms`, 100], ["requests", __("Requests"), String, 1], ["size", __("Size"), bytes, 10e3], ["frozen", __("Frozen"), (x) => `${x} ms`, 50]];
  const cell = (x, [id, , text, least]) => {
    const now = x.now[id], was = x.before ? x.before[id] : now, d = now - was;
    // Times differ from one opening to the next: a difference is told from a tenth on.
    const told = x.before && Math.abs(d) >= least && Math.abs(d) >= was * 0.1;
    return `<td class="${told ? (d < 0 ? "better" : "worse") : ""}">${esc(text(now))}${told ? ` <small>${esc(__("was {0}", text(was)))}</small>` : ""}</td>`;
  };
  const before = v.visits.some((x) => x.before);
  return `<div class="fe-compare"><table><thead><tr><th>${__("Opening the page")}</th>${cols.map((c) => `<th>${c[1]}</th>`).join("")}</tr></thead><tbody>${v.visits.map((x) => `<tr><td class="mono">${esc(x.page)}</td>${cols.map((c) => cell(x, c)).join("")}</tr>`).join("")}</tbody></table>
    <p>${before ? __("Beside the build before. Open the page a few times: the middle one counts.") : __("Build the service again and open the page: the numbers of both builds stand side by side.")}</p></div>`;
}

// feForAI is the open list as text, before anything is taken out of it.
function feForAI(a) {
  const pane = fePane(a), v = a.view;
  const head = [__("These are findings from a web page ({0}). Find the cause of each in the source, and change as little as possible.", a.app.framework || "JavaScript"), __("Names such as host-1a2b3 or [secret-1a2b3] are stand-ins: the same one always stands for the same thing.")].join("\n");
  const list = pane === "checks" ? a.checks.list.filter((x) => !x.ok && FE_CHECKS[x.kind]).map((x) => [FE_CHECKS[x.kind].bad(), FE_CHECKS[x.kind].text(x), ...x.places.map((p) => `    ${p.file}:${p.line}  ${p.code}`)].join("\n"))
    : v.problems.filter((p) => feSpeed(p) === (pane === "speed") && !p.old).map(feText);
  return [head, ...list.slice(0, 40).map((t, i) => `${i + 1}. ${t}`)].join("\n\n");
}

// feAI shows the text as it will be copied, with nobody's names in it.
async function feAI(name) {
  if (document.querySelector(".fe-ai")) return;
  const raw = feForAI(feOf(name)), before = document.activeElement;
  let words = [];
  try { words = (await api().ReportInfo()).words || []; } catch { /* none kept */ }
  const back = document.createElement("div");
  back.className = "modal-back fe-ai";
  back.innerHTML = `<div class="modal fe-ai-modal" role="dialog" aria-modal="true" aria-labelledby="fe-ai-title">
    <h2 id="fe-ai-title">${__("Text for an AI")}</h2>
    <p class="small dim">${__("Domains, addresses, e-mails, keys and the names Rıhtım knows are replaced by stand-ins. Look through it before you share it: you can change it here. Nothing is sent by Rıhtım.")}</p>
    <label class="field"><span>${__("Leave out these words too, such as your company's or a customer's name")}</span><input type="text" id="fe-ai-words" spellcheck="false" autocomplete="off" value="${esc(words.join(", "))}" placeholder="${__("separated by commas")}"></label>
    <textarea id="fe-ai-text" rows="16" spellcheck="false" aria-label="${__("Text for an AI")}"></textarea>
    <div class="row"><button class="btn" data-ai="close">${__("Close")}</button><span class="spacer" style="flex:1"></span><button class="btn primary" data-ai="copy" disabled>${__("Copy")}</button></div>
  </div>`;
  document.body.appendChild(back);
  const q = (s) => back.querySelector(s), copy = q('[data-ai="copy"]');
  const close = () => { window.removeEventListener("keydown", onKey, true); back.remove(); if (before && before.isConnected) before.focus(); };
  const onKey = (ev) => { if (ev.key === "Escape") { ev.preventDefault(); ev.stopImmediatePropagation(); close(); } };
  // Without the stand-ins there is no text to copy.
  const hide = async () => {
    copy.disabled = true;
    try {
      q("#fe-ai-text").value = await api().FrontendHide(raw, diagWords(q("#fe-ai-words").value));
      copy.disabled = false;
    } catch (e) { q("#fe-ai-text").value = String(e); }
  };
  window.addEventListener("keydown", onKey, true);
  q("#fe-ai-words").addEventListener("change", hide);
  back.addEventListener("click", async (ev) => {
    const b = ev.target.closest("[data-ai]");
    if (ev.target === back || b && b.dataset.ai === "close") return close();
    if (!b) return;
    await api().CopyText(q("#fe-ai-text").value);
    toast(__("Copied"));
    close();
  });
  await hide();
  q("#fe-ai-text").focus();
}

async function feCheck(name) {
  const a = feOf(name), root = FE.root, key = a.key;
  Object.assign(a, { checking: true, checkError: "" });
  fePaint(name);
  let checks = null, error = "";
  try { checks = await api().FrontendCheck(root, name); } catch (e) { error = String(e); }
  a.checking = false;
  if (FE.root !== root) return;
  if (a.key === key) Object.assign(a, { checks, checkError: error });
  fePaint(name);
}

function feHTML(a) {
  const v = a.view;
  if (!a.app || (!v && !a.error)) return loadingNote();
  const error = a.error ? `<div class="note error">${esc(a.error)}</div>` : "";
  const on = !!(v && v.on), why = a.app.why;
  if (!on && why) return `${error}<div class="note">${esc(feWhy(why))}</div>${a.view && fePanes(a).length ? feNav(a) + feChecks(a) : ""}`;
  const page = a.app.url ? `<button class="link" data-open="${esc(a.app.url)}" title="${esc(a.app.url)}">${__("Open the page")} ${IC.external}</button>` : "";
  const bar = `<div class="fe-bar"><button class="sp-topic" role="switch" aria-checked="${on}" data-fe="${on ? "stop" : "start"}" ${a.starting ? "disabled" : ""}><span class="sp-sw ${on ? "on" : ""}"></span><span><b>${__("Watch the page in the browser")}</b><small>${a.starting ? (on ? __("Ending…") : __("Starting…")) : on ? "" : __("Neither the project nor its image changes")}</small></span></button>${on ? page : ""}<span class="spacer"></span><span class="sp-meta">${esc(a.app.framework)}</span></div>`;
  const nav = a.view ? feNav(a) : "";
  if (nav && fePane(a) === "checks") return `${error}${bar}${nav}${feChecks(a)}`;
  if (!on) {
    return `${error}${bar}${nav}<div class="sp-empty"><h2>${__("See what goes wrong in the page")}</h2><p>${__("An error in the browser never reaches the service's log. While this is on, Rıhtım lists here what goes wrong in the page and what makes it slow:")}</p>
      <ul><li>${__("Errors and failed requests, each once, with how often it came and the line of your own source.")}</li>
      <li>${__("Requests that come again or take long, pictures far too large, and what the page froze on.")}</li>
      <li>${__("The gateway leads the page through a small helper meanwhile, which adds a script to it.")}</li>
      <li>${__("Nothing is stored, and it ends with Rıhtım.")}</li></ul></div>`;
  }
  const speed = fePane(a) === "speed", list = v.problems.filter((p) => feSpeed(p) === speed), times = list.reduce((n, p) => n + p.count, 0);
  const map = v.noMap ? `<div class="note">${__("The page's scripts have no source map, so the lines are those of the built file. Build with one to see your own: <span class=\"mono\">vite build --sourcemap</span>, or <span class=\"mono\">sourcemap: true</span> in its build settings.")}</div>` : "";
  const compare = speed ? feCompare(v) : "";
  if (!list.length) return `${error}${bar}${nav}${map}${compare}<div class="fe-none">${v.pages ? `<b>${speed ? __("Nothing slow so far") : __("No error so far")}</b><p>${__("The page is open and watched. Use it as you always do.")}</p>` : `<b>${__("Waiting for the page")}</b><p>${__("Open it, or reload it where it is open already. A page that also works offline may need a second reload.")}</p>`}</div>`;
  return `${error}${bar}${nav}${map}${compare}<div class="sp-find first"><h3>${speed ? __("{0} findings", list.length) : __("{0} problems", list.length)} <small>${times > list.length ? __("came {0} times", times) : ""}</small></h3></div>${list.map(feProblem).join("")}`;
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
  if (d.feLog) {
    if (!await canLeave(false)) return;
    if (state.selected !== d.feLog) { resetService(); state.selected = d.feLog; }
    Object.assign(state, { view: "service", tab: "logs" });
    render();
  } else if (d.fe === "ai") await feAI(name);
  else if (d.fe === "check") await feCheck(name);
  else if (d.fe === "start" || d.fe === "stop") await feCollect(name, d.fe === "start");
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
    // It is often pasted to an AI: without the stand-ins nothing is copied.
    try {
      await api().CopyText(await api().FrontendHide(feText(p), null));
      toast(__("Copied, with stand-ins for names and addresses"));
    } catch (e) { toast(__("Could not do that"), String(e), "error"); }
  }
});
