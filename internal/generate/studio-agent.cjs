"use strict";
// Private Compose service. Only the gateway-facing ports are on the workspace
// network. The inspection endpoint is available to docker exec on loopback.
const http = require("node:http");
const net = require("node:net");
const { Transform } = require("node:stream");
const records = [];
const limit = 16384;

function cleanBody(chunks, type, overflow) {
  if (overflow || !/json/i.test(type || "")) return null;
  try {
    const data = JSON.parse(Buffer.concat(chunks).toString("utf8"), (k,v) =>
      /password|secret|token|auth|cookie|credential|api[-_]?key|private[-_]?key|session|cardnumber/i.test(k) ? "[redacted]" : v);
    return JSON.stringify(data).slice(0,limit);
  } catch { return null; }
}

function tap(type, done) {
  let size=0;
  const chunks=[];
  return new Transform({
    transform(buf,enc,cb) {
      size+=buf.length;
      if (size<=limit) chunks.push(buf);
      cb(null,buf);
    },
    flush(cb) {done(cleanBody(chunks,type,size>limit)); cb();}
  });
}

function select(headers) {
  return Object.fromEntries(["content-type","content-length","accept","traceparent","x-request-id"]
    .filter(k=>headers[k]).map(k=>[k,String(headers[k]).slice(0,256)]));
}

function forward(headers) {
  const copy={...headers};
  for(const key of ["connection","keep-alive","proxy-authorization","proxy-authenticate","upgrade","transfer-encoding","te","trailer",
      ...(headers.connection || "").toLowerCase().split(",").map(k=>k.trim())]) delete copy[key];
  return copy;
}

// The switch stops the service's container while it runs on the developer's machine: the request
// goes there then. Asked at most once a second for each address.
const seen=new Map();
function runsAt(url) {
  if(!url) return Promise.resolve(false);
  const last=seen.get(url);
  if(last && Date.now()-last.at<1000) return last.up;
  const {hostname,port}=new URL(url);
  const up=new Promise(done=>{
    const s=net.connect({host:hostname,port:Number(port)});
    const end=ok=>{s.destroy(); done(ok);};
    s.setTimeout(1000,()=>end(false));
    s.on("connect",()=>end(true)).on("error",()=>end(false));
  });
  seen.set(url,{at:Date.now(),up});
  return up;
}

function serve({Rule:r,Upstream,Local,Expires},req,res) {
  const active=Date.now()<Expires*1000;
  const fail=active && r.Mode==="chaos" && Math.random()*100<r.Percent;
  async function handle() {
    if(res.destroyed) return;
    if(r.Mode==="mock" || fail) {
      req.resume();
      res.writeHead(active?r.Status:410,{"Content-Type":"application/json","Cache-Control":"no-store"});
      return res.end(active?r.Body:'{"error":"mock expired"}');
    }
    const target=await runsAt(Local)?Local:Upstream;
    if(res.destroyed) return;
    const inspect=active && r.Mode==="inspect";
    const headers=forward(req.headers);
    if(inspect) delete headers["accept-encoding"];
    const event={at:new Date().toISOString(),route:r.Name,method:req.method,path:req.url.split("?")[0].slice(0,2048),
      headers:select(req.headers),body:null,response:null};
    const upstream=http.request(target,{method:req.method,path:req.url,headers,timeout:60000},reply=>{
      res.writeHead(reply.statusCode,forward(reply.headers));
      reply.on("error",()=>res.destroy());
      if(!inspect) return reply.pipe(res);
      event.status=reply.statusCode;
      event.responseHeaders=select(reply.headers);
      reply.pipe(tap(reply.headers["content-type"],body=>{
        event.response=body;
        records.unshift(event);
        records.length=Math.min(records.length,50);
      })).pipe(res);
    });
    upstream.on("timeout",()=>upstream.destroy());
    upstream.on("error",()=>{if(!res.headersSent) res.writeHead(502); res.end();});
    res.on("close",()=>{if(!res.writableEnded) upstream.destroy();});
    req.on("error",()=>upstream.destroy());
    if(inspect) req.pipe(tap(req.headers["content-type"],body=>event.body=body)).pipe(upstream);
    else req.pipe(upstream);
  }
  if(active && r.Mode==="chaos" && r.Delay) setTimeout(handle,r.Delay);
  else handle();
}

if (require.main===module) {
  const routes=require("./rules.json");
  for(const route of routes) http.createServer((req,res)=>serve(route,req,res)).listen(route.Port);
  http.createServer((req,res)=>{
    if(req.method==="DELETE") records.length=0;
    res.end(JSON.stringify(records));
  }).listen(8099,"127.0.0.1");
  setInterval(()=>{
    const cutoff=Date.now()-300000;
    while(records.length && Date.parse(records.at(-1).at)<cutoff) records.pop();
  },10000).unref();
}
module.exports={serve,runsAt,cleanBody,records};
