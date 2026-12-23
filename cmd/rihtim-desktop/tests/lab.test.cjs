const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const {URLSearchParams}=require("node:url");
const state = {view:"tools", workspace:{root:"A"}};
const ctx = vm.createContext({state, TL:{tool:"lab"}, LANG:"tr", esc:s=>String(s).replaceAll("<","&lt;").replaceAll('"',"&quot;")});
ctx.URLSearchParams=URLSearchParams;
vm.runInContext(fs.readFileSync(require.resolve("../frontend/lab.js"),"utf8"),ctx);

test("workspace tools discard late replies on navigation and workspace changes",()=>{
  const el={isConnected:true};
  assert.equal(ctx.labCurrent(el,"A"),true);
  assert.equal(ctx.labCurrent(el,"B"),false);
  el.isConnected=false;
  assert.equal(ctx.labCurrent(el,"A"),false);
});

test("map renders cyclic links without recursion, escapes labels and distinguishes missing targets",()=>{
  const graph=ctx.labMap([{Name:"a",Links:[{Target:"b",Source:"depends_on"},{Target:"<img>",Source:"env: <key>"}]},{Name:"b",Links:[{Target:"a",Source:"depends_on"}]}],"a",[{name:"b",where:"host"}]);
  assert.match(graph,/host/);
  assert.match(graph,/&lt;img> · \?/);
  assert.doesNotMatch(graph,/<img>|<key>/);
  assert.equal(graph.match(/data-node="b"/g).length,2);
});

test("encoded path and query, required fields and masked curl export",()=>{
  const headers={};
  const path=ctx.labParameters("/v/{id}",[{In:"path",Name:"id",Value:"a/b"},{In:"query",Name:"q",Value:"x y&z"},{In:"header",Name:"X-Test",Value:"private"}],headers);
  assert.equal(path,"/v/a%2Fb?q=x+y%26z");
  assert.equal(headers["X-Test"],"private");
  assert.throws(()=>ctx.labParameters("/v/{id}",[],{}));
  const cmd=ctx.labCurl({HTTPS:true,Port:443},{Method:"POST",Headers:headers,Body:"it's",Token:"secret",Path:path});
  assert.match(cmd,/https:\/\/127.0.0.1:443/);
  assert.doesNotMatch(cmd,/private|secret/);
});

test("full graph has one node per service and coalesces evidence, including cycles",()=>{
  const html=ctx.labTopology([{Name:"first",Links:[{Target:"db",Source:"depends_on"},{Target:"db",Source:"env: DB_URL"}]},
    {Name:"db",Links:[{Target:"first",Source:"env: CALLBACK"}]},{Name:"isolated",Links:[]}],"first");
  assert.equal(html.match(/data-live/g).length,3);
  assert.equal(html.match(/marker-end=/g).length,2);
  assert.match(html,/depends_on, env: DB_URL/);
  assert.doesNotMatch(html,/NaN|Infinity/);
});

test("volumes that need manual recovery are named, older records have none",()=>{
  assert.equal(ctx.labManual({}),"");
  assert.equal(ctx.labManual({Manual:null}),"");
  const text=ctx.labManual({Manual:{dev_b:"p",dev_a:"pg_tblspc/1"}});
  assert.match(text,/dev_a \(pg_tblspc\/1\), dev_b \(p\)/);
  assert.match(text,/geri yüklenemez/);
});

test("a response is indented without changing a digit of it",()=>{
  assert.equal(ctx.labPretty('{"id":9007199254740993,"total":129.90,"e":{},"l":[ ],"s":"a, {b}: \\"c\\""}'),
    '{\n  "id": 9007199254740993,\n  "total": 129.90,\n  "e": {},\n  "l": [],\n  "s": "a, {b}: \\"c\\""\n}');
  assert.equal(ctx.labPretty('[1,[2]]'),"[\n  1,\n  [\n    2\n  ]\n]");
  for(const raw of ["","plain","{broken","12.50",'"text"',"null"])assert.equal(ctx.labPretty(raw),raw);
  const big=JSON.stringify(Array.from({length:60000},(_,i)=>({id:i,tags:[]}))),start=Date.now();
  assert.deepEqual(JSON.parse(ctx.labPretty(big)),JSON.parse(big));
  assert.ok(Date.now()-start<3000);
});

test("only a repeated plain read goes without asking",()=>{
  const get={Method:"GET",Headers:{},Token:""};
  assert.equal(ctx.labAsks(get,false),true);
  assert.equal(ctx.labAsks(get,true),false);
  assert.equal(ctx.labAsks({...get,Token:"x"},true),true);
  assert.equal(ctx.labAsks({...get,Headers:{"X-Test":"x"}},true),true);
  for(const Method of ["POST","PUT","PATCH","DELETE"])assert.equal(ctx.labAsks({...get,Method},true),true);
});

test("errors to act on are in Turkish and keep the safety snapshot, others come as they are",()=>{
  assert.match(ctx.labError("Error: keep the project containers stopped, not removed, to verify ownership"),/silmeden durdurun/);
  assert.equal(ctx.labError(Error("manual recovery required, safety snapshot ab12: cause")),"Elle kurtarma gerekli. Güvenlik kaydı: ab12: cause");
  assert.equal(ctx.labError("something else"),"something else");
  assert.equal(ctx.labBytes(48211034),"46.0 MiB");
  assert.equal(ctx.labBytes(12),"12 B");
});

test("a neighbour is listed once with all that points to it",()=>{
  const near=ctx.labNeighbours([{Name:"a",Links:[{Target:"db",Source:"depends_on"},{Target:"db",Source:"env: DB"}]},{Name:"db",Links:[]}],"a");
  assert.equal(JSON.stringify(near),'{"from":[],"to":[{"Name":"db","Sources":["depends_on","env: DB"]}]}');
});

test("a lamp follows the state, also for a service nothing is known of",()=>{
  assert.equal(JSON.stringify(ctx.labWhere({name:"a",where:"docker"})),'{"kind":"docker","text":"docker"}');
  assert.equal(JSON.stringify(ctx.labWhere()),'{"kind":"missing","text":"—"}');
  const near=ctx.labMap([{Name:"a",Links:[{Target:"b",Source:"depends_on"}]},{Name:"b",Links:[]}],"a",[{name:"b",where:"down"}]);
  assert.match(near,/class="dot mini down" data-lamp="b" title="down"/);
});

test("data a snapshot leaves out is named, writable first, and unknown is not none",()=>{
  const V=["p_a"],anon="ab".repeat(32);
  assert.equal(JSON.stringify(ctx.labOutside({Volumes:[]})),"[]");
  assert.equal(ctx.labOutside({Volumes:V,Outside:null}),null);
  assert.equal(JSON.stringify(ctx.labOutside({Volumes:V,Outside:[]})),"[]");
  const lines=ctx.labOutside({Volumes:V,Outside:[{Service:"db",Type:"bind",Source:"C:/conf",Path:"/conf",Writable:false},
    {Service:"db",Type:"volume",Source:anon,Path:"/data",Writable:true},{Service:"",Type:"volume",Source:"shared",Path:"/s",Writable:true}]});
  assert.equal(JSON.stringify(lines),JSON.stringify(["db · /data · anonim volume","? · /s · harici volume shared","db · /conf · bu makinedeki klasör veya dosya C:/conf (salt okunur)"]));
});

test("a writer that spoils a snapshot or a restore is named in Turkish",()=>{
  assert.match(ctx.labError("volume p_a changed during capture: something outside the project writes to it"),/^p_a volume’ü kayıt sırasında değişti/);
  assert.match(ctx.labError("restore cancelled, safety snapshot ab: another container used volume p_a during the restore"),/^Geri yükleme iptal edildi.*ab/);
  assert.match(ctx.labError("another container used volume p_a during the restore"),/p_a volume’ünü kullandı/);
});
