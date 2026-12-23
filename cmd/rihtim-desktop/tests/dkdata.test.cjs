// Run with node --test cmd/rihtim-desktop/tests/dkdata.test.cjs
// What the Docker screens show is what the engine has: every name of an image, sums that count a thing
// once, a clean-up's list read when it is asked, nothing of the engine before a switch.
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (name) => readFileSync(require.resolve(`../frontend/${name}`), "utf8").replace(/\r\n/g, "\n");
const src = read("docker.js"), over = read("dkoverview.js");
const cut = (s, from, to) => { const i = s.indexOf(from); assert.ok(i >= 0, from); return s.slice(i, s.indexOf(to, i) + to.length); };

function page(dk, api) {
  const sum = {};
  const ctx = vm.createContext({
    __: (s, ...a) => s.replace(/\{(\d)\}/g, (_, i) => a[i]), api: () => api, paintDocker() {}, $: (s) => (s === "#dk-summary" ? sum : null),
    IC: {}, esc: String, meter: () => "", bytes: (n) => `${n}B`, shortId: (s) => s, imageAge: () => "", dkFilter: () => "", matches: () => true, objectsState: () => "",
    imageName: (im) => `${im.repository}:${im.tag}`,
    dk: { engine: 0, containers: [], show: { images: "all" }, ...dk },
  });
  for (const f of ["function dkLoadObjects(", "async function dkReadObjects(", "async function dkLoadDf(", "function imageRows(", "function imagesHTML("]) vm.runInContext(cut(src, f, "\n}\n"), ctx);
  vm.runInContext(cut(over, "function pvUsersOf(", "function paintPrunePreview").replace("function paintPrunePreview", ""), ctx);
  vm.runInContext(cut(over, "async function pruneLists(", "\n}\n"), ctx);
  return { ctx, sum };
}

const image = { id: "i1", repository: "docker", tag: "29", tags: ["docker:29", "localhost:5000/docker:29-dind"], size: 10, unique: 4, containers: 0 };

test("an image with two names is two rows and is counted once", () => {
  const { ctx, sum } = page({ objects: { images: [image], volumes: [] } });
  const html = ctx.imagesHTML();
  assert.match(html, /data-dk-rmi="docker:29" data-used="0" data-others="localhost:5000\/docker:29-dind"/);
  assert.match(html, /data-dk-rmi="localhost:5000\/docker:29-dind" data-used="0" data-others="docker:29"/);
  assert.equal(sum.textContent, "1 images · 10B (4B of their own)");
});

test("a clean-up lists what there is when it is asked, not what was read before", async () => {
  const { ctx } = page({ objects: { images: [], volumes: [{ name: "old", links: 0 }] } }, {
    DockerContainers: async () => [], DockerObjects: async () => ({ images: [], volumes: [{ name: "pgdata", links: 0, size: 5 }] }),
  });
  assert.equal(await ctx.pruneLists("volumes"), "");
  assert.deepEqual([...ctx.pruneSections("volumes")[0].items].map((i) => i.name), ["pgdata"]);
});

test("a clean-up whose list cannot be read says so, though an old one is there", async () => {
  const { ctx } = page({ objects: { images: [], volumes: [] }, df: [] }, {
    DockerContainers: async () => [], DockerObjects: async () => { throw "engine down"; }, DockerDiskUsage: async () => { throw "engine down"; },
  });
  assert.equal(await ctx.pruneLists("volumes"), "engine down");
  assert.equal(await ctx.pruneLists("build-cache"), "engine down");
});

test("the late answer of the engine before a switch is dropped", async () => {
  const answers = [];
  const { ctx } = page({ objects: null }, { DockerObjects: () => new Promise((r) => answers.push(r)) });
  const first = ctx.dkLoadObjects();
  Object.assign(ctx.dk, { engine: 1, objectsLoading: false });
  const second = ctx.dkLoadObjects();
  answers[1]("new"); await second;
  answers[0]("old"); await first;
  assert.equal(ctx.dk.objects, "new");
  assert.match(cut(read("contexts.js"), "async function switchContext(", "\n}\n"), /dk\.engine\+\+/);
});
