// From Docker Desktop to Rıhtım's own engine: set up beside it, images and volumes copied, tried, and Docker Desktop removed.
// It installs an engine and takes Docker Desktop off the computer, so it runs only with --own-engine, on GitHub's machine:
// never on a computer somebody works on. The tests build on each other, in this order.
import { spawnSync } from "node:child_process"; import { existsSync } from "node:fs"; import path from "node:path";
const OWN = ["-H", "npipe:////./pipe/rihtim_engine"], DD = ["-H", "npipe:////./pipe/dockerDesktopLinuxEngine"], ANY = ["-H", "npipe:////./pipe/docker_engine"];
const id = (S, where) => { const r = S.docker(...where, "info", "--format", "{{.ID}}"); return /^[\w:-]{20,}$/.test(r) ? r : ""; };
const bin = () => path.join(process.env.LOCALAPPDATA || "", "Rihtim", "engine", "bin");
const ps = (s) => { const r = spawnSync("powershell", ["-NoProfile", "-Command", s], { encoding: "utf8", windowsHide: true }); return ((r.stdout || "") + (r.stderr || "")).trim(); };
const settings = async (S) => { await S.nav("docker"); await S.rowTab('data-dk-tab="settings"'); await S.until("the engine's settings", () => S.p.evaluate(() => !!ds.data), 40); await S.sleep(400); };
const card = (S, what) => S.p.locator(`[data-ec="${what}"]:visible`).first();
const PG = "postgres:16.6-alpine", BOX = "busybox:1.37.0", db = (S) => S.name + "-move-db", odd = (S) => S.name + "-move-odd";
/** Names, modes, owners, times, links and contents of all that is in a volume. */
const FILES = "cd /d && find . | sort | while read -r f; do stat -c '%n %a %u:%g %Y' \"$f\"; readlink \"$f\"; done | sha256sum; find . -type f | sort | tr '\\n' '\\0' | xargs -0 sha256sum | sha256sum";
const files = (S, where) => S.docker(...where, "run", "--rm", "-v", odd(S) + ":/d", BOX, "sh", "-c", FILES);
const sql = (S, where, q) => S.docker(...where, "exec", db(S), "psql", "-U", "postgres", "-qtAc", q);
const COUNT = "select count(*) || ' ' || md5(string_agg(txt, ',' order by id)) from orders";
const served = (S, where) => S.until("the database answers", () => /^\d+ [0-9a-f]{32}$/.test(sql(S, where, COUNT)), 90);
const t = (name, run, more = {}) => ({ name: "beside Docker Desktop, " + name, limit: 300, wholeEngine: "sets up an engine and removes Docker Desktop", run,
  unless: (S) => process.platform !== "win32" ? "only on Windows" : !kept.id && !id(S, DD) && "needs Docker Desktop", ...more });
const kept = {};

export default [
  t("Rıhtım's engine is offered in the settings only, and set up without touching it", async (S) => {
    kept.id = id(S, DD); S.same(id(S, ANY), kept.id, "Docker Desktop has the usual address:"); kept.context = S.docker("context", "show"); kept.ran = S.docker(...DD, "ps", "-q");
    await S.nav("docker"); await S.rowTab('data-dk-tab="overview"'); await S.sleep(1500); S.must(!await S.p.locator("[data-oe]:visible").count(), "the overview speaks of another engine");
    await settings(S); await S.until("the offer", () => card(S, "offer").isVisible(), 20); await card(S, "offer").scrollIntoViewIfNeeded(); await S.layout("beside-offer"); await S.shot("beside-offer");
    const a = Date.now(); await S.p.locator("[data-ec-setup]:visible").click(); await S.until("the steps", () => S.p.locator("[data-oe-step]:visible").count(), 15); await S.shot("beside-setup");
    await S.until("it is set up", async () => { if (await S.p.locator("[data-oe-why]:visible").count()) throw Error(await S.txt("[data-oe=setup]")); return S.p.evaluate(() => OE.data?.installed && !OE.data.busy); }, 500);
    await S.until("the next steps", () => card(S, "move").isVisible(), 30); const own = id(S, OWN); S.must(own && own !== kept.id, "it does not answer: " + own);
    S.same(id(S, DD), kept.id, "Docker Desktop:"); S.same(id(S, ANY), kept.id, "the usual address:"); S.same(S.docker("context", "show"), kept.context, "the docker command's context:"); const ran = S.docker(...DD, "ps", "-q"); S.same(kept.ran.split(/\s+/).filter((x) => !ran.includes(x)).join(), "", "containers of it that stopped:");
    await card(S, "move").scrollIntoViewIfNeeded(); await S.layout("beside-move"); await S.shot("beside-move"); return `set up in ${Math.round((Date.now() - a) / 1000)} s`; }, { limit: 620 }),
  t("images and volumes are copied, a running database too, and nothing is taken from it", async (S) => {
    S.docker("rm", "-f", db(S)); S.docker("volume", "rm", db(S), odd(S));
    S.docker("run", "-d", "--name", db(S), "-e", "POSTGRES_PASSWORD=x", "-v", db(S) + ":/var/lib/postgresql/data", PG); await S.until("the database", () => sql(S, DD, "select 1") === "1" && !/shutting|starting/.test(S.docker("logs", "--tail", "1", db(S))), 90); await S.sleep(3000);
    sql(S, DD, "create table orders as select i id, md5(i::text) txt from generate_series(1,300000) i"); await served(S, DD); kept.sql = sql(S, DD, COUNT);
    S.docker("run", "--rm", "-v", odd(S) + ":/d", BOX, "sh", "-c", "cd /d && mkdir -p 'bir klasör/İĞÜŞ' many && echo ş > 'bir klasör/İĞÜŞ/ç ğ.txt' && ln -s 'bir klasör' link && ln -s /nowhere dead && dd if=/dev/urandom of=big bs=1M count=300 2>/dev/null && i=0; while [ $i -lt 3000 ]; do echo $i > many/$i; i=$((i+1)); done; chown -R 999:70 many; chmod 2750 many; chmod 600 big; touch -d '2001-02-03 04:05:06' big; chown 70:70 /d; chmod 1770 /d");
    kept.files = files(S, DD); S.must(/^[0-9a-f]{64}/.test(kept.files), kept.files);
    await settings(S); await S.p.locator("[data-ec-open]:visible").click(); await S.until("the list", () => S.p.locator("[data-ec-go]:visible").count(), 120); await S.layout("beside-list"); await S.shot("beside-list");
    for (const k of ["volume", "image"]) { const all = S.p.locator(`[data-ec-all="${k}"]`); if (!await all.isChecked()) await all.check(); await all.uncheck(); } S.must(await S.p.locator("[data-ec-go]").isDisabled(), "nothing is chosen, and it can be begun");
    for (const v of [db(S), odd(S)]) await S.p.locator(`[data-ec-pick="volume"][value="${v}"]`).check(); for (const v of [PG, BOX]) await S.p.locator(`[data-ec-pick="image"][value="${v}"]`).check();
    S.must((await S.txt("[data-ec-stops]")).includes(db(S)), "what stops is not told"); await S.shot("beside-chosen"); const a = Date.now(); await S.p.locator("[data-ec-go]").click();
    await S.until("it is shown", () => S.p.locator("[data-ec-progress=runs]:visible").count(), 30); await S.shot("beside-copying"); await S.until("it is copied", () => S.p.evaluate(() => EC.progress?.over), 280); const took = Date.now() - a;
    S.same(await S.p.evaluate(() => EC.progress.items.map((i) => i.state + (i.error || "")).join()), "done,done,done,done", "what became of them:"); await S.until("the end is told", () => S.p.locator("[data-ec-progress=over]:visible").count(), 20); await S.shot("beside-copied");
    S.same(S.docker(...DD, "inspect", "-f", "{{.State.Running}}", db(S)), "true", "the database runs in Docker Desktop again:"); await served(S, DD); S.same(sql(S, DD, COUNT), kept.sql, "its data there:"); S.same(files(S, DD), kept.files, "the files there:"); S.same(files(S, OWN), kept.files, "the files on Rıhtım's engine:");
    S.same(S.docker(...OWN, "ps", "-aq"), "", "helpers left behind:"); return `copied in ${Math.round(took / 1000)} s`; }, { limit: 620 }),
  t("copied again, what is there is neither chosen nor replaced without a question", async (S) => {
    await settings(S); await S.p.locator("[data-ec-open]:visible").click(); await S.until("the list", () => S.p.locator("[data-ec-go]:visible").count(), 120); S.must(!await S.p.locator(`[data-ec-pick="volume"][value="${odd(S)}"]`).isChecked(), "the volume is chosen"); S.must(await S.p.locator(`[data-ec-pick="image"][value="${BOX}"]`).isDisabled(), "an image that is there can be chosen");
    for (const k of ["volume", "image"]) { const all = S.p.locator(`[data-ec-all="${k}"]`); if (!await all.isChecked()) await all.check(); await all.uncheck(); } await S.p.locator(`[data-ec-pick="volume"][value="${odd(S)}"]`).check(); await S.p.locator("[data-ec-go]").click();
    await S.until("the question", () => S.p.locator("[data-cf=no]:visible").count(), 10); await S.shot("beside-replace"); await S.p.locator("[data-cf=no]:visible").click(); await S.sleep(500); S.must(await S.p.locator("[data-ec-go]:visible").count(), "Cancel closed the list"); await S.p.locator("[data-ec-close]:visible").click(); }),
  t("Rıhtım is switched to its engine and back; other programs stay with Docker Desktop", async (S) => {
    S.docker(...DD, "stop", db(S)); await settings(S); await S.p.locator('[data-ec-use="1"]:visible').click(); await S.until("it is used", () => S.p.evaluate(() => OE.data.used && !dsIsRemote()), 40);
    S.docker(...OWN, "run", "-d", "--name", db(S), "-e", "POSTGRES_PASSWORD=x", "-v", db(S) + ":/var/lib/postgresql/data", PG); await served(S, OWN); S.same(sql(S, OWN, COUNT), kept.sql, "the copied database:");
    await S.rowTab('data-dk-tab="containers"'); await S.p.locator("[data-dk-refresh]").first().click(); await S.until("the screen shows its containers alone", () => S.p.evaluate((n) => dk.containers.some((x) => x.name === n) && !dk.containers.some((x) => x.name.endsWith("-db-1")), db(S)), 40); await S.shot("beside-used"); S.same(id(S, []), kept.id, "the docker command outside:");
    await settings(S); S.same(await S.p.evaluate(() => ds.data.kind), "own", "the settings are of"); await S.layout("beside-settings"); await S.shot("beside-used-settings"); await S.until("the way back", () => S.p.locator('[data-ec-use=""]:visible').count(), 20); await S.p.locator('[data-ec-use=""]:visible').click(); await S.until("it is back", () => S.p.evaluate(() => !OE.data.used), 40);
    await settings(S); S.same(await S.p.evaluate(() => ds.data.kind), "desktop", "the settings are of"); await S.p.locator('[data-ec-use="1"]:visible').click(); await S.until("it is used again", () => S.p.evaluate(() => OE.data.used), 40); }),
  t("Docker Desktop is removed: the docker command finds Rıhtım's engine, with the data in it", async (S) => {
    const out = ps("$p = Start-Process 'C:\\Program Files\\Docker\\Docker\\Docker Desktop Installer.exe' -ArgumentList 'uninstall','--quiet' -Wait -PassThru; $p.ExitCode"); S.must(!existsSync("C:\\Program Files\\Docker\\Docker\\Docker Desktop.exe"), "it is still there: " + out); const a = Date.now();
    if (!process.env.PATH.includes(bin())) process.env.PATH += ";" + bin();
    const own = await S.until("the usual address is Rıhtım's engine's", () => { const x = id(S, []); return x && x !== kept.id && x; }, 480); S.same(id(S, OWN), own, "the engine that answers:"); await S.until("Compose and Buildx", () => /\d+\.\d+/.test(S.docker("compose", "version", "--short")) && /buildx v?\d/.test(S.docker("buildx", "version")), 120);
    await S.until("Rıhtım takes it for this computer's", () => S.p.evaluate(() => CTX.active.id === "local" && !OE.data.desktop && OE.data.installed), 60); S.same(sql(S, [], COUNT), kept.sql, "the database:"); S.same(files(S, []), kept.files, "the files:");
    S.must(!/desktop/i.test(ps("Get-Content $HOME\\.docker\\config.json -ErrorAction SilentlyContinue")), "the docker command still looks for Docker Desktop"); S.must(/Status: |up to date|newer image/i.test(S.docker("pull", "mirror.gcr.io/library/alpine:3.22")), "nothing can be pulled");
    await settings(S); S.must(!await S.p.locator("[data-ec]:visible").count(), "the way over is still shown"); await S.shot("beside-alone"); return `took over after ${Math.round((Date.now() - a) / 1000)} s`; }, { limit: 900 }),
];
