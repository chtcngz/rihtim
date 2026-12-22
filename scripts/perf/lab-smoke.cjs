// node scripts/perf/lab-smoke.cjs <Edge or Chrome executable>
const {mkdtempSync,readFileSync,writeFileSync,rmSync} = require("node:fs");
const {join} = require("node:path");
const {tmpdir} = require("node:os");
const {pathToFileURL} = require("node:url");
const {spawnSync} = require("node:child_process");
const assert = require("node:assert/strict");

async function smoke() {
  const q = selector => document.querySelector(selector);
  const click = async selector => { q(selector).click(); await new Promise(r=>setTimeout(r,10)); };
  try {
    await renderLab(q("main"));
    if (!q("[data-node]")) throw Error("map");
    await click('[data-labtab="1"]');
    if (!q("tbody").textContent.includes("DB")) throw Error("inspector");
    await click('[data-labtab="2"]');
    await click("[data-discover]");
    await click("[data-ops] button");
    await click("[data-send]");
    if (q("pre").textContent!=="<sample>" || !q("[data-status]").textContent.includes("HTTP 200") || q("sample")) throw Error("API response");
    await click('[data-labtab="3"]');
    // Each control reaches the fault it names.
    q("[data-cut]").click();
    if (!q("[data-delay]").disabled || !q("[data-kib]").disabled || q("[data-start]").disabled) throw Error("cut off");
    q("[data-slow]").click();
    q("[data-delay]").value="0";q("[data-form]").oninput();
    if (!q("[data-start]").disabled) throw Error("a test without a fault");
    q("[data-seconds]").value="7";q("[data-delay]").value="11";q("[data-kib]").value="13";q("[data-form]").oninput();
    await click("[data-start]");
    if (JSON.stringify([started.Seconds,started.DelayMS,started.KiB,started.Disconnect])!=="[7,11,13,false]") throw Error("fault "+JSON.stringify(started));
    if (!q("[data-session]").textContent.includes("127.0.0.1:42")) throw Error("proxy");
    // Coming back to a test under way: its own settings, and none when they are not known.
    session=await api().LabStart(0,started);
    await click('[data-labtab="1"]');await click('[data-labtab="3"]');
    if (q("[data-delay]").value!=="11" || q(".lab-line").hidden || !q("[data-idle]").hidden) throw Error("settings of the running test");
    LAB.test=null;await click('[data-labtab="1"]');await click('[data-labtab="3"]');
    if (!q(".lab-line").hidden || !q("[data-stop]")) throw Error("settings made up for a running test");
    session={};
    await click("[data-session] button");
    if (q(".lab-line").hidden || q("[data-idle]").hidden || q("[data-form]").inert) throw Error("form after a test");
    await click('[data-labtab="4"]');
    await click("[data-create]");
    await click("summary");
    await click("[data-recover]");
    if (!q(".lab-message").textContent.includes("test-result")) throw Error("restore");
    // The safety snapshot is still named once the view has loaded again after an in-place restore.
    const confirm=q("[data-confirm]");
    confirm.value="wrong";confirm.oninput();
    if (!q("[data-replace]").disabled) throw Error("in-place guard");
    confirm.value="test";confirm.oninput();
    await click("[data-replace]");
    await new Promise(r=>setTimeout(r,50));
    if (!q(".lab-message").textContent.includes("safety-id") || q(".lab-message").hidden) throw Error("in-place result");
    if (q('[role=tab][aria-selected=true]').dataset.labtab!=="4") throw Error("tab lost on refresh");
    // A long operation ends while another tab is open: told there, and that tab is usable again.
    let end;capture=new Promise(r=>end=r);
    await click("[data-create]");
    await click('[data-labtab="1"]');
    if (!q("section").inert || !q(".lab-message .spinner")) throw Error("running operation not shown");
    end();await new Promise(r=>setTimeout(r,50));
    if (q("section").inert || !q(".lab-message").textContent.includes("Kayıt alındı")) throw Error("result of an operation lost");
    // And while another screen is: as a toast. An error is told as one.
    await click('[data-labtab="4"]');
    capture=new Promise((_,no)=>end=no);
    await click("[data-create]");
    state.view="docker";end("Error: snapshot already in progress");await new Promise(r=>setTimeout(r,50));
    // Long names stay inside a narrow window, and none squeezes its neighbour away.
    state.view="tools";long=true;LAB.service=LONG;
    const fits=where=>{
      const el=q(".lab-panel");
      if (el.scrollWidth>el.clientWidth) throw Error("overflow: "+where+" "+el.scrollWidth+">"+el.clientWidth);
    };
    for (let i=0;i<5;i++) {
      LAB.tab=i;await renderLab(q("main"));await new Promise(r=>setTimeout(r,10));
      if (i===2) {
        await click("[data-discover]");
        if (q(".lab-op small").clientWidth<60) throw Error("endpoint summary squeezed");
        await click(".lab-op");
      }
      if (i===3) await click("[data-start]");
      if (i===4) for (const d of document.querySelectorAll("details")) d.open=true;
      fits("tab "+i);
    }
    if (toasts.length!==1 || toasts[0][2]!=="error" || !toasts[0][1].includes("sürüyor")) throw Error("toast "+JSON.stringify(toasts));
    document.title="smoke-passed";
  } catch(e) {document.title="failed "+e;}
}

const folder=mkdtempSync(join(tmpdir(),"rihtim-smoke-"));
try {
  const script=readFileSync(join(__dirname,"../../cmd/rihtim-desktop/frontend/lab.js"),"utf8");
  const css=readFileSync(join(__dirname,"../../cmd/rihtim-desktop/frontend/style.css"),"utf8");
  const html=join(folder,"test.html");
  writeFileSync(html,`<title>waiting</title><style>${css}</style><main style="width:560px;height:600px;display:flex;flex-direction:column"></main><script>
  const LANG="tr", state={view:"tools",workspace:{root:"root"},services:[]}, TL={tool:"lab"};
  const toasts=[],toast=(...a)=>toasts.push(a);let capture,started,session={},long=false;const LONG="settlement-orchestrator-"+"service-with-a-long-name-".repeat(4);const esc=String,__=String,askConfirm=async()=>true;
  const api=()=>({
    LabInspect:()=>long?({Project:LONG,Root:"root",Services:[{Name:LONG,Ports:[80],ContainerPorts:[80],Links:[{Target:"unknown-"+LONG,Source:"env: "+"LONG_NAME_".repeat(12)}],Env:[{Key:"LONG_KEY_".repeat(14),IDE:"empty",Docker:"absent",Comparison:"one side only",Warning:"empty host"}]}]}):({Project:"test",Root:"root",Services:[{Name:"one",Ports:[80],Links:[{Target:"two",Source:"depends_on"}],Env:[{Key:"DB",IDE:"empty",Docker:"absent",Comparison:"one side only"}]},{Name:"two",Links:[],Env:[],Ports:[]}]}),
    LabDiscover:()=>long?({Path:"/openapi.json",Operations:[{Method:"OPTIONS",Path:"/api/"+"organizations/{organizationIdentifier}/".repeat(5),Summary:"Long summary text ".repeat(9)}]}):({Path:"/openapi.json",Operations:[{Method:"GET",Path:"/one",Summary:"demo"}]}),
    LabCall:(t,r)=>({Status:r.Path==="/one"&&t.Port===80?200:400,Body:"<sample>"}),
    LabSession:()=>session, LabStart:(_,f)=>(started=f,long)?({Address:"127.0.0.1:42",Service:LONG,Source:LONG,File:"C:/"+"folder-".repeat(30),Target:"127.0.0.1:80",Until:new Date(Date.now()+30000).toISOString()}):({Address:"127.0.0.1:42",Target:"127.0.0.1:80",Until:new Date(Date.now()+30000).toISOString()}), LabStop:()=>{},
    LabSnapshots:()=>[{ID:"abc",Created:new Date(),Files:{"workspace/a":"sum",["workspace/"+(long?LONG:"b")]:"sum"},Volumes:long?[LONG]:[]}],LabCapture:()=>capture,LabInPlace:()=>"safety-id",LabRestore:()=>"test-result"
  });
  ${script}
  (${smoke.toString()})();
  </script>`);
  const result=spawnSync(process.argv[2],["--headless","--disable-gpu","--no-first-run","--disable-background-networking","--user-data-dir="+join(folder,"profile"),"--virtual-time-budget=2000","--dump-dom",pathToFileURL(html).href],{encoding:"utf8",windowsHide:true,timeout:30000});
  if (result.error) throw result.error;
  assert.equal(result.stdout.match(/<title>(.*?)<\/title>/)?.[1],"smoke-passed");
  console.log("All five workspace tool panels passed with stub bindings");
}finally{rmSync(folder,{recursive:true,force:true,maxRetries:5});}
