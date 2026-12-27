"use strict";

function studioFamily(row) {
  return Math.floor(row.DownstreamStatus / 100);
}

// studioShare never rounds a few errors to none, nor nearly all to all. As markup.
function studioShare(n, all) {
  if (!all) return "—";
  const percent = 100 * n / all, text = percent.toFixed(1);
  if (n && text === "0.0") return "&lt;0.1%";
  if (n < all && text === "100.0") return "&gt;99.9%";
  return text + "%";
}

function studioStats(rows) {
  const times = rows.map(r => r.DurationMS).sort((a, b) => a - b);
  const percentile = p => times[Math.ceil(times.length * p / 100) - 1];
  const rate = family => studioShare(rows.filter(r => studioFamily(r) === family).length, rows.length);
  return { p95: percentile(95), p99: percentile(99), client: rate(4), server: rate(5) };
}

function studioTime(ms) {
  if (ms == null) return "—";
  return ms > 0 && ms < 0.01 ? "&lt;0.01 ms" : ms.toFixed(2) + " ms";
}

// studioShort is a time to compare at a glance; the request's details have it in full.
function studioShort(ms) {
  if (ms == null || ms < 1) return studioTime(ms);
  return ms < 10 ? ms.toFixed(1) + " ms" : ms < 1000 ? Math.round(ms) + " ms" : (ms / 1000).toFixed(2) + " s";
}

function studioClock(utc) {
  return new Date(utc).toLocaleTimeString([], {hourCycle: "h23", hour: "2-digit", minute: "2-digit", second: "2-digit"});
}

// studioDay: the day a request began on, "" for today's.
function studioDay(utc) {
  const day = new Date(utc).toLocaleDateString();
  return day === new Date().toLocaleDateString() ? "" : day;
}

function studioDetail(r) {
  const fields = [
    [__("Started"), new Date(r.StartUTC).toLocaleString() + " · " + r.StartUTC],
    [__("Total time"), studioTime(r.DurationMS)],
    [__("Time in the service"), studioTime(r.OriginDuration == null ? null : r.OriginDuration / 1e6)],
    [__("Status sent to the client"), r.DownstreamStatus],
    // 0: the gateway answered by itself.
    [__("Status from the service"), r.OriginStatus || "—"],
    [__("Router"), r.RouterName], [__("Service"), r.ServiceName], [__("Address"), r.ServiceAddr],
    ["Trace ID", r.TraceId], ["Span ID", r.SpanId],
  ];
  // studioTime is markup already ("&lt;0.01 ms").
  return `<div class="studio-detail-path mono"><b>${esc(r.RequestMethod)}</b> ${esc(r.RequestPath)}</div><div data-actions></div>` +
    fields.map(([key, value]) => `<div><span class="dim">${key}</span> <b>${typeof value === "string" && value.startsWith("&lt;") ? value : esc(String(value || "—"))}</b></div>`).join("");
}

// The button on the gateway's page, while its panel is not a tab there (its click: explorer.js).
function studioButton(s) {
  if (!s.gateway || state.workspace?.gatewayKind !== "traefik" || PN.panes.traefik) return "";
  return `<button class="btn xp-open tool-traefik" data-studio-open title="${__("The gateway's requests, and extra routes on it")}">${panelIcon("traefik")}${__("Open {0}", "Traefik Studio")}</button>`;
}

function openTrafficStudio() {
  // Open already, behind another screen: it goes on where it was.
  if (PN.panes.traefik) return panelGo("traefik");
  const { root, project } = state.workspace;
  const panel = document.createElement("dialog");
  panel.id = "traffic-studio";
  panel.tabIndex = -1;
  panel.ariaLabel = "Traefik Studio";
  panel.innerHTML = `<header class="studio-head"><h2>Traefik Studio</h2><span class="tag" title="${esc(project)}">${esc(project)}</span>
      <span class="dot starting" data-lamp></span><span class="small dim" data-status role="status"></span>
      <button class="btn small-btn" data-pause>${__("Pause")}</button><span class="spacer"></span>
      <button class="btn" data-tools>${__("Routes & tools")}</button></header>
    <div class="studio-stats"></div>
    <div class="studio-bar"><div class="seg"><button class="on" data-rows>${__("Requests")}</button><button data-map>${__("Traffic map")}</button></div>
      <input type="search" placeholder="${__("Filter by path, method, status, router or service")}" aria-label="${__("Filter by path, method, status, router or service")}"></div>
    <div class="studio-body"><div class="studio-list"></div>
      <aside class="studio-detail selectable" hidden></aside></div>
    <footer class="studio-foot small dim">
      <span>${__("Newest 5,000 requests, read every 2 seconds")}</span>
      <label title="${__("Paths are stored unencrypted. Unticking deletes them.")}"><input type="checkbox" data-save disabled> ${__("Keep paths on this device")}</label>
      <button class="btn danger small-btn" data-clear>${__("Clear history")}</button>
      <span class="warn-text" data-warning></span><span class="spacer"></span>
      <span class="row" data-pages hidden><button class="btn small-btn" data-prev aria-label="${__("Newer requests")}">←</button>
        <span data-page></span><button class="btn small-btn" data-next aria-label="${__("Older requests")}">→</button></span></footer>`;
  openPane("traefik", panel);
  const find = selector => panel.querySelector(selector);
  const list = find(".studio-list"), details = find(".studio-detail"), pause = find("[data-pause]");
  const search = find('input[type="search"]'), status = find("[data-status]");
  function tools(tab,row) {
    // Reading stops meanwhile; paused by hand, it stays so.
    const stay = paused && !held;
    setPaused(true);
    openStudioTools(panel, {Root:root, Project:project, Context:contextID}, tab, row, () => { if (!stay) setPaused(false); });
  }
  find("[data-tools]").onclick=()=>tools("routes");
  const save = find("[data-save]"), warning = find("[data-warning]"), map = find("[data-map]");
  let historyKey, gateway = "", cursor = "", mapping = false, revision = 0;
  let cleared = [], page = 0;
  const pageSize = 150;
  find("[data-prev]").onclick = () => { page--; unselect(); paint(); };
  find("[data-next]").onclick = () => { setPaused(true); page++; unselect(); paint(); };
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
  const show = value => {
    mapping = value;
    map.className = mapping ? "on" : "";
    find("[data-rows]").className = mapping ? "" : "on";
    unselect();
    paint();
  };
  map.onclick = () => show(true);
  find("[data-rows]").onclick = () => show(false);
  // Reading stopped for a request's details goes on when they are gone, whatever closed them.
  function unselect() {
    selected = null;
    details.hidden = true;
    if (held) setPaused(false);
  }
  find("[data-clear]").onclick = async () => {
    // Only what is there when it is asked: requests that come meanwhile stay.
    const asked = new Set(rows);
    if (!rows.length || !(await askConfirm(__("Clear the traffic list?"), save.checked
      ? __("Its {0} requests are removed, also from this device. The gateway's own log stays.", rows.length)
      : __("Its {0} requests are removed. The gateway's own log stays.", rows.length), {ok: __("Clear history"), danger: true}))) return;
    revision++;
    cleared = [...[...asked].map(r => r.LogID), ...cleared].slice(0,5000);
    rows = rows.filter(r => !asked.has(r));
    unselect();
    details.replaceChildren();
    persist();
    paint();
  };
  let rows = [], visible = [], timer, paused = false, busy = false, contextID, selected = null, held = false;
  // live: new requests came in; the reader's place in the list is kept.
  function paint(live = false) {
    const active = document.activeElement?.dataset || {}, focused = visible[active.index], first = visible[0];
    const q = search.value.trim().toLowerCase();
    visible = /^[1-5]xx$/.test(q) ? rows.filter(r => studioFamily(r) === Number(q[0])) : rows.filter(r => [r.RequestMethod, r.RequestPath, r.DownstreamStatus, r.RouterName, r.ServiceName, r.ServiceAddr]
      .some(v => String(v).toLowerCase().includes(q)));
    const s = studioStats(visible);
    page = Math.max(0, Math.min(page, Math.ceil(visible.length / pageSize) - 1));
    find("[data-pages]").hidden = mapping || visible.length <= pageSize;
    find("[data-prev]").disabled = !page;
    find("[data-next]").disabled = (page+1)*pageSize >= visible.length;
    find("[data-page]").textContent = (page+1) + " / " + Math.ceil(visible.length / pageSize);
    find(".studio-stats").innerHTML = [[__("Requests"), visible.length], ["4xx", s.client, "warn-text"], ["5xx", s.server, "bad-text"],
      ["P95", studioShort(s.p95)], ["P99", studioShort(s.p99)], [__("Busiest second"), studioPeak(visible)]].map(([label, value, alarm]) => {
      const text = `<span class="dim">${label}</span><strong class="${alarm && !["—", "0.0%"].includes(value) ? alarm : ""}">${value}</strong>`;
      return alarm ? `<button data-filter="${label}" aria-pressed="${q === label}" title="${__("Show only these requests")}">${text}</button>` : `<div>${text}</div>`;
    }).join("");
    if (active.filter) find(`[data-filter="${active.filter}"]`)?.focus();
    if (mapping && visible.length) {
      list.innerHTML = `<p class="dim">${__("Router, service and address each request was seen at. The most used is first.")}</p>` + studioMap(visible);
      return;
    }
    list.innerHTML = visible.length ? `<div class="studio-cols small dim"><span>${__("Time")}</span><span>${__("Status")}</span><span>${__("Method")}</span>
      <span>${__("Path")}</span><span>${__("Went to")}</span><span>${__("Duration")}</span></div>` +
      visible.slice(page*pageSize, (page+1)*pageSize).map((r, i, shown) => `${studioDay(r.StartUTC) !== (i ? studioDay(shown[i-1].StartUTC) : "")
        ? `<div class="studio-day small dim">${studioDay(r.StartUTC) || __("Today")}</div>` : ""}<button data-index="${page*pageSize+i}" class="mono"${r === selected ? ' aria-current="true"' : ""}>
      <span class="dim" title="${esc(r.StartUTC)}">${studioClock(r.StartUTC)}</span><b class="${r.DownstreamStatus >= 500 ? "bad-text" : r.DownstreamStatus >= 400 ? "warn-text" : ""}">${r.DownstreamStatus}</b>
      <span>${esc(r.RequestMethod)}</span><span title="${esc(r.RequestPath)}">${esc(r.RequestPath)}</span>
      <span class="dim">${esc(r.ServiceAddr || r.ServiceName || "—")}</span><span>${studioShort(r.DurationMS)}</span></button>`).join("")
      : rows.length ? `<div class="studio-empty"><p>${__("No request matches the filter.")}</p></div>`
      : `<div class="studio-empty"><h3>${__("No requests yet")}</h3>
      <p>${__("Studio reads the gateway's JSON access log. If it is on, send a request through the gateway and it shows up here.")}</p>
      <button class="btn primary" data-enable>${__("Access log setting")}</button></div>`;
    if (!live) return;
    const row = i => list.querySelector?.(`[data-index="${i}"]`);
    if (focused) row(visible.indexOf(focused))?.focus({preventScroll: true});
    if (list.scrollTop > 0) list.scrollTop += Math.max(0, visible.indexOf(first)) * (row(0)?.offsetHeight || 0);
  }
  // A failure gets a line of its own (style.css).
  function tell(text, failed = false) {
    status.textContent = text;
    find("[data-lamp]").className = "dot " + (failed ? "down" : paused ? "paused" : "docker");
    status.className = failed ? "bad-text" : "small dim";
  }
  function setPaused(value) {
    paused = value;
    clearTimeout(timer);
    pause.textContent = value ? __("Resume") : __("Pause");
    pause.className = "btn small-btn" + (value ? " on" : "");
    held = false;
    if (value) tell(__("Paused"));
    else {
      unselect();
      if (list.innerHTML) paint();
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
      tell(__("Live") + " · " + new Date().toLocaleTimeString() +
        (sample.Skipped ? " · " + __("{0} other log lines", sample.Skipped) : ""));
      if (gateway && sample.Gateway !== gateway) warning.textContent = __("The gateway was started again: requests from just before are not listed.");
      else if (sample.Limited && cursor) warning.textContent = __("Requests came faster than they are read: some are not listed. There is nothing to do, new ones go on being added.");
      else if (sample.Limited) warning.textContent = __("The list starts with the newest requests; older ones are not listed.");
      const next = studioMerge(rows, sample.Requests, 5000, cleared);
      if (cursor !== sample.Cursor || gateway !== sample.Gateway) cleared = [];
      cursor = sample.Cursor;
      gateway = sample.Gateway;
      if (list.innerHTML && next === rows) return;
      rows = next;
      if (save.checked) persist();
      paint(true);
    } catch (error) {
      if (!panel.open || paused) return;
      if (rows.length && !list.innerHTML) paint();
      tell(__("Cannot read traffic") + " · " + String(error), true);
    } finally {
      busy = false;
      if (panel.open && !paused) timer = setTimeout(refresh, 2000);
    }
  }
  find(".studio-stats").onclick = event => {
    const family = event.target.closest("[data-filter]")?.dataset.filter;
    if (!family) return;
    search.value = search.value.trim().toLowerCase() === family ? "" : family;
    search.oninput();
  };
  search.oninput = () => { page = 0; unselect(); paint(); };
  // Reading stops while a request is looked at, and goes on when its details are closed.
  function closeDetail() {
    unselect();
    paint();
  }
  list.onclick = event => {
    if (event.target.closest("[data-enable]")) return tools("routes");
    const button = event.target.closest("[data-index]");
    if (!button) return;
    const row = visible[Number(button.dataset.index)];
    const hold = held || !paused;
    setPaused(true);
    held = hold;
    selected = row;
    const index = button.dataset.index;
    paint();
    list.querySelector?.(`[data-index="${index}"]`)?.focus();
    details.innerHTML = `<div class="studio-detail-head"><b>${__("Request details")}</b><button class="btn small-btn" data-back>${__("Close details")}</button></div>` + studioDetail(row);
    const back = details.querySelector?.("[data-back]");
    if (back) back.onclick = closeDetail;
    const action = (title, run) => {
      const button = document.createElement("button");
      button.className = "btn";
      button.textContent = title;
      button.onclick = () => run(button);
      (details.querySelector?.("[data-actions]") || details).appendChild(button);
    };
    action(__("Edit request"), () => tools("client", row));
    if (row.TraceId) action(__("View trace"), () => tools("traces", row));
    if (["GET", "HEAD"].includes(row.RequestMethod)) action(__("Send again"), async button => {
      if (!(await askConfirm(__("Send this request again?"), row.RequestMethod + " " + state.workspace.gatewayUrl + row.RequestPath.slice(1) + "\n\n" +
        __("Only the method and the path are sent: no query, headers or body of the original."), {ok: __("Send")}))) return;
      button.disabled = true;
      try {
        const code = await api().StudioReplay(root, project, contextID, row.RequestMethod, row.RequestPath);
        button.textContent = __("Send again") + " · HTTP " + code;
      } catch (e) { tell(String(e), true); }
      finally { button.disabled = false; }
    });
    details.hidden = false;
  };
  pause.onclick = () => setPaused(!paused);
  panel.onkeydown = event => {
    if (event.key !== "Escape" || details.hidden) return;
    event.preventDefault();
    closeDetail();
  };
  panel.onclose = () => { clearTimeout(timer); closePane("traefik"); };
  panel.show();
  panelGo("traefik");
  // Not its first button: nothing is picked yet.
  panel.focus();
  status.textContent = __("Loading…");
  refresh();
}
