// Stop, Start, Restart and daemon.json of the engine Rıhtım is connected to, whichever it is: Docker Desktop's, one in WSL
// or this Linux system's. All of it stops the whole engine, so it runs only with --own-engine: on GitHub's machine or in a
// container of one's own, never on a computer somebody works on.
import { spawnSync } from "node:child_process";
const wholeEngine = "stops the engine";
const id = (S, ...where) => { const r = S.docker(...where, "info", "--format", "{{.ID}}"); return /^[\w:-]{20,}$/.test(r) ? r : ""; };
/** But for Rıhtım's own helpers (datacc's), which the app does not count and which go when they stop. */
const running = (S) => { const ids = (...a) => S.docker("ps", "-q", "--no-trunc", ...a).split(/\s+/).filter((x) => /^[0-9a-f]{64}$/.test(x)), helpers = ids("--filter", "label=rihtim.helper"); return ids().filter((x) => !helpers.includes(x)); };
const list = (S) => S.docker("ps", "-a", "--format", "{{.Names}} {{.ID}} {{.Status}}").replaceAll("\n", ", ");
/** The WSL distributions that run, but for Docker Desktop's own. */
const distros = () => process.platform !== "win32" ? [] : (spawnSync("wsl", ["--list", "--running", "--quiet"], { encoding: "utf8", windowsHide: true, env: { ...process.env, WSL_UTF8: "1" } }).stdout || "").split(/\s*\n/).map((x) => x.trim()).filter((x) => x && !/^docker-desktop/.test(x)).sort();
const settings = async (S) => { await S.nav("docker"); await S.rowTab('data-dk-tab="settings"'); await S.until("the engine's settings", () => S.p.evaluate(() => !!ds.data && document.querySelector("#ds-daemon") !== null), 30); await S.sleep(400); };
const button = (S, a) => S.p.locator(`[data-ds-engine="${a}"]:visible`).first();
const bar = (S) => S.p.evaluate(() => document.querySelector("[data-ds-engine]")?.parentElement.innerText.replace(/\s+/g, " ") || "");
const failed = (S) => S.p.evaluate(() => ds.failed || ds.error || "");
/** Until the task that was started is over; what it failed with is the test's error. */
const over = async (S, what) => { await S.until(what, () => S.p.evaluate(() => !ds.task), 300); S.same(await failed(S), "", what + ":"); await S.idle(120); }; // its containers are started by a task of their own

/** The app connected as DOCKER_HOST says: the engine is then this computer's own, not an environment added to the list. */
const as = async (S, env) => {
  const f = S.at("appdata/rihtim/contexts.json"); S.was = { env: Object.fromEntries(["DOCKER_HOST", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH"].map((k) => [k, process.env[k]])), file: S.fs.existsSync(f) ? S.fs.readFileSync(f) : null };
  await S.quit(); Object.assign(process.env, env); if (S.was.file) S.fs.writeFileSync(f, JSON.stringify({ ...JSON.parse(S.was.file), activeId: "local" })); await S.start();
};
const back = async (S) => {
  if (!S.was) return; const { env, file } = S.was, f = S.at("appdata/rihtim/contexts.json"); S.was = null; await S.quit();
  for (const [k, v] of Object.entries(env)) if (v === undefined) delete process.env[k]; else process.env[k] = v;
  if (file) S.fs.writeFileSync(f, file); await S.start();
};
/** An engine that is one of the environments (GitHub's one in WSL) is tried as this computer's own. */
const own = async (S) => {
  const f = S.at("appdata/rihtim/contexts.json"), c = S.fs.existsSync(f) ? JSON.parse(S.fs.readFileSync(f, "utf8")) : {}, x = (c.contexts || []).find((x) => x.id === c.activeId);
  if (x && x.id !== "local") await as(S, { DOCKER_HOST: x.host.replace("tcp+tls://", "tcp://"), ...(x.tlsVerify && { DOCKER_TLS_VERIFY: "1", DOCKER_CERT_PATH: S.path.dirname(x.tlsCertPath) }) });
};
/** Whatever a test left stopped runs again. */
const again = async (S, list, start) => { if (!id(S)) { await start?.(); await S.until("the engine answers again", () => !!id(S), 240); } const up = running(S), rest = (list || []).filter((x) => !up.includes(x)); if (rest.length) S.docker("start", ...rest); };
const t = (name, run, more = {}) => ({ name, limit: 500, wholeEngine, run, async after(S) { try { await again(S, S.ran, async () => { await settings(S); await button(S, "start").click(); }); } finally { await back(S); } }, ...more });

export default [
  t("engine, Docker Desktop's or another: Cancel leaves it; Stop stops it and nothing else, Start brings it back", async (S) => {
    await own(S); S.ran = running(S); const was = id(S), others = distros(); await settings(S);
    const kind = await S.p.evaluate(() => ds.data.kind), desktop = /Docker Desktop/.test(S.docker("info", "--format", "{{.OperatingSystem}}"));
    S.same(kind, desktop ? "desktop" : process.platform !== "win32" ? "engine" : /^Alpine/.test(S.docker("info", "--format", "{{.OperatingSystem}}")) ? "own" : "wsl", "the engine is taken for"); S.must(/ runs/.test(await bar(S)), await bar(S)); await S.layout("engine-runs");
    await button(S, "stop").click(); const box = () => S.txt(".modal-back:visible"); await S.until("the question", () => S.modal(), 5); S.must(/Nothing is deleted/.test(await box()), await box());
    if (kind === "wsl") S.must(/Only this engine stops: WSL/.test(await box()), await box()); if (S.ran.length) S.must((await box()).includes(S.ran.length + " running container"), `the containers that stop are not told: ${await box()} · ${S.ran.length}: ${list(S)}`);
    await S.shot("engine-stop-question"); await S.p.locator("[data-cf=no]:visible").click(); await S.sleep(1500); S.same(id(S), was, "after Cancel:");
    await button(S, "stop").click(); await S.p.locator("[data-cf=yes]:visible").click(); await over(S, "it stops"); S.same(id(S), "", "it still answers:");
    // The settings read daemon.json in the stopped engine's own Linux, which WSL ends again by itself.
    const rest = others.filter((x) => x !== "rihtim-engine").join(); await S.until("the other WSL distributions run, and no more: " + rest, () => distros().join() === rest, 60); await S.until("the screen says so", async () => / is stopped/.test(await bar(S)) && await button(S, "start").isVisible(), 20); await S.shot("engine-stopped"); S.same(await S.p.evaluate(() => document.querySelector("#banner").dataset.kind || ""), "", "an error over the page for what the person asked for:");
    const a = Date.now(); await button(S, "start").click(); await over(S, "it starts"); S.same(id(S), was, "another engine answers:"); await S.until("the screen says so", async () => / runs/.test(await bar(S)), 20); S.same(distros().join(), others.join(), "the other WSL distributions:"); return `${kind}, started in ${Math.round((Date.now() - a) / 1000)} s`; }),
  t("engine, Docker Desktop's or another: Restart starts the containers that ran again", async (S) => {
    await own(S); const c = S.name + "-dk"; S.docker("rm", "-f", c); S.docker("run", "-d", "--name", c, "busybox:1.37.0", "sleep", "100000"); const at = () => S.docker("inspect", "-f", "{{.State.Status}} {{.State.StartedAt}}", c), was = at(), e = id(S); S.must(/^running/.test(was), was);
    await settings(S); await S.until("the list has it", () => S.p.evaluate((n) => dk.containers.some((x) => x.name === n), c), 20);
    await S.idle(120); // the scenario before leaves "Start again after Docker restarted" behind, and an engine at work refuses a restart
    S.ran = running(S); const names = Object.fromEntries(S.ran.map((x) => [x, S.docker("inspect", "-f", "{{.Name}} {{.Config.Image}}", x)])); // only now: that task still starts and ends some
    await button(S, "restart").click(); S.must(await S.p.locator("#ds-again").isChecked(), "they would stay stopped"); await S.shot("engine-restart-question"); await S.p.locator('[data-ds-ask="go"]').click(); await over(S, "it restarts");
    S.same(id(S), e, "another engine answers:"); S.must(/^running/.test(at()) && at() !== was, `${was} → ${at()}`); const up = running(S); S.same(S.ran.filter((x) => !up.includes(x)).map((x) => names[x]).join(), "", `containers that stayed stopped (now ${list(S)}):`); S.docker("rm", "-f", c); }),
  t("engine, Docker Desktop's or another: daemon.json as saved is the one the engine reads", async (S) => {
    await own(S); S.ran = running(S); await settings(S); const labels = () => S.docker("info", "--format", "{{json .Labels}}"), text = () => S.p.locator("#ds-daemon").inputValue(), was = await text();
    const save = async (v) => { await S.p.locator("#ds-daemon").fill(v); await S.p.locator("[data-ds-apply]:visible").first().click(); await S.p.locator('[data-ds-ask="go"]').click(); await over(S, "it restarts with the change"); };
    await S.p.locator("#ds-daemon").fill("{ bozuk"); await S.p.locator("[data-ds-apply]:visible").first().click(); await S.until("the fault is told", async () => (await S.toasts()).some((x) => /Not changed/.test(x)), 20); S.must(!await S.p.locator('[data-ds-ask="go"]').count(), "a broken one would be written");
    try { await save(JSON.stringify({ ...JSON.parse(was || "{}"), "log-opts": { "max-size": "10m", "max-file": "3" }, labels: ["rihtim.deneme=ı42"] }, null, 2)); await S.until("the log rotation in it is seen", async () => !/has no log-opts/.test(await S.txt()), 60); S.must(/rihtim\.deneme=ı42/.test(labels()), "the engine has not read it: " + labels()); }
    finally { await save(was.trim() || "{}"); } S.must(!/rihtim\.deneme/.test(labels()), "it is still there"); }),
  // What happened on 2026-12-26: the list came from the engine in Ubuntu, and Stop went to Docker Desktop.
  t("engine beside Docker Desktop: connected to one in WSL, Stop leaves Docker Desktop, and the screen tells of the two", async (S) => {
    const DD = ["--context", "desktop-linux"], desktop = id({ docker: (...a) => S.docker(...a) }, ...DD); S.must(desktop, "Docker Desktop does not run"); await as(S, { DOCKER_HOST: process.env.RIHTIM_SECOND_ENGINE }); S.ran = [];
    const desk = () => { const h = process.env.DOCKER_HOST; delete process.env.DOCKER_HOST; try { return id(S, ...DD); } finally { process.env.DOCKER_HOST = h; } }, was = id(S), others = distros(); S.must(was && was !== desktop, "no second engine: " + was); S.same(desk(), desktop);
    await S.nav("docker"); await S.rowTab('data-dk-tab="overview"'); await S.until("the two are told on the overview", () => S.p.locator('[data-dk-note="desktop-too"]').count(), 30); await S.layout("engine-two"); await settings(S); S.must(await S.p.locator('[data-dk-note="desktop-too"]').count(), "not told beside Stop"); S.must(/Docker in \S+ runs/.test(await bar(S)), await bar(S));
    await button(S, "stop").click(); S.must(/Docker Desktop if it runs, stay/.test(await S.txt(".modal-back:visible")), "what stays is not told"); await S.shot("engine-two-stop"); await S.p.locator("[data-cf=yes]:visible").click(); await over(S, "it stops");
    S.same(id(S), "", "it still answers:"); S.same(desk(), desktop, "Docker Desktop:"); S.same(distros().join(), others.join(), "the WSL distributions:"); await button(S, "start").click(); await over(S, "it starts"); S.same(id(S), was, "another engine answers:"); S.same(desk(), desktop, "Docker Desktop:"); },
    { unless: () => !process.env.RIHTIM_SECOND_ENGINE && "needs Docker Desktop and an engine in WSL (RIHTIM_SECOND_ENGINE)" }),
];
