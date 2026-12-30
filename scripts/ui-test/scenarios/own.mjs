// Rıhtım's own Docker engine on a Windows without Docker: offered, set up, stopped, broken, brought back and removed, all from
// the window. It installs and changes WSL, so it runs only with --own-engine, on GitHub's machine: never on a computer somebody
// works on. The first test begins with no Docker; "own engine, at the end" takes it away again.
import { spawnSync } from "node:child_process"; import { existsSync, readFileSync, writeFileSync } from "node:fs"; import path from "node:path";
const wsl = (...a) => { const r = spawnSync("wsl", a, { encoding: "utf8", windowsHide: true, env: { ...process.env, WSL_UTF8: "1" } }); return ((r.stdout || "") + (r.stderr || "")).trim(); };
const up = (S) => /^\d+\./.test(S.docker("version", "--format", "{{.Server.Version}}"));
const dir = () => path.join(process.env.LOCALAPPDATA || "", "Rihtim", "engine");
/** The shell this test runs in does not know of a docker command set up meanwhile. */
const usePath = () => { const b = path.join(dir(), "bin"); if (existsSync(b) && !process.env.PATH.includes(b)) process.env.PATH += ";" + b; };
const card = (S, what) => S.p.locator(`[data-oe="${what}"]:visible`).first();
const settings = async (S) => { await S.nav("docker"); await S.rowTab('data-dk-tab="settings"'); await S.until("the engine's settings", () => S.p.evaluate(() => !!ds.data && document.querySelector("#ds-daemon") !== null), 40); await S.sleep(400); };
const over = (S, what) => S.until(what, () => S.p.evaluate(() => !ds.task && !state.tasks.some((t) => t.running && t.service === "docker engine")), 300);
const t = (name, run, more = {}) => ({ name: "own engine, " + name, limit: 300, wholeEngine: "sets up and stops an engine", run, unless: (S) => process.platform !== "win32" ? "only on Windows" : up(S) && !wsl("--list", "--quiet").includes("rihtim-engine") && "this computer has a Docker of its own", ...more });

export default [
  t("a computer without Docker whose company forbids WSL is told so before anything is installed", async (S) => {
    const rule = (...a) => { const r = spawnSync("reg", [a[0], "HKLM\\Software\\Policies\\WSL", "/v", "AllowWSL", ...a.slice(1), "/f"], { encoding: "utf8", windowsHide: true }); S.same(r.status, 0, "the rule: " + r.stderr); };
    await S.nav("docker"); await S.rowTab('data-dk-tab="containers"'); await S.until("the offer", () => S.p.locator("[data-oe-setup]:visible").count(), 30); S.same(await S.p.locator("[data-oe-found]:visible").count(), 0, "found on a computer with nothing in the way:");
    rule("add", "/t", "REG_DWORD", "/d", "0");
    try { await S.until("the rule is named", () => S.p.locator('[data-oe-found="wsl-policy"].stops:visible').count(), 30); S.same(await S.p.locator('[data-oe-setup=""]:visible').count(), 0, "the setup is still offered:"); await S.layout("own-found"); await S.shot("own-found"); S.must(!existsSync(path.join(dir(), "setup.json")), "something was set up"); } finally { rule("delete"); }
    await S.until("it is offered again by itself", () => S.p.locator('[data-oe-setup=""]:visible').count(), 30); }),
  t("a computer without Docker is offered one, and it is set up", async (S) => {
    S.must(!up(S), "there is a Docker already"); await S.nav("docker"); await S.rowTab('data-dk-tab="containers"'); await S.until("the offer", () => card(S, "offer").isVisible(), 30);
    S.must(!existsSync(path.join(dir(), "setup.json")), "something was set up without being asked for"); await S.layout("own-offer"); await S.shot("own-offer");
    await S.p.locator("[data-oe-setup]:visible").click(); await S.until("the steps", () => S.p.locator("[data-oe-step]:visible").count(), 10); await S.until("a download", () => S.p.locator('[data-oe-step="download"].doing .meter').isVisible(), 90); await S.layout("own-setup"); await S.shot("own-setup");
    const a = Date.now(); await S.until("it is set up", async () => { const why = await S.p.locator("[data-oe-why]:visible").count(); if (why) throw Error(await S.txt("[data-oe=setup]")); return S.p.evaluate(() => OE.data?.installed && !OE.data.busy); }, 500);
    usePath(); S.must(up(S), "the docker command does not find it: " + S.docker("version")); await S.until("the screen shows its containers", async () => !await S.p.locator("[data-oe]:visible").count(), 40); S.same(await S.p.evaluate(() => $("#banner").dataset.kind || ""), "", "the banner:"); await S.shot("own-runs"); return `set up in ${Math.round((Date.now() - a) / 1000)} s after the first bytes`; }, { limit: 620 }),
  t("Stop and Start are the engine's own, and its state is told in one sentence", async (S) => {
    await settings(S); S.same(await S.p.evaluate(() => ds.data.kind), "own", "it is taken for"); S.must(await card(S, "settings").isVisible(), "its card in the settings"); await S.layout("own-settings");
    await S.p.locator('[data-ds-engine="stop"]:visible').click(); await S.p.locator("[data-cf=yes]:visible").click(); await over(S, "it stops"); S.must(!up(S), "it still answers"); 
    // The settings on the screen are read again after a Stop, which wakes its Linux for a moment; WSL ends it as nobody is in it.
    await S.until("its Linux ends", () => !wsl("--list", "--running", "--quiet").includes("rihtim-engine"), 60);
    await S.rowTab('data-dk-tab="overview"'); await S.until("it is told", () => card(S, "stopped").isVisible(), 20); await S.layout("own-stopped"); await S.shot("own-stopped"); await card(S, "stopped").locator("[data-oe-start]").click(); await over(S, "it starts"); S.must(up(S), "it does not answer"); await S.until("the overview is back", async () => !await S.p.locator("[data-oe]:visible").count(), 40); }),
  t("a daemon.json Docker does not accept is named as the reason, and correcting it brings it back", async (S) => {
    await settings(S); const text = () => S.p.locator("#ds-daemon"), was = await text().inputValue(), good = JSON.stringify({ ...JSON.parse(was || "{}"), "registry-mirrors": ["https://mirror.gcr.io"] }, null, 2);
    const save = async (v) => { await text().fill(v); await S.p.locator("[data-ds-apply]:visible").first().click(); await S.sleep(800); const go = S.p.locator('[data-ds-ask="go"]'); if (await go.count()) await go.click(); await over(S, "the change is made"); };
    await save(JSON.stringify({ "no-such-setting": true })); await S.rowTab('data-dk-tab="overview"'); await S.until("why", () => S.p.locator('[data-oe-why="config"]:visible').count(), 60); await S.p.locator(".oe-said summary").click(); S.must(/no-such-setting/.test(await S.txt("[data-oe=failed]")), "what it said: " + await S.txt("[data-oe=failed]")); await S.layout("own-why"); await S.shot("own-why");
    await settings(S); await save(good); if (!up(S)) { await S.p.locator('[data-ds-engine="start"]:visible').click(); await over(S, "it starts"); } S.must(up(S), "it does not come back"); S.must(/mirror\.gcr\.io/.test(S.docker("info")), "the corrected one is not the one it reads"); }),
  t("the network is checked from the settings, and Docker's connections go through Windows when told to", async (S) => {
    await settings(S); const way = () => S.p.locator('[data-oe="network"]:visible [data-oe-way]').getAttribute("data-oe-way"); await S.until("the network's card", () => card(S, "network").isVisible(), 20);
    // As a person does: selectOption alone leaves the focus where it was, and a card with the focus in it is not drawn again.
    const choose = async (v) => { const l = S.p.locator("#oe-ways:visible"); await l.focus(); await l.selectOption(v); };
    const check = async () => { await S.p.locator("[data-oe-check]:visible").click(); await S.until("the check", async () => !await S.p.locator("[data-oe-check]:disabled").count() && await S.p.locator("[data-oe-check-code]:visible").count(), 60); return S.p.locator("[data-oe-check-code]:visible").getAttribute("data-oe-check-code"); };
    S.same(await check(), "", "Docker Hub is not reached: " + await S.txt("[data-oe=network]")); await S.layout("own-network"); await S.shot("own-network");
    await choose("windows"); await S.until("the way is by Windows", async () => await way() === "windows", 30); const r = S.docker("run", "--rm", "--pull", "always", "mirror.gcr.io/library/busybox:1.37.0", "wget", "-T", "15", "-qO-", "http://dl-cdn.alpinelinux.org/"); S.must(/<html/i.test(r), "a container does not get out by Windows: " + r);
    await S.p.locator("#oe-host:visible").fill("no-such-name.example"); S.same(await check(), "offline", "an address that is none:"); await S.shot("own-network-offline"); await S.p.locator("#oe-host:visible").fill(""); await choose("auto"); await S.until("its own way", async () => await way() === "direct", 30); }),
  t("WSL is shut down by something else: it comes back by itself, and what happened is kept", async (S) => {
    wsl("--shutdown"); await S.sleep(1500); await S.until("it is back", () => up(S), 90); await settings(S); await S.until("what happened", async () => /WSL was shut down by another program/.test(await S.txt("[data-oe=settings]")), 20); await S.shot("own-events"); }),
  // The version written down is made an older one: what runs is then offered as the newer, and there is none to go back to.
  t("an update is offered, made only after the question, and one that does not work leaves Docker as it was", async (S) => {
    const file = path.join(dir(), "setup.json"), was = JSON.parse(readFileSync(file, "utf8")), now = S.docker("version", "--format", "{{.Server.Version}}").trim(), older = now.replace(/\d+$/, (n) => n - 1);
    writeFileSync(file, JSON.stringify({ ...was, docker: older })); S.docker("run", "-d", "--name", "own-keeps", "mirror.gcr.io/library/busybox:1.37.0", "sleep", "100000");
    await S.nav("docker"); await S.rowTab('data-dk-tab="overview"'); await S.p.evaluate(() => oeLoad()); await S.until("it is told on the Docker screen", () => S.p.locator("[data-oe-new]:visible").count(), 20); await S.shot("own-new");
    await settings(S); await S.until("the offer", () => S.p.locator('[data-oe-version="offer"]:visible').count(), 20); await S.layout("own-update"); await S.shot("own-update"); await S.p.locator("[data-oe-update]:visible").click(); await S.p.locator("[data-cf=no]:visible").click(); await S.sleep(600); S.must(!JSON.parse(readFileSync(file, "utf8")).change && up(S), "it was begun after Cancel");
    await S.p.locator("[data-oe-update]:visible").click(); await S.p.locator("[data-cf=yes]:visible").click(); await S.until("the steps", () => S.p.locator('[data-oe-step="download"]:visible').count(), 20); await S.layout("own-updating"); await S.shot("own-updating"); await over(S, "it is updated");
    S.same(S.docker("version", "--format", "{{.Server.Version}}").trim(), now, "the version:"); S.same(S.docker("inspect", "-f", "{{.State.Running}}", "own-keeps").trim(), "true", "the container that ran runs:"); await settings(S); await S.until("the way back", () => S.p.locator("[data-oe-back]:visible").count(), 20); await S.shot("own-updated");
    await S.p.locator("[data-oe-back]:visible").click(); await S.p.locator("[data-cf=yes]:visible").click(); await S.sleep(1000); await over(S, "it tried"); await settings(S); await S.until("it is told that it stayed", () => S.p.locator('[data-oe-version="stayed"]:visible').count(), 20); await S.shot("own-stayed");
    S.must(up(S), "Docker does not run"); S.same(S.docker("inspect", "-f", "{{.State.Running}}", "own-keeps").trim(), "true", "the container runs after that too:"); S.docker("rm", "-f", "own-keeps"); }, { limit: 620 }),
  // The window stays open on a screen of Docker's all the while: what it reads by itself is no use.
  t("it closes when nobody uses it, the window open, and the first docker command opens it", async (S) => {
    await settings(S); const nap = S.p.locator("#oe-nap:visible"); S.same(await nap.inputValue(), "15", "what is chosen at first:"); await nap.focus(); await nap.selectOption("60"); await S.until("the choice is kept", () => S.p.evaluate(() => OE.data.status.napAfter === 60 && document.querySelector("#oe-nap").value === "60"), 20); await S.layout("own-nap"); await S.shot("own-nap");
    const running = S.docker("ps", "-q").split(/\s+/).filter((x) => /^[0-9a-f]{12}$/.test(x)); if (running.length) S.docker("stop", ...running);
    try {
      await S.rowTab('data-dk-tab="containers"'); await S.p.evaluate(() => api().OwnEngineNap(1)); await S.until("it is told that it is asleep", () => card(S, "asleep").isVisible(), 200); await S.layout("own-asleep"); await S.shot("own-asleep"); S.same(await S.p.evaluate(() => $("#banner").dataset.kind || ""), "", "the banner:");
      await S.sleep(20000); S.must(await card(S, "asleep").isVisible(), "the window opened it"); S.must(!wsl("--list", "--running", "--quiet").includes("rihtim-engine"), "its Linux still runs");
      const a = Date.now(); S.must(up(S), "a docker command does not open it"); const took = Date.now() - a; await S.until("the containers are back", async () => !await S.p.locator("[data-oe]:visible").count(), 40);
      await S.until("it is asleep again", () => card(S, "asleep").isVisible(), 200); await card(S, "asleep").locator("[data-oe-start]").click(); await over(S, "it opens"); await S.until("the containers are back after the button", async () => !await S.p.locator("[data-oe]:visible").count(), 40); return `opened in ${took} ms`;
    } finally { await S.p.evaluate(() => api().OwnEngineNap(15)); if (running.length) S.docker("start", ...running); } }, { limit: 620 }),
  t("at the end: it is removed only after the question, and the offer is back", async (S) => {
    await settings(S); await S.p.locator("[data-oe-remove]:visible").click(); S.must(/Every image, container and volume in it is deleted/.test(await S.txt(".modal-back:visible")), "what goes is not told"); await S.shot("own-remove"); await S.p.locator("[data-cf=no]:visible").click(); await S.sleep(800); S.must(up(S), "it went after Cancel");
    await S.p.locator("[data-oe-remove]:visible").click(); await S.p.locator("[data-cf=yes]:visible").click(); await S.until("it is gone", () => !existsSync(dir()) && !wsl("--list", "--quiet").includes("rihtim-engine"), 90); await S.rowTab('data-dk-tab="overview"'); await S.until("the offer", () => card(S, "offer").isVisible(), 40); }),
];
