"use strict";

// One modal, one backend lease. Late reads cannot update another DB or key.
let redisView = null;
function closeRedisView() {
  const v = redisView;
  redisView = null;
  if (!v) return;
  v.cleanup?.();
  v.el.remove();
  if (v.session) api().CloseRedisView(v.session.token).catch(() => {});
}

function redisDisplay(b64, raw = false) {
  if (raw) return b64;
  try {
    const bytes = Uint8Array.from(atob(b64), c => c.charCodeAt(0));
    const text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(bytes);
    if (!/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/.test(text)) return text;
  } catch {}
  return "Base64 · " + b64;
}

// The two largest units, rounded down. "" when ms is not a plain duration.
function redisDuration(ms) {
  if (!/^\d{1,16}$/.test(ms)) return "";
  let n = Number(ms);
  if (n < 1000) return __("{0} ms", n);
  const parts = [];
  for (const [size, label] of [[86400000,"{0} d"],[3600000,"{0} h"],[60000,"{0} min"],[1000,"{0} s"]]) {
    const count = Math.floor(n / size);
    n %= size;
    if (count) parts.push(__(label, count));
    if (parts.length === 2 || parts.length && !count) break;
  }
  return parts.join(" ");
}

// A conflict or an unknown outcome needs a fresh look at the data. It must not
// share the look of a saved change.
function redisNoticeKind(err) {
  return /Redis changed\.|Write outcome unknown\./.test(String(err)) ? "warn" : "error";
}

function redisNotice(el, text, kind) {
  el.setAttribute("role", kind === "ok" ? "status" : "alert");
  el.dataset.kind = kind;
  el.textContent = text;
}

// Characters that take no or ambiguous space: format, separator and unusual
// space characters. Two keys may differ in nothing else.
const REDIS_HIDDEN = /[\p{Cf}\p{Zl}\p{Zp}\u00a0\u115f\u1160\u1680\u2000-\u200a\u202f\u205f\u2800\u3000\u3164]/gu;

// A key as text in quotes, with everything that cannot be seen spelled out,
// as in Go's confirmation. Combining marks only when a composed form exists.
function redisQuote(text) {
  const code = c => Array.from({length:c.length}, (_, i) => "\\u" + c.charCodeAt(i).toString(16).padStart(4, "0")).join("");
  let s = JSON.stringify(text);
  if (s !== s.normalize("NFC")) s = s.replace(/\p{M}/gu, code);
  return s.replace(REDIS_HIDDEN, code);
}

function redisHidden(text) {
  return /^\s|\s$/.test(text) || text.search(REDIS_HIDDEN) >= 0;
}

// A typed name may already exist on a page not shown. Only an edit that
// started from the entry's own row replaces it.
function redisEntryAction(action, kind, fromRow) {
  return action === "put" && !fromRow && ["hash","zset","set"].includes(kind) ? "add" : action;
}

// Validate syntax only. Indent the original tokens so duplicate keys,
// exponent notation and integers beyond Number.MAX_SAFE_INTEGER survive.
function redisPretty(text) {
  try { JSON.parse(text); } catch { return null; }
  let result = "", depth = 0, quoted = false, escape = false;
  for (const c of text) {
    if (quoted) {
      result += c;
      if (!escape && c === '"') quoted = false;
      escape = !escape && c === "\\";
    } else if (c === '"') { quoted = true; result += c; }
    else if (c === "{" || c === "[") {
      if (++depth > 64) return null;
      result += c + "\n" + "  ".repeat(depth);
    } else if (c === "}" || c === "]") result += "\n" + "  ".repeat(--depth) + c;
    else if (c === ",") result += ",\n" + "  ".repeat(depth);
    else if (c === ":") result += ": ";
    else if (!/\s/.test(c)) result += c;
    if (result.length > 524288) return null;
  }
  return result;
}

function redisDetail(p, raw, pretty = null) {
  if (p.kind === "none") return esc(__("Key no longer exists"));
  const ttl = p.ttl === "-1" ? __("No expiry") : p.ttl + " ms";
  const readable = Number(p.ttl) >= 1000 ? redisDuration(p.ttl) : "";
  const str = p.kind === "string";
  const pair = p.kind === "hash" || p.kind === "zset";
  let html = `<div class="rv-meta"><b>${esc(p.kind)}</b> · ${p.size} ${str ? __("bytes") : __("items")} · TTL ${readable ? `<strong>${esc(readable)}</strong> (${esc(ttl)})` : esc(ttl)}</div>`;
  if (!["string","list","hash","set","zset","stream"].includes(p.kind)) return html + __("Unsupported Redis type");
  if (pretty !== null && !raw) return html + `<pre>${esc(pretty)}</pre>`;
  if (str && p.size > 65536) html += `<p class="rv-warn">${__("Preview limited to the first 64 KiB")}</p>`;
  if (pair) html += `<div class="rv-pair rv-heading"><b>${p.kind === "hash" ? __("Field") : __("Member")}</b><b>${p.kind === "hash" ? __("Value") : __("Score")}</b></div>`;
  const hint = b => !raw && redisHidden(redisDisplay(b)) ? ` data-hidden="${esc(__("Has edge spaces or invisible characters"))}"` : "";
  const cell = b => `<pre dir="auto"${hint(b)}>${b === "" ? "<em>" + __("Empty") + "</em>" : esc(redisDisplay(b, raw))}</pre>`;
  if (p.kind === "stream") {
    for (let i=0;i<p.items.length;i+=3) {
      if (i===0 || p.items[i]!==p.items[i-3]) html += cell(p.items[i]);
      html += `<div class="rv-pair">${cell(p.items[i+1])}${cell(p.items[i+2])}</div>`;
    }
    return html;
  }
  for (let i = 0; i < p.items.length; i += pair ? 2 : 1)
    html += pair ? `<div class="rv-pair">${cell(p.items[i])}${cell(p.items[i+1])}</div>` : cell(p.items[i]);
  return html;
}

function redisInputValid(text, max) {
  const bytes = new TextEncoder().encode(text);
  return bytes.length <= max && !/[\0\r]/.test(text) &&
    new TextDecoder("utf-8", {ignoreBOM:true}).decode(bytes) === text;
}

// A second modal keeps the DB and key fixed while the user edits. The native
// confirmation is requested by Go, even if the frontend is bypassed.
function redisEditor(v, action, reload, preset = null) {
  const create = action === "create";
  const ticket = create ? v.create : v.page?.ticket;
  if (!ticket || v.editor || v.loading) return;
  const labels = {
    create: __("New key"), update: __("Edit value"), delete: __("Delete key"),
    put: __("Write entry"), remove: __("Remove entry"),
    expire: __("Set expiry"), persist: __("Remove expiry"),
  };
  const key = create ? "" : redisDisplay(v.key);
  const dlg = document.createElement("dialog");
  v.editor = dlg;
  dlg.className = "rv-edit";
  dlg.innerHTML = `<form><strong>${labels[action]}</strong>
    <div class="rv-target"></div>
    ${create ? `<label>${__("Key name")}<input name="key" required autocomplete="off"></label>` : "<pre></pre>"}
    ${create ? '<select name="kind"><option value="">String</option><option>hash</option><option>list</option><option>set</option><option>zset</option><option>stream</option></select>' : ""}
    ${create || ["put","remove"].includes(action) ? '<label data-field><span></span><textarea rows="1" name="field" spellcheck="false"></textarea></label>' : ""}
    ${create || action === "update" || action === "put" ? `<label data-value><span>${__("Value")}</span><textarea name="value" spellcheck="false"></textarea></label>` : ""}
    ${action === "remove" ? `<span>${__("Removing the last entry may delete the key.")}</span>` : ""}
    ${action === "update" ? `<span>${__("The original expiry is preserved.")}</span>` : ""}
    ${action === "expire" ? `<label>TTL (ms)<input name="millis" required pattern="[1-9][0-9]*" inputmode="numeric" placeholder="60000"></label>
    <div class="rv-presets">${["60000","3600000","86400000","604800000"].map(ms=>`<button type="button" class="btn small-btn" data-ms="${ms}">${redisDuration(ms)}</button>`).join("")}<strong data-echo></strong></div>` : ""}
    <output role="alert"></output><footer><button type="button" class="btn">${__("Cancel")}</button>
    <button type="submit" class="btn ${action === "delete" ? "danger" : "primary"}">${labels[action]}</button></footer></form>`;
  v.el.append(dlg);
  dlg.querySelector(".rv-target").innerHTML = v.el.querySelector(".rv-target").innerHTML;
  const form = dlg.querySelector("form");
  function fields() {
    const kind = create ? form.elements.kind.value : v.page.kind;
    const row = form.querySelector("[data-field]"), val = form.querySelector("[data-value]");
    if (row) {
      row.hidden = !kind || (kind==="list" && create);
      row.querySelector("span").textContent = ({
        list: action==="remove" ? __("Index (starts at 0)") : __("Index (leave empty to append)"),
        set:__("Member"), zset:__("Member"), hash:__("Field"),
        stream: action==="remove" ? __("Stream ID") : __("Field"),
      })[kind] || "";
    }
    if (val) {
      val.hidden = kind==="set";
      val.querySelector("span").textContent = kind==="zset" ? __("Score") : __("Value");
    }
  }
  if (create) form.elements.kind.onchange = fields;
  fields();
  if (preset) {
    form.elements.field.value = preset.field;
    form.elements.field.readOnly = true;
    if (form.elements.value) form.elements.value.value = preset.value;
  }
  if (!create) dlg.querySelector("pre").textContent = redisQuote(key);
  if (action === "expire") {
    // Milliseconds are exact but easy to misread by a digit: say them back.
    const input = form.elements.millis, echo = dlg.querySelector("[data-echo]");
    const say = () => { const s = redisDuration(input.value); echo.textContent = s && "= " + s; };
    input.oninput = say;
    for (const b of dlg.querySelectorAll("[data-ms]")) b.onclick = () => { input.value = b.dataset.ms; say(); input.focus(); };
  }
  if (action === "update") form.elements.value.value = redisDisplay(v.page.items[0]);
  let busy = false;
  function close() { v.editor = null; dlg.remove(); }
  dlg.oncancel = e => { e.preventDefault(); if (!busy) close(); };
  dlg.querySelector("footer button").onclick = () => { if (!busy) close(); };
  form.onsubmit = async e => {
    e.preventDefault();
    if (busy || redisView !== v) return;
    const c = { action, key:form.elements.key?.value ?? key, value:form.elements.value?.value ?? "", millis:form.elements.millis?.value ?? "" };
    c.kind = create ? form.elements.kind.value : ["put","remove"].includes(action) ? v.page.kind : "";
    c.field = form.querySelector("[data-field]")?.hidden ? "" : form.elements.field?.value ?? "";
    c.action = redisEntryAction(action, c.kind, !!preset);
    if (c.kind==="set") c.value="";
    if (!redisInputValid(c.field,65536)) { dlg.querySelector("output").textContent = __("Unsupported Redis change or invalid input."); return; }
    if (!redisInputValid(c.key,256) || !redisInputValid(c.value,65536) || (c.millis && !Number.isSafeInteger(Number(c.millis)))) {
      dlg.querySelector("output").textContent = __("Check the key (256 bytes), value (64 KiB) and TTL.");
      return;
    }
    busy = true;
    for (const b of form.querySelectorAll("button")) b.disabled = true;
    try {
      const ok = await api().RedisChange(v.session.token, ticket, c);
      if (redisView !== v) return;
      if (!ok) return;
      close();
      await reload(action, c.key);
    } catch (err) {
      if (redisView !== v) return;
      close();
      v.create = null;
      if (v.page) v.page.ticket = "";
      redisNotice(v.el.querySelector(".rv-result"), __(String(err)), redisNoticeKind(err));
      v.stale(true);
      v.el.querySelector("[data-create]").disabled = true;
      v.el.querySelector(".rv-actions").hidden = true;
    } finally {
      busy = false;
      for (const b of form.querySelectorAll("button")) b.disabled = false;
    }
  };
  dlg.showModal();
}

async function openRedisView(id, service, endpoint = null, engine = "") {
  closeRedisView();
  const el = document.createElement("dialog");
  const v = redisView = { el, scan: 0, detail: 0, db: 0, keys: new Set() };
  el.className = "rv";
  el.innerHTML = `<header><strong>Redis</strong><span class="rv-target"></span><b data-mode>${__("Read only")}</b>
    <button class="btn" data-close>${__("Close")}</button></header>
    <form><label>DB <input type="number" required min="0" max="65535" value="0"></label>
    <input type="text" autofocus aria-label="${__("Key pattern")}" title="MATCH" placeholder="${__("Key pattern, e.g. user:*")}" maxlength="128">
    <button class="btn primary" disabled>${__("Scan")}</button>
    <button type="button" class="btn" data-create disabled>${__("New key")}</button></form>
    <div class="rv-result" role="status"></div>
    <div class="rv-body"><section><div class="rv-count"></div><div class="rv-keys"></div>
    <button class="btn" data-more hidden>${__("Scan more")}</button></section>
    <section><div class="rv-tools"><label class="rv-check"><input type="checkbox"> Base64</label>
    <label class="rv-check" hidden data-json-label><input type="checkbox" data-json> JSON</label><time></time>
    <button class="btn" data-refresh disabled>${__("Refresh")}</button></div>
    <pre class="rv-key"></pre>
    <div class="rv-actions" hidden>
    <button class="btn" data-change="update">${__("Edit value")}</button>
    <button class="btn" data-change="put">${__("Write entry")}</button>
    <button class="btn" data-change="remove">${__("Remove entry")}</button>
    <button class="btn" data-change="expire">${__("Set expiry")}</button>
    <button class="btn" data-change="persist">${__("Remove expiry")}</button>
    <button class="btn danger" data-change="delete">${__("Delete key")}</button></div>
    <div class="rv-value"></div>
    <button class="btn" data-next hidden>${__("Next page")}</button></section></div>`;
  document.body.append(el);
  const get = s => el.querySelector(s);
  const count = get(".rv-count"), keys = get(".rv-keys"), value = get(".rv-value");
  const more = get("[data-more]"), next = get("[data-next]"), refresh = get("[data-refresh]");
  const raw = get('[type="checkbox"]');
  const json = get("[data-json]");
  const note = get(".rv-result");
  // What is on screen may no longer be what the server holds.
  v.stale = on => {
    value.classList.toggle("stale", on);
    refresh.classList.toggle("primary", on);
  };
  const label = key => {
    const s = redisQuote(redisDisplay(key,raw.checked));
    return s.length > 240 ? s.slice(0,240) + "…" : s;
  };
  const failed = (box, e) => { box.textContent = __(String(e)); box.classList.add("rv-error"); };
  const empty = text => {
    const p = document.createElement("p");
    p.className = "rv-empty";
    p.textContent = text;
    return p;
  };
  function controls() {
    const dirty = get('[type="number"]').valueAsNumber !== v.db;
    get("[data-create]").disabled = dirty || !v.create || v.loading;
    get(".rv-actions").hidden = dirty || !v.page?.ticket || raw.checked || v.loading;
    get('[data-change="persist"]').hidden = v.page?.ttl === "-1";
    get('[data-change="update"]').hidden = v.page?.kind !== "string";
    get('[data-change="put"]').hidden = get('[data-change="remove"]').hidden = v.page?.kind === "string";
    get("[data-mode]").textContent = get("[data-create]").disabled && get(".rv-actions").hidden ? __("Read only") : __("Confirm each change");
  }
  get('[type="number"]').oninput = controls;
  get("[data-close]").onclick = closeRedisView;
  el.oncancel = closeRedisView;
  el.addEventListener("keydown", e => e.stopPropagation());
  el.showModal();
  if (typeof redisToolbar === "function") redisToolbar(v);
  count.textContent = __("Loading…");
  function entryActions(p) {
    if (!p.ticket || raw.checked || p.kind==="string") return;
    value.classList.add("editable");
    const stream = p.kind==="stream";
    const pair = ["hash","zset"].includes(p.kind);
    const rows = value.querySelectorAll(pair || stream ? ".rv-pair:not(.rv-heading)" : "pre");
    rows.forEach((row,i)=>{
      const index = i*(stream ? 3 : pair ? 2 : 1);
      const encoded = p.items[index];
      if (stream && index && encoded === p.items[index-3]) return;
      const list = p.kind==="list";
      const field = list ? String(Number(v.start)+i) : redisDisplay(encoded);
      const text = list ? redisDisplay(encoded) : pair ? redisDisplay(p.items[index+1]) : "";
      const matches = (s,b) => {
        const bytes = new TextEncoder().encode(s), raw = atob(b);
        return bytes.length===raw.length && bytes.every((x,j)=>x===raw.charCodeAt(j));
      };
      if (!list && !matches(field,encoded)) return;
      let line = row;
      if (!pair && !stream) {
        line = document.createElement("div");
        line.className = "rv-row";
        row.replaceWith(line);
        line.append(row);
      }
      const actions = document.createElement("div");
      actions.className = "rv-inline rv-row-actions";
      if (list) actions.textContent = "#"+field;
      function button(action,label) {
        const b=document.createElement("button");
        b.className="btn";
        b.textContent=label;
        b.onclick=()=>{
          if (get('[type="number"]').valueAsNumber === v.db && p===v.page)
            redisEditor(v,action,reload,{field,value:text});
        };
        actions.append(b);
      }
      if ((list||pair) && matches(text,list ? encoded : p.items[index+1])) button("put",__("Edit"));
      button("remove",__("Remove"));
      line.append(actions);
    });
  }
  const show = () => {
    controls();
    value.classList.remove("rv-error", "editable");
    get(".rv-key").textContent = v.key == null ? "" : raw.checked ? v.key : redisQuote(redisDisplay(v.key));
    get("[data-json-label]").hidden = raw.checked || v.pretty == null;
    get("time").textContent = v.page ? v.readAt : "";
    if (v.page) {
      value.innerHTML = redisDetail(v.page, raw.checked, json.checked ? v.pretty : null);
      entryActions(v.page);
    }
  };
  async function detail(key, cursor = "0") {
    const rev = ++v.detail;
    v.stale(false);
    v.key = key;
    v.page = null;
    v.pretty = null;
    next.hidden = true;
    refresh.disabled = false;
    value.textContent = __("Loading…");
    show();
    try {
      const p = await api().RedisRead(v.session.token, { db:v.db, key, cursor });
      if (redisView !== v || rev !== v.detail) return;
      if (cursor !== "0" && p.kind !== v.kind) throw Error(__("Type changed. Refresh the key."));
      v.kind = p.kind;
      v.start = cursor;
      v.page = p;
      v.readAt = new Date().toLocaleTimeString();
      if (p.kind === "string" && p.size <= 65536) v.pretty = redisPretty(redisDisplay(p.items[0]));
      show();
      next.hidden = p.next === "0";
      value.parentElement.scrollTop = 0;
      return true;
    } catch (e) {
      if (redisView === v && rev === v.detail) failed(value, e);
    }
  }
  async function scan(reset) {
    const rev = ++v.scan;
    v.loading = true;
    v.create = null;
    controls();
    if (reset) {
      ++v.detail;
      v.key = v.page = null;
      v.pretty = null;
      v.db = get('[type="number"]').valueAsNumber;
      v.pattern = get('[type="text"]').value || "*";
      v.cursor = "0";
      v.keys.clear();
      v.bytes = 0;
      keys.replaceChildren();
      v.folders?.clear();
      next.hidden = refresh.disabled = true;
      v.stale(false);
      show();
      value.replaceChildren(empty(__("Select a key")));
    }
    const s = v.session;
    // The one line that says what a change will hit: name and DB stand out.
    get(".rv-target").innerHTML = [esc(s.engine),`<b>${esc(s.project)}</b>`,`<b>${esc(s.service)}</b>`,esc(s.container?.slice(0,12) || ""),`<b class="rv-db">DB ${v.db}</b>`].filter(Boolean).join(" / ");
    more.hidden = true;
    count.classList.remove("rv-error");
    keys.querySelector(".rv-empty")?.remove();
    count.textContent = __("Loading…");
    try {
      const p = await api().RedisRead(s.token, { db:v.db, pattern:v.pattern, cursor:v.cursor });
      if (redisView !== v || rev !== v.scan) return;
      v.cursor = p.next;
      v.create = p.ticket;
      for (const key of p.items) {
        if (v.keys.has(key)) continue;
        if (v.keys.size >= 2000 || v.bytes + key.length > 2097152) {
          count.textContent = __("Display limit reached. Narrow the pattern.");
          return;
        }
        v.keys.add(key);
        v.bytes += key.length;
        const btn = document.createElement("button");
        btn.type = "button";
        btn.textContent = label(key);
        btn._redisKey = key;
        btn.onclick = () => {
          const last = keys.querySelector(".selected");
          last?.classList.remove("selected");
          last?.removeAttribute("aria-current");
          btn.classList.add("selected");
          btn.setAttribute("aria-current", "true");
          if (note.dataset.kind === "ok") note.textContent = "";
          detail(key);
        };
        if (v.addKey) v.addKey(key,btn);
        else keys.append(btn);
      }
      count.textContent = __("Shown {0} · DB total {1}", v.keys.size, p.size);
      more.hidden = p.next === "0";
      if (!v.keys.size) keys.append(empty(more.hidden ? __("No matching keys") : __("No match yet. Scan more to keep looking.")));
      return true;
    } catch (e) {
      if (redisView === v && rev === v.scan) failed(count, e);
    } finally {
      if (redisView === v && rev === v.scan) { v.loading = false; controls(); }
    }
  }
  async function reload(action, key) {
    redisNotice(note, __("Change applied to DB {0}", v.db), "ok");
    const db = v.db;
    const expected = v.scan + 1;
    await scan(true);
    if (redisView !== v || expected !== v.scan || db !== v.db || action === "delete" || v.key != null) return;
    const encoded = btoa(String.fromCharCode(...new TextEncoder().encode(key)));
    await detail(encoded);
  }
  get("[data-create]").onclick = () => redisEditor(v, "create", reload);
  for (const b of el.querySelectorAll("[data-change]"))
    b.onclick = () => redisEditor(v, b.dataset.change, reload);
  raw.onchange = () => {
    for (const btn of keys.querySelectorAll("button"))
      btn.textContent=label(btn._redisKey);
    show();
  };
  json.onchange = show;
  // Keep a warning until the data has really been read again.
  refresh.onclick = async () => { if (await detail(v.key)) note.textContent = ""; };
  keys.onkeydown = e => {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    const all = [...keys.querySelectorAll("button, summary")].filter(b => b.offsetParent);
    const to = all[all.indexOf(e.target) + (e.key === "ArrowDown" ? 1 : -1)];
    if (to) { e.preventDefault(); to.focus(); }
  };
  next.onclick = () => detail(v.key, v.page.next);
  more.onclick = () => scan(false);
  v.rescan = () => scan(true);
  get("form").onsubmit = async e => { e.preventDefault(); if (v.session && await scan(true)) note.textContent = ""; };
  const root = endpoint || engine ? "" : state.workspace.root;
  function opened(session) {
    v.session = session;
    if (v.session.project.startsWith("cluster")) get('[type="number"]').disabled=true;
    if (redisView !== v) return api().CloseRedisView(v.session.token);
    get("form button").disabled = false;
    scan(true);
  }
  // Only where the workspace holds no login that works. It is kept for this session alone.
  function askLogin() {
    count.textContent = "";
    const form = redisLoginForm();
    count.after(form);
    const f = form.elements, button = form.querySelector("button"), out = form.querySelector("output");
    form.onsubmit = async e => {
      e.preventDefault();
      if (button.disabled) return;
      button.disabled = true;
      out.textContent = __("Connecting…");
      out.classList.remove("rv-error");
      try {
        const session = await api().OpenRedisLogin(root,id,service || "",engine,f.username.value.trim(),f.password.value);
        form.remove();
        count.textContent = __("Loading…");
        opened(session);
      } catch (err) {
        if (redisView !== v) return;
        if (redisNeedsLogin(err)) out.textContent = __("The Redis refused this login.");
        else out.textContent = __(String(err));
        out.classList.add("rv-error");
      } finally { button.disabled = false; }
    };
    f.password.focus();
  }
  try {
    let session;
    if (endpoint) session = await api().OpenRedisEndpoint(endpoint);
    else if (engine) session = await api().OpenRedisContainer(engine,id);
    else session = await api().OpenRedisView(root,id,service);
    endpoint = null;
    opened(session);
  } catch (e) {
    if (redisView === v && !endpoint && redisNeedsLogin(e)) askLogin();
    else failed(count, e);
  }
}

function redisNeedsLogin(e) { return /Redis asks for a login\./.test(String(e)); }

function redisLoginForm() {
  const form = document.createElement("form");
  form.className = "rv-login";
  form.autocomplete = "off";
  form.innerHTML = `<p>${__("This Redis asks for a login, and none that works was found in the workspace. Enter it here.")}</p>
    <label>${__("Username")}<input name="username" placeholder="default" spellcheck="false"></label>
    <label>${__("Password")}<input name="password" type="password" autocomplete="new-password"></label>
    <button class="btn primary">${__("Connect")}</button><output role="alert"></output>
    <small>${__("Credentials are kept only for this session.")}</small>`;
  return form;
}

document.addEventListener("click", e => {
  const b = e.target.closest("[data-redis-view]");
  if (b) openRedisView(b.dataset.redisView, b.dataset.redisService,null,b.dataset.redisEngine);
});
