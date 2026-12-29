// Run with node --test cmd/rihtim-desktop/tests/panelhost.test.cjs
// What datacc's page in a panel asks of Rıhtım (explorer.js), and the address it is opened with.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const src = readFileSync(require.resolve("../frontend/explorer.js"), "utf8").replace(/\r\n/g, "\n");
const cut = (from, to) => { const i = src.indexOf(from), j = src.indexOf(to, i); assert.ok(i >= 0 && j > i, from); return src.slice(i, j); };
const plain = (v) => JSON.parse(JSON.stringify(v));

function host({ full = false, api = {}, agent = "Mozilla/5.0 Chrome/140.0 Safari/537.36" } = {}) {
  const kept = {}, toasts = [], heard = [], onLook = [];
  const frame = (id, port) => {
    const f = { dataset: { xpFrame: id }, src: `http://127.0.0.1:${port}/api/explorer-proxy/${id}/`, got: [], style: {} };
    f.contentWindow = { postMessage: (m, to) => { assert.equal(to, `http://127.0.0.1:${port}`); f.got.push(plain(m)); } };
    return f;
  };
  const frames = [frame("a", 5000), frame("b", 5000)];
  const ctx = vm.createContext({
    __: (s) => s, URL, URLSearchParams, LANG: "tr", navigator: { userAgent: agent }, XP: { sessions: { a: { id: "a", type: "postgres" }, b: { id: "b", type: "kafka" } } },
    document: { addEventListener: (name, f) => { assert.ok(["look:change", "edzoom:change"].includes(name)); onLook.push(f); }, documentElement: { dataset: { theme: "light" } } }, getComputedStyle: () => ({ getPropertyValue: (n) => ({ "--bg": " #fff", "--fs": "1.2", "--ed-font": "18px" })[n] || "" }),
    localStorage: { getItem: (k) => (k in kept ? kept[k] : null), setItem(k, v) { if (full) throw new Error("full"); kept[k] = v; } },
    window: { addEventListener: (_, f) => heard.push(f) }, panelKeyMessage: () => false, panelKeyFrames: () => frames,
    api: () => api, toast: (...t) => toasts.push(t),
  });
  vm.runInContext(cut("// datacc's page follows the text size", "// A NATS at an address") + "\nthis.panelAddress = panelAddress;", ctx);
  const say = async (data, from = frames[0], origin = "http://127.0.0.1:5000") => { await heard[0]({ data, origin, source: from.contentWindow }); await new Promise(setImmediate); return from.got.pop(); };
  return { ctx, frames, kept, toasts, say, onLook };
}

test("the address carries the language, colors, text size and the place files go to", () => {
  const u = new URL(host().ctx.panelAddress("http://127.0.0.1:5000/api/explorer-proxy/a.m/?rihtim_token=t"));
  assert.equal(u.pathname, "/api/explorer-proxy/a.m/");
  assert.deepEqual([u.searchParams.get("rihtim_token"), u.searchParams.get("theme")], ["t", "light"]);
  const hash = new URLSearchParams(u.hash.slice(1));
  assert.deepEqual(["lang", "theme", "bg", "fs", "save", "engines"].map((k) => hash.get(k)), ["tr", "light", "#fff", "1", "./__rihtim/save", "host"]);
  assert.equal(hash.get("code"), "15", "18 px in a frame that is 1.2 times as large");
});

test("where a frame's zoom does nothing, the address has the ratio, and the editors' own size", () => {
  const hash = new URLSearchParams(new URL(host({ agent: "Mozilla/5.0 AppleWebKit/605.1.15 (KHTML, like Gecko)" }).ctx.panelAddress("http://127.0.0.1:5000/")).hash.slice(1));
  assert.deepEqual([hash.get("fs"), hash.get("code")], ["1.2", "18"]);
});

test("a Kafka's filters are kept by its cluster, whichever panel shows it", async () => {
  const h = host();
  assert.deepEqual(await h.say({ type: "kafka-load", cluster: "c1" }), { type: "kafka-settings", cluster: "c1", prefs: null });
  await h.say({ type: "kafka-save", cluster: "c1", prefs: { favorites: ["x"] } }, h.frames[1]);
  assert.deepEqual((await h.say({ type: "kafka-load", cluster: "c1" })).prefs, { favorites: ["x"] });
  await h.say({ type: "kafka-save", cluster: "c2", prefs: "x".repeat(70000) });
  await h.say({ type: "kafka-save", cluster: "y".repeat(300), prefs: 1 });
  assert.deepEqual(Object.keys(h.kept), ["rihtim.kafka.ui.c1"]);
});

test("NATS addresses are kept without anything else that is sent with them", async () => {
  const h = host();
  await h.say({ type: "nats-endpoints-save", list: [{ host: "bus", port: 4333, domain: "d", tls: true, first: false, user: "u", password: "hunter2" }, null, { port: 1 }] });
  assert.doesNotMatch(JSON.stringify(h.kept), /hunter2|"u"/);
  assert.deepEqual(await h.say({ type: "nats-endpoints-load" }), { type: "nats-endpoints", list: [{ host: "bus", port: 4333, domain: "d", tls: true, first: false }] });
});

test("the addresses an earlier Rıhtım saved are still there", async () => {
  const h = host();
  h.kept["rihtim.nats.endpoints.v1"] = JSON.stringify([{ host: "old", port: "4222", domain: "", tls: false, first: false }]);
  assert.deepEqual((await h.say({ type: "nats-endpoints-load" })).list, [{ host: "old", port: 4222, domain: "", tls: false, first: false }]);
});

test(".creds files: their names for the list, the content only of the one that is asked for", async () => {
  const asked = [];
  const h = host({ api: {
    NATSCredsFiles: async (id) => [{ path: "/w/app.creds", name: "app.creds", user: "U", container: "", system: false, expired: false, known: true }, { path: "/k", name: "x:/k", user: "", container: "c1", system: true, expired: true }].map((f) => (asked.push(id), f)),
    NATSCredsText: async (id, key) => { if (key !== ":/w/app.creds") throw new Error("gone"); return "secret"; },
  } });
  const { type, files } = await h.say({ type: "nats-creds-load" });
  assert.equal(type, "nats-creds");
  assert.deepEqual(files.map((f) => f.id), [":/w/app.creds", "c1:/k"]);
  assert.equal(asked[0], "a", "of the panel that asks");
  assert.deepEqual(await h.say({ type: "nats-creds-read", id: ":/w/app.creds" }), { type: "nats-creds-text", id: ":/w/app.creds", text: "secret" });
  assert.equal((await h.say({ type: "nats-creds-read", id: "other" })).text, "");
});

test("the API client's requests: always answered, kept, and told to the other panels once", async () => {
  const h = host(), store = { collections: [{ id: "c" }] };
  assert.deepEqual(await h.say({ type: "http-load" }), { type: "http-store", store: null });
  await h.say({ type: "http-save", store });
  assert.deepEqual(h.frames[1].got, [{ type: "http-store", store }]);
  assert.deepEqual(h.frames[0].got, [], "not back to the one it came from");
  await h.say({ type: "http-save", store }, h.frames[1]);
  assert.deepEqual(h.frames[0].got, [], "the same again is no change");
  assert.deepEqual((await h.say({ type: "http-load" })).store, store);
});

test("requests that do not fit are told of once, and nothing is lost of what is there", async () => {
  const h = host({ full: true });
  await h.say({ type: "http-save", store: { collections: [1] } });
  await h.say({ type: "http-save", store: { collections: [2] } });
  assert.equal(h.toasts.length, 1);
  assert.deepEqual(h.kept, {});
});

test("a change made in a NATS goes to the audit log", async () => {
  const done = [], h = host({ api: { NATSDone: async (...a) => done.push(a) } });
  await h.say({ type: "nats-done", op: "purge", status: "ok" });
  assert.deepEqual(done, [["purge", "ok"]]);
});

test("nothing is answered to a page that is no panel's", async () => {
  const h = host();
  assert.equal(await h.say({ type: "http-load" }, h.frames[0], "https://evil.example"), undefined);
  assert.equal(await h.say({ type: "http-load" }, { contentWindow: {}, got: [] }), undefined);
  for (const data of [null, "x", { type: "constructor" }, { type: 1 }]) assert.equal(await h.say(data), undefined);
});

test("the pages that are open take a newly chosen theme", () => {
  const h = host();
  h.ctx.document.documentElement.dataset = { theme: "dark", palette: "yosun" };
  h.onLook[0]();
  for (const frame of h.frames) {
    const { type, look } = frame.got.pop(), given = new URLSearchParams(look);
    assert.deepEqual([type, given.get("theme"), given.get("palette"), given.get("bg")], ["look", "dark", "yosun", "#fff"]);
  }
  assert.equal(new URLSearchParams(new URL(h.ctx.panelAddress("http://127.0.0.1:5000/")).hash.slice(1)).get("palette"), "yosun");
});
