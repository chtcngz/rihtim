// The Docker screen's Builds tab: what was built on the engine (docker build, compose), how long it
// took and what came from the cache, a build's steps and log, and the builders. Uses docker.js's
// dialog (dkinside.js's openInside); its own buttons carry data-bd-*.
"use strict";

const BD = { builds: null, builders: null, error: "", loading: false, again: false };

async function bdLoad() {
  // What is being read may be from before what calls for it now.
  if (BD.loading) { BD.again = true; return; }
  BD.loading = true;
  const engine = dk.engine;
  let got = [null, null], failed = "";
  try { got = await Promise.all([api().DockerBuilders(), api().DockerBuilds("")]); } catch (e) { failed = String(e); }
  if (engine !== dk.engine) BD.again = true; // another engine's by now
  else { BD.error = failed; if (!failed) [BD.builders, BD.builds] = got; }
  BD.loading = false;
  paintBuilds();
  if (BD.again) { BD.again = false; return bdLoad(); }
}

// Reading them takes about a second: it begins with the Docker screen, once the engine has answered.
function bdAhead() {
  if (dk.info && !BD.builds && !BD.loading && !BD.error) bdLoad();
}

// Rıhtım is connected to another engine: nothing read from the one before holds.
function bdForget() {
  Object.assign(BD, { builds: null, builders: null, error: "" });
  if (dk.tab === "builds" && state.view === "docker") bdLoad();
}

function paintBuilds() {
  const inner = $("#dk-inner");
  if (!inner || dk.tab !== "builds") return;
  inner._painted = null;
  morphHTML(inner, buildsHTML());
}

// 39700 ms: 39.7 s; 125000: 2 min 5 s.
function took(ms) {
  if (!ms) return "";
  const s = ms / 1000;
  if (s < 60) return __("{0} s", s < 10 ? s.toFixed(1) : Math.round(s));
  const whole = Math.round(s);
  return __("{0} min {1} s", Math.floor(whole / 60), whole % 60);
}

const BD_STATUS = { completed: ["done", __("Completed")], running: ["warn", __("Running")], error: ["fail", __("Failed")], canceled: ["stop", __("Cancelled")] };

function buildsHTML() {
  if (BD.error) return `<div class="note error">${esc(BD.error)}</div>`;
  if (!BD.builds) return loadingNote(__("Reading the builds…"));
  const q = dkFilter().trim().toLowerCase();
  const list = BD.builds.filter((b) => !q || `${b.name} ${b.id} ${b.status}`.toLowerCase().includes(q));
  const max = Math.max(1, ...list.map((b) => b.millis));
  const steps = list.reduce((a, b) => a + b.steps, 0), cached = list.reduce((a, b) => a + b.cached, 0);
  return `<div class="card dk-flush"><h2>${__("Builds")} <span class="hint">${list.length ? __("{0} kept · {1}% of their steps from the cache", list.length, steps ? Math.round((cached / steps) * 100) : 0) : ""}</span></h2>
    ${list.length ? `<table class="grid dk-table"><tr><th>${__("Build")}</th><th>${__("Status")}</th><th>${__("Started")}</th><th style="width:22%">${__("Took")}</th><th>${__("From the cache")}</th><th></th></tr>
    ${list.map((b) => {
      const [cls, text] = BD_STATUS[b.status] || ["stop", b.status];
      return `<tr><td><button class="link cname" data-bd-open="${esc(b.id)}" data-builder="${esc(b.builder)}" data-name="${esc(b.name || __("Unnamed build"))}">${b.name ? esc(b.name) : `<span class="dim">${__("Unnamed build")}</span>`}</button>${b.name ? "" : `<div class="sub mono">${esc(b.id.slice(0, 12))}</div>`}</td>
        <td><span class="st-badge ${cls}">${text}</span></td><td class="small dim">${esc(ago(b.started))}</td>
        <td>${b.millis ? `<div class="row" style="flex-wrap:nowrap">${meter(b.millis, max)}<span class="mono small" style="white-space:nowrap">${took(b.millis)}</span></div>` : ""}</td>
        <td class="small">${__("{0} of {1}", b.cached, b.steps)}</td>
        <td class="acts"><button class="icon-btn danger" data-bd-remove="${esc(b.id)}" data-builder="${esc(b.builder)}" title="${__("Take it out of the history; its image stays")}">${IC.trash}</button></td></tr>`;
    }).join("")}</table>` : `<div class="dim small">${__("No build is kept.")}</div>`}</div>
  <div class="card dk-flush"><h2>${__("Builders")} <span class="hint">${__("what docker build runs on")}</span></h2>
    <table class="grid dk-table"><tr><th>${__("Name")}</th><th>${__("Driver")}</th><th>${__("Status")}</th><th>${__("Platforms")}</th><th></th></tr>
    ${(BD.builders || []).map((b) => `<tr><td><span class="cname">${esc(b.name)}</span>${b.current ? ` <span class="tag on">${__("in use")}</span>` : ""}</td>
      <td class="small">${esc(b.driver)}<div class="sub dim">${esc(b.version)}</div></td>
      <td class="small">${b.error ? `<span class="bad-text">${esc(b.error)}</span>` : esc(b.status)}</td>
      <td class="small dim bd-platforms" title="${esc(b.platforms)}">${esc(b.platforms)}</td>
      <td class="acts"><span class="ct-acts">
        ${b.current ? "" : `<button class="btn small-btn" data-bd-act="use" data-name="${esc(b.name)}">${__("Use")}</button>`}
        ${b.builtin ? "" : b.status === "running" ? `<button class="icon-btn" data-bd-act="stop" data-name="${esc(b.name)}" title="${__("Stop")}">${IC.stop}</button>` : `<button class="icon-btn" data-bd-act="start" data-name="${esc(b.name)}" title="${__("Start")}">${IC.play}</button>`}
        <button class="btn small-btn danger" data-bd-act="prune" data-name="${esc(b.name)}">${__("Clear its cache…")}</button>
        ${b.builtin ? "" : `<button class="icon-btn danger" data-bd-act="rm" data-name="${esc(b.name)}" title="${__("Remove")}">${IC.trash}</button>`}</span></td></tr>`).join("")}</table></div>`;
}

// A build's steps, the time each took, and its log.
function buildHTML(d) {
  const steps = d.steps || [], max = Math.max(1, ...steps.map((s) => s.millis));
  return `<dl class="kv dt-kv">${d.context ? `<dt>${__("Context")}</dt><dd class="mono small selectable">${esc(d.context)}</dd>` : ""}
      ${d.dockerfile ? `<dt>Dockerfile</dt><dd class="mono small selectable">${esc(d.dockerfile)}</dd>` : ""}
      ${d.target ? `<dt>${__("Target")}</dt><dd class="mono small">${esc(d.target)}</dd>` : ""}
      ${d.platforms && d.platforms.length ? `<dt>${__("Platforms")}</dt><dd class="mono small">${esc(d.platforms.join(", "))}</dd>` : ""}</dl>
    ${d.error ? `<div class="note error">${esc(d.error)}</div>` : ""}
    ${steps.length ? `<h3 class="dt-h">${__("Where the time went")}</h3><table class="grid dt-table">
      ${steps.map((s) => `<tr><td class="mono small selectable dt-val">${esc(s.name)}${s.error ? `<div class="bad-text">${esc(s.error)}</div>` : ""}</td>
        <td style="width:32%">${s.cached ? `<span class="tag on">${__("from the cache")}</span>` : s.error ? `<span class="tag bad">${__("failed")}</span>` : `<div class="row" style="flex-wrap:nowrap">${meter(s.millis, max)}<span class="mono small" style="white-space:nowrap">${took(s.millis) || __("{0} s", 0)}</span></div>`}</td></tr>`).join("")}</table>` : ""}
    <h3 class="dt-h">${__("Log")}</h3>${d.cut ? `<p class="small dim">${__("Only its end: it is a long one.")}</p>` : ""}<pre class="block selectable">${esc(d.log)}</pre>`;
}

const BD_ASK = {
  prune: (n) => [__("Clear the cache of {0}?", n), __("The next builds on it start from scratch and take longer."), { ok: __("Clear"), danger: true }],
  rm: (n) => [__("Remove the builder {0}?", n), __("Its container and its cache are removed. Images it built stay."), { ok: __("Remove"), danger: true }],
};

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-bd-open],[data-bd-remove],[data-bd-act],[data-bd-new]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.bdOpen) return openInside(d.name, () => api().DockerBuild(d.builder, d.bdOpen), buildHTML);
  if (d.bdRemove) { if (await dkAction("DockerRemoveBuild", d.builder, d.bdRemove)) return bdLoad(); return; }
  if (d.bdNew !== undefined) {
    return dkForm({
      title: __("New builder"), ok: __("Create"),
      intro: __("BuildKit in a container of its own: it builds for several platforms at once, and its cache is apart from the engine's. Its image is pulled the first time."),
      fields: [{ key: "name", label: __("Name"), placeholder: "multi" }, { key: "use", label: __("docker build uses it from now on"), kind: "check" }],
      submit: async (v) => { await api().DockerCreateBuilder(v.name, v.use); toast(__("Making the builder {0}", v.name), __("Activity shows its progress.")); },
    });
  }
  const ask = BD_ASK[d.bdAct];
  if (ask && !(await askConfirm(...ask(d.name)))) return;
  return task("DockerBuilderAction", d.bdAct, d.name);
});

window.addEventListener("DOMContentLoaded", () => {
  window.runtime.EventsOn("task:done", (t) => { if (t && dk.tab === "builds" && state.view === "docker") bdLoad(); });
});
