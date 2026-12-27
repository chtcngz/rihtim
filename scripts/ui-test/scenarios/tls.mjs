// datacc over TLS to Redis, Kafka and NATS: servers of the test's own that ask for a client's certificate too. The
// certificates are made by Rıhtım's own generator.
import { createPrivateKey } from "node:crypto";
const pkcs8 = (pem) => createPrivateKey(pem).export({ type: "pkcs8", format: "pem" });
const ownNet = (S) => S.docker("inspect", S.ctn("redis"), "--format", "{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}").trim().split(" ")[0];
const name = (S, k) => `${S.name}-tls-${k}`, net = (S) => S.name + "-tls";
/** A server with its certificate: args(its name) gives docker's options and its command; /tls has ca.pem, server.crt, server.key and server.pem. */
const server = async (S, k, image, args, on = net(S)) => {
  const n = name(S, k); S.docker("rm", "-fv", n); if (on === net(S) && !S.docker("network", "ls", "-q", "--filter", `name=^${on}$`)) S.docker("network", "create", on);
  // Bridge gives an address only to a container that runs: the server waits for its files first.
  const [opt, cmd] = args(n); S.docker("create", "--name", n, "--network", on, "--entrypoint", "sh", ...opt, image, "-c", `until [ -f /tls/hazir ]; do sleep 0.2; done; exec ${cmd}`); S.docker("network", "connect", "bridge", n); const said = S.docker("start", n);
  const ip = S.docker("inspect", n, "--format", "{{.NetworkSettings.Networks.bridge.IPAddress}}"); S.must(/^\d+\./.test(ip), `${k} has no address: ${said} ${ip}`);
  const c = await S.p.evaluate(async ([n, ip]) => { const A = window.go.main.App, ca = await A.IssueRootCertificate({ cn: "deneme-kok", days: 30 }), own = (cn, sans) => A.IssueCertificate({ caCert: ca.cert, caKey: ca.key, cn, sans, days: 30 }), other = await A.IssueRootCertificate({ cn: "baska-kok", days: 30 }); return { ca: ca.cert, other: other.cert, server: await own(n, [n, ip]), client: await own("deneme-istemci", ["istemci"]) }; }, [n, ip]);
  const dir = S.at("out", "tls-" + k); S.fs.rmSync(dir, { recursive: true, force: true }); S.fs.mkdirSync(dir, { recursive: true }); const put = (f, t) => { S.fs.writeFileSync(S.path.join(dir, f), t); S.fs.chmodSync(S.path.join(dir, f), 0o644); };
  put("ca.pem", c.ca); put("server.crt", c.server.cert); put("server.key", pkcs8(c.server.key)); put("server.pem", pkcs8(c.server.key) + c.server.cert);
  S.docker("cp", dir, n + ":/tls"); S.fs.writeFileSync(S.path.join(dir, "hazir"), ""); S.docker("cp", S.path.join(dir, "hazir"), n + ":/tls/hazir"); await S.sleep(1500); S.must(S.docker("inspect", n, "--format", "{{.State.Status}}") === "running", `${k} does not run: ` + S.docker("logs", "--tail", "5", n));
  return { n, ip, ca: c.ca, other: c.other, cert: c.client.cert, key: pkcs8(c.client.key) };
};
const drop = (k) => async (S) => {
  await S.p.keyboard.press("Escape"); await S.p.evaluate(() => { for (const p of panelList()) panelClose(p.id); }); S.f = null; await S.sleep(500);
  S.docker("rm", "-fv", name(S, k)); S.docker("network", "rm", net(S)); S.fs.rmSync(S.at("out", "tls-" + k), { recursive: true, force: true });
};
const tool = async (S, open) => { await S.nav("tools"); await S.p.locator('[data-tl-tool="images"]').click(); await S.p.locator(open).first().click(); };

export const redis = [{ name: "TLS: a Redis that asks for a client's certificate, a wrong CA is refused", limit: 100, after: drop("redis"), async run(S) {
  const t = await server(S, "redis", "redis:7.4.1-alpine", () => [[], "redis-server --port 0 --tls-port 6390 --tls-cert-file /tls/server.crt --tls-key-file /tls/server.key --tls-ca-cert-file /tls/ca.pem --tls-auth-clients yes"], ownNet(S));
  await S.datacc("redis"); const f = S.f; await f.locator("[aria-label='Redis Properties'],[title^='Redis Properties']").first().click(); const m = f.locator("[role=dialog]").last(), i = m.locator("input.ds-input:not([id]):visible");
  await i.nth(0).fill(t.n); await m.locator(".ds-port-input").fill("6390"); await m.getByText("TLS / Auth", { exact: true }).click(); await m.locator("input[type=checkbox]").first().check(); const test = async () => { await m.getByText("Test Connection", { exact: true }).click(); await S.sleep(1500); const why = m.locator(".ds-test-error"); return (await m.innerText()).replace(/\s+/g, " ").split("Test Connection").pop() + (await why.count() ? await why.innerText() : ""); };
  await m.locator("#redis-tlsCa").fill(t.other); await m.locator("#redis-tlsCert").fill(t.cert); await m.locator("#redis-tlsKey").fill(t.key); let r = await test(); S.must(/certificate|unknown authority/i.test(r) && !/Redis 7/.test(r), "a wrong CA: " + r.slice(-250));
  await m.locator("#redis-tlsCa").fill(t.ca); await m.locator("#redis-tlsCert").fill(""); await m.locator("#redis-tlsKey").fill(""); r = await test(); S.must(/certificate|handshake|tls|closed|EOF|reset/i.test(r) && !/Redis 7/.test(r), "no client certificate: " + r.slice(-250));
  await m.locator("#redis-tlsCert").fill(t.cert); await m.locator("#redis-tlsKey").fill(t.key); r = await test(); S.must(/Redis 7\.4/.test(r.slice(-200)), "with all of them: " + r.slice(-250)); await S.shot("tls-redis"); await m.getByRole("button", { name: "OK", exact: true }).click(); await S.until("it is connected", async () => (await S.ft()).includes(t.n), 12);
  const seen = S.docker("exec", t.n, "redis-cli", "--tls", "--cert", "/tls/server.crt", "--key", "/tls/server.key", "--cacert", "/tls/ca.pem", "-p", "6390", "set", "tls:anahtar", "İzmir"); S.same(seen, "OK"); await f.getByRole("button", { name: "Scan", exact: true }).click(); await S.until("its key is listed", async () => /anahtar/.test(await S.ft()), 10); } }];

export const brokers = [
  { name: "TLS: a Kafka that asks for a client's certificate, a wrong CA is refused", limit: 130, after: drop("kafka"), async run(S) {
    const t = await server(S, "kafka", "apache/kafka-native:3.9.0", (n) => [Object.entries({ KAFKA_NODE_ID: "1", KAFKA_PROCESS_ROLES: "broker,controller", KAFKA_LISTENERS: "GUVENLI://:9093,CONTROLLER://:9094,IC://:9092", KAFKA_ADVERTISED_LISTENERS: `GUVENLI://${n}:9093,IC://localhost:9092`, KAFKA_INTER_BROKER_LISTENER_NAME: "IC", KAFKA_CONTROLLER_LISTENER_NAMES: "CONTROLLER", KAFKA_LISTENER_SECURITY_PROTOCOL_MAP: "CONTROLLER:PLAINTEXT,IC:PLAINTEXT,GUVENLI:SSL", KAFKA_CONTROLLER_QUORUM_VOTERS: "1@localhost:9094", KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR: "1", KAFKA_SSL_KEYSTORE_TYPE: "PEM", KAFKA_SSL_KEYSTORE_LOCATION: "/tls/server.pem", KAFKA_SSL_TRUSTSTORE_TYPE: "PEM", KAFKA_SSL_TRUSTSTORE_LOCATION: "/tls/ca.pem", KAFKA_SSL_CLIENT_AUTH: "required" }).flatMap(([k, v]) => ["-e", k + "=" + v]), "/etc/kafka/docker/run"]);
    await S.until("Kafka is up", () => /Kafka Server started/.test(S.docker("logs", t.n)), 30);
    const open = async (ca) => { await tool(S, "[data-xp-external]"); const d = S.p.locator(".xp-kafka-settings:visible").last(); await d.locator("[name=bootstrap]").fill(t.n + ":9093"); await d.locator("[name=network]").fill(net(S)); await d.locator("label", { hasText: /^mTLS$/ }).click(); await d.locator("textarea[name=ca], textarea[name=caPem]").first().fill(ca); await d.locator("textarea").nth(1).fill(t.cert); await d.locator("textarea").nth(2).fill(t.key); await d.getByRole("button", { name: "Connect", exact: true }).click(); };
    const all = async () => (await Promise.all(S.p.frames().map((x) => x.locator("body").innerText().catch(() => "")))).join("\n");
    await open(t.other); await S.until("a wrong CA is told", async () => /certificate signed by unknown authority/.test(await all()), 30); await S.shot("tls-kafka-refused"); await S.p.evaluate(() => { for (const p of panelList()) panelClose(p.id); }); await S.p.keyboard.press("Escape"); await S.sleep(600);
    await open(t.ca); const whole = async () => (await Promise.all(S.p.frames().map((x) => x.locator("body").textContent().catch(() => "")))).join("\n"); // a narrow window hides the count
    await S.until("the broker is listed", async () => /\b1 broker\b/.test(await whole()) && /mTLS/.test(await all()), 40); await S.shot("tls-kafka"); } },
  { name: "TLS: a NATS that asks for a client's certificate, a wrong CA is refused", limit: 100, after: drop("nats"), async run(S) {
    const t = await server(S, "nats", "nats:2.10-alpine", () => [[], "nats-server -js -p 4222 --tls --tlsverify --tlscert /tls/server.crt --tlskey /tls/server.key --tlscacert /tls/ca.pem"]); 
    await tool(S, "[data-xp-external-nats]"); const fr = () => S.p.locator("iframe.xp-frame:visible").last().contentFrame(), body = () => fr().locator("body").innerText().catch(() => ""); await S.until("the form", async () => /Connect to NATS/.test(await body()), 30); const f = fr();
    await f.getByLabel("Host", { exact: true }).fill(t.ip); await f.getByLabel("Port", { exact: true }).fill("4222"); await f.locator("label").filter({ hasText: /^Use TLS$/ }).locator("input").check(); const go = () => f.getByRole("button", { name: /^Connect to NATS/ }).click(), pem = (l, v) => f.getByLabel(l, { exact: true }).fill(v);
    await pem("CA certificate", t.other); await pem("Client certificate (optional)", t.cert); await pem("Client private key (optional)", t.key); await go(); await S.until("a wrong CA is told", async () => /Could not connect\. Check the address, the certificates/.test(await body()), 25);
    await pem("CA certificate", t.ca); await go(); await S.until("connected", () => S.p.frames().some((x) => /panels\/nats/.test(x.url()) && !x.isDetached()), 25); const N = S.p.frames().filter((x) => /panels\/nats/.test(x.url()) && !x.isDetached()).pop(); await S.until("the server's own page", async () => /JetStream|Streams/.test(await N.locator("body").innerText()), 15); await S.shot("tls-nats"); } },
];
