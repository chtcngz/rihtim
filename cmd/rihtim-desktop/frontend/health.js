// Disk warnings on every screen: a drive of this computer running out of space (the system drive,
// the one Docker Desktop's disk image is on, and the one a Linux engine keeps its data on), and Docker holding much it could free. Quiet when all is
// well; a calm note above the Docker menu when not, which opens the screen to act on it.
"use strict";

const HL = { data: null, loading: false };

async function loadHealth() {
  if (HL.loading) return;
  HL.loading = true;
  try { HL.data = await api().DiskHealth(); } catch (e) { /* a nicety: no warning */ }
  HL.loading = false;
  paintHealth();
}

function healthWarnings() {
  const h = HL.data;
  if (!h) return [];
  const out = [];
  const dockerMounts = (h.docker || []).map((x) => x.mount);
  for (const d of h.disks || []) {
    if (!d.system && !d.dockerData && !dockerMounts.includes(d.mount)) continue;
    const lvl = driveLevel(d);
    if (!lvl) continue;
    const img = (h.docker || []).filter((x) => x.mount === d.mount).reduce((a, x) => a + x.size, 0);
    out.push({
      level: lvl, go: "computer",
      title: `${d.mount} is ${Math.round(d.usage)}% full`,
      body: `${bytes(d.free)} free of ${bytes(d.total)}${img ? ` · Docker's disk image ${bytes(img)}` : ""}${d.dockerData ? ` · Docker's data (${d.dockerRoot})` : ""}`,
    });
  }
  const usage = h.dockerUsage || [];
  const total = usage.reduce((a, u) => a + u.size, 0);
  const free = usage.reduce((a, u) => a + u.reclaimable, 0);
  if (free >= 10e9 || (total >= 5e9 && free / total >= 0.5)) {
    out.push({
      level: free >= 30e9 ? "bad" : "warn", go: "overview",
      title: `Docker can free ${bytes(free)}`,
      body: `of ${bytes(total)}: unused images, stopped containers, build cache`,
    });
  }
  return out;
}

function paintHealth() {
  const el = document.getElementById("health");
  if (!el) return;
  const list = healthWarnings();
  el.classList.toggle("hidden", !list.length);
  el.innerHTML = list.map((w) => `<button class="health-item ${w.level}" data-health="${w.go}" title="Open ${w.go === "computer" ? "This computer" : "Docker's overview"}">
      <span class="hi-icon">${w.level === "bad" ? "!" : "◔"}</span>
      <span class="hi-text"><b>${esc(w.title)}</b><span>${esc(w.body)}</span></span>
    </button>`).join("");
}

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-health]");
  if (!el) return;
  dk.tab = el.dataset.health;
  state.view = "docker";
  render();
});

window.addEventListener("DOMContentLoaded", () => {
  setTimeout(loadHealth, 1500);
  setInterval(loadHealth, 120000);
});
