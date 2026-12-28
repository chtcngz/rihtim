// The Performance screen and a service's Performance tab. What the screen says is held against PostgreSQL
// itself (psql in the container) and Docker. The clients are containers of the test's own that count as
// the workspace's services by their labels; Rıhtım leaves such one-off containers out of its status.
import net from "node:net";
const IMAGE = "postgres:16.6-alpine";
const network = (S) => S.docker("inspect", "-f", "{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}", S.ctn("db")).split(" ")[0];
const client = (S, name, service, command, { user = "demo" } = {}) => {
  S.docker("rm", "-f", `${S.name}-pm-${name}`);
  const id = S.docker("run", "-d", "--init", "--name", `${S.name}-pm-${name}`, "--network", network(S), "--label", "com.docker.compose.project=" + S.name, "--label", "com.docker.compose.service=" + service, "--label", "com.docker.compose.oneoff=True",
    "-e", "PGHOST=db", "-e", "PGUSER=" + user, "-e", "PGPASSWORD=demo", "-e", "PGDATABASE=shop", "--entrypoint", "sh", IMAGE, "-c", command);
  S.must(/^[0-9a-f]{64}$/.test(id), "no client: " + id);
};
const idle = (n) => `for i in $(seq ${n}); do (echo "select 1;"; sleep 900) | psql -Xq >/dev/null & done; wait`;
const gone = (S) => { for (const n of S.docker("ps", "-a", "--filter", `name=${S.name}-pm-`, "--format", "{{.Names}}").split(/\s+/).filter(Boolean)) S.docker("rm", "-f", n); };
// The clients made here: psql in a container of its own, not datacc and not the psql that asks.
const others = "backend_type='client backend' and client_addr is not null and application_name in ('psql', 'ide')";
const count = (S, where = "true") => Number(S.psql(`select count(*) from pg_stat_activity where ${others} and ${where}`));
const total = (S) => S.psql("select count(*) from pg_stat_activity where backend_type='client backend' and pid<>pg_backend_pid() and application_name<>'rihtim'");
const screen = async (S, tab = "services") => { await S.nav("performance"); await S.p.locator(`[data-pm-tab="${tab}"]`).first().click(); await S.sleep(300); };
const say = async (S) => (await S.txt()).replace(/\s*\|\s*/g, " ");
const row = (S, name) => S.p.locator(`[data-pm-row="${name}"]`).innerText().then((t) => t.split(/\n+/).map((x) => x.trim()).filter(Boolean));
const line = (S) => S.p.locator(".pm-watch").innerText();
const detail = (S) => S.p.locator("dialog.pm-dlg").innerText();
const shut = async (S) => { if (await S.p.locator("dialog.pm-dlg").count()) await S.p.locator("[data-pm-close]").click(); };
// One leaves its transaction open with a lock, the other waits for it.
const block = async (S) => {
  client(S, "left", "api", `(echo "begin; update musteri set bakiye=bakiye where id=1; select 'gizli-deger';"; sleep 900) | psql -Xq`);
  await S.until("a transaction is open", () => count(S, "state='idle in transaction'") === 1);
  client(S, "wait", "yazar", `psql -Xqc "update musteri set bakiye=bakiye where id=1"`);
  await S.until("one waits", () => count(S, "wait_event_type='Lock'") === 1);
};
const full = async (S) => { client(S, "many", "api", idle(82)); await S.until("82 are open", () => count(S) >= 82, 40); };
const task = async (S, button) => { await S.p.locator(button).click(); if (await S.p.locator(".cf-modal").count()) await S.p.locator('[data-cf="yes"]').click(); await S.sleep(800); await S.idle(90); const t = await S.p.evaluate(async () => (await api().Tasks()).find((x) => /^Query statistics/.test(x.title))); S.must(t && !t.error, "the task: " + JSON.stringify(t?.error)); };
const loaded = (S) => S.psql("select current_setting('shared_preload_libraries')||'/'||(select count(*) from pg_extension where extname='pg_stat_statements')");
const off = async (S) => { if (loaded(S) === "/0") return; S.psql("select pg_stat_statements_reset()"); S.psql("drop extension if exists pg_stat_statements"); S.psql("alter system reset shared_preload_libraries"); S.docker("restart", S.ctn("db")); await S.until("db answers", () => count(S) >= 0, 30); };
const top = async (S) => { await screen(S, "queries"); await S.p.locator('[data-pm-sub="top"]').click(); };

export default [
  { name: "services: CPU, memory and connections are what Docker and PostgreSQL say", async run(S) {
    client(S, "three", "api", idle(3)); await S.until("three are open", () => count(S) === 3); await screen(S);
    const cells = await S.until("api has 3", async () => { const r = await row(S, "api"); return r[3] === "3" && r; }, 12);
    S.must(/^[\d.]+%$/.test(cells[1]) && /^[\d.]+ [KMG]B$/.test(cells[2]), "CPU and memory: " + cells);
    S.must((await row(S, "redis"))[3] === "–", "redis has no connection to PostgreSQL");
    S.same((await S.p.locator("[data-pm-row]").count()), await S.p.evaluate(() => state.services.filter((s) => s.where !== "off" && s.enabled && (s.gateway || !s.generated)).length), "a row for each service");
    S.docker("rm", "-f", S.name + "-pm-three"); await S.until("they are gone from the screen too", async () => (await row(S, "api"))[3] === "–", 12);
  }, after: gone },
  { name: "connections: the sum and each service's part are PostgreSQL's own numbers", async run(S) {
    client(S, "five", "api", idle(5)); client(S, "two", "yazar", idle(2)); await S.until("seven are open", () => count(S) === 7); await screen(S, "connections");
    await S.until("the server's own sum", async () => { const n = total(S); return new RegExp(`\\b${n} / 100 connections open`).test(await say(S)); }, 12);
    const rows = await S.p.locator(".pm-row.c2:not(.h)").allInnerTexts(); S.must(rows.some((r) => /^api\s+5\s+–\s+5\s/.test(r)) && rows.some((r) => /^yazar\s+2\s+–\s+2\s/.test(r)), rows.join(" ;; "));
  }, after: gone },
  { name: "services: a click on a column puts the largest first, another click puts them back", async run(S) {
    client(S, "six", "yazar", idle(6)); client(S, "two", "api", idle(2)); await S.until("eight are open", () => count(S) === 8); await screen(S); await S.until("yazar has 6", async () => (await row(S, "yazar"))[3] === "6", 12);
    const names = () => S.p.locator("[data-pm-row]").evaluateAll((l) => l.map((e) => e.dataset.pmRow)), was = (await names()).join();
    await S.p.locator('[data-pm-sort="connections"]').click(); S.same((await names()).slice(0, 2).join(), "yazar,api", "the most connections first");
    await S.p.locator('[data-pm-sort="connections"]').click(); S.same((await names()).join(), was, "the usual order");
  }, after: async (S) => { await S.p.evaluate(() => { PM.sort = ""; }); gone(S); } },
  { name: "connections: the bar has a part for each thing they do", async run(S) {
    client(S, "three", "api", idle(3)); client(S, "left", "api", `(echo "begin; select 1;"; sleep 900) | psql -Xq`); await S.until("four are open", () => count(S) === 4); await screen(S, "connections");
    const parts = () => S.p.locator(".pm-row.c2").filter({ hasText: /^api/ }).locator(".pm-parts i").evaluateAll((l) => l.map((e) => e.className + e.title.split(": ")[1]).join());
    await S.until("three idle, one left open", async () => await parts() === "idle3,left1", 20);
  }, after: gone },
  { name: "connections: a warning before they run out, and none after", limit: 90, async run(S) {
    await full(S); await screen(S); await S.until("the warning", async () => /running out: \d\d \/ 100\. api opened the most, 82 of them idle/.test(await line(S)), 15);
    await S.p.locator(".pm-watch button").click(); S.must(/8\d\s*\/ 100/.test(await say(S)), "Show opens the connections"); gone(S);
    await S.until("the warning goes", async () => /Nothing needs attention/.test(await line(S)), 15);
  }, after: gone },
  { name: "who waits for whom: told, shown in detail, and gone once it ends", limit: 90, async run(S) {
    await block(S); await screen(S); await S.until("it is told", async () => /^api has kept a transaction open for .* yazar waits for it\./.test(await line(S)), 15);
    const y = await row(S, "yazar"); S.must(/waits/.test(y.join(" ")) && /update musteri/.test(y.join(" ")), "the query beside its time: " + y);
    await S.p.locator(".pm-watch button").click(); await S.until("it is told as left open", async () => /Left open/.test(await detail(S)), 12); const d = await detail(S); // after some seconds only
    S.must(/Left open/.test(d) && /Who waits for whom/.test(d) && /earlier one may have taken the lock/.test(d), d); S.must(!/gizli-deger/.test(d) && /select \?/.test(d), "a value is shown: " + d);
    await S.p.locator("dialog.pm-dlg [data-pm-values]").click(); await S.until("the values, asked for", async () => /gizli-deger/.test(await detail(S)), 10);
    S.docker("rm", "-f", S.name + "-pm-left"); await S.until("it says that it ended", async () => /It has ended/.test(await detail(S)), 12); await shut(S);
    await S.until("nothing is left to look at", async () => /Nothing needs attention/.test(await line(S)), 12);
    await S.nav("activity"); await screen(S, "queries"); S.must(/values in the queries are hidden/.test(await say(S)), "the values stay shown after the screen was left");
  }, after: async (S) => { await shut(S); gone(S); } },
  { name: "queries: what runs now, the one that waits under the one it waits for", limit: 60, async run(S) {
    await block(S); await screen(S, "queries"); await S.p.locator('[data-pm-sub="now"]').click();
    const r = await S.until("both", async () => { const t = await S.p.locator("button.pm-row.c3").allInnerTexts(); return t.length === 2 && /left open/.test(t[0]) && t; }, 15);
    S.must(/^api/.test(r[0]) && /left open/.test(r[0]) && /^yazar/.test(r[1]) && /↳/.test(r[1]) && /waits for api/.test(r[1]), r.join(" ;; "));
  }, after: gone },
  { name: "statistics: turned on, counted right, split by user, cleared and turned off", limit: 170, async run(S) {
    await off(S); const rows = S.psql("select count(*) from siparis"), started = S.docker("inspect", "-f", "{{.State.StartedAt}}", S.ctn("db"));
    await top(S); await S.until("it says what turning on does", async () => /db restarts once/.test(await say(S)), 12); await task(S, '[data-pm-stats="on"]');
    S.same(loaded(S), "pg_stat_statements/1", "in PostgreSQL"); S.must(started !== S.docker("inspect", "-f", "{{.State.StartedAt}}", S.ctn("db")), "the database did not restart"); S.same(S.psql("select count(*) from siparis"), rows, "the data");
    S.psql("do $$ begin if not exists (select from pg_roles where rolname='ayri') then create role ayri login password 'demo'; end if; end $$; grant select on siparis to ayri");
    client(S, "own", "web", `for i in 1 2 3 4 5 6 7; do psql -Xqc "select count(*) from siparis where tutar > 4242"; done >/dev/null; ${idle(1)}`, { user: "ayri" });
    client(S, "shared", "api", idle(1)); client(S, "shared2", "yazar", idle(1));
    const line7 = () => S.p.locator("button.pm-row.c4").filter({ hasText: "tutar > $1" }).innerText();
    await S.until("7 times, by web", async () => /web\s+7\s/.test(await line7()), 25); S.same(S.psql("select sum(calls) from pg_stat_statements where query like '%tutar > $1%' and query not like '%calls%'"), "7", "PostgreSQL's count");
    S.must(!/4242|password|create role/i.test(await say(S)), "a value or a password is shown");
    await S.open("web"); await S.tab("perf"); await S.until("its own list", async () => /a user of its own/.test(await say(S)) && /tutar > \$1/.test(await say(S)), 15);
    await S.open("api"); await S.tab("perf"); await S.until("api shares its user with yazar", async () => /cannot be told apart/.test(await say(S)) && /same user as [^.]*\byazar\b/.test(await say(S)) || console.log((await say(S)).slice(-500)), 15);
    await top(S); await S.p.locator("[data-pm-reset]").click(); await S.p.locator('[data-cf="yes"]').click(); await S.until("the sums start again", async () => !await S.p.locator("button.pm-row.c4").filter({ hasText: "tutar > $1" }).count(), 15);
    await task(S, '[data-pm-stats="off"]'); S.same(loaded(S), "/0", "nothing is left in PostgreSQL"); S.same(S.psql("select count(*) from siparis"), rows, "the data");
  }, after: async (S) => { gone(S); await off(S); S.psql("drop owned by ayri; drop role ayri"); } },
  { name: "a service's page: its connections in the head, and a click opens the tab", async run(S) {
    await S.p.evaluate(() => { for (const p of panelList()) panelClose(p.id); }); // datacc, opened by an earlier test, lies over db's page
    client(S, "four", "api", idle(4)); await S.until("four are open", () => count(S) === 4); await screen(S); await S.until("4", async () => (await row(S, "api"))[3] === "4", 12);
    await S.p.locator('[data-pm-service="api"]').first().click(); await S.until("the tab", async () => /4 idle/.test(await say(S)), 10); await S.tab("env");
    const fact = S.p.locator("#main .head [data-tab=perf]"); S.same(await fact.innerText(), "4", "in the head"); await fact.click(); S.must(/Running now/.test(await say(S)), "the tab is open");
    await S.open("db"); await S.tab("perf"); await S.until("the server's own page says how many of how many", async () => (await say(S)).includes(`${total(S)} of 100 open`), 12);
  }, after: gone },
  { name: "requests per minute and their time are what was sent", limit: 90, async run(S) {
    S.scope = await S.p.evaluate(async () => ({ Root: state.workspace.root, Project: state.workspace.project, Context: (await api().ActiveDockerContext()).id }));
    const was = await S.p.evaluate((s) => api().StudioManagement(s), S.scope);
    S.was = was.Store; if (!was.Store.Current.Access) await S.p.evaluate(([s, r, p]) => api().StudioApply(s, r, { ...p, Access: true }), [S.scope, was.Store.Revision, was.Store.Current]);
    await S.until("the gateway answers", () => fetch(S.gw() + "/api/").then((r) => r.ok), 30); await screen(S); await S.sleep(2500);
    const before = Number((await row(S, "api"))[5]) || 0; for (let i = 0; i < 12; i++) await fetch(S.gw() + "/api/");
    await S.until("12 more", async () => { const r = await row(S, "api"); return Number(r[5]) >= Math.max(12, before) && /\d (ms|s)$/.test(r[6]); }, 20);
  }, after: async (S) => { if (S.was && !S.was.Current.Access) await S.p.evaluate(async ([s, p]) => api().StudioApply(s, (await api().StudioManagement(s)).Store.Revision, p), [S.scope, S.was.Current]); } },
  { name: "a service that runs in the IDE has the connections of its program", limit: 90, async run(S) {
    S.docker("exec", S.ctn("db"), "sh", "-c", "sed -i '1i host all demo all trust' $PGDATA/pg_hba.conf"); S.psql("select pg_reload_conf()");
    // This program is the service: it listens on api's local port, and speaks to the database's published one.
    S.ide = [await new Promise((ok, no) => { const s = net.createServer(() => {}).listen(18099, "0.0.0.0", () => ok(s)).on("error", no); })];
    for (let i = 0; i < 3; i++) { const c = net.connect(18432, "127.0.0.1"); await new Promise((ok, no) => c.once("connect", ok).once("error", no)); const b = Buffer.from("\0\0\0\0\0\x03\0\0user\0demo\0database\0shop\0application_name\0ide\0\0", "latin1"); b.writeInt32BE(b.length); c.write(b); c.on("data", () => 0).on("error", () => 0); S.ide.push(c); }
    await S.until("three are open", () => count(S) === 3); await screen(S, "connections");
    await S.until("api, IDE, 3", async () => /api IDE 3\b/.test(await say(S)), 15);
  }, after: async (S) => { for (const x of S.ide || []) x.destroy ? x.destroy() : x.close(); S.ide = null; S.docker("exec", S.ctn("db"), "sed", "-i", "/^host all demo all trust$/d", "/var/lib/postgresql/data/pg_hba.conf"); S.psql("select pg_reload_conf()"); await S.until("api is back in Docker", () => S.docker("inspect", S.ctn("api"), "--format", "{{.State.Status}}") === "running", 60); } },
  { name: "it reads only while it is looked at, and leaves no connection behind", limit: 60, async run(S) {
    const reads = async (ms) => { const at = await S.p.evaluate(() => { const n = window.go.main.App; if (!n.PerfRead.count) { const f = n.PerfRead; const g = (...a) => { g.count++; return f(...a); }; g.count = 1; n.PerfRead = g; } return n.PerfRead.count; }); await S.sleep(ms); return await S.p.evaluate(() => window.go.main.App.PerfRead.count) - at; };
    await screen(S); const seen = await reads(9000); S.must(seen >= 2 && seen <= 5, seen + " reads in 9 s"); await S.nav("activity"); await S.sleep(2500); S.same(await reads(7000), 0, "reads on another screen");
    S.same(S.psql("select count(*) from pg_stat_activity where application_name='rihtim'"), "0", "connections of Rıhtım");
  } },
  ...[["no", async () => {}], ["little", block], ["much", async (S) => { await block(S); await full(S); }]].map(([kind, make]) => ({ name: `layout with ${kind} data: every tab, narrow to wide`, limit: 150, async run(S) {
    await make(S); for (const t of ["services", "connections", "queries"]) { await screen(S, t); if (t === "queries") await S.p.locator('[data-pm-sub="now"]').click(); await S.sleep(2600); await S.layout(`performance-${t}-${kind}`); }
    if (kind !== "no") { await S.p.locator("button.pm-row.c3").first().click(); await S.layout(`performance-detail-${kind}`); await shut(S); }
    await S.open("api"); await S.tab("perf"); await S.sleep(2600); await S.layout(`performance-service-${kind}`);
  }, after: async (S) => { await shut(S); gone(S); } })),
  { name: "the table stays where it is whatever happens", limit: 90, async run(S) {
    const at = async () => JSON.stringify(await S.p.evaluate(() => [".pm-row.c1.h", '[data-pm-row="api"]', '[data-pm-row="db"]'].map((q) => { const r = document.querySelector(q).getBoundingClientRect(); return [r.x, r.y, r.width, r.height].map(Math.round); })));
    await screen(S); await S.sleep(2500); const a = await at(); await block(S); await S.until("the warning", async () => /waits for it/.test(await line(S)), 15); S.same(await at(), a, "with a warning"); await full(S); await S.sleep(3000); S.same(await at(), a, "with 82 connections");
  }, after: gone },
];
