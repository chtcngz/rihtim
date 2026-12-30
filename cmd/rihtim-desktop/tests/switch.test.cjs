// Run with node --test cmd/rihtim-desktop/tests/switch.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/switch.js"), "utf8");
const context = vm.createContext({
  __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]),
  esc: (s) => String(s ?? ""), IC: {}, state: { workspace: { file: "rihtim.yaml" } }, document: { addEventListener() {} },
});
vm.runInContext(src + "\nthis.html = (s, data, draft, view) => { Object.assign(SW, { service: s.name, data, file: '/w/.rihtim/env/api.env', draft: { ...swFromData(data), ...draft }, filter: 'all', query: '', steps: null, shown: new Set(), open: new Set(), ...view }); return switchHTML(s); };\nObject.assign(this, { SW, swBases, swSetBase, swChanges, swFromData, swBackToFile, swInput });", context);

const env = (key, docker, suggest = "", host = "") => ({ key, docker, inDocker: true, suggest, host, inHost: host !== "" });
const data = (more) => ({ service: "api", switch: true, localPort: 0, defaultPort: 8081, port: 8081, route: "/api", auto: true, published: {}, taken: {}, reach: [], needs: [],
  env: [env("DB_URL", "jdbc:postgresql://postgres:5432/shop", "jdbc:postgresql://localhost:25432/shop"), env("DB_USER", "shop")], ...more });
const service = (more) => ({ name: "api", label: "api", where: "docker", localPort: 8081, ...more });
const row = (html, key) => html.split("<tr ").find((r) => r.includes(`title="${key}"`)) || "";

test("the copy buttons are at the top and say how many variables they copy", () => {
  const html = context.html(service(), data());
  assert.ok(html.indexOf('data-sw-copy="intellij"') < html.indexOf("<table"));
  assert.match(html, /env-copy-clean ">Copy all variables \(<b>2<\/b>\)/);
  assert.match(html, /env-copy-dirty hidden/);
  assert.match(html, /class="sw-save hidden"/);
});

test("with changes not saved the buttons save first, and the bar at the bottom counts them", () => {
  const env = data().env.map((e) => ({ key: e.key, value: e.key === "DB_USER" ? "me" : "", inDocker: true, docker: e.docker, suggest: e.suggest }));
  const html = context.html(service(), data(), { localPort: "9000", env });
  assert.match(html, /env-copy-clean hidden/);
  assert.match(html, /env-copy-dirty ">Save, then copy all/);
  assert.match(html, /class="sw-save "[\s\S]*id="sw-changes">2</);
  assert.match(context.html(service(), data({ taken: { 9000: "web" } }), { localPort: "9000" }), /data-sw-copy="intellij" disabled/);
});

test("the steps say that everything is copied, and are shown when asked for", () => {
  assert.doesNotMatch(context.html(service(), data()), /<ol class="sw-steps">/);
  const html = context.html(service(), data(), {}, { steps: true });
  assert.match(html, /on port <b>8081<\/b>/);
  assert.match(html, /Every variable is copied/);
  assert.match(html, /\/w\/\.rihtim\/env\/api\.env/);
  assert.doesNotMatch(html, /data-sw="on"/);
  assert.match(context.html(service(), data({ switch: false }), {}, { steps: true }), /data-sw="on"/);
});

test("a service opened by a host name is told what its Vite dev server needs", () => {
  assert.match(context.html(service(), data({ host: "firma.example", route: "firma.example" })), /allowedHosts: \["firma\.example"\]/);
  assert.doesNotMatch(context.html(service(), data(), {}, { steps: true }), /allowedHosts/);
});

test("what rihtim sets by itself is not asked for, and says who sets it", () => {
  const html = context.html(service(), data());
  assert.doesNotMatch(html, /data-sw-suggest|suggest-all/);
  assert.match(row(html, "DB_URL"), /k-auto[\s\S]*Rıhtım<\/span>[\s\S]*placeholder="jdbc:postgresql:\/\/localhost:25432\/shop"/);
  assert.match(context.html(service(), data({ auto: false })), /suggest-all/);
});

test("each row says where its value comes from, and the filters count them", () => {
  const html = context.html(service(), data({ env: [env("DB_URL", "postgres:5432", "localhost:25432"), env("LEVEL", "INFO", "", "DEBUG"), env("MODE", "prod"),
    { key: "MINE", docker: "", inDocker: false, suggest: "", host: "1", inHost: true }] }));
  assert.match(row(html, "DB_URL"), /k-auto/);
  assert.match(row(html, "LEVEL"), /k-mine[\s\S]*data-sw-reset/);
  assert.match(row(html, "MODE"), /k-same/);
  assert.match(row(html, "MINE"), /k-own[\s\S]*data-sw-remove/);
  for (const [f, n] of [["all", 4], ["mine", 1], ["auto", 1], ["own", 1]]) assert.match(html, new RegExp(`data-sw-filter="${f}">[^<]*<span class="chip-count">${n}<`));
});

test("the filter and the search hide the other rows", () => {
  const env2 = [env("DB_USER", "shop"), env("DB_PASSWORD", "shop1"), env("LEVEL", "INFO", "", "DEBUG")];
  const hidden = (view) => { const h = context.html(service(), data({ env: env2 }), {}, view); return env2.filter((e) => /^[^>]* hidden>/.test(row(h, e.key))).map((e) => e.key).join(); };
  assert.equal(hidden({}), "");
  assert.equal(hidden({ filter: "mine" }), "DB_USER,DB_PASSWORD");
  // A secret's value is not found: it is not shown either.
  assert.equal(hidden({ query: "shop" }), "DB_PASSWORD,LEVEL");
  assert.match(context.html(service(), data({ env: env2 }), {}, { query: "zzz" }), /id="sw-none" >/);
});

test("a secret is hidden until it is asked for; an address is none", () => {
  const d = data({ env: [env("DB_PASSWORD", "s3cret"), env("KEYCLOAK_URL", "https://firma.example/auth"), env("TOKEN_URL", "https://me:s3cret@firma.example")] });
  const html = context.html(service(), d);
  assert.doesNotMatch(html, /s3cret/);
  assert.match(row(html, "KEYCLOAK_URL"), /https:\/\/firma\.example\/auth/);
  assert.match(row(context.html(service(), d, {}, { shown: new Set([0]) }), "DB_PASSWORD"), /s3cret/);
});

const api = (name, host) => env(`VITE_${name.toUpperCase()}`, `https://firma.example/api/${name}`, "", host);

test("a shared address is shown once, its variables by what follows it", () => {
  const html = context.html(service(), data({ env: [api("user"), api("order"), env("ONE", "https://other.example/x"), env("LIST", "https://a.example,https://a.example")] }));
  assert.equal(html.match(/data-sw-base=/g).length, 1);
  assert.match(html, /data-sw-base="https:\/\/firma\.example"[\s\S]*2 variables/);
  assert.match(row(html, "VITE_USER"), /…<\/span>\/api\/user/);
  assert.match(row(html, "ONE"), />https:\/\/other\.example\/x</);
});

test("changing a shared address changes its variables, not those with a value of their own", () => {
  const d = data({ env: [api("user"), api("order"), api("pay", "http://localhost:9001/api/pay")] });
  const draft = context.swFromData(d);
  const values = () => draft.env.map((e) => e.value).join(" ");
  context.swSetBase(draft.env, "https://firma.example", "localhost:8080/");
  assert.equal(values(), "http://localhost:8080/api/user http://localhost:8080/api/order http://localhost:9001/api/pay");
  const [b] = context.swBases(draft.env);
  assert.deepEqual([b.now, b.rows.map((r) => r.linked).join()], ["http://localhost:8080", "true,true,false"]);
  assert.match(context.html(service(), d, draft), /2 of 3 variables/);
  assert.match(row(context.html(service(), d, draft), "VITE_USER"), /data-sw-open/);
  context.swSetBase(draft.env, "https://firma.example", "");
  assert.equal(values(), "  http://localhost:9001/api/pay");
  context.swSetBase(draft.env, "https://firma.example", "https://firma.example/");
  assert.equal(values(), "  http://localhost:9001/api/pay");
});

test("an address of a whole value is changed whole", () => {
  const draft = context.swFromData(data({ env: [env("BASE", "https://firma.example"), api("user")] }));
  context.swSetBase(draft.env, "https://firma.example", "http://localhost:8080");
  assert.equal(draft.env.map((e) => e.value).join(" "), "http://localhost:8080 http://localhost:8080/api/user");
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
  assert.doesNotMatch(html, /sw-steps|data-sw="steps"/);
  assert.match(html, /data-sw-copy="intellij"/);
});

test("saving names no file of the project; what was set here goes back to rihtim.yaml's", () => {
  assert.doesNotMatch(context.html(service(), data()), /data-sw="file"/);
  const d = data({ localPort: 9000, env: [env("DB_USER", "shop", "", "me"), { key: "MINE", docker: "", inDocker: false, suggest: "", host: "1", inHost: true }],
    file: { switch: false, localPort: 8085, env: [{ key: "DB_USER", value: "you" }, { key: "LOCAL", value: "2" }] } });
  const html = context.html(service(), d);
  assert.match(html, /data-sw="file"/);
  assert.doesNotMatch(html, /Save to|services\.api/);
  context.swBackToFile(d.file);
  const { switch: on, localPort, env: kept } = JSON.parse(JSON.stringify(context.swInput()));
  assert.deepEqual({ on, localPort, kept }, { on: false, localPort: 8085, kept: [{ key: "DB_USER", value: "you" }, { key: "LOCAL", value: "2" }] });
});
