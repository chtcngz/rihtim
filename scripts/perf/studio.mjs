// Windows: node scripts/perf/studio.mjs from the repository root with Go on PATH.
// Close Rıhtım first. Uses a disposable WebView profile and a loopback-only Traefik.
import { execFileSync, spawn } from "node:child_process";
import { mkdtempSync, readFileSync, writeFileSync, rmSync, existsSync, mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import assert from "node:assert/strict";

const tmp = mkdtempSync(join(tmpdir(), "rihtim-studio-"));
const exe = join(tmp,"studio-test.exe");
const project = "studio-" + Date.now();
const soak = process.argv.includes("--soak");
const run = (name, ...args) => execFileSync(name, args, {encoding:"utf8", windowsHide:true, timeout:20000}).trim();
const docker = (...args) => run("docker", ...args);
let id, other, app;
async function waitFor(fn, how) {
  for (let i = 0; i < 80; i++) {
    const result = await fn();
    if (result) return result;
    await sleep(250);
  }
  throw Error("Timeout: " + how);
}
function resources() {
  const cmd = '$all=Get-CimInstance Win32_Process; $ids=@('+app.pid+'); do {$n=$ids.Count; $ids=@($ids+($all|Where-Object {$ids -contains $_.ParentProcessId}|ForEach-Object ProcessId)|Select-Object -Unique)} while($ids.Count -ne $n); $p=Get-Process -Id $ids -ErrorAction SilentlyContinue; @{cpu=($p|Measure-Object CPU -Sum).Sum;mb=($p|Measure-Object WorkingSet64 -Sum).Sum/1MB}|ConvertTo-Json';
  return JSON.parse(run("pwsh", "-NoProfile", "-Command", cmd));
}
try {
  // Only the test build includes this driver. Use the normal WebView2 and Wails
  // bridge without enabling a remote debugging endpoint or changing the repo.
  const source = join(process.cwd(),"cmd/rihtim-desktop/main.go");
  const driver = async () => {
    const bench = window.go.main.StudioBench;
    const wait = async fn => {
      for (let i=0;i<120;i++) {
        if (await fn()) return;
        await new Promise(done=>setTimeout(done,250));
      }
      throw Error("WebView timeout "+document.querySelector("[data-status]")?.textContent);
    };
    try {
      await wait(()=>state.workspace?.project===benchProject);
      state.view = "service"; state.selected = state.services.find(s => s.gateway).name; render();
      await wait(()=>document.querySelector("[data-studio-open]"));
      let calls = 0;
      const read = api().TraefikTraffic;
      api().TraefikTraffic = (...args) => { calls++; return read(...args); };
      await bench.Report("ready");
      await wait(()=>bench.Start());
      if (calls) throw Error("polling before opening");
      document.querySelector("[data-studio-open]").click();
      const panel=document.querySelector("#traffic-studio");
      const find=s=>panel.querySelector(s);
      await wait(()=>find("[data-status]").textContent.includes("·"));
      find("[data-save]").click();
      const key=studioHistoryKey((await api().ActiveDockerContext()).id,state.workspace.root,state.workspace.project);
      const sample=()=>studioReadHistory(key).rows.filter(r=>r.RequestPath.includes("/on/"));
      await bench.Report("opened");
      await wait(()=>sample().length>=4000);
      const paths=sample().map(r=>[r.RequestPath,r.DownstreamStatus]);
      if (JSON.stringify(studioReadHistory(key)).includes("MASKME")) throw Error("query leaked");
      find("[data-map]").click();
      if (panel.querySelectorAll(".studio-route").length!==3) throw Error("unexpected map");
      await bench.Report(JSON.stringify(paths));
      await wait(()=>studioReadHistory(key).rows.filter(r=>r.RequestPath.includes("/extra/")).length>=1600);
      const rows=studioReadHistory(key).rows;
      if (rows.length!==5000 || new Set(rows.map(r=>r.LogID)).size!==5000 ||
          rows.some(r=>r.RequestPath.includes("/other/"))) throw Error("history bound or isolation");
      if(benchSoak){
        await bench.Report("soak");
        for(let i=0;i<240 && !await bench.Finished();i++)await new Promise(done=>setTimeout(done,1000));
        await wait(()=>studioReadHistory(key).rows.some(r=>r.RequestPath.endsWith("/run5/7999")));
        const last=studioReadHistory(key).rows;
        if(last.length!==5000 || new Set(last.map(r=>r.RequestPath)).size!==5000 ||
          !last.every(r=>r.RequestPath.includes("/run5/")))throw Error("retention after rotation");
      }
      find("[data-tools]").click();
      const tools=s=>document.querySelector("#studio-tools "+s);
      await wait(()=>tools("[data-add]"));
      tools("[data-add]").click();
      tools("[name=Name]").value="preview";
      tools("[name=Path]").value="/preview";
      tools("[data-preview]").click();
      await wait(()=>tools("[data-yaml]")?.textContent.includes("studio-preview"));
      tools("[data-tab=client]").click();
      tools("[data-path]").value="/ok/collection?token=MASKME";
      tools("[data-collect]").click();
      if(tools("[data-item]").textContent.includes("MASKME"))throw Error("query saved in collection");
      tools("[data-item]").click();
      const ctx={Root:state.workspace.root,Project:state.workspace.project,Context:(await api().ActiveDockerContext()).id};
      const reply=await api().StudioSend(ctx,{Method:"GET",Path:tools("[data-path]").value});
      if (reply.Status!==200 || reply.Body!=="OK")throw Error("request builder failed");
      tools("[data-close]").click();
      // The route added above was not applied: the window asks before it is lost.
      await wait(()=>tools("[data-cf=yes]"));
      tools("[data-cf=yes]").click();
      await wait(()=>!document.getElementById("studio-tools"));
      find("[data-close]").click();
      const count=calls;
      await new Promise(done=>setTimeout(done,3000));
      if (count!==calls || !count) throw Error("unexpected polling after close");
      await bench.Report("done "+count);
    } catch(e) { await bench.Report("error "+e); }
  };
  const js="const benchProject="+JSON.stringify(project)+",benchSoak="+soak+";("+driver.toString()+")()";
  const main=readFileSync(source,"utf8")
    .replace("import (",'import (\n "context"\n "os"\n "github.com/wailsapp/wails/v2/pkg/runtime"\n')
    .replace("[]any{app}", "[]any{app, &StudioBench{}}")
    .replace("rihtim-desktop-7a3d91c2",project)
    .replace("OnStartup:", "OnDomReady: func(ctx context.Context){runtime.WindowExecJS(ctx,"+JSON.stringify(js)+")},\n OnStartup:");
  const overlay=join(tmp,"overlay.json"), replacement=join(tmp,"main.go");
  writeFileSync(replacement,main+
    '\nfunc (*StudioBench) Finished() bool { _,err:=os.Stat("finished"); return err==nil }\n'+
    '\ntype StudioBench struct{}\nfunc (*StudioBench) Start() bool { _,err:=os.Stat("begin"); return err==nil }\n'+
    'func (*StudioBench) Report(s string) error { return os.WriteFile("report",[]byte(s),0600) }\n');
  writeFileSync(overlay,JSON.stringify({Replace:{[source]:replacement}}));
  execFileSync("go",["build","-overlay",overlay,"-tags","desktop,production","-ldflags","-H windowsgui","-o",exe,"./cmd/rihtim-desktop"],{windowsHide:true,timeout:180000});
  const rules=join(tmp,"rules");
  mkdirSync(rules);
  writeFileSync(join(rules,"routes.yml"),JSON.stringify({http:{
    routers:{ok:{rule:"PathPrefix(`/ok/`)",service:"ping@internal"},
      bad:{rule:"PathPrefix(`/bad/`)",service:"unavailable"}},
    services:{unavailable:{loadBalancer:{servers:[{url:"http://127.0.0.1:1"}]}}}
  }}));
  const gateway = name => docker("run","--rm","-d","--pull=never","-p","127.0.0.1::80",
    "--log-driver=json-file","--log-opt","max-size=8m","--log-opt","max-file=3",
    "--label","com.docker.compose.project="+name,"--label","com.docker.compose.service=gateway",
    "-v",rules+":/rules:ro","traefik:v3.6","--entrypoints.web.address=:80","--accesslog.format=json",
    "--providers.file.filename=/rules/routes.yml","--ping.manualrouting=true","--accesslog.addinternals=true");
  id=gateway(project);
  other=gateway(project+"-other");
  const address = docker("port",id,"80/tcp");
  assert.match(address,/^127\.0\.0\.1:\d+$/);
  writeFileSync(join(tmp,"rihtim.yaml"), "project: "+project+"\ngateway: {kind: traefik, port: "+address.split(":")[1]+"}\nservices:\n  api: {image: example, port: 8080}\n");
  app = spawn(exe,[],{cwd:tmp,windowsHide:true,env:{...process.env,RIHTIM_HOME:tmp,APPDATA:join(tmp,"profile"),USERPROFILE:tmp},
    stdio:["ignore","ignore","inherit"]});
  const report=()=> {
    if (app.exitCode!=null) throw Error("Desktop exited "+app.exitCode);
    const path=join(tmp,"report"), s=existsSync(path)?readFileSync(path,"utf8"):"";
    if (s.startsWith("error")) throw Error(s);
    return s;
  };
  await waitFor(()=>report()==="ready","workspace");
  const route = i => i%100<80 ? ["ok",200] : i%100<95 ? ["missing",404] : ["bad",502];
  async function load(tag,bursts=100) {
    const before=resources(), latencies=[];
    const start=performance.now();
    for (let burst=0;burst<bursts;burst++) {
      await Promise.all(Array.from({length:40},async(_,i)=>{
        const t=performance.now();
        const n=burst*40+i, [prefix,status]=route(n);
        const res=await fetch("http://"+address+"/"+prefix+"/"+tag+"/"+n+"?token=MASKME");
        assert.equal(res.status,status);
        await res.text();
        latencies.push(performance.now()-t);
      }));
      await sleep(Math.max(0,start+100*(burst+1)-performance.now()));
    }
    const elapsed=performance.now()-start, after=resources();
    latencies.sort((a,b)=>a-b);
    console.log(tag,{count:latencies.length,elapsedMs:elapsed,p95ms:latencies[Math.ceil(latencies.length*.95)-1],cpuSeconds:after.cpu-before.cpu,workingSetMB:after.mb});
  }
  await load("off");
  writeFileSync(join(tmp,"begin"),"");
  await waitFor(()=>report()==="opened","Studio");
  await load("on");
  await waitFor(()=>report().endsWith("]"),"history");
  const paths=JSON.parse(report());
  assert.equal(paths.length,4000);
  const observed=new Map(paths);
  for(let i=0;i<4000;i++) {
    const [prefix,status]=route(i);
    assert.equal(observed.get("/"+prefix+"/on/"+i),status);
  }
  const otherAddress=docker("port",other,"80/tcp");
  assert.match(otherAddress,/^127\.0\.0\.1:\d+$/);
  assert.equal(await (await fetch("http://"+otherAddress+"/ok/other/1")).text(),"OK");
  await load("extra",40);
  if(soak){
    await waitFor(()=>report()==="soak","soak start");
    for(let i=0;i<6;i++)await load("run"+i,200);
    writeFileSync(join(tmp,"finished"),"");
  }
  await waitFor(()=>report().startsWith("done "),"history cap and stop");
  console.log("WebView2 verified 4,000 paths and statuses, map, isolation, 5,000 row cap and shutdown. Polls:",report().slice(5));
} finally {

  if (app?.pid && app.exitCode===null) {
    app.kill();
    await sleep(1500);
  }
  const ids=[id,other].filter(v=>v && /^[a-f0-9]{64}$/.test(v));
  if (ids.length) docker("rm","-f",...ids);
  rmSync(tmp,{recursive:true,force:true,maxRetries:8,retryDelay:300});
}
