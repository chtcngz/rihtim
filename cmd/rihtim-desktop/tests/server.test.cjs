// Run with node --test cmd/rihtim-desktop/tests/server.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const code = readFileSync(require.resolve("../frontend/server.js"), "utf8");
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);

function load(api) {
  const on = {};
  const c = vm.createContext({
    __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), esc, bytes: (n) => `${n} B`, IC: { copy: "" }, api: () => api, toast() {}, ctxLoad: async () => {},
    document: { addEventListener() {} }, window: { runtime: { EventsOn: (n, fn) => { on[n] = fn; } } },
  });
  vm.runInContext(`${code}\nsvPaint = () => {}; Object.assign(this, { SV, SV_ORDER, svHTML, svCheck, svKey, svSave, svHowTo, svClose });`, c);
  c.SV.open = true;
  Object.assign(c.SV.form, { host: "10.0.0.5", user: "dana", password: "gizli" });
  return { c, on };
}
const all = (c, change = {}) => c.SV_ORDER.map((id) => ({ id, state: "ok", ...change[id] }));

test("the password goes out again only after the new server was said yes to", async () => {
  const asked = [];
  const { c } = load({ CheckServer: async (l) => { asked.push(l.trust); return l.trust ? { report: { ready: true, os: "Ubuntu", checks: all(c) } } : { why: "newhost", fingerprint: "SHA256:abc" }; } });
  await c.svCheck();
  assert.equal(c.SV.phase, "trust");
  assert.match(c.svHTML(), /SHA256:abc/);
  assert.doesNotMatch(c.svHTML(), /gizli/);
  Object.assign(c.SV, { trust: c.SV.print, phase: "form" }); // the button
  await c.svCheck();
  assert.deepEqual(asked, ["", "SHA256:abc"]);
  assert.equal(c.SV.phase, "done");
  assert.match(c.svHTML(), /data-sv-save/);
});

test("the rows fill in one by one, and a missing one opens to what to do", async () => {
  let end;
  const { c, on } = load({ CheckServer: () => new Promise((r) => { end = r; }) });
  const going = c.svCheck();
  on["server:login"]();
  on["server:check"]({ id: "system", state: "ok", found: "Ubuntu 24.04" });
  assert.match(c.svHTML(), /sv-row ok" data-sv-check="system"/);
  assert.match(c.svHTML(), /sv-row now" data-sv-check="docker"/);
  assert.match(c.svHTML(), /sv-row later" data-sv-check="engine"/);
  end({ report: { ready: false, os: "Ubuntu", checks: all(c, { access: { state: "fail", why: "group", detail: "permission denied" } }) } });
  await going;
  assert.doesNotMatch(c.svHTML(), /data-sv-save|usermod/);
  c.SV.shown = "access";
  assert.match(c.svHTML(), /sudo usermod -aG docker dana/);
});

test("every fault the checks know has its way out", () => {
  const { c } = load({});
  const go = readFileSync(require.resolve("../../../internal/server/check.go"), "utf8");
  const ids = Object.fromEntries([...go.matchAll(/^\t(\w+)\s+= "(\w+)"/gm)].map((m) => [m[1].toLowerCase(), m[2]]));
  const whys = [...go.matchAll(/(\w+)\.State, \1\.Why(?:, \1\.\w+)* = (?:Fail|Warn|Wait), "(\w+)"/g)].map((m) => [m[1] === "cli" ? "docker" : m[1], m[2]]).filter(([v]) => v !== "k");
  whys.push(["images", "untried"], ["engine", "snap"]);
  assert.ok(whys.length >= 14, `found ${whys.length}`);
  for (const [v, why] of [...whys, ["ports", "tcp"], ["ports", "socket"], ["docker", ""], ["engine", ""], ["key", ""], ["disk", ""]]) {
    assert.ok(c.svHowTo({ id: ids[v] || v, why }).text, `${v}/${why}`);
  }
});

test("a user name with signs of the shell is quoted in a command", () => {
  const { c } = load({});
  c.SV.form.user = "a;rm -rf x";
  assert.equal(c.svHowTo({ id: "access", why: "group" }).code[0], "sudo usermod -aG docker 'a;rm -rf x'");
});

test("an answer that comes after the dialog was closed changes nothing, and the password is gone", async () => {
  let end;
  const { c } = load({ CheckServer: () => new Promise((r) => { end = r; }) });
  const going = c.svCheck();
  c.svClose();
  end({ why: "refused" });
  await going;
  assert.equal(c.SV.problem, null);
  assert.equal(c.SV.form.password, "");
});

test("a new workspace can be put on an added server, and a server added from there is picked", async () => {
  const servers = [{ id: "s1", name: "Lab <1>", host: "dana@10.0.0.5" }];
  const { c } = load({ WorkspaceServers: async () => servers, SaveServer: async () => { servers.push({ id: "s2", name: "New", host: "x@y" }); return { id: "s2", name: "New" }; } });
  let painted = 0;
  c.render = () => painted++;
  const imp = { opts: {} };
  c.state = { imp };
  await vm.runInContext("loadServers()", c);
  c.imp = imp;
  const html = () => vm.runInContext("runsOnHTML(imp)", c);
  assert.match(html(), /value="" checked/);
  assert.match(html(), /value="s1" >/);
  assert.doesNotMatch(html(), /Lab <1>/);
  vm.runInContext("addServerForWorkspace(imp)", c);
  await c.svSave();
  await new Promise((r) => setImmediate(r));
  assert.equal(imp.opts.engine, "s2");
  assert.equal(painted, 1);
  assert.match(html(), /value="s2" checked/);
  vm.runInContext("svOpen()", c);
  assert.equal(c.SV.added, null);
});
