// datacc's SSH tunnel with a private key: to PostgreSQL, Redis, Kafka and NATS on a network that only the SSH server is on
// too, so whatever answers came through it.
import { seed } from "./kafka-nats.mjs";
const N = (S, k) => `${S.name}-ssh-${k}`, inner = (S) => S.name + "-ssh-ic";
const SERVERS = {
  postgres: ["postgres:16.6-alpine", ["-e", "POSTGRES_USER=demo", "-e", "POSTGRES_PASSWORD=gizli", "-e", "POSTGRES_DB=shop"], [], (S, n) => S.docker("exec", n, "pg_isready", "-h", "127.0.0.1").includes("accepting")],
  redis: ["redis:7.4.1-alpine", [], ["redis-server", "--requirepass", "gizli"], (S, n) => /PONG/.test(S.docker("exec", n, "redis-cli", "-a", "gizli", "ping"))],
  // It names itself by a name that only its own network knows.
  kafka: ["apache/kafka-native:3.9.0", Object.entries({ KAFKA_NODE_ID: "1", KAFKA_PROCESS_ROLES: "broker,controller", KAFKA_LISTENERS: "PLAINTEXT://:9092,CONTROLLER://:9093", KAFKA_ADVERTISED_LISTENERS: "PLAINTEXT://ic-kafka:9092", KAFKA_CONTROLLER_LISTENER_NAMES: "CONTROLLER", KAFKA_LISTENER_SECURITY_PROTOCOL_MAP: "CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT", KAFKA_CONTROLLER_QUORUM_VOTERS: "1@localhost:9093", KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR: "1" }).flatMap(([k, v]) => ["-e", k + "=" + v]), [], (S, n) => /Kafka Server started/.test(S.docker("logs", n))],
  nats: ["nats:2.10", [], ["-js"], (S, n) => /Server is ready/.test(S.docker("logs", n))],
};
const clean = (S) => { for (const k of ["gecit", ...Object.keys(SERVERS)]) S.docker("rm", "-fv", N(S, k)); S.docker("network", "rm", inner(S)); S.fs.rmSync(S.at("out", "ssh"), { recursive: true, force: true }); };
const drop = async (S) => { await S.p.keyboard.press("Escape"); await S.p.evaluate(() => { for (const p of panelList()) panelClose(p.id); }); S.f = null; S.dcOf = null; await S.sleep(400); clean(S); };
/** The server `kind` behind an SSH server that takes a key only; the key files are beside the test's results. */
const behind = async (S, kind) => {
  clean(S); const gate = N(S, "gecit"), [image, opt, cmd, ready] = SERVERS[kind], n = N(S, kind);
  const outer = S.docker("inspect", "-f", "{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}", S.ctn("db")).trim().split(/\s+/)[0];
  S.docker("network", "create", "--internal", inner(S)); S.docker("run", "-d", "--name", n, "--network", inner(S), "--network-alias", "ic-" + kind, ...opt, image, ...cmd);
  S.docker("run", "-d", "--name", gate, "--network", outer, "-e", "USER_NAME=gecit", "linuxserver/openssh-server:latest"); S.docker("network", "connect", inner(S), gate);
  const sh = (c) => S.docker("exec", gate, "sh", "-c", c), up = () => S.until("the SSH server", () => /:2222/.test(sh("netstat -ltn")), 90); await up();
  sh("cd /tmp && ssh-keygen -q -t ed25519 -N '' -f acik && ssh-keygen -q -t rsa -b 2048 -N 'anahtar parolası' -f kilitli && ssh-keygen -q -t ed25519 -N '' -f yabanci && mkdir -p /config/.ssh && cat acik.pub kilitli.pub >> /config/.ssh/authorized_keys && chown -R gecit /config/.ssh && chmod 700 /config/.ssh && chmod 600 /config/.ssh/authorized_keys && sed -i 's/^#*AllowTcpForwarding.*/AllowTcpForwarding yes/' /config/sshd/sshd_config");
  S.docker("restart", gate); await up(); await S.until(kind + " is ready", () => ready(S, n), 60);
  const dir = S.at("out", "ssh"); S.fs.mkdirSync(dir, { recursive: true }); for (const k of ["acik", "acik.pub", "kilitli", "yabanci"]) S.docker("cp", `${gate}:/tmp/${k}`, S.path.join(dir, k)); S.fs.writeFileSync(S.path.join(dir, "putty.ppk"), "PuTTY-User-Key-File-3: ssh-ed25519\n");
  return { gate, n, key: (k) => S.path.join(dir, k), at: "ic-" + kind };
};
/** Fills in the SSH part of a form; the key comes from its file. */
const tunnel = async (box, t, key, phrase) => {
  await box.getByLabel("Connect through an SSH tunnel").check(); await box.locator("#sshHost").fill(t.gate); await box.locator("#sshPort").fill("2222"); await box.locator("#sshUser").fill("gecit"); await box.locator("#sshAuth").selectOption("key"); await file(box, t, key); if (phrase) await box.locator("#sshPassphrase").fill(phrase);
};
/** By the button and Windows' own dialog, where there is one. */
const choose = async (S, box, t, k) => { if (process.platform !== "win32") return file(box, t, k); await box.locator("label.btn").filter({ hasText: /Choose file/ }).click(); const said = await S.windows("choose", t.key(k)); S.must(/^closed/.test(said), "the dialog: " + said); };
const file = (box, t, k) => box.getByLabel("Private key file").setInputFiles(t.key(k));
/** What a successful test says; the version of the last connection stands there before it. */
const ok = (box) => box.locator(".ds-test-status.ok").innerText({ timeout: 500 }).catch(() => "");
const trust = async (f) => { const a = f.locator("[role=alertdialog]"); await a.waitFor({ timeout: 20000 }); await a.getByRole("button", { name: "Trust and connect" }).click(); await a.waitFor({ state: "hidden" }); };
/** The form of a connection, over the screen of a broker. */
const form = async (S, k) => { const f = await S.datacc(k); await f.locator("button:visible").filter({ hasText: /Connection settings/ }).first().click(); const box = f.locator("form.gate-card"); await box.waitFor(); return { f, box }; };
const panel = (S, k) => S.until(k + "'s screen", () => S.p.frames().filter((x) => x.url().includes("panels/" + k) && !x.isDetached()).pop(), 30);
/** Without the tunnel the server must not be there: the test would prove nothing. */
const alone = (S, t, port) => S.must(!/open|succeeded/.test(S.docker("exec", S.ctn("yazar"), "sh", "-c", `nc -zv -w 2 ${t.at} ${port} 2>&1`)), t.at + " is reached without the SSH server");
const s = (name, kind, run) => ({ name, limit: 220, after: drop, run: async (S) => run(S, await behind(S, kind)) });

export default [
  s("SSH tunnel with a key file: what is no key or the wrong one is told, then PostgreSQL answers", "postgres", async (S, t) => {
    alone(S, t, 5432); S.f = null; const f = await S.datacc("db"); await f.locator("[title*='Data Sources']:visible, [title^='Data Source Properties']:visible").first().click(); const box = f.locator(".modal-backdrop").first();
    await box.locator(".ds-host-port-row input").first().fill(t.at); await box.locator("input[type=password]:visible").fill("gizli"); await box.getByRole("tab", { name: "SSH", exact: true }).click(); await tunnel(box, t, "yabanci");
    const why = box.locator(".form-error"); await file(box, t, "putty.ppk"); await S.until("a PuTTY key is told", async () => /putty\.ppk: .*PuTTYgen/.test(await why.first().innerText()), 5); await file(box, t, "acik.pub"); await S.until("a public key is told", async () => /acik\.pub: .*public key/.test(await why.first().innerText()), 5); await S.layout("ssh-key-form", null, { frame: f });
    await file(box, t, "yabanci"); await S.until("the message goes", async () => !await why.count(), 5); const test = () => box.locator("button:visible").filter({ hasText: /Test Connection/ }).click(), said = async (what, re) => { await test(); await S.until(what, async () => re.test(await box.locator(".ds-test-error").innerText().catch(() => "")), 20); };
    await test(); await trust(f); await S.until("a key the server does not take is told", async () => /refused the user gecit with this private key/.test(await box.locator(".ds-test-error").innerText().catch(() => "")), 20); await S.shot("ssh-key-refused");
    await choose(S, box, t, "kilitli"); await said("a passphrase is asked for", /protected: enter its passphrase/); await box.locator("#sshPassphrase").fill("yanlis"); await said("a wrong passphrase is told", /passphrase does not open/); await box.locator("#sshPassphrase").fill("anahtar parolası"); await test(); await S.until("PostgreSQL answers with the locked key", async () => /PostgreSQL 16/.test(await ok(box)), 20); await S.shot("ssh-key-postgres");
    S.docker("exec", t.n, "psql", "-U", "demo", "-d", "shop", "-c", "create table tunel_tablosu as select 'İzmir'::text as sehir"); await box.getByRole("button", { name: "OK", exact: true }).click(); await box.waitFor({ state: "hidden", timeout: 20000 }); await S.until("its table is listed", async () => /tunel_tablosu/.test(await S.ft()), 20); await f.getByText("tunel_tablosu", { exact: true }).first().dblclick(); await S.until("its row", async () => /İzmir/.test(await S.ft()), 12); await S.shot("ssh-postgres");
  }),
  s("SSH tunnel with a key file: Redis is connected and a key is read", "redis", async (S, t) => {
    alone(S, t, 6379); S.docker("exec", t.n, "redis-cli", "-a", "gizli", "set", "tunel:anahtar", "İzmir"); S.f = null; const f = await S.datacc("redis"); await f.locator("[aria-label='Redis Properties'],[title^='Redis Properties']").first().click(); const m = f.locator("[role=dialog]").last();
    await m.locator("input.ds-input:not([id]):visible").nth(0).fill(t.at); await m.locator(".ds-port-input").fill("6379"); await m.locator("input[type=password]:visible").first().fill("gizli"); await m.getByText("SSH", { exact: true }).click(); await tunnel(m, t, "acik"); await S.layout("ssh-redis", null, { frame: f });
    await m.getByText("Test Connection", { exact: true }).click(); await trust(f); await S.until("Redis answers", async () => /Redis 7\.4/.test(await ok(m)), 20); await S.shot("ssh-redis-test"); await m.getByRole("button", { name: "OK", exact: true }).click(); await S.until("it is connected", async () => (await S.ft()).includes(t.at), 15);
    await f.getByRole("button", { name: "Scan", exact: true }).click(); await S.until("its key is listed", async () => /tunel:anahtar/.test(await S.ft()), 12); await f.getByText("tunel:anahtar", { exact: true }).first().click(); await S.until("its value", async () => (await f.locator("textarea:visible").evaluateAll((a) => a.map((x) => x.value))).includes("İzmir"), 10); await S.shot("ssh-redis");
  }),
  s("SSH tunnel with a key file: Kafka's broker is reached by the name only its network knows", "kafka", async (S, t) => {
    alone(S, t, 9092); S.docker("run", "--rm", "--network", inner(S), "--entrypoint", "bash", "apache/kafka:3.9.0", "-c", "B=/opt/kafka/bin; $B/kafka-topics.sh --bootstrap-server ic-kafka:9092 --create --topic t-tunel --partitions 1; echo tunelden-ğüş | $B/kafka-console-producer.sh --bootstrap-server ic-kafka:9092 --topic t-tunel");
    seed(S); S.f = null; const { f, box } = await form(S, "kafka"); await box.locator("#kafka-brokers").fill(t.at + ":9092"); await tunnel(box, t, "acik"); await S.layout("ssh-kafka", null, { frame: f }); await box.getByRole("button", { name: /^Connect to Kafka/ }).click(); await trust(f); await box.waitFor({ state: "hidden", timeout: 30000 });
    const K = await S.until("its topic", async () => { const x = await panel(S, "kafka"); return /t-tunel/.test(await x.locator("body").innerText().catch(() => "")) && x; }, 30); await K.getByText("t-tunel", { exact: true }).first().click(); await S.until("its message", async () => /tunelden-ğüş/.test(await K.locator("body").innerText()), 15); await S.shot("ssh-kafka");
  }),
  s("SSH tunnel with a key file: NATS is connected; its stream is found by the search and opened", "nats", async (S, t) => {
    alone(S, t, 4222); const api = (n, more = "") => { const b = JSON.stringify({ name: n, subjects: [n.toLowerCase() + ".>"], storage: "memory" }); return `PUB $JS.API.STREAM.CREATE.${n} ${b.length}\r\n${b}\r\n${more}`; };
    const sent = `CONNECT {"verbose":false}\r\n${api("BASKA")}${api("TUNEL_SIPARIS")}PING\r\nPUB tunel_siparis.1 9\r\nselam-tnl\r\nPING\r\n`; S.docker("run", "--rm", "--network", inner(S), "-e", "SOZ=" + Buffer.from(sent).toString("base64"), "busybox:1.37.0", "sh", "-c", `(echo "$SOZ" | base64 -d; sleep 2) | nc -w 3 ${t.at} 4222`); S.f = null; const { f, box } = await form(S, "nats"); await box.locator("#nats-host").fill(t.at); await box.locator("#nats-port").fill("4222"); await tunnel(box, t, "acik"); await S.layout("ssh-nats", null, { frame: f }); await box.getByRole("button", { name: /^Connect to NATS/ }).click(); await trust(f); await box.waitFor({ state: "hidden", timeout: 30000 });
    const P = await panel(S, "nats"); await S.until("the server's own page", async () => /JetStream|Streams/.test(await P.locator("body").innerText()), 15); await S.shot("ssh-nats");
    await f.locator('button[title^="Search Everywhere"]:visible').first().click(); await S.sleep(300); await S.p.keyboard.insertText("tunel_sip"); const hit = f.locator(".search-everywhere").getByRole("option").filter({ hasText: "TUNEL_SIPARIS" }).first(); await hit.waitFor({ timeout: 12000 }); await S.shot("ssh-nats-search"); await hit.click();
    const Q = await panel(S, "nats"); await S.until("the stream is opened", async () => (await Q.locator(".ns-title strong:visible").innerText({ timeout: 1000 }).catch(() => "")) === "TUNEL_SIPARIS", 15); await S.until("its message", async () => { const m = Q.locator(".ns-views [role=tab]:visible").filter({ hasText: /^Messages/ }).first(); if (await m.count()) await m.click(); return /selam-tnl/.test(await Q.locator("body").innerText()); }, 15); await S.shot("ssh-nats-stream");
  }),
];
