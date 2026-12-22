const test=require("node:test");
const assert=require("node:assert/strict");
const {readFileSync}=require("node:fs");
const vm=require("node:vm");
const http=require("node:http");
const {once}=require("node:events");

const ctx=vm.createContext({__:s=>s,esc:s=>String(s).replaceAll("<","&lt;"),studioTime:n=>n+" ms"});
vm.runInContext(readFileSync(require.resolve("../frontend/studio-tools.js"),"utf8"),ctx);

test("Studio renders escaped rules, trace parents and strips query and headers from collections",()=>{
  const r={Method:"GET",Host:"api.localhost",Path:"/users?key=secret",Body:"</textarea>",Headers:{Authorization:"secret"}};
  assert.deepEqual({...ctx.studioCollectionItem(r)},{Method:"GET",Host:"api.localhost",Path:"/users"});
  assert.doesNotMatch(ctx.studioRuleForm(r,{},0),/<\/textarea><\/textarea>/);
  const spans=[{TraceID:"t",SpanID:"parent",OperationName:"<read>",Service:"gateway",StartTime:10,Duration:100},
    {TraceID:"t",SpanID:"child",Service:"api",StartTime:20,Duration:50,References:[{RefType:"CHILD_OF",SpanID:"parent"}]}];
  const html=ctx.studioSpanList(spans);
  assert.match(html,/child ← parent/);
  assert.match(html,/&lt;read>/);
  assert.match(html,/width:50%/);
});

const {serve,records,cleanBody}=require("../../../internal/generate/studio-agent.cjs");
test("Studio only records bounded JSON and masks nested secrets",()=>{
  assert.equal(cleanBody([Buffer.from("secret")],"text/plain",false),null);
  assert.equal(cleanBody([Buffer.from("{}")],"application/json",true),null);
  assert.equal(cleanBody([Buffer.from('{"a":{"password":"SECRET"}}')],"application/json",false),'{"a":{"password":"[redacted]"}}');
});

test("agent forwards the real payload, redacts both sides, expires and stops injecting faults",async t=>{
  async function server(handler) {
    const s=http.createServer(handler).listen(0,"127.0.0.1");
    t.after(()=>s.close());
    await once(s,"listening");
    return "http://127.0.0.1:"+s.address().port;
  }
  const upstream=await server((req,res)=>{res.setHeader("Content-Type","application/json");req.pipe(res);});
  const route={Rule:{Name:"test",Mode:"inspect",Status:503,Percent:100,Delay:30,Body:"fault"},Upstream:upstream,Expires:Date.now()/1000+60};
  const agent=await server((req,res)=>serve(route,req,res));
  const body='{"token":"SECRET","ok":true}';
  const response=await fetch(agent+"/test?key=SECRET",{method:"POST",body,headers:{"content-type":"application/json",authorization:"SECRET"}});
  assert.equal(await response.text(),body);
  assert.equal(records.length,1);
  assert.doesNotMatch(JSON.stringify(records),/SECRET/);
  assert.equal(records[0].path,"/test");
  assert.equal(records[0].response,records[0].body);
  route.Rule.Mode="chaos";
  const start=performance.now();
  assert.equal((await fetch(agent)).status,503);
  assert.ok(performance.now()-start>=25);
  route.Expires=0;
  assert.equal((await fetch(agent)).status,200);
  route.Rule.Mode="mock";
  assert.equal((await fetch(agent)).status,410);
});
