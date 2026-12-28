// The live task (Activity › Live Tasks): what an operation does, drawn as a sentence, a bar and one
// row for each image and service instead of docker's lines as they rain down.
// It is read from what the backend sends: the plan (task:plan, internal/stack/plan.go), the pulls
// (pull:progress) and the task's output, where docker compose tells every step in a line of its own
// ("Container shop-db-1 Started") and BuildKit numbers its steps ("#7 [api build 2/5] RUN …"). The
// output itself stays, behind "Detailed output"; an operation that says none of this shows just that.
"use strict";

const LIVE = { models: {}, raw: null, open: {}, queued: false, tick: 0, logs: {} };
const LIVE_SLOW = 60 * 1000;            // ms a service may take to be ready before it is pointed out
const LIVE_USUAL = "rihtim.readyTimes"; // browser storage: how long each service took the last time
const LIVE_STEP_TAIL = 6;               // the lines kept of a build step, for the one that fails

const LIVE_STEP = /^\s*Container (\S+)\s+(Creating|Created|Recreate|Recreated|Starting|Started|Restarting|Restarted|Waiting|Healthy|Exited|Running|Stopping|Stopped|Killing|Killed|Removing|Removed|Error|Skipped|not started|(?=service ".*" didn't complete))\b:?\s*(.*)$/;
const LIVE_IMAGE = /^\s*Image (\S+)\s+(Building|Built)\b/;
const LIVE_BUILD = /^#(\d+) (.*)$/;
const LIVE_REMOVAL = ["Stopping", "Stopped", "Killing", "Killed", "Removing", "Removed"];

function liveNew(title) {
  return {
    title: title || "", plan: null, lines: 0, rest: "",
    images: new Map(),   // image -> {name, k: wait | pull | done | error, cur, tot, from, to, error}
    builds: new Map(),   // service -> {name, k: wait | run | done | error, text, step, of, from, to, tail}
    steps: {},           // BuildKit's step number -> {name, text, exporting, tail}
    rows: new Map(),     // service -> {name, k: docker compose's last word, from, to, text}
    silent: false,       // the engine does not answer, and a stop waits for it
    watching: false,     // docker compose watches the source files
    ready: {},           // service -> ms it took to be ready, for the next time
  };
}

// --- reading -----------------------------------------------------------------------------------------

function livePlan(m, plan) {
  if (!plan) return;
  m.plan = Object.assign({}, m.plan, Object.fromEntries(Object.entries(plan).filter(([, v]) => v !== null && v !== "")));
  for (const name of plan.images || []) if (!m.images.has(name)) m.images.set(name, { name, k: "wait" });
  for (const name of plan.builds || []) if (!m.builds.has(name)) m.builds.set(name, { name, k: "wait", tail: [] });
  if (!plan.services) return;
  // A restart: what was stopped starts from here.
  for (const [name, r] of m.rows) if (LIVE_REMOVAL.includes(r.k)) m.rows.delete(name);
  const before = m.rows;
  m.rows = new Map(plan.services.map((s) => [s.name, before.get(s.name) || { name: s.name, k: "" }]));
  for (const [name, r] of before) if (!m.rows.has(name)) m.rows.set(name, r);
}

// The service of a container: the plan's, the one it is named after (shop-db-1, or
// 1a2b3c_shop-db-1 while it is replaced), else its own name.
function liveService(m, container, names) {
  const planned = ((m.plan && m.plan.services) || []).find((s) => s.container === container);
  if (planned) return planned.name;
  const bare = container.replace(/[-_]\d+$/, "");
  const known = [...((m.plan && m.plan.services) || []).map((s) => s.name), ...(names || [])];
  const project = m.plan && m.plan.project;
  let best = "";
  for (const n of known) {
    if (project && (bare === `${project}-${n}` || bare === `${project}_${n}` || container === `${project}-${n}`)) return n;
    if (n.length > best.length && (container === n || bare.endsWith("-" + n) || bare.endsWith("_" + n))) best = n;
  }
  return best || container;
}

const liveNeeds = (m, name) => (((m.plan && m.plan.services) || []).find((s) => s.name === name) || {}).needs || [];
// What others wait for of a service: "healthy", "done" or "" (that it started is enough).
function liveUntil(m, name) {
  let until = "";
  for (const s of (m.plan && m.plan.services) || []) for (const n of s.needs || []) {
    if (n.name === name && !s.skip && n.until !== "started") until = n.until;
  }
  return until;
}

// now: null where the lines are not read as they come (the output of before): no times then.
function liveFeed(m, text, now, names) {
  const lines = (m.rest + text).split("\n");
  m.rest = lines.pop();
  if (m.rest.length > 65536) m.rest = "";
  for (const raw of lines) {
    const line = raw.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, "").replace(/\r$/, "");
    if (!line.trim()) continue;
    m.lines++;
    // The stop's own words while the engine is silent (internal/stack/silent.go); any other line ends it.
    m.silent = /^Docker (does not answer|yanıt vermiyor), /.test(line);
    let x;
    if (/^\s*(?:\S\s+)?Watch enabled\b/.test(line)) m.watching = true;
    if ((x = LIVE_STEP.exec(line))) liveContainer(m, liveService(m, x[1], names), x[1], x[2], x[3], now);
    else if (line[0] === "#" && (x = LIVE_BUILD.exec(line))) liveBuildLine(m, x[1], x[2], now);
    else if ((x = LIVE_IMAGE.exec(line))) liveBuildImage(m, x[1], x[2], now);
  }
}

function liveContainer(m, name, container, k, text, now) {
  k ||= "Error"; // docker compose 2 tells a job that failed without the word
  // Compose goes on to the containers once every image is built.
  for (const b of m.builds.values()) if (b.k === "run") liveBuildEnd(b, "done", now);
  let r = m.rows.get(name);
  if (!r) m.rows.set(name, (r = { name, k: "" }));
  r.container = container;
  if (k === "Starting" || k === "Restarting" || k === "Stopping") { r.from = now; r.to = null; }
  if (k === "Starting") r.fresh = true;
  if (k === "Waiting" && !r.from) r.from = now;
  // Docker's own word on its health (liveFollow) came first; compose asks again for each that waits.
  if ((k === "Waiting" || k === "Healthy") && r.k === "Healthy") return;
  if (["Starting", "Restarting", "Creating", "Recreate"].includes(k)) { r.health = ""; r.settled = false; }
  if (["Started", "Restarted", "Healthy", "Exited", "Stopped", "Removed", "Error"].includes(k)) r.to = now;
  // docker says it for a service left out as well, whose own state is the news.
  if (k === "not started") k = "";
  // One that ran already is ready at once: that is not how long it takes.
  if ((k === "Healthy" || k === "Exited") && r.fresh && r.from && now) m.ready[name] = now - r.from;
  // One that waited and is not healthy is an error; what waits for it only did not start.
  r.k = k;
  if (k === "Error") r.text = text.trim();
}

function liveBuildRow(m, name) {
  if (m.builds.has(name)) return m.builds.get(name);
  // One service alone: BuildKit does not name it.
  const open = [...m.builds.values()].filter((b) => b.k !== "done");
  return open.length === 1 ? open[0] : null;
}

function liveBuildEnd(b, k, now) {
  b.k = k;
  b.to = now;
}

function liveBuildImage(m, image, word, now) {
  const bare = image.replace(/:[^/:]*$/, "");
  let b = null;
  for (const x of m.builds.values()) {
    if ((bare === x.name || /[-_/]/.test(bare[bare.length - x.name.length - 1] || "") && bare.endsWith(x.name)) && (!b || x.name.length > b.name.length)) b = x;
  }
  if (!b) {
    if (word === "Built" || m.plan && m.plan.builds) return;
    m.builds.set(bare, (b = { name: bare, k: "wait", tail: [] }));
  }
  if (word === "Built") return liveBuildEnd(b, "done", b.k === "done" ? b.to : now);
  b.k = "run";
  b.from = now;
}

function liveBuildLine(m, number, text, now) {
  const head = /^\[([^\]]+)\]\s*(.*)$/.exec(text);
  let s = m.steps[number];
  if (head && !s) {
    const words = head[1].split(" ");
    const b = liveBuildRow(m, words[0]);
    s = m.steps[number] = { name: b ? b.name : "", exporting: /^exporting to /.test(head[2]), tail: [] };
    const at = /^(\d+)\/(\d+)$/.exec(words[words.length - 1]);
    if (b && b.k !== "done" && b.k !== "error") {
      if (b.k === "wait") { b.k = "run"; b.from = now; }
      if (at) { b.step = +at[1]; b.of = +at[2]; b.text = head[2].replace(/@sha256:[0-9a-f]+/, ""); }
      else if (!b.text || s.exporting) b.text = head[2] || words.slice(1).join(" ");
    }
    return;
  }
  if (/^exporting to image/.test(text) && !s) {
    const b = liveBuildRow(m, "");
    m.steps[number] = { name: b ? b.name : "", exporting: true, tail: [] };
    return;
  }
  if (!s) return;
  const b = m.builds.get(s.name);
  if (/^DONE\b/.test(text)) {
    if (b && s.exporting) liveBuildEnd(b, "done", now);
  } else if (/^ERROR\b/.test(text)) {
    if (b) { liveBuildEnd(b, "error", now); b.error = text.replace(/^ERROR:?\s*/, ""); b.tail = s.tail; }
  } else {
    s.tail.push(text.replace(/^\d+\.\d+ /, ""));
    if (s.tail.length > LIVE_STEP_TAIL) s.tail.shift();
  }
}

function livePull(m, st, now) {
  const i = m.images.get(st.image);
  if (!i) return false;
  if (!i.from) i.from = now;
  if (st.phase === "pulling") {
    i.k = "pull";
    if (st.total > 0) { i.cur = st.current; i.tot = st.total; }
  } else if (st.phase === "done") { i.k = "done"; i.to = now; i.error = ""; }
  else if (st.phase === "error") { i.k = "error"; i.to = now; i.error = st.error || ""; }
  return true;
}

// What docker compose does not wait for, and so never tells: whether the services with a health check
// got ready. It is read from the services' status, also after the task ended, until each is.
// newer: the services that a later task is at work on. Returns whether something changed.
function liveFollow(m, t, services, newer, now) {
  const over = !t.running, failed = over && t.error && t.error !== "cancelled";
  let changed = false;
  for (const s of services) {
    const r = m.rows.get(s.name);
    // The one a failed start waited for stays the reason of the failure.
    if (!r || r.settled || !["Started", "Restarted", "Running", "Waiting"].includes(r.k) || failed && r.k === "Waiting") continue;
    const c = s.container, was = r.health || "";
    if (newer.has(s.name)) {
      if (was) r.health = "lost";
      r.settled = true;
    } else if (s.where === "docker" && c && c.health === "healthy") {
      if (r.k !== "Running") {
        r.k = "Healthy";
        r.to = now;
        if (r.fresh && r.from && now) m.ready[s.name] = now - r.from;
        if (over && now) m.last = now;
      }
      r.health = "";
      r.settled = true;
    } else if (s.where === "docker" && c && c.health) r.health = c.health === "unhealthy" && over ? "unhealthy" : "starting";
    else if (over && was) r.health = ["down", "restarting"].includes(s.where) ? "down" : "lost"; // it crashed; stopped or in the IDE
    // No health check. A status read just before the start says nothing about it.
    else if (over && s.where === "docker" && !(now - r.to < 3000)) r.settled = true;
    if ((r.health || "") !== was || r.k === "Healthy") changed = true;
  }
  return changed;
}

// --- what it means --------------------------------------------------------------------------------------

const LIVE_OK = ["Healthy", "Exited", "Running", "Restarted"];
const liveStopping = (m) => !(m.plan && m.plan.services) && [...m.rows.values()].some((r) => LIVE_REMOVAL.includes(r.k));

// A service's row: tone (ok | act | slow | bad | wait | off), what it does, how long it takes.
function liveRow(m, r, o) {
  const skip = (((m.plan && m.plan.services) || []).find((s) => s.name === r.name) || {}).skip;
  const took = r.from && r.to ? r.to - r.from : null, so = r.from && o.now ? o.now - r.from : null;
  if (o.bad.has(r.name)) return { tone: "bad", text: /didn't complete/.test(r.text || "") ? __("its job failed") : !r.text || /^dependency /.test(r.text) ? __("did not get ready") : __("could not be started"), ms: took ?? so };
  if (skip === "local") return { tone: "off", text: __("on your machine") };
  if (skip === "port") return { tone: "bad", text: __("its port is in use") };
  const until = liveUntil(m, r.name);
  switch (r.k) {
    case "Healthy": return { tone: "ok", text: __("ready"), ms: took };
    case "Exited": return { tone: "ok", text: __("finished its job"), ms: took };
    case "Stopped": case "Killed": return o.removes ? { tone: "act", text: __("being removed") } : { tone: "ok", text: __("stopped"), ms: took };
    case "Removed": return { tone: "ok", text: __("stopped and removed"), ms: took };
    case "Started": case "Restarted": case "Waiting": case "Running": {
      const health = o.away && r.health ? "lost" : r.health, waited = o.running && r.k !== "Running" && (r.k === "Waiting" || until);
      if (health === "unhealthy") return { tone: "bad", text: __("its health check fails"), ms: so };
      if (health === "down") return { tone: "bad", text: __("stopped before it was ready") };
      if (health === "lost") return { tone: "off", text: __("started, not seen to get ready") };
      if (health !== "starting" && !waited) return r.k === "Running" ? { tone: "ok", text: __("was running already") } : { tone: "ok", text: __("runs"), ms: took };
      if (so !== null && so > liveSlowAfter(o.usual[r.name])) return { tone: "slow", text: o.usual[r.name] ? __("still not ready, usually takes {0}", liveTime(o.usual[r.name])) : __("still not ready"), ms: so };
      return { tone: "act", text: !waited ? __("runs, still getting ready") : until === "done" ? __("started, its job has to finish") : __("started, getting ready"), ms: so };
    }
  }
  if (!o.running) return { tone: "off", text: LIVE_REMOVAL.includes(r.k) ? __("not stopped") : __("not started") };
  switch (r.k) {
    case "Starting": case "Restarting": return { tone: "act", text: __("starting"), ms: so };
    case "Creating": case "Recreate": return { tone: "act", text: __("being created") };
    case "Stopping": case "Killing": return { tone: "act", text: __("stopping"), ms: so };
    case "Removing": return { tone: "act", text: __("being removed") };
  }
  const first = liveNeeds(m, r.name).filter((n) => !liveMet(m, n));
  if (first.length) return { tone: "wait", text: __("starts after {0}", first.map((n) => o.label(n.name)).join(", ")) };
  return { tone: "wait", text: __("in line") };
}

const liveSlowAfter = (usual) => Math.max(LIVE_SLOW, (usual || 0) * 3);

function liveMet(m, need) {
  const r = m.rows.get(need.name);
  if (!r) return true;
  return LIVE_OK.includes(r.k) || need.until === "started" && ["Started", "Waiting"].includes(r.k);
}

// The services that wait for one of these, however far down.
function liveHeldBy(m, names) {
  const held = new Set();
  for (let more = true; more;) {
    more = false;
    for (const s of (m.plan && m.plan.services) || []) {
      if (held.has(s.name) || names.includes(s.name) || s.skip) continue;
      const r = m.rows.get(s.name);
      if (r && ["Started", ...LIVE_OK].includes(r.k)) continue;
      if ((s.needs || []).some((n) => names.includes(n.name) || held.has(n.name))) { held.add(s.name); more = true; }
    }
  }
  return [...held];
}

function liveTime(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, "0")}s`;
  return `${Math.floor(s / 3600)}h ${String(Math.floor(s / 60) % 60).padStart(2, "0")}m`;
}
// A row's: many containers start within a second, and that is worth a number too.
const liveShortTime = (ms) => (ms >= 950 ? liveTime(ms) : `${(Math.max(ms, 0) / 1000).toFixed(1).replace(".", LANG === "tr" ? "," : ".")}s`);
// An image's name for the sentence: a long one without its registry and folders (its row has it all).
const liveShort = (image) => (image.length > 40 ? image.split("@")[0].split("/").pop() : image);
const liveMB = (n) => Math.round(n / 1048576);

// All that is shown of a task. t: the task; o: {now, usual: service -> ms, label(service),
// away: another workspace is open, so its services are not followed, gateway}.
function liveView(m, t, o) {
  const running = !!t.running, error = running ? "" : t.error || "", cancelled = error === "cancelled";
  const rows = [...m.rows.values()], label = o.label;
  const bad = new Set();
  if (error && !cancelled) {
    // The one whose job failed, or that compose (or our own limit) stopped waiting for.
    for (const r of rows) if (r.k === "Error" || r.container && r.k === "Waiting" && error.includes(r.container)) bad.add(r.name);
  }
  const removes = t.title === "Stop the stack" || rows.some((r) => r.k === "Removing" || r.k === "Removed");
  const ctx = { now: o.now, usual: o.usual || {}, away: o.away, label, running, bad, removes };
  const phases = [];

  const images = [...m.images.values()];
  const past = m.builds.size || rows.some((r) => r.k); // containers are made: the images are there
  if (images.length) {
    const done = images.filter((i) => i.k === "done").length, failed = images.find((i) => i.k === "error");
    const over = done === images.length || running && past && !failed && rows.some((r) => r.k && !LIVE_REMOVAL.includes(r.k));
    const from = Math.min(...images.map((i) => i.from || Infinity)), to = Math.max(...images.map((i) => i.to || 0));
    const at = images.find((i) => i.k === "pull");
    phases.push({
      id: "images", name: __("Images"), k: over ? "ok" : !running ? (cancelled || !failed ? "off" : "bad") : "act",
      count: over ? __("{0} downloaded", images.length) : __("{0} / {1} downloaded", done, images.length), done, of: images.length,
      frac: (done + (at && at.tot ? at.cur / at.tot : 0)) / images.length, ms: over && to && isFinite(from) ? to - from : null,
      rows: images.map((i) => ({
        name: i.name, ms: i.from && (i.to || running && o.now) ? (i.to || o.now) - i.from : null,
        tone: { done: "ok", pull: running ? "act" : "off", error: running ? "act" : "bad" }[i.k] || (over ? "ok" : running ? "wait" : "off"),
        text: i.k === "done" ? (i.tot ? __("downloaded, {0} MB", liveMB(i.tot)) : __("downloaded"))
          : i.k === "error" ? (running ? __("trying another registry") : __("could not be downloaded"))
            : i.k !== "pull" ? (over ? __("already here") : running ? __("in line") : __("not downloaded")) : !running ? __("not finished") : !i.tot ? __("connecting")
              : i.cur >= i.tot ? __("downloaded, being unpacked") : __("downloading, {0} / {1} MB", liveMB(i.cur), liveMB(i.tot)),
        bar: running && i.k === "pull" && i.tot ? i.cur / i.tot : null,
      })),
    });
  }

  const builds = [...m.builds.values()];
  if (builds.length) {
    const done = builds.filter((b) => b.k === "done").length, failed = builds.some((b) => b.k === "error");
    const from = Math.min(...builds.map((b) => b.from || Infinity)), to = Math.max(...builds.map((b) => b.to || 0));
    phases.push({
      id: "builds", name: __("Builds"), k: done === builds.length ? "ok" : failed ? "bad" : !running ? "off" : builds.some((b) => b.k !== "wait") || !images.length ? "act" : "wait",
      count: done === builds.length ? __("{0} built", done) : __("{0} / {1} built", done, builds.length), done, of: builds.length,
      frac: builds.reduce((n, b) => n + (b.k === "done" ? 1 : b.k === "run" && b.of ? (b.step - 1) / b.of : 0), 0) / builds.length,
      ms: isFinite(from) ? (done === builds.length ? to : running ? o.now : to) - from : null,
      rows: builds.map((b) => ({
        name: label(b.name), ms: b.from && (b.to || running && o.now) ? (b.to || o.now) - b.from : null,
        tone: b.k === "done" ? "ok" : b.k === "error" ? "bad" : !running ? "off" : b.k === "run" ? "act" : "wait",
        text: b.k === "done" ? __("built") : b.k === "error" ? __("could not be built")
          : !running ? __("not finished") : b.k !== "run" ? __("in line") : b.of ? __("step {0} / {1}: {2}", b.step, b.of, b.text) : b.text || __("getting ready"),
        excerpt: b.k === "error" ? b.tail.join("\n") : "",
      })),
    });
  }

  let list = [];
  if (rows.length) {
    list = rows.map((r) => Object.assign({ service: r.name, name: label(r.name), at: r.from }, liveRow(m, r, ctx)));
    const stops = liveStopping(m), counted = list.filter((r) => r.tone !== "off" || !running);
    const done = list.filter((r) => r.tone === "ok").length, begun = rows.some((r) => r.k);
    const starts = rows.map((r) => r.from).filter(Boolean), ends = rows.map((r) => r.to).filter(Boolean);
    const opens = !running && !error && list.some((r) => r.tone === "act" || r.tone === "slow");
    phases.push({
      id: "services", name: __("Services"), k: !running ? (bad.size || list.some((r) => r.tone === "bad") ? "bad" : error ? "off" : opens ? "act" : "ok") : !begun ? "wait" : "act",
      count: running && !begun ? __("{0} services, next", counted.length) : stops ? __("{0} / {1} stopped", done, counted.length)
        : !running && done === list.length ? __("{0} started", done) : __("{0} / {1} ready", done, counted.length),
      done, of: counted.length, frac: counted.length ? done / counted.length : 0,
      ms: starts.length ? (running || opens ? o.now : Math.max(...ends, ...starts)) - Math.min(...starts) : null, rows: list, stops,
    });
  }

  const v = { phases, tone: "", big: "", sub: "", pct: null, line: "", error: error && !cancelled ? error : "", acts: [], logsOf: "" };
  // Everything is up, and docker compose waits for the files to change: nothing is left to count.
  const watching = running && m.watching;
  if (watching) for (const p of phases) p.k = "ok";
  const stuck = phases.find((p) => p.k !== "ok");
  v.frac = stuck ? Math.min(0.99, stuck.frac) : phases.length ? 1 : null; // of the bar, also when it is over
  const act = phases.find((p) => p.k === "act") || (running ? phases.find((p) => p.k === "wait") : null);
  const names = (l, max = 4) => l.slice(0, max).map(label).join(", ") + (l.length > max ? ` +${l.length - max}` : "");
  if (watching) {
    v.tone = "ok";
    v.big = __("Watching the source files");
    v.sub = __("What you save reaches the containers. Cancel ends the watching; the services go on running.");
    return v;
  }
  if (running) {
    v.big = __("Working…");
    if (act) {
      v.pct = Math.min(99, Math.floor(act.frac * 100));
      v.line = `${act.name} ${act.done} / ${act.of}`;
    }
    if (act && act.id === "images") {
      const at = images.find((i) => i.k === "pull");
      if (at) {
        v.big = at.tot && at.cur >= at.tot ? __("Unpacking {0}", liveShort(at.name)) : __("Downloading {0}", liveShort(at.name));
        v.sub = __("Image {0} of {1}.", act.done + 1, act.of) + (at.tot ? " " + __("{0} / {1} MB.", liveMB(at.cur), liveMB(at.tot)) : "");
      } else v.big = __("Downloading the images");
      const n = rows.filter((r) => liveRow(m, r, ctx).tone !== "off").length;
      if (n) v.sub += (v.sub ? " " : "") + __("{0} services start after the images.", n);
    } else if (act && act.id === "builds") {
      const now = builds.filter((b) => b.k === "run");
      v.big = now.length ? __("Building {0}", names(now.map((b) => b.name))) : __("Getting ready to build");
      if (now.length === 1 && now[0].of) v.sub = __("Step {0} of {1}: {2}", now[0].step, now[0].of, now[0].text);
    } else if (act && act.id === "services") {
      const slow = list.filter((r) => r.tone === "slow"), busy = list.filter((r) => r.tone === "act");
      const gating = busy.filter((r) => { const k = m.rows.get(r.service).k; return k === "Waiting" || k === "Started" && liveUntil(m, r.service); });
      if (act.stops) v.big = __("Stopping the services");
      else if (slow.length) {
        const s = slow[0], held = liveHeldBy(m, [s.service]);
        v.tone = "slow";
        v.big = __("{0} is not ready after {1}", s.name, liveTime(s.ms));
        v.sub = [ctx.usual[s.service] ? __("It usually takes {0}.", liveTime(ctx.usual[s.service])) : "", held.length ? __("Services waiting for it: {0}.", names(held)) : "",
          __("You can wait, look at its log, or press Cancel.")].filter(Boolean).join(" ");
        v.logsOf = s.service;
      } else if (gating.length && !busy.some((r) => ["Starting", "Creating"].includes(m.rows.get(r.service).k))) {
        const on = gating.map((r) => r.service), held = liveHeldBy(m, on);
        v.big = __("Waiting for {0} to be ready", names(on));
        if (held.length) v.sub = __("Services that start after it: {0}.", names(held));
      } else v.big = busy.some((r) => m.rows.get(r.service).k === "Starting") || act.done ? __("Starting the services") : __("Preparing the services");
    }
    if (m.silent) {
      v.tone = "slow";
      v.big = __("Docker does not answer");
      v.sub = __("The stop waits for it. If it stays so, press Cancel and restart Docker.");
    }
    if (v.line) v.line += ": " + v.big;
    return v;
  }
  if (cancelled) {
    v.tone = "off";
    v.big = __("Cancelled");
    if (list.length && !list.some((r) => LIVE_REMOVAL.includes(m.rows.get(r.service).k))) v.sub = __("Services that had started go on running.");
    return v;
  }
  if (error) {
    v.tone = "bad";
    const lost = images.find((i) => i.k === "error"), broken = builds.find((b) => b.k === "error");
    if (bad.size) {
      const on = [...bad], held = liveHeldBy(m, on), up = list.filter((r) => r.tone === "ok").length;
      v.big = __("{0} did not start", names(on));
      v.sub = [held.length ? __("Not started because of it: {0}.", names(held)) : "", up ? __("{0} services go on running.", up) : ""].filter(Boolean).join(" ");
      v.logsOf = on[0];
      // "docker compose up -d …: exit status 1" says less than the step that failed.
      const why = m.rows.get(on[0]).text;
      if (why && /^docker compose /.test(error) && !error.includes("\n")) v.error = /^dependency /.test(why) ? "" : why;
      list.find((r) => r.service === on[0]).failed = true;
    } else if (/^Docker (does not answer|yanıt vermiyor)/.test(error)) v.big = __("Docker does not answer"); // the image it stopped at may be here
    else if (lost) { v.big = __("Could not download {0}", liveShort(lost.name)); } else if (broken) v.big = __("Could not build {0}", label(broken.name));
    else v.big = __("It did not finish");
    if (t.title === "Start the stack") v.acts.push("retry");
    if (v.logsOf) v.acts.push("logs");
    if (t.title === "Start the stack" && list.some((r) => ["ok", "act", "slow"].includes(r.tone))) v.acts.push("stop");
    return v;
  }
  v.tone = "ok";
  if (phases.length) v.frac = 1; // also where images were here already
  v.big = t.title === "Start the stack" ? __("The stack is up") : __("Done");
  if (list.length && !liveStopping(m)) {
    const jobs = rows.filter((r) => r.k === "Exited").map((r) => r.name), opens = list.filter((r) => r.tone === "act" || r.tone === "slow");
    const sick = list.filter((r) => r.tone === "bad" && m.rows.get(r.service).health), slow = opens.find((r) => r.tone === "slow");
    const up = list.filter((r) => r.tone === "ok").length - jobs.length;
    v.sub = [up ? __("{0} services run.", up) : "", jobs.length ? __("Finished their job: {0}.", names(jobs)) : "", sick.length && opens.length ? __("Still getting ready: {0}.", names(opens.map((r) => r.service))) : ""].filter(Boolean).join(" ");
    // docker compose is done, the services are not: it is not up before they are.
    v.opens = opens.length > 0;
    if (sick.length || v.opens) v.frac = Math.min(0.99, phases[phases.length - 1].frac);
    if (sick.length) {
      const on = sick.map((r) => r.service);
      v.tone = "bad";
      v.big = m.rows.get(on[0]).health === "down" ? __("{0} stopped before it was ready", names(on)) : __("{0} runs, but its health check fails", names(on));
      v.logsOf = on[0];
      v.acts.push("logs");
    } else if (slow) {
      v.tone = "slow";
      v.big = __("{0} is not ready after {1}", slow.name, liveTime(slow.ms));
      v.logsOf = slow.service;
      v.acts.push("logs");
    } else if (v.opens) {
      v.tone = "";
      v.big = __("Waiting for {0} to be ready", names(opens.map((r) => r.service)));
    }
    if (t.title === "Start the stack" && o.gateway) v.acts.push("open");
  }
  return v;
}

// --- drawing -------------------------------------------------------------------------------------------

const LIVE_ICON = { ok: ["ok", "✓"], bad: ["bad", "✗"], off: ["off", ""], wait: ["off", ""] };
function liveIcon(tone) {
  const i = LIVE_ICON[tone];
  return i ? `<span class="lt-ic ${i[0]}">${i[1]}</span>` : `<span class="lt-ic"><span class="spinner"></span></span>`;
}
const liveBar = (frac, tone) => `<div class="lt-bar ${tone || ""}"><i style="width:${Math.round(frac * 100)}%"></i></div>`;

function liveRowHTML(r, logs) {
  const name = r.service && svc(r.service) ? `<button class="link n" data-live-logs="${esc(r.service)}" title="${__("Open its log")}">${esc(r.name)}</button>` : `<span class="n" title="${esc(r.name)}">${esc(r.name)}</span>`;
  const more = r.excerpt || (r.failed && logs ? logs : "");
  const why = r.why ? `<pre class="lt-err">${esc(r.why)}</pre>` : "";
  return `<div class="lt-row ${r.tone}">${liveIcon(r.tone)}${name}<span class="s" title="${esc(r.text)}">${esc(r.text)}</span>
    <span>${r.bar != null ? liveBar(r.bar) : ""}</span><span class="t"${r.at ? ` title="${esc(__("Started at {0}", new Date(r.at).toLocaleTimeString(LANG)))}"` : ""}>${r.ms != null ? liveShortTime(r.ms) : ""}</span></div>${why}${more ? `<pre class="lt-err"><b>${__("The end of its log")}</b>\n${esc(more)}</pre>` : ""}`;
}

const liveOpen = (id, p, alone) => LIVE.open[id + ":" + p.id] ?? (p.id === "services" ? p.k !== "wait" : p.k === "act" || p.k === "bad" || alone);

function livePhaseHTML(id, p, alone, logs) {
  const key = id + ":" + p.id, open = liveOpen(id, p, alone);
  return `<section class="lt-ph ${p.k}"><button data-live-fold="${esc(key)}" data-open-now="${open ? 1 : ""}" aria-expanded="${open}">${liveIcon(p.k)}<b>${esc(p.name)}</b><span class="cnt">${esc(p.count)}</span>
    <span class="r">${p.ms != null && p.ms >= 1000 && p.k !== "wait" ? liveTime(p.ms) : ""}</span><span class="chev">${open ? "▾" : "▸"}</span></button>
    ${open ? `<div class="lt-rows">${p.rows.map((r) => liveRowHTML(r, logs)).join("")}</div>` : ""}</section>`;
}

function liveActHTML(a, v, gateway) {
  const label = v.logsOf ? liveLabel(v.logsOf) : "";
  if (a === "retry") return `<button class="btn primary" data-action="up">${__("Try again")}</button>`;
  if (a === "logs") return `<button class="btn" data-live-logs="${esc(v.logsOf)}" title="${__("Open the log of {0}", esc(label))}">${__("Open its log")}</button>`;
  if (a === "stop") return `<button class="btn danger" data-action="down">${__("Stop the stack")}</button>`;
  return `<button class="btn primary" data-open="${esc(gateway)}">${IC.external}${__("Open {0}", esc(gateway.replace(/^https?:\/\/|\/$/g, "")))}</button>`;
}

// How long it took: until the last service was ready, where that came after docker compose's end.
const liveTook = (t, v, m) => (t.running || v && v.opens ? Date.now() : Math.max(Date.parse(t.ended), t.error ? 0 : m && m.last || 0)) - Date.parse(t.started);

function liveHTML(t, v, m) {
  const known = v.phases.length > 0;
  const raw = LIVE.raw ?? !known;
  const ms = liveTook(t, v, m);
  const acts = v.acts.length ? v.acts : v.logsOf ? ["logs"] : [];
  // The head and the card keep their height whatever they say: each part has its place also when it is
  // empty, a long text is cut (all of it is in its title), the buttons are in the head, and an error
  // starts in the card and is whole under the row that failed (under the phases, when it has none).
  const alone = v.phases.length === 1;
  const at = v.error && v.phases.filter((p) => liveOpen(t.id, p, alone)).flatMap((p) => p.rows).find((r) => r.failed || r.tone === "bad");
  if (at) at.why = v.error;
  const sub = [v.sub, known ? v.error.split("\n")[0] : ""].filter(Boolean).join(" ");
  return `<div class="lt-sc">
      <div class="lt-head"><h2 title="${esc(t.label || t.title)}">${esc(t.label || t.title)}</h2><span class="el">${isFinite(ms) ? liveTime(ms) : ""}</span>${t.root ? `<span class="lt-where" title="${esc(t.root)}">${esc(baseName(t.root.replace(/[\\/]+$/, "")))}</span>` : ""}<span class="spacer"></span>
        ${acts.map((a) => liveActHTML(a, v, (state.workspace || {}).gatewayUrl || "")).join("")}${t.running ? `<button class="btn danger" data-cancel="${esc(t.id)}">${__("Cancel")}</button>` : ""}</div>
      <div class="lt-now ${v.tone}"><div class="l1"><span class="big" title="${esc(v.big)}">${esc(v.big)}</span><span class="pct">${v.pct == null ? "" : LANG === "tr" ? "%" + v.pct : v.pct + "%"}</span></div>
        ${liveBar(v.frac || 0, v.frac == null ? "none" : v.tone)}
        <div class="sub" title="${esc(sub)}">${esc(sub)}</div></div>
      ${v.phases.map((p) => livePhaseHTML(t.id, p, alone, LIVE.logs[t.id])).join("")}
      ${v.error && !at ? `<pre class="lt-err">${esc(v.error)}</pre>` : ""}
    </div>
    <div class="lt-ft"><button class="lt-raw" data-live-raw="${raw ? 1 : ""}" aria-expanded="${raw}"><span>${raw ? "▾" : "▸"}</span>${__("Detailed output")} <span class="dim">${__("{0} lines", m.lines)}</span></button><span class="spacer"></span>
      <button class="link" data-save-output="${esc(t.id)}" title="${__("Save the first 4 MiB of output")}">${__("Save output…")}</button></div>`;
}

// --- the screen --------------------------------------------------------------------------------------------

const liveLabel = (name) => (svc(name) || {}).label || name;

function liveUsual() {
  try { return JSON.parse(localStorage.getItem(LIVE_USUAL)) || {}; } catch (e) { return {}; }
}
const liveUsualKey = (t, name) => `${t.root || ""}\n${name}`;

function liveModel(t) {
  let m = LIVE.models[t.id];
  if (!m) {
    m = LIVE.models[t.id] = liveNew(t.title);
    livePlan(m, t.plan);
  }
  return m;
}

function liveViewOf(t) {
  const m = liveModel(t), saved = liveUsual(), usual = {};
  for (const name of m.rows.keys()) { const ms = saved[liveUsualKey(t, name)]; if (ms) usual[name] = ms; }
  const here = !t.root || t.root === (state.workspace || {}).root;
  return liveView(m, t, { now: Date.now(), usual, away: !here, label: here ? liveLabel : (n) => n, gateway: here && (state.workspace || {}).gatewayUrl });
}

// The job bar's part: "Services 13 / 18: Waiting for kafka to be ready" ("": nothing to say) and how
// far it is (null: not known).
function liveNow(t) {
  const v = LIVE.models[t.id] ? liveViewOf(t) : null;
  return { line: v ? v.line : "", pct: v ? v.pct : null };
}

function liveOutput(id, text) {
  const t = state.tasks.find((x) => x.id === id);
  if (!t) return;
  liveFeed(liveModel(t), text, Date.now(), state.services.map((s) => s.name));
  livePaintSoon();
}

function liveLearn(t, m) {
  if (!Object.keys(m.ready).length) return;
  const saved = liveUsual();
  for (const [name, ms] of Object.entries(m.ready)) saved[liveUsualKey(t, name)] = ms;
  // The latest 500 services are plenty.
  try { localStorage.setItem(LIVE_USUAL, JSON.stringify(Object.fromEntries(Object.entries(saved).slice(-500)))); } catch (e) { /* no storage */ }
}

// The services' status was read: the tasks shown follow it. The latest task comes first in the list.
function liveStatus() {
  const root = (state.workspace || {}).root, newer = new Set();
  let changed = false;
  for (const t of state.tasks) {
    if (t.root && t.root !== root) continue;
    const m = LIVE.models[t.id];
    if (m && m.rows.size && liveFollow(m, t, state.services, newer, Date.now())) {
      changed = true;
      if (!t.running) liveLearn(t, m);
    }
    for (const name of m ? m.rows.keys() : ((t.plan && t.plan.services) || []).map((s) => s.name)) newer.add(name);
  }
  if (changed) livePaintSoon();
}

function liveDone(t) {
  const m = liveModel(t);
  livePlan(m, t.plan);
  liveStatus();
  liveLearn(t, m);
  const of = liveViewOf(t).logsOf;
  if (of && api().LogTail) {
    api().LogTail(of, 6).then((lines) => { LIVE.logs[t.id] = (lines || []).join("\n"); livePaintSoon(); }).catch(() => { /* its button opens the log */ });
  }
}

// A failure in a line: "db did not start" where the steps tell, else the error's first line.
function liveWhy(t) {
  const v = liveViewOf(t);
  return v.phases.length && (v.logsOf || v.phases.some((p) => p.k === "bad")) ? v.big : t.error.split("\n")[0];
}

function liveForget(id) {
  delete LIVE.models[id];
  delete LIVE.logs[id];
  for (const k of Object.keys(LIVE.open)) if (k.startsWith(id + ":")) delete LIVE.open[k];
}

// The output of a task from before the page was loaded is read once.
async function liveLoad(t) {
  if (state.taskOutput[t.id] !== undefined) return;
  state.taskOutput[t.id] = "";
  try {
    const text = await api().TaskOutput(t.id);
    if (!text) return;
    delete LIVE.models[t.id];
    state.taskOutput[t.id] = text.slice(-LIVE_OUTPUT - 1);
    liveFeed(liveModel(t), text, null, state.services.map((s) => s.name));
    liveStatus();
    livePaintSoon();
  } catch (e) { /* it shows what comes from now on */ }
}

// Output comes in many pieces: at most ten paints a second, which is as fast as one can read.
function livePaintSoon() {
  if (LIVE.queued) return;
  LIVE.queued = true;
  setTimeout(() => { LIVE.queued = false; livePaint(); }, 100);
}

function livePaint() {
  const box = document.getElementById("live-task");
  const t = box && !state.hidden && state.tasks.find((x) => x.id === state.selectedTask);
  const v = t && liveViewOf(t);
  const run = t && (t.running || v.opens); // the times of what still gets ready go on
  if (run && !LIVE.tick) LIVE.tick = setInterval(livePaint, 1000);
  if (!run && LIVE.tick) { clearInterval(LIVE.tick); LIVE.tick = 0; }
  if (!t) return;
  const m = liveModel(t);
  morphHTML(box.querySelector(".lt-body"), liveHTML(t, v, m));
  const raw = box.querySelector("#task-output");
  raw.classList.toggle("hidden", box.querySelector("[data-live-raw]").dataset.liveRaw !== "1");
  box.classList.toggle("no-phases", !box.querySelector(".lt-ph"));
  if (!raw.classList.contains("hidden")) paintTaskOutput(t);
  liveCards();
}

// The workspace a task is of: tasks of the ones opened before stay in the list.
function liveWhere(t) {
  if (!t.root) return "";
  return `<div class="where" title="${esc(t.root)}">${esc(__("Workspace: {0}", baseName(t.root.replace(/[\\/]+$/, ""))))}</div>`;
}

// The cards on the left: how far the running ones are, how the others ended.
function liveCard(t) {
  const m = LIVE.models[t.id];
  const v = t.running || m && !t.error && [...m.rows.values()].some((r) => r.health) ? liveViewOf(t) : null;
  const ms = liveTook(t, v, m), unready = !t.running && v && (v.opens || v.tone === "bad");
  const act = t.running && (v.phases.find((p) => p.k === "act") || v.phases.find((p) => p.k === "wait"));
  const cancelled = t.error === "cancelled";
  const when = t.running ? [act ? `${act.name} ${act.done} / ${act.of}` : "", liveTime(Date.now() - Date.parse(t.started))]
    : [ago(t.started), cancelled ? __("cancelled") : unready ? v.big : t.error ? liveWhy(t) : isFinite(ms) ? __("took {0}", liveTime(ms)) : ""];
  return `<button class="task ${t.id === state.selectedTask ? "selected" : ""}" data-task="${esc(t.id)}">
    <div class="t">${liveIcon(t.running || unready && v.opens && v.tone !== "bad" ? "act" : unready ? "bad" : cancelled ? "off" : t.error ? "bad" : "ok")}<span>${esc(t.label || t.title)}</span></div>
    <div class="when">${esc(when.filter(Boolean).join(" · "))}</div>${liveWhere(t)}${v && v.pct != null ? liveBar(v.pct / 100, v.tone) : ""}</button>`;
}

function liveCardsHTML() {
  if (!state.tasks.length) return `<div class="note" style="margin:8px">${__("Nothing yet.")}</div>`;
  const on = state.tasks.filter((t) => t.running), over = state.tasks.filter((t) => !t.running);
  return (on.length ? `<h6>${__("Running")}</h6>${on.map(liveCard).join("")}` : "") + (over.length ? `<h6>${__("Finished")}</h6>${over.map(liveCard).join("")}` : "");
}
function liveCards() {
  const list = document.getElementById("live-list");
  if (list) morphHTML(list, liveCardsHTML());
}

// The Live Tasks tab.
function liveTab(t) {
  return `<div class="split"><div class="task-list" id="live-list">${liveCardsHTML()}</div>
    <div class="lt" id="live-task" data-task="${t ? esc(t.id) : ""}">${t ? `<div class="lt-body"></div><pre class="output hidden" id="task-output"></pre>` : ""}</div></div>`;
}

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-live-fold],[data-live-raw],[data-live-logs]");
  if (!el) return;
  const d = { ...el.dataset };
  if (d.liveFold) { LIVE.open[d.liveFold] = !d.openNow; return livePaint(); }
  if (d.liveRaw !== undefined) { LIVE.raw = d.liveRaw !== "1"; return livePaint(); }
  if (!svc(d.liveLogs)) return;
  if (state.selected !== d.liveLogs) {
    if (!await canLeave(false)) return;
    resetService();
    state.selected = d.liveLogs;
  }
  state.tab = "logs";
  state.view = "service";
  render();
});

if (window.runtime) {
  window.runtime.EventsOn("task:plan", ({ id, plan }) => {
    const t = state.tasks.find((x) => x.id === id);
    if (!t) return;
    livePlan(liveModel(t), plan);
    livePaintSoon();
  });
  window.runtime.EventsOn("pull:progress", (st) => {
    let any = false;
    for (const t of state.tasks) if (t.running && LIVE.models[t.id]) any = livePull(LIVE.models[t.id], st, Date.now()) || any;
    if (any) livePaintSoon();
  });
}
