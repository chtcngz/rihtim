// Run with node --test cmd/rihtim-desktop/tests/switch.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/switch.js"), "utf8");
const context = vm.createContext({
  __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
  esc: (s) => String(s ?? ""), state: { workspace: { file: "rihtim.yaml" } }, document: { addEventListener() {} },
});
vm.runInContext(src + "\nthis.html = (s, data, draft) => { Object.assign(SW, { service: s.name, data, file: '/w/.rihtim/env/api.env', draft: { ...swFromData(data), ...draft } }); return switchHTML(s); };", context);

const env = (key, docker, suggest = "", host = "") => ({ key, docker, inDocker: true, suggest, host, inHost: host !== "" });
const data = (more) => ({ service: "api", switch: true, localPort: 0, defaultPort: 8081, port: 8081, route: "/api", auto: true, published: {}, taken: {}, reach: [], needs: [],
  env: [env("DB_URL", "jdbc:postgresql://postgres:5432/shop", "jdbc:postgresql://localhost:25432/shop"), env("DB_USER", "shop")], ...more });
const service = (more) => ({ name: "api", label: "api", where: "docker", localPort: 8081, ...more });
const steps = (html) => html.slice(html.indexOf('<ol class="sw-steps">'), html.indexOf("</ol>"));

test("the steps give the port and only the variables that differ, with ways to copy them all", () => {
  const html = steps(context.html(service(), data()));
  assert.match(html, /on port <b>8081<\/b>/);
  assert.match(html, /DB_URL<\/td><td[^>]*>jdbc:postgresql:\/\/localhost:25432\/shop/);
  assert.doesNotMatch(html, /DB_USER/);
  assert.match(html, /data-sw-copy="intellij"/);
  assert.match(html, /\/w\/\.rihtim\/env\/api\.env/);
  assert.doesNotMatch(html, /data-sw="on"/);
});

test("what rihtim sets by itself is not asked for, and says who sets it", () => {
  const html = context.html(service(), data());
  assert.doesNotMatch(html, /data-sw-suggest|suggest-all/);
  assert.match(html, /placeholder="jdbc:postgresql:\/\/localhost:25432\/shop"/);
  assert.match(html, /set by Rıhtım/);
  assert.match(context.html(service(), data({ auto: false })), /suggest-all/);
});

test("a switch that is off can be turned on from the steps", () => {
  assert.match(steps(context.html(service(), data({ switch: false }))), /data-sw="on"/);
});

test("unsaved changes are saved before the environment is copied", () => {
  const html = context.html(service(), data(), { localPort: "9000" });
  assert.match(html, /data-sw-copy="intellij" disabled/);
});

test("what the developer has to enter is listed until it is given", () => {
  const needs = [{ kind: "closed", key: "DB_URL", value: "", service: "postgres", address: "" }];
  assert.match(context.html(service(), data({ needs })), /You have to enter[\s\S]*DB_URL[\s\S]*postgres/);
  assert.doesNotMatch(context.html(service(), data({ needs, env: [env("DB_URL", "x", "", "mine")] })), /You have to enter/);
  const port = [{ kind: "port", key: "", value: "18081" }];
  assert.match(context.html(service(), data({ needs: port })), /SERVER_PORT=18081/);
  assert.doesNotMatch(context.html(service({ listening: true }), data({ needs: port })), /You have to enter/);
});

test("a process on localhost only is told how to be reached", () => {
  const html = context.html(service({ unreachable: true, listening: true, localPort: 5173 }), data());
  assert.match(html, /Docker cannot reach it[\s\S]*--host/);
  assert.doesNotMatch(context.html(service(), data()), /Docker cannot reach it/);
});

test("a service on this machine shows no steps", () => {
  const html = context.html(service({ where: "host", listening: true }), data());
  assert.doesNotMatch(html, /sw-steps/);
  assert.match(html, /data-sw-copy="intellij"/);
});
