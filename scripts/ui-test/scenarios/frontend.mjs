// The Frontend tab, on three pages of the test project's profile "arayuz" with the faults people make in them, errors and slow things: magaza
// (Vue, its route stripped), yonetim (React) and eski (the same without a source map). The tests follow each other.
const url = (S, who) => S.gw() + `/${who}/`;
const relays = (S) => S.docker("ps", "-q", "--filter", "name=rihtim-page-");
const isOn = (S) => S.p.locator('.fe [role="switch"][aria-checked="true"]').count();

/** The three run, and the Frontend tab of one is open. */
const show = async (S, who = "magaza") => {
  S.pages();
  if (!S.docker("ps", "-q", "--filter", "name=^" + S.ctn("eski") + "$")) {
    if (await S.where("eski") === "off") { await S.p.locator('[data-profile="arayuz"]').first().click(); await S.sleep(800); if (await S.modal()) await S.p.locator(".modal button.primary:visible, .cf-back button:visible").last().click(); await S.idle(60); }
    for (const n of ["rapor", "magaza", "yonetim", "eski"]) if (!S.docker("ps", "-q", "--filter", "name=^" + S.ctn(n) + "$")) { await list(S, n); await S.p.locator("#main button:visible").filter({ hasText: /^\s*Start\s*$/ }).first().click(); await S.idle(60); }
  }
  await S.until(who + " answers", () => fetch(url(S, who)).then(async (r) => r.ok && /module/.test(await r.text())), 30);
  await list(S, who); await S.until("the Frontend tab", () => S.p.locator('#main [data-tab="frontend"]').count(), 25); await S.tab("frontend");
};
const list = async (S, who) => { if (!await S.p.locator(`#services [data-select="${who}"]`).count()) await S.p.locator('[data-group-toggle="open:profile:arayuz"]').click(); await S.open(who); };

/** The service's errors are collected, its list is empty and its page is open in a browser. */
const watch = async (S, who) => {
  await show(S, who);
  if (!await isOn(S)) { await S.p.locator('.fe [role="switch"]').click(); await S.until("it collects", () => isOn(S), 40); }
  await S.page2?.close(); S.page2 = await S.visit(url(S, who));
  await S.until("the page is seen", () => S.p.evaluate((n) => FE.apps[n].view.pages > 0, who), 10); await S.sleep(1500);
  await pane(S, "errors");
  if (await S.p.locator('.fe [data-fe="clear"]').count()) await S.p.locator('.fe [data-fe="clear"]').click();
  await S.until("the list is empty", async () => !await S.p.locator(".fe-problem").count(), 5);
  return S.page2;
};
const pane = (S, id) => S.p.locator(`.fe [data-fe-pane="${id}"]`).click();
/** As watch, with what is slow shown. */
const timed = async (S, who) => { const p = await watch(S, who); await pane(S, "speed"); return p; };
/** The checks of a service's page, just made. */
const checked = async (S, who) => { await show(S, who); await pane(S, "checks"); await S.p.locator('.fe [data-fe="check"]').click(); await S.until("the checks", async () => await S.p.locator('.fe [data-fe="check"]:not([disabled])').count() && await S.p.locator(".fe-good li").count(), 30); };
const checks = (S) => S.p.locator(".fe [data-check]").evaluateAll((l) => Object.fromEntries(l.map((e) => [e.dataset.check, e.innerText])));
const problems = (S) => S.p.locator(".fe-problem").evaluateAll((l) => l.map((e) => e.innerText.replace(/\s*\n+\s*/g, " | ")));
/** One problem has these words; it and the whole list are given. */
const told = (S, ...words) => S.until("told: " + words.join(" + "), async () => { const l = await problems(S), x = l.filter((t) => words.every((w) => w instanceof RegExp ? w.test(t) : t.includes(w))); if (x.length !== 1) throw Error(x.length + " of " + JSON.stringify(l)); return { it: x[0], all: l }; }, 12);
const alone = (S, r) => S.same(r.all.length, 1, "problems: " + JSON.stringify(r.all));
const t = (name, run, more = {}) => ({ name: "frontend, " + name, limit: 60, run, ...more });

export default [
  t("the tab is on services with a page, and names what it is made with", async (S) => {
    await show(S, "yonetim"); S.must(/React/.test(await S.txt(".fe")), await S.txt(".fe")); await show(S, "magaza"); S.must(/Vue/.test(await S.txt(".fe")), await S.txt(".fe"));
    for (const n of ["api", "db"]) { await S.open(n); await S.sleep(1500); S.must(!await S.p.locator('#main [data-tab="frontend"]').count(), n + " has the tab"); }
  }, { limit: 240 }),
  t("before anything is turned on, nothing is changed", async (S) => { await show(S); await pane(S, "errors"); await S.layout("frontend-off"); S.must(!relays(S), "a helper runs"); S.must(!/__rihtim/.test(await (await fetch(url(S, "magaza"), { headers: { accept: "text/html" } })).text()), "the page has the script"); }),
  t("checks: what is wrong with the build and the server, found without turning anything on", async (S) => {
    await checked(S, "magaza"); const l = await checks(S); await S.shot("frontend-checks"); await S.layout("frontend-checks");
    for (const [kind, ...words] of [["env", "VITE_API"], ["address", "http://localhost:9/odeme", "src/sepet.js:11"], ["deep", "/magaza/rihtim-check/1", "try_files"], ["compress", "KB", "gzip on;"], ["cache", "/magaza/assets/index-", "immutable"]])
      S.must(l[kind] && words.every((w) => l[kind].includes(w)), kind + ": " + JSON.stringify(l));
    S.same(Object.keys(l).length, 5, JSON.stringify(l)); S.must(!/api\.magaza\.example/.test(await S.txt(".fe")), "a variable's value is shown"); S.must(!relays(S), "a helper runs");
    const made = await S.txt(".fe-parts"); S.must(/@vue\/runtime-core[\s\S]*KB/.test(made) && /Your own code/.test(made), made);
  }),
  t("checks: with nginx set as they say, they are fine", async (S) => {
    await checked(S, "magaza"); const c = S.ctn("magaza"), conf = "/etc/nginx/conf.d/default.conf", was = S.docker("exec", c, "cat", conf);
    const said = await S.p.locator(".fe [data-check] pre").allInnerTexts(); S.same(said.length, 3, JSON.stringify(said));
    const put = (text) => { S.docker("exec", c, "sh", "-c", `echo ${Buffer.from(text).toString("base64")} | base64 -d > ${conf} && nginx -t && nginx -s reload`); };
    put(`server { listen 80; root /usr/share/nginx/html; index index.html;\n${said.join("\n")}\n}`);
    try { await S.sleep(1000); await S.p.locator('.fe [data-fe="check"]').click(); await S.until("two are left", async () => Object.keys(await checks(S)).join() === "env,address", 20); S.same(await S.p.locator(".fe-good li").count(), 4, await S.txt(".fe")); }
    finally { put(was); }
  }),
  t("turned on, it waits for the page, and a file that is missing is told", async (S) => {
    await show(S); await pane(S, "errors"); await S.p.locator('.fe [role="switch"]').click(); await S.until("it collects", () => isOn(S), 40);
    S.must(/Waiting for the page/.test(await S.txt(".fe")), await S.txt(".fe")); await S.shot("frontend-waiting");
    S.page2 = await S.visit(url(S, "magaza")); S.same(await S.page2.locator("h1").innerText(), "Mağaza"); await told(S, "Did not load", "/magaza/urunler/semaver.svg");
  }),
  t("Vue: an error is told once however often it comes, with the line of the source", async (S) => {
    const p = await watch(S, "magaza"); for (let i = 0; i < 5; i++) { await p.locator('[data-ekle="3"]').click(); await S.sleep(i === 2 ? 900 : 50); }
    const r = await told(S, "Code error", "toFixed", "src/sepet.js:6", "5 times", "sepet.push({"); alone(S, r);
  }),
  t("Vue: requests that differ in a number alone are one", async (S) => { const p = await watch(S, "magaza"); await p.locator("#siparisler").click(); alone(S, await told(S, "404", "GET /api/siparisler/10", "src/Siparisler.vue:6", "3 times")); }),
  t("Vue: a call to an address of this computer is told without its values", async (S) => {
    const p = await watch(S, "magaza"); await p.locator("#ode").click(); const r = await told(S, "No answer", "POST http://localhost:9/odeme?…", "src/sepet.js:11", "past the gateway"); alone(S, r); S.must(!/gizli/.test(await S.txt(".fe")), "the key is shown");
  }),
  t("React: an error while a component is drawn", async (S) => { const p = await watch(S, "yonetim"); await p.locator('[data-siparis="2"]').click(); alone(S, await told(S, "Code error", "reading 'ad'", "src/Musteri.jsx:2", "siparis.musteri.ad")); }),
  t("React: an axios request that fails is not told a second time as its error", async (S) => { const p = await watch(S, "yonetim"); await p.locator("#rapor").click(); await told(S, "404", "GET /api/rapor?…"); await S.sleep(2000); alone(S, await told(S, "404", "GET /api/rapor?…")); }),
  t("React: an error in a promise nobody waits for", async (S) => { const p = await watch(S, "yonetim"); await p.locator("#ayarlar").click(); alone(S, await told(S, "Code error", "SyntaxError", "src/main.jsx:17")); }),
  t("Vue: a request for every product, asked again and again, is one finding", async (S) => {
    const p = await timed(S, "magaza"); for (let i = 0; i < 3; i++) { await p.locator("#stok").click(); await S.sleep(1300); }
    alone(S, await told(S, "8×", "GET /magaza/stok/", "Asked 8 times", "8 addresses", "src/Stok.vue:7", "fetch(")); await S.shot("frontend-speed");
  }),
  t("Vue: a request made twice, and a picture far too large", async (S) => {
    const p = await timed(S, "magaza"); await p.locator("#kampanya").click(); await told(S, "2×", "GET /magaza/kampanya.json", "very same request", "src/Kampanya.vue:7");
    const r = await told(S, "Big picture", "/magaza/urunler/afis.jpg", "2400×1600", "120×80", "223 KB"); S.same(r.all.length, 2, JSON.stringify(r.all));
  }),
  t("React: a slow answer, with what the server says of it", async (S) => { const p = await timed(S, "yonetim"); await p.locator("#gunluk").click(); alone(S, await told(S, "GET /api/cgi-bin/gunluk", /The server took 1\d{3} ms/, "db 950 ms", "src/main.jsx:23")); }),
  t("React: a calculation that freezes the page, with its line", async (S) => { const p = await timed(S, "yonetim"); await p.locator("#benzer").click(); alone(S, await told(S, "The page froze", /did not react for \d{3,} ms/, "src/hesap.js:2")); await pane(S, "errors"); S.must(/No error so far/.test(await S.txt(".fe")), await S.txt(".fe")); }),
  t("React: thousands of things drawn at once", async (S) => { const p = await timed(S, "yonetim"); await p.locator("#hepsi").click(); await told(S, "The page froze", /did not react for \d{3,} ms/); }),
  t("React: a slow answer leads to the service behind it and to its query, without the query's values", async (S) => {
    const p = await timed(S, "yonetim"); await p.locator("#satis").click(); alone(S, await told(S, "GET /rapor/satis?…", "rapor", "ran this query on db", "pg_sleep", "notlar"));
    const all = await S.txt(".fe"); S.must(!/gizli-not/.test(all), all); await S.shot("frontend-chain");
    await S.p.locator('.fe [data-pm-service="rapor"]').click(); await S.until("its service", async () => /^rapor/.test(await S.txt("#main")), 10);
  }),
  t("the text for an AI is shown first, with nobody's names in it", async (S) => {
    const p = await watch(S, "magaza"), word = "sevkiyat" + Array.from({ length: 6 }, () => "abcdefgh"[Math.floor(Math.random() * 8)]).join(""); /* the words are kept for the next time: a new one */ await p.locator("#ode").click(); await p.locator('[data-ekle="3"]').click(); await told(S, "toFixed"); await told(S, "localhost:9");
    await p.evaluate((w) => console.error("ali@bereket-gida.com.tr 10.20.30.40 https://odeme.bereket-gida.com.tr/x " + w), word); await told(S, "bereket"); await S.p.locator('.fe [data-fe="ai"]').click();
    const text = () => S.p.locator("#fe-ai-text").inputValue(); await S.until("the text", async () => /src\/sepet\.js:6/.test(await text()), 10); await S.shot("frontend-ai"); await S.layout("frontend-ai");
    S.must(!/bereket|ali@|10\.20\.30\.40/.test(await text()), await text()); S.must((await text()).includes(word) && /urun\.ad/.test(await text()), await text());
    await S.p.locator("#fe-ai-words").fill(word); await S.p.locator("#fe-ai-words").press("Tab"); await S.until("the word is gone", async () => { const t = await text(); return t && !t.includes(word); }, 5);
    await S.p.locator('.fe-ai [data-ai="copy"]').click(); await S.until("it is closed", async () => !await S.p.locator(".fe-ai").count(), 5);
    // One finding's own Copy: the same, with the word named above.
    await S.p.evaluate(() => { const a = api(); window.wasCopy = a.CopyText; a.CopyText = async (t) => { window.copied = t; }; });
    try {
      await S.p.locator(".fe-problem", { hasText: word }).last().locator("[data-fe-copy]").click(); const one = await S.until("the copy", () => S.p.evaluate(() => window.copied), 5);
      S.must(!/bereket|ali@|10\.20\.30\.40/.test(one) && !one.includes(word), one);
    } finally { await S.p.evaluate(() => { api().CopyText = window.wasCopy; }); }
  }),
  t("another build: its numbers stand beside the one before, and what is over is marked", async (S) => {
    const p = await watch(S, "magaza"), c = S.ctn("magaza"), image = S.docker("inspect", "-f", "{{.Config.Image}}", c), was = S.docker("inspect", "-f", "{{.Image}}", c);
    await p.locator('[data-ekle="3"]').click(); await told(S, "toFixed"); await pane(S, "speed"); await S.until("this build's numbers", async () => /Build the service again/.test(await S.txt(".fe-compare")), 10);
    S.docker("exec", c, "sh", "-c", `sed -i 's#</head>#${[1, 2, 3, 4, 5, 6].map((i) => `<link rel="preload" as="fetch" crossorigin href="/magaza/stok/${i}.json">`).join("")}</head>#' /usr/share/nginx/html/index.html`);
    S.docker("commit", c, image);
    try {
      await S.p.locator("#main button:visible").filter({ hasText: /^\s*Stop\s*$/ }).first().click(); await S.idle(30); await S.p.locator("#main button:visible").filter({ hasText: /^\s*Start\s*$/ }).first().click(); await S.idle(60);
      S.must(S.docker("inspect", "-f", "{{.Image}}", c) !== was, "the container still runs the old image");
      await S.until("it answers", () => p.goto(url(S, "magaza")).then((r) => r.ok()), 30); await S.tab("frontend"); await pane(S, "speed");
      await S.until("both builds", async () => { const x = await S.txt(".fe-compare"); return /Beside the build before/.test(x) && /was \d+/.test(x); }, 15); await S.shot("frontend-builds");
      await pane(S, "errors"); await told(S, "toFixed", "Not since the new build");
    } finally { S.docker("tag", was, image); S.docker("rm", "-f", c); await S.p.locator("#main button:visible").filter({ hasText: /^\s*Start\s*$/ }).first().click({ timeout: 15000 }); await S.idle(60); }
  }, { limit: 150 }),
  t("without a source map it says how to have one, and shows the built file's places", async (S) => {
    const p = await watch(S, "eski"); await p.locator('[data-siparis="2"]').click(); await told(S, "reading 'ad'"); S.must(/no source map/.test(await S.txt(".fe")) && /--sourcemap/.test(await S.txt(".fe")), await S.txt(".fe"));
    await S.p.locator(".fe [data-fe-more]").click(); await S.until("its places", async () => /\/eski\/assets\/index-\S+\.js:\d+:\d+/.test(await S.txt(".fe")), 5);
  }),
  t("the service restarts, and it goes on", async (S) => { const p = await watch(S, "magaza"); S.docker("restart", "-t", "1", S.ctn("magaza")); await S.until("it answers", () => p.goto(url(S, "magaza")).then((r) => r.ok()), 30); await p.locator('[data-ekle="3"]').click(); await S.tab("frontend"); await told(S, "src/sepet.js:6"); }),
  t("many problems, long names: nothing is covered or cut", async (S) => {
    const p = await watch(S, "magaza");
    await p.evaluate(async () => { const w = "abcdefghijklmnopqrstuvwxyz"; for (let i = 0; i < 26; i++) console.error("hata " + w[i].repeat(3) + " " + (i % 5 ? "" : "uzunbirkelime".repeat(20))); await Promise.all([...w].map((c) => fetch("/api/" + (c + "yol/").repeat(c === "a" ? 60 : 2)))); });
    await S.until("the list", async () => (await problems(S)).length >= 50, 15); await S.layout("frontend-many");
  }),
  t("turned off, the page is as it was and the helper is gone", async (S) => {
    await watch(S, "magaza"); for (const n of ["yonetim", "eski", "magaza"]) { await show(S, n); if (await isOn(S)) { await S.p.locator('.fe [role="switch"]').click(); await S.until("it is off", async () => !await isOn(S), 20); } }
    await S.until("the helpers are gone", () => !relays(S), 60); const r = await fetch(url(S, "magaza"), { headers: { accept: "text/html" } }), b = await r.text(); S.must(r.ok && !/__rihtim/.test(b), b.slice(0, 200));
  }),
  t("turned off while the switch is slow, as with ports that do not answer on Windows: the page always opens", async (S) => {
    await watch(S, "magaza"); const sw = S.ctn("switch"), nc = "/usr/local/bin/nc";
    S.docker("exec", sw, "sh", "-c", `printf '#!/bin/sh\\nsleep 4\\nexec /usr/bin/nc "$@"\\n' > ${nc}; chmod +x ${nc}`);
    try {
      await S.sleep(3000); await S.p.locator('.fe [role="switch"]').click(); await S.until("it is off", async () => !await isOn(S), 20);
      const bad = []; // until tries again after a failure, so they are kept here
      const open = () => fetch(url(S, "magaza"), { headers: { accept: "text/html" }, signal: AbortSignal.timeout(5000) }).then((r) => r.ok || bad.push(r.status), (e) => bad.push(e.message));
      await S.until("the helper is gone", async () => { await open(); return !relays(S); }, 90);
      for (let i = 0; i < 8; i++) { await open(); await S.sleep(500); }
      S.must(!bad.length, bad.join(", "));
    } finally { S.docker("exec", sw, "rm", "-f", nc); }
  }, { limit: 150 }),
  t("Rıhtım ends while it collects: the page still opens", async (S) => { await watch(S, "magaza"); await S.page2.close(); S.page2 = null; process.kill(S.pid, "SIGKILL"); await S.until("the helper is gone", () => !relays(S), 40); await S.until("the page", () => fetch(url(S, "magaza")).then((r) => r.ok), 15); await S.quit(); }, { quits: true }),
];
