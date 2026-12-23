const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const {readFileSync} = require("node:fs");
test("live reads keep exact cursors, pause safely and never display a superseded response",async()=>{
  const elements = new Map(), pending = [];
  function element() {
    return {children:[], selectedIndex:0, value:"", classList:{toggle(){}},
      append(...items){this.children.push(...items);},
      replaceChildren(...items){this.children=items;},
      get childElementCount(){return this.children.length;}};
  }
  const get = id => {
    if (!elements.has(id)) elements.set(id,element());
    return elements.get(id);
  };
  const ctx = {T:s=>s,preferences:{favorites:[]},favoritesOnly:false,onCluster(){},resetMonitor(){},cancelSearch(){},setView(){},drawScale(){},marked(){},fitColumns(){},view:"messages",document:{getElementById:get, createElement:element},TextDecoder,atob,URLSearchParams,AbortController,
    Option:function(text,value){this.value=value;},setTimeout:()=>1,clearTimeout(){},
    fetch:path=>new Promise(resolve=>pending.push({path,resolve}))};
  const respond = async (req,data)=>{
    req.resolve({ok:true,json:async()=>data});
    await new Promise(resolve=>setImmediate(resolve));
  };
  vm.runInNewContext(source("../../kafka-agent/ui.js"),ctx);
  const topic = name=>({Name:name,ID:name+"-id",Partitions:[{Partition:0}]});
  await respond(pending.shift(),{topics:[topic("a"),topic("b")],cluster:"lab",brokers:[]});
  get("topics").children[0].onclick();
  const old = pending.shift();
  get("topics").children[1].onclick();
  const latest = pending.shift();
  assert.match(latest.path,/id=b-id&cluster=lab/);
  const page={Records:[],Start:"0",Next:"9007199254740993",End:"9007199254740993"};
  await respond(latest,{...page,Pending:"3"});
  assert.match(get("meta").textContent,/⚠ 3 offsets not committed/);
  await respond(old,{...page,Next:"2"});
  get("live").onclick();
  const live=pending.shift();
  assert.match(live.path,/offset=9007199254740993/);
  get("live").onclick();
  await respond(live,{...page,Next:"999"});
  assert.match(get("status").textContent,/Paused.*9007199254740993/);
});

const source = path => readFileSync(require.resolve(path), "utf8");

test("a Kafka opens in Rıhtım Kafka everywhere, with its connection settings in the details", () => {
  const src = source("../frontend/explorer.js");
  const ctx = {window:{addEventListener(){}},expKind: () => ({icon:"", label:"Kafka"}), esc:s=>s, __:(s,...a)=>s.replace(/\{(\d)\}/g,(_,i)=>a[i])};
  vm.runInNewContext(src.slice(src.indexOf("function explorerButton"),src.indexOf("async function openExplorer")),ctx);
  const c = {id:"abc",state:"running",explorerType:"kafka"};
  const details = ctx.explorerButton(c,"btn"), row = ctx.explorerButton(c);
  assert.match(details,/data-xp-open="abc" data-xp-kafka="1".*Open Rıhtım Kafka/);
  assert.match(details,/data-xp-settings="abc"/);
  assert.match(row,/data-xp-open="abc" data-xp-kafka="1" title="Open Kafka in Rıhtım Kafka/);
  assert.doesNotMatch(row,/data-xp-settings/);
  assert.doesNotMatch(details + row + src,/Redpanda/);
  const redis = ctx.explorerButton({...c,explorerType:"redis"},"btn");
  assert.match(redis,/Open datacc/);
  assert.doesNotMatch(redis,/xp-kafka|xp-settings/);
  assert.equal(ctx.explorerButton({...c,state:"exited"},"btn"),"");
});
test("binary, null, empty and large JSON integers remain distinct",()=>{
  const src = source("../../kafka-agent/ui.js");
  const ctx = {TextDecoder,atob};
  vm.runInNewContext(src.slice(src.indexOf("function decode"),src.indexOf("function showRecord")),ctx);
  assert.notEqual(ctx.decode(null),ctx.decode(""));
  assert.equal(ctx.decode("/w=="),"Base64 · /w==");
  const json = '{"id":9007199254740993}';
  assert.equal(ctx.decode(Buffer.from(json).toString("base64")),json);
});
