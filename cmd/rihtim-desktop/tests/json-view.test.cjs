// Run with node --test cmd/rihtim-desktop/tests/json-view.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");
const { I18N_TR } = require("../frontend/i18n-tr.js");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const read = (f) => readFileSync(join(__dirname, "../frontend", f), "utf8").replace(/\r\n/g, "\n");
const view = read("json-view.js"), dialog = read("jsondialog.js"), app = read("app.js");
const plain = (v) => JSON.parse(JSON.stringify(v));

const context = vm.createContext({ document: { addEventListener() {} } });
vm.runInContext(view + "\n" + dialog + "\n" + app.slice(app.indexOf("const LOG_TIME"), app.indexOf("\n}\n", app.indexOf("function parseLines(")) + 3)
  + "\nObject.assign(this, { parseLines, jsonLogLine, jsonLogParts });", context);

test("every text of the JSON view has its Turkish", () => {
  const texts = view.split("\n").filter((l) => l.includes("say(")).flatMap((l) => [...l.matchAll(/"((?:[A-Z]|… |\{0\} )[^"]*)"/g)].map((m) => m[1]));
  assert.ok(texts.length >= 15);
  assert.deepEqual(texts.filter((s) => !(s in I18N_TR)), []);
});

test("JSON is formatted with its numbers as they were written", () => {
  assert.equal(context.JsonView.pretty('{"id":9007199254740993,"l":[1.50]}'),
    '{\n  "id": 9007199254740993,\n  "l": [\n    1.50\n  ]\n}');
});

test("a JSON log line is colored, its level and message as in every log, and loses no character", () => {
  for (const text of ['{"level":"warn","msg":"re\\"try","n":3,"ok":true,"o":{"a":null}}', '{"level":"info","ts":1796921769.4,"msg":"started","port":80}', '  {"event":"x"} ']) {
    const [line] = context.parseLines([text], "");
    assert.ok(context.jsonLogLine(line.text));
    const parts = plain(context.jsonLogParts(line));
    assert.equal(parts.map(([, s]) => s).join(""), line.text);
    const of = (cls) => parts.filter(([c]) => c === cls).map(([, s]) => s);
    if (text.includes("warn")) {
      assert.deepEqual([of("level"), of("msg")], [["warn"], ['re\\"try']]);
      assert.deepEqual(of("jnum"), ["3"]);
      assert.deepEqual(of("jword"), ["true", "null"]);
      assert.ok(of("jkey").includes('"n"'));
    }
  }
  for (const text of ["plain", "INFO {a}: b", '{"cut":"of']) assert.equal(context.jsonLogLine(text), false, text);
});

test("JSON in the window: in place of a pre, and over an open dialog", { skip: !hasBrowser }, async (t) => {
  const page = `<!DOCTYPE html><html data-theme="dark"><meta charset="utf-8"><style>${read("json-view.css")}${read("style.css")}</style>
    <div class="log"><div id="rows"><div class="line">a</div><div class="line"><button class="l-json"></button>{"a":[1,2]}</div></div></div><pre id="out"></pre><script>
    const esc=s=>String(s).replaceAll("<","&lt;"), copied=[], api=()=>({CopyText:async x=>{copied.push(x);}});
    const __=(s,...a)=>s.replace(/\\{(\\d)\\}/g,(m,i)=>a[i]);
    ${view}
    ${dialog}
    const expect=(ok,what)=>{if(!ok)throw Error(what);}, $=q=>document.querySelector(q);
    (async()=>{
      const pre=$("#out");
      expect(jsonInto(pre,'{"a":{"b":1}}')&&getComputedStyle(pre).display==="none"&&$("#out + .jv .jv-row"),"a tree in the pre's place");
      $("#out + .jv .jv-copy-all").click();
      expect(copied[0]==='{\\n  "a": {\\n    "b": 1\\n  }\\n}',"copied through the app: "+copied[0]);
      expect(!jsonInto(pre,"plain")&&pre.textContent==="plain"&&getComputedStyle(pre).display!=="none"&&!$("#out + .jv"),"text again");
      let escaped=0;document.addEventListener("keydown",()=>escaped++);
      $("#rows").lines=[{text:"a"},{text:'{"a":[1,2]}',src:"api"}];
      $(".l-json").click();
      const d=$("dialog.json-dialog");
      expect(d.open&&d.querySelector("h2").textContent==="api"&&d.querySelectorAll(".jv-row").length===6,"the line opens");
      d.querySelector(".jv-body").dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true,cancelable:true}));
      await new Promise(r=>setTimeout(r,30));
      expect(!$("dialog.json-dialog")&&!escaped,"Escape closes it alone");
      return "ok";
    })().catch(e=>String(e.stack||e)).then(body=>fetch("/",{method:"POST",body}));
  </script>`;
  assert.equal(await runPage(t, page), "ok");
});

test("requests and answers of the Traefik tools and the API explorer are trees, their bodies sent as written", { skip: !hasBrowser }, async (t) => {
  const page = `<!DOCTYPE html><html data-theme="dark"><meta charset="utf-8"><style>${read("json-view.css")}${read("style.css")}</style><body><script>
    const body='{"id":9007199254740993,"o":{"a":[1]}}', sent=[];
    const esc=s=>String(s).replaceAll("&","&amp;").replaceAll("<","&lt;"), __=(s,...a)=>s.replace(/\\{(\\d)\\}/g,(m,i)=>a[i]);
    const studioHistoryKey=()=>"k", askConfirm=async()=>true, svc=()=>null, state={workspace:{gatewayUrl:"http://localhost/"}};
    const codeEditor=({text=""})=>"<div class='code-editor'><textarea>"+esc(text)+"</textarea></div>", codeRefresh=()=>{};
    const api=()=>({
      StudioManagement:async()=>({Store:{Current:{Rules:[{Mode:"inspect"}]}}}),
      StudioCaptures:async()=>JSON.stringify([{at:1,method:"GET",path:"/x",status:200,body},{at:2,method:"GET",path:"/y",status:204,body:"text"}]),
      StudioSend:async(s,call)=>{sent.push(call);return {Status:200,ContentType:"application/json",DurationMS:1,Body:sent.length>1?"plain":body};},
      LabCall:async(d,call)=>{sent.push(call);return {Status:201,Body:body};}});
    ${view}
    ${dialog}
    ${read("studio-tools.js")}
    ${read("lab.js")}
    const expect=(ok,what)=>{if(!ok)throw Error(what);}, wait=()=>new Promise(r=>setTimeout(r,60)), $=q=>document.querySelector(q);
    (async()=>{
      openStudioTools({open:false},{Context:"c",Project:"p"},"captures",null,()=>{});
      await wait();
      const [first,second]=document.querySelectorAll("#studio-tools details");
      expect(!$("#studio-tools .jv"),"nothing is drawn before it is opened");
      first.open=second.open=true;
      await wait();
      expect(first.querySelectorAll(".jv").length===2&&second.querySelectorAll(".jv").length===1,"the event, and a body that is JSON");
      expect(first.textContent.includes("9007199254740993"),"numbers as they were written");
      first.querySelector("[data-edit]").click();
      await wait();
      $("#studio-tools [data-send]").click();
      await wait();
      expect(sent[0].Body===body,"the captured body is sent: "+sent[0].Body);
      expect($("#studio-tools [data-output] + .jv")&&$("#studio-tools [data-status-line]").textContent.startsWith("HTTP 200"),"the answer is a tree under its status");
      $("#studio-tools [data-send]").click();
      await wait();
      expect(!$("#studio-tools [data-output] + .jv")&&$("#studio-tools [data-output]").textContent.endsWith("plain"),"text stays text");
      $("#studio-tools").close();
      const panel=document.createElement("div"), find=q=>panel.querySelector(q);
      document.body.append(panel);
      labApiView({panel,find,run:f=>f(),say(){},live:()=>true,target:()=>({Port:80}),port:document.createElement("select"),draw(){}});
      find("[data-method]").value="POST";
      find("[data-method]").onchange();
      find("[data-bodybox] textarea").value=body;
      find("[data-send]").click();
      await wait();
      expect(sent[2].Body===body,"the explorer sends the body: "+JSON.stringify(sent[2]));
      expect(find("pre.lab-code + .jv")&&find(".jv").textContent.includes("9007199254740993"),"the explorer's answer is a tree");
      return "ok";
    })().catch(e=>String(e.stack||e)).then(body=>fetch("/",{method:"POST",body}));
  </script>`;
  assert.equal(await runPage(t, page), "ok");
});

test("a log's rows: always those of its lines, the ones that stay are kept", { skip: !hasBrowser }, async (t) => {
  const put = app.slice(app.indexOf("function putRows("), app.indexOf("\n}\n", app.indexOf("function putRows(")) + 3);
  const page = `<!DOCTYPE html><meta charset="utf-8"><div id="rows"></div><script>
    ${put}
    const expect=(ok,what)=>{if(!ok)throw Error(what);}, rows=document.querySelector("#rows");
    (async()=>{
      // Lines that read alike too: they are told apart.
      const all=Array.from({length:40},(_,i)=>({text:i%7?"line "+i:"same"}));
      let mark="";
      const html=l=>"<p>"+l.text+mark+"</p>";
      const show=(from,to,what)=>{
        const lines=all.slice(from,to), before=new Map([...rows.children].map((p,i)=>[rows.lines[i],p]));
        putRows(rows,lines,html);
        expect(rows.innerHTML===lines.map(html).join("")&&rows.lines===lines,what);
        return lines.filter((l,i)=>before.get(l)===rows.children[i]).length;
      };
      show(5,15,"first");
      expect(show(8,18,"down")===7,"rows kept on the way down");
      expect(show(3,13,"up")===5,"rows kept on the way up");
      expect(show(0,20,"grown on both sides")===10,"rows kept in the middle");
      expect(show(4,9,"shrunk")===5,"rows kept of a smaller view");
      show(30,40,"a jump");
      show(0,0,"none");
      show(0,10,"from none");
      mark="!";
      expect(show(0,10,"changed")===0,"changed rows are new");
      all.splice(3,2);
      show(0,10,"lines dropped from the middle");
      all[6]={text:"late"};
      show(1,11,"a line replaced");
      return "ok";
    })().catch(e=>String(e.stack||e)).then(body=>fetch("/",{method:"POST",body}));
  </script>`;
  assert.equal(await runPage(t, page), "ok");
});
