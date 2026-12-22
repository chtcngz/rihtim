"use strict";

const studioModes = ["docker","ide","split","mirror","mock","chaos","inspect"];
const studioMethods = ["GET","HEAD","POST","PUT","PATCH","DELETE","OPTIONS"];

function studioOptions(values, selected) {
  return values.map(x=>`<option value="${esc(x)}" ${x===selected?"selected":""}>${esc(x||"—")}</option>`).join("");
}

function studioRuleForm(rule, settings, index) {
  const field=(key,label,attrs="")=>`<label>${label}<input name="${key}" value="${esc(rule[key]??"")}" ${attrs}></label>`;
  const select=(key,label,list)=>`<label>${label}<select name="${key}">${studioOptions(list,rule[key])}</select></label>`;
  const check=(key,label)=>`<label class="studio-check"><input type="checkbox" name="${key}" ${rule[key]?"checked":""}>${label}</label>`;
  const number=(key,label)=>field(key,label,'type="number"');
  return `<details data-rule="${index}" ${rule.Name?"":"open"}><summary>${esc(rule.Name||__("New route"))} · ${esc(rule.Mode)} · ${esc(rule.Path)}
    ${rule.Disabled?__("Disabled"):""}</summary>
    <div class="studio-grid">
      ${field("Name",__("Route name"),'placeholder="api-dev"')}${field("Path","PathPrefix")}
      ${field("Host","Host",'placeholder="api.localhost"')}${select("Method","Method",["",...studioMethods])}
      ${select("Mode",__("Routing mode"),studioModes)}${select("Target",__("Service"),["",...(settings.Targets||[])])}
      ${select("Entry","EntryPoint",["",...(settings.Entries||[])])}${number("Priority",__("Priority"))}
      ${field("Header",__("Match header"),'placeholder="X-Debug"')}${field("Value",__("Header value"))}
      ${select("Secondary",__("Second service"),["",...(settings.Targets||[])])}${number("Percent",__("Second service / errors (%)"))}
      ${field("Origin","CORS origin",'placeholder="http://localhost:3000"')}${number("Rate",__("Requests/s · 0 = off"))}
      ${field("Chain",__("Middleware chain"),'placeholder="auth@file audit@docker"')}
      ${field("ReplacePath","ReplacePath")}${field("AddPrefix","AddPrefix")}${check("Compress","Compress")}
      ${number("Seconds",__("Active seconds (1–3600)"))}${number("Delay",__("Chaos delay (ms)"))}${number("Status",__("Mock / error status"))}
      ${check("TLS","TLS")}${check("Strip","StripPrefix")}${check("Parallel",__("Keep Docker alongside IDE"))}${check("Disabled",__("Disabled"))}
    </div>
    <label>${__("Mock / error response")}<textarea name="Body" rows="2">${esc(rule.Body||"")}</textarea></label>
    <button class="btn danger" data-remove="${index}">${__("Remove")}</button></details>`;
}

function studioReadPolicy(main, policy) {
  const rules=Array.from(main.querySelectorAll("[data-rule]"), box=>{
    const r={};
    for(const input of box.querySelectorAll("[name]")){
      r[input.name]=input.type==="checkbox"?input.checked:input.type==="number"?Number(input.value):input.value;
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
  }).join("") || __("No spans yet");
}

async function openStudioTools(parent,scope,tab,selected,done) {
  const panel=document.createElement("dialog");
  panel.id="studio-tools";
  const tabs={routes:__("Routes"),history:__("History"),health:__("Diagnostics"),captures:__("Captures"),client:__("Request builder"),traces:__("Traces")};
  panel.innerHTML=`<div class="row"><strong>Traefik Studio</strong><span class="tag">${esc(scope.Project)}</span><span class="spacer"></span>
    <button class="btn" data-close>${__("Close")}</button></div>
    <div class="row">${Object.entries(tabs).map(([k,v])=>`<button class="btn" data-tab="${k}">${v}</button>`).join("")}</div>
    <div class="studio-message" role="status"></div><section class="studio-content selectable"></section>`;
  document.body.appendChild(panel);
  const find=k=>panel.querySelector(k);
  const main=find("section"), msg=find(".studio-message");
  let settings,policy,busy=false,version=0,draft=selected;
  function note(text="",error=false) {msg.textContent=text;msg.classList.toggle("bad-text",error);}
  const fail=e=>note(String(e),true);
  panel.onclose=()=>{version++;panel.remove();if(parent.open)done();};
  panel.oncancel=e=>{if(busy)e.preventDefault();};
  find("[data-close]").onclick=()=>{if(!busy)panel.close();};
  panel.showModal();
  try {
    if(!scope.Context)scope.Context=(await api().ActiveDockerContext()).id;
    settings=await api().StudioManagement(scope);
    policy=settings.Store.Current;
  }catch(e){fail(e);return;}
  if(!panel.open)return;
  function routes() {
    main.innerHTML=`<div class="row">
      <label><input type="checkbox" data-access ${policy.Access?"checked":""}> JSON access log</label>
      <label><input type="checkbox" data-trace ${policy.Trace?"checked":""}> OTLP → Jaeger</label>
      <label><input type="checkbox" data-renew>${__("Renew localhost certificate")}</label>
      <span class="spacer"></span><button class="btn" data-add>+ ${__("New route")}</button></div>
      <p class="dim">${__("Higher priority wins. TLS on localhost names uses a self-signed certificate. Parallel mode can duplicate background jobs.")}</p>
      <p class="dim">${__("Inspect records JSON for five minutes in memory. Do not use sensitive traffic. Mirror only GET or HEAD. Applying restarts timed rules.")}</p>
      <p class="dim">${__("Rules, header values and mock bodies are saved as plain text in the workspace and its history. Do not enter real secrets.")}</p>
      <p class="dim">${__("Middleware order")} · StripPrefix → ReplacePath → AddPrefix → Compress → CORS → RateLimit → @file / @docker</p>
      ${(policy.Rules||[]).map((r,i)=>studioRuleForm(r,settings,i)).join("")}
      <div class="row"><button class="btn" data-preview>${__("Preview YAML")}</button>
      <button class="btn primary" data-apply>${__("Apply Studio settings")}</button></div>
      <pre data-yaml></pre>`;
    for (const box of main.querySelectorAll("[data-rule]")) {
      const mode=box.querySelector("[name=Mode]");
      const update=()=>{
        for (const [key,modes] of Object.entries({
          Secondary:["split","mirror"], Percent:["split","mirror","chaos"], Seconds:["mock","chaos","inspect"],
          Delay:["chaos"],Status:["mock","chaos"],Body:["mock","chaos"],Parallel:["ide"],
          Target:["docker","ide","split","mirror","inspect","chaos"]
        })) box.querySelector('[name="'+key+'"]').closest("label").hidden=!modes.includes(mode.value);
      };
      mode.onchange=()=>{
        // A new route's status is 200: as the error of a chaos route it would be none.
        const status=box.querySelector("[name=Status]");
        if(mode.value==="chaos"&&Number(status.value)<400)status.value=503;
        update();
      };
      update();
    }
    find("[data-add]").onclick=()=>{
      policy=studioReadPolicy(main,policy);
      policy.Rules.push({Mode:"docker",Path:"/",Priority:1000,Seconds:60,Status:200,Percent:10,Rate:0,Delay:0,Target:settings.Targets?.[0]||""});
      routes();
      main.querySelector("details:last-of-type input")?.focus();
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
        find("[data-yaml]").textContent=warnings+"\n"+preview.Dynamic;
        if(!commit)return;
        if(!window.confirm(__("Apply these routes and restart affected helpers? The gateway may restart.")+"\n"+
          (settings.Dashboard?__("Live verification and rollback enabled."):__("No dashboard port. Live verification unavailable."))+"\n"+warnings))return;
        note(__("Applying…"));
        await api().StudioApply(scope,settings.Store.Revision,policy);
        settings=await api().StudioManagement(scope);
        policy=settings.Store.Current;
        routes();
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
    main.innerHTML=`<div class="studio-grid">
      <label>Method<select data-method>${studioOptions(studioMethods,method)}</select></label>
      <label>Host<input data-host placeholder="localhost" value="${esc(draft?.Host||"")}"></label>
      <label>Path<input data-path value="${esc(path)}"></label></div>
      <label>Headers (JSON)<textarea data-headers rows="2">${esc(JSON.stringify(draft?.body?{"Content-Type":"application/json"}:{}))}</textarea></label>
      <label>Body<textarea data-body rows="5">${esc(draft?.body||"")}</textarea></label>
      <div class="row"><button class="btn primary" data-send>${__("Send to local gateway")}</button><button class="btn" data-collect>${__("Save method, host and path")}</button></div>
      <pre data-output></pre><h3>${__("API collection")}</h3>
      ${saved.map((s,i)=>`<div class="row"><button class="btn" data-item="${i}">${esc(s.Method+" "+s.Host+s.Path)}</button>
       <button class="btn danger" data-delete="${i}">${__("Remove")}</button></div>`).join("")}`;
    const request=()=>({Path:find("[data-path]").value,Method:find("[data-method]").value,Host:find("[data-host]").value,
      Body:find("[data-body]").value,Headers:JSON.parse(find("[data-headers]").value||"{}")});
    find("[data-send]").onclick=async()=>{
      const output=find("[data-output]");
      try{
        const call=request();
        if(!window.confirm(__("Send this request? It can change application data.")+"\n"+call.Method+" "+state.workspace.gatewayUrl+call.Path.slice(1)))return;
        find("[data-send]").disabled=true;
        const result=await api().StudioSend(scope,call);
        output.textContent="HTTP "+result.Status+" · "+result.ContentType+" · "+result.DurationMS.toFixed(2)+" ms"+(result.Truncated?" · 64 KiB…":"")+"\n"+result.Body;
      }catch(e){output.textContent=String(e);}finally{if(output.isConnected)find("[data-send]").disabled=false;}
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
    for(const btn of panel.querySelectorAll("[data-tab]"))btn.classList.toggle("primary",btn.dataset.tab===tab);
    note();main.textContent=__("Loading…");
    try{
      if(tab==="routes") return routes();
      if(tab==="client")return client();
      if(tab==="history"){
        main.innerHTML=(settings.Store.History||[]).map((p,i)=>`<details><summary>#${i+1} · ${p.Rules?.length||0} ${__("Routes")}</summary>
          <pre>${esc(JSON.stringify(p,null,2))}</pre><button class="btn" data-restore="${i}">${__("Load as draft")}</button></details>`).join("")||__("No previous revisions");
        for(const btn of main.querySelectorAll("[data-restore]"))btn.onclick=()=>{policy=settings.Store.History[btn.dataset.restore];show("routes");};
      }
      if(tab==="health"){
        const info=await api().Traefik();
        if(seq!==version)return;
        const warnings=[...settings.Warnings||[],...info.warnings||[],info.error].filter(Boolean);
        const sections=[
          [__("Diagnostics"),warnings],
          [__("Routes"),(info.routers||[]).map(r=>[r.name,r.status,r.rule,r.service,r.priority,...r.error||[]].join(" · "))],
          ["Middleware",(info.middlewares||[]).map(m=>[m.name,m.status,m.does,...m.error||[]].filter(Boolean).join(" · "))],
          ["TLS",(info.certificates||[]).map(c=>[c.file,c.notAfter,c.error].filter(Boolean).join(" · "))]
        ];
        main.innerHTML=sections.map(([title,list])=>`<h3>${title}</h3><pre>${esc(list.join("\n")||"—")}</pre>`).join("")+
          `<h3>YAML</h3><pre>${esc(settings.Dynamic)}</pre>`;
      }
      if(tab==="captures"){
        const events=JSON.parse(await api().StudioCaptures(scope,false));
        if(seq!==version)return;
        main.innerHTML=`<button class="btn" data-wipe>${__("Clear captures")}</button>`+events.map((e,i)=>`<details>
          <summary>${esc([e.at,e.route,e.method,e.path,e.status].join(" · "))}</summary>
          <button class="btn" data-edit="${i}">${__("Edit request")}</button>
          <pre>${esc(JSON.stringify(e,null,2))}</pre></details>`).join("");
        find("[data-wipe]").onclick=async()=>{try{await api().StudioCaptures(scope,true);if(seq===version)show(tab);}catch(e){fail(e);}};
        for(const btn of main.querySelectorAll("[data-edit]"))btn.onclick=()=>{draft=events[btn.dataset.edit];show("client");};
      }
      if(tab==="traces"){
        const spans=await api().StudioSpans(scope,selected?.TraceId||"");
        if(seq===version)main.innerHTML=studioSpanList(spans);
      }
    }catch(e){if(seq===version){main.textContent="";fail(e);}}
  }
  for(const btn of panel.querySelectorAll("[data-tab]"))btn.onclick=()=>show(btn.dataset.tab);
  await show(tab);
}
