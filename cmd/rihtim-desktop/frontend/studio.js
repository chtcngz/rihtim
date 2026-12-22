"use strict";

function studioStats(rows) {
  const times = rows.map(r => r.DurationMS).sort((a, b) => a - b);
  const percentile = p => times[Math.ceil(times.length * p / 100) - 1];
  const rate = family => rows.length
    ? (100 * rows.filter(r => Math.floor(r.DownstreamStatus / 100) === family).length / rows.length).toFixed(1) + "%"
    : "—";
  return { p95: percentile(95), p99: percentile(99), client: rate(4), server: rate(5) };
}

function studioTime(ms) {
  if (ms == null) return "—";
  return ms > 0 && ms < 0.01 ? "&lt;0.01 ms" : ms.toFixed(2) + " ms";
}

function studioDetail(r) {
  const fields = [
    ["StartUTC", r.StartUTC], ["RequestMethod", r.RequestMethod], ["RequestPath", r.RequestPath],
    ["RouterName", r.RouterName], ["ServiceName", r.ServiceName], ["ServiceAddr", r.ServiceAddr],
    ["Trace ID", r.TraceId], ["Span ID", r.SpanId], ["Origin (ms)", r.OriginDuration == null ? null : r.OriginDuration / 1e6],
    ["DownstreamStatus", r.DownstreamStatus], ["OriginStatus", r.OriginStatus], ["Duration (ms)", r.DurationMS]
  ];
  return fields.map(([key, value]) => `<div><span class="dim">${key}</span> <b>${esc(String(key === "OriginStatus" && !value ? "—" : value ?? "—") || "—")}</b></div>`).join("");
}

function openTrafficStudio() {
  const { root, project } = state.workspace;
  const panel = document.createElement("dialog");
  panel.id = "traffic-studio";
  panel.innerHTML = `<div class="row"><strong>Traefik Studio</strong>
    <span class="tag">${esc(project)}</span><span class="spacer"></span>
    <button class="btn" data-tools>${__("Routes & tools")}</button>
    <button class="btn" data-pause>${__("Pause")}</button><button class="btn" data-close>${__("Close")}</button></div>
    <div class="row"><button class="btn" data-map>${__("Traffic map")}</button>
      <label><input type="checkbox" data-save disabled> ${__("Keep paths on this device")}</label>
      <button class="btn" data-clear>${__("Clear history")}</button>
      <span class="small bad-text" data-warning></span></div>
    <div class="small dim">${__("Last 5,000 records · 2 s refresh · initial 200 lines")}
      <span data-status></span></div>
    <div class="studio-stats"></div>
    <input type="search" placeholder="${__("Filter by path, method, status, router or service")}">
    <div class="studio-list"></div>
    <div class="row" data-pages hidden><button class="btn" data-prev>←</button>
      <span data-page></span><button class="btn" data-next>→</button></div>
    <div class="studio-detail mono selectable" hidden></div>`;
  document.body.appendChild(panel);
  const find = selector => panel.querySelector(selector);
  const list = find(".studio-list"), details = find(".studio-detail"), pause = find("[data-pause]");
  const search = find('input[type="search"]'), status = find("[data-status]");
  function tools(tab,row) {
    setPaused(true);
    openStudioTools(panel, {Root:root, Project:project, Context:contextID}, tab, row, () => setPaused(false));
  }
  find("[data-tools]").onclick=()=>tools("routes");
  const save = find("[data-save]"), warning = find("[data-warning]"), map = find("[data-map]");
  let historyKey, gateway = "", cursor = "", mapping = false, revision = 0;
  let cleared = [], page = 0;
  const pageSize = 150;
  find("[data-prev]").onclick = () => { page--; details.hidden = true; paint(); };
  find("[data-next]").onclick = () => { setPaused(true); page++; details.hidden = true; paint(); };
  function persist() {
    if (!historyKey) return;
    try {
      if (save.checked) localStorage.setItem(historyKey, JSON.stringify({rows, gateway, cursor, cleared}));
      else localStorage.removeItem(historyKey);
    } catch {
      warning.textContent = __("Could not update local history");
    }
  }
  save.onchange = persist;
  map.onclick = () => {
    mapping = !mapping;
    map.textContent = mapping ? __("Requests") : __("Traffic map");
    details.hidden = true;
    paint();
  };
  find("[data-clear]").onclick = () => {
    revision++;
    cleared = [...rows.map(r => r.LogID), ...cleared].slice(0,5000);
    rows = [];
    details.hidden = true;
    details.replaceChildren();
    persist();
    paint();
  };
  let rows = [], visible = [], timer, paused = false, busy = false, contextID;
  function paint() {
    const q = search.value.trim().toLowerCase();
    visible = rows.filter(r => [r.RequestMethod, r.RequestPath, r.DownstreamStatus, r.RouterName, r.ServiceName, r.ServiceAddr]
      .some(v => String(v).toLowerCase().includes(q)));
    const s = studioStats(visible);
    page = Math.max(0, Math.min(page, Math.ceil(visible.length / pageSize) - 1));
    find("[data-pages]").hidden = mapping || visible.length <= pageSize;
    find("[data-prev]").disabled = !page;
    find("[data-next]").disabled = (page+1)*pageSize >= visible.length;
    find("[data-page]").textContent = (page+1) + " / " + Math.ceil(visible.length / pageSize);
    find(".studio-stats").innerHTML = [[__("Requests"), visible.length], ["4xx", s.client], ["5xx", s.server],
      ["P95", studioTime(s.p95)], ["P99", studioTime(s.p99)], [__("Observed peak RPS"), studioPeak(visible)]].map(([label, value]) =>
      `<div><span class="dim">${label}</span><strong>${value}</strong></div>`).join("");
    if (mapping && visible.length) {
      list.innerHTML = "<p>Router → Service → Address</p>" + studioMap(visible);
      return;
    }
    list.innerHTML = visible.length ? visible.slice(page*pageSize, (page+1)*pageSize).map((r, i) => `<button data-index="${page*pageSize+i}" class="mono">
      <span class="dim">${esc(r.StartUTC.slice(11, 19))} UTC</span><b>${esc(r.RequestMethod)}</b>
      <span>${esc(r.RequestPath)}</span><b class="${r.DownstreamStatus >= 400 ? "bad-text" : ""}">${r.DownstreamStatus}</b>
      <span>${studioTime(r.DurationMS)}</span><span>${esc(r.ServiceAddr || r.ServiceName || "—")}</span></button>`).join("")
      : rows.length ? __("No matches") : `<p>${__("No valid access records in this sample. Check traffic and JSON access logs on stdout.")}</p>
      <pre>gateway:
  static:
    accessLog:
      format: json</pre>${__("Merge into rihtim.yaml and apply from the Traefik tab. Keep filePath unset.")}`;
  }
  function setPaused(value) {
    paused = value;
    clearTimeout(timer);
    pause.textContent = value ? __("Resume") : __("Pause");
    if (!value) {
      details.hidden = true;
      refresh();
    }
  }
  async function refresh() {
    if (busy || paused || !panel.open) return;
    busy = true;
    try {
      if (!contextID) {
        contextID = (await api().ActiveDockerContext()).id;
        historyKey = studioHistoryKey(contextID, root, project);
        save.disabled = false;
        try {
          const saved = studioReadHistory(historyKey);
          save.checked = saved !== null;
          if (saved) {
            rows = saved.rows;
            gateway = saved.gateway;
            cursor = saved.cursor;
            cleared = saved.cleared;
          }
        } catch { warning.textContent = __("Invalid traffic history"); }
      }
      if (!panel.open || paused) return;
      const seq = revision;
      const sample = await api().TraefikTraffic(root, project, contextID, gateway, cursor);
      if (!panel.open || paused || seq !== revision) return;
      if (state.workspace?.root !== root || (CTX.active && CTX.active.id !== contextID)) return panel.close();
      status.textContent = new Date().toLocaleTimeString() + " · " + __("Skipped lines: {0}", sample.Skipped);
      if (sample.Limited || (gateway && sample.Gateway !== gateway)) warning.textContent = __("History may have gaps");
      const next = studioMerge(rows, sample.Requests, 5000, cleared);
      if (cursor !== sample.Cursor || gateway !== sample.Gateway) cleared = [];
      cursor = sample.Cursor;
      gateway = sample.Gateway;
      if (list.innerHTML && next === rows) return;
      rows = next;
      if (save.checked) persist();
      paint();
    } catch (error) {
      if (!panel.open || paused) return;
      if (rows.length && !list.innerHTML) paint();
      status.textContent = __("Cannot read traffic") + " · " + String(error);
    } finally {
      busy = false;
      if (panel.open && !paused) timer = setTimeout(refresh, 2000);
    }
  }
  search.oninput = () => { page = 0; details.hidden = true; paint(); };
  list.onclick = event => {
    const button = event.target.closest("[data-index]");
    if (!button) return;
    setPaused(true);
    const row = visible[Number(button.dataset.index)];
    details.innerHTML = studioDetail(row);
    for(const [tab,title] of [["client",__("Edit request")],["traces",__("View trace")]]) {
      if(tab==="traces"&&!row.TraceId) continue;
      const action=document.createElement("button");
      action.className="btn";
      action.textContent=title;
      action.onclick=()=>tools(tab,row);
      details.appendChild(action);
    }
    if (["GET", "HEAD"].includes(row.RequestMethod)) {
      const replay = document.createElement("button");
      replay.className = "btn";
      replay.textContent = __("Repeat path on localhost");
      replay.onclick = async () => {
        if (!window.confirm(__("Send to the local HTTP gateway without query, original headers or body?") + "\n" +
          row.RequestMethod + " " + state.workspace.gatewayUrl + row.RequestPath.slice(1))) return;
        replay.disabled = true;
        try {
          const code = await api().StudioReplay(root, project, contextID, row.RequestMethod, row.RequestPath);
          replay.textContent = __("Repeat path on localhost") + " · HTTP " + code;
        } catch (e) { replay.textContent = String(e); }
        finally { replay.disabled = false; }
      };
      details.appendChild(replay);
    }
    details.hidden = false;
  };
  pause.onclick = () => setPaused(!paused);
  find("[data-close]").onclick = () => panel.close();
  panel.onclose = () => { clearTimeout(timer); panel.remove(); };
  panel.showModal();
  status.textContent = __("Loading…");
  refresh();
}
