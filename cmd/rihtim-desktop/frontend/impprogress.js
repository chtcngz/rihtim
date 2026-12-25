// The screen a new workspace is created under: it covers the window (no other screen can be opened
// meanwhile), shows each step as the backend takes it (import:progress), how far the copy is, the
// log with how long each step took, and what failed. The steps' state is kept apart from the DOM
// (impReduce) so that it can be tested on its own.

const IMP_STEPS = {
  unpack: { title: __("Unpack the bundle") },
  read: { title: __("Read the project"), hint: __("docker compose config, from where the project is") },
  list: { title: __("List the files to copy"), hint: ".git, node_modules and the like are left out" },
  copy: { title: __("Copy the project"), hint: __("into the workspace folder; the original is not touched") },
  write: { title: __("Write rihtim.yaml") },
  open: { title: __("Open the workspace") },
  load: { title: __("Load the workspace"), hint: __("docker compose config in its own folder, and Docker asked") },
};
const IMP_ORDER = ["unpack", "read", "list", "copy", "write", "open", "load"];

// The steps a creation is expected to take: a bundle may turn out to be a compose project, whose
// steps then join as they come.
function impPlannedSteps(mode) {
  if (mode === "zip") return ["unpack", "open", "load"];
  if (mode === "inplace" || mode === "link") return ["read", "write", "open", "load"];
  return ["read", "list", "copy", "write", "open", "load"];
}

function impNewRun(mode) {
  const steps = {};
  for (const id of impPlannedSteps(mode)) steps[id] = { id, state: "wait" };
  return { steps, log: [], failed: null, finished: false, current: null };
}

// impReduce takes one import:progress event into run (and returns it).
function impReduce(run, e) {
  const id = e.step || run.current || "read";
  const s = run.steps[id] || (run.steps[id] = { id, state: "wait" });
  if (e.state === "run") {
    if (s.state === "wait") { s.state = "run"; s.started = e.at; }
    run.current = id;
    if (e.total !== undefined) Object.assign(s, { done: e.done || 0, total: e.total || 0, bytes: e.bytes || 0, totalBytes: e.totalBytes || 0 });
    if (e.current) s.file = e.current;
  } else if (e.state === "done") {
    s.state = "done";
    s.took = e.took || 0;
    s.file = "";
  } else if (e.state === "error") {
    s.state = "error";
    s.took = e.took || 0;
    run.failed = { step: id, text: e.text || "" };
    run.finished = true;
  }
  if (e.text) run.log.push({ at: e.at || 0, step: id, level: e.state === "error" ? "error" : "", text: e.text });
  else if (e.state === "done") run.log.push({ at: e.at || 0, step: id, level: "", text: `${IMP_STEPS[id] ? IMP_STEPS[id].title : id}${__(": done in {0}", impDur(e.took || 0))}` });
  return run;
}

// impDur: milliseconds as 850 ms, 4.2 s, 2 min 05 s.
function impDur(ms) {
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60000) return `${(ms / 1000).toFixed(1)} s`;
  const m = Math.floor(ms / 60000), s = Math.round((ms % 60000) / 1000);
  return `${__("{0} min {1} s", m, String(s).padStart(2, "0"))}`;
}

function impClock(ms) {
  const t = Math.floor(ms / 1000);
  return `${String(Math.floor(t / 60)).padStart(2, "0")}:${String(t % 60).padStart(2, "0")}`;
}

function impSize(n) {
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`;
  if (n >= 1 << 10) return `${Math.round(n / (1 << 10))} KB`;
  return `${n} B`;
}

// impStepDetail: the line under a running step (now: ms since the creation began).
function impStepDetail(s, now) {
  if (s.state === "done" || s.state === "error") return "";
  const n = (x) => Number(x || 0).toLocaleString("en-US");
  if (s.id === "list" && s.total) return `${__("{0} files found · {1}", n(s.total), impSize(s.totalBytes))}`;
  if (s.id === "copy" && s.total) {
    let line = `${__("{0} / {1} files · {2} / {3}", n(s.done), n(s.total), impSize(s.bytes), impSize(s.totalBytes))}`;
    const spent = now - (s.started || 0);
    if (s.done > 0 && spent > 2000 && s.done < s.total) {
      const left = (spent / s.done) * (s.total - s.done);
      line += ` ${__("· about {0} left", impDur(left))}`;
    }
    return line;
  }
  return "";
}

// impPercent: how far a step with a count is (null: it has none).
function impPercent(s) {
  if (s.id === "copy" && s.total) return s.state === "done" ? 100 : Math.floor((100 * (s.totalBytes ? s.bytes / s.totalBytes : s.done / s.total)));
  return null;
}

function impLogText(run) {
  return run.log.map((l) => `[${impClock(l.at)}.${String(Math.floor((l.at % 1000) / 100))}] ${l.level === "error" ? "ERROR " : ""}${l.text}`).join("\n");
}

// openImportProgress covers the window for the creation of a workspace. It returns
// {finish(ok), fail(error), closed}: finish shows it done and takes the screen away after a moment;
// fail keeps it, with the error and the log, until the developer goes back; closed resolves then.
function openImportProgress({ name, target, mode }) {
  const run = impNewRun(mode);
  const began = Date.now();
  let resolveClosed;
  const closed = new Promise((r) => { resolveClosed = r; });
  const back = document.createElement("div");
  back.className = "busy-lock imp-lock";
  back.setAttribute("role", "alertdialog");
  back.setAttribute("aria-modal", "true");
  back.setAttribute("aria-busy", "true");
  back.setAttribute("aria-labelledby", "imp-prog-title");
  back.innerHTML = `<div class="busy-box imp-box">
      <div class="imp-head"><div class="busy-title" id="imp-prog-title"><span class="spinner"></span><span class="imp-title-text"></span></div><span class="imp-clock mono dim">00:00</span></div>
      <div class="small dim mono selectable imp-target"></div>
      <ol class="imp-steps"></ol>
      <div class="imp-error hidden"></div>
      <details class="imp-log" open><summary>${__("Log")}</summary><pre class="block mono selectable"></pre></details>
      <div class="row imp-actions"><span class="small dim imp-note">${__("Other screens are locked until the workspace is created.")}</span><span class="spacer" style="flex:1"></span>
        <button class="btn hidden" data-imp-prog="copy">${__("Copy log")}</button>
        <button class="btn hidden" data-imp-prog="back">${__("Back to the settings")}</button>
        <button class="btn" data-imp-prog="cancel">${__("Cancel")}</button></div>
    </div>`;
  back.querySelector(".imp-title-text").textContent = `${__("Creating {0}…", name || __("the workspace"))}`;
  back.querySelector(".imp-target").textContent = target || "";
  const box = back.querySelector(".imp-box");

  // Nothing under it gets a click or a key; inside the box, its buttons and the log work.
  const inBox = (ev) => ev.target instanceof Node && box.contains(ev.target);
  const keyOk = (ev) => inBox(ev) && (ev.key === "Tab" || ev.key === "Enter" || ev.key === " " || ((ev.ctrlKey || ev.metaKey) && /^[ac]$/i.test(ev.key)));
  const stop = (ev) => {
    if (ev.type.startsWith("key")) {
      ev.stopImmediatePropagation();
      if (!keyOk(ev)) ev.preventDefault();
      return;
    }
    if (inBox(ev)) return;
    ev.preventDefault();
    ev.stopImmediatePropagation();
  };
  const events = ["mousedown", "click", "dblclick", "contextmenu", "wheel", "auxclick"];
  events.forEach((t) => window.addEventListener(t, stop, { capture: true, passive: false }));
  // Keys go through keymap.js's first listener: the shortcuts on window come after it.
  window.rihtimKeyLock = stop;

  const paint = () => {
    const now = Date.now() - began;
    back.querySelector(".imp-clock").textContent = impClock(now);
    const ids = IMP_ORDER.filter((id) => run.steps[id]);
    back.querySelector(".imp-steps").innerHTML = ids.map((id) => {
      const s = run.steps[id], meta = IMP_STEPS[id] || { title: id };
      const icon = s.state === "done" ? "✓" : s.state === "error" ? "✕" : s.state === "run" ? `<span class="spinner"></span>` : "○";
      const detail = impStepDetail(s, now);
      const pct = s.state === "run" ? impPercent(s) : null;
      const spent = s.state === "run" ? now - (s.started || 0) : 0;
      return `<li class="imp-step ${s.state}"><span class="imp-icon">${icon}</span><div class="imp-body">
          <div class="imp-step-row"><b>${esc(meta.title)}</b>${meta.hint ? ` <span class="dim small">${esc(meta.hint)}</span>` : ""}
            <span class="spacer" style="flex:1"></span><span class="mono small dim">${s.took !== undefined && s.state !== "run" ? impDur(s.took) : s.state === "run" && spent > 1500 ? impDur(spent) : ""}</span></div>
          ${detail ? `<div class="small dim">${esc(detail)}</div>` : ""}
          ${pct !== null ? `<div class="imp-bar"><span style="width:${pct}%"></span></div>` : ""}
          ${s.state === "run" && s.file ? `<div class="small dim mono imp-file">${esc(s.file)}</div>` : ""}
          ${s.state === "run" && spent > 20000 && (id === "read" || id === "load") ? `<div class="small warn-text">${__("docker compose is slow to answer: is Docker Desktop busy or starting?")}</div>` : ""}
        </div></li>`;
    }).join("");
    const pre = back.querySelector(".imp-log pre");
    const atEnd = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 24;
    pre.textContent = impLogText(run) || __("Starting…");
    if (atEnd) pre.scrollTop = pre.scrollHeight;
  };

  const off = on("import:progress", (e) => { impReduce(run, e || {}); paint(); });
  const timer = setInterval(paint, 500);
  if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
  document.body.appendChild(back);
  paint();

  const remove = () => {
    clearInterval(timer);
    if (typeof off === "function") off();
    events.forEach((t) => window.removeEventListener(t, stop, { capture: true }));
    if (window.rihtimKeyLock === stop) window.rihtimKeyLock = null;
    back.remove();
    resolveClosed();
  };
  const btn = (k) => back.querySelector(`[data-imp-prog="${k}"]`);
  btn("cancel").addEventListener("click", () => {
    btn("cancel").disabled = true;
    btn("cancel").textContent = __("Cancelling…");
    try { api().CancelImport(); } catch (e) { /* older build */ }
  });
  btn("back").addEventListener("click", remove);
  btn("copy").addEventListener("click", async () => {
    const text = impLogText(run);
    try { await navigator.clipboard.writeText(text); btn("copy").textContent = __("Copied"); } catch (e) {
      const sel = window.getSelection(), r = document.createRange();
      r.selectNodeContents(back.querySelector(".imp-log pre"));
      sel.removeAllRanges(); sel.addRange(r);
      document.execCommand("copy");
      btn("copy").textContent = __("Copied");
    }
  });
  btn("cancel").focus();

  return {
    run,
    closed,
    finish() {
      clearInterval(timer);
      for (const s of Object.values(run.steps)) if (s.state === "run" || s.state === "wait") s.state = "done";
      paint();
      back.setAttribute("aria-busy", "false");
      back.querySelector(".busy-title .spinner").outerHTML = `<span class="imp-ok">✓</span>`;
      back.querySelector(".imp-title-text").textContent = `${__("{0} is ready · {1}", name || __("The workspace"), impDur(Date.now() - began))}`;
      btn("cancel").classList.add("hidden");
      setTimeout(remove, 1200);
    },
    fail(error) {
      clearInterval(timer);
      const text = String(error || "").replace(/^Error:\s*/, "");
      if (!run.failed) impReduce(run, { step: run.current, state: "error", text, at: Date.now() - began });
      paint();
      back.setAttribute("aria-busy", "false");
      const cancelled = /^cancelled/.test(text);
      back.querySelector(".busy-title .spinner").outerHTML = `<span class="imp-fail">✕</span>`;
      back.querySelector(".imp-title-text").textContent = cancelled ? __("Creation cancelled") : __("Could not create the workspace");
      const step = run.failed && IMP_STEPS[run.failed.step];
      const err = back.querySelector(".imp-error");
      err.className = `note ${cancelled ? "info" : "error"} imp-error`;
      err.innerHTML = `${step && !cancelled ? `<b>${esc(step.title)}</b> ${__("failed:")} ` : ""}<span class="selectable">${esc(text)}</span>`;
      back.querySelector(".imp-note").textContent = cancelled ? __("What was written is removed: it can be created again.") : __("Nothing is left half made: fix it and create it again.");
      btn("cancel").classList.add("hidden");
      btn("copy").classList.remove("hidden");
      btn("back").classList.remove("hidden");
      btn("back").classList.add("primary");
      btn("back").focus();
    },
  };
}

if (typeof module !== "undefined") module.exports = { impPlannedSteps, impNewRun, impReduce, impStepDetail, impPercent, impDur, impLogText };
