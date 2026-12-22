(async()=>{
  const log = value => window.runtime.EventsEmit("bench:progress",value);
  const sleep = ms=>new Promise(resolve=>setTimeout(resolve,ms));
  const until = fn=>new Promise((resolve,reject)=>{
    if(fn())return resolve();
    const timeout=setTimeout(()=>{mo.disconnect();reject(Error("timeout "+String(fn)))},15000);
    const mo=new MutationObserver(()=>{
      if(!fn())return;
      clearTimeout(timeout);mo.disconnect();resolve();
    });
    mo.observe(document.body,{subtree:true,childList:true});
  });
  let longest=0;
  new PerformanceObserver(list=>{for(const e of list.getEntries())longest=Math.max(longest,e.duration)}).observe({entryTypes:["longtask"]});
  const block=()=>{const n=Math.round(longest);longest=0;return n;};
  try{
    await until(()=>state.workspace && document.querySelector("#main"));
    await sleep(3000);
    log("baseline");
    await sleep(5000);
    log("open");
    state.view="nats"; render();
    const complete=()=>document.querySelector(".ns-feedback [data-ns-count]")?.dataset.nsCount==="261" &&
      document.querySelectorAll(".ns-feedback tbody tr").length===50;
    const connect=async()=>{
      const f=document.querySelector(".ns-connect");
      f.elements.port.value="BENCH_PORT";
      f.requestSubmit();
      await until(complete);
    };
    await connect();
    log("idle");
    await sleep(5000);
    log("reads");
    const reads=[];
    for(let i=0;i<100;i++){
      const start=performance.now();
      document.querySelector(".ns-op form").requestSubmit();
      await until(complete);
      reads.push(performance.now()-start);
    }
    reads.sort((a,b)=>a-b);
    log("reads-end-p50="+reads[50]+"-p95="+reads[95]+"-longtask="+block());
    for(let i=0;i<100;i++){
      document.querySelector("[data-ns-close]").click();
      await connect();
      if(i%25===24)log("connections-"+(i+1));
    }
    log("soak");
    for(let i=0;i<BENCH_SOAK;i++){
      document.querySelector(".ns-op form").requestSubmit();
      await until(complete);
      await sleep(5000);
    }
    document.querySelector('[data-ns-tab="2"]').click();
    const form=document.querySelector(".ns-op form");
    form.elements.subject.value="bench.live";
    form.requestSubmit();
    log("traffic");
    await until(()=>document.querySelector(".ns-raw pre"));
    document.querySelector(".ns-cut button")?.click();
    await until(()=>!document.querySelector(".ns-cut"));
    const sample=JSON.parse(document.querySelector(".ns-raw pre").textContent);
    if(sample.complete_history!==false||sample.messages.length>50) throw Error("Unbounded sample");
    // Every kept message is whole, and the drop counter is a real number.
    if(!sample.messages.length||sample.messages.some(m=>atob(m.base64)!=="x".repeat(4096))) throw Error("Damaged sample");
    if(!Number.isInteger(sample.client_dropped)) throw Error("No drop counter");
    log("live-"+sample.messages.length+"-"+sample.stop.replaceAll(" ","-")+"-dropped="+sample.client_dropped+"-slow="+sample.slow_consumer+"-longtask="+block());
    // Follow the indexes by clicking, through the real bridge and server.
    log("index");
    for(let i=0;!window.benchIndexed;i++){
      if(i>300)throw Error("No index data");
      await sleep(100);
    }
    const text=()=>document.querySelector(".ns-raw pre")?.textContent||"";
    const pick=async(tab,index,fields)=>{
      document.querySelector('[data-ns-tab="'+tab+'"]').click();
      document.querySelectorAll(".ns-ops button")[index].click();
      const f=document.querySelector(".ns-op form");
      for(const k in fields)f.elements.namedItem(k).value=fields[k];
      f.requestSubmit();
      await until(()=>text());
    };
    const follow=async(name,data)=>{
      const link=[...document.querySelectorAll(".ns-links button")].find(b=>b.textContent===name);
      if(!link) throw Error("Not in the index: "+name);
      link.click();
      await until(()=>text().includes(data));
      if(!document.querySelector("[data-ns-save-body]")) throw Error("No save button: "+name);
    };
    await pick(3,0,{bucket:"benchkv"});
    await follow("color",btoa("red"));
    await pick(4,0,{bucket:"benchfiles"});
    await follow("a b.txt",btoa("hello"));
    await pick(0,2,{stream:"KV_benchkv",filter:"$KV.benchkv.size"});
    if(!text().includes("$KV.benchkv.size")||text().includes("$KV.benchkv.color")) throw Error("Subject filter");
    // Errors arrive through the real bridge with their own meaning.
    document.querySelectorAll(".ns-ops button")[1].click();
    document.querySelector(".ns-op form").elements.stream.value="NOPE";
    document.querySelector(".ns-op form").requestSubmit();
    await until(()=>document.querySelector(".ns-feedback [role=alert]"));
    if(document.querySelector(".ns-feedback [role=alert]").textContent!==natsProblem("missing"))throw Error("Error text: "+document.querySelector(".ns-feedback").textContent);
    log("index-ok-longtask="+block());
    // Change data the way a person does, through the window, bridge and server.
    // The Go side then compares every byte with a client of its own.
    document.querySelector("[data-ns-close]").click();
    const again=document.querySelector(".ns-connect");
    again.elements.port.value="BENCH_PORT";
    again.elements.write.checked=true;
    again.requestSubmit();
    await until(()=>document.querySelector(".ns-feedback [data-ns-count]")?.dataset.nsCount==="264");
    const change=async(tab,op,fields,file)=>{
      document.querySelector('[data-ns-tab="'+tab+'"]').click();
      document.querySelector('[data-ns-op="'+op+'"]').click();
      const f=document.querySelector(".ns-op form");
      for(const k in fields)f.elements.namedItem(k).value=fields[k];
      if(file){
        const input=f.querySelector("[type=file]"), box=new DataTransfer();
        box.items.add(new File([file],"x.bin"));
        input.files=box.files;
        await input.onchange();
      }
      f.requestSubmit();
      await until(()=>document.querySelector("[data-ns-plan],.ns-feedback [role=alert]"));
      const plan=document.querySelector("[data-ns-plan]");
      if(!plan)throw Error(op+": "+document.querySelector(".ns-feedback").textContent);
      const code=plan.querySelector("input");
      code.value=plan.querySelector("code").textContent;
      code.oninput();
      plan.requestSubmit();
      await until(()=>document.querySelector(".ns-done,.ns-feedback [role=alert]"));
      if(!document.querySelector(".ns-done"))throw Error(op+": "+document.querySelector(".ns-feedback").textContent);
    };
    const bytes=new Uint8Array(70000).map((_,i)=>i*31%256);
    await change(3,"putKey",{bucket:"benchkv",key:"typed",revision:"0",payload:" ş😀\n\"<b>\\u003c "});
    await change(3,"putKey",{bucket:"benchkv",key:"file",revision:"0"},bytes);
    await change(3,"deleteKey",{bucket:"benchkv",key:"color",revision:"1"});
    await change(4,"putObject",{bucket:"benchfiles",object:"new"},bytes);
    await change(4,"deleteObject",{bucket:"benchfiles",object:"a b.txt"});
    log("wrote");
    for(let i=0;!window.benchChecked;i++){
      if(i>100)throw Error("Written data not confirmed");
      await sleep(100);
    }
    log("write-"+window.benchChecked);
    if(window.benchChecked!=="ok")throw Error("Written data differs: "+window.benchChecked);
    await pick(0,6,{stream:"BIG",sequence:"1"});
    await until(()=>document.querySelector(".ns-cut"));
    await sleep(500);
    log("message-1MiB-longtask="+block());
    // The window is hidden, so force the layout a visible one would need.
    const cost=[];
    for(let i=0;i<20;i++){
      document.querySelector(".ns-op form").requestSubmit();
      await until(()=>document.querySelector(".ns-feedback .loading-note")===null&&document.querySelector(".ns-cut"));
      const start=performance.now();
      void document.querySelector(".ns-feedback").scrollHeight;
      cost.push(performance.now()-start);
      if(i%10===9)log("big-"+(i+1)+"-layout-max="+Math.round(Math.max(...cost)));
      await sleep(100);
    }
    block();
    const busy=performance.now();while(performance.now()-busy<150);
    await sleep(300);
    // Zero here means the counter cannot see blocks and proves nothing above.
    log("longtask-selfcheck="+block());
    await sleep(3000);
    log("leave");
    state.view="welcome";render();
    await sleep(5000);
    log("done");
  }catch(e){log("failed "+String(e)+" "+e.stack)}
})();
