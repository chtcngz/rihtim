"use strict";

const studioMethods = ["GET","HEAD","POST","PUT","PATCH","DELETE","OPTIONS"];

// Each mode: its name, and what to know before picking it.
const studioModes = {
  docker: [__("Docker container"), __("The service's container. While the switch has it stopped because the service runs on this computer, requests go there.")],
  ide: [__("This computer (IDE)"), __("Always the service's local port on this computer.")],
  split: [__("Split between two services"), __("Each request goes to one of the two.")],
  mirror: [__("Copy to a second service"), __("The first service answers. The second gets a copy and its answer is dropped. GET or HEAD only.")],
  mock: [__("Fixed answer (mock)"), __("Answers without a service until the time is over; then requests go where they went before. The time starts when you apply.")],
  chaos: [__("Delays and errors"), __("Slows requests down and fails some of them until the time is over. The time starts when you apply.")],
  inspect: [__("Record bodies"), __("Keeps JSON bodies in memory for five minutes; see Captures. Known secret fields are masked, other personal data is not.")],
};
const studioFields = {
  Secondary:["split","mirror"], Percent:["split","mirror","chaos"], Seconds:["mock","chaos","inspect"],
  Delay:["chaos"], Status:["mock","chaos"], Body:["mock","chaos"],
  Target:["docker","ide","split","mirror","inspect","chaos"],
};
const studioPercent = {split:__("Sent to the second service (%)"), mirror:__("Copied to the second service (%)"), chaos:__("Requests that fail (%)")};

function studioOptions(values, selected) {
  // What is set and no longer on offer (a service taken out of rihtim.yaml) is shown, not silently emptied.
  if(selected&&!values.some(v=>(Array.isArray(v)?v[0]:v)===selected))values=[...values,[selected,selected+" ("+__("not found")+")"]];
  return values.map(v=>Array.isArray(v)?v:[v,v||"—"])
    .map(([x,label])=>`<option value="${esc(x)}" ${x===selected?"selected":""}>${esc(label)}</option>`).join("");
}

// studioExpiry: when the route in effect under this name ends, ms; 0 when it has no end.
function studioExpiry(rule, store) {
  const live=(store.Current.Rules||[]).find(r=>r.Name===rule.Name&&r.Mode===rule.Mode&&!r.Disabled);
  // The agent counts from the whole second of the revision (studio.go).
  return live&&!rule.Disabled&&studioFields.Seconds.includes(live.Mode)?(Math.floor(store.Revision/1000)+live.Seconds)*1000:0;
}

function studioExpiryTag(end, now=Date.now()) {
  if(!end)return "";
  return end>now?`<span class="tag warnt">${__("until {0}",new Date(end).toLocaleTimeString([],{hourCycle:"h23",hour:"2-digit",minute:"2-digit",second:"2-digit"}))}</span>`
    :`<span class="tag bad">${__("time is over")}</span>`;
}

// studioError names a route as its owner does: Traefik's and the checks' name is studio-<name>-<revision>.
function studioError(text, rules) {
  for(const {Name} of rules||[])if(/^[a-z0-9-]+$/.test(Name))text=text.replace(new RegExp("\\bstudio-"+Name+"-\\d{10,}(@file)?(?![\\w-])","g"),Name);
  return text;
}

function studioRuleTitle(rule) {
  return `<b>${esc(rule.Name||__("New route"))}</b><span class="tag${rule.Disabled?"":" route"}">${esc(rule.Disabled?__("Off"):studioModes[rule.Mode]?.[0]||rule.Mode)}</span>
    <span class="mono">${esc([rule.Method,(rule.Host||"")+rule.Path].filter(Boolean).join(" "))}${rule.Target&&rule.Mode!=="mock"?" → "+esc(rule.Target+(studioFields.Secondary.includes(rule.Mode)&&rule.Secondary?" + "+rule.Secondary+" "+rule.Percent+"%":"")):""}</span>`;
}

function studioRuleForm(rule, settings, index) {
  const field=(key,label,attrs="")=>`<label>${label}<input type="text" name="${key}" value="${esc(rule[key]??"")}" ${attrs}></label>`;
  const select=(key,label,list)=>`<label>${label}<select name="${key}">${studioOptions(list,rule[key])}</select></label>`;
  const check=(key,label)=>`<label class="studio-check"><input type="checkbox" name="${key}" ${rule[key]?"checked":""}>${label}</label>`;
  const number=(key,label,min,max)=>`<label><span>${label}</span><input type="number" name="${key}" value="${esc(rule[key]??"")}" min="${min}" max="${max}"></label>`;
  const targets=["",...(settings.Targets||[])];
  const changes=["ReplacePath","AddPrefix","Origin","Rate","Chain","Compress","TLS","Strip","Entry"].some(k=>rule[k]);
  return `<details data-rule="${index}" ${rule.Name?"":"open"}><summary><span data-title>${studioRuleTitle(rule)}</span>
      <label class="studio-check studio-switch"><input type="checkbox" name="Disabled" data-inverted ${rule.Disabled?"":"checked"}>${__("On")}</label></summary>
    <h4>${__("Which requests")}</h4>
    <div class="studio-grid">
      ${field("Name",__("Route name"),'placeholder="api-dev"')}${field("Path",__("Path starts with"),'placeholder="/api"')}
      ${field("Host",__("Host (optional)"),'placeholder="api.localhost"')}${select("Method",__("Method"),[["",__("Any method")],...studioMethods])}
      ${field("Header",__("Header (optional)"),'placeholder="X-Debug"')}${field("Value",__("Header value"))}
      ${number("Priority",__("Priority (higher wins)"),1,1000000)}
    </div>
    <h4>${__("What happens to them")}</h4>
    <div class="studio-grid">
      ${select("Mode",__("Routing mode"),Object.entries(studioModes).map(([k,[label]])=>[k,label]))}${select("Target",__("Service"),targets)}
      ${select("Secondary",__("Second service"),targets)}${number("Percent",__("Percent"),0,100)}
      ${number("Seconds",__("Active for (seconds)"),1,3600)}${number("Delay",__("Delay (ms)"),0,30000)}${number("Status",__("Status code"),200,599)}
    </div>
    <p class="studio-hint" data-mode-hint></p>
    <label>${__("Response body")}<textarea name="Body" rows="3">
${esc(rule.Body||"")}</textarea></label>
    <details class="studio-more" ${changes?"open":""}><summary>${__("Path, TLS, CORS, limits and middlewares")}</summary>
      <div class="studio-grid">
        ${check("Strip",__("Remove the matched path"))}${check("Compress",__("Compress responses"))}${check("TLS","TLS (HTTPS)")}
        ${field("ReplacePath",__("Replace the path with"),'placeholder="/v2/orders"')}${field("AddPrefix",__("Add before the path"),'placeholder="/v2"')}
        ${select("Entry",__("Entry point"),[["",__("Default")],...(settings.Entries||[])])}
        ${field("Origin",__("Allow CORS from"),'placeholder="http://localhost:3000"')}${number("Rate",__("Requests per second (0: no limit)"),0,100000)}
        ${field("Chain",__("Your middlewares"),'placeholder="auth@file audit@docker"')}
      </div>
      <p class="studio-hint">${__("Applied in this order: remove, replace, add, compress, CORS, limit, your middlewares. TLS on localhost names uses a self-signed certificate: browsers warn.")}</p>
    </details>
    <div class="studio-rule-foot"><button class="btn danger" data-remove="${index}">${__("Remove route")}</button></div></details>`;
}

function studioReadPolicy(main, policy) {
  const rules=Array.from(main.querySelectorAll("[data-rule]"), box=>{
    const r={};
    for(const input of box.querySelectorAll("[name]")){
      r[input.name]=input.type==="checkbox"?input.checked!==(input.dataset?.inverted!==undefined):input.type==="number"?Number(input.value):input.value;
    }
    return r;
  });
  return {Rules:rules,Trace:main.querySelector("[data-trace]").checked,Access:main.querySelector("[data-access]").checked,
    CertVersion:main.querySelector("[data-renew]").checked?Date.now():policy.CertVersion||0};
}

function studioCollectionItem(form) {
  return {Method:form.Method, Host:form.Host, Path:form.Path.split(/[?#]/)[0]};
}

function studioSpanList(spans) {
  const groups=new Map();
  for(const s of spans||[]){
    if(!groups.has(s.TraceID)) groups.set(s.TraceID,[]);
    groups.get(s.TraceID).push(s);
  }
  return [...groups].map(([id,group])=>{
    group.sort((a,b)=>a.StartTime-b.StartTime);
    const start=group[0].StartTime;
    const total=Math.max(1,...group.map(s=>s.StartTime-start+s.Duration));
    return `<details open><summary>${esc(id)} · ${studioTime(total/1000)}</summary>${group.map(s=>{
      const parent=s.References?.find(ref=>ref.RefType==="CHILD_OF");
      return `<div class="studio-span"><div>${esc(s.Service)} · ${esc(s.OperationName)} · ${studioTime(s.Duration/1000)}
        <small>${esc(s.SpanID)}${parent?" ← "+esc(parent.SpanID):""}</small></div>
        <div class="studio-track"><i style="left:${100*(s.StartTime-start)/total}%;width:${100*s.Duration/total}%"></i></div></div>`;
    }).join("")}</details>`;
  }).join("");
}

async function openStudioTools(parent,scope,tab,selected,done) {
  const panel=document.createElement("dialog");
  panel.id="studio-tools";
  panel.tabIndex=-1;
  panel.ariaLabel=__("Routes & tools");
  const tabs={routes:__("Routes"),captures:__("Captures"),client:__("Request builder"),traces:__("Traces"),history:__("History"),health:__("Diagnostics")};
  panel.innerHTML=`<header class="studio-head"><h2>${__("Routes & tools")}</h2><span class="tag" title="${esc(scope.Project)}">${esc(scope.Project)}</span><span class="spacer"></span>
    <button class="btn" data-close>${__("Back to traffic")}</button></header>
    <div class="tabs">${Object.entries(tabs).map(([k,v])=>`<button class="tab" data-tab="${k}">${v}</button>`).join("")}</div>
    <div class="studio-message" role="status"></div><section class="studio-content selectable"></section>`;
  document.body.appendChild(panel);
  if (typeof watchTabs==="function") watchTabs(panel);
  const find=k=>panel.querySelector(k);
  const main=find("section"), msg=find(".studio-message");
  let settings,policy,busy=false,version=0,draft=selected,applied=null;
  function note(text="",error=false) {msg.textContent=text;msg.classList.toggle("bad-text",error);}
  // Routes are named studio-<name>-<revision> in Traefik: here by the name given to them.
  const fail=e=>note(studioError(String(e),policy?.Rules),true);
  // applied is what the form reads for the settings in effect; null until it has shown them.
  const current=()=>find("[data-access]")?studioReadPolicy(main,policy):policy;
  const dirty=()=>!!settings&&(applied===null?policy!==settings.Store.Current:JSON.stringify(current())!==applied);
  async function close() {
    if(busy)return;
    if(dirty()&&!(await askConfirm(__("Discard the changes?"),__("The routes were changed but not applied."),{ok:__("Discard changes"),danger:true})))return;
    if(panel.open)panel.close();
  }
  const empty=(title,text,button)=>{
    main.innerHTML=`<div class="studio-empty"><h3>${title}</h3><p>${text}</p><button class="btn primary" data-go>${button}</button></div>`;
    find("[data-go]").onclick=()=>show(settings?"routes":tab);
  };
  panel.onclose=()=>{version++;panel.remove();if(parent.open)done();};
  panel.oncancel=e=>{e.preventDefault();close();};
  find("[data-close]").onclick=close;
  panel.showModal();
  panel.focus();
  try {
    if(!scope.Context)scope.Context=(await api().ActiveDockerContext()).id;
    settings=await api().StudioManagement(scope);
    policy=settings.Store.Current;
  }catch(e){fail(e);return;}
  if(!panel.open)return;
  // The routes' titles say whether their time is over.
  let tick=()=>{};
  const clock=setInterval(()=>panel.open?tick():clearInterval(clock),1000);
  function routes() {
    const rules=policy.Rules||[];
    main.innerHTML=`<div class="studio-gateway">
      <label class="studio-check" title="${__("Needed for the traffic list")}"><input type="checkbox" data-access ${policy.Access?"checked":""}>${__("Log requests (JSON access log)")}</label>
      <label class="studio-check" title="${__("Starts a Jaeger container")}"><input type="checkbox" data-trace ${policy.Trace?"checked":""}>${__("Trace requests (Jaeger)")}</label>
      <label class="studio-check" ${rules.some(r=>r.TLS)?"":"hidden"}><input type="checkbox" data-renew>${__("Renew localhost certificate")}</label></div>
      ${rules.map((r,i)=>studioRuleForm(r,settings,i)).join("")||`<div class="studio-empty"><h3>${__("No routes yet")}</h3>
        <p>${__("A route sends the requests you pick to a container, to your IDE, or answers them itself.")}</p><button class="btn primary" data-add>+ ${__("New route")}</button></div>`}
      ${rules.length?`<div class="row"><button class="btn" data-add>+ ${__("New route")}</button></div>`:""}
      <p class="studio-hint">${__("Everything here is saved as plain text in the workspace and its history. Do not enter real secrets.")}</p>
      <pre data-yaml></pre>
      <div class="studio-apply"><span class="dim" data-state></span><span class="spacer"></span><button class="btn" data-preview>${__("Preview YAML")}</button>
      <button class="btn primary" data-apply>${__("Apply")}</button></div>`;
    if(applied===null&&policy===settings.Store.Current)applied=JSON.stringify(studioReadPolicy(main,policy));
    const mark=()=>{
      const changed=dirty();
      const now=current().Rules, left=r=>!r.Disabled&&(settings.LeftOut||[]).includes(r.Name), ends=now.map(r=>left(r)?0:studioExpiry(r,settings.Store));
      // The time of a timed route starts anew when it is applied again.
      const timed=!changed&&ends.some(Boolean);
      find("[data-state]").textContent=changed?__("Changes not applied yet"):(settings.LeftOut||[]).length?__("Some of these settings do not work: see Diagnostics"):__("No changes to apply");
      find("[data-apply]").textContent=timed?__("Restart the timers"):__("Apply");
      find("[data-apply]").classList.toggle("primary",!timed);
      find("[data-state]").classList.toggle("warn-text",changed||!!(settings.LeftOut||[]).length);
      find("[data-apply]").disabled=!changed&&!timed;
      for(const box of main.querySelectorAll("[data-rule]"))box.querySelector("[data-title]").innerHTML=studioRuleTitle(now[box.dataset.rule])+studioExpiryTag(ends[box.dataset.rule])+
        (left(now[box.dataset.rule])?`<span class="tag bad">${__("not in effect")}</span>`:"");
    };
    tick=()=>{if(main.querySelector("[data-state]")&&!busy)mark();};
    main.oninput=mark;
    for (const box of main.querySelectorAll("[data-rule]")) {
      const input=key=>box.querySelector('[name="'+key+'"]');
      const mode=input("Mode"), status=input("Status");
      const update=()=>{
        for (const [key,modes] of Object.entries(studioFields)) input(key).closest("label").hidden=!modes.includes(mode.value);
        box.querySelector("[data-mode-hint]").textContent=studioModes[mode.value][1];
        input("Percent").previousElementSibling.textContent=studioPercent[mode.value]||__("Percent");
      };
      mode.onchange=()=>{
        // A new route's status is 200: as the error of a chaos route it would be none.
        if(mode.value==="chaos"&&Number(status.value)<400)status.value=503;
        update();
        mark();
      };
      update();
    }
    mark();
    find("[data-add]").onclick=()=>{
      policy=studioReadPolicy(main,policy);
      policy.Rules.push({Mode:"docker",Path:"/",Priority:1000,Seconds:60,Status:200,Percent:10,Rate:0,Delay:0,Target:settings.Targets?.[0]||""});
      routes();
      main.querySelector('[data-rule="'+(policy.Rules.length-1)+'"] [name=Name]')?.focus();
    };
    for(const btn of main.querySelectorAll("[data-remove]"))btn.onclick=()=>{
      policy=studioReadPolicy(main,policy);policy.Rules.splice(Number(btn.dataset.remove),1);routes();
    };
    async function apply(commit) {
      if(busy)return;
      const seq=version;
      busy=true;
      main.inert=true;
      try {
        policy=studioReadPolicy(main,policy);
        const preview=await api().StudioPreview(scope,policy);
        if(seq!==version)return;
        const warnings=(preview.Warnings||[]).join("\n");
        const conflicts=warnings?__("Worth checking (where routes overlap, the higher priority wins):")+"\n"+warnings:"";
        if(!commit){
          note(conflicts);
          find("[data-yaml]").textContent=preview.Dynamic||__("No routes yet");
          find("[data-yaml]").scrollIntoView({block:"nearest"});
          return;
        }
        if(!(await askConfirm(dirty()?__("Apply the changes?"):__("Restart the timers?"),__("The gateway may restart: open connections are cut for a moment.")+"\n\n"+
          (settings.Dashboard?__("If Traefik does not accept them, the previous settings are restored."):
            __("Without gateway.dashboard_port the result cannot be checked, and a broken route is not taken back."))+(conflicts?"\n\n"+conflicts:""),{ok:find("[data-apply]").textContent})))return;
        note(__("Applying…"));
        await api().StudioApply(scope,settings.Store.Revision,policy);
        settings=await api().StudioManagement(scope);
        policy=settings.Store.Current;
        applied=null;
        const opened=new Set([...main.querySelectorAll("[data-rule][open]")].map(b=>b.dataset.rule));
        routes();
        for(const box of main.querySelectorAll("[data-rule]"))box.open=opened.has(box.dataset.rule);
        note(settings.Dashboard?__("Applied and verified"):__("Applied without live verification"));
      }catch(e){fail(e);}finally{busy=false;main.inert=false;}
    }
    find("[data-preview]").onclick=()=>apply(false);
    find("[data-apply]").onclick=()=>apply(true);
  }

  function client() {
    const key="rihtim.collections."+studioHistoryKey(scope.Context,scope.Root,scope.Project);
    const saved=JSON.parse(localStorage.getItem(key)||"[]");
    const method=draft?.RequestMethod||draft?.method||"GET", path=draft?.RequestPath||draft?.path||"/";
    main.innerHTML=`<div class="studio-call">
      <label>${__("Method")}<select data-method>${studioOptions(studioMethods,method)}</select></label>
      <label>${__("Host (optional)")}<input type="text" data-host placeholder="localhost" value="${esc(draft?.Host||"")}"></label>
      <label>${__("Path and query")}<input type="text" data-path value="${esc(path)}"></label></div>
      <label>${__("Headers (JSON)")}<textarea data-headers rows="2">${esc(JSON.stringify(draft?.body?{"Content-Type":"application/json"}:{}))}</textarea></label>
      <div class="json-body" data-body><span>${__("Body")}</span>${codeEditor({lang:JsonView.is(draft?.body||"{}")?"json":"plain",text:draft?.body||""})}</div>
      <div class="row"><button class="btn primary" data-send>${__("Send")}</button>
        <button class="btn" data-collect title="${__("Keeps the method, host and path; not the query, headers or body")}">${__("Save to collection")}</button></div>
      <p class="mono" data-status-line></p><pre data-output></pre><h3>${__("Collection")}</h3>
      ${saved.map((s,i)=>`<div class="row"><button class="btn mono" data-item="${i}">${esc(s.Method+" "+s.Host+s.Path)}</button>
       <button class="btn danger" data-delete="${i}">${__("Remove")}</button></div>`).join("")||`<p class="studio-hint">${__("Requests you save are listed here, on this device.")}</p>`}`;
    const headers=text=>{
      let v;
      try{v=JSON.parse(text.trim()||"{}");}catch{}
      if(!v||typeof v!=="object"||Array.isArray(v)||Object.values(v).some(x=>typeof x!=="string"))throw __("Headers have to be a JSON object of texts, such as {\"X-Debug\": \"yes\"}");
      return v;
    };
    const request=()=>({Path:find("[data-path]").value,Method:find("[data-method]").value,Host:find("[data-host]").value,
      Body:find("[data-body] textarea").value,Headers:headers(find("[data-headers]").value)});
    find("[data-send]").onclick=async()=>{
      const output=find("[data-output]");
      try{
        const call=request();
        if(!["GET","HEAD","OPTIONS"].includes(call.Method)&&!(await askConfirm(__("Send this request?"),
          call.Method+" "+state.workspace.gatewayUrl+call.Path.slice(1)+"\n\n"+__("It can change the application's data."),{ok:__("Send")})))return;
        find("[data-send]").disabled=true;
        const result=await api().StudioSend(scope,call);
        const head="HTTP "+result.Status+" · "+result.ContentType+" · "+result.DurationMS.toFixed(2)+" ms"+(result.Truncated?" · 64 KiB…":"");
        const json=JsonView.is(result.Body);
        find("[data-status-line]").textContent=json?head:"";
        jsonInto(output,json?result.Body:head+"\n"+result.Body);
      }catch(e){find("[data-status-line]").textContent="";jsonInto(output,String(e));}finally{if(output.isConnected)find("[data-send]").disabled=false;}
    };
    const save=()=>{localStorage.setItem(key,JSON.stringify(saved));client();};
    find("[data-collect]").onclick=()=>{try{saved.unshift(studioCollectionItem(request()));save();}catch(e){fail(e);}};
    for(const btn of main.querySelectorAll("[data-item]"))btn.onclick=()=>{
      const v=saved[btn.dataset.item];draft={RequestMethod:v.Method,RequestPath:v.Path,Host:v.Host};client();
    };
    for(const btn of main.querySelectorAll("[data-delete]"))btn.onclick=()=>{saved.splice(Number(btn.dataset.delete),1);save();};
  }

  async function show(next) {
    if (busy || !panel.open)return;
    if (find("[data-access]"))policy=studioReadPolicy(main,policy);
    tab=next;
    const seq=++version;
    for(const btn of panel.querySelectorAll("[data-tab]"))btn.classList.toggle("active",btn.dataset.tab===tab);
    note();main.oninput=null;main.textContent=__("Loading…");
    try{
      if(tab==="routes") return routes();
      if(tab==="client")return client();
      if(tab==="history"){
        const list=settings.Store.History||[];
        if(!list.length)return empty(__("No earlier settings"),__("Each time you apply, the settings before are kept here: the last ten."),__("Go to routes"));
        main.innerHTML=list.map((p,i)=>`<details><summary><b>${p.RevisionID?esc(new Date(p.RevisionID).toLocaleString()):p.Rules?.length?__("Time not recorded"):__("Before the first change")}</b>
          <span class="tag">${__("{0} routes",p.Rules?.length||0)}</span></summary>
          ${(p.Rules||[]).map(r=>`<p>${studioRuleTitle(r)}</p>`).join("")||`<p class="dim">${__("No routes")}</p>`}
          <div class="row" style="padding-bottom:12px"><button class="btn" data-restore="${i}">${__("Load as draft")}</button></div></details>`).join("");
        for(const btn of main.querySelectorAll("[data-restore]"))btn.onclick=()=>{policy=settings.Store.History[btn.dataset.restore];show("routes");};
      }
      if(tab==="health"){
        const info=await api().Traefik();
        if(seq!==version)return;
        const warnings=[...settings.Warnings||[],...info.warnings||[],info.error].filter(Boolean);
        const sections=[
          [__("Warnings"),warnings],
          [__("Routes"),(info.routers||[]).map(r=>[r.name,r.status,r.rule,r.service,r.priority,...r.error||[]].join(" · "))],
          [__("Middlewares"),(info.middlewares||[]).map(m=>[m.name,m.status,m.does,...m.error||[]].filter(Boolean).join(" · "))],
          [__("Certificates"),(info.certificates||[]).map(c=>[c.file,c.notAfter,c.error].filter(Boolean).join(" · "))]
        ];
        main.innerHTML=sections.map(([title,list])=>`<h3>${title}</h3>${list.length?`<pre>${esc(list.join("\n"))}</pre>`:`<p class="studio-hint">${__("None")}</p>`}`).join("")+
          `<h3>YAML</h3><pre>${esc(settings.Dynamic)}</pre>`;
      }
      const live=mode=>(settings.Store.Current.Rules||[]).some(r=>r.Mode===mode&&!r.Disabled);
      if(tab==="captures"&&!live("inspect"))
        return empty(__("Nothing is being recorded"),__("Add a route in the mode Record bodies, apply it and send a request through it."),__("Go to routes"));
      if(tab==="traces"&&!settings.Store.Current.Trace)
        return empty(__("Tracing is off"),__("Turn on Trace requests, apply, and send a request. Services show up in a trace only if they report to it themselves."),__("Go to routes"));
      if(tab==="captures"){
        const events=JSON.parse(await api().StudioCaptures(scope,false));
        if(seq!==version)return;
        main.innerHTML=`<div class="row"><button class="btn" data-refresh>${__("Refresh")}</button><button class="btn danger" data-wipe>${__("Clear captures")}</button></div>`+(events.length?"":`<p class="studio-hint">${__("No request in the last five minutes.")}</p>`)+events.map((e,i)=>`<details>
          <summary><span class="mono">${esc(new Date(e.at).toLocaleTimeString())}</span> <b>${esc(e.method+" "+e.path)}</b><span class="tag">${esc(e.status)}</span><span class="dim">${esc(e.route)}</span></summary>
          <div class="row"><button class="btn" data-edit="${i}">${__("Edit request")}</button></div>
          <pre data-event></pre>${JsonView.is(e.body)?`<h4>${__("Body")}</h4><pre data-event-body></pre>`:""}</details>`).join("");
        // Drawn when it is opened: there can be hundreds.
        main.querySelectorAll("details").forEach((d,i)=>d.ontoggle=()=>{
          if(!d.open||d.drawn)return;
          d.drawn=true;
          jsonInto(d.querySelector("[data-event]"),JSON.stringify(events[i],null,2));
          const body=d.querySelector("[data-event-body]");
          if(body)jsonInto(body,events[i].body);
        });
        find("[data-refresh]").onclick=()=>show(tab);
        find("[data-wipe]").onclick=async()=>{try{await api().StudioCaptures(scope,true);if(seq===version)show(tab);}catch(e){fail(e);}};
        for(const btn of main.querySelectorAll("[data-edit]"))btn.onclick=()=>{draft=events[btn.dataset.edit];show("client");};
      }
      if(tab==="traces"){
        const spans=await api().StudioSpans(scope,selected?.TraceId||"");
        if(seq!==version)return;
        main.innerHTML=`<div class="row"><button class="btn" data-refresh>${__("Refresh")}</button></div>`+
          (studioSpanList(spans)||`<p class="studio-hint">${__("No spans yet")}</p>`);
        find("[data-refresh]").onclick=()=>show(tab);
      }
    }catch(e){if(seq===version){main.textContent="";fail(e);}}
  }
  for(const btn of panel.querySelectorAll("[data-tab]"))btn.onclick=()=>show(btn.dataset.tab);
  await show(tab);
}
