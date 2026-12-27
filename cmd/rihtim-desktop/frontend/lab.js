// Tools › Workspace Tools: what the open workspace's services use (the map), how a service's
// environments differ, the HTTP API it serves on this machine, chaos tests, and snapshots (snapshots.js). The Go side (lab.go) reads the
// workspace anew on each call; a value of an environment never comes here.
"use strict";

// The user's place, kept when the view is painted again; el is the API explorer as it was left, so
// that a look at another screen does not lose the request being written.
const LAB = { root: "", tab: "map", service: "", el: null };
const LAB_TABS = [["map", __("Dependency Map")], ["env", __("Environments")], ["api", __("API Explorer")], ["chaos", __("Chaos Test")], ["snap", __("Snapshots")]];
const LAB_READS = ["GET", "HEAD", "OPTIONS"];

// The words the Go side compares with (internal/lab/environment.go).
const LAB_WORDS = {
  empty: __("empty"), absent: __("absent"), equal: __("equal"), different: __("different"), "one side only": __("one side only"),
  "possible unresolved variable": __("a variable in it may not be resolved"),
  "expected a TCP/UDP port": __("not a port number"),
  "invalid HTTP URL": __("not a valid HTTP address"),
  "empty host": __("the host name is empty"),
  "loopback inside container": __("inside a container this is the container itself"),
  "host outside known services": __("not a service of this workspace"),
};
const labWord = (s) => LAB_WORDS[s] || s;

const labError = (e) => String((e && e.message) || e).replace(/^(Error: )+/, "");
const labClock = () => new Date().toLocaleTimeString(LANG === "tr" ? "tr-TR" : "en-GB");

// Indents JSON without reading its values: a number keeps every digit it came with.
function labPretty(text) {
  try {
    const v = JSON.parse(text);
    if (v === null || typeof v !== "object") return text;
  } catch (e) { return text; }
  const out = [];
  let depth = 0, opened = false;
  const line = () => out.push("\n" + "  ".repeat(depth));
  for (const [token] of text.matchAll(/"(?:[^"\\]|\\.)*"|[{}\[\],:]|[^\s{}\[\],:"]+/g)) {
    if (token === "}" || token === "]") {
      depth--;
      if (!opened) line();
      opened = false;
      out.push(token);
      continue;
    }
    if (opened) { line(); opened = false; }
    out.push(token);
    if (token === "{" || token === "[") { depth++; opened = true; }
    else if (token === ",") line();
    else if (token === ":") out.push(" ");
  }
  return out.join("");
}

// --- the map -------------------------------------------------------------------------------------

// What fits a box of the map; its title has the whole.
function labFit(text, max) { return text.length > max ? text.slice(0, max - 1).trimEnd() + "…" : text; }

// Columns for those that only use others, those in between and those that are only used. A cycle
// stays in the middle one.
function labTopology(services, selected) {
  const incoming = new Set(services.flatMap((s) => s.Links.map((l) => l.Target)));
  const columns = [[], [], []], points = new Map();
  for (const s of services) columns[s.Links.length ? (incoming.has(s.Name) ? 1 : 0) : 2].push(s);
  const height = Math.max(...columns.map((c) => c.length), 1) * 68 + 34;
  columns.forEach((col, i) => col.forEach((s, j) => points.set(s.Name, { x: 120 + i * 322, y: height * (j + 0.5) / col.length })));
  const edges = [], nodes = [];
  for (const s of services) {
    const { x, y } = points.get(s.Name);
    const related = new Map();
    for (const l of s.Links) if (points.has(l.Target)) related.set(l.Target, (related.get(l.Target) || []).concat(l.Source));
    for (const [dest, sources] of related) {
      const p = points.get(dest), same = x === p.x, sign = x <= p.x ? 1 : -1;
      const a = x + sign * 95, b = p.x + (same ? 95 : -sign * 95), dy = y === p.y && same ? 22 : 0;
      const curve = same ? `M${a} ${y - dy} C${x + 169} ${y - 14 - dy} ${x + 169} ${p.y + 14 + dy} ${b} ${p.y + dy}`
        : `M${a} ${y} C${a + sign * 85} ${y} ${b - sign * 85} ${p.y} ${b} ${p.y}`;
      const near = selected === s.Name || selected === dest;
      edges.push(`<path d="${curve}" class="${near ? "near" : ""}" marker-end="url(#lab-arrow)" ${sources.includes("depends_on") ? "" : 'stroke-dasharray="5 4"'}><title>${esc(s.Name + " → " + dest + " · " + sources.join(", "))}</title></path>`);
    }
    nodes.push(`<g role="button" tabindex="0" aria-pressed="${s.Name === selected}" aria-label="${esc(s.Name)}" data-node="${esc(s.Name)}" transform="translate(${x},${y})"><title>${esc(s.Name)}</title>
      <rect x="-94" y="-23" width="188" height="46" rx="8"/><circle cx="-78" cy="-7" r="4.5"/>
      <text x="-65" y="-3" fill="var(--text)" font-size="13">${esc(labFit(s.Name, 21))}</text>
      <text x="-65" y="14" fill="var(--muted)" font-size="10.5" data-live></text></g>`);
  }
  return `<div class="lab-canvas"><svg viewBox="0 0 885 ${height}"><defs><marker id="lab-arrow" markerWidth="7" markerHeight="7" refX="6" refY="3.5" orient="auto"><path d="M0,0 L7,3.5 L0,7 Z" fill="var(--accent)"/></marker></defs>${edges.join("")}${nodes.join("")}</svg></div>`;
}

// One line per neighbour, with all that points to it.
function labNeighbours(services, selected) {
  const merge = (list) => {
    const map = new Map();
    for (const [name, source] of list) map.set(name, (map.get(name) || []).concat(source));
    return [...map].map(([Name, Sources]) => ({ Name, Sources }));
  };
  const focus = services.find((s) => s.Name === selected);
  return {
    from: merge(services.flatMap((s) => s.Links.filter((l) => l.Target === selected).map((l) => [s.Name, l.Source]))),
    to: merge(((focus && focus.Links) || []).map((l) => [l.Target, l.Source])),
  };
}

// A service's state as the sidebar tells it: the class of its lamp, and the words.
function labWhere(s) {
  if (!s) return { kind: "missing", text: "—" };
  const kind = displayWhere(s);
  return { kind, text: kind === "starting" ? __("Starting") : WHERE[s.where] || s.where };
}

function labNear(services, selected, statuses) {
  const names = new Set(services.map((s) => s.Name)), { from, to } = labNeighbours(services, selected);
  const node = (name) => {
    if (!names.has(name)) return `<span class="tag warnt" title="${__("Not a service of this workspace")}">${esc(name)} · ?</span>`;
    const w = labWhere(statuses.find((s) => s.name === name));
    return `<button class="btn small-btn" data-node="${esc(name)}"><span class="dot mini ${esc(w.kind)}" data-lamp="${esc(name)}" title="${esc(w.text)}"></span>${esc(name)}</button>`;
  };
  const list = (edges) => edges.map((e) => `<li>${node(e.Name)}<small>${e.Sources.map(esc).join(" · ")}</small></li>`).join("") || `<li class="muted">${__("No service")}</li>`;
  return `<div class="lab-near"><div><h3>${__("Used by")}</h3><ul>${list(from)}</ul></div>
    <div><h3>${__("Uses")}</h3><ul>${list(to)}</ul></div></div>`;
}

// Where each service runs and what it uses, on the diagram, while it is on screen.
function labMetrics(box, services, live) {
  const labels = box.querySelectorAll("[data-live]"), lamps = box.querySelectorAll("[data-lamp]");
  const update = () => {
    if (!live()) return;
    const where = new Map(state.services.map((s) => [s.name, labWhere(s)])), none = labWhere();
    services.forEach((s, i) => {
      const w = where.get(s.Name) || none, stat = state.stats && state.stats[s.Name], node = labels[i].parentNode;
      // The lamp tells where it runs, so the line is free for what it uses.
      const next = stat ? "CPU " + stat.cpu + " · RAM " + stat.memory : labFit(w.text, 26);
      if (labels[i].textContent !== next) labels[i].textContent = next;
      if (node.dataset.where !== w.kind) {
        node.dataset.where = w.kind;
        node.querySelector("title").textContent = s.Name + " · " + w.text;
      }
    });
    for (const lamp of lamps) {
      const w = where.get(lamp.dataset.lamp) || none;
      lamp.className = "dot mini " + w.kind;
      lamp.title = w.text;
    }
    setTimeout(update, 2000);
  };
  update();
}

function labMapView({ panel, find, run, say, live, target, svc, services, draw, select }) {
  find(".lab-slot").innerHTML = `<button class="btn" data-observe title="${__("Samples once the TCP connections the selected container has open. Short ones can be missed.")}">${__("Observe connections")}</button>`;
  panel.innerHTML = `${labTopology(services, svc.Name)}
    <div class="lab-row lab-legend"><span><i></i> ${__("declared (depends_on)")}</span><span><i class="dash"></i> ${__("read from the environment, or observed")}</span></div>
    <h2>${esc(svc.Name)}</h2>${labNear(services, svc.Name, state.services)}`;
  find("[data-observe]").onclick = () => run(async () => {
    const rows = (await api().LabObserve(target())) || [];
    if (!live()) return;
    const at = labClock();
    svc.Links = svc.Links.filter((l) => !l.Source.startsWith("TCP · ")).concat(rows.map((o) => ({ Target: o.Target, Source: "TCP · " + o.Port + " · " + at })));
    draw(true)(rows.length ? __("{0}: open connections to other services: {1}", at, rows.length) : __("{0}: no open connection to another service", at));
  });
  const go = (node) => {
    select(services.findIndex((s) => s.Name === node.dataset.node));
    draw(true);
    const g = document.querySelector(`.lab-canvas [data-node="${CSS.escape(node.dataset.node)}"]`);
    if (g) g.focus({ preventScroll: true });
  };
  panel.onclick = (e) => { const b = e.target.closest("[data-node]"); if (b) go(b); };
  panel.onkeydown = (e) => {
    const g = e.target.closest("g[data-node]");
    if (g && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); go(g); }
  };
  labMetrics(panel, services, live);
}

// --- environments --------------------------------------------------------------------------------

function labRows(rows, filter, diff) {
  const shown = rows.filter((v) => v.Key.toLowerCase().includes(filter.toLowerCase()) && (!diff || v.Comparison !== "equal"));
  if (!shown.length) return `<tr><td colspan="4" class="muted">${rows.length ? __("No variable matches.") : __("Nothing to compare.")}</td></tr>`;
  return shown.map((v) => `<tr><td class="mono">${esc(v.Key)}${v.Warning ? `<div class="warn-text">⚠ ${esc(labWord(v.Warning))}</div>` : ""}</td>
    <td class="dim">${esc(labWord(v.Docker))}</td><td class="dim">${esc(labWord(v.IDE))}</td>
    <td>${v.Comparison === "equal" ? `<span class="faint">${esc(labWord(v.Comparison))}</span>` : `<span class="tag warnt">${esc(labWord(v.Comparison))}</span>`}</td></tr>`).join("");
}

function labEnvView({ panel, find, run, live, target, svc, services }) {
  panel.innerHTML = `<p>${__("Values are never shown, only whether they are the same. The warnings are hints.")}</p>
    <div class="lab-row"><label class="lab-pick">${__("Compare the configuration with")} <select data-mode></select></label>
      <input type="search" data-search placeholder="${__("Filter variables")}" aria-label="${__("Filter variables")}">
      <label class="check"><input type="checkbox" data-diff> ${__("Differences only")}</label><small data-count></small></div>
    <table class="grid lab-env"><thead><tr><th>${__("Variable")}</th><th>${__("Configuration")}</th><th data-side></th><th>${__("Result")}</th></tr></thead><tbody></tbody></table>`;
  const mode = find("[data-mode]");
  const add = (to, label, side, kind, other = "") => { const o = new Option(label, kind); o.dataset.side = side; o.dataset.other = other; to.append(o); };
  add(mode, __("IDE"), __("IDE"), "ide");
  add(mode, __("Running container"), __("Container"), "container");
  add(mode, __("Live process report (the app must write it)"), __("Process"), "report");
  const others = document.createElement("optgroup");
  others.label = __("Other services");
  for (const s of services) if (s !== svc) add(others, s.Name, s.Name, "service", s.Name);
  if (others.children.length) mode.append(others);
  let rows = svc.Env;
  const paint = () => {
    find("th[data-side]").textContent = mode.selectedOptions[0].dataset.side;
    find("[data-count]").textContent = __("{0} variables, {1} differ", rows.length, rows.filter((v) => v.Comparison !== "equal").length);
    find("tbody").innerHTML = labRows(rows, find("[data-search]").value, find("[data-diff]").checked);
  };
  mode.onchange = () => run(async () => {
    const kind = mode.value;
    rows = [];
    paint(); // the last answer is not of what is picked now
    const next = kind === "ide" ? svc.Env : await api().LabCompare(target(), kind, mode.selectedOptions[0].dataset.other);
    if (live()) { rows = next || []; paint(); }
  });
  find("[data-search]").oninput = paint;
  find("[data-diff]").onchange = paint;
  paint();
}

// --- the API explorer ----------------------------------------------------------------------------

// The first request to a target asks, as a configured port may belong to another program, unless the
// service's own container is what listens there (own). What changes data asks once for each method.
function labAsks(method, sent, own) { return LAB_READS.includes(method) ? !own && !sent.size : !sent.has(method); }

// Whether the service's container, not another program, answers on that port of this computer.
function labOwnPort(name, port) {
  const s = svc(name), c = s && s.where === "docker" && dockerContainerOf(s);
  return !!c && c.state === "running" && (c.ports || []).some((p) => p.public === port && p.protocol === "tcp");
}

function labURL(port, r) { return (r.HTTPS ? "https" : "http") + "://127.0.0.1:" + port + r.Path; }

// The path with the parameters in their places; those that are headers go to headers.
function labParameters(path, fields, headers) {
  const params = new URLSearchParams();
  for (const { Name, In, Required, Value } of fields) {
    if (!Value && (Required || In === "path")) throw Error(__("Give the parameter {0}", Name));
    if (!Value) continue;
    if (In === "path") {
      if (Value === "." || Value === "..") throw Error(__("Check the request's path"));
      path = path.replaceAll("{" + Name + "}", encodeURIComponent(Value));
    } else if (In === "query") params.append(Name, Value);
    else if (In === "header") headers[Name] = Value;
  }
  if (!/^\/(?!\/)/.test(path) || /[\r\n{}#\\]/.test(path)) throw Error(__("Check the request's path"));
  return path + (params.size ? (path.includes("?") ? "&" : "?") + params.toString() : "");
}

function labHeaders(text) {
  if (!text.trim()) return {};
  let h = null;
  try { h = JSON.parse(text); } catch (e) { /* said below */ }
  if (!h || Array.isArray(h) || typeof h !== "object" || Object.values(h).some((v) => typeof v !== "string")) {
    throw Error(__("Write the headers as a JSON object of texts, such as {0}", '{"Accept":"application/json"}'));
  }
  return h;
}

// The request as a command for a POSIX shell, its token and header values left out.
function labCurl(port, r) {
  const quote = (v) => "'" + v.replaceAll("'", "'\\''") + "'";
  const args = ["curl", "--globoff", "--path-as-is", ...(r.Method === "HEAD" ? ["--head"] : ["-X", r.Method]), quote(labURL(port, r))];
  if (r.Token) args.push("-H", quote("Authorization: Bearer <TOKEN>"));
  for (const k of Object.keys(r.Headers)) args.push("-H", quote(k + ": <VALUE>"));
  if (r.Body) {
    if (!Object.keys(r.Headers).some((k) => k.toLowerCase() === "content-type")) args.push("-H", quote("Content-Type: application/json"));
    args.push("--data-raw", quote(r.Body));
  }
  return args.join(" ");
}

// The request form. Its history is of this form only and holds no query, body, header or token.
function labForm(panel) {
  const q = (s) => panel.querySelector(s);
  const method = q("[data-method]"), path = q("[data-path]"), body = q("[data-bodybox] textarea"), token = q("[data-token]");
  const inputs = q("[data-params]"), schemas = q("[data-schemas]"), history = q("[data-history]"), scheme = q("[data-https]");
  const entries = [];
  let fields = [];
  const sync = () => { q("[data-bodybox]").hidden = LAB_READS.includes(method.value) && !body.value; };
  const clearResponse = () => { jsonInto(q("pre.lab-code"), ""); q("[data-response]").hidden = true; };
  const kinds = { path: __("path"), query: __("query"), header: __("header") };

  // An endpoint of the list, or a path alone. The token stays: it is the target's.
  function choose(op) {
    q("[data-headers]").value = "";
    body.value = "";
    codeRefresh(body);
    clearResponse();
    method.value = op.Method;
    path.value = op.Path;
    const params = [...(op.Parameters || [])];
    const schema = { parameters: [...params] };
    if (op.BodySchema) schema.body = JSON.parse(op.BodySchema);
    schema.responses = Object.fromEntries(Object.entries(op.Responses || {}).filter(([, v]) => v).map(([k, v]) => [k, JSON.parse(v)]));
    schemas.hidden = !params.length && !schema.body && !Object.keys(schema.responses).length;
    jsonInto(schemas.querySelector("pre"), JSON.stringify(schema, null, 2));
    for (const [, name] of op.Path.matchAll(/\{([^}]+)\}/g)) {
      if (!params.some((p) => p.In === "path" && p.Name === name)) params.push({ Name: name, In: "path", Required: true });
    }
    inputs.replaceChildren();
    fields = params.map((p) => {
      const label = document.createElement("label");
      const s = p.Schema || {};
      label.className = "lab-field";
      label.innerHTML = `<span>${esc(p.Name)}${p.Required || p.In === "path" ? " *" : ""} <small>(${esc(kinds[p.In] || p.In)})</small></span>
        <input type="${p.In === "header" ? "password" : "text"}" autocomplete="off" spellcheck="false" placeholder="${esc(Array.isArray(s.enum) ? s.enum.join(" | ") : s.type || "")}">`;
      inputs.append(label);
      return { ...p, input: label.querySelector("input") };
    });
    inputs.hidden = !fields.length;
    sync();
  }
  function request() {
    const Headers = labHeaders(q("[data-headers]").value);
    const Path = labParameters(path.value.trim(), fields.map((p) => ({ ...p, Value: p.input.value })), Headers);
    return { Method: method.value, Path, Body: q("[data-bodybox]").hidden ? "" : body.value, Headers, HTTPS: scheme.checked, Token: token.value.trim() };
  }
  function reset() { token.value = ""; choose({ Method: "GET", Path: "/" }); }
  function record(r, status) {
    const path = r.Path.split("?")[0];
    entries.unshift({ Method: r.Method, Path: path });
    history.add(new Option(status + " · " + r.Method + " " + path), 1);
    if (entries.length > 30) { entries.pop(); history.remove(31); }
    history.selectedIndex = 0;
    history.disabled = false;
  }
  method.onchange = sync;
  q("[data-clear]").onclick = () => { entries.length = 0; history.length = 1; history.disabled = true; reset(); };
  history.onchange = () => {
    const item = entries[history.selectedIndex - 1];
    history.selectedIndex = 0;
    if (item) choose(item);
  };
  sync();
  return { choose, request, reset, clearResponse, record };
}

function labApiView({ panel, find, run, say, live, target, port, draw }) {
  const filter = __("Filter endpoints");
  panel.innerHTML = `<div class="lab-api"><div>
      <div class="lab-row"><button class="btn" data-discover>${__("Find endpoints")}</button>
        <label class="check"><input data-https type="checkbox"> HTTPS</label>
        <input type="search" data-search disabled placeholder="${filter}" aria-label="${filter}"></div>
      <div data-ops></div></div>
    <div><div class="card"><div class="lab-row"><select data-method aria-label="${__("Method")}">${["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"].map((m) => `<option>${m}</option>`).join("")}</select>
        <input type="text" class="mono" data-path value="/" spellcheck="false" autocomplete="off" aria-label="${__("Path")}"><button class="btn primary" data-send>${__("Send")}</button></div>
      <div class="lab-fields" data-params hidden></div>
      <div class="lab-field json-body" data-bodybox><span>${__("Body (JSON)")}</span>${codeEditor({ lang: "json" })}</div>
      <details data-schemas hidden><summary>${__("Request and response schemas")}</summary><pre class="selectable"></pre></details>
      <details><summary>${__("Authorization and headers")}</summary>
        <label class="lab-field"><span>${__("Bearer token (forgotten when the service, port or HTTPS changes)")}</span><input type="password" data-token autocomplete="off"></label>
        <label class="lab-field"><span>${__("Headers (JSON)")}</span><textarea data-headers rows="2" spellcheck="false" placeholder='{"Accept":"application/json"}'></textarea></label></details>
      <div class="lab-row"><select data-history disabled aria-label="${__("History")}"><option>${__("History (paths only)")}</option></select>
        <button class="btn small-btn" data-clear>${__("Clear form and history")}</button><button class="btn small-btn" data-curl>${__("Show as cURL")}</button></div></div>
    <div data-response hidden><h2 data-status></h2><pre class="lab-code selectable"></pre></div></div></div>`;
  const search = find("[data-search]"), ops = find("[data-ops]"), path = find("[data-path]");
  const form = labForm(panel);
  const hint = () => { ops.textContent = __("Find the endpoints, or write a path yourself."); };
  hint();
  const sent = new Set(); // the methods allowed to this target
  port.onchange = () => {
    const value = port.value;
    draw(true);
    const next = document.querySelector(".lab-panel [data-port]");
    next.value = value;
    next.focus();
  };
  find("[data-https]").onchange = () => { sent.clear(); hint(); search.value = ""; search.disabled = true; form.reset(); };
  const respond = (title, text) => {
    find("[data-response]").hidden = false;
    find("[data-status]").innerHTML = title;
    jsonInto(find("pre.lab-code"), text);
  };

  find("[data-discover]").onclick = () => run(async () => {
    const doc = await api().LabDiscover(target(), find("[data-https]").checked);
    const list = doc.Operations || [];
    search.disabled = !list.length;
    search.value = "";
    search.oninput = () => {
      ops.replaceChildren();
      const want = search.value.toLowerCase();
      for (const op of list) {
        if (![op.Method, op.Path, op.Summary].join(" ").toLowerCase().includes(want)) continue;
        const b = document.createElement("button");
        b.className = "lab-op";
        b.setAttribute("aria-pressed", "false");
        b.innerHTML = `<b class="m-${esc(op.Method.toLowerCase())}">${esc(op.Method)}</b><span class="mono">${esc(op.Path)}</span><small>${esc(op.Summary || "")}</small>`;
        b.onclick = () => {
          for (const x of ops.children) x.setAttribute("aria-pressed", String(x === b));
          form.choose(op);
          (find("[data-params] input") || path).focus();
        };
        ops.append(b);
      }
      if (!ops.children.length) ops.textContent = __("No endpoint matches.");
    };
    search.oninput();
    return __("{0} endpoints from {1}", list.length, doc.Path) + (doc.Skipped ? ". " + __("{0} more are written wrongly in the document", doc.Skipped) : "");
  });

  const read = () => { try { return form.request(); } catch (e) { say(labError(e), "error"); return null; } };
  const send = async () => {
    const dest = target(), req = read();
    if (!req) return;
    const own = labOwnPort(dest.Service, dest.Port);
    if (labAsks(req.Method, sent, own)) {
      const text = req.Method + " " + labURL(dest.Port, req) + (own || sent.size ? "" : "\n\n" + __("The port is the one in the settings; another program may be using it."))
        + (LAB_READS.includes(req.Method) ? "" : "\n\n" + __("It may change data. {0} is not asked about again here.", req.Method));
      const yes = await askConfirm(__("Send the request?"), text, { danger: !LAB_READS.includes(req.Method), ok: __("Send") });
      if (!yes || !live()) return;
    }
    sent.add(req.Method);
    run(async () => {
      form.clearResponse();
      const since = Date.now(), res = await api().LabCall(dest, req), took = Date.now() - since;
      const kind = res.Status < 300 ? "on" : res.Status < 400 ? "" : res.Status < 500 ? "warnt" : "bad";
      respond(`${__("Response")} <span class="tag ${kind}">HTTP ${esc(res.Status)}</span> <small>${took} ms</small>`, labPretty(res.Body));
      form.record(req, res.Status);
    });
  };
  find("[data-send]").onclick = send;
  for (const el of [path, find("[data-params]")]) el.onkeydown = (e) => { if (e.key === "Enter") { e.preventDefault(); send(); } };
  find("[data-curl]").onclick = () => {
    const req = read();
    if (req) respond(__("cURL (the token and header values are left out)"), labCurl(target().Port, req));
  };
}

// --- chaos tests ---------------------------------------------------------------------------------

// Who can be the client of svc's test, as the value of the picker, its label and where it runs: anything
// pointed there by hand, a service run in the IDE that names svc in its environment, a container.
function labClients(services, svc) {
  const out = [];
  if (svc.Ports.length) out.push(["", __("Any program, by hand"), ""]);
  for (const s of services) {
    if (s === svc) continue;
    if (svc.Ports.length && s.Links.some((l) => l.Target === svc.Name && l.Source.startsWith("env: "))) out.push(["ide:" + s.Name, s.Name, __("Run in the IDE")]);
  }
  for (const s of services) if (s !== svc && svc.Inner.length) out.push(["docker:" + s.Name, s.Name, __("Inside its container")]);
  return out;
}

function labClientOf(s) { return (s.Client ? (s.Docker ? "docker:" : "ide:") + s.Client : ""); }

// Why the fault cannot be tested, "" when it can (internal/fault: Fault.Valid).
function labFaultProblem(f) {
  const whole = (n, min, max) => Number.isInteger(n) && n >= min && n <= max;
  if (!whole(f.Seconds, 1, 300)) return __("The duration is 1 to 300 seconds.");
  if (f.Disconnect) return "";
  if (!whole(f.DelayMS, 0, 10000)) return __("The delay is 0 to 10000 ms.");
  if (!whole(f.KiB, 0, 1048576)) return __("The bandwidth is 0 to 1048576 KiB/s.");
  return f.DelayMS || f.KiB ? "" : __("Give a delay or a bandwidth, or choose Cut off.");
}

const LAB_SCENARIOS = "rihtim.chaos";
function labScenarios() {
  try {
    const list = JSON.parse(localStorage.getItem(LAB_SCENARIOS) || "[]");
    return Array.isArray(list) ? list.filter((v) => v && typeof v.name === "string" && !labFaultProblem(v)) : [];
  } catch (e) { return []; }
}

function labSessionView(s) {
  const row = (name, value) => `<dt>${name}</dt><dd><span class="mono selectable">${esc(value)}</span> <button class="btn small-btn" data-pull-copy="${esc(value)}">${__("Copy")}</button></dd>`;
  const how = s.File ? __("Start {0} in the IDE with this env file. Before you close the address, start it again with its usual settings.", esc(s.Client))
    : s.Docker ? __("The address works only inside the container of {0}: point a program there at it. The connections {0} already uses are not touched.", esc(s.Client))
      : __("Point the client at this address. Before you close it, point the client back at the service.");
  return `<div class="note ${s.Until ? "warn" : "info"} lab-session"><div class="lab-row">
      <span class="tag ${s.Until ? "warnt" : "on"}">${s.Until ? __("Test running") : __("No fault: connections pass as usual")}</span><strong data-left></strong>
      ${s.Until ? `<button class="btn danger" data-stop>${__("Stop the test")}</button>` : `<button class="btn" data-close>${__("Close the address")}</button>`}</div>
    <dl>${row(__("Address"), s.Address)}${s.File ? row(__("Env file"), s.File) : ""}<dt>${__("Leads to")}</dt><dd class="mono">${esc(s.Service)} · ${esc(s.Target)}</dd></dl>${how}</div>`;
}

function labChaosView({ panel, find, run, say, live, target, svc, services, draw, select, port }) {
  const clients = labClients(services, svc);
  panel.innerHTML = `<p>${__("Shows how a client bears a slow or lost connection. The test opens an address of its own that leads to the service; only a client that uses it is affected, the service and its settings are not changed. When the time is over, or Rıhtım closes, the fault is gone.")}</p>
    <div data-session></div>
    <div class="lab-line">
      <div class="lab-stop"><h3>${__("Client")}</h3><select data-client aria-label="${__("Client")}"></select></div>
      <div class="lab-stop lab-fault" role="group" aria-label="${__("Fault")}"><h3>${__("Fault")}</h3>
        <div class="lab-switch"><label><input type="radio" name="lab-fault" data-slow checked><span>${__("Slow down")}</span></label><label><input type="radio" name="lab-fault" data-cut><span>${__("Cut off")}</span></label></div>
        <label class="lab-dial"><span>${__("Delay of a new connection")}</span><input type="number" data-delay min="0" max="10000" value="500"><i>ms</i></label>
        <label class="lab-dial"><span>${__("Bandwidth of each connection (0: no limit)")}</span><input type="number" data-kib min="0" max="1048576" value="0"><i>KiB/s</i></label></div>
      <div class="lab-stop"><h3>${__("Service")}</h3><strong>${esc(svc.Name)}</strong>
        <label class="lab-field" data-innerbox><span>${__("Container port")}</span><select data-inner>${svc.Inner.map((p) => `<option>${p}</option>`).join("")}</select></label></div></div>
    <div class="lab-row"><label class="lab-dial"><span>${__("Duration")}</span><input type="number" data-seconds min="1" max="300" value="30"><i>${__("s")}</i></label>
      <button class="btn primary" data-start>${__("Start the test")}</button><small data-why></small></div>
    <details><summary>${__("Saved scenarios")}</summary><div class="lab-row"><select data-saved aria-label="${__("Saved scenarios")}"></select><button class="btn small-btn danger" data-remove>${__("Delete")}</button>
      <input type="text" data-name maxlength="60" placeholder="${__("Scenario name")}" aria-label="${__("Scenario name")}"><button class="btn small-btn" data-save>${__("Save these settings")}</button></div></details>
    <p>${__("For the answers of an HTTP route (errors for a share of the requests), use Traefik Studio: its rule is on the gateway, for everyone who uses the route.")}</p>`;
  const client = find("[data-client]"), inner = find("[data-inner]"), start = find("[data-start]"), cut = find("[data-cut]"), slow = find("[data-slow]");
  const delay = find("[data-delay]"), kib = find("[data-kib]"), seconds = find("[data-seconds]"), line = find(".lab-line");
  for (const [value, label, where] of clients) client.add(new Option(where ? label + " · " + where : label, value));
  const inside = () => client.value.startsWith("docker:");
  const number = (input) => (input.value.trim() === "" ? NaN : Number(input.value));
  const fault = () => ({ Seconds: number(seconds), DelayMS: cut.checked ? 0 : number(delay), KiB: cut.checked ? 0 : number(kib), Disconnect: cut.checked });
  const fill = (f) => { seconds.value = f.Seconds; (f.Disconnect ? cut : slow).checked = true; if (!f.Disconnect) { delay.value = f.DelayMS; kib.value = f.KiB; } };
  let session = {};

  function sync() {
    const open = !!session.Address, on = !!session.Until;
    find("[data-innerbox]").hidden = !inside();
    if (port) { port.closest("label").hidden = inside(); port.disabled = open; }
    find("[data-svc]").disabled = client.disabled = inner.disabled = open;
    cut.disabled = slow.disabled = seconds.disabled = on;
    delay.disabled = kib.disabled = on || cut.checked;
    line.classList.toggle("cut", cut.checked);
    line.classList.toggle("live", on);
    const why = clients.length ? labFaultProblem(fault()) : __("This service has no TCP port. Choose another one.");
    find("[data-why]").textContent = why;
    start.disabled = on || !!why;
    start.textContent = open ? __("Test again") : __("Start the test");
  }

  // The session is Go's: painted when it is another one, or in another state.
  function show(s) {
    if (!live()) return;
    if (s.Address && s.Service !== svc.Name) {
      const i = services.findIndex((x) => x.Name === s.Service);
      if (i >= 0) { select(i); draw(true); return; }
    }
    const same = s.Address === session.Address && s.Until === session.Until, first = s.Address && !session.Address;
    session = s;
    if (same) return;
    if (first) {
      client.value = labClientOf(s);
      if (s.Docker) inner.value = String(s.Port); else if (port) port.value = String(s.Port);
      fill(s.Fault);
    }
    find("[data-session]").innerHTML = s.Address ? labSessionView(s) : "";
    const act = (q, fn) => { const b = find(q); if (b) b.onclick = () => run(fn); };
    act("[data-stop]", async () => { show(await api().LabChaosStop()); return __("The test was stopped, connections pass as usual."); });
    act("[data-close]", async () => { await api().LabChaosClose(); show({}); return __("The address is closed."); });
    sync();
  }
  // Go tells how it is: a test ends by itself, and so does an address whose container is gone.
  let asked = 0;
  async function tick() {
    if (!live()) return;
    const left = session.Until ? Date.parse(session.Until) - Date.now() : 0, box = find("[data-left]");
    if (box) box.textContent = left > 0 ? __("{0} s left", Math.ceil(left / 1000)) : "";
    if (session.Address && (session.Until && left <= 0 || Date.now() - asked > 3000)) {
      asked = Date.now();
      try {
        const was = session, now = await api().LabChaos();
        if (session === was && live()) {
          show(now);
          if (was.Until && !now.Until && now.Address) say(__("The test is over, connections pass as usual."));
          else if (!now.Address) say(__("The address closed: a container it needs stopped or changed."));
        }
      } catch (e) { /* asked again */ }
    }
    if (live()) setTimeout(tick, 500);
  }

  panel.oninput = sync;
  panel.onchange = sync;
  start.onclick = () => run(async () => {
    const t = target();
    if (inside()) t.Port = Number(inner.value);
    show(await api().LabChaosStart(t, client.value.replace(/^[a-z]+:/, ""), inside(), fault()));
  });

  const saved = find("[data-saved]"), name = find("[data-name]");
  let list = labScenarios();
  function listSaved(chosen = "") {
    saved.replaceChildren(new Option(list.length ? __("Choose a scenario") : __("None saved yet"), ""), ...list.map((v) => new Option(v.name, v.name)));
    saved.value = chosen;
    saved.disabled = !list.length;
    find("[data-remove]").disabled = !chosen;
  }
  const keep = (next, chosen) => {
    try { localStorage.setItem(LAB_SCENARIOS, JSON.stringify(next)); } catch (e) { say(labError(e), "error"); return; }
    list = next;
    listSaved(chosen);
  };
  saved.onchange = () => {
    const v = list.find((x) => x.name === saved.value);
    find("[data-remove]").disabled = !v;
    if (v && !session.Until) { name.value = v.name; fill(v); sync(); }
  };
  find("[data-save]").onclick = () => {
    const f = fault(), label = name.value.trim(), problem = label ? labFaultProblem(f) : __("Give the scenario a name.");
    if (problem) { say(problem, "error"); return; }
    keep([{ name: label, ...f }, ...list.filter((v) => v.name !== label)].slice(0, 25), label);
    say(__("Scenario saved."));
  };
  find("[data-remove]").onclick = () => keep(list.filter((v) => v.name !== saved.value), "");
  listSaved();
  sync();
  api().LabChaos().then((s) => { show(s); tick(); }, (e) => { if (live()) say(labError(e), "error"); });
}

// --- the screen ----------------------------------------------------------------------------------

function labCurrent(el, root) {
  return el.isConnected && state.view === "tools" && TL.tool === "lab" && !!state.workspace && state.workspace.root === root;
}

async function renderLab(body, fresh) {
  const root = state.workspace && state.workspace.root;
  if (!root) {
    body.innerHTML = `<div class="scroll lab-panel"><div class="note">${__("These tools read a workspace's own files: its services, their links and settings. Make one from a compose project, a running one too: it keeps running.")}</div>
      <button class="btn primary" data-action="new-workspace">${__("＋ New workspace…")}</button></div>`;
    return;
  }
  if (LAB.root !== root) Object.assign(LAB, { root, service: "", el: null });
  if (LAB.el && !fresh) { body.replaceChildren(LAB.el); return; }
  LAB.el = null;
  body.innerHTML = `<div class="scroll lab-panel"><p class="muted"><span class="spinner"></span> ${__("Loading…")}</p></div>`;
  const el = body.firstChild, active = () => labCurrent(el, root);
  // Settings that do not read keep the services away, not the snapshots that can mend them.
  let model, failed = "";
  try { model = await api().LabInspect(root); }
  catch (e) {
    failed = labError(e);
    model = { Project: state.workspace.project || "", Services: [] };
  }
  if (!active()) return;
  const services = model.Services;
  let index = Math.max(0, services.findIndex((s) => s.Name === (LAB.service || state.selected)));

  // keep: the same tab painted again, so the scroll positions stay. Gives say().
  function draw(keep) {
    const tab = LAB.tab, svc = services[index];
    const top = keep ? el.scrollTop : 0, canvas = keep && el.querySelector(".lab-canvas"), at = canvas ? [canvas.scrollLeft, canvas.scrollTop] : null;
    el.innerHTML = `<div class="lab-head"><div class="lab-tabs" role="tablist" aria-label="${__("Workspace Tools")}">${LAB_TABS.map(([k, l]) =>
      `<button role="tab" id="lab-tab-${k}" aria-selected="${k === tab}" tabindex="${k === tab ? 0 : -1}" class="${k === tab ? "on" : ""}" data-labtab="${k}">${l}</button>`).join("")}</div>
        <button class="btn small-btn" data-refresh>${__("Refresh")}</button></div>
      <div class="lab-row lab-strip"><strong title="${esc(root)}">${esc(model.Project)}</strong>
        ${svc && tab !== "snap" ? `<label class="lab-pick">${__("Service")} <select data-svc>${services.map((s, i) => `<option value="${i}" ${i === index ? "selected" : ""}>${esc(s.Name)}${s.Enabled ? "" : " · " + __("off")}</option>`).join("")}</select></label>` : ""}
        ${svc && (tab === "api" || tab === "chaos") && svc.Ports.length ? `<label class="lab-pick">${__("Port on this machine")} <select data-port>${svc.Ports.map((p) => `<option value="${p}">127.0.0.1:${p}</option>`).join("")}</select></label>` : ""}
        <span class="lab-slot"></span></div>
      <div class="lab-message note" role="status" hidden></div>
      <section role="tabpanel" aria-labelledby="lab-tab-${tab}"></section>`;
    const find = (q) => el.querySelector(q);
    const panel = find("section"), msg = find(".lab-message"), port = find("[data-port]");
    const live = () => active() && panel.isConnected;
    LAB.el = tab === "api" ? el : null;
    el.scrollTop = top;

    function say(text, kind = "info") {
      msg.hidden = !text;
      msg.className = "lab-message note " + kind;
      msg.setAttribute("role", kind === "error" ? "alert" : "status");
      msg.textContent = text || "";
    }
    let busy = false;
    // One at a time; fn gives what to say at its end.
    async function run(fn) {
      if (busy || !live()) return;
      busy = true;
      panel.inert = true;
      say("");
      const wait = setTimeout(() => { say(" "); msg.innerHTML = `<span class="spinner"></span> ${__("Working…")}`; }, 300);
      let text = "", kind = "info";
      try { text = await fn(); } catch (e) { text = labError(e); kind = "error"; }
      clearTimeout(wait);
      busy = false;
      panel.inert = false;
      if (panel.isConnected || LAB.el === el) say(text, kind);
    }

    find("[data-refresh]").onclick = () => renderLab(body, true);
    const pick = (k) => { LAB.tab = k; draw(); find(`[data-labtab="${k}"]`).focus(); };
    for (const b of el.querySelectorAll("[data-labtab]")) b.onclick = () => pick(b.dataset.labtab);
    find(".lab-tabs").onkeydown = (e) => {
      const n = LAB_TABS.length, i = LAB_TABS.findIndex(([k]) => k === tab);
      const to = { ArrowRight: (i + 1) % n, ArrowLeft: (i + n - 1) % n, Home: 0, End: n - 1 }[e.key];
      if (to !== undefined) { e.preventDefault(); pick(LAB_TABS[to][0]); }
    };
    if (tab === "snap") { snapView({ panel, run, live, root }); return say; }
    if (failed) { panel.innerHTML = `<div class="note error" role="alert">${esc(failed)}</div>`; return say; }
    if (!svc) { panel.innerHTML = `<p class="muted">${__("This workspace has no services.")}</p>`; return say; }
    const select = (i) => { index = i; LAB.service = services[i].Name; };
    find("[data-svc]").onchange = (e) => { select(Number(e.target.value)); draw(true); find("[data-svc]").focus(); };
    if (tab === "api" && !port) {
      panel.innerHTML = `<p class="muted">${__("This service has no TCP port on this machine. Choose another one.")}</p>`;
      return say;
    }
    const target = () => ({ Root: root, Service: svc.Name, Port: Number((port && port.value) || 0) });
    ({ map: labMapView, env: labEnvView, api: labApiView, chaos: labChaosView })[tab]({ panel, find, run, say, live, target, svc, services, draw, select, port });
    const box = find(".lab-canvas");
    if (at && box) [box.scrollLeft, box.scrollTop] = at;
    return say;
  }
  draw();
}
