"use strict";
const $ = id => document.getElementById(id);
let topics = [], selected, cursor, request, loading = null, cluster, timer, following = false;
function stopLive() {
  clearTimeout(timer);
  following = false;
  $("live").textContent = T("Follow");
  $("live").classList.toggle("on", false);
}
function filterRows() {
  const needle = $("search").value.toLowerCase();
  for (const el of $("records").children) el.hidden = el.excluded || (!!needle && !el.matchesText(needle));
}
function node(tag, text) {
  const el = document.createElement(tag);
  el.textContent = text;
  return el;
}
function decode(value) {
  if (value === null) return "∅ null";
  if (value === "") return '"" (empty)';
  try {
    return new TextDecoder("utf-8", { fatal: true, ignoreBOM: true })
      .decode(Uint8Array.from(atob(value), c => c.charCodeAt(0)));
  } catch { return "Base64 · " + value; }
}
const short = (text, n) => text.length > n ? text.slice(0, n) + "…" : text;
function showRecord(r) {
  const row = node("details", ""), line = node("summary", "");
  row.record = r;
  row.offsetText = r.Offset;
  row.payloadSize = JSON.stringify(r).length;
  const time = localTime(r.Time);
  const cell = (cls, text) => { const el = node("span", text); el.className = cls; line.append(el); return el; };
  const check = node("input", "");
  check.type = "checkbox";
  check.title = T("Compare");
  check.onclick = e => { e.stopPropagation(); marked(); };
  line.append(check);
  cell("part", "P" + r.Partition);
  cell("o", r.Offset);
  cell("when", time).title = r.Time;
  cell(r.KeyError ? "bad" : r.Key === null ? "none" : "k", r.Key === null ? "∅ null" : short(r.KeyDecoded || decode(r.Key), 80));
  if (r.DecodeError) cell("bad", T("Schema error") + " · " + r.DecodeError);
  else cell(r.Value === null ? "none" : "v", r.Value === null ? "∅ null" : short(r.Decoded || decode(r.Value), 400).replace(/\s+/g, " "));
  row.append(line);
  row.matchesText = needle => [r.Offset, r.Time, time, decode(r.Key), decode(r.Value), r.Decoded, r.KeyDecoded,
    ...(r.Headers || []).flatMap(h => [h.Key, decode(h.Value)])].join("\n").toLowerCase().includes(needle);
  let rendered = false;
  row.ontoggle = () => {
    if (!row.open || rendered) return;
    rendered = true;
    row.append(recordDetail(r));
    row.scrollIntoView({block:"nearest"});
  };
  return row;
}
// Retry a read only when the agent or its port was briefly unavailable. A
// changed topic, a refused login or an incomplete page is a definite answer.
async function fetchJSON(path, signal, onRetry) {
  for (let attempt = 0; ; attempt++) {
    try {
      const response = await fetch(path, {signal, cache:"no-store"});
      if (response.ok) return await response.json();
      const error = new Error(await response.text());
      error.retryable = [429,502,503,504].includes(response.status) &&
        !/changed|outside|denied|authenticat|authoriz|incomplete|no visible/i.test(error.message);
      throw error;
    } catch (e) {
      if (signal?.aborted || attempt >= 2 || !(e.retryable || e instanceof TypeError)) throw e;
      onRetry?.();
      await new Promise(resolve => setTimeout(resolve, 700 * (attempt + 1)));
    }
  }
}
// failed clears what the answer would have replaced: old numbers must not
// stand as if they were read now.
async function load(path, done, failed) {
  request?.abort();
  const current = loading = request = new AbortController();
  $("status").className = "";
  $("status").title = "";
  $("status").textContent = T(following ? "Following…" : "Loading…");
  try {
    const data = await fetchJSON(path, current.signal, () => {
      if (request === current) $("status").textContent = T("Reconnecting…");
    });
    if (request !== current) return;
    $("status").textContent = "";
    done(data);
  } catch (e) {
    if (request !== current) return;
    stopLive();
    failed?.();
    $("status").className = "error";
    // Asking again for a topic that is no longer the same cannot work.
    const stale = /changed/i.test(e.message);
    $("status").textContent = stale ? T("This topic or cluster is no longer the one that was listed.") : T("Incomplete request") + " · " + e.message;
    $("status").title = e.message;
    if(typeof action==="function") {
      $("status").append(stale?action("Refresh cluster",refresh):action("Retry",()=>load(path,done,failed)));
      if(e.retryable||e instanceof TypeError) $("status").append(action(turkish?"Oturumu yeniden aç":"Reopen session",()=>parent.postMessage({type:"kafka-reopen",cluster:cluster||"unknown"},"*")));
    }
  } finally {
    if (loading === current) loading = null;
  }
}
function clearRecords() {
  cancelSearch();
  stopLive();
  cursor = undefined;
  $("live").disabled = true;
  $("search").hidden = true;
  $("search").value = "";
  $("table").hidden = true;
  $("table").classList.toggle("all", false);
  drawScale(null);
  $("next").disabled = true;
  $("records").replaceChildren();
  marked();
  $("meta").textContent = "";
}
function read(offset, live = false) {
  // The place on the scale holds still while the next page loads.
  if (!live) clearRecords();
  const p = selected.Partitions[$("partition").selectedIndex];
  const q = new URLSearchParams({topic:selected.Name, id:selected.ID, cluster, partition:p.Partition, offset, schema:$("schema").checked ? "1" : "0"});
  load("records?" + q, data => {
    cursor = data.Next;
    $("live").disabled = false;
    $("search").hidden = false;
    $("next").disabled = cursor === data.End;
    const rows = $("records");
    // A live view stays on the newest record unless the reader scrolled up.
    const newest = live ? rows.scrollHeight - rows.scrollTop - rows.clientHeight < 40 : offset === "last";
    for (const r of data.Records) rows.append(showRecord({...r,Partition:p.Partition}));
    let size = Array.from(rows.children).reduce((sum, row) => sum + row.payloadSize, 0);
    while (rows.childElementCount > 1 && (rows.childElementCount > 100 || size > 12 * 1024 * 1024)) {
      size -= rows.firstElementChild.payloadSize;
      rows.firstElementChild.remove();
    }
    $("table").hidden = !rows.childElementCount;
    if (rows.childElementCount) fitColumns();
    drawScale(data, rows.firstElementChild?.offsetText);
    filterRows();
    if (newest) rows.scrollTop = rows.scrollHeight;
    else if (!live) rows.scrollTop = 0;
    if(typeof applyFilter==="function" && currentFilter) applyFilter(currentFilter);
    const pending = !!data.Pending && data.Pending !== "0";
    $("meta").textContent = (pending ? "⚠ " + data.Pending + " " + T("offsets not committed yet (open transaction)") + ". " : "") +
      rows.childElementCount + " " + T("records on screen") + ", " + T("leader") + " " + data.Leader + ", " + T("replicas") + " " + data.Replicas + ", ISR " + data.ISR;
    $("meta").title = T("At most 100 records or about 12 MiB are kept on screen");
    $("meta").classList.toggle("warn", pending);
    if (live && following) {
      $("status").textContent = T("Following · next offset") + " " + cursor;
      timer = setTimeout(() => read(cursor, true), cursor === data.End ? 2000 : 450);
    } else if (!data.Records.length) $("status").textContent = T("No records at this offset.");
  });
}
function selectTopic(t) {
  selected = t;
  resetMonitor();
  setView("messages");
  $("empty").hidden = true;
  $("favorite").hidden = false;
  $("favorite").textContent=preferences.favorites.includes(t.Name)?"★":"☆";
  $("name").textContent = t.Name;
  $("name").title = /^A+=*$/.test(t.ID) ? T("This broker gives topics no id: a topic deleted and made again with the same name cannot be told apart.") : "";
  $("controls").hidden = !t.Partitions.length;
  $("partition").replaceChildren(...t.Partitions.map(p => new Option(p.Partition + (p.Problem ? " ⚠ " + p.Problem.split(":")[0] : ""), p.Partition)));
  $("offset").value = "";
  list();
  if (t.Partitions.length) read("last");
  else {request?.abort(); request = null; clearRecords(); $("status").textContent = t.Problem || T("No partitions available.");}
}
function list() {
  const filter = $("filter").value.toLowerCase();
  // Favorites first, Kafka's own topics last.
  const rank = t => preferences.favorites.includes(t.Name) ? 0 : t.Name.startsWith("__") ? 2 : 1;
  $("topics").replaceChildren(...topics.filter(t => (!favoritesOnly || preferences.favorites.includes(t.Name)) && t.Name.toLowerCase().includes(filter)).sort((a, b) => rank(a) - rank(b)).map(t => {
    const b = node("button", ""), problem = t.Problem || t.Partitions.find(p => p.Problem)?.Problem;
    b.topic = t;
    b.append(node("span", (rank(t) === 0 ? "★ " : "") + t.Name), node("span", (problem ? "⚠ " : "") + t.Partitions.length));
    b.title = problem || t.Partitions.length + " " + T("partitions");
    b.classList.toggle("internal", rank(t) === 2);
    b.classList.toggle("selected", selected === t);
    b.onclick = () => selectTopic(t);
    return b;
  }));
}
function refresh() {
  resetMonitor();
  clearRecords();
  topics = []; selected = null; list();
  $("controls").hidden = true;
  $("name").textContent = T("Select a topic");
  $("empty").hidden = false;
  $("favorite").hidden = true;
  for (const id of ["cluster","groupList","lagData"]) $(id).textContent = "";
  $("groupList").hidden = $("lag").hidden = $("schemaLabel").hidden = true;
  $("groups").disabled = true;
  load("cluster", data => {
    $("groups").disabled = false;
    cluster = data.cluster;
    onCluster(data);
    $("schemaLabel").hidden = !data.registry;
    topics = data.topics;
    $("cluster").textContent = topics.length + " " + T("topics") + ", " + data.brokers.length + " broker";
    $("cluster").title = T("Cluster") + " " + data.cluster;
    list();
    if (view !== "messages") $(view).onclick();
  });
}
function showLag() {
  stopLive();
  const group = $("groupList").value;
  const clear = () => { $("lagData").replaceChildren(); $("history").replaceChildren(); lags = []; };
  // An answer still on its way describes what is being replaced.
  lagEpoch++;
  if (group !== lastGroup) clear();
  load("lag?" + new URLSearchParams({group}), rows => {
    trackLag(group,rows);
    const peak = Math.max(1, ...rows.map(r => Number(r.Lag) || 0));
    $("lagData").replaceChildren(rows.length ? grid([["Topic"],["Partition","n"],["Committed","n"],["End","n"],["Lag","n"],["","lagbar"]],
      rows.map(r => [r.Topic, r.Partition, r.Commit || "–", r.End, r.Problem || r.Lag, lagBar(Number(r.Lag) || 0, peak)])) : node("p", T("No committed offsets")));
    if (rows.length) $("lagData").title = T("Lag is the high watermark minus the committed offset");
  }, clear);
}
$("groupList").onchange = $("lag").onclick = showLag;
$("messages").onclick = () => setView("messages");
$("groups").onclick = () => {
  stopLive();
  setView("groups");
  $("groupList").hidden = $("lag").hidden = true;
  $("lagData").textContent = "";
  load("groups", groups => {
    if (!groups?.length) { $("lagData").textContent = T("No visible groups"); return; }
    $("groupList").hidden = $("lag").hidden = false;
    const chosen = lastGroup;
    $("groupList").replaceChildren(...groups.map(g => new Option(g.Group, g.Group)));
    if (groups.some(g => g.Group === chosen)) $("groupList").value = chosen;
    showLag();
  });
};
$("live").onclick = () => {
  if (following) {
    request?.abort(); request = null;
    stopLive();
    $("status").textContent = T("Paused · next offset") + " " + cursor;
    return;
  }
  following = true;
  $("live").textContent = T("Pause");
  $("live").classList.toggle("on", true);
  read(cursor, true);
};
$("search").oninput = filterRows;
$("schema").onchange = () => read($("records").firstElementChild?.offsetText || "last");
$("filter").oninput = list;
$("refresh").onclick = refresh;
$("partition").onchange = $("last").onclick = () => read("last");
$("first").onclick = () => read("first");
$("go").onclick = () => read($("offset").value.trim());
$("next").onclick = () => read(cursor);
if(typeof window==="undefined") refresh();
