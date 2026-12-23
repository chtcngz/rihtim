// Exercise the real browser DOM through the ephemeral explorer proxy.
import {execFileSync,spawn} from "node:child_process";
import {readFile} from "node:fs/promises";
import {join} from "node:path";
import {setTimeout as sleep} from "node:timers/promises";
import assert from "node:assert/strict";

const [browser,profile,url,mode,container]=process.argv.slice(2);
const proc=spawn(browser,["--headless=new","--no-first-run","--disable-extensions","--remote-debugging-port=0","--user-data-dir="+profile,"about:blank"],{windowsHide:true,stdio:"ignore"});
let ws,serial=0;
const calls=new Map();
async function until(fn,description){
  for(let n=0;n<140;n++){if(await fn())return;await sleep(100);}
  throw Error("Timed out: "+description);
}
try {
  let port;
  await until(async()=>{try{port=(await readFile(join(profile,"DevToolsActivePort"),"utf8")).split(/\s/)[0];return !!port;}catch{return false;}},"browser start");
  const pages=await (await fetch("http://127.0.0.1:"+port+"/json/list")).json();
  ws=new WebSocket(pages.find(p=>p.type==="page").webSocketDebuggerUrl);
  await new Promise((resolve,reject)=>{ws.onopen=resolve;ws.onerror=reject;});
  ws.onmessage=ev=>{
    const msg=JSON.parse(ev.data);
    if(msg.id){calls.get(msg.id)?.(msg);calls.delete(msg.id);}
    if(msg.method==="Runtime.exceptionThrown")console.error(msg.params.exceptionDetails.exception?.description);
  };
  const send=(method,params={})=>new Promise(resolve=>{
    const id=++serial;calls.set(id,resolve);ws.send(JSON.stringify({id,method,params}));
  });
  const js=async expression=>{
    const r=await send("Runtime.evaluate",{expression,returnByValue:true,awaitPromise:true});
    if(r.result?.exceptionDetails)throw Error(r.result.exceptionDetails.exception.description);
    return r.result.result.value;
  };
  await send("Runtime.enable");
  await send("Page.navigate",{url:url+"#lang=tr&theme=dark"});
  await until(()=>js('document.querySelectorAll("#topics button").length>0'),"topics");
  if(mode==="manage")await manageFlow(js);else if(mode==="stopped")await stoppedFlow(js);else if(mode==="truth")await truthFlow(js,JSON.parse(await readFile(container,"utf8")));else if(mode==="follow")await followFlow(js,send,Number(container));else await readFlow(js);
  await send("Browser.close");
} finally {ws?.close();if(proc.exitCode===null)proc.kill();}

// Follow a busy topic. Prints the heap after garbage collection, so that a
// leak shows as growth and not as garbage waiting to be collected.
async function followFlow(js,send,seconds){
  await js('$("topics").children[0].click()');
  await until(()=>js('!$("live").disabled'),"first page");
  await js('$("live").click()');
  let last=-1n;
  for(let i=0;i<=10;i++){
    await send("HeapProfiler.collectGarbage");
    const heap=(await send("Runtime.getHeapUsage")).result.usedSize;
    const seen=await js('({cursor,following,rows:$("records").children.length,status:$("status").textContent,offsets:Array.from($("records").children).map(el=>el.record.Offset)})');
    console.log(i,(heap/1048576).toFixed(1)+" MiB heap",seen.rows+" rows","cursor "+seen.cursor);
    assert.equal(seen.following,true,seen.status);
    assert.ok(seen.rows<=100);
    assert.ok(BigInt(seen.cursor)>last,"stalled at "+seen.cursor);
    last=BigInt(seen.cursor);
    seen.offsets.forEach((o,n)=>assert.ok(!n||BigInt(o)===BigInt(seen.offsets[n-1])+1n,"gap before "+o));
    if(i<10)await sleep(seconds*100);
  }
}

// Everything on screen against what was written: every record once, each of its
// parts exact, both exports, and the groups as Kafka's own tool lists them.
async function truthFlow(js,want){
  await js('Array.from($("topics").children).find(b=>b.topic.Name==="truth").click()');
  await until(()=>js('$("records").children.length>0'),"records");
  await js('window.blobs=[];URL.createObjectURL=b=>{blobs.push(b);return "about:blank#";};HTMLAnchorElement.prototype.click=function(){};');
  const text=v=>{
    if(v===null)return "∅ null";
    if(v==="")return '"" (empty)';
    try{return new TextDecoder("utf-8",{fatal:true,ignoreBOM:true}).decode(Buffer.from(v,"base64"));}catch{return "Base64 · "+v;}
  };
  let checked=0;
  for(const partition of Object.keys(want.records)){
    const all=want.records[partition],seen=[];
    await js('$("partition").value='+JSON.stringify(partition)+';$("first").click()');
    for(;;){
      await until(()=>js('!loading && !$("live").disabled'),"page");
      assert.notEqual(await js('$("status").className'),"error",await js('$("status").textContent'));
      const got=await js(`Array.from($("records").children).map(row=>{
        row.open=true;row.ontoggle();
        const cells=[...row.querySelector("summary").children].slice(1).map(e=>e.textContent);
        const modes=[...row.querySelectorAll(".seg button")];
        const read=()=>[...row.querySelectorAll("dl")[0].children].map(e=>e.textContent);
        modes[1].click();const text=read();modes[3].click();const raw=read();
        let json=null,tree=null;
        if(!modes[0].disabled){modes[0].click();json=read().at(-1);}
        if(!modes[2].disabled){modes[2].click();const d=row.querySelector(".tree");d.open=true;d.ontoggle();tree=[...d.querySelectorAll("pre")].map(e=>e.textContent);}
        return {cells,title:row.querySelector(".when").title,text,raw,json,tree};
      })`);
      if(!all.length){assert.equal(got.length,0);assert.match(await js('$("status").textContent'),/kayıt yok/);break;}
      const files=await js('(async()=>{blobs.length=0;download("json");download("csv");return Promise.all(blobs.map(b=>b.text()));})()');
      assert.equal(files.length,2,await js('$("status").textContent'));
      const json=JSON.parse(files[0]).records,csv=files[1].split("\r\n").slice(1);
      assert.equal(csv.length,got.length);
      got.forEach((g,i)=>{
        const w=all[seen.length],where=partition+"/"+w?.Offset;
        assert.ok(w,"more records than were written");
        seen.push(w);
        assert.deepEqual(g.cells.slice(0,2),["P"+partition,w.Offset],where);
        assert.equal(new Date(g.title).getTime(),w.Time,where);
        const key=text(w.Key),value=text(w.Value);
        assert.equal(g.cells[3],key.length>80?key.slice(0,80)+"…":key,where);
        assert.equal(g.cells[4],(value.length>400?value.slice(0,400)+"…":value).replace(/\s+/g," "),where);
        const parts=show=>["Anahtar",show(w.Key),...w.Headers.flatMap(h=>[h.Key,show(h.Value)]),"Değer",show(w.Value)];
        assert.deepEqual(g.text,parts(text),where);
        assert.deepEqual(g.raw,parts(v=>v===null?"∅ null":v===""?'"" (empty)':v),where);
        if(w.JSON)assert.equal(g.json.replace(/\s/g,""),value.replace(/\s/g,""),where);else assert.equal(g.json,null,where);
        assert.deepEqual(g.tree,w.Tree??null,where);
        const same=r=>[r.Offset,r.Key,r.Value,(r.Headers||[]).map(h=>[h.Key,h.Value])];
        assert.deepEqual(same(json[i]),same(w),where);
        const q=v=>'"'+String(v??"").replace(/"/g,'""')+'"';
        assert.ok(csv[i].startsWith([partition,w.Offset,json[i].Time,w.Key,w.Value,w.Key===null,w.Value===null].map(q).join(",")+","),where+" "+csv[i].slice(0,200));
        checked++;
      });
      if(await js('$("next").disabled'))break;
      await js('$("next").click()');
    }
    assert.equal(seen.length,all.length,"records of partition "+partition);
  }
  await js('$("query").value="";$("all").click()');
  await until(()=>js('$("status").textContent.includes("Tarama bitti")'),"scan");
  const total=Object.values(want.records).flat().length;
  assert.equal(await js('$("records").children.length'),total);
  console.log(checked,"records on screen, in JSON and in CSV equal to what was written");
  await js('$("groups").click()');
  for(const [group,g] of Object.entries(want.groups)){
    await until(()=>js('Array.from($("groupList").options).some(o=>o.value==='+JSON.stringify(group)+')'),"group "+group);
    await js('$("groupList").value='+JSON.stringify(group)+';$("groupList").onchange()');
    await until(()=>js('!loading && $("lagData").childElementCount===2'),"lag of "+group);
    const rows=await js('Array.from($("lagData").querySelectorAll("table")[0].querySelectorAll("tbody tr")).map(r=>[...r.children].slice(0,5).map(e=>e.textContent))');
    assert.deepEqual(rows,g.rows,group);
    const members=await js('$("lagData").lastElementChild.textContent');
    assert.ok(members.includes("("+g.state+")"),group+" "+members);
    for(const part of g.members)assert.ok(members.includes(part),group+": "+part+" in "+members);
    console.log(group,JSON.stringify(rows),"equal to kafka-consumer-groups.sh");
  }
}

// The agent stops under an open page: it must say so and offer a new session.
async function stoppedFlow(js){
  await js('$("filter").value="sample";list();$("topics").children[0].click()');
  await until(()=>js('$("records").children.length>0'),"records");
  execFileSync("docker",["kill",container]);
  await js('$("last").click()');
  await until(()=>js('$("status").className==="error"'),"stopped agent reported");
  assert.deepEqual(await js('Array.from($("status").querySelectorAll("button")).map(b=>b.textContent)'),["Tekrar dene","Oturumu yeniden aç"]);
  assert.equal(await js('$("records").children.length'),0);
}

// Produce through the form: nothing is sent until the exact target is typed.
async function manageFlow(js){
  await js('Array.from($("topics").children).find(b=>b.topic.Name==="lab").click()');
  await until(()=>js('$("records").children.length>0 && !$("manage").hidden'),"managed topic");
  await js('$("manage").click()');
  await js('{const s=$("dialogBody").querySelector("select");s.value="produce";s.onchange();}');
  await js(`{
    const form=$("dialogBody").querySelector("form"), inputs=[...form.querySelectorAll("input,textarea")];
    const set=(el,v)=>{if(el.type==="checkbox")el.checked=v;else el.value=v;el.dispatchEvent(new Event("input",{bubbles:true}));};
    const by=text=>inputs.find(el=>el.parentElement.firstChild.textContent===text);
    set(by("Null anahtar"),false);set(by("Anahtar"),"browser");set(by("Değer"),'{"şehir":"İzmir"}');
    window.confirmBox=by("Onaylamak için yaz");window.setField=set;window.submitButton=form.querySelector("[type=submit]");
  }`);
  assert.equal(await js('submitButton.disabled'),true);
  await js('setField(confirmBox,"produce sample")');
  assert.equal(await js('submitButton.disabled'),true);
  await js('setField(confirmBox,"produce lab")');
  assert.equal(await js('submitButton.disabled'),false);
  await js('submitButton.click()');
  await until(()=>js('$("dialogBody").textContent.startsWith("✓")'),"produced");
}
async function readFlow(js){
  await js('Array.from($("topics").children).find(b=>b.topic.Name==="sample").click()');
  await until(()=>js('$("records").children.length===50'),"last 50");
  assert.equal(await js('$("records").lastElementChild.record.Offset'),"999");
  assert.equal(await js('$("manage").hidden'),true);
  await js('$("first").click()');
  await until(()=>js('$("records").firstElementChild?.record.Offset==="0"'),"earliest");
  await js('$("records").children[0].querySelector("input").click()');
  assert.equal(await js('$("compare").hidden'),false);
  await js('$("next").click()');
  await until(()=>js('$("records").firstElementChild?.record.Offset==="50"'),"next page");
  assert.equal(await js('$("compare").hidden'),true,"the marked record is gone");
  await js('$("match").value="regex";$("query").value="not-present";$("apply").click()');
  await until(()=>js('visibleRows().length===0'),"worker");
  await js('$("query").value="^99";$("all").click()');
  await until(()=>js('$("status").textContent.includes("Tarama bitti")'),"all partitions");
  assert.equal(await js('visibleRows().length'),11);
  await js('$("monitor").click()');
  await until(()=>js('$("storage").textContent.includes("MiB")'),"monitor");
  assert.equal(await js('$("messagesView").hidden && !$("clusterView").hidden'),true);
  await js('$("messages").click();$("last").click()');
  await until(()=>js('!$("live").disabled'),"follow");
  // The scale shows the page, and choosing a place on it reads there.
  assert.deepEqual(await js('[$("scaleStart").textContent,$("scaleEnd").textContent,$("window").style.left]'),["0","1000","95%"]);
  assert.ok(await js('{const el=$("records");el.scrollHeight-el.scrollTop-el.clientHeight<2}'),"newest record in view");
  await js('$("seekbar").value=500;$("seekbar").onchange()');
  await until(()=>js('$("records").firstElementChild?.record.Offset==="500"'),"read from the scale");
  assert.equal(await js('$("records").scrollTop'),0);
  await js('$("records").children[0].open=true');
  await until(()=>js('!!$("records").querySelector(".detail dl")'),"record detail");
  await js('$("last").click()');
  await until(()=>js('!$("live").disabled'),"follow");
  await js('$("live").click()');
  await until(()=>js('following && $("status").textContent.includes("1000")'),"following");
  await js('$("live").click()');
  assert.equal(await js('following'),false);
}
