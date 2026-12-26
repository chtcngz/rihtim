// Always runs: what everything else stands on.
export default [
  { name: "the workspace opens with its services", async run(S) { const n = await S.p.evaluate(() => state.services.map((s) => s.name)); for (const x of ["web", "api", "db", "redis", "kafka", "nats", "yazar"]) S.must(n.includes(x), x + " is not listed"); } },
  { name: "the stack runs", limit: 110, async run(S) { if (!/^Up/.test(S.docker("ps", "--filter", "name=" + S.ctn("db"), "--format", "{{.Status}}"))) { await S.p.locator('.stack-actions button:has-text("Start"), [data-action="start-all"]').first().click(); await S.idle(100); } await S.until("db answers", () => S.psql("select 1") === "1", 40); } },
  { name: "a log is read", async run(S) { await S.open("yazar"); await S.tab("logs"); await S.until("lines", async () => /sipariş geldi/.test(await S.txt()), 15); } },
  { name: "datacc opens connected", limit: 90, async run(S) { await S.datacc("db"); await S.until("the tables", () => S.f.getByText("musteri", { exact: true }).first().isVisible(), 20); } },
];
