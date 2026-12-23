const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const http = require("node:http");
const { spawn } = require("node:child_process");

const browser = process.env.NATS_BROWSER || [
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "/usr/bin/microsoft-edge", "/usr/bin/google-chrome", "/usr/bin/chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
].find(fs.existsSync) || "";
test("NATS Studio browser navigation, permissions and exact preview", {skip: !fs.existsSync(browser)}, async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "rihtim-nats-"));
  // The browser's helper processes write to the profile for a moment after it ended.
  t.after(async () => {
    for (let i = 0; i < 50; i++) {
      try { return fs.rmSync(dir, {recursive: true, force: true}); } catch { await new Promise(done => setTimeout(done, 100)); }
    }
  });
  const load = name => fs.readFileSync(path.join(__dirname,"../frontend",name),"utf8");
  const page = `<!DOCTYPE html><meta charset="utf-8"><style>${load("style.css")}</style>
    <main id="main"></main><script>
    const state = {view:"nats"}, $ = q=>document.querySelector(q), __ = (x,...a)=>x.replace(/\\{(\\d)\\}/g,(m,i)=>a[i]), esc = x=>String(x).replaceAll("<","&lt;"), loadingNote=()=>"Loading";
    const calls=[];
    let closed=false;
    const bridge={
      NATSCandidates:async()=>[{name:"test",port:5222}],
      NATSOpen:async p=>(calls.push({op:"open",p}),{id:"1",address:p.host+":"+p.port,write:p.write,serverID:"TEST",name:"a",version:"2",account:"A"}),
      NATSClose:async()=>closed=true,
      NATSText:async(id,ref)=>{if(id+ref!=="1r1")throw "changed";return '{"data":"'+"x".repeat(200000)+'END"}';},
      NATSSave:async(id,ref)=>{calls.push({op:"save",id,ref});return true;},
      NATSRun:async(id,c)=>{
        calls.push(c);
        if(window.answer)return window.answer(c);
        if(window.holdRun)return new Promise(resolve=>window.holdRun.push(resolve));
        if(c.op==="streams")return {inventory:{status:"ok",streams:[{name:"orders",first:"9007199254740993"}]}};
        if(c.op==="identity")return {text:'{"data":"'+"x".repeat(65527),total:200014,ref:"r1",save:true};
        if(c.op==="message")throw Error("missing");
        if(["deleteStream","purgeKey"].includes(c.op))throw Error("backup-required");
        if(c.op==="browse")return {text:"{}",rows:[{seq:"9007199254740993",subject:"<i>a</i>",time:"2026-12-22T16:02:11.4Z",body:"<b>x</b>",size:"8"},{seq:"5",subject:"b",time:"",body:"",size:"2",binary:true}]};
        if(c.op==="publish")return {text:"<b>preview</b>",challenge:"confirm"};
        return {text:'{"done":true}'};
      }
    };
    const api=()=>bridge;
    ${load("nats.js")}
    ${load("nats-workspace.js")}
    </script><script>
    async function check() {
      const wait=()=>new Promise(resolve=>setTimeout(resolve,5));
      function expect(ok,label){ if(!ok)throw Error(label); }
      renderNATS($("#main"));
      await wait();
      const f=$(".ns-connect");
      expect(f.querySelector('[data-ns-field="token"]').hidden,"unused sign-in fields hidden");
      expect(!f.elements.first.offsetParent&&!f.elements.token.offsetParent&&f.elements.host.offsetParent,"hidden fields on screen");
      f.elements.host.value="nats.example";f.elements.host.dispatchEvent(new Event("input"));
      f.requestSubmit();await wait();
      expect(!calls.length&&!$(".ns-remote").hidden,"remote host without TLS");
      f.elements.host.value="localhost";f.elements.host.dispatchEvent(new Event("input"));
      f.elements.user.value="left over";
      f.elements.login.value="token";f.elements.login.onchange();
      f.elements.token.value="secret";
      f.elements.write.checked=true;
      const saved=nsProfile({host:"a",token:"secret",password:"p",write:true});
      expect(!("token" in saved)&&!("write" in saved)&&!("password" in saved),"profile");
      f.requestSubmit();await wait();
      expect(calls[0].p.host==="127.0.0.1"&&calls[0].p.token==="secret"&&calls[0].p.user==="","one sign-in method");
      expect($(".ns-feedback").innerText.includes("9007199254740993"),"precision");
      $("[data-ns-stream]").click();await wait();
      expect(calls.at(-1).stream==="orders","stream");
      for(const tab of document.querySelectorAll("[data-ns-tab]")){
        tab.click();
        const ids=[...document.querySelectorAll("[data-ns-op]")].map(b=>b.dataset.nsOp);
        for(const id of ids){
          $('[data-ns-op="'+id+'"]').click();
          expect($(".ns-ops .on").dataset.nsOp===id&&$(".ns-op h2"),"selection");
        }
      }
      // Destructive operations sit together at the end of their group, set apart.
      for(const tab of [3,4,5]){
        document.querySelectorAll("[data-ns-tab]")[tab].click();
        let risky=false;
        for(const e of $(".ns-ops").children){
          if(e.matches(".ns-label")){risky=false;continue;}
          const risk=nsDanger.has(e.dataset.nsOp);
          expect(risk||!risky,"harmless after destructive: "+e.dataset.nsOp);
          expect(e.classList.contains("ns-guard")===(risk&&!risky&&!e.previousElementSibling.matches(".ns-label")),"guard: "+e.dataset.nsOp);
          risky=risk;
        }
      }
      // Records are readable lines, still text and still exact.
      const go=async(tab,id,set)=>{
        document.querySelectorAll("[data-ns-tab]")[tab].click();$('[data-ns-op="'+id+'"]').click();
        for(const k in set)$(".ns-op form").elements[k].value=set[k];
        $(".ns-op form").requestSubmit();await wait();
      };
      await go(0,"browse",{});
      expect(calls.at(-1).stream==="orders","stream carried over");
      expect($(".ns-seq").textContent==="9007199254740993"&&!$(".ns-feedback i,.ns-feedback b")&&$(".ns-feedback").textContent.includes("Binary"),"rows");
      $(".ns-op form").elements.sequence.value="7";$(".ns-op form").oninput();
      expect($(".ns-feedback").classList.contains("ns-stale"),"older answer looks current");
      $("[data-ns-message]").click();await wait();
      expect(calls.at(-1).op==="message"&&calls.at(-1).sequence==="9007199254740993","open message");
      expect($(".ns-feedback [role=alert]").textContent.includes("not found"),"wrapped error");
      await go(5,"deleteStream",{});
      expect($(".ns-feedback button").textContent==="Take a snapshot","way out of a missing backup");
      // The shortcut goes to the bucket at hand, not to a stream read earlier.
      await go(3,"purgeKey",{bucket:"cfg",key:"k",revision:"1"});
      $(".ns-feedback button").click();await wait();
      expect(calls.at(-1).op==="snapshot"&&calls.at(-1).stream==="KV_cfg","snapshot of another stream: "+calls.at(-1).stream);
      // A number left from reading is no default for a deletion.
      $('[data-ns-op="deleteMessage"]').click();
      expect($(".ns-op form").elements.sequence.value==="","sequence offered for deletion");
      // What the panel says about an answer has to be true for that answer.
      const says=text=>$(".ns-feedback").textContent.includes(text);
      const formOf=(tab,id)=>{document.querySelectorAll("[data-ns-tab]")[tab].click();$('[data-ns-op="'+id+'"]').click();return $(".ns-op form").elements;};
      window.answer=c=>({text:"{}",next:"21",rows:[{seq:"500",subject:"a",time:"",body:"x",size:"1"}]});
      await go(0,"browse",{stream:"orders",sequence:"500",filter:"a.b"});
      expect(formOf(3,"history").sequence.value==="1","history starts late, older revisions silently missing");
      expect(formOf(0,"subjects").filter.value==="","filter of another reading kept");
      await go(0,"browse",{stream:"orders",sequence:"500",filter:"a.b"});
      const g=$(".ns-op form");g.elements.stream.value="other";g.elements.filter.value="";g.oninput();
      [...document.querySelectorAll(".ns-feedback > button")].find(b=>b.textContent.includes("21")).click();await wait();
      expect(calls.at(-1).stream==="orders"&&calls.at(-1).subject==="a.b"&&calls.at(-1).sequence==="21","continued another stream: "+JSON.stringify(calls.at(-1)));
      window.answer=()=>({text:"{}"});
      await go(3,"keys",{bucket:"cfg",offset:"5000"});
      expect(!says("is empty")&&says("Nothing more"),"full bucket called empty");
      await go(3,"keys",{bucket:"cfg",offset:"0"});
      expect(says("is empty"),"empty bucket");
      await go(0,"consumers",{stream:"orders",offset:"9"});
      expect(!says("has no consumers"),"consumers denied");
      window.answer=()=>({text:"{}",facts:[{key:"config.subjects",value:"a",cut:true}],rows:[
        {seq:"1",subject:"a",time:"",operation:"UNKNOWN",body:"",size:"0",headers:"K: v",headerNote:"cut"},
        {seq:"2",subject:"a",time:"",operation:"DEL",body:"",size:"0",headerNote:"binary"}]});
      await go(3,"history",{bucket:"cfg",key:"k",sequence:"1"});
      const [unknown,del]=document.querySelectorAll(".ns-msg");
      expect(!unknown.textContent.includes("Deleted")&&unknown.textContent.includes("Empty content"),"unknown called deleted");
      expect(del.textContent.includes("Deleted"),"deletion");
      expect(unknown.textContent.includes("Only the beginning of the headers")&&del.textContent.includes("headers are not text"),"headers left out silently");
      expect($(".ns-facts").textContent.includes("see the raw answer"),"value cut silently");
      // Success is worded as far as it is proven.
      const commit=async(tab,id,set,done)=>{
        window.answer=c=>c.op==="commit"?done:{text:"{}",challenge:"confirm"};
        await go(tab,id,set);
        const plan=$("[data-ns-plan]").textContent, i=$("[data-ns-plan] input");i.value="confirm";i.oninput();i.form.requestSubmit();await wait();
        return plan;
      };
      const plan=await commit(2,"send",{stream:"orders",subject:"a",last:"1",payload:""},{text:"{}",facts:[{key:"duplicate",value:"true"}]});
      expect(plan.includes("Empty content"),"empty content not told before sending");
      expect(says("Nothing new was stored")&&!says("confirmed the change"),"duplicate called a change");
      await commit(5,"streamLeader",{stream:"orders"},{text:"{}"});
      expect(says("election")&&!says("confirmed the change"),"election called done");
      await commit(5,"deleteStream",{stream:"orders"},{text:"{}"});
      expect(says("confirmed the change"),"verified change");
      // A name an input cannot hold still names the same object, until edited.
      window.answer=c=>c.op==="objects"?{text:"{}",items:["a\\nb","ab"]}:c.op==="deleteObject"?{text:"{}",challenge:"confirm"}:{text:"{}"};
      await go(4,"objects",{bucket:"files"});
      $(".ns-items button").click();await wait();
      expect(calls.at(-1).op==="object"&&calls.at(-1).name==="a\\nb","opened another object: "+JSON.stringify(calls.at(-1).name));
      expect($(".ns-op form").elements.object.value==="a⏎b","line break hidden in the field");
      await go(4,"deleteObject",{});
      expect(calls.at(-1).name==="a\\nb"&&$("[data-ns-plan]").textContent.includes("a⏎b"),"deletes another object: "+JSON.stringify(calls.at(-1).name));
      const name=$(".ns-op form").elements.object;name.value="ab";name.dispatchEvent(new Event("input",{bubbles:true}));
      $(".ns-op form").requestSubmit();await wait();
      expect(calls.at(-1).name==="ab","edited name ignored");
      // The plan tells the size and the line endings that will be sent.
      window.answer=()=>({text:"{}",challenge:"confirm"});
      await go(2,"publish",{subject:"a",payload:"ş\\r\\nb"});
      expect(calls.at(-1).body==="ş\\nb"&&$("[data-ns-plan]").textContent.includes("4 B")&&says("line breaks are sent as LF"),"line endings changed silently");
      await go(2,"publish",{subject:"a",payload:"ab"});
      expect($("[data-ns-plan]").textContent.includes("2 B")&&!says("line breaks"),"needless note");
      window.answer=null;
      // A large answer is cut for display only, and says so.
      document.querySelectorAll("[data-ns-tab]")[1].click();
      $('[data-ns-op="identity"]').click();
      $(".ns-op form").requestSubmit();await wait();
      expect($(".ns-raw pre").textContent.length===65536&&$(".ns-cut").textContent.includes("200014"),"silent or missing cut");
      $("[data-ns-save-body]").click();await wait();
      expect(calls.at(-1).op==="save"&&calls.at(-1).ref==="r1","save by reference");
      $(".ns-cut button").click();await wait();
      expect($(".ns-raw pre").textContent.endsWith('END"}')&&!$(".ns-cut"),"show all");
      document.querySelectorAll("[data-ns-tab]")[2].click();
      $('[data-ns-op="publish"]').click();
      const op=$(".ns-op form");
      op.elements.subject.value="test";
      op.elements.payload.value="data";
      op.requestSubmit();await wait();
      expect(calls.at(-1).body==="data" && !$(".ns-feedback b"),"escaped preview");
      const input=$(".ns-feedback input");input.value="confirm";input.oninput();input.form.requestSubmit();
      await wait();
      expect(calls.at(-1).op==="commit","commit");
      expect($(".ns-done").textContent.includes("not confirmed"),"core publish is no proof of delivery");
      op.requestSubmit();await wait();
      expect($("[data-ns-plan]"),"second plan");
      op.elements.payload.value="other";op.oninput();
      expect(!$("[data-ns-plan]"),"plan for other data stays");
      op.requestSubmit();await wait();
      const now=Date.now;Date.now=()=>now()+91000;
      await new Promise(r=>setTimeout(r,1100));
      expect($("[data-ns-plan] input").disabled&&$("[data-ns-left]").textContent.includes("Expired"),"expired plan");
      Date.now=now;
      $("[data-ns-close]").click();await wait();
      expect(closed,"close");
      // A, then B, then A again. The first A answers last.
      const enter=async()=>{renderNATS($("#main"),true);$(".ns-connect").requestSubmit();await wait();};
      window.holdRun=[];
      await enter();
      renderNATS($("#main"),true);
      state.view="other";natsLeave();$("#main").innerHTML="B";
      state.view="nats";
      await enter();
      expect(window.holdRun.length===2,"two reads");
      const list=name=>({at:"t",inventory:{status:"ok",streams:[{name}]}});
      window.holdRun[1](list("fresh"));await wait();
      window.holdRun[0](list("stale"));await wait();
      expect($(".ns-feedback").innerText.includes("fresh")&&!$("#main").innerText.includes("stale"),"late answer of the first A");
      // A connection that opens after leaving is closed, not shown.
      window.holdRun=null;
      let opened;const shut=[];
      bridge.NATSOpen=()=>new Promise(resolve=>opened=resolve);
      bridge.NATSClose=async id=>shut.push(id);
      await enter();
      state.view="other";natsLeave();$("#main").innerHTML="B";
      opened({id:"late",address:"a",write:false});await wait();
      expect(shut.includes("late")&&$("#main").textContent==="B","late connection");
      // Long names wrap or shorten. At the smallest window nothing leaves the panel.
      state.view="nats";
      const long="N".repeat(240), big="18446744073709551615", main=$("#main");
      main.style.cssText="width:712px;overflow:hidden";
      const fits=name=>{
        const edge=main.getBoundingClientRect().right+1;
        for(const e of main.querySelectorAll(".nats-panel *")){
          if(!e.offsetParent||e.closest(".nats-result"))continue;
          expect(e.getBoundingClientRect().right<=edge,name+" overflows: "+e.tagName+"."+e.className);
        }
      };
      // Everyday names and counts show every column without scrolling sideways.
      const row=name=>({name,messages:"104120",bytes:"746586112",first:"1401",last:"1104120",consumers:"3"});
      bridge.NATSOpen=async()=>({id:"1",address:"127.0.0.1:4222",account:"A",name:"n",version:"2",serverID:"S",write:false});
      bridge.NATSRun=async()=>({at:"2026-12-22T16:02:11Z",inventory:{status:"ok",streams:["NOTIFICATIONS","OBJ_invoices"].map(row)}});
      // The width the smallest window leaves, just wide enough for two columns.
      main.style.width="764px";
      renderNATS(main,true);await wait();
      $(".ns-connect").requestSubmit();await wait();
      expect(getComputedStyle($(".ns-split")).gridTemplateColumns.split(" ").length===2,"two columns");
      const table=$(".ns-feedback .nats-result");
      // Turkish headings are the longest.
      ["Akış","Mesajlar","Boyut","İlk sıra numarası","Son sıra numarası","Tüketiciler"].forEach((t,i)=>table.querySelectorAll("th")[i].textContent=t);
      expect(table.querySelector("tbody")&&table.scrollWidth<=table.clientWidth,"columns cut: "+table.scrollWidth+">"+table.clientWidth);
      for(const th of table.querySelectorAll("th"))for(const w of th.textContent.split(" ")){
        const r=document.createRange(),at=th.firstChild.data.indexOf(w);
        r.setStart(th.firstChild,at);r.setEnd(th.firstChild,at+w.length);
        expect(r.getClientRects().length===1,"word broken: "+w);
      }
      // The read time shares the line of the count or the filter, never the line of a message.
      const many=[...Array(11)].map((_,i)=>row("S"+i));
      for(const [name,inventory] of Object.entries({
        empty:{status:"ok",streams:[]},incomplete:{status:"incomplete",streams:[]},
        one:{status:"ok",streams:[row("ONE")]},filter:{status:"ok",streams:many},
      }))for(const width of ["764px","1000px"]){
        main.style.width=width;
        bridge.NATSRun=async()=>({at:"2026-12-22T16:02:11Z",inventory});
        renderNATS(main,true);await wait();
        $(".ns-connect").requestSubmit();await wait();
        const time=$(".ns-read .ns-dim").getBoundingClientRect(),text=document.createRange();
        const first=$(".nats-result").firstElementChild;
        expect(first.matches({empty:"p",incomplete:".error",one:".ns-count",filter:".ns-find"}[name]),name+" shows "+first.outerHTML);
        // An input has no text to measure, a count is a short part of its line.
        text.selectNodeContents(first.querySelector("span")||first);
        for(const r of first.matches("input")?[first.getBoundingClientRect()]:text.getClientRects())
          expect(r.right<=time.left||r.left>=time.right||r.bottom<=time.top||r.top>=time.bottom,name+" at "+width+" runs into the read time");
        expect(["one","filter"].includes(name)===first.getBoundingClientRect().top<time.bottom,name+" at "+width+" is on the wrong line");
      }
      main.style.width="764px";
      // Details open over the page. The strip that stays in sight keeps its height.
      const strip=$(".ns-top").offsetHeight, about=$(".ns-about");
      about.open=true;
      expect($(".ns-top").offsetHeight===strip&&about.querySelector("dl").offsetHeight>0,"details push the page down");
      $(".ns-op h2").click();
      expect(!about.open,"details stay over the page");
      // On a wide screen a field and its button stay together.
      main.style.width="3400px";
      expect($(".ns-workbench").offsetWidth<=1400,"spread over a wide screen: "+$(".ns-workbench").offsetWidth);
      main.style.width="712px";
      bridge.NATSCandidates=async()=>[{name:long,port:4222}];
      bridge.NATSOpen=async()=>({id:"1",address:long+":4222",account:long,name:long,version:"2",serverID:long,write:true});
      bridge.NATSRun=async(id,c)=>({at:"2026-12-22T16:02:11Z",text:long,items:[long],facts:[{key:"config.subjects",value:long}],challenge:c.op==="deleteStream"?long:"",
        rows:[{seq:big,subject:long,time:"2026-12-22T16:02:11Z",operation:"PURGE",body:long,headers:long,size:big}]});
      renderNATS(main,true);await wait();
      fits("connect");
      $(".ns-connect").requestSubmit();await wait();
      $(".ns-about").open=true;
      expect(getComputedStyle($(".ns-top")).position==="sticky"&&$(".ns-top").classList.contains("ns-armed"),"target and mode stay in sight");
      for(const [tab,id] of [[0,"browse"],[0,"message"],[5,"deleteStream"]]){
        await go(tab,id,tab?{stream:long}:{stream:long,sequence:"1"});
        document.querySelectorAll(".ns-feedback details").forEach(d=>d.open=true);
        fits(id);
      }
      // A deletion that was undone, and one whose undoing failed.
      for(const code of ["kept","held"]){
        bridge.NATSRun=async(id,c)=>{
          if(c.op==="commit")throw Error(code);
          return {at:"2026-12-22T16:02:11Z",text:'{"config":{"subjects":["orders.>"]}}',challenge:c.op==="deleteStream"?"code":""};
        };
        await go(5,"deleteStream",{stream:"orders"});
        const answer=$("[data-ns-plan] input");
        answer.value="code";answer.oninput();
        $("[data-ns-plan]").requestSubmit();await wait();
        expect($(".ns-feedback [role=alert]").textContent.startsWith("Not deleted"),code+" says nothing was deleted");
        expect(!!$("[data-ns-before]")===(code==="held"),code+" shows the config to put back");
        if(code==="held")expect($("[data-ns-before]").textContent.includes("orders.>"),"the subjects to put back");
      }
      // Without the system account the server tab says so, not that JetStream is missing.
      bridge.NATSRun=async()=>{throw Error("unavailable");};
      await go(1,"VARZ",{});
      expect($(".ns-feedback").textContent.includes("system account"),"server report without the system account");
      await go(0,"account",{});
      expect($(".ns-feedback").textContent.includes("No JetStream responder"),"JetStream not there");
      return "STUDIO_OK";
    }
    check().catch(e=>"STUDIO_ERROR "+e.stack).then(text=>fetch("/",{method:"POST",body:text}));
    </script>`;
  // The page sends its result here and the browser is ended then. Chrome's --dump-dom with a virtual
  // clock hung now and then on GitHub's runners.
  let answer;
  const result = new Promise(resolve => answer = resolve);
  const server = http.createServer((req, res) => {
    if (req.method !== "POST") return res.setHeader("Content-Type", "text/html").end(req.url === "/" ? page : "");
    let body = "";
    req.on("data", x => body += x).on("end", () => { res.end(); answer(body); });
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  // Ubuntu 24.04 (GitHub's runners) and root have no Chrome sandbox. The page is this test's own.
  const sandbox = process.platform === "linux" ? ["--no-sandbox"] : [];
  const child = spawn(browser, [...sandbox, "--headless", "--no-first-run", "--disable-background-networking", "--disable-extensions",
    "--user-data-dir=" + path.join(dir, "profile"), `http://127.0.0.1:${server.address().port}/`], {windowsHide: true, stdio: ["ignore", "ignore", "pipe"]});
  let log = "";
  child.stderr.on("data", x => log += x);
  const gone = new Promise(resolve => child.on("exit", resolve).on("error", e => { log += e; resolve(); }));
  const limit = setTimeout(() => answer("no answer from the page " + log.slice(-1500)), 60000);
  gone.then(() => answer("the browser ended " + log.slice(-1500)));
  try {
    assert.equal(await result, "STUDIO_OK");
  } finally {
    clearTimeout(limit);
    child.kill();
    await gone;
    server.closeAllConnections();
    server.close();
  }
});
