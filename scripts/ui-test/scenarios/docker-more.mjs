// Docker screens that need something of their own: an account in a registry of the test's, a container that keeps
// restarting, and a terminal in an image.
const REG = (S) => S.name + "-kayit", PORT = 18500, HOST = "localhost:" + PORT, IMAGE = HOST + "/deneme/kutu:1";
const LOGIN = "deneme:$2y$05$3rW5iynHbhSlnwf/PjyJF.Gb1h6zViQOu83aqs09o1WMO.pV1EPKW"; // deneme / deneme, of this registry alone
const go = async (S, t, filter = "") => { await S.p.keyboard.press("Escape"); await S.nav("docker"); await S.rowTab(`data-dk-tab="${t}"`); await S.sleep(700); await S.p.locator("[data-dk-refresh]").first().click(); await S.sleep(900); const q = S.p.locator("#dk-filter"); if (await q.count()) { await q.fill(filter); await S.sleep(500); } };
const row = (S, t) => S.p.locator("#main tr").filter({ hasText: t }).last();
const account = async (S, item) => { await S.p.locator("[data-sr-account]").click(); await S.p.locator(`${item}:visible`).last().click(); await S.sleep(400); };
const known = (S) => S.p.evaluate((h) => { const r = (SR.regs || []).find((r) => r.host === h); return { in: !!r?.signedIn, user: r?.user }; }, HOST);
const registry = async (S) => {
  if (!S.docker("ps", "-q", "--filter", "name=^" + REG(S) + "$")) {
    S.docker("rm", "-f", REG(S));
    S.docker("run", "-d", "--name", REG(S), "-p", `127.0.0.1:${PORT}:5000`, "-e", "REGISTRY_AUTH=htpasswd", "-e", "REGISTRY_AUTH_HTPASSWD_REALM=test", "-e", "REGISTRY_AUTH_HTPASSWD_PATH=/kim", "-e", "KIM=" + LOGIN, "--entrypoint", "sh", "registry:2.8.3", "-c", 'echo "$KIM" >/kim; exec registry serve /etc/docker/registry/config.yml');
  }
  await S.until("the registry answers", () => fetch(`http://${HOST}/v2/`).then((r) => r.status === 401), 30);
};
const form = async (S, v) => { for (const [k, x] of Object.entries(v)) await S.p.locator("#mk-f-" + k).fill(x); await S.p.locator("#mk-ok").click(); };
const screen = (S) => S.p.evaluate(() => [...document.querySelectorAll(".xterm-rows")].map((r) => [...r.children].map((d) => d.textContent).join("\n")).join("\n"));
const debugs = (S) => S.docker("ps", "-a", "--filter", "name=debug-busybox-", "--format", "{{.Names}}").split("\n").filter(Boolean);

export default [
  { name: "account: signing in to a registry, a wrong password is told, signing out after a question", limit: 110, async run(S) {
    await registry(S); await go(S, "images"); S.must(!(await known(S)).in, "already signed in to " + HOST);
    await account(S, "[data-sr-add]"); await form(S, { server: HOST, user: "deneme", password: "yanlis" });
    await S.until("the refusal", async () => /unauthorized|denied|incorrect|wrong|401/i.test(await S.p.locator("#mk-error").innerText()), 20); S.must(!(await known(S)).in, "signed in with a wrong password");
    await form(S, { password: "deneme" }); await S.until("signed in", async () => !await S.modal() && (await known(S)).user === "deneme", 20);
    await S.p.locator("[data-sr-account]").click(); await S.sleep(300); S.must(/deneme/.test(await S.p.locator("[class*=menu]:visible").last().innerText()), "the account is not in the menu"); await S.shot("docker-account"); await S.p.keyboard.press("Escape");
    // The docker command has the login too, and what it pushes is found here.
    S.docker("tag", "busybox:1.37.0", IMAGE); const push = S.docker("push", IMAGE); S.must(/digest: sha256/.test(push), "push: " + push.slice(-200));
    await go(S, "search"); await S.p.locator("#sr-term").fill("kutu"); await S.p.locator("#sr-term").press("Enter"); await S.until("the image is found in it", async () => /deneme\/kutu/.test(await S.txt()), 20);
    await account(S, `[data-sr-logout="${HOST}"]`); await S.p.locator("[data-cf=no]").click(); await S.sleep(400); S.must((await known(S)).in, "Cancel signed out");
    await account(S, `[data-sr-logout="${HOST}"]`); await S.p.locator("[data-cf=yes]").click(); await S.until("signed out", async () => !(await known(S)).in, 15);
    const again = S.docker("push", IMAGE); S.must(/denied|unauthorized|no basic auth/i.test(again), "docker is still signed in: " + again.slice(-200)); },
    async after(S) { S.docker("logout", HOST); S.docker("rm", "-fv", REG(S)); S.docker("rmi", IMAGE); await S.p.evaluate((h) => { srRemember(srAdded().filter((a) => srHost(a) !== h)); return srLoad(); }, HOST); } },
  { name: "image: a terminal in it, its own program is not started", limit: 80, async run(S) {
    const was = debugs(S); await go(S, "images", "busybox"); await row(S, "busybox").locator("[data-mk-image-menu]").click(); await S.sleep(300); await S.p.locator("[data-mk-debug]:visible").last().click();
    S.debug = await S.until("its container", () => debugs(S).find((n) => !was.includes(n)), 20); await S.until("a prompt", async () => /[#$]\s*$/.test((await screen(S)).trim()), 20); S.must(/wasnotstarted/.test((await screen(S)).replace(/\s+/g, "")), "nothing says that its program was not started");
    await S.p.locator(".xterm:visible").last().click(); await S.p.keyboard.type("echo $((6*7))-imaj\r"); await S.until("the answer", async () => /42-imaj/.test(await screen(S)), 10); await S.shot("docker-image-terminal"); },
    async after(S) { if (S.debug) S.docker("rm", "-f", S.debug); S.debug = null; } },
  { name: "container: one that keeps restarting shows how often, started by hand it counts from 0", limit: 80, async run(S) {
    const n = S.name + "-dusen", is = () => S.docker("inspect", n, "--format", "{{.State.Status}} {{.RestartCount}}"); S.docker("rm", "-f", n);
    S.docker("run", "-d", "--name", n, "--restart", "on-failure:3", "busybox:1.37.0", "sh", "-c", "sleep 1; [ -f /dur ] && exec sleep 600; exit 1");
    await S.until("Docker gave up", () => is() === "exited 3", 40); await go(S, "containers", n); const badge = row(S, n).locator(".restarts"); await S.until("the badge", async () => await badge.count() && /3/.test(await badge.innerText()), 8); await S.shot("docker-restarts");
    S.docker("cp", S.path.join(S.project, "api.env"), n + ":/dur"); await row(S, n).locator('[data-dk-act="start"]').click(); await S.until("it runs", () => is() === "running 0", 15); await S.until("the badge is gone", async () => !await badge.count(), 12); },
    after: (S) => S.docker("rm", "-f", S.name + "-dusen") },
  { name: "Docker Desktop: its disk image moves to another folder, with everything in it", wholeEngine: "moves Docker's disk", limit: 600, unless: (S) => !/Docker Desktop/.test(S.docker("info", "--format", "{{.OperatingSystem}}")) && "needs Docker Desktop", async run(S) {
    const to = S.at("disk-yeni"), folder = () => S.p.evaluate(async () => (await api().DockerStorage()).folder); S.fs.mkdirSync(to, { recursive: true }); const c = S.name + "-disk", gone = () => { S.docker("rm", "-f", c); S.docker("volume", "rm", c); }; gone(); S.docker("run", "-d", "--name", c, "-v", c + ":/v", "busybox:1.37.0", "sh", "-c", "[ -e /v/x ] || echo 42 > /v/x; exec sleep 100000"); await S.until("a container with data runs", () => S.docker("exec", c, "cat", "/v/x") === "42", 20); const was = await folder(), images = S.docker("images", "-q").split("\n").sort().join();
    await go(S, "settings"); const b = S.p.locator("[data-ds-move]"); await b.waitFor({ timeout: 20000 }); await b.click(); S.say = await S.windows("choose", to); await S.p.locator("[data-cf=no]").waitFor({ timeout: 15000 }); S.must(/every image, container and volume is in it/.test(await S.txt(".modal-back:visible")), "what happens is not told"); await S.shot("docker-disk-move"); await S.p.locator("[data-cf=no]").click(); S.same(await folder(), was, "after Cancel:");
    await b.click(); await S.windows("choose", to); await S.p.locator("[data-cf=yes]").click({ timeout: 15000 }); await S.idle(480); const now = await folder(); S.must(now.toLowerCase().startsWith(to.toLowerCase()), "the disk is in " + now);
    await S.until("the container runs again, with its data", () => S.docker("exec", c, "cat", "/v/x") === "42", 90); S.same(S.docker("images", "-q").split("\n").sort().join(), images, "the images:"); gone(); } },
];
