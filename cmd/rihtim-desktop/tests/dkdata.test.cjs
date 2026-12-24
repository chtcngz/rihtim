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

// --- the images picked for removal ---

const unused = [
  { id: "left", repository: "<none>", tag: "<none>", dangling: true, unique: 1, containers: 0 },
  { id: "pinned", repository: "<none>", tag: "<none>", dangling: true, digests: ["pg@sha256:0123456789abcdef"], unique: 2, containers: 0 },
  { id: "web", repository: "web", tag: "1", tags: ["web:1", "reg/web:1"], unique: 4, containers: 0 },
  { id: "used", repository: "db", tag: "1", unique: 8, containers: 1 },
];

// preview is the page with the clean-up dialog on it: what it shows, and what a click in it does.
function preview(dk, api) {
  const { ctx } = page(dk, api);
  const on = {}, box = { innerHTML: "", contains: () => false, remove() { this.innerHTML = ""; }, querySelectorAll: () => [], querySelector: () => ({ focus() {} }) };
  Object.assign(ctx, { $: () => box, document: { activeElement: null, addEventListener: (n, f) => (on[n] = f) } });
  vm.runInContext(cut(over, "// picked:", "images-all\";\n"), ctx);
  vm.runInContext(cut(over, "function paintPrunePreview(", "\n}\n") + cut(over, "function closePrunePreview(", "\n}\n") + cut(over, "function pvTick(", "\n}\n") + cut(over, "function confirmPrune(", "\n}\n") + cut(over, "document.addEventListener(\"change\"", "\n});\n"), ctx);
  return { ctx, box, tick: (dataset, checked) => on.change({ target: { dataset, checked } }) };
}
const settle = () => new Promise((r) => setTimeout(r, 5));
const engine = { DockerContainers: async () => [], DockerObjects: async () => ({ images: unused, volumes: [] }) };

test("the button beside the images' freeable size removes what that size counts", () => {
  assert.match(src, /Images: \["images", __\("Remove unused…"\), "images-all"\]/);
});

test("unused images: only leftovers without a name come ticked, the rest is the developer's choice", async () => {
  const { ctx, box, tick } = preview({ objects: null }, engine);
  const answer = ctx.confirmPrune("images-all", "t", "x");
  await settle();
  const ticked = () => [...box.innerHTML.matchAll(/data-pv-pick="(\w+)" checked/g)].map((m) => m[1]);
  assert.deepEqual(ticked(), ["left"]);
  assert.match(box.innerHTML, /pg@sha256:0123456789ab…/);
  assert.match(box.innerHTML, /web:1, reg\/web:1/);
  assert.ok(!box.innerHTML.includes('data-pv-pick="used"'));
  assert.match(box.innerHTML, /Remove 1 item · free 1B/);
  tick({ pvAll: "1" }, true);
  assert.deepEqual(ticked(), ["left", "pinned", "web"]);
  assert.match(box.innerHTML, /Remove 3 items · free 7B/);
  tick({ pvPick: "pinned" }, false);
  ctx.closePrunePreview(true);
  assert.deepEqual([...(await answer)], ["left", "web"]);
});

test("nothing ticked, or no list: nothing can be removed; closed: nothing is", async () => {
  const { ctx, box, tick } = preview({ objects: null }, engine);
  const answer = ctx.confirmPrune("images-all", "t", "x");
  await settle();
  tick({ pvPick: "left" }, false);
  assert.match(box.innerHTML, /data-pv="go" disabled/);
  ctx.closePrunePreview(false);
  assert.equal(await answer, false);
  const down = preview({ objects: null }, { ...engine, DockerObjects: async () => { throw "engine down"; } });
  down.ctx.confirmPrune("images-all", "t", "x");
  await settle();
  assert.match(down.box.innerHTML, /engine down/);
  assert.match(down.box.innerHTML, /data-pv="go" disabled/);
});

test("the other clean-ups still answer yes, and the system one tells what it leaves", async () => {
  const df = [{ type: "Images", reclaimable: 7 }, { type: "Local Volumes", reclaimable: 30 }];
  const { ctx, box } = preview({ objects: null }, { ...engine, DockerNetworks: async () => [], DockerDiskUsage: async () => df });
  const answer = ctx.confirmPrune("system", "t", "x");
  await settle();
  assert.match(box.innerHTML, /other unused images \(4B\), unused volumes \(30B\)/);
  assert.ok(!box.innerHTML.includes("checkbox"));
  ctx.closePrunePreview(true);
  assert.equal(await answer, true);
});

test("picked images go to the engine by ID, and what stayed is told", async () => {
  const calls = [], toasts = [];
  const { ctx } = page({}, {
    DockerRemoveImages: async (ids) => { calls.push(ids); return { removed: 1, freed: 5, inCache: 9, kept: [{ name: "db:1", inUse: true }, { name: "x:1", reason: "conflict" }] }; },
    DockerPrune: async () => calls.push("prune"),
  });
  Object.assign(ctx, { toast: (...a) => toasts.push(a.join("|")), loadHealth() {}, dkPoll() {}, dkLoadDf: async () => {}, dkLoadObjects: async () => {}, confirmPrune: async () => ["a", "b", "c"] });
  vm.runInContext(cut(src, "function imagesRemoved(", "\n}\n") + cut(src, "async function prune(", "\n}\n"), ctx);
  await ctx.prune("images-all");
  assert.deepEqual(calls, [["a", "b", "c"]]);
  assert.match(toasts.at(-1), /2 images stayed\|1 image removed, 5B freed · 9B is still in the build cache: clear it to free that too · db:1: a container uses it now · x:1: conflict\|error/);
  ctx.imagesRemoved({ removed: 2, freed: 5, kept: [{ name: "db:1", inUse: true }] });
  assert.match(toasts.at(-1), /^1 image stayed\|2 images removed, 5B freed · db:1/);
});
