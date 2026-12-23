"use strict";

function labText(en, tr) { return LANG === "tr" ? tr : en; }

// The volumes of a snapshot kept as a raw copy only, with the entry in the way; "" when there are none.
function labManual(row) {
  const names=Object.entries(row.Manual||{}).sort(([a],[b])=>a<b?-1:1).map(([volume,path])=>`${volume} (${path})`);
  return names.length ? labText("Raw copy only. These volumes hold symbolic links, special files or unsupported names and cannot be restored here: ",
    "Yalnızca ham kopya. Bu volume’ler sembolik bağ, özel dosya veya desteklenmeyen ad içerdiği için buradan geri yüklenemez: ")+names.join(", ") : "";
}

// The data a project's containers use that a snapshot with volumes does not hold, a line each: what
// can be written to first, as only that can differ from what the snapshot remembers. null when the
// snapshot is from before this was recorded.
function labOutside(row){
  if(!row.Volumes?.length)return [];
  if(!row.Outside)return null;
  const kind=o=>o.Type==="bind"?labText("folder or file of this machine","bu makinedeki klasör veya dosya")
    :/^[0-9a-f]{64}$/.test(o.Source)?labText("anonymous volume","anonim volume"):o.Type==="volume"?labText("external volume","harici volume"):o.Type;
  return [...row.Outside].sort((a,b)=>b.Writable-a.Writable)
    .map(o=>`${o.Service||"?"} · ${o.Path} · ${kind(o)}${/^[0-9a-f]{64}$/.test(o.Source)?"":" "+o.Source}${o.Writable?"":labText(" (read only)"," (salt okunur)")}`);
}

// Separate columns for consumers, intermediaries and providers. A cycle stays in
// the middle column and never triggers a recursive layout.
function labTopology(services,selected){
  const incoming=new Set(services.flatMap(s=>s.Links.map(l=>l.Target)));
  const columns=[[],[],[]],points=new Map();
  for(const s of services){
    const col=s.Links.length?(incoming.has(s.Name)?1:0):2;
    columns[col].push(s);
  }
  const height=Math.max(...columns.map(c=>c.length),1)*68+34;
  columns.forEach((col,i)=>col.forEach((s,j)=>points.set(s.Name,{x:120+i*322,y:height*(j+0.5)/col.length})));
  const edges=[],nodes=[];
  for(const s of services){
    const {x,y}=points.get(s.Name);
    const related=new Map();
    for(const e of s.Links){
      if(!points.has(e.Target))continue;
      if(!related.has(e.Target))related.set(e.Target,[]);
      related.get(e.Target).push(e.Source);
    }
    for(const [dest,labels] of related){
      const p=points.get(dest),same=x===p.x,sign=x<=p.x?1:-1;
      const a=x+sign*95,b=p.x+(same?95:-sign*95),dy=y===p.y&&same?22:0;
      const curve=same?`M${a} ${y-dy} C${x+169} ${y-14-dy} ${x+169} ${p.y+14+dy} ${b} ${p.y+dy}`
        :`M${a} ${y} C${a+sign*85} ${y} ${b-sign*85} ${p.y} ${b} ${p.y}`;
      edges.push(`<path d="${curve}" fill="none" stroke="var(--accent)" stroke-width="1.6" opacity="${selected===s.Name||selected===dest?1:0.32}" marker-end="url(#lab-arrow)" ${labels.includes("depends_on")?"":'stroke-dasharray="5 4"'}><title>${esc(s.Name+" → "+dest+" · "+labels.join(", "))}</title></path>`);
    }
    const name=s.Name.length>21?s.Name.slice(0,19)+"…":s.Name;
    nodes.push(`<g role="button" tabindex="0" aria-pressed="${s.Name===selected}" aria-label="${esc(s.Name)}" data-node="${esc(s.Name)}" transform="translate(${x},${y})"><title>${esc(s.Name)}</title>
      <rect x="-94" y="-23" width="188" height="46" rx="8"/><circle cx="-78" cy="-7" r="4.5"/>
      <text x="-65" y="-3" fill="var(--text)" font-size="13">${esc(name)}</text>
      <text x="-65" y="14" fill="var(--muted)" font-size="10.5" data-live></text></g>`);
  }
  return `<div class="lab-canvas"><svg viewBox="0 0 885 ${height}"><defs><marker id="lab-arrow" markerWidth="7" markerHeight="7" refX="6" refY="3.5" orient="auto"><path d="M0,0 L7,3.5 L0,7 Z" fill="var(--accent)"/></marker></defs>${edges.join("")}${nodes.join("")}</svg></div>`;
}

// The user's place in the tools, kept when the page is painted again (Refresh, another screen).
const LAB={root:"",tab:0,service:"",flash:null,test:null};
// The long operation under way (capture, restore, backup). It outlives the view it was started from.
let labJob=null;
// Paints the view on screen again once that operation ends.
let labRepaint=null;
const labOrigins=new Map();

const LAB_TABS=[["Dependency Map","Bağımlılık Haritası"],["Environment Inspector","Ortam Karşılaştırma"],["API Explorer","API Gezgini"],["Chaos Testing","Kaos Testi"],["Snapshots","Anlık Kayıtlar"]];
const LAB_MAP=0,LAB_ENV=1,LAB_API=2,LAB_CHAOS=3,LAB_SNAP=4;

// What the backend says most often, in Turkish; anything else is shown as it came.
const LAB_ERRORS=[
  [/keep the project containers stopped, not removed.*/,"Proje konteynerlerini silmeden durdurun; volume sahipliği onlarla doğrulanır."],
  [/all project containers must be stopped and belong to this workspace/,"Tüm proje konteynerleri durdurulmuş ve bu çalışma alanına ait olmalı."],
  [/stop project containers before restoring/,"Geri yüklemeden önce proje konteynerlerini durdurun."],
  [/no Compose project volumes found/,"Projeye ait Compose volume bulunamadı. Volume seçeneğini kapatıp yalnızca yapılandırmayı kaydedebilirsiniz."],
  [/offline volume backup needs a cached (\S+) or (\S+) image/,"Volume işlemleri için yerelde $1 veya $2 imajı gerekir."],
  [/workspace or target changed, refresh tools|workspace changed during capture|^workspace changed$/,"Çalışma alanı veya hedef değişti. Yenileyip tekrar deneyin."],
  [/snapshot (already|operation) in progress/,"Başka bir kayıt veya geri yükleme sürüyor."],
  [/restore in progress or interrupted; inspect .in-place before retrying/,"Bir geri yükleme sürüyor ya da yarıda kalmış. Tekrar denemeden önce .in-place günlüğünü inceleyin."],
  [/^restore in progress$/,"Geri yükleme sürüyor."],
  [/wait for (active jobs|the change under way) to finish/,"Süren işlemin bitmesini bekleyin."],
  [/workspace changed or chaos session active/,"Çalışma alanı değişti veya kaos testi açık. Önce testi durdurun."],
  [/inputs or volumes differ; use isolated recovery/,"Dosya veya volume listesi kayıttan farklı. Ayrı çalışma alanına geri yükleyin."],
  [/invalid or fresh state; use isolated restore/,"Kaydın durumu yerinde geri yüklemeye uygun değil. Ayrı çalışma alanına geri yükleyin."],
  [/volume (\S+) changed during capture.*/,"$1 volume’ü kayıt sırasında değişti. Proje dışından bir program ona yazıyor; onu durdurup tekrar deneyin."],
  [/shared volume (\S+) is in use outside this workspace/,"$1 volume’ünü proje dışından bir konteyner kullanıyor. Önce onu kaldırın."],
  [/manual recovery required, safety snapshot (\w+)/,"Elle kurtarma gerekli. Güvenlik kaydı: $1"],
  [/restore cancelled, safety snapshot (\w+)/,"Geri yükleme iptal edildi, eski veriler geri alındı. Güvenlik kaydı: $1"],
  [/volume (\S+) was written to since the safety backup/,"Güvenlik kaydından sonra $1 volume’üne yazıldı. Yazan programı durdurup tekrar deneyin."],
  [/another container used volume (\S+) during the restore/,"Geri yükleme sırasında başka bir konteyner $1 volume’ünü kullandı. O konteyneri durdurup tekrar deneyin."],
  [/expected exactly one running container for this service/,"Bu servisin çalışan tek bir konteyneri olmalı."],
];
function labError(e){
  const text=String(e?.message||e).replace(/^(Error: )+/,"");
  if(LANG!=="tr")return text;
  for(const [from,to] of LAB_ERRORS)if(from.test(text))return text.replace(from,to);
  return text;
}

const LAB_WORDS={empty:"boş",absent:"yok",equal:"eşit",different:"farklı","one side only":"tek tarafta",
  "possible unresolved variable":"çözümlenmemiş değişken olabilir","expected a TCP/UDP port":"geçerli bir port numarası değil","invalid HTTP URL":"geçersiz HTTP adresi",
  "empty host":"sunucu adı boş","loopback inside container":"konteyner içinde kendisini gösterir","host outside known services":"bilinen servisler arasında yok"};
function labWord(s){return labText(s,LAB_WORDS[s]||s);}

function labDate(v){return new Date(v).toLocaleString(LANG==="tr"?"tr-TR":"en-GB",{dateStyle:"medium",timeStyle:"short"});}
function labTime(v){return new Date(v).toLocaleTimeString(LANG==="tr"?"tr-TR":"en-GB");}
function labBytes(n){
  let i=0;for(;n>=1024&&i<4;i++)n/=1024;
  return (i?n.toFixed(1):n)+" "+["B","KiB","MiB","GiB","TiB"][i];
}

// Indents JSON without reading its values: a number keeps every digit it came with.
function labPretty(text){
  try{const v=JSON.parse(text);if(v===null||typeof v!=="object")return text;}catch{return text;}
  const out=[];
  let depth=0,opened=false;
  const line=()=>out.push("\n"+"  ".repeat(depth));
  for(const [token] of text.matchAll(/"(?:[^"\\]|\\.)*"|[{}\[\],:]|[^\s{}\[\],:"]+/g)){
    if(token==="}"||token==="]"){depth--;if(!opened)line();opened=false;out.push(token);continue;}
    if(opened){line();opened=false;}
    out.push(token);
    if(token==="{"||token==="["){depth++;opened=true;}
    else if(token===",")line();
    else if(token===":")out.push(" ");
  }
  return out.join("");
}

// Reads ask once per target: a configured port may belong to another process. What changes data, or
// sends a token or headers there, asks every time.
function labAsks(r,known){
  return !known||!["GET","HEAD","OPTIONS"].includes(r.Method)||!!r.Token||Object.keys(r.Headers||{}).length>0;
}

// One line per neighbour, with all that points to it.
function labNeighbours(services,selected){
  const merge=list=>{
    const map=new Map();
    for(const [name,source] of list)map.set(name,(map.get(name)||[]).concat(source));
    return [...map].map(([Name,Sources])=>({Name,Sources}));
  };
  const focus=services.find(s=>s.Name===selected);
  return {
    from:merge(services.flatMap(s=>s.Links.filter(l=>l.Target===selected).map(l=>[s.Name,l.Source]))),
    to:merge((focus?.Links||[]).map(l=>[l.Target,l.Source])),
  };
}

// A service's state as the sidebar tells it: the class of its lamp, and the words.
function labWhere(s){
  const kind=!s?"missing":typeof displayWhere==="function"?displayWhere(s):s.where;
  return {kind,text:!s?"—":kind==="starting"?__("Starting"):typeof WHERE==="object"&&WHERE[s.where]||s.where};
}

function labMap(services,selected,statuses){
  if(!services.some(s=>s.Name===selected))return "";
  const t=labText,names=new Set(services.map(s=>s.Name)),{from,to}=labNeighbours(services,selected);
  const lamp=name=>{const w=labWhere(statuses.find(s=>s.name===name));return `<span class="dot mini ${esc(w.kind)}" data-lamp="${esc(name)}" title="${esc(w.text)}"></span>`;};
  const node=name=>names.has(name)
    ?`<button class="btn small-btn" data-node="${esc(name)}">${lamp(name)}${esc(name)}</button>`
    :`<span class="tag warnt" title="${t("Not a service of this workspace","Bu çalışma alanında tanımlı değil")}">${esc(name)} · ?</span>`;
  const list=(edges,none)=>edges.map(e=>`<li>${node(e.Name)}<small>${e.Sources.map(esc).join(" · ")}</small></li>`).join("")||`<li class="muted">${none}</li>`;
  return `<div class="lab-near"><div><h3>${t("Used by","Kullananlar")}</h3><ul>${list(from,t("No service","Yok"))}</ul></div>
    <div><h3>${t("Uses","Kullandıkları")}</h3><ul>${list(to,t("No service","Yok"))}</ul></div></div>`;
}

// Where each service runs and what it uses, on the diagram, while it is on screen.
function labMetrics(box,services,live){
  const labels=box.querySelectorAll("[data-live]"),lamps=box.querySelectorAll("[data-lamp]");
  function update(){
    if(!live())return;
    const where=new Map(state.services.map(s=>[s.name,labWhere(s)])),none=labWhere();
    services.forEach((s,i)=>{
      const stat=state.stats?.[s.Name];
      // The lamp tells where it runs, so the line is free for what it uses.
      const w=where.get(s.Name)||none,next=stat?"CPU "+stat.cpu+" · RAM "+stat.memory:w.text,node=labels[i].parentNode;
      if(labels[i].textContent!==next)labels[i].textContent=next;
      if(node.dataset.where!==w.kind){node.dataset.where=w.kind;node.querySelector("title").textContent=s.Name+" · "+w.text;}
    });
    for(const lamp of lamps){const w=where.get(lamp.dataset.lamp)||none;lamp.className="dot mini "+w.kind;lamp.title=w.text;}
    setTimeout(update,2000);
  }
  update();
}

function labURL(t,path){return (t.HTTPS?"https":"http")+"://127.0.0.1:"+t.Port+path;}

function labParameters(path,fields,headers){
  const params=new URLSearchParams();
  for(const {Name,In,Required,Value} of fields){
    if(!Value && (Required||In==="path"))throw Error(labText("Missing parameter ","Eksik parametre ")+Name);
    if(!Value)continue;
    if(In==="path"){
      if(Value==="."||Value==="..")throw Error("Invalid path segment");
      path=path.replaceAll("{"+Name+"}",encodeURIComponent(Value));
    }else if(In==="query")params.append(Name,Value);
    else if(In==="header")headers[Name]=Value;
  }
  if(!/^\/(?!\/)/.test(path)||/[\r\n{}#\\]/.test(path))throw Error(labText("Check the request path","İstek yolunu kontrol edin"));
  return path+(params.size?(path.includes("?")?"&":"?")+params.toString():"");
}

function labCurl(t,r){
  const quote=v=>"'"+v.replaceAll("'","'\\''")+"'";
  const args=["curl","--globoff","--path-as-is","-X",r.Method,quote(labURL(t,r.Path))];
  if(r.Token)args.push("-H",quote("Authorization: Bearer <TOKEN>"));
  for(const k of Object.keys(r.Headers))args.push("-H",quote(k+": <VALUE>"));
  if(r.Body){
    if(!Object.keys(r.Headers).some(k=>k.toLowerCase()==="content-type"))args.push("-H",quote("Content-Type: application/json"));
    args.push("--data-raw",quote(r.Body));
  }
  return args.join(" ");
}

// The request form. History intentionally lives only in the current editor and excludes bodies,
// headers and queries.
function labRequestEditor(panel){
  const t=labText,q=s=>panel.querySelector(s);
  const method=q("[data-method]"),path=q("[data-path]"),body=q("[data-body]"),custom=q("[data-headers]"),token=q("[data-token]");
  const inputs=q("[data-params]"),schemas=q("[data-schemas]"),out=q("pre"),history=q("[data-history]"),scheme=q("[data-https]");
  const entries=[];
  let fields=[];
  function sync(){q("[data-bodybox]").hidden=["GET","HEAD","OPTIONS"].includes(method.value)&&!body.value;}
  method.onchange=sync;
  function clearResponse(){out.textContent="";q("[data-response]").hidden=true;}
  function choose(op){
    inputs.replaceChildren();custom.value="";body.value="";clearResponse();
    const params=[...(op.Parameters||[])];
    const schema={parameters:[...params]};
    if(op.BodySchema)schema.body=JSON.parse(op.BodySchema);
    schema.responses=Object.fromEntries(Object.entries(op.Responses||{}).filter(([,v])=>v).map(([k,v])=>[k,JSON.parse(v)]));
    schemas.hidden=!params.length&&!schema.body&&!Object.keys(schema.responses).length;
    schemas.querySelector("div").textContent=JSON.stringify(schema,null,2);
    for(const [,name] of op.Path.matchAll(/\{([^}]+)\}/g)){
      if(!params.some(p=>p.In==="path"&&p.Name===name))params.push({Name:name,In:"path",Required:true});
    }
    const kinds={path:t("path","yol"),query:t("query","sorgu"),header:t("header","başlık")};
    fields=params.map(p=>{
      const label=document.createElement("label"),caption=document.createElement("span"),kind=document.createElement("small"),input=document.createElement("input");
      label.className="lab-field";caption.textContent=p.Name+(p.Required||p.In==="path"?" *":"")+" ";
      kind.textContent="("+(kinds[p.In]||p.In)+")";caption.append(kind);
      input.type=p.In==="header"?"password":"text";input.dataset.param=p.Name;
      input.placeholder=p.Schema?.enum?.join(" | ")||p.Schema?.type||"";
      input.autocomplete="off";
      label.append(caption,input);inputs.append(label);return {...p,input};
    });
    inputs.hidden=!fields.length;
    sync();
  }
  function request(){
    let h={};
    if(custom.value.trim()){
      try{h=JSON.parse(custom.value);}catch{h=null;}
      if(!h||Array.isArray(h)||typeof h!=="object"||Object.values(h).some(v=>typeof v!=="string"))
        throw Error(t('Headers must be a JSON object of texts, such as {"Accept":"application/json"}.','Başlıklar, değerleri metin olan bir JSON nesnesi olmalı. Örnek: {"Accept":"application/json"}'));
    }
    const Headers=Object.assign(Object.create(null),h);
    const Path=labParameters(path.value.trim(),fields.map(p=>({...p,Value:p.input.value})),Headers);
    return {Method:method.value,Path,Body:q("[data-bodybox]").hidden?"":body.value,Headers,HTTPS:scheme.checked,Token:token.value};
  }
  function reset(){token.value="";path.value="/";method.value="GET";choose({Path:"/"});}
  q("[data-clear]").onclick=()=>{entries.length=0;history.length=1;history.disabled=true;reset();};
  history.onchange=()=>{
    const item=entries[history.selectedIndex-1];if(!item)return;
    reset();method.value=item.method;path.value=item.path;scheme.checked=item.https;history.selectedIndex=0;sync();
  };
  sync();
  return {choose,request,reset,clearResponse,record(r,status){
    const clean=r.Path.split("?")[0];
    entries.unshift({method:r.Method,path:clean,https:r.HTTPS});
    history.add(new Option(status+" · "+r.Method+" "+clean),1);
    if(entries.length>30){entries.pop();history.remove(31);}
    history.selectedIndex=0;history.disabled=false;
  }};
}

function labCurrent(el, root) {
  return el.isConnected && state.view === "tools" && TL.tool === "lab" && state.workspace?.root === root;
}

// A result as the operations give it: a text, or {text, path (shown in its folder), kind}.
function labResult(r){return !r?null:typeof r==="string"?{text:r}:r;}

async function renderLab(body) {
  const t = labText, root = state.workspace?.root;
  body.innerHTML = '<div class="scroll lab-panel"></div>';
  const el = body.firstChild;
  if (!root) { el.innerHTML = `<div class="note">${t("Open a workspace first.", "Önce bir çalışma alanı açın.")}</div>`; return; }
  const active = () => labCurrent(el,root);
  el.innerHTML = `<p class="muted"><span class="spinner"></span> ${t("Loading…","Yükleniyor…")}</p>`;
  let model;
  try { model = await api().LabInspect(root); }
  catch (e) {
    if (!active()) return;
    el.innerHTML = `<div class="note error" role="alert">${esc(labError(e))}</div><button class="btn" data-refresh>↻ ${t("Try again","Yeniden dene")}</button>`;
    el.querySelector("[data-refresh]").onclick = () => renderLab(body);
    return;
  }
  if (!active() || model.Root !== root) return;
  if (LAB.root !== root) Object.assign(LAB,{root,service:"",flash:null});
  const services = model.Services;
  let index = Math.max(0, services.findIndex(s => s.Name === (LAB.service||state.selected)));

  // keep: the same tab painted again, so the scroll positions stay.
  function draw(keep) {
    const tab=LAB.tab, svc = services[index], network = tab === LAB_API || tab === LAB_CHAOS;
    const top=keep?el.scrollTop:0,canvas=keep&&el.querySelector(".lab-canvas"),at=canvas?[canvas.scrollLeft,canvas.scrollTop]:null;
    el.innerHTML = `<div class="lab-head"><div class="lab-tabs" role="tablist" aria-label="${__("Workspace Tools")}">${LAB_TABS.map((n,i) => `<button role="tab" id="lab-tab-${i}" aria-selected="${i===tab}" tabindex="${i===tab?0:-1}" class="${i===tab?"on":""}" data-labtab="${i}">${t(...n)}</button>`).join("")}</div><button class="btn small-btn" data-refresh>↻ ${__("Refresh")}</button></div>
      <div class="lab-row lab-strip"><strong title="${esc(root)}">${esc(model.Project)}</strong>
      ${tab===LAB_SNAP?`<small class="mono selectable">${esc(root)}</small>`:""}
      ${services.length&&tab!==LAB_SNAP?`<label class="lab-pick">${t("Service","Servis")}
      <select data-svc>${services.map((s,i)=>`<option value="${i}" ${i===index?"selected":""}>${esc(s.Name)}${s.Enabled===false?t(" · off"," · kapalı"):""}</option>`).join("")}</select></label>
      ${network&&svc?.Ports.length ? `<label class="lab-pick" data-portbox>${t("Local port","Yerel port")} <select data-port>${svc.Ports.map(p=>`<option value="${p}">127.0.0.1:${p}</option>`).join("")}</select></label>` : ""}`:""}<span class="lab-slot"></span></div>
      <div class="lab-message note" role="status" hidden></div>
      <section role="tabpanel" aria-labelledby="lab-tab-${tab}"></section>`;
    const find = q => el.querySelector(q);
    const panel = find("section"), msg = find(".lab-message");
    const live = () => active() && panel.isConnected;
    el.scrollTop=top;

    function say(r,kind){
      r=labResult(r);kind=r?.kind||kind||"info";
      msg.hidden=!r;msg.className="lab-message note "+(kind==="error"?"error":kind);
      msg.setAttribute("role",kind==="error"?"alert":"status");
      msg.textContent=r?.text||"";
      if(r?.path){
        const show=document.createElement("button");show.className="link";show.textContent=t("Show in folder","Klasörde göster");
        show.onclick=()=>api().RevealPath(r.path);msg.append(" ",show);
      }
      if(kind==="error")msg.scrollIntoView?.({block:"nearest"});
    }
    function working(label,since){
      msg.hidden=false;msg.className="lab-message note info";msg.setAttribute("role","status");
      msg.innerHTML=`<span class="spinner"></span> ${esc(label)} <span class="muted" aria-hidden="true"></span>`;
      const clock=msg.lastElementChild,mine=msg.firstElementChild;
      const tick=()=>{
        if(!mine.isConnected)return;
        const s=Math.floor((Date.now()-since)/1000);
        if(s>=3)clock.textContent=Math.floor(s/60)+":"+String(s%60).padStart(2,"0");
        setTimeout(tick,1000);
      };
      tick();
    }
    let busy = false;
    // job names a long operation: it goes on when the user looks at something else, its end is told
    // wherever they are, and nothing else starts here meanwhile. quiet: a view loading what it shows,
    // which leaves the message there is. Tells whether it ran.
    async function run(fn,job,quiet) {
      if (busy || labJob || !live()) return false;
      busy = true;
      const since=Date.now();
      if(job)labJob={label:job,since};
      if(!quiet)working(job||t("Working…","Çalışıyor…"),since);
      panel.inert = true;
      let result=null,kind="info";
      try { result=labResult(await fn()); }
      catch (e) { result={text:labError(e)};kind="error"; }
      busy=false;panel.inert=false;
      if(job)labJob=null;
      if(live()&&!result?.refresh){if(result||!quiet)say(result,kind);return true;}
      if(!job)return true;
      if(active()){
        LAB.flash=result&&{...result,kind:result.kind||kind};
        renderLab(body);
        return true;
      }
      if(result&&typeof toast==="function")toast(job,result.text,(result.kind||kind)==="error"?"error":"");
      labRepaint?.();
      return true;
    }
    labRepaint=()=>{if(live())draw(true);};

    find("[data-refresh]").onclick = () => renderLab(body);
    if(labOrigins.has(root)){
      const back=document.createElement("button");back.className="btn small-btn";
      back.textContent=t("Return to original workspace","Özgün çalışma alanına dön");
      back.onclick=()=>openWorkspace(labOrigins.get(root));
      find("[data-refresh]").after(back);
    }
    const pick=i=>{LAB.tab=i;draw();el.querySelector(`[data-labtab="${i}"]`).focus();};
    for (const b of el.querySelectorAll("[data-labtab]")) b.onclick = () => pick(Number(b.dataset.labtab));
    find(".lab-tabs").onkeydown=e=>{
      const n=LAB_TABS.length,to={ArrowRight:(tab+1)%n,ArrowLeft:(tab+n-1)%n,Home:0,End:n-1}[e.key];
      if(to!==undefined){e.preventDefault();pick(to);}
    };
    const select=i=>{index=i;LAB.service=services[i].Name;};
    if(find("[data-svc]"))find("[data-svc]").onchange=e=>{select(Number(e.target.value));draw(true);el.querySelector("[data-svc]").focus();};
    const port = find("[data-port]");
    const target = () => ({Root:root, Revision:model.Revision, Service:svc?.Name || "", Port:Number(port?.value || 0),HTTPS:!!find("[data-https]")?.checked});

    if (labJob) { working(labJob.label,labJob.since); panel.inert=true; }
    else if (LAB.flash) { say(LAB.flash); LAB.flash=null; }

    if (!svc && tab!==LAB_SNAP) { panel.innerHTML=`<p class="muted">${t("This workspace has no services.","Bu çalışma alanında servis yok.")}</p>`; return; }
    if (tab===LAB_API && !svc.Ports.length) { panel.innerHTML=`<p class="muted">${t("This service publishes no local TCP port. Choose another service.","Bu servis yerel TCP portu yayımlamıyor. Başka bir servis seçin.")}</p>`; return; }
    const warning=t("A configured port may belong to another process. Check its owner before testing.","Tanımlı port başka bir sürece ait olabilir. Testten önce sahibini kontrol edin.");
    const ctx={panel,find,run,say,live,target,svc,services,model,root,warning,draw,select,port};
    [labMapView,labEnvView,labApiView,labChaosView,labSnapView][tab](ctx);
    if(at&&find(".lab-canvas"))[find(".lab-canvas").scrollLeft,find(".lab-canvas").scrollTop]=at;
  }
  draw();
}

function labMapView({panel,find,run,live,target,svc,services,draw,select}){
  const t=labText;
  find(".lab-slot").innerHTML=`<button class="btn" data-observe title="${t("Samples the selected container's open TCP connections once. Short ones can be missed.","Seçili konteynerin açık TCP bağlantılarını bir kez örnekler. Kısa bağlantılar kaçabilir.")}">${t("Observe TCP","TCP bağlantılarını gözlemle")}</button>`;
  panel.innerHTML=`${labTopology(services,svc.Name)}
    <div class="lab-row lab-legend"><span><i></i> ${t("declared (depends_on)","tanımlı (depends_on)")}</span><span><i class="dash"></i> ${t("inferred from environment, or observed","ortamdan çıkarılan veya gözlenen")}</span></div><h2>${esc(svc.Name)}</h2>${labMap(services,svc.Name,state.services)}`;
  find("[data-observe]").onclick=()=>run(async()=>{
    const links=svc.Links.filter(e=>!e.Source.startsWith("TCP · "));
    const rows=await api().LabObserve(target())||[];
    if(!live())return;
    const stamp=labTime(Date.now());
    svc.Links=links.concat(rows.map(e=>({Target:e.Target,Source:"TCP · "+e.Port+" · "+stamp})));
    LAB.flash={text:rows.length?t(rows.length+" open TCP connections at "+stamp+".",stamp+" itibarıyla "+rows.length+" açık TCP bağlantısı."):t("No open TCP connection to a known service at "+stamp+".",stamp+" itibarıyla bilinen bir servise açık TCP bağlantısı yok."),kind:"info"};
    draw(true);
  });
  const go=(node,where)=>{
    select(services.findIndex(s=>s.Name===node.dataset.node));draw(true);
    document.querySelector(`${where} [data-node="${CSS.escape(node.dataset.node)}"]`)?.focus({preventScroll:true});
  };
  panel.onclick=e=>{const b=e.target.closest("[data-node]");if(b)go(b,".lab-canvas");};
  panel.onkeydown=e=>{
    const g=e.target.closest("g[data-node]");
    if(g&&(e.key==="Enter"||e.key===" ")){e.preventDefault();go(g,".lab-canvas");}
  };
  labMetrics(panel,services,live);
}

function labEnvView({panel,find,run,live,target,svc,services}){
  const t=labText;
  panel.innerHTML=`<p>${t("Values stay masked. Warnings are hints, and changes a process makes after it starts are not seen unless it reports them.","Değerler maskeli kalır. Uyarılar ipucudur. Sürecin başladıktan sonra yaptığı değişiklikler, kendisi bildirmedikçe görünmez.")}</p>
    <div class="lab-row"><label class="lab-pick">${t("Compare Docker with","Docker’ı şununla karşılaştır")} <select data-mode></select></label>
      <input type="search" data-search placeholder="${t("Filter variables","Değişkenlerde ara")}" aria-label="${t("Filter variables","Değişkenlerde ara")}">
      <label class="check"><input type="checkbox" data-diff> ${t("Differences only","Yalnızca farklar")}</label><small data-count></small></div>
    <table class="grid lab-env"><thead><tr><th>${t("Variable","Değişken")}</th><th>Docker</th><th data-side>IDE</th><th>${t("Result","Sonuç")}</th></tr></thead><tbody></tbody></table>`;
  const mode=find("[data-mode]");
  mode.add(new Option("IDE","ide"));
  mode.add(new Option(t("Container at launch","Konteynerin başlangıç ortamı"),"runtime"));
  mode.add(new Option(t("Live process report (the app must publish it)","Canlı süreç raporu (uygulama desteği gerekir)"),"report"));
  const others=document.createElement("optgroup");others.label=t("Other services","Diğer servisler");
  services.forEach((s,i)=>{if(s!==svc)others.append(new Option(s.Name,String(i)));});
  if(others.children.length)mode.append(others);
  let rows=svc.Env||[];
  const paint=()=>{
    const q=find("[data-search]").value.toLowerCase(), diff=find("[data-diff]").checked;
    const shown=rows.filter(v=>v.Key.toLowerCase().includes(q) && (!diff || v.Comparison!=="equal"));
    const differ=rows.filter(v=>v.Comparison!=="equal").length;
    find("[data-count]").textContent=t(rows.length+" variables, "+differ+" differ",rows.length+" değişken, "+differ+" fark");
    find("tbody").innerHTML=shown.map(v=>
      `<tr><td class="mono">${esc(v.Key)}${v.Warning?`<div class="warn-text">⚠ ${esc(labWord(v.Warning))}</div>`:""}</td><td class="dim">${esc(labWord(v.Docker))}</td><td class="dim">${esc(labWord(v.IDE))}</td>
        <td>${v.Comparison==="equal"?`<span class="faint">${esc(labWord(v.Comparison))}</span>`:`<span class="tag warnt">${esc(labWord(v.Comparison))}</span>`}</td></tr>`).join("")
      ||`<tr><td colspan="4" class="muted">${rows.length?t("No variable matches.","Eşleşen değişken yok."):t("Nothing to compare.","Karşılaştırılacak değişken yok.")}</td></tr>`;
  };
  mode.onchange=()=>run(async()=>{
    const value=mode.value;
    rows=[];paint();
    find("[data-side]").textContent=mode.selectedOptions[0].text.replace(/ \(.*/,"");
    const next=value==="ide"?svc.Env:await api().LabCompare(target(),value==="report"?"@report":services[Number(value)]?.Name||"",value==="runtime"||value==="report");
    if(live()){rows=next||[];paint();}
  });
  find("[data-search]").oninput=paint;find("[data-diff]").onchange=paint;
  paint();
}

function labApiView({panel,find,run,say,live,target,warning,port,draw}){
  const t=labText;
  panel.innerHTML=`<p>${warning}</p><div class="lab-api"><div>
    <div class="lab-row"><button class="btn" data-discover>${t("Discover endpoints","Uç noktaları keşfet")}</button>
      <label class="check"><input data-https type="checkbox"> HTTPS</label>
      <input type="search" data-search disabled placeholder="${t("Filter endpoints","Uç noktalarda ara")}" aria-label="${t("Filter endpoints","Uç noktalarda ara")}"></div>
    <div data-ops></div></div>
    <div><div class="card"><div class="lab-row"><select data-method aria-label="${t("Method","Yöntem")}">${["GET","POST","PUT","PATCH","DELETE","HEAD","OPTIONS"].map(m=>`<option>${m}</option>`).join("")}</select>
        <input type="text" class="mono" data-path value="/" spellcheck="false" autocomplete="off" aria-label="${t("Path","Yol")}"><button class="btn primary" data-send>${t("Send","Gönder")}</button></div>
      <div class="lab-fields" data-params hidden></div>
      <label class="lab-field" data-bodybox><span>${t("Body (JSON)","Gövde (JSON)")}</span><textarea data-body rows="5" spellcheck="false"></textarea></label>
      <details data-schemas hidden><summary>${t("Request and response schemas","İstek ve yanıt şemaları")}</summary><div class="lab-code selectable"></div></details>
      <details><summary>${t("Authorization and headers","Yetkilendirme ve başlıklar")}</summary>
        <label class="lab-field"><span>${t("Bearer token (cleared after each request)","Bearer token (her istekten sonra silinir)")}</span><input type="password" data-token autocomplete="off"></label>
        <label class="lab-field"><span>${t("Headers (JSON)","Başlıklar (JSON)")}</span><textarea data-headers rows="2" spellcheck="false" placeholder='{"Accept":"application/json"}'></textarea></label></details>
      <div class="lab-row"><select data-history disabled aria-label="${t("History","Geçmiş")}"><option>${t("History (path only)","Geçmiş (yalnızca yol)")}</option></select>
        <button class="btn small-btn" data-clear>${t("Clear form and history","Formu ve geçmişi temizle")}</button><button class="btn small-btn" data-curl>${t("Show as cURL","cURL olarak göster")}</button></div></div>
    <div data-response hidden><h2 data-status></h2><pre class="lab-code selectable"></pre></div></div></div>`;
  const method=find("[data-method]"),path=find("[data-path]"),search=find("[data-search]"),ops=find("[data-ops]"),output=find("pre");
  const editor=labRequestEditor(panel);
  const hint=()=>{ops.textContent=t("Discover the endpoints, or write a path yourself.","Uç noktaları keşfedin veya yolu kendiniz yazın.");};
  hint();
  let asked=false;
  // Another port or scheme is another target: nothing typed for the first goes to it.
  port.onchange=()=>{const value=port.value;draw(true);const next=document.querySelector(".lab-panel [data-port]");next.value=value;next.focus();};
  find("[data-https]").onchange=()=>{asked=false;hint();search.disabled=true;editor.reset();};
  const respond=(title,text)=>{find("[data-response]").hidden=false;find("[data-status]").textContent=title;output.textContent=text;};
  find("[data-discover]").onclick=()=>run(async()=>{
    const doc=await api().LabDiscover(target());
    if (!live()) return;
    const list=doc.Operations||[];
    search.disabled=!list.length;search.value="";
    search.oninput=()=>{
      ops.replaceChildren();
      for (const op of list) {
        if (![op.Method,op.Path,op.Summary].join("  ").toLowerCase().includes(search.value.toLowerCase())) continue;
        const b=document.createElement("button");b.className="lab-op";b.setAttribute("aria-pressed","false");
        b.innerHTML=`<b class="m-${esc(op.Method.toLowerCase())}">${esc(op.Method)}</b><span class="mono">${esc(op.Path)}</span><small>${esc(op.Summary||"")}</small>`;
        b.onclick=()=>{
          for(const x of ops.children)x.setAttribute?.("aria-pressed",String(x===b));
          method.value=op.Method;path.value=op.Path;editor.choose(op);
          (find("[data-params] input")||path).focus();
        };
        ops.append(b);
      }
      if(!ops.children.length)ops.textContent=t("No endpoint matches.","Eşleşen uç nokta yok.");
    };
    search.oninput();return t(list.length+" endpoints from "+doc.Path,doc.Path+" belgesinden "+list.length+" uç nokta");
  });
  const form=()=>{try{return editor.request();}catch(e){say({text:labError(e)},"error");}};
  const send=async()=>{
    const dest=target(),req=form();
    if(!req)return;
    const writes=!["GET","HEAD","OPTIONS"].includes(req.Method);
    if(labAsks(req,asked)&&(!await askConfirm(t("Send request?","İstek gönderilsin mi?"),req.Method+" "+labURL(dest,req.Path)+"\n\n"+warning,{danger:writes,ok:t("Send","Gönder")})||!live()))return;
    asked=true;
    run(async()=>{
      find("[data-token]").value="";editor.clearResponse();
      const since=Date.now(),res=await api().LabCall(dest,req);
      if(!live())return;
      respond("",labPretty(res.Body));
      const code=document.createElement("span");
      code.className="tag "+(res.Status<300?"on":res.Status<400?"":res.Status<500?"warnt":"bad");code.textContent="HTTP "+res.Status;
      find("[data-status]").append(t("Response ","Yanıt "),code," ",Object.assign(document.createElement("small"),{textContent:Date.now()-since+" ms"}));
      editor.record(req,res.Status);
    });
  };
  find("[data-send]").onclick=send;
  path.onkeydown=e=>{if(e.key==="Enter"){e.preventDefault();send();}};
  find("[data-params]").onkeydown=e=>{if(e.key==="Enter"){e.preventDefault();send();}};
  find("[data-curl]").onclick=()=>{
    const req=form();
    if(req)respond(t("cURL · token and header values are placeholders, URL and body are not","cURL · token ve başlık değerleri maskeli, URL ve gövde açık"),labCurl(target(),req));
  };
}

function labChaosView({panel,find,run,say,live,target,svc,services,warning,port}){
  const t=labText;
  const ports=svc.ContainerPorts||[];
  panel.innerHTML=`<p>${t("Opens a temporary proxy in front of the service. Only clients you point at it are affected; existing connections stay as they are.","Servisin önüne geçici bir proxy açar. Yalnızca ona yönlendirdiğiniz istemciler etkilenir, mevcut bağlantılar değişmez.")} ${warning}</p>
    <div data-form>
      <div class="lab-line">
        <div class="lab-stop"><h3>${t("Client","İstemci")}</h3><select data-source aria-label="${t("Test client","Test istemcisi")}"></select></div>
        <div class="lab-stop lab-fault" role="group" aria-label="${t("Fault","Bozulma")}"><h3>${t("Fault","Bozulma")}</h3>
          <div class="lab-switch"><label><input type="radio" name="lab-fault" data-slow checked><span>${t("Slow down","Yavaşlat")}</span></label><label><input type="radio" name="lab-fault" data-cut><span>${t("Cut off","Kes")}</span></label></div>
          <label class="lab-dial"><span>${t("Connect delay","Bağlantı gecikmesi")}</span><input type="number" data-delay min="0" max="10000" value="500" required><i>ms</i></label>
          <label class="lab-dial"><span>${t("Bandwidth (0: no limit)","Bant genişliği (0: sınırsız)")}</span><input type="number" data-kib min="0" max="1048576" value="0" required><i>KiB/s</i></label></div>
        <div class="lab-stop"><h3>${t("Service","Servis")}</h3><strong>${esc(svc.Name)}</strong><small class="mono" data-to></small>
          <label class="lab-field" data-innerbox hidden><span>${t("Container port","Konteyner portu")}</span><select data-inner>${ports.map(n=>`<option value="${n}">${n}</option>`).join("")}</select></label></div></div>
      <div data-idle><div class="lab-row"><label class="lab-dial"><span>${t("Duration (up to 300)","Süre (en çok 300)")}</span><input type="number" data-seconds min="1" max="300" value="30" required><i>${t("s","sn")}</i></label><button class="btn primary" data-start>${t("Start test","Testi başlat")}</button><small data-why></small></div>
      <details><summary>${t("Saved scenarios","Kayıtlı senaryolar")}</summary><div class="lab-row"><select data-presets aria-label="${t("Scenario","Senaryo")}"></select><button class="btn small-btn danger" data-remove>${__("Delete")}</button>
        <input type="text" data-name maxlength="60" placeholder="${t("Scenario name","Senaryo adı")}" aria-label="${t("Scenario name","Senaryo adı")}"><button class="btn small-btn" data-save>${t("Save these settings","Bu ayarları kaydet")}</button></div></details></div></div>
    <div data-session></div>`;
  const source=find("[data-source]"),inner=find("[data-inner]"),start=find("[data-start]"),why=find("[data-why]");
  const fields=["seconds","delay","kib"].map(n=>find(`[data-${n}]`)),disconnect=find("[data-cut]"),slow=find("[data-slow]");
  source.add(new Option(t("Any TCP client, by hand","Herhangi bir TCP istemcisi (elle)"),""));
  for(const client of services) {
    if(client.Name!==svc.Name&&ports.length)source.add(new Option("Docker · "+client.Name+" → "+svc.Name,"docker:"+client.Name));
    if(client.Links.some(l=>l.Target===svc.Name&&l.Source.startsWith("env: ")))source.add(new Option("IDE · "+client.Name+" → "+svc.Name,client.Name));
  }
  const dockerMode=()=>source.value.startsWith("docker:");
  const fault=()=>({Seconds:Number(fields[0].value),DelayMS:Number(fields[1].value),KiB:Number(fields[2].value),Disconnect:disconnect.checked});
  let running=false;
  // Why the test cannot start, "" when it can.
  function problem(){
    if(!dockerMode()&&!svc.Ports.length)return t("The service publishes no local port. Choose a Docker client.","Servis yerel port yayımlamıyor. Bir Docker istemcisi seçin.");
    if(fields.some(x=>!x.checkValidity()))return t("Check the numbers.","Sayıları kontrol edin.");
    const f=fault();
    if(!f.Disconnect&&!f.DelayMS&&!f.KiB)return t("Give a delay or a bandwidth, or choose Cut off.","Gecikme ya da bant genişliği girin veya Kes seçeneğini kullanın.");
    return "";
  }
  function sync(){
    find("[data-innerbox]").hidden=!dockerMode();
    const box=document.querySelector(".lab-panel [data-portbox]");if(box)box.hidden=dockerMode();
    find("[data-to]").textContent=dockerMode()?"":port?"127.0.0.1:"+port.value:t("no local port","yerel port yok");
    fields[1].disabled=fields[2].disabled=disconnect.checked;
    find(".lab-line").classList.toggle("cut",disconnect.checked);
    const text=problem();
    why.textContent=text;start.disabled=running||!!text;
  }
  find("[data-form]").oninput=sync;source.onchange=sync;disconnect.onchange=slow.onchange=sync;if(port)port.onchange=sync;

  const presets=find("[data-presets]"),name=find("[data-name]"),remove=find("[data-remove]"),key="rihtim.chaos.v1";
  let saved=[];
  try { const data=JSON.parse(localStorage.getItem(key)||"[]");if(Array.isArray(data))saved=data.filter(v=>v&&typeof v.name==="string").slice(0,25); } catch {}
  function populate(chosen=""){
    presets.replaceChildren(new Option(saved.length?t("Choose a scenario","Senaryo seçin"):t("None saved yet","Henüz kayıt yok"),""));
    saved.forEach((v,i)=>presets.add(new Option(v.name,String(i))));
    presets.disabled=!saved.length;
    const i=saved.findIndex(v=>v.name===chosen);presets.value=i<0?"":String(i);remove.disabled=i<0;
  }
  populate();
  presets.onchange=()=>{
    remove.disabled=!presets.value;
    if(!presets.value)return;
    const v=saved[Number(presets.value)];
    name.value=v.name;fields[0].value=v.Seconds;fields[1].value=v.DelayMS;fields[2].value=v.KiB;(v.Disconnect?disconnect:slow).checked=true;sync();
  };
  function persist(next,chosen,text){
    try {localStorage.setItem(key,JSON.stringify(next));saved=next;populate(chosen);say(text);}
    catch(e){say({text:labError(e)},"error");}
  }
  find("[data-save]").onclick=()=>{
    const label=name.value.trim(),bad=!label?t("Name the scenario.","Senaryoya bir ad verin."):fields.some(x=>!x.checkValidity())||(!disconnect.checked&&!fault().DelayMS&&!fault().KiB)?problem():"";
    if(bad){say({text:bad},"error");if(!label)name.focus();return;}
    const rest=saved.filter(v=>v.name!==label);
    if(rest.length>=25){say({text:t("At most 25 scenarios can be saved.","En fazla 25 senaryo kaydedilebilir.")},"error");return;}
    persist([{name:label,...fault()},...rest],label,t("Scenario saved.","Senaryo kaydedildi."));
  };
  remove.onclick=()=>{if(presets.value)persist(saved.filter((_,i)=>i!==Number(presets.value)),"",t("Scenario deleted.","Senaryo silindi."));};

  const show=s=>{
    if (!live()) return;
    const box=find("[data-session]");
    box.replaceChildren();
    running=!!s?.Address;
    // The line shows the settings of the test under way, or nothing: a session does not tell them.
    const mine=running&&LAB.test?.Address===s.Address&&LAB.test.Service===svc.Name?LAB.test:null;
    if(mine){
      source.value=mine.Source;inner.value=mine.Port;if(port&&!dockerMode())port.value=mine.Port;
      fields[0].value=mine.Seconds;fields[1].value=mine.DelayMS;fields[2].value=mine.KiB;(mine.Disconnect?disconnect:slow).checked=true;
    }
    find("[data-form]").inert=running;find("[data-idle]").hidden=running;
    const line=find(".lab-line");line.hidden=running&&!mine;line.classList.toggle("live",running);
    sync();if(port)port.disabled=!!mine;
    if (!running) return;
    box.innerHTML=`<div class="note warn lab-session"><div class="lab-row"><button class="btn danger" data-stop>${__("Stop")}</button><span class="tag warnt">${t("Test running","Test sürüyor")}</span><strong data-left></strong></div>
      <dl><dt>${t("Connect the client to","İstemciyi bağlayın")}</dt><dd class="mono selectable">${esc(s.Address)}</dd><dt>${t("Forwards to","Yönlendirilen")}</dt><dd class="mono selectable">${esc(s.Service)} · ${esc(s.Target)}</dd>
      ${s.File?`<dt>${t("Env file for","Env dosyası")} ${esc(s.Source)}</dt><dd class="mono selectable">${esc(s.File)}</dd>`:""}</dl>
      ${s.File?t("Start the IDE client with this env file, and start it normally again after the test.","IDE istemcisini bu env dosyasıyla başlatın, testten sonra normal ayarlarla yeniden başlatın."):s.Source?t("Reachable only from inside the container of "+esc(s.Source)+".","Yalnızca "+esc(s.Source)+" konteynerinin içinden erişilir."):""}</div>`;
    const stop=find("[data-stop]"),left=find("[data-left]");
    stop.onclick=()=>run(async()=>{await api().LabStop(s.Address);show({});return t("Test stopped.","Test durduruldu.");});
    const tick=()=>{
      if(!live()||!stop.isConnected)return;
      const ms=Date.parse(s.Until)-Date.now();
      left.textContent=t(Math.max(0,Math.ceil(ms/1000))+" s left",Math.max(0,Math.ceil(ms/1000))+" sn kaldı");
      if(ms>-100)return setTimeout(tick,Math.min(1000,Math.max(ms+150,250)));
      run(async()=>{const now=await api().LabSession();show(now);return now?.Address?"":t("The test ended.","Test bitti.");})
        .then(ran=>{if(!ran)setTimeout(tick,1000);});
    };
    tick();
  };
  sync();
  run(async()=>show(await api().LabSession()),"",true);
  start.onclick=()=>run(async()=>{
    const dest=target();if(dockerMode())dest.Port=Number(inner.value);
    const used={...fault(),Service:svc.Name,Port:dest.Port,Source:source.value};
    const s=await api().LabStart(dest,{...fault(),Docker:dockerMode(),Source:source.value.replace(/^docker:/,"")});
    LAB.test={...used,Address:s.Address};
    show(s);
  });
}

function labSnapView({panel,find,run,live,target,svc,services,model,root}){
  const t=labText;
  panel.innerHTML=`<div class="card"><h2>${t("New snapshot","Yeni kayıt")}</h2>
      <p>${t("Saves the configuration files and state, unencrypted: they may contain secrets. Source code, bind mounts, external and anonymous volumes are left out.","Yapılandırma dosyalarını ve durumu şifrelemeden kaydeder, içlerinde sır olabilir. Kaynak kod, bind mount, harici ve anonim volume’ler kapsam dışıdır.")}</p>
      <div class="lab-row"><button class="btn primary" data-create>${t("Take snapshot","Kayıt al")}</button><label class="check"><input type="checkbox" data-volumes> ${t("Include project volumes (stop all project containers first, do not remove them)","Proje volume’lerini ekle (önce tüm proje konteynerlerini silmeden durdurun)")}</label></div></div>
    <h2>${t("Snapshots","Kayıtlar")} <small data-total></small></h2><div data-list></div>
    ${services.length?`<div class="card"><h2>${t("Running database backup","Çalışan veritabanı yedeği")}</h2>
      <p>${t("Exports one running database to a separate file, without stopping it. It is not part of a snapshot and is restored with the database's own tools.","Çalışan tek bir veritabanını durdurmadan ayrı bir dosyaya aktarır. Anlık kaydın parçası değildir, veritabanının kendi araçlarıyla geri yüklenir.")}</p>
      <div class="lab-row"><label class="lab-pick">${t("Service","Servis")} <select data-dbsvc>${services.map(s=>`<option ${s===svc?"selected":""}>${esc(s.Name)}</option>`).join("")}</select></label>
        <label class="lab-pick">${t("Type","Tür")} <select data-kind><option value="postgres">PostgreSQL (pg_dump)</option><option value="redis">Redis (RDB)</option></select></label><button class="btn" data-backup>${t("Back up","Yedekle")}</button></div></div>`:""}`;
  const list=async()=>{
    const rows=await api().LabSnapshots(target())||[];if (!live()) return;
    const box=find("[data-list]");box.replaceChildren();
    find("[data-total]").textContent=rows.length||"";
    if(!rows.length)box.innerHTML=`<p class="muted">${t("No snapshot yet. Take one before a risky change.","Henüz kayıt yok. Riskli bir değişiklikten önce bir kayıt alın.")}</p>`;
    for (const row of rows)box.append(item(row));
  };
  const item=row=>{
    if (row.Invalid) {
      const bad=document.createElement("div");bad.className="lab-snap bad";
      bad.innerHTML=`<span class="tag bad">${t("Unreadable","Okunamıyor")}</span> <small class="mono">${esc(row.ID.slice(0,10))}</small> ${t("The manifest is damaged or belongs to another project. It cannot be restored.","Manifest bozuk veya başka bir projeye ait. Geri yüklenemez.")}`;
      return bad;
    }
    const manual=labManual(row),variant=!!row.Files["variant/rihtim.yaml"],files=Object.keys(row.Files).sort(),outside=labOutside(row),n=row.Volumes.length,when=labDate(row.Created);
    const el=document.createElement("details");el.className="lab-snap";
    el.innerHTML=`<summary><strong>${esc(when)}</strong> <span class="tag">${n?t(n+(n===1?" volume":" volumes"),n+" volume"):t("configuration only","yalnızca yapılandırma")}</span>${manual?`<span class="tag warnt">${t("raw copy only","yalnızca ham kopya")}</span>`:""}<small class="mono">${esc(row.ID.slice(0,10))}</small></summary>
      ${manual?`<p class="note warn">${esc(manual)}</p>`:""}
      ${outside===null?`<p class="note">${t("This snapshot is from before the data left out was recorded. Folders of the machine, external and anonymous volumes are not in it.","Bu kayıt, dışarıda kalan veriler listelenmeden önce alınmış. Makinedeki klasörler, harici ve anonim volume’ler içinde değildir.")}</p>`
        :outside.length?`<details class="lab-files" data-outside open><summary>${t("Not in this snapshot: "+outside.length,"Bu kayıtta olmayan veri: "+outside.length)}</summary><p>${t("The containers use these too. Back them up yourself if you need them.","Konteynerler bunları da kullanıyor. Gerekiyorsa ayrıca yedekleyin.")}</p><pre class="lab-code selectable">${outside.map(esc).join("\n")}</pre></details>`:""}
      <details class="lab-files"><summary>${t(files.length+" files",files.length+" dosya")}</summary><pre class="lab-code selectable">${files.map(esc).join("\n")}</pre></details>
      <div class="lab-row">${manual?"":`<button class="btn" data-fork>${t("Restore as separate workspace","Ayrı çalışma alanına geri yükle")}</button>`}
        <button class="btn" data-recover>${t("Extract files to a folder","Dosyaları klasöre çıkar")}</button></div>
      ${manual||variant?"":`<details class="lab-danger"><summary>${t("Restore in place","Yerinde geri yükle")}</summary><p>${n?t("Overwrites the configuration and "+n+" volume(s) of this workspace. A safety snapshot is taken first.","Bu çalışma alanının yapılandırmasını ve "+n+" volume’ünü değiştirir. Önce güvenlik kaydı alınır."):t("Overwrites the configuration of this workspace; Docker data is not touched. A safety snapshot is taken first.","Bu çalışma alanının yapılandırmasını değiştirir, Docker verisine dokunmaz. Önce güvenlik kaydı alınır.")}</p>
        <div class="lab-row"><label class="lab-pick">${t("Type the project name","Proje adını yazın")}: <b class="mono">${esc(model.Project)}</b> <input type="text" data-confirm autocomplete="off" spellcheck="false"></label><button class="btn danger" data-replace disabled>${t("Restore in place","Yerinde geri yükle")}</button></div></details>`}`;
    const q=s=>el.querySelector(s);
    q("[data-recover]").onclick=()=>run(async()=>{
      const path=await api().LabRestore(target(),row.ID);
      return {text:t("Verified and extracted. Live data unchanged: ","Doğrulandı ve çıkarıldı. Canlı veriler değişmedi: ")+path,path};
    },t("Extracting snapshot","Kayıt çıkarılıyor"));
    if(q("[data-fork]"))q("[data-fork]").onclick=async()=>{
      const title=t("Restore as separate workspace","Ayrı çalışma alanına geri yükle");
      if(!await askConfirm(title,when+"\n\n"+t("Creates an independent project with its own volumes. This workspace does not change. Check bind mounts, ports and external services before starting the new one.","Kendi volume’leri olan bağımsız bir proje oluşturur. Bu çalışma alanı değişmez. Yeni projeyi başlatmadan önce bind mount, port ve dış servisleri kontrol edin."),{ok:t("Restore","Geri yükle"),danger:false})||!live())return;
      run(async()=>{
        const dest=await api().LabFork(target(),row.ID);
        labOrigins.set(dest,root);
        if(live()){
          const open=document.createElement("button");open.className="btn";open.textContent=t("Open restored workspace","Kurtarılan çalışma alanını aç");
          open.onclick=()=>openWorkspace(dest);q("[data-recover]").after(open);
        }
        return {text:t("Restored to a separate workspace: ","Ayrı çalışma alanına geri yüklendi: ")+dest,path:dest};
      },t("Restoring to a separate workspace","Ayrı çalışma alanına geri yükleniyor"));
    };
    const confirm=q("[data-confirm]"),replace=q("[data-replace]");
    if(replace){
      confirm.oninput=()=>{replace.disabled=confirm.value!==model.Project;};
      replace.onclick=async()=>{
        const typed=confirm.value,title=t("Restore in place","Yerinde geri yükle");
        const prompt=[model.Project+" · "+root,t("Snapshot: ","Kayıt: ")+when,...row.Volumes.map(v=>"• "+v)].join("\n")+"\n\n"+(outside?.length?t("Not restored, as not in the snapshot: "+outside.length+" data sources.","Kayıtta olmadığı için geri yüklenmeyecek veri kaynağı: "+outside.length+".")+"\n\n":"")+t("The configuration and the volumes listed are overwritten after a safety snapshot. Stop all containers and anything else that writes to them.","Güvenlik kaydından sonra yapılandırma ve listelenen volume’ler değiştirilir. Tüm konteynerleri ve bunlara yazan diğer her şeyi durdurun.");
        if(!await askConfirm(title,prompt,{danger:true,ok:title})||!live())return;
        run(async()=>{
          const safety=await api().LabInPlace(target(),row.ID,typed);
          return {text:t("Restored in place. Safety snapshot: ","Yerinde geri yüklendi. Güvenlik kaydı: ")+safety,refresh:true};
        },t("Restoring in place","Yerinde geri yükleniyor"));
      };
    }
    return el;
  };
  find("[data-create]").onclick=()=>{
    const volumes=find("[data-volumes]").checked;
    run(async()=>{
      const saved=await api().LabCapture(target(),volumes);
      if(live())await list();
      const manual=saved&&labManual(saved),left=(saved?.Outside||[]).filter(o=>o.Writable).length;
      const notes=[manual,left?t(left+" writable data sources of the containers are not in it: see the list in the snapshot.","Konteynerlerin yazabildiği "+left+" veri kaynağı bu kayıtta yok. Kaydın içindeki listeye bakın."):""].filter(Boolean);
      return notes.length?{text:t("Snapshot taken. ","Kayıt alındı. ")+notes.join(" "),kind:"warn"}:t("Snapshot taken.","Kayıt alındı.");
    },t("Taking snapshot","Kayıt alınıyor"));
  };
  if(services.length)find("[data-backup]").onclick=async()=>{
    const name=find("[data-dbsvc]").value,kind=find("[data-kind]").value;
    if(!await askConfirm(t("Back up ","Yedekle: ")+name,t("May use CPU, memory and temporary disk of the database. The file is not encrypted.","Veritabanının CPU, bellek ve geçici diskini kullanabilir. Dosya şifrelenmez."),{ok:t("Back up","Yedekle"),danger:false})||!live())return;
    run(async()=>{
      const r=await api().LabOnlineBackup({...target(),Service:name},kind);
      return {text:t("Backup saved and verified","Yedek kaydedildi ve doğrulandı")+" · "+labBytes(r.Bytes)+" · "+r.File,path:r.File};
    },t("Backing up ","Yedekleniyor: ")+name);
  };
  run(list,"",true);
}
