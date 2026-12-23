"use strict";

// Docker timestamps identify the log entries, StartUTC identifies the request start.
// Identical entries at the same timestamp form a multiset, not a single request.
function studioMerge(old, batch, limit = 5000, cleared = []) {
  const counts = new Map();
  for (const id of cleared) counts.set(id, (counts.get(id) || 0) + 1);
  for (const r of old) counts.set(r.LogID, (counts.get(r.LogID) || 0) + 1);
  const added = [];
  for (const r of batch) {
    const n = counts.get(r.LogID) || 0;
    if (n) counts.set(r.LogID, n - 1);
    else added.push(r);
  }
  if (!added.length) return old;
  return [...added.reverse(), ...old].slice(0, limit);
}

function studioRoutes(rows) {
  const routes = new Map();
  for (const row of rows) {
    const path = [row.RouterName, row.ServiceName, row.ServiceAddr].map(v => v || "—");
    const key = JSON.stringify(path);
    if (!routes.has(key)) routes.set(key, {path, requests: []});
    routes.get(key).requests.push(row);
  }
  return [...routes.values()].sort((a, b) => b.requests.length - a.requests.length);
}

// Count observed starts per UTC second, never extrapolate from a partial interval.
function studioPeak(rows) {
  const seconds = new Map();
  let peak = 0;
  for (const r of rows) {
    const second = r.StartUTC.slice(0, 19);
    const n = (seconds.get(second) || 0) + 1;
    seconds.set(second, n);
    peak = Math.max(peak, n);
  }
  return peak || "—";
}

function studioMap(rows) {
  const head = [__("Router"), "", __("Service"), "", __("Address"), "P95", "5xx", __("Requests")];
  return '<div class="studio-route-head small dim">' + head.map(h => "<span>" + h + "</span>").join("") + "</div>" + studioRoutes(rows).map(({path, requests}) => {
    const stats = studioStats(requests);
    const nodes = path.every(v => v === "—") ? "<span>" + __("No route matched") + "</span><i></i><span></span><i></i><span></span>"
      : path.map(v => "<span>" + esc(v) + "</span>").join("<i>→</i>");
    const share = n => (100 * n / rows.length).toFixed(2) + "%";
    const failed = requests.filter(r => studioFamily(r) === 5).length;
    // The bar: this path's share of the traffic, its 5xx in red.
    return '<div class="studio-route">' + nodes + "<b>" + studioShort(stats.p95) + '</b><b class="' + (failed ? "bad-text" : "") + '">' + stats.server +
      "</b><b>" + requests.length + '</b><div class="studio-share"><i style="width:' + share(requests.length - failed) +
      '"></i><i class="bad" style="width:' + share(failed) + '"></i></div></div>';
  }).join("");
}

function studioHistoryKey(context, root, project) {
  return "rihtim.studio.v1." + JSON.stringify([context, root, project]);
}

function studioReadHistory(key) {
  const raw = localStorage.getItem(key);
  if (raw === null) return null;
  const saved = JSON.parse(raw);
  const rows = saved.rows;
  if (typeof saved.gateway !== "string" || typeof saved.cursor !== "string" ||
    !Array.isArray(saved.cleared) || saved.cleared.length > 5000 ||
    !Array.isArray(rows) || rows.length > 5000 || rows.some(r =>
    !r || typeof r.LogID !== "string" || typeof r.StartUTC !== "string" ||
    typeof r.RequestPath !== "string" || typeof r.RequestMethod !== "string" ||
    !Number.isFinite(r.DurationMS) || r.DurationMS < 0 || !Number.isInteger(r.DownstreamStatus) ||
    r.DownstreamStatus < 100 || r.DownstreamStatus > 599)) throw Error(__("Invalid traffic history"));
  return saved;
}
