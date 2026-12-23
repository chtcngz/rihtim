"use strict";
const theme = new URLSearchParams(location.hash.slice(1));
const turkish = theme.get("lang") === "tr";
const tr = {
  "Read only":"Salt okunur","Changes allowed":"Değişiklik açık","Manage":"Yönet","Manage…":"Yönet…","Refresh cluster (r)":"Kümeyi yenile (r)","Refresh cluster":"Kümeyi yenile","Refresh":"Yenile",
  "Messages":"Mesajlar","Favorites only":"Yalnızca favoriler","Favorite":"Favori","Last 50":"Son 50","Next page":"Sonraki sayfa",
  "Pick a topic on the left to read its messages.":"Mesajlarını okumak için soldan bir topic seçin.","Start or pause live view":"Canlı takibi başlat veya duraklat",
  "Filter this page":"Bu sayfayı filtrele","Export":"Dışa aktar","First offset":"İlk offset","End offset":"Son offset","Offset":"Offset","Time":"Zaman",
  "Filter type":"Filtre türü","records on screen":"kayıt ekranda","leader":"lider","replicas":"replikalar","partitions":"partition",
  "At most 100 records or about 12 MiB are kept on screen":"Ekranda en çok 100 kayıt veya yaklaşık 12 MiB tutulur",
  "Committed":"Commit","End":"Son","Lag":"Gecikme","Lag is the high watermark minus the committed offset":"Gecikme, high watermark ile commit arasındaki farktır",
  "Members":"Üyeler","Client":"İstemci","Assigned":"Atanan partition’lar","No active members":"Etkin üye yok","Broker":"Broker","Address":"Adres","State":"Durum",
  "All partitions are fully replicated":"Bütün partition’ların replikaları eşit","Partitions missing a replica":"Replikası eksik partition’lar",
  "Total lag":"Toplam gecikme","Data":"Veri","Destructive":"Geri alınamaz","Change":"Değişiklik",
  "Filter topics":"Topic filtrele","Cluster":"Küme","Consumer groups":"Tüketici grupları",
  "Refresh lag":"Gecikmeyi yenile","Select a topic":"Topic seç","Earliest":"İlk kayıt","Last 50 offsets":"Son 50 offset",
  "Go":"Git","Show more":"Devamını göster","Follow":"Canlı takip","Pause":"Duraklat","Search & export":"Ara ve dışa aktar",
  "Go to time":"Zamana git","Scan all partitions":"Tüm partition’ları tara","Stop scan":"Taramayı durdur",
  "Search displayed records":"Gösterilen kayıtlarda ara","Filter":"Filtrele","Save filter":"Filtreyi kaydet",
  "Export JSON":"JSON indir","Export CSV":"CSV indir","Compare selected":"Seçilenleri karşılaştır","Close":"Kapat",
  "Refresh metrics":"Ölçümleri yenile","Text":"Metin","Select two records":"İki kayıt seç","Tree":"Ağaç",
  "Resend":"Düzenle ve gönder","Topic":"Topic","Configuration":"Yapılandırma","Cancel":"İptal",
  "Create topic":"Topic oluştur","Delete topic":"Topic sil","Add partitions":"Partition sayısını artır",
  "Edit config":"Ayarı değiştir","Produce":"Mesaj gönder","Reset offset":"Offset sıfırla","Delete group":"Grup sil",
  "Add ACL":"ACL ekle","Remove ACL":"ACL kaldır","Operation":"İşlem","Confirm":"Onayla","Group":"Grup",
  "Loading…":"Yükleniyor…","Following…":"İzleniyor…","No committed offsets":"Kaydedilmiş offset yok",
  "No visible groups":"Görünür grup yok","No records at this offset.":"Bu offset’te kayıt yok.",
  "Partition count":"Partition sayısı","Replication factor":"Replika sayısı","Saved filters":"Kayıtlı filtreler",
  "Text, regex or $.order.id":"Metin, regex veya $.order.id","Retry":"Tekrar dene","End of scan":"Tarama bitti",
  "No matching records":"Eşleşen kayıt yok","Compare":"Karşılaştır",
  "Permission":"İzin","Principal":"Kullanıcı","Host":"Adres","Apply change":"Değişikliği uygula",
  "Key":"Anahtar","Value":"Değer","All partitions":"Tüm partition’lar","Start time":"Başlangıç zamanı",
  "Null key":"Null anahtar","Null value":"Null değer","Topic settings":"Topic ayarları","New total":"Yeni toplam",
  "Filter applied":"Filtre uygulandı","Show ACLs":"ACL listesini göster","Type to confirm":"Onaylamak için yaz",
  "Saved":"Kaydedildi","Stop":"Durdur","Clear":"Temizle","No data":"Veri yok","topics":"topic","offsets not committed yet (open transaction)":"offset henüz commit edilmedi (açık transaction)","Partition unavailable":"Partition şu an erişilemiyor",
  "Reconnecting…":"Bağlantı yeniden deneniyor…","Incomplete request":"Eksik yanıt","Schema error":"Şema hatası","Saved filter":"Kayıtlı filtre","Search":"Ara","This topic or cluster is no longer the one that was listed.":"Bu topic veya küme, listelenenle artık aynı değil.","Topic name":"Topic adı","View":"Görünüm","Topics":"Topic listesi","Position in the partition":"Partition içindeki konum","Consumer group":"Tüketici grubu",
  "Decoded key":"Çözülen anahtar","Key schema error":"Anahtar şema hatası","Decoded":"Çözülen değer",
  "Following · next offset":"İzleniyor · sonraki offset","Paused · next offset":"Duraklatıldı · sonraki offset",
  "No partitions available.":"Partition yok.",
  "Different keys":"Anahtarlar farklı","Different headers":"Header'lar farklı","Same value":"Değerler aynı","Same key, value and headers":"Anahtar, değer ve header'lar aynı","Same content, different bytes in the value":"Değerin içeriği aynı, baytları farklı",
  "A name is written twice in this JSON; the tree would hide one.":"Bu JSON'da bir ad iki kez yazılmış; ağaç birini gizlerdi.",
  "Total lag is not known. Partitions without a usable commit":"Toplam gecikme bilinmiyor. Geçerli commit'i olmayan partition",
  "This topic has new partitions. Refresh the cluster.":"Bu topic'e yeni partition eklenmiş. Listeyi yenileyin.",
  "This broker gives topics no id: a topic deleted and made again with the same name cannot be told apart.":"Bu broker topic'lere kimlik vermiyor: silinip aynı adla yeniden oluşturulan topic ayırt edilemez.",
  "Topics that could not be checked":"Denetlenemeyen topic","State unknown":"Durum bilinmiyor"
};
function T(s) { return turkish && Object.hasOwn(tr,s) ? tr[s] : s; }
const rootStyle = document.documentElement.style;
if (["dark","light"].includes(theme.get("theme"))) document.documentElement.dataset.theme = theme.get("theme");
const size = Number(theme.get("fs"));
if (size >= 0.7 && size <= 2) rootStyle.setProperty("--fs",size);
for (const [from,to] of Object.entries({bg:"bg",panel:"panel",border:"line",muted:"dim",accent:"accent",text:"text"})) {
  const color = theme.get(from);
  if (color && CSS.supports("color",color)) rootStyle.setProperty("--"+to,color);
}
if (turkish) {
  document.documentElement.lang="tr";
  for (const el of document.querySelectorAll("button,option,h2,input,select,span,label,p,dd,nav,div[aria-label]")) {
    if (el.childElementCount===0 && el.textContent) el.textContent=T(el.textContent);
    for (const attr of ["placeholder","aria-label","title"]) if (el.hasAttribute(attr)) el.setAttribute(attr,T(el.getAttribute(attr)));
  }
}

let preferences = {favorites:[], filters:[]}, favoritesOnly=false, writable=false, scan, currentFilter;
function savePrefs() {
  parent.postMessage({type:"kafka-save",cluster,prefs:preferences},"*");
}
window.addEventListener("message",e=>{
  const data=e.data;
  if (e.source!==parent || data?.type!=="kafka-settings" || data.cluster!==cluster || !data.prefs) return;
  if (Array.isArray(data.prefs.filters) && Array.isArray(data.prefs.favorites)) {
    preferences=data.prefs; savedOptions(); list();
  }
});
function savedOptions() {
  $("saved").replaceChildren(new Option(T("Saved filters"),""),...preferences.filters.map((f,i)=>new Option(f.mode+": "+f.query,i)));
}
function onCluster(data) {
  writable=data.manage;
  $("mode").textContent=T(writable?"Changes allowed":"Read only");
  $("mode").classList.toggle("write",writable);
  $("manage").hidden=!writable;
  parent.postMessage({type:"kafka-load",cluster},"*");
  savedOptions();
}
function notice(s,failed=false) {
  $("status").textContent=T(s); $("status").className=failed?"error":"";
}
function action(label,fn) {
  const b=node("button",T(label));b.type="button";b.onclick=fn;return b;
}
function modal(title) {
  const body=$("dialogBody"); body.replaceChildren(node("h2",T(title)));
  if (!$("modal").open) $("modal").showModal();
  return body;
}
function apiGet(path,signal) { return fetchJSON(path,signal); }
function topicPath(t,view,params={}) {
  return "stats?"+new URLSearchParams({topic:t.Name,id:t.ID,cluster,view,...params});
}
function decodedValue(r) {
  return r.Decoded ? r.Decoded.replace(/^schema \d+ · /,"") : decode(r.Value);
}
function searchable(r) {
  return {text:[r.Offset,r.Time,decode(r.Key),decode(r.Value),r.Decoded,r.KeyDecoded,...(r.Headers||[]).flatMap(h=>[h.Key,decode(h.Value)])].join("\n"),value:decodedValue(r)};
}
function matchBatch(records,f) {
  if(!f.query) return Promise.resolve(records.map(()=>true));
  return new Promise((resolve,reject)=>{
    const worker=new Worker("matcher.js");
    const finish=(result)=>{ clearTimeout(timeout);worker.terminate();if(result.error) reject(Error(result.error));else resolve(result.hits); };
    const timeout=setTimeout(()=>finish({error:"Filter timed out"}),2500);
    worker.onerror=e=>finish({error:e.message});
    worker.onmessage=e=>finish(e.data);
    worker.postMessage({...f,records:records.map(searchable)});
  });
}
function visibleRows() {
  return Array.from($("records").children).filter(el=>!el.hidden);
}
function download(format) {
  const rows=visibleRows().map(el=>el.record);
  if(!rows.length) return notice("No matching records",true);
  const csv=v=>'"'+String(v??"").replace(/"/g,'""')+'"';
  const body=format==="json"? JSON.stringify({cluster,topic:selected.Name,encoding:"base64",records:rows},null,2):
    ["Partition,Offset,UTC,KeyBase64,ValueBase64,KeyNull,ValueNull,HeadersJSON",...rows.map(r=>[r.Partition,r.Offset,r.Time,r.Key,r.Value,r.Key===null,r.Value===null,JSON.stringify(r.Headers)].map(csv).join(","))].join("\r\n");
  const link=node("a","");link.href=URL.createObjectURL(new Blob([body],{type:format==="json"?"application/json":"text/csv"}));
  link.download=selected.Name+"."+format;document.body.append(link);link.click();link.remove();setTimeout(()=>URL.revokeObjectURL(link.href),30000);
}

// Preserve large JSON number tokens. Only the raw view and base64 are used for replay.
function pretty(text) {
  try {JSON.parse(text);} catch {return text;}
  let s="",depth=0,quote=false,slash=false;
  for(const c of text) {
    if(quote){s+=c;if(!slash&&c==='"') quote=false;slash=c==="\\"&&!slash;continue;}
    if(c==='"')quote=true;
    if(c==="{"||c==="["){if(++depth>80)return text;s+=c+"\n"+"  ".repeat(depth);}
    else if(c==="}"||c==="]")s+="\n"+"  ".repeat(--depth)+c;
    else if(c===",")s+=",\n"+"  ".repeat(depth);
    else if(c===":")s+=": ";
    else if(!/\s/.test(c))s+=c;
    if(s.length>2e6)return text;
  }
  return s;
}
// JSON for the tree. A number keeps the digits it was written with, and is no
// text. Null when a member would be lost: a name written twice in an object.
class Exact { constructor(source){this.source=source;} }
function parseExact(text) {
  let json;
  try{json=JSON.parse(text,(_,v,ctx)=>typeof v==="number"?new Exact(ctx?.source??String(v)):v);}catch{return null;}
  if(json===null||typeof json!=="object"||json instanceof Exact)return null;
  let names=0,quote=false;
  for(let i=0;i<text.length;i++){
    if(quote&&text[i]==="\\")i++;
    else if(text[i]==='"')quote=!quote;
    else if(!quote&&text[i]===":")names++;
  }
  const open=[json];
  while(open.length){
    const v=open.pop();
    if(!Array.isArray(v))names-=Object.keys(v).length;
    for(const child of Object.values(v))if(child!==null&&typeof child==="object"&&!(child instanceof Exact))open.push(child);
  }
  return names===0?json:null;
}
function leaf(v){return v instanceof Exact?v.source:JSON.stringify(v);}
function tree(value,key="root") {
  if(value===null||typeof value!=="object"||value instanceof Exact) return node("pre",key+": "+leaf(value));
  const branch=node("details","");branch.className="tree";
  branch.append(node("summary",key+" ("+Object.keys(value).length+")"));
  branch.ontoggle=()=>{
    if(!branch.open||branch.childElementCount>1)return;
    const keys=Object.keys(value);
    let i=0;
    const more=action("Show more",()=>{more.remove();show();});
    function show(){for(const end=Math.min(i+100,keys.length);i<end;i++)branch.append(tree(value[keys[i]],keys[i]));if(i<keys.length)branch.append(more);}
    show();
  };
  return branch;
}
const pad=(n,w=2)=>String(n).padStart(w,"0");
// Local time: it is read next to other local logs. The tooltip and exports are UTC.
function localTime(iso) {
  const d=new Date(iso);
  if(!/^\d{4}-\d\d-\d\dT/.test(iso)||Number.isNaN(d.getTime()))return String(iso);
  const day=pad(d.getMonth()+1)+"-"+pad(d.getDate());
  return (d.toDateString()===new Date().toDateString()?"":d.getFullYear()+"-"+day+" ")+pad(d.getHours())+":"+pad(d.getMinutes())+":"+pad(d.getSeconds())+"."+pad(d.getMilliseconds(),3);
}
// One width for every row: the longest offset, and a date only where one is needed.
function fitColumns() {
  let offset=6,dated=false;
  for(const {record} of $("records").children){
    offset=Math.max(offset,record.Offset.length);
    dated||=localTime(record.Time).length>12;
  }
  $("table").style.setProperty("--offset",offset+1+"ch");
  $("table").classList.toggle("dates",dated);
}
// Comparing needs two records: say how many are marked where they are marked.
function marked() {
  const n=Array.from($("records").children).filter(el=>el.querySelector("input")?.checked).length;
  $("compare").hidden=!n;
  $("compare").disabled=n!==2;
  $("compare").textContent=n===2?T("Compare selected"):T("Select two records")+" ("+n+"/2)";
}
function pair(list,name,value,cls) {
  const dt=node("dt",name),dd=node("dd","");
  if(cls)dd.className=cls;
  dd.append(typeof value==="string"?node("pre",value):value);
  list.append(dt,dd);
}
// One record, read as JSON, exact text, a tree or its raw bytes.
function recordDetail(r) {
  const box=node("div",""),bar=node("div",""),modes=node("div",""),list=node("dl","");
  box.className="detail";bar.className="bar";modes.className="seg";
  const shown=decodedValue(r),json=r.Value===null?null:parseExact(shown);
  let structured=!!json;
  if(!json&&r.Value!==null)try{const v=JSON.parse(shown);structured=v!==null&&typeof v==="object";}catch{}
  function show(mode) {
    for(const b of modes.children){b.classList.toggle("on",b.mode===mode);b.setAttribute("aria-pressed",String(b.mode===mode));}
    const text=v=>mode==="raw"?(v===null?"∅ null":v===""?'"" (empty)':v):decode(v);
    list.replaceChildren();
    if(r.KeyDecoded&&mode!=="raw")pair(list,T("Decoded key"),r.KeyDecoded);
    if(r.KeyError)pair(list,T("Key schema error"),r.KeyError,"error");
    pair(list,T("Key"),text(r.Key));
    for(const h of r.Headers||[])pair(list,h.Key,text(h.Value));
    if(r.DecodeError)pair(list,T("Schema error"),r.DecodeError,"error");
    if(r.Decoded&&mode==="json")pair(list,"Schema",r.Decoded.split(" · ")[0].replace("schema ","#"));
    pair(list,T("Value"),mode==="tree"?tree(json,T("Value")):mode==="json"?pretty(decodedValue(r)):text(r.Value));
  }
  for(const [mode,label] of [["json","JSON"],["text","Text"],["tree","Tree"],["raw","Base64"]]){
    const b=action(label,()=>show(mode));b.mode=mode;
    b.disabled=mode==="json"&&!structured||mode==="tree"&&!json;
    if(mode==="tree"&&structured&&!json)b.title=T("A name is written twice in this JSON; the tree would hide one.");
    modes.append(b);
  }
  bar.append(modes);
  if(writable)bar.append(action("Resend",()=>management(r)));
  box.append(bar,list);
  show(structured?"json":"text");
  return box;
}
// A table: columns are [title, class], cells are text or an element.
function grid(columns,rows) {
  const table=node("table",""),line=(tag,cells)=>{
    const tr=node("tr","");
    cells.forEach((c,i)=>{
      const el=c instanceof Node?node(tag,""):node(tag,c);
      if(c instanceof Node)el.append(c);
      if(columns[i][1])el.className=columns[i][1];
      tr.append(el);
    });
    return tr;
  };
  const head=node("thead",""),body=node("tbody","");
  head.append(line("th",columns.map(c=>T(c[0]))));
  body.append(...rows.map(r=>line("td",r)));
  table.append(head,body);
  return table;
}
function lagBar(value,peak) {
  const bar=node("i","");
  bar.style.width=(value?Math.max(1,100*value/peak):0)+"%";
  return bar;
}
// What differs between two records, the parts not on screen included.
function difference(x,y){
  const [a,b]=[x,y].map(r=>pretty(decodedValue(r)).split("\n")),lines=[],said=[];
  for(let i=0;i<Math.max(a.length,b.length);i++){
    if(a[i]===b[i])continue;
    if(i<a.length)lines.push("- "+(i+1)+"  "+a[i]);
    if(i<b.length)lines.push("+ "+(i+1)+"  "+b[i]);
  }
  const headers=r=>JSON.stringify(r.Headers||[]);
  if(x.Key!==y.Key)said.push(T("Different keys")+": "+decode(x.Key)+" / "+decode(y.Key));
  if(headers(x)!==headers(y))said.push(T("Different headers"));
  if(!lines.length&&x.Value!==y.Value)said.push(T("Same content, different bytes in the value"));
  if(!lines.length&&x.Value===y.Value)said.push(T(said.length?"Same value":"Same key, value and headers"));
  return said.concat(lines).join("\n");
}
function compareRows(){
  const rows=visibleRows().filter(el=>el.querySelector("input")?.checked);
  if(rows.length!==2)return notice("Select two records",true);
  modal("Compare").append(node("pre",difference(rows[0].record,rows[1].record)));
}
