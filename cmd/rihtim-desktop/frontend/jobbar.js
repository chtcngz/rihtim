// The job bar: a strip at the bottom of the window while a long operation runs (start the stack, a
// build, a pull, a backup…), so its progress shows from any screen, not only in Activity. It names the
// latest running task, how long it has run and its last line of output; a click opens it in Activity.
// Operations report no percentage, so the bar moves without one, except while images are pulled
// (pulls.js): then it shows how far they are, with a button to the Pulls panel. A task that ends within a second never
// shows; one that ends well leaves a short "done" behind, a failed one has its toast already.

const JOBBAR = { shownFor: null, done: null, doneTimer: 0, tick: 0, pending: 0, paintQueued: false };
const JOBBAR_DELAY = 1000;   // ms a task runs before the bar shows it
const JOBBAR_DONE = 4000;    // ms the "done" line stays

function jobbarElapsed(t, end) {
  const s = Math.max(0, Math.round(((end || Date.now()) - Date.parse(t.started)) / 1000));
  if (!isFinite(s)) return "";
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, "0")}s`;
  return `${Math.floor(s / 3600)}h ${String(Math.floor(s / 60) % 60).padStart(2, "0")}m`;
}

// The last line of a task's output that says something, without terminal colors.
function jobbarLastLine(id) {
  const out = (state.taskOutput[id] || "").slice(-4000).replace(/\x1b\[[0-9;?]*[A-Za-z]/g, "");
  const lines = out.split(/\r\n|\n|\r/).map((l) => l.trim()).filter(Boolean);
  return lines.length ? lines[lines.length - 1] : "";
}

// Running tasks old enough to show, the latest first.
function jobbarRunning() {
  const now = Date.now();
  return state.tasks.filter((t) => t.running && !(now - Date.parse(t.started) < JOBBAR_DELAY));
}

function paintJobbar() {
  const bar = document.getElementById("jobbar");
  if (!bar) return;
  const running = jobbarRunning();
  const young = state.tasks.some((t) => t.running && !running.includes(t));
  // A task too young to show is looked at again once it is old enough.
  clearTimeout(JOBBAR.pending);
  if (young) JOBBAR.pending = setTimeout(paintJobbar, JOBBAR_DELAY / 2);

  // One that was shown and ended well: "done" for a moment.
  if (JOBBAR.shownFor && !running.some((t) => t.id === JOBBAR.shownFor)) {
    const t = state.tasks.find((x) => x.id === JOBBAR.shownFor);
    if (t && !t.running && !t.error) {
      JOBBAR.done = { id: t.id, title: t.title, label: t.label, took: jobbarElapsed(t) };
      clearTimeout(JOBBAR.doneTimer);
      JOBBAR.doneTimer = setTimeout(() => { JOBBAR.done = null; paintJobbar(); }, JOBBAR_DONE);
    }
    JOBBAR.shownFor = null;
  }

  const t = running[0];
  if (t) {
    JOBBAR.shownFor = t.id;
    JOBBAR.done = null;
    const more = running.length - 1;
    const line = jobbarLastLine(t.id);
    bar.className = "jobbar running";
    bar.innerHTML = `<div class="jobbar-track"><div class="jobbar-fill"></div></div>
      <div class="jobbar-row">
        <button class="jobbar-open" data-jobbar-open="${esc(t.id)}" title="${__("Open it in Activity")}">
          <span class="spinner"></span>
          <span class="jobbar-title">${esc(t.label || t.title)}</span>
          <span class="jobbar-time">${esc(jobbarElapsed(t))}</span>
          <span class="jobbar-line">${esc(line)}</span>
          ${more > 0 ? `<span class="jobbar-more" title="${esc(running.slice(1).map((x) => x.label || x.title).join("\n"))}">${__("+{0} more", more)}</span>` : ""}
        </button>
        ${typeof jobbarPullsHTML === "function" ? jobbarPullsHTML() : ""}
        <button class="btn small-btn" data-cancel="${esc(t.id)}" title="${__("Stop this operation")}">${__("Cancel")}</button>
      </div>`;
    // The pulls said their sizes: the bar shows how far they are instead of moving.
    const pt = typeof pullsTotal === "function" ? pullsTotal() : null;
    const fill = bar.querySelector(".jobbar-fill");
    if (fill && pt && pt.count && pt.pct !== null) { fill.style.animation = "none"; fill.style.left = "0"; fill.style.width = pt.pct + "%"; }
  } else if (JOBBAR.done) {
    bar.className = "jobbar done";
    bar.innerHTML = `<div class="jobbar-row">
        <button class="jobbar-open" data-jobbar-open="${esc(JOBBAR.done.id)}" title="${__("Open it in Activity")}">
          <span class="ok">✓</span>
          <span class="jobbar-title">${esc(JOBBAR.done.label || JOBBAR.done.title)}</span>
          <span class="jobbar-time">${__("done in {0}", esc(JOBBAR.done.took))}</span>
        </button>
      </div>`;
  } else {
    bar.className = "jobbar hidden";
    bar.innerHTML = "";
  }
  const shown = !!(t || JOBBAR.done);
  document.body.classList.toggle("has-jobbar", shown);
  // The elapsed time moves while something runs.
  if (t && !JOBBAR.tick) JOBBAR.tick = setInterval(paintJobbar, 1000);
  if (!t && JOBBAR.tick) { clearInterval(JOBBAR.tick); JOBBAR.tick = 0; }
}

// Output arrives in many small pieces: the bar repaints at most once a frame.
function jobbarOutput() {
  if (JOBBAR.paintQueued) return;
  JOBBAR.paintQueued = true;
  requestAnimationFrame(() => { JOBBAR.paintQueued = false; paintJobbar(); });
}

paintJobbar();
