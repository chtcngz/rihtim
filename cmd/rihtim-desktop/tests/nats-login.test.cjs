// Run with node --test cmd/rihtim-desktop/tests/nats-login.test.cjs
// NATS Studio connects by itself, with the address and login the backend finds, and asks only where that
// does not work or several servers run.
// Needs a Chromium browser (NATS_BROWSER), like nats-ui.test.cjs.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const load = name => fs.readFileSync(path.join(__dirname, "../frontend", name), "utf8");

test("NATS Studio uses the login found in the workspace", {skip: !hasBrowser}, async t => {
  const page = `<!DOCTYPE html><meta charset="utf-8"><style>${load("style.css")}</style><main id="main"></main><script>
    const state = {view:"nats"}, $ = q => document.querySelector(q), __ = x => x, esc = x => String(x).replaceAll("<","&lt;"), loadingNote = () => "Loading";
    const calls = [], asked = [];
    let files = null, picked = "";
    let list = [{name:"other",port:4300,id:"n0"},{name:"shop / nats",port:4222,id:"n1",workspace:true}], answer = "auth", late = null;
    const bridge = {
      NATSCandidates: () => late ? new Promise(r => late = () => r(list)) : Promise.resolve(list),
      NATSOpen: async p => { calls.push(["typed", p]); throw Error("auth"); },
      NATSOpenIn: async (id, found, p) => { calls.push([found ? "found" : "in", id, p]); if (answer) throw Error(answer); return {id:"1", address:"127.0.0.1:4222", account:"A", write:p.write}; },
      NATSCredsFiles: async id => { asked.push(id); return files; }, NATSPickCreds: async () => picked,
      NATSRun: async () => ({text:"{}"}), NATSClose: async () => {},
    };
    const api = () => bridge;
    ${load("nats.js")}
    ${load("nats-workspace.js")}
    </script><script>
    async function check() {
      const wait = () => new Promise(r => setTimeout(r, 10));
      const expect = (ok, label) => { if (!ok) throw Error(label + " " + JSON.stringify(calls.at(-1) || "")); };
      const open = async () => { renderNATS($("#main"), true); await wait(); return $(".ns-connect"); };
      const input = (f, name, value) => { f.elements[name].value = value; f.elements[name].dispatchEvent(new Event("input", {bubbles: true})); };

      // The workspace's own server is chosen, without taking the focus. Go finds the login.
      let f = await open();
      expect(f.elements.port.value === "4222" && f.elements.login.value === "found" && !f.contains(document.activeElement), "workspace server chosen");
      expect($('[data-ns-end="d1"]').classList.contains("on") && !f.elements.user.offsetParent, "shown as chosen");
      f.requestSubmit(); await wait();
      expect(calls.at(-1)[0] === "found" && calls.at(-1)[1] === "n1" && !calls.at(-1)[2].user && !calls.at(-1)[2].write, "found login used");
      expect(f.elements.login.value === "user" && f.elements.user === document.activeElement && /Enter it here/.test($(".ns-content").textContent), "asked where none works");
      f.elements.user.value = "u"; f.elements.password.value = "p"; f.requestSubmit(); await wait();
      expect(calls.at(-1)[0] === "in" && calls.at(-1)[1] === "n1" && calls.at(-1)[2].user === "u", "typed login used, for the same server");

      // Another problem is told as it is.
      answer = "connection";
      f = await open(); f.requestSubmit(); await wait();
      expect(f.elements.login.value === "found" && !/Enter it here/.test($(".ns-content").textContent), "another problem");

      // Another address, or port, has no login found.
      for (const [name, value] of [["host", "127.0.0.2"], ["port", "4300"]]) {
        f = await open(); input(f, name, value);
        expect(f.elements.login.value === "" && f.elements.login.querySelector('[value="found"]').disabled, "found login for another " + name);
      }

      // Nothing the developer began is changed by an answer that comes late.
      late = true;
      f = await open(); input(f, "domain", "hub"); late(); await wait();
      expect(f.elements.domain.value === "hub" && f.elements.login.value === "" && $('[data-ns-end="d1"]'), "typed form changed");
      late = null;

      // Two in the workspace, or none: the developer chooses.
      list = list.map(c => ({...c, workspace: true}));
      f = await open();
      expect(f.elements.login.value === "" && !$(".ns-end .on"), "guessed between two");

      // Opened to connect (panels.js): nothing is asked where one server is meant.
      const go = async (to = true) => { calls.length = 0; renderNATS($("#main"), true, to); expect(!$(".ns-connect").offsetParent, "the form flashed"); await wait(); return $(".ns-connect"); };
      const found = id => calls.length === 1 && calls[0][0] === "found" && calls[0][1] === id && !calls[0][2].write;
      answer = "";
      f = await go();
      expect(!calls.length && f.offsetParent && /More than one/.test($(".ns-content").textContent), "several: asked which");
      $('[data-ns-end="d0"]').click(); await wait();
      expect(found("n0") && $(".ns-top"), "a server in Docker is connected to by one click");
      await go({id: "n1"});
      expect(found("n1") && $(".ns-top") && nsActive.target === "n1", "the server asked for");
      list = [{name:"other",port:4300,id:"n0"},{name:"shop / nats",port:0,id:"n1",workspace:true}];
      await go();
      expect(found("n1") && $(".ns-top"), "the workspace's own, its port not published");

      // Changes are allowed by a click of their own; disconnected, nothing connects by itself.
      calls.length = 0;
      $("[data-ns-write]").click(); await wait();
      expect(calls.length === 1 && calls[0][0] === "found" && calls[0][1] === "n1" && calls[0][2].write && $(".ns-armed") && !$("[data-ns-write]"), "changes allowed");
      calls.length = 0;
      $("[data-ns-close]").click(); await wait();
      f = $(".ns-connect");
      expect(!calls.length && f.offsetParent && f.elements.login.value === "found" && !f.elements.write.checked, "connected again by itself");
      expect(!f.elements.host.offsetParent && !$("[data-ns-save]").offsetParent, "an address that is not one");
      $('[data-ns-end="other"]').click();
      expect(!calls.length && f.elements.host === document.activeElement && f.elements.port.offsetParent && f.elements.login.value === "" && $("[data-ns-save]").offsetParent, "another address");

      // What did not work is told, with the form.
      for (const [error, text] of [["auth", /Enter it here/], ["unreachable", /not published/], ["connection", /Could not connect/]]) {
        answer = error;
        f = await go();
        expect(found("n1") && f.offsetParent && text.test($(".ns-content").textContent), "told: " + error);
      }
      answer = "";
      f = await go({id: "gone"});
      expect(!calls.length && f.offsetParent && /cannot be reached/.test($(".ns-content").textContent), "a server that stopped");
      list = [{name:"alone",port:4222,id:"n9"}];
      await go();
      expect(found("n9"), "the only one there is");
      for (const none of [() => Promise.resolve(null), () => Promise.reject(Error("x"))]) {
        const before = bridge.NATSCandidates;
        bridge.NATSCandidates = none;
        f = await go();
        bridge.NATSCandidates = before;
        expect(!calls.length && f.offsetParent && /No running NATS/.test($(".ns-content").textContent), "none runs");
      }
      list = [{name:"shop / nats",port:4222,id:"n1",workspace:true}];

      f = await open(); f.requestSubmit(); await wait();
      expect($(".ns-top"), "connected");

      // None is known to work, but the workspace's folder has .creds files: one click on the right one.
      answer = "auth";
      files = [{path:"C:\\\\p\\\\app.creds",name:"app.creds",user:"app"},{path:"/p/<sys>.creds",name:"keys/<sys>.creds",system:true,expired:true,container:"c7"}];
      f = await go();
      const chips = [...document.querySelectorAll("[data-ns-creds]")];
      expect(found("n1") && asked.at(-1) === "n1" && f.elements.login.value === "creds" && chips.length === 2 && chips[0].offsetParent && !f.elements.user.offsetParent, "the files found");
      expect(chips[1].textContent === "keys/<sys>.creds (system account, expired)" && /Choose its .creds/.test($(".ns-content").textContent), "what is told of a file");
      chips[0].click(); await wait();
      expect(calls.length === 2 && calls[1][0] === "in" && calls[1][1] === "n1" && calls[1][2].creds === files[0].path && !calls[1][2].credsIn && !calls[1][2].write, "the file chosen");
      expect(f.offsetParent && /refused this .creds/.test($(".ns-content").textContent) && chips[0].offsetParent, "a file refused can be followed by another");
      answer = "";
      chips[1].click(); await wait();
      expect(calls.at(-1)[2].creds === files[1].path && calls.at(-1)[2].credsIn === "c7" && $(".ns-top") && !$("[data-ns-write]"), "connected with a file");

      // Another way to sign in hides them; for a typed address a file is only filled in.
      renderNATS($("#main"), true); await wait();
      f = $(".ns-connect");
      $('[data-ns-end="other"]').click();
      f.elements.login.value = "creds"; f.elements.login.onchange(); await wait();
      calls.length = 0;
      $("[data-ns-creds]").click(); await wait();
      expect(asked.at(-1) === "" && !calls.length && f.elements.creds.value === files[0].path, "filled in, not sent");
      picked = "/home/me/x.creds";
      $("[data-ns-pick]").click(); await wait();
      expect(f.elements.creds.value === picked && !$("[data-ns-creds].on"), "a file chosen from the computer");
      picked = "";
      $("[data-ns-pick]").click(); await wait();
      expect(f.elements.creds.value === "/home/me/x.creds", "cancelled");
      f.elements.login.value = "user"; f.elements.login.onchange(); await wait();
      expect(!$("[data-ns-creds]").offsetParent && !$("[data-ns-pick]").offsetParent && !f.elements.creds.value, "hidden with another way");
      return "LOGIN_OK";
    }
    check().catch(e => "LOGIN_ERROR " + e.stack).then(text => fetch("/", {method: "POST", body: text}));
    </script>`;
  assert.equal(await runPage(t, page), "LOGIN_OK");
});
