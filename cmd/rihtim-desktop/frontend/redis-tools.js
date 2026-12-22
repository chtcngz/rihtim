"use strict";

function redisDialog(parent, title) {
  const dlg = document.createElement("dialog");
  dlg.className = "rv-edit rv-extra";
  dlg.innerHTML = `<header><strong>${esc(title)}</strong><button type="button" class="btn">${__("Close")}</button></header><main></main>`;
  parent.append(dlg);
  dlg.querySelector("button").onclick = () => dlg.close();
  dlg.addEventListener("close", () => dlg.remove());
  dlg.addEventListener("keydown", e => e.stopPropagation());
  return dlg;
}

function redisConnection() {
  const dlg = redisDialog(document.body, __("Connect to Redis"));
  const main = dlg.querySelector("main");
  main.innerHTML = `<form autocomplete="off">
    <div class="rv-grid"><label>${__("Type")}<select name="mode"><option value="standalone">Standalone</option><option value="cluster">Cluster</option><option value="sentinel">Sentinel</option></select></label>
    <label>${__("Address")}<input name="address" required autofocus placeholder="127.0.0.1:6379"></label></div>
    <div class="rv-grid"><label>${__("Username")}<input name="username" placeholder="default"></label>
    <label>${__("Password")}<input name="password" type="password" autocomplete="new-password"></label></div>
    <fieldset hidden><legend>Sentinel</legend>
      <label>${__("Master name")}<input name="master" placeholder="mymaster"></label>
      <div class="rv-grid"><label>${__("Username")}<input name="sentinelUser"></label>
      <label>${__("Password")}<input name="sentinelPassword" type="password" autocomplete="new-password"></label></div>
    </fieldset>
    <label class="rv-check"><input name="tls" type="checkbox"> TLS</label>
    <div hidden data-certs><label>${__("CA certificate (PEM)")}<textarea name="ca"></textarea></label>
    <div class="rv-grid"><label>${__("Client certificate (PEM)")}<textarea name="cert"></textarea></label>
    <label>${__("Client key (PEM)")}<input type="file" accept=".pem,.key"></label></div></div>
    <label hidden data-node>${__("Primary node")}<select name="node"></select></label>
    <output role="alert"></output><button class="btn primary"></button>
    <small>${__("Credentials are kept only for this session.")}</small></form>`;
  const form = main.querySelector("form"), f = form.elements;
  const node = form.querySelector("[data-node]"), submit = form.querySelector("button");
  const status = form.querySelector("output");
  let rev = 0;
  function update() {
    rev++;
    form.querySelector("fieldset").hidden = f.mode.value !== "sentinel";
    f.master.required = f.mode.value === "sentinel";
    form.querySelector("[data-certs]").hidden = !f.tls.checked;
    node.hidden = true;
    f.node.replaceChildren();
    status.textContent = "";
    status.classList.remove("rv-error");
    submit.textContent = f.mode.value === "standalone" ? __("Connect") : __("Find primary nodes");
  }
  form.oninput = e => { if (e.target !== f.node) update(); };
  update();
  form.onsubmit = async e => {
    e.preventDefault();
    if (submit.disabled) return;
    const seq = rev;
    const cfg = Object.fromEntries(new FormData(form));
    cfg.tls = f.tls.checked;
    if (!cfg.tls) cfg.ca = cfg.cert = "";
    status.classList.remove("rv-error");
    status.textContent = __("Loading…");
    submit.disabled = true;
    try {
      const file = form.querySelector('[type="file"]').files[0];
      if (file && file.size > 65536) throw Error(__("Invalid client key"));
      cfg.key = cfg.tls && file ? await file.text() : "";
      if (!dlg.open || seq !== rev) return;
      if (cfg.mode !== "standalone" && node.hidden) {
        const nodes = await api().RedisNodes(cfg);
        if (!dlg.open || seq !== rev) return;
        for (const addr of nodes) f.node.add(new Option(addr,addr));
        node.hidden = false;
        status.textContent = __("Verify the address before connecting.");
        submit.textContent = __("Connect");
        return;
      }
      dlg.close();
      await openRedisView("", "", cfg);
    } catch(err) { status.classList.add("rv-error"); status.textContent = __(String(err)); }
    finally { submit.disabled = false; }
  };
  dlg.showModal();
}

function redisArgs(line) {
  // Preserve quoted whitespace, Unicode, backslashes and empty strings.
  const parts = [];
  let word = "", quote = "", started = false, escaped = false;
  for (const c of line) {
    if (escaped) { word += c; escaped = false; }
    else if (c === "\\") { escaped = started = true; }
    else if (quote) { if (c === quote) quote = ""; else word += c; }
    else if (c === '"' || c === "'") { quote = c; started = true; }
    else if (/\s/.test(c)) { if (started) parts.push(word); started = false; word = ""; }
    else { word += c; started = true; }
  }
  if (escaped || quote) throw Error(__("Unclosed quote or escape"));
  if (started) parts.push(word);
  return parts;
}

function redisTable(rows, head = null) {
  const cell = c => typeof c === "number" ? `<td class="num">${c}</td>` : `<td>${esc(c)}</td>`;
  return `<table>${head ? `<thead><tr>${head.map((h,i)=>`<th${typeof rows[0]?.[i] === "number" ? ' class="num"' : ""}>${esc(h)}</th>`).join("")}</tr></thead>` : ""}<tbody>${head && !rows.length ? `<tr><td class="rv-empty" colspan="${head.length}">${esc(__("No records"))}</td></tr>` : ""}${rows.map(row=>`<tr>${row.map(cell).join("")}</tr>`).join("")}</tbody></table>`;
}

function redisToolbar(v) {
  const bar = document.createElement("nav");
  bar.className = "rv-bar";
  const labels = {stats:__("Statistics"),slow:__("Slow log"),memory:__("Memory"),console:__("Console"),sub:"Pub/Sub"};
  bar.innerHTML = `<label class="rv-check"><input type="checkbox"> ${__("Folders")}</label>`+
    Object.entries(labels).map(([k,s])=>`<button class="btn" data-tool="${k}">${s}</button>`).join("");
  v.el.querySelector("header").after(bar);
  const toggle = bar.querySelector("input");
  toggle.onchange = () => { if (v.session) v.rescan(); };
  v.folders = new Map();
  v.addKey = (b64,btn) => {
    let parent = v.el.querySelector(".rv-keys");
    if (toggle.checked) {
      const path = redisDisplay(b64).split(":");
      let prefix = "";
      for (const part of path.slice(0,-1).slice(0,12)) {
        prefix += part+":";
        if (prefix.length>512) break;
        if (!v.folders.has(prefix)) {
          const dir = document.createElement("details");
          const summary = document.createElement("summary");
          summary.textContent = redisQuote(part).slice(1,-1)+":";
          dir.append(summary);
          parent.append(dir);
          v.folders.set(prefix,dir);
        }
        parent = v.folders.get(prefix);
      }
    }
    parent.append(btn);
  };
  bar.onclick = e => {
    const op = e.target.dataset.tool;
    if (!op || !v.session || v.loading) return;
    const dlg = redisDialog(v.el, labels[op]+" · "+v.el.querySelector(".rv-target").textContent);
    const main = dlg.querySelector("main");
    if (op === "sub") redisMessages(v,dlg,main);
    else redisReport(v,dlg,main,op);
    dlg.showModal();
  };
}

function redisReport(v,dlg,main,op) {
  const consoleMode = op === "console", memory = op === "memory";
  main.innerHTML = `<form><div class="rv-inline">${consoleMode || memory ? '<input required name="arg" autocomplete="off">' : ""}
    <button class="btn primary">${consoleMode ? __("Run") : __("Refresh")}</button>
    ${memory ? `<button type="button" class="btn" hidden>${__("Scan more")}</button><button type="button" class="btn" data-sample>${__("Scan up to 5,000")}</button>` : ""}</div>
    ${consoleMode ? '<small>GET · GETRANGE · TYPE · EXISTS · TTL · PTTL · HGET · HEXISTS · HLEN · LLEN · LINDEX · LRANGE · STRLEN · SCARD · SISMEMBER · ZCARD · ZSCORE · ZRANK · ZRANGE · XLEN · MEMORY USAGE · DBSIZE · TIME · LASTSAVE · PING</small>' : ""}
    <output role="status"></output></form><div class="rv-report"></div>`;
  const form = main.querySelector("form"), out = main.querySelector(".rv-report"), msg = main.querySelector("output");
  const more = form.querySelector('[type="button"]');
  if (consoleMode) form.elements.arg.value = "PING";
  if (memory) form.elements.arg.value = v.pattern || "*";
  const unique = new Map();
  let cursor = "0", pattern = "", bytes = 0;
  let sampling = false;
  async function run(reset) {
    if (form.querySelector("button").disabled) return;
    if (reset) {
      unique.clear(); bytes = 0; cursor = "0"; pattern = form.elements.arg?.value || "*";
      out.replaceChildren();
    }
    if (more) more.hidden=true;
    form.querySelector("button").disabled = true;
    msg.classList.remove("rv-error");
    msg.textContent = __("Loading…");
    let head = null, summary = "";
    try {
      const args = consoleMode ? redisArgs(form.elements.arg.value) : [];
      const p = await api().RedisTools(v.session.token,{op,db:v.db,cursor,pattern,args});
      if (!dlg.open || redisView !== v) return;
      const values = p.items.map(b=>redisDisplay(b)), rows = [];
      msg.textContent = "";
      if (memory) {
        let capped = false;
        for (let i=0;i<values.length;i+=3) {
          if (unique.has(p.items[i])) continue;
          if (unique.size>=5000 || bytes+p.items[i].length>2097152) { capped=true; break; }
          unique.set(p.items[i],[redisQuote(values[i]),values[i+1],Number(values[i+2])]);
          bytes += p.items[i].length;
        }
        const sorted = [...unique.values()].sort((a,b)=>b[2]-a[2]);
        const total = sorted.reduce((n,row)=>n+row[2],0);
        cursor=p.next;
        more.hidden = capped || cursor==="0";
        msg.textContent = __("Sampled {0} keys · {1} bytes · Largest 100",unique.size,total)+(capped ? " · "+__("Display limit reached. Narrow the pattern.") : "");
        const types = new Map();
        for (const [,kind,n] of sorted) {
          const stat = types.get(kind) || [kind,0,0];
          stat[1]++; stat[2]+=n;
          types.set(kind,stat);
        }
        summary = redisTable([...types.values()], [__("Type"),__("Keys"),__("Bytes")]);
        head = [__("Key name"),__("Type"),__("Bytes")];
        rows.push(...sorted.slice(0,100));
      } else if (op==="slow") {
        head = ["ID",__("Time"),"µs",__("Command")];
        for (let i=0;i<values.length;i+=4) rows.push([values[i],new Date(+values[i+1]*1000).toLocaleString(),Number(values[i+2]),values[i+3]]);
      } else if (op==="stats") {
        for (let i=0;i<values.length;i+=2) rows.push([values[i],values[i+1]]);
      } else {
        for (const value of values) rows.push([value]);
      }
      out.innerHTML = summary + redisTable(rows, head);
    } catch (e) { msg.classList.add("rv-error"); msg.textContent = __(String(e)); }
    finally { form.querySelector("button").disabled=false; }
  }
  form.onsubmit=e=>{e.preventDefault();run(true);};
  if (more) {
    const sample=form.querySelector("[data-sample]");
    sample.onclick=async()=>{
      if(sampling){sampling=false;return;}
      if (form.querySelector("button").disabled || !form.reportValidity()) return;
      sampling = true;
      sample.textContent=__("Stop");
      more.disabled = form.elements.arg.disabled = true;
      try {
        // Also cap sparse patterns so an empty MATCH cannot scan forever.
        for(let i=0;i<100 && sampling && dlg.open && redisView===v;i++){
          await run(i===0);
          if(more.hidden)break;
        }
      } finally {
        sampling=false;
        sample.textContent=__("Scan up to 5,000");
        more.disabled = form.elements.arg.disabled = false;
      }
    };
    more.onclick=()=>run(false);
    form.elements.arg.oninput=()=>{more.hidden=true;};
  }
  if (!consoleMode) run(true);
}

function redisMessages(v,dlg,main) {
  main.innerHTML = `<form><label>${__("Channel")}<input name="channel" required maxlength="256"></label>
    <div class="rv-inline"><button class="btn primary">${__("Subscribe")}</button>
    <button type="button" class="btn" data-stop>${__("Stop")}</button></div>
    <label>${__("Message")}<textarea name="message"></textarea></label>
    <button type="button" class="btn" data-publish>${__("Publish")}</button>
    <output></output></form><div class="rv-report"></div>`;
  const form=main.querySelector("form"), log=main.querySelector(".rv-report"), msg=form.querySelector("output");
  let id = "";
  const off=on("redis:message",(ticket,kind,b64)=>{
    if (ticket!==id || !dlg.open) return;
    if (kind==="subscribe") {msg.textContent=__("Subscribed");return;}
    if (kind==="end") {msg.textContent=__("Subscription ended");stop();return;}
    const row=document.createElement("pre");
    row.textContent=new Date().toLocaleTimeString()+"  "+redisDisplay(b64);
    log.prepend(row);
    while(log.childElementCount>50)log.lastChild.remove();
  });
  function stop() {
    if (id) api().RedisUnsubscribe(v.session.token,id).catch(()=>{});
    id="";
    form.elements.channel.disabled=false;
  }
  const cleanup=()=>{stop();off?.();};
  v.cleanup=cleanup;
  dlg.addEventListener("close",()=>{cleanup();if(v.cleanup===cleanup)v.cleanup=null;});
  form.querySelector("[data-stop]").onclick=()=>{stop();msg.textContent="";};
  form.onsubmit=async e=>{
    e.preventDefault();
    if(id)return;
    id=Array.from(crypto.getRandomValues(new Uint32Array(4))).join("-");
    const ticket=id;
    form.elements.channel.disabled=true;
    try {
      await api().RedisSubscribe(v.session.token,ticket,form.elements.channel.value);
      if(id!==ticket)await api().RedisUnsubscribe(v.session.token,ticket);
    } catch(err){if(id===ticket){stop();msg.textContent=__(String(err));}}
  };
  const publish=form.querySelector("[data-publish]");
  publish.onclick=async()=>{
    if(!form.reportValidity() || publish.disabled)return;
    publish.disabled=true;
    try{
      const n=await api().RedisPublish(v.session.token,form.elements.channel.value,form.elements.message.value);
      if(n>=0)msg.textContent=__("Delivered to {0} subscribers",n);
    }catch(err){msg.textContent=__(String(err));}
    finally{publish.disabled=false;}
  };
}

document.addEventListener("click", e=>{ if(e.target.closest("[data-redis-connect]"))redisConnection(); });
